package webhook

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// testLogger writes JSON logs into the test output (visible with -v).
func testLogger(t *testing.T) *slog.Logger {
	return slog.New(slog.NewJSONHandler(testWriter{t}, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	w.t.Log(string(bytes.TrimSpace(p)))
	return len(p), nil
}

func job(url string, i int) Job {
	return Job{
		ID:            fmt.Sprintf("evt-%03d", i),
		URL:           url,
		EventType:     "transfer.completed",
		Payload:       []byte(fmt.Sprintf(`{"n":%d}`, i)),
		CorrelationID: fmt.Sprintf("corr-%03d", i),
	}
}

func waitGoroutines(t *testing.T, baseline int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for runtime.NumGoroutine() > baseline {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<16)
			n := runtime.Stack(buf, true)
			t.Fatalf("goroutine leak: %d running, baseline %d\n%s", runtime.NumGoroutine(), baseline, buf[:n])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDispatcher_DeliversSignedRequest(t *testing.T) {
	secret := []byte("s3cret")
	var got atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if !Verify(secret, r.Header.Get("X-Webhook-Timestamp"), body, r.Header.Get("X-Webhook-Signature")) {
			t.Errorf("bad signature %q", r.Header.Get("X-Webhook-Signature"))
		}
		if r.Header.Get("X-Correlation-ID") != "corr-001" || r.Header.Get("X-Webhook-Attempt") != "1" {
			t.Errorf("headers: %v", r.Header)
		}
		got.Store(true)
	}))
	defer srv.Close()

	d := NewDispatcher(Config{Workers: 1, Secret: secret, Logger: testLogger(t)})
	d.Start()
	if err := d.Enqueue(context.Background(), job(srv.URL, 1)); err != nil {
		t.Fatal(err)
	}
	if err := d.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !got.Load() || d.Stats().Delivered != 1 {
		t.Fatalf("not delivered: %+v", d.Stats())
	}
	if Verify(secret, "1", []byte("x"), "sha256=deadbeef") {
		t.Fatal("Verify accepted a wrong signature")
	}
}

// 5xx is retried with growing, jittered delays until it succeeds.
func TestDispatcher_RetriesWithExponentialBackoff(t *testing.T) {
	var (
		mu    sync.Mutex
		times []time.Time
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		times = append(times, time.Now())
		n := len(times)
		mu.Unlock()
		if n < 4 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	d := NewDispatcher(Config{
		Workers: 1, MaxAttempts: 5,
		BaseBackoff: 40 * time.Millisecond, MaxBackoff: time.Second,
		Logger: testLogger(t),
	})
	d.Start()
	_ = d.Enqueue(context.Background(), job(srv.URL, 1))
	if err := d.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}

	s := d.Stats()
	if s.Delivered != 1 || s.Retries != 3 || len(times) != 4 {
		t.Fatalf("want delivered after 4 attempts (3 retries), got %+v attempts=%d", s, len(times))
	}
	// Retry k waits in [base*2^(k-1)/2, base*2^(k-1)): ~20-40, 40-80, 80-160ms.
	for k := 1; k < len(times); k++ {
		gap := times[k].Sub(times[k-1])
		ceiling := 40 * time.Millisecond << (k - 1)
		if gap < ceiling/2 || gap > ceiling+150*time.Millisecond {
			t.Fatalf("retry %d gap %v outside [%v, %v]", k, gap, ceiling/2, ceiling)
		}
		t.Logf("retry %d waited %v (window %v-%v)", k, gap.Round(time.Millisecond), ceiling/2, ceiling)
	}
}

func TestBackoff_BoundsAndJitter(t *testing.T) {
	base, maxD := 100*time.Millisecond, 2*time.Second
	low := func(int64) int64 { return 0 }
	high := func(n int64) int64 { return n - 1 }

	for attempt := 1; attempt <= 70; attempt++ {
		ceiling := maxD
		if attempt <= 5 {
			ceiling = base << (attempt - 1)
		}
		lo, hi := Backoff(attempt, base, maxD, low), Backoff(attempt, base, maxD, high)
		if lo != ceiling/2 || hi >= ceiling || hi < lo {
			t.Fatalf("attempt %d: range [%v, %v], ceiling %v", attempt, lo, hi, ceiling)
		}
	}

	// Real randomness: many clients failing together spread out.
	seen := map[time.Duration]bool{}
	for i := 0; i < 50; i++ {
		seen[Backoff(3, base, maxD, nil2rand())] = true
	}
	if len(seen) < 40 {
		t.Fatalf("jitter not spreading delays: %d distinct of 50", len(seen))
	}
}

func nil2rand() func(int64) int64 {
	d := NewDispatcher(Config{})
	return d.cfg.Rand
}

func TestDispatcher_DoesNotRetryClientErrors(t *testing.T) {
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()

	d := NewDispatcher(Config{Workers: 1, BaseBackoff: time.Millisecond, Logger: testLogger(t)})
	d.Start()
	_ = d.Enqueue(context.Background(), job(srv.URL, 1))
	_ = d.Shutdown(context.Background())

	if calls.Load() != 1 || d.Stats().Failed != 1 {
		t.Fatalf("400 must not be retried: calls=%d stats=%+v", calls.Load(), d.Stats())
	}
}

func TestDispatcher_GivesUpAfterMaxAttempts(t *testing.T) {
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	d := NewDispatcher(Config{Workers: 1, MaxAttempts: 3, BaseBackoff: time.Millisecond, Logger: testLogger(t)})
	d.Start()
	_ = d.Enqueue(context.Background(), job(srv.URL, 1))
	_ = d.Shutdown(context.Background())

	if calls.Load() != 3 || d.Stats().Failed != 1 {
		t.Fatalf("want 3 attempts then dead letter: calls=%d stats=%+v", calls.Load(), d.Stats())
	}
}

// No more than Workers deliveries ever run at once.
func TestDispatcher_BoundedConcurrency(t *testing.T) {
	const workers, jobs = 3, 15
	var inFlight, peak atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := inFlight.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(30 * time.Millisecond)
		inFlight.Add(-1)
	}))
	defer srv.Close()

	d := NewDispatcher(Config{Workers: workers, QueueSize: jobs, Logger: slog.New(slog.DiscardHandler)})
	d.Start()
	for i := 0; i < jobs; i++ {
		if err := d.Enqueue(context.Background(), job(srv.URL, i)); err != nil {
			t.Fatal(err)
		}
	}
	_ = d.Shutdown(context.Background())

	if peak.Load() != workers {
		t.Fatalf("peak concurrent deliveries = %d, want exactly %d", peak.Load(), workers)
	}
	if d.Stats().Delivered != jobs {
		t.Fatalf("delivered %d of %d", d.Stats().Delivered, jobs)
	}
	t.Logf("%d jobs, %d workers: peak in-flight = %d", jobs, workers, peak.Load())
}

func TestDispatcher_BackpressureWhenQueueFull(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-release }))
	defer srv.Close()

	d := NewDispatcher(Config{Workers: 1, QueueSize: 2, Logger: slog.New(slog.DiscardHandler)})
	d.Start()

	_ = d.Enqueue(context.Background(), job(srv.URL, 0)) // taken by the worker
	waitFor(t, func() bool { return d.Stats().InFlight == 1 })
	_ = d.Enqueue(context.Background(), job(srv.URL, 1)) // buffer 1/2
	_ = d.Enqueue(context.Background(), job(srv.URL, 2)) // buffer 2/2

	start := time.Now()
	err := d.Enqueue(context.Background(), job(srv.URL, 3))
	if !errors.Is(err, ErrQueueFull) {
		t.Fatalf("want ErrQueueFull, got %v", err)
	}
	if time.Since(start) > 50*time.Millisecond {
		t.Fatal("Enqueue blocked instead of failing fast")
	}

	close(release)
	_ = d.Shutdown(context.Background())
	if s := d.Stats(); s.Delivered != 3 || s.Rejected != 1 {
		t.Fatalf("stats: %+v", s)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Graceful shutdown finishes every queued and in-flight job, then refuses
// new ones.
func TestDispatcher_ShutdownDrainsActiveAndQueuedJobs(t *testing.T) {
	baseline := runtime.NumGoroutine()
	var delivered atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
		delivered.Add(1)
	}))

	d := NewDispatcher(Config{Workers: 2, QueueSize: 20, Logger: testLogger(t)})
	d.Start()
	for i := 0; i < 10; i++ {
		_ = d.Enqueue(context.Background(), job(srv.URL, i))
	}
	waitFor(t, func() bool { return d.Stats().InFlight == 2 })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.Shutdown(ctx); err != nil {
		t.Fatalf("drain failed: %v", err)
	}

	if delivered.Load() != 10 {
		t.Fatalf("drained %d of 10 jobs", delivered.Load())
	}
	if err := d.Enqueue(context.Background(), job(srv.URL, 99)); !errors.Is(err, ErrClosed) {
		t.Fatalf("Enqueue after Shutdown: want ErrClosed, got %v", err)
	}
	srv.Close()
	waitGoroutines(t, baseline)
}

// When the drain deadline expires, in-flight retries are aborted promptly
// and no goroutine is left behind.
func TestDispatcher_ShutdownDeadlineAbortsRetries(t *testing.T) {
	baseline := runtime.NumGoroutine()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))

	d := NewDispatcher(Config{
		Workers: 2, MaxAttempts: 10,
		BaseBackoff: 10 * time.Second, MaxBackoff: time.Minute, // would take minutes
		Logger: testLogger(t),
	})
	d.Start()
	for i := 0; i < 4; i++ {
		_ = d.Enqueue(context.Background(), job(srv.URL, i))
	}
	waitFor(t, func() bool { return d.Stats().InFlight == 2 })

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := d.Shutdown(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want DeadlineExceeded, got %v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("abort took %v", took)
	}
	if s := d.Stats(); s.Aborted != 4 || s.InFlight != 0 {
		t.Fatalf("want 4 aborted (2 in backoff + 2 queued), got %+v", s)
	}
	srv.Close()
	waitGoroutines(t, baseline)
}

// Retry-After from a 429 stretches the delay (capped by MaxBackoff).
func TestDispatcher_HonoursRetryAfter(t *testing.T) {
	var times []time.Time
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		times = append(times, time.Now())
		first := len(times) == 1
		mu.Unlock()
		if first {
			w.Header().Set("Retry-After", strconv.Itoa(1))
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	defer srv.Close()

	d := NewDispatcher(Config{Workers: 1, BaseBackoff: time.Millisecond, MaxBackoff: 300 * time.Millisecond,
		Logger: slog.New(slog.DiscardHandler)})
	d.Start()
	_ = d.Enqueue(context.Background(), job(srv.URL, 1))
	_ = d.Shutdown(context.Background())

	if len(times) != 2 {
		t.Fatalf("attempts: %d", len(times))
	}
	if gap := times[1].Sub(times[0]); gap < 280*time.Millisecond || gap > 800*time.Millisecond {
		t.Fatalf("Retry-After 1s capped at 300ms: waited %v", gap)
	}
}

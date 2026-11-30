// Package webhook delivers webhook events with a bounded pool of workers,
// exponential backoff with jitter, and a graceful, draining shutdown.
//
// W2 D2. Lifecycle:
//
//	d := webhook.NewDispatcher(cfg)
//	d.Start()                 // starts cfg.Workers goroutines
//	d.Enqueue(ctx, job)       // non-blocking; ErrQueueFull applies backpressure
//	d.Shutdown(drainCtx)      // on SIGTERM: stop accepting, finish queued and
//	                          // in-flight jobs, abort only if drainCtx expires
package webhook

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

var (
	// ErrQueueFull is returned by Enqueue when the buffer is full. The
	// caller decides whether to drop, retry later or persist the event.
	ErrQueueFull = errors.New("webhook queue full")

	// ErrClosed is returned by Enqueue after Shutdown has begun.
	ErrClosed = errors.New("webhook dispatcher closed")
)

// Job is one webhook delivery.
type Job struct {
	ID            string // unique delivery id, sent as X-Webhook-ID
	URL           string
	EventType     string
	Payload       []byte // JSON body
	CorrelationID string
}

// Config tunes the dispatcher. Zero values get safe defaults.
type Config struct {
	Workers        int           // concurrent deliveries (default 4)
	QueueSize      int           // buffered jobs (default 100)
	MaxAttempts    int           // including the first try (default 5)
	BaseBackoff    time.Duration // first retry delay before jitter (default 200ms)
	MaxBackoff     time.Duration // cap on any single delay (default 30s)
	RequestTimeout time.Duration // per-attempt HTTP timeout (default 5s)
	Secret         []byte        // HMAC-SHA256 signing key; nil disables signing
	Client         *http.Client
	Logger         *slog.Logger

	// Rand returns a uniform int64 in [0, n). Tests inject a deterministic
	// source; the default is math/rand/v2, which is safe for concurrent use.
	Rand func(n int64) int64
}

func (c *Config) applyDefaults() {
	if c.Workers <= 0 {
		c.Workers = 4
	}
	if c.QueueSize <= 0 {
		c.QueueSize = 100
	}
	if c.MaxAttempts <= 0 {
		c.MaxAttempts = 5
	}
	if c.BaseBackoff <= 0 {
		c.BaseBackoff = 200 * time.Millisecond
	}
	if c.MaxBackoff <= 0 {
		c.MaxBackoff = 30 * time.Second
	}
	if c.MaxBackoff < c.BaseBackoff {
		c.MaxBackoff = c.BaseBackoff
	}
	if c.RequestTimeout <= 0 {
		c.RequestTimeout = 5 * time.Second
	}
	if c.Client == nil {
		// No client-wide Timeout: each attempt gets its own context deadline.
		c.Client = &http.Client{}
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.Rand == nil {
		c.Rand = rand.Int64N
	}
}

// Stats is a snapshot of dispatcher counters.
type Stats struct {
	Enqueued  int64 // accepted by Enqueue
	Rejected  int64 // refused by Enqueue (queue full or closed)
	Delivered int64 // got a 2xx
	Failed    int64 // gave up: permanent error or attempts exhausted
	Aborted   int64 // cut short by a shutdown deadline
	Retries   int64 // attempts after the first
	InFlight  int64 // jobs currently held by a worker
	Queued    int   // jobs waiting in the buffer
}

// Dispatcher is a bounded worker pool for webhook delivery.
type Dispatcher struct {
	cfg   Config
	queue chan Job

	// mu guards closed and makes "check closed, then send" atomic with
	// respect to Shutdown closing the channel (no send on closed channel).
	mu     sync.RWMutex
	closed bool

	started atomic.Bool
	wg      sync.WaitGroup

	// abortCtx is cancelled only if a drain deadline expires; it interrupts
	// in-flight HTTP calls and backoff sleeps.
	abortCtx    context.Context
	abortCancel context.CancelFunc

	enqueued, rejected, delivered, failed, aborted, retries, inFlight atomic.Int64
}

func NewDispatcher(cfg Config) *Dispatcher {
	cfg.applyDefaults()
	abortCtx, abortCancel := context.WithCancel(context.Background())
	return &Dispatcher{
		cfg:         cfg,
		queue:       make(chan Job, cfg.QueueSize),
		abortCtx:    abortCtx,
		abortCancel: abortCancel,
	}
}

// Start launches the workers. Calling it more than once has no effect.
func (d *Dispatcher) Start() {
	if !d.started.CompareAndSwap(false, true) {
		return
	}
	d.wg.Add(d.cfg.Workers)
	for i := 0; i < d.cfg.Workers; i++ {
		go d.worker(i + 1)
	}
	d.cfg.Logger.Info("webhook dispatcher started",
		"workers", d.cfg.Workers, "queue_size", d.cfg.QueueSize, "max_attempts", d.cfg.MaxAttempts)
}

// Enqueue hands a job to the pool without blocking. It never waits for a
// free slot: when the buffer is full it fails fast with ErrQueueFull so a
// slow receiver cannot stall the HTTP request that produced the event.
func (d *Dispatcher) Enqueue(ctx context.Context, job Job) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	d.mu.RLock()
	defer d.mu.RUnlock()

	if d.closed {
		d.rejected.Add(1)
		return ErrClosed
	}

	select {
	case d.queue <- job:
		d.enqueued.Add(1)
		return nil
	default:
		d.rejected.Add(1)
		return ErrQueueFull
	}
}

// Shutdown stops accepting jobs and waits for workers to drain everything
// already queued or in flight, including pending retries. If ctx expires
// first, in-flight attempts and backoff sleeps are aborted, Shutdown waits
// for the workers to exit (they always do, promptly) and returns ctx.Err().
// No goroutine outlives Shutdown either way.
func (d *Dispatcher) Shutdown(ctx context.Context) error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	close(d.queue) // workers exit after the buffer is empty
	d.mu.Unlock()

	if !d.started.Load() {
		// Never started: nothing can drain the buffer.
		d.abortCancel()
		return nil
	}

	pending := len(d.queue)
	d.cfg.Logger.Info("webhook dispatcher draining",
		"queued", pending, "in_flight", d.inFlight.Load())

	done := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		d.abortCancel()
		s := d.Stats()
		d.cfg.Logger.Info("webhook dispatcher drained",
			"delivered", s.Delivered, "failed", s.Failed, "aborted", s.Aborted)
		return nil

	case <-ctx.Done():
		d.cfg.Logger.Warn("webhook drain deadline exceeded; aborting in-flight deliveries",
			"in_flight", d.inFlight.Load(), "queued", len(d.queue))
		d.abortCancel()
		<-done
		s := d.Stats()
		d.cfg.Logger.Warn("webhook dispatcher stopped after abort",
			"delivered", s.Delivered, "failed", s.Failed, "aborted", s.Aborted)
		return ctx.Err()
	}
}

// Stats returns a snapshot of the counters.
func (d *Dispatcher) Stats() Stats {
	return Stats{
		Enqueued:  d.enqueued.Load(),
		Rejected:  d.rejected.Load(),
		Delivered: d.delivered.Load(),
		Failed:    d.failed.Load(),
		Aborted:   d.aborted.Load(),
		Retries:   d.retries.Load(),
		InFlight:  d.inFlight.Load(),
		Queued:    len(d.queue),
	}
}

func (d *Dispatcher) worker(n int) {
	defer d.wg.Done()

	// Ranging over the channel is the worker's only exit condition: it
	// ends when Shutdown closes the queue and the buffer is empty. After an
	// abort, remaining jobs are drained without network calls.
	for job := range d.queue {
		if d.abortCtx.Err() != nil {
			d.aborted.Add(1)
			d.cfg.Logger.Warn("webhook dropped during abort", "webhook_id", job.ID,
				"correlation_id", job.CorrelationID)
			continue
		}
		d.inFlight.Add(1)
		d.deliver(n, job)
		d.inFlight.Add(-1)
	}
}

// deliver tries a job until it succeeds, fails permanently, exhausts its
// attempts, or is aborted.
func (d *Dispatcher) deliver(worker int, job Job) {
	log := d.cfg.Logger.With(
		"webhook_id", job.ID,
		"event", job.EventType,
		"worker", worker,
		"correlation_id", job.CorrelationID,
	)

	for attempt := 1; ; attempt++ {
		started := time.Now()
		res := d.attempt(job, attempt)
		elapsed := time.Since(started)

		if res.err == nil {
			d.delivered.Add(1)
			log.Info("webhook delivered", "attempt", attempt, "status", res.status,
				"duration_ms", elapsed.Milliseconds())
			return
		}

		if d.abortCtx.Err() != nil {
			d.aborted.Add(1)
			log.Warn("webhook aborted by shutdown", "attempt", attempt, "error", res.err.Error())
			return
		}

		if !res.retryable {
			d.failed.Add(1)
			log.Error("webhook failed permanently", "attempt", attempt, "status", res.status,
				"error", res.err.Error())
			return
		}

		if attempt >= d.cfg.MaxAttempts {
			// A durable dead-letter table is the W7 outbox's job; here the
			// structured log line is the dead letter.
			d.failed.Add(1)
			log.Error("webhook attempts exhausted (dead letter)", "attempts", attempt,
				"status", res.status, "error", res.err.Error())
			return
		}

		delay := d.backoff(attempt)
		if res.retryAfter > delay {
			delay = min(res.retryAfter, d.cfg.MaxBackoff)
		}

		log.Warn("webhook attempt failed; retrying", "attempt", attempt, "status", res.status,
			"error", res.err.Error(), "retry_in_ms", delay.Milliseconds())

		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-d.abortCtx.Done():
			timer.Stop()
			d.aborted.Add(1)
			log.Warn("webhook retry abandoned by shutdown", "attempt", attempt)
			return
		}
		d.retries.Add(1)
	}
}

// Backoff returns the delay before retry number `attempt` (1 = the first
// retry) using exponential backoff with "equal jitter":
//
//	ceiling = min(MaxBackoff, BaseBackoff * 2^(attempt-1))
//	delay   = ceiling/2 + random[0, ceiling/2)
//
// The exponential ceiling spreads retries out over time; the random half
// de-synchronises clients that failed at the same moment, so they do not
// retry in lock-step (a thundering herd) against a recovering receiver,
// while the fixed half guarantees the delay still grows.
func (d *Dispatcher) backoff(attempt int) time.Duration {
	return Backoff(attempt, d.cfg.BaseBackoff, d.cfg.MaxBackoff, d.cfg.Rand)
}

// Backoff is the pure backoff function, exported for tests and reuse.
func Backoff(attempt int, base, maxDelay time.Duration, rnd func(int64) int64) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	ceiling := maxDelay
	// Stop doubling before overflow: base << 62 would wrap negative.
	if attempt-1 < 62 && base <= maxDelay>>(attempt-1) {
		ceiling = base << (attempt - 1)
	}
	half := ceiling / 2
	if half <= 0 {
		return ceiling
	}
	return half + time.Duration(rnd(int64(half)))
}

type attemptResult struct {
	status     int
	err        error
	retryable  bool
	retryAfter time.Duration
}

func (d *Dispatcher) attempt(job Job, attempt int) attemptResult {
	ctx, cancel := context.WithTimeout(d.abortCtx, d.cfg.RequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, job.URL, bytes.NewReader(job.Payload))
	if err != nil {
		return attemptResult{err: fmt.Errorf("build request: %w", err)} // permanent
	}

	timestamp := strconv.FormatInt(time.Now().Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "ledger-service-webhooks/1")
	req.Header.Set("X-Webhook-ID", job.ID)
	req.Header.Set("X-Webhook-Event", job.EventType)
	req.Header.Set("X-Webhook-Attempt", strconv.Itoa(attempt))
	req.Header.Set("X-Webhook-Timestamp", timestamp)
	if job.CorrelationID != "" {
		req.Header.Set("X-Correlation-ID", job.CorrelationID)
	}
	if len(d.cfg.Secret) > 0 {
		req.Header.Set("X-Webhook-Signature", "sha256="+Sign(d.cfg.Secret, timestamp, job.Payload))
	}

	resp, err := d.cfg.Client.Do(req)
	if err != nil {
		// Network errors and timeouts are worth retrying.
		return attemptResult{err: fmt.Errorf("post: %w", err), retryable: true}
	}
	// Drain a bounded amount so the keep-alive connection can be reused.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()

	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return attemptResult{status: resp.StatusCode}
	case resp.StatusCode == http.StatusRequestTimeout,
		resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode >= 500:
		return attemptResult{
			status:     resp.StatusCode,
			err:        fmt.Errorf("receiver returned %d", resp.StatusCode),
			retryable:  true,
			retryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
		}
	default:
		// Other 4xx: the receiver rejected the request itself; retrying
		// the same bytes cannot succeed.
		return attemptResult{status: resp.StatusCode, err: fmt.Errorf("receiver rejected with %d", resp.StatusCode)}
	}
}

func parseRetryAfter(v string) time.Duration {
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	return 0
}

// Sign computes hex(HMAC-SHA256(secret, timestamp + "." + body)). Receivers
// recompute it and compare with hmac.Equal; including the timestamp lets
// them reject replays of old deliveries.
func Sign(secret []byte, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// Verify checks a "sha256=<hex>" signature header in constant time.
func Verify(secret []byte, timestamp string, body []byte, header string) bool {
	const prefix = "sha256="
	if len(header) <= len(prefix) || header[:len(prefix)] != prefix {
		return false
	}
	want := Sign(secret, timestamp, body)
	return hmac.Equal([]byte(want), []byte(header[len(prefix):]))
}

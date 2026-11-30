package domain

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// controlledReader is an AccountReader whose workers the test can observe
// and steer. All counters are atomics, so the reader itself is race-free.
type controlledReader struct {
	accounts map[string]Account

	// Optional hook that runs in place of the normal lookup.
	fetch func(ctx context.Context, id string) (Account, error)

	calls       atomic.Int64 // GetByID invocations
	inFlight    atomic.Int64 // workers currently inside GetByID
	maxInFlight atomic.Int64 // high-water mark of inFlight
	cancelled   atomic.Int64 // workers that returned because ctx was done
	completed   atomic.Int64 // workers that finished their (slow) work

	mu      sync.Mutex
	ctxSeen []context.Context // every ctx a worker received
}

func (r *controlledReader) GetByID(ctx context.Context, id string) (Account, error) {
	r.calls.Add(1)
	r.mu.Lock()
	r.ctxSeen = append(r.ctxSeen, ctx)
	r.mu.Unlock()

	n := r.inFlight.Add(1)
	defer r.inFlight.Add(-1)
	for {
		max := r.maxInFlight.Load()
		if n <= max || r.maxInFlight.CompareAndSwap(max, n) {
			break
		}
	}

	if r.fetch != nil {
		return r.fetch(ctx, id)
	}

	account, ok := r.accounts[id]
	if !ok {
		return Account{}, ErrNotFound
	}
	return account, nil
}

// slowUntilCancelled simulates a slow worker: it either finishes after d,
// or stops as soon as its context is cancelled.
func (r *controlledReader) slowUntilCancelled(ctx context.Context, id string, d time.Duration) (Account, error) {
	select {
	case <-ctx.Done():
		r.cancelled.Add(1)
		return Account{}, ctx.Err()
	case <-time.After(d):
		r.completed.Add(1)
		return Account{ID: id, Currency: "USD", Balance: 1}, nil
	}
}

func (r *controlledReader) contexts() []context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]context.Context(nil), r.ctxSeen...)
}

// waitForGoroutines waits for the goroutine count to fall back to baseline,
// proving that no worker is left running.
func waitForGoroutines(t *testing.T, baseline int) int {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		n := runtime.NumGoroutine()
		if n <= baseline || time.Now().After(deadline) {
			return n
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func accountIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("acc_%02d", i)
	}
	return ids
}

// Test 1: normal successful aggregation.
func TestBalanceAggregator_Success(t *testing.T) {
	reader := &controlledReader{accounts: map[string]Account{
		"acc_1": {ID: "acc_1", Currency: "USD", Balance: 5_000},
		"acc_2": {ID: "acc_2", Currency: "USD", Balance: 1_500},
		"acc_3": {ID: "acc_3", Currency: "INR", Balance: 20_000},
		"acc_4": {ID: "acc_4", Currency: "INR", Balance: 0},
		"acc_5": {ID: "acc_5", Currency: "USD", Balance: 250},
	}}

	summary, err := NewBalanceAggregator(reader).Aggregate(
		context.Background(),
		[]string{"acc_1", "acc_2", "acc_3", "acc_4", "acc_5", "acc_1"}, // acc_1 duplicated
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if summary.AccountCount != 5 || summary.SuccessfulCount != 5 {
		t.Fatalf("counts: want 5/5, got %d/%d", summary.AccountCount, summary.SuccessfulCount)
	}
	if reader.calls.Load() != 5 {
		t.Fatalf("duplicate id must be fetched once: want 5 calls, got %d", reader.calls.Load())
	}
	if summary.TotalBalance != 26_750 {
		t.Fatalf("total: want 26750, got %d", summary.TotalBalance)
	}
	if summary.BalanceByCurrency["USD"] != 6_750 || summary.BalanceByCurrency["INR"] != 20_000 {
		t.Fatalf("by currency: got %v", summary.BalanceByCurrency)
	}
	if summary.MinBalance != 0 || summary.MaxBalance != 20_000 {
		t.Fatalf("min/max: want 0/20000, got %d/%d", summary.MinBalance, summary.MaxBalance)
	}
	for i, want := range []string{"acc_1", "acc_2", "acc_3", "acc_4", "acc_5"} {
		if summary.Accounts[i].ID != want {
			t.Fatalf("accounts must keep request order: index %d want %s, got %s", i, want, summary.Accounts[i].ID)
		}
	}
}

func TestBalanceAggregator_EmptyAndInvalidInput(t *testing.T) {
	agg := NewBalanceAggregator(&controlledReader{})

	summary, err := agg.Aggregate(context.Background(), nil)
	if err != nil || summary.AccountCount != 0 || summary.TotalBalance != 0 {
		t.Fatalf("empty input: want zero summary and no error, got %+v, %v", summary, err)
	}

	if _, err := agg.Aggregate(context.Background(), []string{"acc_1", ""}); !errors.Is(err, ErrInvalidAccountID) {
		t.Fatalf("want ErrInvalidAccountID, got %v", err)
	}
}

// Test 2: workers really run at the same time. Every worker blocks until
// ALL of them have started; a sequential implementation could never get
// past the first one, so the test would time out.
func TestBalanceAggregator_ProcessesAccountsConcurrently(t *testing.T) {
	const workers = 8

	var started sync.WaitGroup
	started.Add(workers)
	allStarted := make(chan struct{})
	go func() { started.Wait(); close(allStarted) }()

	reader := &controlledReader{}
	reader.fetch = func(ctx context.Context, id string) (Account, error) {
		started.Done()
		select {
		case <-allStarted: // proceeds only once every worker is in flight
		case <-time.After(5 * time.Second):
			return Account{}, fmt.Errorf("worker %s never saw its siblings start: not concurrent", id)
		}
		return Account{ID: id, Currency: "USD", Balance: 100}, nil
	}

	begin := time.Now()
	summary, err := NewBalanceAggregator(reader).Aggregate(context.Background(), accountIDs(workers))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := reader.maxInFlight.Load(); got != workers {
		t.Fatalf("want %d workers in flight at once, max was %d", workers, got)
	}
	if summary.SuccessfulCount != workers || summary.TotalBalance != workers*100 {
		t.Fatalf("unexpected summary: %+v", summary)
	}
	t.Logf("max workers in flight simultaneously: %d/%d (elapsed %v)", reader.maxInFlight.Load(), workers, time.Since(begin))
}

// The concurrency cap is honoured: never more than the limit in flight,
// and the limit is actually reached.
func TestBalanceAggregator_RespectsMaxConcurrency(t *testing.T) {
	const (
		accounts = 12
		limit    = 3
	)

	reader := &controlledReader{}
	reader.fetch = func(ctx context.Context, id string) (Account, error) {
		time.Sleep(20 * time.Millisecond) // keep workers overlapping
		return Account{ID: id, Currency: "USD", Balance: 1}, nil
	}

	summary, err := NewBalanceAggregator(reader).WithMaxConcurrency(limit).
		Aggregate(context.Background(), accountIDs(accounts))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := reader.maxInFlight.Load(); got != limit {
		t.Fatalf("want max %d in flight, got %d", limit, got)
	}
	if summary.SuccessfulCount != accounts {
		t.Fatalf("want %d accounts, got %d", accounts, summary.SuccessfulCount)
	}
}

// Test 3: one worker fails. The failure is returned, the shared context is
// cancelled with that failure as its cause, every sibling observes
// ctx.Done() and stops early, and none finishes its slow work.
func TestBalanceAggregator_WorkerErrorCancelsSiblings(t *testing.T) {
	const (
		workers  = 6
		failing  = "acc_03"
		slowWork = 5 * time.Second
	)
	errBoom := errors.New("ledger shard unavailable")
	baseline := runtime.NumGoroutine()

	var siblingsStarted sync.WaitGroup
	siblingsStarted.Add(workers - 1)
	allSiblingsStarted := make(chan struct{})
	go func() { siblingsStarted.Wait(); close(allSiblingsStarted) }()

	var siblingsNeverStarted atomic.Bool

	reader := &controlledReader{}
	reader.fetch = func(ctx context.Context, id string) (Account, error) {
		if id == failing {
			// Fail only once every sibling is in flight, so cancellation
			// has real work to interrupt. Bounded, so a non-concurrent
			// implementation fails the test instead of hanging it.
			select {
			case <-allSiblingsStarted:
			case <-time.After(2 * time.Second):
				siblingsNeverStarted.Store(true)
			}
			return Account{}, errBoom
		}
		siblingsStarted.Done()
		return reader.slowUntilCancelled(ctx, id, slowWork)
	}

	begin := time.Now()
	summary, err := NewBalanceAggregator(reader).Aggregate(context.Background(), accountIDs(workers))
	elapsed := time.Since(begin)

	if siblingsNeverStarted.Load() {
		t.Fatalf("siblings were not running concurrently with the failing worker")
	}
	if !errors.Is(err, errBoom) {
		t.Fatalf("want the worker's error, got %v", err)
	}
	if got := reader.cancelled.Load(); got != workers-1 {
		t.Fatalf("want all %d siblings to observe cancellation, got %d", workers-1, got)
	}
	if got := reader.completed.Load(); got != 0 {
		t.Fatalf("no sibling should finish its work after cancellation, %d did", got)
	}
	if elapsed >= slowWork {
		t.Fatalf("aggregator waited for slow work (%v) instead of cancelling", elapsed)
	}

	// Every worker got the SAME errgroup context, now cancelled, and its
	// cause is the failing worker's error.
	ctxs := reader.contexts()
	if len(ctxs) != workers {
		t.Fatalf("want %d worker contexts, got %d", workers, len(ctxs))
	}
	for _, c := range ctxs {
		if c != ctxs[0] {
			t.Fatalf("workers must share one errgroup context")
		}
	}
	if !errors.Is(ctxs[0].Err(), context.Canceled) {
		t.Fatalf("shared context must be cancelled, Err() = %v", ctxs[0].Err())
	}
	if cause := context.Cause(ctxs[0]); !errors.Is(cause, errBoom) {
		t.Fatalf("cancellation cause should be the worker error, got %v", cause)
	}

	if summary.SuccessfulCount != 0 || summary.AccountCount != workers {
		t.Fatalf("partial summary: want 0/%d, got %d/%d", workers, summary.SuccessfulCount, summary.AccountCount)
	}
	if n := reader.inFlight.Load(); n != 0 {
		t.Fatalf("%d workers still running after Aggregate returned", n)
	}
	if n := waitForGoroutines(t, baseline); n > baseline {
		t.Fatalf("goroutine leak: %d running, baseline %d", n, baseline)
	}

	t.Logf("workers=%d failed=%s err=%q siblings_cancelled=%d completed=%d elapsed=%v",
		workers, failing, err, reader.cancelled.Load(), reader.completed.Load(), elapsed)
}

// No unnecessary work after cancellation: with a concurrency limit of 1,
// the first worker fails and none of the queued workers may call the
// repository at all.
func TestBalanceAggregator_NoNewWorkAfterFailure(t *testing.T) {
	const accounts = 10
	errBoom := errors.New("boom")

	reader := &controlledReader{}
	reader.fetch = func(ctx context.Context, id string) (Account, error) {
		if id == "acc_00" {
			return Account{}, errBoom
		}
		return Account{ID: id, Balance: 1}, nil
	}

	_, err := NewBalanceAggregator(reader).WithMaxConcurrency(1).
		Aggregate(context.Background(), accountIDs(accounts))
	if !errors.Is(err, errBoom) {
		t.Fatalf("want errBoom, got %v", err)
	}
	if got := reader.calls.Load(); got != 1 {
		t.Fatalf("want only the failing worker to reach the repository, got %d calls", got)
	}
}

// Test 4: timeout from the caller's context. Slow workers observe the
// deadline, the aggregator returns promptly, and every worker stops.
func TestBalanceAggregator_CallerTimeoutCancelsWorkers(t *testing.T) {
	const (
		workers  = 5
		timeout  = 50 * time.Millisecond
		slowWork = 10 * time.Second
	)
	baseline := runtime.NumGoroutine()

	reader := &controlledReader{}
	reader.fetch = func(ctx context.Context, id string) (Account, error) {
		return reader.slowUntilCancelled(ctx, id, slowWork)
	}

	type ctxKey struct{}
	parent := context.WithValue(context.Background(), ctxKey{}, "request-42")
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	begin := time.Now()
	_, err := NewBalanceAggregator(reader).Aggregate(ctx, accountIDs(workers))
	elapsed := time.Since(begin)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want context.DeadlineExceeded, got %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("aggregator took %v; it should exit soon after the %v timeout", elapsed, timeout)
	}
	if got := reader.cancelled.Load(); got != workers {
		t.Fatalf("want all %d workers to observe the deadline, got %d", workers, got)
	}
	if got := reader.completed.Load(); got != 0 {
		t.Fatalf("no worker should finish slow work, %d did", got)
	}

	// The parent context is propagated: workers' context derives from it.
	for _, c := range reader.contexts() {
		if c.Value(ctxKey{}) != "request-42" {
			t.Fatalf("worker context does not derive from the caller's context")
		}
	}

	if n := waitForGoroutines(t, baseline); n > baseline {
		t.Fatalf("goroutine leak: %d running, baseline %d", n, baseline)
	}
	t.Logf("timeout=%v elapsed=%v workers_cancelled=%d/%d", timeout, elapsed, reader.cancelled.Load(), workers)
}

// The aggregator's own timeout bounds a call even when the caller passes a
// context with no deadline.
func TestBalanceAggregator_ConfiguredTimeout(t *testing.T) {
	reader := &controlledReader{}
	reader.fetch = func(ctx context.Context, id string) (Account, error) {
		return reader.slowUntilCancelled(ctx, id, 10*time.Second)
	}

	begin := time.Now()
	_, err := NewBalanceAggregator(reader).WithTimeout(30*time.Millisecond).
		Aggregate(context.Background(), accountIDs(4))

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want context.DeadlineExceeded, got %v", err)
	}
	if elapsed := time.Since(begin); elapsed > 2*time.Second {
		t.Fatalf("configured timeout not applied: took %v", elapsed)
	}
	if got := reader.cancelled.Load(); got != 4 {
		t.Fatalf("want 4 cancelled workers, got %d", got)
	}
}

// Cancelling the caller's context (e.g. the client disconnected) stops
// in-flight workers.
func TestBalanceAggregator_ParentCancellation(t *testing.T) {
	const workers = 4

	var started sync.WaitGroup
	started.Add(workers)

	reader := &controlledReader{}
	reader.fetch = func(ctx context.Context, id string) (Account, error) {
		started.Done()
		return reader.slowUntilCancelled(ctx, id, 10*time.Second)
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() { started.Wait(); cancel() }()

	_, err := NewBalanceAggregator(reader).Aggregate(ctx, accountIDs(workers))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if got := reader.cancelled.Load(); got != workers {
		t.Fatalf("want %d cancelled workers, got %d", workers, got)
	}
}

// A large, repeated fan-out that gives the race detector plenty of
// concurrent writes to the result slices to inspect.
func TestBalanceAggregator_LargeFanOutRaceSafety(t *testing.T) {
	const n = 500
	accounts := make(map[string]Account, n)
	ids := accountIDs(n)
	var want int64
	for i, id := range ids {
		accounts[id] = Account{ID: id, Currency: "USD", Balance: int64(i)}
		want += int64(i)
	}
	reader := &controlledReader{accounts: accounts}

	for round := 0; round < 5; round++ {
		summary, err := NewBalanceAggregator(reader).WithMaxConcurrency(32).
			Aggregate(context.Background(), ids)
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		if summary.TotalBalance != want || summary.SuccessfulCount != n {
			t.Fatalf("round %d: want total %d over %d accounts, got %d over %d",
				round, want, n, summary.TotalBalance, summary.SuccessfulCount)
		}
	}
}

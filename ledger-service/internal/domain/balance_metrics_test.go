package domain

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// W2 D1 (part 2): balances AND metrics fetched by sibling goroutines in one
// errgroup.

type fakeMetrics struct {
	byID  map[string]AccountMetrics
	fetch func(ctx context.Context, id string) (AccountMetrics, error)
	calls atomic.Int64
}

func (f *fakeMetrics) AccountMetrics(ctx context.Context, id string) (AccountMetrics, error) {
	f.calls.Add(1)
	if f.fetch != nil {
		return f.fetch(ctx, id)
	}
	m, ok := f.byID[id]
	if !ok {
		return AccountMetrics{}, ErrNotFound
	}
	return m, nil
}

func TestBalanceAggregator_WithMetrics(t *testing.T) {
	reader := &controlledReader{accounts: map[string]Account{
		"a": {ID: "a", TenantID: "t1", Currency: "USD", Balance: 100},
		"b": {ID: "b", TenantID: "t1", Currency: "USD", Balance: 250},
		"c": {ID: "c", TenantID: "t1", Currency: "EUR", Balance: 40},
	}}
	metrics := &fakeMetrics{byID: map[string]AccountMetrics{
		"a": {EntryCount: 2, DebitCount: 2, DebitVolume: 70},
		"b": {EntryCount: 5, CreditCount: 5, CreditVolume: 70},
		"c": {EntryCount: 0},
	}}

	summary, err := NewBalanceAggregator(reader).
		WithMetrics(metrics).
		WithMaxConcurrency(4).
		Aggregate(context.Background(), []string{"a", "b", "c"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if summary.TotalBalance != 390 || summary.BalanceByCurrency["USD"] != 350 {
		t.Fatalf("balances: got total=%d byCurrency=%v", summary.TotalBalance, summary.BalanceByCurrency)
	}
	m := summary.Metrics
	if m == nil {
		t.Fatal("Metrics is nil although WithMetrics was set")
	}
	if m.FetchedCount != 3 || m.EntryCount != 7 || m.DebitVolume != 70 || m.CreditVolume != 70 {
		t.Fatalf("metrics totals: %+v", *m)
	}
	if m.MostActiveID != "b" {
		t.Fatalf("most active: want b, got %q", m.MostActiveID)
	}
	if got := metrics.calls.Load(); got != 3 {
		t.Fatalf("metrics calls: want 3, got %d", got)
	}
	// AccountID is filled in by the aggregator, in request order.
	for i, id := range []string{"a", "b", "c"} {
		if m.PerAccount[i].AccountID != id {
			t.Fatalf("PerAccount[%d] = %q, want %q", i, m.PerAccount[i].AccountID, id)
		}
	}
	t.Logf("balances total=%d, metrics entries=%d debit=%d credit=%d most_active=%s",
		summary.TotalBalance, m.EntryCount, m.DebitVolume, m.CreditVolume, m.MostActiveID)
}

func TestBalanceAggregator_WithoutMetricsLeavesMetricsNil(t *testing.T) {
	reader := &controlledReader{accounts: map[string]Account{"a": {ID: "a", Balance: 1}}}
	summary, err := NewBalanceAggregator(reader).Aggregate(context.Background(), []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if summary.Metrics != nil {
		t.Fatalf("Metrics should be nil without WithMetrics, got %+v", summary.Metrics)
	}
}

// A metrics failure must cancel the slow balance workers for every account
// immediately, not after they finish.
func TestBalanceAggregator_MetricsErrorCancelsBalanceSiblings(t *testing.T) {
	baseline := runtime.NumGoroutine()
	errMetricsDown := errors.New("metrics store down")

	reader := &controlledReader{}
	reader.fetch = func(ctx context.Context, id string) (Account, error) {
		return reader.slowUntilCancelled(ctx, id, 5*time.Second)
	}

	metrics := &fakeMetrics{fetch: func(ctx context.Context, id string) (AccountMetrics, error) {
		if id == "acc-3" {
			time.Sleep(20 * time.Millisecond)
			return AccountMetrics{}, errMetricsDown
		}
		<-ctx.Done()
		return AccountMetrics{}, ctx.Err()
	}}

	ids := []string{"acc-1", "acc-2", "acc-3", "acc-4", "acc-5"}

	start := time.Now()
	summary, err := NewBalanceAggregator(reader).WithMetrics(metrics).
		Aggregate(context.Background(), ids)
	elapsed := time.Since(start)

	if !errors.Is(err, errMetricsDown) {
		t.Fatalf("want errMetricsDown, got %v", err)
	}
	if elapsed > time.Second {
		t.Fatalf("siblings were not cancelled: Aggregate took %v (balance workers sleep 5s)", elapsed)
	}
	if summary.SuccessfulCount != 0 {
		t.Fatalf("no balance should have completed, got %d", summary.SuccessfulCount)
	}
	if got := reader.cancelled.Load(); got != int64(len(ids)) {
		t.Fatalf("cancelled balance workers: want %d, got %d", len(ids), got)
	}
	if n := waitForGoroutines(t, baseline); n > baseline {
		t.Fatalf("goroutine leak: %d running, baseline %d", n, baseline)
	}
	t.Logf("metrics error after 20ms cancelled %d slow balance workers; Aggregate returned in %v",
		reader.cancelled.Load(), elapsed.Round(time.Millisecond))
}

func TestBalanceAggregator_ForTenantHidesOtherTenants(t *testing.T) {
	reader := &controlledReader{accounts: map[string]Account{
		"mine":   {ID: "mine", TenantID: "tenant-a", Currency: "USD", Balance: 10},
		"theirs": {ID: "theirs", TenantID: "tenant-b", Currency: "USD", Balance: 99},
	}}
	agg := NewBalanceAggregator(reader)

	if _, err := agg.ForTenant("tenant-a").Aggregate(context.Background(), []string{"mine"}); err != nil {
		t.Fatalf("own account: %v", err)
	}

	_, err := agg.ForTenant("tenant-a").Aggregate(context.Background(), []string{"mine", "theirs"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign account must look missing (ErrNotFound), got %v", err)
	}

	// ForTenant must not modify the shared aggregator.
	if _, err := agg.Aggregate(context.Background(), []string{"mine", "theirs"}); err != nil {
		t.Fatalf("unscoped aggregator was modified by ForTenant: %v", err)
	}
}

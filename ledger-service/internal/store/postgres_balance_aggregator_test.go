package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"ledger-service/internal/domain"
)

// W2 D1 integration: the errgroup aggregator over the real PostgreSQL
// account repository.
func TestPostgresBalanceAggregator(t *testing.T) {
	pgStore, ctx := setupTestDB(t)
	if pgStore == nil {
		return
	}

	tenantID := "a99a0000-0000-0000-0000-00000000d201"
	ids := make([]string, 10)
	var want int64

	_, _ = pgStore.DB.Exec(ctx, `DELETE FROM accounts WHERE tenant_id = $1`, tenantID)
	t.Cleanup(func() {
		_, _ = pgStore.DB.Exec(context.Background(), `DELETE FROM accounts WHERE tenant_id = $1`, tenantID)
	})

	for i := range ids {
		ids[i] = fmt.Sprintf("a99a0000-0000-0000-0000-%012d", i+1)
		balance := int64((i + 1) * 1_000)
		want += balance
		if _, err := pgStore.DB.Exec(ctx,
			`INSERT INTO accounts (id, tenant_id, currency, balance) VALUES ($1, $2, 'USD', $3)`,
			ids[i], tenantID, balance); err != nil {
			t.Fatalf("seed account: %v", err)
		}
	}

	aggregator := domain.NewBalanceAggregator(NewPostgresAccountRepository(pgStore.DB)).
		WithMaxConcurrency(4).
		WithTimeout(5 * time.Second)

	t.Run("Success", func(t *testing.T) {
		summary, err := aggregator.Aggregate(ctx, ids)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if summary.AccountCount != 10 || summary.SuccessfulCount != 10 {
			t.Fatalf("counts: want 10/10, got %d/%d", summary.AccountCount, summary.SuccessfulCount)
		}
		if summary.TotalBalance != want || summary.BalanceByCurrency["USD"] != want {
			t.Fatalf("total: want %d, got %d (%v)", want, summary.TotalBalance, summary.BalanceByCurrency)
		}
		if summary.MinBalance != 1_000 || summary.MaxBalance != 10_000 {
			t.Fatalf("min/max: got %d/%d", summary.MinBalance, summary.MaxBalance)
		}
		t.Logf("aggregated %d accounts from PostgreSQL, total=%d", summary.SuccessfulCount, summary.TotalBalance)
	})

	t.Run("MissingAccountFailsWholeAggregate", func(t *testing.T) {
		withMissing := append(append([]string{}, ids...), "a99a0000-0000-0000-0000-999999999999")

		_, err := aggregator.Aggregate(ctx, withMissing)
		if !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("want ErrNotFound, got %v", err)
		}
	})

	t.Run("CancelledContextStopsQueries", func(t *testing.T) {
		cancelled, cancel := context.WithCancel(ctx)
		cancel()

		_, err := aggregator.Aggregate(cancelled, ids)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("want context.Canceled, got %v", err)
		}
	})
}

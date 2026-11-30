package domain

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/sync/errgroup"
)

// ErrInvalidAccountID is returned when an account ID is empty.
var ErrInvalidAccountID = errors.New("invalid account id")

// AccountReader is the read side of AccountRepository; it is all the
// aggregator needs, and the Postgres and in-memory repositories both
// provide it.
type AccountReader interface {
	GetByID(ctx context.Context, accountID string) (Account, error)
}

// BalanceSummary is the aggregate over a set of accounts.
type BalanceSummary struct {
	// AccountCount is the number of distinct accounts requested.
	AccountCount int
	// SuccessfulCount is the number of accounts fetched. It equals
	// AccountCount on success; on error it says how far the work got.
	SuccessfulCount int
	// TotalBalance sums every fetched balance (minor units). With mixed
	// currencies, use BalanceByCurrency instead.
	TotalBalance      int64
	BalanceByCurrency map[string]int64
	MinBalance        int64
	MaxBalance        int64
	// Accounts holds the fetched accounts in request order.
	Accounts []Account

	// Metrics is set only when the aggregator has a MetricsReader
	// (WithMetrics). It holds per-account activity in request order and the
	// totals across them.
	Metrics *MetricsSummary
}

// MetricsSummary aggregates ledger activity across the requested accounts.
type MetricsSummary struct {
	FetchedCount int
	EntryCount   int64
	DebitVolume  int64
	CreditVolume int64
	MostActiveID string // account with the most entries ("" if none)
	PerAccount   []AccountMetrics
}

// BalanceAggregator fetches many accounts concurrently and aggregates
// their balances. Workers run under errgroup.WithContext: the first
// failure cancels the shared context, siblings stop, and the failure is
// returned.
type BalanceAggregator struct {
	accounts       AccountReader
	metrics        MetricsReader
	maxConcurrency int
	timeout        time.Duration
}

func NewBalanceAggregator(accounts AccountReader) *BalanceAggregator {
	return &BalanceAggregator{
		accounts: accounts,
	}
}

// WithMetrics makes Aggregate also fetch per-account activity metrics. The
// balance and the metrics of every account are fetched by sibling
// goroutines in the same errgroup, so a failure in either cancels all.
func (a *BalanceAggregator) WithMetrics(m MetricsReader) *BalanceAggregator {
	a.metrics = m
	return a
}

// ForTenant returns a copy of the aggregator that only sees accounts owned
// by tenantID; other tenants' accounts fail with ErrNotFound. The receiver
// is not modified, so one aggregator can safely serve every tenant.
func (a *BalanceAggregator) ForTenant(tenantID string) *BalanceAggregator {
	scoped := *a
	scoped.accounts = TenantScoped(a.accounts, tenantID)
	return &scoped
}

// WithMaxConcurrency caps how many accounts are fetched at once (for
// example, to stay within the database pool). 0 means no cap.
func (a *BalanceAggregator) WithMaxConcurrency(n int) *BalanceAggregator {
	a.maxConcurrency = n
	return a
}

// WithTimeout bounds each Aggregate call. 0 means only the caller's
// context bounds it.
func (a *BalanceAggregator) WithTimeout(d time.Duration) *BalanceAggregator {
	a.timeout = d
	return a
}

// Aggregate fetches the given accounts concurrently and returns their
// aggregate. Duplicate IDs are fetched and counted once.
//
// On the first worker error, or when ctx is cancelled or times out, the
// remaining workers are cancelled and Aggregate returns the error together
// with whatever was fetched before it (SuccessfulCount < AccountCount).
func (a *BalanceAggregator) Aggregate(
	ctx context.Context,
	accountIDs []string,
) (BalanceSummary, error) {

	ids, err := uniqueAccountIDs(accountIDs)
	if err != nil {
		return BalanceSummary{}, err
	}

	if a.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, a.timeout)
		defer cancel()
	}

	g, gctx := errgroup.WithContext(ctx)
	if a.maxConcurrency > 0 {
		g.SetLimit(a.maxConcurrency)
	}

	// Each worker writes only its own index, and the results are read only
	// after g.Wait(), so no lock is needed and there is no shared map.
	accounts := make([]Account, len(ids))
	fetched := make([]bool, len(ids))

	var (
		metrics        []AccountMetrics
		metricsFetched []bool
	)
	if a.metrics != nil {
		metrics = make([]AccountMetrics, len(ids))
		metricsFetched = make([]bool, len(ids))
	}

	for i, id := range ids {
		g.Go(func() error {
			// A worker queued behind the concurrency limit must not start
			// work the group has already abandoned.
			if err := gctx.Err(); err != nil {
				return err
			}

			account, err := a.accounts.GetByID(gctx, id)
			if err != nil {
				return fmt.Errorf("fetch account %s: %w", id, err)
			}

			accounts[i] = account
			fetched[i] = true

			return nil
		})

		if a.metrics == nil {
			continue
		}

		// Sibling task for the same account: if this fails, the balance
		// worker above (and every other worker) is cancelled too.
		g.Go(func() error {
			if err := gctx.Err(); err != nil {
				return err
			}

			m, err := a.metrics.AccountMetrics(gctx, id)
			if err != nil {
				return fmt.Errorf("fetch metrics %s: %w", id, err)
			}

			m.AccountID = id
			metrics[i] = m
			metricsFetched[i] = true

			return nil
		})
	}

	err = g.Wait()

	summary := summarizeBalances(len(ids), accounts, fetched)
	if a.metrics != nil {
		summary.Metrics = summarizeMetrics(metrics, metricsFetched)
	}

	if err != nil {
		return summary, fmt.Errorf("aggregate balances: %w", err)
	}

	return summary, nil
}

func uniqueAccountIDs(accountIDs []string) ([]string, error) {
	seen := make(map[string]struct{}, len(accountIDs))
	ids := make([]string, 0, len(accountIDs))

	for _, id := range accountIDs {
		if id == "" {
			return nil, fmt.Errorf("aggregate balances: %w: empty id", ErrInvalidAccountID)
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}

	return ids, nil
}

func summarizeBalances(requested int, accounts []Account, fetched []bool) BalanceSummary {
	summary := BalanceSummary{
		AccountCount:      requested,
		BalanceByCurrency: make(map[string]int64),
		Accounts:          make([]Account, 0, requested),
	}

	for i, account := range accounts {
		if !fetched[i] {
			continue
		}

		if summary.SuccessfulCount == 0 || account.Balance < summary.MinBalance {
			summary.MinBalance = account.Balance
		}
		if summary.SuccessfulCount == 0 || account.Balance > summary.MaxBalance {
			summary.MaxBalance = account.Balance
		}

		summary.SuccessfulCount++
		summary.TotalBalance += account.Balance
		summary.BalanceByCurrency[account.Currency] += account.Balance
		summary.Accounts = append(summary.Accounts, account)
	}

	return summary
}

func summarizeMetrics(metrics []AccountMetrics, fetched []bool) *MetricsSummary {
	summary := &MetricsSummary{PerAccount: make([]AccountMetrics, 0, len(metrics))}

	var mostEntries int64 = -1
	for i, m := range metrics {
		if !fetched[i] {
			continue
		}
		summary.FetchedCount++
		summary.EntryCount += m.EntryCount
		summary.DebitVolume += m.DebitVolume
		summary.CreditVolume += m.CreditVolume
		summary.PerAccount = append(summary.PerAccount, m)

		if m.EntryCount > mostEntries && m.EntryCount > 0 {
			mostEntries = m.EntryCount
			summary.MostActiveID = m.AccountID
		}
	}

	return summary
}

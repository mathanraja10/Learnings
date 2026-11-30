package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"ledger-service/internal/domain"
)

// seedTenant creates n USD accounts for a fresh tenant and removes them
// (and, via ON DELETE CASCADE, their ledger entries) after the test.
func seedTenant(t *testing.T, pg *PostgresStore, ctx context.Context, balances ...int64) (tenantID string, ids []string) {
	t.Helper()
	tenantID, _ = newUUID()
	t.Cleanup(func() {
		_, _ = pg.DB.Exec(context.Background(), `DELETE FROM accounts WHERE tenant_id = $1`, tenantID)
	})
	for _, b := range balances {
		id, _ := newUUID()
		if _, err := pg.DB.Exec(ctx,
			`INSERT INTO accounts (id, tenant_id, currency, balance) VALUES ($1, $2, 'USD', $3)`,
			id, tenantID, b); err != nil {
			t.Fatalf("seed account: %v", err)
		}
		ids = append(ids, id)
	}
	return tenantID, ids
}

// W2 D1: every transfer writes a debit and a credit leg atomically with the
// balance change, and the metrics query aggregates them.
func TestPostgresLedger_TransfersWriteEntriesAndMetrics(t *testing.T) {
	pg, ctx := setupTestDB(t)
	if pg == nil {
		return
	}
	tenant, ids := seedTenant(t, pg, ctx, 10_000, 0, 0)
	a, b, c := ids[0], ids[1], ids[2]
	repo := NewPostgresTransferRepository(pg)

	for _, tr := range []struct {
		from, to string
		amount   int64
	}{{a, b, 1_000}, {a, c, 2_500}, {b, c, 400}} {
		if err := repo.Transfer(ctx, domain.TransferRequest{
			TenantID: tenant, FromAccountID: tr.from, ToAccountID: tr.to, Amount: tr.amount,
		}); err != nil {
			t.Fatalf("transfer: %v", err)
		}
	}

	var legs, transfers int
	if err := pg.DB.QueryRow(ctx, `
		SELECT COUNT(*), COUNT(DISTINCT transfer_id) FROM ledger_entries WHERE tenant_id = $1
	`, tenant).Scan(&legs, &transfers); err != nil {
		t.Fatal(err)
	}
	if legs != 6 || transfers != 3 {
		t.Fatalf("want 6 legs over 3 transfers, got %d legs over %d", legs, transfers)
	}

	ledger := NewPostgresLedgerRepository(pg.DB)
	ma, err := ledger.AccountMetrics(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if ma.EntryCount != 2 || ma.DebitCount != 2 || ma.DebitVolume != 3_500 || ma.CreditVolume != 0 {
		t.Fatalf("metrics for A: %+v", ma)
	}
	mb, _ := ledger.AccountMetrics(ctx, b)
	if mb.DebitVolume != 400 || mb.CreditVolume != 1_000 || mb.LastActivityAt == nil {
		t.Fatalf("metrics for B: %+v", mb)
	}

	// Sum of every account's net flow is zero: money is moved, never created.
	var net int64
	if err := pg.DB.QueryRow(ctx, `
		SELECT COALESCE(SUM(CASE direction WHEN 'credit' THEN amount ELSE -amount END), 0)
		FROM ledger_entries WHERE tenant_id = $1
	`, tenant).Scan(&net); err != nil {
		t.Fatal(err)
	}
	if net != 0 {
		t.Fatalf("double-entry invariant broken: net flow %d", net)
	}

	// Full aggregator over Postgres: balances + metrics, concurrently.
	summary, err := domain.NewBalanceAggregator(NewPostgresAccountRepository(pg.DB)).
		WithMetrics(ledger).WithMaxConcurrency(8).WithTimeout(2*time.Second).
		ForTenant(tenant).Aggregate(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	if summary.TotalBalance != 10_000 || summary.Metrics.EntryCount != 6 || summary.Metrics.MostActiveID == "" {
		t.Fatalf("summary: total=%d metrics=%+v", summary.TotalBalance, *summary.Metrics)
	}
	t.Logf("3 transfers -> %d ledger legs; total balance %d preserved; net flow %d; most active %s",
		legs, summary.TotalBalance, net, summary.Metrics.MostActiveID)
}

// W2 D3 tenant isolation at the storage layer: tenant X cannot move tenant
// Y's money, and the failed attempt writes nothing.
func TestPostgresTransfer_RejectsCrossTenant(t *testing.T) {
	pg, ctx := setupTestDB(t)
	if pg == nil {
		return
	}
	_, mine := seedTenant(t, pg, ctx, 500)
	otherTenant, theirs := seedTenant(t, pg, ctx, 500)

	err := NewPostgresTransferRepository(pg).Transfer(ctx, domain.TransferRequest{
		TenantID: otherTenant, FromAccountID: mine[0], ToAccountID: theirs[0], Amount: 100,
	})
	if !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("want ErrNotFound for cross-tenant transfer, got %v", err)
	}

	var balance int64
	var legs int
	_ = pg.DB.QueryRow(ctx, `SELECT balance FROM accounts WHERE id = $1`, mine[0]).Scan(&balance)
	_ = pg.DB.QueryRow(ctx, `SELECT COUNT(*) FROM ledger_entries WHERE account_id = $1`, mine[0]).Scan(&legs)
	if balance != 500 || legs != 0 {
		t.Fatalf("rejected transfer had side effects: balance=%d legs=%d", balance, legs)
	}
}

// insertEntries writes n entries for one account directly, `perTimestamp`
// rows sharing each created_at value, so pagination must break ties by id.
func insertEntries(t *testing.T, pg *PostgresStore, ctx context.Context, tenant, account string, n, perTimestamp int, base time.Time) {
	t.Helper()
	for i := 0; i < n; i++ {
		id, _ := newUUID()
		transfer, _ := newUUID()
		ts := base.Add(time.Duration(i/perTimestamp) * time.Second)
		if _, err := pg.DB.Exec(ctx, `
			INSERT INTO ledger_entries (id, tenant_id, account_id, transfer_id, direction, amount, balance_after, created_at)
			VALUES ($1, $2, $3, $4, 'credit', $5, $6, $7)
		`, id, tenant, account, transfer, int64(i+1), int64(i+1), ts); err != nil {
			t.Fatalf("insert entry: %v", err)
		}
	}
}

// W2 D5: keyset pagination returns every entry exactly once, in
// (created_at DESC, id DESC) order, even when timestamps tie.
func TestPostgresLedger_KeysetPagination(t *testing.T) {
	pg, ctx := setupTestDB(t)
	if pg == nil {
		return
	}
	tenant, ids := seedTenant(t, pg, ctx, 0)
	account := ids[0]
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	insertEntries(t, pg, ctx, tenant, account, 25, 3, base) // ties: 3 rows per timestamp

	ledger := NewPostgresLedgerRepository(pg.DB)
	seen := map[string]bool{}
	var all []domain.LedgerEntry
	var cursor *domain.EntryCursor
	pages := 0

	for {
		page, err := ledger.ListEntries(ctx, domain.EntryQuery{TenantID: tenant, AccountID: account, Limit: 10, After: cursor})
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, e := range page.Entries {
			if seen[e.ID] {
				t.Fatalf("entry %s returned twice", e.ID)
			}
			seen[e.ID] = true
			all = append(all, e)
		}
		t.Logf("page %d: %d entries, has_more=%v", pages, len(page.Entries), page.NextCursor != nil)
		if page.NextCursor == nil {
			break
		}
		// Round-trip through the opaque token exactly like an API client.
		decoded, err := domain.DecodeCursor(domain.EncodeCursor(*page.NextCursor))
		if err != nil {
			t.Fatal(err)
		}
		cursor = &decoded
	}

	if pages != 3 || len(all) != 25 {
		t.Fatalf("want 25 entries over 3 pages, got %d over %d", len(all), pages)
	}
	for i := 1; i < len(all); i++ {
		prev, cur := all[i-1], all[i]
		if cur.CreatedAt.After(prev.CreatedAt) ||
			(cur.CreatedAt.Equal(prev.CreatedAt) && cur.ID >= prev.ID) {
			t.Fatalf("order broken at %d: %v/%s then %v/%s", i, prev.CreatedAt, prev.ID, cur.CreatedAt, cur.ID)
		}
	}
}

// W2 D5: rows inserted while a client is paging do not shift later pages
// (the failure mode of OFFSET pagination).
func TestPostgresLedger_KeysetStableUnderConcurrentInserts(t *testing.T) {
	pg, ctx := setupTestDB(t)
	if pg == nil {
		return
	}
	tenant, ids := seedTenant(t, pg, ctx, 0)
	account := ids[0]
	base := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	insertEntries(t, pg, ctx, tenant, account, 20, 1, base)

	ledger := NewPostgresLedgerRepository(pg.DB)
	first, err := ledger.ListEntries(ctx, domain.EntryQuery{TenantID: tenant, AccountID: account, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}

	// 5 newer entries arrive between page 1 and page 2.
	insertEntries(t, pg, ctx, tenant, account, 5, 1, base.Add(time.Hour))

	second, err := ledger.ListEntries(ctx, domain.EntryQuery{TenantID: tenant, AccountID: account, Limit: 10, After: first.NextCursor})
	if err != nil {
		t.Fatal(err)
	}

	// Page 2 continues exactly where page 1 stopped: amounts 10..1.
	for i, e := range second.Entries {
		if want := int64(10 - i); e.Amount != want {
			t.Fatalf("page 2 entry %d: amount %d, want %d (page shifted)", i, e.Amount, want)
		}
	}

	// What OFFSET 10 would have returned now: it re-reads 5 rows of page 1.
	var offsetFirst int64
	_ = pg.DB.QueryRow(ctx, `
		SELECT amount FROM ledger_entries WHERE account_id = $1
		ORDER BY created_at DESC, id DESC OFFSET 10 LIMIT 1
	`, account).Scan(&offsetFirst)
	t.Logf("keyset page 2 starts at amount %d (correct); OFFSET 10 would start at amount %d (duplicates %d rows)",
		second.Entries[0].Amount, offsetFirst, offsetFirst-second.Entries[0].Amount)
}

func TestPostgresLedger_TenantAndMissingAccount(t *testing.T) {
	pg, ctx := setupTestDB(t)
	if pg == nil {
		return
	}
	_, ids := seedTenant(t, pg, ctx, 0)
	otherTenant, _ := newUUID()
	missing, _ := newUUID()
	ledger := NewPostgresLedgerRepository(pg.DB)

	for name, q := range map[string]domain.EntryQuery{
		"other tenant":    {TenantID: otherTenant, AccountID: ids[0]},
		"missing account": {AccountID: missing},
	} {
		if _, err := ledger.ListEntries(ctx, q); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s: want ErrNotFound, got %v", name, err)
		}
	}

	// An empty history is a valid, final page.
	page, err := ledger.ListEntries(ctx, domain.EntryQuery{AccountID: ids[0]})
	if err != nil || len(page.Entries) != 0 || page.NextCursor != nil {
		t.Fatalf("empty history: page=%+v err=%v", page, err)
	}
}

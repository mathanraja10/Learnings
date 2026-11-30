package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"ledger-service/internal/domain"
)

// PostgresLedgerRepository reads ledger_entries: per-account metrics
// (W2 D1) and keyset-paginated history (W2 D5).
type PostgresLedgerRepository struct {
	db *pgxpool.Pool
}

func NewPostgresLedgerRepository(db *pgxpool.Pool) *PostgresLedgerRepository {
	return &PostgresLedgerRepository{db: db}
}

// AccountMetrics aggregates an account's ledger activity in one index scan.
func (r *PostgresLedgerRepository) AccountMetrics(
	ctx context.Context,
	accountID string,
) (domain.AccountMetrics, error) {

	const query = `
		SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE direction = 'debit'),
			COUNT(*) FILTER (WHERE direction = 'credit'),
			COALESCE(SUM(amount) FILTER (WHERE direction = 'debit'), 0),
			COALESCE(SUM(amount) FILTER (WHERE direction = 'credit'), 0),
			MAX(created_at)
		FROM ledger_entries
		WHERE account_id = $1
	`

	m := domain.AccountMetrics{AccountID: accountID}

	err := r.db.QueryRow(ctx, query, accountID).Scan(
		&m.EntryCount,
		&m.DebitCount,
		&m.CreditCount,
		&m.DebitVolume,
		&m.CreditVolume,
		&m.LastActivityAt,
	)
	if err != nil {
		return domain.AccountMetrics{}, fmt.Errorf("account metrics %s: %w", accountID, err)
	}

	return m, nil
}

// ListEntries returns one page of an account's history, newest first,
// using keyset pagination on (created_at, id).
//
// Why keyset and not OFFSET: OFFSET n makes PostgreSQL read and discard n
// rows (cost grows with page depth), and rows inserted while a client pages
// shift every later page, so entries are skipped or repeated. The keyset
// predicate "(created_at, id) < (cursor)" seeks straight into the
// (account_id, created_at DESC, id DESC) index and is stable under inserts.
func (r *PostgresLedgerRepository) ListEntries(
	ctx context.Context,
	q domain.EntryQuery,
) (domain.EntryPage, error) {

	limit := q.Limit
	if limit <= 0 {
		limit = domain.DefaultPageSize
	}
	if limit > domain.MaxPageSize {
		limit = domain.MaxPageSize
	}

	// The account must exist and belong to the caller's tenant; otherwise
	// the caller learns nothing (404), not even that the account exists.
	var owner string
	err := r.db.QueryRow(ctx, `SELECT tenant_id FROM accounts WHERE id = $1`, q.AccountID).Scan(&owner)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.EntryPage{}, fmt.Errorf("account %s: %w", q.AccountID, domain.ErrNotFound)
		}
		return domain.EntryPage{}, fmt.Errorf("lookup account %s: %w", q.AccountID, err)
	}
	if q.TenantID != "" && owner != q.TenantID {
		return domain.EntryPage{}, fmt.Errorf("account %s: %w", q.AccountID, domain.ErrNotFound)
	}

	const columns = `id, tenant_id, account_id, transfer_id, direction, amount, balance_after, created_at`

	var rows pgx.Rows
	// Fetch one extra row to learn whether another page exists without a
	// separate COUNT(*).
	if q.After == nil {
		rows, err = r.db.Query(ctx, `
			SELECT `+columns+`
			FROM ledger_entries
			WHERE account_id = $1
			ORDER BY created_at DESC, id DESC
			LIMIT $2
		`, q.AccountID, limit+1)
	} else {
		rows, err = r.db.Query(ctx, `
			SELECT `+columns+`
			FROM ledger_entries
			WHERE account_id = $1
			  AND (created_at, id) < ($2::timestamptz, $3::uuid)
			ORDER BY created_at DESC, id DESC
			LIMIT $4
		`, q.AccountID, q.After.CreatedAt, q.After.ID, limit+1)
	}
	if err != nil {
		return domain.EntryPage{}, fmt.Errorf("list entries %s: %w", q.AccountID, err)
	}
	defer rows.Close()

	entries := make([]domain.LedgerEntry, 0, limit+1)
	for rows.Next() {
		var (
			e         domain.LedgerEntry
			direction string
			createdAt time.Time
		)
		if err := rows.Scan(
			&e.ID, &e.TenantID, &e.AccountID, &e.TransferID,
			&direction, &e.Amount, &e.BalanceAfter, &createdAt,
		); err != nil {
			return domain.EntryPage{}, fmt.Errorf("scan entry: %w", err)
		}
		e.Direction = domain.EntryDirection(direction)
		e.CreatedAt = createdAt.UTC()
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return domain.EntryPage{}, fmt.Errorf("iterate entries: %w", err)
	}

	page := domain.EntryPage{Entries: entries}
	if len(entries) > limit {
		page.Entries = entries[:limit]
		last := page.Entries[limit-1]
		page.NextCursor = &domain.EntryCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}

	return page, nil
}

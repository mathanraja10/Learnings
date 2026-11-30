package store

import (
	"context"
	"crypto/rand"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
)

// schemaSQL mirrors migrations/001-003 with IF NOT EXISTS, so tests and a
// fresh development database can be brought up idempotently. Production
// databases should still be migrated with the files in migrations/.
const schemaSQL = `
CREATE TABLE IF NOT EXISTS accounts (
	id UUID PRIMARY KEY,
	tenant_id UUID NOT NULL,
	currency CHAR(3) NOT NULL,
	balance BIGINT NOT NULL DEFAULT 0,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	CONSTRAINT accounts_balance_non_negative CHECK (balance >= 0)
);
CREATE INDEX IF NOT EXISTS idx_accounts_tenant_id ON accounts(tenant_id);

CREATE TABLE IF NOT EXISTS idempotency_keys (
	tenant_id UUID NOT NULL,
	idempotency_key TEXT NOT NULL,
	request_hash TEXT NOT NULL,
	status TEXT NOT NULL,
	response_status INT,
	response_body JSONB,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (tenant_id, idempotency_key)
);

CREATE TABLE IF NOT EXISTS ledger_entries (
	id UUID PRIMARY KEY,
	tenant_id UUID NOT NULL,
	account_id UUID NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	transfer_id UUID NOT NULL,
	direction TEXT NOT NULL CHECK (direction IN ('debit', 'credit')),
	amount BIGINT NOT NULL CHECK (amount > 0),
	balance_after BIGINT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	CONSTRAINT ledger_entries_one_leg_per_direction UNIQUE (transfer_id, direction)
);
CREATE INDEX IF NOT EXISTS idx_ledger_entries_account_keyset
	ON ledger_entries (account_id, created_at DESC, id DESC);
`

// EnsureSchema creates any missing tables and indexes. It is safe to run
// on every start-up and from concurrent tests.
func EnsureSchema(ctx context.Context, db *pgxpool.Pool) error {
	// Serialise concurrent callers (parallel test packages) so two
	// CREATE TABLE IF NOT EXISTS cannot race on the catalog.
	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("ensure schema: begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(727274)`); err != nil {
		return fmt.Errorf("ensure schema: lock: %w", err)
	}
	if _, err := tx.Exec(ctx, schemaSQL); err != nil {
		return fmt.Errorf("ensure schema: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("ensure schema: commit: %w", err)
	}
	return nil
}

// newUUID returns a random (version 4) UUID string.
func newUUID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

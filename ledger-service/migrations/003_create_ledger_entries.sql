-- W2 D1 / D5: double-entry ledger rows. Every transfer writes exactly one
-- debit row (source) and one credit row (destination) in the same database
-- transaction that moves the balances.
CREATE TABLE IF NOT EXISTS ledger_entries (
    id            UUID PRIMARY KEY,
    tenant_id     UUID NOT NULL,
    account_id    UUID NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    transfer_id   UUID NOT NULL,
    direction     TEXT NOT NULL CHECK (direction IN ('debit', 'credit')),
    amount        BIGINT NOT NULL CHECK (amount > 0),
    balance_after BIGINT NOT NULL,
    -- NOW() is the transaction start time, so both rows of one transfer
    -- share a timestamp. Keyset pagination therefore orders by
    -- (created_at, id), never by created_at alone.
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),

    CONSTRAINT ledger_entries_one_leg_per_direction
        UNIQUE (transfer_id, direction)
);

-- Serves both the keyset history query (W2 D5) and the per-account metrics
-- aggregate (W2 D1).
CREATE INDEX IF NOT EXISTS idx_ledger_entries_account_keyset
    ON ledger_entries (account_id, created_at DESC, id DESC);

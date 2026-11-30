package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"ledger-service/internal/domain"
)

type PostgresTransferRepository struct {
	store *PostgresStore
}

func NewPostgresTransferRepository(
	store *PostgresStore,
) *PostgresTransferRepository {
	return &PostgresTransferRepository{
		store: store,
	}
}

func (r *PostgresTransferRepository) Transfer(
	ctx context.Context,
	req domain.TransferRequest,
) error {

	tx, err := r.store.DB.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transfer transaction: %w", err)
	}

	defer func() {
		_ = tx.Rollback(ctx)
	}()

	if err := applyTransfer(ctx, tx, req); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transfer: %w", err)
	}

	return nil
}

// applyTransfer moves the money inside the caller's transaction. It does
// not commit, so callers can make other writes atomic with the transfer.
func applyTransfer(
	ctx context.Context,
	tx pgx.Tx,
	req domain.TransferRequest,
) error {

	// Deterministic Lock Ordering:
	// Always lock accounts in lexicographical order (firstID < secondID)
	// regardless of who is sender or receiver.
	// This prevents AB-BA reciprocal transfer deadlocks.
	firstID, secondID := req.FromAccountID, req.ToAccountID
	if firstID > secondID {
		firstID, secondID = secondID, firstID
	}

	acc1, err := lockAccount(ctx, tx, firstID)
	if err != nil {
		return fmt.Errorf("lock account %s: %w", firstID, err)
	}

	acc2, err := lockAccount(ctx, tx, secondID)
	if err != nil {
		return fmt.Errorf("lock account %s: %w", secondID, err)
	}

	var from, to domain.Account
	if acc1.ID == req.FromAccountID {
		from, to = acc1, acc2
	} else {
		from, to = acc2, acc1
	}

	// Tenant isolation: a tenant may only move money between its own
	// accounts. Another tenant's account is reported as not found, so the
	// API does not reveal which account IDs exist.
	if req.TenantID != "" && (from.TenantID != req.TenantID || to.TenantID != req.TenantID) {
		return fmt.Errorf("account not found for tenant %s: %w", req.TenantID, domain.ErrNotFound)
	}

	if from.Currency != to.Currency {
		return fmt.Errorf(
			"currency mismatch (%s vs %s): %w",
			from.Currency,
			to.Currency,
			domain.ErrConflict,
		)
	}

	if from.Balance < req.Amount {
		return fmt.Errorf(
			"balance %d is less than amount %d: %w",
			from.Balance,
			req.Amount,
			domain.ErrInsufficientFunds,
		)
	}

	newFromBalance := from.Balance - req.Amount
	newToBalance := to.Balance + req.Amount

	_, err = tx.Exec(
		ctx,
		`
		UPDATE accounts
		SET balance = $1,
		    updated_at = NOW()
		WHERE id = $2
		`,
		newFromBalance,
		from.ID,
	)
	if err != nil {
		return fmt.Errorf("debit source account: %w", err)
	}

	_, err = tx.Exec(
		ctx,
		`
		UPDATE accounts
		SET balance = $1,
		    updated_at = NOW()
		WHERE id = $2
		`,
		newToBalance,
		to.ID,
	)
	if err != nil {
		return fmt.Errorf("credit destination account: %w", err)
	}

	// W2: record the double-entry legs in the same transaction, so ledger
	// history and balances can never disagree.
	if err := insertLedgerEntries(ctx, tx, from, to, req.Amount, newFromBalance, newToBalance); err != nil {
		return err
	}

	return nil
}

func insertLedgerEntries(
	ctx context.Context,
	tx pgx.Tx,
	from, to domain.Account,
	amount, fromBalanceAfter, toBalanceAfter int64,
) error {

	transferID, err := newUUID()
	if err != nil {
		return err
	}
	debitID, err := newUUID()
	if err != nil {
		return err
	}
	creditID, err := newUUID()
	if err != nil {
		return err
	}

	_, err = tx.Exec(
		ctx,
		`
		INSERT INTO ledger_entries
			(id, tenant_id, account_id, transfer_id, direction, amount, balance_after)
		VALUES
			($1, $2, $3, $4, 'debit',  $5, $6),
			($7, $8, $9, $4, 'credit', $5, $10)
		`,
		debitID, from.TenantID, from.ID, transferID, amount, fromBalanceAfter,
		creditID, to.TenantID, to.ID, toBalanceAfter,
	)
	if err != nil {
		return fmt.Errorf("insert ledger entries: %w", err)
	}

	return nil
}

func lockAccount(
	ctx context.Context,
	tx pgx.Tx,
	accountID string,
) (domain.Account, error) {

	const query = `
		SELECT id, tenant_id, currency, balance
		FROM accounts
		WHERE id = $1
		FOR UPDATE
	`

	var account domain.Account

	err := tx.QueryRow(
		ctx,
		query,
		accountID,
	).Scan(
		&account.ID,
		&account.TenantID,
		&account.Currency,
		&account.Balance,
	)

	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Account{}, domain.ErrNotFound
		}

		return domain.Account{}, fmt.Errorf(
			"query account: %w",
			err,
		)
	}

	return account, nil
}

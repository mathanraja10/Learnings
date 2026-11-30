package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"ledger-service/internal/domain"
)

// TransferIdempotent reserves the idempotency key, applies the transfer and
// stores the result in ONE transaction, so the transfer runs exactly once
// per (tenant, key) however many requests race on it.
//
// The reservation is INSERT ... ON CONFLICT DO NOTHING on the
// (tenant_id, idempotency_key) primary key. When another transaction has
// already inserted the same key, PostgreSQL makes this INSERT wait on the
// unique index until that transaction ends:
//
//   - it commits: the INSERT does nothing (0 rows), and we read back the
//     committed result and replay it, without touching any account;
//   - it rolls back (the transfer failed): the INSERT succeeds and this
//     request owns the key, so a failed attempt never consumes the key.
//
// Because the key row is only ever committed together with the completed
// transfer, there is no window in which two requests can both see "key
// does not exist" and both move money.
func (r *PostgresTransferRepository) TransferIdempotent(
	ctx context.Context,
	req domain.TransferRequest,
	requestHash string,
	success domain.TransferResult,
) (domain.TransferResult, error) {

	tx, err := r.store.DB.Begin(ctx)
	if err != nil {
		return domain.TransferResult{}, fmt.Errorf("begin idempotent transfer transaction: %w", err)
	}

	defer func() {
		_ = tx.Rollback(ctx)
	}()

	tenantID, err := idempotencyTenant(ctx, tx, req)
	if err != nil {
		return domain.TransferResult{}, err
	}

	tag, err := tx.Exec(
		ctx,
		`
		INSERT INTO idempotency_keys (
			tenant_id,
			idempotency_key,
			request_hash,
			status
		)
		VALUES ($1, $2, $3, 'processing')
		ON CONFLICT (tenant_id, idempotency_key) DO NOTHING
		`,
		tenantID,
		req.IdempotencyKey,
		requestHash,
	)
	if err != nil {
		return domain.TransferResult{}, fmt.Errorf("reserve idempotency key: %w", err)
	}

	if tag.RowsAffected() == 0 {
		return replayIdempotentTransfer(ctx, tx, tenantID, req.IdempotencyKey, requestHash)
	}

	// This request owns the key: move the money in the same transaction.
	if err := applyTransfer(ctx, tx, req); err != nil {
		return domain.TransferResult{}, err
	}

	// RETURNING gives back the body as JSONB stores it, so the first
	// response and every replay are byte-for-byte identical.
	result := domain.TransferResult{StatusCode: success.StatusCode}

	err = tx.QueryRow(
		ctx,
		`
		UPDATE idempotency_keys
		SET status = 'completed',
		    response_status = $1,
		    response_body = $2
		WHERE tenant_id = $3
		  AND idempotency_key = $4
		RETURNING response_body
		`,
		success.StatusCode,
		success.Body,
		tenantID,
		req.IdempotencyKey,
	).Scan(&result.Body)
	if err != nil {
		return domain.TransferResult{}, fmt.Errorf("complete idempotency key: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.TransferResult{}, fmt.Errorf("commit idempotent transfer: %w", err)
	}

	return result, nil
}

// idempotencyTenant returns the tenant that scopes the idempotency key: the
// request's tenant if it names one, otherwise the source account's tenant.
func idempotencyTenant(
	ctx context.Context,
	tx pgx.Tx,
	req domain.TransferRequest,
) (string, error) {

	if req.TenantID != "" {
		return req.TenantID, nil
	}

	var tenantID string

	err := tx.QueryRow(
		ctx,
		`SELECT tenant_id FROM accounts WHERE id = $1`,
		req.FromAccountID,
	).Scan(&tenantID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("source account %s: %w", req.FromAccountID, domain.ErrNotFound)
		}
		return "", fmt.Errorf("resolve idempotency tenant: %w", err)
	}

	return tenantID, nil
}

// replayIdempotentTransfer returns the stored result for a key that another
// transaction has already committed.
func replayIdempotentTransfer(
	ctx context.Context,
	tx pgx.Tx,
	tenantID string,
	key string,
	requestHash string,
) (domain.TransferResult, error) {

	var (
		storedHash   string
		storedStatus string
		result       domain.TransferResult
	)

	// READ COMMITTED takes a fresh snapshot per statement, so this sees the
	// row whose commit the INSERT above waited for.
	err := tx.QueryRow(
		ctx,
		`
		SELECT
			request_hash,
			status,
			COALESCE(response_status, 0),
			COALESCE(response_body, '{}'::jsonb)
		FROM idempotency_keys
		WHERE tenant_id = $1
		  AND idempotency_key = $2
		`,
		tenantID,
		key,
	).Scan(
		&storedHash,
		&storedStatus,
		&result.StatusCode,
		&result.Body,
	)
	if err != nil {
		return domain.TransferResult{}, fmt.Errorf("read idempotency key: %w", err)
	}

	if storedHash != requestHash {
		return domain.TransferResult{}, fmt.Errorf(
			"idempotency key %s reused with different request payload: %w",
			key,
			domain.ErrConflict,
		)
	}

	// Only a row written outside TransferIdempotent can be committed while
	// still "processing"; it has no result to replay.
	if storedStatus != "completed" {
		return domain.TransferResult{}, fmt.Errorf(
			"transfer with idempotency key %s is already processing: %w",
			key,
			domain.ErrConflict,
		)
	}

	result.Replayed = true

	return result, nil
}

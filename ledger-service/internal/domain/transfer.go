package domain

import (
	"context"
	"errors"
	"fmt"
)

type TransferRequest struct {
	TenantID       string `json:"tenant_id,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	FromAccountID  string `json:"from_account_id"`
	ToAccountID    string `json:"to_account_id"`
	Amount         int64  `json:"amount"`
}

type TransferRepository interface {
	Transfer(ctx context.Context, req TransferRequest) error
}

// TransferResult is the outcome of a transfer. For idempotent requests it
// is the response that was stored with the key, and Replayed reports whether
// it was returned from the store instead of executing the transfer.
type TransferResult struct {
	StatusCode int
	Body       []byte
	Replayed   bool
}

// IdempotentTransferRepository is implemented by repositories that can
// reserve an idempotency key, apply the transfer and store the result
// atomically (in one database transaction). When the transfer repository
// implements it, TransferService uses it for every request that carries an
// idempotency key, so the exactly-once guarantee comes from the database
// rather than from separate check-then-act calls.
type IdempotentTransferRepository interface {
	TransferIdempotent(
		ctx context.Context,
		req TransferRequest,
		requestHash string,
		success TransferResult,
	) (TransferResult, error)
}

// TransferCompletedResult is the response stored for, and replayed to,
// every successful idempotent transfer.
func TransferCompletedResult() TransferResult {
	return TransferResult{
		StatusCode: 200,
		Body:       []byte(`{"status":"completed","message":"transfer completed successfully"}`),
	}
}

type TransferService struct {
	repo        TransferRepository
	idempotency IdempotencyRepository
	notifier    Notifier
}

func NewTransferService(
	repo TransferRepository,
) *TransferService {
	return &TransferService{
		repo: repo,
	}
}

func (s *TransferService) WithIdempotency(
	idempotency IdempotencyRepository,
) *TransferService {
	s.idempotency = idempotency
	return s
}

func (s *TransferService) WithNotifier(
	notifier Notifier,
) *TransferService {
	s.notifier = notifier
	return s
}

func (s *TransferService) Transfer(
	ctx context.Context,
	req TransferRequest,
) error {
	_, err := s.TransferWithResult(ctx, req)
	return err
}

// TransferWithResult executes the transfer and returns its result. A
// request carrying an idempotency key that was already completed returns
// the stored result with Replayed set, and moves no money.
func (s *TransferService) TransferWithResult(
	ctx context.Context,
	req TransferRequest,
) (TransferResult, error) {

	if req.Amount <= 0 {
		return TransferResult{}, fmt.Errorf(
			"transfer amount must be positive: %d",
			req.Amount,
		)
	}

	if req.FromAccountID == req.ToAccountID {
		return TransferResult{}, fmt.Errorf(
			"source and destination accounts must be different: %w",
			ErrConflict,
		)
	}

	var (
		result TransferResult
		err    error
	)

	atomicRepo, hasAtomic := s.repo.(IdempotentTransferRepository)

	switch {
	case req.IdempotencyKey != "" && hasAtomic:
		result, err = s.transferAtomicIdempotent(ctx, atomicRepo, req)
	case req.IdempotencyKey != "" && s.idempotency != nil:
		result, err = s.transferWithIdempotency(ctx, req)
	default:
		err = s.repo.Transfer(ctx, req)
		result = TransferCompletedResult()
	}

	if err != nil {
		return TransferResult{}, err
	}

	// A replay moved no money, so it must not notify again.
	if s.notifier != nil && !result.Replayed {
		if err := s.notifier.Notify(
			ctx,
			fmt.Sprintf(
				"transfer completed: %s -> %s amount=%d",
				req.FromAccountID,
				req.ToAccountID,
				req.Amount,
			),
		); err != nil {
			return TransferResult{}, fmt.Errorf("notify transfer: %w", err)
		}
	}

	return result, nil
}

// transferRequestHash fingerprints the parts of a request that define the
// logical transfer, so a key reused with a different payload is detected.
func transferRequestHash(req TransferRequest) (string, error) {
	type transferPayload struct {
		FromAccountID string `json:"from_account_id"`
		ToAccountID   string `json:"to_account_id"`
		Amount        int64  `json:"amount"`
	}

	return HashRequest(transferPayload{
		FromAccountID: req.FromAccountID,
		ToAccountID:   req.ToAccountID,
		Amount:        req.Amount,
	})
}

func (s *TransferService) transferAtomicIdempotent(
	ctx context.Context,
	repo IdempotentTransferRepository,
	req TransferRequest,
) (TransferResult, error) {

	reqHash, err := transferRequestHash(req)
	if err != nil {
		return TransferResult{}, fmt.Errorf("hash transfer request: %w", err)
	}

	return repo.TransferIdempotent(ctx, req, reqHash, TransferCompletedResult())
}

// transferWithIdempotency is the fallback for transfer repositories that
// cannot reserve the key and transfer in one transaction. Exactly-once
// relies on IdempotencyRepository.Create rejecting a duplicate key, so a
// concurrent duplicate gets ErrConflict rather than the stored result.
func (s *TransferService) transferWithIdempotency(
	ctx context.Context,
	req TransferRequest,
) (TransferResult, error) {

	reqHash, err := transferRequestHash(req)
	if err != nil {
		return TransferResult{}, fmt.Errorf("hash transfer request: %w", err)
	}

	existing, err := s.idempotency.Get(ctx, req.TenantID, req.IdempotencyKey)
	if err != nil {
		return TransferResult{}, fmt.Errorf("get idempotency record: %w", err)
	}

	if existing != nil {
		// Same key + different request = 409 Conflict
		if existing.RequestHash != reqHash {
			return TransferResult{}, fmt.Errorf(
				"idempotency key %s reused with different request payload: %w",
				req.IdempotencyKey,
				ErrConflict,
			)
		}

		// Completed -> return saved response (idempotent replay)
		if existing.Status == "completed" {
			return TransferResult{
				StatusCode: existing.ResponseStatus,
				Body:       existing.ResponseBody,
				Replayed:   true,
			}, nil
		}

		// Currently processing
		return TransferResult{}, fmt.Errorf(
			"transfer with idempotency key %s is already processing: %w",
			req.IdempotencyKey,
			ErrConflict,
		)
	}

	// Record initial "processing" status
	err = s.idempotency.Create(ctx, IdempotencyRecord{
		TenantID:    req.TenantID,
		Key:         req.IdempotencyKey,
		RequestHash: reqHash,
		Status:      "processing",
	})
	if err != nil {
		if errors.Is(err, ErrConflict) {
			return TransferResult{}, fmt.Errorf("concurrent request with same idempotency key: %w", ErrConflict)
		}
		return TransferResult{}, fmt.Errorf("create idempotency record: %w", err)
	}

	// Perform actual transfer transaction
	if err := s.repo.Transfer(ctx, req); err != nil {
		return TransferResult{}, err
	}

	result := TransferCompletedResult()

	// Mark completed
	_ = s.idempotency.Complete(
		ctx,
		req.TenantID,
		req.IdempotencyKey,
		result.StatusCode,
		result.Body,
	)

	return result, nil
}

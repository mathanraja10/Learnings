package http

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"ledger-service/internal/domain"
)

type mockTransferRepo struct {
	transferFn func(ctx context.Context, req domain.TransferRequest) error
}

func (m *mockTransferRepo) Transfer(ctx context.Context, req domain.TransferRequest) error {
	if m.transferFn != nil {
		return m.transferFn(ctx, req)
	}
	return nil
}

func TestTransferHandler(t *testing.T) {
	t.Run("MethodNotAllowed", func(t *testing.T) {
		service := domain.NewTransferService(&mockTransferRepo{})
		handler := NewHandler(service)

		req := httptest.NewRequest(http.MethodGet, "/transfers", nil)
		rec := httptest.NewRecorder()

		handler.Transfer(rec, req)

		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("expected status 405, got %d", rec.Code)
		}
	})

	t.Run("InvalidJSON", func(t *testing.T) {
		service := domain.NewTransferService(&mockTransferRepo{})
		handler := NewHandler(service)

		req := httptest.NewRequest(http.MethodPost, "/transfers", bytes.NewBufferString("invalid json"))
		req.Header.Set(IdempotencyKeyHeader, "key-invalid-json")
		rec := httptest.NewRecorder()

		handler.Transfer(rec, req)

		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected status 400, got %d", rec.Code)
		}
	})

	t.Run("InsufficientFundsMappedTo422", func(t *testing.T) {
		repo := &mockTransferRepo{
			transferFn: func(ctx context.Context, req domain.TransferRequest) error {
				return domain.ErrInsufficientFunds
			},
		}
		service := domain.NewTransferService(repo)
		handler := NewHandler(service)

		body, _ := json.Marshal(transferRequest{
			FromAccountID: "acc_1",
			ToAccountID:   "acc_2",
			Amount:        5000,
		})
		req := httptest.NewRequest(http.MethodPost, "/transfers", bytes.NewReader(body))
		req.Header.Set(IdempotencyKeyHeader, t.Name())
		rec := httptest.NewRecorder()

		handler.Transfer(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected status 422, got %d", rec.Code)
		}
	})

	t.Run("NotFoundMappedTo404", func(t *testing.T) {
		repo := &mockTransferRepo{
			transferFn: func(ctx context.Context, req domain.TransferRequest) error {
				return domain.ErrNotFound
			},
		}
		service := domain.NewTransferService(repo)
		handler := NewHandler(service)

		body, _ := json.Marshal(transferRequest{
			FromAccountID: "acc_missing",
			ToAccountID:   "acc_2",
			Amount:        500,
		})
		req := httptest.NewRequest(http.MethodPost, "/transfers", bytes.NewReader(body))
		req.Header.Set(IdempotencyKeyHeader, t.Name())
		rec := httptest.NewRecorder()

		handler.Transfer(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Fatalf("expected status 404, got %d", rec.Code)
		}
	})

	t.Run("ConflictMappedTo409", func(t *testing.T) {
		service := domain.NewTransferService(&mockTransferRepo{})
		handler := NewHandler(service)

		// Self transfer returns ErrConflict from domain
		body, _ := json.Marshal(transferRequest{
			FromAccountID: "acc_1",
			ToAccountID:   "acc_1",
			Amount:        500,
		})
		req := httptest.NewRequest(http.MethodPost, "/transfers", bytes.NewReader(body))
		req.Header.Set(IdempotencyKeyHeader, t.Name())
		rec := httptest.NewRecorder()

		handler.Transfer(rec, req)

		if rec.Code != http.StatusConflict {
			t.Fatalf("expected status 409, got %d", rec.Code)
		}
	})

	t.Run("SuccessReturns200", func(t *testing.T) {
		service := domain.NewTransferService(&mockTransferRepo{})
		handler := NewHandler(service)

		body, _ := json.Marshal(transferRequest{
			FromAccountID: "acc_1",
			ToAccountID:   "acc_2",
			Amount:        500,
		})
		req := httptest.NewRequest(http.MethodPost, "/transfers", bytes.NewReader(body))
		req.Header.Set(IdempotencyKeyHeader, t.Name())
		rec := httptest.NewRecorder()

		handler.Transfer(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d", rec.Code)
		}
	})
}

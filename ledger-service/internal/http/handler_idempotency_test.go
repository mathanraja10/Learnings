package http

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ledger-service/internal/domain"
)

// countingTransferRepo counts how many times the service reached the
// repository, so contract tests can assert that rejected requests never
// touched the ledger.
type countingTransferRepo struct {
	calls atomic.Int64
}

func (r *countingTransferRepo) Transfer(ctx context.Context, req domain.TransferRequest) error {
	r.calls.Add(1)
	return nil
}

func postTransfer(t *testing.T, handler *Handler, key string, setKey bool) *httptest.ResponseRecorder {
	t.Helper()

	body, _ := json.Marshal(transferRequest{
		FromAccountID: "acc_1",
		ToAccountID:   "acc_2",
		Amount:        500,
	})

	req := httptest.NewRequest(http.MethodPost, "/transfers", bytes.NewReader(body))
	if setKey {
		req.Header.Set(IdempotencyKeyHeader, key)
	}

	rec := httptest.NewRecorder()
	handler.Transfer(rec, req)

	return rec
}

func TestTransferHandler_IdempotencyKeyContract(t *testing.T) {
	tests := []struct {
		name       string
		key        string
		setKey     bool
		wantStatus int
		wantError  string
	}{
		{name: "MissingKeyRejected", setKey: false, wantStatus: http.StatusBadRequest, wantError: "Idempotency-Key header is required"},
		{name: "EmptyKeyRejected", key: "", setKey: true, wantStatus: http.StatusBadRequest, wantError: "Idempotency-Key header is required"},
		{name: "KeyWithSpaceRejected", key: "my key", setKey: true, wantStatus: http.StatusBadRequest, wantError: "visible ASCII"},
		{name: "KeyWithNonASCIIRejected", key: "clé-123", setKey: true, wantStatus: http.StatusBadRequest, wantError: "visible ASCII"},
		{name: "KeyTooLongRejected", key: strings.Repeat("k", maxIdempotencyKeyLength+1), setKey: true, wantStatus: http.StatusBadRequest, wantError: "at most 255"},
		{name: "MaxLengthKeyAccepted", key: strings.Repeat("k", maxIdempotencyKeyLength), setKey: true, wantStatus: http.StatusOK},
		{name: "UUIDKeyAccepted", key: "3f2c8a8e-6a8b-4c1e-9d1f-1a2b3c4d5e6f", setKey: true, wantStatus: http.StatusOK},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			repo := &countingTransferRepo{}
			handler := NewHandler(domain.NewTransferService(repo))

			rec := postTransfer(t, handler, tc.key, tc.setKey)

			if rec.Code != tc.wantStatus {
				t.Fatalf("expected status %d, got %d (body %s)", tc.wantStatus, rec.Code, rec.Body.String())
			}

			if tc.wantStatus == http.StatusBadRequest {
				if !strings.Contains(rec.Body.String(), tc.wantError) {
					t.Fatalf("expected error containing %q, got %s", tc.wantError, rec.Body.String())
				}
				if calls := repo.calls.Load(); calls != 0 {
					t.Fatalf("rejected request reached the repository %d times", calls)
				}
			}
		})
	}
}

// replayingRepo implements domain.IdempotentTransferRepository and replays
// every request after the first for the same key.
type replayingRepo struct {
	seen map[string]bool
}

func (r *replayingRepo) Transfer(ctx context.Context, req domain.TransferRequest) error {
	return nil
}

func (r *replayingRepo) TransferIdempotent(
	ctx context.Context,
	req domain.TransferRequest,
	requestHash string,
	success domain.TransferResult,
) (domain.TransferResult, error) {
	if r.seen[req.IdempotencyKey] {
		success.Replayed = true
		return success, nil
	}
	r.seen[req.IdempotencyKey] = true
	return success, nil
}

func TestTransferHandler_ReplayReturnsOriginalResponse(t *testing.T) {
	handler := NewHandler(domain.NewTransferService(&replayingRepo{seen: map[string]bool{}}))

	first := postTransfer(t, handler, "key-replay", true)
	second := postTransfer(t, handler, "key-replay", true)

	if first.Code != http.StatusOK || second.Code != http.StatusOK {
		t.Fatalf("expected 200/200, got %d/%d", first.Code, second.Code)
	}
	if first.Header().Get(IdempotentReplayedHeader) != "" {
		t.Fatalf("first response must not be marked as replayed")
	}
	if second.Header().Get(IdempotentReplayedHeader) != "true" {
		t.Fatalf("second response must carry %s: true", IdempotentReplayedHeader)
	}
	if first.Body.String() != second.Body.String() {
		t.Fatalf("replayed body differs:\nfirst:  %s\nsecond: %s", first.Body.String(), second.Body.String())
	}
}

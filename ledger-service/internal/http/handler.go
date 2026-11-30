package http

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"ledger-service/internal/domain"
	"ledger-service/internal/requestctx"
)

const (
	// IdempotencyKeyHeader names the request header that identifies one
	// logical transfer. It is required on POST /transfers.
	IdempotencyKeyHeader = "Idempotency-Key"

	// IdempotentReplayedHeader is set to "true" on a response that was
	// replayed from an earlier request with the same key.
	IdempotentReplayedHeader = "Idempotent-Replayed"

	maxIdempotencyKeyLength = 255
)

type Handler struct {
	transferService *domain.TransferService
	aggregator      *domain.BalanceAggregator
	ledger          domain.LedgerReader
}

func NewHandler(
	transferService *domain.TransferService,
) *Handler {
	return &Handler{
		transferService: transferService,
	}
}

type healthResponse struct {
	Status string `json:"status"`
}

type transferRequest struct {
	FromAccountID string `json:"from_account_id"`
	ToAccountID   string `json:"to_account_id"`
	Amount        int64  `json:"amount"`
}

type transferResponse struct {
	Status  string `json:"status"`
	Message string `json:"message,omitempty"`
}

type errorResponse struct {
	Error         string `json:"error"`
	CorrelationID string `json:"correlation_id,omitempty"`
}

func (h *Handler) writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func (h *Handler) writeError(w http.ResponseWriter, status int, message string) {
	// The CorrelationID middleware has already set the response header.
	h.writeJSON(w, status, errorResponse{
		Error:         message,
		CorrelationID: w.Header().Get(CorrelationIDHeader),
	})
}

func (h *Handler) Health(
	w http.ResponseWriter,
	r *http.Request,
) {
	_ = r.Context()

	h.writeJSON(w, http.StatusOK, healthResponse{
		Status: "ok",
	})
}

func (h *Handler) Transfer(
	w http.ResponseWriter,
	r *http.Request,
) {
	if r.Method != http.MethodPost {
		h.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	idempotencyKey := r.Header.Get(IdempotencyKeyHeader)
	if err := validateIdempotencyKey(idempotencyKey); err != nil {
		h.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req transferRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		// W2 D3: MaxBodyBytes middleware caps the body; exceeding it
		// surfaces here as *http.MaxBytesError.
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			h.writeError(w, http.StatusRequestEntityTooLarge,
				fmt.Sprintf("request body exceeds %d bytes", tooLarge.Limit))
			return
		}
		h.writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	domainReq := domain.TransferRequest{
		// Set by the RequireTenant middleware (W2 D3); empty when the
		// handler is used without it, e.g. in unit tests.
		TenantID:       requestctx.TenantID(r.Context()),
		IdempotencyKey: idempotencyKey,
		FromAccountID:  req.FromAccountID,
		ToAccountID:    req.ToAccountID,
		Amount:         req.Amount,
	}

	result, err := h.transferService.TransferWithResult(r.Context(), domainReq)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrNotFound):
			h.writeError(w, http.StatusNotFound, err.Error())
		case errors.Is(err, domain.ErrInsufficientFunds):
			h.writeError(w, http.StatusUnprocessableEntity, err.Error())
		case errors.Is(err, domain.ErrConflict):
			h.writeError(w, http.StatusConflict, err.Error())
		default:
			h.writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}

	if result.Replayed {
		w.Header().Set(IdempotentReplayedHeader, "true")
	}

	if len(result.Body) == 0 || result.StatusCode == 0 {
		h.writeJSON(w, http.StatusOK, transferResponse{
			Status:  "completed",
			Message: "transfer completed successfully",
		})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(result.StatusCode)
	_, _ = w.Write(result.Body)
}

// validateIdempotencyKey enforces the API contract: the key is required,
// at most 255 characters, and made only of visible ASCII (no spaces or
// control characters), e.g. a UUID.
func validateIdempotencyKey(key string) error {
	if key == "" {
		return fmt.Errorf("%s header is required", IdempotencyKeyHeader)
	}

	if len(key) > maxIdempotencyKeyLength {
		return fmt.Errorf(
			"%s header must be at most %d characters",
			IdempotencyKeyHeader,
			maxIdempotencyKeyLength,
		)
	}

	for i := 0; i < len(key); i++ {
		if key[i] < 0x21 || key[i] > 0x7e {
			return fmt.Errorf(
				"%s header must contain only visible ASCII characters",
				IdempotencyKeyHeader,
			)
		}
	}

	return nil
}

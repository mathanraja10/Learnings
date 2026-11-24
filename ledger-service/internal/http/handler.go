package http

import (
	"encoding/json"
	"errors"
	"net/http"

	"ledger-service/internal/domain"
)

type Handler struct {
	transferService *domain.TransferService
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
	Error string `json:"error"`
}

func (h *Handler) writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func (h *Handler) writeError(w http.ResponseWriter, status int, message string) {
	h.writeJSON(w, status, errorResponse{Error: message})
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

	var req transferRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.writeError(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}

	domainReq := domain.TransferRequest{
		FromAccountID: req.FromAccountID,
		ToAccountID:   req.ToAccountID,
		Amount:        req.Amount,
	}

	err := h.transferService.Transfer(r.Context(), domainReq)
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

	h.writeJSON(w, http.StatusOK, transferResponse{
		Status:  "completed",
		Message: "transfer completed successfully",
	})
}

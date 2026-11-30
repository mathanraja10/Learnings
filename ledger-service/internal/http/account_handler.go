package http

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"ledger-service/internal/domain"
	"ledger-service/internal/requestctx"
)

const maxSummaryAccounts = 100

// WithAggregator enables GET /accounts/summary (W2 D1).
func (h *Handler) WithAggregator(a *domain.BalanceAggregator) *Handler {
	h.aggregator = a
	return h
}

// WithLedger enables GET /accounts/{id}/entries (W2 D5).
func (h *Handler) WithLedger(l domain.LedgerReader) *Handler {
	h.ledger = l
	return h
}

// ---------------------------------------------------------------------------
// GET /accounts/summary?ids=a,b,c   (W2 D1)
// ---------------------------------------------------------------------------

type accountMetricsJSON struct {
	EntryCount     int64      `json:"entry_count"`
	DebitCount     int64      `json:"debit_count"`
	CreditCount    int64      `json:"credit_count"`
	DebitVolume    int64      `json:"debit_volume"`
	CreditVolume   int64      `json:"credit_volume"`
	LastActivityAt *time.Time `json:"last_activity_at"`
}

type accountSummaryJSON struct {
	ID       string              `json:"id"`
	Currency string              `json:"currency"`
	Balance  int64               `json:"balance"`
	Metrics  *accountMetricsJSON `json:"metrics,omitempty"`
}

type summaryResponse struct {
	AccountCount      int                  `json:"account_count"`
	TotalBalance      int64                `json:"total_balance"`
	BalanceByCurrency map[string]int64     `json:"balance_by_currency"`
	MinBalance        int64                `json:"min_balance"`
	MaxBalance        int64                `json:"max_balance"`
	EntryCount        int64                `json:"entry_count"`
	DebitVolume       int64                `json:"debit_volume"`
	CreditVolume      int64                `json:"credit_volume"`
	MostActiveAccount string               `json:"most_active_account,omitempty"`
	DurationMS        float64              `json:"duration_ms"`
	Accounts          []accountSummaryJSON `json:"accounts"`
}

func (h *Handler) AccountSummary(w http.ResponseWriter, r *http.Request) {
	if h.aggregator == nil {
		h.writeError(w, http.StatusNotImplemented, "account summary is not configured")
		return
	}

	ids := parseIDs(r)
	if len(ids) == 0 {
		h.writeError(w, http.StatusBadRequest, "query parameter ids is required (ids=a,b,c)")
		return
	}
	if len(ids) > maxSummaryAccounts {
		h.writeError(w, http.StatusBadRequest, "at most 100 account ids per request")
		return
	}
	for _, id := range ids {
		if !domain.IsUUID(id) {
			h.writeError(w, http.StatusBadRequest, "account id must be a UUID: "+id)
			return
		}
	}

	started := time.Now()
	tenantID := requestctx.TenantID(r.Context())

	summary, err := h.aggregator.ForTenant(tenantID).Aggregate(r.Context(), ids)
	if err != nil {
		requestctx.Logger(r.Context()).Warn("account summary failed",
			"error", err.Error(),
			"requested", summary.AccountCount,
			"fetched_before_cancel", summary.SuccessfulCount,
		)
		h.writeDomainError(w, err)
		return
	}

	resp := summaryResponse{
		AccountCount:      summary.AccountCount,
		TotalBalance:      summary.TotalBalance,
		BalanceByCurrency: summary.BalanceByCurrency,
		MinBalance:        summary.MinBalance,
		MaxBalance:        summary.MaxBalance,
		DurationMS:        float64(time.Since(started).Microseconds()) / 1000,
		Accounts:          make([]accountSummaryJSON, 0, len(summary.Accounts)),
	}

	byID := map[string]domain.AccountMetrics{}
	if summary.Metrics != nil {
		resp.EntryCount = summary.Metrics.EntryCount
		resp.DebitVolume = summary.Metrics.DebitVolume
		resp.CreditVolume = summary.Metrics.CreditVolume
		resp.MostActiveAccount = summary.Metrics.MostActiveID
		for _, m := range summary.Metrics.PerAccount {
			byID[m.AccountID] = m
		}
	}

	for _, a := range summary.Accounts {
		item := accountSummaryJSON{ID: a.ID, Currency: a.Currency, Balance: a.Balance}
		if m, ok := byID[a.ID]; ok {
			item.Metrics = &accountMetricsJSON{
				EntryCount:     m.EntryCount,
				DebitCount:     m.DebitCount,
				CreditCount:    m.CreditCount,
				DebitVolume:    m.DebitVolume,
				CreditVolume:   m.CreditVolume,
				LastActivityAt: m.LastActivityAt,
			}
		}
		resp.Accounts = append(resp.Accounts, item)
	}

	h.writeJSON(w, http.StatusOK, resp)
}

// parseIDs accepts ?ids=a,b,c and/or repeated ?id=a&id=b.
func parseIDs(r *http.Request) []string {
	q := r.URL.Query()
	var ids []string
	for _, v := range q["ids"] {
		for _, id := range strings.Split(v, ",") {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
	}
	for _, id := range q["id"] {
		if id = strings.TrimSpace(id); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// ---------------------------------------------------------------------------
// GET /accounts/{id}/entries?limit=20&cursor=...   (W2 D5)
// ---------------------------------------------------------------------------

type entryJSON struct {
	ID           string    `json:"id"`
	TransferID   string    `json:"transfer_id"`
	Direction    string    `json:"direction"`
	Amount       int64     `json:"amount"`
	BalanceAfter int64     `json:"balance_after"`
	CreatedAt    time.Time `json:"created_at"`
}

type entriesResponse struct {
	AccountID  string      `json:"account_id"`
	Entries    []entryJSON `json:"entries"`
	NextCursor *string     `json:"next_cursor"`
	HasMore    bool        `json:"has_more"`
}

func (h *Handler) AccountEntries(w http.ResponseWriter, r *http.Request) {
	if h.ledger == nil {
		h.writeError(w, http.StatusNotImplemented, "ledger history is not configured")
		return
	}

	accountID := r.PathValue("id")
	if !domain.IsUUID(accountID) {
		h.writeError(w, http.StatusBadRequest, "account id must be a UUID")
		return
	}

	limit := domain.DefaultPageSize
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > domain.MaxPageSize {
			h.writeError(w, http.StatusBadRequest, "limit must be an integer between 1 and 100")
			return
		}
		limit = n
	}

	query := domain.EntryQuery{
		TenantID:  requestctx.TenantID(r.Context()),
		AccountID: accountID,
		Limit:     limit,
	}

	if raw := r.URL.Query().Get("cursor"); raw != "" {
		cursor, err := domain.DecodeCursor(raw)
		if err != nil {
			h.writeError(w, http.StatusBadRequest, "invalid cursor")
			return
		}
		query.After = &cursor
	}

	page, err := h.ledger.ListEntries(r.Context(), query)
	if err != nil {
		h.writeDomainError(w, err)
		return
	}

	resp := entriesResponse{
		AccountID: accountID,
		Entries:   make([]entryJSON, 0, len(page.Entries)),
		HasMore:   page.NextCursor != nil,
	}
	for _, e := range page.Entries {
		resp.Entries = append(resp.Entries, entryJSON{
			ID:           e.ID,
			TransferID:   e.TransferID,
			Direction:    string(e.Direction),
			Amount:       e.Amount,
			BalanceAfter: e.BalanceAfter,
			CreatedAt:    e.CreatedAt,
		})
	}
	if page.NextCursor != nil {
		token := domain.EncodeCursor(*page.NextCursor)
		resp.NextCursor = &token
	}

	h.writeJSON(w, http.StatusOK, resp)
}

// writeDomainError maps wrapped domain and context errors to HTTP statuses.
func (h *Handler) writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		h.writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, domain.ErrInvalidAccountID), errors.Is(err, domain.ErrInvalidCursor):
		h.writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, domain.ErrInsufficientFunds):
		h.writeError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, domain.ErrConflict):
		h.writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		h.writeError(w, http.StatusGatewayTimeout, "request timed out")
	case errors.Is(err, context.Canceled):
		// The client went away; nobody will read this response.
		h.writeError(w, 499, "request cancelled")
	default:
		h.writeError(w, http.StatusInternalServerError, "internal server error")
	}
}

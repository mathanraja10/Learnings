package domain

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrInvalidCursor is returned when a pagination cursor cannot be decoded.
var ErrInvalidCursor = errors.New("invalid cursor")

// EntryDirection is the side of a double-entry leg.
type EntryDirection string

const (
	Debit  EntryDirection = "debit"
	Credit EntryDirection = "credit"
)

// LedgerEntry is one leg of a transfer, as stored in ledger_entries.
type LedgerEntry struct {
	ID           string
	TenantID     string
	AccountID    string
	TransferID   string
	Direction    EntryDirection
	Amount       int64
	BalanceAfter int64
	CreatedAt    time.Time
}

// AccountMetrics is the activity aggregate for one account.
type AccountMetrics struct {
	AccountID      string
	EntryCount     int64
	DebitCount     int64
	CreditCount    int64
	DebitVolume    int64 // minor units sent
	CreditVolume   int64 // minor units received
	LastActivityAt *time.Time
}

// MetricsReader computes per-account activity metrics.
type MetricsReader interface {
	AccountMetrics(ctx context.Context, accountID string) (AccountMetrics, error)
}

// ---------------------------------------------------------------------------
// Keyset (cursor) pagination — W2 D5
// ---------------------------------------------------------------------------

const (
	DefaultPageSize = 20
	MaxPageSize     = 100
)

// EntryCursor is the position after which the next page starts: the sort
// key (created_at, id) of the last entry on the previous page.
type EntryCursor struct {
	CreatedAt time.Time `json:"t"`
	ID        string    `json:"id"`
}

// EntryQuery asks for one page of an account's history, newest first.
type EntryQuery struct {
	TenantID  string
	AccountID string
	Limit     int
	After     *EntryCursor // nil for the first page
}

// EntryPage is one page of history. NextCursor is nil on the last page.
type EntryPage struct {
	Entries    []LedgerEntry
	NextCursor *EntryCursor
}

// LedgerReader lists an account's ledger history with keyset pagination.
type LedgerReader interface {
	ListEntries(ctx context.Context, q EntryQuery) (EntryPage, error)
}

// EncodeCursor turns a cursor into an opaque, URL-safe token. Clients must
// treat it as opaque; the format may change.
func EncodeCursor(c EntryCursor) string {
	data, _ := json.Marshal(struct {
		CreatedAt string `json:"t"`
		ID        string `json:"id"`
	}{c.CreatedAt.UTC().Format(time.RFC3339Nano), c.ID})
	return base64.RawURLEncoding.EncodeToString(data)
}

// DecodeCursor parses a token produced by EncodeCursor. Any malformed,
// truncated or tampered token yields ErrInvalidCursor.
func DecodeCursor(token string) (EntryCursor, error) {
	if token == "" || len(token) > 256 {
		return EntryCursor{}, ErrInvalidCursor
	}

	data, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return EntryCursor{}, fmt.Errorf("%w: not base64url", ErrInvalidCursor)
	}

	var raw struct {
		CreatedAt string `json:"t"`
		ID        string `json:"id"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return EntryCursor{}, fmt.Errorf("%w: not json", ErrInvalidCursor)
	}

	createdAt, err := time.Parse(time.RFC3339Nano, raw.CreatedAt)
	if err != nil {
		return EntryCursor{}, fmt.Errorf("%w: bad timestamp", ErrInvalidCursor)
	}
	if !IsUUID(raw.ID) {
		return EntryCursor{}, fmt.Errorf("%w: bad id", ErrInvalidCursor)
	}

	return EntryCursor{CreatedAt: createdAt, ID: raw.ID}, nil
}

// IsUUID reports whether s is a canonical 8-4-4-4-12 hex UUID.
func IsUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return false
			}
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Tenant scoping
// ---------------------------------------------------------------------------

// TenantScoped wraps an AccountReader so that accounts owned by another
// tenant look exactly like missing ones (ErrNotFound). An empty tenantID
// disables the check.
func TenantScoped(r AccountReader, tenantID string) AccountReader {
	if tenantID == "" {
		return r
	}
	return tenantScopedReader{inner: r, tenantID: tenantID}
}

type tenantScopedReader struct {
	inner    AccountReader
	tenantID string
}

func (r tenantScopedReader) GetByID(ctx context.Context, accountID string) (Account, error) {
	account, err := r.inner.GetByID(ctx, accountID)
	if err != nil {
		return Account{}, err
	}
	if account.TenantID != r.tenantID {
		return Account{}, ErrNotFound
	}
	return account, nil
}

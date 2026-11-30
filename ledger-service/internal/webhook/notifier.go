package webhook

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"ledger-service/internal/requestctx"
)

// Notifier adapts the Dispatcher to domain.Notifier, so TransferService
// emits a "transfer.completed" webhook after each committed transfer.
//
// Enqueue is non-blocking and its failures are logged, not returned: the
// transfer has already committed, so failing the HTTP request would make
// the client retry a transfer that succeeded. The gap (an event lost if
// the queue is full or the process crashes) is exactly what the W7
// transactional outbox closes.
type Notifier struct {
	dispatcher *Dispatcher
	url        string
}

func NewNotifier(d *Dispatcher, url string) *Notifier {
	return &Notifier{dispatcher: d, url: url}
}

type event struct {
	ID         string    `json:"id"`
	Type       string    `json:"type"`
	TenantID   string    `json:"tenant_id,omitempty"`
	Message    string    `json:"message"`
	OccurredAt time.Time `json:"occurred_at"`
}

func (n *Notifier) Notify(ctx context.Context, message string) error {
	id, err := newID()
	if err != nil {
		return nil // never fail a committed transfer over an event id
	}

	payload, _ := json.Marshal(event{
		ID:         id,
		Type:       "transfer.completed",
		TenantID:   requestctx.TenantID(ctx),
		Message:    message,
		OccurredAt: time.Now().UTC(),
	})

	// Enqueue must not depend on the request context: if the client has
	// already disconnected the transfer still happened.
	err = n.dispatcher.Enqueue(context.WithoutCancel(ctx), Job{
		ID:            id,
		URL:           n.url,
		EventType:     "transfer.completed",
		Payload:       payload,
		CorrelationID: requestctx.CorrelationID(ctx),
	})
	if err != nil {
		reason := "queue full"
		if errors.Is(err, ErrClosed) {
			reason = "dispatcher closed"
		}
		requestctx.Logger(ctx).Warn("webhook event not enqueued", "reason", reason,
			"webhook_id", id, "error", err.Error())
	}
	return nil
}

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

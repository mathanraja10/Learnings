package domain

import (
	"context"
	"testing"
)

// atomicRepoSpy implements IdempotentTransferRepository and records which
// path the service took.
type atomicRepoSpy struct {
	plainCalls  int
	atomicCalls int
	lastHash    string
	replay      bool
}

func (r *atomicRepoSpy) Transfer(ctx context.Context, req TransferRequest) error {
	r.plainCalls++
	return nil
}

func (r *atomicRepoSpy) TransferIdempotent(
	ctx context.Context,
	req TransferRequest,
	requestHash string,
	success TransferResult,
) (TransferResult, error) {
	r.atomicCalls++
	r.lastHash = requestHash
	success.Replayed = r.replay
	return success, nil
}

func TestTransferService_UsesAtomicRepositoryForIdempotentRequests(t *testing.T) {
	repo := &atomicRepoSpy{}
	// The legacy store must NOT be consulted when the repo is atomic.
	legacy := newInMemoryIdempotencyRepo()
	service := NewTransferService(repo).WithIdempotency(legacy)

	req := TransferRequest{IdempotencyKey: "k1", FromAccountID: "a", ToAccountID: "b", Amount: 10}

	result, err := service.TransferWithResult(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if repo.atomicCalls != 1 || repo.plainCalls != 0 {
		t.Fatalf("want 1 atomic and 0 plain calls, got %d/%d", repo.atomicCalls, repo.plainCalls)
	}
	if len(legacy.records) != 0 {
		t.Fatalf("legacy idempotency store must be bypassed, has %d records", len(legacy.records))
	}

	wantHash, _ := transferRequestHash(req)
	if repo.lastHash != wantHash {
		t.Fatalf("request hash not passed through: want %s, got %s", wantHash, repo.lastHash)
	}
	if result.StatusCode != 200 || result.Replayed {
		t.Fatalf("unexpected result: %+v", result)
	}
}

func TestTransferService_NoKeyUsesPlainTransfer(t *testing.T) {
	repo := &atomicRepoSpy{}
	service := NewTransferService(repo)

	if err := service.Transfer(context.Background(), TransferRequest{
		FromAccountID: "a", ToAccountID: "b", Amount: 10,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if repo.atomicCalls != 0 || repo.plainCalls != 1 {
		t.Fatalf("want 0 atomic and 1 plain calls, got %d/%d", repo.atomicCalls, repo.plainCalls)
	}
}

func TestTransferService_ReplayDoesNotNotifyAgain(t *testing.T) {
	repo := &atomicRepoSpy{}
	notifier := &mockNotifier{}
	service := NewTransferService(repo).WithNotifier(notifier)

	req := TransferRequest{IdempotencyKey: "k1", FromAccountID: "a", ToAccountID: "b", Amount: 10}

	if _, err := service.TransferWithResult(context.Background(), req); err != nil {
		t.Fatalf("first: %v", err)
	}

	repo.replay = true
	result, err := service.TransferWithResult(context.Background(), req)
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if !result.Replayed {
		t.Fatalf("expected replayed result")
	}
	if len(notifier.messages) != 1 {
		t.Fatalf("want exactly 1 notification (none for the replay), got %d", len(notifier.messages))
	}
}

func TestTransferService_ValidationRunsBeforeIdempotency(t *testing.T) {
	repo := &atomicRepoSpy{}
	service := NewTransferService(repo)

	_, err := service.TransferWithResult(context.Background(), TransferRequest{
		IdempotencyKey: "k1", FromAccountID: "a", ToAccountID: "b", Amount: 0,
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if repo.atomicCalls != 0 {
		t.Fatalf("invalid request must not reach the repository")
	}
}

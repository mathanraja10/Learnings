package http

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"ledger-service/internal/domain"
	"ledger-service/internal/store"
)

// W1 D5 integration tests: the real /transfers endpoint over HTTP, backed
// by the real PostgreSQL transfer repository. Nothing here is mocked.
//
// They need PostgreSQL (DATABASE_URL, or DATABASE_URL in the project .env).
// They are skipped only with -short; if the database is unreachable they
// FAIL instead of skipping, so a missing database cannot look like a pass.

func integrationDatabaseURL() string {
	if url := os.Getenv("DATABASE_URL"); url != "" {
		return url
	}
	for _, path := range []string{".env", "../../.env"} {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "DATABASE_URL=") {
				return strings.Trim(strings.TrimPrefix(line, "DATABASE_URL="), `"'`)
			}
		}
	}
	return "postgres://postgres:root@localhost:5432/ledger"
}

type ledgerFixture struct {
	t        *testing.T
	pg       *store.PostgresStore
	server   *httptest.Server
	client   *http.Client
	tenantID string
	appName  string // application_name of this fixture's DB sessions
}

// withConnParams appends pgx/libpq connection parameters to a URL.
func withConnParams(url string, params string) string {
	if strings.Contains(url, "?") {
		return url + "&" + params
	}
	return url + "?" + params
}

func newLedgerFixture(t *testing.T) *ledgerFixture {
	t.Helper()

	if testing.Short() {
		t.Skip("skipping PostgreSQL integration test in -short mode")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// A pool large enough for the 50-way concurrency test, and a unique
	// application_name so the test can find its own sessions in
	// pg_stat_activity.
	appName := "ledger_it_" + strings.ReplaceAll(newUUID(t), "-", "")[:12]
	dsn := withConnParams(integrationDatabaseURL(), "pool_max_conns=60&application_name="+appName)

	pg, err := store.NewPostgresStore(ctx, dsn)
	if err != nil {
		t.Fatalf("PostgreSQL is required for this integration test: %v", err)
	}
	t.Cleanup(pg.Close)

	if err := store.EnsureSchema(ctx, pg.DB); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}

	// Same schema as migrations/001 and 002.
	_, err = pg.DB.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS accounts (
			id UUID PRIMARY KEY,
			tenant_id UUID NOT NULL,
			currency CHAR(3) NOT NULL,
			balance BIGINT NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			CONSTRAINT accounts_balance_non_negative CHECK (balance >= 0)
		);
		CREATE TABLE IF NOT EXISTS idempotency_keys (
			tenant_id UUID NOT NULL,
			idempotency_key TEXT NOT NULL,
			request_hash TEXT NOT NULL,
			status TEXT NOT NULL,
			response_status INT,
			response_body JSONB,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			PRIMARY KEY (tenant_id, idempotency_key)
		);
	`)
	if err != nil {
		t.Fatalf("create schema: %v", err)
	}

	// Production wiring, as in cmd/server/main.go.
	service := domain.NewTransferService(store.NewPostgresTransferRepository(pg)).
		WithIdempotency(store.NewPostgresIdempotencyRepository(pg)).
		WithNotifier(domain.NoopNotifier{})

	mux := http.NewServeMux()
	mux.HandleFunc("/transfers", NewHandler(service).Transfer)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	f := &ledgerFixture{
		t:      t,
		pg:     pg,
		server: server,
		// Enough idle connections that concurrent requests really run in
		// parallel instead of queueing on a couple of sockets.
		client: &http.Client{
			Timeout:   30 * time.Second,
			Transport: &http.Transport{MaxIdleConnsPerHost: 200, MaxConnsPerHost: 0},
		},
		tenantID: newUUID(t),
		appName:  appName,
	}

	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer ccancel()
		_, _ = pg.DB.Exec(cctx, `DELETE FROM idempotency_keys WHERE tenant_id = $1`, f.tenantID)
		_, _ = pg.DB.Exec(cctx, `DELETE FROM accounts WHERE tenant_id = $1`, f.tenantID)
	})

	return f
}

func newUUID(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("generate uuid: %v", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func (f *ledgerFixture) createAccount(balance int64) string {
	f.t.Helper()
	id := newUUID(f.t)
	_, err := f.pg.DB.Exec(context.Background(),
		`INSERT INTO accounts (id, tenant_id, currency, balance) VALUES ($1, $2, 'USD', $3)`,
		id, f.tenantID, balance)
	if err != nil {
		f.t.Fatalf("create account: %v", err)
	}
	return id
}

func (f *ledgerFixture) balance(accountID string) int64 {
	f.t.Helper()
	var b int64
	if err := f.pg.DB.QueryRow(context.Background(),
		`SELECT balance FROM accounts WHERE id = $1`, accountID).Scan(&b); err != nil {
		f.t.Fatalf("read balance: %v", err)
	}
	return b
}

func (f *ledgerFixture) keyRows(key string) (count int, status string) {
	f.t.Helper()
	err := f.pg.DB.QueryRow(context.Background(), `
		SELECT COUNT(*), COALESCE(MAX(status), '')
		FROM idempotency_keys
		WHERE tenant_id = $1 AND idempotency_key = $2
	`, f.tenantID, key).Scan(&count, &status)
	if err != nil {
		f.t.Fatalf("read idempotency key: %v", err)
	}
	return count, status
}

type transferResponseInfo struct {
	status   int
	replayed bool
	body     string
	err      error
}

func (f *ledgerFixture) transfer(key, from, to string, amount int64) transferResponseInfo {
	body, _ := json.Marshal(transferRequest{FromAccountID: from, ToAccountID: to, Amount: amount})

	req, err := http.NewRequest(http.MethodPost, f.server.URL+"/transfers", bytes.NewReader(body))
	if err != nil {
		return transferResponseInfo{err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set(IdempotencyKeyHeader, key)
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return transferResponseInfo{err: err}
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	return transferResponseInfo{
		status:   resp.StatusCode,
		replayed: resp.Header.Get(IdempotentReplayedHeader) == "true",
		body:     string(respBody),
		err:      err,
	}
}

// Same key + same request -> the second call succeeds with the original
// result, is marked as a replay, and moves no money.
func TestIntegration_IdempotentTransfer_SameKeySameRequest(t *testing.T) {
	f := newLedgerFixture(t)
	src, dst := f.createAccount(10_000), f.createAccount(500)
	key := newUUID(t)

	first := f.transfer(key, src, dst, 1_000)
	second := f.transfer(key, src, dst, 1_000)

	if first.err != nil || second.err != nil {
		t.Fatalf("request errors: %v / %v", first.err, second.err)
	}
	if first.status != http.StatusOK || second.status != http.StatusOK {
		t.Fatalf("expected 200/200, got %d/%d (%s / %s)", first.status, second.status, first.body, second.body)
	}
	if first.replayed {
		t.Fatalf("first request must execute the transfer, not replay")
	}
	if !second.replayed {
		t.Fatalf("second request must be a replay")
	}
	if first.body != second.body {
		t.Fatalf("replay must return the original result:\nfirst:  %s\nreplay: %s", first.body, second.body)
	}
	if got := f.balance(src); got != 9_000 {
		t.Fatalf("source balance: want 9000, got %d", got)
	}
	if got := f.balance(dst); got != 1_500 {
		t.Fatalf("destination balance: want 1500, got %d", got)
	}
	if n, status := f.keyRows(key); n != 1 || status != "completed" {
		t.Fatalf("idempotency key: want 1 completed row, got %d (%q)", n, status)
	}
}

// Repeating a completed key many times never debits again.
func TestIntegration_IdempotentTransfer_RepeatAfterCompletion_NoSecondDebit(t *testing.T) {
	f := newLedgerFixture(t)
	src, dst := f.createAccount(5_000), f.createAccount(0)
	key := newUUID(t)

	if r := f.transfer(key, src, dst, 2_000); r.err != nil || r.status != http.StatusOK || r.replayed {
		t.Fatalf("first transfer: status=%d replayed=%v err=%v body=%s", r.status, r.replayed, r.err, r.body)
	}

	for i := 0; i < 10; i++ {
		r := f.transfer(key, src, dst, 2_000)
		if r.err != nil || r.status != http.StatusOK || !r.replayed {
			t.Fatalf("repeat %d: status=%d replayed=%v err=%v body=%s", i, r.status, r.replayed, r.err, r.body)
		}
	}

	// Without idempotency, 11 debits of 2000 would have been attempted.
	if got := f.balance(src); got != 3_000 {
		t.Fatalf("source balance: want 3000 (one debit), got %d", got)
	}
	if got := f.balance(dst); got != 2_000 {
		t.Fatalf("destination balance: want 2000 (one credit), got %d", got)
	}
}

// Distinct keys are distinct logical transfers, including when they run
// concurrently against the same accounts.
func TestIntegration_IdempotentTransfer_DifferentKeysAreIndependent(t *testing.T) {
	f := newLedgerFixture(t)
	const transfers = 20
	src, dst := f.createAccount(100_000), f.createAccount(0)

	var wg sync.WaitGroup
	results := make([]transferResponseInfo, transfers)
	start := make(chan struct{})

	for i := 0; i < transfers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i] = f.transfer(newUUID(t), src, dst, 100)
		}(i)
	}
	close(start)
	wg.Wait()

	for i, r := range results {
		if r.err != nil || r.status != http.StatusOK || r.replayed {
			t.Fatalf("transfer %d: status=%d replayed=%v err=%v body=%s", i, r.status, r.replayed, r.err, r.body)
		}
	}
	if got := f.balance(src); got != 100_000-transfers*100 {
		t.Fatalf("source balance: want %d, got %d", 100_000-transfers*100, got)
	}
	if got := f.balance(dst); got != transfers*100 {
		t.Fatalf("destination balance: want %d, got %d", transfers*100, got)
	}
}

// Same key with a different payload is a client bug: 409, no money moves.
func TestIntegration_IdempotentTransfer_SameKeyDifferentPayloadConflict(t *testing.T) {
	f := newLedgerFixture(t)
	src, dst := f.createAccount(10_000), f.createAccount(0)
	key := newUUID(t)

	if r := f.transfer(key, src, dst, 1_000); r.status != http.StatusOK {
		t.Fatalf("first transfer: status=%d body=%s err=%v", r.status, r.body, r.err)
	}

	r := f.transfer(key, src, dst, 4_000)
	if r.status != http.StatusConflict {
		t.Fatalf("want 409 for reused key with different amount, got %d (%s)", r.status, r.body)
	}
	if got := f.balance(src); got != 9_000 {
		t.Fatalf("source balance: want 9000, got %d", got)
	}
}

// Missing or malformed keys are rejected before any money moves.
func TestIntegration_IdempotentTransfer_MissingOrInvalidKeyRejected(t *testing.T) {
	f := newLedgerFixture(t)
	src, dst := f.createAccount(10_000), f.createAccount(0)

	for name, key := range map[string]string{
		"missing":   "",
		"has-space": "bad key",
		"too-long":  strings.Repeat("x", 256),
	} {
		r := f.transfer(key, src, dst, 1_000)
		if r.status != http.StatusBadRequest {
			t.Fatalf("%s key: want 400, got %d (%s)", name, r.status, r.body)
		}
	}

	if got := f.balance(src); got != 10_000 {
		t.Fatalf("source balance changed by rejected requests: %d", got)
	}
}

// A transfer that fails does not consume its key: the reservation rolls
// back with it, and a retry with the same key can succeed later.
func TestIntegration_IdempotentTransfer_FailedTransferDoesNotConsumeKey(t *testing.T) {
	f := newLedgerFixture(t)
	src, dst := f.createAccount(500), f.createAccount(0)
	key := newUUID(t)

	if r := f.transfer(key, src, dst, 1_000); r.status != http.StatusUnprocessableEntity {
		t.Fatalf("want 422 insufficient funds, got %d (%s)", r.status, r.body)
	}
	if n, _ := f.keyRows(key); n != 0 {
		t.Fatalf("failed transfer left %d idempotency rows behind", n)
	}

	// Top up, then retry the same logical transfer with the same key.
	if _, err := f.pg.DB.Exec(context.Background(),
		`UPDATE accounts SET balance = 1500 WHERE id = $1`, src); err != nil {
		t.Fatalf("top up: %v", err)
	}
	if r := f.transfer(key, src, dst, 1_000); r.status != http.StatusOK || r.replayed {
		t.Fatalf("retry: want fresh 200, got %d replayed=%v (%s)", r.status, r.replayed, r.body)
	}
	if got := f.balance(src); got != 500 {
		t.Fatalf("source balance: want 500, got %d", got)
	}
}

// The core W1 D5 guarantee: N parallel requests with ONE shared key apply
// the transfer exactly once, and every duplicate gets the original result.
func TestIntegration_IdempotentTransfer_ConcurrentDuplicates(t *testing.T) {
	f := newLedgerFixture(t)

	const (
		parallel       = 50
		initialSource  = int64(10_000)
		initialDest    = int64(2_500)
		transferAmount = int64(1_000)
	)

	src, dst := f.createAccount(initialSource), f.createAccount(initialDest)
	key := newUUID(t)

	// Hold the source account's row lock so no transfer can finish, then
	// release every request and wait until PostgreSQL shows ALL of them
	// blocked on a lock. Only then is the lock released. This forces every
	// request into the critical section at the same time, so a
	// check-then-act implementation deterministically double-debits
	// instead of passing by luck of timing.
	gate, err := f.pg.DB.Begin(context.Background())
	if err != nil {
		t.Fatalf("begin gate transaction: %v", err)
	}
	defer func() { _ = gate.Rollback(context.Background()) }()

	if _, err := gate.Exec(context.Background(),
		`SELECT id FROM accounts WHERE id = $1 FOR UPDATE`, src); err != nil {
		t.Fatalf("lock source account: %v", err)
	}

	var (
		ready   sync.WaitGroup // every goroutine is parked at the barrier
		done    sync.WaitGroup
		start   = make(chan struct{})
		results = make([]transferResponseInfo, parallel) // one slot per goroutine: no shared writes
	)

	for i := 0; i < parallel; i++ {
		ready.Add(1)
		done.Add(1)
		go func(i int) {
			defer done.Done()
			ready.Done()
			<-start // release all requests at the same instant
			results[i] = f.transfer(key, src, dst, transferAmount)
		}(i)
	}

	ready.Wait()
	close(start)

	blocked := f.waitForBlockedSessions(parallel, 15*time.Second)
	t.Logf("sessions blocked on locks before release: %d/%d", blocked, parallel)

	if err := gate.Commit(context.Background()); err != nil {
		t.Fatalf("release gate: %v", err)
	}
	done.Wait()

	var executed, replayed, failed int
	for i, r := range results {
		switch {
		case r.err != nil || r.status != http.StatusOK:
			failed++
			t.Errorf("request %d: status=%d err=%v body=%s", i, r.status, r.err, r.body)
		case r.replayed:
			replayed++
		default:
			executed++
		}
		if r.err == nil && r.status == http.StatusOK && r.body != results[0].body {
			t.Errorf("request %d returned a different result: %s vs %s", i, r.body, results[0].body)
		}
	}

	finalSource, finalDest := f.balance(src), f.balance(dst)
	applied := (initialSource - finalSource) / transferAmount
	keyCount, keyStatus := f.keyRows(key)

	t.Logf("============================================================")
	t.Logf("W1 D5 CONCURRENT DUPLICATE IDEMPOTENCY VERIFICATION")
	t.Logf("============================================================")
	t.Logf("Parallel requests          : %d", parallel)
	t.Logf("Shared Idempotency-Key     : %s", key)
	t.Logf("Transfer amount            : %d", transferAmount)
	t.Logf("Initial source balance     : %d", initialSource)
	t.Logf("Final source balance       : %d", finalSource)
	t.Logf("Initial destination balance: %d", initialDest)
	t.Logf("Final destination balance  : %d", finalDest)
	t.Logf("Transfers applied (ledger) : %d", applied)
	t.Logf("Executed responses         : %d", executed)
	t.Logf("Replayed responses         : %d", replayed)
	t.Logf("Failed responses           : %d", failed)
	t.Logf("Idempotency rows for key   : %d (%s)", keyCount, keyStatus)
	t.Logf("Requests in critical window: %d (all blocked on DB locks at once)", blocked)
	t.Logf("============================================================")

	if executed != 1 {
		t.Errorf("want exactly 1 executed response, got %d", executed)
	}
	if replayed != parallel-1 {
		t.Errorf("want %d replayed responses, got %d", parallel-1, replayed)
	}
	if finalSource != initialSource-transferAmount {
		t.Errorf("source debited %d times: want %d, got %d", applied, initialSource-transferAmount, finalSource)
	}
	if finalDest != initialDest+transferAmount {
		t.Errorf("destination: want %d, got %d", initialDest+transferAmount, finalDest)
	}
	if finalSource+finalDest != initialSource+initialDest {
		t.Errorf("money not conserved: %d", finalSource+finalDest)
	}
	if keyCount != 1 || keyStatus != "completed" {
		t.Errorf("want 1 completed idempotency row, got %d (%q)", keyCount, keyStatus)
	}
	if blocked != parallel {
		t.Errorf("only %d/%d requests overlapped in the database; the race was not exercised", blocked, parallel)
	}
}

// waitForBlockedSessions polls pg_stat_activity until want sessions of this
// fixture are waiting on a lock, or the timeout passes. It returns the last
// count seen.
func (f *ledgerFixture) waitForBlockedSessions(want int, timeout time.Duration) int {
	f.t.Helper()

	deadline := time.Now().Add(timeout)
	var blocked int

	for {
		err := f.pg.DB.QueryRow(context.Background(), `
			SELECT COUNT(*)
			FROM pg_stat_activity
			WHERE application_name = $1
			  AND wait_event_type = 'Lock'
		`, f.appName).Scan(&blocked)
		if err != nil {
			f.t.Fatalf("query pg_stat_activity: %v", err)
		}

		if blocked >= want || time.Now().After(deadline) {
			return blocked
		}

		time.Sleep(10 * time.Millisecond)
	}
}

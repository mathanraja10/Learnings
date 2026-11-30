package http

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"ledger-service/internal/domain"
	"ledger-service/internal/ratelimit"
	"ledger-service/internal/store"
	"ledger-service/internal/webhook"
)

// W2 D5: the complete v1 service — production router, middleware, real
// PostgreSQL, real webhook dispatcher — exercised over HTTP.

type v1Fixture struct {
	t        *testing.T
	pg       *store.PostgresStore
	server   *httptest.Server
	tenant   string
	accounts []string

	dispatcher *webhook.Dispatcher
	mu         sync.Mutex
	webhooks   []receivedWebhook
}

type receivedWebhook struct {
	correlationID string
	body          map[string]any
}

func newV1Fixture(t *testing.T, balances ...int64) *v1Fixture {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping PostgreSQL integration test in -short mode")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	pg, err := store.NewPostgresStore(ctx, integrationDatabaseURL())
	if err != nil {
		t.Fatalf("PostgreSQL is required: %v", err)
	}
	t.Cleanup(pg.Close)
	if err := store.EnsureSchema(ctx, pg.DB); err != nil {
		t.Fatal(err)
	}

	f := &v1Fixture{t: t, pg: pg, tenant: newUUID(t)}

	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(body, &m)
		f.mu.Lock()
		f.webhooks = append(f.webhooks, receivedWebhook{r.Header.Get("X-Correlation-ID"), m})
		f.mu.Unlock()
	}))
	t.Cleanup(receiver.Close)

	f.dispatcher = webhook.NewDispatcher(webhook.Config{Workers: 2, Logger: slog.New(slog.DiscardHandler)})
	f.dispatcher.Start()

	// Same wiring as cmd/server/main.go.
	service := domain.NewTransferService(store.NewPostgresTransferRepository(pg)).
		WithIdempotency(store.NewPostgresIdempotencyRepository(pg)).
		WithNotifier(webhook.NewNotifier(f.dispatcher, receiver.URL))
	ledger := store.NewPostgresLedgerRepository(pg.DB)
	aggregator := domain.NewBalanceAggregator(store.NewPostgresAccountRepository(pg.DB)).
		WithMetrics(ledger).WithMaxConcurrency(8).WithTimeout(2 * time.Second)

	limiter := ratelimit.NewTokenBucket(1000, 1000)
	t.Cleanup(limiter.Close)

	f.server = httptest.NewServer(NewRouter(RouterConfig{
		Logger:  slog.New(slog.DiscardHandler),
		Handler: NewHandler(service).WithAggregator(aggregator).WithLedger(ledger),
		Limiter: limiter,
	}))
	t.Cleanup(f.server.Close)

	for _, b := range balances {
		id := newUUID(t)
		if _, err := pg.DB.Exec(ctx, `INSERT INTO accounts (id, tenant_id, currency, balance) VALUES ($1, $2, 'USD', $3)`,
			id, f.tenant, b); err != nil {
			t.Fatal(err)
		}
		f.accounts = append(f.accounts, id)
	}
	t.Cleanup(func() {
		_, _ = pg.DB.Exec(context.Background(), `DELETE FROM idempotency_keys WHERE tenant_id = $1`, f.tenant)
		_, _ = pg.DB.Exec(context.Background(), `DELETE FROM accounts WHERE tenant_id = $1`, f.tenant)
	})
	return f
}

func (f *v1Fixture) request(method, path, tenant, body string, headers ...string) (int, http.Header, map[string]any) {
	f.t.Helper()
	req, _ := http.NewRequest(method, f.server.URL+path, strings.NewReader(body))
	if tenant != "" {
		req.Header.Set(TenantIDHeader, tenant)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, resp.Header, m
}

func (f *v1Fixture) transfer(from, to string, amount int64, correlationID string) int {
	body := fmt.Sprintf(`{"from_account_id":%q,"to_account_id":%q,"amount":%d}`, from, to, amount)
	status, _, _ := f.request("POST", "/transfers", f.tenant, body,
		"Idempotency-Key", newUUID(f.t), CorrelationIDHeader, correlationID)
	return status
}

func TestV1_EndToEnd(t *testing.T) {
	f := newV1Fixture(t, 100_000, 0, 0)
	a, b, c := f.accounts[0], f.accounts[1], f.accounts[2]

	// 12 transfers A->B, 3 B->C.
	for i := 0; i < 12; i++ {
		if s := f.transfer(a, b, int64(1000+i), fmt.Sprintf("e2e-%02d", i)); s != 200 {
			t.Fatalf("transfer %d: status %d", i, s)
		}
	}
	for i := 0; i < 3; i++ {
		if s := f.transfer(b, c, 500, fmt.Sprintf("e2e-bc-%d", i)); s != 200 {
			t.Fatalf("transfer b->c: %d", s)
		}
	}

	// --- W2 D1: summary over the API --------------------------------------
	status, _, summary := f.request("GET", "/accounts/summary?ids="+a+","+b+","+c, f.tenant, "")
	if status != 200 {
		t.Fatalf("summary: %d %v", status, summary)
	}
	if summary["total_balance"].(float64) != 100_000 || summary["entry_count"].(float64) != 30 {
		t.Fatalf("summary totals: %v", summary)
	}
	if summary["most_active_account"] != b {
		t.Fatalf("most active should be B (15 entries): %v", summary["most_active_account"])
	}
	t.Logf("summary: total_balance=%v entry_count=%v debit_volume=%v most_active=%v",
		summary["total_balance"], summary["entry_count"], summary["debit_volume"], summary["most_active_account"])

	// --- W2 D5: walk B's history with limit=4 via next_cursor -------------
	seen := map[string]bool{}
	cursor, pages := "", 0
	for {
		path := "/accounts/" + b + "/entries?limit=4"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		status, _, page := f.request("GET", path, f.tenant, "")
		if status != 200 {
			t.Fatalf("entries page %d: %d %v", pages+1, status, page)
		}
		pages++
		for _, e := range page["entries"].([]any) {
			id := e.(map[string]any)["id"].(string)
			if seen[id] {
				t.Fatalf("entry %s repeated", id)
			}
			seen[id] = true
		}
		if page["has_more"] != true {
			if page["next_cursor"] != nil {
				t.Fatal("last page must have next_cursor null")
			}
			break
		}
		cursor = page["next_cursor"].(string)
	}
	if len(seen) != 15 || pages != 4 {
		t.Fatalf("B history: want 15 entries over 4 pages, got %d over %d", len(seen), pages)
	}
	t.Logf("history of B: %d entries over %d pages (limit=4)", len(seen), pages)

	// --- error contract ----------------------------------------------------
	other := newUUID(t)
	for _, tc := range []struct {
		name, method, path, tenant string
		want                       int
	}{
		{"bad cursor", "GET", "/accounts/" + b + "/entries?cursor=not-a-cursor", f.tenant, 400},
		{"bad limit", "GET", "/accounts/" + b + "/entries?limit=1000", f.tenant, 400},
		{"other tenant history", "GET", "/accounts/" + b + "/entries", other, 404},
		{"other tenant summary", "GET", "/accounts/summary?ids=" + a, other, 404},
		{"missing tenant", "GET", "/accounts/summary?ids=" + a, "", 400},
		{"bad id", "GET", "/accounts/summary?ids=nope", f.tenant, 400},
		{"health is public", "GET", "/health", "", 200},
	} {
		if status, _, body := f.request(tc.method, tc.path, tc.tenant, ""); status != tc.want {
			t.Fatalf("%s: want %d, got %d %v", tc.name, tc.want, status, body)
		}
	}

	// Cross-tenant transfer is a 404 and moves nothing.
	body := fmt.Sprintf(`{"from_account_id":%q,"to_account_id":%q,"amount":1}`, a, b)
	if status, _, _ := f.request("POST", "/transfers", other, body, "Idempotency-Key", newUUID(t)); status != 404 {
		t.Fatalf("cross-tenant transfer: want 404, got %d", status)
	}

	// --- W2 D2/D3: every committed transfer produced one webhook carrying
	// the request's correlation id.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.dispatcher.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.webhooks) != 15 {
		t.Fatalf("webhooks: want 15, got %d", len(f.webhooks))
	}
	byCorrelation := map[string]bool{}
	for _, w := range f.webhooks {
		byCorrelation[w.correlationID] = true
		if w.body["type"] != "transfer.completed" || w.body["tenant_id"] != f.tenant {
			t.Fatalf("webhook body: %v", w.body)
		}
	}
	if !byCorrelation["e2e-00"] || !byCorrelation["e2e-bc-2"] {
		t.Fatalf("correlation ids not propagated to webhooks: %v", byCorrelation)
	}
	t.Logf("webhooks delivered: %d, each with its request's correlation id", len(f.webhooks))
}

func TestV1_BodyTooLargeOnTransfers(t *testing.T) {
	f := newV1Fixture(t)
	huge := `{"from_account_id":"` + strings.Repeat("x", 2<<20) + `"}`
	if status, _, _ := f.request("POST", "/transfers", f.tenant, huge, "Idempotency-Key", "k1"); status != 413 {
		t.Fatalf("2 MiB body: want 413, got %d", status)
	}
}

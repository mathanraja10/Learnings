package http

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"ledger-service/internal/ratelimit"
	"ledger-service/internal/requestctx"
)

const testTenant = "11111111-1111-4111-8111-111111111111"

// logSink collects JSON log lines for assertions.
type logSink struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *logSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *logSink) lines(t *testing.T) []map[string]any {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]any
	sc := bufio.NewScanner(bytes.NewReader(s.buf.Bytes()))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("log line is not JSON: %q (%v)", sc.Text(), err)
		}
		out = append(out, m)
	}
	return out
}

func (s *logSink) find(t *testing.T, msg string) map[string]any {
	t.Helper()
	for _, l := range s.lines(t) {
		if l["msg"] == msg {
			return l
		}
	}
	t.Fatalf("no log line with msg %q in:\n%s", msg, s.buf.String())
	return nil
}

// testRouter builds the production chain around a stub handler set.
func testRouter(t *testing.T, sink *logSink, limiter ratelimit.Limiter, extra func(*http.ServeMux)) http.Handler {
	t.Helper()
	logger := slog.New(slog.NewJSONHandler(sink, &slog.HandlerOptions{Level: slog.LevelDebug}))

	api := http.NewServeMux()
	api.HandleFunc("POST /echo", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSONError(w, r, http.StatusRequestEntityTooLarge, "too large")
			return
		}
		requestctx.Logger(r.Context()).Info("handler ran", "bytes", len(body))
		_, _ = w.Write([]byte(requestctx.TenantID(r.Context())))
	})
	api.HandleFunc("GET /ping", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("pong")) })
	if extra != nil {
		extra(api)
	}
	if limiter == nil {
		limiter = ratelimit.NewTokenBucket(1000, 1000)
	}
	root := http.NewServeMux()
	root.HandleFunc("GET /panic", func(http.ResponseWriter, *http.Request) {
		var m map[string]int
		m["x"]++
	})
	root.Handle("/", Chain(api, RequireTenant(), RateLimit(limiter)))

	return Chain(root, CorrelationID(logger), AccessLog(), Recover(), MaxBodyBytes(64))
}

func do(h http.Handler, method, path, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCorrelationID_GeneratedEchoedAndLogged(t *testing.T) {
	sink := &logSink{}
	h := testRouter(t, sink, nil, nil)

	// No incoming ID: one is generated and returned.
	rec := do(h, "GET", "/ping", "", map[string]string{TenantIDHeader: testTenant})
	generated := rec.Header().Get(CorrelationIDHeader)
	if len(generated) != 24 {
		t.Fatalf("generated correlation id %q", generated)
	}

	// Incoming ID is reused end to end.
	rec = do(h, "POST", "/echo", "hi", map[string]string{TenantIDHeader: testTenant, CorrelationIDHeader: "client-abc-123"})
	if got := rec.Header().Get(CorrelationIDHeader); got != "client-abc-123" {
		t.Fatalf("incoming id not echoed: %q", got)
	}
	handlerLine := sink.find(t, "handler ran")
	if handlerLine["correlation_id"] != "client-abc-123" || handlerLine["tenant_id"] != testTenant {
		t.Fatalf("handler log missing ids: %v", handlerLine)
	}

	// Malicious IDs (log injection) are replaced.
	rec = do(h, "GET", "/ping", "", map[string]string{TenantIDHeader: testTenant, CorrelationIDHeader: "x\n{\"level\":\"ERROR\"}"})
	if got := rec.Header().Get(CorrelationIDHeader); strings.ContainsAny(got, "\n{") || len(got) != 24 {
		t.Fatalf("unsafe correlation id accepted: %q", got)
	}
}

func TestAccessLog_StructuredJSON(t *testing.T) {
	sink := &logSink{}
	h := testRouter(t, sink, nil, nil)
	do(h, "GET", "/ping", "", map[string]string{TenantIDHeader: testTenant, CorrelationIDHeader: "abc"})

	line := sink.find(t, "http_request")
	for _, key := range []string{"time", "level", "correlation_id", "method", "path", "status", "bytes", "duration_ms", "tenant_id"} {
		if _, ok := line[key]; !ok {
			t.Fatalf("access log missing %q: %v", key, line)
		}
	}
	if line["status"].(float64) != 200 || line["level"] != "INFO" || line["bytes"].(float64) != 4 {
		t.Fatalf("access log values: %v", line)
	}
	b, _ := json.Marshal(line)
	t.Logf("access log line: %s", b)
}

func TestRecover_PanicBecomes500AndServerSurvives(t *testing.T) {
	sink := &logSink{}
	h := testRouter(t, sink, nil, nil)

	rec := do(h, "GET", "/panic", "", map[string]string{CorrelationIDHeader: "panic-test-1"})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("want 500, got %d", rec.Code)
	}
	var body map[string]string
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body["error"] != "internal server error" || body["correlation_id"] != "panic-test-1" {
		t.Fatalf("500 body: %v", body)
	}
	if strings.Contains(rec.Body.String(), "nil map") {
		t.Fatal("panic details leaked to the client")
	}

	panicLine := sink.find(t, "panic recovered")
	if panicLine["correlation_id"] != "panic-test-1" || !strings.Contains(panicLine["stack"].(string), "goroutine") {
		t.Fatalf("panic log: %v", panicLine)
	}
	access := sink.find(t, "http_request")
	if access["status"].(float64) != 500 || access["level"] != "ERROR" {
		t.Fatalf("access log for panic: %v", access)
	}

	// The next request is served normally.
	if rec := do(h, "GET", "/ping", "", map[string]string{TenantIDHeader: testTenant}); rec.Code != 200 {
		t.Fatalf("server unhealthy after panic: %d", rec.Code)
	}
}

func TestRecover_RepanicsErrAbortHandler(t *testing.T) {
	h := Recover()(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	defer func() {
		if v := recover(); v != http.ErrAbortHandler {
			t.Fatalf("want ErrAbortHandler re-panicked, got %v", v)
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
}

func TestMaxBodyBytes(t *testing.T) {
	h := testRouter(t, &logSink{}, nil, nil)
	hdr := map[string]string{TenantIDHeader: testTenant}

	if rec := do(h, "POST", "/echo", strings.Repeat("a", 64), hdr); rec.Code != 200 {
		t.Fatalf("64 bytes (at the limit): %d", rec.Code)
	}

	// Declared Content-Length over the cap: rejected before the handler.
	if rec := do(h, "POST", "/echo", strings.Repeat("a", 65), hdr); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("declared 65 bytes: want 413, got %d", rec.Code)
	}

	// Chunked (unknown length): caught by MaxBytesReader while reading.
	req := httptest.NewRequest("POST", "/echo", io.NopCloser(strings.NewReader(strings.Repeat("a", 10_000))))
	req.ContentLength = -1
	req.Header.Set(TenantIDHeader, testTenant)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("chunked 10KB: want 413, got %d", rec.Code)
	}
}

func TestRequireTenant(t *testing.T) {
	h := testRouter(t, &logSink{}, nil, nil)
	for name, hdr := range map[string]map[string]string{
		"missing":  {},
		"not uuid": {TenantIDHeader: "acme"},
	} {
		if rec := do(h, "GET", "/ping", "", hdr); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s tenant: want 400, got %d", name, rec.Code)
		}
	}
	rec := do(h, "POST", "/echo", "x", map[string]string{TenantIDHeader: testTenant})
	if rec.Body.String() != testTenant {
		t.Fatalf("tenant not in context: %q", rec.Body.String())
	}
}

func TestRateLimit_PerTenantTokenBucket(t *testing.T) {
	now := time.Unix(0, 0)
	var mu sync.Mutex
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	limiter := ratelimit.NewTokenBucket(1, 3, ratelimit.WithClock(clock)) // 1 rps, burst 3
	defer limiter.Close()
	sink := &logSink{}
	h := testRouter(t, sink, limiter, nil)

	tenantA := map[string]string{TenantIDHeader: testTenant}
	tenantB := map[string]string{TenantIDHeader: "22222222-2222-4222-8222-222222222222"}

	for i := 0; i < 3; i++ {
		rec := do(h, "GET", "/ping", "", tenantA)
		if rec.Code != 200 || rec.Header().Get("X-RateLimit-Remaining") != string(rune('2'-i)) {
			t.Fatalf("request %d: %d remaining=%s", i+1, rec.Code, rec.Header().Get("X-RateLimit-Remaining"))
		}
	}
	rec := do(h, "GET", "/ping", "", tenantA)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "1" {
		t.Fatalf("4th request: want 429 Retry-After 1, got %d %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	if !strings.Contains(rec.Body.String(), "rate limit exceeded") {
		t.Fatalf("429 body: %s", rec.Body.String())
	}
	sink.find(t, "rate limited")

	// Another tenant is unaffected.
	if rec := do(h, "GET", "/ping", "", tenantB); rec.Code != 200 {
		t.Fatalf("tenant B throttled by tenant A: %d", rec.Code)
	}

	// After a second, tenant A has one token again.
	mu.Lock()
	now = now.Add(time.Second)
	mu.Unlock()
	if rec := do(h, "GET", "/ping", "", tenantA); rec.Code != 200 {
		t.Fatalf("after refill: %d", rec.Code)
	}
}

// Allocation comparison for W2 D4: the lab logger vs the slog one.
func benchmarkLogger(b *testing.B, mw Middleware) {
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(200)
	}), CorrelationID(slog.New(slog.NewJSONHandler(io.Discard, nil))), mw)

	body := `{"from_account_id":"8f27a8b0-fa18-433d-90de-23577a01baaa","to_account_id":"9f27a8b0-fa18-433d-90de-23577a01baab","amount":125}`
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		req := httptest.NewRequest("POST", "/transfers", strings.NewReader(body))
		req.Header.Set(TenantIDHeader, testTenant)
		req.Header.Set("Idempotency-Key", "bench-key")
		req.Header.Set("User-Agent", "loadgen/1")
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
}

func BenchmarkAccessLog_NaiveLab(b *testing.B) { benchmarkLogger(b, NaiveAccessLog(io.Discard)) }
func BenchmarkAccessLog_Slog(b *testing.B)     { benchmarkLogger(b, AccessLog()) }

// Baseline: same harness with no access logger, to isolate logger cost.
func BenchmarkAccessLog_None(b *testing.B) {
	benchmarkLogger(b, func(next http.Handler) http.Handler { return next })
}

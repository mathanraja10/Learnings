# Week 2 evidence (Go)

Each screenshot renders real output from running this code: `go test` runs,
a live server with PostgreSQL 16, `curl`, and `go tool pprof`. Graphs
`w2d4-5` to `w2d4-8` are pprof's own Graphviz output. They were captured on
30 Nov 2026 in a Linux workspace (Go 1.24.7, 2 vCPU). To produce your own on
Windows, use the commands in each section below.

| Day | Screenshot | Shows |
|---|---|---|
| **W2 D1** Goroutines & errgroup | `w2d1-1-tests.png` | 14 aggregator tests: sibling cancellation on error, caller timeout, `SetLimit` cap, metrics error cancels balance workers (5 workers stopped in 21 ms), tenant scoping, PostgreSQL integration |
| | `w2d1-2-summary-api.png` | Live `GET /accounts/summary`: balances + per-account metrics fetched concurrently; a missing account fails the fan-out → 404 with `fetched_before_cancel` logged |
| **W2 D2** Bounded worker pools | `w2d2-1-tests.png` | 11 dispatcher tests: peak in-flight = worker count, backoff windows 20–40 / 40–80 / 80–160 ms, no retry on 4xx, dead letter after max attempts, backpressure, drain, deadline abort, **real SIGTERM** |
| | `w2d2-2-retries-backoff.png` | Live: receiver fails twice → retries after 162 ms, then 309 ms (exponential + jitter); HMAC verified; correlation id carried |
| | `w2d2-3-sigterm-drain.png` | Live: `kill -TERM` with 2 in flight + 4 queued → HTTP stops, all 6 delivered 2 at a time, clean exit |
| **W2 D3** Middleware & rate limiting | `w2d3-1-tests.png` | Correlation ID, JSON access log, panic → 500, `ErrAbortHandler`, body cap (declared + chunked), tenant header, token bucket (burst, refill, isolation, concurrency, eviction) |
| | `w2d3-2-correlation-panic-bodycap.png` | Live: correlation id in header + logs; nil-map panic → 500 JSON + stack in log, server keeps serving; 413 on 2 KB body |
| | `w2d3-3-rate-limit.png` | Live: burst 5 → requests 6–8 get 429 + `Retry-After: 1`; another tenant is unaffected |
| **W2 D4** Profiling with pprof | `w2d4-1-loadtest-before-after.png` | loadgen: 432 rps decaying → 1,083 rps steady; p99 328 → 68 ms |
| | `w2d4-2-goroutine-leak.png` | 3,944 goroutines idle → `pprof -top` / `-list` points to `refillLoop` line 71 → fixed: back to 9 |
| | `w2d4-3-cpu-profile.png` | Leaked tickers: 36.6 % CPU in `refillLoop`, ~40 % in the timer scheduler; after the fix CPU goes to real work |
| | `w2d4-4-alloc-hotspot.png` | Naive logger = 80 MB (28 %) of allocations; benchmarks 97 → 47 allocs/op |
| | `w2d4-5…8-pprof-graph-*.png` | pprof call graphs: goroutines before, CPU before/after, allocation hotspot |
| **W2 D5** Weekly challenge | `w2d5-1-keyset-pagination.png` | Live cursor walk 6 + 6 + 2, `has_more`/`next_cursor`, decoded cursor, 400/404 error contract |
| | `w2d5-2-keyset-vs-offset.png` | `EXPLAIN ANALYZE` at row 150,000: OFFSET reads 150,020 rows in 31 ms; keyset reads 21 rows in 0.087 ms |
| | `w2d5-3-full-test-suite.png` | 90 tests pass under `-race`, repeated ×3; coverage per package |
| | `w2d5-4-profiling-summary.png` | Before/after table from `docs/profiling-summary.md` |

## Re-create them on your machine (PowerShell)

```powershell
# D1-D3, D5 tests
go test -race -count=1 -v -run "BalanceAggregator|PostgresLedger" ./internal/domain ./internal/store
go test -race -count=1 -v ./internal/webhook ./internal/ratelimit
go test -race -count=1 -v -run "Correlation|AccessLog|Recover|MaxBody|RequireTenant|RateLimit|TestV1" ./internal/http
go test -race -count=1 ./...

# D2 live: retries + graceful drain (Ctrl+C = same shutdown path as SIGTERM)
go run ./cmd/webhook-receiver -fail-first 2 -secret dev-secret
$env:WEBHOOK_URL="http://localhost:9090/webhooks"; $env:WEBHOOK_SECRET="dev-secret"; go run ./cmd/server

# D3 live: small limits make 429/413 easy to see
$env:RATE_LIMIT_RPS="2"; $env:RATE_LIMIT_BURST="5"; $env:MAX_BODY_BYTES="1024"; $env:ENABLE_DEBUG_ROUTES="true"
go run ./cmd/server
curl.exe -si localhost:8080/debug/panic -H "X-Correlation-ID: panic-demo-1"

# D4: see docs/profiling-summary.md "How to reproduce"
```

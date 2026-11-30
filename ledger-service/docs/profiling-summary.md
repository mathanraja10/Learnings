# W2 D4/D5 — Profiling summary (ledger-service v1)

**Setup.** `ledger-service` with PostgreSQL, race detector off; main results on my Windows PC, cross-checked on a 2 vCPU Linux box.
Load: `go run ./cmd/loadgen -c 32 -d 30s -tenants 50 -churn 0.3`, i.e. 32
concurrent clients for 30 s against 50 seeded tenants (60 % transfers, 25 %
summaries, 15 % history reads), plus 30 % of requests from never-seen tenant
IDs (new API keys / spoofed headers) that pass through the rate limiter.
Profiles came from the `net/http/pprof` debug listener (`PPROF_ADDR`,
`localhost:6060`), which is separate from the public port.

The "before" build is the same code started with `PROFILING_LAB=buggy`, which
swaps in two realistic defects:

| Defect | File | What it does |
|---|---|---|
| Goroutine leak | `internal/ratelimit/leaky_lab.go` | Per-tenant token bucket refilled by its **own goroutine + `time.Ticker`**, with no exit path. |
| Allocation hotspot | `internal/http/lab_accesslog.go` | "Log everything" middleware: `io.ReadAll` body, copies headers into a map, `json.MarshalIndent(map[string]any)`, string rewrites. |

## Results

Measured on my Windows machine (Go 1.27.4), 30 s run each:

| Metric | Before (buggy) | After (fixed) | Change |
|---|---|---|---|
| Throughput | 451 rps (13,534 requests) | **1,096 rps** (32,887 requests) | **2.4×** |
| Latency p50 / p95 / p99 | 48.9 / 209.3 / 390.3 ms | 18.9 / 79.0 / 185.2 ms | p99 **−53 %** |
| Goroutines, idle after load | **4,115** | **11** | leak gone |
| Goroutines in `refillLoop` | 4,105 (99.76 %) | 0 | — |
| Access-log allocations (own) | 131 MB = **27.9 %** of 470 MB | slog: tiny share | — |
| Network errors | 0 | 0 | — |

Also reproduced in a Linux workspace (2 vCPU): 432 → 1,083 rps, p99 328 → 68 ms,
goroutines 3,944 → 9, CPU 152 % → 38.5 % of one core. The benchmark below
puts the per-request logger cost at ~10.9 µs / 6.3 KB / 55 allocs (naive)
vs ~2.2 µs / 258 B / 5 allocs (slog).

## 1. Goroutine leak

**Symptom.** Goroutines climbed with traffic and never fell
(`/debug/pprof/goroutine?debug=1`: 8 → 3,787 mid-load → 3,944 ten seconds after
the load stopped). Throughput dropped steadily during the run.

**Diagnosis.**
```
$ go tool pprof -top goroutine.pprof
      3941 99.92%  runtime.gopark
         0     0%  ...ratelimit.(*LeakyTokenBucket).refillLoop   3936 99.80%
$ go tool pprof -list refillLoop goroutine.pprof
         .       3936     71:	for range ticker.C { // BUG: no exit condition
```
One goroutine per tenant ID ever seen (3,936 ≈ 50 seeded + ~3,890 churn
tenants), each blocked on its ticker. The CPU profile showed the second cost:
each ticker fires every 2 ms (500 rps), so ~3,900 tickers kept the scheduler
busy. `refillLoop` was 36.6 % of CPU, and `findRunnable → timers.check` was about 40 %.
That is why throughput fell as more tenants appeared: it was a CPU leak as well as a memory leak.

**Fix** (`internal/ratelimit/tokenbucket.go`). Refill lazily from elapsed time
inside `Allow()` (`tokens = min(burst, tokens + elapsed*rate)`), so there are
**zero goroutines per key**. One janitor goroutine evicts idle buckets, which
keeps memory bounded, and `Close()` stops it during graceful shutdown.
`Allow` costs 136 ns and 0 allocations.

**Regression test.** `TestTokenBucket_NoGoroutinePerKey`: 10,000 tenants add 1
goroutine (the janitor), and `Close()` returns to baseline.

## 2. Allocation hotspot

**Symptom.** High allocation rate and GC work in a service whose real work
is mostly waiting on PostgreSQL.

**Diagnosis.**
```
$ go tool pprof -sample_index=alloc_space -top -focus=NaiveAccessLog -ignore=MaxBodyBytes allocs.pprof
Showing nodes accounting for 79.54MB, 28.08% of 283.31MB total
   31.02MB  ...NaiveAccessLog.func5.1          80.04MB 28.25%
   14.02MB  encoding/json.MarshalIndent        33.52MB 11.83%
    8.50MB  strings.(*Builder).grow
       7MB  encoding/json.mapEncoder.encode
    6.50MB  io.ReadAll
```
`-ignore=MaxBodyBytes` removes the handlers that the logger wraps, which leaves
only the logger's own allocations: 80 MB. That is nearly **2× the entire
transfer path** (43 MB cumulative for `Handler.Transfer`, which includes the
SQL transaction).

**Fix** (`internal/http/middleware.go`, `AccessLog`). Use `log/slog`'s JSON
handler with typed attributes (`slog.String`, `slog.Int`, ...). The fixed
logger does not capture the body, build intermediate maps, use reflection or
rewrite strings. It also no longer writes request bodies (account IDs,
amounts) into logs, which fixes a data-protection problem as well.

**Proof.** `go test -bench AccessLog -benchmem ./internal/http`, with
`BenchmarkAccessLog_None` as the harness baseline.

## What the "after" CPU profile shows

After the fix, CPU time goes to real work: `Handler.Transfer →
TransferIdempotent → pgx ExecPrepared → syscalls`. `refillLoop` does not appear.
The next bottleneck is the database round-trips per transfer
(reserve key → lock 2 rows → 2 updates → 2 ledger inserts → complete key).
Batching the two `UPDATE`s and the two `INSERT`s into one statement each is
the obvious next optimisation. Measure it before making the change.

## How to reproduce

```powershell
# terminal 1 — buggy build
$env:PROFILING_LAB="buggy"; $env:RATE_LIMIT_RPS="500"; $env:RATE_LIMIT_BURST="1000"
go run ./cmd/server

# terminal 2 — load
go run ./cmd/loadgen -c 32 -d 30s -tenants 50 -churn 0.3

# terminal 3 — profiles (start ~5 s into the load)
curl.exe -o cpu.pprof "http://localhost:6060/debug/pprof/profile?seconds=15"
curl.exe "http://localhost:6060/debug/pprof/goroutine?debug=1" | Select-Object -First 1
curl.exe -o goroutine.pprof http://localhost:6060/debug/pprof/goroutine
curl.exe -o allocs.pprof    http://localhost:6060/debug/pprof/allocs

go tool pprof -top goroutine.pprof
go tool pprof -top -cum cpu.pprof
go tool pprof -sample_index=alloc_space -top -focus=NaiveAccessLog -ignore=MaxBodyBytes allocs.pprof
go tool pprof -http=:8081 cpu.pprof        # browser UI with flame graph

# then stop the server (Ctrl+C), clear PROFILING_LAB, and repeat for "after"
Remove-Item Env:PROFILING_LAB
```

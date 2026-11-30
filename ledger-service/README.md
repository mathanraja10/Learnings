# ledger-service (Go) — v1

Multi-tenant ledger, transfers and webhook dispatch service: the Go build
(Weeks 1–2) of the Backend Rosetta Stone capstone.

## What v1 does

| Endpoint | Purpose |
|---|---|
| `GET /health` | Liveness (public) |
| `POST /transfers` | Atomic, idempotent transfer (`Idempotency-Key` required) and a `transfer.completed` webhook |
| `GET /accounts/summary?ids=a,b,c` | Concurrent balance + activity metrics aggregate (errgroup) |
| `GET /accounts/{id}/entries?limit=&cursor=` | Ledger history with keyset/cursor pagination |

Every route except `/health` requires an `X-Tenant-ID` (UUID) header. A
tenant can only see and move its own accounts; anything else returns 404.

### Week 2 map

| Day | Where |
|---|---|
| **D1** errgroup aggregator | `internal/domain/balance_aggregator.go` (balance + metrics sibling workers, `errgroup.WithContext`, `SetLimit`, timeout, `ForTenant`), `internal/store/postgres_ledger_repository.go` (`AccountMetrics`), `migrations/003_create_ledger_entries.sql` |
| **D2** worker pool | `internal/webhook/dispatcher.go` (bounded workers, non-blocking enqueue, exponential backoff + equal jitter, Retry-After, HMAC signing, draining `Shutdown`), `internal/webhook/notifier.go`, `cmd/webhook-receiver` |
| **D3** middleware | `internal/http/middleware.go` (correlation IDs, slog JSON access log, panic recovery, body cap, tenant, rate limit), `internal/ratelimit/tokenbucket.go`, `internal/http/router.go` |
| **D4** pprof | `cmd/server/main.go` (`PPROF_ADDR` debug listener), `cmd/loadgen`, lab defects `internal/ratelimit/leaky_lab.go` + `internal/http/lab_accesslog.go` (`PROFILING_LAB=buggy`) |
| **D5** v1 | keyset pagination (`ListEntries`, `domain.EncodeCursor/DecodeCursor`), `internal/http/v1_integration_test.go`, [`docs/profiling-summary.md`](docs/profiling-summary.md) |

Evidence screenshots are in [`docs/evidence/`](docs/evidence/README.md).

## Layout

```
cmd/server             main: config, wiring, graceful shutdown (HTTP -> webhooks -> DB)
cmd/loadgen            load generator for profiling
cmd/webhook-receiver   local webhook endpoint (verifies HMAC, can fail N attempts)
internal/domain        business rules, interfaces, errgroup aggregator, cursor codec
internal/store         PostgreSQL repositories, EnsureSchema
internal/http          handlers, middleware, router
internal/webhook       dispatcher (worker pool) + Notifier adapter
internal/ratelimit     per-tenant token bucket
internal/requestctx    correlation id / tenant / logger in context.Context
migrations             001 accounts, 002 idempotency_keys, 003 ledger_entries
```

## Run it (Windows PowerShell)

```powershell
# PostgreSQL must be running; .env holds DATABASE_URL
go mod tidy
go test -race ./...                    # needs CGO for -race; drop -race if no C compiler

# The server creates missing tables on start (AUTO_MIGRATE=true), or apply manually:
psql -U postgres -d ledger -f migrations/003_create_ledger_entries.sql

go run ./cmd/webhook-receiver -addr :9090 -fail-first 2 -secret dev-secret    # terminal 1
$env:WEBHOOK_URL="http://localhost:9090/webhooks"; $env:WEBHOOK_SECRET="dev-secret"
$env:ENABLE_DEBUG_ROUTES="true"
go run ./cmd/server                                                            # terminal 2
```

Example calls (use `curl.exe`, because `curl` in Windows PowerShell 5 is `Invoke-WebRequest`):

```powershell
$T="7d0c2a5e-4b1f-4c8e-9a3d-0e5f6a7b8c9d"   # any UUID; create accounts for it with SQL
curl.exe -s -X POST localhost:8080/transfers -H "X-Tenant-ID: $T" -H "Idempotency-Key: k-1" `
  -d '{\"from_account_id\":\"<A>\",\"to_account_id\":\"<B>\",\"amount\":1000}'
curl.exe -s "localhost:8080/accounts/summary?ids=<A>,<B>" -H "X-Tenant-ID: $T"
curl.exe -s "localhost:8080/accounts/<B>/entries?limit=5" -H "X-Tenant-ID: $T"
curl.exe -s "localhost:8080/accounts/<B>/entries?limit=5&cursor=<next_cursor>" -H "X-Tenant-ID: $T"
```

**Graceful shutdown on Windows.** Press Ctrl+C in the server window. It
delivers `os.Interrupt`, which the server handles exactly like `SIGTERM`: stop
accepting HTTP, drain webhooks, then close the DB. `TestDispatcher_DrainsOnRealSIGTERM`
sends a real SIGTERM, so it only runs on Linux/macOS/WSL (`//go:build unix`).

## Configuration

| Variable | Default | |
|---|---|---|
| `DATABASE_URL` | — | required (`.env` is read if unset) |
| `PORT` | 8080 | |
| `LOG_LEVEL` | info | debug / info / warn / error |
| `AUTO_MIGRATE` | true | `EnsureSchema` on start |
| `RATE_LIMIT_RPS` / `RATE_LIMIT_BURST` | 50 / 100 | per tenant |
| `MAX_BODY_BYTES` | 1048576 | 413 above this |
| `WEBHOOK_URL` / `WEBHOOK_SECRET` | — | empty URL disables webhooks |
| `WEBHOOK_WORKERS` / `WEBHOOK_QUEUE_SIZE` / `WEBHOOK_MAX_ATTEMPTS` | 4 / 1000 / 5 | |
| `PPROF_ADDR` | localhost:6060 | `off` disables; never expose publicly |
| `ENABLE_DEBUG_ROUTES` | false | `/debug/panic`, `/debug/slow` |
| `PROFILING_LAB` | — | `buggy` = W2 D4 leak + hotspot |
| `SHUTDOWN_TIMEOUT` | 15s | total drain budget |

## Design notes and known limits

- **Money** is `int64` minor units. Every transfer writes a debit and a credit
  row in the same transaction as the balance update, so the net flow over a
  tenant's ledger is always 0 (this is tested).
- **Keyset pagination** orders by `(created_at DESC, id DESC)`. Both legs of a
  transfer share `NOW()`, so `id` breaks ties. The cursor is opaque base64url
  JSON and is validated on decode (400 when malformed). At 150k rows deep it is
  356× faster than `OFFSET` (see `docs/evidence`).
- **Webhooks are at-least-once only while the process lives.** An event is
  enqueued after the transfer commits. If the queue is full or the process
  crashes, the event is lost (it is logged). The transactional outbox in Week 7
  closes this gap. Receivers should dedupe on `X-Webhook-ID`.
- **Tenant identity** comes from a header. In production it would come from a
  verified credential (API key / JWT).
- `internal/store/postgres_transfer_service.go` is the W1 D4 prototype and is
  no longer wired in.

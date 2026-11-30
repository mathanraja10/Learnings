package http

import (
	"io"
	"log/slog"
	"net/http"
	"os"

	"ledger-service/internal/ratelimit"
)

// RouterConfig wires the HTTP surface. main and the integration tests
// build the same router from it.
type RouterConfig struct {
	Logger       *slog.Logger
	Handler      *Handler
	Limiter      ratelimit.Limiter
	MaxBodyBytes int64 // default 1 MiB

	// EnableDebugRoutes adds GET /debug/panic and GET /debug/slow for
	// demonstrating panic recovery and context cancellation. Never enable
	// in production.
	EnableDebugRoutes bool

	// NaiveAccessLogTo, when non-nil, swaps in the W2 D4 lab logger
	// (PROFILING_LAB=buggy).
	NaiveAccessLogTo io.Writer
}

// NewRouter returns the full middleware chain around all routes:
//
//	public:  GET /health
//	tenant:  POST /transfers
//	         GET  /accounts/summary?ids=a,b,c
//	         GET  /accounts/{id}/entries?limit=&cursor=
func NewRouter(cfg RouterConfig) http.Handler {
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewJSONHandler(os.Stdout, nil))
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = 1 << 20
	}
	if cfg.Limiter == nil {
		cfg.Limiter = ratelimit.NewTokenBucket(50, 100)
	}
	h := cfg.Handler

	// Routes that act for a tenant: identify it, then rate-limit it.
	api := http.NewServeMux()
	api.HandleFunc("/transfers", h.Transfer)
	api.HandleFunc("GET /accounts/summary", h.AccountSummary)
	api.HandleFunc("GET /accounts/{id}/entries", h.AccountEntries)

	root := http.NewServeMux()
	root.HandleFunc("GET /health", h.Health)
	if cfg.EnableDebugRoutes {
		root.HandleFunc("GET /debug/panic", func(http.ResponseWriter, *http.Request) {
			var accounts map[string]int64
			accounts["boom"]++ // nil map write: a real-looking bug
		})
		root.HandleFunc("GET /debug/slow", SlowHandler)
	}
	root.Handle("/", Chain(api, RequireTenant(), RateLimit(cfg.Limiter)))

	accessLog := AccessLog()
	if cfg.NaiveAccessLogTo != nil {
		accessLog = NaiveAccessLog(cfg.NaiveAccessLogTo)
	}

	return Chain(root,
		CorrelationID(cfg.Logger),
		accessLog,
		Recover(),
		MaxBodyBytes(cfg.MaxBodyBytes),
	)
}

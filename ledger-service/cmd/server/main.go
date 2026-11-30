package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/pprof"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ledger-service/internal/domain"
	apphttp "ledger-service/internal/http"
	"ledger-service/internal/ratelimit"
	"ledger-service/internal/store"
	"ledger-service/internal/webhook"
)

// Configuration (environment variables; a .env file in the working
// directory fills in any that are unset):
//
//	DATABASE_URL          required
//	PORT                  8080
//	LOG_LEVEL             info (debug|info|warn|error)
//	AUTO_MIGRATE          true: create missing tables on start-up
//	RATE_LIMIT_RPS        50   tokens per second per tenant
//	RATE_LIMIT_BURST      100  bucket size per tenant
//	MAX_BODY_BYTES        1048576
//	WEBHOOK_URL           ""   (empty: webhooks disabled)
//	WEBHOOK_SECRET        ""   HMAC signing key
//	WEBHOOK_WORKERS       4
//	WEBHOOK_QUEUE_SIZE    1000
//	WEBHOOK_MAX_ATTEMPTS  5
//	PPROF_ADDR            localhost:6060 ("off" disables)
//	ENABLE_DEBUG_ROUTES   false (/debug/panic, /debug/slow)
//	PROFILING_LAB         ""   ("buggy" enables the W2 D4 leak + hotspot)
//	SHUTDOWN_TIMEOUT      15s

func main() {
	loadDotEnv(".env")

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: logLevel()}))
	slog.SetDefault(logger)

	if err := run(logger); err != nil {
		logger.Error("ledger-service exited with error", "error", err.Error())
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}

	// ---- database -----------------------------------------------------
	dbCtx, dbCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer dbCancel()

	pgStore, err := store.NewPostgresStore(dbCtx, databaseURL)
	if err != nil {
		return err
	}
	defer pgStore.Close()

	if envBool("AUTO_MIGRATE", true) {
		if err := store.EnsureSchema(dbCtx, pgStore.DB); err != nil {
			return err
		}
	}

	// ---- webhooks (W2 D2) ---------------------------------------------
	var notifier domain.Notifier = domain.NoopNotifier{}
	var dispatcher *webhook.Dispatcher

	if url := os.Getenv("WEBHOOK_URL"); url != "" {
		dispatcher = webhook.NewDispatcher(webhook.Config{
			Workers:     envInt("WEBHOOK_WORKERS", 4),
			QueueSize:   envInt("WEBHOOK_QUEUE_SIZE", 1000),
			MaxAttempts: envInt("WEBHOOK_MAX_ATTEMPTS", 5),
			Secret:      []byte(os.Getenv("WEBHOOK_SECRET")),
			Logger:      logger.With("component", "webhook"),
		})
		dispatcher.Start()
		notifier = webhook.NewNotifier(dispatcher, url)
	}

	// ---- domain + HTTP ------------------------------------------------
	transferService := domain.NewTransferService(store.NewPostgresTransferRepository(pgStore)).
		WithIdempotency(store.NewPostgresIdempotencyRepository(pgStore)).
		WithNotifier(notifier)

	ledger := store.NewPostgresLedgerRepository(pgStore.DB)
	aggregator := domain.NewBalanceAggregator(store.NewPostgresAccountRepository(pgStore.DB)).
		WithMetrics(ledger).
		WithMaxConcurrency(8). // stay well inside the pgx pool
		WithTimeout(2 * time.Second)

	handler := apphttp.NewHandler(transferService).
		WithAggregator(aggregator).
		WithLedger(ledger)

	rps := envFloat("RATE_LIMIT_RPS", 50)
	burst := envInt("RATE_LIMIT_BURST", 100)

	routerCfg := apphttp.RouterConfig{
		Logger:            logger,
		Handler:           handler,
		MaxBodyBytes:      int64(envInt("MAX_BODY_BYTES", 1<<20)),
		EnableDebugRoutes: envBool("ENABLE_DEBUG_ROUTES", false),
	}

	var closeLimiter func()
	if os.Getenv("PROFILING_LAB") == "buggy" {
		logger.Warn("PROFILING_LAB=buggy: leaking rate limiter and naive access log enabled (W2 D4 lab)")
		routerCfg.Limiter = ratelimit.NewLeakyTokenBucket(rps, burst)
		routerCfg.NaiveAccessLogTo = os.Stdout
		closeLimiter = func() {}
	} else {
		tb := ratelimit.NewTokenBucket(rps, burst)
		routerCfg.Limiter = tb
		closeLimiter = tb.Close
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           apphttp.NewRouter(routerCfg),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	// ---- pprof debug server (W2 D4) -----------------------------------
	// Separate listener, bound to localhost by default: profiles expose
	// internals and /debug/pprof/profile burns CPU, so they must never be
	// reachable through the public port.
	var debugServer *http.Server
	if addr := envString("PPROF_ADDR", "localhost:6060"); addr != "off" {
		debugServer = &http.Server{Addr: addr, Handler: pprofMux(), ReadHeaderTimeout: 5 * time.Second}
		go func() {
			logger.Info("pprof listening", "addr", addr)
			if err := debugServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				logger.Error("pprof server failed", "error", err.Error())
			}
		}()
	}

	// ---- run until SIGINT / SIGTERM -----------------------------------
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("ledger-service listening", "addr", server.Addr,
			"rate_limit_rps", rps, "rate_limit_burst", burst, "webhooks", dispatcher != nil)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-serverErr:
		return err
	}
	stop() // a second Ctrl+C now kills the process immediately

	// ---- graceful shutdown, in dependency order -----------------------
	shutdownCtx, cancel := context.WithTimeout(context.Background(), envDuration("SHUTDOWN_TIMEOUT", 15*time.Second))
	defer cancel()

	// 1. Stop accepting requests; let in-flight requests finish. After this
	//    no new webhook can be produced.
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("http shutdown incomplete", "error", err.Error())
	} else {
		logger.Info("http server stopped")
	}

	// 2. Drain queued and in-flight webhook deliveries.
	if dispatcher != nil {
		if err := dispatcher.Shutdown(shutdownCtx); err != nil {
			logger.Error("webhook drain incomplete", "error", err.Error())
		}
	}

	// 3. Background helpers, then the database (deferred).
	closeLimiter()
	if debugServer != nil {
		_ = debugServer.Close()
	}

	logger.Info("ledger-service stopped")
	return nil
}

func pprofMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index) // heap, goroutine, allocs, block, mutex...
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile) // CPU, ?seconds=N
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	return mux
}

// ---------------------------------------------------------------------------
// configuration helpers
// ---------------------------------------------------------------------------

// loadDotEnv sets KEY=VALUE pairs from path for keys not already set in
// the environment. Missing file is fine.
func loadDotEnv(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if _, set := os.LookupEnv(key); !set {
			_ = os.Setenv(key, strings.Trim(strings.TrimSpace(value), `"'`))
		}
	}
}

func envString(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil {
		return n
	}
	return def
}

func envFloat(key string, def float64) float64 {
	if f, err := strconv.ParseFloat(os.Getenv(key), 64); err == nil {
		return f
	}
	return def
}

func envBool(key string, def bool) bool {
	if b, err := strconv.ParseBool(os.Getenv(key)); err == nil {
		return b
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(key)); err == nil {
		return d
	}
	return def
}

func logLevel() slog.Level {
	var l slog.Level
	if err := l.UnmarshalText([]byte(envString("LOG_LEVEL", "info"))); err != nil {
		return slog.LevelInfo
	}
	return l
}

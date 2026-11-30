// Command webhook-receiver is a local webhook endpoint for demos and manual
// testing of the dispatcher (W2 D2). It verifies signatures and can fail
// the first N attempts of every event so retries and backoff are visible.
//
//	go run ./cmd/webhook-receiver -addr :9090 -fail-first 2 -secret dev-secret
package main

import (
	"flag"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"ledger-service/internal/webhook"
)

func main() {
	addr := flag.String("addr", ":9090", "listen address")
	failFirst := flag.Int("fail-first", 2, "respond 503 to the first N attempts of each event")
	delay := flag.Duration("delay", 0, "artificial processing delay per request")
	secret := flag.String("secret", os.Getenv("WEBHOOK_SECRET"), "HMAC secret (empty skips verification)")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	var mu sync.Mutex
	attempts := map[string]int{}

	http.HandleFunc("POST /webhooks", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		id := r.Header.Get("X-Webhook-ID")

		if *secret != "" && !webhook.Verify([]byte(*secret), r.Header.Get("X-Webhook-Timestamp"), body, r.Header.Get("X-Webhook-Signature")) {
			logger.Warn("rejected: bad signature", "webhook_id", id)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		mu.Lock()
		attempts[id]++
		n := attempts[id]
		mu.Unlock()

		if *delay > 0 {
			time.Sleep(*delay)
		}

		if n <= *failFirst {
			logger.Warn("simulated failure", "webhook_id", id, "attempt_header", r.Header.Get("X-Webhook-Attempt"),
				"status", 503, "correlation_id", r.Header.Get("X-Correlation-ID"))
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}

		logger.Info("webhook accepted", "webhook_id", id, "event", r.Header.Get("X-Webhook-Event"),
			"attempt_header", r.Header.Get("X-Webhook-Attempt"), "signature_ok", *secret != "",
			"correlation_id", r.Header.Get("X-Correlation-ID"), "body", string(body))
		w.WriteHeader(http.StatusNoContent)
	})

	logger.Info("webhook receiver listening", "addr", *addr, "fail_first", *failFirst)
	if err := http.ListenAndServe(*addr, nil); err != nil {
		logger.Error("receiver stopped", "error", err.Error())
		os.Exit(1)
	}
}

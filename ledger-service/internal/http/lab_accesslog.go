package http

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"ledger-service/internal/requestctx"
)

// ============================================================================
// W2 D4 PROFILING LAB — INTENTIONALLY SLOW. Enabled only with
// PROFILING_LAB=buggy.
//
// NaiveAccessLog is the "just log everything while debugging" logger that
// tends to reach production. Per request it:
//
//  1. reads the whole body into memory (io.ReadAll grows its buffer by
//     repeated doubling) and copies it again into a string,
//  2. rebuilds the body reader for the handler (a third copy),
//  3. copies every header into a fresh map, joining multi-values,
//  4. reflects over a map[string]any with json.MarshalIndent, and
//  5. formats the result into yet another string before writing it.
//
// pprof -sample_index=alloc_space shows io.ReadAll, encoding/json
// (mapEncoder, reflect), bytes.growSlice and strings.Join dominating, far
// above the actual ledger work. It also writes request bodies (account
// IDs, amounts) into logs, which is a data-protection problem on its own.
//
// The fix is AccessLog in middleware.go: log/slog's JSON handler with
// typed attributes, no body capture, no intermediate maps.
// ============================================================================
func NaiveAccessLog(out io.Writer) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()

			var body []byte
			if r.Body != nil {
				body, _ = io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(append([]byte(nil), body...)))
			}

			headers := map[string]string{}
			for k, v := range r.Header {
				headers[k] = strings.Join(v, ",")
			}

			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)

			entry := map[string]any{
				"time":           time.Now().Format(time.RFC3339Nano),
				"level":          "INFO",
				"msg":            "http_request",
				"correlation_id": requestctx.CorrelationID(r.Context()),
				"method":         r.Method,
				"path":           r.URL.String(),
				"status":         rec.status,
				"bytes":          rec.bytes,
				"duration_ms":    float64(time.Since(start).Microseconds()) / 1000,
				"headers":        headers,
				"request_body":   string(body),
			}
			line, _ := json.MarshalIndent(entry, "", "  ")
			flat := strings.ReplaceAll(string(line), "\n", "")
			_, _ = io.WriteString(out, flat+"\n")
		})
	}
}

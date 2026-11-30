package http

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strconv"
	"time"

	"ledger-service/internal/domain"
	"ledger-service/internal/ratelimit"
	"ledger-service/internal/requestctx"
)

// W2 D3 middleware. Order (outermost first), see NewRouter:
//
//	CorrelationID -> AccessLog -> Recover -> MaxBodyBytes -> mux
//	                                        API routes add: RequireTenant -> RateLimit
//
// CorrelationID is outermost so every later log line, including a panic,
// carries the ID; Recover sits inside AccessLog so a recovered panic is
// logged as the 500 it became.

const (
	CorrelationIDHeader = "X-Correlation-ID"
	RequestIDHeader     = "X-Request-ID" // accepted as a fallback
	TenantIDHeader      = "X-Tenant-ID"
)

// Middleware wraps an http.Handler.
type Middleware func(http.Handler) http.Handler

// Chain applies middlewares so the first one listed is the outermost.
func Chain(h http.Handler, mws ...Middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

func writeJSONError(w http.ResponseWriter, r *http.Request, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"error":          msg,
		"correlation_id": requestctx.CorrelationID(r.Context()),
	})
}

// ---------------------------------------------------------------------------
// Correlation IDs
// ---------------------------------------------------------------------------

// CorrelationID reuses a well-formed incoming X-Correlation-ID (or
// X-Request-ID) so one ID follows a request across services; otherwise it
// mints one. The ID is echoed in the response, stored in the context, and
// attached to a request-scoped logger.
func CorrelationID(base *slog.Logger) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get(CorrelationIDHeader)
			if id == "" {
				id = r.Header.Get(RequestIDHeader)
			}
			if !validCorrelationID(id) {
				// Never trust arbitrary header bytes into logs (log injection).
				id = newCorrelationID()
			}

			w.Header().Set(CorrelationIDHeader, id)
			ctx := requestctx.WithCorrelationID(r.Context(), id)
			ctx = requestctx.WithLogger(ctx, base.With("correlation_id", id))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func validCorrelationID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '-' || c == '_' || c == '.' || c == ':') {
			return false
		}
	}
	return true
}

func newCorrelationID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// ---------------------------------------------------------------------------
// Structured JSON access log
// ---------------------------------------------------------------------------

// statusRecorder captures the status code and bytes written.
type statusRecorder struct {
	http.ResponseWriter
	status  int
	bytes   int
	written bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.written {
		s.status = code
		s.written = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(p []byte) (int, error) {
	if !s.written {
		s.status = http.StatusOK
		s.written = true
	}
	n, err := s.ResponseWriter.Write(p)
	s.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach the real writer (Flush etc.).
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Hijack keeps websocket-style upgrades working through the recorder.
func (s *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if h, ok := s.ResponseWriter.(http.Hijacker); ok {
		return h.Hijack()
	}
	return nil, nil, errors.New("hijack not supported")
}

func (s *statusRecorder) headerWritten() bool { return s.written }

// AccessLog emits one JSON line per request through the request-scoped
// logger (so it carries correlation_id). Level follows the outcome: 5xx is
// error, 4xx warn, everything else info.
func AccessLog() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

			next.ServeHTTP(rec, r)

			level := slog.LevelInfo
			switch {
			case rec.status >= 500:
				level = slog.LevelError
			case rec.status >= 400:
				level = slog.LevelWarn
			}

			// RequireTenant runs deeper in the chain, so its context is not
			// visible here; log the header (it was validated or rejected).
			requestctx.Logger(r.Context()).LogAttrs(r.Context(), level, "http_request",
				slog.String("method", r.Method),
				slog.String("path", r.URL.Path),
				slog.Int("status", rec.status),
				slog.Int("bytes", rec.bytes),
				slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
				slog.String("tenant_id", r.Header.Get(TenantIDHeader)),
				slog.String("remote_addr", r.RemoteAddr),
			)
		})
	}
}

// ---------------------------------------------------------------------------
// Panic recovery
// ---------------------------------------------------------------------------

// Recover turns a handler panic into a logged 500 instead of a dropped
// connection, so one bad request cannot take the server's response down.
// http.ErrAbortHandler is re-panicked: it is net/http's deliberate "abort
// this response" signal and must keep its meaning.
func Recover() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				v := recover()
				if v == nil {
					return
				}
				if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(v)
				}

				requestctx.Logger(r.Context()).Error("panic recovered",
					"panic", fmt.Sprint(v),
					"method", r.Method,
					"path", r.URL.Path,
					"stack", string(debug.Stack()),
				)

				// If the handler already started the response we cannot
				// change the status; the client sees a truncated body.
				if hw, ok := w.(interface{ headerWritten() bool }); ok && hw.headerWritten() {
					return
				}
				writeJSONError(w, r, http.StatusInternalServerError, "internal server error")
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// ---------------------------------------------------------------------------
// Request body size cap
// ---------------------------------------------------------------------------

// MaxBodyBytes rejects declared oversize bodies up front (413) and wraps
// the body in http.MaxBytesReader so an undeclared (chunked) oversize body
// fails while being read; handlers map *http.MaxBytesError to 413.
func MaxBodyBytes(limit int64) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength > limit {
				writeJSONError(w, r, http.StatusRequestEntityTooLarge,
					fmt.Sprintf("request body exceeds %d bytes", limit))
				return
			}
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, limit)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ---------------------------------------------------------------------------
// Tenant identification + per-tenant rate limiting
// ---------------------------------------------------------------------------

// RequireTenant requires an X-Tenant-ID UUID header and stores it in the
// context. In production this value would come from a verified credential
// (API key, JWT), not a bare header.
func RequireTenant() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tenant := r.Header.Get(TenantIDHeader)
			if !domain.IsUUID(tenant) {
				writeJSONError(w, r, http.StatusBadRequest, TenantIDHeader+" header must be a UUID")
				return
			}
			ctx := requestctx.WithTenantID(r.Context(), tenant)
			ctx = requestctx.WithLogger(ctx, requestctx.Logger(ctx).With("tenant_id", tenant))
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// RateLimit applies a token bucket per tenant. It must run after
// RequireTenant. Responses carry X-RateLimit-Limit / -Remaining, and a 429
// carries Retry-After (whole seconds, rounded up).
func RateLimit(l ratelimit.Limiter) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tenant := requestctx.TenantID(r.Context())
			d := l.Allow(tenant)

			w.Header().Set("X-RateLimit-Limit", strconv.Itoa(d.Limit))
			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(d.Remaining))

			if !d.Allowed {
				secs := int((d.RetryAfter + time.Second - 1) / time.Second)
				if secs < 1 {
					secs = 1
				}
				w.Header().Set("Retry-After", strconv.Itoa(secs))
				requestctx.Logger(r.Context()).Warn("rate limited",
					"retry_after_ms", d.RetryAfter.Milliseconds())
				writeJSONError(w, r, http.StatusTooManyRequests, "rate limit exceeded")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

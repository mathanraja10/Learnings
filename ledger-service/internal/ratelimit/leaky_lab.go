package ratelimit

import (
	"sync"
	"time"
)

// ============================================================================
// W2 D4 PROFILING LAB — INTENTIONALLY BROKEN. Do not use in production.
//
// LeakyTokenBucket is a plausible first attempt at a per-tenant limiter:
// every bucket refills itself with its own time.Ticker goroutine. It is
// only enabled with PROFILING_LAB=buggy, to be found with pprof.
//
// The bug: each new key starts a goroutine that loops forever. Nothing ever
// stops it (no stop channel, no eviction, no Close), so every distinct
// tenant ID ever seen costs one goroutine (~8 KiB stack), one ticker and
// one map entry for the life of the process. Under churn (many tenants,
// API keys or spoofed header values) the goroutine count grows without
// bound; `go tool pprof .../debug/pprof/goroutine` shows thousands parked
// in (*LeakyTokenBucket).refillLoop.
//
// The fix is TokenBucket in tokenbucket.go: refill lazily from elapsed time
// inside Allow (zero goroutines per key) plus ONE janitor with a stop
// channel that evicts idle buckets.
// ============================================================================
type LeakyTokenBucket struct {
	rate  float64
	burst int

	mu      sync.Mutex
	buckets map[string]*leakyBucket
}

type leakyBucket struct {
	mu     sync.Mutex
	tokens int
}

func NewLeakyTokenBucket(rate float64, burst int) *LeakyTokenBucket {
	if rate <= 0 {
		rate = 1
	}
	if burst < 1 {
		burst = 1
	}
	return &LeakyTokenBucket{rate: rate, burst: burst, buckets: map[string]*leakyBucket{}}
}

func (l *LeakyTokenBucket) Allow(key string) Decision {
	l.mu.Lock()
	b, ok := l.buckets[key]
	if !ok {
		b = &leakyBucket{tokens: l.burst}
		l.buckets[key] = b
		go l.refillLoop(b) // BUG: one never-ending goroutine per key
	}
	l.mu.Unlock()

	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tokens > 0 {
		b.tokens--
		return Decision{Allowed: true, Limit: l.burst, Remaining: b.tokens}
	}
	return Decision{Limit: l.burst, RetryAfter: time.Duration(float64(time.Second) / l.rate)}
}

func (l *LeakyTokenBucket) refillLoop(b *leakyBucket) {
	ticker := time.NewTicker(time.Duration(float64(time.Second) / l.rate))
	for range ticker.C { // BUG: no exit condition
		b.mu.Lock()
		if b.tokens < l.burst {
			b.tokens++
		}
		b.mu.Unlock()
	}
}

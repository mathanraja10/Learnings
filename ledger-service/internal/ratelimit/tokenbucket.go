// Package ratelimit implements per-key (per-tenant) token-bucket rate
// limiting. W2 D3.
//
// Each key owns a bucket holding up to Burst tokens that refills at Rate
// tokens per second. A request spends one token; with none left it is
// rejected with the time until the next token. Refill is computed lazily
// from the elapsed time on each call, so there is no goroutine or timer
// per bucket — see leaky_lab.go for the version that does have one, and
// why that leaks (W2 D4).
package ratelimit

import (
	"math"
	"sync"
	"time"
)

// Decision is the outcome of one Allow call.
type Decision struct {
	Allowed    bool
	Limit      int           // bucket capacity (burst)
	Remaining  int           // whole tokens left after this call
	RetryAfter time.Duration // when !Allowed: wait until one token exists
}

// Limiter is what the HTTP middleware needs.
type Limiter interface {
	Allow(key string) Decision
}

type bucket struct {
	tokens   float64
	lastSeen time.Time
}

// TokenBucket is a concurrency-safe set of per-key token buckets.
type TokenBucket struct {
	rate  float64 // tokens per second
	burst float64

	mu      sync.Mutex
	buckets map[string]*bucket

	now     func() time.Time
	idleTTL time.Duration
	stop    chan struct{}
	done    chan struct{}
	once    sync.Once
}

// Option configures a TokenBucket.
type Option func(*TokenBucket)

// WithClock replaces time.Now (tests).
func WithClock(now func() time.Time) Option { return func(l *TokenBucket) { l.now = now } }

// WithIdleTTL sets how long an untouched bucket is kept (default 10m).
func WithIdleTTL(d time.Duration) Option { return func(l *TokenBucket) { l.idleTTL = d } }

// NewTokenBucket allows `rate` requests per second per key with bursts of
// up to `burst`. It starts ONE janitor goroutine that evicts idle buckets so
// memory stays bounded by the number of recently active keys; Close stops
// it.
func NewTokenBucket(rate float64, burst int, opts ...Option) *TokenBucket {
	if rate <= 0 {
		rate = 1
	}
	if burst < 1 {
		burst = 1
	}
	l := &TokenBucket{
		rate:    rate,
		burst:   float64(burst),
		buckets: make(map[string]*bucket),
		now:     time.Now,
		idleTTL: 10 * time.Minute,
		stop:    make(chan struct{}),
		done:    make(chan struct{}),
	}
	for _, opt := range opts {
		opt(l)
	}
	go l.janitor()
	return l
}

// Allow spends one token from key's bucket if one is available.
func (l *TokenBucket) Allow(key string) Decision {
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.burst, lastSeen: now}
		l.buckets[key] = b
	} else {
		// Lazy refill: add what accrued since the last call, capped at burst.
		elapsed := now.Sub(b.lastSeen).Seconds()
		if elapsed > 0 {
			b.tokens = math.Min(l.burst, b.tokens+elapsed*l.rate)
		}
		b.lastSeen = now
	}

	d := Decision{Limit: int(l.burst)}
	if b.tokens >= 1 {
		b.tokens--
		d.Allowed = true
		d.Remaining = int(b.tokens)
		return d
	}

	missing := 1 - b.tokens
	d.RetryAfter = time.Duration(math.Ceil(missing / l.rate * float64(time.Second)))
	return d
}

// Len reports how many buckets are held (tests, metrics).
func (l *TokenBucket) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

// Close stops the janitor goroutine. It is safe to call more than once.
func (l *TokenBucket) Close() {
	l.once.Do(func() {
		close(l.stop)
		<-l.done
	})
}

func (l *TokenBucket) janitor() {
	defer close(l.done)
	ticker := time.NewTicker(l.idleTTL / 2)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			l.evictIdle()
		case <-l.stop:
			return
		}
	}
}

// evictIdle drops buckets untouched for idleTTL. Such a bucket is full
// again anyway, so forgetting it changes no decision.
func (l *TokenBucket) evictIdle() int {
	cutoff := l.now().Add(-l.idleTTL)
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for key, b := range l.buckets {
		if b.lastSeen.Before(cutoff) {
			delete(l.buckets, key)
			n++
		}
	}
	return n
}

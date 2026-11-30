package ratelimit

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func TestTokenBucket_BurstThenReject(t *testing.T) {
	clock := &fakeClock{t: time.Unix(0, 0)}
	l := NewTokenBucket(2, 5, WithClock(clock.Now)) // 2 rps, burst 5
	defer l.Close()

	for i := 0; i < 5; i++ {
		d := l.Allow("tenant-a")
		if !d.Allowed || d.Remaining != 4-i || d.Limit != 5 {
			t.Fatalf("request %d: %+v", i+1, d)
		}
	}
	d := l.Allow("tenant-a")
	if d.Allowed {
		t.Fatal("6th request in the same instant must be rejected")
	}
	if d.RetryAfter != 500*time.Millisecond {
		t.Fatalf("RetryAfter at 2 rps: want 500ms, got %v", d.RetryAfter)
	}
}

func TestTokenBucket_RefillsOverTime(t *testing.T) {
	clock := &fakeClock{t: time.Unix(0, 0)}
	l := NewTokenBucket(10, 3, WithClock(clock.Now))
	defer l.Close()

	for i := 0; i < 3; i++ {
		l.Allow("t")
	}
	if l.Allow("t").Allowed {
		t.Fatal("bucket should be empty")
	}
	clock.Advance(100 * time.Millisecond) // +1 token at 10 rps
	if !l.Allow("t").Allowed {
		t.Fatal("one token should have refilled")
	}
	if l.Allow("t").Allowed {
		t.Fatal("only one token refilled")
	}
	clock.Advance(time.Hour) // refill caps at burst
	for i := 0; i < 3; i++ {
		if !l.Allow("t").Allowed {
			t.Fatalf("request %d after long idle", i+1)
		}
	}
	if l.Allow("t").Allowed {
		t.Fatal("refill must cap at burst")
	}
}

func TestTokenBucket_TenantsAreIsolated(t *testing.T) {
	clock := &fakeClock{t: time.Unix(0, 0)}
	l := NewTokenBucket(1, 2, WithClock(clock.Now))
	defer l.Close()

	l.Allow("noisy")
	l.Allow("noisy")
	if l.Allow("noisy").Allowed {
		t.Fatal("noisy tenant should be limited")
	}
	if !l.Allow("quiet").Allowed {
		t.Fatal("a noisy tenant must not consume a quiet tenant's tokens")
	}
}

// Exactly `burst` of many concurrent requests get through.
func TestTokenBucket_ConcurrentSafety(t *testing.T) {
	clock := &fakeClock{t: time.Unix(0, 0)}
	l := NewTokenBucket(1, 50, WithClock(clock.Now))
	defer l.Close()

	var allowed atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 500; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if l.Allow("shared").Allowed {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	if allowed.Load() != 50 {
		t.Fatalf("500 concurrent requests, burst 50: %d allowed", allowed.Load())
	}
}

func TestTokenBucket_EvictsIdleBuckets(t *testing.T) {
	clock := &fakeClock{t: time.Unix(0, 0)}
	l := NewTokenBucket(1, 1, WithClock(clock.Now), WithIdleTTL(time.Minute))
	defer l.Close()

	for i := 0; i < 100; i++ {
		l.Allow(fmt.Sprintf("tenant-%d", i))
	}
	clock.Advance(30 * time.Second)
	l.Allow("tenant-0") // recently active, must survive
	clock.Advance(45 * time.Second)

	if n := l.evictIdle(); n != 99 {
		t.Fatalf("evicted %d, want 99", n)
	}
	if l.Len() != 1 {
		t.Fatalf("buckets left: %d", l.Len())
	}
}

// W2 D4 regression test: 10,000 distinct tenants must not add goroutines.
func TestTokenBucket_NoGoroutinePerKey(t *testing.T) {
	baseline := runtime.NumGoroutine()
	l := NewTokenBucket(100, 10)
	for i := 0; i < 10_000; i++ {
		l.Allow(fmt.Sprintf("tenant-%d", i))
	}
	during := runtime.NumGoroutine()
	l.Close()
	// The janitor has signalled done; give it a moment to actually exit.
	after := runtime.NumGoroutine()
	for deadline := time.Now().Add(time.Second); after > baseline && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
		after = runtime.NumGoroutine()
	}

	if during > baseline+1 { // +1: the janitor
		t.Fatalf("goroutines grew with keys: baseline %d, during %d", baseline, during)
	}
	if after > baseline {
		t.Fatalf("Close left the janitor running: baseline %d, after %d", baseline, after)
	}
	t.Logf("10,000 tenants: goroutines baseline=%d during=%d after Close=%d", baseline, during, after)
}

// Documents the W2 D4 bug: the lab limiter leaks one goroutine per key.
func TestLeakyTokenBucket_LeaksOneGoroutinePerKey(t *testing.T) {
	baseline := runtime.NumGoroutine()
	l := NewLeakyTokenBucket(100, 10)
	for i := 0; i < 1_000; i++ {
		l.Allow(fmt.Sprintf("tenant-%d", i))
	}
	time.Sleep(50 * time.Millisecond)
	grew := runtime.NumGoroutine() - baseline
	// Unrelated goroutines (e.g. a previous test's janitor) may exit while
	// we measure, so assert "about one per key" rather than an exact count.
	if grew < 900 {
		t.Fatalf("expected the lab limiter to leak ~1000 goroutines, grew by %d", grew)
	}
	t.Logf("BUGGY limiter: 1,000 tenants -> +%d goroutines that never exit", grew)
}

func BenchmarkTokenBucket_Allow(b *testing.B) {
	l := NewTokenBucket(1e9, 1e9)
	defer l.Close()
	keys := make([]string, 1024)
	for i := range keys {
		keys[i] = fmt.Sprintf("tenant-%d", i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		l.Allow(keys[i&1023])
	}
}

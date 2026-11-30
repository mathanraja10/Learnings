// Command loadgen drives realistic traffic at ledger-service for profiling
// (W2 D4). It seeds tenants and accounts directly in PostgreSQL, then runs
// a mix of transfers, summaries and history reads from many concurrent
// clients, plus a share of "churn" requests from never-seen-before tenant
// IDs (new API keys, spoofed headers) that exercises the per-tenant
// rate limiter.
//
//	go run ./cmd/loadgen -url http://localhost:8080 -c 32 -d 30s -tenants 50 -churn 0.3
package main

import (
	"context"
	"crypto/rand"
	"flag"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type tenant struct {
	id       string
	accounts []string
}

func main() {
	baseURL := flag.String("url", "http://localhost:8080", "service base URL")
	concurrency := flag.Int("c", 32, "concurrent clients")
	duration := flag.Duration("d", 30*time.Second, "test duration")
	tenantCount := flag.Int("tenants", 50, "seeded tenants (4 accounts each)")
	churn := flag.Float64("churn", 0.3, "fraction of requests from brand-new tenant IDs")
	dbURL := flag.String("db", envOr("DATABASE_URL", "postgres://postgres:root@localhost:5432/ledger"), "PostgreSQL URL for seeding")
	keep := flag.Bool("keep", false, "keep seeded data after the run")
	flag.Parse()

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, *dbURL)
	if err != nil {
		fail("connect: %v", err)
	}
	defer pool.Close()

	tenants := seed(ctx, pool, *tenantCount)
	if !*keep {
		defer cleanup(pool, tenants)
	}
	fmt.Printf("seeded %d tenants x 4 accounts\n", len(tenants))

	client := &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{MaxIdleConnsPerHost: *concurrency * 2},
	}

	var (
		total     atomic.Int64
		netErrors atomic.Int64
		mu        sync.Mutex
		statuses  = map[string]int{}
		latencies = make([]time.Duration, 0, 1<<16)
	)

	deadline := time.Now().Add(*duration)
	var wg sync.WaitGroup
	for w := 0; w < *concurrency; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			local := map[string]int{}
			var lat []time.Duration
			for time.Now().Before(deadline) {
				req, kind := nextRequest(*baseURL, tenants, *churn)
				start := time.Now()
				resp, err := client.Do(req)
				elapsed := time.Since(start)
				total.Add(1)
				if err != nil {
					netErrors.Add(1)
					continue
				}
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				local[fmt.Sprintf("%-9s %d", kind, resp.StatusCode)]++
				lat = append(lat, elapsed)
			}
			mu.Lock()
			for k, v := range local {
				statuses[k] += v
			}
			latencies = append(latencies, lat...)
			mu.Unlock()
		}()
	}

	progressDone := make(chan struct{})
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		var last int64
		for {
			select {
			case <-t.C:
				n := total.Load()
				fmt.Printf("  ... %6d requests (%5.0f rps)\n", n, float64(n-last)/5)
				last = n
			case <-progressDone:
				return
			}
		}
	}()

	wg.Wait()
	close(progressDone)

	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	pct := func(p float64) time.Duration {
		if len(latencies) == 0 {
			return 0
		}
		return latencies[int(p*float64(len(latencies)-1))]
	}

	n := total.Load()
	fmt.Println()
	fmt.Println("=== loadgen results ===")
	fmt.Printf("duration      %v\n", *duration)
	fmt.Printf("clients       %d\n", *concurrency)
	fmt.Printf("requests      %d (%.0f rps)\n", n, float64(n)/duration.Seconds())
	fmt.Printf("network errs  %d\n", netErrors.Load())
	fmt.Printf("latency       p50=%v p95=%v p99=%v max=%v\n",
		pct(0.50).Round(time.Microsecond*10), pct(0.95).Round(time.Microsecond*10),
		pct(0.99).Round(time.Microsecond*10), pct(1).Round(time.Microsecond*10))
	fmt.Println("responses by kind/status:")
	keys := make([]string, 0, len(statuses))
	for k := range statuses {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("  %-14s %7d\n", k, statuses[k])
	}
}

func nextRequest(base string, tenants []tenant, churn float64) (*http.Request, string) {
	if mrand.Float64() < churn {
		// Never-seen tenant: passes RequireTenant, hits the limiter, then 404s.
		req, _ := http.NewRequest("GET", base+"/accounts/summary?ids="+uuid(), nil)
		req.Header.Set("X-Tenant-ID", uuid())
		return req, "churn"
	}

	t := tenants[mrand.IntN(len(tenants))]
	var req *http.Request
	var kind string

	switch r := mrand.Float64(); {
	case r < 0.6:
		i := mrand.IntN(len(t.accounts))
		j := (i + 1 + mrand.IntN(len(t.accounts)-1)) % len(t.accounts)
		body := fmt.Sprintf(`{"from_account_id":%q,"to_account_id":%q,"amount":%d}`,
			t.accounts[i], t.accounts[j], 1+mrand.IntN(500))
		req, _ = http.NewRequest("POST", base+"/transfers", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", uuid())
		kind = "transfer"
	case r < 0.85:
		req, _ = http.NewRequest("GET", base+"/accounts/summary?ids="+strings.Join(t.accounts, ","), nil)
		kind = "summary"
	default:
		req, _ = http.NewRequest("GET", base+"/accounts/"+t.accounts[mrand.IntN(len(t.accounts))]+"/entries?limit=20", nil)
		kind = "entries"
	}
	req.Header.Set("X-Tenant-ID", t.id)
	return req, kind
}

func seed(ctx context.Context, pool *pgxpool.Pool, n int) []tenant {
	tenants := make([]tenant, n)
	for i := range tenants {
		tenants[i].id = uuid()
		for a := 0; a < 4; a++ {
			id := uuid()
			if _, err := pool.Exec(ctx,
				`INSERT INTO accounts (id, tenant_id, currency, balance) VALUES ($1, $2, 'USD', 1000000000)`,
				id, tenants[i].id); err != nil {
				fail("seed: %v", err)
			}
			tenants[i].accounts = append(tenants[i].accounts, id)
		}
	}
	return tenants
}

func cleanup(pool *pgxpool.Pool, tenants []tenant) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, t := range tenants {
		_, _ = pool.Exec(ctx, `DELETE FROM idempotency_keys WHERE tenant_id = $1`, t.id)
		_, _ = pool.Exec(ctx, `DELETE FROM accounts WHERE tenant_id = $1`, t.id)
	}
	fmt.Println("seeded data removed")
}

func uuid() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

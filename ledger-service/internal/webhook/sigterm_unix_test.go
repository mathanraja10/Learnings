//go:build unix

package webhook

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/signal"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// W2 D2: the same wiring as cmd/server — signal.NotifyContext(SIGTERM) then
// Shutdown — proven with a real SIGTERM sent to this test process. Active
// and queued jobs finish before Shutdown returns.
func TestDispatcher_DrainsOnRealSIGTERM(t *testing.T) {
	var delivered atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		delivered.Add(1)
	}))
	defer srv.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()

	d := NewDispatcher(Config{Workers: 3, QueueSize: 20, Logger: testLogger(t)})
	d.Start()
	for i := 0; i < 9; i++ {
		_ = d.Enqueue(context.Background(), job(srv.URL, i))
	}
	waitFor(t, func() bool { return d.Stats().InFlight == 3 })

	// Kubernetes / systemd / `kill` would send this.
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	select {
	case <-ctx.Done():
		t.Logf("SIGTERM received with %d jobs in flight and %d queued", d.Stats().InFlight, d.Stats().Queued)
	case <-time.After(2 * time.Second):
		t.Fatal("SIGTERM not delivered")
	}

	drainCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := d.Shutdown(drainCtx); err != nil {
		t.Fatalf("drain: %v", err)
	}
	if delivered.Load() != 9 {
		t.Fatalf("drained %d of 9", delivered.Load())
	}
	t.Logf("after SIGTERM all %d jobs were delivered before exit", delivered.Load())
}

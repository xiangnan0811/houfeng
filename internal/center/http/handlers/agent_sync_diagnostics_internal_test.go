package handlers

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"houfeng/internal/center/diagnostics"
)

func TestSyncDiagnosticsAdmissionReadDoesNotMutateLimiter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	limiter := newAgentRequestLimiter(AgentEndpointOptions{Now: func() time.Time { return now }, RateLimit: AgentRateLimitOptions{Window: time.Minute}})
	req := httptest.NewRequest(http.MethodPost, "/api/agent/sync", nil)
	if !limiter.allow(req) {
		t.Fatal("first admission rejected")
	}
	now = now.Add(time.Minute)
	if got := limiter.admitted(); got != 1 {
		t.Fatalf("boundary admission count = %d", got)
	}
	now = now.Add(time.Nanosecond)
	if got := limiter.admitted(); got != 0 {
		t.Fatalf("expired admission count = %d", got)
	}
	if len(limiter.global) != 1 {
		t.Fatalf("reading admission mutated global history: %d", len(limiter.global))
	}
	if !limiter.allow(req) || len(limiter.global) != 1 {
		t.Fatal("subsequent admission did not prune as before")
	}
}

func TestSyncDiagnosticsSlotPeakDoesNotExceedGate(t *testing.T) {
	var metrics diagnostics.Sync
	gate := newAgentSyncInflightGate(1)
	gate.metrics = &metrics
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 500 {
				if gate.acquire() {
					gate.release()
				}
				if snapshot := metrics.Snapshot(); snapshot.Inflight > 1 || snapshot.PeakInflight > 1 {
					t.Errorf("inconsistent gate metrics: %+v", snapshot)
					return
				}
			}
		}()
	}
	wg.Wait()
	if snapshot := metrics.Snapshot(); snapshot.Inflight != 0 || snapshot.PeakInflight != 1 {
		t.Fatalf("final gate metrics: %+v", snapshot)
	}
}

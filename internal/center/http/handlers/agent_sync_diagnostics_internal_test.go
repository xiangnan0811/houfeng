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

func TestSyncGateConcurrentOwnershipAndExhaustion(t *testing.T) {
	var metrics diagnostics.Sync
	metrics.Configure(nil, 2, 0, 0, 0, nil)
	gate := newAgentSyncInflightGate(2)
	gate.metrics = &metrics
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Go(func() {
			for range 100 {
				slot := gate.acquire()
				if slot == nil {
					continue
				}
				slot.tracking.SetHTTPStage(diagnostics.Responding)
				slot.startTask()
				if worker%2 == 0 {
					slot.release(false)
					slot.release(true)
				} else {
					slot.release(true)
					slot.release(false)
				}
			}
		})
	}
	for range 500 {
		s := metrics.Snapshot()
		stages := s.SlotStages
		count := stages.Receiving.Count + stages.CommitWait.Count + stages.Committing.Count + stages.Responding.Count + stages.PredecessorWait.Count + stages.PermitWait.Count + stages.Evaluating.Count + stages.Notifying.Count + stages.Recording.Count
		if s.Inflight > 2 || count != s.Inflight || s.SlotOwnership.HTTPOnly+s.SlotOwnership.Overlap+s.SlotOwnership.TaskOnly != s.Inflight {
			t.Fatalf("live lease invariant: %+v", s)
		}
		if last := s.LastCapacityExhaustion; last != nil {
			v := last.SlotStages
			count = v.Receiving.Count + v.CommitWait.Count + v.Committing.Count + v.Responding.Count + v.PredecessorWait.Count + v.PermitWait.Count + v.Evaluating.Count + v.Notifying.Count + v.Recording.Count
			if last.Inflight != 2 || count != last.Inflight || last.SlotOwnership.HTTPOnly+last.SlotOwnership.Overlap+last.SlotOwnership.TaskOnly != last.Inflight {
				t.Fatalf("exhaustion lease invariant: %+v", last)
			}
		}
	}
	wg.Wait()
	if s := metrics.Snapshot(); s.Inflight != 0 {
		t.Fatalf("leaked slots: %+v", s)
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
				if slot := gate.acquire(); slot != nil {
					slot.release(false)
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

package handlers_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"houfeng/internal/center/agentplan"
	"houfeng/internal/center/backupfence"
	"houfeng/internal/center/diagnostics"
	centerhttp "houfeng/internal/center/http"
	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/syncing"
	"houfeng/internal/contracts/agentapi"
)

type incidentRepoFunc func(context.Context, syncing.Batch) (syncing.Result, error)

func (f incidentRepoFunc) ApplyBatch(ctx context.Context, b syncing.Batch) (syncing.Result, error) {
	return f(ctx, b)
}

type incidentPostFunc func(context.Context, syncing.Batch, syncing.Result) error

func (f incidentPostFunc) AfterSuccessfulSync(ctx context.Context, b syncing.Batch, r syncing.Result) error {
	return f(ctx, b, r)
}

func incidentRequest(instance int, sequence int64) *http.Request {
	body := fmt.Sprintf(`{"protocol_revision":2,"producer_id":%q,"batch_sequence":%d,"allocated_through":%d,"retired_through":0,"session_id":"mas_%d","monitoring_instance_id":"mi_%d","heartbeats":[{"observed_at":"2026-04-23T08:30:00Z","agent_version":"dev","fingerprint":"fp","sync_batch_id":"%s:%d","is_backfilled":%t}]}`, testSyncProducerID, sequence, sequence, instance, instance, testSyncProducerID, sequence, sequence == 1)
	r := httptest.NewRequest(http.MethodPost, agentapi.SyncPath, strings.NewReader(body))
	setSyncAuth(r)
	return r
}

func recorded(b syncing.Batch) syncing.Result {
	return syncing.Result{
		SessionID: b.SessionID, ProducerID: b.ProducerID, BatchSequence: b.BatchSequence,
		BatchDigest: hex.EncodeToString(b.PayloadDigest[:]), Disposition: syncing.ResultDispositionRecorded,
		AcceptedAt: time.Unix(b.BatchSequence, 0).UTC(),
		Plan:       agentplan.SyncPlan{PendingAction: &agentplan.PendingAction{ActionID: "act_1", CommandID: "uptime"}},
	}
}

func TestAgentSyncCommittedHTTPAckBeforeIncidentsAndCapacity(t *testing.T) {
	var commits, streams, rejected atomic.Int32
	started := make(chan context.Context, 32)
	tasks := handlers.NewSyncIncidentTasks(incidentPostFunc(func(ctx context.Context, _ syncing.Batch, _ syncing.Result) error {
		started <- ctx
		<-ctx.Done()
		return ctx.Err()
	}), 33)
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- tasks.Run(ctx) }()
	defer func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	}()
	repo := incidentRepoFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) {
		commits.Add(1)
		return recorded(b), nil
	})
	stream := incidentPostFunc(func(_ context.Context, _ syncing.Batch, _ syncing.Result) error {
		streams.Add(1)
		return nil
	})
	svc := syncing.NewService(repo, syncing.NewCompositePostSyncProcessor(nil, stream))
	server := httptest.NewServer(handlers.AgentSyncWithOptions(svc, handlers.AgentEndpointOptions{
		IncidentTasks: tasks, ReceptionFailure: func(_ context.Context, reason string) {
			if reason == "sync_capacity_exhausted" {
				rejected.Add(1)
			}
		},
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = 3 * time.Second
	send := func(i int) {
		r := incidentRequest(i, 1)
		req, err := http.NewRequest(http.MethodPost, server.URL+agentapi.SyncPath, r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		setSyncAuth(req)
		resp, err := client.Do(req)
		if err != nil {
			t.Error(err)
			return
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if i == 32 {
			if resp.StatusCode != 503 || resp.Header.Get("Retry-After") != "5" {
				t.Errorf("capacity status=%d retry=%s", resp.StatusCode, resp.Header.Get("Retry-After"))
			}
			return
		}
		var ack agentapi.SyncResponse
		if resp.StatusCode != 200 || json.Unmarshal(body, &ack) != nil || ack.SessionID != fmt.Sprintf("mas_%d", i) || ack.ProducerID != testSyncProducerID || ack.BatchSequence != 1 || len(ack.BatchDigest) != 64 || ack.Disposition != "recorded" || ack.Plan == nil || ack.Plan.PendingAction == nil || ack.Plan.PendingAction.ActionID != "act_1" {
			t.Errorf("incomplete ACK for instance %d: status=%d", i, resp.StatusCode)
		}
	}
	for wave := range 2 {
		var wg sync.WaitGroup
		for i := range 16 {
			wg.Go(func() { send(wave*16 + i) })
		}
		wg.Wait()
		if t.Failed() {
			return
		}
		for range 16 {
			select {
			case work := <-started:
				if work.Err() != nil {
					t.Fatalf("client completion cancelled work: %v", work.Err())
				}
			case <-time.After(3 * time.Second):
				t.Fatal("committed evaluation missing")
			}
		}
	}
	send(32)
	if commits.Load() != 32 || streams.Load() != 32 || rejected.Load() != 1 {
		t.Fatalf("commits=%d streams=%d rejected=%d", commits.Load(), streams.Load(), rejected.Load())
	}
}

func TestAgentSyncCommittedPoolHeadroomAndSharedCapacity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var alerts diagnostics.Alerts
		var releases atomic.Int32
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		unlock := make(chan struct{})
		tasks := handlers.NewSyncIncidentTasks(incidentPostFunc(func(work context.Context, _ syncing.Batch, _ syncing.Result) error {
			select {
			case <-unlock:
				return nil
			case <-work.Done():
				return work.Err()
			}
		}), 4)
		tasks.SetDiagnostics(&alerts)
		go tasks.Run(ctx)
		commits := 0
		repo := incidentRepoFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) {
			commits++
			return recorded(b), nil
		})
		var slots diagnostics.Sync
		h := handlers.AgentSyncWithOptions(syncing.NewService(repo), handlers.AgentEndpointOptions{IncidentTasks: tasks, Diagnostics: &slots})
		start := time.Now()
		for i := range 40 {
			request, release := handlers.WithSyncFence(ctx, func() { releases.Add(1) })
			w := httptest.NewRecorder()
			h.ServeHTTP(w, incidentRequest(i, 1).WithContext(request))
			release()
			if i < 32 && w.Code != 200 || i >= 32 && (w.Code != 503 || w.Header().Get("Retry-After") != "5") {
				t.Fatalf("request %d status=%d", i, w.Code)
			}
			time.Sleep(75 * time.Millisecond)
		}
		synctest.Wait()
		if got := alerts.Snapshot(); got.Running != 3 || got.Queued != 29 || commits != 32 || releases.Load() != 8 || time.Since(start) != 3*time.Second {
			t.Fatalf("blocked: alerts=%+v commits=%d releases=%d elapsed=%v", got, commits, releases.Load(), time.Since(start))
		}
		busy := slots.Snapshot()
		last := busy.LastCapacityExhaustion
		if last == nil || last.Inflight != 32 || last.SlotOwnership.TaskOnly != 32 || last.SlotStages.Evaluating.Count != 3 || last.SlotStages.PermitWait.Count != 29 || busy.CapacityExhausted != 8 {
			t.Fatalf("saturated: %+v last=%+v", busy, last)
		}
		time.Sleep(200 * time.Millisecond)
		close(unlock)
		synctest.Wait()
		if got := alerts.Snapshot(); got.Completed != 32 || got.Failed != 0 || got.Queued != 0 || got.Running != 0 || releases.Load() != 40 {
			t.Fatalf("drained: alerts=%+v releases=%d", got, releases.Load())
		}
		time.Sleep(61 * time.Second)
		if got := slots.Snapshot(); got.Inflight != 0 || got.CapacityExhausted != 0 || got.CapacityExhaustedTotal != 8 || got.LastCapacityExhaustion == nil || *got.LastCapacityExhaustion != *last {
			t.Fatalf("drained past rolling window: %+v", got)
		}
	})
}

func TestAgentSyncIncidentPermitAfterPredecessorAndShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var alerts diagnostics.Alerts
		var releases atomic.Int32
		tasks := handlers.NewSyncIncidentTasks(incidentPostFunc(func(work context.Context, _ syncing.Batch, r syncing.Result) error {
			if r.AcceptedAt.Unix() != 1 {
				t.Error("successor started while predecessor still held its lane")
			}
			<-work.Done()
			return work.Err()
		}), 4)
		tasks.SetDiagnostics(&alerts)
		done := make(chan struct{})
		go func() { _ = tasks.Run(ctx); close(done) }()
		repo := incidentRepoFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) { return recorded(b), nil })
		h := handlers.AgentSyncWithOptions(syncing.NewService(repo), handlers.AgentEndpointOptions{IncidentTasks: tasks})
		for i, id := range []int{1, 1, 1, 2, 3, 4} {
			seq := int64(1)
			if id == 1 {
				seq = int64(i + 1)
			}
			request, release := handlers.WithSyncFence(ctx, func() { releases.Add(1) })
			w := httptest.NewRecorder()
			h.ServeHTTP(w, incidentRequest(id, seq).WithContext(request))
			release()
			synctest.Wait()
			if w.Code != 200 {
				t.Fatalf("request %d status=%d", i, w.Code)
			}
		}
		if got := alerts.Snapshot(); got.Running != 3 || got.Queued != 3 || releases.Load() != 0 {
			t.Fatalf("same-lane waiters starved other lanes: %+v", got)
		}
		cancel()
		<-done
		if got := alerts.Snapshot(); got.Completed != 6 || got.Canceled != 6 || got.RunMeasurements != 3 || got.Queued != 0 || got.Running != 0 || releases.Load() != 6 {
			t.Fatalf("shutdown: alerts=%+v releases=%d", got, releases.Load())
		}
	})
}

type brokenAck struct{ *httptest.ResponseRecorder }

func (brokenAck) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestAgentSyncIncidentOrderingDisconnectAndReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var seen []int64
		first := make(chan struct{})
		tasks := handlers.NewSyncIncidentTasks(incidentPostFunc(func(ctx context.Context, b syncing.Batch, r syncing.Result) error {
			seq := r.AcceptedAt.Unix()
			if ctx.Err() != nil || b.SyncToken != "" || r.Plan.PendingAction != nil || len(b.Heartbeats) != 1 || b.Heartbeats[0].IsBackfilled != (seq == 1) {
				t.Errorf("invalid trigger for %d", seq)
			}
			seen = append(seen, seq)
			if seq == 1 {
				<-first
			}
			return nil
		}), 4)
		go tasks.Run(ctx)
		requestCtx, disconnect := context.WithCancel(ctx)
		var original syncing.Batch
		repo := incidentRepoFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) {
			result := recorded(b)
			switch b.BatchSequence {
			case 1:
				disconnect()
			case 2:
				original = b
			case 3:
				result.Disposition = syncing.ResultDispositionExactDuplicate
			case 4:
				result.Disposition = syncing.ResultDispositionSuppressed
			case 5:
				result.Disposition = syncing.ResultDispositionDeferred
			}
			return result, nil
		})
		h := handlers.AgentSyncWithOptions(syncing.NewService(repo), handlers.AgentEndpointOptions{IncidentTasks: tasks})
		h.ServeHTTP(brokenAck{httptest.NewRecorder()}, incidentRequest(1, 1).WithContext(requestCtx))
		for seq := int64(2); seq <= 5; seq++ {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, incidentRequest(1, seq))
			if w.Code != http.StatusOK {
				t.Fatalf("sequence %d status=%d", seq, w.Code)
			}
		}
		original.Heartbeats[0].IsBackfilled = true
		synctest.Wait()
		if fmt.Sprint(seen) != "[1]" {
			t.Fatalf("overlapping evaluations: %v", seen)
		}
		close(first)
		synctest.Wait()
		if fmt.Sprint(seen) != "[1 2]" {
			t.Fatalf("recorded triggers: %v", seen)
		}
	})
}

func TestAgentSyncIncidentDeadlineAndStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var alerts diagnostics.Alerts
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		exit := make(chan struct{})
		var reason error
		tasks := handlers.NewSyncIncidentTasks(incidentPostFunc(func(ctx context.Context, _ syncing.Batch, _ syncing.Result) error {
			<-ctx.Done()
			reason = ctx.Err()
			if errors.Is(reason, context.Canceled) {
				<-exit
			}
			return reason
		}), 1)
		tasks.SetDiagnostics(&alerts)
		stopped := make(chan struct{})
		go func() { _ = tasks.Run(ctx); close(stopped) }()
		repo := incidentRepoFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) { return recorded(b), nil })
		h := handlers.AgentSyncWithOptions(syncing.NewService(repo), handlers.AgentEndpointOptions{IncidentTasks: tasks, RateLimit: handlers.AgentRateLimitOptions{MaxSyncInflight: 1}})
		send := func(seq int64) int {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, incidentRequest(1, seq))
			return w.Code
		}
		if send(1) != 200 {
			t.Fatal("first sync rejected")
		}
		time.Sleep(13 * time.Second)
		synctest.Wait()
		if !errors.Is(reason, context.DeadlineExceeded) || send(2) != 200 {
			t.Fatal("timeout did not release capacity")
		}
		synctest.Wait()
		cancel()
		synctest.Wait()
		if !errors.Is(reason, context.Canceled) {
			t.Fatal("shutdown did not cancel work")
		}
		select {
		case <-stopped:
			t.Fatal("worker stopped before evaluation cleanup")
		default:
		}
		close(exit)
		<-stopped
		if got := alerts.Snapshot(); got.Completed != 2 || got.Failed != 2 || got.TimedOut != 1 || got.Canceled != 1 || got.Running != 0 || got.Queued != 0 {
			t.Fatalf("deadline and cancellation counters: %+v", got)
		}
		if send(3) != 503 {
			t.Fatal("accepted a new sync after shutdown")
		}
	})
}

func TestAgentSyncIncidentFreezeBudgetIncludesQueuedWorkAndRecords(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		start := time.Now()
		var calls int
		var released atomic.Int32
		tasks := handlers.NewSyncIncidentTasks(incidentPostFunc(func(ctx context.Context, _ syncing.Batch, _ syncing.Result) error {
			calls++
			<-ctx.Done()
			write, cancel := syncing.IncidentRecordContext(ctx)
			defer cancel()
			<-write.Done()
			return write.Err()
		}), 1)
		go tasks.Run(ctx)
		repo := incidentRepoFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) { return recorded(b), nil })
		h := handlers.AgentSyncWithOptions(syncing.NewService(repo), handlers.AgentEndpointOptions{IncidentTasks: tasks})
		for _, seq := range []int64{1, 2} {
			request, release := handlers.WithSyncFence(ctx, func() { released.Add(1) })
			w := httptest.NewRecorder()
			h.ServeHTTP(w, incidentRequest(1, seq).WithContext(request))
			release()
			if w.Code != http.StatusOK {
				t.Fatalf("sync %d status=%d", seq, w.Code)
			}
		}
		time.Sleep(14 * time.Second)
		synctest.Wait()
		if released.Load() != 0 || calls != 1 {
			t.Fatalf("lease released during write or queued task overtook: releases=%d calls=%d", released.Load(), calls)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if released.Load() != 2 || calls != 1 || time.Since(start) >= 20*time.Second {
			t.Fatalf("queue renewed budget: releases=%d calls=%d elapsed=%v", released.Load(), calls, time.Since(start))
		}
	})
}

func TestAgentSyncIncidentHoldsBackupFenceAfterACK(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "backup")
	if err := backupfence.Prepare(dir); err != nil {
		t.Fatal(err)
	}
	join := func(name string) *backupfence.Participant {
		p, release, err := backupfence.Join(t.Context(), dir, name)
		if err != nil {
			t.Fatal(err)
		}
		release()
		t.Cleanup(func() { p.Close() })
		return p
	}
	center := join("center")
	join("processor")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	drain := make(chan struct{})
	tasks := handlers.NewSyncIncidentTasks(incidentPostFunc(func(ctx context.Context, _ syncing.Batch, _ syncing.Result) error {
		select {
		case <-drain:
		case <-ctx.Done():
			t.Error("freeze canceled an admitted task")
		}
		return nil
	}), 1)
	stopped := make(chan error, 1)
	go func() { stopped <- tasks.Run(ctx) }()
	repo := incidentRepoFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) { return recorded(b), nil })
	h := centerhttp.BackupFence(center, handlers.AgentSyncWithOptions(syncing.NewService(repo), handlers.AgentEndpointOptions{IncidentTasks: tasks}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, incidentRequest(1, 1))
	cut, end := context.WithTimeout(ctx, 3*time.Second)
	defer end()
	frozen := make(chan error, 1)
	go func() { frozen <- backupfence.WithFreeze(cut, dir, func(context.Context) error { return nil }) }()
	select {
	case err := <-frozen:
		t.Errorf("freeze before evaluation drained: %v", err)
	case <-time.After(80 * time.Millisecond):
		close(drain)
		if err := <-frozen; err != nil {
			t.Error(err)
		}
	}
	cancel()
	if err := <-stopped; err != nil || w.Code != http.StatusOK {
		t.Fatalf("stop=%v status=%d", err, w.Code)
	}
}

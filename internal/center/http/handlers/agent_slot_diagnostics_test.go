package handlers_test

import (
	"context"
	"net/http/httptest"
	"testing"
	"testing/synctest"

	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/syncing"
)

func TestSyncSlotRecordingContextPreservesTracking(t *testing.T) {
	var metrics diagnostics.Sync
	slot := metrics.AcquireSlot()
	slot.StartTask(diagnostics.Evaluating)
	work, cancel := syncing.NewIncidentTask(diagnostics.WithSlot(t.Context(), slot))
	defer cancel()
	restoreNotify := diagnostics.EnterSlotStage(work, diagnostics.Notifying)
	record, cancelRecord := syncing.IncidentRecordContext(work)
	defer cancelRecord()
	restoreRecord := diagnostics.EnterSlotStage(record, diagnostics.Recording)
	if s := metrics.Snapshot(); s.SlotStages.Recording.Count != 1 {
		t.Fatalf("recording context lost slot: %+v", s)
	}
	restoreRecord()
	restoreNotify()
	if s := metrics.Snapshot(); s.SlotStages.Evaluating.Count != 1 {
		t.Fatalf("recording stage did not restore: %+v", s)
	}
	slot.EndTask()
	slot.EndHTTP()
}

type slotBlockingWriter struct {
	*httptest.ResponseRecorder
	started chan struct{}
	unblock chan struct{}
}

func (w *slotBlockingWriter) Write(p []byte) (int, error) {
	close(w.started)
	<-w.unblock
	return w.ResponseRecorder.Write(p)
}

func TestSyncSlotTaskFinishesBeforeResponse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var metrics diagnostics.Sync
		taskStarted, taskFinish := make(chan struct{}), make(chan struct{})
		tasks := handlers.NewSyncIncidentTasks(incidentPostFunc(func(ctx context.Context, _ syncing.Batch, _ syncing.Result) error {
			restore := diagnostics.EnterSlotStage(ctx, diagnostics.Notifying)
			defer restore()
			close(taskStarted)
			<-taskFinish
			return nil
		}), 2)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go tasks.Run(ctx)
		repo := incidentRepoFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) { return recorded(b), nil })
		h := handlers.AgentSyncWithOptions(syncing.NewService(repo), handlers.AgentEndpointOptions{Diagnostics: &metrics, IncidentTasks: tasks, RateLimit: handlers.AgentRateLimitOptions{MaxSyncInflight: 1}})
		writer := &slotBlockingWriter{ResponseRecorder: httptest.NewRecorder(), started: make(chan struct{}), unblock: make(chan struct{})}
		done := make(chan struct{})
		go func() { h.ServeHTTP(writer, incidentRequest(1, 1)); close(done) }()
		<-writer.started
		<-taskStarted
		if s := metrics.Snapshot(); s.Inflight != 1 || s.SlotOwnership.Overlap != 1 || s.SlotStages.Notifying.Count != 1 {
			t.Fatalf("overlap: %+v", s)
		}
		out := httptest.NewRecorder()
		h.ServeHTTP(out, incidentRequest(2, 1))
		if s := metrics.Snapshot(); out.Code != 503 || s.CapacityExhaustedTotal != 1 || s.LastCapacityExhaustion == nil || s.LastCapacityExhaustion.SlotStages.Notifying.Count != 1 || s.LastCapacityExhaustion.SlotOwnership.Overlap != 1 {
			t.Fatalf("exhaustion: %+v", s)
		}
		last := *metrics.Snapshot().LastCapacityExhaustion
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/agent/sync", nil))
		if s := metrics.Snapshot(); s.CapacityExhaustedTotal != 1 || *s.LastCapacityExhaustion != last || s.Unauthorized != 1 {
			t.Fatalf("unrelated error replaced exhaustion: %+v", s)
		}
		close(taskFinish)
		synctest.Wait()
		if s := metrics.Snapshot(); s.Inflight != 1 || s.SlotOwnership.HTTPOnly != 1 || s.SlotStages.Responding.Count != 1 {
			t.Fatalf("response owns slot: %+v", s)
		}
		close(writer.unblock)
		<-done
		if s := metrics.Snapshot(); s.Inflight != 0 || s.LastCapacityExhaustion.SlotOwnership.Overlap != 1 {
			t.Fatalf("released: %+v", s)
		}
	})
}

func TestSyncSlotCommitAndQueueStages(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var metrics diagnostics.Sync
		commitStarted, commitFinish := make(chan struct{}), make(chan struct{})
		evaluateStarted, evaluateFinish := make(chan struct{}), make(chan struct{})
		tasks := handlers.NewSyncIncidentTasks(incidentPostFunc(func(context.Context, syncing.Batch, syncing.Result) error {
			select {
			case evaluateStarted <- struct{}{}:
			default:
			}
			<-evaluateFinish
			return nil
		}), 2)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go tasks.Run(ctx)
		repo := incidentRepoFunc(func(_ context.Context, b syncing.Batch) (syncing.Result, error) {
			if b.MonitoringInstanceID == "mi_1" && b.BatchSequence == 1 {
				close(commitStarted)
				<-commitFinish
			}
			return recorded(b), nil
		})
		h := handlers.AgentSyncWithOptions(syncing.NewService(repo), handlers.AgentEndpointOptions{Diagnostics: &metrics, IncidentTasks: tasks})
		firstDone, secondDone, thirdDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
		go func() { h.ServeHTTP(httptest.NewRecorder(), incidentRequest(1, 1)); close(firstDone) }()
		<-commitStarted
		go func() { h.ServeHTTP(httptest.NewRecorder(), incidentRequest(1, 2)); close(secondDone) }()
		synctest.Wait()
		if s := metrics.Snapshot(); s.SlotStages.Committing.Count != 1 || s.SlotStages.CommitWait.Count != 1 {
			t.Fatalf("commit stages: %+v", s)
		}
		close(commitFinish)
		<-firstDone
		<-secondDone
		go func() { h.ServeHTTP(httptest.NewRecorder(), incidentRequest(2, 1)); close(thirdDone) }()
		<-thirdDone
		synctest.Wait()
		if s := metrics.Snapshot(); s.Inflight != 3 || s.SlotOwnership.TaskOnly != 3 || s.SlotStages.Evaluating.Count != 1 || s.SlotStages.PredecessorWait.Count != 1 || s.SlotStages.PermitWait.Count != 1 {
			t.Fatalf("queue stages: %+v", s)
		}
		close(evaluateFinish)
		synctest.Wait()
		if s := metrics.Snapshot(); s.Inflight != 0 {
			t.Fatalf("queue did not drain: %+v", s)
		}
	})
}

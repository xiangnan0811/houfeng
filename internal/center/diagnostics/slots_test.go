package diagnostics

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestSlotStagesOwnershipAndExhaustionSnapshot(t *testing.T) {
	now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.FixedZone("test", 3600))
	var metrics Sync
	metrics.Configure(func() time.Time { return now }, 2, 0, 0, 0, nil)
	a, b := metrics.AcquireSlot(), metrics.AcquireSlot()
	a.SetHTTPStage(CommitWait)
	now = now.Add(2 * time.Second)
	a.SetHTTPStage(Committing)
	b.SetHTTPStage(Responding)
	b.StartTask(PredecessorWait)
	now = now.Add(3 * time.Second)
	b.SetTaskStage(PermitWait)
	b.SetTaskStage(Evaluating)
	ctx := WithSlot(context.Background(), b)
	restoreNotify := EnterSlotStage(ctx, Notifying)
	restoreRecord := EnterSlotStage(ctx, Recording)
	now = now.Add(4 * time.Second)
	s := metrics.Snapshot()
	if s.Inflight != 2 || s.SlotOwnership.HTTPOnly != 1 || s.SlotOwnership.Overlap != 1 || s.SlotStages.Committing.Count != 1 || s.SlotStages.Committing.OldestMS != 7000 || s.SlotStages.Recording.Count != 1 || s.SlotStages.Recording.OldestMS != 4000 {
		t.Fatalf("live stages: %+v", s)
	}
	metrics.RecordCapacityExhaustion()
	last := metrics.Snapshot().LastCapacityExhaustion
	if last == nil || last.At.Location() != time.UTC || last.SlotLimit != 2 || last.Inflight != 2 || last.SlotStages != s.SlotStages || last.SlotOwnership != s.SlotOwnership {
		t.Fatalf("exhaustion: %+v", last)
	}
	restoreRecord()
	if metrics.Snapshot().SlotStages.Notifying.Count != 1 {
		t.Fatal("recording did not restore notifying")
	}
	restoreNotify()
	if metrics.Snapshot().SlotStages.Evaluating.Count != 1 {
		t.Fatal("notifying did not restore evaluating")
	}
	now = now.Add(61 * time.Second)
	if got := metrics.Snapshot(); got.SlotStages.Evaluating.Count != 1 || got.SlotStages.Evaluating.OldestMS != 61000 || *got.LastCapacityExhaustion != *last {
		t.Fatalf("long-lived slot: %+v", got)
	}
	b.EndTask()
	if got := metrics.Snapshot(); got.SlotOwnership.HTTPOnly != 2 || got.SlotStages.Responding.Count != 1 {
		t.Fatalf("task-first fallback: %+v", got)
	}
	b.EndHTTP()
	a.StartTask(PredecessorWait)
	a.EndHTTP()
	if got := metrics.Snapshot(); got.Inflight != 1 || got.SlotOwnership.TaskOnly != 1 || got.SlotStages.PredecessorWait.Count != 1 {
		t.Fatalf("http-first handoff: %+v", got)
	}
	a.EndTask()
	now = now.Add(61 * time.Second)
	metrics.Record(SyncEvent{Outcome: "internal_errors"})
	got := metrics.Snapshot()
	if got.Inflight != 0 || got.CapacityExhaustedTotal != 1 || got.LastCapacityExhaustion == nil || *got.LastCapacityExhaustion != *last {
		t.Fatalf("persistent exhaustion: %+v", got)
	}
	got.LastCapacityExhaustion.Inflight = 99
	if metrics.Snapshot().LastCapacityExhaustion.Inflight != 2 {
		t.Fatal("snapshot exposed mutable exhaustion state")
	}
}

func TestSlotConcurrentSnapshots(t *testing.T) {
	var metrics Sync
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 100 {
				slot := metrics.AcquireSlot()
				slot.StartTask(Evaluating)
				ctx := WithSlot(context.Background(), slot)
				restore := EnterSlotStage(ctx, Notifying)
				restore()
				slot.EndHTTP()
				slot.EndTask()
			}
		})
	}
	for range 100 {
		s := metrics.Snapshot()
		counts := s.SlotStages.Receiving.Count + s.SlotStages.CommitWait.Count + s.SlotStages.Committing.Count + s.SlotStages.Responding.Count + s.SlotStages.PredecessorWait.Count + s.SlotStages.PermitWait.Count + s.SlotStages.Evaluating.Count + s.SlotStages.Notifying.Count + s.SlotStages.Recording.Count
		if counts != s.Inflight || s.SlotOwnership.HTTPOnly+s.SlotOwnership.Overlap+s.SlotOwnership.TaskOnly != s.Inflight {
			t.Fatalf("inconsistent snapshot: %+v", s)
		}
	}
	wg.Wait()
	if metrics.Snapshot().Inflight != 0 {
		t.Fatal("leaked slot")
	}
}

package diagnostics

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSyncRollingWindowAndLiveCardinality(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var metrics Sync
	metrics.Configure(func() time.Time { return now }, 3, 7, 5, 90*time.Second, func() int { return 4 })
	metrics.Record(SyncEvent{Outcome: "success", Disposition: "recorded", LiveInstance: "one", Duration: 3 * time.Millisecond, UploadBytes: 20, Backfill: true})
	metrics.Record(SyncEvent{Outcome: "success", Disposition: "deferred", LiveInstance: "one", Duration: 7 * time.Millisecond, ResponseBytes: 3})
	now = now.Add(time.Second)
	metrics.Record(SyncEvent{Outcome: "success", LiveInstance: "two", Duration: 2 * time.Millisecond})
	s := metrics.Snapshot()
	if s.WindowSeconds != 1 || s.Requests != 3 || s.Success != 3 || s.ActiveAgents != 2 || s.Backfill != 1 || s.BackfillBytes != 20 || s.UploadBytes != 20 || s.ResponseBytes != 3 || s.Admitted != 4 || s.BudgetSeconds != 90 || s.P95MS != 10 || s.Recorded != 1 || s.Deferred != 1 {
		t.Fatalf("snapshot: %+v", s)
	}
	now = now.Add(59 * time.Second)
	s = metrics.Snapshot()
	if s.Requests != 1 || s.ActiveAgents != 1 || s.WindowSeconds != 60 {
		t.Fatalf("expired snapshot: %+v", s)
	}
	now = now.Add(time.Second)
	if s = metrics.Snapshot(); s.Requests != 0 || s.ActiveAgents != 0 {
		t.Fatalf("expired snapshot: %+v", s)
	}
}

func TestSyncActiveBoundAndTruncation(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var metrics Sync
	metrics.Configure(func() time.Time { return now }, 0, 0, 0, 0, nil)
	for i := range maxActiveAgents + 1 {
		metrics.Record(SyncEvent{Outcome: "success", LiveInstance: string(rune(i + 1))})
	}
	if s := metrics.Snapshot(); s.ActiveAgents != maxActiveAgents || !s.ActiveTruncated {
		t.Fatalf("bound: %+v", s)
	}
	now = now.Add(time.Minute)
	if s := metrics.Snapshot(); s.ActiveAgents != 0 || s.ActiveTruncated {
		t.Fatalf("expiry: %+v", s)
	}
}

func TestSyncSnapshotDoesNotExposeEventData(t *testing.T) {
	var metrics Sync
	metrics.Record(SyncEvent{Outcome: "success", LiveInstance: "secret-instance"})
	metrics.Record(SyncEvent{Outcome: "secret-outcome", Disposition: "secret-disposition"})
	encoded, err := json.Marshal(metrics.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "secret-") {
		t.Fatalf("private event data in snapshot: %s", encoded)
	}
}

func TestSyncConcurrentRecordAndSnapshot(t *testing.T) {
	var metrics Sync
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				slot := metrics.AcquireSlot()
				metrics.Record(SyncEvent{Outcome: "success", LiveInstance: "one"})
				slot.EndHTTP()
				_ = metrics.Snapshot()
			}
		}()
	}
	wg.Wait()
	if s := metrics.Snapshot(); s.Requests != 800 || s.Success != 800 || s.Inflight != 0 || s.ActiveAgents != 1 {
		t.Fatalf("concurrent snapshot: %+v", s)
	}
}

func BenchmarkSyncRecord(b *testing.B) {
	var metrics Sync
	event := SyncEvent{Outcome: "success", LiveInstance: "mi_001", Duration: 3 * time.Millisecond, UploadBytes: 1024}
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			metrics.Record(event)
		}
	})
}

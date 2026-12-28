package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDiagnosticSnapshotsPendingAndFailure(t *testing.T) {
	var nilSampler *DiagnosticSampler
	initial := nilSampler.Snapshot()
	encoded, err := json.Marshal(initial)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{`"status":"pending"`, `"database_bytes":null`, `"wal_bytes":null`, `"wal_generated_bytes":null`, `"wal_stats_reset_at":null`, `"attachment_bytes":null`, `"tables":[]`, `"history":[]`} {
		if !strings.Contains(string(encoded), part) {
			t.Fatalf("missing %s in %s", part, encoded)
		}
	}
	sampler := NewDiagnosticSampler(nil)
	sampler.sample(context.Background())
	if got := sampler.Snapshot(); got.Status != "unavailable" || got.Error != "database_unavailable" || got.SampledAt != nil {
		t.Fatalf("failure snapshot: %+v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sampler.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var nilReceiver *ReceiverHealthObserver
	if got := nilReceiver.DiagnosticSnapshot(); got.Status != "unknown" {
		t.Fatalf("nil receiver: %+v", got)
	}
}

func TestDiagnosticSamplerCancellation(t *testing.T) {
	sampler := NewDiagnosticSampler(nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- sampler.Run(ctx) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("sampler did not stop on cancellation")
	}
}
func TestDiagnosticReceiverCommittedFaultAndExpiry(t *testing.T) {
	o, db := newReceiverHealthTestObserver(t)
	initial := o.DiagnosticSnapshot()
	if initial.Status != "healthy" || initial.CheckedAt == nil || initial.HealthySince == nil {
		t.Fatalf("initial: %+v", initial)
	}
	NoteReceiverHealthFault("private reason")
	fault := o.DiagnosticSnapshot()
	if fault.Status != "unhealthy" || fault.LastFault != "reception_fault" || fault.LastFaultAt == nil || fault.HealthySince != nil {
		t.Fatalf("pending fault: %+v", fault)
	}
	if err := o.observeTick(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := o.observeTick(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	recovered := o.DiagnosticSnapshot()
	if recovered.Status != "healthy" || recovered.LastFault != "reception_fault" || recovered.LastFaultAt == nil || recovered.HealthySince == nil {
		t.Fatalf("recovered: %+v", recovered)
	}
	if !recovered.LastFaultAt.Equal(*fault.LastFaultAt) {
		t.Fatal("fault time changed when the fault was committed")
	}
	*recovered.HealthySince = time.Time{}
	if o.DiagnosticSnapshot().HealthySince.IsZero() {
		t.Fatal("snapshot exposed mutable receiver state")
	}
	db.commitErr = errors.New("private database error")
	if err := o.observeTick(context.Background(), time.Now()); err == nil {
		t.Fatal("expected failed observation")
	}
	failed := o.DiagnosticSnapshot()
	if failed.Status != "unhealthy" || failed.LastFault != "health_observation_failed" || !failed.CheckedAt.Equal(*recovered.CheckedAt) {
		t.Fatalf("failed observation: %+v", failed)
	}
	db.commitErr = nil
	if err := o.observeTick(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	o.diagnosticMu.Lock()
	o.diagnosticProcess = time.Now().Add(-16 * time.Second)
	o.diagnosticMu.Unlock()
	if got := o.DiagnosticSnapshot(); got.Status != "stale" || got.HealthySince != nil {
		t.Fatalf("expired: %+v", got)
	}
}

func TestDiagnosticSnapshotsConcurrent(t *testing.T) {
	o, _ := newReceiverHealthTestObserver(t)
	s := NewDiagnosticSampler(nil)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 500 {
				_ = o.DiagnosticSnapshot()
				_ = s.Snapshot()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 100 {
			NoteReceiverHealthFault("sync_rate_limited")
			s.sample(context.Background())
		}
	}()
	for range 100 {
		if err := o.observeTick(context.Background(), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
}

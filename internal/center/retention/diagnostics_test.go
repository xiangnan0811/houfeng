package retention

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	centersettings "houfeng/internal/center/settings"
)

func TestDiagnosticSnapshotUnknownAndNilWorker(t *testing.T) {
	var worker *Worker
	s := worker.DiagnosticSnapshot()
	if s.Status != "idle" || s.Mode != "unknown" || s.CleanupStatus != "unknown" || s.LastStartedAt != nil || s.RawDays != nil || s.ClearedOutputs != nil {
		t.Fatalf("initial snapshot = %+v", s)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"last_started_at":null`, `"raw_days":null`, `"more":null`, `"cleared_outputs":null`} {
		if !strings.Contains(string(data), field) {
			t.Fatalf("snapshot %s missing %s", data, field)
		}
	}
}

func TestDiagnosticSnapshotKeepsLastCommittedPass(t *testing.T) {
	repo := &fakeRepository{
		results:      []Result{{Telemetry: true, More: true, DeletedHeartbeats: 2, DeletedHostSamples: 3, DeletedProbeObservations: 4, DeletedMonitoringInstanceAggregates: 5, DeletedTargetAggregates: 6, MonitoringInstanceAggregateRows: 7, TargetAggregateRows: 8}, {Skipped: true}},
		cleanupCount: 9,
	}
	settings := &fakeSettingsRepository{}
	worker := NewWorker(repo, settings, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
	if !worker.runOnce(t.Context()) {
		t.Fatal("expected commit")
	}
	first := worker.DiagnosticSnapshot()
	if first.Status != "success" || first.Mode != "telemetry" || first.LastStartedAt == nil || first.LastSuccessAt == nil || first.LastStartedAt.Location() != time.UTC || first.LastSuccessAt.Location() != time.UTC || first.Failure != "" || first.CleanupStatus != "success" {
		t.Fatalf("committed snapshot = %+v", first)
	}
	if *first.RawDays != 30 || *first.LiveDays != 30 || *first.AggregateDays != 365 || *first.CompactOnly || !*first.More || *first.DeletedHeartbeats != 2 || *first.DeletedHosts != 3 || *first.DeletedProbes != 4 || *first.DeletedBuckets != 11 || *first.AggregatedHosts != 7 || *first.AggregatedProbes != 8 || *first.ClearedOutputs != 9 {
		t.Fatalf("committed values = %+v", first)
	}
	// A consumer cannot corrupt the next snapshot through its pointers.
	*first.RawDays = 999
	*first.More = false
	if worker.runOnce(t.Context()) {
		t.Fatal("skip reported as committed")
	}
	skipped := worker.DiagnosticSnapshot()
	if skipped.Status != "skipped" || skipped.Failure != "lock_busy" || skipped.Mode != "telemetry" || *skipped.RawDays != 30 || !*skipped.More || *skipped.ClearedOutputs != 9 || !skipped.LastSuccessAt.Equal(*first.LastSuccessAt) {
		t.Fatalf("skipped snapshot = %+v", skipped)
	}
	if len(repo.calls) != 2 || !repo.calls[1].CompactOnly {
		t.Fatalf("backlog continuation policies = %+v", repo.calls)
	}
	// A later committed pass replaces the prior result, even after a skip.
	repo.results = append(repo.results, Result{DeletedHostSamples: 17})
	repo.cleanupErr = errors.New("cleanup failed")
	if !worker.runOnce(t.Context()) {
		t.Fatal("expected later commit")
	}
	later := worker.DiagnosticSnapshot()
	if later.Status != "success" || later.Mode != "legacy" || *later.DeletedHosts != 17 || *later.More || later.CleanupStatus != "failed" || later.ClearedOutputs != nil {
		t.Fatalf("later snapshot = %+v", later)
	}
	repo.errs = []error{nil, nil, nil, errors.New("private detail")}
	if worker.runOnce(t.Context()) {
		t.Fatal("failed attempt reported as committed")
	}
	failed := worker.DiagnosticSnapshot()
	if failed.Status != "failed" || failed.Failure != "apply" || *failed.DeletedHosts != 17 || failed.Mode != "legacy" || !failed.LastSuccessAt.Equal(*later.LastSuccessAt) || failed.CleanupStatus != "failed" {
		t.Fatalf("failed snapshot = %+v", failed)
	}
}

func TestDiagnosticSnapshotCommittedCompaction(t *testing.T) {
	settings := settingsWithRetention(45, 365)
	settings.RetentionPolicy.LiveHeartbeatDays = 7
	repo := &fakeRepository{results: []Result{{Telemetry: true, More: true}, {Telemetry: true, DeletedHostSamples: 12}}}
	worker := NewWorker(repo, &fakeSettingsRepository{records: []centersettings.CenterSettings{settings, settings}}, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
	if !worker.runOnce(t.Context()) || !worker.runOnce(t.Context()) {
		t.Fatal("expected committed passes")
	}
	s := worker.DiagnosticSnapshot()
	if s.Mode != "telemetry" || *s.RawDays != 45 || *s.LiveDays != 7 || !*s.CompactOnly || *s.More || *s.DeletedHosts != 12 {
		t.Fatalf("compaction snapshot = %+v", s)
	}
}

func TestDiagnosticSnapshotFailureAndIndependentCleanup(t *testing.T) {
	invalid := settingsWithRetention(29, 365)
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"failure", errors.New("private database detail"), "failed"},
		{"canceled", context.Canceled, "canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeRepository{cleanupErr: tc.err}
			worker := NewWorker(repo, &fakeSettingsRepository{}, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
			if !worker.runOnce(t.Context()) {
				t.Fatal("cleanup changed committed result")
			}
			s := worker.DiagnosticSnapshot()
			if s.Status != "success" || s.Mode != "legacy" || s.CleanupStatus != tc.want || s.ClearedOutputs != nil || s.Failure != "" || s.LastSuccessAt == nil {
				t.Fatalf("cleanup snapshot = %+v", s)
			}
		})
	}
	for _, tc := range []struct {
		name            string
		settings        *fakeSettingsRepository
		repo            *fakeRepository
		status, failure string
	}{
		{"settings", &fakeSettingsRepository{errs: []error{errors.New("private detail")}}, &fakeRepository{}, "failed", "settings_load"},
		{"invalid", &fakeSettingsRepository{records: []centersettings.CenterSettings{invalid}}, &fakeRepository{}, "failed", "settings_invalid"},
		{"apply", &fakeSettingsRepository{}, &fakeRepository{errs: []error{errors.New("private detail")}}, "failed", "apply"},
		{"canceled", &fakeSettingsRepository{}, &fakeRepository{errs: []error{context.DeadlineExceeded}}, "canceled", "canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := NewWorker(tc.repo, tc.settings, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
			if worker.runOnce(t.Context()) {
				t.Fatal("failure reported as committed")
			}
			s := worker.DiagnosticSnapshot()
			if s.Status != tc.status || s.Failure != tc.failure || s.Mode != "unknown" || s.LastSuccessAt != nil || s.RawDays != nil || s.CleanupStatus != "unknown" {
				t.Fatalf("failure snapshot = %+v", s)
			}
		})
	}
}

func TestDiagnosticSnapshotCompactionAndConcurrentReads(t *testing.T) {
	repo := &fakeRepository{results: []Result{{Telemetry: true, More: true}, {Telemetry: true, DeletedHostSamples: 12}}}
	settings := settingsWithRetention(45, 365)
	settings.RetentionPolicy.LiveHeartbeatDays = 7
	worker := NewWorker(repo, &fakeSettingsRepository{records: []centersettings.CenterSettings{settings, settings}}, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 {
			worker.runOnce(context.Background())
		}
	}()
	for {
		select {
		case <-done:
			if len(repo.calls) < 2 || !repo.calls[1].CompactOnly {
				t.Fatalf("continuation policies = %+v", repo.calls)
			}
			return
		default:
			s := worker.DiagnosticSnapshot()
			if s.LastSuccessAt != nil && (s.RawDays == nil || s.LiveDays == nil || s.More == nil || s.DeletedHosts == nil || s.CleanupStatus == "") {
				t.Fatalf("partially published commit = %+v", s)
			}
		}
	}
}

func TestDiagnosticSnapshotConcurrentRunningAndCancellation(t *testing.T) {
	repo := &fakeRepository{entered: make(chan struct{}), block: make(chan struct{})}
	worker := NewWorker(repo, &fakeSettingsRepository{}, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan bool, 1)
	go func() { done <- worker.runOnce(ctx) }()
	<-repo.entered
	for range 100 {
		s := worker.DiagnosticSnapshot()
		if s.Status != "running" || s.LastStartedAt == nil || s.LastSuccessAt != nil || s.DurationMS < 0 {
			t.Fatalf("running snapshot = %+v", s)
		}
	}
	cancel()
	close(repo.block)
	if <-done {
		t.Fatal("canceled pass committed")
	}
	s := worker.DiagnosticSnapshot()
	if s.Status != "canceled" || s.Failure != "canceled" || s.LastSuccessAt != nil {
		t.Fatalf("canceled snapshot = %+v", s)
	}
}

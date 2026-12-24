package retention

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"houfeng/internal/center/backupfence"
	centersettings "houfeng/internal/center/settings"
)

type fakeRepository struct {
	results      []Result
	errs         []error
	calls        []Policy
	nows         []time.Time
	block        chan struct{}
	entered      chan struct{}
	cleanupDelay time.Duration
	cleanupCount int64
	cleanupErr   error
	cleanupNows  []time.Time
}

func (f *fakeRepository) ApplyRetention(ctx context.Context, policy Policy, now time.Time) (Result, error) {
	f.calls = append(f.calls, policy)
	f.nows = append(f.nows, now)
	if f.block != nil {
		// Signals the test goroutine through a channel, so the test never
		// reads fake state concurrently written by the worker goroutine.
		f.entered <- struct{}{}
		<-f.block
		return Result{}, ctx.Err()
	}
	idx := len(f.calls) - 1
	if idx < len(f.errs) && f.errs[idx] != nil {
		return Result{}, f.errs[idx]
	}
	if idx < len(f.results) {
		return f.results[idx], nil
	}
	return Result{}, nil
}

func (f *fakeRepository) ClearExpiredCommandOutputs(ctx context.Context, now time.Time) (int64, error) {
	f.cleanupNows = append(f.cleanupNows, now)
	if f.cleanupDelay > 0 {
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(f.cleanupDelay):
		}
	}
	return f.cleanupCount, f.cleanupErr
}

type fakeSettingsRepository struct {
	records []centersettings.CenterSettings
	errs    []error
	calls   int
	block   chan struct{}
	entered chan struct{}
}

func (f *fakeSettingsRepository) GetSettings(ctx context.Context) (centersettings.CenterSettings, error) {
	idx := f.calls
	f.calls++
	if f.block != nil {
		f.entered <- struct{}{}
		<-f.block
		return centersettings.CenterSettings{}, ctx.Err()
	}
	if idx < len(f.errs) && f.errs[idx] != nil {
		return centersettings.CenterSettings{}, f.errs[idx]
	}
	if idx < len(f.records) {
		return f.records[idx], nil
	}
	return centersettings.Default(), nil
}

func TestWorkerRunsRetentionPassOnStartup(t *testing.T) {
	repo := &fakeRepository{}
	settingsRepo := &fakeSettingsRepository{records: []centersettings.CenterSettings{settingsWithRetention(30, 365)}}
	worker := NewWorker(repo, settingsRepo, slog.Default(), time.Hour)
	now := time.Date(2026, time.April, 28, 12, 0, 0, 0, time.UTC)
	worker.now = func() time.Time { return now }

	ctx, cancel := context.WithCancel(context.Background())
	worker.afterPass = cancel
	if err := worker.Run(ctx); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(repo.calls) != 1 {
		t.Fatalf("len(calls) = %d, want 1", len(repo.calls))
	}
	if repo.calls[0].RawLayerDays != 30 || repo.calls[0].AggregateLayerDays != 365 {
		t.Fatalf("policy = %#v, want settings retention policy", repo.calls[0])
	}
	if !repo.nows[0].Equal(now) {
		t.Fatalf("now = %s, want %s", repo.nows[0], now)
	}
}

func TestWorkerContinuesAfterRepositoryFailureAndReloadsSettings(t *testing.T) {
	repo := &fakeRepository{errs: []error{errors.New("retention boom")}}
	settingsRepo := &fakeSettingsRepository{records: []centersettings.CenterSettings{
		settingsWithRetention(30, 365),
		settingsWithRetention(45, 60),
	}}
	worker := NewWorker(repo, settingsRepo, slog.Default(), time.Millisecond)
	calls := 0
	worker.now = func() time.Time {
		calls++
		return time.Date(2026, time.April, 28, 12, 0, calls, 0, time.UTC)
	}
	ctx, cancel := context.WithCancel(context.Background())
	worker.afterPass = func() {
		if len(repo.calls) == 2 {
			cancel()
		}
	}

	if err := worker.Run(ctx); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(repo.calls) != 2 {
		t.Fatalf("len(calls) = %d, want 2", len(repo.calls))
	}
	if repo.calls[0].RawLayerDays != 30 || repo.calls[1].RawLayerDays != 45 {
		t.Fatalf("policies = %#v, want latest settings each pass", repo.calls)
	}
}

func TestWorkerCompactsBacklogWithoutRepeatingHourlyMaintenance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &fakeRepository{results: make([]Result, 62)}
		for i := range repo.results {
			repo.results[i] = Result{Telemetry: true, More: true}
		}
		worker := NewWorker(repo, &fakeSettingsRepository{}, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		worker.afterPass = func() {
			if len(repo.calls) == 62 {
				cancel()
			}
		}
		if err := worker.Run(ctx); err != nil {
			t.Fatal(err)
		}
		if len(repo.calls) != 62 || repo.calls[0].CompactOnly || !repo.calls[1].CompactOnly || !repo.calls[59].CompactOnly || repo.calls[60].CompactOnly || !repo.calls[61].CompactOnly {
			t.Fatalf("unexpected backlog maintenance schedule: %+v", repo.calls)
		}
	})
}

func TestWorkerStopsOnContextCancellationBeforeFirstPass(t *testing.T) {
	repo := &fakeRepository{}
	worker := NewWorker(repo, &fakeSettingsRepository{}, slog.Default(), time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := worker.Run(ctx); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(repo.calls) != 0 {
		t.Fatalf("len(calls) = %d, want 0", len(repo.calls))
	}
}

func TestWorkerTreatsCancellationDuringApplyAsNormalShutdown(t *testing.T) {
	repo := &fakeRepository{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	settingsRepo := &fakeSettingsRepository{records: []centersettings.CenterSettings{settingsWithRetention(30, 365)}}
	var logs strings.Builder
	worker := NewWorker(repo, settingsRepo, slog.New(slog.NewTextHandler(&logs, nil)), time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- worker.Run(ctx)
	}()

	select {
	case <-repo.entered:
	case <-time.After(time.Second):
		t.Fatal("worker did not enter ApplyRetention")
	}
	cancel()
	close(repo.block)

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not return after cancellation during ApplyRetention")
	}
	if strings.Contains(logs.String(), "apply retention failed") {
		t.Fatalf("logs = %q, want no failure log for cancellation", logs.String())
	}
}

func TestWorkerTreatsCancellationDuringSettingsLoadAsNormalShutdown(t *testing.T) {
	repo := &fakeRepository{}
	settingsRepo := &fakeSettingsRepository{block: make(chan struct{}), entered: make(chan struct{}, 1)}
	var logs strings.Builder
	worker := NewWorker(repo, settingsRepo, slog.New(slog.NewTextHandler(&logs, nil)), time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- worker.Run(ctx)
	}()

	select {
	case <-settingsRepo.entered:
	case <-time.After(time.Second):
		t.Fatal("worker did not enter GetSettings")
	}
	cancel()
	close(settingsRepo.block)

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not return after cancellation during GetSettings")
	}
	if strings.Contains(logs.String(), "load retention settings failed") {
		t.Fatalf("logs = %q, want no failure log for cancellation", logs.String())
	}
}

func TestWorkerStopsWhileSleepingOnTimer(t *testing.T) {
	repo := &fakeRepository{}
	settingsRepo := &fakeSettingsRepository{}
	worker := NewWorker(repo, settingsRepo, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	worker.afterPass = cancel

	done := make(chan error, 1)
	go func() {
		done <- worker.Run(ctx)
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run() did not stop while sleeping on timer")
	}
	if len(repo.calls) != 1 {
		t.Fatalf("len(calls) = %d, want startup pass only", len(repo.calls))
	}
}

func TestWorkerLogsCommittedStagesInMilliseconds(t *testing.T) {
	var logs strings.Builder
	repo := &fakeRepository{results: []Result{{Stages: StageDurations{
		AggregateHosts:          1 * time.Millisecond,
		AggregateProbes:         2 * time.Millisecond,
		DeleteHeartbeats:        3 * time.Millisecond,
		PruneLiveHeartbeats:     4 * time.Millisecond,
		DeleteHostSamples:       5 * time.Millisecond,
		DeleteProbeObservations: 6 * time.Millisecond,
		DeleteHostBuckets:       7 * time.Millisecond,
		DeleteProbeBuckets:      8 * time.Millisecond,
	}}}}
	worker := NewWorker(repo, &fakeSettingsRepository{}, slog.New(slog.NewTextHandler(&logs, nil)), time.Hour)
	worker.runOnce(t.Context())
	for _, field := range []string{
		"aggregate_hosts_ms=1 ",
		"aggregate_probes_ms=2 ",
		"delete_heartbeats_ms=3 ",
		"prune_live_heartbeats_ms=4 ",
		"delete_host_samples_ms=5 ",
		"delete_probe_observations_ms=6 ",
		"delete_host_buckets_ms=7 ",
		"delete_probe_buckets_ms=8 ",
	} {
		if !strings.Contains(logs.String(), field) {
			t.Fatalf("missing %q in %q", field, logs.String())
		}
	}
}
func TestWorkerLogsCommandActionOutputCleanupCount(t *testing.T) {
	repo := &fakeRepository{cleanupCount: 3}
	settingsRepo := &fakeSettingsRepository{records: []centersettings.CenterSettings{settingsWithRetention(30, 365)}}
	var logs strings.Builder
	worker := NewWorker(repo, settingsRepo, slog.New(slog.NewTextHandler(&logs, nil)), time.Hour)

	ctx, cancel := context.WithCancel(context.Background())
	worker.afterPass = cancel
	if err := worker.Run(ctx); err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	if !strings.Contains(logs.String(), "cleared_command_action_outputs=3") {
		t.Fatalf("logs = %q, want cleared command action output count", logs.String())
	}
}

func TestWorkerReportsCommittedPassBeforeIndependentCleanupFailure(t *testing.T) {
	repo := &fakeRepository{cleanupErr: errors.New("output cleanup failure")}
	var logs strings.Builder
	worker := NewWorker(repo, &fakeSettingsRepository{}, slog.New(slog.NewTextHandler(&logs, nil)), time.Hour)
	now := time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
	worker.now = func() time.Time { return now }
	worker.runOnce(context.Background())
	text := logs.String()
	completed := strings.Index(text, "retention pass completed")
	failed := strings.Index(text, "clear expired command outputs failed")
	if completed < 0 || failed <= completed || strings.Contains(text, "apply retention failed") {
		t.Fatalf("logs = %q", text)
	}
	if len(repo.cleanupNows) != 1 || !repo.cleanupNows[0].Equal(now) {
		t.Fatalf("cleanup cutoffs = %v", repo.cleanupNows)
	}
}

func TestWorkerSkippedOrFailedPassDoesNotReportCompletionOrCleanOutputs(t *testing.T) {
	for _, repo := range []*fakeRepository{
		{results: []Result{{Skipped: true}}},
		{errs: []error{errors.New("raw pass failed")}},
	} {
		var logs strings.Builder
		worker := NewWorker(repo, &fakeSettingsRepository{}, slog.New(slog.NewTextHandler(&logs, nil)), time.Hour)
		worker.runOnce(context.Background())
		if len(repo.cleanupNows) != 0 || strings.Contains(logs.String(), "completed") {
			t.Fatalf("cleanup calls=%v logs=%q", repo.cleanupNows, logs.String())
		}
	}
}

func TestWorkerBackupFencePreservesRemainingInterval(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fence")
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
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		repo := &fakeRepository{cleanupDelay: 100 * time.Millisecond}
		worker := NewWorker(repo, &fakeSettingsRepository{}, nil, time.Second)
		done := make(chan error, 1)
		go func() { done <- center.Run(ctx, worker.Run) }()
		time.Sleep(200 * time.Millisecond)
		if err := backupfence.WithFreeze(ctx, dir, func(context.Context) error {
			time.Sleep(200 * time.Millisecond)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(800 * time.Millisecond)
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("fence returned %v", err)
		}
		if len(repo.nows) != 2 || repo.nows[1].Sub(repo.nows[0]) != 1100*time.Millisecond {
			t.Fatalf("expected one interval after cleanup, got %v", repo.nows)
		}
	})
}

func TestWorkerThawAtOrAfterDueRunsOnlyOnce(t *testing.T) {
	for _, pause := range []time.Duration{time.Hour, 4*time.Hour + time.Minute} {
		t.Run(pause.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				repo := &fakeRepository{}
				worker := NewWorker(repo, &fakeSettingsRepository{}, nil, time.Hour)
				ctx, cancel := context.WithCancel(t.Context())
				worker.afterPass = cancel
				if err := worker.Run(ctx); err != nil {
					t.Fatal(err)
				}
				time.Sleep(pause)
				worker.afterPass = nil
				ctx, stop := context.WithTimeout(t.Context(), 90*time.Minute)
				defer stop()
				if err := worker.Run(ctx); err != nil {
					t.Fatal(err)
				}
				if len(repo.nows) != 3 || repo.nows[1].Sub(repo.nows[0]) != pause || repo.nows[2].Sub(repo.nows[1]) != time.Hour {
					t.Fatalf("unexpected catch-up schedule: %v", repo.nows)
				}
			})
		})
	}
}

func TestWorkerThawDistinguishesInterruptedPassFromCommittedCleanup(t *testing.T) {
	for _, stage := range []string{"settings", "apply", "cleanup", "failure", "skip"} {
		t.Run(stage, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var logs strings.Builder
				repo := &fakeRepository{}
				settings := &fakeSettingsRepository{}
				worker := NewWorker(repo, settings, slog.New(slog.NewTextHandler(&logs, nil)), time.Hour)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				entered := make(chan struct{}, 1)
				switch stage {
				case "settings":
					settings.entered, settings.block = entered, make(chan struct{})
				case "apply":
					repo.entered, repo.block = entered, make(chan struct{})
				case "cleanup":
					repo.cleanupDelay = time.Hour
				case "failure":
					repo.errs = []error{errors.New("failed")}
				case "skip":
					repo.results = []Result{{Skipped: true}}
				}
				done := make(chan error, 1)
				go func() { done <- worker.Run(ctx) }()
				synctest.Wait()
				cancel()
				if settings.block != nil {
					close(settings.block)
				}
				if repo.block != nil {
					close(repo.block)
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if strings.Contains(logs.String(), "retention pass completed") != (stage == "cleanup") || strings.Contains(logs.String(), "command output cleanup completed") {
					t.Fatalf("incorrect commit status: %s", logs.String())
				}
				settings.block, repo.block, repo.cleanupDelay = nil, nil, 0
				resume, stop := context.WithTimeout(t.Context(), 12*time.Minute)
				defer stop()
				if err := worker.Run(resume); err != nil {
					t.Fatal(err)
				}
				want := 1
				if stage == "settings" || stage == "apply" {
					want = 2
				}
				if settings.calls != want {
					t.Fatalf("attempts = %d, want %d", settings.calls, want)
				}
			})
		})
	}
}
func settingsWithRetention(raw, aggregate int) centersettings.CenterSettings {
	record := centersettings.Default()
	record.RetentionPolicy = centersettings.RetentionPolicy{
		RawLayerDays:       raw,
		AggregateLayerDays: aggregate,
	}
	return record
}

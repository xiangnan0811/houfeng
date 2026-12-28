package retention

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

type Worker struct {
	repo         Repository
	settingsRepo SettingsRepository
	logger       *slog.Logger
	interval     time.Duration
	now          func() time.Time
	afterPass    func()
	// The backup fence waits for Run to exit before resuming this same instance.
	nextDue  time.Time
	nextFull time.Time
	more     bool

	diagnosticMu    sync.RWMutex
	diagnostic      DiagnosticSnapshot
	diagnosticStart time.Time
}

func NewWorker(repo Repository, settingsRepo SettingsRepository, logger *slog.Logger, interval time.Duration) *Worker {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = DefaultWorkerInterval
	}
	return &Worker{
		repo:         repo,
		settingsRepo: settingsRepo,
		logger:       logger,
		interval:     interval,
		now: func() time.Time {
			return time.Now().UTC()
		},
	}
}

func (w *Worker) Run(ctx context.Context) error {
	if w.repo == nil || w.settingsRepo == nil {
		return nil
	}
	for ctx.Err() == nil {
		if remaining := time.Until(w.nextDue); remaining > 0 {
			timer := time.NewTimer(remaining)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			continue // Recheck cancellation even if the timer was also ready.
		}

		committed := w.runOnce(ctx)
		if committed || ctx.Err() == nil {
			delay := w.interval
			if committed && w.more {
				delay = time.Minute
			}
			w.nextDue = time.Now().Add(delay)
		}
		if w.afterPass != nil {
			w.afterPass()
		}
	}
	return nil
}

// runOnce reports the raw/aggregate commit, independent of output cleanup.
func (w *Worker) runOnce(ctx context.Context) bool {
	startedAttempt := time.Now()
	w.beginDiagnostic(startedAttempt)
	compactOnly := w.more && time.Now().Before(w.nextFull)
	w.more = false
	record, err := w.settingsRepo.GetSettings(ctx)
	if err != nil {
		w.failDiagnostic(startedAttempt, "settings_load", err)
		if !isContextDone(err) {
			w.logger.Error("load retention settings failed", "error", err)
		}
		return false
	}

	policy, err := PolicyFromSettings(record)
	if err != nil {
		w.failDiagnostic(startedAttempt, "settings_invalid", err)
		w.logger.Error("validate retention settings failed", "error", err)
		return false
	}

	policy.CompactOnly = compactOnly
	now := w.now().UTC()
	started := time.Now()
	rawCutoff := now.AddDate(0, 0, -policy.RawLayerDays)
	liveCutoff := now.AddDate(0, 0, -policy.EffectiveLiveHeartbeatDays())
	result, err := w.repo.ApplyRetention(ctx, policy, now)
	if err != nil {
		w.failDiagnostic(startedAttempt, "apply", err)
		if !isContextDone(err) {
			w.logger.Error("apply retention failed", "error", err, "elapsed_ms", time.Since(started).Milliseconds())
		}
		return false
	}
	if result.Skipped {
		w.skipDiagnostic(startedAttempt)
		return false
	}
	w.commitDiagnostic(startedAttempt, policy, result)
	w.more = result.More
	if !compactOnly {
		w.nextFull = time.Now().Add(w.interval)
	}
	if result.Telemetry {
		rawCutoff = now.Add(-72 * time.Hour)
		liveCutoff = rawCutoff
	}

	w.logger.Info(
		"retention pass completed",
		"elapsed_ms", time.Since(started).Milliseconds(),
		"aggregate_hosts_ms", result.Stages.AggregateHosts.Milliseconds(),
		"aggregate_probes_ms", result.Stages.AggregateProbes.Milliseconds(),
		"delete_heartbeats_ms", result.Stages.DeleteHeartbeats.Milliseconds(),
		"prune_live_heartbeats_ms", result.Stages.PruneLiveHeartbeats.Milliseconds(),
		"delete_host_samples_ms", result.Stages.DeleteHostSamples.Milliseconds(),
		"delete_probe_observations_ms", result.Stages.DeleteProbeObservations.Milliseconds(),
		"delete_host_buckets_ms", result.Stages.DeleteHostBuckets.Milliseconds(),
		"delete_probe_buckets_ms", result.Stages.DeleteProbeBuckets.Milliseconds(),
		"raw_observed_before", rawCutoff,
		"live_heartbeat_observed_before", liveCutoff,
		"aggregated_utc_before", now.Truncate(24*time.Hour),
		"monitoring_instance_aggregate_rows", result.MonitoringInstanceAggregateRows,
		"target_aggregate_rows", result.TargetAggregateRows,
		"deleted_heartbeats", result.DeletedHeartbeats,
		"deleted_live_heartbeats_early", result.DeletedLiveHeartbeatsEarly,
		"deleted_host_samples", result.DeletedHostSamples,
		"deleted_probe_observations", result.DeletedProbeObservations,
		"deleted_monitoring_instance_aggregates", result.DeletedMonitoringInstanceAggregates,
		"deleted_target_aggregates", result.DeletedTargetAggregates,
	)
	cleared, err := w.repo.ClearExpiredCommandOutputs(ctx, now)
	w.cleanupDiagnostic(cleared, err)
	if err != nil {
		if !isContextDone(err) {
			w.logger.Error("clear expired command outputs failed", "error", err)
		}
		return true
	}
	w.logger.Info("command output cleanup completed", "cleared_command_action_outputs", cleared)
	return true
}

func isContextDone(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

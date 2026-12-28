package retention

import "time"

// DiagnosticSnapshot describes the latest attempt and the last committed pass.
// Nullable committed fields are unknown until the corresponding operation succeeds.
type DiagnosticSnapshot struct {
	Status            string     `json:"status"`
	Mode              string     `json:"mode"`
	LastStartedAt     *time.Time `json:"last_started_at"`
	LastSuccessAt     *time.Time `json:"last_success_at"`
	DurationMS        int64      `json:"duration_ms"`
	Failure           string     `json:"failure"`
	RawDays           *int       `json:"raw_days"`
	LiveDays          *int       `json:"live_days"`
	AggregateDays     *int       `json:"aggregate_days"`
	CompactOnly       *bool      `json:"compact_only"`
	More              *bool      `json:"more"`
	DeletedHeartbeats *int64     `json:"deleted_heartbeats"`
	DeletedHosts      *int64     `json:"deleted_hosts"`
	DeletedProbes     *int64     `json:"deleted_probes"`
	DeletedBuckets    *int64     `json:"deleted_buckets"`
	AggregatedHosts   *int64     `json:"aggregated_hosts"`
	AggregatedProbes  *int64     `json:"aggregated_probes"`
	ClearedOutputs    *int64     `json:"cleared_outputs"`
	CleanupStatus     string     `json:"cleanup_status"`
}

// DiagnosticSnapshot is safe to call concurrently with the worker and on a nil worker.
func (w *Worker) DiagnosticSnapshot() DiagnosticSnapshot {
	if w == nil {
		return DiagnosticSnapshot{Status: "idle", Mode: "unknown", CleanupStatus: "unknown"}
	}
	w.diagnosticMu.RLock()
	defer w.diagnosticMu.RUnlock()
	s := w.diagnostic
	if s.Status == "" {
		s.Status = "idle"
	}
	if s.Mode == "" {
		s.Mode = "unknown"
	}
	if s.CleanupStatus == "" {
		s.CleanupStatus = "unknown"
	}
	if s.Status == "running" {
		s.DurationMS = time.Since(w.diagnosticStart).Milliseconds()
	}
	// Callers must not be able to mutate the worker's retained values.
	s.LastStartedAt = diagnosticCopy(s.LastStartedAt)
	s.LastSuccessAt = diagnosticCopy(s.LastSuccessAt)
	s.RawDays = diagnosticCopy(s.RawDays)
	s.LiveDays = diagnosticCopy(s.LiveDays)
	s.AggregateDays = diagnosticCopy(s.AggregateDays)
	s.CompactOnly = diagnosticCopy(s.CompactOnly)
	s.More = diagnosticCopy(s.More)
	s.DeletedHeartbeats = diagnosticCopy(s.DeletedHeartbeats)
	s.DeletedHosts = diagnosticCopy(s.DeletedHosts)
	s.DeletedProbes = diagnosticCopy(s.DeletedProbes)
	s.DeletedBuckets = diagnosticCopy(s.DeletedBuckets)
	s.AggregatedHosts = diagnosticCopy(s.AggregatedHosts)
	s.AggregatedProbes = diagnosticCopy(s.AggregatedProbes)
	s.ClearedOutputs = diagnosticCopy(s.ClearedOutputs)
	return s
}

func diagnosticCopy[T any](p *T) *T {
	if p == nil {
		return nil
	}
	value := *p
	return &value
}

func (w *Worker) beginDiagnostic(started time.Time) {
	w.diagnosticMu.Lock()
	defer w.diagnosticMu.Unlock()
	at := started.UTC()
	w.diagnosticStart = started
	w.diagnostic.Status = "running"
	w.diagnostic.LastStartedAt = &at
	w.diagnostic.DurationMS = 0
	w.diagnostic.Failure = ""
}

func (w *Worker) failDiagnostic(started time.Time, reason string, err error) {
	w.diagnosticMu.Lock()
	defer w.diagnosticMu.Unlock()
	w.diagnostic.Status = "failed"
	w.diagnostic.Failure = reason
	if isContextDone(err) {
		w.diagnostic.Status = "canceled"
		w.diagnostic.Failure = "canceled"
	}
	w.diagnostic.DurationMS = time.Since(started).Milliseconds()
}

func (w *Worker) skipDiagnostic(started time.Time) {
	w.diagnosticMu.Lock()
	defer w.diagnosticMu.Unlock()
	w.diagnostic.Status = "skipped"
	w.diagnostic.Failure = "lock_busy"
	w.diagnostic.DurationMS = time.Since(started).Milliseconds()
}

func (w *Worker) commitDiagnostic(started time.Time, policy Policy, result Result) {
	w.diagnosticMu.Lock()
	defer w.diagnosticMu.Unlock()
	at := time.Now().UTC()
	liveDays := policy.EffectiveLiveHeartbeatDays()
	buckets := result.DeletedMonitoringInstanceAggregates + result.DeletedTargetAggregates
	mode := "legacy"
	if result.Telemetry {
		mode = "telemetry"
	}
	w.diagnostic.Status = "success"
	w.diagnostic.Failure = ""
	w.diagnostic.Mode = mode
	w.diagnostic.LastSuccessAt = &at
	w.diagnostic.DurationMS = time.Since(started).Milliseconds()
	w.diagnostic.RawDays = &policy.RawLayerDays
	w.diagnostic.LiveDays = &liveDays
	w.diagnostic.AggregateDays = &policy.AggregateLayerDays
	w.diagnostic.CompactOnly = &policy.CompactOnly
	w.diagnostic.More = &result.More
	w.diagnostic.DeletedHeartbeats = &result.DeletedHeartbeats
	w.diagnostic.DeletedHosts = &result.DeletedHostSamples
	w.diagnostic.DeletedProbes = &result.DeletedProbeObservations
	w.diagnostic.DeletedBuckets = &buckets
	w.diagnostic.AggregatedHosts = &result.MonitoringInstanceAggregateRows
	w.diagnostic.AggregatedProbes = &result.TargetAggregateRows
	w.diagnostic.ClearedOutputs = nil
	w.diagnostic.CleanupStatus = "unknown"
}

func (w *Worker) cleanupDiagnostic(cleared int64, err error) {
	w.diagnosticMu.Lock()
	defer w.diagnosticMu.Unlock()
	switch {
	case err == nil:
		w.diagnostic.CleanupStatus = "success"
		w.diagnostic.ClearedOutputs = &cleared
	case isContextDone(err):
		w.diagnostic.CleanupStatus = "canceled"
	default:
		w.diagnostic.CleanupStatus = "failed"
	}
}

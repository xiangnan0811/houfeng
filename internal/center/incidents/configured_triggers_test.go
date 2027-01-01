package incidents

import (
	"context"
	"errors"
	"testing"
	"time"

	"houfeng/internal/center/diagnostics"
	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/runtimefacts"
	centersettings "houfeng/internal/center/settings"
	"houfeng/internal/center/syncing"
	"houfeng/internal/contracts/agentapi"
)

func TestConfiguredResourceTriggers(t *testing.T) {
	thresholds := DefaultMetricThresholds()
	thresholds.Resource.SwapEnabled = false
	thresholds.Resource.SwapWarningPct = 20
	thresholds.Resource.StealWarningPct = 7
	thresholds.Resource.StealAlertPct = 12
	thresholds.Resource.IOWaitNoticeFloorPct = 15
	thresholds.Resource.MemCriticalAvailableMiB = 256
	stats := resourcePressureWindowStats{count: 1, swapTotal: 21, stealTotal: 7, iowaitTotal: 15, memTotal: 99, memAvailableMin: 256 * 1024 * 1024}
	if resourcePressurePredicateMatches(resourcePressureNoticeSwap15, stats, thresholds) {
		t.Fatal("disabled swap produced pressure")
	}
	thresholds.Resource.SwapEnabled = true
	for _, predicate := range []resourcePressurePredicate{resourcePressureNoticeSwap15, resourcePressureNoticeSteal15, resourcePressureNoticeIOWaitFloor15, resourcePressureCriticalMemory30} {
		if !resourcePressurePredicateMatches(predicate, stats, thresholds) {
			t.Fatalf("configured predicate %v did not match", predicate)
		}
	}
	stats.swapTotal = 20
	stats.stealTotal = 11
	stats.iowaitTotal = 14
	stats.memAvailableMin++
	for _, predicate := range []resourcePressurePredicate{resourcePressureNoticeSwap15, resourcePressureAlertSteal30, resourcePressureNoticeIOWaitFloor15, resourcePressureCriticalMemory30} {
		if resourcePressurePredicateMatches(predicate, stats, thresholds) {
			t.Fatalf("configured predicate %v matched below its boundary", predicate)
		}
	}
	stats.stealTotal = 12
	if !resourcePressurePredicateMatches(resourcePressureAlertSteal30, stats, thresholds) {
		t.Fatal("steal alert boundary did not match")
	}
}

func TestDefaultSwapPressureAndDisabledRecovery(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	samples := make([]MonitoringInstanceResourceSample, 31)
	for i := range samples {
		samples[i] = MonitoringInstanceResourceSample{
			ObservedAt:        now.Add(-time.Duration(i) * time.Minute),
			MemAvailableBytes: 1 << 30,
			SwapUsedPct:       13,
		}
	}
	policy := ResourcePressurePolicy{EvaluatedAt: now, SampleInterval: time.Minute}
	thresholds := DefaultMetricThresholds()
	started := EvaluateMonitoringInstanceResourcePressure(nil, "host", samples, thresholds, policy)
	if started.Transition != TransitionStarted || started.Current == nil || started.Current.Severity != SeverityNotice {
		t.Fatalf("sustained 13%% swap should start a default notice: %+v", started)
	}
	for i := range samples {
		samples[i].SwapUsedPct = 10
	}
	if result := EvaluateMonitoringInstanceResourcePressure(nil, "host", samples, thresholds, policy); result.Current != nil {
		t.Fatalf("swap at the default 10%% boundary should not start an incident: %+v", result)
	}
	for i := range samples {
		samples[i].SwapUsedPct = 13
	}
	thresholds.Resource.SwapEnabled = false
	result := EvaluateMonitoringInstanceResourcePressure(started.Current, "host", samples, thresholds, policy)
	if result.Transition != TransitionRecovered {
		t.Fatalf("disabled swap with complete safe evidence should recover: %+v", result)
	}
	for i := range samples {
		samples[i].NormalizedLoad5 = 7
	}
	result = EvaluateMonitoringInstanceResourcePressure(started.Current, "host", samples, thresholds, policy)
	if result.Transition == TransitionRecovered || result.Current == nil || result.Current.Severity != SeverityAlert {
		t.Fatalf("disabled swap must not hide concurrent load pressure: %+v", result)
	}
}

func TestConfiguredResourceTriggersApplyToRecovery(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	thresholds := DefaultMetricThresholds()
	thresholds.Resource.SwapWarningPct = 20
	samples := make([]MonitoringInstanceResourceSample, 31)
	for i := range samples {
		samples[i] = MonitoringInstanceResourceSample{ObservedAt: now.Add(-time.Duration(i) * time.Minute), MemAvailableBytes: 1 << 30, SwapUsedPct: 15}
	}
	previous := activeIncident(ObjectTypeMonitoringInstance, "host", IncidentMonitoringInstanceResourcePressure, now.Add(-time.Hour))
	got := EvaluateMonitoringInstanceResourcePressure(&previous, "host", samples, thresholds, ResourcePressurePolicy{EvaluatedAt: now, SampleInterval: time.Minute})
	if got.Transition != TransitionRecovered {
		t.Fatalf("configured safe swap should recover: %+v", got)
	}
	thresholds.Resource.SwapWarningPct = 10
	got = EvaluateMonitoringInstanceResourcePressure(&previous, "host", samples, thresholds, ResourcePressurePolicy{EvaluatedAt: now, SampleInterval: time.Minute})
	if got.Transition == TransitionRecovered {
		t.Fatal("pressure still above configured threshold recovered")
	}
}

func TestConfiguredProbeFailureAcrossSeries(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	triggers := centersettings.DefaultIncidentTriggers()
	triggers.ProbeFailure.WarningCount = 3
	triggers.ProbeFailure.AlertCount = 4
	triggers.ProbeFailure.CriticalCount = 7
	triggers.ProbeFailure.TCPCriticalCount = 8
	triggers.ProbeFailure.TCPCriticalExecutorCount = 3
	triggers.ProbeFailure.HTTPCriticalItemCount = 3
	series := []ProbeSeriesSummary{
		{Head: runtimefacts.ProbeObservation{ObservedAt: now, ProbeKind: agentapi.ProbeKindTCP, MonitoringInstanceID: "a"}, FailureCount: 3},
		{Head: runtimefacts.ProbeObservation{ObservedAt: now, ProbeKind: agentapi.ProbeKindTCP, MonitoringInstanceID: "b"}, FailureCount: 3},
	}
	got := evaluateTargetProbeFailureSummaries(nil, "target", series, triggers.ProbeFailure)
	if got.Current == nil || got.Current.Severity != SeverityNotice {
		t.Fatalf("two executors should only be notice: %+v", got)
	}
	series = append(series, ProbeSeriesSummary{Head: runtimefacts.ProbeObservation{ObservedAt: now, ProbeKind: agentapi.ProbeKindTCP, MonitoringInstanceID: "c"}, FailureCount: 3})
	got = evaluateTargetProbeFailureSummaries(nil, "target", series, triggers.ProbeFailure)
	if got.Current == nil || got.Current.Severity != SeverityCritical {
		t.Fatalf("three executors should be critical: %+v", got)
	}
	for i := range series {
		series[i].Head.ProbeKind = agentapi.ProbeKindHTTP
		series[i].Head.ProbeItemID = series[i].Head.MonitoringInstanceID
	}
	got = evaluateTargetProbeFailureSummaries(nil, "target", series, triggers.ProbeFailure)
	if got.Current == nil || got.Current.Severity != SeverityCritical {
		t.Fatalf("three HTTP items should be critical: %+v", got)
	}
	failures := []runtimefacts.ProbeObservation{
		{ObservedAt: now, ProbeKind: agentapi.ProbeKindTCP, MonitoringInstanceID: "a", ResultKind: agentapi.ProbeResultFailure},
		{ObservedAt: now.Add(-time.Second), ProbeKind: agentapi.ProbeKindTCP, MonitoringInstanceID: "b", ResultKind: agentapi.ProbeResultFailure},
	}
	if got = evaluateTargetProbeFailure(nil, "target", failures, triggers.ProbeFailure); got.Current != nil {
		t.Fatalf("two failures must not reach configured warning: %+v", got)
	}
	failures = append(failures, runtimefacts.ProbeObservation{ObservedAt: now.Add(-2 * time.Second), ProbeKind: agentapi.ProbeKindTCP, MonitoringInstanceID: "c", ResultKind: agentapi.ProbeResultFailure})
	if got = evaluateTargetProbeFailure(nil, "target", failures, triggers.ProbeFailure); got.Current == nil || got.Current.Severity != SeverityCritical {
		t.Fatalf("three distinct configured executors should be critical: %+v", got)
	}
	for _, tt := range []struct {
		kind     string
		count    int64
		severity Severity
		active   bool
	}{
		{agentapi.ProbeKindHTTP, 2, SeverityNormal, false},
		{agentapi.ProbeKindHTTP, 4, SeverityAlert, true},
		{agentapi.ProbeKindHTTP, 7, SeverityCritical, true},
		{agentapi.ProbeKindTCP, 7, SeverityAlert, true},
		{agentapi.ProbeKindTCP, 8, SeverityCritical, true},
	} {
		severity, active := probeFailureCountSeverity(tt.kind, tt.count, triggers.ProbeFailure)
		if severity != tt.severity || active != tt.active {
			t.Fatalf("%s count %d: %s %v", tt.kind, tt.count, severity, active)
		}
	}
}

func TestConfiguredTLSRecoveryRequiresEverySeries(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	triggers := centersettings.DefaultIncidentTriggers()
	triggers.TLSExpiry.WarningDays = 45
	triggers.TLSExpiry.AlertDays = 20
	triggers.TLSExpiry.CriticalDays = 5
	for _, tt := range []struct {
		days     int
		severity Severity
		active   bool
	}{
		{5, SeverityCritical, true}, {20, SeverityAlert, true}, {45, SeverityNotice, true}, {46, SeverityNormal, false},
	} {
		severity, active := tlsExpirySeverity(tt.days, triggers.TLSExpiry)
		if severity != tt.severity || active != tt.active {
			t.Fatalf("TLS days %d: %s %v", tt.days, severity, active)
		}
	}
	previous := activeIncident(ObjectTypeTarget, "target", IncidentTargetTLSExpiry, now.Add(-time.Hour))
	days := 40
	observations := []runtimefacts.ProbeObservation{{ObservedAt: now, ProbeKind: agentapi.ProbeKindTLS, ProbeItemID: "a", TLSExpiryDays: &days}}
	got := evaluateTargetTLSExpiryAcrossSeries(&previous, "target", observations, triggers.TLSExpiry)
	if got.Current == nil || got.Current.Severity != SeverityNotice || got.Transition == TransitionRecovered {
		t.Fatalf("40 days is inside configured warning: %+v", got)
	}
	days = 46
	observations = append(observations, runtimefacts.ProbeObservation{ObservedAt: now, ProbeKind: agentapi.ProbeKindTLS, ProbeItemID: "b"})
	if got = evaluateTargetTLSExpiryAcrossSeries(&previous, "target", observations, triggers.TLSExpiry); got.Transition == TransitionRecovered {
		t.Fatal("missing TLS evidence recovered incident")
	}
	observations[1].TLSExpiryDays = &days
	observations[1].MaintenanceContext = true
	got = evaluateTargetTLSExpiryAcrossSeries(&previous, "target", observations, triggers.TLSExpiry)
	if got.Transition != TransitionRecovered || got.Notification == nil || got.Notification.ShouldSend {
		t.Fatalf("suppressed recovery: %+v", got)
	}
}

func TestConfiguredTrendTriggersAndRecovery(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	triggers := centersettings.DefaultIncidentTriggers()
	triggers.HostTrend.Ratio = 2
	triggers.HostTrend.Load5Floor = 3
	triggers.HostTrend.Load5Delta = 1
	triggers.HostTrend.IOWaitFloorPct = 12
	triggers.HostTrend.IOWaitDeltaPct = 6
	triggers.HostTrend.StealFloorPct = 6
	triggers.HostTrend.StealDeltaPct = 4
	triggers.HostTrend.AlertMetricCount = 3
	for _, tt := range []struct {
		current, baseline, floor, delta float64
		degraded                        bool
	}{
		{2.9, 1, 3, 1, false},
		{3, 1.6, 3, 1, false},
		{3, 1, 3, 2.1, false},
		{3, 1, 3, 1, true},
	} {
		if actual := nodeTrendMetricDegraded(tt.current, tt.baseline, tt.floor, tt.delta, triggers.HostTrend.Ratio); actual != tt.degraded {
			t.Fatalf("host trend current=%v baseline=%v floor=%v delta=%v: degraded=%v", tt.current, tt.baseline, tt.floor, tt.delta, actual)
		}
	}
	head := MonitoringInstanceResourceSample{ObservedAt: now}
	current := HostTrendSummary{Head: &head, Count: 3, Newest: now, Oldest: now.Add(-30 * time.Minute), LoadTotal: 9, IOWaitTotal: 36, StealTotal: 18, CPUUsable: true}
	iowait, steal := 4.0, 2.0
	baselines := []MonitoringInstanceHostDailyAggregate{{SampleCount: 3, AvgLoad5: 1, AvgCPUIOWaitPct: &iowait, AvgCPUStealPct: &steal}}
	got := evaluateMonitoringInstanceTrendSummary(nil, "host", current, baselines, triggers.HostTrend)
	if got.Current == nil || got.Current.Severity != SeverityAlert {
		t.Fatalf("three configured metrics should alert: %+v", got)
	}
	current.StealTotal = 15
	got = evaluateMonitoringInstanceTrendSummary(nil, "host", current, baselines, triggers.HostTrend)
	if got.Current == nil || got.Current.Severity != SeverityNotice {
		t.Fatalf("two configured metrics should only be notice: %+v", got)
	}
	previous := activeIncident(ObjectTypeMonitoringInstance, "host", IncidentMonitoringInstanceTrendDegradation, now.Add(-time.Hour))
	current.LoadTotal, current.IOWaitTotal, current.StealTotal = 6, 30, 15
	current.CPUUsable = false
	if got = evaluateMonitoringInstanceTrendSummary(&previous, "host", current, baselines, triggers.HostTrend); got.Transition == TransitionRecovered {
		t.Fatal("incomplete CPU evidence recovered host trend")
	}
	current.CPUUsable = true
	if got = evaluateMonitoringInstanceTrendSummary(&previous, "host", current, baselines, triggers.HostTrend); got.Transition != TransitionRecovered {
		t.Fatalf("safe complete host evidence did not recover: %+v", got)
	}

	triggers.LatencyTrend.Ratio = 2
	triggers.LatencyTrend.DeltaMS = 200
	triggers.LatencyTrend.FloorMS = 400
	triggers.LatencyTrend.AlertItemCount = 3
	triggers.LatencyTrend.AlertExecutorCount = 3
	probe := runtimefacts.ProbeObservation{ObservedAt: now}
	latency := TargetTrendSummary{Head: &probe, Items: []LatencySeriesSummary{{ProbeItemID: "a", Count: 3, Total: 900, Newest: now, Oldest: now.Add(-30 * time.Minute)}}, Executors: []LatencySeriesSummary{{ProbeItemID: "a", MonitoringInstanceID: "x", Count: 3, Total: 900}, {ProbeItemID: "a", MonitoringInstanceID: "y", Count: 3, Total: 900}}}
	baseline := 100.0
	latencyBaselines := []TargetProbeDailyAggregate{{ProbeItemID: "a", SuccessCount: 3, AvgLatencyMS: &baseline}}
	got = evaluateTargetTrendSummary(nil, "target", latency, latencyBaselines, triggers.LatencyTrend)
	if got.Current == nil || got.Current.Severity != SeverityNotice {
		t.Fatalf("two degraded executors should be notice: %+v", got)
	}
	latency.Executors = append(latency.Executors, LatencySeriesSummary{ProbeItemID: "a", MonitoringInstanceID: "z", Count: 3, Total: 900})
	got = evaluateTargetTrendSummary(nil, "target", latency, latencyBaselines, triggers.LatencyTrend)
	if got.Current == nil || got.Current.Severity != SeverityAlert {
		t.Fatalf("three degraded executors should alert: %+v", got)
	}
	latency.Executors = nil
	latency.Items = append(latency.Items, LatencySeriesSummary{ProbeItemID: "b", Count: 3, Total: 900, Newest: now, Oldest: now.Add(-30 * time.Minute)}, LatencySeriesSummary{ProbeItemID: "c", Count: 3, Total: 900, Newest: now, Oldest: now.Add(-30 * time.Minute)})
	latencyBaselines = append(latencyBaselines, TargetProbeDailyAggregate{ProbeItemID: "b", SuccessCount: 3, AvgLatencyMS: &baseline}, TargetProbeDailyAggregate{ProbeItemID: "c", SuccessCount: 3, AvgLatencyMS: &baseline})
	got = evaluateTargetTrendSummary(nil, "target", latency, latencyBaselines, triggers.LatencyTrend)
	if got.Current == nil || got.Current.Severity != SeverityAlert {
		t.Fatalf("three degraded items should alert: %+v", got)
	}
	latency.Items, latencyBaselines = latency.Items[:1], latencyBaselines[:1]
	for _, tt := range []struct {
		current  float64
		degraded bool
	}{
		{199, false}, {299, false}, {300, true}, {400, true},
	} {
		if actual := targetLatencySeriesDegraded(tt.current, baseline, triggers.LatencyTrend); actual != tt.degraded {
			t.Fatalf("configured latency %.0f: degraded=%v", tt.current, actual)
		}
	}
	previousTarget := activeIncident(ObjectTypeTarget, "target", IncidentTargetLatencyTrendDegradation, now.Add(-time.Hour))
	latency.Items[0].Total = 450
	latency.Executors = nil
	latency.Items[0].Oldest = now.Add(-29 * time.Minute)
	if got = evaluateTargetTrendSummary(&previousTarget, "target", latency, latencyBaselines, triggers.LatencyTrend); got.Transition == TransitionRecovered {
		t.Fatal("short latency evidence recovered incident")
	}
	latency.Items[0].Oldest = now.Add(-30 * time.Minute)
	if got = evaluateTargetTrendSummary(&previousTarget, "target", latency, latencyBaselines, triggers.LatencyTrend); got.Transition != TransitionRecovered {
		t.Fatalf("safe configured latency did not recover: %+v", got)
	}
	probe.MaintenanceContext = true
	if got = evaluateTargetTrendSummary(&previousTarget, "target", latency, latencyBaselines, triggers.LatencyTrend); got.Transition != TransitionSkipped {
		t.Fatalf("maintenance trend was not suppressed: %+v", got)
	}
}

func TestConfiguredHostTriggersInvalidateQueuedCache(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	settings := &fakeSettingsRepository{getSettingsResult: centersettings.Default()}
	reads := &measuredHostReads{fakeSnapshotReader: &fakeSnapshotReader{hostSamples: map[string][]runtimefacts.HostSample{"host": {{ObservedAt: now}, {ObservedAt: now.Add(-31 * time.Minute)}}}}}
	svc := NewSettingsBackedService(&fakeMonitoringInstanceRepo{getMonitoringInstanceResult: monitoringinstances.Record{LastLiveHeartbeatAt: &now}}, nil, reads, &fakeMutationWriter{}, nil, settings, nil, time.Minute, time.Minute)
	eval := func() {
		t.Helper()
		ctx, cancel := syncing.NewIncidentTask(t.Context())
		defer cancel()
		if err := svc.evaluateMonitoringInstance(ctx, "host", now); err != nil {
			t.Fatal(err)
		}
	}
	eval()
	eval()
	if reads.trends != 1 || reads.windows != 1 {
		t.Fatalf("cache did not reuse: %+v", reads)
	}
	triggers := centersettings.DefaultIncidentTriggers()
	triggers.HostTrend.Load5Floor = 3
	settings.getSettingsResult.IncidentDefaults.Triggers = &triggers
	eval()
	if reads.trends != 2 {
		t.Fatalf("host trend setting did not invalidate cache: %+v", reads)
	}
	triggers.Resource.SwapWarningPct = 20
	eval()
	if reads.windows != 3 || reads.trends != 3 {
		t.Fatalf("resource setting did not invalidate cache: %+v", reads)
	}
}

type targetEvidenceSnapshots struct {
	*fakeSnapshotReader
	trend       TargetTrendSummary
	baselineErr error
}

func (s *targetEvidenceSnapshots) GetTargetTrendSummary(context.Context, string, time.Time) (TargetTrendSummary, error) {
	return s.trend, nil
}

func (s *targetEvidenceSnapshots) ListTargetProbeDailyAggregates(context.Context, string, time.Time, time.Time) ([]TargetProbeDailyAggregate, error) {
	return nil, s.baselineErr
}

func TestTargetWithoutEvidencePreservesProjectionWithoutSettingsRead(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	previous := activeIncident(ObjectTypeTarget, "target", IncidentTargetProbeFailure, now.Add(-time.Hour))
	settingsErr := errors.New("settings unavailable")
	settings := &fakeSettingsRepository{getSettingsErr: settingsErr}
	snapshots := &targetEvidenceSnapshots{fakeSnapshotReader: &fakeSnapshotReader{activeByObject: map[string][]IncidentRecord{"target:target": {previous}}}}
	writer := &fakeMutationWriter{}
	svc := NewSettingsBackedService(nil, &fakeTargetRepo{}, snapshots, writer, nil, settings, nil, time.Minute, time.Minute)
	if err := svc.evaluateTarget(t.Context(), "target", now, diagnostics.PostSync); err != nil {
		t.Fatalf("empty evidence read settings: %v", err)
	}
	if len(writer.mutations) != 1 || len(writer.mutations[0].Active) != 1 || writer.mutations[0].Active[0] != previous || len(writer.mutations[0].Events) != 0 {
		t.Fatalf("empty evidence changed projection: %+v", writer.mutations)
	}
	baselineErr := errors.New("baseline unavailable")
	snapshots.baselineErr = baselineErr
	if err := svc.evaluateTarget(t.Context(), "target", now, diagnostics.PostSync); !errors.Is(err, baselineErr) {
		t.Fatalf("empty evidence masked baseline error: %v", err)
	}
	snapshots.baselineErr = nil
	snapshots.trend.Head = &runtimefacts.ProbeObservation{ObservedAt: now}
	if err := svc.evaluateTarget(t.Context(), "target", now, diagnostics.PostSync); !errors.Is(err, settingsErr) {
		t.Fatalf("trend-only evidence should read settings: %v", err)
	}
}

func TestTargetRetryUsesOnePolicySnapshotPerAttempt(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	first, second, later := centersettings.Default(), centersettings.Default(), centersettings.Default()
	firstTriggers, secondTriggers := centersettings.DefaultIncidentTriggers(), centersettings.DefaultIncidentTriggers()
	firstTriggers.TLSExpiry.WarningDays = 30
	secondTriggers.TLSExpiry.WarningDays = 60
	first.IncidentDefaults.Triggers, second.IncidentDefaults.Triggers = &firstTriggers, &secondTriggers
	second.IncidentDefaults.NotifyOnStarted = false
	later.IncidentDefaults.NotifyOnStarted = true
	settings := &tracedSettingsRepository{settingsSequence: []centersettings.CenterSettings{first, second, later}, settings: later}
	days := 40
	snapshots := &fakeSnapshotReader{probeObs: map[string][]runtimefacts.ProbeObservation{"target": {{ObservedAt: now, ProbeKind: agentapi.ProbeKindTLS, ProbeItemID: "tls", TLSExpiryDays: &days}}}}
	writer := &fakeMutationWriter{applyErrors: []error{ErrIncidentProjectionConflict, nil}}
	notifier := &fakeNotifier{}
	svc := NewSettingsBackedService(&fakeMonitoringInstanceRepo{}, &fakeTargetRepo{}, snapshots, writer, notifier, settings, nil, time.Minute, time.Minute)
	svc.now = func() time.Time { return now }
	if err := svc.evaluateTarget(context.Background(), "target", now, diagnostics.PostSync); err != nil {
		t.Fatal(err)
	}
	if len(writer.mutations) != 2 || mutationsContainIncident(writer.mutations[:1], IncidentTargetTLSExpiry) || !mutationsContainIncident(writer.mutations[1:], IncidentTargetTLSExpiry) {
		t.Fatalf("retry did not use fresh triggers: %+v", writer.mutations)
	}
	if len(notifier.messages) != 0 || len(settings.settingsSequence) != 1 {
		t.Fatalf("notification did not reuse successful attempt policy: messages=%v remaining settings=%d", notifier.messages, len(settings.settingsSequence))
	}
}

package store

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"houfeng/internal/center/evidence"
	"houfeng/internal/center/evidence/adapters"
	"houfeng/internal/center/telemetry"
)

func TestMonitoringHostEvidenceCombinesDisjointArchivedAndRawSamples(t *testing.T) {
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	end := start.Add(2 * time.Hour)
	mean, minimum, maximum, p95 := 60.0, 50.0, 70.0, 69.0
	raw := evidenceMetricRow{
		SeriesKind: "host", BucketStart: start, BucketEnd: start.Add(time.Hour), SourceLayer: "raw", SourceGranularity: 3600,
		SampleCount: 2, MaintenanceCount: 1, Metric: "cpu_usage_pct", Unit: "percent", Average: &mean, Minimum: &minimum, Maximum: &maximum, P95: &p95,
		ObservedStart: start.Add(20 * time.Minute), ObservedEnd: start.Add(21 * time.Minute), Watermark: start.Add(22 * time.Minute), ProducerVersions: []string{"agent/v1"},
	}
	payload := telemetry.Window{N: 3, First: start.Add(time.Minute), Last: start.Add(3 * time.Minute), ReceivedAt: start.Add(4 * time.Minute), AgentVersion: "agent/v1",
		Stats: map[string]telemetry.Stat{"cpu_usage_pct": {N: 3, Sum: 60, Min: 10, Max: 30, Backfilled: 1}}}
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	archive := func(dest ...any) error {
		*dest[0].(*string) = "host"
		*dest[1].(*time.Time) = start
		*dest[2].(*int) = 300
		*dest[3].(*[]byte) = encoded
		return nil
	}
	db := &evidenceSourceQueryDB{queries: []evidenceRows{
		newEvidenceRows(func(dest ...any) error { return scanEvidenceMetricRow(dest, raw) }),
		newEvidenceRows(), newEvidenceRows(archive),
		newEvidenceRows(func(dest ...any) error { return scanEvidenceMetricRow(dest, raw) }),
	}}
	repository := &PostgresRuntimeFactsRepository{db: db}
	capture, err := repository.LoadMonitoringHostEvidence(context.Background(), "mi_test", evidence.TimeWindow{Start: start, End: end}, time.Hour, []string{"cpu_usage_pct"})
	if err != nil {
		t.Fatal(err)
	}
	if len(capture.Buckets) != 1 || len(capture.Buckets[0].Metrics) != 1 {
		t.Fatalf("buckets = %#v", capture.Buckets)
	}
	bucket, metric := capture.Buckets[0], capture.Buckets[0].Metrics[0]
	if bucket.SourceLayer != adapters.MonitoringSourceMixed || metric.SourceLayer != adapters.MonitoringSourceMixed || metric.SampleCount != 5 || metric.MaintenanceCount != 1 || metric.BackfilledCount != 1 || *metric.Average != 36 || *metric.Min != 10 || *metric.Max != 70 || metric.P95 != nil {
		t.Fatalf("combined metric = %#v, bucket = %#v", metric, bucket)
	}
}

func TestMonitoringEvidenceDoesNotClipArchiveStatistics(t *testing.T) {
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	payload := telemetry.Window{N: 2, First: start.Add(time.Minute), Last: start.Add(4 * time.Minute), ReceivedAt: start.Add(4 * time.Minute), Stats: map[string]telemetry.Stat{"cpu_usage_pct": {N: 2, Sum: 20, Min: 5, Max: 15}}}
	archive := TelemetryWindow{BucketAt: start, SpanSeconds: 300, Payload: payload}
	rows, err := evidenceRowsFromTelemetry([]TelemetryWindow{archive}, evidence.TimeWindow{Start: start.Add(2 * time.Minute), End: start.Add(time.Hour)}, time.Hour, []string{"cpu_usage_pct"})
	if err != nil || len(rows) != 0 {
		t.Fatalf("partial archive rows = %#v, %v", rows, err)
	}
}

func TestMonitoringEvidenceMergesOverlappingArchiveSpansWithoutDiscardingLateReplay(t *testing.T) {
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	makeWindow := func(span int, count int64, sum, min, max float64) TelemetryWindow {
		return TelemetryWindow{BucketAt: start, SpanSeconds: span, Payload: telemetry.Window{
			N: count, First: start.Add(time.Minute), Last: start.Add(2 * time.Minute), ReceivedAt: start.Add(3 * time.Minute),
			Stats: map[string]telemetry.Stat{"cpu_usage_pct": {N: count, Sum: sum, Min: min, Max: max}},
		}}
	}
	windows := []TelemetryWindow{makeWindow(3600, 10, 200, 10, 30), makeWindow(300, 2, 100, 40, 60)}
	rows, err := evidenceRowsFromTelemetry(windows, evidence.TimeWindow{Start: start, End: start.Add(time.Hour)}, time.Hour, []string{"cpu_usage_pct"})
	if err != nil {
		t.Fatal(err)
	}
	combined := combineEvidenceRows(nil, rows)
	if len(combined) != 1 || combined[0].SampleCount != 12 || *combined[0].Average != 25 || *combined[0].Minimum != 10 || *combined[0].Maximum != 60 || combined[0].P95 != nil || combined[0].SourceLayer != "telemetry_window" {
		t.Fatalf("merged late replay = %#v", combined)
	}
}

func TestMonitoringEvidenceAggregatesMoreThanFiftyThousandArchiveRows(t *testing.T) {
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	const sourceCount = 50_001
	metrics := []string{"cpu_usage_pct", "mem_used_pct", "disk_used_pct", "load_1", "net_in_bytes_per_sec", "net_out_bytes_per_sec"}
	stats := make(map[string]telemetry.Stat, len(metrics))
	for _, metric := range metrics {
		stats[metric] = telemetry.Stat{N: 2, Sum: 30, Min: 5, Max: 25, Maintenance: 1, Backfilled: 1}
	}
	windows := make([]TelemetryWindow, 0, sourceCount+1)
	for i := range sourceCount {
		at := start.Add(time.Duration(i) * 5 * time.Minute)
		windows = append(windows, TelemetryWindow{BucketAt: at, SpanSeconds: 300, Payload: telemetry.Window{
			N: 2, First: at.Add(time.Minute), Last: at.Add(2 * time.Minute), ReceivedAt: at.Add(3 * time.Minute),
			AgentVersion: "agent/v1", NetworkScope: "uplink", Stats: stats,
		}})
	}
	// A late replay in a different source span remains part of the same day.
	windows = append(windows, TelemetryWindow{BucketAt: start, SpanSeconds: 3600, Payload: telemetry.Window{
		N: 2, First: start.Add(time.Minute), Last: start.Add(2 * time.Minute), ReceivedAt: start.Add(4 * time.Minute),
		AgentVersion: "agent/v2", NetworkScope: "uplink", Stats: stats,
	}})
	end := start.Add(174 * 24 * time.Hour)
	window := evidence.TimeWindow{Start: start, End: end}
	rows, err := evidenceRowsFromTelemetry(windows, window, 24*time.Hour, metrics)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 174*len(metrics) {
		t.Fatalf("aggregated rows = %d, want %d", len(rows), 174*len(metrics))
	}
	for _, row := range rows {
		if row.BucketStart.Equal(start) && row.Metric == "cpu_usage_pct" && (row.SourceGranularity != 3600 || len(row.ProducerVersions) != 2) {
			t.Fatalf("archive provenance = %#v", row)
		}
	}
	mean, minimum, maximum, p95 := 40.0, 35.0, 45.0, 43.0
	raw := evidenceMetricRow{SeriesKind: "host", BucketStart: start, BucketEnd: start.Add(24 * time.Hour),
		SourceLayer: "raw", SourceGranularity: 86400, SampleCount: 2, Metric: "cpu_usage_pct", Unit: "percent",
		Average: &mean, Minimum: &minimum, Maximum: &maximum, P95: &p95,
		ObservedStart: start.Add(5 * time.Minute), ObservedEnd: start.Add(6 * time.Minute), Watermark: start.Add(7 * time.Minute),
		ProducerVersions: []string{"agent/v3"}}
	combined := combineEvidenceRows([]evidenceMetricRow{raw}, rows)
	capture := evidenceCaptureFromRows(window, 24*time.Hour, combined, true)
	pointCount := 0
	for _, bucket := range capture.Buckets {
		pointCount += len(bucket.Metrics)
	}
	if len(capture.Buckets) != 174 || pointCount != 174*len(metrics) || uint64(pointCount) > evidence.MaxSnapshotDataPoints {
		t.Fatalf("final capture buckets = %d, metric points = %d", len(capture.Buckets), pointCount)
	}
	if capture.ProducerVersion != "agent/v1,agent/v2,agent/v3" {
		t.Fatalf("producer versions = %q", capture.ProducerVersion)
	}
	var cpu adapters.MonitoringMetric
	for _, metric := range capture.Buckets[0].Metrics {
		if metric.Name == "cpu_usage_pct" {
			cpu = metric
		}
	}
	wantAverage := (289*30.0 + 2*40.0) / (289*2 + 2)
	if cpu.SampleCount != 580 || cpu.MaintenanceCount != 289 || cpu.BackfilledCount != 289 || cpu.Average == nil || *cpu.Average != wantAverage || cpu.Min == nil || *cpu.Min != 5 || cpu.Max == nil || *cpu.Max != 45 || cpu.P95 != nil || cpu.SourceLayer != adapters.MonitoringSourceMixed || cpu.SourceGranularity != 24*time.Hour {
		t.Fatalf("first-day CPU metric = %#v, want average %v", cpu, wantAverage)
	}
}

func TestMonitoringEvidenceKeepsArchiveNetworkConflictUntilRawMerge(t *testing.T) {
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	makeWindow := func(at time.Time, scope string) TelemetryWindow {
		return TelemetryWindow{BucketAt: at, SpanSeconds: 300, Payload: telemetry.Window{
			N: 1, First: at.Add(time.Minute), Last: at.Add(time.Minute), ReceivedAt: at.Add(time.Minute),
			NetworkScope: scope, Stats: map[string]telemetry.Stat{"net_in_bytes_per_sec": {N: 1, Sum: 1, Min: 1, Max: 1}},
		}}
	}
	rows, err := evidenceRowsFromTelemetry([]TelemetryWindow{makeWindow(start, "legacy"), makeWindow(start.Add(5*time.Minute), "uplink")}, evidence.TimeWindow{Start: start, End: start.Add(time.Hour)}, time.Hour, []string{"net_in_bytes_per_sec"})
	if err != nil {
		t.Fatal(err)
	}
	value := 1.0
	raw := evidenceMetricRow{BucketStart: start, Metric: "net_in_bytes_per_sec", SampleCount: 1, Average: &value, NetworkScope: "uplink"}
	if combined := combineEvidenceRows([]evidenceMetricRow{raw}, rows); len(combined) != 0 {
		t.Fatalf("mixed archive scopes must remain unavailable after raw merge: %#v", combined)
	}
}

func TestMonitoringEvidenceNetworkScopeConflictIsUnavailable(t *testing.T) {
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	value := 1.0
	raw := evidenceMetricRow{BucketStart: start, Metric: "net_in_bytes_per_sec", SampleCount: 1, Average: &value, NetworkScope: "legacy"}
	archived := raw
	archived.NetworkScope = "uplink"
	if rows := combineEvidenceRows([]evidenceMetricRow{raw}, []evidenceMetricRow{archived}); len(rows) != 0 {
		t.Fatalf("incompatible network scopes must be unavailable: %#v", rows)
	}
}

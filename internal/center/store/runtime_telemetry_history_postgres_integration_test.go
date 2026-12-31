package store

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"

	"houfeng/internal/center/runtimefacts"
	"houfeng/internal/center/telemetry"
)

func TestPostgresRuntimeHistoryIncludesOverlappingLateRawAndArchives(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := openTemporaryRuntimeFactsPostgresDatabase(t, ctx)
	_, err := db.Exec(ctx, `create table if not exists public.telemetry_windows (
		monitoring_instance_id text not null references monitoring_instances(monitoring_instance_id) on delete cascade,
		kind text not null, bucket_at timestamptz not null, span_seconds integer not null, payload jsonb not null,
		primary key(monitoring_instance_id, kind, bucket_at, span_seconds))`)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	const id = "mi_archived_runtime"
	insertRuntimeFactsMonitoringInstance(t, ctx, db, id, "current", now.Add(-48*time.Hour))
	bucket := now.Add(-4 * 24 * time.Hour).Truncate(5 * time.Minute)
	points := []telemetry.Sample{
		{At: bucket.Add(time.Minute), Values: map[string]float64{"cpu_usage_pct": 100, "mem_used_pct": 10}},
		{At: bucket.Add(2 * time.Minute), Values: map[string]float64{"cpu_usage_pct": 40, "mem_used_pct": 90}},
	}
	payload, err := json.Marshal(telemetry.Compress(points))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `insert into public.telemetry_windows values ($1,'host',$2,300,$3::jsonb)`, id, bucket, string(payload)); err != nil {
		t.Fatal(err)
	}
	beatAt := bucket.Truncate(time.Hour)
	beatPayload, err := json.Marshal(telemetry.Heartbeats([]telemetry.Sample{{At: beatAt.Add(time.Minute)}, {At: beatAt.Add(time.Minute + 20*time.Second)}}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `insert into public.telemetry_windows values ($1,'heartbeat',$2,3600,$3::jsonb)`, id, beatAt, string(beatPayload)); err != nil {
		t.Fatal(err)
	}
	insertRuntimeFactsHostSample(t, ctx, db, id, bucket.Add(3*time.Minute), now.Add(-time.Minute), "current", 20, 0, true, "late")
	insertRuntimeFactsHostSample(t, ctx, db, id, now.Add(-time.Minute), now.Add(-time.Minute), "current", 60, 0, false, "live")
	if _, err := db.Exec(ctx, `insert into monitoring_instance_heartbeats(monitoring_instance_id,observed_at,received_at,agent_version,fingerprint,sync_batch_id,is_backfilled) values($1,$2,$2,'test','current','heartbeat-live',false)`, id, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	window := runtimefacts.WindowRequest{Key: "7d", StartedAt: now.Add(-7 * 24 * time.Hour), EndedAt: now, BucketCount: 168}
	facts, err := NewPostgresRuntimeFactsRepository(db).GetMonitoringInstanceRuntimeFacts(ctx, id, window)
	if err != nil {
		t.Fatal(err)
	}
	if facts.Window.SampleCount != 4 || facts.LatestHostSample == nil || facts.LatestHostSample.SyncBatchID != "live" {
		t.Fatalf("summary/latest = %#v / %#v", facts.Window, facts.LatestHostSample)
	}
	foundReal := false
	for _, p := range facts.HostMetricPoints {
		if p.ObservedAt.Equal(points[0].At) && p.CPUUsagePct != nil && *p.CPUUsagePct == 100 && p.MemUsedPct != nil && *p.MemUsedPct == 10 && p.PrecisionSeconds == 300 {
			foundReal = true
		}
	}
	if !foundReal {
		t.Fatalf("archived real point absent: %#v", facts.HostMetricPoints)
	}
	var beats int64
	for _, w := range facts.HeartbeatHistory {
		beats += w.Payload.N
	}
	if beats != 3 {
		t.Fatalf("heartbeat count = %d, want archived and raw", beats)
	}
	spark, err := NewPostgresMonitoringInstanceSparklinesRepository(db).GetMonitoringInstanceSparklines(ctx, []string{"cpu_usage_pct"}, now.Add(-7*24*time.Hour), 1)
	if err != nil {
		t.Fatal(err)
	}
	if got := spark[id]["cpu_usage_pct"][0]; got == nil || math.Abs(*got-55) > 1e-9 {
		t.Fatalf("weighted sparkline = %v, want 55", got)
	}
	// A single daily source bucket with an internal outage must still
	// break the path even if the entire day maps to one display bucket.
	day := bucket.Add(-24 * time.Hour).Truncate(24 * time.Hour)
	before, after := day.Add(time.Hour), day.Add(16*time.Hour)
	payload, err = json.Marshal(telemetry.Compress([]telemetry.Sample{{At: before, Values: map[string]float64{"cpu_usage_pct": 10}}, {At: after, Values: map[string]float64{"cpu_usage_pct": 12}}}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `insert into public.telemetry_windows values ($1,'host',$2,86400,$3::jsonb)`, id, day, string(payload)); err != nil {
		t.Fatal(err)
	}
	// A late raw observation bridges two archived runs. Its chart bucket
	// starts well before the actual observation, so only real times count.
	bridge := day.Add(2 * time.Hour)
	checkGap := func(want bool) {
		t.Helper()
		view := runtimefacts.WindowRequest{Key: "7d", StartedAt: day, EndedAt: day.Add(24 * time.Hour), BucketCount: 1}
		got, err := NewPostgresRuntimeFactsRepository(db).GetMonitoringInstanceRuntimeFacts(ctx, id, view)
		if err != nil {
			t.Fatal(err)
		}
		gap := false
		for _, p := range got.HostMetricPoints {
			if p.SampleCount == 0 && p.ObservedAt.Equal(bridge) {
				gap = true
			}
		}
		if gap != want {
			t.Fatalf("gap at bridge = %v, want %v", gap, want)
		}
	}
	left, right := bridge.Add(-5*time.Minute), bridge.Add(5*time.Minute)
	segments := []telemetry.Sample{{At: before}, {At: left}, {At: right}, {At: after}}
	update := func() {
		b, err := json.Marshal(telemetry.Compress(segments))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.Exec(ctx, `update telemetry_windows set payload=$3::jsonb where monitoring_instance_id=$1 and bucket_at=$2 and kind='host'`, id, day, string(b)); err != nil {
			t.Fatal(err)
		}
	}
	update()
	checkGap(true)
	// An event in the middle of a flat run isn't selected as a representative.
	eventAt := before.Add(time.Minute)
	eventRun := telemetry.Compress([]telemetry.Sample{
		{At: before, Values: map[string]float64{"cpu_usage_pct": 0}},
		{At: eventAt, Event: true, Values: map[string]float64{"cpu_usage_pct": 0}},
		{At: before.Add(2 * time.Minute), Values: map[string]float64{"cpu_usage_pct": 0}},
		{At: left}, {At: right}, {At: after},
	})
	for _, p := range eventRun.Points {
		if p.At.Equal(eventAt) {
			t.Fatal("fixture event unexpectedly selected as a representative")
		}
	}
	b, err := json.Marshal(eventRun)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, `update telemetry_windows set payload=$3::jsonb where monitoring_instance_id=$1 and bucket_at=$2 and kind='host'`, id, day, string(b)); err != nil {
		t.Fatal(err)
	}
	baselineWindow := runtimefacts.WindowRequest{Key: "30d", StartedAt: now.Add(-30 * 24 * time.Hour), EndedAt: now, BucketCount: 720}
	repo := NewPostgresRuntimeFactsRepository(db)
	full, err := repo.GetMonitoringInstanceRuntimeFacts(ctx, id, baselineWindow)
	if err != nil {
		t.Fatal(err)
	}
	baselineWindow.HostPointsOnly = true
	baseline, err := repo.GetMonitoringInstanceRuntimeFacts(ctx, id, baselineWindow)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(full.HostMetricPoints, baseline.HostMetricPoints) {
		t.Fatal("baseline changed raw, late, archived or missing points")
	}
	if baseline.LatestHostSample != nil || len(baseline.HistoryWindows) != 0 || len(baseline.HeartbeatHistory) != 0 {
		t.Fatal("baseline retained unrelated history")
	}
	var hasGap, hasEvent bool
	for _, p := range full.HostMetricPoints {
		if p.ObservedAt.Equal(bridge) && p.SampleCount == 0 {
			hasGap = true
		}
		if p.ObservedAt.Equal(eventAt) && p.PrecisionSeconds == 86400 && p.CPUUsagePct != nil && *p.CPUUsagePct == 0 {
			hasEvent = true
		}
	}
	if !hasGap || !hasEvent {
		t.Fatalf("gap=%v independent event=%v", hasGap, hasEvent)
	}
	// The oldest possible overlapping daily bucket must survive the index bound.
	for _, delta := range []time.Duration{-time.Microsecond, 0} {
		start := day.Add(24*time.Hour + delta)
		windows, err := LoadTelemetryWindows(ctx, db, id, "host", start, day.Add(24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if (len(windows) == 1) != (delta < 0) {
			t.Fatalf("daily overlap at %s: %d windows", delta, len(windows))
		}
	}
	insertRuntimeFactsHostSample(t, ctx, db, id, bridge, now.Add(-time.Minute), "current", 20, 0, true, "bridge")
	checkGap(false)
	segments = []telemetry.Sample{{At: before}, {At: left}, {At: bridge, Backfilled: true}, {At: right}, {At: after}}
	update()
	if _, err = db.Exec(ctx, `delete from host_samples where monitoring_instance_id=$1 and sync_batch_id='bridge'`, id); err != nil {
		t.Fatal(err)
	}
	checkGap(false)
	if _, err = db.Exec(ctx, `update telemetry_windows set payload=$3::jsonb where monitoring_instance_id=$1 and bucket_at=$2 and kind='host'`, id, day, string(payload)); err != nil {
		t.Fatal(err)
	}
	window.BucketCount = 1
	facts, err = NewPostgresRuntimeFactsRepository(db).GetMonitoringInstanceRuntimeFacts(ctx, id, window)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range facts.HostMetricPoints {
		if p.SampleCount == 0 && p.ObservedAt.After(before) && p.ObservedAt.Before(after) {
			return
		}
	}
	t.Fatal("daily chart joined two runs across a fifteen-hour gap")
}

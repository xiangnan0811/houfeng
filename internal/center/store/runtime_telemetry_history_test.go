package store

import (
	"testing"
	"time"

	"houfeng/internal/center/runtimefacts"
	"houfeng/internal/center/telemetry"
)

func TestCompactHistoryPreservesWeightedStatisticsAndBoundaryPoints(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 1, 0, 0, time.UTC)
	request := runtimefacts.WindowRequest{StartedAt: start, EndedAt: start.Add(30 * time.Minute), BucketCount: 1}
	point := func(at time.Time, cpu, memory float64) telemetry.Sample {
		return telemetry.Sample{At: at, Values: map[string]float64{"cpu_usage_pct": cpu, "mem_used_pct": memory}}
	}
	partial := telemetry.Compress([]telemetry.Sample{point(start.Add(-time.Minute), 10, 90), point(start.Add(time.Minute), 20, 80)})
	one := telemetry.Compress([]telemetry.Sample{point(start.Add(5*time.Minute), 30, 70), point(start.Add(6*time.Minute), 50, 60)})
	two := telemetry.Compress([]telemetry.Sample{point(start.Add(10*time.Minute), 100, 5)})
	got := compactHistory([]TelemetryWindow{
		{Kind: "host", BucketAt: start.Add(-time.Minute), SpanSeconds: 300, Payload: partial},
		{Kind: "host", BucketAt: start.Add(4 * time.Minute), SpanSeconds: 300, Payload: one},
		{Kind: "host", BucketAt: start.Add(9 * time.Minute), SpanSeconds: 300, Payload: two},
	}, request)
	if len(got) != 1 || !got[0].Payload.Partial {
		t.Fatalf("partial history = %#v", got)
	}
	window := got[0].Payload
	stat := window.Stats["cpu_usage_pct"]
	if window.N != 3 || stat.N != 3 || stat.Sum != 180 || stat.Min != 30 || stat.Max != 100 {
		t.Fatalf("weighted complete-window stats = %#v", window)
	}
	found := false
	for _, p := range window.Points {
		if p.At.Before(start) {
			t.Fatalf("out-of-range point: %#v", p)
		}
		if p.At.Equal(start.Add(time.Minute)) {
			found = true
			if p.Values["cpu_usage_pct"] != 20 || p.Values["mem_used_pct"] != 80 {
				t.Fatalf("point mixed readings: %#v", p)
			}
		}
	}
	if !found {
		t.Fatal("in-range point from partial boundary lost")
	}
}

func TestCompactHeartbeatHistoryKeepsLiveGapsAndBackfillSeparate(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	request := runtimefacts.WindowRequest{StartedAt: start, EndedAt: start.Add(2 * time.Hour), BucketCount: 2}
	a := telemetry.Heartbeats([]telemetry.Sample{{At: start.Add(time.Minute)}, {At: start.Add(time.Minute + 3*time.Second)}})
	b := telemetry.Heartbeats([]telemetry.Sample{{At: start.Add(2 * time.Minute), Backfilled: true}, {At: start.Add(3 * time.Minute)}})
	got := compactHistory([]TelemetryWindow{
		{Kind: "heartbeat", BucketAt: start, SpanSeconds: 3600, Payload: a, exactRange: true},
		{Kind: "heartbeat", BucketAt: start, SpanSeconds: 3600, Payload: b, exactRange: true},
	}, request)
	if len(got) != 1 || got[0].Payload.N != 4 || got[0].Payload.Backfilled != 1 || got[0].Payload.Gaps != 1 || got[0].Payload.MaxGapMS != 117000 {
		t.Fatalf("heartbeat aggregate = %#v", got)
	}
}

func TestArchivedHostPointPreservesRealSnapshotAndMissingValues(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	p := archivedHostPoint(telemetry.Sample{At: at, Values: map[string]float64{"mem_used_pct": 0, "cpu_usage_pct": 90, "net_in_bytes_per_sec": 10}, NetworkScope: "uplink"}, 3600, "mixed")
	if !p.ObservedAt.Equal(at) || p.PrecisionSeconds != 3600 || p.CPUUsagePct == nil || *p.CPUUsagePct != 90 || p.MemUsedPct == nil || *p.MemUsedPct != 0 || p.DiskUsedPct != nil || p.NetInBytesPerSec == nil || p.NetworkRateScope != "uplink" {
		t.Fatalf("archived sample = %#v", p)
	}
}

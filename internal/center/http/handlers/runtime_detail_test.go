package handlers

import (
	"reflect"
	"testing"
	"time"

	"houfeng/internal/center/runtimefacts"
	"houfeng/internal/center/telemetry"
)

func TestRuntimeDetailPreservesIndependentEventsAndWeightedCoverage(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 123000, time.UTC)
	later := at.Add(time.Hour)
	zero := telemetry.Stat{N: 3, MinAt: at, MaxAt: at}
	peak := telemetry.Stat{N: 1, Min: 80, Max: 80, Sum: 80, MinAt: later, MaxAt: later}
	first := telemetry.Sample{At: at, Backfilled: true, Values: map[string]float64{"cpu_usage_pct": 0, "net_in_bytes_per_sec": 42}}
	event := telemetry.Sample{At: later, Event: true, Maintenance: true, Values: map[string]float64{"cpu_usage_pct": 80, "cpu_steal_pct": 5}}
	f := runtimefacts.MonitoringInstanceRuntimeFacts{
		HostMetricPoints: []runtimefacts.HostMetricPoint{
			{ObservedAt: at, SampleCount: 3, CPUUsagePct: new(91.0)},
			{ObservedAt: at, SampleCount: 1, PrecisionSeconds: 300, CPUUsagePct: new(0.0)},
			{ObservedAt: at.Add(time.Minute)},
			{ObservedAt: later, SampleCount: 1, PrecisionSeconds: 3600, CPUUsagePct: new(80.0)},
		},
		HistoryWindows: []runtimefacts.HistoryWindow{
			{SpanSeconds: 300, Payload: telemetry.Window{First: at, Last: at, N: 3, Backfilled: 1, NetworkScope: "mixed", Points: []telemetry.Sample{first}, Stats: map[string]telemetry.Stat{"cpu_usage_pct": zero, "net_in_bytes_per_sec": zero, "disk_read_bytes_per_sec": {N: 2, CoveredSeconds: 5}}}},
			{SpanSeconds: 3600, Approximate: true, Payload: telemetry.Window{First: later, Last: later, N: 1, Maintenance: 1, NetworkScope: "uplink", Partial: true, Events: []telemetry.Sample{event}, Stats: map[string]telemetry.Stat{"cpu_usage_pct": peak, "disk_read_bytes_per_sec": {N: 1, EstimatedBytes: 1024, CoveredSeconds: 3}}}},
		},
	}
	detail := projectRuntimeDetail(f)
	a := detail.HistoryWindows[0]
	p := a.Payload
	if !reflect.DeepEqual(a.SourceSpans, []int{300, 3600}) || !a.Approximate || !p.Partial || p.N != 4 || p.Backfilled != 1 || p.Maintenance != 1 || p.NetworkScope != "mixed" {
		t.Fatalf("archive coverage = %#v", a)
	}
	if _, found := p.Stats["net_in_bytes_per_sec"]; found {
		t.Fatal("mixed network aggregate retained")
	}
	if cpu := p.Stats["cpu_usage_pct"]; cpu.N != 4 || cpu.Sum != 80 || !cpu.MinAt.Equal(at) || !cpu.MaxAt.Equal(later) {
		t.Fatalf("cpu stats = %#v", cpu)
	}
	if rate := p.Stats["disk_read_bytes_per_sec"]; rate.CoveredSeconds != 8 || rate.EstimatedBytes != 1024 {
		t.Fatalf("rate coverage = %#v", rate)
	}
	if point := p.Points[0]; point.PointIndex == nil || *point.PointIndex != 1 || !point.Backfilled || point.Values["net_in_bytes_per_sec"] != 42 {
		t.Fatalf("mixed-scope snapshot = %#v", point)
	}
	if got := p.Events[0]; got.PointIndex == nil || *got.PointIndex != 3 || !got.Event || !got.Maintenance || got.Values["cpu_steal_pct"] != 5 {
		t.Fatalf("event = %#v", got)
	}
	if _, duplicated := p.Events[0].Values["cpu_usage_pct"]; duplicated {
		t.Fatal("event duplicated a projected metric")
	}
}

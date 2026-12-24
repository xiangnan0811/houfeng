package adapters

import (
	"testing"
	"time"

	"houfeng/internal/center/evidence"
)

func TestCompressedHostEvidenceMarksBoundaryCoveragePartial(t *testing.T) {
	start := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	window := evidence.TimeWindow{Start: start, End: start.Add(time.Hour)}
	capture := MonitoringSeriesCapture{CoverageStart: start, CoverageEnd: window.End, Partial: true, Buckets: []MonitoringBucket{{SampleCount: 2, Metrics: []MonitoringMetric{{Name: "cpu_usage_pct"}}}}}
	quality, err := monitoringQuality(window, capture, nil, nil)
	if err != nil || !quality.Partial || quality.Status != evidence.QualityPartial {
		t.Fatalf("quality = %#v, %v", quality, err)
	}
}

func TestCompressedHostEvidenceDoesNotComparePartialPercentiles(t *testing.T) {
	buckets := []any{
		map[string]any{"series_id": "", "sample_count": float64(2), "metrics": []any{map[string]any{"name": "cpu_usage_pct", "sample_count": float64(2), "average": float64(20), "p95": float64(25), "source_layer": "raw"}}},
		map[string]any{"series_id": "", "sample_count": float64(2), "metrics": []any{map[string]any{"name": "cpu_usage_pct", "sample_count": float64(2), "average": float64(30), "source_layer": "telemetry_window"}}},
	}
	deltas := monitoringMetricDeltas(map[string]any{"buckets": buckets}, map[string]any{"buckets": buckets}, true)
	if len(deltas) != 1 {
		t.Fatalf("deltas = %#v", deltas)
	}
	result := deltas[0].(map[string]any)
	if _, ok := result["mean_bucket_p95_delta"]; ok {
		t.Fatalf("incomplete p95 comparison: %#v", result)
	}
	if result["left_average"] != float64(25) {
		t.Fatalf("weighted average = %#v", result)
	}
}

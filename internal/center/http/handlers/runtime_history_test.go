package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"houfeng/internal/center/http/handlers"
	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/runtimefacts"
	"houfeng/internal/center/telemetry"
)

func TestMonitoringRuntimeFactsBaselineProjection(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	facts := runtimefacts.MonitoringInstanceRuntimeFacts{MonitoringInstanceID: "mi_001", ReadAt: start.Add(720 * time.Hour)}
	facts.Window = runtimefacts.RuntimeWindowSummary{Key: "30d", StartedAt: start, EndedAt: facts.ReadAt, BucketCount: 720}
	facts.LatestHostSample = &runtimefacts.HostSample{ObservedAt: facts.ReadAt.Add(-time.Minute), CPUUsagePct: 12}
	facts.HeartbeatHistory = []runtimefacts.HistoryWindow{{Kind: "heartbeat", BucketAt: start, SpanSeconds: 3600, Approximate: true, Payload: telemetry.Heartbeats([]telemetry.Sample{{At: start}, {At: start.Add(30 * time.Second), Backfilled: true}, {At: start.Add(time.Minute)}})}}
	// A dense 30d snapshot: 27 days of hourly display buckets with eight
	// selected observations each, then 72 hourly raw buckets including a gap.
	for hour := range 720 {
		at := start.Add(time.Duration(hour) * time.Hour)
		if hour >= 648 {
			point := runtimefacts.HostMetricPoint{ObservedAt: at}
			if hour != 700 {
				cpu := float64(hour % 100)
				point.SampleCount, point.CPUUsagePct = 1200, &cpu
			}
			facts.HostMetricPoints = append(facts.HostMetricPoints, point)
			continue
		}
		var samples []telemetry.Sample
		for i := range 8 {
			timestamp := at.Add(time.Duration(i) * 7 * time.Minute)
			cpu, mem, load := float64(i%2)*90, 62.5, 1.25
			values := map[string]float64{
				"cpu_usage_pct": cpu, "mem_used_pct": mem, "load_5": load, "cpu_steal_pct": 0,
				"mem_available_bytes": 3221225472, "mem_total_bytes": 8589934592, "disk_total_bytes": 107374182400,
				"disk_used_pct": 48, "inode_used_pct": 15, "cpu_iowait_pct": 0.8, "disk_busy_pct": 3.6,
				"load_1": 1.5, "load_15": 0.9, "swap_used_pct": 0, "net_in_bytes_per_sec": 420000,
				"net_out_bytes_per_sec": 38000, "disk_read_bytes_per_sec": 2048, "disk_write_bytes_per_sec": 4096,
				"disk_await_ms": 24.5, "disk_queue_depth": 1.5, "io_psi_some_pct": 11.25, "io_psi_full_pct": 0,
			}
			samples = append(samples, telemetry.Sample{At: timestamp, ReceivedAt: timestamp, Values: values, Event: i == 3})
			facts.HostMetricPoints = append(facts.HostMetricPoints, runtimefacts.HostMetricPoint{
				ObservedAt: timestamp, SampleCount: 1, PrecisionSeconds: 300, CPUUsagePct: &cpu, MemUsedPct: &mem, Load5: &load,
				DiskUsedPct: new(48.0), InodeUsedPct: new(15.0), CPUIOWaitPct: new(0.8), DiskBusyPct: new(3.6),
				Load1: new(1.5), Load15: new(0.9), SwapUsedPct: new(0.0), NetInBytesPerSec: new(420000.0),
				NetOutBytesPerSec: new(38000.0), DiskReadBytesPerSec: new(2048.0), DiskWriteBytesPerSec: new(4096.0),
				DiskAwaitMS: new(24.5), DiskQueueDepth: new(1.5), IOPSISomePct: new(11.25), IOPSIFullPct: new(0.0),
			})
		}
		facts.HistoryWindows = append(facts.HistoryWindows, runtimefacts.HistoryWindow{Kind: "host", BucketAt: at, SpanSeconds: 300, Payload: telemetry.Compress(samples)})
	}
	repo := &fakeRuntimeFactsRepository{getMonitoringInstanceRuntimeFactsResult: facts}
	handler := handlers.MonitoringInstanceRuntimeFacts(repo)
	read := func(query string, status int) []byte {
		t.Helper()
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/monitoring-instances/mi_001/runtime-facts?"+query, nil))
		if recorder.Code != status {
			t.Fatalf("%s: status %d, want %d", query, recorder.Code, status)
		}
		return recorder.Body.Bytes()
	}
	full := read("window=30d", http.StatusOK)
	detail := read("window=30d&projection=detail", http.StatusOK)
	baseline := read("window=30d&projection=baseline", http.StatusOK)
	var original, projected map[string]json.RawMessage
	if err := json.Unmarshal(full, &original); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(baseline, &projected); err != nil {
		t.Fatal(err)
	}
	if len(projected) != 3 || original["history_windows"] == nil || !repo.getMonitoringInstanceRuntimeFactsWindow.HostPointsOnly {
		t.Fatal("expected only the baseline projection to omit history")
	}
	for _, field := range []string{"monitoring_instance_id", "read_at", "host_metric_points"} {
		if projected[field] == nil || !bytes.Equal(projected[field], original[field]) {
			t.Fatalf("projection changed %s", field)
		}
	}
	t.Logf("dense 30d: %d points, full %d bytes, baseline %d bytes (%.1f%% smaller)", len(facts.HostMetricPoints), len(full), len(baseline), 100*float64(len(full)-len(baseline))/float64(len(full)))
	var slim map[string]json.RawMessage
	if err := json.Unmarshal(detail, &slim); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"monitoring_instance_id", "read_at", "host_metric_points", "window", "latest_host_sample"} {
		if !bytes.Equal(slim[field], original[field]) {
			t.Fatalf("detail changed %s", field)
		}
	}
	var decoded runtimefacts.MonitoringInstanceRuntimeFacts
	if err := json.Unmarshal(detail, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.HistoryWindows) != 1 || len(decoded.HeartbeatHistory) != 1 {
		t.Fatal("missing host summary or heartbeat")
	}
	archive := decoded.HistoryWindows[0].Payload
	for _, key := range []string{"disk_await_ms", "disk_queue_depth", "io_psi_some_pct", "io_psi_full_pct"} {
		if archive.Stats[key].N != 5184 {
			t.Fatalf("missing %s statistics", key)
		}
		if _, exists := archive.Points[0].Values[key]; exists {
			t.Fatalf("duplicated %s in indexed snapshot", key)
		}
	}
	if !bytes.Contains(slim["host_metric_points"], []byte(`"io_psi_full_pct":0`)) || !bytes.Contains(slim["host_metric_points"], []byte(`"disk_await_ms":24.5`)) {
		t.Fatal("missing projected I/O values")
	}
	if archive.N != 5184 || archive.Stats["cpu_usage_pct"].Sum != 648*4*90 || !archive.Stats["cpu_usage_pct"].MaxAt.Equal(start.Add(7*time.Minute)) || len(archive.Events) != 648 {
		t.Fatalf("incorrect aggregate or event count: %v %d", archive.Stats["cpu_usage_pct"], len(archive.Events))
	}
	beat := decoded.HeartbeatHistory[0]
	if beat.Payload.N != 3 || beat.Payload.Backfilled != 1 || beat.Payload.Gaps != 1 || beat.Payload.MaxGapMS != 60000 || !beat.Payload.LiveLast.Equal(start.Add(time.Minute)) || !beat.Approximate {
		t.Fatalf("heartbeat changed: %#v", beat)
	}
	t.Logf("dense 30d: detail %d bytes (%.1f%% smaller)", len(detail), 100*float64(len(full)-len(detail))/float64(len(full)))
	if len(detail)*100 > len(full)*65 {
		t.Fatal("detail saved less than 35% on dense archive")
	}
	read("window=realtime&projection=detail", http.StatusBadRequest)
	read("window=7d&projection=baseline", http.StatusBadRequest)
	read("window=30d&projection=unknown", http.StatusBadRequest)
	repo.getMonitoringInstanceRuntimeFactsErr = monitoringinstances.ErrMonitoringInstanceNotFound
	read("window=30d&projection=baseline", http.StatusNotFound)
	read("window=30d&projection=detail", http.StatusNotFound)
}

func TestMonitoringRuntimeFactsExtendedWindows(t *testing.T) {
	for _, tc := range []struct {
		key      string
		duration time.Duration
	}{
		{"90d", 90 * 24 * time.Hour}, {"1y", 365 * 24 * time.Hour}, {"all", 0},
	} {
		t.Run(tc.key, func(t *testing.T) {
			repo := &fakeRuntimeFactsRepository{}
			recorder := httptest.NewRecorder()
			handlers.MonitoringInstanceRuntimeFacts(repo).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/monitoring-instances/mi_001/runtime-facts?window="+tc.key, nil))
			if recorder.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", recorder.Code, recorder.Body.String())
			}
			got := repo.getMonitoringInstanceRuntimeFactsWindow
			if got.Key != tc.key || got.BucketCount <= 0 {
				t.Fatalf("window = %#v", got)
			}
			if tc.key == "all" {
				if got.StartedAt.Year() != 1 {
					t.Fatalf("all start = %s", got.StartedAt)
				}
			} else if got.EndedAt.Sub(got.StartedAt) != tc.duration {
				t.Fatalf("duration = %s", got.EndedAt.Sub(got.StartedAt))
			}
		})
	}
}

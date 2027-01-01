package handlers

import (
	"slices"
	"time"

	"houfeng/internal/center/runtimefacts"
	"houfeng/internal/center/telemetry"
)

// The chart already carries all selected observations and real gap markers.
// Only host statistics are combined. Heartbeat boundaries remain per bucket.
type runtimeDetail struct {
	MonitoringInstanceID string                            `json:"monitoring_instance_id"`
	ReadAt               time.Time                         `json:"read_at"`
	Window               runtimefacts.RuntimeWindowSummary `json:"window"`
	LatestHostSample     *runtimefacts.HostSample          `json:"latest_host_sample"`
	HostMetricPoints     []runtimefacts.HostMetricPoint    `json:"host_metric_points"`
	HistoryWindows       []detailArchive                   `json:"history_windows"`
	HeartbeatHistory     []detailHeartbeat                 `json:"heartbeat_history"`
}

type detailHeartbeat struct {
	Kind        string    `json:"kind"`
	BucketAt    time.Time `json:"bucket_at"`
	SpanSeconds int       `json:"span_seconds"`
	Approximate bool      `json:"approximate,omitempty"`
	Payload     struct {
		N, Backfilled, Maintenance       int64
		First, Last, LiveFirst, LiveLast time.Time
		Gaps, MaxGapMS                   int64
		Partial                          bool
	} `json:"payload"`
}

type detailArchive struct {
	Kind        string               `json:"kind"`
	BucketAt    time.Time            `json:"bucket_at"`
	SpanSeconds int                  `json:"span_seconds"`
	SourceSpans []int                `json:"source_spans"`
	Approximate bool                 `json:"approximate,omitempty"`
	Payload     detailArchivePayload `json:"payload"`
}

type detailArchivePayload struct {
	N, Backfilled, Maintenance int64
	First, Last                time.Time
	Gaps, MaxGapMS             int64
	Stats                      map[string]telemetry.Stat
	Points, Events             []detailSnapshot
	NetworkScope               string
	Partial                    bool
}

type detailSnapshot struct {
	At           time.Time
	PointIndex   *int               `json:",omitempty"`
	Values       map[string]float64 `json:",omitempty"`
	Backfilled   bool               `json:",omitempty"`
	Maintenance  bool               `json:",omitempty"`
	Event        bool               `json:",omitempty"`
	NetworkScope string             `json:",omitempty"`
}

func projectRuntimeDetail(f runtimefacts.MonitoringInstanceRuntimeFacts) runtimeDetail {
	d := runtimeDetail{
		MonitoringInstanceID: f.MonitoringInstanceID, ReadAt: f.ReadAt, Window: f.Window,
		LatestHostSample: f.LatestHostSample, HostMetricPoints: f.HostMetricPoints,
		HistoryWindows: []detailArchive{}, HeartbeatHistory: make([]detailHeartbeat, len(f.HeartbeatHistory)),
	}
	for i, w := range f.HeartbeatHistory {
		h := &d.HeartbeatHistory[i]
		h.Kind, h.BucketAt, h.SpanSeconds, h.Approximate = w.Kind, w.BucketAt, w.SpanSeconds, w.Approximate
		p := &w.Payload
		h.Payload.N, h.Payload.Backfilled, h.Payload.Maintenance = p.N, p.Backfilled, p.Maintenance
		h.Payload.First, h.Payload.Last = p.First, p.Last
		h.Payload.LiveFirst, h.Payload.LiveLast = p.LiveFirst, p.LiveLast
		h.Payload.Gaps, h.Payload.MaxGapMS, h.Payload.Partial = p.Gaps, p.MaxGapMS, p.Partial
	}
	if len(f.HistoryWindows) == 0 {
		return d
	}
	indexes := make(map[time.Time]int)
	for i, p := range f.HostMetricPoints {
		if p.PrecisionSeconds > 0 {
			indexes[p.ObservedAt.UTC()] = i
		}
	}
	archive := detailArchive{Kind: "host", BucketAt: f.Window.StartedAt}
	a := &archive.Payload
	a.Stats = make(map[string]telemetry.Stat)
	for _, w := range f.HistoryWindows {
		p := w.Payload
		archive.Approximate = archive.Approximate || w.Approximate
		archive.SpanSeconds = max(archive.SpanSeconds, w.SpanSeconds)
		if !slices.Contains(archive.SourceSpans, w.SpanSeconds) {
			archive.SourceSpans = append(archive.SourceSpans, w.SpanSeconds)
		}
		a.Partial = a.Partial || p.Partial
		a.N += p.N
		a.Backfilled += p.Backfilled
		a.Maintenance += p.Maintenance
		a.Gaps += p.Gaps
		a.MaxGapMS = max(a.MaxGapMS, p.MaxGapMS)
		if !p.First.IsZero() && (a.First.IsZero() || p.First.Before(a.First)) {
			a.First = p.First
		}
		if p.Last.After(a.Last) {
			a.Last = p.Last
		}
		if a.NetworkScope == "" {
			a.NetworkScope = p.NetworkScope
		} else if p.NetworkScope != "" && a.NetworkScope != p.NetworkScope {
			a.NetworkScope = "mixed"
		}
		// Match archiveStats: the first display bucket wins equal extrema.
		for key, stat := range p.Stats {
			if stat.N <= 0 {
				continue
			}
			total := a.Stats[key]
			if total.N == 0 || stat.Min < total.Min {
				total.Min, total.MinAt = stat.Min, stat.MinAt
			}
			if total.N == 0 || stat.Max > total.Max {
				total.Max, total.MaxAt = stat.Max, stat.MaxAt
			}
			total.N += stat.N
			total.Backfilled += stat.Backfilled
			total.Maintenance += stat.Maintenance
			total.Sum += stat.Sum
			if stat.CoveredSeconds > 0 {
				total.CoveredSeconds += stat.CoveredSeconds
				total.EstimatedBytes += stat.EstimatedBytes
			}
			a.Stats[key] = total
		}
		// Same encounter order as addRuntimeHistory's stable point selection.
		for _, s := range p.Points {
			a.Points = append(a.Points, projectDetailSnapshot(s, indexes, f.HostMetricPoints))
		}
		for _, s := range p.Events {
			a.Events = append(a.Events, projectDetailSnapshot(s, indexes, f.HostMetricPoints))
		}
	}
	if a.NetworkScope == "mixed" {
		delete(a.Stats, "net_in_bytes_per_sec")
		delete(a.Stats, "net_out_bytes_per_sec")
	}
	d.HistoryWindows = []detailArchive{archive}
	return d
}

func projectDetailSnapshot(s telemetry.Sample, indexes map[time.Time]int, points []runtimefacts.HostMetricPoint) detailSnapshot {
	d := detailSnapshot{At: s.At, Backfilled: s.Backfilled, Maintenance: s.Maintenance, Event: s.Event, NetworkScope: s.NetworkScope}
	key := s.At.UTC()
	i, ok := indexes[key]
	if !ok {
		// Other observations at the same instant may carry different values.
		d.Values = s.Values
		return d
	}
	delete(indexes, key)
	d.PointIndex = &i
	p := &points[i]
	for name, value := range s.Values {
		switch name {
		case "cpu_usage_pct", "mem_used_pct", "disk_used_pct", "inode_used_pct", "load_1", "load_5", "load_15", "cpu_iowait_pct", "swap_used_pct", "disk_busy_pct", "disk_read_bytes_per_sec", "disk_write_bytes_per_sec",
			"disk_await_ms", "disk_queue_depth", "io_psi_some_pct", "io_psi_full_pct":
			continue
		case "net_in_bytes_per_sec", "net_out_bytes_per_sec":
			// Mixed scopes intentionally omit the rate from the curve only.
			if p.NetInBytesPerSec != nil || p.NetOutBytesPerSec != nil {
				continue
			}
		}
		if d.Values == nil {
			d.Values = make(map[string]float64)
		}
		d.Values[name] = value
	}
	return d
}

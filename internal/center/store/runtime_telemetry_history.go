package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"time"

	"houfeng/internal/center/runtimefacts"
	"houfeng/internal/center/telemetry"
)

func (r *PostgresRuntimeFactsRepository) earliestRuntimeHistory(ctx context.Context, id string, end time.Time) (time.Time, error) {
	query := `select least((select min(observed_at) from host_samples where monitoring_instance_id=$1 and received_at <= $2),
		(select min(case when is_backfilled then observed_at else received_at end) from monitoring_instance_heartbeats where monitoring_instance_id=$1 and received_at <= $2))`
	if r.hasTelemetryWindows {
		query = `select least((select min(observed_at) from host_samples where monitoring_instance_id=$1 and received_at <= $2),
			(select min(case when is_backfilled then observed_at else received_at end) from monitoring_instance_heartbeats where monitoring_instance_id=$1 and received_at <= $2),
			(select min(bucket_at) from public.telemetry_windows where monitoring_instance_id=$1))`
	}
	var earliest sql.NullTime
	if err := r.db.QueryRow(ctx, query, id, end).Scan(&earliest); err != nil {
		return time.Time{}, fmt.Errorf("query earliest runtime history: %w", err)
	}
	if !earliest.Valid || !earliest.Time.Before(end) {
		return end.Add(-24 * time.Hour), nil
	}
	return earliest.Time.UTC(), nil
}

const runtimeHeartbeatsSQL = `select case when is_backfilled then observed_at else received_at end as at, is_backfilled
	from monitoring_instance_heartbeats
	where monitoring_instance_id=$1 and received_at <= $4
	and (case when is_backfilled then observed_at else received_at end) >= $2
	and (case when is_backfilled then observed_at else received_at end) <= $3
	order by at, id`

func (r *PostgresRuntimeFactsRepository) addHeartbeatHistory(ctx context.Context, id string, request runtimefacts.WindowRequest, readAt time.Time, facts *runtimefacts.MonitoringInstanceRuntimeFacts) error {
	var heartbeat []TelemetryWindow
	if r.hasTelemetryWindows {
		var err error
		heartbeat, err = LoadTelemetryWindows(ctx, r.db, id, "heartbeat", request.StartedAt, request.EndedAt)
		if err != nil {
			return err
		}
	}
	rows, err := r.db.Query(ctx, runtimeHeartbeatsSQL, id, request.StartedAt, request.EndedAt, readAt)
	if err != nil {
		return fmt.Errorf("query heartbeat history: %w", err)
	}
	var samples []telemetry.Sample
	var bucketStart time.Time
	bucketWidth := request.EndedAt.Sub(request.StartedAt) / time.Duration(request.BucketCount)
	rawSpan := 3600
	if bucketWidth < time.Hour {
		rawSpan = max(1, int(bucketWidth.Seconds()))
	}
	flush := func() {
		if len(samples) == 0 {
			return
		}
		heartbeat = append(heartbeat, TelemetryWindow{Kind: "heartbeat", BucketAt: bucketStart, SpanSeconds: rawSpan, Payload: telemetry.Heartbeats(samples), exactRange: true})
		samples = nil
	}
	for rows.Next() {
		var sample telemetry.Sample
		if err := rows.Scan(&sample.At, &sample.Backfilled); err != nil {
			rows.Close()
			return fmt.Errorf("scan heartbeat history: %w", err)
		}
		bucket := sample.At.UTC().Truncate(time.Hour)
		if bucketWidth < time.Hour {
			idx := historyBucket(sample.At, request)
			bucket = request.StartedAt.Add(time.Duration(float64(request.EndedAt.Sub(request.StartedAt)) * float64(idx) / float64(request.BucketCount)))
		}
		if !bucket.Equal(bucketStart) {
			flush()
			bucketStart = bucket
		}
		samples = append(samples, sample)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate heartbeat history: %w", err)
	}
	rows.Close()
	flush()
	facts.HeartbeatHistory = compactHistory(heartbeat, request)
	return nil
}

func (r *PostgresRuntimeFactsRepository) addRuntimeHistory(ctx context.Context, id string, request runtimefacts.WindowRequest, readAt time.Time, facts *runtimefacts.MonitoringInstanceRuntimeFacts) error {
	var host []TelemetryWindow
	if r.hasTelemetryWindows {
		var err error
		host, err = LoadTelemetryWindows(ctx, r.db, id, "host", request.StartedAt, request.EndedAt)
		if err != nil {
			return err
		}
	}
	history := compactHistory(host, request)
	if !request.HostPointsOnly {
		if err := r.addHeartbeatHistory(ctx, id, request, readAt, facts); err != nil {
			return err
		}
		facts.HistoryWindows = history
		for _, w := range host {
			complete := !w.BucketAt.Before(request.StartedAt) && !w.BucketAt.Add(time.Duration(w.SpanSeconds)*time.Second).After(request.EndedAt)
			if complete {
				facts.Window.SampleCount += int(w.Payload.N)
				if !w.Payload.First.IsZero() && (facts.Window.AvailableStartedAt == nil || w.Payload.First.Before(*facts.Window.AvailableStartedAt)) {
					t := w.Payload.First
					facts.Window.AvailableStartedAt = &t
				}
				if !w.Payload.Last.IsZero() && (facts.Window.AvailableEndedAt == nil || w.Payload.Last.After(*facts.Window.AvailableEndedAt)) {
					t := w.Payload.Last
					facts.Window.AvailableEndedAt = &t
				}
			}
		}
	}
	// Existing raw buckets preserve their normal averages. Archived points are
	// actual selected snapshots, never a synthetic combination of extrema.
	occupied := make(map[int]bool)
	var archived []runtimefacts.HostMetricPoint
	for _, w := range history {
		for _, samples := range [][]telemetry.Sample{w.Payload.Points, w.Payload.Events} {
			for _, sample := range samples {
				if sample.At.Before(request.StartedAt) || sample.At.After(request.EndedAt) {
					continue
				}
				occupied[historyBucket(sample.At, request)] = true
				archived = append(archived, archivedHostPoint(sample, w.SpanSeconds, w.Payload.NetworkScope))
			}
		}
	}
	if len(archived) > 0 {
		// Derive gaps from observed coverage before display downsampling.
		// Include overlapping late source windows before deciding where to break.
		var intervals []telemetry.Interval
		for _, source := range host {
			intervals = append(intervals, source.Payload.Intervals()...)
		}
		intervals = telemetry.Coalesce(intervals)
		// A backfill can arrive after the two surrounding observations were
		// archived. Use actual times, never the start of a chart average.
		if len(intervals) > 1 {
			starts, ends := make([]time.Time, 0, len(intervals)-1), make([]time.Time, 0, len(intervals)-1)
			for i := 1; i < len(intervals); i++ {
				starts = append(starts, intervals[i-1].End)
				ends = append(ends, intervals[i].Start)
			}
			rows, err := r.db.Query(ctx, `select h.observed_at from unnest($2::timestamptz[],$3::timestamptz[]) g(lo,hi)
				join host_samples h on h.monitoring_instance_id=$1 and h.observed_at>g.lo and h.observed_at<g.hi
				where h.received_at <= $4 and h.observed_at between $5 and $6`, id, starts, ends, readAt, request.StartedAt, request.EndedAt)
			if err != nil {
				return fmt.Errorf("query uncompressed gap coverage: %w", err)
			}
			for rows.Next() {
				var at time.Time
				if err := rows.Scan(&at); err != nil {
					rows.Close()
					return fmt.Errorf("read uncompressed gap coverage: %w", err)
				}
				intervals = append(intervals, telemetry.Interval{Start: at, End: at})
			}
			if err := rows.Err(); err != nil {
				return fmt.Errorf("iterate uncompressed gap coverage: %w", err)
			}
			intervals = telemetry.Coalesce(intervals)
		}
		for i := 1; i < len(intervals); i++ {
			left, right := intervals[i-1].End, intervals[i].Start
			if left.Before(request.StartedAt) || right.After(request.EndedAt) {
				continue
			}
			mid := left.Add(right.Sub(left) / 2)
			archived = append(archived, runtimefacts.HostMetricPoint{ObservedAt: mid})
		}
		points := facts.HostMetricPoints[:0]
		for _, point := range facts.HostMetricPoints {
			if point.SampleCount == 0 && occupied[historyBucket(point.ObservedAt, request)] {
				continue
			}
			points = append(points, point)
		}
		points = append(points, archived...)
		sort.SliceStable(points, func(i, j int) bool { return points[i].ObservedAt.Before(points[j].ObservedAt) })
		// A protected event may coincide with one of the eight representative
		// snapshots. Draw it once and retain its independent event metadata.
		unique := points[:0]
		for _, point := range points {
			if n := len(unique); n > 0 && point.PrecisionSeconds > 0 && unique[n-1].PrecisionSeconds > 0 && unique[n-1].ObservedAt.Equal(point.ObservedAt) {
				continue
			}
			unique = append(unique, point)
		}
		facts.HostMetricPoints = unique
	}
	return nil
}

func historyBucket(at time.Time, request runtimefacts.WindowRequest) int {
	index := int(float64(at.Sub(request.StartedAt)) / float64(request.EndedAt.Sub(request.StartedAt)) * float64(request.BucketCount))
	if index < 0 {
		return 0
	}
	if index >= request.BucketCount {
		return request.BucketCount - 1
	}
	return index
}

func compactHistory(windows []TelemetryWindow, request runtimefacts.WindowRequest) []runtimefacts.HistoryWindow {
	groups := make(map[int]runtimefacts.HistoryWindow)
	partialPoints := make(map[int][]telemetry.Sample)
	partialEvents := make(map[int][]telemetry.Sample)
	partial := make(map[int]bool)
	for _, w := range windows {
		payload := w.Payload
		if !w.exactRange && (w.BucketAt.Before(request.StartedAt) || w.BucketAt.Add(time.Duration(w.SpanSeconds)*time.Second).After(request.EndedAt)) {
			// Aggregates cannot be split at a request boundary. Retain only
			// selected real points and explicitly mark incomplete coverage.
			points := make([]telemetry.Sample, 0, len(payload.Points))
			for _, p := range payload.Points {
				if !p.At.Before(request.StartedAt) && !p.At.After(request.EndedAt) {
					points = append(points, p)
				}
			}
			events := make([]telemetry.Sample, 0, len(payload.Events))
			for _, p := range payload.Events {
				if !p.At.Before(request.StartedAt) && !p.At.After(request.EndedAt) {
					events = append(events, p)
				}
			}
			payload = telemetry.Window{Points: points, Events: events, Partial: true}
		}
		at := w.BucketAt
		if at.Before(request.StartedAt) {
			at = request.StartedAt
		}
		idx := historyBucket(at, request)
		approximate := !w.Payload.First.IsZero() && !w.Payload.Last.IsZero() && (historyBucket(w.Payload.First, request) != idx || historyBucket(w.Payload.Last, request) != idx)
		if payload.N == 0 && payload.Partial {
			partial[idx] = true
			partialPoints[idx] = append(partialPoints[idx], payload.Points...)
			partialEvents[idx] = append(partialEvents[idx], payload.Events...)
			payload = telemetry.Window{}
		}
		g, ok := groups[idx]
		if !ok {
			g = runtimefacts.HistoryWindow{Kind: w.Kind, BucketAt: request.StartedAt.Add(time.Duration(float64(request.EndedAt.Sub(request.StartedAt)) * float64(idx) / float64(request.BucketCount))), SpanSeconds: w.SpanSeconds, Approximate: approximate, Payload: payload}
		} else {
			g.Payload = telemetry.Merge(g.Payload, payload)
			g.Approximate = g.Approximate || approximate
			if w.SpanSeconds > g.SpanSeconds {
				g.SpanSeconds = w.SpanSeconds
			}
		}
		groups[idx] = g
	}
	indexes := make([]int, 0, len(groups))
	for i := range groups {
		indexes = append(indexes, i)
	}
	sort.Ints(indexes)
	result := make([]runtimefacts.HistoryWindow, 0, len(groups))
	for _, i := range indexes {
		g := groups[i]
		if partial[i] {
			g.Payload.Partial = true
			points := append(append([]telemetry.Sample(nil), g.Payload.Points...), partialPoints[i]...)
			sort.SliceStable(points, func(a, b int) bool { return points[a].At.Before(points[b].At) })
			g.Payload.Points = telemetry.Compress(points).Points
			g.Payload.Events = append(g.Payload.Events, partialEvents[i]...)
		}
		result = append(result, g)
	}
	return result
}

func archivedHostPoint(s telemetry.Sample, precision int, scope string) runtimefacts.HostMetricPoint {
	if s.NetworkScope != "" {
		scope = s.NetworkScope
	}
	value := func(key string) *float64 {
		v, ok := s.Values[key]
		if !ok {
			return nil
		}
		return &v
	}
	p := runtimefacts.HostMetricPoint{ObservedAt: s.At, SampleCount: 1, PrecisionSeconds: precision,
		CPUUsagePct: value("cpu_usage_pct"), MemUsedPct: value("mem_used_pct"), DiskUsedPct: value("disk_used_pct"),
		InodeUsedPct: value("inode_used_pct"), Load5: value("load_5"), CPUIOWaitPct: value("cpu_iowait_pct"),
		Load1: value("load_1"), Load15: value("load_15"), SwapUsedPct: value("swap_used_pct"), DiskBusyPct: value("disk_busy_pct"),
		DiskAwaitMS: value("disk_await_ms"), DiskQueueDepth: value("disk_queue_depth"),
		IOPSISomePct: value("io_psi_some_pct"), IOPSIFullPct: value("io_psi_full_pct"),
		DiskReadBytesPerSec: value("disk_read_bytes_per_sec"), DiskWriteBytesPerSec: value("disk_write_bytes_per_sec")}
	if scope != "mixed" {
		p.NetworkRateScope = scope
		p.NetInBytesPerSec = value("net_in_bytes_per_sec")
		p.NetOutBytesPerSec = value("net_out_bytes_per_sec")
	}
	return p
}

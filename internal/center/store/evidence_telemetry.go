package store

import (
	"fmt"
	"slices"
	"sort"
	"time"

	"houfeng/internal/center/evidence"
	"houfeng/internal/center/evidence/adapters"
)

// Archive spans divide these UTC-aligned widths, so no stored statistic is split.
func evidenceWindowPrecision(precision time.Duration) time.Duration {
	switch {
	case precision <= 5*time.Minute:
		return 5 * time.Minute
	case precision <= time.Hour:
		return time.Hour
	default:
		return 24 * time.Hour
	}
}

var evidenceHostUnits = map[string]string{
	"cpu_usage_pct": "percent", "cpu_iowait_pct": "percent", "cpu_steal_pct": "percent",
	"load_1": "load", "load_5": "load", "load_15": "load",
	"mem_used_pct": "percent", "mem_available_bytes": "bytes", "mem_total_bytes": "bytes",
	"swap_used_pct": "percent", "disk_used_pct": "percent", "disk_total_bytes": "bytes",
	"inode_used_pct": "percent", "net_in_bytes_per_sec": "bytes_per_second", "net_out_bytes_per_sec": "bytes_per_second",
	"disk_read_bytes_per_sec": "bytes_per_second", "disk_write_bytes_per_sec": "bytes_per_second",
	"disk_busy_pct": "percent", "uptime_seconds": "seconds",
}

func evidenceRowsFromTelemetry(windows []TelemetryWindow, requested evidence.TimeWindow, precision time.Duration, metrics []string) ([]evidenceMetricRow, error) {
	var rows []evidenceMetricRow
	byKey := make(map[evidenceRowKey]int)
	for _, archived := range windows {
		span := time.Duration(archived.SpanSeconds) * time.Second
		if span != 5*time.Minute && span != time.Hour && span != 24*time.Hour {
			return nil, fmt.Errorf("invalid telemetry evidence span: %d", archived.SpanSeconds)
		}
		end := archived.BucketAt.Add(span)
		if archived.BucketAt.Before(requested.Start) || end.After(requested.End) {
			continue
		}
		start := archived.BucketAt.UTC().Truncate(precision)
		if end.After(start.Add(precision)) {
			return nil, fmt.Errorf("telemetry evidence window crosses bucket")
		}
		payload := archived.Payload
		for _, name := range metrics {
			stat, ok := payload.Stats[name]
			if !ok {
				continue
			}
			scope := payload.NetworkScope
			if (name == "net_in_bytes_per_sec" || name == "net_out_bytes_per_sec") && scope != "legacy" && scope != "uplink" {
				scope = "mixed"
			}
			if stat.N <= 0 || stat.N > payload.N || stat.Maintenance < 0 || stat.Maintenance > stat.N || stat.Backfilled < 0 || stat.Backfilled > stat.N || payload.First.IsZero() || payload.Last.IsZero() || payload.ReceivedAt.IsZero() {
				return nil, fmt.Errorf("invalid telemetry evidence statistics")
			}
			average, minimum, maximum := stat.Sum/float64(stat.N), stat.Min, stat.Max
			row := evidenceMetricRow{
				SeriesKind: "host", BucketStart: start, BucketEnd: start.Add(precision),
				SourceLayer: string(adapters.MonitoringSourceTelemetryWindow), SourceGranularity: int64(span / time.Second),
				SampleCount: stat.N, MaintenanceCount: stat.Maintenance, BackfilledCount: stat.Backfilled,
				Metric: name, Unit: evidenceHostUnits[name], Average: &average, Minimum: &minimum, Maximum: &maximum,
				ObservedStart: payload.First, ObservedEnd: payload.Last, Watermark: payload.ReceivedAt,
				ProducerVersions: []string{payload.AgentVersion}, NetworkScope: scope,
			}
			rows = appendEvidenceRow(rows, byKey, row)
		}
	}
	return rows, nil
}

// Raw and archive rows contain disjoint source samples. Weighted averages are
// exact; percentiles cannot be merged from the archive and remain unavailable.
func combineEvidenceRows(raw, archived []evidenceMetricRow) []evidenceMetricRow {
	byKey := make(map[evidenceRowKey]int, len(raw)+len(archived))
	result := make([]evidenceMetricRow, 0, len(raw)+len(archived))
	for _, group := range [][]evidenceMetricRow{raw, archived} {
		for _, row := range group {
			result = appendEvidenceRow(result, byKey, row)
		}
	}
	filtered := result[:0]
	for _, row := range result {
		if (row.Metric == "net_in_bytes_per_sec" || row.Metric == "net_out_bytes_per_sec") && row.NetworkScope == "mixed" {
			continue
		}
		filtered = append(filtered, row)
	}
	result = filtered
	sort.Slice(result, func(i, j int) bool {
		if !result[i].BucketStart.Equal(result[j].BucketStart) {
			return result[i].BucketStart.Before(result[j].BucketStart)
		}
		return result[i].Metric < result[j].Metric
	})
	return result
}

type evidenceRowKey struct {
	series string
	start  time.Time
	metric string
}

func appendEvidenceRow(rows []evidenceMetricRow, byKey map[evidenceRowKey]int, row evidenceMetricRow) []evidenceMetricRow {
	key := evidenceRowKey{row.SeriesID, row.BucketStart.UTC(), row.Metric}
	index, ok := byKey[key]
	if !ok {
		byKey[key] = len(rows)
		return append(rows, row)
	}
	current := &rows[index]
	if current.NetworkScope != row.NetworkScope {
		current.NetworkScope = "mixed"
	}
	if current.Average != nil && row.Average != nil {
		average := (*current.Average*float64(current.SampleCount) + *row.Average*float64(row.SampleCount)) / float64(current.SampleCount+row.SampleCount)
		current.Average = &average
	} else {
		current.Average = nil
	}
	if current.Minimum == nil || row.Minimum == nil {
		current.Minimum = nil
	} else if *row.Minimum < *current.Minimum {
		current.Minimum = row.Minimum
	}
	if current.Maximum == nil || row.Maximum == nil {
		current.Maximum = nil
	} else if *row.Maximum > *current.Maximum {
		current.Maximum = row.Maximum
	}
	current.P95 = nil
	current.SampleCount += row.SampleCount
	current.MaintenanceCount += row.MaintenanceCount
	current.BackfilledCount += row.BackfilledCount
	if current.SourceLayer != row.SourceLayer {
		current.SourceLayer = string(adapters.MonitoringSourceMixed)
	}
	if row.SourceGranularity > current.SourceGranularity {
		current.SourceGranularity = row.SourceGranularity
	}
	if row.ObservedStart.Before(current.ObservedStart) {
		current.ObservedStart = row.ObservedStart
	}
	if row.ObservedEnd.After(current.ObservedEnd) {
		current.ObservedEnd = row.ObservedEnd
	}
	if row.Watermark.After(current.Watermark) {
		current.Watermark = row.Watermark
	}
	for _, version := range row.ProducerVersions {
		if !slices.Contains(current.ProducerVersions, version) {
			current.ProducerVersions = append(current.ProducerVersions, version)
		}
	}
	return rows
}

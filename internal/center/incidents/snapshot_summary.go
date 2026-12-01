package incidents

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"houfeng/internal/center/runtimefacts"
	"houfeng/internal/contracts/agentapi"
)

// HostTrendSummary retains exactly the evidence needed by the trend evaluator.
type HostTrendSummary struct {
	Head                               *MonitoringInstanceResourceSample
	Count                              int64
	Newest, Oldest                     time.Time
	LoadTotal, IOWaitTotal, StealTotal float64
	CPUUsable                          bool
}

func summarizeHostTrend(samples []MonitoringInstanceResourceSample) HostTrendSummary {
	samples = normalizeMonitoringInstanceResourceSamples(samples)
	var result HostTrendSummary
	if len(samples) == 0 {
		return result
	}
	result.Head = &samples[0]
	result.CPUUsable = true
	for _, sample := range samples {
		if sample.MaintenanceContext || sample.IsBackfilled {
			continue
		}
		if result.Count == 0 {
			result.Newest = sample.ObservedAt
		}
		result.Oldest = sample.ObservedAt
		result.Count++
		result.LoadTotal += sample.NormalizedLoad5
		result.IOWaitTotal += sample.CPUIOWaitPct
		result.StealTotal += sample.CPUStealPct
		if !agentapi.CPURatesUsable(sample.CPURatesValid, sample.CPUUsagePct, sample.CPUIOWaitPct, sample.CPUStealPct) {
			result.CPUUsable = false
		}
	}
	if result.Count == 0 {
		result.CPUUsable = false
	}
	return result
}

const incidentLatestDiskSampleSQL = `
	select observed_at, disk_used_pct, inode_used_pct, maintenance_context, is_backfilled
	from host_samples
	where monitoring_instance_id = $1 and observed_at >= $2
	order by observed_at desc, is_backfilled asc, received_at desc, id desc
	limit 1`

func (r *PostgresSnapshotReader) GetLatestDiskSample(ctx context.Context, monitoringInstanceID string, since time.Time) (*runtimefacts.HostSample, error) {
	var sample runtimefacts.HostSample
	err := r.db.QueryRow(ctx, incidentLatestDiskSampleSQL, monitoringInstanceID, since).Scan(
		&sample.ObservedAt, &sample.DiskUsedPct, &sample.InodeUsedPct, &sample.MaintenanceContext, &sample.IsBackfilled,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query latest disk sample for %q: %w", monitoringInstanceID, err)
	}
	return &sample, nil
}

const incidentHostTrendSummaryPrefixSQL = `
	with samples as materialized (
		select observed_at, received_at, id, is_backfilled, maintenance_context,
			load_5, cpu_usage_pct, cpu_iowait_pct, cpu_steal_pct, cpu_rates_valid
		from host_samples
		where monitoring_instance_id = $1 and observed_at >= $2
	), head as (
		select observed_at, maintenance_context, is_backfilled from samples
		order by observed_at desc, is_backfilled asc, received_at desc, id desc limit 1
	), totals as (
		select count(*) as count, max(observed_at) as newest, min(observed_at) as oldest,
`

const incidentHostTrendSummarySuffixSQL = `
			coalesce(sum(case when coalesce(cpu_rates_valid, true) and cpu_usage_pct >= 0 and cpu_usage_pct <= 100
				and cpu_iowait_pct >= 0 and cpu_iowait_pct <= 100 and cpu_steal_pct >= 0 and cpu_steal_pct <= 100
				then cpu_iowait_pct::float8 else 0::float8 end order by observed_at desc, is_backfilled asc, received_at desc, id desc), 0::float8) as iowait_total,
			coalesce(sum(case when coalesce(cpu_rates_valid, true) and cpu_usage_pct >= 0 and cpu_usage_pct <= 100
				and cpu_iowait_pct >= 0 and cpu_iowait_pct <= 100 and cpu_steal_pct >= 0 and cpu_steal_pct <= 100
				then cpu_steal_pct::float8 else 0::float8 end order by observed_at desc, is_backfilled asc, received_at desc, id desc), 0::float8) as steal_total,
			coalesce(bool_and(coalesce(cpu_rates_valid, true) and cpu_usage_pct >= 0 and cpu_usage_pct <= 100
				and cpu_iowait_pct >= 0 and cpu_iowait_pct <= 100 and cpu_steal_pct >= 0 and cpu_steal_pct <= 100), false) as cpu_usable
		from samples where not maintenance_context and not is_backfilled
	)
	select head.observed_at, head.maintenance_context, head.is_backfilled,
		totals.count, totals.newest, totals.oldest, totals.load_total, totals.iowait_total, totals.steal_total, totals.cpu_usable
	from head cross join totals`

const incidentHostTrendSummarySQL = incidentHostTrendSummaryPrefixSQL +
	`coalesce(sum(load_5::float8 order by observed_at desc, is_backfilled asc, received_at desc, id desc), 0::float8) as load_total,` +
	incidentHostTrendSummarySuffixSQL

// PostgreSQL raises numeric_value_out_of_range for finite float8 overflow,
// whereas Go's ordered float64 additions produce infinities. Fetch just the
// ordered loads on that exceptional path and perform the same Go fold.
const incidentHostTrendSummaryOverflowSQL = incidentHostTrendSummaryPrefixSQL +
	`coalesce(array_agg(load_5::float8 order by observed_at desc, is_backfilled asc, received_at desc, id desc), '{}'::float8[]) as load_total,` +
	incidentHostTrendSummarySuffixSQL

func (r *PostgresSnapshotReader) GetHostTrendSummary(ctx context.Context, monitoringInstanceID string, since time.Time) (HostTrendSummary, error) {
	var result HostTrendSummary
	var head MonitoringInstanceResourceSample
	var newest, oldest *time.Time
	scan := func(query string, load any) error {
		return r.db.QueryRow(ctx, query, monitoringInstanceID, since).Scan(
			&head.ObservedAt, &head.MaintenanceContext, &head.IsBackfilled,
			&result.Count, &newest, &oldest, load, &result.IOWaitTotal, &result.StealTotal, &result.CPUUsable,
		)
	}
	err := scan(incidentHostTrendSummarySQL, &result.LoadTotal)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22003" {
		result = HostTrendSummary{}
		head = MonitoringInstanceResourceSample{}
		newest, oldest = nil, nil
		var loads []float64
		err = scan(incidentHostTrendSummaryOverflowSQL, &loads)
		if err == nil {
			for _, load := range loads {
				result.LoadTotal += load
			}
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return result, fmt.Errorf("query host trend summary for %q: %w", monitoringInstanceID, err)
	}
	result.Head = &head
	if newest != nil {
		result.Newest = *newest
	}
	if oldest != nil {
		result.Oldest = *oldest
	}
	return result, nil
}

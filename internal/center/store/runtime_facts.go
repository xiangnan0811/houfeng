package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/monitoringinstances"
	"houfeng/internal/center/runtimefacts"
	"houfeng/internal/center/targets"
	"houfeng/internal/contracts/agentapi"
)

const runtimeFactsMonitoringInstanceExistsSQL = `
		select 1
		from monitoring_instances
		where monitoring_instance_id = $1`

// Keep the scan shape identical on older profiles. PostgreSQL resolves column
// names at parse time, so a CASE around a missing column would still fail.
const missingHostIO = `null::float8 as disk_await_ms, null::float8 as disk_queue_depth,
	null::float8 as io_psi_some_pct, null::float8 as io_psi_full_pct`

const observedHostIO = `case when hs.disk_await_ms >= 0 and hs.disk_await_ms < 'Infinity'::float8 then hs.disk_await_ms end as disk_await_ms,
	case when hs.disk_queue_depth >= 0 and hs.disk_queue_depth < 'Infinity'::float8 then hs.disk_queue_depth end as disk_queue_depth,
	case when hs.io_psi_some_pct between 0 and 100 then hs.io_psi_some_pct end as io_psi_some_pct,
	case when hs.io_psi_full_pct between 0 and 100 then hs.io_psi_full_pct end as io_psi_full_pct`

const runtimeFactsLatestHostSampleSQL = latestSampleColumns + missingHostIO + latestSampleSource
const latestSampleColumns = `
		select
			hs.monitoring_instance_id,
			hs.observed_at,
			hs.received_at,
			hs.agent_version,
			hs.fingerprint,
			hs.cpu_usage_pct,
			hs.cpu_rates_valid,
			hs.load_1,
			hs.load_5,
			hs.load_15,
			hs.mem_used_pct,
			hs.mem_available_bytes,
			hs.mem_total_bytes,
			hs.swap_used_pct,
			hs.disk_used_pct,
			hs.disk_total_bytes,
			hs.inode_used_pct,
			hs.net_in_bytes_per_sec,
			hs.net_out_bytes_per_sec,
			hs.network_rates_valid,
			hs.cpu_iowait_pct,
			hs.cpu_steal_pct,
			hs.disk_read_bytes_per_sec,
			hs.disk_write_bytes_per_sec,
			hs.disk_busy_pct,
			hs.uptime_seconds,
			hs.maintenance_context,
			hs.is_backfilled,
			hs.sync_batch_id,
			hs.containers, `
const latestSampleSource = `
		from host_samples hs
		join monitoring_instances mi on mi.monitoring_instance_id = hs.monitoring_instance_id
		where hs.monitoring_instance_id = $1
			and coalesce(mi.binding_fingerprint, '') <> ''
			and mi.binding_epoch_started_at is not null
			and hs.fingerprint = mi.binding_fingerprint
			and hs.received_at >= mi.binding_epoch_started_at
			and hs.observed_at <= $2
			and hs.received_at <= $2
		order by hs.observed_at desc, hs.is_backfilled asc, hs.received_at desc, hs.id desc
		limit 1`

const runtimeFactsHostMetricPointsSQL = bucketSampleColumns + missingHostIO + bucketSampleAggregation
const bucketSampleColumns = `
		with bucketed as (
			select
				least(
					floor(extract(epoch from (observed_at - $2::timestamptz)) / $5::double precision)::integer,
					$4 - 1
				) as bucket,
				observed_at,
				cpu_usage_pct,
				cpu_rates_valid,
				mem_used_pct,
				disk_used_pct,
				inode_used_pct,
				load_5,
				cpu_iowait_pct,
				cpu_steal_pct,
				net_in_bytes_per_sec,
				net_out_bytes_per_sec,
				network_rates_valid,
				case when right(agent_version, length($7::text)) = $7 then 'uplink' else 'legacy' end as network_rate_scope,
				load_1,
				load_15,
				swap_used_pct,
				disk_busy_pct,
				disk_read_bytes_per_sec,
				disk_write_bytes_per_sec, `
const bucketSampleAggregation = `
			from host_samples hs
			where monitoring_instance_id = $1
				and observed_at >= $2
				and observed_at <= $3
				and received_at <= $6
		)
		select
			to_timestamp(extract(epoch from $2::timestamptz) + (buckets.bucket::double precision * $5::double precision))::timestamptz as observed_at,
			count(bucketed.bucket)::integer as sample_count,
			avg(bucketed.cpu_usage_pct) filter (
				where bucketed.cpu_rates_valid is not false
					and bucketed.cpu_usage_pct between 0 and 100
					and bucketed.cpu_iowait_pct between 0 and 100
					and bucketed.cpu_steal_pct between 0 and 100
			)::double precision,
			avg(bucketed.mem_used_pct)::double precision,
			avg(bucketed.disk_used_pct)::double precision,
			avg(bucketed.inode_used_pct)::double precision,
			avg(bucketed.load_5)::double precision,
			avg(bucketed.cpu_iowait_pct) filter (
				where bucketed.cpu_rates_valid is not false
					and bucketed.cpu_usage_pct between 0 and 100
					and bucketed.cpu_iowait_pct between 0 and 100
					and bucketed.cpu_steal_pct between 0 and 100
			)::double precision,
			case when count(distinct bucketed.network_rate_scope) filter (where bucketed.network_rates_valid is true) = 1
				then avg(bucketed.net_in_bytes_per_sec) filter (where bucketed.network_rates_valid is true) end::double precision,
			case when count(distinct bucketed.network_rate_scope) filter (where bucketed.network_rates_valid is true) = 1
				then avg(bucketed.net_out_bytes_per_sec) filter (where bucketed.network_rates_valid is true) end::double precision,
			avg(bucketed.load_1)::double precision,
			avg(bucketed.load_15)::double precision,
			avg(bucketed.swap_used_pct)::double precision,
			avg(bucketed.disk_busy_pct)::double precision,
			avg(bucketed.disk_read_bytes_per_sec)::double precision,
			avg(bucketed.disk_write_bytes_per_sec)::double precision,
			case when count(distinct bucketed.network_rate_scope) filter (where bucketed.network_rates_valid is true) = 1
				then min(bucketed.network_rate_scope) filter (where bucketed.network_rates_valid is true) end,
			min(bucketed.observed_at), max(bucketed.observed_at),
			avg(bucketed.disk_await_ms), avg(bucketed.disk_queue_depth),
			avg(bucketed.io_psi_some_pct), avg(bucketed.io_psi_full_pct)
		from generate_series(0, $4 - 1) as buckets(bucket)
		left join bucketed on bucketed.bucket = buckets.bucket
		group by buckets.bucket
		order by buckets.bucket asc`

const runtimeFactsRecentHostSamplesSQL = recentSampleColumns + missingHostIO + recentSampleSource
const recentSampleColumns = `
		select
			monitoring_instance_id,
			observed_at,
			received_at,
			agent_version,
			fingerprint,
			cpu_usage_pct,
			cpu_rates_valid,
			load_1,
			load_5,
			load_15,
			mem_used_pct,
			mem_available_bytes,
			mem_total_bytes,
			swap_used_pct,
			disk_used_pct,
			disk_total_bytes,
			inode_used_pct,
			net_in_bytes_per_sec,
			net_out_bytes_per_sec,
			network_rates_valid,
			cpu_iowait_pct,
			cpu_steal_pct,
			disk_read_bytes_per_sec,
			disk_write_bytes_per_sec,
			disk_busy_pct,
			uptime_seconds,
			maintenance_context,
			is_backfilled,
			sync_batch_id,
			containers, `
const recentSampleSource = `
		from host_samples hs
		where monitoring_instance_id = $1
			and observed_at >= $2
			and observed_at <= $3
			and received_at <= $4
		order by observed_at asc, is_backfilled asc, received_at asc, id asc`

const runtimeFactsTargetExistsSQL = `
		select 1
		from targets
		where target_id = $1`

const runtimeFactsLatestProbeObservationsSQL = `
		select
			latest.monitoring_instance_id,
			latest.target_id,
			latest.probe_item_id,
			latest.probe_kind,
			latest.observed_at,
			latest.received_at,
			latest.agent_version,
			latest.fingerprint,
			latest.result_kind,
			latest.latency_ms,
			latest.http_status,
			latest.tls_expiry_days,
			latest.error_code,
			latest.error_summary,
			latest.maintenance_context,
			latest.is_backfilled,
			latest.sync_batch_id
		from (
			select distinct on (po.probe_item_id, po.monitoring_instance_id)
				po.monitoring_instance_id,
				po.target_id,
				po.probe_item_id,
				pi.probe_kind,
				po.observed_at,
				po.received_at,
				po.agent_version,
				po.fingerprint,
				po.result_kind,
				po.latency_ms,
				po.http_status,
				po.tls_expiry_days,
				coalesce(po.error_code, '') as error_code,
				coalesce(po.error_summary, '') as error_summary,
				po.maintenance_context,
				po.is_backfilled,
				po.sync_batch_id,
				po.id
			from probe_observations po
			join probe_items pi on pi.probe_item_id = po.probe_item_id
			where po.target_id = $1
			order by po.probe_item_id, po.monitoring_instance_id, po.observed_at desc, po.is_backfilled asc, po.received_at desc, po.id desc
		) latest
		order by latest.observed_at desc, latest.is_backfilled asc, latest.received_at desc, latest.id desc`

const runtimeFactsRecentProbeObservationsSQL = `
		select
			po.monitoring_instance_id,
			po.target_id,
			po.probe_item_id,
			pi.probe_kind,
			po.observed_at,
			po.received_at,
			po.agent_version,
			po.fingerprint,
			po.result_kind,
			po.latency_ms,
			po.http_status,
			po.tls_expiry_days,
			coalesce(po.error_code, '') as error_code,
			coalesce(po.error_summary, '') as error_summary,
			po.maintenance_context,
			po.is_backfilled,
			po.sync_batch_id
		from probe_observations po
		join probe_items pi on pi.probe_item_id = po.probe_item_id
		where po.target_id = $1
			and po.observed_at >= $2
		order by po.observed_at desc, po.is_backfilled asc, po.received_at desc, po.id desc
		limit $3`

type runtimeFactsQueryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

type PostgresRuntimeFactsRepository struct {
	db                  runtimeFactsQueryer
	readHistory         bool
	hasTelemetryWindows bool
	hasHostIO           bool
}

func NewPostgresRuntimeFactsRepository(db *pgxpool.Pool) *PostgresRuntimeFactsRepository {
	return &PostgresRuntimeFactsRepository{db: db}
}

var _ runtimefacts.Repository = (*PostgresRuntimeFactsRepository)(nil)

func (r *PostgresRuntimeFactsRepository) GetMonitoringInstanceRuntimeFacts(ctx context.Context, monitoringInstanceID string, window runtimefacts.WindowRequest) (runtimefacts.MonitoringInstanceRuntimeFacts, error) {
	if pool, ok := r.db.(*pgxpool.Pool); ok {
		tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			return runtimefacts.MonitoringInstanceRuntimeFacts{}, fmt.Errorf("begin runtime history snapshot: %w", err)
		}
		defer tx.Rollback(ctx)
		hasWindows, hasHostIO, err := telemetryCapabilities(ctx, tx)
		if err != nil {
			return runtimefacts.MonitoringInstanceRuntimeFacts{}, fmt.Errorf("detect telemetry history: %w", err)
		}
		snapshot := &PostgresRuntimeFactsRepository{db: tx, readHistory: true, hasTelemetryWindows: hasWindows, hasHostIO: hasHostIO}
		facts, err := snapshot.getMonitoringInstanceRuntimeFacts(ctx, monitoringInstanceID, window)
		if err != nil {
			return runtimefacts.MonitoringInstanceRuntimeFacts{}, err
		}
		if err := tx.Commit(ctx); err != nil {
			return runtimefacts.MonitoringInstanceRuntimeFacts{}, fmt.Errorf("commit runtime history snapshot: %w", err)
		}
		return facts, nil
	}
	return r.getMonitoringInstanceRuntimeFacts(ctx, monitoringInstanceID, window)
}

func (r *PostgresRuntimeFactsRepository) getMonitoringInstanceRuntimeFacts(ctx context.Context, monitoringInstanceID string, window runtimefacts.WindowRequest) (runtimefacts.MonitoringInstanceRuntimeFacts, error) {
	if window.Key == "all" {
		start, err := r.earliestRuntimeHistory(ctx, monitoringInstanceID, window.EndedAt)
		if err != nil {
			return runtimefacts.MonitoringInstanceRuntimeFacts{}, err
		}
		window.StartedAt = start
	}
	// pgx encodes timestamptz at microsecond precision. Use those same bounds
	// for the returned window, SQL predicates, and bucket width.
	window.StartedAt = window.StartedAt.Truncate(time.Microsecond)
	window.EndedAt = window.EndedAt.Truncate(time.Microsecond)
	if window.BucketCount <= 0 || !window.EndedAt.After(window.StartedAt) {
		return runtimefacts.MonitoringInstanceRuntimeFacts{}, fmt.Errorf("invalid monitoring runtime window %q", window.Key)
	}
	readAt := time.Now().UTC()

	var exists int
	if err := r.db.QueryRow(ctx, runtimeFactsMonitoringInstanceExistsSQL, monitoringInstanceID).Scan(&exists); errors.Is(err, pgx.ErrNoRows) {
		return runtimefacts.MonitoringInstanceRuntimeFacts{}, monitoringinstances.ErrMonitoringInstanceNotFound
	} else if err != nil {
		return runtimefacts.MonitoringInstanceRuntimeFacts{}, fmt.Errorf("query monitoring instance %q existence: %w", monitoringInstanceID, err)
	}

	facts := runtimefacts.MonitoringInstanceRuntimeFacts{
		MonitoringInstanceID: monitoringInstanceID,
		ReadAt:               readAt,
		Window: runtimefacts.RuntimeWindowSummary{
			Key:         window.Key,
			StartedAt:   window.StartedAt,
			EndedAt:     window.EndedAt,
			BucketCount: window.BucketCount,
		},
		HostMetricPoints:  make([]runtimefacts.HostMetricPoint, 0, window.BucketCount),
		RecentHostSamples: make([]runtimefacts.HostSample, 0),
	}
	latestSQL, recentSQL, bucketSQL := runtimeFactsLatestHostSampleSQL, runtimeFactsRecentHostSamplesSQL, runtimeFactsHostMetricPointsSQL
	if r.hasHostIO {
		latestSQL = latestSampleColumns + observedHostIO + latestSampleSource
		recentSQL = recentSampleColumns + observedHostIO + recentSampleSource
		bucketSQL = bucketSampleColumns + observedHostIO + bucketSampleAggregation
	}
	if !window.HostPointsOnly {
		var latest runtimefacts.HostSample
		if err := scanHostSample(r.db.QueryRow(ctx, latestSQL, monitoringInstanceID, readAt), &latest); errors.Is(err, pgx.ErrNoRows) {
		} else if err != nil {
			return runtimefacts.MonitoringInstanceRuntimeFacts{}, fmt.Errorf("query latest host sample for monitoring instance %q: %w", monitoringInstanceID, err)
		} else {
			facts.LatestHostSample = &latest
		}
	}

	bucketSeconds := window.EndedAt.Sub(window.StartedAt).Seconds() / float64(window.BucketCount)
	rows, err := r.db.Query(ctx, bucketSQL, monitoringInstanceID, window.StartedAt, window.EndedAt, window.BucketCount, bucketSeconds, readAt, agentapi.HostNetworkUplinkVersionSuffix)
	if err != nil {
		return runtimefacts.MonitoringInstanceRuntimeFacts{}, fmt.Errorf("query host metric points for monitoring instance %q: %w", monitoringInstanceID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var point runtimefacts.HostMetricPoint
		if err := scanHostMetricPoint(rows, &point, &facts.Window); err != nil {
			return runtimefacts.MonitoringInstanceRuntimeFacts{}, fmt.Errorf("scan host metric point for monitoring instance %q: %w", monitoringInstanceID, err)
		}
		facts.HostMetricPoints = append(facts.HostMetricPoints, point)
	}
	if err := rows.Err(); err != nil {
		return runtimefacts.MonitoringInstanceRuntimeFacts{}, fmt.Errorf("iterate host metric points for monitoring instance %q: %w", monitoringInstanceID, err)
	}

	if window.Key == "realtime" {
		recentRows, err := r.db.Query(ctx, recentSQL, monitoringInstanceID, window.StartedAt, window.EndedAt, readAt)
		if err != nil {
			return runtimefacts.MonitoringInstanceRuntimeFacts{}, fmt.Errorf("query recent host samples for monitoring instance %q: %w", monitoringInstanceID, err)
		}
		defer recentRows.Close()
		for recentRows.Next() {
			var sample runtimefacts.HostSample
			if err := scanHostSample(recentRows, &sample); err != nil {
				return runtimefacts.MonitoringInstanceRuntimeFacts{}, fmt.Errorf("scan recent host sample for monitoring instance %q: %w", monitoringInstanceID, err)
			}
			facts.RecentHostSamples = append(facts.RecentHostSamples, sample)
		}
		if err := recentRows.Err(); err != nil {
			return runtimefacts.MonitoringInstanceRuntimeFacts{}, fmt.Errorf("iterate recent host samples for monitoring instance %q: %w", monitoringInstanceID, err)
		}
	}

	if r.readHistory {
		if err := r.addRuntimeHistory(ctx, monitoringInstanceID, window, readAt, &facts); err != nil {
			return runtimefacts.MonitoringInstanceRuntimeFacts{}, err
		}
	}
	return facts, nil
}

func (r *PostgresRuntimeFactsRepository) GetTargetRuntimeFacts(ctx context.Context, targetID string, since time.Time, limit int) (runtimefacts.TargetRuntimeFacts, error) {
	var exists int
	if err := r.db.QueryRow(ctx, runtimeFactsTargetExistsSQL, targetID).Scan(&exists); errors.Is(err, pgx.ErrNoRows) {
		return runtimefacts.TargetRuntimeFacts{}, targets.ErrTargetNotFound
	} else if err != nil {
		return runtimefacts.TargetRuntimeFacts{}, fmt.Errorf("query target %q existence: %w", targetID, err)
	}

	facts := runtimefacts.TargetRuntimeFacts{
		TargetID:                targetID,
		LatestProbeObservations: make([]runtimefacts.ProbeObservation, 0),
		RecentProbeObservations: make([]runtimefacts.ProbeObservation, 0),
	}

	latestRows, err := r.db.Query(ctx, runtimeFactsLatestProbeObservationsSQL, targetID)
	if err != nil {
		return runtimefacts.TargetRuntimeFacts{}, fmt.Errorf("query latest probe observations for target %q: %w", targetID, err)
	}
	defer latestRows.Close()
	for latestRows.Next() {
		var observation runtimefacts.ProbeObservation
		if err := scanProbeObservation(latestRows, &observation); err != nil {
			return runtimefacts.TargetRuntimeFacts{}, fmt.Errorf("scan latest probe observation for target %q: %w", targetID, err)
		}
		facts.LatestProbeObservations = append(facts.LatestProbeObservations, observation)
	}
	if err := latestRows.Err(); err != nil {
		return runtimefacts.TargetRuntimeFacts{}, fmt.Errorf("iterate latest probe observations for target %q: %w", targetID, err)
	}

	recentRows, err := r.db.Query(ctx, runtimeFactsRecentProbeObservationsSQL, targetID, since, limit)
	if err != nil {
		return runtimefacts.TargetRuntimeFacts{}, fmt.Errorf("query recent probe observations for target %q: %w", targetID, err)
	}
	defer recentRows.Close()
	for recentRows.Next() {
		var observation runtimefacts.ProbeObservation
		if err := scanProbeObservation(recentRows, &observation); err != nil {
			return runtimefacts.TargetRuntimeFacts{}, fmt.Errorf("scan recent probe observation for target %q: %w", targetID, err)
		}
		facts.RecentProbeObservations = append(facts.RecentProbeObservations, observation)
	}
	if err := recentRows.Err(); err != nil {
		return runtimefacts.TargetRuntimeFacts{}, fmt.Errorf("iterate recent probe observations for target %q: %w", targetID, err)
	}

	return facts, nil
}

type runtimeFactsScanner interface {
	Scan(...any) error
}

func scanHostMetricPoint(scanner runtimeFactsScanner, point *runtimefacts.HostMetricPoint, summary *runtimefacts.RuntimeWindowSummary) error {
	var (
		first, last          sql.NullTime
		cpuUsagePct          sql.NullFloat64
		memUsedPct           sql.NullFloat64
		diskUsedPct          sql.NullFloat64
		inodeUsedPct         sql.NullFloat64
		load5                sql.NullFloat64
		cpuIOWaitPct         sql.NullFloat64
		netInBytesPerSec     sql.NullFloat64
		netOutBytesPerSec    sql.NullFloat64
		load1                sql.NullFloat64
		load15               sql.NullFloat64
		swapUsedPct          sql.NullFloat64
		diskBusyPct          sql.NullFloat64
		diskReadBytesPerSec  sql.NullFloat64
		diskWriteBytesPerSec sql.NullFloat64
		networkRateScope     sql.NullString
	)
	if err := scanner.Scan(
		&point.ObservedAt,
		&point.SampleCount,
		&cpuUsagePct,
		&memUsedPct,
		&diskUsedPct,
		&inodeUsedPct,
		&load5,
		&cpuIOWaitPct,
		&netInBytesPerSec,
		&netOutBytesPerSec,
		&load1,
		&load15,
		&swapUsedPct,
		&diskBusyPct,
		&diskReadBytesPerSec,
		&diskWriteBytesPerSec,
		&networkRateScope,
		&first, &last,
		&point.DiskAwaitMS, &point.DiskQueueDepth, &point.IOPSISomePct, &point.IOPSIFullPct,
	); err != nil {
		return err
	}
	// Buckets arrive in order. Only actual observations establish coverage.
	if first.Valid {
		if summary.AvailableStartedAt == nil {
			summary.AvailableStartedAt = new(first.Time.UTC())
			summary.AvailableEndedAt = new(time.Time)
		}
		*summary.AvailableEndedAt = last.Time.UTC()
		summary.SampleCount += point.SampleCount
	}
	point.CPUUsagePct = nullableFloat64Ptr(cpuUsagePct)
	point.MemUsedPct = nullableFloat64Ptr(memUsedPct)
	point.DiskUsedPct = nullableFloat64Ptr(diskUsedPct)
	point.InodeUsedPct = nullableFloat64Ptr(inodeUsedPct)
	point.Load5 = nullableFloat64Ptr(load5)
	point.CPUIOWaitPct = nullableFloat64Ptr(cpuIOWaitPct)
	point.NetInBytesPerSec = nullableFloat64Ptr(netInBytesPerSec)
	point.NetOutBytesPerSec = nullableFloat64Ptr(netOutBytesPerSec)
	if networkRateScope.Valid {
		point.NetworkRateScope = networkRateScope.String
	}
	point.Load1 = nullableFloat64Ptr(load1)
	point.Load15 = nullableFloat64Ptr(load15)
	point.SwapUsedPct = nullableFloat64Ptr(swapUsedPct)
	point.DiskBusyPct = nullableFloat64Ptr(diskBusyPct)
	point.DiskReadBytesPerSec = nullableFloat64Ptr(diskReadBytesPerSec)
	point.DiskWriteBytesPerSec = nullableFloat64Ptr(diskWriteBytesPerSec)
	return nil
}

func nullableFloat64Ptr(value sql.NullFloat64) *float64 {
	if !value.Valid {
		return nil
	}
	result := value.Float64
	return &result
}

func scanHostSample(scanner runtimeFactsScanner, sample *runtimefacts.HostSample) error {
	var (
		cpuRatesValid     sql.NullBool
		networkRatesValid sql.NullBool
		containersJSON    []byte
	)
	if err := scanner.Scan(
		&sample.MonitoringInstanceID,
		&sample.ObservedAt,
		&sample.ReceivedAt,
		&sample.AgentVersion,
		&sample.Fingerprint,
		&sample.CPUUsagePct,
		&cpuRatesValid,
		&sample.Load1,
		&sample.Load5,
		&sample.Load15,
		&sample.MemUsedPct,
		&sample.MemAvailableBytes,
		&sample.MemTotalBytes,
		&sample.SwapUsedPct,
		&sample.DiskUsedPct,
		&sample.DiskTotalBytes,
		&sample.InodeUsedPct,
		&sample.NetInBytesPerSec,
		&sample.NetOutBytesPerSec,
		&networkRatesValid,
		&sample.CPUIOWaitPct,
		&sample.CPUStealPct,
		&sample.DiskReadBytesPerSec,
		&sample.DiskWriteBytesPerSec,
		&sample.DiskBusyPct,
		&sample.UptimeSeconds,
		&sample.MaintenanceContext,
		&sample.IsBackfilled,
		&sample.SyncBatchID,
		&containersJSON,
		&sample.DiskAwaitMS, &sample.DiskQueueDepth, &sample.IOPSISomePct, &sample.IOPSIFullPct,
	); err != nil {
		return err
	}
	if cpuRatesValid.Valid {
		value := cpuRatesValid.Bool
		sample.CPURatesValid = &value
	}
	if networkRatesValid.Valid {
		value := networkRatesValid.Bool
		sample.NetworkRatesValid = &value
	}
	if len(containersJSON) > 0 {
		_ = json.Unmarshal(containersJSON, &sample.Containers)
	}
	normalizeHostSampleForJSON(sample)
	return nil
}

func normalizeHostSampleForJSON(sample *runtimefacts.HostSample) {
	if agentapi.CPURatesUsable(sample.CPURatesValid, sample.CPUUsagePct, sample.CPUIOWaitPct, sample.CPUStealPct) {
		return
	}
	sample.CPURatesValid = new(false)
	if math.IsNaN(sample.CPUUsagePct) || math.IsInf(sample.CPUUsagePct, 0) {
		sample.CPUUsagePct = 0
	}
	if math.IsNaN(sample.CPUIOWaitPct) || math.IsInf(sample.CPUIOWaitPct, 0) {
		sample.CPUIOWaitPct = 0
	}
	if math.IsNaN(sample.CPUStealPct) || math.IsInf(sample.CPUStealPct, 0) {
		sample.CPUStealPct = 0
	}
}

func scanProbeObservation(scanner runtimeFactsScanner, observation *runtimefacts.ProbeObservation) error {
	return scanner.Scan(
		&observation.MonitoringInstanceID,
		&observation.TargetID,
		&observation.ProbeItemID,
		&observation.ProbeKind,
		&observation.ObservedAt,
		&observation.ReceivedAt,
		&observation.AgentVersion,
		&observation.Fingerprint,
		&observation.ResultKind,
		&observation.LatencyMS,
		&observation.HTTPStatus,
		&observation.TLSExpiryDays,
		&observation.ErrorCode,
		&observation.ErrorSummary,
		&observation.MaintenanceContext,
		&observation.IsBackfilled,
		&observation.SyncBatchID,
	)
}

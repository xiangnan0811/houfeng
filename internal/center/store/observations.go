package store

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/observations"
	"houfeng/internal/contracts/agentapi"
)

type PostgresObservationRepository struct {
	db *pgxpool.Pool
}

func NewPostgresObservationRepository(db *pgxpool.Pool) *PostgresObservationRepository {
	return &PostgresObservationRepository{db: db}
}

var _ observations.Repository = (*PostgresObservationRepository)(nil)

func (r *PostgresObservationRepository) RecordBatch(ctx context.Context, batch observations.BatchWrite) error {
	if len(batch.HostSamples) == 0 && len(batch.ProbeObservations) == 0 {
		return nil
	}

	tx, err := r.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin observation batch tx: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()
	if err := lockAssetGraphForSync(ctx, tx); err != nil {
		return err
	}
	for _, sample := range batch.HostSamples {
		if err := assertMonitoringSourceWritable(ctx, tx, sample.MonitoringInstanceID); err != nil {
			return err
		}
	}
	for _, observation := range batch.ProbeObservations {
		if err := assertMonitoringSourceWritable(ctx, tx, observation.MonitoringInstanceID); err != nil {
			return err
		}
		if err := assertSourceWritable(ctx, tx, "target", observation.TargetID); err != nil {
			return err
		}
	}

	hostIO, err := hostIOBatchAvailable(ctx, tx, batch)
	if err != nil {
		return err
	}
	if err := recordObservationBatchWithHostIO(ctx, tx, batch, hostIO); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit observation batch tx: %w", err)
	}

	return nil
}

type sqlExec interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

// hostIOBatchAvailable avoids a catalog lookup for ordinary batches. A zero
// reading is present when its pointer is non-nil.
func hostIOBatchAvailable(ctx context.Context, q hostIOSchemaQueryer, batch observations.BatchWrite) (bool, error) {
	for _, sample := range batch.HostSamples {
		if sample.DiskAwaitMS != nil || sample.DiskQueueDepth != nil || sample.IOPSISomePct != nil || sample.IOPSIFullPct != nil {
			return HostIOColumnsAvailable(ctx, q)
		}
	}
	return false, nil
}

func recordObservationBatchWithHostIO(ctx context.Context, exec sqlExec, batch observations.BatchWrite, hostIO bool) error {
	for _, sample := range batch.HostSamples {
		containersJSON, err := marshalContainers(sample.Containers)
		if err != nil {
			return fmt.Errorf("marshal containers for host sample: %w", err)
		}
		columns, values := "", ""
		if hostIO {
			columns = ", disk_await_ms, disk_queue_depth, io_psi_some_pct, io_psi_full_pct"
			values = ", $31, $32, $33, $34"
		}
		args := make([]any, 0, 34)
		args = append(args,
			sample.MonitoringInstanceID,
			sample.ObservedAt,
			sample.ReceivedAt,
			sample.AgentVersion,
			sample.Fingerprint,
			sample.CPUUsagePct,
			normalizeCPURatesValidMarker(sample.CPURatesValid, sample.CPUUsagePct, sample.CPUIOWaitPct, sample.CPUStealPct),
			sample.Load1,
			sample.Load5,
			sample.Load15,
			sample.MemUsedPct,
			sample.MemAvailableBytes,
			sample.MemTotalBytes,
			sample.SwapUsedPct,
			sample.DiskUsedPct,
			sample.DiskTotalBytes,
			sample.InodeUsedPct,
			sample.NetInBytesPerSec,
			sample.NetOutBytesPerSec,
			sample.NetworkRatesValid,
			sample.CPUIOWaitPct,
			sample.CPUStealPct,
			sample.DiskReadBytesPerSec,
			sample.DiskWriteBytesPerSec,
			sample.DiskBusyPct,
			sample.UptimeSeconds,
			sample.MaintenanceContext,
			sample.IsBackfilled,
			sample.SyncBatchID,
			containersJSON,
		)
		if hostIO {
			args = append(args, sample.DiskAwaitMS, sample.DiskQueueDepth, sample.IOPSISomePct, sample.IOPSIFullPct)
		}
		if _, err := exec.Exec(ctx, `
			insert into host_samples (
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
				containers`+columns+`
			) values (
				$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
				$16, $17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30`+values+`
			)`, args...); err != nil {
			return fmt.Errorf("insert host sample: %w", err)
		}
	}

	for _, observation := range batch.ProbeObservations {
		if _, err := exec.Exec(ctx, `
			insert into probe_observations (
				monitoring_instance_id,
				target_id,
				probe_item_id,
				observed_at,
				received_at,
				agent_version,
				fingerprint,
				result_kind,
				latency_ms,
				http_status,
				tls_expiry_days,
				error_code,
				error_summary,
				maintenance_context,
				is_backfilled,
				sync_batch_id
			) values (
				$1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16
			)`,
			observation.MonitoringInstanceID,
			observation.TargetID,
			observation.ProbeItemID,
			observation.ObservedAt,
			observation.ReceivedAt,
			observation.AgentVersion,
			observation.Fingerprint,
			observation.ResultKind,
			derefInt(observation.LatencyMS),
			derefInt(observation.HTTPStatus),
			derefInt(observation.TLSExpiryDays),
			observation.ErrorCode,
			observation.ErrorSummary,
			observation.MaintenanceContext,
			observation.IsBackfilled,
			observation.SyncBatchID,
		); err != nil {
			return fmt.Errorf("insert probe observation: %w", err)
		}
	}

	if err := projectTargetProbeObservations(ctx, exec, batch.ProbeObservations); err != nil {
		return err
	}
	return projectProbeLiveObservations(ctx, exec, batch.ProbeObservations)
}

type targetObservationProjection struct {
	lastSuccessAt time.Time
	hasSuccess    bool
	lastFailureAt time.Time
	hasFailure    bool
}

const projectTargetObservationSQL = `
	update targets
	set last_success_at = case
			when $2::timestamptz is null then last_success_at
			else greatest(coalesce(last_success_at, $2::timestamptz), $2::timestamptz)
		end,
		last_failure_at = case
			when $3::timestamptz is null then last_failure_at
			else greatest(coalesce(last_failure_at, $3::timestamptz), $3::timestamptz)
		end,
		updated_at = greatest(updated_at, now())
	where target_id = $1
	  and (
			($2::timestamptz is not null and (last_success_at is null or last_success_at < $2::timestamptz))
			or ($3::timestamptz is not null and (last_failure_at is null or last_failure_at < $3::timestamptz))
		)`

// projectTargetProbeObservations advances each target's success/failure
// observation timestamps once per batch, in deterministic target ID order.
// Raw observations are append-only and remain independent of this projection.
func projectTargetProbeObservations(ctx context.Context, exec sqlExec, writes []observations.ProbeObservationWrite) error {
	projections := make(map[string]targetObservationProjection)
	for _, observation := range writes {
		if observation.MaintenanceContext || observation.IsBackfilled {
			continue
		}

		projection := projections[observation.TargetID]
		switch observation.ResultKind {
		case agentapi.ProbeResultSuccess:
			if !projection.hasSuccess || observation.ObservedAt.After(projection.lastSuccessAt) {
				projection.lastSuccessAt = observation.ObservedAt
				projection.hasSuccess = true
			}
		case agentapi.ProbeResultFailure:
			if !projection.hasFailure || observation.ObservedAt.After(projection.lastFailureAt) {
				projection.lastFailureAt = observation.ObservedAt
				projection.hasFailure = true
			}
		default:
			continue
		}
		projections[observation.TargetID] = projection
	}

	targetIDs := make([]string, 0, len(projections))
	for targetID := range projections {
		targetIDs = append(targetIDs, targetID)
	}
	sort.Strings(targetIDs)

	for _, targetID := range targetIDs {
		projection := projections[targetID]
		var successAt, failureAt any
		if projection.hasSuccess {
			successAt = projection.lastSuccessAt
		}
		if projection.hasFailure {
			failureAt = projection.lastFailureAt
		}
		if _, err := exec.Exec(ctx, projectTargetObservationSQL, targetID, successAt, failureAt); err != nil {
			return fmt.Errorf("project target observations for %q: %w", targetID, err)
		}
	}
	return nil
}

const projectProbeLiveObservationSQL = `
	update probe_items
	set last_live_observed_at = greatest(coalesce(last_live_observed_at, $3::timestamptz), $3::timestamptz)
	where target_id = $1
	  and probe_item_id = $2
	  and (last_live_observed_at is null or last_live_observed_at < $3::timestamptz)`

type probeLiveObservationKey struct {
	targetID    string
	probeItemID string
}

// projectProbeLiveObservations advances each probe's live observation
// projection once per target/probe pair. The effective timestamp is capped at
// receipt time so an agent clock ahead of the center cannot extend freshness.
// The SQL scope and monotonic predicate keep this projection safe when a
// delayed or concurrent batch arrives after a newer observation.
func projectProbeLiveObservations(ctx context.Context, exec sqlExec, writes []observations.ProbeObservationWrite) error {
	projections := make(map[probeLiveObservationKey]time.Time)
	for _, observation := range writes {
		if observation.MaintenanceContext || observation.IsBackfilled {
			continue
		}
		switch observation.ResultKind {
		case agentapi.ProbeResultSuccess, agentapi.ProbeResultFailure:
		default:
			continue
		}

		effectiveAt := observation.ObservedAt
		if observation.ReceivedAt.Before(effectiveAt) {
			effectiveAt = observation.ReceivedAt
		}
		key := probeLiveObservationKey{
			targetID:    observation.TargetID,
			probeItemID: observation.ProbeItemID,
		}
		if previous, ok := projections[key]; !ok || effectiveAt.After(previous) {
			projections[key] = effectiveAt
		}
	}

	keys := make([]probeLiveObservationKey, 0, len(projections))
	for key := range projections {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].targetID != keys[j].targetID {
			return keys[i].targetID < keys[j].targetID
		}
		return keys[i].probeItemID < keys[j].probeItemID
	})

	for _, key := range keys {
		if _, err := exec.Exec(ctx, projectProbeLiveObservationSQL, key.targetID, key.probeItemID, projections[key]); err != nil {
			return fmt.Errorf("project probe live observation for target %q probe %q: %w", key.targetID, key.probeItemID, err)
		}
	}
	return nil
}

func normalizeCPURatesValidMarker(valid *bool, usage, iowait, steal float64) *bool {
	if agentapi.CPURatesUsable(valid, usage, iowait, steal) {
		return valid
	}
	return new(false)
}
func derefInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

// marshalContainers serializes container info to a JSON byte slice suitable
// for a JSONB column. Returns nil when the result would be null or an empty
// array, so the column stores SQL NULL rather than empty JSON.
func marshalContainers(containers any) ([]byte, error) {
	b, err := json.Marshal(containers)
	if err != nil {
		return nil, err
	}
	if string(b) == "null" || string(b) == "[]" {
		return nil, nil
	}
	return b, nil
}

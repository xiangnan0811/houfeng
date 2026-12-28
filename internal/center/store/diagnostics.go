package store

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ReceiverSnapshot describes the most recently committed receiver observation.
type ReceiverSnapshot struct {
	Status       string     `json:"status"`
	CheckedAt    *time.Time `json:"checked_at"`
	HealthySince *time.Time `json:"healthy_since"`
	LastFault    string     `json:"last_fault"`
	LastFaultAt  *time.Time `json:"last_fault_at"`
}

// DiagnosticSnapshot never performs database I/O. A fault that arrived after the
// committed observation immediately makes the snapshot unhealthy.
func (o *ReceiverHealthObserver) DiagnosticSnapshot() ReceiverSnapshot {
	if o == nil {
		return ReceiverSnapshot{Status: "unknown"}
	}
	o.diagnosticMu.RLock()
	result, observed, generation := o.diagnostic, o.diagnosticProcess, o.diagnosticGeneration
	o.diagnosticMu.RUnlock()
	if result.Status == "" {
		result.Status = "unknown"
	} else if time.Since(observed) > 15*time.Second {
		result.Status = "stale"
		result.HealthySince = nil
	}
	receiverFaultMu.Lock()
	if receiverFaultGeneration.Load() != generation {
		result.Status = "unhealthy"
		result.HealthySince = nil
		result.LastFault = receiverLatestFaultReason
		at := receiverLatestFaultAt
		result.LastFaultAt = &at
	}
	receiverFaultMu.Unlock()
	result.CheckedAt = copyDiagnosticTime(result.CheckedAt)
	result.HealthySince = copyDiagnosticTime(result.HealthySince)
	result.LastFaultAt = copyDiagnosticTime(result.LastFaultAt)
	return result
}

func copyDiagnosticTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	v := *value
	return &v
}

type StorageTableSnapshot struct {
	Name           string     `json:"name"`
	TableBytes     int64      `json:"table_bytes"`
	IndexBytes     int64      `json:"index_bytes"`
	DeadRows       *int64     `json:"dead_rows"`
	LastAutovacuum *time.Time `json:"last_autovacuum"`
}

type StorageHistoryPoint struct {
	At            time.Time `json:"at"`
	DatabaseBytes int64     `json:"database_bytes"`
}

type StorageSnapshot struct {
	SampledAt         *time.Time             `json:"sampled_at"`
	Status            string                 `json:"status"`
	DatabaseBytes     *int64                 `json:"database_bytes"`
	WALBytes          *int64                 `json:"wal_bytes"`
	WALGeneratedBytes *int64                 `json:"wal_generated_bytes"`
	WALStatsResetAt   *time.Time             `json:"wal_stats_reset_at"`
	AttachmentBytes   *int64                 `json:"attachment_bytes"`
	Tables            []StorageTableSnapshot `json:"tables"`
	History           []StorageHistoryPoint  `json:"history"`
	Error             string                 `json:"error"`
}

// DiagnosticSampler owns bounded in-memory samples; it uses the supplied
// runtime pool and never needs additional database privileges.
type DiagnosticSampler struct {
	pool     *pgxpool.Pool
	mu       sync.RWMutex
	snapshot StorageSnapshot
}

func NewDiagnosticSampler(pool *pgxpool.Pool) *DiagnosticSampler {
	return &DiagnosticSampler{pool: pool}
}

func (s *DiagnosticSampler) Snapshot() StorageSnapshot {
	if s == nil {
		return StorageSnapshot{Status: "pending", Tables: []StorageTableSnapshot{}, History: []StorageHistoryPoint{}}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := s.snapshot
	if result.Status == "" {
		result.Status = "pending"
	}
	result.SampledAt = copyDiagnosticTime(result.SampledAt)
	if result.DatabaseBytes != nil {
		v := *result.DatabaseBytes
		result.DatabaseBytes = &v
	}
	if result.WALBytes != nil {
		v := *result.WALBytes
		result.WALBytes = &v
	}
	if result.WALGeneratedBytes != nil {
		v := *result.WALGeneratedBytes
		result.WALGeneratedBytes = &v
	}
	result.WALStatsResetAt = copyDiagnosticTime(result.WALStatsResetAt)
	result.Tables = append([]StorageTableSnapshot{}, result.Tables...)
	for i := range result.Tables {
		result.Tables[i].LastAutovacuum = copyDiagnosticTime(result.Tables[i].LastAutovacuum)
		if result.Tables[i].DeadRows != nil {
			v := *result.Tables[i].DeadRows
			result.Tables[i].DeadRows = &v
		}
	}
	result.History = append([]StorageHistoryPoint{}, result.History...)
	return result
}

// Run samples immediately and then at five-minute intervals. Each next interval
// starts after the preceding sample, so a suspended process never catches up.
func (s *DiagnosticSampler) Run(ctx context.Context) error {
	if s == nil {
		return nil
	}
	for ctx.Err() == nil {
		s.sample(ctx)
		timer := time.NewTimer(5 * time.Minute)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
	return nil
}

// The allowlist names telemetry, replay and event relations. The recursive
// catalog walk accounts for each partition's physical relation once. Table
// size includes TOAST and its index; index size contains the table's indexes.
const diagnosticTablesSQL = `with recursive roots as (
 select c.oid, c.relname::text as name from pg_class c
 join pg_namespace n on n.oid=c.relnamespace
 where n.nspname='public' and c.relname in ('monitoring_instance_heartbeats','host_samples','probe_observations','telemetry_windows','monitoring_instance_host_sample_daily_aggregates','target_probe_daily_aggregates','agent_batch_receipts','agent_replay_states','agent_sync_batches','state_change_events','notification_records') and c.relkind in ('r','p')
), relations as (
 select oid, name from roots
 union all
 select child.inhrelid, relations.name from relations join pg_inherits child on child.inhparent=relations.oid
)
select relations.name, sum(pg_table_size(relations.oid))::bigint,
 sum(pg_indexes_size(relations.oid))::bigint,
 sum(stats.n_dead_tup)::bigint, max(stats.last_autovacuum)
from relations left join pg_stat_all_tables stats on stats.relid=relations.oid
group by relations.name order by relations.name`

func (s *DiagnosticSampler) sample(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	if s.pool == nil {
		s.failed()
		return
	}
	var bytes int64
	if err := s.pool.QueryRow(ctx, `select pg_database_size(current_database())`).Scan(&bytes); err != nil {
		s.failed()
		return
	}
	tables := []StorageTableSnapshot{}
	rows, err := s.pool.Query(ctx, diagnosticTablesSQL)
	if err == nil {
		for rows.Next() {
			var table StorageTableSnapshot
			if err = rows.Scan(&table.Name, &table.TableBytes, &table.IndexBytes, &table.DeadRows, &table.LastAutovacuum); err != nil {
				break
			}
			if table.LastAutovacuum != nil {
				at := table.LastAutovacuum.UTC()
				table.LastAutovacuum = &at
			}
			tables = append(tables, table)
		}
		if err == nil {
			err = rows.Err()
		}
		rows.Close()
	}
	status, errorCode := "ok", ""
	if err != nil {
		status, errorCode = "partial", "table_stats_unavailable"
	}
	// This is cluster-wide cumulative WAL generation, not WAL disk usage.
	// Failure or lack of access leaves these optional values unknown.
	var generated *int64
	var resetAt *time.Time
	if walErr := s.pool.QueryRow(ctx, `select wal_bytes::bigint, stats_reset from pg_catalog.pg_stat_wal`).Scan(&generated, &resetAt); walErr != nil {
		generated, resetAt = nil, nil
	} else if resetAt != nil {
		at := resetAt.UTC()
		resetAt = &at
	}
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.SampledAt = &now
	s.snapshot.DatabaseBytes = &bytes
	s.snapshot.Status = status
	s.snapshot.Error = errorCode
	s.snapshot.WALGeneratedBytes = generated
	s.snapshot.WALStatsResetAt = resetAt
	if err == nil {
		s.snapshot.Tables = tables
	} else {
		s.snapshot.Tables = nil
	}
	s.snapshot.History = append(s.snapshot.History, StorageHistoryPoint{At: now, DatabaseBytes: bytes})
	if len(s.snapshot.History) > 289 {
		s.snapshot.History = append([]StorageHistoryPoint(nil), s.snapshot.History[len(s.snapshot.History)-289:]...)
	}
}

func (s *DiagnosticSampler) failed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snapshot.Status = "unavailable"
	s.snapshot.Error = "database_unavailable"
}

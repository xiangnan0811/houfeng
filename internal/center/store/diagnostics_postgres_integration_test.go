package store

import (
	"context"
	"testing"
	"time"
)

func TestPostgresIntegrationCenterDiagnostics(t *testing.T) {
	ctx := context.Background()
	fixture := newRecordsPostgresFixture(t, ctx)
	pool := fixture.openDirectRuntimePool(t, ctx, "center-diagnostics", 2)
	sampler := NewDiagnosticSampler(pool)
	for i := range 289 {
		sampler.snapshot.History = append(sampler.snapshot.History, StorageHistoryPoint{At: time.Now().UTC().Add(-time.Duration(289-i) * 5 * time.Minute), DatabaseBytes: int64(i)})
	}
	sampler.sample(ctx)
	got := sampler.Snapshot()
	if got.Status != "ok" || got.Error != "" || got.SampledAt == nil || got.DatabaseBytes == nil || *got.DatabaseBytes <= 0 || got.WALBytes != nil || got.AttachmentBytes != nil {
		t.Fatalf("runtime sample: %+v", got)
	}
	if len(got.History) != 289 || got.History[288].DatabaseBytes != *got.DatabaseBytes {
		t.Fatalf("bounded history: %+v", got.History)
	}
	found := map[string]bool{}
	for _, table := range got.Tables {
		if found[table.Name] || table.TableBytes < 0 || table.IndexBytes < 0 {
			t.Fatalf("table stats: %+v", got.Tables)
		}
		found[table.Name] = true
	}
	for _, name := range []string{"monitoring_instance_heartbeats", "host_samples", "probe_observations", "agent_batch_receipts", "agent_replay_states", "state_change_events", "notification_records"} {
		if !found[name] {
			t.Errorf("missing telemetry table %s: %+v", name, got.Tables)
		}
	}
	var generated *int64
	var resetAt *time.Time
	walErr := pool.QueryRow(ctx, `select wal_bytes::bigint, stats_reset from pg_catalog.pg_stat_wal`).Scan(&generated, &resetAt)
	if walErr == nil && generated != nil && (got.WALGeneratedBytes == nil || *got.WALGeneratedBytes > *generated) {
		t.Fatalf("WAL generation sample=%v, current=%v", got.WALGeneratedBytes, generated)
	}
	if walErr == nil && resetAt != nil && (got.WALStatsResetAt == nil || !got.WALStatsResetAt.Equal(*resetAt)) {
		t.Fatalf("WAL reset sample=%v, current=%v", got.WALStatsResetAt, resetAt)
	}
	var tableBytes, indexBytes int64
	if err := pool.QueryRow(ctx, `select pg_table_size('public.state_change_events'), pg_indexes_size('public.state_change_events')`).Scan(&tableBytes, &indexBytes); err != nil {
		t.Fatal(err)
	}
	for _, table := range got.Tables {
		if table.Name == "state_change_events" && (table.TableBytes != tableBytes || table.IndexBytes != indexBytes) {
			t.Fatalf("event sizes=%+v, want %d/%d", table, tableBytes, indexBytes)
		}
	}
	// Returned snapshots cannot mutate the cached history or table values.
	got.History[0].DatabaseBytes = -1
	if sampler.Snapshot().History[0].DatabaseBytes == -1 {
		t.Fatal("snapshot exposed mutable history")
	}
	old := time.Now().UTC().Add(-24 * time.Hour)
	sampler.mu.Lock()
	sampler.snapshot.SampledAt = &old
	sampler.mu.Unlock()
	pool.Close()
	sampler.sample(ctx)
	failed := sampler.Snapshot()
	if failed.Status != "unavailable" || failed.Error != "database_unavailable" || failed.SampledAt == nil || !failed.SampledAt.Equal(old) || failed.DatabaseBytes == nil || *failed.DatabaseBytes != *got.DatabaseBytes || len(failed.History) != 289 {
		t.Fatalf("stale sample was not retained: %+v", failed)
	}
}

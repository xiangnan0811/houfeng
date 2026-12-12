package store

import (
	"context"
	"testing"
	"time"

	"houfeng/internal/center/evidence"
	storemigrate "houfeng/internal/center/store/migrate"
)

func TestPostgresIntegrationRestoredEvidenceIncompleteAndClaimedCertificate(t *testing.T) {
	ctx := context.Background()
	fixture := newRecordPlatformPostgresBaseFixture(t, ctx)
	owner := fixture.openDirectRolePool(t, ctx, fixture.migrator, "evidence-restore-comparison", 1)
	if _, err := storemigrate.ConvergeAppACLCurrent(ctx, owner, fixture.runtime, fixture.admin, fixture.deletionWorker); err != nil {
		t.Fatal(err)
	}
	const recordID = "rec2_0123456789abcdef0123456789abcdef"
	snapshot := storeComparisonResultSnapshot(t)
	now := time.Now().UTC().Truncate(time.Second)
	seedEvidencePayloadAt(t, ctx, fixture, snapshot, now)
	seed, err := fixture.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// pg_restore loads the already-authorized physical rows without invoking
	// online birth and copy writers.
	if _, err := seed.Exec(ctx, `set local session_replication_role=replica`); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Exec(ctx, `insert into public.records(record_id) values($1)`, recordID); err != nil {
		t.Fatal(err)
	}
	if err := insertEvidenceSnapshotRow(ctx, seed, recordID, "evs_restorecomparison", snapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.Exec(ctx, `insert into public.evidence_copy_lineage(snapshot_id,copied_from_snapshot_id,copy_reason) values('evs_restorecomparison','evs_purgedorigin','explicit comparison copy')`); err != nil {
		t.Fatal(err)
	}
	if err := seed.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	window := evidence.TimeWindow{Start: now.Add(-time.Hour), End: now}
	subject := evidence.ComparisonSubjectRef{Kind: "monitoring_instance", ID: "mi_0123456789abcdef"}
	orphan := comparisonHistoricalSnapshot(t, window, subject, subject)
	seedEvidencePayloadAt(t, ctx, fixture, orphan, now)
	orphanDigest := orphan.Hash()
	tx, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	complete, err := RecoverRestoredEvidence(ctx, tx)
	if err != nil || complete {
		t.Fatalf("unproven comparison = %t, %v", complete, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := fixture.db.QueryRow(ctx, `select exists(select 1 from public.evidence_payloads where payload_digest=$1)`, orphanDigest[:]).Scan(&exists); err != nil || !exists {
		t.Fatalf("incomplete recovery removed orphan: exists=%t error=%v", exists, err)
	}

	// A claimed completion with a wrong digest is corruption, not a legacy import.
	if _, err := fixture.db.Exec(ctx, `insert into public.comparison_result_dependency_index_completions(result_snapshot_id,payload_digest) values('evs_restorecomparison',decode(repeat('ab',32),'hex'))`); err != nil {
		t.Fatal(err)
	}
	tx, err = owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RecoverRestoredEvidence(ctx, tx); err == nil {
		t.Fatal("accepted a contradictory completion")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := fixture.db.QueryRow(ctx, `select exists(select 1 from public.evidence_payloads where payload_digest=$1)`, orphanDigest[:]).Scan(&exists); err != nil || !exists {
		t.Fatalf("failed recovery removed orphan: exists=%t error=%v", exists, err)
	}
}

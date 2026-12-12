package store

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/evidence"
	storemigrate "houfeng/internal/center/store/migrate"
)

func TestPostgresIntegrationRestoredEvidenceOwnerSweepAndRollback(t *testing.T) {
	ctx := context.Background()
	fixture := newRecordPlatformPostgresBaseFixture(t, ctx)
	owner := fixture.openDirectRolePool(t, ctx, fixture.migrator, "evidence-restore-owner", 1)
	if _, err := storemigrate.ConvergeAppACLCurrent(ctx, owner, fixture.runtime, fixture.admin, fixture.deletionWorker); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	window := evidence.TimeWindow{Start: now.Add(-time.Hour), End: now}
	subject := evidence.ComparisonSubjectRef{Kind: "monitoring_instance", ID: "mi_0123456789abcdef"}
	snapshot := comparisonHistoricalSnapshot(t, window, subject, subject)
	seedEvidencePayloadAt(t, ctx, fixture, snapshot, now)
	digest := snapshot.Hash()
	compressed, err := deterministicEvidenceGzip(snapshot.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	version := evidencePayloadVersionDigest(digest, EvidencePayloadEncodingCanonicalJSONGzipV1, snapshot.Size(), uint64(len(compressed)), now)

	tx, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	complete, err := RecoverRestoredEvidence(ctx, tx)
	if err != nil || !complete {
		t.Fatalf("owner recovery = %t, %v", complete, err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var exists bool
	if err := fixture.db.QueryRow(ctx, `select exists(select 1 from public.evidence_payloads where payload_digest=$1)`, digest[:]).Scan(&exists); err != nil || !exists {
		t.Fatalf("rollback payload exists=%t err=%v", exists, err)
	}

	tx, err = owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	complete, err = RecoverRestoredEvidence(ctx, tx)
	if err != nil || !complete {
		t.Fatalf("owner recovery = %t, %v", complete, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var receipt []byte
	var deleted time.Time
	if err := fixture.db.QueryRow(ctx, `select receipt_digest,deleted_at from public.evidence_payload_gc_receipts where payload_version_digest=$1`, version[:]).Scan(&receipt, &deleted); err != nil {
		t.Fatal(err)
	}
	expected := evidencePayloadGCReceiptDigest(version, deleted)
	if !bytes.Equal(receipt, expected[:]) {
		t.Fatal("wrong receipt digest")
	}
	if err := fixture.db.QueryRow(ctx, `select exists(select 1 from public.evidence_payloads where payload_digest=$1)`, digest[:]).Scan(&exists); err != nil || exists {
		t.Fatalf("swept payload exists=%t err=%v", exists, err)
	}

	// Retrying the committed sweep sees no orphan and preserves its receipt.
	tx, err = owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	complete, err = RecoverRestoredEvidence(ctx, tx)
	if err != nil || !complete {
		t.Fatalf("replay recovery = %t, %v", complete, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var actual []byte
	var replayDeleted time.Time
	if err := fixture.db.QueryRow(ctx, `select receipt_digest,deleted_at from public.evidence_payload_gc_receipts where payload_version_digest=$1`, version[:]).Scan(&actual, &replayDeleted); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, receipt) || !replayDeleted.Equal(deleted) {
		t.Fatal("replay changed the existing receipt")
	}
	// A live row alongside a receipt for that exact version is contradictory.
	seedEvidencePayloadAt(t, ctx, fixture, snapshot, now)
	tx, err = owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RecoverRestoredEvidence(ctx, tx); err == nil {
		t.Fatal("accepted live payload with existing exact-version receipt")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := fixture.db.QueryRow(ctx, `select exists(select 1 from public.evidence_payloads where payload_digest=$1)`, digest[:]).Scan(&exists); err != nil || !exists {
		t.Fatalf("conflicting payload exists=%t err=%v", exists, err)
	}
}

func TestPostgresIntegrationRestoredEvidenceWriterFence(t *testing.T) {
	ctx := context.Background()
	fixture := newRecordPlatformPostgresBaseFixture(t, ctx)
	owner := fixture.openDirectRolePool(t, ctx, fixture.migrator, "evidence-restore-fence", 2)
	if _, err := storemigrate.ConvergeAppACLCurrent(ctx, owner, fixture.runtime, fixture.admin, fixture.deletionWorker); err != nil {
		t.Fatal(err)
	}
	holder, err := fixture.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(ctx)
	if _, err := holder.Exec(ctx, `lock table public.evidence_snapshots in row exclusive mode`); err != nil {
		t.Fatal(err)
	}
	tx, err := owner.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := RecoverRestoredEvidence(ctx, tx); err == nil {
		t.Fatal("recovery accepted a concurrent writer")
	}
}

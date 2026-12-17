package store

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/evidence"
)

// Keep both the malformed audit and the orphan local to this fixture. The
// savepoint is the restore boundary, so we can observe the sweep on both sides
// of the rollback without leaving damaged data for subsequent cases.
func testOrdinaryRestoreRollback(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, survivor string) {
	t.Helper()
	outer, err := f.Data.platform.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer outer.Rollback(context.Background())
	now := time.Now().UTC().Truncate(time.Second)
	subject := evidence.ComparisonSubjectRef{Kind: "monitoring_instance", ID: "mi_0123456789abcdef"}
	payload := comparisonHistoricalSnapshot(t, evidence.TimeWindow{Start: now.Add(-time.Hour), End: now}, subject, subject)
	compressed, err := deterministicEvidenceGzip(payload.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	digest := payload.Hash()
	if _, err = outer.Exec(ctx, `insert into public.evidence_payloads
		(payload_digest,canonical_size_bytes,compressed_size_bytes,compressed_payload,created_at)
		values ($1,$2,$3,$4,$5)`, digest[:], payload.Size(), len(compressed), compressed, now); err != nil {
		t.Fatal(err)
	}
	if _, err = outer.Exec(ctx, `insert into public.record_notification_audit_summaries
		(notification_id,record_id,event_kind,subject_kind,source_version,event_at,recipient_count,delivery_count,sent_count,unknown_count,permanent_failed_count,record_fence_epoch)
		values ('rnt_'||repeat('9',64),$1,'record_owner_changed','action',2,$2,1,1,1,0,0,0)`, survivor, now); err != nil {
		t.Fatal(err)
	}
	tx, err := outer.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `set local role `+pgx.Identifier{f.Data.platform.migrator}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	if _, err = RecoverOrdinaryRestoredRecords(ctx, tx); err == nil {
		t.Fatal("accepted contradictory collaboration audit")
	}
	version := evidencePayloadVersionDigest(digest, EvidencePayloadEncodingCanonicalJSONGzipV1, payload.Size(), uint64(len(compressed)), now)
	check := func(q pgx.Tx, swept bool) {
		t.Helper()
		var live, receipt bool
		if err := q.QueryRow(ctx, `select exists(select 1 from public.evidence_payloads where payload_digest=$1),
			exists(select 1 from public.evidence_payload_gc_receipts where payload_version_digest=$2)`, digest[:], version[:]).Scan(&live, &receipt); err != nil || live == swept || receipt != swept {
			t.Fatalf("swept=%t: live=%t receipt=%t error=%v", swept, live, receipt, err)
		}
	}
	check(tx, true)
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	check(outer, false)
}

package store

import (
	"context"
	"crypto/sha256"
	"testing"
	"time"

	"houfeng/internal/center/activity"
	"houfeng/internal/center/recordauth"
)

// seedC88RecoveryEffects creates nonempty derived and business facts before the
// first dump. The returned observer verifies the restored facts before it
// deliberately reconstructs the disposable projections.
func seedC88RecoveryEffects(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, _ recordauth.ActorScope, recordID, neighborID string) func(*testing.T, bool) {
	t.Helper()
	db := f.Data.platform.db
	originDigest := sha256.Sum256([]byte("c88 recovery survivor origin"))
	if _, err := db.Exec(ctx, `insert into public.record_origins (origin_id,origin_kind,origin_digest,source_record_id)
		values ('ror_c88recoverysurvivor','import',$1,$2)`, originDigest[:], neighborID); err != nil {
		t.Fatalf("seed survivor portability origin: %v", err)
	}
	if _, err := db.Exec(ctx, `insert into public.record_notification_audit_summaries
		(notification_id,record_id,event_kind,subject_kind,source_version,event_at,recipient_count,delivery_count,sent_count,unknown_count,permanent_failed_count,record_fence_epoch)
		values ('rnt_cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc',$1,'action_completed','action',2,
		'2026-08-17 12:00:00+00',2,2,1,1,0,0)`, neighborID); err != nil {
		t.Fatalf("seed survivor notification audit: %v", err)
	}
	businessFacts := func(t *testing.T) string {
		t.Helper()
		var facts string
		var origins, audits int
		err := db.QueryRow(ctx, `select
			(select count(*) from public.record_origins where origin_id='ror_c88recoverysurvivor' and source_record_id=$1),
			(select count(*) from public.record_notification_audit_summaries where notification_id='rnt_cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc' and record_id=$1),
			jsonb_build_array(
			 (select to_jsonb(o) from public.record_origins o where origin_id='ror_c88recoverysurvivor'),
			 (select to_jsonb(a) from public.record_notification_audit_summaries a where notification_id='rnt_cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc'))::text`, neighborID).Scan(&origins, &audits, &facts)
		if err != nil || origins != 1 || audits != 1 {
			t.Fatalf("survivor portability/collaboration facts: origins=%d audits=%d error=%v", origins, audits, err)
		}
		return facts
	}
	originalFacts := businessFacts(t)

	if _, err := db.Exec(ctx, `insert into public.record_activity_projection_heads
		(project_id,projection_generation,published_ingest_sequence,allocated_ingest_sequence)
		select 'default',1,0,0 where not exists
		(select 1 from public.record_activity_projection_heads where project_id='default' and head_state='active')`); err != nil {
		t.Fatalf("seed activity projection head: %v", err)
	}
	project := func(t *testing.T) {
		t.Helper()
		repository, err := NewActivityProjectionRepository(f.Data.Runtime)
		if err != nil {
			t.Fatal(err)
		}
		source, err := NewRecordDomainActivitySource(f.Data.Runtime, activityTestNamespace())
		if err != nil {
			t.Fatal(err)
		}
		var through time.Time
		if err := db.QueryRow(ctx, `select clock_timestamp()`).Scan(&through); err != nil {
			t.Fatal(err)
		}
		// Every source transaction is committed; fix only the head so the
		// production safety lag does not make the test depend on wall time.
		bounded := activityCommittedRecordSource{RecordDomainActivitySource: source, through: through}
		projector, _ := newProjectorAgainstPostgres(t, ctx, repository, bounded, 100)
		head, err := repository.LoadPublishedHead(ctx)
		if err != nil {
			t.Fatalf("load active activity head for projection: %v", err)
		}
		report, err := projector.ProjectOnce(ctx, head.Generation)
		if err != nil {
			t.Fatalf("project record-domain activity: %v", err)
		}
		if err := report.Err(); err != nil {
			t.Fatalf("record-domain activity projection failed: %v", err)
		}
		outcome, ok := report.Source(activity.SourceKindRecordDomain)
		if !ok || !outcome.CaughtUp {
			t.Fatal("record-domain activity projection did not catch up")
		}
	}
	project(t)

	search := func(t *testing.T) {
		t.Helper()
		store := NewPostgresRecordSearchRebuildStore(f.Data.Runtime, f.Data.Gate)
		worker := mustSearchRebuildWorker(t, store)
		rebuilt, err := worker.RunOnce(ctx)
		if err != nil || !rebuilt {
			t.Fatalf("search reconstruction published=%t error=%v", rebuilt, err)
		}
		rebuilt, err = worker.RunOnce(ctx)
		if err != nil || rebuilt {
			t.Fatalf("second search pass published=%t error=%v", rebuilt, err)
		}
	}
	// Remove only a derived document to require a real rebuild; authoritative
	// records and subjects remain intact. This also creates the initial indexed
	// baseline if the writer had already projected every record.
	forceSearchRebuild := func(t *testing.T) {
		t.Helper()
		if _, err := db.Exec(ctx, `delete from public.record_search_documents where record_id=$1 and generation in
			(select generation from public.record_search_generations where generation_state='published')`, neighborID); err != nil {
			t.Fatalf("discard disposable search projection: %v", err)
		}
		search(t)
	}
	forceSearchRebuild(t)

	verifyProjections := func(t *testing.T, terminal, rebuilt bool) {
		t.Helper()
		var docs, subjects, targetDocs, targetSubjects, activities, targetActivities, digestLen, coverage, indexed int64
		err := db.QueryRow(ctx, `select
			(select count(*) from public.record_search_documents d join public.record_search_generations g using(generation) where g.generation_state='published' and d.record_id=$1),
			(select count(*) from public.record_search_subjects s join public.record_search_generations g using(generation) where g.generation_state='published' and s.record_id=$1),
			(select count(*) from public.record_search_documents where record_id=$2),
			(select count(*) from public.record_search_subjects where record_id=$2),
			(select count(*) from public.record_activity_projection p join public.record_activity_projection_heads h on h.projection_generation=p.projection_generation and h.project_id=p.project_id where h.head_state='active' and p.record_id=$1),
			(select count(*) from public.record_activity_projection where record_id=$2),
			(select octet_length(coverage_digest) from public.record_search_generations where generation_state='published'),
			(select document_count from public.record_search_generations where generation_state='published'),
			(select count(*) from public.record_search_documents d join public.record_search_generations g using(generation) where g.generation_state='published')`, neighborID, recordID).
			Scan(&docs, &subjects, &targetDocs, &targetSubjects, &activities, &targetActivities, &digestLen, &coverage, &indexed)
		if err != nil || docs != 1 || subjects == 0 || activities == 0 || digestLen != 32 || (rebuilt && coverage != indexed) || indexed == 0 {
			t.Fatalf("survivor projections invalid: docs=%d subjects=%d activity=%d digest=%d coverage=%d indexed=%d error=%v", docs, subjects, activities, digestLen, coverage, indexed, err)
		}
		if terminal && (targetDocs != 0 || targetSubjects != 0 || targetActivities != 0) {
			t.Fatalf("purged projections reappeared: docs=%d subjects=%d activity=%d", targetDocs, targetSubjects, targetActivities)
		}
		if !terminal && (targetDocs == 0 || targetSubjects == 0 || targetActivities == 0) {
			t.Fatalf("populated target projections missing: docs=%d subjects=%d activity=%d", targetDocs, targetSubjects, targetActivities)
		}
	}
	verifyProjections(t, false, true)

	receipts := func(t *testing.T) string {
		t.Helper()
		var result string
		for _, table := range []string{"record_core_purge_receipts", "attachment_purge_receipts", "evidence_purge_receipts", "record_markdown_client_purge_receipts", "record_search_purge_receipts", "record_activity_purge_receipts", "record_comparison_purge_receipts", "record_collaboration_purge_receipts", "record_portability_purge_receipts"} {
			var rows string
			if err := db.QueryRow(ctx, `select coalesce(jsonb_agg(to_jsonb(r) order by to_jsonb(r)::text),'[]')::text from public.`+table+` r`).Scan(&rows); err != nil {
				t.Fatalf("read %s recovery receipts: %v", table, err)
			}
			result += rows
		}
		return result
	}
	return func(t *testing.T, terminal bool) {
		t.Helper()
		if businessFacts(t) != originalFacts {
			t.Fatal("survivor collaboration or portability facts changed during restore")
		}
		// Read the restored projections before any reconstruction changes them.
		verifyProjections(t, terminal, !terminal)
		beforeReceipts := receipts(t)
		forceSearchRebuild(t)
		repository, err := NewActivityProjectionRepository(f.Data.Runtime)
		if err != nil {
			t.Fatal(err)
		}
		head, err := repository.LoadPublishedHead(ctx)
		if err != nil {
			t.Fatalf("load restored activity head: %v", err)
		}
		adapter, err := activity.NewRecoveryAdapter(repository)
		if err != nil {
			t.Fatal(err)
		}
		result, err := adapter.Rebuild(ctx)
		if err != nil || result.RetiredGeneration != head.Generation || result.ActiveGeneration != head.Generation+1 || result.RemovedRowCount == 0 {
			t.Fatalf("activity recovery result=%+v error=%v", result, err)
		}
		var retired string
		if err := db.QueryRow(ctx, `select head_state from public.record_activity_projection_heads where project_id='default' and projection_generation=$1`, result.RetiredGeneration).Scan(&retired); err != nil || retired != "retired" {
			t.Fatalf("old activity generation state=%q error=%v", retired, err)
		}
		project(t)
		verifyProjections(t, terminal, true)
		if receipts(t) != beforeReceipts {
			t.Fatal("search or activity recovery changed purge receipts")
		}
		if businessFacts(t) != originalFacts {
			t.Fatal("projection recovery changed survivor business facts")
		}
	}
}

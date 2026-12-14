package store

import (
	"bytes"
	"context"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordclientcleanup"
	"houfeng/internal/center/recorddeletion"
)

// seedClientInventory captures the actual inventory before issuance so the
// receipts are checked independently of the purge's own accounting.
func seedClientInventory(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, actor recordauth.ActorScope, recordID, neighborID, ownedSnapshotID string) func(*testing.T, recorddeletion.DeletionOperation, bool) {
	t.Helper()
	const browser = "w03_client_inventory"
	db := f.Data.platform.db
	cleanup := NewPostgresRecordClientCleanupRepository(f.Data.Runtime, f.Data.Gate, newRecordsPostgresAuthorization(t, f.Data.Runtime, f.Data.Gate))
	result, err := cleanup.Reconcile(ctx, actor, recordclientcleanup.ReconcileRequest{BrowserID: browser, RecordIDs: []string{recordID, neighborID}})
	if err != nil || !slices.Contains(result.Allowed, recordID) || !slices.Contains(result.Allowed, neighborID) || len(result.Pending) != 0 || len(result.Invalidate) != 0 {
		t.Fatalf("register cleanup targets failed or did not authorize both records (error type %T)", err)
	}

	for _, table := range []string{"markdown_client_draft_buffers", "markdown_client_workspaces"} {
		_, err := db.Exec(ctx, `insert into public.`+table+`
			(user_id,browser_id,record_id,project_id,session_generation,cleanup_generation)
			values ($1,$2,$3,$5,1,0),($1,$2,$4,$5,2,0)`, actor.UserID, browser, recordID, neighborID, actor.ProjectID)
		if err != nil {
			t.Fatalf("seed %s failed (error type %T)", table, err)
		}
	}
	for _, table := range []struct{ name, digest, extraColumns, extraValues string }{
		{"comparison_client_workbenches", "workbench_digest", "", ""},
		{"comparison_client_save_attempts", "save_digest", ",idempotency_key", ",'w03_' || v.n::text"},
	} {
		// The first two rows independently exercise source-only and
		// destination-only matches; the third must remain intact.
		_, err := db.Exec(ctx, `insert into public.`+table.name+`
			(user_id,browser_id,`+table.digest+`,project_id,destination_record_id,source_record_ids,generation`+table.extraColumns+`)
			select $1,$2,decode(repeat(v.digest,32),'hex'),$5,v.destination,array[v.source],v.n`+table.extraValues+`
			from (values (1,'a1'::text,$4::text,$3::text),
			             (2,'b2'::text,$3::text,$4::text),
			             (3,'c3'::text,$4::text,$4::text)) as v(n,digest,destination,source)`, actor.UserID, browser, recordID, neighborID, actor.ProjectID)
		if err != nil {
			t.Fatalf("seed %s failed (error type %T)", table.name, err)
		}
	}

	var buffers, workspaces, workbenches, saves, dependencies, completions int64
	var ownedSnapshots []string
	err = db.QueryRow(ctx, `select
		(select count(*) from public.markdown_client_draft_buffers where project_id=$1 and record_id=$2),
		(select count(*) from public.markdown_client_workspaces where project_id=$1 and record_id=$2),
		(select count(*) from public.comparison_client_workbenches where project_id=$1 and (destination_record_id=$2 or $2=any(source_record_ids))),
		(select count(*) from public.comparison_client_save_attempts where project_id=$1 and (destination_record_id=$2 or $2=any(source_record_ids))),
		(select count(*) from public.comparison_result_dependencies d join public.evidence_snapshots s on s.snapshot_id=d.result_snapshot_id where s.record_id=$2),
		(select count(*) from public.comparison_result_dependency_index_completions c join public.evidence_snapshots s on s.snapshot_id=c.result_snapshot_id where s.record_id=$2),
		(select coalesce(array_agg(snapshot_id order by snapshot_id),array[]::text[]) from public.evidence_snapshots where record_id=$2)`, actor.ProjectID, recordID).
		Scan(&buffers, &workspaces, &workbenches, &saves, &dependencies, &completions, &ownedSnapshots)
	if err != nil || buffers < 1 || workspaces < 1 || workbenches < 2 || saves < 2 || dependencies < 1 || completions < 1 || !slices.Contains(ownedSnapshots, ownedSnapshotID) {
		t.Fatalf("pre-purge inventory buffers/workspaces/workbenches/saves/dependencies/completions=%d/%d/%d/%d/%d/%d; owned snapshot present=%t (error type %T)", buffers, workspaces, workbenches, saves, dependencies, completions, slices.Contains(ownedSnapshots, ownedSnapshotID), err)
	}

	// Compare whole retained rows, including dependencies in other records that
	// refer to A, rather than only counting a surviving neighbor.
	retainedState := func() string {
		t.Helper()
		var state string
		err := f.Data.platform.db.QueryRow(ctx, `select jsonb_build_array(
			(select to_jsonb(r) from public.records r where r.record_id=$2),
			(select coalesce(jsonb_agg(to_jsonb(b) order by to_jsonb(b)::text),'[]'::jsonb) from public.markdown_client_draft_buffers b where b.record_id<>$1),
			(select coalesce(jsonb_agg(to_jsonb(w) order by to_jsonb(w)::text),'[]'::jsonb) from public.markdown_client_workspaces w where w.record_id<>$1),
			(select coalesce(jsonb_agg(to_jsonb(w) order by to_jsonb(w)::text),'[]'::jsonb) from public.comparison_client_workbenches w where w.destination_record_id is distinct from $1 and not ($1=any(w.source_record_ids))),
			(select coalesce(jsonb_agg(to_jsonb(a) order by to_jsonb(a)::text),'[]'::jsonb) from public.comparison_client_save_attempts a where a.destination_record_id is distinct from $1 and not ($1=any(a.source_record_ids))),
			(select coalesce(jsonb_agg(to_jsonb(d) order by to_jsonb(d)::text),'[]'::jsonb) from public.comparison_result_dependencies d where not (d.result_snapshot_id=any($3::text[]))),
			(select coalesce(jsonb_agg(to_jsonb(c) order by to_jsonb(c)::text),'[]'::jsonb) from public.comparison_result_dependency_index_completions c where not (c.result_snapshot_id=any($3::text[])))
		)::text`, recordID, neighborID, ownedSnapshots).Scan(&state)
		if err != nil {
			t.Fatalf("read retained inventory failed (error type %T)", err)
		}
		return state
	}
	before := retainedState()
	return func(t *testing.T, operation recorddeletion.DeletionOperation, acknowledge bool) {
		t.Helper()
		db := f.Data.platform.db
		cleanup := NewPostgresRecordClientCleanupRepository(f.Data.Runtime, f.Data.Gate, newRecordsPostgresAuthorization(t, f.Data.Runtime, f.Data.Gate))
		if operation.Object.ObjectID != recordID {
			t.Fatal("operation targets a different record")
		}
		for _, receipt := range []struct {
			table   string
			name    recorddeletion.AdapterName
			surface [32]byte
			count   int64
		}{
			{"record_markdown_client_purge_receipts", recorddeletion.AdapterNameRecordMarkdownClient, recorddeletion.RecordMarkdownClientSurfaceDigest(), buffers + workspaces},
			{"record_comparison_purge_receipts", recorddeletion.AdapterNameRecordComparison, recorddeletion.RecordComparisonSurfaceDigest(), workbenches + saves + dependencies + completions},
		} {
			var surface, digest []byte
			var count int64
			var verified time.Time
			err := db.QueryRow(ctx, `select removed_surface_digest,receipt_digest,removed_row_count,verified_absent_at from public.`+receipt.table+` where operation_id=$1 and adapter_name=$2`, operation.OperationID, string(receipt.name)).Scan(&surface, &digest, &count, &verified)
			expected := digestRecordPurgeBytes("houfeng.record-deletion.client-purge.v1", []byte(operation.OperationID), []byte(recordID), []byte(receipt.name), receipt.surface[:], recordPurgeUint64(uint64(receipt.count)))
			if err != nil || count != receipt.count || verified.IsZero() || !bytes.Equal(surface, receipt.surface[:]) || !bytes.Equal(digest, expected[:]) {
				t.Fatalf("%s receipt mismatch: count=%d want=%d, surface valid=%t, digest valid=%t, verification recorded=%t (error type %T)", receipt.table, count, receipt.count, bytes.Equal(surface, receipt.surface[:]), bytes.Equal(digest, expected[:]), !verified.IsZero(), err)
			}
		}
		var absent bool
		err := db.QueryRow(ctx, `select
			not exists(select 1 from public.records where record_id=$1)
			and not exists(select 1 from public.evidence_snapshots where snapshot_id=any($2::text[]))
			and not exists(select 1 from public.markdown_client_draft_buffers where record_id=$1)
			and not exists(select 1 from public.markdown_client_workspaces where record_id=$1)
			and not exists(select 1 from public.comparison_client_workbenches where destination_record_id=$1 or $1=any(source_record_ids))
			and not exists(select 1 from public.comparison_client_save_attempts where destination_record_id=$1 or $1=any(source_record_ids))
			and not exists(select 1 from public.comparison_result_dependencies where result_snapshot_id=any($2::text[]))
			and not exists(select 1 from public.comparison_result_dependency_index_completions where result_snapshot_id=any($2::text[]))`, recordID, ownedSnapshots).Scan(&absent)
		if err != nil || !absent {
			t.Fatalf("target or client inventory remains: absent=%t (error type %T)", absent, err)
		}
		if after := retainedState(); after != before {
			t.Fatal("neighbor or retained inventory changed")
		}
		wantScopes := []string{"markdown_draft_buffer", "markdown_workspace", "comparison_workbench", "comparison_save_attempt"}
		if !acknowledge {
			var persisted bool
			err := db.QueryRow(ctx, `select exists(select 1 from public.browser_record_cleanup_receipts r join public.browser_record_cleanup_events e on e.cursor=r.event_cursor
				where r.user_id=$1 and r.browser_id=$2 and r.operation_id=$3 and r.record_id=$4 and r.cleanup_epoch=$5
				and e.project_id=$6 and e.scopes=$7::text[])`, actor.UserID, browser, operation.OperationID, recordID, int64(operation.FenceEpoch), actor.ProjectID, wantScopes).Scan(&persisted)
			if err != nil || !persisted {
				t.Fatalf("restored cleanup receipt present=%t (error type %T)", persisted, err)
			}
			if next, err := cleanup.Next(ctx, actor, browser); err != nil || next != nil {
				t.Fatalf("restored acknowledged cleanup redelivered or failed (error type %T)", err)
			}
			return
		}
		event, err := cleanup.Next(ctx, actor, browser)
		if err != nil || event == nil || event.OperationID != operation.OperationID || event.RecordID != recordID || event.CleanupEpoch != strconv.FormatUint(uint64(operation.FenceEpoch), 10) || !reflect.DeepEqual(event.Scopes, wantScopes) {
			t.Fatalf("rootless cleanup event missing or mismatched (error type %T)", err)
		}
		redelivered, err := cleanup.Next(ctx, actor, browser)
		if err != nil || !reflect.DeepEqual(redelivered, event) {
			t.Fatalf("lost acknowledgement redelivery missing or mismatched (error type %T)", err)
		}
		if err := cleanup.Acknowledge(ctx, actor, browser, event.Acknowledgement()); err != nil {
			t.Fatalf("acknowledge cleanup failed (error type %T)", err)
		}
		var persisted bool
		err = db.QueryRow(ctx, `select exists(select 1 from public.browser_record_cleanup_receipts r join public.browser_record_cleanup_events e on e.cursor=r.event_cursor
			where r.user_id=$1 and r.browser_id=$2 and r.event_cursor=$3::bigint and r.operation_id=$4 and r.record_id=$5 and r.cleanup_epoch=$6
			and e.project_id=$7 and e.scopes=$8::text[])`, actor.UserID, browser, event.Cursor, operation.OperationID, recordID, int64(operation.FenceEpoch), actor.ProjectID, wantScopes).Scan(&persisted)
		if err != nil || !persisted {
			t.Fatalf("durable cleanup receipt present=%t (error type %T)", persisted, err)
		}
		if next, err := cleanup.Next(ctx, actor, browser); err != nil || next != nil {
			t.Fatalf("acknowledged cleanup unexpectedly redelivered or failed (error type %T)", err)
		}
	}
}

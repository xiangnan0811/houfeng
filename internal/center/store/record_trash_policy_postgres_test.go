package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recordplatform"
)

// Exercise the installed C88 functions through the admitted runtime login. The
// owner only arranges historical state that would otherwise take days to age.
func TestPostgresIntegrationRecordTrashPolicy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	f := newC88RecordTrashFixture(t, ctx)
	runtime, owner := f.Data.Runtime, f.Data.platform.db
	const actor = "usr_aaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := owner.Exec(ctx, `update public.users set is_supervisor=true where user_id=$1`, actor); err != nil {
		t.Fatal(err)
	}
	call := func(pool *pgxpool.Pool, command map[string]any) (map[string]any, error) {
		body, err := json.Marshal(command)
		if err != nil {
			return nil, err
		}
		var data []byte
		if err := pool.QueryRow(ctx, `select public.record_trash_policy($1::jsonb)`, body).Scan(&data); err != nil {
			return nil, err
		}
		var result map[string]any
		err = json.Unmarshal(data, &result)
		return result, err
	}
	fencedBind := func(command map[string]any) error {
		t.Helper()
		tx, err := runtime.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `select pg_catalog.pg_advisory_xact_lock($1,$2)`, recordAdvisoryClassID, comparisonDecisionFenceKey); err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(command)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, `select public.record_trash_policy($1::jsonb)`, body)
		return err
	}
	assertChanged := func(err error) {
		t.Helper()
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "40001" || pgErr.Message != "trash policy candidate changed" {
			t.Fatalf("expected stale policy candidate, got %v", err)
		}
	}
	mustCall := func(command map[string]any) map[string]any {
		t.Helper()
		out, err := call(runtime, command)
		if err != nil {
			t.Fatalf("policy %v: %v", command, err)
		}
		return out
	}
	read := mustCall(map[string]any{"op": "read"})
	if read["version"] != float64(1) || read["status"] != "disabled" || read["first_enabled_at"] != nil || read["physical_released_bytes"] != nil {
		t.Fatalf("initial state: %v", read)
	}
	for _, invalid := range []struct{ days, capacity int64 }{{0, 1000000}, {36501, 1000000}, {1, 999999}, {1, 1000001}, {1, 1000000000000001}} {
		if _, err := call(runtime, map[string]any{"op": "update", "actor_id": actor, "version": 1, "retention_days": invalid.days, "capacity_bytes": invalid.capacity}); err == nil {
			t.Fatalf("accepted invalid values: %+v", invalid)
		}
	}
	first := seedAdmittedOutboxRecord(t, ctx, runtime, f.Data.Gate, "trashpolicya")
	repository := newRevisionMutationAdmittedRepository(t, f.Data)
	newRevision, err := repository.CommitRevision(ctx, recordsPostgresRevisionCommand(t, recordplatform.OperationKindRecordUpdate,
		first.RecordID, first.RevisionID, first.LockVersion, first.AuthorizationEpoch,
		recordsPostgresCompleteRevisionInput(t, "历史修订"), "trashpolicyrevision"))
	if err != nil {
		t.Fatal(err)
	}
	second := seedAdmittedOutboxRecord(t, ctx, runtime, f.Data.Gate, "trashpolicyb")
	third := seedAdmittedOutboxRecord(t, ctx, runtime, f.Data.Gate, "trashpolicyc")
	fourth := seedAdmittedOutboxRecord(t, ctx, runtime, f.Data.Gate, "trashpolicyd")
	ids := []string{first.RecordID, second.RecordID, third.RecordID}
	if _, err := owner.Exec(ctx, `update public.records set lifecycle='trashed',trashed_at=clock_timestamp()-interval '90 days' where record_id=any($1::text[])`, ids); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `insert into record_platform_internal.s3_legacy_cutover_records(record_id) values($1)`, second.RecordID); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `insert into record_platform_internal.s3_legacy_upload_evidence(upload_id,attachment_id,draft_id,temporary_object_key,record_id) values('old-upload','','','',$1)`, third.RecordID); err != nil {
		t.Fatal(err)
	}

	// The same exact original and preview identities are linked to a managed
	// and protected record. They must be counted once and charged protected.
	blob := f.Data.Blobs.(*attachments.LocalBlobStore)
	blobWriter, err := attachments.NewManagedBlobWriter(blob, attachments.BackendKindLocal, NewPostgresLocalBlobRepository(runtime, localBlobFixtureWitness(t, runtime), nil))
	if err != nil {
		t.Fatal(err)
	}
	objects := []attachments.ObjectVersion{}
	for _, content := range [][]byte{[]byte("shared original"), []byte("shared preview"), bytes.Repeat([]byte("x"), 1000001)} {
		o := seedPostgresManagedBlob(t, ctx, f.Data.platform, blobWriter, content).Version
		objects = append(objects, o)
		if _, err := owner.Exec(ctx, `insert into public.blob_objects(blob_key,sha256_digest,object_version,size_bytes,backend_kind,namespace_id) values($1,$2,$3,$4,'local',$5)`, o.Key, o.SHA256[:], o.VersionID, o.SizeBytes, blob.Namespace().NamespaceID); err != nil {
			t.Fatal(err)
		}
	}
	for i, r := range []struct{ id, revision string }{{first.RecordID, first.RevisionID}, {second.RecordID, second.RevisionID}} {
		attachment := fmt.Sprintf("att_policy%d", i)
		if _, err := owner.Exec(ctx, `insert into public.record_attachments(attachment_id,record_id,attachment_state,display_name,media_type,logical_size_bytes,blob_key,blob_object_version,preview_blob_key,preview_blob_object_version,preview_media_type,preview_size_bytes,created_by) values($1,$2,'available',$1,'text/plain',$3,$4,$5,$6,$7,'text/plain; charset=utf-8',$8,$9)`, attachment, r.id, objects[0].SizeBytes, objects[0].Key, objects[0].VersionID, objects[1].Key, objects[1].VersionID, objects[1].SizeBytes, actor); err != nil {
			t.Fatal(err)
		}
		if _, err := owner.Exec(ctx, `insert into public.record_revision_attachments(record_id,revision_id,ordinal,attachment_id) values($1,$2,0,$3)`, r.id, r.revision, attachment); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := owner.Exec(ctx, `insert into public.record_attachments(attachment_id,record_id,attachment_state,display_name,media_type,logical_size_bytes,blob_key,blob_object_version,created_by) values('att_policyunique',$1,'available','unique','text/plain',$2,$3,$4,$5)`, first.RecordID, objects[2].SizeBytes, objects[2].Key, objects[2].VersionID, actor); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `insert into public.record_revision_attachments(record_id,revision_id,ordinal,attachment_id) values($1,$2,0,'att_policyunique')`, first.RecordID, newRevision.RevisionID); err != nil {
		t.Fatal(err)
	}
	sharedEvidence := storeEvidenceSnapshotFixture(t, "trash shared evidence 中文")
	now := time.Now().UTC()
	seedEvidencePayloadAt(t, ctx, f.Data.platform, sharedEvidence, now)
	seedEvidenceSnapshotReference(t, ctx, f.Data.platform, first.RecordID, sharedEvidence, now)
	if _, err := owner.Exec(ctx, `insert into public.evidence_snapshots select (jsonb_populate_record(null::public.evidence_snapshots,to_jsonb(s)||jsonb_build_object('snapshot_id','evs_policycopy','record_id',$1::text))).* from public.evidence_snapshots s where s.snapshot_id='evs_evidencegc'`, second.RecordID); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `insert into public.record_revision_evidence(record_id,revision_id,ordinal,snapshot_id) values($1,$2,0,'evs_evidencegc'),($3,$4,0,'evs_policycopy')`, first.RecordID, first.RevisionID, second.RecordID, second.RevisionID); err != nil {
		t.Fatal(err)
	}
	var allBodies, protectedBodies int64
	if err := owner.QueryRow(ctx, `select sum(octet_length(convert_to(v.body_markdown,'UTF8'))),sum(octet_length(convert_to(v.body_markdown,'UTF8'))) filter(where v.record_id=any($2::text[])) from public.record_revisions v where v.record_id=any($1::text[])`, ids, []string{second.RecordID, third.RecordID}).Scan(&allBodies, &protectedBodies); err != nil {
		t.Fatal(err)
	}
	sharedBytes := objects[0].SizeBytes + objects[1].SizeBytes + int64(sharedEvidence.Size())
	read = mustCall(map[string]any{"op": "read"})
	if read["total_bytes"] != float64(allBodies+sharedBytes+objects[2].SizeBytes) || read["protected_bytes"] != float64(protectedBodies+sharedBytes) || read["managed_bytes"] != float64(allBodies-protectedBodies+objects[2].SizeBytes) || read["protected_count"] != float64(2) {
		t.Fatalf("shared/protected accounting: %v; bodies %d/%d shared %d", read, allBodies, protectedBodies, sharedBytes)
	}
	// Save is not activation, and concurrent saves with the same version have
	// exactly one winner and one conflict.
	var wg sync.WaitGroup
	results := make(chan map[string]any, 2)
	errs := make(chan error, 2)
	for _, days := range []int64{5, 7} {
		wg.Add(1)
		go func(days int64) {
			defer wg.Done()
			out, err := call(runtime, map[string]any{"op": "update", "actor_id": actor, "version": 1, "retention_days": days, "capacity_bytes": 1000000})
			results <- out
			errs <- err
		}(days)
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	wins, conflicts := 0, 0
	for result := range results {
		if result["conflict"] == true {
			conflicts++
		} else if result["version"] == float64(2) && result["status"] == "disabled" {
			wins++
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("CAS winners=%d conflicts=%d", wins, conflicts)
	}
	activated := mustCall(map[string]any{"op": "activate"})
	if activated["status"] != "active" || activated["first_enabled_at"] == nil {
		t.Fatalf("activation: %v", activated)
	}
	selected := mustCall(map[string]any{"op": "select"})
	if len(selected["candidates"].([]any)) != 0 {
		t.Fatalf("existing trash lost first activation grace: %v", selected)
	}
	before := mustCall(map[string]any{"op": "read", "record_id": first.RecordID})["record"].(map[string]any)["expected_expiry_at"]
	mustCall(map[string]any{"op": "update", "actor_id": actor, "version": 2, "retention_days": 1, "capacity_bytes": 1000000})
	after := mustCall(map[string]any{"op": "read", "record_id": first.RecordID})["record"].(map[string]any)["expected_expiry_at"]
	if before != after {
		t.Fatalf("shortened frozen grace: %v -> %v", before, after)
	}
	if _, err := owner.Exec(ctx, `update record_platform_internal.record_trash_policy_settings set first_enabled_at=first_enabled_at-interval '40 days' where singleton`); err != nil {
		t.Fatal(err)
	}
	selected = mustCall(map[string]any{"op": "select"})
	candidates := selected["candidates"].([]any)
	if len(candidates) != 1 || candidates[0].(map[string]any)["record_id"] != first.RecordID || candidates[0].(map[string]any)["reason"] != "expiry" {
		t.Fatalf("expiry and protected selection: %v", selected)
	}
	candidate := candidates[0].(map[string]any)
	if _, err := owner.Exec(ctx, `update public.records set lifecycle='active',trashed_at=null where record_id=$1`, first.RecordID); err != nil {
		t.Fatal(err)
	}
	assertChanged(fencedBind(map[string]any{"op": "bind", "record_id": first.RecordID, "actor_id": actor, "version": 3, "trashed_at": candidate["trashed_at"], "reason": "expiry", "operation_id": "rpo_policytest"}))
	if _, err := owner.Exec(ctx, `update public.records set lifecycle='trashed',trashed_at=clock_timestamp() where record_id=$1`, first.RecordID); err != nil {
		t.Fatal(err)
	}
	if selected = mustCall(map[string]any{"op": "select"}); len(selected["candidates"].([]any)) != 0 {
		t.Fatalf("re-trash did not start fresh: %v", selected)
	}
	if _, err := owner.Exec(ctx, `update public.records set lifecycle='trashed',trashed_at=transaction_timestamp()-interval '10 days' where record_id=any($1::text[])`, []string{first.RecordID, fourth.RecordID}); err != nil {
		t.Fatal(err)
	}
	mustCall(map[string]any{"op": "update", "actor_id": actor, "version": 3, "retention_days": 100, "capacity_bytes": 1000000})
	selected = mustCall(map[string]any{"op": "select"})
	candidates = selected["candidates"].([]any)
	oldest := first.RecordID
	if fourth.RecordID < oldest {
		oldest = fourth.RecordID
	}
	if len(candidates) != 1 || candidates[0].(map[string]any)["record_id"] != oldest || candidates[0].(map[string]any)["reason"] != "capacity" {
		t.Fatalf("oldest capacity tie selection: %v", selected)
	}
	candidate = candidates[0].(map[string]any)
	bind := map[string]any{"op": "bind", "record_id": oldest, "actor_id": actor, "version": 3, "trashed_at": candidate["trashed_at"], "reason": "capacity", "operation_id": "rpo_policytest"}
	if _, err := call(runtime, bind); err == nil {
		t.Fatal("bound without decision fence")
	}
	tx, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(bind)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `select pg_catalog.pg_advisory_xact_lock($1,$2)`, recordAdvisoryClassID, comparisonDecisionFenceKey); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `select public.record_trash_policy($1::jsonb)`, body); err == nil {
		t.Fatal("bound stale policy version")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	bind["version"] = 4
	tx, err = runtime.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	body, err = json.Marshal(bind)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `select pg_catalog.pg_advisory_xact_lock($1,$2)`, recordAdvisoryClassID, comparisonDecisionFenceKey); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `select public.record_trash_policy($1::jsonb)`, body); err != nil {
		t.Fatalf("bind eligible capacity candidate: %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var retained bool
	if err := owner.QueryRow(ctx, `select exists(select 1 from record_platform_internal.record_trash_policy_bindings where operation_id='rpo_policytest')`).Scan(&retained); err != nil || retained {
		t.Fatalf("rollback retained policy evidence=%t: %v", retained, err)
	}
	// Hold the same shared decision fence used by reference writers while a
	// protected reference is committed. The issuer must wait, then reselect.
	writer, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Rollback(ctx) }()
	if _, err := writer.Exec(ctx, `select pg_catalog.pg_advisory_xact_lock_shared($1,$2)`, recordAdvisoryClassID, comparisonDecisionFenceKey); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Exec(ctx, `insert into public.record_attachments(attachment_id,record_id,attachment_state,display_name,media_type,logical_size_bytes,blob_key,blob_object_version,created_by) values('att_policyprotected',$1,'available','protected','text/plain',$2,$3,$4,$5)`, second.RecordID, objects[2].SizeBytes, objects[2].Key, objects[2].VersionID, actor); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Exec(ctx, `insert into public.record_revision_attachments(record_id,revision_id,ordinal,attachment_id) values($1,$2,1,'att_policyprotected')`, second.RecordID, second.RevisionID); err != nil {
		t.Fatal(err)
	}
	body, err = json.Marshal(bind)
	if err != nil {
		t.Fatal(err)
	}
	bindResult := make(chan error, 1)
	go func() {
		tx, err := runtime.Begin(ctx)
		if err != nil {
			bindResult <- err
			return
		}
		defer func() { _ = tx.Rollback(ctx) }()
		_, err = tx.Exec(ctx, `select pg_catalog.pg_advisory_xact_lock($1,$2) /* policy_reference_barrier */`, recordAdvisoryClassID, comparisonDecisionFenceKey)
		if err == nil {
			_, err = tx.Exec(ctx, `select public.record_trash_policy($1::jsonb)`, body)
		}
		bindResult <- err
	}()
	waitForRecordsPostgresLockWaiter(t, ctx, owner, "%policy_reference_barrier%")
	if err := writer.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	assertChanged(<-bindResult)
	if selected = mustCall(map[string]any{"op": "select"}); len(selected["candidates"].([]any)) != 0 {
		t.Fatalf("protected shared reference still over capacity: %v", selected)
	}
	max := mustCall(map[string]any{"op": "update", "actor_id": actor, "version": 4, "retention_days": 36500, "capacity_bytes": int64(1000000000000000)})
	if max["version"] != float64(5) || max["retention_days"] != float64(36500) || max["capacity_bytes"] != float64(1000000000000000) {
		t.Fatalf("maximum values: %v", max)
	}
	min := mustCall(map[string]any{"op": "update", "actor_id": actor, "version": 5, "retention_days": 1, "capacity_bytes": 1000000})
	if min["version"] != float64(6) || min["retention_days"] != float64(1) || min["capacity_bytes"] != float64(1000000) {
		t.Fatalf("minimum values: %v", min)
	}
	if _, err := call(runtime, map[string]any{"op": "update", "actor_id": "usr_bbbbbbbbbbbbbbbbbbbbbbbb", "version": 6, "retention_days": 1, "capacity_bytes": 1000000}); err == nil {
		t.Fatal("ordinary administrator changed policy")
	}
}

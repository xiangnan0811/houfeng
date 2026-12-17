package store

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recorddeletion"
)

// Exercise the successor through the signed runtime, with owner writes used
// only to arrange aged records and exact object identities.
func TestPostgresIntegrationC89CleanupDateReadiness(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	f := newC89RecordTrashFixture(t, ctx)
	runtime, owner := f.Data.Runtime, f.Data.platform.db
	const actor = "usr_aaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := owner.Exec(ctx, `update public.users set is_supervisor=true where user_id=$1`, actor); err != nil {
		t.Fatal(err)
	}
	birth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(runtime, f.Data.Gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	readiness := &guardedIssuerTestReadiness{identity: [32]byte{1}}
	issuer, err := NewGuardedRecordDeletionIssuer(NewPostgresRecordDeletionRepository(runtime, f.Data.Gate), recordsPostgresActiveDeletionDeployment(t, ctx, f.Data.platform), birth, recorddeletion.UnavailableDeletionBackupInventorySource{}, recorddeletion.ServiceOptions{OwnerID: "trash_dates", OwnerLeaseDuration: time.Second}, readiness)
	if err != nil {
		t.Fatal(err)
	}
	gate := "active"
	policy := NewPostgresRecordTrashPolicyWithReadiness(runtime, func(context.Context) string { return gate })
	status, err := policy.Read(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	status, err = issuer.SetTrashEnabled(ctx, actor, status.Version, true, true)
	if err != nil {
		t.Fatal(err)
	}
	first := seedAdmittedOutboxRecord(t, ctx, runtime, f.Data.Gate, "c89datesfirst")
	if _, err := owner.Exec(ctx, `update public.records set lifecycle='trashed',trashed_at=clock_timestamp() where record_id=$1`, first.RecordID); err != nil {
		t.Fatal(err)
	}
	status, err = policy.Read(ctx, first.RecordID)
	if err != nil || status.EarliestCleanupAt == nil || status.AttentionCleanupAt != nil || status.Record == nil || status.Record.EarliestCleanupAt == nil || !status.EarliestCleanupAt.Equal(*status.Record.EarliestCleanupAt) {
		t.Fatalf("post-activation trash date: %+v %v", status, err)
	}
	status, err = issuer.SetTrashEnabled(ctx, actor, status.Version, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `update public.records set trashed_at=clock_timestamp()-interval '90 days' where record_id=$1`, first.RecordID); err != nil {
		t.Fatal(err)
	}
	status, err = issuer.SetTrashEnabled(ctx, actor, status.Version, true, true)
	if err != nil {
		t.Fatal(err)
	}
	status, err = policy.Update(ctx, actor, status.Version, 1, status.CapacityBytes)
	if err != nil {
		t.Fatal(err)
	}
	second := seedAdmittedOutboxRecord(t, ctx, runtime, f.Data.Gate, "c89datessecond")
	if _, err := owner.Exec(ctx, `update public.records set lifecycle='trashed',trashed_at=clock_timestamp() where record_id=$1`, second.RecordID); err != nil {
		t.Fatal(err)
	}
	status, err = policy.Read(ctx, first.RecordID)
	if err != nil || status.EarliestCleanupAt == nil || status.AttentionCleanupAt == nil || status.Record == nil || status.Record.GraceUntil == nil || status.Record.EarliestCleanupAt == nil || !status.EarliestCleanupAt.Before(*status.AttentionCleanupAt) || !status.AttentionCleanupAt.Equal(*status.Record.EarliestCleanupAt) {
		t.Fatalf("separate attention and overall dates: %+v %v", status, err)
	}
	grace := *status.Record.GraceUntil
	gate = "blocked"
	status, err = policy.Read(ctx, first.RecordID)
	if err != nil || status.Status != "blocked" || status.NextExpiryAt != nil || status.EarliestCleanupAt != nil || status.AttentionCleanupAt != nil || status.Record == nil || status.Record.ExpectedExpiryAt != nil || status.Record.EarliestCleanupAt != nil || status.Record.GraceUntil == nil || !status.Record.GraceUntil.Equal(grace) {
		t.Fatalf("blocked dates: %+v %v", status, err)
	}
	items, err := policy.TrashItems(ctx, actor)
	if err != nil || len(items) != 2 {
		t.Fatalf("blocked items: %+v %v", items, err)
	}
	for _, item := range items {
		if item.EarliestCleanupAt != nil || (item.RecordID == first.RecordID && (item.GraceUntil == nil || !item.GraceUntil.Equal(grace))) {
			t.Fatalf("blocked item dates: %+v", item)
		}
	}
	gate = "active"
	items, err = policy.TrashItems(ctx, actor)
	if err != nil || len(items) != 2 {
		t.Fatalf("active items: %+v %v", items, err)
	}
	for _, item := range items {
		if item.EarliestCleanupAt == nil {
			t.Fatalf("active item date missing: %+v", item)
		}
	}
	status, err = issuer.SetTrashEnabled(ctx, actor, status.Version, false, false)
	if err != nil {
		t.Fatal(err)
	}
	status, err = policy.Read(ctx, first.RecordID)
	if err != nil || status.Status != "disabled" || status.EarliestCleanupAt != nil || status.AttentionCleanupAt != nil || status.Record == nil || status.Record.EarliestCleanupAt != nil || status.Record.GraceUntil == nil || !status.Record.GraceUntil.Equal(grace) {
		t.Fatalf("disabled dates: %+v %v", status, err)
	}
	items, err = policy.TrashItems(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.EarliestCleanupAt != nil {
			t.Fatalf("disabled item date: %+v", item)
		}
	}
}

func TestPostgresIntegrationC89TrashOptIn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	f := newC89RecordTrashFixture(t, ctx)
	runtime, owner := f.Data.Runtime, f.Data.platform.db
	const actor = "usr_aaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := owner.Exec(ctx, `update public.users set is_supervisor=true where user_id=$1`, actor); err != nil {
		t.Fatal(err)
	}
	birth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(runtime, f.Data.Gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	readiness := &guardedIssuerTestReadiness{identity: [32]byte{1}}
	issuer, err := NewGuardedRecordDeletionIssuer(NewPostgresRecordDeletionRepository(runtime, f.Data.Gate), recordsPostgresActiveDeletionDeployment(t, ctx, f.Data.platform), birth, recorddeletion.UnavailableDeletionBackupInventorySource{}, recorddeletion.ServiceOptions{OwnerID: "trash_opt_in", OwnerLeaseDuration: time.Second}, readiness)
	if err != nil {
		t.Fatal(err)
	}
	policy := NewPostgresRecordTrashPolicyWithReadiness(runtime, func(context.Context) string { return "active" })
	first := seedAdmittedOutboxRecord(t, ctx, runtime, f.Data.Gate, "c89trashfirst")
	protected := seedAdmittedOutboxRecord(t, ctx, runtime, f.Data.Gate, "c89trashprotected")
	if _, err := owner.Exec(ctx, `update public.records set lifecycle='trashed',trashed_at=clock_timestamp()-interval '90 days' where record_id=any($1::text[])`, []string{first.RecordID, protected.RecordID}); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `insert into record_platform_internal.s3_legacy_cutover_records(record_id) values($1)`, protected.RecordID); err != nil {
		t.Fatal(err)
	}
	blob := f.Data.Blobs.(*attachments.LocalBlobStore)
	writer, err := attachments.NewManagedBlobWriter(blob, attachments.BackendKindLocal, NewPostgresLocalBlobRepository(runtime, localBlobFixtureWitness(t, runtime), nil))
	if err != nil {
		t.Fatal(err)
	}
	object := seedPostgresManagedBlob(t, ctx, f.Data.platform, writer, bytes.Repeat([]byte("x"), 1_000_001)).Version
	if _, err := owner.Exec(ctx, `insert into public.blob_objects(blob_key,sha256_digest,object_version,size_bytes,backend_kind,namespace_id) values($1,$2,$3,$4,'local',$5)`, object.Key, object.SHA256[:], object.VersionID, object.SizeBytes, blob.Namespace().NamespaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `insert into public.record_attachments(attachment_id,record_id,attachment_state,display_name,media_type,logical_size_bytes,blob_key,blob_object_version,created_by) values('att_c89quota',$1,'available','quota','text/plain',$2,$3,$4,$5)`, first.RecordID, object.SizeBytes, object.Key, object.VersionID, actor); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `insert into public.record_revision_attachments(record_id,revision_id,ordinal,attachment_id) values($1,$2,0,'att_c89quota')`, first.RecordID, first.RevisionID); err != nil {
		t.Fatal(err)
	}

	status, err := policy.Read(ctx, "")
	if err != nil || status.Enabled || status.Status != "disabled" || status.TotalCount == nil || *status.TotalCount != 2 {
		t.Fatalf("initial off: %+v %v", status, err)
	}
	status, err = policy.Update(ctx, actor, status.Version, 30, 1_000_000)
	if err != nil || status.Enabled || status.OverCapacityBytes == nil || *status.OverCapacityBytes == 0 {
		t.Fatalf("rule save: %+v %v", status, err)
	}
	if _, err := issuer.SetTrashEnabled(ctx, actor, status.Version, true, false); !errors.Is(err, ErrRecordTrashConflict) {
		t.Fatalf("unacknowledged boundary: %v", err)
	}
	if _, err := policy.TrashItems(ctx, "usr_bbbbbbbbbbbbbbbbbbbbbbbb"); err == nil {
		t.Fatal("non-supervisor listed policy items")
	}
	items, err := policy.TrashItems(ctx, actor)
	if err != nil || len(items) != 2 {
		t.Fatalf("items: %+v %v", items, err)
	}
	for _, item := range items {
		if item.RecordID == first.RecordID && (!item.Overdue || !item.Suggested || item.LogicalBytes < object.SizeBytes || item.LockVersion != first.LockVersion) {
			t.Fatalf("managed item: %+v", item)
		}
		if item.RecordID == protected.RecordID && (!item.Protected || item.Suggested) {
			t.Fatalf("protected item: %+v", item)
		}
	}
	status, err = issuer.SetTrashEnabled(ctx, actor, status.Version, true, true)
	if err != nil || !status.Enabled || status.GraceCount == nil || *status.GraceCount != 1 || status.AttentionCount == nil || *status.AttentionCount != 1 {
		t.Fatalf("enable: %+v %v", status, err)
	}
	var grace time.Time
	if err := owner.QueryRow(ctx, `select grace_until from record_platform_internal.record_trash_grace where record_id=$1`, first.RecordID).Scan(&grace); err != nil {
		t.Fatal(err)
	}
	// Both independent objects exceed the cap, so the later record can be
	// selected for capacity after the older record clears its frozen grace.
	later := seedAdmittedOutboxRecord(t, ctx, runtime, f.Data.Gate, "c89capacitylater")
	if _, err := owner.Exec(ctx, `update public.records set lifecycle='trashed',trashed_at=clock_timestamp() where record_id=$1`, later.RecordID); err != nil {
		t.Fatal(err)
	}
	laterObject := seedPostgresManagedBlob(t, ctx, f.Data.platform, writer, bytes.Repeat([]byte("y"), 1_000_001)).Version
	if _, err := owner.Exec(ctx, `insert into public.blob_objects(blob_key,sha256_digest,object_version,size_bytes,backend_kind,namespace_id) values($1,$2,$3,$4,'local',$5)`, laterObject.Key, laterObject.SHA256[:], laterObject.VersionID, laterObject.SizeBytes, blob.Namespace().NamespaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `insert into public.record_attachments(attachment_id,record_id,attachment_state,display_name,media_type,logical_size_bytes,blob_key,blob_object_version,created_by) values('att_c89later',$1,'available','later','text/plain',$2,$3,$4,$5)`, later.RecordID, laterObject.SizeBytes, laterObject.Key, laterObject.VersionID, actor); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `insert into public.record_revision_attachments(record_id,revision_id,ordinal,attachment_id) values($1,$2,0,'att_c89later')`, later.RecordID, later.RevisionID); err != nil {
		t.Fatal(err)
	}
	status, err = policy.Read(ctx, later.RecordID)
	if err != nil || status.EarliestCleanupAt == nil || !status.EarliestCleanupAt.Equal(grace) || status.Record == nil || status.Record.EarliestCleanupAt != nil || status.Record.ExpectedExpiryAt != nil {
		t.Fatalf("capacity blocked by oldest grace: %+v %v", status, err)
	}
	items, err = policy.TrashItems(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	foundLater := false
	for _, item := range items {
		if item.RecordID == later.RecordID {
			foundLater = true
			if item.EarliestCleanupAt != nil || item.LogicalBytes < laterObject.SizeBytes {
				t.Fatalf("later item capacity estimate: %+v", item)
			}
		}
	}
	if !foundLater {
		t.Fatal("later trash item missing")
	}
	// A later record can still expire independently before the head's grace.
	status, err = policy.Update(ctx, actor, status.Version, 1, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	status, err = policy.Read(ctx, later.RecordID)
	if err != nil || status.EarliestCleanupAt == nil || status.Record == nil || status.Record.EarliestCleanupAt != nil || status.Record.ExpectedExpiryAt != nil || !status.EarliestCleanupAt.Equal(status.Record.TrashedAt.Add(24*time.Hour)) || !status.EarliestCleanupAt.Before(grace) {
		t.Fatalf("independent later expiry: %+v %v", status, err)
	}
	status, err = policy.Update(ctx, actor, status.Version, 30, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	// An uncertain later row must not hide the dashboard deadline for the head.
	status, err = issuer.SetTrashEnabled(ctx, actor, status.Version, false, false)
	if err != nil {
		t.Fatal(err)
	}
	status, err = issuer.SetTrashEnabled(ctx, actor, status.Version, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(ctx, `select grace_until from record_platform_internal.record_trash_grace where record_id=$1`, first.RecordID).Scan(&grace); err != nil {
		t.Fatal(err)
	}
	status, err = policy.Read(ctx, later.RecordID)
	if err != nil || status.AttentionCount == nil || *status.AttentionCount != 2 || status.AttentionCleanupAt == nil || !status.AttentionCleanupAt.Equal(grace) || status.Record == nil || status.Record.EarliestCleanupAt != nil {
		t.Fatalf("two over-capacity rows in grace lost the head deadline: %+v %v", status, err)
	}
	if _, err := owner.Exec(ctx, `update public.records set lifecycle='active',trashed_at=null where record_id=$1`, later.RecordID); err != nil {
		t.Fatal(err)
	}
	selection, err := issuer.selectTrashPolicy(ctx, "select")
	if err != nil || len(selection.Candidates) != 0 {
		t.Fatalf("frozen grace: %+v %v", selection, err)
	}
	readiness.err = errors.New("offline")
	same, err := issuer.SetTrashEnabled(ctx, actor, status.Version, true, false)
	if err != nil || same.Version != status.Version {
		t.Fatalf("same-state while offline: %+v %v", same, err)
	}
	status, err = issuer.SetTrashEnabled(ctx, actor, status.Version, false, false)
	if err != nil || status.Enabled {
		t.Fatalf("disable while offline: %+v %v", status, err)
	}
	if _, err := issuer.SetTrashEnabled(ctx, actor, status.Version, true, true); !errors.Is(err, recorddeletion.ErrDeletionSafetyUnavailable) {
		t.Fatalf("offline enabled: %v", err)
	}
	if _, err := issuer.SetTrashEnabled(ctx, actor, status.Version-1, true, true); !errors.Is(err, ErrRecordTrashConflict) {
		t.Fatalf("offline stale version: %v", err)
	}
	readiness.err = nil
	status, err = policy.Update(ctx, actor, status.Version, 1, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	status, err = issuer.SetTrashEnabled(ctx, actor, status.Version, true, true)
	if err != nil {
		t.Fatal(err)
	}
	var renewed time.Time
	if err := owner.QueryRow(ctx, `select grace_until from record_platform_internal.record_trash_grace where record_id=$1`, first.RecordID).Scan(&renewed); err != nil || renewed.Before(grace) {
		t.Fatalf("shortened grace: %v -> %v: %v", grace, renewed, err)
	}
	if _, err := issuer.SetTrashEnabled(ctx, actor, status.Version-1, false, false); !errors.Is(err, ErrRecordTrashConflict) {
		t.Fatalf("stale toggle: %v", err)
	}

	// Move only test fixture clocks back to obtain a real eligible selection.
	if _, err := owner.Exec(ctx, `update record_platform_internal.record_trash_policy_settings set first_enabled_at=clock_timestamp()-interval '100 days'`); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `update record_platform_internal.record_trash_grace set grace_until=clock_timestamp()-interval '1 day'`); err != nil {
		t.Fatal(err)
	}
	status, err = policy.Update(ctx, actor, status.Version, 365, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	selection, err = issuer.selectTrashPolicy(ctx, "select")
	if err != nil || len(selection.Candidates) != 1 || selection.Candidates[0].RecordID != first.RecordID || selection.Candidates[0].Reason != "capacity" {
		t.Fatalf("capacity: %+v %v", selection, err)
	}
	status, err = policy.Update(ctx, actor, status.Version, 1, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	selection, err = issuer.selectTrashPolicy(ctx, "select")
	if err != nil || len(selection.Candidates) != 1 || selection.Candidates[0].RecordID != first.RecordID || selection.Candidates[0].Reason != "expiry" {
		t.Fatalf("expiry: %+v %v", selection, err)
	}
	candidate := selection.Candidates[0]
	bind := map[string]any{"op": "bind", "actor_id": actor, "version": selection.Version, "record_id": candidate.RecordID, "trashed_at": candidate.TrashedAt, "reason": candidate.Reason, "operation_id": "rpo_c89rollback"}
	rollback := errors.New("fixture rollback")
	withFence := func(command map[string]any) error {
		t.Helper()
		return issuer.runIssuerTransaction(ctx, issuerReadinessProof{}, func(ctx context.Context, tx *RecordPlatformTransaction) error {
			if err := lockIssuerPrefix(ctx, tx.tx); err != nil {
				return err
			}
			if err := trashPolicyCommand(ctx, tx.tx, command, nil); err != nil {
				return err
			}
			return rollback
		})
	}
	if err := withFence(bind); !errors.Is(err, rollback) {
		t.Fatalf("eligible bind failed: %v", err)
	}
	var binding bool
	if err := owner.QueryRow(ctx, `select exists(select 1 from record_platform_internal.record_trash_policy_bindings where operation_id='rpo_c89rollback')`).Scan(&binding); err != nil || binding {
		t.Fatalf("rollback leaked binding: %t %v", binding, err)
	}
	// The bind transaction holds the decision fence while a disable waits. Its
	// rollback must release the fence and leave no policy evidence behind.
	holder, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(context.Background()) }()
	if err := lockIssuerPrefix(ctx, holder); err != nil {
		t.Fatal(err)
	}
	if err := trashPolicyCommand(ctx, holder, bind, nil); err != nil {
		t.Fatalf("bind before disable: %v", err)
	}
	disabled := make(chan error, 1)
	go func(version int64) {
		_, err := issuer.SetTrashEnabled(ctx, actor, version, false, false)
		disabled <- err
	}(status.Version)
	waitForRecordsPostgresLockWaiter(t, ctx, owner, "%pg_advisory%")
	if err := holder.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-disabled; err != nil {
		t.Fatalf("disable after rollback: %v", err)
	}
	status, err = policy.Read(ctx, "")
	if err != nil || status.Enabled {
		t.Fatalf("disable result: %+v %v", status, err)
	}
	if err := withFence(bind); err == nil || errors.Is(err, rollback) {
		t.Fatalf("disabled bind accepted: %v", err)
	}
	status, err = issuer.SetTrashEnabled(ctx, actor, status.Version, true, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := withFence(bind); err == nil || errors.Is(err, rollback) {
		t.Fatalf("old selection accepted after re-enable: %v", err)
	}

	// Retrashing is a new cycle: the old grace row does not attach to it,
	// and quota pressure cannot bypass the independent 24-hour minimum.
	if _, err := owner.Exec(ctx, `update public.records set trashed_at=clock_timestamp()-interval '23 hours' where record_id=$1`, first.RecordID); err != nil {
		t.Fatal(err)
	}
	selection, err = issuer.selectTrashPolicy(ctx, "select")
	if err != nil || len(selection.Candidates) != 0 {
		t.Fatalf("minimum age: %+v %v", selection, err)
	}
	if _, err := owner.Exec(ctx, `update public.records set trashed_at=clock_timestamp()-interval '2 days' where record_id=$1`, first.RecordID); err != nil {
		t.Fatal(err)
	}
	selection, err = issuer.selectTrashPolicy(ctx, "select")
	if err != nil || len(selection.Candidates) != 1 || selection.Candidates[0].Reason != "expiry" {
		t.Fatalf("new cycle expiry: %+v %v", selection, err)
	}
	items, err = policy.TrashItems(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.RecordID == first.RecordID && item.GraceUntil != nil {
			t.Fatalf("stale grace attached to new cycle: %+v", item)
		}
	}

	// Releasing a shared identity requires selecting every managed owner.
	second := seedAdmittedOutboxRecord(t, ctx, runtime, f.Data.Gate, "c89trashsecond")
	if _, err := owner.Exec(ctx, `update public.records set lifecycle='trashed',trashed_at=clock_timestamp()-interval '25 hours' where record_id=$1`, second.RecordID); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []struct{ id, record, revision string }{
		{"att_c89shared", second.RecordID, second.RevisionID},
	} {
		if _, err := owner.Exec(ctx, `insert into public.record_attachments(attachment_id,record_id,attachment_state,display_name,media_type,logical_size_bytes,blob_key,blob_object_version,created_by) values($1,$2,'available',$1,'text/plain',$3,$4,$5,$6)`, ref.id, ref.record, object.SizeBytes, object.Key, object.VersionID, actor); err != nil {
			t.Fatal(err)
		}
		if _, err := owner.Exec(ctx, `insert into public.record_revision_attachments(record_id,revision_id,ordinal,attachment_id) values($1,$2,0,$3)`, ref.record, ref.revision, ref.id); err != nil {
			t.Fatal(err)
		}
	}
	status, err = policy.Update(ctx, actor, status.Version, 365, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	items, err = policy.TrashItems(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if (item.RecordID == first.RecordID || item.RecordID == second.RecordID) && !item.Suggested {
			t.Fatalf("shared owners not both suggested: %+v", items)
		}
	}
	if _, err := owner.Exec(ctx, `insert into public.record_attachments(attachment_id,record_id,attachment_state,display_name,media_type,logical_size_bytes,blob_key,blob_object_version,created_by) values('att_c89protected',$1,'available','protected','text/plain',$2,$3,$4,$5)`, protected.RecordID, object.SizeBytes, object.Key, object.VersionID, actor); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `insert into public.record_revision_attachments(record_id,revision_id,ordinal,attachment_id) values($1,$2,0,'att_c89protected')`, protected.RecordID, protected.RevisionID); err != nil {
		t.Fatal(err)
	}
	items, err = policy.TrashItems(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Suggested {
			t.Fatalf("protected shared identity counted toward managed reduction: %+v", items)
		}
	}
}

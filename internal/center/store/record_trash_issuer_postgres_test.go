package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/activity"
	"houfeng/internal/center/attachments"
	"houfeng/internal/center/evidence"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordcollaboration"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/records"
	"houfeng/internal/center/recordsearch"
)

// RunV2TrashPolicyIssuer exercises actual C88 policy selection, admitted V2
// issuance, uncertain commit recovery and the real V2 purge worker.
func RunV2TrashPolicyIssuer(t *testing.T, portability func(*PostgresRecordDeletionRepository) (recorddeletion.Adapter, error)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	f := newC88RecordTrashFixture(t, ctx)
	for _, phase := range []string{"missing_wiring", "wired_worker_offline", "live_worker_ready"} {
		f.CheckReadiness(t, ctx, phase)
	}
	data := f.Data
	actor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: "usr_aaaaaaaaaaaaaaaaaaaaaaaa", Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := data.platform.db.Exec(ctx, `update public.users set is_supervisor=true where user_id=$1`, actor.UserID); err != nil {
		t.Fatal(err)
	}
	birth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(data.Runtime, data.Gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := NewPostgresRecordDeletionIssuer(NewPostgresRecordDeletionRepository(data.Runtime, data.Gate), recordsPostgresActiveDeletionDeployment(t, ctx, data.platform), birth, recorddeletion.UnavailableDeletionBackupInventorySource{}, recorddeletion.ServiceOptions{OwnerID: "trash_policy", OwnerLeaseDuration: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	repository := newRevisionMutationAdmittedRepository(t, data)
	lifecycle, err := records.NewRecordLifecycleService(newRecordsPostgresAuthorization(t, data.Runtime, data.Gate), repository)
	if err != nil {
		t.Fatal(err)
	}
	createTrash := func(key string) string {
		t.Helper()
		created, err := repository.CommitRevision(ctx, revisionBirthBatchCommandForActor(t, ctx, data, recordsPostgresCompleteRevisionInput(t, key), key, actor))
		if err != nil {
			t.Fatal(err)
		}
		_, err = lifecycle.ChangeTrashState(ctx, records.RecordTrashStateRequest{Actor: actor, RecordID: created.RecordID,
			CurrentRevisionID: created.RevisionID, LockVersion: created.LockVersion, AuthorizationEpoch: created.AuthorizationEpoch,
			TargetLifecycle: records.LifecycleTrashed, IdempotencyKey: key + "-trash", IdempotencyOwnerID: "trash_policy_test",
			OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		return created.RecordID
	}
	first, second := createTrash("trash-policy-first"), createTrash("trash-policy-second")
	survivor, err := repository.CommitRevision(ctx, revisionBirthBatchCommandForActor(t, ctx, data, recordsPostgresCompleteRevisionInput(t, "trash-policy-survivor"), "trash-policy-survivor", actor))
	if err != nil {
		t.Fatal(err)
	}
	blob, ok := data.Blobs.(*attachments.LocalBlobStore)
	if !ok {
		t.Fatal("missing local blob namespace")
	}
	writer, err := attachments.NewManagedBlobWriter(blob, attachments.BackendKindLocal, NewPostgresLocalBlobRepository(data.Runtime, localBlobFixtureWitness(t, data.Runtime), nil))
	if err != nil {
		t.Fatal(err)
	}
	shared := seedPostgresManagedBlob(t, ctx, data.platform, writer, []byte("trash policy shared attachment"))
	exclusive := seedPostgresManagedBlob(t, ctx, data.platform, writer, []byte("trash policy exclusive attachment"))
	for _, written := range []attachments.WrittenBlob{shared, exclusive} {
		object := written.Version
		if _, err := data.platform.db.Exec(ctx, `insert into public.blob_objects(blob_key,sha256_digest,object_version,size_bytes,backend_kind,namespace_id) values($1,$2,$3,$4,'local',$5)`, object.Key, object.SHA256[:], object.VersionID, object.SizeBytes, blob.Namespace().NamespaceID); err != nil {
			t.Fatal(err)
		}
	}
	for _, item := range []struct {
		attachmentID, recordID string
		object                 attachments.ObjectVersion
	}{
		{"att_policyshared", second, shared.Version},
		{"att_policysurvivor", survivor.RecordID, shared.Version},
		{"att_policyexclusive", first, exclusive.Version},
	} {
		if _, err := data.platform.db.Exec(ctx, `insert into public.record_attachments(attachment_id,project_id,record_id,attachment_state,display_name,media_type,logical_size_bytes,blob_key,blob_object_version,created_by) values($1,'default',$2,'available',$1,'text/plain',$3,$4,$5,$6)`, item.attachmentID, item.recordID, item.object.SizeBytes, item.object.Key, item.object.VersionID, actor.UserID); err != nil {
			t.Fatal(err)
		}
		if _, err := data.platform.db.Exec(ctx, `insert into public.record_revision_attachments(record_id,revision_id,ordinal,attachment_id) select record_id,current_revision_id,0,$2 from public.records where record_id=$1`, item.recordID, item.attachmentID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := data.platform.db.Exec(ctx, `update public.attachment_quota_accounts set logical_bytes=$1,physical_bytes=$2 where project_id='default'`, 2*shared.Version.SizeBytes+exclusive.Version.SizeBytes, shared.Version.SizeBytes+exclusive.Version.SizeBytes); err != nil {
		t.Fatal(err)
	}
	if _, err := issuer.selectTrashPolicy(ctx, "activate"); err != nil {
		t.Fatal(err)
	}
	// Advance fixture clock facts, not the server clock, to exercise the actual
	// DB-time expiry decision without waiting for the mandatory grace period.
	if _, err := data.platform.db.Exec(ctx, `update record_platform_internal.record_trash_policy_settings set first_enabled_at=clock_timestamp()-interval '100 days'`); err != nil {
		t.Fatal(err)
	}
	if _, err := data.platform.db.Exec(ctx, `update public.records set trashed_at=clock_timestamp()-case when record_id=$1 then interval '60 days' else interval '59 days' end where record_id in ($1,$2)`, first, second); err != nil {
		t.Fatal(err)
	}
	selection, err := issuer.selectTrashPolicy(ctx, "select")
	if err != nil || len(selection.Candidates) != 2 || selection.Candidates[0].RecordID != first {
		t.Fatalf("expired selection: %+v %v", selection, err)
	}
	if _, err := NewPostgresRecordTrashPolicy(data.Runtime).Update(ctx, actor.UserID, selection.Version, 29, 1_000_000_000); err != nil {
		t.Fatal(err)
	}
	if err := issuer.issueTrashPolicyCandidate(ctx, actor, selection.Version, selection.Candidates[0]); err == nil {
		t.Fatal("stale policy selection was issued")
	}
	var gates int
	if err := data.platform.db.QueryRow(ctx, `select count(*) from public.record_deletion_gates where record_id in ($1,$2)`, first, second).Scan(&gates); err != nil || gates != 0 {
		t.Fatalf("stale selection gates=%d error=%v", gates, err)
	}

	platform := NewPostgresRecordPlatformRepository(data.Runtime, data.Gate)
	object := recordplatform.ObjectRef{ProjectID: "default", ObjectKind: "record", ObjectID: first}
	lease, err := platform.AcquireServingLease(ctx, object, recordplatform.LeaseClaimInputV1{OwnerID: "trash_lease", LeaseDuration: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	// Lose the response only after the second record's policy operation commits.
	begin := issuer.repository.platform.beginTx
	dropped := false
	issuer.repository.platform.beginTx = func(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
		tx, err := begin(ctx, options)
		if err != nil || dropped {
			return tx, err
		}
		return &trashPolicyCommitLossTx{Tx: tx, recordID: second, dropped: &dropped}, nil
	}
	err = issuer.RunTrashPolicy(ctx)
	issuer.repository.platform.beginTx = begin
	if err == nil || !dropped {
		t.Fatalf("expected first lease failure and recovered second commit, dropped=%t error=%v", dropped, err)
	}
	var firstCount, secondCount int
	var reason string
	if err := data.platform.db.QueryRow(ctx, `select (select count(*) from public.record_deletion_gates where record_id=$1), count(*), coalesce(max(o.reason_code),'') from public.record_deletion_gates g join public.record_purge_operations o using(operation_id) where g.record_id=$2`, first, second).Scan(&firstCount, &secondCount, &reason); err != nil || firstCount != 0 || secondCount != 1 || reason != "retention_replay" {
		t.Fatalf("policy issue first=%d second=%d reason=%q error=%v", firstCount, secondCount, reason, err)
	}
	status, err := NewPostgresRecordTrashPolicy(data.Runtime).Read(ctx, "")
	if err != nil || status.PhysicalReleasedBytes != nil {
		t.Fatalf("physical release before worker: %+v error=%v", status.PhysicalReleasedBytes, err)
	}

	local := NewPostgresLocalBlobRepository(f.Worker, nil, nil)
	if err := local.ConfigureDeletionWorkerAdmission(f.WorkerGate); err != nil {
		t.Fatal(err)
	}
	cleanup, err := attachments.NewLocalCleanupCoordinator(blob, local)
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err = cleanup.WithWorkerEffectAdmission(local.AdmitLocalCleanupEffect)
	if err != nil {
		t.Fatal(err)
	}
	workerRepo := NewPostgresRecordDeletionRepository(f.Worker, f.WorkerGate)
	if err := workerRepo.ConfigurePortabilityDeletionLocalCleanup(cleanup); err != nil {
		t.Fatal(err)
	}
	attachmentRepo := NewPostgresAttachmentRepository(f.Worker)
	if err := attachmentRepo.ConfigureDeletionWorkerAdmission(f.WorkerGate); err != nil {
		t.Fatal(err)
	}
	if err := attachmentRepo.ConfigureAttachmentDeletionLocalCleanup(cleanup); err != nil {
		t.Fatal(err)
	}
	workerEvidence := NewPostgresEvidenceRepository(f.Worker, f.WorkerGate, nil)
	comparison, err := NewPostgresComparisonDeletionStore(NewPostgresEvidenceRepository(data.Runtime, data.Gate, nil), workerEvidence)
	if err != nil {
		t.Fatal(err)
	}
	var adapters []recorddeletion.Adapter
	add := func(adapter recorddeletion.Adapter, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		adapters = append(adapters, adapter)
	}
	add(recorddeletion.NewCoreAdapter(workerRepo))
	add(attachments.NewDeletionAdapter(attachmentRepo))
	add(evidence.NewDeletionAdapter(workerEvidence))
	add(recorddeletion.NewMarkdownClientAdapter(workerRepo))
	add(recordsearch.NewDeletionAdapter(workerRepo))
	add(activity.NewDeletionAdapter(workerRepo))
	add(recorddeletion.NewComparisonAdapter(comparison))
	add(recordcollaboration.NewDeletionAdapter(workerRepo))
	add(portability(workerRepo))
	registry, err := recorddeletion.NewRegistry(adapters)
	if err != nil {
		t.Fatal(err)
	}
	var expiry time.Time
	if err := data.platform.db.QueryRow(ctx, `select max(owner_expires_at) from public.record_purge_operations o join public.record_deletion_gates g using(operation_id) where g.record_id in ($1,$2)`, first, second).Scan(&expiry); err != nil {
		t.Fatal(err)
	}
	waitServingTestFenceExpired(t, ctx, data.platform, expiry)
	data.RefreshHeartbeat()
	worker := recorddeletion.NewV2DeletionWorker(workerRepo, recorddeletion.NewRegistryPurger(registry), recorddeletion.DeletionWorkerOptions{OwnerID: "trash_worker", OwnerLeaseDuration: time.Minute})
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	status, err = NewPostgresRecordTrashPolicy(data.Runtime).Read(ctx, "")
	if err != nil || status.PhysicalReleasedBytes == nil || *status.PhysicalReleasedBytes != 0 {
		t.Fatalf("retained-only worker release: %+v error=%v", status.PhysicalReleasedBytes, err)
	}
	if _, err := blob.Stat(ctx, shared.Version); err != nil {
		t.Fatalf("shared object after retained-only purge: %v", err)
	}
	if err := platform.ReleaseObjectContentLease(ctx, object, lease.Owner); err != nil {
		t.Fatal(err)
	}
	if err := issuer.RunTrashPolicy(ctx); err != nil {
		t.Fatal(err)
	}
	if err := data.platform.db.QueryRow(ctx, `select owner_expires_at from public.record_purge_operations o join public.record_deletion_gates g using(operation_id) where g.record_id=$1`, first).Scan(&expiry); err != nil {
		t.Fatal(err)
	}
	waitServingTestFenceExpired(t, ctx, data.platform, expiry)
	data.RefreshHeartbeat()
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var remaining, completed int
	if err := data.platform.db.QueryRow(ctx, `select (select count(*) from public.records where record_id in ($1,$2)), count(*) from public.record_purge_operations o join public.deletion_reservations r using(reservation_id) where r.object_id in ($1,$2) and o.reason_code='retention_replay' and o.operation_state='online_purged'`, first, second).Scan(&remaining, &completed); err != nil || remaining != 0 || completed != 2 {
		t.Fatalf("worker completion remaining=%d completed=%d error=%v", remaining, completed, err)
	}
	var deleted, retained int
	if err := data.platform.db.QueryRow(ctx, `select count(*) filter (where blob_key=$1 and object_version=$2 and physical_delete_result='deleted' and deletion_state='completed' and receipt_digest is not null), count(*) filter (where blob_key=$3 and object_version=$4 and physical_delete_result='retained_referenced' and deletion_state='completed' and receipt_digest is not null) from public.blob_gc_deletions where operation_id in (select operation_id from record_platform_internal.record_trash_policy_bindings)`, exclusive.Version.Key, exclusive.Version.VersionID, shared.Version.Key, shared.Version.VersionID).Scan(&deleted, &retained); err != nil || deleted != 1 || retained != 1 {
		t.Fatalf("physical receipts deleted=%d retained=%d error=%v", deleted, retained, err)
	}
	if _, err := blob.Stat(ctx, exclusive.Version); !errors.Is(err, attachments.ErrBlobNotFound) {
		t.Fatalf("exclusive object after purge: %v", err)
	}
	if _, err := blob.Stat(ctx, shared.Version); err != nil {
		t.Fatalf("shared object after purge: %v", err)
	}
	status, err = NewPostgresRecordTrashPolicy(data.Runtime).Read(ctx, "")
	if err != nil || status.PhysicalReleasedBytes == nil || *status.PhysicalReleasedBytes != exclusive.Version.SizeBytes {
		t.Fatalf("physical release after worker: %+v error=%v", status.PhysicalReleasedBytes, err)
	}

	// Model an unlink that happened before its completion was recorded. The
	// actual worker must observe absence and persist its own terminal receipt.
	absentRecord := createTrash("trash-policy-already-absent")
	absent := seedPostgresManagedBlob(t, ctx, data.platform, writer, []byte("trash policy interrupted deletion"))
	if _, err := data.platform.db.Exec(ctx, `insert into public.blob_objects(blob_key,sha256_digest,object_version,size_bytes,backend_kind,namespace_id) values($1,$2,$3,$4,'local',$5)`, absent.Version.Key, absent.Version.SHA256[:], absent.Version.VersionID, absent.Version.SizeBytes, blob.Namespace().NamespaceID); err != nil {
		t.Fatal(err)
	}
	if _, err := data.platform.db.Exec(ctx, `insert into public.record_attachments(attachment_id,project_id,record_id,attachment_state,display_name,media_type,logical_size_bytes,blob_key,blob_object_version,created_by) values('att_policyabsent','default',$1,'available','absent.txt','text/plain',$2,$3,$4,$5)`, absentRecord, absent.Version.SizeBytes, absent.Version.Key, absent.Version.VersionID, actor.UserID); err != nil {
		t.Fatal(err)
	}
	if _, err := data.platform.db.Exec(ctx, `insert into public.record_revision_attachments(record_id,revision_id,ordinal,attachment_id) select record_id,current_revision_id,0,'att_policyabsent' from public.records where record_id=$1`, absentRecord); err != nil {
		t.Fatal(err)
	}
	if _, err := data.platform.db.Exec(ctx, `update public.attachment_quota_accounts set logical_bytes=logical_bytes+$1,physical_bytes=physical_bytes+$1 where project_id='default'`, absent.Version.SizeBytes); err != nil {
		t.Fatal(err)
	}
	if _, err := data.platform.db.Exec(ctx, `update public.records set trashed_at=clock_timestamp()-interval '60 days' where record_id=$1`, absentRecord); err != nil {
		t.Fatal(err)
	}
	if err := issuer.RunTrashPolicy(ctx); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(blob.Namespace().RootPath, absent.Version.Key)); err != nil {
		t.Fatal(err)
	}
	if err := data.platform.db.QueryRow(ctx, `select owner_expires_at from public.record_purge_operations o join public.record_deletion_gates g using(operation_id) where g.record_id=$1`, absentRecord).Scan(&expiry); err != nil {
		t.Fatal(err)
	}
	waitServingTestFenceExpired(t, ctx, data.platform, expiry)
	data.RefreshHeartbeat()
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var absentReceipts int
	if err := data.platform.db.QueryRow(ctx, `select count(*) from public.blob_gc_deletions g join record_platform_internal.record_trash_policy_bindings b using(operation_id) where b.record_id=$1 and g.blob_key=$2 and g.deletion_state='completed' and g.physical_delete_result='already_absent' and g.receipt_digest is not null`, absentRecord, absent.Version.Key).Scan(&absentReceipts); err != nil || absentReceipts != 1 {
		t.Fatalf("missing worker absence receipt: count=%d error=%v", absentReceipts, err)
	}
	status, err = NewPostgresRecordTrashPolicy(data.Runtime).Read(ctx, "")
	if err != nil || status.PhysicalReleasedBytes != nil {
		t.Fatalf("ambiguous absent release must be unknown: %+v error=%v", status.PhysicalReleasedBytes, err)
	}

	runTrashPolicyIssuerRaces(t, ctx, f, issuer, actor, createTrash)
}

func runTrashPolicyIssuerRaces(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, issuer *PostgresRecordDeletionIssuer, actor recordauth.ActorScope, createTrash func(string) string) {
	t.Helper()
	data := f.Data
	candidateFor := func(recordID string) (trashPolicySelection, trashPolicyCandidate) {
		t.Helper()
		if _, err := data.platform.db.Exec(ctx, `update public.records set trashed_at=clock_timestamp()-interval '60 days' where record_id=$1`, recordID); err != nil {
			t.Fatal(err)
		}
		selection, err := issuer.selectTrashPolicy(ctx, "select")
		if err != nil {
			t.Fatal(err)
		}
		for _, candidate := range selection.Candidates {
			if candidate.RecordID == recordID {
				return selection, candidate
			}
		}
		t.Fatalf("record %s missing from policy selection: %+v", recordID, selection)
		return trashPolicySelection{}, trashPolicyCandidate{}
	}
	noGate := func(recordID string) {
		t.Helper()
		var count int
		if err := data.platform.db.QueryRow(ctx, `select count(*) from public.record_deletion_gates where record_id=$1`, recordID).Scan(&count); err != nil || count != 0 {
			t.Fatalf("unexpected gate for %s: count=%d error=%v", recordID, count, err)
		}
	}
	permissionRecord := createTrash("trash-policy-permission-drift")
	selection, candidate := candidateFor(permissionRecord)
	permissionCtx, permissionCancel := context.WithTimeout(ctx, 30*time.Second)
	permissionData := data
	permissionData.Runtime = revisionBirthBatchRuntimePool(t, permissionCtx, data.Runtime)
	permissionPID := int(postgresCollaborationBackendPID(t, permissionCtx, permissionData.Runtime))
	permissionBirth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(permissionData.Runtime, permissionData.Gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	permissionIssuer, err := NewPostgresRecordDeletionIssuer(NewPostgresRecordDeletionRepository(permissionData.Runtime, permissionData.Gate), issuer.deploymentID, permissionBirth, recorddeletion.UnavailableDeletionBackupInventorySource{}, issuer.options)
	if err != nil {
		t.Fatal(err)
	}
	revocation, err := data.platform.db.Begin(permissionCtx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = revocation.Rollback(context.Background()) }()
	var revocationPID int
	if err := revocation.QueryRow(permissionCtx, `select pg_backend_pid()`).Scan(&revocationPID); err != nil {
		t.Fatal(err)
	}
	if _, err := revocation.Exec(permissionCtx, `update public.users set is_supervisor=false where user_id=$1`, actor.UserID); err != nil {
		t.Fatal(err)
	}
	permissionResult := make(chan error, 1)
	go func() {
		permissionResult <- permissionIssuer.issueTrashPolicyCandidate(permissionCtx, actor, selection.Version, candidate)
	}()
	waitForPostgresBlockingPID(t, permissionCtx, data.platform.db, permissionPID, revocationPID)
	if err := revocation.Commit(permissionCtx); err != nil {
		t.Fatal(err)
	}
	permissionErr := <-permissionResult
	permissionCancel()
	if _, err := data.platform.db.Exec(ctx, `update public.users set is_supervisor=true where user_id=$1`, actor.UserID); err != nil {
		t.Fatal(err)
	}
	if permissionErr == nil {
		t.Fatal("policy issuance accepted revoked supervisor authority")
	}
	noGate(permissionRecord)

	for _, restoreFirst := range []bool{true, false} {
		name := "issue-first"
		if restoreFirst {
			name = "restore-first"
		}
		recordID := createTrash("trash-policy-" + name)
		selection, candidate := candidateFor(recordID)
		var revision string
		var lockVersion, authorizationEpoch uint64
		if err := data.platform.db.QueryRow(ctx, `select current_revision_id,lock_version,authorization_epoch from public.records where record_id=$1`, recordID).Scan(&revision, &lockVersion, &authorizationEpoch); err != nil {
			t.Fatal(err)
		}
		request := records.RecordTrashStateRequest{Actor: actor, RecordID: recordID, CurrentRevisionID: revision,
			LockVersion: lockVersion, AuthorizationEpoch: authorizationEpoch, TargetLifecycle: records.LifecycleActive,
			IdempotencyKey: "policy-restore-" + name, IdempotencyOwnerID: "trash_policy_test", OwnerLeaseDuration: time.Minute,
			IdempotencyTTL: time.Hour, OutboxTTL: time.Hour}
		issueData, restoreData := data, data
		issueData.Runtime = revisionBirthBatchRuntimePool(t, ctx, data.Runtime)
		restoreData.Runtime = revisionBirthBatchRuntimePool(t, ctx, data.Runtime)
		issueBirth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(issueData.Runtime, issueData.Gate, nil), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		raceIssuer, err := NewPostgresRecordDeletionIssuer(NewPostgresRecordDeletionRepository(issueData.Runtime, issueData.Gate), issuer.deploymentID, issueBirth, recorddeletion.UnavailableDeletionBackupInventorySource{}, issuer.options)
		if err != nil {
			t.Fatal(err)
		}
		restoreRepo := newRevisionMutationAdmittedRepository(t, restoreData)
		restoreService, err := records.NewRecordLifecycleService(newRecordsPostgresAuthorization(t, restoreData.Runtime, restoreData.Gate), restoreRepo)
		if err != nil {
			t.Fatal(err)
		}
		raceCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		reached := make(chan struct{})
		release := make(chan struct{})
		var holderPID, blockedPID int
		if restoreFirst {
			holderPID = int(postgresCollaborationBackendPID(t, raceCtx, restoreData.Runtime))
			blockedPID = int(postgresCollaborationBackendPID(t, raceCtx, issueData.Runtime))
			begin := restoreRepo.platform.beginTx
			restoreRepo.platform.beginTx = func(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
				tx, err := begin(ctx, options)
				if err != nil {
					return nil, err
				}
				return &trashPolicyRaceTx{Tx: tx, recordID: recordID, restore: true, reached: reached, release: release}, nil
			}
		} else {
			holderPID = int(postgresCollaborationBackendPID(t, raceCtx, issueData.Runtime))
			blockedPID = int(postgresCollaborationBackendPID(t, raceCtx, restoreData.Runtime))
			begin := raceIssuer.repository.platform.beginTx
			raceIssuer.repository.platform.beginTx = func(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
				tx, err := begin(ctx, options)
				if err != nil {
					return nil, err
				}
				return &trashPolicyRaceTx{Tx: tx, recordID: recordID, reached: reached, release: release}, nil
			}
		}
		issueResult, restoreResult := make(chan error, 1), make(chan error, 1)
		issue := func() {
			issueResult <- raceIssuer.issueTrashPolicyCandidate(raceCtx, actor, selection.Version, candidate)
		}
		restore := func() { _, err := restoreService.ChangeTrashState(raceCtx, request); restoreResult <- err }
		if restoreFirst {
			go restore()
		} else {
			go issue()
		}
		select {
		case <-reached:
		case <-raceCtx.Done():
			cancel()
			t.Fatalf("%s transaction did not reach commit", name)
		}
		if restoreFirst {
			go issue()
		} else {
			go restore()
		}
		waitForPostgresBlockingPID(t, raceCtx, data.platform.db, blockedPID, holderPID)
		close(release)
		issueErr, restoreErr := <-issueResult, <-restoreResult
		cancel()
		if restoreFirst {
			if restoreErr != nil || issueErr == nil {
				t.Fatalf("restore-first restore=%v issue=%v", restoreErr, issueErr)
			}
			noGate(recordID)
		} else if issueErr != nil || restoreErr == nil {
			t.Fatalf("issue-first issue=%v restore=%v", issueErr, restoreErr)
		} else {
			var gated bool
			if err := data.platform.db.QueryRow(ctx, `select exists(select 1 from public.record_deletion_gates where record_id=$1)`, recordID).Scan(&gated); err != nil || !gated {
				t.Fatalf("issue-first gate=%t error=%v", gated, err)
			}
		}
	}
}

type trashPolicyRaceTx struct {
	pgx.Tx
	recordID string
	restore  bool
	reached  chan struct{}
	release  chan struct{}
}

func (tx *trashPolicyRaceTx) Commit(ctx context.Context) error {
	var ready bool
	statement := `select exists(select 1 from public.record_deletion_gates where record_id=$1)`
	if tx.restore {
		statement = `select exists(select 1 from public.records where record_id=$1 and lifecycle='active')`
	}
	if err := tx.Tx.QueryRow(ctx, statement, tx.recordID).Scan(&ready); err != nil {
		return err
	}
	if ready {
		close(tx.reached)
		select {
		case <-tx.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return tx.Tx.Commit(ctx)
}

type trashPolicyCommitLossTx struct {
	pgx.Tx
	recordID string
	dropped  *bool
}

func (tx *trashPolicyCommitLossTx) Commit(ctx context.Context) error {
	var committed bool
	if err := tx.Tx.QueryRow(ctx, `select exists(select 1 from public.record_deletion_previews p join public.record_purge_operations o on o.operation_id=p.operation_id where p.record_id=$1 and o.reason_code='retention_replay')`, tx.recordID).Scan(&committed); err != nil {
		return err
	}
	if err := tx.Tx.Commit(ctx); err != nil {
		return err
	}
	if committed && !*tx.dropped {
		*tx.dropped = true
		return errors.New("test: policy issue committed but response lost")
	}
	return nil
}

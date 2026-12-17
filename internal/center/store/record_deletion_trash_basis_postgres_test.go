package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/records"
)

func TestPostgresIntegrationC89DeletionTrashBasis(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	f := newC89RecordTrashFixture(t, ctx)
	for _, phase := range []string{"missing_wiring", "wired_worker_offline", "live_worker_ready"} {
		f.CheckReadiness(t, ctx, phase)
	}
	data := f.Data
	actor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: "usr_aaaaaaaaaaaaaaaaaaaaaaaa", Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault})
	if err != nil {
		t.Fatal(err)
	}
	birth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(data.Runtime, data.Gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := NewGuardedRecordDeletionIssuer(NewPostgresRecordDeletionRepository(data.Runtime, data.Gate), recordsPostgresActiveDeletionDeployment(t, ctx, data.platform), birth, recorddeletion.UnavailableDeletionBackupInventorySource{}, recorddeletion.ServiceOptions{OwnerID: "trash_basis", OwnerLeaseDuration: time.Second}, &guardedIssuerTestReadiness{identity: [32]byte{1}})
	if err != nil {
		t.Fatal(err)
	}
	issuer.ConfigureTrashProtection()
	repository := newRevisionMutationAdmittedRepository(t, data)
	lifecycle, err := records.NewRecordLifecycleService(newRecordsPostgresAuthorization(t, data.Runtime, data.Gate), repository)
	if err != nil {
		t.Fatal(err)
	}
	created, err := repository.CommitRevision(ctx, revisionBirthBatchCommandForActor(t, ctx, data, recordsPostgresCompleteRevisionInput(t, "trash basis"), "trash-basis-create", actor))
	if err != nil {
		t.Fatal(err)
	}
	change := func(target records.Lifecycle, revision string, lock, epoch uint64, key string) records.RecordLifecycleResult {
		t.Helper()
		result, err := lifecycle.ChangeTrashState(ctx, records.RecordTrashStateRequest{Actor: actor, RecordID: created.RecordID, CurrentRevisionID: revision, LockVersion: lock, AuthorizationEpoch: epoch, TargetLifecycle: target, IdempotencyKey: key, IdempotencyOwnerID: "trash_basis", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour})
		if err != nil {
			t.Fatalf("change lifecycle to %s: %v", target, err)
		}
		return result
	}
	trashed := change(records.LifecycleTrashed, created.RevisionID, created.LockVersion, created.AuthorizationEpoch, "trash-basis-trash-one")
	basis := recorddeletion.TrashPreviewBasis{CurrentRevisionID: trashed.CurrentRevisionID, LockVersion: trashed.LockVersion, AuthorizationEpoch: trashed.AuthorizationEpoch, TrashedAt: trashed.ChangedAt}
	request := recorddeletion.PreviewRequest{Actor: actor, RecordID: created.RecordID, TrashBasis: &basis}
	assertStale := func(label string, b recorddeletion.TrashPreviewBasis) {
		t.Helper()
		var before, after int
		if err := data.platform.db.QueryRow(ctx, `select count(*) from public.record_deletion_previews where record_id=$1`, created.RecordID).Scan(&before); err != nil {
			t.Fatal(err)
		}
		request.TrashBasis = &b
		if _, err := issuer.Preview(ctx, request); !errors.Is(err, recorddeletion.ErrDeletionPreviewStale) {
			t.Fatalf("%s: preview error=%v, want stale", label, err)
		}
		if err := data.platform.db.QueryRow(ctx, `select count(*) from public.record_deletion_previews where record_id=$1`, created.RecordID).Scan(&after); err != nil || before != after {
			t.Fatalf("%s: stale preview persisted: %d -> %d, %v", label, before, after, err)
		}
	}
	wrong := basis
	wrong.CurrentRevisionID = "rrv_different"
	assertStale("revision drift", wrong)
	wrong = basis
	wrong.LockVersion++
	assertStale("lock drift", wrong)
	wrong = basis
	wrong.AuthorizationEpoch++
	assertStale("authorization drift", wrong)
	wrong = basis
	wrong.TrashedAt = wrong.TrashedAt.Add(time.Microsecond)
	assertStale("trash cycle drift", wrong)

	restored := change(records.LifecycleActive, trashed.CurrentRevisionID, trashed.LockVersion, trashed.AuthorizationEpoch, "trash-basis-restore-one")
	assertStale("restore before preview", basis)
	request.TrashBasis = nil
	if _, err := issuer.Preview(ctx, request); err != nil {
		t.Fatalf("manual active preview: %v", err)
	}
	retrashed := change(records.LifecycleTrashed, restored.CurrentRevisionID, restored.LockVersion, restored.AuthorizationEpoch, "trash-basis-trash-two")
	assertStale("old trash cycle", basis)
	basis = recorddeletion.TrashPreviewBasis{CurrentRevisionID: retrashed.CurrentRevisionID, LockVersion: retrashed.LockVersion, AuthorizationEpoch: retrashed.AuthorizationEpoch, TrashedAt: retrashed.ChangedAt.In(time.FixedZone("offset", 2*60*60))}
	request.TrashBasis = &basis
	preview, err := issuer.Preview(ctx, request)
	if err != nil {
		t.Fatalf("matching basis preview: %v", err)
	}
	token, err := recordplatform.ParseDeletionRequestTokenTransportV1(preview.Token.Transport())
	if err != nil {
		t.Fatal(err)
	}
	change(records.LifecycleActive, retrashed.CurrentRevisionID, retrashed.LockVersion, retrashed.AuthorizationEpoch, "trash-basis-restore-two")
	before := issuerDeletionSnapshot(t, ctx, data.platform, created.RecordID, preview.ReservationID)
	_, err = issuer.Execute(ctx, recorddeletion.ExecuteRequest{Actor: actor, RecordID: created.RecordID, ReservationID: preview.ReservationID, Token: token, ReasonCode: recorddeletion.DeletionReasonUserConfirmed})
	if !errors.Is(err, recorddeletion.ErrDeletionPreviewStale) {
		t.Fatalf("restore after preview execute: %v", err)
	}
	if after := issuerDeletionSnapshot(t, ctx, data.platform, created.RecordID, preview.ReservationID); before != after {
		t.Fatalf("stale execute wrote deletion state: before=%s after=%s", before, after)
	}
}

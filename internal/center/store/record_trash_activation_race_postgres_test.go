package store

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/records"
)

// The lifecycle and toggle calls use the real admitted runtime and are paused
// just before commit, after each has acquired its normal decision fence.
func TestPostgresIntegrationC89TrashActivationLifecycleRace(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	f := newC89RecordTrashFixture(t, ctx)
	const actorID = "usr_aaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := f.Data.platform.db.Exec(ctx, `update public.users set is_supervisor=true where user_id=$1`, actorID); err != nil {
		t.Fatal(err)
	}
	actor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: actorID, Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault})
	if err != nil {
		t.Fatal(err)
	}
	policy := NewPostgresRecordTrashPolicy(f.Data.Runtime)
	status, err := policy.Read(ctx, "")
	if err != nil || status.Enabled {
		t.Fatalf("initial policy: %+v %v", status, err)
	}

	for _, trashFirst := range []bool{true, false} {
		name := "enable-first"
		if trashFirst {
			name = "trash-first"
		}
		t.Run(name, func(t *testing.T) {
			raceCtx, stop := context.WithTimeout(ctx, 30*time.Second)
			defer stop()
			created := seedAdmittedOutboxRecord(t, raceCtx, f.Data.Runtime, f.Data.Gate, "c89-activation-"+name)
			trashData, toggleData := f.Data, f.Data
			trashData.Runtime = revisionBirthBatchRuntimePool(t, raceCtx, f.Data.Runtime)
			toggleData.Runtime = revisionBirthBatchRuntimePool(t, raceCtx, f.Data.Runtime)
			defer trashData.Runtime.Close()
			defer toggleData.Runtime.Close()
			trashPID := int(postgresCollaborationBackendPID(t, raceCtx, trashData.Runtime))
			togglePID := int(postgresCollaborationBackendPID(t, raceCtx, toggleData.Runtime))
			repo := newRevisionMutationAdmittedRepository(t, trashData)
			lifecycle, err := records.NewRecordLifecycleService(newRecordsPostgresAuthorization(t, trashData.Runtime, trashData.Gate), repo)
			if err != nil {
				t.Fatal(err)
			}
			birth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(toggleData.Runtime, toggleData.Gate, nil), nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			issuer, err := NewGuardedRecordDeletionIssuer(NewPostgresRecordDeletionRepository(toggleData.Runtime, toggleData.Gate), recordsPostgresActiveDeletionDeployment(t, raceCtx, f.Data.platform), birth, recorddeletion.UnavailableDeletionBackupInventorySource{}, recorddeletion.ServiceOptions{OwnerID: "activation_race", OwnerLeaseDuration: time.Second}, &guardedIssuerTestReadiness{identity: [32]byte{1}})
			if err != nil {
				t.Fatal(err)
			}
			reached, release := make(chan struct{}), make(chan struct{})
			platform := issuer.repository.platform
			if trashFirst {
				platform = repo.platform
			}
			begin := platform.beginTx
			platform.beginTx = func(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
				tx, err := begin(ctx, options)
				if err != nil {
					return nil, err
				}
				return &trashActivationRaceTx{Tx: tx, recordID: created.RecordID, pauseTrash: trashFirst, reached: reached, release: release}, nil
			}
			type lifecycleOutcome struct {
				result records.RecordLifecycleResult
				err    error
			}
			type toggleOutcome struct {
				status RecordTrashStatus
				err    error
			}
			trashDone, toggleDone := make(chan lifecycleOutcome, 1), make(chan toggleOutcome, 1)
			change := func(target records.Lifecycle, revision string, lockVersion, epoch uint64, key string) (records.RecordLifecycleResult, error) {
				return lifecycle.ChangeTrashState(raceCtx, records.RecordTrashStateRequest{Actor: actor, RecordID: created.RecordID, CurrentRevisionID: revision, LockVersion: lockVersion, AuthorizationEpoch: epoch, TargetLifecycle: target, IdempotencyKey: key, IdempotencyOwnerID: "activation_race", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour})
			}
			trash := func() {
				result, err := change(records.LifecycleTrashed, created.RevisionID, created.LockVersion, created.AuthorizationEpoch, "c89-trash-"+name)
				trashDone <- lifecycleOutcome{result, err}
			}
			toggle := func() {
				result, err := issuer.SetTrashEnabled(raceCtx, actorID, status.Version, true, true)
				toggleDone <- toggleOutcome{result, err}
			}
			if trashFirst {
				go trash()
			} else {
				go toggle()
			}
			select {
			case <-reached:
			case <-raceCtx.Done():
				t.Fatalf("%s holder did not reach commit: %v", name, raceCtx.Err())
			}
			if trashFirst {
				go toggle()
				waitForPostgresBlockingPID(t, raceCtx, f.Data.platform.db, togglePID, trashPID)
			} else {
				go trash()
				waitForPostgresBlockingPID(t, raceCtx, f.Data.platform.db, trashPID, togglePID)
			}
			close(release)
			trashed, toggled := <-trashDone, <-toggleDone
			platform.beginTx = begin
			if trashed.err != nil || toggled.err != nil || !toggled.status.Enabled {
				t.Fatalf("%s trash=%+v toggle=%+v", name, trashed, toggled)
			}
			status = toggled.status
			var actual time.Time
			if err := f.Data.platform.db.QueryRow(raceCtx, `select trashed_at from public.records where record_id=$1`, created.RecordID).Scan(&actual); err != nil {
				t.Fatal(err)
			}
			if !actual.Equal(trashed.result.ChangedAt) {
				t.Fatalf("lifecycle timestamp differs from stored cycle: %v != %v", trashed.result.ChangedAt, actual)
			}
			var enabledAt time.Time
			if err := f.Data.platform.db.QueryRow(raceCtx, `select enabled_at from record_platform_internal.record_trash_automation where singleton`).Scan(&enabledAt); err != nil {
				t.Fatal(err)
			}
			items, err := policy.TrashItems(raceCtx, actorID)
			if err != nil {
				t.Fatal(err)
			}
			var item *TrashItem
			for i := range items {
				if items[i].RecordID == created.RecordID {
					item = &items[i]
					break
				}
			}
			if item == nil || !item.TrashedAt.Equal(actual) {
				t.Fatalf("missing exact trash cycle: %+v", items)
			}
			if trashFirst {
				if actual.After(enabledAt) || item.GraceUntil == nil || item.GraceUntil.Before(enabledAt.Add(30*24*time.Hour)) {
					t.Fatalf("pre-enable cycle lost frozen grace: trash=%v enabled=%v item=%+v", actual, enabledAt, item)
				}
				// A restore and later trash transition use fresh lifecycle CAS values.
				restored, err := change(records.LifecycleActive, trashed.result.CurrentRevisionID, trashed.result.LockVersion, trashed.result.AuthorizationEpoch, "c89-restore-"+name)
				if err != nil {
					t.Fatal(err)
				}
				retrashed, err := change(records.LifecycleTrashed, restored.CurrentRevisionID, restored.LockVersion, restored.AuthorizationEpoch, "c89-retrash-"+name)
				if err != nil {
					t.Fatal(err)
				}
				items, err = policy.TrashItems(raceCtx, actorID)
				if err != nil {
					t.Fatal(err)
				}
				for _, next := range items {
					if next.RecordID == created.RecordID {
						if !next.TrashedAt.Equal(retrashed.ChangedAt) || next.TrashedAt.Equal(actual) || next.GraceUntil != nil {
							t.Fatalf("old grace leaked to retrash: %+v", next)
						}
						item = &next
					}
				}
				if !item.TrashedAt.Equal(retrashed.ChangedAt) {
					t.Fatal("retrashing missing from items")
				}
			} else if actual.Before(enabledAt) || item.GraceUntil != nil {
				t.Fatalf("post-enable cycle was timestamped before decision: trash=%v enabled=%v item=%+v", actual, enabledAt, item)
			}
			status, err = issuer.SetTrashEnabled(raceCtx, actorID, status.Version, false, false)
			if err != nil || status.Enabled {
				t.Fatalf("disable after race: %+v %v", status, err)
			}
		})
	}
}

type trashActivationRaceTx struct {
	pgx.Tx
	recordID         string
	pauseTrash       bool
	reached, release chan struct{}
}

func (tx *trashActivationRaceTx) Commit(ctx context.Context) error {
	var ready bool
	var err error
	if tx.pauseTrash {
		err = tx.Tx.QueryRow(ctx, `select exists(select 1 from public.records where record_id=$1 and lifecycle='trashed')`, tx.recordID).Scan(&ready)
	} else {
		err = tx.Tx.QueryRow(ctx, `select (public.record_trash_policy('{"op":"enabled"}'::jsonb)->>'enabled')::boolean`).Scan(&ready)
	}
	if err != nil {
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

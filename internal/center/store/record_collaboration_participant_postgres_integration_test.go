package store

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordcollaboration"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/records"
)

func TestPostgresIntegrationCollaborationMembershipReaderExactDefaultProjectMatrix(t *testing.T) {
	ctx := context.Background()
	fixture := newRecordsPostgresFixture(t, ctx)
	seedCollaborationRevisionUsers(t, ctx, fixture)
	if _, err := fixture.db.Exec(ctx, `
		update public.users
		set role = case user_id
			when 'usr_bbbbbbbbbbbbbbbbbbbbbbbb' then 'viewer'
			when 'usr_cccccccccccccccccccccccc' then 'future_role'
			else role
		end`); err != nil {
		t.Fatalf("seed non-admin collaboration roles: %v", err)
	}
	runtimePool := fixture.openDirectRuntimePool(t, ctx, "collaboration-membership-matrix", 1)
	tx, err := runtimePool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin collaboration membership transaction: %v", err)
	}
	reader := NewPostgresCollaborationMembershipReader()
	actor, err := reader.ReadMemberActor(ctx, tx, recordauth.ProjectIDDefault, "usr_aaaaaaaaaaaaaaaaaaaaaaaa")
	if err != nil {
		t.Fatalf("ReadMemberActor(admin) error = %v", err)
	}
	if actor.UserID != "usr_aaaaaaaaaaaaaaaaaaaaaaaa" || actor.Role != recordauth.RoleProjectAdmin {
		t.Fatalf("ReadMemberActor(admin) = %#v", actor)
	}
	for _, candidate := range []struct {
		name      string
		projectID recordauth.ProjectID
		userID    string
	}{
		{name: "missing", projectID: recordauth.ProjectIDDefault, userID: "usr_eeeeeeeeeeeeeeeeeeeeeeee"},
		{name: "other role", projectID: recordauth.ProjectIDDefault, userID: "usr_bbbbbbbbbbbbbbbbbbbbbbbb"},
		{name: "unknown role", projectID: recordauth.ProjectIDDefault, userID: "usr_cccccccccccccccccccccccc"},
		{name: "other project", projectID: "other", userID: "usr_aaaaaaaaaaaaaaaaaaaaaaaa"},
		{name: "malformed id", projectID: recordauth.ProjectIDDefault, userID: "usr_invalid"},
	} {
		if _, err := reader.ReadMemberActor(ctx, tx, candidate.projectID, candidate.userID); !errors.Is(err, recordcollaboration.ErrMembershipDenied) {
			t.Fatalf("ReadMemberActor(%s) error = %v, want ErrMembershipDenied", candidate.name, err)
		}
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback collaboration membership transaction: %v", err)
	}
	if _, err := reader.ReadMemberActor(ctx, tx, recordauth.ProjectIDDefault, "usr_aaaaaaaaaaaaaaaaaaaaaaaa"); !errors.Is(err, recordcollaboration.ErrMembershipUnavailable) {
		t.Fatalf("ReadMemberActor(closed transaction) error = %v, want ErrMembershipUnavailable", err)
	}
}

func TestPostgresIntegrationCollaborationRevisionParticipantKeepsSubmicrosecondFollowUpStable(t *testing.T) {
	ctx := context.Background()
	signed := NewImportAttachmentGCBackendFixture(t, ctx, attachments.BackendKindLocal, false)
	seedRevisionMutationDiscoveryUsers(t, ctx, signed)
	fixture := signed.platform
	seedCollaborationRevisionUsers(t, ctx, fixture)
	repository := newRevisionMutationAdmittedRepository(t, signed, NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()))

	followUp := time.Date(2026, time.August, 19, 8, 0, 0, 123456789, time.FixedZone("UTC+8", 8*60*60))
	firstInput := collaborationRevisionInput(t, collaborationRevisionInputValues{
		ownerID:    "usr_bbbbbbbbbbbbbbbbbbbbbbbb",
		followUpAt: &followUp,
	})
	create := revisionBirthBatchCommand(t, ctx, signed, firstInput, "collaboration-follow-up-precision-create")
	first, err := repository.CommitRevision(ctx, create)
	if err != nil {
		t.Fatalf("CommitRevision(create precision fixture) error = %v", err)
	}
	secondInput := collaborationRevisionInput(t, collaborationRevisionInputValues{
		ownerID:    "usr_dddddddddddddddddddddddd",
		followUpAt: &followUp,
	})
	second, err := repository.CommitRevision(ctx, recordsPostgresRevisionCommand(
		t, recordplatform.OperationKindRecordUpdate, first.RecordID, first.RevisionID,
		first.LockVersion, first.AuthorizationEpoch, secondInput,
		"collaboration-follow-up-precision-revise",
	))
	if err != nil {
		t.Fatalf("CommitRevision(revise precision fixture) error = %v", err)
	}
	assertPostgresCollaborationRevisionFacts(t, ctx, fixture, second, []string{
		"record_owner_changed",
		"record_revised",
	})
	var outboxKinds []string
	if err := fixture.db.QueryRow(ctx, `
		select array_agg(event_kind order by outbox_row_id)
		from public.record_outbox
		where subject_kind = 'record' and subject_id = $1 and authorization_epoch = $2`,
		second.RecordID, int64(second.AuthorizationEpoch),
	).Scan(&outboxKinds); err != nil {
		t.Fatalf("read precision revision outbox facts: %v", err)
	}
	if want := []string{
		recordplatform.OutboxEventKindRecordOwnerChanged,
		recordplatform.OutboxEventKindRecordUpdated,
	}; !reflect.DeepEqual(outboxKinds, want) {
		t.Fatalf("precision revision outbox facts = %#v, want %#v", outboxKinds, want)
	}
}

func TestPostgresIntegrationCollaborationRevisionParticipantCreateAndRestoreFacts(t *testing.T) {
	ctx := context.Background()
	signed := NewImportAttachmentGCBackendFixture(t, ctx, attachments.BackendKindLocal, false)
	seedRevisionMutationDiscoveryUsers(t, ctx, signed)
	fixture := signed.platform
	seedCollaborationRevisionUsers(t, ctx, fixture)
	repository := newRevisionMutationAdmittedRepository(t, signed, NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()))

	firstFollowUp := time.Date(2026, time.August, 19, 8, 0, 0, 0, time.UTC)
	firstInput := collaborationRevisionInput(t, collaborationRevisionInputValues{
		ownerID:        "usr_bbbbbbbbbbbbbbbbbbbbbbbb",
		participantIDs: []string{"usr_cccccccccccccccccccccccc"},
		followUpAt:     &firstFollowUp,
	})
	create := revisionBirthBatchCommand(t, ctx, signed, firstInput, "collaboration-create")
	first, err := repository.CommitRevision(ctx, create)
	if err != nil {
		t.Fatalf("CommitRevision(create collaboration) error = %v", err)
	}
	assertPostgresCollaborationFollowers(t, ctx, fixture, first.RecordID, map[string][3]bool{
		"usr_aaaaaaaaaaaaaaaaaaaaaaaa": {true, false, false},
		"usr_bbbbbbbbbbbbbbbbbbbbbbbb": {false, true, false},
		"usr_cccccccccccccccccccccccc": {false, false, true},
	})
	assertPostgresCollaborationRevisionFacts(t, ctx, fixture, first, []string{
		"record_created",
		"record_follow_up_changed",
		"record_owner_changed",
		"record_participant_changed",
	})
	assertPostgresCollaborationOutboxOrder(t, ctx, fixture, first.RecordID, []string{
		recordplatform.OutboxEventKindRecordOwnerChanged,
		recordplatform.OutboxEventKindRecordParticipantChanged,
		recordplatform.OutboxEventKindRecordCreated,
	})

	secondFollowUp := firstFollowUp.Add(2 * time.Hour)
	secondInput := collaborationRevisionInput(t, collaborationRevisionInputValues{
		ownerID:        "usr_dddddddddddddddddddddddd",
		participantIDs: []string{"usr_cccccccccccccccccccccccc"},
		followUpAt:     &secondFollowUp,
	})
	second, err := repository.CommitRevision(ctx, recordsPostgresRevisionCommand(
		t,
		recordplatform.OperationKindRecordUpdate,
		first.RecordID,
		first.RevisionID,
		first.LockVersion,
		first.AuthorizationEpoch,
		secondInput,
		"collaboration-revise",
	))
	if err != nil {
		t.Fatalf("CommitRevision(revise collaboration) error = %v", err)
	}

	restoreCommand := recordsPostgresRevisionCommand(
		t,
		recordplatform.OperationKindRecordUpdate,
		second.RecordID,
		second.RevisionID,
		second.LockVersion,
		second.AuthorizationEpoch,
		firstInput,
		"collaboration-restore",
	)
	restoreCommand.ActivityKind = records.DomainActivityRecordRestored
	restored, err := repository.CommitRevision(ctx, restoreCommand)
	if err != nil {
		t.Fatalf("CommitRevision(restore collaboration) error = %v", err)
	}
	assertPostgresCollaborationFollowers(t, ctx, fixture, restored.RecordID, map[string][3]bool{
		"usr_aaaaaaaaaaaaaaaaaaaaaaaa": {true, false, false},
		"usr_bbbbbbbbbbbbbbbbbbbbbbbb": {false, true, false},
		"usr_cccccccccccccccccccccccc": {false, false, true},
	})
	assertPostgresCollaborationRevisionFacts(t, ctx, fixture, restored, []string{
		"record_follow_up_changed",
		"record_owner_changed",
		"record_restored",
	})

	var staleOwnerFollowers int
	if err := fixture.db.QueryRow(ctx, `
		select count(*)::int
		from public.record_followers
		where record_id = $1 and user_id = 'usr_dddddddddddddddddddddddd'`, restored.RecordID).Scan(&staleOwnerFollowers); err != nil {
		t.Fatalf("count stale restored owner followers: %v", err)
	}
	if staleOwnerFollowers != 0 {
		t.Fatalf("stale restored owner followers = %d, want 0", staleOwnerFollowers)
	}
}

func TestPostgresIntegrationCollaborationRevisionParticipantFailureMatrixRollsBackWholeRevision(t *testing.T) {
	ctx := context.Background()
	signed := NewImportAttachmentGCBackendFixture(t, ctx, attachments.BackendKindLocal, false)
	seedRevisionMutationDiscoveryUsers(t, ctx, signed)
	fixture := signed.platform
	seedCollaborationRevisionUsers(t, ctx, fixture)

	projectInput := collaborationRevisionInput(t, collaborationRevisionInputValues{
		ownerID:        "usr_bbbbbbbbbbbbbbbbbbbbbbbb",
		participantIDs: []string{"usr_cccccccccccccccccccccccc"},
	})
	tests := []struct {
		name    string
		input   records.CompleteRevisionInput
		cleanup func()
	}{
		{
			name: "membership",
			input: collaborationRevisionInput(t, collaborationRevisionInputValues{
				ownerID: "usr_eeeeeeeeeeeeeeeeeeeeeeee",
			}),
		},
		{
			name:  "visibility",
			input: collaborationRestrictedRevisionInput(t, recordauth.SourceStateLive),
		},
		{
			name:  "source floor",
			input: collaborationRestrictedRevisionInput(t, recordauth.SourceStateTombstoned),
		},
		{
			name:  "follower",
			input: projectInput,
		},
		{
			name:  "activity",
			input: projectInput,
		},
		{
			name:  "outbox",
			input: projectInput,
		},
	}

	for index := range tests {
		tt := &tests[index]
		switch tt.name {
		case "follower", "activity", "outbox":
			cleanup := installCollaborationRevisionFailureTrigger(t, ctx, fixture, tt.name)
			tt.cleanup = cleanup
		}
		participants := []records.RevisionParticipant{
			NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()),
		}
		repository := newRevisionMutationAdmittedRepository(t, signed, participants...)
		key := fmt.Sprintf("collaboration-rollback-%d", index)
		command := revisionBirthBatchCommand(t, ctx, signed, tt.input, key)
		result, err := repository.CommitRevision(ctx, command)
		if tt.cleanup != nil {
			var pgErr *pgconn.PgError
			if result != (records.RevisionCommitResult{}) || !errors.As(err, &pgErr) || pgErr.Code != "55000" || pgErr.Message != "collaboration stage failed" {
				t.Fatalf("CommitRevision(%s) = (%#v, %v), want tagged trigger failure", tt.name, result, err)
			}
		} else if err == nil {
			t.Fatalf("CommitRevision(%s) = %#v, want failure", tt.name, result)
		}
		if tt.cleanup != nil {
			tt.cleanup()
		}
		assertPostgresCollaborationRevisionRolledBack(t, ctx, fixture, command.RecordID, key)
	}
}

func TestPostgresIntegrationCollaborationRevisionRejectsLiveDeletionFence(t *testing.T) {
	ctx := context.Background()
	signed := NewImportAttachmentGCBackendFixture(t, ctx, attachments.BackendKindLocal, false)
	seedRevisionMutationDiscoveryUsers(t, ctx, signed)
	fixture := signed.platform
	seedCollaborationRevisionUsers(t, ctx, fixture)
	repository := newRevisionMutationAdmittedRepository(t, signed,
		NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()))
	birthCommand := revisionBirthBatchCommand(t, ctx, signed,
		collaborationRevisionInput(t, collaborationRevisionInputValues{ownerID: "usr_bbbbbbbbbbbbbbbbbbbbbbbb"}), "collab-fenced-create")
	created, err := repository.CommitRevision(ctx, birthCommand)
	if err != nil {
		t.Fatalf("create collaboration record: %v", err)
	}
	// Seed the lease through the fixture; revisions use the restricted runtime.
	if _, err := fixture.db.Exec(ctx, `insert into public.deletion_fence_leases
		(project_id,object_kind,object_id,owner_id,owner_generation,expires_at)
		values ('default','record',$1,'collaboration_fence',1,clock_timestamp()+interval '1 minute')`, created.RecordID); err != nil {
		t.Fatalf("seed live deletion fence: %v", err)
	}
	before := snapshotPostgresCollaborationRecordState(t, ctx, fixture, created.RecordID)
	command := recordsPostgresRevisionCommand(t, recordplatform.OperationKindRecordUpdate, created.RecordID,
		created.RevisionID, created.LockVersion, created.AuthorizationEpoch,
		collaborationRevisionInput(t, collaborationRevisionInputValues{ownerID: "usr_cccccccccccccccccccccccc"}), "collab-fenced-update")
	if result, err := repository.CommitRevision(ctx, command); !errors.Is(err, records.ErrRecordDeletionReserved) || result != (records.RevisionCommitResult{}) {
		t.Fatalf("fenced revision = (%#v, %v), want deletion reservation", result, err)
	}
	if after := snapshotPostgresCollaborationRecordState(t, ctx, fixture, created.RecordID); !reflect.DeepEqual(after, before) {
		t.Fatalf("fenced revision changed durable state: before=%#v after=%#v", before, after)
	}
	assertPostgresCollaborationIdempotencyAbsent(t, ctx, fixture, command.Idempotency.Key.Key)
}

func TestPostgresIntegrationCollaborationRevisionParticipantFailureRollsBackReviseAndRestore(t *testing.T) {
	ctx := context.Background()
	signed := NewImportAttachmentGCBackendFixture(t, ctx, attachments.BackendKindLocal, false)
	seedRevisionMutationDiscoveryUsers(t, ctx, signed)
	fixture := signed.platform
	seedCollaborationRevisionUsers(t, ctx, fixture)
	tests := []struct {
		name    string
		flow    collaborationCutPointFlow
		trigger string
	}{
		{name: "revise follower", flow: collaborationCutPointRevise, trigger: "follower"},
		{name: "revise activity", flow: collaborationCutPointRevise, trigger: "activity"},
		{name: "restore follower", flow: collaborationCutPointRestore, trigger: "follower"},
		{name: "restore outbox", flow: collaborationCutPointRestore, trigger: "outbox_participant"},
	}
	for index, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recordID := fmt.Sprintf("rec_pgcollabrollback%02d", index)
			key := fmt.Sprintf("collaboration-existing-rollback-%02d", index)
			before, command := preparePostgresCollaborationCutPointFlow(t, ctx, signed, recordID, key, tt.flow)
			cleanup := installCollaborationRevisionFailureTrigger(t, ctx, fixture, tt.trigger)
			defer func() {
				if cleanup != nil {
					cleanup()
				}
			}()
			repository := newRevisionMutationAdmittedRepository(t, signed,
				NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()))
			result, err := repository.CommitRevision(ctx, command)
			var pgErr *pgconn.PgError
			if result != (records.RevisionCommitResult{}) || !errors.As(err, &pgErr) || pgErr.Code != "55000" || pgErr.Message != "collaboration stage failed" {
				t.Fatalf("CommitRevision() = (%#v, %v), want tagged trigger failure", result, err)
			}
			if after := snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID); !reflect.DeepEqual(after, before) {
				t.Fatalf("record state changed across failed %s: before=%#v after=%#v", tt.flow, before, after)
			}
			assertPostgresCollaborationIdempotencyAbsent(t, ctx, fixture, key)

			cleanup()
			cleanup = nil
			committed, err := repository.CommitRevision(ctx, command)
			if err != nil || !committed.Created || committed.Replayed || committed.RecordID != command.RecordID ||
				int64(committed.RevisionNo) != before.CurrentRevisionNo+1 {
				t.Fatalf("retry after %s rollback = (%#v, %v), want one new revision", tt.flow, committed, err)
			}
			committedState := snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID)
			if committedState.RevisionCount != before.RevisionCount+1 || committedState.CurrentRevisionID != committed.RevisionID ||
				committedState.CurrentRevisionID == before.CurrentRevisionID || committedState.CurrentRevisionNo != int64(committed.RevisionNo) {
				t.Fatalf("retry did not publish exactly one revision: before=%#v after=%#v result=%#v", before, committedState, committed)
			}
			baseKind := "record_revised"
			if tt.flow == collaborationCutPointRestore {
				baseKind = "record_restored"
			}
			assertPostgresCollaborationRevisionFacts(t, ctx, fixture, committed, []string{
				baseKind, "record_owner_changed", "record_participant_changed", "record_follow_up_changed",
			})
			wantOutbox := make([]string, 0, len(before.Outbox)+3)
			for _, row := range before.Outbox {
				wantOutbox = append(wantOutbox, row.EventKind)
			}
			wantOutbox = append(wantOutbox, recordplatform.OutboxEventKindRecordOwnerChanged,
				recordplatform.OutboxEventKindRecordParticipantChanged, recordplatform.OutboxEventKindRecordUpdated)
			assertPostgresCollaborationOutboxOrder(t, ctx, fixture, command.RecordID, wantOutbox)
			if len(committedState.Outbox) != len(before.Outbox)+3 || !reflect.DeepEqual(committedState.Outbox[:len(before.Outbox)], before.Outbox) {
				t.Fatalf("retry changed existing outbox facts or added unexpected facts: before=%#v after=%#v", before.Outbox, committedState.Outbox)
			}
			for _, row := range committedState.Outbox[len(before.Outbox) : len(before.Outbox)+2] {
				if row.SourceVersion != int64(committed.RevisionNo) || row.AuthorizationEpoch != int64(committed.AuthorizationEpoch) {
					t.Fatalf("collaboration outbox fact has wrong revision binding: row=%#v result=%#v", row, committed)
				}
			}
			replayed, err := repository.CommitRevision(ctx, command)
			if err != nil || !replayed.Replayed || !replayed.CommittedAt.Equal(committed.CommittedAt) {
				t.Fatalf("replay after %s rollback = (%#v, %v), want replay of %#v", tt.flow, replayed, err, committed)
			}
			replayed.Replayed = false
			replayed.CommittedAt = committed.CommittedAt
			if replayed != committed {
				t.Fatalf("replay result differs from committed revision: first=%#v replay=%#v", committed, replayed)
			}
			if after := snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID); !reflect.DeepEqual(after, committedState) {
				t.Fatalf("replay changed committed state: before=%#v after=%#v", committedState, after)
			}
		})
	}
}

func TestPostgresIntegrationCollaborationRevisionParticipantConcurrentSameBaseKeepsWinnerFollowers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	signed := NewImportAttachmentGCBackendFixture(t, ctx, attachments.BackendKindLocal, false)
	seedRevisionMutationDiscoveryUsers(t, ctx, signed)
	fixture := signed.platform
	seedCollaborationRevisionUsers(t, ctx, fixture)
	seedRepository := newRevisionMutationAdmittedRepository(t, signed,
		NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()))
	seedInput := collaborationRevisionInput(t, collaborationRevisionInputValues{ownerID: "usr_bbbbbbbbbbbbbbbbbbbbbbbb"})
	seedCommand := revisionBirthBatchCommand(t, ctx, signed, seedInput, "collaboration-race-seed")
	seed, err := seedRepository.CommitRevision(ctx, seedCommand)
	if err != nil {
		t.Fatalf("CommitRevision(seed) error = %v", err)
	}

	firstInput := collaborationRevisionInput(t, collaborationRevisionInputValues{ownerID: "usr_cccccccccccccccccccccccc"})
	secondInput := collaborationRevisionInput(t, collaborationRevisionInputValues{ownerID: "usr_dddddddddddddddddddddddd"})
	firstPool := revisionBirthBatchRuntimePool(t, ctx, signed.Runtime)
	secondPool := revisionBirthBatchRuntimePool(t, ctx, signed.Runtime)
	firstPID := postgresCollaborationBackendPID(t, ctx, firstPool)
	secondPID := postgresCollaborationBackendPID(t, ctx, secondPool)

	firstReachedHold := make(chan struct{})
	releaseFirst := make(chan struct{})
	hold := &postgresCollaborationBlockingParticipant{
		reached: firstReachedHold,
		release: releaseFirst,
	}
	firstFixture, secondFixture := signed, signed
	firstFixture.Runtime, secondFixture.Runtime = firstPool, secondPool
	firstRepository := newRevisionMutationAdmittedRepository(t, firstFixture,
		NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()), hold)
	secondRepository := newRevisionMutationAdmittedRepository(t, secondFixture,
		NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()))
	firstCommand := recordsPostgresRevisionCommand(
		t, recordplatform.OperationKindRecordUpdate, seed.RecordID, seed.RevisionID,
		seed.LockVersion, seed.AuthorizationEpoch, firstInput, "collaboration-race-first",
	)
	secondCommand := recordsPostgresRevisionCommand(
		t, recordplatform.OperationKindRecordUpdate, seed.RecordID, seed.RevisionID,
		seed.LockVersion, seed.AuthorizationEpoch, secondInput, "collaboration-race-second",
	)
	firstResult := make(chan error, 1)
	go func() {
		_, err := firstRepository.CommitRevision(ctx, firstCommand)
		firstResult <- err
	}()
	select {
	case <-firstReachedHold:
	case <-ctx.Done():
		t.Fatalf("first revision did not reach transaction hold: %v", ctx.Err())
	}

	secondStarted := make(chan struct{})
	secondResult := make(chan error, 1)
	go func() {
		close(secondStarted)
		_, err := secondRepository.CommitRevision(ctx, secondCommand)
		secondResult <- err
	}()
	select {
	case <-secondStarted:
	case <-ctx.Done():
		t.Fatalf("second revision did not start: %v", ctx.Err())
	}
	blockers := waitForPostgresCollaborationBlocker(t, ctx, fixture, secondPID, firstPID)
	if !slices.Contains(blockers, firstPID) {
		t.Fatalf("second backend blockers = %#v, want first backend %d", blockers, firstPID)
	}
	select {
	case err := <-secondResult:
		t.Fatalf("second revision completed before first release: %v", err)
	default:
	}
	close(releaseFirst)
	select {
	case err := <-firstResult:
		if err != nil {
			t.Fatalf("first revision error = %v", err)
		}
	case <-ctx.Done():
		t.Fatalf("first revision did not finish after release: %v", ctx.Err())
	}
	select {
	case err := <-secondResult:
		if !errors.Is(err, records.ErrRecordRevisionConflict) {
			t.Fatalf("blocked second revision error = %v, want ErrRecordRevisionConflict", err)
		}
	case <-ctx.Done():
		t.Fatalf("second revision did not finish after first commit: %v", ctx.Err())
	}
	var ownerFollowers []string
	rows, err := fixture.db.Query(ctx, `
		select user_id
		from public.record_followers
		where record_id = $1 and follows_owner
		order by user_id`, seed.RecordID)
	if err != nil {
		t.Fatalf("query concurrent owner followers: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var userID string
		if err := rows.Scan(&userID); err != nil {
			t.Fatalf("scan concurrent owner follower: %v", err)
		}
		ownerFollowers = append(ownerFollowers, userID)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate concurrent owner followers: %v", err)
	}
	if !reflect.DeepEqual(ownerFollowers, []string{firstInput.OwnerID()}) {
		t.Fatalf("concurrent owner followers = %#v, want first winner %q", ownerFollowers, firstInput.OwnerID())
	}
}

type postgresCollaborationBlockingParticipant struct {
	reached     chan struct{}
	release     chan struct{}
	reachedOnce sync.Once
}

func (*postgresCollaborationBlockingParticipant) Name() string { return "zzz_collaboration_test_hold" }

func (*postgresCollaborationBlockingParticipant) MutationResources(context.Context, pgx.Tx, records.RevisionCommitCommand) (records.RevisionMutationResources, error) {
	return records.RevisionMutationResources{}, nil
}

func (participant *postgresCollaborationBlockingParticipant) ApplyRevision(
	ctx context.Context,
	_ pgx.Tx,
	_ records.RevisionCommitted,
) error {
	participant.reachedOnce.Do(func() { close(participant.reached) })
	select {
	case <-participant.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func postgresCollaborationBackendPID(t *testing.T, ctx context.Context, pool *pgxpool.Pool) int32 {
	t.Helper()
	connection, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire collaboration backend: %v", err)
	}
	defer connection.Release()
	var pid int32
	if err := connection.QueryRow(ctx, `select pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatalf("read collaboration backend pid: %v", err)
	}
	return pid
}

func waitForPostgresCollaborationBlocker(
	t *testing.T,
	ctx context.Context,
	fixture recordPlatformPostgresFixture,
	waitingPID int32,
	wantBlocker int32,
) []int32 {
	t.Helper()
	for {
		var blockers []int32
		if err := fixture.db.QueryRow(ctx, `select pg_blocking_pids($1)`, waitingPID).Scan(&blockers); err != nil {
			t.Fatalf("read collaboration backend blockers: %v", err)
		}
		if slices.Contains(blockers, wantBlocker) {
			return blockers
		}
		select {
		case <-ctx.Done():
			t.Fatalf("backend %d did not block on backend %d: %v", waitingPID, wantBlocker, ctx.Err())
		default:
		}
	}
}

type collaborationCutPointFlow string

const (
	collaborationCutPointCreate  collaborationCutPointFlow = "create"
	collaborationCutPointRevise  collaborationCutPointFlow = "revise"
	collaborationCutPointRestore collaborationCutPointFlow = "restore"
)

type postgresCollaborationFollowerState struct {
	UserID           string
	FollowerVersion  int64
	ManualPreference string
	Author           bool
	Owner            bool
	Participant      bool
	Comment          bool
	Mention          bool
	Action           bool
	RecordFenceEpoch int64
}

type postgresCollaborationActivityState struct {
	ActivityID    string
	RevisionID    string
	EventKind     string
	SourceEventID string
	SourceVersion int64
}

type postgresCollaborationOutboxState struct {
	RowID              int64
	EventKind          string
	SourceVersion      int64
	AuthorizationEpoch int64
}

type postgresCollaborationRecordState struct {
	CurrentRevisionID  string
	CurrentRevisionNo  int64
	LockVersion        int64
	AuthorizationEpoch int64
	Lifecycle          string
	RevisionCount      int
	Followers          []postgresCollaborationFollowerState
	Activities         []postgresCollaborationActivityState
	Outbox             []postgresCollaborationOutboxState
}

func preparePostgresCollaborationCutPointFlow(
	t *testing.T,
	ctx context.Context,
	signed ImportAttachmentGCFixture,
	recordID string,
	idempotencyKey string,
	flow collaborationCutPointFlow,
) (postgresCollaborationRecordState, records.RevisionCommitCommand) {
	t.Helper()
	fixture := signed.platform
	firstFollowUp := time.Date(2026, time.August, 19, 8, 0, 0, 0, time.UTC)
	secondFollowUp := firstFollowUp.Add(2 * time.Hour)
	firstInput := collaborationRevisionInput(t, collaborationRevisionInputValues{
		title:          recordID + " first",
		ownerID:        "usr_bbbbbbbbbbbbbbbbbbbbbbbb",
		participantIDs: []string{"usr_cccccccccccccccccccccccc"},
		followUpAt:     &firstFollowUp,
	})
	secondInput := collaborationRevisionInput(t, collaborationRevisionInputValues{
		title:   recordID + " second",
		ownerID: "usr_dddddddddddddddddddddddd",
		participantIDs: []string{
			"usr_bbbbbbbbbbbbbbbbbbbbbbbb",
			"usr_cccccccccccccccccccccccc",
		},
		followUpAt: &secondFollowUp,
	})
	if flow == collaborationCutPointCreate {
		return postgresCollaborationRecordState{}, revisionBirthBatchCommand(t, ctx, signed, secondInput, idempotencyKey)
	}
	goodRepository := newRevisionMutationAdmittedRepository(t, signed,
		NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()))
	seedCommand := revisionBirthBatchCommand(t, ctx, signed, firstInput, idempotencyKey+"-seed-create")
	first, err := goodRepository.CommitRevision(ctx, seedCommand)
	if err != nil {
		t.Fatalf("CommitRevision(seed create) error = %v", err)
	}
	recordID = first.RecordID
	if flow == collaborationCutPointRevise {
		seedPostgresCollaborationRetainedStaleFollower(t, ctx, fixture, recordID)
		return snapshotPostgresCollaborationRecordState(t, ctx, fixture, recordID), recordsPostgresRevisionCommand(
			t, recordplatform.OperationKindRecordUpdate, recordID, first.RevisionID,
			first.LockVersion, first.AuthorizationEpoch, secondInput, idempotencyKey,
		)
	}
	second, err := goodRepository.CommitRevision(ctx, recordsPostgresRevisionCommand(
		t, recordplatform.OperationKindRecordUpdate, recordID, first.RevisionID,
		first.LockVersion, first.AuthorizationEpoch, secondInput,
		idempotencyKey+"-seed-revise",
	))
	if err != nil {
		t.Fatalf("CommitRevision(seed revise) error = %v", err)
	}
	seedPostgresCollaborationRetainedStaleFollower(t, ctx, fixture, recordID)
	command := recordsPostgresRevisionCommand(
		t, recordplatform.OperationKindRecordUpdate, recordID, second.RevisionID,
		second.LockVersion, second.AuthorizationEpoch, firstInput, idempotencyKey,
	)
	command.ActivityKind = records.DomainActivityRecordRestored
	return snapshotPostgresCollaborationRecordState(t, ctx, fixture, recordID), command
}

func seedPostgresCollaborationRetainedStaleFollower(
	t *testing.T,
	ctx context.Context,
	fixture recordPlatformPostgresFixture,
	recordID string,
) {
	t.Helper()
	if _, err := fixture.db.Exec(ctx, `
		insert into public.record_followers (
			project_id, record_id, user_id, follower_version,
			follows_owner, follows_comment, record_fence_epoch
		) values ('default', $1, 'usr_eeeeeeeeeeeeeeeeeeeeeeee', 1, true, true, 0)`, recordID); err != nil {
		t.Fatalf("seed retained stale collaboration follower: %v", err)
	}
}

func snapshotPostgresCollaborationRecordState(
	t *testing.T,
	ctx context.Context,
	fixture recordPlatformPostgresFixture,
	recordID string,
) postgresCollaborationRecordState {
	t.Helper()
	var state postgresCollaborationRecordState
	if err := fixture.db.QueryRow(ctx, `
		select root.current_revision_id, revision.revision_no,
		       root.lock_version, root.authorization_epoch, root.lifecycle
		from public.records as root
		join public.record_revisions as revision
		  on revision.revision_id = root.current_revision_id
		where root.record_id = $1`, recordID).Scan(
		&state.CurrentRevisionID,
		&state.CurrentRevisionNo,
		&state.LockVersion,
		&state.AuthorizationEpoch,
		&state.Lifecycle,
	); err != nil {
		t.Fatalf("read collaboration record state: %v", err)
	}
	if err := fixture.db.QueryRow(ctx, `
		select count(*)::int from public.record_revisions where record_id = $1`, recordID,
	).Scan(&state.RevisionCount); err != nil {
		t.Fatalf("count collaboration revision state: %v", err)
	}
	followerRows, err := fixture.db.Query(ctx, `
		select user_id, follower_version, manual_preference,
		       follows_author, follows_owner, follows_participant,
		       follows_comment, follows_mention, follows_action, record_fence_epoch
		from public.record_followers
		where record_id = $1
		order by user_id`, recordID)
	if err != nil {
		t.Fatalf("query collaboration follower state: %v", err)
	}
	for followerRows.Next() {
		var follower postgresCollaborationFollowerState
		if err := followerRows.Scan(
			&follower.UserID, &follower.FollowerVersion, &follower.ManualPreference,
			&follower.Author, &follower.Owner, &follower.Participant,
			&follower.Comment, &follower.Mention, &follower.Action, &follower.RecordFenceEpoch,
		); err != nil {
			followerRows.Close()
			t.Fatalf("scan collaboration follower state: %v", err)
		}
		state.Followers = append(state.Followers, follower)
	}
	if err := followerRows.Err(); err != nil {
		followerRows.Close()
		t.Fatalf("iterate collaboration follower state: %v", err)
	}
	followerRows.Close()
	activityRows, err := fixture.db.Query(ctx, `
		select activity_id, revision_id, event_kind, source_event_id, source_version
		from public.record_domain_activities
		where record_id = $1
		order by activity_id`, recordID)
	if err != nil {
		t.Fatalf("query collaboration activity state: %v", err)
	}
	for activityRows.Next() {
		var activity postgresCollaborationActivityState
		if err := activityRows.Scan(
			&activity.ActivityID, &activity.RevisionID, &activity.EventKind,
			&activity.SourceEventID, &activity.SourceVersion,
		); err != nil {
			activityRows.Close()
			t.Fatalf("scan collaboration activity state: %v", err)
		}
		state.Activities = append(state.Activities, activity)
	}
	if err := activityRows.Err(); err != nil {
		activityRows.Close()
		t.Fatalf("iterate collaboration activity state: %v", err)
	}
	activityRows.Close()
	outboxRows, err := fixture.db.Query(ctx, `
		select outbox_row_id, event_kind, source_version, authorization_epoch
		from public.record_outbox
		where subject_kind = 'record' and subject_id = $1
		order by outbox_row_id`, recordID)
	if err != nil {
		t.Fatalf("query collaboration outbox state: %v", err)
	}
	for outboxRows.Next() {
		var outbox postgresCollaborationOutboxState
		if err := outboxRows.Scan(&outbox.RowID, &outbox.EventKind, &outbox.SourceVersion, &outbox.AuthorizationEpoch); err != nil {
			outboxRows.Close()
			t.Fatalf("scan collaboration outbox state: %v", err)
		}
		state.Outbox = append(state.Outbox, outbox)
	}
	if err := outboxRows.Err(); err != nil {
		outboxRows.Close()
		t.Fatalf("iterate collaboration outbox state: %v", err)
	}
	outboxRows.Close()
	return state
}

func assertPostgresCollaborationIdempotencyAbsent(
	t *testing.T,
	ctx context.Context,
	fixture recordPlatformPostgresFixture,
	idempotencyKey string,
) {
	t.Helper()
	var count int
	if err := fixture.db.QueryRow(ctx, `
		select count(*)::int
		from public.record_idempotency_keys
		where idempotency_key = $1`, idempotencyKey,
	).Scan(&count); err != nil {
		t.Fatalf("count collaboration idempotency state: %v", err)
	}
	if count != 0 {
		t.Fatalf("collaboration idempotency rows = %d, want 0", count)
	}
}

func seedCollaborationRevisionUsers(t *testing.T, ctx context.Context, fixture recordPlatformPostgresFixture) {
	t.Helper()
	seedRecordsPostgresUsers(t, ctx, fixture)
}

func assertPostgresCollaborationFollowers(
	t *testing.T,
	ctx context.Context,
	fixture recordPlatformPostgresFixture,
	recordID string,
	want map[string][3]bool,
) {
	t.Helper()
	rows, err := fixture.db.Query(ctx, `
		select user_id, follows_author, follows_owner, follows_participant, record_fence_epoch
		from public.record_followers
		where record_id = $1
		order by user_id`, recordID)
	if err != nil {
		t.Fatalf("query collaboration followers: %v", err)
	}
	defer rows.Close()
	got := make(map[string][3]bool)
	for rows.Next() {
		var userID string
		var flags [3]bool
		var fenceEpoch int64
		if err := rows.Scan(&userID, &flags[0], &flags[1], &flags[2], &fenceEpoch); err != nil {
			t.Fatalf("scan collaboration follower: %v", err)
		}
		if fenceEpoch != 0 {
			t.Fatalf("collaboration follower fence epoch = %d, want 0", fenceEpoch)
		}
		got[userID] = flags
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate collaboration followers: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("collaboration followers = %#v, want %#v", got, want)
	}
}

func assertPostgresCollaborationRevisionFacts(
	t *testing.T,
	ctx context.Context,
	fixture recordPlatformPostgresFixture,
	result records.RevisionCommitResult,
	want []string,
) {
	t.Helper()
	var got []string
	if err := fixture.db.QueryRow(ctx, `
		select array_agg(event_kind order by event_kind)
		from public.record_domain_activities
		where record_id = $1 and revision_id = $2`, result.RecordID, result.RevisionID).Scan(&got); err != nil {
		t.Fatalf("read collaboration revision facts: %v", err)
	}
	sort.Strings(want)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("collaboration revision facts = %#v, want %#v", got, want)
	}
}

func assertPostgresCollaborationOutboxOrder(
	t *testing.T,
	ctx context.Context,
	fixture recordPlatformPostgresFixture,
	recordID string,
	want []string,
) {
	t.Helper()
	var got []string
	if err := fixture.db.QueryRow(ctx, `
		select array_agg(event_kind order by outbox_row_id)
		from public.record_outbox
		where subject_kind = 'record' and subject_id = $1`, recordID).Scan(&got); err != nil {
		t.Fatalf("read collaboration outbox order: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("collaboration outbox order = %#v, want %#v", got, want)
	}
}

func installCollaborationRevisionFailureTrigger(
	t *testing.T,
	ctx context.Context,
	fixture recordPlatformPostgresFixture,
	stage string,
) func() {
	t.Helper()
	migratorPool := fixture.openDirectRolePool(t, ctx, fixture.migrator, "collaboration-trigger-"+stage, 1)
	functionName := "record_collaboration_test_fail_" + stage
	tableName := "record_followers"
	condition := "true"
	switch stage {
	case "later_follower":
		condition = `new.user_id = 'usr_cccccccccccccccccccccccc' and exists (
			select 1 from public.record_followers where record_id = new.record_id
			and user_id = 'usr_bbbbbbbbbbbbbbbbbbbbbbbb' and follower_version = 2
			and not follows_owner and follows_participant)`
	case "activity":
		tableName = "record_domain_activities"
		condition = "new.event_kind = 'record_owner_changed'"
	case "outbox":
		tableName = "record_outbox"
		condition = "new.event_kind = 'record_owner_changed'"
	case "outbox_owner":
		tableName = "record_outbox"
		condition = "new.event_kind = 'record_owner_changed'"
	case "outbox_participant":
		tableName = "record_outbox"
		condition = `new.event_kind = 'record_participant_changed' and exists (
			select 1 from public.record_outbox where project_id = new.project_id
			and subject_kind = new.subject_kind and subject_id = new.subject_id
			and source_version = new.source_version and event_kind = 'record_owner_changed')`
	}
	definitions := []string{
		`create function public.` + functionName + `()
			returns trigger language plpgsql as $$
			begin
				if ` + condition + ` then
					raise exception using errcode = '55000', message = 'collaboration stage failed';
				end if;
				return new;
			end
			$$`,
		`create trigger ` + functionName + ` before insert or update on public.` + tableName + `
			for each row execute function public.` + functionName + `()`,
		`grant execute on function public.` + functionName + `() to ` + pgx.Identifier{fixture.runtime}.Sanitize(),
	}
	for _, definition := range definitions {
		if _, err := migratorPool.Exec(ctx, definition); err != nil {
			t.Fatalf("install collaboration %s failure trigger: %v", stage, err)
		}
	}
	return func() {
		if _, err := migratorPool.Exec(ctx, `drop trigger `+functionName+` on public.`+tableName); err != nil {
			t.Fatalf("drop collaboration %s failure trigger: %v", stage, err)
		}
		if _, err := migratorPool.Exec(ctx, `drop function public.`+functionName+`()`); err != nil {
			t.Fatalf("drop collaboration %s failure function: %v", stage, err)
		}
	}
}

func assertPostgresCollaborationRevisionRolledBack(
	t *testing.T,
	ctx context.Context,
	fixture recordPlatformPostgresFixture,
	recordID string,
	idempotencyKey string,
) {
	t.Helper()
	var rootCount, revisionCount, followerCount, activityCount, outboxCount, idempotencyCount int
	if err := fixture.db.QueryRow(ctx, `
		select (select count(*)::int from public.records where record_id = $1),
		       (select count(*)::int from public.record_revisions where record_id = $1),
		       (select count(*)::int from public.record_followers where record_id = $1),
		       (select count(*)::int from public.record_domain_activities where record_id = $1),
		       (select count(*)::int from public.record_outbox where subject_id = $1),
		       (select count(*)::int from public.record_idempotency_keys where idempotency_key = $2)`,
		recordID, idempotencyKey,
	).Scan(&rootCount, &revisionCount, &followerCount, &activityCount, &outboxCount, &idempotencyCount); err != nil {
		t.Fatalf("count collaboration rollback rows: %v", err)
	}
	if rootCount != 0 || revisionCount != 0 || followerCount != 0 || activityCount != 0 || outboxCount != 0 || idempotencyCount != 0 {
		t.Fatalf("collaboration rollback counts = root:%d revision:%d follower:%d activity:%d outbox:%d idempotency:%d, want all zero",
			rootCount, revisionCount, followerCount, activityCount, outboxCount, idempotencyCount)
	}
}

func TestPostgresIntegrationCollaborationPreviousRevisionReadFailuresRollbackAndRetry(t *testing.T) {
	ctx := context.Background()
	signed := NewImportAttachmentGCBackendFixture(t, ctx, attachments.BackendKindLocal, false)
	seedRevisionMutationDiscoveryUsers(t, ctx, signed)
	fixture := signed.platform
	seedCollaborationRevisionUsers(t, ctx, fixture)
	tests := []struct {
		name string
		flow collaborationCutPointFlow
		cut  collaborationPreviousReadCut
	}{
		{"previous revision fact scan", collaborationCutPointRevise, collaborationPreviousRevisionScan},
		{"previous participant query", collaborationCutPointRevise, collaborationPreviousParticipantQuery},
		{"previous participant scan", collaborationCutPointRestore, collaborationPreviousParticipantScan},
		{"previous participant terminal rows error", collaborationCutPointRestore, collaborationPreviousParticipantErr},
	}
	for index, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key := fmt.Sprintf("collaboration-previous-read-%02d", index)
			before, command := preparePostgresCollaborationCutPointFlow(t, ctx, signed, fmt.Sprintf("rec_pgcollabprevious%02d", index), key, tt.flow)
			cut := &collaborationPreviousReadFault{cut: tt.cut}
			participant := &collaborationPreviousReadParticipant{
				RevisionParticipant: NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()),
				fault:               cut,
			}
			faulty := newRevisionMutationAdmittedRepository(t, signed, participant)
			if result, err := faulty.CommitRevision(ctx, command); !errors.Is(err, errCollaborationPreviousRead) || result != (records.RevisionCommitResult{}) {
				t.Fatalf("CommitRevision with injected %s = (%#v, %v), want injected failure", tt.name, result, err)
			}
			if !cut.triggered {
				t.Fatalf("injected %s was not reached", tt.name)
			}
			if tt.cut == collaborationPreviousParticipantScan && cut.scanned == 0 {
				t.Fatal("participant scan fault did not reach a real row")
			}
			if tt.cut == collaborationPreviousParticipantErr && (cut.scanned == 0 || !cut.exhausted) {
				t.Fatalf("participant iteration did not scan and exhaust real rows: scanned=%d exhausted=%t", cut.scanned, cut.exhausted)
			}
			if after := snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID); !reflect.DeepEqual(after, before) {
				t.Fatalf("failed %s changed record state: before=%#v after=%#v", tt.flow, before, after)
			}
			assertPostgresCollaborationIdempotencyAbsent(t, ctx, fixture, key)
			good := newRevisionMutationAdmittedRepository(t, signed, NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()))
			first, err := good.CommitRevision(ctx, command)
			if err != nil || !first.Created || first.Replayed {
				t.Fatalf("CommitRevision retry = (%#v, %v), want new revision", first, err)
			}
			committed := snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID)
			if committed.CurrentRevisionID != first.RevisionID || committed.CurrentRevisionID == before.CurrentRevisionID || committed.RevisionCount != before.RevisionCount+1 {
				t.Fatalf("retry did not advance record: before=%#v after=%#v result=%#v", before, committed, first)
			}
			replay, err := good.CommitRevision(ctx, command)
			if err != nil || !replay.Replayed || !replay.CommittedAt.Equal(first.CommittedAt) {
				t.Fatalf("CommitRevision replay = (%#v, %v), want replay of %#v", replay, err, first)
			}
			replay.Replayed = false
			replay.CommittedAt = first.CommittedAt
			if replay != first {
				t.Fatalf("replay result = %#v, want %#v", replay, first)
			}
			if after := snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID); !reflect.DeepEqual(after, committed) {
				t.Fatalf("replay changed record state: committed=%#v after=%#v", committed, after)
			}
		})
	}
}

type collaborationPreviousReadCut string

const (
	collaborationPreviousRevisionScan     collaborationPreviousReadCut = "revision_scan"
	collaborationPreviousParticipantQuery collaborationPreviousReadCut = "participant_query"
	collaborationPreviousParticipantScan  collaborationPreviousReadCut = "participant_scan"
	collaborationPreviousParticipantErr   collaborationPreviousReadCut = "participant_err"
)

var errCollaborationPreviousRead = errors.New("injected previous collaboration read failure")

type collaborationPreviousReadFault struct {
	cut       collaborationPreviousReadCut
	triggered bool
	scanned   int
	exhausted bool
}

type collaborationPreviousReadParticipant struct {
	records.RevisionParticipant
	fault *collaborationPreviousReadFault
}

func (participant *collaborationPreviousReadParticipant) ApplyRevision(ctx context.Context, tx pgx.Tx, committed records.RevisionCommitted) error {
	return participant.RevisionParticipant.ApplyRevision(ctx, &collaborationPreviousReadTx{Tx: tx, fault: participant.fault}, committed)
}

type collaborationPreviousReadTx struct {
	pgx.Tx
	fault *collaborationPreviousReadFault
}

func (tx *collaborationPreviousReadTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	row := tx.Tx.QueryRow(ctx, sql, args...)
	if tx.fault.cut == collaborationPreviousRevisionScan && strings.Contains(sql, "from public.record_revisions") {
		return &collaborationPreviousReadRow{Row: row, fault: tx.fault}
	}
	return row
}

func (tx *collaborationPreviousReadTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	rows, err := tx.Tx.Query(ctx, sql, args...)
	if err != nil || !strings.Contains(sql, "from public.record_revision_participants") {
		return rows, err
	}
	if tx.fault.cut == collaborationPreviousParticipantQuery {
		rows.Close()
		tx.fault.triggered = true
		return nil, errCollaborationPreviousRead
	}
	if tx.fault.cut == collaborationPreviousParticipantScan || tx.fault.cut == collaborationPreviousParticipantErr {
		return &collaborationPreviousReadRows{Rows: rows, fault: tx.fault}, nil
	}
	return rows, nil
}

type collaborationPreviousReadRow struct {
	pgx.Row
	fault *collaborationPreviousReadFault
}

func (row *collaborationPreviousReadRow) Scan(dest ...any) error {
	if err := row.Row.Scan(dest...); err != nil {
		return err
	}
	row.fault.triggered = true
	return errCollaborationPreviousRead
}

type collaborationPreviousReadRows struct {
	pgx.Rows
	fault *collaborationPreviousReadFault
}

func (rows *collaborationPreviousReadRows) Next() bool {
	next := rows.Rows.Next()
	if !next {
		rows.fault.exhausted = true
	}
	return next
}

func (rows *collaborationPreviousReadRows) Scan(dest ...any) error {
	if err := rows.Rows.Scan(dest...); err != nil {
		return err
	}
	rows.fault.scanned++
	if rows.fault.cut == collaborationPreviousParticipantScan {
		rows.fault.triggered = true
		return errCollaborationPreviousRead
	}
	return nil
}

func (rows *collaborationPreviousReadRows) Err() error {
	if err := rows.Rows.Err(); err != nil {
		return err
	}
	if rows.fault.cut == collaborationPreviousParticipantErr && rows.fault.exhausted {
		rows.fault.triggered = true
		return errCollaborationPreviousRead
	}
	return nil
}

func TestPostgresIntegrationCollaborationLaterFollowerFailureRollsBackAndReplays(t *testing.T) {
	ctx := context.Background()
	signed := NewImportAttachmentGCBackendFixture(t, ctx, attachments.BackendKindLocal, false)
	seedRevisionMutationDiscoveryUsers(t, ctx, signed)
	fixture := signed.platform
	seedCollaborationRevisionUsers(t, ctx, fixture)
	repository := newRevisionMutationAdmittedRepository(t, signed, NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()))
	before, command := preparePostgresCollaborationCutPointFlow(t, ctx, signed, "rec_pgcollablaterfollower", "collaboration-later-follower", collaborationCutPointRevise)
	if !slices.ContainsFunc(before.Followers, func(follower postgresCollaborationFollowerState) bool {
		return follower.UserID == "usr_bbbbbbbbbbbbbbbbbbbbbbbb" && follower.FollowerVersion == 1 && follower.Owner && !follower.Participant
	}) {
		t.Fatalf("seed owner follower missing or unexpected: %#v", before.Followers)
	}
	cleanup := installCollaborationRevisionFailureTrigger(t, ctx, fixture, "later_follower")
	defer func() {
		if cleanup != nil {
			cleanup()
		}
	}()
	result, err := repository.CommitRevision(ctx, command)
	var pgErr *pgconn.PgError
	if result != (records.RevisionCommitResult{}) || !errors.As(err, &pgErr) || pgErr.Code != "55000" || pgErr.Message != "collaboration stage failed" {
		t.Fatalf("later follower failure = (%#v, %v), want tagged trigger failure", result, err)
	}
	if after := snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID); !reflect.DeepEqual(after, before) {
		t.Fatalf("failed edit changed durable state: before=%#v after=%#v", before, after)
	}
	assertPostgresCollaborationIdempotencyAbsent(t, ctx, fixture, command.Idempotency.Key.Key)
	cleanup()
	cleanup = nil
	committed, err := repository.CommitRevision(ctx, command)
	if err != nil || !committed.Created || committed.Replayed || committed.RevisionNo != 2 {
		t.Fatalf("retry after follower rollback = (%#v, %v)", committed, err)
	}
	assertPostgresCollaborationFollowers(t, ctx, fixture, command.RecordID, map[string][3]bool{
		"usr_aaaaaaaaaaaaaaaaaaaaaaaa": {true, false, false},
		"usr_bbbbbbbbbbbbbbbbbbbbbbbb": {false, false, true},
		"usr_cccccccccccccccccccccccc": {false, false, true},
		"usr_dddddddddddddddddddddddd": {false, true, false},
		"usr_eeeeeeeeeeeeeeeeeeeeeeee": {false, false, false},
	})
	beforeReplay := snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID)
	if beforeReplay.RevisionCount != before.RevisionCount+1 || beforeReplay.CurrentRevisionID != committed.RevisionID ||
		!slices.ContainsFunc(beforeReplay.Followers, func(follower postgresCollaborationFollowerState) bool {
			return follower.UserID == "usr_bbbbbbbbbbbbbbbbbbbbbbbb" && follower.FollowerVersion == 2 && !follower.Owner && follower.Participant
		}) || !slices.ContainsFunc(beforeReplay.Followers, func(follower postgresCollaborationFollowerState) bool {
		return follower.UserID == "usr_eeeeeeeeeeeeeeeeeeeeeeee" && follower.Comment && !follower.Owner
	}) {
		t.Fatalf("retry did not publish expected head and followers: %#v", beforeReplay)
	}
	replayed, err := repository.CommitRevision(ctx, command)
	if err != nil || !replayed.Replayed || !replayed.CommittedAt.Equal(committed.CommittedAt) {
		t.Fatalf("replay after follower rollback = (%#v, %v)", replayed, err)
	}
	replayed.Replayed = false
	replayed.CommittedAt = committed.CommittedAt
	if replayed != committed {
		t.Fatalf("replay result differs from committed edit: first=%#v replay=%#v", committed, replayed)
	}
	if after := snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID); !reflect.DeepEqual(after, beforeReplay) {
		t.Fatalf("replay changed committed state: before=%#v after=%#v", beforeReplay, after)
	}
}

func TestPostgresIntegrationCollaborationRevisionRemainingWriteCutsRollbackRetryReplay(t *testing.T) {
	ctx := context.Background()
	signed := NewImportAttachmentGCBackendFixture(t, ctx, attachments.BackendKindLocal, false)
	seedRevisionMutationDiscoveryUsers(t, ctx, signed)
	fixture := signed.platform
	seedCollaborationRevisionUsers(t, ctx, fixture)
	tests := []struct {
		name string
		flow collaborationCutPointFlow
		cut  string
	}{
		{"acquired fence binding scan", collaborationCutPointRevise, "binding"},
		{"prune stale follower delete", collaborationCutPointRestore, "prune"},
		{"update retained stale follower", collaborationCutPointRevise, "retained"},
		{"second collaboration activity", collaborationCutPointRevise, "second_activity"},
		{"third collaboration activity", collaborationCutPointRestore, "third_activity"},
	}
	for index, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key := fmt.Sprintf("collaboration-remaining-write-%02d", index)
			before, command := preparePostgresCollaborationCutPointFlow(t, ctx, signed, fmt.Sprintf("rec_pgcollabremaining%02d", index), key, tt.flow)
			if tt.cut == "prune" {
				follower, ok := collaborationFindFollower(before, "usr_dddddddddddddddddddddddd")
				if !ok || !follower.Owner || follower.ManualPreference != "default" || follower.Author || follower.Participant || follower.Comment || follower.Mention || follower.Action {
					t.Fatalf("stale owner is not eligible for pruning: %#v, present=%t", follower, ok)
				}
				var eligible bool
				if err := fixture.db.QueryRow(ctx, `select preference_result_fingerprint is null and record_fence_epoch = 0
					from public.record_followers where record_id = $1 and user_id = 'usr_dddddddddddddddddddddddd'`, command.RecordID).Scan(&eligible); err != nil || !eligible {
					t.Fatalf("stale owner fingerprint and epoch eligibility = %t, %v", eligible, err)
				}
			}
			if tt.cut == "retained" {
				if _, err := fixture.db.Exec(ctx, `update public.record_followers set follows_participant = true,
					follower_version = follower_version + 1, updated_at = transaction_timestamp()
					where record_id = $1 and user_id = 'usr_eeeeeeeeeeeeeeeeeeeeeeee'`, command.RecordID); err != nil {
					t.Fatalf("seed retained participant source: %v", err)
				}
				before = snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID)
				follower, ok := collaborationFindFollower(before, "usr_eeeeeeeeeeeeeeeeeeeeeeee")
				if !ok || !follower.Owner || !follower.Participant || !follower.Comment {
					t.Fatalf("retained stale follower missing expected sources: %#v, present=%t", follower, ok)
				}
			}
			participant := records.RevisionParticipant(NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()))
			var fault *collaborationFenceBindingFault
			var cleanup func()
			if tt.cut == "binding" {
				fault = &collaborationFenceBindingFault{RevisionParticipant: participant}
				participant = fault
			} else {
				cleanup = installCollaborationRemainingWriteTrigger(t, ctx, fixture, tt.cut, command.RecordID)
				defer func() {
					if cleanup != nil {
						cleanup()
					}
				}()
			}
			faulty := newRevisionMutationAdmittedRepository(t, signed, participant)
			result, err := faulty.CommitRevision(ctx, command)
			if result != (records.RevisionCommitResult{}) {
				t.Fatalf("failed commit returned result %#v", result)
			}
			if fault != nil {
				if !errors.Is(err, errCollaborationFenceBindingRead) || !fault.triggered {
					t.Fatalf("binding read failure = %v, reached=%t", err, fault.triggered)
				}
			} else {
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != "P0001" || pgErr.Message != "collaboration remaining write cut: "+tt.cut {
					t.Fatalf("write cut error = %v, want tagged P0001 (P0002 indicates missing prior activity)", err)
				}
			}
			if after := snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID); !reflect.DeepEqual(after, before) {
				t.Fatalf("failed commit changed selected record state: before=%#v after=%#v", before, after)
			}
			assertPostgresCollaborationIdempotencyAbsent(t, ctx, fixture, key)
			if cleanup != nil {
				cleanup()
				cleanup = nil
			}
			good := newRevisionMutationAdmittedRepository(t, signed, NewCollaborationRevisionParticipant(NewPostgresCollaborationMembershipReader()))
			first, err := good.CommitRevision(ctx, command)
			if err != nil || !first.Created || first.Replayed {
				t.Fatalf("retry = (%#v, %v), want new revision", first, err)
			}
			committed := snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID)
			if committed.CurrentRevisionID != first.RevisionID || committed.CurrentRevisionID == before.CurrentRevisionID || committed.RevisionCount != before.RevisionCount+1 {
				t.Fatalf("retry did not create exactly one revision: before=%#v after=%#v result=%#v", before, committed, first)
			}
			if tt.cut == "prune" {
				if follower, ok := collaborationFindFollower(committed, "usr_dddddddddddddddddddddddd"); ok {
					t.Fatalf("stale owner survived prune: %#v", follower)
				}
			}
			if tt.cut == "retained" {
				old, _ := collaborationFindFollower(before, "usr_eeeeeeeeeeeeeeeeeeeeeeee")
				follower, ok := collaborationFindFollower(committed, "usr_eeeeeeeeeeeeeeeeeeeeeeee")
				if !ok || follower.Owner || follower.Participant || follower.Author || !follower.Comment || follower.FollowerVersion != old.FollowerVersion+1 {
					t.Fatalf("retained follower did not lose revision sources and retain comment: before=%#v after=%#v present=%t", old, follower, ok)
				}
			}
			if tt.cut == "second_activity" || tt.cut == "third_activity" {
				baseKind := "record_revised"
				if tt.flow == collaborationCutPointRestore {
					baseKind = "record_restored"
				}
				assertPostgresCollaborationRevisionFacts(t, ctx, fixture, first, []string{baseKind, "record_owner_changed", "record_participant_changed", "record_follow_up_changed"})
			}
			replay, err := good.CommitRevision(ctx, command)
			if err != nil || !replay.Replayed || !replay.CommittedAt.Equal(first.CommittedAt) {
				t.Fatalf("replay = (%#v, %v), want replay of %#v", replay, err, first)
			}
			replay.Replayed = false
			replay.CommittedAt = first.CommittedAt
			if replay != first {
				t.Fatalf("replay result = %#v, want %#v", replay, first)
			}
			if after := snapshotPostgresCollaborationRecordState(t, ctx, fixture, command.RecordID); !reflect.DeepEqual(after, committed) {
				t.Fatalf("replay changed selected record state: committed=%#v after=%#v", committed, after)
			}
		})
	}
}

func collaborationFindFollower(state postgresCollaborationRecordState, userID string) (postgresCollaborationFollowerState, bool) {
	for _, follower := range state.Followers {
		if follower.UserID == userID {
			return follower, true
		}
	}
	return postgresCollaborationFollowerState{}, false
}

var errCollaborationFenceBindingRead = errors.New("injected acquired collaboration fence binding scan failure")

type collaborationFenceBindingFault struct {
	records.RevisionParticipant
	triggered bool
}

func (participant *collaborationFenceBindingFault) ApplyRevision(ctx context.Context, tx pgx.Tx, committed records.RevisionCommitted) error {
	return participant.RevisionParticipant.ApplyRevision(ctx, &collaborationFenceBindingTx{Tx: tx, fault: participant}, committed)
}

type collaborationFenceBindingTx struct {
	pgx.Tx
	fault *collaborationFenceBindingFault
}

func (tx *collaborationFenceBindingTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	row := tx.Tx.QueryRow(ctx, sql, args...)
	if strings.Contains(sql, "from public.content_delivery_epochs") {
		return &collaborationFenceBindingRow{Row: row, fault: tx.fault}
	}
	return row
}

type collaborationFenceBindingRow struct {
	pgx.Row
	fault *collaborationFenceBindingFault
}

func (row *collaborationFenceBindingRow) Scan(dest ...any) error {
	if err := row.Row.Scan(dest...); err != nil {
		return err
	}
	row.fault.triggered = true
	return errCollaborationFenceBindingRead
}

func installCollaborationRemainingWriteTrigger(t *testing.T, ctx context.Context, fixture recordPlatformPostgresFixture, cut, recordID string) func() {
	t.Helper()
	migrator := fixture.openDirectRolePool(t, ctx, fixture.migrator, "collaboration-remaining-"+cut, 1)
	name := "collaboration_remaining_" + cut
	table, operation, condition, prior, returnRow := "record_followers", "delete", "", "", "old"
	switch cut {
	case "prune":
		condition = "old.user_id = 'usr_dddddddddddddddddddddddd'"
	case "retained":
		operation, returnRow = "update", "new"
		condition = "old.user_id = 'usr_eeeeeeeeeeeeeeeeeeeeeeee' and old.follows_owner and old.follows_participant and old.follows_comment and not new.follows_owner and not new.follows_participant and new.follows_comment"
	case "second_activity", "third_activity":
		table, operation, returnRow = "record_domain_activities", "insert", "new"
		if cut == "second_activity" {
			condition = "new.event_kind = 'record_participant_changed'"
			prior = "array['record_owner_changed']::text[]"
		} else {
			condition = "new.event_kind = 'record_follow_up_changed'"
			prior = "array['record_owner_changed','record_participant_changed']::text[]"
		}
	default:
		t.Fatalf("unknown collaboration write cut %q", cut)
	}
	priorCheck := ""
	if prior != "" {
		priorCheck = `if (select coalesce(array_agg(event_kind order by event_kind), array[]::text[])
			from public.record_domain_activities where record_id = new.record_id and revision_id = new.revision_id
			and event_kind in ('record_owner_changed','record_participant_changed','record_follow_up_changed')) <> ` + prior + ` then
			raise exception using errcode = 'P0002', message = 'collaboration prior activity missing or unexpected';
		end if;`
	}
	definition := fmt.Sprintf(`create function public.%s() returns trigger language plpgsql security definer set search_path = pg_catalog as $$
		begin
			if %s.record_id = '%s' and %s then
				%s
				raise exception using errcode = 'P0001', message = 'collaboration remaining write cut: %s';
			end if;
			return %s;
		end $$`, name, returnRow, recordID, condition, priorCheck, cut, returnRow)
	for _, statement := range []string{
		definition,
		fmt.Sprintf("create trigger %s before %s on public.%s for each row execute function public.%s()", name, operation, table, name),
		"grant execute on function public." + name + "() to " + pgx.Identifier{fixture.runtime}.Sanitize(),
	} {
		if _, err := migrator.Exec(ctx, statement); err != nil {
			t.Fatalf("install %s trigger: %v", cut, err)
		}
	}
	return func() {
		if _, err := migrator.Exec(ctx, "drop trigger "+name+" on public."+table); err != nil {
			t.Fatalf("drop %s trigger: %v", cut, err)
		}
		if _, err := migrator.Exec(ctx, "drop function public."+name+"()"); err != nil {
			t.Fatalf("drop %s trigger function: %v", cut, err)
		}
	}
}

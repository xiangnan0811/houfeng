package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/records"
	"houfeng/internal/center/recordsearch"
)

func TestPostgresIntegrationRecordTrashConcurrencyReplayAndSearch(t *testing.T) {
	ctx := context.Background()
	fixture := NewImportAttachmentGCBackendFixture(t, ctx, attachments.BackendKindLocal, false)
	seedRevisionMutationDiscoveryUsers(t, ctx, fixture)
	if err := EnsurePublishedRecordSearchGeneration(ctx, fixture.Runtime); err != nil {
		t.Fatal(err)
	}
	repository := newRevisionMutationAdmittedRepository(t, fixture, NewRecordSearchRevisionParticipant())
	initial, err := repository.CommitRevision(ctx, revisionBirthBatchCommand(t, ctx, fixture,
		recordsPostgresCompleteRevisionInput(t, "Trash acceptance original"), "trash-acceptance-create"))
	if err != nil {
		t.Fatal(err)
	}
	head, err := repository.CommitRevision(ctx, recordsPostgresRevisionCommand(t,
		recordplatform.OperationKindRecordUpdate, initial.RecordID, initial.RevisionID,
		initial.LockVersion, initial.AuthorizationEpoch,
		recordsPostgresCompleteRevisionInput(t, "Trash acceptance current"), "trash-acceptance-revise"))
	if err != nil {
		t.Fatal(err)
	}
	actor := recordauth.ActorScope{
		UserID: "usr_aaaaaaaaaaaaaaaaaaaaaaaa", Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault,
	}
	current := newRecordsPostgresAuthorization(t, fixture.Runtime, fixture.Gate)
	reader, err := records.NewRecordReadService(current, current, repository)
	if err != nil {
		t.Fatal(err)
	}
	search, err := recordsearch.NewService(NewPostgresRecordSearchStore(fixture.Runtime, fixture.Gate), reader)
	if err != nil {
		t.Fatal(err)
	}
	lifecycle, err := records.NewRecordLifecycleService(current, repository)
	if err != nil {
		t.Fatal(err)
	}
	assertSearch := func(filter []records.Lifecycle, want records.Lifecycle) {
		t.Helper()
		query, err := recordsearch.NormalizeQuery(recordsearch.QueryValues{Text: "Trash acceptance", Lifecycles: filter, PageSize: 10})
		if err != nil {
			t.Fatal(err)
		}
		result, err := search.Search(ctx, recordsearch.SearchRequest{Actor: actor, Query: query})
		if err != nil {
			t.Fatal(err)
		}
		if want == "" {
			if len(result.Records) != 0 || result.NextCursor != "" {
				t.Fatalf("search %v = %#v, want no records", filter, result)
			}
			return
		}
		if len(result.Records) != 1 || result.Records[0].RecordID != head.RecordID ||
			result.Records[0].Lifecycle != want || result.NextCursor != "" {
			t.Fatalf("search %v = %#v, want %s in %s", filter, result, head.RecordID, want)
		}
	}
	defaultFilter := []records.Lifecycle{records.LifecycleActive, records.LifecycleArchived}
	trashFilter := []records.Lifecycle{records.LifecycleTrashed}
	assertSearch(defaultFilter, records.LifecycleActive)
	assertSearch(trashFilter, "")

	request := records.RecordTrashStateRequest{
		Actor: actor, RecordID: head.RecordID, CurrentRevisionID: head.RevisionID,
		LockVersion: head.LockVersion, AuthorizationEpoch: head.AuthorizationEpoch,
		TargetLifecycle: records.LifecycleTrashed, IdempotencyKey: "trash-acceptance-race-a",
		IdempotencyOwnerID: "trash-acceptance", OwnerLeaseDuration: time.Minute,
		IdempotencyTTL: time.Hour, OutboxTTL: time.Hour,
	}
	other := request
	other.IdempotencyKey = "trash-acceptance-race-b"

	// Hold the root while both independent runtime transactions enter the
	// mutation route. The second waits on the first, proving that these are
	// competing writers, not merely sequential stale requests.
	raceCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	holder, err := fixture.platform.db.Begin(raceCtx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(context.Background()) }()
	var holderPID int
	if err := holder.QueryRow(raceCtx, `select pg_backend_pid()`).Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if _, err := holder.Exec(raceCtx, `select 1 from public.records where record_id=$1 for update`, head.RecordID); err != nil {
		t.Fatal(err)
	}
	firstFixture := fixture
	firstFixture.Runtime = revisionBirthBatchRuntimePool(t, ctx, fixture.Runtime)
	secondFixture := fixture
	secondFixture.Runtime = revisionBirthBatchRuntimePool(t, ctx, fixture.Runtime)
	firstPID := postgresCollaborationBackendPID(t, raceCtx, firstFixture.Runtime)
	secondPID := postgresCollaborationBackendPID(t, raceCtx, secondFixture.Runtime)
	firstRepository := newRevisionMutationAdmittedRepository(t, firstFixture, NewRecordSearchRevisionParticipant())
	secondRepository := newRevisionMutationAdmittedRepository(t, secondFixture, NewRecordSearchRevisionParticipant())
	firstService, err := records.NewRecordLifecycleService(newRecordsPostgresAuthorization(t, firstFixture.Runtime, fixture.Gate), firstRepository)
	if err != nil {
		t.Fatal(err)
	}
	secondService, err := records.NewRecordLifecycleService(newRecordsPostgresAuthorization(t, secondFixture.Runtime, fixture.Gate), secondRepository)
	if err != nil {
		t.Fatal(err)
	}
	type outcome struct {
		result records.RecordLifecycleResult
		err    error
	}
	firstResult := make(chan outcome, 1)
	secondResult := make(chan outcome, 1)
	go func() {
		result, err := firstService.ChangeTrashState(raceCtx, request)
		firstResult <- outcome{result: result, err: err}
	}()
	waitForPostgresBlockingPID(t, raceCtx, fixture.platform.db, int(firstPID), holderPID)
	go func() {
		result, err := secondService.ChangeTrashState(raceCtx, other)
		secondResult <- outcome{result: result, err: err}
	}()
	waitForPostgresBlockingPID(t, raceCtx, fixture.platform.db, int(secondPID), int(firstPID))
	if err := holder.Commit(raceCtx); err != nil {
		t.Fatal(err)
	}
	first := waitForRecordPlatformResult(t, firstResult, "first competing trash write")
	second := waitForRecordPlatformResult(t, secondResult, "second competing trash write")
	trashed := first.result
	if first.err != nil || trashed.Replayed || trashed.RecordID != head.RecordID ||
		trashed.CurrentRevisionID != head.RevisionID || trashed.Lifecycle != records.LifecycleTrashed ||
		trashed.LockVersion != head.LockVersion+1 || trashed.AuthorizationEpoch != head.AuthorizationEpoch+1 || trashed.ChangedAt.IsZero() {
		t.Fatalf("first competing trash write = (%#v, %v)", first.result, first.err)
	}
	if !errors.Is(second.err, records.ErrRecordRevisionConflict) || second.result != (records.RecordLifecycleResult{}) {
		t.Fatalf("second competing trash write = (%#v, %v), want revision conflict", second.result, second.err)
	}

	assertPersisted := func(want records.RecordLifecycleResult, wantTrashedAt *time.Time, wantKeys int) {
		t.Helper()
		var state, revision, searchState string
		var lock, epoch, revisionCount, keyCount, trashEvents, restoreEvents, wrongRevisionEvents int64
		var trashedAt *time.Time
		if err := fixture.Runtime.QueryRow(ctx, `select lifecycle, current_revision_id, lock_version, authorization_epoch, trashed_at,
			(select count(*) from public.record_revisions where record_id = $1),
			(select lifecycle from public.record_search_documents where record_id = $1 order by generation desc limit 1),
			(select count(*) from public.record_idempotency_keys where idempotency_key in ('trash-acceptance-race-a','trash-acceptance-race-b','trash-acceptance-restore')),
			(select count(*) from public.record_domain_activities where record_id=$1 and event_kind='record_trashed'),
			(select count(*) from public.record_domain_activities where record_id=$1 and event_kind='record_trash_restored'),
			(select count(*) from public.record_domain_activities where record_id=$1 and event_kind in ('record_trashed','record_trash_restored') and revision_id <> $2)
			from public.records where record_id = $1`, head.RecordID, head.RevisionID).Scan(
			&state, &revision, &lock, &epoch, &trashedAt, &revisionCount, &searchState, &keyCount, &trashEvents, &restoreEvents, &wrongRevisionEvents); err != nil {
			t.Fatal(err)
		}
		if state != string(want.Lifecycle) || searchState != state || revision != head.RevisionID ||
			lock != int64(want.LockVersion) || epoch != int64(want.AuthorizationEpoch) || revisionCount != 2 || keyCount != int64(wantKeys) {
			t.Fatalf("persisted state=%s search=%s revision=%s lock=%d epoch=%d revision count=%d keys=%d, want %#v and 2 revisions/%d keys",
				state, searchState, revision, lock, epoch, revisionCount, keyCount, want, wantKeys)
		}
		if trashEvents != 1 || restoreEvents != int64(wantKeys-1) || wrongRevisionEvents != 0 {
			t.Fatalf("lifecycle activity trash/restore/wrong revision = %d/%d/%d, want 1/%d/0", trashEvents, restoreEvents, wrongRevisionEvents, wantKeys-1)
		}
		if (trashedAt == nil) != (wantTrashedAt == nil) || (trashedAt != nil && !trashedAt.Equal(*wantTrashedAt)) {
			t.Fatalf("trashed_at=%v, want %v", trashedAt, wantTrashedAt)
		}
	}
	assertPersisted(trashed, &trashed.ChangedAt, 1)
	assertSearch(defaultFilter, "")
	assertSearch(trashFilter, records.LifecycleTrashed)
	assertSearch(nil, records.LifecycleTrashed)

	read, err := reader.GetRecord(ctx, records.RecordGetRequest{Actor: actor, RecordID: head.RecordID})
	if err != nil || read.Lifecycle != records.LifecycleTrashed || read.CurrentRevisionID != head.RevisionID ||
		!read.Capabilities.Read || read.Capabilities.Update || read.Capabilities.Archive || read.Capabilities.Draft {
		t.Fatalf("trashed direct read = (%#v, %v)", read, err)
	}
	historical, err := reader.GetRevision(ctx, records.RecordRevisionGetRequest{Actor: actor, RecordID: head.RecordID, RevisionID: initial.RevisionID})
	if err != nil || historical.RevisionID != initial.RevisionID || historical.RevisionNo != 1 || historical.Input.Title() != "Trash acceptance original" {
		t.Fatalf("trashed historical revision = (%#v, %v)", historical, err)
	}
	history, err := reader.ListRevisions(ctx, records.RecordRevisionListRequest{Actor: actor, RecordID: head.RecordID, Limit: 10})
	if err != nil || len(history) != 2 || history[0].RevisionID != head.RevisionID || history[1].RevisionID != initial.RevisionID {
		t.Fatalf("trashed revision history = (%#v, %v)", history, err)
	}
	wantReplay := trashed
	wantReplay.Replayed = true
	replay, err := lifecycle.ChangeTrashState(ctx, request)
	if err != nil || replay != wantReplay {
		t.Fatalf("exact trash replay = (%#v, %v), want %#v", replay, err, wantReplay)
	}
	changed := request
	changed.LockVersion = trashed.LockVersion
	if _, err := lifecycle.ChangeTrashState(ctx, changed); !errors.Is(err, recordplatform.ErrIdempotencyKeyReused) {
		t.Fatalf("changed-body replay error = %v, want reused key", err)
	}
	assertPersisted(trashed, &trashed.ChangedAt, 1)

	restore := request
	restore.TargetLifecycle = records.LifecycleActive
	restore.IdempotencyKey = "trash-acceptance-restore"
	restore.LockVersion, restore.AuthorizationEpoch = trashed.LockVersion, trashed.AuthorizationEpoch
	restored, err := lifecycle.ChangeTrashState(ctx, restore)
	if err != nil || restored.Lifecycle != records.LifecycleActive || restored.CurrentRevisionID != head.RevisionID ||
		restored.LockVersion != trashed.LockVersion+1 || restored.AuthorizationEpoch != trashed.AuthorizationEpoch+1 || restored.Replayed {
		t.Fatalf("restore = (%#v, %v)", restored, err)
	}
	assertPersisted(restored, nil, 2)
	assertSearch(defaultFilter, records.LifecycleActive)
	assertSearch(trashFilter, "")
	replay, err = lifecycle.ChangeTrashState(ctx, request)
	if err != nil || replay != wantReplay {
		t.Fatalf("old trash replay after restore = (%#v, %v), want %#v", replay, err, wantReplay)
	}
	assertPersisted(restored, nil, 2)

	// A later trash cycle must retain its own timestamp without changing the
	// exact replay results of either earlier lifecycle operation.
	retrash := request
	retrash.IdempotencyKey = "trash-acceptance-retrash"
	retrash.LockVersion, retrash.AuthorizationEpoch = restored.LockVersion, restored.AuthorizationEpoch
	retrashed, err := lifecycle.ChangeTrashState(ctx, retrash)
	if err != nil || retrashed.Replayed || retrashed.Lifecycle != records.LifecycleTrashed || retrashed.ChangedAt.IsZero() {
		t.Fatalf("retrash = (%#v, %v)", retrashed, err)
	}
	wantRetrashReplay := retrashed
	wantRetrashReplay.Replayed = true
	if replay, err := lifecycle.ChangeTrashState(ctx, retrash); err != nil || replay != wantRetrashReplay {
		t.Fatalf("exact retrash replay = (%#v, %v), want %#v", replay, err, wantRetrashReplay)
	}
	wantRestoreReplay := restored
	wantRestoreReplay.Replayed = true
	if replay, err := lifecycle.ChangeTrashState(ctx, restore); err != nil || replay != wantRestoreReplay {
		t.Fatalf("restore replay after retrash = (%#v, %v), want %#v", replay, err, wantRestoreReplay)
	}
	if replay, err := lifecycle.ChangeTrashState(ctx, request); err != nil || replay != wantReplay {
		t.Fatalf("first trash replay after retrash = (%#v, %v), want %#v", replay, err, wantReplay)
	}
	var currentTrashAt time.Time
	if err := fixture.Runtime.QueryRow(ctx, `select trashed_at from public.records where record_id=$1`, head.RecordID).Scan(&currentTrashAt); err != nil || !currentTrashAt.Equal(retrashed.ChangedAt) {
		t.Fatalf("retrash timestamp = %v, want %v: %v", currentTrashAt, retrashed.ChangedAt, err)
	}

	// The original key must not bypass a subsequently revoked membership.
	if _, err := fixture.platform.db.Exec(ctx, `update public.users set role='viewer' where user_id=$1`, actor.UserID); err != nil {
		t.Fatal(err)
	}
	if result, err := lifecycle.ChangeTrashState(ctx, request); !errors.Is(err, recordauth.ErrDenied) || result != (records.RecordLifecycleResult{}) {
		t.Fatalf("trash replay after actor demotion = (%#v, %v), want denied", result, err)
	}
	if err := fixture.Runtime.QueryRow(ctx, `select trashed_at from public.records where record_id=$1`, head.RecordID).Scan(&currentTrashAt); err != nil || !currentTrashAt.Equal(retrashed.ChangedAt) {
		t.Fatalf("denied replay changed retrash timestamp: %v, want %v: %v", currentTrashAt, retrashed.ChangedAt, err)
	}
}

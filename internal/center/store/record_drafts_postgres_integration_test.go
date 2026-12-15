package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/records"
)

const recordsPostgresDraftAuthorID = "usr_aaaaaaaaaaaaaaaaaaaaaaaa"

func TestPostgresIntegrationRecordDraftConcurrentPatchHasOneExactETagWinner(t *testing.T) {
	ctx := context.Background()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	seedRepository := newAdmittedCoreDraftRepository(t, fixture.openDirectRuntimePool(t, ctx, "record-draft-race-seed", 1), fixture.admissionGate)
	original := recordsPostgresDraftPayload(t, "Original")
	draft := createRecordsPostgresDraft(t, ctx, seedRepository, "rdf_pgrace", original)

	commands := []records.DraftPatchCommand{
		{
			DraftID:  draft.DraftID,
			AuthorID: draft.AuthorID,
			IfMatch:  draft.ETag,
			Payload:  recordsPostgresDraftPayload(t, "Client A"),
			Policy:   records.DefaultDraftRetentionPolicy(),
		},
		{
			DraftID:  draft.DraftID,
			AuthorID: draft.AuthorID,
			IfMatch:  draft.ETag,
			Payload:  recordsPostgresDraftPayload(t, "Client B"),
			Policy:   records.DefaultDraftRetentionPolicy(),
		},
	}
	type patchOutcome struct {
		draft records.Draft
		err   error
	}
	outcomes := make(chan patchOutcome, len(commands))
	start := make(chan struct{})
	for index, command := range commands {
		repository := newAdmittedCoreDraftRepository(t, fixture.openDirectRuntimePool(t, ctx, fmt.Sprintf("record-draft-race-%d", index), 1), fixture.admissionGate)
		command := command
		go func() {
			<-start
			patched, err := repository.PatchDraft(context.Background(), command)
			outcomes <- patchOutcome{draft: patched, err: err}
		}()
	}
	close(start)

	var winner records.Draft
	var winnerCount int
	var conflictCount int
	for range commands {
		outcome := waitForRecordPlatformResult(t, outcomes, "concurrent record draft patch")
		switch {
		case outcome.err == nil:
			winner = outcome.draft
			winnerCount++
		case errors.Is(outcome.err, records.ErrDraftConflict):
			var conflict *records.DraftConflictError
			if !errors.As(outcome.err, &conflict) || conflict.Server.Version != 2 {
				t.Fatalf("concurrent draft conflict = %T %#v", outcome.err, conflict)
			}
			conflictCount++
		default:
			t.Fatalf("concurrent PatchDraft() = (%#v, %v)", outcome.draft, outcome.err)
		}
	}
	if winnerCount != 1 || conflictCount != 1 || winner.Version != 2 || winner.ETag == draft.ETag {
		t.Fatalf("concurrent outcomes = winner %#v, winners/conflicts %d/%d", winner, winnerCount, conflictCount)
	}

	var persistedVersion int64
	var checkpointCount int
	if err := fixture.db.QueryRow(ctx, `
		select draft_version,
		       (select count(*)::int from public.record_draft_checkpoints where draft_id = $1)
		from public.record_drafts
		where draft_id = $1`, draft.DraftID).Scan(&persistedVersion, &checkpointCount); err != nil {
		t.Fatalf("read concurrent draft result: %v", err)
	}
	if persistedVersion != 2 || checkpointCount != 1 {
		t.Fatalf("concurrent persisted draft = version %d checkpoints %d, want 2/1", persistedVersion, checkpointCount)
	}
	assertRecordsPostgresDraftFormalSideEffects(t, ctx, fixture.db, 0, 0)
}

func TestPostgresIntegrationRecordDraftReservationFiltersExistingDraftRoutingAndOperations(t *testing.T) {
	ctx := context.Background()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	runtimePool := fixture.openDirectRuntimePool(t, ctx, "record-draft-fence", 2)
	recordRepository := newRevisionMutationAdmittedRepository(t, ImportAttachmentGCFixture{Runtime: runtimePool, Gate: fixture.admissionGate})
	draftRepository := newAdmittedCoreDraftRepository(t, runtimePool, fixture.admissionGate)

	created, err := recordRepository.CommitRevision(ctx, revisionBirthBatchCommand(t, ctx, ImportAttachmentGCFixture{Runtime: runtimePool, Gate: fixture.admissionGate}, recordsPostgresCompleteRevisionInput(t, "Draft fence record"), "record-draft-fence-create"))
	if err != nil {
		t.Fatalf("CommitRevision() error = %v", err)
	}
	recordID := created.RecordID
	payload := recordsPostgresDraftPayload(t, "Existing reserved draft")
	draft, err := draftRepository.CreateDraft(ctx, records.DraftCreateCommand{
		DraftID:        "rdf_pgdraftfence",
		ProjectID:      recordauth.ProjectIDDefault,
		RecordID:       recordID,
		BaseRevisionID: created.RevisionID,
		AuthorID:       recordsPostgresDraftAuthorID,
		Payload:        payload,
		Policy:         records.DefaultDraftRetentionPolicy(),
	})
	if err != nil {
		t.Fatalf("CreateDraft() error = %v", err)
	}
	if _, err := runtimePool.Exec(ctx, `
		insert into public.deletion_reservations (
			reservation_id, project_id, object_kind, object_id,
			deletion_token_commitment, request_fingerprint,
			actor_scope_digest, preview_binding_digest,
			preview_current_revision_id, preview_lock_version,
			preview_authorization_epoch, preview_content_delivery_epoch,
			preview_dependency_graph_digest, preview_backup_inventory_digest,
			preview_processor_inventory_digest, adapter_readiness_digest,
			adapter_preview_digest, preview_witness_sequence,
			preview_witness_entry_hash, state, expires_at, completed_at
		) values (
			'drs_pgdraftfence', 'default', 'record', $1,
			decode(repeat('41', 32), 'hex'), decode(repeat('42', 32), 'hex'),
			decode(repeat('43', 32), 'hex'), decode(repeat('44', 32), 'hex'),
			$2, $3, $4, 0,
			decode(repeat('45', 32), 'hex'), decode(repeat('46', 32), 'hex'),
			decode(repeat('47', 32), 'hex'), decode(repeat('48', 32), 'hex'),
			decode(repeat('49', 32), 'hex'), 1,
			decode(repeat('4a', 32), 'hex'), 'committed',
			transaction_timestamp() + interval '5 minutes', transaction_timestamp()
		)`, recordID, created.RevisionID, created.LockVersion, created.AuthorizationEpoch); err != nil {
		t.Fatalf("seed committed deletion reservation: %v", err)
	}

	if _, err := draftRepository.GetDraftRouting(ctx, draft.DraftID, draft.AuthorID); !errors.Is(err, records.ErrDraftNotFound) {
		t.Fatalf("GetDraftRouting() error = %v, want ErrDraftNotFound", err)
	}
	routings, err := draftRepository.ListDraftRoutings(ctx, draft.AuthorID, records.DraftCandidatePage{Limit: 10})
	if err != nil || len(routings) != 0 {
		t.Fatalf("ListDraftRoutings() = %#v, %v, want empty", routings, err)
	}
	if _, err := draftRepository.GetDraft(ctx, draft.DraftID, draft.AuthorID); !errors.Is(err, records.ErrDraftNotFound) {
		t.Fatalf("GetDraft() error = %v, want ErrDraftNotFound", err)
	}
	if _, err := draftRepository.PatchDraft(ctx, records.DraftPatchCommand{
		DraftID: draft.DraftID, AuthorID: draft.AuthorID, IfMatch: draft.ETag,
		Payload: payload, Policy: records.DefaultDraftRetentionPolicy(),
	}); !errors.Is(err, records.ErrDraftNotFound) {
		t.Fatalf("PatchDraft() error = %v, want ErrDraftNotFound", err)
	}
	if err := draftRepository.DeleteDraft(ctx, records.DraftDeleteCommand{
		DraftID: draft.DraftID, AuthorID: draft.AuthorID, Reason: records.DraftDeleteDiscarded,
	}); !errors.Is(err, records.ErrDraftNotFound) {
		t.Fatalf("DeleteDraft() error = %v, want ErrDraftNotFound", err)
	}
	var persisted int
	if err := fixture.db.QueryRow(ctx, `select count(*)::int from public.record_drafts where draft_id = $1`, draft.DraftID).Scan(&persisted); err != nil {
		t.Fatalf("count reserved draft: %v", err)
	}
	if persisted != 1 {
		t.Fatalf("reserved draft rows = %d, want preserved until purge", persisted)
	}
}

func TestPostgresIntegrationRecordDraftCheckpointRetentionUsesFiveMinuteNewestTwentySevenDays(t *testing.T) {
	ctx := context.Background()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	repository := newAdmittedCoreDraftRepository(t, fixture.openDirectRuntimePool(t, ctx, "record-draft-retention", 1), fixture.admissionGate)
	original := recordsPostgresDraftPayload(t, "Retention original")
	draft := createRecordsPostgresDraft(t, ctx, repository, "rdf_pgretention", original)
	payloadHash := original.Hash()
	now := time.Now().UTC()
	for index := 0; index < 25; index++ {
		createdAt := now.Add(-time.Duration(index+1) * 5 * time.Minute)
		expiresAt := createdAt.Add(7 * 24 * time.Hour)
		if index < 3 {
			createdAt = now.Add(-time.Duration(8*24+index) * time.Hour)
			expiresAt = createdAt.Add(7 * 24 * time.Hour)
		}
		if _, err := fixture.db.Exec(ctx, `
			insert into public.record_draft_checkpoints (
				checkpoint_id, draft_id, checkpoint_bucket,
				checkpoint_payload, checkpoint_payload_hash, checkpoint_draft_version,
				created_at, checkpoint_expires_at
			) values ($1, $2, $3, $4::jsonb, $5, 1, $6, $7)`,
			fmt.Sprintf("rdc_pgretention%02d", index),
			draft.DraftID,
			createdAt,
			string(original.JSON()),
			payloadHash[:],
			createdAt,
			expiresAt,
		); err != nil {
			t.Fatalf("seed checkpoint %d: %v", index, err)
		}
	}

	patched, err := repository.PatchDraft(ctx, records.DraftPatchCommand{
		DraftID:  draft.DraftID,
		AuthorID: draft.AuthorID,
		IfMatch:  draft.ETag,
		Payload:  recordsPostgresDraftPayload(t, "Retention changed"),
		Policy:   records.DefaultDraftRetentionPolicy(),
	})
	if err != nil {
		t.Fatalf("PatchDraft() error = %v", err)
	}
	if patched.Version != 2 {
		t.Fatalf("PatchDraft().Version = %d, want 2", patched.Version)
	}

	var total int
	var expired int
	var currentVersion int
	var currentBucketCanonical bool
	var currentTTLSeconds int64
	if err := fixture.db.QueryRow(ctx, `
		select count(*)::int,
		       count(*) filter (where checkpoint_expires_at <= transaction_timestamp())::int,
		       count(*) filter (where checkpoint_draft_version = 2)::int,
		       coalesce(bool_and(
		         checkpoint_bucket = date_bin(
		           interval '5 minutes', created_at, timestamptz '2000-01-01 00:00:00+00'
		         )
		       ) filter (where checkpoint_draft_version = 2), false),
		       coalesce((max(extract(epoch from checkpoint_expires_at - created_at))
		         filter (where checkpoint_draft_version = 2))::bigint, 0)
		from public.record_draft_checkpoints
		where draft_id = $1`, draft.DraftID).Scan(
		&total,
		&expired,
		&currentVersion,
		&currentBucketCanonical,
		&currentTTLSeconds,
	); err != nil {
		t.Fatalf("read retained checkpoints: %v", err)
	}
	if total != 20 || expired != 0 || currentVersion != 1 || !currentBucketCanonical || currentTTLSeconds != int64((7*24*time.Hour).Seconds()) {
		t.Fatalf("retained checkpoints = total %d expired %d v2 %d bucket %t ttl %d",
			total, expired, currentVersion, currentBucketCanonical, currentTTLSeconds)
	}
	assertRecordsPostgresDraftFormalSideEffects(t, ctx, fixture.db, 0, 0)
}

func TestPostgresIntegrationRecordDraftConcurrentExpiredCleanupClaimsAreDisjoint(t *testing.T) {
	ctx := context.Background()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	seedRepository := newAdmittedCoreDraftRepository(t, fixture.openDirectRuntimePool(t, ctx, "record-draft-cleanup-seed", 1), fixture.admissionGate)
	wantIDs := make([]string, 0, 6)
	for index := 0; index < 6; index++ {
		draftID := fmt.Sprintf("rdf_pgcleanup%d", index)
		draft := createRecordsPostgresDraft(
			t,
			ctx,
			seedRepository,
			draftID,
			recordsPostgresDraftPayload(t, fmt.Sprintf("Expired %d", index)),
		)
		payloadHash := draft.Payload.Hash()
		if _, err := fixture.db.Exec(ctx, `
			update public.record_drafts
			set updated_at = transaction_timestamp() - interval '91 days',
			    warning_at = transaction_timestamp() - interval '8 days',
			    expires_at = transaction_timestamp() - interval '1 day'
			where draft_id = $1`, draftID); err != nil {
			t.Fatalf("expire draft %q: %v", draftID, err)
		}
		if _, err := fixture.db.Exec(ctx, `
			insert into public.record_draft_checkpoints (
				checkpoint_id, draft_id, checkpoint_bucket,
				checkpoint_payload, checkpoint_payload_hash, checkpoint_draft_version,
				created_at, checkpoint_expires_at
			) values (
				$1, $2, transaction_timestamp() - interval '8 days',
				$3::jsonb, $4, 1,
				transaction_timestamp() - interval '8 days',
				transaction_timestamp() - interval '1 day'
			)`,
			fmt.Sprintf("rdc_pgcleanup%d", index),
			draftID,
			string(draft.Payload.JSON()),
			payloadHash[:],
		); err != nil {
			t.Fatalf("seed expired checkpoint %q: %v", draftID, err)
		}
		wantIDs = append(wantIDs, draftID)
	}

	type cleanupOutcome struct {
		ids []string
		err error
	}
	outcomes := make(chan cleanupOutcome, 2)
	start := make(chan struct{})
	for index := 0; index < 2; index++ {
		repository := newAdmittedCoreDraftRepository(t, fixture.openDirectRuntimePool(t, ctx, fmt.Sprintf("record-draft-cleanup-%d", index), 1), fixture.admissionGate)
		go func() {
			<-start
			ids, err := repository.ClaimExpiredDrafts(context.Background(), 3)
			outcomes <- cleanupOutcome{ids: ids, err: err}
		}()
	}
	close(start)

	claimed := make([]string, 0, 6)
	seen := make(map[string]struct{}, 6)
	collect := func(ids []string) {
		t.Helper()
		if len(ids) > 3 {
			t.Fatalf("cleanup exceeded requested batch bound: %#v", ids)
		}
		for _, draftID := range ids {
			if _, exists := seen[draftID]; exists {
				t.Fatalf("cleanup claimed %q twice", draftID)
			}
			seen[draftID] = struct{}{}
			claimed = append(claimed, draftID)
		}
	}
	for range 2 {
		outcome := waitForRecordPlatformResult(t, outcomes, "concurrent expired draft cleanup")
		if outcome.err != nil {
			t.Fatalf("ClaimExpiredDrafts() error = %v", outcome.err)
		}
		collect(outcome.ids)
	}
	if len(claimed) == 0 {
		t.Fatal("both cleanup workers left every eligible draft untouched")
	}
	var remainingDrafts, remainingCheckpoints int
	if err := fixture.db.QueryRow(ctx, `select
		(select count(*) from public.record_drafts where draft_id=any($1::text[])),
		(select count(*) from public.record_draft_checkpoints where draft_id=any($1::text[]))`, wantIDs).Scan(&remainingDrafts, &remainingCheckpoints); err != nil {
		t.Fatal(err)
	}
	if remainingDrafts != len(wantIDs)-len(claimed) || remainingCheckpoints != remainingDrafts {
		t.Fatalf("concurrent cleanup was not atomic: claimed=%v remaining drafts/checkpoints=%d/%d", claimed, remainingDrafts, remainingCheckpoints)
	}
	// Discovery grants no ownership: concurrent workers may select the same
	// window before SKIP LOCKED. A later quiescent pass must drain the remainder.
	for pass := 0; pass < len(wantIDs) && len(claimed) < len(wantIDs); pass++ {
		ids, err := seedRepository.ClaimExpiredDrafts(ctx, 3)
		if err != nil || len(ids) == 0 {
			t.Fatalf("quiescent cleanup left eligible drafts: ids=%v err=%v", ids, err)
		}
		collect(ids)
	}
	sort.Strings(claimed)
	sort.Strings(wantIDs)
	if fmt.Sprint(claimed) != fmt.Sprint(wantIDs) {
		t.Fatalf("claimed IDs = %#v, want %#v", claimed, wantIDs)
	}

	var draftCount int
	var checkpointCount int
	if err := fixture.db.QueryRow(ctx, `
		select (select count(*)::int from public.record_drafts),
		       (select count(*)::int from public.record_draft_checkpoints)`).Scan(&draftCount, &checkpointCount); err != nil {
		t.Fatalf("count expired cleanup rows: %v", err)
	}
	if draftCount != 0 || checkpointCount != 0 {
		t.Fatalf("expired cleanup rows = drafts %d checkpoints %d, want 0/0", draftCount, checkpointCount)
	}
	assertRecordsPostgresDraftFormalSideEffects(t, ctx, fixture.db, 0, 0)
}

func TestPostgresIntegrationRecordDraftExpiredCleanupPreservesFencedAndCommittedDrafts(t *testing.T) {
	ctx := context.Background()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	runtimePool := fixture.openDirectRuntimePool(t, ctx, "record-draft-reserved-cleanup", 2)
	recordRepository := newRevisionMutationAdmittedRepository(t, ImportAttachmentGCFixture{Runtime: runtimePool, Gate: fixture.admissionGate})
	draftRepository := newAdmittedCoreDraftRepository(t, runtimePool, fixture.admissionGate)

	tests := []struct {
		name              string
		suffix            string
		reservationState  string
		reservationDigest string
	}{
		{name: "fenced", suffix: "fenced", reservationState: "fenced", reservationDigest: "61"},
		{name: "committed", suffix: "committed", reservationState: "committed", reservationDigest: "71"},
	}
	wantDraftIDs := make([]string, 0, len(tests))
	for _, tt := range tests {
		created, err := recordRepository.CommitRevision(ctx, revisionBirthBatchCommand(t, ctx, ImportAttachmentGCFixture{Runtime: runtimePool, Gate: fixture.admissionGate}, recordsPostgresCompleteRevisionInput(t, "Reserved cleanup "+tt.name), "record-draft-reserved-cleanup-"+tt.name))
		if err != nil {
			t.Fatalf("CommitRevision(%s) error = %v", tt.name, err)
		}
		recordID := created.RecordID

		draftID := "rdf_pgcleanup" + tt.suffix
		payload := recordsPostgresDraftPayload(t, "Reserved cleanup "+tt.name)
		draft, err := draftRepository.CreateDraft(ctx, records.DraftCreateCommand{
			DraftID:        draftID,
			ProjectID:      recordauth.ProjectIDDefault,
			RecordID:       recordID,
			BaseRevisionID: created.RevisionID,
			AuthorID:       recordsPostgresDraftAuthorID,
			Payload:        payload,
			Policy:         records.DefaultDraftRetentionPolicy(),
		})
		if err != nil {
			t.Fatalf("CreateDraft(%s) error = %v", tt.name, err)
		}
		payloadHash := draft.Payload.Hash()
		if _, err := fixture.db.Exec(ctx, `
			update public.record_drafts
			set updated_at = transaction_timestamp() - interval '91 days',
			    warning_at = transaction_timestamp() - interval '8 days',
			    expires_at = transaction_timestamp() - interval '1 day'
			where draft_id = $1`, draftID); err != nil {
			t.Fatalf("expire reserved draft (%s): %v", tt.name, err)
		}
		if _, err := fixture.db.Exec(ctx, `
			insert into public.record_draft_checkpoints (
				checkpoint_id, draft_id, checkpoint_bucket,
				checkpoint_payload, checkpoint_payload_hash, checkpoint_draft_version,
				created_at, checkpoint_expires_at
			) values (
				$1, $2, transaction_timestamp() - interval '8 days',
				$3::jsonb, $4, 1,
				transaction_timestamp() - interval '8 days',
				transaction_timestamp() - interval '1 day'
			)`,
			"rdc_pgcleanup"+tt.suffix,
			draftID,
			string(draft.Payload.JSON()),
			payloadHash[:],
		); err != nil {
			t.Fatalf("seed expired reserved checkpoint (%s): %v", tt.name, err)
		}

		if _, err := fixture.db.Exec(ctx, `
			insert into public.deletion_reservations (
				reservation_id, project_id, object_kind, object_id,
				deletion_token_commitment, request_fingerprint,
				actor_scope_digest, preview_binding_digest,
				preview_current_revision_id, preview_lock_version,
				preview_authorization_epoch, preview_content_delivery_epoch,
				preview_dependency_graph_digest, preview_backup_inventory_digest,
				preview_processor_inventory_digest, adapter_readiness_digest,
				adapter_preview_digest, preview_witness_sequence,
				preview_witness_entry_hash, state, fence_epoch,
				owner_id, owner_generation, owner_expires_at,
				expires_at, completed_at
			) values (
				$1, 'default', 'record', $2,
				decode(repeat($3, 32), 'hex'), decode(repeat($4, 32), 'hex'),
				decode(repeat($5, 32), 'hex'), decode(repeat($6, 32), 'hex'),
				$7, $8, $9, 0,
				decode(repeat($10, 32), 'hex'), decode(repeat($11, 32), 'hex'),
				decode(repeat($12, 32), 'hex'), decode(repeat($13, 32), 'hex'),
				decode(repeat($14, 32), 'hex'), 1,
				decode(repeat($15, 32), 'hex'), $16,
				case when $16 = 'fenced' then 1 else 0 end,
				case when $16 = 'fenced' then 'reserved_cleanup_owner' else '' end,
				case when $16 = 'fenced' then 1 else 0 end,
				case when $16 = 'fenced' then transaction_timestamp() + interval '5 minutes' end,
				transaction_timestamp() + interval '10 minutes',
				case when $16 = 'committed' then transaction_timestamp() end
			)`,
			"drs_pgcleanup"+tt.suffix,
			recordID,
			tt.reservationDigest,
			fmt.Sprintf("%x", 0x80+len(tt.suffix)),
			fmt.Sprintf("%x", 0x90+len(tt.suffix)),
			fmt.Sprintf("%x", 0xa0+len(tt.suffix)),
			created.RevisionID,
			created.LockVersion,
			created.AuthorizationEpoch,
			fmt.Sprintf("%x", 0xb0+len(tt.suffix)),
			fmt.Sprintf("%x", 0xc0+len(tt.suffix)),
			fmt.Sprintf("%x", 0xd0+len(tt.suffix)),
			fmt.Sprintf("%x", 0xe0+len(tt.suffix)),
			fmt.Sprintf("%x", 0xf0+len(tt.suffix)),
			fmt.Sprintf("%x", 0x50+len(tt.suffix)),
			tt.reservationState,
		); err != nil {
			t.Fatalf("seed %s deletion reservation: %v", tt.name, err)
		}
		wantDraftIDs = append(wantDraftIDs, draftID)
	}

	claimed, err := draftRepository.ClaimExpiredDrafts(ctx, 10)
	if err != nil {
		t.Fatalf("ClaimExpiredDrafts() error = %v", err)
	}
	if len(claimed) != 0 {
		t.Fatalf("ClaimExpiredDrafts() = %#v, want reserved drafts omitted", claimed)
	}

	var draftCount int
	var checkpointCount int
	if err := fixture.db.QueryRow(ctx, `
		select (select count(*)::int from public.record_drafts where draft_id = any($1::text[])),
		       (select count(*)::int from public.record_draft_checkpoints where draft_id = any($1::text[]))`,
		wantDraftIDs,
	).Scan(&draftCount, &checkpointCount); err != nil {
		t.Fatalf("count preserved reserved cleanup rows: %v", err)
	}
	if draftCount != len(tests) || checkpointCount != len(tests) {
		t.Fatalf("reserved cleanup rows = drafts %d checkpoints %d, want %d/%d",
			draftCount, checkpointCount, len(tests), len(tests))
	}
}

func TestPostgresIntegrationRecordDraftPublishDiscardAndRevokeCleanupAreAtomic(t *testing.T) {
	ctx := context.Background()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	runtimePool := fixture.openDirectRuntimePool(t, ctx, "record-draft-lifecycle", 2)
	draftRepository := newAdmittedCoreDraftRepository(t, runtimePool, fixture.admissionGate)

	for _, tt := range []struct {
		draftID string
		reason  records.DraftDeleteReason
	}{
		{draftID: "rdf_pgdiscard", reason: records.DraftDeleteDiscarded},
		{draftID: "rdf_pgrevoke", reason: records.DraftDeleteRevoked},
	} {
		draft := createRecordsPostgresDraft(t, ctx, draftRepository, tt.draftID, recordsPostgresDraftPayload(t, tt.draftID))
		patched, err := draftRepository.PatchDraft(ctx, records.DraftPatchCommand{
			DraftID:  draft.DraftID,
			AuthorID: draft.AuthorID,
			IfMatch:  draft.ETag,
			Payload:  recordsPostgresDraftPayload(t, tt.draftID+" changed"),
			Policy:   records.DefaultDraftRetentionPolicy(),
		})
		if err != nil {
			t.Fatalf("PatchDraft(%s) error = %v", tt.reason, err)
		}
		if tt.reason == records.DraftDeleteDiscarded {
			if err := draftRepository.DeleteDraft(ctx, records.DraftDeleteCommand{DraftID: patched.DraftID, AuthorID: "usr_bbbbbbbbbbbbbbbbbbbbbbbb", Reason: records.DraftDeleteDiscarded}); !errors.Is(err, records.ErrDraftNotFound) {
				t.Fatalf("foreign author deletion: %v", err)
			}
			if err := draftRepository.DeleteDraft(ctx, records.DraftDeleteCommand{DraftID: patched.DraftID, AuthorID: patched.AuthorID, Reason: records.DraftDeletePublished, IfMatch: draft.ETag}); !errors.Is(err, records.ErrDraftConflict) {
				t.Fatalf("stale direct publication deletion: %v", err)
			}
			var drafts, checkpoints int
			if err := fixture.db.QueryRow(ctx, `select (select count(*) from public.record_drafts where draft_id=$1),(select count(*) from public.record_draft_checkpoints where draft_id=$1)`, patched.DraftID).Scan(&drafts, &checkpoints); err != nil || drafts != 1 || checkpoints != 1 {
				t.Fatalf("rejected deletion changed draft/checkpoints: %d/%d %v", drafts, checkpoints, err)
			}
		}
		if err := draftRepository.DeleteDraft(ctx, records.DraftDeleteCommand{
			DraftID:  patched.DraftID,
			AuthorID: patched.AuthorID,
			Reason:   tt.reason,
		}); err != nil {
			t.Fatalf("DeleteDraft(%s) error = %v", tt.reason, err)
		}
	}
	assertRecordsPostgresDraftFormalSideEffects(t, ctx, fixture.db, 0, 0)

	publishDraft := createRecordsPostgresDraft(
		t,
		ctx,
		draftRepository,
		"rdf_pgpublish",
		recordsPostgresDraftPayload(t, "Publish"),
	)
	patchedPublish, err := draftRepository.PatchDraft(ctx, records.DraftPatchCommand{
		DraftID:  publishDraft.DraftID,
		AuthorID: publishDraft.AuthorID,
		IfMatch:  publishDraft.ETag,
		Payload:  recordsPostgresDraftPayload(t, "Publish changed"),
		Policy:   records.DefaultDraftRetentionPolicy(),
	})
	if err != nil {
		t.Fatalf("PatchDraft(publish) error = %v", err)
	}
	input := recordsPostgresCompleteRevisionInput(t, "Published record")
	staleCommand := revisionBirthBatchCommand(t, ctx, ImportAttachmentGCFixture{Runtime: runtimePool, Gate: fixture.admissionGate}, input, "records-draft-publish-stale")
	staleCommand.DraftID = publishDraft.DraftID
	staleCommand.DraftETag = publishDraft.ETag
	recordRepository := newRevisionMutationAdmittedRepository(t, ImportAttachmentGCFixture{Runtime: runtimePool, Gate: fixture.admissionGate})
	if result, err := recordRepository.CommitRevision(ctx, staleCommand); !errors.Is(err, records.ErrDraftConflict) {
		t.Fatalf("CommitRevision(stale draft) = (%#v, %v), want ErrDraftConflict", result, err)
	}
	var preservedDrafts int
	var preservedCheckpoints int
	var rolledBackRoots int
	if err := fixture.db.QueryRow(ctx, `
		select (select count(*)::int from public.record_drafts where draft_id = $1),
		       (select count(*)::int from public.record_draft_checkpoints where draft_id = $1),
		       (select count(*)::int from public.records where record_id = $2)`,
		publishDraft.DraftID, staleCommand.RecordID).Scan(&preservedDrafts, &preservedCheckpoints, &rolledBackRoots); err != nil {
		t.Fatalf("read stale publish rollback: %v", err)
	}
	if preservedDrafts != 1 || preservedCheckpoints != 1 || rolledBackRoots != 0 {
		t.Fatalf("stale publish rows = drafts %d checkpoints %d roots %d, want 1/1/0",
			preservedDrafts, preservedCheckpoints, rolledBackRoots)
	}

	publishCommand := revisionBirthBatchCommand(t, ctx, ImportAttachmentGCFixture{Runtime: runtimePool, Gate: fixture.admissionGate}, input, "records-draft-publish")
	publishCommand.DraftID = patchedPublish.DraftID
	publishCommand.DraftETag = patchedPublish.ETag
	published, err := recordRepository.CommitRevision(ctx, publishCommand)
	if err != nil {
		t.Fatalf("CommitRevision(publish) error = %v", err)
	}
	replayCommand := publishCommand
	replayCommand.Idempotency.OwnerID = "records_pg_draft_replay"
	replayed, err := recordRepository.CommitRevision(ctx, replayCommand)
	if err != nil {
		t.Fatalf("CommitRevision(publish replay) error = %v", err)
	}
	if !published.Created || published.Replayed || !replayed.Created || !replayed.Replayed ||
		published.RevisionID != replayed.RevisionID {
		t.Fatalf("publish results = first %#v replay %#v", published, replayed)
	}

	var draftCount int
	var checkpointCount int
	var rootCount int
	var revisionCount int
	if err := fixture.db.QueryRow(ctx, `
		select (select count(*)::int from public.record_drafts),
		       (select count(*)::int from public.record_draft_checkpoints),
		       (select count(*)::int from public.records where record_id = $1),
		       (select count(*)::int from public.record_revisions where record_id = $1)`, published.RecordID).Scan(
		&draftCount,
		&checkpointCount,
		&rootCount,
		&revisionCount,
	); err != nil {
		t.Fatalf("count published draft rows: %v", err)
	}
	if draftCount != 0 || checkpointCount != 0 || rootCount != 1 || revisionCount != 1 {
		t.Fatalf("published rows = drafts %d checkpoints %d roots %d revisions %d, want 0/0/1/1",
			draftCount, checkpointCount, rootCount, revisionCount)
	}
	assertRecordsPostgresDraftFormalSideEffects(t, ctx, fixture.db, 1, 1)
}

// Drafts created in one transaction share updated_at down to the microsecond, so
// the tie-break half of the keyset is not hypothetical. This walks the whole list
// one draft at a time to prove no draft is skipped or served twice.
func TestPostgresIntegrationRecordDraftRebaseMovesBaseOnlyOntoCurrentHead(t *testing.T) {
	ctx := context.Background()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	runtimePool := fixture.openDirectRuntimePool(t, ctx, "record-draft-rebase", 2)
	recordRepository := newRevisionMutationAdmittedRepository(t, ImportAttachmentGCFixture{Runtime: runtimePool, Gate: fixture.admissionGate})
	draftRepository := newAdmittedCoreDraftRepository(t, runtimePool, fixture.admissionGate)

	first, err := recordRepository.CommitRevision(ctx, revisionBirthBatchCommand(t, ctx, ImportAttachmentGCFixture{Runtime: runtimePool, Gate: fixture.admissionGate}, recordsPostgresCompleteRevisionInput(t, "Rebase one"), "record-draft-rebase-create"))
	if err != nil {
		t.Fatalf("CommitRevision(first) error = %v", err)
	}
	recordID := first.RecordID
	payload := recordsPostgresDraftPayload(t, "Local edit")
	draft, err := draftRepository.CreateDraft(ctx, records.DraftCreateCommand{
		DraftID:        "rdf_pgrebase",
		ProjectID:      recordauth.ProjectIDDefault,
		RecordID:       recordID,
		BaseRevisionID: first.RevisionID,
		AuthorID:       recordsPostgresDraftAuthorID,
		Payload:        payload,
		Policy:         records.DefaultDraftRetentionPolicy(),
	})
	if err != nil {
		t.Fatalf("CreateDraft() error = %v", err)
	}
	second, err := recordRepository.CommitRevision(ctx, recordsPostgresRevisionCommand(
		t, recordplatform.OperationKindRecordUpdate, recordID, first.RevisionID, first.LockVersion, first.AuthorizationEpoch,
		recordsPostgresCompleteRevisionInput(t, "Rebase two"), "record-draft-rebase-update",
	))
	if err != nil {
		t.Fatalf("CommitRevision(second) error = %v", err)
	}

	rebase := func(ctx context.Context, repository *PostgresRecordDraftRepository, ifMatch records.DraftETag, base string) (records.Draft, error) {
		return repository.PatchDraft(ctx, records.DraftPatchCommand{
			DraftID:        draft.DraftID,
			AuthorID:       draft.AuthorID,
			IfMatch:        ifMatch,
			Payload:        payload,
			BaseRevisionID: base,
			Policy:         records.DefaultDraftRetentionPolicy(),
		})
	}
	var revisionConflict *records.DraftRevisionConflictError
	if _, err := rebase(ctx, draftRepository, draft.ETag, "rrv_pgnothead"); !errors.As(err, &revisionConflict) ||
		revisionConflict.ServerRevisionID != second.RevisionID ||
		revisionConflict.ServerLockVersion != second.LockVersion ||
		revisionConflict.ServerAuthorizationEpoch != second.AuthorizationEpoch ||
		revisionConflict.Draft.ETag != draft.ETag {
		t.Fatalf("rebase(non-head) error = %#v, want revision conflict carrying server draft", err)
	}
	staleETag, err := records.NewDraftETag(draft.DraftID, draft.AuthorID, 1, recordsPostgresDraftPayload(t, "Other tab"))
	if err != nil {
		t.Fatalf("NewDraftETag(stale) error = %v", err)
	}
	var draftConflict *records.DraftConflictError
	if _, err := rebase(ctx, draftRepository, staleETag, second.RevisionID); !errors.As(err, &draftConflict) {
		t.Fatalf("rebase(stale etag) error = %v, want draft conflict", err)
	}
	assertRecordsPostgresDraftRow(t, ctx, fixture.db, draft.DraftID, first.RevisionID, 1)

	// A rebase acquires the record root at rank 60 before the draft at rank 72.
	// Hold the root and observe the actual worker waiting before probing the draft.
	holder, err := fixture.db.Begin(ctx)
	if err != nil {
		t.Fatalf("begin record lock holder: %v", err)
	}
	defer func() { _ = holder.Rollback(ctx) }()
	if _, err := holder.Exec(ctx, `select 1 from public.records where record_id = $1 for update`, recordID); err != nil {
		t.Fatalf("hold record row: %v", err)
	}
	workerPool := fixture.openDirectRuntimePool(t, ctx, "record-draft-rebase-worker", 1)
	workerRepository := newAdmittedCoreDraftRepository(t, workerPool, fixture.admissionGate)
	var holderPID, workerPID int
	if err := holder.QueryRow(ctx, `select pg_catalog.pg_backend_pid()`).Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	if err := workerPool.QueryRow(ctx, `select pg_catalog.pg_backend_pid()`).Scan(&workerPID); err != nil {
		t.Fatal(err)
	}
	raceCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	type rebaseOutcome struct {
		draft records.Draft
		err   error
	}
	outcome := make(chan rebaseOutcome, 1)
	go func() {
		// 内容不变也要推进版本：其他标签页手里旧 ETag 必须失效。
		rebased, err := rebase(raceCtx, workerRepository, draft.ETag, second.RevisionID)
		outcome <- rebaseOutcome{draft: rebased, err: err}
	}()
	waitForMutationTestBlocker(t, raceCtx, fixture.db, workerPID, holderPID, outcome)
	if _, err := holder.Exec(ctx, `select 1 from public.record_drafts where draft_id = $1 for update nowait`, draft.DraftID); err != nil {
		t.Fatalf("draft row locked before record row: %v", err)
	}
	if err := holder.Rollback(ctx); err != nil {
		t.Fatalf("release record lock holder: %v", err)
	}
	result := waitForRecordPlatformResult(t, outcome, "draft rebase after root lock")
	rebased, err := result.draft, result.err
	if err != nil {
		t.Fatalf("rebase(head) error = %v", err)
	}
	if rebased.BaseRevisionID != second.RevisionID || rebased.Version != 2 || rebased.ETag == draft.ETag {
		t.Fatalf("rebase(head) = %#v", rebased)
	}
	assertRecordsPostgresDraftRow(t, ctx, fixture.db, draft.DraftID, second.RevisionID, 2)
	var checkpoints int
	if err := fixture.db.QueryRow(ctx, `
		select count(*)::int from public.record_draft_checkpoints where draft_id = $1`, draft.DraftID).Scan(&checkpoints); err != nil {
		t.Fatalf("count rebase checkpoints: %v", err)
	}
	if checkpoints != 0 {
		t.Fatalf("same-payload rebase checkpoints = %d, want 0", checkpoints)
	}
	reread, err := draftRepository.GetDraft(ctx, draft.DraftID, draft.AuthorID)
	if err != nil || reread.ETag != rebased.ETag || reread.BaseRevisionID != second.RevisionID {
		t.Fatalf("GetDraft() after rebase = (%#v, %v)", reread, err)
	}

	newRecordDraft := createRecordsPostgresDraft(t, ctx, draftRepository, "rdf_pgrebasenew", payload)
	if _, err := draftRepository.PatchDraft(ctx, records.DraftPatchCommand{
		DraftID:        newRecordDraft.DraftID,
		AuthorID:       newRecordDraft.AuthorID,
		IfMatch:        newRecordDraft.ETag,
		Payload:        payload,
		BaseRevisionID: second.RevisionID,
		Policy:         records.DefaultDraftRetentionPolicy(),
	}); !errors.Is(err, records.ErrInvalidDraftCommand) {
		t.Fatalf("rebase(new-record draft) error = %v, want ErrInvalidDraftCommand", err)
	}

	publish := recordsPostgresRevisionCommand(
		t, recordplatform.OperationKindRecordUpdate, recordID, second.RevisionID, second.LockVersion, second.AuthorizationEpoch,
		recordsPostgresCompleteRevisionInput(t, "Rebase three"), "record-draft-rebase-publish",
	)
	publish.DraftID = rebased.DraftID
	publish.DraftETag = rebased.ETag
	if _, err := recordRepository.CommitRevision(ctx, publish); err != nil {
		t.Fatalf("CommitRevision(rebased draft) error = %v", err)
	}
	var remaining int
	if err := fixture.db.QueryRow(ctx, `select count(*)::int from public.record_drafts where draft_id = $1`, draft.DraftID).Scan(&remaining); err != nil {
		t.Fatalf("count published draft: %v", err)
	}
	if remaining != 0 {
		t.Fatalf("published rebased draft rows = %d, want 0", remaining)
	}
}

func waitForRecordsPostgresLockWaiter(t *testing.T, ctx context.Context, db *pgxpool.Pool, queryPattern string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var waiting int
		if err := db.QueryRow(ctx, `
			select count(*)::int from pg_stat_activity
			where wait_event_type = 'Lock' and query like $1`, queryPattern).Scan(&waiting); err != nil {
			t.Fatalf("read lock waiters: %v", err)
		}
		if waiting > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no backend waited on a lock for %q", queryPattern)
}

func assertRecordsPostgresDraftRow(
	t *testing.T,
	ctx context.Context,
	db *pgxpool.Pool,
	draftID string,
	wantBase string,
	wantVersion int64,
) {
	t.Helper()
	var base string
	var version int64
	if err := db.QueryRow(ctx, `
		select base_revision_id, draft_version from public.record_drafts where draft_id = $1`, draftID).Scan(&base, &version); err != nil {
		t.Fatalf("read draft %s: %v", draftID, err)
	}
	if base != wantBase || version != wantVersion {
		t.Fatalf("draft %s = base %q version %d, want %q/%d", draftID, base, version, wantBase, wantVersion)
	}
}

func TestPostgresIntegrationRecordDraftRoutingKeysetPagesThroughTiedTimestamps(t *testing.T) {
	ctx := context.Background()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	repository := newAdmittedCoreDraftRepository(t, fixture.openDirectRuntimePool(t, ctx, "record-draft-keyset", 2), fixture.admissionGate)
	seeded := make(map[string]bool, 5)
	for index := 0; index < 5; index++ {
		draftID := fmt.Sprintf("rdf_pgkeyset%d", index)
		createRecordsPostgresDraft(t, ctx, repository, draftID, recordsPostgresDraftPayload(t, draftID))
		seeded[draftID] = true
	}
	if _, err := fixture.db.Exec(ctx, `
		update public.record_drafts set updated_at = timestamptz '2026-08-06 09:00:00+00'
		where author_id = $1`, recordsPostgresDraftAuthorID,
	); err != nil {
		t.Fatalf("collapse draft activity timestamps: %v", err)
	}

	var cursor *records.DraftCursor
	walked := make([]string, 0, len(seeded))
	for pass := 0; pass <= len(seeded); pass++ {
		routings, err := repository.ListDraftRoutings(ctx, recordsPostgresDraftAuthorID,
			records.DraftCandidatePage{After: cursor, Limit: 1})
		if err != nil {
			t.Fatalf("ListDraftRoutings(pass %d) error = %v", pass, err)
		}
		if len(routings) == 0 {
			break
		}
		if len(routings) != 1 {
			t.Fatalf("ListDraftRoutings(pass %d) = %d routings, want 1", pass, len(routings))
		}
		walked = append(walked, routings[0].DraftID)
		cursor = &records.DraftCursor{
			UpdatedAt: routings[0].UpdatedAt, DraftID: routings[0].DraftID,
		}
	}
	if len(walked) != len(seeded) {
		t.Fatalf("keyset walk visited %v, want all %d drafts exactly once", walked, len(seeded))
	}
	for _, draftID := range walked {
		if !seeded[draftID] {
			t.Fatalf("keyset walk served %q twice or served an unknown draft: %v", draftID, walked)
		}
		delete(seeded, draftID)
	}
	// Descending draft_id is the tie-break, so the walk order is fully determined.
	if !sort.SliceIsSorted(walked, func(left, right int) bool { return walked[left] > walked[right] }) {
		t.Fatalf("keyset walk order = %v, want descending draft ids under tied timestamps", walked)
	}
}

func TestPostgresIntegrationRecordDraftPatchRechecksMembershipAfterLockWait(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	const application = "draft-membership-recheck"
	pool := fixture.openDirectRuntimePool(t, ctx, application, 4)
	recordRepository := newRevisionMutationAdmittedRepository(t, ImportAttachmentGCFixture{Runtime: pool, Gate: fixture.admissionGate})
	created, err := recordRepository.CommitRevision(ctx, revisionBirthBatchCommand(t, ctx, ImportAttachmentGCFixture{Runtime: pool, Gate: fixture.admissionGate}, recordsPostgresCompleteRevisionInput(t, "Membership target"), "draft-member-target"))
	if err != nil {
		t.Fatal(err)
	}
	repository := newAdmittedCoreDraftRepository(t, pool, fixture.admissionGate)
	draft, err := repository.CreateDraft(ctx, records.DraftCreateCommand{
		DraftID: "rdf_memberrecheck", ProjectID: recordauth.ProjectIDDefault, RecordID: created.RecordID,
		BaseRevisionID: created.RevisionID, AuthorID: recordsPostgresDraftAuthorID,
		Payload: recordsPostgresDraftPayload(t, "before"), Policy: records.DefaultDraftRetentionPolicy(),
	})
	if err != nil {
		t.Fatal(err)
	}
	holder, err := fixture.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback(context.Background()) }()
	if _, err := holder.Exec(ctx, `select 1 from public.users where user_id=$1 for update`, draft.AuthorID); err != nil {
		t.Fatal(err)
	}
	updatedPayload := recordsPostgresDraftPayload(t, "after")
	done := make(chan error, 1)
	go func() {
		_, err := repository.PatchDraft(ctx, records.DraftPatchCommand{DraftID: draft.DraftID, AuthorID: draft.AuthorID,
			IfMatch: draft.ETag, Payload: updatedPayload, Policy: records.DefaultDraftRetentionPolicy()})
		done <- err
	}()
	waitForRecordPlatformBackendLock(t, ctx, fixture.db, application)
	if _, err := holder.Exec(ctx, `update public.users set disabled_at=clock_timestamp() where user_id=$1`, draft.AuthorID); err != nil {
		t.Fatal(err)
	}
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := waitForRecordPlatformResult(t, done, "draft membership recheck"); !errors.Is(err, recordauth.ErrDenied) {
		t.Fatalf("patch after member was disabled = %v", err)
	}
	var version, checkpoints int64
	if err := fixture.db.QueryRow(ctx, `select draft_version,(select count(*) from public.record_draft_checkpoints where draft_id=$1)
		from public.record_drafts where draft_id=$1`, draft.DraftID).Scan(&version, &checkpoints); err != nil {
		t.Fatal(err)
	}
	if version != 1 || checkpoints != 0 {
		t.Fatalf("disabled member changed draft: version=%d checkpoints=%d", version, checkpoints)
	}
}

func newAdmittedCoreDraftRepository(t *testing.T, pool *pgxpool.Pool, gate AdmissionGate) *PostgresRecordDraftRepository {
	t.Helper()
	repository := NewPostgresRecordDraftRepository(pool, gate)
	if err := repository.ConfigureRecordMutationAuthorization(NewPostgresCollaborationMembershipReader(), newRecordsPostgresAuthorization(t, pool, gate)); err != nil {
		t.Fatal(err)
	}
	return repository
}

func newRecordsPostgresDraftRepository(pool *pgxpool.Pool) *PostgresRecordDraftRepository {
	subjects, err := records.NewSubjectAdapterRegistry([]records.SubjectSourceAdapter{
		NewVPSRecordSubjectAdapter(NewPostgresVPSAssetRepository(pool)),
		NewMonitoringInstanceRecordSubjectAdapter(NewPostgresMonitoringInstanceRepository(pool)),
		NewTargetRecordSubjectAdapter(NewPostgresTargetRepository(pool)),
	})
	if err != nil {
		panic(err)
	}
	witness, err := NewWitnessedRecordSubjectTombstoneReader("", recordauth.ProjectIDDefault, nil, pool)
	if err != nil {
		panic(err)
	}
	repository := NewPostgresRecordDraftRepository(pool, allowRecordPlatformAdmissionGate)
	authorization := NewPostgresCurrentRecordAuthorizationSource(pool, NewRecordSubjectReadResolver(subjects, witness), allowRecordPlatformAdmissionGate)
	if err := repository.ConfigureRecordMutationAuthorization(NewPostgresCollaborationMembershipReader(), authorization); err != nil {
		panic(err)
	}
	return repository
}

func recordsPostgresDraftPayload(t *testing.T, title string) records.DraftPayload {
	t.Helper()
	payload, err := records.NewDraftPayload([]byte(fmt.Sprintf(`{"title":%q}`, title)))
	if err != nil {
		t.Fatalf("NewDraftPayload(%q) error = %v", title, err)
	}
	return payload
}

func createRecordsPostgresDraft(
	t *testing.T,
	ctx context.Context,
	repository *PostgresRecordDraftRepository,
	draftID string,
	payload records.DraftPayload,
) records.Draft {
	t.Helper()
	draft, err := repository.CreateDraft(ctx, records.DraftCreateCommand{
		DraftID:   draftID,
		ProjectID: recordauth.ProjectIDDefault,
		AuthorID:  recordsPostgresDraftAuthorID,
		Payload:   payload,
		Policy:    records.DefaultDraftRetentionPolicy(),
	})
	if err != nil {
		t.Fatalf("CreateDraft(%q) error = %v", draftID, err)
	}
	return draft
}

func assertRecordsPostgresDraftFormalSideEffects(
	t *testing.T,
	ctx context.Context,
	db *pgxpool.Pool,
	wantActivities int,
	wantOutbox int,
) {
	t.Helper()
	var activityCount int
	var outboxCount int
	if err := db.QueryRow(ctx, `
		select (select count(*)::int from public.record_domain_activities),
		       (select count(*)::int from public.record_outbox)`).Scan(&activityCount, &outboxCount); err != nil {
		t.Fatalf("count draft formal side effects: %v", err)
	}
	if activityCount != wantActivities || outboxCount != wantOutbox {
		t.Fatalf("draft formal side effects = activities %d outbox %d, want %d/%d",
			activityCount, outboxCount, wantActivities, wantOutbox)
	}
}

func TestPostgresIntegrationRecordDraftPublicationRollbackAndNoChange(t *testing.T) {
	ctx := context.Background()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	pool := fixture.openDirectRuntimePool(t, ctx, "draft-publication-atomicity", 2)
	repository := newRevisionMutationAdmittedRepository(t, ImportAttachmentGCFixture{Runtime: pool, Gate: fixture.admissionGate})
	drafts := newAdmittedCoreDraftRepository(t, pool, fixture.admissionGate)
	initial, err := repository.CommitRevision(ctx, revisionBirthBatchCommand(t, ctx, ImportAttachmentGCFixture{Runtime: pool, Gate: fixture.admissionGate}, recordsPostgresCompleteRevisionInput(t, "Initial"), "draft-atomic-create"))
	if err != nil {
		t.Fatal(err)
	}
	create := func(id, recordID, base string) records.Draft {
		t.Helper()
		draft, err := drafts.CreateDraft(ctx, records.DraftCreateCommand{DraftID: id, ProjectID: recordauth.ProjectIDDefault, RecordID: recordID, BaseRevisionID: base, AuthorID: recordsPostgresDraftAuthorID, Payload: recordsPostgresDraftPayload(t, id), Policy: records.DefaultDraftRetentionPolicy()})
		if err != nil {
			t.Fatal(err)
		}
		return draft
	}
	assertRows := func(draft records.Draft, revision string, version uint64, revisionCount, draftCount, checkpointCount int) {
		t.Helper()
		var current string
		var lock uint64
		var revisions, retained, checkpoints int
		if err := fixture.db.QueryRow(ctx, `select r.current_revision_id,r.lock_version,(select count(*) from public.record_revisions where record_id=r.record_id),(select count(*) from public.record_drafts where draft_id=$2),(select count(*) from public.record_draft_checkpoints where draft_id=$2) from public.records r where record_id=$1`, initial.RecordID, draft.DraftID).Scan(&current, &lock, &revisions, &retained, &checkpoints); err != nil {
			t.Fatal(err)
		}
		if current != revision || lock != version || revisions != revisionCount || retained != draftCount || checkpoints != checkpointCount {
			t.Fatalf("draft publication state: head=%s/%d revisions=%d draft/checkpoints=%d/%d", current, lock, revisions, retained, checkpoints)
		}
	}
	updateDraft := create("rdf_draftatomicupdate", initial.RecordID, initial.RevisionID)
	input := recordsPostgresCompleteRevisionInput(t, "Updated through draft")
	update := recordsPostgresRevisionCommand(t, recordplatform.OperationKindRecordUpdate, initial.RecordID, initial.RevisionID, initial.LockVersion, initial.AuthorizationEpoch, input, "draft-atomic-update")
	update.DraftID, update.DraftETag = updateDraft.DraftID, updateDraft.ETag
	updated, err := repository.CommitRevision(ctx, update)
	if err != nil || !updated.Created || updated.RevisionNo != 2 {
		t.Fatalf("update with draft: %#v %v", updated, err)
	}
	assertRows(updateDraft, updated.RevisionID, updated.LockVersion, 2, 0, 0)
	newDraft := create("rdf_draftatomicnew", "", "")
	wrongRoute := recordsPostgresRevisionCommand(t, recordplatform.OperationKindRecordUpdate, updated.RecordID, updated.RevisionID, updated.LockVersion, updated.AuthorizationEpoch, recordsPostgresCompleteRevisionInput(t, "Rejected new draft"), "draft-rejected-new")
	wrongRoute.DraftID, wrongRoute.DraftETag = newDraft.DraftID, newDraft.ETag
	if _, err := repository.CommitRevision(ctx, wrongRoute); !errors.Is(err, records.ErrDraftRevisionConflict) {
		t.Fatalf("mismatched draft route: %v", err)
	}
	assertRows(newDraft, updated.RevisionID, updated.LockVersion, 2, 1, 0)
	noChangeDraft := create("rdf_draftatomicnochange", updated.RecordID, updated.RevisionID)
	noChangeDraft, err = drafts.PatchDraft(ctx, records.DraftPatchCommand{DraftID: noChangeDraft.DraftID, AuthorID: noChangeDraft.AuthorID, IfMatch: noChangeDraft.ETag, Payload: recordsPostgresDraftPayload(t, "no-change checkpoint"), Policy: records.DefaultDraftRetentionPolicy()})
	if err != nil {
		t.Fatal(err)
	}
	noChange := recordsPostgresRevisionCommand(t, recordplatform.OperationKindRecordUpdate, updated.RecordID, updated.RevisionID, updated.LockVersion, updated.AuthorizationEpoch, input, "draft-atomic-nochange")
	noChange.DraftID, noChange.DraftETag = noChangeDraft.DraftID, noChangeDraft.ETag
	unchanged, err := repository.CommitRevision(ctx, noChange)
	if err != nil || unchanged.Created || unchanged.Replayed || unchanged.RevisionID != updated.RevisionID {
		t.Fatalf("no-change draft publication: %#v %v", unchanged, err)
	}
	assertRows(noChangeDraft, updated.RevisionID, updated.LockVersion, 2, 0, 0)
	replay, err := repository.CommitRevision(ctx, noChange)
	if err != nil || !replay.Replayed || replay.Created || replay.RevisionID != unchanged.RevisionID {
		t.Fatalf("cleaned no-change draft replay: %#v %v", replay, err)
	}
	assertRecordsPostgresDraftFormalSideEffects(t, ctx, fixture.db, 2, 2)
	failingDraft := create("rdf_draftatomicfailure", updated.RecordID, updated.RevisionID)
	failingDraft, err = drafts.PatchDraft(ctx, records.DraftPatchCommand{DraftID: failingDraft.DraftID, AuthorID: failingDraft.AuthorID, IfMatch: failingDraft.ETag, Payload: recordsPostgresDraftPayload(t, "rollback checkpoint"), Policy: records.DefaultDraftRetentionPolicy()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.Exec(ctx, `create function public.reject_draft_cleanup() returns trigger language plpgsql as $$ begin raise exception 'injected draft cleanup failure'; end $$; create trigger reject_draft_cleanup before delete on public.record_drafts for each row when (old.draft_id='rdf_draftatomicfailure') execute function public.reject_draft_cleanup()`); err != nil {
		t.Fatal(err)
	}
	failed := recordsPostgresRevisionCommand(t, recordplatform.OperationKindRecordUpdate, updated.RecordID, updated.RevisionID, updated.LockVersion, updated.AuthorizationEpoch, recordsPostgresCompleteRevisionInput(t, "After cleanup succeeds"), "draft-atomic-failure")
	failed.DraftID, failed.DraftETag = failingDraft.DraftID, failingDraft.ETag
	_, err = repository.CommitRevision(ctx, failed)
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) || pgError.Message != "injected draft cleanup failure" {
		t.Fatalf("cleanup failure boundary: %v", err)
	}
	assertRows(failingDraft, updated.RevisionID, updated.LockVersion, 2, 1, 1)
	assertRecordsPostgresDraftFormalSideEffects(t, ctx, fixture.db, 2, 2)
	if _, err := fixture.db.Exec(ctx, `drop trigger reject_draft_cleanup on public.record_drafts; drop function public.reject_draft_cleanup()`); err != nil {
		t.Fatal(err)
	}
	recovered, err := repository.CommitRevision(ctx, failed)
	if err != nil || !recovered.Created || recovered.Replayed || recovered.RevisionNo != 3 {
		t.Fatalf("retry rolled back publication: %#v %v", recovered, err)
	}
	assertRows(failingDraft, recovered.RevisionID, recovered.LockVersion, 3, 0, 0)
	staleBaseDraft := create("rdf_draftatomicstalebase", recovered.RecordID, recovered.RevisionID)
	advanced, err := repository.CommitRevision(ctx, recordsPostgresRevisionCommand(t, recordplatform.OperationKindRecordUpdate, recovered.RecordID, recovered.RevisionID, recovered.LockVersion, recovered.AuthorizationEpoch, recordsPostgresCompleteRevisionInput(t, "Concurrent edit"), "draft-atomic-concurrent"))
	if err != nil {
		t.Fatal(err)
	}
	stale := recordsPostgresRevisionCommand(t, recordplatform.OperationKindRecordUpdate, advanced.RecordID, advanced.RevisionID, advanced.LockVersion, advanced.AuthorizationEpoch, recordsPostgresCompleteRevisionInput(t, "Stale draft"), "draft-atomic-stalebase")
	stale.DraftID, stale.DraftETag = staleBaseDraft.DraftID, staleBaseDraft.ETag
	if _, err := repository.CommitRevision(ctx, stale); !errors.Is(err, records.ErrDraftRevisionConflict) {
		t.Fatalf("mismatched draft base: %v", err)
	}
	assertRows(staleBaseDraft, advanced.RevisionID, advanced.LockVersion, 4, 1, 0)
}

func TestPostgresIntegrationRecordDraftCheckpointDeletionFailureRollsBackAndReplays(t *testing.T) {
	ctx := context.Background()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	pool := fixture.openDirectRuntimePool(t, ctx, "draft-checkpoint-rollback", 2)
	signed := ImportAttachmentGCFixture{Runtime: pool, Gate: fixture.admissionGate}
	repository := newRevisionMutationAdmittedRepository(t, signed)
	drafts := newAdmittedCoreDraftRepository(t, pool, fixture.admissionGate)
	initial, err := repository.CommitRevision(ctx, revisionBirthBatchCommand(t, ctx, signed, recordsPostgresCompleteRevisionInput(t, "Before checkpoint failure"), "draft-checkpoint-seed"))
	if err != nil {
		t.Fatalf("create record: %v", err)
	}
	draft, err := drafts.CreateDraft(ctx, records.DraftCreateCommand{
		DraftID: "rdf_checkpointfailure", ProjectID: recordauth.ProjectIDDefault,
		RecordID: initial.RecordID, BaseRevisionID: initial.RevisionID, AuthorID: recordsPostgresDraftAuthorID,
		Payload: recordsPostgresDraftPayload(t, "checkpoint original"), Policy: records.DefaultDraftRetentionPolicy(),
	})
	if err != nil {
		t.Fatalf("create draft: %v", err)
	}
	draft, err = drafts.PatchDraft(ctx, records.DraftPatchCommand{
		DraftID: draft.DraftID, AuthorID: draft.AuthorID, IfMatch: draft.ETag,
		Payload: recordsPostgresDraftPayload(t, "checkpoint changed"), Policy: records.DefaultDraftRetentionPolicy(),
	})
	if err != nil {
		t.Fatalf("patch draft: %v", err)
	}
	if _, err := fixture.db.Exec(ctx, `create function public.reject_checkpoint_publication() returns trigger language plpgsql as $$
		begin
			if exists (select 1 from public.record_drafts d join public.record_revisions r on r.record_id=d.record_id
				where d.draft_id=old.draft_id and r.revision_no=2) then
				raise exception 'checkpoint deletion failed after revision write';
			end if;
			return old;
		end $$;
		create trigger reject_checkpoint_publication before delete on public.record_draft_checkpoints
		for each row when (old.draft_id='rdf_checkpointfailure') execute function public.reject_checkpoint_publication()`); err != nil {
		t.Fatalf("install checkpoint trigger: %v", err)
	}
	installed := true
	cleanup := func() {
		if installed {
			if _, err := fixture.db.Exec(ctx, `drop trigger reject_checkpoint_publication on public.record_draft_checkpoints; drop function public.reject_checkpoint_publication()`); err != nil {
				t.Fatalf("remove checkpoint trigger: %v", err)
			}
			installed = false
		}
	}
	defer cleanup()
	command := recordsPostgresRevisionCommand(t, recordplatform.OperationKindRecordUpdate, initial.RecordID,
		initial.RevisionID, initial.LockVersion, initial.AuthorizationEpoch, recordsPostgresCompleteRevisionInput(t, "After checkpoint failure"), "draft-checkpoint-failure")
	command.DraftID, command.DraftETag = draft.DraftID, draft.ETag
	_, err = repository.CommitRevision(ctx, command)
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) || pgError.Message != "checkpoint deletion failed after revision write" {
		t.Fatalf("checkpoint deletion failure = %v", err)
	}
	var head string
	var version uint64
	var revisions, retained, checkpoints, keys int
	if err := fixture.db.QueryRow(ctx, `select r.current_revision_id,r.lock_version,
		(select count(*) from public.record_revisions where record_id=r.record_id),
		(select count(*) from public.record_drafts where draft_id=$2),
		(select count(*) from public.record_draft_checkpoints where draft_id=$2),
		(select count(*) from public.record_idempotency_keys where idempotency_key=$3)
		from public.records r where r.record_id=$1`, initial.RecordID, draft.DraftID, command.Idempotency.Key.Key).Scan(&head, &version, &revisions, &retained, &checkpoints, &keys); err != nil {
		t.Fatalf("read failed publication state: %v", err)
	}
	if head != initial.RevisionID || version != initial.LockVersion || revisions != 1 || retained != 1 || checkpoints != 1 || keys != 0 {
		t.Fatalf("failed publication state: head=%s/%d revisions=%d draft=%d checkpoints=%d keys=%d", head, version, revisions, retained, checkpoints, keys)
	}
	assertRecordsPostgresDraftFormalSideEffects(t, ctx, fixture.db, 1, 1)
	cleanup()
	committed, err := repository.CommitRevision(ctx, command)
	if err != nil || !committed.Created || committed.Replayed || committed.RevisionNo != 2 {
		t.Fatalf("retry after checkpoint failure = (%#v, %v)", committed, err)
	}
	replayed, err := repository.CommitRevision(ctx, command)
	if err != nil || !replayed.Created || !replayed.Replayed || replayed.RevisionID != committed.RevisionID {
		t.Fatalf("replay after checkpoint failure = (%#v, %v)", replayed, err)
	}
	if err := fixture.db.QueryRow(ctx, `select r.current_revision_id,r.lock_version,
		(select count(*) from public.record_revisions where record_id=r.record_id),
		(select count(*) from public.record_drafts where draft_id=$2),
		(select count(*) from public.record_draft_checkpoints where draft_id=$2)
		from public.records r where r.record_id=$1`, initial.RecordID, draft.DraftID).Scan(&head, &version, &revisions, &retained, &checkpoints); err != nil {
		t.Fatalf("read replayed publication state: %v", err)
	}
	if head != committed.RevisionID || version != committed.LockVersion || revisions != 2 || retained != 0 || checkpoints != 0 {
		t.Fatalf("replayed publication state: head=%s/%d revisions=%d draft=%d checkpoints=%d", head, version, revisions, retained, checkpoints)
	}
	assertRecordsPostgresDraftFormalSideEffects(t, ctx, fixture.db, 2, 2)
}

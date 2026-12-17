package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/ids"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/records"
)

const recordObjectKind = "record"

type PostgresRecordRepository struct {
	platform      *PostgresRecordPlatformRepository
	participants  records.RevisionParticipantRegistry
	authorization *PostgresCurrentRecordAuthorizationSource
	continuity    recordbirth.ContinuitySource
}

func NewPostgresRecordRepository(
	pool *pgxpool.Pool,
	gate AdmissionGate,
	participants []records.RevisionParticipant,
	authorization *PostgresCurrentRecordAuthorizationSource,
	continuity recordbirth.ContinuitySource,
) (*PostgresRecordRepository, error) {
	if authorization == nil {
		return nil, fmt.Errorf("%w: revision authorization", records.ErrInvalidRevisionCommand)
	}
	registry, err := records.NewRevisionParticipantRegistry(participants)
	if err != nil {
		return nil, err
	}
	return &PostgresRecordRepository{
		platform:      NewPostgresRecordPlatformRepository(pool, gate),
		participants:  registry,
		authorization: authorization,
		continuity:    continuity,
	}, nil
}

func (repository *PostgresRecordRepository) PeekCompletedIdempotency(
	ctx context.Context,
	key recordplatform.IdempotencyKey,
) (bool, error) {
	if repository == nil || repository.platform == nil {
		return false, fmt.Errorf("%w: repository", records.ErrInvalidRevisionCommand)
	}
	return repository.platform.PeekCompletedIdempotency(ctx, key)
}

func (repository *PostgresRecordRepository) CommitRevision(
	ctx context.Context,
	command records.RevisionCommitCommand,
) (records.RevisionCommitResult, error) {
	if ctx == nil || repository == nil || repository.platform == nil || repository.authorization == nil {
		return records.RevisionCommitResult{}, fmt.Errorf("%w: repository", records.ErrInvalidRevisionCommand)
	}
	if err := command.Validate(); err != nil {
		return records.RevisionCommitResult{}, err
	}
	prepared, err := prepareRecordRevision(command)
	if err != nil {
		return records.RevisionCommitResult{}, err
	}

	commands := []records.RevisionCommitCommand{command}
	authority, err := repository.prepareRevisionMutationAuthority(ctx, commands)
	if err != nil {
		return records.RevisionCommitResult{}, err
	}
	var result records.RevisionCommitResult
	err = repository.runRevisionMutationTransaction(ctx, commands, func(ctx context.Context, transaction *RecordPlatformTransaction, proof []byte) error {
		result = records.RevisionCommitResult{}
		batch, err := acquireRevisionBatch(ctx, transaction, repository.participants, authority, commands, nil, proof)
		if err != nil {
			return err
		}
		committed, err := repository.commitRevisionOnTx(ctx, transaction, command, prepared, batch, 0)
		if err != nil {
			return err
		}
		result = committed
		return nil
	})
	if err != nil {
		return records.RevisionCommitResult{}, err
	}
	return result, nil
}

func (repository *PostgresRecordRepository) CommitRevisions(
	ctx context.Context,
	commands []records.RevisionCommitCommand,
) ([]records.RevisionCommitResult, error) {
	if ctx == nil || repository == nil || repository.platform == nil || repository.authorization == nil || len(commands) == 0 {
		return nil, fmt.Errorf("%w: repository", records.ErrInvalidRevisionCommand)
	}
	prepared := make([]preparedRecordRevision, 0, len(commands))
	for _, command := range commands {
		if err := command.Validate(); err != nil {
			return nil, err
		}
		next, err := prepareRecordRevision(command)
		if err != nil {
			return nil, err
		}
		prepared = append(prepared, next)
	}
	authority, err := repository.prepareRevisionMutationAuthority(ctx, commands)
	if err != nil {
		return nil, err
	}
	results := make([]records.RevisionCommitResult, len(commands))
	err = repository.runRevisionMutationTransaction(ctx, commands, func(ctx context.Context, transaction *RecordPlatformTransaction, proof []byte) error {
		clear(results)
		batch, err := acquireRevisionBatch(ctx, transaction, repository.participants, authority, commands, nil, proof)
		if err != nil {
			return err
		}
		for index, command := range commands {
			result, err := repository.commitRevisionOnTx(ctx, transaction, command, prepared[index], batch, index)
			if err != nil {
				return err
			}
			results[index] = result
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return results, nil
}

func (repository *PostgresRecordRepository) CommitRevisionsFinishing(
	ctx context.Context,
	commands []records.RevisionCommitCommand,
	finish records.RevisionCommitFinish,
) ([]records.RevisionCommitResult, error) {
	if ctx == nil || repository == nil || repository.platform == nil || repository.authorization == nil || len(commands) == 0 || finish.Validate() != nil {
		return nil, fmt.Errorf("%w: repository", records.ErrInvalidRevisionCommand)
	}
	finishActorDigest := finish.Actor.CanonicalHash()
	prepared := make([]preparedRecordRevision, 0, len(commands))
	for _, command := range commands {
		if err := command.Validate(); err != nil {
			return nil, err
		}
		if command.Actor.CanonicalHash() != finishActorDigest {
			return nil, records.ErrInvalidRevisionCommand
		}
		if command.BirthPermit.AllocationID != "" && command.BirthRequest.Purpose != recordbirth.PurposeImport {
			return nil, records.ErrInvalidRevisionCommand
		}
		next, err := prepareRecordRevision(command)
		if err != nil {
			return nil, err
		}
		prepared = append(prepared, next)
	}
	authority, err := repository.prepareRevisionMutationAuthority(ctx, commands)
	if err != nil {
		return nil, err
	}
	originID, err := newRecordOriginID()
	if err != nil {
		return nil, fmt.Errorf("%w: origin", records.ErrInvalidRevisionCommand)
	}
	results := make([]records.RevisionCommitResult, len(commands))
	err = repository.runRevisionMutationTransaction(ctx, commands, func(ctx context.Context, transaction *RecordPlatformTransaction, proof []byte) error {
		clear(results)
		batch, err := acquireRevisionBatch(ctx, transaction, repository.participants, authority, commands, &finish, proof)
		if err != nil {
			return err
		}
		if !batch.importReplayed {
			if err := assertOriginAvailableOnTx(ctx, transaction, finish.OriginDigest); err != nil {
				return err
			}
		}
		for index, command := range commands {
			result, err := repository.commitRevisionOnTx(ctx, transaction, command, prepared[index], batch, index)
			if err != nil {
				return err
			}
			results[index] = result
			if batch.importReplayed {
				continue
			}
			binding, err := json.Marshal(struct {
				RecordID         string `json:"record_id"`
				OriginKind       string `json:"origin_kind"`
				OriginID         string `json:"origin_id"`
				OriginGeneration uint64 `json:"origin_generation"`
			}{result.RecordID, "import_archive", finish.ImportJobID, finish.JobLockVersion})
			if err != nil {
				return err
			}
			if _, err := transaction.tx.Exec(ctx, `select public.record_write_bind_record($1)`, binding); err != nil {
				return fmt.Errorf("bind import archive target: %w", err)
			}
		}
		sourceRecord := finish.SourceRecord
		if sourceRecord == "" && len(results) > 0 {
			sourceRecord = results[0].RecordID
		}
		if batch.importReplayed {
			var exists bool
			if err := transaction.tx.QueryRow(ctx, `select exists(select 1 from public.record_origins where project_id='default' and origin_kind=$1 and origin_digest=$2 and source_record_id=$3)`, finish.OriginKind, finish.OriginDigest[:], sourceRecord).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrRecordImportCASConflict
			}
			return nil
		}
		if err := insertOriginOnTx(ctx, transaction, originID, InsertRecordOriginInput{
			OriginKind:   finish.OriginKind,
			OriginDigest: finish.OriginDigest,
			SourceRecord: sourceRecord,
		}); err != nil {
			return err
		}
		return markImportJobAppliedOnTx(ctx, transaction, finish)
	})
	if err != nil {
		return nil, err
	}
	return results, nil
}

func (repository *PostgresRecordRepository) runRevisionMutationTransaction(ctx context.Context, commands []records.RevisionCommitCommand, callback func(context.Context, *RecordPlatformTransaction, []byte) error) error {
	hasCreate := false
	for _, command := range commands {
		if command.Idempotency.Key.OperationKind == recordplatform.OperationKindRecordCreate {
			hasCreate = true
			break
		}
	}
	if hasCreate {
		needsBirth := false
		err := repository.platform.runRecordPlatformTransaction(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadOnly}, func(ctx context.Context, transaction *RecordPlatformTransaction) error {
			for _, command := range commands {
				if command.Idempotency.Key.OperationKind != recordplatform.OperationKindRecordCreate {
					continue
				}
				completed, err := peekRevisionReplay(ctx, transaction.tx, command)
				if err != nil {
					return err
				}
				if !completed {
					needsBirth = true
					break
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if needsBirth {
			return repository.platform.runSourceAuthorizedBirthMutationTransaction(ctx, repository.continuity, callback)
		}
	}
	return repository.platform.runSourceAuthorizedMutationTransaction(ctx, func(ctx context.Context, transaction *RecordPlatformTransaction) error {
		return callback(ctx, transaction, nil)
	})
}

func newRecordOriginID() (string, error) {
	return ids.New("ror")
}

func (repository *PostgresRecordRepository) commitRevisionOnTx(
	ctx context.Context,
	transaction *RecordPlatformTransaction,
	command records.RevisionCommitCommand,
	prepared preparedRecordRevision,
	batch *revisionBatchAcquisition,
	index int,
) (records.RevisionCommitResult, error) {
	claim, err := batch.claim(ctx, transaction, command)
	if err != nil {
		return records.RevisionCommitResult{}, err
	}
	if (claim.ReplayResult == nil) == (claim.Owner == nil) {
		return records.RevisionCommitResult{}, fmt.Errorf("%w: missing idempotency owner", records.ErrInvalidRevisionCommand)
	}
	if claim.ReplayResult != nil {
		result, err := loadRecordRevisionReplayResult(ctx, transaction.tx, command, prepared)
		if err != nil {
			return records.RevisionCommitResult{}, err
		}
		if command.PublicationBinding != nil {
			semantic, err := command.Idempotency.RequestFingerprint.PersistedBytes()
			if err != nil {
				return records.RevisionCommitResult{}, err
			}
			receipt, err := records.RevisionPublicationReceipt(*command.PublicationBinding, semantic, result.RevisionID, result.Created)
			if err != nil {
				return records.RevisionCommitResult{}, err
			}
			if !receipt.MatchesPersisted(*claim.ReplayResult) {
				if !command.Idempotency.RequestFingerprint.MatchesPersisted(*claim.ReplayResult) ||
					command.PublicationBinding.ComparisonIntent != "" || len(command.PublicationBinding.EvidenceItems) != 0 {
					return records.RevisionCommitResult{}, recordplatform.ErrIdempotencyKeyReused
				}
				snapshots, err := loadStoredRecordRevisionEvidenceSnapshotIDs(ctx, transaction.tx, result.RevisionID)
				if err != nil {
					return records.RevisionCommitResult{}, err
				}
				var author, reason string
				if err := transaction.tx.QueryRow(ctx, `select author_id, save_reason from public.record_revisions where record_id=$1 and revision_id=$2`, command.RecordID, result.RevisionID).Scan(&author, &reason); err != nil {
					return records.RevisionCommitResult{}, err
				}
				if len(snapshots) != 0 || reason != command.Input.SaveReason() || (result.Created && author != command.Actor.UserID) {
					return records.RevisionCommitResult{}, recordplatform.ErrIdempotencyKeyReused
				}
			}
		} else if !command.Idempotency.RequestFingerprint.MatchesPersisted(*claim.ReplayResult) {
			return records.RevisionCommitResult{}, recordplatform.ErrIdempotencyKeyReused
		}
		return result, nil
	}
	var root lockedRecordRoot
	switch command.Idempotency.Key.OperationKind {
	case recordplatform.OperationKindRecordCreate:
		if !batch.created[index] {
			return records.RevisionCommitResult{}, records.ErrInvalidRevisionCommand
		}
		root, err = lockRecordRoot(ctx, transaction.tx, command.RecordID)
		if err != nil {
			return records.RevisionCommitResult{}, err
		}
		if root.currentRevisionID != nil || root.currentRevisionNo != 0 || root.lockVersion != command.LockVersion ||
			root.authorizationEpoch != command.AuthorizationEpoch || command.BaseRevisionID != "" {
			return records.RevisionCommitResult{}, records.ErrRecordRevisionConflict
		}
	case recordplatform.OperationKindRecordUpdate:
		root, err = lockRecordRoot(ctx, transaction.tx, command.RecordID)
		if err != nil {
			return records.RevisionCommitResult{}, err
		}
		if root.currentRevisionID == nil || *root.currentRevisionID != command.BaseRevisionID ||
			root.currentRevisionNo == 0 || root.lockVersion != command.LockVersion ||
			root.authorizationEpoch != command.AuthorizationEpoch {
			return records.RevisionCommitResult{}, records.ErrRecordRevisionConflict
		}
	default:
		return records.RevisionCommitResult{}, fmt.Errorf("%w: operation", records.ErrInvalidRevisionCommand)
	}
	if err := lockPublishedRecordDraft(ctx, transaction.tx, command); err != nil {
		return records.RevisionCommitResult{}, err
	}
	if root.currentRevisionID != nil && bytes.Equal(root.canonicalHash, prepared.canonicalHash[:]) {
		result := records.RevisionCommitResult{
			RecordID:           command.RecordID,
			RevisionID:         *root.currentRevisionID,
			RevisionNo:         root.currentRevisionNo,
			LockVersion:        root.lockVersion,
			AuthorizationEpoch: root.authorizationEpoch,
			Lifecycle:          root.lifecycle,
			Created:            false,
			CommittedAt:        root.currentRevisionCreatedAt,
		}
		if err := cleanupPublishedRecordDraft(ctx, transaction.tx, command); err != nil {
			return records.RevisionCommitResult{}, err
		}
		if err := completeRevisionIdempotency(ctx, transaction, command, *claim.Owner, result); err != nil {
			return records.RevisionCommitResult{}, err
		}
		return result, nil
	}

	revisionNo := root.currentRevisionNo + 1
	nextLockVersion := root.lockVersion + 1
	nextAuthorizationEpoch := root.authorizationEpoch + 1
	createdAt, err := insertRecordRevision(ctx, transaction.tx, command, prepared, revisionNo)
	if err != nil {
		return records.RevisionCommitResult{}, err
	}
	if err := insertRecordRevisionRelations(ctx, transaction.tx, prepared); err != nil {
		return records.RevisionCommitResult{}, err
	}
	if err := updateRecordCurrentProjection(ctx, transaction.tx, command, prepared, root, nextLockVersion, nextAuthorizationEpoch); err != nil {
		return records.RevisionCommitResult{}, err
	}
	if command.Idempotency.Key.OperationKind == recordplatform.OperationKindRecordCreate {
		permit := command.BirthPermit
		permit.ContinuityProof = batch.continuityProof
		if err := finishRecordBirthOnTx(ctx, transaction.tx, permit); err != nil {
			return records.RevisionCommitResult{}, err
		}
	}
	if _, err := insertRecordDomainActivity(ctx, transaction.tx, command, prepared, nextLockVersion, nextAuthorizationEpoch); err != nil {
		return records.RevisionCommitResult{}, err
	}
	result := records.RevisionCommitResult{
		RecordID:           command.RecordID,
		RevisionID:         prepared.revisionID,
		RevisionNo:         revisionNo,
		LockVersion:        nextLockVersion,
		AuthorizationEpoch: nextAuthorizationEpoch,
		Lifecycle:          root.lifecycle,
		Created:            true,
		CommittedAt:        createdAt,
	}
	if err := repository.participants.ApplyRevision(ctx, transaction.tx, records.RevisionCommitted{
		Result:              result,
		Input:               command.Input,
		DraftID:             command.DraftID,
		BaseRevisionID:      command.BaseRevisionID,
		EvidencePreparation: command.EvidencePreparation,
		ImportedAttachments: command.ImportedAttachments,
		ActivityKind:        command.ActivityKind,
		OutboxTTL:           command.OutboxTTL,
		Outbox:              transaction,
	}); err != nil {
		return records.RevisionCommitResult{}, err
	}
	outboxEventKind := recordplatform.OutboxEventKindRecordCreated
	if command.Idempotency.Key.OperationKind == recordplatform.OperationKindRecordUpdate {
		outboxEventKind = recordplatform.OutboxEventKindRecordUpdated
	}
	if _, err := transaction.EnqueueOutbox(ctx, recordplatform.OutboxEnqueueInputV1{
		Event: recordplatform.OutboxEvent{
			ProjectID:          string(recordplatform.ProjectIDDefault),
			EventKind:          outboxEventKind,
			SubjectKind:        recordplatform.OutboxSubjectKindRecord,
			SubjectID:          command.RecordID,
			AuthorizationEpoch: result.AuthorizationEpoch,
		},
		ExpiresAfter: command.OutboxTTL,
	}); err != nil {
		return records.RevisionCommitResult{}, err
	}
	if err := cleanupPublishedRecordDraft(ctx, transaction.tx, command); err != nil {
		return records.RevisionCommitResult{}, err
	}
	if err := completeRevisionIdempotency(ctx, transaction, command, *claim.Owner, result); err != nil {
		return records.RevisionCommitResult{}, err
	}
	return result, nil
}

func completeRevisionIdempotency(ctx context.Context, transaction *RecordPlatformTransaction, command records.RevisionCommitCommand, owner recordplatform.OwnerLease, result records.RevisionCommitResult) error {
	fingerprint := command.Idempotency.RequestFingerprint
	if command.PublicationBinding != nil {
		semantic, err := fingerprint.PersistedBytes()
		if err != nil {
			return err
		}
		fingerprint, err = records.RevisionPublicationReceipt(*command.PublicationBinding, semantic, result.RevisionID, result.Created)
		if err != nil {
			return err
		}
	}
	return transaction.CompleteIdempotency(ctx, command.Idempotency.Key, owner, fingerprint)
}

func lockPublishedRecordDraft(ctx context.Context, tx pgx.Tx, command records.RevisionCommitCommand) error {
	if command.DraftID == "" {
		return nil
	}
	draft, err := loadRecordDraftForUpdate(ctx, tx, command.DraftID, command.Input.AuthorID())
	if err != nil {
		return err
	}
	if draft.ETag != command.DraftETag {
		return records.ErrDraftConflict
	}
	switch command.Idempotency.Key.OperationKind {
	case recordplatform.OperationKindRecordCreate:
		if draft.RecordID != "" || draft.BaseRevisionID != "" {
			return records.ErrDraftRevisionConflict
		}
	case recordplatform.OperationKindRecordUpdate:
		if draft.RecordID != command.RecordID || draft.BaseRevisionID != command.BaseRevisionID {
			return records.ErrDraftRevisionConflict
		}
	default:
		return fmt.Errorf("%w: operation", records.ErrInvalidRevisionCommand)
	}
	return nil
}

func cleanupPublishedRecordDraft(ctx context.Context, tx pgx.Tx, command records.RevisionCommitCommand) error {
	if command.DraftID == "" {
		return nil
	}
	// 被新修订引用的附件已由 revision participant 转给记录，剩下的仍归草稿，必须先释放。
	if err := releaseDraftOwnedAttachments(ctx, tx, command.DraftID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		delete from public.record_draft_checkpoints
		where draft_id = $1`, command.DraftID); err != nil {
		return fmt.Errorf("delete published record draft checkpoints: %w", err)
	}
	etagDigest, err := command.DraftETag.Digest()
	if err != nil {
		return err
	}
	deleted, err := tx.Exec(ctx, `
		delete from public.record_drafts
		where draft_id = $1 and author_id = $2 and etag_digest = $3
		  and set_config('houfeng.s3_legacy_draft_publication', $1 || ':' || $4, true) <> ''`,
		command.DraftID, command.Input.AuthorID(), etagDigest[:], command.RecordID)
	if err != nil {
		return fmt.Errorf("delete published record draft: %w", err)
	}
	if deleted.RowsAffected() != 1 {
		return records.ErrDraftConflict
	}
	return nil
}

func (repository *PostgresRecordRepository) CommitRecordLifecycle(
	ctx context.Context,
	command records.RecordLifecycleCommand,
) (records.RecordLifecycleResult, error) {
	if ctx == nil || repository == nil || repository.platform == nil || repository.authorization == nil {
		return records.RecordLifecycleResult{}, fmt.Errorf("%w: repository", records.ErrInvalidRecordLifecycleCommand)
	}
	if err := command.Validate(); err != nil {
		return records.RecordLifecycleResult{}, err
	}
	activityKind, err := command.ActivityKind()
	if err != nil {
		return records.RecordLifecycleResult{}, err
	}
	activityID, err := command.ActivityID()
	if err != nil {
		return records.RecordLifecycleResult{}, err
	}

	authorization, err := repository.authorization.prepareCurrentAuthorization(ctx, []string{command.RecordID})
	if err != nil {
		return records.RecordLifecycleResult{}, err
	}
	var result records.RecordLifecycleResult
	err = repository.platform.runSourceAuthorizedMutationTransaction(ctx, func(ctx context.Context, transaction *RecordPlatformTransaction) error {
		result = records.RecordLifecycleResult{}
		if err := lockComparisonDecisionForWriter(ctx, transaction.tx); err != nil {
			return err
		}
		resources, err := discoverRecordLifecycleMutationResources(ctx, transaction.tx, command)
		if err != nil {
			return err
		}
		if err := acquireRecordMutationResourcesBeforeClaims(ctx, transaction.tx, resources); err != nil {
			return err
		}
		transaction.registerAcquiredIdempotencyScopes(resources)
		claim, err := transaction.ClaimIdempotency(ctx, command.Idempotency)
		if err != nil {
			return err
		}
		if (claim.ReplayResult == nil) == (claim.Owner == nil) {
			return fmt.Errorf("%w: missing idempotency owner", records.ErrInvalidRecordLifecycleCommand)
		}
		if err := acquireRecordMutationResourcesAfterClaims(ctx, transaction.tx, resources); err != nil {
			return err
		}
		rechecked, err := discoverRecordLifecycleMutationResources(ctx, transaction.tx, command)
		if err != nil || !reflect.DeepEqual(resources.resources, rechecked.resources) {
			return &pgconn.PgError{Code: "40001", Message: "record lifecycle route changed; restart transaction"}
		}
		actor, err := (&postgresCollaborationMembershipReader{}).ReadMemberActor(ctx, transaction.tx, command.Actor.ProjectID, command.Actor.UserID)
		if err != nil || actor.CanonicalHash() != command.Actor.CanonicalHash() {
			return recordauth.ErrDenied
		}
		current, err := authorization.resolveCurrentAuthorizationInTransaction(ctx, transaction.tx, actor, command.RecordID)
		if err != nil {
			return err
		}
		capability := recordauth.CapabilityRecordUpdate
		if command.TargetLifecycle == records.LifecycleTrashed {
			capability = recordauth.CapabilityRecordDelete
		}
		if claim.ReplayResult != nil {
			capability = recordauth.CapabilityRecordRead
		}
		if err := records.AuthorizeRecordResource(actor, capability, current.Evidence); err != nil {
			return err
		}
		transaction.registerAcquiredRecordMutationResources(resources)
		if claim.ReplayResult != nil {
			result, err = loadRecordLifecycleReplayResult(
				ctx,
				transaction.tx,
				command,
				activityID,
				activityKind,
			)
			return err
		}

		root, err := lockRecordRoot(ctx, transaction.tx, command.RecordID)
		if err != nil {
			return err
		}
		if root.currentRevisionID == nil || *root.currentRevisionID != command.CurrentRevisionID ||
			root.lockVersion != command.LockVersion || root.authorizationEpoch != command.AuthorizationEpoch ||
			root.lifecycle != command.ExpectedLifecycle {
			return records.ErrRecordRevisionConflict
		}

		nextLockVersion := root.lockVersion + 1
		nextAuthorizationEpoch := root.authorizationEpoch + 1
		changedAt, err := updateRecordLifecycle(
			ctx,
			transaction.tx,
			command,
			command.ExpectedLifecycle,
			nextLockVersion,
			nextAuthorizationEpoch,
		)
		if err != nil {
			return err
		}
		if _, err := insertRecordLifecycleActivity(
			ctx,
			transaction.tx,
			command,
			activityID,
			activityKind,
			nextLockVersion,
			nextAuthorizationEpoch,
			changedAt,
		); err != nil {
			return err
		}

		if err := projectRecordSearchLifecycle(
			ctx,
			transaction.tx,
			command.RecordID,
			command.TargetLifecycle,
			nextLockVersion,
			nextAuthorizationEpoch,
			changedAt,
		); err != nil {
			return err
		}

		result = records.RecordLifecycleResult{
			RecordID:           command.RecordID,
			CurrentRevisionID:  command.CurrentRevisionID,
			LockVersion:        nextLockVersion,
			AuthorizationEpoch: nextAuthorizationEpoch,
			Lifecycle:          command.TargetLifecycle,
			ChangedAt:          changedAt,
		}
		if _, err := transaction.EnqueueOutbox(ctx, recordplatform.OutboxEnqueueInputV1{
			Event: recordplatform.OutboxEvent{
				ProjectID:          string(recordplatform.ProjectIDDefault),
				EventKind:          recordplatform.OutboxEventKindRecordUpdated,
				SubjectKind:        recordplatform.OutboxSubjectKindRecord,
				SubjectID:          command.RecordID,
				AuthorizationEpoch: result.AuthorizationEpoch,
			},
			ExpiresAfter: command.OutboxTTL,
		}); err != nil {
			return err
		}
		return transaction.CompleteIdempotency(
			ctx,
			command.Idempotency.Key,
			*claim.Owner,
			command.Idempotency.RequestFingerprint,
		)
	})
	if err != nil {
		return records.RecordLifecycleResult{}, err
	}
	return result, nil
}

func loadRecordLifecycleReplayResult(
	ctx context.Context,
	tx pgx.Tx,
	command records.RecordLifecycleCommand,
	activityID string,
	activityKind records.DomainActivityKind,
) (records.RecordLifecycleResult, error) {
	var revisionID string
	var observedActivityKind string
	var lockVersion int64
	var authorizationEpoch int64
	var changedAt time.Time
	err := tx.QueryRow(ctx, `
		select revision_id,
		       event_kind,
		       record_lock_version,
		       authorization_epoch,
		       event_at
		from public.record_domain_activities
		where activity_id = $1
		  and project_id = $2
		  and record_id = $3`,
		activityID,
		recordplatform.ProjectIDDefault,
		command.RecordID,
	).Scan(
		&revisionID,
		&observedActivityKind,
		&lockVersion,
		&authorizationEpoch,
		&changedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return records.RecordLifecycleResult{}, records.ErrRecordRevisionConflict
	}
	if err != nil {
		return records.RecordLifecycleResult{}, fmt.Errorf("load record lifecycle replay: %w", err)
	}
	if revisionID != command.CurrentRevisionID || observedActivityKind != string(activityKind) ||
		lockVersion != int64(command.LockVersion+1) || authorizationEpoch != int64(command.AuthorizationEpoch+1) ||
		changedAt.IsZero() {
		return records.RecordLifecycleResult{}, records.ErrRecordRevisionConflict
	}
	return records.RecordLifecycleResult{
		RecordID:           command.RecordID,
		CurrentRevisionID:  revisionID,
		LockVersion:        uint64(lockVersion),
		AuthorizationEpoch: uint64(authorizationEpoch),
		Lifecycle:          command.TargetLifecycle,
		Replayed:           true,
		ChangedAt:          changedAt.UTC(),
	}, nil
}

type preparedRecordRevision struct {
	revisionID     string
	activityID     string
	visibilityJSON []byte
	visibilityHash [32]byte
	canonicalHash  [32]byte
	subjects       []preparedRecordRevisionSubject
	tags           []string
	participants   []preparedRecordRevisionParticipant
}

type preparedRecordRevisionSubject struct {
	subject           records.RevisionSubject
	identityJSON      []byte
	authorizationJSON []byte
}

type preparedRecordRevisionParticipant struct {
	participant  records.RevisionParticipantSnapshot
	identityJSON []byte
}

func prepareRecordRevision(command records.RevisionCommitCommand) (preparedRecordRevision, error) {
	revisionID, err := command.RevisionID()
	if err != nil {
		return preparedRecordRevision{}, err
	}
	activityID, err := command.ActivityID()
	if err != nil {
		return preparedRecordRevision{}, err
	}
	visibility := command.Input.VisibilityScope()
	visibilityJSON, err := json.Marshal(visibility)
	if err != nil {
		return preparedRecordRevision{}, fmt.Errorf("marshal record visibility: %w", err)
	}
	prepared := preparedRecordRevision{
		revisionID:     revisionID,
		activityID:     activityID,
		visibilityJSON: visibilityJSON,
		visibilityHash: visibility.CanonicalHash,
		canonicalHash:  command.Input.CanonicalHash(),
		tags:           command.Input.Tags(),
	}
	for _, subject := range command.Input.Subjects() {
		identityJSON, err := json.Marshal(subject.IdentitySnapshot)
		if err != nil {
			return preparedRecordRevision{}, fmt.Errorf("marshal record subject identity: %w", err)
		}
		authorizationJSON, err := json.Marshal(subject.CaptureAuthorization)
		if err != nil {
			return preparedRecordRevision{}, fmt.Errorf("marshal record subject authorization: %w", err)
		}
		prepared.subjects = append(prepared.subjects, preparedRecordRevisionSubject{
			subject:           subject,
			identityJSON:      identityJSON,
			authorizationJSON: authorizationJSON,
		})
	}
	for _, participant := range command.Input.Participants() {
		identityJSON, err := json.Marshal(participant.IdentitySnapshot)
		if err != nil {
			return preparedRecordRevision{}, fmt.Errorf("marshal record participant identity: %w", err)
		}
		prepared.participants = append(prepared.participants, preparedRecordRevisionParticipant{
			participant:  participant,
			identityJSON: identityJSON,
		})
	}
	return prepared, nil
}

func loadRecordRevisionReplayResult(
	ctx context.Context,
	tx pgx.Tx,
	command records.RevisionCommitCommand,
	prepared preparedRecordRevision,
) (records.RevisionCommitResult, error) {
	var revisionID string
	var revisionNo int64
	var committedAt time.Time
	var created bool
	err := tx.QueryRow(ctx, `
		select revision_id,
		       revision_no,
		       created_at,
		       revision_id = $2
		from public.record_revisions
		where record_id = $1
		  and (
		    revision_id = $2
		    or ($3 <> '' and revision_id = $3)
		  )
		order by case when revision_id = $2 then 0 else 1 end
		limit 1`,
		command.RecordID,
		prepared.revisionID,
		command.BaseRevisionID,
	).Scan(&revisionID, &revisionNo, &committedAt, &created)
	if errors.Is(err, pgx.ErrNoRows) {
		return records.RevisionCommitResult{}, records.ErrRecordRevisionConflict
	}
	if err != nil {
		return records.RevisionCommitResult{}, fmt.Errorf("load record revision replay: %w", err)
	}
	if revisionNo <= 0 || committedAt.IsZero() ||
		(command.Idempotency.Key.OperationKind == recordplatform.OperationKindRecordCreate && !created) ||
		(!created && revisionID != command.BaseRevisionID) {
		return records.RevisionCommitResult{}, records.ErrRecordRevisionConflict
	}

	lockVersion := command.LockVersion
	authorizationEpoch := command.AuthorizationEpoch
	if created {
		lockVersion++
		authorizationEpoch++
	}
	return records.RevisionCommitResult{
		RecordID:           command.RecordID,
		RevisionID:         revisionID,
		RevisionNo:         uint64(revisionNo),
		LockVersion:        lockVersion,
		AuthorizationEpoch: authorizationEpoch,
		Lifecycle:          records.LifecycleActive,
		Created:            created,
		Replayed:           true,
		CommittedAt:        committedAt.UTC(),
	}, nil
}

func assertRecordMutationFence(ctx context.Context, tx pgx.Tx, recordID string) error {
	var reservationState string
	err := tx.QueryRow(ctx, `
		select state
		from public.deletion_reservations
		where project_id = $1
		  and object_kind = $2
		  and object_id = $3
		  and state in ('previewed', 'fenced', 'committed')
		order by case when state in ('fenced', 'committed') then 0 else 1 end,
		         reservation_id
		limit 1
		for update`, recordplatform.ProjectIDDefault, recordObjectKind, recordID).Scan(&reservationState)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("lock record deletion reservation: %w", err)
	}
	if err == nil && reservationState != "previewed" {
		return records.ErrRecordDeletionReserved
	}

	if _, err := tx.Exec(ctx, `
		insert into public.content_delivery_epochs (
			project_id, object_kind, object_id, delivery_epoch
		) values ($1, $2, $3, 0)
		on conflict (project_id, object_kind, object_id) do nothing`,
		recordplatform.ProjectIDDefault, recordObjectKind, recordID,
	); err != nil {
		return fmt.Errorf("initialize record content delivery epoch: %w", err)
	}
	var deliveryEpoch int64
	if err := tx.QueryRow(ctx, `
		select delivery_epoch
		from public.content_delivery_epochs
		where project_id = $1 and object_kind = $2 and object_id = $3
		for update`, recordplatform.ProjectIDDefault, recordObjectKind, recordID).Scan(&deliveryEpoch); err != nil {
		return fmt.Errorf("lock record content delivery epoch: %w", err)
	}
	if deliveryEpoch < 0 {
		return records.ErrRecordDeletionReserved
	}

	var liveFence int
	err = tx.QueryRow(ctx, `
		select 1
		from public.deletion_fence_leases
		where project_id = $1
		  and object_kind = $2
		  and object_id = $3
		  and expires_at > transaction_timestamp()
		for update`, recordplatform.ProjectIDDefault, recordObjectKind, recordID).Scan(&liveFence)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("lock record deletion fence lease: %w", err)
	}
	if err == nil {
		return records.ErrRecordDeletionReserved
	}

	err = tx.QueryRow(ctx, `
		select state
		from public.deletion_reservations
		where project_id = $1
		  and object_kind = $2
		  and object_id = $3
		  and state in ('fenced', 'committed')
		order by reservation_id
		limit 1`, recordplatform.ProjectIDDefault, recordObjectKind, recordID).Scan(&reservationState)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("recheck record deletion reservation: %w", err)
	}
	if err == nil {
		return records.ErrRecordDeletionReserved
	}
	return nil
}

type lockedRecordRoot struct {
	recordID                 string
	projectID                string
	lifecycle                records.Lifecycle
	currentRevisionID        *string
	currentRevisionNo        uint64
	currentRevisionCreatedAt time.Time
	lockVersion              uint64
	authorizationEpoch       uint64
	canonicalHash            []byte
}

func lockRecordRoot(ctx context.Context, tx pgx.Tx, recordID string) (lockedRecordRoot, error) {
	var root lockedRecordRoot
	var lifecycle string
	var lockVersion int64
	var authorizationEpoch int64
	var currentRevisionNo *int64
	var currentRevisionCreatedAt *time.Time
	err := tx.QueryRow(ctx, `
		select root.record_id,
		       root.project_id,
		       root.lifecycle,
		       root.current_revision_id,
		       root.lock_version,
		       root.authorization_epoch,
		       current_revision.canonical_hash,
		       current_revision.revision_no,
		       current_revision.created_at
		from public.records as root
		left join public.record_revisions as current_revision
		  on current_revision.record_id = root.record_id
		 and current_revision.revision_id = root.current_revision_id
		where root.record_id = $1
		for update of root`, recordID).Scan(
		&root.recordID,
		&root.projectID,
		&lifecycle,
		&root.currentRevisionID,
		&lockVersion,
		&authorizationEpoch,
		&root.canonicalHash,
		&currentRevisionNo,
		&currentRevisionCreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedRecordRoot{}, records.ErrRecordNotFound
	}
	if err != nil {
		return lockedRecordRoot{}, fmt.Errorf("lock record root: %w", err)
	}
	if lockVersion < 0 || authorizationEpoch < 0 {
		return lockedRecordRoot{}, records.ErrRecordRevisionConflict
	}
	root.lifecycle = records.Lifecycle(lifecycle)
	root.lockVersion = uint64(lockVersion)
	root.authorizationEpoch = uint64(authorizationEpoch)
	if root.projectID != string(recordplatform.ProjectIDDefault) || records.ValidateLifecycle(root.lifecycle) != nil {
		return lockedRecordRoot{}, records.ErrRecordRevisionConflict
	}
	if root.currentRevisionID == nil {
		if currentRevisionNo != nil || currentRevisionCreatedAt != nil || len(root.canonicalHash) != 0 {
			return lockedRecordRoot{}, records.ErrRecordRevisionConflict
		}
		return root, nil
	}
	if currentRevisionNo == nil || *currentRevisionNo <= 0 || currentRevisionCreatedAt == nil ||
		currentRevisionCreatedAt.IsZero() || len(root.canonicalHash) != 32 {
		return lockedRecordRoot{}, records.ErrRecordRevisionConflict
	}
	root.currentRevisionNo = uint64(*currentRevisionNo)
	root.currentRevisionCreatedAt = currentRevisionCreatedAt.UTC()
	return root, nil
}

func insertRecordRevision(
	ctx context.Context,
	tx pgx.Tx,
	command records.RevisionCommitCommand,
	prepared preparedRecordRevision,
	revisionNo uint64,
) (time.Time, error) {
	template := command.Input.Template()
	var templateID any
	var templateVersion any
	if template != nil {
		templateID = template.ID
		templateVersion = int64(template.Version)
	}
	var createdAt time.Time
	err := tx.QueryRow(ctx, `
		insert into public.record_revisions (
			revision_id, record_id, project_id, base_revision_id, revision_no,
			title, body_markdown, markdown_dialect_version, record_type,
			business_status, status_group, impact_level, occurred_at, completed_at,
			visibility_scope, visibility_digest, owner_id, follow_up_at,
			template_id, template_version, author_id, save_reason, canonical_hash
		) values (
			$1, $2, $3, $4, $5,
			$6, $7, $8, $9,
			$10, $11, $12, $13, $14,
			$15, $16, $17, $18,
			$19, $20, $21, $22, $23
		)
		returning created_at`,
		prepared.revisionID,
		command.RecordID,
		recordplatform.ProjectIDDefault,
		nullableRecordString(command.BaseRevisionID),
		int64(revisionNo),
		command.Input.Title(),
		command.Input.BodyMarkdown(),
		int64(command.Input.MarkdownDialectVersion()),
		string(command.Input.RecordType()),
		nullableRecordString(string(command.Input.BusinessStatus())),
		nullableRecordString(string(command.Input.StatusGroup())),
		string(command.Input.ImpactLevel()),
		command.Input.OccurredAt(),
		command.Input.CompletedAt(),
		prepared.visibilityJSON,
		prepared.visibilityHash[:],
		nullableRecordString(command.Input.OwnerID()),
		command.Input.FollowUpAt(),
		templateID,
		templateVersion,
		command.Input.AuthorID(),
		command.Input.SaveReason(),
		prepared.canonicalHash[:],
	).Scan(&createdAt)
	if err != nil {
		return time.Time{}, fmt.Errorf("insert record revision: %w", err)
	}
	return createdAt.UTC(), nil
}

func insertRecordRevisionRelations(ctx context.Context, tx pgx.Tx, prepared preparedRecordRevision) error {
	for ordinal, subject := range prepared.subjects {
		commandTag, err := tx.Exec(ctx, `
			insert into public.record_revision_subjects (
				revision_id, ordinal, registry_version, subject_kind, relation_role,
				source_id, is_primary, identity_snapshot, capture_authorization,
				capture_authorization_digest
			) values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			prepared.revisionID,
			int64(ordinal),
			int64(subject.subject.RegistryVersion),
			string(subject.subject.Kind),
			string(subject.subject.Role),
			subject.subject.SourceID,
			subject.subject.Primary,
			subject.identityJSON,
			subject.authorizationJSON,
			subject.subject.CaptureAuthorization.Digest[:],
		)
		if err := expectOneRecordRow(commandTag, err, "insert record revision subject"); err != nil {
			return err
		}
	}
	for ordinal, tag := range prepared.tags {
		commandTag, err := tx.Exec(ctx, `
			insert into public.record_revision_tags (revision_id, ordinal, tag_value)
			values ($1, $2, $3)`, prepared.revisionID, int64(ordinal), tag)
		if err := expectOneRecordRow(commandTag, err, "insert record revision tag"); err != nil {
			return err
		}
	}
	for ordinal, participant := range prepared.participants {
		commandTag, err := tx.Exec(ctx, `
			insert into public.record_revision_participants (
				revision_id, ordinal, participant_id, identity_snapshot
			) values ($1, $2, $3, $4)`,
			prepared.revisionID,
			int64(ordinal),
			participant.participant.ParticipantID,
			participant.identityJSON,
		)
		if err := expectOneRecordRow(commandTag, err, "insert record revision participant"); err != nil {
			return err
		}
	}
	return nil
}

func updateRecordCurrentProjection(
	ctx context.Context,
	tx pgx.Tx,
	command records.RevisionCommitCommand,
	prepared preparedRecordRevision,
	root lockedRecordRoot,
	nextLockVersion uint64,
	nextAuthorizationEpoch uint64,
) error {
	commandTag, err := tx.Exec(ctx, `
		update public.records
		set current_revision_id = $2,
		    current_title = $3,
		    current_record_type = $4,
		    current_business_status = $5,
		    current_status_group = $6,
		    current_impact_level = $7,
		    current_occurred_at = $8,
		    current_completed_at = $9,
		    current_visibility_scope = $10,
		    current_visibility_digest = $11,
		    current_owner_id = $12,
		    current_follow_up_at = $13,
		    lock_version = $14,
		    authorization_epoch = $15,
		    updated_at = transaction_timestamp()
		where record_id = $1
		  and lock_version = $16
		  and current_revision_id is not distinct from $17`,
		command.RecordID,
		prepared.revisionID,
		command.Input.Title(),
		string(command.Input.RecordType()),
		nullableRecordString(string(command.Input.BusinessStatus())),
		nullableRecordString(string(command.Input.StatusGroup())),
		string(command.Input.ImpactLevel()),
		command.Input.OccurredAt(),
		command.Input.CompletedAt(),
		prepared.visibilityJSON,
		prepared.visibilityHash[:],
		nullableRecordString(command.Input.OwnerID()),
		command.Input.FollowUpAt(),
		int64(nextLockVersion),
		int64(nextAuthorizationEpoch),
		int64(root.lockVersion),
		root.currentRevisionID,
	)
	if err != nil {
		return fmt.Errorf("update record current projection: %w", err)
	}
	if commandTag.RowsAffected() != 1 {
		return records.ErrRecordRevisionConflict
	}
	return nil
}

func updateRecordLifecycle(
	ctx context.Context,
	tx pgx.Tx,
	command records.RecordLifecycleCommand,
	expectedLifecycle records.Lifecycle,
	nextLockVersion uint64,
	nextAuthorizationEpoch uint64,
) (time.Time, error) {
	var changedAt time.Time
	err := tx.QueryRow(ctx, `
		with stamp as (select clock_timestamp() as now_at)
		update public.records
		set lifecycle = $2,
		    archived_at = case when $2 = 'archived' then stamp.now_at else null end,
		    trashed_at = case when $2 = 'trashed' then stamp.now_at else null end,
		    lock_version = $3,
		    authorization_epoch = $4,
		    updated_at = stamp.now_at
		from stamp
		where record_id = $1
		  and lifecycle = $5
		  and current_revision_id = $6
		  and lock_version = $7
		  and authorization_epoch = $8
		returning updated_at`,
		command.RecordID,
		string(command.TargetLifecycle),
		int64(nextLockVersion),
		int64(nextAuthorizationEpoch),
		string(expectedLifecycle),
		command.CurrentRevisionID,
		int64(command.LockVersion),
		int64(command.AuthorizationEpoch),
	).Scan(&changedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, records.ErrRecordRevisionConflict
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("update record lifecycle: %w", err)
	}
	return changedAt.UTC(), nil
}

func insertRecordDomainActivity(
	ctx context.Context,
	tx pgx.Tx,
	command records.RevisionCommitCommand,
	prepared preparedRecordRevision,
	lockVersion uint64,
	authorizationEpoch uint64,
) (time.Time, error) {
	var eventAt time.Time
	err := tx.QueryRow(ctx, `
		insert into public.record_domain_activities (
			activity_id, project_id, record_id, revision_id, event_kind,
			source_event_id, source_version, actor_id, authorization_epoch,
			record_lock_version, event_at
		) values ($1, $2, $3, $4, $5, $6, 1, $7, $8, $9, transaction_timestamp())
		returning event_at`,
		prepared.activityID,
		recordplatform.ProjectIDDefault,
		command.RecordID,
		prepared.revisionID,
		string(command.ActivityKind),
		prepared.revisionID,
		command.Input.AuthorID(),
		int64(authorizationEpoch),
		int64(lockVersion),
	).Scan(&eventAt)
	if err != nil {
		return time.Time{}, fmt.Errorf("insert record domain activity: %w", err)
	}
	return eventAt.UTC(), nil
}

func insertRecordLifecycleActivity(
	ctx context.Context,
	tx pgx.Tx,
	command records.RecordLifecycleCommand,
	activityID string,
	activityKind records.DomainActivityKind,
	lockVersion uint64,
	authorizationEpoch uint64,
	changedAt time.Time,
) (time.Time, error) {
	var eventAt time.Time
	err := tx.QueryRow(ctx, `
		insert into public.record_domain_activities (
			activity_id, project_id, record_id, revision_id, event_kind,
			source_event_id, source_version, actor_id, authorization_epoch,
			record_lock_version, event_at
		) values ($1, $2, $3, $4, $5, $1, 1, $6, $7, $8, $9)
		returning event_at`,
		activityID,
		recordplatform.ProjectIDDefault,
		command.RecordID,
		command.CurrentRevisionID,
		string(activityKind),
		command.Actor.UserID,
		int64(authorizationEpoch),
		int64(lockVersion),
		changedAt,
	).Scan(&eventAt)
	if err != nil {
		return time.Time{}, fmt.Errorf("insert record lifecycle activity: %w", err)
	}
	return eventAt.UTC(), nil
}

func expectOneRecordRow(commandTag pgconn.CommandTag, err error, operation string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", operation, err)
	}
	if commandTag.RowsAffected() != 1 {
		return fmt.Errorf("%s: %w", operation, records.ErrRecordRevisionConflict)
	}
	return nil
}

func nullableRecordString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

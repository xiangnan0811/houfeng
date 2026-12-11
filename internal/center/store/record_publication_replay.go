package store

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordidentity"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/records"
)

// LookupCompletedRecordCreate returns a content-free candidate only. The
// caller must still authorize the current record and historical revision and
// compare the reconstructed request fingerprint before returning any content.
// An absent claim is a point-in-time observation, not proof that an allocation
// or a concurrent create has never been started.
func (repository *PostgresRecordRepository) LookupCompletedRecordCreate(
	ctx context.Context, actor recordauth.ActorScope, key string,
) (records.CompletedCreateCandidate, bool, error) {
	if ctx == nil || repository == nil || repository.platform == nil {
		return records.CompletedCreateCandidate{}, false, records.ErrInvalidRecordReadRequest
	}
	normalized, err := recordauth.NormalizeActorScope(actor)
	if err != nil {
		return records.CompletedCreateCandidate{}, false, fmt.Errorf("%w: actor", records.ErrInvalidRecordReadRequest)
	}
	claimKey := recordplatform.IdempotencyKey{
		ProjectID:     recordplatform.ProjectID(normalized.ProjectID),
		OperationKind: recordplatform.OperationKindRecordCreate,
		Key:           key,
	}
	if err := claimKey.Validate(); err != nil {
		return records.CompletedCreateCandidate{}, false, err
	}

	var candidate records.CompletedCreateCandidate
	var found bool
	err = repository.platform.RunRecordPlatformTransaction(ctx, func(ctx context.Context, transaction *RecordPlatformTransaction) error {
		var row observedIdempotencyRow
		var recordID, revisionProject, revisionAuthor, rootProject, currentRevision *string
		var revisionNo *int64
		var baseRevision *string
		err := transaction.tx.QueryRow(ctx, `
			select claims.request_fingerprint, claims.result_fingerprint, claims.status,
			       claims.owner_id, claims.owner_generation, claims.owner_expires_at, claims.expires_at,
			       revisions.record_id, revisions.project_id, revisions.author_id,
			       revisions.revision_no, revisions.base_revision_id,
			       roots.project_id, roots.current_revision_id
			from public.record_idempotency_keys claims
			left join public.record_revisions revisions
			  on revisions.revision_id = 'rrv_' || encode(claims.request_fingerprint, 'hex')
			left join public.records roots on roots.record_id = revisions.record_id
			where claims.project_id = $1 and claims.operation_kind = $2 and claims.idempotency_key = $3`,
			string(claimKey.ProjectID), string(claimKey.OperationKind), claimKey.Key,
		).Scan(&row.requestFingerprint, &row.resultFingerprint, &row.status,
			&row.ownerID, &row.ownerGeneration, &row.ownerExpiresAt, &row.expiresAt,
			&recordID, &revisionProject, &revisionAuthor, &revisionNo, &baseRevision,
			&rootProject, &currentRevision)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read completed record create claim: %w", err)
		}
		claim, err := row.record(claimKey)
		if err != nil {
			return err
		}
		if err := claim.Validate(); err != nil {
			return err
		}
		switch claim.Status {
		case recordplatform.IdempotencyStatusInProgress:
			return recordplatform.ErrIdempotencyInProgress
		case recordplatform.IdempotencyStatusConflict:
			return recordplatform.ErrIdempotencyConflictState
		case recordplatform.IdempotencyStatusCompleted:
		default:
			return recordplatform.ErrInvalidIdempotencyRecord
		}
		if len(row.requestFingerprint) != 32 || !bytes.Equal(row.requestFingerprint, row.resultFingerprint) {
			return fmt.Errorf("%w: create request and result", recordplatform.ErrInvalidIdempotencyRecord)
		}
		var fingerprint [32]byte
		copy(fingerprint[:], row.requestFingerprint)
		if fingerprint == [32]byte{} {
			return fmt.Errorf("%w: create request", recordplatform.ErrInvalidIdempotencyRecord)
		}
		if recordID == nil || revisionProject == nil || revisionAuthor == nil || revisionNo == nil ||
			rootProject == nil || currentRevision == nil || !recordidentity.IsValid(*recordID) ||
			*revisionProject != string(normalized.ProjectID) || *rootProject != string(normalized.ProjectID) ||
			*revisionNo != 1 || baseRevision != nil || !records.ValidRevisionID(*currentRevision) {
			return records.ErrRecordRevisionConflict
		}
		if *revisionAuthor != normalized.UserID {
			return recordplatform.ErrIdempotencyKeyReused
		}
		if err := assertRecordReadFence(ctx, transaction.tx, *recordID); err != nil {
			return err
		}
		revisionID := "rrv_" + hex.EncodeToString(fingerprint[:])
		// The first lookup is an unlocked observation. Recheck its complete
		// content-free binding after obtaining the actual record read fence.
		var stillBound bool
		if err := transaction.tx.QueryRow(ctx, `
			select exists (
			  select 1 from public.record_idempotency_keys claims
			  join public.record_revisions revisions on revisions.revision_id = $4
			  join public.records roots on roots.record_id = revisions.record_id
			  where claims.project_id = $1 and claims.operation_kind = $2 and claims.idempotency_key = $3
			    and claims.status = 'completed' and claims.request_fingerprint = $5
			    and claims.result_fingerprint = $5 and claims.owner_id = ''
			    and claims.owner_generation = 0 and claims.owner_expires_at is null
			    and revisions.record_id = $6 and revisions.project_id = $1
			    and revisions.revision_no = 1 and revisions.base_revision_id is null
			    and revisions.author_id = $7 and roots.project_id = $1
			    and roots.current_revision_id is not null
			)`, string(claimKey.ProjectID), string(claimKey.OperationKind), claimKey.Key,
			revisionID, fingerprint[:], *recordID, normalized.UserID).Scan(&stillBound); err != nil {
			return fmt.Errorf("recheck completed record create: %w", err)
		}
		if !stillBound {
			return records.ErrRecordRevisionConflict
		}
		candidate = records.CompletedCreateCandidate{RecordID: *recordID, RevisionID: revisionID, RequestFingerprint: fingerprint}
		found = true
		return nil
	})
	if err != nil {
		return records.CompletedCreateCandidate{}, false, err
	}
	return candidate, found, nil
}

// ReplayRevisionPublication proves an exact completed HTTP draft publication
// before any disposable draft or evidence preparation is attempted.
func (repository *PostgresRecordRepository) ReplayRevisionPublication(ctx context.Context, binding records.RevisionPublicationBinding) (records.RevisionCommitResult, bool, error) {
	if ctx == nil || repository == nil || repository.platform == nil || repository.authorization == nil || binding.Validate() != nil {
		return records.RevisionCommitResult{}, false, records.ErrInvalidRecordReadRequest
	}
	actor, err := recordauth.NormalizeActorScope(binding.Actor)
	if err != nil {
		return records.RevisionCommitResult{}, false, err
	}
	key := recordplatform.IdempotencyKey{ProjectID: recordplatform.ProjectID(actor.ProjectID), OperationKind: recordplatform.OperationKindRecordUpdate, Key: binding.IdempotencyKey}
	var semantic, receipt []byte
	err = repository.platform.RunRecordPlatformTransaction(ctx, func(ctx context.Context, transaction *RecordPlatformTransaction) error {
		var row observedIdempotencyRow
		err := transaction.tx.QueryRow(ctx, `select request_fingerprint, result_fingerprint, status, owner_id, owner_generation, owner_expires_at, expires_at from public.record_idempotency_keys where project_id=$1 and operation_kind=$2 and idempotency_key=$3`, string(key.ProjectID), string(key.OperationKind), key.Key).Scan(&row.requestFingerprint, &row.resultFingerprint, &row.status, &row.ownerID, &row.ownerGeneration, &row.ownerExpiresAt, &row.expiresAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read publication claim: %w", err)
		}
		claim, err := row.record(key)
		if err != nil {
			return err
		}
		if err := claim.Validate(); err != nil {
			return err
		}
		if claim.Status != recordplatform.IdempotencyStatusCompleted {
			return nil
		}
		semantic, receipt = row.requestFingerprint, row.resultFingerprint
		return nil
	})
	if err != nil || len(semantic) == 0 {
		return records.RevisionCommitResult{}, false, err
	}
	var semanticDigest [32]byte
	copy(semanticDigest[:], semantic)
	createdID := "rrv_" + hex.EncodeToString(semantic)
	legacy := bytes.Equal(semantic, receipt)
	created, revisionID := false, ""
	if !legacy {
		for _, candidate := range []struct {
			id      string
			created bool
		}{{createdID, true}, {binding.BaseRevisionID, false}} {
			fingerprint, err := records.RevisionPublicationReceipt(binding, semanticDigest, candidate.id, candidate.created)
			if err != nil {
				return records.RevisionCommitResult{}, false, err
			}
			value, err := fingerprint.PersistedBytes()
			if err != nil {
				return records.RevisionCommitResult{}, false, err
			}
			if bytes.Equal(value[:], receipt) {
				revisionID, created = candidate.id, candidate.created
				break
			}
		}
		if revisionID == "" {
			return records.RevisionCommitResult{}, false, nil
		}
	} else {
		if binding.ComparisonIntent != "" || len(binding.EvidenceItems) != 0 {
			return records.RevisionCommitResult{}, false, nil
		}
		// The legacy key alone is not publication proof. Under the content
		// fence, compare only immutable metadata before attempting authorization
		// or exposing any candidate-specific miss to the caller.
		var proved bool
		err = repository.platform.RunRecordPlatformTransaction(ctx, func(ctx context.Context, transaction *RecordPlatformTransaction) error {
			if err := assertRecordReadFence(ctx, transaction.tx, binding.RecordID); err != nil {
				if errors.Is(err, records.ErrRecordDeletionReserved) {
					return nil
				}
				return err
			}
			var stillBound bool
			if err := transaction.tx.QueryRow(ctx, `select exists(select 1 from public.record_idempotency_keys where project_id=$1 and operation_kind=$2 and idempotency_key=$3 and status='completed' and owner_id='' and owner_generation=0 and owner_expires_at is null and request_fingerprint=$4 and result_fingerprint=$5)`, string(key.ProjectID), string(key.OperationKind), key.Key, semantic, receipt).Scan(&stillBound); err != nil {
				return err
			}
			if !stillBound {
				return nil
			}
			var owner string
			err := transaction.tx.QueryRow(ctx, `select record_id from public.record_revisions where revision_id=$1`, createdID).Scan(&owner)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if owner != "" && owner != binding.RecordID {
				return nil
			}
			if owner != "" {
				revisionID, created = createdID, true
			} else {
				revisionID = binding.BaseRevisionID
			}
			var author, reason string
			var base *string
			var hash []byte
			var hasEvidence bool
			err = transaction.tx.QueryRow(ctx, `select author_id, save_reason, canonical_hash, base_revision_id, exists(select 1 from public.record_revision_evidence e where e.revision_id=r.revision_id) from public.record_revisions r where r.record_id=$1 and r.revision_id=$2 and r.project_id=$3`, binding.RecordID, revisionID, string(actor.ProjectID)).Scan(&author, &reason, &hash, &base, &hasEvidence)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			if len(hash) != 32 || hasEvidence || (created && (author != actor.UserID || base == nil || *base != binding.BaseRevisionID)) {
				return nil
			}
			var canonical [32]byte
			copy(canonical[:], hash)
			fingerprint, err := records.LegacyRevisionPublicationMetadataFingerprint(binding, canonical, reason)
			if err != nil {
				return nil
			}
			proved = bytes.Equal(fingerprint[:], semantic)
			return nil
		})
		if err != nil || !proved {
			return records.RevisionCommitResult{}, false, err
		}
	}
	current, err := repository.authorization.ResolveCurrentRecordAuthorization(ctx, actor, binding.RecordID)
	if err != nil {
		return records.RevisionCommitResult{}, false, err
	}
	if err := records.AuthorizeRecordResource(actor, recordauth.CapabilityRecordRead, current.Evidence); err != nil {
		return records.RevisionCommitResult{}, false, err
	}
	historical, err := repository.authorization.ResolveRecordRevisionAuthorization(ctx, actor, binding.RecordID, revisionID)
	if err != nil {
		return records.RevisionCommitResult{}, false, err
	}
	if historical.RecordID != binding.RecordID || historical.RevisionID != revisionID || historical.CurrentRevisionID != current.CurrentRevisionID || historical.LockVersion != current.LockVersion || historical.AuthorizationEpoch != current.AuthorizationEpoch || historical.Lifecycle != current.Lifecycle {
		return records.RevisionCommitResult{}, false, records.ErrRecordRevisionConflict
	}
	if err := records.AuthorizeRecordResource(actor, recordauth.CapabilityRecordRead, historical.Evidence); err != nil {
		return records.RevisionCommitResult{}, false, err
	}
	var result records.RevisionCommitResult
	var found bool
	err = repository.platform.RunRecordPlatformTransaction(ctx, func(ctx context.Context, transaction *RecordPlatformTransaction) error {
		if err := assertRecordReadFence(ctx, transaction.tx, binding.RecordID); err != nil {
			return err
		}
		member, err := cleanupCurrentMember(ctx, transaction.tx, actor)
		if err != nil {
			return err
		}
		if member.CanonicalHash() != actor.CanonicalHash() {
			return recordauth.ErrDenied
		}
		var stillBound bool
		if err := transaction.tx.QueryRow(ctx, `select exists(select 1 from public.record_idempotency_keys where project_id=$1 and operation_kind=$2 and idempotency_key=$3 and status='completed' and owner_id='' and owner_generation=0 and owner_expires_at is null and request_fingerprint=$4 and result_fingerprint=$5)`, string(key.ProjectID), string(key.OperationKind), key.Key, semantic, receipt).Scan(&stillBound); err != nil {
			return err
		}
		if !stillBound {
			return nil
		}
		stored, err := loadStoredRecordRevision(ctx, transaction.tx, records.StoredRecordRevisionRequest{RecordID: binding.RecordID, RevisionID: revisionID, CurrentRevisionID: current.CurrentRevisionID, LockVersion: current.LockVersion, AuthorizationEpoch: current.AuthorizationEpoch})
		if err != nil {
			return err
		}
		if created && stored.BaseRevisionID != binding.BaseRevisionID {
			return nil
		}
		if legacy {
			revision := records.RecordRevision{RecordID: stored.RecordID, RevisionID: stored.RevisionID, BaseRevisionID: stored.BaseRevisionID, RevisionNo: stored.RevisionNo, Input: stored.Input, CreatedAt: stored.CreatedAt}
			fingerprint, err := records.LegacyRevisionPublicationFingerprint(binding, revision, created)
			if err != nil || !bytes.Equal(fingerprint[:], semantic) {
				return nil
			}
		}
		lock, epoch := binding.LockVersion, binding.AuthorizationEpoch
		if created {
			lock++
			epoch++
		}
		result = records.RevisionCommitResult{RecordID: binding.RecordID, RevisionID: revisionID, RevisionNo: stored.RevisionNo, LockVersion: lock, AuthorizationEpoch: epoch, Lifecycle: records.LifecycleActive, Created: created, Replayed: true, CommittedAt: stored.CreatedAt.UTC()}
		found = true
		return nil
	})
	return result, found, err
}

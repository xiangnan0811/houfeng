package records

import (
	"crypto/sha256"
	"fmt"

	"houfeng/internal/center/evidence"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordidentity"
	"houfeng/internal/center/recordplatform"
)

// RevisionPublicationBinding is the exact transport identity of an existing-record draft publication.
type RevisionPublicationBinding struct {
	Actor              recordauth.ActorScope
	RecordID           string
	IdempotencyKey     string
	BaseRevisionID     string
	LockVersion        uint64
	AuthorizationEpoch uint64
	DraftID            string
	DraftETag          DraftETag
	EvidenceItems      []RevisionPublicationEvidenceItem
	ComparisonIntent   string
}

type RevisionPublicationEvidenceItem struct {
	CaptureIntentID    string
	ExistingSnapshotID string
}

func (binding RevisionPublicationBinding) Validate() error {
	actor, err := recordauth.NormalizeActorScope(binding.Actor)
	key := recordplatform.IdempotencyKey{ProjectID: recordplatform.ProjectID(actor.ProjectID), OperationKind: recordplatform.OperationKindRecordUpdate, Key: binding.IdempotencyKey}
	_, etagErr := binding.DraftETag.Digest()
	if err != nil || key.Validate() != nil || !recordidentity.IsValid(binding.RecordID) || !validRevisionID(binding.BaseRevisionID) || binding.LockVersion == 0 || binding.AuthorizationEpoch == 0 || !validDraftID(binding.DraftID) || etagErr != nil || (binding.ComparisonIntent != "" && len(binding.EvidenceItems) != 0) {
		return ErrInvalidRevisionServiceRequest
	}
	for _, item := range binding.EvidenceItems {
		if (item.CaptureIntentID == "") == (item.ExistingSnapshotID == "") || (item.CaptureIntentID != "" && !evidence.ValidCaptureIntentID(item.CaptureIntentID)) || (item.ExistingSnapshotID != "" && !evidence.ValidSnapshotID(item.ExistingSnapshotID)) {
			return ErrInvalidRevisionServiceRequest
		}
	}
	return nil
}

// RevisionPublicationReceipt seals the exact request, semantic fingerprint and immutable outcome.
func RevisionPublicationReceipt(binding RevisionPublicationBinding, semantic [32]byte, revisionID string, created bool) (recordplatform.RequestFingerprintV1, error) {
	if binding.Validate() != nil || semantic == [32]byte{} || !validRevisionID(revisionID) {
		return recordplatform.RequestFingerprintV1{}, ErrInvalidRevisionServiceRequest
	}
	actor, _ := recordauth.NormalizeActorScope(binding.Actor)
	encoder := revisionCanonicalEncoder{}
	encoder.string("houfeng.records.http-draft-publication-result.v1")
	encoder.string(string(actor.ProjectID))
	encoder.string(binding.RecordID)
	encoder.string(binding.IdempotencyKey)
	encoder.string(binding.BaseRevisionID)
	encoder.uint64(binding.LockVersion)
	encoder.uint64(binding.AuthorizationEpoch)
	encoder.string(binding.DraftID)
	encoder.string(binding.DraftETag.String())
	encoder.uint64(uint64(len(binding.EvidenceItems)))
	for _, item := range binding.EvidenceItems {
		encoder.string(item.CaptureIntentID)
		encoder.string(item.ExistingSnapshotID)
	}
	encoder.string(binding.ComparisonIntent)
	encoder.raw(semantic[:])
	encoder.string(revisionID)
	if created {
		encoder.uint64(1)
	} else {
		encoder.uint64(0)
	}
	digest := sha256.Sum256(encoder.bytes)
	return recordplatform.FingerprintRequestV1(recordplatform.RequestFingerprintInputV1{
		Version:          recordplatform.RequestFingerprintVersionV1,
		OperationKind:    recordplatform.OperationKindRecordUpdate,
		ProjectID:        recordplatform.ProjectID(actor.ProjectID),
		ActorScopeDigest: actor.CanonicalHash(), RequestScopeDigest: digest, PayloadDigest: digest,
	})
}

// LegacyRevisionPublicationFingerprint reconstructs only evidence-free legacy publications.
func LegacyRevisionPublicationFingerprint(binding RevisionPublicationBinding, revision RecordRevision, created bool) ([32]byte, error) {
	actor, err := recordauth.NormalizeActorScope(binding.Actor)
	if err != nil || binding.Validate() != nil || binding.ComparisonIntent != "" || len(binding.EvidenceItems) != 0 || len(revision.Input.EvidenceSnapshotIDs()) != 0 || revision.RecordID != binding.RecordID || (created && (revision.Input.AuthorID() != actor.UserID || revision.BaseRevisionID != binding.BaseRevisionID)) || (!created && revision.RevisionID != binding.BaseRevisionID) {
		return [32]byte{}, fmt.Errorf("%w: legacy publication", ErrInvalidRevisionServiceRequest)
	}
	return LegacyRevisionPublicationMetadataFingerprint(binding, revision.Input.CanonicalHash(), revision.Input.SaveReason())
}

// LegacyRevisionPublicationMetadataFingerprint reconstructs the semantic
// fingerprint from immutable revision metadata, before content authorization.
func LegacyRevisionPublicationMetadataFingerprint(binding RevisionPublicationBinding, hash [32]byte, saveReason string) ([32]byte, error) {
	actor, err := recordauth.NormalizeActorScope(binding.Actor)
	if err != nil || binding.Validate() != nil || binding.ComparisonIntent != "" || len(binding.EvidenceItems) != 0 || hash == [32]byte{} {
		return [32]byte{}, fmt.Errorf("%w: legacy publication metadata", ErrInvalidRevisionServiceRequest)
	}
	request := RevisionSaveRequest{RecordID: binding.RecordID, BaseRevisionID: binding.BaseRevisionID, LockVersion: binding.LockVersion, AuthorizationEpoch: binding.AuthorizationEpoch, DraftID: binding.DraftID, DraftETag: binding.DraftETag, ActivityKind: DomainActivityRecordRevised}
	encoder := revisionCanonicalEncoder{}
	encoder.string(revisionCommitPayloadDomainV1)
	encoder.raw(hash[:])
	encoder.string(actor.UserID)
	encoder.string(saveReason)
	fingerprint, err := recordplatform.FingerprintRequestV1(recordplatform.RequestFingerprintInputV1{Version: recordplatform.RequestFingerprintVersionV1, OperationKind: recordplatform.OperationKindRecordUpdate, ProjectID: recordplatform.ProjectID(actor.ProjectID), ActorScopeDigest: actor.CanonicalHash(), RequestScopeDigest: revisionRequestScopeDigest(request), PayloadDigest: sha256.Sum256(encoder.bytes)})
	if err != nil {
		return [32]byte{}, err
	}
	return fingerprint.PersistedBytes()
}

package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recorddeletion"
)

// s3DeletionV2 is an explicit worker binding shared by both adapters. The
// ordinary runtime and the legacy blob-store configuration do not enable it.
type s3DeletionV2 struct {
	attachments *PostgresAttachmentRepository
	portability *PostgresRecordDeletionRepository
	backend     *attachments.S3BlobStore
	identity    [sha256.Size]byte
	gate        *DeploymentMembershipAdmissionGate
}

// ConfigureS3DeletionV2 binds both V2 adapters to one worker and one S3 route.
// It supplies no database or provider authority; both repositories must already
// use the protected worker admission gate and the direct worker login.
func ConfigureS3DeletionV2(attachmentRepo *PostgresAttachmentRepository, portabilityRepo *PostgresRecordDeletionRepository, backend *attachments.S3BlobStore) error {
	if attachmentRepo == nil || attachmentRepo.beginTx == nil || portabilityRepo == nil || portabilityRepo.platform == nil || portabilityRepo.platform.beginTx == nil || backend == nil {
		return recorddeletion.ErrDeletionSafetyUnavailable
	}
	gate, ok := portabilityRepo.platform.gate.(*DeploymentMembershipAdmissionGate)
	if !ok || gate == nil || gate.identity.InstanceKind != deploymentMembershipInstanceKindWorker || validateDeploymentMembershipIdentity(gate.identity) != nil || attachmentRepo.deletionWorkerAdmission == nil || attachmentRepo.deletionWorkerAdmission.identity != gate.identity {
		return recorddeletion.ErrDeletionSafetyUnavailable
	}
	identity, err := backend.GCStorageIdentity()
	if err != nil || identity == ([sha256.Size]byte{}) {
		return recorddeletion.ErrDeletionSafetyUnavailable
	}
	attachmentRepo.attachmentDeletionBlobMu.Lock()
	defer attachmentRepo.attachmentDeletionBlobMu.Unlock()
	portabilityRepo.portabilityBlobMu.Lock()
	defer portabilityRepo.portabilityBlobMu.Unlock()
	if attachmentRepo.attachmentDeletionLocalCleanup != nil || portabilityRepo.portabilityCleanup.Load() != nil ||
		attachmentRepo.attachmentDeletionBlobStores[attachments.BackendKindLocal] != nil ||
		(attachmentRepo.attachmentDeletionBlobStores[attachments.BackendKindS3] != nil && !sameAttachmentDeletionBlobStore(attachmentRepo.attachmentDeletionBlobStores[attachments.BackendKindS3], backend)) ||
		(portabilityRepo.portabilityBlob != nil && (!sameAttachmentDeletionBlobStore(portabilityRepo.portabilityBlob, backend) || portabilityRepo.portabilityBlobIdentity != identity)) {
		return recorddeletion.ErrDeletionSafetyUnavailable
	}
	if attachmentRepo.attachmentDeletionS3V2 != nil || portabilityRepo.portabilityS3V2 != nil {
		binding := attachmentRepo.attachmentDeletionS3V2
		if binding == nil || binding != portabilityRepo.portabilityS3V2 || binding.backend != backend || binding.identity != identity || binding.gate.identity != gate.identity {
			return recorddeletion.ErrDeletionSafetyUnavailable
		}
		return nil
	}
	binding := &s3DeletionV2{attachmentRepo, portabilityRepo, backend, identity, gate}
	attachmentRepo.attachmentDeletionS3V2 = binding
	portabilityRepo.portabilityS3V2 = binding
	return nil
}

func (repository *PostgresAttachmentRepository) s3V2Binding() *s3DeletionV2 {
	repository.attachmentDeletionBlobMu.RLock()
	defer repository.attachmentDeletionBlobMu.RUnlock()
	return repository.attachmentDeletionS3V2
}

func (repository *PostgresRecordDeletionRepository) s3V2Binding() *s3DeletionV2 {
	repository.portabilityBlobMu.Lock()
	defer repository.portabilityBlobMu.Unlock()
	return repository.portabilityS3V2
}

func (binding *s3DeletionV2) validate() error {
	identity, err := binding.backend.GCStorageIdentity()
	if err != nil || identity != binding.identity {
		return recorddeletion.ErrDeletionSafetyUnavailable
	}
	a, p := binding.attachments, binding.portability
	a.attachmentDeletionBlobMu.RLock()
	defer a.attachmentDeletionBlobMu.RUnlock()
	p.portabilityBlobMu.Lock()
	defer p.portabilityBlobMu.Unlock()
	gate, ok := p.platform.gate.(*DeploymentMembershipAdmissionGate)
	if !ok || gate == nil || gate.identity != binding.gate.identity || a.deletionWorkerAdmission == nil || a.deletionWorkerAdmission.identity != binding.gate.identity ||
		a.attachmentDeletionS3V2 != binding || p.portabilityS3V2 != binding || a.attachmentDeletionLocalCleanup != nil || p.portabilityCleanup.Load() != nil ||
		a.attachmentDeletionBlobStores[attachments.BackendKindLocal] != nil ||
		(a.attachmentDeletionBlobStores[attachments.BackendKindS3] != nil && !sameAttachmentDeletionBlobStore(a.attachmentDeletionBlobStores[attachments.BackendKindS3], binding.backend)) ||
		(p.portabilityBlob != nil && (!sameAttachmentDeletionBlobStore(p.portabilityBlob, binding.backend) || p.portabilityBlobIdentity != binding.identity)) {
		return recorddeletion.ErrDeletionSafetyUnavailable
	}
	return nil
}

type s3V2Request struct {
	clientComparisonPurgeEnvelope
	Adapter        string `json:"adapter"`
	StorageBinding string `json:"storage_binding"`
	Action         string `json:"action"`
	BlobKey        string `json:"blob_key"`
	ObjectVersion  string `json:"object_version"`
	DispatchID     string `json:"dispatch_id"`
	Outcome        string `json:"outcome"`
}

type s3V2Object struct {
	BlobKey       string `json:"blob_key"`
	ObjectVersion string `json:"object_version"`
	Digest        string `json:"sha256_digest"`
	Size          int64  `json:"size_bytes"`
}

func (item s3V2Object) version() (attachments.ObjectVersion, error) {
	digest, err := hex.DecodeString(item.Digest)
	if err != nil || len(digest) != sha256.Size || hex.EncodeToString(digest) != item.Digest || item.ObjectVersion == "null" {
		return attachments.ObjectVersion{}, recorddeletion.ErrDeletionSafetyUnavailable
	}
	version := attachments.ObjectVersion{Key: item.BlobKey, VersionID: item.ObjectVersion, SHA256: [sha256.Size]byte(digest), SizeBytes: item.Size}
	if version.Validate() != nil {
		return attachments.ObjectVersion{}, recorddeletion.ErrDeletionSafetyUnavailable
	}
	return version, nil
}

type s3V2CommandFunc func(context.Context, *s3DeletionV2, []byte, func([]byte) error) (time.Time, error)

type s3V2CommitError struct{ err error }

func (err *s3V2CommitError) Error() string { return err.err.Error() }
func (err *s3V2CommitError) Unwrap() error { return err.err }

// s3V2Transaction keeps the final membership observation and command in the
// same transaction. A candidate is never used until commit is confirmed.
func s3V2Transaction(ctx context.Context, binding *s3DeletionV2, begin func(context.Context, pgx.TxOptions) (pgx.Tx, error), body []byte, validate func([]byte) error) (time.Time, error) {
	if err := binding.validate(); err != nil {
		return time.Time{}, err
	}
	start := time.Now()
	tx, err := begin(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := binding.gate.Admit(ctx, tx); err != nil {
		return time.Time{}, err
	}
	var raw []byte
	if err := tx.QueryRow(ctx, `select public.record_s3_purge_v2($1)`, body).Scan(&raw); err != nil {
		return time.Time{}, err
	}
	if err := validate(raw); err != nil {
		return time.Time{}, err
	}
	if err := binding.validate(); err != nil {
		return time.Time{}, err
	}
	if err := binding.gate.Admit(ctx, tx); err != nil {
		return time.Time{}, err
	}
	var observation admissionObservation
	if err := binding.gate.admitMembershipObserved(ctx, tx, &observation); err != nil {
		return time.Time{}, err
	}
	deadline := start.Add(observation.expires.Sub(observation.now))
	var request s3V2Request
	if err := json.Unmarshal(body, &request); err != nil {
		return time.Time{}, err
	}
	ownerExpiry, err := time.Parse(time.RFC3339Nano, request.OwnerExpiresAt)
	if err != nil {
		return time.Time{}, err
	}
	ownerDeadline := start.Add(ownerExpiry.Sub(observation.now))
	if ownerDeadline.Before(deadline) {
		deadline = ownerDeadline
	}
	if err := tx.Commit(ctx); err != nil {
		return time.Time{}, &s3V2CommitError{err}
	}
	return deadline, nil
}

func (repository *PostgresAttachmentRepository) s3V2Command(ctx context.Context, binding *s3DeletionV2, body []byte, validate func([]byte) error) (time.Time, error) {
	return s3V2Transaction(ctx, binding, func(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error) {
		tx, err := repository.beginTx(ctx, opts)
		if err != nil {
			return nil, err
		}
		pgTx, ok := tx.(pgx.Tx)
		if !ok {
			_ = tx.Rollback(ctx)
			return nil, ErrRecordPlatformAdmissionUnavailable
		}
		return pgTx, nil
	}, body, validate)
}

func (repository *PostgresRecordDeletionRepository) s3V2Command(ctx context.Context, binding *s3DeletionV2, body []byte, validate func([]byte) error) (time.Time, error) {
	return s3V2Transaction(ctx, binding, repository.platform.beginTx, body, validate)
}

func (binding *s3DeletionV2) request(ctx context.Context, target recorddeletion.PurgeTarget, surface [sha256.Size]byte, adapter recorddeletion.AdapterName) (s3V2Request, error) {
	if target.Operation.ContractVersion != recorddeletion.DeletionContractV2 {
		return s3V2Request{}, recorddeletion.ErrDeletionSafetyUnavailable
	}
	body, err := deletionAdapterEnvelope(ctx, nil, target, surface)
	if err != nil {
		return s3V2Request{}, err
	}
	var envelope clientComparisonPurgeEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return s3V2Request{}, err
	}
	return s3V2Request{clientComparisonPurgeEnvelope: envelope, Adapter: string(adapter), StorageBinding: hex.EncodeToString(binding.identity[:])}, nil
}

func (binding *s3DeletionV2) command(ctx context.Context, run s3V2CommandFunc, request s3V2Request, validate func([]byte) error) (time.Time, error) {
	body, err := encodeRecordPurgeCommand(request)
	if err != nil {
		return time.Time{}, err
	}
	deadline, err := run(ctx, binding, body, validate)
	var commitErr *s3V2CommitError
	if errors.As(err, &commitErr) && ctx.Err() == nil {
		// Exact replay cannot adopt another owner or dispatch. No candidate from
		// the uncertain commit is used unless this transaction also commits.
		return run(ctx, binding, body, validate)
	}
	return deadline, err
}

func (binding *s3DeletionV2) purge(ctx context.Context, run s3V2CommandFunc, target recorddeletion.PurgeTarget, surface [sha256.Size]byte, adapter recorddeletion.AdapterName) (recorddeletion.AdapterPurgeReceipt, error) {
	request, err := binding.request(ctx, target, surface, adapter)
	if err != nil {
		return recorddeletion.AdapterPurgeReceipt{}, err
	}
	request.Action = "prepare"
	var items []s3V2Object
	_, err = binding.command(ctx, run, request, func(raw []byte) error {
		var found []s3V2Object
		if err := json.Unmarshal(raw, &found); err != nil || found == nil {
			return recorddeletion.ErrDeletionSafetyUnavailable
		}
		seen := make(map[[2]string]bool, len(found))
		for _, item := range found {
			key := [2]string{item.BlobKey, item.ObjectVersion}
			if _, err := item.version(); err != nil || seen[key] {
				return recorddeletion.ErrDeletionSafetyUnavailable
			}
			seen[key] = true
		}
		items = found
		return nil
	})
	if err != nil {
		return recorddeletion.AdapterPurgeReceipt{}, fmt.Errorf("prepare S3 purge: %w", err)
	}
	for _, item := range items {
		if err := binding.remove(ctx, run, request, item); err != nil {
			return recorddeletion.AdapterPurgeReceipt{}, err
		}
	}
	request.Action = "finish"
	var completed localAdapterPurgeReceipt
	_, err = binding.command(ctx, run, request, func(raw []byte) error { return json.Unmarshal(raw, &completed) })
	if err != nil {
		return recorddeletion.AdapterPurgeReceipt{}, fmt.Errorf("finish S3 purge: %w", err)
	}
	return completed.adapterReceipt(adapter, target, surface)
}

func (binding *s3DeletionV2) remove(ctx context.Context, run s3V2CommandFunc, request s3V2Request, item s3V2Object) error {
	version, err := item.version()
	if err != nil {
		return err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return err
	}
	request.Action, request.BlobKey, request.ObjectVersion, request.DispatchID = "claim", item.BlobKey, item.ObjectVersion, id.String()
	match := func(raw []byte) error {
		var actual s3V2Object
		if err := json.Unmarshal(raw, &actual); err != nil || actual != item {
			return recorddeletion.ErrDeletionSafetyUnavailable
		}
		return nil
	}
	if _, err := binding.command(ctx, run, request, match); err != nil {
		return fmt.Errorf("claim S3 purge target: %w", err)
	}
	receipt, deleteErr := binding.backend.DeleteGCVersionAuthorized(ctx, version, func(ctx context.Context) (time.Time, error) {
		request.Action = "authorize"
		deadline, err := binding.command(ctx, run, request, match)
		if err != nil {
			return time.Time{}, err
		}
		if err := binding.validate(); err != nil {
			return time.Time{}, err
		}
		if err := ctx.Err(); err != nil {
			return time.Time{}, err
		}
		if !time.Now().Before(deadline) {
			return time.Time{}, ErrRecordPlatformAdmissionUnavailable
		}
		return deadline, nil
	})
	if err := binding.validate(); err != nil {
		return errors.Join(deleteErr, err)
	}
	if deleteErr != nil {
		if ctx.Err() != nil {
			return errors.Join(deleteErr, ctx.Err())
		}
		request.Action = "retry"
		_, retryErr := binding.command(ctx, run, request, validateS3V2Empty)
		return errors.Join(fmt.Errorf("delete exact S3 purge target: %w", deleteErr), retryErr)
	}
	if receipt.Version != version {
		return recorddeletion.ErrDeletionSafetyUnavailable
	}
	request.Action, request.Outcome = "complete", "already_absent"
	if receipt.Deleted {
		request.Outcome = "deleted"
	}
	_, err = binding.command(ctx, run, request, validateS3V2Empty)
	if err != nil {
		return fmt.Errorf("complete S3 purge target: %w", err)
	}
	return nil
}

func validateS3V2Empty(raw []byte) error {
	var result map[string]json.RawMessage
	if err := json.Unmarshal(raw, &result); err != nil || result == nil || len(result) != 0 {
		return recorddeletion.ErrDeletionSafetyUnavailable
	}
	return nil
}

func (binding *s3DeletionV2) verify(ctx context.Context, run s3V2CommandFunc, target recorddeletion.PurgeTarget, surface [sha256.Size]byte, receipt recorddeletion.AdapterPurgeReceipt) error {
	request, err := binding.request(ctx, target, surface, receipt.AdapterName)
	if err != nil {
		return err
	}
	request.Action = "verify"
	var completed localAdapterPurgeReceipt
	_, err = binding.command(ctx, run, request, func(raw []byte) error { return json.Unmarshal(raw, &completed) })
	if err != nil {
		return fmt.Errorf("verify S3 purge: %w", err)
	}
	stored, err := completed.adapterReceipt(receipt.AdapterName, target, surface)
	if err != nil {
		return err
	}
	if stored != receipt {
		return recorddeletion.ErrDeletionSafetyUnavailable
	}
	return nil
}

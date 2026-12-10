package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"houfeng/internal/center/attachments"

	"github.com/jackc/pgx/v5"
)

func (repository *PostgresLocalBlobRepository) PrepareLocalCleanup(ctx context.Context, request attachments.LocalCleanupPreparation) (attachments.LocalCleanupTask, error) {
	statement := `select to_jsonb(g) from public.local_blob_gc_prepare($1) g`
	if request.OperationID != nil {
		statement = `select to_jsonb(g) from public.local_blob_purge_prepare($1) g`
	}
	var result attachments.LocalCleanupTask
	err := repository.localCleanupCommandBytes(ctx, statement, request, request.OperationID != nil, func(encoded []byte) error {
		if err := json.Unmarshal(encoded, &result); err != nil {
			return err
		}
		return normalizeLocalCleanupDigests(&result)
	})
	return result, err
}

func (repository *PostgresLocalBlobRepository) ClaimLocalCleanup(ctx context.Context, request attachments.LocalCleanupClaim) (attachments.LocalCleanupSnapshot, error) {
	statement := `select public.local_blob_gc_claim($1)`
	if request.OperationID != nil {
		statement = `select public.local_blob_purge_task_claim($1)`
	}
	return repository.localCleanupCommand(ctx, statement, request, request.OperationID != nil)
}
func (repository *PostgresLocalBlobRepository) ResolveLocalCleanup(ctx context.Context, request attachments.LocalCleanupIdentity) (attachments.LocalCleanupSnapshot, error) {
	statement := `select public.local_blob_gc_resolve($1)`
	if request.OperationID != nil {
		statement = `select public.local_blob_purge_task_resolve($1)`
	}
	return repository.localCleanupCommand(ctx, statement, request, false)
}
func (repository *PostgresLocalBlobRepository) BindLocalCleanupFinal(ctx context.Context, request attachments.LocalCleanupFinalBinding) (attachments.LocalCleanupSnapshot, error) {
	statement := `select public.local_blob_gc_bind_final($1)`
	if request.OperationID != nil {
		statement = `select public.local_blob_purge_bind_final($1)`
	}
	return repository.localCleanupCommand(ctx, statement, request, request.OperationID != nil)
}
func (repository *PostgresLocalBlobRepository) CompleteLocalCleanup(ctx context.Context, request attachments.LocalCleanupCompletion) (attachments.LocalCleanupSnapshot, error) {
	statement := `select public.local_blob_gc_complete($1)`
	if request.OperationID != nil {
		statement = `select public.local_blob_purge_task_complete($1)`
	}
	return repository.localCleanupCommand(ctx, statement, request, false)
}
func (repository *PostgresLocalBlobRepository) localCleanupCommand(ctx context.Context, statement string, request any, admit bool) (attachments.LocalCleanupSnapshot, error) {
	var result attachments.LocalCleanupSnapshot
	err := repository.localCleanupCommandBytes(ctx, statement, request, admit, func(encoded []byte) error {
		if err := json.Unmarshal(encoded, &result); err != nil {
			return err
		}
		return normalizeLocalCleanupDigests(&result.Task)
	})
	return result, err
}

func (repository *PostgresLocalBlobRepository) localCleanupCommandBytes(ctx context.Context, statement string, request any, admit bool, validate func([]byte) error) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	tx, err := repository.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if admit && repository.deletionWorkerAdmission != nil {
		if err := repository.deletionWorkerAdmission.Admit(ctx, tx); err != nil {
			return err
		}
	}
	var encoded []byte
	if err := tx.QueryRow(ctx, statement, body).Scan(&encoded); err != nil {
		return err
	}
	if err := validate(encoded); err != nil {
		return err
	}
	if admit && repository.deletionWorkerAdmission != nil {
		if err := repository.deletionWorkerAdmission.Admit(ctx, tx); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return nil
}
func normalizeLocalCleanupDigests(task *attachments.LocalCleanupTask) error {
	for _, value := range []*string{task.InventoryDigest, task.ReceiptDigest} {
		if value == nil {
			continue
		}
		*value = strings.TrimPrefix(*value, `\x`)
		decoded, err := hex.DecodeString(*value)
		if err != nil || len(decoded) != 32 {
			return attachments.ErrLocalIdentityChanged
		}
	}
	return nil
}

// ConfigureDeletionWorkerAdmission is only wired by the protected worker.
func (repository *PostgresLocalBlobRepository) ConfigureDeletionWorkerAdmission(gate *DeploymentMembershipAdmissionGate) error {
	if repository == nil || gate == nil || gate.identity.InstanceKind != deploymentMembershipInstanceKindWorker {
		return ErrRecordPlatformAdmissionUnavailable
	}
	repository.deletionWorkerAdmission = gate
	return nil
}

// AdmitLocalCleanupEffect returns a monotonic deadline measured from before the
// database observation, so round trips and later work can only shorten it.
func (repository *PostgresLocalBlobRepository) AdmitLocalCleanupEffect(ctx context.Context) (time.Time, error) {
	if repository == nil || repository.deletionWorkerAdmission == nil {
		return time.Time{}, ErrRecordPlatformAdmissionUnavailable
	}
	start := time.Now()
	tx, err := repository.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadOnly})
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `select public.source_application_admit()`); err != nil {
		return time.Time{}, ErrRecordPlatformAdmissionUnavailable
	}
	var observation admissionObservation
	if err := repository.deletionWorkerAdmission.admitMembershipObserved(ctx, tx, &observation); err != nil {
		return time.Time{}, err
	}
	deadline := start.Add(observation.expires.Sub(observation.now))
	if err := tx.Commit(ctx); err != nil {
		return time.Time{}, err
	}
	return deadline, nil
}

var _ attachments.LocalCleanupRepository = (*PostgresLocalBlobRepository)(nil)

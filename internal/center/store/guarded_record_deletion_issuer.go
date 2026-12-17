package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
)

// DeletionReadiness supplies a fresh, stable generation identity only when new
// deletion issuance is currently safe. It does not gate replay or continuation.
type DeletionReadiness interface {
	RequireNewDeletion(context.Context) ([32]byte, error)
}

// NewGuardedRecordDeletionIssuer requires readiness for every new issuance.
// The lower-level constructor remains available for independent profiles.
func NewGuardedRecordDeletionIssuer(repository *PostgresRecordDeletionRepository, deploymentID recordplatform.DeploymentID, birth *recordbirth.Coordinator, backup recorddeletion.DeletionBackupInventorySource, options recorddeletion.ServiceOptions, readiness DeletionReadiness) (*PostgresRecordDeletionIssuer, error) {
	if nilRecordSubjectDependency(readiness) {
		return nil, recorddeletion.ErrDeletionSafetyUnavailable
	}
	issuer, err := NewPostgresRecordDeletionIssuer(repository, deploymentID, birth, backup, options)
	if err != nil {
		return nil, err
	}
	issuer.readiness = readiness
	return issuer, nil
}

// A proof may not wait indefinitely for APP locks before the corresponding write.
const issuerReadinessLifetime = 30 * time.Second

type issuerReadinessProof struct {
	identity [32]byte
	deadline time.Time
}

func (issuer *PostgresRecordDeletionIssuer) requireNewDeletion(ctx context.Context) (issuerReadinessProof, error) {
	if issuer.readiness == nil {
		return issuerReadinessProof{}, nil
	}
	started := time.Now()
	identity, err := issuer.readiness.RequireNewDeletion(ctx)
	if err != nil {
		return issuerReadinessProof{}, errors.Join(recorddeletion.ErrDeletionSafetyUnavailable, err)
	}
	if identity == ([32]byte{}) {
		return issuerReadinessProof{}, recorddeletion.ErrDeletionSafetyUnavailable
	}
	return issuerReadinessProof{identity: identity, deadline: started.Add(issuerReadinessLifetime)}, nil
}

func (proof issuerReadinessProof) transactionContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if proof.deadline.IsZero() {
		return ctx, func() {}
	}
	return context.WithDeadline(ctx, proof.deadline)
}

// A contended decision lock invalidates the observation. The transaction is
// rolled back before waiting, and the caller obtains a new observation.
type issuerDecisionContention struct {
	key     int32
	shared  bool
	rowWait bool
	cause   error
}

func (err *issuerDecisionContention) Error() string { return "deletion decision lock is contended" }

func (err *issuerDecisionContention) Unwrap() error { return err.cause }

func issuerLockTimeout(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "55P03" && pgErr.Message == "canceling statement due to lock timeout" {
		return &issuerDecisionContention{rowWait: true, cause: err}
	}
	return err
}

func isIssuerDecisionContention(err error) bool {
	var contention *issuerDecisionContention
	return errors.As(err, &contention)
}

func (proof issuerReadinessProof) lockPrefix(ctx context.Context, tx pgx.Tx) error {
	if proof.deadline.IsZero() {
		return lockIssuerPrefix(ctx, tx)
	}
	if _, err := tx.Exec(ctx, `select public.source_application_admit()`); err != nil {
		return err
	}
	for _, lock := range []struct {
		key       int32
		shared    bool
		statement string
	}{
		{assetGraphAdvisoryKey, true, `select pg_try_advisory_xact_lock_shared($1,$2)`},
		{comparisonDecisionFenceKey, false, `select pg_try_advisory_xact_lock($1,$2)`},
	} {
		var acquired bool
		if err := tx.QueryRow(ctx, lock.statement, recordAdvisoryClassID, lock.key).Scan(&acquired); err != nil {
			return err
		}
		if !acquired {
			return &issuerDecisionContention{key: lock.key, shared: lock.shared}
		}
	}
	return nil
}

// No new decision may wait on a row or advisory lock after observation. The
// local timeout also covers SQL functions that acquire locks internally.
func (issuer *PostgresRecordDeletionIssuer) runIssuerTransaction(ctx context.Context, proof issuerReadinessProof, callback RecordPlatformTransactionCallback) error {
	platform := issuer.repository.platform
	options := pgx.TxOptions{IsoLevel: pgx.ReadCommitted}
	if proof.deadline.IsZero() {
		return platform.runRecordPlatformTransaction(ctx, options, callback)
	}
	tx, err := platform.startTransactionWithOptions(ctx, options)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, `set local lock_timeout = '1ms'`); err != nil {
		return err
	}
	if err := platform.admit(ctx, tx); err != nil {
		return issuerLockTimeout(err)
	}
	if err := callback(ctx, &RecordPlatformTransaction{repository: platform, tx: tx}); err != nil {
		return fmt.Errorf("run guarded record platform transaction: %w", issuerLockTimeout(err))
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit guarded record platform transaction: %w", err)
	}
	return nil
}

// The cap also bounds callers that supplied no deadline. Each retry refreshes
// the observation, and row-lock retries back off without holding a transaction.
type issuerContentionWait struct {
	deadline time.Time
}

func (wait *issuerContentionWait) context(ctx context.Context) (context.Context, context.CancelFunc) {
	if wait.deadline.IsZero() {
		return ctx, func() {}
	}
	return context.WithDeadline(ctx, wait.deadline)
}

func (wait *issuerContentionWait) wait(ctx context.Context, issuer *PostgresRecordDeletionIssuer, cause error) error {
	var contention *issuerDecisionContention
	if !errors.As(cause, &contention) {
		return nil
	}
	if wait.deadline.IsZero() {
		wait.deadline = time.Now().Add(issuerReadinessLifetime)
	}
	ctx, cancel := context.WithDeadline(ctx, wait.deadline)
	defer cancel()
	if contention.rowWait {
		timer := time.NewTimer(25 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}
	tx, err := issuer.repository.platform.startTransactionWithOptions(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	statement := `select pg_advisory_xact_lock($1,$2)`
	if contention.shared {
		statement = `select pg_advisory_xact_lock_shared($1,$2)`
	}
	_, err = tx.Exec(ctx, statement, recordAdvisoryClassID, contention.key)
	return err
}

func (proof issuerReadinessProof) bind(digest [32]byte) [32]byte {
	if proof.deadline.IsZero() {
		return digest
	}
	h := sha256.New()
	_, _ = h.Write([]byte("houfeng.record-deletion.guarded-preview.v1\x00"))
	_, _ = h.Write(digest[:])
	_, _ = h.Write(proof.identity[:])
	var result [32]byte
	copy(result[:], h.Sum(nil))
	return result
}

func (proof issuerReadinessProof) checkBinding(stored [32]byte, binding recorddeletion.IssuerPreviewBinding) error {
	if proof.deadline.IsZero() {
		return recorddeletion.CheckIssuerPreviewBinding(stored, binding)
	}
	digest, err := recorddeletion.DigestIssuerPreviewBinding(binding)
	if err != nil {
		return err
	}
	if proof.bind(digest) != stored {
		return recorddeletion.ErrDeletionPreviewStale
	}
	return nil
}

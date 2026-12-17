package store

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recorddeletion"
)

func TestGuardedIssuerLockTimeoutClassification(t *testing.T) {
	for _, tc := range []struct {
		name, code, message string
		retry               bool
	}{
		{"lock_timeout", "55P03", "canceling statement due to lock timeout", true},
		{"nowait", "55P03", "could not obtain lock on row in relation \"records\"", false},
		{"other_failure", "57014", "canceling statement due to lock timeout", false},
	} {
		err := &pgconn.PgError{Code: tc.code, Message: tc.message}
		classified := issuerLockTimeout(err)
		if isIssuerDecisionContention(classified) != tc.retry || !errors.Is(classified, err) {
			t.Errorf("%s: classified=%v retry=%t", tc.name, classified, tc.retry)
		}
	}
}

type lockRaceReadiness struct {
	closed       atomic.Bool
	calls        atomic.Int32
	observations chan int32
}

func (r *lockRaceReadiness) RequireNewDeletion(context.Context) ([32]byte, error) {
	calls := r.calls.Add(1)
	if r.observations != nil {
		select {
		case r.observations <- calls:
		default:
		}
	}
	if r.closed.Load() {
		return [32]byte{}, errors.New("test: readiness closed during lock wait")
	}
	return [32]byte{1}, nil
}

// Exercise the actual advisory decision lock with a single restricted APP
// connection. The observer must run again after the lock holder releases it.
func assertGuardedDecisionLockRefusal(t *testing.T, parent context.Context, f *ClientCapabilityFixture, base *PostgresRecordDeletionIssuer, decision func(context.Context, *PostgresRecordDeletionIssuer) error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	pool := revisionBirthBatchRuntimePool(t, ctx, f.Data.Runtime)
	// The parent restores the database before its test cleanups run.
	defer pool.Close()
	pid := int(postgresCollaborationBackendPID(t, ctx, pool))
	birth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(pool, f.Data.Gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	readiness := &lockRaceReadiness{}
	issuer, err := NewGuardedRecordDeletionIssuer(NewPostgresRecordDeletionRepository(pool, f.Data.Gate), base.deploymentID, birth, base.backup, base.options, readiness)
	if err != nil {
		t.Fatal(err)
	}
	blocker, err := f.Data.platform.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback(context.Background()) }()
	var blockerPID int
	if err := blocker.QueryRow(ctx, `select pg_backend_pid()`).Scan(&blockerPID); err != nil {
		t.Fatal(err)
	}
	if _, err := blocker.Exec(ctx, `select pg_advisory_xact_lock($1,$2)`, recordAdvisoryClassID, comparisonDecisionFenceKey); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- decision(ctx, issuer) }()
	waitForPostgresBlockingPID(t, ctx, f.Data.platform.db, pid, blockerPID)
	readiness.closed.Store(true)
	if err := blocker.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, recorddeletion.ErrDeletionSafetyUnavailable) {
		t.Fatalf("decision after readiness closed during lock wait: %v", err)
	}
	if readiness.calls.Load() < 2 {
		t.Fatal("decision did not refresh readiness after contention")
	}
}

func assertGuardedPolicyRowContention(t *testing.T, parent context.Context, f *ClientCapabilityFixture, base *PostgresRecordDeletionIssuer, closeReadiness bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	pool := revisionBirthBatchRuntimePool(t, ctx, f.Data.Runtime)
	defer pool.Close()
	birth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(pool, f.Data.Gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	readiness := &lockRaceReadiness{observations: make(chan int32, 8)}
	issuer, err := NewGuardedRecordDeletionIssuer(NewPostgresRecordDeletionRepository(pool, f.Data.Gate), base.deploymentID, birth, base.backup, base.options, readiness)
	if err != nil {
		t.Fatal(err)
	}
	blocker, err := f.Data.platform.db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = blocker.Rollback(context.Background()) }()
	if _, err := blocker.Exec(ctx, `select 1 from record_platform_internal.record_trash_policy_settings where singleton for update`); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- issuer.RunTrashPolicy(ctx) }()
	for {
		select {
		case calls := <-readiness.observations:
			if calls >= 2 {
				goto retried
			}
		case err := <-result:
			t.Fatalf("policy returned before retrying contended row: %v", err)
		case <-ctx.Done():
			t.Fatalf("policy did not retry contended row: %v", ctx.Err())
		}
	}
retried:
	if closeReadiness {
		readiness.closed.Store(true)
		select {
		case err := <-result:
			if !errors.Is(err, recorddeletion.ErrDeletionSafetyUnavailable) {
				t.Fatalf("policy accepted closed readiness during row contention: %v", err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		var untouched bool
		if err := f.Data.platform.db.QueryRow(ctx, `select first_enabled_at is null from record_platform_internal.record_trash_policy_settings where singleton`).Scan(&untouched); err != nil || !untouched {
			t.Fatalf("closed readiness activated policy: untouched=%t error=%v", untouched, err)
		}
	}
	if err := blocker.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if !closeReadiness {
		select {
		case err := <-result:
			if err != nil {
				t.Fatalf("healthy policy failed after row lock release: %v", err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

// The restricted APP fixture supplies real issuer transactions; this source
// controls the independently evaluated readiness generation and failure point.
type guardedIssuerTestReadiness struct {
	identity [32]byte
	err      error
	calls    int
	failAt   int
	changeAt int
}

func (r *guardedIssuerTestReadiness) RequireNewDeletion(context.Context) ([32]byte, error) {
	r.calls++
	if r.failAt != 0 && r.calls == r.failAt {
		return [32]byte{}, errors.New("test: readiness closed after preview")
	}
	if r.changeAt != 0 && r.calls == r.changeAt {
		return [32]byte{2}, nil
	}
	return r.identity, r.err
}

type guardedIssuerCommitLossTx struct {
	pgx.Tx
	reservationID string
	readiness     *guardedIssuerTestReadiness
	dropped       *bool
}

func (tx *guardedIssuerCommitLossTx) Commit(ctx context.Context) error {
	var bound bool
	if err := tx.Tx.QueryRow(ctx, `select operation_id is not null from public.record_deletion_previews where reservation_id=$1`, tx.reservationID).Scan(&bound); err != nil {
		return err
	}
	if err := tx.Tx.Commit(ctx); err != nil {
		return err
	}
	if bound && !*tx.dropped {
		*tx.dropped = true
		tx.readiness.err = errors.New("test: readiness closed after commit")
		return errors.New("test: committed issuer response lost")
	}
	return nil
}

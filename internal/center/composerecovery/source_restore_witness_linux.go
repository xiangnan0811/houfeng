//go:build linux

package composerecovery

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type sourceRestoreWitnessParticipant struct {
	pool    *pgxpool.Pool
	purpose string
}

type sourceRestoreWitnessSession struct {
	tx       pgx.Tx
	marker   string
	pid      int32
	role     string
	database string
	purpose  string
}

// All probes remain live at once, observed through the same direct bootstrap
// session. Cloned clusters can copy durable identifiers, but not these freshly
// generated per-backend markers. Callers must pin the pools to these sessions
// through the later effects; the marker alone cannot prevent reconnection.
func sourceRestoreSameW2Sessions(ctx context.Context, bootstrap *pgxpool.Pool, participants ...sourceRestoreWitnessParticipant) error {
	if ctx == nil || bootstrap == nil || len(participants) == 0 {
		return errSourceRestore
	}
	anchor, err := bootstrap.Acquire(ctx)
	if err != nil {
		return errSourceRestore
	}
	defer anchor.Release()
	var anchorRole, anchorDatabase string
	var direct bool
	if anchor.QueryRow(ctx, `select session_user::text,current_database(),session_user=current_user and current_setting('role')='none' and exists(select 1 from pg_catalog.pg_roles where rolname=session_user and rolsuper and rolcanlogin)`).Scan(&anchorRole, &anchorDatabase, &direct) != nil || !direct || anchorRole != bootstrap.Config().ConnConfig.User || anchorDatabase != bootstrap.Config().ConnConfig.Database {
		return errSourceRestore
	}
	sessions := make([]sourceRestoreWitnessSession, 0, len(participants))
	defer func() {
		for _, session := range sessions {
			_ = session.tx.Rollback(context.Background())
		}
	}()
	for _, participant := range participants {
		if participant.pool == nil || participant.pool == bootstrap {
			return errSourceRestore
		}
		for _, previous := range participants[:len(sessions)] {
			if previous.pool == participant.pool {
				return errSourceRestore
			}
		}
		tx, err := participant.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			return errSourceRestore
		}
		sessions = append(sessions, sourceRestoreWitnessSession{tx: tx, purpose: participant.purpose})
		session := &sessions[len(sessions)-1]
		if tx.QueryRow(ctx, `select pg_catalog.set_config('application_name',pg_catalog.gen_random_uuid()::text,true),pg_catalog.pg_backend_pid(),session_user::text,current_database(),session_user=current_user and current_setting('role')='none'`).Scan(&session.marker, &session.pid, &session.role, &session.database, &direct) != nil || !direct || session.role != participant.pool.Config().ConnConfig.User || session.database != participant.pool.Config().ConnConfig.Database || session.database != anchorDatabase {
			return errSourceRestore
		}
	}
	for _, session := range sessions {
		var marker, role, database string
		if anchor.QueryRow(ctx, `select application_name,usename,datname from pg_catalog.pg_stat_activity where pid=$1`, session.pid).Scan(&marker, &role, &database) != nil || marker != session.marker || role != session.role || database != session.database {
			return errSourceRestore
		}
		if session.purpose != "" {
			var bound bool
			if anchor.QueryRow(ctx, `select exists(select 1 from public.source_authority_principals where principal=$1::name and purpose=$2 and recovery_id is null)`, session.role, session.purpose).Scan(&bound) != nil || !bound {
				return errSourceRestore
			}
		}
	}
	for _, session := range sessions {
		if session.tx.Commit(ctx) != nil {
			return errSourceRestore
		}
	}
	return nil
}

func sourceRestoreSameW2(ctx context.Context, bootstrap, reader, provisioner *pgxpool.Pool) error {
	return sourceRestoreSameW2Sessions(ctx, bootstrap,
		sourceRestoreWitnessParticipant{pool: reader, purpose: "reader"},
		sourceRestoreWitnessParticipant{pool: provisioner, purpose: "provisioner"})
}

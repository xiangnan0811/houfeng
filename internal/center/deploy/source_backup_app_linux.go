//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/recordauthority"
)

// sourceBackupObserveClosed is a backup-only read of the original signed C84
// predecessor after its admission has closed. The C84 anchor is immutable and
// records its original active admission; no runtime admission rule is changed.
func sourceBackupObserveClosed(ctx context.Context, input SourceActivationInput, evidence SourceActivationEvidence, app *pgxpool.Pool) (SourceActivationObservation, error) {
	if app == nil {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	tx, err := app.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	defer tx.Rollback(context.Background())
	observation, err := sourceActivationObserveTx(ctx, tx, input, evidence, nil, nil, true)
	if err != nil || observation.Opened || tx.Commit(ctx) != nil {
		return SourceActivationObservation{}, errComposeOfflineFence
	}
	return observation, nil
}

// sourceBackupCloseApplication closes the exact signed predecessor atomically
// while the source guard remains held. On replay only an independently observed
// exact closed predecessor is accepted; an ambiguous commit is never retried.
func sourceBackupCloseApplication(ctx context.Context, evidence SourceActivationEvidence, app, owner *pgxpool.Pool) error {
	if ctx == nil || app == nil || owner == nil || sourceLaunchCheckOwner(ctx, app, owner) != nil {
		return errComposeOfflineFence
	}
	input := SourceActivationInput{}
	var comparison sourceActivationComparison
	var verified recordauthority.VerifiedComposeState
	cfg, err := LoadSourceMaintenanceConfig(evidence.Request.ControlConfigPath)
	if err != nil || cfg.GuardIdentity != evidence.GuardIdentity {
		return errComposeOfflineFence
	}
	current, err := readSourceActivationEvidenceLocked(evidence.Request, cfg, evidence.AppIdentity, evidence.DeploymentID, evidence.ImageID, &verified)
	if err != nil {
		return errComposeOfflineFence
	}
	current.RequestSHA256 = evidence.RequestSHA256
	currentJSON, e1 := json.Marshal(current)
	evidenceJSON, e2 := json.Marshal(evidence)
	if e1 != nil || e2 != nil || !bytes.Equal(currentJSON, evidenceJSON) {
		return errComposeOfflineFence
	}
	before, err := observeSourceActivation(ctx, input, evidence, app, &verified, &comparison)
	if err != nil {
		if _, closedErr := sourceBackupObserveClosed(ctx, input, evidence, app); closedErr == nil {
			return nil
		}
		return errComposeOfflineFence
	}
	if comparison == nil {
		return errComposeOfflineFence
	}
	tx, err := owner.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return errComposeOfflineFence
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, `set local synchronous_commit = 'local'`); err != nil {
		return errComposeOfflineFence
	}
	for _, query := range []string{
		`lock table public.source_authority_admission in share row exclusive mode`,
		`select singleton from public.source_authority_admission where singleton for update`,
		`lock table record_platform_internal.record_birth_lineage in share mode`,
		`select singleton from record_platform_internal.record_birth_launch_state where singleton for update`,
		`select singleton from public.app_acl_manifest_head where singleton for share`,
		`select project_id from public.deployment_contract_state where project_id='default' for share`,
		`lock table public.deployment_membership in share mode`,
		`select instance_id from public.deployment_membership where instance_id in ('compose-center','compose-processor') order by instance_id for update`,
	} {
		if _, err := tx.Exec(ctx, query); err != nil {
			return errComposeOfflineFence
		}
	}
	observed, err := comparison(ctx, tx)
	if err != nil || observed.Opened != before.Opened || observed.ManifestSHA256 != before.ManifestSHA256 {
		return errComposeOfflineFence
	}
	if observed.Opened {
		if _, err := tx.Exec(ctx, `select record_platform_internal.record_birth_launch_close($1::bigint)`, evidence.Revision); err != nil {
			return errComposeOfflineFence
		}
	}
	result, err := tx.Exec(ctx, `update public.source_authority_admission set mode='closed' where singleton and deployment_id=$1 and generation=1 and mode='active' and recovery_id is null`, evidence.DeploymentID)
	if err != nil || result.RowsAffected() != 1 || tx.Commit(ctx) != nil {
		return errComposeOfflineFence
	}
	_, err = sourceBackupObserveClosed(ctx, input, evidence, app)
	return err
}

// sourceBackupDrain removes every other client, across all databases. Prepared
// transactions cannot be attributed to a stopped process and block capture.
func sourceBackupDrain(ctx context.Context, conn *pgxpool.Conn) error {
	if conn == nil {
		return errComposeOfflineFence
	}
	var otherDatabases, prepared int64
	if conn.QueryRow(ctx, `select count(*) from pg_catalog.pg_database where datname not in ('houfeng','postgres','template0','template1')`).Scan(&otherDatabases) != nil || otherDatabases != 0 || conn.QueryRow(ctx, `select count(*) from pg_catalog.pg_prepared_xacts`).Scan(&prepared) != nil || prepared != 0 {
		return errComposeOfflineFence
	}
	var terminated bool
	if conn.QueryRow(ctx, `select coalesce(bool_and(pg_catalog.pg_terminate_backend(pid,5000)),true) from pg_catalog.pg_stat_activity where backend_type='client backend' and pid<>pg_catalog.pg_backend_pid()`).Scan(&terminated) != nil || !terminated {
		return errComposeOfflineFence
	}
	var remaining int64
	if conn.QueryRow(ctx, `select count(*) from pg_catalog.pg_stat_activity where backend_type='client backend' and pid<>pg_catalog.pg_backend_pid()`).Scan(&remaining) != nil || remaining != 0 || conn.QueryRow(ctx, `select count(*) from pg_catalog.pg_prepared_xacts`).Scan(&prepared) != nil || prepared != 0 {
		return errComposeOfflineFence
	}
	return nil
}

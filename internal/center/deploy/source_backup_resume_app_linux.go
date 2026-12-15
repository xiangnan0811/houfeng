//go:build linux

package deploy

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// sourceBackupResumeApplication permits a temporary backup to restore only the
// original C84 admission and launch revision while the same source guard and
// isolated network remain held. Final transfers never call this function.
func sourceBackupResumeApplication(ctx context.Context, evidence SourceActivationEvidence, app, owner *pgxpool.Pool, wasOpened bool) error {
	if ctx == nil || app == nil || owner == nil || sourceLaunchCheckOwner(ctx, app, owner) != nil {
		return errComposeOfflineFence
	}
	if active, err := ObserveSourceActivation(ctx, SourceActivationInput{}, evidence, app); err == nil {
		if active.Opened != wasOpened {
			return errComposeOfflineFence
		}
		return nil
	}
	read, err := app.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return errComposeOfflineFence
	}
	var compare sourceActivationComparison
	before, err := sourceActivationObserveTx(ctx, read, SourceActivationInput{}, evidence, nil, &compare, true)
	if err != nil || before.Opened || read.Commit(ctx) != nil || compare == nil {
		_ = read.Rollback(context.Background())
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
	observed, err := compare(ctx, tx)
	if err != nil || observed.Opened || observed.ManifestSHA256 != before.ManifestSHA256 {
		return errComposeOfflineFence
	}
	result, err := tx.Exec(ctx, `update public.source_authority_admission set mode='active' where singleton and deployment_id=$1 and generation=1 and mode='closed' and recovery_id is null`, evidence.DeploymentID)
	if err != nil || result.RowsAffected() != 1 {
		return errComposeOfflineFence
	}
	if wasOpened {
		if _, err := tx.Exec(ctx, `select record_platform_internal.record_birth_launch_open($1::bigint)`, evidence.Revision); err != nil {
			return errComposeOfflineFence
		}
	}
	if tx.Commit(ctx) != nil {
		return errComposeOfflineFence
	}
	after, err := ObserveSourceActivation(ctx, SourceActivationInput{}, evidence, app)
	if err != nil || after.Opened != wasOpened || after.ManifestSHA256 != before.ManifestSHA256 {
		return errComposeOfflineFence
	}
	return nil
}

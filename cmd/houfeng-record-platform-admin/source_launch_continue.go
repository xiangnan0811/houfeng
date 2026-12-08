package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/deploy"
	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/sourceenrollment"
	"houfeng/internal/center/sourceretirement"
	"houfeng/internal/center/store"
)

// sourceLaunchClientsExcluded observes the existing fence without terminating
// sessions. The optional owner PID is held by this process during the query.
func sourceLaunchClientsExcluded(ctx context.Context, app *pgxpool.Conn, ownerPID uint32) error {
	var otherDatabases, prepared, clients int64
	if app.QueryRow(ctx, `select count(*) from pg_catalog.pg_database
		where datname not in ('houfeng', 'postgres', 'template0', 'template1')`).Scan(&otherDatabases) != nil || otherDatabases != 0 {
		return errSourceComposeEnrollment
	}
	if app.QueryRow(ctx, `select count(*) from pg_catalog.pg_prepared_xacts`).Scan(&prepared) != nil || prepared != 0 {
		return errSourceComposeEnrollment
	}
	if app.QueryRow(ctx, `select count(*) from pg_catalog.pg_stat_activity
		where backend_type = 'client backend' and pid <> pg_catalog.pg_backend_pid() and pid <> $1`, int64(ownerPID)).Scan(&clients) != nil || clients != 0 {
		return errSourceComposeEnrollment
	}
	return nil
}

func continueSourceComposeLaunch(ctx context.Context, request sourceComposeEnrollmentRequest) error {
	return runSourceComposeContinuation(ctx, request, "")
}

func prepareSourceComposeDualAdmission(ctx context.Context, request sourceComposeEnrollmentRequest, targetImageID string) error {
	return runSourceComposeContinuation(ctx, request, targetImageID)
}

func runSourceComposeContinuation(ctx context.Context, request sourceComposeEnrollmentRequest, targetImageID string) error {
	if request.ConfigPath == "" || request.ConfigPath != request.Fence.ControlConfigPath ||
		request.Config.DeploymentID != request.Membership.DeploymentID ||
		request.Membership.InstanceID != "compose-center" || request.Membership.ProjectID != "default" ||
		request.Membership.InstanceKind != "api" || request.Membership.Capability != "records.runtime" {
		return errSourceEnrollmentInput
	}
	expected, err := deploy.LoadSourceMaintenanceConfig(request.ConfigPath)
	if err != nil || expected.Witness != request.Config.Witness.domain() {
		return errSourceComposeEnrollment
	}
	expectedApp := request.Application.domain()
	if expectedApp.DatabaseName != "houfeng" || expectedApp.Epoch != 1 || expectedApp.SystemIdentifier == expected.Witness.SystemIdentifier {
		return errSourceEnrollmentInput
	}
	if _, err := sourceretirement.NewAuthority(&pgxpool.Pool{}, expectedApp); err != nil {
		return errSourceEnrollmentInput
	}
	_, err = store.NewBootstrapDeploymentMembershipAdmissionGate(store.DeploymentMembershipIdentity{
		InstanceID: request.Membership.InstanceID, DeploymentID: recordplatform.DeploymentID(request.Membership.DeploymentID),
		ProjectID: recordplatform.ProjectID(request.Membership.ProjectID), InstanceKind: request.Membership.InstanceKind,
		Capability: request.Membership.Capability,
	})
	config := request.Config.enrollmentConfig()
	if err != nil || !sourceComposeCredentialsValid(config) ||
		config.Roles.CenterRuntime != "houfeng_runtime" || config.Roles.PlatformAdmin != "houfeng_platform_admin" ||
		config.Roles.DeletionWorker != "houfeng_record_deletion_worker" || config.Roles.Migrator != "houfeng_migrator" ||
		config.AuthorityRole != "houfeng_records_authority" {
		return errSourceEnrollmentInput
	}
	configs := make([]*pgxpool.Config, 0, 2)
	for _, name := range []string{sourceAppBootstrapDatabaseURLEnv, sourceWitnessBootstrapDatabaseURLEnv} {
		value, ok := os.LookupEnv(name)
		if !ok || strings.TrimSpace(value) == "" {
			return errSourceEnrollmentInput
		}
		parsed, err := platformmigrate.ParseSourceAuthorityPostgresConfig(strings.TrimSpace(value))
		if err != nil {
			return errSourceEnrollmentInput
		}
		configs = append(configs, parsed)
	}
	if configs[0].ConnConfig.User != "postgres" || configs[0].ConnConfig.Database != "houfeng" {
		return errSourceEnrollmentInput
	}
	fenceRequest := deploy.ComposeOfflineFenceRequest{
		RecoveryID: request.Fence.RecoveryID, Project: request.Fence.Project,
		WorkingDirectory: request.Fence.WorkingDirectory, DatabaseContainerID: request.Fence.DatabaseContainerID,
		ControlConfigPath: request.Fence.ControlConfigPath,
	}
	open := func(ctx context.Context, fence deploy.ComposeOfflineFence, current deploy.SourceMaintenanceConfig) (deploy.SourceLaunchContinuationAccess, error) {
		var access deploy.SourceLaunchContinuationAccess
		if current != expected || current.Witness != config.Witness {
			return access, errSourceComposeEnrollment
		}
		appConfig, err := sourceComposeAppConfig(configs[0], fence.DatabaseAddress)
		if err != nil {
			return access, errSourceComposeEnrollment
		}
		appConfig.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
			tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted, AccessMode: pgx.ReadOnly})
			if err != nil {
				return errSourceComposeEnrollment
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if checkSourceComposeIdentity(ctx, tx, expectedApp) != nil || tx.Commit(ctx) != nil {
				return errSourceComposeEnrollment
			}
			return nil
		}
		app, err := pgxpool.NewWithConfig(ctx, appConfig)
		if err != nil {
			return access, errSourceComposeEnrollment
		}
		pools := []*pgxpool.Pool{app}
		closePools := func() {
			for i := len(pools) - 1; i >= 0; i-- {
				pools[i].Close()
			}
		}
		opened := false
		defer func() {
			if !opened {
				closePools()
			}
		}()
		appConn, err := app.Acquire(ctx)
		if err != nil {
			return access, errSourceComposeEnrollment
		}
		err = sourceLaunchClientsExcluded(ctx, appConn, 0)
		appConn.Release()
		if err != nil {
			return access, errSourceComposeEnrollment
		}
		ownerConfig := appConfig.Copy()
		ownerConfig.ConnConfig.User = config.Roles.Migrator
		ownerConfig.ConnConfig.Password = config.Passwords.Migrator
		ownerConfig.AfterConnect = nil
		owner, err := pgxpool.NewWithConfig(ctx, ownerConfig)
		if err != nil {
			return access, errSourceComposeEnrollment
		}
		pools = append(pools, owner)
		witnessBootstrap, err := pgxpool.NewWithConfig(ctx, configs[1])
		if err != nil {
			return access, errSourceComposeEnrollment
		}
		pools = append(pools, witnessBootstrap)
		readerConfig, err := platformmigrate.ParseSourceAuthorityPostgresConfig(current.ReaderDatabaseURL)
		if err != nil {
			return access, errSourceComposeEnrollment
		}
		witnessReader, err := pgxpool.NewWithConfig(ctx, readerConfig)
		if err != nil {
			return access, errSourceComposeEnrollment
		}
		pools = append(pools, witnessReader)
		checkClients := func(ctx context.Context) error {
			appConn, err := app.Acquire(ctx)
			if err != nil {
				return errSourceComposeEnrollment
			}
			defer appConn.Release()
			ownerConn, err := owner.Acquire(ctx)
			if err != nil {
				return errSourceComposeEnrollment
			}
			defer ownerConn.Release()
			return sourceLaunchClientsExcluded(ctx, appConn, ownerConn.Conn().PgConn().PID())
		}
		access = deploy.SourceLaunchContinuationAccess{
			App: app, Owner: owner, Close: closePools,
			VerifyEnrollment: func(ctx context.Context, sealedApp sourceretirement.DomainIdentity, sealedDeployment string) ([32]byte, error) {
				if sealedApp != expectedApp || sealedDeployment != config.DeploymentID || checkClients(ctx) != nil {
					return [32]byte{}, errSourceComposeEnrollment
				}
				digest, err := sourceenrollment.VerifyCompletedCompose(ctx, app, witnessBootstrap, witnessReader, config, sealedApp)
				if err != nil || checkClients(ctx) != nil {
					return [32]byte{}, errSourceComposeEnrollment
				}
				return digest, nil
			},
			VerifyCompletedEnrollment: func(ctx context.Context, sealedApp sourceretirement.DomainIdentity, sealedDeployment string) ([32]byte, error) {
				if sealedApp != expectedApp || sealedDeployment != config.DeploymentID || checkClients(ctx) != nil {
					return [32]byte{}, errSourceComposeEnrollment
				}
				digest, err := sourceenrollment.VerifyCompletedComposeForDualAdmission(ctx, app, witnessBootstrap, witnessReader, config, sealedApp)
				if err != nil || checkClients(ctx) != nil {
					return [32]byte{}, errSourceComposeEnrollment
				}
				return digest, nil
			},
		}
		opened = true
		return access, nil
	}
	var result deploy.SourceLaunchContinuation
	if targetImageID == "" {
		result, err = deploy.ContinueComposeSourceLaunch(ctx, fenceRequest, open)
	} else {
		result, err = deploy.PrepareComposeSourceDualAdmission(ctx, fenceRequest, targetImageID, open)
	}
	if err != nil {
		return errSourceComposeEnrollment
	}
	if json.NewEncoder(os.Stdout).Encode(result) != nil {
		return errSourceComposeEnrollment
	}
	return nil
}

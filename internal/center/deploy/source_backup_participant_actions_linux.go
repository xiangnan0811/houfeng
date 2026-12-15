//go:build linux

package deploy

import (
	"context"
	"net"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/sourceretirement"
)

func sourceBackupControlAction(ctx context.Context, request SourceBackupRequest, enrollment sourceBackupEnrollment, evidence SourceActivationEvidence, action, address string, opened bool) error {
	if net.ParseIP(address) == nil || (action != "drain" && action != "resume" && action != "resume-refused" && action != "close-refused") || (action == "resume" && request.Purpose != "backup") || ((action == "resume-refused" || action == "close-refused") && request.Purpose != "final_transfer" && request.Purpose != "backup") {
		return errComposeOfflineFence
	}
	app, err := sourceBackupPool(ctx, os.Getenv(sourceBackupAPPURL), address)
	if err != nil {
		return errComposeOfflineFence
	}
	defer app.Close()
	if action == "drain" {
		if _, err := sourceBackupObserveClosed(ctx, SourceActivationInput{}, evidence, app); err != nil {
			return errComposeOfflineFence
		}
		conn, err := app.Acquire(ctx)
		if err != nil {
			return errComposeOfflineFence
		}
		defer conn.Release()
		return sourceBackupDrain(ctx, conn)
	}
	cfg, err := LoadSourceMaintenanceConfig(request.Fence.ControlConfigPath)
	if err != nil || cfg.GuardIdentity != evidence.GuardIdentity || cfg.Witness != evidence.WitnessIdentity {
		return errComposeOfflineFence
	}
	readerPool, state, err := sourceWitness(ctx, cfg.Witness, cfg.ReaderDatabaseURL)
	if err != nil {
		return errComposeOfflineFence
	}
	defer readerPool.Close()
	reader, err := sourceretirement.NewAuthority(readerPool, cfg.Witness)
	if err != nil || state.Mode != "active" || state.Generation != 1 || !state.HandoffCompleted || sourceBackupEnrollmentActivation(ctx, reader, evidence) != nil {
		return errComposeOfflineFence
	}
	ownerConfig, err := platformmigrate.ParseSourceAuthorityPostgresConfig(strings.TrimSpace(os.Getenv(sourceBackupAPPURL)))
	if err != nil {
		return errComposeOfflineFence
	}
	ownerConfig.ConnConfig.Host, ownerConfig.ConnConfig.Port = address, 5432
	for _, fallback := range ownerConfig.ConnConfig.Fallbacks {
		fallback.Host, fallback.Port = address, 5432
	}
	ownerConfig.ConnConfig.User, ownerConfig.ConnConfig.Password = enrollment.Config.Roles.Migrator, enrollment.Config.Passwords.Migrator
	ownerConfig.MaxConns, ownerConfig.MinConns = 1, 0
	owner, err := pgxpool.NewWithConfig(ctx, ownerConfig)
	if err != nil {
		return errComposeOfflineFence
	}
	defer owner.Close()
	if action == "close-refused" {
		if sourceBackupCloseApplication(ctx, evidence, app, owner) != nil {
			return errComposeOfflineFence
		}
		owner.Close()
		conn, err := app.Acquire(ctx)
		if err != nil {
			return errComposeOfflineFence
		}
		defer conn.Release()
		return sourceBackupDrain(ctx, conn)
	}
	return sourceBackupResumeApplication(ctx, evidence, app, owner, opened)
}

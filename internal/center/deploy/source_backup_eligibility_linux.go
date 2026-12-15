//go:build linux

package deploy

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/sourceretirement"
	"houfeng/internal/center/store/migrate"
)

// This read-only preflight uses the same namespace tuple and predicate as the
// exported snapshot. The later fenced snapshot remains authoritative.
func sourceBackupLiveEligibility(ctx context.Context, app *pgxpool.Pool, identity sourceretirement.DomainIdentity, purpose string) error {
	if ctx == nil || app == nil {
		return errComposeOfflineFence
	}
	tx, err := app.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return errComposeOfflineFence
	}
	defer tx.Rollback(context.Background())
	if ledgerAppIdentity(ctx, tx, RecordLedgerApplicationIdentity{ID: identity.ID, SystemIdentifier: identity.SystemIdentifier, DatabaseName: identity.DatabaseName, DatabaseOID: identity.DatabaseOID, Epoch: identity.Epoch}) != nil {
		return errComposeOfflineFence
	}
	eligibility := sourceBackupOriginEligibility(ctx, tx, [32]byte{})
	if eligibility == nil && purpose == "final_transfer" {
		namespace, err := composeRestoreLoadNamespace(ctx, tx, composeNamespaceRoot)
		if err != nil {
			return errComposeOfflineFence
		}
		eligibility = sourceBackupFinalGCCheck(ctx, tx, namespace.NamespaceID, namespace.IncarnationID)
	}
	if eligibility != nil && !errors.Is(eligibility, ErrSourceBackupEligibilityBlocked) {
		return errComposeOfflineFence
	}
	if tx.Commit(ctx) != nil {
		return errComposeOfflineFence
	}
	return eligibility
}

func sourceBackupOriginEligibility(ctx context.Context, tx pgx.Tx, predecessorManifest [32]byte) error {
	if _, err := migrate.VerifySourceRecoveryOriginInTransaction(ctx, tx, predecessorManifest); err != nil {
		return ErrSourceBackupEligibilityBlocked
	}
	return nil
}

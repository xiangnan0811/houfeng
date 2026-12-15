package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"houfeng/db/migrations"
)

// VerifySourceRecoveryC85InTransaction verifies the exact C84-to-C85 manifest,
// ledger and catalog, including journaled LOGIN/CONNECT fencing. It is a
// catalog observation, not proof that a particular recovery anchor is active.
// The caller owns the read-only repeatable-read transaction and must discard
// the observation if commit fails.
func VerifySourceRecoveryC85InTransaction(ctx context.Context, tx pgx.Tx, expectedC84, expectedC85 [32]byte, states []AppACLMaintenanceRoleState) (AppACLMaintenanceSnapshot, error) {
	if ctx == nil || tx == nil || expectedC84 == ([32]byte{}) || expectedC85 == ([32]byte{}) {
		return AppACLMaintenanceSnapshot{}, fmt.Errorf("source recovery C85 verification requires a transaction and both manifest digests")
	}
	var isolation, access string
	if err := tx.QueryRow(ctx, `select pg_catalog.current_setting('transaction_isolation'), pg_catalog.current_setting('transaction_read_only')`).Scan(&isolation, &access); err != nil {
		return AppACLMaintenanceSnapshot{}, err
	}
	if isolation != "repeatable read" || access != "on" {
		return AppACLMaintenanceSnapshot{}, fmt.Errorf("source recovery C85 verification requires a read-only repeatable-read transaction")
	}
	predecessor, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		return AppACLMaintenanceSnapshot{}, err
	}
	transitions, err := compileAppACLCurrentTransitions(predecessor, appACLCurrentTransitionDefinitions)
	if err != nil {
		return AppACLMaintenanceSnapshot{}, err
	}
	successor, err := compileProtectedComposeRecoveryContract()
	if err != nil {
		return AppACLMaintenanceSnapshot{}, err
	}
	snapshot, err := readAppACLManifestRuntimeSnapshotInTxV1(ctx, tx)
	if err != nil {
		return AppACLMaintenanceSnapshot{}, err
	}
	latest, contract, err := verifySourceRecoveryManifestShape(snapshot, predecessor, successor, transitions)
	if err != nil {
		return AppACLMaintenanceSnapshot{}, err
	}
	if latest.ManifestDigest != expectedC85 || latest.PreviousManifestDigest != expectedC84 {
		return AppACLMaintenanceSnapshot{}, fmt.Errorf("source recovery C85 manifest does not match the protected predecessor and successor")
	}
	input, err := newAppACLEffectiveCatalogVerifierInput(contract, latest.MigratorCatalogRole)
	if err != nil {
		return AppACLMaintenanceSnapshot{}, err
	}
	catalog, err := readAppACLEffectiveCatalogSnapshotInTx(ctx, tx, input)
	if err != nil {
		return AppACLMaintenanceSnapshot{}, err
	}
	if err := validateAppACLRuntimeAdmissionSnapshotIdentity(snapshot, catalog); err != nil {
		return AppACLMaintenanceSnapshot{}, err
	}
	if err := verifyAppACLMaintenanceCatalog(ctx, tx, catalog, input, states); err != nil {
		return AppACLMaintenanceSnapshot{}, err
	}
	return AppACLMaintenanceSnapshot{Manifest: snapshot, Catalog: catalog}, nil
}

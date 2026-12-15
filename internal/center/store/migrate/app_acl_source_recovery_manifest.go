package migrate

import (
	"bytes"
	"fmt"
)

func sourceRecoveryLedgerPresent(entries []MigrationChecksumEntry) bool {
	for _, entry := range entries {
		if entry.Filename == protectedComposeRecoveryMigration {
			return true
		}
	}
	return false
}

// verifySourceRecoveryManifestShape verifies the C84 history independently of
// the C85 edge. A C85 revision can only append to a supported, exact C84 head;
// it cannot serve as a new genesis or skip an earlier transition.
func verifySourceRecoveryManifestShape(snapshot AppACLManifestRuntimeSnapshotV1, predecessor, successor appACLCurrentSourceContract, transitions []appACLCurrentTransition) (AppACLManifestPersistedV1, appACLEffectiveCatalogContract, error) {
	envelope, err := validateAppACLManifestRuntimeEnvelope(snapshot)
	if err != nil {
		return AppACLManifestPersistedV1{}, appACLEffectiveCatalogContract{}, err
	}
	if len(snapshot.Manifests) < 2 || envelope.Version != AppACLPrivilegeSetV2 {
		return AppACLManifestPersistedV1{}, appACLEffectiveCatalogContract{}, fmt.Errorf("source recovery requires a C84 predecessor and v2 manifest")
	}
	latest := envelope.Latest
	if !bytes.Equal(latest.CanonicalMigrationSet, successor.sources.canonicalSet) {
		return AppACLManifestPersistedV1{}, appACLEffectiveCatalogContract{}, fmt.Errorf("source recovery migration set differs from C85")
	}
	if err := compareAppACLCurrentMigrationEntries(successor.sources.canonicalSet, snapshot.AppliedMigrations, "source recovery migration ledger"); err != nil {
		return AppACLManifestPersistedV1{}, appACLEffectiveCatalogContract{}, err
	}
	contract, err := compileAppACLCurrentCatalogContract(successor, snapshot.DatabaseName, envelope.PrivilegeSet.RoleBindings, latest.MigratorCatalogRole)
	if err != nil {
		return AppACLManifestPersistedV1{}, appACLEffectiveCatalogContract{}, err
	}
	privileges, err := canonicalPrivilegeSetBodyForBindings(contract.RoleBindings, contract.Privileges)
	if err != nil {
		return AppACLManifestPersistedV1{}, appACLEffectiveCatalogContract{}, err
	}
	if !bytes.Equal(latest.CanonicalPrivilegeSet, privileges) {
		return AppACLManifestPersistedV1{}, appACLEffectiveCatalogContract{}, fmt.Errorf("source recovery privilege set differs from C85")
	}
	prior := snapshot.Manifests[len(snapshot.Manifests)-2]
	priorContract, err := compileAppACLCurrentCatalogContract(predecessor, snapshot.DatabaseName, envelope.PrivilegeSet.RoleBindings, latest.MigratorCatalogRole)
	if err != nil {
		return AppACLManifestPersistedV1{}, appACLEffectiveCatalogContract{}, err
	}
	priorPrivileges, err := canonicalPrivilegeSetBodyForBindings(priorContract.RoleBindings, priorContract.Privileges)
	if err != nil {
		return AppACLManifestPersistedV1{}, appACLEffectiveCatalogContract{}, err
	}
	priorApplied := make([]MigrationChecksumEntry, 0, len(snapshot.AppliedMigrations)-1)
	for _, entry := range snapshot.AppliedMigrations {
		if entry.Filename != protectedComposeRecoveryMigration {
			priorApplied = append(priorApplied, entry)
		}
	}
	priorHead := AppACLManifestHeadV1{ManifestRevision: prior.ManifestRevision, ManifestDigest: prior.ManifestDigest}
	shape, err := classifyAppACLCurrentManifestShape(predecessor, transitions, priorApplied, snapshot.Manifests[:len(snapshot.Manifests)-1], &priorHead, priorPrivileges, latest.MigratorCatalogRole, snapshot.DatabaseName, envelope.PrivilegeSet.RoleBindings)
	if err != nil {
		return AppACLManifestPersistedV1{}, appACLEffectiveCatalogContract{}, fmt.Errorf("verify source recovery C84 history: %w", err)
	}
	if shape.kind == appACLCurrentManifestShapePredecessor || latest.PreviousManifestDigest != prior.ManifestDigest {
		return AppACLManifestPersistedV1{}, appACLEffectiveCatalogContract{}, fmt.Errorf("source recovery predecessor is not exact C84")
	}
	return latest, contract, nil
}

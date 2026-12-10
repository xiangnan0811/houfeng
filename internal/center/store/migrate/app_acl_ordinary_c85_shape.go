package migrate

import (
	"bytes"
	"fmt"

	"houfeng/db/migrations"
)

// ordinaryComposeC85Predecessor compares against the independently compiled
// root source, so a similarly numbered source-only overlay cannot be admitted.
func ordinaryComposeC85Predecessor(current appACLCurrentSourceContract) (appACLCurrentSourceContract, appACLCurrentTransition, error) {
	var empty appACLCurrentTransition
	c84, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		return appACLCurrentSourceContract{}, empty, err
	}
	if len(current.sources.names) != len(c84.sources.names)+1 || current.sources.names[len(current.sources.names)-1] != ordinaryComposeC85Migration {
		return appACLCurrentSourceContract{}, empty, fmt.Errorf("ordinary C85 requires the exact C84 source and one suffix")
	}
	prefix, err := appACLCurrentMigrationSubset(current.sources, 0, len(c84.sources.names))
	if err != nil || !bytes.Equal(prefix.canonicalSet, c84.sources.canonicalSet) {
		return appACLCurrentSourceContract{}, empty, fmt.Errorf("ordinary C85 predecessor source differs from exact C84")
	}
	suffix, err := appACLCurrentMigrationSubset(current.sources, len(c84.sources.names), len(current.sources.names))
	if err != nil {
		return appACLCurrentSourceContract{}, empty, err
	}
	return c84, appACLCurrentTransition{profile: appACLCurrentProfileP84, predecessor: c84, successor: suffix}, nil
}

func classifyOrdinaryComposeC85ManifestShape(current appACLCurrentSourceContract, transitions []appACLCurrentTransition, applied []MigrationChecksumEntry, manifests []AppACLManifestPersistedV1, head *AppACLManifestHeadV1, compiledPrivileges []byte, migratorRole, databaseName string, roleBindings []AppACLRoleBinding) (appACLCurrentManifestShape, error) {
	c84, edge, err := ordinaryComposeC85Predecessor(current)
	if err != nil {
		return appACLCurrentManifestShape{}, err
	}
	if head == nil {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C85 manifest head is null")
	}
	if err := ValidateAppACLManifestChainV1(manifests, *head); err != nil {
		return appACLCurrentManifestShape{}, fmt.Errorf("validate ordinary C85 manifest chain: %w", err)
	}
	latest := manifests[len(manifests)-1]
	if latest.MigratorCatalogRole != migratorRole || !bytes.Equal(latest.CanonicalPrivilegeSet, compiledPrivileges) {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C85 manifest roles or privileges differ")
	}
	currentEndpoint := bytes.Equal(latest.CanonicalMigrationSet, current.sources.canonicalSet)
	if currentEndpoint {
		if err := compareAppACLCurrentMigrationEntries(current.sources.canonicalSet, applied, "ordinary C85 migration ledger"); err != nil {
			return appACLCurrentManifestShape{}, err
		}
		if len(manifests) == 1 {
			return appACLCurrentManifestShape{kind: appACLCurrentManifestShapeGenesis, latest: latest}, nil
		}
		// The full ledger has already been checked; validate the historical C84
		// manifest chain with exactly its independently compiled ledger prefix.
		prefixApplied := make([]MigrationChecksumEntry, 0, len(applied)-1)
		for _, entry := range applied {
			if entry.Filename != ordinaryComposeC85Migration {
				prefixApplied = append(prefixApplied, entry)
			}
		}
		previous := manifests[len(manifests)-2]
		previousHead := AppACLManifestHeadV1{ManifestRevision: previous.ManifestRevision, ManifestDigest: previous.ManifestDigest}
		prior, err := classifyAppACLCurrentManifestShape(c84, transitions, prefixApplied, manifests[:len(manifests)-1], &previousHead, compiledPrivileges, migratorRole, databaseName, roleBindings)
		if err != nil || prior.kind == appACLCurrentManifestShapePredecessor {
			return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C85 requires an exact C84 predecessor history")
		}
		return appACLCurrentManifestShape{kind: appACLCurrentManifestShapeSuccessor, latest: latest, transition: &edge}, nil
	}
	prior, err := classifyAppACLCurrentManifestShape(c84, transitions, applied, manifests, head, compiledPrivileges, migratorRole, databaseName, roleBindings)
	if err != nil || prior.kind == appACLCurrentManifestShapePredecessor {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("ordinary C85 requires the exact C84 predecessor")
	}
	return appACLCurrentManifestShape{kind: appACLCurrentManifestShapePredecessor, latest: latest, transition: &edge}, nil
}

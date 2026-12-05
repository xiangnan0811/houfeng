package migrate

import (
	"bytes"
	"fmt"
)

type appACLCurrentManifestShapeKind uint8

const (
	appACLCurrentManifestShapeGenesis appACLCurrentManifestShapeKind = iota + 1
	appACLCurrentManifestShapePredecessor
	appACLCurrentManifestShapeSuccessor
)

type appACLCurrentManifestShape struct {
	kind       appACLCurrentManifestShapeKind
	latest     AppACLManifestPersistedV1
	transition *appACLCurrentTransition
}

func classifyAppACLCurrentManifestShape(
	current appACLCurrentSourceContract,
	transitions []appACLCurrentTransition,
	applied []MigrationChecksumEntry,
	manifests []AppACLManifestPersistedV1,
	head *AppACLManifestHeadV1,
	compiledPrivileges []byte,
	migratorRole string,
	databaseName string,
	roleBindings []AppACLRoleBinding,
) (appACLCurrentManifestShape, error) {
	if head == nil {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("APP manifest head is null")
	}
	if err := ValidateAppACLManifestChainV1(manifests, *head); err != nil {
		return appACLCurrentManifestShape{}, fmt.Errorf("validate current app ACL manifest chain: %w", err)
	}
	latest := manifests[len(manifests)-1]
	if latest.MigratorCatalogRole != migratorRole {
		return appACLCurrentManifestShape{}, fmt.Errorf("current app ACL manifest migrator role does not match resolved role")
	}
	if len(transitions) == 0 && len(manifests) == 1 && bytes.Equal(latest.CanonicalMigrationSet, current.sources.canonicalSet) {
		if !bytes.Equal(latest.CanonicalPrivilegeSet, compiledPrivileges) {
			return appACLCurrentManifestShape{}, fmt.Errorf("current app ACL manifest privilege set does not match current compiler output")
		}
		if err := compareAppACLCurrentMigrationEntries(current.sources.canonicalSet, applied, "applied migration ledger"); err != nil {
			return appACLCurrentManifestShape{}, err
		}
		return appACLCurrentManifestShape{kind: appACLCurrentManifestShapeGenesis, latest: latest}, nil
	}
	if len(transitions) != 20 ||
		transitions[0].profile != appACLCurrentProfileP62 ||
		transitions[1].profile != appACLCurrentProfileP64 ||
		transitions[2].profile != appACLCurrentProfileP63 ||
		transitions[3].profile != appACLCurrentProfileP66 ||
		transitions[4].profile != appACLCurrentProfileP67 ||
		transitions[5].profile != appACLCurrentProfileP68 ||
		transitions[6].profile != appACLCurrentProfileP69 ||
		transitions[7].profile != appACLCurrentProfileP70 ||
		transitions[8].profile != appACLCurrentProfileP71 ||
		transitions[9].profile != appACLCurrentProfileP72 ||
		transitions[10].profile != appACLCurrentProfileP73 ||
		transitions[11].profile != appACLCurrentProfileP74 ||
		transitions[12].profile != appACLCurrentProfileP75 ||
		transitions[13].profile != appACLCurrentProfileP76 ||
		transitions[14].profile != appACLCurrentProfileP77 ||
		transitions[15].profile != appACLCurrentProfileP78 ||
		transitions[16].profile != appACLCurrentProfileP79 ||
		transitions[17].profile != appACLCurrentProfileP80 ||
		transitions[18].profile != appACLCurrentProfileP81 ||
		transitions[19].profile != appACLCurrentProfileP82 {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("APP transition registry is not the exact P62 through P82 profile set")
	}
	for _, manifest := range manifests[:len(manifests)-1] {
		if manifest.MigratorCatalogRole != migratorRole {
			return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("registered APP manifest chain changes migrator role")
		}
	}

	isCurrent := bytes.Equal(latest.CanonicalMigrationSet, current.sources.canonicalSet)
	var profileBuffer [20]appACLCurrentProfileID
	var predecessorProfiles []appACLCurrentProfileID
	var predecessorTransition *appACLCurrentTransition
	predecessorManifests := manifests
	if isCurrent {
		predecessorManifests = manifests[:len(manifests)-1]
	}
	if len(predecessorManifests) > 0 {
		if len(predecessorManifests) > len(profileBuffer) {
			return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError(
				"APP manifest and migration ledger do not match a registered current shape",
			)
		}
		predecessorProfiles = profileBuffer[:len(predecessorManifests)]
		for index, manifest := range predecessorManifests {
			for transitionIndex := range transitions {
				transition := &transitions[transitionIndex]
				if bytes.Equal(manifest.CanonicalMigrationSet, transition.predecessor.sources.canonicalSet) {
					predecessorProfiles[index] = transition.profile
					break
				}
			}
		}
		if !appACLCurrentProfileChainAccepted(predecessorProfiles) {
			return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError(
				"APP manifest and migration ledger do not match a registered current shape",
			)
		}
		predecessorTransition = appACLCurrentTransitionForProfile(transitions, predecessorProfiles[len(predecessorProfiles)-1])
	}

	fixedBindings := databaseName == appACLCurrentTransitionDatabase &&
		migratorRole == appACLCurrentTransitionMigrator &&
		(equalAppACLRoleBindings(roleBindings, appACLCurrentTransitionBindings) ||
			equalAppACLRoleBindings(roleBindings, appACLCurrentTransitionBindingsV2))
	for index, profile := range predecessorProfiles {
		transition := appACLCurrentTransitionForProfile(transitions, profile)
		// Transition compilation already proves these immutable bytes against
		// the independent predecessor golden. Recompile only when rebinding
		// database/role identities, not for every manifest in every history.
		expectedPrivileges := transition.predecessorPrivilegeBody
		if !fixedBindings {
			var err error
			expectedPrivileges, err = appACLCurrentTransitionPrivilegeBodyFor(
				transition.predecessor,
				databaseName,
				roleBindings,
				migratorRole,
			)
			if err != nil {
				return appACLCurrentManifestShape{}, fmt.Errorf("compile registered APP predecessor profile %d privileges: %w", profile, err)
			}
		}
		manifest := manifests[index]
		if !bytes.Equal(manifest.CanonicalPrivilegeSet, expectedPrivileges) {
			return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError(
				"registered APP predecessor privilege or role binding drifted",
			)
		}
		if profile == appACLCurrentProfileP62 && manifest.ManifestDigest != appACLCurrentV0794ManifestDigestGolden {
			return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError(
				"registered P62 APP manifest does not match the released manifest golden",
			)
		}
	}

	if isCurrent {
		if !bytes.Equal(latest.CanonicalPrivilegeSet, compiledPrivileges) {
			return appACLCurrentManifestShape{}, fmt.Errorf("current app ACL manifest privilege set does not match current compiler output")
		}
		if err := compareAppACLCurrentMigrationEntries(current.sources.canonicalSet, applied, "applied migration ledger"); err != nil {
			return appACLCurrentManifestShape{}, err
		}
		if len(predecessorProfiles) == 0 {
			return appACLCurrentManifestShape{kind: appACLCurrentManifestShapeGenesis, latest: latest}, nil
		}
		return appACLCurrentManifestShape{
			kind:       appACLCurrentManifestShapeSuccessor,
			latest:     latest,
			transition: predecessorTransition,
		}, nil
	}

	if !bytes.Equal(latest.CanonicalMigrationSet, predecessorTransition.predecessor.sources.canonicalSet) {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError(
			"registered APP predecessor does not match its exact source profile",
		)
	}
	if err := compareAppACLCurrentMigrationEntries(
		predecessorTransition.predecessor.sources.canonicalSet,
		applied,
		"registered predecessor migration ledger",
	); err != nil {
		return appACLCurrentManifestShape{}, err
	}
	return appACLCurrentManifestShape{
		kind:       appACLCurrentManifestShapePredecessor,
		latest:     latest,
		transition: predecessorTransition,
	}, nil
}

// The registry has 20 ordered profiles. Strict ordering makes each subset's
// bitmask an exact representation of its sequence, including its length.
func appACLCurrentProfileChainMask(profiles []appACLCurrentProfileID) (uint32, bool) {
	var mask uint32
	var previous appACLCurrentProfileID
	for _, profile := range profiles {
		if profile <= previous || profile > appACLCurrentProfileP82 {
			return 0, false
		}
		mask |= 1 << (profile - 1)
		previous = profile
	}
	return mask, mask != 0
}

// This compact index is derived from the authoritative registered chains, not
// a separate description of which histories are accepted.
var appACLCurrentAcceptedProfileChainBits = func() [1 << 14]uint64 {
	var bits [1 << 14]uint64
	for _, chain := range appACLCurrentAcceptedPredecessorProfileChains {
		mask, ok := appACLCurrentProfileChainMask(chain)
		if !ok {
			panic("registered APP predecessor profile chain is not strictly ordered")
		}
		bits[mask>>6] |= uint64(1) << (mask & 63)
	}
	return bits
}()

func appACLCurrentProfileChainAccepted(profiles []appACLCurrentProfileID) bool {
	mask, ok := appACLCurrentProfileChainMask(profiles)
	return ok && appACLCurrentAcceptedProfileChainBits[mask>>6]&(uint64(1)<<(mask&63)) != 0
}

func appACLCurrentTransitionForProfile(
	transitions []appACLCurrentTransition,
	profile appACLCurrentProfileID,
) *appACLCurrentTransition {
	for index := range transitions {
		if transitions[index].profile == profile {
			return &transitions[index]
		}
	}
	return nil
}

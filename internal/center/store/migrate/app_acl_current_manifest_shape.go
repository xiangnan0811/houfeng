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
	if len(current.sources.names) > 0 && current.sources.names[len(current.sources.names)-1] == sourceRecoveryMigration {
		return classifySourceRecoveryManifestShape(current, transitions, applied, manifests, head, compiledPrivileges, migratorRole, databaseName, roleBindings)
	}
	if isOrdinaryComposeC92(current) {
		return classifyOrdinaryComposeC92ManifestShape(current, transitions, applied, manifests, head, migratorRole, databaseName, roleBindings)
	}
	if isOrdinaryComposeC91(current) {
		return classifyOrdinaryComposeC91ManifestShape(current, transitions, applied, manifests, head, migratorRole, databaseName, roleBindings)
	}
	if isOrdinaryComposeC90(current) {
		return classifyOrdinaryComposeC90ManifestShape(current, transitions, applied, manifests, head, migratorRole, databaseName, roleBindings)
	}
	if isOrdinaryComposeC89(current) {
		return classifyOrdinaryComposeC89ManifestShape(current, transitions, applied, manifests, head, migratorRole, databaseName, roleBindings)
	}
	if isOrdinaryComposeC88(current) {
		return classifyOrdinaryComposeC88ManifestShape(current, transitions, applied, manifests, head, migratorRole, databaseName, roleBindings)
	}
	if isOrdinaryComposeC87(current) {
		return classifyOrdinaryComposeC87ManifestShape(current, transitions, applied, manifests, head, migratorRole, databaseName, roleBindings)
	}
	if len(current.sources.names) > 0 && current.sources.names[len(current.sources.names)-1] == ordinaryComposeC85Migration {
		return classifyOrdinaryComposeC85ManifestShape(current, transitions, applied, manifests, head, compiledPrivileges, migratorRole, databaseName, roleBindings)
	}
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
	// Profile IDs encode the compiler's registered order, including P64 before
	// P63. C83 is the only historical target with the shorter registry.
	var expectedProfileCount int
	switch {
	case bytes.Equal(current.sources.canonicalSet, appACLCurrentC83MigrationGolden):
		expectedProfileCount = int(appACLCurrentProfileP82)
	case len(current.sources.names) > 0 && current.sources.names[len(current.sources.names)-1] == composeSourceMembershipMigration:
		expectedProfileCount = int(appACLCurrentProfileP83)
	default:
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("APP transition registry has an unsupported current migration head")
	}
	if len(transitions) != expectedProfileCount {
		return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("APP transition registry is not the exact registered profile set")
	}
	for index, transition := range transitions {
		if transition.profile != appACLCurrentProfileP62+appACLCurrentProfileID(index) {
			return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("APP transition registry is not the exact registered profile set")
		}
	}
	for _, manifest := range manifests[:len(manifests)-1] {
		if manifest.MigratorCatalogRole != migratorRole {
			return appACLCurrentManifestShape{}, appACLDevelopmentDatabaseRebuildError("registered APP manifest chain changes migrator role")
		}
	}

	isCurrent := bytes.Equal(latest.CanonicalMigrationSet, current.sources.canonicalSet)
	var profileBuffer [appACLCurrentProfileP83]appACLCurrentProfileID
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

// The registry has 21 ordered profiles. Strict ordering makes each subset's
// bitmask an exact representation of its sequence, including its length.
func appACLCurrentProfileChainMask(profiles []appACLCurrentProfileID) (uint32, bool) {
	var mask uint32
	var previous appACLCurrentProfileID
	for _, profile := range profiles {
		if profile <= previous || profile > appACLCurrentProfileP83 {
			return 0, false
		}
		mask |= 1 << (profile - 1)
		previous = profile
	}
	return mask, mask != 0
}

// This compact index is derived from the authoritative registered chains, not
// a separate description of which histories are accepted.
var appACLCurrentAcceptedProfileChainBits = func() [1 << 15]uint64 {
	var bits [1 << 15]uint64
	for _, chain := range appACLCurrentAcceptedPredecessorProfileChains {
		mask, ok := appACLCurrentProfileChainMask(chain)
		if !ok {
			panic("registered APP predecessor profile chain is not strictly ordered")
		}
		bits[mask>>6] |= uint64(1) << (mask & 63)
		withP83 := mask | (uint32(1) << (appACLCurrentProfileP83 - 1))
		bits[withP83>>6] |= uint64(1) << (withP83 & 63)
	}
	p83 := uint32(1) << (appACLCurrentProfileP83 - 1)
	bits[p83>>6] |= uint64(1) << (p83 & 63)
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

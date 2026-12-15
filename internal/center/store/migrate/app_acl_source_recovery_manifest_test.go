package migrate

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"houfeng/db/migrations"
)

func TestSourceRecoveryManifestRequiresExactC84Edge(t *testing.T) {
	c84, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		t.Fatal(err)
	}
	transitions, err := compileAppACLCurrentTransitions(c84, appACLCurrentTransitionDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	c85, err := compileProtectedComposeRecoveryContract()
	if err != nil {
		t.Fatal(err)
	}
	priorPrivileges, err := appACLCurrentTransitionPrivilegeBodyFor(c84, appACLCurrentTransitionDatabase, appACLCurrentTransitionBindingsV2, appACLCurrentTransitionMigrator)
	if err != nil {
		t.Fatal(err)
	}
	nextPrivileges, err := appACLCurrentTransitionPrivilegeBodyFor(c85, appACLCurrentTransitionDatabase, appACLCurrentTransitionBindingsV2, appACLCurrentTransitionMigrator)
	if err != nil {
		t.Fatal(err)
	}
	prior, err := NewAppACLManifestPersistedV1(1, appACLCurrentTransitionMigrator, [32]byte{}, c84.sources.canonicalSet, priorPrivileges)
	if err != nil {
		t.Fatal(err)
	}
	next, err := NewAppACLManifestPersistedV1(2, prior.MigratorCatalogRole, prior.ManifestDigest, c85.sources.canonicalSet, nextPrivileges)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := ParseCanonicalMigrationSetBodyV1(c85.sources.canonicalSet)
	if err != nil {
		t.Fatal(err)
	}
	head := AppACLManifestHeadV1{ManifestRevision: next.ManifestRevision, ManifestDigest: next.ManifestDigest}
	snapshot := AppACLManifestRuntimeSnapshotV1{DatabaseName: appACLCurrentTransitionDatabase, SessionUser: appACLCurrentTransitionMigrator, CurrentUser: appACLCurrentTransitionMigrator, Manifests: []AppACLManifestPersistedV1{prior, next}, Head: &head, AppliedMigrations: applied}
	if _, _, err := verifySourceRecoveryManifestShape(snapshot, c84, c85, transitions); err != nil {
		t.Fatalf("exact C84 to C85 edge rejected: %v", err)
	}
	wrongLedger := snapshot
	wrongLedger.AppliedMigrations = append([]MigrationChecksumEntry(nil), applied...)
	wrongLedger.AppliedMigrations[len(applied)-1].Checksum[0] ^= 1
	for _, index := range []int{len(applied) - 2, len(applied) - 1} {
		changed := snapshot
		changed.AppliedMigrations = append([]MigrationChecksumEntry(nil), applied...)
		changed.AppliedMigrations[index].Checksum[0] ^= 1
		if _, _, err := verifySourceRecoveryManifestShape(changed, c84, c85, transitions); err == nil {
			t.Fatalf("accepted changed checksum for %s", applied[index].Filename)
		}
		missing := snapshot
		missing.AppliedMigrations = append([]MigrationChecksumEntry(nil), applied[:index]...)
		missing.AppliedMigrations = append(missing.AppliedMigrations, applied[index+1:]...)
		if _, _, err := verifySourceRecoveryManifestShape(missing, c84, c85, transitions); err == nil {
			t.Fatalf("accepted missing migration %s", applied[index].Filename)
		}
	}
	for _, compile := range []func() (appACLCurrentSourceContract, error){compileSourceRecoveryContract, compileOrdinaryComposeC85Contract} {
		other, err := compile()
		if err != nil {
			t.Fatal(err)
		}
		otherNext, err := NewAppACLManifestPersistedV1(2, prior.MigratorCatalogRole, prior.ManifestDigest, other.sources.canonicalSet, nextPrivileges)
		if err != nil {
			t.Fatal(err)
		}
		otherApplied, err := ParseCanonicalMigrationSetBodyV1(other.sources.canonicalSet)
		if err != nil {
			t.Fatal(err)
		}
		otherSnapshot := snapshot
		otherSnapshot.Manifests = []AppACLManifestPersistedV1{prior, otherNext}
		otherSnapshot.Head = &AppACLManifestHeadV1{ManifestRevision: otherNext.ManifestRevision, ManifestDigest: otherNext.ManifestDigest}
		otherSnapshot.AppliedMigrations = otherApplied
		if _, _, err := verifySourceRecoveryManifestShape(otherSnapshot, c84, c85, transitions); err == nil {
			t.Fatal("accepted a different successor migration set")
		}
	}
	wrongHead := snapshot
	wrongHead.Head = &AppACLManifestHeadV1{ManifestRevision: head.ManifestRevision, ManifestDigest: prior.ManifestDigest}
	if _, _, err := verifySourceRecoveryManifestShape(wrongHead, c84, c85, transitions); err == nil {
		t.Fatal("accepted a C85 head pointing at C84")
	}
	genesis := snapshot
	genesis.Manifests = []AppACLManifestPersistedV1{next}
	if _, _, err := verifySourceRecoveryManifestShape(genesis, c84, c85, transitions); err == nil {
		t.Fatal("accepted C85 without its C84 predecessor")
	}
	for _, tc := range []struct {
		subject AppACLSubject
		role    string
	}{
		{AppACLSubjectCenterRuntime, "houfeng_runtime"},
		{AppACLSubjectRecordDeletionWorker, "houfeng_record_deletion_worker"},
	} {
		t.Run(string(tc.subject), func(t *testing.T) {
			snapshot.SessionUser, snapshot.CurrentUser = tc.role, tc.role
			tx := &fakeAppACLRuntimeAdmissionTx{}
			catalogChecked := false
			anchorChecked := false
			dependencies := appACLCurrentRuntimeAdmissionDependencies{
				beginTx:      func(context.Context, pgx.TxOptions) (pgx.Tx, error) { return tx, nil },
				readManifest: func(context.Context, pgx.Tx) (AppACLManifestRuntimeSnapshotV1, error) { return snapshot, nil },
				readCatalog: func(context.Context, pgx.Tx, appACLEffectiveCatalogVerifierInput) (AppACLEffectiveCatalogSnapshotR1, error) {
					return AppACLEffectiveCatalogSnapshotR1{DatabaseName: snapshot.DatabaseName, SessionUser: tc.role, CurrentUser: tc.role}, nil
				},
				verifyCatalog: func(AppACLEffectiveCatalogSnapshotR1, appACLEffectiveCatalogVerifierInput) error {
					catalogChecked = true
					return nil
				},
				transitionDefinitions: cloneAppACLCurrentTransitionDefinitions(appACLCurrentTransitionDefinitions),
				verifyRecoveryAnchor: func(context.Context, pgx.Tx, AppACLManifestPersistedV1) error {
					anchorChecked = true
					if !catalogChecked {
						t.Error("anchor executed before catalog verification")
					}
					return errors.New("closed recovery anchor")
				},
			}
			if err := admitAppACLCurrentWithDependencies(context.Background(), migrations.FS, appACLCurrentMigrationFragments, dependencies, tc.subject); err == nil || !anchorChecked || tx.commitCalls != 0 {
				t.Fatalf("closed recovery admission err=%v anchor=%v commits=%d", err, anchorChecked, tx.commitCalls)
			}
			anchorChecked, catalogChecked = false, false
			dependencies.verifyRecoveryAnchor = func(context.Context, pgx.Tx, AppACLManifestPersistedV1) error {
				anchorChecked = true
				if !catalogChecked {
					t.Error("anchor executed before catalog verification")
				}
				return nil
			}
			if err := admitAppACLCurrentWithDependencies(context.Background(), migrations.FS, appACLCurrentMigrationFragments, dependencies, tc.subject); err != nil || !anchorChecked || tx.commitCalls != 1 {
				t.Fatalf("active recovery admission err=%v anchor=%v commits=%d", err, anchorChecked, tx.commitCalls)
			}
			anchorChecked, catalogChecked = false, false
			if err := admitAppACLCurrentWithDependencies(context.Background(), ordinaryComposeC88MigrationFS{}, ordinaryComposeC88Fragments(), dependencies, tc.subject); err == nil || anchorChecked || catalogChecked {
				t.Fatalf("ordinary C88 admitted protected recovery err=%v catalog=%v anchor=%v", err, catalogChecked, anchorChecked)
			}
			anchorChecked, catalogChecked = false, false
			if err := admitAppACLCurrentWithDependencies(context.Background(), sourceRecoveryMigrationFS{}, sourceRecoveryFragments(), dependencies, tc.subject); err == nil || anchorChecked || catalogChecked {
				t.Fatalf("source cursor admitted protected recovery err=%v catalog=%v anchor=%v", err, catalogChecked, anchorChecked)
			}
			anchorChecked, catalogChecked = false, false
			snapshot.AppliedMigrations = wrongLedger.AppliedMigrations
			if err := admitAppACLCurrentWithDependencies(context.Background(), migrations.FS, appACLCurrentMigrationFragments, dependencies, tc.subject); err == nil || anchorChecked || catalogChecked {
				t.Fatalf("drifted C85 admission err=%v catalog=%v anchor=%v", err, catalogChecked, anchorChecked)
			}
			snapshot.AppliedMigrations = applied
		})
	}
}

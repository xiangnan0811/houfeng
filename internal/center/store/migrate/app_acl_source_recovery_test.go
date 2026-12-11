package migrate

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"houfeng/db/migrations"
)

func TestSourceRecoverySelectorAndHistoricalIdentities(t *testing.T) {
	root, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		t.Fatal(err)
	}
	recovery, err := compileSourceRecoveryContract()
	if err != nil {
		t.Fatal(err)
	}
	ordinary, err := compileOrdinaryComposeC85Contract()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sourceRecoveryRoot(recovery); err != nil {
		t.Fatal(err)
	}
	if _, err := sourceRecoveryRoot(root); err == nil {
		t.Fatal("accepted historical root as recovery overlay")
	}
	if _, err := sourceRecoveryRoot(ordinary); err == nil {
		t.Fatal("accepted ordinary overlay as recovery overlay")
	}
	rootPrivileges, err := appACLCurrentTransitionPrivilegeBody(root)
	if err != nil {
		t.Fatal(err)
	}
	privileges, err := appACLCurrentTransitionPrivilegeBody(recovery)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rootPrivileges, privileges) {
		t.Fatal("recovery overlay changed privileges")
	}
	transitions, err := compileAppACLCurrentTransitions(recovery, appACLCurrentTransitionDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	p80 := appACLCurrentTransitionForProfile(transitions, appACLCurrentProfileP80)
	p79 := appACLCurrentTransitionForProfile(transitions, appACLCurrentProfileP79)
	if p80 == nil || p79 == nil {
		t.Fatal("missing frozen predecessor")
	}
	old := appACLCurrentShapeManifest(t, 1, [32]byte{}, p80.predecessor, p80.predecessorPrivilegeBody)
	next := appACLCurrentShapeManifest(t, 2, old.ManifestDigest, recovery, privileges)
	earlier := appACLCurrentShapeManifest(t, 1, [32]byte{}, p79.predecessor, p79.predecessorPrivilegeBody)
	wrong := appACLCurrentShapeManifest(t, 2, earlier.ManifestDigest, recovery, privileges)
	c84 := appACLCurrentShapeManifest(t, 1, [32]byte{}, root, rootPrivileges)
	genesis := appACLCurrentShapeManifest(t, 1, [32]byte{}, recovery, privileges)
	for _, tc := range []struct {
		name      string
		applied   appACLCurrentSourceContract
		manifests []AppACLManifestPersistedV1
		kind      appACLCurrentManifestShapeKind
	}{
		{"P80", p80.predecessor, []AppACLManifestPersistedV1{old}, appACLCurrentManifestShapePredecessor},
		{"P80 successor retry", recovery, []AppACLManifestPersistedV1{old, next}, appACLCurrentManifestShapeSuccessor},
		{"earlier predecessor", p79.predecessor, []AppACLManifestPersistedV1{earlier}, 0},
		{"earlier successor", recovery, []AppACLManifestPersistedV1{earlier, wrong}, 0},
		{"C84 terminal", root, []AppACLManifestPersistedV1{c84}, 0},
		{"fresh recovery", recovery, []AppACLManifestPersistedV1{genesis}, 0},
		{"missing migration", root, []AppACLManifestPersistedV1{old, next}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shape, err := appACLCurrentClassifyShape(t, recovery, transitions, appACLCurrentShapeApplied(t, tc.applied), tc.manifests, "houfeng", appACLCurrentTransitionBindingsV2, privileges)
			if tc.kind == 0 {
				if err == nil {
					t.Fatal("accepted unregistered source history")
				}
				return
			}
			if err != nil || shape.kind != tc.kind || shape.transition == nil || shape.transition.profile != appACLCurrentProfileP80 || shape.transition.successor.names[len(shape.transition.successor.names)-1] != sourceRecoveryMigration {
				t.Fatalf("source recovery shape = %#v: %v", shape, err)
			}
		})
	}
}

func TestSourceRecoveryReplayBodyExtraction(t *testing.T) {
	sql, err := migrations.SourceRecoveryFS.ReadFile(sourceRecoveryPath)
	if err != nil {
		t.Fatal(err)
	}
	body, err := sourceRecoveryReplayBody(string(sql))
	if err != nil || body == "" {
		t.Fatalf("extract replay body: %v", err)
	}
	changed := strings.Replace(string(sql), body, body+"\n-- body drift\n", 1)
	changedBody, err := sourceRecoveryReplayBody(changed)
	if err != nil || composeMembershipBodyHash(body) == composeMembershipBodyHash(changedBody) {
		t.Fatalf("body drift not detected: %v", err)
	}
	if _, err := sourceRecoveryReplayBody(string(sql) + "\nfunction public.record_deletion_replay_v1("); err == nil {
		t.Fatal("accepted ambiguous replay declaration")
	}
}

func TestPostgresIntegrationSourceRecoveryReplayBodyDrift(t *testing.T) {
	ctx := context.Background()
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	if _, err := ConvergeAppACLCurrent(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	sql, err := migrations.SourceRecoveryFS.ReadFile(sourceRecoveryPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, string(sql)); err != nil {
		t.Fatal(err)
	}
	if err := verifySourceRecoveryReplayBody(ctx, tx); err != nil {
		t.Fatalf("exact replay body rejected: %v", err)
	}
	var definition, body string
	if err := tx.QueryRow(ctx, `select pg_get_functiondef(p.oid), p.prosrc from pg_catalog.pg_proc p where p.oid='public.record_deletion_replay_v1(bytea)'::regprocedure`).Scan(&definition, &body); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(definition, body) {
		t.Fatal("function definition omitted body")
	}
	if _, err := tx.Exec(ctx, strings.Replace(definition, body, body+"\n-- body drift\n", 1)); err != nil {
		t.Fatal(err)
	}
	if err := verifySourceRecoveryReplayBody(ctx, tx); err == nil {
		t.Fatal("accepted drifted replay body")
	}
}

func TestPostgresIntegrationSourceRecoveryP80Convergence(t *testing.T) {
	ctx := context.Background()
	profile := appACLCurrentReleasedPostgresProfile(t, appACLCurrentP80Migration)
	if !bytes.Equal(profile.source.sources.canonicalSet, appACLCurrentC80MigrationGolden) || !bytes.Equal(profile.privilegeGolden, appACLCurrentC80PrivilegeGolden) {
		t.Fatal("P80 fixture differs from independently frozen source or privileges")
	}
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	previous, _, _ := seedAppACLCurrentReleasedGenesis(t, ctx, fixture, db, profile)
	before, err := ReadAppACLMaintenanceSnapshot(ctx, db, nil)
	if err != nil || !before.LegacyC80 {
		t.Fatalf("P80 maintenance snapshot: %v", err)
	}
	successor, err := ConvergeSourceRecoveryAppACLCurrent(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole)
	if err != nil || successor.PreviousManifestDigest != previous.ManifestDigest || !IsSourceRecoveryMigrationSet(successor.CanonicalMigrationSet) {
		t.Fatalf("source recovery convergence: %v", err)
	}
	retry, err := ConvergeSourceRecoveryAppACLCurrent(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole)
	if err != nil || retry.ManifestDigest != successor.ManifestDigest {
		t.Fatalf("source recovery retry: %v", err)
	}
	observed, err := ReadAppACLMaintenanceSnapshot(ctx, db, nil)
	if err != nil || observed.LegacyC80 || observed.Manifest.Head == nil || observed.Manifest.Head.ManifestDigest != successor.ManifestDigest {
		t.Fatalf("source recovery maintenance snapshot: %v", err)
	}
}

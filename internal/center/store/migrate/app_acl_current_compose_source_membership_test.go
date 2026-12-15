package migrate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"houfeng/db/migrations"
	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/sourceretirement"
)

func TestComposeSourceMembershipC83PredecessorAndGeneratedSources(t *testing.T) {
	source, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		t.Fatal(err)
	}
	transitions, err := compileAppACLCurrentTransitions(source, appACLCurrentTransitionDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	p83 := appACLCurrentTransitionForProfile(transitions, appACLCurrentProfileP83)
	if p83 == nil || !bytes.Equal(p83.predecessor.sources.canonicalSet, appACLCurrentC83MigrationGolden) || !bytes.Equal(p83.predecessorPrivilegeBody, appACLCurrentC82PrivilegeGolden) || len(p83.successor.names) != 1 || p83.successor.names[0] != composeSourceMembershipMigration {
		t.Fatal("C83 predecessor or its exact C84 successor differs")
	}
	if _, _, err := composeSourceMembershipReplacementHashes(); err != nil {
		t.Fatal(err)
	}
	c82, err := composeMembershipMigrationText(agentOnlineUpgradeMigration)
	if err != nil {
		t.Fatal(err)
	}
	c84, err := composeMembershipMigrationText(composeSourceMembershipMigration)
	if err != nil {
		t.Fatal(err)
	}
	body, err := composeSourceMembershipProjectorBody(c82, c84)
	if err != nil || !strings.Contains(body, "compose_source_membership_c84") {
		t.Fatalf("compile source projector: %v", err)
	}
	drifted := strings.Replace(c82, "activation alias for $1; rotation alias for $2;", "activation alias for $1;", 1)
	if _, err := composeSourceMembershipProjectorBody(drifted, c84); err == nil {
		t.Fatal("accepted changed predecessor projector")
	}
}

func TestPostgresIntegrationOrdinaryComposeC83ToC84(t *testing.T) {
	ctx := context.Background()
	profile := appACLCurrentReleasedPostgresProfile(t, composeLocalRestoreMigration)
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	previous, _, _ := seedAppACLCurrentReleasedGenesis(t, ctx, fixture, db, profile)
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: fixture.runtimeRole, PlatformAdmin: fixture.adminRole, DeletionWorker: fixture.deletionWorkerRole, Migrator: fixture.migratorRole}
	activation, activationBytes, rotationBytes, _ := composeMembershipFixture(t)
	var oldReceipt []byte
	if err := db.QueryRow(ctx, `select public.record_platform_compose_inventory_upgrade($1::bytea,$2::bytea)`, activationBytes, rotationBytes).Scan(&oldReceipt); err != nil {
		t.Fatal(err)
	}
	center, processor := birthLaunchFixturePair(activation.DeploymentID, activation.ActivationBundleDigest, nil)
	revision := birthLaunchStage(t, ctx, db, fixture.asConvergenceFixture(), birthLaunchEncode(t, center), birthLaunchEncode(t, processor), 0)
	birthLaunchOpen(t, ctx, db, revision)
	birthLaunchClose(t, ctx, db, revision)
	predecessorTx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifySourceRecoveryC84InTransaction(ctx, predecessorTx, previous.ManifestDigest, nil); err == nil {
		t.Fatal("source recovery C84 verification accepted C83")
	}
	if err := predecessorTx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	next, err := ConvergeAppACLCurrent(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole)
	if err != nil || next.PreviousManifestDigest != previous.ManifestDigest {
		t.Fatalf("C84 successor: %v", err)
	}
	wrong := previous.ManifestDigest
	wrong[0] ^= 1
	if _, err := ProjectOrdinaryComposeMembershipV2(ctx, db, roles, activationBytes, rotationBytes, wrong); err == nil {
		t.Fatal("C84 binder accepted a different predecessor")
	}
	for range 2 {
		receipt, err := ProjectOrdinaryComposeMembershipV2(ctx, db, roles, activationBytes, rotationBytes, previous.ManifestDigest)
		if err != nil || !bytes.Equal(receipt, oldReceipt) {
			t.Fatalf("C84 membership replay = %x: %v", receipt, err)
		}
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	snapshot, err := ReadOrdinaryComposeAppACLSnapshotInTransaction(ctx, tx)
	if err != nil || snapshot.LegacyC80 || snapshot.LegacyC81 || snapshot.LegacyC82 || snapshot.LegacyC83 || snapshot.Manifest.Head == nil || snapshot.Manifest.Head.ManifestDigest != next.ManifestDigest {
		t.Fatalf("current C84 snapshot = %#v: %v", snapshot, err)
	}
	verified, err := VerifySourceRecoveryC84InTransaction(ctx, tx, next.ManifestDigest, nil)
	if err != nil || verified.ManifestDigest != next.ManifestDigest {
		t.Fatalf("verify exact source recovery C84 predecessor: %v", err)
	}
	if _, err := VerifySourceRecoveryOriginInTransaction(ctx, tx, [32]byte{}); err == nil {
		t.Fatal("source origin accepted ordinary membership without the source anchor")
	}
	if _, err := VerifySourceRecoveryC84InTransaction(ctx, tx, wrong, nil); err == nil {
		t.Fatal("source recovery C84 verification accepted a different manifest")
	}
}

// The trusted-owner source rows model an admitted source, not a completed W2
// enrollment. The released profile and launch operations are the real APP
// fixtures, including the closed revision-two predecessor used by handoff.
func TestPostgresIntegrationSourceComposeC83ToC84(t *testing.T) {
	for _, lastMigration := range []string{recordDeletionSuccessorMigration, agentOnlineUpgradeMigration, composeLocalRestoreMigration} {
		t.Run(lastMigration, func(t *testing.T) {
			ctx := context.Background()
			profile := appACLCurrentReleasedPostgresProfile(t, lastMigration)
			fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
			db := fixture.openRolePool(t, ctx, fixture.migratorRole)
			previous, _, input := seedAppACLCurrentReleasedGenesis(t, ctx, fixture, db, profile)
			activation := birthLaunchActivateFixture(t, ctx, db, "dp-"+strings.Repeat("a", 64))
			witness := sourceretirement.DomainIdentity{
				ID: "rd-" + strings.Repeat("b", 64), SystemIdentifier: "1", DatabaseOID: 1,
				DatabaseName: "checkpoint_fixture", Epoch: 1,
			}
			if _, err := db.Exec(ctx, `insert into public.source_authority_admission
				(singleton,deployment_id,witness_domain_id,witness_system_identifier,witness_database_oid,witness_database_name,witness_identity_epoch,generation,mode)
				values(true,$1,$2,$3,$4::oid,$5,$6,1,'active')`,
				activation.DeploymentID, witness.ID, witness.SystemIdentifier, witness.DatabaseOID, witness.DatabaseName, witness.Epoch); err != nil {
				t.Fatalf("seed admitted source fixture: %v", err)
			}
			if _, err := db.Exec(ctx, `insert into public.source_application_principals(principal,generation,purpose,credential_commitment)
				values($1,1,'runtime',decode(repeat('11',32),'hex')),
				      ($2,1,'admin',decode(repeat('22',32),'hex')),
				      ($3,1,'worker',decode(repeat('33',32),'hex')),
				      ($4,1,'migrator',decode(repeat('44',32),'hex')),
				      ('houfeng_records_authority',1,'authority',decode(repeat('55',32),'hex'))`,
				fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, fixture.migratorRole); err != nil {
				t.Fatalf("seed admitted source principals: %v", err)
			}
			center, processor := birthLaunchFixturePair(activation.DeploymentID, activation.ActivationBundleDigest, nil)
			center.SourceGeneration, center.Witness = 1, witness
			processor.SourceGeneration, processor.Witness = 1, witness
			first := birthLaunchStage(t, ctx, db, fixture.asConvergenceFixture(), birthLaunchEncode(t, center), birthLaunchEncode(t, processor), 0)
			birthLaunchOpen(t, ctx, db, first)
			birthLaunchClose(t, ctx, db, first)
			center.BinaryDigest = sha256.Sum256([]byte("source predecessor center executable"))
			processor.BinaryDigest = sha256.Sum256([]byte("source predecessor processor executable"))
			centerBytes, processorBytes := birthLaunchEncode(t, center), birthLaunchEncode(t, processor)
			revision := birthLaunchStage(t, ctx, db, fixture.asConvergenceFixture(), centerBytes, processorBytes, first)
			if revision != 2 {
				t.Fatalf("closed source predecessor revision = %d, want 2", revision)
			}
			birthLaunchOpen(t, ctx, db, revision)
			birthLaunchClose(t, ctx, db, revision)

			sourceState := func() string {
				t.Helper()
				var state string
				if err := db.QueryRow(ctx, `select jsonb_build_object(
					'admission',(select to_jsonb(a) from public.source_authority_admission a),
					'principals',(select jsonb_agg(to_jsonb(p) order by p.purpose) from public.source_application_principals p),
					'launch',(select to_jsonb(l) from record_platform_internal.record_birth_launch_state l))::text`).Scan(&state); err != nil {
					t.Fatalf("read source fixture state: %v", err)
				}
				return state
			}
			beforeSource := sourceState()
			before := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, input)
			assertUnchanged := func() {
				t.Helper()
				if !reflect.DeepEqual(before, readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, input)) || sourceState() != beforeSource {
					t.Fatal("rejected source convergence changed durable predecessor state")
				}
				birthLaunchAssertState(t, ctx, db, fixture.asConvergenceFixture(), revision, false, centerBytes, processorBytes)
			}
			if _, err := ConvergeAppACLCurrent(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole); err == nil || !strings.Contains(err.Error(), "source admission requires guarded C84 convergence") {
				t.Fatalf("generic convergence did not refuse admitted source: %v", err)
			}
			assertUnchanged()

			wrong := previous.ManifestDigest
			wrong[0] ^= 1
			if _, err := ConvergeSourceComposeAppACLCurrentC84(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, wrong); err == nil || !strings.Contains(err.Error(), "source C84 convergence requires the exact admitted C83 predecessor") {
				t.Fatalf("source convergence did not refuse different predecessor: %v", err)
			}
			assertUnchanged()
			next, err := ConvergeSourceComposeAppACLCurrentC84(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, previous.ManifestDigest)
			if lastMigration != composeLocalRestoreMigration {
				if err == nil || !strings.Contains(err.Error(), "source C84 convergence requires the exact admitted C83 predecessor") {
					t.Fatalf("source convergence did not refuse non-C83 predecessor: %v", err)
				}
				assertUnchanged()
				return
			}
			if err != nil || next.PreviousManifestDigest != previous.ManifestDigest || next.ManifestRevision != previous.ManifestRevision+1 {
				t.Fatalf("source C83 to C84 convergence = %#v: %v", next, err)
			}
			tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			verified, err := VerifySourceRecoveryC84InTransaction(ctx, tx, next.ManifestDigest, nil)
			if err != nil || verified.ManifestDigest != next.ManifestDigest {
				t.Fatalf("verify source C84 recovery predecessor: %v", err)
			}
			if _, err := VerifySourceRecoveryC84InTransaction(ctx, tx, wrong, nil); err == nil {
				t.Fatal("source C84 recovery verification accepted a different manifest")
			}
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			_, _, currentInput := appACLCurrentPostgresContract(t, fixture.asConvergenceFixture(), migrations.FS, appACLCurrentMigrationFragments)
			after := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, currentInput)
			assertAppACLCurrentLedgerSuffix(t, before.Ledger, after.Ledger, composeSourceMembershipMigration)
			assertAppACLCurrentManifestHistoryPrefix(t, before.Manifest.Manifests, after.Manifest.Manifests)
			if sourceState() != beforeSource {
				t.Fatal("source convergence changed admission, principals, or closed launch")
			}
			birthLaunchAssertState(t, ctx, db, fixture.asConvergenceFixture(), revision, false, centerBytes, processorBytes)
			for _, converge := range []struct {
				name string
				run  func() (AppACLManifestPersistedV1, error)
			}{
				{"guarded replay", func() (AppACLManifestPersistedV1, error) {
					return ConvergeSourceComposeAppACLCurrentC84(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, previous.ManifestDigest)
				}},
				{"generic current verification", func() (AppACLManifestPersistedV1, error) {
					return ConvergeAppACLCurrent(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole)
				}},
			} {
				repeated, err := converge.run()
				if err != nil || repeated.ManifestDigest != next.ManifestDigest || !reflect.DeepEqual(after, readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, currentInput)) || sourceState() != beforeSource {
					t.Fatalf("%s changed current source state: %v", converge.name, err)
				}
			}
		})
	}
}

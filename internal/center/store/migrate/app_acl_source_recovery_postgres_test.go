package migrate

import (
	"bytes"
	"context"
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/sourceretirement"
)

// Exercise the real source C83-to-C84 membership and launch ceremony before
// installing the recovery-only migration with the isolated bootstrap login.
func TestPostgresIntegrationSourceRecoveryC85Successor(t *testing.T) {
	ctx := context.Background()
	profile := appACLCurrentReleasedPostgresProfile(t, composeLocalRestoreMigration)
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	migrator := fixture.openRolePool(t, ctx, fixture.migratorRole)
	previous, _, _ := seedAppACLCurrentReleasedGenesis(t, ctx, fixture, migrator, profile)

	activation, activationBytes, rotationBytes, _ := composeMembershipFixture(t)
	if _, err := migrator.Exec(ctx, `select public.record_platform_cas_contract_activation_projection($1::bytea)`, activationBytes); err != nil {
		t.Fatalf("activate signed C83 fixture: %v", err)
	}
	if _, err := migrator.Exec(ctx, `insert into public.deployment_membership
		(instance_id,deployment_id,project_id,instance_kind,capability,deployment_epoch,fence_contract_version,load_balancer_admitted,queue_admitted,created_at,heartbeat_expires_at)
		values('compose-center',$1,'default','api','records.runtime',1,1,true,false,transaction_timestamp()-interval '2 seconds',transaction_timestamp()-interval '1 second')`, activation.DeploymentID); err != nil {
		t.Fatalf("install expired C83 source member: %v", err)
	}
	witness := sourceretirement.DomainIdentity{
		ID: "rd-" + strings.Repeat("b", 64), SystemIdentifier: "1", DatabaseOID: 1,
		DatabaseName: "checkpoint_fixture", Epoch: 1,
	}
	if _, err := migrator.Exec(ctx, `insert into public.source_authority_admission
		(singleton,deployment_id,witness_domain_id,witness_system_identifier,witness_database_oid,witness_database_name,witness_identity_epoch,generation,mode)
		values(true,$1,$2,$3,$4::oid,$5,$6,1,'active')`,
		activation.DeploymentID, witness.ID, witness.SystemIdentifier, witness.DatabaseOID, witness.DatabaseName, witness.Epoch); err != nil {
		t.Fatalf("install C83 source admission: %v", err)
	}
	if _, err := migrator.Exec(ctx, `insert into public.source_application_principals(principal,generation,purpose,credential_commitment)
		values($1,1,'runtime',decode(repeat('11',32),'hex')),
		      ($2,1,'admin',decode(repeat('22',32),'hex')),
		      ($3,1,'worker',decode(repeat('33',32),'hex')),
		      ($4,1,'migrator',decode(repeat('44',32),'hex')),
		      ('houfeng_records_authority',1,'authority',decode(repeat('55',32),'hex'))`,
		fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, fixture.migratorRole); err != nil {
		t.Fatalf("install C83 source principals: %v", err)
	}
	center, processor := birthLaunchFixturePair(activation.DeploymentID, activation.ActivationBundleDigest, nil)
	center.SourceGeneration, center.Witness = 1, witness
	processor.SourceGeneration, processor.Witness = 1, witness
	centerPredecessor, processorPredecessor := birthLaunchEncode(t, center), birthLaunchEncode(t, processor)
	prepared := birthLaunchStage(t, ctx, migrator, fixture.asConvergenceFixture(), centerPredecessor, processorPredecessor, 0)
	birthLaunchOpen(t, ctx, migrator, prepared)
	birthLaunchClose(t, ctx, migrator, prepared)

	c84, err := ConvergeSourceComposeAppACLCurrentC84(ctx, migrator, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, previous.ManifestDigest)
	if err != nil {
		t.Fatalf("converge signed source C84: %v", err)
	}
	center.BinaryDigest = sha256.Sum256([]byte("C84 source center executable"))
	processor.BinaryDigest = sha256.Sum256([]byte("C84 source processor executable"))
	centerTarget, processorTarget := birthLaunchEncode(t, center), birthLaunchEncode(t, processor)
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: fixture.runtimeRole, PlatformAdmin: fixture.adminRole, DeletionWorker: fixture.deletionWorkerRole, Migrator: fixture.migratorRole}
	projection := SourceComposeMembershipC84{
		Activation: activationBytes, Rotation: rotationBytes, RID: "source-enrollment",
		IntentDigest: sha256.Sum256([]byte("source enrollment intent")), PredecessorManifest: previous.ManifestDigest,
		PreparedRevision: prepared, CenterPredecessor: centerPredecessor, ProcessorPredecessor: processorPredecessor,
		CenterTarget: centerTarget, ProcessorTarget: processorTarget,
		WitnessID: witness.ID, WitnessSystemIdentifier: witness.SystemIdentifier, WitnessOID: witness.DatabaseOID,
		WitnessDatabase: witness.DatabaseName, WitnessEpoch: int64(witness.Epoch),
		EnrollmentActivation: sha256.Sum256([]byte("source enrollment activation")),
	}
	if _, err := ProjectSourceComposeMembershipC84(ctx, migrator, roles, projection); err != nil {
		t.Fatalf("project signed source membership: %v", err)
	}
	target := birthLaunchStage(t, ctx, migrator, fixture.asConvergenceFixture(), centerTarget, processorTarget, prepared)
	if target != prepared+1 {
		t.Fatalf("source launch revision = %d, want %d", target, prepared+1)
	}
	birthLaunchOpen(t, ctx, migrator, target)
	birthLaunchClose(t, ctx, migrator, target)
	if tag, err := migrator.Exec(ctx, `update public.source_authority_admission set mode='closed' where singleton and generation=1 and mode='active' and recovery_id is null`); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("close source admission: rows=%d err=%v", tag.RowsAffected(), err)
	}

	assertPostgresSourceRecoveryOrigin(t, ctx, fixture, migrator, previous, c84)

	wrong := c84.ManifestDigest
	wrong[0] ^= 1
	if _, err := ConvergeSourceRecoveryC85(ctx, fixture.db, wrong); err == nil {
		t.Fatal("recovery convergence accepted a different C84 digest")
	}
	c85, err := ConvergeSourceRecoveryC85(ctx, fixture.db, c84.ManifestDigest)
	if err != nil {
		t.Fatalf("converge C84 to C85: %v", err)
	}
	if c85.PreviousManifestDigest != c84.ManifestDigest || c85.ManifestRevision != c84.ManifestRevision+1 {
		t.Fatalf("C85 manifest is not the direct C84 successor: %#v", c85)
	}
	verify := func() error {
		tx, err := fixture.db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		_, err = VerifySourceRecoveryC85InTransaction(ctx, tx, c84.ManifestDigest, c85.ManifestDigest, nil)
		if err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if err := verify(); err != nil {
		t.Fatalf("verify exact C85 catalog: %v", err)
	}
	replayed, err := ConvergeSourceRecoveryC85(ctx, fixture.db, c84.ManifestDigest)
	if err != nil || replayed.ManifestDigest != c85.ManifestDigest {
		t.Fatalf("replay C85 convergence: %v", err)
	}
	if _, err := ConvergeSourceRecoveryC85(ctx, fixture.db, wrong); err == nil {
		t.Fatal("C85 replay accepted a different C84 digest")
	}

	// Use the actual signed transition and successor head. The original matcher
	// retains the migrator owner when C85 replaces its body.
	var originalManifest, originalMigrations, currentManifest, currentMigrations []byte
	var matcherOwner string
	var anchorAccess, stageAccess, helperExecute, helperGrantable bool
	if err := fixture.db.QueryRow(ctx, `select t.manifest_digest,t.migration_set_digest,m.manifest_digest,m.sorted_migration_set_digest,
		pg_get_userbyid(p.proowner),
		has_table_privilege($1::name, 'record_platform_internal.source_compose_recovery_anchor', 'SELECT'),
		has_table_privilege($1::name, 'record_platform_internal.source_compose_recovery_stage', 'SELECT'),
		has_function_privilege($1::name, 'record_platform_internal.source_compose_recovery_manifest_matches(bytea,bytea,bytea,bytea)', 'EXECUTE'),
		has_function_privilege($1::name, 'record_platform_internal.source_compose_recovery_manifest_matches(bytea,bytea,bytea,bytea)', 'EXECUTE WITH GRANT OPTION')
		from record_platform_internal.compose_membership_transition t
		cross join public.app_acl_manifest_head h
		join public.app_acl_manifest_revisions m on (m.manifest_revision,m.manifest_digest)=(h.manifest_revision,h.manifest_digest)
		cross join pg_catalog.pg_proc p
		where t.singleton and h.singleton and p.oid='record_platform_internal.compose_membership_matches_manifest(bytea,bytea,bytea,bytea)'::regprocedure`, fixture.migratorRole).Scan(
		&originalManifest, &originalMigrations, &currentManifest, &currentMigrations, &matcherOwner,
		&anchorAccess, &stageAccess, &helperExecute, &helperGrantable); err != nil {
		t.Fatalf("read retained matcher context: %v", err)
	}
	if !bytes.Equal(originalManifest, c84.ManifestDigest[:]) || !bytes.Equal(currentManifest, c85.ManifestDigest[:]) {
		t.Fatal("signed transition and current manifest do not describe the C84 to C85 recovery edge")
	}
	if matcherOwner != fixture.migratorRole || anchorAccess || stageAccess || !helperExecute || helperGrantable {
		t.Fatalf("matcher owner=%q anchor SELECT=%v stage SELECT=%v helper EXECUTE=%v grantable=%v", matcherOwner, anchorAccess, stageAccess, helperExecute, helperGrantable)
	}
	var matches bool
	if err := migrator.QueryRow(ctx, `select record_platform_internal.compose_membership_matches_manifest($1,$2,$3,$4)`,
		originalManifest, originalMigrations, currentManifest, currentMigrations).Scan(&matches); err != nil || matches {
		t.Fatalf("closed recovery transition match=%v err=%v", matches, err)
	}
	if err := migrator.QueryRow(ctx, `select record_platform_internal.compose_membership_matches_manifest($1,$2,$1,$2)`,
		originalManifest, originalMigrations).Scan(&matches); err != nil || !matches {
		t.Fatalf("unchanged transition match=%v err=%v", matches, err)
	}
	for i := range 4 {
		args := [][]byte{originalManifest, originalMigrations, currentManifest, currentMigrations}
		args[i] = append([]byte(nil), args[i]...)
		args[i][0] ^= 1
		if err := migrator.QueryRow(ctx, `select record_platform_internal.source_compose_recovery_manifest_matches($1,$2,$3,$4)`,
			args[0], args[1], args[2], args[3]).Scan(&matches); err != nil || matches {
			t.Fatalf("closed recovery mismatch at argument %d: match=%v err=%v", i+1, matches, err)
		}
	}

	if err := migrator.QueryRow(ctx, `select record_platform_internal.source_compose_recovery_manifest_matches($1,$2,$3,$4)`,
		originalManifest, originalMigrations, currentManifest, currentMigrations).Scan(&matches); err != nil || matches {
		t.Fatalf("closed recovery exact helper match=%v err=%v", matches, err)
	}
	source, err := compileProtectedComposeRecoveryContract()
	if err != nil {
		t.Fatal(err)
	}
	const recoveryMatcher = `record_platform_internal.source_compose_recovery_manifest_matches(bytea,bytea,bytea,bytea)`
	const gcLinkHelper = `public.source_compose_recovery_gc_obligation_linked(uuid,uuid,text,text,text)`
	for _, tc := range []struct{ name, sql string }{
		{"owner", `alter function ` + recoveryMatcher + ` owner to ` + pgx.Identifier{fixture.migratorRole}.Sanitize()},
		{"invoker", `alter function ` + recoveryMatcher + ` security invoker`},
		{"volatility", `alter function ` + recoveryMatcher + ` volatile`},
		{"search path", `alter function ` + recoveryMatcher + ` set search_path=public`},
		{"body", `create or replace function record_platform_internal.source_compose_recovery_manifest_matches(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea) returns boolean language sql stable security definer set search_path=pg_catalog as $$ select true $$`},
		{"public execute", `grant execute on function ` + recoveryMatcher + ` to public`},
		{"missing execute", `revoke execute on function ` + recoveryMatcher + ` from ` + pgx.Identifier{fixture.migratorRole}.Sanitize()},
		{"runtime execute", `grant execute on function ` + recoveryMatcher + ` to ` + pgx.Identifier{fixture.runtimeRole}.Sanitize()},
		{"grant option", `grant execute on function ` + recoveryMatcher + ` to ` + pgx.Identifier{fixture.migratorRole}.Sanitize() + ` with grant option`},
		{"anchor select", `grant select on record_platform_internal.source_compose_recovery_anchor to ` + pgx.Identifier{fixture.migratorRole}.Sanitize()},
		{"stage select", `grant select on record_platform_internal.source_compose_recovery_stage to ` + pgx.Identifier{fixture.migratorRole}.Sanitize()},
		{"GC helper owner", `alter function ` + gcLinkHelper + ` owner to ` + pgx.Identifier{fixture.migratorRole}.Sanitize()},
		{"GC helper invoker", `alter function ` + gcLinkHelper + ` security invoker`},
		{"GC helper volatility", `alter function ` + gcLinkHelper + ` volatile`},
		{"GC helper search path", `alter function ` + gcLinkHelper + ` set search_path=public`},
		{"GC helper body", `create or replace function public.source_compose_recovery_gc_obligation_linked(uuid,uuid,text,text,text) returns boolean language sql stable security definer set search_path=pg_catalog as $$ select true $$`},
		{"GC helper public execute", `grant execute on function ` + gcLinkHelper + ` to public`},
		{"GC helper missing execute", `revoke execute on function ` + gcLinkHelper + ` from ` + pgx.Identifier{fixture.runtimeRole}.Sanitize()},
		{"GC helper worker execute", `grant execute on function ` + gcLinkHelper + ` to ` + pgx.Identifier{fixture.deletionWorkerRole}.Sanitize()},
		{"GC helper grant option", `grant execute on function ` + gcLinkHelper + ` to ` + pgx.Identifier{fixture.runtimeRole}.Sanitize() + ` with grant option`},
		{"GC link table runtime select", `grant select on public.local_blob_gc_obligations to ` + pgx.Identifier{fixture.runtimeRole}.Sanitize()},
	} {
		t.Run("catalog rejects "+tc.name, func(t *testing.T) {
			tx, err := fixture.db.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			snapshot, err := readAppACLManifestRuntimeSnapshotInTxV1(ctx, tx)
			if err != nil {
				t.Fatal(err)
			}
			envelope, err := validateAppACLManifestRuntimeEnvelope(snapshot)
			if err != nil {
				t.Fatal(err)
			}
			contract, err := compileAppACLCurrentCatalogContract(source, snapshot.DatabaseName, envelope.PrivilegeSet.RoleBindings, envelope.Latest.MigratorCatalogRole)
			if err != nil {
				t.Fatal(err)
			}
			if err := verifySourceRecoveryConvergenceCatalog(ctx, tx, source, contract, envelope.Latest.MigratorCatalogRole); err != nil {
				t.Fatalf("baseline catalog verification: %v", err)
			}
			if err := verifySourceRecoveryCatalog(ctx, tx, envelope.Latest.MigratorCatalogRole); err != nil {
				t.Fatalf("baseline recovery function verification: %v", err)
			}
			if _, err := tx.Exec(ctx, tc.sql); err != nil {
				t.Fatal(err)
			}
			err = verifySourceRecoveryConvergenceCatalog(ctx, tx, source, contract, envelope.Latest.MigratorCatalogRole)
			if err == nil {
				err = verifySourceRecoveryCatalog(ctx, tx, envelope.Latest.MigratorCatalogRole)
			}
			if err == nil {
				t.Fatal("C85 verification accepted altered recovery catalog contract")
			}
		})
	}
	const bootID = "5d588c5e-9c74-4a2f-b169-6d02746eb3f8"
	if _, err := fixture.db.Exec(ctx, `select record_platform_internal.source_compose_recovery_open($1, $2, null::uuid)`, "source-recovery", target+1); err == nil {
		t.Fatal("recovery open accepted a missing boot UUID")
	}
	if _, err := fixture.db.Exec(ctx, `select record_platform_internal.source_compose_recovery_open($1, $2, $3::uuid)`, "source-recovery", target+1, bootID); err == nil {
		t.Fatal("recovery open accepted a boot without its exact recovery proof")
	}
	if _, err := fixture.db.Exec(ctx, `insert into record_platform_internal.source_compose_recovery_boot(singleton,live_boot) values(true,$1::uuid)`, bootID); err == nil {
		t.Fatal("boot consent was inserted without its immutable namespace proof")
	}
	var bootRows int
	if err := fixture.db.QueryRow(ctx, `select count(*) from record_platform_internal.source_compose_recovery_boot`).Scan(&bootRows); err != nil || bootRows != 0 {
		t.Fatalf("rejected boot open wrote consent: rows=%d err=%v", bootRows, err)
	}

	// The successor catalog is installed but no recovery anchor has been
	// activated. Both direct logins must be denied by the actual C85 route.
	for _, tc := range []struct {
		name  string
		role  string
		admit func(context.Context, *pgxpool.Pool) error
	}{
		{"runtime", fixture.runtimeRole, AdmitAppACLCurrentRuntime},
		{"deletion worker", fixture.deletionWorkerRole, AdmitAppACLCurrentDeletionWorker},
	} {
		t.Run(tc.name+" closed", func(t *testing.T) {
			pool := fixture.openRolePool(t, ctx, tc.role)
			var currentUser, sessionUser string
			var superuser, schemaUsage, anchorSelect, stageSelect, bootInsert, bootstrapExecute, matcherExecute, admitExecute bool
			if err := pool.QueryRow(ctx, `select current_user,session_user,r.rolsuper,
				pg_catalog.has_schema_privilege(r.oid,n.oid,'USAGE'),
				pg_catalog.has_table_privilege(r.oid,anchor.oid,'SELECT'),
				pg_catalog.has_table_privilege(r.oid,stage.oid,'SELECT'),
				pg_catalog.has_table_privilege(r.oid,boot.oid,'INSERT'),
				pg_catalog.has_function_privilege(r.oid,bootstrap.oid,'EXECUTE'),
				pg_catalog.has_function_privilege(r.oid,matcher.oid,'EXECUTE'),
				pg_catalog.has_function_privilege(r.oid,admit.oid,'EXECUTE')
				from pg_catalog.pg_roles r
				join pg_catalog.pg_namespace n on n.nspname='record_platform_internal'
				join pg_catalog.pg_class anchor on anchor.relnamespace=n.oid and anchor.relname='source_compose_recovery_anchor'
				join pg_catalog.pg_class stage on stage.relnamespace=n.oid and stage.relname='source_compose_recovery_stage'
				join pg_catalog.pg_class boot on boot.relnamespace=n.oid and boot.relname='source_compose_recovery_boot'
				join pg_catalog.pg_proc bootstrap on bootstrap.pronamespace=n.oid and bootstrap.proname='source_compose_recovery_bootstrap' and bootstrap.proargtypes=''::oidvector
				join pg_catalog.pg_proc matcher on matcher.pronamespace=n.oid and matcher.proname='source_compose_recovery_manifest_matches' and matcher.proargtypes='17 17 17 17'::oidvector
				join pg_catalog.pg_namespace public_ns on public_ns.nspname='public'
				join pg_catalog.pg_proc admit on admit.pronamespace=public_ns.oid and admit.proname='source_compose_recovery_admit' and admit.proargtypes='2950'::oidvector
				where r.rolname=current_user`).Scan(&currentUser, &sessionUser, &superuser, &schemaUsage,
				&anchorSelect, &stageSelect, &bootInsert, &bootstrapExecute, &matcherExecute, &admitExecute); err != nil {
				t.Fatalf("read direct login privileges: %v", err)
			}
			if currentUser != tc.role || sessionUser != tc.role || superuser || schemaUsage || anchorSelect || stageSelect || bootInsert || bootstrapExecute || matcherExecute || !admitExecute {
				t.Fatalf("login current=%q session=%q superuser=%v internal USAGE=%v anchor SELECT=%v stage SELECT=%v boot INSERT=%v bootstrap EXECUTE=%v matcher EXECUTE=%v admit EXECUTE=%v",
					currentUser, sessionUser, superuser, schemaUsage, anchorSelect, stageSelect, bootInsert, bootstrapExecute, matcherExecute, admitExecute)
			}
			var admitted bool
			if err := pool.QueryRow(ctx, `select public.source_compose_recovery_admit($1::uuid)`, bootID).Scan(&admitted); err != nil || admitted {
				t.Fatalf("bootless direct recovery admission=%v err=%v", admitted, err)
			}
			if _, err := pool.Exec(ctx, `insert into record_platform_internal.source_compose_recovery_boot(singleton,live_boot) values(true,$1::uuid)`, bootID); err == nil {
				t.Fatal("application login wrote bootstrap boot consent")
			}
			if err := tc.admit(ctx, pool); err == nil || !strings.Contains(err.Error(), "verify source recovery runtime anchor: source recovery anchor is not active for this launch") {
				t.Fatalf("closed recovery did not reach the runtime anchor check: %v", err)
			}
		})
	}
	for _, role := range []string{fixture.runtimeRole, fixture.adminRole} {
		pool := fixture.openRolePool(t, ctx, role)
		var matches bool
		if err := pool.QueryRow(ctx, `select public.source_compose_recovery_boot_matches($1::text,$2::uuid)`, "source-recovery", bootID).Scan(&matches); err != nil || matches {
			t.Fatalf("bootless recovery lookup for %s = %v, err=%v", role, matches, err)
		}
	}
	if _, err := fixture.db.Exec(ctx, `grant update on record_platform_internal.source_compose_recovery_boot to `+quotePostgresIdentifier(fixture.runtimeRole)); err != nil {
		t.Fatal(err)
	}
	if err := verify(); err == nil {
		t.Fatal("C85 verification accepted a runtime grant on boot consent")
	}
	if _, err := fixture.db.Exec(ctx, `revoke update on record_platform_internal.source_compose_recovery_boot from `+quotePostgresIdentifier(fixture.runtimeRole)); err != nil {
		t.Fatal(err)
	}
	if err := verify(); err != nil {
		t.Fatalf("verify restored boot consent grants: %v", err)
	}

	if _, err := fixture.db.Exec(ctx, `alter table record_platform_internal.source_compose_recovery_anchor disable trigger source_compose_recovery_anchor_immutable`); err != nil {
		t.Fatal(err)
	}
	if err := verify(); err == nil {
		t.Fatal("C85 verification accepted a disabled recovery anchor trigger")
	}
	if _, err := fixture.db.Exec(ctx, `alter table record_platform_internal.source_compose_recovery_anchor enable trigger source_compose_recovery_anchor_immutable`); err != nil {
		t.Fatal(err)
	}
	if err := verify(); err != nil {
		t.Fatalf("verify restored recovery anchor trigger: %v", err)
	}
	if _, err := fixture.db.Exec(ctx, `revoke execute on function public.source_compose_recovery_admit(uuid) from `+quotePostgresIdentifier(fixture.runtimeRole)); err != nil {
		t.Fatal(err)
	}
	if err := verify(); err == nil {
		t.Fatal("C85 verification accepted a missing runtime admission grant")
	}
	if _, err := fixture.db.Exec(ctx, `grant execute on function public.source_compose_recovery_admit(uuid) to `+quotePostgresIdentifier(fixture.runtimeRole)); err != nil {
		t.Fatal(err)
	}
	if err := verify(); err != nil {
		t.Fatalf("verify restored runtime admission grant: %v", err)
	}

	testSourceRecoveryGCLinkHelper(t, ctx, fixture)
}

func testSourceRecoveryGCLinkHelper(t *testing.T, ctx context.Context, fixture exactAppACLCurrentSuccessorPostgresFixture) {
	t.Helper()
	const namespace = "00000000-0000-0000-0000-000000000101"
	const incarnation = "00000000-0000-0000-0000-000000000102"
	const otherNamespace = "00000000-0000-0000-0000-000000000201"
	const otherIncarnation = "00000000-0000-0000-0000-000000000202"
	const deletion = "bgd_recoverygc"
	const seal = "rwo_11111111111111111111111111111111"
	const provenance = "rwo_22222222222222222222222222222222"
	const wrongKey = "rwo_33333333333333333333333333333333"
	const wrongNamespace = "rwo_44444444444444444444444444444444"
	const query = `select public.source_compose_recovery_gc_obligation_linked($1::uuid,$2::uuid,$3::text,$4::text,$5::text)`

	// Seed a small recovered graph in the isolated fixture. Replica mode bypasses
	// ceremony guards while retaining table checks for this catalog-level test.
	change := func(sql string) {
		t.Helper()
		tx, err := fixture.db.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, `set local session_replication_role=replica`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
	change(`
		update public.source_authority_admission set mode='active',recovery_id='source-recovery' where singleton;
		insert into public.local_blob_namespaces(namespace_id,root_path,current_incarnation_id,admission_state,provision_request_id,provision_command,source_recovery_id,admitted_at) values
		 ('00000000-0000-0000-0000-000000000101','/recovery-gc','00000000-0000-0000-0000-000000000102','active','00000000-0000-0000-0000-000000000103',decode('01','hex'),'source-recovery',now()),
		 ('00000000-0000-0000-0000-000000000201','/recovery-gc-other','00000000-0000-0000-0000-000000000202','active','00000000-0000-0000-0000-000000000203',decode('01','hex'),'source-recovery',now());
		insert into public.local_blob_namespace_incarnations(namespace_id,incarnation_id,boot_id,filesystem_device,root_inode,digest_inode,locks_inode,marker_inode,owner_uid,owner_gid,marker_digest,marker_nonce) values
		 ('00000000-0000-0000-0000-000000000101','00000000-0000-0000-0000-000000000102','00000000-0000-0000-0000-000000000104',1,1,2,3,4,1,1,decode(repeat('11',32),'hex'),'00000000-0000-0000-0000-000000000105'),
		 ('00000000-0000-0000-0000-000000000201','00000000-0000-0000-0000-000000000202','00000000-0000-0000-0000-000000000204',1,1,2,3,4,1,1,decode(repeat('11',32),'hex'),'00000000-0000-0000-0000-000000000205'),
		 ('00000000-0000-0000-0000-000000000101','00000000-0000-0000-0000-000000000107','00000000-0000-0000-0000-000000000108',1,1,2,3,4,1,1,decode(repeat('11',32),'hex'),'00000000-0000-0000-0000-000000000109');
		insert into public.record_write_obligations(obligation_id,writer_instance,request_seq,writer_principal,project_id,origin_kind,origin_id,origin_generation,namespace_id,incarnation_id,backend_kind,canonical_key,sha256_digest,size_bytes,registration_command,temporary_key,quota_settlement_id)
		select id,'00000000-0000-0000-0000-000000000106'::uuid,seq,'fixture','default','upload','fixture',1,ns::uuid,inc::uuid,'local','sha256/'||repeat(digest,32),decode(repeat(digest,32),'hex'),1,decode('01','hex'),'sha256/.blob-tmp-'||id,id
		from (values
		 ('rwo_11111111111111111111111111111111',1,'00000000-0000-0000-0000-000000000101','00000000-0000-0000-0000-000000000102','11'),
		 ('rwo_22222222222222222222222222222222',2,'00000000-0000-0000-0000-000000000101','00000000-0000-0000-0000-000000000102','11'),
		 ('rwo_33333333333333333333333333333333',3,'00000000-0000-0000-0000-000000000101','00000000-0000-0000-0000-000000000102','22'),
		 ('rwo_44444444444444444444444444444444',4,'00000000-0000-0000-0000-000000000201','00000000-0000-0000-0000-000000000202','11')) v(id,seq,ns,inc,digest);
		insert into public.blob_gc_deletions(deletion_id,project_id,purge_mode,blob_key,sha256_digest,backend_kind,deletion_state,local_contract_version,namespace_id,incarnation_id)
		 values('bgd_recoverygc','default','ordinary','sha256/'||repeat('11',32),decode(repeat('11',32),'hex'),'local','pending',2,'00000000-0000-0000-0000-000000000101','00000000-0000-0000-0000-000000000102');
		insert into public.local_blob_gc_obligations(deletion_id,obligation_id,seal_obligation) values
		 ('bgd_recoverygc','rwo_11111111111111111111111111111111',true),
		 ('bgd_recoverygc','rwo_22222222222222222222222222222222',false),
		 ('bgd_recoverygc','rwo_33333333333333333333333333333333',true),
		 ('bgd_recoverygc','rwo_44444444444444444444444444444444',true)`)

	runtime := fixture.openRolePool(t, ctx, fixture.runtimeRole)
	worker := fixture.openRolePool(t, ctx, fixture.deletionWorkerRole)
	var runtimeExecute, runtimeGrantable, workerExecute, publicExecute, linkSelect bool
	if err := fixture.db.QueryRow(ctx, `select
		has_function_privilege($1::name,$3::regprocedure,'EXECUTE'),
		has_function_privilege($1::name,$3::regprocedure,'EXECUTE WITH GRANT OPTION'),
		has_function_privilege($2::name,$3::regprocedure,'EXECUTE'),
		exists(select 1 from pg_catalog.pg_proc p, lateral pg_catalog.aclexplode(coalesce(p.proacl,pg_catalog.acldefault('f',p.proowner))) a where p.oid=$3::regprocedure and a.grantee=0 and a.privilege_type='EXECUTE'),
		has_table_privilege($1::name,'public.local_blob_gc_obligations','SELECT')`, fixture.runtimeRole, fixture.deletionWorkerRole, "public.source_compose_recovery_gc_obligation_linked(uuid,uuid,text,text,text)").Scan(&runtimeExecute, &runtimeGrantable, &workerExecute, &publicExecute, &linkSelect); err != nil {
		t.Fatal(err)
	}
	if !runtimeExecute || runtimeGrantable || workerExecute || publicExecute || linkSelect {
		t.Fatalf("GC helper privileges runtime=%v grantable=%v worker=%v public=%v link SELECT=%v", runtimeExecute, runtimeGrantable, workerExecute, publicExecute, linkSelect)
	}
	if _, err := runtime.Exec(ctx, `select * from public.local_blob_gc_obligations`); err == nil {
		t.Fatal("direct runtime login read the GC link table")
	}
	if _, err := worker.Exec(ctx, query, namespace, incarnation, "source-recovery", deletion, seal); err == nil {
		t.Fatal("direct worker login executed the runtime GC helper")
	}
	check := func(name string, want bool, ns, inc, rid, task, obligation any) {
		t.Helper()
		var got bool
		if err := runtime.QueryRow(ctx, query, ns, inc, rid, task, obligation).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: linked=%v want=%v err=%v", name, got, want, err)
		}
	}
	check("seal", true, namespace, incarnation, "source-recovery", deletion, seal)
	check("provenance", true, namespace, incarnation, "source-recovery", deletion, provenance)
	check("wrong namespace", false, otherNamespace, incarnation, "source-recovery", deletion, seal)
	check("wrong incarnation", false, namespace, otherIncarnation, "source-recovery", deletion, seal)
	check("wrong RID", false, namespace, incarnation, "other-recovery", deletion, seal)
	check("wrong task", false, namespace, incarnation, "source-recovery", "bgd_other", seal)
	check("wrong obligation", false, namespace, incarnation, "source-recovery", deletion, "rwo_55555555555555555555555555555555")
	check("wrong key", false, namespace, incarnation, "source-recovery", deletion, wrongKey)
	check("wrong obligation namespace", false, namespace, incarnation, "source-recovery", deletion, wrongNamespace)
	check("null RID", false, namespace, incarnation, nil, deletion, seal)
	for _, tc := range []struct{ name, change, restore string }{
		{"closed namespace", `update public.local_blob_namespaces set admission_state='closed',admitted_at=null where namespace_id='00000000-0000-0000-0000-000000000101'`, `update public.local_blob_namespaces set admission_state='active',admitted_at=now() where namespace_id='00000000-0000-0000-0000-000000000101'`},
		{"wrong namespace RID", `update public.local_blob_namespaces set source_recovery_id='other-recovery' where namespace_id='00000000-0000-0000-0000-000000000101'`, `update public.local_blob_namespaces set source_recovery_id='source-recovery' where namespace_id='00000000-0000-0000-0000-000000000101'`},
		{"closed authority", `update public.source_authority_admission set mode='closed' where singleton`, `update public.source_authority_admission set mode='active' where singleton`},
		{"wrong authority RID", `update public.source_authority_admission set recovery_id='other-recovery' where singleton`, `update public.source_authority_admission set recovery_id='source-recovery' where singleton`},
		{"operation task", `update public.blob_gc_deletions set operation_id='op_fixture' where deletion_id='bgd_recoverygc'`, `update public.blob_gc_deletions set operation_id=null where deletion_id='bgd_recoverygc'`},
		{"previous task incarnation", `update public.blob_gc_deletions set incarnation_id='00000000-0000-0000-0000-000000000107' where deletion_id='bgd_recoverygc'`, `update public.blob_gc_deletions set incarnation_id='00000000-0000-0000-0000-000000000102' where deletion_id='bgd_recoverygc'`},
		{"unlinked obligation", `delete from public.local_blob_gc_obligations where deletion_id='bgd_recoverygc' and obligation_id='rwo_11111111111111111111111111111111'`, `insert into public.local_blob_gc_obligations(deletion_id,obligation_id,seal_obligation) values('bgd_recoverygc','rwo_11111111111111111111111111111111',true)`},
		{"legacy task", `update public.blob_gc_deletions set local_contract_version=1,deletion_state='claimed',object_version='fixture',size_bytes=1,blob_created_at=now(),owner_id='fixture',owner_generation=1,attempt=1,lease_expires_at=now() where deletion_id='bgd_recoverygc'`, `update public.blob_gc_deletions set local_contract_version=2,deletion_state='pending',object_version=null,size_bytes=null,blob_created_at=null,owner_id=null,owner_generation=null,attempt=null,lease_expires_at=null where deletion_id='bgd_recoverygc'`},
		{"completed task", `update public.blob_gc_deletions set deletion_state='completed',owner_id='fixture',owner_generation=1,attempt=1,lease_expires_at=now(),physical_delete_result='deleted',receipt_digest=decode(repeat('11',32),'hex'),completed_at=now() where deletion_id='bgd_recoverygc'`, `update public.blob_gc_deletions set deletion_state='pending',owner_id=null,owner_generation=null,attempt=null,lease_expires_at=null,physical_delete_result=null,receipt_digest=null,completed_at=null where deletion_id='bgd_recoverygc'`},
	} {
		change(tc.change)
		check(tc.name, false, namespace, incarnation, "source-recovery", deletion, seal)
		change(tc.restore)
		check(tc.name+" restored", true, namespace, incarnation, "source-recovery", deletion, seal)
	}
	change(`delete from public.source_authority_admission where singleton`)
	check("missing authority", false, namespace, incarnation, "source-recovery", deletion, seal)
}

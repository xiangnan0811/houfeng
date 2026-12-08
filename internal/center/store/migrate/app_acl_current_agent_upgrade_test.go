package migrate

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"houfeng/db/migrations"
)

func TestAppACLCurrentAgentUpgradeIndependentPredecessor(t *testing.T) {
	for _, item := range []struct {
		name   string
		body   []byte
		size   int
		digest string
	}{
		{"migrations", appACLCurrentC81MigrationGolden, 5970, "8869a590fd85517c26626d96c2dd07fcd0fe11354f87c32b290205a109769f0f"},
		{"privileges", appACLCurrentC81PrivilegeGolden, 57063, "9240b5cc098bf03ee4dee19bfda9fc22b738afe5245b933eca91b0e1b81be80b"},
	} {
		if len(item.body) != item.size || fmt.Sprintf("%x", sha256.Sum256(item.body)) != item.digest {
			t.Fatalf("C81 %s golden changed", item.name)
		}
	}
	source, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
	if err != nil {
		t.Fatal(err)
	}
	transitions, err := compileAppACLCurrentTransitions(source, appACLCurrentTransitionDefinitions)
	if err != nil {
		t.Fatal(err)
	}
	predecessor := transitions[18]
	if predecessor.profile != appACLCurrentProfileP81 || !bytes.Equal(predecessor.predecessor.sources.canonicalSet, appACLCurrentC81MigrationGolden) || !bytes.Equal(predecessor.predecessorPrivilegeBody, appACLCurrentC81PrivilegeGolden) || !reflect.DeepEqual(predecessor.successor.names, []string{agentOnlineUpgradeMigration, composeLocalRestoreMigration, composeSourceMembershipMigration}) {
		t.Fatal("P81 does not match frozen C81 and exact successor")
	}
	want := map[string][]AppACLPrivilegeKind{
		"agent_upgrade_hosts":           {AppACLPrivilegeSelect, AppACLPrivilegeInsert, AppACLPrivilegeUpdate},
		"agent_upgrade_batches":         {AppACLPrivilegeSelect, AppACLPrivilegeInsert, AppACLPrivilegeUpdate},
		"agent_upgrade_targets":         {AppACLPrivilegeSelect, AppACLPrivilegeInsert, AppACLPrivilegeUpdate},
		"agent_upgrade_attempts":        {AppACLPrivilegeSelect, AppACLPrivilegeInsert, AppACLPrivilegeUpdate},
		"agent_upgrade_audit":           {AppACLPrivilegeSelect, AppACLPrivilegeInsert},
		"agent_upgrade_action_receipts": {AppACLPrivilegeSelect, AppACLPrivilegeInsert},
	}
	var expected []AppACLPrivilege
	for table, kinds := range want {
		for _, kind := range kinds {
			expected = append(expected, AppACLPrivilege{Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassTable, SchemaName: "public", ObjectIdentity: table, Privilege: kind})
		}
	}
	expected, err = canonicalPrivileges(expected)
	if err != nil {
		t.Fatal(err)
	}
	got, err := canonicalPrivileges(agentOnlineUpgradeAppACLCurrentMigrationFragment().Privileges("houfeng"))
	if err != nil || !reflect.DeepEqual(got, expected) {
		t.Fatalf("upgrade privileges = %#v, %v", got, err)
	}
}

// The catalog was read from pristine PostgreSQL 16.15 at b406f680, before
// registering 0082. The fixed role/database names are part of the evidence.
func TestPostgresIntegrationAppACLCurrentAgentUpgrade(t *testing.T) {
	ctx := context.Background()
	profile := appACLCurrentReleasedPostgresProfile(t, recordDeletionSuccessorMigration)
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	previous, _, input := seedAppACLCurrentReleasedGenesis(t, ctx, fixture, db, profile)
	before := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, input)
	file, err := os.Open("testdata/app_acl_current_c81_catalog.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	captured, err := io.ReadAll(compressed)
	if err != nil {
		t.Fatal(err)
	}
	if len(captured) != 611635 || fmt.Sprintf("%x", sha256.Sum256(captured)) != "29e2f97772c48e5a780b9a71ff98130e689f5c4fe06a82eb5ed552e541a54f19" {
		t.Fatal("independent C81 catalog fixture changed")
	}
	var oldCatalog AppACLEffectiveCatalogSnapshotR1
	if err := json.Unmarshal(captured, &oldCatalog); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before.Catalog, oldCatalog) {
		t.Fatal("C81 catalog differs from independently captured PostgreSQL facts")
	}
	runtime := fixture.openRolePool(t, ctx, fixture.runtimeRole)
	worker := fixture.openRolePool(t, ctx, fixture.deletionWorkerRole)
	if err := AdmitAppACLCurrentRuntime(ctx, runtime); !errors.Is(err, ErrDevelopmentDatabaseRebuildRequired) {
		t.Fatalf("predecessor runtime admission = %v", err)
	}
	if _, err := ReadAppACLMaintenanceSnapshot(ctx, db, nil); err == nil {
		t.Fatal("maintenance admitted an unsupported C81 predecessor")
	}
	for _, cut := range []string{"ddl", "dcl", "manifest"} {
		fault := errors.New("after " + cut)
		deps := defaultAppACLCurrentConvergenceDependencies()
		switch cut {
		case "ddl":
			apply := deps.applyPending
			deps.applyPending = func(ctx context.Context, tx pgx.Tx, sources migrationSourceSnapshot, applied []MigrationChecksumEntry) error {
				if err := apply(ctx, tx, sources, applied); err != nil {
					return err
				}
				return fault
			}
		case "dcl":
			apply := deps.applyDCL
			deps.applyDCL = func(ctx context.Context, tx pgx.Tx, contract appACLEffectiveCatalogContract) error {
				if err := apply(ctx, tx, contract); err != nil {
					return err
				}
				return fault
			}
		case "manifest":
			insert := deps.insertSuccessor
			deps.insertSuccessor = func(ctx context.Context, tx pgx.Tx, previous AppACLManifestPersistedV1, migrationsBody, privilegesBody []byte) (AppACLManifestPersistedV1, error) {
				manifest, err := insert(ctx, tx, previous, migrationsBody, privilegesBody)
				if err != nil {
					return manifest, err
				}
				return manifest, fault
			}
		}
		_, err = convergeAppACLCurrentWithDependencies(ctx, db.BeginTx, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole, migrations.FS, appACLCurrentMigrationFragments, deps)
		if !errors.Is(err, fault) {
			t.Fatalf("%s failure = %v", cut, err)
		}
		if actual := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, input); !reflect.DeepEqual(actual, before) {
			t.Fatalf("%s failure changed predecessor", cut)
		}
	}
	next, err := ConvergeAppACLCurrent(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole)
	if err != nil {
		t.Fatal(err)
	}
	if next.ManifestRevision != previous.ManifestRevision+1 || next.PreviousManifestDigest != previous.ManifestDigest {
		t.Fatal("successor did not preserve manifest history")
	}
	if err := AdmitAppACLCurrentRuntime(ctx, runtime); err != nil {
		t.Fatal(err)
	}
	if err := AdmitAppACLCurrentDeletionWorker(ctx, worker); err != nil {
		t.Fatal(err)
	}
	assertAgentUpgradeMaintenanceAdmission(t, ctx, db, false)
	_, _, currentInput := appACLCurrentPostgresContract(t, fixture.asConvergenceFixture(), migrations.FS, appACLCurrentMigrationFragments)
	after := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, currentInput)
	assertAppACLCurrentLedgerSuffix(t, before.Ledger, after.Ledger, agentOnlineUpgradeMigration, composeLocalRestoreMigration, composeSourceMembershipMigration)
	assertAppACLCurrentManifestHistoryPrefix(t, before.Manifest.Manifests, after.Manifest.Manifests)
	repeated, err := ConvergeAppACLCurrent(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole)
	if err != nil || repeated.ManifestDigest != next.ManifestDigest || !reflect.DeepEqual(after, readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, currentInput)) {
		t.Fatalf("repeat changed durable state: %v", err)
	}
	if projected := appACLCurrentCatalogBeforeAgentUpgrade(t, before.Catalog, after.Catalog); !reflect.DeepEqual(projected, before.Catalog) {
		t.Fatal("successor changed catalog beyond the independent upgrade inventory")
	}
	if _, err := runtime.Exec(ctx, `insert into public.agent_upgrade_audit(batch_id,actor,action,created_at) values ('b','operator','created',now())`); err != nil {
		t.Fatalf("runtime audit insert: %v", err)
	}
	for _, sql := range []string{`update public.agent_upgrade_audit set action='changed'`, `delete from public.agent_upgrade_audit`} {
		if _, err := runtime.Exec(ctx, sql); err == nil {
			t.Fatalf("runtime unexpectedly executed %s", sql)
		}
	}
	if _, err := runtime.Exec(ctx, `insert into public.agent_upgrade_hosts(instance_id,public_key,created_at,updated_at) values ('i1','host-key',now(),now())`); err != nil {
		t.Fatal(err)
	}
	_, err = runtime.Exec(ctx, `insert into public.agent_upgrade_hosts(instance_id,public_key,created_at,updated_at) values ('i2','host-key',now(),now())`)
	requirePostgresSQLState(t, err, "23505")
	if _, err := runtime.Exec(ctx, `insert into public.agent_upgrade_batches(batch_id,idempotency_key,request_digest,preview_digest,release,state,canary_count,wave_size,created_by,created_at,updated_at) values ('b','key','request','preview','{}','running',1,1,'operator',now(),now());
		insert into public.agent_upgrade_targets(target_id,batch_id,instance_id,vps_id,host_public_key,wave,state,created_at,updated_at) values ('t1','b','i1','v1','key',1,'pending',now(),now()),('t2','b','i2','v2','key',2,'pending',now(),now());
		insert into public.agent_upgrade_attempts(attempt_id,target_id,instance_id,session_id,producer_id,state,offer,permit_expires_at,created_at,updated_at) values ('a1','t1','i1','session','producer','offered','{}',now()-interval '1 hour',now(),now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := runtime.Exec(ctx, `insert into public.agent_upgrade_targets(target_id,batch_id,instance_id,vps_id,host_public_key,wave,state,created_at,updated_at) values ('t3','b','i3','v1','key',3,'pending',now(),now())`); err == nil {
		t.Fatal("two pending targets admitted for one VPS")
	}
	if _, err := runtime.Exec(ctx, `insert into public.agent_upgrade_attempts(attempt_id,target_id,instance_id,session_id,producer_id,state,offer,created_at,updated_at) values ('a2','t2','i1','session','producer','offered','{}',now(),now())`); err == nil {
		t.Fatal("expired offer admitted another active attempt for one instance")
	}
	if _, err := db.Exec(ctx, `grant update on public.agent_upgrade_audit to `+quotePostgresIdentifier(fixture.runtimeRole)); err != nil {
		t.Fatal(err)
	}
	if err := AdmitAppACLCurrentRuntime(ctx, runtime); err == nil {
		t.Fatal("runtime admission accepted audit privilege drift")
	}
	if _, err := db.Exec(ctx, `revoke update on public.agent_upgrade_audit from `+quotePostgresIdentifier(fixture.runtimeRole)); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresIntegrationAppACLCurrentAgentUpgradeCustomBindings(t *testing.T) {
	ctx := context.Background()
	profile := appACLCurrentReleasedPostgresProfile(t, recordDeletionSuccessorMigration)
	fixture := newExactAppACLCurrentSuccessorPostgresFixtureWithNames(t, ctx, "upgrade_custom_database", "upgrade_custom_runtime", "upgrade_custom_admin", "upgrade_custom_migrator", "upgrade_custom_worker")
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	previous, _, input := seedAppACLCurrentReleasedGenesis(t, ctx, fixture, db, profile)
	before := readAppACLCurrentPostgresDurableSnapshot(t, ctx, db, input)
	next, err := ConvergeAppACLCurrent(ctx, db, fixture.runtimeRole, fixture.adminRole, fixture.deletionWorkerRole)
	if err != nil {
		t.Fatal(err)
	}
	if next.ManifestRevision != previous.ManifestRevision+1 || next.PreviousManifestDigest != previous.ManifestDigest || !bytes.Equal(previous.CanonicalPrivilegeSet, before.Manifest.Manifests[0].CanonicalPrivilegeSet) {
		t.Fatal("custom-bound predecessor manifest changed")
	}
	if err := AdmitAppACLCurrentRuntime(ctx, fixture.openRolePool(t, ctx, fixture.runtimeRole)); err != nil {
		t.Fatal(err)
	}
	if err := AdmitAppACLCurrentDeletionWorker(ctx, fixture.openRolePool(t, ctx, fixture.deletionWorkerRole)); err != nil {
		t.Fatal(err)
	}
}

func appACLCurrentCatalogBeforeAgentUpgrade(t *testing.T, before, after AppACLEffectiveCatalogSnapshotR1) AppACLEffectiveCatalogSnapshotR1 {
	t.Helper()
	const bindMembership = "bind_compose_membership_c82(predecessor_manifest bytea, activation bytea, rotation bytea)"
	const matchMembership = "compose_membership_matches_manifest(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)"
	const bindC83 = "bind_compose_membership_c83(predecessor_manifest bytea, activation bytea, rotation bytea)"
	const restoreMatches = "local_blob_restore_matches(uuid, uuid, text)"
	const bindC84 = "bind_compose_membership_c84(predecessor_manifest bytea, activation bytea, rotation bytea)"
	const projectC84 = "project_source_compose_membership_c84(activation bytea, rotation bytea, rid text, intent_digest bytea, old_manifest_digest bytea, prepared_revision bigint, center_predecessor bytea, processor_predecessor bytea, witness_id text, witness_system text, witness_oid oid, witness_database text, witness_epoch bigint, enrollment_activation bytea, center_target bytea, processor_target bytea)"
	objects := map[string]AppACLObjectClass{
		"agent_upgrade_hosts":            AppACLObjectClassTable,
		"agent_upgrade_batches":          AppACLObjectClassTable,
		"agent_upgrade_targets":          AppACLObjectClassTable,
		"agent_upgrade_attempts":         AppACLObjectClassTable,
		"agent_upgrade_audit":            AppACLObjectClassTable,
		"agent_upgrade_action_receipts":  AppACLObjectClassTable,
		"agent_upgrade_audit_id_seq":     AppACLObjectClassSequence,
		"compose_membership_c82_binding": AppACLObjectClassTable,
		bindMembership:                   AppACLObjectClassFunction,
		matchMembership:                  AppACLObjectClassFunction,
	}
	functionCount := 2
	for _, owner := range after.Owners {
		if owner.SchemaName == "record_platform_internal" && owner.ObjectIdentity == "compose_membership_c83_binding" {
			objects["local_blob_restore_provenance"] = AppACLObjectClassTable
			objects["compose_membership_c83_binding"] = AppACLObjectClassTable
			objects[bindC83] = AppACLObjectClassFunction
			objects[restoreMatches] = AppACLObjectClassFunction
			functionCount = 4
			break
		}
	}
	for _, owner := range after.Owners {
		if owner.SchemaName == "record_platform_internal" && owner.ObjectIdentity == "compose_source_membership_c84" {
			objects["compose_source_membership_c84"] = AppACLObjectClassTable
			objects["compose_membership_c84_binding"] = AppACLObjectClassTable
			objects[bindC84] = AppACLObjectClassFunction
			objects[projectC84] = AppACLObjectClassFunction
			functionCount += 2
			break
		}
	}
	objectSchema := func(identity string) string {
		if identity == "compose_membership_c82_binding" || identity == "compose_membership_c83_binding" || identity == "compose_membership_c84_binding" || identity == "compose_source_membership_c84" || identity == bindMembership || identity == matchMembership || identity == bindC83 || identity == restoreMatches || identity == bindC84 || identity == projectC84 {
			return "record_platform_internal"
		}
		return "public"
	}
	present := false
	for _, owner := range after.Owners {
		if owner.SchemaName == "public" && owner.ObjectIdentity == "agent_upgrade_hosts" {
			present = true
			break
		}
	}
	if !present {
		return after
	}
	for _, owner := range before.Owners {
		if objects[owner.ObjectIdentity] != "" && owner.SchemaName == objectSchema(owner.ObjectIdentity) {
			return after
		}
	}
	var runtime string
	for _, privilege := range after.DirectPrivileges {
		if privilege.SchemaName == "public" && privilege.ObjectIdentity == "agent_replay_states" && privilege.Privilege == AppACLPrivilegeSelect {
			runtime = privilege.Grantee
			break
		}
	}
	if runtime == "" {
		t.Fatal("missing runtime role in upgrade catalog")
	}
	result := after
	result.Owners = nil
	seen := map[string]bool{}
	for _, owner := range after.Owners {
		class, found := objects[owner.ObjectIdentity]
		if !found || owner.SchemaName != objectSchema(owner.ObjectIdentity) {
			result.Owners = append(result.Owners, owner)
			continue
		}
		if owner.ObjectClass != class || owner.OwnerRole != after.CurrentUser || seen[owner.ObjectIdentity] {
			t.Fatalf("unexpected upgrade owner: %#v", owner)
		}
		seen[owner.ObjectIdentity] = true
	}
	if len(seen) != len(objects) {
		t.Fatalf("upgrade owners = %d, want %d", len(seen), len(objects))
	}
	project := func(current []AppACLEffectiveCatalogPrivilegeObservationR1) []AppACLEffectiveCatalogPrivilegeObservationR1 {
		var keep []AppACLEffectiveCatalogPrivilegeObservationR1
		found := map[string]bool{}
		for _, grant := range current {
			class, exists := objects[grant.ObjectIdentity]
			if !exists || grant.SchemaName != objectSchema(grant.ObjectIdentity) {
				keep = append(keep, grant)
				continue
			}
			allowed := grant.SchemaName == "public" && class == AppACLObjectClassTable && grant.ObjectClass == class && grant.Grantee == runtime && !grant.GrantOption && grant.ColumnName == "" && (grant.Privilege == AppACLPrivilegeSelect || grant.Privilege == AppACLPrivilegeInsert || (grant.Privilege == AppACLPrivilegeUpdate && grant.ObjectIdentity != "agent_upgrade_audit" && grant.ObjectIdentity != "agent_upgrade_action_receipts"))
			key := grant.ObjectIdentity + ":" + string(grant.Privilege)
			if !allowed || found[key] {
				t.Fatalf("unexpected upgrade privilege: %#v", grant)
			}
			found[key] = true
		}
		if len(found) != 16 {
			t.Fatalf("upgrade privilege count = %d, want 16", len(found))
		}
		return keep
	}
	result.DirectPrivileges = project(after.DirectPrivileges)
	result.EffectivePrivileges = project(after.EffectivePrivileges)
	result.Functions = nil
	seenFunctions := map[string]bool{}
	for _, function := range after.Functions {
		identity := function.Name + "(" + function.IdentityArguments + ")"
		if function.SchemaName != "record_platform_internal" || objects[identity] != AppACLObjectClassFunction {
			result.Functions = append(result.Functions, function)
			continue
		}
		if function.OwnerRole != after.CurrentUser || function.Kind != "f" || !function.SecurityDefiner || !reflect.DeepEqual(function.Config, []string{"search_path=pg_catalog"}) || seenFunctions[identity] {
			t.Fatalf("unexpected upgrade function: %#v", function)
		}
		seenFunctions[identity] = true
	}
	if len(seenFunctions) != functionCount {
		t.Fatalf("upgrade function count = %d, want %d", len(seenFunctions), functionCount)
	}
	return result
}

func assertAgentUpgradeMaintenanceAdmission(t *testing.T, ctx context.Context, db *pgxpool.Pool, legacy bool) {
	t.Helper()
	snapshot, err := ReadAppACLMaintenanceSnapshot(ctx, db, nil)
	if err != nil || snapshot.LegacyC80 != legacy {
		t.Fatalf("maintenance legacy=%t, want %t: %v", snapshot.LegacyC80, legacy, err)
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	inTx, err := ReadAppACLMaintenanceSnapshotInTransaction(ctx, tx, nil)
	if err != nil || inTx.LegacyC80 != legacy || !reflect.DeepEqual(snapshot, inTx) {
		t.Fatalf("transaction maintenance legacy=%t, want %t: %v", inTx.LegacyC80, legacy, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

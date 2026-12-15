package migrate

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/db/migrations"
)

// This runs inside the real C83 genesis -> source C84 enrollment fixture, before
// any C85 migration. Both capture and restore use the same snapshot verifier.
func assertPostgresSourceRecoveryOrigin(t *testing.T, ctx context.Context, fixture exactAppACLCurrentSuccessorPostgresFixture, db *pgxpool.Pool, previous, current AppACLManifestPersistedV1) {
	t.Helper()
	verify := func(expected [32]byte) error {
		t.Helper()
		tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		manifest, err := VerifySourceRecoveryOriginInTransaction(ctx, tx, expected)
		if err != nil {
			return err
		}
		if manifest.ManifestDigest != current.ManifestDigest {
			t.Fatal("source origin returned a different manifest")
		}
		return tx.Commit(ctx)
	}
	for _, expected := range [][32]byte{{}, current.ManifestDigest} {
		if err := verify(expected); err != nil {
			t.Fatalf("fresh source origin rejected: %v", err)
		}
	}
	if err := verify(previous.ManifestDigest); err == nil {
		t.Fatal("restore accepted a different captured manifest")
	}

	t.Run("registered earlier history is ambiguous", func(t *testing.T) {
		source, err := compileAppACLCurrentSourceContract(migrations.FS, appACLCurrentMigrationFragments)
		if err != nil {
			t.Fatal(err)
		}
		transitions, err := compileAppACLCurrentTransitions(source, appACLCurrentTransitionDefinitions)
		if err != nil {
			t.Fatal(err)
		}
		p82 := appACLCurrentTransitionForProfile(transitions, appACLCurrentProfileP82)
		bindings, _, err := parseCanonicalPrivilegeSetBodyAnyVersion(previous.CanonicalPrivilegeSet)
		if err != nil || p82 == nil {
			t.Fatal("C82 predecessor profile unavailable", err)
		}
		privileges, err := appACLCurrentTransitionPrivilegeBodyFor(p82.predecessor, fixture.databaseName, bindings.RoleBindings, fixture.migratorRole)
		if err != nil {
			t.Fatal(err)
		}
		first, err := NewAppACLManifestPersistedV1(1, fixture.migratorRole, [32]byte{}, p82.predecessor.sources.canonicalSet, privileges)
		if err != nil {
			t.Fatal(err)
		}
		second, err := NewAppACLManifestPersistedV1(2, fixture.migratorRole, first.ManifestDigest, previous.CanonicalMigrationSet, previous.CanonicalPrivilegeSet)
		if err != nil {
			t.Fatal(err)
		}
		third, err := NewAppACLManifestPersistedV1(3, fixture.migratorRole, second.ManifestDigest, current.CanonicalMigrationSet, current.CanonicalPrivilegeSet)
		if err != nil {
			t.Fatal(err)
		}
		replacePostgresOriginManifests(t, ctx, fixture.db, []AppACLManifestPersistedV1{first, second, third})
		defer replacePostgresOriginManifests(t, ctx, fixture.db, []AppACLManifestPersistedV1{previous, current})
		tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := ReadAppACLMaintenanceSnapshotInTransaction(ctx, tx, nil); err != nil {
			t.Fatalf("registered three-manifest catalog was not valid: %v", err)
		}
		if _, err := VerifySourceRecoveryOriginInTransaction(ctx, tx, [32]byte{}); err == nil {
			t.Fatal("capture accepted a registered C82 to C83 to C84 history")
		}
		if _, err := VerifySourceRecoveryOriginInTransaction(ctx, tx, third.ManifestDigest); err == nil {
			t.Fatal("restore accepted a registered C82 to C83 to C84 history")
		}
	})

	t.Run("membership points to another predecessor", func(t *testing.T) {
		setPredecessor := func(digest [32]byte) {
			t.Helper()
			tx, err := fixture.db.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, `alter table record_platform_internal.compose_source_membership_c84 disable trigger compose_source_membership_c84_immutable`); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, `update record_platform_internal.compose_source_membership_c84 set predecessor_manifest=$1 where singleton`, digest[:]); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, `alter table record_platform_internal.compose_source_membership_c84 enable trigger compose_source_membership_c84_immutable`); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
		}
		wrong := previous.ManifestDigest
		wrong[0] ^= 1
		setPredecessor(wrong)
		defer setPredecessor(previous.ManifestDigest)
		if err := verify([32]byte{}); err == nil {
			t.Fatal("capture accepted an unrelated source membership predecessor")
		}
		if err := verify(current.ManifestDigest); err == nil {
			t.Fatal("restore accepted an unrelated source membership predecessor")
		}
	})

	// Both versions use the real C84 constraints. Only the V1 reservation is
	// evidence of the retired issuer; V2 facts remain admissible.
	const reservation = `insert into public.deletion_reservations
		(reservation_id,project_id,object_kind,object_id,deletion_token_commitment,request_fingerprint,
		 state,expires_at,deletion_contract_version,actor_scope_digest,preview_binding_digest,
		 preview_current_revision_id,preview_lock_version,preview_authorization_epoch,preview_content_delivery_epoch,
		 preview_dependency_graph_digest,preview_backup_inventory_digest,preview_processor_inventory_digest,
		 adapter_readiness_digest,adapter_preview_digest,preview_witness_sequence,preview_witness_entry_hash)
		values ('drs_origin','default','record','rec_origin',decode(repeat('11',32),'hex'),decode(repeat('12',32),'hex'),
		 'previewed',transaction_timestamp()+interval '1 hour',$1::bigint,decode(repeat('13',32),'hex'),decode(repeat('14',32),'hex'),
		 'rrv_origin',1,1,0,decode(repeat('15',32),'hex'),decode(repeat('16',32),'hex'),decode(repeat('17',32),'hex'),
		 decode(repeat('18',32),'hex'),decode(repeat('19',32),'hex'),
		 case when $1::bigint=1 then 1 else null end,case when $1::bigint=1 then decode(repeat('20',32),'hex') else null end)`
	for _, tc := range []struct {
		name    string
		version int
		reject  bool
	}{{"V2 reservation", 2, false}, {"V1 reservation", 1, true}} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := fixture.db.Exec(ctx, reservation, tc.version); err != nil {
				t.Fatalf("insert %s: %v", tc.name, err)
			}
			defer func() {
				if _, err := fixture.db.Exec(ctx, `delete from public.record_purge_operations where operation_id='rpo_origin'`); err != nil {
					t.Errorf("remove operation fixture: %v", err)
				}
				if _, err := fixture.db.Exec(ctx, `delete from public.deletion_reservations where reservation_id='drs_origin'`); err != nil {
					t.Errorf("remove reservation fixture: %v", err)
				}
			}()
			for _, expected := range [][32]byte{{}, current.ManifestDigest} {
				if err := verify(expected); (err != nil) != tc.reject {
					t.Fatalf("reservation rejection = %v, want %v: %v", err != nil, tc.reject, err)
				}
			}
			state := "online_purging"
			if tc.version == 1 {
				state = "provisional_fenced"
			}
			if _, err := fixture.db.Exec(ctx, `insert into public.record_purge_operations
				(operation_id,reservation_id,project_id,operation_state,deployment_id,actor_id,reason_code,deletion_contract_version,owner_id,owner_generation,owner_expires_at)
				values('rpo_origin','drs_origin','default',$1,'dp-'||repeat('a',64),'usr_origin','user_confirmed',$2,'origin',1,transaction_timestamp()+interval '1 hour')`, state, tc.version); err != nil {
				t.Fatalf("insert versioned purge operation: %v", err)
			}
			for _, expected := range [][32]byte{{}, current.ManifestDigest} {
				if err := verify(expected); (err != nil) != tc.reject {
					t.Fatalf("operation rejection = %v, want %v: %v", err != nil, tc.reject, err)
				}
			}
		})
	}

	for _, tc := range []struct {
		name, insert, remove string
	}{
		{"replay progress", `insert into public.deletion_replay_state(project_id,applied_ledger_sequence,applied_ledger_hash) values('default',1,decode(repeat('21',32),'hex'))`, `delete from public.deletion_replay_state where project_id='default'`},
		{"replay hash without sequence", `insert into public.deletion_replay_state(project_id,applied_ledger_sequence,applied_ledger_hash) values('default',0,decode(repeat('21',32),'hex'))`, `delete from public.deletion_replay_state where project_id='default'`},
		{"legacy source tombstone", `insert into public.source_deletion_tombstones(project_id,source_kind,source_id,authorization_floor_digest,deleted_at) values('default','vps','vps_0000000000000001',decode(repeat('22',32),'hex'),transaction_timestamp())`, `delete from public.source_deletion_tombstones where source_id='vps_0000000000000001'`},
		{"legacy source binding", `insert into public.source_legacy_retirement_bindings(deployment_id,project_id,source_kind,source_id,operation_id,ledger_domain,ledger_sequence,ledger_entry_hash,canonical_entry,witness_proof_digest,first_installation_rid,installation) values('dp-'||repeat('a',64),'default','vps','vps_0000000000000001','legacy_origin',decode(repeat('23',32),'hex'),1,decode(repeat('24',32),'hex'),decode('01','hex'),decode(repeat('25',32),'hex'),'origin','{}'::jsonb)`, `truncate public.source_legacy_retirement_bindings`},
		{"verified legacy entry", `insert into record_platform_internal.record_deletion_verified_entries(ledger_domain,ledger_sequence,ledger_entry_hash,previous_hash,canonical_entry,entry_type,deployment_id,project_id,operation_id,actor_id,route,object_kind,object_id,token_commitment,request_fingerprint,reason_code,deletion_contract_version,release_epoch,confirmed_at_unix_microseconds,primary_head_sequence,primary_head_hash,witness_head_sequence,witness_head_hash,witness_proof_digest,maintenance_rid,maintenance_generation) values(decode(repeat('26',32),'hex'),1,sha256(convert_to('origin','UTF8')),decode(repeat('00',32),'hex'),convert_to('origin','UTF8'),'delete_commit','dp-'||repeat('a',64),'default','rpo_origin','usr_origin','record_permanent_delete','record','rec_origin',decode(repeat('27',32),'hex'),decode(repeat('28',32),'hex'),'user_confirmed',1,0,1,1,decode(repeat('29',32),'hex'),1,decode(repeat('30',32),'hex'),decode(repeat('31',32),'hex'),'origin',0)`, `truncate record_platform_internal.record_deletion_recovery_sessions, record_platform_internal.record_deletion_verified_entries`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := fixture.db.Exec(ctx, tc.insert); err != nil {
				t.Fatalf("insert legacy fact: %v", err)
			}
			defer func() {
				if _, err := fixture.db.Exec(ctx, tc.remove); err != nil {
					t.Errorf("remove legacy fixture: %v", err)
				}
			}()
			for _, expected := range [][32]byte{{}, current.ManifestDigest} {
				if err := verify(expected); err == nil {
					t.Fatal("source origin accepted legacy history")
				}
			}
			if tc.name == "verified legacy entry" {
				if _, err := fixture.db.Exec(ctx, `insert into record_platform_internal.record_deletion_recovery_sessions
					(transaction_id,backend_pid,ledger_domain,ledger_sequence,ledger_entry_hash,deployment_id,maintenance_rid,maintenance_generation)
					values(pg_current_xact_id(),pg_backend_pid(),decode(repeat('26',32),'hex'),1,sha256(convert_to('origin','UTF8')),'dp-'||repeat('a',64),'origin',0)`); err != nil {
					t.Fatalf("insert recovery session: %v", err)
				}
				if err := verify(current.ManifestDigest); err == nil {
					t.Fatal("source origin accepted a legacy recovery session")
				}
			}
		})
	}
}

// The database and roles belong to this isolated test fixture. Replacing its
// history models another valid registered chain without changing the catalog.
func replacePostgresOriginManifests(t *testing.T, ctx context.Context, db *pgxpool.Pool, manifests []AppACLManifestPersistedV1) {
	t.Helper()
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, statement := range []string{
		`alter table public.app_acl_manifest_revisions disable trigger app_acl_manifest_revisions_immutable`,
		`update public.app_acl_manifest_head set manifest_revision=null,manifest_digest=null where singleton`,
		`delete from public.app_acl_manifest_revisions where manifest_revision=3`,
		`delete from public.app_acl_manifest_revisions where manifest_revision=2`,
		`delete from public.app_acl_manifest_revisions where manifest_revision=1`,
	} {
		if _, err := tx.Exec(ctx, statement); err != nil {
			t.Fatalf("replace manifest fixture: %v", err)
		}
	}
	for _, manifest := range manifests {
		_, err := tx.Exec(ctx, `insert into public.app_acl_manifest_revisions
			(manifest_revision,migrator_catalog_role,previous_manifest_digest,canonical_migration_set,sorted_migration_set_digest,canonical_privilege_set,privilege_set_digest,manifest_digest)
			values($1,$2,$3,$4,$5,$6,$7,$8)`, manifest.ManifestRevision, manifest.MigratorCatalogRole,
			manifest.PreviousManifestDigest[:], manifest.CanonicalMigrationSet, manifest.MigrationSetDigest[:],
			manifest.CanonicalPrivilegeSet, manifest.PrivilegeSetDigest[:], manifest.ManifestDigest[:])
		if err != nil {
			t.Fatalf("insert manifest fixture: %v", err)
		}
	}
	latest := manifests[len(manifests)-1]
	if _, err := tx.Exec(ctx, `update public.app_acl_manifest_head set manifest_revision=$1,manifest_digest=$2 where singleton`, latest.ManifestRevision, latest.ManifestDigest[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `alter table public.app_acl_manifest_revisions enable trigger app_acl_manifest_revisions_immutable`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

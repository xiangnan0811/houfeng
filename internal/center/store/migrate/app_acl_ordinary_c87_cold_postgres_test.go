package migrate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/platformmigrate"
)

// Exercise the real predecessor projectors and launch registry. The same
// command bytes and receipt must survive both migration and projection.
func TestPostgresIntegrationOrdinaryComposeC87ColdUpgrade(t *testing.T) {
	for _, start := range []string{"C85_genesis", "C85_local_only", "C84_to_C85", "direct_C84"} {
		t.Run(start, func(t *testing.T) {
			ctx := context.Background()
			var fixture exactAppACLCurrentSuccessorPostgresFixture
			if start == "C85_genesis" || start == "C85_local_only" {
				fixture = newExactAppACLCurrentSuccessorPostgresFixtureWithNames(t, ctx, "houfeng_c87_test", "c87_runtime", "c87_admin", "c87_migrator", "c87_worker")
			} else {
				fixture = newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
			}
			db := fixture.openRolePool(t, ctx, fixture.migratorRole)
			roles := platformmigrate.AppRoleSetV2{CenterRuntime: fixture.runtimeRole, PlatformAdmin: fixture.adminRole, DeletionWorker: fixture.deletionWorkerRole, Migrator: fixture.migratorRole}
			activation, activationBytes, rotationBytes, _ := composeMembershipFixture(t)
			var predecessor AppACLManifestPersistedV1
			var receipt []byte
			var err error
			if start == "C85_genesis" || start == "C85_local_only" {
				predecessor, err = ConvergeOrdinaryComposeC85(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
				if err == nil {
					receipt, err = ProjectOrdinaryComposeC85MembershipV2(ctx, db, roles, activationBytes, rotationBytes, nil)
				}
			} else {
				predecessor, err = ConvergeAppACLCurrent(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker)
				if err == nil {
					receipt, err = ProjectComposeMembershipV2(ctx, db, roles, activationBytes, rotationBytes)
				}
			}
			if err != nil {
				t.Fatalf("prepare predecessor: %v", err)
			}
			center, processor := birthLaunchFixturePair(activation.DeploymentID, activation.ActivationBundleDigest, nil)
			revision := birthLaunchStage(t, ctx, db, fixture.asConvergenceFixture(), birthLaunchEncode(t, center), birthLaunchEncode(t, processor), 0)
			birthLaunchOpen(t, ctx, db, revision)
			if start == "C84_to_C85" {
				birthLaunchClose(t, ctx, db, revision)
				old := predecessor.ManifestDigest
				predecessor, err = ConvergeOrdinaryComposeC85(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, old)
				if err != nil {
					t.Fatal(err)
				}
				got, err := ProjectOrdinaryComposeC85MembershipV2(ctx, db, roles, activationBytes, rotationBytes, &old)
				if err != nil || !bytes.Equal(got, receipt) {
					t.Fatalf("C85 carry receipt changed: %v", err)
				}
				revision = birthLaunchStage(t, ctx, db, fixture.asConvergenceFixture(), birthLaunchEncode(t, center), birthLaunchEncode(t, processor), revision)
				birthLaunchOpen(t, ctx, db, revision)
			}

			seedAppACLCurrentP76IPQualityRows(t, ctx, db)
			if _, err := db.Exec(ctx, `insert into public.monitoring_instance_heartbeats
				(monitoring_instance_id, observed_at, received_at, agent_version, fingerprint, sync_batch_id, is_backfilled)
				values ('mi_p76_existing', '2026-08-30 01:02:03+00', '2026-08-30 01:02:04+00', 'v0.79.4', 'successor-a', 'batch-a', false)`); err != nil {
				t.Fatalf("seed predecessor heartbeat: %v", err)
			}
			beforeReports := readAppACLCurrentP76IPQualityRows(t, ctx, db)
			admin := fixture.openRolePool(t, ctx, roles.PlatformAdmin)
			provision := []byte(`{"namespace_id":"a0000000-0000-4000-8000-000000000001","incarnation_id":"a0000000-0000-4000-8000-000000000002","request_id":"a0000000-0000-4000-8000-000000000003","root_path":"/isolated/blob","boot_id":"a0000000-0000-4000-8000-000000000004","device":1,"root_inode":100,"digest_inode":101,"locks_inode":102,"marker_inode":103,"owner_uid":10001,"owner_gid":10001,"marker_digest":"abababababababababababababababababababababababababababababababab","marker_nonce":"a0000000-0000-4000-8000-000000000005","source_recovery_id":null}`)
			admit := []byte(`{"namespace_id":"a0000000-0000-4000-8000-000000000001","incarnation_id":"a0000000-0000-4000-8000-000000000002","request_id":"a0000000-0000-4000-8000-000000000003","marker_digest":"abababababababababababababababababababababababababababababababab"}`)
			if _, err := admin.Exec(ctx, `select public.local_blob_namespace_provision($1)`, provision); err != nil {
				t.Fatal(err)
			}
			if _, err := admin.Exec(ctx, `select public.local_blob_namespace_admit($1)`, admit); err != nil {
				t.Fatal(err)
			}
			if start == "C85_genesis" {
				for _, statement := range []string{
					`insert into public.record_drafts(draft_id,author_id,payload,payload_hash,draft_version,etag_digest,warning_at,expires_at)
					 values('rdf_legacycold','usr_legacycold','{}',decode(repeat('01',32),'hex'),1,decode(repeat('02',32),'hex'),now()+interval '1 hour',now()+interval '2 hours')`,
					`insert into public.record_attachments(attachment_id,draft_id,origin_draft_id,attachment_state,display_name,media_type,logical_size_bytes,created_by)
					 values('att_legacycold','rdf_legacycold','rdf_legacycold','created','legacy','text/plain',1,'usr_legacycold')`,
					`insert into public.attachment_uploads(upload_id,attachment_id,origin_draft_id,author_id,transport_kind,declared_size_bytes,reserved_size_bytes,temporary_object_key,temporary_object_version,temporary_object_deleted_at,expires_at)
					 values('aup_legacycold','att_legacycold','rdf_legacycold','usr_legacycold','s3',1,1,'temporary/legacy-cold','old-version',now(),now()+interval '1 hour')`,
					`insert into public.record_write_obligations(obligation_id,writer_instance,request_seq,writer_principal,project_id,origin_kind,origin_id,origin_generation,backend_kind,canonical_key,sha256_digest,size_bytes,record_id,record_epoch,registration_command,quota_settlement_id)
					 values('rwo_'||repeat('c',32),'10000000-0000-4000-8000-000000000001',1,session_user,'default','upload','aup_legacyorphan',1,'s3','sha256/'||repeat('cd',32),decode(repeat('cd',32),'hex'),1,'rec_legacyorphan',0,convert_to('{"draft_id":"rdf_legacyorphan"}','UTF8'),'rwo_'||repeat('c',32))`,
				} {
					if _, err := db.Exec(ctx, statement); err != nil {
						t.Fatalf("seed legacy predecessor: %v", err)
					}
				}
			}
			if start != "C85_genesis" {
				if _, err := db.Exec(ctx, `insert into public.record_drafts(draft_id,author_id,payload,payload_hash,draft_version,etag_digest,warning_at,expires_at)
				 values('rdf_cutover','usr_legacycold','{}',decode(repeat('01',32),'hex'),1,decode(repeat('02',32),'hex'),now()+interval '1 hour',now()+interval '2 hours')`); err != nil {
					t.Fatalf("seed standalone predecessor draft: %v", err)
				}
			}
			before := ordinaryC87ColdFacts(t, ctx, db)
			beforeManifests := ordinaryC87PriorManifests(t, ctx, db, predecessor.ManifestRevision)
			read, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err := ReadOrdinaryComposeC87SnapshotInTransaction(ctx, read)
			if err != nil || snapshot.Manifest.Head == nil || snapshot.Manifest.Head.ManifestDigest != predecessor.ManifestDigest || snapshot.LegacyC84 != (start == "direct_C84") || snapshot.LegacyC85 != (start != "direct_C84") {
				t.Fatalf("predecessor snapshot flags/head: %#v: %v", snapshot, err)
			}
			if err := read.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			wrong := predecessor.ManifestDigest
			wrong[0] ^= 1
			for name, pin := range map[string][32]byte{"unpinned": {}, "wrong_pin": wrong, "open": predecessor.ManifestDigest} {
				if _, err := ConvergeOrdinaryComposeC87(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, pin); err == nil {
					t.Fatalf("accepted %s predecessor", name)
				}
			}
			assertSingleIntValue(t, ctx, db, `select count(*)::int from public.schema_migrations where name='0087_record_deletion_s3_v2.sql'`, 0)
			birthLaunchClose(t, ctx, db, revision)
			if _, err := ConvergeOrdinaryComposeC87(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, wrong); err == nil {
				t.Fatal("accepted wrong closed predecessor pin")
			}
			if start == "C85_genesis" {
				for _, cut := range []string{"ddl", "dcl", "manifest"} {
					t.Run("rollback_"+cut, func(t *testing.T) {
						ordinaryC87AssertRollback(t, ctx, db, roles, predecessor, cut)
					})
				}
			}
			current, err := ConvergeOrdinaryComposeC87(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest)
			if err != nil {
				t.Fatalf("cold convergence: %v", err)
			}
			if current.ManifestRevision != predecessor.ManifestRevision+1 || current.PreviousManifestDigest != predecessor.ManifestDigest {
				t.Fatal("C87 did not append exactly one successor")
			}
			assertSingleIntValue(t, ctx, db, `select count(*)::int from public.schema_migrations where name='0087_record_deletion_s3_v2.sql'`, 1)
			assertSingleIntValue(t, ctx, db, `select count(*)::int from public.schema_migrations where name='0085_ordinary_compose_retained_attachment_gc.sql'`, 1)
			// Simulate interruption after the migration commit but before projection.
			pendingReplay, err := ConvergeOrdinaryComposeC87(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest)
			if err != nil || pendingReplay.ManifestDigest != current.ManifestDigest {
				t.Fatalf("committed unprojected retry: %v", err)
			}
			if _, err := ProjectOrdinaryComposeC87MembershipV2(ctx, db, roles, activationBytes, rotationBytes, nil); err == nil {
				t.Fatal("accepted unpinned carried projection")
			}
			if _, err := ProjectOrdinaryComposeC87MembershipV2(ctx, db, roles, activationBytes, rotationBytes, &wrong); err == nil {
				t.Fatal("accepted wrong projection pin")
			}
			bad := append([]byte(nil), rotationBytes...)
			bad[len(bad)-1] ^= 1
			if _, err := ProjectOrdinaryComposeC87MembershipV2(ctx, db, roles, activationBytes, bad, &predecessor.ManifestDigest); err == nil {
				t.Fatal("accepted different signed rotation")
			}
			for i := range 2 {
				got, err := ProjectOrdinaryComposeC87MembershipV2(ctx, db, roles, activationBytes, rotationBytes, &predecessor.ManifestDigest)
				if err != nil || !bytes.Equal(got, receipt) {
					t.Fatalf("projection retry %d changed receipt: %v", i, err)
				}
				replayed, err := ConvergeOrdinaryComposeC87(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest)
				if err != nil || replayed.ManifestDigest != current.ManifestDigest {
					t.Fatalf("convergence retry %d: %v", i, err)
				}
			}
			if after := ordinaryC87ColdFacts(t, ctx, db); after != before {
				t.Fatalf("upgrade changed predecessor data, database identity or signed membership\nbefore: %s\nafter: %s", before, after)
			}
			if ordinaryC87PriorManifests(t, ctx, db, predecessor.ManifestRevision) != beforeManifests {
				t.Fatal("upgrade rewrote predecessor manifests")
			}
			if readAppACLCurrentP76IPQualityRows(t, ctx, db) != beforeReports {
				t.Fatal("upgrade changed predecessor reports or children")
			}
			read, err = db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
			if err != nil {
				t.Fatal(err)
			}
			snapshot, err = ReadOrdinaryComposeC87SnapshotInTransaction(ctx, read)
			if err != nil || snapshot.LegacyC84 || snapshot.LegacyC85 || snapshot.Manifest.Head == nil || snapshot.Manifest.Head.ManifestDigest != current.ManifestDigest {
				t.Fatalf("C87 snapshot: %#v: %v", snapshot, err)
			}
			if err := read.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			runtime := fixture.openRolePool(t, ctx, roles.CenterRuntime)
			worker := fixture.openRolePool(t, ctx, roles.DeletionWorker)
			if err := AdmitOrdinaryComposeC87Runtime(ctx, runtime); err != nil {
				t.Fatal(err)
			}
			if err := AdmitOrdinaryComposeC87DeletionWorker(ctx, worker); err != nil {
				t.Fatal(err)
			}
			if err := AdmitOrdinaryComposeC85Runtime(ctx, runtime); err == nil {
				t.Fatal("C85 runtime admitted C87")
			}
			if err := AdmitOrdinaryComposeC85DeletionWorker(ctx, worker); err == nil {
				t.Fatal("C85 worker admitted C87")
			}
			if err := AdmitAppACLCurrentRuntime(ctx, runtime); err == nil {
				t.Fatal("C84 runtime admitted C87")
			}
			if err := AdmitAppACLCurrentDeletionWorker(ctx, worker); err == nil {
				t.Fatal("C84 worker admitted C87")
			}
			if _, err := db.Exec(ctx, `grant execute on function public.record_s3_purge_v2(bytea) to `+quotePostgresIdentifier(roles.CenterRuntime)); err != nil {
				t.Fatal(err)
			}
			if err := AdmitOrdinaryComposeC87Runtime(ctx, runtime); err == nil {
				t.Fatal("accepted runtime ACL drift")
			}
			if _, err := db.Exec(ctx, `revoke execute on function public.record_s3_purge_v2(bytea) from `+quotePostgresIdentifier(roles.CenterRuntime)); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, `alter table record_platform_internal.compose_membership_c87_binding disable trigger compose_membership_c87_binding_immutable`); err != nil {
				t.Fatal(err)
			}
			if err := AdmitOrdinaryComposeC87Runtime(ctx, runtime); err == nil {
				t.Fatal("accepted disabled binding proof guard")
			}
			if _, err := db.Exec(ctx, `update record_platform_internal.compose_membership_c87_binding set current_manifest=decode(repeat('01',32),'hex')`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, `alter table record_platform_internal.compose_membership_c87_binding enable trigger compose_membership_c87_binding_immutable`); err != nil {
				t.Fatal(err)
			}
			if _, err := ProjectOrdinaryComposeC87MembershipV2(ctx, db, roles, activationBytes, rotationBytes, &predecessor.ManifestDigest); err == nil {
				t.Fatal("accepted changed carried proof")
			}
			if _, err := db.Exec(ctx, `alter table record_platform_internal.compose_membership_c87_binding disable trigger compose_membership_c87_binding_immutable`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, `update record_platform_internal.compose_membership_c87_binding set current_manifest=$1`, current.ManifestDigest[:]); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(ctx, `alter table record_platform_internal.compose_membership_c87_binding enable trigger compose_membership_c87_binding_immutable`); err != nil {
				t.Fatal(err)
			}
			center.BinaryDigest[0] ^= 1
			processor.BinaryDigest[0] ^= 1
			revision = birthLaunchStage(t, ctx, db, fixture.asConvergenceFixture(), birthLaunchEncode(t, center), birthLaunchEncode(t, processor), revision)
			closedReplay, err := ConvergeOrdinaryComposeC87(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest)
			if err != nil || closedReplay.ManifestDigest != current.ManifestDigest {
				t.Fatalf("staged CLOSED retry: %v", err)
			}
			birthLaunchOpen(t, ctx, db, revision)
			openReplay, err := ConvergeOrdinaryComposeC87(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest)
			if err != nil || openReplay.ManifestDigest != current.ManifestDigest {
				t.Fatalf("bound OPEN retry: %v", err)
			}
			got, err := ProjectOrdinaryComposeC87MembershipV2(ctx, db, roles, activationBytes, rotationBytes, &predecessor.ManifestDigest)
			if err != nil || !bytes.Equal(got, receipt) {
				t.Fatalf("OPEN target replay changed receipt: %v", err)
			}
			if start == "C85_local_only" {
				assertSingleIntValue(t, ctx, db, `select count(*)::int from record_platform_internal.s3_legacy_cutover_drafts where draft_id='rdf_cutover'`, 0)
			} else if start != "C85_genesis" {
				assertSingleIntValue(t, ctx, db, `select count(*)::int from record_platform_internal.s3_legacy_cutover_drafts where draft_id='rdf_cutover'`, 1)
				tx, err := db.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				defer tx.Rollback(ctx)
				for _, statement := range []string{
					`insert into public.record_drafts(draft_id,author_id,payload,payload_hash,draft_version,etag_digest,warning_at,expires_at)
					 values('rdf_postcutover','usr_legacycold','{}',decode(repeat('01',32),'hex'),1,decode(repeat('02',32),'hex'),now()+interval '1 hour',now()+interval '2 hours')`,
					`delete from public.record_drafts where draft_id='rdf_cutover' and set_config('houfeng.s3_legacy_draft_publication','rdf_cutover:rec2_11111111111111111111111111111111',true)<>''`,
					`delete from public.record_drafts where draft_id='rdf_postcutover'`,
				} {
					if _, err := tx.Exec(ctx, statement); err != nil {
						t.Fatalf("publish cutover draft and discard fresh draft: %v", err)
					}
				}
				var blocked, cleared bool
				if err := tx.QueryRow(ctx, `select exists(select 1 from record_platform_internal.s3_legacy_cutover_records where record_id='rec2_11111111111111111111111111111111'), current_setting('houfeng.s3_legacy_draft_publication',true)=''`).Scan(&blocked, &cleared); err != nil || !blocked || !cleared {
					t.Fatalf("draft publication provenance or transaction-local cleanup: blocked=%t cleared=%t: %v", blocked, cleared, err)
				}
				if err := tx.Commit(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if start == "C85_genesis" {
				assertSingleIntValue(t, ctx, db, `select count(*)::int from record_platform_internal.s3_legacy_cutover_drafts where draft_id='rdf_legacycold'`, 1)
			}
			if start == "C85_genesis" {
				assertSingleIntValue(t, ctx, db, `select count(*)::int from record_platform_internal.s3_legacy_upload_evidence
				 where upload_id='aup_legacycold' and attachment_id='att_legacycold' and draft_id='rdf_legacycold'
				 and temporary_object_key='temporary/legacy-cold' and record_id=''`, 1)
				for _, statement := range []string{
					`delete from public.attachment_uploads where upload_id='aup_legacycold'`,
					`delete from public.record_attachments where attachment_id='att_legacycold'`,
					`delete from public.record_drafts where draft_id='rdf_legacycold'`,
				} {
					if _, err := db.Exec(ctx, statement); err != nil {
						t.Fatalf("delete legacy draft lineage: %v", err)
					}
				}
				assertSingleIntValue(t, ctx, db, `select count(*)::int from record_platform_internal.s3_legacy_upload_evidence
				 where upload_id='aup_legacycold' and attachment_id='att_legacycold' and draft_id='rdf_legacycold'
				 and temporary_object_key='temporary/legacy-cold' and record_id=''`, 1)
				assertSingleIntValue(t, ctx, db, `select count(*)::int from record_platform_internal.s3_legacy_upload_evidence
				 where upload_id='aup_legacyorphan' and draft_id='rdf_legacyorphan' and temporary_object_key='' and record_id='rec_legacyorphan'`, 1)
				if _, err := db.Exec(ctx, `select record_platform_internal.s3_legacy_issuance_guard('rec_legacyorphan')`); err == nil {
					t.Fatal("lost orphaned legacy upload obligation")
				}
				if _, err := db.Exec(ctx, `select record_platform_internal.s3_legacy_issuance_guard('rec_unrelated')`); err != nil {
					t.Fatalf("legacy evidence blocked unrelated record: %v", err)
				}
			}
			assertSingleIntValue(t, ctx, db, `select count(*)::int from public.app_acl_manifest_revisions`, int(current.ManifestRevision))
		})
	}
}

func TestPostgresIntegrationOrdinaryComposeC87RejectsProtectedPredecessor(t *testing.T) {
	for _, state := range []string{"missing_launch", "source", "birth"} {
		t.Run(state, func(t *testing.T) {
			ctx := context.Background()
			fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
			db := fixture.openRolePool(t, ctx, fixture.migratorRole)
			roles := platformmigrate.AppRoleSetV2{CenterRuntime: fixture.runtimeRole, PlatformAdmin: fixture.adminRole, DeletionWorker: fixture.deletionWorkerRole, Migrator: fixture.migratorRole}
			predecessor, err := ConvergeOrdinaryComposeC85(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
			if err != nil {
				t.Fatal(err)
			}
			activation, activationBytes, rotationBytes, _ := composeMembershipFixture(t)
			if _, err := ProjectOrdinaryComposeC85MembershipV2(ctx, db, roles, activationBytes, rotationBytes, nil); err != nil {
				t.Fatal(err)
			}
			if state != "missing_launch" {
				center, processor := birthLaunchFixturePair(activation.DeploymentID, activation.ActivationBundleDigest, nil)
				revision := birthLaunchStage(t, ctx, db, fixture.asConvergenceFixture(), birthLaunchEncode(t, center), birthLaunchEncode(t, processor), 0)
				birthLaunchOpen(t, ctx, db, revision)
				birthLaunchClose(t, ctx, db, revision)
			}
			switch state {
			case "source":
				_, err = db.Exec(ctx, `insert into public.source_authority_admission(singleton,deployment_id,witness_domain_id,witness_system_identifier,witness_database_oid,witness_database_name,witness_identity_epoch,generation,mode) values(true,'dp-'||repeat('a',64),'rd-'||repeat('b',64),'1',1,'source_fixture',1,1,'active')`)
			case "birth":
				_, err = db.Exec(ctx, `insert into record_platform_internal.record_birth_lineage(singleton,authority_id,lineage_id) values(true,'rd-'||repeat('b',64),'bl-'||repeat('c',64))`)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := ConvergeOrdinaryComposeC87(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, predecessor.ManifestDigest); err == nil {
				t.Fatalf("accepted %s predecessor", state)
			}
			assertSingleIntValue(t, ctx, db, `select count(*)::int from public.schema_migrations where name='0087_record_deletion_s3_v2.sql'`, 0)
			assertSingleIntValue(t, ctx, db, `select count(*)::int from public.app_acl_manifest_revisions`, 1)
		})
	}
}

func ordinaryC87PriorManifests(t *testing.T, ctx context.Context, db *pgxpool.Pool, revision uint64) string {
	t.Helper()
	var manifests string
	if err := db.QueryRow(ctx, `select jsonb_agg(to_jsonb(r) order by manifest_revision)::text from public.app_acl_manifest_revisions r where manifest_revision <= $1`, int64(revision)).Scan(&manifests); err != nil {
		t.Fatal(err)
	}
	return manifests
}

func ordinaryC87ColdFacts(t *testing.T, ctx context.Context, db *pgxpool.Pool) string {
	t.Helper()
	var facts string
	if err := db.QueryRow(ctx, `select jsonb_build_object(
		'database', current_database(), 'database_oid', (select oid from pg_database where datname=current_database()),
		'membership', (select jsonb_agg(to_jsonb(m) order by m.instance_id) from public.deployment_membership m),
		'contract', (select to_jsonb(c) from public.deployment_contract_state c),
		'transition', (select to_jsonb(t) from record_platform_internal.compose_membership_transition t),
		'assets', (select jsonb_agg(to_jsonb(v) order by v.vps_id) from public.vps_assets v),
		'instances', (select jsonb_agg(to_jsonb(i) order by i.monitoring_instance_id) from public.monitoring_instances i),
		'heartbeats', (select jsonb_agg(to_jsonb(h) order by h.id) from public.monitoring_instance_heartbeats h),
		'namespaces', (select jsonb_agg(to_jsonb(n) order by n.namespace_id) from public.local_blob_namespaces n),
		'incarnations', (select jsonb_agg(to_jsonb(n) order by n.incarnation_id) from public.local_blob_namespace_incarnations n)
	)::text`).Scan(&facts); err != nil {
		t.Fatalf("read preserved facts: %v", err)
	}
	return facts
}

func ordinaryC87AssertRollback(t *testing.T, ctx context.Context, db *pgxpool.Pool, roles platformmigrate.AppRoleSetV2, predecessor AppACLManifestPersistedV1, cut string) {
	t.Helper()
	injected := errors.New("C87 rollback cutpoint")
	deps := defaultAppACLCurrentConvergenceDependencies()
	deps.ordinaryC87 = true
	deps.ordinaryPredecessor = &predecessor.ManifestDigest
	reached := false
	switch cut {
	case "ddl":
		apply := deps.applyPending
		deps.applyPending = func(ctx context.Context, tx pgx.Tx, sources migrationSourceSnapshot, applied []MigrationChecksumEntry) error {
			if err := apply(ctx, tx, sources, applied); err != nil {
				return err
			}
			var present bool
			if err := tx.QueryRow(ctx, `select to_regclass('record_platform_internal.s3_purge_targets') is not null`).Scan(&present); err != nil || !present {
				return fmt.Errorf("DDL cutpoint missing target: %v", err)
			}
			reached = true
			return injected
		}
	case "dcl":
		apply := deps.applyDCL
		deps.applyDCL = func(ctx context.Context, tx pgx.Tx, contract appACLEffectiveCatalogContract) error {
			if err := apply(ctx, tx, contract); err != nil {
				return err
			}
			reached = true
			return injected
		}
	case "manifest":
		insert := deps.insertSuccessor
		deps.insertSuccessor = func(ctx context.Context, tx pgx.Tx, previous AppACLManifestPersistedV1, sources, privileges []byte) (AppACLManifestPersistedV1, error) {
			manifest, err := insert(ctx, tx, previous, sources, privileges)
			if err != nil {
				return manifest, err
			}
			reached = true
			return manifest, injected
		}
	}
	before := ordinaryC87ColdFacts(t, ctx, db)
	beforeManifests := ordinaryC87PriorManifests(t, ctx, db, predecessor.ManifestRevision)
	_, err := convergeAppACLCurrentWithDependencies(ctx, db.BeginTx, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, ordinaryComposeC87MigrationFS{}, ordinaryComposeC87Fragments(), deps)
	if !reached || !errors.Is(err, injected) {
		t.Fatalf("%s rollback cutpoint reached=%v: %v", cut, reached, err)
	}
	if ordinaryC87ColdFacts(t, ctx, db) != before || ordinaryC87PriorManifests(t, ctx, db, predecessor.ManifestRevision) != beforeManifests {
		t.Fatal("rollback changed data, signed membership or predecessor manifest")
	}
	var head []byte
	if err := db.QueryRow(ctx, `select manifest_digest from public.app_acl_manifest_head where singleton`).Scan(&head); err != nil || !bytes.Equal(head, predecessor.ManifestDigest[:]) {
		t.Fatalf("rollback changed predecessor head: %v", err)
	}
	assertSingleIntValue(t, ctx, db, `select count(*)::int from public.schema_migrations where name='0087_record_deletion_s3_v2.sql'`, 0)
	assertSingleIntValue(t, ctx, db, `select count(*)::int from public.app_acl_manifest_revisions`, int(predecessor.ManifestRevision))
	var absent bool
	if err := db.QueryRow(ctx, `select to_regclass('record_platform_internal.s3_purge_targets') is null`).Scan(&absent); err != nil || !absent {
		t.Fatalf("rollback retained C87 DDL: %v", err)
	}
	worker := roles.DeletionWorker
	var granted bool
	if err := db.QueryRow(ctx, `select has_function_privilege($1,'record_platform_internal.c85_retained_local_owner(text)','EXECUTE')`, worker).Scan(&granted); err != nil || granted {
		t.Fatalf("rollback changed predecessor worker ACL: %v", err)
	}
}

//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	witnessMigrations "houfeng/db/deletionwitness/migrations"
	appMigrations "houfeng/db/migrations"
	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/sourceretirement"
)

// These cases use separate owned APP and W2 databases. The APP is seeded at
// the already-projected, closed C85 boundary; the complete shipped C85 SQL and
// its bootstrap installer are used. W2 enrollment, capture, recovery binding,
// finalization and sealing use direct restricted principals.
func TestPostgresIntegrationSourceRestoreRetirementReconcile(t *testing.T) {
	if os.Getenv("HOUFENG_POSTGRES_INTEGRATION") != "1" {
		t.Skip("PostgreSQL integration not enabled")
	}
	if os.Getenv("HOUFENG_RECORD_PLATFORM_EPHEMERAL_OWNER") == "" || os.Getenv("HOUFENG_RECORDS_RUN_ID") == "" {
		t.Fatal("owned PostgreSQL integration runner required")
	}
	for _, mode := range []string{"zero_head", "mixed", "partial_w2", "mismatch", "pin_conflict", "open_admission"} {
		t.Run(mode, func(t *testing.T) { testSourceRestoreReconcilePostgres(t, mode) })
	}
}

type reconcilePGSource struct {
	id, retirement       string
	fingerprint, barrier [32]byte
	key                  sourceretirement.SourceKey
}

func testSourceRestoreReconcilePostgres(t *testing.T, mode string) {
	ctx := context.Background()
	var nonce [6]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	suffix := hex.EncodeToString(nonce[:])
	roleNames := []string{"ko_" + suffix, "kr_" + suffix, "kp_" + suffix, "kc_" + suffix, "kx_" + suffix}
	password := "fixture-" + suffix
	// The databases must disappear before their cluster-wide roles.
	t.Cleanup(func() {
		cfg, err := pgxpool.ParseConfig(os.Getenv("HOUFENG_DELETION_WITNESS_DATABASE_URL"))
		if err != nil {
			t.Error(err)
			return
		}
		pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
		if err != nil {
			t.Error(err)
			return
		}
		defer pool.Close()
		for _, role := range roleNames {
			if _, err := pool.Exec(context.Background(), "drop role "+pgx.Identifier{role}.Sanitize()); err != nil {
				t.Errorf("drop fixture role: %v", err)
			}
		}
	})
	newDB := func(env, prefix string) (*pgxpool.Pool, *pgxpool.Config) {
		t.Helper()
		cfg, err := pgxpool.ParseConfig(os.Getenv(env))
		if err != nil || cfg.ConnConfig.User != "postgres" {
			t.Fatal("invalid owned bootstrap URL")
		}
		admin, err := pgxpool.NewWithConfig(ctx, cfg.Copy())
		if err != nil {
			t.Fatal(err)
		}
		name := prefix + suffix
		if _, err = admin.Exec(ctx, "create database "+pgx.Identifier{name}.Sanitize()); err != nil {
			t.Fatal(err)
		}
		cfg.ConnConfig.Database = name
		pool, err := pgxpool.NewWithConfig(ctx, cfg.Copy())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			pool.Close()
			if _, err := admin.Exec(context.Background(), "drop database "+pgx.Identifier{name}.Sanitize()); err != nil {
				t.Errorf("drop fixture database: %v", err)
			}
			admin.Close()
		})
		return pool, cfg
	}
	app, _ := newDB("HOUFENG_DATABASE_URL", "ka_")
	target, targetCfg := newDB("HOUFENG_DELETION_LEDGER_DATABASE_URL", "kt_")
	w2, w2cfg := newDB("HOUFENG_DELETION_WITNESS_DATABASE_URL", "kw_")
	exec := func(pool *pgxpool.Pool, sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("fixture SQL: %v", err)
		}
	}
	for i, role := range roleNames {
		attribute := "login"
		if i == 0 {
			attribute = "nologin"
		}
		var sql string
		if err := w2.QueryRow(ctx, "select format('create role %I "+attribute+" noinherit nosuperuser nocreatedb nocreaterole noreplication nobypassrls password %L',$1::text,$2::text)", role, password).Scan(&sql); err != nil {
			t.Fatal(err)
		}
		exec(w2, sql)
	}
	predecessor := fstest.MapFS{}
	for _, name := range []string{"0001_create_full_witness.sql", "0002_source_retirement_authority.sql"} {
		raw, err := witnessMigrations.FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		predecessor[name] = &fstest.MapFile{Data: raw}
	}
	if err := platformmigrate.Apply(ctx, w2, predecessor); err != nil {
		t.Fatal(err)
	}
	roles := platformmigrate.SourceAuthorityRoles{Owner: roleNames[0], Reader: roleNames[1], Producer: roleNames[2], Provisioner: roleNames[3]}
	if _, err := platformmigrate.ProvisionSourceAuthority(ctx, w2, roles); err != nil {
		t.Fatal(err)
	}
	wid, err := platformmigrate.ConvergeSourceRecoveryAuthority(ctx, w2, roles)
	if err != nil {
		t.Fatal(err)
	}
	if err := platformmigrate.Apply(ctx, app, appMigrations.FS); err != nil {
		t.Fatal(err)
	}
	aid, err := platformmigrate.ProvisionPostgresDomainIdentity(ctx, app, platformmigrate.DomainKindApplication)
	if err != nil {
		t.Fatal(err)
	}
	if err := platformmigrate.Apply(ctx, target, appMigrations.FS); err != nil {
		t.Fatal(err)
	}
	tid, err := platformmigrate.ProvisionPostgresDomainIdentity(ctx, target, platformmigrate.DomainKindApplication)
	if err != nil {
		t.Fatal(err)
	}
	domain := func(d platformmigrate.DomainIdentity) sourceretirement.DomainIdentity {
		return sourceretirement.DomainIdentity{ID: d.ID, SystemIdentifier: d.PostgresSystemIdentifier, DatabaseOID: d.DatabaseOID, DatabaseName: d.DatabaseName, Epoch: uint64(d.IdentityEpoch)}
	}
	witnessID, appID, targetID := domain(wid), domain(aid), domain(tid)
	targetID.ID, targetID.Epoch = appID.ID, appID.Epoch+1
	if appID.SystemIdentifier == targetID.SystemIdentifier || appID.SystemIdentifier == witnessID.SystemIdentifier || targetID.SystemIdentifier == witnessID.SystemIdentifier {
		t.Fatal("APP, target and W2 must be physically distinct")
	}
	login := func(role string) *pgxpool.Pool {
		t.Helper()
		cfg := w2cfg.Copy()
		cfg.ConnConfig.User, cfg.ConnConfig.Password = role, password
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pool.Close)
		return pool
	}
	reader, producer, provision := login(roles.Reader), login(roles.Producer), login(roles.Provisioner)
	deployment := "dp-" + strings.Repeat("a", 64)
	exec(provision, `select public.source_application_enroll($1,$2,$3,$4::oid,$5,$6)`, deployment, aid.ID, aid.PostgresSystemIdentifier, aid.DatabaseOID, aid.DatabaseName, aid.IdentityEpoch)
	exec(provision, `select public.source_enrollment_credentials($1,$2,$3,$4)`, []string{"runtime", "admin", "worker", "migrator", "producer"}, []string{"app_runtime", "app_admin", "app_worker", "app_migrator", roles.Producer}, [][]byte{bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32), bytes.Repeat([]byte{3}, 32), bytes.Repeat([]byte{4}, 32), bytes.Repeat([]byte{5}, 32)}, [][]byte{bytes.Repeat([]byte{11}, 32), bytes.Repeat([]byte{12}, 32), bytes.Repeat([]byte{13}, 32), bytes.Repeat([]byte{14}, 32), bytes.Repeat([]byte{15}, 32)})
	exec(provision, `select public.source_application_activate($1)`, bytes.Repeat([]byte{7}, 32))
	authority := func(pool *pgxpool.Pool) *sourceretirement.Authority {
		t.Helper()
		a, err := sourceretirement.NewAuthority(pool, witnessID)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	pa, wa, pra := authority(producer), authority(reader), authority(provision)
	scope, err := recordauth.NormalizeVisibilityScope(recordauth.VisibilityScope{Version: recordauth.VisibilityScopeVersionV1, Kind: recordauth.VisibilityKindProject, ProjectID: recordauth.ProjectIDDefault, PolicyVersion: recordauth.PolicyVersionV1, PolicyRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	makeSource := func(n int) reconcilePGSource {
		id := fmt.Sprintf("vps_%016x", n)
		retirement := fmt.Sprintf("retire_%d", n)
		return reconcilePGSource{id: id, retirement: retirement, fingerprint: sha256.Sum256([]byte("request " + retirement)), barrier: sha256.Sum256([]byte("barrier " + retirement)), key: sourceretirement.SourceKey{DeploymentID: deployment, ProjectID: recordauth.ProjectIDDefault, Kind: recordauth.SourceKindVPS, ID: id}}
	}
	s1, s2, s3, unknown := makeSource(1), makeSource(2), makeSource(3), makeSource(4)
	prepare := func(s reconcilePGSource) {
		t.Helper()
		if _, err := pa.Prepare(ctx, s.key, s.retirement, s.fingerprint); err != nil {
			t.Fatal(err)
		}
	}
	prepare(s1)
	if mode != "zero_head" {
		// Prepare order differs from the eventual terminal order; one source has
		// an earlier failed attempt which must not become an unknown guard.
		failed := s2
		failed.retirement = "retire_2_failed"
		failed.fingerprint = sha256.Sum256([]byte("failed request"))
		prepare(failed)
		prepare(s2)
		prepare(s3)
		prepare(unknown)
		extra := unknown
		extra.retirement = "retire_4_extra"
		extra.fingerprint = sha256.Sum256([]byte("second unknown request"))
		prepare(extra)
		if _, err := pa.Append(ctx, s3.retirement, s3.barrier, scope, scope); err != nil {
			t.Fatal(err)
		}
	}
	inv, err := wa.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	capture := sourceretirement.RecoveryCapture{CaptureID: "12345678-1234-4234-8234-123456789abc", Generation: 1, DeploymentID: deployment, Witness: witnessID, Application: appID, Purpose: "final_transfer", ManifestDigest: sha256.Sum256([]byte("manifest")), CiphertextDigest: sha256.Sum256([]byte("ciphertext")), StoppedWriterDigest: sha256.Sum256([]byte("stopped")), InventoryDigest: sha256.Sum256([]byte("inventory"))}
	capture, err = pra.RegisterRecoveryCapture(ctx, capture, inv)
	if err != nil {
		t.Fatal(err)
	}
	rr := pgx.Identifier{roleNames[4]}.Sanitize()
	exec(w2, "grant usage on schema public to "+rr)
	for _, table := range sourceRestoreRecoveryTables {
		exec(w2, "grant select on "+table+" to "+rr)
	}
	for _, function := range sourceRestoreRecoveryFunctions {
		exec(w2, "grant execute on function "+function+" to "+rr)
	}
	if err := pra.BindPrincipal(ctx, roleNames[4], "recovery", 2, "recovery_case"); err != nil {
		t.Fatal(err)
	}
	endpoint := sha256.Sum256([]byte("endpoint"))
	if _, err := pra.BeginExactRecovery(ctx, "recovery_case", endpoint, roleNames[4], capture, targetID); err != nil {
		t.Fatal(err)
	}
	recovery := authority(login(roleNames[4]))

	// Install the complete immutable migration, rather than reproducing its SQL.
	migration, err := appMigrations.SourceRecoveryFS.ReadFile("source_recovery/0085_source_compose_recovery.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(target, string(migration))
	exec(target, `alter table public.record_platform_domain_identity disable trigger rp_domain_identity_immutable`)
	exec(target, `update public.record_platform_domain_identity set domain_id=$1,identity_epoch=$2`, targetID.ID, targetID.Epoch)
	exec(target, `alter table public.record_platform_domain_identity enable trigger rp_domain_identity_immutable`)
	exec(target, `insert into public.source_authority_admission(singleton,deployment_id,witness_domain_id,witness_system_identifier,witness_database_oid,witness_database_name,witness_identity_epoch,generation,mode,recovery_id) values(true,$1,$2,$3,$4,$5,$6,2,'closed','recovery_case')`, deployment, witnessID.ID, witnessID.SystemIdentifier, witnessID.DatabaseOID, witnessID.DatabaseName, witnessID.Epoch)
	exec(target, `insert into record_platform_internal.record_birth_launch_state(singleton,revision,opened,manifest_digest,runtime_principal,worker_principal,center_binding,processor_binding) values(true,1,false,decode(repeat('01',32),'hex'),'app_runtime','app_worker',decode('01','hex'),decode('02','hex'))`)
	jsonDomain := func(d sourceretirement.DomainIdentity) map[string]any {
		return map[string]any{"id": d.ID, "system_identifier": d.SystemIdentifier, "database_oid": d.DatabaseOID, "database_name": d.DatabaseName, "epoch": d.Epoch}
	}
	manifest := sha256.Sum256([]byte("previous manifest"))
	begin, err := json.Marshal(map[string]any{"recovery_id": "recovery_case", "deployment_id": deployment, "capture_id": capture.CaptureID, "capture_purpose": capture.Purpose, "previous_generation": capture.Generation, "generation": capture.Generation + 1, "previous_application": jsonDomain(appID), "target_application": jsonDomain(targetID), "witness": jsonDomain(witnessID), "endpoint_digest": hex.EncodeToString(endpoint[:]), "archive_manifest_digest": hex.EncodeToString(capture.ManifestDigest[:]), "archive_ciphertext_digest": hex.EncodeToString(capture.CiphertextDigest[:]), "stopped_writer_digest": hex.EncodeToString(capture.StoppedWriterDigest[:]), "inventory_digest": hex.EncodeToString(capture.InventoryDigest[:]), "previous_manifest_digest": hex.EncodeToString(manifest[:]), "prepare_high_water": capture.PrepareHighWater, "prepare_count": capture.PrepareCount, "prepare_digest": hex.EncodeToString(capture.PrepareDigest[:]), "terminal_sequence": capture.TerminalSequence, "terminal_hash": hex.EncodeToString(capture.TerminalHash[:])})
	if err != nil {
		t.Fatal(err)
	}
	exec(target, `insert into record_platform_internal.source_compose_recovery_anchor(request,previous_identity,previous_admission,previous_launch,previous_manifest,previous_migrations) select $1::jsonb,'{}'::jsonb,to_jsonb(s)||'{"generation":1,"recovery_id":null}'::jsonb,'{}'::jsonb,$2,$2 from public.source_authority_admission s`, string(begin), manifest[:])
	barrier := func(s reconcilePGSource, digest [32]byte) {
		t.Helper()
		exec(target, `insert into public.source_retirement_barriers(project_id,source_kind,source_id,deployment_id,retirement_id,origin_generation,request_fingerprint,actor_id,expected_source_revision,last_live,final_floor,barrier_digest) values('default','vps',$1,$2,$3,1,$4,'usr_fixture',$5,$6,$6,$7)`, s.id, deployment, s.retirement, s.fingerprint[:], []byte("revision"), scope.CanonicalBytes(), digest[:])
		exec(target, `insert into public.source_retirement_outbox(retirement_id,barrier_digest) values($1,$2)`, s.retirement, digest[:])
	}
	barrier(s1, s1.barrier)
	if mode != "zero_head" {
		barrier(s2, s2.barrier)
		b3 := s3.barrier
		if mode == "mismatch" {
			b3[0] ^= 1
		}
		barrier(s3, b3)
		// Retain an original-generation pin exactly as it existed before restore.
		canonical, err := sourceretirement.EncodeTerminal(inv.Terminals[0])
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(canonical)
		exec(target, `insert into public.source_retirement_pins(project_id,source_kind,source_id,installed_generation,retirement_id,origin_generation,barrier_digest,canonical_terminal,terminal_hash,terminal_sequence) values('default','vps',$1,1,$2,1,$3,$4,$5,1)`, s3.id, s3.retirement, s3.barrier[:], canonical, hash[:])
	}
	if mode == "partial_w2" {
		if _, err := recovery.Finalize(ctx, "recovery_case", s2.retirement, s2.barrier, scope, scope); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "pin_conflict" {
		exec(target, `insert into public.source_retirement_pins(project_id,source_kind,source_id,installed_generation,retirement_id,origin_generation,barrier_digest,canonical_terminal,terminal_hash,terminal_sequence) values('default','vps',$1,2,$2,1,$3,decode('01','hex'),decode(repeat('01',32),'hex'),1)`, s2.id, s2.retirement, s2.barrier[:])
	}
	if mode == "open_admission" {
		exec(target, `update public.source_authority_admission set mode='active' where singleton`)
	}
	conn, err := pgx.ConnectConfig(ctx, targetCfg.ConnConfig.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	p := sourceRestorePrepared{RecoveryID: "recovery_case"}
	_, err = sourceRestoreReconcile(ctx, conn, p, wa, recovery, capture, begin)
	if mode == "mismatch" || mode == "pin_conflict" || mode == "open_admission" {
		if err == nil {
			t.Fatal("contradictory recovery accepted")
		}
		var count int
		if e := target.QueryRow(ctx, `select count(*) from public.source_retirement_pins where installed_generation=2`).Scan(&count); e != nil {
			t.Fatal(e)
		}
		want := 0
		if mode == "pin_conflict" {
			want = 1
		}
		if count != want {
			t.Fatalf("partial pin transaction: got %d want %d", count, want)
		}
		if mode != "pin_conflict" {
			after, e := wa.Inventory(ctx)
			if e != nil {
				t.Fatal(e)
			}
			if after.State.HeadSequence != capture.TerminalSequence || len(after.Unknowns) != 0 {
				t.Fatalf("refusal advanced W2: head=%d unknowns=%d", after.State.HeadSequence, len(after.Unknowns))
			}
		}
		return
	}
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if _, err := sourceRestoreReconcile(ctx, conn, p, wa, recovery, capture, begin); err != nil {
		t.Fatalf("reconcile after APP commit: %v", err)
	}
	wrongCapture := capture
	wrongCapture.PrepareDigest[0] ^= 1
	if _, err := sourceRestoreReconcile(ctx, conn, p, wa, recovery, wrongCapture, begin); err == nil {
		t.Fatal("contradictory captured prepare digest accepted")
	}
	wrongCapture = capture
	wrongCapture.TerminalHash[0] ^= 1
	if _, err := sourceRestoreReconcile(ctx, conn, p, wa, recovery, wrongCapture, begin); err == nil {
		t.Fatal("contradictory captured terminal hash accepted")
	}
	want := 1
	if mode != "zero_head" {
		want = 3
	}
	var pins int
	if err := target.QueryRow(ctx, `select count(*) from public.source_retirement_pins where installed_generation=2`).Scan(&pins); err != nil || pins != want {
		t.Fatalf("pins=%d want=%d error=%v", pins, want, err)
	}
	if mode != "zero_head" {
		var oldPin int
		if err := target.QueryRow(ctx, `select count(*) from public.source_retirement_pins where installed_generation=1 and retirement_id=$1 and barrier_digest=$2 and terminal_sequence=1`, s3.retirement, s3.barrier[:]).Scan(&oldPin); err != nil || oldPin != 1 {
			t.Fatalf("original pin count=%d error=%v", oldPin, err)
		}
		var sequence int64
		if err := target.QueryRow(ctx, `select terminal_sequence from public.source_retirement_pins where installed_generation=2 and retirement_id=$1`, s3.retirement).Scan(&sequence); err != nil || sequence != 1 {
			t.Fatalf("captured terminal sequence=%d error=%v", sequence, err)
		}
		var unknownCount int
		if err := target.QueryRow(ctx, `select count(*) from public.source_retirement_coverage_unknown where recovery_id='recovery_case' and prepare_ids=array['retire_4','retire_4_extra']`).Scan(&unknownCount); err != nil || unknownCount != 1 {
			t.Fatalf("unknown guards=%d error=%v", unknownCount, err)
		}
		var failedUnknown int
		if err := w2.QueryRow(ctx, `select count(*) from public.source_retirement_unknown where retirement_id='retire_2_failed'`).Scan(&failedUnknown); err != nil || failedUnknown != 0 {
			t.Fatalf("failed attempt marked unknown=%d error=%v", failedUnknown, err)
		}
	}
	// The handoff and its namespace/incarnation are committed together, as in
	// the real handoff, so the deferred current-incarnation FK is enforced.
	namespaceDigest := sha256.Sum256([]byte("namespace"))
	tx, err := target.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, statement := range []string{
		`insert into public.local_blob_namespaces(namespace_id,root_path,current_incarnation_id,admission_state,provision_request_id,provision_command,source_recovery_id) values('00000000-0000-0000-0000-000000000101','/recovery-fixture','00000000-0000-0000-0000-000000000102','closed','00000000-0000-0000-0000-000000000103',decode('01','hex'),'recovery_case')`,
		`insert into public.local_blob_namespace_incarnations(namespace_id,incarnation_id,boot_id,filesystem_device,root_inode,digest_inode,locks_inode,marker_inode,owner_uid,owner_gid,marker_digest,marker_nonce) values('00000000-0000-0000-0000-000000000101','00000000-0000-0000-0000-000000000102','00000000-0000-0000-0000-000000000104',1,1,2,3,4,10002,10002,decode(repeat('11',32),'hex'),'00000000-0000-0000-0000-000000000105')`,
	} {
		if _, err := tx.Exec(ctx, statement); err != nil {
			t.Fatalf("namespace fixture: %v", err)
		}
	}
	if _, err := tx.Exec(ctx, `insert into record_platform_internal.source_compose_recovery_namespace(recovery_id,namespace_id,incarnation_id,request_id,root_path,provision_command,handoff_digest) values('recovery_case','00000000-0000-0000-0000-000000000101','00000000-0000-0000-0000-000000000102','00000000-0000-0000-0000-000000000103','/recovery-fixture',decode('01','hex'),$1)`, namespaceDigest[:]); err != nil {
		t.Fatalf("namespace handoff: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit namespace handoff: %v", err)
	}
	status, err := recovery.SealCoverage(ctx, "recovery_case", namespaceDigest)
	if err != nil {
		t.Fatalf("seal: %v", err)
	}
	if err := sourceRestoreVerifyCoverage(ctx, conn, p, wa, capture, begin, status); err != nil {
		t.Fatalf("sealed replay: %v", err)
	}
	if status.TerminalHash == nil {
		t.Fatal("sealed status has no terminal hash")
	}
	wrong := status
	bad := *status.TerminalHash
	bad[0] ^= 1
	wrong.TerminalHash = &bad
	if err := sourceRestoreVerifyCoverage(ctx, conn, p, wa, capture, begin, wrong); err == nil {
		t.Fatal("contradictory sealed head accepted")
	}
	// Simulate corrupted durable APP evidence after sealing; the production
	// immutable trigger is restored before the read-only replay verification.
	tx, err = target.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `alter table public.source_retirement_pins disable trigger source_retirement_pins_immutable`); err != nil {
		t.Fatal(err)
	}
	if tag, err := tx.Exec(ctx, `update public.source_retirement_pins set terminal_hash=decode(repeat('ff',32),'hex') where retirement_id=$1 and installed_generation=2`, s1.retirement); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("corrupt existing pin: rows=%d error=%v", tag.RowsAffected(), err)
	}
	if _, err := tx.Exec(ctx, `alter table public.source_retirement_pins enable trigger source_retirement_pins_immutable`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := sourceRestoreVerifyCoverage(ctx, conn, p, wa, capture, begin, status); err == nil {
		t.Fatal("sealed coverage accepted a contradictory existing pin")
	}
}

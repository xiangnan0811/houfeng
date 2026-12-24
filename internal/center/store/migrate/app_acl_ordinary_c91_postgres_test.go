package migrate

import (
	"context"
	"testing"

	"houfeng/internal/center/platformmigrate"
)

func TestPostgresIntegrationOrdinaryComposeC91Genesis(t *testing.T) {
	ctx := context.Background()
	fixture := newExactAppACLCurrentSuccessorPostgresFixture(t, ctx)
	db := fixture.openRolePool(t, ctx, fixture.migratorRole)
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: fixture.runtimeRole, PlatformAdmin: fixture.adminRole, DeletionWorker: fixture.deletionWorkerRole, Migrator: fixture.migratorRole}
	manifest, err := ConvergeOrdinaryComposeC91(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
	if err != nil {
		t.Fatal(err)
	}
	runtime := fixture.openRolePool(t, ctx, roles.CenterRuntime)
	worker := fixture.openRolePool(t, ctx, roles.DeletionWorker)
	if err := AdmitOrdinaryComposeC91Runtime(ctx, runtime); err != nil {
		t.Fatal(err)
	}
	if err := AdmitOrdinaryComposeC91DeletionWorker(ctx, worker); err != nil {
		t.Fatal(err)
	}
	if err := AdmitOrdinaryComposeC90Runtime(ctx, runtime); err == nil {
		t.Fatal("C90 admitted C91")
	}
	for _, tc := range []struct {
		role, privilege string
		want            bool
	}{
		{roles.CenterRuntime, "SELECT", true}, {roles.CenterRuntime, "INSERT", true},
		{roles.CenterRuntime, "UPDATE", true}, {roles.CenterRuntime, "DELETE", true},
		{roles.CenterRuntime, "TRUNCATE", false}, {roles.PlatformAdmin, "SELECT", false},
		{roles.DeletionWorker, "SELECT", false}, {roles.DeletionWorker, "DELETE", false},
	} {
		var got bool
		if err := db.QueryRow(ctx, `select pg_catalog.has_table_privilege($1,'public.telemetry_windows',$2)`, tc.role, tc.privilege).Scan(&got); err != nil || got != tc.want {
			t.Fatalf("%s %s: %t, %v", tc.role, tc.privilege, got, err)
		}
	}
	if _, err := db.Exec(ctx, `insert into public.vps_assets (vps_id,display_name,lifecycle_status,usage_status,renewal_decision) values ('vps_c91','test','active','in_use','keep');
        insert into public.monitoring_instances (monitoring_instance_id,display_name,region,city,provider,lifecycle_status,monitoring_status,binding_status,vps_id,labels,note) values ('mi_c91','test','','','','已接入','启用','未绑定','vps_c91','{}','')`); err != nil {
		t.Fatal(err)
	}
	var publicOrGrantable bool
	if err := db.QueryRow(ctx, `select exists (select 1 from pg_catalog.pg_class c cross join lateral pg_catalog.aclexplode(coalesce(c.relacl,pg_catalog.acldefault('r',c.relowner))) a where c.oid='public.telemetry_windows'::regclass and (a.grantee=0 or (a.grantee=(select oid from pg_catalog.pg_roles where rolname=$1) and a.is_grantable)))`, roles.CenterRuntime).Scan(&publicOrGrantable); err != nil || publicOrGrantable {
		t.Fatalf("unexpected PUBLIC or grantable table access: %v", err)
	}
	if _, err := runtime.Exec(ctx, `insert into public.telemetry_windows values ('mi_c91','host','2025-01-01T00:00:00Z',300,'{}'); update public.telemetry_windows set payload='{"N":2}' where monitoring_instance_id='mi_c91'; insert into public.telemetry_windows values ('mi_c91','heartbeat','2025-01-01T00:00:00Z',3600,'{}'); delete from public.telemetry_windows where kind='heartbeat'`); err != nil {
		t.Fatal(err)
	}
	drift, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drift.Exec(ctx, `alter table public.telemetry_windows drop constraint telemetry_windows_kind_check`); err != nil {
		t.Fatal(err)
	}
	if err := verifyOrdinaryComposeC91Catalog(ctx, drift, roles.Migrator); err == nil {
		t.Fatal("accepted missing telemetry constraint")
	}
	if err := drift.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	drift, err = db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := drift.Exec(ctx, `drop index public.idx_telemetry_windows_retention`); err != nil {
		t.Fatal(err)
	}
	if err := verifyOrdinaryComposeC91Catalog(ctx, drift, roles.Migrator); err == nil {
		t.Fatal("accepted missing retention index")
	}
	if err := drift.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`insert into public.telemetry_windows values ('mi_c91','bad','2025-01-01T00:00:00Z',300,'{}')`,
		`insert into public.telemetry_windows values ('mi_c91','host','2025-01-01T00:00:00Z',10,'{}')`,
		`insert into public.telemetry_windows values ('missing','host','2025-01-01T00:00:00Z',300,'{}')`,
		`insert into public.telemetry_windows values ('mi_c91','host','2025-01-01T00:00:00Z',300,'{}')`,
	} {
		if _, err := runtime.Exec(ctx, q); err == nil {
			t.Fatalf("invalid telemetry row accepted: %s", q)
		}
	}
	if _, err := db.Exec(ctx, `delete from public.monitoring_instances where monitoring_instance_id='mi_c91'`); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(ctx, `select count(*) from public.telemetry_windows`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("cascade: %d, %v", count, err)
	}
	again, err := ConvergeOrdinaryComposeC91(ctx, db, roles.CenterRuntime, roles.PlatformAdmin, roles.DeletionWorker, [32]byte{})
	if err != nil || again.ManifestDigest != manifest.ManifestDigest {
		t.Fatalf("replay: %v", err)
	}
}

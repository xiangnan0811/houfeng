package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func ordinaryComposeC91Fragments() []AppACLCurrentMigrationFragment {
	fragment := AppACLCurrentMigrationFragment{Migration: ordinaryComposeC91Migration}
	fragment.Objects = []AppACLManagedObjectR1{
		{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedPublicSchemaR1, ObjectIdentity: "telemetry_windows"},
		{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: "compose_membership_c91_binding"},
		{ObjectClass: AppACLObjectClassFunction, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: "bind_compose_membership_c91(predecessor_manifest bytea, activation bytea, rotation bytea)"},
	}
	fragment.Functions = []AppACLCurrentFunctionContract{{SchemaName: appACLManagedInternalSchemaR1, Identity: "bind_compose_membership_c91(predecessor_manifest bytea, activation bytea, rotation bytea)", Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}}
	matcher := AppACLCurrentFunctionContract{SchemaName: appACLManagedInternalSchemaR1, Identity: "compose_membership_matches_manifest(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)", Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
	fragment.FunctionReplacements = []AppACLCurrentFunctionReplacement{{Before: matcher, After: matcher}}
	fragment.Privileges = func(string) []AppACLPrivilege {
		var privileges []AppACLPrivilege
		for _, kind := range []AppACLPrivilegeKind{AppACLPrivilegeSelect, AppACLPrivilegeInsert, AppACLPrivilegeUpdate, AppACLPrivilegeDelete} {
			privileges = append(privileges, AppACLPrivilege{Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedPublicSchemaR1, ObjectIdentity: "telemetry_windows", Privilege: kind})
		}
		return privileges
	}
	return append(ordinaryComposeC90Fragments(), fragment)
}

func verifyOrdinaryComposeC91Catalog(ctx context.Context, tx pgx.Tx, owner string) error {
	if err := verifyOrdinaryComposeC91Tables(ctx, tx, owner); err != nil {
		return err
	}
	migration, err := ordinaryComposeC91Bytes()
	if err != nil {
		return err
	}
	body, err := composeMembershipSQLBody(string(migration), "record_platform_internal.bind_compose_membership_c91")
	if err != nil {
		return err
	}
	if err := verifyOrdinaryC87ReplacementBody(ctx, tx, "record_platform_internal.bind_compose_membership_c91(bytea,bytea,bytea)", owner, body); err != nil {
		return err
	}
	var valid bool
	err = tx.QueryRow(ctx, `select exists (
        select 1 from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
        where n.nspname='public' and c.relname='telemetry_windows' and c.relkind='r'
          and pg_catalog.pg_get_userbyid(c.relowner)=$1 and not c.relrowsecurity and not c.relforcerowsecurity
          and (select count(*) from pg_catalog.pg_attribute a where a.attrelid=c.oid and a.attnum>0 and not a.attisdropped)=5
          and (select array_agg(a.attname::text || ' ' || pg_catalog.format_type(a.atttypid,a.atttypmod) order by a.attnum)
               from pg_catalog.pg_attribute a where a.attrelid=c.oid and a.attnum>0 and not a.attisdropped and a.attnotnull and not a.atthasdef)
              =array['monitoring_instance_id text','kind text','bucket_at timestamp with time zone','span_seconds integer','payload jsonb']::text[]
          and (select count(*) from pg_catalog.pg_constraint k where k.conrelid=c.oid)=4
          and not exists (select 1 from pg_catalog.pg_constraint k where k.conrelid=c.oid and (not k.convalidated or k.condeferrable))
          and exists (select 1 from pg_catalog.pg_constraint k where k.conrelid=c.oid and k.contype='p' and pg_catalog.pg_get_constraintdef(k.oid)='PRIMARY KEY (monitoring_instance_id, kind, bucket_at, span_seconds)')
          and exists (select 1 from pg_catalog.pg_constraint k where k.conrelid=c.oid and k.contype='f' and k.confrelid='public.monitoring_instances'::regclass and k.confdeltype='c' and k.confupdtype='a' and k.confmatchtype='s' and k.conkey=array[1]::smallint[] and k.confkey=array[(select attnum from pg_catalog.pg_attribute where attrelid=k.confrelid and attname='monitoring_instance_id' and not attisdropped)]::smallint[])
          and exists (select 1 from pg_catalog.pg_constraint k where k.conrelid=c.oid and k.contype='c' and pg_catalog.pg_get_expr(k.conbin,k.conrelid) = '(kind = ANY (ARRAY[''host''::text, ''heartbeat''::text]))')
          and exists (select 1 from pg_catalog.pg_constraint k where k.conrelid=c.oid and k.contype='c' and pg_catalog.pg_get_expr(k.conbin,k.conrelid) = '(span_seconds = ANY (ARRAY[300, 3600, 86400]))')
          and exists (select 1 from pg_catalog.pg_index i join pg_catalog.pg_class idx on idx.oid=i.indexrelid join pg_catalog.pg_am am on am.oid=idx.relam where i.indrelid=c.oid and idx.relname='idx_telemetry_windows_retention' and am.amname='btree' and not i.indisunique and i.indisvalid and i.indisready and i.indpred is null and i.indexprs is null and i.indkey::text='2 4 3 1')
    )`, owner).Scan(&valid)
	if err != nil {
		return fmt.Errorf("read C91 telemetry table: %w", err)
	}
	if !valid {
		return fmt.Errorf("ordinary C91 telemetry table differs")
	}
	return nil
}

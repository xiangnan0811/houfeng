package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func ordinaryComposeC92Fragments() []AppACLCurrentMigrationFragment {
	fragment := AppACLCurrentMigrationFragment{Migration: ordinaryComposeC92Migration, Privileges: func(string) []AppACLPrivilege { return nil }}
	fragment.Objects = []AppACLManagedObjectR1{
		{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: "compose_membership_c92_binding"},
		{ObjectClass: AppACLObjectClassFunction, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: "bind_compose_membership_c92(predecessor_manifest bytea, activation bytea, rotation bytea)"},
	}
	fragment.Functions = []AppACLCurrentFunctionContract{{SchemaName: appACLManagedInternalSchemaR1, Identity: "bind_compose_membership_c92(predecessor_manifest bytea, activation bytea, rotation bytea)", Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}}
	matcher := AppACLCurrentFunctionContract{SchemaName: appACLManagedInternalSchemaR1, Identity: "compose_membership_matches_manifest(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)", Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
	fragment.FunctionReplacements = []AppACLCurrentFunctionReplacement{{Before: matcher, After: matcher}}
	return append(ordinaryComposeC91Fragments(), fragment)
}

func verifyOrdinaryComposeC92Catalog(ctx context.Context, tx pgx.Tx, owner string) error {
	if err := verifyOrdinaryComposeC92Tables(ctx, tx, owner); err != nil {
		return err
	}
	migration, err := ordinaryComposeC92Bytes()
	if err != nil {
		return err
	}
	body, err := composeMembershipSQLBody(string(migration), "record_platform_internal.bind_compose_membership_c92")
	if err != nil {
		return err
	}
	if err := verifyOrdinaryC87ReplacementBody(ctx, tx, "record_platform_internal.bind_compose_membership_c92(bytea,bytea,bytea)", owner, body); err != nil {
		return err
	}
	var valid bool
	err = tx.QueryRow(ctx, `select count(*)=4 and coalesce(bool_and(
		a.atttypid='pg_catalog.float8'::regtype and a.atttypmod=-1
		and not a.attnotnull and not a.atthasdef and a.attgenerated='' and a.attidentity=''), false)
		from pg_catalog.pg_attribute a
		join pg_catalog.pg_class c on c.oid=a.attrelid
		join pg_catalog.pg_namespace n on n.oid=c.relnamespace
		where n.nspname='public' and c.relname='host_samples' and c.relkind='r'
		and a.attnum>0 and not a.attisdropped
		and a.attname in ('disk_await_ms','disk_queue_depth','io_psi_some_pct','io_psi_full_pct')`).Scan(&valid)
	if err != nil {
		return fmt.Errorf("read C92 host I/O columns: %w", err)
	}
	if !valid {
		return fmt.Errorf("ordinary C92 host I/O columns differ")
	}
	return nil
}

package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func ordinaryComposeC89Fragments() []AppACLCurrentMigrationFragment {
	fragment := AppACLCurrentMigrationFragment{Migration: ordinaryComposeC89Migration, Privileges: func(string) []AppACLPrivilege { return nil }}
	for _, table := range []string{"compose_membership_c89_binding", "record_trash_automation", "record_trash_grace"} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: table})
	}
	for _, identity := range []string{"bind_compose_membership_c89(predecessor_manifest bytea, activation bytea, rotation bytea)", "record_trash_policy_objects()", "record_trash_policy_items()"} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassFunction, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: identity})
		fragment.Functions = append(fragment.Functions, AppACLCurrentFunctionContract{SchemaName: appACLManagedInternalSchemaR1, Identity: identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}})
	}
	for _, f := range []struct{ schema, identity string }{
		{appACLManagedInternalSchemaR1, "compose_membership_matches_manifest(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)"},
		{appACLManagedInternalSchemaR1, "record_trash_policy_candidates()"},
		{appACLManagedPublicSchemaR1, "record_trash_policy(command jsonb)"},
	} {
		contract := AppACLCurrentFunctionContract{SchemaName: f.schema, Identity: f.identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
		fragment.FunctionReplacements = append(fragment.FunctionReplacements, AppACLCurrentFunctionReplacement{Before: contract, After: contract})
	}
	return append(ordinaryComposeC88Fragments(), fragment)
}

func verifyOrdinaryComposeC89Catalog(ctx context.Context, tx pgx.Tx, owner string) error {
	sql, err := ordinaryComposeC89Bytes()
	if err != nil {
		return err
	}
	for _, function := range []struct {
		schema, name, args, result, language, volatility string
		returnsSet                                       bool
	}{
		{appACLManagedInternalSchemaR1, "bind_compose_membership_c89", "predecessor_manifest bytea, activation bytea, rotation bytea", "pg_catalog.void", "plpgsql", "v", false},
		{appACLManagedInternalSchemaR1, "record_trash_policy_objects", "", "pg_catalog.record", "sql", "s", true},
		{appACLManagedInternalSchemaR1, "record_trash_policy_items", "", "pg_catalog.record", "sql", "s", true},
		{appACLManagedInternalSchemaR1, "record_trash_policy_candidates", "", "pg_catalog.record", "sql", "s", true},
		{appACLManagedPublicSchemaR1, "record_trash_policy", "command jsonb", "pg_catalog.jsonb", "plpgsql", "v", false},
	} {
		body, err := composeMembershipSQLBody(string(sql), function.schema+"."+function.name)
		if err != nil {
			return err
		}
		var valid bool
		err = tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_proc p
			join pg_catalog.pg_namespace n on n.oid=p.pronamespace join pg_catalog.pg_language l on l.oid=p.prolang
			where n.nspname=$1 and p.proname=$2 and pg_catalog.pg_get_function_identity_arguments(p.oid)=$3
			and p.prokind='f' and p.proretset=$4 and p.prorettype=pg_catalog.to_regtype($5)
			and p.prosecdef and pg_catalog.pg_get_userbyid(p.proowner)=$6 and p.proconfig=array['search_path=pg_catalog']::text[]
			and l.lanname=$7 and p.provolatile=$8::"char" and not p.proisstrict and not p.proleakproof
			and p.provariadic=0 and p.pronargdefaults=0
			and pg_catalog.encode(pg_catalog.sha256(pg_catalog.convert_to(p.prosrc,'UTF8')),'hex')=$9)`,
			function.schema, function.name, function.args, function.returnsSet, function.result, owner, function.language, function.volatility, composeMembershipBodyHash(body)).Scan(&valid)
		if err != nil {
			return fmt.Errorf("read C89 function %s: %w", function.name, err)
		}
		if !valid {
			return fmt.Errorf("ordinary C89 function %s differs from embedded source", function.name)
		}
	}
	return verifyOrdinaryComposeC89Tables(ctx, tx, owner)
}

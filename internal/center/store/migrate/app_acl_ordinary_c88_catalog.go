package migrate

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

func ordinaryComposeC88Fragments() []AppACLCurrentMigrationFragment {
	fragment := AppACLCurrentMigrationFragment{
		Migration: ordinaryComposeC88Migration,
		Privileges: func(string) []AppACLPrivilege {
			return []AppACLPrivilege{
				{Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassFunction, ObjectIdentity: "public.record_trash_policy(command jsonb)", Privilege: AppACLPrivilegeExecute},
				{Subject: AppACLSubjectCenterRuntime, ObjectClass: AppACLObjectClassFunction, ObjectIdentity: "public.record_deletion_policy_issue(bytea)", Privilege: AppACLPrivilegeExecute},
			}
		},
	}
	for _, table := range []string{"compose_membership_c88_binding", "record_trash_policy_settings", "record_trash_policy_bindings"} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: table})
	}
	for _, function := range []struct{ schema, identity string }{
		{appACLManagedInternalSchemaR1, "bind_compose_membership_c88(predecessor_manifest bytea, activation bytea, rotation bytea)"},
		{appACLManagedInternalSchemaR1, "record_trash_policy_usage()"},
		{appACLManagedInternalSchemaR1, "record_trash_policy_candidates()"},
		{appACLManagedPublicSchemaR1, "record_trash_policy(command jsonb)"},
		{appACLManagedPublicSchemaR1, "record_deletion_policy_issue(bytea)"},
	} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassFunction, SchemaName: function.schema, ObjectIdentity: function.identity})
		fragment.Functions = append(fragment.Functions, AppACLCurrentFunctionContract{SchemaName: function.schema, Identity: function.identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}})
	}
	for _, function := range []struct{ schema, identity string }{
		{appACLManagedInternalSchemaR1, "compose_membership_matches_manifest(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)"},
		{appACLManagedPublicSchemaR1, "record_deletion_issue(bytea)"},
	} {
		contract := AppACLCurrentFunctionContract{SchemaName: function.schema, Identity: function.identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
		fragment.FunctionReplacements = append(fragment.FunctionReplacements, AppACLCurrentFunctionReplacement{Before: contract, After: contract})
	}
	return append(ordinaryComposeC87Fragments(), fragment)
}

// Reconstruct the two issuer bodies from the immutable C87 source and the
// guarded literals in C88, never from the live database as an oracle.
func ordinaryC88Replace(body, old, replacement string) (string, error) {
	if old == "" || strings.Count(body, old) != 1 {
		return "", fmt.Errorf("ordinary C88 issuer predecessor differs")
	}
	return strings.Replace(body, old, replacement, 1), nil
}
func ordinaryC88IssuerLiterals() (string, string, string, string, string, string, error) {
	sql, err := ordinaryComposeC88Bytes()
	if err != nil {
		return "", "", "", "", "", "", err
	}
	text := string(sql)
	bindingAnchor := "  perform 1 from public.users u"
	bindingMarker := "replacement:='  if not exists"
	bindingAt := strings.Index(text, bindingMarker)
	if bindingAt < 0 || strings.Count(text, bindingMarker) != 1 {
		return "", "", "", "", "", "", fmt.Errorf("missing C88 binding replacement")
	}
	binding, _, err := ordinaryC87ReplacementExpression(text[bindingAt+len("replacement:="):], bindingAnchor)
	if err != nil {
		return "", "", "", "", "", "", err
	}
	manualAnchor := "  if preview.operation_id is not null then"
	manualMarker := "replacement:='  if preview.operation_id is not null and exists"
	manualAt := strings.Index(text, manualMarker)
	if manualAt < 0 || strings.Count(text, manualMarker) != 1 {
		return "", "", "", "", "", "", fmt.Errorf("missing C88 manual replacement")
	}
	manual, _, err := ordinaryC87ReplacementExpression(text[manualAt+len("replacement:="):], manualAnchor)
	if err != nil {
		return "", "", "", "", "", "", err
	}
	return "'operation_id', 'owner_id', 'confirmed'", "'operation_id', 'owner_id'", bindingAnchor, binding, manualAnchor, manual, nil
}
func ordinaryC88ManualIssuerBody(body string) (string, error) {
	_, _, _, _, anchor, replacement, err := ordinaryC88IssuerLiterals()
	if err != nil {
		return "", err
	}
	return ordinaryC88Replace(body, anchor, replacement)
}
func ordinaryC88PolicyIssuerBody() (string, error) {
	predecessor, err := composeMembershipMigrationText(recordDeletionSuccessorMigration)
	if err != nil {
		return "", err
	}
	body, err := composeMembershipSQLBody(predecessor, "public.record_deletion_issue")
	if err != nil {
		return "", err
	}
	c87, err := ordinaryComposeC87Bytes()
	if err != nil {
		return "", err
	}
	body, err = ordinaryC87ReplacedBody(string(c87), body, "public.record_deletion_issue(bytea)")
	if err != nil {
		return "", err
	}
	old, next, anchor, replacement, _, _, err := ordinaryC88IssuerLiterals()
	if err != nil {
		return "", err
	}
	body, err = ordinaryC88Replace(body, old, next)
	if err != nil {
		return "", err
	}
	body, err = ordinaryC88Replace(body, anchor, replacement)
	if err != nil {
		return "", err
	}
	return ordinaryC88Replace(body, "preview.deployment_id, preview.actor_id, 'user_confirmed', 2", "preview.deployment_id, preview.actor_id, 'retention_replay', 2")
}

func verifyOrdinaryComposeC88Catalog(ctx context.Context, tx pgx.Tx, owner string) error {
	return verifyOrdinaryComposeC88CatalogWithSuccessor(ctx, tx, owner, false)
}

func verifyOrdinaryComposeC88CatalogWithSuccessor(ctx context.Context, tx pgx.Tx, owner string, successor bool) error {
	sql, err := ordinaryComposeC88Bytes()
	if err != nil {
		return err
	}
	for _, function := range []struct {
		schema, name, args, result, language, volatility string
		returnsSet                                       bool
	}{
		{appACLManagedInternalSchemaR1, "bind_compose_membership_c88", "predecessor_manifest bytea, activation bytea, rotation bytea", "pg_catalog.void", "plpgsql", "v", false},
		{appACLManagedInternalSchemaR1, "record_trash_policy_usage", "", "pg_catalog.record", "sql", "s", true},
		{appACLManagedInternalSchemaR1, "record_trash_policy_candidates", "", "pg_catalog.record", "sql", "s", true},
		{appACLManagedPublicSchemaR1, "record_trash_policy", "command jsonb", "pg_catalog.jsonb", "plpgsql", "v", false},
	} {
		if successor && (function.name == "record_trash_policy_candidates" || function.name == "record_trash_policy") {
			continue
		}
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
			return fmt.Errorf("read C88 function %s: %w", function.name, err)
		}
		if !valid {
			return fmt.Errorf("ordinary C88 function %s differs from embedded source", function.name)
		}
	}
	body, err := ordinaryC88PolicyIssuerBody()
	if err != nil {
		return err
	}
	if err := verifyOrdinaryC87ReplacementBody(ctx, tx, "public.record_deletion_policy_issue(bytea)", owner, body); err != nil {
		return err
	}
	return verifyOrdinaryComposeC88Tables(ctx, tx, owner)
}

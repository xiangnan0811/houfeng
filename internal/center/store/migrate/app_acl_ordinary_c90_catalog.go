package migrate

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

func ordinaryComposeC90Fragments() []AppACLCurrentMigrationFragment {
	fragment := AppACLCurrentMigrationFragment{Migration: ordinaryComposeC90Migration, Privileges: func(string) []AppACLPrivilege { return nil }}
	fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: "compose_membership_c90_binding"})
	for _, identity := range []string{"bind_compose_membership_c90(predecessor_manifest bytea, activation bytea, rotation bytea)", "local_pdf_cleanup_eligible(target text)"} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassFunction, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: identity})
		fragment.Functions = append(fragment.Functions, AppACLCurrentFunctionContract{SchemaName: appACLManagedInternalSchemaR1, Identity: identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}})
	}
	for _, f := range []struct{ schema, identity string }{
		{appACLManagedInternalSchemaR1, "compose_membership_matches_manifest(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)"},
		{appACLManagedInternalSchemaR1, "record_deletion_issuer_snapshot(text)"},
		{appACLManagedPublicSchemaR1, "local_portability_purge_prepare(bytea)"},
	} {
		contract := AppACLCurrentFunctionContract{SchemaName: f.schema, Identity: f.identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
		fragment.FunctionReplacements = append(fragment.FunctionReplacements, AppACLCurrentFunctionReplacement{Before: contract, After: contract})
	}
	return append(ordinaryComposeC89Fragments(), fragment)
}

// Rebuild patched bodies from the issued C81 source and C90's guarded literals.
// Never use the live catalog as the expected body.
func ordinaryC90PatchedBody(migration, predecessor, signature, name string) (string, error) {
	body, err := composeMembershipSQLBody(predecessor, name)
	if err != nil {
		return "", err
	}
	marker := "definition:=pg_get_functiondef('" + signature + "'::regprocedure);"
	if strings.Count(migration, marker) != 1 {
		return "", fmt.Errorf("missing C90 replacement for %s", signature)
	}
	segment := strings.SplitN(migration, marker, 2)[1]
	if end := strings.Index(segment, "definition:=pg_get_functiondef("); end >= 0 {
		segment = segment[:end]
	}
	_, rest, hasAnchor := strings.Cut(segment, "anchor:=$anchor$")
	anchor, rest, endAnchor := strings.Cut(rest, "$anchor$;")
	_, rest, hasReplacement := strings.Cut(rest, "replacement:=$replacement$")
	replacement, _, endReplacement := strings.Cut(rest, "$replacement$;")
	if !hasAnchor || !endAnchor || !hasReplacement || !endReplacement || replacement == "" {
		return "", fmt.Errorf("invalid C90 replacement for %s", signature)
	}
	if anchor == "" || strings.Count(body, anchor) != 1 {
		return "", fmt.Errorf("C90 predecessor body mismatch for %s", signature)
	}
	return strings.Replace(body, anchor, replacement, 1), nil
}

func verifyOrdinaryComposeC90Catalog(ctx context.Context, tx pgx.Tx, owner string) error {
	migration, err := ordinaryComposeC90Bytes()
	if err != nil {
		return err
	}
	for _, f := range []struct{ schema, name, args, result, language, volatility string }{
		{appACLManagedInternalSchemaR1, "bind_compose_membership_c90", "predecessor_manifest bytea, activation bytea, rotation bytea", "pg_catalog.void", "plpgsql", "v"},
		{appACLManagedInternalSchemaR1, "local_pdf_cleanup_eligible", "target text", "pg_catalog.bool", "plpgsql", "v"},
	} {
		body, err := composeMembershipSQLBody(string(migration), f.schema+"."+f.name)
		if err != nil {
			return err
		}
		var valid bool
		err = tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_proc p join pg_catalog.pg_namespace n on n.oid=p.pronamespace join pg_catalog.pg_language l on l.oid=p.prolang
			where n.nspname=$1 and p.proname=$2 and pg_catalog.pg_get_function_identity_arguments(p.oid)=$3
			and p.prokind='f' and not p.proretset and p.prorettype=pg_catalog.to_regtype($4)
			and p.prosecdef and pg_catalog.pg_get_userbyid(p.proowner)=$5 and p.proconfig=array['search_path=pg_catalog']::text[]
			and l.lanname=$6 and p.provolatile=$7::"char" and not p.proisstrict and not p.proleakproof
			and p.provariadic=0 and p.pronargdefaults=0
			and pg_catalog.encode(pg_catalog.sha256(pg_catalog.convert_to(p.prosrc,'UTF8')),'hex')=$8)`, f.schema, f.name, f.args, f.result, owner, f.language, f.volatility, composeMembershipBodyHash(body)).Scan(&valid)
		if err != nil {
			return fmt.Errorf("read C90 function %s: %w", f.name, err)
		}
		if !valid {
			return fmt.Errorf("ordinary C90 function %s differs from embedded source", f.name)
		}
	}
	predecessor, err := composeMembershipMigrationText(recordDeletionSuccessorMigration)
	if err != nil {
		return err
	}
	for _, f := range []struct{ name, signature string }{
		{"record_platform_internal.record_deletion_issuer_snapshot", "record_platform_internal.record_deletion_issuer_snapshot(text)"},
		{"public.local_portability_purge_prepare", "public.local_portability_purge_prepare(bytea)"},
	} {
		body, err := ordinaryC90PatchedBody(string(migration), predecessor, f.signature, f.name)
		if err != nil {
			return err
		}
		if err := verifyOrdinaryC87ReplacementBody(ctx, tx, f.signature, owner, body); err != nil {
			return err
		}
	}
	return verifyOrdinaryComposeC90Tables(ctx, tx, owner)
}

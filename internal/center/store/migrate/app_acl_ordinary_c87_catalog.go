package migrate

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

type ordinaryC87Function struct {
	schema, identity, result, language, volatility string
}

func ordinaryComposeC87Functions() []ordinaryC87Function {
	internal := appACLManagedInternalSchemaR1
	return []ordinaryC87Function{
		{internal, "bind_compose_membership_c87(predecessor_manifest bytea, activation bytea, rotation bytea)", "pg_catalog.void", "plpgsql", "v"},
		{internal, "s3_purge_target_immutable()", "pg_catalog.trigger", "plpgsql", "v"},
		{internal, "s3_proof(t record_platform_internal.s3_purge_targets)", "pg_catalog.bytea", "sql", "v"},
		{internal, "s3_add_target(op text, kind text, k text, ver text, digest bytea, bytes bigint, accounted boolean, ids text[])", "pg_catalog.void", "plpgsql", "v"},
		{internal, "s3_referenced(k text, ver text)", "pg_catalog.bool", "plpgsql", "v"},
		{internal, "s3_seal(op text, kind text, k text, ver text, result text)", "pg_catalog.void", "plpgsql", "v"},
		{internal, "s3_gc_barrier(backend text, k text, ver text, deletion text, route bytea)", "pg_catalog.void", "plpgsql", "v"},
		{internal, "s3_v1_gc_barrier_original(backend text, namespace uuid, incarnation uuid, key text, version text, registered_deletion_id text, bound_route bytea)", "pg_catalog.void", "plpgsql", "v"},
		{internal, "s3_capture_copy_owners(op text, kind text, k text, ver text)", "pg_catalog.void", "plpgsql", "v"},
		{internal, "s3_reference_descriptor(t record_platform_internal.s3_purge_targets)", "public.record_portability_v1_targets", "plpgsql", "v"},
		{internal, "s3_retained_candidates(op text, kind text, k text, ver text)", "pg_catalog.jsonb", "plpgsql", "v"},
		{internal, "s3_successor_owner_matches(e jsonb, op text, kind text, k text, ver text)", "pg_catalog.bool", "plpgsql", "v"},
		{internal, "s3_link_successors(op text, kind text, k text, ver text)", "pg_catalog.void", "plpgsql", "v"},
		{internal, "s3_link_v1_successor()", "pg_catalog.trigger", "plpgsql", "v"},
		{internal, "s3_gc_successor_allowed(op text, kind text, k text, ver text, deletion_id text, binding bytea)", "pg_catalog.bool", "sql", "v"},
		{internal, "s3_retained_proof_walk(op text, kind text, k text, ver text, visited text[])", "pg_catalog.bool", "plpgsql", "v"},
		{internal, "s3_successor_path(origin_op text, origin_kind text, next_op text, next_kind text, k text, ver text)", "pg_catalog.bool", "sql", "v"},
		{internal, "s3_retained_proof(op text, kind text, k text, ver text)", "pg_catalog.bool", "sql", "v"},
		{internal, "s3_reference_match(source_table text, source_row jsonb, t record_platform_internal.s3_purge_targets)", "pg_catalog.bool", "plpgsql", "v"},
		{internal, "s3_reference_guard()", "pg_catalog.trigger", "plpgsql", "v"},
		{internal, "s3_reference_check()", "pg_catalog.trigger", "plpgsql", "v"},
		{internal, "s3_parent_guard()", "pg_catalog.trigger", "plpgsql", "v"},
		{internal, "s3_parent_check()", "pg_catalog.trigger", "plpgsql", "v"},
		{internal, "s3_control_check()", "pg_catalog.trigger", "plpgsql", "v"},
		{internal, "s3_legacy_capture_upload()", "pg_catalog.trigger", "plpgsql", "v"},
		{internal, "s3_legacy_capture_parent()", "pg_catalog.trigger", "plpgsql", "v"},
		{internal, "s3_upload_dispatch_guard()", "pg_catalog.trigger", "plpgsql", "v"},
		{internal, "s3_legacy_issuance_guard(rid text)", "pg_catalog.void", "plpgsql", "v"},
		{internal, "s3_attachment_workspace_manifest_valid(op text)", "pg_catalog.bool", "sql", "v"},
		{internal, "s3_attachment_copy_sources_valid(op text)", "pg_catalog.bool", "sql", "v"},
		{internal, "s3_prepare_attachments(v jsonb)", "pg_catalog.void", "plpgsql", "v"},
		{internal, "s3_prepare_portability(v jsonb)", "pg_catalog.void", "plpgsql", "v"},
		{internal, "s3_authority(v jsonb)", "pg_catalog.void", "plpgsql", "v"},
		{appACLManagedPublicSchemaR1, "record_s3_purge_v2(bytea)", "pg_catalog.jsonb", "plpgsql", "v"},
		{internal, "s3_terminal_surface(kind text)", "pg_catalog.bytea", "plpgsql", "i"},
		{internal, "s3_target_absent(t record_platform_internal.s3_purge_targets)", "pg_catalog.bool", "plpgsql", "v"},
		{internal, "s3_target_finished(t record_platform_internal.s3_purge_targets)", "pg_catalog.bool", "sql", "v"},
		{internal, "s3_obligation_finished(op text, id text)", "pg_catalog.bool", "sql", "v"},
		{internal, "s3_finish(op text, kind text, verify_only boolean)", "pg_catalog.jsonb", "plpgsql", "v"},
		{internal, "s3_operation_finished(op text)", "pg_catalog.bool", "plpgsql", "v"},
	}
}

func ordinaryComposeC87Fragments() []AppACLCurrentMigrationFragment {
	fragment := AppACLCurrentMigrationFragment{
		Migration: ordinaryComposeC87Migration,
		Privileges: func(string) []AppACLPrivilege {
			return []AppACLPrivilege{{
				Subject: AppACLSubjectRecordDeletionWorker, ObjectClass: AppACLObjectClassFunction,
				ObjectIdentity: "public.record_s3_purge_v2(bytea)", Privilege: AppACLPrivilegeExecute,
			}}
		},
	}
	for _, table := range []string{"compose_membership_c87_binding", "s3_purge_preparations", "s3_purge_targets", "s3_purge_successors", "s3_purge_v1_successors", "s3_purge_copy_origins", "s3_attachment_workspace_targets", "s3_attachment_copy_sources", "s3_legacy_upload_evidence", "s3_legacy_cutover_records", "s3_legacy_cutover_drafts", "s3_portability_sources", "s3_portability_inventories"} {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassTable, SchemaName: appACLManagedInternalSchemaR1, ObjectIdentity: table})
	}
	for _, function := range ordinaryComposeC87Functions() {
		fragment.Objects = append(fragment.Objects, AppACLManagedObjectR1{ObjectClass: AppACLObjectClassFunction, SchemaName: function.schema, ObjectIdentity: function.identity})
		fragment.Functions = append(fragment.Functions, AppACLCurrentFunctionContract{SchemaName: function.schema, Identity: function.identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}})
	}
	for _, identity := range []string{"record_deletion_responsibilities_v2(op text, project text, target text)", "record_deletion_verify_online_receipts(op text, expected bytea, version bigint)", "record_core_purge(bytea, bigint, boolean)", "local_blob_adapter_purge_authority(bytea)", "record_portability_v1_gc_barrier_impl(backend text, namespace uuid, incarnation uuid, key text, version text, registered_deletion_id text, bound_route bytea)", "record_portability_v1_gc_barrier(backend text, namespace uuid, incarnation uuid, key text, version text, registered_deletion_id text)"} {
		contract := AppACLCurrentFunctionContract{SchemaName: appACLManagedInternalSchemaR1, Identity: identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
		fragment.FunctionReplacements = append(fragment.FunctionReplacements, AppACLCurrentFunctionReplacement{Before: contract, After: contract})
	}
	matcher := AppACLCurrentFunctionContract{SchemaName: appACLManagedInternalSchemaR1, Identity: "compose_membership_matches_manifest(original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)", Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
	fragment.FunctionReplacements = append(fragment.FunctionReplacements, AppACLCurrentFunctionReplacement{Before: matcher, After: matcher})
	for _, identity := range []string{"record_deletion_issue(bytea)", "record_deletion_inventory_lock(bytea)"} {
		contract := AppACLCurrentFunctionContract{SchemaName: appACLManagedPublicSchemaR1, Identity: identity, Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
		fragment.FunctionReplacements = append(fragment.FunctionReplacements, AppACLCurrentFunctionReplacement{Before: contract, After: contract})
	}
	finish := AppACLCurrentFunctionContract{SchemaName: appACLManagedPublicSchemaR1, Identity: "record_deletion_finish_v2(bytea)", Kind: "f", SecurityDefiner: true, Config: []string{"search_path=pg_catalog"}}
	fragment.FunctionReplacements = append(fragment.FunctionReplacements, AppACLCurrentFunctionReplacement{Before: finish, After: finish})
	return append(ordinaryComposeC85Fragments(), fragment)
}

func verifyOrdinaryComposeC87Catalog(ctx context.Context, tx pgx.Tx, owner string) error {
	return verifyOrdinaryComposeC87CatalogWithPolicy(ctx, tx, owner, false)
}

func verifyOrdinaryComposeC87CatalogWithPolicy(ctx context.Context, tx pgx.Tx, owner string, policy bool) error {
	sqlBytes, err := ordinaryComposeC87Bytes()
	if err != nil {
		return err
	}
	for _, function := range ordinaryComposeC87Functions() {
		at := strings.IndexByte(function.identity, '(')
		name, args := function.identity[:at], function.identity[at+1:len(function.identity)-1]
		var body string
		if name == "s3_v1_gc_barrier_original" {
			predecessor, readErr := composeMembershipMigrationText(recordDeletionSuccessorMigration)
			if readErr != nil {
				return readErr
			}
			body, err = composeMembershipSQLBody(predecessor, "record_platform_internal.record_portability_v1_gc_barrier_impl")
		} else {
			body, err = composeMembershipSQLBody(string(sqlBytes), function.schema+"."+name)
		}
		if err != nil {
			return err
		}
		var valid bool
		err = tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_proc p
			join pg_catalog.pg_namespace n on n.oid=p.pronamespace
			join pg_catalog.pg_language l on l.oid=p.prolang
			where n.nspname=$1 and p.proname=$2 and pg_catalog.pg_get_function_identity_arguments(p.oid)=$3
			and p.prokind='f' and not p.proretset and p.prorettype=to_regtype($4)
			and p.prosecdef and pg_catalog.pg_get_userbyid(p.proowner)=$5
			and p.proconfig=array['search_path=pg_catalog']::text[] and l.lanname=$6 and p.provolatile=$7::"char"
			and not p.proisstrict and not p.proleakproof and p.provariadic=0 and p.pronargdefaults=0
			and encode(pg_catalog.sha256(pg_catalog.convert_to(p.prosrc,'UTF8')),'hex')=$8)`,
			function.schema, name, args, function.result, owner, function.language, function.volatility, composeMembershipBodyHash(body)).Scan(&valid)
		if err != nil {
			return fmt.Errorf("read C87 function %s: %w", function.identity, err)
		}
		if !valid {
			return fmt.Errorf("ordinary C87 function %s differs from embedded source", function.identity)
		}
	}
	if err := verifyOrdinaryComposeC87Tables(ctx, tx, owner); err != nil {
		return err
	}
	if err := verifyOrdinaryComposeC87Constraints(ctx, tx); err != nil {
		return err
	}
	if err := verifyOrdinaryComposeC87Triggers(ctx, tx, owner); err != nil {
		return err
	}
	return verifyOrdinaryComposeC87TerminalBodiesWithPolicy(ctx, tx, string(sqlBytes), owner, policy)
}

package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

type ordinaryC87ForeignKey struct {
	table         string
	columns       []string
	target        string
	targetColumns []string
	deleteAction  string
}

func verifyOrdinaryComposeC87Constraints(ctx context.Context, tx pgx.Tx) error {
	foreignKeys := []ordinaryC87ForeignKey{
		{"s3_purge_preparations", []string{"operation_id"}, "public.record_purge_operations", []string{"operation_id"}, "r"},
		{"s3_purge_targets", []string{"operation_id", "adapter"}, "record_platform_internal.s3_purge_preparations", []string{"operation_id", "adapter"}, "r"},
		{"s3_purge_successors", []string{"operation_id", "adapter", "blob_key", "object_version"}, "record_platform_internal.s3_purge_targets", []string{"operation_id", "adapter", "blob_key", "object_version"}, "a"},
		{"s3_purge_successors", []string{"successor_operation_id", "successor_adapter", "blob_key", "object_version"}, "record_platform_internal.s3_purge_targets", []string{"operation_id", "adapter", "blob_key", "object_version"}, "a"},
		{"s3_purge_v1_successors", []string{"operation_id", "adapter", "blob_key", "object_version"}, "record_platform_internal.s3_purge_targets", []string{"operation_id", "adapter", "blob_key", "object_version"}, "a"},
		{"s3_purge_v1_successors", []string{"successor_operation_id", "successor_target_id"}, "public.record_portability_v1_targets", []string{"operation_id", "target_id"}, "a"},
		{"s3_purge_copy_origins", []string{"operation_id", "adapter", "blob_key", "object_version"}, "record_platform_internal.s3_purge_targets", []string{"operation_id", "adapter", "blob_key", "object_version"}, "a"},
		{"s3_purge_copy_origins", []string{"obligation_id"}, "public.record_write_obligations", []string{"obligation_id"}, "a"},
		{"s3_attachment_workspace_targets", []string{"operation_id", "adapter"}, "record_platform_internal.s3_purge_preparations", []string{"operation_id", "adapter"}, "r"},
		{"s3_attachment_copy_sources", []string{"obligation_id"}, "public.record_write_obligations", []string{"obligation_id"}, "r"},
		{"s3_portability_sources", []string{"operation_id"}, "record_platform_internal.s3_portability_inventories", []string{"operation_id"}, "r"},
		{"s3_portability_sources", []string{"obligation_id"}, "public.record_write_obligations", []string{"obligation_id"}, "r"},
	}
	for _, fk := range foreignKeys {
		var valid bool
		err := tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_constraint k
			join pg_catalog.pg_class src on src.oid=k.conrelid join pg_catalog.pg_namespace sn on sn.oid=src.relnamespace
			join pg_catalog.pg_class dst on dst.oid=k.confrelid join pg_catalog.pg_namespace dn on dn.oid=dst.relnamespace
			where sn.nspname='record_platform_internal' and src.relname=$1 and dn.nspname||'.'||dst.relname=$2
			and k.contype='f' and k.convalidated and not k.condeferrable and not k.condeferred
			and k.confupdtype='a' and k.confdeltype=$5::"char" and k.confmatchtype='s'
			and (select array_agg(a.attname::text order by x.ordinality) from unnest(k.conkey) with ordinality x(num,ordinality)
			join pg_catalog.pg_attribute a on a.attrelid=k.conrelid and a.attnum=x.num)=$3::text[]
			and (select array_agg(a.attname::text order by x.ordinality) from unnest(k.confkey) with ordinality x(num,ordinality)
			join pg_catalog.pg_attribute a on a.attrelid=k.confrelid and a.attnum=x.num)=$4::text[])`,
			fk.table, fk.target, fk.columns, fk.targetColumns, fk.deleteAction).Scan(&valid)
		if err != nil {
			return fmt.Errorf("read C87 foreign key %s: %w", fk.table, err)
		}
		if !valid {
			return fmt.Errorf("C87 foreign key %s -> %s differs", fk.table, fk.target)
		}
	}
	// Captured once from a fresh isolated application created from the embedded
	// migration bytes; these expected definitions never come from the admitted catalog.
	checks := []struct{ table, name, definition string }{
		{"compose_membership_c87_binding", "compose_membership_c87_binding_singleton_check", "CHECK (singleton)"},
		{"compose_membership_c87_binding", "compose_membership_c87_binding_original_manifest_check", "CHECK ((octet_length(original_manifest) = 32))"},
		{"compose_membership_c87_binding", "compose_membership_c87_binding_original_migrations_check", "CHECK ((octet_length(original_migrations) = 32))"},
		{"compose_membership_c87_binding", "compose_membership_c87_binding_predecessor_manifest_check", "CHECK ((octet_length(predecessor_manifest) = 32))"},
		{"compose_membership_c87_binding", "compose_membership_c87_binding_predecessor_migrations_check", "CHECK ((octet_length(predecessor_migrations) = 32))"},
		{"compose_membership_c87_binding", "compose_membership_c87_binding_current_manifest_check", "CHECK ((octet_length(current_manifest) = 32))"},
		{"compose_membership_c87_binding", "compose_membership_c87_binding_current_migrations_check", "CHECK ((octet_length(current_migrations) = 32))"},
		{"s3_attachment_copy_sources", "s3_attachment_copy_sources_check", "CHECK ((attachment_id <> copied_from_attachment_id))"},
		{"s3_attachment_workspace_targets", "s3_attachment_workspace_targets_adapter_check", "CHECK ((adapter = 'record_attachments'::text))"},
		{"s3_attachment_workspace_targets", "s3_attachment_workspace_targets_attempt_check", "CHECK ((attempt >= 0))"},
		{"s3_attachment_workspace_targets", "s3_attachment_workspace_targets_receipt_digest_check", "CHECK ((octet_length(receipt_digest) = 32))"},
		{"s3_attachment_workspace_targets", "s3_attachment_workspace_targets_removed_row_count_check", "CHECK ((removed_row_count >= 0))"},
		{"s3_attachment_workspace_targets", "s3_attachment_workspace_targets_removed_surface_digest_check", "CHECK ((octet_length(removed_surface_digest) = 32))"},
		{"s3_attachment_workspace_targets", "s3_attachment_workspace_targets_workspace_path_digest_check", "CHECK ((octet_length(workspace_path_digest) = 32))"},
		{"s3_attachment_workspace_targets", "s3_attachment_workspace_targets_workspace_state_check", "CHECK ((workspace_state = 'purged'::text))"},
		{"s3_portability_sources", "s3_portability_sources_sha256_digest_check", "CHECK ((octet_length(sha256_digest) = 32))"},
		{"s3_portability_sources", "s3_portability_sources_size_bytes_check", "CHECK ((size_bytes > 0))"},
		{"s3_portability_sources", "s3_portability_sources_source_kind_check", "CHECK ((source_kind = ANY (ARRAY['export'::text, 'import'::text, 'obligation'::text])))"},
		{"s3_portability_sources", "s3_portability_sources_storage_binding_check", "CHECK ((octet_length(storage_binding) = 32))"},
		{"s3_purge_preparations", "s3_purge_preparations_adapter_check", "CHECK ((adapter = ANY (ARRAY['record_attachments'::text, 'record_portability'::text])))"},
		{"s3_purge_preparations", "s3_purge_preparations_logical_rows_check", "CHECK ((logical_rows >= 0))"},
		{"s3_purge_preparations", "s3_purge_preparations_part_rows_check", "CHECK ((part_rows >= 0))"},
		{"s3_purge_preparations", "s3_purge_preparations_storage_binding_check", "CHECK ((octet_length(storage_binding) = 32))"},
		{"s3_purge_preparations", "s3_purge_preparations_surface_digest_check", "CHECK ((octet_length(surface_digest) = 32))"},
		{"s3_purge_preparations", "s3_purge_preparations_workspace_digest_check", "CHECK ((octet_length(workspace_digest) = 32))"},
		{"s3_purge_successors", "s3_purge_successors_owner_evidence_check", "CHECK (((jsonb_typeof(owner_evidence) = 'array'::text) AND (jsonb_array_length(owner_evidence) > 0)))"},
		{"s3_purge_targets", "s3_purge_targets_attempt_check", "CHECK ((attempt >= 0))"},
		{"s3_purge_targets", "s3_purge_targets_blob_key_check", "CHECK ((blob_key ~ '^sha256/[0-9a-f]{64}$'::text))"},
		{"s3_purge_targets", "s3_purge_targets_check", "CHECK ((blob_key = ('sha256/'::text || encode(sha256_digest, 'hex'::text))))"},
		{"s3_purge_targets", "s3_purge_targets_check1", "CHECK (((state = 'completed'::text) = ((outcome IS NOT NULL) AND (receipt_digest IS NOT NULL) AND (completed_at IS NOT NULL))))"},
		{"s3_purge_targets", "s3_purge_targets_check2", "CHECK (((state = 'retry_wait'::text) = (retry_at IS NOT NULL)))"},
		{"s3_purge_targets", "s3_purge_targets_object_version_check", "CHECK ((((length(object_version) >= 1) AND (length(object_version) <= 1024)) AND (object_version <> 'null'::text)))"},
		{"s3_purge_targets", "s3_purge_targets_obligation_ids_check", "CHECK ((array_position(obligation_ids, NULL::text) IS NULL))"},
		{"s3_purge_targets", "s3_purge_targets_outcome_check", "CHECK ((outcome = ANY (ARRAY['deleted'::text, 'already_absent'::text, 'retained_referenced'::text])))"},
		{"s3_purge_targets", "s3_purge_targets_receipt_digest_check", "CHECK (((receipt_digest IS NULL) OR (octet_length(receipt_digest) = 32)))"},
		{"s3_purge_targets", "s3_purge_targets_retained_evidence_check", "CHECK ((jsonb_typeof(retained_evidence) = 'array'::text))"},
		{"s3_purge_targets", "s3_purge_targets_sha256_digest_check", "CHECK ((octet_length(sha256_digest) = 32))"},
		{"s3_purge_targets", "s3_purge_targets_size_bytes_check", "CHECK ((size_bytes > 0))"},
		{"s3_purge_targets", "s3_purge_targets_state_check", "CHECK ((state = ANY (ARRAY['pending'::text, 'claimed'::text, 'retry_wait'::text, 'completed'::text])))"},
		{"s3_purge_v1_successors", "s3_purge_v1_successors_owner_evidence_check", "CHECK (((jsonb_typeof(owner_evidence) = 'array'::text) AND (jsonb_array_length(owner_evidence) > 0)))"},
	}
	for _, check := range checks {
		// PostgreSQL 16 flattens the nested AND when pg_dump's rendering of
		// the original BETWEEN expression is parsed again during restore.
		restored := check.definition
		if check.table == "s3_purge_targets" && check.name == "s3_purge_targets_object_version_check" {
			restored = "CHECK (((length(object_version) >= 1) AND (length(object_version) <= 1024) AND (object_version <> 'null'::text)))"
		}
		var valid bool
		err := tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_constraint k join pg_catalog.pg_class c on c.oid=k.conrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace
			where n.nspname='record_platform_internal' and c.relname=$1 and k.conname=$2 and k.contype='c'
			and k.convalidated and not k.condeferrable and not k.condeferred and k.conislocal and k.coninhcount=0 and not k.connoinherit
			and pg_catalog.pg_get_constraintdef(k.oid) in ($3,$4))`, check.table, check.name, check.definition, restored).Scan(&valid)
		if err != nil {
			return fmt.Errorf("read C87 check %s.%s: %w", check.table, check.name, err)
		}
		if !valid {
			return fmt.Errorf("C87 check %s.%s differs", check.table, check.name)
		}
	}
	for table, count := range map[string]int{
		"compose_membership_c87_binding": 7,
		"s3_purge_preparations":          6, "s3_purge_targets": 13,
		"s3_purge_successors": 1, "s3_purge_v1_successors": 1,
		"s3_purge_copy_origins": 0, "s3_attachment_workspace_targets": 7,
		"s3_attachment_copy_sources": 1, "s3_legacy_upload_evidence": 0, "s3_legacy_cutover_records": 0, "s3_legacy_cutover_drafts": 0, "s3_portability_sources": 4, "s3_portability_inventories": 0,
	} {
		var actual int
		if err := tx.QueryRow(ctx, `select count(*) from pg_catalog.pg_constraint k join pg_catalog.pg_class c on c.oid=k.conrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace where n.nspname='record_platform_internal' and c.relname=$1 and k.contype='c' and k.convalidated and not k.condeferrable`, table).Scan(&actual); err != nil {
			return fmt.Errorf("read C87 checks %s: %w", table, err)
		}
		if actual != count {
			return fmt.Errorf("C87 table %s check constraints differ", table)
		}
	}
	return nil
}

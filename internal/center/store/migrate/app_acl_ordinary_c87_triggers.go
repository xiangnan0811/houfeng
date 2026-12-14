package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

type ordinaryC87Trigger struct {
	schema, table, name, function string
	bits                          int
	deferred                      bool
}

func verifyOrdinaryComposeC87Triggers(ctx context.Context, tx pgx.Tx, owner string) error {
	internal := appACLManagedInternalSchemaR1
	triggers := []ordinaryC87Trigger{
		{internal, "compose_membership_c87_binding", "compose_membership_c87_binding_immutable", "reject_immutable_mutation", 58, false},
		{internal, "s3_purge_preparations", "s3_purge_preparation_immutable", "local_blob_immutable_identity", 27, false},
		{internal, "s3_purge_preparations", "s3_purge_preparation_no_truncate", "local_blob_immutable_identity", 34, false},
		{internal, "s3_purge_targets", "s3_purge_target_immutable", "s3_purge_target_immutable", 27, false},
		{internal, "s3_purge_targets", "s3_purge_target_no_truncate", "local_blob_immutable_identity", 34, false},
		{internal, "s3_purge_successors", "s3_purge_successor_immutable", "local_blob_immutable_identity", 27, false},
		{internal, "s3_purge_successors", "s3_purge_successor_no_truncate", "local_blob_immutable_identity", 34, false},
		{internal, "s3_purge_v1_successors", "s3_purge_v1_successor_immutable", "local_blob_immutable_identity", 27, false},
		{internal, "s3_purge_v1_successors", "s3_purge_v1_successor_no_truncate", "local_blob_immutable_identity", 34, false},
		{internal, "s3_purge_copy_origins", "s3_purge_copy_origin_immutable", "local_blob_immutable_identity", 27, false},
		{internal, "s3_purge_copy_origins", "s3_purge_copy_origin_no_truncate", "local_blob_immutable_identity", 34, false},
		{internal, "s3_attachment_workspace_targets", "s3_attachment_workspace_target_immutable", "local_blob_immutable_identity", 27, false},
		{internal, "s3_attachment_workspace_targets", "s3_attachment_workspace_target_no_truncate", "local_blob_immutable_identity", 34, false},
		{internal, "s3_attachment_copy_sources", "s3_attachment_copy_source_immutable", "local_blob_immutable_identity", 27, false},
		{internal, "s3_attachment_copy_sources", "s3_attachment_copy_source_no_truncate", "local_blob_immutable_identity", 34, false},
		{internal, "s3_legacy_upload_evidence", "s3_legacy_upload_evidence_immutable", "local_blob_immutable_identity", 58, false},
		{internal, "s3_legacy_cutover_records", "s3_legacy_cutover_records_immutable", "local_blob_immutable_identity", 58, false},
		{internal, "s3_legacy_cutover_drafts", "s3_legacy_cutover_drafts_immutable", "local_blob_immutable_identity", 58, false},
		{"public", "attachment_uploads", "s3_legacy_capture_upload", "s3_legacy_capture_upload", 29, false},
		{"public", "record_attachments", "s3_legacy_capture_attachment", "s3_legacy_capture_parent", 29, false},
		{"public", "record_drafts", "s3_legacy_capture_draft", "s3_legacy_capture_parent", 29, false},
		{"public", "record_write_obligations", "s3_upload_dispatch_guard", "s3_upload_dispatch_guard", 19, false},
		{internal, "s3_portability_sources", "s3_portability_sources_immutable", "local_blob_immutable_identity", 58, false},
		{internal, "s3_portability_inventories", "s3_portability_inventories_immutable", "local_blob_immutable_identity", 58, false},
		{internal, "s3_purge_targets", "s3_control_check", "s3_control_check", 29, true},
		{"public", "blob_gc_deletions", "s3_control_check", "s3_control_check", 29, true},
		{"public", "record_portability_v1_targets", "s3_control_check", "s3_control_check", 29, true},
		{"public", "record_portability_v1_targets", "s3_link_v1_successor", "s3_link_v1_successor", 5, false},
	}
	for _, table := range []string{"record_export_jobs", "record_export_artifacts", "record_import_jobs", "record_import_artifacts", "record_import_plans", "record_import_entity_mappings", "record_attachments", "attachment_upload_parts", "blob_gc_pins", "blob_objects", "blob_publication_intents", "record_write_obligations", "record_write_obligation_targets"} {
		triggers = append(triggers, ordinaryC87Trigger{"public", table, "s3_reference_guard", "s3_reference_guard", 31, false}, ordinaryC87Trigger{"public", table, "s3_reference_check", "s3_reference_check", 25, true})
	}
	for _, table := range []string{"attachment_uploads", "attachment_processor_jobs", "record_drafts"} {
		triggers = append(triggers, ordinaryC87Trigger{"public", table, "s3_parent_guard", "s3_parent_guard", 27, false}, ordinaryC87Trigger{"public", table, "s3_parent_check", "s3_parent_check", 25, true})
	}
	for _, trigger := range triggers {
		var valid bool
		err := tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_trigger t
			join pg_catalog.pg_class c on c.oid=t.tgrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace
			join pg_catalog.pg_proc p on p.oid=t.tgfoid join pg_catalog.pg_namespace pn on pn.oid=p.pronamespace
			where n.nspname=$1 and c.relname=$2 and pg_catalog.pg_get_userbyid(c.relowner)=$7
			and t.tgname=$3 and t.tgtype::integer=$5 and not t.tgisinternal and t.tgenabled='O'
			and t.tgparentid=0 and t.tgdeferrable=$6 and t.tginitdeferred=$6
			and (t.tgconstraint<>0)=$6 and t.tgqual is null and t.tgnargs=0 and octet_length(t.tgargs)=0
			and t.tgattr=''::int2vector and t.tgoldtable is null and t.tgnewtable is null
			and pn.nspname='record_platform_internal' and p.proname=$4 and p.pronargs=0
			and p.prorettype='pg_catalog.trigger'::regtype and pg_catalog.pg_get_userbyid(p.proowner)=$7)`,
			trigger.schema, trigger.table, trigger.name, trigger.function, trigger.bits, trigger.deferred, owner).Scan(&valid)
		if err != nil {
			return fmt.Errorf("read C87 trigger %s.%s: %w", trigger.table, trigger.name, err)
		}
		if !valid {
			return fmt.Errorf("C87 trigger %s.%s differs", trigger.table, trigger.name)
		}
	}
	return nil
}

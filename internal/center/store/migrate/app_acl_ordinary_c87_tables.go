package migrate

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

type ordinaryC87Table struct {
	name string
	// A trailing ? identifies a nullable column; type names are regtype input.
	columns []string
	primary []string
}

func verifyOrdinaryComposeC87Tables(ctx context.Context, tx pgx.Tx, owner string) error {
	tables := []ordinaryC87Table{
		{"compose_membership_c87_binding", []string{"singleton boolean", "original_manifest bytea", "original_migrations bytea", "predecessor_manifest bytea", "predecessor_migrations bytea", "current_manifest bytea", "current_migrations bytea"}, []string{"singleton"}},
		{"s3_purge_preparations", []string{"operation_id text", "adapter text", "record_id text", "surface_digest bytea", "storage_binding bytea", "logical_rows bigint", "part_rows bigint", "workspace_digest bytea", "prepared_at timestamptz"}, []string{"operation_id", "adapter"}},
		{"s3_purge_targets", []string{"operation_id text", "adapter text", "blob_key text", "object_version text", "sha256_digest bytea", "size_bytes bigint", "metadata_present boolean", "obligation_ids text[]", "retained_evidence jsonb", "state text", "dispatch_id uuid?", "owner_generation bigint?", "attempt bigint", "retry_at timestamptz?", "outcome text?", "receipt_digest bytea?", "completed_at timestamptz?"}, []string{"operation_id", "adapter", "blob_key", "object_version"}},
		{"s3_purge_successors", []string{"operation_id text", "adapter text", "blob_key text", "object_version text", "successor_operation_id text", "successor_adapter text", "owner_evidence jsonb"}, []string{"operation_id", "adapter", "blob_key", "object_version", "successor_operation_id", "successor_adapter"}},
		{"s3_purge_v1_successors", []string{"operation_id text", "adapter text", "blob_key text", "object_version text", "successor_operation_id text", "successor_target_id text", "owner_evidence jsonb"}, []string{"operation_id", "adapter", "blob_key", "object_version", "successor_operation_id", "successor_target_id"}},
		{"s3_purge_copy_origins", []string{"operation_id text", "adapter text", "blob_key text", "object_version text", "attachment_id text", "copied_from_attachment_id text", "obligation_id text"}, []string{"operation_id", "adapter", "blob_key", "object_version", "attachment_id"}},
		{"s3_attachment_workspace_targets", []string{"operation_id text", "adapter text", "workspace_id text", "processor_job_id text", "attempt bigint", "workspace_path_digest bytea", "workspace_state text", "workspace_expires_at timestamptz", "removed_surface_digest bytea", "receipt_digest bytea", "removed_row_count bigint", "verified_absent_at timestamptz"}, []string{"operation_id", "workspace_id"}},
		{"s3_attachment_copy_sources", []string{"operation_id text", "blob_key text", "object_version text", "attachment_id text", "copied_from_attachment_id text", "obligation_id text"}, []string{"operation_id", "blob_key", "object_version"}},
		{"s3_legacy_upload_evidence", []string{"upload_id text", "attachment_id text", "draft_id text", "temporary_object_key text", "record_id text"}, []string{"upload_id", "attachment_id", "draft_id", "temporary_object_key", "record_id"}},
		{"s3_legacy_cutover_records", []string{"record_id text"}, []string{"record_id"}},
		{"s3_legacy_cutover_drafts", []string{"draft_id text"}, []string{"draft_id"}},
		{"s3_portability_sources", []string{"operation_id text", "source_kind text", "source_id text", "job_id text", "obligation_id text", "blob_key text", "object_version text", "sha256_digest bytea", "size_bytes bigint", "storage_binding bytea"}, []string{"operation_id", "source_kind", "source_id"}},
		{"s3_portability_inventories", []string{"operation_id text", "owners jsonb", "obligation_ids text[]"}, []string{"operation_id"}},
	}
	defaults := map[string]string{
		"compose_membership_c87_binding.singleton": "true",
		"s3_purge_preparations.prepared_at":        "clock_timestamp()",
		"s3_purge_targets.retained_evidence":       "'[]'::jsonb",
		"s3_purge_targets.state":                   "'pending'::text",
		"s3_purge_targets.attempt":                 "0",
		"s3_attachment_workspace_targets.adapter":  "'record_attachments'::text",
	}
	for _, table := range tables {
		var valid bool
		err := tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
			where n.nspname='record_platform_internal' and c.relname=$1 and c.relkind='r' and c.relpersistence='p'
			and not c.relispartition and not c.relrowsecurity and not c.relforcerowsecurity and pg_catalog.pg_get_userbyid(c.relowner)=$2
			and (select count(*) from pg_catalog.pg_attribute a where a.attrelid=c.oid and a.attnum>0 and not a.attisdropped)=$3
			and exists(select 1 from pg_catalog.pg_constraint k where k.conrelid=c.oid and k.contype='p' and k.convalidated and not k.condeferrable
			and (select array_agg(a.attname::text order by keys.ordinality) from unnest(k.conkey) with ordinality keys(attnum,ordinality)
			join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum=keys.attnum)=$4::text[])
			and not exists(select 1 from pg_catalog.pg_constraint k where k.conrelid=c.oid and not k.convalidated)
			and ($1 <> 'compose_membership_c87_binding' or (
			  (select count(*) from pg_catalog.pg_constraint k where k.conrelid=c.oid)=8
			  and (select count(*) from pg_catalog.pg_trigger t where t.tgrelid=c.oid and not t.tgisinternal)=1)))`, table.name, owner, len(table.columns), table.primary).Scan(&valid)
		if err != nil {
			return fmt.Errorf("read C87 table %s: %w", table.name, err)
		}
		if !valid {
			return fmt.Errorf("C87 table %s differs", table.name)
		}
		for index, column := range table.columns {
			parts := strings.SplitN(column, " ", 2)
			nullable := strings.HasSuffix(parts[1], "?")
			typ := strings.TrimSuffix(parts[1], "?")
			var expectedDefault any
			if value, ok := defaults[table.name+"."+parts[0]]; ok {
				expectedDefault = value
			}
			err = tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_attribute a
				join pg_catalog.pg_class c on c.oid=a.attrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace
				left join pg_catalog.pg_attrdef d on d.adrelid=a.attrelid and d.adnum=a.attnum
				where n.nspname='record_platform_internal' and c.relname=$1 and a.attnum=$2 and a.attname=$3
				and a.atttypid=pg_catalog.to_regtype($4) and a.attnotnull=$5 and not a.attisdropped
				and a.atttypmod=-1 and a.attidentity='' and a.attgenerated=''
				and pg_catalog.pg_get_expr(d.adbin,d.adrelid) is not distinct from $6::text)`,
				table.name, index+1, parts[0], typ, !nullable, expectedDefault).Scan(&valid)
			if err != nil {
				return fmt.Errorf("read C87 column %s.%s: %w", table.name, parts[0], err)
			}
			if !valid {
				return fmt.Errorf("C87 column %s.%s differs", table.name, parts[0])
			}
		}
	}
	return nil
}

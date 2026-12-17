package store

import (
	"bytes"
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/evidence"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
)

// validateRestoredPurgeReceipts checks immutable receipt material at the cut.
// It deliberately does not ask whether a retained object is still referenced
// now: references can expire or ordinary GC can run after the original purge.
func validateRestoredPurgeReceipts(ctx context.Context, tx pgx.Tx) error {
	// These locks cover the receipt and local task inventories used below,
	// including the tables read by the two historical proof functions.
	if _, err := tx.Exec(ctx, `lock table public.attachment_purge_preparations,
		public.attachment_purge_receipts, public.attachment_purge_targets,
		public.attachment_purge_workspace_targets, public.blob_gc_deletions,
		public.comparison_client_save_attempts, public.comparison_client_workbenches,
		public.content_workspace_purge_receipts, public.deletion_reservations,
		public.evidence_capture_intents, public.evidence_purge_receipts, public.evidence_snapshots,
		public.local_blob_gc_obligations, public.local_blob_key_anchors, public.local_blob_restore_provenance,
		public.markdown_client_draft_buffers, public.markdown_client_workspaces,
		public.record_activity_projection, public.record_activity_purge_receipts,
		public.record_activity_revision_intervals, public.record_activity_subjects, public.record_attachments,
		public.record_collaboration_purge_receipts, public.record_comparison_purge_receipts,
		public.record_core_purge_receipts, public.record_import_artifacts, public.record_import_jobs,
		public.record_markdown_client_purge_receipts, public.record_portability_cleanup_preparations,
		public.record_portability_cleanup_targets, public.record_portability_purge_receipts,
		public.record_purge_operations, public.record_revision_attachments, public.record_revision_evidence,
		public.record_search_documents, public.record_search_purge_receipts, public.record_search_subjects,
		public.record_write_obligation_targets, public.record_write_obligations, public.records
		in share row exclusive mode nowait`); err != nil {
		return fmt.Errorf("lock restored purge receipts: %w", ErrRecordDeletionStoreUnavailable)
	}

	// Attachment markers and portability use JSONB producer encodings, so their
	// exact preimages are reconstructed by PostgreSQL below. Other adapters use
	// the same Go digest helpers as their original consumers.
	rows, err := tx.Query(ctx, `with receipts as (
		select operation_id, adapter_name, removed_surface_digest, receipt_digest, removed_row_count, verified_absent_at from public.record_core_purge_receipts
		union all select operation_id, adapter_name, removed_surface_digest, receipt_digest, removed_row_count, verified_absent_at from public.record_markdown_client_purge_receipts
		union all select operation_id, adapter_name, removed_surface_digest, receipt_digest, removed_row_count, verified_absent_at from public.record_search_purge_receipts
		union all select operation_id, adapter_name, removed_surface_digest, receipt_digest, removed_row_count, verified_absent_at from public.record_activity_purge_receipts
		union all select operation_id, adapter_name, removed_surface_digest, receipt_digest, removed_row_count, verified_absent_at from public.record_comparison_purge_receipts
		union all select operation_id, adapter_name, removed_surface_digest, receipt_digest, removed_row_count, verified_absent_at from public.record_collaboration_purge_receipts
		union all select operation_id, surface_kind, null::bytea, receipt_digest, 0::bigint, completed_at from public.evidence_purge_receipts where surface_kind='record_evidence'
	), expected(name) as (values ('record_core'),('record_evidence'),('record_markdown_client'),('record_search'),('record_activity_projection'),('record_comparison'),('record_collaboration'))
	select o.operation_id, r.project_id, r.object_id, e.name, x.removed_surface_digest, x.receipt_digest, x.removed_row_count, x.verified_absent_at is not null
	from public.record_purge_operations o join public.deletion_reservations r on r.reservation_id=o.reservation_id
	cross join expected e left join receipts x on x.operation_id=o.operation_id and x.adapter_name=e.name
	where o.deletion_contract_version=2`)
	if err != nil {
		return fmt.Errorf("read restored purge receipts: %w", ErrRecordDeletionStoreUnavailable)
	}
	for rows.Next() {
		var op, project, record, name string
		var surface, receipt []byte
		var count *int64
		var completed bool
		if err := rows.Scan(&op, &project, &record, &name, &surface, &receipt, &count, &completed); err != nil {
			rows.Close()
			return fmt.Errorf("read restored purge receipt: %w", ErrRecordDeletionStoreUnavailable)
		}
		if count == nil || *count < 0 || !completed {
			rows.Close()
			return fmt.Errorf("invalid restored purge receipt: %w", ErrRecordDeletionStoreUnavailable)
		}
		var expectedSurface, expectedReceipt [32]byte
		switch name {
		case "record_core":
			expectedSurface = recorddeletion.RecordCoreSurfaceDigest()
			expectedReceipt = digestRecordCorePurgeReceipt(recorddeletion.DeletionOperation{OperationID: op}, expectedSurface, uint64(*count))
		case "record_evidence":
			expectedSurface = recorddeletion.RecordEvidenceSurfaceDigest()
			expectedReceipt = evidenceDeletionReceiptDigestForRestore(op, project, record, expectedSurface)
		case "record_markdown_client", "record_comparison", "record_collaboration":
			switch name {
			case "record_markdown_client":
				expectedSurface = recorddeletion.RecordMarkdownClientSurfaceDigest()
			case "record_comparison":
				expectedSurface = recorddeletion.RecordComparisonSurfaceDigest()
			case "record_collaboration":
				expectedSurface = recorddeletion.RecordCollaborationSurfaceDigest()
			}
			expectedReceipt = digestRecordPurgeBytes("houfeng.record-deletion.client-purge.v1", []byte(op), []byte(record), []byte(name), expectedSurface[:], recordPurgeUint64(uint64(*count)))
		case "record_search", "record_activity_projection":
			domain := "houfeng.record-search.deletion-receipt.v1"
			expectedSurface = recorddeletion.RecordSearchSurfaceDigest()
			if name == "record_activity_projection" {
				domain = "houfeng.record-activity.deletion-receipt.v1"
				expectedSurface = recorddeletion.RecordActivitySurfaceDigest()
			}
			expectedReceipt = digestRecordPurgeBytes(domain, []byte(op), []byte(project), []byte(record), expectedSurface[:], recordPurgeUint64(uint64(*count)))
		}
		if (name != "record_evidence" && !bytes.Equal(surface, expectedSurface[:])) || !bytes.Equal(receipt, expectedReceipt[:]) {
			rows.Close()
			return fmt.Errorf("invalid restored purge receipt: %w", ErrRecordDeletionStoreUnavailable)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read restored purge receipts: %w", ErrRecordDeletionStoreUnavailable)
	}
	rows.Close()

	attachmentSurface := recorddeletion.RecordAttachmentsSurfaceDigest()
	portabilitySurface := recorddeletion.RecordPortabilitySurfaceDigest()
	var bad bool
	if err := tx.QueryRow(ctx, restoredLocalPurgeReceiptSQL, attachmentSurface[:], portabilitySurface[:]).Scan(&bad); err != nil {
		return fmt.Errorf("read restored local purge receipts: %w", ErrRecordDeletionStoreUnavailable)
	}
	if bad {
		return fmt.Errorf("invalid restored local purge receipt: %w", ErrRecordDeletionStoreUnavailable)
	}
	if err := tx.QueryRow(ctx, restoredPurgedAdapterSurfacesSQL).Scan(&bad); err != nil {
		return fmt.Errorf("read restored purged surfaces: %w", ErrRecordDeletionStoreUnavailable)
	}
	if bad {
		return fmt.Errorf("invalid restored purged surfaces: %w", ErrRecordDeletionStoreUnavailable)
	}
	return nil
}

func evidenceDeletionReceiptDigestForRestore(op, project, record string, surface [32]byte) [32]byte {
	// Evidence appends its row count as an unframed uint64, unlike client receipts.
	return evidenceDeletionReceiptDigest(evidence.EvidenceDeletionCommand{
		PurgeTarget: recorddeletion.PurgeTarget{Operation: recorddeletion.DeletionOperation{
			OperationID: op, Object: recordplatform.ObjectRef{ProjectID: project, ObjectID: record},
		}}, SurfaceDigest: surface,
	}, 0)
}

// These checks use only the durable command and inventory, not the online
// responsibilities predicate, which evaluates current references and expiry.
const restoredLocalPurgeReceiptSQL = `
with ops as (
 select o.operation_id, r.project_id, r.object_id
 from public.record_purge_operations o join public.deletion_reservations r on r.reservation_id=o.reservation_id
 where o.deletion_contract_version=2
), attachment_material as (
 select p.operation_id,
   count(t.deletion_id) filter (where t.metadata_present and g.physical_delete_result in ('deleted','already_absent')) as physical_rows,
   coalesce(jsonb_agg(jsonb_build_array(t.blob_key,t.deletion_id,t.metadata_present,g.physical_delete_result,encode(g.receipt_digest,'hex')) order by t.blob_key)
     filter (where t.deletion_id is not null),'[]'::jsonb) as material
 from public.attachment_purge_preparations p
 left join public.attachment_purge_targets t using(operation_id)
 left join public.blob_gc_deletions g using(deletion_id) group by p.operation_id
), portability_material as (
 select p.operation_id,
   coalesce(jsonb_agg(jsonb_build_array(t.blob_key,t.deletion_id,g.physical_delete_result,encode(g.receipt_digest,'hex')) order by t.blob_key)
     filter (where t.deletion_id is not null),'[]'::jsonb) as material
 from public.record_portability_cleanup_preparations p
 left join public.record_portability_cleanup_targets t using(operation_id)
 left join public.blob_gc_deletions g using(deletion_id) group by p.operation_id
)
select
 exists (select 1 from ops o
   left join public.attachment_purge_preparations p using(operation_id)
   left join attachment_material m using(operation_id)
   where p.operation_id is null or p.record_id is distinct from o.object_id
     or p.surface_digest is distinct from $1::bytea
     or not record_platform_internal.workspace_purge_manifest_valid(o.operation_id)
     or (select count(*) from public.attachment_purge_receipts x where x.operation_id=o.operation_id and x.adapter_name='record_attachments')<>3
     or exists (select 1 from (values ('logical_attachment',p.logical_rows),('upload_part',p.upload_part_rows),('blob_object',m.physical_rows)) k(kind,removed)
       where not exists (select 1 from public.attachment_purge_receipts x where x.operation_id=o.operation_id
         and x.adapter_name='record_attachments' and x.surface_kind=k.kind and x.removed_surface_digest=$1::bytea
         and x.removed_row_count=k.removed and x.verified_absent_at is not null
         and x.object_version_digest=sha256(convert_to(jsonb_build_array('HOUFENG-ATTACHMENT-PURGE-V2',o.operation_id,k.kind)::text,'UTF8'))
         and x.receipt_digest=sha256(sha256(convert_to(jsonb_build_array('HOUFENG-ATTACHMENT-PURGE-V2',o.operation_id,encode($1::bytea,'hex'),p.logical_rows,p.upload_part_rows,m.physical_rows,m.material)::text,'UTF8'))
           ||sha256(convert_to(jsonb_build_array('HOUFENG-ATTACHMENT-PURGE-V2',o.operation_id,k.kind)::text,'UTF8')))))
 ) or exists (select 1 from ops o
   left join public.record_portability_cleanup_preparations p using(operation_id)
   left join portability_material m using(operation_id)
   left join public.record_portability_purge_receipts x on x.operation_id=o.operation_id and x.adapter_name='record_portability'
   where p.operation_id is null or p.record_id is distinct from o.object_id or p.surface_digest is distinct from $2::bytea
     or x.operation_id is null or x.removed_surface_digest is distinct from $2::bytea
     or x.removed_row_count is distinct from p.removed_rows or x.verified_absent_at is null
     or x.receipt_digest is distinct from sha256(convert_to(jsonb_build_array('HOUFENG-PORTABILITY-PURGE-V2',o.operation_id,encode($2::bytea,'hex'),p.removed_rows,m.material)::text,'UTF8'))
 ) or exists (select 1 from ops o join public.attachment_purge_preparations p using(operation_id)
   join public.attachment_purge_targets t using(operation_id) left join public.blob_gc_deletions g using(deletion_id)
   where g.deletion_id is null or (g.operation_id,g.namespace_id,g.incarnation_id,g.blob_key) is distinct from (o.operation_id,p.namespace_id,p.incarnation_id,t.blob_key)
     or g.project_id is distinct from o.project_id or g.purge_mode is distinct from 'permanent'
     or not coalesce(record_platform_internal.c85_local_completed_task_proof(g),false)
 ) or exists (select 1 from ops o join public.record_portability_cleanup_preparations p using(operation_id)
   join public.record_portability_cleanup_targets t using(operation_id) left join public.blob_gc_deletions g using(deletion_id)
   where g.deletion_id is null or (g.operation_id,g.namespace_id,g.incarnation_id,g.blob_key) is distinct from (o.operation_id,p.namespace_id,p.incarnation_id,t.blob_key)
     or g.project_id is distinct from o.project_id or g.purge_mode is distinct from 'permanent'
     or not coalesce(record_platform_internal.c85_local_completed_task_proof(g),false)
  ) or exists (select 1 from ops o join public.blob_gc_deletions g on g.operation_id=o.operation_id
    where g.project_id is distinct from o.project_id or g.purge_mode is distinct from 'permanent'
      or not coalesce(record_platform_internal.c85_local_completed_task_proof(g),false)
      -- The final-bind writer derives the present object's size from its
      -- materializer, even when that obligation is not a sealed task target.
      -- Operation-bound tasks cannot use the ordinary cross-incarnation path.
      or (g.final_was_present and not exists (select 1 from public.record_write_obligations w
        where w.namespace_id=g.namespace_id and w.incarnation_id=g.incarnation_id
          and w.canonical_key=g.blob_key and w.dispatched_at is not null
          and g.object_version='local-v2-'||w.obligation_id and g.size_bytes=w.size_bytes))
      or ((select count(*) from public.attachment_purge_targets t where t.operation_id=o.operation_id and t.deletion_id=g.deletion_id)
       + (select count(*) from public.record_portability_cleanup_targets t where t.operation_id=o.operation_id and t.deletion_id=g.deletion_id))=0
 ) or exists (select 1 from ops o join public.record_write_obligations w on w.project_id=o.project_id
   and (w.operation_id=o.operation_id or w.record_id=o.object_id or exists (select 1 from public.record_write_obligation_targets t where t.obligation_id=w.obligation_id and t.record_id=o.object_id))
   where not coalesce((
     (w.backend_kind='local' and w.cleanup_completed_at is not null and w.handed_off_at is not null
       and octet_length(w.cleanup_receipt)=32
       and ((w.cleanup_outcome in ('deleted','already_absent') and w.quota_settled_at is not null)
         or (w.cleanup_outcome='retained_referenced' and w.quota_settled_at is null))
       and (exists (select 1 from public.local_blob_gc_obligations l join public.blob_gc_deletions g using(deletion_id)
           where l.obligation_id=w.obligation_id and l.seal_obligation and coalesce(record_platform_internal.c85_local_completed_task_proof(g),false))
         or (not exists (select 1 from public.local_blob_gc_obligations l where l.obligation_id=w.obligation_id and l.seal_obligation)
           and w.cleanup_owner_id is not null and w.cleanup_generation>0 and w.cleanup_expires_at is not null and w.cleanup_dispatch_id is not null)))
     or (w.cleanup_completed_at is null and w.origin_kind='import_archive' and w.operation_id is null
       and exists (select 1 from public.record_write_obligation_targets t where t.obligation_id=w.obligation_id and t.record_id=o.object_id and t.handed_off_at is not null)
       and exists (select 1 from public.record_write_obligation_targets t join public.records live on live.project_id=w.project_id and live.record_id=t.record_id
         join public.record_import_jobs j on j.import_job_id=w.origin_id and j.project_id=w.project_id
         join public.record_import_artifacts a on a.import_job_id=j.import_job_id and a.artifact_role='archive' and a.obligation_id=w.obligation_id
         where t.obligation_id=w.obligation_id and t.record_id<>o.object_id and t.handed_off_at is null))
   ),false)
 )`

const restoredPurgedAdapterSurfacesSQL = `
select exists (
 select 1 from public.record_purge_operations o join public.deletion_reservations r on r.reservation_id=o.reservation_id
 where o.deletion_contract_version=2 and (
   exists(select 1 from public.record_attachments a where a.project_id=r.project_id and a.record_id=r.object_id)
   or exists(select 1 from public.record_revision_attachments x where x.record_id=r.object_id)
   or exists(select 1 from public.evidence_capture_intents x where x.record_id=r.object_id)
   or exists(select 1 from public.evidence_snapshots x where x.record_id=r.object_id)
   or exists(select 1 from public.record_revision_evidence x where x.record_id=r.object_id)
   or exists(select 1 from public.record_search_subjects x where x.record_id=r.object_id)
   or exists(select 1 from public.record_search_documents x where x.record_id=r.object_id)
   or exists(select 1 from public.record_activity_subjects x where x.record_id=r.object_id)
   or exists(select 1 from public.record_activity_projection x where x.record_id=r.object_id)
   or exists(select 1 from public.record_activity_revision_intervals x where x.record_id=r.object_id)
   or exists(select 1 from public.markdown_client_draft_buffers x where x.project_id=r.project_id and x.record_id=r.object_id)
   or exists(select 1 from public.markdown_client_workspaces x where x.project_id=r.project_id and x.record_id=r.object_id)
   or exists(select 1 from public.comparison_client_save_attempts x where x.project_id=r.project_id and (x.destination_record_id=r.object_id or r.object_id=any(x.source_record_ids)))
   or exists(select 1 from public.comparison_client_workbenches x where x.project_id=r.project_id and (x.destination_record_id=r.object_id or r.object_id=any(x.source_record_ids)))
 ))`

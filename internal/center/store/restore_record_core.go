package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/recorddeletion"
)

var errRestoredRecordCore = errors.New("restored record deletion core is inconsistent")

// validateRestoredRecordCore inspects durable V2 facts at the archived cut. The
// caller owns the transaction and must roll it back when validation fails.
func validateRestoredRecordCore(ctx context.Context, tx pgx.Tx) error {
	// Keep every inspected table stable until the enclosing restore commits.
	// The evidence participant may already hold some of these locks.
	if _, err := tx.Exec(ctx, `lock table
		public.attachment_purge_preparations, public.attachment_purge_targets,
		public.blob_gc_deletions, public.browser_record_cleanup_events,
		public.content_delivery_epochs, public.deletion_fence_leases,
		public.deletion_reservations, public.evidence_purge_receipts,
		public.record_activity_purge_receipts, public.record_collaboration_purge_receipts,
		public.record_comparison_purge_receipts, public.record_core_purge_receipts,
		public.record_deletion_gates, public.record_deletion_previews,
		public.record_domain_activities, public.record_drafts,
		public.record_markdown_client_purge_receipts, public.record_portability_purge_receipts,
		public.record_purge_operations, public.record_revisions,
		public.record_search_purge_receipts, public.records,
		record_platform_internal.record_trash_policy_bindings
		in share row exclusive mode nowait`); err != nil {
		return errRestoredRecordCore
	}

	var bad bool
	if err := tx.QueryRow(ctx, `select
		exists (
		  select 1 from public.record_purge_operations o
		  left join public.deletion_reservations r on r.reservation_id=o.reservation_id
		  left join public.record_deletion_gates g on g.operation_id=o.operation_id
		  left join public.record_deletion_previews p on p.operation_id=o.operation_id
		  left join record_platform_internal.record_trash_policy_bindings b on b.operation_id=o.operation_id
		  where o.deletion_contract_version=2 and (
		    r.reservation_id is null or g.operation_id is null or p.operation_id is null
		    or r.deletion_contract_version is distinct from 2
		    or (o.project_id,o.deployment_id,o.actor_id) is distinct from (p.project_id,p.deployment_id,p.actor_id)
		    or (r.reservation_id,r.project_id,r.object_kind,r.object_id,r.deletion_token_commitment,r.request_fingerprint,
		        r.actor_scope_digest,r.preview_binding_digest,r.preview_current_revision_id,r.preview_lock_version,
		        r.preview_authorization_epoch,r.preview_content_delivery_epoch,r.preview_dependency_graph_digest,
		        r.preview_backup_inventory_digest,r.preview_processor_inventory_digest,r.adapter_readiness_digest,r.adapter_preview_digest)
		       is distinct from
		       (p.reservation_id,p.project_id,'record'::text,p.record_id,p.deletion_token_commitment,p.request_fingerprint,
		        p.actor_scope_digest,p.binding_digest,p.expected_revision_id,p.expected_lock_version,
		        p.expected_authorization_epoch,p.content_delivery_epoch,p.dependency_graph_digest,
		        p.backup_inventory_digest,p.processor_inventory_digest,p.adapter_readiness_digest,p.adapter_preview_digest)
		    or (g.project_id,g.record_id,g.expected_lifecycle,g.expected_revision_id,g.expected_lock_version,
		        g.expected_authorization_epoch,g.actor_id,g.actor_scope_digest,g.request_fingerprint,g.binding_digest,g.authorization_evidence)
		       is distinct from
		       (p.project_id,p.record_id,p.expected_lifecycle,p.expected_revision_id,p.expected_lock_version,
		        p.expected_authorization_epoch,p.actor_id,p.actor_scope_digest,p.request_fingerprint,p.binding_digest,p.authorization_evidence)
		    or g.fence_epoch is distinct from r.fence_epoch
		    or g.fence_epoch::numeric is distinct from p.content_delivery_epoch::numeric + 1
		    or o.operation_state is distinct from 'online_purged' or o.completed_at is null or o.receipt_digest is null
		    or r.state is distinct from 'committed' or r.completed_at is null or r.recovery_replayed
		    or (o.owner_id,o.owner_generation,o.owner_expires_at) is distinct from ('',0::bigint,null::timestamptz)
		    or (r.owner_id,r.owner_generation,r.owner_expires_at) is distinct from ('',0::bigint,null::timestamptz)
		    or o.ledger_sequence is not null or o.ledger_entry_hash is not null or o.ledger_entry_type is not null
		    or o.witness_proof_digest is not null or o.retry_from is not null or o.release_epoch<>0
		    or r.preview_witness_sequence is not null or r.preview_witness_entry_hash is not null or r.release_epoch<>0
		    or (o.reason_code='user_confirmed' and b.operation_id is not null)
		    or (o.reason_code='retention_replay' and (b.operation_id is null or (b.record_id,b.actor_id) is distinct from (p.record_id,p.actor_id)))
		    or o.reason_code not in ('user_confirmed','retention_replay')
		    or exists (select 1 from public.deletion_fence_leases l where (l.project_id,l.object_kind,l.object_id)=(r.project_id,'record',r.object_id))
		    or (select count(*) from public.browser_record_cleanup_events e where e.operation_id=o.operation_id)<>1
		    or not exists (select 1 from public.browser_record_cleanup_events e where
		       (e.operation_id,e.project_id,e.record_id,e.cleanup_epoch,e.scopes) is not distinct from
		       (o.operation_id,g.project_id,g.record_id,g.fence_epoch,array['markdown_draft_buffer','markdown_workspace','comparison_workbench','comparison_save_attempt']::text[]))
		    or exists (select 1 from public.records x where x.record_id=r.object_id)
		    or exists (select 1 from public.record_revisions x where x.record_id=r.object_id)
		    or exists (select 1 from public.record_drafts x where x.record_id=r.object_id)
		    or exists (select 1 from public.record_domain_activities x where x.record_id=r.object_id)
		    or exists (select 1 from public.content_delivery_epochs x where (x.project_id,x.object_kind,x.object_id)=(r.project_id,'record',r.object_id))
		  )
		)
		or exists (select 1 from public.deletion_reservations r left join public.record_purge_operations o on o.reservation_id=r.reservation_id
		  where r.deletion_contract_version=2 and (o.operation_id is null or o.deletion_contract_version is distinct from 2))
		or exists (select 1 from public.record_deletion_gates g left join public.record_purge_operations o on o.operation_id=g.operation_id
		  where o.operation_id is null or o.deletion_contract_version is distinct from 2)
		or exists (select 1 from public.record_deletion_previews p left join public.record_purge_operations o on o.operation_id=p.operation_id
		  where p.operation_id is not null and (o.operation_id is null or o.deletion_contract_version is distinct from 2))`).Scan(&bad); err != nil || bad {
		return errRestoredRecordCore
	}
	return validateRestoredCoreAggregate(ctx, tx)
}

// Receipt material is independently checked by validateRestoredPurgeReceipts.
// Attachment receipts have three marker rows; their adapter digest is the
// canonical digest of the preparation and ordered target material instead.
func validateRestoredCoreAggregate(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `select o.operation_id,o.receipt_digest,v.name,v.surface,v.receipt
		from public.record_purge_operations o
		left join public.record_core_purge_receipts c on c.operation_id=o.operation_id and c.adapter_name='record_core'
		left join public.attachment_purge_preparations a on a.operation_id=o.operation_id
		left join lateral (
		  select sha256(convert_to(jsonb_build_array('HOUFENG-ATTACHMENT-PURGE-V2',a.operation_id,encode(a.surface_digest,'hex'),
		    a.logical_rows,a.upload_part_rows,
		    count(t.*) filter(where t.metadata_present and g.physical_delete_result in ('deleted','already_absent')),
		    coalesce(jsonb_agg(jsonb_build_array(t.blob_key,t.deletion_id,t.metadata_present,g.physical_delete_result,encode(g.receipt_digest,'hex'))
		      order by t.blob_key) filter(where t.deletion_id is not null),'[]'::jsonb))::text,'UTF8')) as receipt
		  from public.attachment_purge_targets t left join public.blob_gc_deletions g using(deletion_id)
		  where t.operation_id=a.operation_id
		) ar on a.operation_id is not null
		left join public.evidence_purge_receipts e on e.operation_id=o.operation_id and e.surface_kind='record_evidence'
		left join public.record_markdown_client_purge_receipts m on m.operation_id=o.operation_id and m.adapter_name='record_markdown_client'
		left join public.record_search_purge_receipts s on s.operation_id=o.operation_id and s.adapter_name='record_search'
		left join public.record_activity_purge_receipts ac on ac.operation_id=o.operation_id and ac.adapter_name='record_activity_projection'
		left join public.record_comparison_purge_receipts co on co.operation_id=o.operation_id and co.adapter_name='record_comparison'
		left join public.record_collaboration_purge_receipts cl on cl.operation_id=o.operation_id and cl.adapter_name='record_collaboration'
		left join public.record_portability_purge_receipts po on po.operation_id=o.operation_id and po.adapter_name='record_portability'
		cross join lateral (values
		  (1,'record_core',c.removed_surface_digest,c.receipt_digest),
		  (2,'record_attachments',a.surface_digest,ar.receipt),
		  (3,'record_evidence',$1::bytea,e.receipt_digest),
		  (4,'record_markdown_client',m.removed_surface_digest,m.receipt_digest),
		  (5,'record_search',s.removed_surface_digest,s.receipt_digest),
		  (6,'record_activity_projection',ac.removed_surface_digest,ac.receipt_digest),
		  (7,'record_comparison',co.removed_surface_digest,co.receipt_digest),
		  (8,'record_collaboration',cl.removed_surface_digest,cl.receipt_digest),
		  (9,'record_portability',po.removed_surface_digest,po.receipt_digest)
		) v(ordinal,name,surface,receipt)
		where o.deletion_contract_version=2 order by o.operation_id,v.ordinal`, evidenceSurfaceBytes())
	if err != nil {
		return errRestoredRecordCore
	}
	defer rows.Close()
	var operation string
	var expected []byte
	receipts := make(map[recorddeletion.AdapterName]recorddeletion.AdapterPurgeReceipt, 9)
	check := func() error {
		if operation == "" {
			return nil
		}
		digest, err := recorddeletion.OnlinePurgeReceiptDigest(operation, receipts)
		if err != nil || !bytes.Equal(digest[:], expected) {
			return errRestoredRecordCore
		}
		return nil
	}
	for rows.Next() {
		var id, name string
		var want, surface, receipt []byte
		if err := rows.Scan(&id, &want, &name, &surface, &receipt); err != nil {
			return errRestoredRecordCore
		}
		if id != operation {
			if err := check(); err != nil {
				return err
			}
			clear(receipts)
			operation, expected = id, want
		}
		if len(want) != sha256.Size || len(surface) != sha256.Size || len(receipt) != sha256.Size {
			return errRestoredRecordCore
		}
		adapter := recorddeletion.AdapterName(name)
		if _, exists := receipts[adapter]; exists {
			return errRestoredRecordCore
		}
		item := recorddeletion.AdapterPurgeReceipt{AdapterName: adapter, OperationID: id}
		copy(item.SurfaceDigest[:], surface)
		copy(item.ReceiptDigest[:], receipt)
		receipts[adapter] = item
	}
	if rows.Err() != nil {
		return errRestoredRecordCore
	}
	return check()
}

func evidenceSurfaceBytes() []byte {
	digest := recorddeletion.RecordEvidenceSurfaceDigest()
	return digest[:]
}

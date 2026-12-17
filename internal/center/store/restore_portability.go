package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// validateRestoredPortability checks durable ownership at the archived cut. It
// neither replays a deletion nor treats an expired artifact as absent. Locks
// remain held until the caller commits or rolls back the recovery transaction.
func validateRestoredPortability(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `lock table
		public.deletion_reservations,
		public.record_export_artifacts, public.record_export_jobs,
		public.record_import_artifacts, public.record_import_entity_mappings,
		public.record_import_jobs, public.record_import_plans,
		public.record_origin_tombstones, public.record_origins, public.record_portability_cleanup_preparations,
		public.record_purge_operations, public.record_write_obligation_targets,
		public.record_write_obligations, public.records
		in share row exclusive mode nowait`); err != nil {
		return errors.New("cannot lock restored portability inventory")
	}

	// NULL identity columns denote predecessor data. They are not evidence of a
	// current local publication or a record owner and must not be invented here.
	var invalid bool
	err := tx.QueryRow(ctx, `select
		exists (
			select 1 from public.record_import_entity_mappings m
			where m.owner_target_record_id is not null and 1 <> (
				select count(*) from public.record_import_entity_mappings owner
				where owner.import_plan_id=m.import_plan_id and owner.entity_kind='record'
				  and owner.target_id=m.owner_target_record_id and owner.birth_allocation_id is not null
			)
		)
		or exists (
			select 1 from public.record_export_artifacts a
			join public.record_export_jobs j on j.export_job_id=a.export_job_id
			left join public.record_write_obligations w on w.obligation_id=a.obligation_id
			where a.obligation_id is not null and (
				w.obligation_id is null or w.origin_kind<>'export_artifact' or w.origin_id<>j.export_job_id
				or w.record_id is distinct from j.record_id or a.artifact_kind<>j.export_kind
				or row(w.project_id,w.backend_kind,w.namespace_id,w.canonical_key,w.object_version,w.sha256_digest,w.size_bytes)
					is distinct from row(j.project_id,a.backend_kind,a.namespace_id,a.blob_key,a.object_version_id,a.sha256,a.byte_size)
				or w.outcome is distinct from 'materialized' or w.dispatch_id is null or w.dispatched_at is null
				or w.returned_at is null or w.published_at is null
				or encode(w.storage_binding,'hex') is distinct from (convert_from(w.registration_command,'UTF8')::jsonb)->>'storage_binding'
				or (convert_from(w.return_command,'UTF8')::jsonb)->>'dispatch_id' is distinct from w.dispatch_id::text
				or (convert_from(w.return_command,'UTF8')::jsonb)->>'outcome' is distinct from w.outcome
				or (convert_from(w.return_command,'UTF8')::jsonb)->>'version' is distinct from w.object_version
			)
		)
		or exists (
			select 1 from public.record_import_artifacts a
			join public.record_import_jobs j on j.import_job_id=a.import_job_id
			left join public.record_write_obligations w on w.obligation_id=a.obligation_id
			where a.artifact_role='archive' and (
				a.sha256 is distinct from j.archive_digest or (a.obligation_id is not null and (
					w.obligation_id is null or w.origin_kind<>'import_archive' or w.origin_id<>j.import_job_id
					or w.archive_digest is distinct from j.archive_digest
					or row(w.project_id,w.backend_kind,w.namespace_id,w.canonical_key,w.object_version,w.sha256_digest,w.size_bytes)
						is distinct from row(j.project_id,a.backend_kind,a.namespace_id,a.blob_key,a.object_version_id,a.sha256,a.byte_size)
					or w.outcome is distinct from 'materialized' or w.dispatch_id is null or w.dispatched_at is null
					or w.returned_at is null or w.published_at is null
					or encode(w.storage_binding,'hex') is distinct from (convert_from(w.registration_command,'UTF8')::jsonb)->>'storage_binding'
					or (convert_from(w.return_command,'UTF8')::jsonb)->>'dispatch_id' is distinct from w.dispatch_id::text
					or (convert_from(w.return_command,'UTF8')::jsonb)->>'outcome' is distinct from w.outcome
					or (convert_from(w.return_command,'UTF8')::jsonb)->>'version' is distinct from w.object_version
				))
			)
		)
		or exists (
			select 1 from public.record_import_plans p
			join public.record_import_entity_mappings m on m.import_plan_id=p.import_plan_id and m.entity_kind='record'
			join public.record_write_obligations w on w.origin_kind='import_archive' and w.origin_id=p.import_job_id
			where not exists (select 1 from public.record_write_obligation_targets target
				where target.obligation_id=w.obligation_id and target.record_id=m.target_id
				  and target.plan_digest=p.plan_digest and target.handed_off_at is null)
		)
		or exists (
			select 1 from public.record_write_obligations w
			join public.record_import_jobs j on j.import_job_id=w.origin_id
			where w.origin_kind='import_archive'
			  and (w.project_id is distinct from j.project_id or w.archive_digest is distinct from j.archive_digest)
		)
		-- A bound archive target and applied job prove the atomic import finish.
		-- If a target was purged, its archive tombstone can replace the origin;
		-- planning alone and predecessor jobs do not establish this proof.
		or exists (
			select 1 from public.record_import_jobs j
			where j.job_state='applied'
			  and exists (select 1 from public.record_write_obligations w
				join public.record_write_obligation_targets target on target.obligation_id=w.obligation_id
				where w.origin_kind='import_archive' and w.origin_id=j.import_job_id
				  and w.project_id=j.project_id and w.archive_digest=j.archive_digest and target.bound_at is not null)
			  and not exists (select 1 from public.record_origins o
				where o.project_id=j.project_id and o.origin_kind='import' and o.origin_digest=j.archive_digest)
			  and not exists (select 1 from public.record_write_obligations w
				join public.record_write_obligation_targets target on target.obligation_id=w.obligation_id
				join public.record_origin_tombstones tombstone on tombstone.project_id=w.project_id
				  and tombstone.origin_digest=w.archive_digest
				where w.origin_kind='import_archive' and w.origin_id=j.import_job_id
				  and w.project_id=j.project_id and w.archive_digest=j.archive_digest and target.handed_off_at is not null)
		)
		-- The local purge records the archive tombstone before handing off a
		-- target. The job may have disappeared at the final owner, while the
		-- obligation retains its original archive digest.
		or exists (
			select 1 from public.record_portability_cleanup_preparations p
			join public.record_write_obligation_targets target on target.record_id=p.record_id
			join public.record_write_obligations w on w.obligation_id=target.obligation_id
			where w.origin_kind='import_archive' and w.archive_digest is not null and target.handed_off_at is not null
			  and not exists (select 1 from public.record_origin_tombstones tombstone
				where tombstone.project_id=w.project_id and tombstone.origin_digest=w.archive_digest)
		)
		or exists (
			select 1 from public.record_portability_cleanup_preparations p
			where exists (select 1 from public.record_export_jobs j where j.record_id=p.record_id)
			   or exists (select 1 from public.record_origins o where o.project_id='default' and o.source_record_id=p.record_id)
			   or exists (select 1 from public.record_import_entity_mappings m
					where (m.entity_kind='record' and m.target_id=p.record_id)
					   or (m.entity_kind in ('evidence','attachment') and m.owner_target_record_id=p.record_id))
			   or exists (select 1 from public.record_write_obligations w
					where w.origin_kind='export_artifact' and w.record_id=p.record_id
					  and w.cleanup_completed_at is null)
			   or exists (select 1 from public.record_write_obligation_targets target
					join public.record_write_obligations w on w.obligation_id=target.obligation_id
					where target.record_id=p.record_id and w.origin_kind='import_archive'
					  and (target.handed_off_at is null or (w.cleanup_completed_at is null and not (
						w.operation_id is null and exists (
							select 1 from public.record_write_obligation_targets other
							join public.records live on live.project_id=w.project_id and live.record_id=other.record_id
							join public.record_import_jobs j on j.import_job_id=w.origin_id and j.project_id=w.project_id
							join public.record_import_artifacts a on a.import_job_id=j.import_job_id
							  and a.artifact_role='archive' and a.obligation_id=w.obligation_id
							where other.obligation_id=w.obligation_id and other.record_id<>p.record_id
							  and other.handed_off_at is null
						)
					  )))
				)
		)
		or exists (
			select 1 from public.record_purge_operations op
			join public.deletion_reservations r on r.reservation_id=op.reservation_id
			where op.deletion_contract_version=2 and op.operation_state='online_purged'
			  and (exists(select 1 from public.record_export_jobs j where j.record_id=r.object_id)
			    or exists(select 1 from public.record_origins o where o.project_id=r.project_id and o.source_record_id=r.object_id)
			    or exists(select 1 from public.record_import_entity_mappings m
			      where (m.entity_kind='record' and m.target_id=r.object_id)
			         or (m.entity_kind in ('evidence','attachment') and m.owner_target_record_id=r.object_id)))
		)`).Scan(&invalid)
	if err != nil {
		// Commands can contain private payloads; never include a database error
		// that might quote malformed stored JSON in an operator-facing message.
		return errors.New("cannot inspect restored portability inventory")
	}
	if invalid {
		return errors.New("restored portability ownership or provenance is inconsistent")
	}
	return nil
}

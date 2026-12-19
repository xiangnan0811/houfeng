-- Supported PDF processors have never written record data into their working
-- directories. Physical export bytes still require ordinary local V2 proof.
create function record_platform_internal.local_pdf_cleanup_eligible(target text)
returns boolean language plpgsql volatile security definer set search_path=pg_catalog as $$
begin
  return (with pdf_jobs as (
    select j.export_job_id from public.record_export_jobs j
    where j.project_id='default' and j.record_id=target and j.export_kind='pdf'
  )
  select not exists (
    -- A PDF artifact attached to a different kind of job has no proven route.
    select 1 from public.record_export_artifacts a
    join public.record_export_jobs j on j.export_job_id=a.export_job_id
    where j.project_id='default' and j.record_id=target and a.artifact_kind='pdf' and j.export_kind<>'pdf'
  ) and not exists (
    -- An obligation naming this record and a different record's PDF job is
    -- not owned by either route for purposes of this cleanup.
    select 1 from public.record_write_obligations o
    join public.record_export_jobs j on j.export_job_id=o.origin_id
    where o.origin_kind='export_artifact' and o.record_id=target
      and j.export_kind='pdf' and (j.project_id,j.record_id) is distinct from ('default',target)
  ) and not (exists (select 1 from pdf_jobs) and exists (
    -- An orphaned export responsibility cannot be classified as a different
    -- format once the record also has a PDF route.
    select 1 from public.record_write_obligations o
    where o.origin_kind='export_artifact' and o.record_id=target
      and not exists (select 1 from public.record_export_jobs j where j.export_job_id=o.origin_id)
  )) and not exists (
    select 1 from public.record_write_obligations o
    cross join lateral (select record_platform_internal.local_blob_command(o.registration_command,array[
      'obligation_id','writer_instance','request_seq','project_id','origin_kind','origin_id','origin_generation',
      'origin_owner_id','origin_owner_generation','origin_owner_expires_at','draft_id','plan_digest','archive_digest',
      'namespace_id','incarnation_id','backend_kind','storage_binding','key','sha256','size','publication_id',
      'target_record_id','target_attachment_id']) as v) registration
    cross join lateral (select case when o.return_command is not null then
      record_platform_internal.local_blob_command(o.return_command,array[
        'obligation_id','writer_instance','dispatch_id','outcome','version','key','sha256','size']) end as v) returned
    where o.origin_kind='export_artifact' and o.origin_id in (select export_job_id from pdf_jobs)
      and (o.record_id is distinct from target or o.backend_kind is distinct from 'local'
        or not exists (select 1 from public.local_blob_namespaces n
          where n.namespace_id=o.namespace_id and n.current_incarnation_id=o.incarnation_id and n.admission_state='active')
        or o.storage_binding is not null
        or o.temporary_key is distinct from 'sha256/.blob-tmp-'||o.obligation_id
        or (registration.v->>'obligation_id',registration.v->>'writer_instance',registration.v->>'request_seq',
            registration.v->>'project_id',registration.v->>'origin_kind',registration.v->>'origin_id',
            registration.v->>'origin_generation',registration.v->>'origin_owner_id',
            registration.v->>'origin_owner_generation',registration.v->>'plan_digest',registration.v->>'archive_digest',
            registration.v->>'namespace_id',registration.v->>'incarnation_id',registration.v->>'backend_kind',
            registration.v->>'storage_binding',registration.v->>'key',registration.v->>'sha256',
            registration.v->>'size',registration.v->>'publication_id')
          is distinct from (o.obligation_id,o.writer_instance::text,o.request_seq::text,
            o.project_id,o.origin_kind,o.origin_id,o.origin_generation::text,o.origin_owner_id,
            o.origin_owner_generation::text,encode(o.plan_digest,'hex'),encode(o.archive_digest,'hex'),
            o.namespace_id::text,o.incarnation_id::text,o.backend_kind,null::text,o.canonical_key,
            encode(o.sha256_digest,'hex'),o.size_bytes::text,o.publication_id)
        or (registration.v->>'origin_owner_expires_at')::timestamptz is distinct from o.origin_owner_expires_at
        or (o.return_command is not null and
          (returned.v->>'obligation_id',returned.v->>'writer_instance',returned.v->>'dispatch_id',
            returned.v->>'outcome',returned.v->>'version',returned.v->>'key',returned.v->>'sha256',returned.v->>'size')
          is distinct from (o.obligation_id,o.writer_instance::text,o.dispatch_id::text,o.outcome,
            o.object_version,o.canonical_key,encode(o.sha256_digest,'hex'),o.size_bytes::text))
        or (o.object_version is not null and
          (o.object_version !~ '^local-v2-rwo_[0-9a-f]{32}$' or not exists (
            select 1 from public.record_write_obligations creator
            cross join lateral (select record_platform_internal.local_blob_command(creator.registration_command,array[
              'obligation_id','writer_instance','request_seq','project_id','origin_kind','origin_id','origin_generation',
              'origin_owner_id','origin_owner_generation','origin_owner_expires_at','draft_id','plan_digest','archive_digest',
              'namespace_id','incarnation_id','backend_kind','storage_binding','key','sha256','size','publication_id',
              'target_record_id','target_attachment_id']) as v) registered
            cross join lateral (select case when creator.return_command is not null then
              record_platform_internal.local_blob_command(creator.return_command,array[
                'obligation_id','writer_instance','dispatch_id','outcome','version','key','sha256','size']) end as v) creator_return
            where creator.obligation_id=substr(o.object_version,10)
              and (creator.backend_kind,creator.namespace_id,creator.incarnation_id,creator.canonical_key,
                creator.sha256_digest,creator.size_bytes) is not distinct from
                (o.backend_kind,o.namespace_id,o.incarnation_id,o.canonical_key,o.sha256_digest,o.size_bytes)
              and creator.storage_binding is null and creator.dispatched_at is not null
              and creator.temporary_inode is not null
              and creator.temporary_key='sha256/.blob-tmp-'||creator.obligation_id
              and (creator.object_version is null or creator.object_version=o.object_version)
              and (registered.v->>'obligation_id',registered.v->>'writer_instance',registered.v->>'request_seq',
                registered.v->>'project_id',registered.v->>'origin_kind',registered.v->>'origin_id',
                registered.v->>'origin_generation',registered.v->>'origin_owner_id',registered.v->>'origin_owner_generation',
                registered.v->>'plan_digest',registered.v->>'archive_digest',registered.v->>'namespace_id',
                registered.v->>'incarnation_id',registered.v->>'backend_kind',registered.v->>'storage_binding',
                registered.v->>'key',registered.v->>'sha256',registered.v->>'size',registered.v->>'publication_id')
                is not distinct from (creator.obligation_id,creator.writer_instance::text,creator.request_seq::text,
                creator.project_id,creator.origin_kind,creator.origin_id,creator.origin_generation::text,creator.origin_owner_id,
                creator.origin_owner_generation::text,encode(creator.plan_digest,'hex'),encode(creator.archive_digest,'hex'),
                creator.namespace_id::text,creator.incarnation_id::text,creator.backend_kind,null::text,creator.canonical_key,
                encode(creator.sha256_digest,'hex'),creator.size_bytes::text,creator.publication_id)
              and (registered.v->>'origin_owner_expires_at')::timestamptz is not distinct from creator.origin_owner_expires_at
              and (creator.return_command is null or
                (creator_return.v->>'obligation_id',creator_return.v->>'writer_instance',creator_return.v->>'dispatch_id',
                  creator_return.v->>'outcome',creator_return.v->>'version',creator_return.v->>'key',
                  creator_return.v->>'sha256',creator_return.v->>'size') is not distinct from
                  (creator.obligation_id,creator.writer_instance::text,creator.dispatch_id::text,creator.outcome,
                  creator.object_version,creator.canonical_key,encode(creator.sha256_digest,'hex'),creator.size_bytes::text))
          ))))
  ) and (not exists (select 1 from pdf_jobs) or
    (select count(*) from public.local_blob_namespaces n where n.admission_state='active')=1)
  and not exists (
    select 1 from public.record_export_artifacts a
    join pdf_jobs j on j.export_job_id=a.export_job_id
    left join public.record_write_obligations o on o.obligation_id=a.obligation_id
      and o.origin_kind='export_artifact' and o.origin_id=j.export_job_id
    where a.artifact_kind<>'pdf' or o.obligation_id is null
      or a.backend_kind is distinct from 'local' or a.namespace_id is null
      or a.object_version_id is null or o.outcome is distinct from 'materialized'
      or o.dispatched_at is null or o.returned_at is null
      or (a.backend_kind,a.namespace_id,a.blob_key,a.object_version_id,a.sha256,a.byte_size)
        is distinct from (o.backend_kind,o.namespace_id,o.canonical_key,o.object_version,o.sha256_digest,o.size_bytes)
  ));
exception when data_exception then
  return false;
end $$;
revoke all on function record_platform_internal.local_pdf_cleanup_eligible(text) from public;

-- Patch exact installed predecessors so all earlier locking, replay, authority,
-- and local cleanup behavior remains in place.
do $migration$
declare definition text; anchor text; replacement text;
begin
  definition:=pg_get_functiondef('record_platform_internal.record_deletion_issuer_snapshot(text)'::regprocedure);
  anchor:=$anchor$  lifecycle := root.lifecycle;$anchor$;
  replacement:=$replacement$  if not record_platform_internal.local_pdf_cleanup_eligible($1) then
    raise exception using errcode='55000',message='PDF workspace cleanup evidence unavailable';
  end if;
  lifecycle := root.lifecycle;$replacement$;
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then
    raise exception 'PDF issuer predecessor mismatch';
  end if;
  execute replace(definition,anchor,replacement);

  definition:=pg_get_functiondef('public.local_portability_purge_prepare(bytea)'::regprocedure);
  anchor:=$anchor$    if exists(select 1 from public.record_export_jobs where export_job_id=any(export_jobs) and export_kind='pdf') then
      raise exception using errcode='55000',message='PDF workspace cleanup evidence unavailable';
    end if;$anchor$;
  replacement:=$replacement$    if not record_platform_internal.local_pdf_cleanup_eligible(p.record_id) then
      raise exception using errcode='55000',message='PDF workspace cleanup evidence unavailable';
    end if;$replacement$;
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then
    raise exception 'PDF portability predecessor mismatch';
  end if;
  execute replace(definition,anchor,replacement);
end $migration$;

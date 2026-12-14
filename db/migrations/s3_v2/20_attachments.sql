-- Workspace receipts are independent physical evidence. They survive removal of
-- the processor registry and are bound into the attachment preparation.
create table record_platform_internal.s3_attachment_workspace_targets (
  operation_id text not null,
  adapter text not null default 'record_attachments' check (adapter='record_attachments'),
  workspace_id text not null,
  processor_job_id text not null,
  attempt bigint not null check (attempt>=0),
  workspace_path_digest bytea not null check (octet_length(workspace_path_digest)=32),
  workspace_state text not null check (workspace_state='purged'),
  workspace_expires_at timestamptz not null,
  removed_surface_digest bytea not null check (octet_length(removed_surface_digest)=32),
  receipt_digest bytea not null check (octet_length(receipt_digest)=32),
  removed_row_count bigint not null check (removed_row_count>=0),
  verified_absent_at timestamptz not null,
  primary key(operation_id,workspace_id),
  foreign key(operation_id,adapter) references record_platform_internal.s3_purge_preparations(operation_id,adapter) on delete restrict
);
create trigger s3_attachment_workspace_target_immutable before update or delete
  on record_platform_internal.s3_attachment_workspace_targets for each row
  execute function record_platform_internal.local_blob_immutable_identity();
create trigger s3_attachment_workspace_target_no_truncate before truncate
  on record_platform_internal.s3_attachment_workspace_targets for each statement
  execute function record_platform_internal.local_blob_immutable_identity();
revoke all on record_platform_internal.s3_attachment_workspace_targets from public;

create function record_platform_internal.s3_attachment_workspace_manifest_valid(op text)
returns boolean language sql volatile security definer set search_path=pg_catalog as $$
  select exists(select 1 from record_platform_internal.s3_purge_preparations p
    where p.operation_id=op and p.adapter='record_attachments'
      and p.workspace_digest=sha256(convert_to(jsonb_build_array('HOUFENG-WORKSPACE-PURGE-MANIFEST-V2',op,
        coalesce((select jsonb_agg(jsonb_build_array(t.workspace_id,t.processor_job_id,t.attempt,encode(t.workspace_path_digest,'hex'),
          t.workspace_state,to_char(t.workspace_expires_at at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
          encode(t.removed_surface_digest,'hex'),encode(t.receipt_digest,'hex'),t.removed_row_count,
          to_char(t.verified_absent_at at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')) order by t.workspace_id collate "C")
          from record_platform_internal.s3_attachment_workspace_targets t where t.operation_id=op),'[]'::jsonb))::text,'UTF8'))
      and not exists(select 1 from record_platform_internal.s3_attachment_workspace_targets t
        left join public.content_workspace_purge_receipts r on r.workspace_id=t.workspace_id
        where t.operation_id=op and (r.workspace_id is null
          or (r.removed_surface_digest,r.receipt_digest,r.removed_row_count,r.verified_absent_at)
            is distinct from (t.removed_surface_digest,t.receipt_digest,t.removed_row_count,t.verified_absent_at)
          or not record_platform_internal.workspace_purge_receipt_valid(t.workspace_id,t.removed_surface_digest,
            t.receipt_digest,t.removed_row_count,t.verified_absent_at))))
$$;
revoke all on function record_platform_internal.s3_attachment_workspace_manifest_valid(text) from public;

create table record_platform_internal.s3_attachment_copy_sources (
  operation_id text not null,
  blob_key text not null,
  object_version text not null,
  attachment_id text not null,
  copied_from_attachment_id text not null,
  obligation_id text not null references public.record_write_obligations(obligation_id) on delete restrict,
  primary key(operation_id,blob_key,object_version),
  check (attachment_id<>copied_from_attachment_id)
);
create trigger s3_attachment_copy_source_immutable before update or delete
  on record_platform_internal.s3_attachment_copy_sources for each row
  execute function record_platform_internal.local_blob_immutable_identity();
create trigger s3_attachment_copy_source_no_truncate before truncate
  on record_platform_internal.s3_attachment_copy_sources for each statement
  execute function record_platform_internal.local_blob_immutable_identity();
revoke all on record_platform_internal.s3_attachment_copy_sources from public;

create function record_platform_internal.s3_attachment_copy_sources_valid(op text)
returns boolean language sql volatile security definer set search_path=pg_catalog as $$
  select not exists(select 1 from record_platform_internal.s3_purge_targets t
    left join record_platform_internal.s3_attachment_copy_sources c
      on (c.operation_id,c.blob_key,c.object_version)=(t.operation_id,t.blob_key,t.object_version)
    left join public.record_write_obligations w on w.obligation_id=c.obligation_id
    join record_platform_internal.s3_purge_preparations p on (p.operation_id,p.adapter)=(t.operation_id,t.adapter)
    where t.operation_id=op and t.adapter='record_attachments' and cardinality(t.obligation_ids)=0
      and (c.obligation_id is null or w.origin_kind not in ('upload','processor_preview','import_attachment')
        or (w.canonical_key,w.object_version,w.sha256_digest,w.size_bytes,w.storage_binding)
          is distinct from (t.blob_key,t.object_version,t.sha256_digest,t.size_bytes,p.storage_binding)
        or not record_platform_internal.record_portability_v1_s3_source_valid(to_jsonb(w),w.obligation_id)
        or not exists(select 1 from record_platform_internal.s3_purge_copy_origins origin
          join record_platform_internal.s3_purge_targets source on
            (source.operation_id,source.adapter,source.blob_key,source.object_version)=
            (origin.operation_id,origin.adapter,origin.blob_key,origin.object_version)
          join record_platform_internal.s3_purge_preparations source_p on
            (source_p.operation_id,source_p.adapter)=(source.operation_id,source.adapter)
          where (origin.blob_key,origin.object_version,origin.attachment_id,origin.copied_from_attachment_id,origin.obligation_id)=
            (c.blob_key,c.object_version,c.attachment_id,c.copied_from_attachment_id,c.obligation_id)
            and origin.adapter='record_attachments'
            and (source.sha256_digest,source.size_bytes,source_p.storage_binding)=
              (t.sha256_digest,t.size_bytes,p.storage_binding)
            and (origin.operation_id=op or (source.outcome='retained_referenced'
              and source.receipt_digest=record_platform_internal.s3_proof(source)
              and record_platform_internal.s3_retained_proof(source.operation_id,source.adapter,source.blob_key,source.object_version))))))
    and not exists(select 1 from record_platform_internal.s3_attachment_copy_sources c
      where c.operation_id=op and not exists(select 1 from record_platform_internal.s3_purge_targets t
        where t.operation_id=c.operation_id and t.adapter='record_attachments' and t.blob_key=c.blob_key
          and t.object_version=c.object_version and cardinality(t.obligation_ids)=0))
$$;
revoke all on function record_platform_internal.s3_attachment_copy_sources_valid(text) from public;

-- The command wrapper has already locked and admitted the original operation,
-- quota and physical tables; this routine runs in that same transaction.
create function record_platform_internal.s3_prepare_attachments(v jsonb)
returns void language plpgsql security definer set search_path=pg_catalog as $$
declare
  op text:=v->>'operation_id'; rid text:=v->>'record_id'; binding bytea:=decode(v->>'storage_binding','hex');
  p record_platform_internal.s3_purge_preparations;
  attachment_ids text[]; obligation_ids text[]; target record; ids text[];
  released_logical_bytes bigint; released_reserved_bytes bigint; logical_rows bigint; part_rows bigint;
  workspace_material jsonb; workspace_digest bytea;
begin
  perform record_platform_internal.s3_legacy_issuance_guard(rid);
  select * into p from record_platform_internal.s3_purge_preparations
    where operation_id=op and adapter='record_attachments';
  if found then
    if (p.record_id,p.surface_digest) is distinct from (rid,decode(v->>'surface_digest','hex'))
       or not record_platform_internal.s3_attachment_workspace_manifest_valid(op)
       or not record_platform_internal.s3_attachment_copy_sources_valid(op) then
      raise exception using errcode='55000',message='attachment S3 preparation conflict';
    end if;
    return;
  end if;

  select coalesce(array_agg(a.attachment_id order by a.attachment_id collate "C"),'{}'::text[]),
    coalesce(sum(a.logical_size_bytes) filter(where a.attachment_state='available'),0),
    coalesce(sum(a.logical_size_bytes) filter(where a.attachment_state not in ('available','rejected','expired')),0)
    into attachment_ids,released_logical_bytes,released_reserved_bytes from public.record_attachments a
    where a.record_id=rid or a.draft_id in (select d.draft_id from public.record_drafts d where d.record_id=rid);
  perform 1 from public.record_attachments where attachment_id=any(attachment_ids) order by attachment_id for update;
  perform 1 from public.attachment_uploads where attachment_id=any(attachment_ids) order by upload_id for update;
  perform 1 from public.attachment_processor_jobs where attachment_id=any(attachment_ids) order by processor_job_id for update;
  lock table public.content_processor_workspaces in share row exclusive mode;

  -- A deleted version does not revoke a presigned PUT or prove an in-flight
  -- remote write has stopped. The existing row has no closure witness.
  if exists(select 1 from public.attachment_uploads u where u.attachment_id=any(attachment_ids)
      and u.temporary_object_key is not null)
    or exists(select 1 from public.content_processor_workspaces w join public.attachment_processor_jobs j using(processor_job_id)
      left join public.content_workspace_purge_receipts r using(workspace_id)
      where j.attachment_id=any(attachment_ids) and (w.workspace_state<>'purged' or r.workspace_id is null
        or w.purged_at is distinct from r.verified_absent_at
        or not record_platform_internal.workspace_purge_receipt_valid(w.workspace_id,r.removed_surface_digest,
          r.receipt_digest,r.removed_row_count,r.verified_absent_at)))
    or exists(select 1 from public.blob_publication_intents publication where publication.publication_state<>'completed'
      and ((publication.owner_kind='upload' and publication.owner_id in
        (select u.upload_id from public.attachment_uploads u where u.attachment_id=any(attachment_ids)))
       or (publication.owner_kind='processor_preview' and publication.owner_id in
        (select j.processor_job_id from public.attachment_processor_jobs j where j.attachment_id=any(attachment_ids))))) then
    raise exception using errcode='55000',message='attachment writer or workspace closure unresolved';
  end if;

  select coalesce(array_agg(o.obligation_id order by o.obligation_id collate "C"),'{}'::text[]) into obligation_ids
    from public.record_write_obligations o where o.origin_kind in ('upload','processor_preview','import_attachment')
      and (o.record_id=rid or exists(select 1 from public.record_write_obligation_targets t
            where t.obligation_id=o.obligation_id and t.record_id=rid)
        or (o.origin_kind='upload' and o.origin_id in
          (select u.upload_id from public.attachment_uploads u where u.attachment_id=any(attachment_ids)))
        or (o.origin_kind='processor_preview' and o.origin_id in
          (select j.processor_job_id from public.attachment_processor_jobs j where j.attachment_id=any(attachment_ids))));
  perform 1 from public.record_write_obligations where obligation_id=any(obligation_ids) order by obligation_id for update;
  if exists(select 1 from public.record_write_obligations o where o.obligation_id=any(obligation_ids)
      and (o.storage_binding is distinct from binding or o.operation_id is not null and o.operation_id<>op
        or o.cleanup_completed_at is not null or o.cleanup_owner_id is not null
        or not record_platform_internal.record_portability_v1_s3_source_valid(to_jsonb(o),o.obligation_id))) then
    raise exception using errcode='55000',message='attachment S3 write responsibility unresolved';
  end if;
  if exists(select 1 from public.record_write_obligation_targets t where t.obligation_id=any(obligation_ids)
      and t.record_id<>rid and t.handed_off_at is null) then
    raise exception using errcode='55000',message='shared attachment write responsibility unresolved';
  end if;
  if exists(select 1 from public.attachment_upload_parts part join public.attachment_uploads u using(upload_id)
      left join public.record_write_obligations o on o.obligation_id=part.obligation_id
      left join public.blob_publication_intents publication on publication.publication_id=o.publication_id
      where u.attachment_id=any(attachment_ids) and (u.transport_kind<>'s3' or part.namespace_id is not null
        or o.obligation_id is null or not(o.obligation_id=any(obligation_ids))
        or o.origin_kind<>'upload' or o.origin_id<>u.upload_id
        or (o.canonical_key,o.object_version,o.sha256_digest,o.size_bytes) is distinct from
          ('sha256/'||encode(part.sha256_digest,'hex'),part.object_version,part.sha256_digest,part.size_bytes)
        or publication.obligation_id is distinct from o.obligation_id or publication.owner_kind is distinct from 'upload'
        or publication.owner_id is distinct from u.upload_id or publication.publication_state is distinct from 'completed'
        or publication.completion_outcome is distinct from 'consumed')) then
    raise exception using errcode='55000',message='attachment upload part provenance unresolved';
  end if;
  if exists(select 1 from public.record_attachments a join public.blob_objects b
      on (b.blob_key,b.object_version) in ((a.blob_key,a.blob_object_version),(a.preview_blob_key,a.preview_blob_object_version))
      where a.attachment_id=any(attachment_ids) and (b.backend_kind<>'s3' or b.namespace_id is not null)) then
    raise exception using errcode='55000',message='attachment backend requires another authority';
  end if;

  select cardinality(attachment_ids)
    +(select count(*) from public.attachment_uploads where attachment_id=any(attachment_ids))
    +(select count(*) from public.attachment_processor_jobs where attachment_id=any(attachment_ids))
    +(select count(*) from public.content_processor_workspaces w join public.attachment_processor_jobs j using(processor_job_id)
      where j.attachment_id=any(attachment_ids))
    +(select count(*) from public.record_revision_attachments where attachment_id=any(attachment_ids)) into logical_rows;
  select count(*) into part_rows from public.attachment_upload_parts part join public.attachment_uploads u using(upload_id)
    where u.attachment_id=any(attachment_ids);
  select coalesce(jsonb_agg(jsonb_build_array(w.workspace_id,w.processor_job_id,w.attempt,encode(w.workspace_path_digest,'hex'),
      w.workspace_state,to_char(w.expires_at at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),
      encode(r.removed_surface_digest,'hex'),encode(r.receipt_digest,'hex'),r.removed_row_count,
      to_char(r.verified_absent_at at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')) order by w.workspace_id collate "C"),'[]'::jsonb)
    into workspace_material from public.content_processor_workspaces w join public.attachment_processor_jobs j using(processor_job_id)
    join public.content_workspace_purge_receipts r using(workspace_id) where j.attachment_id=any(attachment_ids);
  workspace_digest:=sha256(convert_to(jsonb_build_array('HOUFENG-WORKSPACE-PURGE-MANIFEST-V2',op,workspace_material)::text,'UTF8'));
  insert into record_platform_internal.s3_purge_preparations(operation_id,adapter,record_id,surface_digest,storage_binding,logical_rows,part_rows,workspace_digest)
    values(op,'record_attachments',rid,decode(v->>'surface_digest','hex'),binding,logical_rows,part_rows,workspace_digest);
  insert into record_platform_internal.s3_attachment_workspace_targets(operation_id,workspace_id,processor_job_id,attempt,workspace_path_digest,
      workspace_state,workspace_expires_at,removed_surface_digest,receipt_digest,removed_row_count,verified_absent_at)
    select op,w.workspace_id,w.processor_job_id,w.attempt,w.workspace_path_digest,w.workspace_state,w.expires_at,
      r.removed_surface_digest,r.receipt_digest,r.removed_row_count,r.verified_absent_at
    from public.content_processor_workspaces w join public.attachment_processor_jobs j using(processor_job_id)
    join public.content_workspace_purge_receipts r using(workspace_id) where j.attachment_id=any(attachment_ids);
  if not record_platform_internal.s3_attachment_workspace_manifest_valid(op) then
    raise exception using errcode='55000',message='workspace purge manifest conflict';
  end if;
  update public.record_write_obligations set operation_id=op,handed_off_at=coalesce(handed_off_at,clock_timestamp())
    where obligation_id=any(obligation_ids);
  update public.record_write_obligation_targets set handed_off_at=coalesce(handed_off_at,clock_timestamp())
    where obligation_id=any(obligation_ids) and record_id=rid;

  for target in
    select distinct x.blob_key,x.object_version,x.sha256_digest,x.size_bytes from (
      select b.blob_key,b.object_version,b.sha256_digest,b.size_bytes from public.blob_objects b
        join public.record_attachments a on (b.blob_key,b.object_version) in
          ((a.blob_key,a.blob_object_version),(a.preview_blob_key,a.preview_blob_object_version))
        where a.attachment_id=any(attachment_ids)
      union all select 'sha256/'||encode(part.sha256_digest,'hex'),part.object_version,part.sha256_digest,part.size_bytes
        from public.attachment_upload_parts part join public.attachment_uploads u using(upload_id) where u.attachment_id=any(attachment_ids)
      union all select o.canonical_key,o.object_version,o.sha256_digest,o.size_bytes
        from public.record_write_obligations o where o.obligation_id=any(obligation_ids)
    ) x order by x.blob_key,x.object_version
  loop
    select coalesce(array_agg(o.obligation_id order by o.obligation_id collate "C"),'{}'::text[]) into ids
      from public.record_write_obligations o where o.obligation_id=any(obligation_ids)
        and (o.canonical_key,o.object_version,o.sha256_digest,o.size_bytes)=
          (target.blob_key,target.object_version,target.sha256_digest,target.size_bytes);
    if cardinality(ids)=0 and not exists(select 1 from public.record_attachments a
      where a.attachment_id=any(attachment_ids) and a.copied_from_attachment_id is not null
        and ((a.blob_key,a.blob_object_version)=(target.blob_key,target.object_version)
          or (a.preview_blob_key,a.preview_blob_object_version)=(target.blob_key,target.object_version))) then
      raise exception using errcode='55000',message='attachment target has no owned write or copied source';
    end if;
    perform record_platform_internal.s3_add_target(op,'record_attachments',target.blob_key,target.object_version,
      target.sha256_digest,target.size_bytes,exists(select 1 from public.blob_objects b
        where (b.blob_key,b.object_version,b.sha256_digest,b.size_bytes,b.backend_kind)=
          (target.blob_key,target.object_version,target.sha256_digest,target.size_bytes,'s3')),ids);
    if cardinality(ids)=0 then
      insert into record_platform_internal.s3_attachment_copy_sources
        (operation_id,blob_key,object_version,attachment_id,copied_from_attachment_id,obligation_id)
        select op,target.blob_key,target.object_version,a.attachment_id,a.copied_from_attachment_id,w.obligation_id
        from public.record_attachments a join record_platform_internal.s3_purge_copy_origins origin
          on (origin.blob_key,origin.object_version,origin.attachment_id,origin.copied_from_attachment_id)=
            (target.blob_key,target.object_version,a.attachment_id,a.copied_from_attachment_id)
        join record_platform_internal.s3_purge_targets source on
          (source.operation_id,source.adapter,source.blob_key,source.object_version)=
          (origin.operation_id,origin.adapter,origin.blob_key,origin.object_version)
        join record_platform_internal.s3_purge_preparations source_p on
          (source_p.operation_id,source_p.adapter)=(source.operation_id,source.adapter)
        join public.record_write_obligations w on w.obligation_id=origin.obligation_id
        where a.attachment_id=any(attachment_ids) and a.copied_from_attachment_id is not null
          and ((a.blob_key,a.blob_object_version)=(target.blob_key,target.object_version)
            or (a.preview_blob_key,a.preview_blob_object_version)=(target.blob_key,target.object_version))
          and origin.adapter='record_attachments' and source_p.storage_binding=binding
          and (source.sha256_digest,source.size_bytes)=(target.sha256_digest,target.size_bytes)
          and (origin.operation_id=op or (source.outcome='retained_referenced'
            and source.receipt_digest=record_platform_internal.s3_proof(source)
            and record_platform_internal.s3_retained_proof(source.operation_id,source.adapter,source.blob_key,source.object_version)))
          and w.origin_kind in ('upload','processor_preview','import_attachment') and w.storage_binding=binding
          and (w.canonical_key,w.object_version,w.sha256_digest,w.size_bytes)=
            (target.blob_key,target.object_version,target.sha256_digest,target.size_bytes)
          and record_platform_internal.record_portability_v1_s3_source_valid(to_jsonb(w),w.obligation_id)
        order by a.attachment_id collate "C",w.obligation_id collate "C" limit 1;
      if not found then raise exception using errcode='55000',message='copied attachment writer provenance unavailable'; end if;
    end if;
  end loop;
  if not record_platform_internal.s3_attachment_copy_sources_valid(op) then
    raise exception using errcode='55000',message='copied attachment provenance conflict';
  end if;

  delete from public.content_processor_workspaces w using public.attachment_processor_jobs j
    where w.processor_job_id=j.processor_job_id and j.attachment_id=any(attachment_ids);
  delete from public.attachment_processor_jobs where attachment_id=any(attachment_ids);
  delete from public.attachment_upload_parts part using public.attachment_uploads u
    where part.upload_id=u.upload_id and u.attachment_id=any(attachment_ids);
  delete from public.attachment_uploads where attachment_id=any(attachment_ids);
  delete from public.record_revision_attachments where attachment_id=any(attachment_ids);
  delete from public.record_attachments where attachment_id=any(attachment_ids);
  if released_logical_bytes>0 or released_reserved_bytes>0 then
    update public.attachment_quota_accounts set logical_bytes=logical_bytes-released_logical_bytes,
      reserved_bytes=reserved_bytes-released_reserved_bytes,quota_version=quota_version+1,updated_at=clock_timestamp()
      where project_id='default' and logical_bytes>=released_logical_bytes
        and reserved_bytes>=released_reserved_bytes;
    if not found then raise exception using errcode='55000',message='attachment purge quota settlement conflict'; end if;
  end if;
end $$;
revoke all on function record_platform_internal.s3_prepare_attachments(jsonb) from public;

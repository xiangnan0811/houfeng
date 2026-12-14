-- The caller's observed compound owner is never reconstructed from stored state.
create function record_platform_internal.s3_authority(v jsonb)
returns void language plpgsql security definer set search_path=pg_catalog as $$
declare surfaces text[]; item text; material bytea; expected bytea;
begin
  perform record_platform_internal.record_deletion_worker_admit_v2();
  if v->>'operation_id' !~ '^rpo_[a-z0-9]{1,64}$'
    or v->>'reservation_id' !~ '^drs_[a-z0-9]{1,64}$'
    or v->>'record_id' !~ '^(rec_[a-z0-9]{1,64}|rec2_[0-9a-f]{32})$'
    or v->>'owner_id' !~ '^[a-z0-9_-]{1,128}$'
    or (v->>'owner_generation')::bigint<1 or (v->>'fence_epoch')::bigint<1
    or v->>'owner_expires_at' !~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,6})?(Z|[+-][0-9]{2}:[0-9]{2})$'
    or v->>'surface_digest' !~ '^[0-9a-f]{64}$'
    or v->>'storage_binding' !~ '^[0-9a-f]{64}$' then
    raise exception using errcode='22023',message='invalid S3 purge identity';
  end if;
  surfaces:=case v->>'adapter'
    when 'record_attachments' then array['attachment_processor_jobs','attachment_purge_receipts','attachment_quota_accounts','attachment_upload_parts','attachment_uploads','blob_gc_deletions','blob_gc_pins','blob_objects','blob_publication_intents','content_processor_workspaces','content_workspace_purge_receipts','record_attachments','record_revision_attachments']
    when 'record_portability' then array['record_export_artifacts','record_export_jobs','record_import_artifacts','record_import_entity_mappings','record_import_jobs','record_import_plans','record_origin_tombstones','record_origins','record_portability_purge_receipts']
    else null end;
  if surfaces is null then raise exception using errcode='22023',message='invalid S3 purge adapter'; end if;
  material:=record_platform_internal.client_purge_field(convert_to('houfeng.record-deletion.adapter-surfaces.v1','UTF8'))
    ||int8send(1::bigint)||record_platform_internal.client_purge_field(convert_to(v->>'adapter','UTF8'))
    ||int8send(cardinality(surfaces)::bigint);
  foreach item in array surfaces loop
    material:=material||record_platform_internal.client_purge_field(convert_to(item,'UTF8'));
  end loop;
  expected:=record_platform_internal.digest(material,'sha256');
  if decode(v->>'surface_digest','hex') is distinct from expected then
    raise exception using errcode='42501',message='S3 purge surface mismatch';
  end if;
  perform record_platform_internal.local_blob_cleanup_operation(v->>'operation_id',v->>'owner_id',
    (v->>'owner_generation')::bigint,(v->>'owner_expires_at')::timestamptz,v->>'record_id');
  if not exists(select 1 from public.record_purge_operations o
      join public.deletion_reservations r on r.reservation_id=o.reservation_id
      where o.operation_id=v->>'operation_id' and r.reservation_id=v->>'reservation_id'
        and r.project_id='default' and r.object_kind='record' and r.object_id=v->>'record_id'
        and r.fence_epoch=(v->>'fence_epoch')::bigint and r.deletion_contract_version=2) then
    raise exception using errcode='42501',message='S3 purge operation identity mismatch';
  end if;
end $$;

create function public.record_s3_purge_v2(bytea)
returns jsonb language plpgsql security definer set search_path=pg_catalog as $$
declare v jsonb; p record_platform_internal.s3_purge_preparations;
  t record_platform_internal.s3_purge_targets; result jsonb; action text; dispatch uuid;
begin
  v:=record_platform_internal.record_deletion_command($1,
    array['operation_id','record_id','reservation_id','fence_epoch','owner_id','owner_generation',
      'owner_expires_at','surface_digest','adapter','storage_binding','action','blob_key',
      'object_version','dispatch_id','outcome'],array['fence_epoch','owner_generation']);
  action:=v->>'action';
  if action not in ('prepare','claim','authorize','complete','retry','finish','verify') then
    raise exception using errcode='22023',message='invalid S3 purge action';
  end if;
  if action in ('prepare','finish','verify') then
    if v->>'blob_key'<>'' or v->>'object_version'<>'' or v->>'dispatch_id'<>'' or v->>'outcome'<>'' then
      raise exception using errcode='22023',message='invalid S3 purge action fields'; end if;
  else
    if v->>'blob_key'='' or v->>'object_version'='' or v->>'object_version'='null'
      or v->>'dispatch_id' !~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
      or (action='complete' and v->>'outcome' not in ('deleted','already_absent'))
      or (action<>'complete' and v->>'outcome'<>'') then
      raise exception using errcode='22023',message='invalid S3 purge target fields'; end if;
    dispatch:=(v->>'dispatch_id')::uuid;
  end if;
  perform record_platform_internal.s3_authority(v);
  -- The portability epoch precedes source-table locks. NOWAIT breaks the reverse
  -- ordering of older paths that already hold this epoch before taking authority.
  begin
    perform 1 from record_platform_internal.record_portability_v1_epoch where singleton for update nowait;
    if not found then raise exception using errcode='55000',message='S3 purge serialization unavailable'; end if;
    update record_platform_internal.record_portability_v1_epoch
      set epoch=case when epoch=9223372036854775807 then 0 else epoch+1 end where singleton;
    perform 1 from public.attachment_quota_accounts where project_id='default' for update nowait;
    if not found then raise exception using errcode='55000',message='S3 purge quota unavailable'; end if;
    lock table public.blob_objects in share row exclusive mode nowait;
    lock table public.attachment_upload_parts in share row exclusive mode nowait;
    lock table public.record_export_jobs,public.record_import_jobs,public.record_import_plans,
      public.record_export_artifacts,public.record_import_artifacts,public.record_import_entity_mappings,
      public.record_attachments,public.attachment_uploads,public.attachment_processor_jobs,public.record_drafts,
      public.blob_gc_pins,public.blob_publication_intents,public.record_write_obligations,
      public.record_write_obligation_targets,public.blob_gc_deletions in share row exclusive mode nowait;
  exception when lock_not_available then
    raise exception using errcode='40001',message='S3 purge source route changed; restart transaction';
  end;
  perform record_platform_internal.s3_authority(v);
  if action='prepare' then
    if v->>'adapter'='record_attachments' then
      perform record_platform_internal.s3_prepare_attachments(v);
    else
      perform record_platform_internal.s3_prepare_portability(v);
    end if;
  end if;
  select x.* into p from record_platform_internal.s3_purge_preparations x
    where x.operation_id=v->>'operation_id' and x.adapter=v->>'adapter';
  -- The observed route on an empty preparation is diagnostic only. A later
  -- owner may correct its configuration without changing the empty receipt.
  if not found or (p.record_id,p.surface_digest) is distinct from
      (v->>'record_id',decode(v->>'surface_digest','hex'))
    or (p.storage_binding is distinct from decode(v->>'storage_binding','hex') and exists(
      select 1 from record_platform_internal.s3_purge_targets x
        where x.operation_id=p.operation_id and x.adapter=p.adapter)) then
    raise exception using errcode='55000',message='S3 purge preparation unavailable or binding mismatch';
  end if;
  if action='prepare' then
    for t in select x.* from record_platform_internal.s3_purge_targets x
      where x.operation_id=p.operation_id and x.adapter=p.adapter and x.state='pending'
      order by x.blob_key collate "C",x.object_version collate "C" for update
    loop
      if record_platform_internal.s3_referenced(t.blob_key,t.object_version) then
        perform record_platform_internal.s3_seal(t.operation_id,t.adapter,t.blob_key,t.object_version,'retained_referenced');
      end if;
    end loop;
    select coalesce(jsonb_agg(jsonb_build_object('blob_key',x.blob_key,'object_version',x.object_version,
      'sha256_digest',encode(x.sha256_digest,'hex'),'size_bytes',x.size_bytes)
      order by x.blob_key collate "C",x.object_version collate "C"),'[]'::jsonb) into result
      from record_platform_internal.s3_purge_targets x
      where x.operation_id=p.operation_id and x.adapter=p.adapter and x.state<>'completed';
  elsif action in ('finish','verify') then
    result:=record_platform_internal.s3_finish(p.operation_id,p.adapter,action='verify');
  else
    select x.* into t from record_platform_internal.s3_purge_targets x
      where x.operation_id=p.operation_id and x.adapter=p.adapter and x.blob_key=v->>'blob_key'
        and x.object_version=v->>'object_version' for update;
    if not found then raise exception using errcode='55000',message='S3 purge target unavailable'; end if;
    if action='claim' then
      if t.state='claimed' and t.dispatch_id=dispatch and t.owner_generation=(v->>'owner_generation')::bigint then
        null;
      elsif (t.state='pending' or (t.state='retry_wait' and t.retry_at<=clock_timestamp())
          or (t.state='claimed' and t.owner_generation<(v->>'owner_generation')::bigint))
          and t.dispatch_id is distinct from dispatch then
        if record_platform_internal.s3_referenced(t.blob_key,t.object_version) then
          raise exception using errcode='55000',message='S3 purge target is referenced'; end if;
        update record_platform_internal.s3_purge_targets x set state='claimed',dispatch_id=dispatch,
          owner_generation=(v->>'owner_generation')::bigint,attempt=x.attempt+1,retry_at=null
          where x.operation_id=t.operation_id and x.adapter=t.adapter and x.blob_key=t.blob_key
            and x.object_version=t.object_version returning x.* into t;
      else
        raise exception using errcode='55000',message='S3 purge claim unavailable';
      end if;
      result:=jsonb_build_object('blob_key',t.blob_key,'object_version',t.object_version,
        'sha256_digest',encode(t.sha256_digest,'hex'),'size_bytes',t.size_bytes);
    elsif action='authorize' then
      if t.state<>'claimed' or t.dispatch_id is distinct from dispatch
        or t.owner_generation is distinct from (v->>'owner_generation')::bigint
        or record_platform_internal.s3_referenced(t.blob_key,t.object_version) then
        raise exception using errcode='42501',message='S3 purge dispatch unavailable'; end if;
      result:=jsonb_build_object('blob_key',t.blob_key,'object_version',t.object_version,
        'sha256_digest',encode(t.sha256_digest,'hex'),'size_bytes',t.size_bytes);
    elsif action='complete' then
      if t.dispatch_id is distinct from dispatch or t.owner_generation is distinct from (v->>'owner_generation')::bigint then
        raise exception using errcode='42501',message='S3 purge dispatch unavailable'; end if;
      if t.state='completed' then
        if t.outcome is distinct from v->>'outcome' or t.receipt_digest is distinct from record_platform_internal.s3_proof(t) then
          raise exception using errcode='55000',message='S3 purge completion conflict'; end if;
      elsif t.state='claimed' then
        if record_platform_internal.s3_referenced(t.blob_key,t.object_version) then
          raise exception using errcode='55000',message='S3 purge target is referenced'; end if;
        perform record_platform_internal.s3_seal(t.operation_id,t.adapter,t.blob_key,t.object_version,v->>'outcome');
      else
        raise exception using errcode='55000',message='S3 purge completion unavailable';
      end if;
      result:='{}'::jsonb;
    else
      if t.dispatch_id is distinct from dispatch or t.owner_generation is distinct from (v->>'owner_generation')::bigint then
        raise exception using errcode='42501',message='S3 purge dispatch unavailable'; end if;
      if t.state='claimed' then
        update record_platform_internal.s3_purge_targets x set state='retry_wait',retry_at=clock_timestamp()+interval '30 seconds'
          where x.operation_id=t.operation_id and x.adapter=t.adapter and x.blob_key=t.blob_key and x.object_version=t.object_version;
      elsif t.state<>'retry_wait' then
        raise exception using errcode='55000',message='S3 purge retry unavailable';
      end if;
      result:='{}'::jsonb;
    end if;
  end if;
  perform record_platform_internal.s3_authority(v);
  return result;
end $$;
revoke all on function record_platform_internal.s3_authority(jsonb),public.record_s3_purge_v2(bytea) from public;

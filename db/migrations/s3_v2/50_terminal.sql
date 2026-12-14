-- Terminal evidence is derived from the immutable preparation and the exact
-- completed targets. These helpers run only under the caller's operation locks.
create function record_platform_internal.s3_terminal_surface(kind text)
returns bytea language plpgsql immutable security definer set search_path=pg_catalog as $$
declare surfaces text[]; item text; material bytea;
begin
  surfaces:=case kind
    when 'record_attachments' then array['attachment_processor_jobs','attachment_purge_receipts','attachment_quota_accounts','attachment_upload_parts','attachment_uploads','blob_gc_deletions','blob_gc_pins','blob_objects','blob_publication_intents','content_processor_workspaces','content_workspace_purge_receipts','record_attachments','record_revision_attachments']
    when 'record_portability' then array['record_export_artifacts','record_export_jobs','record_import_artifacts','record_import_entity_mappings','record_import_jobs','record_import_plans','record_origin_tombstones','record_origins','record_portability_purge_receipts']
    else null end;
  if surfaces is null then return null; end if;
  material:=record_platform_internal.client_purge_field(convert_to('houfeng.record-deletion.adapter-surfaces.v1','UTF8'))
    ||int8send(1::bigint)||record_platform_internal.client_purge_field(convert_to(kind,'UTF8'))||int8send(cardinality(surfaces)::bigint);
  foreach item in array surfaces loop
    material:=material||record_platform_internal.client_purge_field(convert_to(item,'UTF8'));
  end loop;
  return record_platform_internal.digest(material,'sha256');
end $$;
revoke all on function record_platform_internal.s3_terminal_surface(text) from public;

-- The live-reference routine selects a non-completed target for dispatch.
-- Terminal verification instead rediscovers owners against this exact completed
-- target, so a historical target never adopts another operation's identity.
create function record_platform_internal.s3_target_absent(t record_platform_internal.s3_purge_targets)
returns boolean language plpgsql volatile security definer set search_path=pg_catalog as $$
declare p record_platform_internal.s3_purge_preparations; evidence jsonb;
begin
  select * into strict p from record_platform_internal.s3_purge_preparations
    where (operation_id,adapter)=(t.operation_id,t.adapter);
  evidence:=record_platform_internal.s3_retained_candidates(t.operation_id,t.adapter,t.blob_key,t.object_version);
  return jsonb_typeof(evidence)='array' and jsonb_array_length(evidence)=0
    and not exists(select 1 from public.blob_gc_pins pin where pin.blob_key=t.blob_key
      and pin.blob_object_version=t.object_version and pin.expires_at>clock_timestamp())
    and not record_platform_internal.record_portability_v1_ambiguous_references(
      record_platform_internal.s3_reference_descriptor(t),p.record_id,array[]::text[],t.obligation_ids,evidence);
exception when no_data_found then return false;
end $$;
revoke all on function record_platform_internal.s3_target_absent(record_platform_internal.s3_purge_targets) from public;

create function record_platform_internal.s3_target_finished(t record_platform_internal.s3_purge_targets)
returns boolean language sql volatile security definer set search_path=pg_catalog as $$
  select coalesce(t.state='completed' and t.completed_at is not null and isfinite(t.completed_at)
    and t.retry_at is null and t.outcome in ('deleted','already_absent','retained_referenced')
    and (t.outcome='retained_referenced' or (t.dispatch_id is not null and t.owner_generation>0 and t.attempt>0))
    and t.receipt_digest=record_platform_internal.s3_proof(t)
    and (not t.metadata_present or t.adapter='record_attachments' or exists(
      select 1 from record_platform_internal.s3_purge_targets origin
      where (origin.blob_key,origin.object_version)=(t.blob_key,t.object_version)
        and origin.adapter='record_attachments' and origin.metadata_present and origin.state='completed'
        and origin.outcome='retained_referenced' and origin.receipt_digest=record_platform_internal.s3_proof(origin)
        and record_platform_internal.s3_retained_proof(origin.operation_id,origin.adapter,origin.blob_key,origin.object_version)
        and record_platform_internal.s3_successor_path(origin.operation_id,origin.adapter,t.operation_id,t.adapter,
          t.blob_key,t.object_version)))
    and (case when t.outcome='retained_referenced' then
      record_platform_internal.s3_retained_proof(t.operation_id,t.adapter,t.blob_key,t.object_version)
    else record_platform_internal.s3_target_absent(t) end),false)
$$;
revoke all on function record_platform_internal.s3_target_finished(record_platform_internal.s3_purge_targets) from public;

create function record_platform_internal.s3_obligation_finished(op text, id text)
returns boolean language sql volatile security definer set search_path=pg_catalog as $$
  select exists(select 1 from record_platform_internal.s3_purge_targets t
    join record_platform_internal.s3_purge_preparations p using(operation_id,adapter)
    join public.record_write_obligations w on w.obligation_id=id
    where t.operation_id=op and id=any(t.obligation_ids)
      and (w.operation_id,w.backend_kind,w.storage_binding,w.canonical_key,w.object_version,w.sha256_digest,w.size_bytes)
        is not distinct from (op,'s3',p.storage_binding,t.blob_key,t.object_version,t.sha256_digest,t.size_bytes)
      and w.outcome='materialized' and w.dispatched_at is not null and w.returned_at is not null
      and w.handed_off_at is not null and w.cleanup_completed_at is not null
      and (w.cleanup_outcome,w.cleanup_receipt) is not distinct from (t.outcome,t.receipt_digest)
      and ((t.outcome='retained_referenced' and w.quota_settled_at is null)
        or (t.outcome in ('deleted','already_absent') and w.quota_settled_at is not null))
      and record_platform_internal.s3_target_finished(t)
      and (select count(*) from record_platform_internal.s3_purge_targets x
        where x.operation_id=op and id=any(x.obligation_ids))=1)
$$;
revoke all on function record_platform_internal.s3_obligation_finished(text,text) from public;

create function record_platform_internal.s3_finish(op text,kind text,verify_only boolean)
returns jsonb language plpgsql volatile security definer set search_path=pg_catalog as $$
declare p record_platform_internal.s3_purge_preparations; material jsonb; inventory bytea;
  physical_rows bigint; n bigint; surface text; removed bigint; marker bytea; expected bytea;
  verified timestamptz; latest timestamptz;
begin
  if kind not in ('record_attachments','record_portability') or verify_only is null then
    raise exception using errcode='55000',message='invalid S3 terminal request'; end if;
  select * into strict p from record_platform_internal.s3_purge_preparations
    where operation_id=op and adapter=kind;
  if p.surface_digest is distinct from record_platform_internal.s3_terminal_surface(kind)
    or not exists(select 1 from public.record_purge_operations o join public.deletion_reservations r
      on r.reservation_id=o.reservation_id and r.project_id=o.project_id
      where o.operation_id=op and o.deletion_contract_version=2 and r.object_id=p.record_id)
    or exists(select 1 from record_platform_internal.s3_purge_targets t where t.operation_id=op and t.adapter=kind
      and (not record_platform_internal.s3_target_finished(t)
        or exists(select 1 from unnest(t.obligation_ids) id where not record_platform_internal.s3_obligation_finished(op,id))))
    or exists(select 1 from public.record_write_obligations w where w.operation_id=op
      and ((kind='record_attachments' and w.origin_kind in ('upload','processor_preview','import_attachment'))
        or (kind='record_portability' and w.origin_kind in ('export_artifact','import_archive')))
      and not record_platform_internal.s3_obligation_finished(op,w.obligation_id)) then
    raise exception using errcode='55000',message='S3 terminal target proof unavailable'; end if;

  if kind='record_attachments' then
    if exists(select 1 from public.attachment_purge_preparations where operation_id=op)
      or not record_platform_internal.s3_attachment_workspace_manifest_valid(op)
      or not record_platform_internal.s3_attachment_copy_sources_valid(op)
      or exists(select 1 from public.record_attachments a where a.record_id=p.record_id or a.draft_id in
        (select d.draft_id from public.record_drafts d where d.record_id=p.record_id))
      or exists(select 1 from public.record_revision_attachments where record_id=p.record_id) then
      raise exception using errcode='55000',message='S3 attachment absence unavailable'; end if;
  else
    if exists(select 1 from public.record_portability_cleanup_preparations where operation_id=op)
      or not exists(select 1 from record_platform_internal.s3_portability_inventories i
        where i.operation_id=op and p.workspace_digest=sha256(convert_to(jsonb_build_array(
          'HOUFENG-S3-PORTABILITY-SOURCES-V2',op,p.record_id,i.owners,i.obligation_ids)::text,'UTF8'))
          and i.obligation_ids is not distinct from (select coalesce(array_agg(s.obligation_id order by s.obligation_id collate "C"),'{}'::text[])
            from record_platform_internal.s3_portability_sources s where s.operation_id=op and s.source_kind='obligation'))
      or exists(select 1 from public.record_export_jobs where record_id=p.record_id)
      or exists(select 1 from public.record_origins where source_record_id=p.record_id)
      or exists(select 1 from public.record_import_entity_mappings where entity_kind='record' and target_id=p.record_id)
      or exists(select 1 from public.record_write_obligation_targets x join public.record_write_obligations w using(obligation_id)
        where x.record_id=p.record_id and w.origin_kind='import_archive' and x.handed_off_at is null)
      or exists(select 1 from record_platform_internal.s3_portability_sources s
        left join record_platform_internal.s3_purge_targets t on t.operation_id=s.operation_id and t.adapter=kind
          and (t.blob_key,t.object_version,t.sha256_digest,t.size_bytes)
            is not distinct from (s.blob_key,s.object_version,s.sha256_digest,s.size_bytes)
          and s.obligation_id=any(t.obligation_ids)
        left join public.record_write_obligations w on w.obligation_id=s.obligation_id
        where s.operation_id=op and (t.operation_id is null or s.storage_binding is distinct from p.storage_binding
          or w.obligation_id is null or w.origin_id is distinct from s.job_id
          or (s.source_kind='export' and w.origin_kind<>'export_artifact')
          or (s.source_kind='import' and w.origin_kind<>'import_archive')
          or (s.source_kind='obligation' and s.source_id<>s.obligation_id)))
      or exists(select 1 from record_platform_internal.s3_purge_targets t
        where t.operation_id=op and t.adapter=kind and (cardinality(t.obligation_ids)=0
          or exists(select 1 from unnest(t.obligation_ids) id where not exists(
            select 1 from record_platform_internal.s3_portability_sources s where s.operation_id=op
              and s.source_kind='obligation' and s.obligation_id=id)))) then
      raise exception using errcode='55000',message='S3 portability absence unavailable'; end if;
  end if;

  select coalesce(jsonb_agg(jsonb_build_array(t.blob_key,t.object_version,encode(t.sha256_digest,'hex'),t.size_bytes,
      t.metadata_present,to_jsonb(t.obligation_ids),t.outcome,encode(t.receipt_digest,'hex'))
      order by t.blob_key collate "C",t.object_version collate "C"),'[]'::jsonb),
    count(*) filter(where t.metadata_present and t.outcome in ('deleted','already_absent'))
    into material,physical_rows from record_platform_internal.s3_purge_targets t
    where t.operation_id=op and t.adapter=kind;
  inventory:=sha256(convert_to(jsonb_build_array('HOUFENG-S3-PURGE-V2',op,kind,
    case when jsonb_array_length(material)>0 then encode(p.storage_binding,'hex') end,
    encode(p.surface_digest,'hex'),p.logical_rows,p.part_rows,physical_rows,material)::text,'UTF8'));
  if kind='record_attachments' then
    select count(*) into n from public.attachment_purge_receipts where operation_id=op;
    if n not in (0,3) or (verify_only and n<>3) then
      raise exception using errcode='55000',message='S3 attachment receipt set unavailable'; end if;
    foreach surface in array array['logical_attachment','upload_part','blob_object'] loop
      removed:=case surface when 'logical_attachment' then p.logical_rows when 'upload_part' then p.part_rows else physical_rows end;
      marker:=sha256(convert_to(jsonb_build_array('HOUFENG-S3-PURGE-V2',op,kind,surface)::text,'UTF8'));
      expected:=sha256(inventory||marker);
      if not verify_only and n=0 then
        insert into public.attachment_purge_receipts(operation_id,surface_kind,object_version_digest,removed_surface_digest,
          receipt_digest,removed_row_count,verified_absent_at)
        values(op,surface,marker,p.surface_digest,expected,removed,clock_timestamp());
      end if;
      select r.verified_absent_at into strict verified from public.attachment_purge_receipts r
        where r.operation_id=op and r.adapter_name=kind and r.surface_kind=surface and r.object_version_digest=marker
          and r.removed_surface_digest=p.surface_digest and r.receipt_digest=expected and r.removed_row_count=removed;
      latest:=greatest(latest,verified);
    end loop;
    removed:=p.logical_rows+p.part_rows+physical_rows;
  else
    if not verify_only then
      insert into public.record_portability_purge_receipts(operation_id,removed_surface_digest,receipt_digest,removed_row_count,verified_absent_at)
        values(op,p.surface_digest,inventory,p.logical_rows,clock_timestamp()) on conflict do nothing;
    end if;
    select r.verified_absent_at into strict latest from public.record_portability_purge_receipts r
      where r.operation_id=op and r.adapter_name=kind and r.removed_surface_digest=p.surface_digest
        and r.receipt_digest=inventory and r.removed_row_count=p.logical_rows;
    removed:=p.logical_rows;
  end if;
  return jsonb_build_object('receipt_digest',encode(inventory,'hex'),'removed_row_count',removed,'verified_absent_at',latest);
end $$;
revoke all on function record_platform_internal.s3_finish(text,text,boolean) from public;

-- Invoked both by the core-last responsibility check and the terminal oracle.
create function record_platform_internal.s3_operation_finished(op text)
returns boolean language plpgsql volatile security definer set search_path=pg_catalog as $$
declare p record_platform_internal.s3_purge_preparations;
begin
  if exists(select 1 from record_platform_internal.s3_purge_targets t
    where t.operation_id=op and not exists(select 1 from record_platform_internal.s3_purge_preparations x
      where (x.operation_id,x.adapter)=(t.operation_id,t.adapter)))
    or (exists(select 1 from record_platform_internal.s3_purge_preparations x where x.operation_id=op)
      and (select count(*) from record_platform_internal.s3_purge_preparations x where x.operation_id=op)<>2)
    or exists(select 1 from record_platform_internal.s3_purge_preparations a
      join record_platform_internal.s3_purge_preparations b on b.operation_id=a.operation_id
      where a.operation_id=op and a.adapter='record_attachments' and b.adapter='record_portability'
        and a.record_id is distinct from b.record_id)
    or (select count(distinct x.storage_binding) from record_platform_internal.s3_purge_preparations x
      join record_platform_internal.s3_purge_targets t using(operation_id,adapter)
      where x.operation_id=op)>1
    or ((exists(select 1 from record_platform_internal.s3_portability_sources s where s.operation_id=op)
        or exists(select 1 from record_platform_internal.s3_portability_inventories i where i.operation_id=op))
      and not exists(select 1 from record_platform_internal.s3_purge_preparations x
        where x.operation_id=op and x.adapter='record_portability'))
    or (exists(select 1 from record_platform_internal.s3_attachment_copy_sources s where s.operation_id=op)
      and not exists(select 1 from record_platform_internal.s3_purge_preparations x
        where x.operation_id=op and x.adapter='record_attachments')) then return false; end if;
  for p in select * from record_platform_internal.s3_purge_preparations where operation_id=op loop
    perform record_platform_internal.s3_finish(op,p.adapter,true);
  end loop;
  return true;
exception when no_data_found then return false;
end $$;
revoke all on function record_platform_internal.s3_operation_finished(text) from public;

-- Preserve every predecessor branch. Require each replacement anchor exactly
-- once so an unexpected predecessor cannot silently broaden the authority.
do $migration$
declare definition text; anchor text; replacement text;
begin
  definition:=pg_get_functiondef('record_platform_internal.record_deletion_responsibilities_v2(text,text,text)'::regprocedure);
  anchor:='and not record_platform_internal.record_deletion_completed_obligation_v2(w.obligation_id) and not (';
  replacement:='and not record_platform_internal.record_deletion_completed_obligation_v2(w.obligation_id) and not record_platform_internal.s3_obligation_finished(op,w.obligation_id) and not (';
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then
    raise exception 'C87 responsibilities obligation predecessor mismatch'; end if;
  definition:=replace(definition,anchor,replacement);
  anchor:='    and not exists(select 1 from public.blob_gc_deletions gc where gc.operation_id=op and (';
  replacement:='    and record_platform_internal.s3_operation_finished(op)'
    ||E'\n'||'    and not exists(select 1 from record_platform_internal.s3_legacy_cutover_records legacy where legacy.record_id=target)'
    ||E'\n'||'    and not exists(select 1 from record_platform_internal.s3_legacy_upload_evidence legacy where legacy.record_id=target)'
    ||E'\n'||anchor;
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then
    raise exception 'C87 responsibilities terminal predecessor mismatch'; end if;
  execute replace(definition,anchor,replacement);

  definition:=pg_get_functiondef('record_platform_internal.record_deletion_verify_online_receipts(text,bytea,bigint)'::regprocedure);
  anchor:='if version=2 then'||E'\n'||'          select p.* into strict attachment_manifest';
  replacement:='if version=2 and exists(select 1 from record_platform_internal.s3_purge_preparations p where p.operation_id=op and p.adapter=name) then'
    ||E'\n'||'          material:=record_platform_internal.s3_finish(op,name,true);'
    ||E'\n'||'          receipt:=decode(material->>''receipt_digest'',''hex''); computed:=receipt; stored_surface:=surface;'
    ||E'\n'||'          verified_at:=(material->>''verified_absent_at'')::timestamptz; count_removed:=0;'
    ||E'\n'||'          if not exists(select 1 from record_platform_internal.s3_purge_preparations p where p.operation_id=op and p.adapter=name and p.record_id=r.object_id and p.surface_digest=surface) then return false; end if;'
    ||E'\n'||'        elsif version=2 then'||E'\n'||'          select p.* into strict attachment_manifest';
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then
    raise exception 'C87 attachment oracle predecessor mismatch'; end if;
  definition:=replace(definition,anchor,replacement);
  anchor:='if version=2 then'||E'\n'||'          select p.* into strict portability_manifest';
  replacement:='if version=2 and exists(select 1 from record_platform_internal.s3_purge_preparations p where p.operation_id=op and p.adapter=name) then'
    ||E'\n'||'          material:=record_platform_internal.s3_finish(op,name,true);'
    ||E'\n'||'          computed:=decode(material->>''receipt_digest'',''hex'');'
    ||E'\n'||'          if not exists(select 1 from record_platform_internal.s3_purge_preparations p where p.operation_id=op and p.adapter=name and p.record_id=r.object_id and p.surface_digest=surface and p.logical_rows=count_removed) then return false; end if;'
    ||E'\n'||'        elsif version=2 then'||E'\n'||'          select p.* into strict portability_manifest';
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then
    raise exception 'C87 portability oracle predecessor mismatch'; end if;
  execute replace(definition,anchor,replacement);

  definition:=pg_get_functiondef('record_platform_internal.record_core_purge(bytea,bigint,boolean)'::regprocedure);
  anchor:='    if not record_platform_internal.record_deletion_responsibilities_v2(operation.operation_id,reservation.project_id,reservation.object_id) then';
  replacement:='    lock table record_platform_internal.s3_purge_preparations,record_platform_internal.s3_purge_targets,record_platform_internal.s3_purge_successors,record_platform_internal.s3_purge_v1_successors,record_platform_internal.s3_purge_copy_origins,record_platform_internal.s3_portability_sources,record_platform_internal.s3_portability_inventories,record_platform_internal.s3_attachment_workspace_targets,record_platform_internal.s3_attachment_copy_sources in share row exclusive mode;'
    ||E'\n'||anchor;
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then
    raise exception 'C87 core lock predecessor mismatch'; end if;
  execute replace(definition,anchor,replacement);

  definition:=pg_get_functiondef('public.record_deletion_finish_v2(bytea)'::regprocedure);
  anchor:='  if not record_platform_internal.record_deletion_verify_online_receipts_v2(o.operation_id,digest) then';
  replacement:='  lock table record_platform_internal.s3_purge_preparations,record_platform_internal.s3_purge_targets,record_platform_internal.s3_purge_successors,record_platform_internal.s3_purge_v1_successors,record_platform_internal.s3_purge_copy_origins,record_platform_internal.s3_portability_sources,record_platform_internal.s3_portability_inventories,record_platform_internal.s3_attachment_workspace_targets,record_platform_internal.s3_attachment_copy_sources in share row exclusive mode;'
    ||E'\n'||anchor;
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then
    raise exception 'C87 finish lock predecessor mismatch'; end if;
  execute replace(definition,anchor,replacement);
end
$migration$;

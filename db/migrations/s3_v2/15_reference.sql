-- A retained target hands its physical responsibility to a later exact target
-- only while its captured, authenticated owner still exists. The immutable
-- link survives removal of that owner in the same transaction.
create table record_platform_internal.s3_purge_successors (
  operation_id text not null, adapter text not null, blob_key text not null, object_version text not null,
  successor_operation_id text not null, successor_adapter text not null, owner_evidence jsonb not null,
  primary key(operation_id,adapter,blob_key,object_version,successor_operation_id,successor_adapter),
  foreign key(operation_id,adapter,blob_key,object_version)
    references record_platform_internal.s3_purge_targets(operation_id,adapter,blob_key,object_version),
  foreign key(successor_operation_id,successor_adapter,blob_key,object_version)
    references record_platform_internal.s3_purge_targets(operation_id,adapter,blob_key,object_version),
  check(jsonb_typeof(owner_evidence)='array' and jsonb_array_length(owner_evidence)>0)
);
create trigger s3_purge_successor_immutable before update or delete on record_platform_internal.s3_purge_successors
  for each row execute function record_platform_internal.local_blob_immutable_identity();
create trigger s3_purge_successor_no_truncate before truncate on record_platform_internal.s3_purge_successors
  for each statement execute function record_platform_internal.local_blob_immutable_identity();
revoke all on record_platform_internal.s3_purge_successors from public;

create table record_platform_internal.s3_purge_v1_successors (
  operation_id text not null, adapter text not null, blob_key text not null, object_version text not null,
  successor_operation_id text not null, successor_target_id text not null, owner_evidence jsonb not null,
  primary key(operation_id,adapter,blob_key,object_version,successor_operation_id,successor_target_id),
  foreign key(operation_id,adapter,blob_key,object_version)
    references record_platform_internal.s3_purge_targets(operation_id,adapter,blob_key,object_version),
  foreign key(successor_operation_id,successor_target_id)
    references public.record_portability_v1_targets(operation_id,target_id),
  check(jsonb_typeof(owner_evidence)='array' and jsonb_array_length(owner_evidence)>0)
);
create trigger s3_purge_v1_successor_immutable before update or delete on record_platform_internal.s3_purge_v1_successors
  for each row execute function record_platform_internal.local_blob_immutable_identity();
create trigger s3_purge_v1_successor_no_truncate before truncate on record_platform_internal.s3_purge_v1_successors
  for each statement execute function record_platform_internal.local_blob_immutable_identity();
revoke all on record_platform_internal.s3_purge_v1_successors from public;

create table record_platform_internal.s3_purge_copy_origins (
  operation_id text not null, adapter text not null, blob_key text not null, object_version text not null,
  attachment_id text not null, copied_from_attachment_id text not null,
  obligation_id text not null references public.record_write_obligations(obligation_id),
  primary key(operation_id,adapter,blob_key,object_version,attachment_id),
  foreign key(operation_id,adapter,blob_key,object_version)
    references record_platform_internal.s3_purge_targets(operation_id,adapter,blob_key,object_version)
);
create trigger s3_purge_copy_origin_immutable before update or delete on record_platform_internal.s3_purge_copy_origins
  for each row execute function record_platform_internal.local_blob_immutable_identity();
create trigger s3_purge_copy_origin_no_truncate before truncate on record_platform_internal.s3_purge_copy_origins
  for each statement execute function record_platform_internal.local_blob_immutable_identity();
revoke all on record_platform_internal.s3_purge_copy_origins from public;

create function record_platform_internal.s3_capture_copy_owners(op text,kind text,k text,ver text)
returns void language plpgsql volatile security definer set search_path=pg_catalog as $$
begin
  if kind<>'record_attachments' then return; end if;
  insert into record_platform_internal.s3_purge_copy_origins
    (operation_id,adapter,blob_key,object_version,attachment_id,copied_from_attachment_id,obligation_id)
  select distinct on (copy.attachment_id) op,kind,k,ver,copy.attachment_id,original.attachment_id,o.obligation_id
  from record_platform_internal.s3_purge_targets t
  join record_platform_internal.s3_purge_preparations p on (p.operation_id,p.adapter)=(t.operation_id,t.adapter)
  join public.record_attachments original on ((original.blob_key,original.blob_object_version)=(k,ver)
    or (original.preview_blob_key,original.preview_blob_object_version)=(k,ver))
  left join public.record_drafts original_draft on original_draft.draft_id=original.draft_id
  join public.record_attachments copy on copy.copied_from_attachment_id=original.attachment_id
    and ((copy.blob_key,copy.blob_object_version)=(k,ver) or (copy.preview_blob_key,copy.preview_blob_object_version)=(k,ver))
  left join public.record_drafts copy_draft on copy_draft.draft_id=copy.draft_id
  join public.record_write_obligations o on (o.obligation_id=any(t.obligation_ids)
      or coalesce(copy.record_id,copy_draft.record_id)=p.record_id)
    and (o.backend_kind,o.storage_binding,o.canonical_key,o.object_version,o.sha256_digest,o.size_bytes)
      =('s3',p.storage_binding,k,ver,t.sha256_digest,t.size_bytes)
  where (t.operation_id,t.adapter,t.blob_key,t.object_version)=(op,kind,k,ver)
    and (coalesce(original.record_id,original_draft.record_id)=p.record_id
      or coalesce(copy.record_id,copy_draft.record_id)=p.record_id)
    and record_platform_internal.record_portability_v1_s3_source_valid(to_jsonb(o),o.obligation_id)
    and ((o.origin_kind='upload' and exists(select 1 from public.attachment_uploads u
            where u.upload_id=o.origin_id and u.attachment_id=original.attachment_id))
      or (o.origin_kind='processor_preview' and exists(select 1 from public.attachment_processor_jobs j
            where j.processor_job_id=o.origin_id and j.attachment_id=original.attachment_id))
      or (o.origin_kind='import_attachment' and exists(select 1 from public.record_write_obligation_targets ot
            where ot.obligation_id=o.obligation_id and ot.attachment_id=original.attachment_id)))
  order by copy.attachment_id,o.obligation_id collate "C" on conflict do nothing;
  insert into record_platform_internal.s3_purge_copy_origins
    (operation_id,adapter,blob_key,object_version,attachment_id,copied_from_attachment_id,obligation_id)
  select distinct on (copy.attachment_id) op,kind,k,ver,copy.attachment_id,original.attachment_id,source.obligation_id
  from record_platform_internal.s3_purge_targets current_target
  join record_platform_internal.s3_purge_preparations current_p
    on (current_p.operation_id,current_p.adapter)=(current_target.operation_id,current_target.adapter)
  join record_platform_internal.s3_purge_copy_origins source on (source.blob_key,source.object_version)=(k,ver)
  join record_platform_internal.s3_purge_targets prior
    on (prior.operation_id,prior.adapter,prior.blob_key,prior.object_version)=(source.operation_id,source.adapter,k,ver)
  join record_platform_internal.s3_purge_preparations prior_p on (prior_p.operation_id,prior_p.adapter)=(prior.operation_id,prior.adapter)
  join public.record_attachments original on original.attachment_id=source.attachment_id
  left join public.record_drafts original_draft on original_draft.draft_id=original.draft_id
  join public.record_attachments copy on copy.copied_from_attachment_id=original.attachment_id
    and ((copy.blob_key,copy.blob_object_version)=(k,ver) or (copy.preview_blob_key,copy.preview_blob_object_version)=(k,ver))
  where (current_target.operation_id,current_target.adapter,current_target.blob_key,current_target.object_version)=(op,kind,k,ver)
    and coalesce(original.record_id,original_draft.record_id)=current_p.record_id
    and prior.outcome='retained_referenced' and prior.receipt_digest=record_platform_internal.s3_proof(prior)
    and (prior_p.storage_binding,prior.sha256_digest,prior.size_bytes)
      =(current_p.storage_binding,current_target.sha256_digest,current_target.size_bytes)
    and exists(select 1 from jsonb_array_elements(record_platform_internal.s3_retained_candidates(
      prior.operation_id,prior.adapter,k,ver)) e(value)
      where e.value->>0='attachment' and e.value->>1=original.attachment_id
        and prior.retained_evidence @> jsonb_build_array(e.value))
  order by copy.attachment_id,source.obligation_id collate "C" on conflict do nothing;
end $$;

-- Reuse the existing authenticated owner discovery and identity matcher with
-- an in-memory description of the exact S3 target; no V1 rows are fabricated.
create function record_platform_internal.s3_reference_descriptor(t record_platform_internal.s3_purge_targets)
returns public.record_portability_v1_targets language plpgsql volatile security definer set search_path=pg_catalog as $$
declare d public.record_portability_v1_targets; binding bytea;
begin
  select p.storage_binding into binding from record_platform_internal.s3_purge_preparations p
    where p.operation_id=t.operation_id and p.adapter=t.adapter;
  d.operation_id:=t.operation_id; d.target_id:=t.blob_key; d.backend_kind:='s3';
  d.blob_key:=t.blob_key; d.object_version_id:=t.object_version; d.sha256:=t.sha256_digest;
  d.byte_size:=t.size_bytes; d.storage_binding:=binding; d.disposition:='retained_shared';
  d.retained_evidence:=t.retained_evidence;
  return d;
end $$;

create function record_platform_internal.s3_retained_candidates(op text,kind text,k text,ver text)
returns jsonb language plpgsql volatile security definer set search_path=pg_catalog as $$
declare t record_platform_internal.s3_purge_targets; rid text;
begin
  select x.* into t from record_platform_internal.s3_purge_targets x
    where (x.operation_id,x.adapter,x.blob_key,x.object_version)=(op,kind,k,ver);
  if not found then return '[]'::jsonb; end if;
  select p.record_id into rid from record_platform_internal.s3_purge_preparations p
    where (p.operation_id,p.adapter)=(op,kind);
  return (select coalesce(jsonb_agg(item.value order by (item.value->>0) collate "C",(item.value->>1) collate "C"),'[]'::jsonb)
    from (select distinct on (entries.value->>0,entries.value->>1) entries.value
      from (select e.value,1 as priority from jsonb_array_elements(record_platform_internal.record_portability_v1_retained_candidates(
          record_platform_internal.s3_reference_descriptor(t),rid)) e(value)
        union all
        select jsonb_build_array('attachment',a.attachment_id,encode(sha256(convert_to(jsonb_build_array(
          'HOUFENG-S3-COPIED-OWNER-V2',record_platform_internal.record_portability_v1_reference_identity('record_attachments',
            jsonb_set(to_jsonb(a),'{created_at}',to_jsonb(to_char(a.created_at at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')))),
          a.copied_from_attachment_id,c.obligation_id,encode(o.storage_binding,'hex'))::text,'UTF8')),'hex')),1
        from record_platform_internal.s3_purge_copy_origins c
        join public.record_attachments a on a.attachment_id=c.attachment_id and a.copied_from_attachment_id=c.copied_from_attachment_id
        left join public.record_drafts d on d.draft_id=a.draft_id
        join public.record_write_obligations o on o.obligation_id=c.obligation_id
        where (c.operation_id,c.adapter,c.blob_key,c.object_version)=(op,kind,k,ver)
          and coalesce(a.record_id,d.record_id) is not null and coalesce(a.record_id,d.record_id)<>rid
          and ((a.blob_key,a.blob_object_version)=(k,ver) or (a.preview_blob_key,a.preview_blob_object_version)=(k,ver))
          and (o.backend_kind,o.storage_binding,o.canonical_key,o.object_version,o.sha256_digest,o.size_bytes)
            =('s3',(select p.storage_binding from record_platform_internal.s3_purge_preparations p
              where (p.operation_id,p.adapter)=(op,kind)),k,ver,t.sha256_digest,t.size_bytes)
          and record_platform_internal.record_portability_v1_s3_source_valid(to_jsonb(o),o.obligation_id)
        union all
        select jsonb_build_array(owner.source_kind,owner.id,encode(sha256(convert_to(jsonb_build_array(
          'HOUFENG-S3-IMPORT-ATTACHMENT-OWNER-V2',owner.source_kind,
          record_platform_internal.record_portability_v1_reference_identity('record_attachments',
            jsonb_set(to_jsonb(a),'{created_at}',to_jsonb(to_char(a.created_at at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')))),
          ot.record_id,ot.attachment_id,ot.obligation_id,encode(ot.plan_digest,'hex'),
          o.canonical_key,o.object_version,encode(o.sha256_digest,'hex'),o.size_bytes,encode(o.storage_binding,'hex'))::text,'UTF8')),'hex')),0
        from public.record_attachments a
        left join public.record_drafts d on d.draft_id=a.draft_id
        join public.record_write_obligation_targets ot on ot.attachment_id=a.attachment_id
          and ot.record_id=coalesce(a.record_id,d.record_id)
        join public.record_write_obligations o on o.obligation_id=ot.obligation_id
        join public.blob_objects b on (b.backend_kind,b.blob_key,b.object_version,b.sha256_digest,b.size_bytes)
          =('s3',o.canonical_key,o.object_version,o.sha256_digest,o.size_bytes)
        cross join lateral (values ('attachment'::text,a.attachment_id),('write_obligation'::text,o.obligation_id)) owner(source_kind,id)
        where coalesce(a.record_id,d.record_id) is not null and coalesce(a.record_id,d.record_id)<>rid
          and o.origin_kind='import_attachment' and o.cleanup_completed_at is null
          and ((a.blob_key,a.blob_object_version)=(k,ver) or (a.preview_blob_key,a.preview_blob_object_version)=(k,ver))
          and (o.backend_kind,o.storage_binding,o.canonical_key,o.object_version,o.sha256_digest,o.size_bytes)
            =('s3',(select p.storage_binding from record_platform_internal.s3_purge_preparations p
              where (p.operation_id,p.adapter)=(op,kind)),k,ver,t.sha256_digest,t.size_bytes)
          and record_platform_internal.record_portability_v1_s3_source_valid(to_jsonb(o),o.obligation_id)
      ) entries order by entries.value->>0,entries.value->>1,entries.priority,entries.value::text) item);
end $$;

-- A matching physical tuple alone is not a handoff: the successor must own
-- one of the captured original owner sources before that source is removed.
create function record_platform_internal.s3_successor_owner_matches(e jsonb,op text,kind text,k text,ver text)
returns boolean language plpgsql volatile security definer set search_path=pg_catalog as $$
declare rid text; t record_platform_internal.s3_purge_targets;
begin
  select p.record_id into rid from record_platform_internal.s3_purge_preparations p
    where (p.operation_id,p.adapter)=(op,kind);
  select x.* into t from record_platform_internal.s3_purge_targets x
    where (x.operation_id,x.adapter,x.blob_key,x.object_version)=(op,kind,k,ver);
  if not found then return false; end if;
  case e->>0
    when 'write_obligation' then return e->>1=any(t.obligation_ids);
    when 'attachment' then return kind='record_attachments' and exists(
      select 1 from public.record_attachments a left join public.record_drafts d on d.draft_id=a.draft_id
      where a.attachment_id=e->>1 and coalesce(a.record_id,d.record_id)=rid
        and ((a.blob_key,a.blob_object_version)=(k,ver) or (a.preview_blob_key,a.preview_blob_object_version)=(k,ver)));
    when 'upload_part' then return kind='record_attachments' and exists(
      select 1 from public.attachment_upload_parts part join public.attachment_uploads u using(upload_id)
      join public.record_attachments a on a.attachment_id=u.attachment_id left join public.record_drafts d on d.draft_id=a.draft_id
      where part.upload_id||':'||part.part_number::text=e->>1 and coalesce(a.record_id,d.record_id)=rid
        and ('sha256/'||encode(part.sha256_digest,'hex'),part.object_version)=(k,ver));
    when 'export_artifact' then return kind='record_portability' and exists(
      select 1 from record_platform_internal.s3_portability_sources s where s.operation_id=op and s.source_kind='export'
        and s.source_id=e->>1 and (s.blob_key,s.object_version)=(k,ver));
    when 'import_artifact' then return kind='record_portability' and exists(
      select 1 from record_platform_internal.s3_portability_sources s where s.operation_id=op and s.source_kind='import'
        and s.source_id=e->>1 and (s.blob_key,s.object_version)=(k,ver));
    else return false;
  end case;
end $$;

create function record_platform_internal.s3_link_successors(op text,kind text,k text,ver text)
returns void language plpgsql volatile security definer set search_path=pg_catalog as $$
declare old_target record_platform_internal.s3_purge_targets; new_target record_platform_internal.s3_purge_targets;
  old_binding bytea; new_binding bytea; owners jsonb;
begin
  select x.* into new_target from record_platform_internal.s3_purge_targets x
    where (x.operation_id,x.adapter,x.blob_key,x.object_version)=(op,kind,k,ver);
  if not found then raise exception using errcode='55000',message='S3 successor target unavailable'; end if;
  select p.storage_binding into new_binding from record_platform_internal.s3_purge_preparations p
    where (p.operation_id,p.adapter)=(op,kind);
  for old_target in select x.* from record_platform_internal.s3_purge_targets x
    where (x.blob_key,x.object_version)=(k,ver) and x.outcome='retained_referenced'
      and (x.operation_id,x.adapter)<>(op,kind) order by x.operation_id collate "C",x.adapter collate "C" loop
    select p.storage_binding into old_binding from record_platform_internal.s3_purge_preparations p
      where (p.operation_id,p.adapter)=(old_target.operation_id,old_target.adapter);
    if (old_binding,old_target.sha256_digest,old_target.size_bytes) is distinct from
      (new_binding,new_target.sha256_digest,new_target.size_bytes) then continue; end if;
    select coalesce(jsonb_agg(e.value order by e.value::text collate "C"),'[]'::jsonb) into owners
      from jsonb_array_elements(old_target.retained_evidence) e(value)
      where record_platform_internal.s3_retained_candidates(old_target.operation_id,old_target.adapter,k,ver) @> jsonb_build_array(e.value)
        and record_platform_internal.s3_successor_owner_matches(e.value,op,kind,k,ver);
    if jsonb_array_length(owners)>0 then
      insert into record_platform_internal.s3_purge_successors
        (operation_id,adapter,blob_key,object_version,successor_operation_id,successor_adapter,owner_evidence)
        values(old_target.operation_id,old_target.adapter,k,ver,op,kind,owners) on conflict do nothing;
    end if;
  end loop;
end $$;

create function record_platform_internal.s3_link_v1_successor()
returns trigger language plpgsql volatile security definer set search_path=pg_catalog as $$
declare old_target record_platform_internal.s3_purge_targets; owners jsonb; binding bytea;
begin
  if new.disposition<>'s3' or new.storage_binding is null then return new; end if;
  perform record_platform_internal.record_portability_v1_epoch_share();
  for old_target in select x.* from record_platform_internal.s3_purge_targets x
    where (x.blob_key,x.object_version)=(new.blob_key,new.object_version_id) and x.outcome='retained_referenced'
    order by x.operation_id collate "C",x.adapter collate "C" loop
    select p.storage_binding into binding from record_platform_internal.s3_purge_preparations p
      where (p.operation_id,p.adapter)=(old_target.operation_id,old_target.adapter);
    if (binding,old_target.sha256_digest,old_target.size_bytes) is distinct from
      (new.storage_binding,new.sha256,new.byte_size) then continue; end if;
    select coalesce(jsonb_agg(e.value order by e.value::text collate "C"),'[]'::jsonb) into owners
      from jsonb_array_elements(old_target.retained_evidence) e(value)
      where record_platform_internal.s3_retained_candidates(old_target.operation_id,old_target.adapter,
        old_target.blob_key,old_target.object_version) @> jsonb_build_array(e.value);
    if jsonb_array_length(owners)>0 then
      insert into record_platform_internal.s3_purge_v1_successors
        (operation_id,adapter,blob_key,object_version,successor_operation_id,successor_target_id,owner_evidence)
        values(old_target.operation_id,old_target.adapter,old_target.blob_key,old_target.object_version,
          new.operation_id,new.target_id,owners) on conflict do nothing;
    end if;
  end loop;
  return new;
end $$;
create trigger s3_link_v1_successor after insert on public.record_portability_v1_targets
  for each row execute function record_platform_internal.s3_link_v1_successor();

create function record_platform_internal.s3_gc_successor_allowed(op text,kind text,k text,ver text,
  deletion_id text,binding bytea)
returns boolean language sql volatile security definer set search_path=pg_catalog as $$
  select exists(select 1 from record_platform_internal.s3_purge_targets old_target
    join record_platform_internal.s3_purge_preparations old_p
      on (old_p.operation_id,old_p.adapter)=(old_target.operation_id,old_target.adapter)
    join record_platform_internal.s3_purge_v1_successors l
      on (l.operation_id,l.adapter,l.blob_key,l.object_version)=(old_target.operation_id,old_target.adapter,old_target.blob_key,old_target.object_version)
    join public.record_portability_v1_targets n on (n.operation_id,n.target_id)=(l.successor_operation_id,l.successor_target_id)
    where (old_target.operation_id,old_target.adapter,old_target.blob_key,old_target.object_version)=(op,kind,k,ver)
      and old_target.outcome='retained_referenced' and old_target.retained_evidence @> l.owner_evidence
      and n.target_id=deletion_id and binding is not null
      and (n.backend_kind,n.blob_key,n.object_version_id,n.sha256,n.byte_size,n.storage_binding)
        =( 's3',k,ver,old_target.sha256_digest,old_target.size_bytes,old_p.storage_binding)
      and n.storage_binding=binding and n.disposition='s3'
      and record_platform_internal.record_portability_v1_eligible(n.operation_id)
      and exists(select 1 from jsonb_array_elements(l.owner_evidence) e(value)
        where (e.value->>0 in ('export_artifact','import_artifact') and exists(
          select 1 from public.record_portability_v1_artifacts a
            where (a.operation_id,a.target_id)=(n.operation_id,n.target_id)
              and a.source_kind=case e.value->>0 when 'export_artifact' then 'export' else 'import' end
              and a.artifact_id=e.value->>1)
          and encode(record_platform_internal.record_portability_v1_artifact_owner_digest(n.operation_id,
            case e.value->>0 when 'export_artifact' then 'export' else 'import' end,e.value->>1),'hex')=e.value->>2)
        or (e.value->>0='write_obligation' and exists(
          select 1 from public.record_portability_v1_obligations c
            where (c.operation_id,c.target_id,c.obligation_id)=(n.operation_id,n.target_id,e.value->>1))
          and encode(record_platform_internal.record_portability_v1_obligation_owner_digest(n.operation_id,e.value->>1),'hex')=e.value->>2))
      and (n.deletion_state in ('pending','claimed','retry_wait') or
        (n.deletion_state='completed' and n.physical_delete_result in ('deleted','already_absent')
          and n.receipt_digest=record_platform_internal.record_portability_v1_gc_digest(n,n.physical_delete_result))))
$$;

create function record_platform_internal.s3_retained_proof_walk(op text,kind text,k text,ver text,visited text[])
returns boolean language plpgsql volatile security definer set search_path=pg_catalog as $$
declare t record_platform_internal.s3_purge_targets; live jsonb; node text:=jsonb_build_array(op,kind)::text;
begin
  if node=any(visited) then return false; end if;
  visited:=array_append(visited,node);
  select x.* into t from record_platform_internal.s3_purge_targets x
    where (x.operation_id,x.adapter,x.blob_key,x.object_version)=(op,kind,k,ver);
  if not found or jsonb_array_length(t.retained_evidence)=0 then return false; end if;
  live:=record_platform_internal.s3_retained_candidates(op,kind,k,ver);
  if exists(select 1 from jsonb_array_elements(t.retained_evidence) e(value) where live @> jsonb_build_array(e.value)) then
    return true;
  end if;
  return exists(select 1 from record_platform_internal.s3_purge_v1_successors l
    join public.record_portability_v1_targets n on (n.operation_id,n.target_id)=(l.successor_operation_id,l.successor_target_id)
    where (l.operation_id,l.adapter,l.blob_key,l.object_version)=(op,kind,k,ver)
      and record_platform_internal.s3_gc_successor_allowed(op,kind,k,ver,n.target_id,n.storage_binding))
  or exists(select 1 from record_platform_internal.s3_purge_successors l
    join record_platform_internal.s3_purge_targets n on
      (n.operation_id,n.adapter,n.blob_key,n.object_version)=(l.successor_operation_id,l.successor_adapter,l.blob_key,l.object_version)
    join record_platform_internal.s3_purge_preparations old_p on (old_p.operation_id,old_p.adapter)=(t.operation_id,t.adapter)
    join record_platform_internal.s3_purge_preparations new_p on (new_p.operation_id,new_p.adapter)=(n.operation_id,n.adapter)
    where (l.operation_id,l.adapter,l.blob_key,l.object_version)=(op,kind,k,ver)
      and (new_p.storage_binding,n.sha256_digest,n.size_bytes)=(old_p.storage_binding,t.sha256_digest,t.size_bytes)
      and t.retained_evidence @> l.owner_evidence
      and (n.state in ('pending','claimed','retry_wait') or
        (n.state='completed' and n.receipt_digest=record_platform_internal.s3_proof(n)
          and (n.outcome in ('deleted','already_absent') or (n.outcome='retained_referenced'
            and record_platform_internal.s3_retained_proof_walk(n.operation_id,n.adapter,k,ver,visited))))));
end $$;

create function record_platform_internal.s3_retained_proof(op text,kind text,k text,ver text)
returns boolean language sql volatile security definer set search_path=pg_catalog as $$
  select record_platform_internal.s3_retained_proof_walk(op,kind,k,ver,array[]::text[])
$$;

create function record_platform_internal.s3_successor_path(origin_op text,origin_kind text,next_op text,next_kind text,k text,ver text)
returns boolean language sql volatile security definer set search_path=pg_catalog as $$
  with recursive chain(operation_id,adapter) as (
    select origin_op,origin_kind
    union
    select n.operation_id,n.adapter from chain c
    join record_platform_internal.s3_purge_targets prior on
      (prior.operation_id,prior.adapter,prior.blob_key,prior.object_version)=(c.operation_id,c.adapter,k,ver)
    join record_platform_internal.s3_purge_successors l on
      (l.operation_id,l.adapter,l.blob_key,l.object_version)=(prior.operation_id,prior.adapter,k,ver)
    join record_platform_internal.s3_purge_targets n on
      (n.operation_id,n.adapter,n.blob_key,n.object_version)=(l.successor_operation_id,l.successor_adapter,k,ver)
    join record_platform_internal.s3_purge_preparations pp on (pp.operation_id,pp.adapter)=(prior.operation_id,prior.adapter)
    join record_platform_internal.s3_purge_preparations np on (np.operation_id,np.adapter)=(n.operation_id,n.adapter)
    where prior.outcome='retained_referenced' and prior.receipt_digest=record_platform_internal.s3_proof(prior)
      and record_platform_internal.s3_retained_proof(prior.operation_id,prior.adapter,k,ver)
      and prior.retained_evidence @> l.owner_evidence
      and (pp.storage_binding,prior.sha256_digest,prior.size_bytes)=(np.storage_binding,n.sha256_digest,n.size_bytes)
  )
  select (origin_op,origin_kind)<>(next_op,next_kind)
    and exists(select 1 from chain where (operation_id,adapter)=(next_op,next_kind))
$$;

create function record_platform_internal.s3_reference_match(source_table text,source_row jsonb,
  t record_platform_internal.s3_purge_targets)
returns boolean language plpgsql volatile security definer set search_path=pg_catalog as $$
declare d public.record_portability_v1_targets; job text;
begin
  if source_row is null then return false; end if;
  d:=record_platform_internal.s3_reference_descriptor(t);
  if record_platform_internal.record_portability_v1_reference_match(source_table,source_row,d) then return true; end if;
  if source_table='record_export_jobs' then job:=source_row->>'export_job_id';
  elsif source_table='record_import_jobs' then job:=source_row->>'import_job_id';
  elsif source_table='record_import_plans' then job:=source_row->>'import_job_id';
  elsif source_table='record_import_entity_mappings' then
    select p.import_job_id into job from public.record_import_plans p where p.import_plan_id=source_row->>'import_plan_id';
  end if;
  if job is not null then
    return exists(select 1 from public.record_write_obligations o where o.origin_id=job
      and o.origin_kind=case when source_table='record_export_jobs' then 'export_artifact' else 'import_archive' end
      and record_platform_internal.record_portability_v1_reference_match('record_write_obligations',to_jsonb(o),d));
  end if;
  return false;
end $$;

create function record_platform_internal.s3_reference_guard()
returns trigger language plpgsql volatile security definer set search_path=pg_catalog as $$
declare before_row jsonb; after_row jsonb; t record_platform_internal.s3_purge_targets;
begin
  if tg_op<>'INSERT' then before_row:=to_jsonb(old); end if;
  if tg_op<>'DELETE' then after_row:=to_jsonb(new); end if;
  perform record_platform_internal.record_portability_v1_epoch_share();
  if not exists(select 1 from record_platform_internal.s3_purge_targets x
    where record_platform_internal.s3_reference_match(tg_table_name,before_row,x)
      or record_platform_internal.s3_reference_match(tg_table_name,after_row,x)) then
    if tg_op='DELETE' then return old; end if; return new;
  end if;
  begin
    perform 1 from public.attachment_quota_accounts where project_id='default' for update nowait;
    lock table public.blob_objects in share row exclusive mode nowait;
    lock table public.attachment_upload_parts in share row exclusive mode nowait;
    perform record_platform_internal.record_portability_v1_lock_parents(tg_table_name,before_row,after_row);
  exception when lock_not_available then
    raise exception using errcode='40001',message='S3 reference changed; restart transaction';
  end;
  if tg_table_name='record_write_obligations' and tg_op='UPDATE'
    and record_platform_internal.record_portability_v1_append_fact_only(before_row,after_row) then return new; end if;
  for t in select x.* from record_platform_internal.s3_purge_targets x
    where record_platform_internal.s3_reference_match(tg_table_name,after_row,x)
      and (x.state<>'completed' or x.outcome<>'retained_referenced')
    order by x.operation_id collate "C",x.adapter collate "C",x.blob_key collate "C",x.object_version collate "C" loop
    if before_row is null or record_platform_internal.record_portability_v1_reference_identity(tg_table_name,before_row)
      is distinct from record_platform_internal.record_portability_v1_reference_identity(tg_table_name,after_row) then
      if not (tg_table_name='record_write_obligation_targets' and before_row is not null
        and before_row->'handed_off_at'='null'::jsonb and after_row->'handed_off_at'<>'null'::jsonb
        and (before_row-'handed_off_at') is not distinct from (after_row-'handed_off_at')
        and t.adapter='record_portability' and before_row->>'obligation_id'=any(t.obligation_ids)
        and exists(select 1 from record_platform_internal.record_deletion_effect_scopes scope
          join record_platform_internal.s3_purge_preparations p on (p.operation_id,p.adapter)=(t.operation_id,t.adapter)
          where scope.transaction_id=pg_current_xact_id() and scope.backend_pid=pg_backend_pid()
            and scope.operation_id=t.operation_id and scope.record_id=p.record_id
            and scope.record_id=before_row->>'record_id' and scope.authority_kind='online_v2'
            and scope.effect_kind='portability' and scope.authority_digest=p.workspace_digest)) then
        raise exception using errcode='55000',message='S3 purge target rejects new ownership';
      end if;
    end if;
  end loop;
  if tg_op='DELETE' then return old; end if; return new;
end $$;

create function record_platform_internal.s3_reference_check()
returns trigger language plpgsql volatile security definer set search_path=pg_catalog as $$
declare t record_platform_internal.s3_purge_targets; before_row jsonb:=to_jsonb(old);
begin
  if tg_op='UPDATE' and to_jsonb(old) is not distinct from to_jsonb(new) then return null; end if;
  for t in select x.* from record_platform_internal.s3_purge_targets x where x.outcome='retained_referenced'
    and record_platform_internal.s3_reference_match(tg_table_name,before_row,x)
    order by x.operation_id collate "C",x.adapter collate "C",x.blob_key collate "C",x.object_version collate "C" loop
    if not record_platform_internal.s3_retained_proof(t.operation_id,t.adapter,t.blob_key,t.object_version) then
      raise exception using errcode='55000',message='S3 retained responsibility unavailable'; end if;
  end loop;
  return null;
end $$;

create function record_platform_internal.s3_parent_guard()
returns trigger language plpgsql volatile security definer set search_path=pg_catalog as $$
begin
  if tg_op='UPDATE' and record_platform_internal.record_portability_v1_parent_route(tg_table_name,to_jsonb(old))
    is not distinct from record_platform_internal.record_portability_v1_parent_route(tg_table_name,to_jsonb(new)) then return new; end if;
  perform record_platform_internal.record_portability_v1_epoch_share();
  if exists(select 1 from record_platform_internal.s3_purge_targets where outcome='retained_referenced') then
    begin
      perform 1 from public.attachment_quota_accounts where project_id='default' for update nowait;
      lock table public.blob_objects in share row exclusive mode nowait;
      lock table public.attachment_upload_parts in share row exclusive mode nowait;
    exception when lock_not_available then
      raise exception using errcode='40001',message='S3 parent route changed; restart transaction';
    end;
  end if;
  if tg_op='DELETE' then return old; end if; return new;
end $$;

create function record_platform_internal.s3_parent_check()
returns trigger language plpgsql volatile security definer set search_path=pg_catalog as $$
declare t record_platform_internal.s3_purge_targets;
begin
  if tg_op='UPDATE' and record_platform_internal.record_portability_v1_parent_route(tg_table_name,to_jsonb(old))
    is not distinct from record_platform_internal.record_portability_v1_parent_route(tg_table_name,to_jsonb(new)) then return null; end if;
  for t in select x.* from record_platform_internal.s3_purge_targets x where x.outcome='retained_referenced'
    order by x.operation_id collate "C",x.adapter collate "C",x.blob_key collate "C",x.object_version collate "C" loop
    if not record_platform_internal.s3_retained_proof(t.operation_id,t.adapter,t.blob_key,t.object_version) then
      raise exception using errcode='55000',message='S3 retained parent responsibility unavailable'; end if;
  end loop;
  return null;
end $$;

create function record_platform_internal.s3_control_check()
returns trigger language plpgsql volatile security definer set search_path=pg_catalog as $$
declare t record_platform_internal.s3_purge_targets;
begin
  perform record_platform_internal.record_portability_v1_epoch_share();
  if exists(select 1 from record_platform_internal.s3_purge_targets where outcome='retained_referenced') then
    begin
      perform 1 from public.attachment_quota_accounts where project_id='default' for update nowait;
      lock table public.blob_objects in share row exclusive mode nowait;
      lock table public.attachment_upload_parts in share row exclusive mode nowait;
    exception when lock_not_available then
      raise exception using errcode='40001',message='S3 control route changed; restart transaction';
    end;
  end if;
  for t in select x.* from record_platform_internal.s3_purge_targets x where x.outcome='retained_referenced'
    order by x.operation_id collate "C",x.adapter collate "C",x.blob_key collate "C",x.object_version collate "C" loop
    if not record_platform_internal.s3_retained_proof(t.operation_id,t.adapter,t.blob_key,t.object_version) then
      raise exception using errcode='55000',message='S3 retained control responsibility unavailable'; end if;
  end loop;
  return null;
end $$;

do $$
declare relation_name text;
begin
  foreach relation_name in array array['record_export_jobs','record_export_artifacts','record_import_jobs',
    'record_import_artifacts','record_import_plans','record_import_entity_mappings','record_attachments',
    'attachment_upload_parts','blob_gc_pins','blob_objects','blob_publication_intents',
    'record_write_obligations','record_write_obligation_targets'] loop
    execute format('create trigger s3_reference_guard before insert or update or delete on public.%I for each row execute function record_platform_internal.s3_reference_guard()',relation_name);
    execute format('create constraint trigger s3_reference_check after update or delete on public.%I deferrable initially deferred for each row execute function record_platform_internal.s3_reference_check()',relation_name);
  end loop;
  foreach relation_name in array array['attachment_uploads','attachment_processor_jobs','record_drafts'] loop
    execute format('create trigger s3_parent_guard before update or delete on public.%I for each row execute function record_platform_internal.s3_parent_guard()',relation_name);
    execute format('create constraint trigger s3_parent_check after update or delete on public.%I deferrable initially deferred for each row execute function record_platform_internal.s3_parent_check()',relation_name);
  end loop;
end $$;
create constraint trigger s3_control_check after insert or update or delete on public.record_portability_v1_targets
  deferrable initially deferred for each row execute function record_platform_internal.s3_control_check();
create constraint trigger s3_control_check after insert or update or delete on public.blob_gc_deletions
  deferrable initially deferred for each row execute function record_platform_internal.s3_control_check();
create constraint trigger s3_control_check after insert or update or delete on record_platform_internal.s3_purge_targets
  deferrable initially deferred for each row execute function record_platform_internal.s3_control_check();
revoke all on function record_platform_internal.s3_reference_descriptor(record_platform_internal.s3_purge_targets),
  record_platform_internal.s3_capture_copy_owners(text,text,text,text),
  record_platform_internal.s3_retained_candidates(text,text,text,text),record_platform_internal.s3_successor_owner_matches(jsonb,text,text,text,text),
  record_platform_internal.s3_link_successors(text,text,text,text),record_platform_internal.s3_link_v1_successor(),
  record_platform_internal.s3_gc_successor_allowed(text,text,text,text,text,bytea),
  record_platform_internal.s3_retained_proof(text,text,text,text),record_platform_internal.s3_retained_proof_walk(text,text,text,text,text[]),
  record_platform_internal.s3_successor_path(text,text,text,text,text,text),
  record_platform_internal.s3_reference_match(text,jsonb,record_platform_internal.s3_purge_targets),
  record_platform_internal.s3_reference_guard(),record_platform_internal.s3_reference_check(),
  record_platform_internal.s3_parent_guard(),record_platform_internal.s3_parent_check(),record_platform_internal.s3_control_check() from public;

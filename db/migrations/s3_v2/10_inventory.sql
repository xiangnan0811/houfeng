-- The operation inventory is private to the deletion worker's commands.
create table record_platform_internal.s3_purge_preparations (
  operation_id text not null references public.record_purge_operations(operation_id) on delete restrict,
  adapter text not null check (adapter in ('record_attachments','record_portability')),
  record_id text not null,
  surface_digest bytea not null check (octet_length(surface_digest)=32),
  storage_binding bytea not null check (octet_length(storage_binding)=32),
  logical_rows bigint not null check (logical_rows>=0),
  part_rows bigint not null check (part_rows>=0),
  workspace_digest bytea not null check (octet_length(workspace_digest)=32),
  prepared_at timestamptz not null default clock_timestamp(),
  primary key (operation_id,adapter)
);

create table record_platform_internal.s3_purge_targets (
  operation_id text not null,
  adapter text not null,
  blob_key text not null check (blob_key ~ '^sha256/[0-9a-f]{64}$'),
  object_version text not null check (length(object_version) between 1 and 1024 and object_version<>'null'),
  sha256_digest bytea not null check (octet_length(sha256_digest)=32),
  size_bytes bigint not null check (size_bytes>0),
  metadata_present boolean not null,
  obligation_ids text[] not null,
  retained_evidence jsonb not null default '[]'::jsonb check (jsonb_typeof(retained_evidence)='array'),
  state text not null default 'pending' check (state in ('pending','claimed','retry_wait','completed')),
  dispatch_id uuid,
  owner_generation bigint,
  attempt bigint not null default 0 check (attempt>=0),
  retry_at timestamptz,
  outcome text check (outcome in ('deleted','already_absent','retained_referenced')),
  receipt_digest bytea check (receipt_digest is null or octet_length(receipt_digest)=32),
  completed_at timestamptz,
  primary key (operation_id,adapter,blob_key,object_version),
  foreign key (operation_id,adapter) references record_platform_internal.s3_purge_preparations(operation_id,adapter) on delete restrict,
  check (blob_key='sha256/'||encode(sha256_digest,'hex')),
  check (array_position(obligation_ids,null) is null),
  check ((state='completed')=(outcome is not null and receipt_digest is not null and completed_at is not null)),
  check ((state='retry_wait')=(retry_at is not null))
);

create index s3_purge_targets_identity on record_platform_internal.s3_purge_targets(blob_key,object_version);
revoke all on record_platform_internal.s3_purge_preparations, record_platform_internal.s3_purge_targets from public;

create trigger s3_purge_preparation_immutable before update or delete
  on record_platform_internal.s3_purge_preparations for each row
  execute function record_platform_internal.local_blob_immutable_identity();
create trigger s3_purge_preparation_no_truncate before truncate
  on record_platform_internal.s3_purge_preparations for each statement
  execute function record_platform_internal.local_blob_immutable_identity();
create trigger s3_purge_target_no_truncate before truncate
  on record_platform_internal.s3_purge_targets for each statement
  execute function record_platform_internal.local_blob_immutable_identity();

create function record_platform_internal.s3_purge_target_immutable()
returns trigger language plpgsql security definer set search_path=pg_catalog as $$
begin
  if tg_op='DELETE' or old.state='completed' or
    (old.operation_id,old.adapter,old.blob_key,old.object_version,old.sha256_digest,
      old.size_bytes,old.metadata_present,old.obligation_ids) is distinct from
    (new.operation_id,new.adapter,new.blob_key,new.object_version,new.sha256_digest,
      new.size_bytes,new.metadata_present,new.obligation_ids) then
    raise exception using errcode='55000',message='S3 purge target identity is immutable';
  end if;
  return new;
end $$;
create trigger s3_purge_target_immutable before update or delete
  on record_platform_internal.s3_purge_targets for each row
  execute function record_platform_internal.s3_purge_target_immutable();
revoke all on function record_platform_internal.s3_purge_target_immutable() from public;

-- Epoch microseconds avoid session TimeZone-dependent receipt preimages.
create function record_platform_internal.s3_proof(t record_platform_internal.s3_purge_targets)
returns bytea language sql volatile security definer set search_path=pg_catalog as $$
  select sha256(convert_to(jsonb_build_array('houfeng.record-s3-purge.v2',t.operation_id,t.adapter,
    encode(p.storage_binding,'hex'),t.blob_key,t.object_version,encode(t.sha256_digest,'hex'),
    t.size_bytes,t.metadata_present,to_jsonb(t.obligation_ids),t.retained_evidence,t.outcome,
    (extract(epoch from t.completed_at)*1000000)::bigint)::text,'UTF8'))
  from record_platform_internal.s3_purge_preparations p
  where (p.operation_id,p.adapter)=(t.operation_id,t.adapter)
$$;
revoke all on function record_platform_internal.s3_proof(record_platform_internal.s3_purge_targets) from public;

-- Source facts are authenticated using the original registration and return,
-- never inferred from the currently configured S3 route.
create function record_platform_internal.s3_add_target(
  op text, kind text, k text, ver text, digest bytea, bytes bigint, accounted boolean, ids text[])
returns void language plpgsql volatile security definer set search_path=pg_catalog as $$
declare p record_platform_internal.s3_purge_preparations; old_target record_platform_internal.s3_purge_targets;
  writer public.record_write_obligations; previous record_platform_internal.s3_purge_targets;
begin
  select * into strict p from record_platform_internal.s3_purge_preparations
    where operation_id=op and adapter=kind;
  if k is null or k !~ '^sha256/[0-9a-f]{64}$' or ver is null or length(ver) not between 1 and 1024
    or ver='null' or digest is null or octet_length(digest)<>32 or k<>'sha256/'||encode(digest,'hex')
    or bytes is null or bytes<=0 or accounted is null or ids is null or array_position(ids,null) is not null
    or ids is distinct from array(select x from (select distinct value x from unnest(ids) value) unique_ids order by x collate "C")
    or (accounted and kind<>'record_attachments') then
    raise exception using errcode='55000',message='invalid S3 target identity';
  end if;
  -- An export can be the last surviving owner of previously retained
  -- attachment bytes. Carry accounting only from that exact proven target.
  if kind='record_portability' and exists(select 1 from public.blob_objects b
    where (b.backend_kind,b.blob_key,b.object_version)=('s3',k,ver))
    and not exists(select 1 from public.record_attachments a
      where (a.blob_key,a.blob_object_version)=(k,ver)
        or (a.preview_blob_key,a.preview_blob_object_version)=(k,ver))
    and not exists(select 1 from public.attachment_upload_parts part
      where part.sha256_digest=digest and part.object_version=ver) then
    if not exists(select 1 from record_platform_internal.s3_purge_targets prior
      join record_platform_internal.s3_purge_preparations prior_p
        on (prior_p.operation_id,prior_p.adapter)=(prior.operation_id,prior.adapter)
      where prior.adapter='record_attachments' and prior.metadata_present and prior.state='completed'
        and prior.outcome='retained_referenced' and prior.blob_key=k and prior.object_version=ver
        and (prior.sha256_digest,prior.size_bytes,prior_p.storage_binding) is not distinct from (digest,bytes,p.storage_binding)
        and prior.receipt_digest=record_platform_internal.s3_proof(prior)
        and record_platform_internal.s3_retained_proof(prior.operation_id,prior.adapter,k,ver)) then
      raise exception using errcode='55000',message='S3 attachment accounting handoff unavailable';
    end if;
    accounted:=true;
  end if;
  if accounted and not exists(select 1 from public.blob_objects b
    where (b.blob_key,b.object_version,b.sha256_digest,b.size_bytes,b.backend_kind)
      is not distinct from (k,ver,digest,bytes,'s3')) then
    raise exception using errcode='55000',message='S3 attachment accounting identity unavailable';
  end if;
  if cardinality(ids)=0 and (kind<>'record_attachments' or not exists(
    select 1 from public.record_attachments a left join public.record_drafts d on d.draft_id=a.draft_id
    join public.record_write_obligations w on w.backend_kind='s3' and w.storage_binding=p.storage_binding
      and (w.canonical_key,w.object_version,w.sha256_digest,w.size_bytes)=(k,ver,digest,bytes)
    where coalesce(a.record_id,d.record_id)=p.record_id and a.copied_from_attachment_id is not null
      and ((a.blob_key,a.blob_object_version)=(k,ver) or (a.preview_blob_key,a.preview_blob_object_version)=(k,ver))
      and record_platform_internal.record_portability_v1_s3_source_valid(to_jsonb(w),w.obligation_id)
      and (exists(select 1 from record_platform_internal.s3_purge_copy_origins c
          join record_platform_internal.s3_purge_targets prior
            on (prior.operation_id,prior.adapter,prior.blob_key,prior.object_version)=
               (c.operation_id,c.adapter,c.blob_key,c.object_version)
          where (c.blob_key,c.object_version,c.attachment_id,c.copied_from_attachment_id,c.obligation_id)
            =(k,ver,a.attachment_id,a.copied_from_attachment_id,w.obligation_id)
            and prior.state='completed' and prior.outcome='retained_referenced'
            and prior.receipt_digest=record_platform_internal.s3_proof(prior)
            and exists(select 1 from jsonb_array_elements(prior.retained_evidence) e(value)
              where e.value->>0='attachment' and e.value->>1=a.attachment_id)
            and record_platform_internal.s3_retained_proof(prior.operation_id,prior.adapter,k,ver))
        or exists(select 1 from public.record_attachments source
          where source.attachment_id=a.copied_from_attachment_id
            and ((source.blob_key,source.blob_object_version)=(k,ver)
              or (source.preview_blob_key,source.preview_blob_object_version)=(k,ver))
            and ((w.origin_kind='upload' and exists(select 1 from public.attachment_uploads u
                  where u.upload_id=w.origin_id and u.attachment_id=source.attachment_id))
              or (w.origin_kind='processor_preview' and exists(select 1 from public.attachment_processor_jobs j
                  where j.processor_job_id=w.origin_id and j.attachment_id=source.attachment_id))
              or (w.origin_kind='import_attachment' and exists(select 1 from public.record_write_obligation_targets ot
                  where ot.obligation_id=w.obligation_id and ot.attachment_id=source.attachment_id))))))) then
    raise exception using errcode='55000',message='S3 copied target original writer unavailable';
  end if;
  for writer in select o.* from public.record_write_obligations o where o.obligation_id=any(ids)
    order by o.obligation_id collate "C" for update loop
    if (writer.operation_id,writer.handed_off_at is not null,writer.backend_kind,writer.storage_binding,
        writer.canonical_key,writer.object_version,writer.sha256_digest,writer.size_bytes)
      is distinct from (op,true,'s3',p.storage_binding,k,ver,digest,bytes)
      or (kind='record_attachments' and writer.origin_kind not in ('upload','processor_preview','import_attachment'))
      or (kind='record_portability' and writer.origin_kind not in ('export_artifact','import_archive'))
      or not record_platform_internal.record_portability_v1_s3_source_valid(to_jsonb(writer),writer.obligation_id) then
      raise exception using errcode='55000',message='S3 target source identity unavailable';
    end if;
  end loop;
  if (select count(*) from public.record_write_obligations o where o.obligation_id=any(ids))<>cardinality(ids)
    or not exists(select 1 from public.record_write_obligations o where o.backend_kind='s3'
      and (o.storage_binding,o.canonical_key,o.object_version,o.sha256_digest,o.size_bytes)
        is not distinct from (p.storage_binding,k,ver,digest,bytes)
      and (kind<>'record_attachments' or o.origin_kind in ('upload','processor_preview','import_attachment'))
      and record_platform_internal.record_portability_v1_s3_source_valid(to_jsonb(o),o.obligation_id)) then
    raise exception using errcode='55000',message='S3 target original writer unavailable';
  end if;
  if exists(select 1 from public.record_write_obligations o where o.backend_kind='s3' and o.canonical_key=k
    and o.cleanup_completed_at is null and (o.object_version is null or o.object_version=ver)
    and (o.outcome<>'materialized' or o.storage_binding is null
      or not record_platform_internal.record_portability_v1_s3_source_valid(to_jsonb(o),o.obligation_id))) then
    raise exception using errcode='55000',message='S3 target has an unresolved writer';
  end if;
  -- Legacy GC history has no authenticated storage route; a matching exact
  -- key/version cannot safely be dismissed as a different bucket.
  if exists(select 1 from public.blob_gc_deletions g where g.backend_kind='s3'
    and g.blob_key=k and (g.object_version is null or g.object_version=ver)) then
    raise exception using errcode='55000',message='S3 target conflicts with prior GC history';
  end if;
  perform record_platform_internal.s3_v1_gc_barrier_original('s3',null,null,k,ver,null,p.storage_binding);
  select * into old_target from record_platform_internal.s3_purge_targets t
    where (t.operation_id,t.adapter,t.blob_key,t.object_version)=(op,kind,k,ver);
  if found then
    if (old_target.sha256_digest,old_target.size_bytes,old_target.metadata_present,old_target.obligation_ids)
      is distinct from (digest,bytes,accounted,ids) then
      raise exception using errcode='55000',message='S3 target replay conflict';
    end if;
    return;
  end if;
  if exists(select 1 from record_platform_internal.s3_purge_targets t
    where t.blob_key=k and t.object_version=ver and (t.state<>'completed' or t.outcome<>'retained_referenced')) then
    raise exception using errcode='55000',message='S3 target has another physical responsibility';
  end if;
  insert into record_platform_internal.s3_purge_targets(operation_id,adapter,blob_key,object_version,
    sha256_digest,size_bytes,metadata_present,obligation_ids)
    values(op,kind,k,ver,digest,bytes,accounted,ids);
  perform record_platform_internal.s3_capture_copy_owners(op,kind,k,ver);
  perform record_platform_internal.s3_link_successors(op,kind,k,ver);
  if kind='record_portability' and accounted and not exists(
    select 1 from record_platform_internal.s3_purge_targets original
    join record_platform_internal.s3_purge_preparations original_p
      on (original_p.operation_id,original_p.adapter)=(original.operation_id,original.adapter)
    where original.adapter='record_attachments' and original.metadata_present
      and original.state='completed' and original.outcome='retained_referenced'
      and (original.blob_key,original.object_version,original.sha256_digest,original.size_bytes,original_p.storage_binding)
        is not distinct from (k,ver,digest,bytes,p.storage_binding)
      and original.receipt_digest=record_platform_internal.s3_proof(original)
      and record_platform_internal.s3_successor_path(original.operation_id,original.adapter,op,kind,k,ver)) then
    raise exception using errcode='55000',message='S3 attachment accounting successor link unavailable';
  end if;
  for previous in select t.* from record_platform_internal.s3_purge_targets t
    where t.blob_key=k and t.object_version=ver and (t.operation_id,t.adapter)<>(op,kind)
    order by t.operation_id collate "C",t.adapter collate "C" loop
    if not record_platform_internal.s3_retained_proof(previous.operation_id,previous.adapter,k,ver) then
      raise exception using errcode='55000',message='S3 retained responsibility has no exact successor';
    end if;
  end loop;
end $$;
revoke all on function record_platform_internal.s3_add_target(text,text,text,text,bytea,bigint,boolean,text[]) from public;

-- This is evaluated after logical removal while the common source locks remain
-- held. Unknown or ephemeral references cannot serve as a durable owner.
create function record_platform_internal.s3_referenced(k text, ver text)
returns boolean language plpgsql volatile security definer set search_path=pg_catalog as $$
declare t record_platform_internal.s3_purge_targets; p record_platform_internal.s3_purge_preparations;
  candidate public.record_portability_v1_targets; evidence jsonb;
begin
  select * into strict t from record_platform_internal.s3_purge_targets x
    where x.blob_key=k and x.object_version=ver and x.state<>'completed';
  select * into strict p from record_platform_internal.s3_purge_preparations x
    where (x.operation_id,x.adapter)=(t.operation_id,t.adapter);
  candidate.backend_kind:='s3'; candidate.blob_key:=k; candidate.object_version_id:=ver;
  candidate.sha256:=t.sha256_digest; candidate.byte_size:=t.size_bytes;
  candidate.storage_binding:=p.storage_binding;
  evidence:=record_platform_internal.s3_retained_candidates(t.operation_id,t.adapter,k,ver);
  if jsonb_typeof(evidence) is distinct from 'array'
    or exists(select 1 from public.blob_gc_pins pin where pin.blob_key=k and pin.blob_object_version=ver
      and pin.expires_at>clock_timestamp())
    or exists(select 1 from public.record_attachments a left join public.record_drafts d on d.draft_id=a.draft_id
      where coalesce(a.record_id,d.record_id)=p.record_id and
        ((a.blob_key,a.blob_object_version)=(k,ver) or (a.preview_blob_key,a.preview_blob_object_version)=(k,ver)))
    or exists(select 1 from public.attachment_upload_parts part
      join public.attachment_uploads u using(upload_id) join public.record_attachments a on a.attachment_id=u.attachment_id
      left join public.record_drafts d on d.draft_id=a.draft_id
      where coalesce(a.record_id,d.record_id)=p.record_id and part.sha256_digest=t.sha256_digest and part.object_version=ver)
    or exists(select 1 from public.record_export_artifacts a join public.record_export_jobs j using(export_job_id)
      where j.record_id=p.record_id and a.backend_kind='s3' and a.blob_key=k
        and (a.object_version_id is null or a.object_version_id=ver))
    or record_platform_internal.record_portability_v1_ambiguous_references(candidate,p.record_id,
      array[]::text[],t.obligation_ids,evidence) then
    raise exception using errcode='55000',message='S3 target has an ambiguous or unclosed reference';
  end if;
  if jsonb_array_length(evidence)=0 and
    ((t.metadata_present and not exists(select 1 from public.blob_objects b
      where (b.backend_kind,b.blob_key,b.object_version,b.sha256_digest,b.size_bytes)
        is not distinct from ('s3',k,ver,t.sha256_digest,t.size_bytes)))
    or (not t.metadata_present and exists(select 1 from public.blob_objects b
      where (b.backend_kind,b.blob_key,b.object_version)=('s3',k,ver))) ) then
    raise exception using errcode='55000',message='S3 attachment accounting responsibility unavailable';
  end if;
  return jsonb_array_length(evidence)>0;
exception when no_data_found or too_many_rows then
  raise exception using errcode='55000',message='S3 target responsibility unavailable';
end $$;
revoke all on function record_platform_internal.s3_referenced(text,text) from public;

create function record_platform_internal.s3_seal(op text, kind text, k text, ver text, result text)
returns void language plpgsql volatile security definer set search_path=pg_catalog as $$
declare t record_platform_internal.s3_purge_targets; live boolean; affected bigint; removed bigint;
begin
  select * into strict t from record_platform_internal.s3_purge_targets x
    where (x.operation_id,x.adapter,x.blob_key,x.object_version)=(op,kind,k,ver) for update;
  if result not in ('deleted','already_absent','retained_referenced') or result is null then
    raise exception using errcode='22023',message='invalid S3 purge outcome';
  end if;
  if t.state='completed' then
    if t.outcome is distinct from result or t.receipt_digest is distinct from record_platform_internal.s3_proof(t)
      or (result='retained_referenced' and not record_platform_internal.s3_retained_proof(op,kind,k,ver)) then
      raise exception using errcode='55000',message='S3 purge completion proof conflict';
    end if;
    return;
  end if;
  if (result='retained_referenced' and t.state<>'pending')
    or (result<>'retained_referenced' and (t.state<>'claimed' or t.dispatch_id is null or t.owner_generation is null)) then
    raise exception using errcode='55000',message='S3 purge completion lacks exact dispatch';
  end if;
  live:=record_platform_internal.s3_referenced(k,ver);
  if live is distinct from (result='retained_referenced') then
    raise exception using errcode='55000',message='S3 purge references changed';
  end if;
  if result='retained_referenced' then
    t.retained_evidence:=record_platform_internal.s3_retained_candidates(op,kind,k,ver);
    if jsonb_typeof(t.retained_evidence) is distinct from 'array' or jsonb_array_length(t.retained_evidence)=0 then
      raise exception using errcode='55000',message='S3 retained owner evidence unavailable';
    end if;
  else
    -- Unproven attachment accounting cannot be consumed by portability.
    if not t.metadata_present and exists(select 1 from public.blob_objects b
      where (b.backend_kind,b.blob_key,b.object_version)=('s3',k,ver)) then
      raise exception using errcode='55000',message='S3 attachment accounting responsibility unavailable';
    end if;
    if t.metadata_present then
      delete from public.blob_gc_pins where blob_key=k and blob_object_version=ver and expires_at<=clock_timestamp();
      delete from public.blob_objects b where (b.backend_kind,b.blob_key,b.object_version,b.sha256_digest,b.size_bytes)
        is not distinct from ('s3',k,ver,t.sha256_digest,t.size_bytes) returning b.size_bytes into removed;
      if removed is distinct from t.size_bytes then
        raise exception using errcode='55000',message='S3 attachment accounting identity changed';
      end if;
      update public.attachment_quota_accounts q set physical_bytes=q.physical_bytes-removed,
        quota_version=q.quota_version+1,updated_at=clock_timestamp()
        where q.project_id='default' and q.physical_bytes>=removed;
      if not found then raise exception using errcode='55000',message='S3 physical quota settlement conflict'; end if;
    end if;
  end if;
  t.state:='completed'; t.retry_at:=null; t.outcome:=result; t.completed_at:=clock_timestamp();
  t.receipt_digest:=record_platform_internal.s3_proof(t);
  if t.receipt_digest is null then raise exception using errcode='55000',message='S3 receipt unavailable'; end if;
  update public.record_write_obligations w set cleanup_outcome=result,cleanup_receipt=t.receipt_digest,
    cleanup_completed_at=t.completed_at,quota_settled_at=case when result<>'retained_referenced' then t.completed_at end
    where w.obligation_id=any(t.obligation_ids) and w.operation_id=op and w.handed_off_at is not null
      and w.cleanup_completed_at is null;
  get diagnostics affected=row_count;
  if affected<>cardinality(t.obligation_ids) then
    raise exception using errcode='55000',message='S3 original obligation settlement conflict';
  end if;
  update record_platform_internal.s3_purge_targets x set state=t.state,retry_at=null,outcome=t.outcome,
    retained_evidence=t.retained_evidence,receipt_digest=t.receipt_digest,completed_at=t.completed_at
    where (x.operation_id,x.adapter,x.blob_key,x.object_version)=(op,kind,k,ver);
end $$;
revoke all on function record_platform_internal.s3_seal(text,text,text,text,text) from public;

-- Older cleanup commands include paths that invoke the V1 inner barrier
-- directly. Both entry points must see the durable V2 inventory, even when
-- no V1 manifest exists and even after an exact remote response is lost.
create function record_platform_internal.s3_gc_barrier(
  backend text, k text, ver text, deletion text, route bytea)
returns void language plpgsql volatile security definer set search_path=pg_catalog as $$
declare t record_platform_internal.s3_purge_targets;
begin
  if backend is distinct from 's3' then return; end if;
  perform record_platform_internal.record_portability_v1_epoch_share();
  -- Read-only verification cannot dispatch a deletion and need not take a
  -- write fence. Every mutating caller shares the dispatch serialization.
  if current_setting('transaction_read_only')='off' then
    perform record_platform_internal.record_blob_strong_fence();
  end if;
  if exists(select 1 from public.record_write_obligations o where o.backend_kind='s3'
    and o.origin_kind='upload' and o.canonical_key=k and o.dispatched_at is not null
    and o.outcome in ('registered','remote_unknown') and o.cleanup_completed_at is null) then
    raise exception using errcode='55000',message='S3 upload writer closure unresolved';
  end if;
  for t in select x.* from record_platform_internal.s3_purge_targets x
    join record_platform_internal.s3_purge_preparations p using(operation_id,adapter)
    where x.blob_key=k and (ver is null or x.object_version=ver)
      and (route is null or p.storage_binding=route)
    order by x.operation_id collate "C",x.adapter collate "C" loop
    if t.state<>'completed' or t.outcome<>'retained_referenced'
      or not record_platform_internal.s3_gc_successor_allowed(t.operation_id,t.adapter,k,t.object_version,deletion,route) then
      raise exception using errcode='55000',message='S3 version belongs to a protected purge responsibility';
    end if;
  end loop;
end $$;
revoke all on function record_platform_internal.s3_gc_barrier(text,text,text,text,bytea) from public;

do $migration$
declare definition text; changed text;
begin
  definition:=pg_get_functiondef('record_platform_internal.record_portability_v1_gc_barrier_impl(text,uuid,uuid,text,text,text,bytea)'::regprocedure);
  changed:=replace(definition,'record_platform_internal.record_portability_v1_gc_barrier_impl(',
    'record_platform_internal.s3_v1_gc_barrier_original(');
  if changed=definition then raise exception 'S3 original V1 barrier anchor missing'; end if;
  execute changed;
  execute 'revoke all on function record_platform_internal.s3_v1_gc_barrier_original(text,uuid,uuid,text,text,text,bytea) from public';
  changed:=replace(definition,E'begin\n  for t in select x.* from public.record_portability_v1_targets x',
    E'begin\n  perform record_platform_internal.s3_gc_barrier(backend,key,version,registered_deletion_id,bound_route);\n  for t in select x.* from public.record_portability_v1_targets x');
  if changed=definition then raise exception 'S3 V1 inner barrier anchor missing'; end if;
  execute changed;
  definition:=pg_get_functiondef('record_platform_internal.record_portability_v1_gc_barrier(text,uuid,uuid,text,text,text)'::regprocedure);
  changed:=replace(definition,E'begin\n  -- Unknown version or route remains a possible match.',
    E'begin\n  perform record_platform_internal.s3_gc_barrier(backend,key,version,registered_deletion_id,null);\n  -- Unknown version or route remains a possible match.');
  if changed=definition then raise exception 'S3 V1 outer barrier anchor missing'; end if;
  execute changed;
end $migration$;

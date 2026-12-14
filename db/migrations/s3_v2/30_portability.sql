-- The source rows survive logical deletion so that an artifact cannot be
-- substituted for another writer's otherwise identical object.
create table record_platform_internal.s3_portability_sources (
  operation_id text not null,
  source_kind text not null check (source_kind in ('export','import','obligation')),
  source_id text not null,
  job_id text not null,
  obligation_id text not null,
  blob_key text not null,
  object_version text not null,
  sha256_digest bytea not null check (octet_length(sha256_digest)=32),
  size_bytes bigint not null check (size_bytes>0),
  storage_binding bytea not null check (octet_length(storage_binding)=32),
  primary key (operation_id,source_kind,source_id)
);
revoke all on table record_platform_internal.s3_portability_sources from public;

create table record_platform_internal.s3_portability_inventories (
  operation_id text primary key,
  owners jsonb not null,
  obligation_ids text[] not null
);
revoke all on table record_platform_internal.s3_portability_inventories from public;
alter table record_platform_internal.s3_portability_sources
  add foreign key (operation_id) references record_platform_internal.s3_portability_inventories(operation_id) on delete restrict,
  add foreign key (obligation_id) references public.record_write_obligations(obligation_id) on delete restrict;
create trigger s3_portability_sources_immutable before update or delete or truncate
  on record_platform_internal.s3_portability_sources for each statement
  execute function record_platform_internal.local_blob_immutable_identity();
create trigger s3_portability_inventories_immutable before update or delete or truncate
  on record_platform_internal.s3_portability_inventories for each statement
  execute function record_platform_internal.local_blob_immutable_identity();

-- Called only inside the already admitted, locked V2 command transaction.
create function record_platform_internal.s3_prepare_portability(v jsonb)
returns void language plpgsql security definer set search_path=pg_catalog as $$
declare
  op text:=v->>'operation_id'; target text:=v->>'record_id';
  binding bytea:=decode(v->>'storage_binding','hex');
  export_jobs text[]; import_jobs text[]; removable_jobs text[]; obligation_ids text[];
  removed bigint; changed bigint; actual bigint:=0; manifest bytea; owners jsonb; p record; g record;
begin
  select * into p from record_platform_internal.s3_purge_preparations
    where operation_id=op and adapter='record_portability';
  if found then
    if (p.record_id,p.surface_digest) is distinct from (target,decode(v->>'surface_digest','hex')) then
      raise exception using errcode='55000',message='portability S3 preparation conflict';
    end if;
    return;
  end if;
  if exists(select 1 from public.record_portability_cleanup_preparations where operation_id=op)
    or exists(select 1 from public.record_portability_v1_preparations where operation_id=op) then
    raise exception using errcode='55000',message='portability cleanup authority conflict';
  end if;

  select coalesce(array_agg(j.export_job_id order by j.export_job_id collate "C"),'{}'::text[])
    into export_jobs from public.record_export_jobs j where j.project_id='default' and j.record_id=target;
  select coalesce(array_agg(x.job_id order by x.job_id collate "C"),'{}'::text[]) into import_jobs from (
    select plan.import_job_id job_id from public.record_import_plans plan
      join public.record_import_entity_mappings m using(import_plan_id)
      where (m.entity_kind='record' and m.target_id=target)
        or (m.entity_kind in ('evidence','attachment') and m.owner_target_record_id=target)
    union select o.origin_id from public.record_write_obligations o
      where o.origin_kind in ('import_archive','import_attachment') and
        (o.record_id=target or exists(select 1 from public.record_write_obligation_targets t
          where t.obligation_id=o.obligation_id and t.record_id=target))
  ) x;
  begin
    perform 1 from public.record_export_jobs j where j.export_job_id=any(export_jobs)
      order by j.export_job_id collate "C" for update nowait;
    perform 1 from public.record_import_jobs j where j.import_job_id=any(import_jobs)
      order by j.import_job_id collate "C" for update nowait;
    perform 1 from public.record_import_plans plan where plan.import_job_id=any(import_jobs)
      order by plan.import_plan_id collate "C" for update nowait;
    perform 1 from public.record_write_obligations o where
      (o.origin_kind='export_artifact' and (o.origin_id=any(export_jobs) or o.record_id=target))
      or (o.origin_kind='import_archive' and (o.origin_id=any(import_jobs) or o.record_id=target))
      order by o.obligation_id collate "C" for update nowait;
  exception when lock_not_available then
    raise exception using errcode='40001',message='portability source route changed; restart transaction';
  end;
  if exists(select 1 from public.record_export_jobs j where j.export_job_id=any(export_jobs) and j.export_kind='pdf')
    or exists(select 1 from public.record_export_artifacts a where a.export_job_id=any(export_jobs) and a.artifact_kind='pdf')
    or exists(select 1 from public.record_write_obligations o join public.record_export_jobs j on j.export_job_id=o.origin_id
      where o.origin_kind='export_artifact' and o.record_id=target and j.export_kind='pdf') then
    raise exception using errcode='55000',message='PDF workspace cleanup evidence unavailable';
  end if;
  if exists(select 1 from public.record_write_obligations o join public.record_export_jobs j on j.export_job_id=o.origin_id
    where o.origin_kind='export_artifact' and o.record_id=target and j.record_id is distinct from target) then
    raise exception using errcode='55000',message='portability export owner route conflict';
  end if;
  removable_jobs:=record_platform_internal.record_portability_v1_removable_jobs(target,import_jobs);

  -- Every affected source, including a surviving shared archive, must have a
  -- real registration and matching materialized return on this exact route.
  if exists(select 1 from public.record_write_obligations o where
    ((o.origin_kind='export_artifact' and (o.origin_id=any(export_jobs) or o.record_id=target))
      or (o.origin_kind='import_archive' and (o.origin_id=any(import_jobs) or o.record_id=target)))
    and (o.storage_binding is distinct from binding
      or not record_platform_internal.record_portability_v1_s3_source_valid(to_jsonb(o),o.obligation_id)
      or o.cleanup_completed_at is not null or o.cleanup_owner_id is not null
      or exists(select 1 from public.blob_publication_intents i where i.publication_id=o.publication_id
        and i.publication_state in ('prepared','published'))))
    or exists(select 1 from public.record_export_artifacts a
      left join public.record_write_obligations o on o.obligation_id=a.obligation_id
      where a.export_job_id=any(export_jobs) and (o.obligation_id is null
        or o.origin_kind<>'export_artifact' or o.origin_id<>a.export_job_id
        or (a.backend_kind,a.blob_key,a.object_version_id,a.sha256,a.byte_size,a.namespace_id)
          is distinct from (o.backend_kind,o.canonical_key,o.object_version,o.sha256_digest,o.size_bytes,o.namespace_id)))
    or exists(select 1 from public.record_import_artifacts a
      left join public.record_write_obligations o on o.obligation_id=a.obligation_id
      where a.import_job_id=any(import_jobs) and (o.obligation_id is null
        or o.origin_kind<>'import_archive' or o.origin_id<>a.import_job_id
        or (a.backend_kind,a.blob_key,a.object_version_id,a.sha256,a.byte_size,a.namespace_id)
          is distinct from (o.backend_kind,o.canonical_key,o.object_version,o.sha256_digest,o.size_bytes,o.namespace_id))) then
    raise exception using errcode='55000',message='portability S3 source identity or writer closure unavailable';
  end if;
  -- An archive target is tied to the actual plan before that plan can be
  -- removed; a NULL original plan digest is allowed, never invented.
  if exists(select 1 from public.record_write_obligation_targets t
    join public.record_write_obligations o using(obligation_id)
    left join public.record_import_plans plan on plan.import_job_id=o.origin_id
    where t.record_id=target and o.origin_kind='import_archive' and o.origin_id=any(import_jobs)
      and (plan.import_plan_id is null or t.plan_digest is distinct from plan.plan_digest
        or (o.plan_digest is not null and o.plan_digest is distinct from plan.plan_digest))) then
    raise exception using errcode='55000',message='portability archive target plan unavailable';
  end if;
  if exists(select 1 from public.record_write_obligation_targets own
    join public.record_write_obligations o using(obligation_id)
    where own.record_id=target and o.origin_kind='import_archive'
      and o.origin_id=any(import_jobs) and not (o.origin_id=any(removable_jobs))
      and (o.operation_id is not null or not exists(
        select 1 from public.record_write_obligation_targets other
        join public.records live on live.project_id=o.project_id and live.record_id=other.record_id
        join public.record_import_jobs job on job.import_job_id=o.origin_id and job.project_id=o.project_id
        join public.record_import_artifacts artifact on artifact.import_job_id=job.import_job_id
          and artifact.artifact_role='archive' and artifact.obligation_id=o.obligation_id
        where other.obligation_id=o.obligation_id and other.record_id<>target and other.handed_off_at is null))) then
    raise exception using errcode='55000',message='portability shared archive has no surviving owner';
  end if;
  select coalesce(array_agg(o.obligation_id order by o.obligation_id collate "C"),'{}'::text[]) into obligation_ids
    from public.record_write_obligations o where
      (o.origin_kind='export_artifact' and (o.origin_id=any(export_jobs) or o.record_id=target))
      or (o.origin_kind='import_archive' and (o.origin_id=any(removable_jobs)
        or (o.record_id=target and not exists(select 1 from public.record_import_jobs j where j.import_job_id=o.origin_id)
          and not exists(select 1 from public.record_write_obligation_targets t where t.obligation_id=o.obligation_id
            and t.record_id<>target and t.handed_off_at is null))));
  if exists(select 1 from public.record_write_obligations o where o.obligation_id=any(obligation_ids)
    and o.operation_id is not null and o.operation_id<>op) then
    raise exception using errcode='55000',message='portability source already owned by another operation';
  end if;
  removed:=record_platform_internal.record_portability_v1_removed_count(target,export_jobs,removable_jobs);
  owners:=record_platform_internal.record_portability_v1_owners(target,export_jobs,import_jobs);
  manifest:=sha256(convert_to(jsonb_build_array('HOUFENG-S3-PORTABILITY-SOURCES-V2',op,target,owners,obligation_ids)::text,'UTF8'));
  insert into record_platform_internal.s3_purge_preparations
    (operation_id,adapter,record_id,surface_digest,storage_binding,logical_rows,part_rows,workspace_digest)
    values(op,'record_portability',target,decode(v->>'surface_digest','hex'),binding,removed,0,manifest);
  insert into record_platform_internal.s3_portability_inventories(operation_id,owners,obligation_ids)
    values(op,owners,obligation_ids);
  insert into record_platform_internal.s3_portability_sources
    (operation_id,source_kind,source_id,job_id,obligation_id,blob_key,object_version,sha256_digest,size_bytes,storage_binding)
    select op,'obligation',o.obligation_id,o.origin_id,o.obligation_id,o.canonical_key,o.object_version,o.sha256_digest,o.size_bytes,o.storage_binding
      from public.record_write_obligations o where o.obligation_id=any(obligation_ids)
    union all
    select op,'export',a.export_artifact_id,a.export_job_id,o.obligation_id,a.blob_key,a.object_version_id,a.sha256,a.byte_size,o.storage_binding
      from public.record_export_artifacts a join public.record_write_obligations o on o.obligation_id=a.obligation_id
      where a.export_job_id=any(export_jobs)
    union all
    select op,'import',a.import_artifact_id,a.import_job_id,o.obligation_id,a.blob_key,a.object_version_id,a.sha256,a.byte_size,o.storage_binding
      from public.record_import_artifacts a join public.record_write_obligations o on o.obligation_id=a.obligation_id
      where a.import_job_id=any(removable_jobs);
  if exists(select 1 from record_platform_internal.s3_portability_sources s where s.operation_id=op
    and not (s.obligation_id=any(obligation_ids))) then
    raise exception using errcode='55000',message='portability artifact has no owned source';
  end if;
  insert into record_platform_internal.record_deletion_effect_scopes
    (transaction_id,backend_pid,record_id,operation_id,authority_kind,authority_digest,effect_kind)
    values(pg_current_xact_id(),pg_backend_pid(),target,op,'online_v2',manifest,'portability');
  update public.record_write_obligations o set operation_id=op,handed_off_at=coalesce(o.handed_off_at,clock_timestamp())
    where o.obligation_id=any(obligation_ids);
  for g in select s.blob_key,s.object_version,s.sha256_digest,s.size_bytes,
      array_agg(s.obligation_id order by s.obligation_id collate "C") ids
    from record_platform_internal.s3_portability_sources s where s.operation_id=op and s.source_kind='obligation'
    group by s.blob_key,s.object_version,s.sha256_digest,s.size_bytes
    order by s.blob_key collate "C",s.object_version collate "C" loop
    perform record_platform_internal.s3_add_target(op,'record_portability',g.blob_key,g.object_version,
      g.sha256_digest,g.size_bytes,false,g.ids);
  end loop;
  insert into public.record_origin_tombstones(project_id,origin_digest,operation_id)
    select distinct 'default',j.archive_digest,op from public.record_import_jobs j where j.import_job_id=any(import_jobs)
    on conflict do nothing;
  insert into public.record_origin_tombstones(project_id,origin_digest,operation_id)
    select o.project_id,o.origin_digest,op from public.record_origins o where o.project_id='default' and o.source_record_id=target
    on conflict do nothing;
  update public.record_write_obligation_targets t set handed_off_at=coalesce(t.handed_off_at,clock_timestamp())
    where t.record_id=target and exists(select 1 from public.record_write_obligations o
      where o.obligation_id=t.obligation_id and o.origin_kind='import_archive' and o.origin_id=any(import_jobs));
  delete from public.record_import_entity_mappings m where (m.entity_kind='record' and m.target_id=target)
    or (m.entity_kind in ('evidence','attachment') and m.owner_target_record_id=target);
  get diagnostics changed=row_count; actual:=actual+changed;
  delete from public.record_export_artifacts a where a.export_job_id=any(export_jobs);
  get diagnostics changed=row_count; actual:=actual+changed;
  delete from public.record_export_jobs j where j.export_job_id=any(export_jobs);
  get diagnostics changed=row_count; actual:=actual+changed;
  delete from public.record_import_artifacts a where a.import_job_id=any(removable_jobs);
  get diagnostics changed=row_count; actual:=actual+changed;
  delete from public.record_import_plans plan where plan.import_job_id=any(removable_jobs);
  get diagnostics changed=row_count; actual:=actual+changed;
  delete from public.record_import_jobs j where j.import_job_id=any(removable_jobs);
  get diagnostics changed=row_count; actual:=actual+changed;
  delete from public.record_origins o where o.project_id='default' and o.source_record_id=target;
  get diagnostics changed=row_count; actual:=actual+changed;
  if actual<>removed then
    raise exception using errcode='55000',message='portability logical deletion count changed';
  end if;
  delete from record_platform_internal.record_deletion_effect_scopes s
    where s.transaction_id=pg_current_xact_id() and s.backend_pid=pg_backend_pid()
      and s.record_id=target and s.operation_id=op and s.effect_kind='portability';
end $$;
revoke all on function record_platform_internal.s3_prepare_portability(jsonb) from public;

-- Policy state and bindings are private to the admitted runtime entry points.
create table record_platform_internal.record_trash_policy_settings (
  singleton boolean primary key default true check (singleton),
  version bigint not null default 1 check (version > 0),
  retention_days bigint not null default 30 check (retention_days between 1 and 36500),
  capacity_bytes bigint not null default 1000000000 check (capacity_bytes between 1000000 and 1000000000000000 and capacity_bytes % 1000000 = 0),
  first_enabled_at timestamptz,
  first_grace_days bigint,
  first_actor_id text,
  check ((first_enabled_at is null) = (first_grace_days is null)),
  check ((first_enabled_at is null) = (first_actor_id is null))
);
insert into record_platform_internal.record_trash_policy_settings(singleton) values (true);

create table record_platform_internal.record_trash_policy_bindings (
  operation_id text primary key,
  record_id text not null,
  actor_id text not null,
  policy_version bigint not null,
  trashed_at timestamptz not null,
  reason text not null check (reason in ('expiry','capacity')),
  transaction_id xid8 not null
);
revoke all on record_platform_internal.record_trash_policy_settings, record_platform_internal.record_trash_policy_bindings from public;

-- Charge each retained body once, and each exact object/payload identity once.
-- A shared identity is protected if any protected trash record references it.
create function record_platform_internal.record_trash_policy_usage()
returns table(total_bytes bigint, protected_bytes bigint, protected_count bigint)
language sql stable security definer set search_path=pg_catalog as $$
  with trash as (
    select r.record_id, exists(select 1 from record_platform_internal.s3_legacy_cutover_records l where l.record_id=r.record_id)
       or exists(select 1 from record_platform_internal.s3_legacy_upload_evidence l where l.record_id=r.record_id) as protected
    from public.records r where r.project_id='default' and r.lifecycle='trashed'
  ), objects as (
    select 'body'::text kind, v.revision_id identity, octet_length(convert_to(v.body_markdown,'UTF8'))::bigint size, t.protected
      from trash t join public.record_revisions v on v.record_id=t.record_id
    union all
    select 'blob', b.blob_key || chr(1) || b.object_version, b.size_bytes, t.protected
      from trash t join public.record_revision_attachments ra on ra.record_id=t.record_id
      join public.record_attachments a on (a.record_id,a.attachment_id)=(ra.record_id,ra.attachment_id)
      join public.blob_objects b on (b.blob_key,b.object_version)=(a.blob_key,a.blob_object_version)
    union all
    select 'blob', b.blob_key || chr(1) || b.object_version, b.size_bytes, t.protected
      from trash t join public.record_revision_attachments ra on ra.record_id=t.record_id
      join public.record_attachments a on (a.record_id,a.attachment_id)=(ra.record_id,ra.attachment_id)
      join public.blob_objects b on (b.blob_key,b.object_version)=(a.preview_blob_key,a.preview_blob_object_version)
    union all
    select 'evidence', encode(p.payload_digest,'hex'), p.canonical_size_bytes, t.protected
      from trash t join public.record_revision_evidence re on re.record_id=t.record_id
      join public.evidence_snapshots s on (s.record_id,s.snapshot_id)=(re.record_id,re.snapshot_id)
      join public.evidence_payloads p on p.payload_digest=s.payload_digest
  ), identities as (
    select kind,identity,max(size) size,bool_or(protected) protected from objects group by kind,identity
  )
  select coalesce(sum(size),0)::bigint, coalesce(sum(size) filter (where protected),0)::bigint,
    (select count(*) from trash where protected)::bigint from identities
$$;

create function record_platform_internal.record_trash_policy_candidates()
returns table(record_id text, trashed_at timestamptz, protected boolean, expiry_at timestamptz, gated boolean)
language sql stable security definer set search_path=pg_catalog as $$
  select r.record_id,r.trashed_at,
    exists(select 1 from record_platform_internal.s3_legacy_cutover_records l where l.record_id=r.record_id)
      or exists(select 1 from record_platform_internal.s3_legacy_upload_evidence l where l.record_id=r.record_id),
    greatest(r.trashed_at + s.retention_days * interval '1 day', r.trashed_at + interval '24 hours',
      case when r.trashed_at <= s.first_enabled_at then s.first_enabled_at + s.first_grace_days * interval '1 day' end),
    exists(select 1 from public.record_deletion_gates g where g.project_id='default' and g.record_id=r.record_id)
  from public.records r cross join record_platform_internal.record_trash_policy_settings s
  where s.singleton and r.project_id='default' and r.lifecycle='trashed'
$$;
revoke all on function record_platform_internal.record_trash_policy_usage(), record_platform_internal.record_trash_policy_candidates() from public;

create function public.record_trash_policy(command jsonb)
returns jsonb language plpgsql volatile security definer set search_path=pg_catalog as $$
declare
  s record_platform_internal.record_trash_policy_settings;
  usage record;
  actor text;
  op text := command->>'op';
  result jsonb;
  candidates jsonb;
  item record;
  pending bigint;
  now_at timestamptz := clock_timestamp();
begin
  perform record_platform_internal.record_deletion_issuer_admit();
  if jsonb_typeof(command) is distinct from 'object' then
    raise exception using errcode='22023',message='invalid trash policy command';
  end if;
  if op='bind' and not exists (
    select 1 from pg_catalog.pg_locks l where l.pid=pg_backend_pid() and l.locktype='advisory'
      and l.classid=1213154899::oid and l.objid=81::oid and l.objsubid=2 and l.mode='ExclusiveLock' and l.granted
  ) then
    raise exception using errcode='42501',message='trash policy decision fence required';
  end if;
  if op='update' then
    select u.user_id into actor from public.users u where u.user_id=command->>'actor_id' and u.role='admin' and u.is_supervisor and u.disabled_at is null for share;
    if actor is null then raise exception using errcode='42501',message='active supervisor required'; end if;
  elsif op in ('activate','select','bind') then
    select u.user_id into actor from public.users u where u.role='admin' and u.is_supervisor and u.disabled_at is null
      order by u.user_id collate "C" limit 1 for share;
    if actor is null then raise exception using errcode='42501',message='active supervisor required'; end if;
  end if;
  if op in ('update','activate','bind') then
    select * into strict s from record_platform_internal.record_trash_policy_settings where singleton for update;
  else
    select * into strict s from record_platform_internal.record_trash_policy_settings where singleton;
  end if;
  if op='update' then
    if (command->>'version')::bigint is distinct from s.version then return jsonb_build_object('conflict',true); end if;
    if (command->>'retention_days')::bigint not between 1 and 36500
      or (command->>'capacity_bytes')::bigint not between 1000000 and 1000000000000000
      or (command->>'capacity_bytes')::bigint % 1000000 <> 0 then
      raise exception using errcode='22023',message='invalid trash policy values';
    end if;
    update record_platform_internal.record_trash_policy_settings set version=version+1,
      retention_days=(command->>'retention_days')::bigint,capacity_bytes=(command->>'capacity_bytes')::bigint
      where singleton returning * into s;
  elsif op='activate' then
    if s.first_enabled_at is null then
      update record_platform_internal.record_trash_policy_settings set first_enabled_at=now_at,
        first_grace_days=retention_days,first_actor_id=actor where singleton returning * into s;
    end if;
  elsif op is null or op not in ('read','select','bind') then
    raise exception using errcode='22023',message='invalid trash policy operation';
  end if;
  select * into strict usage from record_platform_internal.record_trash_policy_usage();
  select count(*) into pending from record_platform_internal.record_trash_policy_bindings b
    join public.record_purge_operations o on o.operation_id=b.operation_id
    where o.operation_state not in ('online_purged','not_committed');
  if op in ('select','bind') then
    if s.first_enabled_at is null then raise exception using errcode='55000',message='trash policy not active'; end if;
    select coalesce(jsonb_agg(jsonb_build_object('record_id',c.record_id,'trashed_at',c.trashed_at,'reason','expiry')
      order by c.trashed_at,c.record_id collate "C"),'[]'::jsonb) into candidates
      from record_platform_internal.record_trash_policy_candidates() c
      where not c.protected and not c.gated and c.expiry_at <= now_at;
    if jsonb_array_length(candidates)=0 and pending=0 and usage.total_bytes-usage.protected_bytes > s.capacity_bytes then
      select c.* into item from record_platform_internal.record_trash_policy_candidates() c
        where not c.protected order by c.trashed_at,c.record_id collate "C" limit 1;
      if found and not item.gated and item.trashed_at + interval '24 hours' <= now_at
        and (item.trashed_at > s.first_enabled_at or s.first_enabled_at + s.first_grace_days * interval '1 day' <= now_at) then
        candidates := jsonb_build_array(jsonb_build_object('record_id',item.record_id,'trashed_at',item.trashed_at,'reason','capacity'));
      end if;
    end if;
    if op='select' then return jsonb_build_object('actor_id',actor,'version',s.version,'candidates',candidates); end if;
    if actor is distinct from command->>'actor_id' or s.version is distinct from (command->>'version')::bigint
      or not exists(select 1 from jsonb_array_elements(candidates) c where c->>'record_id'=command->>'record_id'
        and (c->>'trashed_at')::timestamptz=(command->>'trashed_at')::timestamptz and c->>'reason'=command->>'reason')
      or command->>'operation_id' !~ '^rpo_[a-z0-9]{1,64}$' then
      raise exception using errcode='40001',message='trash policy candidate changed';
    end if;
    insert into record_platform_internal.record_trash_policy_bindings values
      (command->>'operation_id',command->>'record_id',actor,s.version,(command->>'trashed_at')::timestamptz,command->>'reason',pg_current_xact_id());
    return jsonb_build_object('bound',true);
  end if;
  result := jsonb_build_object('version',s.version,'retention_days',s.retention_days,'capacity_bytes',s.capacity_bytes,
    'status',case when s.first_enabled_at is null then 'disabled' else 'active' end,
    'first_enabled_at',s.first_enabled_at,'managed_bytes',usage.total_bytes-usage.protected_bytes,
    'protected_bytes',usage.protected_bytes,'total_bytes',usage.total_bytes,'protected_count',usage.protected_count,
    'pending_count',pending,'physical_released_bytes',
    (select case
      when not exists (select 1 from record_platform_internal.record_trash_policy_bindings)
        or exists (select 1 from record_platform_internal.record_trash_policy_bindings b
          left join public.record_purge_operations o on o.operation_id=b.operation_id
          where o.operation_state is distinct from 'online_purged' or o.receipt_digest is null)
        or exists (select 1 from public.blob_gc_deletions g
          join record_platform_internal.record_trash_policy_bindings b on b.operation_id=g.operation_id
          -- A retry may observe absence after an unlink whose receipt was lost.
          where g.deletion_state<>'completed' or g.receipt_digest is null or g.physical_delete_result='already_absent')
        or exists (select 1 from record_platform_internal.s3_purge_targets t
          join record_platform_internal.record_trash_policy_bindings b on b.operation_id=t.operation_id
          where t.state<>'completed' or t.receipt_digest is null or t.outcome='already_absent')
        or count(*) filter (where released.size_bytes is null)>0 then null
      else coalesce(sum(released.size_bytes),0)::bigint end
      from (
        select g.blob_key,g.object_version,max(g.size_bytes) as size_bytes
        from public.blob_gc_deletions g join record_platform_internal.record_trash_policy_bindings b on b.operation_id=g.operation_id
        where g.deletion_state='completed' and g.physical_delete_result='deleted' and g.receipt_digest is not null
        group by g.blob_key,g.object_version
        union all
        select t.blob_key,t.object_version,max(t.size_bytes)
        from record_platform_internal.s3_purge_targets t join record_platform_internal.record_trash_policy_bindings b on b.operation_id=t.operation_id
        where t.state='completed' and t.outcome='deleted' and t.receipt_digest is not null
        group by t.blob_key,t.object_version
      ) released),
    'next_expiry_at',
    case when s.first_enabled_at is not null then (select min(c.expiry_at) from record_platform_internal.record_trash_policy_candidates() c where not c.protected and not c.gated) end);
  if command ? 'record_id' then
    select c.* into item from record_platform_internal.record_trash_policy_candidates() c where c.record_id=command->>'record_id';
    if found then result := result || jsonb_build_object('record',jsonb_build_object('trashed_at',item.trashed_at,
      'protected',item.protected,'expected_expiry_at',case when s.first_enabled_at is not null and not item.protected then item.expiry_at end)); end if;
  end if;
  return result;
end $$;
revoke all on function public.record_trash_policy(jsonb) from public;

-- Derive the policy endpoint from the already-installed C87 issuer so its lock,
-- snapshot, admission and replay behavior stays identical to manual issuance.
do $migration$
declare definition text; anchor text; replacement text;
begin
  definition:=pg_get_functiondef('public.record_deletion_issue(bytea)'::regprocedure);
  anchor:='CREATE OR REPLACE FUNCTION public.record_deletion_issue(';
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then raise exception 'policy issuer name mismatch'; end if;
  definition:=replace(definition,anchor,'CREATE OR REPLACE FUNCTION public.record_deletion_policy_issue(');
  anchor:='''operation_id'', ''owner_id'', ''confirmed''';
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then raise exception 'policy issuer command mismatch'; end if;
  definition:=replace(definition,anchor,'''operation_id'', ''owner_id''');
  anchor:='  perform 1 from public.users u';
  replacement:='  if not exists (select 1 from record_platform_internal.record_trash_policy_bindings b where b.operation_id=command->>''operation_id'' and b.record_id=command->>''record_id'' and b.actor_id=command->>''actor_id'' and (b.transaction_id=pg_current_xact_id() or exists (select 1 from public.record_purge_operations o where o.operation_id=b.operation_id and o.actor_id=b.actor_id and o.reason_code=''retention_replay''))) then raise exception using errcode=''42501'',message=''policy binding required''; end if;'||E'\n'||anchor;
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then raise exception 'policy issuer binding mismatch'; end if;
  definition:=replace(definition,anchor,replacement);
  anchor:='preview.deployment_id, preview.actor_id, ''user_confirmed'', 2';
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then raise exception 'policy issuer reason mismatch'; end if;
  definition:=replace(definition,anchor,'preview.deployment_id, preview.actor_id, ''retention_replay'', 2');
  execute definition;
  -- A manual replay may not claim a previously bound policy operation.
  definition:=pg_get_functiondef('public.record_deletion_issue(bytea)'::regprocedure);
  anchor:='  if preview.operation_id is not null then';
  replacement:='  if preview.operation_id is not null and exists (select 1 from record_platform_internal.record_trash_policy_bindings b where b.operation_id=preview.operation_id) then raise exception using errcode=''42501'',message=''policy operation requires policy issuer''; end if;'||E'\n'||anchor;
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then raise exception 'manual issuer replay mismatch'; end if;
  execute replace(definition,anchor,replacement);
end $migration$;
revoke all on function public.record_deletion_policy_issue(bytea) from public;

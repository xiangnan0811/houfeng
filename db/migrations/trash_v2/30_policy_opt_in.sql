-- C89 keeps C88's policy and bindings intact and starts automatic deletion off.
create table record_platform_internal.record_trash_automation (
  singleton boolean primary key default true check (singleton),
  enabled boolean not null default false,
  enabled_at timestamptz,
  actor_id text,
  check ((enabled_at is null) = (actor_id is null)),
  check (not enabled or enabled_at is not null)
);
insert into record_platform_internal.record_trash_automation(singleton) values (true);

-- A row describes only one trash cycle; obsolete cycles are pruned on opt-in.
create table record_platform_internal.record_trash_grace (
  record_id text primary key,
  trashed_at timestamptz not null,
  grace_until timestamptz not null
);
revoke all on record_platform_internal.record_trash_automation, record_platform_internal.record_trash_grace from public;

create or replace function record_platform_internal.record_trash_policy_candidates()
returns table(record_id text, trashed_at timestamptz, protected boolean, expiry_at timestamptz, gated boolean)
language sql stable security definer set search_path=pg_catalog as $$
  select r.record_id,r.trashed_at,
    exists(select 1 from record_platform_internal.s3_legacy_cutover_records l where l.record_id=r.record_id)
      or exists(select 1 from record_platform_internal.s3_legacy_upload_evidence l where l.record_id=r.record_id),
    greatest(r.trashed_at + s.retention_days * interval '1 day', r.trashed_at + interval '24 hours',
      case when r.trashed_at <= s.first_enabled_at then s.first_enabled_at + s.first_grace_days * interval '1 day' end,
      g.grace_until),
    exists(select 1 from public.record_deletion_gates g where g.project_id='default' and g.record_id=r.record_id)
  from public.records r cross join record_platform_internal.record_trash_policy_settings s
  left join record_platform_internal.record_trash_grace g on g.record_id=r.record_id and g.trashed_at=r.trashed_at
  where s.singleton and r.project_id='default' and r.lifecycle='trashed'
$$;

-- Return the identities once per owner. Global accounting groups these exact
-- identities across owners, while per-record logical size groups within one owner.
create function record_platform_internal.record_trash_policy_objects()
returns table(record_id text, kind text, identity text, size bigint)
language sql stable security definer set search_path=pg_catalog as $$
  select distinct x.record_id,x.kind,x.identity,x.size from (
    select r.record_id,'body'::text kind,v.revision_id identity,octet_length(convert_to(v.body_markdown,'UTF8'))::bigint size
      from public.records r join public.record_revisions v on v.record_id=r.record_id
      where r.project_id='default' and r.lifecycle='trashed'
    union all
    select r.record_id,'blob',b.blob_key || chr(1) || b.object_version,b.size_bytes
      from public.records r join public.record_revision_attachments ra on ra.record_id=r.record_id
      join public.record_attachments a on (a.record_id,a.attachment_id)=(ra.record_id,ra.attachment_id)
      join public.blob_objects b on (b.blob_key,b.object_version)=(a.blob_key,a.blob_object_version)
      where r.project_id='default' and r.lifecycle='trashed'
    union all
    select r.record_id,'blob',b.blob_key || chr(1) || b.object_version,b.size_bytes
      from public.records r join public.record_revision_attachments ra on ra.record_id=r.record_id
      join public.record_attachments a on (a.record_id,a.attachment_id)=(ra.record_id,ra.attachment_id)
      join public.blob_objects b on (b.blob_key,b.object_version)=(a.preview_blob_key,a.preview_blob_object_version)
      where r.project_id='default' and r.lifecycle='trashed'
    union all
    select r.record_id,'evidence',encode(p.payload_digest,'hex'),p.canonical_size_bytes
      from public.records r join public.record_revision_evidence re on re.record_id=r.record_id
      join public.evidence_snapshots s on (s.record_id,s.snapshot_id)=(re.record_id,re.snapshot_id)
      join public.evidence_payloads p on p.payload_digest=s.payload_digest
      where r.project_id='default' and r.lifecycle='trashed'
  ) x
$$;

-- Suggested review begins with overdue records and adds an oldest-first prefix.
-- An identity is released only when all its owners are selected; protected or
-- already gated owners cannot contribute a managed reduction.
create function record_platform_internal.record_trash_policy_items()
returns table(record_id text, trashed_at timestamptz, logical_bytes bigint, protected boolean,
  overdue boolean, grace_until timestamptz, earliest_cleanup_at timestamptz, suggested boolean, gated boolean, expiry_at timestamptz,
  aggregate_cleanup_at timestamptz)
language sql stable security definer set search_path=pg_catalog as $$
  with c as materialized (
    select p.*, p.trashed_at + s.retention_days * interval '1 day' <= statement_timestamp() as overdue,
      greatest(p.trashed_at + interval '24 hours',g.grace_until,
        case when p.trashed_at <= s.first_enabled_at then s.first_enabled_at + s.first_grace_days * interval '1 day' end) as minimum_until,
      greatest(g.grace_until,case when p.trashed_at <= s.first_enabled_at then s.first_enabled_at + s.first_grace_days * interval '1 day' end) as grace_until
    from record_platform_internal.record_trash_policy_candidates() p
    cross join record_platform_internal.record_trash_policy_settings s
    left join record_platform_internal.record_trash_grace g on g.record_id=p.record_id and g.trashed_at=p.trashed_at
    where s.singleton
  ), objects as materialized (
    select o.record_id,o.kind,o.identity,max(o.size) size from record_platform_internal.record_trash_policy_objects() o
    group by o.record_id,o.kind,o.identity
  ), totals as (
    select o.record_id,sum(o.size)::bigint logical_bytes from objects o group by o.record_id
  ), ranked as (
    select c.record_id,row_number() over(order by c.trashed_at,c.record_id collate "C") n
    from c where not c.protected and not c.gated and not c.overdue
  ), identities as (
    select o.kind,o.identity,max(o.size) size,bool_or(c.protected) protected,
      bool_or(c.gated) gated,max(r.n) last_rank
    from objects o join c on c.record_id=o.record_id left join ranked r on r.record_id=o.record_id
    group by o.kind,o.identity
  ), amounts as (
    select greatest(coalesce(sum(size) filter (where not protected),0)-(select capacity_bytes from record_platform_internal.record_trash_policy_settings where singleton),0)::bigint excess,
      coalesce(sum(size) filter (where not protected and not gated and last_rank is null),0)::bigint overdue_release
    from identities
  ), marginal as (
    select last_rank, sum(size)::bigint bytes from identities where not protected and not gated and last_rank is not null group by last_rank
  ), prefix as (
    select r.record_id,r.n,coalesce(sum(coalesce(m.bytes,0)) over(order by r.n rows between unbounded preceding and 1 preceding),0) prior_release
    from ranked r left join marginal m on m.last_rank=r.n
  ), capacity_head as (
    -- The issuer considers only the oldest unprotected record for capacity;
    -- even a gated head blocks later records until the next decision.
    select c.record_id from c where not c.protected
    order by c.trashed_at,c.record_id collate "C" limit 1
  )
  select c.record_id,c.trashed_at,coalesce(totals.logical_bytes,0)::bigint,
    c.protected,c.overdue,c.grace_until,
    case when a.enabled and not c.protected and not c.gated then
      case when amounts.excess=0 then c.expiry_at
        when c.record_id=(select record_id from capacity_head) then least(c.expiry_at,c.minimum_until)
        -- Later records may still exceed capacity once earlier records clear.
        -- Shared identities and pending work make that time uncertain.
        else null end end,
    not c.protected and not c.gated and (c.overdue or coalesce(prefix.prior_release < greatest(amounts.excess-amounts.overdue_release,0),false)),
    c.gated,c.expiry_at,
    case when a.enabled and not c.protected and not c.gated then
      case when amounts.excess>0 and c.record_id=(select record_id from capacity_head)
        then least(c.expiry_at,c.minimum_until) else c.expiry_at end end
  from c cross join record_platform_internal.record_trash_automation a cross join amounts
  left join totals on totals.record_id=c.record_id
  left join prefix on prefix.record_id=c.record_id where a.singleton
$$;
revoke all on function record_platform_internal.record_trash_policy_objects(), record_platform_internal.record_trash_policy_items() from public;

create or replace function public.record_trash_policy(command jsonb)
returns jsonb language plpgsql volatile security definer set search_path=pg_catalog as $$
declare
  s record_platform_internal.record_trash_policy_settings;
  a record_platform_internal.record_trash_automation;
  usage record;
  summary record;
  actor text;
  op text := command->>'op';
  result jsonb;
  candidates jsonb;
  item record;
  pending bigint;
  now_at timestamptz;
  boundary boolean;
begin
  perform record_platform_internal.record_deletion_issuer_admit();
  if jsonb_typeof(command) is distinct from 'object' then
    raise exception using errcode='22023',message='invalid trash policy command';
  end if;
  if op in ('bind','toggle') and not exists (
    select 1 from pg_catalog.pg_locks l where l.pid=pg_backend_pid() and l.locktype='advisory'
      and l.classid=1213154899::oid and l.objid=81::oid and l.objsubid=2 and l.mode='ExclusiveLock' and l.granted
  ) then
    raise exception using errcode='42501',message='trash policy decision fence required';
  end if;
  if op in ('update','toggle','items') then
    select u.user_id into actor from public.users u where u.user_id=command->>'actor_id' and u.role='admin' and u.is_supervisor and u.disabled_at is null for share;
    if actor is null then raise exception using errcode='42501',message='active supervisor required'; end if;
  elsif op in ('select','bind') then
    select u.user_id into actor from public.users u where u.role='admin' and u.is_supervisor and u.disabled_at is null
      order by u.user_id collate "C" limit 1 for share;
    if actor is null then raise exception using errcode='42501',message='active supervisor required'; end if;
  end if;
  if op in ('update','toggle','bind') then
    select * into strict s from record_platform_internal.record_trash_policy_settings where singleton for update;
  else
    select * into strict s from record_platform_internal.record_trash_policy_settings where singleton;
  end if;
  select * into strict a from record_platform_internal.record_trash_automation where singleton;
  now_at := clock_timestamp();
  if op='enabled' then return jsonb_build_object('enabled',a.enabled); end if;
  if op='protected' then
    return jsonb_build_object('protected',exists(select 1 from record_platform_internal.s3_legacy_cutover_records l where l.record_id=command->>'record_id')
      or exists(select 1 from record_platform_internal.s3_legacy_upload_evidence l where l.record_id=command->>'record_id'));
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
  elsif op='toggle' then
    if jsonb_typeof(command->'enabled') is distinct from 'boolean' or jsonb_typeof(command->'acknowledged') is distinct from 'boolean' then
      raise exception using errcode='22023',message='invalid trash policy toggle';
    end if;
    if (command->>'version')::bigint is distinct from s.version then return jsonb_build_object('conflict',true); end if;
    if command ? 'same_state_only' and jsonb_typeof(command->'same_state_only') is distinct from 'boolean' then
      raise exception using errcode='22023',message='invalid trash policy toggle';
    end if;
    if coalesce((command->>'same_state_only')::boolean,false) and a.enabled is distinct from (command->>'enabled')::boolean then
      return jsonb_build_object('readiness_required',true);
    end if;
    if a.enabled is distinct from (command->>'enabled')::boolean then
      if (command->>'enabled')::boolean then
        select * into strict usage from record_platform_internal.record_trash_policy_usage();
        select exists(select 1 from record_platform_internal.record_trash_policy_candidates() c
          where not c.protected and not c.gated and c.trashed_at+s.retention_days*interval '1 day' <= now_at)
          or usage.total_bytes-usage.protected_bytes>s.capacity_bytes into boundary;
        if boundary and not (command->>'acknowledged')::boolean then return jsonb_build_object('conflict',true); end if;
        delete from record_platform_internal.record_trash_grace g where not exists (
          select 1 from public.records r where r.project_id='default' and r.lifecycle='trashed' and r.record_id=g.record_id and r.trashed_at=g.trashed_at);
        insert into record_platform_internal.record_trash_grace(record_id,trashed_at,grace_until)
          select r.record_id,r.trashed_at,now_at+s.retention_days*interval '1 day'
          from public.records r where r.project_id='default' and r.lifecycle='trashed'
          on conflict (record_id) do update set trashed_at=excluded.trashed_at,
            grace_until=case when record_platform_internal.record_trash_grace.trashed_at=excluded.trashed_at
              then greatest(record_platform_internal.record_trash_grace.grace_until,excluded.grace_until) else excluded.grace_until end;
        update record_platform_internal.record_trash_automation set enabled=true,enabled_at=now_at,actor_id=actor where singleton returning * into a;
        update record_platform_internal.record_trash_policy_settings set version=version+1,
          first_enabled_at=coalesce(first_enabled_at,now_at),first_grace_days=coalesce(first_grace_days,retention_days),
          first_actor_id=coalesce(first_actor_id,actor) where singleton returning * into s;
      else
        update record_platform_internal.record_trash_automation set enabled=false where singleton returning * into a;
        update record_platform_internal.record_trash_policy_settings set version=version+1 where singleton returning * into s;
      end if;
    end if;
  elsif op is null or op not in ('read','select','bind','items') then
    raise exception using errcode='22023',message='invalid trash policy operation';
  end if;
  if op='items' then
    return jsonb_build_object('items',coalesce((select jsonb_agg(jsonb_build_object('record_id',i.record_id,'trashed_at',i.trashed_at,
      'lock_version',r.lock_version,'logical_bytes',i.logical_bytes,'protected',i.protected,'overdue',i.overdue,'grace_until',i.grace_until,
      'earliest_cleanup_at',i.earliest_cleanup_at,'suggested',i.suggested) order by i.trashed_at,i.record_id collate "C")
      from record_platform_internal.record_trash_policy_items() i join public.records r on r.record_id=i.record_id and r.project_id='default'),'[]'::jsonb));
  end if;
  select * into strict usage from record_platform_internal.record_trash_policy_usage();
  select count(*) into pending from record_platform_internal.record_trash_policy_bindings b
    join public.record_purge_operations o on o.operation_id=b.operation_id
    where o.operation_state not in ('online_purged','not_committed');
  if op in ('select','bind') then
    if not a.enabled then raise exception using errcode='55000',message='trash policy not active'; end if;
    select coalesce(jsonb_agg(jsonb_build_object('record_id',c.record_id,'trashed_at',c.trashed_at,'reason','expiry')
      order by c.trashed_at,c.record_id collate "C"),'[]'::jsonb) into candidates
      from record_platform_internal.record_trash_policy_candidates() c
      where not c.protected and not c.gated and c.expiry_at <= now_at;
    if jsonb_array_length(candidates)=0 and pending=0 and usage.total_bytes-usage.protected_bytes > s.capacity_bytes then
      select c.* into item from record_platform_internal.record_trash_policy_candidates() c
        where not c.protected order by c.trashed_at,c.record_id collate "C" limit 1;
      if found and not item.gated and item.trashed_at + interval '24 hours' <= now_at
        and not exists(select 1 from record_platform_internal.record_trash_grace g where g.record_id=item.record_id and g.trashed_at=item.trashed_at and g.grace_until>now_at)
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
  select count(*) filter (where not i.protected and not i.gated and i.overdue) overdue_count,
    count(*) filter (where not i.protected and not i.gated and i.grace_until>now_at) grace_count,
    count(*) filter (where not i.protected and not i.gated and i.grace_until>now_at
      and (i.overdue or (usage.total_bytes-usage.protected_bytes>s.capacity_bytes and i.suggested))) attention_count,
    min(i.aggregate_cleanup_at) filter (where not i.protected and not i.gated) earliest_cleanup_at,
    -- Under pressure a known attention date identifies the capacity head.
    -- Later rows cannot precede it except through independent expiry.
    case when count(i.earliest_cleanup_at) filter (where not i.protected and not i.gated and i.grace_until>now_at
      and (i.overdue or (usage.total_bytes-usage.protected_bytes>s.capacity_bytes and i.suggested)))>0
    then min(i.aggregate_cleanup_at) filter (where not i.protected and not i.gated and i.grace_until>now_at
      and (i.overdue or (usage.total_bytes-usage.protected_bytes>s.capacity_bytes and i.suggested))) end attention_cleanup_at
    into summary from record_platform_internal.record_trash_policy_items() i;
  result := jsonb_build_object('version',s.version,'retention_days',s.retention_days,'capacity_bytes',s.capacity_bytes,
    'status',case when a.enabled then 'active' else 'disabled' end,'enabled',a.enabled,'enabled_at',a.enabled_at,'observed_at',now_at,
    'first_enabled_at',s.first_enabled_at,'managed_bytes',usage.total_bytes-usage.protected_bytes,
    'protected_bytes',usage.protected_bytes,'total_bytes',usage.total_bytes,'protected_count',usage.protected_count,
    'total_count',(select count(*) from record_platform_internal.record_trash_policy_candidates()),
    'overdue_count',summary.overdue_count,
    'over_capacity_bytes',greatest(usage.total_bytes-usage.protected_bytes-s.capacity_bytes,0),
    'grace_count',summary.grace_count,
    'attention_count',summary.attention_count,
    'earliest_cleanup_at',case when a.enabled then summary.earliest_cleanup_at end,
    'attention_cleanup_at',case when a.enabled then summary.attention_cleanup_at end,
    'pending_count',pending,'physical_released_bytes',
    (select case
      when not exists (select 1 from record_platform_internal.record_trash_policy_bindings)
        or exists (select 1 from record_platform_internal.record_trash_policy_bindings b
          left join public.record_purge_operations o on o.operation_id=b.operation_id
          where o.operation_state is distinct from 'online_purged' or o.receipt_digest is null)
        or exists (select 1 from public.blob_gc_deletions g
          join record_platform_internal.record_trash_policy_bindings b on b.operation_id=g.operation_id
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
    'next_expiry_at',case when a.enabled then (select min(c.expiry_at) from record_platform_internal.record_trash_policy_candidates() c where not c.protected and not c.gated) end);
  if command ? 'record_id' then
    select i.* into item from record_platform_internal.record_trash_policy_items() i where i.record_id=command->>'record_id';
    if found then result := result || jsonb_build_object('record',jsonb_build_object('trashed_at',item.trashed_at,
      'protected',item.protected,'expected_expiry_at',case when a.enabled and not item.protected and item.earliest_cleanup_at is not null then item.expiry_at end,
      'grace_until',item.grace_until,'overdue',item.overdue,'earliest_cleanup_at',item.earliest_cleanup_at)); end if;
  end if;
  return result;
end $$;
revoke all on function public.record_trash_policy(jsonb) from public;

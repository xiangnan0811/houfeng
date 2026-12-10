-- C85 ordinary local restore: historical evidence only. No new dispatch,
-- mutation, role grant, trigger, or operator action is introduced here.
-- The original C83 callers of local_blob_restore_matches remain ordinary-only.

-- Verify an immutable completed V2 task and its original linked inventory.
-- Unlike record_portability_v1_local_task_proof, this accepts retained tasks
-- and C83-proven cross-incarnation unsealed links, without reading live refs.
create function record_platform_internal.c85_local_completed_task_proof(g public.blob_gc_deletions)
returns boolean language plpgsql volatile strict security definer set search_path=pg_catalog as $$
declare anchor public.local_blob_key_anchors; raw json; command jsonb; inventory bytea;
begin
  if g.local_contract_version<>2 or g.backend_kind is distinct from 'local'
    or g.deletion_state is distinct from 'completed' or g.completed_at is null or not isfinite(g.completed_at)
    or g.retry_at is not null or not g.final_identity_bound or g.final_was_present is null
    or g.physical_delete_result is null or g.physical_delete_result not in ('deleted','already_absent','retained_referenced')
    or (g.physical_delete_result='deleted' and not g.final_was_present)
    or g.owner_id is null or g.owner_generation is null or g.owner_generation<1
    or g.lease_expires_at is null or g.cleanup_dispatch_id is null or g.completion_command is null
    or g.inventory_digest is null or g.receipt_digest is distinct from
      record_platform_internal.digest(convert_to('HOUFENG-LOCAL-GC-V2','UTF8')||g.completion_command,'sha256') then return false; end if;
  select a.* into anchor from public.local_blob_key_anchors a
    where (a.namespace_id,a.incarnation_id,a.canonical_key)=(g.namespace_id,g.incarnation_id,g.blob_key);
  if not found or (g.final_was_present and (g.final_device is distinct from anchor.filesystem_device
      or g.final_inode is null or g.final_inode<=0 or g.object_version is null or g.size_bytes is null or g.size_bytes<=0))
    or (not g.final_was_present and (g.final_device is not null or g.final_inode is not null
      or g.object_version is not null or g.size_bytes is not null)) then return false; end if;
  if exists(select 1 from public.local_blob_gc_obligations l join public.record_write_obligations w using(obligation_id)
      where l.deletion_id=g.deletion_id and (
        (w.namespace_id,w.canonical_key) is distinct from (g.namespace_id,g.blob_key)
        or w.temporary_key is distinct from 'sha256/.blob-tmp-'||w.obligation_id
        -- Ordinary cleanup may seal an operation-free restored obligation.
        -- An operation-bound owner from the source is only evidence, unsealed.
        or (w.incarnation_id is distinct from g.incarnation_id and (
          g.purge_mode is distinct from 'ordinary' or g.operation_id is not null
          or (l.seal_obligation and w.operation_id is not null) or not exists(
          select 1 from public.local_blob_restore_provenance p where p.namespace_id=g.namespace_id
            and p.incarnation_id=g.incarnation_id and p.obligation_id=w.obligation_id
            and (p.source_incarnation_id,p.canonical_key,p.object_version)
              is not distinct from (w.incarnation_id,w.canonical_key,w.object_version))))
        or (l.seal_obligation and (w.cleanup_completed_at is null
          or (w.cleanup_outcome,w.cleanup_receipt) is distinct from (g.physical_delete_result,g.receipt_digest)
          or (g.physical_delete_result='retained_referenced' and w.quota_settled_at is not null)
          or (g.physical_delete_result in ('deleted','already_absent') and w.quota_settled_at is null))))) then return false; end if;
  select sha256(convert_to('{"Namespace":'||to_json(g.namespace_id::text)::text||',"Incarnation":'||to_json(g.incarnation_id::text)::text
    ||',"Key":'||to_json(g.blob_key)::text||',"Targets":['||coalesce(string_agg(
      '{"ID":'||to_json(w.obligation_id)::text||',"Temporary":'||to_json(w.temporary_key)::text||'}',','
      order by w.obligation_id collate "C"),'')||']}', 'UTF8')) into inventory
    from public.local_blob_gc_obligations l join public.record_write_obligations w using(obligation_id)
    where l.deletion_id=g.deletion_id;
  if inventory is distinct from g.inventory_digest then return false; end if;
  raw:=convert_from(g.completion_command,'UTF8')::json;
  if json_typeof(raw) is distinct from 'object' or
    (select count(*) from json_each(raw))<>(select count(distinct x.key) from json_each(raw) x) then return false; end if;
  command:=record_platform_internal.local_blob_command(g.completion_command,array['deletion_id','namespace_id','incarnation_id',
    'cleanup_owner_id','cleanup_generation','cleanup_expires_at','cleanup_dispatch_id','operation_id','operation_owner_id',
    'operation_generation','operation_expires_at','outcome','inventory_digest']);
  if (g.operation_id is null and (command->>'operation_owner_id' is not null or command->>'operation_generation' is not null
      or command->>'operation_expires_at' is not null))
    or (g.operation_id is not null and (command->>'operation_owner_id' is null
      or command->>'operation_owner_id' !~ '^[a-z0-9_-]{1,128}$'
      or command->>'operation_generation' is null or (command->>'operation_generation')::bigint<1
      or command->>'operation_expires_at' is null or not isfinite((command->>'operation_expires_at')::timestamptz))) then return false; end if;
  return (command->>'deletion_id',command->>'namespace_id',command->>'incarnation_id',command->>'operation_id',
    command->>'cleanup_owner_id',(command->>'cleanup_generation')::bigint,(command->>'cleanup_expires_at')::timestamptz,
    (command->>'cleanup_dispatch_id')::uuid,command->>'outcome',command->>'inventory_digest') is not distinct from
    (g.deletion_id,g.namespace_id::text,g.incarnation_id::text,g.operation_id,g.owner_id,g.owner_generation,
      g.lease_expires_at,g.cleanup_dispatch_id,g.physical_delete_result,encode(g.inventory_digest,'hex'));
exception when data_exception then return false;
end $$;
revoke all on function record_platform_internal.c85_local_completed_task_proof(public.blob_gc_deletions) from public;

-- Only the physical materializer itself can authorize the C83 matcher. The
-- terminal operation and its exact retained task are historical facts; this
-- predicate deliberately does not depend on live references or blob_objects.
create function record_platform_internal.c85_retained_local_owner(id text)
returns boolean language sql volatile security definer set search_path=pg_catalog as $$
  select exists(select 1 from public.record_write_obligations w
    join public.record_purge_operations op on op.operation_id=w.operation_id
    join public.local_blob_gc_obligations l on l.obligation_id=w.obligation_id and l.seal_obligation
    join public.blob_gc_deletions g on g.deletion_id=l.deletion_id
    where w.obligation_id=id and w.backend_kind='local' and w.outcome='materialized'
      and w.dispatched_at is not null and w.returned_at is not null and w.handed_off_at is not null
      and w.object_version='local-v2-'||w.obligation_id
      and w.cleanup_outcome='retained_referenced' and w.cleanup_completed_at is not null
      and w.quota_settled_at is null and w.cleanup_receipt is not null
      and op.deletion_contract_version=2 and op.operation_state='online_purged' and op.completed_at is not null
      and g.operation_id=op.operation_id and g.purge_mode='permanent'
      and (g.namespace_id,g.incarnation_id,g.blob_key,g.sha256_digest,g.size_bytes,g.object_version)
        is not distinct from (w.namespace_id,w.incarnation_id,w.canonical_key,w.sha256_digest,w.size_bytes,w.object_version)
      and g.final_was_present and g.physical_delete_result='retained_referenced'
      and g.receipt_digest=w.cleanup_receipt
      and record_platform_internal.c85_local_completed_task_proof(g))
$$;
revoke all on function record_platform_internal.c85_retained_local_owner(text) from public;

create or replace function record_platform_internal.local_blob_restore_matches(uuid,uuid,text)
returns boolean language sql stable security definer set search_path=pg_catalog as $$
  select exists (select 1 from public.local_blob_restore_provenance p
    join public.record_write_obligations o on o.obligation_id=p.obligation_id
    where p.namespace_id=$1 and p.incarnation_id=$2 and p.obligation_id=$3
      and (o.namespace_id,o.incarnation_id,o.canonical_key,o.object_version)
        is not distinct from (p.namespace_id,p.source_incarnation_id,p.canonical_key,p.object_version)
      and o.dispatched_at is not null and o.returned_at is not null
      and (o.operation_id is null or record_platform_internal.c85_retained_local_owner(o.obligation_id))
      and p.object_version ~ '^local-v2-rwo_[0-9a-f]{32}$')
$$;
revoke all on function record_platform_internal.local_blob_restore_matches(uuid,uuid,text) from public;

-- A deduplicated sealed write resolves the materializer through the *same*
-- original retained task. The successor must carry the exact owner unsealed,
-- target the verified restore, bind the original version, and have a valid
-- completion and inventory. Current references are intentionally irrelevant.
create function record_platform_internal.c85_retained_local_successor(id text)
returns boolean language sql volatile security definer set search_path=pg_catalog as $$
  select exists(select 1 from public.record_write_obligations w
    join public.local_blob_gc_obligations wl on wl.obligation_id=w.obligation_id and wl.seal_obligation
    join public.blob_gc_deletions old_gc on old_gc.deletion_id=wl.deletion_id
    join public.local_blob_gc_obligations ol on ol.deletion_id=old_gc.deletion_id and ol.seal_obligation
    join public.record_write_obligations owner on owner.obligation_id=ol.obligation_id
    join public.local_blob_restore_provenance p on p.obligation_id=owner.obligation_id
    join public.local_blob_gc_obligations sl on sl.obligation_id=owner.obligation_id and not sl.seal_obligation
    join public.blob_gc_deletions successor on successor.deletion_id=sl.deletion_id
    where w.obligation_id=id and w.backend_kind='local' and w.cleanup_outcome='retained_referenced'
      and w.cleanup_completed_at is not null and w.quota_settled_at is null
      and (w.namespace_id,w.incarnation_id,w.canonical_key,w.sha256_digest,w.size_bytes,w.cleanup_receipt)
        is not distinct from (old_gc.namespace_id,old_gc.incarnation_id,old_gc.blob_key,old_gc.sha256_digest,old_gc.size_bytes,old_gc.receipt_digest)
      and old_gc.physical_delete_result='retained_referenced'
      and record_platform_internal.c85_retained_local_owner(owner.obligation_id)
      and (owner.namespace_id,owner.incarnation_id,owner.canonical_key,owner.sha256_digest,owner.size_bytes,owner.object_version,owner.cleanup_receipt)
        is not distinct from (old_gc.namespace_id,old_gc.incarnation_id,old_gc.blob_key,old_gc.sha256_digest,old_gc.size_bytes,old_gc.object_version,old_gc.receipt_digest)
      and (p.namespace_id,p.source_incarnation_id,p.canonical_key,p.object_version)
        is not distinct from (owner.namespace_id,owner.incarnation_id,owner.canonical_key,owner.object_version)
      and (successor.namespace_id,successor.incarnation_id,successor.blob_key,successor.sha256_digest,successor.size_bytes,successor.object_version)
        is not distinct from (p.namespace_id,p.incarnation_id,owner.canonical_key,owner.sha256_digest,owner.size_bytes,owner.object_version)
      and successor.deletion_id<>old_gc.deletion_id and successor.purge_mode='ordinary' and successor.operation_id is null
      and successor.final_was_present and successor.physical_delete_result in ('deleted','already_absent')
      and successor.completed_at>=old_gc.completed_at
      and record_platform_internal.c85_local_completed_task_proof(successor))
$$;
revoke all on function record_platform_internal.c85_retained_local_successor(text) from public;

-- Keep both the pre-existing outer blob_objects/reference guard and every
-- original completion branch. Add only the exact successor as another witness
-- in the already-absent retained branch.
do $migration$
declare definition text; changed text;
begin
  definition:=pg_get_functiondef('record_platform_internal.record_deletion_completed_obligation_v2(text)'::regprocedure);
  changed:=replace(definition,
    'and exists(select 1 from public.blob_gc_deletions gc where gc.namespace_id=w.namespace_id and gc.incarnation_id=w.incarnation_id',
    'and (exists(select 1 from public.blob_gc_deletions gc where gc.namespace_id=w.namespace_id and gc.incarnation_id=w.incarnation_id');
  if changed=definition then raise exception 'C85 completed obligation successor start anchor missing'; end if;
  definition:=changed;
  changed:=replace(definition,
    'and (convert_from(gc.completion_command,''UTF8'')::jsonb)->>''outcome''=gc.physical_delete_result))))',
    'and (convert_from(gc.completion_command,''UTF8'')::jsonb)->>''outcome''=gc.physical_delete_result) or record_platform_internal.c85_retained_local_successor(w.obligation_id)))))');
  if changed=definition then raise exception 'C85 completed obligation successor end anchor missing'; end if;
  execute changed;
end
$migration$;

-- Preserve the original signed transition while carrying its exact C84 edge.
create table record_platform_internal.compose_membership_c85_binding (
  singleton boolean primary key default true check (singleton),
  original_manifest bytea not null check (octet_length(original_manifest)=32),
  original_migrations bytea not null check (octet_length(original_migrations)=32),
  predecessor_manifest bytea not null check (octet_length(predecessor_manifest)=32),
  predecessor_migrations bytea not null check (octet_length(predecessor_migrations)=32),
  current_manifest bytea not null check (octet_length(current_manifest)=32),
  current_migrations bytea not null check (octet_length(current_migrations)=32)
);
create trigger compose_membership_c85_binding_immutable
  before update or delete or truncate on record_platform_internal.compose_membership_c85_binding
  for each statement execute function record_platform_internal.reject_immutable_mutation();
revoke all on record_platform_internal.compose_membership_c85_binding from public;

create or replace function record_platform_internal.compose_membership_matches_manifest(
  original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)
returns boolean language sql security definer set search_path=pg_catalog as $$
  select coalesce(($1=$3 and $2=$4) or exists (
    select 1 from record_platform_internal.compose_membership_c82_binding b
    where b.singleton and b.original_manifest=$1 and b.original_migrations=$2
      and b.current_manifest=$3 and b.current_migrations=$4
  ) or exists (
    select 1 from record_platform_internal.compose_membership_c83_binding b
    where b.singleton and b.original_manifest=$1 and b.original_migrations=$2
      and b.current_manifest=$3 and b.current_migrations=$4
  ) or exists (
    select 1 from record_platform_internal.compose_membership_c84_binding b
    where b.singleton and b.original_manifest=$1 and b.original_migrations=$2
      and b.current_manifest=$3 and b.current_migrations=$4
  ) or exists (
    select 1 from record_platform_internal.compose_membership_c85_binding b
    where b.singleton and b.original_manifest=$1 and b.original_migrations=$2
      and b.current_manifest=$3 and b.current_migrations=$4
  ), false)
$$;
revoke all on function record_platform_internal.compose_membership_matches_manifest(bytea,bytea,bytea,bytea) from public;

-- The C84 binder already checks the original commands, receipt, immediate
-- manifest pair, closed predecessor launch, and exact immutable replay.
do $migration$
declare definition text; changed text;
begin
  definition:=pg_get_functiondef('record_platform_internal.bind_compose_membership_c84(bytea,bytea,bytea)'::regprocedure);
  changed:=replace(definition, 'bind_compose_membership_c84', 'bind_compose_membership_c85');
  changed:=replace(changed, 'compose_membership_c84_binding', 'compose_membership_c85_binding');
  changed:=replace(changed, '0084_compose_source_membership.sql', '0085_ordinary_compose_retained_attachment_gc.sql');
  changed:=replace(changed, '0083_compose_local_restore.sql', '0084_compose_source_membership.sql');
  if changed=definition or position('0085_ordinary_compose_retained_attachment_gc.sql' in changed)=0
    or position('0084_compose_source_membership.sql' in changed)=0
    or position('compose_membership_c85_binding' in changed)=0 then
    raise exception 'ordinary C85 binder predecessor mismatch';
  end if;
  execute changed;
end
$migration$;
revoke all on function record_platform_internal.bind_compose_membership_c85(bytea,bytea,bytea) from public;

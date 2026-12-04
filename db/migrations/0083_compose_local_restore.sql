-- The offline restore coordinator records exactly which immutable old write
-- obligations were physically verified in the new local incarnation.  The
-- ordinary cleanup functions may use those facts; no application role can
-- create or alter them.
create table public.local_blob_restore_provenance (
  namespace_id uuid not null,
  incarnation_id uuid not null,
  obligation_id text not null references public.record_write_obligations(obligation_id) on delete restrict,
  source_incarnation_id uuid not null,
  canonical_key text not null check (canonical_key ~ '^sha256/[0-9a-f]{64}$'),
  object_version text not null,
  deployment_id text not null check (deployment_id ~ '^dp-[0-9a-f]{64}$'),
  operation_id text not null check (length(operation_id) between 1 and 128),
  manifest_sha256 bytea not null check (octet_length(manifest_sha256)=32),
  primary key(namespace_id,incarnation_id,obligation_id),
  foreign key(namespace_id,incarnation_id) references public.local_blob_namespace_incarnations(namespace_id,incarnation_id) on delete restrict,
  foreign key(namespace_id,source_incarnation_id) references public.local_blob_namespace_incarnations(namespace_id,incarnation_id) on delete restrict,
  check (incarnation_id<>source_incarnation_id)
);
revoke all on table public.local_blob_restore_provenance from public;
create trigger local_blob_restore_provenance_immutable before update or delete on public.local_blob_restore_provenance
  for each row execute function record_platform_internal.local_blob_immutable_identity();

create function record_platform_internal.local_blob_restore_matches(uuid,uuid,text)
returns boolean language sql stable security definer set search_path=pg_catalog as $$
  select exists (select 1 from public.local_blob_restore_provenance p
    join public.record_write_obligations o on o.obligation_id=p.obligation_id
    where p.namespace_id=$1 and p.incarnation_id=$2 and p.obligation_id=$3
      and (o.namespace_id,o.incarnation_id,o.canonical_key,o.object_version)
        is not distinct from (p.namespace_id,p.source_incarnation_id,p.canonical_key,p.object_version)
      and o.dispatched_at is not null and o.returned_at is not null and o.operation_id is null
      and p.object_version ~ '^local-v2-rwo_[0-9a-f]{32}$')
$$;
revoke all on function record_platform_internal.local_blob_restore_matches(uuid,uuid,text) from public;

-- These replacements are deliberately anchored to the frozen predecessor
-- bodies.  Refuse a different predecessor rather than guessing at SQL text.
do $migration$
declare definition text; changed text;
begin
  definition:=pg_get_functiondef('record_platform_internal.local_blob_gc_prepare(bytea,boolean,bytea)'::regprocedure);
  changed:=replace(definition,
    'o.incarnation_id=(v->>''incarnation_id'')::uuid and o.canonical_key=v->>''key'') and v->>''publication_id'' is null',
    '(o.incarnation_id=(v->>''incarnation_id'')::uuid or (not $2 and $3 is null and record_platform_internal.local_blob_restore_matches((v->>''namespace_id'')::uuid,(v->>''incarnation_id'')::uuid,o.obligation_id))) and o.canonical_key=v->>''key'') and v->>''publication_id'' is null');
  if changed=definition then raise exception 'restore migration: GC prepare provenance anchor missing'; end if;
  definition:=changed;
  changed:=replace(definition,
    'and o.incarnation_id=g.incarnation_id and o.canonical_key=g.blob_key',
    'and (o.incarnation_id=g.incarnation_id or (not $2 and $3 is null and record_platform_internal.local_blob_restore_matches(g.namespace_id,g.incarnation_id,o.obligation_id))) and o.canonical_key=g.blob_key');
  if changed=definition then raise exception 'restore migration: GC prepare inventory anchor missing'; end if;
  execute changed;

  definition:=pg_get_functiondef('record_platform_internal.local_blob_gc_claim(bytea,boolean,bytea)'::regprocedure);
  changed:=replace(definition,
    E'from public.record_write_obligations o where o.namespace_id=g.namespace_id and o.incarnation_id=g.incarnation_id\n        and o.canonical_key=g.blob_key',
    E'from public.record_write_obligations o where o.namespace_id=g.namespace_id and (o.incarnation_id=g.incarnation_id or (not $2 and $3 is null and g.operation_id is null and record_platform_internal.local_blob_restore_matches(g.namespace_id,g.incarnation_id,o.obligation_id)))\n        and o.canonical_key=g.blob_key');
  if changed=definition then raise exception 'restore migration: GC claim inventory anchor missing'; end if;
  execute changed;

  definition:=pg_get_functiondef('record_platform_internal.local_blob_gc_bind_final(bytea,boolean,bytea)'::regprocedure);
  changed:=replace(definition,
    'o.namespace_id=g.namespace_id and o.incarnation_id=g.incarnation_id and o.canonical_key=g.blob_key',
    'o.namespace_id=g.namespace_id and (o.incarnation_id=g.incarnation_id or (not $2 and $3 is null and g.operation_id is null and record_platform_internal.local_blob_restore_matches(g.namespace_id,g.incarnation_id,o.obligation_id))) and o.canonical_key=g.blob_key');
  if changed=definition then raise exception 'restore migration: GC final binding anchor missing'; end if;
  execute changed;

  definition:=pg_get_functiondef('record_platform_internal.local_blob_gc_snapshot(text)'::regprocedure);
  changed:=replace(definition,
    'to_jsonb(o)||jsonb_build_object(''sha256'',encode(o.sha256_digest,''hex''))',
    'to_jsonb(o)||jsonb_build_object(''sha256'',encode(o.sha256_digest,''hex''),''restore_incarnation_id'',case when g.operation_id is null and g.purge_mode=''ordinary'' and record_platform_internal.local_blob_restore_matches(g.namespace_id,g.incarnation_id,o.obligation_id) then g.incarnation_id else null end)');
  if changed=definition then raise exception 'restore migration: GC snapshot anchor missing'; end if;
  execute changed;

  definition:=pg_get_functiondef('record_platform_internal.record_portability_v1_link_guard()'::regprocedure);
  changed:=replace(definition,
    '(g.namespace_id,g.incarnation_id,g.blob_key) is distinct from (o.namespace_id,o.incarnation_id,o.canonical_key)',
    '((g.namespace_id,g.blob_key) is distinct from (o.namespace_id,o.canonical_key) or (g.incarnation_id is distinct from o.incarnation_id and not (g.operation_id is null and g.purge_mode=''ordinary'' and record_platform_internal.local_blob_restore_matches(g.namespace_id,g.incarnation_id,o.obligation_id))))');
  if changed=definition then raise exception 'restore migration: GC link guard anchor missing'; end if;
  execute changed;
end
$migration$;

-- Exact ordinary Compose C82 -> C83 authorization; owner-only.
create table record_platform_internal.compose_membership_c83_binding (
  singleton boolean primary key default true check (singleton),
  original_manifest bytea not null check (octet_length(original_manifest)=32),
  original_migrations bytea not null check (octet_length(original_migrations)=32),
  predecessor_manifest bytea not null check (octet_length(predecessor_manifest)=32),
  predecessor_migrations bytea not null check (octet_length(predecessor_migrations)=32),
  current_manifest bytea not null check (octet_length(current_manifest)=32),
  current_migrations bytea not null check (octet_length(current_migrations)=32)
);
create trigger compose_membership_c83_binding_immutable
  before update or delete or truncate on record_platform_internal.compose_membership_c83_binding
  for each statement execute function record_platform_internal.reject_immutable_mutation();
revoke all on record_platform_internal.compose_membership_c83_binding from public;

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
  ), false)
$$;
revoke all on function record_platform_internal.compose_membership_matches_manifest(bytea,bytea,bytea,bytea) from public;

create function record_platform_internal.bind_compose_membership_c83(
  predecessor_manifest bytea, activation bytea, rotation bytea)
returns void language plpgsql security definer set search_path=pg_catalog as $$
declare
  old_manifest public.app_acl_manifest_revisions;
  target_manifest public.app_acl_manifest_revisions;
  transition record_platform_internal.compose_membership_transition;
  launch record_platform_internal.record_birth_launch_state;
  binding record_platform_internal.compose_membership_c83_binding;
  migration_body bytea; suffix bytea;
begin
  if current_setting('role')<>'none' or session_user<>current_user
    or not exists(select 1 from pg_roles r where r.rolname=session_user and r.rolcanlogin
      and not r.rolinherit and not r.rolsuper and not r.rolcreaterole and not r.rolcreatedb
      and not r.rolreplication and not r.rolbypassrls
      and not exists(select 1 from pg_auth_members m where m.member=r.oid or m.roleid=r.oid))
    or exists(select 1 from pg_namespace n where n.nspname in ('public','record_platform_internal')
      and ((pg_get_userbyid(n.nspowner)<>session_user and not
          (n.nspname='public' and pg_get_userbyid(n.nspowner)='pg_database_owner'
            and exists(select 1 from pg_database d where d.datname=current_database() and pg_get_userbyid(d.datdba)=session_user))) or exists(
        select 1 from aclexplode(coalesce(n.nspacl,acldefault('n',n.nspowner))) a
        where a.privilege_type='CREATE' and a.grantee<>n.nspowner))) then
    raise exception using errcode='42501',message='Compose binding requires direct safe migrator';
  end if;
  lock table public.schema_migrations in share mode;
  select r.* into target_manifest from public.app_acl_manifest_head h
    join public.app_acl_manifest_revisions r using(manifest_revision,manifest_digest)
    where h.singleton for share of h;
  select * into old_manifest from public.app_acl_manifest_revisions
    where manifest_digest=predecessor_manifest;
  if old_manifest.manifest_revision is null or target_manifest.manifest_revision is null
    or target_manifest.manifest_revision<>old_manifest.manifest_revision+1
    or target_manifest.previous_manifest_digest is distinct from old_manifest.manifest_digest
    or old_manifest.migrator_catalog_role<>session_user or target_manifest.migrator_catalog_role<>session_user then
    raise exception using errcode='42501',message='Compose binding manifest edge mismatch';
  end if;
  select convert_to('HOUFENG-APP-MIGRATION-SET-V1','UTF8')||
    string_agg(int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex'),''::bytea order by name collate "C")
    into migration_body from public.schema_migrations;
  select int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex')
    into suffix from public.schema_migrations where name='0083_compose_local_restore.sql';
  if suffix is null or migration_body is distinct from target_manifest.canonical_migration_set
    or migration_body is distinct from old_manifest.canonical_migration_set||suffix
    or not exists(select 1 from public.schema_migrations where name='0082_agent_online_upgrade.sql')
    or exists(select 1 from public.schema_migrations where name collate "C">'0082_agent_online_upgrade.sql'
      and name<>'0083_compose_local_restore.sql') then
    raise exception using errcode='55000',message='Compose binding migration edge mismatch';
  end if;
  lock table public.source_authority_admission in share row exclusive mode nowait;
  lock table record_platform_internal.record_birth_lineage in share row exclusive mode nowait;
  lock table record_platform_internal.record_birth_launch_state in exclusive mode nowait;
  select * into launch from record_platform_internal.record_birth_launch_state where singleton for update;
  if exists(select 1 from public.source_authority_admission)
    or exists(select 1 from record_platform_internal.record_birth_lineage) then
    raise exception using errcode='42501',message='Compose binding requires absent source and birth';
  end if;
  select * into transition from record_platform_internal.compose_membership_transition where singleton;
  if transition.singleton is null then
    if exists(select 1 from record_platform_internal.compose_membership_c83_binding) then
      raise exception using errcode='55000',message='Compose binding has no original transition';
    end if;
    return;
  end if;
  if transition.activation_command is distinct from activation or transition.rotation_command is distinct from rotation
    or transition.rotation_receipt is distinct from record_platform_internal.record_platform_projection_cas_receipt_v1(rotation) then
    raise exception using errcode='55000',message='Compose binding original transition mismatch';
  end if;
  select * into binding from record_platform_internal.compose_membership_c83_binding where singleton;
  if binding.singleton is null and transition.manifest_digest=target_manifest.manifest_digest
    and transition.migration_set_digest=target_manifest.sorted_migration_set_digest then
    return;
  end if;
  if not record_platform_internal.compose_membership_matches_manifest(
    transition.manifest_digest,transition.migration_set_digest,
    old_manifest.manifest_digest,old_manifest.sorted_migration_set_digest) then
    raise exception using errcode='55000',message='Compose binding predecessor transition mismatch';
  end if;
  if binding.singleton is not null then
    if (binding.original_manifest,binding.original_migrations,binding.predecessor_manifest,binding.predecessor_migrations,binding.current_manifest,binding.current_migrations)
      is distinct from (transition.manifest_digest,transition.migration_set_digest,old_manifest.manifest_digest,old_manifest.sorted_migration_set_digest,
        target_manifest.manifest_digest,target_manifest.sorted_migration_set_digest)
      or launch.revision is null or not ((not launch.opened and launch.manifest_digest=old_manifest.manifest_digest)
        or launch.manifest_digest=target_manifest.manifest_digest) then
      raise exception using errcode='55000',message='Compose binding retry mismatch';
    end if;
    return;
  end if;
  if launch.revision is null or launch.opened or launch.manifest_digest is distinct from old_manifest.manifest_digest then
    raise exception using errcode='42501',message='Compose binding requires closed predecessor launch';
  end if;
  insert into record_platform_internal.compose_membership_c83_binding
    (original_manifest,original_migrations,predecessor_manifest,predecessor_migrations,current_manifest,current_migrations)
    values(transition.manifest_digest,transition.migration_set_digest,old_manifest.manifest_digest,old_manifest.sorted_migration_set_digest,
      target_manifest.manifest_digest,target_manifest.sorted_migration_set_digest);
exception when lock_not_available then
  raise exception using errcode='40001',message='Compose binding busy; restart transaction';
end $$;
revoke all on function record_platform_internal.bind_compose_membership_c83(bytea,bytea,bytea) from public;

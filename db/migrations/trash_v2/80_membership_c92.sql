-- C92 carries only an already projected and signed ordinary membership.
create table record_platform_internal.compose_membership_c92_binding (
  singleton boolean primary key default true check (singleton),
  original_manifest bytea not null check (octet_length(original_manifest)=32),
  original_migrations bytea not null check (octet_length(original_migrations)=32),
  predecessor_manifest bytea not null check (octet_length(predecessor_manifest)=32),
  predecessor_migrations bytea not null check (octet_length(predecessor_migrations)=32),
  current_manifest bytea not null check (octet_length(current_manifest)=32),
  current_migrations bytea not null check (octet_length(current_migrations)=32)
);
create trigger compose_membership_c92_binding_immutable
  before update or delete or truncate on record_platform_internal.compose_membership_c92_binding
  for each statement execute function record_platform_internal.reject_immutable_mutation();
revoke all on record_platform_internal.compose_membership_c92_binding from public;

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
  ) or exists (
    select 1 from record_platform_internal.compose_membership_c87_binding b
    where b.singleton and b.original_manifest=$1 and b.original_migrations=$2
      and b.current_manifest=$3 and b.current_migrations=$4
  ) or exists (
    select 1 from record_platform_internal.compose_membership_c88_binding b
    where b.singleton and b.original_manifest=$1 and b.original_migrations=$2
      and b.current_manifest=$3 and b.current_migrations=$4
  ) or exists (
    select 1 from record_platform_internal.compose_membership_c89_binding b
    where b.singleton and b.original_manifest=$1 and b.original_migrations=$2
      and b.current_manifest=$3 and b.current_migrations=$4
  ) or exists (
    select 1 from record_platform_internal.compose_membership_c90_binding b
    where b.singleton and b.original_manifest=$1 and b.original_migrations=$2
      and b.current_manifest=$3 and b.current_migrations=$4
  ) or exists (
    select 1 from record_platform_internal.compose_membership_c91_binding b
    where b.singleton and b.original_manifest=$1 and b.original_migrations=$2
      and b.current_manifest=$3 and b.current_migrations=$4
  ) or exists (
    select 1 from record_platform_internal.compose_membership_c92_binding b
    where b.singleton and b.original_manifest=$1 and b.original_migrations=$2
      and b.current_manifest=$3 and b.current_migrations=$4
  ), false)
$$;
revoke all on function record_platform_internal.compose_membership_matches_manifest(bytea,bytea,bytea,bytea) from public;

create function record_platform_internal.bind_compose_membership_c92(
  predecessor_manifest bytea, activation bytea, rotation bytea)
returns void language plpgsql security definer set search_path=pg_catalog as $$
declare
  old_manifest public.app_acl_manifest_revisions;
  target_manifest public.app_acl_manifest_revisions;
  transition record_platform_internal.compose_membership_transition;
  launch record_platform_internal.record_birth_launch_state;
  binding record_platform_internal.compose_membership_c92_binding;
  migration_body bytea; suffix85 bytea; suffix87 bytea; suffix88 bytea; suffix89 bytea; suffix90 bytea; suffix91 bytea; suffix92 bytea;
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
    into suffix85 from public.schema_migrations where name='0085_ordinary_compose_retained_attachment_gc.sql';
  select int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex')
    into suffix87 from public.schema_migrations where name='0087_record_deletion_s3_v2.sql';
  select int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex')
    into suffix88 from public.schema_migrations where name='0088_record_trash_policy.sql';
  select int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex')
    into suffix89 from public.schema_migrations where name='0089_record_trash_policy_opt_in.sql';
  select int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex')
    into suffix90 from public.schema_migrations where name='0090_record_pdf_cleanup.sql';
  select int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex')
    into suffix91 from public.schema_migrations where name='0091_telemetry_windows.sql';
  select int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex')
    into suffix92 from public.schema_migrations where name='0092_host_io_pressure.sql';
  if suffix85 is null or suffix87 is null or suffix88 is null or suffix89 is null or suffix90 is null or suffix91 is null or suffix92 is null or migration_body is distinct from target_manifest.canonical_migration_set
    or (migration_body is distinct from old_manifest.canonical_migration_set||suffix92
      and migration_body is distinct from old_manifest.canonical_migration_set||suffix91||suffix92
      and migration_body is distinct from old_manifest.canonical_migration_set||suffix90||suffix91||suffix92
      and migration_body is distinct from old_manifest.canonical_migration_set||suffix89||suffix90||suffix91||suffix92
      and migration_body is distinct from old_manifest.canonical_migration_set||suffix88||suffix89||suffix90||suffix91||suffix92
      and migration_body is distinct from old_manifest.canonical_migration_set||suffix87||suffix88||suffix89||suffix90||suffix91||suffix92
      and migration_body is distinct from old_manifest.canonical_migration_set||suffix85||suffix87||suffix88||suffix89||suffix90||suffix91||suffix92)
    or not exists(select 1 from public.schema_migrations where name='0084_compose_source_membership.sql')
    or exists(select 1 from public.schema_migrations where name collate "C">'0084_compose_source_membership.sql'
      and name not in ('0085_ordinary_compose_retained_attachment_gc.sql','0087_record_deletion_s3_v2.sql','0088_record_trash_policy.sql','0089_record_trash_policy_opt_in.sql','0090_record_pdf_cleanup.sql','0091_telemetry_windows.sql','0092_host_io_pressure.sql'))
    or not exists(select 1 from public.schema_migrations where name='0085_ordinary_compose_retained_attachment_gc.sql')
    or not exists(select 1 from public.schema_migrations where name='0087_record_deletion_s3_v2.sql')
    or not exists(select 1 from public.schema_migrations where name='0088_record_trash_policy.sql')
    or not exists(select 1 from public.schema_migrations where name='0089_record_trash_policy_opt_in.sql')
    or not exists(select 1 from public.schema_migrations where name='0090_record_pdf_cleanup.sql')
    or not exists(select 1 from public.schema_migrations where name='0091_telemetry_windows.sql')
    or not exists(select 1 from public.schema_migrations where name='0092_host_io_pressure.sql') then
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
  if transition.singleton is null or transition.activation_command is distinct from activation
    or transition.rotation_command is distinct from rotation
    or transition.rotation_receipt is distinct from record_platform_internal.record_platform_projection_cas_receipt_v1(rotation) then
    raise exception using errcode='55000',message='Compose binding original transition mismatch';
  end if;
  if not record_platform_internal.compose_membership_matches_manifest(
    transition.manifest_digest,transition.migration_set_digest,
    old_manifest.manifest_digest,old_manifest.sorted_migration_set_digest) then
    raise exception using errcode='55000',message='Compose binding predecessor transition mismatch';
  end if;
  select * into binding from record_platform_internal.compose_membership_c92_binding where singleton;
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
  insert into record_platform_internal.compose_membership_c92_binding
    (original_manifest,original_migrations,predecessor_manifest,predecessor_migrations,current_manifest,current_migrations)
    values(transition.manifest_digest,transition.migration_set_digest,old_manifest.manifest_digest,old_manifest.sorted_migration_set_digest,
      target_manifest.manifest_digest,target_manifest.sorted_migration_set_digest);
exception when lock_not_available then
  raise exception using errcode='40001',message='Compose binding busy; restart transaction';
end $$;
revoke all on function record_platform_internal.bind_compose_membership_c92(bytea,bytea,bytea) from public;

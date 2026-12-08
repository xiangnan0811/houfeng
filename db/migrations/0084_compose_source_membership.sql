-- The source continuation is bound to the completed enrollment and the exact
-- closed predecessor.  Neither application nor authority roles can write it.
create table record_platform_internal.compose_source_membership_c84 (
  singleton boolean primary key default true check (singleton),
  rid text not null,
  intent_digest bytea not null,
  predecessor_manifest bytea not null,
  current_manifest bytea not null,
  prepared_revision bigint not null,
  center_predecessor bytea not null,
  processor_predecessor bytea not null,
  runtime_principal name not null,
  worker_principal name not null,
  source_admission jsonb not null,
  enrollment_activation bytea not null,
  target_revision bigint not null,
  center_target bytea not null,
  processor_target bytea not null
);
create trigger compose_source_membership_c84_immutable
  before update or delete or truncate on record_platform_internal.compose_source_membership_c84
  for each statement execute function record_platform_internal.reject_immutable_mutation();
revoke all on record_platform_internal.compose_source_membership_c84 from public;

create table record_platform_internal.compose_membership_c84_binding (
  singleton boolean primary key default true check (singleton),
  original_manifest bytea not null check (octet_length(original_manifest)=32),
  original_migrations bytea not null check (octet_length(original_migrations)=32),
  predecessor_manifest bytea not null check (octet_length(predecessor_manifest)=32),
  predecessor_migrations bytea not null check (octet_length(predecessor_migrations)=32),
  current_manifest bytea not null check (octet_length(current_manifest)=32),
  current_migrations bytea not null check (octet_length(current_migrations)=32)
);
create trigger compose_membership_c84_binding_immutable
  before update or delete or truncate on record_platform_internal.compose_membership_c84_binding
  for each statement execute function record_platform_internal.reject_immutable_mutation();
revoke all on record_platform_internal.compose_membership_c84_binding from public;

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
  ), false)
$$;
revoke all on function record_platform_internal.compose_membership_matches_manifest(bytea,bytea,bytea,bytea) from public;

-- The replacements are anchored to the frozen predecessor definitions.
do $migration$
declare definition text; changed text;
begin
  definition:=pg_get_functiondef('record_platform_internal.bind_compose_membership_c83(bytea,bytea,bytea)'::regprocedure);
  changed:=replace(definition, 'bind_compose_membership_c83', 'bind_compose_membership_c84');
  changed:=replace(changed, 'compose_membership_c83_binding', 'compose_membership_c84_binding');
  changed:=replace(changed, '0083_compose_local_restore.sql', '0084_compose_source_membership.sql');
  changed:=replace(changed, '0082_agent_online_upgrade.sql', '0083_compose_local_restore.sql');
  if changed=definition or position('0084_compose_source_membership.sql' in changed)=0
    or position('0083_compose_local_restore.sql' in changed)=0
    or position('compose_membership_c84_binding' in changed)=0 then
    raise exception 'source membership migration: ordinary binder predecessor mismatch';
  end if;
  execute changed;

  definition:=pg_get_functiondef('public.record_platform_compose_membership_heartbeat_v2(bytea)'::regprocedure);
  changed:=replace(definition,
    $old$if source.singleton is not null and (source.mode<>'active' or source.deployment_id<>deployment
    or not exists(select 1 from public.source_application_principals p where p.principal=session_user
      and p.generation=source.generation and p.purpose='authority')) then$old$,
    $new$if source.singleton is not null and (source.mode<>'active' or source.deployment_id<>deployment
    or not exists(select 1 from public.source_application_principals p where p.principal=session_user
      and p.generation=source.generation and p.purpose='authority')
    or not exists(select 1 from record_platform_internal.compose_source_membership_c84 s
      where s.singleton and s.current_manifest=manifest and s.source_admission=to_jsonb(source)
        and s.runtime_principal=launch.runtime_principal and s.worker_principal=launch.worker_principal
        and launch.revision=s.target_revision and launch.center_binding=s.center_target
        and launch.processor_binding=s.processor_target
        and exists(select 1 from record_platform_internal.compose_membership_transition t
          where t.singleton and t.manifest_digest=s.current_manifest))) then$new$);
  if changed=definition then raise exception 'source membership migration: heartbeat predecessor mismatch'; end if;
  execute changed;
end
$migration$;
revoke all on function record_platform_internal.bind_compose_membership_c84(bytea,bytea,bytea) from public;
revoke all on function public.record_platform_compose_membership_heartbeat_v2(bytea) from public;

-- Derive the source-only entry point from the frozen C82 inventory body. Its
-- command decoding, deterministic V2 identity, CAS and postconditions stay
-- identical to the ordinary transition; only admission and replay differ.
do $migration$
declare definition text; changed text; previous text;
begin
  definition:=pg_get_functiondef('public.record_platform_compose_inventory_upgrade(bytea,bytea)'::regprocedure);
  changed:=replace(definition,
    'public.record_platform_compose_inventory_upgrade(bytea, bytea)',
    'record_platform_internal.project_source_compose_membership_c84(activation bytea, rotation bytea, rid text, intent_digest bytea, old_manifest_digest bytea, prepared_revision bigint, center_predecessor bytea, processor_predecessor bytea, witness_id text, witness_system text, witness_oid oid, witness_database text, witness_epoch bigint, enrollment_activation bytea, center_target bytea, processor_target bytea)');
  if changed=definition then raise exception 'source membership migration: inventory signature mismatch'; end if;
  previous:=changed;
  changed:=replace(changed, '  activation alias for $1; rotation alias for $2;',
    '  old_manifest public.app_acl_manifest_revisions; anchor record_platform_internal.compose_source_membership_c84; suffix bytea;');
  if changed=previous then raise exception 'source membership migration: inventory declaration mismatch'; end if;

  previous:=changed;
  changed:=replace(changed,
    '  perform record_platform_internal.record_platform_projection_validate_header_v1(activation,1,18,532);',
    $body$  if rid is null or rid !~ '^[a-z0-9_-]{1,128}$'
    or intent_digest is null or octet_length(intent_digest)<>32
    or old_manifest_digest is null or octet_length(old_manifest_digest)<>32
    or enrollment_activation is null or octet_length(enrollment_activation)<>32
    or prepared_revision is null or prepared_revision<=0 or prepared_revision=9223372036854775807
    or center_predecessor is null or processor_predecessor is null
    or center_target is null or processor_target is null
    or witness_id is null or witness_system is null or witness_oid is null
    or witness_database is null or witness_epoch is null then
    raise exception using errcode='22023',message='invalid source membership continuation';
  end if;
  if exists(select 1 from pg_namespace n where n.nspname in ('public','record_platform_internal')
      and ((pg_get_userbyid(n.nspowner)<>session_user and not
          (n.nspname='public' and pg_get_userbyid(n.nspowner)='pg_database_owner'
            and exists(select 1 from pg_database d where d.datname=current_database() and pg_get_userbyid(d.datdba)=session_user))) or exists(
        select 1 from aclexplode(coalesce(n.nspacl,acldefault('n',n.nspowner))) a
        where a.privilege_type='CREATE' and a.grantee<>n.nspowner))) then
    raise exception using errcode='42501',message='source membership requires safe owner';
  end if;
  perform record_platform_internal.record_platform_projection_validate_header_v1(activation,1,18,532);$body$);
  if changed=previous then raise exception 'source membership migration: inventory header mismatch'; end if;

  previous:=changed;
  changed:=replace(changed,
    $old$  if migration_body is distinct from manifest.canonical_migration_set
    or not exists(select 1 from public.schema_migrations where name='0081_record_deletion_successor.sql') then
    raise exception using errcode='55000',message='Compose inventory manifest migration ledger mismatch';
  end if;$old$,
    $new$  select * into old_manifest from public.app_acl_manifest_revisions where manifest_digest=old_manifest_digest;
  select int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex')
    into suffix from public.schema_migrations where name='0084_compose_source_membership.sql';
  if old_manifest.manifest_revision is null or old_manifest.migrator_catalog_role<>session_user
    or manifest.manifest_revision<>old_manifest.manifest_revision+1
    or manifest.previous_manifest_digest is distinct from old_manifest.manifest_digest
    or suffix is null or migration_body is distinct from manifest.canonical_migration_set
    or migration_body is distinct from old_manifest.canonical_migration_set||suffix
    or not exists(select 1 from public.schema_migrations where name='0083_compose_local_restore.sql')
    or exists(select 1 from public.schema_migrations where name collate "C">'0083_compose_local_restore.sql'
      and name<>'0084_compose_source_membership.sql') then
    raise exception using errcode='55000',message='source membership manifest edge mismatch';
  end if;$new$);
  if changed=previous then raise exception 'source membership migration: inventory ledger mismatch'; end if;

  previous:=changed;
  changed:=replace(changed,
    '  lock table record_platform_internal.record_birth_lineage in share row exclusive mode nowait;',
    $body$  lock table record_platform_internal.record_birth_lineage in share row exclusive mode nowait;
  lock table record_platform_internal.record_birth_keys, record_platform_internal.record_birth_bindings,
    record_platform_internal.record_birth_enabled in share row exclusive mode nowait;$body$);
  if changed=previous then raise exception 'source membership migration: inventory birth lock mismatch'; end if;

  previous:=changed;
  changed:=replace(changed,
    $old$  if exists(select 1 from public.source_authority_admission)
    or exists(select 1 from record_platform_internal.record_birth_lineage) then
    raise exception using errcode='42501',message='Compose inventory requires absent source and birth';
  end if;$old$,
    $new$  select * into source from public.source_authority_admission where singleton for share;
  lock table public.source_application_principals in share mode nowait;
  if source.singleton is null or source.mode<>'active' or source.generation<>1
    or source.deployment_id is distinct from deployment
    or (source.witness_domain_id,source.witness_system_identifier,source.witness_database_oid,
        source.witness_database_name,source.witness_identity_epoch)
      is distinct from (witness_id,witness_system,witness_oid,witness_database,witness_epoch)
    or source.recovery_id is not null or source.coverage_seal is not null
    or source.credential_manifest_digest is not null or source.namespace_handoff_digest is not null
    or exists(select 1 from record_platform_internal.record_birth_lineage)
    or exists(select 1 from record_platform_internal.record_birth_keys)
    or exists(select 1 from record_platform_internal.record_birth_bindings)
    or exists(select 1 from record_platform_internal.record_birth_enabled)
    or (select count(*) from public.source_application_principals)<>5
    or not exists(select 1 from public.source_application_principals where generation=1 and purpose='runtime' and principal=launch.runtime_principal)
    or not exists(select 1 from public.source_application_principals where generation=1 and purpose='worker' and principal=launch.worker_principal)
    or not exists(select 1 from public.source_application_principals where generation=1 and purpose='migrator' and principal=session_user)
    or not exists(select 1 from public.source_application_principals where generation=1 and purpose='authority' and principal='houfeng_records_authority')
    or not exists(select 1 from public.source_application_principals where generation=1 and purpose='admin') then
    raise exception using errcode='42501',message='source membership admission mismatch';
  end if;
  perform record_platform_internal.record_birth_launch_validate(center_predecessor,'center',source);
  perform record_platform_internal.record_birth_launch_validate(processor_predecessor,'content-processor',source);
  perform record_platform_internal.record_birth_launch_validate(center_target,'center',source);
  perform record_platform_internal.record_birth_launch_validate(processor_target,'content-processor',source);
  if (convert_from(center_predecessor,'UTF8')::jsonb - 'binary_digest') is distinct from
       (convert_from(center_target,'UTF8')::jsonb - 'binary_digest')
    or (convert_from(processor_predecessor,'UTF8')::jsonb - 'binary_digest') is distinct from
       (convert_from(processor_target,'UTF8')::jsonb - 'binary_digest')
    or convert_from(center_predecessor,'UTF8')::jsonb->>'binary_digest'=convert_from(center_target,'UTF8')::jsonb->>'binary_digest'
    or convert_from(processor_predecessor,'UTF8')::jsonb->>'binary_digest'=convert_from(processor_target,'UTF8')::jsonb->>'binary_digest'
    or launch.opened or launch.revision is null then
    raise exception using errcode='42501',message='source membership launch mismatch';
  end if;
  select * into anchor from record_platform_internal.compose_source_membership_c84 where singleton;
  if anchor.singleton is null then
    if (launch.revision,launch.manifest_digest,launch.center_binding,launch.processor_binding)
      is distinct from (prepared_revision,old_manifest_digest,center_predecessor,processor_predecessor) then
      raise exception using errcode='42501',message='source membership predecessor launch mismatch';
    end if;
  elsif (anchor.rid,anchor.intent_digest,anchor.predecessor_manifest,anchor.current_manifest,
      anchor.prepared_revision,anchor.center_predecessor,anchor.processor_predecessor,
      anchor.runtime_principal,anchor.worker_principal,anchor.source_admission,anchor.enrollment_activation,
      anchor.target_revision,anchor.center_target,anchor.processor_target)
    is distinct from (rid,intent_digest,old_manifest_digest,manifest.manifest_digest,
      prepared_revision,center_predecessor,processor_predecessor,
      launch.runtime_principal,launch.worker_principal,to_jsonb(source),enrollment_activation,
      prepared_revision+1,center_target,processor_target)
    or not ((launch.revision,launch.manifest_digest,launch.center_binding,launch.processor_binding)
        is not distinct from (prepared_revision,old_manifest_digest,center_predecessor,processor_predecessor)
      or (launch.revision,launch.manifest_digest,launch.center_binding,launch.processor_binding)
        is not distinct from (prepared_revision+1,manifest.manifest_digest,center_target,processor_target)) then
    raise exception using errcode='42501',message='source membership exact replay mismatch';
  end if;$new$);
  if changed=previous then raise exception 'source membership migration: inventory admission mismatch'; end if;

  previous:=changed;
  changed:=replace(changed,
    $old$  if coalesce(replay,false) then
    if not exists(select 1 from record_platform_internal.compose_membership_transition$old$,
    $new$  if coalesce(replay,false) then
    if anchor.singleton is null then
      raise exception using errcode='55000',message='source membership replay anchor missing';
    end if;
    if not exists(select 1 from record_platform_internal.compose_membership_transition$new$);
  if changed=previous then raise exception 'source membership migration: inventory replay mismatch'; end if;

  previous:=changed;
  changed:=replace(changed,
    $old$and record_platform_internal.compose_membership_matches_manifest(manifest_digest,migration_set_digest,
          manifest.manifest_digest,manifest.sorted_migration_set_digest)$old$,
    $new$and manifest_digest=manifest.manifest_digest and migration_set_digest=manifest.sorted_migration_set_digest$new$);
  if changed=previous then raise exception 'source membership migration: inventory replay manifest mismatch'; end if;

  previous:=changed;
  changed:=replace(changed,
    $old$not in ((false,false,false,false),(true,false,false,true)) then$old$,
    $new$is distinct from (false,false,false,false) then$new$);
  if changed=previous then raise exception 'source membership migration: inventory replay pending mismatch'; end if;

  previous:=changed;
  changed:=replace(changed,
    $old$  elsif exists(select 1 from record_platform_internal.compose_membership_transition) then$old$,
    $new$  elsif anchor.singleton is not null or exists(select 1 from record_platform_internal.compose_membership_transition) then$new$);
  if changed=previous then raise exception 'source membership migration: inventory transition mismatch'; end if;

  previous:=changed;
  changed:=replace(changed,
    $old$    if processor.instance_id is not null or (center.instance_id is not null and
      (center.deployment_id,center.project_id,center.instance_kind,center.capability,center.deployment_epoch,
       center.fence_contract_version,center.load_balancer_admitted,center.queue_admitted)
      is distinct from (deployment,'default','api','records.runtime',1::bigint,1::bigint,true,false)) then$old$,
    $new$    if processor.instance_id is not null or center.instance_id is null
      or (center.deployment_id,center.project_id,center.instance_kind,center.capability,center.deployment_epoch,
       center.fence_contract_version,center.load_balancer_admitted,center.queue_admitted)
      is distinct from (deployment,'default','api','records.runtime',1::bigint,1::bigint,true,false)
      or center.heartbeat_expires_at>clock_timestamp() then$new$);
  if changed=previous then raise exception 'source membership migration: inventory predecessor mismatch'; end if;

  previous:=changed;
  changed:=replace(changed,
    $old$        manifest.manifest_digest,manifest.sorted_migration_set_digest);
  end if;
  select rotation_receipt into strict receipt$old$,
    $new$        manifest.manifest_digest,manifest.sorted_migration_set_digest);
    insert into record_platform_internal.compose_source_membership_c84
      (rid,intent_digest,predecessor_manifest,current_manifest,prepared_revision,center_predecessor,processor_predecessor,
       runtime_principal,worker_principal,source_admission,enrollment_activation,target_revision,center_target,processor_target)
      values(rid,intent_digest,old_manifest_digest,manifest.manifest_digest,prepared_revision,center_predecessor,processor_predecessor,
       launch.runtime_principal,launch.worker_principal,to_jsonb(source),enrollment_activation,prepared_revision+1,center_target,processor_target);
  end if;
  select rotation_receipt into strict receipt$new$);
  if changed=previous then raise exception 'source membership migration: inventory anchor mismatch'; end if;
  execute changed;
end
$migration$;
revoke all on function record_platform_internal.project_source_compose_membership_c84(bytea,bytea,text,bytea,bytea,bigint,bytea,bytea,text,text,oid,text,bigint,bytea,bytea,bytea) from public;

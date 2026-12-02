-- Upgrade history keeps source identifiers and snapshots, not foreign keys to
-- live instances or VPS records. Removing an instance must not erase history.
create table agent_upgrade_hosts (
    instance_id text primary key,
    public_key text not null unique,
    last_report jsonb,
    last_report_at timestamptz,
    last_session_id text not null default '',
    last_producer_id text not null default '',
    last_live_sequence bigint not null default 0,
    created_at timestamptz not null,
    updated_at timestamptz not null
);

create table agent_upgrade_batches (
    batch_id text primary key,
    idempotency_key text not null unique,
    request_digest text not null,
    preview_digest text not null,
    rollback_source_id text not null default '',
    release jsonb not null,
    state text not null,
    canary_count integer not null,
    wave_size integer not null,
    revision bigint not null default 1,
    wave integer not null default 1,
    created_by text not null,
    created_at timestamptz not null,
    updated_at timestamptz not null
);

create table agent_upgrade_targets (
    target_id text primary key,
    batch_id text not null references agent_upgrade_batches(batch_id),
    instance_id text not null,
    vps_id text not null,
    host_public_key text not null,
    wave integer not null,
    state text not null,
    snapshot jsonb not null default '{}'::jsonb,
    reason text not null default '',
    exception_authorized boolean not null default false,
    attempt_id text not null default '',
    live_sequence bigint not null default 0,
    batch_sequence bigint not null default 0,
    batch_digest text not null default '',
    confirmed_at timestamptz,
    created_at timestamptz not null,
    updated_at timestamptz not null,
    unique (batch_id, instance_id)
);

create index idx_agent_upgrade_targets_batch on agent_upgrade_targets(batch_id);
create unique index idx_agent_upgrade_targets_active_vps on agent_upgrade_targets(vps_id)
    where state in ('pending', 'authorized', 'issued', 'installed', 'uncertain');

create table agent_upgrade_attempts (
    attempt_id text primary key,
    target_id text not null references agent_upgrade_targets(target_id),
    instance_id text not null,
    session_id text not null,
    state text not null,
    producer_id text not null,
    permit jsonb,
    offer jsonb not null,
    permit_expires_at timestamptz,
    report jsonb,
    completed_at timestamptz,
    outcome text not null default '',
    evidence jsonb,
    created_at timestamptz not null,
    updated_at timestamptz not null
);

create index idx_agent_upgrade_attempts_target on agent_upgrade_attempts(target_id);
create unique index idx_agent_upgrade_attempts_active_instance on agent_upgrade_attempts(instance_id)
    where state in ('offered', 'issued', 'installed', 'uncertain');

create table agent_upgrade_audit (
    id bigint generated always as identity primary key,
    batch_id text not null,
    target_id text not null default '',
    instance_id text not null default '',
    attempt_id text not null default '',
    actor text not null,
    action text not null,
    details jsonb not null default '{}'::jsonb,
    created_at timestamptz not null
);

create table agent_upgrade_action_receipts (
    batch_id text not null,
    idempotency_key text not null,
    request_digest text not null,
    result jsonb not null,
    primary key (batch_id, idempotency_key)
);

-- Preserve the original transition and authorize exactly one manifest edge.
create table record_platform_internal.compose_membership_c82_binding (
  singleton boolean primary key default true check (singleton),
  original_manifest bytea not null check (octet_length(original_manifest)=32),
  original_migrations bytea not null check (octet_length(original_migrations)=32),
  current_manifest bytea not null check (octet_length(current_manifest)=32),
  current_migrations bytea not null check (octet_length(current_migrations)=32)
);
create trigger compose_membership_c82_binding_immutable
  before update or delete or truncate on record_platform_internal.compose_membership_c82_binding
  for each statement execute function record_platform_internal.reject_immutable_mutation();
revoke all on record_platform_internal.compose_membership_c82_binding from public;

create function record_platform_internal.compose_membership_matches_manifest(
  original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)
returns boolean language sql security definer set search_path=pg_catalog as $$
  select coalesce(($1=$3 and $2=$4) or exists (
    select 1 from record_platform_internal.compose_membership_c82_binding b
    where b.singleton and b.original_manifest=$1 and b.original_migrations=$2
      and b.current_manifest=$3 and b.current_migrations=$4
  ), false)
$$;
revoke all on function record_platform_internal.compose_membership_matches_manifest(bytea,bytea,bytea,bytea) from public;

-- Called only by the fenced ordinary projection after current catalog admission.
create function record_platform_internal.bind_compose_membership_c82(
  predecessor_manifest bytea, activation bytea, rotation bytea)
returns void language plpgsql security definer set search_path=pg_catalog as $$
declare
  old_manifest public.app_acl_manifest_revisions;
  target_manifest public.app_acl_manifest_revisions;
  transition record_platform_internal.compose_membership_transition;
  launch record_platform_internal.record_birth_launch_state;
  binding record_platform_internal.compose_membership_c82_binding;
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
    into suffix from public.schema_migrations where name='0082_agent_online_upgrade.sql';
  if suffix is null or migration_body is distinct from target_manifest.canonical_migration_set
    or migration_body is distinct from old_manifest.canonical_migration_set||suffix
    or not exists(select 1 from public.schema_migrations where name='0081_record_deletion_successor.sql')
    or exists(select 1 from public.schema_migrations where name collate "C">'0081_record_deletion_successor.sql'
      and name<>'0082_agent_online_upgrade.sql') then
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
    if exists(select 1 from record_platform_internal.compose_membership_c82_binding) then
      raise exception using errcode='55000',message='Compose binding has no original transition';
    end if;
    return;
  end if;
  if transition.activation_command is distinct from activation or transition.rotation_command is distinct from rotation
    or transition.rotation_receipt is distinct from record_platform_internal.record_platform_projection_cas_receipt_v1(rotation) then
    raise exception using errcode='55000',message='Compose binding original transition mismatch';
  end if;
  select * into binding from record_platform_internal.compose_membership_c82_binding where singleton;
  if binding.singleton is null and transition.manifest_digest=target_manifest.manifest_digest
    and transition.migration_set_digest=target_manifest.sorted_migration_set_digest then
    -- The initial V1 projection already committed under C82; inventory replay
    -- still validates the contract, membership, and launch before succeeding.
    return;
  end if;
  if transition.manifest_digest is distinct from old_manifest.manifest_digest
    or transition.migration_set_digest is distinct from old_manifest.sorted_migration_set_digest then
    raise exception using errcode='55000',message='Compose binding original transition mismatch';
  end if;
  if binding.singleton is not null then
    if (binding.original_manifest,binding.original_migrations,binding.current_manifest,binding.current_migrations)
      is distinct from (old_manifest.manifest_digest,old_manifest.sorted_migration_set_digest,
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
  insert into record_platform_internal.compose_membership_c82_binding
    (original_manifest,original_migrations,current_manifest,current_migrations)
    values(old_manifest.manifest_digest,old_manifest.sorted_migration_set_digest,
      target_manifest.manifest_digest,target_manifest.sorted_migration_set_digest);
exception when lock_not_available then
  raise exception using errcode='40001',message='Compose binding busy; restart transaction';
end $$;
revoke all on function record_platform_internal.bind_compose_membership_c82(bytea,bytea,bytea) from public;

-- Frozen C81 bodies with only the explicit membership manifest check extended.
create or replace function public.record_platform_compose_membership_heartbeat_v2(bytea)
returns timestamptz language plpgsql security definer set search_path=pg_catalog as $$
declare
  command alias for $1;
  deployment text; issued bigint; expires bigint; now_epoch bigint; expiry timestamptz;
  source public.source_authority_admission; launch record_platform_internal.record_birth_launch_state;
  contract public.deployment_contract_state; center public.deployment_membership;
  processor public.deployment_membership; manifest bytea; migrations bytea;
begin
  if session_user <> 'houfeng_records_authority' or current_setting('role') <> 'none'
    or not exists(select 1 from pg_roles r where r.rolname=session_user and r.rolcanlogin
      and not r.rolinherit and not r.rolsuper and not r.rolcreaterole and not r.rolcreatedb
      and not r.rolreplication and not r.rolbypassrls
      and not exists(select 1 from pg_auth_members m where m.member=r.oid or m.roleid=r.oid)) then
    raise exception using errcode='42501',message='Compose heartbeat requires direct authority login';
  end if;
  perform record_platform_internal.record_platform_projection_validate_header_v1(command,4,9,240);
  deployment:=record_platform_internal.record_platform_projection_read_token_v1(command,37,'dp-');
  if record_platform_internal.record_platform_projection_read_uint64_v1(command,136)<>2
    or record_platform_internal.record_platform_projection_read_uint64_v1(command,176)<>2
    or record_platform_internal.record_platform_projection_read_uint64_v1(command,216)<>1 then
    raise exception using errcode='22023',message='invalid Compose V2 heartbeat counters';
  end if;
  issued:=record_platform_internal.record_platform_projection_read_uint64_v1(command,224);
  expires:=record_platform_internal.record_platform_projection_read_uint64_v1(command,232);
  now_epoch:=floor(date_part('epoch',transaction_timestamp()))::bigint;
  if issued<=0 or expires<=0 or issued<now_epoch-30 or issued>now_epoch+30
    or expires<=now_epoch or expires>now_epoch+120 or issued>9223372036854775717
    or expires<>issued+90 then
    raise exception using errcode='22023',message='invalid Compose V2 heartbeat time window';
  end if;
  expiry:=to_timestamp(expires);
  lock table public.source_authority_admission in share mode nowait;
  select * into source from public.source_authority_admission where singleton for share nowait;
  lock table record_platform_internal.record_birth_lineage in share mode nowait;
  lock table record_platform_internal.record_birth_launch_state in row share mode nowait;
  select * into launch from record_platform_internal.record_birth_launch_state where singleton for share nowait;
  select h.manifest_digest,r.sorted_migration_set_digest into manifest,migrations from public.app_acl_manifest_head h
    join public.app_acl_manifest_revisions r using(manifest_revision,manifest_digest)
    where h.singleton for share of h;
  if manifest is null or launch.revision is null or not launch.opened or launch.manifest_digest<>manifest then
    raise exception using errcode='42501',message='Compose V2 heartbeat launch is closed or stale';
  end if;
  if not exists(select 1 from record_platform_internal.compose_membership_transition a
    where a.singleton and record_platform_internal.compose_membership_matches_manifest(
      a.manifest_digest,a.migration_set_digest,manifest,migrations)
      and substring(a.activation_command from 38 for 67)=substring(command from 38 for 67)
      and substring(a.activation_command from 277 for 32)=substring(command from 105 for 32)
      and substring(a.rotation_command from 349 for 32)=substring(command from 145 for 32)
      and substring(a.rotation_command from 389 for 32)=substring(command from 185 for 32)
      and a.rotation_receipt=record_platform_internal.record_platform_projection_cas_receipt_v1(a.rotation_command)) then
    raise exception using errcode='42501',message='Compose V2 heartbeat transition is absent or stale';
  end if;
  if source.singleton is not null and (source.mode<>'active' or source.deployment_id<>deployment
    or not exists(select 1 from public.source_application_principals p where p.principal=session_user
      and p.generation=source.generation and p.purpose='authority')) then
    raise exception using errcode='42501',message='Compose V2 heartbeat source is closed or stale';
  end if;
  select * into contract from public.deployment_contract_state where project_id='default' for share nowait;
  if not found or contract.deployment_id is distinct from deployment
    or contract.active_profile is distinct from 'postgres_sync'
    or contract.activation_bundle_digest is distinct from substring(command from 105 for 32)
    or contract.witnessed_ledger_sequence is distinct from 2
    or contract.witnessed_ledger_hash is distinct from substring(command from 145 for 32)
    or contract.last_domain_identity_sequence is distinct from 2
    or contract.last_domain_identity_entry_hash is distinct from substring(command from 145 for 32)
    or contract.active_domain_identity_epoch is distinct from 2
    or contract.active_domain_identity_set_digest is distinct from substring(command from 185 for 32)
    or contract.minimum_fence_contract_version is distinct from 1 then
    raise exception using errcode='55000',message='Compose V2 heartbeat contract mismatch';
  end if;
  if not exists(select 1 from record_platform_internal.compose_membership_transition a where a.singleton
    and contract.trust_revision=2 and contract.trust_head_hash=substring(a.rotation_command from 477 for 32)
    and contract.active_adapter_policy_generation=1
    and contract.active_adapter_policy_digest=substring(a.rotation_command from 429 for 32)
    and contract.activation_sequence=1
    and contract.activation_mutation_id=record_platform_internal.record_platform_projection_read_token_v1(a.activation_command,105,'tm-')
    and contract.activation_plan_digest=substring(a.activation_command from 213 for 32)
    and contract.activation_authorization_artifact_digest=substring(a.activation_command from 245 for 32)
    and contract.inventory_digest=substring(a.activation_command from 349 for 32)
    and contract.approval_policy_digest=substring(a.activation_command from 381 for 32)
    and contract.activation_adapter_policy_generation=1
    and contract.activation_adapter_policy_digest=substring(a.activation_command from 421 for 32)
    and contract.drain_receipt_digest=substring(a.activation_command from 453 for 32)
    and contract.activation_domain_identity_epoch=1
    and contract.activation_domain_identity_set_digest=substring(a.activation_command from 493 for 32)) then
    raise exception using errcode='55000',message='Compose V2 heartbeat immutable activation mismatch';
  end if;
  perform record_platform_internal.record_birth_launch_validate(launch.center_binding,'center',source);
  perform record_platform_internal.record_birth_launch_validate(launch.processor_binding,'content-processor',source);
  select * into center from public.deployment_membership where instance_id='compose-center' for update nowait;
  select * into processor from public.deployment_membership where instance_id='compose-processor' for update nowait;
  if exists(select 1 from public.deployment_membership where deployment_id=deployment and project_id='default'
    and instance_id not in ('compose-center','compose-processor')) then
    raise exception using errcode='55000',message='Compose V2 heartbeat foreign membership';
  end if;
  if (center.instance_id,center.deployment_id,center.project_id,center.instance_kind,center.capability,
      center.deployment_epoch,center.fence_contract_version) is distinct from
      ('compose-center',deployment,'default','api','records.runtime',2::bigint,1::bigint)
    or (processor.instance_id,processor.deployment_id,processor.project_id,processor.instance_kind,processor.capability,
      processor.deployment_epoch,processor.fence_contract_version) is distinct from
      ('compose-processor',deployment,'default','worker','records.runtime',2::bigint,1::bigint)
    or (center.load_balancer_admitted,center.queue_admitted,processor.load_balancer_admitted,processor.queue_admitted)
      not in ((false,false,false,false),(true,false,false,true)) then
    raise exception using errcode='55000',message='Compose V2 heartbeat membership mismatch';
  end if;
  update public.deployment_membership set load_balancer_admitted=(instance_id='compose-center'),
    queue_admitted=(instance_id='compose-processor'),heartbeat_expires_at=expiry,updated_at=transaction_timestamp()
    where instance_id in ('compose-center','compose-processor');
  return expiry;
exception when lock_not_available then
  raise exception using errcode='40001',message='Compose V2 heartbeat busy; restart transaction';
end $$;
revoke all on function public.record_platform_compose_membership_heartbeat_v2(bytea) from public;

-- The caller verifies the embedded source and catalog in this transaction.
-- This function holds the corresponding manifest, ledger and admission locks
-- until that transaction commits, and returns only the rotation CAS receipt.
create or replace function public.record_platform_compose_inventory_upgrade(bytea,bytea)
returns bytea language plpgsql security definer set search_path=pg_catalog as $$
declare
  activation alias for $1; rotation alias for $2;
  deployment text; state public.deployment_contract_state;
  center public.deployment_membership; processor public.deployment_membership;
  manifest public.app_acl_manifest_revisions; launch record_platform_internal.record_birth_launch_state;
  source public.source_authority_admission;
  migration_body bytea; expected_identity bytea; canonical_identity bytea; mutation bytea;
  receipt bytea; replay boolean; ts timestamptz:=transaction_timestamp();
begin
  if current_setting('role')<>'none' or session_user<>current_user
    or not exists(select 1 from pg_roles r where r.rolname=session_user and r.rolcanlogin
      and not r.rolinherit and not r.rolsuper and not r.rolcreaterole and not r.rolcreatedb
      and not r.rolreplication and not r.rolbypassrls
      and not exists(select 1 from pg_auth_members m where m.member=r.oid or m.roleid=r.oid)) then
    raise exception using errcode='42501',message='Compose inventory requires direct migrator login';
  end if;
  perform record_platform_internal.record_platform_projection_validate_header_v1(activation,1,18,532);
  perform record_platform_internal.record_platform_projection_validate_header_v1(rotation,2,21,508);
  deployment:=record_platform_internal.record_platform_projection_read_token_v1(activation,37,'dp-');
  perform record_platform_internal.record_platform_projection_read_token_v1(activation,105,'tm-');
  if record_platform_internal.record_platform_projection_read_token_v1(rotation,37,'dp-')<>deployment
    or record_platform_internal.record_platform_projection_read_profile_v1(activation,104)<>'postgres_sync'
    or record_platform_internal.record_platform_projection_read_profile_v1(rotation,104)<>'postgres_sync'
    or record_platform_internal.record_platform_projection_read_uint64_v1(activation,172)<>1
    or record_platform_internal.record_platform_projection_read_uint64_v1(activation,308)<>1
    or record_platform_internal.record_platform_projection_read_uint64_v1(activation,412)<>1
    or record_platform_internal.record_platform_projection_read_uint64_v1(activation,484)<>1
    or record_platform_internal.record_platform_projection_read_uint64_v1(activation,524)<>1
    or record_platform_internal.record_platform_projection_read_uint64_v1(rotation,172)<>1
    or substring(rotation from 181 for 32)<>substring(activation from 181 for 32)
    or record_platform_internal.record_platform_projection_read_uint64_v1(rotation,212)<>1
    or substring(rotation from 221 for 32)<>substring(activation from 493 for 32)
    or record_platform_internal.record_platform_projection_read_uint64_v1(rotation,252)<>1
    or substring(rotation from 261 for 32)<>substring(activation from 421 for 32)
    or record_platform_internal.record_platform_projection_read_uint64_v1(rotation,292)<>1
    or record_platform_internal.record_platform_projection_read_uint64_v1(rotation,300)<>1
    or substring(rotation from 309 for 32)<>substring(activation from 317 for 32)
    or record_platform_internal.record_platform_projection_read_uint64_v1(rotation,340)<>2
    or record_platform_internal.record_platform_projection_read_uint64_v1(rotation,380)<>2
    or record_platform_internal.record_platform_projection_read_uint64_v1(rotation,420)<>1
    or substring(rotation from 429 for 32)<>substring(activation from 421 for 32)
    or record_platform_internal.record_platform_projection_read_uint64_v1(rotation,460)<>1
    or record_platform_internal.record_platform_projection_read_uint64_v1(rotation,468)<>2 then
    raise exception using errcode='22023',message='invalid Compose inventory transition';
  end if;
  canonical_identity:=convert_to('{"version":2,"deployment_id":"'||deployment||'","project_id":"default","memberships":['
    ||'{"instance_id":"compose-center","instance_kind":"api","capability":"records.runtime","deployment_epoch":2,"fence_contract_version":1,"load_balancer_admitted":true,"queue_admitted":false},'
    ||'{"instance_id":"compose-processor","instance_kind":"worker","capability":"records.runtime","deployment_epoch":2,"fence_contract_version":1,"load_balancer_admitted":false,"queue_admitted":true}]}','UTF8');
  expected_identity:=record_platform_internal.digest(convert_to('HOUFENG-COMPOSE-RECORDS-AUTHORITY-IDENTITY-SET-V2','UTF8')
    ||decode('00','hex')||int4send(octet_length(canonical_identity))||canonical_identity,'sha256');
  mutation:=record_platform_internal.digest(convert_to('HOUFENG-COMPOSE-RECORDS-AUTHORITY-MEMBERSHIP-MUTATION-V2','UTF8')
    ||decode('00','hex')||int4send(96)||substring(activation from 181 for 32)||expected_identity
    ||substring(activation from 277 for 32),'sha256');
  if substring(rotation from 389 for 32)<>expected_identity
    or record_platform_internal.record_platform_projection_read_token_v1(rotation,105,'tm-')<>'tm-'||encode(mutation,'hex') then
    raise exception using errcode='22023',message='invalid Compose inventory identity or mutation';
  end if;
  lock table public.schema_migrations in share mode;
  select r.* into manifest from public.app_acl_manifest_head h
    join public.app_acl_manifest_revisions r using(manifest_revision,manifest_digest)
    where h.singleton for share of h;
  if manifest.manifest_revision is null or manifest.migrator_catalog_role<>session_user then
    raise exception using errcode='42501',message='Compose inventory migrator or manifest mismatch';
  end if;
  select convert_to('HOUFENG-APP-MIGRATION-SET-V1','UTF8')||
    string_agg(int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex'),''::bytea order by name collate "C")
    into migration_body from public.schema_migrations;
  if migration_body is distinct from manifest.canonical_migration_set
    or not exists(select 1 from public.schema_migrations where name='0081_record_deletion_successor.sql') then
    raise exception using errcode='55000',message='Compose inventory manifest migration ledger mismatch';
  end if;
  lock table public.source_authority_admission in share row exclusive mode nowait;
  lock table record_platform_internal.record_birth_lineage in share row exclusive mode nowait;
  lock table record_platform_internal.record_birth_launch_state in exclusive mode nowait;
  select * into launch from record_platform_internal.record_birth_launch_state where singleton for update;
  if exists(select 1 from public.source_authority_admission)
    or exists(select 1 from record_platform_internal.record_birth_lineage) then
    raise exception using errcode='42501',message='Compose inventory requires absent source and birth';
  end if;
  select * into state from public.deployment_contract_state where project_id='default' for update;
  if not found then raise exception using errcode='55000',message='Compose inventory contract missing'; end if;
  replay:=state.active_domain_identity_epoch=2;
  if not coalesce(replay,false) and coalesce(launch.opened,false) then
    raise exception using errcode='42501',message='Compose inventory transition requires closed launch';
  end if;
  if coalesce(replay,false) then
    if not exists(select 1 from record_platform_internal.compose_membership_transition
      where singleton and activation_command=activation and rotation_command=rotation
        and rotation_receipt=record_platform_internal.record_platform_projection_cas_receipt_v1(rotation)
        and record_platform_internal.compose_membership_matches_manifest(manifest_digest,migration_set_digest,
          manifest.manifest_digest,manifest.sorted_migration_set_digest)) then
      raise exception using errcode='55000',message='Compose inventory replay command mismatch';
    end if;
  elsif exists(select 1 from record_platform_internal.compose_membership_transition) then
    raise exception using errcode='55000',message='Compose inventory transition already recorded';
  end if;
  if not coalesce(replay,false) then
    perform public.record_platform_cas_contract_activation_projection(activation);
    perform public.record_platform_cas_domain_rotation_projection(rotation);
    select * into state from public.deployment_contract_state where project_id='default';
  end if;
  if state.deployment_id is distinct from deployment or state.active_profile is distinct from 'postgres_sync'
    or state.activation_sequence is distinct from 1
    or state.activation_mutation_id is distinct from record_platform_internal.record_platform_projection_read_token_v1(activation,105,'tm-')
    or state.activation_plan_digest is distinct from substring(activation from 213 for 32)
    or state.activation_authorization_artifact_digest is distinct from substring(activation from 245 for 32)
    or state.activation_bundle_digest is distinct from substring(activation from 277 for 32)
    or state.inventory_digest is distinct from substring(activation from 349 for 32)
    or state.approval_policy_digest is distinct from substring(activation from 381 for 32)
    or state.activation_adapter_policy_generation is distinct from 1
    or state.activation_adapter_policy_digest is distinct from substring(activation from 421 for 32)
    or state.drain_receipt_digest is distinct from substring(activation from 453 for 32)
    or state.activation_domain_identity_epoch is distinct from 1
    or state.activation_domain_identity_set_digest is distinct from substring(activation from 493 for 32)
    or state.active_adapter_policy_generation is distinct from 1
    or state.active_adapter_policy_digest is distinct from substring(rotation from 429 for 32)
    or state.active_domain_identity_epoch is distinct from 2
    or state.active_domain_identity_set_digest is distinct from expected_identity
    or state.witnessed_ledger_sequence is distinct from 2
    or state.witnessed_ledger_hash is distinct from substring(rotation from 349 for 32)
    or state.last_domain_identity_sequence is distinct from 2
    or state.last_domain_identity_entry_hash is distinct from substring(rotation from 349 for 32)
    or state.trust_revision is distinct from 2
    or state.trust_head_hash is distinct from substring(rotation from 477 for 32)
    or state.minimum_fence_contract_version is distinct from 1 then
    raise exception using errcode='55000',message='Compose inventory contract postcondition mismatch';
  end if;
  if coalesce(replay,false) and coalesce(launch.opened,false) then
    if launch.manifest_digest is distinct from manifest.manifest_digest then
      raise exception using errcode='42501',message='Compose inventory replay launch manifest mismatch';
    end if;
    perform record_platform_internal.record_birth_launch_validate(launch.center_binding,'center',source);
    perform record_platform_internal.record_birth_launch_validate(launch.processor_binding,'content-processor',source);
  end if;
  select * into center from public.deployment_membership where instance_id='compose-center' for update nowait;
  select * into processor from public.deployment_membership where instance_id='compose-processor' for update nowait;
  if exists(select 1 from public.deployment_membership where deployment_id=deployment and project_id='default'
      and instance_id not in ('compose-center','compose-processor')) then
    raise exception using errcode='55000',message='Compose inventory has foreign membership';
  end if;
  if coalesce(replay,false) then
    if (center.instance_id,center.deployment_id,center.project_id,center.instance_kind,center.capability,center.deployment_epoch,center.fence_contract_version)
      is distinct from ('compose-center',deployment,'default','api','records.runtime',2::bigint,1::bigint)
      or (processor.instance_id,processor.deployment_id,processor.project_id,processor.instance_kind,processor.capability,processor.deployment_epoch,processor.fence_contract_version)
      is distinct from ('compose-processor',deployment,'default','worker','records.runtime',2::bigint,1::bigint)
      or (center.load_balancer_admitted,center.queue_admitted,processor.load_balancer_admitted,processor.queue_admitted)
        not in ((false,false,false,false),(true,false,false,true)) then
      raise exception using errcode='55000',message='Compose inventory replay membership mismatch';
    end if;
  else
    if processor.instance_id is not null or (center.instance_id is not null and
      (center.deployment_id,center.project_id,center.instance_kind,center.capability,center.deployment_epoch,
       center.fence_contract_version,center.load_balancer_admitted,center.queue_admitted)
      is distinct from (deployment,'default','api','records.runtime',1::bigint,1::bigint,true,false)) then
      raise exception using errcode='55000',message='Compose inventory predecessor membership mismatch';
    end if;
    if center.instance_id is null then
      insert into public.deployment_membership(instance_id,deployment_id,project_id,instance_kind,capability,
        deployment_epoch,fence_contract_version,load_balancer_admitted,queue_admitted,heartbeat_expires_at,created_at,updated_at)
      values('compose-center',deployment,'default','api','records.runtime',2,1,false,false,ts+interval '90 seconds',ts,ts);
    else
      update public.deployment_membership set deployment_epoch=2,load_balancer_admitted=false,queue_admitted=false,
        heartbeat_expires_at=ts+interval '90 seconds',updated_at=ts where instance_id='compose-center';
    end if;
    insert into public.deployment_membership(instance_id,deployment_id,project_id,instance_kind,capability,
      deployment_epoch,fence_contract_version,load_balancer_admitted,queue_admitted,heartbeat_expires_at,created_at,updated_at)
    values('compose-processor',deployment,'default','worker','records.runtime',2,1,false,false,ts+interval '90 seconds',ts,ts);
    insert into record_platform_internal.compose_membership_transition
      (activation_command,rotation_command,rotation_receipt,manifest_digest,migration_set_digest)
      values(activation,rotation,record_platform_internal.record_platform_projection_cas_receipt_v1(rotation),
        manifest.manifest_digest,manifest.sorted_migration_set_digest);
  end if;
  select rotation_receipt into strict receipt from record_platform_internal.compose_membership_transition where singleton;
  return receipt;
exception when lock_not_available then
  raise exception using errcode='40001',message='Compose inventory busy; restart transaction';
end $$;
revoke all on function public.record_platform_compose_inventory_upgrade(bytea,bytea) from public;

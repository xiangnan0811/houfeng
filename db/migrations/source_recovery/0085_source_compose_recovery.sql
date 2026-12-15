-- This migration is installed only on an isolated, verified C84 source restore.
-- External W2 verification precedes these local, bootstrap-only transactions.
create table record_platform_internal.source_compose_recovery_anchor (
  singleton boolean primary key default true check (singleton),
  request jsonb not null,
  previous_identity jsonb not null,
  previous_admission jsonb not null,
  previous_launch jsonb not null,
  previous_manifest bytea not null check (octet_length(previous_manifest)=32),
  previous_migrations bytea not null check (octet_length(previous_migrations)=32)
);
create trigger source_compose_recovery_anchor_immutable before update or delete or truncate
  on record_platform_internal.source_compose_recovery_anchor for each statement
  execute function record_platform_internal.reject_immutable_mutation();

create table record_platform_internal.source_compose_recovery_stage (
  singleton boolean primary key default true check (singleton),
  request jsonb not null,
  manifest bytea not null check (octet_length(manifest)=32),
  migrations bytea not null check (octet_length(migrations)=32),
  launch_revision bigint not null check (launch_revision>0)
);
create trigger source_compose_recovery_stage_immutable before update or delete or truncate
  on record_platform_internal.source_compose_recovery_stage for each statement
  execute function record_platform_internal.reject_immutable_mutation();

create table record_platform_internal.source_compose_recovery_receipt (
  singleton boolean primary key default true check (singleton),
  admission jsonb not null,
  acknowledgement bytea not null check (octet_length(acknowledgement)=32)
);
create trigger source_compose_recovery_receipt_immutable before update or delete or truncate
  on record_platform_internal.source_compose_recovery_receipt for each statement
  execute function record_platform_internal.reject_immutable_mutation();

-- The participant commits the handoff digest and the measured successor in
-- the same transaction as the CLOSED namespace pointer. This row is excluded
-- from the digest itself and is later compared with W2's sealed digest.
create table record_platform_internal.source_compose_recovery_namespace (
  singleton boolean primary key default true check (singleton),
  recovery_id text not null,
  namespace_id uuid not null,
  incarnation_id uuid not null,
  request_id uuid not null,
  root_path text not null,
  provision_command bytea not null,
  handoff_digest bytea not null check (octet_length(handoff_digest)=32),
  foreign key(namespace_id,incarnation_id) references public.local_blob_namespace_incarnations(namespace_id,incarnation_id)
);
create trigger source_compose_recovery_namespace_immutable before update or delete or truncate
  on record_platform_internal.source_compose_recovery_namespace for each statement
  execute function record_platform_internal.reject_immutable_mutation();
revoke all on record_platform_internal.source_compose_recovery_namespace from public;

-- This mutable singleton is a boot-scoped consent to the immutable namespace
-- handoff. Only the bootstrap open transaction can seed or refresh it.
create table record_platform_internal.source_compose_recovery_boot (
  singleton boolean primary key default true check (singleton)
    references record_platform_internal.source_compose_recovery_namespace(singleton),
  live_boot uuid not null check (live_boot <> '00000000-0000-0000-0000-000000000000'::uuid)
);
revoke all on record_platform_internal.source_compose_recovery_boot from public;
revoke all on record_platform_internal.source_compose_recovery_anchor,
  record_platform_internal.source_compose_recovery_stage,
  record_platform_internal.source_compose_recovery_receipt from public;

create function record_platform_internal.source_compose_recovery_bootstrap()
returns void language plpgsql security definer set search_path=pg_catalog as $$
begin
  if current_setting('role')<>'none'
    or not exists(select 1 from pg_roles where rolname=session_user and oid=10 and rolsuper and rolcanlogin)
    or current_setting('server_version_num')::integer/10000<>16 or pg_is_in_recovery() then
    raise exception using errcode='42501',message='source recovery requires direct PG16 bootstrap';
  end if;
end $$;
revoke all on function record_platform_internal.source_compose_recovery_bootstrap() from public;

-- The request is the already authenticated W2 capture and binding. This local
-- transaction independently checks the old APP tuple and measures the new one.
create function record_platform_internal.source_compose_recovery_begin(request jsonb)
returns void language plpgsql security invoker set search_path=pg_catalog as $$
declare a record_platform_internal.source_compose_recovery_anchor;
  d public.record_platform_domain_identity; s public.source_authority_admission;
  l record_platform_internal.record_birth_launch_state; c record_platform_internal.compose_source_membership_c84;
  t record_platform_internal.compose_membership_transition; m public.app_acl_manifest_revisions;
  current_manifest public.app_acl_manifest_revisions; suffix bytea;
  old_app jsonb; new_app jsonb; witness jsonb; item text; system_id text; db_oid oid;
begin
  perform record_platform_internal.source_compose_recovery_bootstrap();
  if request is null or jsonb_typeof(request)<>'object'
    or not request ?& array['recovery_id','capture_id','deployment_id','capture_purpose','endpoint_digest','archive_manifest_digest',
      'archive_ciphertext_digest','stopped_writer_digest','inventory_digest','previous_manifest_digest',
      'prepare_high_water','prepare_count','prepare_digest','terminal_sequence','terminal_hash',
      'previous_application','target_application','witness','previous_generation','generation']
    or request-array['recovery_id','capture_id','deployment_id','capture_purpose','endpoint_digest','archive_manifest_digest',
      'archive_ciphertext_digest','stopped_writer_digest','inventory_digest','previous_manifest_digest',
      'prepare_high_water','prepare_count','prepare_digest','terminal_sequence','terminal_hash',
      'previous_application','target_application','witness','previous_generation','generation']<>'{}'::jsonb
    or coalesce(request->>'recovery_id','') !~ '^[a-z0-9_-]{1,128}$'
    or coalesce(request->>'deployment_id','') !~ '^dp-[0-9a-f]{64}$'
    or request->>'capture_purpose' is distinct from 'final_transfer'
    or coalesce(request->>'capture_id','') !~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' then
    raise exception using errcode='22023',message='invalid source recovery request';
  end if;
  foreach item in array array['endpoint_digest','archive_manifest_digest','archive_ciphertext_digest','stopped_writer_digest','inventory_digest','previous_manifest_digest','prepare_digest'] loop
    if coalesce(request->>item,'') !~ '^[0-9a-f]{64}$' or request->>item=repeat('0',64) then
      raise exception using errcode='22023',message='invalid source recovery digest';
    end if;
  end loop;
  if coalesce((request->>'prepare_high_water')::bigint,-1)<0
    or coalesce((request->>'prepare_count')::bigint,-1)<0
    or (request->>'prepare_count')::bigint>(request->>'prepare_high_water')::bigint
    or coalesce((request->>'terminal_sequence')::bigint,-1)<0
    or coalesce(request->>'terminal_hash','') !~ '^[0-9a-f]{64}$' then
    raise exception using errcode='22023',message='invalid source recovery capture inventory';
  end if;
  old_app:=request->'previous_application'; new_app:=request->'target_application'; witness:=request->'witness';
  foreach item in array array['previous_application','target_application','witness'] loop
    if jsonb_typeof(request->item)<>'object'
      or not (request->item) ?& array['id','system_identifier','database_oid','database_name','epoch']
      or (request->item)-array['id','system_identifier','database_oid','database_name','epoch']<>'{}'::jsonb
      or coalesce(request->item->>'id','') !~ '^rd-[0-9a-f]{64}$'
      or coalesce(request->item->>'system_identifier','') !~ '^[1-9][0-9]{0,19}$'
      or coalesce(request->item->>'database_name','') !~ '^[a-z][a-z0-9_]{0,62}$'
      or coalesce((request->item->>'database_oid')::bigint,0) not between 1 and 4294967295
      or coalesce((request->item->>'epoch')::bigint,0)<=0 then
      raise exception using errcode='22023',message='invalid source recovery physical identity';
    end if;
  end loop;
  if coalesce((request->>'previous_generation')::bigint,0)<>1
    or coalesce((request->>'generation')::bigint,0)<>2
    or old_app->>'id' is distinct from new_app->>'id'
    or (new_app->>'epoch')::bigint<>(old_app->>'epoch')::bigint+1
    or old_app->>'system_identifier'=new_app->>'system_identifier'
    or witness->>'system_identifier'=new_app->>'system_identifier' then
    raise exception using errcode='42501',message='source recovery generation or APP identity mismatch';
  end if;
  select system_identifier::text into strict system_id from pg_control_system();
  select oid into strict db_oid from pg_database where datname=current_database();
  if (new_app->>'system_identifier',new_app->>'database_oid',new_app->>'database_name')
      is distinct from (system_id,db_oid::text,current_database()::text) then
    raise exception using errcode='42501',message='source recovery target APP measurement mismatch';
  end if;
  lock table record_platform_internal.source_compose_recovery_anchor,
    public.record_platform_domain_identity, public.source_authority_admission,
    record_platform_internal.record_birth_launch_state in access exclusive mode;
  select * into a from record_platform_internal.source_compose_recovery_anchor where singleton;
  if found then
    if a.request is distinct from request or not exists(select 1 from public.record_platform_domain_identity x
      where x.domain_id=new_app->>'id' and x.identity_mode='postgres_system'
        and x.postgres_system_identifier=system_id and x.database_oid=db_oid
        and x.database_name=current_database() and x.identity_epoch=(new_app->>'epoch')::bigint)
      or not exists(select 1 from public.source_authority_admission x where x.singleton
        and x.recovery_id=request->>'recovery_id' and x.generation=(request->>'generation')::bigint
        and (to_jsonb(x)-array['mode','generation','recovery_id','coverage_seal','credential_manifest_digest','namespace_handoff_digest'])
          =(a.previous_admission-array['mode','generation','recovery_id','coverage_seal','credential_manifest_digest','namespace_handoff_digest'])) then
      raise exception using errcode='23505',message='source recovery exact begin replay mismatch';
    end if;
    return;
  end if;
  select * into strict d from public.record_platform_domain_identity;
  select * into strict s from public.source_authority_admission where singleton;
  select * into strict l from record_platform_internal.record_birth_launch_state where singleton;
  select * into strict c from record_platform_internal.compose_source_membership_c84 where singleton;
  select * into strict t from record_platform_internal.compose_membership_transition where singleton;
  select * into strict m from public.app_acl_manifest_revisions where manifest_digest=decode(request->>'previous_manifest_digest','hex');
  select r.* into strict current_manifest from public.app_acl_manifest_head h join public.app_acl_manifest_revisions r using(manifest_revision,manifest_digest) where h.singleton;
  select int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex') into suffix
    from public.schema_migrations where name='0085_source_compose_recovery.sql';
  if (d.domain_id,d.domain_kind,d.identity_mode,d.postgres_system_identifier,d.database_oid::text,d.database_name,d.identity_epoch)
      is distinct from (old_app->>'id','application','postgres_system',old_app->>'system_identifier',old_app->>'database_oid',old_app->>'database_name',(old_app->>'epoch')::bigint)
    or s.mode<>'closed' or s.generation<>1 or s.recovery_id is not null
    or s.deployment_id is distinct from request->>'deployment_id'
    or s.coverage_seal is not null or s.credential_manifest_digest is not null or s.namespace_handoff_digest is not null
    or (s.witness_domain_id,s.witness_system_identifier,s.witness_database_oid::text,s.witness_database_name,s.witness_identity_epoch)
      is distinct from (witness->>'id',witness->>'system_identifier',witness->>'database_oid',witness->>'database_name',(witness->>'epoch')::bigint)
    or c.source_admission is distinct from (to_jsonb(s)||'{"mode":"active"}'::jsonb)
    or c.current_manifest is distinct from m.manifest_digest or t.manifest_digest is distinct from m.manifest_digest
    or m.manifest_digest is distinct from decode(request->>'previous_manifest_digest','hex')
    or suffix is null or current_manifest.manifest_revision<>m.manifest_revision+1
    or current_manifest.previous_manifest_digest is distinct from m.manifest_digest
    or current_manifest.canonical_migration_set is distinct from m.canonical_migration_set||suffix
    or exists(select 1 from public.schema_migrations where name collate "C">'0084_compose_source_membership.sql' and name<>'0085_source_compose_recovery.sql')
    or t.migration_set_digest is distinct from m.sorted_migration_set_digest
    or t.rotation_receipt is distinct from record_platform_internal.record_platform_projection_cas_receipt_v1(t.rotation_command)
    or l.opened or (l.revision,l.manifest_digest,l.runtime_principal,l.worker_principal,l.center_binding,l.processor_binding)
      is distinct from (c.target_revision,c.current_manifest,c.runtime_principal,c.worker_principal,c.center_target,c.processor_target)
    or not exists(select 1 from public.deployment_contract_state x where x.project_id='default'
      and x.deployment_id=s.deployment_id and x.active_profile='postgres_sync' and x.active_domain_identity_epoch=2)
    or exists(select 1 from record_platform_internal.record_birth_lineage)
    or exists(select 1 from record_platform_internal.record_birth_keys)
    or exists(select 1 from record_platform_internal.record_birth_bindings)
    or exists(select 1 from record_platform_internal.record_birth_enabled) then
    raise exception using errcode='42501',message='source recovery requires exact closed C84 predecessor';
  end if;
  insert into record_platform_internal.source_compose_recovery_anchor(request,previous_identity,previous_admission,previous_launch,previous_manifest,previous_migrations)
    values(request,to_jsonb(d),to_jsonb(s),to_jsonb(l),m.manifest_digest,m.sorted_migration_set_digest);
  alter table public.record_platform_domain_identity disable trigger rp_domain_identity_immutable;
  update public.record_platform_domain_identity set postgres_system_identifier=system_id,
    database_oid=db_oid,database_name=current_database(),identity_epoch=(new_app->>'epoch')::bigint
    where domain_id=d.domain_id;
  alter table public.record_platform_domain_identity enable trigger rp_domain_identity_immutable;
  update public.source_authority_admission set generation=(request->>'generation')::bigint,
    recovery_id=request->>'recovery_id' where singleton;
end $$;
revoke all on function record_platform_internal.source_compose_recovery_begin(jsonb) from public;

create function record_platform_internal.source_compose_recovery_stage(request jsonb)
returns bigint language plpgsql security definer set search_path=pg_catalog as $$
declare a record_platform_internal.source_compose_recovery_anchor;
  st record_platform_internal.source_compose_recovery_stage;
  s public.source_authority_admission; l record_platform_internal.record_birth_launch_state;
  old_manifest public.app_acl_manifest_revisions; m public.app_acl_manifest_revisions;
  suffix bytea; item text; revision bigint; runtime_role name; worker_role name;
begin
  perform record_platform_internal.source_compose_recovery_bootstrap();
  if request is null or jsonb_typeof(request)<>'object'
    or not request ?& array['recovery_id','coverage_seal','credential_manifest_digest','namespace_handoff_digest','credential_commitments','center_binding','processor_binding']
    or request-array['recovery_id','coverage_seal','credential_manifest_digest','namespace_handoff_digest','credential_commitments','center_binding','processor_binding']<>'{}'::jsonb
    or jsonb_typeof(request->'credential_commitments')<>'object'
    or not (request->'credential_commitments') ?& array['runtime','admin','worker','migrator','authority']
    or (request->'credential_commitments')-array['runtime','admin','worker','migrator','authority']<>'{}'::jsonb then
    raise exception using errcode='22023',message='invalid source recovery stage';
  end if;
  foreach item in array array['coverage_seal','credential_manifest_digest','namespace_handoff_digest'] loop
    if coalesce(request->>item,'') !~ '^[0-9a-f]{64}$' or request->>item=repeat('0',64) then
      raise exception using errcode='22023',message='invalid source recovery stage digest';
    end if;
  end loop;
  foreach item in array array['runtime','admin','worker','migrator','authority'] loop
    if coalesce(request->'credential_commitments'->>item,'') !~ '^[0-9a-f]{64}$'
      or request->'credential_commitments'->>item=repeat('0',64) then
      raise exception using errcode='22023',message='invalid source recovery credential commitment';
    end if;
  end loop;
  if coalesce(request->>'center_binding','') !~ '^([0-9a-f]{2})+$'
    or coalesce(request->>'processor_binding','') !~ '^([0-9a-f]{2})+$' then
    raise exception using errcode='22023',message='invalid source recovery launch bytes';
  end if;
  lock table record_platform_internal.source_compose_recovery_anchor,
    record_platform_internal.source_compose_recovery_stage, public.source_authority_admission,
    public.source_application_principals, record_platform_internal.record_birth_launch_state in share row exclusive mode;
  select * into strict a from record_platform_internal.source_compose_recovery_anchor where singleton;
  select * into strict s from public.source_authority_admission where singleton for update;
  select * into strict l from record_platform_internal.record_birth_launch_state where singleton;
  select * into st from record_platform_internal.source_compose_recovery_stage where singleton;
  if request->>'recovery_id' is distinct from a.request->>'recovery_id'
    or s.recovery_id is distinct from request->>'recovery_id'
    or s.generation is distinct from (a.request->>'generation')::bigint then
    raise exception using errcode='42501',message='source recovery stage RID mismatch';
  end if;
  if st.singleton is not null then
    if st.request is distinct from request or st.launch_revision<>l.revision
      or st.manifest is distinct from l.manifest_digest
      or not exists(select 1 from public.app_acl_manifest_head h where h.singleton and h.manifest_digest=st.manifest)
      or s.coverage_seal is distinct from decode(request->>'coverage_seal','hex')
      or s.credential_manifest_digest is distinct from decode(request->>'credential_manifest_digest','hex')
      or s.namespace_handoff_digest is distinct from decode(request->>'namespace_handoff_digest','hex')
      or (select count(*) from public.source_application_principals p where p.generation=s.generation)<>5
      or exists(select 1 from public.source_application_principals p where p.generation=s.generation
        and p.credential_commitment is distinct from decode(request->'credential_commitments'->>p.purpose,'hex'))
      or l.center_binding is distinct from decode(request->>'center_binding','hex')
      or l.processor_binding is distinct from decode(request->>'processor_binding','hex') then
      raise exception using errcode='23505',message='source recovery exact stage replay mismatch';
    end if;
    return st.launch_revision;
  end if;
  if s.mode<>'closed' or l.opened
    or l.revision is distinct from (a.previous_launch->>'revision')::bigint
    or (select count(*) from public.source_application_principals where generation=(a.request->>'previous_generation')::bigint)<>5
    or exists(select 1 from public.source_application_principals p left join pg_roles r on r.rolname=p.principal
      where p.generation=(a.request->>'previous_generation')::bigint and
        (r.oid is null or r.rolcanlogin or r.rolsuper or r.rolinherit or r.rolcreaterole or r.rolcreatedb
         or r.rolreplication or r.rolbypassrls or exists(select 1 from pg_auth_members am where am.member=r.oid or am.roleid=r.oid))) then
    raise exception using errcode='42501',message='source recovery requires closed launch and LOGIN';
  end if;
  select * into strict old_manifest from public.app_acl_manifest_revisions where manifest_digest=a.previous_manifest;
  select r.* into strict m from public.app_acl_manifest_head h join public.app_acl_manifest_revisions r using(manifest_revision,manifest_digest) where h.singleton;
  select int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex') into suffix
    from public.schema_migrations where name='0085_source_compose_recovery.sql';
  if suffix is null or m.manifest_revision<>old_manifest.manifest_revision+1
    or m.previous_manifest_digest is distinct from a.previous_manifest
    or m.canonical_migration_set is distinct from old_manifest.canonical_migration_set||suffix
    or exists(select 1 from public.schema_migrations where name collate "C">'0084_compose_source_membership.sql' and name<>'0085_source_compose_recovery.sql') then
    raise exception using errcode='42501',message='source recovery manifest edge mismatch';
  end if;
  insert into public.source_application_principals(principal,generation,purpose,credential_commitment)
    select p.principal,s.generation,p.purpose,decode(request->'credential_commitments'->>p.purpose,'hex')
    from public.source_application_principals p where p.generation=(a.request->>'previous_generation')::bigint;
  update public.source_authority_admission set coverage_seal=decode(request->>'coverage_seal','hex'),
    credential_manifest_digest=decode(request->>'credential_manifest_digest','hex'),
    namespace_handoff_digest=decode(request->>'namespace_handoff_digest','hex') where singleton;
  select principal into strict runtime_role from public.source_application_principals where generation=s.generation and purpose='runtime';
  select principal into strict worker_role from public.source_application_principals where generation=s.generation and purpose='worker';
  revision:=record_platform_internal.record_birth_launch_stage(decode(request->>'center_binding','hex'),
    decode(request->>'processor_binding','hex'),runtime_role,worker_role,l.revision);
  insert into record_platform_internal.source_compose_recovery_stage(request,manifest,migrations,launch_revision)
    values(request,m.manifest_digest,m.sorted_migration_set_digest,revision);
  return revision;
end $$;
revoke all on function record_platform_internal.source_compose_recovery_stage(jsonb) from public;

-- Owned by the isolated target's bootstrap principal. Only a yes/no match to
-- the immutable recovery anchor is visible through guarded definer callers.
create function record_platform_internal.source_compose_recovery_physical_matches()
returns boolean language sql stable security definer set search_path=pg_catalog as $$
  select exists(select 1 from record_platform_internal.source_compose_recovery_anchor a
    join public.record_platform_domain_identity d on d.domain_id=a.request->'target_application'->>'id'
    join pg_database db on db.datname=current_database()
    cross join pg_control_system() control
    where d.domain_kind='application' and d.identity_mode='postgres_system'
      and d.postgres_system_identifier=control.system_identifier::text
      and d.postgres_system_identifier=a.request->'target_application'->>'system_identifier'
      and d.database_oid=db.oid and d.database_oid::text=a.request->'target_application'->>'database_oid'
      and d.database_name=db.datname and d.database_name=a.request->'target_application'->>'database_name'
      and d.identity_epoch=(a.request->'target_application'->>'epoch')::bigint
      and current_setting('server_version_num')::integer/10000=16 and not pg_is_in_recovery())
$$;
revoke all on function record_platform_internal.source_compose_recovery_physical_matches() from public;

create function record_platform_internal.source_compose_recovery_activate(rid text)
returns bytea language plpgsql security definer set search_path=pg_catalog as $$
declare a record_platform_internal.source_compose_recovery_anchor; st record_platform_internal.source_compose_recovery_stage;
  r record_platform_internal.source_compose_recovery_receipt; s public.source_authority_admission;
  l record_platform_internal.record_birth_launch_state; ack bytea;
begin
  perform record_platform_internal.source_compose_recovery_bootstrap();
  lock table record_platform_internal.source_compose_recovery_receipt, public.source_authority_admission,
    record_platform_internal.record_birth_launch_state in share row exclusive mode;
  select * into strict a from record_platform_internal.source_compose_recovery_anchor where singleton;
  select * into strict st from record_platform_internal.source_compose_recovery_stage where singleton;
  select * into strict s from public.source_authority_admission where singleton for update;
  select * into strict l from record_platform_internal.record_birth_launch_state where singleton;
  select * into r from record_platform_internal.source_compose_recovery_receipt where singleton;
  if rid is null or rid is distinct from a.request->>'recovery_id' or rid is distinct from s.recovery_id
    or s.generation is distinct from (a.request->>'generation')::bigint
    or (to_jsonb(s)-array['mode','generation','recovery_id','coverage_seal','credential_manifest_digest','namespace_handoff_digest'])
      is distinct from (a.previous_admission-array['mode','generation','recovery_id','coverage_seal','credential_manifest_digest','namespace_handoff_digest'])
    or not record_platform_internal.source_compose_recovery_physical_matches()
    or exists(select 1 from record_platform_internal.record_birth_lineage)
    or exists(select 1 from record_platform_internal.record_birth_keys)
    or exists(select 1 from record_platform_internal.record_birth_bindings)
    or exists(select 1 from record_platform_internal.record_birth_enabled)
    or s.coverage_seal is distinct from decode(st.request->>'coverage_seal','hex')
    or s.credential_manifest_digest is distinct from decode(st.request->>'credential_manifest_digest','hex')
    or s.namespace_handoff_digest is distinct from decode(st.request->>'namespace_handoff_digest','hex')
    or l.revision is distinct from st.launch_revision or l.manifest_digest is distinct from st.manifest
    or l.center_binding is distinct from decode(st.request->>'center_binding','hex')
    or l.processor_binding is distinct from decode(st.request->>'processor_binding','hex') then
    raise exception using errcode='42501',message='source recovery activation facts changed';
  end if;
  if r.singleton is not null then
    if s.mode<>'active' or r.admission is distinct from to_jsonb(s)
      or r.acknowledgement is distinct from record_platform_internal.digest(convert_to('HOUFENG-SOURCE-APP-ACTIVE-V1','UTF8')||convert_to(r.admission::text,'UTF8'),'sha256') then
      raise exception using errcode='23505',message='source recovery activation replay mismatch';
    end if;
    return r.acknowledgement;
  end if;
  if s.mode<>'closed' or l.opened or (select count(*) from public.source_application_principals where generation=s.generation)<>5
    or exists(select 1 from public.source_application_principals p left join pg_roles x on x.rolname=p.principal
      where p.generation=s.generation and (x.oid is null or x.rolcanlogin
        or p.credential_commitment is distinct from decode(st.request->'credential_commitments'->>p.purpose,'hex'))) then
    raise exception using errcode='42501',message='source recovery activation requires closed LOGIN and launch';
  end if;
  update public.source_authority_admission set mode='active' where singleton returning * into s;
  ack:=record_platform_internal.digest(convert_to('HOUFENG-SOURCE-APP-ACTIVE-V1','UTF8')||convert_to(to_jsonb(s)::text,'UTF8'),'sha256');
  insert into record_platform_internal.source_compose_recovery_receipt(admission,acknowledgement) values(to_jsonb(s),ack);
  return ack;
end $$;
revoke all on function record_platform_internal.source_compose_recovery_activate(text) from public;

-- The caller verifies the complete W2 chain; APP independently reconstructs
-- the terminal bytes from its immutable barrier and the captured W2 identity.
create function record_platform_internal.source_compose_recovery_install_pin(rid text, retirement text,
  origin_generation bigint, barrier bytea, canonical bytea, terminal_hash bytea, terminal_sequence bigint)
returns void language plpgsql security definer set search_path=pg_catalog as $$
declare a record_platform_internal.source_compose_recovery_anchor; s public.source_authority_admission;
  b public.source_retirement_barriers; old public.source_retirement_pins; w jsonb; expected bytea; previous bytea;
begin
  perform record_platform_internal.source_compose_recovery_bootstrap();
  select * into strict a from record_platform_internal.source_compose_recovery_anchor where singleton;
  select * into strict s from public.source_authority_admission where singleton for update;
  if rid is null or rid is distinct from a.request->>'recovery_id' or rid is distinct from s.recovery_id
    or s.mode<>'closed' or s.generation is distinct from (a.request->>'generation')::bigint
    or canonical is null or octet_length(canonical) not between 1 and 65536
    or terminal_hash is null or octet_length(terminal_hash)<>32 or coalesce(terminal_sequence,0)<=0
    or terminal_sequence>(a.request->>'terminal_sequence')::bigint then
    raise exception using errcode='42501',message='source recovery pin requires exact closed RID';
  end if;
  perform pg_advisory_xact_lock(1213154899,1);
  select * into strict b from public.source_retirement_barriers where retirement_id=retirement;
  if b.barrier_digest is distinct from barrier or b.origin_generation is distinct from origin_generation
    or b.deployment_id is distinct from s.deployment_id then
    raise exception using errcode='42501',message='source recovery pin barrier mismatch';
  end if;
  w:=a.request->'witness'; previous:=substring(canonical from octet_length(canonical)-31 for 32);
  expected:=record_platform_internal.source_retirement_field(convert_to('HOUFENG-SOURCE-TERMINAL-V2','UTF8'))
    ||int4send(2)||record_platform_internal.source_retirement_field(convert_to(w->>'id','UTF8'))
    ||record_platform_internal.source_retirement_field(convert_to(w->>'system_identifier','UTF8'))
    ||oidsend((w->>'database_oid')::oid)||record_platform_internal.source_retirement_field(convert_to(w->>'database_name','UTF8'))
    ||int8send((w->>'epoch')::bigint)||record_platform_internal.source_retirement_field(convert_to(b.deployment_id,'UTF8'))
    ||record_platform_internal.source_retirement_field(convert_to(b.project_id,'UTF8'))
    ||record_platform_internal.source_retirement_field(convert_to(b.source_kind,'UTF8'))
    ||record_platform_internal.source_retirement_field(convert_to(b.source_id,'UTF8'))
    ||record_platform_internal.source_retirement_field(convert_to(b.retirement_id,'UTF8'))
    ||int8send(b.origin_generation)||record_platform_internal.source_retirement_field(b.barrier_digest)
    ||record_platform_internal.source_retirement_field(b.last_live)||record_platform_internal.source_retirement_field(b.final_floor)
    ||int8send(terminal_sequence)||record_platform_internal.source_retirement_field(previous);
  if canonical is distinct from expected or record_platform_internal.digest(canonical,'sha256') is distinct from terminal_hash
    or ((terminal_sequence=1) is distinct from (previous=decode(repeat('00',32),'hex')))
    or (terminal_sequence=(a.request->>'terminal_sequence')::bigint and terminal_hash is distinct from decode(a.request->>'terminal_hash','hex')) then
    raise exception using errcode='42501',message='source recovery canonical terminal mismatch';
  end if;
  select * into old from public.source_retirement_pins where retirement_id=retirement and installed_generation=s.generation;
  if found then
    if (old.origin_generation,old.barrier_digest,old.canonical_terminal,old.terminal_hash,old.terminal_sequence)
      is distinct from (origin_generation,barrier,canonical,terminal_hash,terminal_sequence) then
      raise exception using errcode='23505',message='source recovery pin replay mismatch';
    end if;
    return;
  end if;
  insert into public.source_retirement_pins(project_id,source_kind,source_id,installed_generation,
    retirement_id,origin_generation,barrier_digest,canonical_terminal,terminal_hash,terminal_sequence)
    values(b.project_id,b.source_kind,b.source_id,s.generation,retirement,origin_generation,barrier,canonical,terminal_hash,terminal_sequence);
end $$;
revoke all on function record_platform_internal.source_compose_recovery_install_pin(text,text,bigint,bytea,bytea,bytea,bigint) from public;

create function record_platform_internal.source_compose_recovery_matches()
returns boolean language sql stable security definer set search_path=pg_catalog as $$
  select exists(select 1 from record_platform_internal.source_compose_recovery_anchor a
    join record_platform_internal.source_compose_recovery_stage st using(singleton)
    join record_platform_internal.source_compose_recovery_receipt r using(singleton)
    join public.source_authority_admission s using(singleton)
    join record_platform_internal.record_birth_launch_state l using(singleton)
    join public.app_acl_manifest_head h using(singleton)
    join public.record_platform_domain_identity d on d.domain_id=a.request->'target_application'->>'id'
    join record_platform_internal.compose_membership_transition t using(singleton)
    join record_platform_internal.compose_source_membership_c84 c using(singleton)
    join record_platform_internal.source_compose_recovery_namespace np using(singleton)
    join record_platform_internal.source_compose_recovery_boot boot using(singleton)
    join public.local_blob_namespaces n on n.namespace_id=np.namespace_id
    where s.mode='active' and s.recovery_id=a.request->>'recovery_id'
      and s.generation=(a.request->>'generation')::bigint and r.admission=to_jsonb(s)
      and (to_jsonb(s)-array['mode','generation','recovery_id','coverage_seal','credential_manifest_digest','namespace_handoff_digest'])
        =(a.previous_admission-array['mode','generation','recovery_id','coverage_seal','credential_manifest_digest','namespace_handoff_digest'])
      and record_platform_internal.source_compose_recovery_physical_matches()
      and not exists(select 1 from record_platform_internal.record_birth_lineage)
      and not exists(select 1 from record_platform_internal.record_birth_keys)
      and not exists(select 1 from record_platform_internal.record_birth_bindings)
      and not exists(select 1 from record_platform_internal.record_birth_enabled)
      and r.acknowledgement=record_platform_internal.digest(convert_to('HOUFENG-SOURCE-APP-ACTIVE-V1','UTF8')||convert_to(r.admission::text,'UTF8'),'sha256')
      and d.domain_kind='application' and d.identity_mode='postgres_system'
      and d.postgres_system_identifier=a.request->'target_application'->>'system_identifier'
      and d.database_oid::text=a.request->'target_application'->>'database_oid'
      and d.database_name=a.request->'target_application'->>'database_name'
      and d.identity_epoch=(a.request->'target_application'->>'epoch')::bigint
      and d.database_oid=(select oid from pg_database where datname=current_database())
      and d.database_name=current_database()
      and c.current_manifest=a.previous_manifest and t.manifest_digest=a.previous_manifest
      and t.migration_set_digest=a.previous_migrations
      and t.rotation_receipt=record_platform_internal.record_platform_projection_cas_receipt_v1(t.rotation_command)
      and h.manifest_digest=st.manifest and l.manifest_digest=st.manifest and l.opened
      and l.revision=st.launch_revision and l.center_binding=decode(st.request->>'center_binding','hex')
      and l.processor_binding=decode(st.request->>'processor_binding','hex')
      and l.runtime_principal=(a.previous_launch->>'runtime_principal')::name
      and l.worker_principal=(a.previous_launch->>'worker_principal')::name
      and s.coverage_seal=decode(st.request->>'coverage_seal','hex')
      and s.credential_manifest_digest=decode(st.request->>'credential_manifest_digest','hex')
      and s.namespace_handoff_digest=decode(st.request->>'namespace_handoff_digest','hex')
      and np.recovery_id=s.recovery_id and np.handoff_digest=s.namespace_handoff_digest
      and n.current_incarnation_id=np.incarnation_id and n.provision_request_id=np.request_id
      and n.provision_command=np.provision_command and n.root_path=np.root_path
      and n.source_recovery_id=np.recovery_id and n.admission_state='active' and n.admitted_at is not null
      and (select count(*) from public.local_blob_namespaces)=1
      and (select count(*) from public.source_application_principals p where p.generation=s.generation)=5
      and not exists(select 1 from public.source_application_principals p where p.generation=s.generation
        and p.credential_commitment is distinct from decode(st.request->'credential_commitments'->>p.purpose,'hex')))
$$;
revoke all on function record_platform_internal.source_compose_recovery_matches() from public;

-- The retained membership matcher is owned by the manifest migrator, while
-- these recovery facts are bootstrap-owned and remain inaccessible to it.
create function record_platform_internal.source_compose_recovery_manifest_matches(
  original_manifest bytea, original_migrations bytea, current_manifest bytea, current_migrations bytea)
returns boolean language sql stable security definer set search_path=pg_catalog as $$
  select exists(select 1 from record_platform_internal.source_compose_recovery_anchor a
    join record_platform_internal.source_compose_recovery_stage st using(singleton)
    where a.previous_manifest=$1 and a.previous_migrations=$2
      and st.manifest=$3 and st.migrations=$4 and record_platform_internal.source_compose_recovery_matches())
$$;
revoke all on function record_platform_internal.source_compose_recovery_manifest_matches(bytea,bytea,bytea,bytea) from public;

create function public.source_compose_recovery_admit(uuid)
returns boolean language sql stable security definer set search_path=pg_catalog as $$
  select current_setting('role')='none' and exists(select 1 from public.source_authority_admission s
    join public.source_application_principals p on p.generation=s.generation
    join pg_roles r on r.rolname=p.principal
    where s.singleton and p.principal=session_user and p.purpose in ('runtime','worker')
      and r.rolcanlogin and not r.rolsuper and not r.rolinherit and not r.rolcreaterole and not r.rolcreatedb
      and not r.rolreplication and not r.rolbypassrls
      and not exists(select 1 from pg_auth_members m where m.member=r.oid or m.roleid=r.oid))
    and exists(select 1 from record_platform_internal.source_compose_recovery_boot b where b.singleton and b.live_boot=$1)
    and record_platform_internal.source_compose_recovery_matches()
$$;
revoke all on function public.source_compose_recovery_admit(uuid) from public;

create function public.source_compose_recovery_boot_matches(text,uuid)
returns boolean language sql stable security definer set search_path=pg_catalog as $$
  select current_setting('role')='none' and exists(select 1 from public.source_authority_admission s
    join public.source_application_principals p on p.generation=s.generation
    join pg_roles r on r.rolname=p.principal
    join record_platform_internal.source_compose_recovery_namespace n using(singleton)
    join record_platform_internal.source_compose_recovery_boot b using(singleton)
    where s.singleton and s.recovery_id=$1
      and n.recovery_id=s.recovery_id and b.live_boot=$2
      and p.principal=session_user and p.purpose in ('runtime','admin')
      and r.rolcanlogin and not r.rolsuper and not r.rolinherit and not r.rolcreaterole and not r.rolcreatedb
      and not r.rolreplication and not r.rolbypassrls
      and not exists(select 1 from pg_auth_members m where m.member=r.oid or m.roleid=r.oid))
    and record_platform_internal.source_compose_recovery_matches()
$$;
revoke all on function public.source_compose_recovery_boot_matches(text,uuid) from public;

create function record_platform_internal.source_compose_recovery_read()
returns table(anchor jsonb, stage jsonb, receipt jsonb)
language plpgsql stable security definer set search_path=pg_catalog as $$
begin
  perform record_platform_internal.source_compose_recovery_bootstrap();
  return query select to_jsonb(a),to_jsonb(st),to_jsonb(r)
    from record_platform_internal.source_compose_recovery_anchor a
    left join record_platform_internal.source_compose_recovery_stage st using(singleton)
    left join record_platform_internal.source_compose_recovery_receipt r using(singleton);
end $$;
revoke all on function record_platform_internal.source_compose_recovery_read() from public;

create function record_platform_internal.source_compose_recovery_open(rid text, revision bigint, live_boot uuid)
returns void language plpgsql security definer set search_path=pg_catalog as $$
declare stored_boot uuid; launch_open boolean;
begin
  perform record_platform_internal.source_compose_recovery_bootstrap();
  if live_boot is null or live_boot='00000000-0000-0000-0000-000000000000'::uuid then
    raise exception using errcode='22023',message='source recovery open requires a live boot UUID';
  end if;
  lock table public.source_authority_admission,public.record_platform_domain_identity,
    public.local_blob_namespaces,record_platform_internal.record_birth_launch_state,
    record_platform_internal.source_compose_recovery_anchor,record_platform_internal.source_compose_recovery_stage,
    record_platform_internal.source_compose_recovery_receipt,record_platform_internal.source_compose_recovery_namespace,
    record_platform_internal.source_compose_recovery_boot in share row exclusive mode;
  if not exists(select 1 from record_platform_internal.source_compose_recovery_anchor a
    join record_platform_internal.source_compose_recovery_stage st using(singleton)
    join record_platform_internal.source_compose_recovery_receipt r using(singleton)
    join record_platform_internal.source_compose_recovery_namespace p using(singleton)
    join public.source_authority_admission s using(singleton)
    join public.local_blob_namespaces n on n.namespace_id=p.namespace_id
    where a.request->>'recovery_id'=rid and st.launch_revision=revision
      and p.recovery_id=rid and s.recovery_id=rid and s.mode='active'
      and p.handoff_digest=s.namespace_handoff_digest
      and p.handoff_digest=decode(st.request->>'namespace_handoff_digest','hex')
      and n.current_incarnation_id=p.incarnation_id and n.provision_request_id=p.request_id
      and n.provision_command=p.provision_command and n.root_path=p.root_path
      and n.source_recovery_id=rid and (select count(*) from public.local_blob_namespaces)=1
      and ((n.admission_state='closed' and n.admitted_at is null)
        or (n.admission_state='active' and n.admitted_at is not null))) then
    raise exception using errcode='42501',message='source recovery open namespace or RID mismatch';
  end if;
  select opened into strict launch_open from record_platform_internal.record_birth_launch_state where singleton for update;
  select b.live_boot into stored_boot from record_platform_internal.source_compose_recovery_boot b where b.singleton for update;
  if launch_open and stored_boot is distinct from live_boot then
    raise exception using errcode='42501',message='source recovery boot refresh requires a closed launch';
  end if;
  insert into record_platform_internal.source_compose_recovery_boot(singleton,live_boot) values(true,$3)
    on conflict(singleton) do update set live_boot=excluded.live_boot where source_compose_recovery_boot.live_boot is distinct from excluded.live_boot;
  update public.local_blob_namespaces set admission_state='active',admitted_at=clock_timestamp()
    where source_recovery_id=rid and admission_state='closed';
  perform record_platform_internal.record_birth_launch_open(revision);
  if not record_platform_internal.source_compose_recovery_matches() then
    raise exception using errcode='42501',message='source recovery open facts changed';
  end if;
end $$;
revoke all on function record_platform_internal.source_compose_recovery_open(text,bigint,uuid) from public;

create function public.source_compose_recovery_status(uuid)
returns table(application_domain_id text, application_system_identifier text, application_database_oid oid,
  application_database_name text, application_identity_epoch bigint,
  witness_domain_id text, witness_system_identifier text, witness_database_oid oid,
  witness_database_name text, witness_identity_epoch bigint, recovery_id text, generation bigint,
  manifest_digest bytea, credential_manifest_digest bytea, launch_revision bigint, activation_digest bytea)
language plpgsql stable security definer set search_path=pg_catalog as $$
begin
  if current_setting('role')<>'none' or session_user<>'houfeng_records_authority'
    or not exists(select 1 from public.source_authority_admission s
      join public.source_application_principals p on p.generation=s.generation
      join pg_roles x on x.rolname=p.principal
      where s.singleton and p.principal=session_user and p.purpose='authority'
        and x.rolcanlogin and not x.rolsuper and not x.rolinherit and not x.rolcreaterole and not x.rolcreatedb
        and not x.rolreplication and not x.rolbypassrls
        and not exists(select 1 from pg_auth_members m where m.member=x.oid or m.roleid=x.oid))
    or not exists(select 1 from record_platform_internal.source_compose_recovery_boot b where b.singleton and b.live_boot=$1)
    or not record_platform_internal.source_compose_recovery_matches() then
    raise exception using errcode='42501',message='source recovery status requires exact active authority';
  end if;
  return query select d.domain_id,d.postgres_system_identifier,d.database_oid,d.database_name,d.identity_epoch,
    s.witness_domain_id,s.witness_system_identifier,s.witness_database_oid,s.witness_database_name,s.witness_identity_epoch,
    s.recovery_id,s.generation,st.manifest,s.credential_manifest_digest,st.launch_revision,r.acknowledgement
    from record_platform_internal.source_compose_recovery_anchor a
    join public.record_platform_domain_identity d on d.domain_id=a.request->'target_application'->>'id'
    join public.source_authority_admission s using(singleton)
    join record_platform_internal.source_compose_recovery_stage st using(singleton)
    join record_platform_internal.source_compose_recovery_receipt r using(singleton);
end $$;
revoke all on function public.source_compose_recovery_status(uuid) from public;

-- Preserve every existing matcher route and append only the exact recovered
-- anchor. The C84 signed transition remains immutable and keeps epoch two.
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
  ) or record_platform_internal.source_compose_recovery_manifest_matches($1,$2,$3,$4),false)
$$;
revoke all on function record_platform_internal.compose_membership_matches_manifest(bytea,bytea,bytea,bytea) from public;

do $migration$
declare definition text; changed text;
begin
  definition:=pg_get_functiondef('public.record_platform_compose_membership_heartbeat_v2(bytea)'::regprocedure);
  changed:=replace(definition,
    $old$or not exists(select 1 from record_platform_internal.compose_source_membership_c84 s
      where s.singleton and s.current_manifest=manifest and s.source_admission=to_jsonb(source)
        and s.runtime_principal=launch.runtime_principal and s.worker_principal=launch.worker_principal
        and launch.revision=s.target_revision and launch.center_binding=s.center_target
        and launch.processor_binding=s.processor_target
        and exists(select 1 from record_platform_internal.compose_membership_transition t
          where t.singleton and t.manifest_digest=s.current_manifest))$old$,
    $new$or (not exists(select 1 from record_platform_internal.compose_source_membership_c84 s
      where s.singleton and s.current_manifest=manifest and s.source_admission=to_jsonb(source)
        and s.runtime_principal=launch.runtime_principal and s.worker_principal=launch.worker_principal
        and launch.revision=s.target_revision and launch.center_binding=s.center_target
        and launch.processor_binding=s.processor_target
        and exists(select 1 from record_platform_internal.compose_membership_transition t
          where t.singleton and t.manifest_digest=s.current_manifest))
      and not record_platform_internal.source_compose_recovery_matches())$new$);
  if changed=definition then raise exception 'source recovery heartbeat source predecessor mismatch'; end if;
  execute changed;
end $migration$;
revoke all on function public.record_platform_compose_membership_heartbeat_v2(bytea) from public;

-- Physical observations belong to the copied incarnation. They do not alter
-- the original write, dispatch, return, cleanup, or quota facts.
create table record_platform_internal.source_compose_recovery_obligation_map (
  recovery_id text not null,
  namespace_id uuid not null,
  previous_incarnation_id uuid not null,
  source_incarnation_id uuid not null,
  incarnation_id uuid not null,
  obligation_id text not null references public.record_write_obligations(obligation_id) on delete restrict,
  dispatch_id uuid,
  canonical_key text not null check (canonical_key ~ '^sha256/[0-9a-f]{64}$'),
  temporary_key text not null check (temporary_key='sha256/.blob-tmp-'||obligation_id),
  sha256_digest bytea not null check (octet_length(sha256_digest)=32),
  size_bytes bigint not null check (size_bytes>=0),
  observations jsonb not null check (jsonb_typeof(observations)='array'),
  primary key(recovery_id,namespace_id,incarnation_id,obligation_id),
  foreign key(namespace_id,previous_incarnation_id) references public.local_blob_namespace_incarnations(namespace_id,incarnation_id) on delete restrict,
  foreign key(namespace_id,source_incarnation_id) references public.local_blob_namespace_incarnations(namespace_id,incarnation_id) on delete restrict,
  foreign key(namespace_id,incarnation_id) references public.local_blob_namespace_incarnations(namespace_id,incarnation_id) on delete restrict,
  check (previous_incarnation_id<>incarnation_id)
);
create trigger source_compose_recovery_obligation_map_immutable before update or delete or truncate
  on record_platform_internal.source_compose_recovery_obligation_map for each statement
  execute function record_platform_internal.reject_immutable_mutation();
revoke all on record_platform_internal.source_compose_recovery_obligation_map from public;

create function record_platform_internal.source_compose_recovery_map_obligations(
  rid text, namespace uuid, previous_incarnation uuid, successor_incarnation uuid, observations jsonb)
returns void language plpgsql security invoker set search_path=pg_catalog as $$
declare item jsonb; o public.record_write_obligations; expected jsonb; existing record;
begin
  perform record_platform_internal.source_compose_recovery_bootstrap();
  if jsonb_typeof(observations) is distinct from 'array' or previous_incarnation=successor_incarnation
    or not exists(select 1 from record_platform_internal.source_compose_recovery_anchor a
      join public.source_authority_admission s on s.singleton
      join public.local_blob_namespaces n on n.namespace_id=namespace
      where a.request->>'recovery_id'=rid and s.recovery_id=rid and s.mode='closed'
        and s.generation=(a.request->>'generation')::bigint
        and n.current_incarnation_id in (previous_incarnation,successor_incarnation)
        and ((n.current_incarnation_id=previous_incarnation and n.source_recovery_id is null and n.admission_state='active')
          or (n.current_incarnation_id=successor_incarnation and n.source_recovery_id=rid and n.admission_state='closed')))
    or not record_platform_internal.source_compose_recovery_physical_matches()
    or not exists(select 1 from public.local_blob_namespace_incarnations i where i.namespace_id=namespace and i.incarnation_id=successor_incarnation) then
    raise exception using errcode='42501',message='source recovery obligation mapping authority unavailable';
  end if;
  if exists(select 1 from public.record_write_obligations w where w.namespace_id=namespace
    and (w.cleanup_completed_at is null or exists(select 1 from public.local_blob_gc_obligations l
      join public.blob_gc_deletions g using(deletion_id) where l.obligation_id=w.obligation_id and g.deletion_state<>'completed')
      or (exists(select 1 from public.blob_gc_deletions g where g.namespace_id=w.namespace_id and g.blob_key=w.canonical_key and g.deletion_state<>'completed')
        and (w.incarnation_id=previous_incarnation or exists(select 1 from public.local_blob_restore_provenance p
          where p.namespace_id=w.namespace_id and p.incarnation_id=previous_incarnation and p.obligation_id=w.obligation_id
            and p.source_incarnation_id=w.incarnation_id and p.canonical_key=w.canonical_key and p.object_version=w.object_version))))
    and (w.backend_kind<>'local' or w.temporary_key is distinct from 'sha256/.blob-tmp-'||w.obligation_id
      or not (w.incarnation_id=previous_incarnation or exists(select 1 from public.local_blob_restore_provenance p
        where p.namespace_id=w.namespace_id and p.incarnation_id=previous_incarnation and p.obligation_id=w.obligation_id
          and p.source_incarnation_id=w.incarnation_id and p.canonical_key=w.canonical_key and p.object_version=w.object_version)))) then
    raise exception using errcode='55000',message='source recovery has unbounded write responsibility';
  end if;
  if exists(select 1 from public.record_write_obligations w where w.namespace_id=namespace and w.dispatched_at is not null
    and (w.cleanup_completed_at is null or exists(select 1 from public.local_blob_gc_obligations l
      join public.blob_gc_deletions g using(deletion_id) where l.obligation_id=w.obligation_id and g.deletion_state<>'completed')
      or (exists(select 1 from public.blob_gc_deletions g where g.namespace_id=w.namespace_id and g.blob_key=w.canonical_key and g.deletion_state<>'completed')
        and (w.incarnation_id=previous_incarnation or exists(select 1 from public.local_blob_restore_provenance p
          where p.namespace_id=w.namespace_id and p.incarnation_id=previous_incarnation and p.obligation_id=w.obligation_id
            and p.source_incarnation_id=w.incarnation_id and p.canonical_key=w.canonical_key and p.object_version=w.object_version))))
    and not exists(select 1 from public.local_blob_key_anchors prior
      join public.local_blob_key_anchors successor on successor.namespace_id=prior.namespace_id
        and successor.incarnation_id=successor_incarnation and successor.canonical_key=prior.canonical_key
        and successor.lock_nonce=prior.lock_nonce
      where prior.namespace_id=namespace and prior.incarnation_id=previous_incarnation and prior.canonical_key=w.canonical_key)) then
    raise exception using errcode='55000',message='source recovery obligation anchor unavailable';
  end if;
  for item in select value from jsonb_array_elements(observations) loop
    if jsonb_typeof(item)<>'object' or not item ?& array['ObligationID','Temporary','Hardlinked','SizeBytes','SHA256','Device','Inode']
      or item-array['ObligationID','Temporary','Hardlinked','SizeBytes','SHA256','Device','Inode']<>'{}'::jsonb
      or jsonb_typeof(item->'Temporary')<>'boolean' or jsonb_typeof(item->'Hardlinked')<>'boolean'
      or jsonb_typeof(item->'SHA256')<>'array' or jsonb_array_length(item->'SHA256')<>32
      or exists(select 1 from jsonb_array_elements(item->'SHA256') b where jsonb_typeof(b)<>'number' or (b::text)::integer not between 0 and 255)
      or (item->>'SizeBytes')::bigint<0 or (item->>'Inode')::bigint<=0
      or not exists(select 1 from public.local_blob_namespace_incarnations i where i.namespace_id=namespace
        and i.incarnation_id=successor_incarnation and i.filesystem_device=(item->>'Device')::bigint)
      or not exists(select 1 from public.record_write_obligations w where w.namespace_id=namespace
        and w.obligation_id=item->>'ObligationID' and w.dispatched_at is not null
        and (w.cleanup_completed_at is null or exists(select 1 from public.local_blob_gc_obligations l
          join public.blob_gc_deletions g using(deletion_id) where l.obligation_id=w.obligation_id and g.deletion_state<>'completed')
          or exists(select 1 from public.blob_gc_deletions g where g.namespace_id=w.namespace_id
            and g.blob_key=w.canonical_key and g.deletion_state<>'completed'))
        and (w.incarnation_id=previous_incarnation or exists(select 1 from public.local_blob_restore_provenance p
          where p.namespace_id=w.namespace_id and p.incarnation_id=previous_incarnation and p.obligation_id=w.obligation_id
            and p.source_incarnation_id=w.incarnation_id and p.canonical_key=w.canonical_key and p.object_version=w.object_version))) then
      raise exception using errcode='22023',message='invalid source recovery physical observation';
    end if;
    if not (item->>'Temporary')::boolean and not exists(select 1 from public.record_write_obligations w
      where w.obligation_id=item->>'ObligationID' and w.size_bytes=(item->>'SizeBytes')::bigint
        and w.sha256_digest=(select decode(string_agg(lpad(to_hex((b.value::text)::integer),2,'0'),'' order by b.ordinality),'hex')
          from jsonb_array_elements(item->'SHA256') with ordinality b(value,ordinality))) then
      raise exception using errcode='55000',message='source recovery final content mismatch';
    end if;
  end loop;
  if exists(select 1 from jsonb_array_elements(observations) a, jsonb_array_elements(observations) b
    where a.value->>'ObligationID'=b.value->>'ObligationID'
      and a.value->>'Temporary'=b.value->>'Temporary' and a.value<>b.value)
    or (select count(*) from jsonb_array_elements(observations))<>(select count(distinct (x.value->>'ObligationID',x.value->>'Temporary')) from jsonb_array_elements(observations) x)
    or exists(select 1 from jsonb_array_elements(observations) a join jsonb_array_elements(observations) b
      on a.value->>'ObligationID'=b.value->>'ObligationID' and a.value->>'Temporary'='true' and b.value->>'Temporary'='false'
      where (a.value->>'Hardlinked'='true' or b.value->>'Hardlinked'='true')
        and (a.value->>'Hardlinked'<>'true' or b.value->>'Hardlinked'<>'true'
          or a.value->>'Device'<>b.value->>'Device' or a.value->>'Inode'<>b.value->>'Inode')
        or (a.value->>'Hardlinked'='false' and b.value->>'Hardlinked'='false'
          and a.value->>'Device'=b.value->>'Device' and a.value->>'Inode'=b.value->>'Inode')) then
    raise exception using errcode='55000',message='source recovery physical link inventory conflict';
  end if;
  for o in select w.* from public.record_write_obligations w where w.namespace_id=namespace
    and (w.cleanup_completed_at is null or exists(select 1 from public.local_blob_gc_obligations l
      join public.blob_gc_deletions g using(deletion_id) where l.obligation_id=w.obligation_id and g.deletion_state<>'completed')
      or (exists(select 1 from public.blob_gc_deletions g where g.namespace_id=w.namespace_id and g.blob_key=w.canonical_key and g.deletion_state<>'completed')
        and (w.incarnation_id=previous_incarnation or exists(select 1 from public.local_blob_restore_provenance p
          where p.namespace_id=w.namespace_id and p.incarnation_id=previous_incarnation and p.obligation_id=w.obligation_id
            and p.source_incarnation_id=w.incarnation_id and p.canonical_key=w.canonical_key and p.object_version=w.object_version))))
    order by w.obligation_id loop
    select coalesce(jsonb_agg(x.value order by (x.value->>'Temporary')::boolean desc),'[]'::jsonb) into expected
      from jsonb_array_elements(observations) x where x.value->>'ObligationID'=o.obligation_id;
    insert into record_platform_internal.source_compose_recovery_obligation_map
      (recovery_id,namespace_id,previous_incarnation_id,source_incarnation_id,incarnation_id,obligation_id,dispatch_id,canonical_key,temporary_key,sha256_digest,size_bytes,observations)
      values(rid,namespace,previous_incarnation,o.incarnation_id,successor_incarnation,o.obligation_id,o.dispatch_id,o.canonical_key,o.temporary_key,o.sha256_digest,o.size_bytes,expected)
      on conflict do nothing;
    select * into strict existing from record_platform_internal.source_compose_recovery_obligation_map m
      where m.recovery_id=rid and m.namespace_id=namespace and m.incarnation_id=successor_incarnation and m.obligation_id=o.obligation_id;
    if (existing.previous_incarnation_id,existing.source_incarnation_id,existing.dispatch_id,existing.canonical_key,existing.temporary_key,existing.sha256_digest,existing.size_bytes,existing.observations)
      is distinct from (previous_incarnation,o.incarnation_id,o.dispatch_id,o.canonical_key,o.temporary_key,o.sha256_digest,o.size_bytes,expected) then
      raise exception using errcode='23505',message='source recovery obligation exact replay mismatch';
    end if;
  end loop;
  if exists(select 1 from record_platform_internal.source_compose_recovery_obligation_map m
    where m.namespace_id=namespace and (m.recovery_id<>rid or m.incarnation_id<>successor_incarnation)) then
    raise exception using errcode='23505',message='source recovery competing obligation map';
  end if;
end $$;
revoke all on function record_platform_internal.source_compose_recovery_map_obligations(text,uuid,uuid,uuid,jsonb) from public;

create function record_platform_internal.source_compose_recovery_obligation_matches(uuid,uuid,text)
returns boolean language sql stable security definer set search_path=pg_catalog as $$
  select exists(select 1 from record_platform_internal.source_compose_recovery_obligation_map m
    join public.record_write_obligations o on o.obligation_id=m.obligation_id
    join public.local_blob_namespaces n on n.namespace_id=m.namespace_id and n.current_incarnation_id=m.incarnation_id
    join public.source_authority_admission s on s.singleton and s.recovery_id=m.recovery_id and s.mode='active'
    join record_platform_internal.source_compose_recovery_anchor a on a.request->>'recovery_id'=m.recovery_id
    where (m.namespace_id,m.incarnation_id,m.obligation_id)=($1,$2,$3)
      and n.source_recovery_id=m.recovery_id and n.admission_state='active'
      and (o.namespace_id,o.incarnation_id,o.dispatch_id,o.canonical_key,o.temporary_key,o.sha256_digest,o.size_bytes)
        is not distinct from (m.namespace_id,m.source_incarnation_id,m.dispatch_id,m.canonical_key,m.temporary_key,m.sha256_digest,m.size_bytes)
      and o.operation_id is null and s.generation=(a.request->>'generation')::bigint
      and record_platform_internal.source_compose_recovery_physical_matches())
$$;
revoke all on function record_platform_internal.source_compose_recovery_obligation_matches(uuid,uuid,text) from public;

create function record_platform_internal.source_compose_recovery_obligation_observations(uuid,uuid,text)
returns jsonb language sql stable security definer set search_path=pg_catalog as $$
  select m.observations from record_platform_internal.source_compose_recovery_obligation_map m
    where (m.namespace_id,m.incarnation_id,m.obligation_id)=($1,$2,$3)
      and record_platform_internal.source_compose_recovery_obligation_matches($1,$2,$3)
$$;
revoke all on function record_platform_internal.source_compose_recovery_obligation_observations(uuid,uuid,text) from public;

-- C83 remains the first branch. C85 extends only the exact active RID and
-- successor, and projects copied physical observations into the GC snapshot.
do $migration$
declare definition text; changed text; owner_name name;
begin
  select r.rolname into strict owner_name from pg_proc p join pg_roles r on r.oid=p.proowner
    where p.oid='record_platform_internal.local_blob_restore_matches(uuid,uuid,text)'::regprocedure;
  execute format('grant execute on function record_platform_internal.source_compose_recovery_obligation_matches(uuid,uuid,text), record_platform_internal.source_compose_recovery_obligation_observations(uuid,uuid,text) to %I',owner_name);
  definition:=pg_get_functiondef('record_platform_internal.local_blob_restore_matches(uuid,uuid,text)'::regprocedure);
  changed:=replace(definition,
    $old$and p.object_version ~ '^local-v2-rwo_[0-9a-f]{32}$')$old$,
    $new$and p.object_version ~ '^local-v2-rwo_[0-9a-f]{32}$') or record_platform_internal.source_compose_recovery_obligation_matches($1,$2,$3)$new$);
  if changed=definition then raise exception 'source recovery restore matcher predecessor mismatch'; end if;
  execute changed;
  definition:=pg_get_functiondef('record_platform_internal.local_blob_gc_snapshot(text)'::regprocedure);
  changed:=replace(definition,
    $old$'restore_incarnation_id',case when g.operation_id is null$old$,
    $new$'recovery_observations',case when g.operation_id is null and g.purge_mode='ordinary' then record_platform_internal.source_compose_recovery_obligation_observations(g.namespace_id,g.incarnation_id,o.obligation_id) else null end,'restore_incarnation_id',case when g.operation_id is null$new$);
  if changed=definition then raise exception 'source recovery GC snapshot predecessor mismatch'; end if;
  execute changed;
end $migration$;

-- Retain the exact pre-handoff task and its original linked responsibilities.
-- A copied inode is a new physical identity, not a receipt for the old one.
create table record_platform_internal.source_compose_recovery_gc_handoff (
  recovery_id text not null,
  namespace_id uuid not null,
  previous_incarnation_id uuid not null,
  incarnation_id uuid not null,
  deletion_id text not null references public.blob_gc_deletions(deletion_id) on delete restrict,
  original_task jsonb not null,
  original_links jsonb not null,
  previous_anchor jsonb not null,
  successor_anchor jsonb not null,
  final_observation jsonb,
  primary key(recovery_id,namespace_id,incarnation_id,deletion_id),
  foreign key(namespace_id,previous_incarnation_id) references public.local_blob_namespace_incarnations(namespace_id,incarnation_id) on delete restrict,
  foreign key(namespace_id,incarnation_id) references public.local_blob_namespace_incarnations(namespace_id,incarnation_id) on delete restrict,
  check (previous_incarnation_id<>incarnation_id)
);
create trigger source_compose_recovery_gc_handoff_immutable before update or delete or truncate
  on record_platform_internal.source_compose_recovery_gc_handoff for each statement
  execute function record_platform_internal.reject_immutable_mutation();
revoke all on record_platform_internal.source_compose_recovery_gc_handoff from public;

-- Only the offline bootstrap participant calls this, after independently
-- inspecting the copied namespace and installing its closed successor anchor.
-- The normal worker subsequently claims a fresh dispatch under that anchor.
create function record_platform_internal.source_compose_recovery_rebind_gc(
  rid text, namespace uuid, previous_incarnation uuid, successor_incarnation uuid, finals jsonb)
returns void language plpgsql security invoker set search_path=pg_catalog as $$
declare
  g public.blob_gc_deletions; saved record; item jsonb; actual jsonb;
  links jsonb; old_anchor jsonb; new_anchor jsonb;
begin
  perform record_platform_internal.source_compose_recovery_bootstrap();
  if jsonb_typeof(finals) is distinct from 'array' or previous_incarnation=successor_incarnation
    or not exists(select 1 from record_platform_internal.source_compose_recovery_anchor a
      join public.source_authority_admission s on s.singleton
      join public.local_blob_namespaces n on n.namespace_id=namespace
      where a.request->>'recovery_id'=rid and s.recovery_id=rid and s.mode='closed'
        and s.generation=(a.request->>'generation')::bigint
        and n.current_incarnation_id=successor_incarnation and n.source_recovery_id=rid and n.admission_state='closed')
    or not record_platform_internal.source_compose_recovery_physical_matches() then
    raise exception using errcode='42501',message='source recovery GC handoff authority unavailable';
  end if;
  for item in select value from jsonb_array_elements(finals) loop
    if jsonb_typeof(item) is distinct from 'object'
      or not item ?& array['Key','Version','SizeBytes','SHA256','Device','Inode']
      or item-array['Key','Version','SizeBytes','SHA256','Device','Inode']<>'{}'::jsonb
      or coalesce(item->>'Key','') !~ '^sha256/[0-9a-f]{64}$'
      or coalesce(item->>'Version','') !~ '^local-v2-rwo_[0-9a-f]{32}$'
      or jsonb_typeof(item->'SHA256') is distinct from 'array' or jsonb_array_length(item->'SHA256')<>32
      or exists(select 1 from jsonb_array_elements(item->'SHA256') b where jsonb_typeof(b)<>'number' or (b::text)::integer not between 0 and 255)
      or (item->>'SizeBytes')::bigint<0 or (item->>'Inode')::bigint<=0
      or not exists(select 1 from public.local_blob_namespace_incarnations i
        where i.namespace_id=namespace and i.incarnation_id=successor_incarnation and i.filesystem_device=(item->>'Device')::bigint) then
      raise exception using errcode='22023',message='invalid source recovery GC final observation';
    end if;
  end loop;
  if (select count(*) from jsonb_array_elements(finals)) <>
    (select count(distinct x.value->>'Key') from jsonb_array_elements(finals) x) then
    raise exception using errcode='55000',message='duplicate source recovery GC final observation';
  end if;
  if exists(select 1 from public.blob_gc_deletions x where x.namespace_id=namespace and x.deletion_state<>'completed'
    and (x.local_contract_version=2 and x.backend_kind='local' and x.purge_mode='ordinary' and x.operation_id is null
      and x.incarnation_id in (previous_incarnation,successor_incarnation)) is not true) then
    raise exception using errcode='55000',message='source recovery GC responsibility is outside handoff';
  end if;
  for g in select x.* from public.blob_gc_deletions x where x.namespace_id=namespace
    and x.deletion_state<>'completed' order by x.deletion_id collate "C" for update loop
    select to_jsonb(a),to_jsonb(b) into old_anchor,new_anchor
      from public.local_blob_key_anchors a join public.local_blob_key_anchors b
        on b.namespace_id=a.namespace_id and b.canonical_key=a.canonical_key and b.lock_nonce=a.lock_nonce
      where a.namespace_id=namespace and a.incarnation_id=previous_incarnation and a.canonical_key=g.blob_key
        and b.incarnation_id=successor_incarnation;
    if old_anchor is null or new_anchor is null then
      raise exception using errcode='55000',message='source recovery GC anchor mismatch';
    end if;
    select value into actual from jsonb_array_elements(finals) where value->>'Key'=g.blob_key;
    select coalesce(jsonb_agg(jsonb_build_object('link',to_jsonb(l),'obligation',to_jsonb(o)) order by l.obligation_id collate "C"),'[]'::jsonb)
      into links from public.local_blob_gc_obligations l join public.record_write_obligations o using(obligation_id)
      where l.deletion_id=g.deletion_id;
    if exists(select 1 from public.local_blob_gc_obligations l join public.record_write_obligations o using(obligation_id)
      where l.deletion_id=g.deletion_id and not exists(select 1 from record_platform_internal.source_compose_recovery_obligation_map m
        where m.recovery_id=rid and m.namespace_id=namespace and m.incarnation_id=successor_incarnation
          and m.obligation_id=o.obligation_id and m.canonical_key=g.blob_key)) then
      raise exception using errcode='55000',message='source recovery GC original link unavailable';
    end if;
    if actual is not null and not exists(select 1 from public.record_write_obligations o
      where o.namespace_id=namespace and o.canonical_key=g.blob_key
        and (exists(select 1 from public.local_blob_gc_obligations l
          where l.deletion_id=g.deletion_id and l.obligation_id=o.obligation_id)
          or (g.deletion_state='pending' and exists(select 1 from public.local_blob_restore_provenance p
            where p.namespace_id=namespace and p.incarnation_id=successor_incarnation and p.obligation_id=o.obligation_id
              and p.source_incarnation_id=o.incarnation_id and p.canonical_key=o.canonical_key and p.object_version=o.object_version)))
        and o.dispatched_at is not null and 'local-v2-'||o.obligation_id=actual->>'Version'
        and o.size_bytes=(actual->>'SizeBytes')::bigint and o.sha256_digest=(select decode(string_agg(lpad(to_hex((b.value::text)::integer),2,'0'),'' order by b.ordinality),'hex')
          from jsonb_array_elements(actual->'SHA256') with ordinality b(value,ordinality))) then
      raise exception using errcode='55000',message='source recovery GC copied final lacks original source';
    end if;
    select * into saved from record_platform_internal.source_compose_recovery_gc_handoff h
      where h.recovery_id=rid and h.namespace_id=namespace and h.incarnation_id=successor_incarnation and h.deletion_id=g.deletion_id;
    if saved.deletion_id is null then
      if g.incarnation_id<>previous_incarnation or (g.final_identity_bound and actual is not null
        and (not g.final_was_present or g.object_version is distinct from actual->>'Version'
          or g.size_bytes is distinct from (actual->>'SizeBytes')::bigint)) then
        raise exception using errcode='55000',message='source recovery GC original final differs';
      end if;
      insert into record_platform_internal.source_compose_recovery_gc_handoff
        (recovery_id,namespace_id,previous_incarnation_id,incarnation_id,deletion_id,original_task,original_links,previous_anchor,successor_anchor,final_observation)
        values(rid,namespace,previous_incarnation,successor_incarnation,g.deletion_id,to_jsonb(g),links,old_anchor,new_anchor,actual);
      update public.blob_gc_deletions set incarnation_id=successor_incarnation,cleanup_dispatch_id=null,
        inventory_digest=null,final_identity_bound=false,final_was_present=null,final_device=null,final_inode=null
        where deletion_id=g.deletion_id;
    elsif saved.previous_incarnation_id is distinct from previous_incarnation
      or saved.original_links is distinct from links or saved.previous_anchor is distinct from old_anchor
      or saved.successor_anchor is distinct from new_anchor or saved.final_observation is distinct from actual
      or g.incarnation_id<>successor_incarnation or g.cleanup_dispatch_id is not null or g.inventory_digest is not null
      or g.final_identity_bound or g.final_was_present is not null or g.final_device is not null or g.final_inode is not null
      or (to_jsonb(g)-array['incarnation_id','cleanup_dispatch_id','inventory_digest','final_identity_bound','final_was_present','final_device','final_inode'])
        is distinct from (saved.original_task-array['incarnation_id','cleanup_dispatch_id','inventory_digest','final_identity_bound','final_was_present','final_device','final_inode']) then
      raise exception using errcode='23505',message='source recovery GC exact replay mismatch';
    end if;
  end loop;
  if exists(select 1 from record_platform_internal.source_compose_recovery_gc_handoff h
    where h.namespace_id=namespace and (h.recovery_id<>rid or h.incarnation_id<>successor_incarnation
      or not exists(select 1 from public.blob_gc_deletions x where x.deletion_id=h.deletion_id and x.deletion_state<>'completed'))) then
    raise exception using errcode='23505',message='source recovery competing GC handoff';
  end if;
end $$;
revoke all on function record_platform_internal.source_compose_recovery_rebind_gc(text,uuid,uuid,uuid,jsonb) from public;

-- Runtime discovery can ask about one exact linked responsibility without
-- receiving access to the protected GC link table.
create function public.source_compose_recovery_gc_obligation_linked(uuid,uuid,text,text,text)
returns boolean language sql stable security definer set search_path=pg_catalog as $$
  select exists(
    select 1 from public.local_blob_namespaces n
    join public.source_authority_admission s on s.singleton and s.mode='active' and s.recovery_id=$3
    join public.blob_gc_deletions g on g.namespace_id=n.namespace_id and g.incarnation_id=n.current_incarnation_id
    join public.local_blob_gc_obligations l on l.deletion_id=g.deletion_id
    join public.record_write_obligations w on w.obligation_id=l.obligation_id
      and w.namespace_id=n.namespace_id and w.canonical_key=g.blob_key
    where n.namespace_id=$1 and n.current_incarnation_id=$2 and n.source_recovery_id=$3
      and n.admission_state='active' and g.deletion_id=$4 and l.obligation_id=$5
      and g.local_contract_version=2 and g.operation_id is null and g.deletion_state<>'completed'
  )
$$;
revoke all on function public.source_compose_recovery_gc_obligation_linked(uuid,uuid,text,text,text) from public;

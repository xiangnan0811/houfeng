-- A final capture is an immutable W2 cut, not a claim that an ordinary
-- backup can be used after the source has resumed writing.
create table public.source_recovery_captures (
  capture_id uuid primary key check (capture_id <> '00000000-0000-0000-0000-000000000000'::uuid),
  generation bigint not null references public.source_application_enrollments(generation),
  deployment_id text not null check (deployment_id ~ '^dp-[0-9a-f]{64}$'),
  application_domain_id text not null check (application_domain_id ~ '^rd-[0-9a-f]{64}$'),
  application_system_identifier text not null check (application_system_identifier ~ '^[1-9][0-9]{0,19}$'
    and application_system_identifier::numeric <= 18446744073709551615),
  application_database_oid oid not null check (application_database_oid <> 0),
  application_database_name text not null check (octet_length(application_database_name) between 1 and 63),
  application_identity_epoch bigint not null check (application_identity_epoch > 0),
  purpose text not null check (purpose in ('backup', 'final_transfer')),
  manifest_digest bytea not null check (octet_length(manifest_digest) = 32),
  ciphertext_digest bytea not null check (octet_length(ciphertext_digest) = 32),
  stopped_writer_digest bytea not null check (octet_length(stopped_writer_digest) = 32),
  inventory_digest bytea not null check (octet_length(inventory_digest) = 32),
  prepare_high_water bigint not null check (prepare_high_water >= 0),
  prepare_count bigint not null check (prepare_count >= 0),
  prepare_digest bytea not null check (octet_length(prepare_digest) = 32),
  terminal_sequence bigint not null check (terminal_sequence >= 0),
  terminal_hash bytea not null check (octet_length(terminal_hash) = 32)
);
create unique index source_recovery_captures_final_generation
  on public.source_recovery_captures(generation) where purpose = 'final_transfer';
create trigger source_recovery_captures_immutable
before update or delete or truncate on public.source_recovery_captures
for each statement execute function record_platform_internal.reject_immutable_mutation();

-- Keep the released recovery row type intact; the target tuple and principal
-- are durable alongside it, and can never be rebound after an uncertain commit.
create table public.source_recovery_bindings (
  recovery_id text primary key references public.source_authority_recoveries(recovery_id),
  capture_id uuid not null unique references public.source_recovery_captures(capture_id),
  recovery_principal name not null references public.source_authority_principals(principal),
  target_system_identifier text not null check (target_system_identifier ~ '^[1-9][0-9]{0,19}$'
    and target_system_identifier::numeric <= 18446744073709551615),
  target_database_oid oid not null check (target_database_oid <> 0),
  target_database_name text not null check (octet_length(target_database_name) between 1 and 63),
  target_identity_epoch bigint not null check (target_identity_epoch > 0)
);
create trigger source_recovery_bindings_immutable
before update or delete or truncate on public.source_recovery_bindings
for each statement execute function record_platform_internal.reject_immutable_mutation();

-- Retain the released lock and physical identity checks. The extra producer
-- veto is protected by the same state row as registration and generation CAS.
create or replace function record_platform_internal.source_authority_lock(required_purpose text, expected_recovery text)
returns public.source_authority_state
language plpgsql security definer set search_path = pg_catalog
as $$
declare s public.source_authority_state; p public.source_authority_principals;
begin
  select * into strict s from public.source_authority_state where singleton for update;
  select * into strict p from public.source_authority_principals where principal = session_user;
  if session_user = current_user or p.purpose <> required_purpose
    or (p.purpose <> 'provisioner' and p.generation <> s.generation)
    or not exists (select 1 from pg_roles where rolname = session_user and rolcanlogin
      and not rolsuper and not rolcreaterole and not rolcreatedb and not rolreplication
      and not rolbypassrls and not rolinherit)
    or exists (select 1 from pg_auth_members where member = (select oid from pg_roles where rolname = session_user))
    or (required_purpose = 'producer' and (s.mode <> 'active' or exists (
      select 1 from public.source_authority_recoveries where recovery_id = s.recovery_id and phase <> 'completed')
      or exists (select 1 from public.source_recovery_captures c
        where c.generation = s.generation and c.purpose = 'final_transfer')))
    or (required_purpose = 'recovery' and (s.recovery_id is distinct from expected_recovery
      or p.recovery_id is distinct from expected_recovery
      or exists (select 1 from public.source_recovery_bindings b
        where b.recovery_id = expected_recovery and b.recovery_principal <> session_user))) then
    raise exception using errcode = '42501', message = 'source authority principal or generation rejected';
  end if;
  if (select count(*) from public.record_platform_domain_identity) <> 1 or not exists (
    select 1 from public.record_platform_domain_identity d
    where d.domain_kind = 'deletion_witness' and d.identity_mode = 'postgres_system'
      and d.postgres_system_identifier = (select system_identifier::text from pg_control_system())
      and d.database_oid = (select oid from pg_database where datname = current_database())
      and d.database_name = current_database()) then
    raise exception using errcode = '55000', message = 'source authority physical domain mismatch';
  end if;
  return s;
end
$$;

-- Preserve the released snapshot columns and role policy. Existing clients
-- already treat an incomplete handoff as closed.
create or replace function public.source_authority_snapshot()
returns table (domain_id text, system_identifier text, database_oid oid, database_name text,
  identity_epoch bigint, generation bigint, mode text, recovery_id text,
  handoff_completed boolean, head_sequence bigint, head_hash bytea)
language plpgsql stable security definer set search_path = pg_catalog
as $$
declare s public.source_authority_state; p public.source_authority_principals;
  d public.record_platform_domain_identity; h public.source_retirement_head;
begin
  select * into strict s from public.source_authority_state where singleton;
  select * into strict p from public.source_authority_principals where principal = session_user;
  select * into strict d from public.record_platform_domain_identity;
  select * into strict h from public.source_retirement_head where singleton;
  if session_user = current_user or p.purpose not in ('reader', 'producer', 'recovery', 'provisioner')
    or (p.purpose in ('producer', 'recovery') and p.generation <> s.generation)
    or not exists (select 1 from pg_roles where rolname = session_user and rolcanlogin
      and not rolsuper and not rolcreaterole and not rolcreatedb and not rolreplication
      and not rolbypassrls and not rolinherit)
    or exists (select 1 from pg_auth_members where member = (select oid from pg_roles where rolname = session_user))
    or d.domain_kind <> 'deletion_witness' or d.identity_mode <> 'postgres_system'
    or d.postgres_system_identifier <> (select control.system_identifier::text from pg_control_system() control)
    or d.database_oid <> (select oid from pg_database where datname = current_database())
    or d.database_name <> current_database() then
    raise exception using errcode = '42501', message = 'source authority reader or physical identity rejected';
  end if;
  return query select d.domain_id, d.postgres_system_identifier, d.database_oid, d.database_name,
    d.identity_epoch, s.generation, s.mode, s.recovery_id,
    (s.recovery_id is null or exists (select 1 from public.source_authority_recoveries r
      where r.recovery_id = s.recovery_id and r.phase = 'completed'))
      and not exists (select 1 from public.source_recovery_captures c
        where c.generation = s.generation and c.purpose = 'final_transfer'), h.sequence, h.entry_hash;
end
$$;

create function public.source_recovery_register_capture(p_capture uuid, p_generation bigint,
  p_deployment text, p_domain text, p_system text, p_oid oid, p_database text, p_epoch bigint,
  p_purpose text, p_manifest bytea, p_ciphertext bytea, p_stopped_writer bytea, p_inventory bytea,
  p_prepare_high_water bigint, p_prepare_count bigint, p_prepare_digest bytea,
  p_terminal_sequence bigint, p_terminal_hash bytea)
returns public.source_recovery_captures language plpgsql security definer set search_path = pg_catalog
as $$
declare s public.source_authority_state; c public.source_recovery_captures;
  h public.source_retirement_head; high_water bigint; n bigint; pd bytea;
begin
  s := record_platform_internal.source_authority_lock('provisioner', null);
  select * into c from public.source_recovery_captures where capture_id = p_capture;
  if found then
    if (c.generation, c.deployment_id, c.application_domain_id, c.application_system_identifier,
      c.application_database_oid, c.application_database_name, c.application_identity_epoch,
      c.purpose, c.manifest_digest, c.ciphertext_digest, c.stopped_writer_digest, c.inventory_digest,
      c.prepare_high_water, c.prepare_count, c.prepare_digest, c.terminal_sequence, c.terminal_hash)
      is distinct from (p_generation, p_deployment, p_domain, p_system, p_oid, p_database, p_epoch,
        p_purpose, p_manifest, p_ciphertext, p_stopped_writer, p_inventory,
        p_prepare_high_water, p_prepare_count, p_prepare_digest, p_terminal_sequence, p_terminal_hash) then
      raise exception using errcode = '23505', message = 'source capture exact replay conflict';
    end if;
    return c;
  end if;
  if p_purpose is distinct from 'final_transfer' or s.generation is distinct from p_generation
    or s.mode <> 'active' or (s.recovery_id is not null and not exists (
      select 1 from public.source_authority_recoveries r where r.recovery_id = s.recovery_id and r.phase = 'completed'))
    or not exists (select 1 from public.source_application_enrollments e
      join public.source_application_activations a using (generation)
      where (e.generation, e.deployment_id, e.application_domain_id, e.application_system_identifier,
        e.application_database_oid, e.application_database_name, e.application_identity_epoch)
        = (p_generation, p_deployment, p_domain, p_system, p_oid, p_database, p_epoch))
    or exists (select 1 from public.record_birth_lineage)
    or exists (select 1 from public.source_recovery_captures where generation = s.generation and purpose = 'final_transfer') then
    raise exception using errcode = '55000', message = 'source final capture predecessor rejected';
  end if;
  select coalesce(max(prepare_sequence), 0), count(*), record_platform_internal.digest(
    coalesce(string_agg(int8send(prepare_sequence) || record_platform_internal.source_bytes(convert_to(retirement_id, 'UTF8'))
      || request_fingerprint, ''::bytea order by prepare_sequence), ''::bytea), 'sha256')
    into high_water, n, pd from public.source_retirement_prepares;
  select * into strict h from public.source_retirement_head where singleton for update;
  if (high_water, n, pd, h.sequence, h.entry_hash) is distinct from
    (p_prepare_high_water, p_prepare_count, p_prepare_digest, p_terminal_sequence, p_terminal_hash) then
    raise exception using errcode = '55000', message = 'source final capture witness inventory changed';
  end if;
  -- Even unchanged values create a new tuple. An older repeatable-read writer
  -- cannot lock the old tuple and then miss the newly inserted capture.
  update public.source_authority_state set generation = generation where singleton;
  insert into public.source_recovery_captures values (p_capture, p_generation, p_deployment,
    p_domain, p_system, p_oid, p_database, p_epoch, p_purpose, p_manifest, p_ciphertext,
    p_stopped_writer, p_inventory, high_water, n, pd, h.sequence, h.entry_hash) returning * into c;
  return c;
end
$$;

-- Exact reads authenticate the existing direct-role and W2 physical identity;
-- neither gives a raw table grant or accepts a caller-supplied W2 identity.
create function public.source_recovery_read_capture(p_capture uuid)
returns setof public.source_recovery_captures language plpgsql stable security definer set search_path = pg_catalog
as $$
begin
  perform 1 from public.source_authority_snapshot();
  if not exists (select 1 from public.source_authority_principals
    where principal = session_user and purpose in ('provisioner', 'reader')) then
    raise exception using errcode = '42501', message = 'source capture reader rejected';
  end if;
  return query select * from public.source_recovery_captures where capture_id = p_capture;
end
$$;

create function public.source_recovery_read_binding(p_recovery text)
returns setof public.source_recovery_bindings language plpgsql stable security definer set search_path = pg_catalog
as $$
begin
  perform 1 from public.source_authority_snapshot();
  if not exists (select 1 from public.source_authority_principals
    where principal = session_user and (purpose in ('provisioner', 'reader')
      or (purpose = 'recovery' and recovery_id = p_recovery and exists (
        select 1 from public.source_recovery_bindings b
        where b.recovery_id = p_recovery and b.recovery_principal = session_user)))) then
    raise exception using errcode = '42501', message = 'source recovery binding reader rejected';
  end if;
  return query select * from public.source_recovery_bindings where recovery_id = p_recovery;
end
$$;

create function public.source_recovery_begin_exact(p_recovery text, p_endpoint bytea, p_principal name,
  p_capture uuid, p_manifest bytea, p_ciphertext bytea, p_target_system text, p_target_oid oid,
  p_target_database text, p_target_epoch bigint)
returns public.source_authority_recoveries language plpgsql security definer set search_path = pg_catalog
as $$
declare s public.source_authority_state; r public.source_authority_recoveries;
  c public.source_recovery_captures; b public.source_recovery_bindings;
begin
  s := record_platform_internal.source_authority_lock('provisioner', null);
  select * into r from public.source_authority_recoveries where recovery_id = p_recovery;
  if found then
    select * into b from public.source_recovery_bindings where recovery_id = p_recovery;
    if not found or r.endpoint_digest is distinct from p_endpoint or r.generation <> s.generation
      or s.recovery_id is distinct from p_recovery
      or (b.capture_id, b.recovery_principal, b.target_system_identifier, b.target_database_oid,
        b.target_database_name, b.target_identity_epoch) is distinct from
        (p_capture, p_principal, p_target_system, p_target_oid, p_target_database, p_target_epoch)
      or not exists (select 1 from public.source_recovery_captures x where x.capture_id = p_capture
        and x.manifest_digest = p_manifest and x.ciphertext_digest = p_ciphertext)
      or not exists (select 1 from public.source_authority_principals where principal = p_principal
        and purpose = 'recovery' and generation = r.generation and recovery_id = p_recovery) then
      raise exception using errcode = '23505', message = 'source recovery exact identity conflict';
    end if;
    return r;
  end if;
  select * into c from public.source_recovery_captures where capture_id = p_capture;
  if not found or c.purpose <> 'final_transfer' or c.generation <> s.generation
    or c.manifest_digest is distinct from p_manifest or c.ciphertext_digest is distinct from p_ciphertext
    or octet_length(p_endpoint) is distinct from 32
    or s.mode <> 'active' or (s.recovery_id is not null and not exists (
      select 1 from public.source_authority_recoveries x where x.recovery_id = s.recovery_id and x.phase = 'completed'))
    or not exists (select 1 from public.source_application_enrollments e
      join public.source_application_activations a using (generation)
      where (e.generation, e.deployment_id, e.application_domain_id, e.application_system_identifier,
        e.application_database_oid, e.application_database_name, e.application_identity_epoch)
        = (c.generation, c.deployment_id, c.application_domain_id, c.application_system_identifier,
          c.application_database_oid, c.application_database_name, c.application_identity_epoch))
    or exists (select 1 from public.record_birth_lineage)
    or not exists (select 1 from public.source_authority_principals where principal = p_principal
      and purpose = 'recovery' and generation = s.generation + 1 and recovery_id = p_recovery)
    or (select count(*) from public.source_authority_credentials where generation = s.generation) <> 5
    or p_target_system is null or p_target_system = c.application_system_identifier
    or exists (select 1 from public.record_platform_domain_identity where postgres_system_identifier = p_target_system)
    or p_target_epoch is distinct from c.application_identity_epoch + 1 then
    raise exception using errcode = '55000', message = 'source recovery cutpoint or target rejected';
  end if;
  insert into public.source_authority_recoveries(recovery_id, generation, endpoint_digest, phase)
    values (p_recovery, s.generation + 1, p_endpoint, 'recovering') returning * into r;
  insert into public.source_recovery_bindings(recovery_id, capture_id, recovery_principal,
    target_system_identifier, target_database_oid, target_database_name, target_identity_epoch)
    values (p_recovery, p_capture, p_principal, p_target_system, p_target_oid, p_target_database, p_target_epoch);
  update public.source_authority_state set generation = r.generation, mode = 'recovering',
    recovery_id = p_recovery, coverage_seal = null where singleton;
  return r;
end
$$;

-- For cutpoint-backed recoveries, enrollment and activation are part of the
-- corresponding phase CAS. The evidence is the independently confirmed APP
-- commit acknowledgement; exact replay never restamps an earlier effect.
create or replace function public.source_recovery_advance(p_recovery text, p_expected text,
  p_next text, p_seal bytea, p_manifest bytea, p_evidence bytea)
returns public.source_authority_recoveries
language plpgsql security definer set search_path = pg_catalog
as $$
declare s public.source_authority_state; r public.source_authority_recoveries; prior bytea;
  b public.source_recovery_bindings; c public.source_recovery_captures;
begin
  s := record_platform_internal.source_authority_lock('recovery', p_recovery);
  select * into strict r from public.source_authority_recoveries where recovery_id = p_recovery;
  if r.coverage_seal is distinct from p_seal or s.coverage_seal is distinct from p_seal
    or r.credential_manifest_digest is distinct from p_manifest or p_seal is null or p_manifest is null
    or not ((p_expected = 'credentials_staged' and p_next = 'witness_activated')
      or (p_expected = 'witness_activated' and p_next = 'app_active_login_closed')
      or (p_expected = 'app_active_login_closed' and p_next = 'credentials_published')
      or (p_expected = 'credentials_published' and p_next = 'logins_open')
      or (p_expected = 'logins_open' and p_next = 'completed')) then
    raise exception using errcode = '55000', message = 'source handoff identity or transition rejected';
  end if;
  select evidence_digest into prior from public.source_authority_handoff_events
    where recovery_id = p_recovery and phase = p_next;
  if found then
    if prior is distinct from p_evidence then
      raise exception using errcode = '23505', message = 'source handoff evidence replay mismatch';
    end if;
    return r;
  end if;
  if r.phase <> p_expected then
    raise exception using errcode = '55000', message = 'source handoff compare-and-set failed';
  end if;
  select * into b from public.source_recovery_bindings where recovery_id = p_recovery;
  if found then
    if b.recovery_principal <> session_user then
      raise exception using errcode = '42501', message = 'source recovery principal mismatch';
    end if;
    select * into strict c from public.source_recovery_captures where capture_id = b.capture_id;
    if p_next = 'witness_activated' then
      insert into public.source_application_enrollments(generation, deployment_id, application_domain_id,
        application_system_identifier, application_database_oid, application_database_name, application_identity_epoch)
      values (r.generation, c.deployment_id, c.application_domain_id, b.target_system_identifier,
        b.target_database_oid, b.target_database_name, b.target_identity_epoch);
    elsif p_next = 'app_active_login_closed' then
      if not exists (select 1 from public.source_application_enrollments e where
        (e.generation, e.deployment_id, e.application_domain_id, e.application_system_identifier,
          e.application_database_oid, e.application_database_name, e.application_identity_epoch)
        = (r.generation, c.deployment_id, c.application_domain_id, b.target_system_identifier,
          b.target_database_oid, b.target_database_name, b.target_identity_epoch)) then
        raise exception using errcode = '55000', message = 'source successor enrollment mismatch';
      end if;
      insert into public.source_application_activations(generation, activation_digest)
        values (r.generation, p_evidence);
    end if;
  end if;
  insert into public.source_authority_handoff_events(recovery_id, phase, evidence_digest)
    values (p_recovery, p_next, p_evidence);
  update public.source_authority_recoveries set phase = p_next where recovery_id = p_recovery returning * into r;
  if p_next = 'witness_activated' then
    update public.source_authority_state set mode = 'active' where singleton;
  end if;
  return r;
end
$$;

revoke all on table public.source_recovery_captures, public.source_recovery_bindings from public;
revoke all on function public.source_recovery_register_capture(uuid, bigint, text, text, text, oid, text, bigint,
    text, bytea, bytea, bytea, bytea, bigint, bigint, bytea, bigint, bytea),
  public.source_recovery_read_capture(uuid), public.source_recovery_read_binding(text),
  public.source_recovery_begin_exact(text, bytea, name, uuid, bytea, bytea, text, oid, text, bigint) from public;

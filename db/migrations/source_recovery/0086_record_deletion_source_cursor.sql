-- Record replay may cross only a contiguous chain of independently installed,
-- immutable source retirements between its observed cursor and predecessor.
create or replace function public.record_deletion_replay_v1(bytea)
returns table(sequence bigint,entry_hash bytea,surface_digest bytea,content_purged boolean)
language plpgsql security definer set search_path=pg_catalog as $$
#variable_conflict use_variable
declare
  v jsonb; entry record_platform_internal.record_deletion_verified_entries;
  session_scope record_platform_internal.record_deletion_recovery_sessions;
  reservation public.deletion_reservations; operation public.record_purge_operations; lease public.deletion_fence_leases;
  receipt public.record_core_purge_receipts; cursor_row public.deletion_replay_state;
  reservation_id text; by_operation text; by_token text; competing text; audit_id text;
  have_reservation boolean:=false; have_operation boolean:=false; have_lease boolean:=false;
  delete_content boolean; existing_receipt boolean; terminal_projection boolean; desired_state text; desired_reservation text; audit_kind text;
  proof bytea; digest bytea; old_cursor_sequence bigint; old_cursor_hash bytea; found_cursor boolean;
  current_epoch bigint; requested_sequence bigint; previous_sequence bigint;
  link_sequence bigint; link_hash bytea;
begin
  v:=record_platform_internal.record_deletion_command($1,array['ledger_domain','ledger_sequence','ledger_entry_hash',
    'previous_sequence','previous_hash','request_fingerprint','surface_digest','maintenance_rid','maintenance_generation'],
    array['ledger_sequence','previous_sequence','maintenance_generation']);
  if v->>'ledger_domain' !~ '^[0-9a-f]{64}$' or v->>'ledger_entry_hash' !~ '^[0-9a-f]{64}$'
    or v->>'previous_hash' !~ '^[0-9a-f]{64}$' or v->>'request_fingerprint' !~ '^[0-9a-f]{64}$'
    or v->>'surface_digest' !~ '^[0-9a-f]{64}$' or v->>'maintenance_rid' !~ '^[a-z0-9_-]{1,128}$'
    or (v->>'ledger_sequence')::bigint<1 then
    raise exception using errcode='22023',message='invalid record recovery replay identity';
  end if;
  requested_sequence:=(v->>'ledger_sequence')::bigint; previous_sequence:=(v->>'previous_sequence')::bigint;
  if previous_sequence<>requested_sequence-1 then raise exception using errcode='42501',message='recovery predecessor sequence mismatch'; end if;
  select x.* into strict entry from record_platform_internal.record_deletion_verified_entries x
    where x.ledger_domain=decode(v->>'ledger_domain','hex') and x.ledger_sequence=requested_sequence
      and x.ledger_entry_hash=decode(v->>'ledger_entry_hash','hex');
  select x.* into strict session_scope from record_platform_internal.record_deletion_recovery_sessions x
    where x.transaction_id=pg_current_xact_id() and x.backend_pid=pg_backend_pid() for update;
  if (session_scope.ledger_domain,session_scope.ledger_sequence,session_scope.ledger_entry_hash,session_scope.deployment_id,
      session_scope.maintenance_rid,session_scope.maintenance_generation)
      is distinct from (entry.ledger_domain,entry.ledger_sequence,entry.ledger_entry_hash,entry.deployment_id,
        v->>'maintenance_rid',(v->>'maintenance_generation')::bigint) then
    raise exception using errcode='42501',message='record recovery session mismatch';
  end if;
  perform record_platform_internal.record_deletion_management_admit(entry.deployment_id,v->>'maintenance_rid',(v->>'maintenance_generation')::bigint);
  digest:=record_platform_internal.record_deletion_recovery_surface_digest(entry.entry_type);
  if entry.previous_hash<>decode(v->>'previous_hash','hex') or entry.request_fingerprint<>decode(v->>'request_fingerprint','hex')
    or digest<>decode(v->>'surface_digest','hex') or entry.object_kind<>'record'
    or (entry.entry_type='delete_commit' and (entry.deletion_contract_version<>1 or entry.release_epoch<>0))
    or (entry.entry_type='attempt_not_committed' and (entry.deletion_contract_version<>0 or entry.release_epoch<1)) then
    raise exception using errcode='42501',message='record recovery verified binding mismatch';
  end if;
  -- Discovery only. Keep cursor creation and locking after all replay effects.
  select x.applied_ledger_sequence,x.applied_ledger_hash into old_cursor_sequence,old_cursor_hash
    from public.deletion_replay_state x where x.project_id=entry.project_id;
  found_cursor:=found;
  if not found_cursor then old_cursor_sequence:=0; old_cursor_hash:=decode(repeat('00',32),'hex'); end if;
  if (old_cursor_sequence,old_cursor_hash) is distinct from (entry.ledger_sequence,entry.ledger_entry_hash) then
    link_sequence:=previous_sequence; link_hash:=entry.previous_hash;
    while link_sequence>old_cursor_sequence loop
      select decode(x.installation->>'previous_hash','hex') into link_hash
        from public.source_legacy_retirement_bindings x
        where x.deployment_id=entry.deployment_id and x.project_id=entry.project_id
          and x.ledger_domain=entry.ledger_domain and x.ledger_sequence=link_sequence
          and x.ledger_entry_hash=link_hash;
      if not found then
        raise exception using errcode='40001',message='record recovery predecessor changed';
      end if;
      link_sequence:=link_sequence-1;
    end loop;
    if (link_sequence,link_hash) is distinct from (old_cursor_sequence,old_cursor_hash) then
      raise exception using errcode='40001',message='record recovery predecessor changed';
    end if;
  end if;
  select x.reservation_id into by_operation from public.record_purge_operations x where x.operation_id=entry.operation_id;
  select x.reservation_id into by_token from public.deletion_reservations x where x.deletion_token_commitment=entry.token_commitment;
  if by_operation is not null and by_token is not null and by_operation<>by_token then
    raise exception using errcode='42501',message='record recovery reservation conflict';
  end if;
  reservation_id:=coalesce(by_operation,by_token,record_platform_internal.record_deletion_recovery_id('drs_',
    'houfeng.record-deletion.recovery-reservation-id.v1',entry.deployment_id,entry.project_id,entry.operation_id,entry.entry_type));
  select x.* into reservation from public.deletion_reservations x where x.reservation_id=reservation_id for update;
  have_reservation:=found;
  if have_reservation and ((reservation.project_id,reservation.object_kind,reservation.object_id,
      reservation.deletion_token_commitment,reservation.request_fingerprint,reservation.deletion_contract_version)
      is distinct from (entry.project_id,entry.object_kind,entry.object_id,entry.token_commitment,entry.request_fingerprint,1::bigint)) then
    raise exception using errcode='42501',message='record recovery reservation binding mismatch';
  end if;
  select x.delivery_epoch into current_epoch from public.content_delivery_epochs x
    where x.project_id=entry.project_id and x.object_kind='record' and x.object_id=entry.object_id for update;
  select x.* into lease from public.deletion_fence_leases x where x.project_id=entry.project_id
    and x.object_kind='record' and x.object_id=entry.object_id for update;
  have_lease:=found;
  select x.* into operation from public.record_purge_operations x where x.operation_id=entry.operation_id for update;
  have_operation:=found;
  if have_operation and (not have_reservation or operation.reservation_id<>reservation_id or operation.deletion_contract_version<>1
      or (operation.deployment_id,operation.project_id,operation.actor_id,operation.reason_code)
        is distinct from (entry.deployment_id,entry.project_id,entry.actor_id,entry.reason_code)
      or (operation.ledger_sequence is not null and (operation.ledger_sequence,operation.ledger_entry_hash,operation.ledger_entry_type)
        is distinct from (entry.ledger_sequence,entry.ledger_entry_hash,entry.entry_type))
      or (operation.witness_proof_digest is not null and operation.witness_proof_digest<>entry.witness_proof_digest)) then
    raise exception using errcode='42501',message='record recovery operation binding mismatch';
  end if;
  if not have_operation and have_reservation then
    select x.operation_id into competing from public.record_purge_operations x where x.reservation_id=reservation_id for update;
    if competing is not null then raise exception using errcode='42501',message='record recovery reservation already used'; end if;
  end if;
  delete_content:=entry.entry_type='delete_commit';
  if delete_content then
    desired_state:='online_purged'; desired_reservation:='committed'; audit_kind:='committed';
    if (have_reservation and reservation.state in ('not_committed','released'))
      or (have_operation and (operation.operation_state='not_committed' or operation.release_epoch<>0))
      or exists(select 1 from public.record_deletion_gates g where g.project_id=entry.project_id and g.record_id=entry.object_id)
      or exists(select 1 from public.deletion_reservations x where x.project_id=entry.project_id and x.object_kind='record'
        and x.object_id=entry.object_id and x.reservation_id<>reservation_id and x.state='fenced') then
      raise exception using errcode='42501',message='record recovery delete conflicts with later authority';
    end if;
  else
    desired_state:='not_committed'; desired_reservation:='not_committed'; audit_kind:='not_committed';
    if (have_reservation and (reservation.state='committed' or reservation.release_epoch not in (0,entry.release_epoch)))
      or (have_operation and (operation.operation_state='online_purged' or operation.release_epoch not in (0,entry.release_epoch))) then
      raise exception using errcode='42501',message='record recovery outcome conflicts with delete';
    end if;
  end if;
  if have_reservation and not have_operation and reservation.state<>'previewed' then
    raise exception using errcode='42501',message='record recovery cannot adopt unowned reservation';
  end if;
  terminal_projection:=have_operation and operation.operation_state in ('online_purged','not_committed');
  if terminal_projection and (operation.operation_state<>desired_state or reservation.state<>desired_reservation
    or reservation.release_epoch<>entry.release_epoch or operation.release_epoch<>entry.release_epoch
    or (operation.ledger_sequence,operation.ledger_entry_hash,operation.ledger_entry_type,operation.witness_proof_digest)
      is distinct from (entry.ledger_sequence,entry.ledger_entry_hash,entry.entry_type,entry.witness_proof_digest)
    or operation.owner_id<>'' or operation.owner_generation<>0 or operation.owner_expires_at is not null
    or reservation.owner_id<>'' or reservation.owner_generation<>0 or reservation.owner_expires_at is not null
    or operation.completed_at is null or reservation.completed_at is null) then
    raise exception using errcode='42501',message='record recovery terminal projection mismatch';
  end if;
  if (old_cursor_sequence,old_cursor_hash)=(entry.ledger_sequence,entry.ledger_entry_hash) and not terminal_projection then
    raise exception using errcode='42501',message='record recovery cursor lacks terminal projection';
  end if;
  perform 1 from public.records x where x.project_id=entry.project_id and x.record_id=entry.object_id for update;
  if delete_content then
    insert into record_platform_internal.record_deletion_effect_scopes(transaction_id,backend_pid,record_id,operation_id,authority_kind,authority_digest,effect_kind)
      values(pg_current_xact_id(),pg_backend_pid(),entry.object_id,entry.operation_id,'recovery_v1',entry.ledger_entry_hash,'recovery');
    set constraints public.record_core_purge_receipts_operation_id_fkey deferred;
    select exists(select 1 from public.record_core_purge_receipts x where x.operation_id=entry.operation_id) into existing_receipt;
    receipt:=record_platform_internal.record_core_purge_effects(entry.operation_id,entry.object_id,entry.project_id,existing_receipt or terminal_projection);
    proof:=receipt.receipt_digest;
  else
    if exists(select 1 from public.record_core_purge_receipts x where x.operation_id=entry.operation_id) then
      raise exception using errcode='42501',message='not-committed recovery has a core receipt';
    end if;
    proof:=null;
  end if;
  if terminal_projection and operation.receipt_digest is distinct from proof then
    raise exception using errcode='42501',message='record recovery terminal receipt mismatch';
  end if;
  if not terminal_projection then
  if have_reservation then
    update public.deletion_reservations x set state=desired_reservation,fence_epoch=greatest(x.fence_epoch,1),
      release_epoch=entry.release_epoch,owner_id='',owner_generation=0,owner_expires_at=null,
      completed_at=coalesce(x.completed_at,clock_timestamp()) where x.reservation_id=reservation_id;
  else
    insert into public.deletion_reservations(reservation_id,project_id,object_kind,object_id,deletion_token_commitment,
      request_fingerprint,state,fence_epoch,owner_id,owner_generation,owner_expires_at,created_at,expires_at,completed_at,
      release_epoch,recovery_replayed,deletion_contract_version)
      values(reservation_id,entry.project_id,'record',entry.object_id,entry.token_commitment,entry.request_fingerprint,
        desired_reservation,greatest(coalesce(current_epoch,0),1),'',0,null,clock_timestamp(),'infinity'::timestamptz,
        clock_timestamp(),entry.release_epoch,true,1);
  end if;
  if have_operation then
    update public.record_purge_operations x set operation_state=desired_state,ledger_sequence=entry.ledger_sequence,
      ledger_entry_hash=entry.ledger_entry_hash,ledger_entry_type=entry.entry_type,witness_proof_digest=entry.witness_proof_digest,
      release_epoch=entry.release_epoch,receipt_digest=proof,retry_from=null,owner_id='',owner_generation=0,owner_expires_at=null,
      completed_at=coalesce(x.completed_at,clock_timestamp()),updated_at=clock_timestamp() where x.operation_id=entry.operation_id;
  else
    insert into public.record_purge_operations(operation_id,reservation_id,project_id,operation_state,ledger_sequence,ledger_entry_hash,
      started_at,completed_at,deployment_id,actor_id,reason_code,deletion_contract_version,ledger_entry_type,witness_proof_digest,
      release_epoch,receipt_digest,owner_id,owner_generation,owner_expires_at,updated_at)
      values(entry.operation_id,reservation_id,entry.project_id,desired_state,entry.ledger_sequence,entry.ledger_entry_hash,
        clock_timestamp(),clock_timestamp(),entry.deployment_id,entry.actor_id,entry.reason_code,1,entry.entry_type,
        entry.witness_proof_digest,entry.release_epoch,proof,'',0,null,clock_timestamp());
  end if;
  -- A fence belongs to the old projection only if its full observed tuple
  -- matches and no other still-fenced reservation carries that same tuple.
  if have_reservation and reservation.state='fenced' and have_lease
    and (lease.owner_id,lease.owner_generation,lease.expires_at)
      is not distinct from (reservation.owner_id,reservation.owner_generation,reservation.owner_expires_at)
    and not exists(select 1 from public.deletion_reservations x where x.project_id=entry.project_id and x.object_kind='record'
      and x.object_id=entry.object_id and x.reservation_id<>reservation_id and x.state='fenced'
      and (x.owner_id,x.owner_generation,x.owner_expires_at)=(lease.owner_id,lease.owner_generation,lease.expires_at)) then
    update public.deletion_fence_leases x set created_at=least(x.created_at,clock_timestamp()-interval '1 microsecond'),expires_at=clock_timestamp()
      where x.project_id=entry.project_id and x.object_kind='record' and x.object_id=entry.object_id
        and (x.owner_id,x.owner_generation,x.expires_at)=(lease.owner_id,lease.owner_generation,lease.expires_at);
  end if;
  audit_id:=record_platform_internal.record_deletion_recovery_id('rda_','houfeng.record-deletion.recovery-audit-id.v1',
    entry.deployment_id,entry.project_id,entry.operation_id,entry.entry_type);
  insert into public.record_deletion_audits(audit_id,operation_id,project_id,event_kind,reason_code,occurred_at)
    values(audit_id,entry.operation_id,entry.project_id,audit_kind,entry.reason_code,clock_timestamp())
    on conflict(operation_id,event_kind) do nothing;
  end if;
  if not exists(select 1 from public.record_deletion_audits a where a.operation_id=entry.operation_id and a.project_id=entry.project_id
      and a.event_kind=audit_kind and a.reason_code=entry.reason_code) then
    raise exception using errcode='42501',message='record recovery audit mismatch';
  end if;
  if delete_content then
    set constraints public.record_core_purge_receipts_operation_id_fkey immediate;
    if not exists(select 1 from public.record_core_purge_receipts x where x.operation_id=entry.operation_id and x.receipt_digest=proof) then
      raise exception using errcode='42501',message='record recovery receipt mismatch';
    end if;
  end if;
  -- Lock the cursor last and compare against the pair observed before effects.
  -- Any drift aborts the transaction including the core receipt and content.
  insert into public.deletion_replay_state(project_id,applied_ledger_sequence,applied_ledger_hash,updated_at)
    values(entry.project_id,0,decode(repeat('00',32),'hex'),clock_timestamp()) on conflict(project_id) do nothing;
  select x.* into strict cursor_row from public.deletion_replay_state x where x.project_id=entry.project_id for update;
  if (cursor_row.applied_ledger_sequence,cursor_row.applied_ledger_hash) is distinct from (old_cursor_sequence,old_cursor_hash) then
    raise exception using errcode='40001',message='record recovery cursor changed';
  end if;
  if (old_cursor_sequence,old_cursor_hash) is distinct from (entry.ledger_sequence,entry.ledger_entry_hash) then
    update public.deletion_replay_state x set applied_ledger_sequence=entry.ledger_sequence,
      applied_ledger_hash=entry.ledger_entry_hash,updated_at=clock_timestamp()
      where x.project_id=entry.project_id
        and (x.applied_ledger_sequence,x.applied_ledger_hash)=(old_cursor_sequence,old_cursor_hash);
    if not found then raise exception using errcode='40001',message='record recovery cursor changed'; end if;
  end if;
  delete from record_platform_internal.record_deletion_effect_scopes x where x.transaction_id=pg_current_xact_id()
    and x.backend_pid=pg_backend_pid() and x.record_id=entry.object_id and x.operation_id=entry.operation_id and x.effect_kind='recovery';
  delete from record_platform_internal.record_deletion_recovery_sessions x where x.transaction_id=pg_current_xact_id() and x.backend_pid=pg_backend_pid();
  return query select entry.ledger_sequence,entry.ledger_entry_hash,digest,delete_content;
end $$;

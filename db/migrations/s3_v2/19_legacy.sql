-- Presigned upload authority survives its business rows and any known version
-- deletion. Empty record_id records an as-yet unbound draft; later associations
-- are appended, never substituted for the original provenance.
create table record_platform_internal.s3_legacy_upload_evidence (
  upload_id text not null,
  attachment_id text not null,
  draft_id text not null,
  temporary_object_key text not null,
  record_id text not null,
  primary key(upload_id,attachment_id,draft_id,temporary_object_key,record_id)
);
create trigger s3_legacy_upload_evidence_immutable before update or delete or truncate
  on record_platform_internal.s3_legacy_upload_evidence for each statement
  execute function record_platform_internal.local_blob_immutable_identity();
revoke all on record_platform_internal.s3_legacy_upload_evidence from public;

-- The cutover inventory records possible presigned authority even when every
-- upload row and known object version disappeared before this migration.
create table record_platform_internal.s3_legacy_cutover_records (record_id text primary key);
create table record_platform_internal.s3_legacy_cutover_drafts (draft_id text primary key);
create trigger s3_legacy_cutover_records_immutable before update or delete or truncate
  on record_platform_internal.s3_legacy_cutover_records for each statement
  execute function record_platform_internal.local_blob_immutable_identity();
create trigger s3_legacy_cutover_drafts_immutable before update or delete or truncate
  on record_platform_internal.s3_legacy_cutover_drafts for each statement
  execute function record_platform_internal.local_blob_immutable_identity();
revoke all on record_platform_internal.s3_legacy_cutover_records,record_platform_internal.s3_legacy_cutover_drafts from public;

create function record_platform_internal.s3_legacy_capture_upload()
returns trigger language plpgsql volatile security definer set search_path=pg_catalog as $$
declare item jsonb; rid text;
begin
  for item in select x from (values (to_jsonb(old)),(to_jsonb(new))) v(x) where x is not null loop
    if item->>'transport_kind'='s3' and item->>'temporary_object_key' is not null then
      select coalesce(a.record_id,d.record_id) into rid from public.record_attachments a
        left join public.record_drafts d on d.draft_id=a.draft_id where a.attachment_id=item->>'attachment_id';
      insert into record_platform_internal.s3_legacy_upload_evidence
        values(item->>'upload_id',item->>'attachment_id',item->>'origin_draft_id',item->>'temporary_object_key','')
        on conflict do nothing;
      if rid is not null then
        insert into record_platform_internal.s3_legacy_upload_evidence
          values(item->>'upload_id',item->>'attachment_id',item->>'origin_draft_id',item->>'temporary_object_key',rid)
          on conflict do nothing;
      end if;
    end if;
  end loop;
  return coalesce(new,old);
end $$;
revoke all on function record_platform_internal.s3_legacy_capture_upload() from public;

create function record_platform_internal.s3_legacy_capture_parent()
returns trigger language plpgsql volatile security definer set search_path=pg_catalog as $$
declare item jsonb; rid text; publication text;
begin
  if tg_table_name='record_drafts' and tg_op='DELETE' then
    publication:=current_setting('houfeng.s3_legacy_draft_publication',true);
    perform set_config('houfeng.s3_legacy_draft_publication','',true);
    if split_part(publication,':',1)=old.draft_id and split_part(publication,':',2) ~ '^(rec_[a-z0-9]{1,64}|rec2_[0-9a-f]{32})$'
      and exists(select 1 from record_platform_internal.s3_legacy_cutover_drafts d where d.draft_id=old.draft_id) then
      insert into record_platform_internal.s3_legacy_cutover_records values(split_part(publication,':',2)) on conflict do nothing;
    end if;
  end if;
  for item in select x from (values (to_jsonb(old)),(to_jsonb(new))) v(x) where x is not null loop
    rid:=item->>'record_id';
    if rid is null and tg_table_name='record_attachments' and item->>'draft_id' is not null then
      select d.record_id into rid from public.record_drafts d where d.draft_id=item->>'draft_id';
    end if;
    if rid is not null then
      if tg_table_name='record_drafts' and exists(select 1 from record_platform_internal.s3_legacy_cutover_drafts d
        where d.draft_id=item->>'draft_id') then
        insert into record_platform_internal.s3_legacy_cutover_records values(rid) on conflict do nothing;
      end if;
      insert into record_platform_internal.s3_legacy_upload_evidence
        select e.upload_id,e.attachment_id,e.draft_id,e.temporary_object_key,rid
        from record_platform_internal.s3_legacy_upload_evidence e
        where e.record_id='' and ((tg_table_name='record_attachments' and e.attachment_id=item->>'attachment_id')
          or (tg_table_name='record_drafts' and e.draft_id=item->>'draft_id'))
        on conflict do nothing;
    end if;
  end loop;
  return coalesce(new,old);
end $$;
revoke all on function record_platform_internal.s3_legacy_capture_parent() from public;

lock table public.records,public.attachment_uploads,public.record_attachments,public.record_drafts in share row exclusive mode;
insert into record_platform_internal.s3_legacy_upload_evidence
  select u.upload_id,u.attachment_id,u.origin_draft_id,u.temporary_object_key,r.record_id
  from public.attachment_uploads u
  left join public.record_attachments a on a.attachment_id=u.attachment_id
  left join public.record_drafts d on d.draft_id=a.draft_id
  cross join lateral (select ''::text as record_id union select coalesce(a.record_id,d.record_id)
    where coalesce(a.record_id,d.record_id) is not null) r
  where u.transport_kind='s3' and u.temporary_object_key is not null
  on conflict do nothing;
-- Every pre-C87 S3 upload obligation was created by the presigned flow.
-- Its durable registration and target rows can still establish provenance
-- when the upload or attachment has already gone. An empty key means the old
-- key is no longer recoverable, not that the presigned authority was closed.
insert into record_platform_internal.s3_legacy_upload_evidence
  select o.origin_id,coalesce(u.attachment_id,t.attachment_id,''),
    coalesce(u.origin_draft_id,(convert_from(o.registration_command,'UTF8')::jsonb)->>'draft_id',''),
    coalesce(u.temporary_object_key,''),r.record_id
  from public.record_write_obligations o
  left join public.attachment_uploads u on u.upload_id=o.origin_id
  left join public.record_attachments a on a.attachment_id=u.attachment_id
  left join public.record_drafts d on d.draft_id=coalesce(a.draft_id,u.origin_draft_id,
    (convert_from(o.registration_command,'UTF8')::jsonb)->>'draft_id')
  left join public.record_write_obligation_targets t on t.obligation_id=o.obligation_id
  cross join lateral (select ''::text as record_id union select o.record_id where o.record_id is not null
    union select t.record_id where t.record_id is not null
    union select coalesce(a.record_id,d.record_id) where coalesce(a.record_id,d.record_id) is not null) r
  where o.backend_kind='s3' and o.origin_kind='upload'
  on conflict do nothing;

-- The released C85 genesis is local-only, and supported ordinary operations
-- preserve that backend. A C84 origin or any contrary S3 evidence leaves the
-- prior route unknown, even if the currently configured route happens to be local.
do $migration$
declare local_genesis boolean; predecessor boolean;
begin
  select exists(select 1 from public.app_acl_manifest_head) into predecessor;
  if predecessor then
    select exists(select 1 from public.app_acl_manifest_revisions genesis
      where genesis.manifest_revision=1 and genesis.canonical_migration_set=(
        select convert_to('HOUFENG-APP-MIGRATION-SET-V1','UTF8') ||
          string_agg(int4send(octet_length(m.name))||convert_to(m.name,'UTF8')||decode(m.checksum,'hex'),''::bytea order by m.name collate "C")
        from public.schema_migrations m where m.name<>'0087_record_deletion_s3_v2.sql')
      and exists(select 1 from public.schema_migrations m where m.name='0085_ordinary_compose_retained_attachment_gc.sql'))
      and not exists(select 1 from record_platform_internal.s3_legacy_upload_evidence)
      and not exists(select 1 from public.attachment_uploads where transport_kind='s3')
      and not exists(select 1 from public.record_write_obligations where backend_kind='s3')
      and not exists(select 1 from public.blob_objects where backend_kind='s3')
      and not exists(select 1 from public.blob_publication_intents where backend_kind='s3')
      and not exists(select 1 from public.blob_gc_deletions where backend_kind='s3')
      and not exists(select 1 from public.record_export_artifacts where backend_kind='s3')
      and not exists(select 1 from public.record_import_artifacts where backend_kind='s3') into local_genesis;
    if not local_genesis then
      insert into record_platform_internal.s3_legacy_cutover_records select record_id from public.records;
      insert into record_platform_internal.s3_legacy_cutover_drafts select draft_id from public.record_drafts;
    end if;
  end if;
end
$migration$;

create trigger s3_legacy_capture_upload after insert or update or delete on public.attachment_uploads
  for each row execute function record_platform_internal.s3_legacy_capture_upload();
create trigger s3_legacy_capture_attachment after insert or update or delete on public.record_attachments
  for each row execute function record_platform_internal.s3_legacy_capture_parent();
create trigger s3_legacy_capture_draft after insert or update or delete on public.record_drafts
  for each row execute function record_platform_internal.s3_legacy_capture_parent();

-- Multiple registrations may race, but only one may become a physical S3
-- upload dispatch for a given publication, including after an unknown return.
create function record_platform_internal.s3_upload_dispatch_guard()
returns trigger language plpgsql volatile security definer set search_path=pg_catalog as $$
begin
  if new.backend_kind='s3' and new.origin_kind='upload' and old.dispatch_id is null and new.dispatch_id is not null then
    perform 1 from public.blob_publication_intents p where p.publication_id=new.publication_id for update;
    if not found or exists(select 1 from public.record_write_obligations o
      where o.publication_id=new.publication_id and o.obligation_id<>new.obligation_id and o.dispatch_id is not null) then
      raise exception using errcode='55000',message='S3 upload publication already dispatched';
    end if;
  end if;
  return new;
end $$;
revoke all on function record_platform_internal.s3_upload_dispatch_guard() from public;
create trigger s3_upload_dispatch_guard before update on public.record_write_obligations
  for each row execute function record_platform_internal.s3_upload_dispatch_guard();

create function record_platform_internal.s3_legacy_issuance_guard(rid text)
returns void language plpgsql volatile security definer set search_path=pg_catalog as $$
begin
  begin
    lock table public.attachment_uploads,public.record_attachments,public.record_drafts in share row exclusive mode nowait;
  exception when lock_not_available then
    raise exception using errcode='40001',message='legacy S3 upload route busy';
  end;
  if exists(select 1 from record_platform_internal.s3_legacy_cutover_records r where r.record_id=rid)
    or exists(select 1 from record_platform_internal.s3_legacy_upload_evidence e where e.record_id=rid) then
    raise exception using errcode='55000',message='legacy S3 upload closure unresolved';
  end if;
end $$;
revoke all on function record_platform_internal.s3_legacy_issuance_guard(text) from public;

do $migration$
declare definition text; anchor text; replacement text;
begin
  definition:=pg_get_functiondef('public.record_deletion_issue(bytea)'::regprocedure);
  anchor:='  select * into strict snapshot from record_platform_internal.record_deletion_issuer_snapshot(preview.record_id);';
  replacement:='  perform record_platform_internal.s3_legacy_issuance_guard(preview.record_id);'||E'\n'||anchor;
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then
    raise exception 'C87 issue predecessor mismatch'; end if;
  execute replace(definition,anchor,replacement);

  definition:=pg_get_functiondef('public.record_deletion_inventory_lock(bytea)'::regprocedure);
  anchor:='  target_record := command->>''record_id'';';
  replacement:=anchor||E'\n'||'  perform record_platform_internal.s3_legacy_issuance_guard(target_record);';
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then
    raise exception 'C87 inventory lock predecessor mismatch'; end if;
  execute replace(definition,anchor,replacement);

  definition:=pg_get_functiondef('record_platform_internal.local_blob_adapter_purge_authority(bytea)'::regprocedure);
  anchor:='  return v;';
  replacement:='  perform record_platform_internal.s3_legacy_issuance_guard(target_record);'||E'\n'||anchor;
  if (length(definition)-length(replace(definition,anchor,'')))/length(anchor)<>1 then
    raise exception 'C87 local attachment authority predecessor mismatch'; end if;
  execute replace(definition,anchor,replacement);
end
$migration$;

package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// The installed authority must remain immutable, and recovery must defer only
// its receipt's operation FK while rebuilding a missing terminal projection.
func verifyRecordDeletionAuthorityCatalog(ctx context.Context, tx pgx.Tx, input appACLEffectiveCatalogVerifierInput) error {
	requiresC82, requiresC83, requiresC84, requiresC85, requiresC87, requiresC88, requiresC89, requiresC90, requiresC91, requiresC92, requiresRecovery := false, false, false, false, false, false, false, false, false, false, false
	for _, object := range input.Contract.ManagedObjects {
		if object.ObjectClass == AppACLObjectClassTable && object.SchemaName == appACLManagedInternalSchemaR1 {
			requiresC82 = requiresC82 || object.ObjectIdentity == "compose_membership_c82_binding"
			requiresC83 = requiresC83 || object.ObjectIdentity == "compose_membership_c83_binding"
			requiresC84 = requiresC84 || object.ObjectIdentity == "compose_source_membership_c84"
			requiresC85 = requiresC85 || object.ObjectIdentity == "compose_membership_c85_binding"
			requiresC87 = requiresC87 || object.ObjectIdentity == "s3_purge_preparations"
			requiresC88 = requiresC88 || object.ObjectIdentity == "compose_membership_c88_binding"
			requiresC89 = requiresC89 || object.ObjectIdentity == "compose_membership_c89_binding"
			requiresC90 = requiresC90 || object.ObjectIdentity == "compose_membership_c90_binding"
			requiresC91 = requiresC91 || object.ObjectIdentity == "compose_membership_c91_binding"
			requiresC92 = requiresC92 || object.ObjectIdentity == "compose_membership_c92_binding"
			requiresRecovery = requiresRecovery || object.ObjectIdentity == "source_compose_recovery_anchor"
		}
	}
	matcherHash, heartbeatHash := "", ""
	if requiresC84 {
		var err error
		matcherHash, heartbeatHash, err = composeSourceMembershipReplacementHashes()
		if err != nil {
			return err
		}
	}
	if requiresRecovery {
		var err error
		matcherHash, heartbeatHash, err = sourceRecoveryMembershipReplacementHashes()
		if err != nil {
			return err
		}
	}
	var c85 ordinaryComposeC85CatalogHashes
	if requiresC85 {
		var err error
		c85, err = ordinaryComposeC85ExpectedCatalogHashes()
		if err != nil {
			return err
		}
	}
	if requiresC87 {
		migration, err := ordinaryComposeC87Bytes()
		if err != nil {
			return err
		}
		body, err := composeMembershipSQLBody(string(migration), "record_platform_internal.compose_membership_matches_manifest")
		if err != nil {
			return err
		}
		c85.membershipMatcher = composeMembershipBodyHash(body)
	}
	if requiresC88 {
		migration, err := ordinaryComposeC88Bytes()
		if err != nil {
			return err
		}
		body, err := composeMembershipSQLBody(string(migration), "record_platform_internal.compose_membership_matches_manifest")
		if err != nil {
			return err
		}
		c85.membershipMatcher = composeMembershipBodyHash(body)
	}
	if requiresC89 {
		migration, err := ordinaryComposeC89Bytes()
		if err != nil {
			return err
		}
		body, err := composeMembershipSQLBody(string(migration), "record_platform_internal.compose_membership_matches_manifest")
		if err != nil {
			return err
		}
		c85.membershipMatcher = composeMembershipBodyHash(body)
	}
	if requiresC90 {
		migration, err := ordinaryComposeC90Bytes()
		if err != nil {
			return err
		}
		body, err := composeMembershipSQLBody(string(migration), "record_platform_internal.compose_membership_matches_manifest")
		if err != nil {
			return err
		}
		c85.membershipMatcher = composeMembershipBodyHash(body)
	}
	if requiresC91 {
		migration, err := ordinaryComposeC91Bytes()
		if err != nil {
			return err
		}
		body, err := composeMembershipSQLBody(string(migration), "record_platform_internal.compose_membership_matches_manifest")
		if err != nil {
			return err
		}
		c85.membershipMatcher = composeMembershipBodyHash(body)
	}
	if requiresC92 {
		migration, err := ordinaryComposeC92Bytes()
		if err != nil {
			return err
		}
		body, err := composeMembershipSQLBody(string(migration), "record_platform_internal.compose_membership_matches_manifest")
		if err != nil {
			return err
		}
		c85.membershipMatcher = composeMembershipBodyHash(body)
	}
	var valid bool
	err := tx.QueryRow(ctx, `select exists (
		select 1 from pg_catalog.pg_trigger t
		join pg_catalog.pg_class c on c.oid=t.tgrelid
		join pg_catalog.pg_namespace n on n.oid=c.relnamespace
		join pg_catalog.pg_proc f on f.oid=t.tgfoid
		join pg_catalog.pg_namespace fn on fn.oid=f.pronamespace
		where n.nspname='record_platform_internal' and c.relname='record_deletion_verified_entries'
		  and c.relkind='r' and pg_get_userbyid(c.relowner)=$1
		  and t.tgname='record_deletion_verified_entry_immutable' and t.tgtype=27
		  and not t.tgisinternal and t.tgenabled='O' and t.tgconstraint=0
		  and t.tgparentid=0 and not t.tgdeferrable and not t.tginitdeferred
		  and t.tgqual is null and t.tgnargs=0 and octet_length(t.tgargs)=0
		  and t.tgattr=''::int2vector and t.tgoldtable is null and t.tgnewtable is null
		  and fn.nspname='record_platform_internal' and f.proname='enforce_client_purge_receipt_immutable'
		  and f.pronargs=0 and f.prokind='f' and not f.prosecdef and pg_get_userbyid(f.proowner)=$1
	) and exists (
		select 1 from pg_catalog.pg_trigger t
		join pg_catalog.pg_class c on c.oid=t.tgrelid
		join pg_catalog.pg_namespace n on n.oid=c.relnamespace
		join pg_catalog.pg_proc f on f.oid=t.tgfoid
		join pg_catalog.pg_namespace fn on fn.oid=f.pronamespace
		join pg_catalog.pg_constraint k on k.oid=t.tgconstraint
		where n.nspname='record_platform_internal' and c.relname='record_deletion_owner_commit_checks'
		  and c.relkind='r' and pg_get_userbyid(c.relowner)=$1
		  and t.tgname='record_deletion_owner_commit_check' and t.tgtype=5
		  and not t.tgisinternal and t.tgenabled='O' and t.tgparentid=0
		  and t.tgdeferrable and t.tginitdeferred and t.tgqual is null
		  and t.tgnargs=0 and octet_length(t.tgargs)=0 and t.tgattr=''::int2vector
		  and t.tgoldtable is null and t.tgnewtable is null
		  and k.contype='t' and k.conrelid=c.oid and k.condeferrable and k.condeferred
		  and fn.nspname='record_platform_internal' and f.proname='record_deletion_owner_commit_trigger'
		  and f.pronargs=0 and f.prokind='f' and f.prosecdef and pg_get_userbyid(f.proowner)=$1
	) and exists (
		select 1 from pg_catalog.pg_trigger t
		join pg_catalog.pg_class c on c.oid=t.tgrelid
		join pg_catalog.pg_namespace n on n.oid=c.relnamespace
		join pg_catalog.pg_proc f on f.oid=t.tgfoid
		join pg_catalog.pg_namespace fn on fn.oid=f.pronamespace
		where n.nspname='public' and c.relname='attachment_purge_workspace_targets'
		  and c.relkind='r' and pg_get_userbyid(c.relowner)=$1
		  and t.tgname='attachment_purge_workspace_target_immutable' and t.tgtype=27
		  and not t.tgisinternal and t.tgenabled='O' and t.tgconstraint=0
		  and t.tgparentid=0 and not t.tgdeferrable and not t.tginitdeferred
		  and t.tgqual is null and t.tgnargs=0 and octet_length(t.tgargs)=0
		  and t.tgattr=''::int2vector and t.tgoldtable is null and t.tgnewtable is null
		  and fn.nspname='record_platform_internal' and f.proname='local_blob_immutable_identity'
		  and f.pronargs=0 and f.prokind='f' and not f.prosecdef and pg_get_userbyid(f.proowner)=$1
	) and exists (
		select 1 from pg_catalog.pg_proc f
		join pg_catalog.pg_namespace n on n.oid=f.pronamespace
		where n.nspname='record_platform_internal' and f.proname='record_deletion_completed_obligation_v2'
		  and f.pronargs=1 and f.proargtypes='25'::oidvector and f.prokind='f'
		  and f.prorettype='pg_catalog.bool'::regtype and not f.proretset and f.prosecdef
		  and pg_get_userbyid(f.proowner)=$1 and f.proconfig=array['search_path=pg_catalog']::text[]
		  and (not $7::boolean or encode(pg_catalog.sha256(pg_catalog.convert_to(f.prosrc,'UTF8')),'hex')=$9::text)
		  and not exists(select 1 from aclexplode(coalesce(f.proacl,acldefault('f',f.proowner))) a
		    where a.privilege_type='EXECUTE' and a.grantee<>f.proowner)
	) and exists (
		select 1 from pg_catalog.pg_constraint fk
		where fk.conrelid='public.record_core_purge_receipts'::regclass
		  and fk.conname='record_core_purge_receipts_operation_id_fkey' and fk.contype='f'
		  and fk.confrelid='public.record_purge_operations'::regclass
		  and fk.condeferrable and not fk.condeferred and fk.convalidated
		  and fk.confupdtype='a' and fk.confdeltype='r' and fk.confmatchtype='s'
		  and fk.conkey=array[(select attnum from pg_attribute where attrelid=fk.conrelid and attname='operation_id')]::smallint[]
		  and fk.confkey=array[(select attnum from pg_attribute where attrelid=fk.confrelid and attname='operation_id')]::smallint[]
	) and exists (
		select 1 from pg_catalog.pg_proc f
		join pg_catalog.pg_namespace n on n.oid=f.pronamespace
		where n.nspname='record_platform_internal' and f.proname='validate_record_revision_primary_subject'
		  and f.pronargs=0 and f.prokind='f' and f.prorettype='pg_catalog.trigger'::regtype
		  and f.prosecdef and pg_get_userbyid(f.proowner)=$1
		  and f.proconfig=array['search_path=pg_catalog']::text[]
		  and not exists(select 1 from aclexplode(coalesce(f.proacl,acldefault('f',f.proowner))) a
		    where a.privilege_type='EXECUTE' and a.grantee<>f.proowner)
		  and (select count(*) from pg_trigger t where t.tgfoid=f.oid)=2
		  and not exists (
		    select 1 from (values
		      ('record_revisions','record_revisions_require_primary_subject',5),
		      ('record_revision_subjects','record_revision_subjects_require_primary_subject',13)
		    ) expected(relation_name,trigger_name,event_type)
		    where not exists(select 1 from pg_trigger t
		      join pg_class c on c.oid=t.tgrelid join pg_namespace cn on cn.oid=c.relnamespace
		      join pg_constraint k on k.oid=t.tgconstraint
		      where cn.nspname='public' and c.relname=expected.relation_name
		        and c.relkind='r' and pg_get_userbyid(c.relowner)=$1
		        and not c.relrowsecurity and not c.relforcerowsecurity
		        and t.tgname=expected.trigger_name and t.tgtype=expected.event_type and t.tgfoid=f.oid
		        and not t.tgisinternal and t.tgenabled='O' and t.tgparentid=0
		        and t.tgdeferrable and t.tginitdeferred and t.tgqual is null
		        and t.tgnargs=0 and octet_length(t.tgargs)=0 and t.tgattr=''::int2vector
		        and t.tgoldtable is null and t.tgnewtable is null
		        and k.contype='t' and k.conrelid=c.oid and k.condeferrable and k.condeferred)
		  )
	) and exists (
		select 1 from pg_catalog.pg_trigger t
		join pg_catalog.pg_class c on c.oid=t.tgrelid
		join pg_catalog.pg_namespace n on n.oid=c.relnamespace
		join pg_catalog.pg_proc f on f.oid=t.tgfoid
		join pg_catalog.pg_namespace fn on fn.oid=f.pronamespace
		where n.nspname='record_platform_internal' and c.relname='compose_membership_transition'
		  and c.relkind='r' and pg_get_userbyid(c.relowner)=$1
		  and not c.relrowsecurity and not c.relforcerowsecurity
		  and t.tgname='compose_membership_transition_immutable' and t.tgtype=58
		  and not t.tgisinternal and t.tgenabled='O' and t.tgconstraint=0
		  and t.tgparentid=0 and not t.tgdeferrable and not t.tginitdeferred
		  and t.tgqual is null and t.tgnargs=0 and octet_length(t.tgargs)=0
		  and t.tgattr=''::int2vector and t.tgoldtable is null and t.tgnewtable is null
		  and fn.nspname='record_platform_internal' and f.proname='reject_immutable_mutation'
		  and f.pronargs=0 and f.prokind='f' and pg_get_userbyid(f.proowner)=$1
	) and exists (
		select 1 from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
		where n.nspname='record_platform_internal' and c.relname='compose_membership_transition'
		  and (select count(*) from pg_attribute a where a.attrelid=c.oid and a.attnum>0 and not a.attisdropped)=6
		  and not exists(select 1 from (values
		    ('singleton','pg_catalog.bool'::regtype), ('activation_command','pg_catalog.bytea'::regtype),
		    ('rotation_command','pg_catalog.bytea'::regtype), ('rotation_receipt','pg_catalog.bytea'::regtype),
		    ('manifest_digest','pg_catalog.bytea'::regtype), ('migration_set_digest','pg_catalog.bytea'::regtype)
		  ) expected(name,typ) where not exists(select 1 from pg_attribute a where a.attrelid=c.oid
		    and a.attname=expected.name and a.atttypid=expected.typ and a.attnotnull and not a.attisdropped))
		  and exists(select 1 from pg_constraint k where k.conrelid=c.oid and k.contype='p'
		    and k.convalidated and not k.condeferrable and k.conkey=array[
		      (select a.attnum from pg_attribute a where a.attrelid=c.oid and a.attname='singleton')]::smallint[])
		  and (select count(*) from pg_constraint k where k.conrelid=c.oid and k.contype='c' and k.convalidated)=6
	) and exists (
		select 1 from pg_catalog.pg_proc f join pg_catalog.pg_namespace n on n.oid=f.pronamespace
		where n.nspname='public' and f.proname='record_platform_compose_membership_heartbeat'
		  and f.proargtypes='17'::oidvector and f.prorettype='pg_catalog.timestamptz'::regtype
		  and f.prokind='f' and not f.proretset and f.prosecdef and pg_get_userbyid(f.proowner)=$1
		  and f.proconfig=array['search_path=pg_catalog']::text[]
		  and strpos(f.prosrc, 'record_platform_projection_read_uint64_v1(command,143)<>1')>0
		  and strpos(f.prosrc, 'contract.active_domain_identity_epoch is distinct from 1')>0
	) and exists (
		select 1 from pg_catalog.pg_trigger t
		join pg_catalog.pg_class c on c.oid=t.tgrelid
		join pg_catalog.pg_namespace n on n.oid=c.relnamespace
		join pg_catalog.pg_proc f on f.oid=t.tgfoid
		join pg_catalog.pg_namespace fn on fn.oid=f.pronamespace
		where n.nspname='public' and c.relname='deployment_membership' and c.relkind='r'
		  and pg_get_userbyid(c.relowner)=$1 and t.tgname='source_membership_effect_guard'
		  and t.tgtype=23 and not t.tgisinternal and t.tgenabled='O' and t.tgconstraint=0
		  and t.tgparentid=0 and not t.tgdeferrable and not t.tginitdeferred
		  and t.tgqual is null and t.tgnargs=0 and octet_length(t.tgargs)=0
		  and t.tgattr=''::int2vector and t.tgoldtable is null and t.tgnewtable is null
		  and fn.nspname='record_platform_internal' and f.proname='source_membership_effect_guard'
		  and f.pronargs=0 and f.prokind='f' and f.prorettype='pg_catalog.trigger'::regtype
		  and f.prosecdef and pg_get_userbyid(f.proowner)=$1
		  and f.proconfig=array['search_path=pg_catalog']::text[]
	) and exists (
		select 1 from pg_catalog.pg_proc f join pg_catalog.pg_namespace n on n.oid=f.pronamespace
		where n.nspname='public' and f.proname='record_processor_worker_admit'
		  and f.proargtypes='25 25 25 25'::oidvector and f.prorettype='pg_catalog.void'::regtype
		  and f.prokind='f' and not f.proretset and f.prosecdef and pg_get_userbyid(f.proowner)=$1
		  and f.proconfig=array['search_path=pg_catalog']::text[]
		  and not exists(select 1 from aclexplode(coalesce(f.proacl,acldefault('f',f.proowner))) a
		    where a.privilege_type='EXECUTE' and a.grantee=0)
	) and not exists (
		select 1 from (values
		  ('record_platform_compose_inventory_upgrade', '17 17'::oidvector, 'pg_catalog.bytea'::regtype, false),
		  ('record_platform_compose_membership_heartbeat_v2', '17'::oidvector, 'pg_catalog.timestamptz'::regtype, true)
		) expected(function_name, argument_types, result_type, authority_execute)
		where not exists (
		  select 1 from pg_catalog.pg_proc f
		  join pg_catalog.pg_namespace n on n.oid=f.pronamespace
		  where n.nspname='public' and f.proname=expected.function_name
		    and f.proargtypes=expected.argument_types and f.prorettype=expected.result_type
		    and f.prokind='f' and not f.proretset and f.prosecdef
		    and pg_get_userbyid(f.proowner)=$1 and f.proconfig=array['search_path=pg_catalog']::text[]
		    and not exists(select 1 from aclexplode(coalesce(f.proacl,acldefault('f',f.proowner))) a
		      where a.privilege_type='EXECUTE' and a.grantee<>f.proowner
		        and (not expected.authority_execute or a.grantee is distinct from
		          (select oid from pg_catalog.pg_roles where rolname='houfeng_records_authority')
		          or a.is_grantable))
		    and (not expected.authority_execute or not exists(select 1 from pg_catalog.pg_roles
		      where rolname='houfeng_records_authority') or exists (
		        select 1 from aclexplode(coalesce(f.proacl,acldefault('f',f.proowner))) a
		        join pg_catalog.pg_roles r on r.oid=a.grantee
		        where r.rolname='houfeng_records_authority' and a.privilege_type='EXECUTE'
		          and not a.is_grantable))
		)
	) and (not $2::boolean or (
		exists (
		  select 1 from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
		  join pg_catalog.pg_trigger t on t.tgrelid=c.oid
		  join pg_catalog.pg_proc f on f.oid=t.tgfoid
		  join pg_catalog.pg_namespace fn on fn.oid=f.pronamespace
		  where n.nspname='record_platform_internal' and c.relname='compose_membership_c82_binding'
		    and c.relkind='r' and pg_get_userbyid(c.relowner)=$1
		    and not c.relrowsecurity and not c.relforcerowsecurity
		    and t.tgname='compose_membership_c82_binding_immutable' and t.tgtype=58
		    and not t.tgisinternal and t.tgenabled='O' and t.tgconstraint=0
		    and t.tgparentid=0 and not t.tgdeferrable and not t.tginitdeferred
		    and t.tgqual is null and t.tgnargs=0 and octet_length(t.tgargs)=0
		    and t.tgattr=''::int2vector and t.tgoldtable is null and t.tgnewtable is null
		    and fn.nspname='record_platform_internal' and f.proname='reject_immutable_mutation'
		    and f.pronargs=0 and f.prokind='f' and pg_get_userbyid(f.proowner)=$1
		    and f.proargtypes=''::oidvector and f.prorettype='pg_catalog.trigger'::regtype
		    and f.prosecdef and not f.proretset and not f.proisstrict and not f.proleakproof
		    and f.provolatile='v' and f.proparallel='u' and f.procost=100 and f.prorows=0
		    and f.provariadic=0 and f.prosupport=0 and f.pronargdefaults=0
		    and f.proallargtypes is null and f.proargmodes is null and f.prosqlbody is null
		    and f.proconfig=array['search_path=pg_catalog']::text[]
		    and (select lanname from pg_catalog.pg_language where oid=f.prolang)='plpgsql'
		    and encode(pg_catalog.sha256(pg_catalog.convert_to(f.prosrc,'UTF8')),'hex')='e1ed928efade366a5b999823bbd94356e8ea7463240ade0ca2023ce91ef8262a'
		    and not exists(select 1 from aclexplode(coalesce(f.proacl,acldefault('f',f.proowner))) a
		      where a.privilege_type='EXECUTE' and a.grantee<>f.proowner)
		    and (select count(*) from pg_catalog.pg_trigger other where other.tgrelid=c.oid and not other.tgisinternal)=1
		    and (select count(*) from pg_attribute a where a.attrelid=c.oid and a.attnum>0 and not a.attisdropped)=5
		    and c.relpersistence='p' and not c.relispartition
		    and not exists(select 1 from (values
		      (1, 'singleton','pg_catalog.bool'::regtype, 'true'),
		      (2, 'original_manifest','pg_catalog.bytea'::regtype, null),
		      (3, 'original_migrations','pg_catalog.bytea'::regtype, null),
		      (4, 'current_manifest','pg_catalog.bytea'::regtype, null),
		      (5, 'current_migrations','pg_catalog.bytea'::regtype, null)
		    ) expected(column_number,name,typ,default_expr) where not exists(select 1 from pg_attribute a
		      left join pg_attrdef d on d.adrelid=a.attrelid and d.adnum=a.attnum
		      where a.attrelid=c.oid and a.attnum=expected.column_number and a.attname=expected.name
		        and a.atttypid=expected.typ and a.attnotnull and not a.attisdropped
		        and a.atttypmod=-1 and a.attndims=0 and a.attcollation=0
		        and a.attidentity='' and a.attgenerated=''
		        and pg_get_expr(d.adbin,d.adrelid) is not distinct from expected.default_expr))
		    and exists(select 1 from pg_constraint k where k.conrelid=c.oid and k.contype='p'
		      and k.convalidated and not k.condeferrable and k.conkey=array[
		        (select a.attnum from pg_attribute a where a.attrelid=c.oid and a.attname='singleton')]::smallint[])
		    and (select count(*) from pg_constraint k where k.conrelid=c.oid and k.contype='c')=5
		    and not exists(select 1 from (values
		      ('compose_membership_c82_binding_singleton_check', 'singleton'),
		      ('compose_membership_c82_binding_original_manifest_check', '(octet_length(original_manifest) = 32)'),
		      ('compose_membership_c82_binding_original_migrations_check', '(octet_length(original_migrations) = 32)'),
		      ('compose_membership_c82_binding_current_manifest_check', '(octet_length(current_manifest) = 32)'),
		      ('compose_membership_c82_binding_current_migrations_check', '(octet_length(current_migrations) = 32)')
		    ) expected(name,expression) where not exists(select 1 from pg_constraint k
		      where k.conrelid=c.oid and k.conname=expected.name and k.contype='c'
		        and k.convalidated and not k.condeferrable and not k.condeferred
		        and k.conislocal and k.coninhcount=0 and not k.connoinherit
		        and pg_get_expr(k.conbin,k.conrelid)=expected.expression))
		) and not exists (
		  -- Hash source bytes from the compiled migration, never from another
		  -- catalog function. pg_get_functiondef formatting varies by PG patch.
		  select 1 from (values
		    ('record_platform_internal','bind_compose_membership_c82','17 17 17'::oidvector,'pg_catalog.void'::regtype,'plpgsql','a7b1079fad1fd48a959b19b43c71fc15dbe2bf94504c558e3ba44b9dd689ae03'),
		    ('record_platform_internal','compose_membership_matches_manifest','17 17 17 17'::oidvector,'pg_catalog.bool'::regtype,'sql',case when $7::boolean then $8::text when $4::boolean then $5::text when $3::boolean then '9fd77b5709b0ea997a48eb18a7160f043a592bcc528a64a7776969c7b086ef4a' else '129659956c52f27d541075393432285d95b9b4058ff0a0f58147bfb5e27681f4' end),
		    ('public','record_platform_compose_inventory_upgrade','17 17'::oidvector,'pg_catalog.bytea'::regtype,'plpgsql','da8f894bf324978060e4143dba883726b3ae516e9ae74059b4d728901770dd06'),
		    ('public','record_platform_compose_membership_heartbeat_v2','17'::oidvector,'pg_catalog.timestamptz'::regtype,'plpgsql',case when $4::boolean then $6::text else '8a2e180abc0db0953e43bec5640cec3802452b158a8c6266b16cef89d9ce1adf' end)
		  ) expected(schema_name,function_name,argument_types,result_type,language_name,source_hash)
		  where not exists(select 1 from pg_catalog.pg_proc f
		    join pg_catalog.pg_namespace n on n.oid=f.pronamespace
		    join pg_catalog.pg_language l on l.oid=f.prolang
		    where n.nspname=expected.schema_name and f.proname=expected.function_name
		      and f.proargtypes=expected.argument_types and f.prorettype=expected.result_type
		      and f.prokind='f' and not f.proretset and f.prosecdef and pg_get_userbyid(f.proowner)=$1
		      and f.proconfig=array['search_path=pg_catalog']::text[]
		      and l.lanname=expected.language_name and f.provolatile='v' and f.proparallel='u'
		      and not f.proisstrict and not f.proleakproof and f.procost=100 and f.prorows=0
		      and f.provariadic=0 and f.prosupport=0 and f.pronargdefaults=0
		      and f.proallargtypes is null and f.proargmodes is null and f.prosqlbody is null
		      and encode(pg_catalog.sha256(pg_catalog.convert_to(f.prosrc,'UTF8')),'hex')=expected.source_hash
		      and (expected.schema_name<>'record_platform_internal' or not exists (
		        select 1 from aclexplode(coalesce(f.proacl,acldefault('f',f.proowner))) a
		        where a.privilege_type='EXECUTE' and a.grantee<>f.proowner)))
		)
	)
	)`, input.MigratorRole, requiresC82, requiresC83, requiresC84, matcherHash, heartbeatHash, requiresC85, c85.membershipMatcher, c85.completedObligation).Scan(&valid)
	if err != nil {
		return fmt.Errorf("read record deletion authority catalog: %w", err)
	}
	if !valid {
		return fmt.Errorf("record deletion authority, deferred primary-subject validator or recovery receipt constraint differs")
	}
	if requiresC83 {
		snapshotHash := "71836bc30d6ff0f48eba3aa243157fcbf048ae610a8f78b142abea773c6ee62f"
		restoreHash := "2393b52310ec334a18d0e9351d587702e5b5745748275e68a9e7dde0d87c95f8"
		if requiresC85 {
			restoreHash = c85.restoreMatcher
		}
		if requiresRecovery {
			var err error
			snapshotHash, restoreHash, err = sourceRecoveryObligationReplacementHashes()
			if err != nil {
				return err
			}
		}
		if err := verifyComposeLocalRestoreCatalogWithHashes(ctx, tx, input.MigratorRole, snapshotHash, restoreHash); err != nil {
			return err
		}
	}
	if requiresC84 {
		if err := verifyComposeSourceMembershipCatalog(ctx, tx, input.MigratorRole); err != nil {
			return err
		}
	}
	if requiresC85 {
		if err := verifyOrdinaryComposeC85Catalog(ctx, tx, input.MigratorRole, c85); err != nil {
			return err
		}
	}
	if requiresC87 {
		if err := verifyOrdinaryComposeC87CatalogWithPolicy(ctx, tx, input.MigratorRole, requiresC88); err != nil {
			return err
		}
	}
	if requiresC88 {
		if err := verifyOrdinaryComposeC88CatalogWithSuccessor(ctx, tx, input.MigratorRole, requiresC89); err != nil {
			return err
		}
	}
	if requiresC89 {
		if err := verifyOrdinaryComposeC89Catalog(ctx, tx, input.MigratorRole); err != nil {
			return err
		}
	}
	if requiresC90 {
		if err := verifyOrdinaryComposeC90Catalog(ctx, tx, input.MigratorRole); err != nil {
			return err
		}
	}
	if requiresC91 {
		if err := verifyOrdinaryComposeC91Catalog(ctx, tx, input.MigratorRole); err != nil {
			return err
		}
	}
	if requiresC92 {
		if err := verifyOrdinaryComposeC92Catalog(ctx, tx, input.MigratorRole); err != nil {
			return err
		}
	}
	if requiresRecovery {
		return verifySourceRecoveryCatalog(ctx, tx, input.MigratorRole)
	}
	return nil
}

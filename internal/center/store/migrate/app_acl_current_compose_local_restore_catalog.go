package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// The C83 binding is the durable authorization for the original signed
// transition. Its immutable trigger and exact singleton constraints are part
// of admission, as is the provenance trigger used by GC after a restore.
func verifyComposeLocalRestoreCatalog(ctx context.Context, tx pgx.Tx, owner string) error {
	return verifyComposeLocalRestoreCatalogWithMatcher(ctx, tx, owner, "2393b52310ec334a18d0e9351d587702e5b5745748275e68a9e7dde0d87c95f8")
}

func verifyComposeLocalRestoreCatalogWithMatcher(ctx context.Context, tx pgx.Tx, owner, restoreMatcherHash string) error {
	return verifyComposeLocalRestoreCatalogWithHashes(ctx, tx, owner, "71836bc30d6ff0f48eba3aa243157fcbf048ae610a8f78b142abea773c6ee62f", restoreMatcherHash)
}

func verifyComposeLocalRestoreCatalogWithHashes(ctx context.Context, tx pgx.Tx, owner, snapshotHash, restoreMatcherHash string) error {
	var valid bool
	err := tx.QueryRow(ctx, `select
	  exists (select 1 from pg_catalog.pg_class c
	    join pg_catalog.pg_namespace n on n.oid=c.relnamespace
	    where n.nspname='record_platform_internal' and c.relname='compose_membership_c83_binding'
	      and c.relkind='r' and c.relpersistence='p' and not c.relispartition
	      and not c.relrowsecurity and not c.relforcerowsecurity and pg_get_userbyid(c.relowner)=$1
	      and (select count(*) from pg_attribute a where a.attrelid=c.oid and a.attnum>0 and not a.attisdropped)=7
	      and not exists(select 1 from (values
	        (1,'singleton','pg_catalog.bool'::regtype,'true'),
	        (2,'original_manifest','pg_catalog.bytea'::regtype,null),
	        (3,'original_migrations','pg_catalog.bytea'::regtype,null),
	        (4,'predecessor_manifest','pg_catalog.bytea'::regtype,null),
	        (5,'predecessor_migrations','pg_catalog.bytea'::regtype,null),
	        (6,'current_manifest','pg_catalog.bytea'::regtype,null),
	        (7,'current_migrations','pg_catalog.bytea'::regtype,null)
	      ) expected(num,name,typ,default_expr) where not exists(select 1 from pg_attribute a
	        left join pg_attrdef d on d.adrelid=a.attrelid and d.adnum=a.attnum
	        where a.attrelid=c.oid and a.attnum=expected.num and a.attname=expected.name
	          and a.atttypid=expected.typ and a.attnotnull and not a.attisdropped
	          and a.atttypmod=-1 and a.attndims=0 and a.attcollation=0
	          and a.attidentity='' and a.attgenerated=''
	          and pg_get_expr(d.adbin,d.adrelid) is not distinct from expected.default_expr))
	      and exists(select 1 from pg_constraint k where k.conrelid=c.oid and k.contype='p'
	        and k.convalidated and not k.condeferrable and k.conkey=array[1]::smallint[])
	      and (select count(*) from pg_constraint k where k.conrelid=c.oid and k.contype='c')=7
	      and not exists(select 1 from (values
	        ('singleton','singleton'),
	        ('original_manifest','(octet_length(original_manifest) = 32)'),
	        ('original_migrations','(octet_length(original_migrations) = 32)'),
	        ('predecessor_manifest','(octet_length(predecessor_manifest) = 32)'),
	        ('predecessor_migrations','(octet_length(predecessor_migrations) = 32)'),
	        ('current_manifest','(octet_length(current_manifest) = 32)'),
	        ('current_migrations','(octet_length(current_migrations) = 32)')
	      ) expected(name,expression) where not exists(select 1 from pg_constraint k
	        where k.conrelid=c.oid and k.conname='compose_membership_c83_binding_'||expected.name||'_check'
	          and k.contype='c' and k.convalidated and not k.condeferrable and not k.condeferred
	          and k.conislocal and k.coninhcount=0 and not k.connoinherit
	          and pg_get_expr(k.conbin,k.conrelid)=expected.expression))
	      and (select count(*) from pg_trigger t where t.tgrelid=c.oid and not t.tgisinternal)=1)
	  and not exists (select 1 from (values
	    ('record_platform_internal','compose_membership_c83_binding','compose_membership_c83_binding_immutable','reject_immutable_mutation',58,true),
	    ('public','local_blob_restore_provenance','local_blob_restore_provenance_immutable','local_blob_immutable_identity',27,false)
	  ) expected(schema_name,table_name,trigger_name,function_name,type_bits,definer)
	    where not exists(select 1 from pg_trigger t
	      join pg_class c on c.oid=t.tgrelid join pg_namespace n on n.oid=c.relnamespace
	      join pg_proc f on f.oid=t.tgfoid join pg_namespace fn on fn.oid=f.pronamespace
	      where n.nspname=expected.schema_name and c.relname=expected.table_name
	        and pg_get_userbyid(c.relowner)=$1 and t.tgname=expected.trigger_name and t.tgtype=expected.type_bits
	        and not t.tgisinternal and t.tgenabled='O' and t.tgconstraint=0 and t.tgparentid=0
	        and not t.tgdeferrable and not t.tginitdeferred and t.tgqual is null and t.tgnargs=0
	        and octet_length(t.tgargs)=0 and t.tgattr=''::int2vector and t.tgoldtable is null and t.tgnewtable is null
	        and fn.nspname='record_platform_internal' and f.proname=expected.function_name
	        and f.pronargs=0 and f.prokind='f' and f.prorettype='pg_catalog.trigger'::regtype
	        and f.prosecdef=expected.definer and pg_get_userbyid(f.proowner)=$1))
	  and not exists (select 1 from (values
	    ('local_blob_gc_bind_final','17 16 17'::oidvector,'v','4ada43003b2d9ac0b1b6be1567d20dd9b4eda5edf48b21860da62d413f159f0c'),
	    ('local_blob_gc_claim','17 16 17'::oidvector,'v','77d60b28e595bdfc3be111466dca3d91ec0f487db3c27acc21237115a04b1c50'),
	    ('local_blob_gc_prepare','17 16 17'::oidvector,'v','ad89f5db06c3de3d52553f0f7cae3ab74df841155f3a43051a658bac6d06d38f'),
	    ('local_blob_gc_snapshot','25'::oidvector,'s',$3::text),
	    ('local_blob_restore_matches','2950 2950 25'::oidvector,'s',$2::text),
	    ('record_portability_v1_link_guard',''::oidvector,'v','bc9abcb5e822cc8ce90958a596e6907a9fa2d4bde3f838194ed2db1a619e7992')
	  ) expected(name,args,volatility,source_hash) where not exists (
	    select 1 from pg_proc f join pg_namespace n on n.oid=f.pronamespace
	    where n.nspname='record_platform_internal' and f.proname=expected.name and f.proargtypes=expected.args
	      and f.prokind='f' and f.prosecdef and pg_get_userbyid(f.proowner)=$1
	      and f.proconfig=array['search_path=pg_catalog']::text[] and f.provolatile::text=expected.volatility
	      and encode(pg_catalog.sha256(pg_catalog.convert_to(f.prosrc,'UTF8')),'hex')=expected.source_hash
	      and not exists(select 1 from aclexplode(coalesce(f.proacl,acldefault('f',f.proowner))) a where a.grantee<>f.proowner and a.privilege_type='EXECUTE')))
	  and exists (select 1 from pg_proc f join pg_namespace n on n.oid=f.pronamespace
	    where n.nspname='record_platform_internal' and f.proname='bind_compose_membership_c83'
	      and f.proargtypes='17 17 17'::oidvector and f.prorettype='pg_catalog.void'::regtype
	      and f.prokind='f' and f.prosecdef and pg_get_userbyid(f.proowner)=$1
	      and f.proconfig=array['search_path=pg_catalog']::text[] and f.provolatile='v'
	      and encode(pg_catalog.sha256(pg_catalog.convert_to(f.prosrc,'UTF8')),'hex')='4c7580aa55cbf181f8c69d873feea24ac175309b8172686377a815ef3758c973'
	      and not exists(select 1 from aclexplode(coalesce(f.proacl,acldefault('f',f.proowner))) a where a.grantee<>f.proowner and a.privilege_type='EXECUTE'))`, owner, restoreMatcherHash, snapshotHash).Scan(&valid)
	if err != nil {
		return fmt.Errorf("read Compose local restore catalog: %w", err)
	}
	if !valid {
		return fmt.Errorf("Compose local restore binding or provenance catalog differs")
	}
	return nil
}

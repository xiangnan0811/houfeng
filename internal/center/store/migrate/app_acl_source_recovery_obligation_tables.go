package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func verifySourceRecoveryObligationTable(ctx context.Context, tx pgx.Tx) error {
	var valid bool
	err := tx.QueryRow(ctx, `select exists(select 1 from pg_class c join pg_namespace n on n.oid=c.relnamespace
	  where n.nspname='record_platform_internal' and c.relname='source_compose_recovery_obligation_map'
	    and c.relkind='r' and c.relpersistence='p' and c.relowner=10 and not c.relispartition
	    and not c.relrowsecurity and not c.relforcerowsecurity
	    and (select count(*) from pg_attribute a where a.attrelid=c.oid and a.attnum>0 and not a.attisdropped)=12
	    and not exists(select 1 from (values
	      (1,'recovery_id','text',true),(2,'namespace_id','uuid',true),(3,'previous_incarnation_id','uuid',true),
	      (4,'source_incarnation_id','uuid',true),(5,'incarnation_id','uuid',true),(6,'obligation_id','text',true),
	      (7,'dispatch_id','uuid',false),(8,'canonical_key','text',true),(9,'temporary_key','text',true),
	      (10,'sha256_digest','bytea',true),(11,'size_bytes','bigint',true),(12,'observations','jsonb',true)
	    ) e(num,name,typ,required) where not exists(select 1 from pg_attribute a
	      where a.attrelid=c.oid and a.attnum=e.num and a.attname=e.name and a.atttypid=to_regtype(e.typ)
	        and a.attnotnull=e.required and not a.attisdropped and a.atttypmod=-1 and a.attndims=0
	        and a.attidentity='' and a.attgenerated='' and not a.atthasdef))
	    and (select count(*) from pg_constraint k where k.conrelid=c.oid)=11
	    and exists(select 1 from pg_constraint k where k.conrelid=c.oid and k.contype='p'
	      and k.convalidated and not k.condeferrable and k.conkey=array[1,2,5,6]::smallint[])
	    and not exists(select 1 from (values
	      ('(canonical_key ~ ''^sha256/[0-9a-f]{64}$''::text)'),
	      ('(temporary_key = (''sha256/.blob-tmp-''::text || obligation_id))'),
	      ('(octet_length(sha256_digest) = 32)'),('(size_bytes >= 0)'),
	      ('(jsonb_typeof(observations) = ''array''::text)'),('(previous_incarnation_id <> incarnation_id)')
	    ) e(expr) where not exists(select 1 from pg_constraint k where k.conrelid=c.oid and k.contype='c'
	      and k.convalidated and not k.condeferrable and not k.condeferred and k.conislocal and k.coninhcount=0
	      and not k.connoinherit and pg_get_expr(k.conbin,k.conrelid)=e.expr))
	    and not exists(select 1 from (values
	      (array[6]::smallint[],'public.record_write_obligations',array['obligation_id']::text[]),
	      (array[2,3]::smallint[],'public.local_blob_namespace_incarnations',array['namespace_id','incarnation_id']::text[]),
	      (array[2,4]::smallint[],'public.local_blob_namespace_incarnations',array['namespace_id','incarnation_id']::text[]),
	      (array[2,5]::smallint[],'public.local_blob_namespace_incarnations',array['namespace_id','incarnation_id']::text[])
	    ) e(keys,target,cols) where not exists(select 1 from pg_constraint k
	      where k.conrelid=c.oid and k.contype='f' and k.conkey=e.keys and k.confrelid=to_regclass(e.target)
	        and k.confkey=array(select a.attnum from unnest(e.cols) with ordinality x(name,ord)
	          join pg_attribute a on a.attrelid=k.confrelid and a.attname=x.name order by x.ord)::smallint[]
	        and k.confupdtype='a' and k.confdeltype='r' and k.confmatchtype='s'
	        and k.convalidated and not k.condeferrable and not k.condeferred and k.conislocal and k.coninhcount=0))
	    and (select count(*) from pg_trigger t where t.tgrelid=c.oid and not t.tgisinternal)=1
	    and exists(select 1 from pg_trigger t join pg_proc f on f.oid=t.tgfoid join pg_namespace fn on fn.oid=f.pronamespace
	      where t.tgrelid=c.oid and t.tgname='source_compose_recovery_obligation_map_immutable' and t.tgtype=58
	        and not t.tgisinternal and t.tgenabled='O' and t.tgconstraint=0 and t.tgparentid=0
	        and not t.tgdeferrable and not t.tginitdeferred and t.tgqual is null and t.tgnargs=0
	        and octet_length(t.tgargs)=0 and t.tgattr=''::int2vector and t.tgoldtable is null and t.tgnewtable is null
	        and fn.nspname='record_platform_internal' and f.proname='reject_immutable_mutation'
	        and f.pronargs=0 and f.prorettype='pg_catalog.trigger'::regtype))`).Scan(&valid)
	if err != nil {
		return fmt.Errorf("read source recovery obligation map catalog: %w", err)
	}
	if !valid {
		return fmt.Errorf("source recovery obligation map catalog differs")
	}
	return nil
}

package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func verifySourceRecoveryBootCatalog(ctx context.Context, tx pgx.Tx) error {
	var valid bool
	err := tx.QueryRow(ctx, `select exists(select 1 from pg_class c join pg_namespace n on n.oid=c.relnamespace
	  where n.nspname='record_platform_internal' and c.relname='source_compose_recovery_boot'
	    and c.relkind='r' and c.relpersistence='p' and c.relowner=10 and not c.relispartition
	    and not c.relrowsecurity and not c.relforcerowsecurity
	    and (select count(*) from pg_attribute a where a.attrelid=c.oid and a.attnum>0 and not a.attisdropped)=2
	    and not exists(select 1 from (values
	      (1,'singleton','boolean','true'),(2,'live_boot','uuid',null)
	    ) e(num,name,typ,default_expr) where not exists(select 1 from pg_attribute a
	      left join pg_attrdef d on d.adrelid=a.attrelid and d.adnum=a.attnum
	      where a.attrelid=c.oid and a.attnum=e.num and a.attname=e.name and a.atttypid=to_regtype(e.typ)
	        and a.attnotnull and not a.attisdropped and a.atttypmod=-1 and a.attndims=0
	        and a.attidentity='' and a.attgenerated='' and pg_get_expr(d.adbin,d.adrelid) is not distinct from e.default_expr))
	    and (select count(*) from pg_constraint k where k.conrelid=c.oid)=4
	    and exists(select 1 from pg_constraint k where k.conrelid=c.oid and k.contype='p'
	      and k.convalidated and not k.condeferrable and k.conkey=array[1]::smallint[])
	    and not exists(select 1 from (values
	      ('source_compose_recovery_boot_singleton_check','singleton'),
	      ('source_compose_recovery_boot_live_boot_check','(live_boot <> ''00000000-0000-0000-0000-000000000000''::uuid)')
	    ) e(name,expr) where not exists(select 1 from pg_constraint k where k.conrelid=c.oid
	      and k.conname=e.name and k.contype='c' and k.convalidated and not k.condeferrable
	      and not k.condeferred and k.conislocal and k.coninhcount=0 and not k.connoinherit
	      and pg_get_expr(k.conbin,k.conrelid)=e.expr))
	    and exists(select 1 from pg_constraint k
	      join pg_class referenced on referenced.oid=k.confrelid join pg_namespace referenced_ns on referenced_ns.oid=referenced.relnamespace
	      where k.conrelid=c.oid and k.contype='f' and k.conkey=array[1]::smallint[]
	      and referenced_ns.nspname='record_platform_internal' and referenced.relname='source_compose_recovery_namespace'
	      and k.confkey=array[1]::smallint[] and k.confupdtype='a' and k.confdeltype='a' and k.confmatchtype='s'
	      and k.convalidated and not k.condeferrable and not k.condeferred and k.conislocal and k.coninhcount=0)
	    and not exists(select 1 from pg_trigger t where t.tgrelid=c.oid and not t.tgisinternal))`).Scan(&valid)
	if err != nil {
		return fmt.Errorf("read source recovery boot catalog: %w", err)
	}
	if !valid {
		return fmt.Errorf("source recovery boot catalog differs")
	}
	return nil
}

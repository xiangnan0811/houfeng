package migrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

func verifySourceRecoveryTables(ctx context.Context, tx pgx.Tx, _ string) error {
	var valid bool
	err := tx.QueryRow(ctx, `select
	  not exists(select 1 from (values
	    ('source_compose_recovery_anchor',7,4),('source_compose_recovery_stage',5,5),('source_compose_recovery_receipt',3,3),
	    ('source_compose_recovery_namespace',8,4)
	  ) e(name,num_columns,num_constraints) where not exists(select 1 from pg_class c join pg_namespace n on n.oid=c.relnamespace
	    where n.nspname='record_platform_internal' and c.relname=e.name and c.relkind='r' and c.relpersistence='p'
	      and c.relowner=10 and not c.relispartition and not c.relrowsecurity and not c.relforcerowsecurity
	      and (select count(*) from pg_attribute a where a.attrelid=c.oid and a.attnum>0 and not a.attisdropped)=e.num_columns
	      and (select count(*) from pg_constraint k where k.conrelid=c.oid)=e.num_constraints
	      and exists(select 1 from pg_constraint k where k.conrelid=c.oid and k.contype='p' and k.convalidated and not k.condeferrable and k.conkey=array[1]::smallint[])
	      and (select count(*) from pg_trigger t where t.tgrelid=c.oid and not t.tgisinternal)=1
	      and exists(select 1 from pg_trigger t join pg_proc f on f.oid=t.tgfoid join pg_namespace fn on fn.oid=f.pronamespace
	        where t.tgrelid=c.oid and t.tgname=e.name||'_immutable' and t.tgtype=58 and not t.tgisinternal
	          and t.tgenabled='O' and t.tgconstraint=0 and t.tgparentid=0 and not t.tgdeferrable and not t.tginitdeferred
	          and t.tgqual is null and t.tgnargs=0 and octet_length(t.tgargs)=0 and t.tgattr=''::int2vector
	          and t.tgoldtable is null and t.tgnewtable is null and fn.nspname='record_platform_internal'
	          and f.proname='reject_immutable_mutation' and f.pronargs=0 and f.prorettype='pg_catalog.trigger'::regtype)))
	  and not exists(select 1 from (values
	    ('source_compose_recovery_anchor',1,'singleton','boolean'),('source_compose_recovery_anchor',2,'request','jsonb'),
	    ('source_compose_recovery_anchor',3,'previous_identity','jsonb'),('source_compose_recovery_anchor',4,'previous_admission','jsonb'),
	    ('source_compose_recovery_anchor',5,'previous_launch','jsonb'),('source_compose_recovery_anchor',6,'previous_manifest','bytea'),
	    ('source_compose_recovery_anchor',7,'previous_migrations','bytea'),('source_compose_recovery_stage',1,'singleton','boolean'),
	    ('source_compose_recovery_stage',2,'request','jsonb'),('source_compose_recovery_stage',3,'manifest','bytea'),
	    ('source_compose_recovery_stage',4,'migrations','bytea'),('source_compose_recovery_stage',5,'launch_revision','bigint'),
	    ('source_compose_recovery_receipt',1,'singleton','boolean'),('source_compose_recovery_receipt',2,'admission','jsonb'),
	    ('source_compose_recovery_receipt',3,'acknowledgement','bytea'),
	    ('source_compose_recovery_namespace',1,'singleton','boolean'),('source_compose_recovery_namespace',2,'recovery_id','text'),
	    ('source_compose_recovery_namespace',3,'namespace_id','uuid'),('source_compose_recovery_namespace',4,'incarnation_id','uuid'),
	    ('source_compose_recovery_namespace',5,'request_id','uuid'),('source_compose_recovery_namespace',6,'root_path','text'),
	    ('source_compose_recovery_namespace',7,'provision_command','bytea'),('source_compose_recovery_namespace',8,'handoff_digest','bytea')
	  ) e(tbl,num,name,typ) where not exists(select 1 from pg_class c join pg_namespace n on n.oid=c.relnamespace
	    join pg_attribute a on a.attrelid=c.oid where n.nspname='record_platform_internal' and c.relname=e.tbl
	      and a.attnum=e.num and a.attname=e.name and a.atttypid=pg_catalog.to_regtype(e.typ)
	      and a.attnotnull and not a.attisdropped and a.atttypmod=-1 and a.attndims=0 and a.attidentity='' and a.attgenerated=''
	      and (select pg_get_expr(d.adbin,d.adrelid) from pg_attrdef d where d.adrelid=c.oid and d.adnum=a.attnum)
	        is not distinct from case when e.num=1 then 'true' else null end))
	  and not exists(select 1 from (values
	    ('source_compose_recovery_anchor','source_compose_recovery_anchor_singleton_check','singleton'),
	    ('source_compose_recovery_anchor','source_compose_recovery_anchor_previous_manifest_check','(octet_length(previous_manifest) = 32)'),
	    ('source_compose_recovery_anchor','source_compose_recovery_anchor_previous_migrations_check','(octet_length(previous_migrations) = 32)'),
	    ('source_compose_recovery_stage','source_compose_recovery_stage_singleton_check','singleton'),
	    ('source_compose_recovery_stage','source_compose_recovery_stage_manifest_check','(octet_length(manifest) = 32)'),
	    ('source_compose_recovery_stage','source_compose_recovery_stage_migrations_check','(octet_length(migrations) = 32)'),
	    ('source_compose_recovery_stage','source_compose_recovery_stage_launch_revision_check','(launch_revision > 0)'),
	    ('source_compose_recovery_receipt','source_compose_recovery_receipt_singleton_check','singleton'),
	    ('source_compose_recovery_receipt','source_compose_recovery_receipt_acknowledgement_check','(octet_length(acknowledgement) = 32)'),
	    ('source_compose_recovery_namespace','source_compose_recovery_namespace_singleton_check','singleton'),
	    ('source_compose_recovery_namespace','source_compose_recovery_namespace_handoff_digest_check','(octet_length(handoff_digest) = 32)')
	  ) e(tbl,name,expr) where not exists(select 1 from pg_constraint k join pg_class c on c.oid=k.conrelid
	    join pg_namespace n on n.oid=c.relnamespace where n.nspname='record_platform_internal' and c.relname=e.tbl
	      and k.conname=e.name and k.contype='c' and k.convalidated and not k.condeferrable and not k.condeferred
	      and k.conislocal and k.coninhcount=0 and not k.connoinherit and pg_get_expr(k.conbin,k.conrelid)=e.expr))
	  and exists(select 1 from pg_constraint k
	    join pg_class c on c.oid=k.conrelid join pg_namespace n on n.oid=c.relnamespace
	    join pg_class referenced on referenced.oid=k.confrelid join pg_namespace referenced_ns on referenced_ns.oid=referenced.relnamespace
	    where n.nspname='record_platform_internal' and c.relname='source_compose_recovery_namespace'
	    and referenced_ns.nspname='public' and referenced.relname='local_blob_namespace_incarnations'
	    and k.contype='f' and k.conkey=array[3,4]::smallint[]
	    and k.confkey=array(select a.attnum from unnest(array['namespace_id','incarnation_id']) with ordinality x(name,ord)
	      join pg_attribute a on a.attrelid=k.confrelid and a.attname=x.name order by x.ord)::smallint[]
	    and k.confupdtype='a' and k.confdeltype='a' and k.confmatchtype='s' and k.convalidated
	    and not k.condeferrable and not k.condeferred and k.conislocal and k.coninhcount=0)`).Scan(&valid)
	if err != nil {
		return fmt.Errorf("read source recovery tables: %w", err)
	}
	if !valid {
		return fmt.Errorf("source recovery table catalog differs")
	}
	return nil
}

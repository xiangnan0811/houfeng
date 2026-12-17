package migrate

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

func verifyOrdinaryComposeC89Tables(ctx context.Context, tx pgx.Tx, owner string) error {
	tables := []ordinaryC87Table{
		{"compose_membership_c89_binding", []string{"singleton boolean", "original_manifest bytea", "original_migrations bytea", "predecessor_manifest bytea", "predecessor_migrations bytea", "current_manifest bytea", "current_migrations bytea"}, []string{"singleton"}},
		{"record_trash_automation", []string{"singleton boolean", "enabled boolean", "enabled_at timestamptz?", "actor_id text?"}, []string{"singleton"}},
		{"record_trash_grace", []string{"record_id text", "trashed_at timestamptz", "grace_until timestamptz"}, []string{"record_id"}},
	}
	defaults := map[string]string{
		"compose_membership_c89_binding.singleton": "true", "record_trash_automation.singleton": "true", "record_trash_automation.enabled": "false",
	}
	for _, table := range tables {
		var valid bool
		err := tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
			where n.nspname='record_platform_internal' and c.relname=$1 and c.relkind='r' and c.relpersistence='p'
			and not c.relispartition and not c.relrowsecurity and not c.relforcerowsecurity and pg_catalog.pg_get_userbyid(c.relowner)=$2
			and (select count(*) from pg_catalog.pg_attribute a where a.attrelid=c.oid and a.attnum>0 and not a.attisdropped)=$3
			and exists(select 1 from pg_catalog.pg_constraint k where k.conrelid=c.oid and k.contype='p' and k.convalidated and not k.condeferrable
			and (select array_agg(a.attname::text order by keys.ordinality) from unnest(k.conkey) with ordinality keys(attnum,ordinality)
			join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum=keys.attnum)=$4::text[])
			and not exists(select 1 from pg_catalog.pg_constraint k where k.conrelid=c.oid and not k.convalidated))`, table.name, owner, len(table.columns), table.primary).Scan(&valid)
		if err != nil {
			return fmt.Errorf("read C89 table %s: %w", table.name, err)
		}
		if !valid {
			return fmt.Errorf("ordinary C89 table %s differs", table.name)
		}
		for index, column := range table.columns {
			parts := strings.SplitN(column, " ", 2)
			nullable := strings.HasSuffix(parts[1], "?")
			var expectedDefault any
			if value, ok := defaults[table.name+"."+parts[0]]; ok {
				expectedDefault = value
			}
			err = tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_attribute a
				join pg_catalog.pg_class c on c.oid=a.attrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace
				left join pg_catalog.pg_attrdef d on d.adrelid=a.attrelid and d.adnum=a.attnum
				where n.nspname='record_platform_internal' and c.relname=$1 and a.attnum=$2 and a.attname=$3
				and a.atttypid=pg_catalog.to_regtype($4) and a.attnotnull=$5 and not a.attisdropped
				and a.atttypmod=-1 and a.attidentity='' and a.attgenerated=''
				and pg_catalog.pg_get_expr(d.adbin,d.adrelid) is not distinct from $6::text)`,
				table.name, index+1, parts[0], strings.TrimSuffix(parts[1], "?"), !nullable, expectedDefault).Scan(&valid)
			if err != nil {
				return fmt.Errorf("read C89 column %s.%s: %w", table.name, parts[0], err)
			}
			if !valid {
				return fmt.Errorf("ordinary C89 column %s.%s differs", table.name, parts[0])
			}
		}
	}
	for table, expected := range map[string]int{"record_trash_automation": 3, "record_trash_grace": 0} {
		var count int
		if err := tx.QueryRow(ctx, `select count(*) from pg_catalog.pg_constraint k join pg_catalog.pg_class c on c.oid=k.conrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace where n.nspname='record_platform_internal' and c.relname=$1 and k.contype='c' and k.convalidated and not k.condeferrable`, table).Scan(&count); err != nil {
			return fmt.Errorf("read C89 checks %s: %w", table, err)
		}
		if count != expected {
			return fmt.Errorf("ordinary C89 checks %s differ", table)
		}
	}
	for _, expression := range []string{"singleton", "((enabled_at IS NULL) = (actor_id IS NULL))", "((NOT enabled) OR (enabled_at IS NOT NULL))"} {
		var valid bool
		if err := tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_constraint k join pg_catalog.pg_class c on c.oid=k.conrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace where n.nspname='record_platform_internal' and c.relname='record_trash_automation' and k.contype='c' and k.convalidated and not k.condeferrable and pg_catalog.pg_get_expr(k.conbin,k.conrelid)=$1)`, expression).Scan(&valid); err != nil {
			return fmt.Errorf("read C89 automation constraint: %w", err)
		}
		if !valid {
			return fmt.Errorf("ordinary C89 automation constraint %q differs", expression)
		}
	}
	for _, column := range []string{"original_manifest", "original_migrations", "predecessor_manifest", "predecessor_migrations", "current_manifest", "current_migrations"} {
		var valid bool
		err := tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_constraint k
			join pg_catalog.pg_class c on c.oid=k.conrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace
			where n.nspname='record_platform_internal' and c.relname='compose_membership_c89_binding'
			and k.conname=$1 and k.contype='c' and k.convalidated and not k.condeferrable
			and pg_catalog.pg_get_expr(k.conbin,k.conrelid)=$2)`, "compose_membership_c89_binding_"+column+"_check", "(octet_length("+column+") = 32)").Scan(&valid)
		if err != nil {
			return fmt.Errorf("read C89 membership check %s: %w", column, err)
		}
		if !valid {
			return fmt.Errorf("ordinary C89 membership check %s differs", column)
		}
	}
	var constraints int
	if err := tx.QueryRow(ctx, `select count(*) from pg_catalog.pg_constraint k join pg_catalog.pg_class c on c.oid=k.conrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace where n.nspname='record_platform_internal' and c.relname='compose_membership_c89_binding' and k.contype='c' and k.convalidated and not k.condeferrable`).Scan(&constraints); err != nil {
		return fmt.Errorf("read C89 membership checks: %w", err)
	}
	if constraints != 7 {
		return fmt.Errorf("ordinary C89 membership checks differ")
	}
	var singleton bool
	if err := tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_constraint k join pg_catalog.pg_class c on c.oid=k.conrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace where n.nspname='record_platform_internal' and c.relname='compose_membership_c89_binding' and k.conname='compose_membership_c89_binding_singleton_check' and k.contype='c' and k.convalidated and not k.condeferrable and pg_catalog.pg_get_expr(k.conbin,k.conrelid)='singleton')`).Scan(&singleton); err != nil {
		return fmt.Errorf("read C89 membership singleton: %w", err)
	}
	if !singleton {
		return fmt.Errorf("ordinary C89 membership singleton differs")
	}
	var valid bool
	err := tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_trigger t
		join pg_catalog.pg_class c on c.oid=t.tgrelid join pg_catalog.pg_namespace n on n.oid=c.relnamespace
		join pg_catalog.pg_proc p on p.oid=t.tgfoid join pg_catalog.pg_namespace pn on pn.oid=p.pronamespace
		where n.nspname='record_platform_internal' and c.relname='compose_membership_c89_binding'
		and t.tgname='compose_membership_c89_binding_immutable' and not t.tgisinternal and t.tgenabled='O'
		and t.tgtype=58 and pn.nspname='record_platform_internal' and p.proname='reject_immutable_mutation'
		and pg_catalog.pg_get_userbyid(p.proowner)=$1)`, owner).Scan(&valid)
	if err != nil {
		return fmt.Errorf("read C89 membership trigger: %w", err)
	}
	if !valid {
		return fmt.Errorf("ordinary C89 membership trigger differs")
	}
	return nil
}

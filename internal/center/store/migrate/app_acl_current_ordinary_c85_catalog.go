package migrate

import (
	"context"
	"fmt"
	"io/fs"
	"strings"

	"github.com/jackc/pgx/v5"
)

type ordinaryComposeC85CatalogHashes struct {
	membershipMatcher   string
	restoreMatcher      string
	completedObligation string
	completedTaskProof  string
	retainedOwner       string
	retainedSuccessor   string
	binder              string
}

// Expected bodies come from the embedded overlay and frozen predecessors,
// never from the live catalog as their own expected value.
func ordinaryComposeC85ExpectedCatalogHashes() (ordinaryComposeC85CatalogHashes, error) {
	c85, err := fs.ReadFile(ordinaryComposeC85MigrationFS{}, ordinaryComposeC85Migration)
	if err != nil {
		return ordinaryComposeC85CatalogHashes{}, err
	}
	c81, err := composeMembershipMigrationText(recordDeletionSuccessorMigration)
	if err != nil {
		return ordinaryComposeC85CatalogHashes{}, err
	}
	c83, err := composeMembershipMigrationText(composeLocalRestoreMigration)
	if err != nil {
		return ordinaryComposeC85CatalogHashes{}, err
	}
	return ordinaryComposeC85CatalogHashesFromSQL(c81, c83, string(c85))
}

func ordinaryComposeC85CatalogHashesFromSQL(c81, c83, c85 string) (ordinaryComposeC85CatalogHashes, error) {
	var hashes ordinaryComposeC85CatalogHashes
	for _, entry := range []struct {
		name   string
		target *string
	}{
		{"compose_membership_matches_manifest", &hashes.membershipMatcher},
		{"local_blob_restore_matches", &hashes.restoreMatcher},
		{"c85_local_completed_task_proof", &hashes.completedTaskProof},
		{"c85_retained_local_owner", &hashes.retainedOwner},
		{"c85_retained_local_successor", &hashes.retainedSuccessor},
	} {
		body, err := composeMembershipSQLBody(c85, "record_platform_internal."+entry.name)
		if err != nil {
			return hashes, err
		}
		*entry.target = composeMembershipBodyHash(body)
	}
	completed, err := composeMembershipSQLBody(c81, "record_platform_internal.record_deletion_completed_obligation_v2")
	if err != nil {
		return hashes, err
	}
	const marker = "definition:=pg_get_functiondef('record_platform_internal.record_deletion_completed_obligation_v2(text)'::regprocedure);"
	start := strings.Index(c85, marker)
	if start < 0 {
		return hashes, fmt.Errorf("missing C85 completed obligation compiler")
	}
	s := c85[start+len(marker):]
	for i := range 2 {
		const call = "changed:=replace(definition,"
		index := strings.Index(s, call)
		if index < 0 {
			return hashes, fmt.Errorf("missing C85 completed obligation replacement %d", i+1)
		}
		old, rest, err := composeMembershipReplacementLiteral(s[index+len(call):])
		if err != nil {
			return hashes, err
		}
		rest = strings.TrimLeft(rest, " \t\r\n")
		if !strings.HasPrefix(rest, ",") {
			return hashes, fmt.Errorf("invalid C85 replacement separator")
		}
		next, rest, err := composeMembershipReplacementLiteral(rest[1:])
		if err != nil {
			return hashes, err
		}
		if old == "" || strings.Count(completed, old) != 1 {
			return hashes, fmt.Errorf("C85 completed obligation predecessor replacement %d differs", i+1)
		}
		completed = strings.Replace(completed, old, next, 1)
		s = rest
	}
	hashes.completedObligation = composeMembershipBodyHash(completed)
	binder, err := composeMembershipSQLBody(c83, "record_platform_internal.bind_compose_membership_c83")
	if err != nil {
		return hashes, err
	}
	binder = strings.NewReplacer(
		"bind_compose_membership_c83", "bind_compose_membership_c84",
		"compose_membership_c83_binding", "compose_membership_c84_binding",
		"0083_compose_local_restore.sql", "0084_compose_source_membership.sql",
		"0082_agent_online_upgrade.sql", "0083_compose_local_restore.sql",
	).Replace(binder)
	const binderMarker = "definition:=pg_get_functiondef('record_platform_internal.bind_compose_membership_c84(bytea,bytea,bytea)'::regprocedure);"
	start = strings.Index(c85, binderMarker)
	if start < 0 {
		return hashes, fmt.Errorf("missing C85 binder compiler")
	}
	s = c85[start+len(binderMarker):]
	for i := range 4 {
		call := "changed:=replace(changed,"
		if i == 0 {
			call = "changed:=replace(definition,"
		}
		index := strings.Index(s, call)
		if index < 0 {
			return hashes, fmt.Errorf("missing C85 binder replacement %d", i+1)
		}
		old, rest, err := composeMembershipReplacementLiteral(s[index+len(call):])
		if err != nil {
			return hashes, err
		}
		rest = strings.TrimLeft(rest, " \t\r\n")
		if !strings.HasPrefix(rest, ",") {
			return hashes, fmt.Errorf("invalid C85 binder replacement separator")
		}
		next, rest, err := composeMembershipReplacementLiteral(rest[1:])
		if err != nil {
			return hashes, err
		}
		// The first replacement renames the function signature, outside prosrc.
		if old == "" || (i > 0 && !strings.Contains(binder, old)) {
			return hashes, fmt.Errorf("C85 binder predecessor replacement %d differs", i+1)
		}
		binder = strings.ReplaceAll(binder, old, next)
		s = rest
	}
	hashes.binder = composeMembershipBodyHash(binder)
	return hashes, nil
}

func verifyOrdinaryComposeC85Catalog(ctx context.Context, tx pgx.Tx, owner string, hashes ordinaryComposeC85CatalogHashes) error {
	var valid bool
	err := tx.QueryRow(ctx, `select
	  exists (select 1 from pg_class c join pg_namespace n on n.oid=c.relnamespace
	    where n.nspname='record_platform_internal' and c.relname='compose_membership_c85_binding'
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
	        where k.conrelid=c.oid and k.conname='compose_membership_c85_binding_'||expected.name||'_check'
	          and k.contype='c' and k.convalidated and not k.condeferrable and not k.condeferred
	          and k.conislocal and k.coninhcount=0 and not k.connoinherit
	          and pg_get_expr(k.conbin,k.conrelid)=expected.expression))
	      and (select count(*) from pg_trigger t where t.tgrelid=c.oid and not t.tgisinternal)=1
	      and exists(select 1 from pg_trigger t join pg_proc f on f.oid=t.tgfoid
	        join pg_namespace fn on fn.oid=f.pronamespace
	        where t.tgrelid=c.oid and t.tgname='compose_membership_c85_binding_immutable'
	          and t.tgtype=58 and not t.tgisinternal and t.tgenabled='O' and t.tgconstraint=0
	          and t.tgparentid=0 and not t.tgdeferrable and not t.tginitdeferred
	          and t.tgqual is null and t.tgnargs=0 and octet_length(t.tgargs)=0
	          and t.tgattr=''::int2vector and t.tgoldtable is null and t.tgnewtable is null
	          and fn.nspname='record_platform_internal' and f.proname='reject_immutable_mutation'
	          and f.pronargs=0 and f.prokind='f' and f.prorettype='pg_catalog.trigger'::regtype
	          and f.prosecdef and pg_get_userbyid(f.proowner)=$1))
	  and not exists(select 1 from (values
	    ('c85_local_completed_task_proof',array['public.blob_gc_deletions'::regtype]::oid[],'plpgsql',true,$2::text),
	    ('c85_retained_local_owner',array['pg_catalog.text'::regtype]::oid[],'sql',false,$3::text),
	    ('c85_retained_local_successor',array['pg_catalog.text'::regtype]::oid[],'sql',false,$4::text),
	    ('bind_compose_membership_c85',array['pg_catalog.bytea'::regtype,'pg_catalog.bytea'::regtype,'pg_catalog.bytea'::regtype]::oid[],'plpgsql',false,$5::text)
	  ) expected(name,args,language_name,strict,source_hash) where not exists(select 1 from pg_proc f
	    join pg_namespace n on n.oid=f.pronamespace join pg_language l on l.oid=f.prolang
	    where n.nspname='record_platform_internal' and f.proname=expected.name
	      and array(select unnest(f.proargtypes::oid[]))=expected.args and f.prokind='f' and not f.proretset
	      and f.prorettype=case when expected.name='bind_compose_membership_c85' then 'pg_catalog.void'::regtype else 'pg_catalog.bool'::regtype end
	      and f.prosecdef and pg_get_userbyid(f.proowner)=$1
	      and f.proconfig=array['search_path=pg_catalog']::text[] and f.provolatile='v'
	      and f.proisstrict=expected.strict and l.lanname=expected.language_name
	      and encode(pg_catalog.sha256(pg_catalog.convert_to(f.prosrc,'UTF8')),'hex')=expected.source_hash
	      and not exists(select 1 from aclexplode(coalesce(f.proacl,acldefault('f',f.proowner))) a
	        where a.grantee<>f.proowner and a.privilege_type='EXECUTE')))`,
		owner, hashes.completedTaskProof, hashes.retainedOwner, hashes.retainedSuccessor, hashes.binder).Scan(&valid)
	if err != nil {
		return fmt.Errorf("read ordinary Compose C85 catalog: %w", err)
	}
	if !valid {
		return fmt.Errorf("ordinary Compose C85 binding or function catalog differs")
	}
	return nil
}

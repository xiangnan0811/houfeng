package migrate

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"houfeng/db/migrations"
)

// Extract the exact dollar-quoted body used by PostgreSQL's prosrc. The
// migration compiler uses the same frozen predecessor and replacement text.
func composeMembershipSQLBody(sql, name string) (string, error) {
	start := strings.Index(sql, "function "+name+"(")
	if start < 0 {
		return "", fmt.Errorf("missing Compose membership function %s", name)
	}
	sql = sql[start:]
	start = strings.Index(sql, "as $$")
	if start < 0 {
		return "", fmt.Errorf("missing Compose membership function body %s", name)
	}
	sql = sql[start+len("as $$"):]
	end := strings.Index(sql, "$$")
	if end < 0 {
		return "", fmt.Errorf("unterminated Compose membership function %s", name)
	}
	return sql[:end], nil
}

func composeMembershipMigrationText(name string) (string, error) {
	body, err := migrations.FS.ReadFile(name)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func composeMembershipBodyHash(body string) string {
	digest := sha256.Sum256([]byte(body))
	return fmt.Sprintf("%x", digest)
}

func composeSourceMembershipReplacementHashes() (string, string, error) {
	c84, err := composeMembershipMigrationText(composeSourceMembershipMigration)
	if err != nil {
		return "", "", err
	}
	matcher, err := composeMembershipSQLBody(c84, "record_platform_internal.compose_membership_matches_manifest")
	if err != nil {
		return "", "", err
	}
	c82, err := composeMembershipMigrationText(agentOnlineUpgradeMigration)
	if err != nil {
		return "", "", err
	}
	heartbeat, err := composeMembershipSQLBody(c82, "public.record_platform_compose_membership_heartbeat_v2")
	if err != nil {
		return "", "", err
	}
	part := func(tag string) (string, error) {
		delimiter := "$" + tag + "$"
		start := strings.Index(c84, delimiter)
		if start < 0 {
			return "", fmt.Errorf("missing Compose membership replacement %s", tag)
		}
		remainder := c84[start+len(delimiter):]
		end := strings.Index(remainder, delimiter)
		if end < 0 {
			return "", fmt.Errorf("unterminated Compose membership replacement %s", tag)
		}
		return remainder[:end], nil
	}
	old, err := part("old")
	if err != nil {
		return "", "", err
	}
	next, err := part("new")
	if err != nil {
		return "", "", err
	}
	if strings.Count(heartbeat, old) != 1 {
		return "", "", fmt.Errorf("Compose membership heartbeat predecessor differs")
	}
	heartbeat = strings.Replace(heartbeat, old, next, 1)
	return composeMembershipBodyHash(matcher), composeMembershipBodyHash(heartbeat), nil
}

// Read the SQL literals in the migration's ordered replace calls, including
// doubled quotes and tagged dollar-quoted bodies, without consulting the live
// catalog as an oracle for itself.
func composeMembershipReplacementLiteral(s string) (string, string, error) {
	s = strings.TrimLeft(s, " \t\r\n")
	if len(s) == 0 {
		return "", "", fmt.Errorf("missing Compose membership replacement literal")
	}
	if s[0] == '\'' {
		var b strings.Builder
		for i := 1; i < len(s); i++ {
			if s[i] != '\'' {
				b.WriteByte(s[i])
				continue
			}
			if i+1 < len(s) && s[i+1] == '\'' {
				b.WriteByte('\'')
				i++
				continue
			}
			return b.String(), s[i+1:], nil
		}
	} else if s[0] == '$' {
		if end := strings.IndexByte(s[1:], '$'); end >= 0 {
			delim := s[:end+2]
			body := s[len(delim):]
			if close := strings.Index(body, delim); close >= 0 {
				return body[:close], body[close+len(delim):], nil
			}
		}
	}
	return "", "", fmt.Errorf("invalid Compose membership replacement literal")
}

func composeSourceMembershipProjectorBody(c82, c84 string) (string, error) {
	body, err := composeMembershipSQLBody(c82, "public.record_platform_compose_inventory_upgrade")
	if err != nil {
		return "", err
	}
	marker := "-- Derive the source-only entry point"
	start := strings.Index(c84, marker)
	if start < 0 {
		return "", fmt.Errorf("missing source membership projector compiler")
	}
	s := c84[start:]
	const signatureCall = "changed:=replace(definition,"
	index := strings.Index(s, signatureCall)
	if index < 0 || strings.Count(s, signatureCall) != 1 {
		return "", fmt.Errorf("source membership projector signature replacement differs")
	}
	s = s[index+len(signatureCall):]
	oldSignature, rest, err := composeMembershipReplacementLiteral(s)
	if err != nil {
		return "", err
	}
	rest = strings.TrimLeft(rest, " \t\r\n")
	if !strings.HasPrefix(rest, ",") {
		return "", fmt.Errorf("invalid source membership signature replacement separator")
	}
	newSignature, rest, err := composeMembershipReplacementLiteral(rest[1:])
	if err != nil {
		return "", err
	}
	if oldSignature != "public.record_platform_compose_inventory_upgrade(bytea, bytea)" ||
		newSignature != "record_platform_internal.project_source_compose_membership_c84(activation bytea, rotation bytea, rid text, intent_digest bytea, old_manifest_digest bytea, prepared_revision bigint, center_predecessor bytea, processor_predecessor bytea, witness_id text, witness_system text, witness_oid oid, witness_database text, witness_epoch bigint, enrollment_activation bytea, center_target bytea, processor_target bytea)" {
		return "", fmt.Errorf("source membership projector signature differs")
	}
	s = rest
	const call = "changed:=replace(changed,"
	replacements := 0
	for {
		index := strings.Index(s, call)
		if index < 0 {
			break
		}
		s = s[index+len(call):]
		old, rest, err := composeMembershipReplacementLiteral(s)
		if err != nil {
			return "", err
		}
		rest = strings.TrimLeft(rest, " \t\r\n")
		if !strings.HasPrefix(rest, ",") {
			return "", fmt.Errorf("invalid source membership replacement separator")
		}
		next, rest, err := composeMembershipReplacementLiteral(rest[1:])
		if err != nil {
			return "", err
		}
		s = rest
		if strings.Count(body, old) != 1 {
			return "", fmt.Errorf("source membership projector predecessor replacement %d differs", replacements+1)
		}
		body = strings.Replace(body, old, next, 1)
		replacements++
	}
	if replacements != 11 {
		return "", fmt.Errorf("source membership projector replacement count differs: %d", replacements)
	}
	return body, nil
}

func verifyComposeSourceMembershipCatalog(ctx context.Context, tx pgx.Tx, owner string) error {
	c83, err := composeMembershipMigrationText(composeLocalRestoreMigration)
	if err != nil {
		return err
	}
	binder, err := composeMembershipSQLBody(c83, "record_platform_internal.bind_compose_membership_c83")
	if err != nil {
		return err
	}
	binder = strings.NewReplacer("bind_compose_membership_c83", "bind_compose_membership_c84", "compose_membership_c83_binding", "compose_membership_c84_binding", "0083_compose_local_restore.sql", "0084_compose_source_membership.sql", "0082_agent_online_upgrade.sql", "0083_compose_local_restore.sql").Replace(binder)
	c84, err := composeMembershipMigrationText(composeSourceMembershipMigration)
	if err != nil {
		return err
	}
	c82, err := composeMembershipMigrationText(agentOnlineUpgradeMigration)
	if err != nil {
		return err
	}
	projector, err := composeSourceMembershipProjectorBody(c82, c84)
	if err != nil {
		return err
	}
	var valid bool
	err = tx.QueryRow(ctx, `select
	  not exists(select 1 from (values
	    ('compose_source_membership_c84',15), ('compose_membership_c84_binding',7)
	  ) expected(name,columns) where not exists(select 1 from pg_class c join pg_namespace n on n.oid=c.relnamespace
	    where n.nspname='record_platform_internal' and c.relname=expected.name and c.relkind='r'
	      and c.relpersistence='p' and not c.relispartition and not c.relrowsecurity and not c.relforcerowsecurity
	      and pg_get_userbyid(c.relowner)=$1
	      and (select count(*) from pg_attribute a where a.attrelid=c.oid and a.attnum>0 and not a.attisdropped)=expected.columns
	      and exists(select 1 from pg_constraint k where k.conrelid=c.oid and k.contype='p' and k.convalidated and not k.condeferrable and k.conkey=array[1]::smallint[])
	      and (select count(*) from pg_trigger t where t.tgrelid=c.oid and not t.tgisinternal)=1
	      and exists(select 1 from pg_trigger t join pg_proc f on f.oid=t.tgfoid join pg_namespace fn on fn.oid=f.pronamespace
	        where t.tgrelid=c.oid and t.tgname=expected.name||'_immutable' and t.tgtype=58 and not t.tgisinternal
	          and t.tgenabled='O' and t.tgconstraint=0 and t.tgparentid=0 and not t.tgdeferrable and not t.tginitdeferred
	          and t.tgqual is null and t.tgnargs=0 and octet_length(t.tgargs)=0 and t.tgattr=''::int2vector
	          and t.tgoldtable is null and t.tgnewtable is null and fn.nspname='record_platform_internal'
	          and f.proname='reject_immutable_mutation' and f.pronargs=0 and f.prorettype='pg_catalog.trigger'::regtype
	          and f.prosecdef and pg_get_userbyid(f.proowner)=$1)))
	  and not exists(select 1 from (values
	    ('compose_source_membership_c84',1,'singleton','pg_catalog.bool'::regtype),
	    ('compose_source_membership_c84',2,'rid','pg_catalog.text'::regtype),
	    ('compose_source_membership_c84',3,'intent_digest','pg_catalog.bytea'::regtype),
	    ('compose_source_membership_c84',4,'predecessor_manifest','pg_catalog.bytea'::regtype),
	    ('compose_source_membership_c84',5,'current_manifest','pg_catalog.bytea'::regtype),
	    ('compose_source_membership_c84',6,'prepared_revision','pg_catalog.int8'::regtype),
	    ('compose_source_membership_c84',7,'center_predecessor','pg_catalog.bytea'::regtype),
	    ('compose_source_membership_c84',8,'processor_predecessor','pg_catalog.bytea'::regtype),
	    ('compose_source_membership_c84',9,'runtime_principal','pg_catalog.name'::regtype),
	    ('compose_source_membership_c84',10,'worker_principal','pg_catalog.name'::regtype),
	    ('compose_source_membership_c84',11,'source_admission','pg_catalog.jsonb'::regtype),
	    ('compose_source_membership_c84',12,'enrollment_activation','pg_catalog.bytea'::regtype),
	    ('compose_source_membership_c84',13,'target_revision','pg_catalog.int8'::regtype),
	    ('compose_source_membership_c84',14,'center_target','pg_catalog.bytea'::regtype),
	    ('compose_source_membership_c84',15,'processor_target','pg_catalog.bytea'::regtype),
	    ('compose_membership_c84_binding',1,'singleton','pg_catalog.bool'::regtype),
	    ('compose_membership_c84_binding',2,'original_manifest','pg_catalog.bytea'::regtype),
	    ('compose_membership_c84_binding',3,'original_migrations','pg_catalog.bytea'::regtype),
	    ('compose_membership_c84_binding',4,'predecessor_manifest','pg_catalog.bytea'::regtype),
	    ('compose_membership_c84_binding',5,'predecessor_migrations','pg_catalog.bytea'::regtype),
	    ('compose_membership_c84_binding',6,'current_manifest','pg_catalog.bytea'::regtype),
	    ('compose_membership_c84_binding',7,'current_migrations','pg_catalog.bytea'::regtype)
	  ) expected(table_name,num,name,typ) where not exists(select 1 from pg_class c
	    join pg_namespace n on n.oid=c.relnamespace join pg_attribute a on a.attrelid=c.oid
	    where n.nspname='record_platform_internal' and c.relname=expected.table_name
	      and a.attnum=expected.num and a.attname=expected.name and a.atttypid=expected.typ
	      and a.attnotnull and not a.attisdropped and a.atttypmod=-1 and a.attndims=0
	      and a.attidentity='' and a.attgenerated=''))
	  and not exists(select 1 from (values
	    ('bind_compose_membership_c84','17 17 17'::oidvector,'pg_catalog.void'::regtype,$2::text),
	    ('project_source_compose_membership_c84','17 17 25 17 17 20 17 17 25 25 26 25 20 17 17 17'::oidvector,'pg_catalog.bytea'::regtype,$3::text)
	  ) expected(name,args,result,source_hash) where not exists(select 1 from pg_proc f join pg_namespace n on n.oid=f.pronamespace
	    where n.nspname='record_platform_internal' and f.proname=expected.name and f.proargtypes=expected.args
	      and f.prorettype=expected.result and f.prokind='f' and not f.proretset and f.prosecdef
	      and pg_get_userbyid(f.proowner)=$1 and f.proconfig=array['search_path=pg_catalog']::text[]
	      and f.provolatile='v' and (select lanname from pg_language where oid=f.prolang)='plpgsql'
	      and encode(pg_catalog.sha256(pg_catalog.convert_to(f.prosrc,'UTF8')),'hex')=expected.source_hash
	      and not exists(select 1 from aclexplode(coalesce(f.proacl,acldefault('f',f.proowner))) a where a.grantee<>f.proowner and a.privilege_type='EXECUTE')))`, owner, composeMembershipBodyHash(binder), composeMembershipBodyHash(projector)).Scan(&valid)
	if err != nil {
		return fmt.Errorf("read Compose source membership catalog: %w", err)
	}
	if !valid {
		return fmt.Errorf("Compose source membership catalog differs")
	}
	return nil
}

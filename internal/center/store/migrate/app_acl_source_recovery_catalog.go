package migrate

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"houfeng/db/migrations"
)

func sourceRecoveryMembershipReplacementHashes() (string, string, error) {
	body, err := migrations.SourceRecoveryFS.ReadFile(protectedComposeRecoveryMigrationPath)
	if err != nil {
		return "", "", err
	}
	sql := string(body)
	matcher, err := composeMembershipSQLBody(sql, "record_platform_internal.compose_membership_matches_manifest")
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
	c84, err := composeMembershipMigrationText(composeSourceMembershipMigration)
	if err != nil {
		return "", "", err
	}
	old, next, err := sourceRecoveryTaggedReplacement(c84)
	if err != nil || strings.Count(heartbeat, old) != 1 {
		return "", "", fmt.Errorf("source recovery C84 heartbeat predecessor differs: %v", err)
	}
	heartbeat = strings.Replace(heartbeat, old, next, 1)
	heartbeat, err = sourceRecoveryApplyNamedReplacement(heartbeat, sql, "public.record_platform_compose_membership_heartbeat_v2(bytea)")
	if err != nil {
		return "", "", err
	}
	return composeMembershipBodyHash(matcher), composeMembershipBodyHash(heartbeat), nil
}

func sourceRecoveryTaggedReplacement(sql string) (string, string, error) {
	read := func(tag string) (string, error) {
		delim := "$" + tag + "$"
		i := strings.Index(sql, delim)
		if i < 0 {
			return "", fmt.Errorf("missing %s replacement", tag)
		}
		rest := sql[i+len(delim):]
		j := strings.Index(rest, delim)
		if j < 0 {
			return "", fmt.Errorf("unterminated %s replacement", tag)
		}
		return rest[:j], nil
	}
	old, err := read("old")
	if err != nil {
		return "", "", err
	}
	next, err := read("new")
	return old, next, err
}

func verifySourceRecoveryCatalog(ctx context.Context, tx pgx.Tx, owner string) error {
	body, err := migrations.SourceRecoveryFS.ReadFile(protectedComposeRecoveryMigrationPath)
	if err != nil {
		return err
	}
	functions := []struct {
		schema, name, argumentOIDs, result, language, volatility string
	}{
		{"record_platform_internal", "source_compose_recovery_bootstrap", "", "void", "plpgsql", "v"},
		{"record_platform_internal", "source_compose_recovery_begin", "3802", "void", "plpgsql", "v"},
		{"record_platform_internal", "source_compose_recovery_stage", "3802", "bigint", "plpgsql", "v"},
		{"record_platform_internal", "source_compose_recovery_physical_matches", "", "boolean", "sql", "s"},
		{"record_platform_internal", "source_compose_recovery_activate", "25", "bytea", "plpgsql", "v"},
		{"record_platform_internal", "source_compose_recovery_map_obligations", "25 2950 2950 2950 3802", "void", "plpgsql", "v"},
		{"record_platform_internal", "source_compose_recovery_rebind_gc", "25 2950 2950 2950 3802", "void", "plpgsql", "v"},
		{"record_platform_internal", "source_compose_recovery_obligation_matches", "2950 2950 25", "boolean", "sql", "s"},
		{"record_platform_internal", "source_compose_recovery_obligation_observations", "2950 2950 25", "jsonb", "sql", "s"},
		{"record_platform_internal", "source_compose_recovery_install_pin", "25 25 20 17 17 17 20", "void", "plpgsql", "v"},
		{"record_platform_internal", "source_compose_recovery_matches", "", "boolean", "sql", "s"},
		{"record_platform_internal", "source_compose_recovery_manifest_matches", "17 17 17 17", "boolean", "sql", "s"},
		{"record_platform_internal", "source_compose_recovery_read", "", "TABLE(anchor jsonb, stage jsonb, receipt jsonb)", "plpgsql", "s"},
		{"record_platform_internal", "source_compose_recovery_open", "25 20 2950", "void", "plpgsql", "v"},
		{"public", "source_compose_recovery_admit", "2950", "boolean", "sql", "s"},
		{"public", "source_compose_recovery_boot_matches", "25 2950", "boolean", "sql", "s"},
		{"public", "source_compose_recovery_gc_obligation_linked", "2950 2950 25 25 25", "boolean", "sql", "s"},
		{"public", "source_compose_recovery_status", "2950", "TABLE(application_domain_id text, application_system_identifier text, application_database_oid oid, application_database_name text, application_identity_epoch bigint, witness_domain_id text, witness_system_identifier text, witness_database_oid oid, witness_database_name text, witness_identity_epoch bigint, recovery_id text, generation bigint, manifest_digest bytea, credential_manifest_digest bytea, launch_revision bigint, activation_digest bytea)", "plpgsql", "s"},
	}
	for _, f := range functions {
		source, err := composeMembershipSQLBody(string(body), f.schema+"."+f.name)
		if err != nil {
			return err
		}
		var valid bool
		err = tx.QueryRow(ctx, `select exists(select 1 from pg_catalog.pg_proc p
			join pg_catalog.pg_namespace n on n.oid=p.pronamespace
			join pg_catalog.pg_language l on l.oid=p.prolang
			where n.nspname=$1 and p.proname=$2 and p.proargtypes=$3::text::oidvector and p.proowner=10
			  and p.prokind='f' and p.prosecdef=($2 not in ('source_compose_recovery_begin','source_compose_recovery_map_obligations','source_compose_recovery_rebind_gc')) and p.proconfig=array['search_path=pg_catalog']::text[]
			  and l.lanname=$4 and p.provolatile=$5::"char" and pg_catalog.pg_get_function_result(p.oid)=$6
			  and p.proparallel='u' and not p.proisstrict and not p.proleakproof
			  and p.procost=100 and p.provariadic=0 and p.prosupport=0 and p.pronargdefaults=0
			  and pg_catalog.encode(pg_catalog.sha256(pg_catalog.convert_to(p.prosrc,'UTF8')),'hex')=$7)`,
			f.schema, f.name, f.argumentOIDs, f.language, f.volatility, f.result, composeMembershipBodyHash(source)).Scan(&valid)
		if err != nil {
			return fmt.Errorf("read source recovery function %s: %w", f.name, err)
		}
		if !valid {
			return fmt.Errorf("source recovery function %s differs from embedded contract", f.name)
		}
	}
	if err := verifySourceRecoveryTables(ctx, tx, owner); err != nil {
		return err
	}
	if err := verifySourceRecoveryBootCatalog(ctx, tx); err != nil {
		return err
	}
	if err := verifySourceRecoveryObligationTable(ctx, tx); err != nil {
		return err
	}
	return verifySourceRecoveryGCTable(ctx, tx)
}

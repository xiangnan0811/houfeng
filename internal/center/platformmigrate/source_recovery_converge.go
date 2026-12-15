package platformmigrate

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	witnessMigrations "houfeng/db/deletionwitness/migrations"
)

// ConvergeSourceRecoveryAuthority upgrades an already enrolled, dedicated W2
// from the exact 0003 catalog to 0004. A repeat is valid only before the first
// durable recovery binding, while the cutpoint-era ACL is still exact. The
// caller must maintain the existing external offline fence throughout.
func ConvergeSourceRecoveryAuthority(ctx context.Context, db *pgxpool.Pool, roles SourceAuthorityRoles) (DomainIdentity, error) {
	if db == nil {
		return DomainIdentity{}, fmt.Errorf("source recovery authority has no PostgreSQL pool")
	}
	if err := roles.Validate(); err != nil {
		return DomainIdentity{}, err
	}
	sources, err := migrationSources(witnessMigrations.FS)
	if err != nil {
		return DomainIdentity{}, err
	}
	names := []string{"0001_create_full_witness.sql", "0002_source_retirement_authority.sql", recordBirthMigration, sourceRecoveryMigration}
	if len(sources) != len(names) {
		return DomainIdentity{}, fmt.Errorf("unexpected witness migration source set")
	}
	for _, name := range names {
		if _, ok := sources[name]; !ok {
			return DomainIdentity{}, fmt.Errorf("missing witness migration %q", name)
		}
	}
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return DomainIdentity{}, fmt.Errorf("begin source recovery authority convergence: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(1213154899, 83)`); err != nil {
		return DomainIdentity{}, fmt.Errorf("lock witness convergence: %w", err)
	}
	allowed := append(sourceAuthorityAllowedRelations(), sourceRecoveryTables...)
	var session, current string
	var dedicated bool
	if err := tx.QueryRow(ctx, `select session_user, current_user,
		not exists (select 1 from pg_catalog.pg_class c
		join pg_catalog.pg_namespace n on n.oid = c.relnamespace
		where n.nspname not in ('pg_catalog','information_schema') and n.nspname !~ '^pg_'
		and c.relkind in ('r','p','S','v','m','f')
		and not (n.nspname = 'public' and c.relname = any($1::text[]))
		and not exists (select 1 from pg_depend d where d.classid = 'pg_class'::regclass
			and d.objid = c.oid and d.deptype = 'e'))`, allowed).Scan(&session, &current, &dedicated); err != nil {
		return DomainIdentity{}, fmt.Errorf("inspect dedicated witness database: %w", err)
	}
	if session != current || !dedicated {
		return DomainIdentity{}, fmt.Errorf("source recovery authority requires a direct bootstrap connection to a dedicated witness database")
	}
	for _, role := range roles.names() {
		if role == session {
			return DomainIdentity{}, fmt.Errorf("source recovery bootstrap cannot reuse managed role %q", role)
		}
	}
	if err := sourceAuthorityCheckRoles(ctx, tx, roles); err != nil {
		return DomainIdentity{}, err
	}
	applied, err := witnessLedgerTx(ctx, tx)
	if err != nil {
		return DomainIdentity{}, err
	}
	if len(applied) != 3 && len(applied) != 4 {
		return DomainIdentity{}, fmt.Errorf("mixed source recovery witness migration ledger")
	}
	for i, name := range names {
		checksum, present := applied[name]
		if (i < 3 && !present) || (present && checksum != sources[name].checksum) {
			return DomainIdentity{}, fmt.Errorf("witness migration checksum or predecessor mismatch for %q", name)
		}
	}
	for name := range applied {
		if _, ok := sources[name]; !ok {
			return DomainIdentity{}, fmt.Errorf("unknown witness migration %q", name)
		}
	}
	_, successor := applied[sourceRecoveryMigration]
	if len(applied) == 4 && !successor {
		return DomainIdentity{}, fmt.Errorf("mixed source recovery witness successor ledger")
	}
	if _, err := tx.Exec(ctx, `lock table public.source_authority_state in exclusive mode`); err != nil {
		return DomainIdentity{}, fmt.Errorf("lock source authority enrollment: %w", err)
	}
	fresh, err := sourceAuthorityEnrollment(ctx, tx, roles)
	if err != nil {
		return DomainIdentity{}, err
	}
	if fresh {
		return DomainIdentity{}, fmt.Errorf("source recovery requires existing source authority enrollment")
	}
	if successor {
		var bound bool
		if err := tx.QueryRow(ctx, `select exists(select 1 from public.source_recovery_bindings)`).Scan(&bound); err != nil {
			return DomainIdentity{}, fmt.Errorf("inspect recovery bindings: %w", err)
		}
		if bound {
			return DomainIdentity{}, fmt.Errorf("source recovery convergence repeat is only valid before the first recovery binding")
		}
	}
	objects, err := sourceAuthorityObjectsAt(ctx, tx, true, successor)
	if err != nil {
		return DomainIdentity{}, err
	}
	if err := sourceAuthorityCheckOwnership(ctx, tx, roles, objects, false, session); err != nil {
		return DomainIdentity{}, err
	}
	oldGrants := sourceAuthorityGrants(roles, objects)
	if err := sourceAuthorityCheckACL(ctx, tx, roles, objects, oldGrants, false); err != nil {
		return DomainIdentity{}, err
	}
	if err := checkRecoveryWitnessCatalog(ctx, tx, sources, successor); err != nil {
		return DomainIdentity{}, err
	}
	identity, err := provisionPostgresDomainIdentityTx(ctx, tx, DomainKindDeletionWitness, false)
	if err != nil {
		return DomainIdentity{}, err
	}
	if !successor {
		if err := applyWitnessMigrationTx(ctx, tx, sourceRecoveryMigration, sources[sourceRecoveryMigration]); err != nil {
			return DomainIdentity{}, err
		}
		objects, err = sourceAuthorityObjectsAt(ctx, tx, true, true)
		if err != nil {
			return DomainIdentity{}, err
		}
		for _, object := range objects {
			if !isSourceRecoveryObject(object) {
				continue
			}
			if object.owner != session {
				return DomainIdentity{}, fmt.Errorf("unexpected new witness object owner for %s", object.identity)
			}
			if _, err := tx.Exec(ctx, "alter "+object.kind+" "+object.identity+" owner to "+pgx.Identifier{roles.Owner}.Sanitize()); err != nil {
				return DomainIdentity{}, fmt.Errorf("transfer source recovery authority %s: %w", object.identity, err)
			}
		}
		newGrants := sourceAuthorityGrants(roles, objects)
		oldSet := make(map[sourceAuthorityGrant]bool, len(oldGrants))
		newSet := make(map[sourceAuthorityGrant]bool, len(newGrants))
		for _, grant := range oldGrants {
			oldSet[grant] = true
		}
		for _, grant := range newGrants {
			newSet[grant] = true
		}
		for _, grant := range oldGrants {
			if newSet[grant] {
				continue
			}
			object := sourceAuthorityFindObject(objects, grant.kind, grant.oid)
			if _, err := tx.Exec(ctx, "revoke "+grant.privilege+" on "+grant.kind+" "+object.identity+" from "+pgx.Identifier{grant.role}.Sanitize()); err != nil {
				return DomainIdentity{}, fmt.Errorf("revoke obsolete source authority privilege on %s: %w", object.identity, err)
			}
		}
		for _, grant := range newGrants {
			if oldSet[grant] {
				continue
			}
			object := sourceAuthorityFindObject(objects, grant.kind, grant.oid)
			if _, err := tx.Exec(ctx, "grant "+grant.privilege+" on "+grant.kind+" "+object.identity+" to "+pgx.Identifier{grant.role}.Sanitize()); err != nil {
				return DomainIdentity{}, fmt.Errorf("grant source recovery authority privilege on %s: %w", object.identity, err)
			}
		}
	}
	if err := sourceAuthorityCheckOwnership(ctx, tx, roles, objects, false, session); err != nil {
		return DomainIdentity{}, err
	}
	if err := sourceAuthorityCheckACL(ctx, tx, roles, objects, sourceAuthorityGrants(roles, objects), false); err != nil {
		return DomainIdentity{}, err
	}
	if err := checkRecoveryWitnessCatalog(ctx, tx, sources, true); err != nil {
		return DomainIdentity{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return DomainIdentity{}, fmt.Errorf("commit source recovery authority convergence (resolve exact successor before retry): %w", err)
	}
	return identity, nil
}

func isSourceRecoveryObject(object sourceAuthorityObject) bool {
	for _, name := range sourceRecoveryTables {
		if object.kind == "table" && object.identity == "public."+name {
			return true
		}
	}
	for _, name := range sourceRecoveryFunctions {
		if object.kind == "function" && object.identity == name {
			return true
		}
	}
	return false
}

func checkRecoveryWitnessCatalog(ctx context.Context, tx pgx.Tx, sources map[string]migrationSource, successor bool) error {
	if err := checkWitnessImmutableFunction(ctx, tx, sources["0001_create_full_witness.sql"].sql); err != nil {
		return err
	}
	foundation := []string{"record_platform_domain_identity", "record_platform_domain_attestations", "deletion_witness_entries", "deletion_witness_head", "recovery_trust_witness_entries", "recovery_trust_witness_head"}
	if err := checkWitnessCatalog(ctx, tx, sources["0001_create_full_witness.sql"].sql, "witness_foundation", foundation, nil); err != nil {
		return err
	}
	source := sources["0002_source_retirement_authority.sql"].sql
	tables, functions := sourceAuthorityTables, sourceAuthorityFunctions
	if successor {
		source += "\n" + sources[recordBirthMigration].sql + "\n" + sources[sourceRecoveryMigration].sql
		tables = append(append([]string{}, tables...), sourceRecoveryTables...)
		functions = append(append([]string{}, functions...), sourceRecoveryFunctions...)
	}
	prefix := "source_"
	if successor {
		prefix = "source_recovery_reference"
	}
	if err := checkWitnessCatalog(ctx, tx, source, prefix, tables, functions); err != nil {
		return err
	}
	return checkWitnessCatalog(ctx, tx, sources[recordBirthMigration].sql, "record_birth_", recordBirthTables, recordBirthFunctions)
}

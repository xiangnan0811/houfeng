//go:build linux

package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	witnessMigrations "houfeng/db/deletionwitness/migrations"
	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/sourceretirement"
)

// A management or reader pool must not silently reconnect to a physical clone
// after its live-session comparison. Retaining the first connection pointer
// prevents reuse even if pgx discards that connection during this operation.
func sourceBackupPinnedWitnessPool(ctx context.Context, url string) (*pgxpool.Pool, error) {
	config, err := platformmigrate.ParseSourceAuthorityPostgresConfig(strings.TrimSpace(url))
	if err != nil {
		return nil, errComposeOfflineFence
	}
	platformmigrate.PinSourceRecoverySession(config)
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, errComposeOfflineFence
	}
	return pool, nil
}

func sourceBackupPinnedWitness(ctx context.Context, domain sourceretirement.DomainIdentity, url string) (*pgxpool.Pool, sourceretirement.Observation, error) {
	var empty sourceretirement.Observation
	pool, err := sourceBackupPinnedWitnessPool(ctx, url)
	if err != nil {
		return nil, empty, errComposeOfflineFence
	}
	fail := func() (*pgxpool.Pool, sourceretirement.Observation, error) {
		pool.Close()
		return nil, empty, errComposeOfflineFence
	}
	authority, err := sourceretirement.NewAuthority(pool, domain)
	if err != nil {
		return fail()
	}
	state, err := authority.Snapshot(ctx)
	if err != nil {
		return fail()
	}
	var reader bool
	if pool.QueryRow(ctx, `select session_user = current_user and exists (select 1 from public.source_authority_principals where principal=session_user and purpose='reader' and generation > 0 and generation <= $1 and recovery_id is null)`, int64(state.Generation)).Scan(&reader) != nil || !reader {
		return fail()
	}
	return pool, state, nil
}

func sourceBackupCheckWitnessBlockers(purpose, deployment string, inventory sourceretirement.RecoveryInventory) error {
	if _, exists := inventory.LegacyDeployments[deployment]; exists {
		return ErrSourceBackupEligibilityBlocked
	}
	if purpose == "final_transfer" {
		for _, blocker := range inventory.LegacyBlockers {
			if blocker.Unlocatable {
				return ErrSourceBackupEligibilityBlocked
			}
		}
	}
	return nil
}

// sourceBackupSameWitness proves all three pinned sessions belong to the same
// live W2 database. Both locally generated markers remain set during the one
// bootstrap observation, so a physical clone cannot supply either session.
func sourceBackupSameWitness(ctx context.Context, bootstrap, reader, provisioner *pgxpool.Pool) error {
	read, err := reader.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return errComposeOfflineFence
	}
	defer read.Rollback(context.Background())
	provision, err := provisioner.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return errComposeOfflineFence
	}
	defer provision.Rollback(context.Background())
	type session struct {
		marker, role, database string
		pid                    int32
	}
	observe := func(tx pgx.Tx, s *session) error {
		return tx.QueryRow(ctx, `select pg_catalog.set_config('application_name', pg_catalog.gen_random_uuid()::text, true), pg_catalog.pg_backend_pid(), session_user::text, current_database()`).Scan(&s.marker, &s.pid, &s.role, &s.database)
	}
	var r, p session
	if observe(read, &r) != nil || observe(provision, &p) != nil || r.pid == p.pid {
		return errComposeOfflineFence
	}
	var rm, rr, rd, pm, pr, pd, database string
	err = bootstrap.QueryRow(ctx, `select r.application_name,r.usename,r.datname,p.application_name,p.usename,p.datname,current_database()
		from pg_catalog.pg_stat_activity r cross join pg_catalog.pg_stat_activity p where r.pid=$1 and p.pid=$2`, r.pid, p.pid).Scan(&rm, &rr, &rd, &pm, &pr, &pd, &database)
	if err != nil || r.marker != rm || r.role != rr || r.database != rd || p.marker != pm || p.role != pr || p.database != pd || r.database != database || p.database != database || read.Commit(ctx) != nil || provision.Commit(ctx) != nil {
		return errComposeOfflineFence
	}
	return nil
}

func sourceBackupWitnessRoles(ctx context.Context, bootstrap *pgxpool.Pool, cfg SourceMaintenanceConfig, enrollment sourceBackupEnrollment, provisionerURL string) (platformmigrate.SourceAuthorityRoles, error) {
	var roles platformmigrate.SourceAuthorityRoles
	if bootstrap.QueryRow(ctx, `select pg_catalog.pg_get_userbyid(c.relowner) from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace where n.nspname='public' and c.relname='source_authority_state' and c.relkind='r'`).Scan(&roles.Owner) != nil {
		return roles, errComposeOfflineFence
	}
	for _, item := range []struct {
		purpose string
		target  *string
	}{{"reader", &roles.Reader}, {"producer", &roles.Producer}, {"provisioner", &roles.Provisioner}} {
		var count int
		if bootstrap.QueryRow(ctx, `select count(*),coalesce(min(principal::text),'') from public.source_authority_principals where purpose=$1 and generation=1 and recovery_id is null`, item.purpose).Scan(&count, item.target) != nil || count != 1 {
			return roles, errComposeOfflineFence
		}
	}
	readerConfig, e1 := platformmigrate.ParseSourceAuthorityPostgresConfig(cfg.ReaderDatabaseURL)
	provisionerConfig, e2 := platformmigrate.ParseSourceAuthorityPostgresConfig(strings.TrimSpace(provisionerURL))
	if e1 != nil || e2 != nil || readerConfig.ConnConfig.User != roles.Reader || provisionerConfig.ConnConfig.User != roles.Provisioner || enrollment.Config.Producer.Principal != roles.Producer {
		return roles, errComposeOfflineFence
	}
	for _, item := range []struct {
		signature string
		target    *string
	}{{"public.record_birth_reserve(bytea)", &roles.BirthProducer}, {"public.record_birth_continuity(bytea)", &roles.BirthReader}} {
		var names []string
		err := bootstrap.QueryRow(ctx, `select coalesce(array_agg(distinct r.rolname::text order by r.rolname::text),'{}'::text[]) from pg_catalog.pg_proc p cross join lateral pg_catalog.aclexplode(coalesce(p.proacl,pg_catalog.acldefault('f',p.proowner))) a join pg_catalog.pg_roles r on r.oid=a.grantee where p.oid=pg_catalog.to_regprocedure($1) and a.privilege_type='EXECUTE' and a.grantee<>0 and a.grantee<>p.proowner`, item.signature).Scan(&names)
		if err != nil || len(names) > 1 {
			return roles, errComposeOfflineFence
		}
		if len(names) == 1 {
			*item.target = names[0]
		}
	}
	if roles.Validate() != nil {
		return roles, errComposeOfflineFence
	}
	return roles, nil
}

// Convergence runs once under the held source guard, after APP closure. An
// already installed 0004 is observed rather than reconverged after later grants.
func sourceBackupEnsureWitness(ctx context.Context, bootstrap, reader *pgxpool.Pool, cfg SourceMaintenanceConfig, enrollment sourceBackupEnrollment, provisionerURL string) error {
	provisioner, err := sourceBackupPinnedWitnessPool(ctx, provisionerURL)
	if err != nil {
		return errComposeOfflineFence
	}
	defer provisioner.Close()
	if sourceBackupSameWitness(ctx, bootstrap, reader, provisioner) != nil {
		return errComposeOfflineFence
	}
	roles, err := sourceBackupWitnessRoles(ctx, bootstrap, cfg, enrollment, provisionerURL)
	if err != nil {
		return errComposeOfflineFence
	}
	names := []string{"0001_create_full_witness.sql", "0002_source_retirement_authority.sql", "0003_record_birth_authority.sql", "0004_source_recovery_cutpoint.sql"}
	rows, err := bootstrap.Query(ctx, `select name,checksum from public.schema_migrations`)
	if err != nil {
		return errComposeOfflineFence
	}
	actual := make(map[string]string, len(names))
	for rows.Next() {
		var name, checksum string
		if rows.Scan(&name, &checksum) != nil || actual[name] != "" {
			rows.Close()
			return errComposeOfflineFence
		}
		actual[name] = checksum
	}
	err = rows.Err()
	rows.Close()
	if err != nil || (len(actual) != 3 && len(actual) != 4) {
		return errComposeOfflineFence
	}
	for i, name := range names {
		body, err := witnessMigrations.FS.ReadFile(name)
		if err != nil {
			return errComposeOfflineFence
		}
		digest := sha256.Sum256(body)
		if i == 3 && len(actual) == 3 {
			continue
		}
		if actual[name] != hex.EncodeToString(digest[:]) {
			return errComposeOfflineFence
		}
	}
	if len(actual) == 4 {
		return nil
	}
	identity, err := platformmigrate.ConvergeSourceRecoveryAuthority(ctx, bootstrap, roles)
	if err != nil || (sourceretirement.DomainIdentity{ID: identity.ID, SystemIdentifier: identity.PostgresSystemIdentifier, DatabaseOID: identity.DatabaseOID, DatabaseName: identity.DatabaseName, Epoch: uint64(identity.IdentityEpoch)}) != cfg.Witness {
		return errComposeOfflineFence
	}
	return nil
}

// The same pinned sessions used in the marker checks are used for registration
// and subsequent exact reader readback; an endpoint reconnect fails closed.
func sourceBackupRegisterCapture(ctx context.Context, reader *pgxpool.Pool, domain sourceretirement.DomainIdentity, capture sourceretirement.RecoveryCapture, inventory sourceretirement.RecoveryInventory, bootstrapURL, provisionerURL string) (sourceretirement.RecoveryCapture, error) {
	var empty sourceretirement.RecoveryCapture
	bootstrap, err := sourceBackupPinnedWitnessPool(ctx, bootstrapURL)
	if err != nil {
		return empty, errComposeOfflineFence
	}
	defer bootstrap.Close()
	provisioner, err := sourceBackupPinnedWitnessPool(ctx, provisionerURL)
	if err != nil {
		return empty, errComposeOfflineFence
	}
	defer provisioner.Close()
	if sourceBackupSameWitness(ctx, bootstrap, reader, provisioner) != nil {
		return empty, errComposeOfflineFence
	}
	authority, err := sourceretirement.NewAuthority(provisioner, domain)
	if err != nil {
		return empty, errComposeOfflineFence
	}
	stored, err := authority.RegisterRecoveryCapture(ctx, capture, inventory)
	if err != nil {
		return empty, errComposeOfflineFence
	}
	return stored, nil
}

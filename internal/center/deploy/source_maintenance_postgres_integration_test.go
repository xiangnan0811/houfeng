//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/sourceenrollment"
	"houfeng/internal/center/sourceretirement"
	"houfeng/internal/center/store"
	"houfeng/internal/center/store/migrate"
)

// Both variants start with isolated, already-quiescent APP and W2 databases.
func TestPostgresIntegrationSourceMaintenanceInterlock(t *testing.T) {
	testPostgresIntegrationSourceMaintenanceInterlock(t, false)
}

func TestPostgresIntegrationComposeSourceV1LaunchHandoff(t *testing.T) {
	testPostgresIntegrationSourceMaintenanceInterlock(t, true)
}

func testPostgresIntegrationSourceMaintenanceInterlock(t *testing.T, protected bool) {
	t.Helper()
	if os.Getenv("HOUFENG_POSTGRES_INTEGRATION") != "1" {
		t.Skip("set HOUFENG_POSTGRES_INTEGRATION=1 through the strict PostgreSQL runner")
	}
	if os.Getenv("HOUFENG_RECORD_PLATFORM_EPHEMERAL_OWNER") == "" || os.Getenv("HOUFENG_RECORDS_RUN_ID") == "" || os.Getenv("HOUFENG_DATABASE_URL") == "" || os.Getenv("HOUFENG_DELETION_WITNESS_DATABASE_URL") == "" {
		t.Fatal("source maintenance requires the ownership-checked independent APP and W2 PostgreSQL runner")
	}
	fixtureRoot := os.Getenv("HOUFENG_BIRTH_LAUNCH_FIXTURE_ROOT")
	if protected && (fixtureRoot == "" || !filepath.IsAbs(fixtureRoot) || filepath.Clean(fixtureRoot) != fixtureRoot || os.Getuid() != composeLaunchPublisherUID || os.Geteuid() != composeLaunchPublisherUID) {
		t.Fatal("protected source handoff requires UID10002 and an absolute protected fixture root")
	}
	if protected {
		groups, err := os.Getgroups()
		if err != nil {
			t.Fatal(err)
		}
		hasRuntimeGroup := os.Getegid() == composeLaunchRuntimeGID
		for _, group := range groups {
			hasRuntimeGroup = hasRuntimeGroup || group == composeLaunchRuntimeGID
		}
		if !hasRuntimeGroup {
			t.Fatal("protected source publisher requires access to GID10001")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	appConfig, err := pgxpool.ParseConfig(os.Getenv("HOUFENG_DATABASE_URL"))
	if err != nil || appConfig.ConnConfig.User != "postgres" {
		t.Fatal("APP fixture requires a direct postgres bootstrap URL")
	}
	appAdmin, err := pgxpool.NewWithConfig(ctx, appConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(appAdmin.Close)
	assertComposeIntegrationFixtureHasNoProductionState(t, ctx, appAdmin)
	config := uniqueComposeIntegrationConfig(t, appConfig.ConnConfig.Password)
	var protectedDirectory string
	if protected {
		protectedDirectory, err = os.MkdirTemp(fixtureRoot, "source-handoff-pg-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(protectedDirectory) })
		if err := os.Chmod(protectedDirectory, 0o755); err != nil {
			t.Fatal(err)
		}
		centerDirectory := filepath.Join(protectedDirectory, "center-config")
		if err := os.Mkdir(centerDirectory, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(centerDirectory, 0o755); err != nil {
			t.Fatal(err)
		}
		config.AuthorityStateRoot = filepath.Join(protectedDirectory, "authority")
		config.CenterDeploymentIDPath = filepath.Join(centerDirectory, "deployment-id")
	}
	if _, err := appAdmin.Exec(ctx, formatComposeIntegrationDDL(t, ctx, appAdmin, `CREATE DATABASE %I`, config.DatabaseName)); err != nil {
		t.Fatalf("create isolated APP database: %v", err)
	}
	t.Cleanup(func() { cleanupComposeIntegrationDatabase(t, context.Background(), appAdmin, config) })
	openApp := func(ctx context.Context, endpoint composePostgresEndpoint) (*pgxpool.Pool, error) {
		c, err := composeIntegrationEndpointConfig(appConfig, endpoint)
		if err != nil {
			return nil, err
		}
		pool, err := pgxpool.NewWithConfig(ctx, c)
		if err != nil {
			return nil, err
		}
		if err := pool.Ping(ctx); err != nil {
			pool.Close()
			return nil, err
		}
		return pool, nil
	}
	app, err := openApp(ctx, composePostgresEndpoint{Database: config.DatabaseName, Role: config.BootstrapRole, Password: config.Passwords.Bootstrap})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	controlDirectory := t.TempDir()
	controlPath := filepath.Join(controlDirectory, "source-authority.json")
	workloadControlPath := controlPath
	if protected {
		controlDirectory = "/fixture/host/maintenance/source"
		controlPath = filepath.Join(controlDirectory, "source-authority.json")
		workloadControlPath = SourceMaintenanceConfigPath
		var stat unix.Stat_t
		if err := unix.Stat(controlDirectory, &stat); err != nil || stat.Mode&0o7777 != 0o700 || stat.Mode&unix.S_IFMT != unix.S_IFDIR || stat.Uid != 10002 || stat.Gid != 10002 {
			t.Fatalf("prepared source directory must be a private UID10002/GID10002 directory: %v", err)
		}
		t.Cleanup(func() {
			_ = os.Remove(controlPath)
			_ = os.RemoveAll(filepath.Join(controlDirectory, "guard"))
		})
	} else if err := os.Chmod(controlDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	deps := composeLaunchIsolatedInitDependencies(openApp)
	if protected {
		deps = defaultComposeInitDependencies(openApp)
	}
	// This fixture exercises the existing V1 source protocol, not ordinary V2
	// enrollment. Seed the historical contract explicitly before source setup.
	deps.preflightAuthority = nil
	deps.prepareAuthority = func(ctx context.Context, pool *pgxpool.Pool, root string, _ *SourceMaintenanceConfig) (recordauthority.VerifiedComposeState, error) {
		contract, err := readComposeDatabaseContractState(ctx, pool)
		if err != nil {
			return recordauthority.VerifiedComposeState{}, err
		}
		return reconcileComposeAuthorityState(root, contract)
	}
	// Protected workloads use the normal Compose layout selection.
	deps.withMaintenance = func(ctx context.Context, pool *pgxpool.Pool, fn func(*SourceMaintenanceConfig) error) error {
		if protected {
			return WithComposeSourceMaintenance(ctx, pool, false, fn)
		}
		return WithSourceMaintenance(ctx, pool, controlPath, false, fn)
	}
	initialize := func(c ComposeInitConfig) error { return initializeComposeWithDependencies(ctx, c, deps) }
	if err := initialize(config); err != nil {
		t.Fatalf("unenrolled initialization: %v", err)
	}
	if err := initialize(config); err != nil {
		t.Fatalf("unenrolled exact initialization: %v", err)
	}
	state, err := recordauthority.LoadComposeState(config.AuthorityStateRoot)
	if err != nil {
		t.Fatal(err)
	}
	if protected && state.MembershipVersion != 1 {
		t.Fatal("protected source handoff requires the signed V1 membership contract")
	}
	authorityPool, err := openApp(ctx, composePostgresEndpoint{Database: config.DatabaseName, Role: config.AuthorityRole, Password: state.DatabasePassword()})
	if err != nil {
		t.Fatal(err)
	}
	defer authorityPool.Close()
	if err := heartbeatComposeAuthority(ctx, authorityPool, state); err != nil {
		t.Fatalf("unenrolled signed heartbeat: %v", err)
	}
	if _, err := platformmigrate.ProvisionPostgresDomainIdentity(ctx, app, platformmigrate.DomainKindApplication); err != nil {
		t.Fatalf("provision APP identity: %v", err)
	}

	witnessURL := os.Getenv("HOUFENG_DELETION_WITNESS_DATABASE_URL")
	witnessConfig, err := pgxpool.ParseConfig(witnessURL)
	if err != nil || witnessConfig.ConnConfig.User != "postgres" {
		t.Fatal("W2 fixture requires a direct postgres bootstrap URL")
	}
	witnessAdmin, err := pgxpool.NewWithConfig(ctx, witnessConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(witnessAdmin.Close)
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	suffix := hex.EncodeToString(random[:])
	witnessDBName := "hf_sm_" + suffix
	roles := platformmigrate.SourceAuthorityRoles{Owner: "hf_sm_o_" + suffix, Reader: "hf_sm_r_" + suffix, Producer: "hf_sm_p_" + suffix, Provisioner: "hf_sm_c_" + suffix}
	recoveryRole := "hf_sm_x_" + suffix
	createdRoles := []string{}
	if _, err := witnessAdmin.Exec(ctx, "create database "+pgx.Identifier{witnessDBName}.Sanitize()); err != nil {
		t.Fatalf("create isolated W2 database: %v", err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if _, err := witnessAdmin.Exec(cleanup, "drop database "+pgx.Identifier{witnessDBName}.Sanitize()+" with (force)"); err != nil {
			t.Errorf("drop isolated W2 database: %v", err)
		}
		for _, role := range createdRoles {
			if _, err := witnessAdmin.Exec(cleanup, "drop role "+pgx.Identifier{role}.Sanitize()); err != nil {
				t.Errorf("drop isolated W2 role: %v", err)
			}
		}
	})
	witnessPassword := "source-maintenance-" + suffix
	createRole := func(role string, login bool) {
		t.Helper()
		attribute := "login"
		if !login {
			attribute = "nologin"
		}
		var ddl string
		if err := witnessAdmin.QueryRow(ctx, `select format('create role %I `+attribute+` noinherit nosuperuser nocreatedb nocreaterole noreplication nobypassrls password %L', $1::text, $2::text)`, role, witnessPassword).Scan(&ddl); err != nil {
			t.Fatal(err)
		}
		if _, err := witnessAdmin.Exec(ctx, ddl); err != nil {
			t.Fatalf("create W2 role: %v", err)
		}
		createdRoles = append(createdRoles, role)
	}
	createRole(roles.Owner, false)
	createRole(roles.Reader, true)
	createRole(roles.Producer, true)
	createRole(roles.Provisioner, true)
	witnessConfig.ConnConfig.Database = witnessDBName
	witness, err := pgxpool.NewWithConfig(ctx, witnessConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer witness.Close()
	physical, err := platformmigrate.ProvisionSourceAuthority(ctx, witness, roles)
	if err != nil {
		t.Fatalf("provision W2 roles and schema: %v", err)
	}
	domain := sourceretirement.DomainIdentity{ID: physical.ID, SystemIdentifier: physical.PostgresSystemIdentifier, DatabaseOID: physical.DatabaseOID, DatabaseName: physical.DatabaseName, Epoch: uint64(physical.IdentityEpoch)}
	var appSystem string
	if err := app.QueryRow(ctx, `select system_identifier::text from pg_control_system()`).Scan(&appSystem); err != nil || appSystem == domain.SystemIdentifier {
		t.Fatalf("APP and W2 must be independent PostgreSQL systems: %v", err)
	}
	openWitness := func(role string) *pgxpool.Pool {
		t.Helper()
		c := witnessConfig.Copy()
		c.ConnConfig.User, c.ConnConfig.Password = role, witnessPassword
		pool, err := pgxpool.NewWithConfig(ctx, c)
		if err != nil {
			t.Fatal(err)
		}
		var session, current string
		if err := pool.QueryRow(ctx, `select session_user, current_user`).Scan(&session, &current); err != nil || session != role || current != role {
			pool.Close()
			t.Fatalf("W2 direct role authentication failed for %s: %v", role, err)
		}
		t.Cleanup(pool.Close)
		return pool
	}
	readerPool := openWitness(roles.Reader)
	producerPool := openWitness(roles.Producer)
	provisionerPool := openWitness(roles.Provisioner)
	reader, err := sourceretirement.NewAuthority(readerPool, domain)
	if err != nil {
		t.Fatal(err)
	}
	producer, err := sourceretirement.NewAuthority(producerPool, domain)
	if err != nil {
		t.Fatal(err)
	}
	provisioner, err := sourceretirement.NewAuthority(provisionerPool, domain)
	if err != nil {
		t.Fatal(err)
	}
	for name, principal := range map[string]*sourceretirement.Authority{"reader": reader, "producer": producer, "provisioner": provisioner} {
		if _, err := principal.Snapshot(ctx); err != nil {
			t.Fatalf("%s W2 snapshot: %v", name, err)
		}
	}
	if _, err := readerPool.Exec(ctx, `delete from public.source_authority_state`); err == nil {
		t.Fatal("W2 reader obtained direct mutation privilege")
	}
	if _, err := producerPool.Exec(ctx, `delete from public.source_authority_state`); err == nil {
		t.Fatal("W2 producer obtained direct mutation privilege")
	}
	readerURL, err := url.Parse(witnessURL)
	if err != nil {
		t.Fatal(err)
	}
	readerURL.User = url.UserPassword(roles.Reader, witnessPassword)
	readerURL.Path = "/" + witnessDBName
	maintenance, err := ProvisionSourceMaintenanceConfig(controlPath, domain, readerURL.String())
	if err != nil {
		t.Fatalf("explicitly provision protected source guard: %v", err)
	}
	if maintenance.BirthInstalled || maintenance.BirthLineageID != "" || maintenance.BirthProtocolVersion != 0 || maintenance.BirthReaderDatabaseURL != "" {
		t.Fatal("new source maintenance config must explicitly start without a birth installation")
	}
	configData, err := os.ReadFile(controlPath)
	if err != nil {
		t.Fatal(err)
	}
	var configFields map[string]json.RawMessage
	if err := json.Unmarshal(configData, &configFields); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"birth_installed": "false", "birth_lineage_id": `""`, "birth_protocol_version": "0", "birth_reader_database_url": `""`,
	} {
		if string(configFields[name]) != want {
			t.Fatalf("new config omitted or changed %s", name)
		}
	}
	if protected {
		if string(configFields["guard_directory"]) != `"guard"` {
			t.Fatal("stock source configuration must use the relative guard wire value")
		}
		verifyProtectedSourceAliases(t, ctx, controlPath, workloadControlPath, maintenance)
	}
	if repeat, err := ProvisionSourceMaintenanceConfig(controlPath, domain, readerURL.String()); err != nil || repeat != maintenance {
		t.Fatalf("exact protected source guard provisioning replay: %v", err)
	}
	gate, err := store.NewBootstrapDeploymentMembershipAdmissionGate(store.DeploymentMembershipIdentity{InstanceID: "compose-center", DeploymentID: state.DeploymentID, ProjectID: recordplatform.ProjectIDDefault, InstanceKind: "api", Capability: "records.runtime"})
	if err != nil {
		t.Fatal(err)
	}
	passwords := platformmigrate.ComposeRolePasswords{Runtime: config.Passwords.Runtime, PlatformAdmin: config.Passwords.PlatformAdmin, DeletionWorker: config.Passwords.DeletionWorker, Migrator: config.Passwords.Migrator, Authority: state.DatabasePassword()}
	enrollment := sourceenrollment.Config{DeploymentID: string(state.DeploymentID), Witness: domain, Roles: config.Roles, AuthorityRole: config.AuthorityRole, Passwords: passwords, Producer: platformmigrate.SourceRoleCredential{Principal: roles.Producer, Password: witnessPassword}}
	if protected {
		verifyProtectedSourceV1Handoff(t, ctx, app, witness, provisioner, gate, enrollment, controlPath, maintenance, state, config, authorityPool, openApp)
	} else {
		if err := WithSourceMaintenance(ctx, app, controlPath, true, func(observed *SourceMaintenanceConfig) error {
			if observed == nil || *observed != maintenance {
				return errors.New("protected enrollment configuration mismatch")
			}
			_, err := sourceenrollment.Enroll(ctx, app, witness, provisioner, gate, enrollment)
			return err
		}); err != nil {
			t.Fatalf("enroll quiescent isolated APP under exclusive guard: %v", err)
		}
		// The plain PostgreSQL runner retains its SQL-only launch seam.
		registry, err := readComposeBirthLaunchRegistry(ctx, app)
		if err != nil || registry == nil || !registry.opened {
			t.Fatalf("read pre-enrollment fixture launch: %v", err)
		}
		center, err := recordbirth.DecodeLaunchBinding(registry.centerBytes)
		if err != nil {
			t.Fatal(err)
		}
		processor, err := recordbirth.DecodeLaunchBinding(registry.processorBytes)
		if err != nil {
			t.Fatal(err)
		}
		source, err := readSourceAdmission(ctx, app)
		if err != nil || source == nil || source.Generation <= 0 {
			t.Fatalf("read enrolled fixture source: %v", err)
		}
		center.SourceGeneration, center.Witness = uint64(source.Generation), source.Witness
		processor.SourceGeneration, processor.Witness = uint64(source.Generation), source.Witness
		pair, err := encodeComposeBirthLaunchPair(center, processor)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := app.Exec(ctx, `select record_platform_internal.record_birth_launch_close($1::bigint)`, registry.revision); err != nil {
			t.Fatal(err)
		}
		var revision int64
		if err := app.QueryRow(ctx, `select record_platform_internal.record_birth_launch_stage($1::bytea,$2::bytea,$3::name,$4::name,$5::bigint)`, pair.centerBytes, pair.processorBytes, config.Roles.CenterRuntime, config.Roles.DeletionWorker, registry.revision).Scan(&revision); err != nil || revision != registry.revision+1 {
			t.Fatalf("stage enrolled fixture launch: %v", err)
		}
		if _, err := app.Exec(ctx, `select record_platform_internal.record_birth_launch_open($1::bigint)`, revision); err != nil {
			t.Fatal(err)
		}
	}
	if err := WithSourceMaintenance(ctx, app, workloadControlPath, false, func(observed *SourceMaintenanceConfig) error {
		return VerifySourceMaintenanceCredentials(ctx, app, observed, config.Roles, config.AuthorityRole, passwords)
	}); err != nil {
		t.Fatalf("verify enrolled current credentials: %v", err)
	}
	if err := initialize(config); err != nil {
		t.Fatalf("enrolled exact initialization: %v", err)
	}
	guardedHeartbeat := func() error {
		return WithSourceMaintenanceAuthority(ctx, authorityPool, workloadControlPath, func(_ *SourceMaintenanceConfig) error {
			return heartbeatComposeAuthority(ctx, authorityPool, state)
		})
	}
	if err := guardedHeartbeat(); err != nil {
		t.Fatalf("enrolled guarded signed heartbeat: %v", err)
	}

	// A rejected operation must not mutate the password verifiers, durable
	// deployment ID publication, or the signed membership lease.
	assertDeniedWithoutEffects := func(name string, operation func() error) {
		t.Helper()
		beforeHashes := readComposeIntegrationPasswordHashes(t, ctx, appAdmin, config)
		beforeMembership := readComposeIntegrationMembership(t, ctx, app)
		beforeID, err := os.ReadFile(config.CenterDeploymentIDPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := operation(); err == nil {
			t.Fatalf("%s unexpectedly succeeded", name)
		}
		if !reflect.DeepEqual(beforeHashes, readComposeIntegrationPasswordHashes(t, ctx, appAdmin, config)) {
			t.Fatalf("%s changed APP role password verifiers", name)
		}
		if after := readComposeIntegrationMembership(t, ctx, app); !reflect.DeepEqual(beforeMembership, after) {
			t.Fatalf("%s changed signed membership", name)
		}
		afterID, err := os.ReadFile(config.CenterDeploymentIDPath)
		if err != nil || string(afterID) != string(beforeID) {
			t.Fatalf("%s changed deployment ID publication: %v", name, err)
		}
	}
	rejectedInitialization := func(c ComposeInitConfig) error {
		err := initialize(c)
		if !errors.Is(err, ErrComposeInitMaintenance) {
			t.Fatalf("initialization error = %v, want maintenance rejection", err)
		}
		return err
	}
	for _, stale := range []struct {
		name   string
		mutate func(*ComposeInitConfig)
	}{
		{"runtime", func(c *ComposeInitConfig) { c.Passwords.Runtime += "-stale" }},
		{"admin", func(c *ComposeInitConfig) { c.Passwords.PlatformAdmin += "-stale" }},
		{"worker", func(c *ComposeInitConfig) { c.Passwords.DeletionWorker += "-stale" }},
		{"migrator", func(c *ComposeInitConfig) { c.Passwords.Migrator += "-stale" }},
	} {
		changed := config
		stale.mutate(&changed)
		assertDeniedWithoutEffects("stale "+stale.name+" environment initialization", func() error { return rejectedInitialization(changed) })
	}
	for _, stale := range []struct {
		name   string
		mutate func(*platformmigrate.ComposeRolePasswords)
	}{
		{"runtime", func(p *platformmigrate.ComposeRolePasswords) { p.Runtime += "-stale" }},
		{"admin", func(p *platformmigrate.ComposeRolePasswords) { p.PlatformAdmin += "-stale" }},
		{"worker", func(p *platformmigrate.ComposeRolePasswords) { p.DeletionWorker += "-stale" }},
		{"migrator", func(p *platformmigrate.ComposeRolePasswords) { p.Migrator += "-stale" }},
		{"authority", func(p *platformmigrate.ComposeRolePasswords) { p.Authority += "-stale" }},
	} {
		changed := passwords
		stale.mutate(&changed)
		assertDeniedWithoutEffects("stale "+stale.name+" credential verification", func() error {
			return WithSourceMaintenance(ctx, app, workloadControlPath, false, func(observed *SourceMaintenanceConfig) error {
				return VerifySourceMaintenanceCredentials(ctx, app, observed, config.Roles, config.AuthorityRole, changed)
			})
		})
	}

	missingPath := controlPath + ".saved"
	if err := os.Rename(controlPath, missingPath); err != nil {
		t.Fatal(err)
	}
	assertDeniedWithoutEffects("missing configuration initialization", func() error { return rejectedInitialization(config) })
	assertDeniedWithoutEffects("missing configuration heartbeat", guardedHeartbeat)
	if err := os.Rename(missingPath, controlPath); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(maintenance.GuardDirectory, maintenanceGuardFilename)
	savedLock := lock + ".saved"
	if err := os.Rename(lock, savedLock); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, maintenance.GuardIdentity.Nonce[:], 0o600); err != nil {
		t.Fatal(err)
	}
	assertDeniedWithoutEffects("replaced guard initialization", func() error { return rejectedInitialization(config) })
	assertDeniedWithoutEffects("replaced guard heartbeat", guardedHeartbeat)
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(savedLock, lock); err != nil {
		t.Fatal(err)
	}
	if err := guardedHeartbeat(); err != nil {
		t.Fatalf("heartbeat after exact guard restoration: %v", err)
	}

	if _, err := app.Exec(ctx, `update public.source_authority_admission set mode='closed' where singleton`); err != nil {
		t.Fatal(err)
	}
	assertDeniedWithoutEffects("closed APP initialization", func() error { return rejectedInitialization(config) })
	assertDeniedWithoutEffects("closed APP guarded heartbeat", guardedHeartbeat)
	// Exercise the SQL effect-time guard through the real signed heartbeat,
	// independently of the outer W2/guard check.
	assertDeniedWithoutEffects("closed APP direct signed heartbeat", func() error { return heartbeatComposeAuthority(ctx, authorityPool, state) })
	if _, err := app.Exec(ctx, `update public.source_authority_admission set mode='active' where singleton`); err != nil {
		t.Fatal(err)
	}

	createRole(recoveryRole, true)
	const recoveryID = "maintenance-test-recovery"
	if err := provisioner.BindPrincipal(ctx, recoveryRole, "recovery", 2, recoveryID); err != nil {
		t.Fatalf("bind recovery principal through provisioner: %v", err)
	}
	var endpointDigest [32]byte
	endpointDigest[0] = 1
	if err := WithSourceMaintenance(ctx, app, controlPath, true, func(_ *SourceMaintenanceConfig) error {
		_, err := provisioner.BeginRecovery(ctx, recoveryID, endpointDigest, recoveryRole)
		return err
	}); err != nil {
		t.Fatalf("enter W2 recovering under exclusive guard: %v", err)
	}
	assertDeniedWithoutEffects("recovering W2 initialization", func() error { return rejectedInitialization(config) })
	assertDeniedWithoutEffects("recovering W2 heartbeat", guardedHeartbeat)
	if _, err := producer.Snapshot(ctx); err == nil {
		t.Fatal("old producer remained admitted after W2 generation change")
	}
}

// The source fixture is already quiescent: no Center or processor is running.
// Keep the source guard exclusive from closure through enrollment, replacement,
// protected readback and opening. This is fixture verification, not a cutover.
func verifyProtectedSourceV1Handoff(t *testing.T, ctx context.Context, app, witness *pgxpool.Pool, provisioner *sourceretirement.Authority, gate sourceenrollment.AdmissionGate, enrollment sourceenrollment.Config, controlPath string, maintenance SourceMaintenanceConfig, state recordauthority.VerifiedComposeState, config ComposeInitConfig, authorityPool *pgxpool.Pool, openApp func(context.Context, composePostgresEndpoint) (*pgxpool.Pool, error)) {
	t.Helper()
	directory := filepath.Dir(config.CenterDeploymentIDPath)
	if err := WithSourceMaintenance(ctx, app, controlPath, true, func(observed *SourceMaintenanceConfig) error {
		if observed == nil || *observed != maintenance {
			return errors.New("protected enrollment configuration mismatch")
		}
		predecessor, err := inspectPublishedComposeBirthLaunch(ctx, app, state, nil, directory, true, normalComposeExecutablePaths())
		if err != nil || predecessor.center.SourceGeneration != 0 || predecessor.center.BirthInstalled {
			t.Fatalf("inspect protected ordinary predecessor: %v", err)
		}
		stale, err := openApp(ctx, composePostgresEndpoint{Database: config.DatabaseName, Role: config.Roles.CenterRuntime, Password: config.Passwords.Runtime, LaunchDigest: predecessor.centerDigest})
		if err != nil {
			t.Fatalf("open direct predecessor runtime: %v", err)
		}
		defer stale.Close()
		var session, current string
		if err := stale.QueryRow(ctx, `select session_user,current_user`).Scan(&session, &current); err != nil || session != config.Roles.CenterRuntime || current != session {
			t.Fatalf("predecessor did not authenticate as direct restricted runtime: %v", err)
		}
		if err := probeComposeRuntimeLaunch(ctx, stale, predecessor.center, nil); err != nil {
			t.Fatalf("predecessor runtime admission before closure: %v", err)
		}
		var generation int64
		if err := stale.QueryRow(ctx, `select public.source_application_admit()`).Scan(&generation); err != nil || generation != 0 {
			t.Fatalf("admit ordinary predecessor with generation zero: %v", err)
		}
		assertPredecessorDenied := func(phase string) {
			t.Helper()
			err := stale.QueryRow(ctx, `select public.source_application_admit()`).Scan(&generation)
			var postgresError *pgconn.PgError
			if !errors.As(err, &postgresError) || postgresError.Code != "42501" {
				t.Fatalf("expected PostgreSQL to deny the predecessor %s with SQLSTATE 42501: %v", phase, err)
			}
		}
		if _, err := app.Exec(ctx, `select record_platform_internal.record_birth_launch_close($1::bigint)`, predecessor.revision); err != nil {
			t.Fatalf("close predecessor revision: %v", err)
		}
		assertPredecessorDenied("after closure")
		if _, err := sourceenrollment.Enroll(ctx, app, witness, provisioner, gate, enrollment); err != nil {
			t.Fatalf("enroll isolated source under exclusive guard: %v", err)
		}
		target, err := expectedComposeBirthLaunch(ctx, app, state, observed, normalComposeExecutablePaths())
		if err != nil || target.center.SourceGeneration != 1 || target.center.Witness != maintenance.Witness || target.center.BirthInstalled {
			t.Fatalf("construct source target from real executables and enrollment: %v", err)
		}
		if err := app.QueryRow(ctx, `select record_platform_internal.record_birth_launch_stage($1::bytea,$2::bytea,$3::name,$4::name,$5::bigint)`, target.centerBytes, target.processorBytes, config.Roles.CenterRuntime, config.Roles.DeletionWorker, predecessor.revision).Scan(&target.revision); err != nil || target.revision != predecessor.revision+1 {
			t.Fatalf("stage source target with predecessor CAS: %v", err)
		}
		centerPath := filepath.Join(directory, composeCenterBirthLaunchFile)
		processorPath := filepath.Join(directory, composeProcessorBirthLaunchFile)
		before, err := os.Stat(centerPath)
		if err != nil {
			t.Fatal(err)
		}
		saved := processorPath + ".saved"
		if err := os.Rename(processorPath, saved); err != nil {
			t.Fatal(err)
		}
		if err := replaceOrdinaryComposeBirthLaunchPair(directory, predecessor, target); err == nil {
			t.Fatal("replacement accepted a missing protected member")
		}
		after, err := os.Stat(centerPath)
		if err != nil || !os.SameFile(before, after) {
			t.Fatal("rejected incomplete pair changed the predecessor center file")
		}
		registry, err := readComposeBirthLaunchRegistry(ctx, app)
		if err != nil || registry == nil || registry.opened || registry.revision != target.revision || !bytes.Equal(registry.centerBytes, target.centerBytes) || !bytes.Equal(registry.processorBytes, target.processorBytes) {
			t.Fatalf("missing member changed staged closed registration: %v", err)
		}
		if err := os.Rename(saved, processorPath); err != nil {
			t.Fatal(err)
		}
		if err := replaceOrdinaryComposeBirthLaunchPair(directory, predecessor, target); err != nil {
			t.Fatalf("replace exact protected pair: %v", err)
		}
		verifyClosedTarget := func() {
			t.Helper()
			verified, err := inspectPublishedComposeBirthLaunch(ctx, app, state, observed, directory, false, normalComposeExecutablePaths())
			if err != nil || verified.revision != target.revision || !bytes.Equal(verified.centerBytes, target.centerBytes) || !bytes.Equal(verified.processorBytes, target.processorBytes) {
				t.Fatalf("protected target readback against closed staged registration: %v", err)
			}
		}
		verifyClosedTarget()
		if err := os.Rename(processorPath, saved); err != nil {
			t.Fatal(err)
		}
		if _, err := inspectPublishedComposeBirthLaunch(ctx, app, state, observed, directory, false, normalComposeExecutablePaths()); err == nil {
			t.Fatal("target readback accepted a missing processor launch file")
		}
		if err := os.Rename(saved, processorPath); err != nil {
			t.Fatal(err)
		}
		centerInfo, err := os.Stat(centerPath)
		if err != nil {
			t.Fatal(err)
		}
		processorInfo, err := os.Stat(processorPath)
		if err != nil {
			t.Fatal(err)
		}
		var replay int64
		if err := app.QueryRow(ctx, `select record_platform_internal.record_birth_launch_stage($1::bytea,$2::bytea,$3::name,$4::name,$5::bigint)`, target.centerBytes, target.processorBytes, config.Roles.CenterRuntime, config.Roles.DeletionWorker, predecessor.revision).Scan(&replay); err != nil || replay != target.revision {
			t.Fatalf("exact target stage replay changed revision: %v", err)
		}
		if err := replaceOrdinaryComposeBirthLaunchPair(directory, predecessor, target); err != nil {
			t.Fatalf("exact target file replay: %v", err)
		}
		centerAfter, centerErr := os.Stat(centerPath)
		processorAfter, processorErr := os.Stat(processorPath)
		if centerErr != nil || processorErr != nil || !os.SameFile(centerInfo, centerAfter) || !os.SameFile(processorInfo, processorAfter) {
			t.Fatal("exact target replay replaced a protected file")
		}
		verifyClosedTarget()
		if _, err := app.Exec(ctx, `select record_platform_internal.record_birth_launch_open($1::bigint)`, target.revision); err != nil {
			t.Fatalf("open verified target revision: %v", err)
		}
		assertPredecessorDenied("after opening the source target")
		runtime, err := openApp(ctx, composePostgresEndpoint{Database: config.DatabaseName, Role: config.Roles.CenterRuntime, Password: config.Passwords.Runtime, LaunchDigest: target.centerDigest})
		if err != nil {
			t.Fatalf("open direct target runtime: %v", err)
		}
		defer runtime.Close()
		if err := runtime.QueryRow(ctx, `select session_user,current_user`).Scan(&session, &current); err != nil || session != config.Roles.CenterRuntime || current != session {
			t.Fatalf("target did not authenticate as direct restricted runtime: %v", err)
		}
		if err := migrate.AdmitAppACLCurrentRuntime(ctx, runtime); err != nil {
			t.Fatalf("admit restricted target runtime: %v", err)
		}
		if err := probeComposeRuntimeLaunch(ctx, runtime, target.center, observed); err != nil {
			t.Fatalf("admit exact source target: %v", err)
		}
		if _, err := inspectPublishedComposeBirthLaunch(ctx, authorityPool, state, observed, directory, true, normalComposeExecutablePaths()); err != nil {
			t.Fatalf("restricted authority readback of opened target: %v", err)
		}
		if err := heartbeatComposeAuthority(ctx, authorityPool, state); err != nil {
			t.Fatalf("signed V1 heartbeat after target readback: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatalf("protected source handoff under exclusive guard: %v", err)
	}
}

// Exercise both mount views against the real prepared directory and lock file.
func verifyProtectedSourceAliases(t *testing.T, ctx context.Context, hostPath, workloadPath string, hostConfig SourceMaintenanceConfig) {
	t.Helper()
	workloadConfig, err := LoadSourceMaintenanceConfig(workloadPath)
	if err != nil {
		t.Fatalf("load source configuration through workload mount: %v", err)
	}
	expected := hostConfig
	expected.GuardDirectory = filepath.Join(filepath.Dir(workloadPath), "guard")
	if workloadConfig != expected {
		t.Fatal("source configuration or guard identity differs across mount views")
	}
	for _, paths := range [][2]string{
		{filepath.Dir(hostPath), filepath.Dir(workloadPath)},
		{hostPath, workloadPath},
		{hostConfig.GuardDirectory, workloadConfig.GuardDirectory},
		{filepath.Join(hostConfig.GuardDirectory, maintenanceGuardFilename), filepath.Join(workloadConfig.GuardDirectory, maintenanceGuardFilename)},
	} {
		hostInfo, hostErr := os.Stat(paths[0])
		workloadInfo, workloadErr := os.Stat(paths[1])
		if hostErr != nil || workloadErr != nil || !os.SameFile(hostInfo, workloadInfo) {
			t.Fatalf("source mount views do not share the same file: host=%v workload=%v", hostErr, workloadErr)
		}
	}
	resolver, err := fenceReadMountResolver()
	if err != nil {
		t.Fatalf("read the fixture mount inventory: %v", err)
	}
	for _, test := range []struct {
		left, right string
		want        bool
	}{
		{filepath.Dir(hostPath), filepath.Dir(workloadPath), true},
		{hostConfig.GuardDirectory, filepath.Dir(workloadPath), true},
		{filepath.Join(filepath.Dir(filepath.Dir(workloadPath)), "backup"), hostConfig.GuardDirectory, false},
	} {
		got, err := resolver.overlap(test.left, test.right)
		if err != nil || got != test.want {
			t.Fatalf("physical mount overlap between %s and %s = %t, want %t: %v", test.left, test.right, got, test.want, err)
		}
	}
	hostLock, err := os.Open(filepath.Join(hostConfig.GuardDirectory, maintenanceGuardFilename))
	if err != nil {
		t.Fatal(err)
	}
	defer hostLock.Close()
	workloadLock, err := os.Open(filepath.Join(workloadConfig.GuardDirectory, maintenanceGuardFilename))
	if err != nil {
		t.Fatal(err)
	}
	defer workloadLock.Close()
	assertFlock := func(file *os.File, operation int, blocked bool) {
		t.Helper()
		err := unix.Flock(int(file.Fd()), operation|unix.LOCK_NB)
		if blocked {
			if !errors.Is(err, unix.EWOULDBLOCK) {
				if err == nil {
					_ = unix.Flock(int(file.Fd()), unix.LOCK_UN)
				}
				t.Fatalf("expected lock contention across source mount views: %v", err)
			}
			return
		}
		if err != nil {
			t.Fatalf("acquire lock across source mount views: %v", err)
		}
		if err := unix.Flock(int(file.Fd()), unix.LOCK_UN); err != nil {
			t.Fatalf("release lock across source mount views: %v", err)
		}
	}
	if err := WithMaintenanceGuard(ctx, hostConfig.GuardDirectory, hostConfig.GuardIdentity, true, func() error {
		assertFlock(workloadLock, unix.LOCK_SH, true)
		assertFlock(workloadLock, unix.LOCK_EX, true)
		return nil
	}); err != nil {
		t.Fatalf("acquire exclusive host-view guard: %v", err)
	}
	assertFlock(workloadLock, unix.LOCK_EX, false)
	if err := WithMaintenanceGuard(ctx, workloadConfig.GuardDirectory, workloadConfig.GuardIdentity, false, func() error {
		assertFlock(hostLock, unix.LOCK_SH, false)
		assertFlock(hostLock, unix.LOCK_EX, true)
		return nil
	}); err != nil {
		t.Fatalf("acquire shared workload-view guard: %v", err)
	}
	assertFlock(hostLock, unix.LOCK_EX, false)
}

//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/recordauthority"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/store/migrate"
)

func TestOrdinaryColdConsecutiveUpgrades(t *testing.T) {
	if os.Getenv("HOUFENG_ORDINARY_COLD_E2E") != "1" {
		t.Skip("requires the isolated ordinary cold Docker fixture")
	}
	released := os.Getenv("HOUFENG_ORDINARY_COLD_RELEASE_IMAGE")
	committed := os.Getenv("HOUFENG_ORDINARY_COLD_COMMITTED_IMAGE")
	candidate := os.Getenv("HOUFENG_ORDINARY_COLD_C82_IMAGE")
	if os.Geteuid() != 0 || released == "" || committed == "" || candidate == "" || released == committed || committed == candidate || released == candidate {
		t.Fatal("expected the two released images and a distinct candidate")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	f := newOrdinaryColdFixtureMode(t, ctx, released, committed, "host")
	defer f.proxy.Close()
	f.login(t)
	subject := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "consecutive fixture", "lifecycle_status": "active"}, nil))
	content := "# Consecutive cold upgrade fixture\n" + coldRandom(t, 16) + "\n"
	draft := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/record-drafts", map[string]any{
		"payload": f.payload(coldString(t, subject, "vps_id"), content, []string{}),
	}, nil))
	record := f.requestHTTP(t, 201, "POST", "/api/records", map[string]string{
		"draft_id": coldString(t, draft, "draft_id"), "draft_etag": coldString(t, draft, "etag"),
	}, map[string]string{"Idempotency-Key": "consecutive-cold-fixture"})
	recordID := coldString(t, coldJSON(t, record), "record_id")

	// The first hop is performed by the released v1.28.0 controller. Its
	// exact v3 journal is the compatibility input for the second hop.
	f.coldRunUpgrade(t, ctx, "released-commit")
	f.waitHTTP(t)
	f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	priorRequest, err := ordinaryReadRequestFile(f.request)
	if err != nil {
		t.Fatal(err)
	}
	prior := f.coldIntent(t)
	if prior.Version != 3 || prior.Previous != nil {
		t.Fatal("released controller did not write the v3 journal")
	}
	oldContract, err := ordinaryDecodeTargetContract(prior.Target.ContractWire)
	if err != nil || oldContract.SchemaVersion != 81 || oldContract.SourceIdentitySHA256 != prior.Target.C81Identity {
		t.Fatal("released v1.28.0 intent did not bind its C81 source contract")
	}
	oldMigrations, err := migrate.ParseCanonicalMigrationSetBodyV1(oldContract.CanonicalMigrationSet)
	if err != nil || len(oldMigrations) == 0 || oldMigrations[len(oldMigrations)-1].Filename != "0081_record_deletion_successor.sql" {
		t.Fatal("released target does not contain the exact C81 migration prefix")
	}
	query := func(sql string) string {
		return strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", priorRequest.DatabaseContainerID, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", sql)))
	}
	manifestRows := func() []json.RawMessage {
		var rows []json.RawMessage
		if err := json.Unmarshal([]byte(query(`select coalesce(json_agg(row_to_json(r) order by r.manifest_revision),'[]'::json)::text from public.app_acl_manifest_revisions r`)), &rows); err != nil || len(rows) == 0 {
			t.Fatal("could not capture immutable manifest revisions")
		}
		return rows
	}
	oldManifests := manifestRows()
	oldReceipt := query(`select row_to_json(t)::text from record_platform_internal.compose_membership_transition t`)
	if oldReceipt == "" {
		t.Fatal("released operation did not persist its original SQL receipt")
	}
	oldMigrationDigest := sha256.Sum256(oldContract.CanonicalMigrationSet)
	oldPrivilegeDigest := sha256.Sum256(oldContract.CanonicalPrivilegeSet)
	oldRotationReceipt := recordplatform.ProjectionCASReceiptDigestV1(prior.Target.RotationCommand)
	if query(fmt.Sprintf(`select coalesce((t.activation_command=decode('%x','hex') and t.rotation_command=decode('%x','hex')
		and t.rotation_receipt=decode('%x','hex') and t.manifest_digest=m.manifest_digest
		and t.migration_set_digest=m.sorted_migration_set_digest and m.sorted_migration_set_digest=decode('%x','hex')
		and m.privilege_set_digest=decode('%x','hex'))::text,'false')
		from record_platform_internal.compose_membership_transition t join public.app_acl_manifest_head h on h.singleton
		join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest
		where t.singleton`, prior.Target.ActivationCommand, prior.Target.RotationCommand, oldRotationReceipt, oldMigrationDigest, oldPrivilegeDigest)) != "true" {
		t.Fatal("C81 receipt does not bind the released signed commands and source manifest")
	}
	oldLedger := query(`select coalesce(json_agg(row_to_json(m) order by m.name collate "C"),'[]'::json)::text from public.schema_migrations m`)
	var oldLedgerRows []json.RawMessage
	if json.Unmarshal([]byte(oldLedger), &oldLedgerRows) != nil || len(oldLedgerRows) != len(oldMigrations) {
		t.Fatal("released C81 migration ledger is incomplete")
	}
	authorityRoot := filepath.Join(f.work, "data", "records-authority")
	authority, err := recordauthority.LoadComposeState(authorityRoot)
	if err != nil || authority.MembershipVersion != 2 || authority.MembershipRotation == nil || recordauthority.VerifyActivationReceipt(authorityRoot, authority) != nil || recordauthority.VerifyMembershipRotationReceipt(authorityRoot, authority) != nil {
		t.Fatal("released operation did not retain the authenticated authority chain")
	}
	authorityFiles := map[string][]byte{}
	for _, name := range []string{"authority-key", "database-secret", "activation-ledger.jsonl", "activation-receipt.json", "membership-successor.json", "membership-rotation-receipt.json"} {
		path := filepath.Join(authorityRoot, "private", name)
		authorityFiles[path] = coldSuccessorRead(t, path)
	}
	oldMembership := query(`select coalesce(json_agg(json_build_array(instance_id,deployment_id,project_id,instance_kind,capability,deployment_epoch,fence_contract_version,load_balancer_admitted,queue_admitted) order by instance_id),'[]'::json)::text from public.deployment_membership`)
	if f.coldRotationFacts(t) != "2|0" {
		t.Fatal("released operation did not retain the V2 membership projection")
	}
	// Model a clean ordinary startup guard against the actual released C81
	// database. The live operation guard must remain committed to its first hop.
	cleanWork := filepath.Join(f.work, "clean-init-fixture")
	if err := os.Mkdir(cleanWork, 0o750); err != nil || os.Chown(cleanWork, 0, 10001) != nil || os.Chmod(cleanWork, 0o750) != nil {
		t.Fatal("cannot prepare separate clean initializer guard")
	}
	if err := ordinaryWithControllerLock(ctx, cleanWork, func() error { return ordinaryBootstrapGuard(cleanWork) }); err != nil {
		t.Fatalf("provision clean initializer guard: %v", err)
	}
	cleanGuard := filepath.Join(cleanWork, "maintenance", "ordinary")
	if state, err := ordinaryObserveDisposition(cleanGuard); err != nil || state.State != "CLEAN" {
		t.Fatal("initializer fixture guard is not clean")
	}
	password := func(path string) string { return string(coldSuccessorRead(t, path)) }
	initConfig, err := NewComposeInitConfig(ComposeInitPasswords{
		Bootstrap: password(priorRequest.Secrets.Bootstrap), Runtime: password(priorRequest.Secrets.Runtime),
		PlatformAdmin: password(priorRequest.Secrets.PlatformAdmin), DeletionWorker: password(priorRequest.Secrets.DeletionWorker),
		Migrator: password(priorRequest.Secrets.Migrator),
	})
	if err != nil {
		t.Fatal(err)
	}
	initConfig.AuthorityStateRoot = authorityRoot
	initConfig.CenterDeploymentIDPath = filepath.Join(f.work, "data", "center-config", "deployment-id")
	address := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", priorRequest.DatabaseContainerID)))
	if net.ParseIP(address) == nil {
		t.Fatal("cannot locate the released database on its fixture network")
	}
	observer, _, err := ordinaryOpenControlObserver(ctx, address, password(priorRequest.Secrets.Bootstrap), priorRequest.OperationID)
	if err != nil {
		t.Fatal("cannot observe the released C81 predecessor")
	}
	defer ordinaryCloseControlObserver(observer)
	_, predecessor, err := ordinaryCapturePredecessorAuthority(authorityRoot)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := ordinaryObservePredecessorCatalog(ctx, observer)
	if err != nil || catalog.class != ordinaryPredecessorC81Exact {
		t.Fatal("expected the released C81 catalog")
	}
	predecessor.CatalogClass = catalog.class
	predecessor.CatalogManifestSHA256 = hex.EncodeToString(catalog.head[:])
	if err := ordinaryCaptureLaunchPredecessor(ctx, observer, f.work, &predecessor); err != nil {
		t.Fatal(err)
	}
	verifyPredecessor := func(fenced bool) error {
		return ordinaryVerifyC81Predecessor(ctx, observer, f.work, predecessor, prior.Target.ActivationCommand, prior.Target.RotationCommand, fenced)
	}
	if err := verifyPredecessor(false); err != nil {
		t.Fatalf("rejecting the released C81 membership: %v", err)
	}
	query(`update public.deployment_membership set queue_admitted=false where instance_id='compose-processor'`)
	preflightErr, fencedErr := verifyPredecessor(false), verifyPredecessor(true)
	query(`update public.deployment_membership set queue_admitted=true where instance_id='compose-processor'`)
	if preflightErr == nil || fencedErr == nil {
		t.Fatal("mixed predecessor membership was accepted")
	}
	query(`alter table record_platform_internal.compose_membership_transition disable trigger compose_membership_transition_immutable;
		update record_platform_internal.compose_membership_transition set rotation_receipt=decode(repeat('00',32),'hex');
		alter table record_platform_internal.compose_membership_transition enable trigger compose_membership_transition_immutable`)
	preflightErr, fencedErr = verifyPredecessor(false), verifyPredecessor(true)
	query(fmt.Sprintf(`alter table record_platform_internal.compose_membership_transition disable trigger compose_membership_transition_immutable;
		update record_platform_internal.compose_membership_transition set rotation_receipt=decode('%x','hex');
		alter table record_platform_internal.compose_membership_transition enable trigger compose_membership_transition_immutable`, oldRotationReceipt))
	if preflightErr == nil || fencedErr == nil {
		t.Fatal("incorrect predecessor receipt was accepted")
	}
	query(`update record_platform_internal.record_birth_launch_state set opened=false where singleton;
		update public.deployment_membership set heartbeat_expires_at=statement_timestamp()-interval '1 microsecond' where instance_id in ('compose-center','compose-processor')`)
	preflightErr, fencedErr = verifyPredecessor(false), verifyPredecessor(true)
	query(`update public.deployment_membership set heartbeat_expires_at=transaction_timestamp()+interval '60 seconds' where instance_id in ('compose-center','compose-processor');
		update record_platform_internal.record_birth_launch_state set opened=true where singleton`)
	if preflightErr == nil || fencedErr != nil {
		t.Fatalf("closed predecessor with expired lease: preflight=%v fenced=%v", preflightErr, fencedErr)
	}
	if err := observer.Close(ctx); err != nil {
		t.Fatal(err)
	}
	open := func(ctx context.Context, endpoint composePostgresEndpoint) (*pgxpool.Pool, error) {
		connection := &url.URL{Scheme: "postgres", User: url.UserPassword(endpoint.Role, endpoint.Password), Host: net.JoinHostPort(address, strconv.Itoa(int(endpoint.Port))), Path: "/" + endpoint.Database, RawQuery: "sslmode=disable"}
		return pgxpool.New(ctx, connection.String())
	}
	deps := defaultComposeInitDependencies(open)
	deps.withMaintenance = func(ctx context.Context, pool *pgxpool.Pool, fn func(*SourceMaintenanceConfig) error) error {
		return withComposeManagementGuard(ctx, pool, filepath.Join(cleanWork, "source-authority.json"), cleanGuard, fn)
	}
	if err := initializeComposeWithDependencies(ctx, initConfig, deps); !errors.Is(err, ErrComposeColdUpgradeRequired) {
		t.Fatalf("normal initialization of active C81 V2 = %v, want cold upgrade required", err)
	}
	if state, err := ordinaryObserveDisposition(cleanGuard); err != nil || state.State != "CLEAN" || query(`select row_to_json(t)::text from record_platform_internal.compose_membership_transition t`) != oldReceipt || query(`select coalesce(json_agg(row_to_json(m) order by m.name collate "C"),'[]'::json)::text from public.schema_migrations m`) != oldLedger || query(`select coalesce(json_agg(json_build_array(instance_id,deployment_id,project_id,instance_kind,capability,deployment_epoch,fence_contract_version,load_balancer_admitted,queue_admitted) order by instance_id),'[]'::json)::text from public.deployment_membership`) != oldMembership {
		t.Fatal("rejected normal initialization changed the C81 database or guard")
	}
	if rows := manifestRows(); len(rows) != len(oldManifests) {
		t.Fatal("rejected normal initialization changed the C81 manifest history")
	} else {
		for i := range rows {
			if !bytes.Equal(rows[i], oldManifests[i]) {
				t.Fatal("rejected normal initialization rewrote a C81 manifest")
			}
		}
	}
	for path, expected := range authorityFiles {
		if !bytes.Equal(coldSuccessorRead(t, path), expected) {
			t.Fatal("rejected normal initialization changed authority state")
		}
	}
	priorDir := filepath.Join(f.work, "maintenance", "ordinary-operations", f.operation)
	guardRoot := filepath.Join(f.work, "maintenance", "ordinary")
	witness := map[string][]byte{}
	for _, path := range []string{filepath.Join(priorDir, "intent.json"), filepath.Join(priorDir, "ready.json"), filepath.Join(priorDir, "restoring.json"), filepath.Join(priorDir, "compose-override.yaml")} {
		witness[path] = coldSuccessorRead(t, path)
	}
	priorState, err := ordinaryObserveDisposition(guardRoot)
	if err != nil || priorState.State != "COMMITTED_READY_FOR_RESTART" || priorState.OperationID != priorRequest.OperationID || priorState.IntentSHA256 != ordinaryDigestHex(witness[filepath.Join(priorDir, "intent.json")]) {
		t.Fatal("first upgrade did not bind the released operation")
	}

	// The predecessor program and database have restarted and the operator
	// has updated the version in .env. Historical recipe/PIDs cannot stand in
	// for current live verification.
	processes, err := ordinaryVerifySelectedProcesses(ctx, prior)
	if err != nil {
		t.Fatal("cannot identify the released target for restart")
	}
	coldCommand(t, ctx, "/usr/bin/docker", "restart", priorRequest.DatabaseContainerID)
	for i := len(processes) - 1; i >= 0; i-- {
		coldCommand(t, ctx, "/usr/bin/docker", "restart", processes[i].ContainerID)
	}
	f.waitHTTP(t)
	deadline := time.Now().Add(time.Minute)
	for {
		if _, err := ordinaryVerifySelectedProcesses(ctx, prior); err == nil {
			break
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			t.Fatal("released target did not become healthy after restart")
		}
		time.Sleep(time.Second)
	}
	envPath := filepath.Join(f.work, ".env")
	newEnv := bytes.Replace(coldSuccessorRead(t, envPath), []byte("HOUFENG_IMAGE="+released+"\n"), []byte("HOUFENG_IMAGE="+candidate+"\n"), 1)
	if !bytes.Contains(newEnv, []byte("HOUFENG_IMAGE="+candidate+"\n")) {
		t.Fatal("could not update target image in the fixture environment")
	}
	coldWrite(t, envPath, newEnv, 0o600)
	for _, recipe := range []string{"compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		coldCopy(t, "/root/fixture-input/v131-"+recipe, filepath.Join(f.work, recipe), 0o644)
	}

	f.previousOperation, f.operation = f.operation, "next"+coldRandom(t, 8)
	f.targetImage = candidate
	f.admin = filepath.Join(f.work, "successor-admin")
	adminDigest := f.extractImageBinary(t, candidate, "houfeng-record-platform-admin", f.admin)
	if adminDigest == f.targetAdminHash {
		t.Fatal("released and candidate admin executables must differ")
	}
	f.targetAdminHash = adminDigest
	f.targetCenterHash = f.extractImageBinary(t, candidate, "houfeng-center", filepath.Join(f.work, "successor-center"))
	newContract, err := ordinaryDecodeTargetContract(f.probeContract(t, f.admin))
	if err != nil || newContract.SchemaVersion != 82 || newContract.SourceIdentitySHA256 == oldContract.SourceIdentitySHA256 {
		t.Fatal("C82 target must have a distinct source identity from the released C81 target")
	}
	newMigrations, err := migrate.ParseCanonicalMigrationSetBodyV1(newContract.CanonicalMigrationSet)
	if err != nil || len(newMigrations) != len(oldMigrations)+1 || newMigrations[len(oldMigrations)].Filename != "0082_agent_online_upgrade.sql" {
		t.Fatal("C82 target did not append exactly migration 0082")
	}
	for i := range oldMigrations {
		if newMigrations[i] != oldMigrations[i] {
			t.Fatal("C82 target changed the released migration prefix")
		}
	}
	f.targetProcessorHash = f.extractImageBinary(t, candidate, "houfeng-content-processor", filepath.Join(f.work, "successor-processor"))
	next := priorRequest
	next.OperationID, next.TargetImageID = f.operation, candidate
	f.request = filepath.Join(filepath.Dir(f.request), "successor-request.json")
	writeRequest := func(request ordinaryUpgradeRequest) {
		body, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		coldWrite(t, f.request, append(body, '\n'), 0o600)
	}
	refuse := func(phase string, expected ordinaryDisposition) {
		before := f.coldStackSnapshot(t)
		cmd := exec.CommandContext(ctx, f.admin, "deploy-ordinary-upgrade", "--request-file", f.request)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
		output, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(output), phase+":") {
			t.Fatalf("expected %s refusal, got %s (%v)", phase, output, err)
		}
		after, err := ordinaryObserveDisposition(guardRoot)
		if err != nil || after != expected || f.coldStackSnapshot(t) != before {
			t.Fatal("refused upgrade changed the disposition or running stack")
		}
	}
	wrongStorage := next
	wrongStorage.OperationID = "storage" + coldRandom(t, 8)
	wrongStorageEnv := append(bytes.Clone(newEnv), []byte(
		"HOUFENG_ATTACHMENT_BLOB_BACKEND=s3\n"+
			"HOUFENG_ATTACHMENT_S3_ENDPOINT=wrong-attachment-storage.invalid:9000\n"+
			"HOUFENG_ATTACHMENT_S3_BUCKET=other-attachments\n"+
			"HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE=/run/houfeng/optional-secrets/s3/access-key\n"+
			"HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE=/run/houfeng/optional-secrets/s3/secret-key\n")...)
	coldWrite(t, envPath, wrongStorageEnv, 0o600)
	writeRequest(wrongStorage)
	refuse("predecessor-storage", priorState)
	if coldExists(filepath.Join(f.work, "maintenance", "ordinary-operations", wrongStorage.OperationID, "intent.json")) {
		t.Fatal("attachment storage change published an intent")
	}
	coldWrite(t, envPath, newEnv, 0o600)
	writeRequest(next)
	f.assertSuccessorWaitsForSharedGuard(t, guardRoot, priorState)
	f.coldCutBeforeRetry(t, "successor-active", func() {
		interrupted := f.coldIntent(t)
		if interrupted.Version != 4 || interrupted.Previous == nil ||
			*interrupted.Previous != (ordinaryIntentLink{OperationID: priorState.OperationID, IntentSHA256: priorState.IntentSHA256}) ||
			interrupted.Physical.PostmasterStarted.Equal(prior.Physical.PostmasterStarted) {
			t.Fatal("successor did not capture the released intent and current database start")
		}
		wrong := next
		wrong.TargetImageID = released
		writeRequest(wrong)
		refuse("intent", priorState)
		writeRequest(next)
	})
	f.coldCutBeforeRetry(t, "successor-staged", func() {
		if query(`select row_to_json(t)::text from record_platform_internal.compose_membership_transition t`) != oldReceipt {
			t.Fatal("post-binding interruption rewrote the original SQL receipt")
		}
		if query(`select coalesce((b.original_manifest=t.manifest_digest and b.original_migrations=t.migration_set_digest
			and b.current_manifest=m.manifest_digest and b.current_migrations=m.sorted_migration_set_digest
			and m.previous_manifest_digest=t.manifest_digest and not l.opened and l.manifest_digest=m.manifest_digest)::text,'false')
			from record_platform_internal.compose_membership_c82_binding b
			join record_platform_internal.compose_membership_transition t on t.singleton join public.app_acl_manifest_head h on h.singleton
			join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest
			join record_platform_internal.record_birth_launch_state l on l.singleton where b.singleton`) != "true" {
			t.Fatal("interruption did not observe the committed carry and closed target launch")
		}
	})
	f.coldRunUpgrade(t, ctx, "successor-exact-retry")
	f.waitHTTP(t)
	f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	verifySQL := func() {
		if got := query(`select row_to_json(t)::text from record_platform_internal.compose_membership_transition t`); got != oldReceipt {
			t.Fatal("successor rewrote the original SQL membership receipt")
		}
		rows := manifestRows()
		if len(rows) != len(oldManifests)+1 {
			t.Fatal("successor did not append exactly one manifest revision")
		}
		for i := range oldManifests {
			if !bytes.Equal(rows[i], oldManifests[i]) {
				t.Fatal("successor rewrote a prior manifest revision")
			}
		}
		var ledger []json.RawMessage
		if json.Unmarshal([]byte(query(`select coalesce(json_agg(row_to_json(m) order by m.name collate "C"),'[]'::json)::text from public.schema_migrations m`)), &ledger) != nil || len(ledger) != len(oldLedgerRows)+1 {
			t.Fatal("successor did not append exactly one migration ledger row")
		}
		for i := range oldLedgerRows {
			if !bytes.Equal(ledger[i], oldLedgerRows[i]) {
				t.Fatal("successor rewrote the C81 migration ledger")
			}
		}
		migrationDigest := sha256.Sum256(newContract.CanonicalMigrationSet)
		privilegeDigest := sha256.Sum256(newContract.CanonicalPrivilegeSet)
		if got := query(fmt.Sprintf(`select coalesce((m.sorted_migration_set_digest=decode('%x','hex') and m.privilege_set_digest=decode('%x','hex') and m.canonical_migration_set=(select convert_to('HOUFENG-APP-MIGRATION-SET-V1','UTF8') || string_agg(int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex'),''::bytea order by name collate "C") from public.schema_migrations))::text,'false') from public.app_acl_manifest_head h join public.app_acl_manifest_revisions m using(manifest_revision,manifest_digest) where h.singleton`, migrationDigest, privilegeDigest)); got != "true" {
			t.Fatal("current manifest does not bind the exact C82 source and migration ledger")
		}
		binding := query(`select coalesce((b.original_manifest=t.manifest_digest and b.original_migrations=t.migration_set_digest
			and b.current_manifest=m.manifest_digest and b.current_migrations=m.sorted_migration_set_digest
			and m.previous_manifest_digest=t.manifest_digest and m.manifest_revision=p.manifest_revision+1)::text,'false')
			from record_platform_internal.compose_membership_c82_binding b
			join record_platform_internal.compose_membership_transition t on t.singleton join public.app_acl_manifest_head h on h.singleton
			join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest
			join public.app_acl_manifest_revisions p on p.manifest_digest=t.manifest_digest where b.singleton`)
		if binding != "true" {
			t.Fatal("membership carry does not bind the original receipt to the immediate C82 manifest")
		}
		if query(`select coalesce(json_agg(json_build_array(instance_id,deployment_id,project_id,instance_kind,capability,deployment_epoch,fence_contract_version,load_balancer_admitted,queue_admitted) order by instance_id),'[]'::json)::text from public.deployment_membership`) != oldMembership || f.coldRotationFacts(t) != "2|0" {
			t.Fatal("successor changed the signed V2 membership projection")
		}
	}
	verifySQL()
	carryReceipt := query(`select row_to_json(b)::text from record_platform_internal.compose_membership_c82_binding b`)
	if carryReceipt == "" {
		t.Fatal("successor did not persist its carry binding")
	}
	currentAuthority, err := recordauthority.LoadComposeState(authorityRoot)
	if err != nil || currentAuthority.MembershipVersion != 2 || currentAuthority.MembershipRotation == nil || currentAuthority.ActivationCommand != authority.ActivationCommand || recordauthority.VerifyActivationReceipt(authorityRoot, currentAuthority) != nil || recordauthority.VerifyMembershipRotationReceipt(authorityRoot, currentAuthority) != nil {
		t.Fatal("successor did not preserve the authenticated authority chain")
	}
	for path, expected := range authorityFiles {
		if !bytes.Equal(coldSuccessorRead(t, path), expected) {
			t.Fatal("successor rewrote an authority component")
		}
	}
	got := coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/records/"+recordID, nil, nil))
	current, ok := got["current"].(map[string]any)
	if !ok || coldString(t, current, "body_markdown") != content {
		t.Fatal("record did not survive both upgrades")
	}
	for path, expected := range witness {
		if !bytes.Equal(coldSuccessorRead(t, path), expected) {
			t.Fatal("successor rewrote the preceding operation")
		}
	}
	finalState, err := ordinaryObserveDisposition(guardRoot)
	if err != nil || finalState.State != "COMMITTED_READY_FOR_RESTART" || finalState.OperationID != next.OperationID {
		t.Fatal("successor did not publish its own ready state")
	}
	writeRequest(priorRequest)
	refuse("intent", finalState)
	legacyTarget := priorRequest
	legacyTarget.OperationID = "legacy" + coldRandom(t, 8)
	writeRequest(legacyTarget)
	refuse("image-prepare", finalState)
	if coldExists(filepath.Join(f.work, "maintenance", "ordinary-operations", legacyTarget.OperationID, "intent.json")) {
		t.Fatal("released C81 target published a successor intent")
	}
	writeRequest(next)
	before := f.coldStackSnapshot(t)
	f.coldRunUpgrade(t, ctx, "successor-ready-replay")
	if f.coldStackSnapshot(t) != before {
		t.Fatal("exact replay after the successor started changed the stack")
	}
	verifySQL()
	if query(`select row_to_json(b)::text from record_platform_internal.compose_membership_c82_binding b`) != carryReceipt {
		t.Fatal("exact replay rewrote the C82 carry binding")
	}
	if !t.Run("C82ToC83", func(t *testing.T) {
		f.coldCurrentSuccessor(t, ctx, os.Getenv("HOUFENG_ORDINARY_COLD_C83_IMAGE"), 82, 83, "v1333-", recordID, content)
	}) {
		t.FailNow()
	}
	c84Old, c84Target := os.Getenv("HOUFENG_ORDINARY_C84_OLD_IMAGE"), os.Getenv("HOUFENG_ORDINARY_C84_TARGET_IMAGE")
	if c84Old == "" || c84Target == "" || c84Old == c84Target {
		t.Fatal("two distinct historical C84 images are required")
	}
	if !t.Run("C83ToC84", func(t *testing.T) {
		f.coldCurrentSuccessor(t, ctx, c84Old, 83, 84, "c84-old-", recordID, content)
	}) {
		t.FailNow()
	}
	if !t.Run("C84ToC84", func(t *testing.T) {
		f.coldCurrentSuccessor(t, ctx, c84Target, 84, 84, "c84-target-", recordID, content)
	}) {
		t.FailNow()
	}
}

// Continue from a real READY operation, using the selected target's recipe and contract.
func (f *ordinaryColdFixture) coldCurrentSuccessor(t *testing.T, ctx context.Context, target string, predecessorVersion, targetVersion uint64, recipePrefix, recordID, content string) {
	t.Helper()
	previous := f.coldIntent(t)
	contract, err := ordinaryDecodeTargetContract(previous.Target.ContractWire)
	if err != nil || contract.SchemaVersion != predecessorVersion || target == "" || target == previous.Request.TargetImageID {
		t.Fatal("expected a distinct image and the requested READY predecessor contract")
	}
	t.Logf("READY C%d predecessor image=%s target C%d image=%s", predecessorVersion, previous.Request.TargetImageID, targetVersion, target)
	guard := filepath.Join(f.work, "maintenance", "ordinary")
	priorState, err := ordinaryObserveDisposition(guard)
	if err != nil || priorState.State != "COMMITTED_READY_FOR_RESTART" || priorState.OperationID != previous.Request.OperationID {
		t.Fatal("predecessor is not READY")
	}
	if _, err := ordinaryVerifySelectedProcesses(ctx, previous); err != nil {
		t.Fatalf("predecessor runtime is not healthy: %v", err)
	}
	query := func(sql string) string {
		return strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", previous.Request.DatabaseContainerID, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", sql)))
	}
	const ledgerSQL = `select coalesce(json_agg(row_to_json(m) order by m.name collate "C"),'[]'::json)::text from public.schema_migrations m`
	const manifestsSQL = `select coalesce(json_agg(row_to_json(m) order by m.manifest_revision),'[]'::json)::text from public.app_acl_manifest_revisions m`
	const transitionSQL = `select row_to_json(t)::text from record_platform_internal.compose_membership_transition t`
	const c82SQL = `select row_to_json(b)::text from record_platform_internal.compose_membership_c82_binding b`
	const c83SQL = `select row_to_json(b)::text from record_platform_internal.compose_membership_c83_binding b`
	const c84SQL = `select row_to_json(b)::text from record_platform_internal.compose_membership_c84_binding b`
	oldLedger, oldManifests, receipt, c82 := query(ledgerSQL), query(manifestsSQL), query(transitionSQL), query(c82SQL)
	if receipt == "" || c82 == "" {
		t.Fatal("missing original receipt or C82 carry")
	}
	oldC83 := ""
	if predecessorVersion >= 83 {
		oldC83 = query(c83SQL)
		if oldC83 == "" {
			t.Fatal("missing existing C83 carry")
		}
	}
	oldC84 := ""
	if predecessorVersion >= 84 {
		oldC84 = query(c84SQL)
		if oldC84 == "" {
			t.Fatal("missing existing C84 carry")
		}
	}
	witness := map[string][]byte{}
	previousDir := filepath.Join(f.work, "maintenance", "ordinary-operations", previous.Request.OperationID)
	for _, name := range []string{"intent.json", "ready.json", "restoring.json", "compose-override.yaml"} {
		path := filepath.Join(previousDir, name)
		witness[path] = coldSuccessorRead(t, path)
	}
	authorityRoot := filepath.Join(f.work, "data", "records-authority")
	for _, name := range []string{"authority-key", "database-secret", "activation-ledger.jsonl", "activation-receipt.json", "membership-successor.json", "membership-rotation-receipt.json"} {
		path := filepath.Join(authorityRoot, "private", name)
		witness[path] = coldSuccessorRead(t, path)
	}
	envPath := filepath.Join(f.work, ".env")
	env := coldSuccessorRead(t, envPath)
	updated := bytes.Replace(env, []byte("HOUFENG_IMAGE="+previous.Request.TargetImageID+"\n"), []byte("HOUFENG_IMAGE="+target+"\n"), 1)
	if bytes.Equal(env, updated) {
		t.Fatal("cannot select current successor image")
	}
	coldWrite(t, envPath, updated, 0o600)
	for _, recipe := range []string{"compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		coldCopy(t, "/root/fixture-input/"+recipePrefix+recipe, filepath.Join(f.work, recipe), 0o644)
	}
	f.previousOperation, f.operation = f.operation, "current"+coldRandom(t, 8)
	f.targetImage = target
	f.admin = filepath.Join(f.work, f.operation+"-admin")
	f.targetAdminHash = f.extractImageBinary(t, target, "houfeng-record-platform-admin", f.admin)
	f.targetCenterHash = f.extractImageBinary(t, target, "houfeng-center", filepath.Join(f.work, f.operation+"-center"))
	f.targetProcessorHash = f.extractImageBinary(t, target, "houfeng-content-processor", filepath.Join(f.work, f.operation+"-processor"))
	targetContract, err := ordinaryDecodeTargetContract(f.probeContract(t, f.admin))
	if err != nil || targetContract.SchemaVersion != targetVersion {
		t.Fatalf("successor is not a C%d image", targetVersion)
	}
	predecessorMigrations, err := migrate.ParseCanonicalMigrationSetBodyV1(contract.CanonicalMigrationSet)
	if err != nil {
		t.Fatal("invalid predecessor migration contract")
	}
	targetMigrations, err := migrate.ParseCanonicalMigrationSetBodyV1(targetContract.CanonicalMigrationSet)
	if err != nil {
		t.Fatal("invalid target migration contract")
	}
	added := 0
	if predecessorVersion != targetVersion {
		added = 1
		if targetVersion != predecessorVersion+1 || targetContract.SourceIdentitySHA256 == contract.SourceIdentitySHA256 {
			t.Fatal("successor did not change exactly one schema contract")
		}
	} else if targetContract.SourceIdentitySHA256 != contract.SourceIdentitySHA256 ||
		!bytes.Equal(targetContract.CanonicalMigrationSet, contract.CanonicalMigrationSet) ||
		!bytes.Equal(targetContract.CanonicalPrivilegeSet, contract.CanonicalPrivilegeSet) {
		t.Fatal("same-schema successor changed the source contract")
	}
	if len(targetMigrations) != len(predecessorMigrations)+added {
		t.Fatal("successor migration contract has the wrong number of entries")
	}
	for i := range predecessorMigrations {
		if targetMigrations[i] != predecessorMigrations[i] {
			t.Fatal("successor changed the predecessor migration prefix")
		}
	}
	if added == 1 {
		name := "0083_compose_local_restore.sql"
		if targetVersion == 84 {
			name = "0084_compose_source_membership.sql"
		}
		if targetMigrations[len(targetMigrations)-1].Filename != name {
			t.Fatal("successor did not append the expected migration")
		}
	}
	if targetVersion == 84 {
		assertOrdinaryCurrentMigrations(t, targetContract)
	}
	request := previous.Request
	request.OperationID, request.TargetImageID = f.operation, target
	f.request = filepath.Join(filepath.Dir(f.request), f.operation+"-request.json")
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	coldWrite(t, f.request, append(body, '\n'), 0o600)
	f.coldRunUpgradeWithSuccess(t, ctx, "current-successor")
	f.waitHTTP(t)
	f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	got := coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/records/"+recordID, nil, nil))
	current, ok := got["current"].(map[string]any)
	if !ok || coldString(t, current, "body_markdown") != content {
		t.Fatal("authenticated record changed after current successor")
	}
	intent := f.coldIntent(t)
	state, err := ordinaryObserveDisposition(guard)
	if err != nil || state.State != "COMMITTED_READY_FOR_RESTART" || state.OperationID != request.OperationID || intent.Previous == nil || *intent.Previous != (ordinaryIntentLink{OperationID: priorState.OperationID, IntentSHA256: priorState.IntentSHA256}) {
		t.Fatal("current successor did not publish a linked READY operation")
	}
	if intent.Request.TargetImageID != target || intent.Target.AdminSHA256 != hex.EncodeToString(f.targetAdminHash[:]) || intent.Target.CenterSHA256 != hex.EncodeToString(f.targetCenterHash[:]) || intent.Target.ProcessorSHA256 != hex.EncodeToString(f.targetProcessorHash[:]) {
		t.Fatal("READY intent does not bind the selected current image executables")
	}
	if predecessorVersion == 82 && intent.Predecessor.CatalogClass != ordinaryPredecessorC82Exact {
		t.Fatal("C82 successor did not bind the exact C82 predecessor")
	}
	if predecessorVersion == 83 && intent.Predecessor.CatalogClass != ordinaryPredecessorC83Exact {
		t.Fatal("C84 successor did not bind the exact C83 predecessor")
	}
	if predecessorVersion == 84 && intent.Predecessor.CatalogClass != ordinaryPredecessorC81 {
		t.Fatal("same-contract successor did not bind the current predecessor")
	}
	if _, err := ordinaryVerifySelectedProcesses(ctx, intent); err != nil {
		t.Fatalf("current successor runtime is not healthy: %v", err)
	}
	if query(transitionSQL) != receipt || query(c82SQL) != c82 {
		t.Fatal("current successor changed the original receipt or C82 carry")
	}
	var beforeLedger, afterLedger, beforeManifests, afterManifests []json.RawMessage
	if json.Unmarshal([]byte(oldLedger), &beforeLedger) != nil || json.Unmarshal([]byte(query(ledgerSQL)), &afterLedger) != nil || json.Unmarshal([]byte(oldManifests), &beforeManifests) != nil || json.Unmarshal([]byte(query(manifestsSQL)), &afterManifests) != nil {
		t.Fatal("cannot decode schema history")
	}
	if len(afterLedger) != len(beforeLedger)+added || len(afterManifests) != len(beforeManifests)+added {
		t.Fatal("unexpected schema or manifest history length")
	}
	if added == 1 {
		var last struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(afterLedger[len(afterLedger)-1], &last) != nil || last.Name != targetMigrations[len(targetMigrations)-1].Filename {
			t.Fatal("expected successor migration was not appended")
		}
	}
	for i := range beforeLedger {
		if !bytes.Equal(beforeLedger[i], afterLedger[i]) {
			t.Fatal("rewrote predecessor schema history")
		}
	}
	for i := range beforeManifests {
		if !bytes.Equal(beforeManifests[i], afterManifests[i]) {
			t.Fatal("rewrote predecessor manifest history")
		}
	}
	migrationDigest := sha256.Sum256(targetContract.CanonicalMigrationSet)
	privilegeDigest := sha256.Sum256(targetContract.CanonicalPrivilegeSet)
	if query(fmt.Sprintf(`select coalesce((m.sorted_migration_set_digest=decode('%x','hex') and m.privilege_set_digest=decode('%x','hex') and m.canonical_migration_set=(select convert_to('HOUFENG-APP-MIGRATION-SET-V1','UTF8') || string_agg(int4send(octet_length(name))||convert_to(name,'UTF8')||decode(checksum,'hex'),''::bytea order by name collate "C") from public.schema_migrations))::text,'false') from public.app_acl_manifest_head h join public.app_acl_manifest_revisions m using(manifest_revision,manifest_digest) where h.singleton`, migrationDigest, privilegeDigest)) != "true" {
		t.Fatal("current manifest does not bind the target contract and exact migration ledger")
	}
	if predecessorVersion == 82 && query(`select coalesce((
		b.original_manifest=t.manifest_digest and b.original_migrations=t.migration_set_digest
		and b.predecessor_manifest=p.current_manifest and b.predecessor_migrations=p.current_migrations
		and b.current_manifest=m.manifest_digest and b.current_migrations=m.sorted_migration_set_digest
		and m.previous_manifest_digest=p.current_manifest)::text,'false')
		from record_platform_internal.compose_membership_c83_binding b
		join record_platform_internal.compose_membership_transition t on t.singleton
		join record_platform_internal.compose_membership_c82_binding p on p.singleton
		join public.app_acl_manifest_head h on h.singleton
		join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest
		where b.singleton`) != "true" {
		t.Fatal("C83 carry does not bind the signed receipt, C82 carry and current manifest")
	}
	c83 := query(c83SQL)
	if c83 == "" || (predecessorVersion >= 83 && c83 != oldC83) {
		t.Fatal("missing or rewritten C83 carry")
	}
	c84 := ""
	if targetVersion == 84 {
		c84 = query(c84SQL)
		if c84 == "" || (predecessorVersion == 84 && c84 != oldC84) {
			t.Fatal("missing or rewritten C84 carry")
		}
		if predecessorVersion == 83 && query(`select coalesce((
			b.original_manifest=t.manifest_digest and b.original_migrations=t.migration_set_digest
			and b.predecessor_manifest=p.current_manifest and b.predecessor_migrations=p.current_migrations
			and b.current_manifest=m.manifest_digest and b.current_migrations=m.sorted_migration_set_digest
			and m.previous_manifest_digest=p.current_manifest)::text,'false')
			from record_platform_internal.compose_membership_c84_binding b
			join record_platform_internal.compose_membership_transition t on t.singleton
			join record_platform_internal.compose_membership_c83_binding p on p.singleton
			join public.app_acl_manifest_head h on h.singleton
			join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest
			where b.singleton`) != "true" {
			t.Fatal("C84 carry does not bind the signed receipt, C83 carry and current manifest")
		}
	}
	for path, expected := range witness {
		if !bytes.Equal(coldSuccessorRead(t, path), expected) {
			t.Fatal("successor changed prior operation or signed authority")
		}
	}
	stack, ledger, manifests := f.coldStackSnapshot(t), query(ledgerSQL), query(manifestsSQL)
	f.coldRunUpgradeWithSuccess(t, ctx, "current-replay")
	if f.coldStackSnapshot(t) != stack || query(ledgerSQL) != ledger || query(manifestsSQL) != manifests || query(transitionSQL) != receipt || query(c82SQL) != c82 || query(c83SQL) != c83 || (c84 != "" && query(c84SQL) != c84) {
		t.Fatal("exact READY replay changed the stack, receipt or schema history")
	}
	replayed, err := ordinaryObserveDisposition(guard)
	if err != nil || replayed != state {
		t.Fatal("exact READY replay changed the disposition")
	}
	for path, expected := range witness {
		if !bytes.Equal(coldSuccessorRead(t, path), expected) {
			t.Fatal("exact replay changed prior operation or signed authority")
		}
	}
	f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	got = coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/records/"+recordID, nil, nil))
	current, ok = got["current"].(map[string]any)
	if !ok || coldString(t, current, "body_markdown") != content {
		t.Fatal("exact replay changed authenticated record readback")
	}
}

func (f *ordinaryColdFixture) assertSuccessorWaitsForSharedGuard(t *testing.T, guardRoot string, prior ordinaryDisposition) {
	t.Helper()
	lockPath := filepath.Join(guardRoot, ordinaryGuardFile)
	fd, err := unix.Open(lockPath, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := unix.Flock(fd, unix.LOCK_SH|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
	cmd := exec.CommandContext(ctx, f.admin, "deploy-ordinary-upgrade", "--request-file", f.request)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	for ctx.Err() == nil {
		if coldSuccessorOpenedExclusiveGuard(cmd.Process.Pid, lockPath) {
			state, err := ordinaryObserveDisposition(guardRoot)
			dir := filepath.Join(f.work, "maintenance", "ordinary-operations", f.operation)
			if err != nil || state != prior || coldExists(dir) {
				t.Fatal("successor changed protected state while a shared reader held the guard")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("successor did not reach the exclusive guard")
}

func coldSuccessorOpenedExclusiveGuard(pid int, lockPath string) bool {
	root := fmt.Sprintf("/proc/%d", pid)
	files, _ := os.ReadDir(filepath.Join(root, "fd"))
	for _, file := range files {
		path, err := os.Readlink(filepath.Join(root, "fd", file.Name()))
		if err != nil || path != lockPath {
			continue
		}
		info, _ := os.ReadFile(filepath.Join(root, "fdinfo", file.Name()))
		for _, line := range strings.Split(string(info), "\n") {
			if text, ok := strings.CutPrefix(line, "flags:"); ok {
				mode, err := strconv.ParseUint(strings.TrimSpace(text), 8, 64)
				if err == nil && mode&unix.O_ACCMODE == unix.O_RDWR {
					return true
				}
			}
		}
	}
	return false
}

func coldSuccessorRead(t *testing.T, path string) []byte {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

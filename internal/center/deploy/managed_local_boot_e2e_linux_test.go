//go:build linux

package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

type managedBootReceipt struct {
	Version        int    `json:"version"`
	OriginalBootID string `json:"original_boot_id"`
	CurrentBootID  string `json:"current_boot_id"`
	MarkerSHA256   string `json:"marker_sha256"`
	NamespaceID    string `json:"namespace_id"`
	IncarnationID  string `json:"incarnation_id"`
	RequestID      string `json:"request_id"`
}

// C87 protects existing C84-origin records when the prior upload route cannot
// be proven local. These C85-genesis and fresh C87 predecessor fixtures do not
// acquire that blanket protection; either legacy evidence class still blocks.
func managedAssertDeletionEligibility(t *testing.T, f *ordinaryColdFixture, record string, protected bool) {
	t.Helper()
	if !ordinaryManagedTestRecordID(record) {
		t.Fatal("invalid fixture record identity")
	}
	db := recoveryDatabase(t, f)
	facts := strings.TrimSpace(string(recoveryFixtureSQL(t, f.ctx, db, `select exists(select 1 from record_platform_internal.s3_legacy_cutover_records where record_id='`+record+`')::text || '|' || exists(select 1 from record_platform_internal.s3_legacy_upload_evidence where record_id='`+record+`')::text`)))
	if protected {
		if facts != "true|false" && facts != "true|true" {
			t.Fatalf("C84 predecessor is missing its cutover protection: %s", facts)
		}
	} else if facts != "false|false" {
		t.Fatalf("eligible fixture retained legacy protection: %s", facts)
	}
	detail := coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/records/"+record, nil, nil))
	capabilities, ok := detail["capabilities"].(map[string]any)
	if !ok || capabilities["permanent_delete"] != !protected {
		t.Fatal("record capability does not match its cutover protection")
	}
	if protected {
		response := coldJSON(t, f.requestHTTP(t, 409, "POST", "/api/records/"+record+"/permanent-delete-preview", map[string]any{}, nil))
		if coldString(t, response, "code") != "deletion_record_protected" {
			t.Fatal("protected predecessor did not report its specific deletion refusal")
		}
		return
	}
	ordinaryAssertPublicDeletionAvailable(t, f, record)
}

func ordinaryManagedTestRecordID(record string) bool {
	return record != "" && strings.Trim(record, "abcdefghijklmnopqrstuvwxyz0123456789_") == ""
}

func managedBootServiceState(t *testing.T, f *ordinaryColdFixture, service string) (string, string, string) {
	t.Helper()
	ids := strings.Fields(string(f.compose(t, "ps", "--all", "--quiet", service)))
	if len(ids) != 1 {
		t.Fatalf("expected one %s container", service)
	}
	result := strings.TrimSpace(string(coldCommand(t, f.ctx, "/usr/bin/docker", "inspect", "--format", `{{.State.Running}} {{.State.StartedAt}} {{json .HostConfig.RestartPolicy}}`, ids[0])))
	return ids[0], result, strings.TrimSpace(string(coldCommand(t, f.ctx, "/usr/bin/docker", "inspect", "--format", `{{json .HostConfig.RestartPolicy}}`, ids[0])))
}

// This fixture owns its Compose project and private files. It exercises the
// real controller on the current kernel boot; it is not evidence of a reboot.
// It uses the same prepared host, images, ClamAV database and fixture binary as
// TestOrdinaryColdHTTPSegment (scripts/test-ordinary-cold-upgrade.sh).
func TestManagedLocalBootSameBoot(t *testing.T) {
	if os.Getenv("HOUFENG_ORDINARY_COLD_E2E") != "1" {
		t.Skip("requires the isolated ordinary cold Docker fixture")
	}
	old := os.Getenv("HOUFENG_MANAGED_LOCAL_BOOT_VM_PREDECESSOR_IMAGE")
	target := os.Getenv("HOUFENG_ORDINARY_COLD_TARGET_BASE_IMAGE")
	successor := os.Getenv("HOUFENG_MANAGED_LOCAL_BOOT_SAME_BOOT_SUCCESSOR_IMAGE")
	if os.Geteuid() != 0 || !strings.HasPrefix(old, "sha256:") || !strings.HasPrefix(target, "sha256:") || !strings.HasPrefix(successor, "sha256:") || old == target || old == successor || target == successor {
		t.Fatal("requires root and three distinct locally present predecessor, target and successor image IDs")
	}
	// The ordinary base-image pair deliberately shares processor bytes; this
	// fixture needs the distinct-processor predecessor even if that pair is set.
	t.Setenv("HOUFENG_ORDINARY_COLD_OLD_BASE_IMAGE", "")
	// Start the predecessor with a nine-service recipe, then stage the stock
	// target recipe just as the release-asset upgrade path does.
	fixtureMode := os.Getenv("HOUFENG_MANAGED_C85_FIXTURE")
	lifecycleSchema := map[string]int{"from-c84": 84, "from-c85": 85, "from-c87": 87, "from-c88": 85}[fixtureMode]
	lifecycle := lifecycleSchema != 0
	stock := coldSuccessorRead(t, "/root/fixture-input/compose.yaml")
	workerStart := bytes.Index(stock, []byte("\n  houfeng-record-deletion-worker:\n"))
	secretsStart := bytes.Index(stock, []byte("\nsecrets:\n"))
	var legacy []byte
	if workerStart >= 0 && secretsStart > workerStart {
		legacy = append(append([]byte(nil), stock[:workerStart]...), stock[secretsStart:]...)
		baseDir := t.TempDir()
		baseRecipe := filepath.Join(baseDir, "compose.yaml")
		coldWrite(t, baseRecipe, legacy, 0o644)
		for _, overlay := range []string{"compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
			coldCopy(t, filepath.Join("/root/fixture-input", overlay), filepath.Join(baseDir, overlay), 0o644)
		}
		if fixtureMode != "managed-c85" && fixtureMode != "managed-c87" && !lifecycle {
			t.Setenv("HOUFENG_ORDINARY_COLD_BASE_RECIPE", baseRecipe)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
	defer cancel()
	if lifecycle {
		wantOld := map[string]string{
			"from-c84": "sha256:d0f39d2c871dce96c4ac01909173fcfa3d7e9079015887ce03cdacaa5ff66e3a",
			"from-c85": "sha256:b045625bb3ad5e6819877105e5390f27120f56284b07d2f9a8eef1c95bb7a235",
			"from-c87": "sha256:2717b6d0982817ba34c412804a223f440ca8cf32e958f857c90c3d1d93ef9a45",
			"from-c88": "sha256:b045625bb3ad5e6819877105e5390f27120f56284b07d2f9a8eef1c95bb7a235",
		}[fixtureMode]
		if old != wantOld || (fixtureMode == "from-c88" && target != "sha256:61cd748cb047317b158209371d15019a84d2f24b14c8b8dc94f957a7af53bc61") {
			t.Fatal("lifecycle route has the wrong pinned release image")
		}
		if fixtureMode != "from-c84" {
			managedLifecycleAssets(t, ctx, old, filepath.Dir(os.Getenv("HOUFENG_ORDINARY_COLD_BASE_RECIPE")))
		}
		managedLifecycleAssets(t, ctx, target, "/root/fixture-input")
		if fixtureMode == "from-c88" {
			managedLifecycleAssets(t, ctx, successor, "/root/fixture-input/candidate")
		} else {
			managedLifecycleAssets(t, ctx, successor, "/root/fixture-input")
		}
	}
	f := newOrdinaryColdFixtureMode(t, ctx, old, target, "host")
	defer f.proxy.Close()
	var originalRotation []byte
	var originalLedger, originalManifests, originalHead, originalTransition string
	var authorityFiles map[string][]byte
	query := func(sql string) string {
		t.Helper()
		db := recoveryDatabase(t, f)
		return strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, sql)))
	}
	const ledgerSQL = `select coalesce(jsonb_agg(to_jsonb(m) order by m.name collate "C"),'[]'::jsonb)::text from public.schema_migrations m`
	const manifestsSQL = `select coalesce(jsonb_agg(to_jsonb(m) order by m.manifest_revision),'[]'::jsonb)::text from public.app_acl_manifest_revisions m`
	const transitionSQL = `select coalesce((select to_jsonb(t)::text from record_platform_internal.compose_membership_transition t where t.singleton),'null')`
	if lifecycle {
		var predecessor ordinaryTargetContract
		if err := json.Unmarshal(f.probeContract(t, filepath.Join(f.work, "released-admin")), &predecessor); err != nil || predecessor.SchemaVersion != uint64(lifecycleSchema) || !f.targetC88 || !f.targetWorker {
			t.Fatal("lifecycle route does not have the expected predecessor and worker-capable target contracts")
		}
		originalLedger, originalManifests, originalTransition = query(ledgerSQL), query(manifestsSQL), query(transitionSQL)
		originalHead = query(`select encode(manifest_digest,'hex') from public.app_acl_manifest_head where singleton`)
		if len(originalHead) != 64 || originalTransition == "null" {
			t.Fatal("lifecycle predecessor lacks signed manifest or membership transition")
		}
		authorityFiles = make(map[string][]byte)
		for _, name := range []string{"activation-ledger.jsonl", "activation-receipt.json", "membership-successor.json", "membership-rotation-receipt.json"} {
			path := filepath.Join(f.work, "data", "records-authority", "private", name)
			authorityFiles[path] = coldSuccessorRead(t, path)
		}
		originalRotation = authorityFiles[filepath.Join(f.work, "data", "records-authority", "private", "membership-rotation-receipt.json")]
	}
	if fixtureMode == "managed-c85" || fixtureMode == "managed-c87" {
		var predecessor ordinaryTargetContract
		if err := json.Unmarshal(f.probeContract(t, filepath.Join(f.work, "released-admin")), &predecessor); err != nil {
			t.Fatalf("decode signed predecessor contract: %v", err)
		}
		if fixtureMode == "managed-c85" && (predecessor.SchemaVersion != 84 || (!f.targetC85 && !f.targetC87)) {
			t.Fatal("fixture requires the exact C84 release and C85 or C87 target contract")
		}
		if fixtureMode == "managed-c87" {
			if old != "sha256:b045625bb3ad5e6819877105e5390f27120f56284b07d2f9a8eef1c95bb7a235" || predecessor.SchemaVersion != 85 || predecessor.SourceIdentitySHA256 != restoreHistoricalC85Contract || !f.targetC87 || !f.targetWorker {
				t.Fatal("fixture requires the pinned C85 release and worker-capable C87 target")
			}
			originalLedger, originalManifests, originalTransition = query(ledgerSQL), query(manifestsSQL), query(transitionSQL)
			originalHead = query(`select encode(manifest_digest,'hex') from public.app_acl_manifest_head where singleton`)
			if len(originalHead) != 64 || originalTransition == "null" || query(`select count(*) filter(where name='0085_ordinary_compose_retained_attachment_gc.sql')::text || '|' || count(*) filter(where name='0087_record_deletion_s3_v2.sql')::text from public.schema_migrations`) != "1|0" {
				t.Fatal("predecessor is not the signed C85 ledger and manifest")
			}
			authorityFiles = make(map[string][]byte)
			for _, name := range []string{"activation-ledger.jsonl", "activation-receipt.json", "membership-successor.json", "membership-rotation-receipt.json"} {
				path := filepath.Join(f.work, "data", "records-authority", "private", name)
				authorityFiles[path] = coldSuccessorRead(t, path)
			}
		}
		originalRotation = coldSuccessorRead(t, filepath.Join(f.work, "data", "records-authority", "private", "membership-rotation-receipt.json"))
	}
	f.login(t)
	var predecessorRecord, predecessorAttachment, predecessorBody, predecessorQuota, predecessorDatabase, predecessorSubject, eligibleRecord string
	var predecessorContent, predecessorNamespace []byte
	var agentSession, agentToken string
	var agentQueue []byte
	if fixtureMode == "managed-c87" || lifecycle {
		predecessorSubject = coldString(t, coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "signed carry source", "lifecycle_status": "active"}, nil)), "vps_id")
		if lifecycle {
			_, agentSession, agentToken, agentQueue = recoveryPrepareAgent(t, f, t.TempDir(), predecessorSubject)
		}
		sourceSchema := lifecycleSchema
		if sourceSchema == 0 {
			sourceSchema = 85
		}
		predecessorBody = fmt.Sprintf("# Signed C%d carry\n", sourceSchema) + coldRandom(t, 16)
		predecessorRecord, predecessorAttachment, predecessorContent = recoveryCreateRecord(t, f, predecessorSubject, predecessorBody, "predecessor-carry", true)
		predecessorQuota = query(`select logical_bytes::text || '|' || reserved_bytes::text || '|' || physical_bytes::text from public.attachment_quota_accounts where project_id='default'`)
		predecessorDatabase = recoverySystemID(t, ctx, recoveryDatabase(t, f))
		predecessorNamespace = coldSuccessorRead(t, filepath.Join(f.work, "data", "attachments", ".houfeng-local-namespace"))
		if predecessorQuota == "" || predecessorDatabase == "" || len(predecessorNamespace) == 0 {
			t.Fatal("predecessor data, quota or namespace is missing")
		}
	}
	policies := make(map[string]string)
	services := []string{"houfeng-record-authority", "houfeng", "houfeng-content-processor"}
	if fixtureMode == "managed-c87" || (lifecycle && lifecycleSchema >= 85) {
		services = append(services, "houfeng-record-deletion-worker")
	}
	for _, service := range services {
		_, _, policies[service] = managedBootServiceState(t, f, service)
	}

	// Preserve the existing canonical field order and append the opt-in.
	request := bytes.TrimSuffix(coldSuccessorRead(t, f.request), []byte("\n"))
	if !bytes.HasSuffix(request, []byte("}")) {
		t.Fatal("invalid cold fixture request")
	}
	request = append(request[:len(request)-1], []byte(",\"managed_local_boot\":true}\n")...)
	coldWrite(t, f.request, request, 0o600)
	f.admin = filepath.Join(f.work, "target-admin")
	if lifecycle {
		envPath := filepath.Join(f.work, ".env")
		env := coldSuccessorRead(t, envPath)
		updated := bytes.Replace(env, []byte("HOUFENG_IMAGE="+old+"\n"), []byte("HOUFENG_IMAGE="+target+"\n"), 1)
		if bytes.Equal(env, updated) {
			t.Fatal("could not select the target image before enrollment")
		}
		coldWrite(t, envPath, updated, 0o600)
	}
	if f.targetWorker {
		if len(legacy) == 0 {
			t.Fatal("worker-capable target fixture lacks its worker recipe")
		}
		composePath := filepath.Join(f.work, "compose.yaml")
		targetRecipe := coldSuccessorRead(t, composePath)
		negativeRecipe := legacy
		if f.targetC87 {
			workerMount := []byte("      - ./data/secrets/deletion-worker:/run/secrets:ro\n")
			if bytes.Count(targetRecipe, workerMount) != 1 {
				t.Fatal("target recipe does not contain exactly one worker secret mount")
			}
			negativeRecipe = bytes.Replace(targetRecipe, workerMount, append(append([]byte(nil), workerMount...), []byte("      - ./data/attachments:/run/houfeng-unexpected:ro\n")...), 1)
		}
		coldWrite(t, composePath, negativeRecipe, 0o644)
		before := f.coldStackSnapshot(t)
		originalOperation := f.operation
		for _, managed := range []bool{false, true} {
			f.operation = "missingworker" + coldRandom(t, 8)
			var negative ordinaryUpgradeRequest
			if err := json.Unmarshal(request, &negative); err != nil {
				t.Fatal(err)
			}
			negative.OperationID, negative.ManagedLocalBoot = f.operation, managed
			body, err := json.Marshal(negative)
			if err != nil {
				t.Fatal(err)
			}
			body = append(body, '\n')
			coldWrite(t, f.request, body, 0o600)
			f.coldAssertPreflightRefusal(t, "database-restart-recipe", before)
			if !bytes.Equal(negativeRecipe, coldSuccessorRead(t, composePath)) || !bytes.Equal(body, coldSuccessorRead(t, f.request)) || coldExists(filepath.Join(f.work, "maintenance", "ordinary-boot", "admission.json")) || coldExists(filepath.Join(f.work, "maintenance", "ordinary-boot", "ready.json")) {
				t.Fatal("worker recipe refusal changed source evidence or published managed boot state")
			}
		}
		f.operation = originalOperation
		coldWrite(t, composePath, targetRecipe, 0o644)
		coldWrite(t, f.request, request, 0o600)
	}
	if fixtureMode == "managed-c85" || fixtureMode == "managed-c87" || lifecycle {
		f.coldCut(t, "staged")
	} else {
		f.coldRunUpgrade(t, ctx, "managed-enrollment")
	}
	f.waitHTTP(t)
	f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	if (fixtureMode == "managed-c87" || lifecycle) && f.targetC88 {
		f.assertDisabledTrashPolicy(t)
	}
	if lifecycle && fixtureMode != "from-c88" {
		ordinaryWaitCapability(t, f, ordinaryCenterID(t, f), 0, true, "")
		managedAssertDeletionEligibility(t, f, predecessorRecord, lifecycleSchema == 84)
	}
	if fixtureMode == "managed-c87" || lifecycle {
		root := coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/records/"+predecessorRecord, nil, nil))
		current, ok := root["current"].(map[string]any)
		if !ok || coldString(t, current, "body_markdown") != predecessorBody || !bytes.Equal(f.requestHTTP(t, 200, "GET", "/api/attachments/"+predecessorAttachment+"/content", nil, nil), predecessorContent) {
			t.Fatal("transition changed predecessor record or attachment bytes")
		}
		if query(`select logical_bytes::text || '|' || reserved_bytes::text || '|' || physical_bytes::text from public.attachment_quota_accounts where project_id='default'`) != predecessorQuota || recoverySystemID(t, ctx, recoveryDatabase(t, f)) != predecessorDatabase || !bytes.Equal(predecessorNamespace, coldSuccessorRead(t, filepath.Join(f.work, "data", "attachments", ".houfeng-local-namespace"))) {
			t.Fatal("transition changed predecessor quota, physical database or namespace")
		}
	}
	if lifecycle && fixtureMode != "from-c88" {
		eligibleRecord = p8CreateRecord(t, f, predecessorSubject, "managed-c89-"+coldRandom(t, 8))
		managedAssertDeletionEligibility(t, f, eligibleRecord, false)
	}

	admissionPath := filepath.Join(f.work, "maintenance", "ordinary-boot", "admission.json")
	admission := coldSuccessorRead(t, admissionPath)
	if originalRotation != nil {
		intent := f.coldIntent(t)
		wantClass := ordinaryPredecessorC84Exact
		if fixtureMode == "managed-c87" || (lifecycle && lifecycleSchema == 85) {
			wantClass = ordinaryPredecessorC85Exact
		} else if lifecycle && lifecycleSchema == 87 {
			wantClass = ordinaryPredecessorC87Exact
		}
		if intent.Predecessor.CatalogClass != wantClass || !intent.Predecessor.RegistryOpened || intent.Predecessor.CatalogManifestSHA256 == "" || !bytes.Equal(originalRotation, coldSuccessorRead(t, filepath.Join(f.work, "data", "records-authority", "private", "membership-rotation-receipt.json"))) {
			t.Fatal("transition did not preserve its signed predecessor and receipt")
		}
		if lifecycle {
			if intent.Predecessor.CatalogManifestSHA256 != originalHead || query(transitionSQL) != originalTransition {
				t.Fatal("lifecycle carry changed the signed predecessor transition")
			}
			for path, before := range authorityFiles {
				if !bytes.Equal(before, coldSuccessorRead(t, path)) {
					t.Fatalf("lifecycle carry changed signed authority file %s", filepath.Base(path))
				}
			}
			added := map[int]int{84: 3, 85: 2, 87: 1}[lifecycleSchema]
			binding := "compose_membership_c88_binding"
			if f.targetC89 {
				added++
				binding = "compose_membership_c89_binding"
			}
			if f.targetC90 {
				added++
				binding = "compose_membership_c90_binding"
			}
			if f.targetC91 {
				added++
				binding = "compose_membership_c91_binding"
			}
			if f.targetC92 {
				added++
				binding = "compose_membership_c92_binding"
			}
			managedLifecyclePrefix(t, originalLedger, query(ledgerSQL), added, "migration")
			managedLifecyclePrefix(t, originalManifests, query(manifestsSQL), 1, "manifest")
			recoveryAssertC87Ledger(t, ctx, recoveryDatabase(t, f), true, f.targetC89, f.targetC90, f.targetC91, f.targetC92)
			if query(`select coalesce((encode(b.predecessor_manifest,'hex')='`+originalHead+`' and b.current_manifest=h.manifest_digest and m.previous_manifest_digest=b.predecessor_manifest)::text,'false') from record_platform_internal.`+binding+` b join public.app_acl_manifest_head h on h.singleton join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest where b.singleton`) != "true" {
				t.Fatal("current binding does not carry the signed predecessor manifest")
			}
			managedLifecycleAgent(t, f, agentSession, agentToken, agentQueue)
			targetSchema := 88
			if f.targetC89 {
				targetSchema = 89
			}
			if f.targetC90 {
				targetSchema = 90
			}
			if f.targetC91 {
				targetSchema = 91
			}
			if f.targetC92 {
				targetSchema = 92
			}
			t.Logf("PASS %s signed C%d to C%d: data, namespace, ledger, manifest and Agent", fixtureMode, lifecycleSchema, targetSchema)
		}
		if fixtureMode == "managed-c87" {
			if intent.Predecessor.CatalogManifestSHA256 != originalHead || query(transitionSQL) != originalTransition {
				t.Fatal("C85 predecessor manifest or signed transition changed")
			}
			for path, before := range authorityFiles {
				if !bytes.Equal(before, coldSuccessorRead(t, path)) {
					t.Fatalf("C85 signed authority file changed: %s", filepath.Base(path))
				}
			}
			var oldLedger, newLedger, oldManifests, newManifests []json.RawMessage
			addedMigrations := 1
			if f.targetC88 {
				addedMigrations++
			}
			if f.targetC89 {
				addedMigrations++
			}
			if f.targetC90 {
				addedMigrations++
			}
			if f.targetC91 {
				addedMigrations++
			}
			if f.targetC92 {
				addedMigrations++
			}
			if json.Unmarshal([]byte(originalLedger), &oldLedger) != nil || json.Unmarshal([]byte(query(ledgerSQL)), &newLedger) != nil || json.Unmarshal([]byte(originalManifests), &oldManifests) != nil || json.Unmarshal([]byte(query(manifestsSQL)), &newManifests) != nil || len(newLedger) != len(oldLedger)+addedMigrations || len(newManifests) != len(oldManifests)+1 {
				t.Fatal("C85 transition did not append the expected migrations and manifest")
			}
			for i := range oldLedger {
				if !bytes.Equal(oldLedger[i], newLedger[i]) {
					t.Fatal("C87 changed predecessor migration history")
				}
			}
			for i := range oldManifests {
				if !bytes.Equal(oldManifests[i], newManifests[i]) {
					t.Fatal("C87 changed predecessor manifest history")
				}
			}
			binding := "compose_membership_c87_binding"
			if f.targetC88 {
				binding = "compose_membership_c88_binding"
			}
			if f.targetC89 {
				binding = "compose_membership_c89_binding"
			}
			if f.targetC90 {
				binding = "compose_membership_c90_binding"
			}
			if f.targetC91 {
				binding = "compose_membership_c91_binding"
			}
			if f.targetC92 {
				binding = "compose_membership_c92_binding"
			}
			if query(`select coalesce((encode(b.predecessor_manifest,'hex')='`+originalHead+`' and b.current_manifest=h.manifest_digest and m.previous_manifest_digest=b.predecessor_manifest)::text,'false') from record_platform_internal.`+binding+` b join public.app_acl_manifest_head h on h.singleton join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest where b.singleton`) != "true" {
				t.Fatal("carry did not bind the pinned C85 predecessor")
			}
			recoveryAssertC87Ledger(t, ctx, recoveryDatabase(t, f), f.targetC88, f.targetC89, f.targetC90, f.targetC91, f.targetC92)
		}
	}
	info, err := os.Lstat(admissionPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o444 {
		t.Fatal("managed admission must be a regular mode-0444 file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || stat.Gid != 0 || stat.Nlink != 1 {
		t.Fatal("managed admission must be root-owned and single-link")
	}
	var receipt managedBootReceipt
	bootID := strings.TrimSpace(string(coldSuccessorRead(t, "/proc/sys/kernel/random/boot_id")))
	if err := json.Unmarshal(admission, &receipt); err != nil || receipt.Version != 1 || receipt.CurrentBootID != bootID || receipt.OriginalBootID != bootID || receipt.MarkerSHA256 == "" || receipt.NamespaceID == "" || receipt.IncarnationID == "" || receipt.RequestID == "" {
		t.Fatal("invalid initial managed admission identities")
	}
	readyPath := filepath.Join(f.work, "maintenance", "ordinary-boot", "ready.json")
	initialReady := coldSuccessorRead(t, readyPath)
	// Synthesize the sealed-inventory, unpublished-gate state and retry the
	// exact original operation. This is not a controller crash observation.
	inventoryPath := filepath.Join(f.work, "maintenance", "ordinary-operations", f.operation, ordinaryManagedInventoryName)
	inventory := coldSuccessorRead(t, inventoryPath)
	var inventoryRecord ordinaryManagedInventoryRecord
	intent := f.coldIntent(t)
	wantCount := len(ordinarySelectedManagedServices(intent))
	if json.Unmarshal(inventory, &inventoryRecord) != nil || inventoryRecord.OperationID != f.operation || len(inventoryRecord.Inventory.Containers) != wantCount {
		t.Fatal("initial managed inventory is invalid")
	}
	initialIDs := ordinaryManagedInventoryIDs(&inventoryRecord.Inventory)
	if len(initialIDs) != wantCount || initialIDs["db"] == "" || (intent.Target.WorkerSHA256 != "" && initialIDs["houfeng-record-deletion-worker"] == "") {
		t.Fatal("initial managed inventory lacks selected container identities")
	}
	assertIDs := func() {
		live, err := ordinaryCaptureManagedInventory(ctx, intent)
		if err != nil {
			t.Fatalf("could not observe the managed containers: %v", err)
		}
		ids := ordinaryManagedInventoryIDs(live)
		if len(ids) != wantCount {
			t.Fatal("managed replay changed the selected container set")
		}
		for service, id := range initialIDs {
			if id == "" || ids[service] != id {
				t.Fatalf("managed replay recreated the %s container", service)
			}
		}
	}
	postmaster := func() string {
		return strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", initialIDs["db"], "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", "select pg_postmaster_start_time()")))
	}
	assertIDs()
	originalPostmaster := postmaster()
	if originalPostmaster == "" {
		t.Fatal("missing original database postmaster start time")
	}
	func() {
		savedGate := filepath.Join(f.work, ".fixture-saved-managed-ready")
		if err := os.Rename(readyPath, savedGate); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if !coldExists(readyPath) {
				_ = os.Rename(savedGate, readyPath)
			} else {
				_ = os.Remove(savedGate)
			}
		}()
		if coldExists(readyPath) || !bytes.Equal(inventory, coldSuccessorRead(t, inventoryPath)) || !bytes.Equal(request, coldSuccessorRead(t, f.request)) {
			t.Fatal("synthesized gate boundary changed its inventory or original request")
		}
		f.coldRunUpgrade(t, ctx, "managed-synthesized-gate-retry")
		if !bytes.Equal(initialReady, coldSuccessorRead(t, readyPath)) || !bytes.Equal(admission, coldSuccessorRead(t, admissionPath)) || !bytes.Equal(inventory, coldSuccessorRead(t, inventoryPath)) || postmaster() != originalPostmaster {
			t.Fatal("same-boot gate retry changed the sealed inventory, admission, gate or postmaster")
		}
		assertIDs()
	}()
	// A ready gate cannot authorize startup if its sealed inventory is absent.
	func() {
		savedInventory := filepath.Join(f.work, ".fixture-saved-managed-inventory")
		if err := os.Rename(inventoryPath, savedInventory); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := os.Rename(savedInventory, inventoryPath); err != nil {
				t.Errorf("restore managed inventory: %v", err)
			}
		}()
		cmd := exec.CommandContext(ctx, f.admin, "deploy-local-boot", "--project-directory", f.work)
		cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
		if err := cmd.Run(); err == nil {
			t.Fatal("managed startup accepted a ready gate without its inventory")
		}
		if !bytes.Equal(initialReady, coldSuccessorRead(t, readyPath)) {
			t.Fatal("refused startup changed the managed ready gate")
		}
	}()
	if !bytes.Equal(inventory, coldSuccessorRead(t, inventoryPath)) {
		t.Fatal("managed inventory was not restored after the refusal")
	}
	states := make(map[string]string)
	for service, policy := range policies {
		_, state, actualPolicy := managedBootServiceState(t, f, service)
		if actualPolicy != policy || strings.Contains(actualPolicy, `"Name":"no"`) {
			t.Fatalf("%s did not retain its Docker restart policy: %s", service, actualPolicy)
		}
		states[service] = state
	}
	if err := os.Chmod(admissionPath, 0o644); err != nil {
		t.Fatal(err)
	}
	refused := exec.CommandContext(ctx, f.admin, "deploy-local-boot", "--project-directory", f.work)
	refused.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	refusalErr := refused.Run()
	if err := os.Chmod(admissionPath, 0o444); err != nil {
		t.Fatal(err)
	}
	if refusalErr == nil {
		t.Fatal("managed startup accepted a writable admission")
	}
	coldCommand(t, ctx, f.admin, "deploy-local-boot", "--project-directory", f.work)
	if !bytes.Equal(admission, coldSuccessorRead(t, admissionPath)) || !bytes.Equal(initialReady, coldSuccessorRead(t, readyPath)) {
		t.Fatal("same-boot replay changed its admission or ready gate")
	}
	for service, state := range states {
		_, after, _ := managedBootServiceState(t, f, service)
		if after != state {
			t.Fatalf("same-boot replay changed healthy %s", service)
		}
	}
	// A deliberate stop remains stopped on replay; Docker can start it again.
	f.compose(t, "stop", "houfeng-content-processor")
	id, stopped, _ := managedBootServiceState(t, f, "houfeng-content-processor")
	coldCommand(t, ctx, f.admin, "deploy-local-boot", "--project-directory", f.work)
	_, afterStop, _ := managedBootServiceState(t, f, "houfeng-content-processor")
	if !strings.HasPrefix(stopped, "false ") || afterStop != stopped {
		t.Fatal("same-boot replay restarted an intentionally stopped processor")
	}
	coldCommand(t, ctx, "/usr/bin/docker", "start", id)
	f.waitHTTP(t)
	f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	// Docker continues to own normal restarts after managed enrollment.
	_, beforeRestart, _ := managedBootServiceState(t, f, "houfeng-content-processor")
	coldCommand(t, ctx, "/usr/bin/docker", "restart", id)
	_, afterRestart, policy := managedBootServiceState(t, f, "houfeng-content-processor")
	if !strings.HasPrefix(afterRestart, "true ") || afterRestart == beforeRestart || policy != policies["houfeng-content-processor"] {
		t.Fatal("Docker restart did not restore the processor with its original policy")
	}

	// Capture the managed operation before replacing it. The C88 route uses
	// a released target and a real candidate successor; other lifecycle routes
	// use a label-only successor of the candidate image.
	var priorLedger, priorManifests, priorTransition, priorHead, priorLaunchRevision, successorLaunchState string
	var priorIntentBytes, priorOpReady, priorRestoring, priorOverride, priorInventory []byte
	var priorIntent ordinaryUpgradeIntent
	var priorPolicy map[string]any
	var successorSession, successorToken string
	var successorQueue []byte
	priorOpDir := filepath.Join(f.work, "maintenance", "ordinary-operations", f.operation)
	if lifecycle {
		priorLedger, priorManifests, priorTransition = query(ledgerSQL), query(manifestsSQL), query(transitionSQL)
		priorHead = query(`select encode(manifest_digest,'hex') from public.app_acl_manifest_head where singleton`)
		priorLaunchRevision = query(`select revision::text from record_platform_internal.record_birth_launch_state where singleton`)
		priorIntent = f.coldIntent(t)
		priorIntentBytes = coldSuccessorRead(t, filepath.Join(priorOpDir, "intent.json"))
		priorOpReady = coldSuccessorRead(t, filepath.Join(priorOpDir, "ready.json"))
		priorRestoring = coldSuccessorRead(t, filepath.Join(priorOpDir, "restoring.json"))
		priorOverride = coldSuccessorRead(t, filepath.Join(priorOpDir, "compose-override.yaml"))
		priorInventory = coldSuccessorRead(t, filepath.Join(priorOpDir, ordinaryManagedInventoryName))
		priorPolicy = coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/settings/record-trash", nil, nil))
		subject := coldString(t, coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "managed successor Agent", "lifecycle_status": "active"}, nil)), "vps_id")
		_, successorSession, successorToken, successorQueue = recoveryPrepareAgent(t, f, t.TempDir(), subject)
		for _, service := range []string{"houfeng", "houfeng-record-deletion-worker"} {
			if strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{.Image}}", initialIDs[service]))) != target {
				t.Fatalf("managed predecessor %s does not use the target image", service)
			}
		}
		if fixtureMode == "from-c88" {
			for _, asset := range []string{"compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
				coldCopy(t, filepath.Join("/root/fixture-input/candidate", asset), filepath.Join(f.work, asset), 0o644)
			}
		}
	}
	// A later successor inherits managed mode and retains the current admission.
	priorReady := coldSuccessorRead(t, filepath.Join(f.work, "maintenance", "ordinary-boot", "ready.json"))
	priorRequest, err := ordinaryReadRequestFile(f.request)
	if err != nil {
		t.Fatal(err)
	}
	envPath := filepath.Join(f.work, ".env")
	env := coldSuccessorRead(t, envPath)
	selectedImage := old
	if lifecycle {
		selectedImage = target
	}
	updated := bytes.Replace(env, []byte("HOUFENG_IMAGE="+selectedImage+"\n"), []byte("HOUFENG_IMAGE="+successor+"\n"), 1)
	if bytes.Equal(env, updated) {
		t.Fatal("could not update the fixture image for its managed successor")
	}
	coldWrite(t, envPath, updated, 0o600)
	f.previousOperation, f.operation = f.operation, "next"+coldRandom(t, 8)
	f.targetImage = successor
	f.admin = filepath.Join(f.work, "successor-admin")
	f.targetAdminHash = f.extractImageBinary(t, successor, "houfeng-record-platform-admin", f.admin)
	f.targetCenterHash = f.extractImageBinary(t, successor, "houfeng-center", filepath.Join(f.work, "successor-center"))
	f.targetProcessorHash = f.extractImageBinary(t, successor, "houfeng-content-processor", filepath.Join(f.work, "successor-processor"))
	var successorWorkerHash [32]byte
	if lifecycle {
		successorWorkerHash = f.extractImageBinary(t, successor, "houfeng-record-deletion-worker", filepath.Join(f.work, "successor-worker"))
		var contract ordinaryTargetContract
		if err := json.Unmarshal(f.probeContract(t, f.admin), &contract); err != nil || contract.SchemaVersion != 92 || !contract.RecordDeletionWorker {
			t.Fatal("managed successor is not a worker-capable C92 image")
		}
		assertOrdinaryCurrentMigrations(t, contract)
	}
	priorRequest.OperationID, priorRequest.TargetImageID = f.operation, successor
	priorRequest.ManagedLocalBoot = false
	f.request = filepath.Join(filepath.Dir(f.request), "managed-successor-request.json")
	request, err = json.Marshal(priorRequest)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(request, []byte(`"managed_local_boot"`)) {
		t.Fatal("managed successor request must omit the opt-in")
	}
	coldWrite(t, f.request, append(request, '\n'), 0o600)
	if fixtureMode == "managed-c87" {
		// Only this isolated daemon owns the scanner tag. Keep the image under
		// a temporary tag so the exact request can resume without a pull.
		const scanner = "clamav/clamav:1.4.7"
		reserved := "houfeng-fixture-scanner:" + coldRandom(t, 8)
		coldCommand(t, ctx, "/usr/bin/docker", "image", "tag", scanner, reserved)
		coldCommand(t, ctx, "/usr/bin/docker", "image", "rm", scanner)
		before := f.coldStackSnapshot(t)
		cmd := exec.CommandContext(ctx, f.admin, "deploy-ordinary-upgrade", "--request-file", f.request)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
		output, err := cmd.CombinedOutput()
		coldCommand(t, ctx, "/usr/bin/docker", "image", "tag", reserved, scanner)
		if err == nil || !bytes.Contains(output, []byte("clamav-image-preflight")) || before != f.coldStackSnapshot(t) ||
			coldExists(filepath.Join(f.work, "maintenance", "ordinary-boot", "handoff-"+f.previousOperation+".json")) || !bytes.Equal(priorReady, coldSuccessorRead(t, readyPath)) {
			t.Fatal("missing scanner did not preserve the running predecessor before handoff")
		}
	}
	// Let the real predecessor claim the final attempt only after the handoff
	// is durable and the controller has been killed before activation.
	pid, err := strconv.Atoi(strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{.State.Pid}}", id))))
	if err != nil || pid <= 1 {
		t.Fatal("could not identify the running predecessor processor")
	}
	processor, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(processor)
	if err := unix.PidfdSendSignal(processor, unix.SIGSTOP, nil, 0); err != nil {
		t.Fatal(err)
	}
	defer unix.PidfdSendSignal(processor, unix.SIGCONT, nil, 0)
	subject := coldString(t, coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "managed handoff fixture", "lifecycle_status": "active"}, nil)), "vps_id")
	attachment, attachmentHash := managedBootVMUpload(t, f, subject, "last-attempt-at-managed-handoff", func(attachment string) {
		if !ordinaryManagedTestAttachmentID(attachment) {
			t.Fatal("unexpected attachment identity")
		}
		query := "update public.attachment_processor_jobs set attempt=max_attempts-1 where attachment_id='" + attachment + "' returning processor_state"
		updated := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", priorRequest.DatabaseContainerID, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", query)))
		if updated != "queued" {
			t.Fatalf("processor job was not queued before the handoff: %q", updated)
		}
		f.coldCutBeforeRetry(t, "successor-active", func() {
			handoff := filepath.Join(f.work, "maintenance", "ordinary-boot", "handoff-"+f.previousOperation+".json")
			if !coldExists(handoff) || coldExists(readyPath) {
				t.Fatal("expected durable handoff and revoked ready gate")
			}
			if err := unix.PidfdSendSignal(processor, unix.SIGCONT, nil, 0); err != nil {
				t.Fatal(err)
			}
		})
	})
	jobQuery := "select processor_state || '|' || (attempt=max_attempts)::text from public.attachment_processor_jobs where attachment_id='" + attachment + "'"
	result := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", priorRequest.DatabaseContainerID, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", jobQuery)))
	if result != "succeeded|true" {
		t.Fatalf("interrupted handoff failed the last processing attempt: %q", result)
	}
	f.coldRunUpgrade(t, ctx, "managed-same-boot-successor")
	f.waitHTTP(t)
	f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	if lifecycle {
		ordinaryWaitCapability(t, f, ordinaryCenterID(t, f), 0, true, "")
		managedAssertDeletionEligibility(t, f, predecessorRecord, lifecycleSchema == 84)
		if eligibleRecord == "" {
			eligibleRecord = p8CreateRecord(t, f, predecessorSubject, "managed-c89-"+coldRandom(t, 8))
		}
		managedAssertDeletionEligibility(t, f, eligibleRecord, false)
		successorIntent := f.coldIntent(t)
		wantClass := ordinaryPredecessorC81
		if fixtureMode == "from-c88" {
			wantClass = ordinaryPredecessorC88Exact
		}
		if successorIntent.Request.TargetImageID != successor || successorIntent.Target.WorkerSHA256 != hex.EncodeToString(successorWorkerHash[:]) || successorIntent.Predecessor.CatalogClass != wantClass || !successorIntent.Predecessor.RegistryOpened || successorIntent.Predecessor.RegistryManifestSHA256 != priorHead || successorIntent.Previous == nil || successorIntent.Previous.OperationID != f.previousOperation || successorIntent.Previous.IntentSHA256 != ordinaryDigestHex(priorIntentBytes) || !bytes.Equal(successorIntent.Predecessor.CenterLaunch, priorIntent.Target.CenterLaunch) || !bytes.Equal(successorIntent.Predecessor.ProcessorLaunch, priorIntent.Target.ProcessorLaunch) {
			t.Fatal("successor did not bind the previous managed operation and launch")
		}
		successorHead := query(`select encode(manifest_digest,'hex') from public.app_acl_manifest_head where singleton`)
		if fixtureMode == "from-c88" {
			managedLifecyclePrefix(t, priorLedger, query(ledgerSQL), 4, "migration")
			managedLifecyclePrefix(t, priorManifests, query(manifestsSQL), 1, "manifest")
			if successorHead == priorHead || query(`select coalesce((encode(b.predecessor_manifest,'hex')='`+priorHead+`' and b.current_manifest=h.manifest_digest and m.previous_manifest_digest=b.predecessor_manifest)::text,'false') from record_platform_internal.compose_membership_c92_binding b join public.app_acl_manifest_head h on h.singleton join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest where b.singleton`) != "true" {
				t.Fatal("C92 did not bind its C88 predecessor")
			}
			recoveryAssertC87Ledger(t, ctx, recoveryDatabase(t, f), true, true, true, true, true)
		} else if query(ledgerSQL) != priorLedger || query(manifestsSQL) != priorManifests || successorHead != priorHead {
			t.Fatal("same-contract successor changed signed database history")
		}
		if query(transitionSQL) != priorTransition {
			t.Fatal("successor changed the signed membership transition")
		}
		priorLedger, priorManifests = query(ledgerSQL), query(manifestsSQL)
		for path, before := range authorityFiles {
			if !bytes.Equal(before, coldSuccessorRead(t, path)) {
				t.Fatalf("successor changed signed authority file %s", filepath.Base(path))
			}
		}
		for name, before := range map[string][]byte{"intent.json": priorIntentBytes, "ready.json": priorOpReady, "restoring.json": priorRestoring, "compose-override.yaml": priorOverride, ordinaryManagedInventoryName: priorInventory} {
			if !bytes.Equal(before, coldSuccessorRead(t, filepath.Join(priorOpDir, name))) {
				t.Fatalf("successor changed previous operation %s", name)
			}
		}
		launchDir := filepath.Join(f.work, "data", "center-config")
		if !bytes.Equal(coldSuccessorRead(t, filepath.Join(launchDir, composeCenterBirthLaunchFile)), successorIntent.Target.CenterLaunch) || !bytes.Equal(coldSuccessorRead(t, filepath.Join(launchDir, composeProcessorBirthLaunchFile)), successorIntent.Target.ProcessorLaunch) {
			t.Fatal("successor launch files differ from the sealed target")
		}
		revision, err := strconv.ParseInt(priorLaunchRevision, 10, 64)
		sameLaunch := bytes.Equal(successorIntent.Predecessor.CenterLaunch, successorIntent.Target.CenterLaunch) && bytes.Equal(successorIntent.Predecessor.ProcessorLaunch, successorIntent.Target.ProcessorLaunch)
		if fixtureMode != "from-c88" && !sameLaunch {
			t.Fatal("label-only successor changed the launch bindings")
		}
		wantRevision := revision
		if !sameLaunch {
			wantRevision++
		}
		launchState := query(`select revision::text || '|' || opened::text || '|' || encode(manifest_digest,'hex') || '|' || encode(center_binding,'hex') || '|' || encode(processor_binding,'hex') from record_platform_internal.record_birth_launch_state where singleton`)
		if err != nil || revision != successorIntent.Predecessor.RegistryRevision || launchState != fmt.Sprintf("%d|true|%s|%s|%s", wantRevision, successorHead, hex.EncodeToString(successorIntent.Target.CenterLaunch), hex.EncodeToString(successorIntent.Target.ProcessorLaunch)) {
			t.Fatal("successor launch registry does not bind its sealed launch and expected revision")
		}
		successorLaunchState = launchState
		policy := coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/settings/record-trash", nil, nil))
		for _, field := range []string{"version", "retention_days", "capacity_bytes", "status", "first_enabled_at", "next_expiry_at"} {
			if policy[field] != priorPolicy[field] {
				t.Fatalf("successor changed saved trash policy %s", field)
			}
		}
		root := coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/records/"+predecessorRecord, nil, nil))
		current, ok := root["current"].(map[string]any)
		if !ok || coldString(t, current, "body_markdown") != predecessorBody || !bytes.Equal(f.requestHTTP(t, 200, "GET", "/api/attachments/"+predecessorAttachment+"/content", nil, nil), predecessorContent) || recoverySystemID(t, ctx, recoveryDatabase(t, f)) != predecessorDatabase || !bytes.Equal(predecessorNamespace, coldSuccessorRead(t, filepath.Join(f.work, "data", "attachments", ".houfeng-local-namespace"))) {
			t.Fatal("successor changed predecessor data, database or namespace")
		}
		managedLifecycleAgent(t, f, successorSession, successorToken, successorQueue)
	}
	if sum := sha256.Sum256(f.requestHTTP(t, 200, "GET", "/api/attachments/"+attachment+"/content", nil, nil)); hex.EncodeToString(sum[:]) != attachmentHash {
		t.Fatal("successor could not read the attachment processed during handoff")
	}
	if !bytes.Equal(admission, coldSuccessorRead(t, admissionPath)) {
		t.Fatal("same-boot successor changed the admission chain")
	}
	ready := coldSuccessorRead(t, filepath.Join(f.work, "maintenance", "ordinary-boot", "ready.json"))
	var gate struct {
		Version         int    `json:"version"`
		OperationID     string `json:"operation_id"`
		DeploymentID    string `json:"deployment_id"`
		AdmissionSHA256 string `json:"admission_sha256"`
	}
	var previousGate struct {
		Version         int    `json:"version"`
		OperationID     string `json:"operation_id"`
		DeploymentID    string `json:"deployment_id"`
		AdmissionSHA256 string `json:"admission_sha256"`
	}
	digest := sha256.Sum256(admission)
	if bytes.Equal(priorReady, ready) || json.Unmarshal(priorReady, &previousGate) != nil || json.Unmarshal(ready, &gate) != nil || previousGate.Version != 1 || previousGate.OperationID != f.previousOperation || previousGate.DeploymentID == "" || gate.Version != 1 || gate.OperationID != f.operation || gate.DeploymentID != previousGate.DeploymentID || previousGate.AdmissionSHA256 != hex.EncodeToString(digest[:]) || gate.AdmissionSHA256 != hex.EncodeToString(digest[:]) {
		t.Fatal("successor ready gate does not bind the current operation and admission")
	}
	coldCommand(t, ctx, f.admin, "deploy-local-boot", "--project-directory", f.work)
	if !bytes.Equal(ready, coldSuccessorRead(t, filepath.Join(f.work, "maintenance", "ordinary-boot", "ready.json"))) || !bytes.Equal(admission, coldSuccessorRead(t, admissionPath)) {
		t.Fatal("same-boot successor restart changed its admission or ready gate")
	}
	if lifecycle || fixtureMode == "managed-c87" {
		successorIntent := f.coldIntent(t)
		live, err := ordinaryCaptureManagedInventory(ctx, successorIntent)
		if err != nil {
			t.Fatalf("capture successor inventory: %v", err)
		}
		liveIDs := ordinaryManagedInventoryIDs(live)
		if actual := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{.Image}}", liveIDs["clamav"]))); actual != strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "image", "inspect", "--format", "{{.Id}}", "clamav/clamav:1.4.7"))) {
			t.Fatal("managed successor did not select the current scanner image")
		}
		for _, service := range []string{"houfeng", "houfeng-record-authority", "houfeng-content-processor", "houfeng-record-deletion-worker"} {
			if restarts := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{.RestartCount}}", liveIDs[service]))); restarts != "0" {
				t.Fatalf("managed successor %s restarted %s times during startup", service, restarts)
			}
			if liveIDs[service] == "" || strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{.Image}}", liveIDs[service]))) != successor {
				t.Fatalf("successor %s does not use the selected image", service)
			}
		}
		if !lifecycle {
			return
		}
		states := make(map[string]string, len(liveIDs))
		for service, id := range liveIDs {
			states[service] = strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", `{{.State.StartedAt}} {{.RestartCount}}`, id)))
		}
		beforePostmaster := postmaster()
		f.coldRunUpgradeWithSuccess(t, ctx, "managed-exact-request-replay")
		replayed, err := ordinaryCaptureManagedInventory(ctx, successorIntent)
		if err != nil {
			t.Fatalf("capture replay inventory: %v", err)
		}
		replayIDs := ordinaryManagedInventoryIDs(replayed)
		if len(liveIDs) != len(replayIDs) || beforePostmaster == "" || postmaster() != beforePostmaster || query(ledgerSQL) != priorLedger || query(manifestsSQL) != priorManifests || query(transitionSQL) != priorTransition || query(`select revision::text || '|' || opened::text || '|' || encode(manifest_digest,'hex') || '|' || encode(center_binding,'hex') || '|' || encode(processor_binding,'hex') from record_platform_internal.record_birth_launch_state where singleton`) != successorLaunchState || !bytes.Equal(ready, coldSuccessorRead(t, readyPath)) || !bytes.Equal(admission, coldSuccessorRead(t, admissionPath)) {
			t.Fatal("exact request replay changed managed state or database history")
		}
		for service, id := range liveIDs {
			if id == "" || replayIDs[service] != id || strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", `{{.State.StartedAt}} {{.RestartCount}}`, id))) != states[service] {
				t.Fatalf("exact request replay recreated or restarted %s", service)
			}
		}
		t.Logf("PASS %s managed successor inheritance and exact replay", fixtureMode)
	}
}

// VM state includes a session cookie and TLS key. It must remain on the
// disposable guest in a root-private directory, never in shared test logs.
const managedBootVMStatePath = "/root/fixture-evidence/managed-local-boot-vm.json"

type managedBootVMState struct {
	Project, Work, Admin, Origin, Subject, Attachment, AttachmentSHA256      string
	DatabaseID, DatabaseIdentity, AttachmentDeviceInode, DatabaseDeviceInode string
	Certificate, PrivateKey                                                  []byte
	Cookies                                                                  []*http.Cookie
	Admission, Ready                                                         []byte
	Operation, CutAttachment, CutAttachmentSHA256                            string
	Inventory                                                                []byte
	InventoryIDs                                                             map[string]string
}

func managedBootVMUpload(t *testing.T, f *ordinaryColdFixture, subject, contentSeed string, beforeProcessing func(string)) (string, string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, len(contentSeed), 2))
	for i := range contentSeed {
		img.SetRGBA(i, 0, color.RGBA{R: contentSeed[i], G: 0x91, B: 0x40, A: 0xff})
	}
	var content bytes.Buffer
	if err := png.Encode(&content, img); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(content.Bytes())
	draft := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/record-drafts", map[string]any{"payload": f.payload(subject, "# Managed boot fixture\n", []string{})}, nil))
	draftID := coldString(t, draft, "draft_id")
	upload := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/attachment-uploads", map[string]any{"draft_id": draftID, "display_name": "managed-boot.png", "media_type": "image/png", "declared_size_bytes": content.Len()}, nil))
	uploadID, attachment := coldString(t, upload, "upload_id"), coldString(t, upload, "attachment_id")
	f.requestHTTP(t, 200, "PUT", "/api/attachment-uploads/"+uploadID+"/content", content.Bytes(), map[string]string{"Content-Type": "application/octet-stream", "X-Houfeng-Draft-ID": draftID, "X-Content-SHA256": hex.EncodeToString(digest[:])})
	f.requestHTTP(t, 202, "POST", "/api/attachment-uploads/"+uploadID+"/complete", map[string]any{"draft_id": draftID}, nil)
	if beforeProcessing != nil {
		beforeProcessing(attachment)
	}
	deadline := time.Now().Add(3 * time.Minute)
	for {
		metadata := coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/attachments/"+attachment, nil, nil))
		state := coldString(t, metadata, "state")
		if state == "available" {
			if metadata["preview_available"] != true {
				t.Fatal("processor did not produce the attachment preview")
			}
			break
		}
		if state == "rejected" || state == "expired" || time.Now().After(deadline) {
			t.Fatalf("processor did not complete: %s", state)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !bytes.Equal(f.requestHTTP(t, 200, "GET", "/api/attachments/"+attachment+"/content", nil, nil), content.Bytes()) {
		t.Fatal("uploaded attachment bytes differ")
	}
	return attachment, hex.EncodeToString(digest[:])
}

func ordinaryManagedTestAttachmentID(id string) bool {
	return id != "" && strings.Trim(id, "abcdefghijklmnopqrstuvwxyz0123456789_") == ""
}

func managedBootVMDeviceInode(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatal("filesystem identity unavailable")
	}
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino)
}

func managedBootVMDatabaseIdentity(t *testing.T, ctx context.Context, id string) string {
	t.Helper()
	return strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", id, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", "select system_identifier::text || '|' || (select oid::text from pg_database where datname=current_database()) from pg_control_system()")))
}

func managedBootVMSyncEvidence(t *testing.T) {
	t.Helper()
	dir, err := os.Open(filepath.Dir(managedBootVMStatePath))
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.Sync(); err != nil {
		_ = dir.Close()
		t.Fatal(err)
	}
	if err := dir.Close(); err != nil {
		t.Fatal(err)
	}
}

// Check the sealed operation independently of runtime receipt history. Every
// selected container must still be the exact Docker object recorded at the cut.
func managedBootVMInventory(t *testing.T, f *ordinaryColdFixture, expected []byte, expectedIDs map[string]string) ([]byte, map[string]string) {
	t.Helper()
	op := filepath.Join(f.work, "maintenance", "ordinary-operations", f.operation)
	path := filepath.Join(op, ordinaryManagedInventoryName)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o440 {
		t.Fatal("managed inventory is not a protected regular file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 || stat.Gid != 10001 || stat.Nlink != 1 {
		t.Fatal("managed inventory ownership or link count changed")
	}
	body := coldSuccessorRead(t, path)
	var record ordinaryManagedInventoryRecord
	intent := coldSuccessorRead(t, filepath.Join(op, "intent.json"))
	var selected ordinaryUpgradeIntent
	if json.Unmarshal(intent, &selected) != nil {
		t.Fatal("invalid managed intent")
	}
	services := ordinarySelectedManagedServices(selected)
	if json.Unmarshal(body, &record) != nil || record.Version != 1 || record.OperationID != f.operation || record.IntentSHA256 != ordinaryDigestHex(intent) || record.Inventory.Version != 1 || len(record.Inventory.Containers) != len(services) || (expected != nil && !bytes.Equal(body, expected)) {
		t.Fatal("sealed managed inventory bytes or operation binding changed")
	}
	ids := ordinaryManagedInventoryIDs(&record.Inventory)
	if len(ids) != len(services) {
		t.Fatal("managed inventory does not contain the selected services")
	}
	seen := make(map[string]bool, len(services))
	for _, service := range services {
		id := ids[service]
		if !fenceID.MatchString(id) || seen[id] || (expectedIDs != nil && expectedIDs[service] != id) {
			t.Fatalf("managed inventory identity changed for %s", service)
		}
		seen[id] = true
		live, inspectErr := fenceInspect(f.ctx, id)
		if inspectErr != nil || live.anchor.ID != id || live.anchor.Project != f.project || live.anchor.Service != service || live.anchor.WorkingDirectory != f.work {
			t.Fatalf("recorded %s container no longer exists with its original identity", service)
		}
	}
	managedBootVMNoRuntimeHistory(t, op)
	return body, ids
}

func managedBootVMNoRuntimeHistory(t *testing.T, op string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(op, "runtime-*.json"))
	if err != nil || len(files) != 0 {
		t.Fatal("unexpected historical runtime proof")
	}
}

// This deliberately stays alive after preparing the guest. The VM reboot ends
// the process without Go cleanup, leaving only this fixture's resources for the
// next boot. The fixture's own deadline invokes cleanup; signals may not.
func TestManagedLocalBootVMPrepare(t *testing.T) {
	if os.Getenv("HOUFENG_MANAGED_LOCAL_BOOT_VM_PREPARE") != "1" {
		t.Skip("requires an explicitly authorized disposable Linux VM")
	}
	old := os.Getenv("HOUFENG_MANAGED_LOCAL_BOOT_VM_PREDECESSOR_IMAGE")
	target := os.Getenv("HOUFENG_ORDINARY_COLD_TARGET_BASE_IMAGE")
	if os.Geteuid() != 0 || !strings.HasPrefix(old, "sha256:") || !strings.HasPrefix(target, "sha256:") || old == target {
		t.Fatal("requires root and distinct locally present predecessor and target image IDs")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	f := newOrdinaryColdFixtureMode(t, ctx, old, target, "host")
	defer f.proxy.Close()
	f.login(t)
	subject := coldString(t, coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "managed boot VM fixture", "lifecycle_status": "active"}, nil)), "vps_id")
	attachment, attachmentHash := managedBootVMUpload(t, f, subject, "before-managed-reboot", nil)
	request := bytes.TrimSuffix(coldSuccessorRead(t, f.request), []byte("\n"))
	if !bytes.HasSuffix(request, []byte("}")) {
		t.Fatal("invalid cold fixture request")
	}
	request = append(request[:len(request)-1], []byte(",\"managed_local_boot\":true}\n")...)
	coldWrite(t, f.request, request, 0o600)
	f.admin = filepath.Join(f.work, "target-admin")
	f.coldCutBeforeRetry(t, "managed-runtime", func() {
		f.waitHTTP(t)
		f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
		if got := sha256.Sum256(f.requestHTTP(t, 200, "GET", "/api/attachments/"+attachment+"/content", nil, nil)); hex.EncodeToString(got[:]) != attachmentHash {
			t.Fatal("pre-upgrade attachment changed at the interrupted runtime boundary")
		}
		cutAttachment, cutAttachmentHash := managedBootVMUpload(t, f, subject, "after-managed-runtime-cut", nil)
		inventory, inventoryIDs := managedBootVMInventory(t, f, nil, nil)
		var err error
		var coldRequest struct {
			DatabaseContainerID string `json:"database_container_id"`
		}
		if json.Unmarshal(request, &coldRequest) != nil || coldRequest.DatabaseContainerID == "" {
			t.Fatal("missing database identity")
		}
		cert := f.proxy.TLS.Certificates[0]
		key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
		if err != nil {
			t.Fatal(err)
		}
		var certPEM []byte
		for _, der := range cert.Certificate {
			certPEM = append(certPEM, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
		}
		origin, err := url.Parse(f.origin)
		if err != nil {
			t.Fatal(err)
		}
		state := managedBootVMState{
			Project: f.project, Work: f.work, Admin: f.admin, Origin: f.origin,
			Subject: subject, Attachment: attachment, AttachmentSHA256: attachmentHash,
			DatabaseID:            coldRequest.DatabaseContainerID,
			DatabaseIdentity:      managedBootVMDatabaseIdentity(t, ctx, coldRequest.DatabaseContainerID),
			AttachmentDeviceInode: managedBootVMDeviceInode(t, filepath.Join(f.work, "data/attachments")),
			DatabaseDeviceInode:   managedBootVMDeviceInode(t, filepath.Join(f.work, "data/postgres")),
			Certificate:           certPEM, PrivateKey: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}),
			Cookies: f.client.Jar.Cookies(origin), Admission: coldSuccessorRead(t, filepath.Join(f.work, "maintenance/ordinary-boot/admission.json")),
			Ready:     coldSuccessorRead(t, filepath.Join(f.work, "maintenance/ordinary-boot/ready.json")),
			Operation: f.operation, CutAttachment: cutAttachment, CutAttachmentSHA256: cutAttachmentHash,
			Inventory: inventory, InventoryIDs: inventoryIDs,
		}
		if len(state.Cookies) == 0 {
			t.Fatal("no existing authenticated session")
		}
		body, err := json.Marshal(state)
		if err != nil {
			t.Fatal(err)
		}
		initial := managedBootVMStatePath + ".initial"
		file, err := os.OpenFile(initial, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = file.Write(append(body, '\n')); err != nil {
			t.Fatal(err)
		}
		if err = file.Sync(); err != nil {
			t.Fatal(err)
		}
		if err = file.Close(); err != nil {
			t.Fatal(err)
		}
		if err = os.Link(initial, managedBootVMStatePath); err != nil {
			t.Fatal(err)
		}
		if err = os.Remove(initial); err != nil {
			t.Fatal(err)
		}
		managedBootVMSyncEvidence(t)
		t.Log("VM fixture enrolled; protected state is ready for systemd installation and actual reboot")
	})
	<-ctx.Done()
	t.Fatal("VM was not rebooted before fixture deadline")
}

// Run once after each actual VM boot, with the source fixture state retained.
// Each successful invocation advances the stored admission witness by one boot.
func TestManagedLocalBootVMVerify(t *testing.T) {
	if os.Getenv("HOUFENG_MANAGED_LOCAL_BOOT_VM_VERIFY") != "1" {
		t.Skip("requires the explicitly prepared disposable Linux VM")
	}
	if os.Geteuid() != 0 {
		t.Fatal("VM verification requires root")
	}
	var state managedBootVMState
	if err := json.Unmarshal(coldSuccessorRead(t, managedBootVMStatePath), &state); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	if !filepath.IsAbs(state.Work) || filepath.Clean(state.Work) != state.Work {
		t.Fatal("VM project directory is not an absolute canonical path")
	}
	unit := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/systemd-escape", "--path", "--template=houfeng-local-boot@.service", state.Work)))
	coldCommand(t, ctx, "/usr/bin/systemctl", "is-active", "--quiet", unit)
	execStart := string(coldCommand(t, ctx, "/usr/bin/systemctl", "show", "--property=ExecStart", "--value", unit))
	if !strings.Contains(execStart, "deploy-local-boot --project-directory "+state.Work) {
		t.Fatal("systemd did not pass the absolute project directory")
	}
	cert, err := tls.X509KeyPair(state.Certificate, state.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	origin, err := url.Parse(state.Origin)
	if err != nil {
		t.Fatal(err)
	}
	upstream, _ := url.Parse("http://127.0.0.1:16001")
	proxy := httptest.NewUnstartedServer(httputil.NewSingleHostReverseProxy(upstream))
	proxy.Listener.Close()
	proxy.Listener, err = net.Listen("tcp", origin.Host)
	if err != nil {
		t.Fatal(err)
	}
	proxy.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	proxy.StartTLS()
	defer proxy.Close()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(state.Certificate) {
		t.Fatal("invalid fixture certificate")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	jar.SetCookies(origin, state.Cookies)
	f := &ordinaryColdFixture{ctx: ctx, work: state.Work, project: state.Project, operation: state.Operation, origin: state.Origin, client: &http.Client{Jar: jar, Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}}
	if state.Operation == "" || len(state.Inventory) == 0 || len(state.InventoryIDs) != len(ordinarySelectedManagedServices(f.coldIntent(t))) || state.CutAttachment == "" || state.CutAttachmentSHA256 == "" {
		t.Fatal("VM state lacks the interrupted managed runtime witness")
	}
	managedBootVMInventory(t, f, state.Inventory, state.InventoryIDs)
	// Check the boot gate before waiting for writers: their Docker restarts may
	// still be backing off while the one-shot publisher completes.
	admission := coldSuccessorRead(t, filepath.Join(state.Work, "maintenance/ordinary-boot/admission.json"))
	ready := coldSuccessorRead(t, filepath.Join(state.Work, "maintenance/ordinary-boot/ready.json"))
	var before, after managedBootReceipt
	var priorGate, gate struct {
		Version         int    `json:"version"`
		OperationID     string `json:"operation_id"`
		DeploymentID    string `json:"deployment_id"`
		AdmissionSHA256 string `json:"admission_sha256"`
	}
	bootID := strings.TrimSpace(string(coldSuccessorRead(t, "/proc/sys/kernel/random/boot_id")))
	digestAdmission := sha256.Sum256(admission)
	if json.Unmarshal(state.Admission, &before) != nil || json.Unmarshal(admission, &after) != nil || json.Unmarshal(state.Ready, &priorGate) != nil || json.Unmarshal(ready, &gate) != nil || after.Version != 1 || after.CurrentBootID != bootID || after.CurrentBootID == before.CurrentBootID || after.OriginalBootID != before.OriginalBootID || after.MarkerSHA256 != before.MarkerSHA256 || after.NamespaceID != before.NamespaceID || after.IncarnationID != before.IncarnationID || after.RequestID != before.RequestID || gate.Version != 1 || gate.OperationID == "" || gate.OperationID != priorGate.OperationID || gate.DeploymentID == "" || gate.DeploymentID != priorGate.DeploymentID || gate.AdmissionSHA256 != hex.EncodeToString(digestAdmission[:]) {
		t.Fatal("boot gate or physical namespace identities do not match the actual boot")
	}
	f.waitHTTP(t)
	f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	content := f.requestHTTP(t, 200, "GET", "/api/attachments/"+state.Attachment+"/content", nil, nil)
	digest := sha256.Sum256(content)
	if hex.EncodeToString(digest[:]) != state.AttachmentSHA256 {
		t.Fatal("pre-boot attachment bytes changed")
	}
	cutContent := f.requestHTTP(t, 200, "GET", "/api/attachments/"+state.CutAttachment+"/content", nil, nil)
	cutDigest := sha256.Sum256(cutContent)
	if hex.EncodeToString(cutDigest[:]) != state.CutAttachmentSHA256 {
		t.Fatal("post-cut attachment bytes changed")
	}
	newAttachment, newHash := managedBootVMUpload(t, f, state.Subject, bootID, nil)
	if newHash == state.AttachmentSHA256 || newHash == state.CutAttachmentSHA256 {
		t.Fatal("post-boot upload reused earlier attachment bytes")
	}
	if !ordinaryManagedTestAttachmentID(newAttachment) {
		t.Fatal("unexpected attachment identity")
	}
	worker := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", state.DatabaseID, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", "SELECT processor_state || '|' || result_owner_id FROM public.attachment_processor_jobs WHERE attachment_id='"+newAttachment+"'")))
	if worker != "succeeded|compose-processor" {
		t.Fatalf("fresh attachment worker result %q", worker)
	}
	if managedBootVMDatabaseIdentity(t, ctx, state.DatabaseID) != state.DatabaseIdentity || managedBootVMDeviceInode(t, filepath.Join(state.Work, "data/attachments")) != state.AttachmentDeviceInode || managedBootVMDeviceInode(t, filepath.Join(state.Work, "data/postgres")) != state.DatabaseDeviceInode {
		t.Fatal("database or physical bind identity changed")
	}
	managedBootVMInventory(t, f, state.Inventory, state.InventoryIDs)
	// HTTP and a fresh job can succeed before Docker's next health sample.
	healthDeadline, cancelHealth := context.WithTimeout(ctx, 30*time.Second)
	defer cancelHealth()
	healthTick := time.NewTicker(500 * time.Millisecond)
	defer healthTick.Stop()
	for _, service := range []string{"houfeng-record-authority", "houfeng"} {
		for {
			_, health, err := ordinaryRuntimePIDAndHealth(healthDeadline, state.InventoryIDs[service])
			if err == nil && health == "healthy" {
				break
			}
			select {
			case <-healthDeadline.Done():
				t.Fatalf("%s did not report healthy after boot: %q (%v)", service, health, err)
			case <-healthTick.C:
			}
		}
	}
	intent := f.coldIntent(t)
	processes, err := ordinaryVerifySelectedProcesses(ctx, intent)
	processCount := 3
	if intent.Target.WorkerSHA256 != "" {
		processCount++
	}
	if err != nil || len(processes) != processCount {
		t.Fatal("selected target processes are not observable after boot")
	}
	for _, process := range processes {
		if state.InventoryIDs[process.Service] != process.ContainerID {
			t.Fatal("running process differs from the sealed managed inventory")
		}
		if restarts := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{.RestartCount}}", process.ContainerID))); restarts != "0" {
			t.Fatalf("%s restarted %s times during managed VM boot", process.Service, restarts)
		}
	}
	state.Admission, state.Ready = admission, ready
	body, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	temp := managedBootVMStatePath + ".next"
	file, err := os.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = file.Write(append(body, '\n')); err != nil {
		t.Fatal(err)
	}
	if err = file.Sync(); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(temp, managedBootVMStatePath); err != nil {
		t.Fatal(err)
	}
	managedBootVMSyncEvidence(t)
}

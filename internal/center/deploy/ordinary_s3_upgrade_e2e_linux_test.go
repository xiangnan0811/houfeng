//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"houfeng/internal/center/recordauthority"
)

const ordinaryS3ColdMinIOImage = "minio/minio:RELEASE.2024-12-18T13-15-44Z"

// ordinaryS3ColdFixtureEnvironment starts a private MinIO before the retained
// Compose recipe is launched. The published address is only the nested Docker
// host's bridge gateway; no external service or credentials are used.
func ordinaryS3ColdFixtureEnvironment(t *testing.T, f *ordinaryColdFixture) string {
	t.Helper()
	gateway := strings.TrimSpace(string(coldCommand(t, f.ctx, "/usr/bin/docker", "network", "inspect", "--format", `{{range .IPAM.Config}}{{.Gateway}}{{end}}`, "bridge")))
	if ip := net.ParseIP(gateway); ip == nil || ip.To4() == nil || !ip.IsPrivate() {
		t.Fatal("nested Docker bridge has no private IPv4 gateway")
	}
	network := f.project + "-minio"
	label := "com.houfeng.fixture=" + f.project
	coldCommand(t, f.ctx, "/usr/bin/docker", "network", "create", "--label", label, network)
	access := "hf" + coldRandom(t, 12)
	secret := coldRandom(t, 24)
	id := strings.TrimSpace(string(coldCommand(t, f.ctx, "/usr/bin/docker", "run", "--detach", "--pull=never", "--name", f.project+"-minio", "--label", label, "--network", network, "--publish", net.JoinHostPort(gateway, "")+":9000", "--env", "MINIO_ROOT_USER="+access, "--env", "MINIO_ROOT_PASSWORD="+secret, ordinaryS3ColdMinIOImage, "server", "/data", "--address", ":9000")))
	endpoint := strings.TrimSpace(string(coldCommand(t, f.ctx, "/usr/bin/docker", "port", id, "9000/tcp")))
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil || host != gateway || port == "" {
		t.Fatal("MinIO did not bind the nested private gateway")
	}
	client, err := minio.New(endpoint, &minio.Options{Creds: credentials.NewStaticV4(access, secret, ""), Secure: false})
	if err != nil {
		t.Fatal("cannot initialize isolated MinIO client")
	}
	bucket := "houfeng-" + coldRandom(t, 8)
	readyCtx, cancel := context.WithTimeout(f.ctx, 2*time.Minute)
	defer cancel()
	for {
		exists, lookupErr := client.BucketExists(readyCtx, bucket)
		if lookupErr == nil {
			if !exists {
				if err := client.MakeBucket(readyCtx, bucket, minio.MakeBucketOptions{}); err != nil {
					t.Fatal("cannot create isolated MinIO bucket")
				}
			}
			break
		}
		select {
		case <-readyCtx.Done():
			t.Fatal("isolated MinIO did not become ready")
		case <-time.After(250 * time.Millisecond):
		}
	}
	if client.EnableVersioning(readyCtx, bucket) != nil {
		t.Fatal("cannot enable isolated MinIO bucket versioning")
	}
	versioning, err := client.GetBucketVersioning(readyCtx, bucket)
	if err != nil || !versioning.Enabled() {
		t.Fatal("isolated MinIO bucket is not versioned")
	}
	for name, value := range map[string]string{"access-key": access, "secret-key": secret} {
		path := filepath.Join(f.work, "optional-secrets", "s3", name)
		coldWrite(t, path, []byte(value), 0o400)
		if err := os.Chown(path, 10001, 10001); err != nil {
			t.Fatal("cannot prepare private MinIO fixture secret")
		}
	}
	return fmt.Sprintf("HOUFENG_PORTABILITY_ENABLED=true\nHOUFENG_ATTACHMENT_BLOB_BACKEND=s3\nHOUFENG_ATTACHMENT_S3_ENDPOINT=%s\nHOUFENG_ATTACHMENT_S3_BUCKET=%s\nHOUFENG_ATTACHMENT_S3_SECURE=false\nHOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE=/run/houfeng/optional-secrets/s3/access-key\nHOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE=/run/houfeng/optional-secrets/s3/secret-key\n", endpoint, bucket)
}

// TestOrdinaryS3ColdUpgradeE2E exercises the real direct-S3 C84 predecessor,
// signed cold controller and current worker in the isolated nested Docker host.
func TestOrdinaryS3ColdUpgradeE2E(t *testing.T) {
	if os.Getenv("HOUFENG_ORDINARY_COLD_E2E") != "1" || os.Getenv("HOUFENG_S3_C87_FIXTURE") != "1" {
		t.Skip("requires the isolated ordinary S3 cold-upgrade fixture")
	}
	old := os.Getenv("HOUFENG_MANAGED_LOCAL_BOOT_VM_PREDECESSOR_IMAGE")
	target := os.Getenv("HOUFENG_ORDINARY_COLD_TARGET_BASE_IMAGE")
	if os.Geteuid() != 0 || old != "sha256:b045625bb3ad5e6819877105e5390f27120f56284b07d2f9a8eef1c95bb7a235" || !strings.HasPrefix(target, "sha256:") || target == old || os.Getenv("HOUFENG_ORDINARY_COLD_BASE_RECIPE") == "" {
		t.Fatal("requires the pinned C85-capable predecessor, retained recipe and distinct target image")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	f := newOrdinaryColdFixtureMode(t, ctx, old, target, "network")
	defer f.proxy.Close()
	if !f.targetC87 || !f.targetWorker {
		t.Fatal("target is not the worker-capable C87 image")
	}
	var predecessor ordinaryTargetContract
	if err := json.Unmarshal(f.probeContract(t, filepath.Join(f.work, "released-admin")), &predecessor); err != nil || predecessor.SchemaVersion != 85 || predecessor.SourceIdentitySHA256 != restoreHistoricalC85Contract {
		t.Fatal("predecessor image does not expose the pinned C85 image contract")
	}
	var predecessorStorage ordinaryAttachmentStorage
	for _, service := range []string{"houfeng", "houfeng-content-processor"} {
		ids := strings.Fields(string(f.compose(t, "ps", "--quiet", service)))
		if len(ids) != 1 {
			t.Fatalf("predecessor %s is not running", service)
		}
		storage, err := ordinaryReadAttachmentStorage(ctx, ids[0])
		if err != nil || storage.backend != "s3" || (service != "houfeng" && storage != predecessorStorage) {
			t.Fatal("predecessor processes do not share the isolated S3 configuration")
		}
		predecessorStorage = storage
	}
	db := recoveryDatabase(t, f)
	query := func(sql string) string {
		t.Helper()
		return strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, sql)))
	}
	const ledgerSQL = `select coalesce(jsonb_agg(to_jsonb(m) order by m.name collate "C"),'[]'::jsonb)::text from public.schema_migrations m`
	const manifestsSQL = `select coalesce(jsonb_agg(to_jsonb(m) order by m.manifest_revision),'[]'::jsonb)::text from public.app_acl_manifest_revisions m`
	const transitionSQL = `select coalesce((select to_jsonb(t)::text from record_platform_internal.compose_membership_transition t where t.singleton),'null')`
	if query(`select count(*) filter(where name='0084_compose_source_membership.sql')::text || '|' || count(*) filter(where name >= '0085' collate "C")::text from public.schema_migrations`) != "1|0" {
		t.Fatal("direct S3 predecessor is not the C84 migration ledger")
	}
	originalLedger, originalManifests, originalTransition := query(ledgerSQL), query(manifestsSQL), query(transitionSQL)
	originalHead := query(`select encode(manifest_digest,'hex') from public.app_acl_manifest_head where singleton`)
	if len(originalHead) != 64 || originalTransition == "null" || f.coldRotationFacts(t) != "2|0" {
		t.Fatal("direct S3 predecessor lacks its signed membership transition")
	}
	root := filepath.Join(f.work, "data", "records-authority")
	state, err := recordauthority.LoadComposeState(root)
	if err != nil || state.MembershipVersion != 2 || state.MembershipRotation == nil || recordauthority.VerifyActivationReceipt(root, state) != nil || recordauthority.VerifyMembershipRotationReceipt(root, state) != nil {
		t.Fatal("direct S3 predecessor authority chain is invalid")
	}
	authorityFiles := map[string][]byte{}
	for _, name := range []string{"activation-ledger.jsonl", "activation-receipt.json", "membership-successor.json", "membership-rotation-receipt.json"} {
		path := filepath.Join(root, "private", name)
		authorityFiles[path] = coldSuccessorRead(t, path)
	}
	workerSecret := filepath.Join(f.work, "data", "secrets", "deletion-worker", "houfeng_record_deletion_worker_password")
	if _, err := os.Lstat(workerSecret); !os.IsNotExist(err) {
		t.Fatal("dormant S3 predecessor unexpectedly staged the worker password")
	}
	f.login(t)
	actor := coldString(t, coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)), "user_id")
	subject := coldString(t, coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "S3 cold fixture source", "lifecycle_status": "active"}, nil)), "vps_id")
	content := "# S3 predecessor content\n" + coldRandom(t, 16)
	record, _, _, attachment, attachmentBytes := recoveryCreateRecordWithUpload(t, f, subject, content, "s3-c84-c87", "s3-c84-c87", true, "s3")
	cleanDraft := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/record-drafts", map[string]any{"payload": f.payload(subject, "# Old record without retained upload evidence", []string{})}, nil))
	cleanRecord := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/records", map[string]any{"draft_id": coldString(t, cleanDraft, "draft_id"), "draft_etag": coldString(t, cleanDraft, "etag")}, map[string]string{"Idempotency-Key": "s3-cutover-empty"}))
	cleanRecordID := coldString(t, cleanRecord, "record_id")
	cleanCurrent := coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/records/"+cleanRecordID, nil, nil))
	discarded := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/record-drafts", map[string]any{"record_id": cleanRecordID, "base_revision_id": coldString(t, cleanCurrent, "current_revision_id"), "payload": f.payload(subject, "# Discarded old edit", []string{})}, nil))
	f.requestHTTP(t, 204, "DELETE", "/api/record-drafts/"+coldString(t, discarded, "draft_id"), nil, nil)
	standalone := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/record-drafts", map[string]any{"payload": f.payload(subject, "# Old standalone draft without attachments", []string{})}, nil))
	standaloneID := coldString(t, standalone, "draft_id")
	_, legacyDraft, legacyUpload, legacyAttachment, legacyBytes := recoveryCreateRecordWithUpload(t, f, subject, "# S3 legacy replay", "s3-legacy-replay", "s3-legacy-replay", false, "s3")
	legacyKey := query(`select coalesce(temporary_object_key,'') from public.attachment_uploads where upload_id='` + legacyUpload + `' and transport_kind='s3'`)
	if !strings.HasPrefix(legacyKey, "temporary/") {
		t.Fatal("predecessor upload did not retain its temporary S3 key")
	}
	beforeSystemID := recoverySystemID(t, ctx, db)
	if f.targetC88 {
		envPath := filepath.Join(f.work, ".env")
		originalEnv := coldSuccessorRead(t, envPath)
		originalRequest := coldSuccessorRead(t, f.request)
		originalOperation := f.operation
		var changedRequest ordinaryUpgradeRequest
		if json.Unmarshal(originalRequest, &changedRequest) != nil {
			t.Fatal("invalid S3 cold-upgrade request")
		}
		f.operation = "wrongstorage" + coldRandom(t, 8)
		changedRequest.OperationID = f.operation
		changedBody, err := json.Marshal(changedRequest)
		if err != nil {
			t.Fatal(err)
		}
		coldWrite(t, f.request, append(changedBody, '\n'), 0o600)
		coldWrite(t, envPath, append(bytes.Clone(originalEnv), []byte("\nHOUFENG_ATTACHMENT_S3_BUCKET=wrong-storage\n")...), 0o600)
		f.coldAssertPreflightRefusal(t, "predecessor-storage", f.coldStackSnapshot(t))
		f.operation = originalOperation
		coldWrite(t, envPath, originalEnv, 0o600)
		coldWrite(t, f.request, originalRequest, 0o600)
	}
	f.coldRunUpgradeWithSuccess(t, ctx, "s3-c84-c87")
	f.waitHTTP(t)
	intent := f.coldIntent(t)
	if intent.Predecessor.CatalogClass != ordinaryPredecessorC84Exact || !intent.Predecessor.RegistryOpened || intent.Predecessor.CatalogManifestSHA256 != originalHead || intent.ManagedBoot != nil || intent.LocalBootContinuity.Valid() {
		t.Fatal("C87 transition did not pin the ordinary C84 predecessor")
	}
	if query(transitionSQL) != originalTransition || recoverySystemID(t, ctx, db) != beforeSystemID {
		t.Fatal("upgrade changed the signed predecessor transition or physical database")
	}
	for path, original := range authorityFiles {
		if !bytes.Equal(original, coldSuccessorRead(t, path)) {
			t.Fatalf("upgrade changed signed predecessor file %s", filepath.Base(path))
		}
	}
	var oldLedger, newLedger, oldManifests, newManifests []json.RawMessage
	newLedgerText, newManifestText := query(ledgerSQL), query(manifestsSQL)
	addedMigrations := 2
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
	if json.Unmarshal([]byte(originalLedger), &oldLedger) != nil || json.Unmarshal([]byte(newLedgerText), &newLedger) != nil || json.Unmarshal([]byte(originalManifests), &oldManifests) != nil || json.Unmarshal([]byte(newManifestText), &newManifests) != nil || len(newLedger) != len(oldLedger)+addedMigrations || len(newManifests) != len(oldManifests)+1 {
		t.Fatal("C84 transition did not append the expected migrations and manifest")
	}
	for i := range oldLedger {
		if !bytes.Equal(oldLedger[i], newLedger[i]) {
			t.Fatal("upgrade changed predecessor migration history")
		}
	}
	for i := range oldManifests {
		if !bytes.Equal(oldManifests[i], newManifests[i]) {
			t.Fatal("upgrade changed predecessor manifest history")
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
		t.Fatal("binding does not retain the signed C84 predecessor")
	}
	recoveryAssertC87Ledger(t, ctx, db, f.targetC88, f.targetC89, f.targetC90, f.targetC91, f.targetC92)
	info, err := os.Lstat(workerSecret)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o040 {
		t.Fatal("C87 S3 worker password was not privately staged")
	}
	secretStat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || secretStat.Uid != 10002 || secretStat.Gid != 10001 || secretStat.Nlink != 1 {
		t.Fatal("C87 S3 worker password has incorrect ownership or links")
	}
	var request ordinaryUpgradeRequest
	if err := json.Unmarshal(coldSuccessorRead(t, f.request), &request); err != nil || !bytes.Equal(coldSuccessorRead(t, workerSecret), coldSuccessorRead(t, request.Secrets.DeletionWorker)) {
		t.Fatal("C87 worker did not receive the existing worker database password")
	}
	if got := coldString(t, coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)), "user_id"); got != actor {
		t.Fatal("existing authenticated session changed user")
	}
	if f.targetC88 {
		f.assertDisabledTrashPolicy(t)
	}
	got := coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/records/"+record, nil, nil))
	current, ok := got["current"].(map[string]any)
	if !ok || coldString(t, current, "body_markdown") != content || !bytes.Equal(f.requestHTTP(t, 200, "GET", "/api/attachments/"+attachment+"/content", nil, nil), attachmentBytes) {
		t.Fatal("S3 record or attachment changed across the upgrade")
	}
	if query(`select coalesce(temporary_object_key,'') from public.attachment_uploads where upload_id='`+legacyUpload+`' and transport_kind='s3'`) != legacyKey {
		t.Fatal("upgrade changed the predecessor temporary S3 key")
	}
	if query(`select count(*) from record_platform_internal.s3_legacy_cutover_records where record_id='`+cleanRecordID+`'`) != "1" ||
		query(`select count(*) from record_platform_internal.s3_legacy_cutover_drafts where draft_id='`+standaloneID+`'`) != "1" {
		t.Fatal("cutover lost a preexisting record or standalone draft with no retained upload rows")
	}
	promoted := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/records", map[string]any{"draft_id": standaloneID, "draft_etag": coldString(t, standalone, "etag")}, map[string]string{"Idempotency-Key": "s3-cutover-promoted"}))
	promotedID := coldString(t, promoted, "record_id")
	if query(`select count(*) from record_platform_internal.s3_legacy_cutover_records where record_id='`+promotedID+`'`) != "1" ||
		query(`select count(*) from public.record_drafts where draft_id='`+standaloneID+`'`) != "0" {
		t.Fatal("publishing a pre-cutover standalone draft lost its unresolved responsibility")
	}
	for _, blocked := range []string{cleanRecordID, promotedID} {
		recoveryFixtureSQL(t, ctx, db, `do $guard$ begin begin
		 perform record_platform_internal.s3_legacy_issuance_guard('`+blocked+`');
		 raise exception 'legacy cutover record was admitted';
		 exception when sqlstate '55000' then null; end; end $guard$`)
	}
	replay := coldJSON(t, f.requestHTTP(t, 202, "POST", "/api/attachment-uploads/"+legacyUpload+"/complete", map[string]any{"draft_id": legacyDraft}, nil))
	if coldString(t, replay, "attachment_id") != legacyAttachment || coldString(t, replay, "state") != "available" ||
		!bytes.Equal(f.requestHTTP(t, 200, "GET", "/api/attachments/"+legacyAttachment+"/content", nil, nil), legacyBytes) ||
		query(`select coalesce(temporary_object_key,'') from public.attachment_uploads where upload_id='`+legacyUpload+`'`) != legacyKey {
		t.Fatal("completed predecessor S3 upload did not replay intact")
	}
	newRecord, _, newUpload, newAttachment, newBytes := recoveryCreateRecordWithUpload(t, f, subject, "# Center S3 upload", "s3-center-after", "s3-center-after", true, "local")
	if query(`select count(*) from record_platform_internal.s3_legacy_cutover_records where record_id='`+newRecord+`'`) != "0" {
		t.Fatal("fresh post-cutover record inherited legacy responsibility")
	}
	recoveryFixtureSQL(t, ctx, db, `select record_platform_internal.s3_legacy_issuance_guard('`+newRecord+`')`)
	if query(`select count(*) from public.attachment_uploads where upload_id='`+newUpload+`' and transport_kind='s3' and temporary_object_key is null`) != "1" ||
		!bytes.Equal(f.requestHTTP(t, 200, "GET", "/api/attachments/"+newAttachment+"/content", nil, nil), newBytes) {
		t.Fatal("Center upload did not retain its S3 transport and empty temporary key")
	}
	for _, route := range []string{"permanent-delete-preview", "permanent-delete"} {
		response := coldJSON(t, f.requestHTTP(t, 503, "POST", "/api/records/"+record+"/"+route, map[string]any{}, nil))
		if coldString(t, response, "code") != "deletion_safety_unavailable" {
			t.Fatal("permanent deletion did not remain closed")
		}
	}
	centerIDs := strings.Fields(string(f.compose(t, "ps", "--quiet", "houfeng")))
	workerIDs := strings.Fields(string(f.compose(t, "ps", "--quiet", "houfeng-record-deletion-worker")))
	if len(centerIDs) != 1 || len(workerIDs) != 1 {
		t.Fatal("current Center and worker are not both running")
	}
	var mounts []struct {
		Type, Source, Destination string
		RW                        bool
	}
	if json.Unmarshal(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{json .Mounts}}", workerIDs[0]), &mounts) != nil {
		t.Fatal("cannot inspect current worker mounts")
	}
	wanted := map[string]string{
		"/run/secrets":                     filepath.Join(f.work, "data", "secrets", "deletion-worker"),
		"/run/houfeng/optional-secrets/s3": filepath.Join(f.work, "optional-secrets", "s3"),
	}
	for _, mount := range mounts {
		if source, present := wanted[mount.Destination]; present {
			if mount.Type != "bind" || mount.RW || mount.Source != source {
				t.Fatal("current S3 worker credential mount differs")
			}
			delete(wanted, mount.Destination)
		}
	}
	if len(wanted) != 0 {
		t.Fatal("current S3 worker lacks a private credential mount")
	}
	coldCommand(t, ctx, "/usr/bin/docker", "cp", "-a", "/usr/local/libexec/houfeng-fixture/deploy.test", centerIDs[0]+":/tmp/worker-e2e.test")
	coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "10001:10001", "--env", "HOUFENG_WORKER_E2E_HELPER=live", centerIDs[0], "/tmp/worker-e2e.test", "-test.run=^TestWorkerComposeIssuerHelper$", "-test.timeout=3m")
	f.coldRunUpgradeWithSuccess(t, ctx, "s3-exact-retry")
	if query(ledgerSQL) != newLedgerText || query(manifestsSQL) != newManifestText || query(transitionSQL) != originalTransition || recoverySystemID(t, ctx, db) != beforeSystemID {
		t.Fatal("same-operation replay changed the committed migration or transition")
	}
	if ids := strings.Fields(string(f.compose(t, "ps", "--quiet", "houfeng"))); len(ids) != 1 || ids[0] != centerIDs[0] {
		t.Fatal("same-operation replay replaced Center")
	}
	if ids := strings.Fields(string(f.compose(t, "ps", "--quiet", "houfeng-record-deletion-worker"))); len(ids) != 1 || ids[0] != workerIDs[0] {
		t.Fatal("same-operation replay replaced the worker")
	}
	if got := coldString(t, coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)), "user_id"); got != actor {
		t.Fatal("same-operation replay changed the authenticated session")
	}
}

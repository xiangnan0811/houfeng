//go:build linux

package deploy

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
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
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"
	"golang.org/x/sys/unix"
	"houfeng/agent/syncqueue"
	"houfeng/internal/center/evidence"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/records"
	"houfeng/internal/center/telemetry"
	"houfeng/internal/contracts/agentapi"
)

// This runs only inside the private nested Docker daemon created by the runner.
// Mixed runs use a release-produced archive and the candidate restore executable.
func TestOrdinaryComposeRecoveryE2E(t *testing.T) {
	if os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_E2E") != "1" {
		t.Skip("requires the isolated ordinary Compose recovery fixture")
	}
	if os.Geteuid() != 0 {
		t.Fatal("fixture requires root in its owned nested Docker host")
	}
	candidate := os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE")
	if !strings.HasPrefix(candidate, "sha256:") || len(candidate) != 71 {
		t.Fatal("fixture requires an immutable candidate image")
	}
	mixed, mode := recoveryFixtureMode(t)
	sourceImage := candidate
	if mixed {
		sourceImage = recoverySourceImage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Minute)
	defer cancel()
	id := coldRandom(t, 8)
	parent := "/fixture-restores/houfeng-recovery-" + id
	if err := os.Mkdir(parent, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0755); err != nil {
		t.Fatal(err)
	}
	source := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "source"), project: "hfrecoverys" + id, operation: "recoverys" + id, password: coldRandom(t, 24), overlay: "compose.proxy-" + mode + ".yaml", targetC88: !mixed, targetC89: !mixed, targetC90: !mixed, targetC91: !mixed, targetC92: !mixed}
	target := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "target"), project: "hfrecoveryt" + id, operation: "recoveryt" + id, overlay: source.overlay, targetC88: !mixed, targetC89: !mixed, targetC90: !mixed, targetC91: !mixed, targetC92: !mixed}
	workerPassword, proxyName := recoveryStartOrdinarySource(t, ctx, source, target, sourceImage, mode, mixed)
	if !mixed {
		recoveryAssertC87Source(t, ctx, source, sourceImage)
		recoveryAssertFreshRepeat(t, ctx, source)
	}
	subject := coldJSON(t, source.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "recovery source", "lifecycle_status": "active"}, nil))
	subjectID := coldString(t, subject, "vps_id")
	body := "# Durable before recovery\n" + coldRandom(t, 16)
	recordID, attachmentID, content := recoveryCreateRecord(t, source, subjectID, body, "before", true)
	discardDraft, discardAttachment, discardContent := recoveryCreateRecord(t, source, subjectID, "# Restored draft to discard", "discard", false)
	sourceDB := recoveryDatabase(t, source)
	var telemetryPayload []byte
	if !mixed {
		bucketAt := time.Now().UTC().Truncate(5 * time.Minute).Add(-96 * time.Hour)
		var err error
		telemetryPayload, err = json.Marshal(telemetry.Compress([]telemetry.Sample{{At: bucketAt, ReceivedAt: bucketAt, Values: map[string]float64{"cpu_usage_pct": 4.2}}}))
		if err != nil {
			t.Fatal(err)
		}
		recoveryFixtureSQL(t, ctx, sourceDB, fmt.Sprintf(`insert into public.vps_assets(vps_id,display_name,lifecycle_status,usage_status,renewal_decision) values('vps_restore_telemetry','Restore source','active','in_use','keep');
			insert into public.monitoring_instances (monitoring_instance_id, display_name, region, city, provider, lifecycle_status,vps_id) values ('mi_restore_telemetry', 'Restore telemetry', '', '', '', '已退役','vps_restore_telemetry');
			insert into public.telemetry_windows (monitoring_instance_id, kind, bucket_at, span_seconds, payload) values ('mi_restore_telemetry', 'host', '%s'::timestamptz, 300, '%s'::jsonb)`, bucketAt.Format(time.RFC3339), telemetryPayload))
	}
	var continuity recoveryAgentContinuity
	var sourceTrashPolicy map[string]any
	var agentDir, agentSession, agentToken string
	var agentQueue []byte
	if mixed {
		agentDir, agentSession, agentToken, agentQueue = recoveryPrepareAgent(t, source, parent, subjectID)
	} else {
		continuity = recoveryPrepareAgentContinuity(t, source, parent, subjectID, sourceDB)
		agentDir, agentSession, agentToken, agentQueue = continuity.dir, continuity.session, continuity.token, continuity.queue
		ordinaryAssertPackagedPrograms(t, source)
		ordinaryAssertWorkerCapabilityTransition(t, source, recordID)
		ordinaryAssertManifestInvalidation(t, source, recordID)
		p8ManualAndOutage(t, source, subjectID)
		sourceTrashPolicy = p8AutomaticAndRestoreSource(t, source, subjectID, sourceDB)
	}
	var pending recoveryPendingTask
	var beforeSnapshot func(*os.File)
	if mixed && mode == "network" {
		draft, _, payload := recoveryCreateRecord(t, source, subjectID, "# Pending cleanup at backup", "pending", false)
		source.requestHTTP(t, 204, "DELETE", "/api/record-drafts/"+draft, nil, nil)
		blobKey := fmt.Sprintf("sha256/%x", sha256.Sum256(payload))
		beforeSnapshot = func(effect *os.File) { pending = recoveryPreparePendingTask(t, ctx, source, blobKey, effect) }
	}
	orphan, compressed, orphanDigest := composeRecoveryOrphanPayload(t)
	orphanCreated := time.Now().UTC().Truncate(time.Microsecond)
	orphanVersion := recoveryEvidenceVersion(orphanDigest, len(orphan), len(compressed), orphanCreated)
	recoveryFixtureSQL(t, ctx, sourceDB, fmt.Sprintf(`insert into public.evidence_payloads(payload_digest,canonical_size_bytes,compressed_size_bytes,compressed_payload,created_at) values(decode('%x','hex'),%d,%d,decode('%x','hex'),'%s')`, orphanDigest, len(orphan), len(compressed), compressed, orphanCreated.Format(time.RFC3339Nano)))
	var retained recoveryRetainedProof
	if !mixed {
		retained = recoveryPrepareRetainedProof(t, ctx, source, sourceDB, subjectID, workerPassword)
		// The normal archive and the damaged one carry the same audit identity.
		recoveryFixtureSQL(t, ctx, sourceDB, fmt.Sprintf(`insert into public.record_notification_audit_summaries
			(notification_id,record_id,event_kind,subject_kind,source_version,event_at,recipient_count,delivery_count,sent_count,unknown_count,permanent_failed_count,record_fence_epoch)
			values ('rnt_'||repeat('9',64),'%s','action_completed','action',1,now(),0,0,0,0,0,0)`, recordID))
	}
	if mixed {
		recoveryAssertSchema(t, ctx, sourceDB, false)
	}
	sourceAuthority := recoveryAuthorityFiles(t, source.work)
	var namespace recoveryNamespaceProof
	var forwardProof recoveryForwardProof
	if mixed {
		forwardProof = recoveryCaptureForwardProof(t, ctx, source)
	} else {
		namespace = recoveryNamespaceSnapshot(t, ctx, sourceDB)
	}
	discardKey := fmt.Sprintf("sha256/%x", sha256.Sum256(discardContent))
	// Set the age of only this synthetic, still-referenced object so the real
	// worker's orphan grace elapses before the target releases its final ref.
	aged := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, sourceDB, `begin;
alter table public.blob_objects disable trigger blob_objects_reject_update;
with aged as (update public.blob_objects set created_at=clock_timestamp()-interval '48 hours'
 where blob_key='`+discardKey+`' returning 1) select count(*) from aged;
set constraints all immediate;
alter table public.blob_objects enable trigger blob_objects_reject_update;
commit;`)))
	if aged != "1" {
		t.Fatal("could not age the single referenced fixture object")
	}
	sourceSystem := recoverySystemID(t, ctx, sourceDB)
	sourceMarker, err := os.ReadFile(source.work + "/data/attachments/.houfeng-local-namespace")
	if err != nil {
		t.Fatal(err)
	}
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	keyPath, wrongPath, archive := parent+"/identity", parent+"/wrong-identity", parent+"/recovery.age"
	coldWrite(t, keyPath, []byte(identity.String()+"\n"), 0600)
	coldWrite(t, wrongPath, []byte(wrong.String()+"\n"), 0600)
	backup := recoveryExtractCLI(t, ctx, sourceImage, parent, "houfeng-backup")
	restore := recoveryExtractCLI(t, ctx, candidate, parent, "houfeng-restore")
	backupArgs := []string{"--project-directory", source.work, "--project-name", source.project, "--agent-state-directory", agentDir}
	recoveryCLI(t, ctx, "backup-plan", true, backup, append([]string{"plan"}, backupArgs...)...)
	var comparisonBaseline []byte
	var comparisonRevision string
	priorBeforeSnapshot := beforeSnapshot
	beforeSnapshot = func(effect *os.File) {
		if priorBeforeSnapshot != nil {
			priorBeforeSnapshot(effect)
		}
		// The exclusive intent closes new effects, and the shared effect held
		// by this fixture keeps the backup cut waiting until the SQL calls end.
		recoveryWaitForEffectsDrain(t, ctx, source, effect)
		comparisonRevision = recoverySeedCertifiedComparison(t, ctx, sourceDB, recordID)
		recoveryAssertReadableComparison(t, source, recordID, comparisonRevision, body, attachmentID)
		missing := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, sourceDB, `select (select count(*) from public.comparison_result_dependencies where result_snapshot_id='evs_recoverycopy')::text || '|' || (select count(*) from public.comparison_result_dependency_index_completions where result_snapshot_id='evs_recoverycopy')::text`)))
		if missing != "0|0" {
			t.Fatalf("archive copy was already indexed: %s", missing)
		}
		comparisonBaseline = recoveryComparisonBaseline(t, ctx, sourceDB)
	}
	createArgs := append(append([]string{"create"}, backupArgs...), "--archive", archive, "--recipient", identity.Recipient().String())
	recoveryCaptureWithLiveReads(t, ctx, source, attachmentID, content, backup, "backup-create", createArgs, beforeSnapshot)
	recoveryCLI(t, ctx, "backup-verify", true, backup, "verify", "--project-directory", source.work, "--archive", archive, "--identity-file", keyPath)
	if !mixed {
		t.Run("corrupt collaboration audit refuses publication", func(t *testing.T) {
			recoveryCorruptCollaborationArchive(t, ctx, source, sourceDB, recordID, parent, backup, restore, backupArgs, identity.Recipient().String(), keyPath)
		})
		recoveryEvidenceBoundaryCases(t, ctx, source, sourceDB, parent, mode, backup, restore, backupArgs, identity.Recipient().String(), keyPath, orphanDigest, compressed)
	}
	if mixed {
		recoveryAssertSourceReport(t, sourceImage, "backup-create", "backup-verify")
	}
	recoveryCLIFailure(t, ctx, "wrong-key", "invalid or inaccessible compose bundle", backup, "verify", "--archive", archive, "--identity-file", wrongPath)
	truncated, err := os.ReadFile(archive)
	coldWrite(t, parent+"/truncated-identity", []byte(identity.String()[:20]+"\n"), 0600)
	recoveryCLIFailure(t, ctx, "truncated-key", "invalid or inaccessible compose bundle", backup, "verify", "--archive", archive, "--identity-file", parent+"/truncated-identity")
	if err != nil || len(truncated) < 100 {
		t.Fatal("missing encrypted recovery archive")
	}
	coldWrite(t, parent+"/truncated.age", truncated[:len(truncated)/2], 0600)
	recoveryCLIFailure(t, ctx, "truncated", "invalid or inaccessible compose bundle", backup, "verify", "--archive", parent+"/truncated.age", "--identity-file", keyPath)
	args := []string{"--project-directory", target.work, "--project-name", target.project, "--archive", archive, "--identity-file", keyPath}
	selectedArgs := recoverySelectedArgs(args, mixed, candidate)
	nonempty := parent + "/nonempty"
	if err := os.Mkdir(nonempty, 0700); err != nil {
		t.Fatal(err)
	}
	coldWrite(t, nonempty+"/sentinel", []byte("untouched"), 0600)
	recoveryCLIFailure(t, ctx, "nonempty", "restore target is not a new empty directory", restore, append([]string{"apply"}, recoverySelectedArgs([]string{"--project-directory", nonempty, "--project-name", "hfnonempty" + id, "--archive", archive, "--identity-file", keyPath}, mixed, candidate)...)...)
	if b, err := os.ReadFile(nonempty + "/sentinel"); err != nil || string(b) != "untouched" {
		t.Fatal("nonempty target changed")
	}
	interrupted := parent + "/interrupted"
	interruptedArgs := recoverySelectedArgs([]string{"--project-directory", interrupted, "--project-name", "hfinterrupted" + id, "--archive", parent + "/truncated.age", "--identity-file", keyPath}, mixed, candidate)
	recoveryCLIFailure(t, ctx, "interrupted-apply", "invalid or inaccessible compose bundle", restore, append([]string{"apply"}, interruptedArgs...)...)
	operationBytes, err := os.ReadFile(interrupted + ".houfeng-restore/operation.json")
	var interruptedOperation struct {
		Target  string `json:"target"`
		Project string `json:"project"`
		Stage   string `json:"stage"`
	}
	if err != nil || json.Unmarshal(operationBytes, &interruptedOperation) != nil || interruptedOperation.Target != interrupted || interruptedOperation.Project != "hfinterrupted"+id || interruptedOperation.Stage != "created" {
		t.Fatal("failed restore did not retain its created operation at the archive boundary")
	}
	if _, err := os.Lstat(interrupted); !os.IsNotExist(err) {
		t.Fatal("failed restore published a target")
	}
	recoveryCLIFailure(t, ctx, "interrupted-refusal", "restore operation already exists or cannot be created; use a new empty target", restore, append([]string{"apply"}, recoverySelectedArgs([]string{"--project-directory", interrupted, "--project-name", "hfinterrupted" + id, "--archive", archive, "--identity-file", keyPath}, mixed, candidate)...)...)
	if mixed {
		recoveryMixedInvalidTargets(t, ctx, restore, parent, archive, keyPath, id, candidate)
	}
	// The planned target is the fresh target for the same archive after the
	// genuinely interrupted target has refused reuse.
	recoveryKillRestore(t, ctx, restore, parent+"/killed", "hfkill"+id, archive, keyPath, mixed, candidate)
	recoveryCLI(t, ctx, "restore-plan", true, restore, append([]string{"plan"}, selectedArgs...)...)
	recoveryCLI(t, ctx, "restore-apply", true, restore, append([]string{"apply"}, selectedArgs...)...)
	recoveryCLI(t, ctx, "restore-verify", true, restore, append([]string{"verify"}, args...)...)
	beforeReplay := coldSuccessorRead(t, target.work+".houfeng-restore/operation.json")
	var assertSameBuildIdentity func()
	var assertSameBuildUnwritten func()
	if !mixed {
		assertSameBuildIdentity, assertSameBuildUnwritten = recoverySameBuildIdentity(t, ctx, target, archive, keyPath, candidate)
	}
	recoveryCLI(t, ctx, "restore-evidence-replay", true, restore, append([]string{"apply"}, selectedArgs...)...)
	if !bytes.Equal(beforeReplay, coldSuccessorRead(t, target.work+".houfeng-restore/operation.json")) {
		t.Fatal("exact restore replay changed the protected operation")
	}
	if !mixed {
		assertSameBuildUnwritten()
		assertSameBuildIdentity()
		recoveryCLI(t, ctx, "restore-same-build-replay-verify", true, restore, append([]string{"verify"}, args...)...)
		assertSameBuildUnwritten()
		assertSameBuildIdentity()
	}
	evidenceLabels := []string{"restore-apply", "restore-verify", "restore-evidence-replay"}
	if !mixed {
		evidenceLabels = append(evidenceLabels, "restore-same-build-replay-verify")
	}
	for _, label := range evidenceLabels {
		var report struct {
			EvidenceRecovery string `json:"evidence_recovery"`
		}
		if json.Unmarshal(coldSuccessorRead(t, filepath.Join("/root/fixture-evidence", label+".log")), &report) != nil || report.EvidenceRecovery != "verified" {
			t.Fatalf("%s did not retain the verified evidence outcome", label)
		}
	}
	wrongReplay := append([]string(nil), selectedArgs...)
	for i := range wrongReplay {
		if wrongReplay[i] == "--identity-file" && i+1 < len(wrongReplay) {
			wrongReplay[i+1] = wrongPath
		}
	}
	recoveryCLIFailure(t, ctx, "restore-evidence-wrong-archive-key", "", restore, append([]string{"apply"}, wrongReplay...)...)
	if mixed {
		recoveryAssertReports(t, sourceImage, candidate, "restore-plan", "restore-apply", "restore-verify")
		recoveryAssertReplay(t, ctx, restore, args, selectedArgs, sourceImage)
		recoveryAssertAuthorityFiles(t, sourceAuthority, target.work)
		recoveryAssertStoppedRecipe(t, ctx, source, target, candidate)
		recoveryForwardPostRenameReplay(t, ctx, restore, target.work, args, selectedArgs, nil)
		recoveryAssertStoppedDrift(t, ctx, restore, target.work, args)
	} else {
		recoveryAssertAuthorityFiles(t, sourceAuthority, target.work)
		recoveryAssertStoppedRecipe(t, ctx, source, target, candidate)
		recoveryAssertNoManagedReceipts(t, target)
		recoveryAssertSameBuildReports(t, candidate, "restore-plan", "restore-apply", "restore-verify", "restore-evidence-replay", "restore-same-build-replay-verify")
		recoveryForwardPostRenameReplay(t, ctx, restore, target.work, args, selectedArgs, assertSameBuildIdentity)
		recoveryAssertSameBuildReports(t, candidate, "forward-post-rename-apply", "forward-post-rename-verify")
		retained.assertRedacted(t, []string{workerPassword, source.password, identity.String(), wrong.String()}, "backup-plan", "backup-create", "backup-verify", "restore-plan", "restore-apply", "restore-verify", "restore-evidence-replay", "restore-same-build-replay-verify", "restore-evidence-wrong-archive-key", "forward-post-rename-apply", "forward-post-rename-verify", "restore-sigkill", "sigkill-refusal")
	}
	handoff := target.work + ".houfeng-restore/bundle/agents/" + agentSession
	handoffToken, err := os.ReadFile(handoff + "/sync-token")
	if err != nil {
		t.Fatal("restored Agent credentials unavailable")
	}
	var credentials struct {
		Instance string `json:"monitoring_instance_id"`
		Token    string `json:"sync_token"`
	}
	if json.Unmarshal(handoffToken, &credentials) != nil || credentials.Token != agentToken {
		t.Fatal("restored Agent credentials changed")
	}
	handoffQueue, err := os.ReadFile(handoff + "/sync-queue.json")
	if err != nil || !bytes.Equal(handoffQueue, agentQueue) {
		t.Fatal("restored Agent queue changed")
	}
	state, _, entries, err := syncqueue.DecodeRecoverySnapshot(handoffQueue)
	if err != nil || state.SessionID != agentSession || (mixed && len(entries) != 1) || (!mixed && len(entries) != 2) || credentials.Instance != entries[0].Request.MonitoringInstanceID {
		t.Fatal("restored Agent queue is not replayable")
	}
	if ids := strings.Fields(string(coldCommand(t, ctx, "/usr/bin/docker", "ps", "-q", "--filter", "label=com.docker.compose.project="+target.project))); len(ids) != 0 {
		t.Fatal("restore published a running deployment")
	}
	targetMarker, err := os.ReadFile(target.work + "/data/attachments/.houfeng-local-namespace")
	if err != nil || bytes.Equal(sourceMarker, targetMarker) {
		t.Fatal("restored local namespace was not rebound")
	}
	// Switch only the test proxy after checking the sealed Compose settings.
	recoverySwitchProxy(t, target)
	// The scanner database is an external fixture input, not part of the bundle.
	if err := os.MkdirAll(target.work+"/data/clamav", 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.cvd", "daily.cvd", "bytecode.cvd"} {
		coldCopy(t, "/root/fixture-input/clamdb/"+name, target.work+"/data/clamav/"+name, 0644)
	}
	source.compose(t, "stop")
	if mode == "network" {
		coldCommand(t, ctx, "/usr/bin/docker", "network", "disconnect", source.proxyNetwork, proxyName)
		coldCommand(t, ctx, "/usr/bin/docker", "network", "connect", target.proxyNetwork, proxyName)
	}
	target.origin, target.client, target.password = source.origin, source.client, source.password
	target.compose(t, "up", "--wait", "db")
	targetDB := recoveryDatabase(t, target)
	if !mixed {
		if strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, targetDB, fmt.Sprintf(`select count(*) from public.telemetry_windows where monitoring_instance_id='mi_restore_telemetry' and kind='host' and span_seconds=300 and payload='%s'::jsonb`, telemetryPayload)))) != "1" {
			t.Fatal("telemetry window did not survive archive restore")
		}
		recoveryAssertNamespaceRebound(t, ctx, target, targetDB, namespace)
		recoveryAssertPurgedRecordAbsent(t, ctx, targetDB, retained.state.Record)
		if strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, targetDB, fmt.Sprintf(`select count(*) from public.record_notification_audit_summaries
			where notification_id='rnt_'||repeat('9',64) and record_id='%s' and event_kind='action_completed' and subject_kind='action'`, recordID)))) != "1" {
			t.Fatal("valid collaboration audit did not survive restore")
		}
	}
	proof := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, targetDB, fmt.Sprintf(`select (select count(*) from public.evidence_payloads where payload_digest=decode('%x','hex'))::text || '|' || (select count(*) from public.evidence_payload_gc_receipts where payload_version_digest=decode('%x','hex'))::text`, orphanDigest, orphanVersion))))
	if proof != "0|1" {
		t.Fatalf("fresh orphan was not collected with its exact version receipt: %s", proof)
	}
	recoveryAssertCertifiedComparison(t, ctx, targetDB, comparisonBaseline)
	if priorBeforeSnapshot != nil {
		pending.assertRestoredPending(t, ctx, target)
	}
	target.compose(t, "up", "-d")
	target.waitHTTP(t)
	target.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	if !mixed {
		p8AssertRestoredOff(t, target, sourceTrashPolicy)
		ordinaryWaitCapability(t, target, ordinaryCenterID(t, target), 0, true, "")
		ordinaryAssertPublicDeletionAvailable(t, target, recordID)
	}
	recoveryAssertReadableComparison(t, target, recordID, comparisonRevision, body, attachmentID)
	if !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+attachmentID+"/content", nil, nil), content) {
		t.Fatal("restored attachment differs from source")
	}
	if !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+discardAttachment+"/content", nil, nil), discardContent) {
		t.Fatal("restored draft attachment differs from source")
	}
	if mixed {
		recoveryAssertDeletionClosed(t, target, recordID)
		recoveryAssertSchema(t, ctx, targetDB, true)
		forwardProof.assertRestored(t, ctx, target)
		if priorBeforeSnapshot != nil {
			pending.assertSettled(t, ctx, target)
		}
	} else {
		recoveryAssertC87Ledger(t, ctx, targetDB, source.targetC88, source.targetC89, source.targetC90, source.targetC91, source.targetC92)
		retained.assertRestored(t, ctx, target, targetDB)
		retained.assertCollected(t, ctx, target, targetDB, workerPassword, backup, parent+"/retained-collected.age", keyPath, identity.Recipient().String(), agentDir)
	}
	target.requestHTTP(t, 204, "DELETE", "/api/record-drafts/"+discardDraft, nil, nil)
	if strings.Trim(discardAttachment, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
		t.Fatal("invalid attachment identity")
	}
	remaining := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", targetDB, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", "select count(*) from public.record_attachments where attachment_id='"+discardAttachment+"'")))
	if remaining != "0" {
		t.Fatal("discarded restored draft retained its attachment reference")
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		// A single deletion can settle more than one write obligation for the
		// same content. Count persisted deletion tasks, rather than joined rows.
		completed := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, targetDB, `select count(distinct g.deletion_id)
from public.blob_gc_deletions g join public.local_blob_gc_obligations l using (deletion_id)
join public.record_write_obligations o using (obligation_id)
where g.blob_key='`+discardKey+`' and g.deletion_state='completed' and g.physical_delete_result='deleted'
 and g.incarnation_id<>o.incarnation_id and o.quota_settled_at is not null and g.receipt_digest=o.cleanup_receipt`)))
		if completed == "1" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ordinary processor did not settle the discarded restored object: receipts=%s", completed)
		}
		time.Sleep(time.Second)
	}
	if _, err := os.Lstat(filepath.Join(target.work, "data", "attachments", discardKey)); !os.IsNotExist(err) {
		t.Fatal("ordinary processor left the discarded restored bytes on disk")
	}
	if !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+attachmentID+"/content", nil, nil), content) {
		t.Fatal("ordinary cleanup changed the retained attachment")
	}
	t.Log("ordinary processor reclaimed the last-reference release after rebind and settled quota with the historical obligation")
	if priorBeforeSnapshot != nil {
		pending.assertSubsequentSettled(t, ctx, target, discardKey, discardContent)
	}
	if mixed {
		recoveryReplayAgent(t, target, targetDB, credentials.Token, entries[0].Request)
	} else {
		continuity.assertRestored(t, target, targetDB)
	}
	target.login(t)
	recoveryCreateRecord(t, target, subjectID, "# New restored attachment\n"+coldRandom(t, 8), "after", true)
	if targetDB == sourceDB || recoverySystemID(t, ctx, targetDB) == sourceSystem {
		t.Fatal("source and destination database identities are not distinct")
	}
	authority := strings.Fields(string(target.compose(t, "ps", "--quiet", "houfeng-record-authority")))
	if len(authority) != 1 {
		t.Fatal("restored authority is not running")
	}
	if mixed && mode == "network" {
		recoveryForwardFailureCuts(t, ctx, restore, parent, archive, keyPath, candidate)
	}
}

// recoveryStartOrdinarySource initializes the shared live source and proxy.
func recoveryStartOrdinarySource(t *testing.T, ctx context.Context, source, target *ordinaryColdFixture, image, mode string, mixed bool) (string, string) {
	t.Helper()
	t.Cleanup(func() { source.cleanup(t); target.cleanup(t) })
	for _, dir := range []string{source.work, source.work + "/data", source.work + "/data/clamav"} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chown(source.work, 0, 10001); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{source.work + "/optional-secrets", source.work + "/optional-secrets/comparison-keyring", source.work + "/optional-secrets/s3"} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chown(dir, 10001, 10001); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll("/root/fixture-evidence", 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"compose.yaml", "compose.proxy-network.yaml", "compose.proxy-host.yaml"} {
		prefix := ""
		if mixed {
			prefix = "v132-"
		}
		coldCopy(t, "/root/fixture-input/"+prefix+name, filepath.Join(source.work, name), 0644)
	}
	for _, name := range []string{"main.cvd", "daily.cvd", "bytecode.cvd"} {
		coldCopy(t, "/root/fixture-input/clamdb/"+name, source.work+"/data/clamav/"+name, 0644)
	}
	if mode == "network" {
		source.proxyNetwork = source.project + "-proxy"
		target.proxyNetwork = target.project + "-proxy"
		coldCommand(t, ctx, "/usr/bin/docker", "network", "create", "--label", "com.houfeng.fixture="+source.project, source.proxyNetwork)
		coldCommand(t, ctx, "/usr/bin/docker", "network", "create", "--label", "com.houfeng.fixture="+target.project, target.proxyNetwork)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if mode == "host" {
		probe, err := net.Listen("tcp4", "127.0.0.1:16001")
		if err != nil {
			t.Fatalf("fixture host proxy port unavailable: %v", err)
		}
		probe.Close()
		port = 16001
	}
	proxyName := source.project + "-proxy-client"
	if mode == "network" {
		coldCommand(t, ctx, "/usr/bin/docker", "run", "--detach", "--name", proxyName, "--label", "com.houfeng.fixture="+source.project, "--network", source.proxyNetwork, "--publish", fmt.Sprintf("127.0.0.1:%d:18080", port), "--mount", "type=bind,source=/usr/local/libexec/houfeng-fixture/deploy.test,destination=/fixture.test,readonly", "--env", "HOUFENG_ORDINARY_PROXY_HELPER=1", "--entrypoint", "/fixture.test", "postgres:16.12", "-test.run=^TestOrdinaryColdProxyHelper$", "-test.timeout=90m")
	}
	upstream, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	source.proxy = httptest.NewUnstartedServer(httputil.NewSingleHostReverseProxy(upstream))
	source.proxy.StartTLS()
	t.Cleanup(source.proxy.Close)
	source.origin = source.proxy.URL
	roots := x509.NewCertPool()
	roots.AddCert(source.proxy.Certificate())
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	source.client = &http.Client{Jar: jar, Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	env := fmt.Sprintf("COMPOSE_PROJECT_NAME=%s\nHOUFENG_IMAGE=%s\nHOUFENG_PUBLIC_BASE_URL=%s\nHOUFENG_INITIAL_USERNAME=coldfixture\nCOMPOSE_FILE=compose.yaml:%s\n", source.project, image, source.origin, source.overlay)
	if mode == "network" {
		if mixed {
			env += "HOUFENG_PROXY_NETWORK=${COMPOSE_PROJECT_NAME}-proxy\n"
		} else {
			env += "HOUFENG_PROXY_NETWORK=" + source.proxyNetwork + "\n"
		}
	}
	var workerPassword string
	for _, key := range []string{"POSTGRES_BOOTSTRAP_PASSWORD", "HOUFENG_RUNTIME_PASSWORD", "HOUFENG_PLATFORM_ADMIN_PASSWORD", "HOUFENG_RECORD_DELETION_WORKER_PASSWORD", "HOUFENG_MIGRATOR_PASSWORD", "HOUFENG_SESSION_HMAC_KEY"} {
		value := coldRandom(t, 32)
		if key == "HOUFENG_RECORD_DELETION_WORKER_PASSWORD" {
			workerPassword = value
		}
		if mixed && key == "HOUFENG_SESSION_HMAC_KEY" {
			value = `"` + value + `$$\"\\tail"`
		}
		env += key + "=" + value + "\n"
	}
	env += "HOUFENG_INITIAL_PASSWORD=" + source.password + "\n"
	coldWrite(t, source.work+"/.env", []byte(env), 0600)
	source.compose(t, "up", "-d")
	source.waitHTTP(t)
	source.login(t)
	return workerPassword, proxyName
}

// The managed source is enrolled by the actual controller for its catalog edge.
func TestManagedOrdinaryComposeRecoveryE2E(t *testing.T) {
	if os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_E2E") != "1" {
		t.Skip("requires the isolated ordinary Compose recovery fixture")
	}
	mixed, mode := recoveryFixtureMode(t)
	release := recoveryC84PredecessorImage
	if mixed {
		release = recoveryManagedPredecessorImage
	}
	candidate := os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_IMAGE")
	if os.Geteuid() != 0 || !strings.HasPrefix(candidate, "sha256:") || len(candidate) != 71 || candidate == release {
		t.Fatal("requires root and distinct immutable release and candidate images")
	}
	sourceImage := candidate
	if mixed {
		sourceImage = recoverySourceImage
	}
	ctx, cancel := context.WithTimeout(context.Background(), 65*time.Minute)
	defer cancel()
	t.Setenv("HOUFENG_ORDINARY_COLD_RELEASE_IMAGE", release)
	source := newOrdinaryColdFixtureMode(t, ctx, release, candidate, mode)
	if !mixed {
		var predecessor ordinaryTargetContract
		if err := json.Unmarshal(source.probeContract(t, filepath.Join(source.work, "released-admin")), &predecessor); err != nil || predecessor.SchemaVersion != 84 || !source.targetC92 {
			t.Fatal("managed same-build fixture requires the C84 predecessor and C92 target contracts")
		}
	}
	if mixed {
		for _, asset := range []string{"compose.yaml", "compose.proxy-network.yaml", "compose.proxy-host.yaml"} {
			coldCopy(t, "/root/fixture-input/v132-"+asset, filepath.Join(source.work, asset), 0644)
		}
		source.admin = filepath.Join(source.work, "recovery-c83-admin")
		source.extractImageBinary(t, sourceImage, "houfeng-record-platform-admin", source.admin)
	}
	defer source.proxy.Close()
	// The generic cold fixture only needs empty bind mount points; recovery
	// also verifies the ordinary optional-secret directory ownership.
	for _, dir := range []string{"optional-secrets", "optional-secrets/comparison-keyring", "optional-secrets/s3"} {
		path := filepath.Join(source.work, dir)
		if err := os.Chown(path, 10001, 10001); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	source.login(t)
	// Set the target image before sealing the request's environment commitment.
	envPath := filepath.Join(source.work, ".env")
	env := coldSuccessorRead(t, envPath)
	updated := bytes.Replace(env, []byte("HOUFENG_IMAGE="+release+"\n"), []byte("HOUFENG_IMAGE="+sourceImage+"\n"), 1)
	if bytes.Equal(env, updated) {
		t.Fatal("could not select candidate image in fixture environment")
	}
	coldWrite(t, envPath, updated, 0600)
	request, err := ordinaryReadRequestFile(source.request)
	if err != nil {
		t.Fatal(err)
	}
	request.ManagedLocalBoot = true
	request.TargetImageID = sourceImage
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	coldWrite(t, source.request, append(body, '\n'), 0600)
	source.coldRunUpgrade(t, ctx, "recovery-managed-enrollment")
	source.waitHTTP(t)
	source.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	intent := source.coldIntent(t)
	if intent.ManagedBoot == nil || intent.Request.TargetImageID != sourceImage || coldDisposition(filepath.Join(source.work, "maintenance", "ordinary", "disposition.json")) != "COMMITTED_READY_FOR_RESTART" {
		t.Fatal("cold enrollment did not leave the candidate managed and READY")
	}
	if !mixed {
		recoveryAssertC87Source(t, ctx, source, sourceImage)
	}
	id := coldRandom(t, 8)
	parent := "/fixture-restores/houfeng-managed-recovery-" + id
	if err := os.Mkdir(parent, 0755); err != nil {
		t.Fatal(err)
	}
	target := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "target"), project: "hfmanagedt" + id, operation: "managedt" + id, overlay: source.overlay, targetC88: !mixed, targetC89: !mixed, targetC90: !mixed, targetC91: !mixed, targetC92: !mixed}
	t.Cleanup(func() { target.cleanup(t) })
	if mode == "network" {
		target.proxyNetwork = target.project + "-proxy"
		coldCommand(t, ctx, "/usr/bin/docker", "network", "create", "--label", "com.houfeng.fixture="+target.project, target.proxyNetwork)
	}
	sourceMarker := coldSuccessorRead(t, filepath.Join(source.work, "data", "attachments", ".houfeng-local-namespace"))
	sourceAuthority := recoveryAuthorityFiles(t, source.work)
	sourceDB := recoveryDatabase(t, source)
	var namespace recoveryNamespaceProof
	if !mixed {
		namespace = recoveryNamespaceSnapshot(t, ctx, sourceDB)
	}
	subject := coldString(t, coldJSON(t, source.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "managed recovery source", "lifecycle_status": "active"}, nil)), "vps_id")
	recordBody := "# Managed recovery\n" + coldRandom(t, 16)
	recordID, attachmentID, content := recoveryCreateRecord(t, source, subject, recordBody, "managed", true)
	var continuity recoveryAgentContinuity
	var sourceTrashPolicy map[string]any
	var agentDir, session, token string
	var queue []byte
	if mixed {
		agentDir, session, token, queue = recoveryPrepareAgent(t, source, parent, subject)
	} else {
		continuity = recoveryPrepareAgentContinuity(t, source, parent, subject, sourceDB)
		agentDir, session, token, queue = continuity.dir, continuity.session, continuity.token, continuity.queue
		ordinaryWaitCapability(t, source, ordinaryCenterID(t, source), 0, true, "")
		ordinaryAssertPublicDeletionAvailable(t, source, recordID)
		sourceTrashPolicy = p8Toggle(t, source, true)
	}
	omittedSubject := coldString(t, coldJSON(t, source.requestHTTP(t, 201, "POST", "/api/vps", map[string]any{"display_name": "managed recovery omitted agent", "lifecycle_status": "active"}, nil)), "vps_id")
	omittedParent := filepath.Join(parent, "omitted-agent")
	if err := os.Mkdir(omittedParent, 0700); err != nil {
		t.Fatal(err)
	}
	omittedDir, omittedSession, omittedToken, omittedQueue := recoveryPrepareAgent(t, source, omittedParent, omittedSubject)
	if session == omittedSession {
		t.Fatal("fixture enrolled the same Agent session twice")
	}
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	key, archive := filepath.Join(parent, "identity"), filepath.Join(parent, "managed.age")
	coldWrite(t, key, []byte(identity.String()+"\n"), 0600)
	backup := recoveryExtractCLI(t, ctx, sourceImage, parent, "houfeng-backup")
	restore := recoveryExtractCLI(t, ctx, candidate, parent, "houfeng-restore")
	bootDir := filepath.Join(source.work, "maintenance", "ordinary-boot")
	opDir := filepath.Join(source.work, "maintenance", "ordinary-operations", source.operation)
	protected := map[string][]byte{}
	protectedInfo := map[string]os.FileInfo{}
	for _, path := range []string{filepath.Join(bootDir, "admission.json"), filepath.Join(bootDir, "ready.json"), filepath.Join(opDir, "intent.json"), filepath.Join(opDir, "ready.json"), filepath.Join(opDir, ordinaryManagedInventoryName), filepath.Join(source.work, "maintenance", "ordinary", "disposition.json")} {
		protected[path] = coldSuccessorRead(t, path)
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		protectedInfo[path] = info
	}
	assertProtected := func() {
		t.Helper()
		for path, want := range protected {
			if !bytes.Equal(coldSuccessorRead(t, path), want) {
				t.Fatalf("managed backup changed protected state %s", filepath.Base(path))
			}
		}
	}
	strictArgs := []string{"--project-directory", source.work, "--project-name", source.project, "--agent-state-directory", agentDir}
	strictArchive := filepath.Join(parent, "strict-refused.age")
	strictCreate := append(append([]string{"create"}, strictArgs...), "--archive", strictArchive, "--recipient", identity.Recipient().String())
	recoveryCLIFailure(t, ctx, "managed-strict-missing-agent", "Agent", backup, strictCreate...)
	if _, err := os.Lstat(strictArchive); !os.IsNotExist(err) {
		t.Fatal("strict backup with missing Agent state published an archive")
	}
	backupArgs := append(append([]string{}, strictArgs...), "--allow-missing-agent-state")
	halfDir := filepath.Join(agentDir, omittedSession)
	if err := os.Mkdir(halfDir, 0700); err != nil {
		t.Fatal(err)
	}
	halfToken := filepath.Join(halfDir, "sync-token")
	coldWrite(t, halfToken, coldSuccessorRead(t, filepath.Join(omittedDir, omittedSession, "sync-token")), 0600)
	halfArchive := filepath.Join(parent, "half-refused.age")
	halfCreate := append(append([]string{"create"}, backupArgs...), "--archive", halfArchive, "--recipient", identity.Recipient().String())
	recoveryCLIFailure(t, ctx, "managed-partial-half-agent", "expected exactly the sync token and queue", backup, halfCreate...)
	if _, err := os.Lstat(halfArchive); !os.IsNotExist(err) {
		t.Fatal("partial backup with a half pair published an archive")
	}
	if err := os.Remove(halfToken); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(halfDir); err != nil {
		t.Fatal(err)
	}
	emptyDir := filepath.Join(parent, "empty-agent-state")
	if err := os.Mkdir(emptyDir, 0700); err != nil {
		t.Fatal(err)
	}
	allOmitted := []string{session, omittedSession}
	slices.Sort(allOmitted)
	// Exercise the installed shared-network overlay against the live source.
	// Restore the same environment file even if a refusal assertion fails.
	if mode == "network" {
		func() {
			environment := coldSuccessorRead(t, envPath)
			original := []byte("HOUFENG_PROXY_NETWORK=" + source.proxyNetwork + "\n")
			if bytes.Count(environment, original) != 1 {
				t.Fatal("fixture environment does not select the source proxy network exactly once")
			}
			defer coldWrite(t, envPath, environment, 0600)
			planArgs := append([]string{"plan"}, backupArgs...)
			coldWrite(t, envPath, bytes.Replace(environment, original, []byte("HOUFENG_PROXY_NETWORK="+source.proxyNetwork+"-different\n"), 1), 0600)
			recoveryCLIFailure(t, ctx, "managed-backup-drifted-network", "live Center ingress differs from effective Compose configuration", backup, planArgs...)
			coldWrite(t, envPath, bytes.Replace(environment, original, []byte("HOUFENG_PROXY_NETWORK=\n"), 1), 0600)
			recoveryCLIFailure(t, ctx, "managed-backup-empty-network", "cannot resolve ordinary Compose configuration", backup, planArgs...)
		}()
	}
	recoveryCLI(t, ctx, "managed-backup-empty-plan", true, backup, "plan", "--project-directory", source.work, "--project-name", source.project, "--agent-state-directory", emptyDir, "--allow-missing-agent-state")
	recoveryAssertAgentCoverage(t, "managed-backup-empty-plan", []string{}, allOmitted)
	var forwardProof recoveryForwardProof
	if mixed {
		forwardProof = recoveryCaptureForwardProof(t, ctx, source)
	}
	recoveryCLI(t, ctx, "managed-backup-plan", true, backup, append([]string{"plan"}, backupArgs...)...)
	recoveryAssertAgentCoverage(t, "managed-backup-plan", []string{session}, []string{omittedSession})
	createArgs := append(append([]string{"create"}, backupArgs...), "--archive", archive, "--recipient", identity.Recipient().String())
	recoveryCaptureWithLiveReads(t, ctx, source, attachmentID, content, backup, "managed-backup-create", createArgs, nil)
	recoveryAssertAgentCoverage(t, "managed-backup-create", []string{session}, []string{omittedSession})
	recoveryCLI(t, ctx, "managed-backup-verify", true, backup, "verify", "--project-directory", source.work, "--archive", archive, "--identity-file", key)
	recoveryAssertAgentCoverage(t, "managed-backup-verify", []string{session}, []string{omittedSession})
	if mixed {
		recoveryAssertSourceReport(t, sourceImage, "managed-backup-create", "managed-backup-verify")
	}
	assertProtected()
	for path, before := range protectedInfo {
		after, err := os.Lstat(path)
		if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
			t.Fatalf("managed backup replaced or changed protected file %s", filepath.Base(path))
		}
		prior, priorOK := before.Sys().(*syscall.Stat_t)
		current, currentOK := after.Sys().(*syscall.Stat_t)
		if !priorOK || !currentOK || prior.Uid != current.Uid || prior.Gid != current.Gid || prior.Nlink != current.Nlink {
			t.Fatalf("managed backup changed protected ownership of %s", filepath.Base(path))
		}
	}
	// Synthesize two durable interruption boundaries on the disposable source.
	// The disposition and operation READY receipt remain unchanged throughout.
	bootFD, err := unix.Open(bootDir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(bootFD)
	if err := ordinaryRemoveManagedBootReady(bootFD); err != nil {
		t.Fatal(err)
	}
	refuse := func(label string) {
		t.Helper()
		path := filepath.Join(parent, label+".age")
		args := append(append([]string{"create"}, backupArgs...), "--archive", path, "--recipient", identity.Recipient().String())
		recoveryCLIFailure(t, ctx, label, "ordinary backup disposition closed", backup, args...)
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("refused backup published an archive")
		}
		if coldDisposition(filepath.Join(source.work, "maintenance", "ordinary", "disposition.json")) != "COMMITTED_READY_FOR_RESTART" || !bytes.Equal(coldSuccessorRead(t, filepath.Join(opDir, "ready.json")), protected[filepath.Join(opDir, "ready.json")]) {
			t.Fatal("refused backup changed operation READY")
		}
	}
	refuse("managed-missing-boot-ready")
	if err := ordinaryWriteManagedReady(bootFD, source.operation, protected[filepath.Join(bootDir, "ready.json")]); err != nil {
		t.Fatal(err)
	}
	assertProtected()
	handoff := ordinaryManagedHandoff{Version: 1, Previous: ordinaryIntentLink{OperationID: source.operation, IntentSHA256: ordinaryDigestHex(protected[filepath.Join(opDir, "intent.json")])}, Successor: ordinaryIntentLink{OperationID: "next" + coldRandom(t, 8), IntentSHA256: ordinaryDigestHex([]byte("synthetic successor intent"))}}
	if selected, err := ordinarySelectManagedHandoff(bootFD, handoff, true); err != nil || !selected {
		t.Fatal("could not publish synthetic successor handoff")
	}
	refuse("managed-handoff-old-boot-ready")
	assertProtected()
	args := []string{"--project-directory", target.work, "--project-name", target.project, "--archive", archive, "--identity-file", key}
	selectedArgs := recoverySelectedArgs(args, mixed, candidate)
	recoveryCLI(t, ctx, "managed-restore-plan", true, restore, append([]string{"plan"}, selectedArgs...)...)
	recoveryAssertAgentCoverage(t, "managed-restore-plan", []string{session}, []string{omittedSession})
	recoveryCLI(t, ctx, "managed-restore-apply", true, restore, append([]string{"apply"}, selectedArgs...)...)
	recoveryAssertAgentCoverage(t, "managed-restore-apply", []string{session}, []string{omittedSession})
	recoveryCLI(t, ctx, "managed-restore-verify", true, restore, append([]string{"verify"}, args...)...)
	recoveryAssertAgentCoverage(t, "managed-restore-verify", []string{session}, []string{omittedSession})
	if bytes.Equal(sourceMarker, coldSuccessorRead(t, filepath.Join(target.work, "data", "attachments", ".houfeng-local-namespace"))) {
		t.Fatal("managed restored local namespace was not rebound")
	}
	if mixed {
		recoveryAssertReports(t, sourceImage, candidate, "managed-restore-plan", "managed-restore-apply", "managed-restore-verify")
		recoveryAssertReplay(t, ctx, restore, args, selectedArgs, sourceImage)
		recoveryAssertAuthorityFiles(t, sourceAuthority, target.work)
		recoveryAssertStoppedRecipe(t, ctx, source, target, candidate)
		recoveryAssertStoppedDrift(t, ctx, restore, target.work, args)
	} else {
		assertIdentity, assertUnwritten := recoverySameBuildIdentity(t, ctx, target, archive, key, candidate)
		recoveryCLI(t, ctx, "managed-restore-replay", true, restore, append([]string{"apply"}, selectedArgs...)...)
		assertUnwritten()
		assertIdentity()
		recoveryCLI(t, ctx, "managed-restore-replay-verify", true, restore, append([]string{"verify"}, args...)...)
		assertUnwritten()
		assertIdentity()
		recoveryAssertAuthorityFiles(t, sourceAuthority, target.work)
		recoveryAssertStoppedRecipe(t, ctx, source, target, candidate)
		recoveryAssertNoManagedReceipts(t, target)
		recoveryAssertSameBuildReports(t, candidate, "managed-restore-plan", "managed-restore-apply", "managed-restore-verify", "managed-restore-replay", "managed-restore-replay-verify")
		recoveryAssertAgentCoverage(t, "managed-restore-replay", []string{session}, []string{omittedSession})
		recoveryAssertAgentCoverage(t, "managed-restore-replay-verify", []string{session}, []string{omittedSession})
	}
	omittedHandoff := filepath.Join(target.work+".houfeng-restore", "bundle", "agents", omittedSession)
	for _, path := range []string{omittedHandoff, filepath.Join(omittedHandoff, "sync-token"), filepath.Join(omittedHandoff, "sync-queue.json")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("omitted Agent handoff path exists or cannot be inspected: %s", path)
		}
	}
	handoffDir := target.work + ".houfeng-restore/bundle/agents/" + session
	restoredQueue := coldSuccessorRead(t, filepath.Join(handoffDir, "sync-queue.json"))
	if !bytes.Equal(restoredQueue, queue) {
		t.Fatal("managed recovery changed the pending Agent queue")
	}
	var credentials struct {
		Instance string `json:"monitoring_instance_id"`
		Token    string `json:"sync_token"`
	}
	if json.Unmarshal(coldSuccessorRead(t, filepath.Join(handoffDir, "sync-token")), &credentials) != nil || credentials.Token != token {
		t.Fatal("managed recovery changed Agent credentials")
	}
	state, _, entries, err := syncqueue.DecodeRecoverySnapshot(restoredQueue)
	if err != nil || state.SessionID != session || (mixed && len(entries) != 1) || (!mixed && len(entries) != 2) || credentials.Instance != entries[0].Request.MonitoringInstanceID {
		t.Fatal("managed recovery Agent queue is not replayable")
	}
	if ids := strings.Fields(string(coldCommand(t, ctx, "/usr/bin/docker", "ps", "-q", "--filter", "label=com.docker.compose.project="+target.project))); len(ids) != 0 {
		t.Fatal("managed restore published a running deployment")
	}
	recoverySwitchProxy(t, target)
	if err := os.MkdirAll(filepath.Join(target.work, "data", "clamav"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.cvd", "daily.cvd", "bytecode.cvd"} {
		coldCopy(t, "/root/fixture-input/clamdb/"+name, filepath.Join(target.work, "data", "clamav", name), 0644)
	}
	sourceSystem := recoverySystemID(t, ctx, sourceDB)
	if mixed {
		recoveryAssertSchema(t, ctx, sourceDB, false)
	}
	source.compose(t, "stop")
	proxyName := source.project + "-proxy-client"
	if mode == "network" {
		coldCommand(t, ctx, "/usr/bin/docker", "network", "disconnect", source.proxyNetwork, proxyName)
		// Remove the source-owned proxy before target cleanup, even on failure.
		defer func() {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cleanupCancel()
			coldCommand(t, cleanupCtx, "/usr/bin/docker", "rm", "--force", proxyName)
		}()
		coldCommand(t, ctx, "/usr/bin/docker", "network", "connect", target.proxyNetwork, proxyName)
	}
	target.origin, target.client, target.password = source.origin, source.client, source.password
	if !mixed {
		target.compose(t, "up", "--wait", "db")
		recoveryAssertNamespaceRebound(t, ctx, target, recoveryDatabase(t, target), namespace)
	}
	target.compose(t, "up", "-d")
	target.waitHTTP(t)
	target.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	if !mixed {
		p8AssertRestoredOff(t, target, sourceTrashPolicy)
		ordinaryWaitCapability(t, target, ordinaryCenterID(t, target), 0, true, "")
		ordinaryAssertPublicDeletionAvailable(t, target, recordID)
	}
	record := coldJSON(t, target.requestHTTP(t, 200, "GET", "/api/records/"+recordID, nil, nil))
	current, ok := record["current"].(map[string]any)
	if !ok || coldString(t, current, "body_markdown") != recordBody || !bytes.Equal(target.requestHTTP(t, 200, "GET", "/api/attachments/"+attachmentID+"/content", nil, nil), content) {
		t.Fatal("managed restore changed the record or attachment")
	}
	targetDB := recoveryDatabase(t, target)
	if mixed {
		recoveryAssertSchema(t, ctx, targetDB, true)
		forwardProof.assertRestored(t, ctx, target)
	} else {
		recoveryAssertC87Ledger(t, ctx, targetDB, source.targetC88, source.targetC89, source.targetC90, source.targetC91, source.targetC92)
	}
	if targetDB == sourceDB || recoverySystemID(t, ctx, targetDB) == sourceSystem {
		t.Fatal("managed restore did not create an independent database")
	}
	registrations := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, targetDB, "select count(*) from public.monitoring_agent_sessions where ended_at is null and session_id in ('"+session+"','"+omittedSession+"')")))
	if registrations != "2" {
		t.Fatal("restored database did not retain both active Agent registrations")
	}
	if mixed {
		recoveryReplayAgent(t, target, targetDB, credentials.Token, entries[0].Request)
	} else {
		continuity.assertRestored(t, target, targetDB)
		omittedState, _, omittedEntries, err := syncqueue.DecodeRecoverySnapshot(omittedQueue)
		if err != nil || omittedState.SessionID != omittedSession || len(omittedEntries) != 1 {
			t.Fatal("omitted Agent's original queue is not replayable")
		}
		recoveryReplayAgent(t, target, targetDB, omittedToken, omittedEntries[0].Request)
		t.Log("explicitly omitted Agent retained its original valid session")
	}
	if mixed {
		recoveryAssertDeletionClosed(t, target, recordID)
	}
	target.login(t)
	recoveryCreateRecord(t, target, subject, "# New managed restored attachment\n"+coldRandom(t, 8), "managed-after", true)
}

func recoveryAuthorityFiles(t *testing.T, project string) map[string][32]byte {
	t.Helper()
	root := filepath.Join(project, "data", "records-authority")
	files := make(map[string][32]byte)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected authority file type")
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = sha256.Sum256(data)
		return nil
	})
	if err != nil || len(files) == 0 {
		t.Fatalf("cannot capture signed authority files: %v", err)
	}
	return files
}

func recoveryAssertAuthorityFiles(t *testing.T, source map[string][32]byte, target string) {
	t.Helper()
	restored := recoveryAuthorityFiles(t, target)
	if len(source) != len(restored) {
		t.Fatal("restored signed authority file set changed")
	}
	for name, digest := range source {
		if got, ok := restored[name]; !ok || got != digest {
			t.Fatalf("restored signed authority file changed: %s", name)
		}
	}
}

func recoveryAssertStoppedDrift(t *testing.T, ctx context.Context, binary, target string, args []string) {
	t.Helper()
	path := filepath.Join(target, ".env")
	original := coldSuccessorRead(t, path)
	coldWrite(t, path, append(original, "# synthetic stopped drift\n"...), 0600)
	recoveryCLIFailure(t, ctx, filepath.Base(filepath.Dir(target))+"-stopped-drift", "", binary, append([]string{"verify"}, args...)...)
}

func recoverySwitchProxy(t *testing.T, target *ordinaryColdFixture) {
	t.Helper()
	if target.proxyNetwork != "" {
		path := filepath.Join(target.work, ".env")
		body := append(coldSuccessorRead(t, path), "\nHOUFENG_PROXY_NETWORK="+target.proxyNetwork+"\n"...)
		coldWrite(t, path, body, 0600)
	}
}

func recoveryAssertStoppedRecipe(t *testing.T, ctx context.Context, source, target *ordinaryColdFixture, imageID string) {
	t.Helper()
	for _, asset := range []string{"compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		if !bytes.Equal(coldSuccessorRead(t, filepath.Join(target.work, asset)), coldSuccessorRead(t, "/root/fixture-input/"+asset)) {
			t.Fatalf("restored target release asset differs: %s", asset)
		}
	}
	config := strings.Split(string(coldCommand(t, ctx, "/usr/bin/docker", "compose", "--project-directory", target.work, "--env-file", filepath.Join(target.work, ".env"), "-f", filepath.Join(target.work, "compose.yaml"), "-f", filepath.Join(target.work, source.overlay), "config", "--environment")), "\n")
	for _, expected := range []string{
		"COMPOSE_PROJECT_NAME=" + target.project,
		"HOUFENG_IMAGE=" + imageID,
		"HOUFENG_PUBLIC_BASE_URL=" + source.origin,
		"COMPOSE_FILE=compose.yaml:" + source.overlay,
	} {
		if !slices.Contains(config, expected) {
			key, _, _ := strings.Cut(expected, "=")
			t.Fatalf("restored target has different effective %s", key)
		}
	}
	if source.proxyNetwork != "" && !slices.Contains(config, "HOUFENG_PROXY_NETWORK="+source.proxyNetwork) {
		t.Fatal("restored target has a different effective proxy network")
	}
}

// recoveryEvidenceVersion independently binds the receipt to the precise fresh
// payload version inserted into the source, including its microsecond timestamp.
func recoveryEvidenceVersion(digest [32]byte, size, compressedSize int, created time.Time) [32]byte {
	var input bytes.Buffer
	writeUint := func(n uint64) { _ = binary.Write(&input, binary.BigEndian, n) }
	writeField := func(b []byte) { writeUint(uint64(len(b))); _, _ = input.Write(b) }
	writeField([]byte("houfeng.evidence.payload-version.v1"))
	writeField(digest[:])
	writeField([]byte("canonical_json_gzip_v1"))
	writeUint(uint64(size))
	writeUint(uint64(compressedSize))
	writeUint(uint64(created.UnixMicro()))
	return sha256.Sum256(input.Bytes())
}

// Reconstruct the exact stored input with the same domain normalizer used by
// revision reads, and prove it reproduces the persisted hash before changing it.
func recoveryComparisonRevisionHashes(t *testing.T, ctx context.Context, db, recordID string) (string, [32]byte, [32]byte) {
	t.Helper()
	query := fmt.Sprintf(`select jsonb_build_object(
 'RevisionID',rev.revision_id,'Hash',encode(rev.canonical_hash,'hex'),
 'Values',jsonb_build_object(
  'Title',rev.title,'BodyMarkdown',rev.body_markdown,'MarkdownDialectVersion',rev.markdown_dialect_version,
  'RecordType',rev.record_type,'BusinessStatus',rev.business_status,'ImpactLevel',rev.impact_level,
  'OccurredAt',rev.occurred_at,'CompletedAt',rev.completed_at,'VisibilityScope',rev.visibility_scope,
  'Subjects',(select coalesce(jsonb_agg(jsonb_build_object('RegistryVersion',s.registry_version,'Kind',s.subject_kind,'Role',s.relation_role,'SourceID',s.source_id,'Primary',s.is_primary,'IdentitySnapshot',s.identity_snapshot,'CaptureAuthorization',s.capture_authorization) order by s.ordinal),'[]'::jsonb) from public.record_revision_subjects s where s.revision_id=rev.revision_id),
  'Tags',(select coalesce(jsonb_agg(x.tag_value order by x.ordinal),'[]'::jsonb) from public.record_revision_tags x where x.revision_id=rev.revision_id),
  'OwnerID',rev.owner_id,
  'Participants',(select coalesce(jsonb_agg(jsonb_build_object('ParticipantID',x.participant_id,'IdentitySnapshot',x.identity_snapshot) order by x.ordinal),'[]'::jsonb) from public.record_revision_participants x where x.revision_id=rev.revision_id),
  'AttachmentIDs',(select coalesce(jsonb_agg(x.attachment_id order by x.ordinal),'[]'::jsonb) from public.record_revision_attachments x where x.revision_id=rev.revision_id),
  'EvidenceSnapshotIDs',(select coalesce(jsonb_agg(x.snapshot_id order by x.ordinal),'[]'::jsonb) from public.record_revision_evidence x where x.revision_id=rev.revision_id),
  'FollowUpAt',rev.follow_up_at,'Template',case when rev.template_id is null then null else jsonb_build_object('ID',rev.template_id,'Version',rev.template_version) end,
  'AuthorID',rev.author_id,'SaveReason',rev.save_reason))::text
 from public.records root join public.record_revisions rev on rev.record_id=root.record_id and rev.revision_id=root.current_revision_id where root.record_id='%s'`, recordID)
	var persisted struct {
		RevisionID string
		Hash       string
		Values     records.CompleteRevisionValues
	}
	if err := json.Unmarshal(recoveryFixtureSQL(t, ctx, db, query), &persisted); err != nil || persisted.RevisionID == "" {
		t.Fatalf("read fixture revision: %v", err)
	}
	if len(persisted.Values.EvidenceSnapshotIDs) != 0 {
		t.Fatal("fixture revision already contains evidence")
	}
	original, err := records.NormalizeCompleteRevisionInput(persisted.Values)
	if err != nil {
		t.Fatalf("normalize original fixture revision: %v", err)
	}
	originalHash := original.CanonicalHash()
	if fmt.Sprintf("%x", originalHash) != persisted.Hash {
		t.Fatal("reconstructed fixture revision does not match its stored canonical hash")
	}
	persisted.Values.EvidenceSnapshotIDs = []string{"evs_recoverycopy", "evs_recoveryparent"}
	updated, err := records.NormalizeCompleteRevisionInput(persisted.Values)
	if err != nil {
		t.Fatalf("normalize fixture revision with comparison evidence: %v", err)
	}
	return persisted.RevisionID, originalHash, updated.CanonicalHash()
}

func recoveryAssertReadableComparison(t *testing.T, fixture *ordinaryColdFixture, recordID, revisionID, body, attachmentID string) {
	t.Helper()
	var response struct {
		RecordID string `json:"record_id"`
		Current  struct {
			RecordID            string   `json:"record_id"`
			RevisionID          string   `json:"revision_id"`
			BodyMarkdown        string   `json:"body_markdown"`
			AttachmentIDs       []string `json:"attachment_ids"`
			EvidenceSnapshotIDs []string `json:"evidence_snapshot_ids"`
		} `json:"current"`
	}
	if err := json.Unmarshal(fixture.requestHTTP(t, 200, "GET", "/api/records/"+recordID, nil, nil), &response); err != nil {
		t.Fatalf("decode fixture record: %v", err)
	}
	if response.RecordID != recordID || response.Current.RecordID != recordID || response.Current.RevisionID != revisionID || response.Current.BodyMarkdown != body ||
		!slices.Equal(response.Current.AttachmentIDs, []string{attachmentID}) || !slices.Equal(response.Current.EvidenceSnapshotIDs, []string{"evs_recoverycopy", "evs_recoveryparent"}) {
		t.Fatalf("fixture record or its ordered evidence changed: %+v", response)
	}
}

// The certified enclosing result identifies a copy and its certified source;
// both enclosing result and copy belong to the same saved revision.
func recoverySeedCertifiedComparison(t *testing.T, ctx context.Context, db, recordID string) string {
	t.Helper()
	revisionID, originalHash, updatedHash := recoveryComparisonRevisionHashes(t, ctx, db, recordID)
	visibility, err := recordauth.NormalizeVisibilityScope(recordauth.VisibilityScope{
		Version: recordauth.VisibilityScopeVersionV1, Kind: recordauth.VisibilityKindProject,
		ProjectID: recordauth.ProjectIDDefault, PolicyVersion: recordauth.PolicyVersionV1, PolicyRevision: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	authorization, err := recordauth.NormalizeSourceAuthorization(recordauth.SourceAuthorization{
		Version: recordauth.SourceAuthorizationVersionV1, Kind: recordauth.SourceKindTarget,
		SourceID: "tg_0123456789abcdef", State: recordauth.SourceStateLive,
		CaptureScope: visibility, CurrentScope: &visibility,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 14, 10, 0, 0, 0, time.UTC)
	window := evidence.TimeWindow{Start: now.Add(-time.Hour), End: now}
	identity := evidence.IdentitySnapshot{Type: "target", ID: authorization.SourceID, Fields: map[string]string{"display_name": "Evidence target"}}
	envelope := evidence.SnapshotEnvelope{
		Key: evidence.ComparisonResultV1Key(), Subject: identity, Source: identity,
		Authorization: authorization, RequestedWindow: window, ActualWindow: window,
		ObservedAt: now, CapturedAt: now.Add(time.Minute), ReferencedAt: now.Add(2 * time.Minute),
		SourceRevision: "revision-1", SourceWatermark: "watermark-1", SourceDigest: sha256.Sum256([]byte("restore comparison source")),
		ProducerVersion: "comparison-result/v1", CalculationVersion: evidence.ComparisonCalculationVersion,
		Units:   evidence.UnitsSemantics{Status: evidence.UnitsNotApplicable, Reason: "comparison result metadata"},
		Quality: evidence.Quality{Status: evidence.QualityComplete, SampleCount: 2}, Sensitivity: evidence.SensitivityNormal,
		ActualPrecision: evidence.DurationSemantics{Applicable: false, Reason: "comparison result metadata"},
		BucketWidth:     evidence.DurationSemantics{Applicable: false, Reason: "comparison result metadata"},
		QuotaOutcome:    evidence.QuotaOutcome{Status: evidence.QuotaAllowed},
		Retention:       evidence.RetentionSemantics{Immutable: true, Scope: evidence.RetentionScopeRecordRevision, SourceDeletion: evidence.SourceDeletionSnapshotRetained},
	}
	kind, err := evidence.NewComparisonResultKind()
	if err != nil {
		t.Fatal(err)
	}
	payload := map[string]any{
		"version": "comparison_result/v1", "baseline_index": 0, "alignment": string(evidence.CoverageActual),
		"requested_from": "2026-08-10T11:00:00Z", "requested_to": "2026-08-10T12:00:00Z",
		"tolerance_seconds": int64(60), "digest": strings.Repeat("ab", 32), "registry_version": "evidence-kinds/v1",
		"calculation_version": evidence.ComparisonCalculationVersion,
		"items": []any{
			map[string]any{"original_snapshot_id": "evs_recoverysourcea", "copied_snapshot_id": "evs_recoveryitema", "hash": strings.Repeat("11", 32), "kind": evidence.MonitoringProbeV2Key().String(), "revision_context": string(evidence.RevisionContextNotApplicable)},
			map[string]any{"original_snapshot_id": "evs_recoverysourceb", "copied_snapshot_id": "evs_recoveryitemb", "hash": strings.Repeat("22", 32), "kind": evidence.MonitoringProbeV2Key().String(), "revision_context": string(evidence.RevisionContextNotApplicable)},
		},
		"warnings": []any{}, "system_differences": []any{}, "available_kinds": []any{evidence.MonitoringProbeV2Key().String()},
	}
	snapshot, _, err := evidence.NewCanonicalSnapshot(kind.Descriptor(), envelope, payload, evidence.RedactionNormalOnly)
	if err != nil {
		t.Fatal(err)
	}
	sourceDigest := snapshot.Hash()
	parentPayload := map[string]any{
		"version": "comparison_result/v1", "baseline_index": 0, "alignment": string(evidence.CoverageActual),
		"requested_from": "2026-08-10T11:00:00Z", "requested_to": "2026-08-10T12:00:00Z",
		"tolerance_seconds": int64(60), "digest": strings.Repeat("cd", 32), "registry_version": "evidence-kinds/v1",
		"calculation_version": evidence.ComparisonCalculationVersion,
		"items": []any{
			map[string]any{"original_snapshot_id": "evs_recoverysource", "copied_snapshot_id": "evs_recoverycopy", "hash": fmt.Sprintf("%x", sourceDigest), "kind": evidence.ComparisonResultV1Key().String(), "revision_context": string(evidence.RevisionContextNotApplicable)},
			map[string]any{"original_snapshot_id": "evs_recoverysourceb", "copied_snapshot_id": "evs_recoveryitemb", "hash": strings.Repeat("22", 32), "kind": evidence.MonitoringProbeV2Key().String(), "revision_context": string(evidence.RevisionContextNotApplicable)},
		},
		"warnings": []any{}, "system_differences": []any{}, "available_kinds": []any{evidence.ComparisonResultV1Key().String(), evidence.MonitoringProbeV2Key().String()},
	}
	parent, _, err := evidence.NewCanonicalSnapshot(kind.Descriptor(), envelope, parentPayload, evidence.RedactionNormalOnly)
	if err != nil {
		t.Fatal(err)
	}
	envelope = snapshot.Envelope()
	compress := func(canonical []byte) []byte {
		t.Helper()
		var compressed bytes.Buffer
		zip, err := gzip.NewWriterLevel(&compressed, gzip.BestCompression)
		if err != nil {
			t.Fatal(err)
		}
		zip.Header.ModTime, zip.Header.OS = time.Unix(0, 0).UTC(), 255
		if _, err = zip.Write(canonical); err != nil {
			t.Fatal(err)
		}
		if err = zip.Close(); err != nil {
			t.Fatal(err)
		}
		return compressed.Bytes()
	}
	compressed, parentCompressed := compress(snapshot.Bytes()), compress(parent.Bytes())
	jsonSQL := func(value any) string {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf("convert_from(decode('%x','hex'),'UTF8')::jsonb", encoded)
	}
	parentDigest := parent.Hash()
	sql := fmt.Sprintf(`begin; set local session_replication_role=replica;
insert into public.evidence_payloads(payload_digest,canonical_size_bytes,compressed_size_bytes,compressed_payload) values
 (decode('%x','hex'),%d,%d,decode('%x','hex')),(decode('%x','hex'),%d,%d,decode('%x','hex'));
insert into public.evidence_snapshots(snapshot_id,record_id,kind,schema_version,source_kind,source_id,subject_identity_snapshot,source_identity_snapshot,capture_authorization,capture_authorization_digest,requested_started_at,requested_ended_at,actual_started_at,actual_ended_at,observed_at,captured_at,referenced_at,source_revision,source_watermark,source_digest,producer_version,calculation_version,actual_precision,bucket_width,unit_semantics,quality,quota_outcome,retention,sensitivity_level,redaction,canonical_hash,logical_size_bytes,payload_digest)
select id,'%s','comparison.result',1,'target','tg_0123456789abcdef',%s,%s,%s,decode('%x','hex'),'%s','%s','%s','%s','%s','%s','%s','revision-1','watermark-1',decode('%x','hex'),'comparison-result/v1','%s',%s,%s,%s,%s,%s,%s,'normal',%s,decode(hash,'hex'),size,decode(hash,'hex') from (values ('evs_recoverysource','%x',%d),('evs_recoverycopy','%x',%d),('evs_recoveryparent','%x',%d)) as snapshots(id,hash,size);
insert into public.comparison_result_dependencies(result_snapshot_id,source_record_id,source_snapshot_id) values
 ('evs_recoverysource','rec_recoverysourcea','evs_recoverysourcea'),('evs_recoverysource','rec_recoverysourceb','evs_recoverysourceb'),
 ('evs_recoveryparent','%s','evs_recoverysource'),('evs_recoveryparent','rec_recoverysourceb','evs_recoverysourceb');
insert into public.comparison_result_dependency_index_completions(result_snapshot_id,payload_digest) values ('evs_recoverysource',decode('%x','hex')),('evs_recoveryparent',decode('%x','hex'));
insert into public.evidence_copy_lineage(snapshot_id,copied_from_snapshot_id,copy_reason) values('evs_recoverycopy','evs_recoverysource','explicit comparison copy');
with updated as (
 update public.record_revisions rev set canonical_hash=decode('%x','hex') from public.records root
 where root.record_id='%s' and root.current_revision_id='%s' and rev.record_id=root.record_id and rev.revision_id=root.current_revision_id and rev.canonical_hash=decode('%x','hex')
 returning rev.record_id,rev.revision_id
)
insert into public.record_revision_evidence(record_id,revision_id,ordinal,snapshot_id)
select updated.record_id,updated.revision_id,v.ord,v.snapshot_id from updated
cross join (values (0,'evs_recoverycopy'),(1,'evs_recoveryparent')) v(ord,snapshot_id)
returning snapshot_id; commit;`,
		sourceDigest, snapshot.Size(), len(compressed), compressed, parentDigest, parent.Size(), len(parentCompressed), parentCompressed, recordID,
		jsonSQL(envelope.Subject), jsonSQL(envelope.Source), jsonSQL(envelope.Authorization), envelope.Authorization.Digest,
		window.Start.Format(time.RFC3339), window.End.Format(time.RFC3339), window.Start.Format(time.RFC3339), window.End.Format(time.RFC3339),
		envelope.ObservedAt.Format(time.RFC3339), envelope.CapturedAt.Format(time.RFC3339), envelope.ReferencedAt.Format(time.RFC3339),
		envelope.SourceDigest, envelope.CalculationVersion, jsonSQL(envelope.ActualPrecision), jsonSQL(envelope.BucketWidth),
		jsonSQL(envelope.Units), jsonSQL(envelope.Quality), jsonSQL(envelope.QuotaOutcome), jsonSQL(envelope.Retention), jsonSQL(envelope.Redaction),
		sourceDigest, snapshot.Size(), sourceDigest, snapshot.Size(), parentDigest, parent.Size(), recordID, sourceDigest, parentDigest,
		updatedHash, recordID, revisionID, originalHash)
	if got := strings.Fields(string(recoveryFixtureSQL(t, ctx, db, sql))); len(got) != 2 || !slices.Contains(got, "evs_recoverycopy") || !slices.Contains(got, "evs_recoveryparent") {
		t.Fatalf("fixture revision changed before atomic evidence update: %v", got)
	}
	return revisionID
}

// The authenticated archive contains an audit row whose individual values pass
// the schema, but whose event and subject cannot belong together.
func recoveryCorruptCollaborationArchive(t *testing.T, ctx context.Context, source *ordinaryColdFixture, db, recordID, parent, backup, restore string, backupArgs []string, recipient, keyPath string) {
	t.Helper()
	id := coldRandom(t, 8)
	setEvent := func(from, to string) {
		t.Helper()
		changed := recoveryFixtureSQL(t, ctx, db, fmt.Sprintf(`begin; set local session_replication_role=replica;
			with changed as (update public.record_notification_audit_summaries set event_kind='%s'
			where notification_id='rnt_'||repeat('9',64) and record_id='%s' and event_kind='%s' and subject_kind='action' returning 1)
			select count(*) from changed; commit;`, to, recordID, from))
		if strings.TrimSpace(string(changed)) != "1" {
			t.Fatal("could not change the single fixture audit event")
		}
	}
	setEvent("action_completed", "record_owner_changed")
	defer setEvent("record_owner_changed", "action_completed")
	archive := filepath.Join(parent, "corrupt-collaboration-"+id+".age")
	createArgs := append(append([]string{"create"}, backupArgs...), "--archive", archive, "--recipient", recipient)
	recoveryCLI(t, ctx, "corrupt-collaboration-backup", true, backup, createArgs...)
	recoveryCLI(t, ctx, "corrupt-collaboration-backup-verify", true, backup, "verify", "--project-directory", source.work, "--archive", archive, "--identity-file", keyPath)
	target := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "corrupt-collaboration-"+id), project: "hfcorruptcollab" + id, operation: "corruptcollab" + id, overlay: source.overlay}
	defer target.cleanup(t)
	args := []string{"--project-directory", target.work, "--project-name", target.project, "--archive", archive, "--identity-file", keyPath}
	recoveryCLIFailure(t, ctx, "corrupt-collaboration-apply", "restore evidence recovery failed: inconsistent survivor notification audit", restore, append([]string{"apply"}, args...)...)
	if _, err := os.Lstat(target.work); !os.IsNotExist(err) {
		t.Fatal("archive with incompatible collaboration audit published a target")
	}
}

// Create ordinary authenticated archives from the same source with incomplete
// provenance and with a damaged private payload. Each target is independent.
func recoveryEvidenceBoundaryCases(t *testing.T, ctx context.Context, source *ordinaryColdFixture, db, parent, mode, backup, restore string, backupArgs []string, recipient, keyPath string, orphanDigest [32]byte, compressed []byte) {
	t.Helper()
	const payloadSetSQL = `select coalesce(string_agg(encode(payload_digest,'hex') || ':' || canonical_size_bytes || ':' || compressed_size_bytes || ':' || encode(compressed_payload,'hex') || ':' || extract(epoch from created_at)::text, ',' order by payload_digest),'') from public.evidence_payloads`
	payloadSet := recoveryFixtureSQL(t, ctx, db, payloadSetSQL)
	recoveryFixtureSQL(t, ctx, db, `begin; set local session_replication_role=replica;
 delete from public.comparison_result_dependencies where result_snapshot_id in ('evs_recoverysource','evs_recoveryparent','evs_recoverycopy');
 delete from public.comparison_result_dependency_index_completions where result_snapshot_id in ('evs_recoverysource','evs_recoveryparent','evs_recoverycopy'); commit;`)
	defer recoveryFixtureSQL(t, ctx, db, fmt.Sprintf(`begin; set local session_replication_role=replica;
 update public.evidence_payloads set compressed_payload=decode('%x','hex') where payload_digest=decode('%x','hex');
 insert into public.comparison_result_dependencies(result_snapshot_id,source_record_id,source_snapshot_id) values
 ('evs_recoverysource','rec_recoverysourcea','evs_recoverysourcea'),('evs_recoverysource','rec_recoverysourceb','evs_recoverysourceb'),
 ('evs_recoveryparent',(select record_id from public.evidence_snapshots where snapshot_id='evs_recoverysource'),'evs_recoverysource'),('evs_recoveryparent','rec_recoverysourceb','evs_recoverysourceb');
 insert into public.comparison_result_dependency_index_completions(result_snapshot_id,payload_digest) select snapshot_id,payload_digest from public.evidence_snapshots where snapshot_id in ('evs_recoverysource','evs_recoveryparent'); commit;`, compressed, orphanDigest))
	create := func(label string) string {
		t.Helper()
		archive := filepath.Join(parent, label+".age")
		args := append(append([]string{"create"}, backupArgs...), "--archive", archive, "--recipient", recipient)
		recoveryCLI(t, ctx, label+"-backup", true, backup, args...)
		recoveryCLI(t, ctx, label+"-backup-verify", true, backup, "verify", "--project-directory", source.work, "--archive", archive, "--identity-file", keyPath)
		return archive
	}
	t.Run("legacy incomplete preserves payloads", func(t *testing.T) {
		archive := create("legacy-evidence")
		id := coldRandom(t, 8)
		target := &ordinaryColdFixture{ctx: ctx, work: filepath.Join(parent, "legacy-"+id), project: "hflegacy" + id, operation: "legacy" + id, overlay: source.overlay}
		if mode == "network" {
			target.proxyNetwork = target.project + "-proxy"
			coldCommand(t, ctx, "/usr/bin/docker", "network", "create", "--label", "com.houfeng.fixture="+target.project, target.proxyNetwork)
		}
		defer target.cleanup(t)
		args := []string{"--project-directory", target.work, "--project-name", target.project, "--archive", archive, "--identity-file", keyPath}
		recoveryCLI(t, ctx, "legacy-evidence-apply", true, restore, append([]string{"apply"}, args...)...)
		operation := coldSuccessorRead(t, target.work+".houfeng-restore/operation.json")
		recoveryCLI(t, ctx, "legacy-evidence-replay", true, restore, append([]string{"apply"}, args...)...)
		if !bytes.Equal(operation, coldSuccessorRead(t, target.work+".houfeng-restore/operation.json")) {
			t.Fatal("legacy replay changed its receipt")
		}
		for _, label := range []string{"legacy-evidence-apply", "legacy-evidence-replay"} {
			var report struct {
				EvidenceRecovery string `json:"evidence_recovery"`
			}
			if json.Unmarshal(coldSuccessorRead(t, filepath.Join("/root/fixture-evidence", label+".log")), &report) != nil || report.EvidenceRecovery != "legacy-incomplete" {
				t.Fatalf("%s omitted legacy-incomplete outcome", label)
			}
		}
		target.compose(t, "up", "--wait", "db")
		targetDB := recoveryDatabase(t, target)
		if !bytes.Equal(payloadSet, recoveryFixtureSQL(t, ctx, targetDB, payloadSetSQL)) {
			t.Fatal("legacy restore changed the payload set")
		}
		proof := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, targetDB, fmt.Sprintf(`select (select count(*) from public.evidence_payloads where payload_digest=decode('%x','hex'))::text || '|' || (select count(*) from public.comparison_result_dependency_index_completions where result_snapshot_id in ('evs_recoveryparent','evs_recoverycopy'))::text`, orphanDigest))))
		if proof != "1|0" {
			t.Fatalf("legacy restore did not preserve the orphan and incomplete comparison: %s", proof)
		}
	})
	t.Run("corrupt authenticated archive refuses publication", func(t *testing.T) {
		recoveryFixtureSQL(t, ctx, db, fmt.Sprintf(`begin; set local session_replication_role=replica; update public.evidence_payloads set compressed_payload=set_byte(compressed_payload,0,(get_byte(compressed_payload,0)+1)%%256) where payload_digest=decode('%x','hex'); commit;`, orphanDigest))
		archive := create("corrupt-evidence")
		id := coldRandom(t, 8)
		target := filepath.Join(parent, "corrupt-"+id)
		args := []string{"--project-directory", target, "--project-name", "hfcorrupt" + id, "--archive", archive, "--identity-file", keyPath}
		recoveryCLIFailure(t, ctx, "corrupt-evidence-apply", "restore evidence recovery failed: invalid orphan payload", restore, append([]string{"apply"}, args...)...)
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Fatal("corrupt authenticated archive published a target")
		}
	})
}

// These are all the source, canonical payload, lineage, shared revision and
// certified index rows; the only rows allowed to change are the copy index.
func recoveryComparisonBaseline(t *testing.T, ctx context.Context, db string) []byte {
	t.Helper()
	return recoveryFixtureSQL(t, ctx, db, `select jsonb_build_object(
 'snapshots',(select jsonb_agg(to_jsonb(s) order by s.snapshot_id) from public.evidence_snapshots s where s.snapshot_id in ('evs_recoverysource','evs_recoverycopy','evs_recoveryparent')),
 'payloads',(select jsonb_agg(to_jsonb(p) order by p.payload_digest) from public.evidence_payloads p where exists (select 1 from public.evidence_snapshots s where s.snapshot_id in ('evs_recoverysource','evs_recoverycopy','evs_recoveryparent') and s.payload_digest=p.payload_digest)),
 'lineage',(select jsonb_agg(to_jsonb(l) order by l.snapshot_id) from public.evidence_copy_lineage l where l.snapshot_id='evs_recoverycopy'),
 'references',(select jsonb_agg(to_jsonb(r) order by r.ordinal) from public.record_revision_evidence r where r.snapshot_id in ('evs_recoverycopy','evs_recoveryparent')),
 'dependencies',(select jsonb_agg(to_jsonb(d) order by d.result_snapshot_id,d.source_record_id) from public.comparison_result_dependencies d where d.result_snapshot_id in ('evs_recoverysource','evs_recoveryparent')),
 'completions',(select jsonb_agg(to_jsonb(c) order by c.result_snapshot_id) from public.comparison_result_dependency_index_completions c where c.result_snapshot_id in ('evs_recoverysource','evs_recoveryparent'))
 )::text`)
}

func recoveryAssertCertifiedComparison(t *testing.T, ctx context.Context, db string, baseline []byte) {
	t.Helper()
	got := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, `select (select count(*) from public.comparison_result_dependency_index_completions c join public.evidence_snapshots s on s.snapshot_id=c.result_snapshot_id and s.payload_digest=c.payload_digest and s.canonical_hash=c.payload_digest where c.result_snapshot_id='evs_recoverycopy')::text || '|' || coalesce((select string_agg(source_record_id || ':' || coalesce(source_revision_id,'') || ':' || coalesce(source_snapshot_id,''), ',' order by source_record_id,coalesce(source_revision_id,''),coalesce(source_snapshot_id,'')) from public.comparison_result_dependencies where result_snapshot_id='evs_recoverycopy'),'')`)))
	if got != "1|rec_recoverysourcea::evs_recoverysourcea,rec_recoverysourceb::evs_recoverysourceb" {
		t.Fatalf("restored comparison copy certificate and normalized dependencies = %s", got)
	}
	if len(baseline) == 0 || !bytes.Equal(baseline, recoveryComparisonBaseline(t, ctx, db)) {
		t.Fatal("restore changed comparison source, canonical payload, lineage, revision references or parent certificates")
	}
}

const recoverySourceImage = "sha256:7b6b82215cd3d4e570d8176d4f2092fb1bc6b3d1051fbe85ee05f37898be425e"
const recoveryManagedPredecessorImage = "sha256:ef5fbf0e3e810832e1021d9e556cd1e371c9f60deb846fd93b903d9fbbff2938"
const recoveryC84PredecessorImage = "sha256:d0f39d2c871dce96c4ac01909173fcfa3d7e9079015887ce03cdacaa5ff66e3a"

func recoveryAssertC87Source(t *testing.T, ctx context.Context, source *ordinaryColdFixture, image string) {
	t.Helper()
	ids := strings.Fields(string(source.compose(t, "ps", "--all", "--quiet", "houfeng")))
	if len(ids) != 1 || strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", "{{.Image}}", ids[0]))) != image {
		t.Fatal("recovery source is not running the candidate image")
	}
	recoveryAssertC87Ledger(t, ctx, recoveryDatabase(t, source), source.targetC88, source.targetC89, source.targetC90, source.targetC91, source.targetC92)
}

func recoveryAssertC87Ledger(t *testing.T, ctx context.Context, db string, targetC88, targetC89, targetC90, targetC91 bool, c92 ...bool) {
	t.Helper()
	query := `select count(*) filter (where name='0085_ordinary_compose_retained_attachment_gc.sql')::text || '|' ||
		count(*) filter (where name='0087_record_deletion_s3_v2.sql')::text || '|' ||
		count(*) filter (where name='0088_record_trash_policy.sql')::text || '|' ||
		count(*) filter (where name='0089_record_trash_policy_opt_in.sql')::text || '|' ||
		count(*) filter (where name='0090_record_pdf_cleanup.sql')::text || '|' ||
		count(*) filter (where name='0091_telemetry_windows.sql')::text || '|' ||
		count(*) filter (where name='0092_host_io_pressure.sql')::text || '|' ||
		count(*) filter (where name like '0086\_%' escape '\')::text from public.schema_migrations`
	want := "1|1|0|0|0|0|0|0"
	if targetC88 {
		want = "1|1|1|0|0|0|0|0"
	}
	if targetC89 {
		want = "1|1|1|1|0|0|0|0"
	}
	if targetC90 {
		want = "1|1|1|1|1|0|0|0"
	}
	if targetC91 {
		want = "1|1|1|1|1|1|0|0"
	}
	if len(c92) > 0 && c92[0] {
		want = "1|1|1|1|1|1|1|0"
	}
	if got := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, query))); got != want {
		t.Fatalf("recovery database does not contain the expected ordinary ledger: %s", got)
	}
}

func recoveryAssertSourceReport(t *testing.T, source string, labels ...string) {
	t.Helper()
	for _, label := range labels {
		var report struct {
			Identity struct {
				Build string `json:"build"`
			} `json:"identity"`
		}
		if err := json.Unmarshal(coldSuccessorRead(t, filepath.Join("/root/fixture-evidence", label+".log")), &report); err != nil || report.Identity.Build != source {
			t.Fatalf("%s did not report the release source identity", label)
		}
	}
}

func recoveryFixtureMode(t *testing.T) (bool, string) {
	t.Helper()
	mixed := os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_MIXED") == "1"
	if mixed {
		t.Fatal("C83-to-C84 recovery requires the matching C84 verification checkout")
	}
	mode := os.Getenv("HOUFENG_ORDINARY_COMPOSE_RECOVERY_PROXY")
	if mode == "" {
		mode = "network"
	}
	if mode != "network" && mode != "host" {
		t.Fatal("fixture proxy must be network or host")
	}
	return mixed, mode
}

func recoverySelectedArgs(args []string, mixed bool, image string) []string {
	result := append([]string(nil), args...)
	if mixed {
		result = append(result, "--target-image-id", image)
	}
	return result
}

func recoveryAssertReports(t *testing.T, source, target string, labels ...string) {
	t.Helper()
	for _, label := range labels {
		var report struct {
			Identity struct {
				Build string `json:"build"`
			} `json:"identity"`
			Target string `json:"target_image_id"`
		}
		if err := json.Unmarshal(coldSuccessorRead(t, filepath.Join("/root/fixture-evidence", label+".log")), &report); err != nil || report.Identity.Build != source || report.Target != target {
			t.Fatalf("%s did not report the independent source and target image identities", label)
		}
	}
}

func recoveryAssertSameBuildReports(t *testing.T, source string, labels ...string) {
	t.Helper()
	recoveryAssertSourceReport(t, source, labels...)
	for _, label := range labels {
		var report map[string]json.RawMessage
		if err := json.Unmarshal(coldSuccessorRead(t, filepath.Join("/root/fixture-evidence", label+".log")), &report); err != nil {
			t.Fatalf("%s did not produce a JSON report", label)
		}
		if _, present := report["target_image_id"]; present {
			t.Fatalf("%s changed the same-build report shape", label)
		}
	}
}

func recoveryAssertSchema(t *testing.T, ctx context.Context, db string, successor bool) {
	t.Helper()
	query := `select exists(select 1 from public.schema_migrations where name='0083_compose_local_restore.sql')::text || '|' || exists(select 1 from public.schema_migrations where name='0084_compose_source_membership.sql')::text || '|' || coalesce((select (l.manifest_digest=h.manifest_digest)::text from record_platform_internal.record_birth_launch_state l join public.app_acl_manifest_head h on h.singleton join public.app_acl_manifest_revisions m on m.manifest_revision=h.manifest_revision and m.manifest_digest=h.manifest_digest where l.singleton),'false')`
	want := "true|false|true"
	if successor {
		want = "true|true|true"
	}
	if got := strings.TrimSpace(string(recoveryFixtureSQL(t, ctx, db, query))); got != want {
		t.Fatalf("unexpected schema and launch manifest state: %s", got)
	}
}

func recoveryMixedInvalidTargets(t *testing.T, ctx context.Context, binary, parent, archive, key, id, candidate string) {
	t.Helper()
	// The copied restore CLI still matches this image. Its C83 admin makes the
	// target fail contract eligibility after executable matching succeeds.
	admin := recoveryExtractCLI(t, ctx, recoverySourceImage, parent, "houfeng-record-platform-admin")
	if err := os.Chmod(admin, 0755); err != nil {
		t.Fatal(err)
	}
	container := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "create", "--network", "none", "--entrypoint", "/bin/false", candidate)))
	if !fenceID.MatchString(container) {
		t.Fatal("invalid eligibility fixture container identity")
	}
	coldCommand(t, ctx, "/usr/bin/docker", "cp", admin, container+":/usr/local/bin/houfeng-record-platform-admin")
	unsupported := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "commit", container)))
	coldCommand(t, ctx, "/usr/bin/docker", "rm", container)
	if !strings.HasPrefix(unsupported, "sha256:") || !fenceID.MatchString(strings.TrimPrefix(unsupported, "sha256:")) || unsupported == candidate {
		t.Fatal("invalid eligibility fixture image identity")
	}
	defer coldCommand(t, ctx, "/usr/bin/docker", "image", "rm", unsupported)
	for _, tc := range []struct{ name, image, want string }{
		{"malformed", "not-an-image", "restore bundle does not contain immutable image identities"},
		{"unavailable", "sha256:" + strings.Repeat("0", 64), "restore requires the exact locally available images"},
		{"wrong-controller", recoverySourceImage, "restore controller does not match the candidate image"},
		{"unsupported", unsupported, "unsupported forward restore contracts"},
	} {
		target := filepath.Join(parent, "invalid-"+tc.name)
		args := []string{"--project-directory", target, "--project-name", "hfinvalid" + strings.ReplaceAll(tc.name, "-", "") + id, "--archive", archive, "--identity-file", key, "--target-image-id", tc.image}
		recoveryCLIFailure(t, ctx, "invalid-plan-"+tc.name, tc.want, binary, append([]string{"plan"}, args...)...)
		if _, err := os.Lstat(target + ".houfeng-restore"); !os.IsNotExist(err) {
			t.Fatalf("%s plan created restore state", tc.name)
		}
		recoveryCLIFailure(t, ctx, "invalid-apply-"+tc.name, tc.want, binary, append([]string{"apply"}, args...)...)
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Fatalf("%s target was published", tc.name)
		}
		var receipt struct {
			Stage string `json:"stage"`
		}
		if err := json.Unmarshal(coldSuccessorRead(t, target+".houfeng-restore/operation.json"), &receipt); err != nil || receipt.Stage != "created" {
			t.Fatalf("%s apply reached the database stage: %q", tc.name, receipt.Stage)
		}
	}
}

func recoveryAssertReplay(t *testing.T, ctx context.Context, binary string, args, selected []string, source string) {
	t.Helper()
	recoveryCLI(t, ctx, "restore-exact-replay", true, binary, append([]string{"apply"}, selected...)...)
	recoveryCLIFailure(t, ctx, "restore-replay-omitted", "", binary, append([]string{"apply"}, args...)...)
	recoveryCLIFailure(t, ctx, "restore-replay-substituted", "", binary, append([]string{"apply"}, recoverySelectedArgs(args, true, source)...)...)
	recoveryCLI(t, ctx, "restore-verify-after-refusals", true, binary, append([]string{"verify"}, args...)...)
}

// Capture the authenticated archive and the stopped target independently of
// the replay commands, then compare them at each publication boundary.
func recoverySameBuildIdentity(t *testing.T, ctx context.Context, target *ordinaryColdFixture, archive, key, image string) (func(), func()) {
	t.Helper()
	opdir := target.work + ".houfeng-restore"
	paths := []string{filepath.Join(opdir, "operation.json"), filepath.Join(opdir, "inventory.jsonl"), filepath.Join(target.work, "data", "attachments", ".houfeng-local-namespace")}
	contents := make([][]byte, len(paths))
	infos := make([]os.FileInfo, len(paths))
	for i, path := range paths {
		contents[i] = coldSuccessorRead(t, path)
		var err error
		infos[i], err = os.Lstat(path)
		if err != nil {
			t.Fatalf("cannot inspect stopped restore file: %v", err)
		}
	}
	var receipt struct {
		Version          int                                `json:"version"`
		Target           string                             `json:"target"`
		Project          string                             `json:"project"`
		Stage            string                             `json:"stage"`
		ManifestSHA256   string                             `json:"manifest_sha256"`
		InventorySHA256  string                             `json:"inventory_sha256"`
		MarkerSHA256     string                             `json:"marker_sha256"`
		SystemID         string                             `json:"system_id"`
		DatabaseID       string                             `json:"database_id"`
		EvidenceRecovery string                             `json:"evidence_recovery"`
		Identity         recordbackup.ComposeBundleIdentity `json:"identity"`
	}
	if json.Unmarshal(contents[0], &receipt) != nil || receipt.Version != 3 || receipt.Target != target.work || receipt.Project != target.project || receipt.Stage != "published" || receipt.EvidenceRecovery != "verified" || receipt.Identity.Build != image || receipt.Identity.DatabaseImage == "" || receipt.SystemID == "" || !fenceID.MatchString(receipt.DatabaseID) {
		t.Fatal("same-build restore did not persist its published v3 receipt")
	}
	summary, err := recordbackup.OpenComposeBundle(ctx, archive, "", key)
	if err != nil || summary.Identity != receipt.Identity || summary.ManifestSHA256 != receipt.ManifestSHA256 {
		t.Fatal("published receipt does not match the authenticated archive manifest")
	}
	inventoryDigest, markerDigest := sha256.Sum256(contents[1]), sha256.Sum256(contents[2])
	if hex.EncodeToString(inventoryDigest[:]) != receipt.InventorySHA256 || hex.EncodeToString(markerDigest[:]) != receipt.MarkerSHA256 {
		t.Fatal("published inventory or namespace does not match its receipt")
	}
	assertIdentity := func() {
		t.Helper()
		for _, filter := range []string{"label=com.docker.compose.project=" + target.project, "id=" + receipt.DatabaseID} {
			if len(bytes.TrimSpace(coldCommand(t, ctx, "/usr/bin/docker", "ps", "-q", "--filter", filter))) != 0 {
				t.Fatal("same-build replay target is running")
			}
		}
		for i, path := range paths {
			if !bytes.Equal(coldSuccessorRead(t, path), contents[i]) {
				t.Fatal("same-build replay changed the receipt, inventory or namespace")
			}
		}
		out := coldCommand(t, ctx, "/usr/bin/docker", "run", "--rm", "--pull=never", "--network=none", "--read-only", "--user=999:999", "--mount", "type=bind,src="+filepath.Join(target.work, "data", "postgres")+",dst=/var/lib/postgresql/data,readonly", "--entrypoint", "pg_controldata", receipt.Identity.DatabaseImage, "/var/lib/postgresql/data")
		for _, line := range strings.Split(string(out), "\n") {
			key, value, found := strings.Cut(line, ":")
			if found && strings.TrimSpace(key) == "Database system identifier" {
				if strings.TrimSpace(value) != receipt.SystemID {
					t.Fatal("stopped PostgreSQL identity does not match its receipt")
				}
				return
			}
		}
		t.Fatal("could not read stopped PostgreSQL identity")
	}
	assertUnwritten := func() {
		t.Helper()
		for i, path := range paths {
			after, err := os.Lstat(path)
			if err != nil {
				t.Fatalf("cannot inspect replayed restore file: %v", err)
			}
			beforeStat, beforeOK := infos[i].Sys().(*syscall.Stat_t)
			afterStat, afterOK := after.Sys().(*syscall.Stat_t)
			if !beforeOK || !afterOK || !os.SameFile(infos[i], after) || !infos[i].ModTime().Equal(after.ModTime()) || beforeStat.Ctim != afterStat.Ctim {
				t.Fatal("exact same-build replay rewrote a stopped restore file")
			}
		}
	}
	assertIdentity()
	return assertIdentity, assertUnwritten
}

func recoveryFixtureSQL(t *testing.T, ctx context.Context, db, query string) []byte {
	t.Helper()
	return coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", db, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", query)
}

func recoveryExtractCLI(t *testing.T, ctx context.Context, image, parent, name string) string {
	t.Helper()
	id := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "create", "--network", "none", "--entrypoint", "/bin/false", image)))
	if !fenceID.MatchString(id) {
		t.Fatal("invalid extraction container identity")
	}
	path := filepath.Join(parent, name)
	coldCommand(t, ctx, "/usr/bin/docker", "cp", id+":/usr/local/bin/"+name, path)
	coldCommand(t, ctx, "/usr/bin/docker", "rm", id)
	if err := os.Chmod(path, 0500); err != nil {
		t.Fatal(err)
	}
	return path
}

func recoveryCaptureWithLiveReads(t *testing.T, ctx context.Context, source *ordinaryColdFixture, attachment string, content []byte, binary, label string, args []string, beforeSnapshot func(*os.File)) {
	t.Helper()
	dir := filepath.Join(source.work, "maintenance", "backup")
	effect, err := os.Open(filepath.Join(dir, "effects"))
	if err != nil {
		t.Fatal(err)
	}
	defer effect.Close()
	intent, err := os.Open(filepath.Join(dir, "intent"))
	if err != nil {
		t.Fatal(err)
	}
	defer intent.Close()
	if err := unix.Flock(int(effect.Fd()), unix.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	defer unix.Flock(int(effect.Fd()), unix.LOCK_UN)

	// Hold one in-flight effect open at the actual shared gate. The production
	// controller must close admission before waiting to finish the cut.
	commandCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(commandCtx, binary, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin"}
	logFile, err := os.OpenFile(filepath.Join("/root/fixture-evidence", label+".log"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.Now().Add(45 * time.Second)
	for {
		if err := unix.Flock(int(intent.Fd()), unix.LOCK_SH|unix.LOCK_NB); errors.Is(err, unix.EWOULDBLOCK) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if err := unix.Flock(int(intent.Fd()), unix.LOCK_UN); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			t.Fatalf("backup exited before its write gate closed: %v (private %s.log)", err, label)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("backup write gate did not close")
		}
		time.Sleep(20 * time.Millisecond)
	}
	source.requestHTTP(t, 200, "GET", "/api/auth/me", nil, nil)
	if !bytes.Equal(source.requestHTTP(t, 200, "GET", "/api/attachments/"+attachment+"/content", nil, nil), content) {
		t.Fatal("attachment could not be read during the write cut")
	}
	source.requestHTTP(t, 503, "POST", "/api/vps", map[string]any{"display_name": "must wait for backup", "lifecycle_status": "active"}, nil)
	if beforeSnapshot != nil {
		beforeSnapshot(effect)
	}
	if err := unix.Flock(int(effect.Fd()), unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("backup create: %v (private %s.log)", err, label)
	}
	t.Log("live backup allowed authenticated reads and attachment download while it refused a new mutation")
}

func recoveryAssertAgentCoverage(t *testing.T, label string, included, omitted []string) {
	t.Helper()
	var report struct {
		AgentState *struct {
			IncludedSessions      []string `json:"included_sessions"`
			OmittedActiveSessions []string `json:"omitted_active_sessions"`
		} `json:"agent_state"`
	}
	if err := json.Unmarshal(coldSuccessorRead(t, filepath.Join("/root/fixture-evidence", label+".log")), &report); err != nil {
		t.Fatalf("%s did not produce a JSON report: %v", label, err)
	}
	if report.AgentState == nil || report.AgentState.IncludedSessions == nil || report.AgentState.OmittedActiveSessions == nil ||
		!slices.Equal(report.AgentState.IncludedSessions, included) || !slices.Equal(report.AgentState.OmittedActiveSessions, omitted) {
		t.Fatalf("%s reported unexpected Agent state coverage: %+v", label, report.AgentState)
	}
}

func recoveryCLI(t *testing.T, ctx context.Context, label string, success bool, binary string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	out, err := cmd.CombinedOutput()
	coldWrite(t, "/root/fixture-evidence/"+label+".log", out, 0600)
	if (err == nil) != success {
		t.Fatalf("%s unexpected command result: %v (see private evidence)", label, err)
	}
}

func recoveryCLIFailure(t *testing.T, ctx context.Context, label, expected, binary string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	out, err := cmd.CombinedOutput()
	coldWrite(t, "/root/fixture-evidence/"+label+".log", out, 0600)
	if _, ok := err.(*exec.ExitError); !ok || !bytes.Contains(out, []byte(expected)) {
		t.Fatalf("%s did not fail at the expected boundary %q: %v (see private evidence)", label, expected, err)
	}
}

func recoveryDatabase(t *testing.T, f *ordinaryColdFixture) string {
	t.Helper()
	ids := strings.Fields(string(f.compose(t, "ps", "--all", "--quiet", "db")))
	if len(ids) != 1 {
		t.Fatal("expected one database")
	}
	return strings.TrimSpace(string(coldCommand(t, f.ctx, "/usr/bin/docker", "inspect", "--format", "{{.Id}}", ids[0])))
}

func recoverySystemID(t *testing.T, ctx context.Context, db string) string {
	t.Helper()
	id := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "exec", "--user", "postgres", db, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", "select system_identifier::text from pg_control_system()")))
	if id == "" {
		t.Fatal("missing PostgreSQL system identity")
	}
	return id
}

func recoveryCreateRecord(t *testing.T, f *ordinaryColdFixture, subject, body, label string, publish bool) (string, string, []byte) {
	return recoveryCreateRecordWithContentLabel(t, f, subject, body, label, label, publish)
}

func recoveryCreateRecordWithContentLabel(t *testing.T, f *ordinaryColdFixture, subject, body, label, contentLabel string, publish bool) (string, string, []byte) {
	t.Helper()
	record, _, _, attachment, content := recoveryCreateRecordWithUpload(t, f, subject, body, label, contentLabel, publish, "")
	return record, attachment, content
}

func recoveryCreateRecordWithUpload(t *testing.T, f *ordinaryColdFixture, subject, body, label, contentLabel string, publish bool, expectedTransport string) (string, string, string, string, []byte) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	marker := sha256.Sum256([]byte(contentLabel))
	img.Set(0, 0, color.RGBA{R: marker[0], G: marker[1], B: marker[2], A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	content := encoded.Bytes()
	digest := sha256.Sum256(content)
	draft := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/record-drafts", map[string]any{"payload": f.payload(subject, body, []string{})}, nil))
	draftID := coldString(t, draft, "draft_id")
	upload := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/attachment-uploads", map[string]any{"draft_id": draftID, "display_name": "recovery.png", "media_type": "image/png", "declared_size_bytes": len(content)}, nil))
	uploadID, attachmentID := coldString(t, upload, "upload_id"), coldString(t, upload, "attachment_id")
	target, ok := upload["target"].(map[string]any)
	if !ok || coldString(t, target, "method") != "PUT" {
		t.Fatal("invalid attachment upload target")
	}
	transport := coldString(t, target, "transport")
	if expectedTransport != "" && transport != expectedTransport {
		t.Fatalf("attachment upload transport = %q, want %q", transport, expectedTransport)
	}
	switch transport {
	case "local":
		assertS3Reservation := func() {
			if strings.Trim(uploadID, "abcdefghijklmnopqrstuvwxyz0123456789_") != "" {
				t.Fatal("unexpected upload identity")
			}
			db := recoveryDatabase(t, f)
			result := recoveryFixtureSQL(t, f.ctx, db, `select count(*) from public.attachment_uploads where upload_id='`+uploadID+`' and transport_kind='s3' and temporary_object_key is null`)
			if strings.TrimSpace(string(result)) != "1" {
				t.Fatal("Center S3 reservation did not retain an empty temporary key")
			}
		}
		if expectedTransport == "local" {
			if coldString(t, upload, "state") != "created" || coldString(t, target, "upload_url") != "/api/attachment-uploads/"+uploadID+"/content" {
				t.Fatal("Center upload did not return its created same-origin target")
			}
			headers, ok := target["required_headers"].([]any)
			if !ok || len(headers) != 2 || headers[0] != "X-Houfeng-Draft-ID" || headers[1] != "X-Content-SHA256" {
				t.Fatal("Center upload did not require the draft and digest headers")
			}
			if _, exists := target["temporary_object_key"]; exists {
				t.Fatal("Center upload exposed a temporary object key")
			}
			assertS3Reservation()
		}
		f.requestHTTP(t, 200, "PUT", "/api/attachment-uploads/"+uploadID+"/content", content, map[string]string{"Content-Type": "application/octet-stream", "X-Houfeng-Draft-ID": draftID, "X-Content-SHA256": hex.EncodeToString(digest[:])})
		if expectedTransport == "local" {
			assertS3Reservation()
		}
	case "s3":
		if expectedTransport == "s3" && coldString(t, upload, "state") != "uploading" {
			t.Fatal("predecessor direct S3 upload was not uploading")
		}
		address, err := url.Parse(coldString(t, target, "upload_url"))
		if err != nil || address.Scheme != "http" || address.User != nil || net.ParseIP(address.Hostname()) == nil || !net.ParseIP(address.Hostname()).IsPrivate() {
			t.Fatal("S3 fixture upload target is not the private nested endpoint")
		}
		req, err := http.NewRequestWithContext(f.ctx, http.MethodPut, address.String(), bytes.NewReader(content))
		if err != nil {
			t.Fatal("invalid S3 fixture upload request")
		}
		headers, ok := target["required_headers"].([]any)
		if !ok {
			t.Fatal("invalid S3 fixture upload headers")
		}
		for _, entry := range headers {
			header, ok := entry.(string)
			if !ok {
				t.Fatal("invalid S3 fixture upload header")
			}
			switch strings.ToLower(header) {
			case "x-houfeng-draft-id":
				req.Header.Set(header, draftID)
			case "x-content-sha256":
				req.Header.Set(header, hex.EncodeToString(digest[:]))
			case "content-type":
				req.Header.Set(header, "image/png")
			default:
				t.Fatal("unsupported S3 fixture upload header")
			}
		}
		client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		response, err := client.Do(req)
		if err != nil {
			t.Fatal("S3 fixture presigned PUT failed")
		}
		response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			t.Fatalf("S3 fixture presigned PUT returned %d", response.StatusCode)
		}
	default:
		t.Fatal("unsupported attachment upload transport")
	}
	f.requestHTTP(t, 202, "POST", "/api/attachment-uploads/"+uploadID+"/complete", map[string]any{"draft_id": draftID}, nil)
	deadline := time.Now().Add(3 * time.Minute)
	for {
		metadata := coldJSON(t, f.requestHTTP(t, 200, "GET", "/api/attachments/"+attachmentID, nil, nil))
		state := coldString(t, metadata, "state")
		if state == "available" {
			if metadata["preview_available"] != true {
				t.Fatal("processor did not produce a preview")
			}
			break
		}
		if state == "rejected" || state == "expired" || time.Now().After(deadline) {
			t.Fatalf("attachment processing failed: %s", state)
		}
		select {
		case <-f.ctx.Done():
			t.Fatal(f.ctx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
	if !bytes.Equal(f.requestHTTP(t, 200, "GET", "/api/attachments/"+attachmentID+"/content", nil, nil), content) {
		t.Fatal("uploaded attachment differs")
	}
	draft = coldJSON(t, f.requestHTTP(t, 200, "PATCH", "/api/record-drafts/"+draftID, map[string]any{"payload": f.payload(subject, body, []string{attachmentID})}, map[string]string{"If-Match": coldString(t, draft, "etag")}))
	if !publish {
		return draftID, draftID, uploadID, attachmentID, content
	}
	record := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/records", map[string]any{"draft_id": draftID, "draft_etag": coldString(t, draft, "etag")}, map[string]string{"Idempotency-Key": "ordinary-recovery-" + label}))
	return coldString(t, record, "record_id"), draftID, uploadID, attachmentID, content
}

// The session is created by the real enrollment endpoint; only the stopped
// Agent's own durable credential and queue files are staged for the cut.
func recoveryPrepareAgent(t *testing.T, f *ordinaryColdFixture, parent, subject string) (string, string, string, []byte) {
	t.Helper()
	created := coldJSON(t, f.requestHTTP(t, 201, "POST", "/api/vps/"+subject+"/monitoring-instances", map[string]any{}, map[string]string{"Idempotency-Key": "ordinary-recovery-agent-" + subject}))
	instance := coldString(t, created, "monitoring_instance_id")
	issued := coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/monitoring-instances/"+instance+"/enrollment-token", map[string]any{}, nil))
	fingerprint := "recovery-fixture-" + coldRandom(t, 8)
	enrolled := coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/agent/enroll", agentapi.EnrollmentRequest{Token: coldString(t, issued, "token"), Fingerprint: fingerprint}, nil))
	session, token := coldString(t, enrolled, "session_id"), coldString(t, enrolled, "sync_token")
	if coldString(t, enrolled, "monitoring_instance_id") != instance || coldString(t, enrolled, "capability") != "full" || !strings.HasPrefix(session, "mas_") || strings.Trim(session, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		t.Fatal("invalid enrolled Agent identity")
	}
	stateDir := filepath.Join(parent, "agent-ready")
	sessionDir := filepath.Join(stateDir, session)
	if err := os.MkdirAll(sessionDir, 0700); err != nil {
		t.Fatal(err)
	}
	credentials, err := json.Marshal(map[string]string{"monitoring_instance_id": instance, "sync_token": token})
	if err != nil {
		t.Fatal(err)
	}
	coldWrite(t, filepath.Join(sessionDir, "sync-token"), credentials, 0600)
	queuePath := filepath.Join(sessionDir, "sync-queue.json")
	queue := syncqueue.NewFileStore(queuePath, syncqueue.Options{})
	if err := queue.OpenSession(f.ctx, session); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	request := agentapi.SyncRequest{SessionID: session, MonitoringInstanceID: instance, SyncToken: token, Heartbeats: []agentapi.MonitoringInstanceHeartbeat{{ObservedAt: now, AgentVersion: "recovery-fixture", Fingerprint: fingerprint}}, HostSamples: []agentapi.HostSamplePayload{{ObservedAt: now, AgentVersion: "recovery-fixture", Fingerprint: fingerprint, CPUUsagePct: 12.5}}}
	if _, err := queue.Enqueue(f.ctx, request); err != nil {
		_ = queue.Close()
		t.Fatal(err)
	}
	if err := queue.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(queuePath + ".lock"); err != nil {
		t.Fatal(err)
	}
	bytes, err := os.ReadFile(queuePath)
	if err != nil {
		t.Fatal(err)
	}
	return stateDir, session, token, bytes
}

func recoveryReplayAgent(t *testing.T, f *ordinaryColdFixture, database, token string, request agentapi.SyncRequest) {
	t.Helper()
	if !agentapi.ValidSyncProducerID(request.ProducerID) || request.BatchSequence != 1 || strings.Trim(request.SessionID, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		t.Fatal("invalid restored Agent batch")
	}
	batchID := request.ProducerID + ":1"
	query := "select (select count(*) from public.agent_batch_receipts where session_id='" + request.SessionID + "' and batch_sequence=1)::text || '|' || (select count(*) from public.monitoring_instance_heartbeats where sync_batch_id='" + batchID + "')::text || '|' || (select count(*) from public.host_samples where sync_batch_id='" + batchID + "')::text"
	counts := func() string {
		return strings.TrimSpace(string(coldCommand(t, f.ctx, "/usr/bin/docker", "exec", "--user", "postgres", database, "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "houfeng", "-c", query)))
	}
	if counts() != "0|0|0" {
		t.Fatal("pending Agent batch was already present before replay")
	}
	headers := map[string]string{"Authorization": "Bearer " + token, agentapi.SyncProtocolHeader: "2"}
	first := coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/agent/sync", request, headers))
	if coldString(t, first, "disposition") != agentapi.SyncDispositionRecorded || counts() != "1|1|1" {
		t.Fatal("restored Agent batch did not commit exactly once")
	}
	second := coldJSON(t, f.requestHTTP(t, 200, "POST", "/api/agent/sync", request, headers))
	if coldString(t, second, "disposition") != agentapi.SyncDispositionExactDuplicate || counts() != "1|1|1" {
		t.Fatal("duplicate Agent replay changed durable facts")
	}
}

func recoveryKillRestore(t *testing.T, ctx context.Context, binary, target, project, archive, identity string, mixed bool, image string) {
	t.Helper()
	log, err := os.OpenFile("/root/fixture-evidence/restore-sigkill.log", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	cmd := exec.CommandContext(ctx, binary, append([]string{"apply"}, recoverySelectedArgs([]string{"--project-directory", target, "--project-name", project, "--archive", archive, "--identity-file", identity}, mixed, image)...)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	finished := false
	type operation struct {
		Target     string `json:"target"`
		Project    string `json:"project"`
		ID         string `json:"operation_id"`
		Stage      string `json:"stage"`
		Network    string `json:"network"`
		Database   string `json:"database"`
		DatabaseID string `json:"database_id"`
	}
	var op operation
	var dbID string
	// Cleanup is restricted to the exact IDs and operation label observed below.
	defer func() {
		if !finished {
			_ = cmd.Process.Kill()
			<-done
			finished = true
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		run := func(args ...string) ([]byte, error) {
			c := exec.CommandContext(cleanupCtx, "/usr/bin/docker", args...)
			c.Env = []string{"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent"}
			return c.CombinedOutput()
		}
		if dbID == "" && op.Target == target && op.Project == project && len(op.ID) == 36 && strings.Trim(op.ID, "0123456789abcdef-") == "" {
			out, err := run("ps", "-aq", "--no-trunc", "--filter", "label=houfeng.restore.operation="+op.ID, "--filter", "name=^/"+op.Database+"$")
			ids := strings.Fields(string(out))
			if err == nil && len(ids) == 1 && fenceID.MatchString(ids[0]) {
				dbID = ids[0]
			}
		}
		if dbID != "" {
			out, err := run("inspect", "--format", `{{.Id}}|{{index .Config.Labels "houfeng.restore.operation"}}`, dbID)
			if err != nil || strings.TrimSpace(string(out)) != dbID+"|"+op.ID {
				t.Error("refusing unverified interrupted database cleanup")
			} else if _, err := run("rm", "-f", dbID); err != nil {
				t.Error("could not remove owned interrupted database")
			}
		}
		if op.Network != "" && op.ID != "" {
			out, err := run("network", "inspect", "--format", `{{.Id}}|{{index .Labels "houfeng.restore.operation"}}`, op.Network)
			if err == nil {
				parts := strings.Split(strings.TrimSpace(string(out)), "|")
				if len(parts) != 2 || !fenceID.MatchString(parts[0]) || parts[1] != op.ID {
					t.Error("refusing unverified interrupted network cleanup")
				} else if _, err := run("network", "rm", parts[0]); err != nil {
					t.Error("could not remove owned interrupted network")
				}
			}
		}
	}()
	deadline := time.Now().Add(8 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			finished = true
			t.Fatalf("restore exited before crash boundary: %v (private restore-sigkill.log)", err)
		default:
		}
		body, err := os.ReadFile(target + ".houfeng-restore/operation.json")
		if err == nil && json.Unmarshal(body, &op) == nil && (op.Stage == "database-created" || op.Stage == "database-running") && op.Target == target && op.Project == project && len(op.ID) == 36 && strings.Trim(op.ID, "0123456789abcdef-") == "" && op.Database == "houfeng-restore-db-"+op.ID && fenceID.MatchString(op.DatabaseID) {
			probe := exec.CommandContext(ctx, "/usr/bin/docker", "ps", "--quiet", "--no-trunc", "--filter", "label=houfeng.restore.operation="+op.ID, "--filter", "name=^/"+op.Database+"$")
			probe.Env = cmd.Env
			out, err := probe.Output()
			ids := strings.Fields(string(out))
			if err == nil && len(ids) == 1 && ids[0] == op.DatabaseID {
				dbID = ids[0]
				break
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
	if dbID == "" {
		t.Fatal("isolated running database did not reach the SIGKILL boundary")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitErr := <-done
	finished = true
	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		t.Fatal("restore did not exit from SIGKILL")
	}
	status, ok := exitErr.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatal("restore did not exit from SIGKILL")
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("killed restore published its target")
	}
	body, err := os.ReadFile(target + ".houfeng-restore/operation.json")
	var durable operation
	if err != nil || json.Unmarshal(body, &durable) != nil || durable.ID != op.ID || durable.Target != target || durable.Project != project || durable.Database != op.Database || durable.DatabaseID != dbID || (durable.Stage != "database-created" && durable.Stage != "database-running") {
		t.Fatal("killed restore operation is not attributable to the observed boundary")
	}
	deadline = time.Now().Add(30 * time.Second)
	for {
		status := strings.TrimSpace(string(coldCommand(t, ctx, "/usr/bin/docker", "inspect", "--format", `{{.State.Running}}|{{.HostConfig.RestartPolicy.Name}}|{{index .Config.Labels "houfeng.restore.operation"}}`, dbID)))
		if status == "false|no|"+op.ID {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("killed restore left its isolated database running or restart-enabled")
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(250 * time.Millisecond):
		}
	}
	recoveryCLIFailure(t, ctx, "sigkill-refusal", "restore operation already exists or cannot be created; use a new empty target", binary, append([]string{"apply"}, recoverySelectedArgs([]string{"--project-directory", target, "--project-name", project, "--archive", archive, "--identity-file", identity}, mixed, image)...)...)
}

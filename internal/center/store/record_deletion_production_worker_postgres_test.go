package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/backupfence"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
)

// startProductionS3Worker runs the actual command's runWorker path with only
// the disposable database identity supplied by the test-only executable.
func (f *ClientCapabilityFixture) startProductionS3Worker(t *testing.T, ctx context.Context, bucket, operationID string) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "worker.test")
	build := exec.CommandContext(ctx, "go", "test", "-c", "-o", binary, "./cmd/houfeng-record-deletion-worker")
	build.Dir = root
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GOFLAGS=") && !strings.HasPrefix(e, "CGO_ENABLED=") {
			build.Env = append(build.Env, e)
		}
	}
	build.Env = append(build.Env, "GOFLAGS=", "CGO_ENABLED=0")
	if _, err := build.CombinedOutput(); err != nil {
		t.Fatal("build production worker helper")
	}
	if err := os.Chmod(binary, 0755); err != nil {
		t.Fatal(err)
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatal(err)
	}
	token := hex.EncodeToString(nonce[:])
	name := "houfeng-capability-" + token
	probeWorkspace := os.Getenv("HOUFENG_RECORD_PLATFORM_PROBE_WORKSPACE")
	marker := filepath.Join(probeWorkspace, name)
	markerFile, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal("create isolated worker cleanup marker")
	}
	if err := markerFile.Close(); err != nil {
		t.Fatal("close isolated worker cleanup marker")
	}
	workspace := filepath.Join(probeWorkspace, "houfeng-worker-files-"+token)
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		id, err := f.capabilityContainer(cleanupCtx, name, token)
		_, statErr := os.Lstat(workspace)
		if err != nil || id != "" || !os.IsNotExist(statErr) {
			t.Error("retain isolated worker cleanup marker")
			return
		}
		if err := os.Remove(marker); err != nil {
			t.Error("remove isolated worker cleanup marker")
		}
	})
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal("create isolated worker workspace")
	}
	for _, dir := range []string{"authority", "worker-secret", "s3", "socket"} {
		if err := os.Mkdir(filepath.Join(workspace, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	fence := filepath.Join(workspace, "fence")
	if err := backupfence.Prepare(fence); err != nil {
		t.Fatal(err)
	}
	if err := backupfence.PrepareDeletionWorker(fence); err != nil {
		t.Fatal(err)
	}
	var launch []byte
	if err := f.Data.platform.db.QueryRow(ctx, `select center_binding from record_platform_internal.record_birth_launch_state where singleton and opened`).Scan(&launch); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"authority/birth-launch.json":                           launch,
		"authority/deployment-id":                               []byte(f.Binding.DeploymentID + "\n"),
		"worker-secret/houfeng_record_deletion_worker_password": []byte(f.Data.platform.passwords[f.Data.platform.deletionWorker]),
		"s3/access":  []byte(os.Getenv("HOUFENG_MINIO_ACCESS_KEY")),
		"s3/invalid": []byte("houfeng-invalid-worker-access"),
		"s3/secret":  []byte(os.Getenv("HOUFENG_MINIO_SECRET_KEY")),
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(workspace, name), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		cleanup := exec.Command("docker", "run", "--rm", "--network=none", "--mount", "type=bind,source="+workspace+",target=/fixture", "--entrypoint", "/bin/sh", "postgres:16-alpine", "-c", "chmod -R u+rwX /fixture")
		// The runner can remove its own files; directories assigned to container
		// UIDs must first be returned to the test runner.
		uid, gid := os.Getuid(), os.Getgid()
		cleanup.Args[len(cleanup.Args)-1] = fmt.Sprintf("chown -R %d:%d /fixture && chmod -R u+rwX /fixture", uid, gid)
		if err := cleanup.Run(); err != nil {
			t.Error("clean isolated worker mounts")
			return
		}
		if err := os.RemoveAll(workspace); err != nil {
			t.Error("remove isolated worker workspace")
		}
	})
	setup := exec.CommandContext(ctx, "docker", "run", "--rm", "--network=none", "--mount", "type=bind,source="+workspace+",target=/fixture", "--entrypoint", "/bin/sh", "postgres:16-alpine", "-c", "mkdir -p /fixture/socket/center /fixture/socket/worker && chown 10002:10001 /fixture/authority /fixture/authority/* && chmod 0750 /fixture/authority && chmod 0440 /fixture/authority/* && chown -R 10001:10001 /fixture/worker-secret /fixture/s3 /fixture/socket && chmod 0700 /fixture/worker-secret /fixture/s3 /fixture/socket /fixture/socket/center /fixture/socket/worker && chmod 0400 /fixture/worker-secret/* /fixture/s3/*")
	if err := setup.Run(); err != nil {
		t.Fatal("prepare isolated worker mounts")
	}
	f.productionSocket = filepath.Join(workspace, "socket")
	cfg := f.Data.platform.directRoleConfig(t, f.Data.platform.deletionWorker, "production-worker")
	input, err := json.Marshal(struct{ Role, Host, Database string }{cfg.ConnConfig.User, net.JoinHostPort(cfg.ConnConfig.Host, strconv.Itoa(int(cfg.ConnConfig.Port))), cfg.ConnConfig.Database})
	if err != nil {
		t.Fatal(err)
	}
	var id string
	var command *exec.Cmd
	started := false
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		found, err := f.capabilityContainer(cleanupCtx, name, token)
		cleanupFailed := err != nil || (id != "" && found != "" && found != id)
		if cleanupFailed {
			t.Error("cannot verify isolated worker ownership")
		} else if found != "" {
			if err := exec.CommandContext(cleanupCtx, "docker", "rm", "--force", "--volumes", found).Run(); err != nil {
				cleanupFailed = true
				t.Error("remove isolated worker")
			}
		}
		if started {
			if cleanupFailed {
				_ = command.Process.Kill()
			}
			_ = command.Wait()
		}
	})
	mount := func(source, target string, readonly bool) []string {
		v := "type=bind,source=" + source + ",target=" + target
		if readonly {
			v += ",readonly"
		}
		return []string{"--mount", v}
	}
	args := []string{"create", "--interactive", "--name", name, "--label", "com.houfeng.records.runner=record-platform", "--label", "com.houfeng.records.run=" + f.runID, "--label", "com.houfeng.records.owner=" + f.ownerID, "--label", "com.houfeng.records.capability=" + token, "--network=host", "--read-only", "--user", "10001:10001"}
	args = append(args, mount(binary, "/worker-helper", true)...)
	args = append(args, mount(f.binary, "/usr/local/bin/houfeng-center", true)...)
	args = append(args, mount(filepath.Join(workspace, "authority"), "/run/houfeng/records-authority", true)...)
	args = append(args, mount(filepath.Join(workspace, "worker-secret"), "/run/secrets", true)...)
	args = append(args, mount(filepath.Join(workspace, "s3"), "/run/houfeng/optional-secrets/s3", true)...)
	args = append(args, mount(fence, "/run/houfeng-backup", true)...)
	args = append(args, mount(f.productionSocket, "/run/houfeng-deletion", false)...)
	for key, value := range map[string]string{
		"HOUFENG_TEST_PRODUCTION_WORKER": "1", "HOUFENG_RECORD_DELETION_WORKER_WIRED": "true", "HOUFENG_BACKUP_FENCE_REQUIRED": "true", "HOUFENG_ATTACHMENT_BLOB_BACKEND": "s3",
		"HOUFENG_ATTACHMENT_S3_ENDPOINT": os.Getenv("HOUFENG_MINIO_ENDPOINT"), "HOUFENG_ATTACHMENT_S3_BUCKET": bucket,
		"HOUFENG_ATTACHMENT_S3_SECURE":          os.Getenv("HOUFENG_MINIO_SECURE"),
		"HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE": "/run/houfeng/optional-secrets/s3/access", "HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE": "/run/houfeng/optional-secrets/s3/secret",
	} {
		if key == "HOUFENG_ATTACHMENT_S3_SECURE" && value == "" {
			value = "false"
		}
		args = append(args, "--env", key+"="+value)
	}
	args = append(args, "--entrypoint", "/worker-helper", "postgres:16-alpine", "-test.run=^TestProductionWorkerHelper$", "-test.v")
	var priorOwner string
	var priorGeneration int64
	var priorExpiry time.Time
	if err := f.Data.platform.db.QueryRow(ctx, `select owner_id,owner_generation,owner_expires_at from public.record_purge_operations where operation_id=$1`, operationID).Scan(&priorOwner, &priorGeneration, &priorExpiry); err != nil {
		t.Fatal("read initial worker claim state")
	}
	waitServingTestFenceExpired(t, ctx, f.Data.platform, priorExpiry)
	f.Data.RefreshHeartbeat()
	if !t.Run("invalid_s3_credentials", func(t *testing.T) {
		f.checkRejectedProductionS3Credentials(t, ctx, args, input, name, token, bucket, operationID, priorOwner, priorGeneration)
	}) {
		t.Fatal("rejected S3 credential proof failed")
	}
	f.Data.RefreshHeartbeat()
	output, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		t.Fatal("create isolated worker")
	}
	id = strings.TrimSpace(string(output))
	if len(id) != 64 {
		t.Fatal("invalid isolated worker identity")
	}
	verified, err := f.capabilityContainer(ctx, name, token)
	if err != nil || verified != id {
		t.Fatal("cannot verify isolated worker identity")
	}
	command = exec.CommandContext(ctx, "docker", "start", "--attach", "--interactive", id)
	command.Stdin = bytes.NewReader(input)
	var outputBuffer bytes.Buffer
	command.Stdout, command.Stderr = &outputBuffer, &outputBuffer
	if err := command.Start(); err != nil {
		t.Fatal("start isolated worker")
	}
	started = true
	statusDeadline := time.NewTimer(15 * time.Second)
	defer statusDeadline.Stop()
	statusTick := time.NewTicker(100 * time.Millisecond)
	defer statusTick.Stop()
	for {
		probe := exec.CommandContext(ctx, "docker", "exec", id, "/bin/sh", "-c", "test -S /run/houfeng-deletion/worker/status.sock")
		if probe.Run() == nil {
			break
		}
		select {
		case <-statusDeadline.C:
			t.Fatal("worker status socket did not start")
		case <-ctx.Done():
			t.Fatal("worker status startup canceled")
		case <-statusTick.C:
		}
	}
	// Give the running worker more than one retry interval while the Center
	// socket is absent; the expired predecessor lease must remain untouched.
	pause := time.NewTimer(2 * time.Second)
	select {
	case <-pause.C:
	case <-ctx.Done():
		pause.Stop()
		t.Fatal("worker-first observation canceled")
	}
	var owner string
	var generation int64
	if err := f.Data.platform.db.QueryRow(ctx, `select owner_id,owner_generation from public.record_purge_operations where operation_id=$1`, operationID).Scan(&owner, &generation); err != nil || owner != priorOwner || generation != priorGeneration {
		t.Fatalf("worker claimed before Center comparison readiness: generation=%d previous=%d query_error=%t", generation, priorGeneration, err != nil)
	}
	f.CheckReadiness(t, ctx, "real_worker_ready")
	if err := f.productionProbeReady(); err != nil {
		t.Fatal(err)
	}
}

func (f *ClientCapabilityFixture) checkRejectedProductionS3Credentials(t *testing.T, ctx context.Context, goodArgs []string, input []byte, goodName, goodToken, bucket, operationID, priorOwner string, priorGeneration int64) {
	t.Helper()
	const invalidAccess = "houfeng-invalid-worker-access"
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := f.s3Blob.VerifyBucketContract(checkCtx); err != nil {
		t.Fatal("valid worker bucket contract unavailable")
	}
	secure := false
	if value := os.Getenv("HOUFENG_MINIO_SECURE"); value != "" {
		var err error
		secure, err = strconv.ParseBool(value)
		if err != nil {
			t.Fatal("invalid fixture TLS setting")
		}
	}
	client, err := minio.New(os.Getenv("HOUFENG_MINIO_ENDPOINT"), &minio.Options{
		Creds: credentials.NewStaticV4(invalidAccess, os.Getenv("HOUFENG_MINIO_SECRET_KEY"), ""), Secure: secure,
	})
	if err != nil {
		t.Fatal("create invalid credential probe")
	}
	_, err = client.GetBucketVersioning(checkCtx, bucket)
	response := minio.ToErrorResponse(err)
	if err == nil || response.StatusCode != 403 || (response.Code != "InvalidAccessKeyId" && response.Code != "SignatureDoesNotMatch" && response.Code != "AccessDenied") {
		t.Fatal("fixture did not reject invalid credentials by authentication")
	}
	before := s3PhysicalInventorySnapshot(t, ctx, f.Data.platform, operationID)
	var preparations, targets int
	if err := f.Data.platform.db.QueryRow(ctx, `select (select count(*) from record_platform_internal.s3_purge_preparations where operation_id=$1), (select count(*) from record_platform_internal.s3_purge_targets where operation_id=$1)`, operationID).Scan(&preparations, &targets); err != nil || preparations != 0 || targets != 0 {
		t.Fatal("invalid credential proof requires untouched S3 inventory")
	}
	name, token := goodName, goodToken
	var id string
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 30*time.Second)
		defer stop()
		found, err := f.capabilityContainer(cleanupCtx, name, token)
		if err != nil || (id != "" && found != "" && found != id) {
			t.Error("cannot verify rejected worker ownership")
			return
		}
		if found != "" {
			if err := exec.CommandContext(cleanupCtx, "docker", "rm", "--force", "--volumes", found).Run(); err != nil {
				t.Error("remove rejected worker")
				return
			}
		}
	})
	args := append([]string(nil), goodArgs...)
	replaced := 0
	for i, arg := range args {
		switch arg {
		case "HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE=/run/houfeng/optional-secrets/s3/access":
			args[i] = "HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE=/run/houfeng/optional-secrets/s3/invalid"
			replaced++
		}
	}
	if replaced != 1 {
		t.Fatal("invalid rejected worker recipe")
	}
	created, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		t.Fatal("create rejected worker")
	}
	id = strings.TrimSpace(string(created))
	verified, err := f.capabilityContainer(ctx, name, token)
	if err != nil || verified != id || len(id) != 64 {
		t.Fatal("verify rejected worker identity")
	}
	runCtx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	command := exec.CommandContext(runCtx, "docker", "start", "--attach", "--interactive", id)
	command.Stdin = bytes.NewReader(input)
	output, runErr := command.CombinedOutput()
	if runErr == nil || runCtx.Err() != nil || bytes.Count(output, []byte("WORKER_S3_BUCKET_CHECK_FAILED\n")) != 1 {
		t.Fatal("worker did not reject the authenticated S3 bucket check")
	}
	for _, secret := range []string{invalidAccess, os.Getenv("HOUFENG_MINIO_ACCESS_KEY"), os.Getenv("HOUFENG_MINIO_SECRET_KEY"), f.Data.platform.passwords[f.Data.platform.deletionWorker]} {
		if secret != "" && bytes.Contains(output, []byte(secret)) {
			t.Fatal("rejected worker output disclosed a credential")
		}
	}
	state, err := exec.CommandContext(ctx, "docker", "inspect", "--format", "{{.State.Running}}|{{.State.ExitCode}}", id).Output()
	parts := strings.Split(strings.TrimSpace(string(state)), "|")
	if err != nil || len(parts) != 2 || parts[0] != "false" || parts[1] == "0" || parts[1] == "" {
		t.Fatal("rejected worker process did not exit unsuccessfully")
	}
	var owner, phase string
	var generation int64
	if err := f.Data.platform.db.QueryRow(ctx, `select owner_id,owner_generation,operation_state from public.record_purge_operations where operation_id=$1`, operationID).Scan(&owner, &generation, &phase); err != nil || owner != priorOwner || generation != priorGeneration || phase != "online_purging" {
		t.Fatal("rejected worker changed the pending operation")
	}
	if after := s3PhysicalInventorySnapshot(t, ctx, f.Data.platform, operationID); after != before {
		t.Fatal("rejected worker changed S3 preparations or targets")
	}
}

// ExerciseProductionS3Worker issues work with the real issuer and lets the
// isolated command consume it through its normal fenced worker loop.
func ExerciseProductionS3Worker(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, records S3PhysicalRecords, exportVersion attachments.ObjectVersion, bucket string, check func(*testing.T, string)) {
	t.Helper()
	check(t, "before")
	quotaBefore := v2DispatchQuota(t, ctx, f.Data.platform)
	issuer := newS3PhysicalIssuer(t, ctx, f)
	preview, err := issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: records.Actor, RecordID: records.RecordID})
	if err != nil {
		t.Fatalf("preview deletion: %v", err)
	}
	token, err := recordplatform.ParseDeletionRequestTokenTransportV1(preview.Token.Transport())
	if err != nil {
		t.Fatal(err)
	}
	request := recorddeletion.ExecuteRequest{Actor: records.Actor, RecordID: records.RecordID, ReservationID: preview.ReservationID, Token: token, ReasonCode: recorddeletion.DeletionReasonUserConfirmed}
	operation, err := issuer.Execute(ctx, request)
	if err != nil || operation.State != recorddeletion.DeletionStateOnlinePurging {
		t.Fatalf("issue deletion: %v", err)
	}
	f.startProductionS3Worker(t, ctx, bucket, operation.OperationID)
	deadline := time.NewTimer(2 * time.Minute)
	defer deadline.Stop()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()
	for {
		var state string
		if err := f.Data.platform.db.QueryRow(ctx, `select operation_state from public.record_purge_operations where operation_id=$1`, operation.OperationID).Scan(&state); err != nil {
			t.Fatal(err)
		}
		if state == "online_purged" {
			break
		}
		select {
		case <-ticker.C:
		case <-heartbeat.C:
			f.Data.RefreshHeartbeat()
		case <-deadline.C:
			var state string
			var preparations, targets, completed int
			err := f.Data.platform.db.QueryRow(ctx, `select operation_state,
				(select count(*) from record_platform_internal.s3_purge_preparations where operation_id=$1),
				(select count(*) from record_platform_internal.s3_purge_targets where operation_id=$1),
				(select count(*) from record_platform_internal.s3_purge_targets where operation_id=$1 and state='completed')
				from public.record_purge_operations where operation_id=$1`, operation.OperationID).Scan(&state, &preparations, &targets, &completed)
			t.Fatalf("worker did not complete issued deletion: state=%s preparations=%d targets=%d completed=%d diagnostic_error=%t", state, preparations, targets, completed, err != nil)
		case <-ctx.Done():
			t.Fatal("worker acceptance canceled")
		}
	}
	if err := f.productionProbeStop(); err != nil {
		t.Fatal(err)
	}
	assertS3PhysicalReceipts(t, ctx, f.Data.platform, operation.OperationID, records, exportVersion, true)
	quotaAfter := v2DispatchQuota(t, ctx, f.Data.platform)
	if quotaAfter.logical != quotaBefore.logical-records.Exclusive.SizeBytes-records.Shared.SizeBytes || quotaAfter.reserved != quotaBefore.reserved || quotaAfter.physical != quotaBefore.physical-records.Exclusive.SizeBytes {
		t.Fatalf("worker quota settlement before=%+v after=%+v", quotaBefore, quotaAfter)
	}
	check(t, "after")
	beforeReplay := capabilityReplaySnapshot(t, ctx, f.Data.platform, records.RecordID, preview.ReservationID, operation.OperationID)
	replayed, err := issuer.Execute(ctx, request)
	if err != nil || replayed.State != recorddeletion.DeletionStateOnlinePurged {
		t.Fatalf("replay deletion: %v", err)
	}
	if capabilityReplaySnapshot(t, ctx, f.Data.platform, records.RecordID, preview.ReservationID, operation.OperationID) != beforeReplay || v2DispatchQuota(t, ctx, f.Data.platform) != quotaAfter {
		t.Fatal("terminal replay changed durable state or quota")
	}
	check(t, "replay")
}

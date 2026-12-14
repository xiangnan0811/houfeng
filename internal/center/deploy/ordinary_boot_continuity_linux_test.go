//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
)

func continuityTestProof() attachments.LocalBootContinuity {
	return attachments.LocalBootContinuity{PreviousBootID: "11111111-1111-4111-8111-111111111111", CurrentBootID: "22222222-2222-4222-8222-222222222222", MarkerSHA256: strings.Repeat("a", 64)}
}

func TestOrdinaryContinuityOverrideIsScoped(t *testing.T) {
	request := ordinaryUpgradeRequest{OperationID: "op", WorkingDirectory: "/srv/houfeng", TargetImageID: "sha256:" + strings.Repeat("a", 64)}
	old, err := ordinaryComposeOverride(request)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := ordinaryComposeOverride(request, false)
	if err != nil || !bytes.Equal(old, plain) {
		t.Fatal("ordinary override changed")
	}
	body, err := ordinaryComposeOverride(request, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(body), attachments.ComposeLocalBootContinuityPath) != 3 || strings.Count(string(body), "create_host_path: false") != 3 {
		t.Fatal("unexpected number of proof mounts")
	}
	legacySource := filepath.Join(request.WorkingDirectory, "maintenance", "ordinary-operations", request.OperationID, ordinaryBootContinuityName)
	if strings.Count(string(body), legacySource) != 3 {
		t.Fatal("legacy proof source path changed")
	}
	selected := map[string]bool{"houfeng-local-namespace-init": true, "houfeng": true, "houfeng-content-processor": true}
	service := ""
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(line, ":") {
			service = strings.TrimSuffix(strings.TrimSpace(line), ":")
		}
		if strings.Contains(line, attachments.ComposeLocalBootContinuityPath) {
			if !selected[service] {
				t.Fatalf("unexpected proof mount on %s", service)
			}
			delete(selected, service)
		}
	}
	if len(selected) != 0 {
		t.Fatalf("missing proof mounts: %v", selected)
	}
}

func TestOrdinaryWorkerOverrideRetainsLegacyAndMountsContinuity(t *testing.T) {
	request := ordinaryUpgradeRequest{OperationID: "op", WorkingDirectory: "/srv/houfeng", TargetImageID: "sha256:" + strings.Repeat("a", 64)}
	legacy, err := ordinaryComposeOverride(request, true)
	if err != nil {
		t.Fatal(err)
	}
	explicitLegacy, err := ordinaryComposeOverride(request, true, false)
	if err != nil || !bytes.Equal(legacy, explicitLegacy) {
		t.Fatal("historical override bytes changed")
	}
	worker, err := ordinaryComposeOverride(request, true, true)
	if err != nil || strings.Count(string(worker), attachments.ComposeLocalBootContinuityPath) != 4 || !strings.Contains(string(worker), "  houfeng-record-deletion-worker:\n    image:") {
		t.Fatal("selected worker lacks its continuity mount or image")
	}
	request.ManagedLocalBoot = true
	managed, err := ordinaryComposeOverride(request, true, true)
	if err != nil || strings.Count(string(managed), attachments.ManagedLocalBootMountPath) != 5 || !strings.Contains(string(managed), "  houfeng-record-deletion-worker:\n    image:") {
		t.Fatal("selected worker lacks its managed boot mount")
	}
}

func TestOrdinaryC87OverrideAddsWorkerWithoutChangingHistoricalBytes(t *testing.T) {
	request := ordinaryUpgradeRequest{OperationID: "op", WorkingDirectory: "/srv/houfeng", TargetImageID: "sha256:" + strings.Repeat("a", 64)}
	old, err := ordinaryComposeOverride(request, false, true, true)
	if err != nil {
		t.Fatal(err)
	}
	oldExplicit, err := ordinaryComposeOverride(request, false, true, true, false)
	if err != nil || !bytes.Equal(old, oldExplicit) {
		t.Fatal("historical override changed")
	}
	current, err := ordinaryComposeOverride(request, false, true, false, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"HOUFENG_ATTACHMENT_S3_ENDPOINT", "HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE", "./optional-secrets/${HOUFENG_ATTACHMENT_BLOB_BACKEND:-local}:/run/houfeng/optional-secrets/s3:ro", "houfeng_record_deletion_worker_password"} {
		if !strings.Contains(string(current), required) {
			t.Fatalf("current override missing %q", required)
		}
	}
	if _, err := ordinaryComposeOverride(request, false, false, false, true); err == nil {
		t.Fatal("current override accepted missing worker")
	}
}

func TestOrdinaryBootContinuityFileRejectsDrift(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root ownership")
	}
	dir := t.TempDir()
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	proof := continuityTestProof()
	if ordinaryStageBootContinuity(fd, proof, false) == nil {
		t.Fatal("missing replay proof accepted")
	}
	if err := ordinaryStageBootContinuity(fd, proof, true); err != nil {
		t.Fatal(err)
	}
	if err := ordinaryStageBootContinuity(fd, proof, false); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(proof)
	got, err := os.ReadFile(filepath.Join(dir, "local-boot-continuity.json"))
	if err != nil || !bytes.Equal(got, append(body, '\n')) {
		t.Fatal("proof is not canonical")
	}
	other := proof
	other.MarkerSHA256 = strings.Repeat("b", 64)
	if ordinaryStageBootContinuity(fd, other, false) == nil {
		t.Fatal("changed proof accepted")
	}
	if err := os.Chmod(filepath.Join(dir, "local-boot-continuity.json"), 0644); err != nil {
		t.Fatal(err)
	}
	if ordinaryStageBootContinuity(fd, proof, false) == nil {
		t.Fatal("writable proof accepted")
	}
}

func TestOrdinaryBootContinuityRecoversInterruptedStaging(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root ownership")
	}
	for _, mode := range []os.FileMode{0o600, 0o444} {
		t.Run(mode.String(), func(t *testing.T) {
			dir := t.TempDir()
			fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(fd)
			pending := filepath.Join(dir, ".pending-"+ordinaryBootContinuityName)
			if err := os.WriteFile(pending, []byte("interrupted"), mode); err != nil {
				t.Fatal(err)
			}
			if err := ordinaryStageBootContinuity(fd, continuityTestProof(), true); err != nil {
				t.Fatalf("recover staging: %v", err)
			}
			if _, err := os.Lstat(pending); !os.IsNotExist(err) {
				t.Fatal("pending file survived publication")
			}
			// A crash after publication may leave a pending file; retain the proof.
			if err := os.WriteFile(pending, []byte("interrupted"), mode); err != nil {
				t.Fatal(err)
			}
			var before, after unix.Stat_t
			if unix.Fstatat(fd, ordinaryBootContinuityName, &before, unix.AT_SYMLINK_NOFOLLOW) != nil || ordinaryStageBootContinuity(fd, continuityTestProof(), true) != nil || unix.Fstatat(fd, ordinaryBootContinuityName, &after, unix.AT_SYMLINK_NOFOLLOW) != nil || !sameSourceFile(before, after) {
				t.Fatal("committed proof changed during recovery")
			}
		})
	}
	t.Run("foreign pending entry", func(t *testing.T) {
		dir := t.TempDir()
		fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(fd)
		pending := filepath.Join(dir, ".pending-"+ordinaryBootContinuityName)
		if err := os.Symlink("foreign", pending); err != nil {
			t.Fatal(err)
		}
		if ordinaryStageBootContinuity(fd, continuityTestProof(), true) == nil {
			t.Fatal("foreign staging entry accepted")
		}
		if _, err := os.Lstat(pending); err != nil {
			t.Fatal("foreign staging entry removed")
		}
	})
}

func TestOrdinaryParticipantRecoveryContinuityArtifact(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root ownership")
	}
	for _, tc := range []struct {
		name                                                    string
		accept, inherited, changedRequest, wrongDigest, unknown bool
	}{
		{name: "accepted recovery", accept: true},
		{name: "inherited continuity", inherited: true},
		{name: "unselected"},
		{name: "different request", accept: true, changedRequest: true},
		{name: "different intent digest", accept: true, wrongDigest: true},
		{name: "unknown file", accept: true, unknown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(fd)
			request := ordinaryUpgradeRequest{OperationID: "op", AcceptRecoveredLocalBoot: tc.accept}
			intent := ordinaryUpgradeIntent{Request: request}
			if tc.accept || tc.inherited {
				intent.LocalBootContinuity = continuityTestProof()
			}
			body, err := json.Marshal(intent)
			if err != nil || ordinaryPublishOperationFile(fd, "intent.json", body) != nil {
				t.Fatal("publishing intent fixture")
			}
			if err := ordinaryStageBootContinuity(fd, continuityTestProof(), true); err != nil {
				t.Fatal(err)
			}
			if tc.unknown {
				if err := os.WriteFile(filepath.Join(dir, "unexpected"), []byte("foreign"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.changedRequest {
				request.Project = "different"
			}
			digest := ordinaryDigestHex(body)
			if tc.wrongDigest {
				digest = strings.Repeat("a", 64)
			}
			err = ordinaryJoinRecordedParticipants(context.Background(), fd, request, digest, "/guard")
			want := (tc.accept || tc.inherited) && !tc.changedRequest && !tc.wrongDigest && !tc.unknown
			if (err == nil) != want {
				t.Fatalf("participant recovery = %v, want success %v", err, want)
			}
			if want && ordinaryStageBootContinuity(fd, intent.LocalBootContinuity, false) != nil {
				t.Fatal("selected proof rejected after participant recovery")
			}
		})
	}
}

func TestOrdinaryContinuityRejectsReplacedMountInode(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root ownership")
	}
	dir := t.TempDir()
	fd, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if err := ordinaryStageBootContinuity(fd, continuityTestProof(), true); err != nil {
		t.Fatal(err)
	}
	old, err := unix.Openat(fd, ordinaryBootContinuityName, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(old)
	var source, mounted unix.Stat_t
	if unix.Fstat(old, &source) != nil || unix.Fstat(old, &mounted) != nil || !ordinaryContinuityFileIdentityMatches(source, mounted) {
		t.Fatal("matching proof inode rejected")
	}
	if err := unix.Unlinkat(fd, ordinaryBootContinuityName, 0); err != nil {
		t.Fatal(err)
	}
	if err := ordinaryStageBootContinuity(fd, continuityTestProof(), true); err != nil {
		t.Fatal(err)
	}
	if unix.Fstatat(fd, ordinaryBootContinuityName, &source, unix.AT_SYMLINK_NOFOLLOW) != nil || unix.Fstat(old, &mounted) != nil || ordinaryContinuityFileIdentityMatches(source, mounted) {
		t.Fatal("replaced proof accepted as the mounted inode")
	}
}

func TestOrdinaryContinuityRequiresEligiblePredecessor(t *testing.T) {
	request := ordinaryUpgradeRequest{AcceptRecoveredLocalBoot: true}
	if _, err := ordinaryCaptureUpgradeIntent(context.Background(), request, nil, ordinaryImageTarget{}, nil, ComposeInitPasswords{}, "", nil); err == nil {
		t.Fatal("accepted proof without predecessor")
	}
	legacy := &ordinaryReadyPredecessor{intent: ordinaryUpgradeIntent{Request: ordinaryUpgradeRequest{RecoverLocalBoot: true}}}
	if _, err := ordinaryCaptureUpgradeIntent(context.Background(), ordinaryUpgradeRequest{}, nil, ordinaryImageTarget{}, nil, ComposeInitPasswords{}, "", legacy); err == nil {
		t.Fatal("accepted legacy predecessor without opt-in")
	}
}

func TestOrdinaryLegacyRequestKeepsCanonicalPosition(t *testing.T) {
	request := ordinaryUpgradeRequest{Version: 1, OperationID: "op", Project: "fixture", WorkingDirectory: "/srv/houfeng", DatabaseContainerID: strings.Repeat("a", 64), TargetImageID: "sha256:" + strings.Repeat("b", 64), Secrets: ordinaryUpgradeSecrets{Bootstrap: "/a", Runtime: "/b", PlatformAdmin: "/c", DeletionWorker: "/d", Migrator: "/e", InitialPassword: "/f", SessionHMACKey: "/g"}, RecoverLocalBoot: true}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasSuffix(body, []byte(`,"recover_local_boot":true}`)) {
		t.Fatalf("legacy order changed: %s", body)
	}
	if decoded, err := decodeOrdinaryUpgradeRequest(append(body, '\n')); err != nil || decoded != request {
		t.Fatal("historical request cannot be decoded")
	}
}

func TestOrdinaryHistoricalTargetWireOmitsWorker(t *testing.T) {
	legacy := []byte(`{"admin_sha256":"a","center_sha256":"b","processor_sha256":"c","contract_sha256":"d","contract_wire":null,"c81_identity":"e","activation_command":null,"rotation_command":null,"center_launch":null,"processor_launch":null}`)
	var target ordinaryTargetIntent
	if json.Unmarshal(legacy, &target) != nil {
		t.Fatal("historical target did not decode")
	}
	body, err := json.Marshal(target)
	if err != nil || !bytes.Equal(body, legacy) {
		t.Fatal("historical target bytes changed")
	}
}

func TestOrdinaryHistoricalProcessesMatchLiveContainers(t *testing.T) {
	a, b, c := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)
	target := ordinaryTargetIntent{CenterSHA256: a, ProcessorSHA256: b, AdminSHA256: c}
	recorded := []ordinaryRuntimeProcess{
		{Service: "houfeng", ContainerID: a, HostPID: 1, StartTime: 1, ExecutableSHA256: a},
		{Service: "houfeng-content-processor", ContainerID: b, HostPID: 2, StartTime: 2, ExecutableSHA256: b},
		{Service: "houfeng-record-authority", ContainerID: c, HostPID: 3, StartTime: 3, ExecutableSHA256: c},
	}
	live := append([]ordinaryRuntimeProcess(nil), recorded...)
	live[0].HostPID, live[0].StartTime = 10, 20
	if !ordinaryHistoricalProcessesMatch(target, recorded, live) {
		t.Fatal("in-place restart rejected")
	}
	for i := range live {
		changed := append([]ordinaryRuntimeProcess(nil), live...)
		changed[i].ContainerID = strings.Repeat("d", 64)
		if ordinaryHistoricalProcessesMatch(target, recorded, changed) {
			t.Fatalf("replacement container accepted for %s", changed[i].Service)
		}
	}
	changed := append([]ordinaryRuntimeProcess(nil), recorded...)
	changed[0].ExecutableSHA256 = b
	if ordinaryHistoricalProcessesMatch(target, changed, live) {
		t.Fatal("incorrect historical executable accepted")
	}
	changed = append([]ordinaryRuntimeProcess(nil), recorded...)
	changed[0] = changed[1]
	if ordinaryHistoricalProcessesMatch(target, changed, live) {
		t.Fatal("duplicate service accepted")
	}
}

func TestOrdinaryHistoricalWorkerProcessMustRetainIdentity(t *testing.T) {
	a, b, c, d := strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	target := ordinaryTargetIntent{CenterSHA256: a, ProcessorSHA256: b, AdminSHA256: c, WorkerSHA256: d}
	recorded := []ordinaryRuntimeProcess{
		{Service: "houfeng", ContainerID: a, HostPID: 1, StartTime: 1, ExecutableSHA256: a},
		{Service: "houfeng-content-processor", ContainerID: b, HostPID: 2, StartTime: 2, ExecutableSHA256: b},
		{Service: "houfeng-record-authority", ContainerID: c, HostPID: 3, StartTime: 3, ExecutableSHA256: c},
		{Service: "houfeng-record-deletion-worker", ContainerID: d, HostPID: 4, StartTime: 4, ExecutableSHA256: d},
	}
	if !ordinaryHistoricalProcessesMatch(target, recorded, recorded) {
		t.Fatal("matching worker receipt rejected")
	}
	changed := append([]ordinaryRuntimeProcess(nil), recorded...)
	changed[3].ContainerID = a
	if ordinaryHistoricalProcessesMatch(target, recorded, changed) {
		t.Fatal("replacement worker accepted")
	}
	changed = append([]ordinaryRuntimeProcess(nil), recorded...)
	changed[3].ExecutableSHA256 = a
	if ordinaryHistoricalProcessesMatch(target, changed, recorded) {
		t.Fatal("different worker executable accepted")
	}
}

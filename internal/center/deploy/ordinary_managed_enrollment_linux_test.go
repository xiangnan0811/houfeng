//go:build linux

package deploy

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"houfeng/internal/center/attachments"
)

func TestOrdinaryManagedRequestAndOverride(t *testing.T) {
	request := ordinaryUpgradeRequest{Version: 1, OperationID: "op", Project: "fixture", WorkingDirectory: "/srv/houfeng", DatabaseContainerID: strings.Repeat("a", 64), TargetImageID: "sha256:" + strings.Repeat("b", 64), Secrets: ordinaryUpgradeSecrets{Bootstrap: "/a", Runtime: "/b", PlatformAdmin: "/c", DeletionWorker: "/d", Migrator: "/e", InitialPassword: "/f", SessionHMACKey: "/g"}}
	legacy, err := json.Marshal(request)
	if err != nil || bytes.Contains(legacy, []byte("managed_local_boot")) {
		t.Fatal("legacy request wire changed")
	}
	plain, err := ordinaryComposeOverride(request, true)
	if err != nil {
		t.Fatal(err)
	}
	request.ManagedLocalBoot = true
	wire, err := json.Marshal(request)
	if err != nil || !bytes.HasSuffix(wire, []byte(`,"managed_local_boot":true}`)) {
		t.Fatal("managed request is not canonical")
	}
	if got, err := decodeOrdinaryUpgradeRequest(append(wire, '\n')); err != nil || got != request {
		t.Fatal("canonical managed request rejected")
	}
	request.AcceptRecoveredLocalBoot = true
	body, err := ordinaryComposeOverride(request, true)
	if err != nil {
		t.Fatal(err)
	}
	withoutProof, err := ordinaryComposeOverride(request, false)
	if err != nil || !bytes.Equal(body, withoutProof) {
		t.Fatal("managed opt-in depends on legacy proof selection")
	}
	if strings.Contains(string(plain), attachments.ManagedLocalBootMountPath) || strings.Contains(string(plain), "HOUFENG_MANAGED_LOCAL_BOOT") {
		t.Fatal("legacy override selected managed boot")
	}
	selected := map[string]bool{"houfeng-local-namespace-init": false, "houfeng-record-authority": false, "houfeng": false, "houfeng-content-processor": false}
	service := ""
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(line, ":") {
			service = strings.TrimSuffix(strings.TrimSpace(line), ":")
		}
		if strings.Contains(line, attachments.ManagedLocalBootMountPath) {
			seen, ok := selected[service]
			if !ok || seen {
				t.Fatalf("unexpected managed mount on %s", service)
			}
			selected[service] = true
		}
	}
	for name, seen := range selected {
		if !seen {
			t.Fatalf("missing managed mount on %s", name)
		}
	}
	if strings.Count(string(body), "HOUFENG_MANAGED_LOCAL_BOOT:") != 4 || strings.Count(string(body), "HOUFENG_MANAGED_LOCAL_BOOT_OPERATION: \"op\"") != 4 || strings.Contains(string(body), "restart:") || strings.Count(string(body), "create_host_path: false") != 4 || strings.Contains(string(body), attachments.ComposeLocalBootContinuityPath) || strings.Contains(string(body), ordinaryBootContinuityName) {
		t.Fatalf("unexpected managed override: %s", body)
	}
}

func TestManagedSuccessorRendersInheritedModeWithoutChangingRequest(t *testing.T) {
	request := ordinaryUpgradeRequest{Version: 1, OperationID: "next", Project: "fixture", WorkingDirectory: "/srv/houfeng", DatabaseContainerID: strings.Repeat("a", 64), TargetImageID: "sha256:" + strings.Repeat("b", 64), Secrets: ordinaryUpgradeSecrets{Bootstrap: "/a", Runtime: "/b", PlatformAdmin: "/c", DeletionWorker: "/d", Migrator: "/e", InitialPassword: "/f", SessionHMACKey: "/g"}}
	before, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	intent := ordinaryUpgradeIntent{Request: request, ManagedBoot: &ordinaryManagedBootBaseline{}, LocalBootContinuity: continuityTestProof()}
	got, err := ordinaryComposeOverride(ordinaryManagedRenderRequest(intent), intent.LocalBootContinuity.Valid())
	if err != nil || !strings.Contains(string(got), "HOUFENG_MANAGED_LOCAL_BOOT_OPERATION: \"next\"") || strings.Contains(string(got), attachments.ComposeLocalBootContinuityPath) || strings.Contains(string(got), ordinaryBootContinuityName) {
		t.Fatal("inherited managed mode rendered incorrectly")
	}
	after, err := json.Marshal(intent.Request)
	if err != nil || !bytes.Equal(before, after) || bytes.Contains(after, []byte("managed_local_boot")) {
		t.Fatal("inherited mode changed canonical request")
	}
}

func TestOrdinaryManagedRecipeRejectsMountDrift(t *testing.T) {
	value, operation := "true", "op"
	service := ordinaryRuntimeRecipeService{Restart: "no", Environment: map[string]*string{attachments.ManagedLocalBootEnv: &value, attachments.ManagedLocalBootOperationEnv: &operation}, Volumes: []ordinaryRecipeVolume{{Type: "bind", Source: "/srv/houfeng/maintenance/ordinary-boot", Target: attachments.ManagedLocalBootMountPath, ReadOnly: true}}}
	if !ordinaryManagedRecipeMatches(service, "/srv/houfeng", "op") {
		t.Fatal("valid recipe rejected")
	}
	if ordinaryManagedRecipeMatches(service, "/srv/houfeng", "other") {
		t.Fatal("wrong managed operation accepted")
	}
	service.Volumes[0].ReadOnly = false
	if ordinaryManagedRecipeMatches(service, "/srv/houfeng", "op") {
		t.Fatal("writable admission accepted")
	}
	service.Volumes[0].ReadOnly = true
	service.Volumes[0].Source += "-other"
	if ordinaryManagedRecipeMatches(service, "/srv/houfeng", "op") {
		t.Fatal("wrong admission source accepted")
	}
	service.Volumes[0].Source = "/srv/houfeng/maintenance/ordinary-boot"
	service.Restart = "unless-stopped"
	if !ordinaryManagedRecipeMatches(service, "/srv/houfeng", "op") {
		t.Fatal("managed writer recipe rejected")
	}
}

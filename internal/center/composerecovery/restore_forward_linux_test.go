//go:build linux

package composerecovery

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"houfeng/internal/center/deploy"
	"houfeng/internal/center/recordbackup"
)

func TestRestoreForwardSelectionBindsReceipt(t *testing.T) {
	source := "sha256:" + strings.Repeat("a", 64)
	target := "sha256:" + strings.Repeat("b", 64)
	manifest := strings.Repeat("c", 64)
	summary := recordbackup.ComposeBundleSummary{ManifestSHA256: manifest}
	summary.Identity.Build = source
	summary.Identity.DeploymentID = "deployment"
	summary.Identity.Platform = "linux/amd64"
	op := restoreOperation{Version: 2, OperationID: "operation", TargetImageID: target}
	selection := deploy.RestoreForwardSelection{Version: 1, OperationID: op.OperationID, ManifestSHA256: manifest, DeploymentID: summary.Identity.DeploymentID, Platform: summary.Identity.Platform, SourceImageID: source, TargetImageID: target, SourceCenterSHA256: strings.Repeat("d", 64), SourceProcessorSHA256: strings.Repeat("e", 64)}
	encode := func() []byte {
		body, err := json.Marshal(selection)
		if err != nil {
			t.Fatal(err)
		}
		body = append(body, '\n')
		sum := sha256.Sum256(body)
		op.SelectionSHA256 = hex.EncodeToString(sum[:])
		return body
	}
	body := encode()
	if got, err := restoreValidateSelection(body, op, summary); err != nil || got != target {
		t.Fatalf("valid selection rejected: %v", err)
	}
	if _, err := restoreValidateSelection(append(body, ' '), op, summary); err == nil {
		t.Fatal("changed selection was accepted")
	}
	selection.TargetImageID = source
	body = encode()
	if _, err := restoreValidateSelection(body, op, summary); err == nil {
		t.Fatal("selection for another target was accepted")
	}
	selection.TargetImageID = target
	selection.ManifestSHA256 = strings.Repeat("f", 64)
	body = encode()
	if _, err := restoreValidateSelection(body, op, summary); err == nil {
		t.Fatal("selection for another archive was accepted")
	}
}

func TestRestoreLegacyReceiptSelection(t *testing.T) {
	summary := recordbackup.ComposeBundleSummary{}
	summary.Identity.Build = "sha256:" + strings.Repeat("a", 64)
	op := restoreOperation{Version: 1}
	if got, err := restoreReceiptSelection("", op, summary); err != nil || got != summary.Identity.Build {
		t.Fatalf("legacy receipt rejected: %v", err)
	}
	op.Version = 3
	if got, err := restoreReceiptSelection("", op, summary); err != nil || got != summary.Identity.Build {
		t.Fatalf("current same-image receipt rejected: %v", err)
	}
	op.Version = 5
	if got, err := restoreReceiptSelection("", op, summary); err != nil || got != summary.Identity.Build {
		t.Fatalf("bound historical same-image receipt rejected: %v", err)
	}
	op.TargetImageID = "sha256:" + strings.Repeat("b", 64)
	if _, err := restoreReceiptSelection("", op, summary); err == nil {
		t.Fatal("legacy receipt with a target override was accepted")
	}
}

func TestRestoreEvidenceReceiptCompatibility(t *testing.T) {
	for _, tc := range []struct {
		version int
		outcome string
		valid   bool
	}{
		{1, "", true}, {2, "", true}, {5, "", true},
		{1, "verified", false}, {2, "legacy-incomplete", false}, {5, "verified", false},
		{3, "verified", true}, {3, "legacy-incomplete", true},
		{4, "verified", true}, {4, "legacy-incomplete", true},
		{3, "", false}, {4, "unknown", false},
	} {
		err := restoreValidateEvidenceOutcome(restoreOperation{Version: tc.version, EvidenceRecovery: tc.outcome})
		if (err == nil) != tc.valid {
			t.Errorf("version %d outcome %q: %v", tc.version, tc.outcome, err)
		}
	}
}

func TestRestoreEvidenceProbeResponses(t *testing.T) {
	exitOne := exec.Command("/bin/sh", "-c", "exit 1").Run()
	exitTwo := exec.Command("/bin/sh", "-c", "exit 2").Run()
	legacy := "2026/12/12 02:59:32 ERROR record platform admin command failed error=\"only migrate --scope app is supported\"\n"
	for _, tc := range []struct {
		name, out, stderr string
		err               error
		capable, accepted bool
	}{
		{"capable", "evidence-recovery-v1\n", "", nil, true, true},
		{"released legacy", "", legacy, exitOne, false, true},
		{"extra output", "x", legacy, exitOne, false, false},
		{"missing newline", "", strings.TrimSuffix(legacy, "\n"), exitOne, false, false},
		{"extra diagnostic", "", legacy + "x", exitOne, false, false},
		{"wrong exit", "", legacy, exitTwo, false, false},
		{"daemon error", "", legacy, errors.New("daemon failure"), false, false},
		{"cancelled", "", legacy, context.Canceled, false, false},
		{"old donor rejection", "", "invalid ordinary evidence recovery invocation\n", exitOne, false, false},
		{"malformed success", "evidence-recovery-v1", "", nil, false, false},
		{"success with stderr", "evidence-recovery-v1\n", "warning\n", nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := restoreClassifyEvidenceProbe([]byte(tc.out), []byte(tc.stderr), tc.err)
			if (err == nil) != tc.accepted || got != tc.capable {
				t.Fatalf("capable=%v err=%v", got, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := restoreEvidenceAdmission(ctx, "sha256:"+strings.Repeat("a", 64)); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled probe: %v", err)
	}
	var out bytes.Buffer
	w := &restoreProbeWriter{captureLimitedWriter: captureLimitedWriter{w: &out, remaining: 1}}
	if _, err := w.Write([]byte("xx")); err == nil || !w.exceeded {
		t.Fatal("oversized probe output accepted")
	}
}

func TestRestoreVersionSelection(t *testing.T) {
	for _, tc := range []struct {
		forward, evidence bool
		version           int
	}{
		{false, false, 1}, {true, false, 2}, {false, true, 3}, {true, true, 4},
	} {
		got := restoreOperationVersion(tc.forward, tc.evidence)
		if got != tc.version || restoreForwardVersion(got) != tc.forward || restoreEvidenceVersion(got) != tc.evidence {
			t.Fatalf("selection %+v produced %d", tc, got)
		}
	}
}

func TestRestoreHistoricalControllerBinding(t *testing.T) {
	source := "sha256:" + strings.Repeat("a", 64)
	other := "sha256:" + strings.Repeat("b", 64)
	controller := strings.Repeat("c", 64)
	imageController := strings.Repeat("d", 64)
	for _, tc := range []struct {
		name            string
		evidence        bool
		version         uint64
		target, current string
		valid, bound    bool
	}{
		{"C84 mismatch", false, 84, source, controller, true, true},
		{"C85 mismatch", false, 85, source, controller, true, true},
		{"C83 mismatch", false, 83, source, controller, false, false},
		{"C83 matching", false, 83, source, imageController, true, false},
		{"forward mismatch", false, 84, other, controller, false, false},
		{"capable mismatch", true, 85, source, controller, false, false},
		{"capable matching", true, 85, source, imageController, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binding, err := restoreSelectController(tc.evidence, tc.version, source, tc.target, tc.current, imageController)
			if (err == nil) != tc.valid || (binding != "") != tc.bound {
				t.Fatalf("binding=%q err=%v", binding, err)
			}
		})
	}
	op := restoreOperation{Version: 5, ControllerSHA256: controller}
	op.Identity.Build = source
	if restoreValidateControllerBinding(op, source) != nil || restoreValidateControllerCompletion(controller, controller, imageController) != nil {
		t.Fatal("bound exact replay rejected")
	}
	if restoreValidateControllerCompletion(controller, imageController, imageController) == nil || restoreValidateControllerCompletion("", controller, imageController) == nil {
		t.Fatal("replay accepted a different controller")
	}
	if restoreValidateControllerBinding(op, other) == nil {
		t.Fatal("binding accepted for another image")
	}
	op.Version = 2
	if restoreValidateControllerBinding(op, source) == nil {
		t.Fatal("binding accepted for a forward receipt")
	}
	op.Version, op.ControllerSHA256 = 5, "invalid"
	if restoreValidateControllerBinding(op, source) == nil {
		t.Fatal("malformed controller binding accepted")
	}
	op.ControllerSHA256 = ""
	if restoreValidateControllerBinding(op, source) == nil {
		t.Fatal("exceptional receipt accepted without controller binding")
	}
}

func TestRestoreEnvAssignmentsHandlesComposeSyntax(t *testing.T) {
	body := "# retained\nexport\tHOUFENG_IMAGE: source\nCOMPOSE_PROJECT_NAME=source\n" +
		"HOUFENG_INITIAL_PASSWORD='first\nHOUFENG_IMAGE=inside-secret\nlast'\n" +
		"HOUFENG_RUNTIME_PASSWORD=\"first\\\"\nCOMPOSE_PROJECT_NAME=inside-secret\nlast\"\n" +
		"DOCKER_CLI_PLUGIN_SOCKET=ephemeral\nCOMPOSE_PROJECT_NAME\nEXTRA.NAME=value\n"
	kept, keys := restoreEnvAssignments(body)
	wantKeys := map[string]int{"HOUFENG_IMAGE": 1, "COMPOSE_PROJECT_NAME": 1, "HOUFENG_INITIAL_PASSWORD": 1, "HOUFENG_RUNTIME_PASSWORD": 1}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Fatalf("unexpected assignment names: %#v", keys)
	}
	if got := strings.Join(kept, "\n"); got != "# retained\nEXTRA.NAME=value\n" {
		t.Fatalf("unexpected retained lines: %q", got)
	}
}

func TestRestoreMaterializeEnvironmentPinsAndQuotes(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	body := "# settings\nexport HOUFENG_IMAGE: old\nCOMPOSE_PROJECT_NAME=source\nHOUFENG_PROXY_NETWORK=${COMPOSE_PROJECT_NAME}_proxy\nHOUFENG_INITIAL_PASSWORD=old\n"
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	values := map[string]string{
		"HOUFENG_IMAGE":            "old",
		"COMPOSE_PROJECT_NAME":     "source",
		"HOUFENG_PROXY_NETWORK":    "source_proxy",
		"HOUFENG_INITIAL_PASSWORD": "a'\"b\\c$d\ne",
	}
	if err := restoreMaterializeEnvironment(path, "target", "sha256:target", values); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "# settings\n\n" + `HOUFENG_INITIAL_PASSWORD="a'\"b\\c$$d\ne"` + "\n" +
		`HOUFENG_PROXY_NETWORK="source_proxy"` + "\nHOUFENG_IMAGE=sha256:target\nCOMPOSE_PROJECT_NAME=target\n"
	if string(got) != want {
		t.Fatalf("unexpected materialized environment: %q", got)
	}
	_, keys := restoreEnvAssignments(string(got))
	if keys["HOUFENG_IMAGE"] != 1 || keys["COMPOSE_PROJECT_NAME"] != 1 {
		t.Fatal("materialized pins must each have one assignment")
	}
}

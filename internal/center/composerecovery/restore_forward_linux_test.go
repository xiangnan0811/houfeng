//go:build linux

package composerecovery

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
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
	op.TargetImageID = "sha256:" + strings.Repeat("b", 64)
	if _, err := restoreReceiptSelection("", op, summary); err == nil {
		t.Fatal("legacy receipt with a target override was accepted")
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

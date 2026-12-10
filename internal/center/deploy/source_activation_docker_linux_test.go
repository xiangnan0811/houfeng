//go:build linux

package deploy

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSourceActivationDockerPlanBindsOriginalInventory(t *testing.T) {
	r := ComposeOfflineFenceRequest{RecoveryID: "rid", Project: "site", WorkingDirectory: "/srv/site", DatabaseContainerID: strings.Repeat("1", 64), ControlConfigPath: "/srv/site/maintenance/source/source-authority.json"}
	journal := fenceJournal{Version: 1, Request: r, Containers: []fenceContainer{{ID: r.DatabaseContainerID, Service: "db"}}}
	inventory, err := json.Marshal(journal)
	if err != nil {
		t.Fatal(err)
	}
	e := SourceActivationEvidence{Request: r, Inventory: inventory, InventorySHA256: ordinaryDigestHex(inventory), TargetSHA256: strings.Repeat("2", 64), ImageID: "sha256:" + strings.Repeat("3", 64), MaintenanceNetworkID: strings.Repeat("4", 64)}
	p := sourceActivationDockerPlan{Version: 1, Request: r, Journal: journal, TargetSHA256: e.TargetSHA256, ImageID: e.ImageID, MaintenanceID: e.MaintenanceNetworkID, EnvironmentSHA256: strings.Repeat("5", 64), StageName: "houfeng-source-activation-" + e.TargetSHA256}
	if !p.valid(e) {
		t.Fatal("exact inventory rejected")
	}
	changed := e
	changed.Inventory = append([]byte(nil), inventory...)
	changed.Inventory = append(changed.Inventory, ' ')
	if p.valid(changed) {
		t.Fatal("noncanonical or altered inventory accepted")
	}
	changed = e
	changed.MaintenanceNetworkID = strings.Repeat("6", 64)
	if p.valid(changed) {
		t.Fatal("different maintenance bridge accepted")
	}
	changed = e
	changed.ImageID = "sha256:" + strings.Repeat("7", 64)
	if p.valid(changed) {
		t.Fatal("different target image accepted")
	}
}

func TestSourceActivationOverridePinsImagesAndProtectsReaderExpansion(t *testing.T) {
	p := sourceActivationDockerPlan{ImageID: "sha256:" + strings.Repeat("a", 64), TargetSHA256: strings.Repeat("b", 64)}
	body := string(p.composeOverride())
	if strings.Contains(body, "reader.url:") || strings.Contains(body, "postgres://") {
		t.Fatal("private reader data exposed in override")
	}
	quoted, err := json.Marshal(strings.ReplaceAll(sourceActivationReaderEntrypoint, "$", "$$"))
	if err != nil || !strings.Contains(body, string(quoted)) {
		t.Fatal("reader entrypoint would be expanded by Compose")
	}
	if strings.Count(body, p.ImageID) != 5 {
		t.Fatal("selected services are not pinned to target image")
	}
	if strings.Contains(body, "houfeng-db-init:") {
		t.Fatal("ordinary database initializer must not be activated")
	}
}

func TestSourceActivationStockTmpfs(t *testing.T) {
	for _, tc := range []struct {
		name           string
		mounts         []json.RawMessage
		required, want bool
	}{
		{"stock", []json.RawMessage{json.RawMessage(`{"Target":"/var/lib/houfeng/secrets","TmpfsOptions":{"SizeBytes":4096},"Type":"tmpfs"}`)}, true, true},
		{"explicit zero mode", []json.RawMessage{json.RawMessage(`{"Target":"/var/lib/houfeng/secrets","TmpfsOptions":{"SizeBytes":4096,"Mode":0},"Type":"tmpfs"}`)}, true, true},
		{"wrong mode", []json.RawMessage{json.RawMessage(`{"Target":"/var/lib/houfeng/secrets","TmpfsOptions":{"SizeBytes":4096,"Mode":448},"Type":"tmpfs"}`)}, true, false},
		{"wrong size", []json.RawMessage{json.RawMessage(`{"Target":"/var/lib/houfeng/secrets","TmpfsOptions":{"SizeBytes":8192},"Type":"tmpfs"}`)}, true, false},
		{"unexpected option", []json.RawMessage{json.RawMessage(`{"Target":"/var/lib/houfeng/secrets","TmpfsOptions":{"SizeBytes":4096,"Other":0},"Type":"tmpfs"}`)}, true, false},
		{"unexpected mount", []json.RawMessage{json.RawMessage(`{"Target":"/var/lib/houfeng/secrets","TmpfsOptions":{"SizeBytes":4096},"Type":"tmpfs"}`)}, false, false},
		{"missing mount", nil, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sourceActivationStockTmpfs(tc.mounts, tc.required); got != tc.want {
				t.Fatalf("stock tmpfs match = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSourceActivationEndpointAliases(t *testing.T) {
	name, service := "site-houfeng-1", "houfeng"
	requested := []string{"houfeng"}
	if !sourceActivationAliasesMatch([]string{name, service, service}, requested, name, service, false) || !sourceActivationAliasesMatch(nil, requested, name, service, true) {
		t.Fatal("stock or unstarted endpoint aliases rejected")
	}
	for _, aliases := range [][]string{nil, {name, service, "foreign"}, {name, name}} {
		if sourceActivationAliasesMatch(aliases, requested, name, service, false) {
			t.Fatalf("unexpected live aliases accepted: %v", aliases)
		}
	}
}

func TestSourceActivationWorkerRecipeIsolation(t *testing.T) {
	for _, tc := range []struct {
		name, recipe  string
		worker, valid bool
	}{
		{"historical", "services:\n  houfeng: {}\n", false, true},
		{"worker", "services:\n  houfeng: {}\n  houfeng-record-deletion-worker: {}\n", true, true},
		{"comment", "services:\n  houfeng: {}\n  # houfeng-record-deletion-worker: {}\n", false, true},
		{"invalid", "services: [", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := sourceActivationRecipeHasWorker([]byte(tc.recipe))
			if (err == nil) != tc.valid || (err == nil && got != tc.worker) {
				t.Fatalf("worker = %v, error = %v", got, err)
			}
		})
	}
	p := sourceActivationDockerPlan{ImageID: "sha256:" + strings.Repeat("a", 64), TargetSHA256: strings.Repeat("b", 64), WorkerRecipe: true}
	body := string(p.composeOverride())
	if strings.Contains(body, "!reset") || strings.Contains(body, "!override") || strings.Contains(body, "houfeng-record-deletion-worker") || strings.Contains(body, "/run/houfeng-deletion/") || sourceActivationServiceAllowed("houfeng-record-deletion-worker") {
		t.Fatal("worker-capable source override changes the historical override or enables the worker")
	}
	legacy, err := json.Marshal(sourceActivationDockerPlan{})
	if err != nil || strings.Contains(string(legacy), "worker_recipe") {
		t.Fatal("legacy intent encoding changed")
	}
}

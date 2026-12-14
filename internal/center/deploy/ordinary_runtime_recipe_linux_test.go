//go:build linux

package deploy

import (
	"encoding/json"
	"testing"
)

func TestOrdinaryRecipeRestartMatchesDockerPolicy(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  fenceRestart
		valid bool
	}{
		{"", fenceRestart{Name: "no"}, true},
		{"no", fenceRestart{Name: "no"}, true},
		{"unless-stopped", fenceRestart{Name: "unless-stopped"}, true},
		{"always", fenceRestart{Name: "always"}, true},
		{"on-failure:3", fenceRestart{Name: "on-failure", MaximumRetryCount: 3}, true},
		{"always:3", fenceRestart{}, false},
		{"on-failure:-1", fenceRestart{}, false},
		{"on-failure:03", fenceRestart{}, false},
	} {
		got, valid := ordinaryRecipeRestart(tc.value)
		if valid != tc.valid || got != tc.want {
			t.Fatalf("restart %q: got %+v valid=%v", tc.value, got, valid)
		}
	}
}

func TestOrdinaryDatabaseRestartMustMatchRecordedRecipe(t *testing.T) {
	intent := ordinaryUpgradeIntent{Request: ordinaryUpgradeRequest{DatabaseContainerID: "db-id"}, Fence: fenceJournal{Containers: []fenceContainer{{ID: "db-id", Service: "db", Restart: fenceRestart{Name: "unless-stopped"}}}}}
	if !ordinaryDatabaseRecipeMatches(intent, map[string]ordinaryRuntimeRecipeService{"db": {Restart: "unless-stopped"}}) {
		t.Fatal("matching recorded database policy rejected")
	}
	for _, value := range []string{"always", "no", "on-failure:3", ""} {
		if ordinaryDatabaseRecipeMatches(intent, map[string]ordinaryRuntimeRecipeService{"db": {Restart: value}}) {
			t.Fatalf("database policy drift %q accepted", value)
		}
	}
	if ordinaryDatabaseRecipeMatches(intent, nil) {
		t.Fatal("missing database recipe accepted")
	}
}

func TestOrdinaryComposeProxySelection(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"COMPOSE_FILE=compose.yaml:compose.proxy-network.yaml\n", "compose.proxy-network.yaml"},
		{"COMPOSE_FILE=compose.yaml:compose.proxy-host.yaml\n", "compose.proxy-host.yaml"},
		{"", ""},
		{"COMPOSE_FILE=compose.yaml\n", ""},
		{"COMPOSE_FILE=compose.yaml:compose.proxy-host.yaml:compose.proxy-network.yaml\n", ""},
		{"COMPOSE_FILE=./compose.yaml:compose.proxy-host.yaml\n", ""},
		{"COMPOSE_FILE=compose.yaml:compose.proxy-host.yaml\nCOMPOSE_FILE=compose.yaml:compose.proxy-network.yaml\n", ""},
	} {
		got, err := ordinaryComposeProxySelection([]byte(tc.input))
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Fatalf("selection %q: %q %v", tc.input, got, err)
		}
	}
}

func TestOrdinaryCenterNetworksMatchMergedProxy(t *testing.T) {
	var cfg struct {
		Services map[string]ordinaryRuntimeRecipeService `json:"services"`
		Networks map[string]struct {
			Name string `json:"name"`
		} `json:"networks"`
	}
	if err := json.Unmarshal([]byte(`{"services":{"houfeng":{"networks":{"default":null,"proxy":{"aliases":["houfeng"]}}}},"networks":{"default":{"name":"demo_default"},"proxy":{"name":"npm"}}}`), &cfg); err != nil {
		t.Fatal(err)
	}
	actual := map[string]fenceNetwork{"demo_default": {}, "npm": {Aliases: []string{"houfeng", "container"}}}
	if !ordinaryCenterNetworksMatch(actual, cfg.Services["houfeng"], cfg.Networks) {
		t.Fatal("merged proxy network rejected")
	}
	delete(actual, "npm")
	if ordinaryCenterNetworksMatch(actual, cfg.Services["houfeng"], cfg.Networks) {
		t.Fatal("missing proxy network accepted")
	}
	actual["npm"] = fenceNetwork{Aliases: []string{"wrong"}}
	if ordinaryCenterNetworksMatch(actual, cfg.Services["houfeng"], cfg.Networks) {
		t.Fatal("missing proxy alias accepted")
	}
}

func TestOrdinaryContinuityMountMatchesDockerInspect(t *testing.T) {
	const source = "/srv/houfeng/maintenance/ordinary-operations/op/local-boot-continuity.json"
	for _, tc := range []struct {
		name, mounts string
		want         bool
	}{
		{"exact", `[{"Type":"bind","Source":"` + source + `","Destination":"/run/houfeng-local-boot-continuity.json","RW":false}]`, true},
		{"missing", `[]`, false},
		{"wrong source", `[{"Type":"bind","Source":"/other","Destination":"/run/houfeng-local-boot-continuity.json","RW":false}]`, false},
		{"wrong destination", `[{"Type":"bind","Source":"` + source + `","Destination":"/run/wrong","RW":false}]`, false},
		{"writable", `[{"Type":"bind","Source":"` + source + `","Destination":"/run/houfeng-local-boot-continuity.json","RW":true}]`, false},
		{"missing mode", `[{"Type":"bind","Source":"` + source + `","Destination":"/run/houfeng-local-boot-continuity.json"}]`, false},
		{"volume", `[{"Type":"volume","Source":"` + source + `","Destination":"/run/houfeng-local-boot-continuity.json","RW":false}]`, false},
		{"duplicate", `[{"Type":"bind","Source":"` + source + `","Destination":"/run/houfeng-local-boot-continuity.json","RW":false},{"Type":"bind","Source":"` + source + `","Destination":"/run/houfeng-local-boot-continuity.json","RW":false}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mounts []fenceRuntimeMount
			if err := json.Unmarshal([]byte(tc.mounts), &mounts); err != nil {
				t.Fatal(err)
			}
			if got := ordinaryContinuityMountMatches(mounts, source); got != tc.want {
				t.Fatalf("mount match = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestOrdinaryWorkerMountProofRejectsDrift(t *testing.T) {
	intent := ordinaryUpgradeIntent{Request: ordinaryUpgradeRequest{WorkingDirectory: "/srv/houfeng"}}
	items := []struct {
		source, target string
		readOnly       bool
	}{
		{"/srv/houfeng/data/attachments", "/var/lib/houfeng/attachments", false},
		{"/srv/houfeng/maintenance/backup", "/run/houfeng-backup", true},
		{"/srv/houfeng/data/center-config", "/run/houfeng/records-authority", true},
		{"/srv/houfeng/data/secrets/deletion-worker", "/run/secrets", true},
		{"/srv/houfeng/maintenance/record-deletion/center", "/run/houfeng-deletion/center", true},
		{"/srv/houfeng/maintenance/record-deletion/worker", "/run/houfeng-deletion/worker", false},
	}
	var recipe []ordinaryRecipeVolume
	var actual []fenceRuntimeMount
	for _, item := range items {
		rw := !item.readOnly
		recipe = append(recipe, ordinaryRecipeVolume{Type: "bind", Source: item.source, Target: item.target, ReadOnly: item.readOnly})
		actual = append(actual, fenceRuntimeMount{fenceMount: fenceMount{Type: "bind", Source: item.source}, Destination: item.target, RW: &rw})
	}
	if !ordinaryWorkerMountsMatch(intent, actual, recipe) {
		t.Fatal("matching worker mounts rejected")
	}
	rw := true
	actual[3].RW = &rw
	if ordinaryWorkerMountsMatch(intent, actual, recipe) {
		t.Fatal("writable worker secret accepted")
	}
	rw = false
	actual[3].Source = "/srv/houfeng/data/secrets/db-init"
	if ordinaryWorkerMountsMatch(intent, actual, recipe) {
		t.Fatal("foreign worker secret accepted")
	}
}

func TestOrdinaryWorkerRecipePreflight(t *testing.T) {
	value := func(s string) *string { return &s }
	request := ordinaryUpgradeRequest{WorkingDirectory: "/srv/houfeng", OperationID: "op", TargetImageID: "sha256:target"}
	center := ordinaryNamespaceRecipe{Environment: map[string]*string{"HOUFENG_ATTACHMENT_BLOB_BACKEND": value("local")}}
	worker := ordinaryNamespaceRecipe{
		Image: request.TargetImageID, Entrypoint: []string{"/usr/local/bin/houfeng-record-deletion-worker"},
		Restart: "unless-stopped", StopGrace: "2m0s",
		Environment: map[string]*string{"HOUFENG_ATTACHMENT_BLOB_BACKEND": value("local"), "HOUFENG_RECORD_DELETION_WORKER_WIRED": value("true"), "HOUFENG_BACKUP_FENCE_REQUIRED": value("true")},
		Volumes: []ordinaryRecipeVolume{
			{Type: "bind", Source: "/srv/houfeng/data/attachments", Target: "/var/lib/houfeng/attachments"},
			{Type: "bind", Source: "/srv/houfeng/maintenance/backup", Target: "/run/houfeng-backup", ReadOnly: true},
			{Type: "bind", Source: "/srv/houfeng/data/center-config", Target: "/run/houfeng/records-authority", ReadOnly: true},
			{Type: "bind", Source: "/srv/houfeng/data/secrets/deletion-worker", Target: "/run/secrets", ReadOnly: true},
			{Type: "bind", Source: "/srv/houfeng/maintenance/record-deletion/center", Target: "/run/houfeng-deletion/center", ReadOnly: true},
			{Type: "bind", Source: "/srv/houfeng/maintenance/record-deletion/worker", Target: "/run/houfeng-deletion/worker"},
		},
	}
	if !ordinaryWorkerRecipeMatches(worker, center, request, false) {
		t.Fatal("valid unmanaged worker recipe rejected")
	}
	currentWorker := worker
	currentWorker.Environment = make(map[string]*string, len(worker.Environment)+5)
	for key, v := range worker.Environment {
		currentWorker.Environment[key] = v
	}
	for _, key := range []string{"HOUFENG_ATTACHMENT_S3_ENDPOINT", "HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE", "HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE", "HOUFENG_ATTACHMENT_S3_BUCKET", "HOUFENG_ATTACHMENT_S3_SECURE"} {
		center.Environment[key] = value("")
		currentWorker.Environment[key] = value("")
	}
	currentWorker.Volumes = append(append([]ordinaryRecipeVolume(nil), worker.Volumes...), ordinaryRecipeVolume{Type: "bind", Source: "/srv/houfeng/optional-secrets/local", Target: ordinaryS3SecretMount, ReadOnly: true})
	if !ordinaryWorkerRecipeMatches(currentWorker, center, request, false, true) {
		t.Fatal("valid current local worker rejected")
	}
	currentWorker.Volumes[len(currentWorker.Volumes)-1].Source = "/srv/houfeng/optional-secrets/s3"
	if ordinaryWorkerRecipeMatches(currentWorker, center, request, false, true) {
		t.Fatal("local worker accepted S3 secret directory")
	}
	center.Environment["HOUFENG_ATTACHMENT_BLOB_BACKEND"] = value("s3")
	currentWorker.Environment["HOUFENG_ATTACHMENT_BLOB_BACKEND"] = value("s3")
	if !ordinaryWorkerRecipeMatches(currentWorker, center, request, false, true) {
		t.Fatal("valid current S3 worker rejected")
	}
	currentWorker.Environment["HOUFENG_ATTACHMENT_S3_BUCKET"] = value("other")
	if ordinaryWorkerRecipeMatches(currentWorker, center, request, false, true) {
		t.Fatal("worker accepted differing S3 bucket")
	}
	center.Environment["HOUFENG_ATTACHMENT_BLOB_BACKEND"] = value("local")
	for _, tc := range []struct {
		name   string
		mutate func(*ordinaryNamespaceRecipe)
	}{
		{"synthetic worker", func(w *ordinaryNamespaceRecipe) { *w = ordinaryNamespaceRecipe{Image: request.TargetImageID} }},
		{"wrong image", func(w *ordinaryNamespaceRecipe) { w.Image = "other" }},
		{"missing entrypoint", func(w *ordinaryNamespaceRecipe) { w.Entrypoint = nil }},
		{"extra command", func(w *ordinaryNamespaceRecipe) { w.Command = []string{"unexpected"} }},
		{"wrong signal", func(w *ordinaryNamespaceRecipe) { w.StopSignal = "SIGKILL" }},
		{"short grace", func(w *ordinaryNamespaceRecipe) { w.StopGrace = "10s" }},
		{"no restart", func(w *ordinaryNamespaceRecipe) { w.Restart = "no" }},
		{"missing fence", func(w *ordinaryNamespaceRecipe) { w.Environment["HOUFENG_BACKUP_FENCE_REQUIRED"] = nil }},
		{"wrong backend", func(w *ordinaryNamespaceRecipe) { w.Environment["HOUFENG_ATTACHMENT_BLOB_BACKEND"] = value("s3") }},
		{"writable credential", func(w *ordinaryNamespaceRecipe) { w.Volumes[3].ReadOnly = false }},
		{"wrong fence mount", func(w *ordinaryNamespaceRecipe) { w.Volumes[1].Source = "/tmp/backup" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := worker
			changed.Volumes = append([]ordinaryRecipeVolume(nil), worker.Volumes...)
			changed.Environment = make(map[string]*string, len(worker.Environment))
			for k, v := range worker.Environment {
				changed.Environment[k] = v
			}
			tc.mutate(&changed)
			if ordinaryWorkerRecipeMatches(changed, center, request, false) {
				t.Fatal("invalid worker recipe accepted")
			}
		})
	}
	managed := worker
	managed.Volumes = append(append([]ordinaryRecipeVolume(nil), worker.Volumes...), ordinaryRecipeVolume{Type: "bind", Source: "/srv/houfeng/maintenance/ordinary-boot", Target: "/run/houfeng-managed-local-boot", ReadOnly: true})
	request.ManagedLocalBoot = true
	if !ordinaryWorkerRecipeMatches(managed, center, request, false) {
		t.Fatal("valid managed worker recipe rejected")
	}
	managed.Restart = "always"
	if ordinaryWorkerRecipeMatches(managed, center, request, false) {
		t.Fatal("managed worker accepted incompatible restart policy")
	}
	request.ManagedLocalBoot = false
	continued := worker
	continued.Volumes = append(append([]ordinaryRecipeVolume(nil), worker.Volumes...), ordinaryRecipeVolume{Type: "bind", Source: "/srv/houfeng/maintenance/ordinary-operations/op/local-boot-continuity.json", Target: "/run/houfeng-local-boot-continuity.json", ReadOnly: true})
	if !ordinaryWorkerRecipeMatches(continued, center, request, true) {
		t.Fatal("valid continuity worker recipe rejected")
	}
}

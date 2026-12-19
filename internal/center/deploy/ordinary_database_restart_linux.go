//go:build linux

package deploy

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

type ordinaryNamespaceRecipe struct {
	Image       string                 `json:"image"`
	Entrypoint  []string               `json:"entrypoint"`
	Command     []string               `json:"command"`
	StopSignal  string                 `json:"stop_signal"`
	StopGrace   string                 `json:"stop_grace_period"`
	Environment map[string]*string     `json:"environment"`
	Restart     string                 `json:"restart"`
	Volumes     []ordinaryRecipeVolume `json:"volumes"`
}

type ordinaryRecipeVolume struct {
	Type     string `json:"type"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"read_only"`
}

type ordinaryUpgradeServiceRecipes struct {
	Database  ordinaryRuntimeRecipeService `json:"db"`
	Namespace ordinaryNamespaceRecipe      `json:"houfeng-local-namespace-init"`
	Center    ordinaryNamespaceRecipe      `json:"houfeng"`
	Authority ordinaryNamespaceRecipe      `json:"houfeng-record-authority"`
	Processor ordinaryNamespaceRecipe      `json:"houfeng-content-processor"`
	Worker    ordinaryNamespaceRecipe      `json:"houfeng-record-deletion-worker"`
}

// The DB service is unaffected by the target-image/secret override. Read the
// pinned recipe directly before intent publication; never retain config output.
func ordinaryCaptureDatabaseRestart(ctx context.Context, request ordinaryUpgradeRequest, expected ordinaryComposeRecipe, commitment string, continuity bool, workerDigest string, contractWire []byte) (fenceRestart, ordinaryUpgradeServiceRecipes, error) {
	selected := ordinaryUpgradeIntent{Request: request, Recipe: expected, Target: ordinaryTargetIntent{WorkerSHA256: workerDigest, ContractWire: contractWire}}
	before, err := ordinaryCaptureComposeRecipe(request.WorkingDirectory)
	if err != nil || before.Compose != expected.Compose || before.Environment != expected.Environment || !ordinaryVerifyEnvironmentCommitment(request, commitment, before.Environment.SHA256) || before.ProxyName != expected.ProxyName || before.Proxy != expected.Proxy || !ordinaryComposeOverrideMatches(selected, continuity) {
		return fenceRestart{}, ordinaryUpgradeServiceRecipes{}, errOrdinaryUpgrade
	}
	override := filepath.Join(request.WorkingDirectory, "maintenance", "ordinary-operations", request.OperationID, "compose-override.yaml")
	args := []string{"--host", "unix:///var/run/docker.sock", "compose", "--project-name", request.Project, "--project-directory", request.WorkingDirectory, "--file", filepath.Join(request.WorkingDirectory, "compose.yaml"), "--file", filepath.Join(request.WorkingDirectory, expected.ProxyName), "--file", override, "config", "--format", "json"}
	command := exec.CommandContext(ctx, "/usr/bin/docker", args...)
	command.WaitDelay = 3 * time.Second
	command.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "DOCKER_CONFIG=/nonexistent", "HOUFENG_IMAGE=" + request.TargetImageID}
	var output, stderr fenceLimitedBuffer
	defer func() { clear(output.Bytes()); clear(stderr.Bytes()) }()
	command.Stdout, command.Stderr = &output, &stderr
	if command.Run() != nil || output.overflow || stderr.overflow {
		return fenceRestart{}, ordinaryUpgradeServiceRecipes{}, errOrdinaryUpgrade
	}
	var config struct {
		Services ordinaryUpgradeServiceRecipes `json:"services"`
	}
	if json.Unmarshal(output.Bytes(), &config) != nil {
		return fenceRestart{}, ordinaryUpgradeServiceRecipes{}, errOrdinaryUpgrade
	}
	if workerDigest != "" && !ordinaryWorkerRecipeMatches(config.Services.Worker, config.Services.Center, request, continuity, ordinaryIntentC87(selected) || ordinaryIntentC88(selected) || ordinaryIntentC89(selected) || ordinaryIntentC90(selected)) {
		return fenceRestart{}, ordinaryUpgradeServiceRecipes{}, errOrdinaryUpgrade
	}
	if request.ManagedLocalBoot {
		services := []ordinaryNamespaceRecipe{config.Services.Namespace, config.Services.Center, config.Services.Processor, config.Services.Authority}
		if workerDigest != "" {
			services = append(services, config.Services.Worker)
		}
		for _, service := range services {
			if !ordinaryManagedRecipeMatches(ordinaryRuntimeRecipeService{Environment: service.Environment, Volumes: service.Volumes, Restart: service.Restart}, request.WorkingDirectory, request.OperationID) {
				return fenceRestart{}, ordinaryUpgradeServiceRecipes{}, errOrdinaryUpgrade
			}
		}
	}
	policy, valid := ordinaryRecipeRestart(config.Services.Database.Restart)
	after, err := ordinaryCaptureComposeRecipe(request.WorkingDirectory)
	if err != nil || after.Compose != expected.Compose || after.Environment != expected.Environment || !ordinaryVerifyEnvironmentCommitment(request, commitment, after.Environment.SHA256) || after.ProxyName != expected.ProxyName || after.Proxy != expected.Proxy || !ordinaryComposeOverrideMatches(selected, continuity) || !valid || policy.Name == "no" {
		return fenceRestart{}, ordinaryUpgradeServiceRecipes{}, errOrdinaryUpgrade
	}
	return policy, config.Services, nil
}

// The target override can synthesize a service absent from the retained recipe.
// Require the runnable worker contract before publishing the durable intent.
func ordinaryWorkerRecipeMatches(worker, center ordinaryNamespaceRecipe, request ordinaryUpgradeRequest, continuity bool, current ...bool) bool {
	policy, valid := ordinaryRecipeRestart(worker.Restart)
	grace, err := time.ParseDuration(worker.StopGrace)
	backend := worker.Environment["HOUFENG_ATTACHMENT_BLOB_BACKEND"]
	centerBackend := center.Environment["HOUFENG_ATTACHMENT_BLOB_BACKEND"]
	wired := worker.Environment["HOUFENG_RECORD_DELETION_WORKER_WIRED"]
	fence := worker.Environment["HOUFENG_BACKUP_FENCE_REQUIRED"]
	isCurrent := len(current) > 0 && current[0]
	if isCurrent {
		if backend == nil || (*backend != "local" && *backend != "s3") || ((*backend == "s3") && (request.ManagedLocalBoot || continuity)) {
			return false
		}
		for _, key := range []string{"HOUFENG_ATTACHMENT_S3_ENDPOINT", "HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE", "HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE", "HOUFENG_ATTACHMENT_S3_BUCKET", "HOUFENG_ATTACHMENT_S3_SECURE"} {
			a, b := worker.Environment[key], center.Environment[key]
			if a == nil || b == nil || *a != *b {
				return false
			}
		}
	}
	return worker.Image == request.TargetImageID && len(worker.Entrypoint) == 1 && worker.Entrypoint[0] == "/usr/local/bin/houfeng-record-deletion-worker" && len(worker.Command) == 0 &&
		(worker.StopSignal == "" || worker.StopSignal == "SIGTERM") && err == nil && grace >= 2*time.Minute && valid && policy.Name != "no" &&
		(!request.ManagedLocalBoot || policy == (fenceRestart{Name: "unless-stopped"})) &&
		wired != nil && *wired == "true" && fence != nil && *fence == "true" && backend != nil && centerBackend != nil && *backend == *centerBackend &&
		ordinaryWorkerRecipeMountsMatch(request.WorkingDirectory, request.OperationID, request.ManagedLocalBoot, continuity, worker.Volumes, isCurrent, backend)
}

func ordinaryIntentDatabase(intent ordinaryUpgradeIntent) (fenceContainer, bool) {
	for _, item := range intent.Fence.Containers {
		if item.ID == intent.Request.DatabaseContainerID && item.Service == "db" {
			return item, true
		}
	}
	return fenceContainer{}, false
}

// READY and the exact restoration receipt precede this transition. The DB is
// retained; only the restart policy recorded before the fence may be restored.
func ordinaryRestoreDatabaseRestart(ctx context.Context, intent ordinaryUpgradeIntent, digest, password string, operationDir int) error {
	if _, present, err := ordinaryReadReady(operationDir, intent, digest); err != nil || !present {
		return errOrdinaryUpgrade
	}
	original, found := ordinaryIntentDatabase(intent)
	if !found || original.Restart.Name == "no" {
		return errOrdinaryUpgrade
	}
	check := func(wantRestart fenceRestart) error {
		db, err := fenceInspect(ctx, original.ID)
		if err != nil || db.state != "running" || !fenceSameAnchors(original, db.anchor) || !ordinaryExactNetworks(original.Networks, db.anchor.Networks) || db.anchor.Restart != wantRestart {
			return errOrdinaryUpgrade
		}
		observer, physical, err := ordinaryOriginalObserver(ctx, intent.Request, intent.Fence, password)
		if err != nil || !ordinarySamePhysical(physical, intent.Physical) {
			ordinaryCloseControlObserver(observer)
			return errOrdinaryUpgrade
		}
		if err := observer.Close(ctx); err != nil {
			return errOrdinaryUpgrade
		}
		return nil
	}
	current, err := fenceInspect(ctx, original.ID)
	if err != nil {
		return errOrdinaryUpgrade
	}
	if current.anchor.Restart == original.Restart {
		return check(original.Restart)
	}
	if current.anchor.Restart != (fenceRestart{Name: "no"}) || check(fenceRestart{Name: "no"}) != nil {
		return errOrdinaryUpgrade
	}
	policy := original.Restart.Name
	if original.Restart.MaximumRetryCount != 0 {
		if policy != "on-failure" || original.Restart.MaximumRetryCount < 0 {
			return errOrdinaryUpgrade
		}
		policy += ":" + strconv.Itoa(original.Restart.MaximumRetryCount)
	}
	if _, err := fenceDocker(ctx, "update", "--restart="+policy, original.ID); err != nil {
		return errOrdinaryUpgrade
	}
	return check(original.Restart)
}

func ordinaryDatabaseRecipeMatches(intent ordinaryUpgradeIntent, config map[string]ordinaryRuntimeRecipeService) bool {
	db, found := ordinaryIntentDatabase(intent)
	service, present := config["db"]
	policy, valid := ordinaryRecipeRestart(service.Restart)
	return found && present && valid && policy.Name != "no" && policy == db.Restart
}

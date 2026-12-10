package deploy_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// This renders the Compose model only; it does not contact a Docker daemon.
func TestProductionComposeRendersConsistentAttachmentBackends(t *testing.T) {
	docker, err := exec.LookPath("docker")
	if err != nil {
		t.Skip("Docker Compose is not installed")
	}
	if err := exec.Command(docker, "compose", "version").Run(); err != nil {
		t.Skip("Docker Compose plugin is not available")
	}
	root := repoRoot(t)
	for _, tc := range []struct {
		name, backend, want string
	}{
		{"default", "", "local"},
		{"local", "local", "local"},
		{"s3", "s3", "s3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			envFile := filepath.Join(t.TempDir(), "compose.env")
			if err := os.WriteFile(envFile, nil, 0600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(docker, "compose", "--project-name", "houfeng-render-test", "--project-directory", root, "--env-file", envFile, "-f", filepath.Join(root, "compose.yaml"), "config", "--format", "json")
			cmd.Env = []string{
				"PATH=" + os.Getenv("PATH"),
				"HOME=" + os.Getenv("HOME"),
				"HOUFENG_IMAGE=example.invalid/houfeng:test",
				"HOUFENG_PUBLIC_BASE_URL=https://example.invalid",
				"HOUFENG_INITIAL_USERNAME=admin",
				"POSTGRES_BOOTSTRAP_PASSWORD=bootstrap",
				"HOUFENG_RUNTIME_PASSWORD=runtime",
				"HOUFENG_PLATFORM_ADMIN_PASSWORD=admin",
				"HOUFENG_RECORD_DELETION_WORKER_PASSWORD=worker",
				"HOUFENG_MIGRATOR_PASSWORD=migrator",
				"HOUFENG_INITIAL_PASSWORD=initial",
				"HOUFENG_SESSION_HMAC_KEY=session",
			}
			if config, ok := os.LookupEnv("DOCKER_CONFIG"); ok {
				cmd.Env = append(cmd.Env, "DOCKER_CONFIG="+config)
			}
			if tc.backend != "" {
				cmd.Env = append(cmd.Env, "HOUFENG_ATTACHMENT_BLOB_BACKEND="+tc.backend)
			}
			body, err := cmd.Output()
			if err != nil {
				t.Fatalf("render Compose: %v", err)
			}
			var config struct {
				Services map[string]struct {
					Environment map[string]string `json:"environment"`
					Volumes     []struct {
						Source   string `json:"source"`
						Target   string `json:"target"`
						ReadOnly bool   `json:"read_only"`
					} `json:"volumes"`
				} `json:"services"`
			}
			if err := json.Unmarshal(body, &config); err != nil {
				t.Fatalf("decode rendered Compose: %v", err)
			}
			for _, name := range []string{"houfeng-secrets-init", "houfeng-db-init", "houfeng-local-namespace-init", "houfeng", "houfeng-content-processor", "houfeng-record-deletion-worker"} {
				service, ok := config.Services[name]
				if !ok || service.Environment["HOUFENG_ATTACHMENT_BLOB_BACKEND"] != tc.want {
					t.Fatalf("%s backend = %q, want %q", name, service.Environment["HOUFENG_ATTACHMENT_BLOB_BACKEND"], tc.want)
				}
			}
			worker := config.Services["houfeng-record-deletion-worker"]
			for _, volume := range worker.Volumes {
				if volume.Target == "/run/secrets" && volume.Source == filepath.Join(root, "data", "secrets", "deletion-worker") && volume.ReadOnly {
					return
				}
			}
			t.Fatal("worker missing its read-only derived secret directory")
		})
	}
}

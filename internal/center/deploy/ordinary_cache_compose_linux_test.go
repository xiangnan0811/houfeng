//go:build linux

package deploy

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The ordinary override is frozen independently of the operator's stock
// recipe. A current recipe retains its cache bind; an old one stays unchanged.
func TestOrdinaryCacheComposeRendering(t *testing.T) {
	docker, err := exec.LookPath("docker")
	if err != nil || exec.Command(docker, "compose", "version").Run() != nil {
		t.Skip("Docker Compose plugin unavailable")
	}
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	stock, err := os.ReadFile(filepath.Join(root, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	const bind = "      - ./data/agent-release-cache:/var/lib/houfeng/agent-release-cache\n"
	if strings.Count(string(stock), bind) != 1 {
		t.Fatal("current stock recipe must contain the Center cache bind once")
	}
	for _, tc := range []struct {
		name string
		base string
		want bool
	}{
		{"current", string(stock), true},
		{"historical", strings.Replace(string(stock), bind, "", 1), false},
	} {
		for _, proxy := range []string{"compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
			t.Run(tc.name+"/"+proxy, func(t *testing.T) {
				work := t.TempDir()
				base := filepath.Join(work, "compose.yaml")
				if err := os.WriteFile(base, []byte(tc.base), 0600); err != nil {
					t.Fatal(err)
				}
				request := ordinaryUpgradeRequest{OperationID: "test", WorkingDirectory: work, TargetImageID: "sha256:" + strings.Repeat("a", 64)}
				override, err := ordinaryComposeOverride(request, false, true, false, true)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(override), "agent-release-cache") {
					t.Fatal("ordinary override changed its frozen cache-independent contract")
				}
				overridePath := filepath.Join(work, "override.yaml")
				if err := os.WriteFile(overridePath, override, 0600); err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command(docker, "compose", "--project-name", "cache-render", "--project-directory", work, "-f", base, "-f", filepath.Join(root, proxy), "-f", overridePath, "config", "--format", "json")
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + work, "HOUFENG_IMAGE=" + request.TargetImageID, "HOUFENG_PUBLIC_BASE_URL=https://example.invalid", "HOUFENG_INITIAL_USERNAME=fixture", "HOUFENG_PROXY_NETWORK=fixture", "POSTGRES_BOOTSTRAP_PASSWORD=fixture", "HOUFENG_RUNTIME_PASSWORD=fixture", "HOUFENG_PLATFORM_ADMIN_PASSWORD=fixture", "HOUFENG_RECORD_DELETION_WORKER_PASSWORD=fixture", "HOUFENG_MIGRATOR_PASSWORD=fixture", "HOUFENG_INITIAL_PASSWORD=fixture", "HOUFENG_SESSION_HMAC_KEY=fixture"}
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("render ordinary Compose: %v", err)
				}
				var config struct {
					Services map[string]struct {
						Volumes []ordinaryRecipeVolume `json:"volumes"`
					} `json:"services"`
				}
				if err := json.Unmarshal(out, &config); err != nil {
					t.Fatal(err)
				}
				found := false
				for name, service := range config.Services {
					for _, volume := range service.Volumes {
						if volume.Target != "/var/lib/houfeng/agent-release-cache" {
							continue
						}
						if found || name != "houfeng" || volume.Type != "bind" || volume.Source != filepath.Join(work, "data/agent-release-cache") || volume.ReadOnly {
							t.Fatalf("unexpected cache mount in %s: %+v", name, volume)
						}
						found = true
					}
				}
				if found != tc.want {
					t.Fatalf("cache bind present = %v, want %v", found, tc.want)
				}
			})
		}
	}
}

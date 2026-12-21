//go:build linux

package deploy

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	const security = "    security_opt:\n      - \"no-new-privileges:true\"\n"
	worker := strings.Index(string(stock), "\n  houfeng-record-deletion-worker:\n")
	if worker < 0 || !strings.Contains(string(stock[worker:]), security) {
		t.Fatal("worker security fixture missing")
	}
	withSecurity := func(replacement string) string {
		return string(stock[:worker]) + strings.Replace(string(stock[worker:]), security, replacement, 1)
	}
	contract := ordinaryTargetContract{Version: 1, NativeProtocolVersion: ordinaryNativeProtocolVersion, SchemaVersion: 87, CanonicalMigrationSet: []byte("migration"), CanonicalPrivilegeSet: []byte("privilege"), RecordDeletionWorker: true}
	contract.SourceIdentitySHA256 = ordinaryContractDigest(contract.CanonicalMigrationSet, contract.CanonicalPrivilegeSet)
	wire, err := json.Marshal(contract)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		base string
		want bool
	}{
		{"current", string(stock), true},
		{"worker-from-override", withSecurity(""), true},
		{"additional-security", withSecurity(security + "      - apparmor=fixture\n"), true},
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
				proxyBody, err := os.ReadFile(filepath.Join(root, proxy))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(work, proxy), proxyBody, 0600); err != nil {
					t.Fatal(err)
				}
				request.Project = "cache-render"
				intent := ordinaryUpgradeIntent{Request: request, Recipe: ordinaryComposeRecipe{ProxyName: proxy}, Target: ordinaryTargetIntent{WorkerSHA256: strings.Repeat("b", 64), ContractWire: append(wire, '\n')}}
				cmd := ordinaryComposeExec(t.Context(), intent, []byte(tc.base), overridePath, "config", "--format", "json")
				cmd.Path = docker
				cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + work, "HOUFENG_IMAGE=" + request.TargetImageID, "HOUFENG_PUBLIC_BASE_URL=https://example.invalid", "HOUFENG_INITIAL_USERNAME=fixture", "HOUFENG_PROXY_NETWORK=fixture", "POSTGRES_BOOTSTRAP_PASSWORD=fixture", "HOUFENG_RUNTIME_PASSWORD=fixture", "HOUFENG_PLATFORM_ADMIN_PASSWORD=fixture", "HOUFENG_RECORD_DELETION_WORKER_PASSWORD=fixture", "HOUFENG_MIGRATOR_PASSWORD=fixture", "HOUFENG_INITIAL_PASSWORD=fixture", "HOUFENG_SESSION_HMAC_KEY=fixture"}
				out, err := cmd.Output()
				if err != nil {
					if exit, ok := err.(*exec.ExitError); ok {
						t.Fatalf("render ordinary Compose: %v: %s", err, exit.Stderr)
					}
					t.Fatal(err)
				}
				var config struct {
					Services map[string]struct {
						Volumes  []ordinaryRecipeVolume `json:"volumes"`
						Security []string               `json:"security_opt"`
						Drop     []string               `json:"cap_drop"`
						ReadOnly bool                   `json:"read_only"`
						User     string                 `json:"user"`
					} `json:"services"`
				}
				if err := json.Unmarshal(out, &config); err != nil {
					t.Fatal(err)
				}
				worker := config.Services["houfeng-record-deletion-worker"]
				wantSecurity := []string{"no-new-privileges:true"}
				if tc.name == "additional-security" {
					wantSecurity = append(wantSecurity, "apparmor=fixture")
				}
				slices.Sort(worker.Security)
				slices.Sort(wantSecurity)
				if !slices.Equal(worker.Security, wantSecurity) || !worker.ReadOnly || worker.User != "10001:10001" || !slices.Equal(worker.Drop, []string{"ALL"}) {
					t.Fatalf("worker security changed: %+v", worker)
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

//go:build linux

package deploy

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func sourceActivationTestRecipe(t *testing.T) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "..", "..", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestSourceActivationWorkerBase(t *testing.T) {
	stock := sourceActivationTestRecipe(t)
	long := strings.Replace(string(stock), "HOUFENG_RECORD_DELETION_WORKER_WIRED: \"true\"", "HOUFENG_RECORD_DELETION_WORKER_WIRED: true", 3)
	long = strings.Replace(long, "      - ./maintenance/record-deletion/center:/run/houfeng-deletion/center\n      - ./maintenance/record-deletion/worker:/run/houfeng-deletion/worker:ro", "      - type: bind\n        source: ./maintenance/record-deletion/center\n        target: /run/houfeng-deletion/center\n        read_only: false\n      - type: bind\n        source: ./maintenance/record-deletion/worker\n        target: /run/houfeng-deletion/worker\n        read_only: true", 1)
	list := strings.Replace(string(stock), "    environment:\n      HOUFENG_RECORD_DELETION_WORKER_WIRED: \"true\"\n    volumes:", "    environment:\n      - HOUFENG_RECORD_DELETION_WORKER_WIRED=true\n    volumes:", 1)
	prefix, processor, _ := strings.Cut(string(stock), "  houfeng-content-processor:\n")
	historical := prefix + "  houfeng-content-processor:\n" + strings.Replace(processor, "      HOUFENG_RECORD_DELETION_WORKER_WIRED: \"true\"\n", "", 1)
	for _, tc := range []struct {
		name, input string
		valid       bool
	}{
		{"stock short syntax", string(stock), true},
		{"historical without cache", strings.Replace(string(stock), "      - ./data/agent-release-cache:/var/lib/houfeng/agent-release-cache\n", "", 1), true},
		{"duplicate cache bind", strings.Replace(string(stock), "      - ./data/agent-release-cache:/var/lib/houfeng/agent-release-cache\n", "      - ./data/agent-release-cache:/var/lib/houfeng/agent-release-cache\n      - ./data/agent-release-cache:/var/lib/houfeng/agent-release-cache\n", 1), false},
		{"long syntax", long, true},
		{"list environment", list, true},
		{"historical processor", historical, true},
		{"missing worker", strings.Replace(string(stock), "  houfeng-record-deletion-worker:", "  renamed-worker:", 1), false},
		{"missing wiring", strings.Replace(string(stock), "      HOUFENG_RECORD_DELETION_WORKER_WIRED: \"true\"\n", "", 1), false},
		{"duplicate wiring", strings.Replace(string(stock), "      HOUFENG_RECORD_DELETION_WORKER_WIRED: \"true\"\n", "      HOUFENG_RECORD_DELETION_WORKER_WIRED: \"true\"\n      HOUFENG_RECORD_DELETION_WORKER_WIRED: \"true\"\n", 1), false},
		{"wrong bind mode", strings.Replace(string(stock), "./maintenance/record-deletion/worker:/run/houfeng-deletion/worker:ro", "./maintenance/record-deletion/worker:/run/houfeng-deletion/worker", 1), false},
		{"duplicate bind", strings.Replace(string(stock), "      - ./maintenance/record-deletion/center:/run/houfeng-deletion/center\n", "      - ./maintenance/record-deletion/center:/run/houfeng-deletion/center\n      - ./maintenance/record-deletion/center:/run/houfeng-deletion/center\n", 1), false},
		{"extra document", string(stock) + "\n---\nservices: {}\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			derived, err := sourceActivationWorkerBase([]byte(tc.input))
			if (err == nil) != tc.valid {
				t.Fatalf("derivation error: %v", err)
			}
			if err != nil {
				return
			}
			var doc struct {
				Services map[string]struct {
					Environment any   `yaml:"environment"`
					Volumes     []any `yaml:"volumes"`
				} `yaml:"services"`
				Secrets map[string]any `yaml:"secrets"`
			}
			if err := yaml.Unmarshal(derived, &doc); err != nil {
				t.Fatal(err)
			}
			if _, ok := doc.Services["houfeng-record-deletion-worker"]; ok {
				t.Fatal("worker retained")
			}
			for _, service := range []string{"houfeng", "houfeng-secrets-init", "houfeng-storage-init", "houfeng-content-processor"} {
				encoded, _ := yaml.Marshal(doc.Services[service].Environment)
				if bytes.Contains(encoded, []byte("HOUFENG_RECORD_DELETION_WORKER_WIRED")) {
					t.Fatal("worker wiring retained")
				}
			}
			mounts, _ := yaml.Marshal(doc.Services["houfeng"].Volumes)
			if bytes.Contains(mounts, []byte("/run/houfeng-deletion/")) || bytes.Contains(mounts, []byte("/var/lib/houfeng/agent-release-cache")) || !bytes.Contains(mounts, []byte("/run/houfeng/records-authority")) {
				t.Fatal("Center mounts changed incorrectly")
			}
			if len(doc.Secrets) == 0 || !bytes.Contains(derived, []byte("POSTGRES_BOOTSTRAP_PASSWORD:+POSTGRES_BOOTSTRAP_PASSWORD")) {
				t.Fatal("secret masks changed")
			}
		})
	}
}

func TestSourceActivationHistoricalOverrideExact(t *testing.T) {
	p := sourceActivationDockerPlan{ImageID: "sha256:" + strings.Repeat("a", 64), TargetSHA256: strings.Repeat("b", 64)}
	entrypoint, _ := json.Marshal(strings.ReplaceAll(sourceActivationReaderEntrypoint, "$", "$$"))
	common := "    image: \"" + p.ImageID + "\"\n    restart: \"no\"\n    labels:\n      houfeng.source.activation: \"" + p.TargetSHA256 + "\"\n"
	want := "services:\n" +
		"  houfeng-secrets-init:\n" + common +
		"  houfeng-local-namespace-init:\n" + common +
		"  houfeng-record-authority:\n" + common +
		"  houfeng-content-processor:\n" + common + "    entrypoint: [\"/bin/sh\", \"-ec\", " + string(entrypoint) + ", \"houfeng-source\"]\n" +
		"  houfeng:\n" + common + "    entrypoint: [\"/bin/sh\", \"-ec\", " + string(entrypoint) + ", \"houfeng-source\"]\n    command: [\"/usr/local/bin/houfeng-center\"]\n"
	if string(p.composeOverride()) != want {
		t.Fatal("historical override bytes changed")
	}
	p.WorkerRecipe = true
	if string(p.composeOverride()) != want {
		t.Fatal("worker override differs from historical bytes")
	}
}

// Set HOUFENG_TEST_COMPOSE_BINARY to an already-installed standalone Compose
// executable for the optional offline rendered fixture; no daemon is used.
func TestSourceActivationWorkerRenderedFixture(t *testing.T) {
	binary := os.Getenv("HOUFENG_TEST_COMPOSE_BINARY")
	if binary == "" {
		t.Skip("set HOUFENG_TEST_COMPOSE_BINARY for standalone Compose fixture")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("Compose binary must be an absolute path")
	}
	derived, err := sourceActivationWorkerBase(sourceActivationTestRecipe(t))
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	private := t.TempDir()
	base := filepath.Join(private, "derived.yaml")
	override := filepath.Join(private, "override.yaml")
	p := sourceActivationDockerPlan{ImageID: "sha256:" + strings.Repeat("a", 64), TargetSHA256: strings.Repeat("b", 64), WorkerRecipe: true}
	if err := os.WriteFile(base, derived, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(override, p.composeOverride(), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		t.Run(name, func(t *testing.T) {
			proxy, err := os.ReadFile(filepath.Join("..", "..", "..", name))
			if err != nil {
				t.Fatal(err)
			}
			proxyPath := filepath.Join(work, name)
			if err := os.WriteFile(proxyPath, proxy, 0600); err != nil {
				t.Fatal(err)
			}
			run := func(args ...string) []byte {
				argv := []string{"--project-name", "sourcefixture", "--project-directory", work, "--file", base, "--file", proxyPath, "--file", override}
				cmd := exec.Command(binary, append(argv, args...)...)
				cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + work, "HOUFENG_IMAGE=" + p.ImageID, "HOUFENG_PUBLIC_BASE_URL=https://example.invalid", "HOUFENG_INITIAL_USERNAME=fixture", "HOUFENG_PROXY_NETWORK=fixture", "POSTGRES_BOOTSTRAP_PASSWORD=fixture", "HOUFENG_RUNTIME_PASSWORD=fixture", "HOUFENG_PLATFORM_ADMIN_PASSWORD=fixture", "HOUFENG_RECORD_DELETION_WORKER_PASSWORD=fixture", "HOUFENG_MIGRATOR_PASSWORD=fixture", "HOUFENG_INITIAL_PASSWORD=fixture", "HOUFENG_SESSION_HMAC_KEY=fixture"}
				out, err := cmd.Output()
				if err != nil {
					t.Fatalf("Compose %v: %v", args, err)
				}
				return out
			}
			var rendered struct {
				Services map[string]struct {
					Environment map[string]any `json:"environment"`
					Volumes     []struct {
						Target string `json:"target"`
						Source string `json:"source"`
					} `json:"volumes"`
				} `json:"services"`
			}
			if err := json.Unmarshal(run("config", "--format", "json"), &rendered); err != nil {
				t.Fatal(err)
			}
			if _, ok := rendered.Services["houfeng-record-deletion-worker"]; ok {
				t.Fatal("rendered worker")
			}
			for _, service := range []string{"houfeng", "houfeng-secrets-init", "houfeng-storage-init", "houfeng-content-processor"} {
				if _, ok := rendered.Services[service].Environment["HOUFENG_RECORD_DELETION_WORKER_WIRED"]; ok {
					t.Fatal("rendered worker wiring")
				}
			}
			attachment := false
			for _, volume := range rendered.Services["houfeng"].Volumes {
				if strings.HasPrefix(volume.Target, "/run/houfeng-deletion/") {
					t.Fatal("rendered deletion bind")
				}
				if volume.Target == "/var/lib/houfeng/attachments" {
					attachment = volume.Source == filepath.Join(work, "data/attachments")
				}
			}
			if !attachment {
				t.Fatal("rendered attachment bind does not use original project directory")
			}
			for _, service := range []string{"houfeng", "houfeng-content-processor", "houfeng-secrets-init"} {
				first := run("config", "--hash", service)
				if len(strings.Fields(string(first))) != 2 || !bytes.Equal(first, run("config", "--hash", service)) {
					t.Fatal("unstable service hash")
				}
			}
		})
	}
}

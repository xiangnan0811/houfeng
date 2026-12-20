//go:build linux

package composerecovery

import (
	"bytes"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func TestSourceComposeBaseProjectsCurrentRecipe(t *testing.T) {
	original, err := os.ReadFile(filepath.Join("..", "..", "..", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	originalPath := filepath.Join(dir, "compose.yaml")
	if err := os.WriteFile(originalPath, original, 0600); err != nil {
		t.Fatal(err)
	}
	proxy := []byte("services:\n  houfeng:\n    ports: ['127.0.0.1:16001:16001']\n")
	proxyPath := filepath.Join(dir, "compose.proxy-host.yaml")
	if err := os.WriteFile(proxyPath, proxy, 0600); err != nil {
		t.Fatal(err)
	}
	derivedPath := filepath.Join(dir, "derived.yaml")
	if err := sourceComposeWriteBase(dir, derivedPath, sha256.Sum256(original)); err != nil {
		t.Fatal(err)
	}
	derived, err := os.ReadFile(derivedPath)
	if err != nil {
		t.Fatal(err)
	}
	var recipe struct {
		Services map[string]struct {
			Environment map[string]any `yaml:"environment"`
			Volumes     []any          `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(derived, &recipe); err != nil {
		t.Fatal(err)
	}
	var stockRecipe struct {
		Services map[string]struct {
			Environment map[string]any `yaml:"environment"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(original, &stockRecipe); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"HOUFENG_PUBLIC_BASE_URL", "HOUFENG_TRUSTED_PROXIES", "HOUFENG_INITIAL_USERNAME", "HOUFENG_INITIAL_PASSWORD_FILE", "HOUFENG_SESSION_HMAC_KEY_FILE", "HOUFENG_SESSION_TTL", "HOUFENG_PASSWORD_BCRYPT_COST"} {
		if recipe.Services["houfeng"].Environment[key] != stockRecipe.Services["houfeng"].Environment[key] {
			t.Fatalf("source projection changed restore compatibility value %s", key)
		}
	}
	if _, ok := recipe.Services["houfeng-record-deletion-worker"]; ok {
		t.Fatal("source recipe retained deletion worker")
	}
	for _, volume := range recipe.Services["houfeng"].Volumes {
		if v, ok := volume.(string); ok && strings.Contains(v, "/var/lib/houfeng/agent-release-cache") {
			t.Fatal("source recovery retained disposable cache bind")
		}
	}
	for _, name := range []string{"houfeng", "houfeng-content-processor", "houfeng-storage-init", "houfeng-secrets-init"} {
		if _, ok := recipe.Services[name].Environment["HOUFENG_RECORD_DELETION_WORKER_WIRED"]; ok {
			t.Fatalf("%s retained worker wiring", name)
		}
	}
	var centerMounts []sourceRestoreStockMount
	for _, volume := range recipe.Services["houfeng"].Volumes {
		v, ok := volume.(string)
		if !ok {
			t.Fatalf("unexpected Center volume syntax: %v", volume)
		}
		parts := strings.Split(v, ":")
		if len(parts) < 2 || !strings.HasPrefix(parts[0], "./") {
			t.Fatalf("unexpected Center volume: %q", v)
		}
		centerMounts = append(centerMounts, sourceRestoreStockMount{Type: "bind", Source: filepath.Join(dir, parts[0]), Destination: parts[1], RW: len(parts) < 3 || parts[2] != "ro"})
	}
	stock := sourceRestoreStock{}
	stock.p.Target = dir
	if err := stock.mounts(sourceRestoreStockContainer{Mounts: centerMounts}, "houfeng", sourceRestoreStockOwned); err != nil {
		t.Fatalf("source Center cannot be owned for quarantine: %v", err)
	}
	sealed, err := os.ReadFile(originalPath)
	if err != nil || !bytes.Equal(sealed, original) {
		t.Fatal("sealed stock recipe changed")
	}
	sealedProxy, err := os.ReadFile(proxyPath)
	if err != nil || !bytes.Equal(sealedProxy, proxy) {
		t.Fatal("sealed proxy recipe changed")
	}
	if err := sourceComposeWriteBase(dir, filepath.Join(dir, "wrong.yaml"), sha256.Sum256([]byte("different"))); err == nil {
		t.Fatal("accepted a recipe different from the authenticated asset")
	}
}

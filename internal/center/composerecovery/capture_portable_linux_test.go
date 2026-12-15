//go:build linux

package composerecovery

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptureOptionalSecretsOmitsOnlyEmptyLocalMount(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "optional")
	if err := os.MkdirAll(filepath.Join(source, "local"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(source, "s3"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "s3", "access-key"), []byte("secret"), 0400); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "copy")
	if err := captureCopyOptionalSecrets(context.Background(), source, target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(target, "local")); !os.IsNotExist(err) {
		t.Fatalf("local directory archived: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(target, "s3", "access-key"))
	if err != nil || string(body) != "secret" {
		t.Fatalf("portable secret missing: %v", err)
	}
	if err := os.WriteFile(filepath.Join(source, "local", "unexpected"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := captureCopyOptionalSecrets(context.Background(), source, filepath.Join(root, "nonempty")); err == nil {
		t.Fatal("nonempty local mount accepted")
	}
	if err := os.Remove(filepath.Join(source, "local", "unexpected")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(source, "local")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(source, "s3"), filepath.Join(source, "local")); err != nil {
		t.Fatal(err)
	}
	if err := captureCopyOptionalSecrets(context.Background(), source, filepath.Join(root, "symlink")); err == nil {
		t.Fatal("symlink local mount accepted")
	}
}

func TestCapturePortableSecretsExcludesWorkerCopy(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"db-init", "processor", "local-namespace-init", "deletion-worker"} {
		dir := filepath.Join(source, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "credential"), []byte(name), 0400); err != nil {
			t.Fatal(err)
		}
	}
	target := filepath.Join(root, "target")
	if err := captureCopyPortableSecrets(context.Background(), source, target); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"db-init", "processor", "local-namespace-init"} {
		body, err := os.ReadFile(filepath.Join(target, name, "credential"))
		if err != nil || string(body) != name {
			t.Fatalf("portable group %s: %q, %v", name, body, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(target, "deletion-worker")); !os.IsNotExist(err) {
		t.Fatalf("derived worker credential was included: %v", err)
	}
}

func TestRestoreRejectsExtraSecretGroup(t *testing.T) {
	deployment := t.TempDir()
	for _, name := range []string{".env", "compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		if err := os.WriteFile(filepath.Join(deployment, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"attachments", "records-authority", "center-config", "local-namespace-init"} {
		if err := os.MkdirAll(filepath.Join(deployment, "data", name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, extra := range []string{"deletion-worker", "unknown"} {
		t.Run(extra, func(t *testing.T) {
			secrets := filepath.Join(deployment, "data", "secrets")
			for _, name := range []string{"db-init", "processor", "local-namespace-init", extra} {
				if err := os.MkdirAll(filepath.Join(secrets, name), 0700); err != nil {
					t.Fatal(err)
				}
			}
			if err := restoreDeploymentScope(deployment, nil); err == nil || !strings.Contains(err.Error(), "secret groups") {
				t.Fatalf("unexpected secret group accepted: %v", err)
			}
			if err := os.RemoveAll(secrets); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCaptureLegacyRejectsDeletionChannel(t *testing.T) {
	var center captureContainer
	center.Mounts = append(center.Mounts, struct {
		Type, Source, Destination string
		RW                        bool
	}{Type: "bind", Destination: "/run/houfeng-deletion/worker"})
	source := captureSource{containers: map[string]captureContainer{"houfeng": center}}
	if err := captureWorkerProof(source); err == nil {
		t.Fatal("legacy recipe accepted a deletion worker channel")
	}
	center.Mounts = nil
	source.containers["houfeng"] = center
	if err := captureWorkerProof(source); err != nil {
		t.Fatalf("legacy recipe without worker channel rejected: %v", err)
	}
}

func TestRestoreRejectsUnexpectedSecretFile(t *testing.T) {
	deployment := t.TempDir()
	for _, name := range []string{".env", "compose.yaml", "compose.proxy-host.yaml", "compose.proxy-network.yaml"} {
		if err := os.WriteFile(filepath.Join(deployment, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"attachments", "records-authority", "center-config", "local-namespace-init", "secrets/db-init", "secrets/processor", "secrets/local-namespace-init"} {
		if err := os.MkdirAll(filepath.Join(deployment, "data", name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"aaa-unexpected", "houfeng_runtime_password", "houfeng_platform_admin_password", "houfeng_record_deletion_worker_password", "houfeng_migrator_password"} {
		if err := os.WriteFile(filepath.Join(deployment, "data", "secrets", "db-init", name), nil, 0400); err != nil {
			t.Fatal(err)
		}
	}
	if err := restoreDeploymentScope(deployment, nil); err == nil || !strings.Contains(err.Error(), "unexpected restore secret file") {
		t.Fatalf("unexpected secret file accepted: %v", err)
	}
}

package deploy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStageComposeWorkerSecretBackendTransition(t *testing.T) {
	root := t.TempDir()
	worker := filepath.Join(root, "deletion-worker")
	dbInit := filepath.Join(root, "db-init")
	for _, dir := range []string{worker, dbInit} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	const name = "houfeng_record_deletion_worker_password"
	derived := filepath.Join(worker, name)
	retained := filepath.Join(dbInit, name)
	other := filepath.Join(worker, "unrelated")
	dbTemp := filepath.Join(dbInit, ".secret-123456")
	for _, path := range []string{retained, other, dbTemp} {
		if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, backend := range []string{"", "local", "s3"} {
		if err := stageComposeWorkerSecret(worker, "old password", backend, os.Getegid()); err != nil {
			t.Fatalf("stage %q: %v", backend, err)
		}
		info, err := os.Stat(derived)
		if err != nil || info.Mode().Perm() != 0040 {
			t.Fatalf("derived secret for %q: %v, %v", backend, info, err)
		}
		if err := os.Chmod(derived, 0600); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(derived)
		if err != nil || string(data) != "old password" {
			t.Fatalf("derived secret contents for %q: %v", backend, err)
		}
	}
	for _, path := range []string{retained, other, dbTemp} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "keep" {
			t.Fatalf("unrelated secret %s changed: %v", path, err)
		}
	}
	if err := stageComposeWorkerSecret(worker, "new password", "invalid", os.Getegid()); err == nil {
		t.Fatal("invalid backend accepted")
	}
	data, err := os.ReadFile(derived)
	if err != nil || string(data) != "old password" {
		t.Fatal("invalid backend changed the worker secret")
	}
}

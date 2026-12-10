package deploy

import (
	"errors"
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
	interrupted := filepath.Join(worker, ".secret-123456")
	dbTemp := filepath.Join(dbInit, ".secret-123456")
	for _, path := range []string{retained, other, dbTemp} {
		if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, backend := range []string{"", "local"} {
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
	if err := os.WriteFile(interrupted, []byte("old password"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(interrupted, 0040); err != nil {
		t.Fatal(err)
	}
	for attempt := range 2 {
		if err := stageComposeWorkerSecret(worker, "new password", "s3", os.Getegid()); err != nil {
			t.Fatalf("S3 staging attempt %d: %v", attempt, err)
		}
		for _, path := range []string{derived, interrupted} {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("worker secret %s remains after S3 staging: %v", path, err)
			}
		}
		for _, path := range []string{retained, other, dbTemp} {
			data, err := os.ReadFile(path)
			if err != nil || string(data) != "keep" {
				t.Fatalf("unrelated secret %s changed: %v", path, err)
			}
		}
	}
	if err := stageComposeWorkerSecret(worker, "password", "invalid", os.Getegid()); err == nil {
		t.Fatal("invalid backend accepted")
	}
	if _, err := os.Lstat(derived); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid backend published a worker secret: %v", err)
	}
}

func TestStageComposeWorkerSecretRejectsUnexpectedTemporary(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "unrelated")
	if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	published := filepath.Join(dir, "houfeng_record_deletion_worker_password")
	if err := os.WriteFile(published, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, ".secret-unexpected")); err != nil {
		t.Fatal(err)
	}
	if err := stageComposeWorkerSecret(dir, "password", "s3", os.Getegid()); err == nil {
		t.Fatal("S3 staging accepted a non-regular temporary secret")
	}
	for _, path := range []string{target, published} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "keep" {
			t.Fatalf("file %s changed during rejected staging: %v", path, err)
		}
	}
}

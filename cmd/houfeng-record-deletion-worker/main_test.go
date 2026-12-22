package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestS3WorkerRequiresBoundConfiguration(t *testing.T) {
	t.Setenv("HOUFENG_ATTACHMENT_BLOB_BACKEND", "s3")
	t.Setenv("HOUFENG_BACKUP_FENCE_REQUIRED", "true")
	t.Setenv("HOUFENG_RECORD_DELETION_WORKER_WIRED", "")
	if err := run(context.Background()); !errors.Is(err, errUnavailable) {
		t.Fatalf("unwired S3 worker: %v", err)
	}
}

func TestWorkerRequiresBackupFence(t *testing.T) {
	for _, backend := range []string{"local", "s3"} {
		t.Run(backend, func(t *testing.T) {
			t.Setenv("HOUFENG_ATTACHMENT_BLOB_BACKEND", backend)
			t.Setenv("HOUFENG_RECORD_DELETION_WORKER_WIRED", "true")
			t.Setenv("HOUFENG_BACKUP_FENCE_REQUIRED", "")
			if err := run(context.Background()); !errors.Is(err, errUnavailable) {
				t.Fatalf("worker without fence: %v", err)
			}
		})
	}
}

func TestInitialMembershipWait(t *testing.T) {
	t.Run("cancel expired lease", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := waitForInitialMembership(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel wait: %v", err)
		}
	})
	t.Run("deadline", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
		defer cancel()
		err := waitForInitialMembership(ctx)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expired wait deadline: %v", err)
		}
	})
}

func TestWorkerComparisonWaitStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	service := &workerService{}
	if err := service.waitForComparison(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("comparison wait cancellation: %v", err)
	}
}

func TestLocalSecretMountMustBeEmpty(t *testing.T) {
	root := t.TempDir()
	if err := requireEmptyLocalSecretMount(root); err != nil {
		t.Fatalf("empty mount: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "secret"), []byte("must not be read"), 0000); err != nil {
		t.Fatal(err)
	}
	if err := requireEmptyLocalSecretMount(root); !errors.Is(err, errUnavailable) {
		t.Fatalf("nonempty mount: %v", err)
	}
	if err := requireEmptyLocalSecretMount(filepath.Join(root, "missing")); !errors.Is(err, errUnavailable) {
		t.Fatalf("missing mount: %v", err)
	}
}

func TestWorkerS3Configuration(t *testing.T) {
	root := t.TempDir()
	access := filepath.Join(root, "access")
	secret := filepath.Join(root, "secret")
	if err := os.WriteFile(access, []byte("access-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("secret-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOUFENG_ATTACHMENT_S3_ENDPOINT", "minio.example:9000")
	t.Setenv("HOUFENG_ATTACHMENT_S3_BUCKET", "houfeng-attachments")
	t.Setenv("HOUFENG_ATTACHMENT_S3_SECURE", "true")
	t.Setenv("HOUFENG_ATTACHMENT_S3_ACCESS_KEY", "")
	t.Setenv("HOUFENG_ATTACHMENT_S3_SECRET_KEY", "")
	t.Setenv("HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE", access)
	t.Setenv("HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE", secret)
	if _, err := newWorkerS3BlobStore(root); err != nil {
		t.Fatalf("valid S3 configuration: %v", err)
	}
	for _, tc := range []struct{ name, key, value string }{
		{"plaintext access", "HOUFENG_ATTACHMENT_S3_ACCESS_KEY", "private-value"},
		{"plaintext secret", "HOUFENG_ATTACHMENT_S3_SECRET_KEY", "private-value"},
		{"outside root", "HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE", filepath.Join(filepath.Dir(root), "outside")},
		{"relative path", "HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE", "access"},
		{"noncanonical path", "HOUFENG_ATTACHMENT_S3_ACCESS_KEY_FILE", root + "/sub/../access"},
		{"missing file", "HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE", filepath.Join(root, "missing")},
		{"invalid endpoint", "HOUFENG_ATTACHMENT_S3_ENDPOINT", "https://example.org"},
		{"invalid bucket", "HOUFENG_ATTACHMENT_S3_BUCKET", "bad bucket"},
		{"invalid TLS", "HOUFENG_ATTACHMENT_S3_SECURE", "maybe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			_, err := newWorkerS3BlobStore(root)
			if !errors.Is(err, errUnavailable) || strings.Contains(err.Error(), "private-value") {
				t.Fatalf("configuration accepted or disclosed secret: %v", err)
			}
		})
	}
	t.Run("blank secret", func(t *testing.T) {
		blank := filepath.Join(root, "blank")
		if err := os.WriteFile(blank, []byte(" \n"), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE", blank)
		if _, err := newWorkerS3BlobStore(root); !errors.Is(err, errUnavailable) {
			t.Fatalf("blank secret: %v", err)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		link := filepath.Join(root, "link")
		if err := os.Symlink(secret, link); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOUFENG_ATTACHMENT_S3_SECRET_KEY_FILE", link)
		if _, err := newWorkerS3BlobStore(root); !errors.Is(err, errUnavailable) {
			t.Fatalf("symlink secret: %v", err)
		}
	})
}

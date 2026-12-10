package main

import (
	"context"
	"errors"
	"testing"
)

func TestS3WaitsForShutdownWithoutWorkerDependencies(t *testing.T) {
	t.Setenv("HOUFENG_ATTACHMENT_BLOB_BACKEND", "s3")
	t.Setenv("HOUFENG_BACKUP_FENCE_REQUIRED", "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := run(ctx); err != nil {
		t.Fatalf("disabled S3 worker: %v", err)
	}
}

func TestLocalRequiresBackupFence(t *testing.T) {
	t.Setenv("HOUFENG_ATTACHMENT_BLOB_BACKEND", "local")
	t.Setenv("HOUFENG_BACKUP_FENCE_REQUIRED", "")
	if err := run(context.Background()); !errors.Is(err, errUnavailable) {
		t.Fatalf("local worker without fence: %v", err)
	}
}

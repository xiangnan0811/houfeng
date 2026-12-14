package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"testing"
)

// This helper is present only in the test executable; the production command
// always uses its fixed database identity and has no startup override.
func TestProductionWorkerHelper(t *testing.T) {
	if os.Getenv("HOUFENG_TEST_PRODUCTION_WORKER") != "1" {
		return
	}
	var input struct{ Role, Host, Database string }
	if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil || input.Role == "" || input.Host == "" || input.Database == "" {
		t.Fatal("invalid isolated worker input")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := runWorker(ctx, workerDatabase{role: input.Role, host: input.Host, name: input.Database}); err != nil && !errors.Is(err, context.Canceled) {
		if errors.Is(err, errS3BucketUnavailable) {
			fmt.Println("WORKER_S3_BUCKET_CHECK_FAILED")
		}
		t.Fatal("worker unavailable")
	}
}

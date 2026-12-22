package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/deletionworker"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/store"
)

// The store integration fixture exercises worker admission with its restricted
// login; the database URL is supplied only on stdin.
func TestInitialMembershipPostgresHelper(t *testing.T) {
	if os.Getenv("HOUFENG_TEST_WORKER_MEMBERSHIP") != "1" {
		return
	}
	var input struct{ DatabaseURL, Deployment, Digest string }
	if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil {
		t.Fatal("invalid observation input")
	}
	config, err := pgxpool.ParseConfig(input.DatabaseURL)
	if err != nil {
		t.Fatal("invalid database configuration")
	}
	digest, err := hex.DecodeString(input.Digest)
	if err != nil || len(digest) != 32 {
		t.Fatal("invalid launch digest")
	}
	config.ConnConfig.RuntimeParams["houfeng.birth_launch_digest"] = input.Digest
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal("database unavailable")
	}
	defer pool.Close()
	service := &workerService{
		pool:     pool,
		database: workerDatabase{role: config.ConnConfig.User, name: config.ConnConfig.Database},
		binding:  deletionworker.Binding{DeploymentID: input.Deployment},
	}
	copy(service.binding.LaunchSHA256[:], digest)
	service.gate, err = store.NewDeploymentMembershipAdmissionGate(store.DeploymentMembershipIdentity{
		InstanceID: "compose-processor", DeploymentID: recordplatform.DeploymentID(input.Deployment),
		ProjectID: recordplatform.ProjectIDDefault, InstanceKind: "worker", Capability: "records.runtime",
	})
	if err != nil {
		t.Fatal("invalid deployment")
	}
	t.Setenv(attachments.ManagedLocalBootEnv, "true")
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal("begin admission")
	}
	defer tx.Rollback(ctx)
	err = service.admitWorkerMembership(ctx, tx, true, input.Digest)
	if errors.Is(err, errInitialMembershipExpired) {
		fmt.Println("STARTUP_LEASE_EXPIRED")
	} else if err != nil {
		fmt.Println("STARTUP_REJECTED")
	} else {
		fmt.Println("STARTUP_ADMITTED")
	}
}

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

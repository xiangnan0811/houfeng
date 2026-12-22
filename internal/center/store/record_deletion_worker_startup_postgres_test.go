package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/recordbirth"
)

// The subprocess runs actual worker admission with its direct restricted login
// against a real migrated database and registered launch bindings.
func TestPostgresIntegrationDeletionWorkerInitialMembership(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	var deployment string
	var epoch, fence int64
	var activation []byte
	if err := fixture.db.QueryRow(ctx, `select deployment_id,active_domain_identity_epoch,minimum_fence_contract_version,activation_bundle_digest from public.deployment_contract_state where project_id='default'`).Scan(&deployment, &epoch, &fence, &activation); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.Exec(ctx, `insert into public.deployment_membership
		(instance_id,deployment_id,project_id,instance_kind,capability,deployment_epoch,fence_contract_version,load_balancer_admitted,queue_admitted,created_at,heartbeat_expires_at)
		values ('compose-processor',$1,'default','worker','records.runtime',$2,$3,false,true,clock_timestamp()-interval '1 hour',clock_timestamp()-interval '1 second')`, deployment, epoch, fence); err != nil {
		t.Fatal(err)
	}
	launch := recordbirth.LaunchBinding{ProtocolVersion: 1, ProcessKind: "center", DeploymentID: deployment, BinaryDigest: sha256.Sum256([]byte("startup fixture center"))}
	copy(launch.ActivationBundleDigest[:], activation)
	centerBinding, err := recordbirth.EncodeLaunchBinding(launch)
	if err != nil {
		t.Fatal(err)
	}
	launch.ProcessKind = "content-processor"
	launch.BinaryDigest = sha256.Sum256([]byte("startup fixture processor"))
	processorBinding, err := recordbirth.EncodeLaunchBinding(launch)
	if err != nil {
		t.Fatal(err)
	}
	owner := fixture.openDirectRolePool(t, ctx, fixture.migrator, "worker-startup-launch-owner", 1)
	var revision int64
	if err := owner.QueryRow(ctx, `select record_platform_internal.record_birth_launch_stage($1::bytea,$2::bytea,$3::name,$4::name,0::bigint)`, centerBinding, processorBinding, fixture.runtime, fixture.deletionWorker).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `select record_platform_internal.record_birth_launch_open($1::bigint)`, revision); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "worker.test")
	build := exec.CommandContext(ctx, "go", "test", "-c", "-o", binary, "./cmd/houfeng-record-deletion-worker")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build worker test helper: %v\n%s", err, output)
	}
	config := fixture.directRoleConfig(t, fixture.deletionWorker, "worker-startup-observation")
	databaseURL := contentProcessorCrashDatabaseURL(config)
	digest := sha256.Sum256(centerBinding)
	probe := func(deploymentID, launchDigest, wantAdmission string) {
		t.Helper()
		input, err := json.Marshal(struct{ DatabaseURL, Deployment, Digest string }{databaseURL, deploymentID, launchDigest})
		if err != nil {
			t.Fatal(err)
		}
		command := exec.CommandContext(ctx, binary, "-test.run=^TestInitialMembershipPostgresHelper$", "-test.v")
		command.Env = append(os.Environ(), "HOUFENG_TEST_WORKER_MEMBERSHIP=1")
		command.Stdin = bytes.NewReader(input)
		output, err := command.CombinedOutput()
		if err != nil || !strings.Contains(string(output), wantAdmission) {
			t.Fatalf("admission wanted %s: error=%v output=%s", wantAdmission, err, output)
		}
	}
	correctDigest := hex.EncodeToString(digest[:])
	probe(deployment, correctDigest, "STARTUP_LEASE_EXPIRED")
	if _, err := fixture.db.Exec(ctx, `update public.deployment_membership set heartbeat_expires_at=clock_timestamp()+interval '1 hour' where instance_id='compose-processor'`); err != nil {
		t.Fatal(err)
	}
	probe(deployment, correctDigest, "STARTUP_ADMITTED")
	probe(deployment, strings.Repeat("0", 64), "STARTUP_REJECTED")
	probe("dp-"+strings.Repeat("0", 64), correctDigest, "STARTUP_REJECTED")
	if _, err := fixture.db.Exec(ctx, `update public.deployment_membership set queue_admitted=false where instance_id='compose-processor'`); err != nil {
		t.Fatal(err)
	}
	probe(deployment, correctDigest, "STARTUP_REJECTED")
	if _, err := fixture.db.Exec(ctx, `update public.deployment_membership set queue_admitted=true where instance_id='compose-processor'`); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.Exec(ctx, `revoke select on public.deployment_membership from `+pgx.Identifier{fixture.deletionWorker}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	probe(deployment, correctDigest, "STARTUP_REJECTED")
	if _, err := fixture.db.Exec(ctx, `grant select on public.deployment_membership to `+pgx.Identifier{fixture.deletionWorker}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.db.Exec(ctx, `delete from public.deployment_membership where instance_id='compose-processor'`); err != nil {
		t.Fatal(err)
	}
	probe(deployment, correctDigest, "STARTUP_REJECTED")
}

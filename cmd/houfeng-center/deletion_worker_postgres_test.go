//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"houfeng/internal/center/activity"
	"houfeng/internal/center/config"
	"houfeng/internal/center/deletionworker"
	"houfeng/internal/center/evidence"
	"houfeng/internal/center/portability"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/recordreadiness"
	"houfeng/internal/center/recordsearch"
	"houfeng/internal/center/store"
	"houfeng/internal/center/store/migrate"
)

// TestClientCapabilityProbeHelper is invoked only as a child in the isolated
// integration fixture. Connection details are passed on stdin, never logged.
func TestClientCapabilityProbeHelper(t *testing.T) {
	if os.Getenv("HOUFENG_CLIENT_CAPABILITY_PROBE") != "1" {
		t.Skip("isolated capability probe")
	}
	if os.Geteuid() != 10001 || os.Getegid() != 10001 {
		t.Fatal("capability probe identity")
	}
	var input struct {
		RuntimeURL string
		WorkerURL  string
		Binding    deletionworker.Binding
		Phase      string
		Contract   string
	}
	decoder := json.NewDecoder(os.Stdin)
	if err := decoder.Decode(&input); err != nil {
		t.Fatal("capability probe input")
	}
	switch input.Phase {
	case "missing_wiring", "wired_worker_offline", "live_worker_ready", "real_worker_ready", "strict_comparison_blocks_continuation_only", "v2_effects_and_replay":
	default:
		t.Fatal("capability probe phase")
	}
	timeout := 90 * time.Second
	if input.Phase == "real_worker_ready" {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	open := func(dsn string) *pgxpool.Pool {
		bound, err := recordbirth.WithRuntimeLaunch(dsn, input.Binding.LaunchSHA256)
		if err != nil {
			t.Fatal("capability probe launch binding")
		}
		pool, err := pgxpool.New(ctx, bound)
		if err != nil {
			t.Fatal("capability probe pool")
		}
		t.Cleanup(pool.Close)
		return pool
	}
	runtime := open(input.RuntimeURL)
	worker := open(input.WorkerURL)
	var admitRuntime, admitWorkerACL func(context.Context, *pgxpool.Pool) error
	switch input.Contract {
	case "c85":
		admitRuntime = migrate.AdmitOrdinaryComposeC85Runtime
		admitWorkerACL = migrate.AdmitOrdinaryComposeC85DeletionWorker
	case "c87":
		admitRuntime = migrate.AdmitOrdinaryComposeC87Runtime
		admitWorkerACL = migrate.AdmitOrdinaryComposeC87DeletionWorker
	case "c88":
		admitRuntime = migrate.AdmitOrdinaryComposeC88Runtime
		admitWorkerACL = migrate.AdmitOrdinaryComposeC88DeletionWorker
	case "c89":
		admitRuntime = migrate.AdmitOrdinaryComposeC89Runtime
		admitWorkerACL = migrate.AdmitOrdinaryComposeC89DeletionWorker
	case "c90":
		admitRuntime = migrate.AdmitOrdinaryComposeC90Runtime
		admitWorkerACL = migrate.AdmitOrdinaryComposeC90DeletionWorker
	case "c91":
		admitRuntime = migrate.AdmitOrdinaryComposeC91Runtime
		admitWorkerACL = migrate.AdmitOrdinaryComposeC91DeletionWorker
	case "c92":
		admitRuntime = migrate.AdmitOrdinaryComposeC92Runtime
		admitWorkerACL = migrate.AdmitOrdinaryComposeC92DeletionWorker
	default:
		t.Fatal("capability probe contract")
	}
	if err := admitRuntime(ctx, runtime); err != nil {
		t.Fatal("capability probe runtime admission")
	}
	// Exercise the actual production default against each immutable catalog.
	// It must admit the current C92 catalog and reject older generations.
	defaultAdmission := (bootstrapDeps{}).withDefaults().admitOrdinaryC92
	defaultErr := defaultAdmission(ctx, pgxPostgresDB{pool: runtime})
	if input.Contract == "c92" && defaultErr != nil {
		t.Fatal("production C92 runtime admission failed")
	}
	if input.Contract != "c92" && defaultErr == nil {
		t.Fatalf("production C92 runtime admission accepted %s catalog", input.Contract)
	}
	if err := admitWorkerACL(ctx, worker); err != nil {
		t.Fatal("capability probe worker admission")
	}
	cfg := config.CenterConfig{RecordInstanceID: "compose-center", RecordDeploymentID: input.Binding.DeploymentID, RecordInstanceKind: "api", RecordInstanceCapability: "records.runtime"}
	centerGate, err := newProductionRecordPlatformAdmissionGate(cfg)
	if err != nil || centerGate == nil {
		t.Fatal("capability probe center gate")
	}
	workerGate, err := store.NewDeploymentMembershipAdmissionGate(store.DeploymentMembershipIdentity{
		InstanceID: "compose-processor", DeploymentID: recordplatform.DeploymentID(input.Binding.DeploymentID),
		ProjectID: recordplatform.ProjectIDDefault, InstanceKind: "worker", Capability: "records.runtime",
	})
	if err != nil {
		t.Fatal("capability probe worker gate")
	}
	admitWorker := func(ctx context.Context) error {
		tx, err := worker.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx)
		if err := workerGate.Admit(ctx, tx); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if err := admitWorker(ctx); err != nil {
		t.Fatal("capability probe worker membership")
	}
	witness, _, err := newProductionWitnessedRecordSubjectTombstoneSource(cfg, runtime, nil)
	if err != nil {
		t.Fatal("capability probe witness")
	}
	deletions := store.NewPostgresRecordDeletionRepository(runtime, centerGate)
	attachments := store.NewPostgresAttachmentRepository(runtime)
	activityDeletion, err := activity.NewDeletionAdapter(deletions)
	if err != nil {
		t.Fatal("capability probe activity adapter")
	}
	portabilityDeletion, err := portability.NewDeletionAdapter(deletions)
	if err != nil {
		t.Fatal("capability probe portability adapter")
	}
	evidenceRepository := store.NewPostgresEvidenceRepository(runtime, centerGate, nil)
	evidenceDeletion, err := evidence.NewDeletionAdapter(evidenceRepository)
	if err != nil {
		t.Fatal("capability probe evidence adapter")
	}
	composition := &productionEvidenceComposition{repository: evidenceRepository, deletion: evidenceDeletion}
	var binding *deletionworker.Binding
	if input.Phase != "missing_wiring" {
		binding = &input.Binding
	}
	var finishServers func()
	if input.Phase == "live_worker_ready" || input.Phase == "real_worker_ready" || input.Phase == "strict_comparison_blocks_continuation_only" || input.Phase == "v2_effects_and_replay" {
		for _, dir := range []string{deletionworker.CenterDir, deletionworker.WorkerDir} {
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal("capability probe socket directory")
			}
		}
		workerRepository := store.NewPostgresRecordDeletionRepository(worker, workerGate)
		markdown, err := recorddeletion.NewMarkdownClientAdapter(workerRepository)
		if err != nil {
			t.Fatal("capability probe markdown adapter")
		}
		probe := func(probe deletionworker.Probe) deletionworker.Probe {
			return func(ctx context.Context) (recorddeletion.AdapterHealthSnapshot, error) {
				if err := admitWorker(ctx); err != nil {
					return recorddeletion.AdapterHealthSnapshot{}, err
				}
				return probe(ctx)
			}
		}
		serverCtx, stopServers := context.WithCancel(ctx)
		serverCount := 1
		if input.Phase != "real_worker_ready" {
			serverCount++
		}
		done := make(chan error, serverCount)
		go func() {
			done <- deletionworker.ServeComparison(serverCtx, input.Binding, evidenceRepository.RecordComparisonContinuationHealth)
		}()
		if input.Phase != "real_worker_ready" {
			go func() {
				done <- deletionworker.ServeWorker(serverCtx, input.Binding, probe(markdown.HealthSnapshot), probe(func(ctx context.Context) (recorddeletion.AdapterHealthSnapshot, error) {
					return deletionworker.ReadComparison(ctx, input.Binding)
				}))
			}()
		}
		var finishOnce sync.Once
		finishServers = func() {
			finishOnce.Do(func() {
				stopServers()
				for range serverCount {
					select {
					case err := <-done:
						if err != nil {
							t.Error("capability probe server shutdown")
						}
					case <-time.After(5 * time.Second):
						t.Error("capability probe server cleanup timeout")
						return
					}
				}
			})
		}
		t.Cleanup(finishServers)
		startup, stopStartup := context.WithTimeout(ctx, 10*time.Second)
		defer stopStartup()
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		if input.Phase == "real_worker_ready" {
			for {
				info, err := os.Lstat(filepath.Join(deletionworker.CenterDir, "health.sock"))
				if err == nil && info.Mode()&os.ModeSocket != 0 && info.Mode().Perm() == 0600 {
					break
				}
				select {
				case <-startup.Done():
					t.Fatal("capability probe comparison startup timeout")
				case <-ticker.C:
				}
			}
			fmt.Println("CLIENT_COMPARISON_READY")
		}
		for {
			ready := true
			for _, path := range []string{filepath.Join(deletionworker.CenterDir, "health.sock"), filepath.Join(deletionworker.WorkerDir, "status.sock")} {
				info, err := os.Lstat(path)
				if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0600 {
					ready = false
				}
			}
			if ready {
				break
			}
			select {
			case <-done:
				// Restore a completion for cleanup without exposing the server error.
				done <- errors.New("server stopped")
				t.Fatal("capability probe server startup")
			case <-startup.Done():
				t.Fatal("capability probe server startup timeout")
			case <-ticker.C:
			}
		}
		for _, name := range []recorddeletion.AdapterName{recorddeletion.AdapterNameRecordMarkdownClient, recorddeletion.AdapterNameRecordComparison} {
			for {
				health, err := deletionworker.ReadWorker(startup, input.Binding, name)
				if err == nil && health.Validate() == nil && health.Healthy() {
					break
				}
				select {
				case <-startup.Done():
					t.Fatal("capability probe worker health")
				case <-ticker.C:
				}
			}
		}
	}
	if input.Phase == "strict_comparison_blocks_continuation_only" {
		if _, err := evidenceRepository.RecordComparisonHealth(ctx); !errors.Is(err, evidence.ErrComparisonDependencyIndexIncomplete) {
			t.Fatal("capability probe strict comparison")
		}
	}
	var search *recordsearch.RebuildWorker
	checkMatrix := input.Contract == "c88" || input.Contract == "c89" || input.Contract == "c90" || input.Contract == "c91" || input.Contract == "c92"
	if checkMatrix {
		search, err = recordsearch.NewRebuildWorker(store.NewPostgresRecordSearchRebuildStore(runtime, centerGate), recordsearch.RebuildWorkerOptions{
			OwnerID: "rso_readiness_test", OwnerLeaseDuration: recordsearch.DefaultRebuildLeaseDuration,
			BatchSize: recordsearch.DefaultRebuildBatchSize, PollInterval: recordsearch.DefaultRebuildPollInterval,
		})
		if err != nil {
			t.Fatal("capability probe search assembly")
		}
	}
	registry, err := newProductionRecordReadinessRegistry(deletions, attachments, composition, activityDeletion, portabilityDeletion, search, centerGate, witness, runtime, binding)
	if err != nil {
		t.Fatal("capability probe registry")
	}
	matrix, err := registry.Evaluate(ctx)
	if err != nil || matrix.PermanentDelete() != recordreadiness.PermanentDeleteDisabled {
		t.Fatal("capability probe matrix")
	}
	markdownReason, comparisonReason := recordreadiness.CapabilityReasonPresent, recordreadiness.CapabilityReasonPresent
	switch input.Phase {
	case "missing_wiring":
		markdownReason, comparisonReason = recordreadiness.CapabilityReasonMissing, recordreadiness.CapabilityReasonMissing
	case "wired_worker_offline":
		markdownReason, comparisonReason = recordreadiness.CapabilityReasonUnhealthy, recordreadiness.CapabilityReasonUnhealthy
	case "strict_comparison_blocks_continuation_only":
		comparisonReason = recordreadiness.CapabilityReasonUnhealthy
	}
	want := map[recordreadiness.CapabilityKind]recordreadiness.CapabilityReason{
		recordreadiness.CapabilityDeletionRecordMarkdownClient: markdownReason,
		recordreadiness.CapabilityDeletionRecordComparison:     comparisonReason,
	}
	for _, row := range matrix.Rows() {
		if reason, ok := want[row.Kind()]; ok {
			if row.Reason() != reason || row.Healthy() != (reason == recordreadiness.CapabilityReasonPresent) {
				t.Fatal("capability probe readiness row")
			}
			delete(want, row.Kind())
		}
	}
	if len(want) != 0 {
		t.Fatal("capability probe missing readiness row")
	}
	if checkMatrix {
		assertC88CapabilityMatrix(t, input.Phase, matrix, markdownReason, comparisonReason)
	}
	if input.Phase == "real_worker_ready" && !t.Failed() {
		fmt.Printf("CLIENT_CAPABILITY_OK=%s\n", input.Phase)
		var command string
		if err := decoder.Decode(&command); err != nil || command != "stop" {
			t.Fatal("capability probe control")
		}
	}
	if finishServers != nil {
		finishServers()
	}
	if input.Phase != "real_worker_ready" && !t.Failed() {
		fmt.Printf("CLIENT_CAPABILITY_OK=%s\n", input.Phase)
	}
}

// assertC88CapabilityMatrix checks the production assembly in its closed order.
func assertC88CapabilityMatrix(t *testing.T, phase string, matrix recordreadiness.StatusMatrix, markdown, comparison recordreadiness.CapabilityReason) {
	t.Helper()
	type expectedRow struct {
		kind   recordreadiness.CapabilityKind
		family string
		reason recordreadiness.CapabilityReason
	}
	present, missing := recordreadiness.CapabilityReasonPresent, recordreadiness.CapabilityReasonMissing
	want := []expectedRow{
		{recordreadiness.CapabilityDeletionRecordCore, "deletion", present},
		{recordreadiness.CapabilityDeletionRecordAttachments, "deletion", present},
		{recordreadiness.CapabilityDeletionRecordEvidence, "deletion", present},
		{recordreadiness.CapabilityDeletionRecordMarkdownClient, "deletion", markdown},
		{recordreadiness.CapabilityDeletionRecordSearch, "deletion", present},
		{recordreadiness.CapabilityDeletionRecordActivityProjection, "deletion", present},
		{recordreadiness.CapabilityDeletionRecordComparison, "deletion", comparison},
		{recordreadiness.CapabilityDeletionRecordCollaboration, "deletion", present},
		{recordreadiness.CapabilityDeletionRecordPortability, "deletion", present},
		{recordreadiness.CapabilityRecoveryRecordCore, "recovery", missing},
		{recordreadiness.CapabilityRecoveryRecordAttachments, "recovery", present},
		{recordreadiness.CapabilityRecoveryRecordEvidence, "recovery", missing},
		{recordreadiness.CapabilityRecoveryRecordSearch, "recovery", present},
		{recordreadiness.CapabilityRecoveryRecordActivityProjection, "recovery", present},
		{recordreadiness.CapabilityRecoveryRecordCollaboration, "recovery", missing},
		{recordreadiness.CapabilityRecoveryRecordPortability, "recovery", missing},
		{recordreadiness.CapabilityAuthorityMembership, "authority", present},
		{recordreadiness.CapabilityAuthorityWitness, "authority", present},
		{recordreadiness.CapabilityBackupOrchestration, "backup", missing},
		{recordreadiness.CapabilityRestoreReplay, "restore", missing},
	}
	encoded, err := matrix.Encode()
	if err != nil || recordreadiness.ScanContentSafe(encoded) != nil {
		t.Fatal("capability probe matrix encoding")
	}
	rows := matrix.Rows()
	if len(rows) != len(want) || matrix.PermanentDelete() != recordreadiness.PermanentDeleteDisabled {
		t.Fatal("capability probe matrix shape")
	}
	counts := map[recordreadiness.CapabilityReason]int{}
	for i, expected := range want {
		row := rows[i]
		version := recordreadiness.CapabilityContractVersionV1
		if expected.reason == missing {
			version = 0
		}
		if row.Kind() != expected.kind || row.Family() != expected.family || row.Reason() != expected.reason || row.Healthy() != (expected.reason == present) || row.Version() != version {
			t.Fatalf("capability probe matrix row %d mismatch", i)
		}
		counts[row.Reason()]++
	}
	fmt.Printf("CLIENT_CAPABILITY_MATRIX=%s present=%d missing=%d unhealthy=%d\n", phase, counts[present], counts[missing], counts[recordreadiness.CapabilityReasonUnhealthy])
}

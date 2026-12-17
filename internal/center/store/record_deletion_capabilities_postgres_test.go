package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/activity"
	"houfeng/internal/center/attachments"
	"houfeng/internal/center/evidence"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordcollaboration"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/recordsearch"
)

// capabilityComparisonProbe observes the real comparison adapter only after its
// purge receipt has been verified, before the remaining adapters run.
type capabilityComparisonProbe struct {
	*recorddeletion.ComparisonAdapter
	afterVerify func(context.Context)
}

func (probe *capabilityComparisonProbe) VerifyDeletion(ctx context.Context, target recorddeletion.PurgeTarget, receipt recorddeletion.AdapterPurgeReceipt) error {
	if err := probe.ComparisonAdapter.VerifyDeletion(ctx, target, receipt); err != nil {
		return err
	}
	probe.afterVerify(ctx)
	return nil
}

// PrepareComparisonIssuerRefusalForTest captures a valid C88 preview before
// isolated evidence damage, then checks both issuer entrypoints and all durable
// deletion state while that damage remains present.
func PrepareComparisonIssuerRefusalForTest(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, actor recordauth.ActorScope, recordID string) func(*testing.T) {
	t.Helper()
	if !f.c88 {
		t.Fatal("comparison issuer refusal requires the signed C88 fixture")
	}
	birth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(f.Data.Runtime, f.Data.Gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := NewPostgresRecordDeletionIssuer(NewPostgresRecordDeletionRepository(f.Data.Runtime, f.Data.Gate),
		recordsPostgresActiveDeletionDeployment(t, ctx, f.Data.platform), birth,
		recorddeletion.UnavailableDeletionBackupInventorySource{},
		recorddeletion.ServiceOptions{OwnerID: "c88_comparison_refusal", OwnerLeaseDuration: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: recordID})
	if err != nil {
		t.Fatalf("healthy C88 issuer preview: %v", err)
	}
	token, err := recordplatform.ParseDeletionRequestTokenTransportV1(preview.Token.Transport())
	if err != nil {
		t.Fatal(err)
	}
	request := recorddeletion.ExecuteRequest{Actor: actor, RecordID: recordID, ReservationID: preview.ReservationID, Token: token, ReasonCode: recorddeletion.DeletionReasonUserConfirmed}
	before := issuerDeletionSnapshot(t, ctx, f.Data.platform, recordID, preview.ReservationID)
	return func(t *testing.T) {
		t.Helper()
		if _, err := issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: recordID}); !errors.Is(err, evidence.ErrComparisonDependencyIndexIncomplete) {
			t.Errorf("damaged comparison issuer preview = %v, want incomplete index", err)
		}
		if _, err := issuer.Execute(ctx, request); !errors.Is(err, evidence.ErrComparisonDependencyIndexIncomplete) {
			t.Errorf("damaged comparison issuer execute = %v, want incomplete index", err)
		}
		if after := issuerDeletionSnapshot(t, ctx, f.Data.platform, recordID, preview.ReservationID); after != before {
			t.Error("damaged comparison issuer changed deletion state")
		}
	}
}

// ExerciseClientCapabilities drives the real issuer and restricted worker over
// the canonical Comparison and client inventory prepared by the external test.
func ExerciseClientCapabilities(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, actor recordauth.ActorScope, recordID, neighborID, ownedSnapshotID string, portability func(*PostgresRecordDeletionRepository) (recorddeletion.Adapter, error), recovery bool) {
	t.Helper()
	if ctx == nil || ctx.Err() != nil {
		t.Fatal("capability exercise requires a live context")
	}
	checkEffects := seedClientInventory(t, ctx, f, actor, recordID, neighborID, ownedSnapshotID)
	if checkEffects == nil {
		t.Fatal("client inventory did not provide an effects assertion")
	}
	var observeRecovery func(*testing.T, bool)
	if f.c88 && recovery {
		observeRecovery = seedC88RecoveryEffects(t, ctx, f, actor, recordID, neighborID)
	}
	if recovery {
		before := capabilityReplaySnapshot(t, ctx, f.Data.platform, recordID, "", "")
		completed := false
		passed := t.Run("restored_populated_source", func(t *testing.T) {
			f.restoreClientDatabase(t, ctx, func() {
				if after := capabilityReplaySnapshot(t, ctx, f.Data.platform, recordID, "", ""); after != before {
					t.Fatal("populated source changed during restore")
				}
			})
			if observeRecovery != nil {
				observeRecovery(t, false)
			}
			completed = true
		})
		if !passed || !completed {
			t.Fatal("populated source restore did not complete")
		}
	}
	for _, phase := range []string{"missing_wiring", "wired_worker_offline", "live_worker_ready"} {
		completed := false
		passed := t.Run(phase, func(t *testing.T) {
			f.CheckReadiness(t, ctx, phase)
			completed = true
		})
		if !passed || !completed {
			t.Fatalf("readiness phase %s did not complete", phase)
		}
	}

	fixture := f.Data.platform
	readiness := &guardedIssuerTestReadiness{identity: [32]byte{1}}
	newIssuer := func(t *testing.T) *PostgresRecordDeletionIssuer {
		t.Helper()
		birth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(f.Data.Runtime, f.Data.Gate, nil), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		repository := NewPostgresRecordDeletionRepository(f.Data.Runtime, f.Data.Gate)
		deployment := recordsPostgresActiveDeletionDeployment(t, ctx, f.Data.platform)
		options := recorddeletion.ServiceOptions{OwnerID: "capability_issuer", OwnerLeaseDuration: time.Second}
		var issuer *PostgresRecordDeletionIssuer
		if f.c88 {
			issuer, err = NewGuardedRecordDeletionIssuer(repository, deployment, birth, recorddeletion.UnavailableDeletionBackupInventorySource{}, options, readiness)
		} else {
			issuer, err = NewPostgresRecordDeletionIssuer(repository, deployment, birth, recorddeletion.UnavailableDeletionBackupInventorySource{}, options)
		}
		if err != nil {
			t.Fatal(err)
		}
		return issuer
	}
	issuer := newIssuer(t)
	preview, err := issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: recordID})
	if err != nil || preview.Summary.Validate() != nil || preview.Summary.BackupInventory.Availability != recorddeletion.BackupInventoryUnavailable || !reflect.DeepEqual(preview.Summary.OnlinePurgeScopes, recorddeletion.RequiredAdapterNames()) || len(recorddeletion.RequiredAdapterNames()) != 9 {
		t.Fatalf("issuer preview invalid: %v", err)
	}
	var comparisonCount, offlineCount int
	for _, copy := range preview.Summary.SurvivingCopies {
		switch {
		case copy.Scope == recorddeletion.AdapterNameRecordComparison && copy.Kind == recorddeletion.SurvivingCopyKindOtherRecord:
			comparisonCount++
			if copy.CountStatus != recorddeletion.SurvivingCopyCountKnown || copy.CopyCount == nil || *copy.CopyCount != 5 {
				t.Fatal("comparison preview did not disclose five retained snapshots")
			}
		case copy.Scope == recorddeletion.AdapterNameRecordMarkdownClient && copy.Kind == recorddeletion.SurvivingCopyKindOfflineBrowserBuffer:
			offlineCount++
			if copy.CountStatus != recorddeletion.SurvivingCopyCountUnknown || copy.CopyCount != nil {
				t.Fatal("offline browser buffer count was not unknown")
			}
		}
	}
	if comparisonCount != 1 || offlineCount != 1 {
		t.Fatal("preview is missing a required surviving-copy disclosure")
	}
	var snapshotIDs []string
	if err := f.Data.platform.db.QueryRow(ctx, `select coalesce(array_agg(s.snapshot_id order by s.snapshot_id collate "C"),'{}'::text[])
		from public.evidence_snapshots s join public.records owner on owner.record_id=s.record_id
		where owner.project_id=$1 and owner.record_id<>$2 and s.kind=$3 and exists
		(select 1 from public.comparison_result_dependencies d where d.result_snapshot_id=s.snapshot_id and d.project_id=owner.project_id and d.source_record_id=$2)`,
		string(recordauth.ProjectIDDefault), recordID, string(evidence.ComparisonResultV1Key().Kind)).Scan(&snapshotIDs); err != nil {
		t.Fatal(err)
	}
	if len(snapshotIDs) != 5 {
		t.Fatal("fixture does not contain five distinct retained comparison snapshots")
	}
	disclosure, err := json.Marshal(preview.Summary)
	if err != nil {
		t.Fatal(err)
	}
	var fixtureIdentities []string
	if err := f.Data.platform.db.QueryRow(ctx, `select coalesce(array_agg(identity),'{}'::text[]) from (
		select record_id as identity from public.records
		union select revision_id from public.record_revisions
		union select snapshot_id from public.evidence_snapshots
		union select source_record_id from public.comparison_result_dependencies
		union select source_revision_id from public.comparison_result_dependencies where source_revision_id is not null
		union select source_snapshot_id from public.comparison_result_dependencies where source_snapshot_id is not null
	) ids where identity<>''`).Scan(&fixtureIdentities); err != nil {
		t.Fatal(err)
	}
	identities := append([]string{actor.UserID, recordID, neighborID, ownedSnapshotID}, fixtureIdentities...)
	for _, identity := range identities {
		if identity == "" || bytes.Contains(disclosure, []byte(identity)) {
			t.Fatal("preview disclosed an identity or fixture identity was empty")
		}
	}
	token, err := recordplatform.ParseDeletionRequestTokenTransportV1(preview.Token.Transport())
	if err != nil {
		t.Fatal(err)
	}
	request := recorddeletion.ExecuteRequest{Actor: actor, RecordID: recordID, ReservationID: preview.ReservationID, Token: token, ReasonCode: recorddeletion.DeletionReasonUserConfirmed}
	if f.c88 {
		before := issuerDeletionSnapshot(t, ctx, fixture, recordID, preview.ReservationID)
		var previewsBefore int
		if err := fixture.db.QueryRow(ctx, `select count(*) from public.record_deletion_previews where record_id=$1`, recordID).Scan(&previewsBefore); err != nil {
			t.Fatal(err)
		}
		assertGuardedDecisionLockRefusal(t, ctx, f, issuer, func(ctx context.Context, locked *PostgresRecordDeletionIssuer) error {
			_, err := locked.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: recordID})
			return err
		})
		assertGuardedDecisionLockRefusal(t, ctx, f, issuer, func(ctx context.Context, locked *PostgresRecordDeletionIssuer) error {
			_, err := locked.Execute(ctx, request)
			return err
		})
		readiness.err = errors.New("test: readiness closed")
		if _, err := issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: recordID}); !errors.Is(err, recorddeletion.ErrDeletionSafetyUnavailable) {
			t.Fatalf("closed guarded preview: %v", err)
		}
		if _, err := issuer.Execute(ctx, request); !errors.Is(err, recorddeletion.ErrDeletionSafetyUnavailable) {
			t.Fatalf("closed guarded execute: %v", err)
		}
		readiness.err = nil
		readiness.identity = [32]byte{}
		if _, err := issuer.Execute(ctx, request); !errors.Is(err, recorddeletion.ErrDeletionSafetyUnavailable) {
			t.Fatalf("zero readiness identity: %v", err)
		}
		readiness.identity = [32]byte{2}
		if _, err := newIssuer(t).Execute(ctx, request); !errors.Is(err, recorddeletion.ErrDeletionPreviewStale) {
			t.Fatalf("successor generation accepted old preview: %v", err)
		}
		readiness.identity = [32]byte{1}
		var previewsAfter int
		if err := fixture.db.QueryRow(ctx, `select count(*) from public.record_deletion_previews where record_id=$1`, recordID).Scan(&previewsAfter); err != nil || previewsAfter != previewsBefore {
			t.Fatalf("guard refusal changed previews: before=%d after=%d error=%v", previewsBefore, previewsAfter, err)
		}
		if after := issuerDeletionSnapshot(t, ctx, fixture, recordID, preview.ReservationID); after != before {
			t.Fatal("guard refusal changed deletion state")
		}
	}
	if f.c88 && recovery {
		checkC88ManualConfirmation(t, ctx, f, issuer, request)
	}
	var dropped bool
	begin := issuer.repository.platform.beginTx
	if f.c88 {
		issuer.repository.platform.beginTx = func(ctx context.Context, options pgx.TxOptions) (pgx.Tx, error) {
			tx, err := begin(ctx, options)
			if err != nil || dropped {
				return tx, err
			}
			return &guardedIssuerCommitLossTx{Tx: tx, reservationID: preview.ReservationID, readiness: readiness, dropped: &dropped}, nil
		}
	}
	operation, err := issuer.Execute(ctx, request)
	issuer.repository.platform.beginTx = begin
	if f.c88 && !dropped {
		t.Fatal("guarded lost-commit recovery was not exercised")
	}
	if err != nil || operation.Validate() != nil || operation.ContractVersion != recorddeletion.DeletionContractV2 || operation.State != recorddeletion.DeletionStateOnlinePurging || operation.ReservationID != preview.ReservationID || operation.Object.ObjectID != recordID {
		t.Fatalf("issuer execute failed: %v", err)
	}
	pending, err := issuer.Execute(ctx, request)
	if err != nil || pending != operation {
		t.Fatalf("pending issuer replay failed: %v", err)
	}
	if f.c88 && recovery {
		checkC88OperationStatus(t, ctx, f, actor, operation)
	}
	var expiry time.Time
	if err := f.Data.platform.db.QueryRow(ctx, `select owner_expires_at from public.record_purge_operations where operation_id=$1`, operation.OperationID).Scan(&expiry); err != nil {
		t.Fatal(err)
	}
	waitServingTestFenceExpired(t, ctx, fixture, expiry)

	newWorker := func(t *testing.T) (*recorddeletion.V2DeletionWorker, *capabilityComparisonProbe) {
		t.Helper()
		blob, ok := f.Data.Blobs.(*attachments.LocalBlobStore)
		if !ok {
			t.Fatal("capability fixture lacks its admitted local blob namespace")
		}
		localRepo := NewPostgresLocalBlobRepository(f.Worker, nil, nil)
		if err := localRepo.ConfigureDeletionWorkerAdmission(f.WorkerGate); err != nil {
			t.Fatal(err)
		}
		cleanup, err := attachments.NewLocalCleanupCoordinator(blob, localRepo)
		if err != nil {
			t.Fatal(err)
		}
		cleanup, err = cleanup.WithWorkerEffectAdmission(localRepo.AdmitLocalCleanupEffect)
		if err != nil {
			t.Fatal(err)
		}
		workerRepo := NewPostgresRecordDeletionRepository(f.Worker, f.WorkerGate)
		if err := workerRepo.ConfigurePortabilityDeletionLocalCleanup(cleanup); err != nil {
			t.Fatal(err)
		}
		attachmentRepo := NewPostgresAttachmentRepository(f.Worker)
		if err := attachmentRepo.ConfigureDeletionWorkerAdmission(f.WorkerGate); err != nil {
			t.Fatal(err)
		}
		if err := attachmentRepo.ConfigureAttachmentDeletionLocalCleanup(cleanup); err != nil {
			t.Fatal(err)
		}
		runtimeEvidence := NewPostgresEvidenceRepository(f.Data.Runtime, f.Data.Gate, nil)
		workerEvidence := NewPostgresEvidenceRepository(f.Worker, f.WorkerGate, nil)
		comparisonStore, err := NewPostgresComparisonDeletionStore(runtimeEvidence, workerEvidence)
		if err != nil {
			t.Fatal(err)
		}
		comparisonAdapter, err := recorddeletion.NewComparisonAdapter(comparisonStore)
		if err != nil {
			t.Fatal(err)
		}
		probe := &capabilityComparisonProbe{ComparisonAdapter: comparisonAdapter}
		var adapters []recorddeletion.Adapter
		add := func(adapter recorddeletion.Adapter, err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			adapters = append(adapters, adapter)
		}
		add(attachments.NewDeletionAdapter(attachmentRepo))
		add(evidence.NewDeletionAdapter(workerEvidence))
		add(recorddeletion.NewMarkdownClientAdapter(workerRepo))
		add(recordsearch.NewDeletionAdapter(workerRepo))
		add(activity.NewDeletionAdapter(workerRepo))
		add(probe, nil)
		add(recordcollaboration.NewDeletionAdapter(workerRepo))
		add(portability(workerRepo))
		add(recorddeletion.NewCoreAdapter(workerRepo))
		if len(adapters) != 9 {
			t.Fatal("incomplete deletion adapter registry")
		}
		registry, err := recorddeletion.NewRegistry(adapters)
		if err != nil {
			t.Fatal(err)
		}
		worker := recorddeletion.NewV2DeletionWorker(workerRepo, recorddeletion.NewRegistryPurger(registry), recorddeletion.DeletionWorkerOptions{OwnerID: "capability_worker", OwnerLeaseDuration: 5 * time.Minute})
		return worker, probe
	}
	worker, probe := newWorker(t)
	strictComplete := false
	strictPassed := t.Run("strict_comparison_blocks_continuation_only", func(t *testing.T) {
		called := false
		probe.afterVerify = func(probeCtx context.Context) {
			if called {
				t.Fatal("comparison verification probe ran more than once")
			}
			called = true
			var snapshotPresent, indexGone bool
			if err := f.Data.platform.db.QueryRow(probeCtx, `select exists(select 1 from public.evidence_snapshots where snapshot_id=$1 and record_id=$2),
				not exists(select 1 from public.comparison_result_dependencies where result_snapshot_id=$1)
				and not exists(select 1 from public.comparison_result_dependency_index_completions where result_snapshot_id=$1)`, ownedSnapshotID, recordID).Scan(&snapshotPresent, &indexGone); err != nil || !snapshotPresent || !indexGone {
				t.Fatalf("comparison continuation boundary was not reached: %v", err)
			}
			runtimeEvidence := NewPostgresEvidenceRepository(f.Data.Runtime, f.Data.Gate, nil)
			if _, err := runtimeEvidence.RecordComparisonHealth(probeCtx); !errors.Is(err, evidence.ErrComparisonDependencyIndexIncomplete) {
				t.Fatalf("strict comparison health did not reject the incomplete index: %v", err)
			}
			health, err := runtimeEvidence.RecordComparisonContinuationHealth(probeCtx)
			if err != nil || !health.Healthy() {
				t.Fatalf("receipt-bound comparison continuation was not healthy: %v", err)
			}
			f.CheckReadiness(t, probeCtx, "strict_comparison_blocks_continuation_only")
		}
		if err := worker.RunOnce(ctx); err != nil {
			t.Fatalf("restricted worker failed: %v", err)
		}
		if !called {
			t.Fatal("comparison verification probe did not run")
		}
		strictComplete = true
	})
	if !strictPassed || !strictComplete {
		t.Fatal("comparison continuation phase did not complete")
	}
	effectsComplete := false
	var terminalOperation recorddeletion.DeletionOperation
	effectsPassed := t.Run("v2_effects_and_replay", func(t *testing.T) {
		f.CheckReadiness(t, ctx, "v2_effects_and_replay")
		var terminalDigest []byte
		if err := f.Data.platform.db.QueryRow(ctx, `select o.receipt_digest from public.record_purge_operations o join public.deletion_reservations d using(reservation_id)
			where o.operation_id=$1 and o.operation_state='online_purged' and o.completed_at is not null and octet_length(o.receipt_digest)=32
			and d.state='committed' and d.object_id=$2 and d.fence_epoch=$3
			and not exists(select 1 from public.records where record_id=$2)
			and exists(select 1 from public.record_deletion_gates where operation_id=$1 and record_id=$2 and fence_epoch=$3)
			and not exists(select 1 from public.deletion_fence_leases where project_id='default' and object_kind='record' and object_id=$2)`, operation.OperationID, recordID, operation.FenceEpoch).Scan(&terminalDigest); err != nil {
			t.Fatalf("terminal operation missing: %v", err)
		}
		var coreAt time.Time
		if err := f.Data.platform.db.QueryRow(ctx, `select verified_absent_at from public.record_core_purge_receipts where operation_id=$1 and octet_length(receipt_digest)=32`, operation.OperationID).Scan(&coreAt); err != nil {
			t.Fatalf("core receipt missing: %v", err)
		}
		for _, table := range []string{"attachment_purge_receipts", "record_markdown_client_purge_receipts", "record_search_purge_receipts", "record_activity_purge_receipts", "record_comparison_purge_receipts", "record_collaboration_purge_receipts", "record_portability_purge_receipts"} {
			var valid bool
			if err := f.Data.platform.db.QueryRow(ctx, `select count(*)>0 and bool_and(octet_length(receipt_digest)=32 and verified_absent_at<=$2) from public.`+table+` where operation_id=$1`, operation.OperationID, coreAt).Scan(&valid); err != nil || !valid {
				t.Fatalf("adapter receipt %s invalid: %v", table, err)
			}
		}
		var evidenceValid bool
		if err := f.Data.platform.db.QueryRow(ctx, `select exists(select 1 from public.evidence_purge_receipts where operation_id=$1 and surface_kind='record_evidence' and octet_length(receipt_digest)=32 and completed_at<=$2)`, operation.OperationID, coreAt).Scan(&evidenceValid); err != nil || !evidenceValid {
			t.Fatalf("evidence receipt invalid: %v", err)
		}
		checkEffects(t, operation, true)
		before := capabilityReplaySnapshot(t, ctx, f.Data.platform, recordID, preview.ReservationID, operation.OperationID)
		expected := operation
		expected.State = recorddeletion.DeletionStateOnlinePurged
		copy(expected.ReceiptDigest[:], terminalDigest)
		terminalOperation = expected
		replayed, err := newIssuer(t).Execute(ctx, request)
		if err != nil || replayed != expected {
			t.Fatalf("terminal issuer replay failed: %v", err)
		}
		if err := worker.RunOnce(ctx); err != nil {
			t.Fatalf("terminal worker replay failed: %v", err)
		}
		if after := capabilityReplaySnapshot(t, ctx, f.Data.platform, recordID, preview.ReservationID, operation.OperationID); after != before {
			t.Fatal("terminal replay changed durable state")
		}
		effectsComplete = true
	})
	if !effectsPassed || !effectsComplete {
		t.Fatal("terminal effects and replay phase did not complete")
	}
	if f.c88 && recovery {
		checkC88OperationStatus(t, ctx, f, actor, terminalOperation)
	}
	if recovery {
		before := capabilityReplaySnapshot(t, ctx, f.Data.platform, recordID, preview.ReservationID, operation.OperationID)
		completed := false
		passed := t.Run("restored_terminal_no_resurrection", func(t *testing.T) {
			f.restoreClientDatabase(t, ctx, func() {
				if after := capabilityReplaySnapshot(t, ctx, f.Data.platform, recordID, preview.ReservationID, operation.OperationID); after != before {
					t.Fatal("terminal state changed during restore")
				}
			})
			f.CheckReadiness(t, ctx, "v2_effects_and_replay")
			checkEffects(t, operation, false)
			var terminalDigest []byte
			if err := f.Data.platform.db.QueryRow(ctx, `select receipt_digest from public.record_purge_operations where operation_id=$1 and operation_state='online_purged' and completed_at is not null`, operation.OperationID).Scan(&terminalDigest); err != nil || len(terminalDigest) != 32 {
				t.Fatalf("restored terminal operation missing: %v", err)
			}
			expected := operation
			expected.State = recorddeletion.DeletionStateOnlinePurged
			copy(expected.ReceiptDigest[:], terminalDigest)
			replayed, err := newIssuer(t).Execute(ctx, request)
			if err != nil || replayed != expected {
				t.Fatalf("restored issuer replay failed: %v", err)
			}
			freshWorker, freshProbe := newWorker(t)
			freshProbe.afterVerify = func(context.Context) { t.Fatal("terminal operation was processed again") }
			if err := freshWorker.RunOnce(ctx); err != nil {
				t.Fatalf("restored worker replay failed: %v", err)
			}
			if after := capabilityReplaySnapshot(t, ctx, f.Data.platform, recordID, preview.ReservationID, operation.OperationID); after != before {
				t.Fatal("restored terminal replay changed durable state")
			}
			if observeRecovery != nil {
				observeRecovery(t, true)
			}
			completed = true
		})
		if !passed || !completed {
			t.Fatal("terminal restore did not complete")
		}
		if f.c88 {
			checkC88OperationStatus(t, ctx, f, actor, terminalOperation)
			testRestoredCoreDamage(t, ctx, f, recordID)
			testRestoredReceiptDamage(t, ctx, f, recordID)
			testRestoredCollaborationDamage(t, ctx, f, neighborID)
			testRestoredPortabilityDamage(t, ctx, f, neighborID)
			t.Run("business_failure_rolls_back_evidence_sweep", func(t *testing.T) {
				testOrdinaryRestoreRollback(t, ctx, f, neighborID)
			})
		}
	}
}

func capabilityReplaySnapshot(t *testing.T, ctx context.Context, fixture recordPlatformPostgresFixture, recordID, reservationID, operationID string) string {
	t.Helper()
	state := issuerDeletionSnapshot(t, ctx, fixture, recordID, reservationID)
	for _, table := range []string{"record_core_purge_receipts", "attachment_purge_receipts", "evidence_purge_receipts", "record_markdown_client_purge_receipts", "record_search_purge_receipts", "record_activity_purge_receipts", "record_comparison_purge_receipts", "record_collaboration_purge_receipts", "record_portability_purge_receipts"} {
		var part string
		if err := fixture.db.QueryRow(ctx, `select coalesce(jsonb_agg(to_jsonb(x) order by to_jsonb(x)::text),'[]')::text from public.`+table+` x where operation_id=$1`, operationID).Scan(&part); err != nil {
			t.Fatalf("read receipt replay state %s: %v", table, err)
		}
		state += part
	}
	for _, table := range []string{"records", "record_revisions", "record_revision_subjects", "vps_assets", "attachment_quota_accounts", "evidence_snapshots", "evidence_payloads", "evidence_copy_lineage", "record_revision_evidence", "comparison_result_dependencies", "comparison_result_dependency_index_completions", "comparison_client_workbenches", "comparison_client_save_attempts", "markdown_client_workspaces", "markdown_client_draft_buffers", "browser_record_cleanup_targets", "browser_record_cleanup_events", "browser_record_cleanup_receipts"} {
		var part string
		if err := fixture.db.QueryRow(ctx, `select coalesce(jsonb_agg(to_jsonb(x) order by to_jsonb(x)::text),'[]')::text from public.`+table+` x`).Scan(&part); err != nil {
			t.Fatalf("read client replay state %s: %v", table, err)
		}
		state += part
	}
	var users string
	if err := fixture.db.QueryRow(ctx, `select coalesce(jsonb_agg(jsonb_build_array(user_id,role,disabled_at,is_supervisor) order by user_id),'[]')::text from public.users`).Scan(&users); err != nil {
		t.Fatalf("read user authorization state: %v", err)
	}
	return state + users
}

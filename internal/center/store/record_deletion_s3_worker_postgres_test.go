package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"houfeng/internal/center/activity"
	"houfeng/internal/center/attachments"
	"houfeng/internal/center/evidence"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordcollaboration"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/recordsearch"
)

type s3PhysicalClaimProbe struct {
	*PostgresRecordDeletionRepository
	onClaim func(*recorddeletion.ClaimedDeletionWork)
}

func (probe *s3PhysicalClaimProbe) ClaimV2DeletionWork(ctx context.Context, input recorddeletion.DeletionWorkClaimInput) (*recorddeletion.ClaimedDeletionWork, error) {
	claim, err := probe.PostgresRecordDeletionRepository.ClaimV2DeletionWork(ctx, input)
	if err == nil && claim != nil && probe.onClaim != nil {
		probe.onClaim(claim)
	}
	return claim, err
}

func newS3PhysicalIssuer(t *testing.T, ctx context.Context, f *ClientCapabilityFixture) *PostgresRecordDeletionIssuer {
	t.Helper()
	birth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(f.Data.Runtime, f.Data.Gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := NewPostgresRecordDeletionIssuer(NewPostgresRecordDeletionRepository(f.Data.Runtime, f.Data.Gate),
		recordsPostgresActiveDeletionDeployment(t, ctx, f.Data.platform), birth,
		recorddeletion.UnavailableDeletionBackupInventorySource{},
		recorddeletion.ServiceOptions{OwnerID: "s3_physical_issuer", OwnerLeaseDuration: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return issuer
}

func newS3PhysicalRegistry(t *testing.T, f *ClientCapabilityFixture, attachmentRepo *PostgresAttachmentRepository, workerRepo *PostgresRecordDeletionRepository, portability func(*PostgresRecordDeletionRepository) (recorddeletion.Adapter, error)) recorddeletion.Registry {
	t.Helper()
	runtimeEvidence := NewPostgresEvidenceRepository(f.Data.Runtime, f.Data.Gate, nil)
	workerEvidence := NewPostgresEvidenceRepository(f.Worker, f.WorkerGate, nil)
	comparisonStore, err := NewPostgresComparisonDeletionStore(runtimeEvidence, workerEvidence)
	if err != nil {
		t.Fatal(err)
	}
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
	add(recorddeletion.NewComparisonAdapter(comparisonStore))
	add(recordcollaboration.NewDeletionAdapter(workerRepo))
	add(portability(workerRepo))
	add(recorddeletion.NewCoreAdapter(workerRepo))
	if len(adapters) != 9 {
		t.Fatal("incomplete adapter registry")
	}
	registry, err := recorddeletion.NewRegistry(adapters)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

// ExerciseS3PhysicalDeletion drives issuance and the restricted worker over the
// real S3 inventory supplied by the external attachment and export producers.
func ExerciseS3PhysicalDeletion(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, records S3PhysicalRecords, export attachments.ObjectVersion, portability func(*PostgresRecordDeletionRepository) (recorddeletion.Adapter, error), check func(*testing.T, string)) {
	t.Helper()
	if ctx == nil || ctx.Err() != nil || f == nil || f.s3Blob == nil || f.S3RequestCount == nil || check == nil || portability == nil {
		t.Fatal("physical deletion fixture is incomplete")
	}
	fixture := f.Data.platform
	if records.Exclusive.Validate() != nil || records.Shared.Validate() != nil || export.Validate() != nil {
		t.Fatal("physical deletion requires exact S3 object versions")
	}
	check(t, "before")
	quotaBefore := v2DispatchQuota(t, ctx, fixture)
	var logicalRemoved int64
	if err := fixture.db.QueryRow(ctx, `select coalesce(sum(logical_size_bytes),0) from public.record_attachments where record_id=$1 and attachment_state='available'`, records.RecordID).Scan(&logicalRemoved); err != nil {
		t.Fatal(err)
	}
	rows, err := fixture.db.Query(ctx, `select distinct b.blob_key,b.object_version,b.sha256_digest,b.size_bytes,
		exists(select 1 from public.record_attachments n where n.record_id=$2 and
		 ((n.blob_key,n.blob_object_version)=(b.blob_key,b.object_version) or (n.preview_blob_key,n.preview_blob_object_version)=(b.blob_key,b.object_version)))
		from public.record_attachments a join public.blob_objects b on
		 ((a.blob_key,a.blob_object_version)=(b.blob_key,b.object_version) or (a.preview_blob_key,a.preview_blob_object_version)=(b.blob_key,b.object_version))
		where a.record_id=$1 order by b.blob_key,b.object_version`, records.RecordID, records.NeighborID)
	if err != nil {
		t.Fatal(err)
	}
	type inventoryItem struct {
		object   attachments.ObjectVersion
		retained bool
		content  []byte
	}
	var inventory []inventoryItem
	var physicalRemoved int64
	for rows.Next() {
		var item inventoryItem
		var digest []byte
		if err := rows.Scan(&item.object.Key, &item.object.VersionID, &digest, &item.object.SizeBytes, &item.retained); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		if len(digest) != len(item.object.SHA256) {
			rows.Close()
			t.Fatal("invalid fixture blob digest")
		}
		copy(item.object.SHA256[:], digest)
		if item.object.Validate() != nil {
			rows.Close()
			t.Fatal("invalid fixture object identity")
		}
		if !item.retained {
			physicalRemoved += item.object.SizeBytes
		}
		inventory = append(inventory, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()
	if len(inventory) != 2 || logicalRemoved != records.Exclusive.SizeBytes+records.Shared.SizeBytes {
		t.Fatalf("unexpected fixture inventory: objects=%d logical=%d", len(inventory), logicalRemoved)
	}
	for i := range inventory {
		if !inventory[i].retained {
			continue
		}
		reader, err := f.s3Blob.Open(ctx, inventory[i].object, attachments.FullByteRange())
		if err != nil {
			t.Fatalf("open physical inventory before deletion: %v", err)
		}
		content, readErr := io.ReadAll(reader)
		closeErr := reader.Close()
		if readErr != nil || closeErr != nil {
			t.Fatalf("read physical inventory: %v; close: %v", readErr, closeErr)
		}
		inventory[i].content = content
	}
	issuer := newS3PhysicalIssuer(t, ctx, f)
	preview, err := issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: records.Actor, RecordID: records.RecordID})
	if err != nil || preview.Summary.Validate() != nil || !reflect.DeepEqual(preview.Summary.OnlinePurgeScopes, recorddeletion.RequiredAdapterNames()) || len(recorddeletion.RequiredAdapterNames()) != 9 {
		t.Fatalf("S3 deletion preview: %v", err)
	}
	token, err := recordplatform.ParseDeletionRequestTokenTransportV1(preview.Token.Transport())
	if err != nil {
		t.Fatal(err)
	}
	request := recorddeletion.ExecuteRequest{Actor: records.Actor, RecordID: records.RecordID, ReservationID: preview.ReservationID, Token: token, ReasonCode: recorddeletion.DeletionReasonUserConfirmed}
	operation, err := issuer.Execute(ctx, request)
	if err != nil || operation.Validate() != nil || operation.ContractVersion != recorddeletion.DeletionContractV2 || operation.State != recorddeletion.DeletionStateOnlinePurging {
		t.Fatalf("issue S3 deletion: %v", err)
	}
	pendingBefore := capabilityReplaySnapshot(t, ctx, fixture, records.RecordID, preview.ReservationID, operation.OperationID)
	pendingRequests := f.S3RequestCount()
	pending, err := issuer.Execute(ctx, request)
	if err != nil || pending != operation {
		t.Fatalf("pending issuer replay: %v", err)
	}
	if after := capabilityReplaySnapshot(t, ctx, fixture, records.RecordID, preview.ReservationID, operation.OperationID); after != pendingBefore || f.S3RequestCount() != pendingRequests {
		t.Fatal("pending replay changed durable state or issued S3 requests")
	}
	var expiry time.Time
	if err := fixture.db.QueryRow(ctx, `select owner_expires_at from public.record_purge_operations where operation_id=$1`, operation.OperationID).Scan(&expiry); err != nil {
		t.Fatal(err)
	}
	waitServingTestFenceExpired(t, ctx, fixture, expiry)
	f.Data.RefreshHeartbeat()
	workerRepo := NewPostgresRecordDeletionRepository(f.Worker, f.WorkerGate)
	claim, err := workerRepo.ClaimV2DeletionWork(ctx, recorddeletion.DeletionWorkClaimInput{OwnerID: "s3_physical_first", OwnerLeaseDuration: 20 * time.Second})
	if err != nil || claim == nil || claim.Validate() != nil {
		t.Fatalf("claim S3 deletion: %v", err)
	}
	target := recorddeletion.PurgeTarget{Operation: claim.Operation, OwnerClaim: recorddeletion.OperationOwnerClaim{OperationID: claim.Operation.OperationID, Owner: claim.Owner}}
	attachmentCommand := attachments.AttachmentDeletionCommand{PurgeTarget: target, SurfaceDigest: recorddeletion.RecordAttachmentsSurfaceDigest()}
	attachmentRepo := NewPostgresAttachmentRepository(f.Worker)
	if err := attachmentRepo.ConfigureDeletionWorkerAdmission(f.WorkerGate); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureS3DeletionV2(attachmentRepo, workerRepo, f.s3Blob); err != nil {
		t.Fatalf("bind S3 deletion worker: %v", err)
	}

	if !t.Run("wrong_role_and_route", func(t *testing.T) {
		check(t, "before")
		before := capabilityReplaySnapshot(t, ctx, fixture, records.RecordID, preview.ReservationID, operation.OperationID)
		physicalBefore := s3PhysicalInventorySnapshot(t, ctx, fixture, operation.OperationID)
		requestsBefore := f.S3RequestCount()
		var result []byte
		err := f.Data.Runtime.QueryRow(ctx, `select public.record_s3_purge_v2($1::bytea)`, []byte(`{}`)).Scan(&result)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("runtime S3 worker command was not denied: %v", err)
		}
		unbound := NewPostgresAttachmentRepository(f.Worker)
		if err := unbound.ConfigureDeletionWorkerAdmission(f.WorkerGate); err != nil {
			t.Fatal(err)
		}
		if _, err := unbound.PurgeRecordAttachments(ctx, attachmentCommand); !errors.Is(err, recorddeletion.ErrDeletionSafetyUnavailable) {
			t.Fatalf("missing physical binding accepted: %v", err)
		}
		binding := attachmentRepo.s3V2Binding()
		wrongRoute, err := binding.request(ctx, target, attachmentCommand.SurfaceDigest, recorddeletion.AdapterNameRecordAttachments)
		if err != nil {
			t.Fatal(err)
		}
		wrongRoute.Action = "prepare"
		if wrongRoute.StorageBinding[0] == '0' {
			wrongRoute.StorageBinding = "1" + wrongRoute.StorageBinding[1:]
		} else {
			wrongRoute.StorageBinding = "0" + wrongRoute.StorageBinding[1:]
		}
		_, err = binding.command(ctx, attachmentRepo.s3V2Command, wrongRoute, func([]byte) error { return nil })
		pgErr = nil
		if !errors.As(err, &pgErr) || pgErr.Code != "55000" || pgErr.Message != "attachment S3 write responsibility unresolved" {
			t.Fatalf("wrong storage route was not rejected at attachment preparation: %v", err)
		}
		if after := f.S3RequestCount(); after != requestsBefore {
			t.Fatalf("rejected role or missing binding issued S3 requests: before=%d after=%d", requestsBefore, after)
		}
		if after := capabilityReplaySnapshot(t, ctx, fixture, records.RecordID, preview.ReservationID, operation.OperationID); after != before {
			t.Fatal("rejected route changed durable state")
		}
		if after := s3PhysicalInventorySnapshot(t, ctx, fixture, operation.OperationID); after != physicalBefore {
			t.Fatal("rejected route changed physical inventory")
		}
		check(t, "before")
	}) {
		t.Fatal("wrong-role and route rejection failed")
	}

	if !t.Run("post_delete_rollback", func(t *testing.T) {
		// This trigger exists only in the disposable fixture, and raises after the
		// exact remote DELETE when its completion attempts to update the target.
		if _, err := fixture.db.Exec(ctx, `create function record_platform_internal.test_s3_completion_failure() returns trigger language plpgsql as $$ begin if new.blob_key=tg_argv[0] and new.state='completed' then raise exception 'injected S3 completion failure'; end if; return new; end $$`); err != nil {
			t.Fatal(err)
		}
		cleanup := func() {
			if _, err := fixture.db.Exec(context.Background(), `drop trigger if exists test_s3_completion_failure on record_platform_internal.s3_purge_targets; drop function if exists record_platform_internal.test_s3_completion_failure()`); err != nil {
				t.Errorf("remove completion failure trigger: %v", err)
			}
		}
		defer cleanup()
		if _, err := fixture.db.Exec(ctx, fmt.Sprintf(`create trigger test_s3_completion_failure before update on record_platform_internal.s3_purge_targets for each row execute function record_platform_internal.test_s3_completion_failure('%s')`, records.Exclusive.Key)); err != nil {
			t.Fatal(err)
		}
		_, err := attachmentRepo.PurgeRecordAttachments(ctx, attachmentCommand)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "P0001" || pgErr.Message != "injected S3 completion failure" {
			if pgErr != nil {
				t.Logf("PostgreSQL command failed at %s", pgErr.Where)
			}
			t.Fatalf("expected injected completion failure after DELETE: %v", err)
		}
		check(t, "rollback")
		var state string
		var attempt int64
		var receipt []byte
		if err := fixture.db.QueryRow(ctx, `select state,attempt,receipt_digest from record_platform_internal.s3_purge_targets where operation_id=$1 and adapter='record_attachments' and blob_key=$2 and object_version=$3`, operation.OperationID, records.Exclusive.Key, records.Exclusive.VersionID).Scan(&state, &attempt, &receipt); err != nil || state != "claimed" || attempt != 1 || receipt != nil {
			t.Fatalf("completion rollback state=%q attempt=%d receipt=%x error=%v", state, attempt, receipt, err)
		}
		var exclusiveStillAccounted bool
		if err := fixture.db.QueryRow(ctx, `select exists(select 1 from public.blob_objects where blob_key=$1 and object_version=$2)`, records.Exclusive.Key, records.Exclusive.VersionID).Scan(&exclusiveStillAccounted); err != nil || !exclusiveStillAccounted {
			t.Fatalf("rollback lost exclusive accounting: %v", err)
		}
	}) {
		t.Fatal("post-delete rollback failed")
	}

	if !t.Run("takeover_and_replay", func(t *testing.T) {
		waitServingTestFenceExpired(t, ctx, fixture, claim.Owner.ExpiresAt)
		f.Data.RefreshHeartbeat()
		registry := newS3PhysicalRegistry(t, f, attachmentRepo, workerRepo, portability)
		purger := recorddeletion.NewRegistryPurger(registry)
		tookOver := false
		probe := &s3PhysicalClaimProbe{PostgresRecordDeletionRepository: workerRepo, onClaim: func(next *recorddeletion.ClaimedDeletionWork) {
			if next.Owner.Generation <= claim.Owner.Generation {
				t.Fatal("takeover did not advance owner generation")
			}
			tookOver = true
			requestsBefore := f.S3RequestCount()
			inventoryBefore := s3PhysicalInventorySnapshot(t, ctx, fixture, operation.OperationID)
			if _, err := attachmentRepo.PurgeRecordAttachments(ctx, attachmentCommand); err == nil {
				t.Fatal("stale owner retained authority")
			}
			if after := f.S3RequestCount(); after != requestsBefore {
				t.Fatalf("stale owner issued S3 requests: before=%d after=%d", requestsBefore, after)
			}
			if after := s3PhysicalInventorySnapshot(t, ctx, fixture, operation.OperationID); after != inventoryBefore {
				t.Fatal("stale owner changed physical inventory")
			}
		}}
		worker := recorddeletion.NewV2DeletionWorker(probe, purger, recorddeletion.DeletionWorkerOptions{OwnerID: "s3_physical_next", OwnerLeaseDuration: 2 * time.Minute})
		if err := worker.RunOnce(ctx); err != nil || !tookOver {
			var cause *pgconn.PgError
			if errors.As(err, &cause) {
				t.Logf("PostgreSQL command failed at %s", cause.Where)
			}
			t.Fatalf("worker takeover and nine-adapter purge failed: claimed=%t error=%v", tookOver, err)
		}
		assertS3PhysicalReceipts(t, ctx, fixture, operation.OperationID, records, export)
		for _, item := range inventory {
			outcome := "deleted"
			if item.retained {
				outcome = "retained_referenced"
			} else if item.object == records.Exclusive {
				outcome = "already_absent"
			}
			var present bool
			if err := fixture.db.QueryRow(ctx, `select exists(select 1 from record_platform_internal.s3_purge_targets where operation_id=$1 and adapter='record_attachments' and blob_key=$2 and object_version=$3 and sha256_digest=$4 and size_bytes=$5 and state='completed' and outcome=$6 and octet_length(receipt_digest)=32)`, operation.OperationID, item.object.Key, item.object.VersionID, item.object.SHA256[:], item.object.SizeBytes, outcome).Scan(&present); err != nil || !present {
				t.Fatalf("missing independently inventoried target %s: %v", item.object.Key, err)
			}
			if item.retained {
				reader, err := f.s3Blob.Open(ctx, item.object, attachments.FullByteRange())
				if err != nil {
					t.Fatalf("open retained physical version: %v", err)
				}
				content, readErr := io.ReadAll(reader)
				closeErr := reader.Close()
				if readErr != nil || closeErr != nil || !bytes.Equal(content, item.content) {
					t.Fatalf("retained physical bytes changed: read=%v close=%v", readErr, closeErr)
				}
			}
		}
		var targetCount int
		if err := fixture.db.QueryRow(ctx, `select count(*) from record_platform_internal.s3_purge_targets where operation_id=$1 and adapter='record_attachments'`, operation.OperationID).Scan(&targetCount); err != nil || targetCount != len(inventory) {
			t.Fatalf("attachment target count=%d: %v", targetCount, err)
		}
		quotaAfter := v2DispatchQuota(t, ctx, fixture)
		if quotaAfter.logical != quotaBefore.logical-logicalRemoved || quotaAfter.reserved != quotaBefore.reserved || quotaAfter.physical != quotaBefore.physical-physicalRemoved {
			t.Fatalf("quota settlement before=%+v after=%+v logical removed=%d physical removed=%d", quotaBefore, quotaAfter, logicalRemoved, physicalRemoved)
		}
		check(t, "after")
		var digest []byte
		if err := fixture.db.QueryRow(ctx, `select receipt_digest from public.record_purge_operations where operation_id=$1 and operation_state='online_purged' and completed_at is not null and octet_length(receipt_digest)=32`, operation.OperationID).Scan(&digest); err != nil {
			t.Fatalf("terminal operation: %v", err)
		}
		before := capabilityReplaySnapshot(t, ctx, fixture, records.RecordID, preview.ReservationID, operation.OperationID)
		physicalBeforeReplay := s3PhysicalInventorySnapshot(t, ctx, fixture, operation.OperationID)
		requestsBeforeReplay := f.S3RequestCount()
		expected := operation
		expected.State = recorddeletion.DeletionStateOnlinePurged
		copy(expected.ReceiptDigest[:], digest)
		replayed, err := newS3PhysicalIssuer(t, ctx, f).Execute(ctx, request)
		if err != nil || replayed != expected {
			t.Fatalf("terminal issuer replay: %v", err)
		}
		replayWorker := recorddeletion.NewV2DeletionWorker(workerRepo, purger, recorddeletion.DeletionWorkerOptions{OwnerID: "s3_physical_replay", OwnerLeaseDuration: time.Minute})
		if err := replayWorker.RunOnce(ctx); err != nil {
			t.Fatalf("terminal worker replay: %v", err)
		}
		if after := f.S3RequestCount(); after != requestsBeforeReplay {
			t.Fatalf("terminal replay issued S3 requests: before=%d after=%d", requestsBeforeReplay, after)
		}
		if after := capabilityReplaySnapshot(t, ctx, fixture, records.RecordID, preview.ReservationID, operation.OperationID); after != before {
			t.Fatal("terminal replay changed durable state")
		}
		if after := s3PhysicalInventorySnapshot(t, ctx, fixture, operation.OperationID); after != physicalBeforeReplay {
			t.Fatal("terminal replay changed physical inventory or dispatch receipts")
		}
		assertS3PhysicalReceipts(t, ctx, fixture, operation.OperationID, records, export)
		if quota := v2DispatchQuota(t, ctx, fixture); quota != quotaAfter {
			t.Fatalf("terminal replay changed quota: before=%+v after=%+v", quotaAfter, quota)
		}
		check(t, "replay")
	}) {
		t.Fatal("S3 takeover and terminal replay failed")
	}
}

// ExerciseS3SharedHandoff deletes both owners in the chosen order, exercising
// the shared object's retained receipt and eventual last-owner removal.
func ExerciseS3SharedHandoff(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, records S3PhysicalRecords, copyFirst bool, portability func(*PostgresRecordDeletionRepository) (recorddeletion.Adapter, error), check func(*testing.T, string)) {
	t.Helper()
	if ctx == nil || ctx.Err() != nil || f == nil || f.s3Blob == nil || f.S3RequestCount == nil || portability == nil || check == nil || records.Shared.Validate() != nil || records.Exclusive.Validate() != nil {
		t.Fatal("S3 shared handoff fixture is incomplete")
	}
	fixture := f.Data.platform
	quotaInitial := v2DispatchQuota(t, ctx, fixture)
	if quotaInitial.logical != records.Exclusive.SizeBytes+2*records.Shared.SizeBytes || quotaInitial.reserved != 0 || quotaInitial.physical != records.Exclusive.SizeBytes+records.Shared.SizeBytes {
		t.Fatalf("unexpected initial shared quota: %+v", quotaInitial)
	}
	firstID, secondID := records.RecordID, records.NeighborID
	if copyFirst {
		firstID, secondID = secondID, firstID
	}
	check(t, "before")
	issuer := newS3PhysicalIssuer(t, ctx, f)
	issue := func(recordID string) (recorddeletion.DeletionOperation, recorddeletion.ExecuteRequest) {
		t.Helper()
		preview, err := issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: records.Actor, RecordID: recordID})
		if err != nil || preview.Summary.Validate() != nil || !reflect.DeepEqual(preview.Summary.OnlinePurgeScopes, recorddeletion.RequiredAdapterNames()) {
			t.Fatalf("preview handoff deletion: %v", err)
		}
		token, err := recordplatform.ParseDeletionRequestTokenTransportV1(preview.Token.Transport())
		if err != nil {
			t.Fatal(err)
		}
		request := recorddeletion.ExecuteRequest{Actor: records.Actor, RecordID: recordID, ReservationID: preview.ReservationID, Token: token, ReasonCode: recorddeletion.DeletionReasonUserConfirmed}
		operation, err := issuer.Execute(ctx, request)
		if err != nil || operation.Validate() != nil || operation.ContractVersion != recorddeletion.DeletionContractV2 || operation.State != recorddeletion.DeletionStateOnlinePurging {
			t.Fatalf("issue handoff deletion: %v", err)
		}
		var expiry time.Time
		if err := fixture.db.QueryRow(ctx, `select owner_expires_at from public.record_purge_operations where operation_id=$1`, operation.OperationID).Scan(&expiry); err != nil {
			t.Fatal(err)
		}
		waitServingTestFenceExpired(t, ctx, fixture, expiry)
		f.Data.RefreshHeartbeat()
		return operation, request
	}
	workerRepo := NewPostgresRecordDeletionRepository(f.Worker, f.WorkerGate)
	attachmentRepo := NewPostgresAttachmentRepository(f.Worker)
	if err := attachmentRepo.ConfigureDeletionWorkerAdmission(f.WorkerGate); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureS3DeletionV2(attachmentRepo, workerRepo, f.s3Blob); err != nil {
		t.Fatal(err)
	}
	registry := newS3PhysicalRegistry(t, f, attachmentRepo, workerRepo, portability)
	purger := recorddeletion.NewRegistryPurger(registry)
	first, firstRequest := issue(firstID)
	var emptyReceiptBefore string
	var probeGeneration uint64
	if copyFirst {
		claim, err := workerRepo.ClaimV2DeletionWork(ctx, recorddeletion.DeletionWorkClaimInput{OwnerID: "s3_handoff_probe", OwnerLeaseDuration: 10 * time.Second})
		if err != nil || claim == nil || claim.Validate() != nil || claim.Operation.OperationID != first.OperationID {
			t.Fatalf("claim empty route probe: %v", err)
		}
		probeGeneration = claim.Owner.Generation
		target := recorddeletion.PurgeTarget{Operation: claim.Operation, OwnerClaim: recorddeletion.OperationOwnerClaim{OperationID: first.OperationID, Owner: claim.Owner}}
		binding := attachmentRepo.s3V2Binding()
		alternate := func(request s3V2Request) s3V2Request {
			if request.StorageBinding[0] == '0' {
				request.StorageBinding = "1" + request.StorageBinding[1:]
			} else {
				request.StorageBinding = "0" + request.StorageBinding[1:]
			}
			return request
		}
		requestsBefore := f.S3RequestCount()
		physicalBefore := s3PhysicalInventorySnapshot(t, ctx, fixture, first.OperationID)
		before := capabilityReplaySnapshot(t, ctx, fixture, firstID, first.ReservationID, first.OperationID)
		quotaBefore := v2DispatchQuota(t, ctx, fixture)
		correct, err := binding.request(ctx, target, recorddeletion.RecordAttachmentsSurfaceDigest(), recorddeletion.AdapterNameRecordAttachments)
		if err != nil {
			t.Fatal(err)
		}
		correct.Action = "prepare"
		wrong := alternate(correct)
		_, err = binding.command(ctx, attachmentRepo.s3V2Command, wrong, func([]byte) error { return nil })
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "55000" {
			t.Fatalf("nonempty attachment accepted alternate route: %v", err)
		}
		if after := s3PhysicalInventorySnapshot(t, ctx, fixture, first.OperationID); after != physicalBefore {
			t.Fatal("wrong attachment route changed physical inventory")
		}
		if after := capabilityReplaySnapshot(t, ctx, fixture, firstID, first.ReservationID, first.OperationID); after != before {
			t.Fatal("wrong attachment route changed durable state")
		}
		if after := v2DispatchQuota(t, ctx, fixture); after != quotaBefore {
			t.Fatal("wrong attachment route changed quota")
		}
		// The identical command with the real route must succeed; roll it back so
		// the subsequent worker owns the only durable attachment preparation.
		body, err := encodeRecordPurgeCommand(correct)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := f.Worker.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if err := f.WorkerGate.Admit(ctx, tx); err != nil {
			t.Fatal(err)
		}
		var correctResult []byte
		if err := tx.QueryRow(ctx, `select public.record_s3_purge_v2($1::bytea)`, body).Scan(&correctResult); err != nil {
			var cause *pgconn.PgError
			if errors.As(err, &cause) {
				t.Logf("PostgreSQL command failed at %s", cause.Where)
			}
			t.Fatalf("matching attachment route rejected: %v", err)
		}
		if err := f.WorkerGate.Admit(ctx, tx); err != nil {
			t.Fatal(err)
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		if after := s3PhysicalInventorySnapshot(t, ctx, fixture, first.OperationID); after != physicalBefore {
			t.Fatal("rolled back correct-route preparation changed inventory")
		}
		empty, err := binding.request(ctx, target, recorddeletion.RecordPortabilitySurfaceDigest(), recorddeletion.AdapterNameRecordPortability)
		if err != nil {
			t.Fatal(err)
		}
		empty = alternate(empty)
		empty.Action = "prepare"
		_, err = binding.command(ctx, workerRepo.s3V2Command, empty, func(raw []byte) error {
			var targets []json.RawMessage
			if err := json.Unmarshal(raw, &targets); err != nil {
				return err
			}
			if targets == nil || len(targets) != 0 {
				return fmt.Errorf("portability inventory is not empty")
			}
			return nil
		})
		if err != nil {
			t.Fatalf("prepare empty portability on alternate route: %v", err)
		}
		empty.Action = "finish"
		_, err = binding.command(ctx, workerRepo.s3V2Command, empty, func(raw []byte) error {
			var receipt localAdapterPurgeReceipt
			return json.Unmarshal(raw, &receipt)
		})
		if err != nil {
			t.Fatalf("finish empty portability on alternate route: %v", err)
		}
		var emptyTargets int
		var route string
		if err := fixture.db.QueryRow(ctx, `select (select count(*) from record_platform_internal.s3_purge_targets where operation_id=$1 and adapter='record_portability'), encode(storage_binding,'hex') from record_platform_internal.s3_purge_preparations where operation_id=$1 and adapter='record_portability'`, first.OperationID).Scan(&emptyTargets, &route); err != nil || emptyTargets != 0 || route != empty.StorageBinding {
			t.Fatalf("empty portability route=%q targets=%d: %v", route, emptyTargets, err)
		}
		if err := fixture.db.QueryRow(ctx, `select to_jsonb(r)::text from public.record_portability_purge_receipts r where operation_id=$1`, first.OperationID).Scan(&emptyReceiptBefore); err != nil {
			t.Fatalf("read empty portability receipt: %v", err)
		}
		if after := f.S3RequestCount(); after != requestsBefore {
			t.Fatalf("route probes issued S3 requests: before=%d after=%d", requestsBefore, after)
		}
		waitServingTestFenceExpired(t, ctx, fixture, claim.Owner.ExpiresAt)
		f.Data.RefreshHeartbeat()
	}
	runWorker := func(owner, operationID string, previousGeneration uint64) {
		t.Helper()
		claimed := false
		probe := &s3PhysicalClaimProbe{PostgresRecordDeletionRepository: workerRepo, onClaim: func(work *recorddeletion.ClaimedDeletionWork) {
			if work.Operation.OperationID != operationID || work.Owner.Generation <= previousGeneration {
				t.Fatal("worker claimed an unexpected operation or owner generation")
			}
			claimed = true
		}}
		worker := recorddeletion.NewV2DeletionWorker(probe, purger, recorddeletion.DeletionWorkerOptions{OwnerID: owner, OwnerLeaseDuration: 2 * time.Minute})
		if err := worker.RunOnce(ctx); err != nil || !claimed {
			var cause *pgconn.PgError
			if errors.As(err, &cause) {
				t.Logf("PostgreSQL command failed at %s", cause.Where)
			}
			t.Fatalf("run handoff worker: claimed=%t error=%v", claimed, err)
		}
	}
	runWorker("s3_handoff_first", first.OperationID, probeGeneration)
	var firstDigest []byte
	if err := fixture.db.QueryRow(ctx, `select receipt_digest from public.record_purge_operations where operation_id=$1 and operation_state='online_purged' and completed_at is not null and octet_length(receipt_digest)=32`, first.OperationID).Scan(&firstDigest); err != nil {
		t.Fatalf("first owner did not reach terminal: %v", err)
	}
	if copyFirst {
		var after string
		if err := fixture.db.QueryRow(ctx, `select to_jsonb(r)::text from public.record_portability_purge_receipts r where operation_id=$1`, first.OperationID).Scan(&after); err != nil || after != emptyReceiptBefore {
			t.Fatalf("empty portability receipt changed across takeover: %v", err)
		}
	}
	var firstRetained bool
	if err := fixture.db.QueryRow(ctx, `select exists(select 1 from record_platform_internal.s3_purge_targets where operation_id=$1 and adapter='record_attachments' and blob_key=$2 and object_version=$3 and sha256_digest=$4 and size_bytes=$5 and state='completed' and outcome='retained_referenced' and octet_length(receipt_digest)=32)`, first.OperationID, records.Shared.Key, records.Shared.VersionID, records.Shared.SHA256[:], records.Shared.SizeBytes).Scan(&firstRetained); err != nil || !firstRetained {
		t.Fatalf("first owner did not retain shared target: %v", err)
	}
	quotaFirst := v2DispatchQuota(t, ctx, fixture)
	wantLogical, wantPhysical := records.Shared.SizeBytes, records.Shared.SizeBytes
	if copyFirst {
		wantLogical += records.Exclusive.SizeBytes
		wantPhysical += records.Exclusive.SizeBytes
	}
	if quotaFirst.logical != wantLogical || quotaFirst.reserved != 0 || quotaFirst.physical != wantPhysical {
		t.Fatalf("first deletion quota=%+v want logical=%d physical=%d", quotaFirst, wantLogical, wantPhysical)
	}
	check(t, "after_first")
	firstSnapshot := s3HandoffTerminalSnapshot(t, ctx, fixture, first.OperationID)
	second, _ := issue(secondID)
	runWorker("s3_handoff_last", second.OperationID, 0)
	var lastDeleted bool
	if err := fixture.db.QueryRow(ctx, `select exists(select 1 from record_platform_internal.s3_purge_targets where operation_id=$1 and adapter='record_attachments' and blob_key=$2 and object_version=$3 and sha256_digest=$4 and size_bytes=$5 and state='completed' and outcome='deleted' and octet_length(receipt_digest)=32) and exists(select 1 from public.record_purge_operations where operation_id=$1 and operation_state='online_purged' and completed_at is not null and octet_length(receipt_digest)=32)`, second.OperationID, records.Shared.Key, records.Shared.VersionID, records.Shared.SHA256[:], records.Shared.SizeBytes).Scan(&lastDeleted); err != nil || !lastDeleted {
		t.Fatalf("last owner did not delete shared target: %v", err)
	}
	quotaLast := v2DispatchQuota(t, ctx, fixture)
	if quotaLast.logical != 0 || quotaLast.reserved != 0 || quotaLast.physical != 0 {
		t.Fatalf("last deletion did not clear quota: %+v", quotaLast)
	}
	if after := s3HandoffTerminalSnapshot(t, ctx, fixture, first.OperationID); after != firstSnapshot {
		t.Fatal("last owner changed first terminal receipts")
	}
	check(t, "after_last")
	expected := first
	expected.State = recorddeletion.DeletionStateOnlinePurged
	copy(expected.ReceiptDigest[:], firstDigest)
	requestsBeforeReplay := f.S3RequestCount()
	replayed, err := newS3PhysicalIssuer(t, ctx, f).Execute(ctx, firstRequest)
	if err != nil || replayed != expected {
		t.Fatalf("first terminal replay after handoff: %v", err)
	}
	if after := f.S3RequestCount(); after != requestsBeforeReplay {
		t.Fatal("handoff terminal replay issued S3 requests")
	}
	if after := s3HandoffTerminalSnapshot(t, ctx, fixture, first.OperationID); after != firstSnapshot {
		t.Fatal("first terminal replay changed receipts")
	}
	if after := v2DispatchQuota(t, ctx, fixture); after != quotaLast {
		t.Fatalf("handoff replay changed quota: %+v", after)
	}
	check(t, "replay")
}

func s3HandoffTerminalSnapshot(t *testing.T, ctx context.Context, fixture recordPlatformPostgresFixture, operationID string) string {
	t.Helper()
	var operation string
	if err := fixture.db.QueryRow(ctx, `select to_jsonb(o)::text from public.record_purge_operations o where operation_id=$1`, operationID).Scan(&operation); err != nil {
		t.Fatal(err)
	}
	result := operation + s3PhysicalInventorySnapshot(t, ctx, fixture, operationID)
	for _, table := range []string{"record_core_purge_receipts", "attachment_purge_receipts", "evidence_purge_receipts", "record_markdown_client_purge_receipts", "record_search_purge_receipts", "record_activity_purge_receipts", "record_comparison_purge_receipts", "record_collaboration_purge_receipts", "record_portability_purge_receipts"} {
		var value string
		if err := fixture.db.QueryRow(ctx, `select coalesce(jsonb_agg(to_jsonb(r) order by to_jsonb(r)::text),'[]'::jsonb)::text from public.`+table+` r where operation_id=$1`, operationID).Scan(&value); err != nil {
			t.Fatal(err)
		}
		result += value
	}
	return result
}

// ExerciseS3UnresolvedAttachment proves a deleted temporary version does not
// discharge the capability associated with its presigned upload key.
func ExerciseS3UnresolvedAttachment(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, records S3PhysicalRecords, portability func(*PostgresRecordDeletionRepository) (recorddeletion.Adapter, error)) {
	t.Helper()
	if ctx == nil || ctx.Err() != nil || f == nil || f.s3Blob == nil || f.S3RequestCount == nil || portability == nil || records.Exclusive.Validate() != nil {
		t.Fatal("unresolved S3 attachment fixture is incomplete")
	}
	fixture := f.Data.platform
	var unresolved bool
	if err := fixture.db.QueryRow(ctx, `select exists(select 1 from public.attachment_uploads u join public.record_attachments a using(attachment_id) where a.record_id=$1 and u.temporary_object_key is not null and u.temporary_object_version is not null and u.temporary_object_deleted_at is not null)`, records.RecordID).Scan(&unresolved); err != nil || !unresolved {
		t.Fatalf("deleted temporary version and capability not present: %v", err)
	}
	issuer := newS3PhysicalIssuer(t, ctx, f)
	before := s3LegacyIssuerSnapshot(t, ctx, fixture, records.RecordID)
	quotaBefore, requestsBefore := v2DispatchQuota(t, ctx, fixture), f.S3RequestCount()
	_, err := issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: records.Actor, RecordID: records.RecordID})
	var pgErr *pgconn.PgError
	if !errors.Is(err, recorddeletion.ErrDeletionSafetyUnavailable) && (!errors.As(err, &pgErr) || pgErr.Code != "55000" || pgErr.Message != "legacy S3 upload closure unresolved") {
		t.Fatalf("unresolved legacy upload preview was not denied: %v", err)
	}
	if after := s3LegacyIssuerSnapshot(t, ctx, fixture, records.RecordID); after != before {
		t.Fatal("rejected legacy issuer changed deletion or attachment state")
	}
	if after := v2DispatchQuota(t, ctx, fixture); after != quotaBefore || f.S3RequestCount() != requestsBefore {
		t.Fatal("rejected legacy issuer changed quota or issued S3 requests")
	}
}

func s3LegacyIssuerSnapshot(t *testing.T, ctx context.Context, fixture recordPlatformPostgresFixture, recordID string) string {
	t.Helper()
	var snapshot string
	if err := fixture.db.QueryRow(ctx, `select jsonb_build_array(
		(select to_jsonb(r) from public.records r where record_id=$1),
		(select coalesce(jsonb_agg(to_jsonb(a) order by attachment_id),'[]'::jsonb) from public.record_attachments a where record_id=$1),
		(select coalesce(jsonb_agg(to_jsonb(u) order by upload_id),'[]'::jsonb) from public.attachment_uploads u join public.record_attachments a using(attachment_id) where a.record_id=$1),
		(select coalesce(jsonb_agg(to_jsonb(o) order by o.operation_id),'[]'::jsonb) from public.record_purge_operations o join public.deletion_reservations r using(reservation_id) where r.object_kind='record' and r.object_id=$1),
		(select coalesce(jsonb_agg(to_jsonb(p) order by reservation_id),'[]'::jsonb) from public.record_deletion_previews p where record_id=$1),
		(select coalesce(jsonb_agg(to_jsonb(r) order by reservation_id),'[]'::jsonb) from public.deletion_reservations r where object_kind='record' and object_id=$1),
		(select count(*) from record_platform_internal.s3_purge_preparations),
		(select count(*) from record_platform_internal.s3_purge_targets),
		(select count(*) from public.attachment_purge_receipts),
		(select count(*) from public.blob_gc_deletions))::text`, recordID).Scan(&snapshot); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

// exerciseS3AlreadyIssuedUnresolvedAttachment preserves the worker refusal
// check for an operation issued before legacy evidence became visible.
func exerciseS3AlreadyIssuedUnresolvedAttachment(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, records S3PhysicalRecords, portability func(*PostgresRecordDeletionRepository) (recorddeletion.Adapter, error), preview recorddeletion.IssuerPreviewResult, issuer *PostgresRecordDeletionIssuer) {
	t.Helper()
	fixture := f.Data.platform
	token, err := recordplatform.ParseDeletionRequestTokenTransportV1(preview.Token.Transport())
	if err != nil {
		t.Fatal(err)
	}
	operation, err := issuer.Execute(ctx, recorddeletion.ExecuteRequest{Actor: records.Actor, RecordID: records.RecordID, ReservationID: preview.ReservationID, Token: token, ReasonCode: recorddeletion.DeletionReasonUserConfirmed})
	if err != nil || operation.Validate() != nil || operation.State != recorddeletion.DeletionStateOnlinePurging {
		t.Fatalf("issue unresolved upload deletion: %v", err)
	}
	var expiry time.Time
	if err := fixture.db.QueryRow(ctx, `select owner_expires_at from public.record_purge_operations where operation_id=$1`, operation.OperationID).Scan(&expiry); err != nil {
		t.Fatal(err)
	}
	waitServingTestFenceExpired(t, ctx, fixture, expiry)
	f.Data.RefreshHeartbeat()
	workerRepo := NewPostgresRecordDeletionRepository(f.Worker, f.WorkerGate)
	attachmentRepo := NewPostgresAttachmentRepository(f.Worker)
	if err := attachmentRepo.ConfigureDeletionWorkerAdmission(f.WorkerGate); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureS3DeletionV2(attachmentRepo, workerRepo, f.s3Blob); err != nil {
		t.Fatal(err)
	}
	_ = newS3PhysicalRegistry(t, f, attachmentRepo, workerRepo, portability)
	claim, err := workerRepo.ClaimV2DeletionWork(ctx, recorddeletion.DeletionWorkClaimInput{OwnerID: "s3_unresolved_worker", OwnerLeaseDuration: time.Minute})
	if err != nil || claim == nil || claim.Validate() != nil {
		t.Fatalf("claim unresolved upload deletion: %v", err)
	}
	target := recorddeletion.PurgeTarget{Operation: claim.Operation, OwnerClaim: recorddeletion.OperationOwnerClaim{OperationID: claim.Operation.OperationID, Owner: claim.Owner}}
	before := capabilityReplaySnapshot(t, ctx, fixture, records.RecordID, preview.ReservationID, operation.OperationID)
	physicalBefore := s3PhysicalInventorySnapshot(t, ctx, fixture, operation.OperationID)
	quotaBefore := v2DispatchQuota(t, ctx, fixture)
	requestsBefore := f.S3RequestCount()
	_, err = attachmentRepo.PurgeRecordAttachments(ctx, attachments.AttachmentDeletionCommand{PurgeTarget: target, SurfaceDigest: recorddeletion.RecordAttachmentsSurfaceDigest()})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55000" || (pgErr.Message != "attachment writer or workspace closure unresolved" && pgErr.Message != "legacy S3 upload closure unresolved") {
		t.Fatalf("unresolved upload was not denied at attachment preparation: %v", err)
	}
	if after := f.S3RequestCount(); after != requestsBefore {
		t.Fatalf("unresolved upload issued S3 requests: before=%d after=%d", requestsBefore, after)
	}
	if after := capabilityReplaySnapshot(t, ctx, fixture, records.RecordID, preview.ReservationID, operation.OperationID); after != before {
		t.Fatal("unresolved upload changed durable deletion state")
	}
	if after := s3PhysicalInventorySnapshot(t, ctx, fixture, operation.OperationID); after != physicalBefore {
		t.Fatal("unresolved upload created an S3 preparation or target")
	}
	if after := v2DispatchQuota(t, ctx, fixture); after != quotaBefore {
		t.Fatalf("unresolved upload changed quota: before=%+v after=%+v", quotaBefore, after)
	}
	var clean bool
	if err := fixture.db.QueryRow(ctx, `select not exists(select 1 from record_platform_internal.s3_purge_preparations where operation_id=$1 and adapter='record_attachments') and not exists(select 1 from record_platform_internal.s3_purge_targets where operation_id=$1 and adapter='record_attachments') and not exists(select 1 from public.attachment_purge_receipts where operation_id=$1) and not exists(select 1 from public.blob_gc_deletions where operation_id=$1)`, operation.OperationID).Scan(&clean); err != nil || !clean {
		t.Fatalf("unresolved upload left dispatch or settlement: %v", err)
	}
}

func s3PhysicalInventorySnapshot(t *testing.T, ctx context.Context, fixture recordPlatformPostgresFixture, operationID string) string {
	t.Helper()
	var snapshot string
	if err := fixture.db.QueryRow(ctx, `select jsonb_build_array(
		(select coalesce(jsonb_agg(to_jsonb(p) order by p.adapter),'[]'::jsonb) from record_platform_internal.s3_purge_preparations p where p.operation_id=$1),
		(select coalesce(jsonb_agg(to_jsonb(x) order by x.adapter,x.blob_key,x.object_version),'[]'::jsonb) from record_platform_internal.s3_purge_targets x where x.operation_id=$1))::text`, operationID).Scan(&snapshot); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func assertS3PhysicalReceipts(t *testing.T, ctx context.Context, fixture recordPlatformPostgresFixture, operationID string, records S3PhysicalRecords, export attachments.ObjectVersion, direct ...bool) {
	t.Helper()
	exclusiveOutcome, exclusiveAttempt := "already_absent", int64(2)
	if len(direct) != 0 && direct[0] {
		exclusiveOutcome, exclusiveAttempt = "deleted", 1
	}
	for _, expected := range []struct {
		adapter    string
		object     attachments.ObjectVersion
		outcome    string
		minAttempt int64
	}{
		{"record_attachments", records.Exclusive, exclusiveOutcome, exclusiveAttempt},
		{"record_attachments", records.Shared, "retained_referenced", 0},
		{"record_portability", export, "deleted", 1},
	} {
		var ok bool
		err := fixture.db.QueryRow(ctx, `select exists(select 1 from record_platform_internal.s3_purge_targets where operation_id=$1 and adapter=$2 and blob_key=$3 and object_version=$4 and sha256_digest=$5 and size_bytes=$6 and state='completed' and outcome=$7 and attempt >= $8 and octet_length(receipt_digest)=32 and completed_at is not null)`, operationID, expected.adapter, expected.object.Key, expected.object.VersionID, expected.object.SHA256[:], expected.object.SizeBytes, expected.outcome, expected.minAttempt).Scan(&ok)
		if err != nil || !ok {
			t.Fatalf("missing exact %s receipt for %s: %v", expected.adapter, expected.object.Key, err)
		}
	}
	var terminal bool
	if err := fixture.db.QueryRow(ctx, `select not exists(select 1 from record_platform_internal.s3_purge_targets where operation_id=$1 and (state<>'completed' or octet_length(receipt_digest)<>32)) and (select count(*) from record_platform_internal.s3_purge_preparations where operation_id=$1)=2 and (select count(*) from record_platform_internal.s3_purge_targets where operation_id=$1 and adapter='record_portability')=1 and exists(select 1 from public.records where record_id=$2) and not exists(select 1 from public.records where record_id=$3)`, operationID, records.NeighborID, records.RecordID).Scan(&terminal); err != nil || !terminal {
		t.Fatalf("physical inventory or neighbor not terminal: %v", err)
	}
	var coreAt time.Time
	if err := fixture.db.QueryRow(ctx, `select verified_absent_at from public.record_core_purge_receipts where operation_id=$1 and octet_length(receipt_digest)=32`, operationID).Scan(&coreAt); err != nil {
		t.Fatalf("core receipt: %v", err)
	}
	for _, table := range []string{"attachment_purge_receipts", "record_markdown_client_purge_receipts", "record_search_purge_receipts", "record_activity_purge_receipts", "record_comparison_purge_receipts", "record_collaboration_purge_receipts", "record_portability_purge_receipts"} {
		var valid bool
		if err := fixture.db.QueryRow(ctx, `select count(*)>0 and bool_and(octet_length(receipt_digest)=32 and verified_absent_at<=$2) from public.`+table+` where operation_id=$1`, operationID, coreAt).Scan(&valid); err != nil || !valid {
			t.Fatalf("invalid %s receipt: %v", table, err)
		}
	}
	var attachmentSurfaces int
	var evidenceValid bool
	if err := fixture.db.QueryRow(ctx, `select (select count(distinct surface_kind) from public.attachment_purge_receipts where operation_id=$1 and surface_kind in ('logical_attachment','upload_part','blob_object')), exists(select 1 from public.evidence_purge_receipts where operation_id=$1 and surface_kind='record_evidence' and octet_length(receipt_digest)=32 and completed_at<=$2)`, operationID, coreAt).Scan(&attachmentSurfaces, &evidenceValid); err != nil || attachmentSurfaces != 3 || !evidenceValid {
		t.Fatalf("incomplete attachment or evidence receipts: %v", err)
	}
}

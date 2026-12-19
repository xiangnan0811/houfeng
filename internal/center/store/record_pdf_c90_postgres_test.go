//go:build linux

package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"houfeng/internal/center/activity"
	"houfeng/internal/center/attachments"
	"houfeng/internal/center/evidence"
	"houfeng/internal/center/platformmigrate"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordcollaboration"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/records"
	"houfeng/internal/center/recordsearch"
	storemigrate "houfeng/internal/center/store/migrate"
)

func TestPostgresIntegrationC90CapabilityFixture(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	f := newC90RecordTrashFixture(t, ctx)
	for _, phase := range []string{"missing_wiring", "wired_worker_offline", "live_worker_ready"} {
		f.CheckReadiness(t, ctx, phase)
	}
}

// The external package supplies the actual portability consumer, avoiding an
// import cycle between store and portability.
type c90PDFExport func(*testing.T, context.Context, ImportAttachmentGCFixture, recordauth.ActorScope, string, string)

type c90InterruptedPurger struct{}

func (c90InterruptedPurger) PurgeOnline(context.Context, recorddeletion.PurgeTarget) (recorddeletion.OnlinePurgeReceipt, error) {
	return recorddeletion.OnlinePurgeReceipt{}, errors.New("test interruption after worker claim")
}

type c90ObservedPurger struct {
	inner      recorddeletion.DeletionOnlinePurger
	operation  string
	generation uint64
}

func (p *c90ObservedPurger) PurgeOnline(ctx context.Context, target recorddeletion.PurgeTarget) (recorddeletion.OnlinePurgeReceipt, error) {
	p.operation = target.Operation.OperationID
	p.generation = target.OwnerClaim.Owner.Generation
	return p.inner.PurgeOnline(ctx, target)
}

// Inject at the durable return boundary, after the managed writer has linked
// real bytes and returned their physical version. The failed variant persists
// a failed return; the lost variant leaves the dispatched attempt unreturned.
// The writer's temporary inode and content identity are established normally.
type c90WriteReturnFault struct {
	attachments.ManagedWriteRepository
	lost       bool
	obligation string
	version    string
}

func (f *c90WriteReturnFault) RecordWriteReturn(ctx context.Context, request attachments.WriteReturn) (attachments.WriteObligation, error) {
	if request.Version == nil {
		return attachments.WriteObligation{}, errors.New("test: writer did not materialize a version")
	}
	f.obligation, f.version = request.ObligationID, *request.Version
	if f.lost {
		return attachments.WriteObligation{}, errors.New("test: return lost after materialization")
	}
	request.Outcome = "failed"
	return f.ManagedWriteRepository.RecordWriteReturn(ctx, request)
}

func c90PDFError(t *testing.T, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55000" || pgErr.Message != "PDF workspace cleanup evidence unavailable" {
		t.Fatalf("expected unavailable PDF cleanup evidence, got %v", err)
	}
}

// RunC90PDFCleanup exercises C89 -> C90 continuity as well as new C90
// issuances using the restricted worker and actual managed local filesystem.
func RunC90PDFCleanup(t *testing.T, export c90PDFExport, portabilityAdapter func(*PostgresRecordDeletionRepository) (recorddeletion.Adapter, error)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	f := newC89RecordTrashFixture(t, ctx)
	data := f.Data
	actor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: "usr_aaaaaaaaaaaaaaaaaaaaaaaa", Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault})
	if err != nil {
		t.Fatal(err)
	}
	data.Writer, err = attachments.NewManagedBlobWriter(f.localBlob, attachments.BackendKindLocal, NewPostgresLocalBlobRepository(data.Runtime, nil, nil))
	if err != nil {
		t.Fatal(err)
	}
	birth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(data.Runtime, data.Gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	issuer, err := NewGuardedRecordDeletionIssuer(NewPostgresRecordDeletionRepository(data.Runtime, data.Gate), recordsPostgresActiveDeletionDeployment(t, ctx, data.platform), birth, recorddeletion.UnavailableDeletionBackupInventorySource{}, recorddeletion.ServiceOptions{OwnerID: "c90_pdf_issuer", OwnerLeaseDuration: time.Second}, &guardedIssuerTestReadiness{identity: [32]byte{1}})
	if err != nil {
		t.Fatal(err)
	}
	revisions := newRevisionMutationAdmittedRepository(t, data)
	create := func(key string) records.RevisionCommitResult {
		t.Helper()
		result, err := revisions.CommitRevision(ctx, revisionBirthBatchCommandForActor(t, ctx, data, recordsPostgresCompleteRevisionInput(t, key), key, actor))
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	issue := func(recordID string) (recorddeletion.ExecuteRequest, recorddeletion.DeletionOperation) {
		t.Helper()
		preview, err := issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: recordID})
		if err != nil {
			t.Fatalf("preview: %v", err)
		}
		token, err := recordplatform.ParseDeletionRequestTokenTransportV1(preview.Token.Transport())
		if err != nil {
			t.Fatal(err)
		}
		req := recorddeletion.ExecuteRequest{Actor: actor, RecordID: recordID, ReservationID: preview.ReservationID, Token: token, ReasonCode: recorddeletion.DeletionReasonUserConfirmed}
		op, err := issuer.Execute(ctx, req)
		if err != nil {
			t.Fatalf("issue: %v", err)
		}
		return req, op
	}
	// An already-issued C89 operation must retain its identity on upgrade.
	pending := create("c90-pending")
	export(t, ctx, data, actor, pending.RecordID, "pdf_preview")
	pendingReq, pendingOp := issue(pending.RecordID)

	type interruptedExport struct {
		mode       string
		request    recorddeletion.ExecuteRequest
		operation  recorddeletion.DeletionOperation
		survivor   records.RevisionCommitResult
		object     attachments.ObjectVersion
		obligation string
	}
	var interruptedExports []interruptedExport
	for _, mode := range []string{"failed", "lost"} {
		data.RefreshHeartbeat()
		record := create("c90-interrupted-" + mode)
		export(t, ctx, data, actor, record.RecordID, "pdf_preview_interrupted")
		var job string
		var generation int64
		if err := data.platform.db.QueryRow(ctx, `update public.record_export_jobs set job_state='staging' where record_id=$1 returning export_job_id,lock_version`, record.RecordID).Scan(&job, &generation); err != nil {
			t.Fatal(err)
		}
		body := []byte("%PDF-1.4\ninterrupted " + mode + " creator\n%%EOF\n")
		digest := sha256.Sum256(body)
		fault := &c90WriteReturnFault{ManagedWriteRepository: NewPostgresLocalBlobRepository(data.Runtime, nil, nil), lost: mode == "lost"}
		faultWriter, err := attachments.NewManagedBlobWriter(f.localBlob, attachments.BackendKindLocal, fault)
		if err != nil {
			t.Fatal(err)
		}
		_, err = faultWriter.Put(ctx, attachments.WriteRequest{ProjectID: "default", Origin: attachments.WriteOrigin{Kind: "export_artifact", ID: job, Generation: generation}, Content: attachments.PutRequest{ExpectedSHA256: digest, ExpectedSizeBytes: int64(len(body))}}, bytes.NewReader(body))
		if err == nil || fault.obligation == "" || fault.version == "" {
			t.Fatalf("%s return fault did not follow materialization: %v", mode, err)
		}
		object := attachments.ObjectVersion{Key: "sha256/" + hex.EncodeToString(digest[:]), VersionID: fault.version, SHA256: digest, SizeBytes: int64(len(body))}
		if _, err := f.localBlob.Stat(ctx, object); err != nil {
			t.Fatalf("%s materialized object missing: %v", mode, err)
		}
		var recorded bool
		if err := data.platform.db.QueryRow(ctx, `select dispatched_at is not null and temporary_inode is not null and case when $2 then outcome='registered' and returned_at is null and object_version is null else outcome='failed' and returned_at is not null and object_version=$3 and (convert_from(return_command,'UTF8')::jsonb)->>'version'=$3 end from public.record_write_obligations where obligation_id=$1`, fault.obligation, mode == "lost", fault.version).Scan(&recorded); err != nil || !recorded {
			t.Fatalf("%s return provenance recorded=%t: %v", mode, recorded, err)
		}
		if mode == "failed" {
			if _, err := data.platform.db.Exec(ctx, `update public.record_export_jobs set job_state='failed' where export_job_id=$1`, job); err != nil {
				t.Fatal(err)
			}
		}
		// A second real writer reuses the first writer's inode and publishes it
		// for another record before the C89 operation is issued.
		survivor := create("c90-interrupted-survivor-" + mode)
		export(t, ctx, data, actor, survivor.RecordID, "pdf_preview_reuse")
		var reuseJob string
		var reuseGeneration int64
		var expiry time.Time
		if err := data.platform.db.QueryRow(ctx, `update public.record_export_jobs set job_state='staging' where record_id=$1 returning export_job_id,lock_version,expires_at`, survivor.RecordID).Scan(&reuseJob, &reuseGeneration, &expiry); err != nil {
			t.Fatal(err)
		}
		reused, err := data.Writer.Put(ctx, attachments.WriteRequest{ProjectID: "default", Origin: attachments.WriteOrigin{Kind: "export_artifact", ID: reuseJob, Generation: reuseGeneration}, Content: attachments.PutRequest{ExpectedSHA256: digest, ExpectedSizeBytes: int64(len(body))}}, bytes.NewReader(body))
		if err != nil || reused.Version != object || reused.ObligationID == fault.obligation {
			t.Fatalf("%s creator reuse = %+v: %v", mode, reused, err)
		}
		payload, err := json.Marshal(map[string]any{"artifact_id": "rxa_c90reuse" + mode, "job_id": reuseJob, "kind": "pdf", "content_type": "application/pdf", "backend_kind": "local", "namespace_id": f.localBlob.Namespace().NamespaceID, "key": object.Key, "version": object.VersionID, "sha256": hex.EncodeToString(digest[:]), "size": len(body), "expires_at": expiry, "obligation_id": reused.ObligationID})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := data.Runtime.Exec(ctx, `select public.record_export_artifact_publish($1)`, payload); err != nil {
			t.Fatal(err)
		}
		if _, err := data.platform.db.Exec(ctx, `update public.record_export_jobs set job_state='published' where export_job_id=$1`, reuseJob); err != nil {
			t.Fatal(err)
		}
		req, op := issue(record.RecordID)
		interruptedExports = append(interruptedExports, interruptedExport{mode: mode, request: req, operation: op, survivor: survivor, object: object, obligation: fault.obligation})
	}
	migrator := data.platform.openDirectRolePool(t, ctx, data.platform.migrator, "c90-pdf-migrator", 1)
	tx, err := migrator.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := storemigrate.ReadOrdinaryComposeC89SnapshotInTransaction(ctx, tx)
	if err != nil || snapshot.Manifest.Head == nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("read C89 predecessor manifest: %v", err)
	}
	predecessor := snapshot.Manifest.Head.ManifestDigest
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var revision int64
	var centerBinding, processorBinding []byte
	if err := migrator.QueryRow(ctx, `select revision,center_binding,processor_binding from record_platform_internal.record_birth_launch_state where singleton`).Scan(&revision, &centerBinding, &processorBinding); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Exec(ctx, `select record_platform_internal.record_birth_launch_close($1::bigint)`, revision); err != nil {
		t.Fatal(err)
	}
	if _, err := storemigrate.ConvergeOrdinaryComposeC90(ctx, migrator, data.platform.runtime, data.platform.admin, data.platform.deletionWorker, predecessor); err != nil {
		t.Fatalf("upgrade C89 to C90: %v", err)
	}
	roles := platformmigrate.AppRoleSetV2{CenterRuntime: data.platform.runtime, PlatformAdmin: data.platform.admin, DeletionWorker: data.platform.deletionWorker, Migrator: data.platform.migrator}
	receipt, err := storemigrate.ProjectOrdinaryComposeC90MembershipV2(ctx, migrator, roles, f.activation, f.rotation, &predecessor)
	if err != nil || !bytes.Equal(receipt, f.receipt) {
		t.Fatalf("project preserved membership: %v", err)
	}
	if err := migrator.QueryRow(ctx, `select record_platform_internal.record_birth_launch_stage($1::bytea,$2::bytea,$3::name,$4::name,$5::bigint)`, centerBinding, processorBinding, data.platform.runtime, data.platform.deletionWorker, revision).Scan(&revision); err != nil {
		t.Fatalf("stage upgraded launch: %v", err)
	}
	if _, err := migrator.Exec(ctx, `select record_platform_internal.record_birth_launch_open($1::bigint)`, revision); err != nil {
		t.Fatalf("open upgraded launch: %v", err)
	}
	migrator.Close()
	f.c89, f.c90 = false, true
	if err := storemigrate.AdmitOrdinaryComposeC90Runtime(ctx, data.Runtime); err != nil {
		t.Fatalf("C90 runtime admission: %v", err)
	}
	if err := storemigrate.AdmitOrdinaryComposeC90DeletionWorker(ctx, f.Worker); err != nil {
		t.Fatalf("C90 worker admission: %v", err)
	}
	if replay, err := issuer.Execute(ctx, pendingReq); err != nil || replay.OperationID != pendingOp.OperationID {
		t.Fatalf("pending identity across upgrade: %+v %v", replay, err)
	}
	var restricted bool
	if err := f.Worker.QueryRow(ctx, `select session_user=current_user and not has_table_privilege(current_user,'public.records','SELECT')`).Scan(&restricted); err != nil || !restricted {
		t.Fatalf("worker role must not read raw records: %t %v", restricted, err)
	}
	local := NewPostgresLocalBlobRepository(f.Worker, nil, nil)
	if err := local.ConfigureDeletionWorkerAdmission(f.WorkerGate); err != nil {
		t.Fatal(err)
	}
	cleanup, err := attachments.NewLocalCleanupCoordinator(f.localBlob, local)
	if err != nil {
		t.Fatal(err)
	}
	cleanup, err = cleanup.WithWorkerEffectAdmission(local.AdmitLocalCleanupEffect)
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
	workerEvidence := NewPostgresEvidenceRepository(f.Worker, f.WorkerGate, nil)
	comparison, err := NewPostgresComparisonDeletionStore(NewPostgresEvidenceRepository(data.Runtime, data.Gate, nil), workerEvidence)
	if err != nil {
		t.Fatal(err)
	}
	var adapters []recorddeletion.Adapter
	add := func(a recorddeletion.Adapter, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		adapters = append(adapters, a)
	}
	add(recorddeletion.NewCoreAdapter(workerRepo))
	add(attachments.NewDeletionAdapter(attachmentRepo))
	add(evidence.NewDeletionAdapter(workerEvidence))
	add(recorddeletion.NewMarkdownClientAdapter(workerRepo))
	add(recordsearch.NewDeletionAdapter(workerRepo))
	add(activity.NewDeletionAdapter(workerRepo))
	add(recorddeletion.NewComparisonAdapter(comparison))
	add(recordcollaboration.NewDeletionAdapter(workerRepo))
	add(portabilityAdapter(workerRepo))
	registry, err := recorddeletion.NewRegistry(adapters)
	if err != nil {
		t.Fatal(err)
	}
	purger := recorddeletion.NewRegistryPurger(registry)
	worker := recorddeletion.NewV2DeletionWorker(workerRepo, purger, recorddeletion.DeletionWorkerOptions{OwnerID: "c90_pdf_worker", OwnerLeaseDuration: time.Minute})
	waitOwner := func(operation string) int64 {
		t.Helper()
		var expiry time.Time
		var generation int64
		if err := data.platform.db.QueryRow(ctx, `select owner_expires_at,owner_generation from public.record_purge_operations where operation_id=$1`, operation).Scan(&expiry, &generation); err != nil {
			t.Fatal(err)
		}
		waitServingTestFenceExpired(t, ctx, data.platform, expiry)
		data.RefreshHeartbeat()
		return generation
	}
	waitOwner(pendingOp.OperationID)
	interrupted := recorddeletion.NewV2DeletionWorker(workerRepo, c90InterruptedPurger{}, recorddeletion.DeletionWorkerOptions{OwnerID: "c90_interrupted", OwnerLeaseDuration: time.Second})
	if err := interrupted.RunOnce(ctx); err == nil || err.Error() != "test interruption after worker claim" {
		t.Fatalf("interrupted claim: %v", err)
	}
	generation := waitOwner(pendingOp.OperationID)
	observed := &c90ObservedPurger{inner: purger}
	takeover := recorddeletion.NewV2DeletionWorker(workerRepo, observed, recorddeletion.DeletionWorkerOptions{OwnerID: "c90_pdf_takeover", OwnerLeaseDuration: time.Minute})
	if err := takeover.RunOnce(ctx); err != nil {
		t.Fatalf("takeover pending C89 operation: %v", err)
	}
	if observed.operation != pendingOp.OperationID || observed.generation <= uint64(generation) {
		t.Fatalf("takeover operation=%q generation %d -> %d", observed.operation, generation, observed.generation)
	}
	if replay, err := issuer.Execute(ctx, pendingReq); err != nil || replay.OperationID != pendingOp.OperationID || replay.State != recorddeletion.DeletionStateOnlinePurged {
		t.Fatalf("pending terminal replay: %+v %v", replay, err)
	}

	// Both C89 operations must continue under C90, settle the original write
	// obligation and retain bytes used by the separate published export.
	for _, item := range interruptedExports {
		waitOwner(item.operation.OperationID)
		if err := worker.RunOnce(ctx); err != nil {
			t.Fatalf("%s interrupted C89 operation: %v", item.mode, err)
		}
		var settled bool
		if err := data.platform.db.QueryRow(ctx, `select o.operation_state='online_purged' and exists(select 1 from public.record_portability_purge_receipts where operation_id=o.operation_id) and exists(select 1 from public.record_write_obligations w where w.obligation_id=$2 and w.operation_id=o.operation_id and w.cleanup_completed_at is not null) from public.record_purge_operations o where o.operation_id=$1`, item.operation.OperationID, item.obligation).Scan(&settled); err != nil || !settled {
			t.Fatalf("%s interrupted operation settled=%t: %v", item.mode, settled, err)
		}
		if replay, err := issuer.Execute(ctx, item.request); err != nil || replay.OperationID != item.operation.OperationID || replay.State != recorddeletion.DeletionStateOnlinePurged {
			t.Fatalf("%s interrupted terminal replay: %+v %v", item.mode, replay, err)
		}
		if _, err := f.localBlob.Stat(ctx, item.object); err != nil {
			t.Fatalf("%s interrupted creator removed reused bytes: %v", item.mode, err)
		}
	}
	// A new C90 issuer must accept the published survivor's verified reuse;
	// its last-owner cleanup removes the shared physical object.
	for _, item := range interruptedExports {
		req, op := issue(item.survivor.RecordID)
		waitOwner(op.OperationID)
		if err := worker.RunOnce(ctx); err != nil {
			t.Fatalf("%s reused export cleanup: %v", item.mode, err)
		}
		if replay, err := issuer.Execute(ctx, req); err != nil || replay.OperationID != op.OperationID || replay.State != recorddeletion.DeletionStateOnlinePurged {
			t.Fatalf("%s reused export terminal replay: %+v %v", item.mode, replay, err)
		}
		if _, err := f.localBlob.Stat(ctx, item.object); !errors.Is(err, attachments.ErrBlobNotFound) {
			t.Fatalf("%s reused export bytes remain: %v", item.mode, err)
		}
	}

	// Keep an independently published export to detect accidental cross-record cleanup.
	survivor := create("c90-survivor")
	export(t, ctx, data, actor, survivor.RecordID, "pdf_published_survivor")
	artifact := func(recordID string) (attachments.ObjectVersion, bool) {
		t.Helper()
		var result attachments.ObjectVersion
		var digest []byte
		err := data.platform.db.QueryRow(ctx, `select blob_key,object_version_id,sha256,byte_size from public.record_export_artifacts a join public.record_export_jobs j using(export_job_id) where j.record_id=$1`, recordID).Scan(&result.Key, &result.VersionID, &digest, &result.SizeBytes)
		if errors.Is(err, pgx.ErrNoRows) {
			return result, false
		}
		if err != nil {
			t.Fatal(err)
		}
		copy(result.SHA256[:], digest)
		return result, true
	}
	survivorObject, ok := artifact(survivor.RecordID)
	if !ok {
		t.Fatal("survivor artifact missing")
	}
	for _, scenario := range []string{"pdf_preview", "pdf_published", "pdf_revoked", "pdf_staging", "pdf_staging_obligation", "pdf_expired", "markdown_published", "archive_published"} {
		data.RefreshHeartbeat()
		record := create("c90-" + scenario)
		export(t, ctx, data, actor, record.RecordID, scenario)
		object, hasArtifact := artifact(record.RecordID)
		if hasArtifact {
			if _, err := f.localBlob.Stat(ctx, object); err != nil {
				t.Fatalf("artifact absent before deletion: %v", err)
			}
		}
		if scenario == "pdf_staging" || scenario == "pdf_staging_obligation" {
			var job string
			var generation int64
			if err := data.platform.db.QueryRow(ctx, `update public.record_export_jobs set job_state='staging' where record_id=$1 returning export_job_id,lock_version`, record.RecordID).Scan(&job, &generation); err != nil {
				t.Fatal(err)
			}
			if scenario == "pdf_staging_obligation" {
				body := []byte("unpublished PDF staging bytes")
				digest := sha256.Sum256(body)
				written, err := data.Writer.Put(ctx, attachments.WriteRequest{ProjectID: "default", Origin: attachments.WriteOrigin{Kind: "export_artifact", ID: job, Generation: generation}, Content: attachments.PutRequest{ExpectedSHA256: digest, ExpectedSizeBytes: int64(len(body))}}, bytes.NewReader(body))
				if err != nil {
					t.Fatalf("stage managed export: %v", err)
				}
				object, hasArtifact = written.Version, true
				if _, err := f.localBlob.Stat(ctx, object); err != nil {
					t.Fatalf("staged bytes absent: %v", err)
				}
			}
		} else if scenario == "pdf_expired" {
			if _, err := data.platform.db.Exec(ctx, `update public.record_export_jobs set job_state='expired',created_at=clock_timestamp()-interval '2 hours',expires_at=clock_timestamp()-interval '1 hour' where record_id=$1`, record.RecordID); err != nil {
				t.Fatal(err)
			}
		}
		req, op := issue(record.RecordID)
		waitOwner(op.OperationID)
		if err := worker.RunOnce(ctx); err != nil {
			t.Fatalf("purge %s: %v", scenario, err)
		}
		var state string
		var root, gate, receipt bool
		var jobs, artifacts int
		err := data.platform.db.QueryRow(ctx, `select o.operation_state,exists(select 1 from public.records where record_id=$2),exists(select 1 from public.record_deletion_gates where operation_id=$1),exists(select 1 from public.record_portability_purge_receipts where operation_id=$1),(select count(*) from public.record_export_jobs where record_id=$2),(select count(*) from public.record_export_artifacts a join public.record_export_jobs j using(export_job_id) where j.record_id=$2) from public.record_purge_operations o where o.operation_id=$1`, op.OperationID, record.RecordID).Scan(&state, &root, &gate, &receipt, &jobs, &artifacts)
		if err != nil || state != "online_purged" || root || !gate || !receipt || jobs != 0 || artifacts != 0 {
			t.Fatalf("terminal state=%s root=%t gate=%t receipt=%t jobs=%d artifacts=%d: %v", state, root, gate, receipt, jobs, artifacts, err)
		}
		if hasArtifact {
			if _, err := f.localBlob.Stat(ctx, object); !errors.Is(err, attachments.ErrBlobNotFound) {
				t.Fatalf("export bytes remain: %v", err)
			}
		}
		before := capabilityReplaySnapshot(t, ctx, data.platform, record.RecordID, req.ReservationID, op.OperationID)
		if replay, err := issuer.Execute(ctx, req); err != nil || replay.OperationID != op.OperationID || replay.State != recorddeletion.DeletionStateOnlinePurged {
			t.Fatalf("terminal replay: %+v %v", replay, err)
		}
		if after := capabilityReplaySnapshot(t, ctx, data.platform, record.RecordID, req.ReservationID, op.OperationID); after != before {
			t.Fatal("terminal replay changed durable state")
		}
		if _, err := f.localBlob.Stat(ctx, survivorObject); err != nil {
			t.Fatalf("unrelated artifact lost: %v", err)
		}
	}

	// Two independently owned exports can share the same managed object. The
	// first deletion must retain the bytes until the final owner is purged.
	sharedBody := []byte("%PDF-1.4\nshared c90 export bytes\n%%EOF\n")
	sharedDigest := sha256.Sum256(sharedBody)
	stageShared := func(suffix string) (records.RevisionCommitResult, attachments.ObjectVersion) {
		t.Helper()
		record := create("c90-shared-" + suffix)
		export(t, ctx, data, actor, record.RecordID, "pdf_preview_shared")
		var job string
		var generation int64
		var expiry time.Time
		if err := data.platform.db.QueryRow(ctx, `update public.record_export_jobs set job_state='staging' where record_id=$1 returning export_job_id,lock_version,expires_at`, record.RecordID).Scan(&job, &generation, &expiry); err != nil {
			t.Fatal(err)
		}
		written, err := data.Writer.Put(ctx, attachments.WriteRequest{ProjectID: "default", Origin: attachments.WriteOrigin{Kind: "export_artifact", ID: job, Generation: generation}, Content: attachments.PutRequest{ExpectedSHA256: sharedDigest, ExpectedSizeBytes: int64(len(sharedBody))}}, bytes.NewReader(sharedBody))
		if err != nil {
			t.Fatal(err)
		}
		payload, err := json.Marshal(map[string]any{"artifact_id": "rxa_c90shared" + suffix, "job_id": job, "kind": "pdf", "content_type": "application/pdf", "backend_kind": "local", "namespace_id": f.localBlob.Namespace().NamespaceID, "key": written.Version.Key, "version": written.Version.VersionID, "sha256": hex.EncodeToString(sharedDigest[:]), "size": len(sharedBody), "expires_at": expiry, "obligation_id": written.ObligationID})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := data.Runtime.Exec(ctx, `select public.record_export_artifact_publish($1)`, payload); err != nil {
			t.Fatal(err)
		}
		if _, err := data.platform.db.Exec(ctx, `update public.record_export_jobs set job_state='published' where export_job_id=$1`, job); err != nil {
			t.Fatal(err)
		}
		return record, written.Version
	}
	sharedFirst, sharedObject := stageShared("first")
	sharedLast, sharedLastObject := stageShared("last")
	if sharedObject.Key != sharedLastObject.Key {
		t.Fatal("shared fixture did not use the same content key")
	}
	_, firstOp := issue(sharedFirst.RecordID)
	waitOwner(firstOp.OperationID)
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("purge first shared owner: %v", err)
	}
	if _, err := f.localBlob.Stat(ctx, sharedLastObject); err != nil {
		t.Fatalf("first purge removed shared PDF: %v", err)
	}
	_, lastOp := issue(sharedLast.RecordID)
	waitOwner(lastOp.OperationID)
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("purge final shared owner: %v", err)
	}
	if _, err := f.localBlob.Stat(ctx, sharedLastObject); !errors.Is(err, attachments.ErrBlobNotFound) {
		t.Fatalf("last purge retained shared PDF: %v", err)
	}

	// A legacy artifact without provenance must fail before creating a gate.
	unsafe := create("c90-unsafe")
	export(t, ctx, data, actor, unsafe.RecordID, "pdf_preview")
	if _, err := data.platform.db.Exec(ctx, `insert into public.record_export_artifacts(export_artifact_id,export_job_id,artifact_kind,content_type,backend_kind,blob_key,sha256,byte_size,expires_at) select 'rxa_c90unsafe',export_job_id,'pdf','application/pdf','local','legacy/c90.pdf',request_fingerprint,1,expires_at from public.record_export_jobs where record_id=$1`, unsafe.RecordID); err != nil {
		t.Fatal(err)
	}
	_, err = issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: unsafe.RecordID})
	c90PDFError(t, err)
	assertNoGate := func(id string) {
		t.Helper()
		var gate, operation bool
		if err := data.platform.db.QueryRow(ctx, `select exists(select 1 from public.record_deletion_gates where record_id=$1),exists(select 1 from public.record_purge_operations o join public.deletion_reservations r using(reservation_id) where r.object_id=$1)`, id).Scan(&gate, &operation); err != nil || gate || operation {
			t.Fatalf("unsafe record fenced: gate=%t operation=%t error=%v", gate, operation, err)
		}
	}
	assertNoGate(unsafe.RecordID)

	// The file is real, but another export's obligation is not its proof.
	foreign := create("c90-foreign-evidence")
	export(t, ctx, data, actor, foreign.RecordID, "pdf_published_foreign")
	var originalObligation, foreignObligation string
	if err := data.platform.db.QueryRow(ctx, `select obligation_id from public.record_export_artifacts a join public.record_export_jobs j using(export_job_id) where j.record_id=$1`, survivor.RecordID).Scan(&originalObligation); err != nil {
		t.Fatal(err)
	}
	if err := data.platform.db.QueryRow(ctx, `select obligation_id from public.record_export_artifacts a join public.record_export_jobs j using(export_job_id) where j.record_id=$1`, foreign.RecordID).Scan(&foreignObligation); err != nil {
		t.Fatal(err)
	}
	if _, err := data.platform.db.Exec(ctx, `update public.record_export_artifacts set obligation_id=$2 where obligation_id=$1`, originalObligation, foreignObligation); err != nil {
		t.Fatal(err)
	}
	_, err = issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: survivor.RecordID})
	c90PDFError(t, err)
	assertNoGate(survivor.RecordID)
	if _, err := data.platform.db.Exec(ctx, `update public.record_export_artifacts set obligation_id=$2 where export_job_id=(select export_job_id from public.record_export_jobs where record_id=$1)`, survivor.RecordID, originalObligation); err != nil {
		t.Fatal(err)
	}

	var admittedAt time.Time
	if err := data.platform.db.QueryRow(ctx, `select admitted_at from public.local_blob_namespaces where admission_state='active'`).Scan(&admittedAt); err != nil {
		t.Fatal(err)
	}
	if _, err := data.platform.db.Exec(ctx, `update public.local_blob_namespaces set admission_state='closed',admitted_at=null where admission_state='active'`); err != nil {
		t.Fatal(err)
	}
	_, err = issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: survivor.RecordID})
	c90PDFError(t, err)
	assertNoGate(survivor.RecordID)
	if _, err := data.platform.db.Exec(ctx, `update public.local_blob_namespaces set admission_state='active',admitted_at=$1 where admission_state='closed'`, admittedAt); err != nil {
		t.Fatal(err)
	}

	// A restored namespace with a different physical incarnation cannot inherit
	// the old export's responsibility without the recovery path's evidence.
	var originalIncarnation, replacementIncarnation string
	if err := data.platform.db.QueryRow(ctx, `insert into public.local_blob_namespace_incarnations(namespace_id,incarnation_id,boot_id,filesystem_device,root_inode,digest_inode,locks_inode,marker_inode,owner_uid,owner_gid,marker_digest,marker_nonce) select namespace_id,gen_random_uuid(),gen_random_uuid(),filesystem_device,root_inode,digest_inode,locks_inode,marker_inode,owner_uid,owner_gid,marker_digest,gen_random_uuid() from public.local_blob_namespace_incarnations where (namespace_id,incarnation_id) in (select namespace_id,current_incarnation_id from public.local_blob_namespaces where admission_state='active') returning incarnation_id::text`).Scan(&replacementIncarnation); err != nil {
		t.Fatal(err)
	}
	if err := data.platform.db.QueryRow(ctx, `update public.local_blob_namespaces set current_incarnation_id=$1 where admission_state='active' returning (select incarnation_id::text from public.local_blob_namespace_incarnations where incarnation_id<>$1::uuid and namespace_id=public.local_blob_namespaces.namespace_id limit 1)`, replacementIncarnation).Scan(&originalIncarnation); err != nil {
		t.Fatal(err)
	}
	_, err = issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: survivor.RecordID})
	c90PDFError(t, err)
	assertNoGate(survivor.RecordID)
	if _, err := data.platform.db.Exec(ctx, `update public.local_blob_namespaces set current_incarnation_id=$1 where admission_state='active'`, originalIncarnation); err != nil {
		t.Fatal(err)
	}

	// A change after issue must also fail at the first prepare. Once the
	// evidence is restored, the same fenced operation can be taken over.
	drift := create("c90-evidence-drift")
	export(t, ctx, data, actor, drift.RecordID, "pdf_preview")
	driftReq, driftOp := issue(drift.RecordID)
	if _, err := data.platform.db.Exec(ctx, `insert into public.record_export_artifacts(export_artifact_id,export_job_id,artifact_kind,content_type,backend_kind,blob_key,sha256,byte_size,expires_at) select 'rxa_c90drift',export_job_id,'pdf','application/pdf','local','legacy/drift.pdf',request_fingerprint,1,expires_at from public.record_export_jobs where record_id=$1`, drift.RecordID); err != nil {
		t.Fatal(err)
	}
	waitOwner(driftOp.OperationID)
	driftWorker := recorddeletion.NewV2DeletionWorker(workerRepo, purger, recorddeletion.DeletionWorkerOptions{OwnerID: "c90_drift_worker", OwnerLeaseDuration: time.Second})
	c90PDFError(t, driftWorker.RunOnce(ctx))
	var prepared, root bool
	if err := data.platform.db.QueryRow(ctx, `select exists(select 1 from public.record_portability_cleanup_preparations where operation_id=$1),exists(select 1 from public.records where record_id=$2)`, driftOp.OperationID, drift.RecordID).Scan(&prepared, &root); err != nil || prepared || !root {
		t.Fatalf("unsafe preparation effects: prepared=%t root=%t error=%v", prepared, root, err)
	}
	if _, err := data.platform.db.Exec(ctx, `delete from public.record_export_artifacts where export_artifact_id='rxa_c90drift'`); err != nil {
		t.Fatal(err)
	}
	waitOwner(driftOp.OperationID)
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("resume after evidence restored: %v", err)
	}
	if replay, err := issuer.Execute(ctx, driftReq); err != nil || replay.OperationID != driftOp.OperationID || replay.State != recorddeletion.DeletionStateOnlinePurged {
		t.Fatalf("drift terminal replay: %+v %v", replay, err)
	}

	if _, err := data.platform.db.Exec(ctx, `update public.users set is_supervisor=true where user_id=$1`, actor.UserID); err != nil {
		t.Fatal(err)
	}
	status, err := NewPostgresRecordTrashPolicy(data.Runtime).Read(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := issuer.SetTrashEnabled(ctx, actor.UserID, status.Version, true, true); err != nil {
		t.Fatal(err)
	}
	lifecycle, err := records.NewRecordLifecycleService(newRecordsPostgresAuthorization(t, data.Runtime, data.Gate), revisions)
	if err != nil {
		t.Fatal(err)
	}
	trash := func(record records.RevisionCommitResult, key string) {
		t.Helper()
		_, err := lifecycle.ChangeTrashState(ctx, records.RecordTrashStateRequest{Actor: actor, RecordID: record.RecordID, CurrentRevisionID: record.RevisionID, LockVersion: record.LockVersion, AuthorizationEpoch: record.AuthorizationEpoch, TargetLifecycle: records.LifecycleTrashed, IdempotencyKey: key, IdempotencyOwnerID: "c90_pdf_policy", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
	}
	trash(unsafe, "c90-unsafe-trash")
	safePolicy := create("c90-policy-safe")
	export(t, ctx, data, actor, safePolicy.RecordID, "pdf_preview_policy")
	trash(safePolicy, "c90-policy-safe-trash")
	if _, err := data.platform.db.Exec(ctx, `update record_platform_internal.record_trash_policy_settings set first_enabled_at=clock_timestamp()-interval '100 days'`); err != nil {
		t.Fatal(err)
	}
	if _, err := data.platform.db.Exec(ctx, `update public.records set trashed_at=clock_timestamp()-interval '60 days' where record_id in ($1,$2)`, unsafe.RecordID, safePolicy.RecordID); err != nil {
		t.Fatal(err)
	}
	err = issuer.RunTrashPolicy(ctx)
	c90PDFError(t, err)
	assertNoGate(unsafe.RecordID)
	var policyOp string
	if err := data.platform.db.QueryRow(ctx, `select operation_id from record_platform_internal.record_trash_policy_bindings where record_id=$1`, safePolicy.RecordID).Scan(&policyOp); err != nil {
		t.Fatalf("safe policy issuance: %v", err)
	}
	waitOwner(policyOp)
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("safe policy purge: %v", err)
	}
	var policyState string
	if err := data.platform.db.QueryRow(ctx, `select operation_state from public.record_purge_operations where operation_id=$1`, policyOp).Scan(&policyState); err != nil || policyState != "online_purged" {
		t.Fatalf("policy terminal state %s: %v", policyState, err)
	}
	if _, err := f.localBlob.Stat(ctx, survivorObject); err != nil {
		t.Fatal(fmt.Errorf("policy sweep removed unrelated export: %w", err))
	}
}

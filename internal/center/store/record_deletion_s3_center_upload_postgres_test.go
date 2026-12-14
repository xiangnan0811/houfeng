package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/records"
)

type centerUploadBlockingReader struct {
	reader      *bytes.Reader
	started     chan struct{}
	release     chan struct{}
	blocked     bool
	releaseOnce sync.Once
}

func (reader *centerUploadBlockingReader) unblock() {
	reader.releaseOnce.Do(func() { close(reader.release) })
}

func (reader *centerUploadBlockingReader) Read(p []byte) (int, error) {
	if !reader.blocked {
		reader.blocked = true
		close(reader.started)
		<-reader.release
	}
	return reader.reader.Read(p)
}

func centerS3UploadService(t *testing.T, f *ClientCapabilityFixture, draftID string, now func() time.Time, repository attachments.UploadServiceRepository, writer attachments.BlobWriter) (*attachments.UploadService, recordauth.ActorScope, records.DraftETag) {
	t.Helper()
	actor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: recordsPostgresDraftAuthorID, Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault})
	if err != nil {
		t.Fatal(err)
	}
	drafts := NewPostgresRecordDraftRepository(f.Data.Runtime, f.Data.Gate)
	if err := drafts.ConfigureRecordMutationAuthorization(NewPostgresCollaborationMembershipReader(), newRecordsPostgresAuthorization(t, f.Data.Runtime, f.Data.Gate)); err != nil {
		t.Fatal(err)
	}
	draft := createRecordsPostgresDraft(t, context.Background(), drafts, draftID, recordsPostgresDraftPayload(t, "Center S3 upload"))
	if repository == nil {
		repository = f.Data.Repository
	}
	if writer == nil {
		writer = f.Data.Writer
	}
	service, err := attachments.NewUploadService(drafts, repository, f.Data.Blobs, attachments.UploadServiceOptions{
		Writer: writer, TransportKind: attachments.TransportKindS3, Limits: attachments.DefaultLimits(), ProcessorMaxAttempts: 3, Now: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return service, actor, draft.ETag
}

func assertCenterS3Keyless(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, uploadID string) {
	t.Helper()
	var valid bool
	err := f.Data.platform.db.QueryRow(ctx, `select transport_kind='s3' and temporary_object_key is null and temporary_object_version is null from public.attachment_uploads where upload_id=$1`, uploadID).Scan(&valid)
	if err != nil || !valid {
		t.Fatalf("upload is not a keyless S3 reservation: valid=%t error=%v", valid, err)
	}
}

func centerS3UploadRequest(actor recordauth.ActorScope, draftID, uploadID, attachmentID string, content []byte, expiry time.Time) attachments.CreateUploadRequest {
	return attachments.CreateUploadRequest{Actor: actor, DraftID: draftID, UploadID: uploadID, AttachmentID: attachmentID,
		DisplayName: "center-upload.txt", MediaType: "text/plain", DeclaredSizeBytes: int64(len(content)), ExpiresAt: expiry}
}

// centerPublicationRace holds both requests immediately before their real
// publication-preparation transactions, after both bodies have been validated.
type centerPublicationRace struct {
	*PostgresAttachmentRepository
	reached  chan struct{}
	release  chan struct{}
	arrivals atomic.Int32
}

func (barrier *centerPublicationRace) PrepareBlobPublication(ctx context.Context, request attachments.BlobPublicationPrepareRequest) (attachments.BlobPublicationIntent, error) {
	if barrier.arrivals.Add(1) <= 2 {
		barrier.reached <- struct{}{}
		select {
		case <-barrier.release:
		case <-ctx.Done():
			return attachments.BlobPublicationIntent{}, ctx.Err()
		}
	}
	return barrier.PostgresAttachmentRepository.PrepareBlobPublication(ctx, request)
}

// Separate writer instances rendezvous immediately before the real atomic
// registration/dispatch transaction, after the S3 preflight succeeds.
type centerDispatchRace struct {
	*PostgresLocalBlobRepository
	reached chan struct{}
	release chan struct{}
}

func (barrier *centerDispatchRace) RegisterAndDispatchUpload(ctx context.Context, registration attachments.WriteRegistration, dispatch attachments.WriteDispatch) (attachments.WriteObligation, bool, error) {
	barrier.reached <- struct{}{}
	select {
	case <-barrier.release:
	case <-ctx.Done():
		return attachments.WriteObligation{}, false, ctx.Err()
	}
	return barrier.PostgresLocalBlobRepository.RegisterAndDispatchUpload(ctx, registration, dispatch)
}

func assertCenterUploadResponsibility(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, uploadID string, object attachments.ObjectVersion) {
	t.Helper()
	var obligations, exact, publications, linked int
	err := f.Data.platform.db.QueryRow(ctx, `select
		(select count(*) from public.record_write_obligations where origin_kind='upload' and origin_id=$1),
		(select count(*) from public.record_write_obligations where origin_kind='upload' and origin_id=$1 and dispatch_id is not null and dispatched_at is not null and returned_at is not null and outcome='materialized' and object_version=$2),
		(select count(*) from public.blob_publication_intents where owner_kind='upload' and owner_id=$1),
		(select count(*) from public.blob_publication_intents p join public.record_write_obligations o on o.obligation_id=p.obligation_id where p.owner_kind='upload' and p.owner_id=$1 and o.origin_kind='upload' and o.origin_id=$1 and p.object_version=$2)`, uploadID, object.VersionID).Scan(&obligations, &exact, &publications, &linked)
	if err != nil || obligations != 1 || exact != 1 || publications != 1 || linked != 1 {
		t.Fatalf("upload responsibility obligations=%d exact=%d publications=%d linked=%d: %v", obligations, exact, publications, linked, err)
	}
}

// ExerciseS3CenterUpload runs the real upload, processor, revision and V2 worker.
func ExerciseS3CenterUpload(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, puts func() (uint64, uint64), check func(string, []attachments.ObjectVersion), portability func(*PostgresRecordDeletionRepository) (recorddeletion.Adapter, error), mode string, failPreflight func(bool)) {
	t.Helper()
	const draftID, uploadID, attachmentID = "rdf_s3center", "aup_s3center", "att_s3center"
	content := []byte("Center mediated S3 attachment\n")
	barrier := &centerPublicationRace{PostgresAttachmentRepository: f.Data.Repository, reached: make(chan struct{}, 2), release: make(chan struct{})}
	var repository attachments.UploadServiceRepository
	var writer, otherWriter attachments.BlobWriter
	var dispatchBarrier *centerDispatchRace
	if mode == "different" {
		repository = barrier
	}
	if mode == "same" {
		dispatchBarrier = &centerDispatchRace{PostgresLocalBlobRepository: NewPostgresLocalBlobRepository(f.Data.Runtime, localBlobFixtureWitness(t, f.Data.Runtime), nil), reached: make(chan struct{}, 2), release: make(chan struct{})}
		var err error
		writer, err = attachments.NewManagedBlobWriter(f.Data.Blobs, attachments.BackendKindS3, dispatchBarrier)
		if err != nil {
			t.Fatal(err)
		}
		otherWriter, err = attachments.NewManagedBlobWriter(f.Data.Blobs, attachments.BackendKindS3, dispatchBarrier)
		if err != nil {
			t.Fatal(err)
		}
	}
	service, actor, etag := centerS3UploadService(t, f, draftID, nil, repository, writer)
	otherService := service
	if mode == "same" {
		var err error
		otherService, err = attachments.NewUploadService(NewPostgresRecordDraftRepository(f.Data.Runtime, f.Data.Gate), f.Data.Repository, f.Data.Blobs, attachments.UploadServiceOptions{Writer: otherWriter, TransportKind: attachments.TransportKindS3, Limits: attachments.DefaultLimits(), ProcessorMaxAttempts: 3})
		if err != nil {
			t.Fatal(err)
		}
	}
	request := centerS3UploadRequest(actor, draftID, uploadID, attachmentID, content, time.Now().UTC().Add(time.Hour))
	canonicalBefore, temporaryBefore := puts()
	created, err := service.CreateUpload(ctx, request)
	if err != nil {
		t.Fatalf("create upload: %v", err)
	}
	if created.Target.TransportKind != attachments.TransportKindLocal || created.Target.UploadID != uploadID || created.Target.TemporaryObjectKey != "" || created.Target.UploadURL != "" {
		t.Fatalf("unexpected Center upload target: %#v", created.Target)
	}
	assertCenterS3Keyless(t, ctx, f, uploadID)
	replay, err := service.CreateUpload(ctx, request)
	if err != nil || replay.Target.TransportKind != attachments.TransportKindLocal || replay.Target.UploadID != uploadID || replay.Target.TemporaryObjectKey != "" || replay.Target.UploadURL != "" {
		t.Fatalf("create replay: %#v, %v", replay, err)
	}
	if canonical, temporary := puts(); canonical != canonicalBefore || temporary != temporaryBefore {
		t.Fatal("create or replay wrote to S3")
	}

	putWith := func(svc *attachments.UploadService, body []byte) (attachments.PutUploadContentResult, error) {
		return svc.PutContent(ctx, attachments.PutUploadContentRequest{Actor: actor, DraftID: draftID, UploadID: uploadID, ExpectedSHA256: sha256.Sum256(body), Content: bytes.NewReader(body)})
	}
	put := func(body []byte) (attachments.PutUploadContentResult, error) { return putWith(service, body) }
	var written attachments.PutUploadContentResult
	if mode == "same" || mode == "different" {
		other := append([]byte(nil), content...)
		if mode == "different" {
			other[0] = 'X'
		}
		type putResult struct {
			value attachments.PutUploadContentResult
			err   error
			body  []byte
		}
		results := make(chan putResult, 2)
		for index, body := range [][]byte{content, other} {
			svc := service
			if index == 1 {
				svc = otherService
			}
			go func(svc *attachments.UploadService, body []byte) {
				value, err := putWith(svc, body)
				results <- putResult{value, err, body}
			}(svc, body)
		}
		reached, release := barrier.reached, barrier.release
		if mode == "same" {
			reached, release = dispatchBarrier.reached, dispatchBarrier.release
		}
		var releaseOnce sync.Once
		defer releaseOnce.Do(func() { close(release) })
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		for range 2 {
			select {
			case <-reached:
			case result := <-results:
				t.Fatalf("concurrent request ended before publication barrier: %v", result.err)
			case <-timer.C:
				t.Fatal("both concurrent uploads did not reach publication preparation")
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		releaseOnce.Do(func() { close(release) })
		var successes int
		for range 2 {
			select {
			case result := <-results:
				if result.err == nil {
					if successes > 0 && (mode == "different" || result.value.Object != written.Object) {
						t.Fatal("concurrent requests published conflicting objects")
					}
					written, content = result.value, result.body
					successes++
				} else if mode == "same" && !errors.Is(result.err, attachments.ErrWriteOutcomeUnknown) && !errors.Is(result.err, attachments.ErrAttachmentConflict) && !errors.Is(result.err, attachments.ErrBlobPublicationConflict) {
					t.Fatalf("same-body loser returned unexpected error: %v", result.err)
				} else if mode == "different" && !errors.Is(result.err, attachments.ErrAttachmentConflict) && !errors.Is(result.err, attachments.ErrBlobPublicationConflict) {
					t.Fatalf("different-body loser returned unexpected error: %v", result.err)
				}
			case <-timer.C:
				t.Fatal("concurrent uploads did not finish")
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
		if successes == 0 {
			t.Fatal("neither concurrent upload succeeded")
		}
	} else {
		if mode == "preflight" {
			failPreflight(true)
			_, err := put(content)
			failPreflight(false)
			if !errors.Is(err, attachments.ErrInvalidBlobStoreConfig) {
				t.Fatalf("bucket-contract preflight error = %v", err)
			}
			var obligations, publications int
			err = f.Data.platform.db.QueryRow(ctx, `select
				(select count(*) from public.record_write_obligations where origin_kind='upload' and origin_id=$1),
				(select count(*) from public.blob_publication_intents where owner_kind='upload' and owner_id=$1)`, uploadID).Scan(&obligations, &publications)
			if err != nil || obligations != 0 || publications != 0 {
				t.Fatalf("failed preflight left %d write obligations and %d publications: %v", obligations, publications, err)
			}
			if canonical, temporary := puts(); canonical != canonicalBefore || temporary != temporaryBefore {
				t.Fatal("failed preflight issued an S3 PUT")
			}
		}
		written, err = put(content)
		if err != nil {
			t.Fatalf("upload after preflight: %v", err)
		}
	}
	if written.Object.Validate() != nil || written.Object.SHA256 != sha256.Sum256(content) || written.Object.SizeBytes != int64(len(content)) {
		t.Fatalf("invalid uploaded object: %#v", written.Object)
	}
	again, err := service.PutContent(ctx, attachments.PutUploadContentRequest{Actor: actor, DraftID: draftID, UploadID: uploadID, ExpectedSHA256: sha256.Sum256(content), Content: bytes.NewReader(content)})
	if err != nil || again.Object != written.Object {
		t.Fatalf("same-content PUT replay: %#v, %v", again, err)
	}
	if canonical, temporary := puts(); canonical != canonicalBefore+1 || temporary != temporaryBefore {
		t.Fatalf("upload PUTs canonical=%d temporary=%d; baseline %d/%d", canonical, temporary, canonicalBefore, temporaryBefore)
	}
	assertCenterUploadResponsibility(t, ctx, f, uploadID, written.Object)
	assertCenterS3Keyless(t, ctx, f, uploadID)
	check("uploaded", []attachments.ObjectVersion{written.Object})
	complete := attachments.CompleteUploadRequest{Actor: actor, DraftID: draftID, UploadID: uploadID}
	first, err := service.CompleteUpload(ctx, complete)
	if err != nil {
		t.Fatalf("complete upload: %v", err)
	}
	second, err := service.CompleteUpload(ctx, complete)
	if err != nil || second != first {
		t.Fatalf("complete replay: %#v, %v", second, err)
	}
	assertCenterS3Keyless(t, ctx, f, uploadID)
	assertAttachmentUploadWorkflowRowCounts(t, ctx, f.Data.platform, uploadID, 1, 1)

	limits := attachments.DefaultLimits()
	admission := attachments.DefaultAdmissionLimits(limits)
	preview, err := attachments.NewPreviewProcessor(attachments.PreviewConfig{MaxSourceBytes: limits.MaxFileBytes, MaxOutputBytes: limits.MaxInlineTextPreviewBytes, MaxImagePixels: admission.MaxImagePixels, PDFInfoBinary: "/usr/bin/pdfinfo", PDFToPPMBinary: "/usr/bin/pdftoppm"})
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := attachments.NewContentProcessorWorkspace(attachments.ContentProcessorWorkspaceConfig{Root: filepath.Join(t.TempDir(), "processor-root"), MaxSourceBytes: limits.MaxFileBytes, CleanupTimeout: 5 * time.Second}, f.Data.Repository, preview)
	if err != nil {
		t.Fatal(err)
	}
	processor, err := attachments.NewProcessorWorker(f.Data.Repository, f.Data.Blobs, workspace, attachments.ProcessorWorkerConfig{Writer: f.Data.Writer, OwnerID: "s3_center_processor", OwnerLeaseDuration: time.Minute, Limits: limits, AdmissionLimits: admission, PreviewBackendKind: attachments.BackendKindS3})
	if err != nil {
		t.Fatal(err)
	}
	if err := processor.RunOnce(ctx); err != nil {
		t.Fatalf("process upload: %v", err)
	}
	var available bool
	if err := f.Data.platform.db.QueryRow(ctx, `select attachment_state='available' and preview_blob_key is not null from public.record_attachments where attachment_id=$1`, attachmentID).Scan(&available); err != nil || !available {
		t.Fatalf("processed attachment unavailable: %v", err)
	}
	birth := ImportAttachmentGCFixture{Runtime: f.Data.Runtime, Gate: f.Data.Gate}
	revisions := newRevisionMutationAdmittedRepository(t, birth, NewRecordAttachmentRevisionParticipant())
	command := revisionBirthBatchCommandForActor(t, ctx, birth, recordsPostgresCompleteRevisionInput(t, "Center S3 upload", attachmentID), "s3-center-source", actor)
	command.DraftID, command.DraftETag = draftID, etag
	record, err := revisions.CommitRevision(ctx, command)
	if err != nil {
		t.Fatalf("publish upload record: %v", err)
	}
	rows, err := f.Data.platform.db.Query(ctx, `select distinct b.blob_key,b.object_version,b.sha256_digest,b.size_bytes from public.record_attachments a join public.blob_objects b on ((a.blob_key,a.blob_object_version)=(b.blob_key,b.object_version) or (a.preview_blob_key,a.preview_blob_object_version)=(b.blob_key,b.object_version)) where a.record_id=$1 order by b.blob_key,b.object_version`, record.RecordID)
	if err != nil {
		t.Fatal(err)
	}
	var versions []attachments.ObjectVersion
	var physical int64
	for rows.Next() {
		var object attachments.ObjectVersion
		var digest []byte
		if err := rows.Scan(&object.Key, &object.VersionID, &digest, &object.SizeBytes); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		if len(digest) != sha256.Size {
			rows.Close()
			t.Fatal("invalid object digest")
		}
		copy(object.SHA256[:], digest)
		if object.Validate() != nil {
			rows.Close()
			t.Fatal("invalid inventory object")
		}
		versions = append(versions, object)
		physical += object.SizeBytes
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()
	if len(versions) == 0 {
		t.Fatal("published attachment has no physical inventory")
	}
	check("before", versions)
	quotaBefore := v2DispatchQuota(t, ctx, f.Data.platform)
	if quotaBefore.logical != int64(len(content)) || quotaBefore.reserved != 0 || quotaBefore.physical != physical {
		t.Fatalf("unexpected published quota: %+v, physical=%d", quotaBefore, physical)
	}
	issuer := newS3PhysicalIssuer(t, ctx, f)
	deletionPreview, err := issuer.Preview(ctx, recorddeletion.PreviewRequest{Actor: actor, RecordID: record.RecordID})
	if err != nil {
		t.Fatalf("preview keyless deletion: %v", err)
	}
	token, err := recordplatform.ParseDeletionRequestTokenTransportV1(deletionPreview.Token.Transport())
	if err != nil {
		t.Fatal(err)
	}
	deleteRequest := recorddeletion.ExecuteRequest{Actor: actor, RecordID: record.RecordID, ReservationID: deletionPreview.ReservationID, Token: token, ReasonCode: recorddeletion.DeletionReasonUserConfirmed}
	operation, err := issuer.Execute(ctx, deleteRequest)
	if err != nil || operation.State != recorddeletion.DeletionStateOnlinePurging {
		t.Fatalf("issue keyless deletion: %#v, %v", operation, err)
	}
	if again, err := issuer.Execute(ctx, deleteRequest); err != nil || again != operation {
		t.Fatalf("pending deletion replay: %#v, %v", again, err)
	}
	if mode == "legacy" {
		// Model an operation issued by an earlier version before durable legacy
		// evidence became visible. The privileged fixture appends evidence; it
		// does not disable the issuer guard or mutate an issued migration.
		key, err := attachments.NewBlobTemporaryKey()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Data.platform.db.Exec(ctx, `insert into record_platform_internal.s3_legacy_upload_evidence(upload_id,attachment_id,draft_id,temporary_object_key,record_id) values($1,$2,$3,$4,$5)`, uploadID, attachmentID, draftID, key, record.RecordID); err != nil {
			t.Fatal(err)
		}
		exerciseS3AlreadyIssuedUnresolvedAttachment(t, ctx, f, S3PhysicalRecords{Actor: actor, RecordID: record.RecordID, Exclusive: written.Object}, portability, deletionPreview, issuer)
		check("before", versions)
		return
	}
	var expiry time.Time
	if err := f.Data.platform.db.QueryRow(ctx, `select owner_expires_at from public.record_purge_operations where operation_id=$1`, operation.OperationID).Scan(&expiry); err != nil {
		t.Fatal(err)
	}
	waitServingTestFenceExpired(t, ctx, f.Data.platform, expiry)
	f.Data.RefreshHeartbeat()
	workerRepo := NewPostgresRecordDeletionRepository(f.Worker, f.WorkerGate)
	attachmentRepo := NewPostgresAttachmentRepository(f.Worker)
	if err := attachmentRepo.ConfigureDeletionWorkerAdmission(f.WorkerGate); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureS3DeletionV2(attachmentRepo, workerRepo, f.s3Blob); err != nil {
		t.Fatal(err)
	}
	registry := newS3PhysicalRegistry(t, f, attachmentRepo, workerRepo, portability)
	worker := recorddeletion.NewV2DeletionWorker(workerRepo, recorddeletion.NewRegistryPurger(registry), recorddeletion.DeletionWorkerOptions{OwnerID: "s3_center_worker", OwnerLeaseDuration: 2 * time.Minute})
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("delete keyless upload: %v", err)
	}
	for _, object := range versions {
		var receipt bool
		err := f.Data.platform.db.QueryRow(ctx, `select exists(select 1 from record_platform_internal.s3_purge_targets where operation_id=$1 and adapter='record_attachments' and blob_key=$2 and object_version=$3 and sha256_digest=$4 and size_bytes=$5 and state='completed' and outcome='deleted' and octet_length(receipt_digest)=32)`, operation.OperationID, object.Key, object.VersionID, object.SHA256[:], object.SizeBytes).Scan(&receipt)
		if err != nil || !receipt {
			t.Fatalf("missing exact deletion receipt for %#v: %v", object, err)
		}
	}
	var digest []byte
	if err := f.Data.platform.db.QueryRow(ctx, `select receipt_digest from public.record_purge_operations where operation_id=$1 and operation_state='online_purged' and octet_length(receipt_digest)=32`, operation.OperationID).Scan(&digest); err != nil {
		t.Fatalf("terminal deletion: %v", err)
	}
	quotaAfter := v2DispatchQuota(t, ctx, f.Data.platform)
	if quotaAfter.logical != quotaBefore.logical-int64(len(content)) || quotaAfter.reserved != quotaBefore.reserved || quotaAfter.physical != quotaBefore.physical-physical {
		t.Fatalf("deletion quota before=%+v after=%+v", quotaBefore, quotaAfter)
	}
	check("after", versions)
	snapshot, requestsBefore := s3HandoffTerminalSnapshot(t, ctx, f.Data.platform, operation.OperationID), f.S3RequestCount()
	expected := operation
	expected.State = recorddeletion.DeletionStateOnlinePurged
	copy(expected.ReceiptDigest[:], digest)
	if replayed, err := issuer.Execute(ctx, deleteRequest); err != nil || replayed != expected {
		t.Fatalf("terminal deletion replay: %#v, %v", replayed, err)
	}
	if err := worker.RunOnce(ctx); err != nil {
		t.Fatalf("worker replay: %v", err)
	}
	if snapshot != s3HandoffTerminalSnapshot(t, ctx, f.Data.platform, operation.OperationID) || requestsBefore != f.S3RequestCount() || quotaAfter != v2DispatchQuota(t, ctx, f.Data.platform) {
		t.Fatal("terminal replay changed state, quota or S3")
	}
	check("replay", versions)
}

// ExerciseS3SharedDigestPreflight preserves the existing shared object and its
// publication inventory when a new upload fails bucket preflight.
func ExerciseS3SharedDigestPreflight(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, puts func() (uint64, uint64), failPreflight func(bool), check func(attachments.ObjectVersion)) {
	t.Helper()
	const draftID, uploadID, attachmentID = "rdf_s3sharedpreflight", "aup_s3sharedpreflight", "att_s3sharedpreflight"
	seed := SeedS3PhysicalAttachments(t, ctx, f)
	content := []byte("managed shared S3 attachment\n")
	if seed.Shared.SHA256 != sha256.Sum256(content) || seed.Shared.SizeBytes != int64(len(content)) {
		t.Fatal("shared object does not match the new upload")
	}
	check(seed.Shared)
	service, actor, _ := centerS3UploadService(t, f, draftID, nil, nil, nil)
	if _, err := service.CreateUpload(ctx, centerS3UploadRequest(actor, draftID, uploadID, attachmentID, content, time.Now().UTC().Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	var publicationsBefore int
	if err := f.Data.platform.db.QueryRow(ctx, `select count(*) from public.blob_publication_intents where blob_key=$1`, seed.Shared.Key).Scan(&publicationsBefore); err != nil {
		t.Fatal(err)
	}
	quotaBefore := v2DispatchQuota(t, ctx, f.Data.platform)
	canonicalBefore, temporaryBefore := puts()
	put := func() (attachments.PutUploadContentResult, error) {
		return service.PutContent(ctx, attachments.PutUploadContentRequest{Actor: actor, DraftID: draftID, UploadID: uploadID, ExpectedSHA256: seed.Shared.SHA256, Content: bytes.NewReader(content)})
	}
	failPreflight(true)
	_, err := put()
	failPreflight(false)
	if !errors.Is(err, attachments.ErrInvalidBlobStoreConfig) {
		t.Fatalf("shared-digest bucket preflight error = %v", err)
	}
	var publicationsAfter, targetPublications, obligations int
	err = f.Data.platform.db.QueryRow(ctx, `select
		(select count(*) from public.blob_publication_intents where blob_key=$2),
		(select count(*) from public.blob_publication_intents where owner_kind='upload' and owner_id=$1),
		(select count(*) from public.record_write_obligations where origin_kind='upload' and origin_id=$1)`, uploadID, seed.Shared.Key).Scan(&publicationsAfter, &targetPublications, &obligations)
	if err != nil || publicationsAfter != publicationsBefore || targetPublications != 0 || obligations != 0 {
		t.Fatalf("failed shared-digest preflight: publications before=%d after=%d target=%d obligations=%d: %v", publicationsBefore, publicationsAfter, targetPublications, obligations, err)
	}
	if canonical, temporary := puts(); canonical != canonicalBefore || temporary != temporaryBefore {
		t.Fatal("failed shared-digest preflight issued an S3 PUT")
	}
	if after := v2DispatchQuota(t, ctx, f.Data.platform); after != quotaBefore {
		t.Fatalf("failed shared-digest preflight changed quota: before=%+v after=%+v", quotaBefore, after)
	}
	assertCenterS3Keyless(t, ctx, f, uploadID)
	assertAttachmentUploadWorkflowRowCounts(t, ctx, f.Data.platform, uploadID, 0, 0)
	check(seed.Shared)
	written, err := put()
	if err != nil || written.Object != seed.Shared {
		t.Fatalf("shared-digest retry = %#v, %v", written.Object, err)
	}
	if canonical, temporary := puts(); canonical != canonicalBefore+1 || temporary != temporaryBefore {
		t.Fatalf("shared-digest retry PUTs canonical=%d temporary=%d; baseline %d/%d", canonical, temporary, canonicalBefore, temporaryBefore)
	}
	assertCenterUploadResponsibility(t, ctx, f, uploadID, written.Object)
	check(seed.Shared)
}

// ExerciseS3CenterUploadFence pauses the body while a record deletion fence is installed.
func ExerciseS3CenterUploadFence(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, puts func() (uint64, uint64)) {
	t.Helper()
	const draftID, uploadID, attachmentID = "rdf_s3fence", "aup_s3fence", "att_s3fence"
	actor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: recordsPostgresDraftAuthorID, Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault})
	if err != nil {
		t.Fatal(err)
	}
	birth := ImportAttachmentGCFixture{Runtime: f.Data.Runtime, Gate: f.Data.Gate}
	revisions := newRevisionMutationAdmittedRepository(t, birth)
	record, err := revisions.CommitRevision(ctx, revisionBirthBatchCommandForActor(t, ctx, birth, recordsPostgresCompleteRevisionInput(t, "S3 upload fence"), "s3-center-fence-record", actor))
	if err != nil {
		t.Fatal(err)
	}
	drafts := NewPostgresRecordDraftRepository(f.Data.Runtime, f.Data.Gate)
	if err := drafts.ConfigureRecordMutationAuthorization(NewPostgresCollaborationMembershipReader(), newRecordsPostgresAuthorization(t, f.Data.Runtime, f.Data.Gate)); err != nil {
		t.Fatal(err)
	}
	if _, err := drafts.CreateDraft(ctx, records.DraftCreateCommand{DraftID: draftID, ProjectID: "default", RecordID: record.RecordID, BaseRevisionID: record.RevisionID, AuthorID: actor.UserID, Payload: recordsPostgresDraftPayload(t, "S3 upload fence"), Policy: records.DefaultDraftRetentionPolicy()}); err != nil {
		t.Fatal(err)
	}
	if err := f.Data.Repository.ConfigureRecordMutationAuthorization(NewPostgresCollaborationMembershipReader(), newRecordsPostgresAuthorization(t, f.Data.Runtime, f.Data.Gate)); err != nil {
		t.Fatal(err)
	}
	service, err := attachments.NewUploadService(drafts, f.Data.Repository, f.Data.Blobs, attachments.UploadServiceOptions{Writer: f.Data.Writer, TransportKind: attachments.TransportKindS3, Limits: attachments.DefaultLimits(), ProcessorMaxAttempts: 3})
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("Center S3 upload crossing record fence\n")
	if _, err := service.CreateUpload(ctx, centerS3UploadRequest(actor, draftID, uploadID, attachmentID, content, time.Now().UTC().Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	canonicalBefore, temporaryBefore := puts()
	blocked := &centerUploadBlockingReader{reader: bytes.NewReader(content), started: make(chan struct{}), release: make(chan struct{})}
	defer blocked.unblock()
	result := make(chan error, 1)
	go func() {
		_, err := service.PutContent(ctx, attachments.PutUploadContentRequest{Actor: actor, DraftID: draftID, UploadID: uploadID, ExpectedSHA256: sha256.Sum256(content), Content: blocked})
		result <- err
	}()
	select {
	case <-blocked.started:
	case err := <-result:
		t.Fatalf("fenced PUT ended before body: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	before := v2DispatchQuota(t, ctx, f.Data.platform)
	object := recordplatform.ObjectRef{ProjectID: "default", ObjectKind: "record", ObjectID: record.RecordID}
	seedServingTestFence(t, ctx, f.Data.platform, object, "clock_timestamp()+interval '10 minutes'")
	blocked.unblock()
	select {
	case err := <-result:
		if !errors.Is(err, records.ErrDraftNotFound) && !errors.Is(err, records.ErrRecordDeletionReserved) {
			t.Fatalf("fenced upload returned %v", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	assertCenterS3Keyless(t, ctx, f, uploadID)
	assertAttachmentUploadWorkflowRowCounts(t, ctx, f.Data.platform, uploadID, 0, 0)
	var clear bool
	err = f.Data.platform.db.QueryRow(ctx, `select not exists(select 1 from public.blob_publication_intents where owner_kind='upload' and owner_id=$1) and not exists(select 1 from public.record_write_obligations where origin_kind='upload' and origin_id=$1) and exists(select 1 from public.record_attachments where attachment_id=$2 and attachment_state<>'available')`, uploadID, attachmentID).Scan(&clear)
	if err != nil || !clear {
		t.Fatalf("fenced body published or dispatched: %v", err)
	}
	if after := v2DispatchQuota(t, ctx, f.Data.platform); after != before {
		t.Fatalf("fenced body changed quota: before=%+v after=%+v", before, after)
	}
	if canonical, temporary := puts(); canonical != canonicalBefore || temporary != temporaryBefore {
		t.Fatal("fenced body issued an S3 PUT")
	}
}

// ExerciseS3CenterUploadExpiry holds the body across expiry before publication.
func ExerciseS3CenterUploadExpiry(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, puts func() (uint64, uint64)) {
	t.Helper()
	const draftID, uploadID, attachmentID = "rdf_s3slow", "aup_s3slow", "att_s3slow"
	content := []byte("slow Center upload body\n")
	base := time.Now().UTC()
	var clock atomic.Int64
	clock.Store(base.UnixNano())
	service, actor, _ := centerS3UploadService(t, f, draftID, func() time.Time { return time.Unix(0, clock.Load()).UTC() }, nil, nil)
	if _, err := service.CreateUpload(ctx, centerS3UploadRequest(actor, draftID, uploadID, attachmentID, content, base.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	before := v2DispatchQuota(t, ctx, f.Data.platform)
	canonicalBefore, temporaryBefore := puts()
	blocked := &centerUploadBlockingReader{reader: bytes.NewReader(content), started: make(chan struct{}), release: make(chan struct{})}
	defer blocked.unblock()
	result := make(chan error, 1)
	go func() {
		_, err := service.PutContent(ctx, attachments.PutUploadContentRequest{Actor: actor, DraftID: draftID, UploadID: uploadID, ExpectedSHA256: sha256.Sum256(content), Content: blocked})
		result <- err
	}()
	select {
	case <-blocked.started:
	case err := <-result:
		t.Fatalf("slow PUT ended before body: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	clock.Store(base.Add(2 * time.Hour).UnixNano())
	blocked.unblock()
	select {
	case err := <-result:
		if !errors.Is(err, attachments.ErrUploadExpired) {
			t.Fatalf("late body returned %v, want upload expired", err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	assertCenterS3Keyless(t, ctx, f, uploadID)
	assertAttachmentUploadWorkflowRowCounts(t, ctx, f.Data.platform, uploadID, 0, 0)
	var clear bool
	err := f.Data.platform.db.QueryRow(ctx, `select not exists(select 1 from public.blob_publication_intents where owner_kind='upload' and owner_id=$1) and not exists(select 1 from public.record_write_obligations where origin_kind='upload' and origin_id=$1) and exists(select 1 from public.record_attachments where attachment_id=$2 and attachment_state<>'available')`, uploadID, attachmentID).Scan(&clear)
	if err != nil || !clear {
		t.Fatalf("expired body published or dispatched: %v", err)
	}
	if after := v2DispatchQuota(t, ctx, f.Data.platform); after != before {
		t.Fatalf("expired body changed quota: before=%+v after=%+v", before, after)
	}
	if canonical, temporary := puts(); canonical != canonicalBefore || temporary != temporaryBefore {
		t.Fatal("expired body issued an S3 PUT")
	}
}

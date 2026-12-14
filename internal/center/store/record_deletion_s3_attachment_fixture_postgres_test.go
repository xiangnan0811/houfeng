package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"
	"time"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/records"
)

// S3PhysicalRecords identifies the managed source versions and their records.
type S3PhysicalRecords struct {
	Actor                    recordauth.ActorScope
	RecordID, NeighborID     string
	Exclusive, Shared        attachments.ObjectVersion
	LegacyKey, LegacyVersion string
}

// SeedS3PhysicalAttachments uses the real import writer, birth and revision
// publication paths, then copies one imported attachment to another record.
func SeedS3PhysicalAttachments(t *testing.T, ctx context.Context, f *ClientCapabilityFixture) S3PhysicalRecords {
	t.Helper()
	data := f.Data
	if data.Repository == nil || data.Runtime == nil || data.Gate == nil || data.Writer == nil || data.Blobs == nil || data.Backend != attachments.BackendKindS3 {
		t.Fatal("S3 physical attachment fixture requires an admitted runtime and managed S3 writer")
	}
	actor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: recordsPostgresDraftAuthorID, Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault})
	if err != nil {
		t.Fatal(err)
	}
	imports := NewPostgresRecordPortabilityRepository(data.Runtime, data.Gate, localBlobFixtureWitness(t, data.Runtime), nil)
	archiveDigest := sha256.Sum256([]byte("S3 physical attachment import archive"))
	planDigest := sha256.Sum256([]byte("S3 physical attachment import plan"))
	destination := records.SubjectReference{RegistryVersion: records.SubjectRegistryVersionV1, Kind: records.SubjectKindVPS,
		Role: records.RelationRoleAffected, SourceID: testStoreRecordVPSID, Primary: true}
	expires := time.Now().UTC().Add(time.Hour)
	job, err := imports.ClaimImportJob(ctx, ClaimRecordImportJobInput{ActorID: actor.UserID, IdempotencyKey: "s3-physical-import",
		ArchiveDigest: archiveDigest, DestinationSubject: destination, ExpiresAt: expires})
	if err != nil {
		t.Fatalf("claim S3 import: %v", err)
	}
	birth, err := recordbirth.NewCoordinator(NewPostgresRecordBirthRepository(data.Runtime, data.Gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	allocation := reserveImportWriteFixture(t, ctx, birth, actor, job, "rec_s3physicalsource")
	const sharedID, exclusiveID = "att_s3physicalshared", "att_s3physicalexclusive"
	_, err = imports.SaveImportPlan(ctx, SaveRecordImportPlanInput{ImportJobID: job.ImportJobID, Actor: actor,
		ArchiveDigest: archiveDigest, PlanDigest: planDigest, ObjectCount: 3, RemapCount: 3,
		Allocations: []recordbirth.Allocation{allocation}, Remaps: []ImportRemap{
			{EntityKind: "record", SourceID: "rec_s3physicalsource", TargetID: allocation.RecordID, BirthAllocationID: allocation.AllocationID},
			{EntityKind: "attachment", SourceID: "att_s3sharedsource", TargetID: sharedID, OwnerTargetRecordID: allocation.RecordID},
			{EntityKind: "attachment", SourceID: "att_s3exclusivesource", TargetID: exclusiveID, OwnerTargetRecordID: allocation.RecordID},
		}, Documents: []ImportDocumentPlan{{SourceID: "rec_s3physicalsource", TargetID: allocation.RecordID, Title: "S3 physical source", Body: "S3 physical source"}},
		DestinationSubject: destination, ExpiresAt: expires})
	if err != nil {
		t.Fatalf("save S3 import plan: %v", err)
	}
	if err := imports.AdvanceImportJob(ctx, AdvanceRecordImportJobInput{ImportJobID: job.ImportJobID, LockVersion: job.LockVersion, JobState: RecordImportJobStatePlanned}); err != nil {
		t.Fatalf("plan S3 import: %v", err)
	}
	job, err = imports.LoadImportJob(ctx, job.ImportJobID)
	if err != nil {
		t.Fatal(err)
	}
	archiveHex, planHex := hex.EncodeToString(archiveDigest[:]), hex.EncodeToString(planDigest[:])
	contents := [][]byte{[]byte("managed shared S3 attachment\n"), []byte("managed exclusive S3 attachment\n")}
	ids := []string{sharedID, exclusiveID}
	items := make([]attachments.ImportedAvailableAttachment, len(ids))
	for i, content := range contents {
		digest := sha256.Sum256(content)
		observations, err := data.Repository.ObserveImportBlobGC(ctx, [][sha256.Size]byte{digest})
		if err != nil {
			t.Fatalf("observe S3 import GC: %v", err)
		}
		key, err := attachments.NewBlobTemporaryKey()
		if err != nil {
			t.Fatal(err)
		}
		recordID, attachmentID := allocation.RecordID, ids[i]
		written, err := data.Writer.Put(ctx, attachments.WriteRequest{ProjectID: "default", Content: attachments.PutRequest{
			ExpectedSHA256: digest, ExpectedSizeBytes: int64(len(content)), TemporaryKey: key},
			Origin: attachments.WriteOrigin{Kind: "import_attachment", ID: job.ImportJobID, Generation: int64(job.LockVersion),
				PlanDigest: &planHex, ArchiveDigest: &archiveHex, TargetRecordID: &recordID, TargetAttachmentID: &attachmentID}}, bytes.NewReader(content))
		if err != nil {
			t.Fatalf("write managed S3 import: %v", err)
		}
		items[i] = attachments.ImportedAvailableAttachment{AttachmentID: attachmentID, DisplayName: attachmentID + ".txt", MediaType: "text/plain",
			LogicalSizeBytes: int64(len(content)), Object: written.Version, NamespaceID: written.NamespaceID,
			ObligationID: written.ObligationID, BackendKind: attachments.BackendKindS3, CreatedBy: actor.UserID, GCObservation: observations[0]}
	}
	birthFixture := ImportAttachmentGCFixture{Runtime: data.Runtime, Gate: data.Gate}
	repository := newRevisionMutationAdmittedRepository(t, birthFixture, NewRecordAttachmentRevisionParticipant())
	source := recordsPostgresRevisionCommandForActor(t, recordplatform.OperationKindRecordCreate, allocation.RecordID, "", 0, 0,
		recordsPostgresCompleteRevisionInput(t, "S3 physical source", ids...), "s3-physical-source", actor)
	source = prepareRevisionBirthCommand(t, ctx, birthFixture, allocation, source)
	source.ImportedAttachments = items
	createdRecords, err := repository.CommitRevisionsFinishing(ctx, []records.RevisionCommitCommand{source}, records.RevisionCommitFinish{
		Actor: actor, OriginKind: "import", OriginDigest: archiveDigest, SourceRecord: "rec_s3physicalsource",
		ImportJobID: job.ImportJobID, JobLockVersion: uint64(job.LockVersion),
	})
	if err != nil {
		t.Fatalf("publish and finish S3 import: %v", err)
	}
	created := createdRecords[0]
	neighbor := revisionBirthBatchCommandForActor(t, ctx, birthFixture, recordsPostgresCompleteRevisionInput(t, "S3 physical neighbor"), "s3-physical-neighbor", actor)
	survivor, err := repository.CommitRevision(ctx, neighbor)
	if err != nil {
		t.Fatalf("publish S3 neighbor record: %v", err)
	}
	const copiedID = "att_s3physicalcopy"
	if err := data.Repository.ConfigureRecordMutationAuthorization(NewPostgresCollaborationMembershipReader(), newRecordsPostgresAuthorization(t, data.Runtime, data.Gate)); err != nil {
		t.Fatalf("configure attachment copy authorization: %v", err)
	}
	if _, err := data.Repository.CopyAttachment(ctx, attachments.CopyAttachmentCommand{ProjectID: "default", SourceRecordID: created.RecordID,
		TargetRecordID: survivor.RecordID, SourceAttachmentID: sharedID, TargetAttachmentID: copiedID,
		ActorID: actor.UserID, Limits: attachments.DefaultLimits()}); err != nil {
		t.Fatalf("copy managed S3 attachment: %v", err)
	}
	update := recordsPostgresRevisionCommandForActor(t, recordplatform.OperationKindRecordUpdate, survivor.RecordID, survivor.RevisionID, survivor.LockVersion, survivor.AuthorizationEpoch,
		recordsPostgresCompleteRevisionInput(t, "S3 physical neighbor", copiedID), "s3-physical-neighbor-revision", actor)
	if _, err := repository.CommitRevision(ctx, update); err != nil {
		t.Fatalf("publish copied S3 attachment revision: %v", err)
	}
	return S3PhysicalRecords{Actor: actor, RecordID: created.RecordID, NeighborID: survivor.RecordID, Shared: items[0].Object, Exclusive: items[1].Object}
}

// SeedS3UnresolvedAttachments leaves the real temporary upload capability in
// the registry after deleting its known version, for the negative closure case.
func SeedS3UnresolvedAttachments(t *testing.T, ctx context.Context, f *ClientCapabilityFixture, beforeTemporaryDeletion func(string, string)) S3PhysicalRecords {
	t.Helper()
	data := f.Data
	actor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: recordsPostgresDraftAuthorID, Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault})
	if err != nil {
		t.Fatal(err)
	}
	drafts := NewPostgresRecordDraftRepository(data.Runtime, data.Gate)
	draft := createRecordsPostgresDraft(t, ctx, drafts, "rdf_s3unresolved", recordsPostgresDraftPayload(t, "S3 unresolved upload"))
	content := []byte("S3 temporary capability remains unresolved\n")
	reserve := draftReleaseReservation(draft.DraftID, 0)
	reserve.TransportKind = attachments.TransportKindS3
	reserve.DeclaredSizeBytes = int64(len(content))
	if _, err := data.Repository.ReserveUpload(ctx, reserve); err != nil {
		t.Fatal(err)
	}
	key, err := attachments.NewBlobTemporaryKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := data.Repository.PrepareUpload(ctx, attachments.PrepareUploadCommand{ProjectID: reserve.ProjectID, UploadID: reserve.UploadID, AuthorID: reserve.AuthorID, CandidateTemporaryObjectKey: key}); err != nil {
		t.Fatal(err)
	}
	presigner, ok := data.Blobs.(attachments.TemporaryUploadPresigner)
	if !ok {
		t.Fatal("S3 store does not support temporary upload presigning")
	}
	temporary, ok := data.Blobs.(attachments.TemporaryObjectStore)
	if !ok {
		t.Fatal("S3 store does not support temporary versions")
	}
	url, method, _, err := presigner.PresignTemporaryUpload(ctx, key, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(content))
	if err != nil {
		t.Fatal("create legacy presigned PUT failed")
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal("legacy presigned PUT failed")
	}
	response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		t.Fatalf("temporary S3 upload returned HTTP %d", response.StatusCode)
	}
	temporaryVersion, err := temporary.ResolveTemporaryVersion(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := data.Repository.RecordTemporaryObjectVersion(ctx, attachments.RecordTemporaryObjectVersionCommand{ProjectID: reserve.ProjectID, UploadID: reserve.UploadID, AuthorID: reserve.AuthorID, TemporaryObjectKey: key, TemporaryObjectVersion: temporaryVersion.VersionID}); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(content)
	intent, err := data.Repository.PrepareBlobPublication(ctx, attachments.BlobPublicationPrepareRequest{
		ProjectID: reserve.ProjectID, NamespaceID: data.Writer.NamespaceID(), OwnerKind: attachments.BlobPublicationOwnerUpload,
		OwnerID: reserve.UploadID, OwnerGeneration: 1, PublishExpiresAt: reserve.ExpiresAt,
		Target: attachments.BlobPublicationTarget{Key: "sha256/" + hex.EncodeToString(digest[:]), SHA256: digest, SizeBytes: int64(len(content)), BackendKind: attachments.BackendKindS3},
	})
	if err != nil {
		t.Fatal(err)
	}
	promoter, ok := data.Writer.(attachments.TemporaryBlobWriter)
	if !ok {
		t.Fatal("managed S3 writer cannot promote temporary uploads")
	}
	written, err := promoter.PublishTemporaryVersion(ctx, attachments.WriteRequest{ProjectID: reserve.ProjectID,
		Origin:  attachments.WriteOrigin{Kind: "upload", ID: reserve.UploadID, Generation: 1, DraftID: &reserve.DraftID, PublicationID: &intent.PublicationID},
		Content: attachments.PutRequest{ExpectedSHA256: digest, ExpectedSizeBytes: int64(len(content)), TemporaryKey: key}}, temporaryVersion)
	if err != nil {
		t.Fatalf("promote temporary S3 upload: %v", err)
	}
	intent, err = data.Repository.RecordBlobPublicationVersion(ctx, attachments.BlobPublicationVersionRequest{Intent: intent, Object: written.Version, ObligationID: written.ObligationID})
	if err != nil {
		t.Fatalf("bind uploaded version: %v", err)
	}
	if _, err := data.Repository.CompleteUploadAndEnqueue(ctx, attachments.CompleteUploadAndEnqueueCommand{
		ProjectID: reserve.ProjectID, UploadID: reserve.UploadID, AuthorID: reserve.AuthorID, ActualSizeBytes: written.Version.SizeBytes,
		ActualSHA256: written.Version.SHA256, TemporaryObjectKey: key, TemporaryObjectVersion: temporaryVersion.VersionID,
		Object: written.Version, PublicationIntent: intent, CompletionFingerprint: written.Version.SHA256, ProcessorJobID: "apj_s3unresolved",
		ProcessorProfile: attachments.ProcessorProfileText, ProcessorMaxAttempts: 3, ProcessorExpiresAt: reserve.ExpiresAt,
	}); err != nil {
		t.Fatalf("complete upload and enqueue: %v", err)
	}
	candidate, err := data.Repository.ClaimTemporaryObjectCleanup(ctx, attachments.TemporaryObjectCleanupClaimInput{ProjectID: reserve.ProjectID, RetryDelay: time.Minute})
	if err != nil || candidate == nil || candidate.UploadID != reserve.UploadID || candidate.TemporaryObjectVersion != temporaryVersion.VersionID {
		t.Fatalf("claim temporary cleanup: %#v: %v", candidate, err)
	}
	if beforeTemporaryDeletion != nil {
		beforeTemporaryDeletion(url, method)
	}
	if err := temporary.DeleteTemporaryVersion(ctx, temporaryVersion); err != nil {
		t.Fatalf("delete temporary version: %v", err)
	}
	if err := data.Repository.MarkTemporaryObjectCleaned(ctx, *candidate); err != nil {
		t.Fatalf("mark temporary version cleaned: %v", err)
	}
	claim, err := data.Repository.ClaimProcessorJob(ctx, attachments.ProcessorClaimInput{OwnerID: "s3_unresolved_processor", OwnerLeaseDuration: 5 * time.Minute})
	if err != nil || claim == nil || claim.UploadID != reserve.UploadID {
		t.Fatalf("claim processor: %#v: %v", claim, err)
	}
	previewContent := []byte("S3 unresolved preview\n")
	previewDigest := sha256.Sum256(previewContent)
	previewIntent, err := data.Repository.PrepareBlobPublication(ctx, attachments.BlobPublicationPrepareRequest{
		ProjectID: claim.ProjectID, NamespaceID: data.Writer.NamespaceID(), OwnerKind: attachments.BlobPublicationOwnerProcessorPreview,
		OwnerID: claim.ProcessorJobID, OwnerGeneration: claim.OwnerGeneration, ClaimOwnerID: claim.OwnerID, ClaimExpiresAt: claim.LeaseExpiresAt,
		PublishExpiresAt: claim.ExpiresAt, Target: attachments.BlobPublicationTarget{Key: "sha256/" + hex.EncodeToString(previewDigest[:]), SHA256: previewDigest, SizeBytes: int64(len(previewContent)), BackendKind: attachments.BackendKindS3},
	})
	if err != nil {
		t.Fatal(err)
	}
	previewKey, err := attachments.NewBlobTemporaryKey()
	if err != nil {
		t.Fatal(err)
	}
	preview, err := data.Writer.Put(ctx, attachments.WriteRequest{ProjectID: claim.ProjectID,
		Origin: attachments.WriteOrigin{Kind: "processor_preview", ID: claim.ProcessorJobID, Generation: claim.OwnerGeneration,
			OwnerID: &claim.OwnerID, OwnerGeneration: &claim.OwnerGeneration, OwnerExpiresAt: &claim.LeaseExpiresAt, DraftID: &claim.DraftID, PublicationID: &previewIntent.PublicationID},
		Content: attachments.PutRequest{ExpectedSHA256: previewDigest, ExpectedSizeBytes: int64(len(previewContent)), TemporaryKey: previewKey}}, bytes.NewReader(previewContent))
	if err != nil {
		t.Fatalf("write managed S3 preview: %v", err)
	}
	previewIntent, err = data.Repository.RecordBlobPublicationVersion(ctx, attachments.BlobPublicationVersionRequest{Intent: previewIntent, Object: preview.Version, ObligationID: preview.ObligationID})
	if err != nil {
		t.Fatalf("bind preview version: %v", err)
	}
	previewBlob := attachments.BlobObject{Key: preview.Version.Key, SHA256: preview.Version.SHA256, ObjectVersion: preview.Version.VersionID, SizeBytes: preview.Version.SizeBytes, BackendKind: attachments.BackendKindS3, NamespaceID: preview.NamespaceID}
	if _, err := data.Repository.CompleteProcessorJob(ctx, attachments.ProcessorCompletionInput{Claim: *claim, Limits: reserve.Limits, PreviewPublicationIntent: previewIntent,
		Result: attachments.ProcessorResult{Source: claim.Source, Profile: claim.Profile, Code: attachments.ProcessorResultCodeClean, HasPreview: true, Preview: attachments.ManagedPreview{Blob: previewBlob, MediaType: attachments.ManagedPreviewMediaTypeTextUTF8}}}); err != nil {
		t.Fatalf("complete S3 processor: %v", err)
	}
	birthFixture := ImportAttachmentGCFixture{Runtime: data.Runtime, Gate: data.Gate}
	repository := newRevisionMutationAdmittedRepository(t, birthFixture, NewRecordAttachmentRevisionParticipant())
	command := revisionBirthBatchCommandForActor(t, ctx, birthFixture, recordsPostgresCompleteRevisionInput(t, "S3 unresolved upload", reserve.AttachmentID), "s3-unresolved-source", actor)
	command.DraftID, command.DraftETag = draft.DraftID, draft.ETag
	created, err := repository.CommitRevision(ctx, command)
	if err != nil {
		t.Fatalf("publish unresolved upload record: %v", err)
	}
	return S3PhysicalRecords{Actor: actor, RecordID: created.RecordID, Exclusive: written.Version, LegacyKey: key, LegacyVersion: temporaryVersion.VersionID}
}

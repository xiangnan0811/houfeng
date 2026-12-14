package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordplatform"
	"houfeng/internal/center/records"
)

// A committed dispatch may finish its physical write after the record fence,
// but its late return must not publish an upload part or settle quota.
func TestPostgresIntegrationLocalUploadReturnAfterRecordFence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	local := newLocalPublicationFixtureFor(t, ctx, fixture, fixture.admissionGate)
	drafts := NewPostgresRecordDraftRepository(local.pool, fixture.admissionGate)
	if err := drafts.ConfigureRecordMutationAuthorization(NewPostgresCollaborationMembershipReader(), newRecordsPostgresAuthorization(t, local.pool, fixture.admissionGate)); err != nil {
		t.Fatal(err)
	}
	birth := ImportAttachmentGCFixture{Runtime: local.pool, Gate: fixture.admissionGate}
	recordsRepo := newRevisionMutationAdmittedRepository(t, birth)
	record, err := recordsRepo.CommitRevision(ctx, revisionBirthBatchCommand(t, ctx, birth, recordsPostgresCompleteRevisionInput(t, "Upload fence record"), "upload-fence-record"))
	if err != nil {
		t.Fatal(err)
	}
	const draftID, uploadID, attachmentID = "rdf_uploadfence", "aup_uploadfence", "att_uploadfence"
	if _, err := drafts.CreateDraft(ctx, records.DraftCreateCommand{
		DraftID: draftID, ProjectID: "default", RecordID: record.RecordID, BaseRevisionID: record.RevisionID,
		AuthorID: recordsPostgresDraftAuthorID, Payload: recordsPostgresDraftPayload(t, "Upload fence draft"), Policy: records.DefaultDraftRetentionPolicy(),
	}); err != nil {
		t.Fatal(err)
	}
	actor, err := recordauth.NormalizeActorScope(recordauth.ActorScope{UserID: recordsPostgresDraftAuthorID, Role: recordauth.RoleProjectAdmin, ProjectID: recordauth.ProjectIDDefault})
	if err != nil {
		t.Fatal(err)
	}
	barrier := newImportWriteBarrier(local.local, true)
	writer, err := attachments.NewManagedBlobWriter(local.blob, attachments.BackendKindLocal, barrier)
	if err != nil {
		t.Fatal(err)
	}
	service, err := attachments.NewUploadService(drafts, local.repository, local.blob, attachments.UploadServiceOptions{
		Writer: writer, TransportKind: attachments.TransportKindLocal, Limits: attachments.DefaultLimits(), ProcessorMaxAttempts: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("upload bytes returned after record deletion fence")
	digest := sha256.Sum256(content)
	if _, err := service.CreateUpload(ctx, attachments.CreateUploadRequest{
		Actor: actor, DraftID: draftID, UploadID: uploadID, AttachmentID: attachmentID,
		DisplayName: "fence.txt", MediaType: "text/plain", DeclaredSizeBytes: int64(len(content)), ExpiresAt: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := service.PutContent(ctx, attachments.PutUploadContentRequest{
			Actor: actor, DraftID: draftID, UploadID: uploadID, ExpectedSHA256: digest, Content: bytes.NewReader(content),
		})
		result <- err
	}()
	var registration attachments.WriteRegistration
	select {
	case registration = <-barrier.registration:
	case err := <-result:
		t.Fatalf("upload ended before write registration: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var dispatch attachments.WriteDispatch
	select {
	case dispatch = <-barrier.dispatch:
	case err := <-result:
		t.Fatalf("upload ended before committed dispatch: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if registration.PublicationID == nil || registration.NamespaceID == nil || registration.IncarnationID == nil ||
		registration.DraftID == nil || *registration.DraftID != draftID {
		t.Fatalf("upload registration lacks its local draft route: %#v", registration)
	}
	assertAttachmentUploadWorkflowRowCounts(t, ctx, fixture, uploadID, 0, 0)
	// Snapshot business effects after upload preparation and before the fence;
	// the obligation return and an exact intent binding may still advance.
	snapshot := func() string {
		t.Helper()
		var state string
		err := fixture.db.QueryRow(ctx, `select jsonb_build_object(
			'upload',(select to_jsonb(u) from public.attachment_uploads u where upload_id=$1),
			'attachment',(select to_jsonb(a) from public.record_attachments a where attachment_id=$2),
			'parts',(select coalesce(jsonb_agg(to_jsonb(p) order by part_number),'[]'::jsonb) from public.attachment_upload_parts p where upload_id=$1),
			'jobs',(select coalesce(jsonb_agg(to_jsonb(j) order by processor_job_id),'[]'::jsonb) from public.attachment_processor_jobs j where upload_id=$1),
			'blobs',(select coalesce(jsonb_agg(to_jsonb(b) order by blob_key,object_version),'[]'::jsonb) from public.blob_objects b),
			'quota',(select to_jsonb(q) from public.attachment_quota_accounts q where project_id='default')
		)::text`, uploadID, attachmentID).Scan(&state)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	before := snapshot()
	object := recordplatform.ObjectRef{ProjectID: "default", ObjectKind: "record", ObjectID: record.RecordID}
	seedServingTestFence(t, ctx, fixture, object, "clock_timestamp()+interval '10 minutes'")
	close(barrier.release)
	select {
	case err := <-result:
		if !errors.Is(err, records.ErrRecordDeletionReserved) {
			t.Fatalf("late upload publication = %v, want record deletion reserved", err)
		}
	case <-ctx.Done():
		t.Fatal("upload did not finish after the fence: ", ctx.Err())
	}
	if _, err := service.CompleteUpload(ctx, attachments.CompleteUploadRequest{Actor: actor, DraftID: draftID, UploadID: uploadID}); !errors.Is(err, records.ErrRecordDeletionReserved) {
		t.Fatalf("complete fenced upload = %v, want record deletion reserved", err)
	}
	assertAttachmentUploadWorkflowRowCounts(t, ctx, fixture, uploadID, 0, 0)
	if after := snapshot(); after != before {
		t.Fatalf("late upload changed business effects:\nbefore %s\nafter  %s", before, after)
	}
	var version string
	var valid bool
	err = fixture.db.QueryRow(ctx, `select o.object_version,
		o.writer_instance::text=$2 and o.request_seq=$3 and o.project_id='default'
		and o.origin_kind='upload' and o.origin_id=$4 and o.origin_generation=1
		and o.record_id=$5 and o.record_epoch=e.delivery_epoch
		and o.publication_id=$6 and o.namespace_id::text=$7 and o.incarnation_id::text=$8
		and o.canonical_key=$9 and encode(o.sha256_digest,'hex')=$10 and o.size_bytes=$11
		and o.dispatch_id::text=$12 and o.dispatched_at is not null
		and o.outcome='materialized' and o.returned_at is not null and o.return_command is not null and o.published_at is null
		and (convert_from(o.return_command,'UTF8')::jsonb)->>'obligation_id'=o.obligation_id
		and (convert_from(o.return_command,'UTF8')::jsonb)->>'dispatch_id'=o.dispatch_id::text
		and (convert_from(o.return_command,'UTF8')::jsonb)->>'version'=o.object_version
		and (convert_from(o.return_command,'UTF8')::jsonb)->>'key'=o.canonical_key
		and (convert_from(o.return_command,'UTF8')::jsonb)->>'sha256'=encode(o.sha256_digest,'hex')
		and ((convert_from(o.return_command,'UTF8')::jsonb)->>'size')::bigint=o.size_bytes
		and (select count(*) from public.record_write_obligations where origin_kind='upload' and origin_id=$4)=1
		from public.record_write_obligations o join public.content_delivery_epochs e
		on e.project_id=o.project_id and e.object_kind='record' and e.object_id=o.record_id
		where o.obligation_id=$1`, registration.ObligationID, registration.WriterInstance, registration.RequestSeq,
		uploadID, record.RecordID, registration.PublicationID, registration.NamespaceID, registration.IncarnationID,
		registration.Key, registration.SHA256, registration.Size, dispatch.DispatchID).Scan(&version, &valid)
	if err != nil || !valid || dispatch.ObligationID != registration.ObligationID || dispatch.WriterInstance != registration.WriterInstance {
		t.Fatalf("late return did not preserve original dispatched identity: valid=%v version=%q error=%v", valid, version, err)
	}
	var intentValid, unavailable bool
	err = fixture.db.QueryRow(ctx, `select
		(p.publication_state='prepared' and p.obligation_id is null and p.object_version is null)
		or (p.publication_state='published' and p.obligation_id=$2 and p.object_version=$3),
		exists(select 1 from public.record_attachments a where a.attachment_id=$4 and a.attachment_state<>'available')
		from public.blob_publication_intents p where p.publication_id=$1 and p.owner_kind='upload' and p.owner_id=$5`,
		*registration.PublicationID, registration.ObligationID, version, attachmentID, uploadID).Scan(&intentValid, &unavailable)
	if err != nil || !intentValid || !unavailable {
		t.Fatalf("late intent identity or unavailable attachment invalid: intent=%v unavailable=%v error=%v", intentValid, unavailable, err)
	}
	written := attachments.ObjectVersion{Key: registration.Key, VersionID: version, SHA256: digest, SizeBytes: int64(len(content))}
	got, err := readAttachmentPublicationCrashBytes(ctx, local.blob, written)
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("late materialized bytes = %q, error = %v", got, err)
	}
}

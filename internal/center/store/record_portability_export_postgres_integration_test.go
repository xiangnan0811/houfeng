package store_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/portability"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/records"
	"houfeng/internal/center/store"
)

type exportStagingBarrier struct {
	attachments.BlobWriter
	staged  chan attachments.WrittenBlob
	release chan struct{}
}

func (barrier *exportStagingBarrier) Put(ctx context.Context, request attachments.WriteRequest, body io.Reader) (attachments.WrittenBlob, error) {
	written, err := barrier.BlobWriter.Put(ctx, request, body)
	if err != nil {
		return written, err
	}
	select {
	case barrier.staged <- written:
	case <-ctx.Done():
		return attachments.WrittenBlob{}, ctx.Err()
	}
	select {
	case <-barrier.release:
		return written, nil
	case <-ctx.Done():
		return attachments.WrittenBlob{}, ctx.Err()
	}
}

type exportPublicationResult struct {
	input store.PublishRecordExportArtifactInput
	err   error
}

type exportPublicationObserver struct {
	*store.PostgresRecordPortabilityRepository
	result chan exportPublicationResult
}

func (observer *exportPublicationObserver) PublishExportArtifact(ctx context.Context, input store.PublishRecordExportArtifactInput) (store.RecordExportArtifact, error) {
	artifact, err := observer.PostgresRecordPortabilityRepository.PublishExportArtifact(ctx, input)
	observer.result <- exportPublicationResult{input: input, err: err}
	return artifact, err
}

// This exercises the actual consumer, record authorization, direct-runtime
// PostgreSQL repository and existing managed staging path. It does not claim
// independent physical-drain or issued-deletion acceptance.
func TestPostgresIntegrationExportConsumerWorkflow(t *testing.T) {
	ctx, fixture := newImportGCTestFixture(t, attachments.BackendKindLocal, false)
	parent, actor := store.SeedExportWorkflowRecord(t, ctx, fixture)
	fencedParent, _ := store.SeedFencedExportWorkflowRecord(t, ctx, fixture)
	witness, err := store.NewWitnessedRecordSubjectTombstoneReader("", recordauth.ProjectIDDefault, nil, fixture.Runtime)
	if err != nil {
		t.Fatal(err)
	}
	subjects, err := records.NewSubjectAdapterRegistry([]records.SubjectSourceAdapter{
		store.NewVPSRecordSubjectAdapter(store.NewPostgresVPSAssetRepository(fixture.Runtime)),
		store.NewMonitoringInstanceRecordSubjectAdapter(store.NewPostgresMonitoringInstanceRepository(fixture.Runtime)),
		store.NewTargetRecordSubjectAdapter(store.NewPostgresTargetRepository(fixture.Runtime)),
	})
	if err != nil {
		t.Fatal(err)
	}
	authorization := store.NewPostgresCurrentRecordAuthorizationSource(
		fixture.Runtime, store.NewRecordSubjectReadResolver(subjects, witness), fixture.Gate,
	)
	repository, err := store.NewPostgresRecordRepository(fixture.Runtime, fixture.Gate, nil, authorization, nil)
	if err != nil {
		t.Fatal(err)
	}
	read, err := records.NewRecordReadService(authorization, authorization, repository)
	if err != nil {
		t.Fatal(err)
	}
	birth, err := recordbirth.NewCoordinator(store.NewPostgresRecordBirthRepository(fixture.Runtime, fixture.Gate, nil), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	revisions, err := records.NewRevisionService(subjects, authorization, repository, birth)
	if err != nil {
		t.Fatal(err)
	}
	application, err := records.NewApplication(read, revisions, importDestinationLifecycleStub{}, importDestinationDraftStub{}, records.ApplicationOptions{
		IdempotencyOwnerID: "export_workflow_test", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	jobs := store.NewPostgresRecordPortabilityRepository(fixture.Runtime, fixture.Gate, witness, nil)
	service, err := portability.NewService(portability.Options{
		Enabled: true, BackendKind: string(attachments.BackendKindLocal), Documents: application, Jobs: jobs,
		Staging: portability.NewLeasedBlobStore(fixture.Blobs, fixture.Writer),
	})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := service.Preview(ctx, portability.PreviewRequest{
		Actor: actor, RecordID: parent.RecordID, IdempotencyKey: "export-real-workflow",
		ExportKind: portability.ExportKindMarkdown, ExportMode: portability.ExportModeSafe,
	})
	if err != nil {
		t.Fatalf("preview real export: %v", err)
	}
	created, err := service.Create(ctx, portability.CreateRequest{
		Actor: actor, PreviewID: preview.PreviewID, PreviewToken: preview.PreviewToken, InventoryDigest: preview.InventoryDigest,
	})
	if err != nil || created.ExportID != preview.PreviewID || created.JobState != store.RecordExportJobStatePublished {
		t.Fatalf("create real export = %#v, %v", created, err)
	}
	publishedArtifact, err := jobs.LoadExportArtifact(ctx, created.ExportID)
	if err != nil {
		t.Fatalf("load published export artifact: %v", err)
	}
	content, err := service.OpenContent(ctx, actor, created.ExportID)
	if err != nil {
		t.Fatalf("open real export: %v", err)
	}
	defer content.Body.Close()
	payload, err := io.ReadAll(content.Body)
	if err != nil || content.MediaType != "text/markdown" || int64(len(payload)) != content.ByteSize ||
		!strings.Contains(string(payload), "Export workflow") {
		t.Fatalf("read real export: media=%q size=%d bytes=%d err=%v", content.MediaType, content.ByteSize, len(payload), err)
	}
	if err := content.Body.Close(); err != nil {
		t.Fatal(err)
	}
	blocked, err := service.Preview(ctx, portability.PreviewRequest{
		Actor: actor, RecordID: fencedParent.RecordID, IdempotencyKey: "export-real-fenced",
		ExportKind: portability.ExportKindMarkdown, ExportMode: portability.ExportModeSafe,
	})
	if err != nil {
		t.Fatalf("prepare export before fence: %v", err)
	}
	barrier := &exportStagingBarrier{BlobWriter: fixture.Writer, staged: make(chan attachments.WrittenBlob, 1), release: make(chan struct{})}
	publication := &exportPublicationObserver{PostgresRecordPortabilityRepository: jobs, result: make(chan exportPublicationResult, 1)}
	stagedService, err := portability.NewService(portability.Options{
		Enabled: true, BackendKind: string(attachments.BackendKindLocal), Documents: application, Jobs: publication,
		Staging: portability.NewLeasedBlobStore(fixture.Blobs, barrier),
	})
	if err != nil {
		t.Fatal(err)
	}
	late, err := stagedService.Preview(ctx, portability.PreviewRequest{
		Actor: actor, RecordID: fencedParent.RecordID, IdempotencyKey: "export-real-staged-fenced",
		ExportKind: portability.ExportKindMarkdown, ExportMode: portability.ExportModeSafe,
	})
	if err != nil {
		t.Fatalf("prepare staged export before fence: %v", err)
	}
	createCtx, cancelCreate := context.WithCancel(ctx)
	createDone := make(chan struct{})
	defer func() {
		cancelCreate()
		select {
		case <-createDone:
		case <-ctx.Done():
		}
	}()
	createResult := make(chan error, 1)
	go func() {
		defer close(createDone)
		_, err := stagedService.Create(createCtx, portability.CreateRequest{
			Actor: actor, PreviewID: late.PreviewID, PreviewToken: late.PreviewToken, InventoryDigest: late.InventoryDigest,
		})
		createResult <- err
	}()
	var written attachments.WrittenBlob
	select {
	case written = <-barrier.staged:
	case err := <-createResult:
		t.Fatalf("export ended before staging barrier: %v", err)
	case <-ctx.Done():
		t.Fatalf("waiting for staged export: %v", ctx.Err())
	}
	if written.Version.Key == publishedArtifact.BlobKey {
		t.Fatalf("fenced export shares published artifact key %q", written.Version.Key)
	}
	assertStaged := func() string {
		t.Helper()
		var retained bool
		err := fixture.Runtime.QueryRow(ctx, `select coalesce(origin_kind='export_artifact' and origin_id=$2 and record_id=$3
			and namespace_id::text=$4 and canonical_key=$5 and object_version=$6 and sha256_digest=$7 and size_bytes=$8
			and outcome='materialized' and returned_at is not null and published_at is null, false)
			from public.record_write_obligations where obligation_id=$1`, written.ObligationID, late.PreviewID, fencedParent.RecordID,
			written.NamespaceID, written.Version.Key, written.Version.VersionID, written.Version.SHA256[:], written.Version.SizeBytes).Scan(&retained)
		if err != nil || !retained {
			t.Fatalf("staged obligation identity retained=%t: %v", retained, err)
		}
		var obligation string
		if err := fixture.Runtime.QueryRow(ctx, `select to_jsonb(o)::text from public.record_write_obligations o where obligation_id=$1`, written.ObligationID).Scan(&obligation); err != nil {
			t.Fatalf("read full staged obligation: %v", err)
		}
		reader, err := fixture.Blobs.Open(ctx, written.Version, attachments.FullByteRange())
		if err != nil {
			t.Fatalf("open staged bytes: %v", err)
		}
		bytes, readErr := io.ReadAll(reader)
		closeErr := reader.Close()
		if readErr != nil || closeErr != nil || int64(len(bytes)) != written.Version.SizeBytes || sha256.Sum256(bytes) != written.Version.SHA256 || !strings.Contains(string(bytes), "Export workflow") {
			t.Fatalf("staged bytes size=%d read=%v close=%v", len(bytes), readErr, closeErr)
		}
		return obligation
	}
	beforeObligation := assertStaged()
	if err := store.SeedExportWorkflowFence(ctx, fixture, fencedParent.RecordID); err != nil {
		t.Fatalf("seed committed consumer deletion fence: %v", err)
	}
	close(barrier.release)
	select {
	case err := <-createResult:
		if !errors.Is(err, portability.ErrExportUnavailable) {
			t.Fatalf("create staged export after deletion fence = %v", err)
		}
	case <-ctx.Done():
		t.Fatalf("waiting for fenced export: %v", ctx.Err())
	}
	select {
	case result := <-publication.result:
		if !errors.Is(result.err, store.ErrRecordPortabilityUnavailable) || result.input.ExportJobID != late.PreviewID ||
			result.input.ObligationID != written.ObligationID || result.input.NamespaceID != written.NamespaceID ||
			result.input.BlobKey != written.Version.Key || result.input.ObjectVersionID != written.Version.VersionID ||
			result.input.SHA256 != written.Version.SHA256 || result.input.ByteSize != uint64(written.Version.SizeBytes) {
			t.Fatalf("fenced publication input=%#v error=%v", result.input, result.err)
		}
	default:
		t.Fatal("fenced export did not attempt artifact publication")
	}
	if afterObligation := assertStaged(); afterObligation != beforeObligation {
		t.Fatalf("staged obligation changed after denied publication: before=%s after=%s", beforeObligation, afterObligation)
	}
	stagedJob, err := jobs.LoadExportJob(ctx, late.PreviewID)
	if err != nil || stagedJob.JobState != store.RecordExportJobStateStaging {
		t.Fatalf("staged fenced job = %#v, %v", stagedJob, err)
	}
	if _, err := jobs.LoadExportArtifact(ctx, late.PreviewID); !errors.Is(err, store.ErrRecordExportNotFound) {
		t.Fatalf("staged fenced artifact lookup = %v", err)
	}
	var artifactCount int
	if err := fixture.Runtime.QueryRow(ctx, `select count(*) from public.record_export_artifacts where export_job_id=$1`, late.PreviewID).Scan(&artifactCount); err != nil || artifactCount != 0 {
		t.Fatalf("staged fenced artifact rows = %d, %v", artifactCount, err)
	}
	if _, err := stagedService.Get(ctx, actor, late.PreviewID); !errors.Is(err, portability.ErrExportNotFound) {
		t.Fatalf("staged fenced public export = %v", err)
	}
	if content, err := stagedService.OpenContent(ctx, actor, late.PreviewID); !errors.Is(err, portability.ErrExportNotFound) {
		if err == nil {
			content.Body.Close()
		}
		t.Fatalf("staged fenced public download = %v", err)
	}
	_, err = service.Create(ctx, portability.CreateRequest{
		Actor: actor, PreviewID: blocked.PreviewID, PreviewToken: blocked.PreviewToken, InventoryDigest: blocked.InventoryDigest,
	})
	if !errors.Is(err, portability.ErrExportUnavailable) {
		t.Fatalf("create after deletion fence = %v", err)
	}
	job, err := jobs.LoadExportJob(ctx, blocked.PreviewID)
	if err != nil || job.JobState != store.RecordExportJobStatePreviewed {
		t.Fatalf("fenced consumer job = %#v, %v", job, err)
	}
	if _, err := jobs.LoadExportArtifact(ctx, blocked.PreviewID); !errors.Is(err, store.ErrRecordExportNotFound) {
		t.Fatalf("fenced consumer artifact lookup = %v", err)
	}
}

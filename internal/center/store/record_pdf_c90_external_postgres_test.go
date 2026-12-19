//go:build linux

package store_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/portability"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/records"
	"houfeng/internal/center/store"
)

func TestPostgresIntegrationC90PDFCleanup(t *testing.T) {
	store.RunC90PDFCleanup(t, func(t *testing.T, ctx context.Context, data store.ImportAttachmentGCFixture, actor recordauth.ActorScope, id, scenario string) {
		t.Helper()
		witness, err := store.NewWitnessedRecordSubjectTombstoneReader("", recordauth.ProjectIDDefault, nil, data.Runtime)
		if err != nil {
			t.Fatal(err)
		}
		subjects, err := records.NewSubjectAdapterRegistry([]records.SubjectSourceAdapter{
			store.NewVPSRecordSubjectAdapter(store.NewPostgresVPSAssetRepository(data.Runtime)),
			store.NewMonitoringInstanceRecordSubjectAdapter(store.NewPostgresMonitoringInstanceRepository(data.Runtime)),
			store.NewTargetRecordSubjectAdapter(store.NewPostgresTargetRepository(data.Runtime)),
		})
		if err != nil {
			t.Fatal(err)
		}
		authorization := store.NewPostgresCurrentRecordAuthorizationSource(data.Runtime, store.NewRecordSubjectReadResolver(subjects, witness), data.Gate)
		repository, err := store.NewPostgresRecordRepository(data.Runtime, data.Gate, nil, authorization, nil)
		if err != nil {
			t.Fatal(err)
		}
		read, err := records.NewRecordReadService(authorization, authorization, repository)
		if err != nil {
			t.Fatal(err)
		}
		birth, err := recordbirth.NewCoordinator(store.NewPostgresRecordBirthRepository(data.Runtime, data.Gate, nil), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		revisions, err := records.NewRevisionService(subjects, authorization, repository, birth)
		if err != nil {
			t.Fatal(err)
		}
		application, err := records.NewApplication(read, revisions, importDestinationLifecycleStub{}, importDestinationDraftStub{}, records.ApplicationOptions{IdempotencyOwnerID: "c90_pdf_export", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		jobs := store.NewPostgresRecordPortabilityRepository(data.Runtime, data.Gate, witness, nil)
		service, err := portability.NewService(portability.Options{Enabled: true, BackendKind: string(attachments.BackendKindLocal), Documents: application, Jobs: jobs, Staging: portability.NewLeasedBlobStore(data.Blobs, data.Writer), PDF: portability.NewIsolatedDocumentPDFRenderer("")})
		if err != nil {
			t.Fatal(err)
		}
		kind := portability.ExportKindPDF
		if strings.HasPrefix(scenario, "markdown") {
			kind = portability.ExportKindMarkdown
		}
		if strings.HasPrefix(scenario, "archive") {
			kind = portability.ExportKindArchive
		}
		preview, err := service.Preview(ctx, portability.PreviewRequest{Actor: actor, RecordID: id, IdempotencyKey: "c90-" + id, ExportKind: kind, ExportMode: portability.ExportModeSafe})
		if err != nil {
			t.Fatalf("export preview: %v", err)
		}
		if strings.HasPrefix(scenario, "pdf_preview") || strings.HasPrefix(scenario, "pdf_staging") || scenario == "pdf_expired" {
			return
		}
		result, err := service.Create(ctx, portability.CreateRequest{Actor: actor, PreviewID: preview.PreviewID, PreviewToken: preview.PreviewToken, InventoryDigest: preview.InventoryDigest})
		if err != nil || result.JobState != store.RecordExportJobStatePublished {
			t.Fatalf("export publication state=%s: %v", result.JobState, err)
		}
		if scenario == "pdf_revoked" {
			if err := service.Revoke(ctx, actor, result.ExportID); err != nil {
				t.Fatalf("revoke export: %v", err)
			}
		}
	}, func(repository *store.PostgresRecordDeletionRepository) (recorddeletion.Adapter, error) {
		return portability.NewDeletionAdapter(repository)
	})
}

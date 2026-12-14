package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/recorddeletion"
)

// The local commands must reject a cutover marker even when an operation was
// issued before C87 or an empty attachment preparation already exists.
func TestPostgresIntegrationC87LocalAttachmentLegacyCutover(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	// The fixture selects the C87 catalog through its S3 store; this test uses
	// only the local namespace and does not contact the configured endpoint.
	client, err := minio.New("127.0.0.1:9000", &minio.Options{Creds: credentials.NewStaticV4("fixture", "fixture-secret", ""), Secure: false})
	if err != nil {
		t.Fatal(err)
	}
	s3, err := attachments.NewS3BlobStore(client, "c87-local-guard")
	if err != nil {
		t.Fatal(err)
	}
	fixture := newClientCapabilityFixture(t, ctx, s3)
	blob, err := newPostgresLocalBlobStore(t, ctx, fixture.Data.platform, filepath.Join(t.TempDir(), "blob-root"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		prepared bool
	}{
		{"unprepared", false},
		{"prepared", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture.Data.RefreshHeartbeat()
			record := seedAdmittedOutboxRecord(t, ctx, fixture.Data.Runtime, fixture.Data.Gate, "c87local"+tc.name)
			expiry := issueV2WorkerFixture(t, ctx, fixture.Data.platform, fixture.Data.Runtime, record.RecordID, "c87local"+tc.name)
			waitTx, err := fixture.Data.platform.db.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			waitV2DeadlineInTransaction(t, ctx, fixture.Data.platform, waitTx, expiry)
			if err := waitTx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			worker := NewPostgresRecordDeletionRepository(fixture.Worker, fixture.WorkerGate)
			claim, err := worker.ClaimV2DeletionWork(ctx, recorddeletion.DeletionWorkClaimInput{OwnerID: "c87_local_guard", OwnerLeaseDuration: time.Minute})
			if err != nil || claim == nil || claim.Operation.Object.ObjectID != record.RecordID {
				t.Fatalf("claim issued operation: %v, %v", claim, err)
			}
			surface := recorddeletion.RecordAttachmentsSurfaceDigest()
			body, err := json.Marshal(map[string]any{
				"operation_id": claim.Operation.OperationID, "operation_owner_id": claim.Owner.OwnerID,
				"operation_generation": claim.Owner.Generation, "operation_expires_at": claim.Owner.ExpiresAt,
				"namespace_id": blob.Namespace().NamespaceID, "incarnation_id": blob.Namespace().IncarnationID,
				"record_id": record.RecordID, "reservation_id": claim.Operation.ReservationID,
				"fence_epoch": claim.Operation.FenceEpoch, "surface_digest": hex.EncodeToString(surface[:]),
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.prepared {
				if _, err := fixture.Worker.Exec(ctx, `select public.local_attachment_purge_prepare($1::bytea)`, body); err != nil {
					t.Fatalf("prepare empty local attachment inventory: %v", err)
				}
			}
			var responsible bool
			if err := fixture.Data.platform.db.QueryRow(ctx, `select record_platform_internal.record_deletion_responsibilities_v2($1,'default',$2)`, claim.Operation.OperationID, record.RecordID).Scan(&responsible); err != nil || !responsible {
				t.Fatalf("unaffected empty local responsibility = %t: %v", responsible, err)
			}
			if _, err := fixture.Data.platform.db.Exec(ctx, `insert into record_platform_internal.s3_legacy_cutover_records(record_id) values($1)`, record.RecordID); err != nil {
				t.Fatal(err)
			}
			if err := fixture.Data.platform.db.QueryRow(ctx, `select record_platform_internal.record_deletion_responsibilities_v2($1,'default',$2)`, claim.Operation.OperationID, record.RecordID).Scan(&responsible); err != nil || responsible {
				t.Fatalf("cutover responsibility = %t: %v", responsible, err)
			}
			snapshot := func() string {
				t.Helper()
				var value string
				if err := fixture.Data.platform.db.QueryRow(ctx, `select jsonb_build_object(
				 'quota',(select to_jsonb(q) from public.attachment_quota_accounts q where project_id='default'),
				 'preparation',(select to_jsonb(p) from public.attachment_purge_preparations p where operation_id=$1),
				 'targets',(select coalesce(jsonb_agg(to_jsonb(t)),'[]'::jsonb) from public.attachment_purge_targets t where operation_id=$1),
				 'receipts',(select coalesce(jsonb_agg(to_jsonb(r)),'[]'::jsonb) from public.attachment_purge_receipts r where operation_id=$1))::text`, claim.Operation.OperationID).Scan(&value); err != nil {
					t.Fatal(err)
				}
				return value
			}
			before := snapshot()
			commands := []string{"local_attachment_purge_prepare"}
			if tc.prepared {
				commands = append(commands, "local_attachment_purge_complete", "local_attachment_purge_verify")
			}
			for _, command := range commands {
				_, err := fixture.Worker.Exec(ctx, `select public.`+command+`($1::bytea)`, body)
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != "55000" || pgErr.Message != "legacy S3 upload closure unresolved" {
					t.Fatalf("%s error = %v; want legacy closure refusal", command, err)
				}
			}
			if after := snapshot(); after != before {
				t.Fatalf("refused local purge changed quota, preparation, targets or receipts\nbefore: %s\nafter:  %s", before, after)
			}
		})
	}
}

package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"

	"houfeng/internal/center/attachments"
)

func TestPostgresMinIOIntegrationRecordDeletionV2UploadRecovery(t *testing.T) {
	if os.Getenv("HOUFENG_POSTGRES_INTEGRATION") != "1" || os.Getenv("HOUFENG_MINIO_INTEGRATION") != "1" {
		t.Skip("PostgreSQL and MinIO integration required")
	}
	ctx := context.Background()
	fixture := newAdmittedCoreRecordFixture(t, ctx)
	pool := fixture.openDirectRuntimePool(t, ctx, "upload-recovery", 2)
	repository := NewPostgresAttachmentRepository(pool)
	client, bucket := newAttachmentUploadWorkflowMinIO(t)
	blob, err := attachments.NewS3BlobStore(client, bucket)
	if err != nil {
		t.Fatal(err)
	}
	route, err := blob.GCStorageIdentity()
	if err != nil {
		t.Fatal(err)
	}
	binding := hex.EncodeToString(route[:])
	var principal string
	if err := pool.QueryRow(ctx, `select session_user`).Scan(&principal); err != nil {
		t.Fatal(err)
	}

	// Seed the durable state left after the originating upload and publication
	// disappeared. No root rows are needed to recover the original dispatch.
	seed := func(index int, body []byte, owner string) attachments.WriteObligation {
		t.Helper()
		digest := sha256.Sum256(body)
		id := fmt.Sprintf("rwo_%032x", index)
		writer := localBlobFixtureUUID(t)
		dispatch := localBlobFixtureUUID(t)
		registration := attachments.WriteRegistration{
			WriteOrigin:  attachments.WriteOrigin{Kind: "upload", ID: fmt.Sprintf("aup_recovery%d", index), Generation: 1},
			ObligationID: id, WriterInstance: writer, RequestSeq: 1, ProjectID: "default",
			BackendKind: attachments.BackendKindS3, StorageBinding: &binding,
			Key: "sha256/" + hex.EncodeToString(digest[:]), SHA256: hex.EncodeToString(digest[:]), Size: int64(len(body)),
		}
		command, err := json.Marshal(registration)
		if err != nil {
			t.Fatal(err)
		}
		var dispatched time.Time
		err = fixture.db.QueryRow(ctx, `insert into public.record_write_obligations
			(obligation_id,writer_instance,request_seq,writer_principal,project_id,origin_kind,origin_id,origin_generation,
			 backend_kind,storage_binding,canonical_key,sha256_digest,size_bytes,registration_command,dispatch_id,dispatched_at,quota_settlement_id)
			values ($1,$2,1,$3,'default','upload',$4,1,'s3',decode($5,'hex'),$6,$7,$8,$9,$10,clock_timestamp(),$1)
			returning dispatched_at`, id, writer, owner, registration.ID, binding, registration.Key, digest[:], len(body), command, dispatch).Scan(&dispatched)
		if err != nil {
			t.Fatal(err)
		}
		return attachments.WriteObligation{ID: id, WriterInstance: writer, RequestSeq: 1, ProjectID: "default",
			BackendKind: attachments.BackendKindS3, StorageBinding: &binding, Key: registration.Key, SHA256: registration.SHA256,
			Size: registration.Size, DispatchID: &dispatch, DispatchedAt: &dispatched, Outcome: "registered"}
	}
	missing := seed(1, []byte("missing upload"), principal)
	mismatchBody := []byte("matching bytes without dispatch metadata")
	mismatch := seed(2, mismatchBody, principal)
	goodBody := []byte("the PUT succeeded but its response was lost")
	good := seed(3, goodBody, principal)
	foreign := seed(4, []byte("foreign principal"), "foreign_recovery_principal")

	if _, err := client.PutObject(ctx, bucket, mismatch.Key, bytes.NewReader(mismatchBody), int64(len(mismatchBody)), minio.PutObjectOptions{DisableMultipart: true}); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(goodBody)
	written, err := blob.PutUploadDispatch(ctx, good, attachments.PutRequest{ExpectedSHA256: digest, ExpectedSizeBytes: int64(len(goodBody))}, bytes.NewReader(goodBody))
	if err != nil {
		t.Fatal(err)
	}
	// The successful provider response is deliberately not recorded. The next
	// reconciler represents a fresh process with no writer memory.
	if _, err := fixture.db.Exec(ctx, `insert into public.blob_publication_intents
		(publication_id,project_id,owner_kind,owner_id,owner_generation,blob_key,sha256_digest,size_bytes,backend_kind,publication_state,publish_expires_at)
		values ('bpi_recoverymissing','default','upload','aup_recovery1',1,$1,decode($2,'hex'),$3,'s3','prepared',clock_timestamp()-interval '1 minute')`, missing.Key, missing.SHA256, missing.Size); err != nil {
		t.Fatal(err)
	}
	claimRequest := attachments.BlobPublicationCleanupClaimRequest{
		ProjectID: "default", BackendKind: attachments.BackendKindS3, CleanupOwnerID: "recovery_test", OwnerLeaseDuration: attachments.DefaultBlobPublicationCleanupLeaseDuration,
	}
	for _, state := range []string{"prepared", "retry_wait", "cleanup_claimed"} {
		if state != "prepared" {
			if _, err := fixture.db.Exec(ctx, `update public.blob_publication_intents
				set publication_state=$1,cleanup_owner_id='old_owner',cleanup_generation=1,attempt=1,
				cleanup_lease_expires_at=clock_timestamp()-interval '1 minute',
				retry_at=case when $1='retry_wait' then clock_timestamp()-interval '1 minute' else null end
				where publication_id='bpi_recoverymissing'`, state); err != nil {
				t.Fatal(err)
			}
		}
		claim, err := repository.ClaimBlobPublicationCleanup(ctx, claimRequest)
		if err != nil || claim != nil {
			t.Fatalf("pending upload allowed %s cleanup: %#v, %v", state, claim, err)
		}
	}
	if _, err := fixture.db.Exec(ctx, `update public.blob_publication_intents
		set publication_state='prepared',cleanup_owner_id='',cleanup_generation=0,attempt=0,
		cleanup_lease_expires_at=null,retry_at=null where publication_id='bpi_recoverymissing'`); err != nil {
		t.Fatal(err)
	}
	reconciler, err := attachments.NewBlobPublicationReconciler(repository, blob, blob, attachments.BlobPublicationReconcilerConfig{
		ProjectID: "default", BackendKind: attachments.BackendKindS3, CleanupOwnerID: "recovery_test", RetryDelay: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		worked, err := reconciler.RunOnce(ctx)
		if err != nil || worked != (i == 2) {
			t.Fatalf("recovery pass %d = %t, %v", i, worked, err)
		}
	}
	for _, obligation := range []attachments.WriteObligation{missing, mismatch, good, foreign} {
		var outcome string
		var returned *time.Time
		var version *string
		if err := fixture.db.QueryRow(ctx, `select outcome,returned_at,object_version from public.record_write_obligations where obligation_id=$1`, obligation.ID).Scan(&outcome, &returned, &version); err != nil {
			t.Fatal(err)
		}
		if obligation.ID == good.ID {
			if outcome != "materialized" || returned == nil || version == nil || *version != written.VersionID {
				t.Fatalf("lost-response recovery = %s %v %v", outcome, returned, version)
			}
		} else if outcome != "registered" || returned != nil || version != nil {
			t.Fatalf("unproven upload %s settled: %s %v %v", obligation.ID, outcome, returned, version)
		}
	}
	versions := 0
	for object := range client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Prefix: good.Key, Recursive: true, WithVersions: true}) {
		if object.Err != nil {
			t.Fatal(object.Err)
		}
		if object.Key == good.Key {
			versions++
		}
	}
	if versions != 1 {
		t.Fatalf("recovery wrote additional versions: got %d", versions)
	}
	var state string
	if err := fixture.db.QueryRow(ctx, `select publication_state from public.blob_publication_intents where publication_id='bpi_recoverymissing'`).Scan(&state); err != nil || state != "prepared" {
		t.Fatalf("pending publication state = %q, %v", state, err)
	}
	t.Run("center_lost_response_restart", testCenterS3LostResponseRestart)
	t.Run("center_live_retry_after_recovery", testCenterS3LiveRetryAfterRecovery)
	t.Run("overlap_after_empty_part_read", testS3UploadRetryAfterConcurrentPart)
}

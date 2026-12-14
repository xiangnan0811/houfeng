package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"houfeng/internal/center/attachments"
)

var errRecoveryInjectedNetwork = errors.New("test: S3 response unavailable")

type uploadRecoveryLostResponseTransport struct {
	base http.RoundTripper
	lost atomic.Bool
	puts atomic.Int32
}

func (transport *uploadRecoveryLostResponseTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	canonical := strings.Contains(request.URL.Path, "/sha256/")
	if canonical && transport.lost.Load() && (request.Method == http.MethodHead || request.Method == http.MethodGet) {
		return nil, errRecoveryInjectedNetwork
	}
	if canonical && request.Method == http.MethodPut {
		transport.puts.Add(1)
		response, err := transport.base.RoundTrip(request)
		if err == nil && response.StatusCode >= 200 && response.StatusCode < 300 {
			response.Body.Close()
			transport.lost.Store(true)
			return nil, errRecoveryInjectedNetwork
		}
		return response, err
	}
	return transport.base.RoundTrip(request)
}

func testCenterS3LostResponseRestart(t *testing.T) {
	testCenterS3LostResponse(t, false)
}

func testCenterS3LiveRetryAfterRecovery(t *testing.T) {
	testCenterS3LostResponse(t, true)
}

func testCenterS3LostResponse(t *testing.T, retainRoot bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	fixture := newRecordsPostgresFixture(t, ctx)
	pool := fixture.openDirectRuntimePool(t, ctx, "center-upload-recovery", 2)
	repository := NewPostgresAttachmentRepository(pool)
	actor := attachmentUploadWorkflowActor(t)
	const draftID, uploadID = "rdf_uploadrecover", "aup_uploadrecover"
	seedAttachmentDraft(t, ctx, fixture, draftID, actor.UserID)
	client, bucket := newAttachmentUploadWorkflowMinIO(t)
	secure := false
	if value := os.Getenv("HOUFENG_MINIO_SECURE"); value != "" {
		var err error
		secure, err = strconv.ParseBool(value)
		if err != nil {
			t.Fatal(err)
		}
	}
	base, err := minio.DefaultTransport(secure)
	if err != nil {
		t.Fatal(err)
	}
	transport := &uploadRecoveryLostResponseTransport{base: base}
	faultClient, err := minio.New(os.Getenv("HOUFENG_MINIO_ENDPOINT"), &minio.Options{
		Creds:  credentials.NewStaticV4(os.Getenv("HOUFENG_MINIO_ACCESS_KEY"), os.Getenv("HOUFENG_MINIO_SECRET_KEY"), ""),
		Secure: secure, Transport: transport,
	})
	if err != nil {
		t.Fatal(err)
	}
	faultBlob, err := attachments.NewS3BlobStore(faultClient, bucket)
	if err != nil {
		t.Fatal(err)
	}
	service := newAttachmentUploadWorkflowService(t, fixture, repository, faultBlob, attachments.TransportKindS3, actor, draftID, time.Now)
	body := []byte("real Center upload with a lost successful S3 response")
	expiresAt := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	_, err = service.CreateUpload(ctx, attachments.CreateUploadRequest{
		Actor: actor, DraftID: draftID, UploadID: uploadID, AttachmentID: "att_uploadrecover",
		DisplayName: "recovery.txt", MediaType: "text/plain", DeclaredSizeBytes: int64(len(body)), ExpiresAt: expiresAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if retainRoot {
		if !t.Run("draft_before_blob_fence", func(t *testing.T) {
			holderPool := fixture.openDirectRuntimePool(t, ctx, "upload-recovery-draft-holder", 1)
			waiterPool := fixture.openDirectRuntimePool(t, ctx, "upload-recovery-draft-waiter", 1)
			holder, err := holderPool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = holder.Rollback(ctx) }()
			if _, err := holder.Exec(ctx, `select draft_id from public.record_drafts where draft_id=$1 for update`, draftID); err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(body)
			request := attachments.BlobPublicationPrepareRequest{
				ProjectID: "default", OwnerKind: attachments.BlobPublicationOwnerUpload, OwnerID: uploadID, OwnerGeneration: 1,
				Target:           attachments.BlobPublicationTarget{Key: fmt.Sprintf("sha256/%x", digest), SHA256: digest, SizeBytes: int64(len(body)), BackendKind: attachments.BackendKindS3},
				PublishExpiresAt: expiresAt,
			}
			result := make(chan error, 1)
			go func() {
				_, err := NewPostgresAttachmentRepository(waiterPool).PrepareBlobPublication(ctx, request)
				result <- err
			}()
			waitForRecordPlatformBackendLock(t, ctx, fixture.db, "upload-recovery-draft-waiter")
			if _, err := holder.Exec(ctx, `select public.record_revision_blob_fence()`); err != nil {
				t.Fatalf("draft holder could not acquire Blob fence: %v", err)
			}
			if err := holder.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := waitForRecordPlatformResult(t, result, "publication preparation after draft release"); err != nil {
				t.Fatalf("prepare publication after draft release: %v", err)
			}
		}) {
			return
		}
	}
	_, err = service.PutContent(ctx, attachments.PutUploadContentRequest{
		Actor: actor, DraftID: draftID, UploadID: uploadID, ExpectedSHA256: sha256.Sum256(body), Content: bytes.NewReader(body),
	})
	if err == nil || !transport.lost.Load() || transport.puts.Load() != 1 {
		t.Fatalf("lost PUT response: err=%v lost=%t canonical PUTs=%d", err, transport.lost.Load(), transport.puts.Load())
	}
	var id, writer, dispatch, key, digest, state, publicationID string
	var returned *time.Time
	var size int64
	err = fixture.db.QueryRow(ctx, `select obligation_id,writer_instance::text,dispatch_id::text,canonical_key,
		encode(sha256_digest,'hex'),size_bytes,outcome,returned_at,publication_id
		from public.record_write_obligations where origin_kind='upload' and origin_id=$1`, uploadID).
		Scan(&id, &writer, &dispatch, &key, &digest, &size, &state, &returned, &publicationID)
	if err != nil || state != "registered" || returned != nil {
		t.Fatalf("original durable dispatch = %s returned=%v error=%v", state, returned, err)
	}
	// One restart retains the live owner; the other proves recovery after its
	// root has disappeared while the obligation remains durable.
	if !retainRoot {
		if _, err := fixture.db.Exec(ctx, `delete from public.attachment_uploads where upload_id=$1`, uploadID); err != nil {
			t.Fatalf("remove original upload root: %v", err)
		}
	}
	cleanBlob, err := attachments.NewS3BlobStore(client, bucket)
	if err != nil {
		t.Fatal(err)
	}
	restarted := NewPostgresAttachmentRepository(pool)
	reconciler, err := attachments.NewBlobPublicationReconciler(restarted, cleanBlob, cleanBlob, attachments.BlobPublicationReconcilerConfig{
		ProjectID: "default", BackendKind: attachments.BackendKindS3, CleanupOwnerID: "center_recovery", RetryDelay: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	worked, err := reconciler.RunOnce(ctx)
	if err != nil || !worked {
		t.Fatalf("restart recovery = %t, %v", worked, err)
	}
	var version *string
	var returnCommand []byte
	err = fixture.db.QueryRow(ctx, `select outcome,returned_at,object_version,return_command from public.record_write_obligations where obligation_id=$1`, id).
		Scan(&state, &returned, &version, &returnCommand)
	if err != nil || state != "materialized" || returned == nil || version == nil || *version == "" {
		t.Fatalf("recovered dispatch = %s returned=%v version=%v error=%v", state, returned, version, err)
	}
	expected, err := json.Marshal(attachments.WriteReturn{WriteIdentity: attachments.WriteIdentity{ObligationID: id, WriterInstance: writer},
		DispatchID: dispatch, Outcome: "materialized", Version: version, Key: key, SHA256: digest, Size: size})
	if err != nil || !bytes.Equal(returnCommand, expected) {
		t.Fatalf("recovery changed original return command: %s expected %s: %v", returnCommand, expected, err)
	}
	var publicationState string
	var rootExists bool
	err = fixture.db.QueryRow(ctx, `select publication_state,exists(select 1 from public.attachment_uploads where upload_id=$2)
		from public.blob_publication_intents where publication_id=$1`, publicationID, uploadID).Scan(&publicationState, &rootExists)
	if err != nil || publicationState != "prepared" || rootExists != retainRoot {
		t.Fatalf("recovery changed publication or root: state=%s root=%t error=%v", publicationState, rootExists, err)
	}
	if retainRoot {
		retryService := newAttachmentUploadWorkflowService(t, fixture, restarted, cleanBlob, attachments.TransportKindS3, actor, draftID, time.Now)
		conflicting := append([]byte(nil), body...)
		conflicting[0] ^= 1
		_, err := retryService.PutContent(ctx, attachments.PutUploadContentRequest{
			Actor: actor, DraftID: draftID, UploadID: uploadID, ExpectedSHA256: sha256.Sum256(conflicting), Content: bytes.NewReader(conflicting),
		})
		if !errors.Is(err, attachments.ErrBlobPublicationConflict) {
			t.Fatalf("conflicting authenticated retry = %v, want publication conflict", err)
		}
		put, err := retryService.PutContent(ctx, attachments.PutUploadContentRequest{
			Actor: actor, DraftID: draftID, UploadID: uploadID, ExpectedSHA256: sha256.Sum256(body), Content: bytes.NewReader(body),
		})
		if err != nil || put.Object.Key != key || put.Object.VersionID != *version {
			t.Fatalf("matching authenticated retry = %#v, %v", put, err)
		}
		completed, err := retryService.CompleteUpload(ctx, attachments.CompleteUploadRequest{Actor: actor, DraftID: draftID, UploadID: uploadID})
		if err != nil || completed.State != attachments.UploadStateQuarantined {
			t.Fatalf("complete recovered upload = %#v, %v", completed, err)
		}
		var obligations int
		if err := fixture.db.QueryRow(ctx, `select count(*) from public.record_write_obligations where origin_kind='upload' and origin_id=$1`, uploadID).Scan(&obligations); err != nil || obligations != 1 {
			t.Fatalf("recovered upload obligations = %d, %v", obligations, err)
		}
	}
	versions := 0
	for object := range client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Recursive: true, WithVersions: true}) {
		if object.Err != nil {
			t.Fatal(object.Err)
		}
		if object.Key != key {
			t.Fatalf("unexpected object written during recovery retry: %s", object.Key)
		}
		versions++
	}
	if versions != 1 || transport.puts.Load() != 1 {
		t.Fatalf("recovery made another PUT: versions=%d PUTs=%d", versions, transport.puts.Load())
	}
}

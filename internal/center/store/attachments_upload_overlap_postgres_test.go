package store

import (
	"bytes"
	"context"
	"crypto/sha256"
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

type uploadOverlapRepository struct {
	*PostgresAttachmentRepository
	observed chan struct{}
	release  chan struct{}
	paused   atomic.Bool
}

func (repository *uploadOverlapRepository) GetUploadCompletionPreparation(ctx context.Context, command attachments.UploadMutationCommand) (attachments.UploadCompletionPreparation, error) {
	preparation, err := repository.PostgresAttachmentRepository.GetUploadCompletionPreparation(ctx, command)
	if err == nil && !preparation.HasObject && repository.paused.CompareAndSwap(false, true) {
		close(repository.observed)
		select {
		case <-repository.release:
		case <-ctx.Done():
			return attachments.UploadCompletionPreparation{}, ctx.Err()
		}
	}
	return preparation, err
}

type uploadOverlapTransport struct {
	base http.RoundTripper
	puts atomic.Int32
}

func (transport *uploadOverlapTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Method == http.MethodPut && strings.Contains(request.URL.Path, "/sha256/") {
		transport.puts.Add(1)
	}
	return transport.base.RoundTrip(request)
}

func testS3UploadRetryAfterConcurrentPart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	fixture := newRecordsPostgresFixture(t, ctx)
	pool := fixture.openDirectRuntimePool(t, ctx, "upload-overlap", 4)
	repository := NewPostgresAttachmentRepository(pool)
	actor := attachmentUploadWorkflowActor(t)
	const draftID, uploadID = "rdf_uploadoverlap", "aup_uploadoverlap"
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
	transport := &uploadOverlapTransport{base: base}
	countedClient, err := minio.New(os.Getenv("HOUFENG_MINIO_ENDPOINT"), &minio.Options{
		Creds:  credentials.NewStaticV4(os.Getenv("HOUFENG_MINIO_ACCESS_KEY"), os.Getenv("HOUFENG_MINIO_SECRET_KEY"), ""),
		Secure: secure, Transport: transport,
	})
	if err != nil {
		t.Fatal(err)
	}
	blob, err := attachments.NewS3BlobStore(countedClient, bucket)
	if err != nil {
		t.Fatal(err)
	}
	original := newAttachmentUploadWorkflowService(t, fixture, repository, blob, attachments.TransportKindS3, actor, draftID, time.Now)
	body := []byte("overlapping authenticated upload retries")
	_, err = original.CreateUpload(ctx, attachments.CreateUploadRequest{
		Actor: actor, DraftID: draftID, UploadID: uploadID, AttachmentID: "att_uploadoverlap", DisplayName: "overlap.txt",
		MediaType: "text/plain", DeclaredSizeBytes: int64(len(body)), ExpiresAt: time.Now().UTC().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	barrier := &uploadOverlapRepository{PostgresAttachmentRepository: repository, observed: make(chan struct{}), release: make(chan struct{})}
	defer func() {
		select {
		case <-barrier.release:
		default:
			close(barrier.release)
		}
	}()
	retry := newAttachmentUploadWorkflowService(t, fixture, barrier, blob, attachments.TransportKindS3, actor, draftID, time.Now)
	type putResult struct {
		result attachments.PutUploadContentResult
		err    error
	}
	retried := make(chan putResult, 1)
	go func() {
		result, err := retry.PutContent(ctx, attachments.PutUploadContentRequest{
			Actor: actor, DraftID: draftID, UploadID: uploadID, ExpectedSHA256: sha256.Sum256(body), Content: bytes.NewReader(body),
		})
		retried <- putResult{result: result, err: err}
	}()
	select {
	case <-barrier.observed:
	case result := <-retried:
		t.Fatalf("retry ended before reading the empty part: %#v, %v", result.result, result.err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	first, err := original.PutContent(ctx, attachments.PutUploadContentRequest{
		Actor: actor, DraftID: draftID, UploadID: uploadID, ExpectedSHA256: sha256.Sum256(body), Content: bytes.NewReader(body),
	})
	if err != nil {
		t.Fatalf("original upload: %v", err)
	}
	close(barrier.release)
	select {
	case result := <-retried:
		if result.err != nil || result.result.Object != first.Object {
			t.Fatalf("overlapping retry = %#v, %v; want %#v", result.result, result.err, first)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var publications, obligations, parts int
	if err := fixture.db.QueryRow(ctx, `select
		(select count(*) from public.blob_publication_intents where owner_kind='upload' and owner_id=$1),
		(select count(*) from public.record_write_obligations where origin_kind='upload' and origin_id=$1),
		(select count(*) from public.attachment_upload_parts where upload_id=$1)`, uploadID).Scan(&publications, &obligations, &parts); err != nil {
		t.Fatal(err)
	}
	if publications != 1 || obligations != 1 || parts != 1 || transport.puts.Load() != 1 {
		t.Fatalf("overlapping retry created extra work: publications=%d obligations=%d parts=%d canonical PUTs=%d", publications, obligations, parts, transport.puts.Load())
	}
	versions := 0
	for object := range client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Recursive: true, WithVersions: true}) {
		if object.Err != nil {
			t.Fatal(object.Err)
		}
		if object.Key != first.Object.Key || object.VersionID != first.Object.VersionID {
			t.Fatalf("unexpected S3 object after retry: %#v", object)
		}
		versions++
	}
	if versions != 1 {
		t.Fatalf("S3 versions after retry = %d", versions)
	}
}

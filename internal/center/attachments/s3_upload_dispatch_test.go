package attachments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

func uploadDispatchFixture(t *testing.T, store *S3BlobStore, content []byte) (WriteObligation, PutRequest) {
	t.Helper()
	route, err := store.GCStorageIdentity()
	if err != nil {
		t.Fatal(err)
	}
	binding := hex.EncodeToString(route[:])
	dispatch := "c0ffee00-0000-4000-8000-000000000001"
	now := time.Now()
	digest := sha256.Sum256(content)
	return WriteObligation{ID: "rwo_12345678901234567890123456789012", BackendKind: BackendKindS3,
		StorageBinding: &binding, Key: "sha256/" + hexDigest(digest), SHA256: hexDigest(digest), Size: int64(len(content)),
		DispatchID: &dispatch, DispatchedAt: &now}, PutRequest{ExpectedSHA256: digest, ExpectedSizeBytes: int64(len(content))}
}

func uploadDispatchClient(t *testing.T, transport http.RoundTripper) *minio.Client {
	t.Helper()
	secure, err := strconv.ParseBool(os.Getenv("HOUFENG_MINIO_SECURE"))
	if os.Getenv("HOUFENG_MINIO_SECURE") != "" && err != nil {
		t.Fatal(err)
	}
	client, err := minio.New(requiredMinIOEnvironment(t, "HOUFENG_MINIO_ENDPOINT"), &minio.Options{
		Creds:  credentials.NewStaticV4(requiredMinIOEnvironment(t, "HOUFENG_MINIO_ACCESS_KEY"), requiredMinIOEnvironment(t, "HOUFENG_MINIO_SECRET_KEY"), ""),
		Secure: secure, Region: "us-east-1", BucketLookup: minio.BucketLookupPath, Transport: transport, MaxRetries: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestS3UploadDispatchSinglePutAndRecovery(t *testing.T) {
	requireMinIOIntegration(t)
	for _, scenario := range []string{"success", "lost_response", "lost_then_restart", "retriable_response"} {
		t.Run(scenario, func(t *testing.T) {
			client, bucket := newMinIOBlobFixture(t)
			var puts, otherWrites int
			blockRecovery := false
			faultClient := uploadDispatchClient(t, s3BlobRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
				if blockRecovery && request.Method == http.MethodHead && strings.Contains(request.URL.Path, "/sha256/") {
					return nil, errors.New("injected recovery outage")
				}
				if request.Method == http.MethodPut {
					if strings.Contains(request.URL.Path, "/sha256/") && request.URL.RawQuery == "" {
						puts++
						if request.Header.Get("If-None-Match") != "*" {
							t.Errorf("missing conditional header")
						}
						if scenario == "retriable_response" {
							return s3BlobTestErrorResponse(request, http.StatusServiceUnavailable, "SlowDown"), nil
						}
						response, err := http.DefaultTransport.RoundTrip(request)
						if (scenario == "lost_response" || scenario == "lost_then_restart") && err == nil {
							_ = response.Body.Close()
							blockRecovery = scenario == "lost_then_restart"
							return nil, errors.New("injected lost response")
						}
						return response, err
					}
					otherWrites++
				}
				if request.Method == http.MethodPost || request.Method == http.MethodDelete {
					otherWrites++
				}
				return http.DefaultTransport.RoundTrip(request)
			}))
			store, err := NewS3BlobStore(faultClient, bucket)
			if err != nil {
				t.Fatal(err)
			}
			content := []byte("one conditional origin upload " + scenario)
			obligation, request := uploadDispatchFixture(t, store, content)
			version, err := store.PutUploadDispatch(context.Background(), obligation, request, bytes.NewReader(content))
			if scenario == "lost_then_restart" {
				if err == nil {
					t.Fatal("outage resolved an ambiguous write")
				}
				blockRecovery = false
				version, err = store.ResolveUploadDispatch(context.Background(), obligation)
			}
			if scenario == "retriable_response" {
				if err == nil {
					t.Fatal("retriable failure reported success")
				}
				if _, err := store.ResolveUploadDispatch(context.Background(), obligation); err == nil {
					t.Fatal("absence resolved as success")
				}
			} else {
				if err != nil {
					t.Fatalf("PutUploadDispatch: %v", err)
				}
				resolved, err := store.ResolveUploadDispatch(context.Background(), obligation)
				if err != nil || resolved != version {
					t.Fatalf("resolve = %+v, %v; put = %+v", resolved, err, version)
				}
				versions := s3VersionsForKey(t, client, bucket, obligation.Key)
				if len(versions) != 1 || versions[0].VersionID != version.VersionID {
					t.Fatalf("versions = %+v", versions)
				}
			}
			if puts != 1 || otherWrites != 0 {
				t.Fatalf("PUTs = %d other mutations = %d", puts, otherWrites)
			}
			assertNoS3TemporaryVersions(t, client, bucket)
		})
	}
}

func TestS3UploadDispatchIdentityAndDedup(t *testing.T) {
	requireMinIOIntegration(t)
	client, bucket := newMinIOBlobFixture(t)
	store, err := NewS3BlobStore(client, bucket)
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("identity and verified deduplication")
	obligation, request := uploadDispatchFixture(t, store, content)
	ctx := context.Background()
	first, err := store.PutUploadDispatch(ctx, obligation, request, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	other := obligation
	different := "c0ffee00-0000-4000-8000-000000000002"
	other.DispatchID = &different
	if _, err := store.ResolveUploadDispatch(ctx, other); err == nil {
		t.Fatal("other dispatch resolved from same bytes")
	}
	otherBinding := strings.Repeat("0", 64)
	wrongRoute := obligation
	wrongRoute.StorageBinding = &otherBinding
	if _, err := store.ResolveUploadDispatch(ctx, wrongRoute); err == nil {
		t.Fatal("wrong route resolved")
	}
	dedup, err := store.PutUploadDispatch(ctx, other, request, bytes.NewReader(content))
	if err != nil || dedup != first {
		t.Fatalf("verified dedup = %+v, %v", dedup, err)
	}
	if _, err := store.ResolveUploadDispatch(ctx, other); err == nil {
		t.Fatal("dedup inferred as dispatch-owned version")
	}
	if versions := s3VersionsForKey(t, client, bucket, obligation.Key); len(versions) != 1 {
		t.Fatalf("versions after dedup = %+v", versions)
	}
	options := minio.PutObjectOptions{DisableMultipart: true, UserMetadata: map[string]string{"houfeng-obligation": obligation.ID, "houfeng-dispatch": *obligation.DispatchID}}
	corrupt := []byte(strings.Repeat("x", len(content)))
	if _, err := client.PutObject(ctx, bucket, obligation.Key, bytes.NewReader(corrupt), int64(len(corrupt)), options); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ResolveUploadDispatch(ctx, obligation); err == nil {
		t.Fatal("matching metadata with different bytes resolved")
	}
}

func TestS3UploadPreflightReaderDoesNotReprobe(t *testing.T) {
	requireMinIOIntegration(t)
	_, bucket := newMinIOBlobFixture(t)
	calls := 0
	client := uploadDispatchClient(t, s3BlobRoundTripperFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		return http.DefaultTransport.RoundTrip(request)
	}))
	store, err := NewS3BlobStore(client, bucket)
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("prepared once before publication")
	_, request := uploadDispatchFixture(t, store, content)
	prepared, err := store.PreflightUpload(context.Background(), request, bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	if calls == 0 {
		t.Fatal("initial preflight did not inspect storage")
	}
	before := calls
	again, err := store.PreflightUpload(context.Background(), request, prepared)
	if err != nil || again != prepared || calls != before {
		t.Fatalf("preflight handoff: reader=%v error=%v calls=%d/%d", again == prepared, err, before, calls)
	}
	changed := request
	changed.ExpectedSHA256 = sha256.Sum256([]byte("other"))
	if _, err := store.PreflightUpload(context.Background(), changed, prepared); !errors.Is(err, ErrInvalidBlobRequest) || calls != before {
		t.Fatalf("changed identity preflight = %v calls=%d", err, calls)
	}
	if _, err := io.ReadFull(prepared, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.PreflightUpload(context.Background(), request, prepared); !errors.Is(err, ErrInvalidBlobRequest) || calls != before {
		t.Fatalf("consumed preflight = %v calls=%d", err, calls)
	}
}

func TestS3UploadDispatchRejectsUnverifiedBytesBeforeBackend(t *testing.T) {
	calls := 0
	client, err := minio.New("s3.example.test", &minio.Options{Creds: credentials.NewStaticV4("access", "secret", ""), Region: "us-east-1", Transport: s3BlobRoundTripperFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return nil, errors.New("unexpected backend request")
	})})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewS3BlobStore(client, "houfeng-blobs")
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("expected bytes")
	obligation, request := uploadDispatchFixture(t, store, content)
	for _, tc := range []struct {
		reader io.Reader
		want   error
	}{
		{bytes.NewReader([]byte("short")), ErrBlobSizeMismatch},
		{strings.NewReader("unexpected data"), ErrBlobSizeMismatch},
		{bytes.NewReader(bytes.Repeat([]byte("x"), len(content))), ErrBlobHashMismatch},
	} {
		if _, err := store.PutUploadDispatch(context.Background(), obligation, request, tc.reader); !errors.Is(err, tc.want) {
			t.Fatalf("verification error = %v, want %v", err, tc.want)
		}
	}
	if calls != 0 {
		t.Fatalf("backend requests = %d", calls)
	}
}

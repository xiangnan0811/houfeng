package store_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/portability"
	"houfeng/internal/center/recordauth"
	"houfeng/internal/center/recordbirth"
	"houfeng/internal/center/recorddeletion"
	"houfeng/internal/center/records"
	"houfeng/internal/center/store"
)

type s3PhysicalCountingTransport struct {
	base           http.RoundTripper
	count          atomic.Uint64
	canonicalPuts  atomic.Uint64
	temporaryPuts  atomic.Uint64
	failVersioning atomic.Bool
}

func (transport *s3PhysicalCountingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	transport.count.Add(1)
	if transport.failVersioning.Load() && request.Method == http.MethodGet && request.URL.Query().Has("versioning") {
		return &http.Response{StatusCode: http.StatusForbidden, Status: "403 Forbidden", Header: http.Header{"Content-Type": []string{"application/xml"}}, Body: io.NopCloser(strings.NewReader("<Error><Code>AccessDenied</Code><Message>injected preflight denial</Message></Error>")), Request: request}, nil
	}
	if request.Method == http.MethodPut {
		if strings.Contains(request.URL.Path, "/temporary/") {
			transport.temporaryPuts.Add(1)
		} else if strings.Contains(request.URL.Path, "/sha256/") {
			transport.canonicalPuts.Add(1)
		}
	}
	return transport.base.RoundTrip(request)
}

func newS3PhysicalHarness(t *testing.T) (context.Context, *minio.Client, string, *store.ClientCapabilityFixture) {
	t.Helper()
	ctx, client, bucket, fixture, _ := newS3PhysicalHarnessWithTransport(t)
	return ctx, client, bucket, fixture
}

func newS3PhysicalHarnessWithTransport(t *testing.T) (context.Context, *minio.Client, string, *store.ClientCapabilityFixture, *s3PhysicalCountingTransport) {
	t.Helper()
	client, bucket := store.OwnedClientArchiveBucket(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	t.Cleanup(cancel)
	secure := false
	if value := os.Getenv("HOUFENG_MINIO_SECURE"); value != "" {
		var err error
		secure, err = strconv.ParseBool(value)
		if err != nil {
			t.Fatalf("parse HOUFENG_MINIO_SECURE: %v", err)
		}
	}
	base, err := minio.DefaultTransport(secure)
	if err != nil {
		t.Fatalf("create S3 transport: %v", err)
	}
	transport := &s3PhysicalCountingTransport{base: base}
	workerClient, err := minio.New(os.Getenv("HOUFENG_MINIO_ENDPOINT"), &minio.Options{
		Creds:  credentials.NewStaticV4(os.Getenv("HOUFENG_MINIO_ACCESS_KEY"), os.Getenv("HOUFENG_MINIO_SECRET_KEY"), ""),
		Secure: secure, Transport: transport,
	})
	if err != nil {
		t.Fatalf("create worker S3 client: %v", err)
	}
	blob, err := attachments.NewS3BlobStore(workerClient, bucket)
	if err != nil {
		t.Fatal(err)
	}
	fixture := store.NewS3PhysicalFixture(t, ctx, blob)
	fixture.S3RequestCount = transport.count.Load
	return ctx, client, bucket, fixture, transport
}

func readS3PhysicalVersion(t *testing.T, ctx context.Context, client *minio.Client, bucket string, version attachments.ObjectVersion) []byte {
	t.Helper()
	object, info, _, err := (minio.Core{Client: client}).GetObject(ctx, bucket, version.Key, minio.GetObjectOptions{VersionID: version.VersionID})
	if err != nil {
		t.Fatalf("read exact object %s version %s: %v", version.Key, version.VersionID, err)
	}
	body, readErr := io.ReadAll(object)
	closeErr := object.Close()
	if readErr != nil || closeErr != nil || info.VersionID != version.VersionID || int64(len(body)) != version.SizeBytes || sha256.Sum256(body) != version.SHA256 {
		t.Fatalf("invalid exact object %s version %s: read=%v close=%v info=%#v", version.Key, version.VersionID, readErr, closeErr, info)
	}
	return body
}

func TestPostgresMinIOIntegrationRecordDeletionV2CenterUpload(t *testing.T) {
	for _, test := range []struct{ name, mode string }{
		{"concurrent_same_body_process_publish_delete_replay", "same"},
		{"concurrent_different_body_process_publish_delete_replay", "different"},
		{"preflight_failure_retry_process_publish_delete_replay", "preflight"},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, client, bucket, fixture, transport := newS3PhysicalHarnessWithTransport(t)
			puts := func() (uint64, uint64) { return transport.canonicalPuts.Load(), transport.temporaryPuts.Load() }
			check := func(phase string, versions []attachments.ObjectVersion) {
				t.Helper()
				for _, version := range versions {
					switch phase {
					case "uploaded":
						body := readS3PhysicalVersion(t, ctx, client, bucket, version)
						original := []byte("Center mediated S3 attachment\n")
						alternate := append([]byte(nil), original...)
						alternate[0] = 'X'
						if !bytes.Equal(body, original) && !(test.mode == "different" && bytes.Equal(body, alternate)) {
							t.Fatal("uploaded bytes changed")
						}
					case "before":
						readS3PhysicalVersion(t, ctx, client, bucket, version)
					case "after", "replay":
						_, err := client.StatObject(ctx, bucket, version.Key, minio.StatObjectOptions{VersionID: version.VersionID})
						response := minio.ToErrorResponse(err)
						if err == nil || response.StatusCode != http.StatusNotFound || (response.Code != "NoSuchKey" && response.Code != "NoSuchVersion" && response.Code != "NotFound") {
							t.Fatalf("exact S3 version %s/%s remains: %v", version.Key, version.VersionID, err)
						}
					default:
						t.Fatalf("unknown upload check phase %q", phase)
					}
				}
			}
			store.ExerciseS3CenterUpload(t, ctx, fixture, puts, check, func(repo *store.PostgresRecordDeletionRepository) (recorddeletion.Adapter, error) {
				return portability.NewDeletionAdapter(repo)
			}, test.mode, transport.failVersioning.Store)
		})
	}
	t.Run("shared_digest_preflight_failure_has_no_publication", func(t *testing.T) {
		ctx, client, bucket, fixture, transport := newS3PhysicalHarnessWithTransport(t)
		puts := func() (uint64, uint64) { return transport.canonicalPuts.Load(), transport.temporaryPuts.Load() }
		check := func(version attachments.ObjectVersion) {
			if body := readS3PhysicalVersion(t, ctx, client, bucket, version); !bytes.Equal(body, []byte("managed shared S3 attachment\n")) {
				t.Fatal("shared attachment bytes changed")
			}
		}
		store.ExerciseS3SharedDigestPreflight(t, ctx, fixture, puts, transport.failVersioning.Store, check)
	})
	t.Run("already_issued_legacy_refuses_worker", func(t *testing.T) {
		ctx, client, bucket, fixture, transport := newS3PhysicalHarnessWithTransport(t)
		puts := func() (uint64, uint64) { return transport.canonicalPuts.Load(), transport.temporaryPuts.Load() }
		check := func(_ string, versions []attachments.ObjectVersion) {
			for _, version := range versions {
				readS3PhysicalVersion(t, ctx, client, bucket, version)
			}
		}
		store.ExerciseS3CenterUpload(t, ctx, fixture, puts, check, func(repo *store.PostgresRecordDeletionRepository) (recorddeletion.Adapter, error) {
			return portability.NewDeletionAdapter(repo)
		}, "legacy", nil)
	})
	t.Run("slow_body_crosses_record_fence", func(t *testing.T) {
		ctx, _, _, fixture, transport := newS3PhysicalHarnessWithTransport(t)
		store.ExerciseS3CenterUploadFence(t, ctx, fixture, func() (uint64, uint64) { return transport.canonicalPuts.Load(), transport.temporaryPuts.Load() })
	})
	t.Run("slow_body_crosses_expiry", func(t *testing.T) {
		ctx, _, _, fixture, transport := newS3PhysicalHarnessWithTransport(t)
		store.ExerciseS3CenterUploadExpiry(t, ctx, fixture, func() (uint64, uint64) { return transport.canonicalPuts.Load(), transport.temporaryPuts.Load() })
	})
}

func TestPostgresMinIOIntegrationRecordDeletionV2UnresolvedUpload(t *testing.T) {
	ctx, client, bucket, fixture := newS3PhysicalHarness(t)
	lateBody := []byte("late legacy upload after known version deletion\n")
	started, release, continued := make(chan struct{}), make(chan struct{}), make(chan struct{}, 1)
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	result := make(chan error, 1)
	requestCtx, cancelRequest := context.WithTimeout(ctx, 2*time.Minute)
	defer cancelRequest()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ExpectContinueTimeout = 30 * time.Second
	defer transport.CloseIdleConnections()
	clientWithContinue := &http.Client{Transport: transport}
	seed := store.SeedS3UnresolvedAttachments(t, ctx, fixture, func(url, method string) {
		body := &s3BlockingBody{reader: bytes.NewReader(lateBody), started: started, release: release}
		trace := &httptrace.ClientTrace{Got100Continue: func() {
			select {
			case continued <- struct{}{}:
			default:
			}
		}}
		request, err := http.NewRequestWithContext(httptrace.WithClientTrace(requestCtx, trace), method, url, body)
		if err != nil {
			t.Fatal("create late legacy request failed")
		}
		request.ContentLength = int64(len(lateBody))
		request.Header.Set("Expect", "100-continue")
		go func() {
			response, err := clientWithContinue.Do(request)
			if err == nil {
				response.Body.Close()
				if response.StatusCode < 200 || response.StatusCode >= 300 {
					err = fmt.Errorf("late legacy PUT returned HTTP %d", response.StatusCode)
				}
			}
			result <- err
		}()
		select {
		case <-continued:
		case <-result:
			t.Fatal("legacy PUT ended before MinIO accepted its headers")
		case <-requestCtx.Done():
			t.Fatal("MinIO did not acknowledge the legacy PUT")
		}
		select {
		case <-started:
		case <-result:
			t.Fatal("legacy PUT ended before body was released")
		case <-requestCtx.Done():
			t.Fatal("legacy PUT body did not start")
		}
	})
	releaseOnce.Do(func() { close(release) })
	select {
	case err := <-result:
		if err != nil {
			t.Fatal("late legacy PUT failed")
		}
	case <-requestCtx.Done():
		t.Fatal("late legacy PUT did not finish")
	}
	_, err := client.StatObject(ctx, bucket, seed.LegacyKey, minio.StatObjectOptions{VersionID: seed.LegacyVersion})
	missing := minio.ToErrorResponse(err)
	if err == nil || missing.StatusCode != http.StatusNotFound || (missing.Code != "NoSuchKey" && missing.Code != "NoSuchVersion" && missing.Code != "NotFound") {
		t.Fatalf("known legacy version was not deleted: %v", err)
	}
	info, err := client.StatObject(ctx, bucket, seed.LegacyKey, minio.StatObjectOptions{})
	if err != nil || info.VersionID == "" || info.VersionID == "null" || info.VersionID == seed.LegacyVersion {
		t.Fatalf("late legacy version missing: %#v: %v", info, err)
	}
	lateVersion := attachments.ObjectVersion{Key: seed.LegacyKey, VersionID: info.VersionID, SHA256: sha256.Sum256(lateBody), SizeBytes: int64(len(lateBody))}
	if got := readS3PhysicalVersion(t, ctx, client, bucket, lateVersion); !bytes.Equal(got, lateBody) {
		t.Fatal("late legacy version has unexpected bytes")
	}
	before := readS3PhysicalVersion(t, ctx, client, bucket, seed.Exclusive)
	store.ExerciseS3UnresolvedAttachment(t, ctx, fixture, seed,
		func(repo *store.PostgresRecordDeletionRepository) (recorddeletion.Adapter, error) {
			return portability.NewDeletionAdapter(repo)
		})
	if after := readS3PhysicalVersion(t, ctx, client, bucket, seed.Exclusive); !bytes.Equal(after, before) {
		t.Fatal("exclusive object changed after unresolved upload rejection")
	}
	if got := readS3PhysicalVersion(t, ctx, client, bucket, lateVersion); !bytes.Equal(got, lateBody) {
		t.Fatal("legacy issuer rejection changed the late version")
	}
}

type s3BlockingBody struct {
	reader           *bytes.Reader
	started, release chan struct{}
	blocked          bool
}

func (body *s3BlockingBody) Read(p []byte) (int, error) {
	if !body.blocked {
		body.blocked = true
		close(body.started)
		<-body.release
	}
	return body.reader.Read(p)
}

func TestPostgresMinIOIntegrationRecordDeletionV2SharedHandoff(t *testing.T) {
	for _, test := range []struct {
		name      string
		copyFirst bool
	}{{"source_first", false}, {"copy_first", true}} {
		t.Run(test.name, func(t *testing.T) {
			ctx, client, bucket, fixture := newS3PhysicalHarness(t)
			seed := store.SeedS3PhysicalAttachments(t, ctx, fixture)
			shared := readS3PhysicalVersion(t, ctx, client, bucket, seed.Shared)
			exclusive := readS3PhysicalVersion(t, ctx, client, bucket, seed.Exclusive)
			assertAbsent := func(version attachments.ObjectVersion) {
				t.Helper()
				_, err := client.StatObject(ctx, bucket, version.Key, minio.StatObjectOptions{VersionID: version.VersionID})
				response := minio.ToErrorResponse(err)
				if err == nil || response.StatusCode != http.StatusNotFound || (response.Code != "NoSuchKey" && response.Code != "NoSuchVersion" && response.Code != "NotFound") {
					t.Fatalf("expected exact object %s version %s absent: %v", version.Key, version.VersionID, err)
				}
			}
			store.ExerciseS3SharedHandoff(t, ctx, fixture, seed, test.copyFirst,
				func(repo *store.PostgresRecordDeletionRepository) (recorddeletion.Adapter, error) {
					return portability.NewDeletionAdapter(repo)
				},
				func(t *testing.T, phase string) {
					t.Helper()
					switch phase {
					case "before":
						if !bytes.Equal(readS3PhysicalVersion(t, ctx, client, bucket, seed.Shared), shared) || !bytes.Equal(readS3PhysicalVersion(t, ctx, client, bucket, seed.Exclusive), exclusive) {
							t.Fatal("initial exact object bytes changed")
						}
					case "after_first":
						if !bytes.Equal(readS3PhysicalVersion(t, ctx, client, bucket, seed.Shared), shared) {
							t.Fatal("first deletion changed shared object")
						}
						if test.copyFirst {
							if !bytes.Equal(readS3PhysicalVersion(t, ctx, client, bucket, seed.Exclusive), exclusive) {
								t.Fatal("copy deletion changed source-exclusive object")
							}
						} else {
							assertAbsent(seed.Exclusive)
						}
					case "after_last", "replay":
						assertAbsent(seed.Shared)
						assertAbsent(seed.Exclusive)
					default:
						t.Fatalf("unknown handoff phase %q", phase)
					}
				})
		})
	}
}

func TestPostgresMinIOIntegrationRecordDeletionV2Physical(t *testing.T) {
	testS3PhysicalDeletion(t, false)
}

func TestPostgresMinIOIntegrationProductionS3Worker(t *testing.T) {
	testS3PhysicalDeletion(t, true)
}

func testS3PhysicalDeletion(t *testing.T, production bool) {
	t.Helper()
	ctx, client, bucket, fixture := newS3PhysicalHarness(t)
	seed := store.SeedS3PhysicalAttachments(t, ctx, fixture)
	data := fixture.Data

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
	reader, err := records.NewRecordReadService(authorization, authorization, repository)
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
	application, err := records.NewApplication(reader, revisions, importDestinationLifecycleStub{}, importDestinationDraftStub{}, records.ApplicationOptions{
		IdempotencyOwnerID: "w03_s3_export", OwnerLeaseDuration: time.Minute, IdempotencyTTL: time.Hour, OutboxTTL: time.Hour,
	})
	if err != nil {
		t.Fatal(err)
	}
	downloads, err := attachments.NewDownloadService(store.NewPostgresAttachmentRepository(data.Runtime), authorization,
		store.NewPostgresRecordPlatformRepository(data.Runtime, data.Gate), data.Blobs, attachments.DownloadServiceOptions{})
	if err != nil {
		t.Fatal(err)
	}
	jobs := store.NewPostgresRecordPortabilityRepository(data.Runtime, data.Gate, witness, nil)
	service, err := portability.NewService(portability.Options{
		Enabled: true, BackendKind: string(attachments.BackendKindS3), Documents: application, Jobs: jobs,
		Staging: portability.NewLeasedBlobStore(data.Blobs, data.Writer), Attachments: portability.NewDownloadAttachmentSource(downloads),
	})
	if err != nil {
		t.Fatal(err)
	}
	preview, err := service.Preview(ctx, portability.PreviewRequest{
		Actor: seed.Actor, RecordID: seed.RecordID, IdempotencyKey: "w03-s3-physical-export",
		ExportKind: portability.ExportKindMarkdown, ExportMode: portability.ExportModeSafe,
	})
	if err != nil {
		t.Fatalf("preview export: %v", err)
	}
	created, err := service.Create(ctx, portability.CreateRequest{
		Actor: seed.Actor, PreviewID: preview.PreviewID, PreviewToken: preview.PreviewToken, InventoryDigest: preview.InventoryDigest,
	})
	if err != nil || created.ExportID != preview.PreviewID || created.JobState != store.RecordExportJobStatePublished {
		t.Fatalf("create export = %#v, %v", created, err)
	}
	artifact, err := jobs.LoadExportArtifact(ctx, created.ExportID)
	if err != nil {
		t.Fatalf("load export artifact: %v", err)
	}
	content, err := service.OpenContent(ctx, seed.Actor, created.ExportID)
	if err != nil {
		t.Fatalf("open export content: %v", err)
	}
	payload, err := io.ReadAll(content.Body)
	closeErr := content.Body.Close()
	if err != nil || closeErr != nil || content.MediaType != "text/markdown" || int64(len(payload)) != content.ByteSize ||
		artifact.BackendKind != string(attachments.BackendKindS3) || artifact.NamespaceID != "" || artifact.ObligationID == "" ||
		artifact.SHA256 != sha256.Sum256(payload) || artifact.ByteSize != uint64(len(payload)) {
		t.Fatalf("invalid export content or artifact: artifact=%#v read=%v close=%v", artifact, err, closeErr)
	}
	export := attachments.ObjectVersion{Key: artifact.BlobKey, VersionID: artifact.ObjectVersionID, SHA256: artifact.SHA256, SizeBytes: int64(artifact.ByteSize)}

	readVersion := func(t *testing.T, version attachments.ObjectVersion) []byte {
		t.Helper()
		return readS3PhysicalVersion(t, ctx, client, bucket, version)
	}
	assertAbsent := func(t *testing.T, version attachments.ObjectVersion) {
		t.Helper()
		_, err := client.StatObject(ctx, bucket, version.Key, minio.StatObjectOptions{VersionID: version.VersionID})
		response := minio.ToErrorResponse(err)
		if err == nil || response.StatusCode != http.StatusNotFound || (response.Code != "NoSuchKey" && response.Code != "NoSuchVersion" && response.Code != "NotFound") {
			t.Fatalf("expected exact object %s version %s absent, got %v", version.Key, version.VersionID, err)
		}
	}
	exclusiveBytes := readVersion(t, seed.Exclusive)
	sharedBytes := readVersion(t, seed.Shared)
	if !bytes.Equal(readVersion(t, export), payload) {
		t.Fatal("published export bytes differ from public content")
	}
	// Other versions have the same canonical bytes but are independent S3 identities.
	makeSiblings := func(version attachments.ObjectVersion, body []byte) []attachments.ObjectVersion {
		t.Helper()
		siblings := make([]attachments.ObjectVersion, 2)
		for i := range siblings {
			put, err := client.PutObject(ctx, bucket, version.Key, bytes.NewReader(body), int64(len(body)), minio.PutObjectOptions{DisableMultipart: true})
			if err != nil || put.VersionID == "" || put.VersionID == "null" || put.VersionID == version.VersionID {
				t.Fatalf("create sibling version: %#v, %v", put, err)
			}
			siblings[i] = version
			siblings[i].VersionID = put.VersionID
		}
		if siblings[0].VersionID == siblings[1].VersionID {
			t.Fatal("sibling S3 version identities must differ")
		}
		return siblings
	}
	attachmentSiblings := makeSiblings(seed.Exclusive, exclusiveBytes)
	exportSiblings := makeSiblings(export, payload)
	check := func(t *testing.T, phase string) {
		t.Helper()
		switch phase {
		case "before":
			if !bytes.Equal(readVersion(t, seed.Exclusive), exclusiveBytes) || !bytes.Equal(readVersion(t, export), payload) {
				t.Fatal("original version bytes changed before purge")
			}
		case "rollback":
			assertAbsent(t, seed.Exclusive)
			if !bytes.Equal(readVersion(t, export), payload) {
				t.Fatal("export version changed after attachment completion rollback")
			}
		case "after", "replay":
			assertAbsent(t, seed.Exclusive)
			assertAbsent(t, export)
			if _, err := service.Get(ctx, seed.Actor, created.ExportID); !errors.Is(err, portability.ErrExportNotFound) {
				t.Errorf("get deleted export: %v", err)
			}
			opened, err := service.OpenContent(ctx, seed.Actor, created.ExportID)
			if err == nil {
				_ = opened.Body.Close()
			}
			if !errors.Is(err, portability.ErrExportNotFound) {
				t.Errorf("open deleted export: %v", err)
			}
		default:
			t.Fatalf("unknown physical deletion phase %q", phase)
		}
		if !bytes.Equal(readVersion(t, seed.Shared), sharedBytes) {
			t.Fatal("shared object changed")
		}
		for _, group := range []struct {
			versions []attachments.ObjectVersion
			body     []byte
		}{{attachmentSiblings, exclusiveBytes}, {exportSiblings, payload}} {
			for _, sibling := range group.versions {
				if !bytes.Equal(readVersion(t, sibling), group.body) {
					t.Fatal("sibling object version changed")
				}
			}
			current, err := client.StatObject(ctx, bucket, group.versions[1].Key, minio.StatObjectOptions{})
			if err != nil || current.VersionID != group.versions[1].VersionID {
				t.Fatalf("current sibling version = %#v, %v", current, err)
			}
		}
		if _, err := reader.GetRecord(ctx, records.RecordGetRequest{Actor: seed.Actor, RecordID: seed.NeighborID}); err != nil {
			t.Fatalf("read surviving neighbor: %v", err)
		}
	}
	if production {
		store.ExerciseProductionS3Worker(t, ctx, fixture, seed, export, bucket, check)
	} else {
		store.ExerciseS3PhysicalDeletion(t, ctx, fixture, seed, export,
			func(repo *store.PostgresRecordDeletionRepository) (recorddeletion.Adapter, error) {
				return portability.NewDeletionAdapter(repo)
			}, check)
	}
}

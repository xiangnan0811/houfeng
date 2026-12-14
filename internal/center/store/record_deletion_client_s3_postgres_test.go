package store_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/minio/minio-go/v7"

	"houfeng/internal/center/recordbackup"
)

// The artifact's logical key version is deliberately the same for both dumps;
// the server assigns a distinct object version to each publication.
const clientS3DumpKeyVersion = "client_recovery.v1"
const clientS3DumpObject = "published/postgres_dump/" + clientS3DumpKeyVersion

var errClientS3DigestMismatch = errors.New("archive digest mismatch")

type clientS3Archive struct {
	client       *minio.Client
	bucket       string
	store        *recordbackup.S3Store
	firstVersion string
	firstRef     recordbackup.ArtifactRef
	checkpoints  int
}

func newClientS3Archive(t *testing.T, client *minio.Client, bucket string) *clientS3Archive {
	t.Helper()
	store, err := recordbackup.NewS3Store(client, bucket)
	if err != nil {
		t.Fatal("create S3 artifact store failed")
	}
	return &clientS3Archive{client: client, bucket: bucket, store: store}
}

// roundTrip publishes a dump and returns only a verified exact-version GET.
// The caller owns both src and the returned file.
func (s *clientS3Archive) roundTrip(t *testing.T, ctx context.Context, src *os.File) *os.File {
	t.Helper()
	if s.checkpoints >= 2 {
		t.Fatal("unexpected additional archive checkpoint")
	}
	versioning, err := s.client.GetBucketVersioning(ctx, s.bucket)
	if err != nil || !versioning.Enabled() {
		t.Fatal("archive bucket versioning must be enabled")
	}

	hash := sha256.New()
	size, err := io.Copy(hash, src)
	if err != nil || size == 0 {
		t.Fatal("hash source dump failed")
	}
	var digest [sha256.Size]byte
	copy(digest[:], hash.Sum(nil))
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		t.Fatal("rewind source dump failed")
	}
	ref, err := recordbackup.NewArtifactRef("postgres_dump", clientS3DumpKeyVersion, digest, uint64(size), recordbackup.ClassificationDatabase)
	if err != nil {
		t.Fatal("create database artifact reference failed")
	}
	if s.checkpoints == 1 && digest == s.firstRef.Digest() {
		t.Fatal("checkpoint dump digests must differ")
	}
	if err := s.store.Stage(ctx, ref, src); err != nil {
		t.Fatal("stage database artifact failed")
	}
	if err := s.store.Publish(ctx, ref); err != nil {
		t.Fatal("publish database artifact failed")
	}
	info, err := s.client.StatObject(ctx, s.bucket, clientS3DumpObject, minio.StatObjectOptions{})
	if err != nil || info.VersionID == "" || info.VersionID == "null" {
		t.Fatal("published artifact lacks a server object version")
	}
	if s.checkpoints == 1 && info.VersionID == s.firstVersion {
		t.Fatal("published checkpoints must have distinct server object versions")
	}

	file, err := os.OpenFile(filepath.Join(t.TempDir(), "dump"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal("create private restored dump failed")
	}
	handedOff := false
	defer func() {
		if !handedOff {
			_ = file.Close()
		}
	}()

	requireClientS3Subtest(t, "minio_version_readback", func(t *testing.T) {
		if err := s.readVersion(ctx, info.VersionID, ref, file); err != nil {
			t.Fatal("verify exact published version failed")
		}
		current, err := s.store.Open(ctx, ref)
		if err != nil {
			t.Fatal("open current published artifact failed")
		}
		if err := verifyClientDump(current, ref, io.Discard); err != nil {
			t.Fatal("current artifact differs from exact published version")
		}
	})
	if s.checkpoints == 1 {
		requireClientS3Subtest(t, "historical_version_preserved", func(t *testing.T) {
			if err := s.readVersion(ctx, s.firstVersion, s.firstRef, io.Discard); err != nil {
				t.Fatal("verify historical published version failed")
			}
		})
		requireClientS3Subtest(t, "stale_version_rejected", func(t *testing.T) {
			if err := s.readVersion(ctx, s.firstVersion, ref, io.Discard); !errors.Is(err, errClientS3DigestMismatch) {
				t.Fatal("historical version was not rejected for its digest")
			}
		})
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal("rewind restored dump failed")
	}
	if s.checkpoints == 0 {
		s.firstVersion, s.firstRef = info.VersionID, ref
	}
	s.checkpoints++
	handedOff = true
	return file
}

func requireClientS3Subtest(t *testing.T, name string, run func(*testing.T)) {
	t.Helper()
	ran := false
	ok := t.Run(name, func(t *testing.T) {
		ran = true
		run(t)
	})
	if !ran || !ok {
		t.Fatalf("required S3 readback subtest %s did not pass", name)
	}
}

// Verify the digest before size so a stale version must fail on its content.
func (s *clientS3Archive) readVersion(ctx context.Context, version string, ref recordbackup.ArtifactRef, dst io.Writer) error {
	object, err := s.client.GetObject(ctx, s.bucket, clientS3DumpObject, minio.GetObjectOptions{VersionID: version})
	if err != nil {
		return err
	}
	return verifyClientDump(object, ref, dst)
}

func verifyClientDump(object io.ReadCloser, ref recordbackup.ArtifactRef, dst io.Writer) error {
	hash := sha256.New()
	size, readErr := io.Copy(io.MultiWriter(dst, hash), object)
	closeErr := object.Close()
	if readErr != nil {
		return readErr
	}
	if closeErr != nil {
		return closeErr
	}
	var digest [sha256.Size]byte
	copy(digest[:], hash.Sum(nil))
	if digest != ref.Digest() {
		return errClientS3DigestMismatch
	}
	if uint64(size) != ref.Size() {
		return errors.New("archive size mismatch")
	}
	return nil
}

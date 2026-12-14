package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"golang.org/x/sys/unix"

	"houfeng/internal/center/attachments"
)

const s3SecretsDir = "/run/houfeng/optional-secrets/s3"

// A local worker can inspect names but must never open the S3 secret files.
func requireEmptyLocalSecretMount(path string) error {
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return errUnavailable
	}
	dir := os.NewFile(uintptr(fd), "optional-secrets")
	defer dir.Close()
	_, err = dir.Readdirnames(1)
	if err != io.EOF {
		return errUnavailable
	}
	return nil
}

// newWorkerS3BlobStore reads only the existing Compose S3 settings. The
// credential root is fixed by the production caller and injectable in tests.
func newWorkerS3BlobStore(secretDir string) (*attachments.S3BlobStore, error) {
	endpoint := strings.TrimSpace(os.Getenv("HOUFENG_ATTACHMENT_S3_ENDPOINT"))
	bucket := strings.TrimSpace(os.Getenv("HOUFENG_ATTACHMENT_S3_BUCKET"))
	if endpoint == "" || bucket == "" || strings.Contains(endpoint, "://") {
		return nil, errUnavailable
	}
	secure := false
	if value, present := os.LookupEnv("HOUFENG_ATTACHMENT_S3_SECURE"); present {
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "1", "t", "true", "y", "yes", "on":
			secure = true
		case "0", "f", "false", "n", "no", "off":
		default:
			return nil, errUnavailable
		}
	}
	access, err := readWorkerS3Secret(secretDir, "HOUFENG_ATTACHMENT_S3_ACCESS_KEY")
	if err != nil {
		return nil, errUnavailable
	}
	secret, err := readWorkerS3Secret(secretDir, "HOUFENG_ATTACHMENT_S3_SECRET_KEY")
	if err != nil {
		return nil, errUnavailable
	}
	client, err := minio.New(endpoint, &minio.Options{Creds: credentials.NewStaticV4(access, secret, ""), Secure: secure})
	if err != nil {
		return nil, errUnavailable
	}
	blob, err := attachments.NewS3BlobStore(client, bucket)
	if err != nil {
		return nil, errUnavailable
	}
	return blob, nil
}

func readWorkerS3Secret(root, key string) (string, error) {
	path := os.Getenv(key + "_FILE")
	if os.Getenv(key) != "" || !filepath.IsAbs(root) || filepath.Clean(root) != root || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", errUnavailable
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errUnavailable
	}
	rootFD, err := unix.Openat2(unix.AT_FDCWD, root, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return "", errUnavailable
	}
	defer unix.Close(rootFD)
	fd, err := unix.Openat2(rootFD, rel, &unix.OpenHow{Flags: unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK, Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return "", errUnavailable
	}
	file := os.NewFile(uintptr(fd), "s3-secret")
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", errUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(file, 65537))
	value := strings.TrimSpace(string(body))
	if err != nil || len(body) > 65536 || value == "" || strings.ContainsRune(value, '\x00') {
		return "", errUnavailable
	}
	return value, nil
}

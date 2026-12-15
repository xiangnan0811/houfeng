//go:build linux

package composerecovery

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"

	"houfeng/internal/center/deploy"
)

// sourceComposeWriteBase projects the already authenticated stock recipe into
// a private temporary file without changing the sealed deployment assets.
func sourceComposeWriteBase(dir, path string, expected [32]byte) error {
	body, err := os.ReadFile(filepath.Join(dir, "compose.yaml"))
	if err != nil || sha256.Sum256(body) != expected {
		return errors.New("source Compose recipe changed")
	}
	body, err = deploy.SourceActivationWorkerBase(body)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	n, writeErr := f.Write(body)
	closeErr := f.Close()
	if writeErr != nil || n != len(body) || closeErr != nil {
		os.Remove(path)
		return errors.New("cannot write source Compose recipe")
	}
	return nil
}

func sourceComposeConfig(ctx context.Context, dir, project, overlay, image string, expected [32]byte, args ...string) ([]byte, error) {
	tmp, err := os.MkdirTemp("", "houfeng-source-compose-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	base := filepath.Join(tmp, "compose.yaml")
	if err := sourceComposeWriteBase(dir, base, expected); err != nil {
		return nil, err
	}
	return composeConfigBaseCommand(ctx, dir, project, overlay, image, base, args...)
}

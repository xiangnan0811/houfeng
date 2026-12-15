//go:build !linux

package deploy

import (
	"context"
	"errors"
	"io"
)

func InspectSourceBackup(context.Context, SourceBackupRequest) (SourceBackupFence, error) {
	return SourceBackupFence{}, errors.New("source Compose backup requires Linux")
}

func WithSourceBackupFence(context.Context, SourceBackupRequest, func(SourceBackupFence) error, func(SourceBackupFence) error) error {
	return errors.New("source Compose backup requires Linux")
}

func RunSourceBackupFenceParticipant(context.Context, io.Reader, io.Writer) error {
	return errors.New("source Compose backup requires Linux")
}

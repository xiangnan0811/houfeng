//go:build linux

package deploy

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"

	"houfeng/internal/center/sourceretirement"
)

func TestSourceBackupReadOrRegisterCapture(t *testing.T) {
	ctx := context.Background()
	capture := sourceretirement.RecoveryCapture{CaptureID: "capture", Generation: 1, DeploymentID: "deployment", Purpose: "final_transfer"}
	capture.ManifestDigest[0] = 1
	capture.CiphertextDigest[0] = 2
	capture.StoppedWriterDigest[0] = 3
	capture.InventoryDigest[0] = 4
	stored := capture
	stored.PrepareHighWater = 9
	stored.TerminalSequence = 11

	t.Run("committed cut replays without fresh inventory", func(t *testing.T) {
		got, err := sourceBackupReadOrRegisterCapture(capture, func(_ context.Context, id string) (sourceretirement.RecoveryCapture, error) {
			if id != capture.CaptureID {
				t.Fatalf("read capture %q", id)
			}
			return stored, nil
		}, func() (sourceretirement.RecoveryCapture, error) {
			t.Fatal("committed cut must not recheck inventory or register")
			return sourceretirement.RecoveryCapture{}, nil
		}, ctx)
		if err != nil || got != stored {
			t.Fatalf("committed capture replay: %v", err)
		}
	})

	for _, field := range []string{"id", "generation", "deployment", "application", "witness", "purpose", "manifest", "ciphertext", "stopped", "inventory"} {
		t.Run("reject changed "+field, func(t *testing.T) {
			changed := stored
			switch field {
			case "id":
				changed.CaptureID = "other"
			case "generation":
				changed.Generation++
			case "deployment":
				changed.DeploymentID = "other"
			case "application":
				changed.Application.ID = "other"
			case "witness":
				changed.Witness.ID = "other"
			case "purpose":
				changed.Purpose = "backup"
			case "manifest":
				changed.ManifestDigest[0]++
			case "ciphertext":
				changed.CiphertextDigest[0]++
			case "stopped":
				changed.StoppedWriterDigest[0]++
			case "inventory":
				changed.InventoryDigest[0]++
			}
			_, err := sourceBackupReadOrRegisterCapture(capture, func(context.Context, string) (sourceretirement.RecoveryCapture, error) {
				return changed, nil
			}, func() (sourceretirement.RecoveryCapture, error) {
				t.Fatal("conflicting capture must never be overwritten")
				return sourceretirement.RecoveryCapture{}, nil
			}, ctx)
			if err == nil {
				t.Fatal("accepted a different committed capture")
			}
		})
	}

	t.Run("missing capture registers and reads back", func(t *testing.T) {
		reads := 0
		got, err := sourceBackupReadOrRegisterCapture(capture, func(context.Context, string) (sourceretirement.RecoveryCapture, error) {
			reads++
			if reads == 1 {
				return sourceretirement.RecoveryCapture{}, fmt.Errorf("lookup: %w", pgx.ErrNoRows)
			}
			return stored, nil
		}, func() (sourceretirement.RecoveryCapture, error) { return stored, nil }, ctx)
		if err != nil || got != stored || reads != 2 {
			t.Fatalf("new capture registration: %v, reads %d", err, reads)
		}
	})

	t.Run("new capture requires exact readback", func(t *testing.T) {
		reads := 0
		_, err := sourceBackupReadOrRegisterCapture(capture, func(context.Context, string) (sourceretirement.RecoveryCapture, error) {
			reads++
			if reads == 1 {
				return sourceretirement.RecoveryCapture{}, pgx.ErrNoRows
			}
			changed := stored
			changed.TerminalSequence++
			return changed, nil
		}, func() (sourceretirement.RecoveryCapture, error) { return stored, nil }, ctx)
		if err == nil {
			t.Fatal("accepted a registration with a different readback")
		}
	})

	t.Run("uncertain read never registers", func(t *testing.T) {
		_, err := sourceBackupReadOrRegisterCapture(capture, func(context.Context, string) (sourceretirement.RecoveryCapture, error) {
			return sourceretirement.RecoveryCapture{}, errors.New("connection failed")
		}, func() (sourceretirement.RecoveryCapture, error) {
			t.Fatal("uncertain read attempted registration")
			return sourceretirement.RecoveryCapture{}, nil
		}, ctx)
		if err == nil {
			t.Fatal("accepted uncertain capture lookup")
		}
	})
}

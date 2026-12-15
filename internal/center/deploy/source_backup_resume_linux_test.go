//go:build linux

package deploy

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSourceBackupWaitProcessorAllowsEntrypointExec(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	observations := 0
	err := sourceBackupWaitProcessorObservation(ctx, func(context.Context) error {
		observations++
		if observations == 1 {
			return errors.New("reader entrypoint has not execed")
		}
		return nil
	})
	if err != nil || observations < 2 {
		t.Fatalf("processor was not observed after its entrypoint: observations=%d error=%v", observations, err)
	}
}

func TestSourceBackupWaitProcessorStopsOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sourceBackupWaitProcessorObservation(ctx, func(context.Context) error { return errors.New("still starting") }); err == nil {
		t.Fatal("accepted processor that never became ready")
	}
}

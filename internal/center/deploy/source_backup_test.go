package deploy

import (
	"context"
	"testing"

	"houfeng/internal/center/sourceretirement"
)

func TestSourceBackupRegistrationRequiresLiveSeal(t *testing.T) {
	calls := 0
	registration := &sourceBackupRegistration{register: func(_ context.Context, capture sourceretirement.RecoveryCapture) (sourceretirement.RecoveryCapture, error) {
		calls++
		return capture, nil
	}}
	fence := SourceBackupFence{registration: registration}
	capture := sourceretirement.RecoveryCapture{CaptureID: "original"}
	if _, err := fence.RegisterFinalCapture(context.Background(), capture); err == nil || calls != 0 {
		t.Fatal("inactive capability accepted registration")
	}
	registration.active = true
	if got, err := fence.RegisterFinalCapture(context.Background(), capture); err != nil || got != capture || calls != 1 {
		t.Fatalf("active registration = %v, %v", got, err)
	}
	registration.active = false
	if _, err := fence.RegisterFinalCapture(context.Background(), capture); err == nil || calls != 1 {
		t.Fatal("expired capability accepted registration")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	registration.active = true
	if _, err := fence.RegisterFinalCapture(ctx, capture); err == nil || calls != 1 {
		t.Fatal("canceled capability accepted registration")
	}
}

package deploy

import (
	"context"
	"errors"
	"sync"
	"time"

	"houfeng/internal/center/sourceretirement"
)

// SourceBackupRequest binds the capture ID to the original enrollment, physical
// source and requested operation. Fence.RecoveryID is the capture ID; the
// enrollment request retains its separate original recovery ID.
type SourceBackupRequest struct {
	Fence                 ComposeOfflineFenceRequest
	EnrollmentRecoveryID  string
	EnrollmentRequestPath string
	Application           sourceretirement.DomainIdentity
	DeploymentID          string
	ImageID               string
	Purpose               string
	FreezeTimeout         time.Duration
}

// SourceBackupFence is valid only within the guarded callback. Registration is
// available only during the seal callback of a final transfer.
type SourceBackupFence struct {
	ComposeOfflineFence
	Application         sourceretirement.DomainIdentity
	Witness             sourceretirement.DomainIdentity
	StoppedWriterDigest [32]byte
	registration        *sourceBackupRegistration
}

type sourceBackupRegistration struct {
	mu       sync.Mutex
	active   bool
	register func(context.Context, sourceretirement.RecoveryCapture) (sourceretirement.RecoveryCapture, error)
}

var errSourceBackupRegistration = errors.New("source backup registration is unavailable")

// ErrSourceBackupEligibilityBlocked denotes a proven unsupported source backup
// or final-transfer obligation; transport and observation failures do not use it.
var ErrSourceBackupEligibilityBlocked = errors.New("source backup or final transfer is blocked by an unsupported recovery obligation")

// RegisterFinalCapture registers the exact archive and inventory retained by
// this operation's guarded witness participant. It cannot escape seal scope.
func (f SourceBackupFence) RegisterFinalCapture(ctx context.Context, capture sourceretirement.RecoveryCapture) (sourceretirement.RecoveryCapture, error) {
	if ctx == nil || f.registration == nil {
		return sourceretirement.RecoveryCapture{}, errSourceBackupRegistration
	}
	f.registration.mu.Lock()
	defer f.registration.mu.Unlock()
	if !f.registration.active || f.registration.register == nil || ctx.Err() != nil {
		return sourceretirement.RecoveryCapture{}, errSourceBackupRegistration
	}
	return f.registration.register(ctx, capture)
}

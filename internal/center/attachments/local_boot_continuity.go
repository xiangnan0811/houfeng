package attachments

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"time"
)

const ComposeLocalBootContinuityPath = "/run/houfeng-local-boot-continuity.json"

const (
	ManagedLocalBootMountPath     = "/run/houfeng-managed-local-boot"
	ManagedLocalBootAdmissionPath = ManagedLocalBootMountPath + "/admission.json"
	ManagedLocalBootReadyPath     = ManagedLocalBootMountPath + "/ready.json"
	ManagedLocalBootEnv           = "HOUFENG_MANAGED_LOCAL_BOOT"
	ManagedLocalBootOperationEnv  = "HOUFENG_MANAGED_LOCAL_BOOT_OPERATION"
)

// ManagedLocalBootAdmission is the controller's canonical ordinary namespace receipt.
type ManagedLocalBootAdmission struct {
	Version        int    `json:"version"`
	OriginalBootID string `json:"original_boot_id"`
	CurrentBootID  string `json:"current_boot_id"`
	MarkerSHA256   string `json:"marker_sha256"`
	NamespaceID    string `json:"namespace_id"`
	IncarnationID  string `json:"incarnation_id"`
	RequestID      string `json:"request_id"`
}

// ManagedLocalBootReady binds a verified initializer to a deployment and admission.
type ManagedLocalBootReady struct {
	Version         int    `json:"version"`
	OperationID     string `json:"operation_id"`
	DeploymentID    string `json:"deployment_id"`
	AdmissionSHA256 string `json:"admission_sha256"`
	DirectoryDevice uint64 `json:"directory_device"`
	DirectoryInode  uint64 `json:"directory_inode"`
}

// Valid checks the canonical ready receipt fields.
func (ready ManagedLocalBootReady) Valid() bool {
	return ready.Version == 1 && ready.DirectoryDevice != 0 && ready.DirectoryInode != 0 &&
		validManagedBootBinding(ready.OperationID, ready.DeploymentID) && len(ready.AdmissionSHA256) == 64 && lowercaseHex(ready.AdmissionSHA256)
}

func validManagedBootBinding(operation, deployment string) bool {
	if len(operation) == 0 || len(operation) > 128 || len(deployment) != 67 || deployment[:3] != "dp-" || !lowercaseHex(deployment[3:]) {
		return false
	}
	for _, c := range operation {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// Matches requires the exact canonical admission and caller's verified identities.
func (ready ManagedLocalBootReady) Matches(admission ManagedLocalBootAdmission, operation, deployment string) bool {
	if !ready.Valid() || ready.OperationID != operation || ready.DeploymentID != deployment || !admission.Valid() {
		return false
	}
	data, err := json.Marshal(admission)
	if err != nil {
		return false
	}
	digest := sha256.Sum256(append(data, '\n'))
	return ready.AdmissionSHA256 == hex.EncodeToString(digest[:])
}

var errManagedBootPending = errors.New("managed local boot publication pending")

// WaitManagedLocalBootStartup waits before taking backup locks. Callers must
// still check the verified launch binding at bootstrap and on storage access.
func WaitManagedLocalBootStartup(ctx context.Context, deployment string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return waitManagedBootPublication(ctx, func() error {
		_, err := ReadManagedLocalBootRuntime(deployment)
		return err
	})
}

func waitManagedBootPublication(ctx context.Context, check func() error) error {
	var tick <-chan time.Time
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := check(); !errors.Is(err, errManagedBootPending) {
			return err
		}
		if tick == nil {
			slog.Info("waiting for managed local boot publication")
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			tick = ticker.C
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick:
		}
	}
}

// ReadManagedLocalBootRuntime verifies the active initializer receipt against
// the operation, verified deployment and current kernel boot.
func ReadManagedLocalBootRuntime(deployment string) (ManagedLocalBootAdmission, error) {
	return readManagedLocalBootRuntime(ManagedLocalBootAdmissionPath, ManagedLocalBootReadyPath, os.Getenv(ManagedLocalBootOperationEnv), deployment)
}

func readManagedLocalBootRuntime(admissionPath, readyPath, operation, deployment string) (ManagedLocalBootAdmission, error) {
	return readManagedLocalBootRuntimeProtected(admissionPath, readyPath, operation, deployment)
}

func (admission ManagedLocalBootAdmission) Valid() bool {
	return admission.Version == 1 && validBootUUID(admission.OriginalBootID) && validBootUUID(admission.CurrentBootID) &&
		validBootUUID(admission.NamespaceID) && validBootUUID(admission.IncarnationID) && validBootUUID(admission.RequestID) &&
		len(admission.MarkerSHA256) == 64 && lowercaseHex(admission.MarkerSHA256)
}

func (admission ManagedLocalBootAdmission) Continuity() LocalBootContinuity {
	if !admission.Valid() || admission.OriginalBootID == admission.CurrentBootID {
		return LocalBootContinuity{}
	}
	return LocalBootContinuity{PreviousBootID: admission.OriginalBootID, CurrentBootID: admission.CurrentBootID, MarkerSHA256: admission.MarkerSHA256}
}

// LocalBootContinuity identifies the one authorized transition of an ordinary
// local namespace from its recorded boot to the current physical boot.
type LocalBootContinuity struct {
	PreviousBootID string `json:"previous_boot_id"`
	CurrentBootID  string `json:"current_boot_id"`
	MarkerSHA256   string `json:"marker_sha256"`
}

func (proof LocalBootContinuity) Valid() bool {
	return validBootUUID(proof.PreviousBootID) && validBootUUID(proof.CurrentBootID) &&
		proof.PreviousBootID != proof.CurrentBootID && len(proof.MarkerSHA256) == 64 && lowercaseHex(proof.MarkerSHA256)
}

func validBootUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i := range len(value) {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if value[i] != '-' {
				return false
			}
		} else if !lowercaseHex(value[i : i+1]) {
			return false
		}
	}
	return true
}

func lowercaseHex(value string) bool {
	for i := range len(value) {
		c := value[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

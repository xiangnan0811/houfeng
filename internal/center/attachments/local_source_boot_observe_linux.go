//go:build linux

package attachments

import (
	"context"
	"errors"

	"golang.org/x/sys/unix"
)

// ObserveSourceRecoveryLocalNamespace measures the live boot only after the
// closed or active recovered namespace still matches every recorded physical
// identity. The caller must hold the source guard and check the C85 recovery
// and handoff proof separately. This function never creates or changes files.
func ObserveSourceRecoveryLocalNamespace(ctx context.Context, recorded LocalNamespace) (string, error) {
	if ctx == nil || recorded.SourceRecoveryID == nil || *recorded.SourceRecoveryID == "" || (recorded.AdmissionState != "closed" && recorded.AdmissionState != "active") {
		return "", ErrLocalIdentityChanged
	}
	files := emptyLocalDescriptors()
	defer files.close()
	var err error
	files.root, err = openLocalRoot(recorded.RootPath, false, recorded.OwnerUID, recorded.OwnerGID)
	if err != nil {
		return "", err
	}
	files.provision, err = openLocalProvisionLock(ctx, files.root, false, false, recorded.OwnerUID, recorded.OwnerGID)
	if err != nil {
		return "", err
	}
	files.digest, err = openLocalAt(files.root, "sha256", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return "", err
	}
	files.locks, err = openLocalAt(files.root, ".locks", unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return "", err
	}
	if err := localValidateUnboundEntries(files.root, true, true); err != nil {
		return "", errors.Join(ErrLocalIdentityChanged, err)
	}
	physical, err := inspectLocalNamespace(recorded.RootPath, files, recorded.OwnerUID, recorded.OwnerGID)
	if err != nil {
		return "", err
	}
	boot := physical.BootID
	physical.BootID = recorded.BootID
	recorded.SourceRecoveryID = nil
	if !sameLocalNamespaceIdentity(recorded, physical) {
		return "", ErrLocalIdentityChanged
	}
	return boot, nil
}

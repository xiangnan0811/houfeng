//go:build linux

package deploy

import "context"

// VerifySourceRestoreProcess applies the stock source activation process proof to
// a restored service using the pinned image and measured executable digest.
func VerifySourceRestoreProcess(ctx context.Context, id, service, image, digest string) error {
	e := SourceActivationEvidence{ImageID: image}
	switch service {
	case "houfeng-record-authority":
		e.AdminSHA256 = digest
	case "houfeng-content-processor":
		e.ProcessorSHA256 = digest
	case "houfeng":
		e.CenterSHA256 = digest
	default:
		return errComposeOfflineFence
	}
	return sourceActivationVerifyProcess(ctx, id, service, e)
}

// SourceRestoreProcessIdentity identifies one continuous Linux process.
type SourceRestoreProcessIdentity struct {
	PID   int
	Start uint64
}

// ObserveSourceRestoreProcess binds the stock executable and health proof to
// the same process before and after measurement.
func ObserveSourceRestoreProcess(ctx context.Context, id, service, image, digest string) (SourceRestoreProcessIdentity, error) {
	var zero SourceRestoreProcessIdentity
	pid, _, err := ordinaryRuntimePIDAndHealth(ctx, id)
	if err != nil || pid <= 0 {
		return zero, errComposeOfflineFence
	}
	start, err := ledgerPredecessorStart(pid)
	if err != nil || VerifySourceRestoreProcess(ctx, id, service, image, digest) != nil {
		return zero, errComposeOfflineFence
	}
	after, _, err := ordinaryRuntimePIDAndHealth(ctx, id)
	if err != nil || after != pid {
		return zero, errComposeOfflineFence
	}
	afterStart, err := ledgerPredecessorStart(pid)
	if err != nil || start != afterStart {
		return zero, errComposeOfflineFence
	}
	return SourceRestoreProcessIdentity{PID: pid, Start: start}, nil
}

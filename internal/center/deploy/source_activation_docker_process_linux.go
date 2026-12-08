//go:build linux

package deploy

import (
	"context"
	"encoding/hex"
	"fmt"

	"houfeng/internal/center/recordbirth"
)

func sourceActivationVerifyProcess(ctx context.Context, id, service string, e SourceActivationEvidence) error {
	var digest string
	uid, gid, healthy := 10001, 10001, true
	switch service {
	case "houfeng":
		digest = e.CenterSHA256
	case "houfeng-content-processor":
		digest, healthy = e.ProcessorSHA256, false
	case "houfeng-record-authority":
		digest, uid, gid = e.AdminSHA256, 10002, 10002
	default:
		return errComposeOfflineFence
	}
	if ctx == nil || !fenceID.MatchString(id) || !fenceID.MatchString(digest) {
		return errComposeOfflineFence
	}
	before, err := fenceInspect(ctx, id)
	if err != nil || before.anchor.Image != e.ImageID || before.state != "running" || before.scheduler {
		return errComposeOfflineFence
	}
	pid, health, err := ordinaryRuntimePIDAndHealth(ctx, id)
	if err != nil || pid <= 0 || (healthy && health != "healthy") || (!healthy && health != "") || !ordinaryRuntimeCredentials(pid, uid, gid) {
		return errComposeOfflineFence
	}
	start, err := ledgerPredecessorStart(pid)
	if err != nil {
		return errComposeOfflineFence
	}
	actual, err := recordbirth.DigestExecutable(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil || hex.EncodeToString(actual[:]) != digest {
		return errComposeOfflineFence
	}
	afterStart, err := ledgerPredecessorStart(pid)
	after, inspectErr := fenceInspect(ctx, id)
	afterPID, afterHealth, healthErr := ordinaryRuntimePIDAndHealth(ctx, id)
	if err != nil || inspectErr != nil || healthErr != nil || afterStart != start || afterPID != pid || after.state != "running" || !ordinaryRuntimeCredentials(pid, uid, gid) || !fenceSameAnchors(before.anchor, after.anchor) || (healthy && afterHealth != "healthy") || (!healthy && afterHealth != "") {
		return errComposeOfflineFence
	}
	return nil
}

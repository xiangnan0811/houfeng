//go:build !linux

package deploy

import (
	"context"
	"errors"
)

func PrepareComposeSourceDualAdmission(context.Context, ComposeOfflineFenceRequest, string, func(context.Context, ComposeOfflineFence, SourceMaintenanceConfig) (SourceLaunchContinuationAccess, error)) (SourceLaunchContinuation, error) {
	return SourceLaunchContinuation{}, errors.New("source dual admission requires Linux")
}

//go:build !linux

package deploy

import (
	"context"
	"errors"
)

func ContinueComposeSourceLaunch(context.Context, ComposeOfflineFenceRequest, func(context.Context, ComposeOfflineFence, SourceMaintenanceConfig) (SourceLaunchContinuationAccess, error)) (SourceLaunchContinuation, error) {
	return SourceLaunchContinuation{}, errors.New("source launch continuation requires Linux")
}

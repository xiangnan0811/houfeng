//go:build !linux

package deploy

import (
	"context"
	"errors"
)

func ActivateComposeSource(context.Context, string, string) (SourceLaunchContinuation, error) {
	return SourceLaunchContinuation{}, errors.New("source Compose activation requires Linux")
}

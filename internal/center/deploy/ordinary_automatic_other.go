//go:build !linux

package deploy

import (
	"context"
	"errors"
)

// RunAutomaticComposeUpgrade requires Linux Docker and process fencing.
func RunAutomaticComposeUpgrade(context.Context, string) (string, error) {
	return "", errors.New("ordinary Compose upgrade requires Linux")
}

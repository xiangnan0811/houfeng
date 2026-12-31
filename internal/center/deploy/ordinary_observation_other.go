//go:build !linux

package deploy

import (
	"context"
	"errors"
)

// ObserveOrdinaryUpgrade requires Linux protected file and Docker semantics.
func ObserveOrdinaryUpgrade(context.Context, string, bool) error {
	return errors.New("upgrade observation requires Linux")
}

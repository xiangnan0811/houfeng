//go:build !linux

package deploy

import (
	"context"
	"errors"
)

func RunManagedLocalBoot(context.Context, string) error {
	return errors.New("managed local boot requires Linux")
}

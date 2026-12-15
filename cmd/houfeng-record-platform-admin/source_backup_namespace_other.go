//go:build !linux

package main

import (
	"context"
	"errors"
)

func verifyComposeSourceBackupLocalNamespace(context.Context) error {
	return errors.New("Compose source backup requires Linux")
}

func verifyComposeRestoredSourceBackupLocalNamespace(context.Context) error {
	return errors.New("Compose source backup requires Linux")
}

//go:build !linux

package deploy

import (
	"context"
	"errors"
)

func RestoreComposeLocalNamespace(context.Context) error {
	return errors.New("Compose local namespace restore requires Linux")
}

func VerifyComposeRestoredLocalNamespace(context.Context) error {
	return errors.New("Compose local namespace restore requires Linux")
}

func VerifyComposeBackupLocalNamespace(context.Context) error {
	return errors.New("Compose local namespace backup requires Linux")
}

func RecoverComposeRestoredEvidence(context.Context) (bool, error) {
	return false, errors.New("Compose evidence restore requires Linux")
}

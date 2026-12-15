//go:build !linux

package attachments

import "context"

func ObserveSourceRecoveryLocalNamespace(context.Context, LocalNamespace) (string, error) {
	return "", ErrInvalidBlobStoreConfig
}

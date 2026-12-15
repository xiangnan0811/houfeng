//go:build linux

package main

import (
	"context"

	"houfeng/internal/center/deploy"
)

func verifyComposeSourceBackupLocalNamespace(ctx context.Context) error {
	return deploy.VerifyComposeSourceBackupLocalNamespace(ctx)
}

func verifyComposeRestoredSourceBackupLocalNamespace(ctx context.Context) error {
	return deploy.VerifyComposeRestoredSourceBackupLocalNamespace(ctx)
}

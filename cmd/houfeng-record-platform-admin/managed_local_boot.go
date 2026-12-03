package main

import (
	"context"
	"errors"
	"path/filepath"

	"houfeng/internal/center/deploy"
)

func runManagedLocalBoot(ctx context.Context, args []string) error {
	if len(args) != 3 || args[0] != "deploy-local-boot" || args[1] != "--project-directory" || !filepath.IsAbs(args[2]) || filepath.Clean(args[2]) != args[2] || args[2] == "/" {
		return errors.New("deploy-local-boot requires --project-directory with an absolute project path")
	}
	return deploy.RunManagedLocalBoot(ctx, args[2])
}

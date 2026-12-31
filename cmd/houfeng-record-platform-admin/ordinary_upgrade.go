package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"houfeng/internal/center/deploy"
)

// The root host controller consumes a protected, retry-stable request file.
func runOrdinaryComposeUpgrade(ctx context.Context, args []string) error {
	run := deploy.RunOrdinaryComposeUpgrade
	if args[0] == "deploy-ordinary-automatic" {
		run = deploy.RunAutomaticComposeUpgrade
	}
	return runOrdinaryComposeUpgradeWith(ctx, args, os.Stderr, run)
}

func runOrdinaryComposeUpgradeWith(ctx context.Context, args []string, stderr io.Writer, run func(context.Context, string) (string, error)) error {
	if len(args) != 3 || args[1] != "--request-file" || !filepath.IsAbs(args[2]) || filepath.Clean(args[2]) != args[2] {
		return errors.New("ordinary upgrade requires --request-file with an absolute protected path")
	}
	switch args[0] {
	case "deploy-ordinary-baseline", "deploy-ordinary-observe":
		return deploy.ObserveOrdinaryUpgrade(ctx, args[2], args[0] == "deploy-ordinary-observe")
	case "deploy-ordinary-upgrade", "deploy-ordinary-automatic":
	default:
		return errors.New("unknown ordinary upgrade command")
	}
	operationID, err := run(ctx, args[2])
	if err != nil {
		if args[0] == "deploy-ordinary-automatic" && errors.Is(err, deploy.ErrOrdinaryColdRequired) {
			_, _ = fmt.Fprintf(stderr, "Ordinary cold copy required: operation_id=%s\n", operationID)
		}
		return err
	}
	// A closed stderr pipe must not turn a successful upgrade into SIGPIPE termination.
	sigpipe := make(chan os.Signal, 1)
	signal.Notify(sigpipe, syscall.SIGPIPE)
	defer signal.Stop(sigpipe)
	_, _ = fmt.Fprintf(stderr, "Ordinary cold upgrade complete: operation_id=%s; target runtime checks passed\n", operationID)
	return nil
}

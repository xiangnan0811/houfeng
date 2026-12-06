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
	return runOrdinaryComposeUpgradeWith(ctx, args, os.Stderr, deploy.RunOrdinaryComposeUpgrade)
}

func runOrdinaryComposeUpgradeWith(ctx context.Context, args []string, stderr io.Writer, run func(context.Context, string) (string, error)) error {
	if len(args) != 3 || args[0] != "deploy-ordinary-upgrade" || args[1] != "--request-file" || !filepath.IsAbs(args[2]) || filepath.Clean(args[2]) != args[2] {
		return errors.New("deploy-ordinary-upgrade requires --request-file with an absolute protected path")
	}
	operationID, err := run(ctx, args[2])
	if err != nil {
		return err
	}
	// A closed stderr pipe must not turn a successful upgrade into SIGPIPE termination.
	sigpipe := make(chan os.Signal, 1)
	signal.Notify(sigpipe, syscall.SIGPIPE)
	defer signal.Stop(sigpipe)
	_, _ = fmt.Fprintf(stderr, "Ordinary cold upgrade complete: operation_id=%s; target runtime checks passed\n", operationID)
	return nil
}

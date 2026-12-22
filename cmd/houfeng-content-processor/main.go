package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"houfeng/internal/center/attachments"
	"houfeng/internal/center/backupfence"
)

func main() {
	if err := runContentProcessorCommand(); err != nil && !errors.Is(err, context.Canceled) {
		logContentProcessorFailure("content processor stopped", err)
		os.Exit(1)
	}
}

func runContentProcessorCommand() error {
	if len(os.Args) >= 2 && os.Args[1] == renderDocumentPDFCommand {
		return runRenderDocumentPDF()
	}
	slog.Info("content processor starting")
	defer slog.Info("content processor stopped")
	config, err := loadContentProcessorConfig()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if os.Getenv(attachments.ManagedLocalBootEnv) == "true" {
		if err := attachments.WaitManagedLocalBootStartup(ctx, config.RecordDeploymentID); err != nil {
			return err
		}
	}
	var fence *backupfence.Participant
	var releaseStartup func()
	if os.Getenv(backupfence.RequiredEnv) == "true" {
		fence, releaseStartup, err = backupfence.Join(ctx, backupfence.RuntimeDir, "processor")
		if err != nil {
			return err
		}
		defer fence.Close()
		defer func() {
			if releaseStartup != nil {
				releaseStartup()
			}
		}()
	}
	return runContentProcessor(ctx, config, processorBootstrapDeps{backupFence: fence, releaseStartup: func() {
		if releaseStartup != nil {
			releaseStartup()
			releaseStartup = nil
		}
	}})
}

func runContentProcessor(
	ctx context.Context,
	config contentProcessorConfig,
	dependencies processorBootstrapDeps,
) error {
	runtime, cleanup, err := bootstrapContentProcessor(ctx, config, dependencies)
	if err != nil {
		return err
	}
	defer cleanup()
	if dependencies.releaseStartup != nil {
		dependencies.releaseStartup()
	}
	return runtime.Run(ctx)
}

func logContentProcessorFailure(message string, err error) {
	// Bootstrap and dependency errors may wrap configuration, endpoint, or
	// scanner details.  Log only a closed category; never emit the raw error.
	slog.Error(message, "class", safeProcessorErrorClass(err))
}

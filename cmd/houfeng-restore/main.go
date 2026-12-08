package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"houfeng/internal/center/composerecovery"
	"houfeng/internal/center/recordrestore"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error("houfeng-restore failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: houfeng-restore plan|apply|verify [options]")
	}
	var options composerecovery.Options
	flags := flag.NewFlagSet("houfeng-restore "+args[0], flag.ContinueOnError)
	profile := flags.String("profile", "local", "ordinary local Compose profile")
	flags.StringVar(&options.ProjectDir, "project-directory", "", "absolute destination Compose directory")
	flags.StringVar(&options.ProjectName, "project-name", "", "isolated Compose project name when different from the directory")
	flags.StringVar(&options.Archive, "archive", "", "absolute encrypted backup filename")
	flags.StringVar(&options.IdentityPath, "identity-file", "", "private age identity file")
	if args[0] == "plan" || args[0] == "apply" {
		flags.StringVar(&options.TargetImageID, "target-image-id", "", "local immutable Houfeng image ID for a supported forward restore")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected restore arguments")
	}
	if *profile != "local" {
		return recordrestore.ErrRestoreUnavailable
	}
	var result composerecovery.Report
	var err error
	switch args[0] {
	case "plan":
		result, err = composerecovery.RestorePlan(ctx, options)
	case "apply":
		result, err = composerecovery.RestoreApply(ctx, options)
	case "verify":
		result, err = composerecovery.RestoreVerify(ctx, options)
	default:
		return errors.New("expected restore command plan, apply, or verify")
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

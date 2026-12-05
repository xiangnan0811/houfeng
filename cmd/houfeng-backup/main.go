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
	"time"

	"houfeng/internal/center/composerecovery"
	"houfeng/internal/center/recordbackup"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		slog.Error("houfeng-backup failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: houfeng-backup plan|create|verify [options]")
	}
	var options composerecovery.Options
	flags := flag.NewFlagSet("houfeng-backup "+args[0], flag.ContinueOnError)
	profile := flags.String("profile", "local", "ordinary local Compose profile")
	flags.StringVar(&options.ProjectDir, "project-directory", "", "absolute source Compose directory")
	flags.StringVar(&options.ProjectName, "project-name", "", "existing Compose project name when different from the directory")
	flags.StringVar(&options.Archive, "archive", "", "absolute encrypted backup filename")
	flags.StringVar(&options.Recipient, "recipient", "", "age public recipient for create")
	flags.StringVar(&options.IdentityPath, "identity-file", "", "private age identity file for verify")
	flags.StringVar(&options.AgentStateDir, "agent-state-directory", "", "absolute directory containing stopped Agents' coordinated state")
	if args[0] == "plan" || args[0] == "create" {
		flags.BoolVar(&options.AllowMissingAgentState, "allow-missing-agent-state", false, "allow omission of unavailable active Agent state")
	}
	flags.DurationVar(&options.FreezeTimeout, "freeze-timeout", 20*time.Second, "maximum time for the write barrier and snapshot cut")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected backup arguments")
	}
	if *profile != "local" {
		return recordbackup.ErrBackupUnavailable
	}
	var result composerecovery.Report
	var err error
	switch args[0] {
	case "plan":
		result, err = composerecovery.BackupPlan(ctx, options)
	case "create":
		result, err = composerecovery.BackupCreate(ctx, options)
	case "verify":
		var summary recordbackup.ComposeBundleSummary
		summary, err = recordbackup.OpenComposeBundle(ctx, options.Archive, "", options.IdentityPath)
		result = composerecovery.Report{Stage: "backup_verified", Identity: summary.Identity, Files: summary.Files, Bytes: summary.Bytes, AgentState: summary.AgentState}
	default:
		return errors.New("expected backup command plan, create, or verify")
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

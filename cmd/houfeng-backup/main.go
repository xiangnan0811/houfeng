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
	"houfeng/internal/center/deploy"
	"houfeng/internal/center/recordbackup"
)

type sourceVerificationReport struct {
	CaptureID             string `json:"capture_id"`
	Purpose               string `json:"purpose"`
	PredecessorGeneration int64  `json:"predecessor_generation"`
	ManifestSHA256        string `json:"manifest_sha256"`
	CiphertextSHA256      string `json:"ciphertext_sha256"`
}

type backupReport struct {
	composerecovery.Report
	Source *sourceVerificationReport `json:"source,omitempty"`
}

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
	switch args[0] {
	case "manage", "install":
		return manage(ctx, args[0], args[1:])
	case "offsite":
		return offsite(ctx, args[1:])
	}
	if args[0] == "__source-backup-fence" {
		if len(args) != 1 {
			return errors.New("unexpected source backup participant arguments")
		}
		return deploy.RunSourceBackupFenceParticipant(ctx, os.Stdin, os.Stdout)
	}
	var options composerecovery.Options
	var sourceRequest string
	flags := flag.NewFlagSet("houfeng-backup "+args[0], flag.ContinueOnError)
	profile := flags.String("profile", "local", "ordinary local Compose profile")
	flags.StringVar(&options.ProjectDir, "project-directory", "", "absolute source Compose directory")
	flags.StringVar(&options.ProjectName, "project-name", "", "existing Compose project name when different from the directory")
	flags.StringVar(&options.Archive, "archive", "", "absolute encrypted backup filename")
	flags.StringVar(&options.Recipient, "recipient", "", "age public recipient for create")
	flags.StringVar(&options.IdentityPath, "identity-file", "", "private age identity file for verify")
	flags.StringVar(&options.AgentStateDir, "agent-state-directory", "", "absolute directory containing stopped Agents' coordinated state")
	if args[0] == "plan" || args[0] == "create" {
		flags.StringVar(&sourceRequest, "source-request-file", "", "absolute protected source capture request")
		flags.BoolVar(&options.AllowMissingAgentState, "allow-missing-agent-state", false, "allow omission of unavailable active Agent state")
	}
	flags.DurationVar(&options.FreezeTimeout, "freeze-timeout", 20*time.Second, "maximum time for the write barrier and snapshot cut")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected backup arguments")
	}
	sourceRequested := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "source-request-file" {
			sourceRequested = true
		}
	})
	if sourceRequested && sourceRequest == "" {
		return errors.New("source capture request file is required")
	}
	if *profile != "local" {
		return recordbackup.ErrBackupUnavailable
	}
	var result backupReport
	var err error
	switch args[0] {
	case "plan":
		if sourceRequested {
			if options.Archive != "" || options.Recipient != "" || options.IdentityPath != "" {
				return errors.New("source backup plan does not accept archive or encryption options")
			}
			result.Report, err = composerecovery.SourceBackupPlan(ctx, options, sourceRequest)
		} else {
			result.Report, err = composerecovery.BackupPlan(ctx, options)
		}
	case "create":
		if sourceRequested {
			if options.IdentityPath != "" {
				return errors.New("source backup create does not accept an identity file")
			}
			var summary recordbackup.ComposeSourceBundleSummary
			summary, err = composerecovery.SourceBackupCreate(ctx, options, sourceRequest)
			if err == nil {
				result.Report = composerecovery.Report{Stage: "source_backup_created", Identity: summary.Bundle.Identity, Files: summary.Bundle.Files, Bytes: summary.Bundle.Bytes, AgentState: summary.Bundle.AgentState}
				result.Source = &sourceVerificationReport{CaptureID: summary.Source.CaptureID, Purpose: summary.Source.Purpose, PredecessorGeneration: summary.Source.PredecessorGeneration, ManifestSHA256: summary.Bundle.ManifestSHA256, CiphertextSHA256: summary.CiphertextSHA256}
			}
		} else {
			result.Report, err = composerecovery.BackupCreate(ctx, options)
		}
	case "verify":
		var summary recordbackup.ComposeBundleSummary
		var source *recordbackup.ComposeSourceBundleSummary
		summary, source, err = recordbackup.VerifyComposeBundle(ctx, options.Archive, options.IdentityPath)
		result.Report = composerecovery.Report{Stage: "backup_verified", Identity: summary.Identity, Files: summary.Files, Bytes: summary.Bytes, AgentState: summary.AgentState}
		if source != nil {
			result.Source = &sourceVerificationReport{CaptureID: source.Source.CaptureID, Purpose: source.Source.Purpose, PredecessorGeneration: source.Source.PredecessorGeneration, ManifestSHA256: source.Bundle.ManifestSHA256, CiphertextSHA256: source.CiphertextSHA256}
		}
	default:
		return errors.New("expected backup command plan, create, or verify")
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}

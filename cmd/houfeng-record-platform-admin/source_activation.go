package main

import (
	"context"
	"encoding/json"
	"os"

	"houfeng/internal/center/deploy"
)

func runSourceComposeActivation(ctx context.Context, args []string) error {
	if len(args) != 6 || args[0] != "source-authority" || args[1] != "activate-compose-launch" || args[2] != "--request-file" || args[3] == "" || args[4] != "--target-image-id" || !validSourceTargetImageID(args[5]) {
		return errSourceEnrollmentInput
	}
	result, err := deploy.ActivateComposeSource(ctx, args[3], args[5])
	if err != nil {
		return err
	}
	if json.NewEncoder(os.Stdout).Encode(result) != nil {
		return errSourceEnrollmentOutput
	}
	return nil
}

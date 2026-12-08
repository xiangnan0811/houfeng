//go:build !linux

package deploy

import (
	"context"
	"errors"
)

// RestoreForwardSelection identifies the fixed private forward restore edge.
type RestoreForwardSelection struct {
	Version               int    `json:"version"`
	OperationID           string `json:"operation_id"`
	ManifestSHA256        string `json:"manifest_sha256"`
	DeploymentID          string `json:"deployment_id"`
	Platform              string `json:"platform"`
	SourceImageID         string `json:"source_image_id"`
	TargetImageID         string `json:"target_image_id"`
	SourceCenterSHA256    string `json:"source_center_sha256"`
	SourceProcessorSHA256 string `json:"source_processor_sha256"`
}

func ValidateRestoreForwardContracts([]byte, []byte) error {
	return errors.New("forward Compose restore requires Linux")
}

func AdvanceRestoredComposeLocalNamespace(context.Context) error {
	return errors.New("forward Compose restore requires Linux")
}

//go:build linux

package deploy

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
)

type sourceBackupOriginalContainer struct {
	Anchor fenceContainer `json:"anchor"`
	State  string         `json:"state"`
}

type sourceBackupIntent struct {
	Version           int                             `json:"version"`
	Request           SourceBackupRequest             `json:"request"`
	Evidence          SourceActivationEvidence        `json:"evidence"`
	Recipe            ordinaryComposeRecipe           `json:"recipe"`
	EnvironmentSHA256 string                          `json:"environment_sha256"`
	LaunchOpened      bool                            `json:"launch_opened"`
	Containers        []sourceBackupOriginalContainer `json:"containers"`
}

type sourceBackupFenceRecord struct {
	Version             int                 `json:"version"`
	IntentSHA256        string              `json:"intent_sha256"`
	Fence               ComposeOfflineFence `json:"fence"`
	StoppedWriterDigest [32]byte            `json:"stopped_writer_digest"`
	Reason              string              `json:"reason,omitempty"`
}

func sourceBackupCaptureIntent(ctx context.Context, request SourceBackupRequest, evidence SourceActivationEvidence, project []fenceObservation, opened bool) (sourceBackupIntent, error) {
	var intent sourceBackupIntent
	center, processor, admin, err := measureSourceLaunchImage(ctx, evidence.ImageID, evidence.TargetSHA256, true)
	if err != nil || hex.EncodeToString(center[:]) != evidence.CenterSHA256 || hex.EncodeToString(processor[:]) != evidence.ProcessorSHA256 || hex.EncodeToString(admin[:]) != evidence.AdminSHA256 {
		return intent, errComposeOfflineFence
	}
	base, host, network, _, err := sourceActivationImageRecipe(ctx, evidence)
	if err != nil {
		return intent, errComposeOfflineFence
	}
	recipe, err := ordinaryCaptureComposeRecipe(request.Fence.WorkingDirectory)
	if err != nil || !sourceActivationPrivateEnvironment(request.Fence.WorkingDirectory, recipe) || recipe.Compose.SHA256 != base || (recipe.ProxyName == "compose.proxy-host.yaml" && recipe.Proxy.SHA256 != host) || (recipe.ProxyName == "compose.proxy-network.yaml" && recipe.Proxy.SHA256 != network) {
		return intent, errComposeOfflineFence
	}
	intent = sourceBackupIntent{Version: 1, Request: request, Evidence: evidence, Recipe: recipe, EnvironmentSHA256: recipe.Environment.SHA256, LaunchOpened: opened}
	intent.Recipe.Environment.SHA256 = ""
	for _, item := range project {
		if item.state != "running" && item.state != "created" && item.state != "exited" {
			return sourceBackupIntent{}, errComposeOfflineFence
		}
		intent.Containers = append(intent.Containers, sourceBackupOriginalContainer{Anchor: item.anchor, State: item.state})
	}
	return intent, nil
}

func sourceBackupReadIntent(j *sourceBackupJournal, request SourceBackupRequest, evidence SourceActivationEvidence) (sourceBackupIntent, []byte, bool, error) {
	var intent sourceBackupIntent
	body, exists, err := j.read("intent.json")
	if err != nil || !exists {
		return intent, body, exists, err
	}
	if fenceDecode(body, &intent) != nil || intent.Version != 1 || intent.Request != request || !fenceID.MatchString(intent.EnvironmentSHA256) || len(intent.Containers) == 0 {
		return sourceBackupIntent{}, nil, false, errComposeOfflineFence
	}
	a, e1 := json.Marshal(intent.Evidence)
	b, e2 := json.Marshal(evidence)
	if e1 != nil || e2 != nil || !bytes.Equal(a, b) {
		return sourceBackupIntent{}, nil, false, errComposeOfflineFence
	}
	return intent, body, true, nil
}

func sourceBackupRecipeMatches(intent sourceBackupIntent) bool {
	recipe, err := ordinaryCaptureComposeRecipe(intent.Request.Fence.WorkingDirectory)
	if err != nil || !sourceActivationPrivateEnvironment(intent.Request.Fence.WorkingDirectory, recipe) || recipe.Environment.SHA256 != intent.EnvironmentSHA256 {
		return false
	}
	recipe.Environment.SHA256 = ""
	return recipe == intent.Recipe
}

// Match every original anchor, including network aliases and restart policy;
// a retry must not silently adopt a changed pre-fence topology.
func sourceBackupIntentJournalMatches(intent sourceBackupIntent, journal fenceJournal) bool {
	if journal.Version != 1 || journal.Request != intent.Request.Fence || journal.GuardIdentity == nil || *journal.GuardIdentity != intent.Evidence.GuardIdentity || len(journal.Containers) != len(intent.Containers) {
		return false
	}
	for i := range journal.Containers {
		actual, e1 := json.Marshal(journal.Containers[i])
		expected, e2 := json.Marshal(intent.Containers[i].Anchor)
		if e1 != nil || e2 != nil || !bytes.Equal(actual, expected) {
			return false
		}
	}
	return true
}

func sourceBackupReadFenceRecord(j *sourceBackupJournal, name, intentDigest string) (sourceBackupFenceRecord, bool, error) {
	var record sourceBackupFenceRecord
	body, exists, err := j.read(name)
	if err != nil || !exists {
		return record, exists, err
	}
	if fenceDecode(body, &record) != nil || record.Version != 1 || record.IntentSHA256 != intentDigest || record.StoppedWriterDigest == ([32]byte{}) || (name == "refused.json" && record.Reason != "unsupported_recovery_obligation") || (name != "refused.json" && record.Reason != "") {
		return sourceBackupFenceRecord{}, false, errComposeOfflineFence
	}
	return record, true, nil
}

func sourceBackupPublishFenceRecord(j *sourceBackupJournal, name string, record sourceBackupFenceRecord) error {
	body, err := json.Marshal(record)
	if err != nil {
		return errComposeOfflineFence
	}
	return j.publish(name, body)
}

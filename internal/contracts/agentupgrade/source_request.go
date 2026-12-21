package agentupgrade

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

const SourcePath = "/api/agent/upgrade-source"

// SourceRequest reuses the registered host's signing identity. It is sent
// directly to the trusted Center and carries no enrollment or sync credential.
type SourceRequest struct {
	Binding LocalAuthority   `json:"binding"`
	Proof   SignedHostReport `json:"proof"`
}

// SourceResponse explicitly selects local configuration with a null source.
type SourceResponse struct {
	Source *ReleaseSource `json:"source"`
}

func SourceChallenge(binding LocalAuthority, attemptID string) string {
	data, _ := json.Marshal([4]string{binding.InstanceID, binding.SessionID, binding.ProducerID, attemptID})
	sum := sha256.Sum256(data)
	return "houfeng-release-source-v1:" + hex.EncodeToString(sum[:])
}

// Package agentupgrade defines the signed control messages for managed Agent upgrades.
package agentupgrade

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strconv"
)

const (
	ReportHeader    = "X-Houfeng-Agent-Upgrade"
	SocketPath      = "/run/houfeng-agent-updater/control.sock"
	MaxReportHeader = 8192
	MaxHostMessage  = 64 << 10
	UpdaterRevision = 1
	SyncRevision    = 2
	QueueFormat     = 2
	// Compatibility only stays constant across releases whose persisted facts,
	// queue and sync protocol can be read and written in both directions.
	Compatibility = 1
)

type Offer struct {
	AttemptID     string  `json:"attempt_id"`
	Release       Release `json:"release"`
	SourceVersion string  `json:"source_version"`
	SourceDigest  string  `json:"source_digest"`
	TargetDigest  string  `json:"target_digest"`
	Rollback      bool    `json:"rollback,omitempty"`
}

type Permit struct {
	Offer      Offer  `json:"offer"`
	InstanceID string `json:"instance_id"`
	SessionID  string `json:"session_id"`
	ProducerID string `json:"producer_id"`
	HostKey    string `json:"host_key"`
	ExpiresAt  int64  `json:"expires_at"`
	// ReconcileOnly retires an unused attempt or reads its durable outcome.
	// It conveys no permission to replace or start a binary.
	ReconcileOnly bool `json:"reconcile_only,omitempty"`
}

// LocalAuthority identifies the durable Agent installation without exposing its token.
type LocalAuthority struct {
	InstanceID string `json:"instance_id"`
	SessionID  string `json:"session_id"`
	ProducerID string `json:"producer_id"`
}

type SignedPermit struct {
	Body      Permit `json:"body"`
	Signature string `json:"signature"`
}

type HostRequest struct {
	Challenge string        `json:"challenge"`
	Offer     *Offer        `json:"offer,omitempty"`
	Permit    *SignedPermit `json:"permit,omitempty"`
}

type HostReport struct {
	Challenge       string `json:"challenge"`
	PublicKey       string `json:"public_key"`
	Arch            string `json:"arch"`
	Version         string `json:"version"`
	Digest          string `json:"digest"`
	PreviousVersion string `json:"previous_version,omitempty"`
	PreviousDigest  string `json:"previous_digest,omitempty"`
	AttemptID       string `json:"attempt_id,omitempty"`
	State           string `json:"state"`
	Reason          string `json:"reason,omitempty"`
	UpdaterRevision int    `json:"updater_revision"`
}

type SignedHostReport struct {
	Body      HostReport `json:"body"`
	Signature string     `json:"signature"`
}

type SyncDirective struct {
	Offer  *Offer        `json:"offer,omitempty"`
	Permit *SignedPermit `json:"permit,omitempty"`
}

func LiveChallenge(session, producer string, sequence int64) string {
	return session + ":" + producer + ":" + strconv.FormatInt(sequence, 10)
}

func SignPermit(key ed25519.PrivateKey, body Permit) SignedPermit {
	return SignedPermit{Body: body, Signature: sign(key, "houfeng/agent-upgrade/permit/v1\n", body)}
}

func VerifyPermit(key ed25519.PublicKey, permit SignedPermit) bool {
	return verify(key, "houfeng/agent-upgrade/permit/v1\n", permit.Body, permit.Signature)
}

func SignHostReport(key ed25519.PrivateKey, body HostReport) SignedHostReport {
	return SignedHostReport{Body: body, Signature: sign(key, "houfeng/agent-upgrade/host-report/v1\n", body)}
}

func VerifyHostReport(key ed25519.PublicKey, report SignedHostReport) bool {
	return verify(key, "houfeng/agent-upgrade/host-report/v1\n", report.Body, report.Signature)
}

func sign(key ed25519.PrivateKey, domain string, body any) string {
	message, err := json.Marshal(body)
	if err != nil || len(key) != ed25519.PrivateKeySize {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(ed25519.Sign(key, append([]byte(domain), message...)))
}

func verify(key ed25519.PublicKey, domain string, body any, encoded string) bool {
	signature, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize {
		return false
	}
	message, err := json.Marshal(body)
	return err == nil && ed25519.Verify(key, append([]byte(domain), message...), signature)
}

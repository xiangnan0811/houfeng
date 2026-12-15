//go:build linux

package recordbackup

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const composeSourceBundleFormat = "houfeng-compose-source-bundle/v1"

// ComposeSourceDomain identifies the declared PostgreSQL domain at capture.
// Its facts must be checked against the actual source and witness separately.
type ComposeSourceDomain struct {
	ID               string `json:"id"`
	SystemIdentifier string `json:"system_identifier"`
	DatabaseOID      uint32 `json:"database_oid"`
	DatabaseName     string `json:"database_name"`
	Epoch            int64  `json:"epoch"`
}

// ComposeSourceBundleMetadata carries declared source facts, not authority or a receipt.
type ComposeSourceBundleMetadata struct {
	CaptureID                string              `json:"capture_id"`
	Purpose                  string              `json:"purpose"`
	PredecessorGeneration    int64               `json:"predecessor_generation"`
	Application              ComposeSourceDomain `json:"application"`
	Witness                  ComposeSourceDomain `json:"witness"`
	StoppedWriterProofSHA256 string              `json:"stopped_writer_proof_sha256"`
	RecoveryInventorySHA256  string              `json:"recovery_inventory_sha256"`
}

// ComposeSourceBundleSummary binds the canonical manifest and complete encrypted
// stream. A trusted external anchor must bind both digests for later use.
type ComposeSourceBundleSummary struct {
	Bundle           ComposeBundleSummary
	Source           ComposeSourceBundleMetadata
	CiphertextSHA256 string
}

var (
	composeSourceUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	composeSourceHash = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func composeSourceDomainValid(d ComposeSourceDomain) bool {
	if !strings.HasPrefix(d.ID, "rd-") || !composeSourceHash.MatchString(strings.TrimPrefix(d.ID, "rd-")) || d.DatabaseOID == 0 || d.Epoch <= 0 || d.DatabaseName == "" || len(d.DatabaseName) > 63 || !utf8.ValidString(d.DatabaseName) || strings.ContainsRune(d.DatabaseName, 0) {
		return false
	}
	n, err := strconv.ParseUint(d.SystemIdentifier, 10, 64)
	return err == nil && n != 0 && strconv.FormatUint(n, 10) == d.SystemIdentifier
}

func composeSourceBundleValid(id ComposeBundleIdentity, s ComposeSourceBundleMetadata) bool {
	return composeSourceUUID.MatchString(s.CaptureID) && s.CaptureID != "00000000-0000-0000-0000-000000000000" &&
		(s.Purpose == "backup" || s.Purpose == "final_transfer") && s.PredecessorGeneration > 0 &&
		composeSourceDomainValid(s.Application) && composeSourceDomainValid(s.Witness) &&
		s.Application.ID != s.Witness.ID && s.Application.SystemIdentifier != s.Witness.SystemIdentifier &&
		strings.HasPrefix(id.DeploymentID, "dp-") && composeSourceHash.MatchString(strings.TrimPrefix(id.DeploymentID, "dp-")) &&
		strings.HasPrefix(id.Build, "sha256:") && composeSourceHash.MatchString(strings.TrimPrefix(id.Build, "sha256:")) &&
		strings.HasPrefix(id.DatabaseImage, "sha256:") && composeSourceHash.MatchString(strings.TrimPrefix(id.DatabaseImage, "sha256:")) &&
		(id.Platform == "linux/amd64" || id.Platform == "linux/arm64") &&
		composeSourceHash.MatchString(s.StoppedWriterProofSHA256) && composeSourceHash.MatchString(s.RecoveryInventorySHA256)
}

func composeSourceSummary(r composeBundleResult) ComposeSourceBundleSummary {
	if r.source == nil {
		return ComposeSourceBundleSummary{}
	}
	return ComposeSourceBundleSummary{Bundle: r.summary, Source: *r.source, CiphertextSHA256: r.ciphertextSHA256}
}

// SealComposeSourceBundle seals a private tree with declared source metadata.
func SealComposeSourceBundle(ctx context.Context, stageRoot, outputPath, recipient string, identity ComposeBundleIdentity, source ComposeSourceBundleMetadata, omittedActiveSessions ...string) (ComposeSourceBundleSummary, error) {
	r, err := sealComposeBundle(ctx, stageRoot, outputPath, recipient, identity, &source, nil, omittedActiveSessions)
	return composeSourceSummary(r), err
}

// SealComposeSourceBundleForCapture records the synced pending file and its
// digests before publishing. The caller must durably bind them to the capture
// request in beforePublish so the same ciphertext can be published on replay.
func SealComposeSourceBundleForCapture(ctx context.Context, stageRoot, outputPath, recipient string, identity ComposeBundleIdentity, source ComposeSourceBundleMetadata, beforePublish func(ComposeSourceBundleSummary, string) error, omittedActiveSessions ...string) (ComposeSourceBundleSummary, error) {
	if beforePublish == nil {
		return ComposeSourceBundleSummary{}, errComposeBundle
	}
	r, err := sealComposeBundle(ctx, stageRoot, outputPath, recipient, identity, &source, beforePublish, omittedActiveSessions)
	return composeSourceSummary(r), err
}

// OpenComposeSourceBundle authenticates a source envelope and optionally extracts
// into an empty private stage. Failure can leave an incomplete stage.
func OpenComposeSourceBundle(ctx context.Context, archivePath, stageRoot, identityPath string) (ComposeSourceBundleSummary, error) {
	r, err := openComposeBundle(ctx, archivePath, stageRoot, identityPath, composeOpenSource)
	return composeSourceSummary(r), err
}

// VerifyComposeBundle authenticates either format without extracting. Source is
// nil for ordinary v1; a source result consists solely of untrusted declarations.
func VerifyComposeBundle(ctx context.Context, archivePath, identityPath string) (ComposeBundleSummary, *ComposeSourceBundleSummary, error) {
	r, err := openComposeBundle(ctx, archivePath, "", identityPath, composeOpenEither)
	if err != nil || r.source == nil {
		return r.summary, nil, err
	}
	source := composeSourceSummary(r)
	return r.summary, &source, nil
}

package agentupgrade

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"golang.org/x/crypto/blake2b"
)

const (
	ManifestName       = "sha256sums.txt"
	SignatureName      = "sha256sums.txt.minisig"
	MetadataName       = "agent-upgrade.json"
	MaxAssetSize       = 128 << 20
	maxReleaseMetadata = 64 << 10
	ReleasePublicKey   = "RWS4uZTCLx9cUtaBrFBtbPxBmqIcEPiKAcQcAD4M63rnLndpdC/KvYNz"
)

var (
	stableRelease = regexp.MustCompile(`^v(0|[1-9][0-9]{0,9})\.(0|[1-9][0-9]{0,9})\.(0|[1-9][0-9]{0,9})$`)
	releaseRepo   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}/[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)
	assetName     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,199}$`)
)

type Asset struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type Release struct {
	Version        string           `json:"version"`
	Revision       int              `json:"revision"`
	QueueFormat    int              `json:"queue_format"`
	Compatibility  int              `json:"compatibility"`
	MinUpdater     int              `json:"min_updater"`
	Assets         map[string]Asset `json:"assets"`
	ManifestSHA256 string           `json:"manifest_sha256,omitempty"`
}

func ValidVersion(version string) bool { return stableRelease.MatchString(version) }

// LegacyVersion identifies releases supported for installer retrofit.
func LegacyVersion(version string) bool {
	switch version {
	case "v1.27.4", "v1.27.5", "v1.28.0", "v1.28.1", "v1.28.2", "v1.28.3", "v1.29.0", "v1.29.1":
		return true
	default:
		return false
	}
}

// SupportedAsset reports whether the release distribution serves this asset.
func SupportedAsset(version, name string) bool {
	legacy := LegacyVersion(version)
	if !legacy && (!ValidVersion(version) || CompareVersions(version, "v1.30.0") < 0) {
		return false
	}
	if name == ManifestName || name == SignatureName {
		return true
	}
	for _, arch := range [...]string{"amd64", "arm64"} {
		if name == AgentAsset(version, arch) || !legacy && name == "houfeng-agent-updater_"+version+"_linux_"+arch {
			return true
		}
	}
	return !legacy && name == MetadataName
}

// CompareVersions orders validated stable release tags numerically.
func CompareVersions(a, b string) int {
	a = strings.TrimPrefix(a, "v")
	b = strings.TrimPrefix(b, "v")
	for range 3 {
		var left, right string
		left, a, _ = strings.Cut(a, ".")
		right, b, _ = strings.Cut(b, ".")
		// Validated components have no leading zero, so the number of
		// digits orders unequal lengths without conversion or overflow.
		if len(left) != len(right) {
			return cmp.Compare(len(left), len(right))
		}
		if order := strings.Compare(left, right); order != 0 {
			return order
		}
	}
	return 0
}

func ValidDigest(digest string) bool {
	if len(digest) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil && strings.ToLower(digest) == digest
}

func AgentAsset(version, arch string) string { return "houfeng-agent_" + version + "_linux_" + arch }

func AssetURL(repo, version, asset string) (string, error) {
	if !releaseRepo.MatchString(repo) || !ValidVersion(version) || !assetName.MatchString(asset) {
		return "", errors.New("invalid release repository, version or asset")
	}
	return "https://github.com/" + repo + "/releases/download/" + version + "/" + asset, nil
}

func (r Release) Validate() error {
	if !ValidVersion(r.Version) || r.Revision <= 0 || r.QueueFormat <= 0 || r.Compatibility <= 0 || r.MinUpdater <= 0 || len(r.Assets) != 2 {
		return errors.New("invalid release compatibility metadata")
	}
	for _, arch := range []string{"amd64", "arm64"} {
		asset := r.Assets[arch]
		if !ValidDigest(asset.SHA256) || asset.Size <= 0 || asset.Size > MaxAssetSize {
			return fmt.Errorf("invalid Linux %s release asset", arch)
		}
	}
	if r.ManifestSHA256 != "" && !ValidDigest(r.ManifestSHA256) {
		return errors.New("invalid release manifest digest")
	}
	return nil
}

func VerifyRelease(manifest, signature, metadata []byte) (Release, error) {
	return verifyRelease(ReleasePublicKey, manifest, signature, metadata)
}

// VerifyManifest authenticates a checksum manifest and requires both Linux
// Agent assets to belong to the requested stable version.
func VerifyManifest(version string, manifest, signature []byte) (map[string]string, error) {
	return verifyManifest(ReleasePublicKey, version, manifest, signature)
}

func verifyManifest(key, version string, manifest, signature []byte) (map[string]string, error) {
	if !ValidVersion(version) {
		return nil, errors.New("invalid release version")
	}
	checksums, err := signedChecksums(key, manifest, signature)
	if err != nil {
		return nil, err
	}
	for _, arch := range [...]string{"amd64", "arm64"} {
		if checksums[AgentAsset(version, arch)] == "" {
			return nil, fmt.Errorf("missing signed Linux %s release asset", arch)
		}
	}
	return checksums, nil
}

func signedChecksums(key string, manifest, signature []byte) (map[string]string, error) {
	if !verifyMinisign(key, manifest, signature) {
		return nil, errors.New("release manifest signature invalid")
	}
	checksums := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSuffix(string(manifest), "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || !ValidDigest(fields[0]) || !assetName.MatchString(fields[1]) || checksums[fields[1]] != "" {
			return nil, errors.New("invalid release checksum manifest")
		}
		checksums[fields[1]] = fields[0]
	}
	return checksums, nil
}

func verifyRelease(key string, manifest, signature, metadata []byte) (Release, error) {
	checksums, err := signedChecksums(key, manifest, signature)
	if err != nil {
		return Release{}, err
	}
	digest := sha256.Sum256(metadata)
	if checksums[MetadataName] != hex.EncodeToString(digest[:]) {
		return Release{}, errors.New("release metadata checksum mismatch")
	}
	var release Release
	decoder := json.NewDecoder(bytes.NewReader(metadata))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&release); err != nil {
		return Release{}, fmt.Errorf("decode release metadata: %w", err)
	}
	if decoder.Decode(new(json.RawMessage)) != io.EOF || release.ManifestSHA256 != "" {
		return Release{}, errors.New("invalid release metadata envelope")
	}
	if err := release.Validate(); err != nil {
		return Release{}, err
	}
	for arch, asset := range release.Assets {
		if checksums[AgentAsset(release.Version, arch)] != asset.SHA256 {
			return Release{}, fmt.Errorf("signed release asset mismatch for %s", arch)
		}
	}
	manifestDigest := sha256.Sum256(manifest)
	release.ManifestSHA256 = hex.EncodeToString(manifestDigest[:])
	return release, nil
}

// verifyMinisign verifies the prehashed format used by the release workflow.
// The primary Ed25519 signature covers a BLAKE2b-512 digest. The second covers
// that raw signature and the trusted comment, excluding its line prefix.
func verifyMinisign(key string, message, signature []byte) bool {
	const trustedPrefix = "trusted comment: "
	lines := strings.Split(strings.TrimSuffix(string(signature), "\n"), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], "untrusted comment: ") || !strings.HasPrefix(lines[2], trustedPrefix) {
		return false
	}
	encoding := base64.StdEncoding.Strict()
	public, pErr := encoding.DecodeString(key)
	primary, sErr := encoding.DecodeString(lines[1])
	global, gErr := encoding.DecodeString(lines[3])
	const packetHeader = 10 // two algorithm bytes and eight key-ID bytes
	if pErr != nil || sErr != nil || gErr != nil || len(public) != packetHeader+ed25519.PublicKeySize || len(primary) != packetHeader+ed25519.SignatureSize || len(global) != ed25519.SignatureSize {
		return false
	}
	if string(public[:2]) != "Ed" || string(primary[:2]) != "ED" || !bytes.Equal(public[2:packetHeader], primary[2:packetHeader]) {
		return false
	}
	hash := blake2b.Sum512(message)
	primary = primary[packetHeader:]
	pub := ed25519.PublicKey(public[packetHeader:])
	return ed25519.Verify(pub, hash[:], primary) && ed25519.Verify(pub, append(primary, lines[2][len(trustedPrefix):]...), global)
}

func downloadMetadata(client *http.Client, req *http.Request) ([]byte, error) {
	for range 2 {
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		response, err := client.Do(req)
		if err != nil {
			continue
		}
		if response.StatusCode != http.StatusOK {
			response.Body.Close()
			if response.StatusCode >= 500 || response.StatusCode == http.StatusTooManyRequests {
				continue
			}
			return nil, fmt.Errorf("HTTP %d", response.StatusCode)
		}
		file, err := io.ReadAll(io.LimitReader(response.Body, maxReleaseMetadata+1))
		response.Body.Close()
		if len(file) > maxReleaseMetadata {
			return nil, errors.New("release file exceeds size limit")
		}
		if err == nil {
			return file, nil
		}
	}
	return nil, errors.New("release source unavailable")
}

func DownloadReleaseFrom(ctx context.Context, client *http.Client, repo, version, center string, source ReleaseSource) (Release, error) {
	var files [3][]byte
	for i, name := range [...]string{ManifestName, SignatureName, MetadataName} {
		url, err := source.AssetURL(center, repo, version, name)
		if err != nil {
			return Release{}, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return Release{}, err
		}
		files[i], err = downloadMetadata(client, req)
		if err != nil {
			return Release{}, fmt.Errorf("download %s: %w", name, err)
		}
	}
	release, err := VerifyRelease(files[0], files[1], files[2])
	if err != nil {
		return Release{}, err
	}
	if release.Version != version {
		return Release{}, errors.New("signed release does not match requested version")
	}
	return release, nil
}

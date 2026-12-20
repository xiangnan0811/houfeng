package agentupgrade

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/blake2b"
)

func TestVerifyRelease(t *testing.T) {
	amd := Asset{SHA256: strings.Repeat("ab", 32), Size: 1024}
	arm := Asset{SHA256: strings.Repeat("bc", 32), Size: 2048}
	release := Release{Version: "v1.30.0", Revision: 2, QueueFormat: 2, Compatibility: 1, MinUpdater: 1, Assets: map[string]Asset{"amd64": amd, "arm64": arm}}
	metadata, err := json.Marshal(release)
	if err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Appendf(nil, "%x  %s\n%s  %s\n%s  %s\n", sha256.Sum256(metadata), MetadataName,
		amd.SHA256, AgentAsset(release.Version, "amd64"), arm.SHA256, AgentAsset(release.Version, "arm64"))
	mutatedManifest := bytes.Replace(manifest, []byte(amd.SHA256), []byte(arm.SHA256), 1)
	duplicateManifest := bytes.Join([][]byte{manifest, manifest}, nil)
	key, signature := signedManifest(t)
	for _, test := range []struct {
		name                          string
		manifest, signature, metadata []byte
		wantError                     string
	}{
		{"official format", manifest, signature(manifest), metadata, ""},
		{"tampered checksums", mutatedManifest, signature(manifest), metadata, "signature invalid"},
		{"tampered signature", manifest, bytes.Replace(signature(manifest), []byte("test release"), []byte("changed"), 1), metadata, "signature invalid"},
		{"tampered metadata", manifest, signature(manifest), append(bytes.Clone(metadata), ' '), "metadata checksum mismatch"},
		{"signed metadata disagrees with asset entry", mutatedManifest, signature(mutatedManifest), metadata, "asset mismatch"},
		{"conflicting repeated entry", duplicateManifest, signature(duplicateManifest), metadata, "invalid release checksum manifest"},
	} {
		t.Run(test.name, func(t *testing.T) {
			verified, err := verifyRelease(key, test.manifest, test.signature, test.metadata)
			if test.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantError) {
					t.Fatalf("got %v, want %s", err, test.wantError)
				}
				return
			}
			if err != nil || verified.Version != release.Version || verified.Assets["arm64"] != arm || verified.ManifestSHA256 != fmt.Sprintf("%x", sha256.Sum256(manifest)) {
				t.Fatalf("verified metadata %#v, error %v", verified, err)
			}
			checksums, err := verifyManifest(key, release.Version, test.manifest, test.signature)
			if err != nil || checksums[AgentAsset(release.Version, "amd64")] != verified.Assets["amd64"].SHA256 || checksums[AgentAsset(release.Version, "arm64")] != verified.Assets["arm64"].SHA256 {
				t.Fatalf("manifest and verified release disagree: %#v, %v", checksums, err)
			}
		})
	}
}

func TestOfficialMinisignManifest(t *testing.T) {
	// Public release v1.29.1 predates upgrade metadata but already uses the
	// same pinned public key and prehashed detached signature format.
	manifest := []byte(`4393b5e0db7647b12598dcef794cc5542f42a4e063878008f8086316e6811e1d  houfeng-agent_v1.29.1_linux_amd64
cba450a5fe8053f17848853139e0e01b4cbbfa69b06de75fd8d3d7ab67f40420  houfeng-agent_v1.29.1_linux_arm64
76f812e86eef841da0983f1eebc27cb33d5cb4483612f64b05c549a18f3d0cfb  houfeng-agent_v1.29.1_source.tar.gz
867d8b1b31723b888a800bded87d67121d3a6ef435a890c0b2b9e7035bec72eb  houfeng-agent_v1.29.1_licenses.txt
`)
	signature := []byte(`untrusted comment: signature from minisign secret key
RUS4uZTCLx9cUl2y7X0QIPZ/BKpRD//eWVAKz3rFaWn/p1IhmeyzQdgQjaIpum2oefrVoU21e/8cW2HyGU+QDpTV4T6v2bnaQgA=
trusted comment: houfeng v1.29.1 checksum manifest
BIXDCmZ/hNqA4d7rA2L3+7o2IvrcklUGMXNvnsfjId3eIfrGIudbMnJaU1K+QOzpm5IKxnUVCNA4BPop0liRBQ==
`)
	checksums, err := VerifyManifest("v1.29.1", manifest, signature)
	if err != nil || checksums[AgentAsset("v1.29.1", "amd64")] != "4393b5e0db7647b12598dcef794cc5542f42a4e063878008f8086316e6811e1d" || checksums[AgentAsset("v1.29.1", "arm64")] != "cba450a5fe8053f17848853139e0e01b4cbbfa69b06de75fd8d3d7ab67f40420" {
		t.Fatalf("official manifest: %#v, %v", checksums, err)
	}
	if _, err := VerifyManifest("v1.29.0", manifest, signature); err == nil {
		t.Fatal("accepted a manifest for a different version")
	}
	if _, err := VerifyManifest("v1.29.1", append(bytes.Clone(manifest), ' '), signature); err == nil {
		t.Fatal("accepted a modified official manifest")
	}
	if _, err := VerifyRelease(manifest, signature, nil); err == nil {
		t.Fatal("a historical signed release without compatibility metadata was accepted for online upgrade")
	}
}

func TestVerifyManifestValidation(t *testing.T) {
	key, sign := signedManifest(t)
	const version = "v1.30.0"
	digest := strings.Repeat("ab", 32)
	amd := digest + "  " + AgentAsset(version, "amd64") + "\n"
	arm := digest + "  " + AgentAsset(version, "arm64") + "\n"
	for _, tc := range []struct {
		name, version, manifest string
	}{
		{"invalid version", "v1.30.0-rc1", amd + arm},
		{"wrong version", "v1.30.1", amd + arm},
		{"missing amd64", version, arm},
		{"missing arm64", version, amd},
		{"empty", version, ""},
		{"duplicate", version, amd + arm + amd},
		{"uppercase digest", version, strings.ToUpper(digest) + "  " + AgentAsset(version, "amd64") + "\n" + arm},
		{"bad digest", version, "not-a-digest  " + AgentAsset(version, "amd64") + "\n" + arm},
		{"invalid name", version, amd + arm + digest + "  ../file\n"},
		{"extra field", version, amd + arm + digest + "  file extra\n"},
		{"blank line", version, amd + "\n" + arm},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := []byte(tc.manifest)
			if _, err := verifyManifest(key, tc.version, manifest, sign(manifest)); err == nil {
				t.Fatal("accepted invalid manifest")
			}
		})
	}
	manifest := []byte(amd + arm)
	if _, err := VerifyManifest(version, manifest, sign(manifest)); err == nil {
		t.Fatal("accepted a signature from an unpinned key")
	}
}

func TestSupportedReleaseAssets(t *testing.T) {
	legacyVersions := []string{"v1.27.4", "v1.27.5", "v1.28.0", "v1.28.1", "v1.28.2", "v1.28.3", "v1.29.0", "v1.29.1"}
	for index, version := range append(legacyVersions, "v1.30.0", "v1.100.0", "v2.0.0") {
		t.Run(version, func(t *testing.T) {
			legacy := index < len(legacyVersions)
			if LegacyVersion(version) != legacy {
				t.Fatalf("unexpected legacy classification for %s", version)
			}
			for _, name := range []string{ManifestName, SignatureName, AgentAsset(version, "amd64"), AgentAsset(version, "arm64")} {
				if !SupportedAsset(version, name) {
					t.Errorf("expected asset %q", name)
				}
			}
			for _, name := range []string{MetadataName, "houfeng-agent-updater_" + version + "_linux_amd64", "houfeng-agent-updater_" + version + "_linux_arm64"} {
				if SupportedAsset(version, name) == legacy {
					t.Errorf("unexpected support for %q", name)
				}
			}
			for _, name := range []string{"", "../" + ManifestName, AgentAsset(version, "386"), AgentAsset("v1.30.1", "amd64"), "houfeng-agent_" + version + "_source.tar.gz", "houfeng-agent-updater_" + version + "_linux_386"} {
				if SupportedAsset(version, name) {
					t.Errorf("unexpected asset %q", name)
				}
			}
		})
	}
	for _, version := range []string{"", "1.30.0", "v1.030.0", "v1.30.0-rc1", "v1.30.0+build", "v1.27.3", "v1.29.2", "v1.99999999999.0"} {
		if LegacyVersion(version) || SupportedAsset(version, ManifestName) || SupportedAsset(version, AgentAsset(version, "amd64")) {
			t.Errorf("unexpected supported version %q", version)
		}
	}
}

func signedManifest(t *testing.T) (string, func([]byte) []byte) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(append([]byte("Ed12345678"), public...))
	return key, func(message []byte) []byte {
		hash := blake2b.Sum512(message)
		sig := ed25519.Sign(private, hash[:])
		const comment = "test release"
		global := ed25519.Sign(private, append(bytes.Clone(sig), comment...))
		return fmt.Appendf(nil, "untrusted comment: signature\n%s\ntrusted comment: %s\n%s\n",
			base64.StdEncoding.EncodeToString(append([]byte("ED12345678"), sig...)), comment, base64.StdEncoding.EncodeToString(global))
	}
}

func TestAssetURLRejectsUntrustedLocation(t *testing.T) {
	for _, path := range []string{"https://example.test/owner", "owner/../project", "owner/%2Fproject", "owner/project?other"} {
		if url, err := AssetURL(path, "v1.30.0", MetadataName); err == nil {
			t.Fatalf("untrusted repo accepted as %q", url)
		}
	}
}

func TestHostReportBindsLiveSequenceAndState(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	actual := HostReport{Challenge: LiveChallenge("session", "producer", 42), AttemptID: "attempt", State: "committed"}
	report := SignHostReport(private, actual)
	if !VerifyHostReport(public, report) {
		t.Fatal("rejected authentic report")
	}
	report.Body.Challenge = LiveChallenge("session", "producer", 43)
	if VerifyHostReport(public, report) {
		t.Fatal("accepted authenticated report with changed live sequence")
	}
	permit := SignPermit(private, Permit{Offer: Offer{AttemptID: "attempt"}, HostKey: "host", ExpiresAt: 42})
	if !VerifyPermit(public, permit) {
		t.Fatal("rejected authentic permit")
	}
	permit.Body.ExpiresAt++
	if VerifyPermit(public, permit) {
		t.Fatal("accepted changed permit expiry")
	}
}

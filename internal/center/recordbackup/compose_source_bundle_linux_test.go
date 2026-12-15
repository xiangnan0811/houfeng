//go:build linux

package recordbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"filippo.io/age"
	"golang.org/x/sys/unix"
)

func sourceBundleFixture() (ComposeBundleIdentity, ComposeSourceBundleMetadata) {
	identity := ComposeBundleIdentity{Build: "sha256:" + strings.Repeat("a", 64), DatabaseImage: "sha256:" + strings.Repeat("b", 64), Platform: "linux/amd64", DeploymentID: "dp-" + strings.Repeat("c", 64)}
	source := ComposeSourceBundleMetadata{CaptureID: "12345678-1234-1234-1234-123456789abc", Purpose: "backup", PredecessorGeneration: 3,
		Application:              ComposeSourceDomain{ID: "rd-" + strings.Repeat("d", 64), SystemIdentifier: "123", DatabaseOID: 1, DatabaseName: "houfeng", Epoch: 1},
		Witness:                  ComposeSourceDomain{ID: "rd-" + strings.Repeat("e", 64), SystemIdentifier: "456", DatabaseOID: 2, DatabaseName: "witness", Epoch: 2},
		StoppedWriterProofSHA256: strings.Repeat("f", 64), RecoveryInventorySHA256: strings.Repeat("0", 64)}
	return identity, source
}

func TestComposeSourceBundleRoundTripAndRoutes(t *testing.T) {
	stage, archive, key, recipient, ordinaryIdentity := composeTestFixture(t)
	identity, source := sourceBundleFixture()
	sealed, err := SealComposeSourceBundle(context.Background(), stage, archive, recipient, identity, source)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(ciphertext)
	manifest := sha256.Sum256(composeTestReadManifest(t, archive, key))
	if sealed.CiphertextSHA256 != hex.EncodeToString(sum[:]) || sealed.Bundle.ManifestSHA256 != hex.EncodeToString(manifest[:]) {
		t.Fatal("digests do not bind actual streams")
	}
	verified, err := OpenComposeSourceBundle(context.Background(), archive, "", key)
	if err != nil || !reflect.DeepEqual(sealed, verified) {
		t.Fatalf("source verification: %+v %v", verified, err)
	}
	summary, identified, err := VerifyComposeBundle(context.Background(), archive, key)
	if err != nil || identified == nil || !reflect.DeepEqual(*identified, sealed) || !reflect.DeepEqual(summary, sealed.Bundle) {
		t.Fatalf("source identification: %+v %v", identified, err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	opened, err := OpenComposeSourceBundle(context.Background(), archive, target, key)
	if err != nil || !reflect.DeepEqual(opened, sealed) {
		t.Fatalf("source extraction: %v", err)
	}
	if _, err := OpenComposeBundle(context.Background(), archive, "", key); err == nil {
		t.Fatal("ordinary route accepted source")
	}
	ordinary := filepath.Join(t.TempDir(), "ordinary")
	ordinarySealed, err := SealComposeBundle(context.Background(), stage, ordinary, recipient, ordinaryIdentity)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenComposeSourceBundle(context.Background(), ordinary, "", key); err == nil {
		t.Fatal("source route accepted ordinary")
	}
	ordinaryTarget := filepath.Join(t.TempDir(), "target")
	if err := os.Mkdir(ordinaryTarget, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenComposeSourceBundle(context.Background(), ordinary, ordinaryTarget, key); err == nil {
		t.Fatal("source extraction accepted ordinary")
	}
	ordinaryVerified, sourceResult, err := VerifyComposeBundle(context.Background(), ordinary, key)
	if err != nil || sourceResult != nil || !reflect.DeepEqual(ordinaryVerified, ordinarySealed) {
		t.Fatalf("ordinary verification: %+v %v", sourceResult, err)
	}
	second := filepath.Join(t.TempDir(), "second")
	other, err := SealComposeSourceBundle(context.Background(), stage, second, recipient, identity, source)
	if err != nil || other.Bundle.ManifestSHA256 != sealed.Bundle.ManifestSHA256 || other.CiphertextSHA256 == sealed.CiphertextSHA256 {
		t.Fatalf("ciphertext binding: %+v %v", other, err)
	}
}

func TestComposeSourceBundleRejectsInvalidMetadata(t *testing.T) {
	stage, archive, _, recipient, _ := composeTestFixture(t)
	identity, source := sourceBundleFixture()
	cases := map[string]func(*ComposeBundleIdentity, *ComposeSourceBundleMetadata){
		"zero uuid": func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) {
			s.CaptureID = "00000000-0000-0000-0000-000000000000"
		},
		"uppercase uuid": func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) {
			s.CaptureID = strings.ToUpper(s.CaptureID)
		},
		"purpose":     func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) { s.Purpose = "restore" },
		"generation":  func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) { s.PredecessorGeneration = 0 },
		"domain":      func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) { s.Application.ID = "rd-bad" },
		"same domain": func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) { s.Witness.ID = s.Application.ID },
		"same system different oid": func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) {
			s.Witness.SystemIdentifier = s.Application.SystemIdentifier
		},
		"system format": func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) {
			s.Application.SystemIdentifier = "0123"
		},
		"system overflow": func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) {
			s.Application.SystemIdentifier = "18446744073709551616"
		},
		"oid":        func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) { s.Witness.DatabaseOID = 0 },
		"name":       func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) { s.Application.DatabaseName = "" },
		"epoch":      func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) { s.Application.Epoch = 0 },
		"proof":      func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) { s.StoppedWriterProofSHA256 = "bad" },
		"inventory":  func(_ *ComposeBundleIdentity, s *ComposeSourceBundleMetadata) { s.RecoveryInventorySHA256 = "" },
		"deployment": func(i *ComposeBundleIdentity, _ *ComposeSourceBundleMetadata) { i.DeploymentID = "deployment" },
		"image":      func(i *ComposeBundleIdentity, _ *ComposeSourceBundleMetadata) { i.DatabaseImage = "postgres:16" },
		"platform":   func(i *ComposeBundleIdentity, _ *ComposeSourceBundleMetadata) { i.Platform = "linux/386" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			i, s := identity, source
			change(&i, &s)
			if _, err := SealComposeSourceBundle(context.Background(), stage, archive, recipient, i, s); err == nil {
				t.Fatal("accepted invalid source metadata")
			}
		})
	}
}

// Rewrite authenticated records to exercise the reader's canonical boundary.
func sourceRewriteManifest(t *testing.T, archive, key, recipient string, rewrite func([]byte) []byte, terminator []byte) string {
	t.Helper()
	keyFile, err := os.Open(key)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := age.ParseIdentities(keyFile)
	keyFile.Close()
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	plain, err := age.Decrypt(in, ids...)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "rewritten")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := age.Encrypt(out, rec)
	if err != nil {
		t.Fatal(err)
	}
	tr, tw := tar.NewReader(plain), tar.NewWriter(enc)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == "manifest" && rewrite != nil {
			data = rewrite(data)
			h.Size = int64(len(data))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if terminator == nil {
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
	} else {
		if err := tw.Flush(); err != nil {
			t.Fatal(err)
		}
		if _, err := enc.Write(terminator); err != nil {
			t.Fatal(err)
		}
	}
	if err := enc.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestComposeSourceBundleRejectsMalformedAndTampered(t *testing.T) {
	stage, archive, key, recipient, _ := composeTestFixture(t)
	identity, source := sourceBundleFixture()
	if _, err := SealComposeSourceBundle(context.Background(), stage, archive, recipient, identity, source); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func([]byte) []byte{
		"unknown": func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"capture_id":`), []byte(`"unknown":1,"capture_id":`), 1)
		},
		"missing": func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"capture_id":"12345678-1234-1234-1234-123456789abc",`), nil, 1)
		},
		"malformed": func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"purpose":"backup"`), []byte(`"purpose":"invalid"`), 1)
		},
		"same system different oid": func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"system_identifier":"456"`), []byte(`"system_identifier":"123"`), 1)
		},
		"missing source": func(b []byte) []byte {
			p := bytes.Index(b, []byte(`,"source":`))
			if p < 0 {
				t.Fatal("source field absent")
			}
			return append(bytes.Clone(b[:p]), '}')
		},
	} {
		t.Run(name, func(t *testing.T) {
			path := sourceRewriteManifest(t, archive, key, recipient, change, nil)
			if _, err := OpenComposeSourceBundle(context.Background(), path, "", key); err == nil {
				t.Fatal("accepted malformed manifest")
			}
			if _, _, err := VerifyComposeBundle(context.Background(), path, key); err == nil {
				t.Fatal("verify accepted malformed manifest")
			}
		})
	}
	ciphertext, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"trailing": append(bytes.Clone(ciphertext), 1), "truncated": ciphertext[:len(ciphertext)-1], "tampered": append(bytes.Clone(ciphertext[:len(ciphertext)-1]), ciphertext[len(ciphertext)-1]^1)} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "bad")
			if err := os.WriteFile(path, content, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := OpenComposeSourceBundle(context.Background(), path, "", key); err == nil {
				t.Fatal("accepted bad ciphertext")
			}
		})
	}
}

func TestComposeSourceBundleRejectsExtensionInTerminator(t *testing.T) {
	stage, archive, key, recipient, _ := composeTestFixture(t)
	identity, source := sourceBundleFixture()
	ctx := context.Background()
	if _, err := SealComposeSourceBundle(ctx, stage, archive, recipient, identity, source); err != nil {
		t.Fatal(err)
	}
	// An empty local PAX header and one zero block have the same size as two
	// zero blocks, but tar.Reader.Next silently skips the extension header.
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: "pax", Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
		t.Fatal(err)
	}
	header := buf.Bytes()
	header[156] = tar.TypeXHeader
	copy(header[148:156], "        ")
	var checksum int
	for _, b := range header {
		checksum += int(b)
	}
	copy(header[148:156], fmt.Sprintf("%06o\x00 ", checksum))
	var zeroBlock [512]byte
	path := sourceRewriteManifest(t, archive, key, recipient, nil, append(header, zeroBlock[:]...))
	if _, _, err := VerifyComposeBundle(ctx, path, key); err == nil {
		t.Fatal("verify accepted an extension in the source terminator")
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenComposeSourceBundle(ctx, path, target, key); err == nil {
		t.Fatal("source extraction accepted an extension in the terminator")
	}
}

func TestComposeSourceBundlePublicationResumesExactCiphertext(t *testing.T) {
	stage, archive, key, recipient, _ := composeTestFixture(t)
	identity, source := sourceBundleFixture()
	ctx := context.Background()
	wantError := fmt.Errorf("capture receipt response lost")
	var receipt ComposeSourceBundleSummary
	var pending string
	_, err := SealComposeSourceBundleForCapture(ctx, stage, archive, recipient, identity, source, func(summary ComposeSourceBundleSummary, path string) error {
		if _, err := os.Stat(archive); !os.IsNotExist(err) {
			t.Fatalf("archive was already published before its receipt: %v", err)
		}
		receipt, pending = summary, path
		return wantError
	})
	if err != wantError {
		t.Fatalf("seal error: got %v, want %v", err, wantError)
	}
	if err := ResumeComposeSourceCiphertext(ctx, pending, archive, strings.Repeat("0", 64)); err == nil {
		t.Fatal("published a pending file with the wrong digest")
	}
	if _, err := os.Stat(archive); !os.IsNotExist(err) {
		t.Fatalf("mismatched file was published: %v", err)
	}
	if err := ResumeComposeSourceCiphertext(ctx, pending, archive, receipt.CiphertextSHA256); err != nil {
		t.Fatal(err)
	}
	if err := ResumeComposeSourceCiphertext(ctx, pending, archive, receipt.CiphertextSHA256); err != nil {
		t.Fatalf("already published exact ciphertext: %v", err)
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatalf("pending name survived successful publication: %v", err)
	}
	if err := VerifyComposeSourceCiphertext(ctx, archive, receipt.CiphertextSHA256); err != nil {
		t.Fatal(err)
	}
	readback, err := OpenComposeSourceBundle(ctx, archive, "", key)
	if err != nil || !reflect.DeepEqual(receipt, readback) {
		t.Fatalf("readback of the registered archive differs: %v", err)
	}
}

func TestComposeSourceBundlePreservesExactMaterializationPair(t *testing.T) {
	stage, archive, key, recipient, ordinary := composeTestFixture(t)
	identity, source := sourceBundleFixture()
	ctx := context.Background()
	dir := filepath.Join(stage, composeSourceAttachmentDigestDir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	content := []byte("linked before the writer returned")
	digest := sha256.Sum256(content)
	temporary := ".blob-tmp-rwo_" + strings.Repeat("a", 32)
	canonical := hex.EncodeToString(digest[:])
	tempPath := filepath.Join(dir, temporary)
	if err := os.WriteFile(tempPath, content, 0600); err != nil {
		t.Fatal(err)
	}
	version := []byte("local-v2-rwo_" + strings.Repeat("a", 32))
	if err := unix.Setxattr(tempPath, composeBundleXattr, version, unix.XATTR_CREATE); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(tempPath, filepath.Join(dir, canonical)); err != nil {
		t.Fatal(err)
	}
	if _, err := SealComposeBundle(ctx, stage, archive, recipient, ordinary); err == nil {
		t.Fatal("ordinary backup accepted a hardlink")
	}
	sealed, err := SealComposeSourceBundle(ctx, stage, archive, recipient, identity, source)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	opened, err := OpenComposeSourceBundle(ctx, archive, target, key)
	if err != nil || !reflect.DeepEqual(sealed, opened) {
		t.Fatalf("linked archive readback: %v", err)
	}
	restoredDir := filepath.Join(target, composeSourceAttachmentDigestDir)
	left, err := os.Stat(filepath.Join(restoredDir, temporary))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(restoredDir, canonical)
	right, err := os.Stat(path)
	if err != nil || !os.SameFile(left, right) {
		t.Fatalf("restored names do not refer to the same object: %v", err)
	}
	var attr [128]byte
	n, err := unix.Getxattr(path, composeBundleXattr, attr[:])
	if err != nil || !bytes.Equal(attr[:n], version) {
		t.Fatalf("restored pair lost its materialization: %v", err)
	}
	if err := os.Rename(filepath.Join(dir, canonical), filepath.Join(dir, strings.Repeat("b", 64))); err != nil {
		t.Fatal(err)
	}
	if _, err := SealComposeSourceBundle(ctx, stage, filepath.Join(t.TempDir(), "wrong-digest"), recipient, identity, source); err == nil {
		t.Fatal("source backup accepted a pair with the wrong canonical name")
	}
}

//go:build linux

package recordbackup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"

	"filippo.io/age"
	"golang.org/x/sys/unix"
)

func composeTestFixture(t *testing.T) (string, string, string, string, ComposeBundleIdentity) {
	t.Helper()
	base := t.TempDir()
	stage := filepath.Join(base, "stage")
	if err := os.Mkdir(stage, 0700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"deployment", "deployment/data", "deployment/data/attachments"} {
		if err := os.Mkdir(filepath.Join(stage, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{"database.dump": "database", "roles.sql": "roles", "sequences.json": "[]", "deployment/.env": "secret", "deployment/data/attachments/blob": "attachment"} {
		if err := os.WriteFile(filepath.Join(stage, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := unix.Setxattr(filepath.Join(stage, "deployment/data/attachments/blob"), composeBundleXattr, []byte("local-v2-fixture"), 0); err != nil {
		t.Fatal(err)
	}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(base, "identity")
	if err := os.WriteFile(key, []byte(id.String()+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return stage, filepath.Join(base, "archive.age"), key, id.Recipient().String(), ComposeBundleIdentity{Build: "build", Platform: "linux/amd64", DatabaseImage: "postgres:16", DeploymentID: "deployment"}
}

func TestComposeBundleRoundTrip(t *testing.T) {
	stage, archive, key, recipient, identity := composeTestFixture(t)
	sealed, err := SealComposeBundle(context.Background(), stage, archive, recipient, identity)
	if err != nil {
		t.Fatal(err)
	}
	if sealed.Files != 5 || sealed.Bytes != int64(len("database")+len("roles")+len("[]")+len("secret")+len("attachment")) || len(sealed.ManifestSHA256) != 64 {
		t.Fatalf("bad summary: %+v", sealed)
	}
	verified, err := OpenComposeBundle(context.Background(), archive, "", key)
	if err != nil || !reflect.DeepEqual(verified, sealed) {
		t.Fatalf("verify: %+v %v", verified, err)
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	opened, err := OpenComposeBundle(context.Background(), archive, target, key)
	if err != nil || !reflect.DeepEqual(opened, sealed) {
		t.Fatalf("open: %+v %v", opened, err)
	}
	for _, name := range []string{"database.dump", "roles.sql", "sequences.json", "deployment/.env", "deployment/data/attachments/blob"} {
		original, err := os.ReadFile(filepath.Join(stage, name))
		if err != nil {
			t.Fatal(err)
		}
		restored, err := os.ReadFile(filepath.Join(target, name))
		if err != nil || !bytes.Equal(original, restored) {
			t.Fatalf("%s: %v", name, err)
		}
		a, _ := os.Stat(filepath.Join(stage, name))
		b, _ := os.Stat(filepath.Join(target, name))
		if a.Mode() != b.Mode() || a.Sys().(*syscall.Stat_t).Uid != b.Sys().(*syscall.Stat_t).Uid || a.Sys().(*syscall.Stat_t).Gid != b.Sys().(*syscall.Stat_t).Gid {
			t.Fatalf("metadata changed for %s", name)
		}
	}
	var value [128]byte
	n, err := unix.Getxattr(filepath.Join(target, "deployment/data/attachments/blob"), composeBundleXattr, value[:])
	if err != nil || string(value[:n]) != "local-v2-fixture" {
		t.Fatalf("marker: %q %v", value[:n], err)
	}
}

func TestComposeBundleRejectsWrongKeyTruncationAndExistingDestination(t *testing.T) {
	stage, archive, key, recipient, identity := composeTestFixture(t)
	if _, err := SealComposeBundle(context.Background(), stage, archive, recipient, identity); err != nil {
		t.Fatal(err)
	}
	if _, err := SealComposeBundle(context.Background(), stage, archive, recipient, identity); err == nil {
		t.Fatal("overwrote bundle")
	}
	wrong, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	wrongPath := filepath.Join(t.TempDir(), "wrong")
	if err := os.WriteFile(wrongPath, []byte(wrong.String()), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenComposeBundle(context.Background(), archive, "", wrongPath); err == nil {
		t.Fatal("accepted wrong identity")
	}
	target := t.TempDir()
	if err := os.WriteFile(filepath.Join(target, "existing"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenComposeBundle(context.Background(), archive, target, key); err == nil {
		t.Fatal("accepted nonempty target")
	}
	body, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	for _, cut := range []int{1, 16, len(body) / 2} {
		truncated := filepath.Join(t.TempDir(), "truncated")
		if err := os.WriteFile(truncated, body[:len(body)-cut], 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenComposeBundle(context.Background(), truncated, "", key); err == nil {
			t.Fatalf("accepted truncation %d", cut)
		}
	}
	trailing := filepath.Join(t.TempDir(), "trailing")
	if err := os.WriteFile(trailing, append(body, 1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenComposeBundle(context.Background(), trailing, "", key); err == nil {
		t.Fatal("accepted trailing ciphertext")
	}
}

func TestComposeBundleRejectsEscapesAndLinks(t *testing.T) {
	stage, archive, key, recipient, identity := composeTestFixture(t)
	if err := os.Symlink("/etc/passwd", filepath.Join(stage, "deployment/link")); err != nil {
		t.Fatal(err)
	}
	if _, err := SealComposeBundle(context.Background(), stage, archive, recipient, identity); err == nil {
		t.Fatal("accepted symlink")
	}
	if err := os.Remove(filepath.Join(stage, "deployment/link")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(filepath.Join(stage, "deployment/.env"), "user.unexpected", []byte("value"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := SealComposeBundle(context.Background(), stage, archive, recipient, identity); err == nil {
		t.Fatal("accepted unsupported xattr")
	}
	if err := unix.Removexattr(filepath.Join(stage, "deployment/.env"), "user.unexpected"); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(stage, "roles.sql"), filepath.Join(stage, "deployment/link")); err != nil {
		t.Fatal(err)
	}
	if _, err := SealComposeBundle(context.Background(), stage, archive, recipient, identity); err == nil {
		t.Fatal("accepted hardlink")
	}
	rec, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := age.Encrypt(f, rec)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(encrypted)
	data, _ := json.Marshal(composeBundleEntry{Path: "deployment/../../escaped", Size: 1, Mode: 0600})
	if err := composeTarWrite(tw, "entry", data); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := encrypted.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if _, err := OpenComposeBundle(context.Background(), archive, target, key); err == nil {
		t.Fatal("accepted path escape")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(target), "escaped")); !os.IsNotExist(err) {
		t.Fatal("escaped target")
	}
}

func TestComposeBundleRejectsAuthenticatedPartialAndTrailingTar(t *testing.T) {
	stage, archive, key, recipient, identity := composeTestFixture(t)
	if _, err := SealComposeBundle(context.Background(), stage, archive, recipient, identity); err != nil {
		t.Fatal(err)
	}
	keyFile, err := os.Open(key)
	if err != nil {
		t.Fatal(err)
	}
	identities, err := age.ParseIdentities(keyFile)
	keyFile.Close()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := age.Decrypt(f, identities...)
	if err != nil {
		t.Fatal(err)
	}
	var contents bytes.Buffer
	if _, err := io.Copy(&contents, plain); err != nil {
		t.Fatal(err)
	}
	f.Close()
	recipientKey, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		t.Fatal(err)
	}
	original := contents.Bytes()
	for _, payload := range [][]byte{original[:len(original)-512], append(append([]byte(nil), original...), 1)} {
		target := filepath.Join(t.TempDir(), "malformed")
		f, err := os.Create(target)
		if err != nil {
			t.Fatal(err)
		}
		w, err := age.Encrypt(f, recipientKey)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenComposeBundle(context.Background(), target, "", key); err == nil {
			t.Fatal("accepted incomplete or trailing tar")
		}
	}
}

func TestComposeBundlePayloadChunks(t *testing.T) {
	const chunkSize int64 = 4
	for _, tc := range []struct {
		name    string
		content string
		sizes   []int64
	}{
		{"empty", "", []int64{0}},
		{"below", "abc", []int64{3}},
		{"boundary", "abcd", []int64{4}},
		{"above", "abcde", []int64{4, 1}},
		{"multiple", "abcdefgh", []int64{4, 4}},
		{"multiple-and-tail", "abcdefghi", []int64{4, 4, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var archive bytes.Buffer
			tw := tar.NewWriter(&archive)
			writtenHash := sha256.New()
			if err := composeWritePayload(context.Background(), tw, bytes.NewBufferString(tc.content), int64(len(tc.content)), chunkSize, writtenHash); err != nil {
				t.Fatal(err)
			}
			if err := composeTarWrite(tw, "digest", []byte(composeHex(writtenHash.Sum(nil)))); err != nil {
				t.Fatal(err)
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			tr := tar.NewReader(bytes.NewReader(archive.Bytes()))
			for _, size := range tc.sizes {
				h, err := composeReadHeader(tr)
				if err != nil || h.Name != "payload" || h.Size != size {
					t.Fatalf("chunk header: %+v, %v; expected size %d", h, err, size)
				}
			}
			h, err := composeReadHeader(tr)
			if err != nil || h.Name != "digest" {
				t.Fatalf("expected digest after chunks: %+v %v", h, err)
			}
			tr = tar.NewReader(bytes.NewReader(archive.Bytes()))
			var restored bytes.Buffer
			readHash := sha256.New()
			if err := composeReadPayload(context.Background(), tr, io.MultiWriter(&restored, readHash), int64(len(tc.content)), chunkSize); err != nil {
				t.Fatal(err)
			}
			if restored.String() != tc.content || !bytes.Equal(readHash.Sum(nil), writtenHash.Sum(nil)) {
				t.Fatal("payload or file digest changed across chunks")
			}
		})
	}
}

func TestComposeBundlePayloadRejectsInvalidChunks(t *testing.T) {
	for _, tc := range []struct {
		name       string
		memberName string
		content    string
		size       int64
	}{
		{"short-first", "payload", "abc", 5},
		{"oversized-first", "payload", "abcde", 5},
		{"wrong-name", "other", "abcd", 5},
		{"missing-tail", "payload", "abcd", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var archive bytes.Buffer
			tw := tar.NewWriter(&archive)
			if err := composeTarWrite(tw, tc.memberName, []byte(tc.content)); err != nil {
				t.Fatal(err)
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := composeReadPayload(context.Background(), tar.NewReader(&archive), io.Discard, tc.size, 4); err == nil {
				t.Fatal("accepted invalid payload chunks")
			}
		})
	}
}

func TestComposeBundleUSTARChunkSize(t *testing.T) {
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	if err := tw.WriteHeader(&tar.Header{Name: "payload", Mode: 0600, Size: composeBundleChunkSize, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err != nil {
		t.Fatal(err)
	}
	h, err := composeReadHeader(tar.NewReader(&archive))
	if err != nil || h.Name != "payload" || h.Size != composeBundleChunkSize {
		t.Fatalf("maximum USTAR header: %+v %v", h, err)
	}
	var tooLarge bytes.Buffer
	if err := tar.NewWriter(&tooLarge).WriteHeader(&tar.Header{Name: "payload", Mode: 0600, Size: composeBundleChunkSize + 1, Typeflag: tar.TypeReg, Format: tar.FormatUSTAR}); err == nil {
		t.Fatal("USTAR unexpectedly accepted a larger payload")
	}
}

func TestComposeBundleRequiresSequences(t *testing.T) {
	stage, archive, _, recipient, identity := composeTestFixture(t)
	if err := os.Remove(filepath.Join(stage, "sequences.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := SealComposeBundle(context.Background(), stage, archive, recipient, identity); err == nil {
		t.Fatal("sealed bundle without sequences.json")
	}
}

func TestComposeBundleAgentCoverage(t *testing.T) {
	for _, tc := range []struct {
		name     string
		included []string
		omitted  []string
		emptyDir bool
	}{
		{name: "legacy"},
		{name: "partial zero pairs", omitted: []string{"mas_b"}},
		{name: "partial empty directory", omitted: []string{"mas_b"}, emptyDir: true},
		{name: "partial one pair", included: []string{"mas_a"}, omitted: []string{"mas_b"}},
		{name: "sorted included", included: []string{"mas_a", "mas_z"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stage, archive, key, recipient, identity := composeTestFixture(t)
			if tc.emptyDir {
				if err := os.Mkdir(filepath.Join(stage, "agents"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			for _, id := range tc.included {
				dir := filepath.Join(stage, "agents", id)
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				for _, name := range []string{"sync-token", "sync-queue.json"} {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			sealed, err := SealComposeBundle(context.Background(), stage, archive, recipient, identity, tc.omitted...)
			if err != nil {
				t.Fatal(err)
			}
			want := ComposeAgentCoverage{IncludedSessions: append([]string{}, tc.included...), OmittedActiveSessions: append([]string{}, tc.omitted...)}
			if !reflect.DeepEqual(sealed.AgentState, want) {
				t.Fatalf("coverage: got %+v, want %+v", sealed.AgentState, want)
			}
			opened, err := OpenComposeBundle(context.Background(), archive, "", key)
			if err != nil || !reflect.DeepEqual(opened, sealed) {
				t.Fatalf("open: %+v %v", opened, err)
			}
			manifest := composeTestReadManifest(t, archive, key)
			if len(tc.omitted) == 0 && bytes.Contains(manifest, []byte("omitted_active_agent_sessions")) {
				t.Fatalf("legacy manifest changed: %s", manifest)
			}
			var decoded composeBundleManifest
			if err := json.Unmarshal(manifest, &decoded); err != nil || !reflect.DeepEqual(decoded.OmittedActiveAgentSessions, tc.omitted) {
				t.Fatalf("manifest coverage: %s (%v)", manifest, err)
			}
			if len(tc.omitted) == 0 {
				legacy, err := json.Marshal(struct {
					Format          string                `json:"format"`
					Identity        ComposeBundleIdentity `json:"identity"`
					Entries         int                   `json:"entries"`
					Files           int                   `json:"files"`
					Bytes           int64                 `json:"bytes"`
					InventorySHA256 string                `json:"inventory_sha256"`
				}{decoded.Format, decoded.Identity, decoded.Entries, decoded.Files, decoded.Bytes, decoded.InventorySHA256})
				if err != nil || !bytes.Equal(manifest, legacy) {
					t.Fatalf("legacy encoding changed: %s", manifest)
				}
			}
		})
	}
}

func composeTestReadManifest(t *testing.T, archive, key string) []byte {
	t.Helper()
	k, err := os.Open(key)
	if err != nil {
		t.Fatal(err)
	}
	identities, err := age.ParseIdentities(k)
	k.Close()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	plain, err := age.Decrypt(f, identities...)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(plain)
	for {
		h, err := tr.Next()
		if err != nil {
			t.Fatal(err)
		}
		if h.Name == "manifest" {
			data, err := io.ReadAll(tr)
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
	}
}

func TestComposeBundleRejectsInvalidAgentState(t *testing.T) {
	for _, tc := range []struct {
		name    string
		paths   []string
		omitted []string
	}{
		{name: "half pair", paths: []string{"agents/mas_a/sync-token"}},
		{name: "extra name", paths: []string{"agents/mas_a/sync-token", "agents/mas_a/sync-queue.json", "agents/mas_a/extra"}},
		{name: "invalid session", paths: []string{"agents/bad/sync-token", "agents/bad/sync-queue.json"}},
		{name: "duplicate omitted", omitted: []string{"mas_a", "mas_a"}},
		{name: "unsorted omitted", omitted: []string{"mas_b", "mas_a"}},
		{name: "malformed omitted", omitted: []string{"mas_bad/name"}},
		{name: "overlap", paths: []string{"agents/mas_a/sync-token", "agents/mas_a/sync-queue.json"}, omitted: []string{"mas_a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stage, archive, _, recipient, identity := composeTestFixture(t)
			for _, name := range tc.paths {
				file := filepath.Join(stage, name)
				if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := SealComposeBundle(context.Background(), stage, archive, recipient, identity, tc.omitted...); err == nil {
				t.Fatal("sealed invalid Agent state")
			}
		})
	}
}

func TestOpenComposeBundleRejectsInconsistentAgentCoverage(t *testing.T) {
	for _, tc := range []struct {
		name    string
		agents  []composeBundleEntry
		omitted []string
		valid   bool
	}{
		{name: "valid pair", agents: []composeBundleEntry{{Path: "agents/mas_a", Directory: true}, {Path: "agents/mas_a/sync-token"}, {Path: "agents/mas_a/sync-queue.json"}}, omitted: []string{"mas_b"}, valid: true},
		{name: "half pair", agents: []composeBundleEntry{{Path: "agents/mas_a", Directory: true}, {Path: "agents/mas_a/sync-token"}}},
		{name: "extra name", agents: []composeBundleEntry{{Path: "agents/mas_a", Directory: true}, {Path: "agents/mas_a/extra"}}},
		{name: "duplicate entry", agents: []composeBundleEntry{{Path: "agents/mas_a", Directory: true}, {Path: "agents/mas_a", Directory: true}}},
		{name: "duplicate omitted", omitted: []string{"mas_a", "mas_a"}},
		{name: "unsorted omitted", omitted: []string{"mas_b", "mas_a"}},
		{name: "malformed omitted", omitted: []string{"mas_bad/name"}},
		{name: "overlap", agents: []composeBundleEntry{{Path: "agents/mas_a", Directory: true}, {Path: "agents/mas_a/sync-token"}, {Path: "agents/mas_a/sync-queue.json"}}, omitted: []string{"mas_a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, archive, key, recipient, identity := composeTestFixture(t)
			composeTestWriteAgentArchive(t, archive, recipient, identity, tc.agents, tc.omitted)
			_, err := OpenComposeBundle(context.Background(), archive, "", key)
			if (err == nil) != tc.valid {
				t.Fatalf("open valid=%v: %v", tc.valid, err)
			}
		})
	}
}

func composeTestWriteAgentArchive(t *testing.T, archive, recipient string, identity ComposeBundleIdentity, agents []composeBundleEntry, omitted []string) {
	t.Helper()
	rec, err := age.ParseX25519Recipient(recipient)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := age.Encrypt(f, rec)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(enc)
	inventory := sha256.New()
	m := composeBundleManifest{Format: composeBundleFormat, Identity: identity, OmittedActiveAgentSessions: omitted}
	entries := []composeBundleEntry{{Path: "database.dump"}, {Path: "roles.sql"}, {Path: "sequences.json"}, {Path: "deployment", Directory: true}}
	if len(agents) != 0 {
		entries = append(entries, composeBundleEntry{Path: "agents", Directory: true})
		entries = append(entries, agents...)
	}
	for _, entry := range entries {
		data, err := json.Marshal(entry)
		if err != nil || composeTarWrite(tw, "entry", data) != nil {
			t.Fatal("write entry", err)
		}
		composeInventoryEntry(inventory, data)
		m.Entries++
		if !entry.Directory {
			digest := sha256.Sum256(nil)
			inventory.Write(digest[:])
			if composeTarWrite(tw, "payload", nil) != nil || composeTarWrite(tw, "digest", []byte(composeHex(digest[:]))) != nil {
				t.Fatal("write empty file")
			}
			m.Files++
		}
	}
	m.InventorySHA256 = composeHex(inventory.Sum(nil))
	data, err := json.Marshal(m)
	if err != nil || composeTarWrite(tw, "manifest", data) != nil || tw.Close() != nil || enc.Close() != nil || f.Close() != nil {
		t.Fatal("write manifest", err)
	}
}

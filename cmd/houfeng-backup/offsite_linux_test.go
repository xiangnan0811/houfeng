//go:build linux

package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/recoveryimages"
)

func offsiteTestImages(t *testing.T, dir string) recordbackup.ComposeBundleIdentity {
	t.Helper()
	images := filepath.Join(dir, "recovery-images")
	if err := os.MkdirAll(images, 0700); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, label := range []string{"app", "database", "clamav"} {
		config := []byte(label)
		digest := sha256.Sum256(config)
		hexID := hex.EncodeToString(digest[:])
		ids = append(ids, "sha256:"+hexID)
		manifest, err := json.Marshal([]any{map[string]any{"Config": hexID + ".json", "RepoTags": nil}})
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		for name, body := range map[string][]byte{hexID + ".json": config, "manifest.json": manifest} {
			if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(body))}); err != nil {
				t.Fatal(err)
			}
			if _, err := tw.Write(body); err != nil {
				t.Fatal(err)
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(images, hexID+".tar")
		if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(buf.Bytes())
		if err := os.WriteFile(path+".sha256", []byte(fmt.Sprintf("%x\n", sum)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	id := recordbackup.ComposeBundleIdentity{Build: ids[0], DatabaseImage: ids[1], Platform: "linux/amd64", DeploymentID: "dp-" + strings.Repeat("c", 64)}
	ref := sha256.Sum256([]byte(id.Build + "\n" + id.DatabaseImage + "\n" + id.Platform))
	inv, err := json.Marshal(map[string]any{"version": 1, "build": id.Build, "database": id.DatabaseImage, "platform": id.Platform, "clamav": ids[2]})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(images, hex.EncodeToString(ref[:])+".json"), inv, 0600); err != nil {
		t.Fatal(err)
	}
	return id
}

func offsiteTestPair(t *testing.T, dir string, when time.Time, number int, data []byte) string {
	t.Helper()
	name := fmt.Sprintf("houfeng-%s-daily-%016x.age", when.UTC().Format("20060102T150405Z"), number)
	identity := offsiteTestImages(t, dir)
	if err := recoveryimages.Link(dir, name, identity, ""); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if err := os.WriteFile(filepath.Join(dir, name+".sha256"), []byte(fmt.Sprintf("%x  %s\n", sum, name)), 0600); err != nil {
		t.Fatal(err)
	}
	return name
}

func offsiteTestScan(t *testing.T, dir, identity, receipt string, prune bool, now time.Time) (offsiteReport, error) {
	t.Helper()
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	return scanOffsite(context.Background(), d, identity, receipt, prune, now)
}

func TestOffsiteIntegrityRetentionAndRehearsal(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	// These two UTC dates fall on the same Beijing date; only the later one
	// represents that day and week.
	newer := offsiteTestPair(t, dir, time.Date(2026, 12, 18, 18, 0, 0, 0, time.UTC), 1, []byte("new"))
	older := offsiteTestPair(t, dir, time.Date(2026, 12, 19, 1, 0, 0, 0, time.UTC), 2, []byte("newer"))
	if err := os.WriteFile(filepath.Join(dir, "transfer.part"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	receipt := filepath.Join(t.TempDir(), "rehearsal.json")
	if err := os.WriteFile(receipt, []byte(`{"status":"success","completed_at":"2026-09-19T12:00:00Z"}`), 0600); err != nil {
		t.Fatal(err)
	}
	report, err := offsiteTestScan(t, dir, "", receipt, false, now)
	if err != nil {
		t.Fatal(err)
	}
	if report.Stale || report.WeeklyVerification != "unknown" || report.Rehearsal != "due" || len(report.Ignored) != 1 || report.Ignored[0] != "transfer.part" {
		t.Fatalf("unexpected report: %+v", report)
	}
	if len(report.Copies) != 2 || report.Copies[0].Name != older || !report.Copies[0].Retained || report.Copies[1].Name != newer || report.Copies[1].Retained {
		t.Fatalf("wrong Beijing bucket representatives: %+v", report.Copies)
	}
}

func TestOffsiteRejectsIncompleteAndChangedPairs(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	bad := offsiteTestPair(t, dir, now.Add(-time.Hour), 1, []byte("before"))
	if err := os.WriteFile(filepath.Join(dir, bad), []byte("after"), 0600); err != nil {
		t.Fatal(err)
	}
	orphan := offsiteTestPair(t, dir, now.Add(-2*time.Hour), 2, []byte("orphan"))
	if err := os.Remove(filepath.Join(dir, orphan)); err != nil {
		t.Fatal(err)
	}
	incomplete := offsiteTestPair(t, dir, now.Add(-3*time.Hour), 3, []byte("incomplete"))
	if err := os.Remove(filepath.Join(dir, incomplete+".sha256")); err != nil {
		t.Fatal(err)
	}
	report, err := offsiteTestScan(t, dir, "", "", false, now)
	if err == nil || len(report.Copies) != 3 || !report.Stale {
		t.Fatalf("incomplete scan: %+v, %v", report, err)
	}
	for _, c := range report.Copies {
		if c.Problem == "" || c.Retained {
			t.Fatalf("bad copy accepted: %+v", c)
		}
	}
	if _, err := offsiteTestScan(t, dir, "", "", true, now); err == nil {
		t.Fatal("prune accepted invalid copies")
	}
	for _, name := range []string{bad, bad + ".sha256", orphan + ".sha256", incomplete} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("changed incomplete pair %s: %v", name, err)
		}
	}
}

func TestOffsitePruneRequiresFullVerification(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "copies")
	stage := filepath.Join(base, "stage")
	for _, name := range []string{dir, stage, filepath.Join(stage, "deployment")} {
		if err := os.Mkdir(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"database.dump", "roles.sql", "sequences.json"} {
		if err := os.WriteFile(filepath.Join(stage, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(base, "identity")
	if err := os.WriteFile(key, []byte(id.String()+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	sealed := filepath.Join(base, "archive.age")
	identity := offsiteTestImages(t, dir)
	if _, err := recordbackup.SealComposeBundle(context.Background(), stage, sealed, id.Recipient().String(), identity); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(sealed)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	for i := range 15 {
		offsiteTestPair(t, dir, now.Add(-time.Duration(i)*24*time.Hour), i, data)
	}
	t.Run("read-only daily and weekly checks", func(t *testing.T) {
		images := filepath.Join(dir, "recovery-images")
		lock := filepath.Join(images, ".lock")
		if err := os.Remove(lock); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{images, dir} {
			if err := os.Chmod(path, 0500); err != nil {
				t.Fatal(err)
			}
			defer os.Chmod(path, 0700)
		}
		for _, secret := range []string{"", key} {
			report, err := offsiteTestScan(t, dir, secret, "", false, now)
			if err != nil || report.Stale || report.Copies[0].Verified != (secret != "") {
				t.Fatalf("read-only verification failed: %v", err)
			}
		}
		if _, err := os.Lstat(lock); !os.IsNotExist(err) {
			t.Fatal("verification created a writer lock")
		}
	})
	if err := os.WriteFile(filepath.Join(dir, "unknown"), []byte("leave me"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := offsite(context.Background(), []string{"--directory", dir, "--prune"}); err == nil {
		t.Fatal("prune accepted without identity")
	}
	fake := offsiteTestPair(t, dir, now.Add(-16*24*time.Hour), 20, []byte("not an age backup"))
	if _, err := offsiteTestScan(t, dir, key, "", true, now); err == nil {
		t.Fatal("prune accepted a checksum-valid but unauthenticated archive")
	}
	if _, err := os.Stat(filepath.Join(dir, fake)); err != nil {
		t.Fatal("failed verification removed the invalid copy")
	}
	if err := os.Remove(filepath.Join(dir, fake)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, fake+".sha256")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, fake+".images")); err != nil {
		t.Fatal(err)
	}
	first := fmt.Sprintf("houfeng-%s-daily-%016x.age", now.Format("20060102T150405Z"), 0)
	other := identity
	other.Platform = "linux/arm64"
	ref := sha256.Sum256([]byte(other.Build + "\n" + other.DatabaseImage + "\n" + other.Platform))
	clam := sha256.Sum256([]byte("clamav"))
	inventory, err := json.Marshal(map[string]any{"version": 1, "build": other.Build, "database": other.DatabaseImage, "platform": other.Platform, "clamav": fmt.Sprintf("sha256:%x", clam)})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "recovery-images", hex.EncodeToString(ref[:])+".json"), inventory, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, first+".images")); err != nil {
		t.Fatal(err)
	}
	if err := recoveryimages.Link(dir, first, other, ""); err != nil {
		t.Fatal(err)
	}
	if report, err := offsiteTestScan(t, dir, key, "", true, now); err == nil || report.WeeklyVerification != "failed" {
		t.Fatalf("mismatched authenticated image reference accepted: %+v %v", report, err)
	}
	if err := os.Remove(filepath.Join(dir, first+".images")); err != nil {
		t.Fatal(err)
	}
	if err := recoveryimages.Link(dir, first, identity, ""); err != nil {
		t.Fatal(err)
	}
	report, err := offsiteTestScan(t, dir, key, "", true, now)
	if err != nil {
		t.Fatal(err)
	}
	if report.WeeklyVerification != "verified_now" || len(report.Copies) != 15 {
		t.Fatalf("bad verification report: %+v", report)
	}
	pruned, retained := 0, 0
	for _, c := range report.Copies {
		if !c.Verified {
			t.Fatalf("unverified: %+v", c)
		}
		_, statErr := os.Lstat(filepath.Join(dir, c.Name))
		if c.Retained {
			retained++
			if statErr != nil {
				t.Fatalf("retained copy missing: %v", statErr)
			}
		} else {
			pruned++
			if !c.Pruned || !os.IsNotExist(statErr) {
				t.Fatalf("copy was not pruned: %+v %v", c, statErr)
			}
		}
	}
	if retained != 8 || pruned != 7 {
		t.Fatalf("unexpected daily and weekly retention: %d retained, %d pruned", retained, pruned)
	}
	if _, err := os.Stat(filepath.Join(dir, "unknown")); err != nil {
		t.Fatal(err)
	}
}

func TestOffsiteStaleAndMissingImages(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	if report, err := offsiteTestScan(t, dir, "", "", false, now); err == nil || !report.Stale {
		t.Fatalf("empty copy directory accepted: %+v %v", report, err)
	}
	name := offsiteTestPair(t, dir, now.Add(-72*time.Hour), 1, []byte("archive"))
	if report, err := offsiteTestScan(t, dir, "", "", false, now); err == nil || !report.Stale {
		t.Fatalf("stale copy accepted: %+v %v", report, err)
	}
	if err := os.Remove(filepath.Join(dir, name+".images")); err != nil {
		t.Fatal(err)
	}
	if report, err := offsiteTestScan(t, dir, "", "", false, now); err == nil || len(report.Copies) != 1 || report.Copies[0].Problem == "" {
		t.Fatalf("missing image reference accepted: %+v %v", report, err)
	}
	if err := recoveryimages.Link(dir, name, offsiteTestImages(t, dir), ""); err != nil {
		t.Fatal(err)
	}
	id := offsiteTestImages(t, dir)
	asset := filepath.Join(dir, "recovery-images", strings.TrimPrefix(id.Build, "sha256:")+".tar")
	if err := os.WriteFile(asset, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if report, err := offsiteTestScan(t, dir, "", "", false, now); err == nil || report.Copies[0].Problem == "" {
		t.Fatalf("corrupt recovery image accepted: %+v %v", report, err)
	}
}

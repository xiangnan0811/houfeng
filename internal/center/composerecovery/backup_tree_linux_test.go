//go:build linux

package composerecovery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestBackupTreeReconcilesChangesAndMetadata(t *testing.T) {
	root := t.TempDir()
	source, target := filepath.Join(root, "source"), filepath.Join(root, "target")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	changed := filepath.Join(source, "changed")
	if err := os.WriteFile(changed, []byte("before"), 0640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "deleted"), []byte("gone"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(changed, "user.houfeng.blob-materialization", []byte("old"), 0); err != nil {
		t.Fatal(err)
	}
	versions, err := backupTreeCopy(context.Background(), source, target)
	if err != nil {
		t.Fatal(err)
	}
	old, err := os.Stat(changed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(changed); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(changed, []byte("after!"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(changed, old.ModTime(), old.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := unix.Setxattr(changed, "user.houfeng.blob-materialization", []byte("new"), 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(source, "deleted")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "new"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := backupTreeReconcile(context.Background(), source, target, versions); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(target, "changed"))
	if err != nil || string(got) != "after!" {
		t.Fatalf("changed content: %q, %v", got, err)
	}
	info, err := os.Stat(filepath.Join(target, "changed"))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("changed mode: %v, %v", info, err)
	}
	value := make([]byte, 16)
	n, err := unix.Getxattr(filepath.Join(target, "changed"), "user.houfeng.blob-materialization", value)
	if err != nil || string(value[:n]) != "new" {
		t.Fatalf("changed xattr: %q, %v", value[:n], err)
	}
	if _, err := os.Stat(filepath.Join(target, "deleted")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted file survived: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(target, "new")); err != nil || string(got) != "new" {
		t.Fatalf("new file: %q, %v", got, err)
	}
}

func TestBackupTreeRejectsHardLinksAndHonorsCancellation(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "a"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(source, "a"), filepath.Join(source, "b")); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "target")
	versions, err := backupTreeCopy(context.Background(), source, target)
	if err != nil {
		t.Fatalf("pre-copy should defer hard links: %v", err)
	}
	if _, err := os.Stat(filepath.Join(target, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("pre-copy retained unstable file: %v", err)
	}
	if err := backupTreeReconcile(context.Background(), source, target, versions); err == nil {
		t.Fatal("fenced copy accepted hard-linked source")
	}
	if err := os.Remove(filepath.Join(source, "a")); err != nil {
		t.Fatal(err)
	}
	if err := backupTreeReconcile(context.Background(), source, target, versions); err != nil {
		t.Fatalf("reconcile settled publication: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(target, "b")); err != nil || string(got) != "x" {
		t.Fatalf("settled publication: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(target, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temporary name survived: %v", err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := backupTreeCopy(ctx, source, filepath.Join(root, "other")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("canceled copy: %v", err)
	}
}

func TestBackupTreeReconcilesRenamedFile(t *testing.T) {
	root := t.TempDir()
	source, target := filepath.Join(root, "source"), filepath.Join(root, "target")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	temporary, final := filepath.Join(source, "temporary"), filepath.Join(source, "final")
	if err := os.WriteFile(temporary, []byte("published"), 0600); err != nil {
		t.Fatal(err)
	}
	versions, err := backupTreeCopy(context.Background(), source, target)
	if err != nil {
		t.Fatal(err)
	}
	var before unix.Stat_t
	if err := unix.Lstat(temporary, &before); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temporary, final); err != nil {
		t.Fatal(err)
	}
	if err := backupCopyFile(context.Background(), temporary, filepath.Join(target, "temporary"), before); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("copy of renamed source: %v", err)
	}
	if err := backupTreeReconcile(context.Background(), source, target, versions); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(target, "final")); err != nil || string(got) != "published" {
		t.Fatalf("published file: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(target, "temporary")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("renamed source survived: %v", err)
	}
}

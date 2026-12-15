//go:build linux

package composerecovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/unix"
)

type sourceLinkIdentity struct {
	device uint64
	inode  uint64
}

type sourceLinkEntry struct {
	path string
	stat unix.Stat_t
}

var sourceLinkObligation = regexp.MustCompile(`^rwo_[0-9a-f]{32}$`)

// Source recovery can encounter the exact crash cut between publishing a
// completed object and removing its temporary name. Copy the inode once and
// preserve both names; the snapshot worker must independently match the pair to
// a dispatched APP obligation before this tree can be sealed.
func sourceCaptureCopyLinks(ctx context.Context, source, target string, groups map[sourceLinkIdentity][]sourceLinkEntry) error {
	for _, pair := range groups {
		if len(pair) != 2 || !sameSourceCaptureFile(pair[0].stat, pair[1].stat) {
			return errors.New("source attachment has an unsupported link group")
		}
		var temp, canonical string
		for _, entry := range pair {
			if filepath.Dir(entry.path) != "sha256" {
				return errors.New("source attachment link is outside digest namespace")
			}
			name := filepath.Base(entry.path)
			if strings.HasPrefix(name, ".blob-tmp-") && sourceLinkObligation.MatchString(strings.TrimPrefix(name, ".blob-tmp-")) && temp == "" {
				temp = entry.path
			} else if sourceCaptureHashPattern.MatchString(name) && canonical == "" {
				canonical = entry.path
			} else {
				return errors.New("source attachment link names are unsupported")
			}
		}
		if temp == "" || canonical == "" {
			return errors.New("source attachment link pair is incomplete")
		}
		input, before, err := backupOpenSource(filepath.Join(source, temp), unix.O_RDONLY)
		if err != nil {
			return err
		}
		err = sourceCaptureCopyLinkPair(ctx, input, before, pair[0].stat, source, target, temp, canonical)
		closeErr := input.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func sourceCaptureCopyLinkPair(ctx context.Context, input *os.File, before, expected unix.Stat_t, source, target, temporary, canonical string) error {
	if !sameSourceCaptureFile(before, expected) || before.Nlink != 2 || before.Mode&unix.S_IFMT != unix.S_IFREG {
		return errBackupTreeChanged
	}
	obligation := strings.TrimPrefix(filepath.Base(temporary), ".blob-tmp-")
	var attr [128]byte
	n, err := unix.Fgetxattr(int(input.Fd()), "user.houfeng.blob-materialization", attr[:])
	if err != nil || string(attr[:n]) != "local-v2-"+obligation {
		return errors.New("source attachment link materialization differs")
	}
	out, err := os.CreateTemp(filepath.Dir(filepath.Join(target, temporary)), ".backup-copy-")
	if err != nil {
		return err
	}
	tempPath := out.Name()
	defer os.Remove(tempPath)
	defer out.Close()
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, hash), backupContextReader{ctx: ctx, reader: input}); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != filepath.Base(canonical) {
		return errors.New("source linked attachment content differs from key")
	}
	if err := backupCopyMetadata(int(input.Fd()), int(out.Fd()), before); err != nil {
		return err
	}
	var after, namedTemp, namedCanonical unix.Stat_t
	if unix.Fstat(int(input.Fd()), &after) != nil || unix.Lstat(filepath.Join(source, temporary), &namedTemp) != nil ||
		unix.Lstat(filepath.Join(source, canonical), &namedCanonical) != nil || !sameSourceCaptureFile(before, after) ||
		!sameSourceCaptureFile(before, namedTemp) || !sameSourceCaptureFile(before, namedCanonical) {
		return errBackupTreeChanged
	}
	if err := out.Close(); err != nil {
		return err
	}
	tempTarget := filepath.Join(target, temporary)
	canonicalTarget := filepath.Join(target, canonical)
	if err := os.Remove(tempTarget); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(canonicalTarget); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(tempPath, tempTarget); err != nil {
		return err
	}
	return os.Link(tempTarget, canonicalTarget)
}

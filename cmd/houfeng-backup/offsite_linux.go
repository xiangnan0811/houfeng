//go:build linux

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/recoveryimages"
)

var offsiteName = regexp.MustCompile(`^houfeng-([0-9]{8}T[0-9]{6}Z)-(daily|identity|manual)-[0-9a-f]{16}\.age$`)

type offsiteCopy struct {
	Name        string    `json:"name"`
	CreatedAt   time.Time `json:"created_at"`
	Integrity   string    `json:"integrity"`
	Verified    bool      `json:"verified"`
	Retained    bool      `json:"retained"`
	Pruned      bool      `json:"pruned,omitempty"`
	Problem     string    `json:"problem,omitempty"`
	archiveStat unix.Stat_t
	sidecarStat unix.Stat_t
	imagesStat  unix.Stat_t
}

type offsiteReport struct {
	CheckedAt          time.Time     `json:"checked_at"`
	Copies             []offsiteCopy `json:"copies"`
	Ignored            []string      `json:"ignored"`
	Stale              bool          `json:"stale"`
	WeeklyVerification string        `json:"weekly_verification"`
	Rehearsal          string        `json:"rehearsal"`
	RehearsalDueAt     *time.Time    `json:"rehearsal_due_at,omitempty"`
}

type offsiteReceipt struct {
	Status      string    `json:"status"`
	CompletedAt time.Time `json:"completed_at"`
}

// offsite inventories a dedicated local directory of independently transferred copies.
func offsite(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("houfeng-backup offsite", flag.ContinueOnError)
	directory := flags.String("directory", "", "absolute dedicated offsite copy directory")
	identity := flags.String("identity-file", "", "external private age identity for full verification")
	receipt := flags.String("rehearsal-receipt", "", "JSON receipt of a successful recovery rehearsal")
	prune := flags.Bool("prune", false, "remove verified copies outside daily and weekly retention")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || !filepath.IsAbs(*directory) || filepath.Clean(*directory) == "/" {
		return errors.New("offsite requires an absolute dedicated --directory and no positional arguments")
	}
	if *prune && *identity == "" {
		return errors.New("offsite --prune requires --identity-file")
	}
	if *identity != "" {
		if !filepath.IsAbs(*identity) {
			return errors.New("offsite --identity-file must be absolute and outside the copy directory")
		}
		dirReal, err := filepath.EvalSymlinks(*directory)
		if err != nil {
			return fmt.Errorf("resolve offsite directory: %w", err)
		}
		keyReal, err := filepath.EvalSymlinks(*identity)
		if err != nil {
			return fmt.Errorf("resolve identity file: %w", err)
		}
		rel, err := filepath.Rel(dirReal, keyReal)
		if err != nil || rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))) {
			return errors.New("offsite identity file must be outside the copy directory")
		}
	}
	fd, err := unix.Open(*directory, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return fmt.Errorf("open offsite directory: %w", err)
	}
	dir := os.NewFile(uintptr(fd), *directory)
	defer dir.Close()
	report, scanErr := scanOffsite(ctx, dir, *identity, *receipt, *prune, time.Now().UTC())
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		return err
	}
	return scanErr
}

// offsiteOpen opens only regular files without following links or blocking on FIFOs.
func offsiteOpen(dir *os.File, name string) (*os.File, unix.Stat_t, error) {
	var st unix.Stat_t
	fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, st, err
	}
	f := os.NewFile(uintptr(fd), name)
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		f.Close()
		return nil, st, errors.New("not a regular file")
	}
	return f, st, nil
}

func offsiteSame(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Mode == b.Mode && a.Size == b.Size && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

func offsiteStable(dir *os.File, name string, f *os.File, initial unix.Stat_t) bool {
	var held, named unix.Stat_t
	return unix.Fstat(int(f.Fd()), &held) == nil && unix.Fstatat(int(dir.Fd()), name, &named, unix.AT_SYMLINK_NOFOLLOW) == nil && offsiteSame(initial, held) && offsiteSame(initial, named)
}

type offsiteContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r offsiteContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

func scanOffsite(ctx context.Context, dir *os.File, identity, receipt string, prune bool, now time.Time) (offsiteReport, error) {
	report := offsiteReport{CheckedAt: now, Copies: []offsiteCopy{}, Ignored: []string{}, Stale: true, WeeklyVerification: "unknown", Rehearsal: "unknown"}
	if receipt != "" {
		r, err := os.Open(receipt)
		if err != nil {
			report.Rehearsal = "invalid"
		} else {
			var data offsiteReceipt
			decoder := json.NewDecoder(io.LimitReader(r, 4097))
			err := decoder.Decode(&data)
			var extra any
			end := decoder.Decode(&extra)
			r.Close()
			if err != nil || end != io.EOF || data.Status != "success" || data.CompletedAt.IsZero() || data.CompletedAt.After(now) {
				report.Rehearsal = "invalid"
			} else {
				due := data.CompletedAt.AddDate(0, 3, 0)
				report.RehearsalDueAt = &due
				report.Rehearsal = "current"
				if !now.Before(due) {
					report.Rehearsal = "due"
				}
			}
		}
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return report, err
	}
	present := make(map[string]bool, len(entries))
	for _, entry := range entries {
		present[entry.Name()] = true
	}
	imageChecks := map[string]error{}
	orphaned := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		match := offsiteName.FindStringSubmatch(name)
		if match == nil {
			if name == "recovery-images" {
				continue
			}
			base := strings.TrimSuffix(strings.TrimSuffix(name, ".sha256"), ".images")
			if base != name && offsiteName.MatchString(base) {
				if !present[base] && !orphaned[base] {
					report.Copies = append(report.Copies, offsiteCopy{Name: base, Integrity: "failed", Problem: "archive is missing"})
					orphaned[base] = true
				}
				continue
			}
			report.Ignored = append(report.Ignored, name)
			continue
		}
		copy := offsiteCopy{Name: name, Integrity: "failed"}
		copy.CreatedAt, err = time.Parse("20060102T150405Z", match[1])
		if err != nil || copy.CreatedAt.After(now) {
			copy.Problem = "invalid or future filename timestamp"
			report.Copies = append(report.Copies, copy)
			continue
		}
		archive, aStat, openErr := offsiteOpen(dir, name)
		if openErr != nil {
			copy.Problem = "archive is missing or not a regular file"
			report.Copies = append(report.Copies, copy)
			continue
		}
		sidecar, sStat, openErr := offsiteOpen(dir, name+".sha256")
		if openErr != nil {
			archive.Close()
			copy.Problem = "checksum sidecar is missing or not a regular file"
			report.Copies = append(report.Copies, copy)
			continue
		}
		images, iStat, imagesErr := offsiteOpen(dir, name+".images")
		if imagesErr != nil {
			archive.Close()
			sidecar.Close()
			copy.Problem = "image reference is missing or not a regular file"
			report.Copies = append(report.Copies, copy)
			continue
		}
		data, readErr := io.ReadAll(io.LimitReader(sidecar, 1025))
		imageData, imageReadErr := io.ReadAll(io.LimitReader(images, 66))
		hash := sha256.New()
		_, hashErr := io.Copy(hash, offsiteContextReader{ctx, archive})
		expected := hex.EncodeToString(hash.Sum(nil)) + "  " + name + "\n"
		if readErr != nil || imageReadErr != nil || hashErr != nil || string(data) != expected || !offsiteStable(dir, name, archive, aStat) || !offsiteStable(dir, name+".sha256", sidecar, sStat) {
			copy.Problem = "checksum mismatch or copy changed during scan"
		} else {
			var authenticated *recordbackup.ComposeBundleSummary
			if identity != "" {
				path := fmt.Sprintf("/proc/self/fd/%d", archive.Fd())
				summary, _, verifyErr := recordbackup.VerifyComposeBundle(ctx, path, identity)
				if verifyErr != nil {
					copy.Problem = "full age verification failed"
				} else {
					authenticated = &summary
				}
			}
			if copy.Problem == "" {
				cacheKey := string(imageData)
				if authenticated != nil {
					id := authenticated.Identity
					cacheKey += "\x00" + id.Build + "\x00" + id.DatabaseImage + "\x00" + id.Platform + "\x00" + authenticated.ScannerRef
				}
				imageErr, checked := imageChecks[cacheKey]
				if !checked {
					imageErr = recoveryimages.CheckReference(dir.Name(), name, authenticated)
					imageChecks[cacheKey] = imageErr
				}
				if imageErr != nil {
					copy.Problem = "recovery images failed verification: " + imageErr.Error()
				} else if !offsiteStable(dir, name, archive, aStat) || !offsiteStable(dir, name+".sha256", sidecar, sStat) || !offsiteStable(dir, name+".images", images, iStat) {
					copy.Problem = "copy changed during verification"
				} else {
					copy.Integrity = "ok"
					copy.archiveStat, copy.sidecarStat, copy.imagesStat = aStat, sStat, iStat
					copy.Verified = authenticated != nil
				}
			}
		}
		archive.Close()
		sidecar.Close()
		images.Close()
		report.Copies = append(report.Copies, copy)
	}
	sort.Slice(report.Copies, func(i, j int) bool {
		a, b := report.Copies[i], report.Copies[j]
		if a.CreatedAt.Equal(b.CreatedAt) {
			return a.Name > b.Name
		}
		return a.CreatedAt.After(b.CreatedAt)
	})
	sort.Strings(report.Ignored)
	days, weeks := map[string]bool{}, map[string]bool{}
	failed, valid := false, 0
	for i := range report.Copies {
		c := &report.Copies[i]
		if c.Problem != "" {
			failed = true
			continue
		}
		valid++
		if now.Sub(c.CreatedAt) <= 48*time.Hour {
			report.Stale = false
		}
		local := c.CreatedAt.In(beijing)
		day := local.Format("2006-01-02")
		year, week := local.ISOWeek()
		weekID := fmt.Sprintf("%04d-%02d", year, week)
		if len(days) < 7 && !days[day] {
			days[day] = true
			c.Retained = true
		}
		if len(weeks) < 4 && !weeks[weekID] {
			weeks[weekID] = true
			c.Retained = true
		}
	}
	if identity != "" {
		report.WeeklyVerification = "failed"
		if valid > 0 && !failed {
			report.WeeklyVerification = "verified_now"
		}
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if prune {
		if failed || valid == 0 || report.Stale {
			return report, errors.New("offsite prune refused: every copy must pass full verification")
		}
		if err := recoveryimages.CheckPruneAccess(dir.Name()); err != nil {
			return report, err
		}
		anchor := &report.Copies[0]
		for i := range report.Copies {
			c := &report.Copies[i]
			if c.Retained {
				continue
			}
			if err := ctx.Err(); err != nil {
				return report, err
			}
			anchorFile, anchorStat, anchorErr := offsiteOpen(dir, anchor.Name)
			anchorSidecar, anchorSidecarStat, anchorSidecarErr := offsiteOpen(dir, anchor.Name+".sha256")
			anchorImages, anchorImagesStat, anchorImagesErr := offsiteOpen(dir, anchor.Name+".images")
			anchorStable := anchorErr == nil && anchorSidecarErr == nil && anchorImagesErr == nil && offsiteSame(anchorStat, anchor.archiveStat) && offsiteSame(anchorSidecarStat, anchor.sidecarStat) && offsiteSame(anchorImagesStat, anchor.imagesStat) && offsiteStable(dir, anchor.Name, anchorFile, anchorStat) && offsiteStable(dir, anchor.Name+".sha256", anchorSidecar, anchorSidecarStat) && offsiteStable(dir, anchor.Name+".images", anchorImages, anchorImagesStat)
			if anchorImages != nil {
				anchorImages.Close()
			}
			if anchorFile != nil {
				anchorFile.Close()
			}
			if anchorSidecar != nil {
				anchorSidecar.Close()
			}
			if !anchorStable {
				return report, errors.New("offsite prune refused: retained verified copy changed")
			}
			archive, aStat, aErr := offsiteOpen(dir, c.Name)
			sidecar, sStat, sErr := offsiteOpen(dir, c.Name+".sha256")
			images, iStat, iErr := offsiteOpen(dir, c.Name+".images")
			stable := aErr == nil && sErr == nil && iErr == nil && offsiteSame(aStat, c.archiveStat) && offsiteSame(sStat, c.sidecarStat) && offsiteSame(iStat, c.imagesStat) && offsiteStable(dir, c.Name, archive, aStat) && offsiteStable(dir, c.Name+".sha256", sidecar, sStat) && offsiteStable(dir, c.Name+".images", images, iStat)
			if images != nil {
				images.Close()
			}
			if archive != nil {
				archive.Close()
			}
			if sidecar != nil {
				sidecar.Close()
			}
			if !stable {
				return report, fmt.Errorf("offsite prune refused: %s changed after verification", c.Name)
			}
			if err := unix.Unlinkat(int(dir.Fd()), c.Name, 0); err != nil {
				return report, fmt.Errorf("offsite prune %s: %w", c.Name, err)
			}
			c.Pruned = true
			if err := unix.Unlinkat(int(dir.Fd()), c.Name+".sha256", 0); err != nil {
				return report, fmt.Errorf("offsite prune sidecar %s: %w", c.Name, err)
			}
			if err := unix.Unlinkat(int(dir.Fd()), c.Name+".images", 0); err != nil {
				return report, fmt.Errorf("offsite prune image reference %s: %w", c.Name, err)
			}
		}
		if err := recoveryimages.Prune(dir.Name()); err != nil {
			return report, fmt.Errorf("offsite prune images: %w", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if failed {
		return report, errors.New("offsite scan found incomplete or invalid copies")
	}
	if report.Stale {
		return report, errors.New("offsite scan found no recent valid copies")
	}
	return report, nil
}

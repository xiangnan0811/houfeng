//go:build linux

package upgradehost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"syscall"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

const maxAssetSize = au.MaxAssetSize

func releaseClient() *http.Client {
	return &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil || req.URL.Port() != "" {
			return errors.New("unsafe release redirect")
		}
		switch req.URL.Hostname() {
		case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			return nil
		}
		return errors.New("unsafe release redirect host")
	}}
}

func validateOffer(o au.Offer, s diskState) error {
	if !attemptPattern.MatchString(o.AttemptID) || o.Release.Validate() != nil || !digestPattern.MatchString(o.Release.ManifestSHA256) || !digestPattern.MatchString(o.SourceDigest) || !digestPattern.MatchString(o.TargetDigest) || o.SourceVersion != s.Installed.Version || o.SourceDigest != s.Installed.SHA256 || o.TargetDigest == o.SourceDigest {
		return errors.New("offer does not match installed version")
	}
	if o.Release.Revision != au.SyncRevision || o.Release.QueueFormat != au.QueueFormat || o.Release.Compatibility != au.Compatibility || o.Release.MinUpdater <= 0 || o.Release.MinUpdater > au.UpdaterRevision {
		return errors.New("incompatible release")
	}
	asset, ok := o.Release.Assets[runtime.GOARCH]
	if !ok || asset.SHA256 != o.TargetDigest || asset.Size <= 0 || asset.Size > maxAssetSize {
		return errors.New("invalid target asset")
	}
	if o.Rollback && (s.Previous == nil || s.Previous.Version != o.Release.Version || s.Previous.SHA256 != o.TargetDigest) {
		return errors.New("rollback target is not the verified previous binary")
	}
	if !o.Rollback && (!au.ValidVersion(s.Installed.Version) || au.CompareVersions(o.Release.Version, s.Installed.Version) <= 0) {
		return errors.New("target release must be newer than installed release")
	}
	if s.Consumed[o.AttemptID] {
		return errors.New("attempt already consumed")
	}
	return nil
}

func prepare(ctx context.Context, c config, s diskState, o au.Offer) error {
	if err := validateOffer(o, s); err != nil {
		return err
	}
	if actual, err := digestFile(agentPath); err != nil || actual != o.SourceDigest {
		return errors.New("installed binary digest mismatch")
	}
	client := releaseClient()
	release, err := au.DownloadRelease(ctx, client, c.ReleaseRepo, o.Release.Version)
	if err != nil {
		return fmt.Errorf("verify release: %w", err)
	}
	if !reflect.DeepEqual(release, o.Release) {
		return errors.New("signed release metadata mismatch")
	}
	if o.Rollback {
		previous := imagePath(o.TargetDigest)
		if actual, err := digestFile(previous); err != nil || actual != o.TargetDigest {
			return errors.New("previous binary digest mismatch")
		}
		return copyBinary(previous, candidatePath, o.TargetDigest)
	}
	asset := release.Assets[runtime.GOARCH]
	url, err := au.AssetURL(c.ReleaseRepo, release.Version, au.AgentAsset(release.Version, runtime.GOARCH))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("asset download status %d", resp.StatusCode)
	}
	f, err := os.CreateTemp(stateDir, ".candidate-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, asset.Size+1))
	if err == nil && (n != asset.Size || hex.EncodeToString(h.Sum(nil)) != asset.SHA256) {
		err = errors.New("asset size or digest mismatch")
	}
	if err == nil {
		err = f.Chmod(0755)
	}
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(name, candidatePath); err != nil {
		return err
	}
	return syncDir(stateDir)
}

func copyBinary(src, dst, expected string) error {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Uid != 0 || info.Mode().Perm()&0022 != 0 {
		return errors.New("untrusted source binary")
	}
	out, err := os.CreateTemp(filepath.Dir(dst), ".binary-*")
	if err != nil {
		return err
	}
	name := out.Name()
	defer os.Remove(name)
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(out, h), io.LimitReader(in, maxAssetSize+1))
	if err == nil && hex.EncodeToString(h.Sum(nil)) != expected {
		err = errors.New("binary digest mismatch")
	}
	if err == nil {
		err = out.Chmod(0755)
	}
	if err == nil {
		err = out.Sync()
	}
	if e := out.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = os.Rename(name, dst); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dst))
}

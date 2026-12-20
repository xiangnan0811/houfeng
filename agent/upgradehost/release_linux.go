//go:build linux

package upgradehost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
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

var errUnsafeReleaseRedirect = errors.New("unsafe release redirect")

func releaseClient(source au.ReleaseSource) *http.Client {
	timeout := 2 * time.Minute
	if source.Mode == "center" {
		// A cold fill can take three minutes before the two-minute transfer.
		timeout = 6 * time.Minute
	}
	return &http.Client{Timeout: timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if source.Mode != "direct" {
			return http.ErrUseLastResponse
		}
		if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil || req.URL.Port() != "" {
			return errUnsafeReleaseRedirect
		}
		switch req.URL.Hostname() {
		case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			return nil
		}
		return errUnsafeReleaseRedirect
	}}
}

func validateOffer(o au.Offer, s diskState) error {
	if !attemptPattern.MatchString(o.AttemptID) || o.Release.Validate() != nil || !digestPattern.MatchString(o.Release.ManifestSHA256) || !digestPattern.MatchString(o.SourceDigest) || !digestPattern.MatchString(o.TargetDigest) || o.SourceVersion != s.Installed.Version || o.SourceDigest != s.Installed.SHA256 || o.TargetDigest == o.SourceDigest {
		return errors.New("offer does not match installed version")
	}
	if o.Release.Revision != au.SyncRevision || o.Release.QueueFormat != au.QueueFormat || o.Release.Compatibility != au.Compatibility || o.Release.MinUpdater <= 0 || o.Release.MinUpdater > au.SourceUpdaterRevision {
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

func prepare(ctx context.Context, c config, s diskState, o au.Offer) (string, error) {
	if err := validateOffer(o, s); err != nil {
		return "", err
	}
	if actual, err := digestFile(agentPath); err != nil || actual != o.SourceDigest {
		return "", errors.New("installed binary digest mismatch")
	}
	source, err := readReleaseSource(releaseSourcePath)
	if err != nil {
		return "", err
	}
	if source.Mode != "center" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
	}
	client := releaseClient(source)
	center, err := releaseCenter(ctx, c, source, setupClient())
	if err != nil {
		return "", err
	}
	release, err := au.DownloadReleaseFrom(ctx, client, c.ReleaseRepo, o.Release.Version, center, source)
	if err != nil {
		return "", fmt.Errorf("verify release: %w", err)
	}
	if !reflect.DeepEqual(release, o.Release) {
		return "", errors.New("signed release metadata mismatch")
	}
	if o.Rollback {
		previous := imagePath(o.TargetDigest)
		if actual, err := digestFile(previous); err != nil || actual != o.TargetDigest {
			return "", errors.New("previous binary digest mismatch")
		}
		return "local", copyBinary(previous, candidatePath, o.TargetDigest)
	}
	asset := release.Assets[runtime.GOARCH]
	url, err := source.AssetURL(center, c.ReleaseRepo, release.Version, au.AgentAsset(release.Version, runtime.GOARCH))
	if err != nil {
		return "", err
	}
	return source.Mode, downloadAsset(ctx, client, url, asset, candidatePath)
}

// Only network failures and transient HTTP responses are retried. Validation
// failures and local I/O failures cannot be repaired by changing sources.
func downloadAsset(ctx context.Context, client *http.Client, url string, asset au.Asset, destination string) error {
	for attempt := 0; ; attempt++ {
		retry, err := downloadAssetOnce(ctx, client, url, asset, destination)
		if err == nil || !retry || attempt == 2 || ctx.Err() != nil {
			return err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 200 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

type assetReader struct {
	io.Reader
	err error
}

func (r *assetReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}

func downloadAssetOnce(ctx context.Context, client *http.Client, url string, asset au.Asset, destination string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		var networkErr net.Error
		return !errors.Is(err, errUnsafeReleaseRedirect) && errors.As(err, &networkErr), err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		status := resp.StatusCode
		return status == http.StatusRequestTimeout || status == http.StatusTooManyRequests || status == http.StatusInternalServerError || status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout, fmt.Errorf("asset download status %d", status)
	}
	dir := filepath.Dir(destination)
	f, err := os.CreateTemp(dir, ".candidate-*")
	if err != nil {
		return false, err
	}
	name := f.Name()
	defer os.Remove(name)
	h := sha256.New()
	reader := &assetReader{Reader: resp.Body}
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(reader, asset.Size+1))
	retry := reader.err != nil || (err == nil && n < asset.Size)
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
		return retry, err
	}
	if err = os.Rename(name, destination); err != nil {
		return false, err
	}
	return false, syncDir(dir)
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

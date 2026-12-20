//go:build linux

package upgradehost

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	au "houfeng/internal/contracts/agentupgrade"
)

const (
	configDir          = "/etc/houfeng-agent-updater"
	stateDir           = "/var/lib/houfeng-agent-updater"
	runDir             = "/run/houfeng-agent-updater"
	socketPath         = runDir + "/control.sock"
	agentPath          = "/usr/local/bin/houfeng-agent"
	configPath         = configDir + "/config.json"
	releaseSourcePath  = configDir + "/release-source.json"
	statePath          = stateDir + "/state.json"
	candidatePath      = stateDir + "/candidate-agent"
	lockPath           = "/var/lib/houfeng-agent-updater.lock"
	decommissionMarker = "/var/lib/houfeng-agent-updater-decommission.json"
)

var (
	repoPattern    = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	versionPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(?:[-+][A-Za-z0-9.-]+)?$`)
	digestPattern  = regexp.MustCompile(`^[a-f0-9]{64}$`)
	attemptPattern = regexp.MustCompile(`^upa_[a-f0-9]{16}$`)
)

// Each verified image has its own root-owned slot. The current attempt never
// overwrites the committed predecessor before the new commit is durable.
func imagePath(digest string) string {
	return stateDir + "/image-" + digest
}

type config struct {
	FormatVersion  int    `json:"format_version"`
	CenterKey      string `json:"center_key"`
	CenterOrigin   string `json:"center_origin,omitempty"`
	HostPrivateKey string `json:"host_private_key"`
	ReleaseRepo    string `json:"release_repo"`
}

type installed struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
}

type diskState struct {
	FormatVersion int        `json:"format_version"`
	Installed     installed  `json:"installed"`
	Previous      *installed `json:"previous,omitempty"`
	// Pending is saved before touching the installed binary; it remains until a
	// local result has been recorded and is used by recovery after interruption.
	Pending  *pending        `json:"pending,omitempty"`
	Consumed map[string]bool `json:"consumed"`
	Last     json.RawMessage `json:"last,omitempty"`
}

type pending struct {
	Attempt       string          `json:"attempt"`
	Before        installed       `json:"before"`
	After         installed       `json:"after"`
	Offer         json.RawMessage `json:"offer"`
	Phase         string          `json:"phase"`
	ExpiresAt     int64           `json:"expires_at"`
	BootID        string          `json:"boot_id,omitempty"`
	RestartReason string          `json:"restart_reason,omitempty"`
	StartAfter    uint64          `json:"start_after,omitempty"`
}

func requireRoot() error {
	if os.Geteuid() != 0 {
		return errors.New("updater requires root")
	}
	return nil
}
func trustedParents() error {
	for _, path := range []string{"/etc", "/var", "/var/lib", "/run", "/usr", "/usr/local", "/usr/local/bin"} {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || st.Uid != 0 || info.Mode().Perm()&0022 != 0 {
			return fmt.Errorf("untrusted directory %s", path)
		}
	}
	return nil
}

func ensureRootDir(path string, mode os.FileMode) error {
	if err := os.Mkdir(path, mode); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return trustedRootDir(path)
}

func trustedRootDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || st.Uid != 0 || info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("untrusted directory %s", path)
	}
	return nil
}

func validateStorageDirs() error {
	if err := requireRoot(); err != nil {
		return err
	}
	if err := trustedParents(); err != nil {
		return err
	}
	if err := checkDecommissionMarker(); err != nil {
		return err
	}
	for _, path := range []string{configDir, stateDir} {
		if err := trustedRootDir(path); err != nil {
			return err
		}
	}
	return nil
}

func checkDecommissionMarker() error {
	if _, err := os.Lstat(decommissionMarker); err == nil {
		return errors.New("decommission interrupted; rerun houfeng-agent-updater-decommission decommission")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func readTrusted(path string, max int64) ([]byte, error) {
	return readTrustedFile(path, max, path == configPath)
}

func readTrustedFile(path string, max int64, private bool) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Uid != 0 || info.Mode().Perm()&0022 != 0 || (private && info.Mode().Perm()&0077 != 0) || info.Size() > max {
		return nil, fmt.Errorf("untrusted file %s", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("file too large: %s", path)
	}
	return data, nil
}

func durableWrite(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".updater-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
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
	if err = os.Rename(name, path); err != nil {
		return err
	}
	return syncDir(dir)
}

func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func writeJSON(path string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return durableWrite(path, append(b, '\n'), 0600)
}

func digestFile(path string) (string, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Uid != 0 || info.Mode().Perm()&0022 != 0 {
		return "", fmt.Errorf("untrusted binary %s", path)
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func load() (config, diskState, error) {
	var c config
	var s diskState
	if err := validateStorageDirs(); err != nil {
		return c, s, err
	}
	b, err := readTrusted(configPath, 16384)
	if err != nil {
		return c, s, err
	}
	if err = json.Unmarshal(b, &c); err != nil {
		return c, s, err
	}
	b, err = readTrusted(statePath, 2<<20)
	if err != nil {
		return c, s, err
	}
	if err = json.Unmarshal(b, &s); err != nil {
		return c, s, err
	}
	center, e1 := base64.RawURLEncoding.DecodeString(c.CenterKey)
	priv, e2 := base64.RawURLEncoding.DecodeString(c.HostPrivateKey)
	if c.FormatVersion != 1 || s.FormatVersion != 1 || (c.CenterKey != "" && (e1 != nil || len(center) != ed25519.PublicKeySize)) || (c.CenterKey == "" && !validCenterOrigin(c.CenterOrigin)) || (c.CenterOrigin != "" && !validCenterOrigin(c.CenterOrigin)) || e2 != nil || len(priv) != ed25519.PrivateKeySize || !repoPattern.MatchString(c.ReleaseRepo) || !versionPattern.MatchString(s.Installed.Version) || !digestPattern.MatchString(s.Installed.SHA256) || s.Consumed == nil {
		return c, s, errors.New("invalid updater configuration or state")
	}
	if s.Previous != nil && (!versionPattern.MatchString(s.Previous.Version) || !digestPattern.MatchString(s.Previous.SHA256)) {
		return c, s, errors.New("invalid previous agent state")
	}
	if p := s.Pending; p != nil && (p.Before != s.Installed || !versionPattern.MatchString(p.After.Version) || !digestPattern.MatchString(p.After.SHA256) || !attemptPattern.MatchString(p.Attempt) || !s.Consumed[p.Attempt]) {
		return c, s, errors.New("invalid pending agent state")
	}
	return c, s, nil
}

// Init pins the Center key, release repository, host identity and installed binary.
func Init(centerKey, repo, version, digest string) (string, error) {
	return initHost(centerKey, "", repo, version, digest)
}

// InitHTTPS derives the Center origin from the root-owned Agent configuration.
func InitHTTPS(repo, version, digest string) (string, error) {
	origin, err := agentCenterOrigin()
	if err != nil {
		return "", err
	}
	return initHost("", origin, repo, version, digest)
}

func initHost(centerKey, centerOrigin, repo, version, digest string) (string, error) {
	if err := requireRoot(); err != nil {
		return "", err
	}
	if err := trustedParents(); err != nil {
		return "", err
	}
	if centerOrigin == "" {
		key, err := base64.RawURLEncoding.DecodeString(centerKey)
		if err != nil || len(key) != ed25519.PublicKeySize || base64.RawURLEncoding.EncodeToString(key) != centerKey {
			return "", errors.New("invalid Center public key")
		}
	} else if !validCenterOrigin(centerOrigin) || centerKey != "" {
		return "", errors.New("invalid Center origin")
	}
	if !repoPattern.MatchString(repo) || strings.Contains(repo, "..") || !versionPattern.MatchString(version) || !digestPattern.MatchString(digest) {
		return "", errors.New("invalid release repository, version or digest")
	}
	if _, err := au.AssetURL(repo, "v0.0.0", au.MetadataName); err != nil {
		return "", err
	}
	lock, err := lockState()
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := checkDecommissionMarker(); err != nil {
		return "", err
	}
	for _, p := range []string{configDir, stateDir} {
		if err := ensureRootDir(p, 0700); err != nil {
			return "", err
		}
	}
	actual, err := digestFile(agentPath)
	if err != nil {
		return "", err
	}
	if actual != digest {
		return "", errors.New("installed agent digest mismatch")
	}
	if _, err := os.Lstat(configPath); err == nil {
		c, s, err := load()
		if err != nil {
			return "", err
		}
		if (centerOrigin == "" && c.CenterKey != centerKey) || c.CenterOrigin != centerOrigin || c.ReleaseRepo != repo || s.Installed.Version != version || s.Installed.SHA256 != digest || s.Pending != nil {
			return "", errors.New("existing updater identity or baseline differs")
		}
		priv, _ := base64.RawURLEncoding.DecodeString(c.HostPrivateKey)
		return base64.RawURLEncoding.EncodeToString(ed25519.PrivateKey(priv).Public().(ed25519.PublicKey)), nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if b, e := readTrusted(statePath, 2<<20); e == nil {
		var s diskState
		if json.Unmarshal(b, &s) != nil || s.FormatVersion != 1 || s.Installed != (installed{Version: version, SHA256: digest}) || s.Pending != nil || s.Previous != nil || s.Consumed == nil || len(s.Consumed) != 0 || len(s.Last) != 0 {
			return "", errors.New("existing updater state differs")
		}
	} else if errors.Is(e, os.ErrNotExist) {
		if err = writeJSON(statePath, diskState{FormatVersion: 1, Installed: installed{Version: version, SHA256: digest}, Consumed: map[string]bool{}}); err != nil {
			return "", err
		}
	} else {
		return "", e
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	if err = writeJSON(configPath, config{FormatVersion: 1, CenterKey: centerKey, CenterOrigin: centerOrigin, HostPrivateKey: base64.RawURLEncoding.EncodeToString(priv), ReleaseRepo: repo}); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(pub), nil
}

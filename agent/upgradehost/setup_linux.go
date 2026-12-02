//go:build linux

package upgradehost

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

const setupPrefix = "setup-grant-"

func validCenterOrigin(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || u.RawPath != "" {
		return false
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return !strings.ContainsAny(u.Path, "\\\r\n")
}

// CheckCenterURL validates the same HTTPS endpoint accepted by managed setup.
func CheckCenterURL(raw string, fromAgent bool) error {
	if fromAgent {
		_, err := agentCenterOrigin()
		return err
	}
	if !validCenterOrigin(strings.TrimRight(raw, "/")) {
		return errors.New("online setup requires a valid HTTPS Center URL")
	}
	return nil
}

func agentCenterOrigin() (string, error) {
	if err := requireRoot(); err != nil {
		return "", err
	}
	if err := trustedParents(); err != nil {
		return "", err
	}
	if err := trustedRootDir("/etc/houfeng-agent"); err != nil {
		return "", err
	}
	data, err := readTrusted("/etc/houfeng-agent/agent.env", 16384)
	if err != nil {
		return "", err
	}
	var value string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "HOUFENG_AGENT_SERVER_URL=") {
			if value != "" {
				return "", errors.New("ambiguous Center URL")
			}
			value = strings.TrimPrefix(line, "HOUFENG_AGENT_SERVER_URL=")
		}
	}
	value = strings.TrimSuffix(value, "/")
	if !validCenterOrigin(value) {
		return "", errors.New("online setup requires an HTTPS Center origin")
	}
	return value, nil
}

// InstalledVersion reads the trusted durable baseline before the installer
// independently verifies its release manifest and the installed binary.
func InstalledVersion() (string, error) {
	if err := requireRoot(); err != nil {
		return "", err
	}
	if err := trustedParents(); err != nil {
		return "", err
	}
	_, s, err := load()
	if err != nil {
		return "", err
	}
	if s.Pending != nil || !au.ValidVersion(s.Installed.Version) {
		return "", errors.New("existing updater baseline is not available")
	}
	return s.Installed.Version, nil
}

// CheckSetup confirms that a repeated installer command targets the same helper.
func CheckSetup(repo, version, digest, pin string, allowPinned bool) error {
	c, s, err := load()
	if err != nil {
		return err
	}
	if c.CenterOrigin != "" {
		origin, err := agentCenterOrigin()
		if err != nil {
			return err
		}
		if pin != "" || c.CenterOrigin != origin {
			return errors.New("existing updater Center differs")
		}
	} else if pin != "" && c.CenterKey != pin {
		return errors.New("existing updater Center pin differs")
	} else if pin == "" {
		if !allowPinned {
			return errors.New("existing updater Center pin differs")
		}
		origin, err := agentCenterOrigin()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err = verifyPinnedCenter(ctx, setupClient(), origin, c.CenterKey)
		cancel()
		if err != nil {
			return err
		}
	}
	actual, err := digestFile(agentPath)
	if err != nil {
		return err
	}
	if c.ReleaseRepo != repo || s.Installed != (installed{Version: version, SHA256: digest}) || s.Pending != nil || actual != digest {
		return errors.New("existing updater identity or baseline differs")
	}
	return nil
}

// QueueSetup persists a secret read from stdin after the installation is ready.
// Distinct filenames prevent completion of an old grant deleting a newer grant.
func QueueSetup(r io.Reader) error {
	c, _, err := load()
	if err != nil {
		return err
	}
	if c.CenterOrigin == "" {
		if _, err := agentCenterOrigin(); err != nil {
			return err
		}
	}
	b, err := io.ReadAll(io.LimitReader(r, 8193))
	if err != nil {
		return err
	}
	grant := strings.TrimSuffix(string(b), "\n")
	if len(grant) == 0 || len(grant) > 8192 || strings.ContainsAny(grant, "\r\n \t") {
		return errors.New("invalid setup grant")
	}
	sum := sha256.Sum256([]byte(grant))
	return durableWrite(filepath.Join(configDir, setupPrefix+hex.EncodeToString(sum[:])), []byte(grant), 0600)
}

func setupClient() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func fetchCenterKey(ctx context.Context, client *http.Client, origin string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/agent/upgrade-key", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("Center key unavailable")
	}
	var body struct {
		CenterPublicKey string `json:"center_public_key"`
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, 16385))
	if err := dec.Decode(&body); err != nil {
		return "", err
	}
	key, err := base64.RawURLEncoding.Strict().DecodeString(body.CenterPublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize || base64.RawURLEncoding.EncodeToString(key) != body.CenterPublicKey {
		return "", errors.New("invalid Center public key")
	}
	return body.CenterPublicKey, nil
}

func verifyPinnedCenter(ctx context.Context, client *http.Client, origin, pin string) error {
	key, err := fetchCenterKey(ctx, client, origin)
	if err != nil || key != pin {
		return errors.New("HTTPS Center does not match existing pin")
	}
	return nil
}

func submitSetup(ctx context.Context, client *http.Client, origin, grant, token string, binding au.LocalAuthority, proof au.SignedHostReport) (int, error) {
	body, err := json.Marshal(struct {
		Grant   string              `json:"grant"`
		Binding au.LocalAuthority   `json:"binding"`
		Proof   au.SignedHostReport `json:"proof"`
	}{grant, binding, proof})
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/api/agent/upgrade-setup", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}

// Read the configured Agent credential file, using no-follow and checking its owner.
func setupToken(binding au.LocalAuthority) (string, error) {
	if err := trustedRootDir("/etc/houfeng-agent"); err != nil {
		return "", err
	}
	env, err := readTrusted("/etc/houfeng-agent/agent.env", 16384)
	if err != nil {
		return "", err
	}
	var tokenPath string
	for _, line := range strings.Split(string(env), "\n") {
		if strings.HasPrefix(line, "HOUFENG_AGENT_TOKEN_FILE=") {
			if tokenPath != "" {
				return "", errors.New("ambiguous Agent token file")
			}
			tokenPath = strings.TrimSpace(strings.TrimPrefix(line, "HOUFENG_AGENT_TOKEN_FILE="))
		}
	}
	if !filepath.IsAbs(tokenPath) || filepath.Clean(tokenPath) != tokenPath {
		return "", errors.New("invalid Agent token file")
	}
	u, err := user.Lookup("houfeng-agent")
	if err != nil {
		return "", err
	}
	uid, err := strconv.Atoi(u.Uid)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(tokenPath, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || int(st.Uid) != uid || info.Size() > 16384 || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("untrusted Agent token")
	}
	var cred struct {
		Instance string `json:"monitoring_instance_id"`
		Legacy   string `json:"node_id"`
		Token    string `json:"sync_token"`
	}
	if err := json.NewDecoder(io.LimitReader(f, 16385)).Decode(&cred); err != nil {
		return "", err
	}
	if cred.Instance == "" {
		cred.Instance = cred.Legacy
	}
	parts := strings.SplitN(cred.Token, ".", 2)
	if cred.Instance != binding.InstanceID || len(parts) != 2 || parts[0] != binding.SessionID || parts[1] == "" || strings.ContainsAny(cred.Token, " \t\r\n") {
		return "", errors.New("Agent token does not match local authority")
	}
	return cred.Token, nil
}

func (h *host) setupOnce(ctx context.Context, client *http.Client) {
	entries, err := os.ReadDir(configDir)
	if err != nil {
		return
	}
	hasGrant := false
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), setupPrefix) && digestPattern.MatchString(strings.TrimPrefix(entry.Name(), setupPrefix)) {
			hasGrant = true
			break
		}
	}
	if !hasGrant {
		return
	}
	origin := h.cfg.CenterOrigin
	if origin == "" {
		origin, err = agentCenterOrigin()
		if err != nil {
			return
		}
		if err := verifyPinnedCenter(ctx, client, origin, h.cfg.CenterKey); err != nil {
			return
		}
	}
	h.mu.Lock()
	digest := h.state.Installed.SHA256
	h.mu.Unlock()
	binding, err := readLocalAuthority(ctx, digest)
	if err != nil {
		return
	}
	token, err := setupToken(binding)
	if err != nil {
		return
	}
	// The grant and Agent credentials remain local until the origin is verified.
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, setupPrefix) || !digestPattern.MatchString(strings.TrimPrefix(name, setupPrefix)) {
			continue
		}
		path := filepath.Join(configDir, name)
		b, err := readTrusted(path, 8192)
		if err != nil {
			continue
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != strings.TrimPrefix(name, setupPrefix) {
			continue
		}
		h.mu.Lock()
		body := h.base()
		h.mu.Unlock()
		challenge := sha256.Sum256([]byte(string(b) + "\n" + binding.InstanceID + "\n" + binding.SessionID + "\n" + binding.ProducerID))
		body.Challenge = "houfeng-upgrade-setup:" + hex.EncodeToString(challenge[:])
		proof := au.SignHostReport(h.private, body)
		status, err := submitSetup(ctx, client, origin, string(b), token, binding, proof)
		if err == nil && (status == http.StatusNoContent || status == http.StatusForbidden) {
			if os.Remove(path) == nil {
				_ = syncDir(configDir)
			}
		}
	}
}

func (h *host) runSetup(ctx context.Context) {
	client := setupClient()
	for {
		h.setupOnce(ctx, client)
		timer := time.NewTimer(10 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

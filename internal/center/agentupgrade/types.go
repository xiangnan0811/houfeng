package agentupgrade

import (
	"context"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"houfeng/internal/center/releasecache"
	au "houfeng/internal/contracts/agentupgrade"
)

var (
	ErrUnavailable   = errors.New("agent upgrade unavailable")
	ErrReleaseLookup = errors.New("agent release lookup failed")
	ErrInvalid       = errors.New("invalid agent upgrade request")
	ErrConflict      = errors.New("agent upgrade conflict")
	ErrNotFound      = errors.New("agent upgrade not found")
)

type Service struct {
	db              *pgxpool.Pool
	key             ed25519.PrivateKey
	repo            string
	client          *http.Client
	cache           *releasecache.Cache
	loadRelease     func(context.Context, string) (au.Release, error)
	now             func() time.Time
	verifySyncToken func(storedHash, token string) bool
}

// New preserves a configured legacy signing key and otherwise derives one from the session key.
func New(db *pgxpool.Pool, keyFile, repo string, sessionKey ...[]byte) (*Service, error) {
	s := &Service{db: db, repo: strings.TrimSpace(repo), client: &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil || req.URL.Port() != "" {
			return errors.New("unsafe release redirect")
		}
		switch req.URL.Hostname() {
		case "github.com", "api.github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			return nil
		}
		return errors.New("unsafe release redirect host")
	}}, now: func() time.Time { return time.Now().UTC() }}
	if s.repo == "" {
		s.repo = "xiangnan0811/houfeng"
	}
	if _, err := au.AssetURL(s.repo, "v1.0.0", au.MetadataName); err != nil {
		return nil, fmt.Errorf("invalid agent release repository: %w", err)
	}
	s.cache = releasecache.New("/var/lib/houfeng/agent-release-cache", s.repo, s.client)
	s.loadRelease = s.cache.Release
	if strings.TrimSpace(keyFile) == "" {
		if len(sessionKey) == 0 || len(sessionKey[0]) < 32 {
			return s, nil
		}
		seed, err := hkdf.Key(sha256.New, sessionKey[0], nil, "houfeng/agent-upgrade/signing/v1", ed25519.SeedSize)
		if err != nil {
			return nil, err
		}
		s.key = ed25519.NewKeyFromSeed(seed)
		return s, nil
	}
	data, err := os.ReadFile(keyFile)
	if err != nil {
		return nil, fmt.Errorf("read agent upgrade signing key: %w", err)
	}
	decoded, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil {
		return nil, fmt.Errorf("decode agent upgrade signing key: %w", err)
	}
	switch len(decoded) {
	case ed25519.SeedSize:
		s.key = ed25519.NewKeyFromSeed(decoded)
	case ed25519.PrivateKeySize:
		s.key = ed25519.NewKeyFromSeed(decoded[:ed25519.SeedSize])
		if !s.key.Equal(ed25519.PrivateKey(decoded)) {
			return nil, errors.New("inconsistent agent upgrade signing key")
		}
	default:
		return nil, errors.New("agent upgrade signing key must be rawurl-encoded Ed25519 seed or private key")
	}
	return s, nil
}

// ReleaseCache serves the same verified artifacts used for exact version lookups.
func (s *Service) ReleaseCache() *releasecache.Cache { return s.cache }

// SetSyncTokenVerifier supplies the same session token verification used by sync.
func (s *Service) SetSyncTokenVerifier(verify func(storedHash, token string) bool) {
	s.verifySyncToken = verify
}

func (s *Service) enabled() bool {
	return s != nil && len(s.key) == ed25519.PrivateKeySize && s.db != nil
}
func (s *Service) PublicKey() string {
	if s == nil || len(s.key) != ed25519.PrivateKeySize {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(s.key.Public().(ed25519.PublicKey))
}
func (s *Service) Release(ctx context.Context, version string) (au.Release, error) {
	if !s.enabled() {
		return au.Release{}, ErrUnavailable
	}
	if !au.ValidVersion(version) {
		return au.Release{}, ErrInvalid
	}
	r, err := s.loadRelease(ctx, version)
	if err != nil {
		return au.Release{}, fmt.Errorf("%w: %v", ErrReleaseLookup, err)
	}
	return r, nil
}

type Selection struct {
	InstanceIDs []string `json:"instance_ids"`
	Version     string   `json:"version"`
	CanaryIDs   []string `json:"canary_ids"`
	WaveSize    int      `json:"wave_size"`
}
type CreateInput struct {
	Selection
	PreviewDigest string `json:"preview_digest"`
}
type Target struct {
	InstanceID                string            `json:"instance_id"`
	Name                      string            `json:"name"`
	CurrentVersion            string            `json:"current_version"`
	Arch                      string            `json:"arch"`
	TargetDigest              string            `json:"target_digest"`
	RollbackVersion           string            `json:"rollback_version"`
	Eligible                  bool              `json:"eligible"`
	Reason                    string            `json:"reason"`
	Wave                      int               `json:"wave"`
	State                     string            `json:"state,omitempty"`
	AttemptID                 string            `json:"attempt_id,omitempty"`
	LiveSequence              int64             `json:"live_sequence,omitempty"`
	BatchSequence             int64             `json:"batch_sequence,omitempty"`
	ConfirmedAt               *time.Time        `json:"confirmed_at,omitempty"`
	ObservedVersion           string            `json:"observed_version"`
	AllowedActions            []string          `json:"allowed_actions"`
	ActionRequiresReason      []string          `json:"action_requires_reason"`
	ActionReasons             map[string]string `json:"action_reasons"`
	ExceptionAuthorized       bool              `json:"exception_authorized"`
	RollbackReady             bool              `json:"rollback_ready"`
	Attempts                  []Attempt         `json:"attempts"`
	AttemptsTruncated         bool              `json:"attempts_truncated"`
	VPSID                     string            `json:"-"`
	HostPublicKey             string            `json:"-"`
	SourceDigest              string            `json:"-"`
	authorityCurrent          bool
	rollbackSourceUnsupported bool
}
type Attempt struct {
	ID          string          `json:"id"`
	State       string          `json:"state"`
	Outcome     string          `json:"outcome"`
	CreatedAt   time.Time       `json:"created_at"`
	CompletedAt *time.Time      `json:"completed_at,omitempty"`
	Evidence    json.RawMessage `json:"evidence,omitempty"`
}
type Preview struct {
	Digest    string   `json:"digest"`
	Version   string   `json:"version"`
	CanaryIDs []string `json:"canary_ids"`
	WaveSize  int      `json:"wave_size"`
	Targets   []Target `json:"targets"`
}
type Audit struct {
	At         time.Time `json:"at"`
	Actor      string    `json:"actor"`
	Action     string    `json:"action"`
	InstanceID string    `json:"instance_id,omitempty"`
	Reason     string    `json:"reason,omitempty"`
	TargetID   string    `json:"target_id,omitempty"`
	AttemptID  string    `json:"attempt_id,omitempty"`
}
type Batch struct {
	ID                   string            `json:"id"`
	Version              string            `json:"version"`
	State                string            `json:"state"`
	Revision             int64             `json:"revision"`
	Wave                 int               `json:"wave"`
	WaveSize             int               `json:"wave_size"`
	CreatedAt            time.Time         `json:"created_at"`
	RollbackSourceID     string            `json:"rollback_source_id,omitempty"`
	AllowedActions       []string          `json:"allowed_actions"`
	ActionRequiresReason []string          `json:"action_requires_reason"`
	ActionReasons        map[string]string `json:"action_reasons"`
	Targets              []Target          `json:"targets"`
	Audit                []Audit           `json:"audit"`
}
type Action struct {
	Action     string `json:"action"`
	Revision   int64  `json:"revision"`
	InstanceID string `json:"instance_id,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type SyncInput struct {
	InstanceID, SessionID, ProducerID   string
	LiveSequence, BatchSequence         int64
	BatchDigest, SampleVersion          string
	FreshLive, RecordedSample, Eligible bool
	Report                              *au.SignedHostReport
}

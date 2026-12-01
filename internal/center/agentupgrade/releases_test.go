package agentupgrade

import (
	"context"
	"crypto/ed25519"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	au "houfeng/internal/contracts/agentupgrade"
)

type releaseTransport func(*http.Request) (*http.Response, error)

func (f releaseTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestAgentUpgradeCatalogFailureStillAllowsExactLookup(t *testing.T) {
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	want := au.Release{Version: "v1.2.3"}
	s := &Service{db: &pgxpool.Pool{}, key: key, repo: "owner/repo", now: time.Now, client: &http.Client{Transport: releaseTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("catalog offline") })}, loadRelease: func(_ context.Context, version string) (au.Release, error) {
		if version == want.Version {
			return want, nil
		}
		return au.Release{}, errors.New("missing metadata")
	}}
	if _, err = s.Releases(context.Background(), ""); !errors.Is(err, ErrReleaseLookup) {
		t.Fatalf("catalog failure = %v", err)
	}
	result, err := s.Releases(context.Background(), want.Version)
	if err != nil || len(result.Releases) != 1 || result.Releases[0].Version != want.Version {
		t.Fatalf("exact release lookup: %+v, %v", result, err)
	}
	if _, err = s.Releases(context.Background(), "v1.2.4"); !errors.Is(err, ErrReleaseLookup) {
		t.Fatalf("missing metadata = %v", err)
	}
}

package agentupgrade

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	au "houfeng/internal/contracts/agentupgrade"
)

type Releases struct {
	CenterPublicKey string       `json:"center_public_key"`
	Releases        []au.Release `json:"releases"`
}

func (s *Service) Releases(ctx context.Context, version string) (Releases, error) {
	if !s.enabled() {
		return Releases{}, ErrUnavailable
	}
	if version == "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.github.com/repos/"+s.repo+"/releases/latest", nil)
		if err != nil {
			return Releases{}, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		resp, err := s.client.Do(req)
		if err != nil {
			return Releases{}, fmt.Errorf("%w: %v", ErrReleaseLookup, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return Releases{}, fmt.Errorf("%w: HTTP %d", ErrReleaseLookup, resp.StatusCode)
		}
		var listing struct {
			Tag        string `json:"tag_name"`
			Draft      bool   `json:"draft"`
			Prerelease bool   `json:"prerelease"`
		}
		if err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&listing); err != nil {
			return Releases{}, fmt.Errorf("%w: invalid catalog", ErrReleaseLookup)
		}
		if listing.Draft || listing.Prerelease || listing.Tag == "" {
			return Releases{}, ErrReleaseLookup
		}
		version = listing.Tag
	}
	r, err := s.Release(ctx, version)
	if err != nil {
		return Releases{}, err
	}
	return Releases{CenterPublicKey: s.PublicKey(), Releases: []au.Release{r}}, nil
}

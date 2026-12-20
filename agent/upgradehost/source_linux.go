//go:build linux

package upgradehost

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"

	au "houfeng/internal/contracts/agentupgrade"
)

// The sidecar is consulted only when preparing a new offer. Recovery uses the
// existing durable transaction and does not depend on release availability.
func readReleaseSource(path string) (au.ReleaseSource, error) {
	data, err := readTrustedFile(path, 4096, true)
	if errors.Is(err, os.ErrNotExist) {
		return au.ReleaseSource{Mode: "direct"}, nil
	}
	if err != nil {
		return au.ReleaseSource{}, err
	}
	return parseReleaseSource(data)
}

func parseReleaseSource(data []byte) (au.ReleaseSource, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return au.ReleaseSource{}, errors.New("invalid release source configuration")
	}
	var source au.ReleaseSource
	seen := make(map[string]bool, 2)
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return au.ReleaseSource{}, errors.New("invalid release source configuration")
		}
		key, ok := token.(string)
		if !ok || seen[key] {
			return au.ReleaseSource{}, errors.New("invalid release source configuration")
		}
		seen[key] = true
		switch key {
		case "mode":
			err = dec.Decode(&source.Mode)
		case "proxy":
			err = dec.Decode(&source.Proxy)
		default:
			return au.ReleaseSource{}, errors.New("invalid release source configuration")
		}
		if err != nil {
			return au.ReleaseSource{}, errors.New("invalid release source configuration")
		}
	}
	if _, err := dec.Token(); err != nil {
		return au.ReleaseSource{}, errors.New("invalid release source configuration")
	}
	if err := dec.Decode(&token); err != io.EOF || !seen["mode"] || source.Mode == "" || (source.Mode == "proxy") != seen["proxy"] {
		return au.ReleaseSource{}, errors.New("invalid release source configuration")
	}
	source, err = source.Normalize()
	if err != nil {
		return au.ReleaseSource{}, fmt.Errorf("invalid release source configuration: %w", err)
	}
	return source, nil
}

// resolveOfferSource obtains policy directly from the configured Center. The
// Agent's configuration can locate a legacy pinned Center, but cannot select a
// release URL without first matching the pinned key.
func resolveOfferSource(ctx context.Context, c config, o au.Offer, private ed25519.PrivateKey, public string, client *http.Client, originFromAgent func() (string, error), authority func(context.Context, string) (au.LocalAuthority, error), local func() (au.ReleaseSource, error)) (au.ReleaseSource, string, error) {
	var empty au.ReleaseSource
	origin := c.CenterOrigin
	var err error
	if origin == "" {
		origin, err = originFromAgent()
		if err != nil {
			return empty, "", err
		}
		if c.CenterKey == "" {
			return empty, "", errors.New("Center pin unavailable")
		}
	}
	if !validCenterOrigin(origin) {
		return empty, "", errors.New("invalid Center origin")
	}
	// The policy request and the key check must never follow redirects.
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if c.CenterKey != "" {
		if err := verifyPinnedCenter(ctx, &noRedirect, origin, c.CenterKey); err != nil {
			return empty, "", err
		}
	}
	binding, err := authority(ctx, o.SourceDigest)
	if err != nil {
		return empty, "", err
	}
	proof := au.SignHostReport(private, au.HostReport{PublicKey: public, AttemptID: o.AttemptID, Challenge: au.SourceChallenge(binding, o.AttemptID), UpdaterRevision: au.SourceUpdaterRevision})
	body, err := json.Marshal(au.SourceRequest{Binding: binding, Proof: proof})
	if err != nil {
		return empty, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+au.SourcePath, bytes.NewReader(body))
	if err != nil {
		return empty, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := noRedirect.Do(req)
	if err != nil {
		return empty, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return empty, "", errors.New("Center release source unavailable")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4097))
	if err != nil || len(data) > 4096 {
		return empty, "", errors.New("invalid Center release source response")
	}
	source, isLocal, err := parseSourceResponse(data)
	if err != nil {
		return empty, "", err
	}
	if isLocal {
		source, err = local()
		if err != nil {
			return empty, "", err
		}
	}
	return source, origin, nil
}

func parseSourceResponse(data []byte) (au.ReleaseSource, bool, error) {
	invalid := errors.New("invalid Center release source response")
	dec := json.NewDecoder(bytes.NewReader(data))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') || !dec.More() {
		return au.ReleaseSource{}, false, invalid
	}
	token, err = dec.Token()
	if err != nil || token != "source" {
		return au.ReleaseSource{}, false, invalid
	}
	var raw json.RawMessage
	if err = dec.Decode(&raw); err != nil || dec.More() {
		return au.ReleaseSource{}, false, invalid
	}
	if _, err = dec.Token(); err != nil {
		return au.ReleaseSource{}, false, invalid
	}
	if err = dec.Decode(&token); err != io.EOF {
		return au.ReleaseSource{}, false, invalid
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return au.ReleaseSource{}, true, nil
	}
	source, err := parseReleaseSource(raw)
	if err != nil {
		return au.ReleaseSource{}, false, invalid
	}
	return source, false, nil
}

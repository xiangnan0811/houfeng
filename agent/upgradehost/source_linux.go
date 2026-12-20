//go:build linux

package upgradehost

import (
	"bytes"
	"context"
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

func releaseCenter(ctx context.Context, c config, source au.ReleaseSource, client *http.Client) (string, error) {
	return resolveReleaseCenter(ctx, c, source, client, agentCenterOrigin)
}

func resolveReleaseCenter(ctx context.Context, c config, source au.ReleaseSource, client *http.Client, originFromAgent func() (string, error)) (string, error) {
	if source.Mode != "center" {
		return "", nil
	}
	if c.CenterOrigin != "" {
		return c.CenterOrigin, nil
	}
	origin, err := originFromAgent()
	if err != nil {
		return "", err
	}
	if err := verifyPinnedCenter(ctx, client, origin, c.CenterKey); err != nil {
		return "", err
	}
	return origin, nil
}

package agentupgrade

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestReleaseSourcePaths(t *testing.T) {
	const direct = "https://github.com/owner/repo/releases/download/v1.42.0/"
	for _, tc := range []struct {
		source ReleaseSource
		prefix string
	}{
		{ReleaseSource{}, direct},
		{ReleaseSource{Mode: "direct"}, direct},
		{ReleaseSource{Mode: "center"}, "https://[::1]:8443/base/api/agent/releases/v1.42.0/"},
		{ReleaseSource{Mode: "proxy", Proxy: "https://cdn.example:9443/files///"}, "https://cdn.example:9443/files/" + direct},
	} {
		for _, name := range []string{ManifestName, SignatureName, MetadataName, "houfeng-agent_v1.42.0_linux_amd64", "houfeng-agent_v1.42.0_linux_arm64", "houfeng-agent-updater_v1.42.0_linux_arm64"} {
			got, err := tc.source.AssetURL("https://[::1]:8443/base/", "owner/repo", "v1.42.0", name)
			if err != nil || got != tc.prefix+name {
				t.Fatalf("%s: %s, %v", tc.source.Mode, got, err)
			}
		}
	}
}

func TestReleaseSourceRefusesAmbiguousInputs(t *testing.T) {
	for _, proxy := range []string{"", "http://proxy", "https://u:p@proxy", "https://proxy:0", "https://proxy:65536", "https://proxy?", "https://proxy#", "https://proxy/..", "https://proxy/%2f", "https://proxy/a//b", "https://proxy/https://github.com/", "https://proxy/github.com", "https://proxy\n", "https://-proxy", "https://proxy/a b", "https://256.1.1.1", "https://127.00.0.1", "https://127.1"} {
		if _, err := (ReleaseSource{Mode: "proxy", Proxy: proxy}).Normalize(); err == nil {
			t.Errorf("accepted %q", proxy)
		}
	}
	for _, s := range []ReleaseSource{{Mode: "unknown"}, {Mode: "center", Proxy: "https://cdn"}, {Proxy: "https://cdn"}} {
		if _, err := s.Normalize(); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
	s := ReleaseSource{Mode: "center"}
	for _, v := range [][4]string{
		{"http://host", "owner/repo", "v1.42.0", ManifestName},
		{"https://host", "../repo", "v1.42.0", ManifestName},
		{"https://host", "owner/repo", "latest", ManifestName},
		{"https://host", "owner/repo", "v1.42.0", "other"},
	} {
		if _, err := s.AssetURL(v[0], v[1], v[2], v[3]); err == nil {
			t.Errorf("accepted %q", v)
		}
	}
}

type metadataTransport func(*http.Request) (*http.Response, error)

func (f metadataTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMetadataRetryStaysOnSelectedSource(t *testing.T) {
	var paths []string
	client := &http.Client{Transport: metadataTransport(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.String())
		if len(r.Header) != 0 {
			t.Fatal("unexpected headers in uncredentialed download")
		}
		status := 503
		if len(paths) == 2 {
			status = 200
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("data"))}, nil
	})}
	_, err := DownloadReleaseFrom(t.Context(), client, "owner/repo", "v1.42.0", "https://center", ReleaseSource{Mode: "center"})
	if err == nil || len(paths) != 4 {
		t.Fatalf("%v, requests %v", err, paths)
	}
	for i, name := range []string{ManifestName, ManifestName, SignatureName, SignatureName} {
		if paths[i] != "https://center/api/agent/releases/v1.42.0/"+name {
			t.Fatal(paths)
		}
	}
}

//go:build linux

package upgradehost

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	au "houfeng/internal/contracts/agentupgrade"
)

func TestColdCenterFillPrecedesTransfer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := releaseClient(au.ReleaseSource{Mode: "center"})
		client.Transport = coldCenterTransport{}
		res, err := client.Get("https://center.example/api/agent/releases/v1.42.0/sha256sums.txt")
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	})
}

type coldCenterTransport struct{}

func (coldCenterTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	select {
	case <-time.After(4 * time.Minute):
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
}

func TestReleaseSourceConfiguration(t *testing.T) {
	source, err := readReleaseSource(filepath.Join(t.TempDir(), "absent"))
	if err != nil || source.Mode != "direct" {
		t.Fatalf("missing source: %+v, %v", source, err)
	}
	cases := []struct {
		input, mode, proxy string
		valid              bool
	}{
		{`{"mode":"direct"}`, "direct", "", true},
		{`{"mode":"center"}`, "center", "", true},
		{`{"mode":"proxy","proxy":"https://proxy.example/path/"}`, "proxy", "https://proxy.example/path", true},
		{`{}`, "", "", false},
		{`null`, "", "", false},
		{`{"mode":"direct","mode":"center"}`, "", "", false},
		{`{"mode":"center","proxy":""}`, "", "", false},
		{`{"mode":"proxy"}`, "", "", false},
		{`{"mode":"proxy","proxy":"https://user:secret@proxy.example"}`, "", "", false},
		{`{"mode":"center","unknown":true}`, "", "", false},
		{`{"mode":"direct"} {}`, "", "", false},
		{`{"mode":"direct"`, "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			got, err := parseReleaseSource([]byte(tc.input))
			if (err == nil) != tc.valid || (tc.valid && (got.Mode != tc.mode || got.Proxy != tc.proxy)) {
				t.Fatalf("source %+v, error %v", got, err)
			}
		})
	}
}

func TestReleaseSourceFileMustBePrivateAndRegular(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("trusted updater files are root-owned")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "source.json")
	if err := os.WriteFile(path, []byte(`{"mode":"center"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if source, err := readReleaseSource(path); err != nil || source.Mode != "center" {
		t.Fatalf("trusted source %+v, %v", source, err)
	}
	if err := os.WriteFile(path, []byte(`{"mode":`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readReleaseSource(path); err == nil {
		t.Fatal("damaged source accepted")
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	if _, err := readReleaseSource(path); err == nil {
		t.Fatal("group-readable source accepted")
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readReleaseSource(link); err == nil {
		t.Fatal("symlink source accepted")
	}
}

func TestOfferSourceUsesTrustedCenterAndSignedAuthority(t *testing.T) {
	h, _, offer := testHost(t)
	centerKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	binding := au.LocalAuthority{InstanceID: "instance", SessionID: "session", ProducerID: "producer"}
	var response atomic.Value
	response.Store(`{"source":{"mode":"proxy","proxy":"https://proxy.example/releases/"}}`)
	var status, postCalls atomic.Int32
	status.Store(http.StatusOK)
	var localCalls int
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/prefix/api/agent/upgrade-key":
			_ = json.NewEncoder(w).Encode(map[string]string{"center_public_key": base64.RawURLEncoding.EncodeToString(centerKey)})
		case "/prefix" + au.SourcePath:
			postCalls.Add(1)
			if r.Method != http.MethodPost || r.Header.Get("Authorization") != "" {
				t.Errorf("unexpected policy request: %s authorization=%q", r.Method, r.Header.Get("Authorization"))
			}
			var request au.SourceRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				return
			}
			public, _ := base64.RawURLEncoding.DecodeString(h.public)
			if request.Binding != binding || !au.VerifyHostReport(ed25519.PublicKey(public), request.Proof) || request.Proof.Body.PublicKey != h.public || request.Proof.Body.AttemptID != offer.AttemptID || request.Proof.Body.Challenge != au.SourceChallenge(binding, offer.AttemptID) || request.Proof.Body.UpdaterRevision < au.SourceUpdaterRevision {
				t.Errorf("invalid policy proof: %+v", request)
			}
			w.WriteHeader(int(status.Load()))
			_, _ = w.Write([]byte(response.Load().(string)))
		default:
			t.Errorf("unexpected Center path %q", r.URL.Path)
		}
	}))
	defer server.Close()
	origin := server.URL + "/prefix"
	fromAgent := func() (string, error) { return origin, nil }
	local := func() (au.ReleaseSource, error) { localCalls++; return au.ReleaseSource{Mode: "direct"}, nil }
	authority := func(_ context.Context, digest string) (au.LocalAuthority, error) {
		if digest != offer.SourceDigest {
			t.Errorf("wrong authority digest %q", digest)
		}
		return binding, nil
	}
	c := config{CenterKey: base64.RawURLEncoding.EncodeToString(centerKey)}
	lookup := func() (au.ReleaseSource, string, error) {
		return resolveOfferSource(context.Background(), c, offer, h.private, h.public, server.Client(), fromAgent, authority, local)
	}
	got, selectedOrigin, err := lookup()
	if err != nil || got.Mode != "proxy" || got.Proxy != "https://proxy.example/releases" || selectedOrigin != origin || localCalls != 0 {
		t.Fatalf("Center override: %+v, %q, %v, local calls %d", got, selectedOrigin, err, localCalls)
	}
	response.Store(`{"source":null}`)
	got, _, err = lookup()
	if err != nil || got.Mode != "direct" || localCalls != 1 {
		t.Fatalf("explicit local source: %+v, %v, local calls %d", got, err, localCalls)
	}
	status.Store(http.StatusServiceUnavailable)
	if _, _, err = lookup(); err == nil || localCalls != 1 {
		t.Fatal("failed lookup used local source")
	}
	status.Store(http.StatusOK)
	response.Store(`{"source":{}}`)
	if _, _, err = lookup(); err == nil || localCalls != 1 {
		t.Fatal("invalid response used local source")
	}
	before := postCalls.Load()
	c.CenterKey = base64.RawURLEncoding.EncodeToString(make([]byte, ed25519.PublicKeySize))
	if _, _, err = lookup(); err == nil || postCalls.Load() != before {
		t.Fatal("mismatched pinned Center received policy request")
	}
	c.CenterKey = base64.RawURLEncoding.EncodeToString(centerKey)
	fromAgent = func() (string, error) { return "http://untrusted.example", nil }
	if _, _, err = lookup(); err == nil || postCalls.Load() != before {
		t.Fatal("insecure Center origin accepted")
	}
	fromAgent = func() (string, error) { return "", errors.New("no configured origin") }
	if _, _, err = lookup(); err == nil || localCalls != 1 {
		t.Fatal("missing origin used local source")
	}
	c = config{CenterOrigin: origin}
	response.Store(`{"source":{"mode":"center"}}`)
	got, selectedOrigin, err = lookup()
	if err != nil || got.Mode != "center" || selectedOrigin != origin || localCalls != 1 {
		t.Fatalf("configured Center source: %+v, %q, %v", got, selectedOrigin, err)
	}
}

func TestSourceResponseRejectsInvalidDocuments(t *testing.T) {
	for _, input := range []string{
		`{}`, `null`, `[]`, `{"source":{}}`, `{"source":{"mode":""}}`,
		`{"source":{"mode":"center","mode":"direct"}}`, `{"source":{"mode":"direct","proxy":""}}`,
		`{"source":{"mode":"proxy","proxy":"http://example.com"}}`, `{"source":null,"source":null}`,
		`{"source":null,"other":1}`, `{"other":1}`, `{"source":null} {}`, `{"source":null`,
	} {
		t.Run(input, func(t *testing.T) {
			if _, _, err := parseSourceResponse([]byte(input)); err == nil {
				t.Fatal("invalid response accepted")
			}
		})
	}
}

func TestSourceLookupNeverFollowsRedirects(t *testing.T) {
	h, _, offer := testHost(t)
	var reached atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == au.SourcePath {
			http.Redirect(w, r, "/target", http.StatusTemporaryRedirect)
			return
		}
		reached.Add(1)
	}))
	defer server.Close()
	_, _, err := resolveOfferSource(context.Background(), config{CenterOrigin: server.URL}, offer, h.private, h.public, server.Client(), func() (string, error) { t.Fatal("Agent origin used"); return "", nil }, func(context.Context, string) (au.LocalAuthority, error) {
		return au.LocalAuthority{InstanceID: "i", SessionID: "s", ProducerID: "p"}, nil
	}, func() (au.ReleaseSource, error) { t.Fatal("local fallback used"); return au.ReleaseSource{}, nil })
	if err == nil || reached.Load() != 0 {
		t.Fatal("policy redirect followed or accepted")
	}
}

func TestReleaseRedirectPolicy(t *testing.T) {
	for _, mode := range []string{"center", "proxy"} {
		t.Run(mode, func(t *testing.T) {
			var reached atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/redirect" {
					http.Redirect(w, r, "/target", http.StatusFound)
					return
				}
				reached.Add(1)
			}))
			defer server.Close()
			client := server.Client()
			client.CheckRedirect = releaseClient(au.ReleaseSource{Mode: mode}).CheckRedirect
			resp, err := client.Get(server.URL + "/redirect")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusFound || reached.Load() != 0 {
				t.Fatal("redirect followed")
			}
		})
	}
	client := releaseClient(au.ReleaseSource{Mode: "direct"})
	for _, tc := range []struct {
		target string
		allow  bool
	}{{"https://release-assets.githubusercontent.com/file", true}, {"https://evil.example/file", false}, {"http://github.com/file", false}, {"https://github.com:443/file", false}} {
		u, err := url.Parse(tc.target)
		if err != nil {
			t.Fatal(err)
		}
		if got := client.CheckRedirect(&http.Request{URL: u}, []*http.Request{{}}); (got == nil) != tc.allow {
			t.Fatalf("redirect %s: %v", tc.target, got)
		}
	}
}

func TestAssetRetriesStayOnSelectedSource(t *testing.T) {
	body := "verified binary"
	digest := sha256.Sum256([]byte(body))
	asset := au.Asset{Size: int64(len(body)), SHA256: hex.EncodeToString(digest[:])}
	cases := []struct {
		name      string
		first     int
		content   string
		wantCalls int32
		wantOK    bool
	}{
		{"transient", http.StatusServiceUnavailable, body, 2, true},
		{"refused", http.StatusForbidden, body, 1, false},
		{"bad digest", http.StatusOK, strings.Repeat("x", len(body)), 1, false},
		{"truncated", http.StatusOK, "short", 3, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/selected" {
					t.Errorf("unexpected source: %s", r.URL.Path)
				}
				call := calls.Add(1)
				if call == 1 && tc.first != http.StatusOK {
					w.WriteHeader(tc.first)
					return
				}
				fmt.Fprint(w, tc.content)
			}))
			defer server.Close()
			destination := filepath.Join(t.TempDir(), "candidate")
			err := downloadAsset(context.Background(), server.Client(), server.URL+"/selected", asset, destination)
			if (err == nil) != tc.wantOK || calls.Load() != tc.wantCalls {
				t.Fatalf("error %v, calls %d", err, calls.Load())
			}
			if tc.wantOK {
				data, err := os.ReadFile(destination)
				if err != nil || string(data) != body {
					t.Fatalf("candidate %q, error %v", data, err)
				}
			} else if _, err := os.Stat(destination); !os.IsNotExist(err) {
				t.Fatalf("failed download published candidate: %v", err)
			}
		})
	}
}

func TestReadyReportKeepsActualSource(t *testing.T) {
	h, _, offer := testHost(t)
	h.prepared = &offer
	for _, source := range []string{"direct", "center", "proxy", "local"} {
		h.report = au.HostReport{State: "ready", AttemptID: offer.AttemptID, Reason: "source:" + source}
		h.lastProof = time.Time{}
		report := h.response(au.HostRequest{Challenge: source, Offer: &offer})
		if report.Body.State != "ready" || report.Body.Reason != "source:"+source || report.Body.UpdaterRevision != au.SourceUpdaterRevision {
			t.Fatalf("ready report: %+v", report.Body)
		}
	}
}

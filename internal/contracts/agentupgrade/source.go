package agentupgrade

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const ReleasePathPrefix = "/api/agent/releases/"

// SourceUpdaterRevision is a host capability, independent of the minimum
// updater needed to install an otherwise compatible release.
const SourceUpdaterRevision = 2

type ReleaseSource struct {
	Mode  string `json:"mode"`
	Proxy string `json:"proxy,omitempty"`
}

var (
	proxyLabel       = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	proxySegment     = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)
	errInvalidSource = errors.New("invalid release source")
)

func (s ReleaseSource) Normalize() (ReleaseSource, error) {
	if s.Mode == "" {
		s.Mode = "direct"
	}
	switch s.Mode {
	case "direct", "center":
		if s.Proxy != "" {
			return ReleaseSource{}, errInvalidSource
		}
	case "proxy":
		if len(s.Proxy) > 1024 || !strings.HasPrefix(s.Proxy, "https://") {
			return ReleaseSource{}, errInvalidSource
		}
		s.Proxy = strings.TrimRight(s.Proxy, "/")
		u, err := releaseBase(s.Proxy)
		if err != nil || len(u.Hostname()) > 253 {
			return ReleaseSource{}, errInvalidSource
		}
		if strings.Trim(u.Hostname(), "0123456789.") == "" {
			if ip, err := netip.ParseAddr(u.Hostname()); err != nil || !ip.Is4() {
				return ReleaseSource{}, errInvalidSource
			}
		}
		for _, label := range strings.Split(u.Hostname(), ".") {
			if !proxyLabel.MatchString(label) {
				return ReleaseSource{}, errInvalidSource
			}
		}
		if u.Path != "" {
			for _, part := range strings.Split(strings.TrimPrefix(u.Path, "/"), "/") {
				if !proxySegment.MatchString(part) || strings.EqualFold(part, "github.com") {
					return ReleaseSource{}, errInvalidSource
				}
			}
		}
	default:
		return ReleaseSource{}, errInvalidSource
	}
	return s, nil
}

func releaseBase(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.HasSuffix(u.Host, ":") || strings.ContainsAny(raw, "?#%\\ \t\r\n") || strings.Contains(u.Path, "//") {
		return nil, errInvalidSource
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return nil, errInvalidSource
		}
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "." || segment == ".." {
			return nil, errInvalidSource
		}
	}
	return u, nil
}

// AssetURL resolves only a typed release identity. The Center origin comes
// from trusted local configuration and is never accepted from an offer.
func (s ReleaseSource) AssetURL(center, repo, version, name string) (string, error) {
	direct, err := AssetURL(repo, version, name)
	if err != nil || !SupportedAsset(version, name) {
		return "", errInvalidSource
	}
	s, err = s.Normalize()
	if err != nil {
		return "", err
	}
	switch s.Mode {
	case "center":
		center = strings.TrimRight(center, "/")
		if _, err := releaseBase(center); err != nil {
			return "", err
		}
		return center + ReleasePathPrefix + version + "/" + name, nil
	case "proxy":
		return s.Proxy + "/" + direct, nil
	default:
		return direct, nil
	}
}

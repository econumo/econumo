package webpush

import (
	"errors"
	"net/url"
	"strings"
)

var allowedPushHosts = []string{
	"fcm.googleapis.com",
	"push.services.mozilla.com",
	"push.apple.com",
	"notify.windows.com",
}

var errEndpoint = errors.New("webpush: endpoint is not an allowed push service URL")

// NormalizeEndpoint accepts only an https URL on a known push service (port
// absent or 443, no userinfo, no fragment). The host is lower-cased and a
// :443 dropped; path and query are kept byte for byte, since the push
// service routes on them.
func NormalizeEndpoint(raw string) (string, error) {
	const scheme = "https://"
	if len(raw) <= len(scheme) || !strings.EqualFold(raw[:len(scheme)], scheme) {
		return "", errEndpoint
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] <= ' ' || raw[i] >= 0x7f || raw[i] == '#' {
			return "", errEndpoint
		}
	}
	if _, err := url.Parse(raw); err != nil {
		return "", errEndpoint
	}
	rest := raw[len(scheme):]
	authority, tail := rest, ""
	if i := strings.IndexAny(rest, "/?"); i >= 0 {
		authority, tail = rest[:i], rest[i:]
	}
	host, port, hasPort := strings.Cut(strings.ToLower(authority), ":")
	if hasPort && port != "443" && port != "" {
		return "", errEndpoint
	}
	if !validHostname(host) || !allowedPushHost(host) {
		return "", errEndpoint
	}
	return scheme + host + tail, nil
}

func validHostname(host string) bool {
	if host == "" {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

func allowedPushHost(host string) bool {
	for _, h := range allowedPushHosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	return false
}

// Audience is the VAPID aud claim for an endpoint: its origin.
func Audience(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return ""
	}
	return "https://" + u.Host
}

package main

import (
	"net/url"
	"strings"
)

// The Windows shell's link rules (the macOS shell's are isAppURL and isWebURL
// in shell_darwin.m), kept here as plain functions so they are tested on every
// platform.

// isWebURL reports whether raw is an http(s) URL, the only kind handed to the
// default browser.
func isWebURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.Host != ""
}

// isAppURL reports whether raw points at the app's own loopback server.
func isAppURL(raw, appPort string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return (host == "127.0.0.1" || host == "localhost") && u.Port() == appPort
}

// keepsInWindow decides a top-level navigation, failing closed: only the app
// itself, a blob: URL the app created (a CSV export) and about:blank stay in
// the window. Anything else, an unparseable URL included, is cancelled; of
// those, only web URLs are then handed to the default browser.
func keepsInWindow(raw, appPort string) bool {
	if raw == "about:blank" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Scheme, "blob") {
		return strings.HasPrefix(strings.ToLower(u.Opaque), "http:") && isAppURL(u.Opaque, appPort)
	}
	return strings.EqualFold(u.Scheme, "http") && isAppURL(raw, appPort)
}

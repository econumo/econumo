package main

import (
	"net/url"
	"strings"
)

// The Windows shell's link rules, the same as the macOS shell's (isAppURL,
// isWebURL in shell_darwin.m), kept here as plain functions so they are tested
// on every platform.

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

// opensExternally decides a top-level navigation: a web page that is not the
// app goes to the default browser. Everything else (the app, blob: downloads,
// about:blank) stays in the window.
func opensExternally(raw, appPort string) bool {
	return isWebURL(raw) && !isAppURL(raw, appPort)
}

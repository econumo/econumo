package main

import (
	"net/url"
	"strings"
)

// Both shells' link rules, kept here as plain functions so they are tested on
// every platform.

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

// originOf returns the lowercase scheme://host[:port] of an http(s) URL with
// the scheme's default port dropped, so two spellings of one origin compare
// equal.
func originOf(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", false
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host, true
}

// sameOrigin reports whether raw lies on the pinned origin. Only a pin on
// 127.0.0.1 also accepts localhost on its port.
func sameOrigin(raw, pinned string) bool {
	got, ok := originOf(raw)
	if !ok {
		return false
	}
	want, ok := originOf(pinned)
	if !ok {
		return false
	}
	if got == want {
		return true
	}
	if rest, found := strings.CutPrefix(want, "http://127.0.0.1"); found {
		return got == "http://localhost"+rest
	}
	return false
}

// keepsInWindow decides a top-level navigation, failing closed: only the
// pinned origin, a blob: URL that origin created (a CSV export) and, while the
// window is still bootstrapping, about:blank stay in the window. Anything
// else, an unparseable URL included, is cancelled; of those, only web URLs are
// then handed to the default browser.
func keepsInWindow(raw, pinned string, bootstrapping bool) bool {
	if raw == "about:blank" {
		return bootstrapping
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Scheme, "blob") {
		return sameOrigin(u.Opaque, pinned)
	}
	return sameOrigin(raw, pinned)
}

// allowsDownload reports whether a download started by source may be saved:
// only the pinned origin's own pages and blobs.
func allowsDownload(source, pinned string) bool {
	return keepsInWindow(source, pinned, false)
}

// webErrorOperationCanceled is WebView2's COREWEBVIEW2_WEB_ERROR_STATUS_OPERATION_CANCELED.
const webErrorOperationCanceled = 14

// navigationFailed decides whether a finished main-frame WebView2 navigation
// is a load failure for OnLoadFailed: an HTTP status of 400 or above, or a
// failure that committed the runtime's error page. A download, a 204 or a
// cancelled navigation commits nothing; the error status cannot tell them
// apart, since a download also ends as CONNECTION_ABORTED, and may end before
// DownloadStarting fires.
func navigationFailed(success bool, webErrorStatus, httpStatus int32, errorPage, downloaded bool) bool {
	switch {
	case downloaded:
		return false
	case httpStatus >= 400:
		return true
	case success, webErrorStatus == webErrorOperationCanceled:
		return false
	}
	return errorPage
}

// isLoopbackURL reports a URL on this computer. A navigation the window refuses
// is not opened in the browser when it is one: it can only be a local-app URL
// that lost a race with a location switch, and it carries the desktop key.
func isLoopbackURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

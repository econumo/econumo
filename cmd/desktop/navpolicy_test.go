package main

import "testing"

func TestKeepsInWindow(t *testing.T) {
	const local = "http://127.0.0.1:47000"
	const cloud = "https://app.econumo.com"
	cases := []struct {
		pinned, url string
		bootstrap   bool
		want        bool
	}{
		{local, "http://127.0.0.1:47000/budget", false, true},
		{local, "http://127.0.0.1:47000/#desktop-key=abc", false, true},
		{local, "http://localhost:47000/", false, true},
		{local, "https://127.0.0.1:47000/", false, false},
		{local, "http://127.0.0.1:47001/", false, false},
		{local, "http://127.0.0.1/", false, false},
		{local, "http://127.0.0.1.evil.test:47000/", false, false},
		{local, "https://econumo.com/releases", false, false},
		{local, "https://app.econumo.com/", false, false},
		{local, "blob:http://127.0.0.1:47000/7f1c", false, true},
		{local, "blob:https://evil.test/7f1c", false, false},
		{local, "blob:http://127.0.0.1:47001/7f1c", false, false},
		{local, "about:blank", true, true},
		{local, "about:blank", false, false},
		{local, "about:srcdoc", true, false},
		{local, "data:text/html,hi", false, false},
		{local, "mailto:help@example.com", false, false},
		{local, "javascript:alert(1)", false, false},
		{local, "file:///C:/Windows/win.ini", false, false},
		{local, "http://bad host:47000/", false, false},
		{local, "::not a url", false, false},
		{cloud, "https://app.econumo.com/plan", false, true},
		{cloud, "https://app.econumo.com:443/plan", false, true},
		{cloud, "https://APP.econumo.com/", false, true},
		{cloud, "https://test.econumo.com/", false, false},
		{cloud, "https://app.econumo.com.evil.test/", false, false},
		{cloud, "http://app.econumo.com/", false, false},
		{cloud, "http://127.0.0.1:47000/", false, false},
		{cloud, "http://localhost:47000/", false, false},
		{cloud, "blob:https://app.econumo.com/u", false, true},
		{cloud, "blob:http://127.0.0.1:1/x", false, false},
		{cloud, "econumo://x", false, false},
		{cloud, "about:blank", true, true},
		{cloud, "about:blank", false, false},
	}
	for _, c := range cases {
		if got := keepsInWindow(c.url, c.pinned, c.bootstrap); got != c.want {
			t.Errorf("keepsInWindow(%q, %q, %v) = %v, want %v", c.url, c.pinned, c.bootstrap, got, c.want)
		}
	}
}

func TestOriginOf(t *testing.T) {
	for raw, want := range map[string]string{
		"HTTPS://App.Econumo.com:443/x": "https://app.econumo.com",
		"http://127.0.0.1:80":           "http://127.0.0.1",
		"http://127.0.0.1:47000/a?b#c":  "http://127.0.0.1:47000",
		"https://x:8443/":               "https://x:8443",
	} {
		got, ok := originOf(raw)
		if !ok || got != want {
			t.Errorf("originOf(%q) = %q, %v; want %q", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"", "about:blank", "mailto:a@b.c", "https:///x", "::bad", "https://u@x/"} {
		if got, ok := originOf(raw); ok {
			t.Errorf("originOf(%q) = %q, want not ok", raw, got)
		}
	}
}

func TestAllowsDownload(t *testing.T) {
	const cloud = "https://app.econumo.com"
	for raw, want := range map[string]bool{
		"https://app.econumo.com/export.csv": true,
		"blob:https://app.econumo.com/u":     true,
		"https://evil.test/x":                false,
		"data:text/csv,a":                    false,
		"about:blank":                        false,
		"::bad":                              false,
	} {
		if got := allowsDownload(raw, cloud); got != want {
			t.Errorf("allowsDownload(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestIsWebURL_OnlyHTTP(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://econumo.com": true,
		"http://example.com/": true,
		"mailto:a@b.c":        false,
		"ms-settings:":        false,
		"file:///etc/passwd":  false,
		"https:///nohost":     false,
	} {
		if got := isWebURL(raw); got != want {
			t.Errorf("isWebURL(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestNavigationFailed(t *testing.T) {
	const canceled, unreachable, aborted = webErrorOperationCanceled, 6, 9
	cases := []struct {
		name       string
		success    bool
		status     int32
		httpStatus int32
		errorPage  bool
		downloaded bool
		want       bool
	}{
		{"a page", true, 0, 200, false, false, false},
		{"unreachable, the runtime's error page shown", false, unreachable, 0, true, false, true},
		{"a cold proxy 503", false, 0, 503, false, false, true},
		{"a 404 shown as a page", true, 0, 404, false, false, true},
		{"cancelled", false, canceled, 0, false, false, false},
		{"cancelled after an error page", false, canceled, 0, true, false, false},
		// Seen on WebView2 158: a download completes as CONNECTION_ABORTED with
		// no HTTP status, before DownloadStarting fires, and commits nothing.
		{"turned into a download", false, aborted, 0, false, false, false},
		{"a download the shell saw", false, aborted, 0, false, true, false},
		{"a 204", false, aborted, 204, false, false, false},
	}
	for _, tc := range cases {
		if got := navigationFailed(tc.success, tc.status, tc.httpStatus, tc.errorPage, tc.downloaded); got != tc.want {
			t.Errorf("%s: navigationFailed = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestIsLoopbackURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://127.0.0.1:41001/#desktop-key=k": true,
		"http://LOCALHOST:8181/":                true,
		"http://[::1]:9000/":                    true,
		"https://app.econumo.com/":              false,
		"http://127.0.0.2/":                     false,
		"not a url":                             false,
	} {
		if got := isLoopbackURL(raw); got != want {
			t.Errorf("isLoopbackURL(%q) = %v, want %v", raw, got, want)
		}
	}
}

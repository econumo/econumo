package main

import (
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
)

const chooserCSP = "default-src 'self'; frame-ancestors 'none'; base-uri 'none'"

func chooserGet(t *testing.T, s *chooserServer, method, path, host string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, s.url+strings.TrimPrefix(path, "/"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	resp, err := signinClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func startTestChooser(t *testing.T, assets fs.FS) *chooserServer {
	t.Helper()
	state := func() chooserState { return chooserState{Current: locationCloud, View: viewOffline} }
	s, err := startChooserServer(loopbackListen, assets, state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.close)
	return s
}

func TestChooserServerHostAndHeaders(t *testing.T) {
	s := startTestChooser(t, fstest.MapFS{
		"index.html":       {Data: []byte("<!doctype html><title>chooser</title>")},
		"assets/app.js":    {Data: []byte("console.log(1)")},
		"assets/style.css": {Data: []byte("body{}")},
	})
	if !strings.HasPrefix(s.url, "http://127.0.0.1:") || s.url != s.origin+"/" {
		t.Fatalf("url %q origin %q", s.url, s.origin)
	}

	resp, body := chooserGet(t, s, http.MethodGet, "/state.json", "")
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("state.json: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	var st map[string]any
	if err := json.Unmarshal([]byte(body), &st); err != nil || st["current"] != "cloud" || st["view"] != "offline" || st["portTaken"] != false {
		t.Fatalf("state.json %s %v", body, err)
	}

	for _, path := range []string{"/", "/state.json", "/assets/app.js", "/missing"} {
		resp, _ := chooserGet(t, s, http.MethodGet, path, "")
		if resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Content-Security-Policy") != chooserCSP ||
			resp.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s headers %v", path, resp.Header)
		}
	}
	if resp, body := chooserGet(t, s, http.MethodGet, "/", ""); resp.StatusCode != 200 || !strings.Contains(body, "<title>chooser</title>") {
		t.Fatalf("index: %d %q", resp.StatusCode, body)
	}
	if resp, body := chooserGet(t, s, http.MethodGet, "/assets/app.js", ""); resp.StatusCode != 200 || body != "console.log(1)" {
		t.Fatalf("asset: %d %q", resp.StatusCode, body)
	}
	if resp, _ := chooserGet(t, s, http.MethodGet, "/assets/", ""); resp.StatusCode != 404 {
		t.Fatalf("directory listing: %d", resp.StatusCode)
	}

	port := strings.TrimPrefix(s.origin, "http://127.0.0.1:")
	for _, host := range []string{"localhost:" + port, "evil.test", "127.0.0.1"} {
		if resp, _ := chooserGet(t, s, http.MethodGet, "/state.json", host); resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("Host %q: %d", host, resp.StatusCode)
		}
	}
	if resp, _ := chooserGet(t, s, http.MethodPost, "/state.json", ""); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", resp.StatusCode)
	}
}

func TestChooserServerFallbackWithoutABuild(t *testing.T) {
	s, err := startChooserServer(loopbackListen, nil, func() chooserState { return chooserState{View: viewChoose} })
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	resp, body := chooserGet(t, s, http.MethodGet, "/", "")
	if resp.StatusCode != 200 || !strings.Contains(body, "pnpm build:desktop") || strings.Contains(body, "<script") {
		t.Fatalf("fallback: %d %q", resp.StatusCode, body)
	}
	if resp.Header.Get("Content-Security-Policy") != chooserCSP {
		t.Fatal("fallback without CSP")
	}
	if resp, _ := chooserGet(t, s, http.MethodGet, "/state.json", ""); resp.StatusCode != 200 {
		t.Fatalf("state.json: %d", resp.StatusCode)
	}
}

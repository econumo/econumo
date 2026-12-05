package main

import "testing"

func TestKeepsInWindow(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"http://127.0.0.1:47000/budget", true},
		{"http://127.0.0.1:47000/#desktop-key=abc", true},
		{"http://localhost:47000/", true},
		{"https://127.0.0.1:47000/", false},
		{"http://127.0.0.1:47001/", false},
		{"http://127.0.0.1/", false},
		{"http://127.0.0.1.evil.test:47000/", false},
		{"https://econumo.com/releases", false},
		{"blob:http://127.0.0.1:47000/7f1c", true},
		{"blob:https://evil.test/7f1c", false},
		{"blob:http://127.0.0.1:47001/7f1c", false},
		{"about:blank", true},
		{"about:srcdoc", false},
		{"data:text/html,hi", false},
		{"mailto:help@example.com", false},
		{"javascript:alert(1)", false},
		{"file:///C:/Windows/win.ini", false},
		{"http://bad host:47000/", false},
		{"::not a url", false},
	}
	for _, c := range cases {
		if got := keepsInWindow(c.url, "47000"); got != c.want {
			t.Errorf("keepsInWindow(%q) = %v, want %v", c.url, got, c.want)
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

package main

import "testing"

func TestOpensExternally(t *testing.T) {
	cases := []struct {
		url  string
		want bool
	}{
		{"http://127.0.0.1:47000/budget", false},
		{"http://localhost:47000/", false},
		{"http://127.0.0.1:47001/", true},
		{"http://127.0.0.1/", true},
		{"https://econumo.com/releases", true},
		{"HTTPS://Example.com/", true},
		{"blob:http://127.0.0.1:47000/7f1c", false},
		{"about:blank", false},
		{"mailto:help@example.com", false},
		{"javascript:alert(1)", false},
		{"file:///C:/Windows/win.ini", false},
		{"::not a url", false},
	}
	for _, c := range cases {
		if got := opensExternally(c.url, "47000"); got != c.want {
			t.Errorf("opensExternally(%q) = %v, want %v", c.url, got, c.want)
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

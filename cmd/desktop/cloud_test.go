package main

import "testing"

func TestCloudOrigin(t *testing.T) {
	defer func(old string) { cloudOriginStamp = old }(cloudOriginStamp)
	for stamp, want := range map[string]string{
		"":                          "https://app.econumo.com",
		"https://test.econumo.com":  "https://test.econumo.com",
		"https://test.econumo.com/": "https://test.econumo.com",
		"http://x":                  "https://app.econumo.com",
		"https://x/p":               "https://app.econumo.com",
		"https://u@x":               "https://app.econumo.com",
		"https://x?q":               "https://app.econumo.com",
	} {
		cloudOriginStamp = stamp
		if got := cloudOrigin(); got != want {
			t.Errorf("stamp %q: cloudOrigin() = %q, want %q", stamp, got, want)
		}
	}
	cloudOriginStamp = "https://test.econumo.com:8443"
	if got := cloudHost(); got != "test.econumo.com:8443" {
		t.Errorf("cloudHost() = %q", got)
	}
}

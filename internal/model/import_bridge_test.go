package model

import (
	"net/url"
	"strings"
	"testing"
)

func TestImportBridgeID(t *testing.T) {
	ok := map[string]string{
		"Monobank":              "monobank",
		"City Bank":             "city-bank",
		"City-Bank":             "city-bank",
		"9 lives":               "9-lives",
		strings.Repeat("A", 32): strings.Repeat("a", 32),
	}
	for name, want := range ok {
		id, valid := ImportBridgeID(name)
		if !valid || id != want {
			t.Errorf("ImportBridgeID(%q) = %q, %v; want %q, true", name, id, valid, want)
		}
		if !ValidImportBridgeID(id) {
			t.Errorf("ValidImportBridgeID(%q) = false", id)
		}
	}
	for _, name := range []string{"", strings.Repeat("a", 33), " Mono", "-mono", "Mono_bank", "Mönö", "a=b", "a,b"} {
		if id, valid := ImportBridgeID(name); valid {
			t.Errorf("ImportBridgeID(%q) = %q, true; want refused", name, id)
		}
	}
}

func TestImportBridgeProviderID(t *testing.T) {
	if got := ImportBridgeProvider("monobank"); got != "bridge:monobank" {
		t.Fatalf("ImportBridgeProvider = %q", got)
	}
	if got := (ImportBridge{ID: "monobank", Name: "Monobank"}).Provider(); got != "bridge:monobank" {
		t.Fatalf("Provider() = %q", got)
	}
	id, ok := ImportBridgeProviderID("bridge:monobank")
	if !ok || id != "monobank" {
		t.Fatalf("ImportBridgeProviderID(bridge:monobank) = %q, %v", id, ok)
	}
	for _, p := range []string{"bridge:", "bridge:Mono", "bridge:a b", "simplefin", "bridge:" + strings.Repeat("a", 33)} {
		if id, ok := ImportBridgeProviderID(p); ok {
			t.Errorf("ImportBridgeProviderID(%q) = %q, true; want refused", p, id)
		}
	}
}

func mustOrigin(t *testing.T, raw string) BridgeOrigin {
	t.Helper()
	o, err := ParseBridgeOrigin(raw)
	if err != nil {
		t.Fatalf("ParseBridgeOrigin(%q): %v", raw, err)
	}
	return o
}

func TestBridgeOrigin_Table(t *testing.T) {
	for _, tc := range []struct {
		a, b  string
		equal bool
	}{
		{"http://Bridge:8192", "http://bridge:8192/", true},
		{"https://bank.example", "https://BANK.example:443", true},
		{"http://h", "http://h:80", true},
		{"http://h", "https://h", false},
		{"http://h:80", "http://h:8080", false},
		{"http://127.0.0.1:8192", "http://127.0.0.1:8192", true},
		{"http://[::1]:8192", "http://[0:0:0:0:0:0:0:1]:8192", true},
		{"http://[::ffff:127.0.0.1]", "http://127.0.0.1", true},
	} {
		a, b := mustOrigin(t, tc.a), mustOrigin(t, tc.b)
		if (a == b) != tc.equal {
			t.Errorf("%q vs %q: equal = %v, want %v (%+v, %+v)", tc.a, tc.b, a == b, tc.equal, a, b)
		}
	}
	if o := mustOrigin(t, "http://my-bridge:8192"); o != (BridgeOrigin{Scheme: "http", Host: "my-bridge", Port: 8192}) {
		t.Errorf("my-bridge origin = %+v", o)
	}
}

func TestParseBridgeOrigin_Rejects(t *testing.T) {
	for _, raw := range []string{
		"ftp://h", "h:8192", "http://", "http://h.", "http://[fe80::1%25eth0]",
		"http://h:0", "http://h:65536", "http://u@h", "http://u:p@h", "http://h/x",
		"http://h?x=1", "http://h/#f", "http://h/?", "http://h:", "http://h#", "http://h/#",
		"http://my_bridge:8192", "http://-h",
	} {
		if o, err := ParseBridgeOrigin(raw); err == nil {
			t.Errorf("ParseBridgeOrigin(%q) = %+v, want an error", raw, o)
		}
	}
	_, err := ParseBridgeOrigin("http://u:secret@h")
	if err == nil {
		t.Fatal("want an error for userinfo")
	}
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "h") {
		t.Fatalf("error %q echoes the address", err)
	}
}

func TestBridgeOriginOf_Rejects(t *testing.T) {
	for _, raw := range []string{"http://h:", "http://h.", "http://my_bridge", "ftp://h"} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("url.Parse(%q): %v", raw, err)
		}
		if o, ok := BridgeOriginOf(u); ok {
			t.Errorf("BridgeOriginOf(%q) = %+v, true; want false", raw, o)
		}
	}
	u, _ := url.Parse("https://user:pw@Bank.example/a/b?x=1#f")
	if o, ok := BridgeOriginOf(u); !ok || o != (BridgeOrigin{Scheme: "https", Host: "bank.example", Port: 443}) {
		t.Errorf("BridgeOriginOf ignores user/path/query/fragment: got %+v, %v", o, ok)
	}
}

func TestBridgeOrigin_BaseURL(t *testing.T) {
	if got := (BridgeOrigin{Scheme: "http", Host: "bridge", Port: 8192}).BaseURL(); got != "http://bridge:8192" {
		t.Errorf("BaseURL = %q", got)
	}
	for o, want := range map[BridgeOrigin]string{
		{Scheme: "https", Host: "::1", Port: 443}:       "https://[::1]",
		{Scheme: "https", Host: "::1", Port: 8443}:      "https://[::1]:8443",
		{Scheme: "http", Host: "bridge", Port: 80}:      "http://bridge",
		{Scheme: "https", Host: "bank.test", Port: 443}: "https://bank.test",
		{Scheme: "http", Host: "bank.test", Port: 443}:  "http://bank.test:443",
		{Scheme: "https", Host: "bank.test", Port: 80}:  "https://bank.test:80",
	} {
		if got := o.BaseURL(); got != want {
			t.Errorf("%+v: BaseURL = %q, want %q", o, got, want)
		}
	}
}

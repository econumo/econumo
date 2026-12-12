package netaddr

import (
	"net/netip"
	"testing"
)

func TestPublic(t *testing.T) {
	cases := map[string]bool{
		"8.8.8.8":               true,
		"2606:4700::1111":       true,
		"::ffff:8.8.8.8":        true,
		"10.0.0.1":              false,
		"::ffff:10.0.0.1":       false,
		"127.0.0.1":             false,
		"::ffff:127.0.0.1":      false,
		"::1":                   false,
		"0.0.0.0":               false,
		"0.0.0.1":               false,
		"::":                    false,
		"169.254.169.254":       false,
		"fe80::1":               false,
		"fd00::1":               false,
		"224.0.0.1":             false,
		"255.255.255.255":       false,
		"100.64.0.1":            false,
		"192.0.0.8":             false,
		"198.18.0.1":            false,
		"240.0.0.1":             false,
		"64:ff9b::a00:1":        false,
		"64:ff9b:1::1":          false,
		"::ffff:100.64.0.1":     false,
		"::ffff:198.19.255.255": false,
	}
	for s, want := range map[string]bool{
		"fec0::1":           false,
		"feff::1":           false,
		"::a00:1":           false,
		"::808:808":         false,
		"2002:a00:1::1":     false,
		"2002:808:808::1":   false,
		"2001:0:4136::1":    false,
		"2001:4860::8888":   true,
		"2606:4700:4700::1": true,
	} {
		cases[s] = want
	}
	for s, want := range cases {
		if got := Public(netip.MustParseAddr(s)); got != want {
			t.Errorf("Public(%s) = %v, want %v", s, got, want)
		}
	}
	if Public(netip.Addr{}) {
		t.Error("the zero Addr is not public")
	}
}

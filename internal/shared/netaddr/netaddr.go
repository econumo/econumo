// Package netaddr is the one definition of a publicly routable address, shared
// by the fetch guard (internal/infra/safefetch) and the app origin rule
// (model.AppOriginNeedsHTTPAllowance), so the two cannot disagree.
package netaddr

import "net/netip"

// ReservedPrefixes are the non-routable ranges netip's IsGlobalUnicast and
// IsPrivate pair still reports as public: "this network" (0.0.0.0/8, which
// only 0.0.0.0 itself is excluded from), shared address space (CGNAT,
// Tailscale and some cloud metadata endpoints), IETF protocol assignments,
// benchmarking, class E, the NAT64 prefixes that map a private IPv4 target
// into IPv6, and the IPv6 forms that carry or reach an IPv4 or site address:
// deprecated site-local, IPv4-compatible (::/96, which also holds :: and ::1),
// 6to4 and Teredo.
var ReservedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("fec0::/10"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("2001::/32"),
}

// Public reports an address the guard lets a user-supplied fetch reach. An
// IPv4-mapped IPv6 address is judged as the IPv4 address it carries.
func Public(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range ReservedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

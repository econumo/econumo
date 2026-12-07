package webpush

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"
)

type transportConfig struct {
	resolve func(ctx context.Context, host string) ([]netip.Addr, error)
	allowed func(netip.Addr) bool
	rootCAs *x509.CertPool
	timeout time.Duration
	// beforeDo runs after encryption and signing, just before the TTL is computed.
	beforeDo func()
}

func systemResolve(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// Static on purpose: it travels back out of http.Client.Do.
var errRefusedAddress = errors.New("webpush: push service address refused")

// The endpoint host is browser-supplied: the allowlist names the services,
// and the checked dial keeps a hostile DNS answer for one of them from
// pointing this server at its own network.
func (c *client) newTransport() *http.Transport {
	return &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, errRefusedAddress
			}
			ips, err := c.cfg.resolve(ctx, host)
			if err != nil || len(ips) == 0 {
				return nil, errRefusedAddress
			}
			for i, ip := range ips {
				ips[i] = ip.Unmap()
				// One refused answer condemns the whole host: otherwise a
				// rebinding record only has to win a retry.
				if !c.cfg.allowed(ips[i]) {
					return nil, errRefusedAddress
				}
			}
			// Dial the checked addresses, not the name: a second resolution
			// reopens the window a rebinding answer needs. TLS still
			// verifies the original host, which the transport keeps as
			// ServerName.
			var lastErr error
			for _, ip := range ips {
				conn, err := c.dial(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
				if ctx.Err() != nil {
					break
				}
			}
			return nil, lastErr
		},
		TLSClientConfig:        &tls.Config{RootCAs: c.cfg.rootCAs, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout:    10 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		IdleConnTimeout:        90 * time.Second,
		MaxIdleConnsPerHost:    4,
	}
}

// reservedPrefixes and publicAddress are copied from
// internal/imports/simplefin/client.go (infra cannot import a feature).
// The ranges IsGlobalUnicast/IsPrivate still report as public: shared
// address space (CGNAT), IETF protocol assignments, benchmarking, class E,
// and the NAT64 prefixes that map a private IPv4 target into IPv6.
var reservedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
}

func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range reservedPrefixes {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

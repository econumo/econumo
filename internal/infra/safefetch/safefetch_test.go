package safefetch

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/netaddr"
)

// Go's IsPrivate/IsGlobalUnicast pair leaves several non-routable ranges
// open; the guard must refuse them too.
func TestResolveAllowed_RefusesReservedRanges(t *testing.T) {
	for _, host := range []string{
		"100.64.0.1",      // CGNAT (Tailscale, some cloud metadata)
		"100.100.100.200", // Alibaba Cloud metadata
		"192.0.0.9",       // IETF protocol assignments
		"198.18.0.1",      // benchmarking
		"240.0.0.1",       // reserved
		"64:ff9b::7f00:1", // NAT64 mapping of 127.0.0.1
		"64:ff9b:1::1",    // local-use NAT64
	} {
		if _, err := resolveAllowed(context.Background(), host); !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("%s: err = %v, want ErrBlockedAddress", host, err)
		}
	}
}

func TestResolveAllowed_AcceptsPublicAddress(t *testing.T) {
	for _, host := range []string{"93.184.216.34", "2606:2800:220:1:248:1893:25c8:1946"} {
		if _, err := resolveAllowed(context.Background(), host); err != nil {
			t.Errorf("%s: unexpected err %v", host, err)
		}
	}
}

func countingServer(t *testing.T, h http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func trusted() *http.Client {
	return NewClient(Options{Timeout: 5 * time.Second, AllowPrivate: true})
}

func TestNewClient_RefusesLoopbackByDefault(t *testing.T) {
	srv, hits := countingServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	_, _, err := Get(context.Background(), NewClient(Options{Timeout: 5 * time.Second}), srv.URL, "", 1024)
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("err = %v, want ErrBlockedAddress", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("the guard must refuse before the request reaches the host (%d hits)", hits.Load())
	}
}

func TestNewClient_AllowPrivateFetches(t *testing.T) {
	srv, _ := countingServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	body, ct, err := Get(context.Background(), trusted(), srv.URL, "", 1024)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "ok" || ct != "text/plain; charset=utf-8" {
		t.Fatalf("body = %q, contentType = %q", body, ct)
	}
}

func TestGet_TooLarge(t *testing.T) {
	srv, _ := countingServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", 2049)))
	})
	if _, _, err := Get(context.Background(), trusted(), srv.URL, "", 2048); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

func TestGet_ExactlyMaxBytesAccepted(t *testing.T) {
	srv, _ := countingServer(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", 2048)))
	})
	body, _, err := Get(context.Background(), trusted(), srv.URL, "", 2048)
	if err != nil || len(body) != 2048 {
		t.Fatalf("len = %d, err = %v", len(body), err)
	}
}

func TestGet_Non200(t *testing.T) {
	srv, _ := countingServer(t, http.NotFound)
	if _, _, err := Get(context.Background(), trusted(), srv.URL, "", 1024); !errors.Is(err, ErrStatus) {
		t.Fatalf("err = %v, want ErrStatus", err)
	}
}

func TestGet_RedirectToOtherOriginRefused(t *testing.T) {
	b, bHits := countingServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("b")) })
	a, _ := countingServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, b.URL+"/x", http.StatusFound)
	})
	c := NewClient(Options{Timeout: 5 * time.Second, AllowPrivate: true, SameOriginRedirects: 3})
	if _, _, err := Get(context.Background(), c, a.URL, "", 1024); !errors.Is(err, ErrRedirect) {
		t.Fatalf("err = %v, want ErrRedirect", err)
	}
	if bHits.Load() != 0 {
		t.Fatalf("the other origin was reached (%d hits)", bHits.Load())
	}
}

func TestGet_SameOriginRedirectFollowed(t *testing.T) {
	a, _ := countingServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a" {
			http.Redirect(w, r, "/b", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("this is b"))
	})
	c := NewClient(Options{Timeout: 5 * time.Second, AllowPrivate: true, SameOriginRedirects: 3})
	body, _, err := Get(context.Background(), c, a.URL+"/a", "", 1024)
	if err != nil || string(body) != "this is b" {
		t.Fatalf("body = %q, err = %v", body, err)
	}
}

func TestGet_RedirectHopsCapped(t *testing.T) {
	a, hits := countingServer(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/loop", http.StatusFound)
	})
	c := NewClient(Options{Timeout: 5 * time.Second, AllowPrivate: true, SameOriginRedirects: 3})
	if _, _, err := Get(context.Background(), c, a.URL, "", 1024); !errors.Is(err, ErrStatus) {
		t.Fatalf("err = %v, want ErrStatus", err)
	}
	if hits.Load() != 4 {
		t.Fatalf("hits = %d, want the request plus 3 redirects", hits.Load())
	}
}

func TestGet_NoRedirectsWhenZero(t *testing.T) {
	a, hits := countingServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/a" {
			http.Redirect(w, r, "/b", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte("b"))
	})
	if _, _, err := Get(context.Background(), trusted(), a.URL+"/a", "", 1024); !errors.Is(err, ErrStatus) {
		t.Fatalf("err = %v, want ErrStatus", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits = %d, want 1", hits.Load())
	}
}

func TestGet_ErrorNeverCarriesURL(t *testing.T) {
	for name, tc := range map[string]struct {
		c   *http.Client
		url string
	}{
		"blocked":     {NewClient(Options{Timeout: 5 * time.Second}), "http://10.0.0.5/?secret=x"},
		"unreachable": {trusted(), "http://127.0.0.1:1/?secret=x"},
	} {
		_, _, err := Get(context.Background(), tc.c, tc.url, "", 1024)
		if err == nil {
			t.Fatalf("%s: want an error", name)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("%s: error carries the URL: %v", name, err)
		}
		if errors.As(err, new(*url.Error)) {
			t.Errorf("%s: error is a *url.Error: %v", name, err)
		}
	}
}

func TestGet_SendsAccept(t *testing.T) {
	var got atomic.Value
	srv, _ := countingServer(t, func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Header.Get("Accept"))
		_, _ = w.Write([]byte("{}"))
	})
	if _, _, err := Get(context.Background(), trusted(), srv.URL, "application/json", 1024); err != nil {
		t.Fatal(err)
	}
	if got.Load() != "application/json" {
		t.Fatalf("Accept = %q", got.Load())
	}
}

func TestNewClient_GuardedIgnoresProxy(t *testing.T) {
	proxy, proxyHits := countingServer(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("proxied")) })
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("HTTP_PROXY", proxy.URL)

	guarded := NewClient(Options{Timeout: 5 * time.Second})
	gt, ok := guarded.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("guarded transport is %T", guarded.Transport)
	}
	if gt.Proxy != nil {
		t.Fatal("the guarded client must not use a proxy")
	}
	if _, _, err := Get(context.Background(), guarded, "http://10.0.0.5/", "", 1024); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("err = %v, want ErrBlockedAddress", err)
	}
	if proxyHits.Load() != 0 {
		t.Fatalf("the proxy was used (%d hits)", proxyHits.Load())
	}

	tt, ok := trusted().Transport.(*http.Transport)
	if !ok || tt.Proxy == nil {
		t.Fatal("the trusted client keeps the environment's proxy")
	}
}

func stubNet(t *testing.T, lookup func(ctx context.Context, host string) ([]net.IPAddr, error), dial func(ctx context.Context, network, addr string) (net.Conn, error)) {
	t.Helper()
	oldLookup, oldDial := lookupIPAddr, dialContext
	lookupIPAddr, dialContext = lookup, dial
	t.Cleanup(func() { lookupIPAddr, dialContext = oldLookup, oldDial })
}

func TestGuard_HostResolvingPrivateRefused(t *testing.T) {
	dialed := 0
	stubNet(t,
		func(_ context.Context, host string) ([]net.IPAddr, error) {
			if host != "intranet.test" {
				return nil, errors.New("unexpected host " + host)
			}
			return []net.IPAddr{{IP: net.ParseIP("10.0.0.5")}}, nil
		},
		func(context.Context, string, string) (net.Conn, error) {
			dialed++
			return nil, errors.New("dial must not happen")
		})
	_, _, err := Get(context.Background(), NewClient(Options{Timeout: 5 * time.Second}), "http://intranet.test/", "", 1024)
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("err = %v, want ErrBlockedAddress", err)
	}
	if dialed != 0 {
		t.Fatalf("dialed %d times", dialed)
	}
}

func TestGuard_RebindingRefusedAtDial(t *testing.T) {
	lookups := 0
	var dialed []string
	stubNet(t,
		func(context.Context, string) ([]net.IPAddr, error) {
			lookups++
			if lookups == 1 {
				return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
			}
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
		},
		func(_ context.Context, _ string, addr string) (net.Conn, error) {
			dialed = append(dialed, addr)
			return nil, errors.New("scripted dial failure")
		})
	c := NewClient(Options{Timeout: 5 * time.Second})

	if _, _, err := Get(context.Background(), c, "http://rebind.test/", "", 1024); err == nil {
		t.Fatal("first Get: want the scripted dial failure")
	}
	if len(dialed) != 1 || dialed[0] != "93.184.216.34:80" {
		t.Fatalf("dialed = %v, want the checked address only", dialed)
	}

	if _, _, err := Get(context.Background(), c, "http://rebind.test/", "", 1024); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("second Get: err = %v, want ErrBlockedAddress", err)
	}
	if len(dialed) != 1 {
		t.Fatalf("dialed again after rebinding: %v", dialed)
	}
}

// Numeric spellings of 127.0.0.1: Go's own resolver finds no such host, the
// C library's (cgo) reads them as 127.0.0.1. Either way nothing reaches the
// loopback server.
func TestGuard_NumericLoopbackHostsRefused(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(srv.Close)
	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	hosts := []string{"2130706433", "0x7f.1", "127.1"}
	get := func(resolver string, blocked bool) {
		t.Helper()
		c := NewClient(Options{Timeout: 5 * time.Second})
		for _, h := range hosts {
			_, _, err := Get(context.Background(), c, "http://"+net.JoinHostPort(h, port)+"/", "", 1024)
			if err == nil || blocked && !errors.Is(err, ErrBlockedAddress) {
				t.Errorf("%s resolver, %s: err = %v, want ErrBlockedAddress", resolver, h, err)
			}
		}
	}
	// What the local DNS makes of these names is not this test's business:
	// only that nothing reaches the loopback server.
	get("system", false)
	oldLookup := lookupIPAddr
	lookupIPAddr = func(_ context.Context, host string) ([]net.IPAddr, error) {
		if slices.Contains(hosts, host) {
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
		}
		return nil, errors.New("unexpected host " + host)
	}
	t.Cleanup(func() { lookupIPAddr = oldLookup })
	get("inet_aton", true)
	if n := hits.Load(); n != 0 {
		t.Fatalf("the loopback server was reached %d times", n)
	}
}

// blockedSamples are literals in every range the guard refuses: the reserved
// list, the ranges net.IP reports as private or not global unicast, and their
// IPv4-mapped IPv6 forms.
func blockedSamples() []netip.Addr {
	prefixes := slices.Clone(netaddr.ReservedPrefixes)
	for _, p := range []string{"10.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16", "172.16.0.0/12",
		"192.168.0.0/16", "224.0.0.0/4", "::/128", "::1/128", "fc00::/7", "fe80::/10", "ff00::/8"} {
		prefixes = append(prefixes, netip.MustParsePrefix(p))
	}
	var out []netip.Addr
	for _, p := range prefixes {
		first := p.Masked().Addr()
		if p.IsSingleIP() {
			out = append(out, first)
			continue
		}
		out = append(out, first.Next())
		last := first
		for range 3 {
			last = last.Next()
		}
		out = append(out, last)
		if first.Is4() {
			out = append(out, netip.AddrFrom16(first.Next().As16()))
		}
	}
	return out
}

// The guard and the app origin rule (model.AppOriginNeedsHTTPAllowance) must
// agree on every literal, or an app installed at one while
// ECONUMO_APPS_ALLOW_HTTP was on would stay active after it is turned off.
func TestAddressAllowed_AgreesWithAppOriginRule(t *testing.T) {
	samples := blockedSamples()
	for _, s := range []string{"8.8.8.8", "1.1.1.1", "2606:4700::1111", "::ffff:8.8.8.8"} {
		samples = append(samples, netip.MustParseAddr(s))
	}
	for _, a := range samples {
		allowed := AddressAllowed(net.IP(a.AsSlice()))
		host := a.String()
		if a.Is6() {
			host = "[" + host + "]"
		}
		if needs := model.AppOriginNeedsHTTPAllowance("https://" + host); needs == allowed {
			t.Errorf("%s: guard allows %v, app origin rule needs the allowance %v", a, allowed, needs)
		}
	}
	for _, a := range blockedSamples() {
		if AddressAllowed(net.IP(a.AsSlice())) {
			t.Errorf("%s is allowed", a)
		}
	}
}

func TestNewClient_NoProxyOnUnguardedClient(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://proxy.invalid:3128")
	c := NewClient(Options{AllowPrivate: true, NoProxy: true})
	if tt, ok := c.Transport.(*http.Transport); !ok || tt.Proxy != nil {
		t.Fatalf("transport %T keeps a proxy", c.Transport)
	}
}

func TestGet_Non200CarriesTheStatus(t *testing.T) {
	srv, _ := countingServer(t, http.NotFound)
	_, _, err := Get(context.Background(), trusted(), srv.URL, "", 1024)
	var se *StatusError
	if !errors.Is(err, ErrStatus) || !errors.As(err, &se) || se.Code != http.StatusNotFound {
		t.Fatalf("err = %v, want a StatusError with code 404", err)
	}
}

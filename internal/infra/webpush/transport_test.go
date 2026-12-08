package webpush

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type dialLog struct {
	mu    sync.Mutex
	addrs []string
}

func (d *dialLog) hook(next func(ctx context.Context, network, addr string) (net.Conn, error)) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		d.mu.Lock()
		d.addrs = append(d.addrs, addr)
		d.mu.Unlock()
		if next == nil {
			return nil, errors.New("test: dial refused")
		}
		return next(ctx, network, addr)
	}
}

func (d *dialLog) list() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.addrs...)
}

func fixedResolver(addrs ...string) func(context.Context, string) ([]netip.Addr, error) {
	return func(context.Context, string) ([]netip.Addr, error) {
		out := make([]netip.Addr, 0, len(addrs))
		for _, a := range addrs {
			out = append(out, netip.MustParseAddr(a))
		}
		return out, nil
	}
}

func TestTransport_RefusesNonPublicAnswers(t *testing.T) {
	h := newHarness(t)
	cases := map[string][]string{
		"mixed":         {"8.8.8.8", "10.0.0.1"},
		"loopback v4":   {"127.0.0.1"},
		"private":       {"10.0.0.1"},
		"loopback v6":   {"::1"},
		"link-local":    {"169.254.1.1"},
		"mapped v4":     {"::ffff:10.0.0.1"},
		"cgnat":         {"100.64.0.1"},
		"nat64 private": {"64:ff9b::a00:1"},
		"empty":         {},
	}
	for name, answer := range cases {
		t.Run(name, func(t *testing.T) {
			log := &dialLog{}
			c := newClient(h.signer, h.clock.now, transportConfig{
				resolve: fixedResolver(answer...),
				allowed: publicAddress,
				timeout: 5 * time.Second,
			}).(*client)
			c.dial = log.hook(nil)
			m := h.message(time.Hour)
			m.Endpoint = "https://push.example.test/x"
			err := c.Send(context.Background(), m)
			if !errors.Is(err, ErrTemporary) {
				t.Fatalf("want ErrTemporary, got %v", err)
			}
			if statusOf(err) != 0 {
				t.Fatal("pre-transmission error carries a status")
			}
			if got := log.list(); len(got) != 0 {
				t.Fatalf("dialed %v", got)
			}
		})
	}
}

func TestTransport_ResolverError(t *testing.T) {
	h := newHarness(t)
	c := newClient(h.signer, h.clock.now, transportConfig{
		resolve: func(context.Context, string) ([]netip.Addr, error) { return nil, errors.New("nxdomain") },
		allowed: publicAddress,
		timeout: 5 * time.Second,
	}).(*client)
	m := h.message(time.Hour)
	m.Endpoint = "https://push.example.test/x"
	if err := c.Send(context.Background(), m); !errors.Is(err, ErrTemporary) {
		t.Fatalf("got %v", err)
	}
}

func TestPublicAddress(t *testing.T) {
	for _, a := range []string{"8.8.8.8", "1.1.1.1", "2001:4860:4860::8888", "::ffff:8.8.8.8"} {
		if !publicAddress(netip.MustParseAddr(a)) {
			t.Errorf("%s refused", a)
		}
	}
	for _, a := range []string{"0.0.0.0", "127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254",
		"100.64.0.1", "192.0.0.1", "198.18.0.1", "240.0.0.1", "255.255.255.255", "224.0.0.1",
		"::", "::1", "fe80::1", "fc00::1", "ff02::1", "64:ff9b::808:808", "64:ff9b:1::1", "::ffff:127.0.0.1",
		"0.0.0.1", "192.0.2.1", "198.51.100.1", "203.0.113.1", "192.88.99.1", "2001:db8::1", "3fff::1",
		"2001::1", "2002:c0a8:101::1", "100::1"} {
		if publicAddress(netip.MustParseAddr(a)) {
			t.Errorf("%s allowed", a)
		}
	}
}

func serverPort(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Port()
}

func TestTransport_DialsCheckedAddressAndVerifiesOriginalHost(t *testing.T) {
	h := newHarness(t)
	port := serverPort(t, h.srv.URL)
	loopbackOnly := func(a netip.Addr) bool { return a.IsLoopback() }

	log := &dialLog{}
	c := newClient(h.signer, h.clock.now, transportConfig{
		resolve: func(_ context.Context, host string) ([]netip.Addr, error) {
			if host == "example.com" || host == "other.test" {
				return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
			}
			return nil, errors.New("unknown host")
		},
		allowed: loopbackOnly,
		rootCAs: poolOf(h.srv),
		timeout: 5 * time.Second,
	}).(*client)
	c.dial = log.hook(c.dial)

	m := h.message(time.Hour)
	m.Endpoint = "https://example.com:" + port + "/push/x"
	if err := c.Send(context.Background(), m); err != nil {
		t.Fatalf("send: %v", err)
	}
	if got := log.list(); len(got) != 1 || got[0] != "127.0.0.1:"+port {
		t.Fatalf("dials %v", got)
	}
	reqs := h.seen()
	if len(reqs) != 1 || reqs[0].host != "example.com:"+port {
		t.Fatalf("requests %+v", reqs)
	}

	// The test certificate names example.com and 127.0.0.1 but not
	// other.test: a handshake verified against the dialed address would pass.
	h.reset()
	m.Endpoint = "https://other.test:" + port + "/push/x"
	if err := c.Send(context.Background(), m); !errors.Is(err, ErrTemporary) {
		t.Fatalf("unverified host: %v", err)
	}
	if n := len(h.seen()); n != 0 {
		t.Fatalf("%d requests", n)
	}
}

type countingReader struct {
	r io.Reader
	n *atomic.Int64
}

func (c countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n.Add(int64(n))
	return n, err
}

func TestTransport_ReadsAtMost4KiB(t *testing.T) {
	h := newHarness(t)
	h.setHandler(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		chunk := make([]byte, 32<<10)
		for i := 0; i < 32; i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	})
	var n atomic.Int64
	h.c.wrapBody = func(r io.Reader) io.Reader { return countingReader{r: r, n: &n} }
	if err := h.c.Send(context.Background(), h.message(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := n.Load(); got > 4096 || got == 0 {
		t.Fatalf("read %d bytes", got)
	}
}

func TestTransport_TimeoutAfterWriteIsUnknown(t *testing.T) {
	h := newHarness(t)
	short := h.build(func(c *transportConfig) { c.timeout = 200 * time.Millisecond })
	release := make(chan struct{})
	defer close(release)
	h.setHandler(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	if err := short.Send(context.Background(), h.message(time.Hour)); !errors.Is(err, ErrUnknown) {
		t.Fatalf("got %v", err)
	}
	if n := len(h.seen()); n != 1 {
		t.Fatalf("%d requests", n)
	}
}

func TestTransport_ClosedServerIsTemporary(t *testing.T) {
	h := newHarness(t)
	m := h.message(time.Hour)
	h.srv.Close()
	if err := h.c.Send(context.Background(), m); !errors.Is(err, ErrTemporary) {
		t.Fatalf("got %v", err)
	}
}

// A push service with several public addresses is reached through the next
// one when the first does not answer.
func TestTransport_TriesTheNextCheckedAddress(t *testing.T) {
	h := newHarness(t)
	port := serverPort(t, h.srv.URL)
	log := &dialLog{}
	c := newClient(h.signer, h.clock.now, transportConfig{
		resolve: fixedResolver("127.0.0.2", "127.0.0.1"),
		allowed: func(a netip.Addr) bool { return a.IsLoopback() },
		rootCAs: poolOf(h.srv),
		timeout: 5 * time.Second,
	}).(*client)
	next := c.dial
	c.dial = log.hook(func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == "127.0.0.2:"+port {
			return nil, errors.New("test: connection refused")
		}
		return next(ctx, network, addr)
	})

	m := h.message(time.Hour)
	m.Endpoint = "https://example.com:" + port + "/push/x"
	if err := c.Send(context.Background(), m); err != nil {
		t.Fatalf("send: %v", err)
	}
	if got := log.list(); len(got) != 2 || got[0] != "127.0.0.2:"+port || got[1] != "127.0.0.1:"+port {
		t.Fatalf("dials %v", got)
	}
	if n := len(h.seen()); n != 1 {
		t.Fatalf("%d requests", n)
	}
}

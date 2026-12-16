// Package safefetch fetches user-supplied addresses without letting them
// reach the server's own network: loopback admin ports, LAN services, cloud
// metadata endpoints.
package safefetch

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/shared/netaddr"
)

// The errors are deliberately static: they travel back out of
// http.Client.Do, and anything derived from the request would carry the URL
// and whatever credentials or query it holds.
var (
	ErrBlockedAddress = errors.New("address is not publicly routable")
	ErrTooLarge       = errors.New("response is larger than allowed")
	ErrStatus         = errors.New("unexpected response status")
	ErrRedirect       = errors.New("redirect to another origin refused")
)

// StatusError is ErrStatus with the status that caused it.
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return ErrStatus.Error() }

func (e *StatusError) Is(target error) bool { return target == ErrStatus }

var (
	lookupIPAddr = net.DefaultResolver.LookupIPAddr
	dialContext  = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
)

type Options struct {
	Timeout      time.Duration
	AllowPrivate bool
	// NoProxy drops the environment's proxy from a client that AllowPrivate
	// leaves unguarded (an address a user gave); a guarded client never has one.
	NoProxy             bool
	SameOriginRedirects int
}

func NewClient(opts Options) *http.Client {
	base := http.DefaultTransport.(*http.Transport).Clone()
	var rt http.RoundTripper = base
	if !opts.AllowPrivate {
		// Through a proxy the dial check would only ever see the proxy's
		// address, never the target's.
		base.Proxy = nil
		rt = GuardTransport(base)
	} else if opts.NoProxy {
		base.Proxy = nil
	}
	maxHops := opts.SameOriginRedirects
	return &http.Client{
		Transport: rt,
		Timeout:   opts.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if origin(req.URL) != origin(via[0].URL) {
				return ErrRedirect
			}
			if len(via) > maxHops {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
}

func origin(u *url.URL) string {
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Hostname()) + ":" + port
}

func Get(ctx context.Context, c *http.Client, rawURL, accept string, maxBytes int64) (body []byte, contentType string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", withoutURL(err)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, "", withoutURL(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return nil, "", &StatusError{Code: resp.StatusCode}
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", withoutURL(err)
	}
	if int64(len(body)) > maxBytes {
		return nil, "", ErrTooLarge
	}
	return body, resp.Header.Get("Content-Type"), nil
}

func withoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

// GuardTransport refuses every address that is not globally routable. It
// leaves base's Proxy as it is.
func GuardTransport(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	t, ok := base.(*http.Transport)
	if !ok {
		// No dialer to install on a caller's own round tripper, so the host
		// is resolved and checked before the request is handed over.
		return checkedRoundTripper{next: base}
	}
	clone := t.Clone()
	clone.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, ErrBlockedAddress
		}
		ips, err := resolveAllowed(ctx, host)
		if err != nil {
			return nil, err
		}
		var lastErr error = ErrBlockedAddress
		for _, a := range ips {
			// Dial the address that was just checked rather than the name:
			// a second resolution reopens the window a rebinding answer needs.
			conn, derr := dialContext(ctx, network, net.JoinHostPort(a.IP.String(), port))
			if derr == nil {
				return conn, nil
			}
			lastErr = derr
		}
		return nil, lastErr
	}
	return clone
}

type checkedRoundTripper struct{ next http.RoundTripper }

func (c checkedRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if _, err := resolveAllowed(req.Context(), req.URL.Hostname()); err != nil {
		return nil, err
	}
	return c.next.RoundTrip(req)
}

func AddressAllowed(ip net.IP) bool {
	a, ok := netip.AddrFromSlice(ip)
	return ok && netaddr.Public(a)
}

func resolveAllowed(ctx context.Context, host string) ([]net.IPAddr, error) {
	ips, err := lookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		return nil, ErrBlockedAddress
	}
	for _, a := range ips {
		// One blocked answer condemns the whole host: otherwise a rebinding
		// record only has to win a retry.
		if !AddressAllowed(a.IP) {
			return nil, ErrBlockedAddress
		}
	}
	return ips, nil
}

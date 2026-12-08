package webpush

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	clientTimeout = 15 * time.Second
	// MinTTL is the fewest seconds of TTL a push is sent with; below it the
	// message is not worth sending.
	MinTTL   = 60
	maxDrain = 4 << 10

	maxRetryAfterSecs = 7 * 24 * 3600
)

// Message is one push to one subscription. Deadline bounds the push
// service's retention (the TTL header).
type Message struct {
	Endpoint string
	P256dh   *ecdh.PublicKey
	Auth     []byte
	Payload  []byte
	Deadline time.Time
}

type Client interface {
	Send(ctx context.Context, m Message) error
}

type client struct {
	signer *Signer
	now    func() time.Time
	cfg    transportConfig
	http   *http.Client

	dial     func(ctx context.Context, network, addr string) (net.Conn, error)
	wrapBody func(io.Reader) io.Reader
}

// New returns the production client: system resolver and roots, public
// addresses only, no proxy, no redirects, 15 s per request.
func New(signer *Signer, now func() time.Time) Client {
	return newClient(signer, now, transportConfig{
		resolve: systemResolve,
		allowed: publicAddress,
		timeout: clientTimeout,
	})
}

func newClient(signer *Signer, now func() time.Time, cfg transportConfig) Client {
	c := &client{signer: signer, now: now, cfg: cfg}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	c.dial = dialer.DialContext
	c.http = &http.Client{
		Transport: c.newTransport(),
		Timeout:   cfg.timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return c
}

var (
	errEncrypt = &classError{"webpush: payload could not be encrypted", ErrPermanent}
	errRequest = &classError{"webpush: request could not be built", ErrPermanent}
	errSign    = &classError{"webpush: VAPID signing failed", ErrTemporary}
)

type classError struct {
	msg   string
	class error
}

func (e *classError) Error() string { return e.msg }
func (e *classError) Unwrap() error { return e.class }

func (c *client) Send(ctx context.Context, m Message) error {
	if m.P256dh == nil {
		return errEncrypt
	}
	body, err := Encrypt(m.Payload, m.P256dh, m.Auth)
	if err != nil {
		return errEncrypt
	}
	audience := Audience(m.Endpoint)
	if audience == "" {
		return errRequest
	}
	authorization, err := c.signer.Authorization(audience)
	if err != nil {
		return errSign
	}
	if c.cfg.beforeDo != nil {
		c.cfg.beforeDo()
	}
	ttl := int64(m.Deadline.Sub(c.now()) / time.Second)
	if ttl < MinTTL {
		return ErrNotAttempted
	}

	var connected atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }}
	req, err := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodPost, m.Endpoint, bytes.NewReader(body))
	if err != nil {
		return errRequest
	}
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.FormatInt(ttl, 10))
	req.Header.Set("Urgency", "high")
	req.Header.Set("Authorization", authorization)

	resp, err := c.http.Do(req)
	if err != nil {
		// DNS, the address check, the dial and the TLS handshake all come
		// before GotConn, so nothing was sent; after it the request may have
		// been delivered.
		if connected.Load() {
			return ErrUnknown
		}
		return ErrTemporary
	}
	var r io.Reader = resp.Body
	if c.wrapBody != nil {
		r = c.wrapBody(r)
	}
	// Drained only so the connection can be reused; a failure here does not
	// change the answer already received.
	_, _ = io.Copy(io.Discard, io.LimitReader(r, maxDrain))
	_ = resp.Body.Close()
	return c.classify(resp)
}

func (c *client) classify(resp *http.Response) error {
	code := resp.StatusCode
	switch {
	case code == http.StatusCreated || code == http.StatusOK || code == http.StatusAccepted:
		return nil
	case code == http.StatusNotFound || code == http.StatusGone:
		return &StatusError{Code: code, Class: ErrGone}
	case code == http.StatusTooManyRequests:
		if after, ok := c.retryAfter(resp.Header.Get("Retry-After")); ok {
			return &RetryAfterError{Code: code, After: after}
		}
		return &StatusError{Code: code, Class: ErrTemporary}
	case code == http.StatusServiceUnavailable:
		// Without Retry-After a 503 may come from a gateway that lost an
		// accepted request.
		if after, ok := c.retryAfter(resp.Header.Get("Retry-After")); ok {
			return &RetryAfterError{Code: code, After: after}
		}
		return &StatusError{Code: code, Class: ErrUnknown}
	case code == http.StatusForbidden:
		return &StatusError{Code: code, Class: ErrForbidden}
	case code == http.StatusRequestTimeout:
		return &StatusError{Code: code, Class: ErrUnknown}
	case code >= 300 && code < 500:
		return &StatusError{Code: code, Class: ErrPermanent}
	default:
		return &StatusError{Code: code, Class: ErrUnknown}
	}
}

func (c *client) retryAfter(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.ParseInt(v, 10, 64); err == nil {
		if secs < 0 {
			return 0, false
		}
		// Capped (both forms) so the conversion cannot overflow; any wait
		// this long is past every delivery deadline anyway.
		return time.Duration(min(secs, maxRetryAfterSecs)) * time.Second, true
	}
	at, err := http.ParseTime(v)
	if err != nil {
		return 0, false
	}
	return min(max(at.Sub(c.now()), 0), maxRetryAfterSecs*time.Second), true
}

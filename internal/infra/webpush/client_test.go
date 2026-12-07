package webpush

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	pathToken       = "SECRETPATHTOKEN"
	payloadSentinel = "PAYLOADSENTINEL"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type recorded struct {
	header http.Header
	host   string
	body   []byte
}

type harness struct {
	srv    *httptest.Server
	c      *client
	clock  *fakeClock
	signer *Signer
	uaPriv *ecdh.PrivateKey
	auth   []byte
	vapid  *ecdsa.PrivateKey

	mu       sync.Mutex
	requests []recorded
	handle   func(w http.ResponseWriter, r *http.Request)
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{clock: &fakeClock{t: time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)}}
	h.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.requests = append(h.requests, recorded{header: r.Header.Clone(), host: r.Host, body: body})
		handle := h.handle
		h.mu.Unlock()
		if handle == nil {
			w.WriteHeader(http.StatusCreated)
			return
		}
		handle(w, r)
	}))
	t.Cleanup(h.srv.Close)

	var err error
	if h.vapid, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
		t.Fatal(err)
	}
	if h.uaPriv, err = ecdh.P256().GenerateKey(rand.Reader); err != nil {
		t.Fatal(err)
	}
	h.auth = make([]byte, 16)
	if _, err := rand.Read(h.auth); err != nil {
		t.Fatal(err)
	}
	h.signer = NewSigner(h.vapid, "https://econumo.example", h.clock.now)
	h.c = h.build(nil)
	return h
}

func (h *harness) build(mod func(*transportConfig)) *client {
	cfg := transportConfig{
		resolve: literalResolver,
		allowed: func(netip.Addr) bool { return true },
		rootCAs: poolOf(h.srv),
		timeout: 5 * time.Second,
	}
	if mod != nil {
		mod(&cfg)
	}
	return newClient(h.signer, h.clock.now, cfg).(*client)
}

func literalResolver(_ context.Context, host string) ([]netip.Addr, error) {
	a, err := netip.ParseAddr(host)
	if err != nil {
		return nil, err
	}
	return []netip.Addr{a}, nil
}

func poolOf(srv *httptest.Server) *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(srv.Certificate())
	return p
}

func (h *harness) message(deadline time.Duration) Message {
	return Message{
		Endpoint: h.srv.URL + "/push/" + pathToken,
		P256dh:   h.uaPriv.PublicKey(),
		Auth:     h.auth,
		Payload:  []byte(`{"title":"` + payloadSentinel + `"}`),
		Deadline: h.clock.now().Add(deadline),
	}
}

func (h *harness) setHandler(f func(w http.ResponseWriter, r *http.Request)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.handle = f
}

func (h *harness) seen() []recorded {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]recorded(nil), h.requests...)
}

func (h *harness) reset() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.requests = nil
}

func statusOf(err error) int {
	var se *StatusError
	if errors.As(err, &se) {
		return se.Code
	}
	var re *RetryAfterError
	if errors.As(err, &re) {
		return re.Code
	}
	return 0
}

func TestClient_Classification(t *testing.T) {
	h := newHarness(t)

	type want struct {
		class      error
		retryAfter time.Duration
	}
	httpDate := h.clock.now().Add(2 * time.Minute).Format(http.TimeFormat)
	farDate := h.clock.now().AddDate(1, 0, 0).Format(http.TimeFormat)
	cases := []struct {
		name   string
		status int
		header map[string]string
		want   want
	}{
		{"201", 201, nil, want{}},
		{"200", 200, nil, want{}},
		{"202", 202, nil, want{}},
		{"204", 204, nil, want{class: ErrUnknown}},
		{"404", 404, nil, want{class: ErrGone}},
		{"410", 410, nil, want{class: ErrGone}},
		{"429 seconds", 429, map[string]string{"Retry-After": "30"}, want{class: ErrTemporary, retryAfter: 30 * time.Second}},
		{"429 date", 429, map[string]string{"Retry-After": httpDate}, want{class: ErrTemporary, retryAfter: 2 * time.Minute}},
		{"429 far date", 429, map[string]string{"Retry-After": farDate}, want{class: ErrTemporary, retryAfter: 7 * 24 * time.Hour}},
		{"429 bare", 429, nil, want{class: ErrTemporary}},
		{"503 retry", 503, map[string]string{"Retry-After": "45"}, want{class: ErrTemporary, retryAfter: 45 * time.Second}},
		{"503 bare", 503, nil, want{class: ErrUnknown}},
		{"503 garbage retry", 503, map[string]string{"Retry-After": "soon"}, want{class: ErrUnknown}},
		{"500", 500, nil, want{class: ErrUnknown}},
		{"502", 502, nil, want{class: ErrUnknown}},
		{"504", 504, nil, want{class: ErrUnknown}},
		{"408", 408, nil, want{class: ErrUnknown}},
		{"403", 403, nil, want{class: ErrForbidden}},
		{"400", 400, nil, want{class: ErrPermanent}},
		{"401", 401, nil, want{class: ErrPermanent}},
		{"413", 413, nil, want{class: ErrPermanent}},
		{"418", 418, nil, want{class: ErrPermanent}},
		{"301", 301, map[string]string{"Location": "/elsewhere"}, want{class: ErrPermanent}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h.reset()
			h.setHandler(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/elsewhere" {
					w.WriteHeader(http.StatusCreated)
					return
				}
				for k, v := range tc.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
			})
			m := h.message(time.Hour)
			err := h.c.Send(context.Background(), m)

			if tc.want.class == nil {
				if err != nil {
					t.Fatalf("want nil, got %v", err)
				}
			} else {
				if !errors.Is(err, tc.want.class) {
					t.Fatalf("want %v, got %v", tc.want.class, err)
				}
				if got := statusOf(err); got != tc.status {
					t.Fatalf("status %d, want %d", got, tc.status)
				}
			}
			var ra *RetryAfterError
			isRA := errors.As(err, &ra)
			if tc.want.retryAfter > 0 {
				if !isRA || ra.After != tc.want.retryAfter {
					t.Fatalf("retry-after: %v", err)
				}
			} else if isRA {
				t.Fatalf("unexpected RetryAfterError %v", err)
			}
			if tc.status == 403 && !errors.Is(err, ErrPermanent) {
				t.Fatal("403 must also be permanent")
			}
			if tc.status == 404 || tc.status == 410 {
				if errors.Is(err, ErrPermanent) {
					t.Fatal("gone must not be permanent")
				}
			}

			reqs := h.seen()
			if len(reqs) != 1 {
				t.Fatalf("%d requests reached the server", len(reqs))
			}
			checkRequest(t, h, m, reqs[0])
		})
	}
}

func checkRequest(t *testing.T, h *harness, m Message, r recorded) {
	t.Helper()
	for k, v := range map[string]string{
		"Content-Encoding": "aes128gcm",
		"Content-Type":     "application/octet-stream",
		"Ttl":              "3600",
		"Urgency":          "high",
	} {
		if got := r.header.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if _, ok := r.header["Topic"]; ok {
		t.Error("Topic header sent")
	}
	wantAuth, err := h.signer.Authorization(Audience(m.Endpoint))
	if err != nil {
		t.Fatal(err)
	}
	if got := r.header.Get("Authorization"); got != wantAuth || !strings.HasPrefix(got, "vapid t=") {
		t.Errorf("Authorization = %q", got)
	}
	plain, err := decrypt(r.body, h.uaPriv, h.auth)
	if err != nil {
		t.Fatalf("body does not decrypt: %v", err)
	}
	if !bytes.Equal(plain, m.Payload) {
		t.Fatalf("payload %q", plain)
	}
}

func TestClient_TTLAtTransmission(t *testing.T) {
	h := newHarness(t)

	advancing := h.build(func(c *transportConfig) { c.beforeDo = func() { h.clock.advance(2 * time.Second) } })
	err := advancing.Send(context.Background(), h.message(61*time.Second))
	if !errors.Is(err, ErrNotAttempted) {
		t.Fatalf("want ErrNotAttempted, got %v", err)
	}
	if n := len(h.seen()); n != 0 {
		t.Fatalf("%d requests reached the server", n)
	}

	err = advancing.Send(context.Background(), h.message(62*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	reqs := h.seen()
	if len(reqs) != 1 || reqs[0].header.Get("TTL") != "60" {
		t.Fatalf("requests %d, TTL %q", len(reqs), reqs[0].header.Get("TTL"))
	}

	h.reset()
	if err := h.c.Send(context.Background(), h.message(3600*time.Second+900*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if got := h.seen()[0].header.Get("TTL"); got != "3600" {
		t.Fatalf("TTL %q", got)
	}
}

func TestClient_EncryptFailureIsPermanentAndQuiet(t *testing.T) {
	h := newHarness(t)
	m := h.message(time.Hour)
	m.Payload = bytes.Repeat([]byte("x"), 5000)
	err := h.c.Send(context.Background(), m)
	if !errors.Is(err, ErrPermanent) {
		t.Fatalf("got %v", err)
	}
	if n := len(h.seen()); n != 0 {
		t.Fatalf("%d requests", n)
	}
}

func TestClient_ErrorsCarryNoSecrets(t *testing.T) {
	h := newHarness(t)
	m := h.message(time.Hour)
	authHeader, err := h.signer.Authorization(Audience(m.Endpoint))
	if err != nil {
		t.Fatal(err)
	}
	secrets := []string{
		m.Endpoint,
		h.srv.URL,
		pathToken,
		payloadSentinel,
		authHeader,
		strings.TrimPrefix(strings.SplitN(authHeader, ",", 2)[0], "vapid t="),
		base64.RawURLEncoding.EncodeToString(h.auth),
		base64.RawURLEncoding.EncodeToString(h.uaPriv.PublicKey().Bytes()),
		PublicKeyB64(h.vapid),
	}
	check := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s: no error", name)
		}
		for _, s := range secrets {
			if strings.Contains(err.Error(), s) {
				t.Errorf("%s: error %q carries a secret", name, err)
			}
		}
	}

	for _, status := range []int{400, 403, 410, 429} {
		h.setHandler(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(status)
		})
		check(http.StatusText(status), h.c.Send(context.Background(), m))
	}

	short := h.build(func(c *transportConfig) { c.timeout = 200 * time.Millisecond })
	release := make(chan struct{})
	h.setHandler(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	err = short.Send(context.Background(), m)
	close(release)
	if !errors.Is(err, ErrUnknown) {
		t.Fatalf("timeout: %v", err)
	}
	check("timeout", err)

	dead := httptest.NewTLSServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	md := m
	md.Endpoint = deadURL + "/push/" + pathToken
	secrets = append(secrets, md.Endpoint, deadURL)
	err = h.c.Send(context.Background(), md)
	if !errors.Is(err, ErrTemporary) {
		t.Fatalf("refused dial: %v", err)
	}
	check("refused dial", err)
}

func TestNew_ProductionDefaults(t *testing.T) {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	c := New(NewSigner(k, "https://econumo.example", time.Now), time.Now).(*client)
	if c.http.Timeout != 15*time.Second || c.cfg.beforeDo != nil || c.cfg.rootCAs != nil {
		t.Fatalf("defaults: timeout %v", c.http.Timeout)
	}
	tr := c.http.Transport.(*http.Transport)
	if tr.Proxy != nil {
		t.Fatal("proxy set")
	}
	if c.http.CheckRedirect == nil {
		t.Fatal("redirects followed")
	}
	if c.cfg.allowed(netip.MustParseAddr("10.0.0.1")) || !c.cfg.allowed(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("production predicate")
	}
}

func TestFake(t *testing.T) {
	f := &Fake{}
	if err := f.Send(context.Background(), Message{Endpoint: "a"}); err != nil {
		t.Fatal(err)
	}
	f.Result = func(m Message) error {
		if m.Endpoint == "b" {
			return ErrGone
		}
		return nil
	}
	if err := f.Send(context.Background(), Message{Endpoint: "b"}); !errors.Is(err, ErrGone) {
		t.Fatal(err)
	}
	got := f.Messages()
	if len(got) != 2 || got[0].Endpoint != "a" || got[1].Endpoint != "b" {
		t.Fatalf("%+v", got)
	}
}

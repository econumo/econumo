package repo

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
)

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func ratesByCode(t *testing.T, rates []model.RateInput) map[string]model.RateInput {
	t.Helper()
	out := map[string]model.RateInput{}
	for _, r := range rates {
		if _, dup := out[r.Code]; dup {
			t.Fatalf("code %s returned twice", r.Code)
		}
		out[r.Code] = r
	}
	return out
}

// captureLogs routes slog at DEBUG into a buffer for the test's duration.
// Tests that use it must not run in parallel.
func captureLogs(t *testing.T) *lockedBuffer {
	t.Helper()
	buf := &lockedBuffer{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNewRateLoader_PicksProvider(t *testing.T) {
	now := fixedNow(day(2026, 12, 20))
	cases := map[string]any{
		"":                  &Loader{},
		"openexchangerates": &Loader{},
		"frankfurter":       &FrankfurterLoader{},
		"ecb":               &ECBLoader{},
	}
	for provider, want := range cases {
		l, err := NewRateLoader(provider, "https://example.test", "key", now)
		if err != nil {
			t.Fatalf("NewRateLoader(%q): %v", provider, err)
		}
		switch want.(type) {
		case *Loader:
			if _, ok := l.(*Loader); !ok {
				t.Errorf("NewRateLoader(%q) = %T, want *Loader", provider, l)
			}
		case *FrankfurterLoader:
			if _, ok := l.(*FrankfurterLoader); !ok {
				t.Errorf("NewRateLoader(%q) = %T, want *FrankfurterLoader", provider, l)
			}
		case *ECBLoader:
			if _, ok := l.(*ECBLoader); !ok {
				t.Errorf("NewRateLoader(%q) = %T, want *ECBLoader", provider, l)
			}
		}
	}
	if _, err := NewRateLoader("nope", "https://example.test", "", now); err == nil {
		t.Fatal("NewRateLoader(nope) succeeded, want an error")
	}
}

func TestNewRateLoader_ClientsHaveTimeout(t *testing.T) {
	now := fixedNow(day(2026, 12, 20))
	f, _ := NewRateLoader("frankfurter", "https://example.test", "", now)
	e, _ := NewRateLoader("ecb", "https://example.test", "", now)
	if got := f.(*FrankfurterLoader).client.Timeout; got != 30*time.Second {
		t.Errorf("frankfurter timeout = %v", got)
	}
	if got := e.(*ECBLoader).client.Timeout; got != 30*time.Second {
		t.Errorf("ecb timeout = %v", got)
	}
}

func TestFormatRate_Bounds(t *testing.T) {
	cases := map[string]string{
		"0.93381":            "0.93381000",
		"1.0704":             "1.07040000",
		"99999999.5":         "99999999.50000000",
		"100000000":          "",
		"99999999.999999999": "",
		"NaN":                "",
		"Inf":                "",
		"-Inf":               "",
		"0.000000001":        "",
		"0":                  "",
		"-1":                 "",
		"N/A":                "",
		"":                   "",
	}
	for in, want := range cases {
		got, ok := formatRate(in)
		if want == "" {
			if ok {
				t.Errorf("formatRate(%q) = %q, want dropped", in, got)
			}
			continue
		}
		if !ok || got != want {
			t.Errorf("formatRate(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

func TestGetCapped_CancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return nil, r.Context().Err()
	})}
	_, err := getCapped(ctx, client, "https://example.test/x", 10, "test", "")
	if err == nil || !strings.Contains(err.Error(), "canceled") {
		t.Fatalf("want a cancellation error, got %v", err)
	}
}

func TestNewRateLoader_EmptyURLUsesPublicHost(t *testing.T) {
	now := fixedNow(day(2026, 12, 20))
	f, err := NewRateLoader("frankfurter", "", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.(*FrankfurterLoader).baseURL; got != "https://api.frankfurter.dev" {
		t.Errorf("frankfurter baseURL = %q", got)
	}
	e, err := NewRateLoader("ecb", "", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if got := e.(*ECBLoader).baseURL; got != "https://www.ecb.europa.eu" {
		t.Errorf("ecb baseURL = %q", got)
	}
}

func TestNewRateLoader_UnsupportedProviderNamed(t *testing.T) {
	_, err := NewRateLoader("nope", "https://example.test", "", fixedNow(day(2026, 12, 20)))
	if err == nil || err.Error() != `unsupported currency rates provider "nope"` {
		t.Fatalf("err = %v", err)
	}
}

// A provider or mirror that answers with a redirect must not bounce the loader to another host
// (127.0.0.1, a cloud metadata address) or down from https to http.
func TestLoaderClient_Redirects(t *testing.T) {
	ctx := context.Background()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("secret")) }))
	defer other.Close()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/elsewhere":
			http.Redirect(w, r, other.URL+"/x", http.StatusFound)
		case "/moved":
			http.Redirect(w, r, "/final", http.StatusMovedPermanently)
		case "/final":
			_, _ = w.Write([]byte("ok"))
		case "/loop":
			http.Redirect(w, r, srv.URL+"/loop", http.StatusFound)
		}
	}))
	defer srv.Close()
	client := newLoaderClient()

	body, err := getCapped(ctx, client, srv.URL+"/moved", 100, "test", "")
	if err != nil || string(body) != "ok" {
		t.Fatalf("same-host redirect: body %q, err %v; want it followed", body, err)
	}
	for _, path := range []string{"/elsewhere", "/loop"} {
		body, err := getCapped(ctx, client, srv.URL+path, 100, "test", "")
		if err == nil || string(body) == "secret" {
			t.Errorf("%s: body %q, err %v; want the redirect refused", path, body, err)
		} else if strings.Contains(err.Error(), other.URL) || strings.Contains(err.Error(), srv.URL) {
			t.Errorf("%s: the error quotes a URL: %v", path, err)
		}
	}
	if got := NewLoader("k", time.Now).client.CheckRedirect; got == nil {
		t.Error("the Open Exchange Rates client follows any redirect")
	}
}

func TestCheckRedirect_Rules(t *testing.T) {
	req := func(raw string) *http.Request {
		r, err := http.NewRequest(http.MethodGet, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	cases := []struct {
		from, to string
		hops     int
		ok       bool
	}{
		{"https://api.example.test/a", "https://api.example.test/b", 1, true},
		{"http://api.example.test/a", "http://api.example.test/b", 1, true},
		{"http://api.example.test/a", "https://api.example.test/b", 1, true},
		{"https://api.example.test/a", "http://api.example.test/b", 1, false},
		{"https://api.example.test/a", "https://169.254.169.254/b", 1, false},
		{"https://api.example.test/a", "https://api.example.test:8443/b", 1, false},
		{"https://api.example.test/a", "https://api.example.test/b", 3, true},
		{"https://api.example.test/a", "https://api.example.test/b", 4, false},
	}
	for _, tc := range cases {
		via := []*http.Request{req(tc.from)}
		for len(via) < tc.hops {
			via = append(via, req(tc.from))
		}
		err := checkRedirect(req(tc.to), via)
		if (err == nil) != tc.ok {
			t.Errorf("%s -> %s after %d: err %v, want ok=%v", tc.from, tc.to, tc.hops, err, tc.ok)
		}
		if err != nil && strings.Contains(err.Error(), "example.test") {
			t.Errorf("the redirect error quotes the host: %v", err)
		}
	}
}

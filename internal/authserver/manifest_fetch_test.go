package authserver

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/econumo/econumo/internal/model"
)

var pngLogo = append([]byte("\x89PNG\r\n\x1a\n"), []byte("rest of the image")...)

func manifestDoc(extra string) string {
	return `{"version":1,"name":"Notes","permissions":["read","write","import"],"page":"/app"` + extra + `}`
}

type appServer struct {
	*httptest.Server
	hits atomic.Int32
}

func serveApp(t *testing.T, manifest string, logoType string, logo []byte) *appServer {
	t.Helper()
	a := &appServer{}
	a.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.hits.Add(1)
		switch r.URL.Path {
		case model.AppManifestPath:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(manifest))
		case "/logo":
			w.Header().Set("Content-Type", logoType)
			_, _ = w.Write(logo)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(a.Close)
	return a
}

func TestHTTPFetcher_ReadsManifestAndPNGLogo(t *testing.T) {
	a := serveApp(t, manifestDoc(`,"logo":"/logo","icon":"wallet"`), "image/png", pngLogo)
	got, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, a.URL, globalFetchPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if got.Origin != a.URL || got.Manifest.Name != "Notes" || !slices.Equal(got.Manifest.Permissions, []string{"read", "write", "import"}) {
		t.Fatalf("fetched %+v", got)
	}
	if got.Logo == nil || got.Logo.Type != model.AppLogoPNG || !bytes.Equal(got.Logo.Data, pngLogo) {
		t.Fatalf("logo %+v", got.Logo)
	}
}

func TestHTTPFetcher_UntrustedRefusesLoopback(t *testing.T) {
	a := serveApp(t, manifestDoc(""), "", nil)
	_, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, a.URL, FetchPolicy{})
	if !errors.Is(err, ErrManifestUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if n := a.hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the loopback server", n)
	}
}

func TestHTTPFetcher_OversizeManifestIsInvalid(t *testing.T) {
	a := serveApp(t, strings.Repeat(" ", 64<<10+1), "", nil)
	if _, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, a.URL, globalFetchPolicy); !errors.Is(err, ErrManifestInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTPFetcher_UnparsableManifestIsInvalid(t *testing.T) {
	a := serveApp(t, `{"version":2}`, "", nil)
	if _, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, a.URL, globalFetchPolicy); !errors.Is(err, ErrManifestInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTPFetcher_Non200IsUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	if _, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, srv.URL, globalFetchPolicy); !errors.Is(err, ErrManifestUnavailable) {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTPFetcher_BadLogoTypeDropsLogo(t *testing.T) {
	a := serveApp(t, manifestDoc(`,"logo":"/logo"`), "text/html", []byte("<html></html>"))
	got, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, a.URL, globalFetchPolicy)
	if err != nil || got.Logo != nil {
		t.Fatalf("logo %+v err %v", got.Logo, err)
	}
}

func TestHTTPFetcher_PNGWithoutSignatureDropped(t *testing.T) {
	a := serveApp(t, manifestDoc(`,"logo":"/logo"`), "image/png", []byte("not a png"))
	got, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, a.URL, globalFetchPolicy)
	if err != nil || got.Logo != nil {
		t.Fatalf("logo %+v err %v", got.Logo, err)
	}
}

func TestHTTPFetcher_OversizeLogoDropped(t *testing.T) {
	a := serveApp(t, manifestDoc(`,"logo":"/logo"`), "image/png", append(pngLogo, make([]byte, 64<<10)...))
	got, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, a.URL, globalFetchPolicy)
	if err != nil || got.Logo != nil {
		t.Fatalf("logo %+v err %v", got.Logo, err)
	}
}

func TestHTTPFetcher_SVGLogoKept(t *testing.T) {
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)
	a := serveApp(t, manifestDoc(`,"logo":"/logo"`), "image/svg+xml; charset=utf-8", svg)
	got, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, a.URL, globalFetchPolicy)
	if err != nil || got.Logo == nil || got.Logo.Type != model.AppLogoSVG || !bytes.Equal(got.Logo.Data, svg) {
		t.Fatalf("logo %+v err %v", got.Logo, err)
	}
}

func TestHTTPFetcher_UnknownIconDropped(t *testing.T) {
	a := serveApp(t, manifestDoc(`,"icon":"not_an_icon_xyz"`), "", nil)
	got, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, a.URL, globalFetchPolicy)
	if err != nil || got.Manifest.Icon != "" {
		t.Fatalf("icon %q err %v", got.Manifest.Icon, err)
	}
}

func TestHTTPFetcher_RedirectToOtherOriginIsUnavailable(t *testing.T) {
	other := serveApp(t, manifestDoc(""), "", nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+model.AppManifestPath, http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	if _, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, srv.URL, globalFetchPolicy); !errors.Is(err, ErrManifestUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if n := other.hits.Load(); n != 0 {
		t.Fatalf("the other origin was reached %d times", n)
	}
}

func TestHTTPFetcher_AllowHTTPReadsLocalAppWithHTTPWebsite(t *testing.T) {
	a := serveApp(t, manifestDoc(`,"website":"http://192.168.1.5/about","logo":"/logo"`), "image/png", pngLogo)
	got, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, a.URL, allowHTTPPolicy)
	if err != nil || got.Manifest.Website != "http://192.168.1.5/about" || got.Logo == nil {
		t.Fatalf("fetched %+v err %v", got, err)
	}
	if _, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, a.URL, globalFetchPolicy); !errors.Is(err, ErrManifestInvalid) {
		t.Fatalf("without AllowHTTP the http website is invalid: %v", err)
	}
}

func TestHTTPFetcher_AllowHTTPStillRefusesRedirectToAnotherHost(t *testing.T) {
	other := serveApp(t, manifestDoc(""), "", nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(other.URL, "127.0.0.1", "localhost", 1)+model.AppManifestPath, http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	if _, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, srv.URL, allowHTTPPolicy); !errors.Is(err, ErrManifestUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if n := other.hits.Load(); n != 0 {
		t.Fatalf("the other host was reached %d times", n)
	}
}

// An address a user gave is never fetched through the environment's proxy;
// an operator's global app keeps the proxy it had.
func TestHTTPFetcher_UserAppsBypassTheProxy(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://proxy.invalid:3128")
	f := NewHTTPManifestFetcher(nil).(*httpManifestFetcher)
	transport := func(p FetchPolicy) *http.Transport {
		tt, ok := f.client(p).Transport.(*http.Transport)
		if !ok {
			t.Fatalf("%+v: transport %T", p, f.client(p).Transport)
		}
		return tt
	}
	if transport(allowHTTPPolicy).Proxy != nil {
		t.Error("a user app with ECONUMO_APPS_ALLOW_HTTP on goes through the proxy")
	}
	if transport(FetchPolicy{}).Proxy != nil {
		t.Error("a guarded user app goes through the proxy")
	}
	if transport(globalFetchPolicy).Proxy == nil {
		t.Error("a global app lost the environment's proxy")
	}
}

func referenceResetPage(t *testing.T) []byte {
	t.Helper()
	page, err := os.ReadFile("../../docs/apps/econumo-reset.html")
	if err != nil {
		t.Fatal(err)
	}
	return page
}

type resetApp struct {
	*httptest.Server
	resetHits, otherHits atomic.Int32
}

// serveResetApp serves an offline manifest with a logo, and reset at the
// reset page's address.
func serveResetApp(t *testing.T, manifest string, reset http.HandlerFunc) *resetApp {
	t.Helper()
	a := &resetApp{}
	a.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case model.AppManifestPath:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(manifest))
		case "/logo":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngLogo)
		case model.AppResetPath:
			a.resetHits.Add(1)
			reset(w, r)
		default:
			a.otherHits.Add(1)
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write(referenceResetPage(t))
		}
	}))
	t.Cleanup(a.Close)
	return a
}

func htmlPage(page []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	}
}

func TestHTTPFetcher_ResetPage(t *testing.T) {
	reference := referenceResetPage(t)
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHits.Add(1)
		htmlPage(reference)(w, r)
	}))
	t.Cleanup(other.Close)
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(code)
			_, _ = w.Write(reference)
		}
	}
	for _, tc := range []struct {
		name             string
		reset            http.HandlerFunc
		offline, unknown bool
	}{
		{name: "the reference page", reset: htmlPage(reference), offline: true},
		{name: "404", reset: status(http.StatusNotFound)},
		{name: "204", reset: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }},
		{name: "403", reset: status(http.StatusForbidden)},
		{name: "JSON", reset: func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(reference)
		}},
		{name: "no media type", reset: func(w http.ResponseWriter, _ *http.Request) {
			w.Header()["Content-Type"] = nil
			_, _ = w.Write(reference)
		}},
		{name: "a page without the marker", reset: htmlPage([]byte("<!doctype html><title>Notes</title><div id=root></div>"))},
		{name: "a page over 64 KB", reset: htmlPage(append(bytes.Clone(reference), bytes.Repeat([]byte(" "), model.AppResetMaxBytes)...))},
		{name: "a redirect to another origin", reset: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, other.URL+model.AppResetPath, http.StatusFound)
		}},
		{name: "a redirect on the same origin", reset: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/app/reset", http.StatusMovedPermanently)
		}},
		{name: "503", reset: status(http.StatusServiceUnavailable), unknown: true},
		{name: "500", reset: status(http.StatusInternalServerError), unknown: true},
		{name: "429", reset: status(http.StatusTooManyRequests), unknown: true},
		{name: "408", reset: status(http.StatusRequestTimeout), unknown: true},
		{name: "a closed connection", reset: func(w http.ResponseWriter, _ *http.Request) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}, unknown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := otherHits.Load()
			a := serveResetApp(t, manifestDoc(`,"logo":"/logo","offline":true`), tc.reset)
			got, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, a.URL, globalFetchPolicy)
			if err != nil {
				t.Fatal(err)
			}
			if got.Manifest.Offline != tc.offline || got.OfflineUnknown != tc.unknown {
				t.Fatalf("Offline %v OfflineUnknown %v, want %v %v", got.Manifest.Offline, got.OfflineUnknown, tc.offline, tc.unknown)
			}
			if got.Manifest.Name != "Notes" || got.Manifest.Page != "/app" || got.Logo == nil {
				t.Fatalf("the rest of the manifest was lost: %+v logo %v", got.Manifest, got.Logo)
			}
			if a.resetHits.Load() == 0 {
				t.Fatal("the reset page was not requested")
			}
			if n := a.otherHits.Load(); n != 0 {
				t.Fatalf("a redirect was followed on the same origin %d times", n)
			}
			if n := otherHits.Load() - before; n != 0 {
				t.Fatalf("another origin was reached %d times", n)
			}
		})
	}
}

func TestHTTPFetcher_ResetPageOnlyForOfflineApps(t *testing.T) {
	a := serveResetApp(t, manifestDoc(`,"logo":"/logo"`), htmlPage(referenceResetPage(t)))
	got, err := NewHTTPManifestFetcher(nil).FetchManifest(ctx, a.URL, globalFetchPolicy)
	if err != nil || got.Manifest.Offline || got.OfflineUnknown || got.Logo == nil {
		t.Fatalf("fetched %+v err %v", got, err)
	}
	if n := a.resetHits.Load(); n != 0 {
		t.Fatalf("the reset page was requested %d times", n)
	}
}

// The reset page goes through the policy's own client: a user's address keeps
// the guard, the timeout and the proxy setting; only redirects change.
func TestHTTPFetcher_ResetPageClientKeepsThePolicy(t *testing.T) {
	f := NewHTTPManifestFetcher(nil).(*httpManifestFetcher)
	for _, c := range []*http.Client{f.guarded, f.trusted, f.private} {
		r := resetClient(c)
		if r.Transport != c.Transport || r.Timeout != c.Timeout || r.CheckRedirect == nil {
			t.Fatalf("reset client %+v of %+v", r, c)
		}
	}
}

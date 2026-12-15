package authserver

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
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

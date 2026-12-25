package spa

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// newSPAFS builds a minimal built-SPA layout (index.html + one real asset)
// as an in-memory fs.FS.
func newSPAFS(t *testing.T) fstest.MapFS {
	t.Helper()
	return fstest.MapFS{
		"index.html":                {Data: []byte("<!doctype html><title>spa</title>")},
		"assets/econumo.abc123.svg": {Data: []byte("<svg/>")},
		"econumo-config.js":         {Data: []byte("window.econumoConfig={}")},
	}
}

func get(t *testing.T, h http.Handler, path string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Body.String()
}

func TestSPA_Serving(t *testing.T) {
	h := Handler(newSPAFS(t), nil)

	cases := []struct {
		name     string
		path     string
		wantCode int
		wantBody string // substring; "" = don't check
	}{
		{"existing asset", "/assets/econumo.abc123.svg", http.StatusOK, "<svg/>"},
		{"index served at root", "/", http.StatusOK, "<title>spa</title>"},
		{"client route -> index.html", "/accounts", http.StatusOK, "<title>spa</title>"},
		{"nested client route -> index.html", "/budget/123", http.StatusOK, "<title>spa</title>"},
		// The regression: a MISSING asset-looking path must 404, not return the SPA
		// shell — otherwise <object data>/<img> fallbacks break (the app logo bug).
		{"missing svg -> 404", "/~assets/econumo.svg", http.StatusNotFound, ""},
		{"missing js -> 404", "/assets/missing.js", http.StatusNotFound, ""},
		{"missing png -> 404", "/img/nope.png", http.StatusNotFound, ""},
		// API / internal routes never masquerade as the SPA shell.
		{"api 404", "/api/v1/whatever", http.StatusNotFound, ""},
		{"reserved internal 404", "/_/anything", http.StatusNotFound, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, body := get(t, h, tc.path)
			if code != tc.wantCode {
				t.Errorf("%s: code = %d, want %d", tc.path, code, tc.wantCode)
			}
			if tc.wantBody != "" && !strings.Contains(body, tc.wantBody) {
				t.Errorf("%s: body %q missing %q", tc.path, body, tc.wantBody)
			}
		})
	}
}

// Without an explicit Cache-Control, iOS home-screen web apps heuristically
// cache index.html across launches and keep serving a stale shell (pointing at
// old hashed bundles) long after a deploy. The shell and other non-fingerprinted
// files must force revalidation; Vite-fingerprinted /assets/ files are immutable.
func TestSPA_CacheHeaders(t *testing.T) {
	h := Handler(newSPAFS(t), nil)

	cases := []struct {
		name string
		path string
		want string
	}{
		{"index at root revalidates", "/", "no-cache"},
		{"index direct revalidates", "/index.html", "no-cache"},
		{"client route fallback revalidates", "/accounts", "no-cache"},
		{"runtime config revalidates", "/econumo-config.js", "no-cache"},
		{"hashed asset immutable", "/assets/econumo.abc123.svg", "public, max-age=31536000, immutable"},
		{"missing asset 404 not immutable", "/assets/missing.js", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if got := rec.Header().Get("Cache-Control"); got != tc.want {
				t.Errorf("%s: Cache-Control = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}

// When the caller supplies a config map (the production case: internal/web/router
// always builds a COMPLETE map, one entry per key, defaults filled in Go), the
// served document is generated entirely from it — no read of the dist file, no
// merge suffix. This is the whole point of Change 1: defaults move from JS to Go.
func TestSPA_RuntimeConfigOverride(t *testing.T) {
	h := Handler(newSPAFS(t), map[string]any{"ALLOW_REGISTRATION": true, "VERSION": nil})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/econumo-config.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	// encoding/json sorts map keys, so the document is deterministic.
	want := "window.econumoConfig = {\"ALLOW_REGISTRATION\":true,\"VERSION\":null};\n"
	if got := rec.Body.String(); got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
		t.Fatalf("Cache-Control = %q, want %q", got, "no-cache")
	}
	if got := rec.Header().Get("Content-Type"); got != "text/javascript; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
}

// Proves the served document does NOT come from the dist file when a config map
// is supplied: an FS whose econumo-config.js holds a completely different value
// must have no effect on the response — the map is the sole source.
func TestSPA_RuntimeConfigOverride_IgnoresDistFileContent(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":        {Data: []byte("<!doctype html>")},
		"econumo-config.js": {Data: []byte("window.econumoConfig={DIST_ONLY_MARKER:true};")},
	}
	h := Handler(fsys, map[string]any{"ALLOW_REGISTRATION": false})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/econumo-config.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "DIST_ONLY_MARKER") {
		t.Fatalf("body leaked dist file content: %q", body)
	}
	want := "window.econumoConfig = {\"ALLOW_REGISTRATION\":false};\n"
	if body != want {
		t.Fatalf("body = %q, want %q", body, want)
	}
}

// With a config map supplied, the handler never reads the dist file at all —
// a missing econumo-config.js in fsys is not an error (unlike the no-overrides
// fallback below, where the file IS the response).
func TestSPA_RuntimeConfigOverride_FileAbsentIsFine(t *testing.T) {
	fsys := fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}
	h := Handler(fsys, map[string]any{"ALLOW_REGISTRATION": true})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/econumo-config.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	want := "window.econumoConfig = {\"ALLOW_REGISTRATION\":true};\n"
	if got := rec.Body.String(); got != want {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

// The nil/empty-overrides fallback is the injection seam several tests (and the
// mobile bundle / `pnpm dev`-without-backend contexts) rely on: serve the dist
// file verbatim, untouched.
func TestSPA_RuntimeConfigNoOverrides(t *testing.T) {
	h := Handler(newSPAFS(t), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/econumo-config.js", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := rec.Body.String(); got != "window.econumoConfig={}" {
		t.Fatalf("body = %q, want the dist file verbatim", got)
	}
}

func TestSPA_RuntimeConfigNoOverrides_MissingFile(t *testing.T) {
	h := Handler(fstest.MapFS{}, nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/econumo-config.js", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

// Traversal attempts must never leak content from outside the served FS. In
// a normal HTTP request path.Clean collapses any ".." against the leading
// "/", so these payloads are refused before reaching the handler's
// fs.ValidPath backstop (they 4xx). This asserts the observable invariant:
// no payload yields file content other than the SPA shell. TestValidPathGate
// below covers the fs.ValidPath backstop line directly, standing in for the
// removed resolvePath unit tests.
func TestSPA_TraversalAttempts(t *testing.T) {
	h := Handler(newSPAFS(t), nil)
	for _, p := range []string{"/../etc/passwd", "/..", "/a/../../etc/passwd", "/%2e%2e/etc/passwd"} {
		code, body := get(t, h, p)
		// Legal outcomes: 404, or the SPA shell for an extensionless clean
		// result — never file content from outside the fixture FS.
		if code == http.StatusOK && !strings.Contains(body, "<title>spa</title>") {
			t.Errorf("%s: served unexpected content: %q", p, body)
		}
	}
}

// TestValidPathGate covers the fs.ValidPath containment backstop directly:
// the handler maps a cleaned URL path onto an fs name and refuses it unless
// fs.ValidPath accepts it, so any name carrying a "." or ".." element — the
// forms an escape would take — must be rejected. Reached via HTTP only if
// path.Clean is ever weakened, so it is asserted here in isolation.
func TestValidPathGate(t *testing.T) {
	rejected := []string{"..", "../etc/passwd", "../../root/.ssh/id_rsa", "a/../../etc/passwd", "./x", "/etc/passwd"}
	for _, name := range rejected {
		if fs.ValidPath(name) {
			t.Errorf("fs.ValidPath(%q) = true, want false (escape/non-rooted name must be refused)", name)
		}
	}
	accepted := []string{"index.html", "assets/app.js", "econumo-config.js"}
	for _, name := range accepted {
		if !fs.ValidPath(name) {
			t.Errorf("fs.ValidPath(%q) = false, want true (legitimate asset name)", name)
		}
	}
}

// RFC 8615 reserves /.well-known/ for server-side documents (the app-link
// association files, ACME challenges, …). None of them is a client route, so
// the SPA shell must never answer there — an OS parsing index.html as JSON gets
// a confusing failure instead of an honest 404.
func TestSPA_WellKnownIsNeverTheShell(t *testing.T) {
	h := Handler(newSPAFS(t), nil)
	for _, p := range []string{"/.well-known/apple-app-site-association", "/.well-known/assetlinks.json", "/.well-known"} {
		if code, _ := get(t, h, p); code != http.StatusNotFound {
			t.Fatalf("%s: status=%d want 404", p, code)
		}
	}
}

// Embedded files have no modification time, so the ETag is the only validator:
// without it every revalidation of a no-cache file downloads it whole.
func TestSPA_ETagRevalidation(t *testing.T) {
	h := Handler(newSPAFS(t), map[string]any{"VERSION": "1.0.0"})
	for _, p := range []string{"/", "/accounts", "/econumo-config.js", "/assets/econumo.abc123.svg"} {
		t.Run(p, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
			tag := rec.Header().Get("ETag")
			if rec.Code != http.StatusOK || !strings.HasPrefix(tag, `W/"`) {
				t.Fatalf("%s: status=%d ETag=%q, want 200 with a weak ETag", p, rec.Code, tag)
			}
			req := httptest.NewRequest(http.MethodGet, p, nil)
			req.Header.Set("If-None-Match", tag)
			rec = httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
				t.Fatalf("%s: revalidation status=%d body=%d bytes, want 304 with no body", p, rec.Code, rec.Body.Len())
			}
		})
	}
}

func TestSPA_ETagFollowsContent(t *testing.T) {
	fsys := newSPAFS(t)
	h := Handler(fsys, nil)
	tagOf := func() string {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		return rec.Header().Get("ETag")
	}
	before := tagOf()
	fsys["index.html"] = &fstest.MapFile{Data: []byte("<!doctype html><title>spa, next build</title>"), ModTime: time.Now()}
	if after := tagOf(); after == before {
		t.Fatalf("ETag stayed %q after index.html changed", before)
	}
}

// The bank puts a one-time code into this address: nothing may keep it or pass it on.
func TestSPA_BridgeCallbackIsNeverKept(t *testing.T) {
	h := Handler(newSPAFS(t), nil)
	for _, target := range []string{"/import/bridge-callback?code=demo&state=s", "/import/bridge-callback/?code=demo"} {
		rec := httptest.NewRecorder()
		rec.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>spa</title>") {
			t.Fatalf("%s: got %d %q", target, rec.Code, rec.Body.String())
		}
		for name, want := range map[string]string{"Cache-Control": "no-store", "Referrer-Policy": "no-referrer", "ETag": ""} {
			if got := rec.Header().Get(name); got != want {
				t.Errorf("%s: %s = %q, want %q", target, name, got, want)
			}
		}
	}
}

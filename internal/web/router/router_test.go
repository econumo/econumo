package router_test

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/web/router"
)

// newServer builds a router with a temp SPA dir (containing index.html) and an
// optional API registration func.
func newServer(t *testing.T, reg router.RegisterAPI) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><title>spa</title>"), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "favicon.ico"), []byte("icon"), 0o644); err != nil {
		t.Fatalf("write favicon: %v", err)
	}
	h := router.New(router.Deps{
		Cfg:         config.Config{CORSAllowedOrigins: []string{"*"}},
		SPA:         os.DirFS(dir),
		RegisterAPI: reg,
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func get(t *testing.T, srv *httptest.Server, method, path string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, nil)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	return resp
}

func TestHealthCheck_OK(t *testing.T) {
	srv := newServer(t, nil)
	resp := get(t, srv, http.MethodGet, "/health")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status=%d want 200", resp.StatusCode)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control=%q want no-store: a cached answer reports a dead server as up", cc)
	}
	var env struct {
		Success bool            `json:"success"`
		Data    map[string]bool `json:"data"`
	}
	json.NewDecoder(resp.Body).Decode(&env)
	if !env.Success || !env.Data["database"] {
		t.Fatalf("health envelope=%+v want success + database:true (nil Pinger)", env)
	}
}

func TestUnknownApiPath_404(t *testing.T) {
	// An /api/ route that no module registered. The API mux has no matching
	// pattern, so net/http's ServeMux returns 404.
	reg := func(mux *http.ServeMux) {
		mux.HandleFunc("POST /api/v1/known", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
	}
	srv := newServer(t, reg)
	resp := get(t, srv, http.MethodGet, "/api/v1/does-not-exist")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown api path status=%d want 404", resp.StatusCode)
	}
}

func TestWrongMethodOnKnownPath_405(t *testing.T) {
	reg := func(mux *http.ServeMux) {
		mux.HandleFunc("POST /api/v1/known", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
	}
	srv := newServer(t, reg)
	// GET on a path registered only for POST -> ServeMux yields 405.
	resp := get(t, srv, http.MethodGet, "/api/v1/known")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("wrong method status=%d want 405", resp.StatusCode)
	}
}

func TestRegisteredApiRoute_Reached(t *testing.T) {
	var hit bool
	reg := func(mux *http.ServeMux) {
		mux.HandleFunc("POST /api/v1/known", func(w http.ResponseWriter, r *http.Request) {
			hit = true
			w.WriteHeader(http.StatusOK)
		})
	}
	srv := newServer(t, reg)
	resp := get(t, srv, http.MethodPost, "/api/v1/known")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !hit {
		t.Fatalf("registered route: status=%d hit=%v want 200/true", resp.StatusCode, hit)
	}
}

func TestSPAFallback_ServesIndex(t *testing.T) {
	srv := newServer(t, nil)
	// A client-side route that has no file on disk -> SPA index.html fallback.
	resp := get(t, srv, http.MethodGet, "/accounts/123")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("spa fallback status=%d want 200", resp.StatusCode)
	}
}

func TestSPA_ServesExistingFile(t *testing.T) {
	srv := newServer(t, nil)
	resp := get(t, srv, http.MethodGet, "/favicon.ico")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("static file status=%d want 200", resp.StatusCode)
	}
}

func TestComposeRegisterAPI_RunsAll(t *testing.T) {
	var a, b bool
	reg := router.Compose(
		func(mux *http.ServeMux) {
			mux.HandleFunc("GET /api/a", func(w http.ResponseWriter, r *http.Request) { a = true })
		},
		nil, // a nil entry must be skipped without panicking
		func(mux *http.ServeMux) {
			mux.HandleFunc("GET /api/b", func(w http.ResponseWriter, r *http.Request) { b = true })
		},
	)
	srv := newServer(t, reg)
	get(t, srv, http.MethodGet, "/api/a").Body.Close()
	get(t, srv, http.MethodGet, "/api/b").Body.Close()
	if !a || !b {
		t.Fatalf("compose did not run both fns: a=%v b=%v", a, b)
	}
}

func TestRouter_MountsMCP(t *testing.T) {
	var hit bool
	h := router.New(router.Deps{Cfg: config.Config{}, MCP: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
	})})
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("{}"))
	h.ServeHTTP(httptest.NewRecorder(), req)
	if !hit {
		t.Fatal("POST /mcp did not reach the MCP handler")
	}
	// Without a handler the SPA fallback answers; just assert no panic.
	h = router.New(router.Deps{Cfg: config.Config{}})
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/mcp", nil))
}

// stubPinger lets the health-check exercise the db-down branch.
type stubPinger struct{ err error }

func (s stubPinger) Ping(ctx context.Context) error { return s.err }

func healthServer(t *testing.T, db router.Pinger) *httptest.Server {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "index.html"), []byte("x"), 0o644)
	srv := httptest.NewServer(router.New(router.Deps{Cfg: config.Config{}, SPA: os.DirFS(dir), DB: db}))
	t.Cleanup(srv.Close)
	return srv
}

func TestHealthCheck_ReportsDatabase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		body   string
	}{
		{"up", nil, http.StatusOK, `{"success":true,"message":"","data":{"database":true}}`},
		{"down", errors.New("connection refused"), http.StatusServiceUnavailable, `{"success":false,"message":"","data":{"database":false}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := get(t, healthServer(t, stubPinger{err: tc.err}), http.MethodGet, "/health")
			defer resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Errorf("status=%d want %d", resp.StatusCode, tc.status)
			}
			if got := strings.TrimSpace(readBody(t, resp)); got != tc.body {
				t.Errorf("body=%s want %s", got, tc.body)
			}
			if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
				t.Errorf("Cache-Control=%q want no-store", cc)
			}
		})
	}
}

type deadlinePinger struct{ limit chan time.Duration }

func (p deadlinePinger) Ping(ctx context.Context) error {
	deadline, ok := ctx.Deadline()
	if !ok {
		p.limit <- 0
		return nil
	}
	p.limit <- time.Until(deadline)
	return nil
}

// The healthcheck command gives up after 5 s, so a database that hangs must be
// reported before that.
func TestHealthCheck_PingIsBounded(t *testing.T) {
	limit := make(chan time.Duration, 1)
	resp := get(t, healthServer(t, deadlinePinger{limit}), http.MethodGet, "/health")
	resp.Body.Close()
	if d := <-limit; d <= 0 || d >= 5*time.Second {
		t.Fatalf("ping limit=%s want between 0 and 5s", d)
	}
}

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRuntimeConfigOverrides(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "econumo-config.js"), []byte("window.econumoConfig={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	allowCustom := false
	h := router.New(router.Deps{
		SPA:    os.DirFS(dir),
		MCPURL: "https://econumo.example.test/mcp",
		Cfg: config.Config{
			AllowCustomAPI:             &allowCustom,
			BillingURL:                 "https://pay.example.test/cloud/",
			UserDeletionDays:           30,
			CurrencyProvider:           config.CurrencyProviderECB,
			CurrencyUpdateIntervalDays: 1,
		},
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	resp := get(t, srv, http.MethodGet, "/econumo-config.js")
	defer resp.Body.Close()
	body := readBody(t, resp)
	// The document is now generated ENTIRELY by the router (no merge against
	// the dist file), so every key is present: the ones explicitly set above,
	// plus every other key at its default (LILTAG_CONFIG_URL, LILTAG_CACHE_TTL,
	// INSTANCE_ID, VERSION, VERSION_LABEL, VERSION_REF, PRODUCT_ANALYTICS, IMPORT_MATCHER,
	// ACCOUNT_KINDS).
	want := `window.econumoConfig = {"ACCOUNT_KINDS":[{"key":"none","limit":false},{"key":"checking","limit":true},{"key":"savings","limit":false},{"key":"credit_card","limit":true}],"AI_DECISIONS_ENABLED":false,"AI_ENABLED":false,"AI_STATEMENTS_ENABLED":false,"ALLOW_CUSTOM_API":false,"ALLOW_REGISTRATION":false,"APPS":false,"APPS_ALLOW_HTTP":false,"APPS_USER_INSTALL":false,"APP_MODE":"server","BILLING_URL":"https://pay.example.test/cloud/","DESKTOP_EXECUTABLE":"","DESKTOP_MCP_URL":"","FEEDBACK":true,"IMPORT_APPLE_WALLET":true,"IMPORT_MATCHER":{"matchDays":0,"tipDays":0,"tipTolerancePct":0,"tokenMinLength":0},"IMPORT_SIMPLEFIN":true,"INSTANCE_ID":"","LILTAG_CACHE_TTL":0,"LILTAG_CONFIG_URL":"/liltag-config.json","MCP_URL":"https://econumo.example.test/mcp","PASSWORD_LOGIN":true,"PRODUCT_ANALYTICS":false,"RATES_PROVIDER":"ecb","USER_DELETION_DAYS":30,"VERSION":null,"VERSION_LABEL":null,"VERSION_REF":""};`
	if !strings.Contains(body, want) {
		t.Fatalf("config body missing %q:\n%s", want, body)
	}
	if strings.Contains(body, "window.econumoConfig={};") {
		t.Fatalf("dist file content leaked into the served document:\n%s", body)
	}
}

// BILLING_URL is server truth even when empty (unlike ALLOW_CUSTOM_API, which
// merges only when set): the backend decides whether create-billing-link
// works, so an empty value must be able to switch the SPA's billing UI OFF
// rather than leave a stale dist value advertising a portal that cannot mint
// links.
func TestRuntimeConfigOverrides_EmptyBillingURLIsMerged(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "econumo-config.js"), []byte("window.econumoConfig={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := router.New(router.Deps{SPA: os.DirFS(dir)})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	resp := get(t, srv, http.MethodGet, "/econumo-config.js")
	defer resp.Body.Close()
	if body := readBody(t, resp); !strings.Contains(body, `"BILLING_URL":""`) {
		t.Fatalf("empty BILLING_URL must still be merged:\n%s", body)
	}
}

// MCP_URL is server truth even when empty: the SPA hides Connected apps when
// the OAuth server is off rather than advertising an address that cannot work.
func TestRuntimeConfigOverrides_EmptyMCPURLIsMerged(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "econumo-config.js"), []byte("window.econumoConfig={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := router.New(router.Deps{SPA: os.DirFS(dir)})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	resp := get(t, srv, http.MethodGet, "/econumo-config.js")
	defer resp.Body.Close()
	if body := readBody(t, resp); !strings.Contains(body, `"MCP_URL":""`) {
		t.Fatalf("empty MCP_URL must still be merged:\n%s", body)
	}
}

// With everything left at zero value, every key the router owns is still
// present in the served document — carrying its default, matching what
// web/public/econumo-config.js hard-codes — except ANALYTICS (no longer a
// config key at all, see ECONUMO_ANALYTICS in CLAUDE.md) and MIN_APP_VERSION
// (the removed mobile app's version floor).
func TestRuntimeConfigOverrides_UnsetKeysGetDefaults(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "econumo-config.js"), []byte("window.econumoConfig={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := router.New(router.Deps{SPA: os.DirFS(dir)})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	resp := get(t, srv, http.MethodGet, "/econumo-config.js")
	defer resp.Body.Close()
	body := readBody(t, resp)
	for _, want := range []string{
		`"AI_ENABLED":false`,
		`"AI_DECISIONS_ENABLED":false`,
		`"AI_STATEMENTS_ENABLED":false`,
		`"ALLOW_CUSTOM_API":true`,
		`"LILTAG_CONFIG_URL":"/liltag-config.json"`,
		`"LILTAG_CACHE_TTL":0`,
		`"VERSION":null`,
		`"VERSION_LABEL":null`,
		`"INSTANCE_ID":""`,
		`"MCP_URL":""`,
		`"PASSWORD_LOGIN":true`,
		`"FEEDBACK":true`,
		`"IMPORT_SIMPLEFIN":true`,
		`"PRODUCT_ANALYTICS":false`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("default %q missing:\n%s", want, body)
		}
	}
	for _, absent := range []string{"MIN_APP_VERSION", "ANALYTICS"} {
		if strings.Contains(body, `"`+absent+`":`) {
			t.Fatalf("key %q must stay absent when unset:\n%s", absent, body)
		}
	}
}

func TestRuntimeConfigOverrides_PasswordLoginDisabled(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "econumo-config.js"), []byte("window.econumoConfig={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := router.New(router.Deps{SPA: os.DirFS(dir), Cfg: config.Config{PasswordLoginDisabled: true}})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	resp := get(t, srv, http.MethodGet, "/econumo-config.js")
	defer resp.Body.Close()
	if body := readBody(t, resp); !strings.Contains(body, `"PASSWORD_LOGIN":false`) {
		t.Fatalf("PASSWORD_LOGIN must be false:\n%s", body)
	}
}

func TestRuntimeConfigOverrides_ImportProviders(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "econumo-config.js"), []byte("window.econumoConfig={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := router.New(router.Deps{SPA: os.DirFS(dir), Cfg: config.Config{SimpleFINDisabled: true}})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	resp := get(t, srv, http.MethodGet, "/econumo-config.js")
	defer resp.Body.Close()
	body := readBody(t, resp)
	for _, want := range []string{`"IMPORT_SIMPLEFIN":false`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s:\n%s", want, body)
		}
	}
}

// INSTANCE_ID identifies the deployment in product analytics; the key is
// always present, carrying whatever the composition root resolved
// (instance.ID returns "" on an unmigrated database, in which case the value
// is "" and the SPA sends no instance).
func TestRuntimeConfigOverrides_InstanceID(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "econumo-config.js"), []byte("window.econumoConfig={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := router.New(router.Deps{SPA: os.DirFS(dir), InstanceID: "abc123def456"})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	resp := get(t, srv, http.MethodGet, "/econumo-config.js")
	defer resp.Body.Close()
	if body := readBody(t, resp); !strings.Contains(body, `"INSTANCE_ID":"abc123def456"`) {
		t.Fatalf("INSTANCE_ID missing:\n%s", body)
	}
}

// The liltag config URL and cache TTL are merged only when set, so a hosted
// instance can point the SPA at a remote liltag config; VERSION carries the
// running binary's version, and VERSION_LABEL falls back to it when no
// display label was configured.
func TestRuntimeConfigOverrides_LiltagAndVersion(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "econumo-config.js"), []byte("window.econumoConfig={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := router.New(router.Deps{
		SPA:        os.DirFS(dir),
		SPAVersion: "v9.9.9",
		Cfg: config.Config{
			LiltagConfigURL: "https://cdn.example/liltag.json",
			LiltagCacheTTL:  "3600",
		},
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	resp := get(t, srv, http.MethodGet, "/econumo-config.js")
	defer resp.Body.Close()
	body := readBody(t, resp)
	for _, want := range []string{
		`"LILTAG_CONFIG_URL":"https://cdn.example/liltag.json"`,
		`"LILTAG_CACHE_TTL":"3600"`,
		`"VERSION":"v9.9.9"`,
		`"VERSION_LABEL":"v9.9.9"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("config body missing %q:\n%s", want, body)
		}
	}
}

// VERSION_LABEL is display-only and independent of VERSION: ECONUMO_VERSION
// relabels the UI for a demo/staging box, while VERSION keeps reporting the
// real binary so analytics and the update check never compare against a made-up label.
func TestRuntimeConfigOverrides_VersionLabelIsIndependentOfVersion(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "econumo-config.js"), []byte("window.econumoConfig={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := router.New(router.Deps{
		SPA:             os.DirFS(dir),
		SPAVersion:      "v1.2.3",
		SPAVersionLabel: "demo-42",
		SPAVersionRef:   "0123abc",
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	resp := get(t, srv, http.MethodGet, "/econumo-config.js")
	defer resp.Body.Close()
	body := readBody(t, resp)
	for _, want := range []string{`"VERSION":"v1.2.3"`, `"VERSION_LABEL":"demo-42"`, `"VERSION_REF":"0123abc"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("config body missing %q:\n%s", want, body)
		}
	}
}

func TestRuntimeConfigOverrides_AnalyticsFollowsTheBuildFlag(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "econumo-config.js"), []byte("window.econumoConfig={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(router.New(router.Deps{SPA: os.DirFS(dir), SPAAnalytics: true}))
	t.Cleanup(srv.Close)

	resp := get(t, srv, http.MethodGet, "/econumo-config.js")
	defer resp.Body.Close()
	if body := readBody(t, resp); !strings.Contains(body, `"PRODUCT_ANALYTICS":true`) {
		t.Fatalf("config body missing PRODUCT_ANALYTICS true:\n%s", body)
	}
}

func TestOAuthServer_MountedBesideSPA(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><title>spa</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	oauth := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Reached", r.URL.Path)
		w.WriteHeader(http.StatusTeapot)
	})
	srv := httptest.NewServer(router.New(router.Deps{
		Cfg:         config.Config{CORSAllowedOrigins: []string{"https://other.test"}},
		SPA:         os.DirFS(dir),
		OAuthServer: oauth,
	}))
	t.Cleanup(srv.Close)

	for _, p := range []string{
		"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp",
		"/.well-known/oauth-authorization-server", "/oauth/register", "/oauth/token", "/oauth/app-data-deletion",
		"/oauth/introspect",
	} {
		resp := get(t, srv, http.MethodPost, p)
		resp.Body.Close()
		if resp.StatusCode != http.StatusTeapot || resp.Header.Get("X-Reached") != p {
			t.Errorf("%s: status=%d reached=%q", p, resp.StatusCode, resp.Header.Get("X-Reached"))
		}
	}

	// The consent page is an SPA route, not part of the mounted handler.
	resp := get(t, srv, http.MethodGet, "/oauth/authorize?x=1")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "<title>spa</title>") {
		t.Fatalf("authorize: status=%d body=%s", resp.StatusCode, body)
	}

	// The global CORS middleware is not in this chain: the handler owns its headers.
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/oauth/token", nil)
	req.Header.Set("Origin", "https://other.test")
	r2, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("global CORS must not wrap the OAuth handler")
	}
}

func TestOAuthServer_UnmountedWhenNil(t *testing.T) {
	srv := newServer(t, nil)
	resp := get(t, srv, http.MethodGet, "/.well-known/oauth-authorization-server")
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status=%d want 404", resp.StatusCode)
	}
}

func TestResponsesAreGzipped(t *testing.T) {
	body := `{"items":[` + strings.Repeat(`{"id":"0190a0e2-0000-7000-8000-000000000000"},`, 100) + `{}]}`
	reg := func(mux *http.ServeMux) {
		mux.HandleFunc("GET /api/v1/big", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, body)
		})
	}
	srv := newServer(t, reg)
	// srv.Client() asks for gzip and inflates on its own, hiding the header
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/big", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding=%q want gzip", resp.Header.Get("Content-Encoding"))
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("X-Request-Id") == "" {
		t.Fatalf("security/request-id headers missing on a compressed response")
	}
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	got, _ := io.ReadAll(zr)
	if string(got) != body {
		t.Fatalf("round trip mismatch")
	}
}

func servedConfig(t *testing.T, cfg config.Config) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "econumo-config.js"), []byte("window.econumoConfig={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(router.New(router.Deps{SPA: os.DirFS(dir), Cfg: cfg}))
	t.Cleanup(srv.Close)
	resp := get(t, srv, http.MethodGet, "/econumo-config.js")
	defer resp.Body.Close()
	return readBody(t, resp)
}

func TestServedConfig_ServerModeDefaults(t *testing.T) {
	body := servedConfig(t, config.Config{})
	for _, want := range []string{`"APP_MODE":"server"`, `"IMPORT_APPLE_WALLET":true`, `"DESKTOP_MCP_URL":""`, `"DESKTOP_EXECUTABLE":""`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s:\n%s", want, body)
		}
	}
}

func TestServedConfig_DesktopMode(t *testing.T) {
	noCustomAPI := false
	body := servedConfig(t, config.Config{
		AllowCustomAPI:      &noCustomAPI,
		Mode:                config.ModeDesktop,
		Port:                "47000",
		DesktopExecutable:   "/Applications/Econumo.app/Contents/MacOS/Econumo",
		AppleWalletDisabled: true,
	})
	for _, want := range []string{
		`"APP_MODE":"desktop"`, `"IMPORT_APPLE_WALLET":false`,
		`"DESKTOP_MCP_URL":"http://127.0.0.1:47000/mcp"`,
		`"DESKTOP_EXECUTABLE":"/Applications/Econumo.app/Contents/MacOS/Econumo"`,
		`"AI_ENABLED":false`, `"ALLOW_REGISTRATION":false`, `"MCP_URL":""`, `"ALLOW_CUSTOM_API":false`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s:\n%s", want, body)
		}
	}
}

func TestServedConfig_DesktopChannelOnlyInDesktopMode(t *testing.T) {
	body := servedConfig(t, config.Config{Mode: config.ModeDesktop, Port: "47000", DesktopChannel: "mas"})
	if !strings.Contains(body, `"DESKTOP_CHANNEL":"mas"`) {
		t.Fatalf("missing DESKTOP_CHANNEL:\n%s", body)
	}
	body = servedConfig(t, config.Config{DesktopChannel: "mas"})
	if strings.Contains(body, "DESKTOP_CHANNEL") {
		t.Fatalf("server mode carries DESKTOP_CHANNEL:\n%s", body)
	}
}

func TestConfig_AppsFlags(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "econumo-config.js"), []byte("window.econumoConfig={};"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		deps router.Deps
		want string
	}{
		{"enabled", router.Deps{AppsEnabled: true}, `"APPS":true,"APPS_ALLOW_HTTP":false,"APPS_USER_INSTALL":true,`},
		{"user install off", router.Deps{AppsEnabled: true, Cfg: config.Config{AppsUserInstallDisabled: true}}, `"APPS":true,"APPS_ALLOW_HTTP":false,"APPS_USER_INSTALL":false,`},
		{"allow http", router.Deps{AppsEnabled: true, Cfg: config.Config{AppsAllowHTTP: true}}, `"APPS":true,"APPS_ALLOW_HTTP":true,"APPS_USER_INSTALL":true,`},
		{"allow http without user install", router.Deps{AppsEnabled: true, Cfg: config.Config{AppsAllowHTTP: true, AppsUserInstallDisabled: true}}, `"APPS":true,"APPS_ALLOW_HTTP":false,"APPS_USER_INSTALL":false,`},
		{"disabled", router.Deps{}, `"APPS":false,"APPS_ALLOW_HTTP":false,"APPS_USER_INSTALL":false,`},
		{"apps off", router.Deps{AppsEnabled: true, Cfg: config.Config{AppsDisabled: true}}, `"APPS":false,"APPS_ALLOW_HTTP":false,"APPS_USER_INSTALL":false,`},
	} {
		tc.deps.SPA = os.DirFS(dir)
		srv := httptest.NewServer(router.New(tc.deps))
		resp := get(t, srv, http.MethodGet, "/econumo-config.js")
		body := readBody(t, resp)
		resp.Body.Close()
		srv.Close()
		if !strings.Contains(body, tc.want) {
			t.Errorf("%s: want %s in %s", tc.name, tc.want, body)
		}
	}
}

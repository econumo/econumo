package oauthhttp_test

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/authserver"
	"github.com/econumo/econumo/internal/authserver/oauthhttp"
	authrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	checklists = "https://checklists.example.test"
	appToken   = "eco_oat_introspected"
	// Reserved characters: Basic credentials are form-urlencoded first.
	appSecret = "s3cret+/%&"

	inactive      = `{"active":false}` + "\n"
	noResource    = `{"error":"invalid_request","error_description":"resource is required"}` + "\n"
	noToken       = `{"error":"invalid_request","error_description":"token is required"}` + "\n"
	invalidClient = `{"error":"invalid_client","error_description":"client authentication failed"}` + "\n"
)

type introspectFixture struct {
	h      http.Handler
	db     *dbtest.DB
	creds  *fakeCreds
	app    string
	active string // the whole answer for appToken
}

func newIntrospect(t *testing.T, limiter *ratelimit.Limiter) *introspectFixture {
	t.Helper()
	db := dbtest.New(t)
	repo := authrepo.NewRepo(db.Engine, db.TX)
	now := time.Now().UTC().Truncate(time.Second)
	user := vo.MustParseId(fixture.New(t, db).User(fixture.User{}))
	app, assistant, approval, grant, hash := vo.NewId(), vo.NewId(), vo.NewId(), vo.NewId(), hashToken(appSecret)
	for _, c := range []*model.OAuthClient{
		{ID: app, Name: "Checklists", RedirectURIs: []string{checklists}, SecretHash: &hash, CreatedAt: now, IsGlobal: true},
		{ID: assistant, Name: "Claude", RedirectURIs: []string{callback}, CreatedAt: now},
	} {
		if err := repo.InsertClient(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.SetClientApp(ctx, app, model.OAuthClientApp{Origin: checklists, FetchedAt: now,
		Manifest: model.AppManifest{Version: 1, Name: "Checklists", Permissions: []string{"read"}, Page: "/", MCP: "/mcp"}}, nil, false); err != nil {
		t.Fatal(err)
	}
	fixture.New(t, db).OAuthAppInstall(fixture.OAuthAppInstall{UserID: user.String(), ClientID: app.String(),
		Origin: checklists, ApprovalID: approval.String(), ConnectedOrigin: checklists})
	if err := repo.InsertGrant(ctx, &model.OAuthGrant{ID: grant, UserID: user, ClientID: assistant, RefreshTokenHash: "refresh", CreatedAt: now, LastUsedAt: now,
		ExpiresAt: now.Add(24 * time.Hour), Scope: model.TokenScopeAppMCP, Resource: checklists + "/mcp", ResourceClientID: &app, ResourceApprovalID: &approval}); err != nil {
		t.Fatal(err)
	}
	exp := now.Add(time.Hour)
	creds := &fakeCreds{live: map[string]model.OAuthTokenInfo{
		appToken: {TokenID: vo.NewId(), UserID: user, GrantID: grant, Scope: model.TokenScopeAppMCP, LastUsedAt: now, ExpiresAt: exp},
	}}
	svc := authserver.NewService(repo, creds, db.TX, clock{}, nil, testURL)
	return &introspectFixture{h: oauthhttp.Handler(svc, limiter), db: db, creds: creds, app: app.String(),
		active: `{"active":true,"scope":"app_mcp","token_type":"Bearer","client_id":"` + assistant.String() + `","sub":"` + user.String() +
			`","aud":"` + checklists + `/mcp","iss":"` + testURL + `","exp":` + strconv.FormatInt(exp.Unix(), 10) + "}\n"}
}

func (f *introspectFixture) form(token string) url.Values {
	return url.Values{"token": {token}, "client_id": {f.app}, "client_secret": {appSecret}}
}

func introspectReq(form url.Values) *http.Request {
	req := httptest.NewRequest("POST", oauthhttp.IntrospectPath, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", formType)
	return req.WithContext(reqctx.WithClientIP(req.Context(), "203.0.113.7"))
}

func wantAnswer(t *testing.T, rec *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	if rec.Code != status || rec.Body.String() != body {
		t.Fatalf("%d %s, want %d %s", rec.Code, rec.Body, status, body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("headers %v", rec.Header())
	}
	if challenge := rec.Header().Get("WWW-Authenticate"); (challenge != "") != (status == http.StatusUnauthorized) {
		t.Fatalf("challenge %q on a %d", challenge, status)
	}
}

func TestIntrospect_Answers(t *testing.T) {
	f := newIntrospect(t, nil)
	wantAnswer(t, serve(f.h, introspectReq(f.form(appToken))), 200, f.active)

	basic := introspectReq(url.Values{"token": {appToken}, "token_type_hint": {"access_token"}})
	basic.SetBasicAuth(url.QueryEscape(f.app), url.QueryEscape(appSecret))
	wantAnswer(t, serve(f.h, basic), 200, f.active)

	wantAnswer(t, serve(f.h, introspectReq(f.form("eco_oat_unknown"))), 200, inactive)
	if rec := do(f.h, "GET", oauthhttp.IntrospectPath, "", nil); rec.Code != 405 {
		t.Fatalf("GET = %d", rec.Code)
	}
}

func TestIntrospect_QueryIsIgnored(t *testing.T) {
	f := newIntrospect(t, nil)
	form := f.form(appToken)
	form.Del("token")
	req := introspectReq(form)
	req.URL.RawQuery = url.Values{"token": {appToken}}.Encode()
	wantAnswer(t, serve(f.h, req), 400, noToken)

	req = introspectReq(url.Values{"token": {appToken}, "resource": {checklists + "/mcp"}})
	req.URL.RawQuery = url.Values{"client_id": {f.app}, "client_secret": {appSecret}}.Encode()
	wantAnswer(t, serve(f.h, req), 401, invalidClient)

	req = introspectReq(url.Values{"token": {appToken}})
	req.URL.RawQuery = url.Values{"resource": {checklists + "/mcp"}}.Encode()
	wantAnswer(t, serve(f.h, req), 400, noResource)
}

func TestIntrospect_WithoutASecret(t *testing.T) {
	const limit = 1
	f := newIntrospect(t, ratelimit.New(ratelimit.Config{Limits: map[string]int{oauthhttp.RateScopeIntrospect: limit}, Window: time.Minute}, clock{}))
	f.db.Exec(t, f.db.Rebind(`UPDATE oauth_clients SET secret_hash = NULL WHERE id = ?`), f.app)
	form := func(token string, resource ...string) url.Values {
		return url.Values{"token": {token}, "resource": resource}
	}
	address := checklists + "/mcp"
	named := form(appToken, address)
	named.Set("client_id", f.app)
	// Asked for more often than the limit: none of these answers is counted.
	for range 2 * limit {
		wantAnswer(t, serve(f.h, introspectReq(form(appToken, address))), 200, f.active)
		wantAnswer(t, serve(f.h, introspectReq(named)), 200, f.active)
		wantAnswer(t, serve(f.h, introspectReq(form("eco_oat_unknown", address))), 200, inactive)
		wantAnswer(t, serve(f.h, introspectReq(form(appToken, "https://other.example.test/mcp"))), 200, inactive)
		wantAnswer(t, serve(f.h, introspectReq(form(appToken))), 400, noResource)
		wantAnswer(t, serve(f.h, introspectReq(form("", address))), 400, noToken)
		wantAnswer(t, serve(f.h, introspectReq(form(appToken, address, address))), 400,
			`{"error":"invalid_target","error_description":"only one resource is supported"}`+"\n")
	}
}

// A server that forgot its secret is told so, and counted as failed
// authentication.
func TestIntrospect_SecretNotSent(t *testing.T) {
	f := newIntrospect(t, ratelimit.New(ratelimit.Config{Limits: map[string]int{oauthhttp.RateScopeIntrospect: 1}, Window: time.Minute}, clock{}))
	form := url.Values{"token": {appToken}, "resource": {checklists + "/mcp"}}
	wantAnswer(t, serve(f.h, introspectReq(form)), 401, invalidClient)
	wantAnswer(t, serve(f.h, introspectReq(form)), 429, `{"error":"temporarily_unavailable"}`+"\n")
}

func TestIntrospect_JSONBodyIsNotRead(t *testing.T) {
	f := newIntrospect(t, nil)
	ask := func(secret string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", oauthhttp.IntrospectPath, strings.NewReader(`{"token":"`+appToken+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.SetBasicAuth(url.QueryEscape(f.app), url.QueryEscape(secret))
		return serve(f.h, req)
	}
	wantAnswer(t, ask(appSecret), 400, noToken)
	wantAnswer(t, ask("other"), 401, invalidClient)
}

func TestIntrospect_Refusals(t *testing.T) {
	f := newIntrospect(t, nil)
	wrong := f.form(appToken)
	wrong.Set("client_secret", "other")
	wantAnswer(t, serve(f.h, introspectReq(wrong)), 401, invalidClient)

	malformed := introspectReq(url.Values{"token": {appToken}})
	malformed.SetBasicAuth("%zz", appSecret)
	wantAnswer(t, serve(f.h, malformed), 401, `{"error":"invalid_client","error_description":"malformed client credentials"}`+"\n")

	big := f.form(appToken)
	big.Set("pad", strings.Repeat("a", 64<<10))
	wantAnswer(t, serve(f.h, introspectReq(big)), 400, `{"error":"invalid_request","error_description":"malformed form body"}`+"\n")
}

// The app takes any 5xx as Econumo being unavailable, and only active: false
// as a refused token.
func TestIntrospect_FailureIsServerError(t *testing.T) {
	f := newIntrospect(t, nil)
	f.creds.lookupErr = errors.New("database is down")
	var log bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	wantAnswer(t, serve(f.h, introspectReq(f.form(appToken))), 500, `{"error":"server_error"}`+"\n")
	if out := log.String(); !strings.Contains(out, "database is down") || strings.Contains(out, appToken) || strings.Contains(out, "s3cret") {
		t.Fatalf("log = %q", out)
	}
}

func TestIntrospect_LimitCountsOnlyFailedAuthentication(t *testing.T) {
	const limit = 3
	f := newIntrospect(t, ratelimit.New(ratelimit.Config{Limits: map[string]int{oauthhttp.RateScopeIntrospect: limit}, Window: time.Minute},
		&setClock{t: time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)}))
	for range 2 * limit {
		wantAnswer(t, serve(f.h, introspectReq(f.form("eco_oat_unknown"))), 200, inactive)
		wantAnswer(t, serve(f.h, introspectReq(f.form(appToken))), 200, f.active)
	}
	f.creds.lookupErr = errors.New("database is down")
	for range limit + 1 {
		wantAnswer(t, serve(f.h, introspectReq(f.form(appToken))), 500, `{"error":"server_error"}`+"\n")
	}
	f.creds.lookupErr = nil

	wrong := f.form(appToken)
	wrong.Set("client_secret", "other")
	for range limit {
		wantAnswer(t, serve(f.h, introspectReq(wrong)), 401, invalidClient)
	}
	rec := serve(f.h, introspectReq(wrong))
	wantAnswer(t, rec, 429, `{"error":"temporarily_unavailable"}`+"\n")
	if rec.Header().Get("Retry-After") != "60" {
		t.Fatalf("Retry-After = %q", rec.Header().Get("Retry-After"))
	}
	wantAnswer(t, serve(f.h, introspectReq(f.form(appToken))), 200, f.active)
	wantAnswer(t, serve(f.h, introspectReq(f.form("eco_oat_unknown"))), 200, inactive)
	other := introspectReq(wrong)
	other = other.WithContext(reqctx.WithClientIP(ctx, "198.51.100.9"))
	wantAnswer(t, serve(f.h, other), 401, invalidClient)
}

// All of an app's questions come from one address.
func TestIntrospect_SimultaneousCallsAreNotThrottled(t *testing.T) {
	const limit, calls = 3, 40
	f := newIntrospect(t, ratelimit.New(ratelimit.Config{Limits: map[string]int{oauthhttp.RateScopeIntrospect: limit}, Window: time.Minute}, clock{}))
	entered, release := make(chan struct{}, calls), make(chan struct{})
	f.creds.onLookup = func() {
		entered <- struct{}{}
		<-release
	}
	answers := make(chan *httptest.ResponseRecorder, calls)
	for range calls {
		go func() { answers <- serve(f.h, introspectReq(f.form(appToken))) }()
	}
	// Every call is in progress at once, except those already answered.
	var got []*httptest.ResponseRecorder
	for range calls {
		select {
		case <-entered:
		case rec := <-answers:
			got = append(got, rec)
		}
	}
	close(release)
	for len(got) < calls {
		got = append(got, <-answers)
	}
	for _, rec := range got {
		wantAnswer(t, rec, 200, f.active)
	}
}

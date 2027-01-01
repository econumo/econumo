package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/authserver"
	handlerauthserver "github.com/econumo/econumo/internal/authserver/api"
	authrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/authstub"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	"github.com/econumo/econumo/internal/web/router"
)

const (
	appURL      = "https://econumo.example.test"
	callbackURL = "https://claude.ai/api/mcp/auth_callback"
	challenge   = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	verifier    = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
)

type stubCreds struct {
	issued     int
	notSession bool
	// onSession runs inside IsLiveSession with its context.
	onSession func(ctx context.Context)
}

func (c *stubCreds) LockForOAuth(context.Context, vo.Id) (int64, error)      { return 0, nil }
func (c *stubCreds) IsTokenLive(context.Context, vo.Id, vo.Id) (bool, error) { return true, nil }
func (c *stubCreds) IsLiveSession(ctx context.Context, _, _ vo.Id) (bool, error) {
	if c.onSession != nil {
		c.onSession(ctx)
	}
	return !c.notSession, nil
}
func (c *stubCreds) LookupOAuthToken(context.Context, string) (model.OAuthTokenInfo, bool, error) {
	return model.OAuthTokenInfo{}, false, nil
}
func (c *stubCreds) TouchOAuthToken(context.Context, model.OAuthTokenInfo) (bool, error) {
	return true, nil
}
func (c *stubCreds) RevokeOAuthGrantTokens(context.Context, vo.Id) error { return nil }
func (c *stubCreds) OAuthTokenGrant(context.Context, vo.Id, vo.Id) (vo.Id, bool, error) {
	return vo.Id{}, false, nil
}
func (c *stubCreds) PurgeDeadOAuthTokens(context.Context, time.Time) (int64, error) {
	return 0, nil
}
func (c *stubCreds) IssueOAuthAccessToken(context.Context, vo.Id, vo.Id, string, model.TokenScope, int64, time.Duration) (string, bool, error) {
	c.issued++
	return "eco_oat_stub", true, nil
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

type harness struct {
	srv   *httptest.Server
	svc   *authserver.Service
	db    *dbtest.DB
	user  string
	creds *stubCreds
}

type envelope struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
	raw     []byte
	data    map[string]any
}

func newHarness(t *testing.T, appURL string) *harness {
	t.Helper()
	db := dbtest.NewSQLite(t)
	user := fixture.New(t, db).User(fixture.User{})
	creds := &stubCreds{}
	svc := authserver.NewService(authrepo.NewRepo(db.Engine, db.TX), creds, db.TX, realClock{}, nil, appURL)
	h := router.New(router.Deps{
		Cfg:         config.Config{CORSAllowedOrigins: []string{"*"}},
		RegisterAPI: handlerauthserver.RegisterAPI(handlerauthserver.NewHandlers(svc), authstub.Authenticator{}),
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &harness{srv: srv, svc: svc, db: db, user: user, creds: creds}
}

func (h *harness) do(t *testing.T, method, path, token string, body any) (int, envelope) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, h.srv.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := h.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var env envelope
	_ = json.Unmarshal(raw, &env)
	env.raw = raw
	_ = json.Unmarshal(env.Data, &env.data)
	return resp.StatusCode, env
}

func (h *harness) registerClient(t *testing.T) string {
	t.Helper()
	res, err := h.svc.Register(context.Background(), model.ClientRegistrationRequest{ClientName: "Claude", RedirectURIs: []string{callbackURL}})
	if err != nil {
		t.Fatal(err)
	}
	return res.ClientID
}

func authBody(cid string) map[string]any {
	return map[string]any{"clientId": cid, "redirectUri": callbackURL, "responseType": "code",
		"codeChallenge": challenge, "codeChallengeMethod": "S256", "state": "s1"}
}

// connect approves an authorization and exchanges its code, returning the grant id.
func (h *harness) connect(t *testing.T) string {
	t.Helper()
	cid := h.registerClient(t)
	status, env := h.do(t, "POST", "/api/v1/authserver/approve-authorization", h.user, authBody(cid))
	if status != 200 {
		t.Fatalf("approve: %d %s", status, env.raw)
	}
	u, err := url.Parse(env.data["redirectUrl"].(string))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Token(context.Background(), model.TokenRequest{
		GrantType: "authorization_code", Code: u.Query().Get("code"), RedirectURI: callbackURL,
		CodeVerifier: verifier, ClientID: cid,
	}); err != nil {
		t.Fatal(err)
	}
	status, env = h.do(t, "GET", "/api/v1/authserver/get-connected-app-list", h.user, nil)
	var list []struct{ ID string }
	_ = json.Unmarshal(env.Data, &list)
	if status != 200 || len(list) != 1 {
		t.Fatalf("list: %d %s", status, env.raw)
	}
	return list[0].ID
}

func TestConsentEndpoints(t *testing.T) {
	h := newHarness(t, appURL)
	cid := h.registerClient(t)
	q := "clientId=" + cid + "&redirectUri=" + url.QueryEscape(callbackURL) +
		"&responseType=code&codeChallenge=" + challenge + "&codeChallengeMethod=S256&state=s1"
	status, env := h.do(t, "GET", "/api/v1/authserver/get-authorization-request?"+q, h.user, nil)
	if status != 200 || env.data["clientName"] != "Claude" || env.data["redirectHost"] != "claude.ai" {
		t.Fatalf("%d %s", status, env.raw)
	}

	body := authBody(cid)
	status, env = h.do(t, "POST", "/api/v1/authserver/approve-authorization", h.user, body)
	if status != 200 || !strings.HasPrefix(env.data["redirectUrl"].(string), callbackURL+"?") {
		t.Fatalf("approve: %d %s", status, env.raw)
	}
	status, env = h.do(t, "POST", "/api/v1/authserver/decline-authorization", h.user, body)
	if status != 200 || !strings.Contains(env.data["redirectUrl"].(string), "error=access_denied") {
		t.Fatalf("decline: %d %s", status, env.raw)
	}

	body["clientId"] = vo.NewId().String()
	status, env = h.do(t, "POST", "/api/v1/authserver/approve-authorization", h.user, body)
	if status != 400 || !strings.Contains(string(env.raw), "registration has expired or is unknown") {
		t.Fatalf("unknown client: %d %s", status, env.raw)
	}
}

// A token is for one resource: two are refused as an unknown one is, never
// answered for the first.
func TestGetAuthorizationRequest_RepeatedResource(t *testing.T) {
	h := newHarness(t, appURL)
	cid := h.registerClient(t)
	describe := func(resources ...string) string {
		t.Helper()
		q := url.Values{"clientId": {cid}, "redirectUri": {callbackURL}, "responseType": {"code"},
			"codeChallenge": {challenge}, "codeChallengeMethod": {"S256"}, "resource": resources}
		status, env := h.do(t, "GET", "/api/v1/authserver/get-authorization-request?"+q.Encode(), h.user, nil)
		if status != http.StatusOK {
			t.Fatalf("resources %q: status %d: %s", resources, status, env.raw)
		}
		redirect, _ := env.data["errorRedirectUrl"].(string)
		return redirect
	}
	own := appURL + "/mcp"
	if got := describe(own); got != "" {
		t.Fatalf("one resource refused: %s", got)
	}
	unknown := describe("https://other.example.test/mcp")
	if !strings.Contains(unknown, "error=invalid_target") {
		t.Fatalf("unknown resource: %q", unknown)
	}
	for _, resources := range [][]string{{own, "https://other.example.test/mcp"}, {own, own}, {own, ""}, {"", own}, {"", ""}} {
		if got := describe(resources...); got != unknown {
			t.Errorf("resources %q: errorRedirectUrl %q, want %q", resources, got, unknown)
		}
	}
}

func TestConsentEndpoints_RequireAuth(t *testing.T) {
	h := newHarness(t, appURL)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/authserver/get-authorization-request"},
		{"POST", "/api/v1/authserver/approve-authorization"},
		{"POST", "/api/v1/authserver/decline-authorization"},
		{"GET", "/api/v1/authserver/get-connected-app-list"},
		{"POST", "/api/v1/authserver/revoke-connected-app"},
	} {
		if status, env := h.do(t, c.method, c.path, "", nil); status != 401 {
			t.Errorf("%s %s without a token: %d %s", c.method, c.path, status, env.raw)
		}
	}
}

func TestConsentEndpoints_DisabledWithoutAppURL(t *testing.T) {
	h := newHarness(t, "")
	status, env := h.do(t, "GET", "/api/v1/authserver/get-authorization-request?clientId="+vo.NewId().String(), h.user, nil)
	if status != 400 || !strings.Contains(string(env.raw), "not available") {
		t.Fatalf("describe: %d %s", status, env.raw)
	}
	status, env = h.do(t, "GET", "/api/v1/authserver/get-connected-app-list", h.user, nil)
	if status != 200 || string(env.Data) != "[]" {
		t.Fatalf("list works regardless: %d %s", status, env.raw)
	}
}

func TestConnectedAppEndpoints(t *testing.T) {
	h := newHarness(t, appURL)
	grantID := h.connect(t)
	status, env := h.do(t, "GET", "/api/v1/authserver/get-connected-app-list", h.user, nil)
	if status != 200 || !strings.Contains(string(env.raw), grantID) {
		t.Fatalf("%d %s", status, env.raw)
	}
	status, env = h.do(t, "POST", "/api/v1/authserver/revoke-connected-app", h.user, map[string]any{"id": "nope"})
	if status != 400 {
		t.Fatalf("validation: %d %s", status, env.raw)
	}
	foreign := fixture.New(t, h.db).User(fixture.User{Email: "foreign@example.test"})
	status, env = h.do(t, "POST", "/api/v1/authserver/revoke-connected-app", foreign, map[string]any{"id": grantID})
	if status != 400 || !strings.Contains(string(env.raw), "Connected app not found") {
		t.Fatalf("foreign revoke: %d %s", status, env.raw)
	}
	status, env = h.do(t, "POST", "/api/v1/authserver/revoke-connected-app", h.user, map[string]any{"id": grantID})
	if status != 200 || string(env.Data) != `{"appId":"","approval":""}` {
		t.Fatalf("revoke: %d %s", status, env.raw)
	}
	status, env = h.do(t, "GET", "/api/v1/authserver/get-connected-app-list", h.user, nil)
	if status != 200 || string(env.Data) != "[]" {
		t.Fatalf("list after revoke: %d %s", status, env.raw)
	}
	status, _ = h.do(t, "POST", "/api/v1/authserver/revoke-connected-app", h.user, map[string]any{"id": grantID})
	if status != 400 {
		t.Fatalf("second revoke: %d", status)
	}
}

func TestRevokeConnectedApp_EmbeddableEndpoint(t *testing.T) {
	h := newHarness(t, appURL)
	grantID := h.connect(t)
	repo := authrepo.NewRepo(h.db.Engine, h.db.TX)
	ctx := context.Background()
	grant, err := repo.GetGrant(ctx, vo.MustParseId(grantID))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	app := model.OAuthClientApp{Origin: "https://reports.example.test", FetchedAt: now,
		Manifest: model.AppManifest{Version: 1, Name: "Reports", Permissions: []string{"read"}, Page: "/"}}
	if n, err := repo.SetClientApp(ctx, grant.ClientID, app, nil, false); err != nil || n != 1 {
		t.Fatalf("SetClientApp = %d %v", n, err)
	}
	approval := vo.NewId()
	if err := repo.UpsertApprovedInstall(ctx, &model.OAuthAppInstall{UserID: grant.UserID, ClientID: grant.ClientID, State: model.AppInstallApproved,
		Approved: &model.AppPermissions{Origin: app.Origin, Requested: "read"}, Granted: "read",
		ApprovalID: &approval, ApprovedAt: &now, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}

	status, env := h.do(t, "POST", "/api/v1/authserver/revoke-connected-app", h.user, map[string]any{"id": grantID})
	if want := `{"appId":"` + grant.ClientID.String() + `","approval":"` + approval.String() + `"}`; status != 200 || string(env.Data) != want {
		t.Fatalf("revoke: %d %s, want %s", status, env.raw, want)
	}
	status, env = h.do(t, "GET", "/api/v1/authserver/get-connected-app-list", h.user, nil)
	if status != 200 || string(env.Data) != "[]" {
		t.Fatalf("list after revoke: %d %s", status, env.raw)
	}
	if in, err := repo.GetInstall(ctx, grant.UserID, grant.ClientID); err != nil || in.State != model.AppInstallConsentRequired || in.Approved != nil {
		t.Fatalf("the revoke must leave the app needing consent: %+v %v", in, err)
	}
}

var appRoutes = []struct{ method, path string }{
	{"GET", "/api/v1/apps/get-app-list"},
	{"POST", "/api/v1/apps/preview-app"},
	{"POST", "/api/v1/apps/install-app"},
	{"POST", "/api/v1/apps/update-app"},
	{"POST", "/api/v1/apps/uninstall-app"},
	{"POST", "/api/v1/apps/approve-app"},
	{"POST", "/api/v1/apps/set-app-order"},
	{"POST", "/api/v1/apps/move-app"},
	{"POST", "/api/v1/apps/set-app-launcher"},
}

func TestAppEndpoints_RequireAuth(t *testing.T) {
	h := newHarness(t, appURL)
	for _, r := range appRoutes {
		var body any
		if r.method == "POST" {
			body = map[string]any{}
		}
		if status, env := h.do(t, r.method, r.path, "", body); status != 401 {
			t.Errorf("%s %s: %d %s", r.method, r.path, status, env.raw)
		}
	}
}

func TestAppEndpoints_RefusePersonalToken(t *testing.T) {
	h := newHarness(t, appURL)
	if status, env := h.do(t, "GET", "/api/v1/apps/get-app-list", h.user, nil); status != 200 || string(env.Data) != "[]" {
		t.Fatalf("session: %d %s", status, env.raw)
	}
	h.creds.notSession = true
	approve := map[string]any{"id": "00000000-0000-0000-0000-00000000dead", "origin": "https://notes.example.test", "permissions": []string{"read"}}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/v1/apps/get-app-list", nil},
		{"POST", "/api/v1/apps/approve-app", approve},
	} {
		status, env := h.do(t, c.method, c.path, h.user, c.body)
		if status != 401 || env.Message != "Invalid access token" {
			t.Errorf("%s: %d %s", c.path, status, env.raw)
		}
	}
}

func TestSetAppLauncher_SessionRefused(t *testing.T) {
	h := newHarness(t, appURL)
	status, env := h.do(t, "POST", "/api/v1/apps/set-app-launcher", h.user, map[string]any{"text": "Hi"})
	if status != 401 || env.Message != "Invalid access token" {
		t.Fatalf("%d %s", status, env.raw)
	}
}

// An uninstall that keeps finding the app made global or not global again
// under the locks gives up with a refusal the user can retry, not a 500.
func TestUninstallApp_BusyIsCoded(t *testing.T) {
	h := newHarness(t, appURL)
	ctx := context.Background()
	owner := vo.MustParseId(h.user)
	now := time.Now().UTC()
	client := model.OAuthClient{ID: vo.NewId(), Name: "Busy", RedirectURIs: []string{"https://busy.example.test"}, CreatedAt: now,
		LastUsedAt: &now, OwnerUserID: &owner}
	repo := authrepo.NewRepo(h.db.Engine, h.db.TX)
	if err := repo.InsertClient(ctx, &client); err != nil {
		t.Fatal(err)
	}
	app := model.OAuthClientApp{Origin: "https://busy.example.test", FetchedAt: now,
		Manifest: model.AppManifest{Version: 1, Name: "Busy", Permissions: []string{"read"}, Page: "/"}}
	if _, err := repo.SetClientApp(ctx, client.ID, app, nil, false); err != nil {
		t.Fatal(err)
	}
	// Every session check flips the flag; the one under the locks is rolled
	// back with its attempt, so each attempt sees it flipped.
	h.creds.onSession = func(ctx context.Context) {
		if _, err := h.db.TX.Querier(ctx).ExecContext(ctx, "UPDATE oauth_clients SET is_global = NOT is_global WHERE id = ?", client.ID.String()); err != nil {
			t.Error(err)
		}
	}
	status, env := h.do(t, "POST", "/api/v1/apps/uninstall-app", h.user, map[string]any{"id": client.ID.String()})
	if status != 400 || env.Message != "This app is being updated. Try again in a moment." || !strings.Contains(string(env.raw), `"code"`) {
		t.Fatalf("%d %s", status, env.raw)
	}
	if _, err := repo.GetClient(ctx, client.ID); err != nil {
		t.Fatalf("the app is gone: %v", err)
	}
}

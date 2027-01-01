package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	appauthserver "github.com/econumo/econumo/internal/authserver"
	authserverrepo "github.com/econumo/econumo/internal/authserver/repo"
	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/mailer"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
	"github.com/econumo/econumo/internal/web/middleware"
)

const (
	rigAppURL    = "https://econumo.example.test"
	rigNotes     = "https://notes.example.test"
	rigVerifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	rigChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	rigCallback  = "https://claude.ai/api/mcp/auth_callback"
)

// rigFetcher serves the Notes app with the permissions (write, notifications,
// ai) the test last set.
type rigFetcher struct {
	mu            sync.Mutex
	write         bool
	notifications bool
	ai            bool
	mcp           string
}

func (f *rigFetcher) setMCP(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mcp = path
}

func (f *rigFetcher) setAI(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ai = on
}

func (f *rigFetcher) setNotifications(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notifications = on
}

func (f *rigFetcher) notifies() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.notifications
}

func (f *rigFetcher) writes() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.write
}

func (f *rigFetcher) setWrite(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.write = on
}

func (f *rigFetcher) FetchManifest(_ context.Context, origin string, _ appauthserver.FetchPolicy) (model.FetchedApp, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	perms := rigPermissions(f.write, f.notifications)
	if f.ai {
		perms = append(perms, "ai")
	}
	return model.FetchedApp{Origin: origin, Manifest: model.AppManifest{Version: 1, Name: "Notes",
		Permissions: perms, Page: "/", MCP: f.mcp}}, nil
}

// rigPermissions is the list the Notes manifest asks: read, plus write and
// import when it writes, plus notifications when it notifies.
func rigPermissions(write, notifications bool) []string {
	perms := []string{"read"}
	if write {
		perms = append(perms, "write", "import")
	}
	if notifications {
		perms = append(perms, "notifications")
	}
	return perms
}

// appRig is the real API with the user and authorization-server services as
// Build wires them, and the operator's Notes app (read write import).
type appRig struct {
	h       http.Handler
	users   *appuser.Service
	auth    *appauthserver.Service
	db      *dbtest.DB
	fetcher *rigFetcher
	mail    *rigMail
	notes   vo.Id
}

// rigMail keeps the messages the rig's server sent.
type rigMail struct {
	mu   sync.Mutex
	sent []mailer.Message
}

func (m *rigMail) Send(_ context.Context, msg mailer.Message) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, msg)
	return nil
}

func (m *rigMail) last(t *testing.T) mailer.Message {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.sent) == 0 {
		t.Fatal("no mail sent")
	}
	return m.sent[len(m.sent)-1]
}

// newAppRig takes options that adjust the config and seams before Build.
func newAppRig(t *testing.T, db *dbtest.DB, opts ...func(*config.Config, *Seams)) *appRig {
	t.Helper()
	r := &appRig{db: db, fetcher: &rigFetcher{write: true}, mail: &rigMail{}}
	cfg := config.Config{DatabaseDriver: db.Engine, CurrencyBase: "USD", AllowRegistration: true, AppURL: rigAppURL,
		RateLimitLogin: 1000, RateLimitRegister: 1000, RateLimitWindow: 15 * time.Minute, RateLimitIP: 100000}
	seams := Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar), AppManifestFetcher: r.fetcher, Mailer: r.mail,
		captureAuth: func(u *appuser.Service, a *appauthserver.Service) { r.users, r.auth = u, a }}
	for _, o := range opts {
		o(&cfg, &seams)
	}
	h, _, _, err := Build(cfg, db.Raw, seams)
	if err != nil {
		t.Fatal(err)
	}
	r.h = h
	c, _, err := r.auth.RegisterEmbeddableApp(context.Background(), "Notes", rigNotes, []string{rigCallback}, false)
	if err != nil {
		t.Fatal(err)
	}
	r.notes = c.ID
	return r
}

func (r *appRig) do(t *testing.T, method, path, token, contentType, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out == nil {
		out = map[string]any{"_raw": rec.Body.String()}
	}
	return rec.Code, out
}

func (r *appRig) json(t *testing.T, method, path, token string, body any) (int, map[string]any) {
	t.Helper()
	b := ""
	if body != nil {
		raw, _ := json.Marshal(body)
		b = string(raw)
	}
	return r.do(t, method, path, token, "application/json", b)
}

func (r *appRig) token(t *testing.T, form url.Values) (int, map[string]any) {
	t.Helper()
	return r.do(t, "POST", "/oauth/token", "", "application/x-www-form-urlencoded", form.Encode())
}

func (r *appRig) register(t *testing.T, email, password string) {
	t.Helper()
	if status, out := r.json(t, "POST", "/api/v1/user/register-user", "", map[string]any{"email": email, "password": password, "name": "Rig"}); status != 200 {
		t.Fatalf("register-user: %d %v", status, out)
	}
}

func (r *appRig) login(t *testing.T, email, password string) string {
	t.Helper()
	status, out := r.json(t, "POST", "/api/v1/user/login-user", "", map[string]any{"username": email, "password": password})
	tok, _ := out["token"].(string)
	if status != 200 || tok == "" {
		t.Fatalf("login-user: %d %v", status, out)
	}
	return tok
}

func (r *appRig) principal(t *testing.T, token string) model.Principal {
	t.Helper()
	p, err := r.users.Authenticate(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// notesPermissions switches notifications to the state notesApproval grants.
func (r *appRig) notesPermissions() map[string]any {
	a := r.notesApproval()
	return map[string]any{"id": a["id"], "permissions": a["permissions"], "permission": "notifications", "on": r.fetcher.notifies()}
}

func (r *appRig) notesApproval() map[string]any {
	notifies := r.fetcher.notifies()
	grant := []string{}
	if notifies {
		grant = append(grant, "notifications")
	}
	return map[string]any{"id": r.notes.String(), "origin": rigNotes, "permissions": rigPermissions(r.fetcher.writes(), notifies), "grant": grant}
}

func (r *appRig) codeRequest() map[string]any {
	return map[string]any{"id": r.notes.String(), "codeChallenge": rigChallenge, "origin": rigNotes}
}

// writeToken approves Notes and exchanges an app code for a real OAuth token.
func (r *appRig) writeToken(t *testing.T, session string) string {
	t.Helper()
	if status, out := r.json(t, "POST", "/api/v1/apps/install-app", session, map[string]any{"id": r.notes.String()}); status != 200 {
		t.Fatalf("install-app: %d %v", status, out)
	}
	if status, out := r.json(t, "POST", "/api/v1/apps/approve-app", session, r.notesApproval()); status != 200 {
		t.Fatalf("approve-app: %d %v", status, out)
	}
	status, out := r.json(t, "POST", "/api/v1/apps/issue-app-code", session, r.codeRequest())
	data, _ := out["data"].(map[string]any)
	code, _ := data["code"].(string)
	if status != 200 || code == "" {
		t.Fatalf("issue-app-code: %d %v", status, out)
	}
	status, out = r.token(t, url.Values{"grant_type": {"authorization_code"}, "client_id": {r.notes.String()}, "code": {code},
		"redirect_uri": {rigNotes}, "code_verifier": {rigVerifier}, "resource": {rigAppURL + "/mcp"}})
	access, _ := out["access_token"].(string)
	if status != 200 || access == "" || out["scope"] != "app" {
		t.Fatalf("token: %d %v", status, out)
	}
	return access
}

func wantFrozen401(t *testing.T, label string, status int, out map[string]any) {
	t.Helper()
	if status != 401 || out["message"] != "Invalid access token" {
		t.Errorf("%s: %d %v, want the frozen 401", label, status, out)
	}
}

func TestAppSessionRoutes_RealTokens(t *testing.T) {
	r := newAppRig(t, dbtest.New(t))
	r.register(t, "apps@example.test", "apps-password-1")
	session := r.login(t, "apps@example.test", "apps-password-1")
	status, out := r.json(t, "POST", "/api/v1/user/create-personal-token", session, map[string]any{"name": "CLI", "scope": "full"})
	data, _ := out["data"].(map[string]any)
	pat, _ := data["token"].(string)
	if status != 200 || pat == "" {
		t.Fatalf("create-personal-token: %d %v", status, out)
	}
	// set-app-permissions needs an optional permission to switch.
	r.fetcher.setNotifications(true)
	if _, err := r.auth.RefreshApp(context.Background(), r.notes); err != nil {
		t.Fatal(err)
	}
	oauth := r.writeToken(t, session)
	for name, tok := range map[string]string{"pat": pat, "oauth": oauth} {
		if status, out := r.json(t, "GET", "/api/v1/account/get-account-list", tok, nil); status != 200 {
			t.Fatalf("%s is not live: %d %v", name, status, out)
		}
	}

	id := map[string]any{"id": r.notes.String()}
	routes := []struct {
		method, path string
		body         any
		status       int
	}{
		{"GET", "get-app-list", nil, 200},
		{"POST", "preview-app", map[string]any{"url": rigNotes}, 200},
		{"POST", "install-app", id, 200},
		{"POST", "update-app", id, 400},
		{"POST", "approve-app", r.notesApproval(), 200},
		{"POST", "set-app-permissions", r.notesPermissions(), 200},
		{"POST", "set-app-order", map[string]any{"ids": []string{r.notes.String()}}, 200},
		{"POST", "move-app", map[string]any{"id": r.notes.String(), "folderId": vo.NewId().String()}, 400},
		{"POST", "issue-app-code", r.codeRequest(), 200},
		{"POST", "uninstall-app", id, 200},
	}
	for _, rt := range routes {
		for name, tok := range map[string]string{"pat": pat, "oauth": oauth} {
			status, out := r.json(t, rt.method, "/api/v1/apps/"+rt.path, tok, rt.body)
			wantFrozen401(t, rt.path+" with "+name, status, out)
		}
	}
	for _, rt := range routes {
		if status, out := r.json(t, rt.method, "/api/v1/apps/"+rt.path, session, rt.body); status != rt.status {
			t.Errorf("%s with the session: %d %v, want %d", rt.path, status, out, rt.status)
		}
	}
}

// A reclaim that commits after the middleware accepted the session leaves the
// app writes made with that principal refused and nothing written.
func TestAppSessionRoutes_ReclaimBetweenAuthAndLock(t *testing.T) {
	r := newAppRig(t, dbtest.New(t))
	r.register(t, "reclaim@example.test", "reclaim-password-1")
	session := r.login(t, "reclaim@example.test", "reclaim-password-1")
	r.writeToken(t, session)
	p := r.principal(t, session)
	ctx := context.Background()
	if err := r.users.AdminChangePassword(ctx, "reclaim@example.test", "reclaim-password-2"); err != nil {
		t.Fatal(err)
	}
	calls := map[string]func() error{
		"approve": func() error {
			_, err := r.auth.ApproveApp(ctx, p.UserID, p.TokenID, model.ApproveAppRequest{ID: r.notes.String(), Origin: rigNotes, Permissions: []string{"read", "write", "import"}})
			return err
		},
		"issue": func() error {
			_, err := r.auth.IssueAppCode(ctx, p.UserID, p.TokenID, model.IssueAppCodeRequest{ID: r.notes.String(), CodeChallenge: rigChallenge, Origin: rigNotes})
			return err
		},
		"uninstall": func() error {
			_, err := r.auth.UninstallApp(ctx, p.UserID, p.TokenID, model.AppIDRequest{ID: r.notes.String()})
			return err
		},
	}
	for name, call := range calls {
		if u, ok := errs.AsUnauthorized(call()); !ok || u.Msg != "Invalid access token" {
			t.Errorf("%s: want the frozen 401", name)
		}
	}
	for table, n := range map[string]int{
		// The reclaim leaves the earlier approval as consent_required, never approved.
		"approved oauth_app_installs": r.count(t, "SELECT COUNT(*) FROM oauth_app_installs WHERE user_id = ? AND state <> 'consent_required'", p.UserID),
		"oauth_authorization_codes":   r.count(t, "SELECT COUNT(*) FROM oauth_authorization_codes WHERE user_id = ?", p.UserID),
		"live oauth_grants":           r.count(t, "SELECT COUNT(*) FROM oauth_grants WHERE user_id = ? AND revoked_at IS NULL", p.UserID),
	} {
		if n != 0 {
			t.Errorf("%s: %d rows left", table, n)
		}
	}
}

func (r *appRig) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	for i, a := range args {
		if id, ok := a.(vo.Id); ok {
			args[i] = id.String()
		}
	}
	var n int
	if err := r.db.Raw.QueryRowContext(context.Background(), r.db.Rebind(query), args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestExchange_LegacyCodeAndRefreshUnchanged(t *testing.T) {
	r := newAppRig(t, dbtest.New(t))
	r.register(t, "legacy@example.test", "legacy-password-1")
	session := r.login(t, "legacy@example.test", "legacy-password-1")
	status, out := r.json(t, "POST", "/api/v1/authserver/approve-authorization", session, map[string]any{
		"clientId": r.notes.String(), "redirectUri": rigCallback, "responseType": "code", "codeChallenge": rigChallenge,
		"codeChallengeMethod": "S256", "resource": rigAppURL + "/mcp", "state": "st"})
	data, _ := out["data"].(map[string]any)
	redirect, _ := data["redirectUrl"].(string)
	u, err := url.Parse(redirect)
	if status != 200 || err != nil || u.Query().Get("code") == "" {
		t.Fatalf("approve-authorization: %d %v", status, out)
	}
	if n := r.count(t, "SELECT COUNT(*) FROM oauth_authorization_codes WHERE approval_id IS NULL"); n != 1 {
		t.Fatalf("%d redirect-flow codes without an approval", n)
	}
	status, out = r.token(t, url.Values{"grant_type": {"authorization_code"}, "client_id": {r.notes.String()}, "code": {u.Query().Get("code")},
		"redirect_uri": {rigCallback}, "code_verifier": {rigVerifier}, "resource": {rigAppURL + "/mcp"}})
	refresh, _ := out["refresh_token"].(string)
	if status != 200 || out["scope"] != "mcp" || refresh == "" {
		t.Fatalf("exchange: %d %v", status, out)
	}
	status, out = r.token(t, url.Values{"grant_type": {"refresh_token"}, "client_id": {r.notes.String()}, "refresh_token": {refresh}})
	next, _ := out["refresh_token"].(string)
	if status != 200 || out["scope"] != "mcp" || next == "" || next == refresh {
		t.Fatalf("refresh: %d %v", status, out)
	}
	status, out = r.token(t, url.Values{"grant_type": {"refresh_token"}, "client_id": {r.notes.String()}, "refresh_token": {next}})
	if status != 200 {
		t.Fatalf("second refresh: %d %v", status, out)
	}
	if n := r.count(t, "SELECT COUNT(*) FROM oauth_app_installs"); n != 0 {
		t.Fatalf("%d install rows", n)
	}
}

// assistantRig is an assistant connected through the public routes to an app
// with its own MCP server, with the real token store. The app has no secret
// when it was installed by address.
type assistantRig struct {
	*appRig
	session, app, secret, assistant, address string
	access, refresh                          string
}

const assistantEmail = "assistant@example.test"

func connectAssistant(t *testing.T, r *appRig) *assistantRig {
	t.Helper()
	const origin = "https://checklists.example.test"
	a := &assistantRig{appRig: r, secret: "checklists-secret", address: origin + "/mcp"}
	r.register(t, assistantEmail, "assistant-password-1")
	a.session = r.login(t, assistantEmail, "assistant-password-1")
	ctx, now, sum := context.Background(), time.Now().UTC(), sha256.Sum256([]byte(a.secret))
	secretHash := hex.EncodeToString(sum[:])
	app, assistant := vo.NewId(), vo.NewId()
	a.app, a.assistant = app.String(), assistant.String()
	repo := authserverrepo.NewRepo(r.db.Engine, r.db.TX)
	for _, c := range []*model.OAuthClient{
		{ID: app, Name: "Checklists", RedirectURIs: []string{origin}, SecretHash: &secretHash, CreatedAt: now, IsGlobal: true},
		{ID: assistant, Name: "Claude", RedirectURIs: []string{rigCallback}, CreatedAt: now},
	} {
		if err := repo.InsertClient(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.SetClientApp(ctx, app, model.OAuthClientApp{Origin: origin, FetchedAt: now, CheckedAt: &now,
		Manifest: model.AppManifest{Version: 1, Name: "Checklists", Permissions: []string{"read"}, Page: "/", MCP: "/mcp"}}, nil, false); err != nil {
		t.Fatal(err)
	}
	fixture.New(t, r.db).OAuthAppInstall(fixture.OAuthAppInstall{UserID: r.principal(t, a.session).UserID.String(), ClientID: a.app,
		Origin: origin, ApprovalID: vo.NewId().String(), ConnectedOrigin: origin})
	a.take(t, "exchange", url.Values{"grant_type": {"authorization_code"}, "client_id": {a.assistant}, "code": {a.code(t)},
		"redirect_uri": {rigCallback}, "code_verifier": {rigVerifier}, "resource": {a.address}})
	return a
}

// connectOwnAssistant is connectAssistant for an app the user installs from its
// address and opens, all through the public routes.
func connectOwnAssistant(t *testing.T, r *appRig, email string) *assistantRig {
	t.Helper()
	a := &assistantRig{appRig: r, address: rigCalendar + "/mcp"}
	r.fetcher.setMCP("/mcp")
	r.register(t, email, "assistant-password-1")
	a.session = r.login(t, email, "assistant-password-1")
	status, out := r.json(t, "POST", "/api/v1/apps/install-app", a.session,
		map[string]any{"url": rigCalendar, "permissions": rigPermissions(r.fetcher.writes(), false)})
	data, _ := out["data"].(map[string]any)
	a.app, _ = data["id"].(string)
	if status != 200 || a.app == "" || data["mcpUrl"] != a.address {
		t.Fatalf("install-app: %d %v", status, out)
	}
	a.openApp(t)
	a.assistant = vo.NewId().String()
	if err := authserverrepo.NewRepo(r.db.Engine, r.db.TX).InsertClient(context.Background(),
		&model.OAuthClient{ID: vo.MustParseId(a.assistant), Name: "Claude", RedirectURIs: []string{rigCallback}, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	a.take(t, "exchange", url.Values{"grant_type": {"authorization_code"}, "client_id": {a.assistant}, "code": {a.code(t)},
		"redirect_uri": {rigCallback}, "code_verifier": {rigVerifier}, "resource": {a.address}})
	return a
}

// openApp is the app's own sign-in in its frame.
func (a *assistantRig) openApp(t *testing.T) {
	t.Helper()
	status, out := a.json(t, "POST", "/api/v1/apps/issue-app-code", a.session,
		map[string]any{"id": a.app, "codeChallenge": rigChallenge, "origin": rigCalendar})
	data, _ := out["data"].(map[string]any)
	code, _ := data["code"].(string)
	if status != 200 || code == "" {
		t.Fatalf("issue-app-code: %d %v", status, out)
	}
	if status, out := a.token(t, url.Values{"grant_type": {"authorization_code"}, "client_id": {a.app}, "code": {code},
		"redirect_uri": {rigCalendar}, "code_verifier": {rigVerifier}}); status != 200 {
		t.Fatalf("the app's own sign-in: %d %v", status, out)
	}
}

// code approves the assistant for the app through the consent routes.
func (a *assistantRig) code(t *testing.T) string {
	t.Helper()
	q := url.Values{"clientId": {a.assistant}, "redirectUri": {rigCallback}, "responseType": {"code"}, "codeChallenge": {rigChallenge},
		"codeChallengeMethod": {"S256"}, "resource": {a.address}, "scope": {"app_mcp"}}
	status, out := a.json(t, "GET", "/api/v1/authserver/get-authorization-request?"+q.Encode(), a.session, nil)
	data, _ := out["data"].(map[string]any)
	if status != 200 || data["appReady"] != true {
		t.Fatalf("get-authorization-request: %d %v", status, out)
	}
	body := map[string]any{"appApproval": data["appApproval"]}
	for k := range q {
		body[k] = q.Get(k)
	}
	status, out = a.json(t, "POST", "/api/v1/authserver/approve-authorization", a.session, body)
	data, _ = out["data"].(map[string]any)
	redirect, _ := data["redirectUrl"].(string)
	u, err := url.Parse(redirect)
	if status != 200 || err != nil || u.Query().Get("code") == "" {
		t.Fatalf("approve-authorization: %d %v", status, out)
	}
	return u.Query().Get("code")
}

func (a *assistantRig) take(t *testing.T, step string, form url.Values) {
	t.Helper()
	status, out := a.token(t, form)
	a.access, _ = out["access_token"].(string)
	a.refresh, _ = out["refresh_token"].(string)
	if status != 200 || out["scope"] != "app_mcp" || a.access == "" || a.refresh == "" {
		t.Fatalf("%s: %d %v", step, status, out)
	}
}

func (a *assistantRig) introspectForm() url.Values {
	if a.secret == "" {
		return url.Values{"token": {a.access}, "resource": {a.address}}
	}
	return url.Values{"token": {a.access}, "client_id": {a.app}, "client_secret": {a.secret}}
}

func (a *assistantRig) introspect(t *testing.T) map[string]any {
	t.Helper()
	status, out := a.do(t, "POST", "/oauth/introspect", "", "application/x-www-form-urlencoded",
		a.introspectForm().Encode())
	if status != 200 {
		t.Fatalf("introspect: %d %v", status, out)
	}
	return out
}

func (a *assistantRig) wantActive(t *testing.T, step string) {
	t.Helper()
	out := a.introspect(t)
	exp, _ := out["exp"].(float64)
	delete(out, "exp")
	want := map[string]any{"active": true, "scope": "app_mcp", "token_type": "Bearer", "client_id": a.assistant,
		"sub": a.principal(t, a.session).UserID.String(), "aud": a.address, "iss": rigAppURL}
	// PostgreSQL rounds the stored expiry to the nearest second, so it can lie just past the hour.
	if left := time.Until(time.Unix(int64(exp), 0)); !maps.Equal(out, want) || left < 55*time.Minute || left > time.Hour+time.Second {
		t.Fatalf("%s: %v (expires in %v), want %v", step, out, left, want)
	}
}

func (a *assistantRig) wantInactive(t *testing.T, step string) {
	t.Helper()
	if out := a.introspect(t); !maps.Equal(out, map[string]any{"active": false}) {
		t.Fatalf("%s: %v", step, out)
	}
}

func TestAppMCPSignIn_RealTokens(t *testing.T) {
	a := connectAssistant(t, newAppRig(t, dbtest.New(t)))
	a.wantActive(t, "exchange")
	a.take(t, "refresh", url.Values{"grant_type": {"refresh_token"}, "client_id": {a.assistant}, "refresh_token": {a.refresh}, "resource": {a.address}})
	a.wantActive(t, "refresh")
}

// Two users installed the same address: each assistant acts for its own user.
func TestOwnAppMCPSignIn_RealTokens(t *testing.T) {
	r := newAppRig(t, dbtest.New(t))
	a, b := connectOwnAssistant(t, r, assistantEmail), connectOwnAssistant(t, r, "other@example.test")
	if a.app == b.app {
		t.Fatal("one client for two users")
	}
	for _, x := range []*assistantRig{a, b} {
		x.wantActive(t, "exchange")
		x.take(t, "refresh", url.Values{"grant_type": {"refresh_token"}, "client_id": {x.assistant}, "refresh_token": {x.refresh}, "resource": {x.address}})
		x.wantActive(t, "refresh")
	}
}

// Everything that ends the app's MCP server ends the assistant's grant and its
// access token, not only the answer about it. The other user keeps theirs.
func TestOwnAppMCP_ConnectionEnds(t *testing.T) {
	for name, end := range map[string]func(t *testing.T, a *assistantRig) (path string, clients int){
		"uninstalled": func(*testing.T, *assistantRig) (string, int) { return "/api/v1/apps/uninstall-app", 0 },
		"address changed": func(_ *testing.T, a *assistantRig) (string, int) {
			a.fetcher.setMCP("/other")
			return "/api/v1/apps/update-app", 1
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newAppRig(t, dbtest.New(t))
			a, b := connectOwnAssistant(t, r, assistantEmail), connectOwnAssistant(t, r, "other@example.test")
			a.code(t) // and one never exchanged
			left := func(x *assistantRig) [3]int {
				user := x.principal(t, x.session).UserID
				return [3]int{
					x.count(t, "SELECT COUNT(*) FROM oauth_authorization_codes WHERE user_id = ? AND scope = 'app_mcp'", user),
					x.count(t, "SELECT COUNT(*) FROM oauth_grants WHERE user_id = ? AND scope = 'app_mcp' AND revoked_at IS NULL", user),
					x.count(t, "SELECT COUNT(*) FROM access_tokens WHERE user_id = ? AND scope = 'app_mcp' AND revoked_at IS NULL", user),
				}
			}
			if n := left(a); n != [3]int{1, 1, 1} {
				t.Fatalf("before: codes, grants, tokens = %v", n)
			}
			path, clients := end(t, a)
			if status, out := a.json(t, "POST", path, a.session, map[string]any{"id": a.app}); status != 200 {
				t.Fatalf("%s: %d %v", path, status, out)
			}
			if n := left(a); n != [3]int{} {
				t.Errorf("left: codes, grants, tokens = %v", n)
			}
			if n := a.count(t, "SELECT COUNT(*) FROM oauth_clients WHERE id = ?", a.app); n != clients {
				t.Errorf("%d app clients, want %d", n, clients)
			}
			a.wantInactive(t, name)
			if n := left(b); n != [3]int{0, 1, 1} {
				t.Errorf("the other user's codes, grants, tokens = %v", n)
			}
			b.wantActive(t, "the other user")
		})
	}
}

func TestIntrospect_ConnectionEnds(t *testing.T) {
	for name, end := range map[string]func(t *testing.T, a *assistantRig){
		"app uninstalled": func(t *testing.T, a *assistantRig) {
			if status, out := a.json(t, "POST", "/api/v1/apps/uninstall-app", a.session, map[string]any{"id": a.app}); status != 200 {
				t.Fatalf("uninstall-app: %d %v", status, out)
			}
		},
		"user deactivated": func(t *testing.T, a *assistantRig) {
			if err := a.users.AdminDeactivate(context.Background(), assistantEmail); err != nil {
				t.Fatal(err)
			}
		},
		"user marked for deletion": func(t *testing.T, a *assistantRig) {
			if err := a.users.AdminMarkDeleted(context.Background(), assistantEmail); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := connectAssistant(t, newAppRig(t, dbtest.New(t)))
			end(t, a)
			a.wantInactive(t, name)
		})
	}
}

// An assistant's grant and outstanding code for an app go with everything else
// of the user; the app stays for the others.
func TestAssistantAccess_EndsWithTheUser(t *testing.T) {
	ctx := context.Background()
	for name, end := range map[string]func(a *assistantRig) error{
		"reclaim": func(a *assistantRig) error {
			return a.users.AdminChangePassword(ctx, assistantEmail, "assistant-password-2")
		},
		"wipe": func(a *assistantRig) error {
			if err := a.users.AdminMarkDeleted(ctx, assistantEmail); err != nil {
				return err
			}
			_, err := a.users.AdminDelete(ctx, assistantEmail)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := connectAssistant(t, newAppRig(t, dbtest.New(t)))
			a.code(t)
			user := a.principal(t, a.session).UserID
			left := func() [3]int {
				return [3]int{
					a.count(t, "SELECT COUNT(*) FROM oauth_authorization_codes WHERE user_id = ?", user),
					a.count(t, "SELECT COUNT(*) FROM oauth_grants WHERE user_id = ? AND revoked_at IS NULL", user),
					a.count(t, "SELECT COUNT(*) FROM access_tokens WHERE user_id = ? AND kind = 'oauth' AND revoked_at IS NULL", user),
				}
			}
			if n := left(); n != [3]int{1, 1, 1} {
				t.Fatalf("before: codes, grants, tokens = %v", n)
			}
			if err := end(a); err != nil {
				t.Fatal(err)
			}
			if n := left(); n != [3]int{} {
				t.Errorf("left: codes, grants, tokens = %v", n)
			}
			a.wantInactive(t, name)
			if n := a.count(t, "SELECT COUNT(*) FROM oauth_clients WHERE id = ?", a.app); n != 1 {
				t.Error("the app is gone")
			}
			if n := a.count(t, "SELECT COUNT(*) FROM users WHERE id = ?", user); (n == 0) != (name == "wipe") {
				t.Errorf("%d user rows", n)
			}
		})
	}
}

// The app holds this token, so on Econumo itself it must open nothing and
// change nothing: not the timezone, the last uses or the grant's ceiling.
func TestAppMCPToken_DoesNothingOnEconumo(t *testing.T) {
	a := connectAssistant(t, newAppRig(t, dbtest.New(t), func(cfg *config.Config, _ *Seams) { cfg.RateLimitApp = 2 }))
	ctx := context.Background()
	user := a.principal(t, a.session).UserID
	if err := a.users.PersistTimezone(ctx, user, "Asia/Tokyo"); err != nil {
		t.Fatal(err)
	}
	// Long ago, so that a use would be recorded: activity is stamped once a day.
	old := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	a.db.Exec(t, a.db.Rebind(`UPDATE access_tokens SET last_used_at = ? WHERE kind = 'oauth'`), old)
	a.db.Exec(t, a.db.Rebind(`UPDATE users SET last_active_at = ? WHERE id = ?`), old, user.String())

	call := func(method, path, token string) (int, map[string]any) {
		req := httptest.NewRequest(method, path, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Timezone", "Europe/Amsterdam")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		a.h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	checked := 0
	for route := range middleware.AppAccessRoutes {
		method, path, _ := strings.Cut(route, " ")
		// Public routes do not ask for a token, and the desktop ones are not mounted.
		if status, out := call(method, path, ""); status != 401 || out["message"] != "Access token not found" {
			continue
		}
		checked++
		status, out := call(method, path, a.access)
		wantFrozen401(t, route, status, out)
	}
	if checked < 150 {
		t.Fatalf("only %d authenticated routes checked", checked)
	}
	status, out := call("POST", "/mcp", a.access)
	wantFrozen401(t, "/mcp", status, out)

	if tz, err := a.users.GetTimezone(ctx, user); err != nil || tz != "Asia/Tokyo" {
		t.Errorf("stored timezone = %q %v", tz, err)
	}
	for _, q := range []string{
		`SELECT COUNT(*) FROM access_tokens WHERE kind = 'oauth' AND last_used_at = ?`,
		`SELECT COUNT(*) FROM users WHERE last_active_at = ?`,
	} {
		var n int
		if err := a.db.Raw.QueryRowContext(ctx, a.db.Rebind(q), old).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: %d %v, want the time unchanged", q, n, err)
		}
	}
	a.wantActive(t, "after the refusals")
}

func TestIntrospect_ThrottledPerAddress(t *testing.T) {
	r := newAppRig(t, dbtest.New(t))
	ask := func() (int, map[string]any) {
		req := httptest.NewRequest("POST", "/oauth/introspect", strings.NewReader(url.Values{"token": {"x"}, "client_id": {vo.NewId().String()}}.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		r.h.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	for i := range 60 {
		if status, out := ask(); status != 401 || out["error"] != "invalid_client" {
			t.Fatalf("call %d = %d %v", i+1, status, out)
		}
	}
	if status, out := ask(); status != 429 {
		t.Fatalf("61st call = %d %v, want 429", status, out)
	}
}

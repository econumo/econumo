package middleware_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/middleware"
)

type scopedAuthn struct {
	scope     model.TokenScope
	level     model.AccessLevel
	userID    vo.Id
	grantID   *vo.Id
	clientID  *vo.Id
	appOrigin string
	appName   string
	tokenKind string
	tokenName string
	perms     model.PermissionSet
}

func (a scopedAuthn) Authenticate(context.Context, string) (model.Principal, error) {
	id := a.userID
	if id.IsZero() {
		id = vo.NewId()
	}
	level := a.level
	if level == "" {
		level = model.AccessLevelFull
	}
	return model.Principal{
		UserID: id, TokenID: id, Level: level, Scope: a.scope,
		GrantID: a.grantID, ClientID: a.clientID, AppOrigin: a.appOrigin, AppName: a.appName,
		TokenKind: a.tokenKind, TokenName: a.tokenName, Permissions: a.perms,
	}, nil
}

func TestAuth_ScopeGate(t *testing.T) {
	cases := []struct {
		name   string
		scope  model.TokenScope
		method string
		path   string
		want   int
	}{
		{"full anywhere", model.TokenScopeFull, http.MethodGet, "/api/v1/user/get-user-data", http.StatusOK},
		{"ingest on ingest route", model.TokenScopeIngest, http.MethodPost, "/api/v1/import/ingest-apple-wallet", http.StatusOK},
		{"ingest on read route", model.TokenScopeIngest, http.MethodGet, "/api/v1/user/get-user-data", http.StatusUnauthorized},
		{"ingest on other import route", model.TokenScopeIngest, http.MethodPost, "/api/v1/import/create-source", http.StatusUnauthorized},
		{"empty scope fails closed", model.TokenScope(""), http.MethodGet, "/api/v1/user/get-user-data", http.StatusUnauthorized},
		{"unknown scope on ingest route", model.TokenScope("admin"), http.MethodPost, "/api/v1/import/ingest-apple-wallet", http.StatusUnauthorized},
		{"read on allowlisted GET", model.TokenScopeRead, http.MethodGet, "/api/v1/tag/get-tag-list", http.StatusOK},
		{"read on non-allowlisted GET", model.TokenScopeRead, http.MethodGet, "/api/v1/user/get-session-list", http.StatusUnauthorized},
		{"read POST on allowlisted path", model.TokenScopeRead, http.MethodPost, "/api/v1/tag/get-tag-list", http.StatusUnauthorized},
		{"read POST write", model.TokenScopeRead, http.MethodPost, "/api/v1/tag/create-tag", http.StatusUnauthorized},
		{"read HEAD", model.TokenScopeRead, http.MethodHead, "/api/v1/tag/get-tag-list", http.StatusUnauthorized},
		{"read on ingest", model.TokenScopeRead, http.MethodPost, "/api/v1/import/ingest-apple-wallet", http.StatusUnauthorized},
		{"read POST on /mcp", model.TokenScopeRead, http.MethodPost, "/mcp", http.StatusUnauthorized},
		{"read GET on /mcp", model.TokenScopeRead, http.MethodGet, "/mcp", http.StatusUnauthorized},
		{"empty scope on ingest route", model.TokenScope(""), http.MethodPost, "/api/v1/import/ingest-apple-wallet", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ran bool
			h := middleware.Auth(scopedAuthn{scope: tc.scope})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ran = true }))
			req := httptest.NewRequest(tc.method, tc.path, nil)
			req.Header.Set("Authorization", "Bearer x")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tc.want, rec.Body.String())
			}
			if (tc.want == http.StatusOK) != ran {
				t.Fatalf("handler ran = %v", ran)
			}
			if tc.want == http.StatusUnauthorized && !strings.Contains(rec.Body.String(), `"message":"Invalid access token"`) {
				t.Fatalf("401 body must carry the frozen message, got %s", rec.Body.String())
			}
		})
	}
}

func TestAuthWith_MCPScopeNeedsAllowMCPScope(t *testing.T) {
	cases := []struct {
		name  string
		scope model.TokenScope
		path  string
		allow bool
		want  int
	}{
		{"mcp token on /mcp, not allowed", model.TokenScopeMCP, "/mcp", false, http.StatusUnauthorized},
		{"mcp token on /mcp, allowed", model.TokenScopeMCP, "/mcp", true, http.StatusOK},
		{"mcp token off /mcp, allowed", model.TokenScopeMCP, "/api/v1/user/get-user-data", true, http.StatusUnauthorized},
		{"read token on /mcp, allowed", model.TokenScopeRead, "/mcp", true, http.StatusUnauthorized},
		{"app_mcp token on /mcp, allowed", model.TokenScopeAppMCP, "/mcp", true, http.StatusUnauthorized},
		{"app_mcp token off /mcp, allowed", model.TokenScopeAppMCP, "/api/v1/user/get-user-data", true, http.StatusUnauthorized},
		{"full token on /mcp, not allowed", model.TokenScopeFull, "/mcp", false, http.StatusOK},
		{"full token on /mcp, allowed", model.TokenScopeFull, "/mcp", true, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ran bool
			h := middleware.AuthWith(scopedAuthn{scope: tc.scope}, middleware.AuthOptions{AllowMCPScope: tc.allow})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ran = true }))
			req := httptest.NewRequest(http.MethodPost, tc.path, nil)
			req.Header.Set("Authorization", "Bearer x")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want || (tc.want == http.StatusOK) != ran {
				t.Fatalf("status = %d (ran %v), want %d; body %s", rec.Code, ran, tc.want, rec.Body.String())
			}
			if tc.want == http.StatusUnauthorized && !strings.Contains(rec.Body.String(), `"message":"Invalid access token"`) {
				t.Fatalf("401 body must carry the frozen message, got %s", rec.Body.String())
			}
		})
	}
}

func TestAuthWith_RefusedMCPTokenCarriesChallenge(t *testing.T) {
	const challenge = `Bearer resource_metadata="https://x.test/.well-known/oauth-protected-resource/mcp"`
	h := middleware.AuthWith(scopedAuthn{scope: model.TokenScopeMCP}, middleware.AuthOptions{Challenge: challenge})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Header.Set("Authorization", "Bearer x")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != challenge {
		t.Fatalf("%d %q", rec.Code, rec.Header().Get("WWW-Authenticate"))
	}
}

func TestRedirectReadRoutes_ExactContract(t *testing.T) {
	want := []string{
		"/api/v1/user/get-user-data", "/api/v1/account/get-account-list",
		"/api/v1/category/get-category-list", "/api/v1/tag/get-tag-list",
		"/api/v1/label/get-label-list", "/api/v1/currency/get-currency-list",
		"/api/v1/currency/get-currency-rate-list",
		"/api/v1/transaction/get-account-transaction-list",
		"/api/v1/transaction/get-transaction-list",
	}
	got := map[string]bool{}
	for route, r := range middleware.AppAccessRoutes {
		if r.RedirectRead {
			got[route] = true
		}
	}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for _, p := range want {
		if !got["GET "+p] {
			t.Fatalf("missing GET %s", p)
		}
	}
}

type readonlyAuthn struct{}

func (readonlyAuthn) Authenticate(context.Context, string) (model.Principal, error) {
	id := vo.NewId()
	return model.Principal{UserID: id, TokenID: id, Level: model.AccessLevelReadonly, Scope: model.TokenScopeFull}, nil
}

func TestAuth_StoresAccessLevel(t *testing.T) {
	var got model.AccessLevel
	var ok bool
	h := middleware.Auth(readonlyAuthn{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok = middleware.AccessLevelFromCtx(r.Context())
	}))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/user/get-user-data", nil)
	req.Header.Set("Authorization", "Bearer x")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if !ok || got != model.AccessLevelReadonly {
		t.Fatalf("got (%q, %v)", got, ok)
	}
}

const notesOrigin = "https://notes.example.test"

type appCall struct {
	method, path, origin string
	ctx                  context.Context
	opts                 middleware.AuthOptions
}

func serveApp(t *testing.T, authn middleware.TokenAuthenticator, c appCall) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	var ran bool
	h := middleware.AuthWith(authn, c.opts)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ran = true }))
	req := httptest.NewRequest(c.method, c.path, nil)
	if c.ctx != nil {
		req = req.WithContext(c.ctx)
	}
	req.Header.Set("Authorization", "Bearer x")
	if c.origin != "" {
		req.Header.Set("Origin", c.origin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if (rec.Code == http.StatusOK) != ran {
		t.Fatalf("%s %s: status %d but handler ran = %v", c.method, c.path, rec.Code, ran)
	}
	if rec.Code == http.StatusUnauthorized && !strings.Contains(rec.Body.String(), `"message":"Invalid access token"`) {
		t.Fatalf("401 body must carry the frozen message, got %s", rec.Body.String())
	}
	return rec, ran
}

// The sets an app grant may hold: Notes' and a read-only app's.
const (
	allApp  model.PermissionSet = "import read write"
	readApp model.PermissionSet = "read"
)

// clientToken is a token of a grant of an embeddable client (origin "" for a
// plain client), with any scope.
func clientToken(scope model.TokenScope, origin string) scopedAuthn {
	client, grant := vo.NewId(), vo.NewId()
	return scopedAuthn{scope: scope, clientID: &client, grantID: &grant, appOrigin: origin}
}

// appToken is an admitted app token whose approval grants perms.
func appToken(perms model.PermissionSet, origin string) scopedAuthn {
	a := clientToken(model.TokenScopeApp, origin)
	a.perms = perms
	return a
}

func TestAuth_AppTokenGate(t *testing.T) {
	write := appToken(allApp, notesOrigin)
	cases := []struct {
		name  string
		authn scopedAuthn
		call  appCall
		want  int
	}{
		{"write on allowed POST", write, appCall{method: http.MethodPost, path: "/api/v1/transaction/create-transaction"}, http.StatusOK},
		{"write on allowed GET", write, appCall{method: http.MethodGet, path: "/api/v1/account/get-account-list"}, http.StatusOK},
		{"write on update-password", write, appCall{method: http.MethodPost, path: "/api/v1/user/update-password"}, http.StatusUnauthorized},
		{"write on create-tag", write, appCall{method: http.MethodPost, path: "/api/v1/tag/create-tag"}, http.StatusUnauthorized},
		{"write on create-comment", write, appCall{method: http.MethodPost, path: "/api/v1/budget/create-comment"}, http.StatusOK},
		{"write on get-connection-list", write, appCall{method: http.MethodGet, path: "/api/v1/connection/get-connection-list"}, http.StatusOK},
		{"write on get-session-list", write, appCall{method: http.MethodGet, path: "/api/v1/user/get-session-list"}, http.StatusUnauthorized},
		{"write on generate-invite", write, appCall{method: http.MethodPost, path: "/api/v1/connection/generate-invite"}, http.StatusUnauthorized},
		{"write on unknown route", write, appCall{method: http.MethodPost, path: "/api/v1/tag/no-such-route"}, http.StatusUnauthorized},
		{"write on allowed path, wrong method", write, appCall{method: http.MethodGet, path: "/api/v1/transaction/create-transaction"}, http.StatusUnauthorized},
		{"write on the launcher", write, appCall{method: http.MethodPost, path: middleware.AppLauncherPath}, http.StatusOK},
		{"write on /mcp", write, appCall{method: http.MethodPost, path: "/mcp", opts: middleware.AuthOptions{AllowMCPScope: true}}, http.StatusUnauthorized},
		{"write without an app origin", appToken(allApp, ""), appCall{method: http.MethodPost, path: "/api/v1/transaction/create-transaction"}, http.StatusUnauthorized},
		{"read app on the launcher", appToken(readApp, notesOrigin), appCall{method: http.MethodPost, path: middleware.AppLauncherPath}, http.StatusOK},
		{"read app on a write", appToken(readApp, notesOrigin), appCall{method: http.MethodPost, path: "/api/v1/transaction/create-transaction"}, http.StatusUnauthorized},
		{"read without an app origin on the launcher", appToken(readApp, ""), appCall{method: http.MethodPost, path: middleware.AppLauncherPath}, http.StatusUnauthorized},
		{"write app GET on the launcher", write, appCall{method: http.MethodGet, path: middleware.AppLauncherPath}, http.StatusUnauthorized},
		{"mcp app on the launcher", clientToken(model.TokenScopeMCP, notesOrigin), appCall{method: http.MethodPost, path: middleware.AppLauncherPath}, http.StatusUnauthorized},
	}
	for _, path := range []string{middleware.AppNotifySendPath, middleware.AppNotifyClearPath} {
		read := appToken(readApp, notesOrigin)
		cases = append(cases, []struct {
			name  string
			authn scopedAuthn
			call  appCall
			want  int
		}{
			{"read app POST " + path, read, appCall{method: http.MethodPost, path: path}, http.StatusOK},
			{"write app POST " + path, write, appCall{method: http.MethodPost, path: path}, http.StatusOK},
			{"read app GET " + path, read, appCall{method: http.MethodGet, path: path}, http.StatusUnauthorized},
			{"mcp app POST " + path, clientToken(model.TokenScopeMCP, notesOrigin), appCall{method: http.MethodPost, path: path}, http.StatusUnauthorized},
			{"read without an app origin POST " + path, appToken(readApp, ""), appCall{method: http.MethodPost, path: path}, http.StatusUnauthorized},
			{"write app with a foreign origin POST " + path, write, appCall{method: http.MethodPost, path: path, origin: "https://evil.example.test"}, http.StatusUnauthorized},
			{"read app with a foreign origin POST " + path, read, appCall{method: http.MethodPost, path: path, origin: "https://evil.example.test"}, http.StatusUnauthorized},
		}...)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, _ := serveApp(t, tc.authn, tc.call)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

// An app token reaches what its approval grants and the app-only routes;
// nothing else reaches the app-only routes, a redirect read token of the same
// embeddable client included.
func TestAuth_AppPermissionAdmission(t *testing.T) {
	const (
		getBudget   = "/api/v1/budget/get-budget"
		connections = "/api/v1/connection/get-connection-list"
		createTx    = "/api/v1/transaction/create-transaction"
		csvImport   = "/api/v1/transaction/import-transaction-list"
		userData    = "/api/v1/user/get-user-data"
	)
	get := func(p string) appCall { return appCall{method: http.MethodGet, path: p} }
	post := func(p string) appCall { return appCall{method: http.MethodPost, path: p} }
	read := appToken(readApp, notesOrigin)
	readWrite := appToken("read write", notesOrigin)
	importRead := appToken("import read", notesOrigin)
	users := appToken("users", notesOrigin)
	type tcase struct {
		name  string
		authn scopedAuthn
		call  appCall
		want  int
	}
	cases := []tcase{
		{"read on get-budget", read, get(getBudget), http.StatusOK},
		{"read on get-connection-list", read, get(connections), http.StatusOK},
		{"read on create-transaction", read, post(createTx), http.StatusUnauthorized},
		{"read on the CSV import", read, post(csvImport), http.StatusUnauthorized},
		{"read write on create-transaction", readWrite, post(createTx), http.StatusOK},
		{"read write on the CSV import", readWrite, post(csvImport), http.StatusUnauthorized},
		{"import read on the CSV import", importRead, post(csvImport), http.StatusOK},
		{"import read on create-transaction", importRead, post(createTx), http.StatusUnauthorized},
		{"users on get-connection-list", users, get(connections), http.StatusOK},
		{"users on get-user-data", users, get(userData), http.StatusOK},
		{"users on get-budget", users, get(getBudget), http.StatusUnauthorized},
		{"users on create-transaction", users, post(createTx), http.StatusUnauthorized},
		{"users on the CSV import", users, post(csvImport), http.StatusUnauthorized},
		{"notifications alone on get-connection-list", appToken("notifications", notesOrigin), get(connections), http.StatusUnauthorized},
		{"an empty set on get-budget", appToken("", notesOrigin), get(getBudget), http.StatusUnauthorized},
	}
	// A token row left with the retired scope write, permissions or not,
	// reaches nothing.
	legacy := clientToken("write", notesOrigin)
	legacy.perms = allApp
	for _, c := range []appCall{get(getBudget), post(createTx), post(middleware.AppLauncherPath)} {
		cases = append(cases, tcase{"a legacy write token on " + c.path, legacy, c, http.StatusUnauthorized})
	}
	appOnly := []string{middleware.AppLauncherPath, middleware.AppNotifySendPath, middleware.AppNotifyClearPath}
	session := scopedAuthn{scope: model.TokenScopeFull, tokenKind: model.TokenKindSession}
	fullPAT := scopedAuthn{scope: model.TokenScopeFull, tokenKind: model.TokenKindPersonal, tokenName: "Script"}
	for _, path := range appOnly {
		for name, a := range map[string]scopedAuthn{"read": read, "read write": readWrite, "import read": importRead,
			"an empty set": appToken("", notesOrigin), "every permission": appToken(allApp, notesOrigin)} {
			cases = append(cases, tcase{name + " on " + path, a, post(path), http.StatusOK})
		}
		for name, a := range map[string]scopedAuthn{
			"a session":                             session,
			"a full personal token":                 fullPAT,
			"an mcp token":                          clientToken(model.TokenScopeMCP, notesOrigin),
			"a redirect read token of the same app": clientToken(model.TokenScopeRead, notesOrigin),
		} {
			cases = append(cases, tcase{name + " on " + path, a, post(path), http.StatusUnauthorized})
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, _ := serveApp(t, tc.authn, tc.call)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestAuth_AppTokenOriginCheck(t *testing.T) {
	write := appToken(allApp, notesOrigin)
	cases := []struct {
		name   string
		authn  scopedAuthn
		method string
		path   string
		origin string
		want   int
	}{
		{"foreign origin", write, http.MethodPost, "/api/v1/transaction/create-transaction", "https://evil.example.test", http.StatusUnauthorized},
		{"the app's origin", write, http.MethodPost, "/api/v1/transaction/create-transaction", notesOrigin, http.StatusOK},
		{"no origin", write, http.MethodPost, "/api/v1/transaction/create-transaction", "", http.StatusOK},
		{"null origin", write, http.MethodPost, "/api/v1/transaction/create-transaction", "null", http.StatusUnauthorized},
		{"foreign origin on the launcher", write, http.MethodPost, middleware.AppLauncherPath, "https://evil.example.test", http.StatusUnauthorized},
		{"read app, foreign origin", appToken(readApp, notesOrigin), http.MethodGet, "/api/v1/tag/get-tag-list", "https://evil.example.test", http.StatusUnauthorized},
		{"grant-less read token, any origin", scopedAuthn{scope: model.TokenScopeRead}, http.MethodGet, "/api/v1/tag/get-tag-list", "https://anything.test", http.StatusOK},
		{"session, any origin", scopedAuthn{scope: model.TokenScopeFull}, http.MethodPost, "/api/v1/transaction/create-transaction", "https://anything.test", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, _ := serveApp(t, tc.authn, appCall{method: tc.method, path: tc.path, origin: tc.origin})
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func TestAuth_MCPTokenOriginCheck(t *testing.T) {
	opts := middleware.AuthOptions{AllowMCPScope: true}
	app := clientToken(model.TokenScopeMCP, notesOrigin)
	cases := []struct {
		name   string
		authn  scopedAuthn
		origin string
		want   int
	}{
		{"app mcp token, foreign origin", app, "https://evil.example.test", http.StatusUnauthorized},
		{"app mcp token, no origin", app, "", http.StatusOK},
		{"app mcp token, its origin", app, notesOrigin, http.StatusOK},
		{"plain mcp token, any origin", clientToken(model.TokenScopeMCP, ""), "https://evil.example.test", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, _ := serveApp(t, tc.authn, appCall{method: http.MethodPost, path: "/mcp", origin: tc.origin, opts: opts})
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}
}

func logAttr(ctx context.Context, key string) (string, bool) {
	for _, a := range reqctx.LogAttrs(ctx) {
		if a.Key == key {
			return a.Value.String(), true
		}
	}
	return "", false
}

func requireOAuthAttrs(t *testing.T, ctx context.Context, a scopedAuthn) {
	t.Helper()
	for key, want := range map[string]string{"user_id": a.userID.String(), "client_id": a.clientID.String(), "grant_id": a.grantID.String()} {
		if got, ok := logAttr(ctx, key); !ok || got != want {
			t.Fatalf("log attr %s = %q (%v), want %q", key, got, ok, want)
		}
	}
	n := 0
	for _, attr := range reqctx.LogAttrs(ctx) {
		if attr.Key == "user_id" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("user_id logged %d times", n)
	}
}

func TestAuth_AppTokenContextAndLog(t *testing.T) {
	a := appToken(allApp, notesOrigin)
	a.userID = vo.NewId()
	ctx := reqctx.WithLogAttrs(context.Background())
	var got vo.Id
	var ok bool
	h := middleware.Auth(a)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok = middleware.ClientIDFromCtx(r.Context())
	}))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/transaction/create-transaction", nil).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer x")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if !ok || !got.Equal(*a.clientID) {
		t.Fatalf("ClientIDFromCtx = (%v, %v), want %v", got, ok, *a.clientID)
	}
	requireOAuthAttrs(t, ctx, a)

	sessionCtx := reqctx.WithLogAttrs(context.Background())
	ok = false
	sreq := httptest.NewRequest(http.MethodPost, "/api/v1/transaction/create-transaction", nil).WithContext(sessionCtx)
	sreq.Header.Set("Authorization", "Bearer x")
	middleware.Auth(scopedAuthn{scope: model.TokenScopeFull})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, ok = middleware.ClientIDFromCtx(r.Context())
	})).ServeHTTP(httptest.NewRecorder(), sreq)
	if ok {
		t.Fatal("a session must carry no client id")
	}
	for _, key := range []string{"client_id", "grant_id"} {
		if _, found := logAttr(sessionCtx, key); found {
			t.Fatalf("a session must not log %s", key)
		}
	}
}

func TestAuth_RefusedOAuthRequestIsAttributed(t *testing.T) {
	a := appToken(allApp, notesOrigin)
	a.userID = vo.NewId()
	ctx := reqctx.WithLogAttrs(context.Background())
	rec, _ := serveApp(t, a, appCall{method: http.MethodPost, path: "/api/v1/user/update-password", ctx: ctx})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
	requireOAuthAttrs(t, ctx, a)

	a.level = model.AccessLevelReadonly
	ctx = reqctx.WithLogAttrs(context.Background())
	rec, _ = serveApp(t, a, appCall{method: http.MethodPost, path: "/api/v1/transaction/create-transaction", ctx: ctx})
	if rec.Code != http.StatusPaymentRequired {
		t.Fatalf("status = %d", rec.Code)
	}
	requireOAuthAttrs(t, ctx, a)
}

func TestAuth_AppTokenOfReadonlyUserGets402(t *testing.T) {
	a := appToken(allApp, notesOrigin)
	a.level = model.AccessLevelReadonly
	for _, path := range []string{"/api/v1/transaction/create-transaction", "/api/v1/budget/create-comment"} {
		rec, _ := serveApp(t, a, appCall{method: http.MethodPost, path: path})
		if rec.Code != http.StatusPaymentRequired {
			t.Fatalf("%s: status = %d, want 402; body %s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestAuth_ReadonlyUsersAppTokensReachTheLauncherAndNotifications(t *testing.T) {
	for _, path := range []string{middleware.AppLauncherPath, middleware.AppNotifySendPath, middleware.AppNotifyClearPath} {
		for _, scope := range []model.PermissionSet{readApp, allApp} {
			a := appToken(scope, notesOrigin)
			a.level = model.AccessLevelReadonly
			rec, _ := serveApp(t, a, appCall{method: http.MethodPost, path: path})
			if rec.Code != http.StatusOK {
				t.Errorf("%s %s: status = %d; body %s", path, scope, rec.Code, rec.Body.String())
			}
		}
	}
}

type idemScopedAuthn struct {
	scopedAuthn
	store middleware.IdempotencyStore
}

func (a idemScopedAuthn) IdempotencyStore() middleware.IdempotencyStore { return a.store }

func TestAuth_AppTokenHasNoIdempotencyGuard(t *testing.T) {
	store := &fakeIdemStore{}
	a := idemScopedAuthn{scopedAuthn: appToken(allApp, notesOrigin), store: store}
	calls := 0
	for range 2 {
		rec := serveIdem(t, a, http.MethodPost, "/api/v1/transaction/create-transaction", idemKey, func(w http.ResponseWriter, r *http.Request) {
			calls++
			reqctx.SetIdempotencyResource(r.Context(), "res-1")
			w.WriteHeader(http.StatusOK)
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
	}
	if calls != 2 || store.finds != 0 || store.inserts != 0 {
		t.Fatalf("calls=%d finds=%d inserts=%d", calls, store.finds, store.inserts)
	}
}

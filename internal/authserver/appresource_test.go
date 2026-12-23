package authserver

import (
	"bytes"
	"context"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	checklistsOrigin  = "https://checklists.example"
	checklistsAddress = checklistsOrigin + "/mcp"
)

func checklistsClient() *model.OAuthClient {
	hash := "hash"
	m := notesManifest("Checklists", false, false)
	m.MCP = "/mcp"
	return &model.OAuthClient{ID: vo.NewId(), SecretHash: &hash, IsGlobal: true,
		App: &model.OAuthClientApp{Origin: checklistsOrigin, Manifest: m}}
}

func TestAppResource(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(c *model.OAuthClient)
		want   string
	}{
		"official":             {func(*model.OAuthClient) {}, checklistsAddress},
		"http on loopback":     {func(c *model.OAuthClient) { c.App.Origin = "http://localhost:9100" }, "http://localhost:9100/mcp"},
		"http on a local host": {func(c *model.OAuthClient) { c.App.Origin = "http://192.168.1.20" }, ""},
		"public":               {func(c *model.OAuthClient) { c.SecretHash = nil }, checklistsAddress},
		"installed by a user":  {func(c *model.OAuthClient) { c.SecretHash, c.IsGlobal = nil, false }, checklistsAddress},
		"installed by a user, http on a local host": {func(c *model.OAuthClient) {
			c.SecretHash, c.IsGlobal, c.App.Origin = nil, false, "http://192.168.1.20"
		}, ""},
		"no mcp":         {func(c *model.OAuthClient) { c.App.Manifest.MCP = "" }, ""},
		"not embeddable": {func(c *model.OAuthClient) { c.App = nil }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _, _ := newTestServiceDB(t)
			// An http app on the local network has no address even then.
			s.SetAppsAllowHTTP(true)
			s.SetUserInstall(true)
			c := checklistsClient()
			tc.change(c)
			if got := appAddress(c); got != tc.want {
				t.Errorf("appAddress = %q, want %q", got, tc.want)
			}
			if got := s.appResource(c); got != tc.want {
				t.Errorf("appResource = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAppResource_Unavailable(t *testing.T) {
	for name, change := range map[string]func(s *Service, c *model.OAuthClient){
		"apps off":            func(s *Service, _ *model.OAuthClient) { s.SetAppsEnabled(false) },
		"another server's":    func(_ *Service, c *model.OAuthClient) { c.App.Manifest.Issuers = []string{otherServer} },
		"OAuth server is off": func(s *Service, _ *model.OAuthClient) { s.issuer, s.issuerKey = "", "" },
		"user installs off": func(s *Service, c *model.OAuthClient) {
			s.SetUserInstall(false)
			c.SecretHash, c.IsGlobal = nil, false
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _, _ := newTestServiceDB(t)
			c := checklistsClient()
			change(s, c)
			if got := appAddress(c); got != checklistsAddress {
				t.Errorf("appAddress = %q, want %q", got, checklistsAddress)
			}
			if got := s.appResource(c); got != "" {
				t.Errorf("appResource = %q, want none", got)
			}
		})
	}
}

func TestListUserApps_MCPURL(t *testing.T) {
	a := newAppsFixture(t)
	m := notesManifest("Notes", false, false)
	m.MCP = "/mcp"
	a.f.serve(notesOrigin, m, nil)
	official, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	a.f.serve(calendarOrigin, m, nil)
	byAddress := a.installCalendar(t, a.user)

	if v := a.viewOf(t, a.user, official.ID); v == nil || v.MCPURL != notesOrigin+"/mcp" {
		t.Errorf("official app: %+v", v)
	}
	if v := a.viewOf(t, a.user, byAddress); v == nil || v.MCPURL != calendarOrigin+"/mcp" {
		t.Errorf("app installed by address: %+v", v)
	}
}

// mcpFixture is the official Checklists app with an MCP server, approved and
// opened by the user, and an assistant the user may approve for it.
type mcpFixture struct {
	appsFixture
	app       vo.Id
	assistant string
}

func newMCPFixture(t *testing.T) mcpFixture {
	t.Helper()
	a := newAppsFixture(t)
	f := mcpFixture{appsFixture: a, app: registerChecklists(t, a), assistant: register(t, a.s, "Claude", claudeCallback).ClientID}
	f.approveChecklists(t, a.user)
	f.open(t, a.user, checklistsOrigin)
	return f
}

func registerChecklists(t *testing.T, a appsFixture) vo.Id {
	t.Helper()
	m := checklistsClient().App.Manifest
	m.DataDeletion = deletePath
	a.f.serve(checklistsOrigin, m, nil)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, "Checklists", checklistsOrigin, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func (f mcpFixture) dropSecret(t *testing.T) {
	t.Helper()
	f.db.Exec(t, f.db.Rebind(`UPDATE oauth_clients SET secret_hash = NULL WHERE id = ?`), f.app.String())
}

// newOwnMCPFixture is newMCPFixture with Checklists installed by the user from
// its address: no official app is there.
func newOwnMCPFixture(t *testing.T) mcpFixture {
	t.Helper()
	a := newAppsFixture(t)
	a.serveOwn("Checklists")
	return mcpFixture{appsFixture: a}.installOwn(t, a.user)
}

func (a appsFixture) serveOwn(name string) {
	m := checklistsClient().App.Manifest
	m.Name = name
	a.f.serve(checklistsOrigin, m, nil)
}

// installOwn is user's own copy of the app at the address, opened once, with an
// assistant of theirs.
func (f mcpFixture) installOwn(t *testing.T, user vo.Id) mcpFixture {
	t.Helper()
	v, err := f.s.InstallApp(ctx, user, session, model.InstallAppRequest{URL: checklistsOrigin, Permissions: []string{"read"}})
	if err != nil {
		t.Fatal(err)
	}
	f.user, f.app, f.assistant = user, vo.MustParseId(v.ID), register(t, f.s, "Claude", claudeCallback).ClientID
	f.open(t, user, checklistsOrigin)
	return f
}

func (f mcpFixture) approveChecklists(t *testing.T, user vo.Id) {
	t.Helper()
	if _, err := approveApp(t, f.s, user, session, model.ApproveAppRequest{ID: f.app.String(), Origin: checklistsOrigin, Permissions: []string{"read"}}); err != nil {
		t.Fatal(err)
	}
}

func (f mcpFixture) open(t *testing.T, user vo.Id, origin string) {
	t.Helper()
	if err := f.s.repo.SetConnectedOrigin(ctx, user, f.app, origin); err != nil {
		t.Fatal(err)
	}
}

func (f mcpFixture) approval(t *testing.T) string {
	t.Helper()
	in, err := f.s.repo.GetInstall(ctx, f.user, f.app)
	if err != nil {
		t.Fatal(err)
	}
	return in.ApprovalID.String()
}

// request asks for the app and carries the user's current approval of it.
func (f mcpFixture) request(t *testing.T) model.AuthorizationRequest {
	t.Helper()
	req := authReq(f.assistant)
	req.Resource, req.Scope, req.AppApproval = checklistsAddress, "app_mcp", f.approval(t)
	return req
}

func (f mcpFixture) setManifest(t *testing.T, ctx context.Context, change func(m *model.AppManifest)) {
	t.Helper()
	c, err := f.s.repo.GetClient(ctx, f.app)
	if err != nil {
		t.Fatal(err)
	}
	change(&c.App.Manifest)
	if _, err := f.s.repo.SetClientApp(ctx, f.app, *c.App, nil, true); err != nil {
		t.Fatal(err)
	}
}

func TestResolveTarget(t *testing.T) {
	excluded := func(t *testing.T, f mcpFixture) {
		f.setManifest(t, ctx, func(m *model.AppManifest) { m.Issuers = []string{otherServer} })
	}
	twin := func(t *testing.T, f mcpFixture) { registerChecklists(t, f.appsFixture) }
	const other = "https://other.example"
	for name, tc := range map[string]struct {
		resource, scope string
		setup           func(t *testing.T, f mcpFixture)
		embeddable      bool // the client is an app itself
		want            model.TokenScope
		wantErr         string
	}{
		"nothing":                      {want: model.TokenScopeMCP},
		"own address":                  {resource: testURL + "/mcp", scope: "mcp", want: model.TokenScopeMCP},
		"own address, trailing slash":  {resource: testURL + "/mcp/", scope: "read", want: model.TokenScopeRead},
		"own address, app permission":  {scope: "write", wantErr: "invalid_scope"},
		"no resource, app_mcp":         {scope: "app_mcp", wantErr: "invalid_target"},
		"no resource, app_mcp and mcp": {scope: "mcp app_mcp", wantErr: "invalid_target"},
		"own address, app_mcp":         {resource: testURL + "/mcp", scope: "app_mcp", wantErr: "invalid_target"},
		"app, no scope":                {resource: checklistsAddress, want: model.TokenScopeAppMCP},
		"app, blank scope":             {resource: checklistsAddress, scope: " ", want: model.TokenScopeAppMCP},
		"app, app_mcp":                 {resource: checklistsAddress, scope: "app_mcp", want: model.TokenScopeAppMCP},
		"app, app_mcp and another":     {resource: checklistsAddress, scope: "app_mcp offline_access", want: model.TokenScopeAppMCP},
		"app, app_mcp and write":       {resource: checklistsAddress, scope: "write app_mcp", want: model.TokenScopeAppMCP},
		"app, read":                    {resource: checklistsAddress, scope: "read", wantErr: "invalid_scope"},
		"app, mcp":                     {resource: checklistsAddress, scope: "mcp", wantErr: "invalid_scope"},
		"app with a trailing slash":    {resource: checklistsAddress + "/", wantErr: "invalid_target"},
		"app in another case":          {resource: "https://Checklists.example/mcp", wantErr: "invalid_target"},
		"app with its default port":    {resource: "https://checklists.example:443/mcp", wantErr: "invalid_target"},
		"app's origin alone":           {resource: checklistsOrigin, wantErr: "invalid_target"},
		"unknown":                      {resource: other + "/mcp", wantErr: "invalid_target"},
		"unknown, app_mcp":             {resource: other + "/mcp", scope: "app_mcp", wantErr: "invalid_target"},
		"two joined by a space":        {resource: "a b", wantErr: "invalid_target"},
		"two app addresses":            {resource: checklistsAddress + " " + checklistsAddress, wantErr: "invalid_target"},
		"a NUL in the host":            {resource: "https://check\x00lists.example/mcp", wantErr: "invalid_target"},
		"embeddable client":            {resource: checklistsAddress, scope: "app_mcp", embeddable: true, wantErr: "invalid_target"},
		"inert app":                    {resource: checklistsAddress, setup: func(_ *testing.T, f mcpFixture) { f.s.SetAppsEnabled(false) }, want: model.TokenScopeAppMCP},
		"excluded app":                 {resource: checklistsAddress, setup: excluded, want: model.TokenScopeAppMCP},
		"two apps at the address":      {resource: checklistsAddress, setup: twin, wantErr: "invalid_target"},
		"two apps, one public": {resource: checklistsAddress, wantErr: "invalid_target", setup: func(t *testing.T, f mcpFixture) {
			twin(t, f)
			f.dropSecret(t)
		}},
		"official app without a secret": {resource: checklistsAddress, setup: func(t *testing.T, f mcpFixture) { f.dropSecret(t) }, want: model.TokenScopeAppMCP},
		"two apps, one excluded": {resource: checklistsAddress, wantErr: "invalid_target", setup: func(t *testing.T, f mcpFixture) {
			twin(t, f)
			excluded(t, f)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMCPFixture(t)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			client := &model.OAuthClient{ID: vo.NewId()}
			if tc.embeddable {
				client = checklistsClient()
			}
			got, re, err := f.s.resolveTarget(ctx, f.user, client, tc.resource, tc.scope)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantErr != "" {
				if re == nil || re.code != tc.wantErr {
					t.Fatalf("refusal = %+v, want %s", re, tc.wantErr)
				}
				return
			}
			if re != nil || got.scope != tc.want {
				t.Fatalf("target = %+v %+v, want scope %s", got, re, tc.want)
			}
			if tc.want == model.TokenScopeAppMCP {
				if got.resource != checklistsAddress || got.app == nil || !got.app.ID.Equal(f.app) {
					t.Fatalf("target = %+v, want the app %s", got, f.app)
				}
			} else if got.resource != "" || got.app != nil {
				t.Fatalf("target = %+v, want Econumo itself", got)
			}
		})
	}
}

// addUnreadableTwin registers a second official app at the same origin, whose
// stored record cannot be read.
func (f mcpFixture) addUnreadableTwin(t *testing.T) {
	t.Helper()
	twin := registerChecklists(t, f.appsFixture)
	f.db.Exec(t, f.db.Rebind(`UPDATE oauth_apps SET manifest = '{not json' WHERE client_id = ?`), twin.String())
}

// Whether the address names one app cannot be told then: nothing is issued, and
// the operator gets a warning.
func TestUnreadableApp_SignInAndTokensRefused(t *testing.T) {
	f := newMCPFixture(t)
	code := f.code(t, f.assistant, checklistsAddress)
	tr, _ := f.connectTo(t, f.assistant, checklistsAddress)
	req := f.request(t)
	f.addUnreadableTwin(t)
	var log bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	warned := func(call string) {
		t.Helper()
		if !strings.Contains(log.String(), "level=WARN") {
			t.Fatalf("%s: no warning: %q", call, log.String())
		}
		log.Reset()
	}

	res, err := f.s.DescribeAuthorization(ctx, f.user, req)
	if err != nil || !strings.Contains(res.ErrorRedirectURL, "error=invalid_target") {
		t.Fatalf("describe = %+v %v", res, err)
	}
	warned("describe")
	_, err = f.exchange(f.assistant, code, checklistsAddress)
	wantOAuth(t, err, "invalid_grant")
	warned("exchange")
	_, err = f.refresh(f.assistant, tr.RefreshToken, checklistsAddress)
	wantOAuth(t, err, "invalid_grant")
	warned("refresh")
}

func TestAppReady(t *testing.T) {
	uninstall := func(t *testing.T, f mcpFixture) { f.uninstall(t, f.app) }
	for name, tc := range map[string]struct {
		change func(t *testing.T, f mcpFixture)
		want   bool
	}{
		"approved and opened": {func(*testing.T, mcpFixture) {}, true},
		"apps off":            {func(_ *testing.T, f mcpFixture) { f.s.SetAppsEnabled(false) }, false},
		"another server's": {func(t *testing.T, f mcpFixture) {
			f.setManifest(t, ctx, func(m *model.AppManifest) { m.Issuers = []string{otherServer} })
		}, false},
		"never installed": {func(t *testing.T, f mcpFixture) {
			f.db.Exec(t, `DELETE FROM oauth_app_installs`)
		}, false},
		"uninstalled": {uninstall, false},
		"consent required": {func(t *testing.T, f mcpFixture) {
			if _, err := f.s.repo.RequireUserConsent(ctx, f.user, f.s.clock.Now()); err != nil {
				t.Fatal(err)
			}
		}, false},
		"asks for more than approved": {func(t *testing.T, f mcpFixture) {
			f.setManifest(t, ctx, func(m *model.AppManifest) { m.Permissions = []string{"read", "write"} })
		}, false},
		"never opened":             {func(t *testing.T, f mcpFixture) { f.open(t, f.user, "") }, false},
		"opened at another origin": {func(t *testing.T, f mcpFixture) { f.open(t, f.user, notesOrigin) }, false},
		"data deletion open": {func(t *testing.T, f mcpFixture) {
			uninstall(t, f)
			f.approveAgain(t)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMCPFixture(t)
			tc.change(t, f)
			req := authReq(f.assistant)
			req.Resource = checklistsAddress
			target, re, err := f.s.resolveTarget(ctx, f.user, &model.OAuthClient{}, req.Resource, "")
			if err != nil || re != nil {
				t.Fatalf("the app must still resolve: %+v %v", re, err)
			}
			in, ok, err := f.s.appReady(ctx, f.user, target.app)
			if err != nil || ok != tc.want {
				t.Fatalf("ready = %v %v, want %v", ok, err, tc.want)
			}
			if tc.want && in.ApprovalID.String() != f.approval(t) {
				t.Fatalf("install = %+v", in)
			}
			res, err := f.s.DescribeAuthorization(ctx, f.user, req)
			if err != nil || res.AppReady != tc.want || res.ErrorRedirectURL != "" || res.AppName != "Checklists" || res.AppID != f.app.String() {
				t.Fatalf("describe = %+v %v", res, err)
			}
		})
	}
}

func (f mcpFixture) approveAgain(t *testing.T) {
	t.Helper()
	if _, err := f.s.InstallApp(ctx, f.user, session, model.InstallAppRequest{ID: f.app.String()}); err != nil {
		t.Fatal(err)
	}
	f.approveChecklists(t, f.user)
}

func TestDescribeForApp(t *testing.T) {
	f := newMCPFixture(t)
	res, err := f.s.DescribeAuthorization(ctx, f.user, f.request(t))
	if err != nil {
		t.Fatal(err)
	}
	if res.ClientName != "Claude" || res.Scope != "app_mcp" || res.AppHost != "" || res.AppName != "Checklists" || res.AppID != f.app.String() ||
		res.AppApproval != f.approval(t) || !res.AppReady || !slices.Equal(res.AppPermissions, []string{"read"}) {
		t.Fatalf("%+v", res)
	}

	f.open(t, f.user, "")
	res, err = f.s.DescribeAuthorization(ctx, f.user, f.request(t))
	if err != nil || res.AppReady || res.AppApproval != "" || res.AppPermissions == nil || len(res.AppPermissions) != 0 {
		t.Fatalf("not ready: %+v %v", res, err)
	}

	own, err := f.s.DescribeAuthorization(ctx, f.user, authReq(f.assistant))
	if err != nil || own.Scope != "mcp" || own.AppName != "" || own.AppID != "" || own.AppHost != "" || own.AppApproval != "" || !own.AppReady ||
		own.AppPermissions == nil || len(own.AppPermissions) != 0 {
		t.Fatalf("Econumo's own: %+v %v", own, err)
	}
}

func TestApproveForApp(t *testing.T) {
	for name, fullAccess := range map[string]bool{"full access": true, "read-only": false} {
		t.Run(name, func(t *testing.T) {
			f := newMCPFixture(t)
			f.creds.gen = 7
			res, err := f.s.ApproveAuthorization(ctx, f.user, session, fullAccess, f.request(t))
			if err != nil {
				t.Fatal(err)
			}
			code, err := f.s.repo.GetCode(ctx, hashSecret(mustCode(t, res.RedirectURL)))
			if err != nil {
				t.Fatal(err)
			}
			if code.Scope != model.TokenScopeAppMCP || code.Resource != checklistsAddress || code.ClientID.String() != f.assistant ||
				code.ResourceClientID == nil || !code.ResourceClientID.Equal(f.app) ||
				code.ResourceApprovalID == nil || code.ResourceApprovalID.String() != f.approval(t) ||
				code.ApprovalID != nil || code.CredentialsGeneration != 7 {
				t.Fatalf("code = %+v", code)
			}
			if o := owner(t, f.s, f.assistant); o == nil || !o.Equal(f.user) {
				t.Fatalf("the approver must own the assistant: %v", o)
			}
		})
	}
}

// Everything the user was shown is checked again under the locks: a change
// made just before they are taken refuses the approval.
func TestApproveForApp_Refused(t *testing.T) {
	manifest := func(change func(m *model.AppManifest)) func(t *testing.T, ctx context.Context, f mcpFixture) {
		return func(t *testing.T, ctx context.Context, f mcpFixture) { f.setManifest(t, ctx, change) }
	}
	deleteClient := func(id func(f mcpFixture) vo.Id) func(t *testing.T, ctx context.Context, f mcpFixture) {
		return func(t *testing.T, ctx context.Context, f mcpFixture) {
			if _, err := f.s.repo.DeleteClient(ctx, id(f)); err != nil {
				t.Error(err)
			}
		}
	}
	for name, tc := range map[string]struct {
		request func(req *model.AuthorizationRequest)
		before  func(t *testing.T, f mcpFixture)                      // after the consent page was shown
		during  func(t *testing.T, ctx context.Context, f mcpFixture) // inside the approval's transaction
		want    string
	}{
		"no approval sent":      {request: func(r *model.AuthorizationRequest) { r.AppApproval = "" }},
		"another approval sent": {request: func(r *model.AuthorizationRequest) { r.AppApproval = vo.NewId().String() }},
		"approved again since": {before: func(t *testing.T, f mcpFixture) {
			f.setManifest(t, ctx, func(m *model.AppManifest) { m.DataDeletion = "" })
			f.uninstall(t, f.app)
			f.approveAgain(t)
		}},
		"uninstalled since": {before: func(t *testing.T, f mcpFixture) { f.uninstall(t, f.app) }},
		"uninstalled meanwhile": {during: func(t *testing.T, ctx context.Context, f mcpFixture) {
			if err := f.s.repo.SetInstallUninstalled(ctx, f.user, f.app, f.s.clock.Now()); err != nil {
				t.Error(err)
			}
		}},
		"address changed meanwhile": {during: manifest(func(m *model.AppManifest) { m.MCP = "/other" })},
		"excluded meanwhile":        {during: manifest(func(m *model.AppManifest) { m.Issuers = []string{otherServer} })},
		"app deleted meanwhile":     {during: deleteClient(func(f mcpFixture) vo.Id { return f.app })},
		"assistant deleted meanwhile": {during: deleteClient(func(f mcpFixture) vo.Id { return vo.MustParseId(f.assistant) }),
			want: errs.CodeAuthServerClientNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			f := newMCPFixture(t)
			req := f.request(t)
			if tc.request != nil {
				tc.request(&req)
			}
			if tc.before != nil {
				tc.before(t, f)
			}
			if tc.during != nil {
				f.creds.onLock = func(ctx context.Context) { tc.during(t, ctx, f) }
			}
			want := tc.want
			if want == "" {
				want = errs.CodeAuthServerAppMCPNotReady
			}
			res, err := f.s.ApproveAuthorization(ctx, f.user, session, true, req)
			if !hasCode(err, want) || res.RedirectURL != "" {
				t.Fatalf("want %s and no redirect, got %+v %v", want, res, err)
			}
			if n := codeCount(t, f.db, f.user); n != 0 {
				t.Fatalf("%d codes stored", n)
			}
			c, err := f.s.repo.GetClient(ctx, vo.MustParseId(f.assistant))
			if err != nil || c.OwnerUserID != nil || c.LastUsedAt != nil {
				t.Fatalf("a refused approval must write nothing: %+v %v", c, err)
			}
		})
	}
}

// Uninstalling an app installed by address deletes its client, so the request
// names no app any more: a read-only user must hear that too.
func TestApproveForApp_OwnAppUninstalledSince(t *testing.T) {
	for name, fullAccess := range map[string]bool{"full access": true, "read-only": false} {
		t.Run(name, func(t *testing.T) {
			f := newOwnMCPFixture(t)
			req := f.request(t)
			f.uninstall(t, f.app)
			res, err := f.s.ApproveAuthorization(ctx, f.user, session, fullAccess, req)
			if err != nil || !strings.Contains(res.RedirectURL, "error=invalid_target") {
				t.Fatalf("want the unknown resource refusal, got %+v %v", res, err)
			}
			if n := codeCount(t, f.db, f.user); n != 0 {
				t.Fatalf("%d codes stored", n)
			}
		})
	}
}

// lockSpyRepo records the client locks in the order they are taken.
type lockSpyRepo struct {
	Repository
	locks *[]string
}

func (r lockSpyRepo) LockClient(ctx context.Context, id vo.Id) error {
	*r.locks = append(*r.locks, "exclusive "+id.String())
	return r.Repository.LockClient(ctx, id)
}

func (r lockSpyRepo) ShareLockClient(ctx context.Context, id vo.Id) error {
	*r.locks = append(*r.locks, "share "+id.String())
	return r.Repository.ShareLockClient(ctx, id)
}

func TestLockClients(t *testing.T) {
	s, _, clock, _ := newTestServiceDB(t)
	ids := []vo.Id{insertGlobalClient(t, s, clock.Now()), insertGlobalClient(t, s, clock.Now()), insertGlobalClient(t, s, clock.Now())}
	slices.SortFunc(ids, func(a, b vo.Id) int { return strings.Compare(a.String(), b.String()) })
	first, second, third := ids[0], ids[1], ids[2]
	var locks []string
	s.repo = lockSpyRepo{Repository: s.repo, locks: &locks}
	if err := s.lockClients(ctx, []vo.Id{second}, []vo.Id{third, second, first, third}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"share " + first.String(), "exclusive " + second.String(), "share " + third.String()}; !slices.Equal(locks, want) {
		t.Fatalf("locks = %v, want %v", locks, want)
	}
	if err := s.lockClients(ctx, nil, []vo.Id{vo.NewId()}); !isNotFound(err) {
		t.Fatalf("an unknown client: %v", err)
	}
}

func TestApprove_ClientLocks(t *testing.T) {
	f := newMCPFixture(t)
	var locks []string
	f.s.repo = lockSpyRepo{Repository: f.s.repo, locks: &locks}
	if _, err := f.s.ApproveAuthorization(ctx, f.user, session, true, f.request(t)); err != nil {
		t.Fatal(err)
	}
	want := []string{"exclusive " + f.assistant, "share " + f.app.String()}
	slices.SortFunc(want, func(a, b string) int { return strings.Compare(a[strings.Index(a, " "):], b[strings.Index(b, " "):]) })
	if !slices.Equal(locks, want) {
		t.Errorf("for an app: %v, want %v", locks, want)
	}
	locks = nil
	if _, err := f.s.ApproveAuthorization(ctx, f.user, session, true, authReq(f.assistant)); err != nil || len(locks) != 0 {
		t.Errorf("Econumo's own takes no client lock: %v %v", locks, err)
	}
}

// Each user of an address nobody registered has their own client there, and
// reaches only that one.
func TestOwnApp_EachUserReachesTheirOwn(t *testing.T) {
	mine := newOwnMCPFixture(t)
	theirs := mine.installOwn(t, newUser(t, mine.db, fixture.User{}))
	if mine.app.Equal(theirs.app) {
		t.Fatal("one client for two users")
	}
	for _, f := range []mcpFixture{mine, theirs} {
		res, err := f.s.DescribeAuthorization(ctx, f.user, f.request(t))
		if err != nil || res.AppID != f.app.String() || !res.AppReady || res.AppApproval != f.approval(t) || res.AppHost != "checklists.example" {
			t.Fatalf("describe = %+v %v", res, err)
		}
		tr, g := f.connectTo(t, f.assistant, checklistsAddress)
		if !g.IsFor(f.app) || !g.UserID.Equal(f.user) || g.Resource != checklistsAddress {
			t.Fatalf("grant = %+v, want one for %s", g, f.app)
		}
		if _, err := f.refresh(f.assistant, tr.RefreshToken, checklistsAddress); err != nil {
			t.Fatal(err)
		}
	}
}

// The answer to a user without the app is the one for an unknown address, also
// when the other user's record cannot be read.
func TestOwnApp_AnotherUsersIsUnknown(t *testing.T) {
	for name, breakIt := range map[string]bool{"readable": false, "unreadable": true} {
		t.Run(name, func(t *testing.T) {
			f := newOwnMCPFixture(t)
			if breakIt {
				f.db.Exec(t, f.db.Rebind(`UPDATE oauth_apps SET manifest = '{not json' WHERE client_id = ?`), f.app.String())
			}
			stranger := newUser(t, f.db, fixture.User{})
			req := authReq(register(t, f.s, "Codex", claudeCallback).ClientID)
			answer := func(resource string) model.AuthorizationRequestResult {
				t.Helper()
				req.Resource, req.Scope = resource, "app_mcp"
				res, err := f.s.DescribeAuthorization(ctx, stranger, req)
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
			got, unknown := answer(checklistsAddress), answer("https://unknown.example/mcp")
			if !strings.Contains(got.ErrorRedirectURL, "error=invalid_target") || !reflect.DeepEqual(got, unknown) {
				t.Fatalf("answer = %+v, for an unknown address %+v", got, unknown)
			}
			req.Resource = checklistsAddress
			res, err := f.s.ApproveAuthorization(ctx, stranger, session, true, req)
			if err != nil || !strings.Contains(res.RedirectURL, "error=invalid_target") || codeCount(t, f.db, stranger) != 0 {
				t.Fatalf("approve = %+v %v", res, err)
			}
		})
	}
}

// An official app registered at the address takes it over: connections to the
// user's own copy are blocked while it is there, and stand when it leaves.
func TestOwnApp_OfficialTakesOver(t *testing.T) {
	f := newOwnMCPFixture(t)
	tr, g := f.connectTo(t, f.assistant, checklistsAddress)
	code := f.code(t, f.assistant, checklistsAddress)
	req := f.request(t)
	official := registerChecklists(t, f.appsFixture)

	res, err := f.s.DescribeAuthorization(ctx, f.user, req)
	if err != nil || res.AppID != official.String() || res.AppReady || res.AppHost != "" {
		t.Fatalf("describe = %+v %v, want the official app, not ready", res, err)
	}
	if _, err := f.s.ApproveAuthorization(ctx, f.user, session, true, req); !hasCode(err, errs.CodeAuthServerAppMCPNotReady) {
		t.Fatalf("approve = %v", err)
	}
	_, err = f.exchange(f.assistant, code, checklistsAddress)
	wantOAuth(t, err, "invalid_grant")
	_, err = f.refresh(f.assistant, tr.RefreshToken, checklistsAddress)
	wantOAuth(t, err, "invalid_grant")
	if g, err := f.s.repo.GetGrant(ctx, g.ID); err != nil || g.RevokedAt != nil {
		t.Fatalf("the blocked grant = %+v %v, want it kept", g, err)
	}

	if _, err := f.s.DeleteApp(ctx, official); err != nil {
		t.Fatal(err)
	}
	if _, err := f.refresh(f.assistant, tr.RefreshToken, checklistsAddress); err != nil {
		t.Fatalf("refresh once the official app left: %v", err)
	}
}

// An official app at the origin with another path leaves the user's own its address.
func TestOwnApp_OfficialAtAnotherPath(t *testing.T) {
	f := newOwnMCPFixture(t)
	official := registerChecklists(t, f.appsFixture)
	mcpFixture{appsFixture: f.appsFixture, app: official}.setManifest(t, ctx, func(m *model.AppManifest) { m.MCP = "/other" })
	if c, err := f.s.appAt(ctx, f.user, checklistsAddress); err != nil || c == nil || !c.ID.Equal(f.app) {
		t.Fatalf("app = %+v %v, want the user's own", c, err)
	}
}

func TestOwnApp_UserInstallOffBlocks(t *testing.T) {
	f := newOwnMCPFixture(t)
	tr, _ := f.connectTo(t, f.assistant, checklistsAddress)
	req := f.request(t)
	f.s.SetUserInstall(false)
	if res, err := f.s.DescribeAuthorization(ctx, f.user, req); err != nil || res.AppReady || res.AppHost != "checklists.example" {
		t.Fatalf("describe = %+v %v, want not ready", res, err)
	}
	_, err := f.refresh(f.assistant, tr.RefreshToken, checklistsAddress)
	wantOAuth(t, err, "invalid_grant")
	f.s.SetUserInstall(true)
	if _, err := f.refresh(f.assistant, tr.RefreshToken, checklistsAddress); err != nil {
		t.Fatalf("switched on again: %v", err)
	}
}

func TestOwnApp_MakeGlobalKeepsTheConnection(t *testing.T) {
	f := newOwnMCPFixture(t)
	tr, _ := f.connectTo(t, f.assistant, checklistsAddress)
	approval := f.approval(t)
	if err := f.s.MakeAppGlobal(ctx, f.app); err != nil {
		t.Fatal(err)
	}
	if res, err := f.s.DescribeAuthorization(ctx, f.user, f.request(t)); err != nil || !res.AppReady || res.AppApproval != approval || res.AppHost != "" {
		t.Fatalf("describe = %+v %v", res, err)
	}
	if _, err := f.refresh(f.assistant, tr.RefreshToken, checklistsAddress); err != nil {
		t.Fatal(err)
	}
}

// ECONUMO_APPS_ALLOW_HTTP lets the app in, but a reusable token must not travel
// to it in the clear.
func TestOwnApp_LocalHTTPHasNoAddress(t *testing.T) {
	const origin = "http://192.168.1.20:8080"
	a := newAppsFixture(t)
	a.s.SetAppsAllowHTTP(true)
	a.f.serve(origin, checklistsClient().App.Manifest, nil)
	v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: origin, Permissions: []string{"read"}})
	if err != nil || v.MCPURL != "" {
		t.Fatalf("app = %+v %v, want no address", v, err)
	}
	if c, err := a.s.appAt(ctx, a.user, origin+"/mcp"); err != nil || c != nil {
		t.Fatalf("the address names %+v %v", c, err)
	}
}

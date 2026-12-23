package repo_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const appResource = "https://checklists.test/mcp"

// resourceEnv is an assistant and an official app the assistant connects to.
type resourceEnv struct {
	*appsEnv
	user, assistant, app, approval vo.Id
}

func newResourceEnv(t *testing.T) *resourceEnv {
	e := newAppsEnv(t)
	return &resourceEnv{appsEnv: e, user: vo.MustParseId(userA), assistant: e.client(nil, false), app: e.client(nil, true), approval: vo.NewId()}
}

func (e *resourceEnv) newCode(client vo.Id, scope model.TokenScope) *model.OAuthAuthorizationCode {
	return &model.OAuthAuthorizationCode{CodeHash: vo.NewId().String(), ClientID: client, UserID: e.user, RedirectURI: "https://app.test",
		CodeChallenge: "c", CredentialsGeneration: 3, Scope: scope, CreatedAt: e.now, ExpiresAt: e.now.Add(time.Minute)}
}

func (e *resourceEnv) newGrant(client vo.Id, scope model.TokenScope) *model.OAuthGrant {
	return &model.OAuthGrant{ID: vo.NewId(), UserID: e.user, ClientID: client, RefreshTokenHash: vo.NewId().String(), Scope: scope,
		CreatedAt: e.now, LastUsedAt: e.now, ExpiresAt: e.now.Add(time.Hour)}
}

func (e *resourceEnv) appMCPCode(user vo.Id) *model.OAuthAuthorizationCode {
	c := e.newCode(e.assistant, model.TokenScopeAppMCP)
	c.UserID, c.Resource, c.ResourceClientID, c.ResourceApprovalID = user, appResource, &e.app, &e.approval
	return c
}

func (e *resourceEnv) appMCPGrant(user vo.Id) *model.OAuthGrant {
	g := e.newGrant(e.assistant, model.TokenScopeAppMCP)
	g.UserID, g.Resource, g.ResourceClientID, g.ResourceApprovalID = user, appResource, &e.app, &e.approval
	return g
}

func (e *resourceEnv) insertCode(c *model.OAuthAuthorizationCode) *model.OAuthAuthorizationCode {
	e.t.Helper()
	if err := e.r.InsertCode(e.ctx, c); err != nil {
		e.t.Fatal(err)
	}
	return c
}

func (e *resourceEnv) insertGrant(g *model.OAuthGrant) *model.OAuthGrant {
	e.t.Helper()
	if err := e.r.InsertGrant(e.ctx, g); err != nil {
		e.t.Fatal(err)
	}
	return g
}

func (e *resourceEnv) live(id vo.Id) bool {
	e.t.Helper()
	g, err := e.r.GetGrant(e.ctx, id)
	if err != nil {
		e.t.Fatal(err)
	}
	return g.RevokedAt == nil
}

func (e *resourceEnv) codeStored(hash string) bool {
	e.t.Helper()
	_, err := e.r.GetCode(e.ctx, hash)
	if err != nil && !isNotFound(err) {
		e.t.Fatal(err)
	}
	return err == nil
}

func sortedIDs(ids ...vo.Id) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	slices.Sort(out)
	return out
}

func TestRepo_CodeShapesRoundTrip(t *testing.T) {
	e := newResourceEnv(t)
	own := e.newCode(e.assistant, model.TokenScopeMCP)
	own.Resource = "https://econumo.test/mcp"
	app := e.newCode(e.app, model.TokenScopeApp)
	app.ApprovalID = &e.approval
	for name, want := range map[string]*model.OAuthAuthorizationCode{"own": own, "app": app, "app_mcp": e.appMCPCode(e.user)} {
		e.insertCode(want)
		if got, err := e.r.GetCode(e.ctx, want.CodeHash); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: GetCode = %+v %v, want %+v", name, got, err, want)
		}
		if got, err := e.r.ConsumeCode(e.ctx, want.CodeHash); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: ConsumeCode = %+v %v, want %+v", name, got, err, want)
		}
	}
}

func TestRepo_GrantShapesRoundTrip(t *testing.T) {
	e := newResourceEnv(t)
	app := e.newGrant(e.app, model.TokenScopeApp)
	app.ApprovalID = &e.approval
	for name, want := range map[string]*model.OAuthGrant{"own": e.newGrant(e.assistant, model.TokenScopeMCP), "app": app, "app_mcp": e.appMCPGrant(e.user)} {
		e.insertGrant(want)
		if err := e.r.InsertSpentRefreshHash(e.ctx, want.ID, "spent-"+name, e.now); err != nil {
			t.Fatal(err)
		}
		byID, err := e.r.GetGrant(e.ctx, want.ID)
		if err != nil || !reflect.DeepEqual(byID, want) {
			t.Errorf("%s: GetGrant = %+v %v, want %+v", name, byID, err, want)
		}
		if got, err := e.r.GetGrantByRefreshHash(e.ctx, want.RefreshTokenHash); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: GetGrantByRefreshHash = %+v %v, want %+v", name, got, err, want)
		}
		if got, err := e.r.GetGrantBySpentRefreshHash(e.ctx, "spent-"+name); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: GetGrantBySpentRefreshHash = %+v %v, want %+v", name, got, err, want)
		}
		all, err := e.r.ListAllUnrevokedGrants(e.ctx)
		if err != nil || !slices.ContainsFunc(all, func(g model.OAuthGrant) bool { return reflect.DeepEqual(&g, want) }) {
			t.Errorf("%s: ListAllUnrevokedGrants = %+v %v, want %+v among them", name, all, err, want)
		}
	}
}

func TestRepo_AppMCPNeedsItsResourceClient(t *testing.T) {
	e := newResourceEnv(t)
	code := e.appMCPCode(e.user)
	code.ResourceClientID = nil
	if err := e.r.InsertCode(e.ctx, code); err == nil {
		t.Error("an app_mcp code without a resource client was stored")
	}
	grant := e.appMCPGrant(e.user)
	grant.ResourceClientID = nil
	if err := e.r.InsertGrant(e.ctx, grant); err == nil {
		t.Error("an app_mcp grant without a resource client was stored")
	}
}

func TestRepo_ListUnrevokedGrantsNamesTheResource(t *testing.T) {
	e := newResourceEnv(t)
	e.db.Exec(t, e.db.Rebind(`UPDATE oauth_clients SET name = 'Checklists' WHERE id = ?`), e.app.String())
	own, forApp := e.insertGrant(e.newGrant(e.assistant, model.TokenScopeMCP)), e.insertGrant(e.appMCPGrant(e.user))
	list, err := e.r.ListUnrevokedGrants(e.ctx, e.user)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListUnrevokedGrants = %+v %v", list, err)
	}
	for _, c := range list {
		want, name := own, ""
		if c.Grant.ID.Equal(forApp.ID) {
			want, name = forApp, "Checklists"
		}
		if !reflect.DeepEqual(&c.Grant, want) || c.ResourceName != name || c.ClientName != "app" {
			t.Errorf("listed %+v, want grant %+v with resource name %q", c, want, name)
		}
	}
}

func TestRepo_ClientGrantsIncludeThoseForTheApp(t *testing.T) {
	e := newResourceEnv(t)
	forApp := e.insertGrant(e.appMCPGrant(e.user))
	own := e.insertGrant(e.newGrant(e.assistant, model.TokenScopeMCP))
	appOwn := e.newGrant(e.app, model.TokenScopeApp)
	appOwn.ApprovalID = &e.approval
	e.insertGrant(appOwn)
	dead := e.insertGrant(e.appMCPGrant(e.user))
	if _, err := e.r.RevokeGrant(e.ctx, dead.ID, e.now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	listed := func(client vo.Id) []string {
		t.Helper()
		grants, err := e.r.ListClientGrants(e.ctx, client)
		if err != nil {
			t.Fatal(err)
		}
		var ids []vo.Id
		for _, g := range grants {
			ids = append(ids, g.ID)
		}
		return sortedIDs(ids...)
	}
	if got, want := listed(e.app), sortedIDs(forApp.ID, appOwn.ID); !slices.Equal(got, want) {
		t.Fatalf("grants of the app = %v, want %v", got, want)
	}
	if got, want := listed(e.assistant), sortedIDs(forApp.ID, own.ID); !slices.Equal(got, want) {
		t.Fatalf("grants of the assistant = %v, want %v", got, want)
	}

	ids, err := e.r.RevokeClientGrants(e.ctx, e.app, e.now)
	if err != nil || !slices.Equal(sortedIDs(ids...), sortedIDs(forApp.ID, appOwn.ID)) {
		t.Fatalf("RevokeClientGrants(app) = %v %v", ids, err)
	}
	if !e.live(own.ID) {
		t.Fatal("the assistant's grant for Econumo was revoked with the app")
	}
	if g, err := e.r.GetGrant(e.ctx, dead.ID); err != nil || !g.RevokedAt.Equal(e.now.Add(-time.Hour)) {
		t.Fatalf("a dead grant was revoked again: %+v %v", g, err)
	}
}

func TestRepo_RevokeResourceGrants(t *testing.T) {
	e := newResourceEnv(t)
	forApp := e.insertGrant(e.appMCPGrant(e.user))
	appOwn := e.newGrant(e.app, model.TokenScopeApp)
	appOwn.ApprovalID = &e.approval
	e.insertGrant(appOwn)
	own := e.insertGrant(e.newGrant(e.assistant, model.TokenScopeMCP))

	if ids, err := e.r.RevokeResourceGrants(e.ctx, e.app, e.now); err != nil || len(ids) != 1 || !ids[0].Equal(forApp.ID) {
		t.Fatalf("RevokeResourceGrants = %v %v, want only %s", ids, err, forApp.ID)
	}
	if e.live(forApp.ID) || !e.live(appOwn.ID) || !e.live(own.ID) {
		t.Fatal("only the assistant's grant for the app must be revoked")
	}
	if ids, err := e.r.RevokeResourceGrants(e.ctx, e.app, e.now); err != nil || len(ids) != 0 {
		t.Fatalf("already revoked grants must not be returned again: %v %v", ids, err)
	}
}

func TestRepo_RevokeOtherGrantsKeepsOtherResources(t *testing.T) {
	e := newResourceEnv(t)
	own, forApp := e.insertGrant(e.newGrant(e.assistant, model.TokenScopeMCP)), e.insertGrant(e.appMCPGrant(e.user))
	keepOwn, keepApp := e.insertGrant(e.newGrant(e.assistant, model.TokenScopeMCP)), e.insertGrant(e.appMCPGrant(e.user))

	if ids, err := e.r.RevokeOtherGrants(e.ctx, e.user, e.assistant, keepOwn.ID, "", e.now); err != nil || len(ids) != 1 || !ids[0].Equal(own.ID) {
		t.Fatalf("for Econumo = %v %v, want only %s", ids, err, own.ID)
	}
	if !e.live(forApp.ID) || !e.live(keepApp.ID) {
		t.Fatal("connecting Econumo again disconnected the app")
	}
	if ids, err := e.r.RevokeOtherGrants(e.ctx, e.user, e.assistant, keepApp.ID, appResource, e.now); err != nil || len(ids) != 1 || !ids[0].Equal(forApp.ID) {
		t.Fatalf("for the app = %v %v, want only %s", ids, err, forApp.ID)
	}
	if !e.live(keepOwn.ID) {
		t.Fatal("connecting the app again disconnected Econumo")
	}
}

// Each delete is judged on the assistant's code for Econumo, its codes for the
// app of two users, and the app's own code.
func TestRepo_DeleteCodesForTheApp(t *testing.T) {
	other := func(e *resourceEnv) vo.Id { return vo.MustParseId(e.f.User(fixture.User{})) }
	for _, c := range []struct {
		name string
		del  func(e *resourceEnv) (int64, error)
		left []string
	}{
		{"client codes of every user", func(e *resourceEnv) (int64, error) { return e.r.DeleteClientCodes(e.ctx, e.app, nil) }, []string{"own"}},
		{"client codes of one user", func(e *resourceEnv) (int64, error) { return e.r.DeleteClientCodes(e.ctx, e.app, &e.user) }, []string{"other user's", "own"}},
		{"resource codes of every user", func(e *resourceEnv) (int64, error) { return e.r.DeleteResourceCodes(e.ctx, e.app, nil) }, []string{"app's", "own"}},
		{"resource codes of one user", func(e *resourceEnv) (int64, error) { return e.r.DeleteResourceCodes(e.ctx, e.app, &e.user) }, []string{"app's", "other user's", "own"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newResourceEnv(t)
			appOwn := e.newCode(e.app, model.TokenScopeApp)
			appOwn.ApprovalID = &e.approval
			codes := map[string]*model.OAuthAuthorizationCode{
				"own":          e.newCode(e.assistant, model.TokenScopeMCP),
				"user's":       e.appMCPCode(e.user),
				"other user's": e.appMCPCode(other(e)),
				"app's":        appOwn,
			}
			for _, code := range codes {
				e.insertCode(code)
			}
			n, err := c.del(e)
			if err != nil || int(n) != len(codes)-len(c.left) {
				t.Fatalf("deleted %d codes, err %v, want %d", n, err, len(codes)-len(c.left))
			}
			var left []string
			for name, code := range codes {
				if e.codeStored(code.CodeHash) {
					left = append(left, name)
				}
			}
			slices.Sort(left)
			if !slices.Equal(left, c.left) {
				t.Fatalf("codes left = %v, want %v", left, c.left)
			}
		})
	}
}

func TestRepo_DeletingTheAppDeletesWhatIsForIt(t *testing.T) {
	e := newResourceEnv(t)
	grant, code := e.insertGrant(e.appMCPGrant(e.user)), e.insertCode(e.appMCPCode(e.user))
	own := e.insertGrant(e.newGrant(e.assistant, model.TokenScopeMCP))
	if n, err := e.r.DeleteClient(e.ctx, e.app); err != nil || n != 1 {
		t.Fatalf("DeleteClient = %d %v", n, err)
	}
	if _, err := e.r.GetGrant(e.ctx, grant.ID); !isNotFound(err) {
		t.Errorf("the assistant's grant for the app: want NotFound, got %v", err)
	}
	if e.codeStored(code.CodeHash) {
		t.Error("the assistant's code for the app outlived it")
	}
	if !e.live(own.ID) {
		t.Error("the assistant's grant for Econumo must stay")
	}
}

func TestRepo_FindAppsByOrigin(t *testing.T) {
	e := newResourceEnv(t)
	const origin = "https://checklists.test"
	secret := "secret-hash"
	client := func(owner *vo.Id, global bool, secretHash *string, origin string) vo.Id {
		t.Helper()
		c := &model.OAuthClient{ID: vo.NewId(), Name: "app", RedirectURIs: []string{origin}, CreatedAt: e.now, OwnerUserID: owner, IsGlobal: global, SecretHash: secretHash}
		if err := e.r.InsertClient(e.ctx, c); err != nil {
			t.Fatal(err)
		}
		app := testApp(origin, nil, e.now)
		app.Manifest.MCP = "/mcp"
		e.setApp(c.ID, app, nil)
		return c.ID
	}
	first, second := client(nil, true, &secret, origin), client(nil, true, &secret, origin)
	public, own := client(nil, true, nil, origin), client(&e.user, false, nil, origin)
	other := vo.MustParseId(fixture.New(t, e.db).User(fixture.User{}))
	foreign := client(&other, false, nil, origin)
	client(nil, true, &secret, "https://other.test")

	apps, err := e.r.FindAppsByOrigin(e.ctx, e.user, origin)
	if err != nil {
		t.Fatal(err)
	}
	var ids []vo.Id
	for _, a := range apps {
		ids = append(ids, a.ID)
		if want, err := e.r.GetClient(e.ctx, a.ID); err != nil || !reflect.DeepEqual(&a, want) {
			t.Errorf("app = %+v, want %+v (%v)", a, want, err)
		}
	}
	if !slices.Equal(sortedIDs(ids...), sortedIDs(first, second, public, own)) {
		t.Fatalf("apps at %s = %v, want the official ones and the user's own", origin, ids)
	}
	e.db.Exec(t, e.db.Rebind(`UPDATE oauth_apps SET manifest = '{not json' WHERE client_id = ?`), foreign.String())
	if _, err := e.r.FindAppsByOrigin(e.ctx, e.user, origin); err != nil {
		t.Fatalf("another user's unreadable app: %v", err)
	}
	e.db.Exec(t, e.db.Rebind(`UPDATE oauth_apps SET manifest = '{not json' WHERE client_id = ?`), own.String())
	if _, err := e.r.FindAppsByOrigin(e.ctx, e.user, origin); !errors.Is(err, model.ErrStoredClientUnreadable) {
		t.Fatalf("the user's own unreadable app: %v", err)
	}
	if apps, err := e.r.FindAppsByOrigin(e.ctx, e.user, "https://unknown.test"); err != nil || len(apps) != 0 {
		t.Fatalf("an unknown origin = %v %v", apps, err)
	}
}

package authserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

const checklistsSecret = "checklists-secret"

// introspection is an assistant connected to Checklists, with the real user
// service behind its tokens. Its clock stands past the touch interval, and the
// user's last activity (stamped once a day) lies days back, so that every
// answer that counts as a use shows.
type introspection struct {
	mcpFixture
	clock     *fixedClock
	tokens    *userrepo.AccessTokenRepo
	deletions *userrepo.DeletionRepo
	issuedAt  time.Time
	activeAt  time.Time
	token     string
	grant     *model.OAuthGrant
}

func newIntrospection(t *testing.T) *introspection {
	t.Helper()
	m := newMCPFixture(t)
	m.db.Exec(t, m.db.Rebind(`UPDATE oauth_clients SET secret_hash = ? WHERE id = ?`), hashSecret(checklistsSecret), m.app.String())
	return m.introspection(t)
}

func (m mcpFixture) introspection(t *testing.T) *introspection {
	t.Helper()
	f := &introspection{mcpFixture: m}
	f.clock = f.s.clock.(*fixedClock)
	f.issuedAt = f.clock.Now()
	code := f.code(t, f.assistant, checklistsAddress)
	f.tokens = userrepo.NewAccessTokenRepo(f.db.Engine, f.db.TX)
	f.deletions = userrepo.NewDeletionRepo(f.db.Engine, f.db.TX)
	users := appuser.NewService(userrepo.NewRepo(f.db.Engine, f.db.TX), f.db.TX, nil, nil, f.tokens,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, f.clock, nil, false, 0, false)
	users.SetDeletion(f.deletions, nil, nil, appuser.DeletionConfig{})
	f.s.creds = users
	tr, err := f.exchange(f.assistant, code, checklistsAddress)
	if err != nil {
		t.Fatal(err)
	}
	f.token = tr.AccessToken
	if f.grant, err = f.s.repo.GetGrantByRefreshHash(ctx, hashSecret(tr.RefreshToken)); err != nil {
		t.Fatal(err)
	}
	f.activeAt = f.issuedAt.Add(-48 * time.Hour)
	f.db.Exec(t, f.db.Rebind(`UPDATE users SET last_active_at = ? WHERE id = ?`), f.activeAt, f.user.String())
	f.clock.Advance(10 * time.Minute)
	return f
}

func (f *introspection) setSecret(t *testing.T, client vo.Id, secret string) {
	t.Helper()
	f.db.Exec(t, f.db.Rebind(`UPDATE oauth_clients SET secret_hash = ? WHERE id = ?`), hashSecret(secret), client.String())
}

func (f *introspection) ask(token string) (model.Introspection, error) {
	return f.s.Introspect(ctx, f.app.String(), checklistsSecret, token, "")
}

// bare asks as the server of an app without a secret does.
func (f *introspection) bare(token, resource string) (model.Introspection, error) {
	return f.s.Introspect(ctx, "", "", token, resource)
}

func (f *introspection) answer() model.Introspection {
	return model.Introspection{Active: true, Scope: "app_mcp", TokenType: "Bearer", ClientID: f.assistant, Subject: f.user.String(),
		Audience: checklistsAddress, Issuer: testURL, ExpiresAt: f.issuedAt.Add(time.Hour).Unix()}
}

func (f *introspection) wantInactive(t *testing.T, token string) {
	t.Helper()
	if got, err := f.ask(token); err != nil || got != (model.Introspection{}) {
		t.Fatalf("answer = %+v %v, want only active: false", got, err)
	}
}

// uses are the last use of the assistant's token, of its grant, and the
// user's last activity.
type uses struct{ token, grant, user time.Time }

func (f *introspection) uses(t *testing.T) uses {
	t.Helper()
	var u uses
	rows, err := f.tokens.ListByUser(ctx, f.user, model.TokenKindOAuth)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.TokenHash != appuser.HashAccessToken(f.token) {
			continue
		}
		u.token = r.LastUsedAt.UTC()
		if !r.ExpiresAt.Equal(f.issuedAt.Add(AccessTokenTTL)) {
			t.Fatalf("the token's expiry moved to %v", r.ExpiresAt)
		}
	}
	// The grant is gone with a deleted assistant.
	if g, err := f.s.repo.GetGrant(ctx, f.grant.ID); err == nil {
		u.grant = g.LastUsedAt.UTC()
		if !g.ExpiresAt.Equal(f.grant.ExpiresAt) {
			t.Fatalf("the grant's expiry moved to %v", g.ExpiresAt)
		}
	} else if !isNotFound(err) {
		t.Fatal(err)
	}
	st, err := f.deletions.GetState(ctx, f.user)
	if err != nil || st.LastActiveAt == nil {
		t.Fatalf("state = %+v %v", st, err)
	}
	u.user = st.LastActiveAt.UTC()
	return u
}

func TestIntrospect_Active(t *testing.T) {
	f := newIntrospection(t)
	want := f.answer()
	ask := func(at, used, active time.Time) {
		t.Helper()
		f.clock.t = at
		if got, err := f.ask(f.token); err != nil || got != want {
			t.Fatalf("answer = %+v %v, want %+v", got, err, want)
		}
		if got, want := f.uses(t), (uses{token: used, grant: used, user: active}); got != want {
			t.Fatalf("uses = %+v, want %+v", got, want)
		}
	}
	ask(f.issuedAt.Add(model.TouchInterval-time.Second), f.issuedAt, f.activeAt)
	first := f.issuedAt.Add(model.TouchInterval)
	ask(first, first, first)
	ask(first.Add(model.TouchInterval-time.Second), first, first)
	ask(first.Add(model.TouchInterval), first.Add(model.TouchInterval), first)
}

// Each change leaves the token and the grant live, so only the shared rules
// about the app can refuse them.
func TestIntrospect_AppNotUsable(t *testing.T) {
	for name, change := range appNotUsable() {
		if name == "app deleted" {
			continue // nobody is left to ask
		}
		t.Run(name, func(t *testing.T) {
			f := newIntrospection(t)
			if err := change(t, ctx, f.mcpFixture); err != nil {
				t.Fatal(err)
			}
			before := f.uses(t)
			f.wantInactive(t, f.token)
			if got := f.uses(t); got != before {
				t.Fatalf("an inactive answer wrote: %+v, was %+v", got, before)
			}
		})
	}
}

func TestIntrospect_Inactive(t *testing.T) {
	// issue mints a token for a stored grant of the user.
	issue := func(t *testing.T, f *introspection, grant vo.Id, scope model.TokenScope) string {
		t.Helper()
		raw, ok, err := f.s.creds.IssueOAuthAccessToken(ctx, f.user, grant, "Claude", scope, 0, AccessTokenTTL)
		if err != nil || !ok {
			t.Fatalf("issue = %v %v", ok, err)
		}
		return raw
	}
	for name, setup := range map[string]func(t *testing.T, f *introspection) string{
		"unknown token": func(*testing.T, *introspection) string { return "eco_oat_unknown" },
		"expired token": func(_ *testing.T, f *introspection) string {
			f.clock.t = f.issuedAt.Add(AccessTokenTTL)
			return f.token
		},
		"revoked connection": func(t *testing.T, f *introspection) string {
			if _, err := f.s.RevokeConnectedApp(ctx, f.user, f.grant.ID); err != nil {
				t.Fatal(err)
			}
			return f.token
		},
		"revoked grant, live token": func(t *testing.T, f *introspection) string {
			if _, err := f.s.repo.RevokeGrant(ctx, f.grant.ID, f.clock.Now()); err != nil {
				t.Fatal(err)
			}
			return f.token
		},
		"expired grant": func(t *testing.T, f *introspection) string {
			f.grant.ExpiresAt = f.clock.Now()
			f.db.Exec(t, f.db.Rebind(`UPDATE oauth_grants SET expires_at = ? WHERE id = ?`), f.grant.ExpiresAt, f.grant.ID.String())
			return f.token
		},
		"grant of another user": func(t *testing.T, f *introspection) string {
			// Who has the same approval, so that only the mismatch refuses.
			other := newUser(t, f.db, fixture.User{})
			f.db.Exec(t, f.db.Rebind(`UPDATE oauth_app_installs SET user_id = ? WHERE user_id = ?`), other.String(), f.user.String())
			f.db.Exec(t, f.db.Rebind(`UPDATE oauth_grants SET user_id = ? WHERE id = ?`), other.String(), f.grant.ID.String())
			return f.token
		},
		"scope mcp": func(t *testing.T, f *introspection) string {
			_, g := f.migratedGrant(t, f.assistant)
			return issue(t, f, g.ID, model.TokenScopeMCP)
		},
		"scope read": func(t *testing.T, f *introspection) string {
			_, g := f.migratedGrant(t, f.assistant)
			return issue(t, f, g.ID, model.TokenScopeRead)
		},
		"scope app, the app's own": func(t *testing.T, f *introspection) string {
			return issue(t, f, insertAppGrant(t, f.s, f.user, f.app), model.TokenScopeApp)
		},
		"token and grant of two scopes": func(t *testing.T, f *introspection) string {
			return issue(t, f, f.grant.ID, model.TokenScopeMCP)
		},
		"reinstalled app": func(t *testing.T, f *introspection) string {
			f.setManifest(t, ctx, func(m *model.AppManifest) { m.DataDeletion = "" })
			f.s.creds = f.creds // the page's session is the fake's
			f.uninstall(t, f.app)
			f.approveAgain(t)
			f.open(t, f.user, checklistsOrigin)
			return f.token
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newIntrospection(t)
			users := f.s.creds
			token := setup(t, f)
			f.s.creds = users
			before := f.uses(t)
			f.wantInactive(t, token)
			if got := f.uses(t); got != before {
				t.Fatalf("an inactive answer wrote: %+v, was %+v", got, before)
			}
		})
	}
}

// The app forgot the token or sent it where it is not read, which says nothing
// about the assistant's.
func TestIntrospect_NoToken(t *testing.T) {
	f := newIntrospection(t)
	users := &hookCreds{Credentials: f.s.creds}
	f.s.creds = users
	got, err := f.ask("")
	wantOAuth(t, err, "invalid_request")
	if got != (model.Introspection{}) || users.lookups != 0 {
		t.Fatalf("answer = %+v after %d lookups", got, users.lookups)
	}
	_, err = f.s.Introspect(ctx, f.app.String(), "other", "", "")
	wantOAuth(t, err, "invalid_client")
}

func TestIntrospect_AnotherAppsToken(t *testing.T) {
	f := newIntrospection(t)
	users := f.s.creds
	f.s.creds = f.creds // the page's session is the fake's
	notes := f.addNotes(t)
	f.s.creds = users
	c, err := f.s.appAt(ctx, f.user, notes)
	if err != nil || c == nil {
		t.Fatalf("notes = %+v %v", c, err)
	}
	f.setSecret(t, c.ID, "notes-secret")
	before := f.uses(t)
	if got, err := f.s.Introspect(ctx, c.ID.String(), "notes-secret", f.token, ""); err != nil || got != (model.Introspection{}) {
		t.Fatalf("answer = %+v %v", got, err)
	}
	if got := f.uses(t); got != before {
		t.Fatalf("another app's question wrote: %+v, was %+v", got, before)
	}
}

// hookCreds runs a change inside the calls an introspection makes.
type hookCreds struct {
	Credentials
	lookups     int
	afterLookup func()
	afterTouch  func()
	lookupErr   error
	touchErr    error
}

func (c *hookCreds) LookupOAuthToken(ctx context.Context, raw string) (model.OAuthTokenInfo, bool, error) {
	c.lookups++
	if c.lookupErr != nil {
		return model.OAuthTokenInfo{}, false, c.lookupErr
	}
	info, ok, err := c.Credentials.LookupOAuthToken(ctx, raw)
	if c.afterLookup != nil {
		c.afterLookup()
	}
	return info, ok, err
}

func (c *hookCreds) TouchOAuthToken(ctx context.Context, info model.OAuthTokenInfo) (bool, error) {
	if c.touchErr != nil {
		return false, c.touchErr
	}
	live, err := c.Credentials.TouchOAuthToken(ctx, info)
	if c.afterTouch != nil {
		c.afterTouch()
	}
	return live, err
}

func TestIntrospect_RevokedMeanwhile(t *testing.T) {
	t.Run("the token, before its use is recorded", func(t *testing.T) {
		f := newIntrospection(t)
		creds := &hookCreds{Credentials: f.s.creds}
		creds.afterLookup = func() {
			if err := creds.RevokeOAuthGrantTokens(ctx, f.grant.ID); err != nil {
				t.Error(err)
			}
		}
		f.s.creds = creds
		f.wantInactive(t, f.token)
		if got := f.uses(t); !got.token.Equal(f.issuedAt) || !got.grant.Equal(f.issuedAt) {
			t.Fatalf("uses = %+v, want none", got)
		}
	})
	t.Run("the grant, before its use is recorded", func(t *testing.T) {
		f := newIntrospection(t)
		f.s.creds = &hookCreds{Credentials: f.s.creds, afterTouch: func() {
			if _, err := f.s.repo.RevokeGrant(ctx, f.grant.ID, f.clock.Now()); err != nil {
				t.Error(err)
			}
		}}
		f.wantInactive(t, f.token)
		if got := f.uses(t); !got.grant.Equal(f.issuedAt) {
			t.Fatalf("uses = %+v, want none of the grant", got)
		}
	})
}

type failingGrantRepo struct {
	Repository
	getErr, touchErr, pendingErr error
}

func (r failingGrantRepo) GetGrant(ctx context.Context, id vo.Id) (*model.OAuthGrant, error) {
	if r.getErr != nil {
		return nil, r.getErr
	}
	return r.Repository.GetGrant(ctx, id)
}

func (r failingGrantRepo) TouchGrant(ctx context.Context, id vo.Id, now time.Time) (int64, error) {
	if r.touchErr != nil {
		return 0, r.touchErr
	}
	return r.Repository.TouchGrant(ctx, id, now)
}

func (r failingGrantRepo) HasOpenDataDeletion(ctx context.Context, userID vo.Id, origin string) (bool, error) {
	if r.pendingErr != nil {
		return false, r.pendingErr
	}
	return r.Repository.HasOpenDataDeletion(ctx, userID, origin)
}

// A failure must not read as a refused token: the assistant would start a new
// sign-in for a connection that still stands.
func TestIntrospect_FailureIsNoVerdict(t *testing.T) {
	down := errors.New("database is down")
	for name, breakIt := range map[string]func(f *introspection){
		"token lookup":  func(f *introspection) { f.s.creds = &hookCreds{Credentials: f.s.creds, lookupErr: down} },
		"token use":     func(f *introspection) { f.s.creds = &hookCreds{Credentials: f.s.creds, touchErr: down} },
		"grant lookup":  func(f *introspection) { f.s.repo = failingGrantRepo{Repository: f.s.repo, getErr: down} },
		"grant use":     func(f *introspection) { f.s.repo = failingGrantRepo{Repository: f.s.repo, touchErr: down} },
		"app readiness": func(f *introspection) { f.s.repo = failingGrantRepo{Repository: f.s.repo, pendingErr: down} },
	} {
		t.Run(name, func(t *testing.T) {
			f := newIntrospection(t)
			breakIt(f)
			if got, err := f.ask(f.token); !errors.Is(err, down) || got.Active {
				t.Fatalf("answer = %+v %v, want the failure", got, err)
			}
		})
	}
}

// Another official app at the origin decides whether the address names one app,
// so not being able to read it is no verdict either.
func TestIntrospect_UnreadableTwinIsNoVerdict(t *testing.T) {
	f := newIntrospection(t)
	f.addUnreadableTwin(t)
	before := f.uses(t)
	if got, err := f.ask(f.token); !errors.Is(err, model.ErrStoredClientUnreadable) || got.Active {
		t.Fatalf("answer = %+v %v, want the failure", got, err)
	}
	if got := f.uses(t); got != before {
		t.Fatalf("a failure wrote: %+v, was %+v", got, before)
	}
}

func TestIntrospect_ClientAuthentication(t *testing.T) {
	f := newIntrospection(t)
	users := &hookCreds{Credentials: f.s.creds}
	f.s.creds = users
	assistant := insertGlobalClient(t, f.s, f.clock.Now(), claudeCallback)
	f.setSecret(t, assistant, "assistant-secret")
	for name, c := range map[string]struct{ id, secret string }{
		"wrong secret":            {f.app.String(), "other"},
		"no secret":               {f.app.String(), ""},
		"unknown client":          {vo.NewId().String(), checklistsSecret},
		"malformed id":            {"checklists", checklistsSecret},
		"a secret alone":          {"", checklistsSecret},
		"not an app":              {assistant.String(), "assistant-secret"},
		"the assistant that asks": {f.assistant, ""},
	} {
		for _, resource := range []string{"", checklistsAddress} {
			got, err := f.s.Introspect(ctx, c.id, c.secret, f.token, resource)
			if !errors.Is(err, errBadClient) || got != (model.Introspection{}) {
				t.Errorf("%s, resource %q: %+v %v, want invalid_client", name, resource, got, err)
			}
		}
	}
	if users.lookups != 0 {
		t.Errorf("%d tokens looked at for refused clients", users.lookups)
	}
	if got, err := f.ask(f.token); err != nil || !got.Active || users.lookups != 1 {
		t.Fatalf("the app itself: %+v %v", got, err)
	}
}

// The secret names the app, so resource adds a check but is not needed.
func TestIntrospect_SecretAndResource(t *testing.T) {
	f := newIntrospection(t)
	for resource, want := range map[string]model.Introspection{checklistsAddress: f.answer(), checklistsAddress + "/": {}, testURL + "/mcp": {}} {
		if got, err := f.s.Introspect(ctx, f.app.String(), checklistsSecret, f.token, resource); err != nil || got != want {
			t.Errorf("resource %q: %+v %v, want %+v", resource, got, err, want)
		}
	}
}

// Without the secret such an app gets an error, not a verdict, but only for a
// token it would have been told about.
func TestIntrospect_SecretNotShown(t *testing.T) {
	f := newIntrospection(t)
	before := f.uses(t)
	if got, err := f.bare(f.token, checklistsAddress); !errors.Is(err, errBadClient) || got != (model.Introspection{}) {
		t.Fatalf("answer = %+v %v, want invalid_client", got, err)
	}
	// The secret comes before the app's state.
	f.s.SetAppsEnabled(false)
	if _, err := f.bare(f.token, checklistsAddress); !errors.Is(err, errBadClient) {
		t.Fatalf("while apps are off: %v, want invalid_client", err)
	}
	f.s.SetAppsEnabled(true)
	for name, q := range map[string][2]string{
		"another resource": {f.token, notesOrigin + "/mcp"},
		"unknown token":    {"eco_oat_unknown", checklistsAddress},
	} {
		if got, err := f.bare(q[0], q[1]); err != nil || got != (model.Introspection{}) {
			t.Errorf("%s: %+v %v, want only active: false", name, got, err)
		}
	}
	if got := f.uses(t); got != before {
		t.Fatalf("a refusal wrote: %+v, was %+v", got, before)
	}
}

func TestIntrospect_WithoutASecret(t *testing.T) {
	official := func(t *testing.T) mcpFixture {
		f := newMCPFixture(t)
		f.dropSecret(t)
		return f
	}
	for name, fixture := range map[string]func(t *testing.T) mcpFixture{"official": official, "installed by address": newOwnMCPFixture} {
		t.Run(name, func(t *testing.T) {
			f := fixture(t).introspection(t)
			users := &hookCreds{Credentials: f.s.creds}
			f.s.creds = users
			other := *checklistsClient()
			other.SecretHash, other.App = nil, nil
			if err := f.s.repo.InsertClient(ctx, &other); err != nil {
				t.Fatal(err)
			}
			if _, err := f.s.repo.SetClientApp(ctx, other.ID, model.OAuthClientApp{Origin: notesOrigin, Manifest: notesManifest("Notes", false, false)}, nil, true); err != nil {
				t.Fatal(err)
			}
			ask := func(id, token, resource string) (model.Introspection, error) {
				return f.s.Introspect(ctx, id, "", token, resource)
			}

			_, err := ask("", "", checklistsAddress)
			wantOAuth(t, err, "invalid_request")
			for _, id := range []string{"", f.app.String()} {
				_, err := ask(id, f.token, "")
				wantOAuth(t, err, "invalid_request")
			}
			// A secret it does not have proves nothing.
			_, err = f.s.Introspect(ctx, f.app.String(), "made up", f.token, "")
			wantOAuth(t, err, "invalid_request")
			for _, id := range []string{f.assistant, vo.NewId().String()} {
				if _, err := ask(id, f.token, checklistsAddress); !errors.Is(err, errBadClient) {
					t.Errorf("client %s: %v, want invalid_client", id, err)
				}
			}
			if users.lookups != 0 {
				t.Errorf("%d tokens looked at for refused questions", users.lookups)
			}

			before := f.uses(t)
			for name, q := range map[string][3]string{
				"another app's address":  {"", f.token, notesOrigin + "/mcp"},
				"a trailing slash":       {"", f.token, checklistsAddress + "/"},
				"Econumo's own address":  {"", f.token, testURL + "/mcp"},
				"another app's client":   {other.ID.String(), f.token, checklistsAddress},
				"a token nobody issued":  {"", "eco_oat_unknown", checklistsAddress},
				"the app's client, same": {f.app.String(), "eco_oat_unknown", checklistsAddress},
			} {
				if got, err := ask(q[0], q[1], q[2]); err != nil || got != (model.Introspection{}) {
					t.Errorf("%s: %+v %v, want only active: false", name, got, err)
				}
			}
			if got := f.uses(t); got != before {
				t.Fatalf("an inactive answer wrote: %+v, was %+v", got, before)
			}
			for _, id := range []string{"", f.app.String()} {
				if got, err := ask(id, f.token, checklistsAddress); err != nil || got != f.answer() {
					t.Errorf("client %q: %+v %v, want %+v", id, got, err, f.answer())
				}
			}
			if got := f.uses(t); !got.token.Equal(f.clock.Now()) || !got.grant.Equal(f.clock.Now()) {
				t.Fatalf("uses = %+v, want now", got)
			}
		})
	}
}

// A token of Econumo's own /mcp names no app, whatever the caller claims.
func TestIntrospect_WithoutASecret_EconumosToken(t *testing.T) {
	f := newOwnMCPFixture(t).introspection(t)
	_, g := f.migratedGrant(t, f.assistant)
	for _, scope := range []model.TokenScope{model.TokenScopeMCP, model.TokenScopeAppMCP} {
		raw, ok, err := f.s.creds.IssueOAuthAccessToken(ctx, f.user, g.ID, "Claude", scope, 0, AccessTokenTTL)
		if err != nil || !ok {
			t.Fatal(ok, err)
		}
		for _, resource := range []string{testURL + "/mcp", checklistsAddress} {
			if got, err := f.bare(raw, resource); err != nil || got != (model.Introspection{}) {
				t.Errorf("%s for %s: %+v %v, want only active: false", scope, resource, got, err)
			}
		}
	}
}

// Which user's copy a token is for comes from the token alone.
func TestIntrospect_OwnApps(t *testing.T) {
	f := newOwnMCPFixture(t)
	theirs := f.installOwn(t, newUser(t, f.db, fixture.User{}))
	in := f.introspection(t)
	if got, err := in.bare(in.token, checklistsAddress); err != nil || got.Subject != f.user.String() {
		t.Fatalf("answer = %+v %v, want user %s", got, err, f.user)
	}
	if got, err := in.s.Introspect(ctx, theirs.app.String(), "", in.token, checklistsAddress); err != nil || got.Active {
		t.Fatalf("asked with the other user's client: %+v %v", got, err)
	}

	in.s.SetUserInstall(false)
	if got, err := in.bare(in.token, checklistsAddress); err != nil || got.Active {
		t.Fatalf("user installs off: %+v %v", got, err)
	}
	in.s.SetUserInstall(true)
	if got, err := in.bare(in.token, checklistsAddress); err != nil || !got.Active {
		t.Fatalf("on again: %+v %v", got, err)
	}

	official := registerChecklists(t, in.appsFixture)
	if got, err := in.bare(in.token, checklistsAddress); err != nil || got.Active {
		t.Fatalf("an official app holds the address: %+v %v", got, err)
	}
	if _, err := in.s.DeleteApp(ctx, official); err != nil {
		t.Fatal(err)
	}
	if got, err := in.bare(in.token, checklistsAddress); err != nil || !got.Active {
		t.Fatalf("the official app left: %+v %v", got, err)
	}
}

func TestIntrospect_OAuthOff(t *testing.T) {
	f := newIntrospection(t)
	f.s.issuer, f.s.issuerKey = "", ""
	_, err := f.ask(f.token)
	var oe *OAuthError
	if !errors.As(err, &oe) || oe.Status != 404 {
		t.Fatalf("err = %v, want 404", err)
	}
}

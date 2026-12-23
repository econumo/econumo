package server

import (
	"context"
	"errors"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/middleware"
)

type scopeAuthenticator struct{ scope model.TokenScope }

func (a scopeAuthenticator) Authenticate(context.Context, string) (model.Principal, error) {
	return model.Principal{UserID: vo.NewId(), TokenID: vo.NewId(), Level: model.AccessLevelFull, Scope: a.scope}, nil
}

type languageAuthenticator struct {
	scopeAuthenticator
	asked vo.Id
}

func (a *languageAuthenticator) StoredLanguage(_ context.Context, userID vo.Id) string {
	a.asked = userID
	return "ru"
}

type idempotencyAuthenticator struct {
	scopeAuthenticator
	store middleware.IdempotencyStore
}

func (a idempotencyAuthenticator) IdempotencyStore() middleware.IdempotencyStore { return a.store }

func TestOAuthScopeGate_ForwardsIdempotencyStore(t *testing.T) {
	store := &nopIdempotencyStore{}
	gate, ok := NewOAuthScopeGate(idempotencyAuthenticator{store: store}, true, &fakeGrantApps{}, nil).(middleware.IdempotencyProvider)
	if !ok || gate.IdempotencyStore() != middleware.IdempotencyStore(store) {
		t.Fatal("the gate must forward the inner's idempotency store")
	}
	bare, ok := NewOAuthScopeGate(scopeAuthenticator{}, true, &fakeGrantApps{}, nil).(middleware.IdempotencyProvider)
	if !ok || bare.IdempotencyStore() != nil {
		t.Fatal("without an inner provider the gate must report no store")
	}
}

type nopIdempotencyStore struct{}

func (*nopIdempotencyStore) Find(context.Context, vo.Id, string) (string, bool, error) {
	return "", false, nil
}
func (*nopIdempotencyStore) Insert(context.Context, vo.Id, string, string) error { return nil }
func (*nopIdempotencyStore) Delete(context.Context, vo.Id, string) error         { return nil }
func (*nopIdempotencyStore) MaybePurge(context.Context)                          {}

func TestOAuthScopeGate_ReadScope(t *testing.T) {
	ctx := context.Background()
	for _, scope := range []model.TokenScope{model.TokenScopeFull, model.TokenScopeIngest} {
		p, err := NewOAuthScopeGate(scopeAuthenticator{scope}, false, &fakeGrantApps{}, nil).Authenticate(ctx, "t")
		if err != nil || p.Scope != scope {
			t.Fatalf("disabled gate on %s: %+v %v", scope, p, err)
		}
	}
	_, err := NewOAuthScopeGate(scopeAuthenticator{model.TokenScopeRead}, false, &fakeGrantApps{}, nil).Authenticate(ctx, "t")
	u, ok := errs.AsUnauthorized(err)
	if !ok || u.Error() != "Invalid access token" {
		t.Fatalf("disabled gate must refuse read: %v", err)
	}
	p, err := NewOAuthScopeGate(scopeAuthenticator{model.TokenScopeRead}, true, &fakeGrantApps{}, nil).Authenticate(ctx, "t")
	if err != nil || p.Scope != model.TokenScopeRead {
		t.Fatalf("enabled gate must pass read: %+v %v", p, err)
	}

	if _, ok := NewOAuthScopeGate(scopeAuthenticator{}, true, &fakeGrantApps{}, nil).(middleware.StoredLanguageResolver); ok {
		t.Fatal("the gate must not claim a language capability its inner lacks")
	}
	inner := &languageAuthenticator{}
	lr, ok := NewOAuthScopeGate(inner, true, &fakeGrantApps{}, nil).(middleware.StoredLanguageResolver)
	if !ok {
		t.Fatal("the gate must forward the inner's language capability")
	}
	uid := vo.NewId()
	if got := lr.StoredLanguage(ctx, uid); got != "ru" || !inner.asked.Equal(uid) {
		t.Fatalf("StoredLanguage = %q, asked %v", got, inner.asked)
	}
}

type grantAuthenticator struct {
	scope model.TokenScope
	grant *vo.Id
	user  vo.Id
	kind  string
}

func (a grantAuthenticator) Authenticate(context.Context, string) (model.Principal, error) {
	user, kind := a.user, a.kind
	if user.IsZero() {
		user = vo.NewId()
	}
	if kind == "" {
		kind = model.TokenKindOAuth
	}
	return model.Principal{UserID: user, TokenID: vo.NewId(), Level: model.AccessLevelFull, Scope: a.scope, GrantID: a.grant, TokenKind: kind}, nil
}

type fakeGrantApps struct {
	app   model.GrantApp
	err   error
	calls int
}

func (f *fakeGrantApps) GrantApp(context.Context, vo.Id) (model.GrantApp, error) {
	f.calls++
	if f.err != nil {
		return model.GrantApp{}, f.err
	}
	return f.app, nil
}

func requireInvalidToken(t *testing.T, err error) {
	t.Helper()
	u, ok := errs.AsUnauthorized(err)
	if !ok || u.Error() != "Invalid access token" {
		t.Fatalf("want Unauthorized \"Invalid access token\", got %v", err)
	}
}

// currentApp is the grant of an app token under its install's current
// approval.
func currentApp(user vo.Id) model.GrantApp {
	return model.GrantApp{ClientID: vo.NewId(), AppOrigin: "https://notes.example.test", Name: "Notes", UserID: user,
		Scope: model.TokenScopeApp, Live: true, Current: true, Granted: "import read write"}
}

func TestOAuthScopeGate_DropsAppWhenDisabled(t *testing.T) {
	grant, user := vo.NewId(), vo.NewId()
	apps := &fakeGrantApps{app: currentApp(user)}
	_, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeApp, grant: &grant, user: user}, false, apps, nil).Authenticate(context.Background(), "t")
	requireInvalidToken(t, err)
	_, err = NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeRead, grant: &grant}, false, apps, nil).Authenticate(context.Background(), "t")
	requireInvalidToken(t, err)
	_, err = NewOAuthScopeGate(scopeAuthenticator{model.TokenScopeApp}, false, &fakeGrantApps{}, nil).Authenticate(context.Background(), "t")
	requireInvalidToken(t, err)
	p, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeApp, grant: &grant, user: user}, true, apps, nil).Authenticate(context.Background(), "t")
	if err != nil || p.Scope != model.TokenScopeApp {
		t.Fatalf("enabled gate must pass app: %+v %v", p, err)
	}
}

func TestOAuthScopeGate_DropsAppMCPWhenDisabled(t *testing.T) {
	grant := vo.NewId()
	apps := &fakeGrantApps{app: model.GrantApp{Scope: model.TokenScopeAppMCP, Live: true}}
	_, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeAppMCP, grant: &grant}, false, apps, nil).Authenticate(context.Background(), "t")
	requireInvalidToken(t, err)
}

func TestOAuthScopeGate_ResolvesGrantApp(t *testing.T) {
	grant, user := vo.NewId(), vo.NewId()
	for _, scope := range []model.TokenScope{model.TokenScopeApp, model.TokenScopeRead, model.TokenScopeMCP} {
		app := currentApp(user)
		if scope != model.TokenScopeApp {
			app.Scope, app.Current, app.Granted = scope, false, ""
		}
		apps := &fakeGrantApps{app: app}
		p, err := NewOAuthScopeGate(grantAuthenticator{scope: scope, grant: &grant, user: user}, true, apps, nil).Authenticate(context.Background(), "t")
		if err != nil || p.ClientID == nil || !p.ClientID.Equal(app.ClientID) || p.AppOrigin != app.AppOrigin || p.AppName != "Notes" {
			t.Fatalf("%s: %+v %v", scope, p, err)
		}
		if scope == model.TokenScopeApp && p.Permissions != "import read write" {
			t.Fatalf("an app token carries its approval's permissions, got %q", p.Permissions)
		}
		if scope != model.TokenScopeApp && p.Permissions != "" {
			t.Fatalf("%s: a non-app token carries no permissions, got %q", scope, p.Permissions)
		}
	}
}

// An app token is admitted only under a live grant of its own user, of scope
// app, of an embeddable client and of the install's current approval; any
// other record is refused with the frozen 401.
func TestOAuthScopeGate_AppTokenNeedsItsCurrentGrant(t *testing.T) {
	user := vo.NewId()
	grant := vo.NewId()
	cases := map[string]func(*model.GrantApp){
		"an expired or revoked grant": func(a *model.GrantApp) { a.Live = false },
		"another user's grant":        func(a *model.GrantApp) { a.UserID = vo.NewId() },
		"a read-scope grant":          func(a *model.GrantApp) { a.Scope, a.Current, a.Granted = model.TokenScopeRead, false, "" },
		"an mcp grant":                func(a *model.GrantApp) { a.Scope, a.Current, a.Granted = model.TokenScopeMCP, false, "" },
		"a client that is not an app": func(a *model.GrantApp) { a.AppOrigin = "" },
		"a replaced approval or an install that requires consent": func(a *model.GrantApp) { a.Current, a.Granted = false, "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			app := currentApp(user)
			mutate(&app)
			_, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeApp, grant: &grant, user: user}, true, &fakeGrantApps{app: app}, nil).Authenticate(context.Background(), "t")
			requireInvalidToken(t, err)
		})
	}
	t.Run("a missing grant", func(t *testing.T) {
		_, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeApp, grant: &grant, user: user}, true,
			&fakeGrantApps{err: errs.NewNotFound("Grant not found")}, nil).Authenticate(context.Background(), "t")
		requireInvalidToken(t, err)
	})
	t.Run("a token without a grant", func(t *testing.T) {
		apps := &fakeGrantApps{app: currentApp(user)}
		_, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeApp, user: user}, true, apps, nil).Authenticate(context.Background(), "t")
		requireInvalidToken(t, err)
		if apps.calls != 0 {
			t.Fatalf("resolver called %d times", apps.calls)
		}
	})
	for _, kind := range []string{model.TokenKindSession, model.TokenKindPersonal} {
		t.Run("a "+kind+" token of scope app", func(t *testing.T) {
			_, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeApp, grant: &grant, user: user, kind: kind}, true,
				&fakeGrantApps{app: currentApp(user)}, nil).Authenticate(context.Background(), "t")
			requireInvalidToken(t, err)
		})
	}
	t.Run("a read token under an app grant", func(t *testing.T) {
		_, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeRead, grant: &grant, user: user}, true,
			&fakeGrantApps{app: currentApp(user)}, nil).Authenticate(context.Background(), "t")
		requireInvalidToken(t, err)
	})
}

func TestOAuthScopeGate_GrantGoneIsUnauthorized(t *testing.T) {
	grant := vo.NewId()
	for _, failure := range []error{errs.NewNotFound("Grant not found"), errors.New("db down")} {
		apps := &fakeGrantApps{err: failure}
		_, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeApp, grant: &grant}, true, apps, nil).Authenticate(context.Background(), "t")
		if err == nil {
			t.Fatalf("%v: an unresolved grant must refuse the token", failure)
		}
		if _, ok := errs.AsNotFound(failure); ok {
			requireInvalidToken(t, err)
		}
	}
}

func TestOAuthScopeGate_NoGrantNoLookup(t *testing.T) {
	apps := &fakeGrantApps{err: errors.New("must not be called")}
	for _, scope := range []model.TokenScope{model.TokenScopeFull, model.TokenScopeIngest, model.TokenScopeRead} {
		p, err := NewOAuthScopeGate(grantAuthenticator{scope: scope}, true, apps, nil).Authenticate(context.Background(), "t")
		if err != nil || p.ClientID != nil || p.AppOrigin != "" || p.AppName != "" || p.Permissions != "" {
			t.Fatalf("%s: %+v %v", scope, p, err)
		}
	}
	if apps.calls != 0 {
		t.Fatalf("resolver called %d times", apps.calls)
	}
}

func TestOAuthScopeGate_ForwardsCapabilities(t *testing.T) {
	store := &nopIdempotencyStore{}
	gate, ok := NewOAuthScopeGate(idempotencyAuthenticator{store: store}, true, &fakeGrantApps{}, nil).(middleware.IdempotencyProvider)
	if !ok || gate.IdempotencyStore() != middleware.IdempotencyStore(store) {
		t.Fatal("the gate must forward the inner's idempotency store")
	}
	if _, ok := NewOAuthScopeGate(scopeAuthenticator{}, true, &fakeGrantApps{}, nil).(middleware.StoredLanguageResolver); ok {
		t.Fatal("the gate must not claim a language capability its inner lacks")
	}
	if _, ok := NewOAuthScopeGate(&languageAuthenticator{}, true, &fakeGrantApps{}, nil).(middleware.StoredLanguageResolver); !ok {
		t.Fatal("the gate must forward the inner's language capability")
	}
	for _, inner := range []middleware.TokenAuthenticator{scopeAuthenticator{}, &languageAuthenticator{}} {
		if _, ok := NewOAuthScopeGate(inner, true, &fakeGrantApps{}, nil).(middleware.GrantCeiling); !ok {
			t.Fatalf("%T: the gate must offer the grant ceiling", inner)
		}
	}
}

func TestOAuthScopeGate_DisabledRefusesMCPScope(t *testing.T) {
	grant := vo.NewId()
	apps := &fakeGrantApps{app: model.GrantApp{ClientID: vo.NewId(), Name: "Claude", Scope: model.TokenScopeMCP, Live: true}}
	_, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeMCP, grant: &grant}, false, apps, nil).Authenticate(context.Background(), "t")
	requireInvalidToken(t, err)
	if apps.calls != 0 {
		t.Fatalf("a refused token resolves no grant, resolver called %d times", apps.calls)
	}
	p, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeMCP, grant: &grant}, true, apps, nil).Authenticate(context.Background(), "t")
	if err != nil || p.Scope != model.TokenScopeMCP {
		t.Fatalf("enabled gate must pass mcp: %+v %v", p, err)
	}
}

type fakeGrantLimiter struct {
	scope, key string
	err        error
}

func (f *fakeGrantLimiter) Reserve(scope, key string) error {
	f.scope, f.key = scope, key
	return f.err
}

func TestOAuthScopeGate_ReserveGrant(t *testing.T) {
	grant := vo.NewId()
	bare := NewOAuthScopeGate(scopeAuthenticator{}, true, &fakeGrantApps{}, nil).(middleware.GrantCeiling)
	if err := bare.ReserveGrant(grant); err != nil {
		t.Fatalf("without a ceiling nothing is refused: %v", err)
	}
	over := errs.NewTooManyRequestsRetryAfter("Too many attempts. Try again later.", 60)
	lim := &fakeGrantLimiter{err: over}
	gate := NewOAuthScopeGate(&languageAuthenticator{}, true, &fakeGrantApps{}, lim).(middleware.GrantCeiling)
	if err := gate.ReserveGrant(grant); err != over {
		t.Fatalf("the limiter's refusal must pass through, got %v", err)
	}
	if lim.scope != "app-grant" || lim.key != grant.String() {
		t.Fatalf("reserved %q %q, want app-grant and the grant id", lim.scope, lim.key)
	}
}

func TestOAuthScopeGate_RequiresResolver(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("a gate without a grant resolver would skip the app Origin check")
		}
	}()
	NewOAuthScopeGate(scopeAuthenticator{}, true, nil, nil)
}

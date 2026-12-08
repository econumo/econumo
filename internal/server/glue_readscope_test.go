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
}

func (a grantAuthenticator) Authenticate(context.Context, string) (model.Principal, error) {
	return model.Principal{UserID: vo.NewId(), TokenID: vo.NewId(), Level: model.AccessLevelFull, Scope: a.scope, GrantID: a.grant}, nil
}

type fakeGrantApps struct {
	client vo.Id
	origin string
	name   string
	err    error
	calls  int
}

func (f *fakeGrantApps) GrantApp(context.Context, vo.Id) (model.GrantApp, error) {
	f.calls++
	if f.err != nil {
		return model.GrantApp{}, f.err
	}
	return model.GrantApp{ClientID: f.client, AppOrigin: f.origin, Name: f.name}, nil
}

func requireInvalidToken(t *testing.T, err error) {
	t.Helper()
	u, ok := errs.AsUnauthorized(err)
	if !ok || u.Error() != "Invalid access token" {
		t.Fatalf("want Unauthorized \"Invalid access token\", got %v", err)
	}
}

func TestOAuthScopeGate_DropsWriteWhenDisabled(t *testing.T) {
	grant := vo.NewId()
	apps := &fakeGrantApps{client: vo.NewId(), origin: "https://notes.example.test"}
	_, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeWrite, grant: &grant}, false, apps, nil).Authenticate(context.Background(), "t")
	requireInvalidToken(t, err)
	_, err = NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeRead, grant: &grant}, false, apps, nil).Authenticate(context.Background(), "t")
	requireInvalidToken(t, err)
	_, err = NewOAuthScopeGate(scopeAuthenticator{model.TokenScopeWrite}, false, &fakeGrantApps{}, nil).Authenticate(context.Background(), "t")
	requireInvalidToken(t, err)
	p, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeWrite, grant: &grant}, true, apps, nil).Authenticate(context.Background(), "t")
	if err != nil || p.Scope != model.TokenScopeWrite {
		t.Fatalf("enabled gate must pass write: %+v %v", p, err)
	}
}

func TestOAuthScopeGate_ResolvesGrantApp(t *testing.T) {
	grant := vo.NewId()
	apps := &fakeGrantApps{client: vo.NewId(), origin: "https://notes.example.test", name: "Notes"}
	for _, scope := range []model.TokenScope{model.TokenScopeWrite, model.TokenScopeRead, model.TokenScopeMCP} {
		p, err := NewOAuthScopeGate(grantAuthenticator{scope: scope, grant: &grant}, true, apps, nil).Authenticate(context.Background(), "t")
		if err != nil || p.ClientID == nil || !p.ClientID.Equal(apps.client) || p.AppOrigin != apps.origin || p.AppName != "Notes" {
			t.Fatalf("%s: %+v %v", scope, p, err)
		}
	}
}

func TestOAuthScopeGate_GrantGoneIsUnauthorized(t *testing.T) {
	grant := vo.NewId()
	for _, failure := range []error{errs.NewNotFound("Grant not found"), errors.New("db down")} {
		apps := &fakeGrantApps{err: failure}
		_, err := NewOAuthScopeGate(grantAuthenticator{scope: model.TokenScopeWrite, grant: &grant}, true, apps, nil).Authenticate(context.Background(), "t")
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
		if err != nil || p.ClientID != nil || p.AppOrigin != "" || p.AppName != "" {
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
	apps := &fakeGrantApps{client: vo.NewId(), name: "Claude"}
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

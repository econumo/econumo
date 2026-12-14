package server

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/middleware"
)

// GrantAppResolver resolves an OAuth grant to its client, the client's app
// origin ("" when the client is not embeddable) and its app name.
type GrantAppResolver interface {
	GrantApp(ctx context.Context, grantID vo.Id) (model.GrantApp, error)
}

// GrantLimiter counts one request of a grant; *ratelimit.Limiter satisfies it.
type GrantLimiter interface {
	Reserve(scope, key string) error
}

// GrantCeilingScope is the ceiling's limiter scope, keyed by grant id.
const GrantCeilingScope = "app-grant"

// oauthScopeGate stops admitting already-issued OAuth tokens (mcp, read and
// write) once the OAuth server is turned off, fills in the client and app
// origin of a grant's token, and offers the grant's request ceiling. It wraps
// the authenticator because the app routes live behind each feature's own
// middleware.Auth.
type oauthScopeGate struct {
	inner   middleware.TokenAuthenticator
	enabled bool
	apps    GrantAppResolver
	ceiling GrantLimiter
}

type oauthScopeGateWithLanguage struct {
	oauthScopeGate
	lang middleware.StoredLanguageResolver
}

// NewOAuthScopeGate panics without apps: a gate that cannot resolve grants
// would admit an app's token from any Origin. A nil ceiling refuses nothing.
func NewOAuthScopeGate(inner middleware.TokenAuthenticator, enabled bool, apps GrantAppResolver, ceiling GrantLimiter) middleware.TokenAuthenticator {
	if apps == nil {
		panic("server: NewOAuthScopeGate needs a GrantAppResolver")
	}
	g := oauthScopeGate{inner: inner, enabled: enabled, apps: apps, ceiling: ceiling}
	if lr, ok := inner.(middleware.StoredLanguageResolver); ok {
		return &oauthScopeGateWithLanguage{oauthScopeGate: g, lang: lr}
	}
	return &g
}

func (g *oauthScopeGate) Authenticate(ctx context.Context, token string) (model.Principal, error) {
	p, err := g.inner.Authenticate(ctx, token)
	if err != nil {
		return p, err
	}
	if (p.Scope == model.TokenScopeMCP || p.Scope == model.TokenScopeRead || p.Scope == model.TokenScopeWrite) && !g.enabled {
		return model.Principal{}, errs.NewUnauthorized("Invalid access token")
	}
	if p.GrantID == nil {
		return p, nil
	}
	// A principal left unresolved would skip the app's Origin check, so any
	// failure refuses the token.
	app, err := g.apps.GrantApp(ctx, *p.GrantID)
	if err != nil {
		if _, ok := errs.AsNotFound(err); ok {
			return model.Principal{}, errs.NewUnauthorized("Invalid access token")
		}
		return model.Principal{}, err
	}
	p.ClientID, p.AppOrigin, p.AppName = &app.ClientID, app.AppOrigin, app.Name
	return p, nil
}

func (g *oauthScopeGate) ReserveGrant(grantID vo.Id) error {
	if g.ceiling == nil {
		return nil
	}
	return g.ceiling.Reserve(GrantCeilingScope, grantID.String())
}

func (g *oauthScopeGateWithLanguage) StoredLanguage(ctx context.Context, userID vo.Id) string {
	return g.lang.StoredLanguage(ctx, userID)
}

// The guard finds its store by asserting on the outermost authenticator, so a
// gate that hid the provider would switch idempotency off without an error.
func (g *oauthScopeGate) IdempotencyStore() middleware.IdempotencyStore {
	if p, ok := g.inner.(middleware.IdempotencyProvider); ok {
		return p.IdempotencyStore()
	}
	return nil
}

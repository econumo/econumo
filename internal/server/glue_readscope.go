package server

import (
	"context"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/middleware"
)

// GrantAppResolver resolves an OAuth grant to its client, the client's app
// origin ("" when the client is not embeddable), its app name and, for an app
// grant, whether its approval is current and what that grants.
type GrantAppResolver interface {
	GrantApp(ctx context.Context, grantID vo.Id) (model.GrantApp, error)
}

// GrantLimiter counts one request of a grant; *ratelimit.Limiter satisfies it.
type GrantLimiter interface {
	Reserve(scope, key string) error
}

// GrantCeilingScope is the ceiling's limiter scope, keyed by grant id.
const GrantCeilingScope = "app-grant"

// oauthScopeGate stops admitting already-issued OAuth tokens (mcp, read, app
// and app_mcp) once the OAuth server is turned off, fills in the client and app
// origin of a grant's token, admits an app token only under its grant's current
// approval with that approval's permissions, and offers the grant's request
// ceiling. It wraps the authenticator because the app routes live behind each
// feature's own middleware.Auth.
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
	switch p.Scope {
	case model.TokenScopeMCP, model.TokenScopeRead, model.TokenScopeApp, model.TokenScopeAppMCP:
		if !g.enabled {
			return model.Principal{}, errs.NewUnauthorized("Invalid access token")
		}
	}
	isApp := p.Scope == model.TokenScopeApp
	// Refused before the grantless return: an app token without its grant
	// would otherwise reach the app-only routes with nothing to judge it by.
	if isApp && (p.TokenKind != model.TokenKindOAuth || p.GrantID == nil) {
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
	// The token's scope is fixed by its grant's when minted, so a mismatch
	// either way is an inconsistent record.
	if isApp != (app.Scope == model.TokenScopeApp) {
		return model.Principal{}, errs.NewUnauthorized("Invalid access token")
	}
	if isApp {
		if !app.Live || !app.UserID.Equal(p.UserID) || app.AppOrigin == "" || !app.Current {
			return model.Principal{}, errs.NewUnauthorized("Invalid access token")
		}
		p.Permissions = app.Granted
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

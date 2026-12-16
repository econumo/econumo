package middleware

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/reqctx"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/web/httpx"
)

// TokenAuthenticator is the narrow contract the auth middleware needs; the
// user feature's Service satisfies it (opaque-token lookup in the DB).
// Defining it here keeps the middleware from hard-depending on the concrete
// type, so tests (and any future authenticator) can substitute their own.
type TokenAuthenticator interface {
	Authenticate(ctx context.Context, token string) (model.Principal, error)
}

// IngestPathPrefix is the only route family an ingest-scoped token may reach.
const IngestPathPrefix = "/api/v1/import/ingest-"

// MCPPath is the only path an mcp-scoped token may reach.
const MCPPath = "/mcp"

// AuthOptions configures optional behavior for the auth middleware.
type AuthOptions struct {
	// Challenge, when non-empty, is sent as WWW-Authenticate on every 401.
	Challenge string
	// AllowMCPScope admits mcp-scoped (OAuth) tokens on MCPPath. Only the /mcp
	// chain sets it, and only while the OAuth server is enabled.
	AllowMCPScope bool
}

// StoredLanguageResolver is an optional capability of the wired
// TokenAuthenticator: it resolves the authenticated user's persisted UI
// language ("" = none) for requests that carried no supported Accept-Language
// header, so server-rendered error text follows the user's preference on both
// edges (REST and /mcp). Implemented by the server's authenticator decorator;
// test stubs that don't implement it simply get no fallback.
type StoredLanguageResolver interface {
	StoredLanguage(ctx context.Context, userID vo.Id) string
}

// GrantCeiling is an optional capability of the wired TokenAuthenticator: it
// spends one unit of an OAuth grant's request ceiling and returns the 429
// error (with Retry-After) once the grant is over it.
type GrantCeiling interface {
	ReserveGrant(grantID vo.Id) error
}

// ctxKeyUserID is the context key under which the authenticated user id is
// stored. It is distinct from the iota-based keys in middleware.go (a separate
// unexported type) so the two key spaces cannot collide.
type ctxKeyUserIDType struct{}

var ctxKeyUserID ctxKeyUserIDType

type ctxKeyTokenIDType struct{}

var ctxKeyTokenID ctxKeyTokenIDType

type ctxKeyAccessLevelType struct{}

var ctxKeyAccessLevel ctxKeyAccessLevelType

type ctxKeyNoFinancialReadType struct{}

var ctxKeyNoFinancialRead ctxKeyNoFinancialReadType

// AuthWith builds the authentication middleware with optional configuration.
// It reads the "Authorization: Bearer <token>" header, authenticates the opaque
// token via authn, and on success stores the user id and the token row id in
// the request context (retrievable with UserIDFromCtx / TokenIDFromCtx). A
// missing header, malformed header, or failed authentication produces the frozen
// 401 envelope (via httpx.WriteError on an *errs.UnauthorizedError) and the
// downstream handler is not called.
//
// The 401 path does not expose internals — a non-Unauthorized authenticator
// error (e.g. the DB being down) is mapped to the generic 401. Every 401
// response includes the Challenge header when opts.Challenge is non-empty.
func AuthWith(authn TokenAuthenticator, opts AuthOptions) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			deny := func(err error) {
				if opts.Challenge != "" {
					w.Header().Set("WWW-Authenticate", opts.Challenge)
				}
				httpx.WriteError(r.Context(), w, err)
			}

			token, ok := bearerToken(r)
			if !ok {
				deny(errs.NewUnauthorized("Access token not found"))
				return
			}
			p, err := authn.Authenticate(r.Context(), token)
			if err != nil {
				var ue *errs.UnauthorizedError
				if !errors.As(err, &ue) {
					err = errs.NewUnauthorized("Invalid access token")
				}
				deny(err)
				return
			}
			// Logged before any refusal so a refused or 402 OAuth request is
			// attributed to its client and grant on the operation line.
			reqctx.AddLogAttr(r.Context(), "user_id", p.UserID.String())
			if p.ClientID != nil {
				reqctx.AddLogAttr(r.Context(), "client_id", p.ClientID.String())
			}
			if p.GrantID != nil {
				reqctx.AddLogAttr(r.Context(), "grant_id", p.GrantID.String())
			}
			entry := activity.FromContext(r.Context())
			if p.GrantID != nil && p.ClientID != nil {
				var reserve func() error
				if c, ok := authn.(GrantCeiling); ok {
					grantID := *p.GrantID
					reserve = func() error { return c.ReserveGrant(grantID) }
				}
				entry.Attribute(activity.Attribution{
					UserID: p.UserID, ClientID: *p.ClientID, GrantID: *p.GrantID, AppName: p.AppName, Source: activity.SourceApp,
				}, reserve)
				// Reserved before every refusal below, so a grant's refused
				// requests spend its ceiling too. Called here, not through the
				// entry, which is absent when nothing records activity.
				if reserve != nil {
					if err := reserve(); err != nil {
						entry.MarkOverCeiling()
						httpx.WriteError(r.Context(), w, err)
						return
					}
				}
			} else if p.TokenKind == model.TokenKindPersonal {
				// A personal token is logged as its own app: its id stands in for the
				// client and the grant, its label for the name. It has no ceiling.
				entry.Attribute(activity.Attribution{
					UserID: p.UserID, ClientID: p.TokenID, GrantID: p.TokenID,
					AppName: model.AuditAppName(p.TokenName, ""), Source: activity.SourceToken,
				}, nil)
			}
			// Allowlist, not a denylist: full anywhere but the app-only routes;
			// ingest only under IngestPathPrefix; mcp only on /mcp while OAuth is
			// enabled; read only on the RedirectRead GETs; an app token on the
			// app-only routes and on every route whose permission its approval
			// grants (the gate resolved p.Permissions). An empty or unknown stored
			// scope is rejected everywhere — the repo read path does not validate
			// the column, so this gate is the only place that does. The 401 text is
			// identical to a bad token on purpose: a scoped credential must not
			// reveal that it is valid elsewhere.
			isApp := p.Scope == model.TokenScopeApp && p.AppOrigin != ""
			route := AppAccessRoutes[r.Method+" "+r.URL.Path]
			switch {
			case p.Scope == model.TokenScopeFull && !route.AppOnly:
			case p.Scope == model.TokenScopeIngest && strings.HasPrefix(r.URL.Path, IngestPathPrefix):
			case p.Scope == model.TokenScopeMCP && opts.AllowMCPScope && r.URL.Path == MCPPath:
			case p.Scope == model.TokenScopeRead && r.Method == http.MethodGet && route.RedirectRead:
			case isApp && r.Method == http.MethodPost && route.AppOnly:
			case isApp && route.admits(p.Permissions):
			default:
				deny(errs.NewUnauthorized("Invalid access token"))
				return
			}
			// Defence in depth: a token of an embeddable client used from a page
			// of another origin is refused, whatever its scope.
			if origin := r.Header.Get("Origin"); p.AppOrigin != "" && origin != "" && origin != p.AppOrigin {
				deny(errs.NewUnauthorized("Invalid access token"))
				return
			}
			userID, tokenID, level := p.UserID, p.TokenID, p.Level
			ctx := r.Context()
			// A request with no (supported) Accept-Language falls back to the
			// user's stored UI language, so error rendering follows the caller's
			// preference on every authenticated route — including the 402 below.
			if lr, ok := authn.(StoredLanguageResolver); ok && !reqctx.IsLanguageExplicit(ctx) {
				if lang := lr.StoredLanguage(ctx, userID); lang != "" {
					ctx = reqctx.WithLanguage(ctx, lang)
					reqctx.AddLogAttr(ctx, "language", lang)
				}
			}
			// Checked as "not full" rather than "is readonly": the access-level
			// domain is expected to widen, and an unrecognized level (empty
			// string, or a future third level) must fail closed to read-only
			// gating, not fall through to unrestricted write access.
			if level != model.AccessLevelFull && r.Method == http.MethodPost && !route.LapsedOK {
				httpx.WriteError(ctx, w, &errs.PaymentRequiredError{
					Msg:  "Read-only access. Write operations are disabled.",
					Code: errs.CodeReadonlyAccess,
				})
				return
			}
			ctx = context.WithValue(ctx, ctxKeyUserID, userID)
			ctx = context.WithValue(ctx, ctxKeyTokenID, tokenID)
			ctx = context.WithValue(ctx, ctxKeyAccessLevel, level)
			if p.ClientID != nil {
				ctx = context.WithValue(ctx, ctxKeyClientID, *p.ClientID)
			}
			if isApp && !p.Permissions.Has(model.PermissionRead) {
				ctx = context.WithValue(ctx, ctxKeyNoFinancialRead, true)
			}
			r = r.WithContext(ctx)
			entry.Admit()
			if store, key, ok := idempotencyGuard(authn, r, p.Scope); ok {
				serveIdempotent(w, r, next, store, userID, key)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Auth builds the authentication middleware. It delegates to AuthWith with no
// additional options.
func Auth(authn TokenAuthenticator) Middleware {
	return AuthWith(authn, AuthOptions{})
}

// bearerToken extracts the token from an "Authorization: Bearer <token>"
// header. The scheme match is case-insensitive (RFC 7235); a missing header or
// non-Bearer scheme returns ok=false.
func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return "", false
	}
	const prefix = "bearer "
	if len(h) < len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return "", false
	}
	token := strings.TrimSpace(h[len(prefix):])
	if token == "" {
		return "", false
	}
	return token, true
}

// UserIDFromCtx returns the authenticated user id stored by the auth
// middleware, reporting whether one was present. Handlers behind the auth
// middleware can rely on ok being true; public handlers will see ok=false.
func UserIDFromCtx(ctx context.Context) (vo.Id, bool) {
	id, ok := ctx.Value(ctxKeyUserID).(vo.Id)
	return id, ok
}

// TokenIDFromCtx returns the authenticated request's access-token row id
// (the "current session" for logout / revoke-current / isCurrent marking).
func TokenIDFromCtx(ctx context.Context) (vo.Id, bool) {
	id, ok := ctx.Value(ctxKeyTokenID).(vo.Id)
	return id, ok
}

// AccessLevelFromCtx returns the authenticated principal's effective access
// level stored by the auth middleware.
func AccessLevelFromCtx(ctx context.Context) (model.AccessLevel, bool) {
	l, ok := ctx.Value(ctxKeyAccessLevel).(model.AccessLevel)
	return l, ok
}

// NoFinancialReadFromCtx reports whether the caller is an app whose grant lacks
// "read" (one with "users" alone): a route it reaches must leave out what
// belongs to the user's accounts.
func NoFinancialReadFromCtx(ctx context.Context) bool {
	v, _ := ctx.Value(ctxKeyNoFinancialRead).(bool)
	return v
}

// RequireUser pulls the user id placed by the auth middleware; absence is
// treated as unauthorized (defense in depth — every route is already behind
// that middleware).
func RequireUser(w http.ResponseWriter, r *http.Request) (vo.Id, bool) {
	id, ok := UserIDFromCtx(r.Context())
	if !ok {
		httpx.WriteError(r.Context(), w, errs.NewUnauthorized("Access token not found"))
		return vo.Id{}, false
	}
	return id, true
}

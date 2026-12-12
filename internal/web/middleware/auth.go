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

// ReadScopePaths are the only routes a read-scoped token may call, and only
// with GET. The apiparity guard asserts each is a registered GET route.
var ReadScopePaths = map[string]bool{
	"/api/v1/user/get-user-data":                       true,
	"/api/v1/account/get-account-list":                 true,
	"/api/v1/category/get-category-list":               true,
	"/api/v1/tag/get-tag-list":                         true,
	"/api/v1/label/get-label-list":                     true,
	"/api/v1/currency/get-currency-list":               true,
	"/api/v1/currency/get-currency-rate-list":          true,
	"/api/v1/transaction/get-account-transaction-list": true,
	"/api/v1/transaction/get-transaction-list":         true,
}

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

// ReadonlyAllowedPaths are the POST endpoints a restricted caller may still
// reach. The principle: a restricted user may always secure their account,
// leave it, or pay to restore it, but may not add data. update-password and
// the email-change flow (request/confirm/resend) are security operations, so
// locking someone out of rotating a compromised password or a compromised
// email address would be indefensible; create-billing-link is how a lapsed
// user reaches the payment portal, so blocking it would 402 exactly the
// person trying to fix their access; create-personal-token is excluded
// because it mints new write-capable credentials. update-analytics belongs
// here because withdrawing consent to product analytics is a privacy right,
// not a paid feature — it must work regardless of access level. update-ai
// joins it for the same reason: keeping one's data away from the AI provider.
// update-inactivity-period too: when one's own data is deleted is no paid
// feature.
// update-number-format too: how amounts read is a display setting, and the SPA
// captures it silently on first load.
// update-last-seen-version joins it: dismissing the "what's new" notice is
// no paid feature either, and a 402 would leave it on screen for good.
// request-user-deletion, confirm-user-deletion and schedule-user-deletion join
// because leaving is a right whatever the access level. oauth/start-link,
// oauth/complete-link and oauth/unlink-identity join for the same reason as
// the email-change flow:
// linking/unlinking a sign-in method is an account-security operation.
// authserver/revoke-connected-app joins too: revoking a connected app removes
// access, like revoking a token. authserver/decline-authorization joins as
// well: declining writes nothing, and a restricted user must be able to send
// the app back with a refusal. authserver/approve-authorization joins so a
// restricted owner can still approve a read-only app; the service
// itself refuses every non-read approval for a restricted caller with the
// same 402. apps/approve-app, uninstall-app and set-app-order join
// too: approving an app, removing an app's access and ordering the launcher
// add no data. apps/issue-app-code joins so a restricted user can still
// open an approved app: the token it leads to carries the approved access,
// and a write token's writes still get the 402. apps/set-app-launcher
// joins too: the app's text under its own icon adds no data.
// apps/set-app-notifications joins as the user's control over the app
// notifications a readonly user keeps receiving.
// connection/delete-connection joins too: removing a connection only takes
// access away, and someone leaving must be able to stop sharing first (the
// Delete my data page tells them to). Invites and grants add access and stay
// paid. desktop/set-password and desktop/remove-password join as the
// profile's own credential operations, like update-password: a database
// copied from a server may hold a lapsed trial. notification/update-settings
// joins too: readonly users keep receiving low balance warnings, which change
// no data, so they keep control over them, including connecting, confirming,
// cancelling and disconnecting the notification channel they arrive in,
// adding and removing push devices, sending a test notification, and
// dismissing a warning. update-reminder joins for the same reason: the
// setting is kept while the reminder stays paused, and a lapsed user can
// still switch it off. apps/send-app-notification and
// clear-app-notification join likewise: an app's notices are
// what a readonly user keeps receiving, and they change no data.
//
// Exported so a guard test (internal/test/apiparity) can assert every path
// here is still a real registered route, catching a route rename that would
// otherwise leave a lapsed user unable to log out or rotate a password.
//
// /mcp is deliberately absent, which 402s a restricted caller off the WHOLE MCP
// surface — JSON-RPC rides on POST, so even read-only tools are unreachable and
// the client gets the REST error envelope rather than a JSON-RPC error. That
// reads like a bug next to the "GET reads are never restricted" rule for REST,
// and it is not: gating at the transport is the fail-closed choice, since
// allowlisting /mcp to restore reads would open every write tool at once.
// Per-tool enforcement is what this would need first.
var ReadonlyAllowedPaths = map[string]bool{
	"/api/v1/user/logout-user":                    true,
	"/api/v1/user/revoke-session":                 true,
	"/api/v1/user/revoke-other-sessions":          true,
	"/api/v1/user/revoke-personal-token":          true,
	"/api/v1/user/update-password":                true,
	"/api/v1/user/create-billing-link":            true,
	"/api/v1/user/request-email-change":           true,
	"/api/v1/user/confirm-email-change":           true,
	"/api/v1/user/resend-email-change-code":       true,
	"/api/v1/user/request-user-deletion":          true,
	"/api/v1/user/confirm-user-deletion":          true,
	"/api/v1/user/schedule-user-deletion":         true,
	"/api/v1/user/update-analytics":               true,
	"/api/v1/user/update-ai":                      true,
	"/api/v1/user/update-inactivity-period":       true,
	"/api/v1/user/update-number-format":           true,
	"/api/v1/user/update-ai-suggestions":          true,
	"/api/v1/user/update-last-seen-version":       true,
	"/api/v1/desktop/set-password":                true,
	"/api/v1/desktop/remove-password":             true,
	"/api/v1/oauth/start-link":                    true,
	"/api/v1/oauth/complete-link":                 true,
	"/api/v1/oauth/unlink-identity":               true,
	"/api/v1/authserver/revoke-connected-app":     true,
	"/api/v1/authserver/decline-authorization":    true,
	"/api/v1/authserver/approve-authorization":    true,
	"/api/v1/apps/approve-app":                    true,
	"/api/v1/apps/uninstall-app":                  true,
	"/api/v1/apps/set-app-order":                  true,
	"/api/v1/apps/issue-app-code":                 true,
	"/api/v1/apps/set-app-launcher":               true,
	"/api/v1/apps/set-app-notifications":          true,
	"/api/v1/connection/delete-connection":        true,
	"/api/v1/notification/update-settings":        true,
	"/api/v1/notification/update-reminder":        true,
	"/api/v1/notification/start-channel-link":     true,
	"/api/v1/notification/confirm-channel-link":   true,
	"/api/v1/notification/cancel-channel-link":    true,
	"/api/v1/notification/disconnect-channel":     true,
	"/api/v1/notification/add-channel-device":     true,
	"/api/v1/notification/remove-channel-device":  true,
	"/api/v1/notification/send-test-notification": true,
	"/api/v1/notification/dismiss-notification":   true,
	AppNotifySendPath:                             true,
	AppNotifyClearPath:                            true,
}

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
					AppName: model.AppActivityName(p.TokenName, nil), Source: activity.SourceToken,
				}, nil)
			}
			// Allowlist, not a denylist: full anywhere; ingest only under
			// IngestPathPrefix; mcp only on /mcp while OAuth is enabled; read only on
			// GET of ReadScopePaths; an app's read or write token on the launcher and
			// on its own notification routes; an app's write token only on routes
			// AppAccessRoutes allows. An empty or
			// unknown stored scope is rejected everywhere — the repo read path does
			// not validate the column, so this gate is the only place that does. The
			// 401 text is identical to a bad token on purpose: a scoped credential
			// must not reveal that it is valid elsewhere.
			isApp := p.AppOrigin != ""
			switch {
			case p.Scope == model.TokenScopeFull:
			case p.Scope == model.TokenScopeIngest && strings.HasPrefix(r.URL.Path, IngestPathPrefix):
			case p.Scope == model.TokenScopeMCP && opts.AllowMCPScope && r.URL.Path == MCPPath:
			case p.Scope == model.TokenScopeRead && r.Method == http.MethodGet && ReadScopePaths[r.URL.Path]:
			case (p.Scope == model.TokenScopeRead || p.Scope == model.TokenScopeWrite) && isApp &&
				r.Method == http.MethodPost && (r.URL.Path == AppLauncherPath || r.URL.Path == AppNotifySendPath || r.URL.Path == AppNotifyClearPath):
			case p.Scope == model.TokenScopeWrite && isApp && AppAccessRoutes[r.Method+" "+r.URL.Path].Access == AppAllowed:
			default:
				deny(errs.NewUnauthorized("Invalid access token"))
				return
			}
			// Defence in depth: an app's token used from a page of another origin
			// is refused, whatever its scope.
			if origin := r.Header.Get("Origin"); isApp && origin != "" && origin != p.AppOrigin {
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
			if level != model.AccessLevelFull && r.Method == http.MethodPost && !ReadonlyAllowedPaths[r.URL.Path] {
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

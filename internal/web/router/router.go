// Package router builds the top-level HTTP handler for the Econumo service: a
// net/http.ServeMux (Go 1.22+ method+pattern routing, no router dependency)
// that mounts the internal health-check, the SPA file server as the catch-all,
// and a seam for the API route groups added by the resource modules.
//
// Route layout:
//
//	/health           (GET)  -> health check, wrapped in the global chain
//	/api/...          (*)    -> API groups, wrapped in the global chain; the
//	                            module-supplied RegisterAPI seam attaches the
//	                            public group (login/register/remind/reset, plus
//	                            /api/doc) and the authenticated group here
//	/mcp              (*)    -> MCP endpoint (JSON-RPC over Streamable HTTP),
//	                            wrapped in the global chain plus the caller-
//	                            supplied auth/timezone-fallback handler; nil
//	                            Deps.MCP leaves it unmounted
//	/oauth/{register,token,app-data-deletion,introspect}, /.well-known/oauth-*
//	                  (*)    -> OAuth authorization server for MCP clients
//	                            (Deps.OAuthServer; it answers 404 itself while
//	                            ECONUMO_URL is unset); /oauth/authorize is an
//	                            SPA route
//	/                 (*)    -> SPA file server with index.html fallback
//
// The auth middleware itself is built in the user module and is applied by
// the API registration func to the authenticated sub-group — the router only
// supplies the global chain (requestid -> accesslog -> activity -> recover ->
// cors -> timezone -> language).
package router

import (
	"io/fs"
	"net/http"
	"strings"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/activity"
	"github.com/econumo/econumo/internal/web/middleware"
	"github.com/econumo/econumo/internal/web/spa"
	"github.com/econumo/econumo/web"
)

// RegisterAPI is the seam through which resource modules attach their routes.
// It is called with the API mux (whose patterns are relative to "/api", e.g.
// "POST /api/v1/category/create-category") so a module can register both its
// public and authenticated endpoints. The user module supplies the token
// middleware and decides which handlers are wrapped with it; the router does
// not impose auth itself.
//
// Implementations register handlers on apiMux only. The global chain
// (requestid/recover/cors/timezone) is applied by the router around the whole
// /api subtree, so RegisterAPI handlers must not re-add it.
type RegisterAPI func(apiMux *http.ServeMux)

// Compose combines several RegisterAPI funcs into one that invokes each in
// order on the same mux. This is how multiple resource modules (user, category,
// …) plus the swagger routes are mounted through the router's single
// RegisterAPI seam without the router knowing about each module.
func Compose(fns ...RegisterAPI) RegisterAPI {
	return func(apiMux *http.ServeMux) {
		for _, fn := range fns {
			if fn != nil {
				fn(apiMux)
			}
		}
	}
}

// Deps carries the collaborators the router needs. All fields are optional at
// this foundational stage so the router is mountable before later phases wire
// the database and API modules.
type Deps struct {
	// Cfg supplies the CORS allowlist and the SPA config-override values.
	Cfg config.Config

	// DB is used by the health-check. May be nil (reports database: true).
	DB Pinger

	// RegisterAPI attaches API route groups onto the /api subtree. May be nil
	// until the resource modules are wired (Phase 2+), in which case only the
	// health-check and SPA are served.
	RegisterAPI RegisterAPI

	// SupportedLanguages lists the Accept-Language tags the Language middleware
	// recognizes (e.g. i18n.Supported from the composition root). The router
	// stays decoupled from the translation catalogue package; nil disables
	// language resolution (every request defaults to "en").
	SupportedLanguages []string

	// MCP is the fully-wrapped MCP endpoint handler (auth + timezone fallback
	// applied by the composition root). Nil = endpoint not mounted.
	MCP http.Handler

	// OAuthServer serves the public OAuth discovery, registration, token and
	// app data deletion confirmation routes (its own handler sets CORS, so the
	// global CORS middleware is not applied). Nil = not mounted.
	OAuthServer http.Handler

	// SPA is the filesystem the SPA catch-all serves. In production it is the
	// SPA embedded in the binary (web.DistFS); it is a seam for tests to inject
	// a fixture FS. Nil falls back to the embedded build.
	SPA fs.FS

	// SPAVersion is the version string merged into the served econumo-config.js
	// as VERSION: the running binary's own version, resolved by the composition
	// root and never overridable, because the SPA compares it as a real version
	// (analytics $app_version, the update check). Empty is tolerated: VERSION is still emitted, as JSON null
	// (never happens in production — server.BuildAPI always resolves a
	// non-empty value).
	SPAVersion string

	// SPAVersionLabel is merged as VERSION_LABEL, the version text the UI
	// DISPLAYS (the ECONUMO_VERSION override, handy for relabelling a
	// demo/staging box). Empty falls back to SPAVersion, so the key is always
	// present with a resolved value and a plain instance shows its real
	// version.
	SPAVersionLabel string

	// SPAVersionRef is merged as VERSION_REF, the source revision of the
	// running build ("" when unknown). Dev builds all report VERSION "dev",
	// so the SPA keys its caches on VERSION plus VERSION_REF and a dev deploy
	// does not restore what an older build cached. Nothing compares it as a
	// version.
	SPAVersionRef string

	// SPAAnalytics is merged as PRODUCT_ANALYTICS: whether this build may send product
	// analytics (version.AnalyticsEnabled, stamped at link time). Always
	// emitted, so an unstamped build switches the SPA's analytics off.
	SPAAnalytics bool

	// MCPURL is merged into the served econumo-config.js as MCP_URL: the
	// address MCP clients connect to (authserver ResourceURL), or "" when the
	// OAuth server is disabled. Always emitted, so the SPA hides its
	// Connected apps UI instead of advertising an address that cannot work.
	MCPURL string

	// AppsEnabled is the OAuth server being enabled; with ECONUMO_APPS on it is
	// merged as APPS, with user install also on as APPS_USER_INSTALL, and with
	// ECONUMO_APPS_ALLOW_HTTP also on as APPS_ALLOW_HTTP.
	AppsEnabled bool

	// AppOrigins are the origins of embeddable apps, which get the CORS answer
	// of a configured ECONUMO_CORS_ALLOW_ORIGIN entry on /api/v1/. Nil = none.
	AppOrigins middleware.OriginSet

	// Activity receives the finished activity events of OAuth requests. Nil =
	// nothing is recorded.
	Activity activity.Sink

	// InstanceID is the per-deployment digest merged into the served
	// econumo-config.js as INSTANCE_ID (instance.ID, resolved by the
	// composition root against the migrated database). Empty (an unmigrated
	// database) is still emitted as "" — the key is always present — so the
	// SPA sends no instance.
	InstanceID string
}

// New builds the root http.Handler from deps.
func New(deps Deps) http.Handler {
	root := http.NewServeMux()

	// Global middleware chain applied to the server-side route groups
	// (internal + API). Order is outer -> inner: requestid -> accesslog ->
	// activity -> recover -> cors -> timezone -> language. (auth is added
	// per-group inside RegisterAPI by the user module — see package doc.)
	// AccessLog sits inside RequestID (so the request_id is in context) and
	// outside Recover (so it observes the 500 that Recover writes for a panic);
	// Activity sits between them for the same reason and reads the status from
	// AccessLog's writer.
	global := middleware.Chain(
		middleware.RequestID,
		middleware.AccessLog,
		middleware.Activity(deps.Activity),
		middleware.Recover,
		middleware.CORSWithApps(deps.Cfg.CORSAllowedOrigins, deps.AppOrigins),
		middleware.Timezone,
		middleware.Language(deps.SupportedLanguages),
	)

	// Health check. Registered directly on root; the GET /health pattern is more
	// specific than the SPA "/" catch-all, so ServeMux routes it here. Wrapped in
	// the global chain (recover + requestid + cors apply here too).
	root.Handle("GET /health", global(healthCheckHandler(deps.DB)))

	// API subtree. Modules register their concrete routes via RegisterAPI; the
	// router wraps the whole subtree in the global chain. Public vs
	// authenticated grouping happens inside RegisterAPI (the public group:
	// login/register/remind-password/reset-password + /api/doc + /api/doc.json;
	// the authenticated group: the rest, behind the auth middleware supplied by
	// the user module).
	apiMux := http.NewServeMux()
	if deps.RegisterAPI != nil {
		deps.RegisterAPI(apiMux)
	}
	var api http.Handler = apiMux
	// Referrals are reported only to billing: without ECONUMO_BILLING_URL the
	// cookie would be stored for nobody.
	if len(deps.Cfg.Affiliates) > 0 && deps.Cfg.BillingURL != "" {
		api = middleware.Affiliate(deps.Cfg.Affiliates)(apiMux)
	}
	root.Handle("/api/", global(api))

	// MCP endpoint. Mounted at the root (outside /api: JSON-RPC, not the REST
	// contract, so the apiparity machinery must not scan it) but inside the
	// same global chain.
	if deps.MCP != nil {
		root.Handle("/mcp", global(deps.MCP))
	}

	// OAuth authorization server. The patterns are listed here rather than
	// delegated to a prefix so /oauth/authorize stays with the SPA catch-all
	// (the consent page) and the rest of /.well-known/ keeps its 404.
	if deps.OAuthServer != nil {
		oauth := middleware.Chain(middleware.RequestID, middleware.AccessLog, middleware.Recover)(deps.OAuthServer)
		for _, p := range []string{
			"/.well-known/oauth-protected-resource",
			"/.well-known/oauth-protected-resource/mcp",
			"/.well-known/oauth-authorization-server",
			"/oauth/register",
			"/oauth/token",
			"/oauth/app-data-deletion",
			"/oauth/introspect",
		} {
			root.Handle(p, oauth)
		}
	}

	// SPA catch-all. Not wrapped in the API global chain (static assets do not
	// need request-id/cors/timezone); spa.Handler refuses /api and /_ paths so
	// it never shadows the server-side groups.
	// The served econumo-config.js is now generated ENTIRELY here — spa.Handler
	// writes this map verbatim, with no merge against the dist file — so every
	// key ships with a default, matching exactly what web/public/econumo-config.js
	// hard-codes for `pnpm dev` without a backend (no Go server in front of it;
	// see that file's header).
	// One rule: the backend value overwrites the default whenever it is present.
	allowCustomAPI := true
	if deps.Cfg.AllowCustomAPI != nil {
		allowCustomAPI = *deps.Cfg.AllowCustomAPI
	}
	liltagConfigURL := "/liltag-config.json"
	if deps.Cfg.LiltagConfigURL != "" {
		liltagConfigURL = deps.Cfg.LiltagConfigURL
	}
	// The dist default is the JS NUMBER 0, not the string "0" — LiltagCacheTTL
	// is a plain string field (a raw seconds value passed through to the SPA),
	// so an explicit override stays a JSON string while the untouched default
	// preserves the dist file's original type rather than tidying it to match.
	var liltagCacheTTL any = 0
	if deps.Cfg.LiltagCacheTTL != "" {
		liltagCacheTTL = deps.Cfg.LiltagCacheTTL
	}
	// The dist default is JS null. deps.SPAVersion is always non-empty in
	// production (server.BuildAPI resolves the binary version), so an empty
	// value here only happens when a caller builds Deps directly (tests).
	var version any
	if deps.SPAVersion != "" {
		version = deps.SPAVersion
	}
	versionLabel := version
	if deps.SPAVersionLabel != "" {
		versionLabel = deps.SPAVersionLabel
	}
	appMode, desktopMCPURL, desktopExecutable := "server", "", ""
	if deps.Cfg.Desktop() {
		appMode = "desktop"
		desktopMCPURL = "http://127.0.0.1:" + strings.TrimPrefix(deps.Cfg.Port, ":") + "/mcp"
		desktopExecutable = deps.Cfg.DesktopExecutable
	}
	accountKinds := make([]map[string]any, 0, len(model.AccountKinds()))
	for _, k := range model.AccountKinds() {
		accountKinds = append(accountKinds, map[string]any{"key": string(k.Key), "limit": k.TakesLimit})
	}
	overrides := map[string]any{
		"ACCOUNT_KINDS": accountKinds,
		// Whether an AI provider is configured for the client integration.
		"AI_ENABLED":            deps.Cfg.AIEnabled,
		"AI_DECISIONS_ENABLED":  deps.Cfg.AIDecisionsEnabled,
		"AI_STATEMENTS_ENABLED": deps.Cfg.AIStatementsEnabled,
		"ALLOW_REGISTRATION":    deps.Cfg.AllowRegistration,
		"PASSWORD_LOGIN":        !deps.Cfg.PasswordLoginDisabled,
		// The SPA posts feedback straight to the econumo.com collector, so a
		// self-hosting admin can hide the form.
		"FEEDBACK": !deps.Cfg.FeedbackDisabled,
		// The SPA hides SimpleFIN while it is off; the server does not mount
		// its routes.
		"IMPORT_SIMPLEFIN": !deps.Cfg.SimpleFINDisabled,
		// Desktop mode has no network address an iPhone could post to.
		"IMPORT_APPLE_WALLET": !deps.Cfg.AppleWalletDisabled,
		"APP_MODE":            appMode,
		"APPS":                deps.AppsEnabled && !deps.Cfg.AppsDisabled,
		"APPS_USER_INSTALL":   deps.AppsEnabled && !deps.Cfg.AppsDisabled && !deps.Cfg.AppsUserInstallDisabled,
		"APPS_ALLOW_HTTP":     deps.AppsEnabled && !deps.Cfg.AppsDisabled && !deps.Cfg.AppsUserInstallDisabled && deps.Cfg.AppsAllowHTTP,
		// The desktop app's own loopback MCP endpoint (the OAuth server's
		// MCP_URL stays empty there) and the binary path MCP clients launch.
		"DESKTOP_MCP_URL":    desktopMCPURL,
		"DESKTOP_EXECUTABLE": desktopExecutable,
		// Present even when empty: the backend decides whether create-billing-link
		// works, so an empty value must switch the SPA's billing UI off rather than
		// leave a stale default pointing at a portal the server will not mint for.
		"BILLING_URL": deps.Cfg.BillingURL,
		// The sign-in notice after "Delete my data" says when the data goes; 0 is
		// an operator deleting by hand (user:delete).
		"USER_DELETION_DAYS": deps.Cfg.UserDeletionDays,
		// Settings › Currencies names the source: the ECB's terms ask that its
		// reproduced rates cite it. "" = this server downloads no rates.
		"RATES_PROVIDER":    deps.Cfg.RatesProvider(),
		"MCP_URL":           deps.MCPURL,
		"ALLOW_CUSTOM_API":  allowCustomAPI,
		"LILTAG_CONFIG_URL": liltagConfigURL,
		"LILTAG_CACHE_TTL":  liltagCacheTTL,
		// Empty on a database that has not been migrated yet, in which case
		// the SPA sends no instance identifier — matching the dist default.
		"INSTANCE_ID":   deps.InstanceID,
		"VERSION":       version,
		"VERSION_LABEL": versionLabel,
		"VERSION_REF":   deps.SPAVersionRef,
		// Not ANALYTICS: that key belonged to the deprecated ECONUMO_ANALYTICS
		// and stays absent.
		"PRODUCT_ANALYTICS": deps.SPAAnalytics,
		// The matcher thresholds the import queue uses client-side to group
		// cross-provider duplicates. Stage 2 ships one provider, so the SPA only
		// types the key today; serving the value now means stage 3 needs no
		// server change.
		"IMPORT_MATCHER": map[string]int{
			"matchDays":       deps.Cfg.ImportMatchDays,
			"tipDays":         deps.Cfg.ImportTipDays,
			"tipTolerancePct": deps.Cfg.ImportTipTolerancePct,
			"tokenMinLength":  deps.Cfg.ImportTokenMinLength,
		},
	}
	if deps.Cfg.Desktop() {
		overrides["DESKTOP_CHANNEL"] = deps.Cfg.DesktopChannel
	}
	// The SPA is always embedded in the binary; deps.SPA is the injection seam
	// for tests. A nil value falls back to the embedded FS.
	spaFS := deps.SPA
	if spaFS == nil {
		spaFS, _ = web.DistFS()
	}
	root.Handle("/", spa.Handler(spaFS, overrides))

	// Browser-hardening headers wrap the WHOLE tree — including the SPA catch-all,
	// which the per-subtree global chain deliberately skips — so the served HTML
	// carries them too (framing/clickjacking protection matters most there).
	// Compression wraps the whole tree for the same reason: the SPA bundle
	// gains from it as much as the API.
	// The client IP too: the rate limiter reads it on every tree (API, MCP OAuth).
	return middleware.SecurityHeaders(middleware.Compress(middleware.ClientIP(deps.Cfg.ClientIPHeader, deps.Cfg.ClientIPTrustedProxies)(root)))
}

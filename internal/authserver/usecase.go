package authserver

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/port"
	"github.com/econumo/econumo/internal/shared/vo"
)

const (
	Scope           = "mcp"
	ScopeRead       = "read"
	CodeTTL         = 2 * time.Minute
	AccessTokenTTL  = time.Hour
	GrantIdleTTL    = 90 * 24 * time.Hour
	RefreshGrace    = 60 * time.Second
	UnusedClientTTL = 30 * 24 * time.Hour
	// MaxUnusedClients bounds what anonymous registration can store, about 20 MB at
	// the metadata limits. The oldest make room rather than the endpoint refusing, so
	// a flood cannot lock out a client that is about to be approved.
	MaxUnusedClients = 1000
	// MaxGlobalGrantsPerUser bounds one user's live connections to one global
	// app, which approve and exchange could otherwise add without limit.
	MaxGlobalGrantsPerUser = 10
	DeadRetention          = 30 * 24 * time.Hour
	HousekeepingInterval   = 10 * time.Minute
)

type Service struct {
	repo    Repository
	creds   Credentials
	tx      port.TxRunner
	clock   port.Clock
	limiter Limiter
	issuer  string
	// issuerKey is the issuer as a manifest's issuers list it.
	issuerKey string
	fetcher   ManifestFetcher
	order     AppOrderStore
	// placer is nil in bare test services, where no app stands in a folder.
	placer AppPlacer
	// userInstall lets users install apps by their address (ECONUMO_APPS_USER_INSTALL).
	userInstall bool
	// appsDisabled is ECONUMO_APPS off: every embeddable client is inert.
	appsDisabled bool
	// allowHTTP is ECONUMO_APPS_ALLOW_HTTP: an app installed by address may use
	// plain http and a private or loopback address.
	allowHTTP bool
	// originsChanged tells this process's CORS origin set to reload.
	originsChanged func()

	// notifications is nil in bare test services, where no app notification exists.
	notifications AppNotifications

	appAI AppAI
	// aiMu makes an app AI charge one step: the minute reservation a day
	// refusal gives back must still be the newest of its key.
	aiMu           sync.Mutex
	askDeadline    time.Duration
	decideDeadline time.Duration

	hkMu   sync.Mutex
	hkLast time.Time

	deletionWake chan struct{}
}

// A nil limiter disables rate limiting. The server is enabled only for an
// https issuer (plain http only on a loopback host), because refresh tokens,
// client secrets and bearer tokens would otherwise cross the network in the
// clear, and only for an origin with no path; any other appURL leaves it
// disabled.
func NewService(repo Repository, creds Credentials, tx port.TxRunner, clock port.Clock, limiter Limiter, appURL string) *Service {
	issuer := secureIssuer(appURL)
	key, _ := model.CanonicalIssuer(issuer)
	return &Service{repo: repo, creds: creds, tx: tx, clock: clock, limiter: limiter, issuer: issuer, issuerKey: key,
		askDeadline: AskAIDeadline, decideDeadline: DecideAIDeadline, deletionWake: make(chan struct{}, 1)}
}

func secureIssuer(appURL string) string {
	u, err := url.Parse(strings.TrimSpace(appURL))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return ""
	}
	// Discovery, /mcp and every OAuth route are served from the root, so an
	// issuer with a path could not publish its own metadata (RFC 8414).
	if p := u.EscapedPath(); p != "" && p != "/" {
		return ""
	}
	if strings.HasSuffix(u.Host, ":") {
		return ""
	}
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	if scheme != "https" && !(scheme == "http" && isLoopbackHost(strings.ToLower(u.Hostname()))) {
		return ""
	}
	return scheme + "://" + host
}

func (s *Service) SetUserInstall(enabled bool) { s.userInstall = enabled }

func (s *Service) SetAppsEnabled(enabled bool) { s.appsDisabled = !enabled }

func (s *Service) SetAppsAllowHTTP(enabled bool) { s.allowHTTP = enabled }

// inert is any app while ECONUMO_APPS is off, an app installed by address
// while ECONUMO_APPS_USER_INSTALL is off, and one installed by an http, local
// or private address while ECONUMO_APPS_ALLOW_HTTP is off: it is kept but
// neither listed, opened, refreshed nor admitted, so turning the switch back
// on restores it.
func (s *Service) inert(c *model.OAuthClient) bool {
	return c.App != nil && s.inertApp(c.IsGlobal, c.App.Origin)
}

// excluded is an app whose manifest lists issuers without this server: it
// stays listed, but is neither approved, opened nor admitted, and its stored
// rows are kept for a manifest that lists the server again.
func (s *Service) excluded(c *model.OAuthClient) bool {
	return c.App != nil && !c.App.Manifest.AllowsIssuer(s.issuerKey)
}

func (s *Service) inertApp(global bool, origin string) bool {
	if s.appsDisabled {
		return true
	}
	return !global && (!s.userInstall || !s.allowHTTP && model.AppOriginNeedsHTTPAllowance(origin))
}

// userFetchPolicy is the fetch of an address a user gave.
func (s *Service) userFetchPolicy() FetchPolicy {
	return FetchPolicy{AllowPrivate: s.allowHTTP, AllowHTTP: s.allowHTTP}
}

var globalFetchPolicy = FetchPolicy{AllowPrivate: true}

func (s *Service) normalizeUserOrigin(raw string) (string, error) {
	if s.allowHTTP {
		return model.NormalizeAppOriginAllowingHTTP(raw)
	}
	return model.NormalizeAppOrigin(raw)
}

// userURLFieldError answers what the request's Validate left to the service
// for an address that needs ECONUMO_APPS_ALLOW_HTTP: the address error while
// the switch is off, else the grant error. Preview has no grant (checkGrant
// false).
func (s *Service) userURLFieldError(key, raw string, checkGrant bool, permissions, grant []string) error {
	if !s.allowHTTP {
		return model.AppURLFieldError(key, raw)
	}
	if checkGrant {
		return model.AppGrantFieldError(permissions, grant)
	}
	return nil
}
func (s *Service) SetAppOrderStore(st AppOrderStore) { s.order = st }

func (s *Service) SetAppPlacer(p AppPlacer) { s.placer = p }

func (s *Service) SetAppNotifications(p AppNotifications) { s.notifications = p }

// dropAppNotifications runs before every statement that removes or changes an
// approval: the notifications cascade from the install, and the cascade would
// lock them before their deliveries, against the lock order.
func (s *Service) dropAppNotifications(ctx context.Context, clientID vo.Id, userID *vo.Id) error {
	if s.notifications == nil {
		return nil
	}
	return s.notifications.DeleteForClient(ctx, clientID, userID)
}

func (s *Service) Enabled() bool       { return s.issuer != "" }
func (s *Service) Issuer() string      { return s.issuer }
func (s *Service) ResourceURL() string { return s.issuer + "/mcp" }

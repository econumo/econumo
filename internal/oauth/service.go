package oauth

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/port"
)

// sweepInterval throttles the expired-row sweep in sweepExpired.
const sweepInterval = time.Minute

type Service struct {
	providers         []Provider
	byID              map[string]Provider
	users             Users
	identities        Identities
	states            States
	handoffs          Handoffs
	tx                port.TxRunner
	clock             port.Clock
	limiter           AttemptLimiter
	appURL            string
	issuer            string // canonical origin of appURL, the loopback return's iss
	allowRegistration bool
	notifier          Notifier
	sealer            TokenSealer
	revoker           TokenRevoker
	after             AfterCommitter
	// Zero value = password sign-in enabled, matching ECONUMO_PASSWORD_LOGIN's default.
	passwordLoginDisabled bool

	lastSweep atomic.Int64 // unix seconds of the last expired-row sweep
}

func NewService(providers []Provider, users Users, identities Identities, states States, handoffs Handoffs,
	tx port.TxRunner, clock port.Clock, limiter AttemptLimiter, appURL string, allowRegistration bool) *Service {
	byID := map[string]Provider{}
	for _, p := range providers {
		byID[p.Client.Issuer().ID] = p
	}
	return &Service{providers: providers, byID: byID, users: users, identities: identities, states: states,
		handoffs: handoffs, tx: tx, clock: clock, limiter: limiter, appURL: strings.TrimSuffix(appURL, "/"),
		issuer: canonicalOrigin(appURL), allowRegistration: allowRegistration}
}

// canonicalOrigin is lowercase scheme://host[:port] with the default port
// dropped, the same rule the desktop shell applies before comparing iss.
func canonicalOrigin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimSuffix(raw, "/"))
	}
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host
}

// DisablePasswordLogin mirrors ECONUMO_PASSWORD_LOGIN=false: a stored password
// is then no way back into the account, so it stops counting as a sign-in
// method when an unlink would remove the last identity.
func (s *Service) DisablePasswordLogin() { s.passwordLoginDisabled = true }

// SetNotifier installs the account-owner notification adapter after
// construction (the composition root wires it over the user + mailer
// features, which would otherwise widen NewService's signature). A nil
// notifier (the zero value) leaves auto-link notification disabled.
func (s *Service) SetNotifier(n Notifier) { s.notifier = n }

// sweepExpired purges expired states and handoffs at most once per
// sweepInterval per process: start-login is anonymous, and three write
// statements per click (two almost-always-empty DELETEs plus the insert)
// contend with real user writes on SQLite's single writer.
func (s *Service) sweepExpired(ctx context.Context, now time.Time) error {
	last := s.lastSweep.Load()
	if now.Unix()-last < int64(sweepInterval/time.Second) || !s.lastSweep.CompareAndSwap(last, now.Unix()) {
		return nil
	}
	if _, err := s.states.DeleteExpired(ctx, now); err != nil {
		return err
	}
	_, err := s.handoffs.DeleteExpired(ctx, now)
	return err
}

// allowStart guards the optional limiter, mirroring the user feature's pattern.
func (s *Service) allowStart(ctx context.Context) error {
	if s.limiter == nil {
		return nil
	}
	return s.limiter.Allow(ctx, RateScopeOAuthStart, "")
}

func (s *Service) ListProviders() []model.ProviderItem {
	out := make([]model.ProviderItem, 0, len(s.providers))
	for _, p := range s.providers {
		out = append(out, model.ProviderItem{Id: p.Client.Issuer().ID, Name: p.Name})
	}
	return out
}

func (s *Service) provider(id string) (Provider, error) {
	p, ok := s.byID[id]
	if !ok {
		return Provider{}, &errs.ValidationError{Msg: "Sign-in provider is not configured", MsgCode: errs.CodeOAuthProviderNotConfigured}
	}
	return p, nil
}

// providerName is the display name for an email or a message. A handoff can
// outlive its slot being removed from the configuration, so an unknown id
// falls back to the id itself rather than to an empty name.
func (s *Service) providerName(id string) string {
	if p, ok := s.byID[id]; ok {
		return p.Name
	}
	return id
}

// RedirectURI is the one URL an operator registers per provider.
func (s *Service) RedirectURI(provider string) string {
	return s.appURL + "/api/v1/oauth/callback-" + provider
}

// EndSessionURL implements the user feature's LogoutURLBuilder port.
func (s *Service) EndSessionURL(ctx context.Context, provider, idToken string) (string, error) {
	p, ok := s.byID[provider]
	if !ok {
		return "", nil
	}
	return p.Client.EndSessionURL(ctx, idToken, s.appURL+"/login")
}

// redirect targets (spec §6.3)

func (s *Service) successURL(st *model.OAuthState, handoff string) string {
	if st.Client == model.OAuthClientDesktop {
		return s.loopbackURL(st, url.Values{"kind": {model.OAuthHandoffKindLogin}, "code": {handoff}})
	}
	return s.appURL + "/oauth/callback#handoff=" + url.QueryEscape(handoff)
}

// linkPendingURL sends the browser back to Settings carrying the one-shot code
// for the identity write the callback deferred (spec §6.5). Like the sign-in
// handoff it rides in the fragment on the web, so it never reaches a server log
// or a Referer header.
func (s *Service) linkPendingURL(st *model.OAuthState, code string) string {
	if st.Client == model.OAuthClientDesktop {
		return s.loopbackURL(st, url.Values{"kind": {model.OAuthHandoffKindLink}, "code": {code}})
	}
	return s.appURL + "/settings/profile/linked-accounts#linkHandoff=" + url.QueryEscape(code)
}

// errorURLFor reports the failure on the surface the flow started from: a link
// started in Settings lands back there, not on the login page (where a
// signed-in user would see nothing), and a desktop flow on the app's listener.
func (s *Service) errorURLFor(st *model.OAuthState, code string) string {
	if st.Client == model.OAuthClientDesktop {
		return s.loopbackURL(st, url.Values{"kind": {"error"}, "error": {code}, "intent": {st.Intent}})
	}
	if st.Intent != model.OAuthIntentLink {
		return s.errorURL(code)
	}
	return s.appURL + "/settings/profile/linked-accounts?oauthError=" + url.QueryEscape(code)
}

func (s *Service) errorURL(code string) string {
	return s.appURL + "/login?oauthError=" + url.QueryEscape(code)
}

// loopbackURL hands a desktop flow's result to the app's 127.0.0.1 listener.
// Only the one-shot code goes there: the session is minted by the app's own
// exchange, which also presents the flow secret the listener never sees.
func (s *Service) loopbackURL(st *model.OAuthState, v url.Values) string {
	v.Set("nonce", st.ReturnNonce)
	v.Set("iss", s.issuer)
	return "http://127.0.0.1:" + strconv.Itoa(st.ReturnPort) + "/econumo-signin#" + v.Encode()
}

func logWarn(ctx context.Context, msg string, err error, attrs ...any) {
	slog.WarnContext(ctx, msg, append([]any{"err", err.Error()}, attrs...)...)
}

// Package config loads runtime configuration from environment variables. All
// loading is plain stdlib (os.Getenv) — no third-party config library.
package config

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/econumo/econumo/internal/model"
)

// Config is the fully-resolved application configuration.
type Config struct {
	// Mode is ECONUMO_MODE: ModeServer (default) or ModeDesktop, the
	// single-user local app (see ApplyDesktopMode).
	Mode string
	// AppleWalletDisabled has no environment variable: desktop mode sets it
	// because Apple Wallet pushes need a server reachable from the phone.
	AppleWalletDisabled bool
	// DesktopExecutable is set by cmd/desktop, never from the environment.
	DesktopExecutable string
	// DesktopChannel is set by cmd/desktop from the build stamp, never from the environment.
	DesktopChannel string
	// DesktopKey is set by cmd/desktop per launch, never from the environment.
	DesktopKey string

	// Database
	DatabaseURL    string // DSN passed to the selected Backend; its scheme picks the engine
	DatabaseDriver string // "sqlite" | "postgresql" — DERIVED from DatabaseURL's scheme

	// Econumo behavior
	CurrencyBase      string // resolved from ECONUMO_CURRENCY_DSN / ECONUMO_CURRENCY_BASE, default "USD"
	AutoConnect       bool   // ECONUMO_AUTO_CONNECT: every new user is connected to every active user
	AllowRegistration bool   // ECONUMO_ALLOW_REGISTRATION: self-service sign-up (password and provider); with password login disabled it governs provider sign-up only
	// PasswordLoginDisabled is ECONUMO_PASSWORD_LOGIN=false: no email+password
	// sign-in, registration or recovery. Inverted so a zero Config keeps passwords on.
	PasswordLoginDisabled bool
	DataSalt              string // ECONUMO_DATA_SALT. DEPRECATED and IGNORED by the API/repositories (they run salt-free); consumed only by the data:remove-salt migration to decrypt existing data. Unset it after migrating.
	SQLiteBusyTimeout     int
	CheckUpdates          bool // ECONUMO_CHECK_UPDATES: poll econumo.com for the latest release (default true)
	// Analytics is ECONUMO_ANALYTICS: DEPRECATED. It no longer gates anything at
	// runtime — the per-user preference does — and no longer seeds new users
	// either (they always start opted in). It reaches the app through exactly
	// one path: the CLI reads it to seed the one-time
	// migration:seed-analytics-option backfill for users predating the option.
	Analytics                  bool
	TrialDays                  int      // ECONUMO_TRIAL: length in days of the trial granted to a new self-service registration; 0 (default, also "none"/empty) grants no trial, i.e. permanent full access
	EmailVerification          bool     // ECONUMO_EMAIL_VERIFICATION: unverified users must confirm an emailed code at login (default false)
	CurrencyUpdateIntervalDays int      // ECONUMO_CURRENCY_DSN interval / ECONUMO_CURRENCY_UPDATE_INTERVAL: days between in-process rate refreshes; 1 (default); 0 = off
	InactiveUserMonths         int      // ECONUMO_INACTIVE_USER_MONTHS: default 30-day months without activity before a user is marked for deletion; 0 (default) = never
	UserDeletionDays           int      // ECONUMO_USER_DELETION_DAYS: days from the mark to deleting the user's data; 0 (default) = never automatically
	InactiveUserExclude        []string // ECONUMO_INACTIVE_USER_EXCLUDE: normalized emails or `*` patterns the inactivity job never marks

	// SimpleFINDisabled is ECONUMO_IMPORT_SIMPLEFIN (default true) inverted, so a
	// zero Config in tests keeps SimpleFIN on. Apple Wallet import, import
	// rules, the queue and run history are always on.
	SimpleFINDisabled bool
	// AppsDisabled is ECONUMO_APPS (default false) inverted, so a zero Config in
	// tests and apiparity keeps embedded apps on.
	AppsDisabled bool
	// AppsUserInstallDisabled is ECONUMO_APPS_USER_INSTALL (default false) inverted, so a zero
	// Config in tests lets users install apps by their address.
	AppsUserInstallDisabled bool
	// AppsAllowHTTP is ECONUMO_APPS_ALLOW_HTTP: an app installed by address
	// may use plain http and a private or loopback address.
	AppsAllowHTTP bool
	// FeedbackDisabled is ECONUMO_FEEDBACK (default true) inverted, so a zero
	// Config in tests keeps the in-app feedback form on.
	FeedbackDisabled      bool
	ImportMatchDays       int // ECONUMO_IMPORT_MATCH_DAYS: ± window for the same-amount import adopt (default 3, 0-31)
	ImportTipDays         int // ECONUMO_IMPORT_TIP_DAYS: how many days after a tap a bank record may post (default 5, 0-31)
	ImportTipTolerancePct int // ECONUMO_IMPORT_TIP_TOLERANCE: percent of the tap amount a posted amount may differ by (default 20, 0-100)
	ImportTokenMinLength  int // ECONUMO_IMPORT_TOKEN_MIN_LENGTH: shortest merchant token that must be contained (default 3, 1-16)
	// ImportAllowPrivateHosts is ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS: let the
	// bridge client reach loopback/private/link-local addresses. Off by
	// default — the bridge URL is user-supplied, so the guard is what stops
	// the server being used to probe its own network. A self-hosted bridge on
	// a LAN needs it on.
	ImportAllowPrivateHosts bool
	ImportBridges           []model.ImportBridge // ECONUMO_IMPORT_BRIDGES: operator-named bridges, in setting order

	// Admin listener for the payment portal. Both empty on a self-hosted
	// instance, so the listener never opens and its routes exist on no mux.
	AdminPort  string                  // ECONUMO_ADMIN_PORT
	AdminToken string                  // ECONUMO_ADMIN_TOKEN: bearer credential AND handoff HMAC key
	BillingURL string                  // ECONUMO_BILLING_URL: payment portal; empty disables billing
	Affiliates []model.AffiliateCookie // ECONUMO_AFFILIATES: program:cookie pairs, in priority order; captured on new accounts only together with BillingURL
	AppURL     string                  // ECONUMO_URL: this instance's public URL; when set, appended as a link to every email

	Notify Notify // ECONUMO_NOTIFY_TELEGRAM_TOKEN, ECONUMO_NOTIFY_WEBPUSH_KEY; zero = Inbox only
	// NotifyCheckInterval is ECONUMO_NOTIFY_CHECK_INTERVAL, how often the worker
	// re-checks every user's accounts; zero (a hand-built Config) means the default.
	NotifyCheckInterval time.Duration

	// OAuth / OIDC provider slots (see docs/superpowers/specs/2026-09-07-oauth-login-design.md §3).
	// A slot is enabled when every required variable is set; a partial slot fails at boot.
	OAuthGoogleClientID     string   // ECONUMO_OAUTH_GOOGLE_CLIENT_ID
	OAuthGoogleClientSecret string   // ECONUMO_OAUTH_GOOGLE_CLIENT_SECRET
	OAuthAppleClientID      string   // ECONUMO_OAUTH_APPLE_CLIENT_ID (the Services ID)
	OAuthAppleTeamID        string   // ECONUMO_OAUTH_APPLE_TEAM_ID
	OAuthAppleKeyID         string   // ECONUMO_OAUTH_APPLE_KEY_ID
	OAuthApplePrivateKey    string   // contents of the .p8 file named by ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE
	OAuthAppleTokenKey      []byte   // ECONUMO_OAUTH_APPLE_TOKEN_KEY (32 bytes); nil = Apple tokens are not kept, so not revoked
	OIDCIssuerURL           string   // ECONUMO_OIDC_ISSUER_URL
	OIDCClientID            string   // ECONUMO_OIDC_CLIENT_ID
	OIDCClientSecret        string   // ECONUMO_OIDC_CLIENT_SECRET
	OIDCName                string   // ECONUMO_OIDC_NAME: button label, default "SSO"
	OIDCScopes              []string // ECONUMO_OIDC_SCOPES: default openid profile email; must contain openid
	OIDCTrustEmail          bool     // ECONUMO_OIDC_TRUST_EMAIL: treat the issuer's email claim as verified (default false)

	// Auth brute-force protection (see the 2026-07-09 auth-rate-limiting spec).
	// Counts are attempts per key per RateLimitWindow; 0 disables a check.
	RateLimitLogin               int            // ECONUMO_RATE_LIMIT_LOGIN: failed logins per username
	RateLimitReset               int            // ECONUMO_RATE_LIMIT_RESET: failed reset attempts per username
	RateLimitRemind              int            // ECONUMO_RATE_LIMIT_REMIND: remind requests per username
	RateLimitRegister            int            // ECONUMO_RATE_LIMIT_REGISTER: register attempts per email
	RateLimitAccept              int            // ECONUMO_RATE_LIMIT_ACCEPT_INVITE: accept-invite attempts per user (short-code brute-force guard)
	RateLimitVerifyEmail         int            // ECONUMO_RATE_LIMIT_VERIFY_EMAIL: verification-code emails per username (every send counts)
	RateLimitConfirmEmail        int            // ECONUMO_RATE_LIMIT_CONFIRM_EMAIL: failed confirm-email attempts per username
	RateLimitRequestEmailChange  int            // ECONUMO_RATE_LIMIT_REQUEST_EMAIL_CHANGE: change-email code sends per user (every send counts)
	RateLimitConfirmEmailChange  int            // ECONUMO_RATE_LIMIT_CONFIRM_EMAIL_CHANGE: failed confirm-email-change attempts per user
	RateLimitIngest              int            // ECONUMO_RATE_LIMIT_INGEST: ingest pushes per user (every request counts)
	RateLimitClaimSetupToken     int            // ECONUMO_RATE_LIMIT_CLAIM_SETUP_TOKEN: setup-token claims per user across SimpleFIN and every bridge (every request counts)
	RateLimitSync                int            // ECONUMO_RATE_LIMIT_SYNC: pull syncs per user (every request counts)
	RateLimitBridgeStart         int            // ECONUMO_RATE_LIMIT_BRIDGE_START: sign-ins and syncs begun at a bridge per user
	RateLimitBridgeAnswer        int            // ECONUMO_RATE_LIMIT_BRIDGE_ANSWER: passwords and codes sent to a bridge per user
	RateLimitBridgeSearch        int            // ECONUMO_RATE_LIMIT_BRIDGE_SEARCH: bank searches passed to bridges per user
	RateLimitPreviewRule         int            // ECONUMO_RATE_LIMIT_PREVIEW_RULE: rule previews per user (fired from a typing debounce; every request counts)
	RateLimitRequestUserDeletion int            // ECONUMO_RATE_LIMIT_REQUEST_USER_DELETION: account-deletion code sends per user (every send counts)
	RateLimitConfirmUserDeletion int            // ECONUMO_RATE_LIMIT_CONFIRM_USER_DELETION: failed account-deletion confirmations per user
	RateLimitWindow              time.Duration  // ECONUMO_RATE_LIMIT_WINDOW: sliding window (Go duration)
	RateLimitIP                  int            // ECONUMO_RATE_LIMIT_IP: per-endpoint cap per minute per client IP
	RateLimitApp                 int            // ECONUMO_RATE_LIMIT_APP: requests per minute per OAuth grant; 0 = off
	ClientIPHeader               string         // ECONUMO_CLIENT_IP_HEADER: header trusted proxies put the client IP in
	ClientIPTrustedProxies       []netip.Prefix // ECONUMO_CLIENT_IP_TRUSTED_PROXIES: peers whose header is believed

	// Mail — all DERIVED from MAILER_DSN, whose scheme selects the transport
	// (empty/console/log -> console to stdout; resend://<key> -> Resend;
	// smtp:// / smtps:// -> an SMTP relay).
	MailerDSN    string // raw MAILER_DSN, kept for reference/logging
	MailProvider string // "console" | "resend" | "smtp"
	MailAPIKey   string // transport credential (the Resend API key)
	MailFrom     string // from query param
	MailReplyTo  string // reply_to query param

	MailSMTPHost        string
	MailSMTPPort        string // empty = the scheme's default (587 / 465)
	MailSMTPUsername    string
	MailSMTPPassword    string
	MailSMTPImplicitTLS bool // smtps://
	MailSMTPInsecure    bool // ?insecure=true: plaintext allowed, certificate unverified

	// AI — DERIVED from ECONUMO_AI_DSN (see ParseAIDSN). AIEnabled means
	// completions are configured and is advertised as AI_ENABLED in
	// econumo-config.js; AIDecisionsEnabled means decisions are.
	AIDSN              string
	AIEnabled          bool
	AIDecisionsEnabled bool
	// AIStatementsEnabled: statement files are read with a model through a
	// dialect that accepts file parts (openrouter://, econumo://).
	AIStatementsEnabled bool
	AIDialect           string // AIDialectOpenRouter | AIDialectEconumo | AIDialectOpenAI | AIDialectAnthropic, from the DSN scheme
	AIChatURL           string // full completion URL (plain http for loopback hosts or ?insecure=true)
	AIDecisionsURL      string // full decisions URL; empty for the deprecated schemes
	AIAPIKey            string
	AIModel             string
	AIDecisionModel     string
	AIJSON              bool // json=: send each call's reply schema (default on for openrouter:// and econumo://)

	// HTTP
	Port               string   // PORT: HTTP listen port ("8181" or ":8181"); required, no default
	CORSAllowedOrigins []string // ECONUMO_CORS_ALLOW_ORIGIN: comma-separated allowlist; empty = same-domain only; "*" = allow all

	// Logging
	LogLevel string // ECONUMO_LOG_LEVEL: base slog level (debug|info|warn|error); default "info". Raised to DEBUG by -v/-vv/-vvv.

	// Integrations
	OpenExchangeRatesToken string
	// The rates provider resolved from ECONUMO_CURRENCY_DSN, or Open Exchange
	// Rates while OPEN_EXCHANGE_RATES_TOKEN is set. An empty provider (a zero
	// Config in tests) means Open Exchange Rates with OpenExchangeRatesToken.
	CurrencyProvider    string
	CurrencyProviderURL string
	CurrencyAPIKey      string // never logged

	// SPA config overrides merged into the served econumo-config.js (the SPA
	// itself is always embedded in the binary; only these config values reach
	// the frontend from the environment). Each key mirrors a window.econumoConfig
	// key under the ECONUMO_<KEY> name; an empty string / nil pointer leaves the
	// embedded default in place (the backend value wins only when present).
	AllowCustomAPI  *bool  // ECONUMO_ALLOW_CUSTOM_API
	LiltagConfigURL string // ECONUMO_LILTAG_CONFIG_URL: URL the SPA loads liltag config from (empty = embedded liltag-config.json)
	LiltagCacheTTL  string // ECONUMO_LILTAG_CACHE_TTL: liltag config cache TTL in seconds (empty = embedded default)
	Version         string // ECONUMO_VERSION: the version label the UI DISPLAYS (empty = the binary's build version); never the version the SPA compares
}

// isLoopbackHost reports whether a URL hostname is loopback ("localhost" or a
// loopback IP), the only hosts allowed to use plain http for the billing URL.
func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (c Config) OAuthGoogleEnabled() bool { return c.OAuthGoogleClientID != "" }
func (c Config) OAuthAppleEnabled() bool  { return c.OAuthAppleClientID != "" }
func (c Config) OIDCEnabled() bool        { return c.OIDCIssuerURL != "" }
func (c Config) OAuthEnabled() bool {
	return c.OAuthGoogleEnabled() || c.OAuthAppleEnabled() || c.OIDCEnabled()
}

// Load reads and validates configuration from the environment.
func Load() (Config, error) {
	c := Config{
		DatabaseURL:            os.Getenv("DATABASE_URL"),
		AllowRegistration:      getBool("ECONUMO_ALLOW_REGISTRATION", false),
		MailerDSN:              os.Getenv("MAILER_DSN"),
		DataSalt:               os.Getenv("ECONUMO_DATA_SALT"),
		SQLiteBusyTimeout:      getInt("SQLITE_BUSY_TIMEOUT", 0),
		CheckUpdates:           getBool("ECONUMO_CHECK_UPDATES", true),
		Port:                   os.Getenv("PORT"),
		CORSAllowedOrigins:     getStringList("ECONUMO_CORS_ALLOW_ORIGIN", nil),
		LogLevel:               getEnv("ECONUMO_LOG_LEVEL", "info"),
		OpenExchangeRatesToken: os.Getenv("OPEN_EXCHANGE_RATES_TOKEN"),
		LiltagConfigURL:        os.Getenv("ECONUMO_LILTAG_CONFIG_URL"),
		LiltagCacheTTL:         os.Getenv("ECONUMO_LILTAG_CACHE_TTL"),
		Version:                os.Getenv("ECONUMO_VERSION"),
	}

	if c.DatabaseURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	// The database engine is derived from the URL scheme — the URL is the single
	// source of truth, so there is no separate DATABASE_DRIVER to drift from it.
	driver, err := driverFromURL(c.DatabaseURL)
	if err != nil {
		return Config{}, err
	}
	c.DatabaseDriver = driver
	if err := loadMode(&c); err != nil {
		return Config{}, err
	}

	// The mail transport is likewise derived from a single scheme-prefixed DSN.
	// An empty MAILER_DSN is valid (the console transport), so this only errors on
	// a malformed/unsupported DSN — surfacing the typo at boot, like DATABASE_URL.
	md, err := parseMailerDSN(c.MailerDSN)
	if err != nil {
		return Config{}, err
	}
	c.MailProvider, c.MailAPIKey, c.MailFrom, c.MailReplyTo = md.provider, md.apiKey, md.from, md.replyTo
	c.MailSMTPHost, c.MailSMTPPort = md.smtpHost, md.smtpPort
	c.MailSMTPUsername, c.MailSMTPPassword = md.smtpUsername, md.smtpPassword
	c.MailSMTPImplicitTLS, c.MailSMTPInsecure = md.smtpImplicitTLS, md.smtpInsecure

	// The completion endpoint is a scheme-prefixed DSN for the same reason:
	// one variable turns the feature on and carries every part of it.
	c.AIDSN = getEnv("ECONUMO_AI_DSN", "")
	aiDSN, err := ParseAIDSN(c.AIDSN)
	if err != nil {
		return Config{}, err
	}
	c.AIDialect, c.AIChatURL, c.AIDecisionsURL = aiDSN.Dialect, aiDSN.ChatURL, aiDSN.DecisionsURL
	c.AIAPIKey, c.AIModel, c.AIDecisionModel, c.AIJSON = aiDSN.APIKey, aiDSN.Model, aiDSN.DecisionModel, aiDSN.JSONSchema
	c.AIEnabled, c.AIDecisionsEnabled = c.AIModel != "", c.AIDecisionModel != ""
	c.AIStatementsEnabled = c.AIEnabled && (c.AIDialect == AIDialectOpenRouter || c.AIDialect == AIDialectEconumo)
	if c.AIDialect == AIDialectOpenAI || c.AIDialect == AIDialectAnthropic {
		slog.Warn("ai dsn scheme is deprecated", "scheme", c.AIDialect)
	}

	currencyBase := strings.TrimSpace(os.Getenv("ECONUMO_CURRENCY_BASE"))
	provider, providerURL, apiKey, base, warn, err := resolveCurrencyProvider(
		c.OpenExchangeRatesToken, os.Getenv("ECONUMO_CURRENCY_DSN"), currencyBase, currencyBase != "")
	if err != nil {
		return Config{}, err
	}
	if warn != "" {
		slog.Warn(warn, "variable", "ECONUMO_CURRENCY_DSN")
	}
	c.CurrencyProvider, c.CurrencyProviderURL, c.CurrencyAPIKey, c.CurrencyBase = provider, providerURL, apiKey, base

	// Strict parse (unlike the lenient getBool): a typo while trying to
	// DISABLE analytics must fail at boot, not silently leave it enabled.
	analytics, err := getBoolStrict("ECONUMO_ANALYTICS", true)
	if err != nil {
		return Config{}, err
	}
	c.Analytics = analytics

	// Trial length in days. Empty or "none" (case-insensitive) means 0 = no
	// trial grant, so a new user keeps permanent full access — the self-hosted
	// default. A positive integer time-boxes the grant.
	trialRaw := strings.TrimSpace(getEnv("ECONUMO_TRIAL", ""))
	if trialRaw == "" || strings.EqualFold(trialRaw, "none") {
		c.TrialDays = 0
	} else {
		days, derr := strconv.Atoi(trialRaw)
		if derr != nil || days < 0 {
			return Config{}, fmt.Errorf("ECONUMO_TRIAL: invalid value %q (want a non-negative number of days, 0, or none)", trialRaw)
		}
		c.TrialDays = days
	}

	// Strict parse for the same reason as ECONUMO_ANALYTICS: a typo must fail
	// at boot, not silently disable (or enable) the verification gate.
	emailVerification, err := getBoolStrict("ECONUMO_EMAIL_VERIFICATION", false)
	if err != nil {
		return Config{}, err
	}
	c.EmailVerification = emailVerification

	// In-process rate refresh cadence in DAYS; 0 disables it. Strict like the rate limits: a typo
	// must fail at boot, not silently disable the poller.
	interval, err := resolveCurrencyInterval(c.OpenExchangeRatesToken, os.Getenv("ECONUMO_CURRENCY_DSN"), os.Getenv("ECONUMO_CURRENCY_UPDATE_INTERVAL"))
	if err != nil {
		return Config{}, err
	}
	c.CurrencyUpdateIntervalDays = interval

	// (days+1)*24h overflows time.Duration near 106,752 days, and an overflowed
	// cutoff lands in the future and would mark or delete every user.
	deletionDays, err := getIntStrict("ECONUMO_USER_DELETION_DAYS", 0)
	if err != nil {
		return Config{}, err
	}
	if deletionDays > 36500 {
		return Config{}, fmt.Errorf("ECONUMO_USER_DELETION_DAYS %d is too large (max 36500 days)", deletionDays)
	}
	c.UserDeletionDays = deletionDays
	inactiveMonths, err := getIntStrict("ECONUMO_INACTIVE_USER_MONTHS", 0)
	if err != nil {
		return Config{}, err
	}
	if inactiveMonths > 600 {
		return Config{}, fmt.Errorf("ECONUMO_INACTIVE_USER_MONTHS %d is too large (max 600 months)", inactiveMonths)
	}
	c.InactiveUserMonths = inactiveMonths
	for _, e := range getStringList("ECONUMO_INACTIVE_USER_EXCLUDE", nil) {
		c.InactiveUserExclude = append(c.InactiveUserExclude, model.NormalizeEmail(e))
	}

	// Matcher thresholds are guesses until real bank data has been through
	// them, so they are tunable — but a typo must fail at boot, not silently
	// change what counts as a duplicate.
	for _, p := range []struct {
		key      string
		def      int
		min, max int
		dst      *int
	}{
		{"ECONUMO_IMPORT_MATCH_DAYS", 3, 0, 31, &c.ImportMatchDays},
		{"ECONUMO_IMPORT_TIP_DAYS", 5, 0, 31, &c.ImportTipDays},
		{"ECONUMO_IMPORT_TIP_TOLERANCE", 20, 0, 100, &c.ImportTipTolerancePct},
		{"ECONUMO_IMPORT_TOKEN_MIN_LENGTH", 3, 1, 16, &c.ImportTokenMinLength},
	} {
		n, err := getIntStrict(p.key, p.def)
		if err != nil {
			return Config{}, err
		}
		if n < p.min || n > p.max {
			return Config{}, fmt.Errorf("%s %d is out of range (%d-%d)", p.key, n, p.min, p.max)
		}
		*p.dst = n
	}

	simpleFIN, err := getBoolStrict("ECONUMO_IMPORT_SIMPLEFIN", true)
	if err != nil {
		return Config{}, err
	}
	c.SimpleFINDisabled = !simpleFIN
	apps, err := getBoolStrict("ECONUMO_APPS", false)
	if err != nil {
		return Config{}, err
	}
	c.AppsDisabled = !apps
	appsUserInstall, err := getBoolStrict("ECONUMO_APPS_USER_INSTALL", false)
	if err != nil {
		return Config{}, err
	}
	c.AppsUserInstallDisabled = !appsUserInstall
	if c.AppsAllowHTTP, err = getBoolStrict("ECONUMO_APPS_ALLOW_HTTP", false); err != nil {
		return Config{}, err
	}
	feedback, err := getBoolStrict("ECONUMO_FEEDBACK", true)
	if err != nil {
		return Config{}, err
	}
	c.FeedbackDisabled = !feedback
	autoConnect, err := getBoolStrict("ECONUMO_AUTO_CONNECT", false)
	if err != nil {
		return Config{}, err
	}
	c.AutoConnect = autoConnect

	// Strict parse: a typo must fail at boot rather than silently opening the
	// server's private network to a user-supplied bridge URL.
	allowPrivateHosts, err := getBoolStrict("ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS", false)
	if err != nil {
		return Config{}, err
	}
	c.ImportAllowPrivateHosts = allowPrivateHosts

	bridges, err := parseImportBridges(os.Getenv("ECONUMO_IMPORT_BRIDGES"))
	if err != nil {
		return Config{}, fmt.Errorf("ECONUMO_IMPORT_BRIDGES: %w", err)
	}
	c.ImportBridges = bridges

	c.AdminPort = getEnv("ECONUMO_ADMIN_PORT", "")
	c.AdminToken = getEnv("ECONUMO_ADMIN_TOKEN", "")
	// Half-configured is operator error, and a listener that silently fails to
	// open is the failure mode that costs an afternoon to diagnose.
	if (c.AdminPort == "") != (c.AdminToken == "") {
		return Config{}, fmt.Errorf("ECONUMO_ADMIN_PORT and ECONUMO_ADMIN_TOKEN must be set together")
	}
	// The token is an HMAC key as well as a bearer credential.
	if c.AdminToken != "" && len(c.AdminToken) < 32 {
		return Config{}, fmt.Errorf("ECONUMO_ADMIN_TOKEN: must be at least 32 characters")
	}
	// The signing key is the admin token, and the token only exists as half of
	// the admin pair (checked above), so econumo:// implies the admin listener
	// exactly as ECONUMO_BILLING_URL does. A loopback-pinned port keeps that
	// listener unreachable when only the signing key is wanted.
	if c.AIDialect == AIDialectEconumo && c.AdminToken == "" {
		return Config{}, errors.New("ECONUMO_AI_DSN: econumo:// needs ECONUMO_ADMIN_TOKEN, and with it ECONUMO_ADMIN_PORT (the token signs each AI call; set ECONUMO_ADMIN_PORT=127.0.0.1:<port> if nothing should reach the admin API)")
	}

	if v := os.Getenv("ECONUMO_BILLING_URL"); v != "" {
		u, err := url.Parse(v)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return Config{}, fmt.Errorf("ECONUMO_BILLING_URL: not an absolute http(s) URL: %q", v)
		}
		// Billing links carry the signed handoff token in the query string, and
		// users' browsers follow them: a remote http portal would expose live
		// identity assertions in transit. Loopback stays allowed so portal
		// development against a real backend works.
		if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
			return Config{}, fmt.Errorf("ECONUMO_BILLING_URL: must be https (billing links carry signed identity tokens); http is allowed only for loopback hosts: %q", v)
		}
		if c.AdminToken == "" {
			return Config{}, fmt.Errorf("ECONUMO_BILLING_URL requires ECONUMO_ADMIN_TOKEN (the handoff signing key)")
		}
		c.BillingURL = v
	}

	if v := os.Getenv("ECONUMO_AFFILIATES"); v != "" {
		a, err := parseAffiliates(v)
		if err != nil {
			return Config{}, fmt.Errorf("ECONUMO_AFFILIATES: %w", err)
		}
		c.Affiliates = a
	}

	webPushKey := strings.TrimSpace(os.Getenv("ECONUMO_NOTIFY_WEBPUSH_KEY"))
	// Desktop mode drops the key, so neither it nor its https origin rule may
	// fail the boot.
	if c.Desktop() && webPushKey != "" {
		slog.Info("webpush key ignored in desktop mode")
		webPushKey = ""
	}
	if v := os.Getenv("ECONUMO_URL"); v != "" {
		u, err := url.Parse(v)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			if webPushKey != "" {
				return Config{}, errors.New("ECONUMO_URL: not an absolute http(s) URL (ECONUMO_NOTIFY_WEBPUSH_KEY needs an https ECONUMO_URL origin)")
			}
			return Config{}, errors.New("ECONUMO_URL: not an absolute http(s) URL")
		}
		// Unlike ECONUMO_BILLING_URL this carries no signed token, so plain http
		// stays allowed for LAN self-hosters.
		c.AppURL = v
	}

	if strings.TrimSpace(os.Getenv("ECONUMO_NOTIFY_URL")) != "" {
		return Config{}, errors.New("ECONUMO_NOTIFY_URL was replaced by ECONUMO_NOTIFY_TELEGRAM_TOKEN")
	}
	if c.Notify.TelegramToken, err = parseNotifyTelegramToken(os.Getenv("ECONUMO_NOTIFY_TELEGRAM_TOKEN")); err != nil {
		return Config{}, err
	}
	if webPushKey != "" {
		if c.Notify.WebPushKey, err = ParseWebPushKey(webPushKey); err != nil {
			return Config{}, err
		}
		if !isHTTPSOrigin(c.AppURL) {
			return Config{}, errors.New("ECONUMO_NOTIFY_WEBPUSH_KEY needs ECONUMO_URL to be an https origin with no path, query or credentials (push endpoints enrol against that origin)")
		}
	}
	if c.NotifyCheckInterval, err = parseNotifyCheckInterval(os.Getenv("ECONUMO_NOTIFY_CHECK_INTERVAL")); err != nil {
		return Config{}, err
	}

	if err := loadOAuth(&c); err != nil {
		return Config{}, err
	}

	// Strict parse: a typo while trying to switch passwords off must fail at
	// boot, not leave the password form open.
	passwordLogin, err := getBoolStrict("ECONUMO_PASSWORD_LOGIN", true)
	if err != nil {
		return Config{}, err
	}
	// With no provider there would be no way to sign in at all.
	if !passwordLogin && !c.OAuthEnabled() {
		return Config{}, fmt.Errorf("ECONUMO_PASSWORD_LOGIN=false requires an OAuth/OIDC provider (otherwise nobody can sign in)")
	}
	c.PasswordLoginDisabled = !passwordLogin

	allowCustomAPI, err := getBoolOptional("ECONUMO_ALLOW_CUSTOM_API")
	if err != nil {
		return Config{}, err
	}
	c.AllowCustomAPI = allowCustomAPI

	// Rate-limit values fail at boot on a malformed value (unlike the lenient
	// getInt), because a typo here would silently disable brute-force protection.
	for _, p := range []struct {
		dst *int
		key string
		def int
	}{
		{&c.RateLimitLogin, "ECONUMO_RATE_LIMIT_LOGIN", 5},
		{&c.RateLimitReset, "ECONUMO_RATE_LIMIT_RESET", 5},
		{&c.RateLimitRemind, "ECONUMO_RATE_LIMIT_REMIND", 3},
		{&c.RateLimitRegister, "ECONUMO_RATE_LIMIT_REGISTER", 5},
		{&c.RateLimitAccept, "ECONUMO_RATE_LIMIT_ACCEPT_INVITE", 10},
		{&c.RateLimitVerifyEmail, "ECONUMO_RATE_LIMIT_VERIFY_EMAIL", 3},
		{&c.RateLimitConfirmEmail, "ECONUMO_RATE_LIMIT_CONFIRM_EMAIL", 5},
		{&c.RateLimitRequestEmailChange, "ECONUMO_RATE_LIMIT_REQUEST_EMAIL_CHANGE", 3},
		{&c.RateLimitConfirmEmailChange, "ECONUMO_RATE_LIMIT_CONFIRM_EMAIL_CHANGE", 5},
		{&c.RateLimitIngest, "ECONUMO_RATE_LIMIT_INGEST", 60},
		{&c.RateLimitClaimSetupToken, "ECONUMO_RATE_LIMIT_CLAIM_SETUP_TOKEN", 5},
		{&c.RateLimitSync, "ECONUMO_RATE_LIMIT_SYNC", 10},
		{&c.RateLimitBridgeStart, "ECONUMO_RATE_LIMIT_BRIDGE_START", 30},
		{&c.RateLimitBridgeAnswer, "ECONUMO_RATE_LIMIT_BRIDGE_ANSWER", 60},
		{&c.RateLimitBridgeSearch, "ECONUMO_RATE_LIMIT_BRIDGE_SEARCH", 120},
		{&c.RateLimitPreviewRule, "ECONUMO_RATE_LIMIT_PREVIEW_RULE", 120},
		{&c.RateLimitIP, "ECONUMO_RATE_LIMIT_IP", 60},
		{&c.RateLimitRequestUserDeletion, "ECONUMO_RATE_LIMIT_REQUEST_USER_DELETION", 3},
		{&c.RateLimitConfirmUserDeletion, "ECONUMO_RATE_LIMIT_CONFIRM_USER_DELETION", 5},
		{&c.RateLimitApp, "ECONUMO_RATE_LIMIT_APP", 300},
	} {
		n, err := getIntStrict(p.key, p.def)
		if err != nil {
			return Config{}, err
		}
		*p.dst = n
	}
	window, werr := getDurationStrict("ECONUMO_RATE_LIMIT_WINDOW", 15*time.Minute)
	if werr != nil {
		return Config{}, werr
	}
	c.RateLimitWindow = window

	if err := loadClientIP(&c); err != nil {
		return Config{}, err
	}

	// PORT is required by the HTTP server only and is validated at server
	// startup; it is intentionally NOT required here because config.Load is also
	// the CLI's composition entry point, and those commands never bind a port.
	// Only DATABASE_URL is universally required.
	if c.Desktop() {
		if err := ApplyDesktopMode(&c); err != nil {
			return Config{}, err
		}
	}
	return c, nil
}

// loadClientIP: a header with no proxies list is believed from anyone, which is
// only safe when a firewall lets nothing but the proxy reach the server.
func loadClientIP(c *Config) error {
	c.ClientIPHeader = strings.TrimSpace(os.Getenv("ECONUMO_CLIENT_IP_HEADER"))
	if c.ClientIPHeader != "" && !clientIPHeaderRe.MatchString(c.ClientIPHeader) {
		return fmt.Errorf("ECONUMO_CLIENT_IP_HEADER must be a header name, got %q", c.ClientIPHeader)
	}
	for _, v := range getStringList("ECONUMO_CLIENT_IP_TRUSTED_PROXIES", nil) {
		p, err := parseProxyRange(v)
		if err != nil {
			return fmt.Errorf("ECONUMO_CLIENT_IP_TRUSTED_PROXIES: %q is not an IP or CIDR range", v)
		}
		c.ClientIPTrustedProxies = append(c.ClientIPTrustedProxies, p)
	}
	if len(c.ClientIPTrustedProxies) > 0 && c.ClientIPHeader == "" {
		c.ClientIPHeader = "X-Forwarded-For"
	}
	return nil
}

// parseProxyRange normalizes the way a request's address is before comparison
// (middleware.parseIP), or a range could silently never match: an IPv4-mapped
// range is unmapped, and a zone, which a netip.Prefix cannot hold, is refused.
func parseProxyRange(v string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(v)
	if err != nil {
		addr, aerr := netip.ParseAddr(v)
		if aerr != nil {
			return netip.Prefix{}, aerr
		}
		if addr.Zone() != "" {
			return netip.Prefix{}, errors.New("zone")
		}
		p = netip.PrefixFrom(addr, addr.BitLen())
	}
	if p.Addr().Is4In6() {
		if p.Bits() < 96 {
			return netip.Prefix{}, errors.New("mapped range wider than IPv4")
		}
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
	}
	return p.Masked(), nil
}

var (
	clientIPHeaderRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	telegramTokenRe  = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)
)

// loadOAuth reads the three provider slots. A slot is all-or-nothing: the
// first missing required variable of a partially set slot is named in the
// error, and any enabled slot requires ECONUMO_URL (redirect URIs derive from it).
func loadOAuth(c *Config) error {
	requireAll := func(slot string, vars ...string) (bool, error) {
		set := 0
		for _, v := range vars {
			if os.Getenv(v) != "" {
				set++
			}
		}
		if set == 0 {
			return false, nil
		}
		for _, v := range vars {
			if os.Getenv(v) == "" {
				return false, fmt.Errorf("%s: %s is required when the other %s variables are set", slot, v, slot)
			}
		}
		return true, nil
	}

	google, err := requireAll("ECONUMO_OAUTH_GOOGLE", "ECONUMO_OAUTH_GOOGLE_CLIENT_ID", "ECONUMO_OAUTH_GOOGLE_CLIENT_SECRET")
	if err != nil {
		return err
	}
	if google {
		c.OAuthGoogleClientID = os.Getenv("ECONUMO_OAUTH_GOOGLE_CLIENT_ID")
		c.OAuthGoogleClientSecret = os.Getenv("ECONUMO_OAUTH_GOOGLE_CLIENT_SECRET")
	}

	if os.Getenv("ECONUMO_OAUTH_APPLE_PRIVATE_KEY") != "" {
		return errors.New("ECONUMO_OAUTH_APPLE_PRIVATE_KEY is no longer supported: write the .p8 to a file and set ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE to its path")
	}
	apple, err := requireAll("ECONUMO_OAUTH_APPLE", "ECONUMO_OAUTH_APPLE_CLIENT_ID", "ECONUMO_OAUTH_APPLE_TEAM_ID", "ECONUMO_OAUTH_APPLE_KEY_ID", "ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE")
	if err != nil {
		return err
	}
	if apple {
		c.OAuthAppleClientID = os.Getenv("ECONUMO_OAUTH_APPLE_CLIENT_ID")
		c.OAuthAppleTeamID = os.Getenv("ECONUMO_OAUTH_APPLE_TEAM_ID")
		c.OAuthAppleKeyID = os.Getenv("ECONUMO_OAUTH_APPLE_KEY_ID")
		// Read from a file rather than an env value: the PEM is multi-line, and
		// systemd's EnvironmentFile parser eats the backslash of a "\n" escape,
		// silently corrupting a one-line key into an unparseable blob.
		path := os.Getenv("ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE")
		key, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE: %w", err)
		}
		if len(bytes.TrimSpace(key)) == 0 {
			return fmt.Errorf("ECONUMO_OAUTH_APPLE_PRIVATE_KEY_FILE: %s is empty", path)
		}
		c.OAuthApplePrivateKey = string(key)
	}

	// Desktop mode drops the key (no providers there), so a leftover one may
	// not fail the boot.
	if raw := os.Getenv("ECONUMO_OAUTH_APPLE_TOKEN_KEY"); raw != "" && !c.Desktop() {
		key, kerr := base64.StdEncoding.DecodeString(raw)
		if kerr != nil || len(key) != 32 {
			return errors.New("ECONUMO_OAUTH_APPLE_TOKEN_KEY: must be 32 random bytes in standard base64 (openssl rand -base64 32)")
		}
		c.OAuthAppleTokenKey = key
	}

	oidc, err := requireAll("ECONUMO_OIDC", "ECONUMO_OIDC_ISSUER_URL", "ECONUMO_OIDC_CLIENT_ID", "ECONUMO_OIDC_CLIENT_SECRET")
	if err != nil {
		return err
	}
	if oidc {
		raw := os.Getenv("ECONUMO_OIDC_ISSUER_URL")
		u, perr := url.Parse(raw)
		if perr != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname()))) {
			return fmt.Errorf("ECONUMO_OIDC_ISSUER_URL: must be an absolute https URL (plain http only for loopback hosts): %q", raw)
		}
		c.OIDCIssuerURL = strings.TrimSuffix(raw, "/")
		c.OIDCClientID = os.Getenv("ECONUMO_OIDC_CLIENT_ID")
		c.OIDCClientSecret = os.Getenv("ECONUMO_OIDC_CLIENT_SECRET")
		c.OIDCName = getEnv("ECONUMO_OIDC_NAME", "SSO")
		c.OIDCScopes = getStringList("ECONUMO_OIDC_SCOPES", []string{"openid", "profile", "email"})
		if !slices.Contains(c.OIDCScopes, "openid") {
			return fmt.Errorf("ECONUMO_OIDC_SCOPES: must contain \"openid\", got %q", strings.Join(c.OIDCScopes, ","))
		}
		trust, terr := getBoolStrict("ECONUMO_OIDC_TRUST_EMAIL", false)
		if terr != nil {
			return terr
		}
		c.OIDCTrustEmail = trust
	}

	if (google || apple || oidc) && c.AppURL == "" {
		return fmt.Errorf("ECONUMO_URL is required when an OAuth/OIDC provider is configured (redirect URIs derive from it)")
	}
	return nil
}

// driverFromURL maps a DATABASE_URL scheme to a backend driver name.
//
//	sqlite://...                  -> "sqlite"
//	postgres://... | postgresql://... -> "postgresql"
//
// The scheme is the single source of truth for the engine; there is no separate
// DATABASE_DRIVER env var.
func driverFromURL(url string) (string, error) {
	scheme, _, ok := strings.Cut(url, "://")
	if !ok {
		// Never echo the URL: without a scheme it is likely user:password@host.
		return "", errors.New("DATABASE_URL has no scheme (expected sqlite:// or postgresql://)")
	}
	switch strings.ToLower(scheme) {
	case "sqlite":
		return "sqlite", nil
	case "postgres", "postgresql":
		return "postgresql", nil
	default:
		return "", errors.New("unsupported DATABASE_URL scheme (want sqlite, postgres, or postgresql)")
	}
}

type mailerDSN struct {
	provider, apiKey, from, replyTo string

	smtpHost, smtpPort            string
	smtpUsername, smtpPassword    string
	smtpImplicitTLS, smtpInsecure bool
}

// parseMailerDSN maps a MAILER_DSN to the mail transport and envelope. The scheme
// selects the provider, the host carries the credential, and from / reply_to come
// from the query — mirroring how driverFromURL reads the DATABASE_URL scheme.
//
//	(empty)                          -> console, no envelope
//	console:// | log://              -> console; from / reply_to from the query
//	resend://<api_key>               -> resend; from / reply_to from the query (api_key required)
//	smtp://[user:pass@]host[:port]   -> smtp, STARTTLS required (default port 587)
//	smtps://[user:pass@]host[:port]  -> smtp, implicit TLS (default port 465)
//
// SMTP needs from (it is the envelope sender) and accepts ?insecure=true for a
// relay on a trusted network without a valid certificate or TLS at all. An
// empty DSN is the supported default (console), so only a malformed or
// unsupported DSN returns an error.
func parseMailerDSN(dsn string) (mailerDSN, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return mailerDSN{provider: "console"}, nil
	}
	u, err := url.Parse(dsn)
	if err != nil {
		// url.Error quotes the whole DSN, a password or API key included.
		return mailerDSN{}, errors.New("MAILER_DSN is not a valid URL")
	}
	q := u.Query()
	md := mailerDSN{from: q.Get("from"), replyTo: q.Get("reply_to")}
	switch scheme := strings.ToLower(u.Scheme); scheme {
	case "console", "log":
		md.provider = "console"
		return md, nil
	case "resend":
		// url.Parse keeps the host verbatim (no case-folding), so a "re_…" key
		// survives intact in u.Hostname().
		md.provider, md.apiKey = "resend", u.Hostname()
		if md.apiKey == "" {
			return mailerDSN{}, errors.New("MAILER_DSN is missing the Resend API key (want resend://<api_key>)")
		}
		return md, nil
	case "smtp", "smtps":
		md.provider = "smtp"
		md.smtpImplicitTLS = scheme == "smtps"
		md.smtpHost, md.smtpPort = u.Hostname(), u.Port()
		if md.smtpHost == "" {
			return mailerDSN{}, fmt.Errorf("MAILER_DSN is missing the SMTP host (want %s://[user:pass@]host[:port])", scheme)
		}
		if md.smtpPort != "" {
			if n, perr := strconv.Atoi(md.smtpPort); perr != nil || n < 1 || n > 65535 {
				return mailerDSN{}, errors.New("MAILER_DSN SMTP port is invalid (want 1-65535)")
			}
		}
		if u.User != nil {
			md.smtpUsername = u.User.Username()
			md.smtpPassword, _ = u.User.Password()
		}
		if md.from == "" {
			return mailerDSN{}, fmt.Errorf("MAILER_DSN %s://… needs ?from=<address> (the envelope sender)", scheme)
		}
		switch q.Get("insecure") {
		case "", "false":
		case "true":
			md.smtpInsecure = true
		default:
			return mailerDSN{}, errors.New("MAILER_DSN insecure= is invalid (want true or false)")
		}
		return md, nil
	default:
		// Never echo the scheme: a DSN without "//", such as "re_key:x", parses
		// with the API key as the scheme.
		return mailerDSN{}, errors.New("unsupported MAILER_DSN scheme (want smtp, smtps, resend, console/log, or empty)")
	}
}

// AI dialects ECONUMO_AI_DSN's scheme selects.
const (
	AIDialectOpenRouter = "openrouter" // OpenRouter (or a compatible proxy): chat completions and decisions, static bearer key
	AIDialectOpenAI     = "openai"     // deprecated: static bearer key (or none), any OpenAI-compatible server
	AIDialectAnthropic  = "anthropic"  // deprecated: static x-api-key (or none), Anthropic Messages API
	AIDialectEconumo    = "econumo"    // the econumo OpenRouter proxy: per-user token signed with ECONUMO_ADMIN_TOKEN
)

// AIDSN is ECONUMO_AI_DSN read into the two endpoints and their models. An
// empty Model turns completions off, an empty DecisionModel decisions.
type AIDSN struct {
	Dialect       string
	ChatURL       string
	DecisionsURL  string
	APIKey        string
	Model         string
	DecisionModel string
	JSONSchema    bool
}

// ParseAIDSN maps ECONUMO_AI_DSN to the AI endpoints the way parseMailerDSN
// maps MAILER_DSN: the scheme picks the API dialect, the userinfo is the key,
// the host is the server, a path replaces the dialect's API root. At least one
// of model and decision_model is required because no default is right for
// every provider.
//
//	(empty)                                         -> disabled (zero value)
//	openrouter://<key>@openrouter.ai?model=m&decision_model=d
//	    -> https://openrouter.ai/api/v1/chat/completions, https://openrouter.ai/api/alpha/decisions
//	econumo://billing.econumo.com?model=m&decision_model=d
//	    -> https://billing.econumo.com/v1/chat/completions, https://billing.econumo.com/v1/decisions, signed per user
//	openai://<key>@api.openai.com?model=m           -> https://api.openai.com/v1/chat/completions
//	openai://localhost:11434?model=llama3.1         -> http://localhost:11434/v1/chat/completions (loopback = plain http)
//	anthropic://<key>@api.anthropic.com?model=m     -> https://api.anthropic.com/v1/messages
//
// ?insecure=true forces plain http on any host. json (reply schemas) defaults
// on for openrouter:// and econumo://, off for the deprecated schemes, whose
// local servers and older models often reject schemas.
func ParseAIDSN(dsn string) (AIDSN, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return AIDSN{}, nil
	}
	u, err := url.Parse(dsn)
	if err != nil {
		// Even unwrapped, url.Parse errors quote pieces of the DSN (a key read
		// as a port, the characters around a bad escape).
		return AIDSN{}, errors.New("ECONUMO_AI_DSN is not a valid URL")
	}
	d := AIDSN{Dialect: strings.ToLower(u.Scheme)}
	switch d.Dialect {
	case AIDialectOpenRouter, AIDialectEconumo, AIDialectOpenAI, AIDialectAnthropic:
	default:
		// Never echo the scheme: a DSN without "//", such as "sk-or-key:model=m",
		// parses with the API key as the scheme.
		return AIDSN{}, errors.New("ECONUMO_AI_DSN: unsupported scheme (want openrouter://, econumo://, openai://, anthropic://)")
	}
	if u.Host == "" || u.Hostname() == "" {
		return AIDSN{}, errors.New("ECONUMO_AI_DSN: host is required")
	}
	q := u.Query()
	d.Model = strings.TrimSpace(q.Get("model"))
	d.DecisionModel = strings.TrimSpace(q.Get("decision_model"))
	decisionCapable := d.Dialect == AIDialectOpenRouter || d.Dialect == AIDialectEconumo
	if d.DecisionModel != "" && !decisionCapable {
		return AIDSN{}, errors.New("ECONUMO_AI_DSN: decision_model needs openrouter:// or econumo://")
	}
	if d.Model == "" && d.DecisionModel == "" {
		return AIDSN{}, errors.New("ECONUMO_AI_DSN: model or decision_model query parameter is required")
	}
	if u.User != nil {
		if d.Dialect == AIDialectEconumo {
			return AIDSN{}, errors.New("ECONUMO_AI_DSN: econumo:// carries no key (calls are signed with ECONUMO_ADMIN_TOKEN)")
		}
		d.APIKey = u.User.Username()
	}
	if d.Dialect == AIDialectOpenRouter && d.APIKey == "" {
		return AIDSN{}, errors.New("ECONUMO_AI_DSN: openrouter:// needs an API key (openrouter://<key>@host)")
	}
	if d.JSONSchema, err = parseAIDSNJSON(q.Get("json"), decisionCapable); err != nil {
		return AIDSN{}, err
	}
	scheme := "https"
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "::1" || q.Get("insecure") == "true" {
		scheme = "http"
	}
	base := scheme + "://" + u.Host
	path := strings.TrimRight(u.Path, "/")
	switch d.Dialect {
	case AIDialectOpenRouter:
		if path == "" {
			path = "/api"
		}
		d.ChatURL, d.DecisionsURL = base+path+"/v1/chat/completions", base+path+"/alpha/decisions"
	case AIDialectEconumo:
		if path == "" {
			path = "/v1"
		}
		d.ChatURL, d.DecisionsURL = base+path+"/chat/completions", base+path+"/decisions"
	case AIDialectAnthropic:
		if path == "" {
			path = "/v1"
		}
		d.ChatURL = base + path + "/messages"
	default:
		if path == "" {
			path = "/v1"
		}
		d.ChatURL = base + path + "/chat/completions"
	}
	return d, nil
}

// parseAIDSNJSON reads the DSN's json flag, which turns reply schemas
// (response_format / output_config) on or off. A typo must not pass silently.
func parseAIDSNJSON(v string, def bool) (bool, error) {
	switch v = strings.ToLower(strings.TrimSpace(v)); v {
	case "":
		return def, nil
	case "0", "false":
		return false, nil
	case "1", "true":
		return true, nil
	default:
		return false, errors.New("ECONUMO_AI_DSN json= is invalid (want true or false)")
	}
}

func getEnv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func getBoolStrict(key string, def bool) (bool, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def, nil
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	}
	return false, fmt.Errorf("%s: invalid boolean %q", key, v)
}

// getBoolOptional is the tri-state getBoolStrict: nil when the variable is
// unset/empty, an error on garbage (never a silent fallback).
func getBoolOptional(key string) (*bool, error) {
	if v, ok := os.LookupEnv(key); !ok || v == "" {
		return nil, nil
	}
	b, err := getBoolStrict(key, false)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

func getBool(key string, def bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	switch strings.ToLower(v) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

// getStringList reads a comma-separated env var into a slice, trimming each item
// and dropping empties. An unset or all-empty value yields def.
func getStringList(key string, def []string) []string {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	var out []string
	for _, item := range strings.Split(v, ",") {
		if s := strings.TrimSpace(item); s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return def
	}
	return out
}

func getInt(key string, def int) int {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

// getIntStrict is getInt with a hard failure on malformed or negative input,
// for settings where a silent fallback would be a security downgrade.
func getIntStrict(key string, def int) (int, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s %q is not a non-negative integer", key, v)
	}
	return n, nil
}

func getDurationStrict(key string, def time.Duration) (time.Duration, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s %q is not a positive Go duration (e.g. \"15m\")", key, v)
	}
	return d, nil
}

func parseAffiliates(raw string) ([]model.AffiliateCookie, error) {
	var out []model.AffiliateCookie
	programs, cookies := map[string]bool{}, map[string]bool{}
	for _, entry := range strings.Split(raw, ",") {
		program, cookie, ok := strings.Cut(strings.TrimSpace(entry), ":")
		if !ok || !model.ValidAffiliateProgram(program) || !validCookieName(cookie) {
			return nil, fmt.Errorf("entry %q is not program:cookie", entry)
		}
		if programs[program] || cookies[cookie] {
			return nil, fmt.Errorf("entry %q repeats a program or cookie", entry)
		}
		programs[program], cookies[cookie] = true, true
		out = append(out, model.AffiliateCookie{Program: program, Cookie: cookie})
	}
	return out, nil
}

func validCookieName(name string) bool {
	c := &http.Cookie{Name: name, Value: "x"}
	return c.Valid() == nil
}

// parseImportBridges splits the raw value itself: getStringList drops empty
// entries, and a doubled or trailing comma must fail boot. Errors name the
// entry's position only, since a URL may carry credentials.
func parseImportBridges(raw string) ([]model.ImportBridge, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var bridges []model.ImportBridge
	ids := map[string]bool{}
	origins := map[model.BridgeOrigin]bool{}
	for i, entry := range strings.Split(raw, ",") {
		fail := func(reason string) ([]model.ImportBridge, error) {
			return nil, fmt.Errorf("entry %d: %s", i+1, reason)
		}
		if i >= model.ImportBridgesMax {
			return fail(fmt.Sprintf("is over the limit of %d", model.ImportBridgesMax))
		}
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return fail("is empty")
		}
		name, rawURL, found := strings.Cut(entry, "=")
		if !found {
			return fail("is not Name=URL")
		}
		name, rawURL = strings.TrimSpace(name), strings.TrimSpace(rawURL)
		id, ok := model.ImportBridgeID(name)
		if !ok {
			return fail("has an invalid name")
		}
		origin, err := model.ParseBridgeOrigin(rawURL)
		if err != nil {
			return fail("has an invalid address")
		}
		if ids[id] {
			return fail("repeats a name")
		}
		if origins[origin] {
			return fail("repeats an address")
		}
		ids[id], origins[origin] = true, true
		bridges = append(bridges, model.ImportBridge{ID: id, Name: name, Origin: origin})
	}
	return bridges, nil
}

package apiparity

// API-level engine-parity harness. Unlike the repo-level scenarios in
// enginecompare's scenarios_test.go (which compare a single repository call's
// output), this harness stands up the REAL production HTTP handler
// (internal/server.BuildAPI — the identical router cmd/econumo serves) over a
// given engine's database, seeds an identical fixture, and lets a scenario
// replay a catalogue of HTTP requests.
//
// Why this is the strongest parity contract available: it exercises the entire
// stack — middleware, token authentication, the per-engine sqlc query adapters,
// decimal/datetime handling, and the envelope serialization — and compares the
// actual wire bytes a client would receive. Any divergence between two engine adapters that is
// observable through the API surfaces here.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	appaudit "github.com/econumo/econumo/internal/audit"
	"github.com/econumo/econumo/internal/config"
	appimports "github.com/econumo/econumo/internal/imports"
	"github.com/econumo/econumo/internal/infra/mailer"
	"github.com/econumo/econumo/internal/infra/oidc/oidctest"
	"github.com/econumo/econumo/internal/infra/telegram"
	"github.com/econumo/econumo/internal/infra/webpush"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

// recordingMailer captures sent messages so a scenario can recover the emitted
// reset code (hashed at rest, so no longer readable from the DB).
type recordingMailer struct{ last mailer.Message }

func (m *recordingMailer) Send(_ context.Context, msg mailer.Message) error {
	m.last = msg
	return nil
}

// Anchored on the body's marker text so a digit-bearing user name can never be
// mistaken for the 6-digit code.
var resetCodeRe = regexp.MustCompile(`code is: (\d{6})`)

// ignoredDataSalt is set on cfg.DataSalt but the seeded fixture is plaintext
// (WithCrypto("")). The login + parity scenarios still pass, which asserts that
// server.BuildAPI ignores ECONUMO_DATA_SALT and always runs salt-free.
const ignoredDataSalt = "0123456789abcdef" // 16 bytes; deliberately ignored by the API

// fixedClock pins issuance + persistence time so tokens and any created-row
// timestamps are deterministic and identical across engines.
type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

// ClockTime is the fixed instant used for seeded sessions + any created rows.
// Truncated to the second so datetime columns round-trip identically on both
// engines; the seeded sessions expire at ClockTime + SessionTTL, checked
// against the same fixed clock the server runs on.
var ClockTime = time.Now().UTC().Truncate(time.Second)

// Harness bundles the running production handler over one engine plus the
// collaborators a scenario needs to craft authenticated requests.
type Harness struct {
	srv           *httptest.Server
	client        *http.Client
	engine        string
	clock         fixedClock
	db            *dbtest.DB
	mail          *recordingMailer
	minted        map[string]string // userID -> raw session token minted by Token()
	pendingShares bool
	// audit is the server's recorder, kept only WithAudit.
	audit *appaudit.Recorder

	// Observe, when set, runs with phase "before" and "after" around every
	// request this harness (or mcpparity on its behalf) sends, labelled
	// "METHOD path". It lets a suite inspect the database per request without
	// touching the replayed responses.
	Observe func(t *testing.T, phase, label string)
}

// ObserveRequest invokes Observe if one is installed.
func (h *Harness) ObserveRequest(t *testing.T, phase, label string) {
	t.Helper()
	if h.Observe != nil {
		h.Observe(t, phase, label)
	}
}

// NewHarness builds the full production API over the given (already-migrated)
// engine DB, seeds the shared fixture, and returns a harness with a live server.
func NewHarness(t *testing.T, db *dbtest.DB, opts ...HarnessOption) *Harness {
	t.Helper()
	var hc harnessConfig
	for _, o := range opts {
		o(&hc)
	}

	// The SAME instant is used on both engines so created-row timestamps match.
	clk := fixedClock{t: ClockTime}
	if !hc.clock.IsZero() {
		clk.t = hc.clock
	}

	// A fake OIDC issuer per harness. Its httptest port differs every run (and
	// between the sqlite and pgsql harnesses the enginecompare suite compares
	// byte-for-byte), so the issuer the server sees is a FIXED literal and the
	// seam below maps it onto this in-process fake — no golden carries a
	// loopback URL, and no normalizer has to redact one. Google and Apple stay
	// unconfigured (no client id) so the suite never touches the network.
	fakeIDP := oidctest.New(t)
	fakeIDP.PublicURL = "https://idp.example.test"

	cfg := config.Config{
		DatabaseDriver:     db.Engine, // "sqlite" | "postgresql" — selects sqlc adapters
		CurrencyBase:       "USD",
		AllowRegistration:  true,
		Analytics:          true,
		DataSalt:           ignoredDataSalt, // set on purpose; the API must ignore it
		CORSAllowedOrigins: []string{"*"},
		// AppURL drives both the oauth redirect/handoff URLs and the app URL
		// in the email footer (resetCodeRe still matches, anchored on the code
		// marker text).
		AppURL:           "https://app.example.test",
		OIDCIssuerURL:    fakeIDP.IssuerURL(),
		OIDCClientID:     fakeIDP.ClientID,
		OIDCClientSecret: fakeIDP.Secret,
		OIDCName:         "Fake IdP",
		OIDCScopes:       []string{"openid", "profile", "email"},
		// Production-default auth rate limits: existing auth scenarios stay far
		// under them (1 bad login / 1 remind / 1 bad reset per fresh-DB scenario),
		// and the auth_rate_limit scenario deliberately exceeds them to freeze the
		// 429 envelope.
		RateLimitLogin:           5,
		RateLimitReset:           5,
		RateLimitRemind:          3,
		RateLimitRegister:        5,
		RateLimitWindow:          15 * time.Minute,
		RateLimitIP:              60,
		RateLimitIngest:          60,
		RateLimitClaimSetupToken: 5,
		RateLimitSync:            10,
		RateLimitBridgeStart:     30,
		RateLimitBridgeAnswer:    60,
		RateLimitBridgeSearch:    120,
		ImportBridges:            []model.ImportBridge{{ID: "example", Name: "Example", Origin: model.BridgeOrigin{Scheme: "https", Host: "bridge.example", Port: 443}}},
		// Production matcher defaults so the seeded queued tap adopts Txn1 by
		// the same rules a real instance applies.
		ImportMatchDays:       3,
		ImportTipDays:         5,
		ImportTipTolerancePct: 20,
		ImportTokenMinLength:  3,
		// Inactive accounts are deleted, so the current user carries a period and
		// its choices, and update-inactivity-period has a value to accept.
		InactiveUserMonths: 12,
		// Billing configured so create-billing-link pins its SUCCESS shape. The
		// admin token is the handoff signing key; the assertion it produces is
		// redacted by handoffRe (its exp is clock-derived).
		AdminToken: "0123456789abcdef0123456789abcdef",
		BillingURL: "https://pay.example.test/cloud/",
	}
	cfg.AppsUserInstallDisabled = hc.appsUserInstallOff
	cfg.AppsDisabled = hc.appsOff
	cfg.RateLimitApp = hc.appCeiling
	if hc.oauthServerOff {
		cfg.AppURL = "http://app.example.test"
	}

	Seed(t, db)

	rec := &recordingMailer{}
	seams := server.Seams{
		Clock:           clk,
		Avatars:         appuser.FixedAvatarPicker(appuser.DefaultAvatar),
		Mailer:          rec,
		ImportProviders: map[string]appimports.Provider{model.ImportProviderSimpleFIN: stubProvider{}, "bridge:example": stubProvider{}},
		ImportEBridges:  stubEBridge{},
		// Every discovery/token/JWKS/userinfo call for the fixed issuer above is
		// rewritten onto the fake's real loopback address.
		OAuthHTTPClient: &http.Client{Transport: fakeIDP.Transport(), Timeout: 10 * time.Second},
		// get-billing-access reaches the stub portal, never the network.
		BillingHTTPClient: &http.Client{Transport: billingAccessStub{key: cfg.AdminToken, now: clk.t}},
		// App manifests come from the stub, never the network.
		AppManifestFetcher: stubManifestFetcher{},
	}
	if hc.telegram {
		bot := ParityBot
		seams.Telegram = telegram.NewFake(bot)
		seams.TelegramBot = &bot
	}
	if hc.noPull {
		cfg.SimpleFINDisabled = true
		cfg.ImportBridges = nil
	}
	if hc.pendingShares {
		SeedPendingShares(t, db)
	}
	if hc.webPush {
		key, err := config.ParseWebPushKey(ParityVAPIDKey)
		if err != nil {
			t.Fatal(err)
		}
		seams.WebPush = &webpush.Fake{}
		seams.WebPushKey = key
		SeedWebPushTokens(t, db)
	}
	if hc.appAI {
		seams.AppAsker, seams.AppDecider = stubAI{}, stubAI{}
	}
	var handler http.Handler
	var recorder *appaudit.Recorder
	if hc.audit {
		api, _, workers, err := server.Build(cfg, db.Raw, seams)
		if err != nil {
			t.Fatal(err)
		}
		handler, recorder = api, workers.Audit
	} else {
		handler = server.BuildAPI(cfg, db.Raw, seams)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	// Redirects must be captured, not followed: the oauth callbacks answer with
	// a 302 to the SPA/app, and the test needs the Location header itself, not
	// whatever that target would return.
	client := srv.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	return &Harness{srv: srv, client: client, engine: db.Engine, clock: clk, db: db, mail: rec, minted: map[string]string{},
		pendingShares: hc.pendingShares, audit: recorder}
}

// ParityBot is the bot a WithTelegram harness reports as known.
var ParityBot = telegram.Bot{ID: 4242, Username: "econumo_parity_bot"}

// ParityVAPIDKey is the fixed VAPID private scalar a WithWebPush harness
// offers, so the public key get-settings reports is the same on every run.
const ParityVAPIDKey = "-Q_7RehgXVaHR-WozSYI6QeALGdTDSqIBFqodhHUuug"

type harnessConfig struct {
	telegram, appsUserInstallOff, appsOff, audit, oauthServerOff, webPush, pendingShares, noPull, appAI bool
	appCeiling                                                                                          int
	clock                                                                                               time.Time
}

// HarnessOption adjusts what NewHarness builds for one scenario.
type HarnessOption func(*harnessConfig)

// WithTelegram gives the server a fake Telegram client and a known bot, so
// connecting a chat is available. Without it the harness has no bot at all.
func WithTelegram() HarnessOption { return func(c *harnessConfig) { c.telegram = true } }

// WithAudit keeps the server's audit recorder (never started) so a test
// can flush what its requests recorded with FlushAudit.
func WithAudit() HarnessOption { return func(c *harnessConfig) { c.audit = true } }

// WithAppCeiling sets the per-grant request ceiling (ECONUMO_RATE_LIMIT_APP);
// without it the harness runs with none.
func WithAppCeiling(n int) HarnessOption { return func(c *harnessConfig) { c.appCeiling = n } }

// WithOAuthServerOff serves the instance from a plain-http public address,
// which turns the OAuth server off.
func WithOAuthServerOff() HarnessOption { return func(c *harnessConfig) { c.oauthServerOff = true } }

// FlushAudit writes everything the recorder holds; it needs WithAudit.
func (h *Harness) FlushAudit(t *testing.T) {
	t.Helper()
	if h.audit == nil {
		t.Fatal("FlushAudit needs a harness built WithAudit")
	}
	if err := h.audit.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// WithAppsUserInstallOff turns installing apps by their address off.
func WithAppsUserInstallOff() HarnessOption {
	return func(c *harnessConfig) { c.appsUserInstallOff = true }
}

// WithAppsOff turns embedded apps off (ECONUMO_APPS=false).
func WithAppsOff() HarnessOption { return func(c *harnessConfig) { c.appsOff = true } }

// WithWebPush offers web push with a fake push client and ParityVAPIDKey, and
// seeds the owner's second session and full-scope PAT (Auth "owner2", "pat").
func WithWebPush() HarnessOption { return func(c *harnessConfig) { c.webPush = true } }

// WithPendingShares seeds two more users on SharedAccount and the owner's
// mcp-scoped OAuth token (Auth "share_guest", "share_pending", "mcp").
func WithPendingShares() HarnessOption { return func(c *harnessConfig) { c.pendingShares = true } }

// WithClock runs the server at t instead of ClockTime. The seeded rows and
// sessions still derive from ClockTime, so t must stay within the sessions'
// lifetime.
func WithClock(t time.Time) HarnessOption { return func(c *harnessConfig) { c.clock = t } }

// WithAppAI gives the app AI routes stubAI as their provider, with reply
// schemas on.
func WithAppAI() HarnessOption { return func(c *harnessConfig) { c.appAI = true } }

// WithoutPullProviders switches SimpleFIN and every bridge off.
func WithoutPullProviders() HarnessOption { return func(c *harnessConfig) { c.noPull = true } }

// Seeded only by a WithPendingShares harness (SeedPendingShares).
const (
	ShareGuestID          = "0d000000-0000-0000-0000-000000000001"
	ShareGuestEmail       = "share-guest@example.test"
	ShareGuestToken       = "eco_ses_share-guest-seed-token-00000000000000000000"
	ShareGuestSessionID   = "77777777-7777-7777-7777-777777777771"
	SharePendingID        = "0d000000-0000-0000-0000-000000000002"
	SharePendingEmail     = "share-pending@example.test"
	SharePendingToken     = "eco_ses_share-pending-seed-token-000000000000000000"
	SharePendingSessionID = "77777777-7777-7777-7777-777777777772"
	McpToken              = "eco_oat_owner-mcp-token-000000000000000000000000000"
	McpTokenID            = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaab"
)

// SeedPendingShares adds, after Seed, a user with an accepted guest-role grant
// on SharedAccount, a user with an unaccepted grant on it, and an mcp-scoped
// OAuth token of the owner. The two users get no default options:
// DefaultOptions derives option ids from the first 8 characters of the user
// id, which these two share.
func SeedPendingShares(t testing.TB, db *dbtest.DB) {
	t.Helper()
	f := fixture.New(t, db).WithCrypto("")
	exp := ClockTime.Add(appuser.SessionTTL)
	for _, u := range []struct{ id, email, token, session string }{
		{ShareGuestID, ShareGuestEmail, ShareGuestToken, ShareGuestSessionID},
		{SharePendingID, SharePendingEmail, SharePendingToken, SharePendingSessionID},
	} {
		f.User(fixture.User{ID: u.id, Email: u.email, Name: "User " + u.id[:4], Password: SeedPassword})
		f.AccessToken(fixture.AccessToken{ID: u.session, UserID: u.id, Kind: model.TokenKindSession,
			TokenHash: appuser.HashAccessToken(u.token), UserAgent: "apiparity", ExpiresAt: &exp})
	}
	f.AccountAccess(SharedAccount, ShareGuestID, int(model.RoleGuest))
	f.AccountAccessPending(SharedAccount, SharePendingID, int(model.RoleUser))
	f.AccessToken(fixture.AccessToken{ID: McpTokenID, UserID: OwnerID, Kind: model.TokenKindOAuth,
		TokenHash: appuser.HashAccessToken(McpToken), Name: "Claude", Scope: string(model.TokenScopeMCP), ExpiresAt: &exp})
}

// Engine reports which engine ("sqlite" | "postgresql") this harness runs over.
func (h *Harness) Engine() string { return h.engine }

// LastResetCode returns the reset code from the most recently emailed message.
// Reset codes are hashed at rest, so the plaintext is only recoverable here.
func (h *Harness) LastResetCode(t *testing.T) string {
	t.Helper()
	m := resetCodeRe.FindStringSubmatch(h.mail.last.Text)
	if m == nil {
		t.Fatalf("no reset code found in email body: %q", h.mail.last.Text)
	}
	return m[1]
}

// URL returns the running server's base URL, for callers (e.g. mcpparity)
// that need to issue requests outside the REST Call/Replay helpers.
func (h *Harness) URL() string { return h.srv.URL }

// Token returns a live session token for a seeded user: the fixed fixture
// tokens for owner/guest, or (for any other user a test seeds itself) a
// deterministic session minted on first use. Deterministic raw tokens keep
// both engines' rows identical; the minted map keeps re-requests from
// violating the token_hash unique index.
func (h *Harness) Token(t *testing.T, userID, email string) string {
	t.Helper()
	switch userID {
	case OwnerID:
		return OwnerToken
	case GuestID:
		return GuestToken
	case ReadonlyID:
		return ReadonlyToken
	}
	if raw, ok := h.minted[userID]; ok {
		return raw
	}
	// Payload must be exactly 43 chars to match the production token shape:
	// "u" + 36-char uuid + 6 zeros.
	raw := "eco_ses_u" + userID + "000000"
	exp := ClockTime.Add(appuser.SessionTTL)
	fixture.New(t, h.db).AccessToken(fixture.AccessToken{
		UserID: userID, Kind: model.TokenKindSession,
		TokenHash: appuser.HashAccessToken(raw), UserAgent: "apiparity", ExpiresAt: &exp,
	})
	h.minted[userID] = raw
	return raw
}

// do issues an HTTP request to the harness server and returns the status code
// and the RAW response body bytes (not decoded), which is what the parity
// comparison diffs. token may be "" for public endpoints. rawBody wins over
// form, which wins over body, when more than one is non-nil (multipart-style
// requests supply rawBody directly; the oauth Apple callback supplies form).
// Redirects (3xx) are NOT followed (see the CheckRedirect override in
// NewHarness) — the body bytes are replaced with the Location header's value
// so the golden records the redirect target instead of an empty 3xx body.
func (h *Harness) do(t *testing.T, method, path, token string, body any, form url.Values, rawBody []byte, contentType string, idempotencyKey string) (int, []byte) {
	t.Helper()
	var rdr io.Reader
	switch {
	case rawBody != nil:
		rdr = bytes.NewReader(rawBody)
	case form != nil:
		rdr = strings.NewReader(form.Encode())
	case body != nil:
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, h.srv.URL+path, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	switch {
	case contentType != "":
		req.Header.Set("Content-Type", contentType)
	case form != nil:
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	case body != nil:
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	label := method + " " + path
	h.ObserveRequest(t, "before", label)
	resp, err := h.client.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	defer h.ObserveRequest(t, "after", label)
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return resp.StatusCode, []byte("Location: " + resp.Header.Get("Location"))
	}
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

// Call issues a single ad-hoc request outside the Call/Replay catalogue
// sequencing — used by scenarios that need per-request control (e.g. asserting
// an intermediate status before issuing the next call).
func (h *Harness) Call(t *testing.T, method, path, token string, body any) (int, []byte) {
	t.Helper()
	return h.do(t, method, path, token, body, nil, nil, "", "")
}

// Replay issues each call against the harness, returning per-call statuses and
// raw bodies. Owner/guest tokens are minted once per run (engine-independent:
// the seeded users and deterministic tokens are identical across engines).
func (h *Harness) Replay(t *testing.T, calls []Call) ([]int, [][]byte) {
	t.Helper()
	ownerTok := h.Token(t, OwnerID, OwnerEmail)
	guestTok := h.Token(t, GuestID, GuestEmail)
	readonlyTok := h.Token(t, ReadonlyID, ReadonlyEmail)

	statuses := make([]int, len(calls))
	bodies := make([][]byte, len(calls))
	for i, c := range calls {
		var tok string
		switch c.Auth {
		case "owner":
			tok = ownerTok
		case "guest":
			tok = guestTok
		case "readonly":
			tok = readonlyTok
		case "ingest":
			tok = IngestToken
		case "read":
			tok = ReadToken
		case "app":
			tok = AppToken
		case "appread":
			tok = AppReadToken
		case "appusers":
			tok = AppUsersToken
		case "appredirectread":
			tok = AppRedirectReadToken
		case "fullpat":
			tok = FullPATToken
		case "appnotify":
			tok = AppNotifyToken
		case "appai":
			tok = AppAIToken
		case "appreadonly":
			tok = AppReadonlyToken
		case "owner2":
			tok = OwnerToken2
		case "pat":
			tok = OwnerPAT
		case "share_guest", "share_pending", "mcp":
			if !h.pendingShares {
				t.Fatalf("[%s] auth %q needs a WithPendingShares harness", c.Label, c.Auth)
			}
			tok = map[string]string{"share_guest": ShareGuestToken, "share_pending": SharePendingToken, "mcp": McpToken}[c.Auth]
		case "":
			tok = ""
		default:
			t.Fatalf("[%s] unknown auth %q", c.Label, c.Auth)
		}
		path := c.Path
		if c.PathID != nil {
			if *c.PathID == "" {
				t.Fatalf("[%s] PathID is empty: the call that captures it failed or its response changed shape", c.Label)
			}
			path += *c.PathID
		}
		if c.Setup != nil {
			c.Setup(t, h)
		}
		statuses[i], bodies[i] = h.do(t, c.Method, path, tok, c.Body, c.Form, c.RawBody, c.ContentType, c.IdempotencyKey)
		if msgs := c.expectationFailures(statuses[i], bodies[i]); len(msgs) > 0 {
			t.Fatalf("[%s] %s: %s", c.Label, strings.Join(msgs, "; "), bodies[i])
		}
		if c.Check != nil {
			c.Check(t, bodies[i])
		}
		if c.CaptureIDInto != nil {
			if c.CapturePath != "" {
				*c.CaptureIDInto = extractPath(bodies[i], c.CapturePath)
			} else {
				*c.CaptureIDInto = extractItemID(bodies[i])
			}
		}
	}
	return statuses, bodies
}

// extractPath reads a string at a dot path of a JSON body ("" when absent).
func extractPath(body []byte, path string) string {
	var node any
	if err := json.Unmarshal(body, &node); err != nil {
		return ""
	}
	for _, part := range strings.Split(path, ".") {
		switch n := node.(type) {
		case map[string]any:
			node = n[part]
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(n) {
				return ""
			}
			node = n[i]
		default:
			return ""
		}
	}
	v, _ := node.(string)
	return v
}

// extractItemID pulls "data.item.id" out of a create-endpoint response —
// almost every CREATE result wraps the new entity as {item: {id, ...}}; a
// result that is the entity itself (debts) carries "data.id". Returns ""
// (a deliberately invalid id for any later call that dereferences it) if the
// call failed or the shape doesn't match, so a wiring mistake surfaces as a
// downstream "not found" rather than silently reusing a stale id.
func extractItemID(body []byte) string {
	var env struct {
		Data struct {
			Id   string `json:"id"`
			Item struct {
				Id string `json:"id"`
			} `json:"item"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return ""
	}
	if env.Data.Item.Id != "" {
		return env.Data.Item.Id
	}
	return env.Data.Id
}

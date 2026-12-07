# Embedded apps, PR 1: Platform backend — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship, dark, the server side of embedded apps: manifest storage and guarded fetching, the install record, the install lifecycle routes, the `write` token scope behind a reviewed default-deny route table, approval-bound one-time codes with their invalidation, the app launcher text route and CORS for app origins.

**Architecture:** Everything app-specific lives in the `authserver` feature (Econumo as an OAuth server); the install record is a new table next to the OAuth tables, the manifest is new columns on `oauth_clients`. The auth middleware gains a `write` scope gated by a method-and-path table in `internal/web/middleware`; the token's grant is resolved to its client and app origin by a glue decorator in `internal/server`, so `model.Principal` carries the app identity without the user feature knowing about apps. Server-side fetching moves to a shared `internal/infra/safefetch` package used by SimpleFIN and by the manifest fetcher.

**Tech Stack:** Go 1.27 (stdlib `net/http`, `log/slog`), sqlc (sqlite + pgsql generated packages), SQLite (modernc) and PostgreSQL (pgx), swaggo, the repo's apiparity/i18ntest/archtest guards.

**Spec:** `docs/superpowers/specs/2026-11-29-embedded-apps-design.md` (read ALL of it; "Hardening rules" wins over earlier sections; this plan is "Build order" item 1 only).

## Global Constraints

Every task's requirements implicitly include these. Spec text is quoted verbatim.

- Toolchain: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1` before any `go`/`make` command. Every task ends green on `go build ./... && go vet ./...` plus its own package tests (and the guard packages named in the task).
- Ships dark: "Ships dark: `ECONUMO_APPS_USER_INSTALL` defaults OFF in this PR and no global app has a manifest, so nothing is reachable. Existing OAuth behaviour and goldens unchanged." No existing golden file may change; only new goldens are added. Precisely: the new routes are registered and answer; `get-app-list` and `set-app-order` answer for any session (an empty list, an order of nothing); nothing is listed and nothing can be installed while `ECONUMO_APPS_USER_INSTALL` is off and no global client has an app URL. No task, migration or seed may attach a manifest or app URL to an existing client; apps exist only through `app:register --app-url`, `app:update --app-url` or a user install, and test fixtures create their own new clients.
- Out of scope for this PR: frontend, activity log, notifications (`send-app-notification`, `clear-app-notification`, `set-app-notifications`, the dot). The manifest's `notifications` flag is parsed, stored and is part of the permission snapshot; nothing else about notifications is built.
- Session only: "Every route in the table except `set-app-launcher` accepts only a `session` token of scope `full`; a PAT or an OAuth token gets the frozen 401. `model.Principal` carries no token kind, so the handler asks by token id through the user feature's `IsLiveSession` (NOT `IsTokenLive`, which is true for a personal token too), under the user row lock for the routes that write an approval or mint a code. These routes are app-denied."
- Frozen 401 texts: `"Access token not found"` (missing/malformed header) and `"Invalid access token"` (anything else). Every app refusal in the middleware uses `errs.NewUnauthorized("Invalid access token")`.
- Lock order: "Lock order stays users before client. A manifest refresh that invalidates cannot simply extend `UpdateGlobalApp`, which locks the client first: it follows `DisconnectApp`'s protocol (collect the affected users, lock them in id order, then the client, re-read, retry if the set grew), and the set now includes users who have an approval but no grant."
- Invalidation: "Invalidating an approval (manifest change, uninstall, `app:disconnect`, `app:delete`, reclaim, deactivate) deletes the user's outstanding codes for that client and revokes the grants and tokens in one transaction, serialized against minting."
- Permission snapshot: "The consent-bearing facts of a manifest are its origin, `access` and `notifications`. The install record stores the snapshot the user approved. Preview and install compare the whole snapshot; a refresh that changes any part of it invalidates approvals. Every check below is against the stored snapshot, never the live manifest."
- Codes: "A code row carries the approval it was issued under. The exchange refuses a code whose approval is no longer current, so nothing issued before an invalidation can turn into a grant after it." "No new top banner; no code or token is issued for an app before the user approved it."
- Default deny: "The write boundary is a reviewed table, default deny. ... A route not in it is denied, and the guard requires every registered route, conditional ones included (the desktop routes the parity scanner skips today), to be classified exactly once."
- Scopes: "The OAuth token insert accepts `write`; the gate that drops OAuth tokens when the OAuth server is disabled recognises it; `write` never becomes a scope a personal token can have; the redirect consent flow's scope selection is unchanged."
- "An app cannot widen its own access: access comes from the manifest the user approved." "No app, whatever it was granted, reaches account-security routes."
- Fetching: "Server-side fetches of user-supplied addresses go through the SSRF guard the SimpleFIN provider uses." "The SSRF-safe transport moves out of the SimpleFIN provider into `internal/infra` (a feature cannot import another feature), and is used for manifests, logos and every refresh. SimpleFIN's private-host override does not apply to apps." "Operator-registered addresses are trusted and skip the private-address guard, so a self-hoster can run an app on their LAN."
- "A failed or invalid fetch keeps the previous copy and logs a WARN with the client id; it never disables the app."
- Manifest and path limits: "Name at most 60 characters, description 200, translations only for the 11 known languages, the document at most 64 KB. Every path (manifest, `route`, `navigate`, a notification's `path`) starts with `/`, has no scheme, host, backslash, `..` segment or control character, and is at most 200 characters." Logo: "an SVG or PNG of at most 64 KB".
- `issue-app-code` "is sent WITHOUT an `Idempotency-Key`: it is not a retried write, a replay must return a code and not 409". The server needs no change for this (no key = no guard); do not add one.
- CORS: "the same CORS answer a configured `ECONUMO_CORS_ALLOW_ORIGIN` entry gets today: the origin reflected with `Vary: Origin` and the frozen method, header and max-age values." "Defence in depth: a request made with an app token that carries an `Origin` header other than that app's origin is refused with the frozen 401."
- Logging: "`client_id` and `grant_id` on the operation line; never the origin's query or the launcher text." Plus the repo rule: static messages, ids only, never PII, no bodies, no URLs with queries.
- Repo rules (CLAUDE.md): features never import features (authserver may import `internal/infra/*`, `internal/model`, `internal/shared/*` and the top-level `icons` package); migrations on both engines with the same version; `.sql` files ASCII-only, comments included; every new error code in `errs.AllCodes` and in all 11 `locales/*.json` (respect each catalogue's register: de Sie, nl u, fr vous, pt European); goldens regenerated only with `UPDATE_GOLDEN=1` and inspected, never hand-edited; Swagger `// @…` blocks on every new handler, then `make swagger`; comments only for exceptional scenarios and non-obvious why.
- Local test runs stay light (the changed packages, single guard packages); `make go-test` once in the last task; full suites run in CI.
- The next section, "Decisions taken where the spec leaves a choice", is part of these constraints: every task inherits it.

## Decisions taken where the spec leaves a choice

- Install table: `oauth_app_installs`, one row per (user, client), state `approved` or `uninstalled` only. No row = a global app installed but not approved / a user app whose approval was cleared. Clearing an approval deletes the `approved` row; `uninstalled` rows survive it.
- Approval revision: `approval_id`, a fresh UUIDv7 per approval (never a counter, so a cleared-then-reapproved install never repeats an id). Re-approving an unchanged, still-approved install keeps its id (idempotent).
- Manifest validated by a hand-written `Validate()` in `internal/model` (`model.ParseAppManifest`). Translations for unknown languages are dropped, not refused (forward compatibility); an icon name not in `icons/icons.json` is dropped.
- Stored manifest is the re-marshalled validated `model.AppManifest`, never the raw document.
- Logo is read only by `get-app-list` (separate query); `GetClient` never selects logo bytes. A logo that fails to download or validate on install leaves no logo; on refresh it keeps the previous copy.
- Trust: an app's address is trusted (no private-address guard) iff the client is global (operator-registered or made global by the operator).
- Redirect URI for the exchange: the code row's `redirect_uri` is the approved origin, and the exchange compares the presented `redirect_uri` to it (today's code). Nothing in `oauth_clients.redirect_uris` is needed for the exchange; the origin is still added there by the CLI and by install (spec), `--app-url` replaces the old origin in that list, `--no-app-url` leaves the list alone.
- Embeddable client auth: with `--app-url` the app is public unless `--confidential`; without `--app-url` today's rule stands (confidential unless `--public`).
- Launcher order: user option `apps_order`, comma-joined client ids, at most 50; `users_options.value` is widened to `TEXT` on PostgreSQL in this PR's migration (`VARCHAR(256)` fits six ids).
- Payload flags on the new routes are JSON booleans (`isGlobal`, `isInstalled`, `isApproved`, `notifications`), matching the existing `authserver` payloads (`isGlobal` is a bool in `get-connected-app-list`) rather than the 0/1 convention of older features.
- `ECONUMO_APPS_USER_INSTALL` is stored inverted as `AppsUserInstallDisabled` (env default false in this PR, so the field is true when unset); PR 2 only flips the env default. A zero `config.Config` (tests, apiparity) therefore has user install ON, which the apiparity scenarios rely on.
- Address normalisation: an https URL or a bare host; path, query and fragment are ignored; userinfo and non-ASCII hosts refused; host lower-cased; default port dropped; plain http only on loopback hosts.
- Fetch limits: 10 s total per request, manifest at `<origin>/.well-known/econumo.json` up to 64 KB, logo up to 64 KB with `Content-Type` `image/svg+xml` or `image/png` (PNG must start with the PNG signature), redirects followed only within the same origin, at most 3.
- Refresh cadence: a background poller checks hourly and refreshes apps whose last attempt (`app_manifest_checked_at`) is older than 24 h, and a broken app warns once a day. Before fetching, each process claims the app atomically (a conditional `UPDATE ... SET app_manifest_checked_at = now WHERE id = ? AND (app_manifest_checked_at IS NULL OR app_manifest_checked_at < ?)`); only the process whose update matched one row fetches, so two processes never fetch the same app in the same cycle. Explicit refreshes (`app:update --refresh`, `update-app`) do not claim; they fetch and stamp the time.
- Rate limits (per user, per `ECONUMO_RATE_LIMIT_WINDOW`, IP-exempt like the other per-user scopes): `app-install` 20 (preview, install by address, update-app), `app-code` 120, `app-launcher` 120 (keyed by user and client).
- `issue-app-code` refusals (no approval, stale approval, origin not the approved one) all answer `authserver.app_not_approved`, which the shell answers with the approval screen.
- `approve-app` carries the snapshot the user was shown (`{id, origin, access, notifications}`) and is refused with `authserver.manifest_changed` when it differs from the stored one.
- `revoke-connected-app` on a grant of an embeddable client also clears that user's approval and codes for the client through `invalidateApp` (scoped to the user and client); its shape and existing goldens are unchanged.
- Proxies: the guarded (untrusted) fetch client never uses an HTTP(S) proxy (`Transport.Proxy = nil`), because the dial check would otherwise see only the proxy's address; the trusted client keeps `http.ProxyFromEnvironment`. SimpleFIN keeps exactly today's behaviour in this PR (its transport keeps `ProxyFromEnvironment`, the pre-existing gap is left for a follow-up), so `GuardTransport` itself does not touch `Proxy`.
- The new CORS rule applies only to paths under `/api/v1/` (not `/mcp`, not `/health`); the origin set reloads at most once a minute, synchronously on the first request after expiry.

## Review Focus

1. A code minted before an invalidation (uninstall, access change, reclaim, re-approval) is exchanged after it and becomes a grant. Pinned by `TestExchange_RefusesCodeAfterApprovalCleared` and `TestExchange_RefusesCodeAfterReapproval` (Task 8) and `TestRevokeAllForUser_ClearsApprovalsAndCodes` (Task 4).
2. A `write` token reaches an account-security, sharing, credential or `authserver` route, `/mcp`, or a route added later without a classification. Pinned by `TestAuth_WriteScopeGate` and the five `TestGuard_App*` guards (Task 6), which every later route task must keep green.
3. A session-only route accepts a personal token or an OAuth token (the old `IsTokenLive` trap). Pinned by `TestAppRoutes_RefuseNonSession` (Task 7) and `TestIssueAppCode_RefusesNonSession` (Task 8).
4. A user-supplied address makes the server fetch a private address, follow a redirect to another host, or store an oversized or wrongly typed document/logo. Pinned by `TestNewClient_RefusesLoopbackByDefault`, `TestGet_RedirectToOtherOriginRefused` (Task 1) and `TestHTTPFetcher_*` (Task 5).
5. Invalidation misses a user who has an approval but no grant, or deadlocks against an exchange/approval. Pinned by `TestInvalidate_LocksApprovedUsersWithoutGrants` and `TestInvalidate_RetriesWhenAnApprovalForANewUserAppears` (Task 4); the existing `TestDeleteApp_Retries*`/`TestDisconnectApp_*` tests must stay unchanged and green.

---

### Task 1: Shared SSRF-guarded fetching (`internal/infra/safefetch`)

Also read: the Global Constraints and Decisions sections at the top of this plan.

**Files:**
- Create: `internal/infra/safefetch/safefetch.go`
- Create: `internal/infra/safefetch/safefetch_test.go`
- Modify: `internal/imports/simplefin/client.go` (drop `guardTransport`, `checkedRoundTripper`, `reservedNets`, `mustCIDRs`, `addressAllowed`, `resolveAllowed`, `errBlockedAddress`; `New` calls `safefetch.GuardTransport`)
- Delete: `internal/imports/simplefin/guard_test.go` (its two tests move to safefetch)

**Interfaces:**
- Consumes: nothing.
- Produces (package `safefetch`):
  ```go
  var ErrBlockedAddress = errors.New("address is not publicly routable")
  var ErrTooLarge = errors.New("response is larger than allowed")
  var ErrStatus = errors.New("unexpected response status")
  var ErrRedirect = errors.New("redirect to another origin refused")
  // GuardTransport refuses every address that is not globally routable (the SimpleFIN guard, unchanged; it leaves base.Proxy as it is).
  func GuardTransport(base http.RoundTripper) http.RoundTripper
  func AddressAllowed(ip net.IP) bool
  type Options struct {
      Timeout             time.Duration // whole request
      AllowPrivate        bool          // trusted (operator) addresses only
      SameOriginRedirects int           // 0 = never follow a redirect
  }
  // NewClient: AllowPrivate false -> a clone of http.DefaultTransport with Proxy = nil, wrapped by GuardTransport;
  // AllowPrivate true -> a clone keeping http.ProxyFromEnvironment, no guard.
  func NewClient(opts Options) *http.Client
  // Get GETs rawURL with the given Accept header ("" = none); non-200 -> ErrStatus; more than maxBytes -> ErrTooLarge.
  // contentType is the response header value.
  func Get(ctx context.Context, c *http.Client, rawURL, accept string, maxBytes int64) (body []byte, contentType string, err error)
  ```
  Errors returned by `Get` never contain the URL: `http.Client.Do` wraps every failure in a `*url.Error` whose text includes the full URL, so `Get` unwraps it and returns `urlErr.Err` (or a sentinel above), never the `*url.Error` itself.

- [ ] **Step 1: Write the failing tests** in `internal/infra/safefetch/safefetch_test.go`

```go
// moved verbatim from simplefin/guard_test.go, renamed to the new package's helpers
func TestResolveAllowed_RefusesReservedRanges(t *testing.T) // same 7 hosts; errors.Is(err, ErrBlockedAddress)
func TestResolveAllowed_AcceptsPublicAddress(t *testing.T)  // same 2 hosts; err == nil

func TestNewClient_RefusesLoopbackByDefault(t *testing.T) {
    hits := 0 // httptest server increments
    _, _, err := Get(ctx, NewClient(Options{Timeout: 5 * time.Second}), srv.URL, "", 1024)
    // want errors.Is(err, ErrBlockedAddress) and hits == 0
}
func TestNewClient_AllowPrivateFetches(t *testing.T) // AllowPrivate: true -> body "ok", contentType "text/plain; charset=utf-8"
func TestGet_TooLarge(t *testing.T)                  // 2049-byte body, maxBytes 2048 -> ErrTooLarge
func TestGet_Non200(t *testing.T)                    // 404 -> ErrStatus
func TestGet_RedirectToOtherOriginRefused(t *testing.T) {
    // two httptest servers (different ports = different origins); A redirects to B
    // Options{AllowPrivate: true, SameOriginRedirects: 3}: errors.Is(err, ErrRedirect), B hits == 0
}
func TestGet_SameOriginRedirectFollowed(t *testing.T)    // A "/a" -> "/b" on A, SameOriginRedirects 3 -> body of /b
func TestGet_NoRedirectsWhenZero(t *testing.T)           // SameOriginRedirects 0, same-origin 302 -> ErrStatus
func TestGet_ErrorNeverCarriesURL(t *testing.T)          // blocked and unreachable URLs with "?secret=x": err.Error() does not contain "secret"; errors.As(err, new(*url.Error)) is false
func TestGet_SendsAccept(t *testing.T)                   // accept "application/json" -> server sees that Accept header
func TestNewClient_GuardedIgnoresProxy(t *testing.T)     // t.Setenv("HTTPS_PROXY"/"HTTP_PROXY", counting proxy): guarded client's *http.Transport has Proxy == nil; a guarded Get of a blocked host -> ErrBlockedAddress and proxy hits == 0; AllowPrivate client's Proxy != nil
func TestGuard_HostResolvingPrivateRefused(t *testing.T) // lookupIPAddr seam returns [10.0.0.5] for "intranet.test": Get("http://intranet.test/") -> ErrBlockedAddress, dial seam never called
func TestGuard_RebindingRefusedAtDial(t *testing.T)      // lookupIPAddr returns [93.184.216.34] on call 1, [127.0.0.1] on call 2; dial seam records targets and fails:
                                                         // Get #1 dialed "93.184.216.34:80" (the checked IP, never the name); Get #2 -> ErrBlockedAddress, dial seam not called again
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/infra/safefetch/`
Expected: FAIL (package does not exist / undefined names).

- [ ] **Step 3: Implement `safefetch.go`** with the signatures above. Move the guard code from `simplefin/client.go` unchanged in behaviour (same reserved CIDRs, same "dial the checked address" rule, same `checkedRoundTripper` fallback). `NewClient` installs `GuardTransport(http.DefaultTransport)` unless `AllowPrivate`, sets `Timeout`, and a `CheckRedirect` that returns `ErrRedirect` for a different scheme+host+port and `http.ErrUseLastResponse` after `SameOriginRedirects` hops (or immediately when 0). `Get` reads `io.LimitReader(body, maxBytes+1)`. Resolution and dialing go through two unexported package variables, `lookupIPAddr` (default `net.DefaultResolver.LookupIPAddr`) and `dialContext` (default a `net.Dialer` with a 10 s timeout), so tests can script a rebinding resolver.

- [ ] **Step 4: Switch SimpleFIN** — `simplefin.New` keeps its own `http.Client` (60 s, never follows redirects) and only replaces `guardTransport(c.Transport)` with `safefetch.GuardTransport(c.Transport)`. `Options.AllowPrivateHosts` keeps meaning exactly what it means today and is not read by anything else. SimpleFIN's proxy behaviour is unchanged (its transport keeps `ProxyFromEnvironment`; see Decisions).

- [ ] **Step 5: Run tests**

Run: `go build ./... && go vet ./... && go test ./internal/infra/safefetch/ ./internal/imports/...`
Expected: PASS, including the unchanged `TestClient_RefusesPrivateAddressesByDefault` in `simplefin/client_test.go`.

- [ ] **Step 6: Commit**

```bash
git add internal/infra/safefetch internal/imports/simplefin
git commit -m "refactor: Move the SSRF-guarded transport into internal/infra/safefetch"
```

---

### Task 2: Model types, token scope, principal fields and error codes

Also read: the Global Constraints and Decisions sections at the top of this plan.

**Files:**
- Create: `internal/model/app.go`, `internal/model/app_test.go`
- Create: `internal/model/app_dto.go`, `internal/model/app_dto_test.go`
- Modify: `internal/model/authserver.go` (fields below)
- Modify: `internal/model/token.go` (`TokenScopeWrite`, `Principal` fields)
- Modify: `internal/model/token_test.go` (`TestParseTokenScope_RejectsWrite`)
- Modify: `internal/shared/errs/codes.go` (8 constants + `AllCodes`)
- Modify: `locales/{de,en,es,fr,it,nl,pl,pt,ru,uk,zh}.json` (`errors.authserver.*`)
- Modify: `internal/test/i18ntest/i18n_test.go` (`TestAppManifestLanguagesMatchSupported`)

**Interfaces:**
- Consumes: nothing.
- Produces (package `model`):
  ```go
  const TokenScopeWrite TokenScope = "write" // ParseTokenScope still accepts only full and ingest

  type Principal struct {
      UserID, TokenID vo.Id; Level AccessLevel; Scope TokenScope // existing
      GrantID   *vo.Id // set for an OAuth token minted for a grant
      ClientID  *vo.Id // the grant's client, resolved by the server's authenticator decorator
      AppOrigin string // the client's app origin; "" when the client is not embeddable
  }

  const (
      AppManifestVersion  = 1
      AppNameMax          = 60
      AppDescriptionMax   = 200
      AppManifestMaxBytes = 64 << 10
      AppLogoMaxBytes     = 64 << 10
      AppPathMax          = 200
      AppLauncherTextMax  = 40
      AppOrderMax         = 50
      AppLogoSVG          = "image/svg+xml"
      AppLogoPNG          = "image/png"
      AppInstallApproved    = "approved"
      AppInstallUninstalled = "uninstalled"
      AppManifestPath     = "/.well-known/econumo.json"
  )
  var AppManifestLanguages = []string{"en", "ru", "de", "fr", "it", "pt", "pl", "nl", "uk", "es", "zh"}
  var ErrAppManifestInvalid = errors.New("invalid app manifest")

  type AppManifest struct {
      Version       int               `json:"version"`
      Name          string            `json:"name"`
      Names         map[string]string `json:"names,omitempty"`
      Description   string            `json:"description,omitempty"`
      Descriptions  map[string]string `json:"descriptions,omitempty"`
      Logo          string            `json:"logo,omitempty"`
      Icon          string            `json:"icon,omitempty"`
      Website       string            `json:"website,omitempty"`
      Access        TokenScope        `json:"access"`
      Page          string            `json:"page"`
      Settings      string            `json:"settings,omitempty"`
      Notifications bool              `json:"notifications,omitempty"`
  }
  // ParseAppManifest: > AppManifestMaxBytes, bad JSON or Validate failure -> error wrapping ErrAppManifestInvalid.
  // Cleans name/description values with CleanAppText, drops translation keys outside AppManifestLanguages,
  // drops an icon not matching ^[a-z0-9_]{1,64}$, then validates.
  func ParseAppManifest(data []byte) (AppManifest, error)
  func (m AppManifest) Validate() error
  func (m AppManifest) LocalizedName(lang string) string        // Names[lang] or Name
  func (m AppManifest) LocalizedDescription(lang string) string
  func (m AppManifest) Permissions(origin string) AppPermissions
  func ValidAppPath(p string) bool
  func NormalizeAppOrigin(raw string) (string, error)
  func CleanAppText(s string) string // drops Cc and Cf runes, trims space

  type AppPermissions struct { Origin string; Access TokenScope; Notifications bool }
  type AppLogo struct { Type string; Data []byte }
  func (l AppLogo) DataURL() string // "data:<Type>;base64,<std base64>"
  type OAuthClientApp struct {
      Origin    string
      Manifest  AppManifest
      HasLogo   bool
      FetchedAt time.Time  // last successful fetch
      CheckedAt *time.Time // last attempt
  }
  type FetchedApp struct { Origin string; Manifest AppManifest; Logo *AppLogo }
  type OAuthAppInstall struct {
      UserID, ClientID vo.Id
      State            string          // AppInstallApproved | AppInstallUninstalled
      Approved         *AppPermissions // set iff State == AppInstallApproved
      ApprovalID       *vo.Id
      ApprovedAt       *time.Time
      LauncherText     string
      CreatedAt, UpdatedAt time.Time
  }
  func (i *OAuthAppInstall) IsApprovedFor(p AppPermissions) bool // nil-safe; approved state and *Approved == p
  type VisibleApp struct { Client OAuthClient; Logo *AppLogo; Install *OAuthAppInstall }
  ```
  `OAuthClient` gains `App *OAuthClientApp` (nil = not embeddable). `OAuthAuthorizationCode` gains `ApprovalID *vo.Id`.

  DTOs in `app_dto.go` (each request has a value-receiver `Validate() error` returning `errs.NewValidation("Validation failed", errs.FieldError{...})` with the existing exact strings: blank -> "This value should not be blank." `errs.CodeIsBlank`; uuid -> "This value is not a valid UUID." `errs.CodeInvalidUUID`; too long -> "This value is too long." `errs.CodeTooLong`; format -> "This value is not valid." `errs.CodeInvalidFormat`; choice -> "The value you selected is not a valid choice." `errs.CodeInvalidChoice`):
  ```go
  type PreviewAppRequest struct { URL string `json:"url"` }                 // url: blank, >2048 too long, NormalizeAppOrigin fails -> format
  type InstallAppRequest struct {                                          // exactly one of id/url
      ID string `json:"id"`; URL string `json:"url"`
      Access string `json:"access"`; Notifications bool `json:"notifications"` // with url: access read|write (choice)
  }                                                                        // both blank -> url blank; both set -> id format
  type AppIDRequest struct { ID string `json:"id"` }                        // update-app, uninstall-app
  type ApproveAppRequest struct {
      ID string `json:"id"`; Origin string `json:"origin"`; Access string `json:"access"`; Notifications bool `json:"notifications"`
  }
  type SetAppOrderRequest struct { IDs []string `json:"ids"` }              // > AppOrderMax too long; bad uuid; duplicate -> format (key "ids")
  type IssueAppCodeRequest struct {
      ID string `json:"id"`; CodeChallenge string `json:"codeChallenge"`; Origin string `json:"origin"` // all three required
  }
  type IssueAppCodeResult struct { Code string `json:"code"` }
  type SetAppLauncherRequest struct { Text string `json:"text"` }          // CleanAppText(Text) > AppLauncherTextMax runes -> too long
  type AppEmptyResult struct{}
  type AppView struct {
      ID string `json:"id"`; Name string `json:"name"`; Description string `json:"description"`
      Logo string `json:"logo"`; Icon string `json:"icon"`; Origin string `json:"origin"`
      Page string `json:"page"`; Settings string `json:"settings"`; Website string `json:"website"`
      Access string `json:"access"`; Notifications bool `json:"notifications"`; LauncherText string `json:"launcherText"`
      IsGlobal bool `json:"isGlobal"`; IsInstalled bool `json:"isInstalled"`; IsApproved bool `json:"isApproved"`
  }
  type AppPreviewResult struct {
      Origin string `json:"origin"`; Name string `json:"name"`; Description string `json:"description"`
      Logo string `json:"logo"`; Icon string `json:"icon"`; Website string `json:"website"`
      Access string `json:"access"`; Notifications bool `json:"notifications"`
      ExistingID string `json:"existingId"` // "" when the caller has no app at this origin
  }
  ```
  Error codes (constant name, catalogue key, exact English text in `locales/en.json`):
  | Constant | Key | English |
  |---|---|---|
  | `CodeAuthServerAppNotFound` | `authserver.app_not_found` | `App not found.` |
  | `CodeAuthServerAppNotApproved` | `authserver.app_not_approved` | `This app needs your approval before it can open.` |
  | `CodeAuthServerAppNotInstalled` | `authserver.app_not_installed` | `Install this app first.` |
  | `CodeAuthServerAppGlobal` | `authserver.app_global` | `Official apps are updated by the server.` |
  | `CodeAuthServerAppInstallDisabled` | `authserver.app_install_disabled` | `Installing apps by address is not available on this server.` |
  | `CodeAuthServerManifestUnavailable` | `authserver.manifest_unavailable` | `Econumo couldn't load this app. Check the address and try again.` |
  | `CodeAuthServerManifestInvalid` | `authserver.manifest_invalid` | `This address doesn't serve a valid Econumo app.` |
  | `CodeAuthServerManifestChanged` | `authserver.manifest_changed` | `The app changed since you looked at it. Review it again.` |

- [ ] **Step 1: Write the failing tests**

```go
// app_test.go
func TestParseAppManifest_Valid(t *testing.T)            // the spec's example (access "read") parses; Names["ru"] kept
func TestParseAppManifest_Refusals(t *testing.T) {       // each errors.Is(err, ErrAppManifestInvalid)
    // version 2; version missing; access "admin"; page missing; page "embed"; page "//evil.test/x";
    // page "/a/../b"; page "/a/%2e%2e/b"; page "/a\\b"; page with "\x01"; page of 201 bytes;
    // name "" ; name of 61 runes; description of 201 runes; names["ru"] of 61 runes;
    // website "http://evil.test" (non-loopback http); website "javascript:alert(1)"; document of 64<<10+1 bytes; "[]"
}
func TestParseAppManifest_DropsUnknownLanguagesAndBadIcon(t *testing.T) // names{"xx":"X","ru":"Р"} -> only "ru"; icon "Bad Icon!" -> ""
func TestParseAppManifest_IgnoresUnknownFields(t *testing.T)           // {"version":1,...,"launcher":{}} parses
func TestParseAppManifest_CleansText(t *testing.T)                     // name "  Sh‮are\n " -> "Share"
func TestValidAppPath(t *testing.T)                                    // "/", "/embed?x=1#y" ok; "", "x", "//h", "/..", "/a/..", "/\\", "/a\tb" refused
func TestNormalizeAppOrigin(t *testing.T) {
    // "share.example.test" -> "https://share.example.test"; "HTTPS://Share.Example.Test:443/x?y#z" -> "https://share.example.test";
    // "https://h.test:8443" -> "https://h.test:8443"; "http://localhost:9000" -> "http://localhost:9000";
    // refused: "http://h.test", "https://u:p@h.test", "https://xn--e1a.test" ok but "https://п.test" refused, "ftp://h.test", ""
}
func TestAppLogo_DataURL(t *testing.T)            // {AppLogoPNG, []byte{1,2}} -> "data:image/png;base64,AQI="
func TestOAuthAppInstall_IsApprovedFor(t *testing.T) // nil install, uninstalled, approved+different access, approved+equal
func TestAppManifest_LocalizedName(t *testing.T)  // Names{"ru":"Р"}: LocalizedName("ru") == "Р", LocalizedName("de") == Name; same for descriptions

// app_dto_test.go: one table per request type; each row asserts (field key, code, message), for example:
//   PreviewAppRequest{URL: ""}                    -> ("url", CodeIsBlank, "This value should not be blank.")
//   PreviewAppRequest{URL: "ftp://x.test"}        -> ("url", CodeInvalidFormat, "This value is not valid.")
//   InstallAppRequest{}                           -> ("url", CodeIsBlank, ...);  {ID: uuid, URL: "x.test"} -> ("id", CodeInvalidFormat, ...)
//   InstallAppRequest{URL: "x.test", Access: "admin"} -> ("access", CodeInvalidChoice, "The value you selected is not a valid choice.")
//   AppIDRequest{ID: "nope"}                      -> ("id", CodeInvalidUUID, "This value is not a valid UUID.")
//   ApproveAppRequest{ID: uuid, Origin: "", Access: "read"} -> ("origin", CodeIsBlank, ...)
//   SetAppOrderRequest{IDs: 51 uuids}             -> ("ids", CodeTooLong, "This value is too long."); duplicate -> ("ids", CodeInvalidFormat, ...)
//   IssueAppCodeRequest{ID: uuid, CodeChallenge: "", Origin: "https://a.test"} -> ("codeChallenge", CodeIsBlank, ...)
//   SetAppLauncherRequest{Text: 41 runes}         -> ("text", CodeTooLong, ...); 40 runes plus "\n‮" -> nil
// and a valid request of each type returns nil.

// token_test.go
func TestParseTokenScope_RejectsWrite(t *testing.T) // ParseTokenScope("write") returns an error

// i18ntest
func TestAppManifestLanguagesMatchSupported(t *testing.T) // sorted(model.AppManifestLanguages) == sorted(i18n.Supported)
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/model/ ./internal/test/i18ntest/`
Expected: FAIL (undefined names).

- [ ] **Step 3: Implement** the types and functions above in `app.go`/`app_dto.go`, the `token.go` and `authserver.go` fields, the 8 codes in `codes.go` and `AllCodes`, and the `errors.authserver.*` keys in all 11 catalogues (English as in the table; translate the others). `ValidAppPath` checks the path part (before `?`/`#`) for `..` segments both raw and after `url.PathUnescape`.

- [ ] **Step 4: Run tests**

Run: `go build ./... && go vet ./... && go test ./internal/model/ ./internal/test/i18ntest/ ./internal/shared/...`
Expected: PASS (`TestBackendCodesCovered`, `TestKeyParity`, `TestPlaceholderParity` included).

- [ ] **Step 5: Commit**

```bash
git add internal/model internal/shared/errs locales internal/test/i18ntest
git commit -m "feat: Embedded apps model: manifest, permission snapshot, install record, write scope"
```

---

### Task 3: Schema, sqlc queries and the authserver repository

Also read: the Global Constraints and Decisions sections at the top of this plan.

**Files:**
- Create: `internal/infra/storage/migrations/sqlite/20261208000000.sql`
- Create: `internal/infra/storage/migrations/pgsql/20261208000000.sql`
- Modify: `internal/infra/storage/sqlc/query/sqlite/oauth_server.sql`, `internal/infra/storage/sqlc/query/pgsql/oauth_server.sql`
- Regenerate: `internal/infra/storage/sqlc/gen/{sqlite,pgsql}/*` (`cd internal/infra/storage/sqlc && sqlc generate`)
- Modify: `internal/authserver/repository.go`, `internal/authserver/repo/repo.go`, `repo/sqlite.go`, `repo/pgsql.go`
- Modify: `internal/authserver/repo/repo_integration_test.go`
- Modify: `internal/test/fixture/entities.go` (`OAuthClient` app fields, `AccessToken.GrantID`, new `OAuthAppInstall`)
- Create: `internal/infra/storage/migrations/migration_20261208_test.go`, `internal/infra/storage/migrations/migration_20261208_pgsql_test.go`
- Modify: `internal/infra/storage/sqliteimport/sqliteimport.go` (`column.isBytea` from `data_type == "bytea"`; such a column keeps its `[]byte` instead of the `string(v)` conversion every other `[]byte` gets today, which would corrupt or refuse the binary logo), `internal/infra/storage/sqliteimport/import_test.go`

**Interfaces:**
- Consumes: Task 2 types (`model.OAuthClientApp`, `model.AppLogo`, `model.OAuthAppInstall`, `model.AppPermissions`, `model.VisibleApp`, `OAuthAuthorizationCode.ApprovalID`).
- Produces: the DDL below and these `authserver.Repository` methods (all run on `r.tx.Querier(ctx)`, so inside a caller's transaction when there is one):
  ```go
  SetClientApp(ctx context.Context, id vo.Id, app model.OAuthClientApp, logo *model.AppLogo, keepLogo bool) (int64, error) // keepLogo leaves app_logo/app_logo_type untouched
  ClearClientApp(ctx context.Context, id vo.Id) (int64, error)          // all app_* columns NULL
  MarkClientAppChecked(ctx context.Context, id vo.Id, now time.Time) error
  // ClaimAppCheck stamps app_manifest_checked_at = now only when it is NULL or older than checkedBefore; true when this call won.
  ClaimAppCheck(ctx context.Context, id vo.Id, checkedBefore, now time.Time) (bool, error)
  ListAppsDueForCheck(ctx context.Context, checkedBefore time.Time) ([]model.OAuthClient, error) // app_origin set and (checked_at NULL or < checkedBefore)
  ListAppOrigins(ctx context.Context) ([]string, error)                  // DISTINCT non-null app_origin
  ListVisibleApps(ctx context.Context, userID vo.Id) ([]model.VisibleApp, error) // embeddable, global or owned by userID, with logo and the user's install row; ORDER BY created_at, id
  FindUserAppByOrigin(ctx context.Context, userID vo.Id, origin string) (*model.OAuthClient, error) // global or owned; errs.NotFound when absent
  GetGrantApp(ctx context.Context, grantID vo.Id) (clientID vo.Id, appOrigin string, err error) // errs.NotFound when the grant is gone

  GetInstall(ctx context.Context, userID, clientID vo.Id) (*model.OAuthAppInstall, error) // errs.NotFound
  UpsertApprovedInstall(ctx context.Context, in *model.OAuthAppInstall) error // ON CONFLICT (user_id, client_id): state approved, snapshot, approval, launcher_text '' unless the approval id is unchanged, updated_at; created_at kept
  SetInstallUninstalled(ctx context.Context, userID, clientID vo.Id, now time.Time) error // upsert: state uninstalled, approval columns NULL, launcher_text ''
  DeleteUninstalledMark(ctx context.Context, userID, clientID vo.Id) (int64, error)
  DeleteClientApprovals(ctx context.Context, clientID vo.Id, userID *vo.Id) (int64, error) // state approved only
  DeleteUserApprovals(ctx context.Context, userID vo.Id) (int64, error)                     // state approved only, every client
  ListApprovedInstallUsers(ctx context.Context, clientID vo.Id) ([]vo.Id, error)
  SetLauncherText(ctx context.Context, userID, clientID vo.Id, text string, now time.Time) (int64, error) // approved rows only
  DeleteUserCodes(ctx context.Context, userID vo.Id) (int64, error)
  ```
  `GetClient`/`ListClients` hydrate `OAuthClient.App` (no logo bytes; `HasLogo` from `app_logo_type IS NOT NULL`). `InsertCode`/`GetCode`/`ConsumeCode` carry `approval_id`.

DDL — SQLite (`20261208000000.sql`); only nullable `ADD COLUMN`s and a new table, so no table rebuild is needed:

```sql
-- Embedded apps: an embeddable client keeps Econumo's copy of its manifest and
-- logo; oauth_app_installs is a user's approval of an app (or the mark that a
-- global app was uninstalled); a code issued for an app names the approval.
ALTER TABLE oauth_clients ADD COLUMN app_origin TEXT DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_manifest TEXT DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_logo BLOB DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_logo_type TEXT DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_manifest_fetched_at DATETIME DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_manifest_checked_at DATETIME DEFAULT NULL;
CREATE UNIQUE INDEX UNIQ_oauth_clients_owner_app_origin ON oauth_clients (owner_user_id, app_origin)
    WHERE app_origin IS NOT NULL AND is_global = false;

ALTER TABLE oauth_authorization_codes ADD COLUMN approval_id TEXT DEFAULT NULL;

CREATE TABLE oauth_app_installs
(
    user_id                  TEXT NOT NULL
    , client_id              TEXT NOT NULL
    , state                  TEXT NOT NULL
    , approved_origin        TEXT DEFAULT NULL
    , approved_access        TEXT DEFAULT NULL
    , approved_notifications BOOLEAN DEFAULT '0' NOT NULL
    , approval_id            TEXT DEFAULT NULL
    , approved_at            DATETIME DEFAULT NULL
    , launcher_text          TEXT DEFAULT '' NOT NULL
    , created_at             DATETIME NOT NULL
    , updated_at             DATETIME NOT NULL
    , PRIMARY KEY (user_id, client_id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , CHECK (state IN ('approved', 'uninstalled'))
    , CHECK (state <> 'approved' OR (approved_origin IS NOT NULL AND approved_access IN ('read', 'write') AND approval_id IS NOT NULL))
);
CREATE INDEX IDX_oauth_app_installs_client_id ON oauth_app_installs (client_id);
```

PostgreSQL (`20261208000000.sql`): the same statements with `UUID` for `user_id`, `client_id`, `approval_id` (both tables), `BYTEA` for `app_logo`, `TIMESTAMP(0) WITHOUT TIME ZONE` for the datetimes, `BOOLEAN NOT NULL DEFAULT false`, and additionally:

```sql
-- apps_order holds up to 50 client ids; VARCHAR(256) fits six.
ALTER TABLE users_options ALTER COLUMN value TYPE TEXT;
```

Query names to add (both engines, ASCII only, `;` at the end of the last line): `SetOAuthClientApp`, `SetOAuthClientAppKeepLogo`, `ClearOAuthClientApp`, `MarkOAuthClientAppChecked`, `ClaimOAuthClientAppCheck` (`:execrows`), `ListOAuthAppsDueForCheck`, `ListOAuthAppOrigins`, `ListVisibleOAuthApps` (LEFT JOIN `oauth_app_installs i ON i.client_id = c.id AND i.user_id = ?`, `WHERE c.app_origin IS NOT NULL AND (c.is_global = true OR c.owner_user_id = ?)`), `FindUserOAuthAppByOrigin`, `GetOAuthGrantApp`, `GetOAuthAppInstall`, `UpsertApprovedOAuthAppInstall`, `SetOAuthAppInstallUninstalled`, `DeleteOAuthAppUninstalledMark`, `DeleteClientOAuthAppApprovals`, `DeleteClientUserOAuthAppApprovals`, `DeleteUserOAuthAppApprovals`, `ListApprovedOAuthAppInstallUsers`, `SetOAuthAppLauncherText`, `DeleteUserOAuthCodes`. Extend `GetOAuthClient`, `ListOAuthClients`, `InsertOAuthCode`, `ConsumeOAuthCode`, `GetOAuthCode` with the new columns (never `app_logo` in the client selects).

- [ ] **Step 1: Write the failing repository tests** in `repo_integration_test.go` (run on `dbtest.New(t)`, so `DBTEST_ENGINE` picks the engine)

```go
func TestRepo_ClientAppRoundTrip(t *testing.T)     // SetClientApp with a PNG logo; GetClient: App.Origin, App.Manifest == input, HasLogo; ListVisibleApps returns logo bytes equal
func TestRepo_SetClientAppKeepLogo(t *testing.T)    // keepLogo=true with nil logo keeps the previous bytes; ClearClientApp -> GetClient App == nil
func TestRepo_OwnerOriginUnique(t *testing.T)       // two user clients, same owner, same app_origin -> second SetClientApp fails; a global client with the same origin succeeds
func TestRepo_InstallLifecycle(t *testing.T) {
    // UpsertApprovedInstall -> GetInstall state approved, Approved snapshot, ApprovalID;
    // SetLauncherText -> 1 row; DeleteClientApprovals(client, nil) -> GetInstall NotFound;
    // SetInstallUninstalled -> state uninstalled, Approved nil; DeleteClientApprovals keeps it (0 rows);
    // DeleteUninstalledMark -> NotFound; SetLauncherText on no approved row -> 0
}
func TestRepo_ListVisibleApps(t *testing.T)         // global app + own app visible with install joined; another user's app absent; non-embeddable absent
func TestRepo_DeleteUserApprovalsAndCodes(t *testing.T) // two clients approved + one uninstalled mark + codes: approvals 2, uninstalled kept, codes deleted
func TestRepo_CodeCarriesApprovalID(t *testing.T)   // InsertCode with ApprovalID; GetCode and ConsumeCode return it; nil stays nil
func TestRepo_GetGrantApp(t *testing.T)             // embeddable client -> origin; plain client -> ""; unknown grant -> NotFound
func TestRepo_ListAppsDueForCheck(t *testing.T)     // checked 25h ago listed, 1h ago not, never checked listed
func TestRepo_ClaimAppCheckOnlyOneWins(t *testing.T) // two ClaimAppCheck calls with the same checkedBefore: first true, second false; checked_at == first now
```
Upgrade coverage in `internal/infra/storage/migrations/migration_20261208_test.go` and `migration_20261208_pgsql_test.go` (follow `migration_20261129000000_test.go`: migrate to `20261207000000`, seed, migrate to head):
```go
func TestMigration20261208_KeepsExistingOAuthRows(t *testing.T) {
    // seeded before: a client, a grant, a code, an oauth access token with grant_id, a users_options row
    // after: all rows present and unchanged; client app_* columns NULL; code approval_id NULL; oauth_app_installs empty;
    // (pgsql) users_options.value accepts a 1900-character value
}
```
In `internal/infra/storage/sqliteimport/import_test.go` (needs PostgreSQL; CI runs it):
```go
func TestImport_CopiesAppLogoBytesAndInstalls(t *testing.T) {
    // source: an oauth_clients row with app_logo = PNG bytes containing 0x00, an oauth_app_installs row, a code with approval_id
    // after Import: target app_logo bytes equal the source's; the install row and the code's approval_id copied
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/authserver/repo/`
Expected: FAIL (undefined repository methods).

- [ ] **Step 3: Write both migrations, the queries, run `sqlc generate`, implement the querier methods** in `sqlite.go` (passthrough) and `pgsql.go` (conversion shim, nullable UUIDs handled like `owner_user_id`), and the `Repo` methods; add the `fixture` fields (`OAuthClient.AppOrigin/AppManifest/AppLogo/AppLogoType`, `AccessToken.GrantID`, `OAuthAppInstall{UserID, ClientID, State, Origin, Access, Notifications, ApprovalID, LauncherText}`).

- [ ] **Step 4: Run tests**

Run: `go build ./... && go vet ./... && go test ./internal/authserver/... ./internal/infra/storage/... ./internal/test/fixture/...`
Expected: PASS (`version_parity_test` included). If `DATABASE_TEST_PGSQL_URL` is set, also `DBTEST_ENGINE=postgresql go test ./internal/authserver/repo/`; otherwise CI covers PostgreSQL.

- [ ] **Step 5: Commit**

```bash
git add internal/infra/storage internal/authserver internal/test/fixture
git commit -m "feat: Embedded apps schema: manifest columns, install records, approval on codes"
```

---

### Task 4: The invalidation protocol (and the CLI grant-revoker bug fix)

Also read: the Global Constraints and Decisions sections at the top of this plan.

Two commits: first the bug fix to existing behaviour (Steps 1–5), so the PR description can name it on its own; then the invalidation protocol (Steps 6–10).

**Files:**
- Modify: `internal/cli/container.go` (`userSvc.SetMCPGrantRevoker(apps)`), `internal/cli/app_commands_test.go` (bug-fix test) — commit 1
- Create: `internal/authserver/invalidate.go`, `internal/authserver/invalidate_test.go` — commit 2
- Modify: `internal/authserver/apps.go` (`DisconnectApp`, `DeleteApp` become thin callers of `invalidateApp`; `disconnectApp`, `deleteApp`, `hasUnlockedUser`, `addGrantUsers` replaced or reused) — commit 2
- Modify: `internal/authserver/grants.go` (`RevokeAllForUser`, `RevokeConnectedApp`), `internal/authserver/grants_test.go`, `internal/authserver/api/endpoints_test.go` — commit 2

**Interfaces:**
- Consumes: Task 3 repository methods `DeleteClientApprovals`, `DeleteUserApprovals`, `ListApprovedInstallUsers`, `DeleteUserCodes`, `GetClient` (with `App`), existing `DeleteClientCodes`, `ListClientGrants`, `RevokeGrant`, `RevokeClientGrants`, `LockClient`; `Credentials.LockForOAuth`, `RevokeOAuthGrantTokens`.
- Produces (package `authserver`, unexported, used by Tasks 5, 7, 8):
  ```go
  type invalidation struct {
      scope  *vo.Id                          // nil: every user with a grant or an approval of the client
      actor  *vo.Id                          // always locked (the caller of a user route), even with no grant or approval
      before func(ctx context.Context) error // under the locks, after the user set is confirmed, before anything is dropped
      after  func(ctx context.Context) error // under the locks, after codes, approvals, grants and their tokens are gone
  }
  // invalidateApp returns how many live grants it revoked. One transaction per attempt:
  // lock users (scope/actor/collected, id order) via LockForOAuth, then LockClient; re-read
  // grants and approvals; retry (deleteAppAttempts) when a user outside the locked set appears,
  // else ErrAppBusy; before(); DeleteClientCodes(client, scope); DeleteClientApprovals(client, scope);
  // revoke grants (scope's or all) and RevokeOAuthGrantTokens each; after().
  func (s *Service) invalidateApp(ctx context.Context, clientID vo.Id, inv invalidation) (int, error)
  // errSkipInvalidation, returned by a before hook, means "the situation changed; do nothing": invalidateApp
  // rolls the attempt back (nothing was written) and returns (0, errSkipInvalidation); callers treat it as success.
  var errSkipInvalidation = errors.New("invalidation skipped")
  ```
  `DisconnectApp(ctx, id, userID)` = `invalidateApp(id, invalidation{scope: userID})`; `DeleteApp(ctx, id)` = `invalidateApp(id, invalidation{after: DeleteClient})`. Their signatures, return values and errors are unchanged. `RevokeAllForUser(ctx, userID)` (runs inside the reclaim/deactivate transaction, user row already locked) additionally calls `DeleteUserApprovals` and `DeleteUserCodes`; it still returns the revoked grant count.

  `RevokeConnectedApp(ctx, userID, grantID)` keeps its signature, request/response shape and errors (`authserver.grant_not_found` for a foreign, unknown or revoked grant). When the grant's client is embeddable (`client.App != nil`), it calls `invalidateApp(grant.ClientID, invalidation{scope: &userID, actor: &userID})` instead of `revokeGrant`, so the revoke also clears the user's approval for that client and deletes their outstanding codes; this revokes every grant the user holds for that client (a revoke must end the app's access, and any sibling grant would let it keep running). A non-embeddable client keeps today's single-grant `revokeGrant` path, so no existing golden moves.

- [ ] **Step 1: Write the failing bug-fix test** (in `internal/cli/app_commands_test.go`)

```go
func TestCLIReclaimAndDeactivateRevokeOAuthGrants(t *testing.T) {
    // two CLI users (createCLIUser), each with a live grant on a seeded client (seedUserApp)
    // runApp("user:change-password", emailA, "new-pw-123456") == 0 -> A's grant has revoked_at NOT NULL
    // runApp("user:deactivate", emailB) == 0 -> B's grant has revoked_at NOT NULL
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/cli/ -run TestCLIReclaimAndDeactivateRevokeOAuthGrants`
Expected: FAIL (revoked_at stays NULL: `SetMCPGrantRevoker` is unwired in the CLI container).

- [ ] **Step 3: Wire** `userSvc.SetMCPGrantRevoker(apps)` in `internal/cli/container.go` right after `apps` is built.

- [ ] **Step 4: Run tests**

Run: `go build ./... && go vet ./... && go test ./internal/cli/`
Expected: PASS.

- [ ] **Step 5: Commit (the bug fix, on its own)**

```bash
git add internal/cli
git commit -m "fix: CLI user:change-password and user:deactivate revoke OAuth grants"
```

- [ ] **Step 6: Write the failing invalidation tests**

```go
func TestInvalidate_LocksApprovedUsersWithoutGrants(t *testing.T) {
    // global embeddable client; user A has only an approved install, user B only a grant
    // DisconnectApp(ctx, c, nil): creds.locked == sorted([A, B]); GetInstall(A, c) NotFound; B's grant revoked; creds.revoked contains B's grant
}
func TestInvalidate_RetriesWhenAnApprovalForANewUserAppears(t *testing.T) {
    // repo wrapper: first ListApprovedInstallUsers call inserts an approval for user Late after returning
    // DeleteApp succeeds; creds.locked == [A] then sorted([A, Late]); client gone
}
func TestInvalidate_UserScopeKeepsOtherUsers(t *testing.T) // DisconnectApp(&A): A's approval, code and grant gone; B's approval, code and grant intact
func TestInvalidate_KeepsUninstalledMarks(t *testing.T)    // A has an uninstalled mark; DisconnectApp(nil) leaves it
func TestInvalidate_BeforeErrorRollsBack(t *testing.T)     // before returns errX: approvals, codes, grants untouched; err is errX
func TestInvalidate_BeforeSkip(t *testing.T)               // before returns errSkipInvalidation: (0, errSkipInvalidation), approvals, codes, grants untouched, after not called
func TestRevokeAllForUser_ClearsApprovalsAndCodes(t *testing.T) {
    // inside s.tx.WithTx: approvals on two clients, one uninstalled mark, a code -> approvals gone, mark kept, codes 0, grants revoked
}
func TestRevokeConnectedApp_EmbeddableClearsApprovalAndCodes(t *testing.T) {
    // embeddable global client; user A: approved install, two live grants, one outstanding code; user B: approval + grant
    // RevokeConnectedApp(A, grant1) == nil -> GetInstall(A) NotFound; codeCount(A) == 0; both A grants revoked (tokens too);
    // B's approval and grant intact; RevokeConnectedApp(A, grant1) again -> authserver.grant_not_found
}
func TestRevokeConnectedApp_PlainClientUnchanged(t *testing.T) // non-embeddable client, two grants of A: only the named grant revoked, the other stays live
```
In `internal/authserver/api/endpoints_test.go`:
```go
func TestRevokeConnectedApp_EmbeddableEndpoint(t *testing.T) // POST revoke-connected-app on an embeddable app's grant -> 200, data "{}"; get-connected-app-list -> "[]"
```

- [ ] **Step 7: Run to verify they fail**

Run: `go test ./internal/authserver/... -run 'Invalidate|RevokeAllForUser|RevokeConnectedApp'`
Expected: FAIL (approvals and codes untouched).

- [ ] **Step 8: Implement `invalidateApp`** and rewire `DisconnectApp`, `DeleteApp`, `RevokeAllForUser`, `RevokeConnectedApp`. Keep the existing first-read-outside / re-read-under-lock call pattern on `ListClientGrants` so the existing `grantInjectingRepo` tests still exercise the retry.

- [ ] **Step 9: Run tests**

Run: `go build ./... && go vet ./... && go test ./internal/authserver/... ./internal/cli/ ./internal/user/... ./internal/test/apiparity/`
Expected: PASS, with every existing `TestDeleteApp_*`, `TestDisconnectApp_*` and `authserver_connected_apps` golden unchanged.

- [ ] **Step 10: Commit**

```bash
git add internal/authserver
git commit -m "feat: One invalidation protocol for app approvals, codes and grants"
```

---

### Task 5: Manifest fetch, store and refresh; CLI; daily refresh

Also read: the Global Constraints and Decisions sections at the top of this plan.

**Files:**
- Create: `internal/authserver/manifest.go`, `internal/authserver/manifest_test.go`
- Create: `internal/authserver/manifest_fetch.go`, `internal/authserver/manifest_fetch_test.go`
- Create: `internal/authserver/refresher.go`
- Modify: `internal/authserver/usecase.go` (`fetcher ManifestFetcher` field), `internal/authserver/apps.go` (`ListApps`/`GetApp` unchanged; `RegisterGlobalApp` unchanged)
- Modify: `internal/cli/app_commands.go`, `internal/cli/app_commands_test.go`, `internal/cli/container.go`
- Modify: `internal/server/server.go` (`Seams.AppManifestFetcher`, `Workers.Apps`, wiring), `internal/serve/serve.go` (`workers.Apps.StartPolling(ctx)`)

**Interfaces:**
- Consumes: Task 4 `errSkipInvalidation`; Task 1 `safefetch.NewClient`, `safefetch.Get`, sentinels; Task 2 `model.ParseAppManifest`, `model.NormalizeAppOrigin`, `model.FetchedApp`, `model.AppLogo`, constants; Task 3 `SetClientApp`, `ClearClientApp`, `MarkClientAppChecked`, `ListAppsDueForCheck`, `UpdateGlobalClient`; Task 4 `invalidateApp`; `icons.Names`.
- Produces (package `authserver`):
  ```go
  type ManifestFetcher interface {
      // trusted skips the private-address guard (operator-registered addresses only).
      FetchManifest(ctx context.Context, origin string, trusted bool) (model.FetchedApp, error)
  }
  var ErrManifestUnavailable = errors.New("the app could not be reached")
  var ErrManifestInvalid = errors.New("the app's manifest is not valid")
  func NewHTTPManifestFetcher(seam *http.Client) ManifestFetcher // nil: guarded and trusted safefetch clients; non-nil (tests): used as-is for both
  func (s *Service) SetManifestFetcher(f ManifestFetcher)
  func (s *Service) RegisterEmbeddableApp(ctx context.Context, name, appURL string, redirectURIs []string, confidential bool) (model.OAuthClient, string, error)
  func (s *Service) SetAppURL(ctx context.Context, id vo.Id, appURL string) error // global only (ErrAppNotGlobal); invalidates every approval and grant
  func (s *Service) ClearAppURL(ctx context.Context, id vo.Id) error              // global only; invalidates; app columns cleared
  // RefreshApp reports whether the permission snapshot changed (approvals and grants were then invalidated).
  func (s *Service) RefreshApp(ctx context.Context, id vo.Id) (bool, error)
  // RefreshDueApps lists due apps, then for each calls ClaimAppCheck(id, now-ManifestRefreshInterval, now) and refreshes only the ones it won.
  func (s *Service) RefreshDueApps(ctx context.Context) int
  const ManifestRefreshInterval = 24 * time.Hour
  const ManifestCheckEvery = time.Hour
  type ManifestRefresher struct{ /* svc, every */ }
  func NewManifestRefresher(s *Service) *ManifestRefresher
  func (r *ManifestRefresher) StartPolling(ctx context.Context) // like currency.RateUpdater: once now, then every ManifestCheckEvery; no-op when !s.Enabled() or no fetcher
  ```
  `server.Seams` gains `AppManifestFetcher appauthserver.ManifestFetcher` (nil = `NewHTTPManifestFetcher(nil)`); `server.Workers` gains `Apps *appauthserver.ManifestRefresher`.

  HTTP fetcher behaviour: `GET <origin>/.well-known/econumo.json` through `safefetch.Get(ctx, c, url, "application/json", model.AppManifestMaxBytes)` on a client from `safefetch.NewClient(Options{Timeout: 10 * time.Second, AllowPrivate: trusted, SameOriginRedirects: 3})`. Transport failure, blocked address, non-200 or redirect -> `ErrManifestUnavailable`; `ErrTooLarge` or a `ParseAppManifest` error -> `ErrManifestInvalid`. An icon not in `icons.Names` is cleared. When `Logo` is set, fetch it (64 KB, type `image/svg+xml` or `image/png` by media type, PNG signature checked); any logo failure gives `Logo == nil` and no error.

  `RefreshApp`: fetch from the stored origin with `trusted = client.IsGlobal`. On error: `MarkClientAppChecked(now)`, `slog.WarnContext(ctx, "app manifest refresh failed", "client_id", id.String(), "err_type", "unavailable"|"invalid")`, return the error; the stored copy is untouched. On success, the comparison is made under the lock against the stored snapshot re-read there, never against the read taken before the fetch (a concurrent `--app-url` or a second refresher may have moved it): first a transaction holding `LockClient` re-reads the client; if the stored origin is no longer the one fetched, it stops (nothing written); if `Permissions` is unchanged it calls `SetClientApp` (keepLogo when the fetched logo is nil) and commits. Otherwise it rolls back and calls `invalidateApp(id, invalidation{before: re-read; return errSkipInvalidation if the origin moved, after: SetClientApp})`; `errors.Is(err, errSkipInvalidation)` maps to `(false, nil)`.

  CLI usage strings:
  ```
  app:register <name> [<redirect-uri>...] [--app-url <origin>] [--public] [--confidential]
  app:update <id> [--name <name>] [--redirect-uri <uri>]... [--app-url <origin> | --no-app-url | --refresh]
  ```
  `--app-url` makes redirect URIs optional (the origin is added); `--confidential` without `--app-url`, or `--app-url` with `--no-app-url`/`--refresh` together, is a usage error. `app:list` inserts columns `ORIGIN`, `ACCESS`, `FETCHED` (`-` for a non-embeddable app) immediately before `CONNECTIONS`, which stays the last column so the existing assertions in `TestAppListAndShow` (last field is the connection count) stay unchanged. `app:show` adds lines `Embeddable:` (`yes`/`no`), `Origin:`, `Access:`, `Manifest fetched:`. Audit lines carry ids only (`slog.Info("app-update", "client_id", ..., "refresh", true)`), never the origin.

- [ ] **Step 1: Write the failing tests**

```go
// manifest_test.go (fakeFetcher records (origin, trusted) and returns a canned FetchedApp or error)
func TestRegisterEmbeddableApp_PublicWithOrigin(t *testing.T)        // IsGlobal; SecretHash nil; App.Origin "https://notes.example.test"; RedirectURIs contains origin; fetcher trusted == true
func TestRegisterEmbeddableApp_Confidential(t *testing.T)            // secret returned; SecretHash set
func TestRegisterEmbeddableApp_FetchFailsStoresNothing(t *testing.T) // ErrManifestUnavailable; ListApps empty
func TestRefreshApp_SilentChangeKeepsApprovals(t *testing.T)         // new name: returns false; install row and grant intact; GetClient App.Manifest.Name updated
func TestRefreshApp_AccessChangeInvalidates(t *testing.T)            // read -> write: returns true; approvals gone; grants revoked; codes gone
func TestRefreshApp_NotificationsChangeInvalidates(t *testing.T)     // notifications false -> true: returns true; GetInstall NotFound; grant revoked
func TestRefreshApp_FailureKeepsCopyAndWarns(t *testing.T)           // error: App unchanged, CheckedAt set; captured slog WARN has client_id and no "notes.example.test"
func TestRefreshApp_UserAppIsUntrusted(t *testing.T)                 // owned client: fetcher trusted == false
func TestRefreshApp_LogoFailureKeepsPreviousLogo(t *testing.T)       // stored PNG, fetched Logo nil: ListVisibleApps logo bytes still the PNG
func TestRefreshApp_OriginMovedMeanwhileWritesNothing(t *testing.T)  // fetcher hook calls SetAppURL to another origin before returning: manifest of the new origin kept, returns false
func TestSetAppURL_MovesAndInvalidates(t *testing.T)                 // origin replaced in App and RedirectURIs; approvals gone
func TestClearAppURL_InvalidatesAndStopsEmbedding(t *testing.T)      // App == nil; RedirectURIs unchanged; grants revoked
func TestSetAppURL_RefusesUserApp(t *testing.T)                      // errors.Is(err, ErrAppNotGlobal)
func TestRefreshDueApps_OnlyDue(t *testing.T)                        // checked 25h ago refreshed, 1h ago skipped; returns 1
func TestRefreshDueApps_TwoProcessesFetchOnce(t *testing.T)          // two Services over one DB, one counting fetcher, both run RefreshDueApps concurrently: fetcher called once for the due app

// manifest_fetch_test.go (httptest on 127.0.0.1, trusted=true unless stated)
func TestHTTPFetcher_ReadsManifestAndPNGLogo(t *testing.T)    // Logo.Type == model.AppLogoPNG, Data equal
func TestHTTPFetcher_UntrustedRefusesLoopback(t *testing.T)   // trusted=false: ErrManifestUnavailable, 0 hits
func TestHTTPFetcher_OversizeManifestIsInvalid(t *testing.T)  // 64<<10+1 bytes: ErrManifestInvalid
func TestHTTPFetcher_Non200IsUnavailable(t *testing.T)        // 404 on the manifest path: errors.Is(err, ErrManifestUnavailable)
func TestHTTPFetcher_BadLogoTypeDropsLogo(t *testing.T)       // text/html logo: Logo nil, err nil
func TestHTTPFetcher_PNGWithoutSignatureDropped(t *testing.T) // image/png body "not a png": Logo nil, err nil
func TestHTTPFetcher_SVGLogoKept(t *testing.T)                // image/svg+xml "<svg ...>": Logo.Type == model.AppLogoSVG
func TestHTTPFetcher_UnknownIconDropped(t *testing.T)         // icon "not_an_icon_xyz" -> ""
func TestHTTPFetcher_RedirectToOtherOriginIsUnavailable(t *testing.T)

// internal/cli/app_commands_test.go (httptest manifest server; ECONUMO_URL="" as appDB sets)
func TestAppRegisterWithAppURL(t *testing.T)        // exit 0; "client_secret: none"; app:show prints "Embeddable: yes", "Origin: http://127.0.0.1:<port>", "Access: write"
func TestAppUpdateRefreshAndNoAppURL(t *testing.T)  // --refresh exit 0 after the served name changes (app:show shows new fetched time); --no-app-url -> "Embeddable: no"
func TestAppRegisterConfidentialNeedsAppURL(t *testing.T) // exit != 0, usage on stderr, no client stored
func TestAppListShowsOriginColumns(t *testing.T)    // header contains "ORIGIN", "ACCESS", "FETCHED" and its last field is "CONNECTIONS"; an embeddable row's last field is its connection count
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/authserver/ ./internal/cli/ -run 'Embeddable|RefreshApp|SetAppURL|ClearAppURL|RefreshDue|HTTPFetcher|AppRegisterWithAppURL|AppUpdateRefresh|AppRegisterConfidential|AppListShowsOrigin'`
Expected: FAIL (undefined names / unknown CLI flags).

- [ ] **Step 3: Implement** the service methods, the HTTP fetcher, the refresher, the CLI flags and output; in `internal/cli/container.go` call `apps.SetManifestFetcher(appauthserver.NewHTTPManifestFetcher(nil))`; in `server.Build` call `authSrv.SetManifestFetcher(seams.AppManifestFetcher or NewHTTPManifestFetcher(nil))` and return `Workers{..., Apps: appauthserver.NewManifestRefresher(authSrv)}`; in `serve.Run` call `workers.Apps.StartPolling(ctx)` next to `workers.Rates.StartPolling(ctx)`.

- [ ] **Step 4: Run tests**

Run: `go build ./... && go vet ./... && go test ./internal/authserver/... ./internal/cli/ ./internal/server/ ./internal/serve/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal/authserver internal/cli internal/server internal/serve
git commit -m "feat: Fetch, store and refresh app manifests; app:register/app:update --app-url"
```

---

### Task 6: `write` scope, token-to-app resolution, the app-access table and its guard

Also read: the Global Constraints and Decisions sections at the top of this plan.

**Files:**
- Create: `internal/web/middleware/appaccess.go`, `internal/web/middleware/appaccess_test.go`
- Modify: `internal/web/middleware/auth.go`, `internal/web/middleware/auth_scope_test.go`
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/access_tokens.sql` (`GetAccessTokenByHash` also selects `t.grant_id`), regenerate sqlc
- Modify: `internal/user/repo/accesstoken.go` (hash read hydrates `GrantID`; `InsertOAuthIfGeneration` accepts `write`), `internal/user/authenticate.go` (`Principal.GrantID`), `internal/user/repo/*_test.go`
- Create: `internal/authserver/appgrant.go` (+ test)
- Modify: `internal/server/glue_readscope.go`, `internal/server/glue_readscope_test.go`, `internal/server/server.go`
- Create: `internal/test/apiparity/app_access_guard_test.go`

**Interfaces:**
- Consumes: Task 2 `model.TokenScopeWrite`, `Principal.{GrantID,ClientID,AppOrigin}`; Task 3 `Repository.GetGrantApp`.
- Produces:
  ```go
  // package middleware
  type AppAccess int
  const (
      AppDenied  AppAccess = iota // zero value: an unknown route is denied
      AppAllowed
  )
  // AppAccessRoutes classifies every registered /api/v1 route for app tokens, keyed "METHOD /path".
  var AppAccessRoutes = map[string]AppAccess{ /* the table below, every row */ }
  const AppLauncherPath = "/api/v1/authserver/set-app-launcher"
  func ClientIDFromCtx(ctx context.Context) (vo.Id, bool)

  // package authserver
  func (s *Service) GrantApp(ctx context.Context, grantID vo.Id) (clientID vo.Id, appOrigin string, err error)

  // package server
  type GrantAppResolver interface {
      GrantApp(ctx context.Context, grantID vo.Id) (clientID vo.Id, appOrigin string, err error)
  }
  // NewOAuthScopeGate drops read and write tokens when the OAuth server is disabled and,
  // for a principal with a GrantID, fills ClientID and AppOrigin (grant gone -> 401 "Invalid access token").
  // It forwards IdempotencyProvider and StoredLanguageResolver like readScopeGate does today.
  func NewOAuthScopeGate(inner middleware.TokenAuthenticator, enabled bool, apps GrantAppResolver) middleware.TokenAuthenticator
  func NewReadScopeGate(inner middleware.TokenAuthenticator, enabled bool) middleware.TokenAuthenticator // = NewOAuthScopeGate(inner, enabled, nil)
  ```
  `server.go`: `authn := NewOAuthScopeGate(NewTimezoneTrackingAuthenticator(...), authSrv.Enabled(), authSrv)`.

  Middleware rules added to `AuthWith` (in this order; every refusal is `errs.NewUnauthorized("Invalid access token")` through the existing `deny`):
  1. Scope switch gains two admitting cases, after the existing four:
     - `(read || write) && p.AppOrigin != "" && r.Method == POST && r.URL.Path == AppLauncherPath`
     - `write && p.AppOrigin != "" && AppAccessRoutes[r.Method+" "+r.URL.Path] == AppAllowed`
     A `write` token is therefore refused on `/mcp`, on every denied or unknown route, and whenever its client is not embeddable.
  0. Attribution first: right after `Authenticate` succeeds, before the scope switch, the readonly 402 and every other early return, add `user_id`, and when set `client_id` (from `p.ClientID`) and `grant_id` (from `p.GrantID`), with `reqctx.AddLogAttr`, so a refused or 402 request of an OAuth token is attributed on the operation line.
  2. Origin check, right after the switch, for every scope (`read`, `write` and `mcp` alike): when `p.AppOrigin != ""` and the `Origin` header is non-empty and not exactly `p.AppOrigin` -> deny. Principals without an app origin (sessions, PATs, grant-less read tokens, grants of non-embeddable clients) are unaffected.
  3. When `p.ClientID != nil`, store it in the context (`ClientIDFromCtx`).
  The 402 rule and the idempotency guard (full scope only) are unchanged, so a `write` token of a readonly user gets 402 on app-allowed POSTs.

  **The app-access table (complete; every route registered today; `A` = app-allowed, `D` = app-denied).** Routes added by Tasks 7–9 are added there, all `D`.

  | Feature | Method and path | | Reason (rows marked **Judgement call** are the planner's calls, confirmed by the designer, for the product owner to scan) |
  |---|---|---|---|
  | account | `POST create-account`, `POST update-account`, `POST delete-account`, `GET get-account-list`, `POST move-account`, `POST create-folder`, `POST update-folder`, `POST hide-folder`, `POST show-folder`, `POST replace-folder`, `GET get-folder-list`, `POST move-folder` | A | |
  | account | `POST grant-access`, `POST accept-access`, `POST decline-access`, `POST revoke-access` | D | shares access |
  | authserver | `GET get-authorization-request`, `POST approve-authorization`, `POST decline-authorization`, `GET get-connected-app-list`, `POST revoke-connected-app` | D | every authserver route |
  | budget | `POST create-budget`, `POST delete-budget`, `POST archive-budget`, `POST unarchive-budget`, `POST reset-budget`, `GET get-budget`, `GET get-budget-list`, `GET get-budget-plan`, `GET get-transaction-list`, `POST create-folder`, `POST update-folder`, `POST delete-folder`, `POST move-folder`, `POST create-envelope`, `POST update-envelope`, `POST delete-envelope`, `POST remove-account`, `POST change-element-currency`, `POST set-limit`, `POST move-element`, `GET get-comment-list`, `POST create-comment`, `POST update-comment`, `POST delete-comment` | A | |
  | budget | `POST grant-access`, `POST accept-access`, `POST revoke-access`, `POST decline-access` | D | shares access |
  | budget | `POST update-budget` | D | **Judgement call:** its `accountIds` can add the caller's own private accounts to a shared budget (`internal/budget/crud.go` `planOwnMembership`, `savings_flag.go` `addMember`), which is a share, like `add-account` |
  | budget | `POST clone-budget` | D | **Judgement call:** the copy creates budget access grants for the source's other participants (`internal/budget/clone.go`), which delegates access |
  | budget | `POST add-account` | D | **Judgement call:** adding an account to a shared budget shows its transactions to the budget's other members, which is a share; `remove-account` only narrows sharing, so it stays allowed |
  | report | `GET /api/v1/report/get-flow-report`, `GET /api/v1/report/get-net-worth-report` | A | |
  | category | `POST create-category`, `POST update-category`, `POST archive-category`, `POST unarchive-category`, `POST delete-category`, `POST merge-category`, `POST move-category`, `POST sort-category-list`, `GET get-category-list` | A | |
  | connection | `GET get-connection-list`, `POST generate-invite`, `POST delete-invite`, `POST accept-invite`, `POST delete-connection` | D | reveals or delegates who may act for the account |
  | currency | `GET get-currency-list`, `GET get-currency-rate-list`, `POST create-currency`, `POST update-currency`, `POST delete-currency`, `POST hide-currency`, `POST show-currency`, `POST hide-all-currencies`, `POST show-all-currencies` | A | |
  | debt | `GET get-debt-list`, `GET get-debt`, `GET get-debt-forecast`, `POST create-debt`, `POST update-debt`, `POST delete-debt`, `POST mark-debt-paid-off`, `POST reopen-debt`, `POST move-debt`, `POST reconcile-debt`, `POST delete-debt-reconciliation`, `POST add-debt-rate-change`, `POST delete-debt-rate-change` | A | |
  | desktop | `GET get-profile-list`, `POST open-profile`, `POST create-profile`, `POST set-password`, `POST remove-password` | D | sign-in and profile credentials |
  | import | `GET get-queued-event-list`, `POST import-queued-event`, `POST skip-queued-event`, `POST unskip-queued-event`, `POST retry-event`, `POST discard-event`, `POST reimport-link`, `GET get-transaction-import-list`, `GET get-run-list`, `GET get-run`, `GET get-source-history`, `GET get-rule-list`, `POST create-rule`, `POST update-rule`, `POST delete-rule`, `POST preview-rule`, `POST apply-rule`, `GET get-suggestion-list`, `POST accept-suggestion`, `POST dismiss-suggestion`, `POST suggest-match-text` | A | **Judgement call:** queue, run history, rules and suggestions work on transactions already imported; they carry no credential and change no provider setup (the user's AI opt-out still governs `suggest-match-text`) |
  | import | `POST create-source`, `GET get-source-list`, `POST delete-source`, `POST link-account`, `POST ignore-account`, `POST unlink-account` | D | provider setup |
  | import | `POST claim-setup-token`, `GET get-credential-key`, `POST set-credential-key`, `POST list-external-accounts`, `POST sync-source` | D | import credentials (the bridge URL or its key travels in the request) |
  | import | `POST ingest-apple-wallet-event` | D | `import/ingest-*` |
  | label | `POST create-label`, `POST update-label`, `POST archive-label`, `POST unarchive-label`, `POST delete-label`, `POST merge-label`, `POST move-label`, `POST sort-label-list`, `GET get-label-list` | A | |
  | notification | `GET get-notification-list` | A | **Judgement call:** reading Inbox warnings is user data, not a notification setting or channel control |
  | notification | `GET get-settings`, `POST update-settings`, `POST start-channel-link`, `POST confirm-channel-link`, `POST cancel-channel-link`, `POST disconnect-channel` | D | notification settings and channel controls |
  | notification | `POST dismiss-notification` | D | in `ReadonlyAllowedPaths` (spec: every such route is app-denied) |
  | oauth | `GET get-provider-list`, `POST start-login`, `GET callback-google`, `GET callback-oidc`, `POST callback-apple`, `POST exchange-handoff`, `POST start-link`, `POST complete-link`, `GET get-identity-list`, `POST unlink-identity` | D | every oauth route |
  | onboarding | `POST save-categories`, `POST save-accounts`, `POST save-plan`, `POST finish-import`, `GET get-plan-suggestions`, `GET suggest-icon`, `POST apply-suggested-icon` | D | **Judgement call:** one-time setup flow owned by the Econumo shell (writes onboarding progress; AI-costed) |
  | payee | `POST create-payee`, `POST update-payee`, `POST archive-payee`, `POST unarchive-payee`, `POST delete-payee`, `POST merge-payee`, `POST move-payee`, `POST sort-payee-list`, `GET get-payee-list` | A | |
  | recurring | `GET get-recurring-transaction-list`, `POST create-recurring-transaction`, `POST update-recurring-transaction`, `POST delete-recurring-transaction`, `POST post-recurring-transaction`, `POST skip-recurring-transaction`, `POST complete-recurring-transaction`, `POST uncomplete-recurring-transaction` | A | |
  | system | `GET get-update-info` | D | **Judgement call:** instance administration, not user data; no app needs it |
  | tag | `POST create-tag`, `POST update-tag`, `POST archive-tag`, `POST unarchive-tag`, `POST delete-tag`, `POST merge-tag`, `POST move-tag`, `POST sort-tag-list`, `GET get-tag-list` | A | |
  | transaction | `POST create-transaction`, `POST update-transaction`, `POST move-transaction`, `POST delete-transaction`, `GET get-transaction-list`, `GET get-account-transaction-list`, `GET export-transaction-list` | A | |
  | transaction | `POST import-transaction-list`, `GET suggest-import-columns` | A | **Judgement call:** a CSV import is an ordinary bulk write of transactions with no credential involved; the column suggestion is its helper (AI opt-out applies) |
  | user | `GET get-user-data`, `GET get-option-list`, `POST update-budget`, `POST update-currency`, `POST update-name`, `POST update-avatar`, `POST update-report-period`, `POST update-language` | A | |
  | user | `POST login-user`, `POST register-user`, `POST remind-password`, `POST reset-password`, `POST confirm-email`, `POST resend-verification-code` | D | sign-in (public routes) |
  | user | `POST logout-user`, `GET get-session-list`, `POST revoke-session`, `POST revoke-other-sessions` | D | sessions |
  | user | `GET get-personal-token-list`, `POST create-personal-token`, `POST revoke-personal-token` | D | personal tokens |
  | user | `POST update-password`, `POST request-email-change`, `POST confirm-email-change`, `POST resend-email-change-code` | D | password and email change |
  | user | `POST create-billing-link`, `GET get-billing-access` | D | billing |
  | user | `POST update-analytics`, `POST update-ai`, `POST update-ai-suggestions` | D | analytics and AI privacy switches |
  | user | `POST update-last-seen-version`, `POST update-onboarding`, `POST complete-onboarding` | D | shell state and onboarding flow |

  Paths in the table are `/api/v1/<feature>/<action>` with the feature shown in the first column (`import` routes are under `/api/v1/import/`, `report` routes as written). Totals: 231 routes today (desktop included), 143 allowed, 88 denied (the implementer re-counts from the scan; the guard is the authority).

- [ ] **Step 1: Write the failing tests**

```go
// internal/web/middleware/auth_scope_test.go (scopedAuthn gains ClientID/AppOrigin fields)
func TestAuth_WriteScopeGate(t *testing.T) {
    // write, AppOrigin "https://notes.example.test":
    //   POST /api/v1/tag/create-tag -> 200; GET /api/v1/account/get-account-list -> 200
    //   POST /api/v1/user/update-password -> 401 body message "Invalid access token"
    //   GET /api/v1/user/get-session-list -> 401; POST /api/v1/connection/generate-invite -> 401
    //   POST /api/v1/tag/no-such-route -> 401; POST AppLauncherPath -> 200
    //   AuthWith(AllowMCPScope: true) POST /mcp -> 401
    // write, AppOrigin "": POST /api/v1/tag/create-tag -> 401
    // read, AppOrigin set: POST AppLauncherPath -> 200; POST /api/v1/tag/create-tag -> 401
    // read, AppOrigin "": POST AppLauncherPath -> 401
}
func TestAuth_AppTokenOriginCheck(t *testing.T) {
    // write+AppOrigin, header Origin "https://evil.example.test" -> 401; Origin == AppOrigin -> 200; no Origin -> 200
    // read, AppOrigin "" (grant-less), Origin "https://anything.test" on GET /api/v1/tag/get-tag-list -> 200
}
func TestAuth_AppTokenContextAndLog(t *testing.T) // ClientIDFromCtx == principal's; reqctx.LogAttrs contains client_id and grant_id
func TestAuth_RefusedOAuthRequestIsAttributed(t *testing.T) // ctx with reqctx.WithLogAttrs: write token on POST /api/v1/user/update-password -> 401 AND LogAttrs has user_id, client_id, grant_id; readonly write token on an allowed POST -> 402 AND the same attrs
func TestAuth_MCPTokenOriginCheck(t *testing.T)    // AuthWith(AllowMCPScope: true), mcp principal with AppOrigin "https://notes.example.test": POST /mcp with Origin "https://evil.example.test" -> 401; with no Origin -> 200; mcp principal without AppOrigin and any Origin -> 200
func TestAuth_WriteTokenOfReadonlyUserGets402(t *testing.T) // Level readonly, write+AppOrigin, POST /api/v1/tag/create-tag -> 402
func TestAuth_WriteTokenHasNoIdempotencyGuard(t *testing.T) // idempotency provider wired; write POST with Idempotency-Key twice -> both reach the handler

// appaccess_test.go
func TestAppAccessRoutes_ZeroValueDenies(t *testing.T) // AppAccessRoutes["POST /api/v1/x/y"] == AppDenied

// internal/test/apiparity/app_access_guard_test.go
func TestGuard_EveryRouteIsAppClassified(t *testing.T)     // scan internal/*/api/routes.go EXCLUDING only internal/admin (desktop INCLUDED); each "METHOD /path" is a key of AppAccessRoutes
func TestGuard_AppAccessTableHasNoStaleRoutes(t *testing.T) // every key of AppAccessRoutes is a scanned route
func TestGuard_ReadonlyAllowedPathsAreAppDenied(t *testing.T) // every ReadonlyAllowedPaths path: AppAccessRoutes["POST "+p] == AppDenied
func TestGuard_ReadScopePathsAreAppAllowed(t *testing.T)    // every ReadScopePaths path: AppAccessRoutes["GET "+p] == AppAllowed (get-user-data included)
func TestGuard_AppDenyCategories(t *testing.T) {
    // denied: every key under /api/v1/authserver/, /api/v1/oauth/, /api/v1/connection/, /api/v1/desktop/, /api/v1/import/ingest-;
    // every grant-access/accept-access/decline-access/revoke-access; every route mounted without auth( (public);
    // the named list: user logout-user, get-session-list, revoke-session, revoke-other-sessions, get-personal-token-list,
    // create-personal-token, revoke-personal-token, update-password, request-email-change, confirm-email-change,
    // resend-email-change-code, create-billing-link, get-billing-access, update-analytics, update-ai, update-ai-suggestions;
    // import create-source, delete-source, link-account, ignore-account, unlink-account, claim-setup-token,
    // get-credential-key, set-credential-key, list-external-accounts, sync-source;
    // notification get-settings, update-settings, start-channel-link, confirm-channel-link, cancel-channel-link, disconnect-channel
}

// internal/user/repo:
func TestInsertOAuthIfGeneration_AcceptsWrite(t *testing.T) // kind oauth, scope write, GrantID set, matching generation -> n == 1; row scope "write"
func TestInsertIfGeneration_RefusesWrite(t *testing.T)      // kind personal, scope write -> error, no row
func TestGetByHash_CarriesGrantID(t *testing.T)             // oauth token with grant_id G -> returned AccessToken.GrantID == G; session -> nil
// internal/user:
func TestAuthenticate_PrincipalCarriesGrantID(t *testing.T) // Authenticate(raw oauth token) -> Principal.GrantID == G, ClientID nil, AppOrigin ""
// internal/authserver:
func TestGrantApp(t *testing.T) // grant on embeddable client -> (client id, "https://notes.example.test"); on a plain client -> (client id, ""); unknown grant -> errs.NotFound
// internal/server/glue_readscope_test.go:
func TestOAuthScopeGate_DropsWriteWhenDisabled(t *testing.T)    // write principal, enabled=false -> Unauthorized "Invalid access token"
func TestOAuthScopeGate_ResolvesGrantApp(t *testing.T)          // GrantID set -> ClientID and AppOrigin from the fake resolver
func TestOAuthScopeGate_GrantGoneIsUnauthorized(t *testing.T)   // resolver NotFound -> Unauthorized "Invalid access token"
func TestOAuthScopeGate_NoGrantNoLookup(t *testing.T)           // GrantID nil -> resolver not called (session, PAT, grant-less read token)
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/web/middleware/ ./internal/server/ ./internal/user/... ./internal/authserver/ ./internal/test/apiparity/ -run 'WriteScope|AppToken|WriteToken|AppAccess|Guard_App|Guard_Every.*AppClassified|Guard_Readonly.*AppDenied|Guard_ReadScope.*AppAllowed|OAuthScopeGate|GrantApp|AcceptsWrite|RefusesWrite|CarriesGrantID'`
Expected: FAIL.

- [ ] **Step 3: Implement** the table (one literal map entry per route, grouped and commented by feature only where a reason is non-obvious, e.g. `budget/add-account`), the middleware rules, `ClientIDFromCtx`, the access-token query and repo changes, `Service.GrantApp`, `NewOAuthScopeGate`, and the `server.go` wiring.

- [ ] **Step 4: Run tests**

Run: `go build ./... && go vet ./... && go test ./internal/web/... ./internal/server/ ./internal/user/... ./internal/authserver/... ./internal/test/apiparity/ ./internal/test/archtest/`
Expected: PASS, and `git status internal/test/apiparity/testdata` shows no changed golden (existing `read_scope`, `authserver_*` scenarios unchanged).

- [ ] **Step 5: Commit**

```bash
git add internal/web internal/infra/storage/sqlc internal/user internal/authserver internal/server internal/test/apiparity
git commit -m "feat: write token scope behind a reviewed default-deny app-access table"
```

---

### Task 7: Install lifecycle routes

Also read: the Global Constraints and Decisions sections at the top of this plan.

**Files:**
- Create: `internal/authserver/install.go`, `internal/authserver/install_test.go`
- Create: `internal/authserver/api/apps.go` (handlers with Swagger blocks)
- Modify: `internal/authserver/api/routes.go`, `internal/authserver/api/endpoints_test.go` (stub `IsLiveSession`; new route tests)
- Modify: `internal/authserver/ports.go` (`Credentials.IsLiveSession`, `AppOrderStore`, rate scopes), `internal/authserver/usecase.go` (`SetUserInstall`, `SetAppOrderStore`), `internal/authserver/helpers_test.go` and `internal/authserver/oauthhttp/handler_test.go` (fake `IsLiveSession`)
- Create: `internal/user/apps_order.go` (+ test); Modify: `internal/model/user.go` (`OptionAppsOrder = "apps_order"`, `func (u *User) SetAppsOrder(value string, id vo.Id, now time.Time)`)
- Modify: `internal/config/config.go`, `internal/config/config_test.go`, `docs/full.env.example`
- Modify: `internal/server/server.go` (`SetUserInstall`, `SetAppOrderStore(userSvc)`, limiter scopes)
- Modify: `internal/web/middleware/auth.go` (`ReadonlyAllowedPaths` += `approve-app`, `uninstall-app`, `set-app-order`), `internal/web/middleware/appaccess.go` (7 rows, all `AppDenied`)
- Create: `internal/test/apiparity/catalogue_apps.go`, `internal/test/apiparity/fixture_apps.go`; Modify: `apiparity.go` (`Scenario.AppsUserInstallOff`), `harness.go` (option -> `cfg.AppsUserInstallDisabled = true`; `Seams.AppManifestFetcher` = stub), new goldens
- Regenerate: `internal/web/apidoc/docs/*` (`make swagger`)

**Interfaces:**
- Consumes: Tasks 2–6 (types, repository, `invalidateApp`, `RefreshApp`, fetcher, `ErrManifestUnavailable`/`ErrManifestInvalid`, table, `ClientIDFromCtx`).
- Produces:
  ```go
  // ports.go
  type Credentials interface { /* existing */ ; IsLiveSession(ctx context.Context, userID, tokenID vo.Id) (bool, error) }
  type AppOrderStore interface {
      GetAppOrder(ctx context.Context, userID vo.Id) ([]string, error)
      SetAppOrder(ctx context.Context, userID vo.Id, ids []string) error
  }
  const (
      RateScopeAppInstall  = "app-install"
      RateScopeAppCode     = "app-code"
      RateScopeAppLauncher = "app-launcher"
  )
  // usecase.go
  func (s *Service) SetUserInstall(enabled bool)
  func (s *Service) SetAppOrderStore(st AppOrderStore)
  // install.go (all refuse with 401 "Invalid access token" unless tokenID is a live session of userID)
  func (s *Service) ListUserApps(ctx context.Context, userID, tokenID vo.Id) ([]model.AppView, error)
  func (s *Service) PreviewApp(ctx context.Context, userID, tokenID vo.Id, req model.PreviewAppRequest) (model.AppPreviewResult, error)
  func (s *Service) InstallApp(ctx context.Context, userID, tokenID vo.Id, req model.InstallAppRequest) (model.AppView, error)
  func (s *Service) UpdateUserApp(ctx context.Context, userID, tokenID vo.Id, req model.AppIDRequest) (model.AppView, error)
  func (s *Service) UninstallApp(ctx context.Context, userID, tokenID vo.Id, req model.AppIDRequest) (model.AppEmptyResult, error)
  func (s *Service) ApproveApp(ctx context.Context, userID, tokenID vo.Id, req model.ApproveAppRequest) (model.AppView, error)
  func (s *Service) SetAppOrder(ctx context.Context, userID, tokenID vo.Id, req model.SetAppOrderRequest) (model.AppEmptyResult, error)
  // helpers used by Tasks 8 and 9
  func (s *Service) lockLiveSession(ctx context.Context, userID, tokenID vo.Id) (generation int64, err error) // LockForOAuth then IsLiveSession
  func (s *Service) requireLiveSession(ctx context.Context, userID, tokenID vo.Id) error                  // plain read, no lock
  func (s *Service) visibleApp(ctx context.Context, userID, clientID vo.Id) (*model.OAuthClient, error)    // app_not_found unless embeddable and (global or owned by userID)
  func (s *Service) appView(c model.OAuthClient, logo *model.AppLogo, in *model.OAuthAppInstall, lang string) model.AppView
  // internal/user/apps_order.go: *user.Service implements AppOrderStore (row-locked write through SetAppsOrder; value comma-joined)
  // config: AppsUserInstallDisabled bool // ECONUMO_APPS_USER_INSTALL (default false in this PR) inverted; strict bool parse
  ```
  Routes (in `routes.go`, all wrapped in `auth(...)`):
  ```
  GET  /api/v1/authserver/get-app-list      -> model.AppView list (HandleNoBody)
  POST /api/v1/authserver/preview-app       -> model.AppPreviewResult
  POST /api/v1/authserver/install-app       -> model.AppView
  POST /api/v1/authserver/update-app        -> model.AppView
  POST /api/v1/authserver/uninstall-app     -> model.AppEmptyResult
  POST /api/v1/authserver/approve-app       -> model.AppView
  POST /api/v1/authserver/set-app-order     -> model.AppEmptyResult
  ```
  Handlers read `tokenID` from `middleware.TokenIDFromCtx`. Swagger: `@Tags AuthServer`, 200/400/401/500 on every route; 402 only on `preview-app`, `install-app`, `update-app` (the ordinary writes); NO 402 on `approve-app`, `uninstall-app`, `set-app-order`, which join `ReadonlyAllowedPaths` (`TestGuard_EveryRestrictedPostDocuments402` rejects a 402 there); 429 on `preview-app`, `install-app`, `update-app`.

  Behaviour the tests pin:
  - Disabled server (`!Enabled()`): `ListUserApps` returns `[]`; every other method returns `CodeAuthServerDisabled`.
  - `PreviewApp`: user install off -> `CodeAuthServerAppInstallDisabled`; limiter `RateScopeAppInstall` keyed by user id; fetch untrusted; `ErrManifestUnavailable` -> `CodeAuthServerManifestUnavailable`, `ErrManifestInvalid` -> `CodeAuthServerManifestInvalid` (validation errors, 400); stores nothing; `ExistingID` set when `FindUserAppByOrigin` finds one.
  - `InstallApp` by `url`: as preview, then refuse with `CodeAuthServerManifestChanged` unless the fetched `Permissions(origin)` equals `{origin, req.Access, req.Notifications}`; an existing own or global app at that origin is returned unchanged (a global one with an uninstalled mark has the mark deleted); otherwise one transaction: `lockLiveSession`, re-check `FindUserAppByOrigin`, `InsertClient` (public, `OwnerUserID` = user, `IsGlobal` false, `RedirectURIs` `[origin]`, `LastUsedAt` now, `Name` = manifest name), `SetClientApp`, `UpsertApprovedInstall` with a new `approval_id`. By `id`: client must be global and embeddable (else `CodeAuthServerAppNotFound`); `lockLiveSession`, `DeleteUninstalledMark`; not rate limited.
  - `UpdateUserApp`: global -> `CodeAuthServerAppGlobal`; foreign/unknown -> `CodeAuthServerAppNotFound`; rate limited like preview; `RefreshApp` errors mapped as in preview.
  - `UninstallApp`: user-installed (owned) -> `invalidateApp(id, {actor: &user, before: session check, after: DeleteClient})`; global -> `invalidateApp(id, {scope: &user, actor: &user, before: session check, after: SetInstallUninstalled})`; foreign -> `CodeAuthServerAppNotFound`.
  - `ApproveApp`: one transaction: `lockLiveSession`, `ShareLockClient`, re-read client (`visibleApp`), uninstalled mark -> `CodeAuthServerAppNotInstalled`, request snapshot `{Origin, Access, Notifications}` != stored `Permissions` -> `CodeAuthServerManifestChanged`; already approved for the same snapshot -> unchanged (same `approval_id`); else `UpsertApprovedInstall` with a new id. No access-level check (a readonly user may approve either access).
  - `SetAppOrder`: keeps only ids of visible apps, in the given order; `AppOrderStore.SetAppOrder`.
  - `ListUserApps`: `ListVisibleApps`, localized with `reqctx.Language(ctx)`; ordered by `GetAppOrder` first, then the rest in list order; an uninstalled global app is listed with `IsInstalled` false; `Logo` is `AppLogo.DataURL()` or ""; `IsApproved` = `install.IsApprovedFor(stored Permissions)`.
  - Rate limiter entries in `server.go`: `RateScopeAppInstall: 20`, `RateScopeAppCode: 120`, `RateScopeAppLauncher: 120`, each also in `limiterIPExempt`.

- [ ] **Step 1: Write the failing tests**

```go
// install_test.go (fakeFetcher; fakeCreds gains liveSessions map and IsLiveSession)
func TestAppRoutes_RefuseNonSession(t *testing.T) // IsLiveSession false: each of the 7 methods returns *errs.UnauthorizedError with Msg "Invalid access token"; nothing stored
func TestListUserApps_LocalizedOrderedAndUninstalledListed(t *testing.T) // reqctx.WithLanguage(ctx,"ru") -> Names["ru"]; order from the fake AppOrderStore; uninstalled global IsInstalled false; Logo prefix "data:image/png;base64,"
func TestListUserApps_DisabledServerIsEmpty(t *testing.T)
func TestPreviewApp_DisabledInstall(t *testing.T)            // SetUserInstall(false): hasCode(err, errs.CodeAuthServerAppInstallDisabled)
func TestPreviewApp_MapsFetchErrors(t *testing.T)           // unavailable / invalid codes; fetcher trusted == false
func TestPreviewApp_ReportsExisting(t *testing.T)           // ExistingID == own app id
func TestInstallApp_ByAddressStoresClientAndApproval(t *testing.T) // OwnerUserID user, !IsGlobal, SecretHash nil, LastUsedAt set, RedirectURIs [origin]; GetInstall approved, snapshot equal, ApprovalID set
func TestInstallApp_SnapshotDiffers(t *testing.T)           // req access read vs fetched write -> CodeAuthServerManifestChanged; notifications differ -> same; no client stored
func TestInstallApp_ExistingReturnedNoSecondClient(t *testing.T)
func TestInstallApp_ByIDPutsGlobalBack(t *testing.T)        // uninstalled mark deleted; IsInstalled true, IsApproved false
func TestInstallApp_RateLimited(t *testing.T)               // limiter fake returns errs.NewTooManyRequestsRetryAfter -> same error back, fetcher not called
func TestUninstallApp_GlobalRevokesOnlyThisUser(t *testing.T) // user's approval, launcher text, codes, app grant AND redirect-flow grant revoked; other user's untouched; mark uninstalled
func TestUninstallApp_UserAppDeletesClient(t *testing.T)
func TestUninstallApp_Foreign(t *testing.T)                 // CodeAuthServerAppNotFound
func TestUpdateUserApp_GlobalRefused(t *testing.T)          // CodeAuthServerAppGlobal
func TestApproveApp_StoresSnapshotAndIsIdempotent(t *testing.T) // second call same ApprovalID
func TestApproveApp_SnapshotMismatch(t *testing.T)          // CodeAuthServerManifestChanged
func TestApproveApp_UninstalledGlobal(t *testing.T)         // CodeAuthServerAppNotInstalled
func TestSetAppOrder_KeepsVisibleOnly(t *testing.T)         // ids [foreign app, own app, random uuid, Notes] -> fake store receives [own app, Notes]

// api/endpoints_test.go
func TestAppEndpoints_RequireAuth(t *testing.T) // every new route without a token -> 401
func TestAppEndpoints_RefusePersonalToken(t *testing.T) // stubCreds.IsLiveSession false -> 401 "Invalid access token" on get-app-list and approve-app

// internal/user/apps_order_test.go: TestAppOrderRoundTrip (dbtest.New, so it runs on PostgreSQL under DBTEST_ENGINE=postgresql in CI: 50 UUIDs, 1849 characters, stored and read back in order; would fail on the old VARCHAR(256))
// internal/config/config_test.go: TestLoad_AppsUserInstall (unset -> AppsUserInstallDisabled true; "true" -> false; "maybe" -> error)
```
apiparity (`catalogue_apps.go`; the first call's `Setup` runs `SeedEmbeddedApp(t, h)` from `fixture_apps.go`, which inserts the global embeddable client `AppGlobalClientID = "e1000000-0000-0000-0000-000000000003"` named "Notes", origin `https://notes.example.test`, access `write`, a 67-byte PNG logo; the stub fetcher serves `https://calendar.example.test` (access `read`), fails `https://down.example.test` as unavailable and `https://broken.example.test` as invalid):
```
scenario apps_lifecycle:
  get-app-list (owner) | err:get-app-list-read-token (read) | approve-app (owner, Notes snapshot)
  err:approve-app-snapshot-mismatch (owner, access read) | approve-app-readonly (readonly)
  preview-app (owner, https://calendar.example.test) | err:preview-app-readonly (readonly -> 402)
  err:preview-app-unavailable | err:preview-app-invalid | err:preview-app-blank-url
  install-app (owner, calendar, access read; CaptureIDInto calendarID, CapturePath "data.id")
  install-app-again-returns-existing | err:install-app-changed (access write)
  update-app (owner, calendarID) | err:update-app-global (owner, Notes)
  set-app-order (owner, [calendarID, Notes]) | get-app-list-ordered (owner)
  uninstall-app-global (owner, Notes) | get-app-list-after-uninstall (owner)
  install-app-by-id (owner, Notes) | err:uninstall-app-foreign (guest, calendarID)
  uninstall-app-user-app (owner, calendarID) | get-app-list-guest (guest)
scenario apps_user_install_disabled (AppsUserInstallOff: true):
  err:preview-app-disabled (owner) | err:install-app-disabled (owner)
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/authserver/... ./internal/user/ ./internal/config/ -run 'App|AppsUserInstall'`
Expected: FAIL.

- [ ] **Step 3: Implement** the service methods, ports, handlers, routes, `ReadonlyAllowedPaths` additions, table rows, config field (`getBoolStrict("ECONUMO_APPS_USER_INSTALL", false)`), the `docs/full.env.example` entry beside the SimpleFIN ones:
```
# Let users install apps by their address (Settings > Apps). Off in this
# release; official apps registered with app:register --app-url always work.
#ECONUMO_APPS_USER_INSTALL=false
```
the user option, the `server.go` wiring, the apiparity scenarios and stub; then `make swagger` and `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ -run 'TestSmoke_Catalogue/apps_'` (adjust `-run` to the suite's subtest naming) and inspect every new golden.

- [ ] **Step 4: Run tests**

Run: `go build ./... && go vet ./... && go test ./internal/authserver/... ./internal/user/... ./internal/config/ ./internal/server/ ./internal/web/... ./internal/test/apiparity/ ./internal/test/i18ntest/ && make swagger-check`
Expected: PASS (`TestGuard_EveryRouteHasScenario`, `TestGuard_ReadonlyAllowedPathsAreRealRoutes`, `TestGuard_EveryAuthenticatedRouteDocuments401And500`, `TestGuard_EveryRestrictedPostDocuments402`, the Task 6 app guards); only new golden files appear in `git status`.

- [ ] **Step 5: Commit**

```bash
git add internal docs/full.env.example
git commit -m "feat: App install lifecycle routes (list, preview, install, update, uninstall, approve, order)"
```

---

### Task 8: `issue-app-code` and the exchange extension

Also read: the Global Constraints and Decisions sections at the top of this plan.

**Files:**
- Create: `internal/authserver/appcode.go`, `internal/authserver/appcode_test.go`
- Modify: `internal/authserver/token.go` (`exchange`)
- Modify: `internal/authserver/api/apps.go`, `internal/authserver/api/routes.go`
- Modify: `internal/web/middleware/auth.go` (`ReadonlyAllowedPaths` += `issue-app-code`), `internal/web/middleware/appaccess.go` (`POST /api/v1/authserver/issue-app-code`: `AppDenied`)
- Create: `internal/server/apps_session_test.go`, `internal/server/apps_race_pgsql_test.go`
- Modify: `internal/test/apiparity/catalogue_apps.go`, `internal/test/apiparity/normalize.go` (redact a 43-character string value of a JSON `"code"` key), new goldens
- Regenerate: Swagger docs

**Interfaces:**
- Consumes: Task 7 `lockLiveSession`, `visibleApp`, `RateScopeAppCode`; Task 3 `GetInstall`, `InsertCode` with `ApprovalID`, `ShareLockClient`, `MarkClientUsed`; existing `validChallenge`, `newSecret`, `retireExcessGrants`.
- Produces:
  ```go
  func (s *Service) IssueAppCode(ctx context.Context, userID, tokenID vo.Id, req model.IssueAppCodeRequest) (model.IssueAppCodeResult, error)
  // POST /api/v1/authserver/issue-app-code -> model.IssueAppCodeResult (Swagger: 200/400/401/429/500; no 402: the route is in `ReadonlyAllowedPaths`)
  ```
  `IssueAppCode`: `!Enabled()` -> `CodeAuthServerDisabled`; `!validChallenge` -> field error `codeChallenge` "This value is not valid." `errs.CodeInvalidFormat`; limiter `RateScopeAppCode` keyed by user id; one transaction: `gen := lockLiveSession`, `ShareLockClient` (NotFound -> `CodeAuthServerAppNotFound`), `visibleApp`, `GetInstall`; refuse with `CodeAuthServerAppNotApproved` unless the install is approved, `ApprovalID != nil`, `Approved.Origin == req.Origin` by exact string comparison, and `install.IsApprovedFor(client.App.Manifest.Permissions(client.App.Origin))`; `InsertCode{RedirectURI: Approved.Origin, Scope: Approved.Access, Resource: s.ResourceURL(), CodeChallenge: req.CodeChallenge, ApprovalID, CredentialsGeneration: gen, ExpiresAt: now+CodeTTL}`; `MarkClientUsed`; `reqctx.AddLogAttr(ctx, "client_id", ...)`. A replay simply issues another code.

  `exchange` changes, inside the existing transaction after `ConsumeCode`: when `code.ApprovalID != nil`, re-read the client and the install (`GetInstall(code.UserID, c.ID)`); return `errInvalidGrant` unless the install is approved with the same `ApprovalID` and `client.App != nil && client.App.Origin == code.RedirectURI`. (The rollback restores the code row; it can never succeed again because approval ids never repeat, and it expires with `CodeTTL`.) The replacement rule becomes `if c.IsGlobal || c.App != nil { retireExcessGrants } else { RevokeOtherGrants }`.

- [ ] **Step 1: Write the failing tests**

```go
func TestIssueAppCode_IssuesBoundCodeAndExchanges(t *testing.T) {
    // approved write install; IssueAppCode(origin "https://notes.example.test") -> code row: redirect_uri origin, scope write,
    // approval_id == install's, credentials_generation == creds.gen; Token(authorization_code, redirect_uri origin, verifier)
    // -> Scope "write", creds.scopes[access] == model.TokenScopeWrite
}
func TestIssueAppCode_NoApproval(t *testing.T)          // CodeAuthServerAppNotApproved; codeCount == 0
func TestIssueAppCode_OriginMismatch(t *testing.T)      // "https://notes.example.test:443", "https://NOTES.example.test", "https://other.test" -> app_not_approved
func TestIssueAppCode_RefusesNonSession(t *testing.T)   // 401 "Invalid access token"
func TestIssueAppCode_BadChallenge(t *testing.T)        // field codeChallenge, CodeInvalidFormat
func TestIssueAppCode_ReplayIssuesAnotherCode(t *testing.T) // two calls -> two distinct codes, codeCount == 2
func TestIssueAppCode_RateLimited(t *testing.T)         // limiter fake refuses scope RateScopeAppCode: same 429 error back, codeCount == 0
func TestExchange_RefusesCodeAfterApprovalCleared(t *testing.T) {
    // (a) issue; UninstallApp -> code gone -> Token invalid_grant
    // (b) issue; DeleteClientApprovals directly (codes left) -> Token invalid_grant, no grant row
}
func TestExchange_RefusesCodeAfterReapproval(t *testing.T) // issue under approval A; clear + ApproveApp (approval B) -> old code invalid_grant
func TestExchange_EmbeddableUserAppGrantsCoexist(t *testing.T) // user-installed embeddable client: two codes -> two live grants; MaxGlobalGrantsPerUser+1 -> least recently used revoked
func TestExchange_RedirectFlowCodeOfEmbeddableClientUnchanged(t *testing.T) // ApproveAuthorization for an embeddable global client still grants read/mcp, no install row created
```
apiparity (scenario `apps_code`, Setup seeds Notes plus approved installs for the owner (approval id `e3000000-0000-0000-0000-000000000001`) and for the readonly user (approval id `e3000000-0000-0000-0000-000000000002`); the smoke suite requires every non-`err:` call to answer 2xx, so `issue-app-code-readonly` needs the readonly user's own approval):
```
issue-app-code (owner, Notes, challenge, origin https://notes.example.test) | issue-app-code-replay (owner)
issue-app-code-readonly (readonly) | err:issue-app-code-not-approved (guest)
err:issue-app-code-origin-mismatch (owner, https://evil.example.test) | err:issue-app-code-read-token (read -> 401)
err:issue-app-code-bad-challenge (owner, "short")
```

Real-token and race integration tests in `internal/server` (real `user.Service` + `authserver.Service` over `server.BuildAPI`'s wiring, no stubs):
```go
// apps_session_test.go
func TestAppSessionRoutes_RealTokens(t *testing.T) {
    // for each of get-app-list, preview-app, install-app, update-app, uninstall-app, approve-app, set-app-order, issue-app-code:
    //   a real session token -> not 401 (2xx or a coded 4xx); a real full-scope PAT -> 401 "Invalid access token";
    //   a real OAuth token (write scope, embeddable grant) -> 401 "Invalid access token"
}
func TestAppSessionRoutes_ReclaimBetweenAuthAndLock(t *testing.T) {
    // Authenticate(session) -> principal; then user reclaim (reset-password flow / AdminChangePassword) commits;
    // then ApproveApp / IssueAppCode / UninstallApp called with that principal's ids -> 401 "Invalid access token"; no install row, no code, no change
}
func TestExchange_LegacyCodeAndRefreshUnchanged(t *testing.T) // redirect-flow code with NULL approval_id exchanges as before; its refresh rotates as before
// apps_race_pgsql_test.go (skips unless DBTEST_ENGINE=postgresql; CI runs it)
func TestAppRaces_PostgreSQL(t *testing.T) {
    // N goroutines each: approve-app, issue-app-code + exchange, RefreshApp with an access change, UninstallApp, user reclaim,
    // over users A (approved + grant) and B (approved, no grant); run 20 rounds; no deadlock error, no ErrAppBusy past attempts;
    // final state: no live grant and no code whose approval_id differs from a current approved install's; every live write-scope
    // access token's grant has a current approval; after the reclaim, A has no approval, no code, no live grant
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/authserver/ ./internal/server/ -run 'IssueAppCode|Exchange_|AppSessionRoutes|AppRaces'`
Expected: FAIL.

- [ ] **Step 3: Implement** `IssueAppCode`, the exchange changes, the handler, route, `ReadonlyAllowedPaths` and table entries, the normalizer rule, scenarios; `make swagger`; regenerate and inspect the new goldens.

- [ ] **Step 4: Run tests**

Run: `go build ./... && go vet ./... && go test ./internal/authserver/... ./internal/web/... ./internal/test/apiparity/ && make swagger-check`
Expected: PASS; existing `authserver_*` goldens unchanged.

- [ ] **Step 5: Commit**

```bash
git add internal
git commit -m "feat: issue-app-code bound to the approval, and the exchange that checks it"
```

---

### Task 9: `set-app-launcher` and the write-token probes

Also read: the Global Constraints and Decisions sections at the top of this plan.

**Files:**
- Create: `internal/authserver/launcher.go`, `internal/authserver/launcher_test.go`
- Modify: `internal/authserver/api/apps.go`, `internal/authserver/api/routes.go`, `internal/authserver/api/endpoints_test.go`
- Modify: `internal/web/middleware/auth.go` (`ReadonlyAllowedPaths` += `set-app-launcher`), `internal/web/middleware/appaccess.go` (`POST /api/v1/authserver/set-app-launcher`: `AppDenied`; admitted only by the explicit exception of Task 6)
- Create: `internal/test/apiparity/app_write_budget_test.go`
- Modify: `internal/test/apiparity/fixture_apps.go` (owner write grant + token), `harness.go` (`Auth: "appwrite"`), `apiparity.go` (doc of `Auth`), `catalogue_apps.go`, new goldens
- Regenerate: Swagger docs

**Interfaces:**
- Consumes: Task 6 `middleware.ClientIDFromCtx`, `AppLauncherPath`; Task 3 `SetLauncherText`; Task 7 `RateScopeAppLauncher`.
- Produces:
  ```go
  func (s *Service) SetAppLauncher(ctx context.Context, userID, clientID vo.Id, req model.SetAppLauncherRequest) (model.AppEmptyResult, error)
  // POST /api/v1/authserver/set-app-launcher -> model.AppEmptyResult (Swagger: 200/400/401/429/500; Security Bearer, described as an app token)
  // apiparity fixture constants:
  const AppWriteGrantID = "e2000000-0000-0000-0000-000000000002"
  const AppWriteToken   = "eco_oat_owner-app-write-token-0000000000000000000"
  const AppWriteTokenID = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
  ```
  Handler: `clientID, ok := middleware.ClientIDFromCtx(ctx)`; not ok (a session or PAT that passed the full-scope gate) -> `errs.NewUnauthorized("Invalid access token")`. Service: limiter `RateScopeAppLauncher` keyed `userID+":"+clientID`; `text := model.CleanAppText(req.Text)`; `SetLauncherText` 0 rows -> `CodeAuthServerAppNotApproved`. No session check and no access-level check (readonly allowed). The text is never logged.

- [ ] **Step 1: Write the failing tests**

```go
func TestSetAppLauncher_StoresCleanText(t *testing.T)   // "Dinner‮ tonight\n" -> stored "Dinner tonight"; ListUserApps LauncherText equal
func TestSetAppLauncher_NotApproved(t *testing.T)       // no install row -> CodeAuthServerAppNotApproved
func TestSetAppLauncher_RateLimited(t *testing.T)       // limiter fake refuses scope RateScopeAppLauncher with key userID+":"+clientID: 429 back, text unchanged
func TestSetAppLauncher_ClearedByUninstall(t *testing.T) // UninstallApp then reinstall+approve -> LauncherText ""
// api/endpoints_test.go
func TestSetAppLauncher_SessionRefused(t *testing.T)     // owner session (no client in context) -> 401 "Invalid access token"
// internal/test/apiparity/app_write_budget_test.go (real handler, both engines via the harness):
func TestAppWriteTokenCannotShareBudgets(t *testing.T) {
    // snapshot budgets_accounts, budgets_access, budgets rows; appwrite POST update-budget {id: Budget1, accountIds: [+owner's private account]} -> 401;
    // appwrite POST clone-budget {id: Budget1, newId: fresh} -> 401; every snapshotted table unchanged afterwards
}
```
apiparity (Setup seeds Notes, an approved owner install, grant `AppWriteGrantID` of scope `write` on Notes and the access token `AppWriteToken` with `grant_id`):
```
scenario apps_launcher:
  set-app-launcher (appwrite, "Dinner tonight") | get-app-list (owner, shows launcherText)
  err:set-app-launcher-session (owner -> 401) | err:set-app-launcher-too-long (appwrite, 41 runes)
scenario app_write_scope:
  get-account-list (appwrite -> 200) | get-user-data (appwrite -> 200) | create-tag (appwrite -> 200)
  err:get-session-list (appwrite -> 401) | err:update-password (appwrite -> 401)
  err:generate-invite (appwrite -> 401) | err:get-app-list (appwrite -> 401) | err:issue-app-code (appwrite -> 401)
  err:update-budget-with-account-ids (appwrite, Budget1 with accountIds adding the owner's other account -> 401)
  err:clone-budget (appwrite -> 401) | get-budget-after (owner: membership as seeded)
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/authserver/... -run 'SetAppLauncher'`
Expected: FAIL.

- [ ] **Step 3: Implement** the service, handler, route, list entries, fixture and scenarios; `make swagger`; regenerate and inspect the new goldens.

- [ ] **Step 4: Run tests**

Run: `go build ./... && go vet ./... && go test ./internal/authserver/... ./internal/web/... ./internal/test/apiparity/ && make swagger-check`
Expected: PASS. `TestReadTokenWritesNothing` still passes (the new table is compared too).

- [ ] **Step 5: Commit**

```bash
git add internal
git commit -m "feat: set-app-launcher for an app's own token; write-scope parity probes"
```

---

### Task 10: CORS for app origins

Also read: the Global Constraints and Decisions sections at the top of this plan.

**Files:**
- Modify: `internal/web/middleware/middleware.go` (`OriginSet`, `CORSWithApps`; `CORS` delegates), `internal/web/middleware/middleware_test.go`
- Modify: `internal/web/router/router.go` (`Deps.AppOrigins`; use `CORSWithApps`)
- Create: `internal/authserver/origins.go`, `internal/authserver/origins_test.go`
- Modify: `internal/server/server.go` (`AppOrigins` set only when `authSrv.Enabled()`)
- Create: `internal/server/app_cors_test.go`

**Interfaces:**
- Consumes: Task 3 `ListAppOrigins`.
- Produces:
  ```go
  // middleware
  type OriginSet interface { HasOrigin(ctx context.Context, origin string) bool }
  func CORSWithApps(origins []string, apps OriginSet) Middleware // CORS(origins) == CORSWithApps(origins, nil)
  // router.Deps
  AppOrigins middleware.OriginSet // nil = no app origins
  // authserver
  func (s *Service) AppOrigins(ctx context.Context) ([]string, error)
  type AppOriginSource interface { AppOrigins(ctx context.Context) ([]string, error) }
  const AppOriginReload = time.Minute
  type AppOriginCache struct{ /* mu, set, loadedAt, src, clock */ }
  func NewAppOriginCache(src AppOriginSource, clock port.Clock) *AppOriginCache
  func (c *AppOriginCache) HasOrigin(ctx context.Context, origin string) bool
  ```
  `CORSWithApps`: when `allowAll` is false, the request `Origin` is not in the static list, `apps != nil` and `strings.HasPrefix(r.URL.Path, "/api/v1/")`, ask `apps.HasOrigin`; on true set exactly what a static match sets today (reflected origin, `Vary: Origin`, then the frozen `Access-Control-Allow-Methods: OPTIONS, POST, GET`, `Access-Control-Allow-Headers: Content-Type, Authorization, X-Timezone, X-Request-Id, Idempotency-Key`, `Access-Control-Expose-Headers: <exposedHeaders>`, `Access-Control-Max-Age: 3600`). `AppOriginCache.HasOrigin` reloads under its mutex when the set is older than `AppOriginReload`; a reload error keeps the previous set and logs `slog.WarnContext(ctx, "app origin reload failed", "err_type", ...)`; the origin is never logged.

- [ ] **Step 1: Write the failing tests**

```go
func TestCORSWithApps_ReflectsAppOriginOnAPI(t *testing.T) // GET /api/v1/account/get-account-list, Origin app: the five frozen header values exactly, Vary "Origin"
func TestCORSWithApps_PreflightAnswered(t *testing.T)      // OPTIONS with app Origin -> 200 with the headers, next not called
func TestCORSWithApps_NotOnMCPOrHealth(t *testing.T)       // /mcp and /health with app Origin -> no Access-Control-Allow-Origin
func TestCORSWithApps_UnknownOriginGetsNothing(t *testing.T)
func TestCORSWithApps_StaticAndAllowAllUnchanged(t *testing.T) // "*" -> "*" without asking apps; static match does not ask apps
func TestAppOriginCache_ReloadsAtMostOncePerMinute(t *testing.T) // 3 calls within 59s -> 1 source call; after 61s -> 2
func TestAppOriginCache_ErrorKeepsPreviousSet(t *testing.T)
// internal/server/app_cors_test.go
func TestAppCORS_EmbeddableAppOriginAllowed(t *testing.T) // BuildAPI with AppURL https and an embeddable client in the DB: OPTIONS /api/v1/account/get-account-list with its Origin -> reflected; a non-app Origin -> none
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/web/middleware/ ./internal/authserver/ ./internal/server/ -run 'CORSWithApps|AppOriginCache|AppCORS'`
Expected: FAIL.

- [ ] **Step 3: Implement** as specified; existing `CORS` tests stay unchanged.

- [ ] **Step 4: Run tests**

Run: `go build ./... && go vet ./... && go test ./internal/web/... ./internal/authserver/... ./internal/server/ ./internal/test/apiparity/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal
git commit -m "feat: CORS for embeddable app origins on /api/v1"
```

---

### Task 11: Rules, docs and the smoke suite

Also read: the Global Constraints and Decisions sections at the top of this plan.

**Files:**
- Modify: `CLAUDE.md` (section "MCP endpoint and OAuth server"; section "Configuration")
- Modify: `docs/regression-test-plan.md` (new section `## 12c. Embedded apps (platform, server only)` after 12b)

**Interfaces:**
- Consumes: everything above.
- Produces: documentation only.

- [ ] **Step 1: Update `CLAUDE.md`.** In "MCP endpoint and OAuth server" add compact bullets: embeddable apps (manifest at `/.well-known/econumo.json`, stored copy on `oauth_clients`, refreshed daily and by `app:update --refresh`, operator addresses trusted, user addresses through `internal/infra/safefetch`); the install record `oauth_app_installs` (approved snapshot + `approval_id`, or an uninstalled mark) and that one `invalidateApp` clears codes, approvals, grants and tokens under users-then-client locks; silent sign-in (`issue-app-code`, session only, no Idempotency-Key, code bound to approved origin and approval, exchange re-checks it, embeddable grants coexist under `MaxGlobalGrantsPerUser`); the `write` scope and `middleware.AppAccessRoutes` (default deny, guard in `internal/test/apiparity/app_access_guard_test.go`, every new route must be classified); the app token Origin check and app-origin CORS. In "Configuration" add `ECONUMO_APPS_USER_INSTALL` (stored inverted as `AppsUserInstallDisabled`; off in this release).

- [ ] **Step 2: Add regression items** (verifiable without a frontend, no 📱):
  - `app:register Notes --app-url https://<app>` prints `client_secret: none`; `app:show` prints `Embeddable: yes`, the origin, the access and the fetch time; `app:list` shows the ORIGIN/ACCESS/FETCHED columns; an unreachable address fails and stores nothing.
  - `app:update <id> --refresh` after the app changes only its name keeps users' approvals; after it changes `access` the next `issue-app-code` answers "This app needs your approval before it can open." and the app's tokens answer 401.
  - With `ECONUMO_APPS_USER_INSTALL` unset, `POST /api/v1/authserver/preview-app` answers "Installing apps by address is not available on this server."; with it `true`, an address on a private network answers "Econumo couldn't load this app. ..." and nothing reaches that host.
  - A `write` app token answers 401 on `user/update-password`, `user/get-session-list`, `connection/generate-invite` and `/mcp`, and 200 on `tag/create-tag`; with a foreign `Origin` header it answers 401 everywhere; for a lapsed-trial user its writes answer 402.
  - A preflight from the app's origin to `/api/v1/...` is answered with the origin reflected; from any other origin it is not; `ECONUMO_CORS_ALLOW_ORIGIN` behaves as before.
  - `user:change-password` and `user:deactivate` from the CLI revoke the user's connected apps (they did not before) and clear app approvals.
  - `revoke-connected-app` on a grant of an embeddable app also clears the user's approval: the next `issue-app-code` for that app answers "This app needs your approval before it can open."; revoking an ordinary MCP client's grant behaves as before.

- [ ] **Step 3: Run the smoke suite**

Run: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1 && make go-test`
Expected: PASS (build, vet, gofmt, OpenAPI docs fresh, sqlite tests, coverage gate `GO_COVER_MIN` 80). `git status internal/test/*/testdata` shows only added golden files.

- [ ] **Step 4: Commit**

```bash
git add CLAUDE.md docs/regression-test-plan.md
git commit -m "docs: Embedded apps platform rules, configuration and regression items"
```

---

## Decisions made in planning

Raised as questions during planning and settled by the designer:

1. `approve-app` carries `{id, origin, access, notifications}` and is refused with `authserver.manifest_changed` when they differ from the stored snapshot (Task 7).
2. The launcher order stays the `apps_order` user option; `users_options.value` is widened to `TEXT` on PostgreSQL in this PR's migration (Tasks 3 and 7).
3. The CLI grant revoker (`SetMCPGrantRevoker` was never wired in `internal/cli/container.go`, so `user:change-password` and `user:deactivate` from the CLI left OAuth grants alive) is fixed in this PR as its own commit with its own test, to be named in the PR description as a bug fix to existing behaviour (Task 4, Steps 1–5).
4. The app-access table keeps the planner's judgement calls (`budget/add-account`, onboarding and `system/get-update-info` denied; `notification/get-notification-list`, the import queue/rules/suggestions and `transaction/import-transaction-list` allowed); each is marked **Judgement call** with its reason in the table (Task 6).
5. `revoke-connected-app` on a grant whose client is embeddable also clears the user's approval for that client and deletes their outstanding codes through `invalidateApp` scoped to that user and client, so a revoke really ends access; request/response shape and existing goldens unchanged (Task 4).
6. The additive `clientId` and `isEmbeddable` fields on `get-connected-app-list` are implemented in PR 2 (backend and SPA together), not in this PR, so its goldens stay unchanged here.

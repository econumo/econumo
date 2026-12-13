# Desktop Cloud Mode Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The desktop app asks on first launch whether to keep budgets on this computer or use
Econumo Cloud, shows the chosen one in its window, signs in to Cloud through the system browser,
and lets the user switch later.

**Architecture:** The Go shell (`cmd/desktop`) gains a controller that owns the location (local
or Cloud), starts the local server only in local mode, serves a bundled chooser page from its
own loopback listener, and pins the window to one origin at a time. Native shells (Cocoa,
WebView2) become thin: they forward navigation decisions, page messages and load results to Go,
and execute `navigate`/`eval`/`bringToFront`. Provider sign-in in Cloud returns through a
short-lived `127.0.0.1` listener carrying the existing one-time handoff code, bound to a nonce
and the Cloud origin.

**Tech Stack:** Go (stdlib net/http, cgo Objective-C on macOS, go-webview2 on Windows), React 19
+ Vite + TypeScript, sqlc with SQLite and PostgreSQL migrations.

**Spec:** `docs/superpowers/specs/2026-12-12-desktop-cloud-mode-design.md`

## Global Constraints

- Two locations only: **On this computer** (`local`) and **Econumo Cloud** (`cloud`). No
  self-hosted servers in the desktop app.
- Cloud origin: `https://app.econumo.com`, a link-time stamp for test builds
  (`-X main.cloudOriginStamp=…`), never read from the environment.
- Server mode stays byte-identical for browser users: nothing changes without `client=desktop`
  or the user-agent marker; `econumo-config.js` is untouched.
- User-agent marker appended by the shell: `EconumoDesktop/<version> (<channel>)`, channel one
  of `direct`, `mas`, `msstore`.
- `mas`: no purchase, plan, checkout, billing portal, sale/partner offer or upgrade prompt in any
  window, first paint included; **Delete my data** stays.
- The per-launch desktop key is only ever put in the local app's URL.
- macOS 13+ for both modes; Windows needs WebView2 as today.
- Loopback return path is exactly `/econumo-signin` on `127.0.0.1`; session tokens, provider
  tokens and the `flow` secret never go to loopback.
- Window title in Cloud: `Econumo — app.econumo.com` (host of the Cloud origin).
- Copy (en): chooser title "Where would you like to use Econumo?"; "On this computer" / "Keep
  your budgets here. Works offline."; "Econumo Cloud" / "Use the same budgets across your
  devices."; waiting dialog "Finish signing in in your browser" + Cancel; browser tab "You can
  close this tab and return to Econumo."; offline page "Can't reach Econumo Cloud", Retry,
  Switch Location…; relay "Econumo is not running on this computer. Choose On this computer to
  connect AI apps to local data."; menu "Switch Location…".
- New analytics keys: `appDesktopCloud` (with `channel`), `appDesktopBrowserSignIn`,
  `appDesktopLocal`. The chooser sends nothing.
- Repo rules (CLAUDE.md): i18n parity in all 11 catalogues, metrics coverage, offline coverage,
  regression plan update, comments only for the non-obvious why, migrations on both engines
  above every released version.

## Review Focus

1. A second provider click while an attempt is pending: the first listener closes, the first
   tab's late return is refused, the second works.
2. Cloud unreachable at launch with no cached shell: the offline page, Retry, and Switch
   Location… all work; a failed switch returns to the previous location without saving it.
3. A WebView2 page posting a non-string message (`chrome.webview.postMessage({})`): ignored,
   the app keeps running.
4. Today's users (a local database, no saved location) upgrade straight into the local app with
   no chooser.
5. `mas` read-only Cloud account: no purchase wording anywhere (banner, Settings, Connections,
   sale), Delete my data reachable.

Owning tasks: 1 → Task 4, 2 → Task 8, 3 → Task 10, 4 → Tasks 3 and 8, 5 → Task 5.

---

### Task 1: Server — desktop return for provider sign-in

**Files:**
- Modify: `internal/model/oauth.go`, `internal/model/oauth_dto.go`, `internal/model/oauth_test.go`
- Create: `internal/infra/storage/migrations/sqlite/20261216000000.sql`,
  `internal/infra/storage/migrations/pgsql/20261216000000.sql`
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/oauth.sql` (then `sqlc generate`),
  `internal/oauth/repo/*` (state insert/get carry the two fields)
- Modify: `internal/oauth/service.go` (URL builders), `internal/oauth/callback.go`,
  `internal/oauth/start.go`
- Test: `internal/oauth/service_test.go`, `internal/test/apiparity` (one new scenario + goldens)

**Interfaces:**
- Produces: `model.OAuthClientDesktop = "desktop"`; `StartOAuthRequest{ReturnPort int
  json:"returnPort"; ReturnNonce string json:"returnNonce"}`; `OAuthState{ReturnPort int;
  ReturnNonce string}`; desktop redirect
  `http://127.0.0.1:<port>/econumo-signin#<url.Values.Encode()>` with keys `kind`
  (`login`|`link`|`error`), `code` (login/link), `error` + `intent` (error), `nonce`, `iss`
  (origin of `ECONUMO_URL`).

- [ ] **Step 1: Failing validation tests** in `oauth_test.go`: `{Client:"desktop", ReturnPort:
  50123, ReturnNonce:"abcdefghijklmnop"}` valid; desktop with port 0, 1023, 65536 → `returnPort`
  error; desktop with nonce `""`, `"short"`, `"has space………"` → `returnNonce` error; web with a
  port or nonce → field error; existing `Client:"desktop"` row (no port) now fails on
  `returnPort`, not `client`. Nonce rule: `^[A-Za-z0-9_-]{16,128}$`; port rule 1024–65535.
- [ ] **Step 2: Failing service tests** in `service_test.go`:
  `TestDesktopLoginReturnsToLoopback` asserts the callback redirect equals
  `"http://127.0.0.1:50123/econumo-signin#" + url.Values{"kind":{"login"},"code":{code},
  "nonce":{n},"iss":{"https://econ.test"}}.Encode()` (harness app URL) and that the code is
  redeemable by `ExchangeHandoff` with the flow; `TestDesktopLinkReturnsToLoopback` (kind
  `link`, `CompleteLink` works); `TestDesktopErrorsReturnToLoopback` table over `denied`,
  `email_required`, `email_unverified`, `provider_error`, `account_exists_password`,
  `registration_disabled`, `identity_taken`, `provider_already_linked` with `intent`
  login/link as the flow; `TestDesktopInvalidStateStaysOnWebsite` (unknown state →
  `<app>/login?oauthError=invalid_state`); `TestWebRedirectsUnchanged` (web client URLs
  byte-identical to today).
- [ ] **Step 3: Run** `GOTOOLCHAIN=go1.27.1 /usr/local/go/bin/go test ./internal/model/ ./internal/oauth/...` — expect FAIL.
- [ ] **Step 4: Implement.** Migration adds nullable `return_port INTEGER` and `return_nonce
  TEXT` to `oauth_states` on both engines (ASCII-only SQL, semicolon at line end). Thread the
  fields through insert/get and `start`. Replace `successURL(code)`, `linkPendingURL(code)`,
  `errorURLFor(st, code)` with st-aware builders that return the desktop URL when
  `st.Client == model.OAuthClientDesktop`; every failure after `consumeState` must go through
  `errorURLFor(st, …)` (check `registration_disabled` near `callback.go:214`). `iss` is
  computed once from `s.appURL` (scheme + host, no path).
- [ ] **Step 5: Regenerate** `sqlc generate` (config `internal/infra/storage/sqlc/sqlc.yaml`),
  `make swagger`, add an apiparity scenario for `start-login` with `client=desktop`, then
  `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/` and inspect the diff.
- [ ] **Step 6: Run** `make go-test` — expect PASS (coverage gate included).
- [ ] **Step 7: Commit** `feat: Provider sign-in can return to the desktop app over loopback`.

### Task 2: Server — `/.well-known/econumo-desktop`

**Files:**
- Modify: `internal/web/router/router.go` (beside `GET /health`), its test file
- Modify: `web/sw/sw.js` only if a test shows `/.well-known/econumo-desktop` could be
  intercepted (CLAUDE.md says it never intercepts `/.well-known`)

**Interfaces:**
- Produces: `GET /.well-known/econumo-desktop` → 200 `{"protocol":1}`, `Content-Type:
  application/json`, `Cache-Control: no-store`, no auth, mounted in every mode.

- [ ] **Step 1: Failing test** `TestDesktopDiscovery`: GET returns exactly `{"protocol":1}`
  with the two headers; `POST` → 405; `/.well-known/other` keeps its 404.
- [ ] **Step 2: Run** `go test ./internal/web/router/` — FAIL.
- [ ] **Step 3: Implement** with a package constant `desktopProtocol = 1` (raise it when a
  desktop build needs a newer server).
- [ ] **Step 4: Run** the test — PASS. **Step 5: Commit** `feat: Desktop protocol discovery endpoint`.

### Task 3: Shell core — location preference, Cloud origin, navigation policy

**Files:**
- Create: `cmd/desktop/location.go`, `cmd/desktop/location_test.go`,
  `cmd/desktop/cloud.go`, `cmd/desktop/cloud_test.go`
- Modify: `cmd/desktop/navpolicy.go`, `cmd/desktop/navpolicy_test.go`

**Interfaces:**
- Produces:
  - `type location string`; `locationLocal location = "local"`, `locationCloud location = "cloud"`
  - `loadLocation(dir string) (location, bool, error)`; `saveLocation(dir string, l location) error`
    (file `location.json`, `{"location":"cloud"}`, temp file + rename; unknown value = not saved)
  - `startupLocation(dir string) (loc location, choose bool, err error)`
  - `var cloudOriginStamp string`; `cloudOrigin() string`; `cloudHost() string`
  - `originOf(raw string) (string, bool)` — lowercase `scheme://host[:port]`, default ports
    dropped
  - `keepsInWindow(raw, pinned string) bool` (replaces `keepsInWindow(raw, appPort)`)
  - `allowsDownload(source, pinned string) bool`

- [ ] **Step 1: Failing tests.** `TestStartupLocation`: saved cloud → (cloud,false); saved
  local → (local,false); none + `econumo.sqlite` exists → (local,false) (Review Focus 4); none
  + no db → choose=true; corrupt `location.json` → treated as none. `TestSaveLocationAtomic`
  (no temp file left). `TestCloudOrigin`: empty stamp → `https://app.econumo.com`;
  `https://test.econumo.com` accepted; `http://x`, `https://x/path`, `https://u@x` → default.
  `TestKeepsInWindow` table with pinned `https://app.econumo.com`: same origin path → true;
  `https://app.econumo.com:443/x` → true; `https://evil.econumo.com` → false;
  `blob:https://app.econumo.com/uuid` → true; `blob:http://127.0.0.1:1/x` → false;
  `about:blank` → true; `econumo://x` → false; and pinned `http://127.0.0.1:8123` keeps today's
  local cases (port must match, `localhost` accepted as today). `TestAllowsDownload`: same
  origin or its blob → true; other origin → false.
- [ ] **Step 2: Run** `go test ./cmd/desktop/ -run 'Location|CloudOrigin|KeepsInWindow|AllowsDownload'` — FAIL.
- [ ] **Step 3: Implement**; update existing callers of `keepsInWindow`/`isAppURL` so the
  package builds (Windows `navigationStarting` reads the pinned origin from the controller in
  Task 6; until then pass the local origin).
- [ ] **Step 4: Run** — PASS, plus `GOOS=windows go vet ./cmd/desktop/` and
  `GOOS=darwin CGO_ENABLED=0 go vet ./cmd/desktop/`.
- [ ] **Step 5: Commit** `feat: Desktop location preference and origin-pinned navigation`.

### Task 4: Shell core — loopback sign-in listener

**Files:**
- Create: `cmd/desktop/signin.go`, `cmd/desktop/signin_test.go`

**Interfaces:**
- Consumes: `originOf`, `cloudOrigin()` (Task 3); fragment keys from Task 1.
- Produces:
  - `type signinResult struct { Kind, Code, Error, Intent string }` (Kind `login`|`link`|`error`)
  - `type signinManager struct` with `newSigninManager(deliver func(signinResult), timeout time.Duration) *signinManager`,
    `Begin(pinned string) (port int, nonce string, err error)`, `Cancel()`, `Close()`
  - `const signinTimeout = 10 * time.Minute`

Behavior: `Begin` closes any pending attempt, binds `127.0.0.1:0`, mints a 128-bit nonce
(base64url, 22 chars). `GET /econumo-signin` serves a static page (no external resources,
`Content-Security-Policy: default-src 'none'; script-src 'sha256-…'` or an inline-nonce
equivalent) whose script reads `location.hash`, calls `history.replaceState` to drop it, and
POSTs the fields as `application/x-www-form-urlencoded` to `/econumo-signin`. The POST is
accepted only when: `Host` equals `127.0.0.1:<port>` (also checked on GET), `Origin` equals
`http://127.0.0.1:<port>`, nonce matches (constant time), `iss` equals the attempt's pinned
origin, `kind` is valid, `code` non-empty for login/link, `error` in the allowlist from Task 1
and `intent` in `login|link`. On success: deliver once, answer the close-this-tab page, shut
the listener. Anything else: 400 "This sign-in link is not valid." with the attempt kept. Other
paths 404. Timeout closes the attempt without delivering.

- [ ] **Step 1: Failing tests** with `httptest`-free real requests to the bound port:
  `TestSigninDeliversOnce`, `TestSigninRejectsWrongHost` (GET and POST), `TestSigninRejectsWrongOrigin`,
  `TestSigninRejectsWrongNonce`, `TestSigninRejectsWrongIss` (iss `https://evil.test` with the
  right nonce → 400, nothing delivered), `TestSigninErrorKind` (`kind=error&error=denied&intent=login`),
  `TestSigninUnknownErrorRefused`, `TestSigninSecondBeginClosesFirst` (Review Focus 1: old port
  refuses connections, old nonce refused on the new port, new attempt delivers),
  `TestSigninTimeout` (timeout 50 ms → listener closed, no delivery), `TestSigninPageStripsFragment`
  (GET body contains `history.replaceState` and no external URL).
- [ ] **Step 2: Run** `go test ./cmd/desktop/ -run Signin` — FAIL. **Step 3: Implement.**
- [ ] **Step 4: Run** — PASS with `-race`. **Step 5: Commit** `feat: Loopback listener for desktop browser sign-in`.

### Task 5: Web — desktop marker, store gates, billing hidden in `mas`

**Files:**
- Create: `web/src/lib/desktopShell.ts`, `web/src/lib/desktopShell.test.ts`
- Modify: `web/src/lib/config.ts` (+ its test), `web/src/features/install/installPrompt.ts`,
  `web/src/features/notifications/push/support.ts`, `web/src/features/auth/RegistrationPage.tsx`,
  `web/src/lib/metrics.ts`, a desktop start hook (create `web/src/features/desktop/useDesktopStartEvent.ts`
  and mount it once in the signed-in layout), `locales/*.json`, `docs/regression-test-plan.md`

**Interfaces:**
- Produces: `desktopShellInfo(ua?: string): { version: string; channel: DesktopChannel } | null`
  (regex `/EconumoDesktop\/(\S+) \((direct|mas|msstore)\)/`); `inDesktopShell(): boolean`.
  `desktopChannel()` = config `DESKTOP_CHANNEL`, else shell channel, else `direct`.
  `getBillingUrl()` = `''` when `desktopChannel() === 'mas'`. `isCustomApiAllowed()` = false
  when `inDesktopShell()`. METRICS `DESKTOP_CLOUD: 'appDesktopCloud'`,
  `DESKTOP_BROWSER_SIGN_IN: 'appDesktopBrowserSignIn'`, `DESKTOP_LOCAL: 'appDesktopLocal'`.

- [ ] **Step 1: Failing tests.** `desktopShell.test.ts`: marker parsed from a Safari and an Edge
  UA; absent → null; unknown channel → null. `config.test.ts`: UA channel `mas` with no config →
  `desktopChannel()==='mas'`, `isStoreBuild()`, `getBillingUrl()===''` even with `BILLING_URL`
  set; `isCustomApiAllowed()` false and `backendHost()` = `location.origin` despite a stored
  `backendHost`. Install prompt and push support report unavailable in the shell. Registration
  page shows the usage-data line (reuse `profiles.create.analytics_notice` copy or a sibling key)
  when `inDesktopShell() && isStoreBuild() && isProductAnalyticsBuild()`. A `mas` read-only
  render test of `SubscriptionBanner`, Settings and Connections finds no element with the
  `subscription.banner.cta`, `sale_cta` or `subscription.settings.portal` text and finds
  Delete my data (Review Focus 5). `useDesktopStartEvent`: fires `appDesktopCloud` with
  `{channel}` once per install (localStorage flag) when signed in inside the shell, and
  `appDesktopLocal` once when `isDesktop()`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/lib src/features/access src/features/auth src/features/desktop` — FAIL.
- [ ] **Step 3: Implement.** Grep every `subscription.`/`billing` render path and confirm each
  is gated by `getBillingUrl()`/`billingEnabled`; gate any that is not.
- [ ] **Step 4: Run** the tests, `pnpm lint`, `pnpm tsc -b` — PASS (metrics coverage and i18n
  parity included). **Step 5: Commit** `feat: Hosted app recognises the desktop window`.

### Task 6: Web — browser sign-in from the desktop window, logout

**Files:**
- Create: `web/src/lib/desktopBridge.ts` (+ test), `web/src/features/auth/DesktopSignInDialog.tsx`
- Modify: `web/src/api/oauth.ts`, `web/src/features/auth/oauthQueries.ts`,
  `web/src/features/auth/LogoutPage.tsx`, the components that start OAuth (`ProviderButtons.tsx`,
  `LinkedAccountsPage.tsx`) to render the dialog, `locales/*.json`

**Interfaces:**
- Consumes: `inDesktopShell()` (Task 5).
- Produces (wire contract used by Tasks 7 and 8):
  - page → shell: a JSON **string** via `window.webkit.messageHandlers.econumo.postMessage(s)`
    (macOS) or `window.chrome.webview.postMessage(s)` (Windows):
    `{"id":"<uuid>","op":"signin.begin"}`, `{"op":"signin.cancel"}`,
    `{"op":"open","url":"https://…"}`
  - shell → page: the shell evaluates `window.__econumoDesktop.receive(<object>)`:
    `{"id":…,"ok":true,"port":N,"nonce":"…"}` / `{"id":…,"ok":false}` /
    `{"event":"signin.result","kind":"login"|"link"|"error","code"?,"error"?,"intent"?}`
  - `beginSignIn(): Promise<{port:number; nonce:string}>` (rejects after 5 s with no reply),
    `cancelSignIn(): void`, `openInBrowser(url: string): void`,
    `onSignInResult(cb): () => void`. Incoming `chrome.webview` `message` events are ignored
    (go-webview2 echoes every message back).

Flow: in the shell, `useStartOAuth` calls `beginSignIn`, then `startLogin`/`startLink` with
`client:'desktop', returnPort, returnNonce`, remembers `flow`, calls `openInBrowser(url)` and
opens `DesktopSignInDialog` ("Finish signing in in your browser", Cancel → `cancelSignIn`). On
`signin.result`: login → `location.assign('/oauth/callback#handoff=' + code)`; link →
`/settings/profile/linked-accounts#linkHandoff=…`; error → the same `oauthError` pages as the
web flow. Fire `appDesktopBrowserSignIn` after a successful exchange when in the shell.
Outside the shell nothing changes. `LogoutPage`: in the shell, a non-empty `logoutUrl` is opened
with `window.open(logoutUrl, '_blank')` (the shell hands new windows to the browser) and the
window then goes to `/login`.

- [ ] **Step 1: Failing tests:** bridge encodes a string and resolves on the matching `id`;
  ignores replies with other ids and echo events; times out. `useStartOAuth` in the shell sends
  `client:'desktop'` with port and nonce and never calls `location.assign(url)`; outside the
  shell the request is byte-identical to today (`{provider, client:'web'}`). Result routing for
  the three kinds. Logout test: shell + logoutUrl → `window.open` called and `/login` assigned.
- [ ] **Step 2: Run** `pnpm vitest run src/lib/desktopBridge.test.ts src/features/auth` — FAIL.
- [ ] **Step 3: Implement.** **Step 4: Run** tests + lint + `tsc -b` — PASS.
- [ ] **Step 5: Commit** `feat: Desktop window signs in through the system browser`.

### Task 7: Web — the bundled chooser

**Files:**
- Create: `web/desktop.html`, `web/vite.desktop.config.ts`, `web/src/desktopChooser/{main.tsx,ChooserApp.tsx,bridge.ts}` + tests,
  `web/dist-desktop/.gitkeep` (kept like `web/dist/.gitkeep`)
- Modify: `web/package.json` (`build` also runs `vite build -c vite.desktop.config.ts`),
  `web/embed.go` (+ test), `locales/*.json` (`desktopChooser.*`), `offline-notice-coverage`/
  `offline-coverage` lists only if their guards scan this entry

**Interfaces:**
- Produces: `web.DesktopChooserFS() (fs.FS, bool)` (rooted at `dist-desktop/`, false when only
  the placeholder is present). Chooser reads `GET /state.json` →
  `{"current":"local"|"cloud"|"","view":"choose"|"offline"|"update"|"localFailed","cloudHost":"app.econumo.com"}`
  and sends `{"op":"location.choose","location":"local"|"cloud"}`, `{"op":"location.cancel"}`,
  `{"op":"location.retry"}` over the Task 6 transport (same JSON-string rule).

Views: **choose** (title, two choices with the Global Constraints copy, current one marked and a
Cancel when `current` is set); **offline** ("Can't reach Econumo Cloud", Retry, Switch
Location…); **update** ("Econumo Cloud needs a newer version of this app." with the store or
download hint per channel left to copy review); **localFailed** ("Econumo couldn't open the data
on this computer." + Econumo Cloud and Retry). Language from `navigator.language` over the 11
catalogues, `en` fallback. Uses the app's Tailwind tokens; no network calls other than
`/state.json`; no analytics.

- [ ] **Step 1: Failing tests:** each view renders its copy from `state.json`; clicking a choice
  posts the exact message; Cancel only when `current` set; `DesktopChooserFS` placeholder test
  mirrors `TestDistFS_PlaceholderIsNotABuild`.
- [ ] **Step 2: Run** `pnpm vitest run src/desktopChooser && go test ./web/` — FAIL.
- [ ] **Step 3: Implement.** **Step 4: Run** tests, lint, `pnpm build` (both entries land),
  `go test ./web/` — PASS. **Step 5: Commit** `feat: Bundled desktop location chooser`.

### Task 8: Shell — controller, bridge, chooser server, protocol check

**Files:**
- Create: `cmd/desktop/controller.go`, `cmd/desktop/bridge.go`, `cmd/desktop/chooser.go`,
  `cmd/desktop/protocolcheck.go` + `_test.go` for each
- Modify: `cmd/desktop/main.go` (`runApp`), `cmd/desktop/mcprelay.go` (cloud-mode message),
  `cmd/desktop/shell_other.go` (new window contract, stub records calls for tests)

**Interfaces:**
- Consumes: Tasks 3, 4, 7 (`web.DesktopChooserFS`).
- Produces (implemented natively in Tasks 9–10):
  ```go
  type windowOptions struct {
      URL              string
      Title            string
      UserAgentSuffix  string                      // "EconumoDesktop/<version> (<channel>)"
      KeepsInWindow    func(url string) bool
      AllowsDownload   func(url string) bool
      OnMessage        func(origin, body string)   // main frame only, body as received
      OnNavigated      func(url string, ok bool)   // main-frame load finished or failed
      OnSwitchLocation func()                      // menu item
      OnQuit           func()
  }
  func runWindow(opts windowOptions) error
  func navigateWindow(url string)    // any goroutine; runs on the UI thread
  func evalInWindow(js string)       // any goroutine
  func bringWindowToFront()
  func setWindowTitle(title string)
  ```
  Controller: `newController(dir string, deps controllerDeps) *controller`; `initialURL()
  string`; `pinned() string`; `handleMessage(origin, body string)`; `navigated(url string, ok
  bool)`; `switchLocation()`; `choose(l location)`; `shutdown()`. `controllerDeps` injects
  `startLocal func() (url string, stop func(), err error)` (today's backup + server start +
  `windowURL(port,key)`), `navigate`, `eval`, `front`, `title`, `now`, an `http.Client` for the
  protocol check, and the chooser assets.

Rules: start-up uses `startupLocation`; local starts the server before the first navigation
(as today), Cloud and the chooser never start it. The chooser server binds `127.0.0.1:0`,
checks `Host`, serves the assets and `state.json` with `Cache-Control: no-store` and a
`default-src 'self'` CSP. `pinned()` is the origin currently allowed: chooser, local or
Cloud; it changes only when the controller navigates. Bridge: body ≤ 4 KiB, must be a JSON
object; `signin.*`/`open` accepted only when `origin == cloudOrigin()` and pinned is Cloud;
`open` only for an `https:` URL while an attempt is pending; `location.*` only from the chooser
origin; anything else is dropped silently. Replies are built with `encoding/json` and passed as
`window.__econumoDesktop&&window.__econumoDesktop.receive(<json>)`. A sign-in result also calls
`bringWindowToFront()`. Switching is staged: the target is saved with `saveLocation` only after
`navigated(target, true)`; a failed switch navigates back to the previous location and leaves
the saved one; a failed first Cloud load shows the chooser `offline` view; a failed local start
shows `localFailed`. Leaving local stops the server (withdraws `listening`); entering it runs
the startup backup. Protocol check: after the first successful Cloud load per launch, GET
`<cloud>/.well-known/econumo-desktop` (5 s timeout); `protocol < requiredProtocol (1)` → the
`update` view; errors ignored. Window title `Econumo — <cloudHost()>` in Cloud, `Econumo`
otherwise. Relay in Cloud prints the Global Constraints relay message (the controller writes a
`mode` marker the relay reads, or the relay infers it from the absent `listening` file plus a
saved `cloud` location — builder's call).

- [ ] **Step 1: Failing tests** with a fake `controllerDeps`: `TestFirstLaunchShowsChooser`;
  `TestUpgradeGoesLocal` (Review Focus 4); `TestChooseCloudSavesAfterLoad`;
  `TestFailedSwitchReturnsToPrevious` and `TestFirstCloudLoadFailureShowsOffline` (Review Focus
  2); `TestRetryReloadsCloud`; `TestLocalStartFailureShowsLocalFailed`;
  `TestLeavingLocalStopsServer`; `TestBridgeDropsWrongOrigin` (signin.begin from the chooser
  origin, location.choose from Cloud, any op from `https://evil.test`);
  `TestBridgeDropsNonObjectAndOversize` (`"\"x\""`, `[]`, 5 KiB body, invalid JSON);
  `TestOpenOnlyWhilePending`; `TestSigninResultReachesPageAndFront` (eval contains the JSON,
  front called); `TestProtocolCheckShowsUpdate` (httptest server answers `{"protocol":0}`) and
  `TestProtocolCheckIgnoresErrors`; `TestChooserServerRejectsWrongHost`; relay message test in
  `mcprelay_test.go`.
- [ ] **Step 2: Run** `go test ./cmd/desktop/` — FAIL. **Step 3: Implement**; `runApp` builds
  the controller and calls `runWindow` with its callbacks.
- [ ] **Step 4: Run** `go test -race ./cmd/desktop/`, `GOOS=windows go vet ./cmd/desktop/`,
  `GOOS=darwin CGO_ENABLED=0 go vet ./cmd/desktop/` — PASS.
- [ ] **Step 5: Commit** `feat: Desktop controller switches between local and Econumo Cloud`.

### Task 9: macOS shell plumbing

**Files:**
- Modify: `cmd/desktop/shell_darwin.go`, `cmd/desktop/shell_darwin.m`

**Interfaces:**
- Consumes: `windowOptions` and the four window functions (Task 8).

Requirements: Go exports (`//export`) for keepsInWindow, allowsDownload, message, navigated,
switchLocation; the `.m` file drops its own `isAppURL`/`isWebURL` link rules and asks Go.
`WKWebViewConfiguration.applicationNameForUserAgent` = the suffix. A `WKScriptMessageHandler`
named `econumo` forwards only `message.frameInfo.isMainFrame` messages whose body is an
`NSString`, with the origin built from `frameInfo.securityOrigin` (scheme://host[:port], default
port omitted). `didFinishNavigation` / `didFailNavigation` / `didFailProvisionalNavigation`
report `navigated` for the main frame. Downloads: `decidePolicyForNavigationResponse` /
`navigationAction` turn into a download only when `allowsDownload(url)` is true; others are
cancelled (fixes today's accept-before-check). Menu: **Econumo → Switch Location…** (no key
equivalent) calls `OnSwitchLocation`. `navigateWindow`, `evalInWindow`
(`evaluateJavaScript:completionHandler:`), `bringWindowToFront` (`activateIgnoringOtherApps:`
+ `makeKeyAndOrderFront:`) and `setWindowTitle` dispatch to the main queue.

- [ ] **Step 1:** Build checks on Linux: `GOOS=darwin CGO_ENABLED=0 go vet ./cmd/desktop/`
  (the cgo file is excluded; the stub must still satisfy the contract).
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Verify on macOS CI**: push and run `desktop-mac.yml` (build + its smoke);
  manual check list for the owner goes in the PR body: first launch chooser, Cloud sign-in with
  Google through Safari, switch both ways, offline Cloud relaunch.
- [ ] **Step 4: Commit** `feat: macOS window follows the desktop controller`.

### Task 10: Windows shell plumbing

**Files:**
- Modify: `cmd/desktop/shell_windows.go`, `cmd/desktop/comnav_windows.go` (+ tests),
  `cmd/desktop/smoke_windows_test.go`

Requirements: user agent = current UA (`ICoreWebView2Settings2.GetUserAgent`) + `" "` + suffix,
set before the first navigation. `MessageCallback` forwards `(origin of args.GetSource(),
message)`; WebView2 only delivers top-level messages unless frames opt in, and the origin is
recomputed with `originOf`. **Object messages must not kill the app** (Review Focus 3):
go-webview2 calls the error callback when `TryGetWebMessageAsString` fails, and today that
callback is `fatal`; wrap it so that failure (HRESULT `E_INVALIDARG`, 0x80070057, from the
message path) is logged and ignored while every other error stays fatal. Navigation starting
uses `KeepsInWindow`; add a `NavigationCompleted` handler reporting `navigated(url, isSuccess)`;
downloads use the `DownloadStarting` event (ICoreWebView2_4) to cancel when `AllowsDownload`
is false, or, if the bound library lacks it, `NavigationStarting` already blocks off-origin
navigations and the gap is recorded in the PR. A Win32 menu bar **File → Switch Location…**
(`CreateMenu`/`AppendMenuW`/`SetMenu`, `WM_COMMAND`). `navigateWindow`/`evalInWindow`/
`setWindowTitle` post a private window message so the UI thread runs them;
`bringWindowToFront` restores and calls `SetForegroundWindow` (as `secondLaunch` does).

- [ ] **Step 1: Failing tests** (run on Windows CI): `TestMessageErrorFilter` (the
  `E_INVALIDARG` message error is non-fatal, a different error is fatal); smoke test asserts the
  UA contains `EconumoDesktop/` and that posting `{}` leaves the window alive.
- [ ] **Step 2: Implement.** **Step 3: Verify** with `GOOS=windows go vet ./cmd/desktop/` locally
  and the `desktop-windows.yml` run (build + smoke).
- [ ] **Step 4: Commit** `feat: Windows window follows the desktop controller`.

### Task 11: Build wiring and docs

**Files:**
- Modify: `Makefile` (desktop targets build the chooser; `desktop-run` too),
  `.github/workflows/desktop-mac.yml`, `.github/workflows/desktop-windows.yml` (the web build
  produces `dist-desktop`), `docs/desktop.md` (local or Cloud, Switch Location…, browser
  sign-in, relay in Cloud, `cloudOriginStamp` for test builds), `docs/regression-test-plan.md`
  (desktop items: chooser, upgrade path, Cloud sign-in, switching, offline, `mas` billing,
  Windows object message), `CLAUDE.md` (desktop line: local or Econumo Cloud chooser; bridge
  and loopback sign-in pointer to the spec)

- [ ] **Step 1:** Make the changes. **Step 2: Verify** `make go-lint`, `pnpm build`, and a
  local `make desktop-run` on Linux prints the chooser URL (stub window).
- [ ] **Step 3: Commit** `docs: Desktop local or cloud`.

## Out of this plan

- Sign in with Apple revocation on account deletion: its own server PR before the `mas`
  submission.
- In-app purchase (step 3): later, by owner decision.

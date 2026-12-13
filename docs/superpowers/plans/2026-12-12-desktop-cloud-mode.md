# Desktop Cloud Mode Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The desktop app asks on first launch whether to keep budgets on this computer or use
Econumo Cloud, shows the chosen one in its window, signs in to Cloud through the system browser,
and lets the user switch later.

**Architecture:** The Go shell (`cmd/desktop`) gains a controller that owns the location (local
or Cloud), starts the local server only in local mode, serves a bundled chooser from its own
loopback listener, and pins the window to one origin at a time. Native shells (Cocoa, WebView2)
become thin: they ask Go about navigations and downloads, forward page messages and load
failures, and run `navigate`/`eval`/`bringToFront`/`setTitle`/`openExternally`. Provider
sign-in in Cloud returns through a short-lived `127.0.0.1` listener carrying the existing
one-time handoff code, bound to an attempt nonce and the Cloud origin.

**Tech Stack:** Go (stdlib net/http, cgo Objective-C on macOS, go-webview2 v1.0.23 on Windows),
React 19 + Vite + TypeScript, sqlc with SQLite and PostgreSQL migrations.

**Spec:** `docs/superpowers/specs/2026-12-12-desktop-cloud-mode-design.md`

## Global Constraints

- Two locations only: `local` (On this computer) and `cloud` (Econumo Cloud). No self-hosted
  servers in the desktop app.
- Cloud origin: `https://app.econumo.com`; test builds stamp `-X main.cloudOriginStamp=<https
  origin>`; never from the environment.
- Server mode stays byte-identical for browser users: nothing changes without `client=desktop`
  or the user-agent marker; `econumo-config.js` is untouched.
- User-agent marker appended by the shell: `EconumoDesktop/<version> (<channel>)`, channel one of
  `direct`, `mas`, `msstore`.
- `isDesktop()` keeps meaning "the local desktop server" (it disables the service worker and App
  lock); "inside the desktop window" is the new `inDesktopShell()`.
- `mas`: no purchase, plan, checkout, billing portal, sale/partner offer ("Pay for {name}"
  included) or upgrade prompt in any window, first paint included; Delete my data reachable
  through Settings → Profile.
- The per-launch desktop key only ever appears in the local app's URL.
- One canonical origin function per stack: lowercase `scheme://host[:port]`, default ports
  (80/443) dropped. Go: `originOf` (Task 2) in the shell, the same rule for `iss` (Task 1).
- Loopback return: `http://127.0.0.1:<port>/econumo-signin#<url.Values.Encode()>`, keys `kind`
  (`login`|`link`|`error`), `code` (login/link), `error` + `intent` (error), `nonce`, `iss`.
  Desktop error codes: `denied`, `account_exists_password`, `email_unverified`,
  `email_required`, `account_inactive`, `identity_taken`, `provider_already_linked`,
  `provider_error`, `registration_disabled`. Session tokens, provider tokens and `flow` never
  go to loopback.
- macOS 13+ for both modes.
- Copy (en): chooser "Where would you like to use Econumo?"; "On this computer" / "Keep your
  budgets here. Works offline."; "Econumo Cloud" / "Use the same budgets across your devices.";
  waiting dialog "Finish signing in in your browser" + Cancel; browser tab "You can close this
  tab and return to Econumo."; recovery "Can't reach Econumo Cloud" with Retry and Switch
  Location…; local failure "Econumo couldn't open the data on this computer." with Retry and
  Switch Location…, plus, when the saved port is taken, "Start on a new address" with the warning
  "Changes not yet sent stay at the old address."; relay "Econumo is not running on this computer. Choose On this computer to
  connect AI apps to local data."; menu "Switch Location…"; window title in Cloud
  `Econumo — app.econumo.com`.
- Analytics keys: `appDesktopCloud` (prop `channel`), `appDesktopLocal`,
  `appDesktopBrowserSignIn`. Cloud and local launch events are mutually exclusive. The chooser
  sends nothing.
- Repo rules (CLAUDE.md): i18n parity in all 11 catalogues (Go guard `internal/test/i18ntest`
  too), metrics coverage, offline coverage, regression plan, migrations on both engines above
  every released version, comments only for the non-obvious why.
- Rollout: the hosted SPA side (Tasks 1, 4, 5) reaches Econumo Cloud (`main`) before any
  desktop build with Tasks 6–9 is distributed. `docs/desktop.md` records the first `main`
  commit containing Tasks 1, 4 and 5 (this PR's merge) as the oldest build Cloud may roll back
  to once a desktop build with Cloud is out (an older bundle shows purchase controls in `mas`
  and starts OAuth as `web`, which the window cannot finish).

## Review Focus

1. A second provider click while an attempt is pending, or a late browser return after
   Switch Location / reload: only the current attempt's result reaches the page.
2. Econumo Cloud unreachable at launch with no cached shell: the recovery page, Retry and Switch
   Location… all work; leaving local waits for the old server before a new one starts.
3. A WebView2 page posting a non-string message: ignored, and the same process still answers
   the next bridge request.
4. Today's users (a local database, no saved location) go straight into the local app; a saved
   Cloud choice with a damaged local database still opens Cloud.
5. `mas` with billing configured and trial, sale, partner and read-only data: no purchase
   wording on any route, Delete my data reachable.

Owning tasks: 1 → Tasks 3, 5, 7; 2 → Task 7; 3 → Task 9; 4 → Tasks 2, 7; 5 → Task 4.

---

### Task 1: Server — desktop return for provider sign-in

**Files:**
- Modify: `internal/model/oauth.go`, `internal/model/oauth_dto.go`, `internal/model/oauth_test.go`
- Create: `internal/infra/storage/migrations/sqlite/20261216000000.sql`,
  `internal/infra/storage/migrations/pgsql/20261216000000.sql`
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/oauth.sql` (+ `sqlc generate`),
  `internal/oauth/repo/state*.go`, `internal/oauth/start.go`, `internal/oauth/callback.go`,
  `internal/oauth/service.go`
- Test: `internal/oauth/service_test.go`, `internal/oauth/api/endpoints_test.go`,
  `internal/oauth/repo` round-trip test, `internal/test/apiparity` (scenario + normalizer +
  goldens)

**Interfaces:**
- Produces: `model.OAuthClientDesktop = "desktop"`; `StartOAuthRequest{ReturnPort
  json.RawMessage json:"returnPort"; ReturnNonce json.RawMessage json:"returnNonce"}`, parsed
  (integer / string) only when `Client == "desktop"`, so a web request with wrong-typed extras
  decodes and validates exactly as today; accessors `Port() int` and `Nonce() string`; `OAuthState{ReturnPort int;
  ReturnNonce string}`; the loopback URL format in Global Constraints.

- [ ] **Step 1: Failing validation tests** (`oauth_test.go`, each case unmarshals wire JSON into
  `StartOAuthRequest` before `Validate`, since the two fields are raw JSON; provider always set): `{Provider:
  "google", Client:"desktop", ReturnPort:50123, ReturnNonce:"abcdefghijklmnop"}` valid; desktop
  with port 0 / 1023 / 65536 → `returnPort`; nonce `""` / `"short"` / 16 chars with a space →
  `returnNonce` (rule `^[A-Za-z0-9_-]{16,128}$`); web with a port or nonce stays valid and the
  fields are ignored (not stored), as unknown fields are today, including wrong-typed values
  (`"returnPort":"x"` on web login and web link stays a 200 at the HTTP level); keep a real unknown-client row
  (`Client:"app"` → `client`); the old `Client:"desktop"` row without port now fails on
  `returnPort`. In `internal/test/apiparity/catalogue_oauth.go`, replace the invalid-client
  example `desktop` with `app`.
- [ ] **Step 2: Failing service tests** (harness origin `https://app.example.test`):
  `TestDesktopLoginReturnsToLoopback` — redirect equals
  `"http://127.0.0.1:50123/econumo-signin#" + url.Values{"kind":{"login"},"code":{code},"nonce":{n},"iss":{"https://app.example.test"}}.Encode()`
  and `ExchangeHandoff(code, flow)` succeeds; `TestDesktopLinkReturnsToLoopback` (`kind=link`,
  `CompleteLink` succeeds); `TestDesktopErrorsReturnToLoopback` over every Global Constraints
  error code reachable in the harness, intent `login` and `link`; `TestDesktopInvalidState`
  → `https://app.example.test/login?oauthError=invalid_state`; `TestWebRedirectsUnchanged`.
- [ ] **Step 3: Failing HTTP tests** (`endpoints_test.go`): Google/OIDC GET callback and Apple
  `form_post` POST callback for a desktop state answer the same status as today (302) with the
  loopback `Location`; web states unchanged.
- [ ] **Step 4: Run** `GOTOOLCHAIN=go1.27.1 /usr/local/go/bin/go test ./internal/model/ ./internal/oauth/...` — FAIL.
- [ ] **Step 5: Implement.** Migration: SQLite `return_port INTEGER NOT NULL DEFAULT 0`,
  `return_nonce TEXT NOT NULL DEFAULT ''`; PostgreSQL the same with the integer type that makes
  the generated field match the SQLite adapter's (read `internal/oauth/repo/state_pgsql.go`
  first; convert in the shim if widths differ). ASCII-only SQL, `;` at line end. Thread the
  fields through `start` and the repo. Replace `successURL(code)`, `linkPendingURL(code)` and
  `errorURL*` with st-aware builders: desktop state → loopback URL; every failure after
  `consumeState` goes through the st-aware error builder (`registration_disabled` and
  `account_inactive` included). `iss` = canonical origin of `s.appURL`, computed once.
- [ ] **Step 6: Regenerate** `sqlc generate` (before the round trip, which uses the new
  fields), then the repo round trip on both engines: a legacy web row and a desktop row read back
  equal (`DBTEST_ENGINE=pgsql make test-repo-pgsql` locally if PostgreSQL is available, else CI).
- [ ] **Step 7: Regenerate** `make swagger`; teach `internal/test/apiparity/normalize.go`
  the `desktop.` state prefix; add a `start-login` desktop scenario;
  `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`; inspect the diff.
- [ ] **Step 8: Run** `make go-test` — PASS. **Commit** `feat: Provider sign-in can return to the desktop app over loopback`.

### Task 2: Shell core — location preference, Cloud origin, navigation policy

**Files:**
- Create: `cmd/desktop/location.go`, `cmd/desktop/cloud.go` (+ tests)
- Modify: `cmd/desktop/navpolicy.go`, `cmd/desktop/navpolicy_test.go`, callers of the old
  `keepsInWindow`/`isAppURL` (Windows `navigationStarting` keeps passing the local origin until
  Task 7)

**Interfaces:**
- Produces:
  - `type location string`; `locationLocal = "local"`, `locationCloud = "cloud"`
  - `loadLocation(dir string) (location, bool, error)`; `saveLocation(dir string, l location) error`
    (`location.json` = `{"location":"cloud"}`, temp file + rename; unknown value = not saved)
  - `startupLocation(dir string) (loc location, choose bool)` — saved wins; else an existing
    `econumo.sqlite` means local; else choose
  - `var cloudOriginStamp string`; `cloudOrigin() string`; `cloudHost() string`
  - `originOf(raw string) (string, bool)`
  - `keepsInWindow(raw, pinned string, bootstrapping bool) bool`
  - `allowsDownload(source, pinned string) bool`

- [ ] **Step 1: Failing tests.** `TestStartupLocation` (saved cloud, saved local, none+db →
  local, none+no db → choose, corrupt file → as none, saved cloud + db present → cloud);
  `TestSaveLocationAtomic`; `TestCloudOrigin` (empty → `https://app.econumo.com`;
  `https://test.econumo.com` ok; `http://x`, `https://x/p`, `https://u@x`, `https://x?q` →
  default); `TestOriginOf` (`HTTPS://App.Econumo.com:443/x` → `https://app.econumo.com`,
  `http://127.0.0.1:80` → `http://127.0.0.1`); `TestKeepsInWindow`: pinned Cloud — same origin
  true, `:443` true, sibling host false, `blob:https://app.econumo.com/u` true,
  `blob:http://127.0.0.1:1/x` false, `econumo://x` false, `about:blank` true only while
  bootstrapping; pinned local `http://127.0.0.1:8123` — today's cases, `localhost:8123`
  accepted only for a local pin; `TestAllowsDownload` (same origin / its blob true; other origin,
  `data:`, unparseable false).
- [ ] **Step 2: Run** `go test ./cmd/desktop/ -run 'Location|CloudOrigin|OriginOf|KeepsInWindow|AllowsDownload'` — FAIL.
- [ ] **Step 3: Implement.** **Step 4: Run** — PASS; `GOOS=windows go vet ./cmd/desktop/`.
- [ ] **Step 5: Commit** `feat: Desktop location preference and origin-pinned navigation`.

### Task 3: Shell core — loopback sign-in listener

**Files:**
- Create: `cmd/desktop/signin.go`, `cmd/desktop/signin_page.html` (embedded), `cmd/desktop/signin_test.go`

**Interfaces:**
- Consumes: `originOf` (Task 2); loopback format and error codes (Global Constraints).
- Produces:
  - `type signinResult struct { Nonce, Kind, Code, Error, Intent string }`
  - `newSigninManager(deliver func(signinResult), expired func(nonce string), timeout time.Duration) *signinManager`
  - `(*signinManager).Begin(pinned string) (port int, nonce string, err error)` — closes any
    pending attempt first; binds `127.0.0.1:0`; nonce = 16 random bytes base64url (22 chars)
  - `Cancel(nonce string)` (no-op for another nonce), `Pending() (nonce string, ok bool)`, `Close()`
  - `const signinTimeout = 10 * time.Minute`

Listener: `GET /econumo-signin` → the embedded page with CSP
`default-src 'none'; script-src 'sha256-<hash of the inline script>'; form-action 'self'; base-uri 'none'`.
Its script copies `location.hash` fields into a hidden form, calls `history.replaceState` to drop
the fragment, then submits the form (`POST /econumo-signin`,
`application/x-www-form-urlencoded`). POST accepted only when: `Host` = `127.0.0.1:<port>` (GET
too), `Origin` = `http://127.0.0.1:<port>`, body ≤ 4 KiB, nonce equals the pending attempt
(constant time), `iss` = the attempt's pinned origin, valid `kind`, non-empty `code` for
login/link, `error` in the list and `intent` in `login|link` for errors. Accepted → deliver once,
answer the close-this-tab page, close. Refused → 400 "This sign-in link is not valid.", attempt
kept. Other paths 404. Timeout → close and call `expired(nonce)`.

- [ ] **Step 1: Failing tests** (real HTTP to the bound port): `TestSigninDeliversOnce` (result
  carries the nonce; second POST refused); wrong `Host` on GET and POST; wrong/missing `Origin`;
  wrong nonce; right nonce with `iss=https://evil.test` → 400 and nothing delivered; error kind
  with `account_inactive`; unknown error refused; oversize body refused;
  `TestSigninNewBeginReplacesOld` (old nonce refused wherever it is sent, including if the OS
  reuses the port; new attempt delivers); `TestSigninCancelRaceWithReturn` (concurrent Cancel and
  POST under `-race`: at most one delivery, never after Cancel returned);
  `TestSigninTimeoutCallsExpired`; `TestSigninPageCSP` (header exact, hash matches the served
  inline script, no external URL, `history.replaceState` before submit).
- [ ] **Step 2: Run** `go test -race ./cmd/desktop/ -run Signin` — FAIL. **Step 3: Implement.**
- [ ] **Step 4: Run** — PASS. The real-browser round trip (CSP, form submit, fragment cleared)
  needs a provider and a system browser, so it is a manual check in Task 10's list; these tests
  prove the server side of it.
- [ ] **Step 5: Commit** `feat: Loopback listener for desktop browser sign-in`.

### Task 4: Web — desktop marker, request origin guard, store gates, `mas` billing

**Files:**
- Create: `web/src/lib/desktopShell.ts` (+ test), `web/src/features/desktop/useDesktopStartEvent.ts` (+ test)
- Modify: `web/src/lib/config.ts` (+ test), `web/src/api/client.ts` (+ test), `web/src/api/oauth.ts`
  (`getProviderList(host)` refuses another origin in the shell),
  `web/src/features/install/installPrompt.ts`, `web/src/features/notifications/push/support.ts`,
  `web/src/features/notifications/PushRow.tsx` (row not rendered in the shell),
  `web/src/features/auth/RegistrationPage.tsx`, `web/src/lib/metrics.ts`, the signed-in layout
  (mount `useDesktopStartEvent`), `locales/*.json`, `docs/regression-test-plan.md`

**Interfaces:**
- Produces: `desktopShellInfo(ua?: string): { version: string; channel: DesktopChannel } | null`
  (regex `/EconumoDesktop\/(\S+) \((direct|mas|msstore)\)/`); `inDesktopShell(): boolean`;
  `desktopChannel()` = config `DESKTOP_CHANNEL`, else the marker's, else `direct`;
  `getBillingUrl()` = `''` when `desktopChannel() === 'mas'`; `isCustomApiAllowed()` false in the
  shell; METRICS `DESKTOP_CLOUD: 'appDesktopCloud'`, `DESKTOP_LOCAL: 'appDesktopLocal'`.

- [ ] **Step 1: Failing tests.**
  - `desktopShell.test.ts`: marker parsed from a WebKit and an Edge UA; absent / unknown channel → null.
  - `config.test.ts`: marker `mas` → `desktopChannel()==='mas'`, `isStoreBuild()`,
    `getBillingUrl()===''` with `BILLING_URL` set; in the shell `backendHost()` is
    `location.origin` despite a stored `backendHost`.
  - `client.test.ts` with a recording adapter: in the shell, a request whose resolved URL
    (absolute URL, or `baseURL` override) is another origin is rejected and the adapter records
    **zero** requests — with and without a stored token, and for login-user and exchange-handoff
    bodies; same-origin requests pass; outside the shell nothing changes. In the shell the API
    client uses axios's `fetch` adapter with `fetchOptions: { redirect: 'error' }`, so a 307/308
    to another origin never re-sends a password or handoff body; a test with a mocked `fetch`
    asserts the option on login-user and exchange-handoff calls.
  - Install prompt unavailable and the Push row absent (Inbox and Telegram rows present) in the shell.
  - Registration page shows the usage-data line when `inDesktopShell() && isStoreBuild() &&
    isProductAnalyticsBuild()`, not otherwise.
  - Route-level `mas` test (Review Focus 5), one case per banner variant because one banner
    outranks the others (sale running; own trial ending; own read-only; partner trial; partner
    read-only), each with `BILLING_URL` set: render the signed-in
    layout, Settings, Settings → Profile and Connections, cold (empty query cache) and with a
    persisted cache: no text from `subscription.banner.cta`, `subscription.banner.sale_cta`,
    `subscription.settings.portal`, the partner pay action, or any other billing key found by
    the Step 3 grep; the read-only line present; Delete my data reachable from Profile;
    `useOpenBillingPortal().open()` is a no-op.
  - `useDesktopStartEvent`: in the shell and not `isDesktop()`, signed in → `appDesktopCloud`
    `{channel}` once per install (localStorage flag); `isDesktop()` → `appDesktopLocal` once and
    never `appDesktopCloud`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/lib src/api src/features/access src/features/auth src/features/settings src/features/connections src/features/notifications src/features/desktop` — FAIL.
- [ ] **Step 3: Implement.** Grep all `subscription.`, `billing`, sale and partner render paths
  and confirm each is gated by `getBillingUrl()` / `billingEnabled`; gate any that is not.
- [ ] **Step 4: Run** the same tests, `pnpm lint`, `pnpm tsc -b`, `pnpm vitest run src/lib/metrics-coverage.test.ts`,
  `go test ./internal/test/i18ntest/` — PASS. **Step 5: Commit** `feat: Hosted app recognises the desktop window`.

### Task 5: Web — bridge client, browser sign-in, logout

**Files:**
- Create: `web/src/lib/desktopBridge.ts` (+ test), `web/src/features/auth/DesktopSignInDialog.tsx` (+ test)
- Modify: `web/src/api/oauth.ts`, `web/src/features/auth/oauthQueries.ts` (+ test),
  `web/src/features/auth/LogoutPage.tsx` (+ test), `ProviderButtons.tsx`,
  `web/src/features/settings/LinkedAccountsPage.tsx`, `web/src/lib/metrics.ts`, `locales/*.json`

**Interfaces:**
- Consumes: `inDesktopShell()` (Task 4).
- Produces (wire contract for Tasks 6–7):
  - every page → shell message also carries `"doc":"<random id minted at page load>"`; every
    shell → page reply or event echoes it
  - page → shell: a JSON **string** through `window.webkit.messageHandlers.econumo.postMessage`
    (macOS) or `window.chrome.webview.postMessage` (Windows):
    `{"id":"<uuid>","op":"signin.begin"}`, `{"op":"signin.cancel","nonce":"…"}`,
    `{"id":"<uuid>","op":"open","url":"https://…"}` (acknowledged like `signin.begin`)
  - shell → page: the shell evaluates `window.__econumoDesktop&&window.__econumoDesktop.receive(<object>)`:
    `{"id":…,"ok":true,"port":N,"nonce":"…"}`, `{"id":…,"ok":false}`,
    `{"event":"signin.result","nonce":"…","kind":…,"code"?,"error"?,"intent"?}`,
    `{"event":"signin.expired","nonce":"…"}`
  - `beginSignIn(): Promise<{port:number; nonce:string}>` (rejects after 5 s), `cancelSignIn(nonce)`,
    `openInBrowser(url)`, `onSignInEvent(cb): () => void`. `chrome.webview` `message` events are
    ignored (go-webview2 echoes every message back).
  - METRICS `DESKTOP_BROWSER_SIGN_IN: 'appDesktopBrowserSignIn'`.

Flow in the shell: `useStartOAuth`, BEFORE any await, bumps an in-memory attempt counter, clears
the stored nonce and cancels the previous shell attempt (so a queued result for it can no longer
match anything), then
`beginSignIn` → `startLogin`/`startLink` with `client:'desktop', returnPort, returnNonce`; after
each await it stops (and cancels the shell attempt) if the counter moved, so a late first
response never overwrites the second. Only then: remember `flow` and the nonce in
`sessionStorage` (one slot each) → `openInBrowser(url)` → show `DesktopSignInDialog`. Results
are received by `DesktopSignInListener`, mounted once at the app root ABOVE `RequireAuth` in
the shell, so App lock or leaving the page never drops them. On page load in the shell, a stored
nonce with no live attempt in memory is an abandoned attempt (reload): send `signin.cancel` for
it and clear the nonce slot only (`flow` is replaced by the next start or taken by the callback).
The listener acts only on a result whose nonce equals the in-memory active attempt's nonce (and
the stored one). On an accepted result it clears the nonce slot BEFORE navigating and keeps `flow`
for the exchange. Cancel → `cancelSignIn(nonce)`, clear both slots. A result or expiry
whose nonce is not the stored one is ignored. Result login → `location.assign('/oauth/callback#handoff=' + code)` (a public route, not behind
App lock); link → the listener itself calls `complete-link` with the code and `flow` (the
session is already held, App lock or not) and then navigates to
`/settings/profile/linked-accounts`; error → the existing `oauthError`
pages; expired → dialog closes with no message. `appDesktopBrowserSignIn` fires after a
successful exchange or link completion that began in the shell. `LogoutPage` in the shell: a
non-empty `logoutUrl` → `openInBrowser(logoutUrl)` (works for a same-origin OIDC URL too), then
`/login` only after the shell acknowledges the open (`{"id":…,"op":"open"}` → `{"id":…,"ok":…}`);
on `ok:false` or no reply in 5 s the window still goes to `/login`, and the end-session URL is
shown there as a link the user can copy or open (test: a refused same-origin OIDC open leaves
that link on `/login`). Outside the shell everything is byte-identical.

- [ ] **Step 1: Failing tests:** bridge sends a string and resolves only on its `id`, ignores
  echoes and other ids, times out; `useStartOAuth` in the shell sends desktop fields and never
  assigns the provider URL; outside the shell the request is `{provider, client:'web'}`; two
  starts whose first `startLogin` resolves last → the stored flow, nonce and opened URL are the
  second's; after a reload the abandoned nonce is cancelled and its late result ignored; expiry
  closes the dialog; a link result arriving while App lock is engaged is completed at once by the
  root listener (identity linked even if unlock takes longer than 60 s); after a successful login
  result the callback page still finds `flow` (the reload cleanup does not erase it); logout in the shell calls `openInBrowser`
  with the end-session URL and lands on `/login`.
- [ ] **Step 2: Run** `pnpm vitest run src/lib/desktopBridge.test.ts src/features/auth src/features/settings` — FAIL.
- [ ] **Step 3: Implement.** **Step 4: Run** tests, lint, `tsc -b`, metrics coverage, i18n guard — PASS.
- [ ] **Step 5: Commit** `feat: Desktop window signs in through the system browser`.

### Task 6: Web — the bundled chooser

**Files:**
- Create: `web/desktop/index.html`, `web/desktop/vite.config.ts`, `web/desktop/embed.go`
  (package `desktopweb`, `//go:embed all:dist`), `web/desktop/embed_test.go`,
  `web/desktop/dist/.gitkeep` (kept like `web/dist/.gitkeep`),
  `web/src/desktopChooser/{main.tsx,ChooserApp.tsx}` (+ test)
- Modify: `web/package.json` (`build:desktop` = `vite build -c desktop/vite.config.ts`; `build`
  unchanged), `Makefile` (every desktop target and `desktop-run` run `pnpm build:desktop` before
  `go build`), `.github/workflows/desktop-mac.yml` and `desktop-windows.yml` (same, before their
  builds), `locales/*.json` (`desktopChooser.*`), the web coverage guards only if they scan
  this entry. The server Dockerfile is untouched (only `cmd/desktop` imports `desktopweb`).

**Interfaces:**
- Produces: `desktopweb.FS() (fs.FS, bool)` rooted at `web/desktop/dist`, false when only the
  placeholder exists (`index.html` absent). The chooser fetches `GET /state.json` →
  `{"current":"local"|"cloud"|"","view":"choose"|"offline"|"localFailed"}` and sends
  `{"op":"location.choose","location":"local"|"cloud"}`, `{"op":"location.cancel"}`,
  `{"op":"location.retry"}`, `{"op":"location.switch"}` with Task 5's transport rule.

Views: **choose** (Global Constraints copy, current marked, Cancel only when `current` is set);
**offline** (recovery copy; Retry → `location.retry`; Switch Location… → `location.switch`, which
shows **choose**); **localFailed** (local failure copy; Retry, Switch Location…). Language from
`navigator.language` over the 11 catalogues, `en` fallback. App Tailwind tokens; no network
calls except `/state.json`; no analytics; asset paths relative so they load under the Task 7
CSP.

- [ ] **Step 1: Failing tests:** each view renders from `state.json`; each button posts its exact
  message; Cancel only with `current`; `desktopweb.FS` placeholder test.
- [ ] **Step 2: Run** `pnpm vitest run src/desktopChooser && go test ./web/desktop/` — FAIL.
- [ ] **Step 3: Implement.** **Step 4: Run** tests, lint, `pnpm build:desktop` (produces
  `web/desktop/dist/index.html`), `go test ./web/desktop/`, `make -n desktop-mac` shows the
  chooser build — PASS.
- [ ] **Step 5: Commit** `feat: Bundled desktop location chooser`.

### Task 7: Shell — controller, bridge, chooser server

**Files:**
- Create: `cmd/desktop/controller.go`, `cmd/desktop/bridge.go`, `cmd/desktop/chooser.go` (+ tests)
- Modify: `cmd/desktop/main.go` (`runApp`, `runningServer.stop` waits for exit),
  `cmd/desktop/mcprelay.go`, `cmd/desktop/shell_other.go` (+ `shell_other_test.go`),
  `cmd/desktop/shell_darwin.go` and `cmd/desktop/shell_windows.go` (compile-compatible adapters
  for the new contract that keep today's behavior; full wiring in Tasks 8–9)

**Interfaces:**
- Consumes: Tasks 2, 3, 6.
- Produces (native side implemented in Tasks 8–9):
  ```go
  type windowOptions struct {
      URL             string
      Title           string
      UserAgentSuffix string                           // "EconumoDesktop/<version> (<channel>)"
      KeepsInWindow   func(url string, bootstrapping bool) bool
      AllowsDownload  func(url string) bool
      OnMessage       func(origin, body string)        // main frame only, string bodies only
      OnNavigationStarted func()                       // every main-frame navigation start
      OnLoadFailed    func(url string)                 // main-frame navigation failed
      OnSwitch        func()                           // menu item
      OnQuit          func()
  }
  func runWindow(opts windowOptions) error
  func navigateWindow(url string)   // any goroutine
  func evalInWindow(js string, generation uint64) // any goroutine; dropped if a newer main-frame navigation started
  func bringWindowToFront()
  func setWindowTitle(title string)
  func openExternally(url string) bool // per-platform, http(s) only; false when the OS refused
  ```
  `newController(dir string, deps controllerDeps) *controller` with `initialURL() string`,
  `pinned() string`, `keepsInWindow(url string, boot bool) bool`, `allowsDownload(url string) bool`,
  `handleMessage(origin, body string)`, `loadFailed(url string)`, `switchRequested()`,
  `shutdown()`. `controllerDeps`: `startLocal func() (localServer, error)` where
  `localServer{URL string; Stop func()}` and `Stop` returns only after the server goroutine has
  exited and `listening` is withdrawn; `navigate`, `eval`, `front`, `title`, `openExternal`,
  `chooserAssets fs.FS`, `channel`, `version`.

Rules:
- Start-up: `startupLocation`; local starts the server first (as today); Cloud and the chooser
  never start it, so a damaged local database cannot block Cloud.
- Chooser server: `127.0.0.1:0`; exact `Host`; serves the assets and `state.json` with
  `Cache-Control: no-store` and CSP `default-src 'self'; frame-ancestors 'none'; base-uri 'none'`.
- `pinned()` is the chooser, local or Cloud origin; it changes only when the controller navigates.
- Every main-frame navigation start bumps a navigation generation (native `OnNavigationStarted`
  callback, added to `windowOptions`); each queued eval carries the generation it was built for
  and the native side runs it only if the generation is unchanged at execution time on the UI
  thread.
- Replies, results and `front` go only to the document that asked: the page puts a random
  `doc` id (minted at load) in every message, the controller remembers the latest `doc` per
  pinned origin and drops any queued reply or event whose `doc` is no longer current; the page
  ignores replies whose `id` it does not hold.
- Bridge: body ≤ 16 KiB (an OIDC end-session URL carries the ID token), a JSON object, else
  dropped. `signin.*` and `open` only when `origin ==
  cloudOrigin()` and Cloud is pinned. `open` accepts `https:` only, calls `openExternal` and replies with its result as `ok`.
  `location.*` only when `origin` is the chooser origin and the chooser is pinned. Unknown ops
  dropped silently. Replies via `encoding/json` into the `receive(...)` call. A sign-in result
  or expiry is evaluated only while Cloud is still pinned (else dropped); a result also calls
  `front`.
- Choosing saves the location immediately, then: local → reuse the running server if there is
  one, else `startLocal` (an error shows `localFailed`), navigate to its URL; Cloud → stop the
  local server (waits), navigate to Cloud. `Cancel` returns to the current location without
  touching the server. `location.retry` retries the saved location (local start again, or
  re-navigate Cloud). Leaving Cloud cancels any sign-in attempt.
- Local keeps its saved port whenever a database exists, on a switch AND at startup: if the port
  is taken (the other installed build, another process), show `localFailed` with Retry and
  "Start on a new address" (today's silent behavior, now explicit, warning that changes not yet
  sent stay at the old address) instead of picking a new port (`choosePort` and the bind retry
  in `runApp`). First launch with no database picks a port as today. Add copy for the button
  and warning to Global Constraints' list when implementing.
- Neither the chooser listener nor a sign-in listener may hold the saved local port: if the OS
  hands out that port, close and bind again (`choosePort` would otherwise move the local app to
  a new origin, stranding its origin-scoped offline edits).
- `loadFailed(url)` acts only when Cloud is pinned and `url`'s origin is Cloud; the native side
  reports only the latest main-frame navigation, never a cancellation, and treats a Cloud
  main-frame HTTP status ≥ 400 as a failure (a cold proxy 404/503).
- Title `Econumo — <cloudHost()>` in Cloud, `Econumo` otherwise.
- Relay: keep the live-lock check first; when the app holds the lock but has no `listening` file
  and the saved location is Cloud, `appEndpoint` returns a distinct `errCloudMode` that
  `relayOne` maps to the Global Constraints relay message in its JSON-RPC error (today it maps
  every endpoint error to the generic one).

- [ ] **Step 1: Failing tests** with fake deps: `TestFirstLaunchShowsChooser`; `TestUpgradeGoesLocal`;
  `TestSavedCloudSkipsLocalServer` (startLocal never called even with a corrupt db file);
  `TestChooseCloudStopsLocalAndWaits` (Stop returns before navigate); `TestRapidSwitching`
  (local → Cloud → local → Cloud: never two servers alive, `listening` belongs to the live one);
  `TestCloudLoadFailureShowsOffline` + `TestRetryReloadsCloud` + `TestOfflineSwitchShowsChooser`;
  `TestLocalStartFailureShowsLocalFailed` + `TestRetryAfterLocalFailureRetriesLocal`;
  `TestChooseLocalReusesRunningServer`; `TestReturnToLocalKeepsPort` (port taken → localFailed,
  saved port unchanged, Retry succeeds once it is free; the same at startup after a relaunch;
  "Start on a new address" picks a new port); `TestListenersAvoidSavedPort`;
  `TestLoadFailedIgnoredForOtherOrigin`; `TestCancelKeepsServer`; `TestBridgeOriginRules`
  (signin.begin from the chooser origin, location.choose from Cloud, location.choose from the
  chooser origin while Cloud is pinned, anything from `https://evil.test`: all dropped);
  `TestBridgeDropsBadBodies` (`"\"x\""`, `[]`, 17 KiB, invalid JSON);
  `TestOpenHttpsOnly` (an 8 KiB https URL is opened and acknowledged); `TestSigninResultOnlyWhileCloudPinned` (result after switching away →
  no eval); `TestSigninResultFrontsWindow`; `TestChooserServerHostAndHeaders`; relay test.
- [ ] **Step 2: Run** `go test ./cmd/desktop/` — FAIL. **Step 3: Implement.**
- [ ] **Step 4: Run** `go test -race ./cmd/desktop/`, `GOOS=windows go vet ./cmd/desktop/`,
  `GOOS=darwin CGO_ENABLED=0 go vet ./cmd/desktop/` (stub) — PASS; macOS cgo compile happens in
  Task 8's CI run.
- [ ] **Step 5: Commit** `feat: Desktop controller switches between local and Econumo Cloud`.

### Task 8: macOS shell plumbing

**Files:**
- Modify: `cmd/desktop/shell_darwin.go`, `cmd/desktop/shell_darwin.m`,
  `deploy/desktop/macos/sandbox-smoke.sh`, `.github/workflows/desktop-mac.yml`

Requirements: `//export` Go callbacks for keepsInWindow, allowsDownload, message, load failure,
switch; the `.m` file drops its own link rules and asks Go. `applicationNameForUserAgent` = the
suffix. `WKScriptMessageHandler` `econumo`: forward only `frameInfo.isMainFrame` messages whose
body is an `NSString`; origin from `frameInfo.securityOrigin` (default port omitted). Report
`didFailNavigation` / `didFailProvisionalNavigation` for the latest main-frame navigation (track
every main-frame start in `didStartProvisionalNavigation:`, which covers `loadRequest:`, the
Reload command and page-initiated navigations; ignore `NSURLErrorCancelled` and older
navigations), and treat a Cloud main-frame response with status ≥ 400 in
`decidePolicyForNavigationResponse` as a failure. Downloads (navigation-action and
navigation-response paths) only when `allowsDownload(url)`; also implement
`download:willPerformHTTPRedirection:newRequest:decisionHandler:` and allow the redirect only
when `allowsDownload(newRequest.URL)`; otherwise cancel. New-window requests
(`createWebViewWithConfiguration`) go through `openExternally` as today; add the Go-callable
`openExternally(url string)` adapter over the existing Objective-C opener for the bridge. Menu **Econumo → Switch Location…** calls the switch callback. `navigateWindow`,
`evalInWindow`, `bringWindowToFront` (`activateIgnoringOtherApps:` + `makeKeyAndOrderFront:`),
`setWindowTitle` dispatch to the main queue. Smoke: seed `location.json` = local before the
existing clean-install wait for `listening`; add a clean-chooser case (no `location.json`, no
database): the app stays up, no `listening` appears, no database is created, and — inspectable
test builds only (`inspect_on.go`) — the log carries the chooser URL; the smoke fetches `/`,
`/state.json` and the first script asset it references and expects 200s with the CSP header.

- [ ] **Step 1: Implement.** **Step 2: Verify** on CI: push and run `desktop-mac.yml`
  (build + sandbox smoke) — PASS.
- [ ] **Step 3: Commit** `feat: macOS window follows the desktop controller`.

### Task 9: Windows shell plumbing

**Files:**
- Modify: `cmd/desktop/shell_windows.go`, `cmd/desktop/comnav_windows.go` (+ tests),
  `cmd/desktop/smoke_windows_test.go`, `.github/workflows/desktop-windows.yml`,
  `deploy/desktop/windows/msix-smoke.ps1`

Requirements:
- User agent: both library getters (`ICoreWebViewSettings.GetUserAgent`,
  `ICoreWebView2Settings2.GetUserAgent`) pass a null out-pointer, so read `get_UserAgent` with a
  raw vtable call in `comnav_windows.go` (the `comGetURI` pattern, freeing the string with
  `CoTaskMemFree`), then `PutUserAgent(ua + " " + suffix)` before the first navigation; the smoke
  asserts `navigator.userAgent` contains the marker on the first page.
- **Non-string messages** (Review Focus 3): go-webview2's handler decodes as a string and on
  failure calls the error callback and then `os.Exit(1)`. Register, with a raw
  `AddScriptToExecuteOnDocumentCreated` call that has a completion handler (`Chromium.Init`
  passes none, so registration could finish after the first page loads), and wait for that
  completion, a wrapper that replaces `chrome.webview.postMessage`
  with one forwarding only strings and `postMessageWithAdditionalObjects` with a no-op, both
  defined non-writable and non-configurable. `startPage` must not block the UI thread waiting:
  it returns, and the completion handler (running on the message loop) issues the first
  `Navigate`. Child frames also have `chrome.webview`, but their messages raise the frame's own
  event, which nothing subscribes to; the library's core `WebMessageReceived` subscription is
  what limits `MessageCallback` to the top-level document. `MessageCallback`
  forwards `(originOf(args.GetSource()), message)`.
- Navigation: `navigationStarting` uses the controller and records the navigation id; add raw
  COM getters (the `comnav_windows.go` pattern) for `NavigationId`, `IsSuccess`,
  `WebErrorStatus` on the completed args and, for Cloud, `HttpStatusCode` through
  `ICoreWebView2NavigationCompletedEventArgs2` (QueryInterface on the args; when unavailable,
  skip the status check); call `OnLoadFailed`
  only for the latest id, never for `COREWEBVIEW2_WEB_ERROR_STATUS_OPERATION_CANCELED`, and for
  a Cloud status ≥ 400.
- Downloads: register `DownloadStarting` (ICoreWebView2_4) through the repo's COM helper
  pattern and cancel when `AllowsDownload` is false (the event's URI is the final one, after
  redirects). ICoreWebView2_4 is required: if QueryInterface fails, show the existing
  "WebView2 runtime" message asking to update it and quit, as for a missing runtime.
- Menu bar **File → Switch Location…** (`CreateMenu`/`AppendMenuW`/`SetMenu`, `WM_COMMAND`).
- `navigateWindow`/`evalInWindow`/`setWindowTitle` post a private message handled on the UI
  thread; `bringWindowToFront` restores and calls `SetForegroundWindow` as `secondLaunch` does.
- Smoke: seed `location.json` = local wherever the existing smokes wait for `listening`
  (`desktop-windows.yml` and `deploy/desktop/windows/msix-smoke.ps1`, the reinstall check
  included); add a clean-chooser case fetching `/`, `/state.json` and an asset as on macOS; a
  smoke test with a stamped test Cloud origin served by the smoke posts `{}` and then a valid
  `signin.begin`, and receives the reply in the same process.

- [ ] **Step 1: Implement.** **Step 2: Verify** `GOOS=windows go vet ./cmd/desktop/` locally and
  `desktop-windows.yml` (build + smoke) on CI — PASS.
- [ ] **Step 3: Commit** `feat: Windows window follows the desktop controller`.

### Task 10: Docs

**Files:**
- Modify: `docs/desktop.md` (local or Cloud, Switch Location…, browser sign-in, relay in Cloud,
  `cloudOriginStamp`; the oldest Cloud build `mas` may roll back to; store review notes: the expired-account walkthrough for `mas`, Partner
  Center third-party checkout declaration for `msstore`), `docs/regression-test-plan.md`
  (chooser, upgrade path, Cloud sign-in incl. Apple form POST and Settings linking, cancel and
  focus, switching, offline Cloud cold and cached, `mas` billing, Windows object message),
  `CLAUDE.md` (desktop line: local or Econumo Cloud; pointer to the spec)

- [ ] **Step 1:** Make the changes. **Step 2: Verify** `make go-lint` and that
  `go run ./cmd/desktop` on Linux (after `pnpm build:desktop`) prints the chooser URL (stub
  window) and starts no server.
- [ ] **Step 3: Commit** `docs: Desktop local or cloud`.
- [ ] **Manual checks for the PR body (owner, before release):** first-launch chooser on macOS 13
  and Windows; Google and Apple sign-in through the browser (direct and store builds installed
  side by side); Settings linking; Cancel; window comes forward; switch both ways with queued
  offline edits on each side; Cloud offline cold and cached; `mas` read-only walkthrough; the
  loopback page in Safari, Chrome and Edge (fragment cleared, form accepted, close-this-tab text);
  a CSV export and a foreign-redirect download in Cloud on both platforms.

## Deliberately declined

- MCP relay racing a port the app just released (Codex round 4): a process that can win that
  race runs as the same user and can already read the data folder; the relay keeps today's
  lock-then-`listening` checks.
- An offline edit held only in memory after an IndexedDB failure is lost when Switch Location
  replaces the page, exactly as when the window is closed today.

## Deliberately manual

Driving the rendered chooser, a provider round trip through the loopback page, a foreign
download redirect and a CSV export inside the native engines on CI would need UI automation of
WKWebView and WebView2 that the repo does not have; the cost is out of proportion for a feature
whose server and shell logic are covered by Go and vitest tests. They are on Task 10's manual
list, run on real machines before release.

## Out of this plan

- Sign in with Apple revocation on account deletion: its own server PR before the `mas`
  submission.
- In-app purchase (step 3): later, by owner decision.

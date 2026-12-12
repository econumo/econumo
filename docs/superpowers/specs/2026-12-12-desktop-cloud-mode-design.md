# Desktop app: local or cloud (step 2)

Status: draft, 2026-12-12. Step 2 of the store project
(`2026-12-07-desktop-store-packaging-design.md`, implemented in PR #570); this work stacks on
that branch. The choices marked "decided with Codex" were delegated by the owner ("decide with
Codex based on the best UX").

## Intent

One desktop app per store, and the same app downloaded directly, serves two kinds of user: the
one who keeps a budget on this computer (today's app) and the one who uses Econumo Cloud or their
own Econumo server and wants it in a desktop window instead of a browser tab. The user picks on
first launch and can switch later. Nothing about the local app changes for people who choose it.

## Goals

- A first-run choice: **On this computer** or **Econumo Cloud**, with **Use my own server…** for
  self-hosters.
- Cloud mode shows the hosted web app as it is, top-level in the app window (not an iframe),
  pinned to the chosen server's origin. Other links open in the default browser.
- Google, Apple and custom OIDC sign-in work from the window, through the system browser.
- The choice is remembered; **Switch Location…** changes it later. Local data is never touched by
  a switch.
- All three builds (`direct`, `mas`, `msstore`) ship the cloud option now.
- The Mac App Store build (`mas`) shows no purchase and no call to action to buy anything, in
  cloud mode included (App Review 3.1.3(f), "free stand-alone companion to a paid web-based
  tool"). Account deletion stays.

## Non-goals

- In-app purchase (step 3). With billing hidden in `mas`, step 3 is needed only if Apple refuses
  the 3.1.3(f) reading or the owner later wants to sell inside the app.
- Syncing or moving data between local and cloud.
- More than one remembered custom server.
- Mobile apps.

## Anti-goals

- A remote page that can steer the shell: change the pinned origin, read the per-launch desktop
  key, reach the local server, or start sign-in for another origin.
- A cloud user blocked by the local database (a slow backup, a damaged file) before their window
  opens.
- Any purchase element reaching a `mas` window, on first paint included.

## Store rule this relies on (unverified wording)

Guideline 3.1.3(f), as fetched from a summary of the page (not checked word for word): "Free apps
acting as a stand-alone companion to a paid web-based tool for VoIP, Cloud Storage, Email
Services, or Web Hosting do not need to use in-app purchase, provided there is no purchasing
inside the app, or calls to action for purchase outside of the app." Budgeting is not named. If
the reviewer refuses, the fallbacks are step 3 (in-app purchase) or a `mas` build without the
cloud choice. A self-hosted server can render anything, including a checkout; `mas` cannot
enforce its content (see Risks).

## Approaches

### Where the chooser lives (decided with Codex: bundled page)

- **A bundled page shown without the server (chosen).** The shell shows a small page built from
  the web project (its components, styling and the 11 locale catalogues), packaged into the
  binary and served by the shell itself, not by the Econumo server. The local server starts only
  in local mode. A cloud user's window opens without waiting for the SQLite backup and server
  boot, and the page doubles as the recovery screen ("Can't reach <host>", Retry, Switch
  Location…) on both platforms, offline included.
- A page of the local SPA, server always running: least new code, but every cloud user pays for
  the local backup and boot and depends on a healthy local database.
- Native Cocoa and Win32 dialogs: two hand-built, hand-translated UIs outside the web tests.

### How browser sign-in returns (decided with Codex: loopback)

- **Loopback redirect (chosen, RFC 8252 §7.3).** For a provider click the shell binds a
  short-lived listener on `127.0.0.1:0`; the server, after the provider's normal HTTPS callback,
  sends the browser to `http://127.0.0.1:<port>/<fixed path>` with the existing one-time
  60-second handoff code. The code reaches exactly the running copy that started the sign-in,
  even with the direct and a store build installed side by side, with no OS registration.
- `econumo://` custom scheme: per-OS registration (MSIX manifest included), and the direct and
  store builds fight over the handler.

## Design

### First launch and relaunch

- Window shows "Where would you like to use Econumo?" with two one-click choices:
  - **On this computer**: "Keep your budgets here. Works offline." Starts today's local app
    (profiles / create user), unchanged.
  - **Econumo Cloud**: "Use the same budgets across your devices." Opens
    `https://app.econumo.com`.
  - Under Cloud, **Use my own server…** reveals an address field (see Self-hosted servers). Not
    offered in `mas` (see the `mas` rule).
- Cloud needs per-location web storage (see Sessions and storage). On macOS 13 the Cloud choice
  is shown disabled with "Needs macOS 14 or later"; the local app keeps the macOS 13 floor.
- Start-up: if a saved location preference exists, open it. Only when none exists does an
  existing local database mean "local" (today's users upgrade straight into the local app);
  otherwise show the chooser.
- The window title shows the active host in cloud mode (for example "Econumo — app.econumo.com").

### Switching

- Menu: **Econumo → Switch Location…** (Mac), **File → Switch Location…** (Windows). It opens the
  bundled chooser with the current location marked and a Cancel.
- Switching is staged: the new location opens first; only when its page has loaded (or its
  cached shell has) is the preference saved. A failed switch returns to the previous location.
  Each location keeps its own session and queued offline edits.
- Entering local mode starts the server (with the startup backup); leaving it stops the server
  and withdraws `listening`.

### Self-hosted servers

- A bare host gets `https://`; an explicit port is accepted; a trailing slash or a pasted
  `/login` is accepted; credentials, query, fragment and other paths are rejected.
- HTTPS with a trusted certificate is required. Plain `http://` is accepted only for loopback
  (`localhost`, `127.0.0.1`, `::1`) on another port than the local app's: a LAN server over
  plain HTTP would send passwords and tokens in cleartext, cannot register the service worker
  (no offline start), and conflicts with Microsoft Store policy 10.5.4. The local app's own
  loopback origin is reserved and refused. (Changed from an earlier draft that allowed LAN HTTP.)
- Discovery: the shell fetches `/.well-known/econumo-desktop` (JSON: `protocol` integer and the
  server's canonical `origin` from `ECONUMO_URL`) with a short timeout. Browser config is left
  byte-identical. Messages: "Can't reach this server. Check your network or VPN.", "This
  address doesn't appear to run Econumo.", "Ask your administrator to update Econumo for desktop
  access." The field stays editable with Retry. A redirect to another origin must be confirmed
  by selecting the destination. A server behind a sign-in proxy (the probe gets a login page) is
  not supported in this step: "This server is behind a sign-in page the app can't pass yet."
  (My call.)
- One custom server is remembered beside Econumo Cloud. Replacing it asks first ("This removes
  the saved sign-in and any changes not yet sent to <host>."); the old server's storage is
  deleted only after the new one has opened. (My call.)
- The protocol check runs when a server is chosen and again in the background on every launch,
  after the cached page has loaded, so offline starts are never blocked. A lower `protocol` than
  the app needs shows the bundled "update" page; an unreachable server keeps the cached page.
  Econumo Cloud goes through the same check.

### Cloud window

- Loads the server's SPA top-level. The pinned origin is exact scheme + host + effective port.
  Same-origin `blob:` exports stay in the window; other web links go to the default browser;
  other schemes are cancelled. Only the bundled chooser can change the pinned origin.
- Downloads are accepted only from the pinned origin (or its `blob:` URLs) and only when user
  initiated; today `shell_darwin.m` accepts a download before checking where it came from.
- In the desktop app the hosted SPA uses `location.origin` as its API base, ignores any saved
  custom-API override, and refuses a credentialed request to any other origin before sending
  it. It also hides the custom-API picker, the install prompt and Web Push (neither web view
  delivers it; the Inbox and Telegram still work). App lock stays available. (My call on Web
  Push and App lock.)
- Logging out with an OIDC provider opens its end-session page in the default browser and
  navigates the window to `/login` (today `LogoutPage.tsx` navigates the window away, which the
  pinning would leave blank).
- Offline: on relaunch the hosted SPA's service worker shows its cached shell before the network
  answers, and the existing offline writes keep working for that server. If the page cannot load
  at all, the bundled page shows "Can't reach <host>", Retry and Switch Location….

### Sessions and storage

- Each location has its own persistent web storage, so no page can read another location's
  tokens, IndexedDB or service worker: on Windows a WebView2 profile per location (the local app
  keeps today's store); on macOS a named `WKWebsiteDataStore` per location (macOS 14+, hence the
  Cloud requirement above). Deleting a location deletes its whole store, never records by
  domain (WebKit groups those by registrable domain, so a sibling host could take Cloud's data).
- **Log out** is the web app's own: it clears that location's session and cached data, revokes
  the session when online and warns before dropping unsent edits.

### Provider sign-in through the browser

1. The user clicks a provider button in the cloud window. The SPA (seeing the desktop marker)
   asks the shell, over the bridge, for a sign-in attempt; the shell binds `127.0.0.1:0` and
   returns the port and a random 128-bit attempt nonce, recorded against that window and its
   pinned origin.
2. The SPA calls `start-login` (or authenticated `start-link`) with `client=desktop`, the port
   and the nonce; the server validates the port as an integer in range and stores port and
   nonce in the OAuth state row (both engines). The SPA keeps its `flow` secret in
   `sessionStorage` and asks the shell to open the returned provider URL in the system browser
   (even for a same-origin OIDC page).
3. The provider returns to the server's registered HTTPS callback as today. From the validated,
   consumed state the server builds the literal URL `http://127.0.0.1:<port>/econumo-signin` and
   answers with a 303 whose fragment carries the one-time code, the nonce and the server's
   canonical origin (`iss`, from `ECONUMO_URL`). Session tokens, provider tokens and `flow`
   never go to loopback.
4. The listener's page clears the fragment from history and POSTs it locally. The listener
   requires the exact `Host` on GET and POST and the exact loopback `Origin` on POST, then
   releases the code only if the nonce matches a pending attempt AND `iss` equals that attempt's
   pinned origin. This stops a malicious self-hosted page from starting a genuine Econumo Cloud
   sign-in and receiving the victim's Cloud code. It hands the code to the window that started
   the attempt, closes, and brings the window to the front. The tab says "You can close this tab
   and return to Econumo."
5. The SPA calls `exchange-handoff` (or `complete-link`) with the code and its `flow` within the
   existing 60 seconds. If an attempt was cancelled and the port reused, `flow` still prevents
   anyone else from redeeming the code.

Failures go the same way: for a `client=desktop` attempt, the server's error redirect
(`denied`, `account_exists_password`, `email_unverified`, `email_required`, `account_inactive`,
`identity_taken`, `provider_already_linked`, `provider_error`, `registration_disabled`) also
goes to the loopback path, with the error code, nonce and `iss` instead of a handoff, and the
window shows the message the login page or Settings shows today. `invalid_state` cannot be
routed (the state row holding the port is gone): it lands on the website as today, and the
window's attempt times out. (My call.)

While waiting the window shows "Finish signing in in your browser" with Cancel. The listener
closes on success, timeout, cancel or a switch. Auto-link by verified email into passwordless
accounts and the refusal for password accounts behave as today.

### Shell bridge

- One message channel from page to shell, accepted only from the main frame of the pinned
  origin (the origin the engine reports, not one the page claims). Malformed messages are
  discarded: the Windows binding's string-only decoder must not reach the shell's fatal handler.
- Remote operations: begin/cancel a sign-in attempt, open an `https:` URL in the browser (only
  while an attempt is pending). The bundled chooser has its own operations (choose location,
  test server); remote pages cannot call them.
- The per-launch desktop key is given only to the local app on loopback, as today.

### Desktop marker and the store rules

- The shell appends `EconumoDesktop/<version> (<channel>)` to the web view's user agent. The
  hosted SPA derives the channel from it and applies step 1's store safeguards: no update
  notice in `mas`/`msstore`, and the usage-data line on sign-up in store builds.
- **`mas` is Econumo Cloud only.** The app cannot vouch for what a self-hosted server renders
  (any server can claim any protocol), so `mas` offers no custom server. (Changed from the
  earlier "self-hosters everywhere"; direct and `msstore` keep it.)
- In `mas`, the Cloud SPA hides, before first paint (cached starts included): Settings billing,
  plans, the billing portal and checkout links, purchase wording in the subscription and trial
  banners, sale and partner offers, and any "upgrade" prompt. A read-only account sees "This
  account is read-only." and keeps **Delete my data**. The marker controls presentation only;
  access rules are unchanged.
- **Sign in with Apple revocation** (Apple's account-deletion rule): deleting a Cloud account
  must revoke the user's Apple authorization. Today `internal/infra/oidc/client.go` discards
  Apple's refresh token. A server change (separate PR, before the `mas` submission) keeps a
  revocable credential and revokes it on deletion.
- `msstore`: Partner Center must declare the third-party checkout used on the website; step 1's
  open question about an individual account (policy 10.14) still applies.

### Emails

Verification and reset emails already carry six-digit codes: the app's forms keep working with
the code from the email. The email's Open Econumo button opens the website; if verification
finishes there, the app offers "I've verified my email" to retry sign-in. A password reset in
the browser simply means the new password works in the app.

### CLI and MCP relay

- CLI commands always act on the local SQLite database, whatever the window shows.
- In cloud mode the local server is stopped; the relay answers "Econumo is not running on this
  computer. Choose On this computer to connect AI apps to local data." Cloud users connect AI
  apps to their server's own MCP endpoint (`docs/mcp-setup.md`).

### Server and hosted SPA changes (keep small)

- `GET /.well-known/econumo-desktop`: `{"protocol": <int>, "origin": "<ECONUMO_URL origin>"}`.
- `start-login` / `start-link` accept `client=desktop` with port and nonce (stored in the OAuth
  state, a migration on both engines); success and failure redirects for such attempts go only
  to `http://127.0.0.1:<port>/econumo-signin`.
- The SPA: desktop marker, the bridge calls for provider sign-in, the forced same-origin API
  base, hiding the custom-API picker, install prompt and Web Push, the OIDC logout change, the
  store safeguards and the `mas` billing gate.
- Analytics: the chooser itself sends nothing (no session, so the repo's identified-only rule
  forbids it). The SPA that opens fires the events once a session exists: the hosted SPA fires
  `appDesktopCloud` (with the channel) on the first signed-in start in the desktop app and
  `appDesktopBrowserSignIn` after a successful browser sign-in; the local app fires
  `appDesktopLocal` once. (My call.)
- Separately (own PR): Sign in with Apple revocation on account deletion.

## Constraints

- Server mode stays byte-identical for browser users: nothing changes without the desktop marker
  or `client=desktop`; `econumo-config.js` is untouched.
- Channel decisions stay in the shell and server; the remote page learns the channel only from
  the user-agent marker, for presentation.
- macOS: Cloud needs 14+; local stays 13+.
- Regression plan, offline coverage, metrics coverage and i18n parity rules apply (CLAUDE.md).

## Left to the builder

- How the chooser bundle is built and embedded (a second Vite entry is the expected route).
- The exact bridge mechanics per engine (`WKScriptMessageHandler`, WebView2
  `WebMessageReceived`) and the storage-profile APIs (whether go-webview2 exposes WebView2
  profiles or needs a small addition).
- Menu wiring on each platform.

## Risks and spikes

- WebView2 profile support through go-webview2; named data stores and service workers on
  macOS 14 WKWebView.
- Signed `mas` and installed MSIX beside the direct build: simultaneous sign-ins, Apple's form
  POST callback, Settings linking, cancel, and bringing the window forward on return.
- Cold and cached offline launches on a custom host on both engines.
- App Review: 3.1.3(f) does not name budgeting. Submit with an expired-account walkthrough and
  review notes. Fallbacks: step 3 (in-app purchase), or step 1's local-only `mas` build.

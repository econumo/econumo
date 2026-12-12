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
  - Under Cloud, **Use my own server…** reveals an address field (see Self-hosted servers).
- An existing installation that already has a local database opens straight into local mode;
  the chooser is never shown to today's users unless they pick Switch Location.
- Otherwise the app remembers the last location that opened successfully and starts in it.
- The window title shows the active host in cloud mode (for example "Econumo — app.econumo.com").

### Switching

- Menu: **Econumo → Switch Location…** (Mac), **File → Switch Location…** (Windows). It opens the
  bundled chooser with the current location marked and a Cancel.
- Switching keeps every location's session and any queued offline edits; a failed switch keeps
  the previous location.
- Entering local mode starts the server (with the startup backup); leaving it stops the server
  and withdraws `listening`.

### Self-hosted servers

- A bare host gets `https://`; an explicit port is accepted; a trailing slash or a pasted
  `/login` is accepted; credentials, query, fragment and other paths are rejected.
- HTTPS requires a trusted certificate. Plain `http://` is accepted only for loopback and
  private-network addresses (RFC 1918, link-local, `.local`, single-label names), with a
  "Not encrypted" note under the field. (My call, against Codex's "HTTPS only": many self-hosters
  run Econumo on a home server over plain HTTP. On macOS this needs `NSAllowsLocalNetworking` in
  App Transport Security, not arbitrary loads.)
- Before showing the server, the shell fetches `/econumo-config.js` with a short timeout, parses
  its JSON assignment as data and reads a new `DESKTOP_PROTOCOL` number. Messages:
  "Can't reach this server. Check your network or VPN.", "This address doesn't appear to run
  Econumo.", "Ask your administrator to update Econumo for desktop access." The field stays
  editable with Retry. A redirect to another origin must be confirmed by selecting the
  destination.
- One custom server is remembered beside Econumo Cloud. Replacing it asks first ("This removes
  the saved sign-in and any changes not yet sent to <host>.") and deletes the old server's
  storage profile. (My call.)
- The protocol check runs when a server is chosen and again in the background on every launch,
  after the cached page has loaded, so offline starts are never blocked. A server that answers
  with a lower `DESKTOP_PROTOCOL` than the app needs gets the bundled "Ask your administrator to
  update Econumo for desktop access." page; an unreachable one keeps the cached page. Econumo
  Cloud goes through the same check. (My call.)

### Cloud window

- Loads the server's SPA top-level. The pinned origin is exact scheme + host + effective port.
  Same-origin `blob:` exports stay in the window; other web links go to the default browser;
  other schemes are cancelled. Only the bundled chooser can change the pinned origin.
- The hosted SPA, when it sees the desktop marker (below), hides its custom-API picker and its
  install prompt (they would point credentials at another host or offer a second app), and
  hides Web Push (neither web view delivers it); notifications keep working through the Inbox
  and Telegram. App lock stays available in cloud mode, as in a browser. (My call.)
- Offline: on relaunch the hosted SPA's service worker shows its cached shell before the network
  answers, and the existing offline writes keep working for that server. If the page cannot load
  at all, the bundled page shows "Can't reach <host>", Retry and Switch Location….

### Sessions and storage

- Each location has its own web storage: the local app keeps its current store; each cloud
  origin gets a persistent WebView2 profile, or on macOS 14+ a named `WKWebsiteDataStore`. On
  macOS 13 the app clears shared cookies when it changes location (Econumo's bearer lives in the
  origin's localStorage, so it survives; a cookie-based proxy in front of a self-hosted server
  may ask to sign in again).
- **Log out** is the web app's own: it clears that location's session and cached data, revokes
  the session when online and warns before dropping unsent edits.

### Provider sign-in through the browser

1. The user clicks a provider button in the cloud window. The SPA (seeing the desktop marker)
   asks the shell, over the origin-checked bridge, for a sign-in attempt; the shell binds
   `127.0.0.1:0` and returns the port and a random attempt id.
2. The SPA calls `start-login` (or authenticated `start-link`) with `client=desktop`, the port
   and the attempt id, keeps its `flow` secret in `sessionStorage`, and asks the shell to open the
   returned provider URL in the system browser (even for a same-origin OIDC page).
3. The provider returns to the server's registered HTTPS callback as today. From the validated,
   consumed state the server builds a fixed loopback URL and answers with a 303 carrying the
   one-time code in the fragment. Session tokens, provider tokens and `flow` never go to
   loopback.
4. A tiny page served by the listener moves the code from the fragment into a local POST; the
   listener checks Host, origin and the pending attempt, hands the code to the cloud window that
   started it, closes, and brings the window to the front. The browser tab says "You can close
   this tab and return to Econumo."
5. The SPA calls `exchange-handoff` (or `complete-link`) with the code and its `flow` within the
   existing 60 seconds.

Failures go the same way: for a `client=desktop` attempt, the server's error redirect
(`denied`, `account_exists_password`, `email_unverified`, `email_required`, `account_inactive`,
`identity_taken`, `provider_already_linked`, `provider_error`) also goes to the loopback path,
with the code instead of a handoff, and the window shows the same message the login page or
Settings shows today. `invalid_state` cannot be routed (the state row holding the port is gone):
it lands on the website as today, and the window's attempt times out. (My call.)

While waiting the window shows "Finish signing in in your browser" with Cancel. The listener
closes on success, timeout, cancel or a switch. Auto-link by verified email into passwordless
accounts and the refusal for password accounts behave as today.

### Shell bridge

- One message channel from page to shell, accepted only from the main frame of the pinned
  origin. Operations: begin/cancel a sign-in attempt, open a URL in the browser. The bundled
  chooser has its own operations (choose location, test server); remote pages cannot call them.
- The per-launch desktop key is given only to the local app on loopback, as today.

### Desktop marker and the `mas` billing rule

- The shell appends `EconumoDesktop/<version> (<channel>)` to the web view's user agent.
- In `mas`, the hosted SPA hides, before first paint (cached starts included): Settings billing,
  plans, the billing portal and checkout links, the subscription and trial banners' purchase
  wording, sale and partner offers, and any "upgrade" prompt. A read-only account sees a neutral
  explanation ("This account is read-only.") and keeps **Delete my data**. The marker controls
  presentation only; the server's access rules are unchanged.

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

- `econumo-config.js` gains `DESKTOP_PROTOCOL` (an integer).
- `start-login` / `start-link` accept `client=desktop` with a port and attempt id; the callback
  redirects only to the fixed loopback path on `127.0.0.1` with that port. No other redirect
  target is accepted.
- The SPA: desktop marker detection, the bridge calls for provider sign-in, hiding the custom-API
  picker and install prompt in the desktop app, and the `mas` billing gate.
- Analytics: the chooser itself sends nothing (no session, so the repo's identified-only rule
  forbids it). The SPA that opens fires the events once a session exists: the hosted SPA fires
  `appDesktopCloud` (with the channel) on the first signed-in start in the desktop app and
  `appDesktopBrowserSignIn` after a successful browser sign-in; the local app fires
  `appDesktopLocal` once. (My call.)

## Constraints

- Server mode stays byte-identical for browser users: nothing changes without the desktop marker
  or `client=desktop`.
- Channel decisions stay in the shell and server; the remote page learns the channel only from
  the user-agent marker, for presentation.
- Regression plan, offline coverage, metrics coverage and i18n parity rules apply (CLAUDE.md).

## Left to the builder

- How the chooser bundle is built and embedded (a second Vite entry is the expected route).
- The exact bridge mechanics per engine (`WKScriptMessageHandler`, WebView2
  `WebMessageReceived`), the listener's fixed path, and the storage-profile APIs per OS version.
- Menu wiring on each platform.

## Risks and spikes

- Signed `mas` and installed MSIX beside the direct build: simultaneous sign-ins, Apple's form
  POST callback, Settings linking, cancel, and bringing the window forward on return.
- Cold and cached offline launches on a custom host on both engines; storage isolation across
  sibling hosts and ports.
- App Review: 3.1.3(f) does not name budgeting; a self-hosted server can show a checkout the app
  cannot hide. Submit with an expired-account walkthrough and review notes; fallback as above.

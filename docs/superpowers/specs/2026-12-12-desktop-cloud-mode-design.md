# Desktop app: local or cloud (step 2)

Status: draft, 2026-12-12. Step 2 of the store project
(`2026-12-07-desktop-store-packaging-design.md`, implemented in PR #570); this work stacks on
that branch. The choices marked "decided with Codex" were delegated by the owner ("decide with
Codex based on the best UX").

## Intent

One desktop app per store, and the same app downloaded directly, serves two kinds of user: the
one who keeps a budget on this computer (today's app) and the one who uses Econumo Cloud and
wants it in a desktop window instead of a browser tab. The user picks on
first launch and can switch later. Nothing about the local app changes for people who choose it.

## Goals

- A first-run choice: **On this computer** or **Econumo Cloud**. Nothing else.
- Cloud mode shows the hosted web app as it is, top-level in the app window (not an iframe),
  pinned to the Econumo Cloud origin. Other links open in the default browser.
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
- Self-hosted servers (owner decision, 2026-12-12: the desktop app is either local or Econumo
  Cloud). Self-hosters keep the browser and the installable web app.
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
cloud choice.

## Approaches

### Where the chooser lives (decided with Codex: bundled page)

- **A bundled page shown without the server (chosen).** The shell shows a small page built from
  the web project (its components, styling and the 11 locale catalogues), packaged into the
  binary and served by the shell itself, not by the Econumo server. The local server starts only
  in local mode. A cloud user's window opens without waiting for the SQLite backup and server
  boot, and the page doubles as the recovery screen ("Can't reach Econumo Cloud", Retry, Switch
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
  - **On this computer**: "Keep your budgets on this computer only." Starts today's local app
    (profiles / create user), unchanged.
  - **Econumo Cloud**: "Keep your budgets in an online account. Sign in from any device." Opens
    `https://app.econumo.com`.
- Start-up: if a saved location preference exists, open it. Only when none exists does an
  existing local database mean "local" (today's users upgrade straight into the local app);
  otherwise show the chooser.
- The window title shows the active host in cloud mode (for example "Econumo — app.econumo.com").

### Switching

- Menu: **Econumo → Switch Location…** (Mac), **File → Switch Location…** (Windows). It opens the
  bundled chooser with the current location marked and a Cancel.
- The choice is saved when made. If the chosen location cannot open, the bundled recovery page
  offers Retry and Switch Location… (Simplified after the plan review: a staged switch needed
  load tracking that cannot tell a booted app from a cached error page.) Each location keeps its
  own session and queued offline edits.
- Entering local mode starts the server (with the startup backup); leaving it stops the server,
  waits for it to exit, and withdraws `listening`, so a later start never races the old one.

### Cloud origin

- The Cloud origin is fixed per build (`https://app.econumo.com`); a test build can be stamped
  with another at link time, never from the environment.
- No protocol check (dropped after the plan review): Econumo Cloud runs `main`, which ships the
  hosted-SPA side of this feature before any desktop build with it is distributed. If a desktop
  contract ever has to break, the server can read the user-agent marker's version and serve an
  update notice then.

### Cloud window

- Loads the Cloud SPA top-level. The pinned origin is exact scheme + host + effective port.
  Same-origin `blob:` exports stay in the window; other web links go to the default browser;
  other schemes are cancelled. Only the bundled chooser can switch between local and Cloud.
- Downloads are accepted only from the pinned origin (or its `blob:` URLs), failing closed;
  today `shell_darwin.m` accepts a download before checking where it came from. (The earlier
  "user initiated" condition is dropped: the CSV export clicks its blob link from script, and the
  pinned origin is our own site.)
- In the desktop app the hosted SPA uses `location.origin` as its API base, ignores any saved
  custom-API override, and refuses a credentialed request to any other origin before sending
  it, checked on the resolved URL of every request. It also hides the custom-API picker, the
  install prompt and the Web Push row (neither web view delivers it; the Inbox and Telegram
  still work). App lock stays available. (My call on Web
  Push and App lock.)
- Logging out with an OIDC provider asks the shell to open its end-session page in the default
  browser and navigates the window to `/login` (today `LogoutPage.tsx` navigates the window away, which the
  pinning would leave blank).
- Offline: on relaunch the hosted SPA's service worker shows its cached shell before the network
  answers, and the existing offline writes keep working for that server. If the page cannot load
  at all, the bundled page shows "Can't reach Econumo Cloud", Retry and Switch Location….

### Sessions and storage

- Local and Cloud are different origins (the loopback address and `app.econumo.com`), so the web
  view's default storage already keeps their tokens, IndexedDB and service workers apart; no
  per-location profile or data store is needed, and the macOS 13 floor stays for both modes.
- A switch never deletes either side's data: each location keeps its session and queued offline
  edits for the next time it is chosen.
- **Log out** is the web app's own: it clears that location's session and cached data, revokes
  the session when online, exactly as in the browser today.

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
   redirects (with the status the callback uses today) to it, with a fragment carries the one-time code, the nonce and the server's
   canonical origin (`iss`, from `ECONUMO_URL`). Session tokens, provider tokens and `flow`
   never go to loopback.
4. The listener's page clears the fragment from history and submits it to the listener in a
   same-origin form POST (its CSP allows only that script and `form-action 'self'`). The listener
   requires the exact `Host` on GET and POST and the exact loopback `Origin` on POST, then
   releases the code only if the nonce matches a pending attempt AND `iss` equals that attempt's
   pinned origin. Anything else on the computer that posts to the listener gets nothing. It hands
   the code, tagged with the attempt nonce, to the window only while that window still shows
   Cloud; the page ignores a result whose nonce is not its pending attempt. The listener closes
   and the window comes to the front. The tab says "You can close this tab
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
closes on success, timeout, cancel or a switch; a timeout tells the page, which closes the
dialog. One attempt at a time: a new one cancels the previous. Auto-link by verified email into passwordless
accounts and the refusal for password accounts behave as today.

### Shell bridge

- One message channel from page to shell, accepted only from the main frame of the pinned
  origin (the origin the engine reports, not one the page claims). Malformed messages are
  discarded: the Windows binding's string-only decoder must not reach the library's fatal exit
  (a script injected before any page script lets only strings through).
- Remote operations: begin/cancel a sign-in attempt, open an `https:` URL in the browser (no
  more than a link click already does). The bundled chooser has its own operations (choose
  location, retry, cancel), accepted only from the chooser's own document; remote pages cannot
  call them.
- The per-launch desktop key is given only to the local app on loopback, as today.

### Desktop marker and the store rules

- The shell appends `EconumoDesktop/<version> (<channel>)` to the web view's user agent. The
  hosted SPA derives the channel from it and applies step 1's store safeguards: no update
  notice in `mas`/`msstore`, and the usage-data line on sign-up in store builds.
- In `mas`, the Cloud SPA hides, before first paint (cached starts included): Settings billing,
  plans, the billing portal and checkout links, purchase wording in the subscription and trial
  banners, sale and partner offers (including "Pay for {name}"), and any "upgrade" prompt. A
  read-only account sees today's read-only line, which names no purchase, and keeps **Delete my
  data** (Settings → Profile). The marker controls presentation only;
  access rules are unchanged.
- **Sign in with Apple revocation** (Apple's account-deletion rule): deleting a Cloud account
  must revoke the user's Apple authorization. Today `internal/infra/oidc/client.go` discards
  Apple's refresh token. A server change (separate PR, before the `mas` submission) keeps a
  revocable credential and revokes it on deletion.
- `msstore`: Partner Center must declare the third-party checkout used on the website; step 1's
  open question about an individual account (policy 10.14) still applies.

### Emails

Verification and reset emails already carry six-digit codes: the app's forms keep working with
the code from the email. If the user finishes in the browser instead, signing in again in the
app works (a verified email or a new password is server state). No extra button.

### CLI and MCP relay

- CLI commands always act on the local SQLite database, whatever the window shows.
- In cloud mode the local server is stopped; the relay answers "Econumo is not running on this
  computer. Choose On this computer to connect AI apps to local data." Cloud users connect AI
  apps to Econumo Cloud's MCP endpoint (`docs/mcp-setup.md`).

### Server and hosted SPA changes (keep small)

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
- macOS 13+ for both modes, as today.
- Regression plan, offline coverage, metrics coverage and i18n parity rules apply (CLAUDE.md).

## Left to the builder

- How the chooser bundle is built and embedded (a second Vite entry is the expected route).
- The exact bridge mechanics per engine (`WKScriptMessageHandler`, WebView2
  `WebMessageReceived`).
- Menu wiring on each platform.

## Risks and spikes

- Service workers for `app.econumo.com` in WKWebView (macOS 13+) and WebView2: the cached
  shell must start Cloud offline.
- Signed `mas` and installed MSIX beside the direct build: simultaneous sign-ins, Apple's form
  POST callback, Settings linking, cancel, and bringing the window forward on return.
- Cold and cached offline Cloud launches on both engines.
- App Review: 3.1.3(f) does not name budgeting. Submit with an expired-account walkthrough and
  review notes. Fallbacks: step 3 (in-app purchase), or step 1's local-only `mas` build.

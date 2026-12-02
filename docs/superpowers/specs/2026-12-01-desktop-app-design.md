# Econumo desktop app (macOS first)

Status: draft, 2026-12-01.

## Intent

Econumo today runs as a server: Docker, a Linux binary, or the hosted cloud. A desktop app
lets someone run Econumo on their own computer with no server, no Docker and no hosted
account: download, open, create an account, budget. It is free for now; a paid lifetime
option may come later (out of scope here, but nothing below should make it hard).

A desktop install may be used by one person or shared by a household on one computer, so
accounts, login and sharing between accounts (connections) stay exactly as on a server.

## Goals

- A self-contained macOS app (`Econumo.app` in a signed, notarized `.dmg`) built from a new
  `cmd/desktop`, reusing the whole server and SPA unchanged in behaviour except where desktop
  mode says otherwise.
- An app mode on the server: `server` (default, today's behaviour, byte-identical) or
  `desktop`.
- In desktop mode: SQLite only; AI, Apple Wallet and offline mode off; self-service sign-up
  with no email confirmation; MCP reachable by local AI apps through a personal token, shown
  by a new desktop "Connect an AI app" component in Getting started and Settings.

## Non-goals (this round)

- Windows. The design keeps it possible (pure-Go server, no macOS-only server code), but no
  Windows build, installer or signing now. It follows after the Mac app is tested.
- Release assets. Desktop builds are NOT attached to GitHub releases and not published to
  R2. They come from a manually dispatched workflow, as workflow-run artifacts, for testing.
- Exchange rates entered in the app (a user-supplied Open Exchange Rates key). Postponed.
  Desktop mode reads `OPEN_EXCHANGE_RATES_TOKEN` like a server would (normally unset, so no
  rate polling); the app works with the rates already in its database.
- Auto-update, a menu-bar/tray icon, auto-starting the app from the MCP relay, a one-click
  Claude Desktop extension (`.mcpb`), LAN access for family phones, the paid lifetime option.

## Anti-goals

- Any change to server-mode behaviour, wire contract, goldens or migrations order. Every
  desktop branch is gated on the mode; server mode must stay byte-identical (apiparity and
  mcpparity goldens unchanged).
- A second copy of the server or SPA for desktop. One `server.BuildAPI`, one SPA bundle;
  desktop differences are config flags, not forks.
- Desktop-only code paths in the request pipeline that tests on Linux CI can't reach. The
  mode is testable through `econumo serve` with `ECONUMO_MODE=desktop` in a normal browser.
- Exposing the API beyond the computer.

## Approaches considered

How the desktop binary shows the app:

- **A. Native window, server in-process, no port.** The webview's custom-scheme handler
  calls `server.BuildAPI` directly. No listener at all and a stable origin, but every request
  goes through each OS webview's custom-scheme handler (different on WebKit and WebView2),
  needs CGO, and bugs there are desktop-only and hard to debug.
- **B. Native window over a fixed loopback port. CHOSEN.** The server listens on
  `127.0.0.1:<saved port>` exactly as in production; the window just shows that URL. Same
  `http.Server`, same browser semantics the SPA and its tests already cover. Picked because it
  is the easiest for us to maintain. Login staying means the bearer token already guards the
  API; loopback-only plus a Host check covers other machines and DNS rebinding.
- **C. Tray icon plus the system browser.** Least code, but data lives in whichever browser
  is opened, clearing browser data wipes the session, and it does not feel like an app.
  Rejected.

## Decisions

### 1. App mode

- `config.Config` gains `Mode` (`server` | `desktop`), read from `ECONUMO_MODE`, default
  `server`; any other value fails boot (strict config parsing, like every field).
  Documented in `docs/full.env.example`.
- `cmd/desktop` builds its `config.Config` in Go (no `.env`), always with `Mode = desktop`.
- Desktop mode forces or refuses (applied in one place after loading, so `econumo serve` with
  `ECONUMO_MODE=desktop` behaves exactly like the app):
  - **SQLite only.** A non-SQLite `DATABASE_URL` fails boot with a clear message.
  - **AI off.** `ECONUMO_AI_DSN` is ignored (treated as unset, one INFO line if it was set).
    The existing "AI off" behaviour then hides every AI feature and switch.
  - **Apple Wallet off.** New config field (e.g. `AppleWalletDisabled`, inverted like
    `SimpleFINDisabled` so a zero Config keeps it on). In desktop mode it is forced on: the
    `applewallet` parser is not registered and its routes answer as for an unknown/disabled
    provider. Served to the SPA as `IMPORT_APPLE_WALLET`, which hides the Wallet guide,
    Getting started's Wallet link and Wallet Inbox items. Server mode is unchanged (still
    always on; the new env var is not needed and not added).
  - **Registration on, no email confirmation.** `AllowRegistration = true`,
    `EmailVerification = false`, `TrialDays = 0`, no billing URL, no affiliates, mailer =
    console (nothing is ever emailed; no mail is sent anywhere).
  - **Password recovery hidden.** "Forgot password" is not shown (served flag), since no
    email can carry a code. Recovery is the CLI: the same binary run from Terminal,
    `Econumo user:change-password …` (documented).
  - **Change email hidden** (served flag), for the same reason: `change_email.go` mails a
    code to the new address and nobody sees the console mailer. Recovery is the CLI,
    `Econumo user:change-email …`. (My call: consistent with password recovery, no server
    change.)
  - **Provider sign-in off** (Google/Apple/OIDC slots ignored); **MCP OAuth server off**
    (it already needs an https `ECONUMO_URL`; desktop never sets one).
  - **Listen address** `127.0.0.1:<port>` only, plus a Host check: requests whose Host is not
    `127.0.0.1:<port>` or `localhost:<port>` are refused (403 or 421, builder's choice). Server
    mode keeps `:PORT`.
- Served config (`econumo-config.js`) gains `APP_MODE` (`"server"` | `"desktop"`) plus the
  values the desktop UI needs: the local MCP URL and the path of the app binary for the Claude
  Desktop snippet. `MCP_URL` itself keeps its current meaning (the OAuth-connectable URL), so
  it stays empty in desktop mode and the OAuth "Connected apps" page never shows there.

### 1b. Currencies on a new desktop database

Migrations seed only USD, the onboarding currency picker lists only stored currencies, and
desktop has no rates source (rate changes are postponed). So in desktop mode, on boot, every
ISO 4217 currency missing from the database is added WITHOUT rates, through the same path as
`currency:add` (names and symbols from the ICU tables in `internal/currency/names.go`);
idempotent, never touches existing rows. Single-currency users pick theirs and need no rates;
cross-currency conversion waits for the postponed rates work (custom currencies with a typed
rate still work as today). `CurrencyBase` stays `USD`. (My call, the user has not confirmed
it yet; alternatives were asking for one currency at first run, or leaving USD only.)

### 2. Offline mode off in desktop

- The service worker is never registered (`web/src/lib/serviceWorker.ts`) and the install
  banner never shows.
- `onlineManager` is pinned to online for the session, so losing Wi-Fi never disables writes
  (`useOnline` reads `onlineManager`; today it follows `navigator.onLine`).
- With the app always online, writes never queue; `pendingWrites` stays wired but idle. Leave
  the transaction IndexedDB cache as is (it is a cache of server rows and still speeds reads).
- Offline coverage tests stay meaningful for server mode; desktop needs no exemptions since
  controls still read `useOnline`.

### 3. MCP for local AI apps

- `/mcp` is already served on the same mux and already admits full-scope tokens (sessions,
  PATs); the desktop listener therefore serves `http://127.0.0.1:<port>/mcp` with no server
  change.
- Clients that accept a local URL plus a header (Claude Code, Cursor, ...) connect directly
  with `Authorization: Bearer eco_pat_...`.
- Claude Desktop starts local programs (stdio). The desktop binary gets an `mcp` subcommand:
  a stateless relay that reads newline-delimited JSON-RPC from stdin, POSTs each message to
  the running app's `/mcp` with `ECONUMO_TOKEN` as the bearer, and writes the response to
  stdout. The server runs the SDK in stateless JSON-response mode, so one request = one
  response; notifications get no output. The port is read from the data folder.
- If the app is not running, the relay answers every request with a JSON-RPC error whose
  message tells the user to open Econumo. It never opens the database itself (one process
  owns the SQLite file).
- To be confirmed in the spike: that Claude Desktop's Settings -> Connectors cannot reach
  `127.0.0.1` (believed to be brokered from Anthropic's servers), which is why the relay
  exists.

### 4. Desktop "Connect an AI app" component (SPA)

- One new component, shown only when `APP_MODE === "desktop"`, in the two places the MCP URL
  appears today:
  - Getting started's Connect step (`web/src/features/onboarding/ConnectStep.tsx`); in
    desktop mode the `mcp` step is always present (`useOnboardingSteps.ts` currently requires
    `mcpUrl() !== ''`).
  - Settings: the entry `ProfilePage.tsx` shows only when `mcpUrl()` is set opens this
    component in desktop mode instead of `ConnectedAppsPage`.
- It creates a full-scope personal token through the existing `create-personal-token`
  (name e.g. "AI app", no expiry), shows it once, and shows two ready-to-copy configs:
  - Claude Desktop (`claude_desktop_config.json` entry): `command` = the served binary path,
    `args` = `["mcp"]`, `env.ECONUMO_TOKEN` = the token.
  - URL plus header for Claude Code / Cursor: the served local MCP URL and the bearer header.
- Links to the existing personal tokens list to revoke. Each household member connects their
  own AI app to their own data, since the token is theirs.
- Fires a new `METRICS` event at the token-created success point; strings go into every
  locale catalogue.

### 5. `cmd/desktop` (the macOS app)

- Reuses the server boot: the body of `run()` in `cmd/econumo/main.go` (config -> backend ->
  migrations -> `server.Build` -> listeners -> graceful shutdown) moves into a package both
  commands call, so there is one boot path. `cmd/econumo` behaviour stays identical.
- **Data folder:** `~/Library/Application Support/Econumo` (via `os.UserConfigDir`). Holds
  the SQLite database (passed as a plain path, not `sqlite:///`, so the same code works with a
  Windows drive letter later), the saved port, logs and backups.
- **Port:** chosen on first run (a free loopback port) and saved; reused on every launch so
  the webview origin, the login token in `localStorage` and IndexedDB survive restarts. If the
  saved port is taken, pick a new one and save it; the user signs in again and the cache
  re-downloads, no data is lost.
- **Single instance:** an OS file lock in the data folder; a second launch brings the running
  window forward and exits.
- **Backups:** on each start, before migrations, `VACUUM INTO` a dated copy in
  `backups/`, keeping the last 7.
- **Logs:** to a file in the data folder (rotated), same slog setup and rules (no PII).
- **Window:** Wails, used only to show the local URL (no Go<->JS bindings needed). Closing
  the window keeps the app running in the Dock (normal Mac behaviour), so MCP keeps working;
  Quit stops the server gracefully.
- **Subcommands:** the binary also dispatches `mcp` (the relay) and the existing
  `resource:action` CLI commands against the same data folder (for `user:change-password`).
  The CLI must refuse to run migrations-affecting work while the app holds the lock, or run
  only commands safe alongside it; builder decides the exact rule.
- **Version and updates:** desktop builds are stamped like edge builds: `VERSION` = the
  highest published release (`.github/scripts/latest-release.sh`), `VERSION_REF` = the
  commit, so What's new and new-account seeding behave as on that release. The update check
  (`internal/system/updates.go`) is OFF in desktop mode (`CheckUpdates = false`) while there
  is no desktop download to point at; it comes back with release assets. (My call.)
- **Native webview glue:** allowed. `cmd/desktop` handles what WKWebView does not do by
  itself: file downloads (CSV export, `web/src/lib/download.ts`) saved through a native
  save panel or to Downloads, `target=_blank` / external links opened in the system browser,
  and file inputs (CSV import). Verified in spike step 1. (My call.)
- **Analytics:** unchanged (per-user opt-out stays); events carry the app mode so desktop
  adoption is visible. (My call; easy to flip to off-by-default.)

### 6. Building the Mac app (local, Makefile first)

The app is built locally on the maintainer's MacBook through Makefile targets; a CI workflow
comes later. This is the first piece of work in the plan. Pattern borrowed from the
moosebrowser repo's `make build-macos` (build the release `.app`, then
`ditto -c -k --sequesterRsrc --keepParent` it into `dist/`).

- Wails needs CGO on macOS, so `cmd/desktop` is built only on a Mac (Xcode command line
  tools). The server and every other target stay CGO-off and Linux-built. `cmd/desktop` must
  not leak CGO into `go build ./...` / `go vet ./...` on Linux CI (build tags or a separate
  module; builder's choice, `make go-test` must stay green on Linux).
- Targets (names are the builder's; these are the steps):
  - `desktop-run`: build the SPA bundle and run the desktop app in dev (unsigned).
  - `desktop-mac`: build `web/dist`, then a universal (arm64 + x86_64) `Econumo.app` into
    `dist/desktop/`, stamped with `VERSION` / `VERSION_REF` like edge (see Version above),
    ad-hoc signed so it runs on the build machine.
  - `desktop-mac-dist`: sign with the Developer ID Application certificate
    (`DESKTOP_SIGN_IDENTITY`), hardened runtime, notarize with `xcrun notarytool` using a
    keychain profile (`DESKTOP_NOTARY_PROFILE`, created once with
    `xcrun notarytool store-credentials`), staple, and package (`.dmg`, or a `ditto` zip as in
    moose). Needed only to hand the app to other Macs; a locally built app runs without it.
  - Each target fails early with a clear message when not on macOS or when a required
    variable is missing. Documented in `docs/` (a short desktop build page) and `make help`.
- **No App Sandbox** (unlike moose's `Release.entitlements`). Developer ID distribution does
  not require it, and the sandbox would move the data folder into
  `~/Library/Containers/<bundle id>/…`, where the unsandboxed `Econumo mcp` relay (started by
  Claude Desktop) and the CLI run from Terminal could not find the port file or the
  database. Hardened runtime (required for notarization) is on; entitlements only as needed.
- Not attached to releases, not on R2, not part of Publish Edge or Publish Release.

## Testing

- Desktop mode is covered on Linux CI through `econumo serve` / `server.BuildAPI` with
  `Mode = desktop`: forced settings, SQLite-only refusal, Apple Wallet routes off, Host check,
  served config flags.
- Server mode unchanged: apiparity and mcpparity goldens must not change.
- SPA: vitest for the desktop component, the SW not registering, the pinned online state,
  hidden Wallet/forgot-password UI in desktop mode.
- MCP relay: a Go test against an in-process server (request, notification, app-not-running
  error).
- Manual on a Mac: install the notarized `.dmg`, first run, create two accounts and share an
  account between them, restart (still signed in), Wi-Fi off (still saving), Claude Desktop
  through the relay, Claude Code through URL + header, second launch focuses the window,
  backups appear.
- `docs/regression-test-plan.md` gains a desktop section.

## Spike first (throwaway, before the plan's real work)

1. Wails window showing `http://127.0.0.1:<port>` served by the real server on macOS; check
   that `localStorage`, IndexedDB, Web Locks and `crypto.subtle` work and persist across
   restarts, and that CSV export downloads, external links and CSV file pick work.
2. The universal build, signing and notarization through the Makefile on the MacBook.
3. Claude Desktop launching the relay and calling a tool; confirm Connectors can't reach
   loopback.

## Left to the builder

- Package name and API for the shared boot path.
- How `cmd/desktop` is kept out of the Linux CGO-off build (tags vs nested module).
- The exact status code for the Host check and the CLI-while-app-running rule.
- Wails version (v2 vs v3), as long as it only shows a URL.
- Icon/app bundle metadata, log rotation details.

## Later

Windows build, installer and signing; a CI workflow for desktop builds and release assets;
exchange-rate key entered in the app; auto-update; tray/menu-bar icon; relay auto-starting
the app; `.mcpb` extension; LAN access; paid lifetime option (moosebrowser's offline Ed25519
license keys, `make license-keys`, are a ready pattern to reuse).

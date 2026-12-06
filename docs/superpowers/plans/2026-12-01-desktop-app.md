# Econumo Desktop App (macOS first) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A self-contained `Econumo.app` for macOS, built locally with `make`, that runs the
existing server in a new `desktop` mode on `127.0.0.1` and shows it in a native window.

**Architecture:** `config.Config` gains `Mode`; `ApplyDesktopMode` forces the desktop profile
in one place. The `serve` boot path moves out of `cmd/econumo/main.go` into `internal/serve` so
`cmd/econumo` and the new `cmd/desktop` share it. `cmd/desktop` picks a data folder and a saved
loopback port, then shows the URL in a ~250-line Objective-C Cocoa/WebKit shell compiled by cgo
on darwin only (a pure-Go stub elsewhere, so Linux CI stays CGO-off). The SPA reads
`APP_MODE` from `econumo-config.js` to turn off the service worker, pin online state, hide
Wallet/recovery/change-email, and show a desktop "Connect an AI app" component. `Econumo mcp`
is a stdio relay to the running app's `/mcp`.

**Tech Stack:** Go (stdlib, cgo + Objective-C on darwin, Cocoa + WebKit frameworks), React 19 +
vitest, Make, Xcode command line tools (`codesign`, `xcrun notarytool`, `lipo`, `hdiutil`).

**Spec:** `docs/superpowers/specs/2026-12-01-desktop-app-design.md`

## Global Constraints

- Server mode stays byte-identical: apiparity and mcpparity goldens must not change; the route
  set in server mode is unchanged.
- No new third-party Go or npm dependencies.
- The server and every Linux target stay `CGO_ENABLED=0`; `go build ./...`, `go vet ./...` and
  `make go-test` stay green on Linux. Only `cmd/desktop` on darwin uses cgo.
- Desktop mode: SQLite only; AI off; Apple Wallet off; offline mode off; registration on, email
  verification off, trial 0, no billing/affiliates, console mailer, no provider sign-in, no MCP
  OAuth server, no admin listener, update check off; listens on `127.0.0.1` only.
- Currencies: unchanged (USD seed only). No rates work.
- Data folder: `filepath.Join(os.UserConfigDir(), "Econumo")`; no App Sandbox; hardened
  runtime on for distribution builds.
- Desktop builds are not attached to releases, not on R2, not in any workflow.
- Every new SPA string goes into all 11 `locales/*.json`; every new user action fires a
  `METRICS` event; new write controls read `useOnline`.
- Comments only for the why (repo rule). Branch: `feature/desktop-app`.

## Review Focus

- The saved port is taken by another program at launch: the app picks a new free port, saves
  it and opens (user signs in again). Pinned in Task 3.
- The app binary is started a second time from Terminal while the app runs: the second process
  exits with a clear message before opening the database or running migrations. Pinned in
  Task 3.
- Claude Desktop calls the relay while the app is closed, or with a revoked token: every
  request gets a JSON-RPC error with a readable message, never a hang or an empty reply.
  Pinned in Task 7.
- `ECONUMO_MODE` set to a typo, or `desktop` with a PostgreSQL URL: boot fails with a message
  naming the variable. Pinned in Task 1.
- A web page reaching the local port through another hostname (DNS rebinding): refused;
  `127.0.0.1:<port>` and `localhost:<port>` work. Pinned in Task 2.

---

### Task 1: App mode in config

**Files:**
- Create: `internal/config/desktop.go`
- Modify: `internal/config/config.go` (struct fields; `Load()` reads `ECONUMO_MODE`)
- Test: `internal/config/desktop_test.go`
- Modify: `docs/full.env.example` (document `ECONUMO_MODE`)

**Interfaces:**
- Produces:
  - `const ModeServer = "server"`, `const ModeDesktop = "desktop"`
  - `Config.Mode string`, `Config.AppleWalletDisabled bool` (no env var; set only by desktop
    mode), `Config.DesktopExecutable string` (no env var; set by `cmd/desktop`)
  - `func (c Config) Desktop() bool`
  - `func ApplyDesktopMode(c *Config) error`

- [ ] **Step 1: Write the failing tests** in `internal/config/desktop_test.go`:

```go
func TestLoad_ModeDefaultsToServer(t *testing.T)        // DATABASE_URL=sqlite:///tmp/x.sqlite, no ECONUMO_MODE -> c.Mode == ModeServer, !c.Desktop()
func TestLoad_ModeRejectsUnknownValue(t *testing.T)     // ECONUMO_MODE=desk -> err contains "ECONUMO_MODE"
func TestLoad_DesktopRefusesPostgres(t *testing.T)      // ECONUMO_MODE=desktop, DATABASE_URL=postgres://u:p@h/db -> err contains "desktop" and "sqlite"
func TestApplyDesktopMode_ForcesProfile(t *testing.T)
```

`TestApplyDesktopMode_ForcesProfile` starts from a Config with everything "on" (AIEnabled,
AIDecisionsEnabled, AIModel "m", MailProvider "resend", AppURL "https://x.test",
OAuthGoogleClientID "g", OIDCIssuerURL "https://i.test", BillingURL "https://b.test",
Affiliates non-empty, AdminPort "9090", AdminToken 32 chars, TrialDays 14,
EmailVerification true, AllowRegistration false, PasswordLoginDisabled true,
CheckUpdates true, DatabaseDriver "sqlite") and asserts after `ApplyDesktopMode(&c)`:
`Mode == ModeDesktop`, `!AIEnabled && !AIDecisionsEnabled && AIModel == "" && AIDecisionModel == ""`,
`MailProvider == "console"`, `AppURL == ""`, `!c.OAuthEnabled()`, `BillingURL == ""`,
`len(Affiliates) == 0`, `AdminPort == "" && AdminToken == ""`, `TrialDays == 0`,
`!EmailVerification`, `AllowRegistration`, `!PasswordLoginDisabled`, `!CheckUpdates`,
`AppleWalletDisabled`. A second case with `DatabaseDriver "postgresql"` returns an error.

- [ ] **Step 2: Run to verify they fail**

Run: `CGO_ENABLED=0 go test ./internal/config/ -run 'Mode|Desktop' -count=1`
Expected: FAIL (undefined `ModeServer`, `ApplyDesktopMode`).

- [ ] **Step 3: Implement** the fields and `ApplyDesktopMode` in `internal/config/desktop.go`;
in `Load()`, read `ECONUMO_MODE` (default `server`, anything else an error naming the
variable) and call `ApplyDesktopMode` at the end when it is `desktop`. `ApplyDesktopMode`
clears every OAuth/OIDC slot field (so `OAuthEnabled()` is false), zeroes the AI fields
(one `slog.Info("ai dsn ignored in desktop mode")` when `AIDSN` was set), and errors with
`"ECONUMO_MODE=desktop needs a sqlite DATABASE_URL"` for any other driver. Document
`ECONUMO_MODE` (`server` | `desktop`, default `server`, what desktop forces) in
`docs/full.env.example` only.

- [ ] **Step 4: Run to verify they pass**

Run: `CGO_ENABLED=0 go test ./internal/config/ -count=1`
Expected: PASS (whole package).

- [ ] **Step 5: Commit**

```bash
git add internal/config docs/full.env.example
git commit -m "feat(config): Add the desktop app mode"
```

---

### Task 2: Shared boot path, loopback listener and Host guard

**Files:**
- Create: `internal/serve/serve.go`, `internal/serve/serve_test.go`
- Create: `internal/web/middleware/loopback_host.go`, `internal/web/middleware/loopback_host_test.go`
- Modify: `cmd/econumo/main.go` (`run()` becomes a thin caller; `addr`, `adminAddr`,
  `toMigrateMigrations`, `probeProviders` move to `internal/serve`)
- Modify: `internal/logging/logging.go` (add `SetupTo`)

**Interfaces:**
- Consumes: `config.Config.Desktop()` (Task 1).
- Produces:
  - `func serve.Run(ctx context.Context, cfg config.Config, opts serve.Options) error` —
    everything `run()` did after `config.Load()`/`logging.Setup` (warnings, OAuth providers,
    backend, busy timeout, open, migrate, `server.Build`, pollers, listeners, graceful
    shutdown when `ctx` is done). Returns when `ctx` is cancelled or a listener fails.
  - `type serve.Options struct { OnListening func(addr string) }` — called once the public
    listener is bound (from the goroutine that bound it).
  - Listen address: desktop mode `"127.0.0.1:" + port`; server mode unchanged (`:PORT`).
    Desktop mode wraps the public handler in `middleware.LoopbackHost(port)` and never opens
    the admin listener.
  - `func middleware.LoopbackHost(port string) func(http.Handler) http.Handler` — passes
    requests whose `Host` is exactly `127.0.0.1:<port>` or `localhost:<port>`; anything else
    gets `421 Misdirected Request` with an empty body.
  - `func logging.SetupTo(w io.Writer, baseline string, args []string) []string`; `Setup`
    calls it with `os.Stderr`.

- [ ] **Step 1: Write the failing tests**

```go
// loopback_host_test.go
func TestLoopbackHost(t *testing.T) // table: "127.0.0.1:47000" -> 200, "localhost:47000" -> 200,
                                    // "127.0.0.1:47001" -> 421, "evil.test:47000" -> 421, "" -> 421

// serve_test.go (sqlite file in t.TempDir(), Port picked via net.Listen("127.0.0.1:0") then closed)
func TestRun_DesktopBindsLoopbackAndGuardsHost(t *testing.T)
    // Mode desktop: OnListening addr starts with "127.0.0.1:"; GET /health with Host = addr -> 200;
    // same request with req.Host = "evil.test:<port>" -> 421; cancel ctx -> Run returns nil within 15s
func TestRun_ServerModeKeepsAllInterfaces(t *testing.T)
    // Mode server: OnListening addr == ":" + port
```

- [ ] **Step 2: Run to verify they fail**

Run: `CGO_ENABLED=0 go test ./internal/serve/ ./internal/web/middleware/ -run 'Run_|LoopbackHost' -count=1`
Expected: FAIL (packages/functions undefined).

- [ ] **Step 3: Implement** `internal/serve` by moving the body of `run()` verbatim (keep its
comments), replacing `signal.NotifyContext` with the caller's `ctx`. `cmd/econumo/main.go`
`run()` keeps `config.Load()`, `logging.Setup`, the `configuration loaded` line and the
signal context, then calls `serve.Run(sigCtx, cfg, serve.Options{})`. Add `LoopbackHost` and
`SetupTo`.

- [ ] **Step 4: Run the tests and the smoke suite**

Run: `CGO_ENABLED=0 go test ./internal/serve/ ./internal/web/middleware/ ./internal/logging/ -count=1 && CGO_ENABLED=0 go build ./... && CGO_ENABLED=0 go vet ./...`
Expected: PASS, no build/vet output.

- [ ] **Step 5: Commit**

```bash
git add internal/serve internal/web/middleware/loopback_host*.go internal/logging cmd/econumo/main.go
git commit -m "refactor(serve): Move the serve boot path into internal/serve, loopback listener for desktop mode"
```

---

### Task 3: `cmd/desktop` core (data folder, port, single instance, backups, dispatch)

Pure Go, runs and is tested on Linux. The window is a stub here; Task 4 adds the macOS shell.

**Files:**
- Create: `cmd/desktop/main.go` — dispatch and app start
- Create: `cmd/desktop/datadir.go` — data folder, port file, backups, log file
- Create: `cmd/desktop/lock_unix.go` (`//go:build unix`), `cmd/desktop/lock_other.go` (`//go:build !unix`)
- Create: `cmd/desktop/shell_other.go` (`//go:build !darwin`) — stub window
- Test: `cmd/desktop/datadir_test.go`, `cmd/desktop/lock_unix_test.go`

**Interfaces:**
- Consumes: `serve.Run`, `serve.Options` (Task 2); `config.ApplyDesktopMode`,
  `Config.DesktopExecutable` (Task 1); `cli.Run`, `cli.ConfigureLogging`; `logging.SetupTo`.
- Produces (used by Tasks 4 and 7):
  - `func dataDir() (string, error)` — `filepath.Join(os.UserConfigDir(), "Econumo")`, created 0700.
  - `func choosePort(dir string) (port string, changed bool, err error)` — reads `dir/port`;
    if absent or not bindable on `127.0.0.1`, picks a free one (`net.Listen("tcp", "127.0.0.1:0")`),
    writes it (0600) and reports `changed`.
  - `func readPort(dir string) (string, error)` — for the relay; never picks.
  - `func acquireLock(dir string) (release func(), err error)` — exclusive non-blocking
    `syscall.Flock` on `dir/econumo.lock`; `errAlreadyRunning` when held.
  - `func backupDatabase(ctx context.Context, dbPath, dir string, now time.Time, keep int) error`
    — when `dbPath` exists: `VACUUM INTO dir/backups/econumo-<20060102-150405>.sqlite` through
    the sqlite backend's own opener (`backend.Get("sqlite")`), then delete all but the newest
    `keep` (7) `econumo-*.sqlite` files. A missing database (first run) is a no-op.
  - `func openLog(dir string) (io.WriteCloser, error)` — `dir/logs/econumo.log`, append; when
    the existing file is over 10 MB, rename it to `econumo.log.1` first (one generation).
  - `func runWindow(url string, onQuit func()) error` — per-OS; blocks on the main thread until
    the user quits; `onQuit` runs before the process exits. The stub prints the URL and blocks
    until SIGINT/SIGTERM.
  - `func desktopConfig(dir, port string) config.Config` — `DatabaseURL` = plain path
    `filepath.Join(dir, "econumo.sqlite")` (not `sqlite:///`), `DatabaseDriver "sqlite"`,
    `Port`, `CurrencyBase "USD"`, `LogLevel "info"`, `DesktopExecutable` = `os.Executable()`,
    other defaults as `config.Load` would give with no env, then `ApplyDesktopMode`.
- `main()` dispatch: no args (or macOS's `-psn_*` arg) → app; `mcp` → relay (Task 7; until
  then prints "not implemented" and exits 2); `version`; `help`; any `resource:action` →
  sets `DATABASE_URL` (plain path) and `ECONUMO_MODE=desktop` in the environment, then
  `cli.Run` (allowed while the app runs: SQLite busy timeout covers short writes). App start
  order: `runtime.LockOSThread` in `init`; dataDir → acquireLock (on `errAlreadyRunning` print
  "Econumo is already running" and exit 1, before anything opens the database) → openLog +
  `logging.SetupTo` → choosePort (INFO line when `changed`) → backupDatabase → `serve.Run` in
  a goroutine with `OnListening` sending on a channel → `runWindow("http://127.0.0.1:"+port+"/", cancel-and-wait)`.
  The quit callback cancels the serve context and waits up to 10 s for `serve.Run` to return.

- [ ] **Step 1: Write the failing tests**

```go
func TestChoosePort_PersistsAndReuses(t *testing.T)     // first call changed=true, file written; second call same port, changed=false
func TestChoosePort_ReplacesTakenPort(t *testing.T)     // write a port, hold a listener on it -> new port, changed=true, file updated
func TestReadPort_MissingIsError(t *testing.T)
func TestBackupDatabase_KeepsNewestSeven(t *testing.T)  // source db created through backend.Get("sqlite").Open on a t.TempDir() path; 9 runs with increasing now -> 7 files, oldest two gone
func TestBackupDatabase_FirstRunNoop(t *testing.T)      // no db file -> nil, no backups dir entries
func TestOpenLog_RotatesOver10MB(t *testing.T)
func TestAcquireLock_SecondHolderFails(t *testing.T)    // lock_unix_test.go: second acquire -> errAlreadyRunning; after release, acquire succeeds
func TestDesktopConfig_PlainSQLitePathAndDesktopMode(t *testing.T) // DatabaseURL has no "sqlite://" prefix, Desktop() true
```

- [ ] **Step 2: Run to verify they fail**

Run: `CGO_ENABLED=0 go test ./cmd/desktop/ -count=1`
Expected: FAIL (undefined functions).

- [ ] **Step 3: Implement** the files listed above with the interfaces given.

- [ ] **Step 4: Run tests and the Linux build**

Run: `CGO_ENABLED=0 go test ./cmd/desktop/ -count=1 && CGO_ENABLED=0 go build ./... && CGO_ENABLED=0 go vet ./...`
Expected: PASS; `cmd/desktop` builds with the stub on Linux.

- [ ] **Step 5: Manual check on Linux** — `CGO_ENABLED=0 go run ./cmd/desktop` prints the local
URL; opening it in a browser shows the SPA's Create account screen; a second
`go run ./cmd/desktop` prints "Econumo is already running"; Ctrl+C stops cleanly; a second
start leaves one file in `backups/`. Use `HOME=$(mktemp -d)` so it does not touch real data.

- [ ] **Step 6: Commit**

```bash
git add cmd/desktop
git commit -m "feat(desktop): Add the desktop binary core: data folder, saved port, lock, backups"
```

---

### Task 4: macOS shell, `Econumo.app` and Makefile targets

Only buildable on a Mac. This task doubles as the spike: its manual checks are the spike's
questions. If downloads or file picking cannot work in WKWebView, stop and report.

**Files:**
- Create: `cmd/desktop/shell_darwin.go` (`//go:build darwin`, cgo: `#cgo CFLAGS: -x objective-c -fobjc-arc`, `#cgo LDFLAGS: -framework Cocoa -framework WebKit`)
- Create: `cmd/desktop/shell_darwin.m` — the Objective-C shell
- Create: `deploy/desktop/macos/Info.plist` (template with `__VERSION__`), `deploy/desktop/macos/Econumo.entitlements`, `deploy/desktop/macos/Econumo.icns` (from the existing app icon)
- Modify: `Makefile` (targets + `help` section "Desktop (macOS)")
- Create: `docs/desktop.md` (build, sign, notarize, data folder, CLI recovery)
- Modify: `CLAUDE.md` (one short "Desktop app" paragraph pointing at the spec and `docs/desktop.md`)

**Interfaces:**
- Consumes: `runWindow` contract (Task 3).
- Produces: `runWindow` for darwin, calling `void econumo_run_window(const char *url)` and
  receiving the exported Go callback `goDesktopWillTerminate()`.

Shell behaviour (`shell_darwin.m`), each a small delegate method:
- `NSApplication` with an app menu (About, Hide, Quit ⌘Q), Edit menu (Undo, Redo, Cut, Copy,
  Paste, Select All with standard selectors so Cocoa routes ⌘Z/⌘X/⌘C/⌘V/⌘A to the page),
  Window menu (Minimize, Zoom, Close ⌘W).
- One `NSWindow` (1280×800, min 900×600, frame autosaved as `EconumoMain`) holding a
  `WKWebView` on `[WKWebsiteDataStore defaultDataStore]`, loading `url`.
- `WKNavigationDelegate`: a navigation whose host is not `127.0.0.1`/`localhost` on the app's
  port opens in the default browser (`NSWorkspace openURL:`) and is cancelled;
  `navigationAction.shouldPerformDownload` or a non-displayable response becomes a download.
- `WKDownloadDelegate`: save to `~/Downloads/<suggested name>`, adding ` (n)` before the
  extension when taken; on finish, reveal it in Finder.
- `WKUIDelegate`: `runOpenPanelWithParameters:` shows `NSOpenPanel` (multiple selection per
  the parameters); `createWebViewWithConfiguration:` (target=_blank / window.open) opens the URL
  in the default browser and returns nil.
- `applicationShouldHandleReopen:` re-shows the window on a Dock click;
  `applicationShouldTerminateAfterLastWindowClosed:` returns NO (closing keeps the app in the
  Dock); `applicationWillTerminate:` calls `goDesktopWillTerminate()`.

Makefile (all fail fast with a clear message unless `uname -s` is `Darwin`):
- `DESKTOP_VERSION ?= $(shell GITHUB_REPOSITORY=econumo/econumo .github/scripts/latest-release.sh 2>/dev/null || echo dev)`;
  `DESKTOP_LDFLAGS` = `RELEASE_LDFLAGS` with `DESKTOP_VERSION`.
- `desktop-run`: `web` build, then `CGO_ENABLED=1 go run -ldflags "$(DESKTOP_LDFLAGS)" ./cmd/desktop`.
- `desktop-mac`: `web` build (as `release-binaries` does, with `ECONUMO_VERSION`/`ECONUMO_COMMIT`),
  build `cmd/desktop` for `darwin/arm64` and `darwin/amd64` with `CGO_ENABLED=1` and
  `MACOSX_DEPLOYMENT_TARGET=11.3`, `lipo -create` into one binary, assemble
  `dist/desktop/Econumo.app` (`Contents/MacOS/Econumo`, `Contents/Info.plist` with the version
  filled in, `Contents/Resources/Econumo.icns`), `codesign --force --sign -` (ad-hoc).
- `desktop-mac-dist`: requires `DESKTOP_SIGN_IDENTITY` and `DESKTOP_NOTARY_PROFILE`; depends on
  `desktop-mac`; `codesign --force --options runtime --timestamp --entitlements deploy/desktop/macos/Econumo.entitlements --sign "$(DESKTOP_SIGN_IDENTITY)"`;
  `hdiutil create` `dist/desktop/Econumo-$(DESKTOP_VERSION).dmg` (app + `/Applications`
  symlink); `xcrun notarytool submit --keychain-profile "$(DESKTOP_NOTARY_PROFILE)" --wait`;
  `xcrun stapler staple` the dmg.
- `Info.plist`: `CFBundleIdentifier com.econumo.desktop`, `CFBundleName Econumo`,
  `CFBundleExecutable Econumo`, `CFBundleShortVersionString`/`CFBundleVersion` = version
  without `v`, `LSMinimumSystemVersion 11.3`, `NSHighResolutionCapable true`,
  `LSApplicationCategoryType public.app-category.finance`. Entitlements: none beyond what the
  hardened runtime needs for a WKWebView app (start empty; add only if notarization or
  launch fails, and record why in `docs/desktop.md`).

- [ ] **Step 1: Write the shell, plist, entitlements, Makefile targets, `docs/desktop.md`**

- [ ] **Step 2: Linux stays green**

Run: `CGO_ENABLED=0 go build ./... && CGO_ENABLED=0 go vet ./... && make help | grep -q desktop-mac`
Expected: no errors; `make desktop-mac` on Linux prints the "macOS only" message and exits non-zero.

- [ ] **Step 3: On the MacBook (the spike)** — `make desktop-mac && open dist/desktop/Econumo.app`, then check each:
  1. Create an account, add a transaction, quit with ⌘Q, reopen: still signed in, data there.
  2. ⌘C/⌘V in a text field work; ⌘W closes the window, Dock click brings it back.
  3. CSV export lands in `~/Downloads` and is revealed in Finder.
  4. CSV import's file picker opens and imports.
  5. What's new / SimpleFIN bridge links open in the default browser.
  6. `lsof -iTCP -sTCP:LISTEN | grep Econumo` shows `127.0.0.1` only.
  7. Running `dist/desktop/Econumo.app/Contents/MacOS/Econumo` from Terminal while the app runs prints "already running".
  8. `make desktop-mac-dist DESKTOP_SIGN_IDENTITY="Developer ID Application: …" DESKTOP_NOTARY_PROFILE=econumo`
     produces a stapled dmg; `spctl -a -vv dist/desktop/Econumo.app` says "Notarized Developer ID".

- [ ] **Step 4: Commit**

```bash
git add cmd/desktop/shell_darwin.* deploy/desktop Makefile docs/desktop.md CLAUDE.md
git commit -m "feat(desktop): Add the macOS shell, app bundle and make targets"
```

---

### Task 5: Apple Wallet off and desktop keys in the served config

**Files:**
- Modify: `internal/server/server.go` (`DisableProvider(model.ImportProviderAppleWallet)` and
  `Providers.AppleWallet` when `cfg.AppleWalletDisabled`; pass desktop values to `router.Deps`)
- Modify: `internal/imports/api/routes.go` (`Providers.AppleWallet bool`; mount
  `ingest-apple-wallet-event` only when true)
- Modify: `internal/web/router/router.go` (served keys)
- Modify: `web/public/econumo-config.js` (dev fallback gets the new keys with server defaults)
- Test: `internal/web/router/router_test.go`, `internal/server/desktop_mode_test.go`

**Interfaces:**
- Consumes: `Config.Desktop()`, `Config.AppleWalletDisabled`, `Config.DesktopExecutable`, `Config.Port` (Task 1).
- Produces served keys (always present): `APP_MODE` (`"server"`|`"desktop"`),
  `IMPORT_APPLE_WALLET` (bool), `DESKTOP_MCP_URL` (`"http://127.0.0.1:<port>/mcp"` in desktop
  mode, else `""`), `DESKTOP_EXECUTABLE` (path in desktop mode, else `""`).

- [ ] **Step 1: Write the failing tests**

```go
func TestServedConfig_ServerModeDefaults(t *testing.T)  // body contains "APP_MODE":"server", "IMPORT_APPLE_WALLET":true, "DESKTOP_MCP_URL":"", "DESKTOP_EXECUTABLE":""
func TestServedConfig_DesktopMode(t *testing.T)         // Mode desktop, Port "47000", DesktopExecutable "/Applications/Econumo.app/Contents/MacOS/Econumo":
                                                        // "APP_MODE":"desktop", "IMPORT_APPLE_WALLET":false, "DESKTOP_MCP_URL":"http://127.0.0.1:47000/mcp",
                                                        // "AI_ENABLED":false, "ALLOW_REGISTRATION":true, "MCP_URL":""
func TestDesktopMode_AppleWalletIngestNotRouted(t *testing.T) // server.BuildAPI with ApplyDesktopMode'd cfg: POST ingest-apple-wallet-event -> 404;
                                                              // same request in server mode is not 404
```

- [ ] **Step 2: Run to verify they fail**

Run: `CGO_ENABLED=0 go test ./internal/web/router/ ./internal/server/ -run 'ServedConfig|DesktopMode' -count=1`
Expected: FAIL.

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run tests and goldens**

Run: `CGO_ENABLED=0 go test ./internal/web/router/ ./internal/server/ ./internal/test/apiparity/ ./internal/test/mcpparity/ -count=1`
Expected: PASS with no golden changes.

- [ ] **Step 5: Commit**

```bash
git add internal/server internal/imports/api/routes.go internal/web/router web/public/econumo-config.js
git commit -m "feat(desktop): Turn off Apple Wallet and serve the app mode to the SPA"
```

---

### Task 6: SPA desktop mode (no service worker, always online, hidden UI)

**Files:**
- Modify: `web/src/lib/config.ts` (type keys + helpers)
- Modify: `web/src/lib/serviceWorker.ts` (`supported()` false in desktop)
- Modify: `web/src/lib/appQueryClient.ts` (pin online)
- Modify: `web/src/features/install/InstallBanner.tsx` (renders nothing in desktop)
- Modify: `web/src/features/auth/LoginPage.tsx`, `web/src/features/settings/ProfilePage.tsx`
  (hide password recovery and the Change email row in desktop)
- Modify: `web/src/features/onboarding/useOnboardingSteps.ts`, `web/src/features/settings/SettingsPage.tsx`
  (Apple Wallet hidden when `!isAppleWalletImportEnabled()`)
- Modify: `web/src/lib/metrics.ts` (analytics context `app_mode`)
- Modify: `docs/regression-test-plan.md` (desktop section: these behaviours)
- Test: `web/src/lib/config.test.ts`, `web/src/lib/serviceWorker.test.ts`,
  `web/src/lib/appQueryClient.test.ts`, existing LoginPage/ProfilePage/useOnboardingSteps tests

**Interfaces:**
- Consumes: served keys (Task 5).
- Produces: `isDesktop(): boolean` (`APP_MODE === 'desktop'`),
  `isAppleWalletImportEnabled(): boolean` (`IMPORT_APPLE_WALLET !== false`),
  `desktopMcpUrl(): string`, `desktopExecutable(): string`; `EconumoConfig` gains
  `APP_MODE?: 'server' | 'desktop'`, `IMPORT_APPLE_WALLET?: boolean`,
  `DESKTOP_MCP_URL?: string`, `DESKTOP_EXECUTABLE?: string`.

- [ ] **Step 1: Write the failing tests**

```ts
it('isDesktop reads APP_MODE')                                    // undefined/'server' -> false, 'desktop' -> true
it('isAppleWalletImportEnabled defaults on')                      // undefined -> true, false -> false
it('does not register the service worker in desktop mode')        // PROD, APP_MODE desktop -> navigator.serviceWorker.register not called
it('stays online in desktop mode when the browser goes offline')  // createAppQueryClient(); dispatch window 'offline' -> onlineManager.isOnline() === true
it('hides password recovery on the login page in desktop mode')   // no recovery button
it('hides Change email and recovery in Profile in desktop mode')
it('leaves apple_wallet out of connectOptions when Wallet is off') // isMac() true, IMPORT_APPLE_WALLET false -> no 'apple_wallet'
it('tags analytics with app_mode')                                // context has app_mode 'desktop' / 'server'
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm vitest run src/lib src/features/auth src/features/settings src/features/onboarding`
Expected: FAIL on the new cases.

- [ ] **Step 3: Implement.** Pin online in desktop with `onlineManager.setOnline(true)` and
`onlineManager.setEventListener(() => () => {})` so browser `online`/`offline` events no longer
move it. Server mode keeps today's seeding unchanged.

- [ ] **Step 4: Run tests and lint**

Run: `cd web && pnpm vitest run && pnpm oxlint`
Expected: PASS, no lint errors.

- [ ] **Step 5: Commit**

```bash
git add web/src web/public docs/regression-test-plan.md
git commit -m "feat(desktop): SPA desktop mode: no service worker, always online, hidden Wallet and email flows"
```

---

### Task 7: `Econumo mcp` stdio relay

**Files:**
- Create: `cmd/desktop/mcprelay.go`
- Modify: `cmd/desktop/main.go` (the `mcp` subcommand)
- Test: `cmd/desktop/mcprelay_test.go`

**Interfaces:**
- Consumes: `dataDir`, `readPort` (Task 3).
- Produces: `func relay(ctx context.Context, in io.Reader, out io.Writer, endpoint, token string, client *http.Client) error`.
  - Reads newline-delimited JSON-RPC messages from `in` until EOF.
  - POSTs each to `endpoint` with `Content-Type: application/json`,
    `Accept: application/json, text/event-stream`, `Authorization: Bearer <token>`, and
    `MCP-Protocol-Version: <v>` once an `initialize` result has given `protocolVersion`.
  - 200 with a JSON body: writes the body as one line to `out`. 202 (notification): writes nothing.
  - A message with an `id` that cannot be delivered gets a JSON-RPC error line with that `id`
    and code `-32000`: connection refused → `"Econumo is not running. Open the Econumo app and try again."`;
    401 → `"Econumo rejected the token. Create a new one in Econumo: Settings, Profile, Connect an AI app."`;
    any other status → `"Econumo answered HTTP <code>."`. Messages without an `id` are dropped silently on failure.
  - `main`'s `mcp` case: token from `ECONUMO_TOKEN` (missing → message on stderr, exit 2),
    port from `readPort(dataDir())` (missing → every request answered with the not-running
    error), `endpoint = "http://127.0.0.1:<port>/mcp"`, `client` timeout 60 s. Logs go to
    stderr only; stdout carries protocol lines only.

- [ ] **Step 1: Write the failing tests** (in-process `httptest.Server` wrapping
`server.BuildAPI` with `authstub` and a `fixture` user; the bearer token is the user id)

```go
func TestRelay_InitializeAndListTools(t *testing.T)    // initialize then tools/list -> two lines; second has result.tools non-empty
func TestRelay_NotificationWritesNothing(t *testing.T) // notifications/initialized -> no output line
func TestRelay_AppNotRunning(t *testing.T)             // endpoint on a closed port -> {"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"Econumo is not running. Open the Econumo app and try again."}}
func TestRelay_RejectedToken(t *testing.T)             // wrong token -> error line with the token message, same id
```

- [ ] **Step 2: Run to verify they fail**

Run: `CGO_ENABLED=0 go test ./cmd/desktop/ -run Relay -count=1`
Expected: FAIL (undefined `relay`).

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run tests**

Run: `CGO_ENABLED=0 go test ./cmd/desktop/ -count=1`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add cmd/desktop/mcprelay*.go cmd/desktop/main.go
git commit -m "feat(desktop): Add the Econumo mcp stdio relay for Claude Desktop"
```

---

### Task 8: Desktop "Connect an AI app" component

**Files:**
- Create: `web/src/features/desktop/DesktopAiConnect.tsx`, `web/src/features/desktop/DesktopAiConnect.test.tsx`
- Modify: `web/src/features/authserver/ConnectedAppsPage.tsx` (desktop → render `DesktopAiConnect`)
- Modify: `web/src/features/settings/ProfilePage.tsx` (`connectedAppsAvailable = mcpUrl() !== '' || isDesktop()`)
- Modify: `web/src/features/onboarding/useOnboardingSteps.ts` (`mcp` present when `mcpUrl() !== '' || isDesktop()`),
  `web/src/features/onboarding/ConnectStep.tsx` (desktop: the `mcp` card renders `<DesktopAiConnect compact />`)
- Modify: `web/src/lib/metrics.ts` (`DESKTOP_AI_TOKEN_CREATE: 'appDesktopAiTokenCreate'`)
- Modify: all 11 `locales/*.json` (namespace `desktop.ai_connect`)
- Modify: `docs/regression-test-plan.md` (desktop AI connect items)

**Interfaces:**
- Consumes: `createPersonalToken(name, expiresAt, scope)` (`web/src/api/user.ts`),
  `desktopMcpUrl()`, `desktopExecutable()`, `isDesktop()` (Task 6), `copyText`, `useOnline`.
- Produces: `export function DesktopAiConnect({ compact }: { compact?: boolean }): JSX.Element`.

Behaviour: a "Create a token" button (disabled when `!online`) calls
`createPersonalToken('AI app', null, 'full')`, fires `METRICS.DESKTOP_AI_TOKEN_CREATE`, then
shows, each with a copy button: the token (shown once, with a line saying so); the Claude
Desktop config; the Claude Code command; and, for other apps, the URL and header. A link to
the personal tokens list (revoke). `compact` drops the explanatory paragraphs. Exact snippets:

```json
{
  "mcpServers": {
    "econumo": {
      "command": "<desktopExecutable()>",
      "args": ["mcp"],
      "env": { "ECONUMO_TOKEN": "<token>" }
    }
  }
}
```

```
claude mcp add --transport http econumo <desktopMcpUrl()> --header "Authorization: Bearer <token>"
```

- [ ] **Step 1: Write the failing tests**

```ts
it('creates a full-scope token and shows the Claude Desktop config')  // mock createPersonalToken -> {token:'eco_pat_x'}; config text contains '"command": "/Applications/Econumo.app/Contents/MacOS/Econumo"', '"args": ["mcp"]', '"ECONUMO_TOKEN": "eco_pat_x"'
it('shows the Claude Code command with the local URL')                // contains 'claude mcp add --transport http econumo http://127.0.0.1:47000/mcp --header "Authorization: Bearer eco_pat_x"'
it('fires appDesktopAiTokenCreate')
it('disables token creation offline')
it('ConnectedAppsPage renders DesktopAiConnect in desktop mode')
it('connectOptions includes mcp in desktop mode with no MCP_URL')
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm vitest run src/features/desktop src/features/authserver src/features/onboarding`
Expected: FAIL.

- [ ] **Step 3: Implement**, adding the strings to every locale (match each catalogue's
register; `en` is the reference).

- [ ] **Step 4: Run frontend suite, lint and the Go i18n guards**

Run: `cd web && pnpm vitest run && pnpm oxlint && cd .. && CGO_ENABLED=0 go test ./internal/test/i18ntest/ -count=1`
Expected: PASS (includes `metrics-coverage.test.ts` and offline coverage tests).

- [ ] **Step 5: Commit**

```bash
git add web/src locales docs/regression-test-plan.md
git commit -m "feat(desktop): Add Connect an AI app for the desktop app"
```

---

### Task 9: Whole-branch verification on the Mac

**Files:** none new (fixes only, in the files of the task they belong to).

- [ ] **Step 1: Linux smoke** — Run: `make go-test && make web-test && make web-lint`
Expected: PASS, coverage gate met.

- [ ] **Step 2: Mac end-to-end** — `make desktop-mac`, then: two accounts on one install and
a shared account between them (connection invite by email works with no email sent); Wi-Fi off
→ add and edit a transaction (saves, no "Not saved" Inbox entry); Settings → Connect an AI app
→ paste the Claude Desktop config into `~/Library/Application Support/Claude/claude_desktop_config.json`,
restart Claude Desktop, ask it to list accounts; quit Econumo and ask again (readable
"not running" error); `claude mcp add …` from the component works in Claude Code;
`Econumo user:change-password <email> <new>` from Terminal works while the app runs;
`~/Library/Application Support/Econumo/backups` holds one file per start, at most 7.

- [ ] **Step 3: Confirm** Claude Desktop Settings → Connectors cannot reach
`http://127.0.0.1:<port>/mcp` (the reason the relay exists); note the result in `docs/desktop.md`.

- [ ] **Step 4: Commit** any fixes with messages naming what they fix.

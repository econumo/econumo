# Econumo desktop app on Windows

Status: approved, 2026-12-05.

## Intent

The macOS app (spec `2026-12-01-desktop-app-design.md`, merged in #536) is tested and works.
Windows is next: the same `cmd/desktop` binary, the same desktop mode and user list, in a
native window, installed like any other Windows app. Free, like the Mac app.

## Goals

- `Econumo.exe` built from `cmd/desktop` for Windows x64 with no cgo, so it builds on Linux,
  macOS or CI with plain `GOOS=windows`.
- A per-user installer `Econumo-Setup-<version>.exe`: no admin rights, installs to
  `%LOCALAPPDATA%\Programs\Econumo`, Start menu shortcut, uninstaller in "Installed apps".
- Feature parity with the Mac app where Windows has the same concept: one instance, saved
  port, backups, error-only logs, the MCP relay (`Econumo.exe mcp`), the CLI commands, the
  update notice.
- A manual `Desktop (Windows)` workflow that builds the installer as a run artifact and
  smoke-tests it on a Windows runner (install, launch, health check, screenshot, quit).

## Non-goals

- Code signing. Builds are unsigned for now (decided 2026-12-05): SmartScreen shows "Windows
  protected your PC" on first launch, and the user clicks More info, Run anyway. The build
  runs an optional signing command from the environment, so a certificate can be added later
  without code changes.
- Windows on ARM builds (x64 runs there under emulation), a portable zip, MSIX/Store, a
  tray icon, auto-update, release assets or R2 (same rule as the Mac app: workflow artifacts
  only).
- Any change to server mode, the SPA, the wire contract or goldens. The SPA needs nothing:
  the "Connect an AI app" block already escapes a Windows path through `JSON.stringify` and
  its copy names no platform.

## Approaches

How the Windows window is drawn (Edge WebView2 is the only sensible engine: it ships with
Windows 10/11 and is what every lightweight Windows shell uses):

- **A. Pure Go over WebView2 with `github.com/wailsapp/go-webview2`. CHOSEN.** MIT, versioned
  (v1.0.23), maintained by the Wails team. It brings generated COM bindings for the
  WebView2 interfaces (including `NavigationStarting` and `NewWindowRequested`, which we need
  for external links) and a pure-Go loader that finds the installed runtime, so no
  `WebView2Loader.dll` ships and no cgo is needed. Dependencies: `go-winloader` and
  `golang.org/x/sys` (already indirect). We use its bindings only, not Wails the framework.
- **B. `github.com/jchv/go-webview2`.** The original of A, smaller, but unversioned and its
  bindings lack `NavigationStarting`/`NewWindowRequested`, so we would hand-write COM
  vtables for them.
- **C. A C/C++ shell via cgo with the WebView2 SDK.** Mirrors the Mac Objective-C shell, but
  needs MinGW and the SDK headers/loader, can't cross-compile simply, and adds a second cgo
  toolchain to maintain. Rejected.

Packaging: a per-user NSIS installer (decided): `makensis` runs on Linux (apt `nsis`) and
macOS (brew `makensis`), so the whole Windows build needs no Windows machine. A portable exe
was rejected because moving it breaks the exe path saved in Claude Desktop's MCP config.

## Design

### Window (`cmd/desktop/shell_windows.go`)

Implements the same two functions as the Mac shell, `runWindow(url, onQuit)` and
`stopWindow()`, behind `//go:build windows`. The existing stub becomes
`//go:build !darwin && !windows || darwin && !cgo`.

- A Win32 top-level window (registered class `EconumoWindow`, title "Econumo", the app icon,
  1280x800 centered, resizable) hosting a WebView2 controller sized to the client area.
- WebView2 environment with the user data folder set explicitly to `<data>\WebView2` (the
  default, beside the exe, is not writable after install and would lose the saved login).
- Navigation fails closed: only the app's own origin (`http://127.0.0.1:<port>` or
  `localhost`), a `blob:` URL of that origin (a CSV export) and `about:blank` load in the
  window. Everything else is cancelled; of that, only `http`/`https` URLs go to the default
  browser (`ShellExecute`). `NewWindowRequested` (`target=_blank`, `window.open`) is marked
  handled and its URL goes to the browser, even an app URL, as in the Mac shell.
- WebView2 supplies copy/paste, the context menu, the file picker and downloads (saved to
  the user's Downloads folder with Edge's download bubble). Dev tools are off unless the
  build sets an inspectable flag (like `ECONUMO_DESKTOP_INSPECTABLE` on Mac).
- Closing the window quits the app (decided): `WM_CLOSE` calls `onQuit` (server stops
  gracefully), then the message loop ends. `WM_ENDSESSION` (log off, shut down) does the
  same synchronously. `stopWindow()` posts a close from any goroutine (server crash path).
- Missing WebView2 runtime (rare on Windows 10, never on 11): a message box explains it and
  opens Microsoft's WebView2 download page; the app exits 1.
- DPI: the exe manifest declares PerMonitorV2, so the window is sharp on scaled displays.

### Process and platform pieces

- **Data folder**: `%LOCALAPPDATA%\Econumo` (local, not roaming: a SQLite database must not
  roam between machines). `dataDir()` picks it on Windows; macOS stays
  `~/Library/Application Support/Econumo`.
- **Single instance** (`lock_windows.go`): `LockFileEx` on `econumo.lock`, exclusive for the
  app, a non-blocking shared probe for the relay's `appRunning`, with the same 1 s retry as
  `lock_unix.go`. The no-op `lock_other.go` stays only for platforms we don't ship.
- **Second launch**: when the lock is held, wait up to 10 s, checking every 100 ms: a
  VISIBLE `EconumoWindow` window is restored and brought to the front (Windows may refuse
  the foreground) and the launch exits 0 silently; if the lock frees up meanwhile (the old
  copy hid its window and was quitting), the launch starts normally; at the deadline (the
  first copy is still starting) it exits 0 silently.
- **Port in use**: `portTaken` also recognises `WSAEADDRINUSE`, so the saved-port fallback
  works on Windows.
- **The `listening` file**: rename-over and remove can fail on Windows while the relay has
  the file open for an instant; both retry briefly instead of failing.
- **GUI subsystem**: linked with `-H windowsgui` so no console window opens, and a GUI
  program started from a terminal gets no std handles. For CLI commands, `mcp` and
  `version`/`help`, the process notes which of stdin/stdout/stderr it was given usable
  (non-NULL, a known file type); if all three are, it changes nothing (the relay's pipes from
  Claude Desktop, mixed redirection). Otherwise it attaches to the parent console and points
  each stream it lacked (and any console stream whose handle the attach replaced) at that
  console, so output shows in the terminal.
- **Signals**: Windows sends no SIGTERM; quit comes from the window messages above. A GUI
  app started from cmd gives the prompt back at once and is quit by closing its window; the
  `os.Interrupt` handler is only there for `go run`.
- **Exe resources**: icon (from `web/public/icons/android-chrome-512x512.png`, the same
  source as the Mac icon), version info and the manifest (PerMonitorV2 DPI, common controls
  v6), compiled at build time into a `.syso` with `go-winres` (a build tool run through
  `go run`, not a dependency of the binary). The `.syso` is generated, not committed.

### Installer (`deploy/desktop/windows/econumo.nsi`)

- `RequestExecutionLevel user`, install dir `$LOCALAPPDATA\Programs\Econumo`, Start menu
  shortcut, optional desktop shortcut, "Launch Econumo" on the finish page, an uninstaller
  registered under `HKCU\...\Uninstall\Econumo` with the icon, version and publisher.
- Upgrade: running a newer installer over an install replaces the exe. If Econumo is
  running (the exe can't be replaced), the installer asks the user to close it and quit any
  AI app that uses it (such as Claude Desktop, which keeps `Econumo.exe mcp` running), then
  retry.
- Uninstall removes the program and shortcuts and keeps the data folder (the user's
  budgets); the uninstall page says where the data stays.
- Version info needs a numeric `X.Y.Z.0`: `vX.Y.Z` loses its `v`; a dev build is `0.0.0.0`.

### Build

- `make desktop-windows`: builds the SPA, generates the `.syso`, builds
  `dist/desktop/windows/Econumo.exe` (`CGO_ENABLED=0 GOOS=windows GOARCH=amd64`,
  `-H windowsgui`, the desktop ldflags), then `makensis` into
  `dist/desktop/Econumo-Setup-<version>.exe`. Runs on Linux and macOS. Version stamped like
  the Mac build (the highest published release, the commit as `VERSION_REF`).
- Optional signing: if `WINDOWS_SIGN_CMD` is set, the build runs it with the file path
  appended on `Econumo.exe` and on the finished installer. Nothing is signed when it is unset.
  It is read only from the environment, like the Mac signing variables.
- `.github/workflows/desktop-windows.yml`, manual only, optional version input (same
  validation as the Mac workflow):
  1. `build` on `ubuntu-latest`: Node, pnpm, Go, `apt-get install nsis`,
     `make desktop-windows`, upload `econumo-windows-installer` (30 days).
  2. `smoke` on `windows-latest`: install the artifact silently (`/S`), then, with the app
     not running, `go test -run '^TestSmoke_' ./cmd/desktop` with `ECONUMO_SMOKE_EXE` set to
     the installed exe (`version` in a real console prints there, and into a file under
     mixed redirection; a second launch while the lock is held and no window exists exits 0
     silently). Then launch it, wait for the `listening` file, `GET /health`, save a
     screenshot artifact, launch it again (exits at once), check the CLI and the MCP relay
     over pipes, close the window, check the `listening` file is gone, uninstall.

### Testing

- Unit tests that run on Windows CI: the lock (exclusive vs probe), `portTaken` with a real
  bind conflict, the `listening` file write/remove while open, `dataDir` on Windows, the URL
  rules (app origin vs external, allowed schemes) as a pure function shared by the
  navigation handlers.
- The smoke job above proves the window renders and the server answers. Its Go smoke
  tests (`smoke_windows_test.go`) skip unless `ECONUMO_SMOKE_EXE` is set, so the unit job
  runs them as no-ops. The unit job runs under bash so a `go vet` failure fails it.
- The maintainer has no Windows PC (2026-12-05). Hands-on checks run in a Windows 11 VM on
  the homelab (`dockurr/windows` with KVM, viewer on `http://homelab:8006`, the installer
  handed over through its shared folder), driven through the viewer: install, sign in,
  create a user, a CSV export download, an external link, quit, second launch, upgrade over
  an install, uninstall. The VM is test tooling, not part of the repo.

### Docs

`docs/desktop.md` gets a Windows section (build, installer, SmartScreen note, data folder,
`WINDOWS_SIGN_CMD`); the CLAUDE.md Deployment paragraph and the Makefile comment stop saying
"Mac only"; `docs/regression-test-plan.md` 14a gains the Windows checks.

## Calls made by the builder (please check)

- WebView2 bindings from `wailsapp/go-webview2` (approach A).
- Data in `%LOCALAPPDATA%\Econumo`; WebView2 profile in `<data>\WebView2`.
- x64 only; Windows on ARM runs it emulated.
- Uninstall keeps the data folder.
- Downloads use WebView2's built-in download bubble and the Downloads folder (no custom
  save dialog).
- A second launch exits 0 silently, with a best-effort focus of the running window within
  10 s; a launch while the previous copy is quitting starts normally once it has quit.
- Signing hook is a single generic `WINDOWS_SIGN_CMD`, so any signer (Azure Trusted Signing
  via jsign, signtool with a .pfx) fits later.

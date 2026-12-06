# Econumo desktop on Windows Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `Econumo.exe` (pure Go, WebView2) plus a per-user NSIS installer, built on Linux, smoke-tested on a Windows runner and checked by hand in a homelab Windows 11 VM.

**Architecture:** `cmd/desktop` gains `shell_windows.go` (Win32 window + WebView2 via `github.com/wailsapp/go-webview2`), `lock_windows.go` (`LockFileEx`) and small Windows branches (data folder, `WSAEADDRINUSE`, file retries, console attach). Build: `make desktop-windows` (go-winres `.syso`, `-H windowsgui`, makensis). CI: `desktop-windows.yml` (ubuntu build, windows smoke).

**Tech Stack:** Go (no cgo), `wailsapp/go-webview2` v1.0.23, `golang.org/x/sys/windows`, go-winres v0.3.3 (build tool), NSIS 3.

**Spec:** `docs/superpowers/specs/2026-12-05-desktop-windows-design.md`

## Global Constraints

- No cgo on Windows; `GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./cmd/desktop` must pass on Linux.
- macOS build and behaviour unchanged; server mode byte-identical (no golden changes).
- Data folder `%LOCALAPPDATA%\Econumo`; WebView2 user data `<data>\WebView2`.
- Window class `EconumoWindow`; title `Econumo`; 1280x800 centered.
- Installer `dist/desktop/Econumo-Setup-<version>.exe`, install dir `$LOCALAPPDATA\Programs\Econumo`, `RequestExecutionLevel user`, uninstall keeps data.
- Optional signing only via `WINDOWS_SIGN_CMD` from the environment; never printed.
- Nothing attached to releases or R2.

## Review Focus

- Saved port taken by another program on launch: the app must pick a new port, not exit.
- The relay reads `listening` while the app rewrites or removes it: no failure on either side.
- Closing the window while a request is in flight: the server stops gracefully, data saved, `listening` removed.
- Second launch while running: the first window comes forward, no second server, exit 0.
- A PC without the WebView2 runtime: a clear message and the download page, not a silent exit.

---

### Task 1: Windows platform pieces

**Files:** Create `cmd/desktop/lock_windows.go`, `cmd/desktop/lock_windows_test.go`, `cmd/desktop/console_windows.go`, `cmd/desktop/console_other.go`, `cmd/desktop/datadir_windows.go`, `cmd/desktop/datadir_other.go`; modify `cmd/desktop/datadir.go`, `cmd/desktop/lock_other.go` (tag `!unix && !windows`), `cmd/desktop/shell_other.go` + test (tag `!windows && (!darwin || !cgo)`), `cmd/desktop/mcprelay_unix_test.go` (run on windows too where possible).

- [ ] `dataDirBase()` per OS: Windows `%LOCALAPPDATA%` (fallback `os.UserCacheDir`), else `os.UserConfigDir`.
- [ ] `acquireLock`/`appRunning` with `windows.LockFileEx` (exclusive / shared probe, `LOCKFILE_FAIL_IMMEDIATELY`, `ERROR_LOCK_VIOLATION` = held), same retry as unix. Tests: exclusive blocks a second acquire (`errAlreadyRunning`), probe reports running while held and false after release.
- [ ] `portTaken` also matches `windows.WSAEADDRINUSE` (in `datadir_windows.go` helper `isAddrInUse`). Test binds a port, then `net.Listen` the same and asserts `portTaken`.
- [ ] `writeFileAtomic` rename and `withdrawListening` remove retry for up to 500 ms on Windows sharing errors. Test: hold the file open, rewrite and remove succeed.
- [ ] `attachConsole()` called for CLI/version/help/mcp-less paths: `AttachConsole(ATTACH_PARENT_PROCESS)` and reopen stdout/stderr on `CONOUT$` only when the std handles are invalid.
- [ ] Windows CI job (`.github/workflows/desktop-windows.yml` `test` job on `windows-latest`): `go test ./cmd/desktop/...`.

### Task 2: WebView2 shell

**Files:** Create `cmd/desktop/shell_windows.go`, `cmd/desktop/navpolicy.go`, `cmd/desktop/navpolicy_test.go`; modify `cmd/desktop/main.go` (second-launch focus, `runtime.LockOSThread` comment), `go.mod`.

- [ ] `navAction(appOrigin, target string) (inApp bool, external string)` pure function: same origin → in app; `http`/`https`/`mailto` elsewhere → external; anything else → dropped. Table test.
- [ ] Window + WebView2 controller (env user data `<data>\WebView2`), `NavigationStarting` and `NewWindowRequested` via `navAction`, `ShellExecuteW` for external, dev tools off unless `-tags inspectable`.
- [ ] `WM_SIZE` resizes the controller; `WM_CLOSE` → `onQuit` then `DestroyWindow`; `WM_ENDSESSION` → `onQuit`; `stopWindow` posts `WM_CLOSE`; `WM_DESTROY` → `PostQuitMessage`.
- [ ] Missing runtime (`webviewloader.GetAvailableCoreWebView2BrowserVersionString` fails/empty): `MessageBoxW` + open the WebView2 download page, return error.
- [ ] `focusRunningWindow()` (Windows: `FindWindowW("EconumoWindow")`, `ShowWindow(SW_RESTORE)`, `SetForegroundWindow`; other OS no-op) called when the lock is held; Windows exits 0.

### Task 3: Resources, Makefile, installer

**Files:** Create `deploy/desktop/windows/econumo.nsi`, `deploy/desktop/windows/winres.json`, `deploy/desktop/windows/Econumo.manifest` (if go-winres needs it); modify `Makefile`, `.gitignore`.

- [ ] go-winres config: icon from `web/public/icons/android-chrome-512x512.png`, PerMonitorV2 manifest, version info; `.syso` written to `cmd/desktop/rsrc_windows_amd64.syso` at build time, gitignored.
- [ ] `make desktop-windows`: SPA bundle, syso, `go build -trimpath -ldflags "$(DESKTOP_LDFLAGS) -H windowsgui"`, optional `$$WINDOWS_SIGN_CMD`, `makensis -DVERSION=… -DVERSION4=…`, optional sign installer.
- [ ] NSIS: per-user install, Start menu + optional desktop shortcut, finish-page launch, HKCU uninstall entry, running-app check (retry/cancel), uninstall keeps data and says so.

### Task 4: Workflow build + smoke

**Files:** `.github/workflows/desktop-windows.yml`.

- [ ] `build` (ubuntu): Node 26, pnpm 11, Go, `apt-get install -y nsis`, `make desktop-windows` (version input validated like the Mac workflow), upload `econumo-windows-installer`.
- [ ] `smoke` (windows, needs build): install `/S`, start the exe, wait for `%LOCALAPPDATA%\Econumo\listening`, `GET /health`, screenshot (PowerShell `System.Drawing`) uploaded, close via `CloseMainWindow`, assert `listening` removed and process exited.

### Task 5: VM hands-on check

- [ ] Copy the installer into the VM shared folder, run through spec Testing list via the viewer, fix what breaks.

### Task 6: Docs

- [ ] `docs/desktop.md` Windows section; CLAUDE.md Deployment paragraph; Makefile comment; regression plan 14a Windows items.

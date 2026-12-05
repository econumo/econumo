# Windows desktop: review fixes Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Fix what the agent reviews (Claude, Daybreak) found on PR #554 (branch `feature/desktop-windows`), so the Windows shell fails closed, its COM calls are memory-safe, and the CLI prints in a real terminal.

**Architecture:** Changes stay in `cmd/desktop/*_windows.go`, `cmd/desktop/main.go`, the two workflows and the Makefile help. No server, SPA or wire change.

**Tech Stack:** Go (no cgo, `golang.org/x/sys/windows`), WebView2 via `github.com/wailsapp/go-webview2` `edge`, GitHub Actions (pwsh on `windows-latest`).

**Spec:** `docs/superpowers/specs/2026-12-05-desktop-windows-design.md` (approved). Reviews: `.git/worktrees/<wt>/agent-review/feature-desktop-windows-20261205-151646-{claude,daybreak}.md`.

## Global Constraints

- Windows code builds with `CGO_ENABLED=0 GOOS=windows GOARCH=amd64`; `go vet` clean for windows (default and `-tags inspectable`), darwin (`CGO_ENABLED=0`) and linux.
- The macOS shell and behaviour are unchanged.
- Navigation must fail closed: no page may load in the window unless both WebView2 event handlers are registered.
- Every Windows-only behaviour that can be checked without a desktop session gets a test run by the `Desktop (Windows unit)` job (`go-tests.yml`) or a step of the `Desktop (Windows installer)` smoke job.
- Comments only for non-obvious why (repo rule).

## Review Focus

- A CLI command typed in cmd.exe / PowerShell with no redirection prints its output and a prompt can read input.
- A failure while wiring WebView2 (including a failed environment, which `edge` would otherwise wait on forever) shows the user a message box, stops the server and exits non-zero, never an unguarded window or a hang.
- WebView2 out-parameters (`get_Uri`, the event token) are written to memory the Go runtime cannot move or free during the call.
- A double-click on the Start-menu entry while the first copy is still migrating exits 0 silently, with a best-effort focus of the first copy's window within 10 s.
- Closing the window while WebView2 is still starting ends the process cleanly (server stopped, exit code as for a normal close), with no hang.

---

### Task 1: Shell hardening (fail closed, safe COM calls, early close, init failures, startup second launch)

Plan reviewed twice by Codex gpt-6.2-astra on 2026-12-05 (verdict: approve with listed changes); its corrections are folded in below. Ruling on its second-pass "show the fatal message from a separate process": declined in favour of an atomic re-entry guard. It removes the same deadlock (a `sync.Once` re-entered from a callback pumped by `MessageBoxW`) without a helper process; cost if wrong: a second WebView2 callback during the message box could run edge code after the server stopped, which then `os.Exit`s anyway.

**Files:**
- Modify: `cmd/desktop/comnav_windows.go`, `cmd/desktop/shell_windows.go`, `cmd/desktop/main.go` (only if needed), `cmd/desktop/platform_other.go`
- Test: `cmd/desktop/comnav_windows_test.go` (new)

**Findings covered:** Claude P2 (stack pointers), Claude P3 + Daybreak P1 (configureWebView failure only logged), Claude P3 (close during Embed), Daybreak P2 (second launch during startup exits 1); Codex extras: init-failure hang/exit, unchecked put_Cancel/put_Handled, IUnknown contract, stopWindow race.

- [ ] **COM calls convert pointers inside the syscall.** Replace `comCall(obj, slot, args ...uintptr)` with `comMethod(obj uintptr, slot int) uintptr` (returns the vtable function address via `readWord`), and make every call site invoke `syscall.SyscallN(fn, obj, uintptr(unsafe.Pointer(&x)), …)` directly, so each `uintptr(unsafe.Pointer(...))` conversion of a Go variable sits in the `SyscallN` argument list (Go's rule (4) for syscalls). Applies to `comAddHandler` (handler + `&token`), `comGetURI` (`&p`) and `comPutBool`.
- [ ] **Handler objects pinned.** Keep `keepHandlers` and additionally pin each `*comHandler` and its `*comHandlerVtbl` with a package-level `runtime.Pinner` (never unpinned: they live for the process).
- [ ] **IUnknown contract.** `QueryInterface(this, riid, ppv)`: for `IID_IUnknown` `{00000000-0000-0000-C000-000000000046}` and the handler's own IID (NavigationStarting handler `{9adbe429-f36d-432b-9ddc-f8881fbd76e3}`, NewWindowRequested handler `{d4c185fe-c81c-4989-97af-2d3fa7ab5651}`, both from WebView2.h) write `this` to `*ppv` and return `S_OK`; otherwise write 0 to `*ppv` and return `E_NOINTERFACE` (0x80004002). A wrong IID value only degrades to today's behaviour. `newComHandler` takes the IID. A null `ppv` returns `E_POINTER` (0x80004003); on success call the handler's AddRef before returning (ours is a no-op count, but the contract is kept).
- [ ] **Setter results checked.** `comPutBool` returns an error for a failed HRESULT. If `put_Cancel(true)` on a navigation that must not stay in the window fails, or `put_Handled(true)` fails, call `fatal(err)` (below): the window can no longer enforce the rule.
- [ ] **One fatal path.** `fatal(err error)` (Windows): guarded by an `atomic.Bool` CompareAndSwap (a re-entrant call returns at once; never a `sync.Once`, which would deadlock when `MessageBoxW` pumps a callback that calls `fatal` again). Order: `slog.Error`, `quitApp()` (stops the server gracefully, withdraws `listening`), then `messageBox("Econumo could not open its window and will close.\n\n" + short reason)`, then `os.Exit(1)` without returning to WebView2. It is the `edge` error callback (`c.SetErrorCallback(fatal)`), so a nil environment (which `edge` reports and then leaves `Embed` waiting forever) and every other `edge` failure (which `edge` follows with `os.Exit(1)`) both get the message and the server cleanup first. Guard with a `sync.Once` so re-entry can't double-run.
- [ ] **Fail closed.** Split `configureWebView` into `guardNavigation(c *edge.Chromium) error` (nil controller or webview → error; both registrations must succeed) and the settings: `PutAreDevToolsEnabled(webViewInspectable)` is required (error → fatal), `PutIsStatusBarEnabled(false)` and monitor-scale detection only log. `runWindow` calls `guardNavigation`, then the DevTools setting, and only then `Navigate`; any required failure → `fatal`.
- [ ] **Close during Embed.** Add `shell.embedding atomic.Bool` (set true before `createWindow` exposes the HWND, false once `Embed` returns) and `shell.closeRequested atomic.Bool`. In `wmClose` while embedding: hide the window, set `closeRequested`, return 0 — no `DestroyWindow`, so no `WM_QUIT` reaches `Embed`'s own `GetMessageW` loop (which would otherwise break and nil-deref in `edge.Init`). After `Embed` returns: if `closeRequested`, call `quitApp()`, `DestroyWindow`, drain until `WM_QUIT` (the main loop), and return nil without guarding or navigating. Outside embedding `wmClose` behaves as now.
- [ ] **stopWindow race.** `stopWindow` stores `stopEarly` first, then loads the HWND and posts `WM_CLOSE` if non-zero. `runWindow`, right after storing the HWND, checks `stopEarly` and posts `WM_CLOSE` itself if set (posting twice is harmless: `quitApp` is once-only and a second `WM_CLOSE` on a destroyed window is dropped).
- [ ] **Second launch during startup (Windows).** `focusRunningWindow()` retries `FindWindowW("EconumoWindow")` every 100 ms for up to 10 s, restores and `SetForegroundWindow`s it when found (best effort: Windows may refuse foreground), and returns true on Windows whether or not a window appeared, so `runApp` exits 0 silently (the promise: a silent exit 0 plus a best-effort focus within 10 s). Non-Windows stays `return false`. Update the spec's second-launch line and this plan's Review Focus wording to that promise.
- [ ] **Startup sequence testable.** Factor the post-Embed order into `startPage(closeRequested func() bool, guard, devTools func() error, navigate func()) error` (pure, no edge types): returns early on close, errors before `navigate` if `guard` or `devTools` fails. **Test** `TestStartPage_NeverNavigatesWhenGuardingFails` (second registration failing → `navigate` not called, error returned), `TestStartPage_ClosedDuringEmbedSkipsEverything`, `TestStartPage_NavigatesWhenAllSucceed`. The WM_CLOSE decision is a pure `closeAction(embedding bool) (destroy bool)` with a test. A real close before controller readiness can't be timed on a runner; it stays covered by these and the VM.
- [ ] **Test** `TestComHandler_QueryInterface` (windows): call the handler's QI slot via `SyscallN` with IID_IUnknown, its own IID, a random IID and a null `ppv`; assert `*ppv` and the HRESULT (S_OK, S_OK, E_NOINTERFACE with `*ppv`=0, E_POINTER).
- [ ] **Test** `TestComGetURI_ReadsAndFreesTheString` (windows): a fake COM object (Go struct whose first word points to a vtable array; slot 3 a `windows.NewCallback` that `CoTaskMemAlloc`s a UTF-16 copy of `"http://127.0.0.1:1/x"` and writes it to the out-param, returning S_OK); assert `comGetURI` returns it. Another fake returning `E_FAIL` (0x80004005) → error. **Test** `TestComAddHandler_ReportsFailure`: fake add-slot returning S_OK writes a token → nil; returning E_FAIL → error.
- [ ] Run `GOOS=windows CGO_ENABLED=0 go vet ./cmd/desktop` (default and `-tags inspectable`), `go vet ./cmd/desktop`, `CGO_ENABLED=0 GOOS=darwin go vet ./cmd/desktop`, `go test ./cmd/desktop`. Commit.

### Task 2: Console attach, CI smoke, Makefile, spec

**Files:**
- Modify: `cmd/desktop/platform_windows.go`, `.github/workflows/go-tests.yml`, `.github/workflows/desktop-windows.yml`, `Makefile`, `docs/superpowers/specs/2026-12-05-desktop-windows-design.md`, `docs/desktop.md`
- Test: `cmd/desktop/platform_windows_test.go`, `cmd/desktop/smoke_windows_test.go` (new)

**Findings covered:** Claude P1 + Daybreak P2 (CLI silent in a real terminal), Claude P3 (go vet ignored by pwsh), Claude P3 (make help order), Daybreak P2 (TEMP push trigger), Codex (Ctrl+C claim).

- [ ] **attachConsole.** Before `AttachConsole(ATTACH_PARENT_PROCESS)`, record per stream (stdin, stdout, stderr) whether it is usable: handle non-zero, not `InvalidHandle`, and `GetFileType` not `FILE_TYPE_UNKNOWN`. If all three are usable, return without attaching. After a successful attach, rebind each stream that was not usable, and any stream whose handle was a console (`FILE_TYPE_CHAR`) and changed across the attach, with `os.NewFile(uintptr(h), name)` from the handle `GetStdHandle` now returns (Go then picks console I/O by itself), falling back to opening `CONIN$`/`CONOUT$` when that is still unusable. Usable streams (pipes, files, mixed redirection) are never touched. Pure decision function `streamsToRebind(usable [3]bool) [3]bool` plus `usableHandle(h windows.Handle) bool`.
- [ ] **Test** `TestStreamsToRebind` and `TestUsableHandle` (windows): 0, `InvalidHandle`, a real pipe handle, a regular file handle, a changed console handle.
- [ ] **Smoke tests in Go, gated by env** (`smoke_windows_test.go`, skipped unless `ECONUMO_SMOKE_EXE` names the installed exe):
  - `TestSmoke_CLIPrintsInARealConsole`: `FreeConsole`, `AllocConsole`, open `CONOUT$`; `CreateProcessW` the exe with `version`, `bInheritHandles=false`, `STARTF_USESTDHANDLES` clear; wait up to 30 s; require exit 0; read the screen buffer with `ReadConsoleOutputCharacterW` and require `econumo desktop `. The test's own output keeps going to `go test`'s pipes. Second case, mixed redirection: same console, but `STARTF_USESTDHANDLES` with stdout an inheritable temp file and stdin/stderr 0; require the file holds `econumo desktop ` and the screen buffer does not.
  - `TestSmoke_SecondLaunchWhileStartingExitsZero`: with no app running, call `dataDir()` (creates the folder on a fresh install), `acquireLock` on it, start the exe with stdout/stderr captured, require it exits 0 within 20 s with empty stdout and stderr and that `FindWindowW("EconumoWindow")` stays 0; release the lock.
- [ ] **desktop-windows.yml smoke job:** add `actions/checkout` + `actions/setup-go`, and after the install step (app not running) run `go test -count=1 -run '^TestSmoke_' ./cmd/desktop` with `ECONUMO_SMOKE_EXE` set; keep the existing live-window checks (incl. the immediate second launch against a running window).
- [ ] **go-tests.yml:** the Windows unit step uses `shell: bash` so a `go vet` failure fails the job.
- [ ] **Makefile help:** rename the `Desktop (macOS):` heading to `Desktop:` and move the `desktop-windows` line below the `desktop-mac-dmg` continuation line.
- [ ] **Ctrl+C claim (Ruling, declined fix):** a GUI app started from cmd returns the prompt at once and is quit by closing its window; attaching the app itself to the console (and reworking control handlers) buys nothing a user does. Remove "Ctrl+C in a terminal-launched app still stops it" from the spec and anything equivalent from `docs/desktop.md`; keep the `os.Interrupt` handler only as harmless support for `go run`.
- [ ] **TEMP push trigger:** stays until this task's smoke changes ran green on the branch, then is removed in a final commit "ci(desktop): manual-only Windows workflow" (Ruling: the workflow can't be dispatched before it exists on main).
- [ ] Run the vet/test set, push, wait for `Go tests` (incl. `Desktop (Windows unit)`) and `Desktop (Windows installer)` green. Commit.

### Task 3: Re-review and docs

- [ ] Re-run `agent-review` with `--only claude,daybreak` (OpenCode wrote an empty report last time; re-run it too with `--only opencode`).
- [ ] Update `docs/desktop.md` only if behaviour changed (second launch during startup; the window-failure message box) and regression plan 14a's Windows second-launch item to say "even while it is still starting".

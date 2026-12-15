# Desktop Store Packaging (step 1, local only) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the existing local-only desktop app buildable as a sandboxed Mac App Store package and a Microsoft Store MSIX, and attach the direct downloads to GitHub releases.

**Architecture:** One `cmd/desktop`. A build-time channel stamp (`direct`, `mas`, `msstore`) is the only thing code branches on; it switches the update check, the data folder on Windows, the window class, the executable path shown to users, and one notice in the SPA. Packaging lives in `deploy/desktop/`, the Makefile and the two desktop workflows.

**Tech Stack:** Go (cgo only in the darwin shell), React SPA, GNU make, GitHub Actions (macOS, Windows and Linux runners), `codesign`/`productbuild`, the Windows SDK's `makeappx`/`signtool`.

**Spec:** `docs/superpowers/specs/2026-12-07-desktop-store-packaging-design.md` (read it first, including "Spike results"). The spike's scripts are on branch `feature/desktop-store-spike` under `deploy/desktop/spike/`; tasks 6 and 7 start from them.

## Global Constraints

- Server mode must stay byte-identical: no change to goldens in `internal/test/{apiparity,mcpparity}`, no new env var. The channel is never read from the environment.
- Channel values are exactly `direct` (also the meaning of an empty stamp), `mas`, `msstore`.
- Mac store bundle id: `com.econumo.desktop.mas`. Direct bundle id stays `com.econumo.desktop`. Both bundles are named `Econumo.app`. macOS floor stays 13.0.
- Mac entitlements, exactly: `com.apple.security.app-sandbox`, `com.apple.security.network.server`, `com.apple.security.network.client`, `com.apple.security.files.user-selected.read-only`, `com.apple.security.files.downloads.read-write`, plus `com.apple.application-identifier` and `com.apple.developer.team-identifier` from the profile.
- MSIX: x64, `Windows.Desktop`, `MinVersion="10.0.19041.0"`, capability `runFullTrust`, execution alias `econumo.exe`, version `X.Y.Z.0`.
- Signing material and store credentials come only from environment variables and secrets, never printed, never committed.
- Store builds are stamped analytics on (`DESKTOP_ANALYTICS_STAMP=on`); no consent question, no settings file.
- Comments only for non-obvious why (repo rule). Every new SPA string exists in all eleven `locales/*.json`.
- Local runs: only the unit tests and typecheck for what a task changed. Full suites, macOS and Windows jobs run in GitHub CI.
- Go is at `/usr/local/go/bin`; use `GOTOOLCHAIN=go1.27.1`.
- Tasks run in order, one at a time (they share `Makefile`, `cmd/desktop/datadir.go` and the desktop workflows). Each worker starts from the previous task's commit.
- Workflows: every input and repository variable reaches a script through `env`, never by interpolation into `run:`; inputs are validated whole (anchored regex on the full value, reject CR/LF; channels by allowlist). Jobs default to `contents: read`. Secrets are scoped to the steps that sign or upload, and keys, profiles and keychains are removed in an `if: always()` step.
- CI verification of a workflow change uses `gh workflow run <file> --ref <this branch> -f …` (both desktop workflows already exist on `main`, so a branch dispatch runs the branch's version). No temporary `push` triggers.
- The smoke scripts create and delete data folders: they refuse to run unless `GITHUB_ACTIONS=true`.
- Trusted refs: branch verification uses the ad-hoc Mac build and the unsigned Windows build only. Distribution signing (including the Developer ID dmg when it is built for a `release_tag`), a store upload and the release-asset uploader require `github.ref == 'refs/heads/main'`. Before a tag's code receives credentials, the job verifies the tag's commit is reachable from `origin/main` or from an `origin/release/*` branch that GitHub reports as protected (`gh api repos/{owner}/{repo}/branches/<name> --jq .protected` is `true`). A request that needs credentials on an ineligible ref (for example `upload: true` from a branch) fails in a first validation job instead of being skipped. A plain branch dispatch never sees a secret. This also changes the two existing direct jobs, which are gated by `channel == 'direct'`: off `main` the Mac job skips the certificate import and notarization and attaches an ad-hoc signed app (artifact name with `-smoke`), and the Windows job does not receive `WINDOWS_SIGN_CMD`; on `main` both behave as today.
- Store submissions: input `version=vX.Y.Z` on a store channel must name a published GitHub release (not draft, not prerelease) and is accepted only on `main`. The first validation job resolves it to the release's commit BEFORE the first build; every later job checks out that commit, so the same commit is built, smoked and packaged. A branch dispatch of a store channel leaves `version` empty and builds the branch head. `release_tag` (Task 8) is only for the direct downloads. Every top-level `make` receives `DESKTOP_VERSION`, `DESKTOP_CHANNEL`, `DESKTOP_ANALYTICS_STAMP` and, on Mac, `DESKTOP_BUILD`. Both smokes take the expected `VERSION`, `VERSION_REF` (the checkout's commit), channel, analytics flag and full `DESKTOP_EXECUTABLE` path as arguments and compare each for equality with the parsed `/econumo-config.js` (no substring or suffix match).
- CI verification order: commit and push first, then dispatch, then check the run's `headSha` equals the pushed commit.
- Artifacts built from a branch carry `-smoke` in their artifact name.
- The controller gives every worker this whole section together with its task.

## Review Focus

1. A PC that already has the direct Windows install: the Store build must never read or write `%LOCALAPPDATA%\Econumo` (the spike showed it does today). Pinned in Task 3 (unit) and Task 7 (the "beside-direct" smoke scenario).
2. The CLI or the MCP relay started with no `HOME` on a sandboxed Mac must find the same data folder as the window. Pinned in Task 2 and Task 6's smoke (`env -i`).
3. Both builds installed on one Windows PC: a second launch of one must not bring the other's window forward. Pinned in Task 3.
4. A store build must not poll for updates or show the update notice, even with `ECONUMO_CHECK_UPDATES` in the environment. Pinned in Task 1.
5. A desktop release job that fails, or runs twice for one tag, must neither break the release nor overwrite an asset. Pinned in Task 8.

---

### Task 1: Channel stamp

**Files:**
- Modify: `internal/version/version.go`, `internal/version/version_test.go`
- Modify: `internal/config/config.go` (one field), `cmd/desktop/datadir.go` (`desktopConfig`), `cmd/desktop/datadir_test.go`
- Modify: `internal/web/router/router.go` (+ its test), `web/src/lib/config.ts`, `web/src/lib/config.test.ts`
- Modify: `Makefile` (`DESKTOP_LDFLAGS`)

**Interfaces:**
- Produces (Go): `version.Channel string` (stamped), `version.DesktopChannel() string` returning `"direct"`, `"mas"` or `"msstore"` (any other stamp, including empty, is `"direct"`), `version.StoreBuild() bool` (`mas` or `msstore`). Constants `version.ChannelDirect`, `version.ChannelMAS`, `version.ChannelMSStore`.
- Produces (config): `config.Config.DesktopChannel string`, set only by `cmd/desktop` (comment like `DesktopExecutable`).
- Produces (runtime config): key `DESKTOP_CHANNEL`, emitted ONLY in desktop mode (`Cfg.Desktop()`); in server mode the key is absent, so the document `TestRuntimeConfigOverrides` pins inline does not change.
- Produces (SPA): `desktopChannel(): 'direct' | 'mas' | 'msstore'` and `isStoreBuild(): boolean` in `web/src/lib/config.ts`; `EconumoConfig.DESKTOP_CHANNEL?: string`.
- Produces (make): variable `DESKTOP_CHANNEL` (default empty, a plain assignment like `DESKTOP_ANALYTICS_STAMP`), appended to `DESKTOP_LDFLAGS` as `-X github.com/econumo/econumo/internal/version.Channel=$(DESKTOP_CHANNEL)`.

- [ ] **Step 1: Failing Go tests.** `TestDesktopChannel` in `version_test.go`: stamps `""`, `"direct"`, `"bogus"` → `"direct"`, `StoreBuild()` false; `"mas"` → `"mas"`, true; `"msstore"` → `"msstore"`, true. In `cmd/desktop/datadir_test.go`, `TestDesktopConfig_StoreChannelTurnsUpdateChecksOff`: with `version.Channel = "mas"` (restored by `t.Cleanup`) and `ECONUMO_CHECK_UPDATES=true` set in the test's environment, `desktopConfig(dir, port)` returns `cfg.CheckUpdates == false` and `cfg.DesktopChannel == "mas"`; with the stamp empty, `CheckUpdates == true` and `DesktopChannel == "direct"`. Run the `desktopConfig` test for both `mas` and `msstore` (the override must come after `prepareEnv` clears the variable and `config.Load` defaults it on). In `internal/system`, a test that a service built with `enabled=false` makes zero requests to its feed URL through `StartPolling` (use an `httptest.Server` counting hits), if no such test exists. Router test: the desktop-mode config document contains `"DESKTOP_CHANNEL":"mas"` when `Cfg.DesktopChannel = "mas"`; the server-mode document has no `DESKTOP_CHANNEL` key.
- [ ] **Step 2: Run them, expect FAIL** (`go test ./internal/version ./cmd/desktop ./internal/web/router -run 'Channel|StoreChannel'`).
- [ ] **Step 3: Implement** the version helpers; `desktopConfig` sets `cfg.DesktopChannel = version.DesktopChannel()` and, when `version.StoreBuild()`, `cfg.CheckUpdates = false`; the router key; the Makefile flag.
- [ ] **Step 4: SPA.** Failing vitest in `config.test.ts`: `desktopChannel()` is `'direct'` for a missing, empty or unknown value and echoes `'mas'`/`'msstore'`; `isStoreBuild()` matches. Implement. Then `useAvailableUpdate` (used by `UpdateNotice`, `ApplicationLayout`, `SettingsPage`): in a store build its query is disabled and it returns `null` even when a newer version sits in the query cache; test that, and a direct-build control that still returns the update.
- [ ] **Step 5: Run** the Go tests above, the whole `./internal/web/router` and `./internal/system` packages, `go test ./internal/test/apiparity/ ./internal/test/mcpparity/` (goldens untouched), the two vitest files, `pnpm -C web exec tsc -b`. All PASS.
- [ ] **Step 6: Commit** `feat: Desktop build channel stamp (direct, mas, msstore)`.

### Task 2: macOS data folder through Foundation

**Files:**
- Create: `cmd/desktop/datadirbase_darwin.go` (`//go:build darwin && cgo`, declares the C bridge), `cmd/desktop/datadirbase_darwin.m` (Foundation call inside an autorelease pool, returns a `strdup`'d UTF-8 path the Go side frees), `cmd/desktop/datadirbase_other.go` (`//go:build !windows && (!darwin || !cgo)`), `cmd/desktop/datadirbase_darwin_test.go` (`//go:build darwin && cgo`)
- Modify: `cmd/desktop/platform_other.go` (only `dataDirBase` moves out; its other helpers stay under `!windows`)

**Interfaces:**
- Consumes: nothing.
- Produces: on darwin with cgo, `dataDirBase() (string, error)` returns the first entry of `NSSearchPathForDirectoriesInDomains(NSApplicationSupportDirectory, NSUserDomainMask, YES)`, never reading `$HOME`; an empty result is an error. Signature unchanged elsewhere.

- [ ] **Step 1: Failing test** (darwin+cgo): `TestDataDirBase_IgnoresHOME`: remember `dataDirBase()`; with `HOME` set to a temp dir, and with `HOME` unset, it still returns the first value, which ends in `/Library/Application Support`.
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Verify** on Linux: `go vet ./cmd/desktop/ && go test ./cmd/desktop/`, and `GOOS=darwin CGO_ENABLED=0 go vet ./cmd/desktop/`. The darwin test runs natively in Task 6's macOS job (`go test ./cmd/desktop/`); until Task 6 exists, say in the report that it has not run.
- [ ] **Step 4: Commit** `fix: Desktop data folder on macOS no longer depends on HOME`.

### Task 3: Windows Store build: own data folder, alias path, window class

**Files:**
- Create: `cmd/desktop/packaged.go` and `cmd/desktop/packaged_test.go` (the portable helpers and their tests, no build tag), `cmd/desktop/packaged_windows.go`, `cmd/desktop/packaged_windows_test.go` (the syscall and window tests)
- Modify: `cmd/desktop/platform_windows.go` (`dataDirBase`), `cmd/desktop/shell_windows.go` (`windowClass`), `cmd/desktop/smoke_windows_test.go` (uses the class), `cmd/desktop/datadir.go` (`desktopConfig`'s executable)

**Interfaces:**
- Consumes: `version.DesktopChannel()` (Task 1).
- Produces: `packageFamilyName() (string, error)` wrapping kernel32 `GetCurrentPackageFamilyName` through the existing `kernel32.NewProc` (call once for the size, then fill a UTF-16 buffer; `ERROR_INSUFFICIENT_BUFFER` = 122 on the sizing call is expected; `APPMODEL_ERROR_NO_PACKAGE` = 15700 returns `errNoPackage`). Pure helpers in a file with no build tag: `packagedDataBase(localAppData, family string) string` = `<localAppData>\Packages\<family>\LocalState`; `packagedAliasPath(localAppData, family string) string` = `<localAppData>\Microsoft\WindowsApps\<family>\econumo.exe`; `windowClassFor(channel string) string`: `"EconumoStoreWindow"` for `msstore`, else `"EconumoWindow"`; `resolveStoreBase(channel string, family func() (string, error), localAppData string) (base string, store bool, err error)`. These build paths with literal backslashes (not `filepath.Join`, which would use `/` on the Linux test run).
- `resolveStoreBase`: for any channel but `msstore` it returns `("", false, nil)` (the caller uses today's path). For `msstore` it returns the packaged base, and an ERROR when the family lookup fails or `localAppData` is empty: a Store build that cannot find its package must stop before touching the disk, never fall back to the direct install's folder.
- `dataDirBase()` on Windows goes through `resolveStoreBase(version.DesktopChannel(), packageFamilyName, os.Getenv("LOCALAPPDATA"))`. The stamp is in the exe, so the window, the CLI and the relay agree.
- `shownExecutable() (string, error)` on every platform (a `!windows` file returns `os.Executable()`): on Windows in the `msstore` channel the alias path, else `os.Executable()`.

- [ ] **Step 1: Failing tests** (the pure helpers run on any OS; the syscall one only in the Windows job of `go-tests.yml`): `packagedDataBase(`C:\Users\u\AppData\Local`, `Econumo.App_abc`)` == `C:\Users\u\AppData\Local\Packages\Econumo.App_abc\LocalState`; `packagedAliasPath` likewise == `...\Microsoft\WindowsApps\Econumo.App_abc\econumo.exe`; `windowClassFor("msstore") == "EconumoStoreWindow"`, `windowClassFor("direct") == windowClassFor("") == "EconumoWindow"`; `resolveStoreBase("direct", …)` and `("", …)` return `store == false` without calling `family`; `resolveStoreBase("msstore", ok, base)` returns the packaged base; with `family` returning an error, or an empty `localAppData`, it returns an error; on Windows an unpackaged test process gets `errNoPackage` from `packageFamilyName()`; the `desktopConfig` test for the `msstore` stamp injects a successful family lookup (a package-level `var lookupPackageFamily = packageFamilyName` the test replaces), since test processes have no package identity. `visibleAppWindow` (or whatever `secondlaunch`/`shell_windows.go` uses to find the running window) takes the class as a parameter and a Windows test (it runs in `go-tests.yml`'s Windows job) creates one visible top-level window of each class (production skips hidden windows) and proves that the lookup for `EconumoStoreWindow` returns the Store-class HWND and never the `EconumoWindow` one, and the reverse (Review Focus 3). `smoke_windows_test.go`'s `appWindow()` and `TestSmoke_SecondLaunchWhileStartingExitsZero` read the data folder and window class to expect from `ECONUMO_SMOKE_DATA_DIR` and `ECONUMO_SMOKE_WINDOW_CLASS` (defaults: today's direct values).
- [ ] **Step 2: Implement**; every use of the `windowClass` constant (class registration, `CreateWindowEx`, the second-launch `FindWindowEx`, the smoke test) goes through `windowClassFor(version.DesktopChannel())`. `desktopConfig` sets `cfg.DesktopExecutable` from `shownExecutable()`.
- [ ] **Step 3: Verify** `GOOS=windows go vet ./cmd/desktop/` and `go test ./cmd/desktop/` on Linux; the Windows job of `go-tests.yml` runs the rest on push.
- [ ] **Step 4: Commit** `feat: Windows Store build keeps its data in its package folder`.

### Task 4: Analytics notice on the create-user screen (store builds)

**Files:**
- Modify: `web/src/features/profiles/CreateProfileForm.tsx`, its test file
- Modify: all eleven `locales/*.json` (key `profiles.create.analytics_notice`)

**Interfaces:**
- Consumes: `isStoreBuild()` (Task 1) and the existing `isProductAnalyticsBuild()` in `web/src/lib/config.ts`. The notice shows when both are true.
- Produces: nothing for later tasks.

Copy (en, exact): `Econumo shares anonymous usage data to help improve the app. You can turn this off in Settings. <a>Privacy policy</a>`. The link target is the privacy policy URL the registration page's `auth.page.sign_up.privacy.text` already uses; it opens in the default browser (an external link, like every other). Translate for each catalogue in that catalogue's register (see the existing strings: de Sie, nl u, fr vous, pt European).

- [ ] **Step 1: Failing vitest:** with `window.econumoConfig = { APP_MODE: 'desktop', DESKTOP_CHANNEL: 'mas', PRODUCT_ANALYTICS: true }` the form shows the notice with a link whose `href` is the privacy URL; with `DESKTOP_CHANNEL: 'direct'`, or `PRODUCT_ANALYTICS: false`, it does not. The notice appears in both the first-user form and the "Add user" dialog (test both through `ProfileScreen.test.tsx`).
- [ ] **Step 2: Implement** (muted helper text under the submit button; no bold; rendered with the `Trans` component or the pattern the registration page uses, not a hand-built string).
- [ ] **Step 3: Run** the form's vitest, `go test ./internal/test/i18ntest/` (key parity across catalogues), `pnpm -C web exec tsc -b`, `make web-lint`. PASS.
- [ ] **Step 4: Commit** `feat: Usage-data notice when creating a user in store builds`. (The regression plan is Task 9's.)

### Task 5: 1024-pixel app icon

**Files:**
- Create: `deploy/desktop/icon-1024.png`
- Modify: `Makefile` (a new `DESKTOP_MAC_ICON := deploy/desktop/icon-1024.png` for the Mac iconset, which gains the `512@2x` entry; `DESKTOP_ICON` stays for Windows)

- [ ] **Step 1:** Find the vector source of `web/public/icons/android-chrome-512x512.png` (look in `web/public/icons/`, `web/public/`, `web/src/assets/`). Render it at 1024x1024 with the pre-installed Chromium (Playwright) to `deploy/desktop/icon-1024.png`, then downscale to 512 and compare with the existing PNG by eye (Read both images). If no vector source reproduces the 512 icon, upscale the 512 PNG with a Lanczos filter as a PLACEHOLDER, name the commit accordingly, and report `DONE_WITH_CONCERNS` so the owner is asked for the artwork before the store submission.
- [ ] **Step 2:** In the Makefile's iconset loop, source from the 1024 file and emit `icon_512x512@2x.png`; the Windows `.ico` keeps its current source.
- [ ] **Step 3: Verify** `sips`-free part locally: `file deploy/desktop/icon-1024.png` reports `1024 x 1024`. The iconset itself is exercised by Task 6's macOS job.
- [ ] **Step 4: Commit** `chore: 1024-pixel desktop icon for the Mac App Store`.

### Task 6: Mac App Store build and its CI job

**Files:**
- Create: `deploy/desktop/macos/Econumo.mas.entitlements`, `deploy/desktop/macos/sandbox-smoke.sh`
- Modify: `deploy/desktop/macos/Info.plist` (bundle id becomes a `__BUNDLE_ID__` placeholder; `CFBundleVersion` a `__BUILD__` placeholder), `Makefile`, `.github/workflows/desktop-mac.yml`

**Interfaces:**
- Consumes: `DESKTOP_CHANNEL` (Task 1), the 1024 icon (Task 5), Task 2's data folder.
- Produces: `make desktop-mac DESKTOP_CHANNEL=mas` builds the bundle with id `com.econumo.desktop.mas`, channel `mas`, analytics stamp as passed, still ad-hoc signed. `make desktop-mac-sandbox` re-signs that bundle ad hoc with the sandbox entitlements (no profile keys) for the smoke test. `make desktop-mac-store` (needs `MAS_APP_IDENTITY`, `MAS_INSTALLER_IDENTITY`, `MAS_PROFILE_PATH`): embeds the profile as `Contents/embedded.provisionprofile`; reads `com.apple.application-identifier` and `com.apple.developer.team-identifier` out of the decoded profile (`security cms -D`) and adds them to the entitlements used for signing, failing if the profile's application identifier does not end in `.com.econumo.desktop.mas`; signs; verifies the app signature (`codesign --verify --deep --strict`), both slices (`lipo -archs` lists `x86_64 arm64`) and `minos 13.0` in each (`vtool -show-build`); writes `dist/desktop/Econumo-$(DESKTOP_VERSION).pkg` with `productbuild --sign "$$MAS_INSTALLER_IDENTITY" --component "$(DESKTOP_APP)" /Applications "<pkg>"` and verifies it (`pkgutil --check-signature`).
- Every nested `$(MAKE)` passes `DESKTOP_VERSION`, `DESKTOP_CHANNEL`, `DESKTOP_ANALYTICS_STAMP` and `DESKTOP_BUILD` explicitly (the version lookup otherwise falls back to `dev`).
- `DESKTOP_BUILD` fills `__BUILD__` (`CFBundleVersion`) in the `mas` flavour only; the direct build keeps today's value. Its default is `<days since 2026-01-01, plus 1>.<UTC hour>.<UTC minute>` (three integers, e.g. `342.7.5`), The store job is serialized, sleeps to the next minute, computes it ONCE, exports it as `DESKTOP_BUILD` for every later step (build, sign, package, upload all use that one value), so two uploads can never share a number.
- Workflow inputs: `channel` (`direct` default | `mas`), `upload` (boolean, default false).
- Shell: a download that fails (including a refused write to Downloads) shows an alert in the window, where today `shell_darwin.m` only calls `NSLog`.

- [ ] **Step 1: Smoke script first** (it is the failing test): adapt `deploy/desktop/spike/mac.sh` (`git show origin/feature/desktop-store-spike:deploy/desktop/spike/mac.sh`) into `sandbox-smoke.sh`. It refuses to run outside GitHub Actions, aborts if `~/Library/Application Support/Econumo` already exists (it never deletes it), stops only the process it started, and FAILS (non-zero) unless: the served `/econumo-config.js`, parsed, has `DESKTOP_CHANNEL` equal to `mas`, `PRODUCT_ANALYTICS` equal to `true`, and `VERSION`, `VERSION_REF` and `DESKTOP_EXECUTABLE` equal to the values passed in (the executable is the full path of the bundle's `Contents/MacOS/Econumo`); the `listening` file appears under `~/Library/Containers/com.econumo.desktop.mas/Data/Library/Application Support/Econumo` within 120 s; `~/Library/Application Support/Econumo` does not exist afterwards; `/health` answers 200; `Econumo version` exits 0; `user:create` then `user:change-password` exit 0 and the container database has exactly that one user; a second launch prints `Econumo is already running`; the relay's reply to a `ping` with a fake token contains `rejected the token` both with the normal environment and under `env -i ECONUMO_TOKEN=…`, and `env -i "$bin" user:change-password "$email" "$new_password"` also exits 0 against the same database (Review Focus 2); after quit, `listening` is gone and the relay says `not running`. It prints sandbox denials but does not fail on them.
- [ ] **Step 2: Makefile targets** as in Interfaces. `desktop-mac` with `DESKTOP_CHANNEL=mas` must not change what the default invocation produces (diff the two Info.plists: only bundle id and build number differ).
- [ ] **Step 3: Workflow.** The `mas` path is its own job in `desktop-mac.yml`, concurrency group `desktop-mac-store` (no cancel), Xcode pinned with `xcode-select` to a version present on the runner image. A first `validate` job (no secrets beyond presence checks, `contents: read`) runs for every dispatch: it validates the inputs, and when `version` is given on `mas` or `upload` is true it requires `github.ref == 'refs/heads/main'`, resolves `version` to a published, non-draft, non-prerelease release, verifies that commit is reachable from `origin/main` or a protected `origin/release/*` branch, and outputs the commit; `upload: true` additionally requires `version` and every store secret and variable, else the job fails. The `mas` job checks out that commit (or the dispatched ref when `version` is empty) BEFORE its first build and then runs: `go test ./cmd/desktop/` (Task 2's darwin test), `make desktop-mac DESKTOP_CHANNEL=mas DESKTOP_ANALYTICS_STAMP=on …`, `make desktop-mac-sandbox`, `sandbox-smoke.sh` with the expected values. That much needs no secret and is what a branch dispatch exercises. The signing steps run only when `github.ref == 'refs/heads/main'`, `version` was resolved, AND the secrets `MAS_CERTIFICATES_P12` (both certificates), `MAS_CERTIFICATES_PASSWORD` and `MAS_PROVISIONING_PROFILE` (base64) are set: a throwaway keychain (the existing step's pattern), the profile decoded to a temp file whose path is `MAS_PROFILE_PATH`, `MAS_APP_IDENTITY` and `MAS_INSTALLER_IDENTITY` from secrets, then `make desktop-mac-store` on the bundle the smoke just passed (same checkout, same `DESKTOP_BUILD`; the target re-signs it, no second build from another commit), artifact `econumo-macos-pkg`. With `upload: true` it uploads with `xcrun altool --upload-package <pkg> --platform macos` plus the app's numeric Apple id (repository variable `MAS_APPLE_ID`), bundle id, short version, build number, `--api-key`/`--api-issuer` (and `--provider-public-id` when the account needs one), the key written as `AuthKey_<key id>.p8` in a directory named by `API_PRIVATE_KEYS_DIR`; Only with `upload: false` does a job without store secrets end green after the smoke, with a notice. Use the flag spellings of the pinned Xcode's `altool` (`xcrun altool --help`), including the provider id when the account needs one. The `direct` job runs only for `channel == 'direct'` and follows the trusted-refs rule: off `main` it skips the certificate import, the App Store Connect key and notarization, builds with `make desktop-mac` (ad-hoc) and attaches the zipped app as `econumo-macos-app-smoke`; on `main` it is today's signed, notarized dmg.
- [ ] **Step 4: Commit and push** `feat: Mac App Store build of the desktop app (sandboxed, pkg, CI)`.
- [ ] **Step 5: Verify in CI:** `gh workflow run desktop-mac.yml --ref <branch> -f channel=mas`, check the run's `headSha` is the pushed commit, watch it, fix (new commits) until the smoke passes on the macOS runner. Report the run link.

### Task 7: Microsoft Store package and its CI job

**Files:**
- Create: `deploy/desktop/windows/AppxManifest.xml` (template), `deploy/desktop/windows/msix.ps1`, `deploy/desktop/windows/msix-smoke.ps1`
- Modify: `deploy/desktop/windows/mkico` (or a sibling Go tool) to also write the three PNG logos, `Makefile`, `.github/workflows/desktop-windows.yml`

**Interfaces:**
- Consumes: `DESKTOP_CHANNEL` (Task 1), Task 3.
- Produces: `make desktop-windows-exe DESKTOP_CHANNEL=msstore` builds only `dist/desktop/windows/Econumo.exe` plus `dist/desktop/windows/msix-assets/{StoreLogo,Square150x150Logo,Square44x44Logo}.png` (the existing `desktop-windows` target is refactored to depend on the exe step; its output for the default channel is unchanged). `msix.ps1 -Exe <path> -Assets <dir> -Version X.Y.Z.0 -IdentityName <n> -Publisher <CN=…> -PublisherDisplayName <n> -Out <file.msix>` fills the manifest placeholders (`__IDENTITY_NAME__`, `__PUBLISHER__`, `__PUBLISHER_DISPLAY_NAME__`, `__VERSION__`) and runs `makeappx pack`. Workflow input `channel` (`direct` default | `msstore`); repository variables `MSSTORE_IDENTITY_NAME`, `MSSTORE_PUBLISHER`, `MSSTORE_PUBLISHER_DISPLAY_NAME` (defaults `Econumo.Dev`, `CN=EconumoDev`, `Econumo` so the job runs before the name is reserved; the defaults are for smoke only, and the guide says a package for Partner Center must be built with the real values at a published version). `msix.ps1` XML-escapes the three values and rejects any containing a line break.
- The manifest is the spike's (`deploy/desktop/spike/AppxManifest.xml`) with those placeholders, `uap:VisualElements` `Description` "Personal budgeting on this computer", and `Resource` entries for the app's eleven languages with `en-US` first and `zh-Hans` for Chinese. All eleven are required. No `ms-resource:` strings are used, so no PRI file is generated; if `makeappx`'s normal validation rejects the declarations without one, stop and report `BLOCKED` with its output rather than shipping fewer languages.

- [ ] **Step 1: Smoke script first:** adapt the spike's `windows.ps1` (`git show origin/feature/desktop-store-spike:deploy/desktop/spike/windows.ps1`) into `msix-smoke.ps1 -Msix <file> -UpgradeMsix <the same build packed one patch version higher> -DirectExe <unpackaged direct-channel Econumo.exe>`; copies of both packages are signed with the same test certificate. It refuses to run outside GitHub Actions, aborts if `%LOCALAPPDATA%\Econumo` exists at the start, stops only processes it started, signs a COPY of the package with a throwaway certificate whose subject equals the publisher and trusts it in `Cert:\LocalMachine\TrustedPeople`. It THROWS unless all of this holds:
  - **Seed a direct install's data:** the CLI needs a migrated database, so first start `DirectExe` as a window, wait for `/health`, close it; then `DirectExe user:create "Direct" direct@example.test …`. With the direct app closed, record the SHA-256 of `%LOCALAPPDATA%\Econumo\econumo.sqlite`. Abort at the start if the Store package or its `Packages\<family>` folder already exists.
  - **Before any Store window opens:** install the package, then run `TestSmoke_SecondLaunchWhileStartingExitsZero` (and the other `TestSmoke_*`) with `ECONUMO_SMOKE_EXE` = the alias path, `ECONUMO_SMOKE_DATA_DIR` = the created `LocalState\Econumo` folder and `ECONUMO_SMOKE_WINDOW_CLASS=EconumoStoreWindow`.
  - **Store app beside it:** launch from the Start menu entry; `listening` appears under `%LOCALAPPDATA%\Packages\<family>\LocalState\Econumo`; the served `/econumo-config.js`, parsed, has `DESKTOP_CHANNEL` equal to `msstore`, `PRODUCT_ANALYTICS` equal to `true`, `VERSION` and `VERSION_REF` equal to the values passed in, and `DESKTOP_EXECUTABLE` equal to the full path `%LOCALAPPDATA%\Microsoft\WindowsApps\<family>\econumo.exe` (expanded, compared case-insensitively); `/health` is 200 from plain `Invoke-WebRequest`.
  - **CLI and relay through the per-package alias path:** `version` matches `^econumo desktop ` piped and redirected to a file; `user:create "Store" store@example.test …` and `user:change-password` exit 0; `user:show direct@example.test` FAILS (the Store build cannot see the direct user) (Review Focus 1); the relay's `ping` reply contains `rejected the token`.
  - **Update:** close the Store window and wait for its process to exit (an app in use blocks the upgrade); then installing a second package built with a higher version (`-UpgradeMsix`) keeps the Store database (`user:show store@example.test` still succeeds).
  - **Uninstall:** `Remove-AppxPackage` removes `Packages\<family>`. The direct app has stayed closed since its seed: its database's SHA-256 is unchanged.
  - **Other order:** remove `%LOCALAPPDATA%\Econumo`, install the Store app first and launch it, then start `DirectExe` to `/health`, leave its window open and run `DirectExe user:create …`: the direct database appears under `%LOCALAPPDATA%\Econumo` and the Store one stays in its package folder. **Two builds at once:** with both windows open, launch each channel a second time; each second launch exits 0 within 15 s, and for each class the window `visibleAppWindow(class)` selects is owned by the expected process id (Store class → the Store process, direct class → the direct process) (Review Focus 3). Close both; each quits and removes its own `listening`.
  - The existing `TestSmoke_*` pass with `ECONUMO_SMOKE_EXE` set to the alias path (extend them to take the expected data folder and window class from the environment where they assume the direct ones).
- [ ] **Step 2: Build pieces** (`desktop-windows-exe`, logos, `msix.ps1`).
- [ ] **Step 3: Workflow.** A first `validate` job as in Task 6 (inputs; `version` on `msstore` only on `main`, resolved to a published release's commit that every later job checks out before its first build). `channel: msstore`: Linux job builds the `msstore` exe and assets (`DESKTOP_CHANNEL=msstore DESKTOP_ANALYTICS_STAMP=on`), copies them aside, then builds a `direct` exe for the smoke (the make target has one output path, so the two are staged in separate folders and artifacts), Windows job runs `msix.ps1`, runs `msix-smoke.ps1` (with a second, `direct`-channel exe built by the Linux job as `-DirectExe`), and only after it passes uploads the UNSIGNED `.msix` as artifact `econumo-windows-msix` when it was built from a published tag with the real identity variables (this is the file for Partner Center), or `econumo-windows-msix-smoke` otherwise. The workflow passes the expected `VERSION` and `VERSION_REF` to the smoke. The `direct` jobs run only for `channel == 'direct'`; `WINDOWS_SIGN_CMD` is passed to the build step only when `github.ref == 'refs/heads/main'`, otherwise the installer is unsigned and its artifact name carries `-smoke`.
- [ ] **Step 4: Commit and push** `feat: Microsoft Store package of the desktop app (MSIX, CI smoke)`.
- [ ] **Step 5: Verify in CI:** `gh workflow run desktop-windows.yml --ref <branch> -f channel=msstore`, check the run's `headSha`, watch it, fix until green. Report the run link.

### Task 8: Direct downloads on GitHub releases

**Files:**
- Modify: `.github/workflows/desktop-mac.yml`, `.github/workflows/desktop-windows.yml`, `.github/workflows/publish-release.yml`
- Create: `.github/scripts/upload-release-asset.sh`, `.github/scripts/upload-release-asset_test.sh` (or a `bats`-free shell test run by an existing CI job that already runs shell tests; if none exists, a Go test under `internal/test/` that executes the script with a fake `gh` on `PATH`)

**Interfaces:**
- Produces: both desktop workflows gain input `release_tag` (empty default). When set: validate it whole against `^v[0-9]+\.[0-9]+\.[0-9]+$` (from `env`, rejecting any line break), check out `refs/tags/<tag>` in every job that builds or tests, force the `direct` channel and `DESKTOP_VERSION=<tag>`, build, then run the uploader. A tag whose source has no `cmd/desktop` (or no desktop make targets) ends the run green with a notice instead of failing. Concurrency group per platform and tag.
- The upload is a separate final job with `permissions: contents: write` (everything else stays `contents: read`). It takes `upload-release-asset.sh` from the workflow's own commit (`github.workflow_sha`), not from the checked-out tag.
- `upload-release-asset.sh <tag> <file>`: exits 0 without uploading when the release already has an asset of that name; otherwise `gh release upload <tag> <file>` WITHOUT `--clobber`; if that upload fails, it lists the assets again and exits 0 only if an asset of that exact name is there in state `uploaded` (a concurrent run won the race; a half-uploaded `starter` asset does not count). The "already has" check uses the same rule. Non-zero if the release does not exist.
- `publish-release.yml`: a final job `desktop-assets` with `permissions: actions: write`, `needs: [create-tag, create-github-release, publish-edge]`, `if: !cancelled()` AND the release job's result is `success` AND `publish-edge`'s result is `success` or `skipped` (hotfixes skip it) AND `inputs.branch` is `main` or starts with `release/`. The whole condition is written inside `${{ }}`. Both dispatch steps, and the step that runs `upload-release-asset.sh` in the desktop workflows, set `GH_TOKEN: ${{ github.token }}`. It dispatches each platform in its own step with `continue-on-error: true` (`gh workflow run desktop-mac.yml --repo "$GITHUB_REPOSITORY" --ref main -f release_tag="$TAG"`, the same for Windows; `TAG` from `needs.create-tag.outputs.version` through `env`). No job `needs` it, so the release, R2 and the edge re-dispatch never wait on a desktop build. (Use the real job names in the file; the three above are the roles.)

- [ ] **Step 1: Failing test for the script** with a fake `gh` that records its arguments: asset already listed → no `upload` call, exit 0; not listed → exactly one `upload` call with no `--clobber`; `gh release view` failing → non-zero; upload failing while a re-list shows the asset → exit 0; upload failing and the asset still absent → non-zero (Review Focus 5). A second test (Go, parsing the YAML, or a shell `grep` check run by the same job) asserts that in `publish-release.yml` no job lists `desktop-assets` under `needs` and both dispatch steps carry `continue-on-error: true`.
- [ ] **Step 2: Implement** the script and the workflow changes. Asset names: `Econumo-<tag>.dmg`, `Econumo-Setup-<tag>.exe`.
- [ ] **Step 3: Verify** the script test passes; `actionlint` on the three workflows if available (`go run github.com/rhysd/actionlint/cmd/actionlint@latest`), otherwise read each `if:`/`needs:` chain once more and state in the report that no real release was cut to test it.
- [ ] **Step 4: Commit** `feat: Attach the desktop downloads to GitHub releases`.

### Task 9: Guide, regression plan, repository guidelines

**Files:**
- Modify: `docs/desktop.md`, `docs/regression-test-plan.md`, `CLAUDE.md`

- [ ] **Step 1: `docs/desktop.md`** gains "Store builds": the channel stamp; Mac (entitlements table with a reason per entitlement, the container data path, the make targets and the secrets/variables each needs, `channel: mas`, that the dmg and the store app cannot both sit in `/Applications`, moving data from the dmg version: quit both, snapshot to a fresh file with `sqlite3 <old>/econumo.sqlite "VACUUM INTO '<snapshot>'"`, move any existing database and its `-wal`/`-shm` files in the destination aside, then put the snapshot in place as `econumo.sqlite`); Windows (the package, its data under `Packages\<family>\LocalState\Econumo`, **uninstalling removes the data**, the alias path for Terminal and Claude Desktop, the repository variables, `channel: msstore`, moving data the same way); updates per channel; release assets; a submission check-list for each store (review notes text: the loopback listener and why, an offline walkthrough, the local email, optional bank connection, the usage-data notice; privacy label fields; Apple's encryption questions before the first upload; reserving the Microsoft name and copying the identity values into the repository variables; the `runFullTrust` justification; the WebView2 line at the top of the Microsoft listing; a TestFlight install check of the first uploaded build, repeating the smoke's steps by hand plus export to Downloads, CSV import through the picker and Claude Desktop as the launcher; a Windows 10 check and a PC without the WebView2 Runtime; that the submitted tag contains PR #513, tested with and without a password, deleting the last user, with Downloads refused, and what a shared budget's other user keeps; linking the dmg and installer from the econumo.com release page). The recovery section shows the command with the path the app reports in "Connect an AI app", and each store's section tells the user to copy a database snapshot out before uninstalling. The check-lists also carry: setting `ITSAppUsesNonExemptEncryption` in the `mas` Info.plist once the encryption questions are answered (a one-line follow-up change), and an authenticated Claude Desktop tool call on both platforms. Update "Entitlements", "Updating" and "The data folder" where they now differ per channel.
- [ ] **Step 2: Regression plan:** store-build items (the usage-data notice on create user in a store build and absent in a direct build, first launch, data location, export to Downloads, CSV import through the picker, CLI recovery, relay, no update notice, uninstall on Windows removes data).
- [ ] **Step 3: `CLAUDE.md`:** Deployment → Desktop app paragraph: one or two lines on the channel stamp, the two store targets and that the dmg and installer are attached to releases by the desktop workflows (the Development Commands note that desktop builds are never attached to releases must be corrected wherever it appears, including the Makefile comment).
- [ ] **Step 4: Verify** `make go-lint` is not affected (docs only) and the links in the guide resolve to files that exist.
- [ ] **Step 5: Commit** `docs: Store builds of the desktop app`.

---

## After the last task

Push, open the PR as a draft against `main` (mention `@dmtrkzntsv`), run the `agent-review` skill, fix what it finds, wait for CI, then mark it ready. Dispatch `desktop-mac.yml` (`channel: mas`, no upload), `desktop-windows.yml` (`channel: msstore`) and both `direct` channels from the branch once more at the final commit, and report the run links.

## Not in this plan (owner actions, listed in the guide's check-lists)

Creating the App Store Connect app record, the two Mac distribution certificates and the provisioning profile; answering the encryption questions; reserving the Microsoft Store name; listings, screenshots and privacy labels; submitting for review. The Mac submission also waits for PR #513 (deleting a local user).

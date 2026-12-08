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
- Produces (runtime config): key `DESKTOP_CHANNEL`: the channel in desktop mode, `""` in server mode (same pattern as `DESKTOP_EXECUTABLE`).
- Produces (SPA): `desktopChannel(): 'direct' | 'mas' | 'msstore'` and `isStoreBuild(): boolean` in `web/src/lib/config.ts`; `EconumoConfig.DESKTOP_CHANNEL?: string`.
- Produces (make): variable `DESKTOP_CHANNEL` (default empty, a plain assignment like `DESKTOP_ANALYTICS_STAMP`), appended to `DESKTOP_LDFLAGS` as `-X github.com/econumo/econumo/internal/version.Channel=$(DESKTOP_CHANNEL)`.

- [ ] **Step 1: Failing Go tests.** `TestDesktopChannel` in `version_test.go`: stamps `""`, `"direct"`, `"bogus"` → `"direct"`, `StoreBuild()` false; `"mas"` → `"mas"`, true; `"msstore"` → `"msstore"`, true. In `cmd/desktop/datadir_test.go`, `TestDesktopConfig_StoreChannelTurnsUpdateChecksOff`: with `version.Channel = "mas"` (restored by `t.Cleanup`) and `ECONUMO_CHECK_UPDATES=true` set in the test's environment, `desktopConfig(dir, port)` returns `cfg.CheckUpdates == false` and `cfg.DesktopChannel == "mas"`; with the stamp empty, `CheckUpdates == true` and `DesktopChannel == "direct"`. Router test: desktop-mode config document contains `"DESKTOP_CHANNEL":"mas"` when `Cfg.DesktopChannel = "mas"`, and `"DESKTOP_CHANNEL":""` in server mode.
- [ ] **Step 2: Run them, expect FAIL** (`go test ./internal/version ./cmd/desktop ./internal/web/router -run 'Channel|StoreChannel'`).
- [ ] **Step 3: Implement** the version helpers; `desktopConfig` sets `cfg.DesktopChannel = version.DesktopChannel()` and, when `version.StoreBuild()`, `cfg.CheckUpdates = false`; the router key; the Makefile flag.
- [ ] **Step 4: SPA.** Failing vitest in `config.test.ts`: `desktopChannel()` is `'direct'` for a missing, empty or unknown value and echoes `'mas'`/`'msstore'`; `isStoreBuild()` matches. Implement.
- [ ] **Step 5: Run** the Go tests above, `go test ./internal/test/apiparity/ ./internal/test/mcpparity/` (goldens untouched), `pnpm -C web vitest run src/lib/config.test.ts`, `pnpm -C web tsc --noEmit`. All PASS.
- [ ] **Step 6: Commit** `feat: Desktop build channel stamp (direct, mas, msstore)`.

### Task 2: macOS data folder through Foundation

**Files:**
- Create: `cmd/desktop/platform_darwin.go` (`//go:build darwin && cgo`), `cmd/desktop/platform_darwin_test.go`
- Modify: `cmd/desktop/platform_other.go` (build tag becomes `!windows && (!darwin || !cgo)`; move anything darwin+cgo still needs into a file both share if the compiler asks)

**Interfaces:**
- Consumes: nothing.
- Produces: on darwin with cgo, `dataDirBase() (string, error)` returns `NSSearchPathForDirectoriesInDomains(NSApplicationSupportDirectory, NSUserDomainMask, YES)`'s first entry, never reading `$HOME`. Signature unchanged elsewhere.

- [ ] **Step 1: Failing test** (darwin only): `TestDataDirBase_IgnoresHOME`: remember `dataDirBase()`, then `t.Setenv("HOME", t.TempDir())` and unset it in a second subtest; both still return the first value, which ends in `/Library/Application Support`.
- [ ] **Step 2: Implement** with a small cgo call (Foundation is already linked by the shell).
- [ ] **Step 3: Verify** on Linux that the package still builds and tests pass (`go vet ./cmd/desktop/ && go test ./cmd/desktop/`), and cross-vet darwin tags without cgo (`GOOS=darwin CGO_ENABLED=0 go vet ./cmd/desktop/`). The darwin test itself runs in Task 6's macOS job (`go test ./cmd/desktop/` there).
- [ ] **Step 4: Commit** `fix: Desktop data folder on macOS no longer depends on HOME`.

### Task 3: Windows Store build: own data folder, alias path, window class

**Files:**
- Create: `cmd/desktop/packaged_windows.go`, `cmd/desktop/packaged_windows_test.go`
- Modify: `cmd/desktop/platform_windows.go` (`dataDirBase`), `cmd/desktop/shell_windows.go` (`windowClass`), `cmd/desktop/smoke_windows_test.go` (uses the class), `cmd/desktop/datadir.go` (`desktopConfig`'s executable)

**Interfaces:**
- Consumes: `version.DesktopChannel()` (Task 1).
- Produces: `packageFamilyName() (string, bool)` wrapping kernel32 `GetCurrentPackageFamilyName` (false when the process has no package identity; error `APPMODEL_ERROR_NO_PACKAGE` = 15700). `packagedDataBase(localAppData, family string) string` = `<localAppData>\Packages\<family>\LocalState`. `packagedAliasPath(localAppData, family string) string` = `<localAppData>\Microsoft\WindowsApps\<family>\econumo.exe`. `windowClassFor(channel string) string`: `"EconumoStoreWindow"` for `msstore`, else `"EconumoWindow"`. `shownExecutable() (string, error)` (all platforms; non-Windows returns `os.Executable()`): the alias path when packaged, else `os.Executable()`.
- `dataDirBase()` on Windows: when `packageFamilyName()` reports a package, return `packagedDataBase(...)`; otherwise today's behaviour. It keys on package identity, not on the stamp, so the CLI and relay started through the alias agree with the window.

- [ ] **Step 1: Failing tests** (pure functions, run on any OS by keeping them in a file without the windows tag if they need no syscalls, else in the Windows CI job): `packagedDataBase(`C:\Users\u\AppData\Local`, `Econumo.App_abc`)` == `C:\Users\u\AppData\Local\Packages\Econumo.App_abc\LocalState`; `packagedAliasPath` likewise == `...\Microsoft\WindowsApps\Econumo.App_abc\econumo.exe`; `windowClassFor("msstore") == "EconumoStoreWindow"`, `windowClassFor("direct") == windowClassFor("") == "EconumoWindow"`; on an unpackaged test process `packageFamilyName()` returns `("", false)`.
- [ ] **Step 2: Implement**; every use of the `windowClass` constant (class registration, `CreateWindowEx`, the second-launch `FindWindowEx`, the smoke test) goes through `windowClassFor(version.DesktopChannel())`. `desktopConfig` sets `cfg.DesktopExecutable` from `shownExecutable()`.
- [ ] **Step 3: Verify** `GOOS=windows go vet ./cmd/desktop/` and `go test ./cmd/desktop/` on Linux; the Windows job of `go-tests.yml` runs the rest on push.
- [ ] **Step 4: Commit** `feat: Windows Store build keeps its data in its package folder`.

### Task 4: Analytics notice on the create-user screen (store builds)

**Files:**
- Modify: `web/src/features/profiles/CreateProfileForm.tsx`, its test file
- Modify: all eleven `locales/*.json` (key `profiles.create.analytics_notice`)
- Modify: `docs/regression-test-plan.md`

**Interfaces:**
- Consumes: `isStoreBuild()` (Task 1), `isProductAnalyticsEnabled`-style getter already in `web/src/lib/config.ts` (use the existing one for `PRODUCT_ANALYTICS`).
- Produces: nothing for later tasks.

Copy (en, exact): `Econumo shares anonymous usage data to help improve the app. You can turn this off in Settings. <a>Privacy policy</a>`. The link target is the privacy policy URL the registration page's `auth.page.sign_up.privacy.text` already uses; it opens in the default browser (an external link, like every other). Translate for each catalogue in that catalogue's register (see the existing strings: de Sie, nl u, fr vous, pt European).

- [ ] **Step 1: Failing vitest:** with `window.econumoConfig = { APP_MODE: 'desktop', DESKTOP_CHANNEL: 'mas', PRODUCT_ANALYTICS: true }` the form shows the notice with a link whose `href` is the privacy URL; with `DESKTOP_CHANNEL: 'direct'`, or `PRODUCT_ANALYTICS: false`, it does not. The notice appears in both the first-user form and the "Add user" dialog.
- [ ] **Step 2: Implement** (muted helper text under the submit button; no bold; rendered with the `Trans` component or the pattern the registration page uses, not a hand-built string).
- [ ] **Step 3: Run** the form's vitest, `go test ./internal/test/i18ntest/` (key parity across catalogues), `pnpm -C web tsc --noEmit`, `pnpm -C web oxlint`. PASS.
- [ ] **Step 4: Regression plan:** add the store-build items (notice shown on create user in a store build and absent in a direct build).
- [ ] **Step 5: Commit** `feat: Usage-data notice when creating a user in store builds`.

### Task 5: 1024-pixel app icon

**Files:**
- Create: `deploy/desktop/icon-1024.png`
- Modify: `Makefile` (`DESKTOP_ICON` for the Mac iconset: use the 1024 source and add the `512@2x` entry)

- [ ] **Step 1:** Find the vector source of `web/public/icons/android-chrome-512x512.png` (look in `web/public/icons/`, `web/public/`, `web/src/assets/`). Render it at 1024x1024 with the pre-installed Chromium (Playwright) to `deploy/desktop/icon-1024.png`, then downscale to 512 and compare with the existing PNG by eye (Read both images). **If no vector source reproduces the 512 icon, stop and report `NEEDS_CONTEXT`: the owner must supply the artwork. Do not upscale the 512 PNG.**
- [ ] **Step 2:** In the Makefile's iconset loop, source from the 1024 file and emit `icon_512x512@2x.png`; the Windows `.ico` keeps its current source.
- [ ] **Step 3: Verify** `sips`-free part locally: `file deploy/desktop/icon-1024.png` reports `1024 x 1024`. The iconset itself is exercised by Task 6's macOS job.
- [ ] **Step 4: Commit** `chore: 1024-pixel desktop icon for the Mac App Store`.

### Task 6: Mac App Store build and its CI job

**Files:**
- Create: `deploy/desktop/macos/Econumo.mas.entitlements`, `deploy/desktop/macos/sandbox-smoke.sh`
- Modify: `deploy/desktop/macos/Info.plist` (bundle id becomes a `__BUNDLE_ID__` placeholder; `CFBundleVersion` a `__BUILD__` placeholder), `Makefile`, `.github/workflows/desktop-mac.yml`

**Interfaces:**
- Consumes: `DESKTOP_CHANNEL` (Task 1), the 1024 icon (Task 5), Task 2's data folder.
- Produces: `make desktop-mac DESKTOP_CHANNEL=mas` builds the bundle with id `com.econumo.desktop.mas`, channel `mas`, analytics stamp as passed, still ad-hoc signed. `make desktop-mac-sandbox` re-signs that bundle ad hoc with the sandbox entitlements (no profile keys) for the smoke test. `make desktop-mac-store` (needs `MAS_APP_IDENTITY`, `MAS_INSTALLER_IDENTITY`, `MAS_PROFILE_PATH`, `MAS_TEAM_ID`): embeds the profile as `Contents/embedded.provisionprofile`, signs with the entitlements plus `com.apple.application-identifier` = `<team>.com.econumo.desktop.mas` and `com.apple.developer.team-identifier`, verifies both slices (`codesign --verify --deep --strict`, `lipo -archs`), and writes `dist/desktop/Econumo-$(DESKTOP_VERSION).pkg` with `productbuild --component … /Applications --sign "$$MAS_INSTALLER_IDENTITY"`. `DESKTOP_BUILD` (default: UTC `date +%Y%m%d%H%M`) fills `__BUILD__`; the direct build keeps today's `CFBundleVersion` value.
- Workflow input `channel` (`direct` default | `mas`).

- [ ] **Step 1: Smoke script first** (it is the failing test): adapt `deploy/desktop/spike/mac.sh` into `sandbox-smoke.sh` that FAILS (non-zero) unless: the `listening` file appears under `~/Library/Containers/com.econumo.desktop.mas/Data/Library/Application Support/Econumo` within 120 s; `~/Library/Application Support/Econumo` does not exist afterwards; `/health` answers 200; `Econumo version` exits 0; `user:create` then `user:change-password` exit 0 and the container database has exactly that one user; a second launch prints `Econumo is already running`; the relay's reply to a `ping` with a fake token contains `rejected the token` both with the normal environment and under `env -i ECONUMO_TOKEN=…` (Review Focus 2); after quit, `listening` is gone and the relay says `not running`. It prints sandbox denials but does not fail on them.
- [ ] **Step 2: Makefile targets** as in Interfaces. `desktop-mac` with `DESKTOP_CHANNEL=mas` must not change what the default invocation produces (diff the two Info.plists: only bundle id and build number differ).
- [ ] **Step 3: Workflow.** `channel: mas` runs: `go test ./cmd/desktop/` (Task 2's darwin test), `make desktop-mac DESKTOP_CHANNEL=mas DESKTOP_ANALYTICS_STAMP=on`, `make desktop-mac-sandbox`, `sandbox-smoke.sh`, then, only when the secrets `MAS_CERTIFICATES_P12` (both certificates), `MAS_CERTIFICATES_PASSWORD`, `MAS_PROVISIONING_PROFILE` (base64) and `MAS_TEAM_ID` are set, a throwaway keychain (same pattern as the existing step), `make desktop-mac-store`, artifact `econumo-macos-pkg`, and upload with `xcrun altool --upload-package … --type macos --apiKey/--apiIssuer` using the existing `ASC_*` secrets when input `upload` is true. Missing store secrets = the job ends green after the smoke with a notice (the build can be proven before the owner creates the certificates). The `mas` path sits in its own concurrency group `desktop-mac-store` (no cancel) so uploads never overlap. `channel: direct` is byte-for-byte today's job.
- [ ] **Step 4: Verify in CI.** Temporarily add a `push` trigger for this branch that runs the `mas` path without upload; push; the smoke must pass on the macOS runner. Fix until green. **Remove the temporary trigger before the task's final commit** and say so in the report.
- [ ] **Step 5: Commit** `feat: Mac App Store build of the desktop app (sandboxed, pkg, CI)`.

### Task 7: Microsoft Store package and its CI job

**Files:**
- Create: `deploy/desktop/windows/AppxManifest.xml` (template), `deploy/desktop/windows/msix.ps1`, `deploy/desktop/windows/msix-smoke.ps1`
- Modify: `deploy/desktop/windows/mkico` (or a sibling Go tool) to also write the three PNG logos, `Makefile`, `.github/workflows/desktop-windows.yml`

**Interfaces:**
- Consumes: `DESKTOP_CHANNEL` (Task 1), Task 3.
- Produces: `make desktop-windows-exe DESKTOP_CHANNEL=msstore` builds only `dist/desktop/windows/Econumo.exe` plus `dist/desktop/windows/msix-assets/{StoreLogo,Square150x150Logo,Square44x44Logo}.png` (the existing `desktop-windows` target is refactored to depend on the exe step; its output for the default channel is unchanged). `msix.ps1 -Exe <path> -Assets <dir> -Version X.Y.Z.0 -IdentityName <n> -Publisher <CN=…> -PublisherDisplayName <n> -Out <file.msix>` fills the manifest placeholders (`__IDENTITY_NAME__`, `__PUBLISHER__`, `__PUBLISHER_DISPLAY_NAME__`, `__VERSION__`) and runs `makeappx pack`. Workflow input `channel` (`direct` default | `msstore`); repository variables `MSSTORE_IDENTITY_NAME`, `MSSTORE_PUBLISHER`, `MSSTORE_PUBLISHER_DISPLAY_NAME` (defaults `Econumo.Dev`, `CN=EconumoDev`, `Econumo` so the job runs before the name is reserved).
- The manifest is the spike's (`deploy/desktop/spike/AppxManifest.xml`) with those placeholders, `uap:VisualElements` `Description` "Personal budgeting on this computer", and both `en-us` plus the app's other ten languages as `Resource` entries.

- [ ] **Step 1: Smoke script first:** adapt the spike's `windows.ps1` into `msix-smoke.ps1` that signs a COPY of the package with a throwaway certificate whose subject equals the publisher, trusts it in `Cert:\LocalMachine\TrustedPeople`, installs it, and THROWS unless, in each of two scenarios ("clean", and "beside-direct" where `%LOCALAPPDATA%\Econumo\marker.txt` exists first): `listening` appears under `%LOCALAPPDATA%\Packages\<family>\LocalState\Econumo`; `%LOCALAPPDATA%\Econumo` holds no `econumo.sqlite` (and in "beside-direct" still holds only `marker.txt`) (Review Focus 1); `/health` is 200 from plain `Invoke-WebRequest`; through the per-package alias path `version` matches `^econumo desktop ` both piped and redirected to a file, `user:create` and `user:change-password` exit 0, the relay's `ping` reply contains `rejected the token`; a second launch exits 0 within 15 s; closing the window quits and removes `listening`; installing a second package version keeps `econumo.sqlite`; `Remove-AppxPackage` removes the package folder. Also run the existing `TestSmoke_*` with `ECONUMO_SMOKE_EXE` set to the alias path.
- [ ] **Step 2: Build pieces** (`desktop-windows-exe`, logos, `msix.ps1`).
- [ ] **Step 3: Workflow.** `channel: msstore`: Linux job builds the exe and assets (`DESKTOP_CHANNEL=msstore DESKTOP_ANALYTICS_STAMP=on`), Windows job runs `msix.ps1`, uploads the UNSIGNED `.msix` as artifact `econumo-windows-msix` (this is the file for Partner Center), then runs `msix-smoke.ps1`. `channel: direct` is today's job unchanged.
- [ ] **Step 4: Verify in CI** with a temporary `push` trigger on this branch for the `msstore` path; fix until green; **remove the trigger before the final commit**.
- [ ] **Step 5: Commit** `feat: Microsoft Store package of the desktop app (MSIX, CI smoke)`.

### Task 8: Direct downloads on GitHub releases

**Files:**
- Modify: `.github/workflows/desktop-mac.yml`, `.github/workflows/desktop-windows.yml`, `.github/workflows/publish-release.yml`
- Create: `.github/scripts/upload-release-asset.sh`, `.github/scripts/upload-release-asset_test.sh` (or a `bats`-free shell test run by an existing CI job that already runs shell tests; if none exists, a Go test under `internal/test/` that executes the script with a fake `gh` on `PATH`)

**Interfaces:**
- Produces: both desktop workflows gain input `release_tag` (empty default). When set (must match `^v[0-9]+\.[0-9]+\.[0-9]+$`, validated through an env var, never interpolated into a script): check out that tag, build the `direct` channel with `DESKTOP_VERSION=<tag>`, then `upload-release-asset.sh <tag> <file>`.
- `upload-release-asset.sh <tag> <file>`: exits 0 without uploading when the release already has an asset of that name; otherwise `gh release upload <tag> <file>` WITHOUT `--clobber`. Non-zero if the release does not exist.
- `publish-release.yml`: a final job `desktop-assets` (`needs` the job that publishes the release, `permissions: actions: write`, `continue-on-error: true`) runs `gh workflow run desktop-mac.yml --ref <branch> -f release_tag=<tag>` and the same for Windows. Nothing `needs` it, so the release, R2 and the edge re-dispatch are unaffected by its result. The workflows with `release_tag` need `contents: write` for that path only (job-level permission).

- [ ] **Step 1: Failing test for the script** with a fake `gh` that records its arguments: asset already listed → no `upload` call, exit 0; not listed → exactly one `upload` call with no `--clobber`; `gh release view` failing → non-zero (Review Focus 5).
- [ ] **Step 2: Implement** the script and the workflow changes. Asset names: `Econumo-<tag>.dmg`, `Econumo-Setup-<tag>.exe`.
- [ ] **Step 3: Verify** the script test passes; `actionlint` on the three workflows if available (`go run github.com/rhysd/actionlint/cmd/actionlint@latest`), otherwise read each `if:`/`needs:` chain once more and state in the report that no real release was cut to test it.
- [ ] **Step 4: Commit** `feat: Attach the desktop downloads to GitHub releases`.

### Task 9: Guide, regression plan, repository guidelines

**Files:**
- Modify: `docs/desktop.md`, `docs/regression-test-plan.md`, `CLAUDE.md`

- [ ] **Step 1: `docs/desktop.md`** gains "Store builds": the channel stamp; Mac (entitlements table with a reason per entitlement, the container data path, the make targets and the secrets/variables each needs, `channel: mas`, that the dmg and the store app cannot both sit in `/Applications`, moving data from the dmg version: quit both, `sqlite3 <old>/econumo.sqlite "VACUUM INTO '<new>/econumo.sqlite'"`); Windows (the package, its data under `Packages\<family>\LocalState\Econumo`, **uninstalling removes the data**, the alias path for Terminal and Claude Desktop, the repository variables, `channel: msstore`, moving data the same way); updates per channel; release assets; a submission check-list for each store (review notes text: the loopback listener and why, an offline walkthrough, the local email, optional bank connection, the usage-data notice; privacy label fields; Apple's encryption questions before the first upload; reserving the Microsoft name and copying the identity values into the repository variables; the `runFullTrust` justification; the WebView2 line at the top of the Microsoft listing). Update "Entitlements", "Updating" and "The data folder" where they now differ per channel.
- [ ] **Step 2: Regression plan:** store-build items (first launch, data location, export to Downloads, CSV import through the picker, CLI recovery, relay, no update notice, uninstall on Windows removes data).
- [ ] **Step 3: `CLAUDE.md`:** Deployment → Desktop app paragraph: one or two lines on the channel stamp, the two store targets and that the dmg and installer are attached to releases by the desktop workflows (the Development Commands note that desktop builds are never attached to releases must be corrected wherever it appears, including the Makefile comment).
- [ ] **Step 4: Verify** `make go-lint` is not affected (docs only) and the links in the guide resolve to files that exist.
- [ ] **Step 5: Commit** `docs: Store builds of the desktop app`.

---

## After the last task

Push, open the PR as a draft against `main` (mention `@dmtrkzntsv`), run the `agent-review` skill, fix what it finds, wait for CI, then mark it ready. Dispatch `desktop-mac.yml` (`channel: mas`, no upload) and `desktop-windows.yml` (`channel: msstore`) from the branch once more after the temporary triggers are gone, and report both run links.

## Not in this plan (owner actions, listed in the guide's check-lists)

Creating the App Store Connect app record, the two Mac distribution certificates and the provisioning profile; answering the encryption questions; reserving the Microsoft Store name; listings, screenshots and privacy labels; submitting for review. The Mac submission also waits for PR #513 (deleting a local user).

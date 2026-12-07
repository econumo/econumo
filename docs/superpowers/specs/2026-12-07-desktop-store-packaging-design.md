# Desktop apps in the Mac App Store and the Microsoft Store (step 1: local only)

Status: draft, 2026-12-07. Not approved.

## Intent

The desktop apps (macOS, Windows) exist only as workflow-run artifacts. The owner wants them
in the Mac App Store and the Microsoft Store, one app per store, where a user later chooses
on first launch between a budget on this computer and Econumo Cloud.

That goal is three projects, agreed in this order:

1. **Store packaging, local only (this document).** The app as it is today, accepted by both
   stores. It proves the store side before anything depends on it.
2. **Native chooser and cloud window.** A first-run choice in the native shell: "On this
   computer" starts today's local server; "Econumo Cloud" navigates the window to
   `app.econumo.com` as it is (top-level, pinned to that origin, not an iframe). A menu item
   switches later. Provider sign-in goes through the system browser.
3. **Apple payments.** In-app purchase as a second provider in the billing service, a bridge
   from the hosted billing page to the shell's purchase sheet, then the Mac store update that
   turns the cloud choice on. Windows and the direct download may turn it on after step 2
   (Microsoft allows the existing checkout).

Steps 2 and 3 get their own designs. Nothing here may make them harder.

## Goals

- A Mac App Store build of `cmd/desktop`: sandboxed, signed for distribution, uploaded to
  App Store Connect from CI, free.
- A Microsoft Store listing that installs the existing NSIS installer, signed, from an
  immutable versioned URL.
- The direct downloads (notarized dmg, installer) keep working exactly as today.
- Every local feature works in the store builds: users, budgets, imports from files, CSV
  export, backups, the CLI, the MCP relay for local AI apps.

## Non-goals

- The chooser, any cloud mode, in-app purchase, the paid lifetime option (steps 2 and 3).
- MSIX. Revisit only if a trusted signing certificate cannot be had (see Approaches).
- An import wizard from the direct Mac build into the store build. The dmg was never
  published (run artifacts only), so the people affected are testers; the guide documents
  the manual copy.
- Auto-update for the direct builds (Sparkle and the like).
- Store listing copy, screenshots and pricing text: prepared with the owner at submission
  time, not code.

## Anti-goals

- A fork of the shell or the server per store. One `cmd/desktop`; a store build differs by
  build-time settings (bundle id, entitlements, a channel stamp) and what they switch.
- Any change to server mode, the wire contract or goldens.
- A store build that updates itself, shows a licence screen or asks for a key (Apple 2.4.5).
- Losing the CLI recovery or the MCP relay in a store build without a replacement.

## Constraints (store rules)

Read on 2026-12-07 from Apple's App Review Guidelines (last updated 2026-10-16) and
Microsoft Store Policies 7.20 (effective 2026-10-22).

- Apple 2.4.5: Mac App Store apps must be sandboxed (i), packaged with Apple's tooling and no
  third-party installer (ii), must not download code that changes the app (iv), must not
  require licence keys (vi), and must update only through the store (vii).
- Apple 5.1.1(v): an app that supports account creation must offer account deletion in the
  app. Whether local users count is a reviewer's call; see Decisions 6.
- Microsoft 10.2.9 (EXE/MSI by download URL): the installer and every PE file in it are
  signed with a certificate chaining to the Microsoft Trusted Root Program; the URL is
  versioned and its binary never changes; the install is silent (a UAC prompt is allowed);
  the installer is standalone, not a downloader. 10.2.7: clean uninstall. 10.5.1: a privacy
  policy.
- Microsoft 10.8.3: a product that requires financial account information for its primary
  function must come from a company account. Econumo does not require it (bank import is
  optional and off in desktop mode except SimpleFIN).
- Not confirmed from the text: that App Review accepts `network.server` for a loopback-only
  listener without friction. One developer reported a rejection when the reviewer could not
  see the listener used; here every screen uses it, and the review notes say so.

## Approaches

**Mac: how the store build relates to the direct build**

- **A. Second flavour of the same app, own bundle id. CHOSEN.** `make desktop-mac-store`
  builds the same binary with a store channel stamp, sandbox entitlements and
  `com.econumo.desktop.mas` (my call on the id), signs it for distribution and wraps it in a
  signed `.pkg`. Both flavours can be installed side by side; their data is separate
  (container vs `~/Library/Application Support`). Cost: two signing paths in CI.
- **B. One sandboxed app for both channels.** The dmg becomes sandboxed too, one data
  location. Rejected: it gives up the unsandboxed direct build for no user benefit, and
  Developer ID and App Store builds still need different signatures and profiles.
- **C. Replace the loopback listener with an in-process scheme handler for the store.**
  Removes the `network.server` entitlement. Rejected: it forks the transport (the desktop
  spec's approach A, already rejected for maintainability) and the MCP relay still needs a
  listener.

**Windows: what is submitted**

- **A. The existing NSIS installer, signed, submitted as an EXE app. CHOSEN.** Keeps today's
  install path, data folder, lock, CLI and relay, and the CI smoke tests. Costs: a trusted
  certificate (the build is unsigned today), signing the generated uninstaller as well, and
  hosting immutable installers. The Store does not push updates for this kind of app; the
  in-app update notice does, as today.
- **B. Full-trust MSIX.** The Store signs and updates it. Costs: a manifest, a data move
  into the package's storage, loopback and WebView2 behaviour to re-prove when packaged, and
  a new way for Claude Desktop and Terminal to find the exe (the install path is versioned).
  With CI and one throwaway VM as the only test bench, too much new risk. It is the fallback
  if no certificate can be had.

## Decisions

### 1. Channel stamp

A new build-time value, `version.Channel` (`direct` default, `mas`, `msstore`), stamped with
`-X` like `version.Analytics`, served to the SPA as `DESKTOP_CHANNEL` in the runtime config.
It is the only thing code may branch on. Uses in this step:

- `mas`: the "Econumo <version> is out" notice is hidden (the store updates the app; the
  notice would point at a dmg and could appear before the store has the version).
- `msstore` and `direct`: the notice stays, as today.
- Step 2 and 3 read the same value (which choices and which checkout to offer).

### 2. Mac store build

- **Entitlements** (`deploy/desktop/macos/Econumo.mas.entitlements`):
  `com.apple.security.app-sandbox`, `com.apple.security.network.server` (the loopback
  listener), `com.apple.security.network.client` (the web view reaching it; SimpleFIN and
  exchange-rate requests), `com.apple.security.files.user-selected.read-write` (file
  pickers), `com.apple.security.files.downloads.read-write` (exports are saved to Downloads
  by `freeDownloadURL` today), plus the `application-identifier` and team id the
  provisioning profile requires. `docs/desktop.md`'s entitlement table lists each with its
  reason.
- **Data folder.** No code change is expected: in the sandbox `$HOME` is the container, so
  `os.UserConfigDir()` resolves to
  `~/Library/Containers/com.econumo.desktop.mas/Data/Library/Application Support/Econumo`
  with the same files (`econumo.sqlite`, `port`, `listening`, `econumo.lock`, `logs/`,
  `backups/`). Spike 1 confirms it.
- **CLI and MCP relay.** The binary carries its sandbox in its signature, so
  `/Applications/Econumo.app/Contents/MacOS/Econumo user:change-password …` from Terminal
  and `Econumo mcp` started by Claude Desktop are expected to run sandboxed against the same
  container. This is expected, not proven; spike 1 decides. If it fails, the fallback is
  decision 7.
- **Info.plist.** The store flavour sets the bundle id, `ITSAppUsesNonExemptEncryption` =
  false (standard TLS and password hashing only), and keeps the finance category and the
  macOS 13.0 floor. `NSAllowsLocalNetworking` stays.
- **Signing and packaging.** App signed with an Apple Distribution certificate and an
  embedded Mac App Store provisioning profile; `productbuild` wraps it in a `.pkg` signed
  with a Mac Installer Distribution certificate. No notarization (the store does its own
  checks). Credentials only from environment variables and secrets, as today.
- **Upload.** `desktop-mac.yml` gains an input `channel` (`direct` | `mas`). `mas` builds
  the pkg and uploads it to App Store Connect with the existing API key
  (`ASC_KEY_ID`, `ASC_ISSUER_ID`, `ASC_KEY_P8`). Submitting for review stays a manual step
  in App Store Connect.
- **Versions.** A store build is always a released version (`vX.Y.Z`), never an edge stamp;
  the bundle build number is the workflow run number so a rejected build can be replaced.

### 3. Windows store submission

- **Signing.** `WINDOWS_SIGN_CMD` already signs `Econumo.exe` and the installer. The
  uninstaller NSIS generates is a PE file too and is unsigned today: the build produces it in
  a first pass, signs it, and packs the signed file. A CI check fails the build when any PE
  in the installed tree or the installer lacks a valid signature (run on the Windows smoke
  job when the build is signed).
- **Certificate.** The owner's choice between the candidates already on the table (Azure
  Trusted Signing, SignPath). The design needs only that it chains to the Microsoft Trusted
  Root Program and can be driven from CI through `WINDOWS_SIGN_CMD`.
- **Hosting.** The signed installer is attached to the GitHub release as
  `Econumo-Setup-vX.Y.Z.exe`; that asset URL is the versioned, immutable package URL given
  to Partner Center. This reverses "desktop builds are never attached to releases" for the
  Windows installer (and, for symmetry and the update notice's link, the dmg): 
  `publish-release.yml` builds and attaches both for a release from `main`.
- **Silent and offline.** `/S` exists. The installer downloads nothing. A PC without the
  WebView2 Runtime keeps today's behaviour (a message and Microsoft's page at launch); spike
  2 checks that certification accepts it, and the fallback is packing Microsoft's standalone
  runtime installer.
- **Channel.** The Store installs the same file a direct download does, so there is one
  Windows artifact and its channel stays `direct`. `msstore` is reserved for the day the
  two must differ.

### 4. Analytics in store builds

The Mac CI build is an official build and sends product analytics (hashed user id, per-user
opt-out). In the store that must be declared on the privacy label. Open question for the
owner (see below); the build flag already exists, so either answer is one line.

### 5. Guide and regression plan

`docs/desktop.md` gains "Store builds": the entitlements table, the container data path,
the manual move from a direct install (quit both, copy `econumo.sqlite`), the CLI paths, how
updates arrive per channel, and the submission check-list (review notes text explaining the
loopback listener and the offline walkthrough). `docs/regression-test-plan.md` gets the
store-build items (first launch, export to Downloads, file import, relay, CLI recovery,
update notice absent on `mas`).

### 6. Deleting a local user

The store build should let a person remove a user and its data from inside the app, so a
reviewer applying 5.1.1(v) to local users has nothing to object to. PR #513 already carries
this for desktop mode (password, then an immediate wipe). The Mac submission waits for #513
to merge; this design adds nothing of its own.

### 7. Fallback if spike 1 fails

If the CLI or the relay cannot reach the container from outside the app:

- recovery moves into the app: the user list offers "Forgot password" behind a macOS
  authentication prompt (the Mac's own password or Touch ID), calling the same
  credential-reclaim use case as `user:change-password`, in the `mas` channel only;
- "Connect an AI app" in the `mas` channel offers only the loopback MCP URL with a personal
  token, and hides the Claude Desktop stdio recipe.

This would be designed in detail only if needed.

## Spikes (before the plan)

1. **Mac sandbox, on the owner's Mac.** Build with the sandbox entitlements, ad-hoc signed.
   Check: the window loads; the data lands in the container; a second launch is refused by
   the lock; export saves to Downloads; a CSV import opens through the picker;
   `Econumo user:change-password` from Terminal changes the password in the same database;
   Claude Desktop's `Econumo mcp` reaches the running app.
2. **Windows signed installer, in CI plus the throwaway VM.** With a test certificate first:
   every PE signed including the uninstaller; silent install on a clean Windows with the
   WebView2 Runtime removed; upgrade over a running relay.

## Left to the builder

- The exact make variables and workflow steps for the two Mac signing paths.
- How the uninstaller is extracted for signing (NSIS's two-pass idiom).
- Where the channel reaches the SPA's update notice.
- Test names and the signature check's implementation.

## Open questions for the owner

1. Is the Apple developer account an organisation or an individual, and the Microsoft
   Partner Center account a company or an individual? (Finance apps get extra scrutiny from
   individual accounts in both stores.)
2. Analytics in the Mac store build: on, declared on the privacy label, or off for the first
   release?
3. Which Windows signing certificate?
4. Is attaching the installer and the dmg to GitHub releases acceptable now?

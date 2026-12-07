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
  signed `.pkg`. Their data is separate (container vs `~/Library/Application Support`).
  Both are named `Econumo.app`, so only one can sit in `/Applications`: the store listing
  keeps the plain name, and the guide tells a tester with the direct build to remove or
  rename it first (the dmg was never published). Cost: two signing paths in CI.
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

- `mas`: the shell builds its config with update checks off (`cfg.CheckUpdates`), so the
  app neither polls for releases nor shows the "Econumo <version> is out" notice (the store
  updates the app; the notice would point at a dmg and could appear before the store has
  the version).
- `msstore` and `direct`: the notice stays, as today. It opens the release notes; the user
  installs the signed update by hand, and each new installer URL is submitted to Partner
  Center.
- Channel policy is decided in the shell and the local server, never by a remote page: in
  step 2 the hosted SPA cannot read the loopback config, so steps 2 and 3 pass what the
  hosted page needs through an origin-checked native bridge. The per-launch key never
  leaves loopback.

### 2. Mac store build

- **Entitlements** (`deploy/desktop/macos/Econumo.mas.entitlements`):
  `com.apple.security.app-sandbox`, `com.apple.security.network.server` (the loopback
  listener), `com.apple.security.network.client` (the web view reaching it; SimpleFIN and
  exchange-rate requests), `com.apple.security.files.user-selected.read-only` (the import
  file picker), `com.apple.security.files.downloads.read-write` (exports are saved to
  Downloads by `freeDownloadURL` today), plus `com.apple.application-identifier` and
  `com.apple.developer.team-identifier` matching the provisioning profile. No
  `com.apple.security.cs.*` exception and no keychain group are expected. A refused write
  to Downloads is shown in the window, not swallowed. `docs/desktop.md`'s entitlement table
  lists each with its reason.
- **Data folder.** On macOS `dataDirBase` stops using `os.UserConfigDir()` (it reads
  `$HOME`, which a shell may hand to the CLI or the relay unchanged) and asks Foundation for
  the Application Support directory, which is container-aware. The direct build gets the
  same path as today; the store build gets
  `~/Library/Containers/com.econumo.desktop.mas/Data/Library/Application Support/Econumo`
  with the same files (`econumo.sqlite`, `port`, `listening`, `econumo.lock`, `logs/`,
  `backups/`). The window, the CLI and the relay all resolve it this way. The recovery and
  Claude Desktop commands the app shows come from its own installed path
  (`DESKTOP_EXECUTABLE`), so they always name the build that is running; the guide says to
  copy them again after moving the app or switching builds.
- **CLI and MCP relay.** The binary carries its sandbox in its signature, so
  `/Applications/Econumo.app/Contents/MacOS/Econumo user:change-password …` from Terminal
  and `Econumo mcp` started by Claude Desktop are expected to run sandboxed against the same
  container. This is expected, not proven; spike 1 decides. If it fails, the fallback is
  decision 7.
- **Info.plist.** The store flavour sets the bundle id and keeps the finance category and
  the macOS 13.0 floor (both Mach-O slices are checked for it). `NSAllowsLocalNetworking`
  stays. `ITSAppUsesNonExemptEncryption` is set only after the owner has answered Apple's
  encryption questions in App Store Connect (the binary carries Go TLS and AES; SimpleFIN
  uses WebCrypto AES-GCM), with the value those answers give.
- **Icon.** The store needs a 1024-pixel icon; the build's iconset stops at 512 today.
- **Signing and packaging.** The explicit bundle id is registered first. The profile is
  embedded as `Contents/embedded.provisionprofile`, then the merged universal executable
  and the bundle are signed with the Apple Distribution certificate (both slices verified);
  `productbuild --component … /Applications` wraps it in a `.pkg` signed with the Mac
  Installer Distribution certificate. No notarization (that stays with the dmg).
  Credentials only from environment variables and secrets, as today.
- **Upload.** `desktop-mac.yml` gains an input `channel` (`direct` | `mas`). `mas` builds
  the pkg and uploads it to App Store Connect (Transporter or `altool`, whichever the
  builder proves in CI) with an App Store Connect API key that is allowed to upload.
  Submitting for review stays a manual step in App Store Connect.
- **Versions.** A store build is always a released version (`vX.Y.Z`), never an edge stamp.
  The bundle build number must grow with every upload, across versions and across re-runs
  of one workflow run, so it is derived from the upload time, not the run number, and the
  `mas` job runs one at a time (a workflow concurrency group) so two uploads cannot
  overtake each other.

### 3. Windows store submission

- **Signing.** `WINDOWS_SIGN_CMD` already signs `Econumo.exe` and the installer. Policy
  10.2.9 covers every PE in the package, which today leaves two kinds unsigned: the
  uninstaller NSIS generates, and the plug-in DLLs the installer carries and unpacks while
  it runs. Both are signed before they are packed. A release build fails when signing is
  not configured, and a CI check on the Windows job fails when `Econumo.exe`, the
  uninstaller, any plug-in DLL or the installer lacks a valid timestamped signature.
- **Certificate.** The owner's choice between the candidates already on the table (Azure
  Trusted Signing, SignPath). The design needs only that it chains to the Microsoft Trusted
  Root Program and can be driven from CI through `WINDOWS_SIGN_CMD`.
- **Hosting.** The signed installer is attached to the GitHub release as
  `Econumo-Setup-vX.Y.Z.exe`; that tag-specific asset URL is the versioned package URL
  given to Partner Center. Its bytes never change: the asset is uploaded once, never
  overwritten, and a re-signed or rebuilt installer is a new version with a new URL. This
  reverses "desktop builds are never attached to releases" for the installer and the dmg.
  The desktop builds are NOT part of `publish-release.yml`'s critical path: the release,
  the Linux assets, R2 and the edge re-dispatch finish as today, and the desktop workflows
  then run (dispatched for the exact tag, from `main` or a `release/*` branch) and add
  their assets once. A failed desktop build never holds back or breaks a release. This
  relies on GitHub releases staying editable after publishing, as they are today (the
  workflow already uploads the Linux assets after publishing). If immutable releases are
  ever switched on for the repository, the desktop files move to their own write-once
  HTTPS location instead.
- **Silent and offline.** `/S` exists (it is the installer parameter entered in Partner
  Center, with EXE, x64 and the languages). The install stays per-user with its
  uninstall entry and a quiet uninstall command; the exit codes for success and for "close
  Econumo and the AI app first" are listed for Partner Center. The installer downloads
  nothing. A PC without the WebView2 Runtime keeps today's behaviour (a message and
  Microsoft's page at launch), and the listing says at its top that the runtime is needed
  (policy 10.2.4). Packing Microsoft's standalone runtime installer is the fallback if
  certification objects; spike 2 finds out.
- **Channel.** The Store installs the same file a direct download does, so there is one
  Windows artifact and its channel stays `direct`. `msstore` is reserved for the day the
  two must differ.

### 4. Analytics in store builds

The Mac CI build is an official build and sends product analytics (hashed user id, on by
default with a per-user opt-out). Apple 5.1.1(ii) asks for consent before collecting even
anonymous usage data, so a store build either sends nothing or asks first. My call: the
`mas` build is stamped with analytics off for the first release; analytics there later
needs a consent prompt that can be withdrawn. The owner may overrule (question 2). The
privacy label is filled in only after checking everything else the build can send: the
feedback form posts its text and an optional email on its own, and SimpleFIN talks to the
user's bridge. The privacy policy is linked in the listing and reachable in the app. The
review notes give an offline walkthrough with sample data and explain why a local user has
an email and that a bank connection is optional.

### 5. Guide and regression plan

`docs/desktop.md` gains "Store builds": the entitlements table, the container data path,
the manual move from a direct install (quit both, then copy a fresh snapshot of the
database made with `VACUUM INTO`, not the bare file, so nothing still in the write-ahead log
is lost), the CLI paths, how
updates arrive per channel, and the submission check-list (review notes text explaining the
loopback listener and the offline walkthrough). `docs/regression-test-plan.md` gets the
store-build items (first launch, export to Downloads, file import, relay, CLI recovery,
update notice absent on `mas`).

### 6. Deleting a local user

The store build should let a person remove a user and its data from inside the app, so a
reviewer applying 5.1.1(v) to local users has nothing to object to. PR #513 already carries
this for desktop mode (password, then an immediate wipe). The Mac submission waits for #513
to merge and the submitted release tag must contain it; this design adds nothing of its own.
Two points are handed to #513 rather than solved here: the seven startup backups still hold
a deleted user's data until they rotate out (the deletion screen should say so), and
deleting must be possible without exporting first. The check-list tests deletion with and
without a password, of the last user, with Downloads refused, and what a shared budget's
other user keeps.

### 7. Fallback if spike 1 fails

If the CLI or the relay cannot reach the container from outside the app, each failure is
handled on its own:

- if the CLI fails, recovery moves into the app: the user list offers "Forgot password" behind a macOS
  authentication prompt (the Mac's own password or Touch ID), calling the same
  credential-reclaim use case as `user:change-password`, in the `mas` channel only;
- if the relay fails, Claude Desktop loses its connection in the `mas` build (a loopback URL does not help it: its connectors
  call from Anthropic's cloud), and the goal "every local feature works" is reduced for
  that build only with the owner's explicit agreement (it is an exception to this
  document's goal and anti-goal).

This would be designed in detail only if needed, including which users the Mac's owner may
reset and the same route for `user:change-email`.

## Spikes (before the plan)

1. **Mac sandbox, on the owner's Mac.** Build with the sandbox entitlements, ad-hoc signed
   first (from a tag that contains `cmd/desktop`), then once as a TestFlight build, with a
   renamed direct copy also installed to prove its database is left alone. Check: the window loads; the data lands in the
   container; sign-in and cached data survive a restart; a second launch is refused by the
   lock; the startup backup and the log are written; an external link opens the browser;
   export saves to Downloads; a CSV import opens through the picker;
   `Econumo user:change-password` from Terminal changes the password in the same database;
   Claude Desktop's `Econumo mcp` makes an authenticated tool call against the running app.
2. **Windows signed installer, in CI plus the throwaway VM.** With a test certificate first:
   every PE signed including the uninstaller and the plug-in DLLs; silent install and
   silent uninstall on a clean Windows with the WebView2 Runtime removed; a launch there
   shows the message, opens Microsoft's page and exits; a refused upgrade over a running
   relay, then a successful one after closing it.

## Left to the builder

- The exact make variables and workflow steps for the two Mac signing paths.
- How the uninstaller is extracted for signing (NSIS's two-pass idiom).
- Where the channel reaches the SPA's update notice.
- Test names and the signature check's implementation.

## Open questions for the owner

1. Is the Apple developer account an organisation or an individual, and the Microsoft
   Partner Center account a company or an individual? (Finance apps get extra scrutiny from
   individual accounts in both stores.)
2. Analytics in the Mac store build: off for the first release (my call), or an opt-in
   prompt before anything is sent?
3. Which Windows signing certificate?
4. Is attaching the installer and the dmg to GitHub releases acceptable now?

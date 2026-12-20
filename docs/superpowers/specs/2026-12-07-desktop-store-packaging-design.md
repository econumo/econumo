# Desktop apps in the Mac App Store and the Microsoft Store (step 1: local only)

Status: approved by the owner, 2026-12-08.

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
- A Microsoft Store build of the same `Econumo.exe`, packaged as MSIX, which the Store
  signs and updates, free.
- The direct downloads (notarized dmg, installer) keep working exactly as today.
- Every local feature works in the store builds: users, budgets, imports from files, CSV
  export, backups, the CLI, the MCP relay for local AI apps.

## Non-goals

- The chooser, any cloud mode, in-app purchase, the paid lifetime option (steps 2 and 3).
- A code-signing certificate for the direct Windows installer. It stays unsigned for now
  (SmartScreen warning); applying to the SignPath Foundation (free for open-source
  projects, publisher shown as the Foundation) is a follow-up that blocks nothing here.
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
- Microsoft: an MSIX submitted to the Store needs no certificate of ours; the Store signs it
  after certification and delivers updates. An EXE/MSI submitted by URL (policy 10.2.9) is
  not re-signed: the installer and every PE file in it must carry a signature chaining to
  the Microsoft Trusted Root Program. 10.5.1: a privacy policy. 10.2.4: a dependency on
  other software is disclosed at the top of the listing.
- Microsoft 10.8.3: a product that requires financial account information for its primary
  function must come from a company account. Econumo does not require it (bank import is
  optional and off in desktop mode except SimpleFIN).
- Both developer accounts are individual accounts. Apple 5.1.1(ix) says apps providing
  services in highly regulated fields such as banking and financial services should come
  from the legal entity providing them. Econumo provides no financial service (it records
  what the user types or imports), and the listing and review notes say so plainly. This
  is a review risk we accept, not a rule we are sure of passing; 3.2.1(viii) on money
  management is answered the same way. Microsoft has two tests for an individual account:
  10.8.3 (shown by budgeting by hand with no bank details) and 10.14, which wants a company
  account for trade or professional activity or branding that reads as a business. Econumo
  sells a cloud subscription under the same name, so 10.14 is the likelier objection; the
  owner checks it when reserving the name. Full trust (`runFullTrust`) is a restricted
  capability an individual may request, with a justification.
- Not confirmed from the text: that App Review accepts `network.server` for a loopback-only
  listener without friction. One developer reported a rejection when the reviewer could not
  see the listener used; here every screen uses it, and the review notes say so.

## Approaches

**Mac: how the store build relates to the direct build**

- **A. Second flavour of the same app, own bundle id. CHOSEN.** `make desktop-mac-store`
  builds the same binary with a store channel stamp, sandbox entitlements and
  `com.econumo.desktop.mas` (my call on the id; changed on 2026-12-20 to `com.econumo.app`, shared with the iPhone/iPad app, see `docs/desktop.md`), signs it for distribution and wraps it in a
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

- **A. Full-trust MSIX around the existing exe. CHOSEN.** The Store signs it and updates
  it, so no certificate is needed. Picked because the owner has no certificate and the
  Store's own updates are worth having. Costs: a manifest, data in the package's own
  storage (removed on uninstall), a new way for Terminal and Claude Desktop to start the
  exe (an execution alias instead of a fixed path), and packaged behaviour to prove on CI
  and a throwaway VM.
- **B. The existing NSIS installer, signed, submitted as an EXE app.** Keeps today's paths,
  CLI and relay untouched, but needs a trusted certificate for the installer, the exe, the
  generated uninstaller and the installer's plug-in DLLs, an immutable versioned URL per
  build, and the Store pushes no updates. Rejected for now: no certificate. It stays the
  shape of the direct download. Certificates an individual could get later, for the direct
  installer's SmartScreen warning (none checked beyond the vendors' pages): Microsoft's
  signing service (documented for individuals in the US and Canada, about $10 a month;
  one Microsoft Q&A answer from March 2026 says individual sign-ups are paused), Certum's
  open-source certificate (about EUR 49), SignPath Foundation (free, its name as publisher).

## Decisions

### 1. Channel stamp

A new build-time value, `version.Channel` (`direct` default, `mas`, `msstore`), stamped with
`-X` like `version.Analytics`, served to the SPA as `DESKTOP_CHANNEL` in the runtime config.
It is the only thing code may branch on. Uses in this step:

- `mas`: the shell builds its config with update checks off (`cfg.CheckUpdates`), so the
  app neither polls for releases nor shows the "Econumo <version> is out" notice (the store
  updates the app; the notice would point at a dmg and could appear before the store has
  the version).
- `msstore`: the same (the Store updates the app).
- `direct`: the notice stays, as today. It opens the release notes, which link the dmg and
  the installer.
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

### 3. Windows store build

- **Package.** An MSIX holding the same `Econumo.exe` (stamped `msstore`) and its icons,
  declared as a full-trust desktop app (`runFullTrust`), x64. The manifest is a template in
  `deploy/desktop/windows/`; the package identity name and publisher come from Partner
  Center once the app name is reserved and are passed to the build as plain variables
  (they are not secrets). The package version is `X.Y.Z.0`. It is built on the Windows CI
  runner with the Windows SDK's packaging tool; `desktop-windows.yml` gains an input
  `channel` (`direct` | `msstore`) and keeps the unsigned `.msix` as a run artifact.
  Uploading it to Partner Center and submitting stay manual steps.
- **Data folder.** Relying on Windows to redirect `%LOCALAPPDATA%\Econumo` is not safe:
  new files are redirected into the package's storage, but files that already exist there
  (a direct install's budget) are opened in place. The `msstore` build therefore asks
  Windows for the package's own local data folder and keeps `Econumo\` inside it: the
  database and its sidecar files, the lock, `port`, `listening`, logs, backups and
  WebView2's profile. The window, the CLI and the relay resolve it the same way. Two
  consequences are accepted: the Store build and a direct install have separate data (as
  on the Mac), and **uninstalling the Store app removes its data**, where the installer's
  uninstaller keeps it. The guide says so and describes copying a database snapshot out
  first; the manual move from a direct install is documented like the Mac one.
- **CLI and MCP relay.** The install path of a Store app is versioned and not meant to be
  used directly, so the package declares an execution alias, `econumo.exe`. A bare alias
  name can be shadowed or switched off, so in the `msstore` channel "Connect an AI app" and
  the recovery instructions show the full per-package alias path
  (`%LOCALAPPDATA%\Microsoft\WindowsApps\<package family>\econumo.exe`, through
  `DESKTOP_EXECUTABLE`). Started that way the process has the package's identity and the
  same data folder. Spike 2 proves Terminal output, redirected output, the exit codes and
  Claude Desktop's pipes. If the windowed exe cannot serve them through the alias, the
  next thing to try is a small console launcher inside the package, before decision 7.
- **Two builds on one PC.** The window class name differs per channel, so a second launch
  of one build never finds the other build's window.
- **Manifest.** x64, desktop only, minimum Windows 10 2004 (10.0.19041), full trust,
  identity and display names matching Partner Center, the required logos and languages,
  and a short justification for full trust (a Win32 shell with a local server and relay).
  The version is `X.Y.Z.0` and grows with every release.
- **WebView2.** Unchanged: a PC without the runtime gets today's message and Microsoft's
  page. The listing states the requirement at its top (policy 10.2.4).
- **Tests.** The Windows smoke job builds the package with the SDK's tool, signs a test
  copy with a throwaway certificate whose subject matches the manifest's publisher, trusts
  it on the runner, installs it and runs the smoke tests through the alias, looking for the
  lock and `listening` in the package's folder: version output, second launch, `/health`
  from an ordinary unpackaged `curl`, the relay over pipes, clean quit, uninstall. The
  unsigned original is the artifact that goes to Partner Center.
- **Direct download.** The NSIS installer is unchanged and stays `direct`.

### 3a. Release assets

The owner agreed (2026-12-07) to attach the dmg and the Windows installer to GitHub
releases. The desktop builds are NOT part of `publish-release.yml`'s critical path: the
release, the Linux assets, R2 and the edge re-dispatch finish as today, and the desktop
workflows then run (dispatched for the exact tag, from `main` or a `release/*` branch) and
add their assets once. A failed desktop build never holds back or breaks a release. This
relies on GitHub releases staying editable after publishing, as they are today (the
workflow already uploads the Linux assets after publishing). The desktop runs check out
the exact tag and add only assets that are missing. The econumo.com release page the
update notice opens links both files once they exist. Once the direct downloads are
public, the guide's "move to the store build" steps are for real users, not only testers.

### 4. Analytics in store builds: on, with a notice

Owner's decision (2026-12-07, replacing the earlier opt-in question and settings file):
store builds send product analytics like every official build does today, on by default
with each user's own switch in Settings to turn it off.

- Both store builds are stamped with analytics on (`version.Analytics`). No new consent
  record, no settings file, no change to the client's gating.
- **Notice.** The screen that creates a user carries one line: Econumo shares anonymous
  usage data to improve the app, it can be turned off in Settings, with a link to the
  privacy policy. Creating the user is the agreement; the Settings switch withdraws it.
  This is my call, to have something to point at: Apple 5.1.1(ii) says apps that collect
  usage data "must secure user consent", even for anonymous data, and must give an easy
  way to withdraw it. It does not say the consent must be a dialog (text read through a
  summarised copy of the page, not verified word for word). The system "Allow tracking"
  prompt is about tracking people across other companies' apps for advertising, which
  Econumo does not do.
- **Risk accepted.** A reviewer may still ask for an explicit question; the fallback is a
  one-time question per computer. Microsoft 10.5.2 asks for express permission before
  personal information goes to an outside service; the position is that a hashed id and
  screen names are not personal information.
- **The collector's script** keeps loading from its URL, as on the web. Apple 2.4.5(iv)
  forbids downloading code that adds functionality or significantly changes the app; a web
  view running a page's scripts is ordinary web content, and step 2's cloud window depends
  on the same reading. Whether App Review shares it is not verified.
- **Deleting a user** does not erase that user's analytics records.
- **Privacy label.** At least a user id and product interaction, used for analytics and
  linked to the user (a stable account hash is not anonymous in Apple's terms). It is
  filled in after checking everything else the build can send: the feedback form posts its
  text and an optional email on its own, and SimpleFIN talks to the user's bridge. The
  privacy policy is linked in the listing and reachable in the app. The review notes give
  an offline walkthrough with sample data and explain why a local user has an email and
  that a bank connection is optional.

### 5. Guide and regression plan

`docs/desktop.md` gains "Store builds": the entitlements table, the container data path,
the manual move from a direct install (quit both, then copy a fresh snapshot of the
database made with `VACUUM INTO`, not the bare file, so nothing still in the write-ahead log
is lost), the CLI paths, how
updates arrive per channel, and the submission check-list (review notes text explaining the
loopback listener and the offline walkthrough). `docs/regression-test-plan.md` gets the
store-build items (first launch, export to Downloads, file import, relay, CLI recovery,
update notice absent on `mas` and `msstore`, the analytics notice on the create-user screen).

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
2. **Windows package, in CI plus the throwaway VM.** Build the MSIX and install it with a
   test certificate. Check: the window loads over loopback; the data lands in the
   package's storage and survives an update to a second package version; a second launch
   brings the window forward; `econumo.exe user:change-password` from Terminal prints its
   output and changes the same database; `econumo.exe mcp` started the way Claude Desktop
   does makes an authenticated tool call; a machine without the WebView2 Runtime gets the
   message; uninstall removes the app and its data. Both install orders with the direct
   build are tried, and the direct build's budget must be untouched throughout. If the
   alias cannot serve the CLI or the relay, a console launcher in the package is tried
   next; only then decision 7's fallbacks (recovery behind a Windows sign-in prompt, and
   the owner's agreement before dropping the relay).

## Spike results (2026-12-08, CI run 48008606996, branch `feature/desktop-store-spike`)

Both ran on GitHub runners with unchanged app code; the branch is throwaway.

**Mac, sandboxed, ad-hoc signed (macOS runner):**

- The window loads; the data lands in the container
  (`~/Library/Containers/com.econumo.desktop.mas/Data/Library/Application Support/Econumo`)
  and nothing is written to the real Application Support.
- An unsandboxed `curl` reaches `/health` on the loopback port.
- From a shell, `Econumo version`, `user:create` and `user:change-password` work and hit
  the container's database; a second launch is refused ("already running").
- The relay reaches the running app (it gets as far as "rejected the token" with a fake
  token) and reports "not running" after quit.
- With an empty environment (no `HOME`) the relay does not find the running app. That is
  the case the Foundation lookup in decision 2 fixes; with `HOME` set, as a normal parent
  passes it, it works even today.
- The log showed one sandbox report, WebKit's Safe Browsing lookup, with no visible effect.
- Not covered (needs a person): export to Downloads, the import file picker, sign-in data
  surviving a restart, a TestFlight-signed build, Claude Desktop itself as the parent.

**Windows, full-trust MSIX with a test certificate (Windows Server runner, build 26100):**

- The package builds with the SDK tool, installs, and the window loads; an unpackaged
  client reaches `/health`.
- On a clean profile the data goes to
  `%LOCALAPPDATA%\Packages\<family>\LocalCache\Local\Econumo`, survives an update to a
  second package version, and is removed on uninstall.
- **When `%LOCALAPPDATA%\Econumo` already exists, the packaged app writes its database into
  that real folder**, next to the direct install's files, and uninstall leaves it there.
  This confirms decision 3: the store build must use the package's own folder explicitly.
- Through the alias (bare and per-package path): `version` (piped and redirected to a
  file), `user:create`, `user:change-password`, `user:show` and the relay over pipes all
  work; a second launch exits 0.
- Not covered: output in an interactive console window, Claude Desktop itself as the
  parent, a PC without the WebView2 Runtime, Windows 10.

Decision 7's fallbacks are not needed on the evidence so far.

## Left to the builder

- The exact make variables and workflow steps for the two Mac signing paths.
- The manifest's details (logos, the alias declaration).
- The wording of the analytics notice, in all eleven languages.
- Where the channel reaches the SPA's update notice.
- Test names; the Mac signature checks and the test-copy signing of the Windows package.

## Known disagreements with the reviewer (Codex)

Recorded so the owner decides with them in view; the design follows the owner.

- **Analytics without a question.** Codex reads Apple 5.1.1(ii) and Microsoft 10.5.2 as
  needing each person's own yes before anything is sent. The design sends by default with
  a notice and a personal switch.
- **Analytics after deleting a user.** Codex reads Apple's account-deletion guidance as
  covering records the developer holds about the account, analytics included, and notes a
  copied database reproduces the same hashed ids. The design does not erase them.

## Owner's answers (2026-12-07)

1. Both developer accounts are individual accounts.
2. Analytics in store builds: first an opt-in question, then (same day) simply on, as in
   every official build (decision 4).
3. No Windows certificate: the Store build is MSIX, which the Store signs (decision 3).
4. Attaching the dmg and the installer to GitHub releases is fine (decision 3a).
6. Uninstalling the Windows Store app deleting its data is acceptable (decision 3).
7. The collector's script may keep loading from its URL, and deleting a user does not erase
   analytics records (decision 4).

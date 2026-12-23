# Econumo desktop app (macOS, Windows)

The desktop app shows Econumo in a native window, from one of two places: **On this computer**
(the Econumo server running on a loopback port, with its own database) or **Econumo Cloud**
(`app.econumo.com`, the hosted app). The first launch asks which; see "Local or Econumo Cloud".
It is built from `cmd/desktop`; the design is
`docs/superpowers/specs/2026-12-01-desktop-app-design.md` (Windows:
`docs/superpowers/specs/2026-12-05-desktop-windows-design.md`; store builds:
`docs/superpowers/specs/2026-12-07-desktop-store-packaging-design.md`; local or Cloud:
`docs/superpowers/specs/2026-12-12-desktop-cloud-mode-design.md`). The Mac app is built on
a Mac, by hand or by the **Desktop (macOS dmg)** workflow (see "Building in CI"); the Windows
installer builds on any OS (see "Windows"). Releases do not carry the desktop app yet (see
"Release assets"); nothing desktop is published to R2. Each app also has a store flavour, for the Mac App Store and the Microsoft
Store (see "Store builds"). Everything below the Windows section applies to both, with the
Windows paths given there; where a store build differs, "Store builds" says so.

## Building

You need a Mac with:

- the Xcode command line tools (`xcode-select --install`), for cgo, `lipo`, `codesign`,
  `sips`, `iconutil`, `hdiutil`, `ditto` and `xcrun notarytool`/`stapler`;
- Go (the toolchain `go.mod` asks for) and pnpm;
- `gh`, signed in, for the version stamp. Without it the build is stamped `dev`.

| Command | Result |
| --- | --- |
| `make desktop-run` | Builds the SPA, then runs `cmd/desktop` with `go run` (no bundle, no icon). |
| `make desktop-mac` | `dist/desktop/Econumo.app`: universal (arm64 + x86_64), ad-hoc signed, runs on the Mac that built it. `DESKTOP_CHANNEL=mas` builds the Mac App Store flavour instead (see "Store builds"). |
| `make desktop-mac-dmg` | Signs `Econumo.app` with the Developer ID, builds `dist/desktop/Econumo-<version>.dmg`, signs, notarizes and staples it, then checks it with `spctl`. `make desktop-mac-dist` is an alias. Direct channel only. |

On another OS each target stops with a "macOS only" message.

The location chooser is a small page built from the web project and embedded in the binary:
run `cd web && pnpm build:desktop` (output `web/desktop/dist`, not committed) before any
desktop build or `go run ./cmd/desktop`. The make targets and workflows do it; without it the
binary builds but its chooser says "This build has no location chooser".

The version is stamped like an edge build: `VERSION` is the highest published GitHub
release (`.github/scripts/latest-release.sh`) and `VERSION_REF` is the commit. Override
it with `DESKTOP_VERSION=vX.Y.Z`. The bundle's `CFBundleShortVersionString` is that
version without the `v`, or `0.0.0` for a `dev` build.

The icon is built during the build from `deploy/desktop/icon-1024.png` (`sips` writes the
`.iconset` up to 1024 px, which the App Store needs, and `iconutil` turns it into
`Econumo.icns`). No `.icns` is committed.

The app needs macOS 13 Ventura or later (`LSMinimumSystemVersion` and
`MACOSX_DEPLOYMENT_TARGET`). That is the floor of the Go toolchain itself
(`src/cmd/link/internal/ld/macho.go`). The WebKit APIs the shell uses need only 11.3.

`make desktop-run` uses the same data folder as the installed app. Quit the app first,
because only one copy can run at a time. It is also the only build that Safari's Web
Inspector can attach to (Safari, Develop menu): `make desktop-mac`, `desktop-mac-dmg` leave the web view non-inspectable.

In the window, View → Reload (⌘R) reloads the page. Links that open a new tab
(`target=_blank`, `window.open`) open in the default browser, even when they point at the app
itself.

## Signing and notarization

You only need this to give the app to other Macs. A locally built app runs without it.
`desktop-mac-dmg` rebuilds `Econumo.app` first, then:

1. sign it with `codesign --force --options runtime --timestamp` and the entitlements file;
2. build the dmg with `create-dmg` when the npm tool is installed
   (`npm install -g create-dmg`; Homebrew's `create-dmg` is a different tool and is not
   used), otherwise with `hdiutil` (the app plus an `/Applications` link), then sign the dmg;
3. notarize the dmg with `xcrun notarytool submit --wait`;
4. staple the dmg and the app;
5. verify the dmg with `spctl --assess --type open --context context:primary-signature`.

A dmg built earlier stays in `dist/desktop/` when the app is rebuilt: rebuilding removes only
`Econumo.app`.

Everything comes from environment variables: nothing personal is in the repo, and a CI job
can set the same names from its secrets.

| Variable | Needed | Use |
| --- | --- | --- |
| `SIGN_IDENTITY` | always | The signing certificate's full name, `Developer ID Application: <name> (<team id>)`. |
| `NOTARY_PROFILE` | route 1 | A keychain profile made once with `xcrun notarytool store-credentials`. |
| `ASC_KEY_ID`, `ASC_ISSUER_ID` | route 2 | An App Store Connect API key (Users and Access, Integrations, Team Keys). Best for CI. |
| `ASC_KEY_PATH` | route 2, optional | The key's `.p8` file; default `~/.appstoreconnect/private_keys/AuthKey_<ASC_KEY_ID>.p8`. |
| `APPLE_ID`, `APP_SPECIFIC_PASSWORD`, `TEAM_ID` | route 3 | The Apple ID, an app-specific password for it (appleid.apple.com, Sign-In and Security), and the team id. |

The first notarization route that is fully set is used, in the order above. Export the
variables in your shell rather than passing them as `make` arguments: the recipe reads
them as shell variables, so make's output (and `make -n`) never shows their values. Without
`SIGN_IDENTITY`, or without any complete route, the target stops before building.

One-time setup:

1. Install a "Developer ID Application" certificate in your login keychain (Xcode,
   Settings, Accounts, Manage Certificates). `security find-identity -v -p codesigning` shows
   its full name for `SIGN_IDENTITY`.
2. Pick a notarization route: an App Store Connect API key (download the `.p8` once and put
   it at the default path or point `ASC_KEY_PATH` at it), a keychain profile
   (`xcrun notarytool store-credentials econumo --apple-id <apple-id> --team-id <team-id>`,
   then `NOTARY_PROFILE=econumo`), or the Apple ID trio.

Then:

```bash
make desktop-mac-dmg
```

The app is signed with the hardened runtime and `deploy/desktop/macos/Econumo.entitlements`.
If notarization is refused, `xcrun notarytool log <submission-id>` with the same credentials
(`--keychain-profile`, `--key`/`--key-id`/`--issuer`, or `--apple-id`/`--password`/`--team-id`)
shows why.

### Entitlements

This section is the direct build (the dmg). The Mac App Store build is sandboxed and has its
own entitlements; see "Store builds".

The direct build's entitlements file is empty. It is not sandboxed, so its data stays in the
ordinary `~/Library/Application Support/Econumo` that earlier builds used. WebKit's JIT runs in WebKit's own processes, and the Go runtime writes no executable
memory, so the hardened runtime should need no exceptions. If notarization or launch fails
without one, add only that entitlement and record it here with the reason.

| Entitlement | Why |
| --- | --- |
| (none) | |

### Info.plist

`deploy/desktop/macos/Info.plist` is a template: the build replaces `__VERSION__`,
`__BUNDLE_ID__` (`com.econumo.desktop`, or `com.econumo.app` for the store build) and
`__BUILD__` (`CFBundleVersion`: the short version for the direct build, `DESKTOP_BUILD` for the
store build).
`NSAppTransportSecurity` → `NSAllowsLocalNetworking` is a guard so the web view may load the
plain-http `http://127.0.0.1:<port>` page. It is not yet known whether that page loads
without it.

## Building in CI

`.github/workflows/desktop-mac.yml` ("Desktop (macOS dmg)"; the name is kept although it
also builds the store pkg) runs when started by hand (GitHub, Actions, Desktop (macOS dmg),
Run workflow). Inputs:

| Input | Meaning |
| --- | --- |
| `channel` | `direct` (the dmg, default) or `mas` (the Mac App Store pkg, see "Store builds"). |
| `version` | `vX.Y.Z`. For `direct`, the version to stamp (empty = the highest published release). For `mas`, a published release to build and sign, from `main` only (empty = smoke-test the branch head). |
| `upload` | `mas` only: send the signed pkg to App Store Connect. Needs `main`, `version` and every store secret. |
| `release_tag` | `vX.Y.Z`, `main` only: build the dmg of that published release and attach it to the release (by hand only, see "Release assets"). |

A first `validate` job checks every input before any job sees a secret. A request that needs
credentials on another ref (`upload`, a `mas` `version` or `release_tag` from a branch) fails
there instead of being skipped.

For `direct`, on `main` the job imports the certificate into a throwaway keychain, writes the
App Store Connect key to a temp file and runs `make desktop-mac-dmg`; the dmg is the
`econumo-macos-dmg` artifact (30 days). From any other branch it uses no secret: it builds the
ad-hoc signed app with `make desktop-mac` and keeps it as `econumo-macos-app-smoke`. Both are
stamped with analytics on.

Repository secrets for the direct dmg (Settings, Secrets and variables, Actions):

| Secret | Value |
| --- | --- |
| `SIGN_IDENTITY` | The certificate's full name, as for a local build. |
| `MACOS_CERTIFICATE_P12` | The Developer ID Application certificate with its private key, exported as `.p12` and base64-encoded. |
| `MACOS_CERTIFICATE_PASSWORD` | The password chosen when exporting that `.p12`. |
| `ASC_KEY_ID` | The App Store Connect API key id. |
| `ASC_ISSUER_ID` | The App Store Connect issuer id. |
| `ASC_KEY_P8` | The full text of the key's `AuthKey_<id>.p8` file. |

The store build's secrets are listed under "Store builds".

## Windows

`Econumo.exe` is the same `cmd/desktop` binary built for Windows x64 with no cgo: a Win32
window hosting Edge WebView2 through `github.com/wailsapp/go-webview2` (bindings only, not the
Wails framework). It ships in a per-user installer, `Econumo-Setup-<version>.exe`.

### Building

You need Go, pnpm and NSIS (`apt install nsis`, or `brew install makensis`). It runs on Linux
and macOS; no Windows machine is needed.

| Command | Result |
| --- | --- |
| `make desktop-windows` | Builds the SPA, `dist/desktop/windows/Econumo.exe` (`-H windowsgui`, so no console window) and `dist/desktop/Econumo-Setup-<version>.exe`. Direct channel only. |
| `make desktop-windows-exe` | Only `dist/desktop/windows/Econumo.exe`, never signed. With `DESKTOP_CHANNEL=msstore` it is the Store flavour and the MSIX logos go to `dist/desktop/windows/msix-assets/` (see "Store builds"). |

The version is stamped as for the Mac build. The exe's icon, version info and manifest
(per-monitor DPI v2, common controls v6, long paths) are compiled into a `.syso` by
`go-winres` (run with `go run` at build time, from `deploy/desktop/windows/winres.json`) and
deleted after the build; the installer's own `.ico` comes from
`deploy/desktop/windows/mkico`. Neither is committed.

Builds are unsigned, so Windows SmartScreen shows "Windows protected your PC" on the first
launch of the installer: More info, Run anyway. To sign, export `WINDOWS_SIGN_CMD`: a command
the build runs with the file path appended, on `Econumo.exe` and on the finished installer
(for example a `jsign` call for Azure Trusted Signing, or `osslsigncode` with a `.pfx`). It is
read only from the environment and never printed. The installer is stamped with analytics off
(`DESKTOP_ANALYTICS_STAMP` empty), also in CI.

### The installer

`deploy/desktop/windows/econumo.nsi`. No admin rights: it installs to
`%LOCALAPPDATA%\Programs\Econumo`, adds a Start menu shortcut (a desktop shortcut is a
checkbox on the last page) and registers an uninstaller under "Installed apps". Installing a
newer build over an older one replaces the exe; if Econumo is running, it asks you to close
Econumo and quit any AI app that uses it (such as Claude Desktop, which keeps `Econumo.exe mcp`
running after the window is closed), then retry. `/S` installs silently. Uninstalling removes the program and shortcuts and keeps
the data folder.

### How it differs from the Mac app

This is the installed (direct) build. The Microsoft Store build keeps its data, CLI path and
uninstall behaviour elsewhere; see "Store builds".

- Data folder: `%LOCALAPPDATA%\Econumo` (the local, not the roaming, AppData: a SQLite
  database must not roam), with the same files as below plus `WebView2\`, the window's
  browser profile (sign-in, cached data).
- Closing the window quits the app (there is no Dock); signing out of Windows or shutting
  down quits it cleanly too. AI apps can reach Econumo only while it is open.
- Opening Econumo while it runs brings the running window forward. While the first copy is
  still starting (backup, migrations), the second launch quits silently and the window comes
  forward once it appears (best effort, within 10 s). A launch while the previous copy is
  still closing (its window already gone) waits for it to quit (up to about 10 s) and opens normally.
- If the window itself can't be set up (the window can't be created, WebView2 fails to start,
  or the link rules can't be installed), Econumo stops its server, shows "Econumo could not open its window and will
  close." and exits; the reason is in `logs\econumo.log`.
- Copy and paste, the right-click menu, the file picker and downloads (to the Downloads
  folder, with Edge's download bubble) come from WebView2. External links and new tabs open
  in the default browser, as on the Mac.
- A PC without the WebView2 Runtime (Windows 11 always has it; Windows 10 almost always) gets
  a message and Microsoft's download page instead of a window.
- The CLI: `"%LOCALAPPDATA%\Programs\Econumo\Econumo.exe" help`. The exe attaches to the
  terminal it was started from, so command output prints there (the prompt may come back
  before the output does); redirected output (`> file`, pipes) is left alone. The Claude
  Desktop settings in "Connect an AI app" carry this path.

### Building in CI

`.github/workflows/desktop-windows.yml` ("Desktop (Windows installer)") runs when started by
hand, with the inputs `channel` (`direct`, default, or
`msstore`, see "Store builds"), `version` and `release_tag` (as for the Mac workflow; a
`msstore` `version` needs `main`). A `validate` job checks them first. For `direct` it builds
the installer on Linux (artifact `econumo-windows-installer` on `main`,
`econumo-windows-installer-smoke` elsewhere, 30 days), then on a Windows runner installs it
silently, runs the Go smoke tests against the installed exe (`TestSmoke_*` in `cmd/desktop`:
`version` prints in a real console and into a redirected file; a second launch while the
first holds the lock without a window exits 0 silently), launches it, checks `/health`, takes
a screenshot, launches it a second time (that copy must exit at once), checks the CLI and the
MCP relay over pipes, closes the window (the app must quit with 0 and remove `listening`) and
uninstalls it (the data must stay). The screenshot and logs are the
`econumo-windows-smoke` artifact. The optional `WINDOWS_SIGN_CMD` secret signs the build, and
only a run on `main` sees it: a branch build is always unsigned.
`go-tests.yml` also runs `cmd/desktop`'s tests on Windows on every push that touches it.

## Local or Econumo Cloud

The window shows one of two locations. The app has no other: a self-hosted server is used from
a browser or the installable web app. Design:
`docs/superpowers/specs/2026-12-12-desktop-cloud-mode-design.md`.

- **On this computer** is the app described in the rest of this file: a loopback server, the
  data folder, profiles, the CLI and the MCP relay. It keeps working offline. The shell starts
  that server with `ECONUMO_IMPORT_SIMPLEFIN=false` whatever the environment says, so there is
  no bank connection on this computer (the store listings promise none). The Cloud window
  follows `app.econumo.com`'s own setting.
- **Econumo Cloud** loads the hosted app from `https://app.econumo.com` in the window. No local
  server runs, so the data folder's database is not opened and no backup is made.

### First launch and switching

- With no saved choice and no local database, the window shows the chooser: "Where would you
  like to use Econumo?" with "On this computer" ("Keep your data on this computer only.") and
  "Econumo Cloud" ("Use Econumo across your devices."). It runs without the server and
  sends no analytics.
- A computer that already has a local database and no saved choice goes straight into the
  local app, as before this feature. A saved Cloud choice opens Cloud even when the local
  database is damaged.
- The choice is saved in `location.json` in the data folder when made. **Switch Location…**
  (Mac: the Econumo menu; Windows: the File menu) reopens the chooser with the current location
  marked and a Cancel. A switch deletes nothing: each location keeps its own session and queued
  offline edits, because the two are different web origins (the loopback address and
  `app.econumo.com`). Leaving local stops the server, waits for it to exit and removes
  `listening` before anything else starts.
- If the chosen location cannot open, the chooser's recovery view says "Can't reach Econumo
  Cloud" (Cloud) or "Econumo couldn't open the data on this computer." (local), with Retry and
  Switch Location…. When the local failure is a saved port another program holds, it also
  offers "Start on a new address" ("Changes not yet sent stay at the old address."): it picks
  a new port, and the web view signs in again there; edits queued at the old address stay in
  its web storage. Windows counts a Cloud page as failed to load on an HTTP status of 400 or
  more, or when WebView2 shows its built-in error page (so that setting must stay on); a
  download or a cancelled navigation is not a failure.
- In Cloud the window title is `Econumo — app.econumo.com`.

### The Cloud window

- The window is pinned to the Cloud origin (exact scheme, host and effective port). Other
  `https:` links open in the default browser, same-origin `blob:` exports (the CSV export) stay
  in the window, other schemes are cancelled. Downloads are accepted only from the pinned
  origin; a download redirected to another origin is cancelled.
- The shell appends `EconumoDesktop/<version> (<channel>)` to the web view's user agent (channel
  `direct`, `mas` or `msstore`). The hosted app reads it: it uses its own origin as the API
  base and refuses credentialed requests to any other, hides the custom-server picker, the
  install offers and the Push notifications row (neither web view delivers push; the Inbox and
  Telegram still work), and applies the store rules (below). App lock stays available.
- The per-launch desktop key appears only in the local app's URL, never in Cloud.
- Offline: after a first visit the hosted app's service worker starts the cached shell and its
  offline writes queue as in a browser. With no cache and no network, the recovery view shows.
- **Log out** is the hosted app's own. For an OIDC account it also opens the provider's
  end-session page in the browser.

### Sign-in through the browser

Google, Apple and custom OIDC buttons (on the login page, and in Settings to link a provider)
cannot run inside the window. The app signs in through the system browser instead:

1. The shell opens a one-attempt listener on `127.0.0.1:<random port>` and gives the page a
   port and a random nonce. The window shows "Finish signing in in your browser" with Cancel.
2. The provider returns to the server as usual; the server redirects the browser to
   `http://127.0.0.1:<port>/econumo-signin#<kind, code or error, nonce, iss>`. Session
   tokens and provider tokens never go there.
3. That page clears the fragment, posts the result to the listener (the exact `Host` and
   loopback `Origin` are required, so a browser that sends `Origin: null` is refused), and says
   "You can close this tab and return to Econumo." The listener releases the code only for a
   pending nonce whose `iss` is the Cloud origin, hands it to the window, closes, and brings
   the window forward. The window then exchanges the code within the usual 60 seconds.
4. A second click, Cancel, a timeout, a switch or a reload ends the attempt; only the current
   attempt's result reaches the page. Failures (denied, an account that already has a password,
   an unverified email, …) arrive the same way and show the message the login page shows.

Because the listener port and nonce are per attempt, the direct build and a store build installed
side by side never receive each other's sign-in.

### MCP relay and CLI

CLI commands always act on the local database, whatever the window shows. In Cloud the local
server is stopped, so the MCP relay answers "Econumo is not running on this computer. Choose On
this computer to connect AI apps to local data." Cloud users connect AI apps to Econumo
Cloud's MCP endpoint (`docs/mcp-setup.md`).

### Test builds

A test build can point at another Cloud origin with a link-time stamp, never an environment
variable: `go build -ldflags "-X main.cloudOriginStamp=https://cloud.example.test" ./cmd/desktop`.
Only an `https:` origin without a path is accepted; anything else leaves
`https://app.econumo.com`. The pinned origin, the window title, the sign-in `iss` check and the
download rule all follow the stamp.

### Rollout and rollback floor

The hosted app's side of this feature (the desktop marker, the loopback sign-in, the store
presentation rules) reaches Econumo Cloud (`main`) before any desktop build with Cloud is
distributed. Once a desktop build with Cloud is out, Cloud must not roll back below the merge
commit of #611, the PR that adds desktop cloud mode (record its SHA here after the merge). An
older hosted bundle shows purchase controls in the Mac App Store build and starts OAuth as a web client,
which the window cannot finish.

## The data folder

Each build has its own data folder, and none reads another's:

| Build | Data folder |
| --- | --- |
| Mac, direct (dmg) | `~/Library/Application Support/Econumo` |
| Mac App Store | `~/Library/Containers/com.econumo.app/Data/Library/Application Support/Econumo` |
| Windows, direct (installer) | `%LOCALAPPDATA%\Econumo` |
| Microsoft Store | `%LOCALAPPDATA%\Packages\<package family>\LocalState\Econumo` (removed when the app is uninstalled) |

The window, the CLI and the MCP relay of one build all resolve the same folder, also when
started with no `HOME`. Each holds:

| Path | What |
| --- | --- |
| `location.json` | The saved location, `{"location":"local"}` or `{"location":"cloud"}`. A missing or damaged file means "not saved": the app then opens the local app if `econumo.sqlite` exists, else asks. |
| `econumo.sqlite` | The database (SQLite). Not opened while the window shows Cloud. |
| `port` | The loopback port chosen for the next launch, kept across launches so the web view keeps its origin (sign-in and cached data). If the port is taken, a new one is chosen and you sign in again. No data is lost. Only the app reads it. |
| `listening` | The port the app's server is bound to. Written once the server listens, removed when the app quits. The MCP relay (`Econumo mcp`) connects only when this file exists and the app holds `econumo.lock`; it never uses `port`, which can name a port another program holds while the app is starting. |
| `econumo.lock` | Held while the app runs. A second launch prints "Econumo is already running" and exits (Windows: it brings the running window forward instead, see "How it differs from the Mac app"). |
| `logs/econumo.log` | Errors only. Start the binary from Terminal with `ECONUMO_LOG_LEVEL=info` (or `debug`) for more. Rotated to `econumo.log.1` above 10 MB at launch. |
| `backups/econumo-<date>-<time>.sqlite` | A copy of the database made at each start, before migrations. The last 7 are kept. |

To restore a backup, quit the app, then copy the backup over `econumo.sqlite`.

The window's web data (session token, cached transactions) is in WebKit's default data store
for the app, not in this folder.

## Exchange rates and the network

A local database starts with the world's currencies (the same global list and ids as the hosted
app): a new user is offered every one in onboarding; a user who existed before the list came
finds the added ones switched off in Settings › Currencies. Rates come from
[Frankfurter](https://frankfurter.dev) (rates published by central banks), base USD, once a
day: the app checks hourly and downloads when the last download is a day old or more (at once on
a new database), so a failed attempt (offline) is retried the next hour. Nothing is set up for
it and there is no switch in the app. The request carries only the base code, no data of the
user. A currency Frankfurter does not price converts 1:1.

Besides the services a feature names when used (SimpleFIN, analytics, the feedback form), the
local app contacts these hosts on its own:

| Host | Why |
| --- | --- |
| `api.frankfurter.dev` | The daily exchange rates. |
| `econumo.com` | The release feed, direct builds only (`ECONUMO_CHECK_UPDATES=false` turns it off). |

## Updating

- **Direct builds (dmg, installer).** There is no auto-update. When a newer release is
  published, the app shows the usual "Econumo <version> is out" notice (sidebar and
  Settings); it opens the release notes on econumo.com, which link the dmg and the installer. On a Mac, download the dmg,
  quit Econumo, and drag the new `Econumo.app` into `/Applications` over the old one; on
  Windows, run the new installer over the old one.
- **Store builds (`mas`, `msstore`).** The store updates the app. The app never asks GitHub
  for releases and never shows the update notice, even with `ECONUMO_CHECK_UPDATES` set.

Either way the data folder is untouched; the next launch takes a backup and runs the database
migrations. There is no downgrade: an older build may refuse a database a newer one has
migrated (restore a file from `backups/` for that).

## Users

Each person using the computer is a user of the app's own database. The window opens on
"Who is using Econumo?" (the first launch asks to create a user instead). The design is
`docs/superpowers/specs/2026-12-02-desktop-profiles-design.md`.

- **Passwords are optional.** A user without one signs in with a click. Settings ->
  Personal settings offers "Set a password" for it, and "Change password" and "Remove
  password" (which asks for the current one) for a user that has one. Clicking a user with a
  password opens a password field in its row of the list; "Add user" opens the create form
  in a dialog over the list.
- **Log out.** Settings reads "Log out", as on a server. It ends the session and returns
  to the user list. Quitting without logging out reopens the same
  user at the next launch.
- **No app lock.** The desktop app has no PIN or pattern lock: Settings does not offer
  it, and a lock turned on by an earlier build is ignored.
- **Every user is connected to every other** (`ECONUMO_AUTO_CONNECT`, always on here), so
  sharing an account or a budget offers the other users directly. There is no Shared access
  page and no invite code. Users that existed before (a database copied from a server) are
  connected with `connection:connect-all`. It skips users whose email was never verified
  (possible on a server with `ECONUMO_EMAIL_VERIFICATION`); run
  `Econumo user:verify-email <email>` for each of them first.
- The user list needs the window's per-launch key. The same address opened in an ordinary
  browser shows the email + password sign-in instead, which works only for users with a
  password.

- **Delete my data** (Settings -> Personal settings) asks for the user's password if it has
  one (there is no emailed code), then for the download of the transactions file, as on a
  server. The final "Delete my data" deletes the user's data right away: there is no grace
  period and no undo in the app, and the user disappears from the list. Other users keep
  their own data; transfers with the deleted user's accounts become corrections. The app never
  deletes inactive users. Backups made before the deletion (`backups/`, the last 7 starts are
  kept) still contain the user's data until newer backups replace them; removing the files in
  `backups/` by hand removes those copies.

A forgotten password is reset from Terminal (below) with
`user:change-password <email> <new-password>`, using the email given when the user was
created. It signs that user out everywhere.

## CLI and recovery

The app's binary is also the CLI. It runs the usual management commands against the same
data folder. Use the path the app itself reports: Settings -> Personal settings -> Connected
apps -> "Create a token" shows it as the `command` of the Claude Desktop config. It always
names the build that is running, so copy it again after moving the app or switching builds.

| Build | Path |
| --- | --- |
| Mac, direct or App Store | `/Applications/Econumo.app/Contents/MacOS/Econumo` (the store build runs sandboxed from there, against its container) |
| Windows, direct | `%LOCALAPPDATA%\Programs\Econumo\Econumo.exe` |
| Microsoft Store | `%LOCALAPPDATA%\Microsoft\WindowsApps\<package family>\econumo.exe` (the execution alias) |

```bash
/Applications/Econumo.app/Contents/MacOS/Econumo help
/Applications/Econumo.app/Contents/MacOS/Econumo user:change-password <email> <new-password>
/Applications/Econumo.app/Contents/MacOS/Econumo user:change-email <old-email> <new-email>
```

On Windows, in cmd, quote the path:

```bat
"%LOCALAPPDATA%\Microsoft\WindowsApps\<package family>\econumo.exe" user:change-password <email> <new-password>
```

The desktop app sends no email, so "Forgot password" is not offered. If you forget your
password, use `user:change-password`. If you need to change your email, use
`user:change-email`. Commands are safe while the app runs: the database waits up to 5 s
for the other process before a write fails.

## Store builds

Design: `docs/superpowers/specs/2026-12-07-desktop-store-packaging-design.md`. A store build
is the same `cmd/desktop` binary with a different channel stamp, bundle settings and
packaging. It offers the same two locations as the direct build (see "Local or Econumo Cloud");
the store rules below apply to the Cloud window as well as the local app.

### The channel stamp

`DESKTOP_CHANNEL` (a make variable, stamped with `-X …version.Channel`) is `direct` (also what
an empty stamp means), `mas` (Mac App Store) or `msstore` (Microsoft Store). It is never read
from the environment. The runtime config serves it as `DESKTOP_CHANNEL`, in desktop mode only.
A store channel switches:

- **Updates:** the app never asks GitHub for releases and never shows the "Econumo <version>
  is out" notice, even with `ECONUMO_CHECK_UPDATES` set. The store updates the app.
- **Analytics:** store builds are stamped with analytics on (`DESKTOP_ANALYTICS_STAMP=on`),
  like every official build. The screens that create a user (the first-run form and the Add
  user dialog) then carry one line: "Econumo shares anonymous usage data to help improve the
  app. You can turn this off in Settings. Privacy policy", linking
  `https://econumo.com/docs/legal/privacy-policy/`. Creating the user is the agreement; each
  user's analytics switch in Settings withdraws it. A direct build never shows the line.
- **Data folder and CLI path** (Microsoft Store only; the Mac store build gets its container
  from the sandbox): see below.

### Cloud in the store builds

The Cloud window recognises a store build from the user-agent marker and, in `mas`, shows no
purchase and no call to action to buy: no Billing group in Settings, no plan, checkout or
billing portal, no sale or partner offer ("Pay for {name}" included), no "upgrade" prompt, and
no purchase wording in the subscription or trial banners, on the first paint of a cached start
too. A read-only account sees "Your account is read-only — you can view and export your data,
but not add or change it", and keeps Delete my data (Settings → Profile). This is presentation
only; access rules are the server's. `msstore` shows the usual billing screens; Partner Center
must declare the third-party checkout used on the website (see the submission check-list).

Deleting a Cloud account must revoke the user's Sign in with Apple authorization before the
`mas` submission; that server change is its own PR.

### Mac App Store (`mas`)

**One App Store record.** The id `com.econumo.app` is also the iPhone/iPad app's
(`econumo/mobile`): App Store names are unique, so both apps can be called "Econumo" only as
two platforms of one record (a universal purchase). This app is the macOS version, so the
mobile app must ship no Mac build. Each platform has its own version, description,
screenshots and review; the name, category, price and privacy answers are shared. The id
cannot change after the first upload.

The bundle is `Econumo.app` with the id `com.econumo.app`, macOS 13.0 or later
(both slices are checked for `minos 13.0`). `CFBundleShortVersionString` is the release
version; `CFBundleVersion` is `DESKTOP_BUILD`: the days since 2026-01-01 plus 1, then the
UTC hour and minute, read from one clock (for example `346.7.21`), so every upload of one
version has a new, higher build number.

Entitlements (`deploy/desktop/macos/Econumo.mas.entitlements`, plus two keys taken from the
provisioning profile at signing time):

| Entitlement | Why |
| --- | --- |
| `com.apple.security.app-sandbox` | The Mac App Store requires the sandbox. |
| `com.apple.security.network.server` | The app's own server listens on `127.0.0.1`; the window, the CLI's checks and the MCP relay talk to it. It never listens on another address. |
| `com.apple.security.network.client` | The web view connects to that loopback server; exchange-rate requests go out. |
| `com.apple.security.files.user-selected.read-only` | The CSV import's file picker. |
| `com.apple.security.files.downloads.read-write` | Exports (CSV, the Delete my data download) are saved to Downloads. A refused or failed write shows "The download failed" on the window. |
| `com.apple.application-identifier` | From the profile: `<team id>.com.econumo.app`. `make desktop-mac-store` refuses a profile for another id. |
| `com.apple.developer.team-identifier` | From the profile. |

There is no `com.apple.security.cs.*` exception and no keychain group.

**Data.** `~/Library/Containers/com.econumo.app/Data/Library/Application Support/Econumo`,
with the same files as the direct build. The CLI and the relay are the bundle's own binary,
which carries the sandbox in its signature, so they find the same container, also with no
`HOME` (the CI smoke checks this with `env -i`).

**One `Econumo.app` in `/Applications`.** The dmg and the store app have the same name, so
only one can sit in `/Applications`. Before installing the store build, move the data across
(below), then delete or rename the direct one. After any move or rename, copy the Claude
Desktop config from Connected apps again.

**Before deleting the store app**, copy a snapshot of the database out (step 2 of "Moving
data between builds", with a destination outside the container): removing the app may remove
its container.

**Building by hand** (on a Mac; a submission comes from CI):

| Command | Needs | Result |
| --- | --- | --- |
| `make desktop-mac-build-number` | | Prints a `DESKTOP_BUILD`. Pass the same value to the next two. |
| `make desktop-mac DESKTOP_CHANNEL=mas DESKTOP_BUILD=<b>` | `DESKTOP_BUILD` as three integers | The store flavour of `dist/desktop/Econumo.app`, ad-hoc signed without the sandbox. |
| `make desktop-mac-sandbox` | the mas bundle | Re-signs it ad hoc with the sandbox entitlements (no profile keys), for trying it or the smoke. |
| `make desktop-mac-store DESKTOP_BUILD=<b>` | `MAS_APP_IDENTITY` ("Apple Distribution: …"), `MAS_INSTALLER_IDENTITY` ("3rd Party Mac Developer Installer: …"), `MAS_PROFILE_PATH` (the Mac App Store provisioning profile), the same `DESKTOP_VERSION` and `DESKTOP_BUILD` the bundle was built with | Embeds the profile, clears extended attributes (a browser-downloaded profile carries `com.apple.quarantine`, rejected as ITMS-91109), signs the bundle for distribution, wraps it in `dist/desktop/Econumo-<version>.pkg` signed with the installer identity, checks it with `pkgutil`. Never builds, so the pkg holds the bundle that was tested. |

Add `DESKTOP_ANALYTICS_STAMP=on` to `desktop-mac` to match CI. The three `MAS_*` values are
read only from the environment.

**CI** (`desktop-mac.yml`, `channel: mas`), on a `macos-26` runner with Xcode 26.6:

1. From a branch (`version` empty): builds the mas flavour from the branch head, runs
   `go test ./cmd/desktop/`, re-signs it with the sandbox entitlements and runs
   `deploy/desktop/macos/sandbox-smoke.sh` (launch, data in the container and none in the
   real Application Support, `/health`, the served config, CLI create and change-password,
   second launch, the relay with and without an environment, quit). It ends with "signing
   skipped" and uses no secret.
2. From `main` with `version` naming a published release: the same steps on that release's
   commit, then, with the store secrets set, `make desktop-mac-store` on the same bundle; the
   pkg is the `econumo-macos-pkg` artifact. Signing runs one at a time.
3. With `upload: true` as well: `xcrun altool --upload-package` sends the pkg with the App
   Store Connect API key (altool reads the bundle id, version and build from the pkg), then a
   build-status query that only warns, since processing starts after the upload. Submitting
   for review stays a manual step in App Store Connect.

`version` must be a release whose tag already contains these targets and the smoke script,
so the first store build is of the first release cut after this change.

Repository secrets and variables for the store build:

| Name | Kind | Value |
| --- | --- | --- |
| `MAS_CERTIFICATES_P12` | secret | One `.p12` with both the Apple Distribution and the Mac Installer Distribution certificates and their keys, base64-encoded. |
| `MAS_CERTIFICATES_PASSWORD` | secret | Its export password. |
| `MAS_PROVISIONING_PROFILE` | secret | The Mac App Store provisioning profile for `com.econumo.app`, base64-encoded. |
| `MAS_APP_IDENTITY` | secret | The Apple Distribution identity's full name. |
| `MAS_INSTALLER_IDENTITY` | secret | The installer identity's full name (`3rd Party Mac Developer Installer: …`). |
| `ASC_KEY_ID`, `ASC_ISSUER_ID`, `ASC_KEY_P8` | secret | The App Store Connect API key, as for notarization; for `upload` its role must allow uploads (App Manager or Admin). |
| `MAS_APPLE_ID` | variable | The app record's numeric Apple ID (App Store Connect, App Information). Needed for `upload`. |
| `MAS_PROVIDER_PUBLIC_ID` | variable, optional | The provider's public id, only if the account has more than one provider. |

### Microsoft Store (`msstore`)

The package is an MSIX around the same `Econumo.exe`, stamped `msstore`: x64,
`Windows.Desktop` from Windows 10 2004 (`10.0.19041.0`), the restricted capability
`runFullTrust`, the execution alias `econumo.exe`, version `X.Y.Z.0`, eleven languages
(`en-US`, `de es fr it nl pl pt ru uk`, `zh-Hans`). The manifest template is
`deploy/desktop/windows/AppxManifest.xml`; `deploy/desktop/windows/msix.ps1` fills it and packs
it with the Windows SDK's `makeappx`. The package is unsigned: Partner Center signs it after
certification and delivers updates.

**Data.** `%LOCALAPPDATA%\Packages\<package family>\LocalState\Econumo`: the database and its
sidecar files, `econumo.lock`, `port`, `listening`, `logs\`, `backups\` and `WebView2\`. The
build asks Windows for its package and refuses to start without one; it never reads or writes
`%LOCALAPPDATA%\Econumo`, so a direct install on the same PC keeps its own data. **Uninstalling
the Store app removes this folder, with the database and backups.** Copy a database snapshot
out first (step 2 of "Moving data between builds", with a destination outside `Packages`).

**CLI and relay.** The install folder of a Store app is versioned and not meant to be run
from, so the package declares the alias. "Connect an AI app" (Connected apps) and the recovery
commands use the full per-package path,
`%LOCALAPPDATA%\Microsoft\WindowsApps\<package family>\econumo.exe`, for Terminal and Claude
Desktop. A bare `econumo.exe` works too while the alias is on (Settings, Apps, Advanced app
settings, App execution aliases), but another program can shadow it. The package family is in
that path, or in `Get-AppxPackage *Econumo* | Select PackageFamilyName`.

**Beside the direct build.** Both can be installed on one PC. Their data is separate, and their
windows have different classes, so a second launch of one never brings the other forward.

**Building by hand.** `make desktop-windows-exe DESKTOP_CHANNEL=msstore DESKTOP_ANALYTICS_STAMP=on`
(any OS) writes the exe and `msix-assets\`; then on Windows with the SDK:

```powershell
.\deploy\desktop\windows\msix.ps1 -Exe dist\desktop\windows\Econumo.exe -Assets dist\desktop\windows\msix-assets `
  -Version 1.9.0.0 -IdentityName <name> -Publisher 'CN=...' -PublisherDisplayName <name> -Out Econumo.msix
```

**CI** (`desktop-windows.yml`, `channel: msstore`). Linux builds the Store exe with its logos
and a direct exe. A Windows runner packs `X.Y.Z.0` and `X.Y.(Z+1).0`, signs copies with a
throwaway certificate whose subject is the package's publisher, and runs
`deploy/desktop/windows/msix-smoke.ps1`: install beside a seeded direct install, `TestSmoke_*`
through the alias, `/health`, the served config, CLI and relay, a second launch of each build
bringing its own window forward, the update to the second version keeping the data, uninstall
removing it, and every file of the direct install unchanged. Only after the smoke passes is the
unsigned `.msix` uploaded: as `econumo-windows-msix`, the file for Partner Center, when the run
is on `main` with `version` set and all three repository variables set; otherwise as
`econumo-windows-msix-smoke` (a partial set mixes in the defaults and is labelled `-smoke` too).
The logs and screenshots are `econumo-windows-msstore-smoke-logs`. A `version` naming a
published release packages that release's tag, which must already contain this packaging. A
`version` with no release and no tag packages the `main` head stamped with it: a Store-only
update (each new package needs a higher version than the live one) without a GitHub release.
A tag without a published release is refused.

Repository variables (plain values, not secrets; Partner Center, the app, Product
management, Product identity):

| Variable | Partner Center field | Default (branch smoke only) |
| --- | --- | --- |
| `MSSTORE_IDENTITY_NAME` | Package/Identity/Name | `Econumo.Dev` |
| `MSSTORE_PUBLISHER` | Package/Identity/Publisher (`CN=…`) | `CN=EconumoDev` |
| `MSSTORE_PUBLISHER_DISPLAY_NAME` | Package/Properties/PublisherDisplayName | `Econumo` |

### Moving data between builds

For a tester moving from the dmg to the Mac App Store build, or from the installer to the
Microsoft Store build (or back). The users, passwords and data move with the database; each
user signs in again, and the Claude Desktop config must be copied again.

1. Open the new build once, so its data folder exists, then quit it again. Quit the old app
   too (and Claude Desktop, which may keep `Econumo mcp` running), so both are closed before
   the snapshot.
2. Make a snapshot of the old database into a fresh file. Do not copy the bare file: data
   still in the write-ahead log would be lost.

   ```bash
   sqlite3 "<old folder>/econumo.sqlite" "VACUUM INTO '<snapshot>'"
   ```

   macOS ships `sqlite3`; on Windows use `sqlite3.exe` from sqlite.org's command-line tools.
   `<snapshot>` must not exist yet.
3. In the new data folder, move `econumo.sqlite` and any `econumo.sqlite-wal` and
   `econumo.sqlite-shm` aside (to another folder, or rename them).
4. Put the snapshot in the new data folder as `econumo.sqlite`, and open the new build.

The folders are in the table under "The data folder". On a Mac the container is easiest to
reach from Terminal; on Windows paste the path into Explorer's address bar.

## Release assets

Releases do not attach the desktop downloads yet: Publish Release does not start the desktop
workflows. The machinery is ready for when they should. Run `desktop-mac.yml` or
`desktop-windows.yml` from `main` with `release_tag` set to a published release; the run
checks that the tag's commit is on `main`, or on a `release/*` branch whose rules block deletion
and force-pushes, builds the direct download of that commit and attaches it. The branch part
needs a repository ruleset on `refs/heads/release/*` with the `deletion` and `non_fast_forward`
rules; without it, a hotfix tag that is not on `main` is refused. The Store builds of a
published release make the same check. The assets:

- `Econumo-<tag>.dmg`: signed with the Developer ID, notarized and stapled, analytics on.
- `Econumo-Setup-<tag>.exe`: attached only after the installer smoke passes. It is unsigned
  unless the `WINDOWS_SIGN_CMD` secret is set (SmartScreen warns on first launch) and is
  stamped with analytics off.

An asset that is already there is left alone, so a second run for one tag changes nothing. A
half-uploaded asset (state `starter`) is never replaced: it blocks every later run for that
tag until it is deleted by hand (`gh release delete-asset <tag> <file>`). Releases up to v1.8.1
contain no desktop app: a run for such a tag ends green with a notice and attaches nothing.
Store builds are never attached.

## Submission check-lists

These are owner actions; nothing in CI does them. The live listing text, screenshots and store answers are
kept in `docs/stores/`.

### Mac App Store

1. In the Apple Developer account: register the explicit id `com.econumo.app`, create
   the Apple Distribution and Mac Installer Distribution certificates and a Mac App Store
   provisioning profile for that id. Store them as the secrets above.
2. Create the app record in App Store Connect (name Econumo, platform macOS, id
   `com.econumo.app`, free, category Finance) and set `MAS_APPLE_ID`. The iPhone/iPad app is
   added to this record later with "Add Platform", never as a record of its own.
3. Encryption: `deploy/desktop/macos/Info.plist` leaves `ITSAppUsesNonExemptEncryption` out
   (true requires the code of export documentation already filed with Apple, else the upload
   fails with ITMS 90592), so App Store Connect asks about each build. The binary carries Go's
   TLS and AES, so the answer is "Standard encryption
   algorithms instead of, or in addition to, using or accessing the encryption within Apple's
   operating system", then whether the app is available in France. France is left out of the
   availability until a declaration to ANSSI is on file; answering yes asks for that document.
4. Check that the release to submit contains PR #513 (Delete my data; it is on `main`), then
   dispatch `desktop-mac.yml` from `main` with `channel: mas`, `version: <that release>` and
   `upload: true`.
5. Install that build from TestFlight on a Mac and repeat the smoke's steps by hand: first
   launch, create a user (the usage-data line shows), quit and reopen (still signed in), data
   in the container and none in `~/Library/Application Support/Econumo`, a second launch from
   Terminal prints "Econumo is already running", `user:change-password` from Terminal.
   Then what the smoke cannot do:
   - a CSV export lands in Downloads;
   - the CSV import opens through the picker;
   - Claude Desktop as the launcher makes an authenticated tool call with the config from
     Connected apps.
6. Test Delete my data in that build: a user with a password and one without, the last user,
   with Downloads access refused (the window says "The download failed", and the user can
   still be deleted), and what the other user of a shared budget keeps.
7. Privacy label: at least a user id and product interaction, used for analytics and linked
   to the user. Check first what else the build sends: the feedback form (its text and an
   optional email) and the daily exchange-rate request (the base code only). Link the
   privacy policy in the listing.
8. Review notes (adapt):

   > Econumo is a personal budgeting app. On first launch the user chooses where to use it:
   > on this Mac (all data stays here) or Econumo Cloud (the same app, hosted on the web). It provides no
   > financial service: it records what the user types or imports from a file. The app runs
   > a small web server bound to 127.0.0.1 only, inside the app, and shows it in its window;
   > every screen uses it (hence `network.server`). Nothing listens on other addresses.
   >
   > To try it offline: open the app, create a user (name, any email, no password), add an
   > account and a few transactions, open Budget and set a plan. The email is only an identity
   > for a later move to a server; the app sends no email. The screen that creates a user says the app
   > shares anonymous usage data, which each user can turn off in Settings. Settings,
   > Personal settings, Delete my data removes a user and its data.
   >
   > Econumo Cloud is a free companion to a paid web-based tool (guideline 3.1.3(f)): the app
   > shows no purchase, plan, price or call to action to buy, in any state. To see an expired
   > account: sign in to Econumo Cloud with the review account (given in the review details),
   > whose access has ended. The window shows only "Your account is read-only — you can view
   > and export your data, but not add or change it". Settings, Profile, Delete my data deletes
   > the account.
   >
   > ENTITLEMENT com.apple.security.network.server
   > Econumo's interface is served by a local web server that runs inside the app process. On
   > launch it binds a listening socket on 127.0.0.1 (loopback only, a random port) and the
   > app's own WKWebView window loads every screen from it. The bundled command-line tool and
   > the stdio relay for local AI assistants also connect to it. It never listens on any other
   > interface and accepts no connections from other computers. Without this entitlement the
   > sandbox blocks the listening socket and the window stays empty. The app also uses
   > com.apple.security.network.client for that loopback connection and to fetch currency
   > exchange rates.

   Keep the ENTITLEMENT paragraph: Apple's automated check rejected 1.9.1 for
   `network.server` "without matching functionality" until the notes named the entitlement
   and a reply to App Review repeated it.
9. Submit for review in App Store Connect.

### Microsoft Store

1. Reserve the name in Partner Center (individual account; check policy 10.14 at this point),
   then copy Package/Identity/Name, Package/Identity/Publisher and
   Package/Properties/PublisherDisplayName into the three `MSSTORE_*` repository variables.
2. Dispatch `desktop-windows.yml` from `main` with `channel: msstore` and `version: <release>`
   (a release containing PR #513); download `econumo-windows-msix`.
3. Upload it to a new submission. Justify `runFullTrust`: "Econumo is a Win32 desktop app: a
   native window around a local web server bound to 127.0.0.1, a command-line interface for
   account recovery, and a stdio relay that local AI apps start through the execution alias."
4. Put the WebView2 requirement at the top of the listing: "Requires the Microsoft Edge
   WebView2 Runtime (included in Windows 11 and in up-to-date Windows 10)." Link the privacy
   policy.
5. Use the same review notes as for the Mac (loopback listener, offline walkthrough, the
   local email, the usage-data notice, the Cloud choice). Declare
   the third-party checkout: Econumo Cloud subscriptions are bought on the website, outside
   the app, and the app links to it.
6. Once Partner Center has validated the package, install the certified build from the Store
   and check: a Windows 10 PC, a PC without the WebView2 Runtime (the message and Microsoft's
   download page), CSV export and import, `user:change-password` through the alias path in
   Terminal, Claude Desktop making an authenticated tool call with the config from Connected
   apps, Delete my data as on the Mac, and uninstall removing the data folder.
7. Submit for certification.

### Both

- Link `Econumo-<tag>.dmg` and `Econumo-Setup-<tag>.exe` from the econumo.com release page
  that the update notice opens, once a release carries them.

### Not exercised yet

What CI has not run, because the secrets or accounts do not exist yet or the path runs only
from `main`:

- the Mac store signing, `desktop-mac-store`, the pkg artifact and the App Store Connect
  upload and build-status query (no store secrets);
- an MSIX with the real Partner Center identity (`econumo-windows-msix`), and Partner Center's
  own validation of the manifest (eleven languages, no PRI);
- the release-asset path (a `release_tag` run from `main`, the upload of the dmg and the
  installer) and a store `version` build from `main`;
- Claude Desktop itself as the relay's parent, export to Downloads and the import picker in a
  sandboxed build, a TestFlight build, Windows 10, a PC without WebView2, the "download
  failed" alert.

## Mac check-list (the spike)

Run these on the MacBook after `make desktop-mac && open dist/desktop/Econumo.app`. If
downloads or file picking cannot work in the web view, stop and report it.

1. Create an account, add a transaction, quit with ⌘Q, then reopen. You are still signed in
   and the data is there.
2. ⌘C and ⌘V work in a text field. ⌘W closes the window, and a click on the Dock icon
   brings it back.
3. A CSV export lands in `~/Downloads` and is revealed in Finder.
4. The file picker of the CSV import opens and the import works.
5. The What's new link opens in the default browser.
6. `lsof -iTCP -sTCP:LISTEN | grep Econumo` shows `127.0.0.1` only.
7. Running `dist/desktop/Econumo.app/Contents/MacOS/Econumo` from Terminal while the app
   runs prints "already running".
8. `make desktop-mac-dmg` (with `SIGN_IDENTITY` and one notarization route exported) ends
   with its `spctl` check passing;
   `spctl -a -vv dist/desktop/Econumo.app` says "Notarized Developer ID"; the app dragged
   out of the dmg on another Mac (or offline) opens without a Gatekeeper prompt
   beyond the first-open one. With the npm `create-dmg` installed, the make output shows
   it built the dmg (not the `hdiutil` fallback).
9. Open the app straight from the dmg or Downloads, without moving it to /Applications.
   App Translocation runs it from a random path that changes on every launch, so
   `DESKTOP_EXECUTABLE` changes with it and the Claude Desktop snippet breaks. Install to
   /Applications first.
10. A startup failure does not show a window: the app just quits. The reason is only in
    `logs/econumo.log` in the data folder.
11. A second launch from Terminal prints "already running" and exits. Double-clicking the
    app while it runs brings the running one forward (LaunchServices does that, not the
    binary).

Also check these. They could not be checked when the shell was written:

- The CSV export keeps its `blob:` URL alive for 60 s after the click
  (`web/src/lib/download.ts`), because WebKit fetches it late. If the download still fails
  with a WebKitBlobResource error, the cause is somewhere else.
- The Settings footer's API docs link (`target=_blank`) opens
  `http://127.0.0.1:<port>/api/doc` in the default browser, and the app window stays on the
  SPA.
- On the first download, macOS may ask for access to the Downloads folder.
- Whether the page loads without the ATS key (see Info.plist).
- Whether macOS shows a firewall prompt for the loopback listener. It should not.
- That `make` 3.81 (the version macOS ships) asks gh for the version once.
- That `sips` can resize the palette (8-bit colormap) PNG icon, and that `iconutil`
  accepts an iconset without the 1024 px image.
- If the server stops unexpectedly, the app quits. The reason is in `logs/econumo.log`.
- After the page's web process crashes, or after a forced reload, the window still shows the
  profiles (the desktop key in sessionStorage survives). If it falls back to the email
  sign-in instead, note it.

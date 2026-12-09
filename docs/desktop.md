# Econumo desktop app (macOS, Windows)

The desktop app is the Econumo server running on a loopback port, shown in a native window.
It is built from `cmd/desktop`; the design is
`docs/superpowers/specs/2026-12-01-desktop-app-design.md` (Windows:
`docs/superpowers/specs/2026-12-05-desktop-windows-design.md`). The Mac app is built on a Mac,
by hand or by the manual **Desktop (macOS dmg)** workflow (see "Building in CI"); the Windows
installer builds on any OS (see "Windows"). Neither is attached to releases or published to
R2. Everything below the Windows section applies to both, with the Windows paths given there.

## Building

You need a Mac with:

- the Xcode command line tools (`xcode-select --install`), for cgo, `lipo`, `codesign`,
  `sips`, `iconutil`, `hdiutil`, `ditto` and `xcrun notarytool`/`stapler`;
- Go (the toolchain `go.mod` asks for) and pnpm;
- `gh`, signed in, for the version stamp. Without it the build is stamped `dev`.

| Command | Result |
| --- | --- |
| `make desktop-run` | Builds the SPA, then runs `cmd/desktop` with `go run` (no bundle, no icon). |
| `make desktop-mac` | `dist/desktop/Econumo.app`: universal (arm64 + x86_64), ad-hoc signed, runs on the Mac that built it. |
| `make desktop-mac-dmg` | Signs `Econumo.app` with the Developer ID, builds `dist/desktop/Econumo-<version>.dmg`, signs, notarizes and staples it, then checks it with `spctl`. `make desktop-mac-dist` is an alias. |

On another OS each target stops with a "macOS only" message.

The version is stamped like an edge build: `VERSION` is the highest published GitHub
release (`.github/scripts/latest-release.sh`) and `VERSION_REF` is the commit. Override
it with `DESKTOP_VERSION=vX.Y.Z`. The bundle's `CFBundleShortVersionString` is that
version without the `v`, or `0.0.0` for a `dev` build.

The icon is built during the build from `web/public/icons/android-chrome-512x512.png`
(`sips` writes the `.iconset`, `iconutil` turns it into `Econumo.icns`). No `.icns` is
committed.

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

The entitlements file is empty. The app is not sandboxed: the sandbox would move the data
folder into `~/Library/Containers/…`, where the CLI and the MCP relay could not find it.
WebKit's JIT runs in WebKit's own processes, and the Go runtime writes no executable
memory, so the hardened runtime should need no exceptions. If notarization or launch fails
without one, add only that entitlement and record it here with the reason.

| Entitlement | Why |
| --- | --- |
| (none) | |

### Info.plist

`deploy/desktop/macos/Info.plist` is a template: the build replaces `__VERSION__`.
`NSAppTransportSecurity` → `NSAllowsLocalNetworking` is a guard so the web view may load the
plain-http `http://127.0.0.1:<port>` page. It is not yet known whether that page loads
without it.

## Building in CI

`.github/workflows/desktop-mac.yml` ("Desktop (macOS dmg)") runs only when started by hand:
GitHub, Actions, Desktop (macOS dmg), Run workflow, pick the branch, optionally a version
(`vX.Y.Z`; empty means the highest published release). On a macOS runner it imports the
certificate into a throwaway keychain, writes the App Store Connect key to a temp file and
runs the same `make desktop-mac-dmg`. The dmg is attached to the run as the
`econumo-macos-dmg` artifact for 30 days.

Repository secrets (Settings, Secrets and variables, Actions):

| Secret | Value |
| --- | --- |
| `SIGN_IDENTITY` | The certificate's full name, as for a local build. |
| `MACOS_CERTIFICATE_P12` | The Developer ID Application certificate with its private key, exported as `.p12` and base64-encoded. |
| `MACOS_CERTIFICATE_PASSWORD` | The password chosen when exporting that `.p12`. |
| `ASC_KEY_ID` | The App Store Connect API key id. |
| `ASC_ISSUER_ID` | The App Store Connect issuer id. |
| `ASC_KEY_P8` | The full text of the key's `AuthKey_<id>.p8` file. |

## Windows

`Econumo.exe` is the same `cmd/desktop` binary built for Windows x64 with no cgo: a Win32
window hosting Edge WebView2 through `github.com/wailsapp/go-webview2` (bindings only, not the
Wails framework). It ships in a per-user installer, `Econumo-Setup-<version>.exe`.

### Building

You need Go, pnpm and NSIS (`apt install nsis`, or `brew install makensis`). It runs on Linux
and macOS; no Windows machine is needed.

| Command | Result |
| --- | --- |
| `make desktop-windows` | Builds the SPA, `dist/desktop/windows/Econumo.exe` (`-H windowsgui`, so no console window) and `dist/desktop/Econumo-Setup-<version>.exe`. |

The version is stamped as for the Mac build. The exe's icon, version info and manifest
(per-monitor DPI v2, common controls v6, long paths) are compiled into a `.syso` by
`go-winres` (run with `go run` at build time, from `deploy/desktop/windows/winres.json`) and
deleted after the build; the installer's own `.ico` comes from
`deploy/desktop/windows/mkico`. Neither is committed.

Builds are unsigned, so Windows SmartScreen shows "Windows protected your PC" on the first
launch of the installer: More info, Run anyway. To sign, export `WINDOWS_SIGN_CMD`: a command
the build runs with the file path appended, on `Econumo.exe` and on the finished installer
(for example a `jsign` call for Azure Trusted Signing, or `osslsigncode` with a `.pfx`). It is
read only from the environment and never printed.

### The installer

`deploy/desktop/windows/econumo.nsi`. No admin rights: it installs to
`%LOCALAPPDATA%\Programs\Econumo`, adds a Start menu shortcut (a desktop shortcut is a
checkbox on the last page) and registers an uninstaller under "Installed apps". Installing a
newer build over an older one replaces the exe; if Econumo is running, it asks you to close
Econumo and quit any AI app that uses it (such as Claude Desktop, which keeps `Econumo.exe mcp`
running after the window is closed), then retry. `/S` installs silently. Uninstalling removes the program and shortcuts and keeps
the data folder.

### How it differs from the Mac app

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

`.github/workflows/desktop-windows.yml` ("Desktop (Windows installer)") runs only when started
by hand, with the same optional version input as the Mac workflow. It builds the installer on
Linux (artifact `econumo-windows-installer`, 30 days), then on a Windows runner installs it
silently, runs the Go smoke tests against the installed exe (`TestSmoke_*` in `cmd/desktop`:
`version` prints in a real console and into a redirected file; a second launch while the
first holds the lock without a window exits 0 silently), launches it, checks `/health`, takes
a screenshot, launches it a second time (that copy must exit at once), checks the CLI and the
MCP relay over pipes, closes the window (the app must quit with 0 and remove `listening`) and
uninstalls it (the data must stay). The screenshot and logs are the
`econumo-windows-smoke` artifact. The optional `WINDOWS_SIGN_CMD` secret signs the build.
`go-tests.yml` also runs `cmd/desktop`'s tests on Windows on every push that touches it.

## The data folder

Everything lives in `~/Library/Application Support/Econumo` (Windows: `%LOCALAPPDATA%\Econumo`):

| Path | What |
| --- | --- |
| `econumo.sqlite` | The database (SQLite). |
| `port` | The loopback port chosen for the next launch, kept across launches so the web view keeps its origin (sign-in and cached data). If the port is taken, a new one is chosen and you sign in again. No data is lost. Only the app reads it. |
| `listening` | The port the app's server is bound to. Written once the server listens, removed when the app quits. The MCP relay (`Econumo mcp`) connects only when this file exists and the app holds `econumo.lock`; it never uses `port`, which can name a port another program holds while the app is starting. |
| `econumo.lock` | Held while the app runs. A second launch prints "Econumo is already running" and exits (Windows: it brings the running window forward instead, see "How it differs from the Mac app"). |
| `logs/econumo.log` | Errors only. Start the binary from Terminal with `ECONUMO_LOG_LEVEL=info` (or `debug`) for more. Rotated to `econumo.log.1` above 10 MB at launch. |
| `backups/econumo-<date>-<time>.sqlite` | A copy of the database made at each start, before migrations. The last 7 are kept. |

To restore a backup, quit the app, then copy the backup over `econumo.sqlite`.

The window's web data (session token, cached transactions) is in WebKit's default data store
for the app, not in this folder.

## Updating

There is no auto-update yet. When a newer release is published, the app shows the usual
"Econumo <version> is out" notice (sidebar and Settings); it opens the release notes on
econumo.com, which link the dmg. Download it, quit Econumo, and drag the new `Econumo.app`
into `/Applications` over the old one. The data folder is untouched; the next launch takes a
backup and runs the database migrations. There is no downgrade: an older build may refuse a
database a newer one has migrated (restore a file from `backups/` for that).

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
data folder:

```bash
/Applications/Econumo.app/Contents/MacOS/Econumo help
/Applications/Econumo.app/Contents/MacOS/Econumo user:change-password <email> <new-password>
/Applications/Econumo.app/Contents/MacOS/Econumo user:change-email <old-email> <new-email>
```

The desktop app sends no email, so "Forgot password" is not offered. If you forget your
password, use `user:change-password`. If you need to change your email, use
`user:change-email`. Commands are safe while the app runs: the database waits up to 5 s
for the other process before a write fails.

## Mac check-list (the spike)

Run these on the MacBook after `make desktop-mac && open dist/desktop/Econumo.app`. If
downloads or file picking cannot work in the web view, stop and report it.

1. Create an account, add a transaction, quit with ⌘Q, then reopen. You are still signed in
   and the data is there.
2. ⌘C and ⌘V work in a text field. ⌘W closes the window, and a click on the Dock icon
   brings it back.
3. A CSV export lands in `~/Downloads` and is revealed in Finder.
4. The file picker of the CSV import opens and the import works.
5. The What's new and SimpleFIN bridge links open in the default browser.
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

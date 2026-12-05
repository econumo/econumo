# Econumo desktop app (macOS)

`Econumo.app` is the Econumo server running on a loopback port, shown in a native window.
It is built from `cmd/desktop`; the design is
`docs/superpowers/specs/2026-12-01-desktop-app-design.md`. Desktop builds are made by hand on
a Mac. They are not attached to releases, not published to R2 and not built by any workflow.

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

| Variable | Default | Use |
| --- | --- | --- |
| `DESKTOP_SIGN_IDENTITY` | (unset, required) | The signing certificate's full name, e.g. `Developer ID Application: <name> (<team id>)`. |
| `DESKTOP_TEAM_ID` | (unset; required without a profile) | The team for `notarytool --apple-id`. |
| `DESKTOP_NOTARY_PROFILE` | (unset) | A keychain profile made with `xcrun notarytool store-credentials`. When set, it is used and the next two are not needed. |
| `DESKTOP_APPLE_ID` | (unset) | The Apple ID that notarizes. |
| `DESKTOP_APP_PASSWORD` | (unset) | An app-specific password for that Apple ID, made at appleid.apple.com (Sign-In and Security, App-Specific Passwords). |

Notarization credentials are never in the repo. Without a profile, export both
`DESKTOP_APPLE_ID` and `DESKTOP_APP_PASSWORD` in the shell rather than passing them as
`make` arguments; the recipe hands the password to `notarytool` as a shell variable, so
make's output (and `make -n`) never shows it. With neither a profile nor both variables,
the target stops before building.

One-time setup:

1. Install a "Developer ID Application" certificate in your login keychain (Xcode,
   Settings, Accounts, Manage Certificates). `security find-identity -v -p codesigning` shows
   its full name; export it as `DESKTOP_SIGN_IDENTITY`, and its team id as `DESKTOP_TEAM_ID`.
2. Either store a keychain profile once:

   ```bash
   xcrun notarytool store-credentials econumo --apple-id <apple-id> --team-id <team-id>
   ```

   or export the Apple ID and an app-specific password in the shell that runs make.

Then run one of:

```bash
make desktop-mac-dmg DESKTOP_NOTARY_PROFILE=econumo

export DESKTOP_APPLE_ID=<apple-id> DESKTOP_APP_PASSWORD=<app-specific-password>
make desktop-mac-dmg
```

The app is signed with the hardened runtime and `deploy/desktop/macos/Econumo.entitlements`.
If notarization is refused, `xcrun notarytool log <submission-id> --keychain-profile econumo`
(or `--apple-id`, `--password` and `--team-id` instead of the profile) shows why.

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

## The data folder

Everything lives in `~/Library/Application Support/Econumo`:

| Path | What |
| --- | --- |
| `econumo.sqlite` | The database (SQLite). |
| `port` | The loopback port chosen for the next launch, kept across launches so the web view keeps its origin (sign-in and cached data). If the port is taken, a new one is chosen and you sign in again. No data is lost. Only the app reads it. |
| `listening` | The port the app's server is bound to. Written once the server listens, removed when the app quits. The MCP relay (`Econumo mcp`) connects only when this file exists and the app holds `econumo.lock`; it never uses `port`, which can name a port another program holds while the app is starting. |
| `econumo.lock` | Held while the app runs. A second launch prints "Econumo is already running" and exits. |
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
8. `make desktop-mac-dmg` (with `DESKTOP_NOTARY_PROFILE`, or `DESKTOP_APPLE_ID` and
   `DESKTOP_APP_PASSWORD` exported) ends with its `spctl` check passing;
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

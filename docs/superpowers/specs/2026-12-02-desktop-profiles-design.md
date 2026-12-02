# Desktop profiles, auto-connect and a per-user app lock

Status: approved, 2026-12-02. Follow-up to the desktop app (PR #536,
`2026-12-01-desktop-app-design.md`); built on a branch stacked on it.

## Intent

The desktop app runs Econumo on one computer. One person, or a household sharing one macOS
account, uses it. A login screen with an email and a mandatory password, no way to recover it
(no email is ever sent), and invite codes between people sitting at the same machine all feel
like a server product. The desktop app should open like a desktop app: pick your profile, or
create one, and go.

Two pieces generalise and help servers too, so they are built for both:

- **Auto-connect** (`ECONUMO_AUTO_CONNECT`): new users are connected to every existing user.
  Useful for a family self-hosted instance; the desktop app turns it on.
- **Per-user app lock**: the device lock (PIN or pattern) belongs to a user on that device,
  not to the device, everywhere.

## Goals

- Desktop opens on a **profile screen**: first run "Create your profile" (Name, Email, optional
  Password); later the install's profiles as tiles plus "Add profile".
- A profile without a password opens with one click; one with a password asks for it.
- Profiles are ordinary users; every Econumo feature works per profile as today.
- New profiles are connected to all existing profiles automatically, so sharing an account or
  budget between household members needs no invite code.
- Each profile has its own app lock; switching profiles keeps every lock.

## Non-goals

- Exchange rates (still postponed), auto-update, Windows.
- Changing email on desktop (stays hidden; CLI `user:change-email`).
- Deleting a profile from the profile screen (later; renaming is the existing name setting, and
  `user:deactivate` hides a profile). (My call.)
- A sharing on/off flag (`ECONUMO_SHARING`): not needed once profiles auto-connect. Dropped.
- Any change to how a server signs people in.

## Anti-goals

- A passwordless "open profile" or "create profile" that another program, another macOS user
  on the same Mac, or a web page could call. The loopback port is reachable by every local
  user; only the app's own window may use these.
- Auto-connect silently connecting users that already exist when the flag is switched on.
- Server-mode wire changes: apiparity/mcpparity goldens unchanged with the defaults
  (`ECONUMO_AUTO_CONNECT` off, server mode).
- Anyone losing an existing app lock in the migration to per-user locks.

## Approaches

How a passwordless profile is opened safely (the only real design choice; the rest follows the
conversation):

- **A. Per-launch desktop key, chosen.** `cmd/desktop` creates a random key at each launch,
  gives it to the server in config and to its own window in the URL fragment. The desktop-only
  profile routes require it in a header. Other local programs never see it: it is not in the
  environment, argv or any file.
- **B. Reuse login with an empty password.** No new routes, but anyone on loopback could open
  any passwordless profile. Rejected (anti-goal).
- **C. A cookie the shell sets in WKWebView.** Needs per-OS native cookie code in every shell
  (macOS now, Windows later) and still needs a server-side secret. More moving parts than A for
  the same guarantee. Rejected.

## Decisions

### 1. Auto-connect (`ECONUMO_AUTO_CONNECT`, both modes)

- New bool config, strict parse, default `false` on servers; `ApplyDesktopMode` forces `true`.
  Documented in `docs/full.env.example`.
- When on, `user.persistNewUser` (the single creation point used by registration, CLI
  `user:create`, external Google/Apple/OIDC provisioning, and desktop profile creation) connects
  the new user to every existing **active** user, inside the same database transaction as the
  user insert. Deactivated users are skipped.
- Dependency rule: the user feature declares a small port (e.g. `AutoConnector`), wired in
  `internal/server` (`glue_user_autoconnect.go`) to the connection feature's existing
  `ConnectUsers`. The comment on `persistNewUser` ("New users are never auto-connected") changes
  accordingly.
- Users that existed before the flag was switched on are not touched. A new CLI command
  `connection:connect-all` connects every pair of active users that is not yet connected
  (idempotent, prints how many connections it created). Both connect by looping the existing
  `ConnectUsers`; one insert per existing active user is fine at the instance sizes that would
  turn this on. (My call.)
- A connection exposes only what a normal connection does (name, avatar, appearing in share
  pickers); accounts and budgets still need an explicit share.
- On servers the Connections page and invite codes stay as they are even with the flag on
  (people can still connect to users outside the instance). Desktop mode hides them (section 4).

### 2. Desktop key and profile routes (desktop mode only)

- `cmd/desktop` generates 32 random bytes per launch (base64url), sets `Config.DesktopKey`
  (no env var, never logged) and loads the window at `http://127.0.0.1:<port>/#desktop-key=<key>`.
- The SPA reads the fragment at boot, keeps the key in `sessionStorage`, and removes the
  fragment from the URL with `history.replaceState`. The macOS shell keeps one WKWebView for the
  app's life (closing the window hides it; a Dock click shows the same view), so the key survives
  ⌘R and window close. Any shell path that creates a new web view must load
  `/#desktop-key=<key>` again from the key Go holds.
- Without a key (for example `http://127.0.0.1:<port>` opened in an ordinary browser tab) the
  profile screen is not shown; the SPA shows the email + password sign-in, which still works for
  profiles that have a password. (My call.)
- New routes live on their own path, `/api/v1/desktop/…` (a dedicated `desktop` module, not
  added to `user`), and are mounted only in desktop mode: on a server the whole `/api/v1/desktop/`
  prefix does not exist, so the server route set and goldens are unchanged. (User decision.)
  The use cases that touch credentials stay in the `user` feature (it owns authentication); the
  `desktop` package holds the routes, the key check and thin handlers, reaching `user` through
  a port wired in `internal/server`, per the dependency rule. Each requires header `X-Econumo-Desktop-Key` equal to `DesktopKey`
  (constant-time compare); missing or wrong -> the frozen 401 "Invalid access token".
  - `GET /api/v1/desktop/get-profile-list` -> active users: `id`, `name`, `avatar`,
    `hasPassword`. No emails.
  - `POST /api/v1/desktop/open-profile` `{id, password?}` -> `{token, user}` (the login shape). A
    profile without a password opens as is; a profile with one requires the correct password,
    checked like `login` (same hash verification and same wrong-password error). Rate limiting
    counts wrong passwords per profile id (every caller is loopback, so IP adds nothing);
    passwordless opens are not counted. (My call.) This keeps emails out of the window entirely.
  - `POST /api/v1/desktop/create-profile` `{name, email, password?}` -> `{token, user}`. Creates
    the user through the same path as registration (`persistNewUser`): password given -> argon2id
    user, absent/empty -> passwordless (`AlgorithmNone`); no trial, no verification, auto-connect
    applies. Same name/email/password validation rules and messages as registration.
- Desktop mode now forces `AllowRegistration = false` (it forced `true` before this change):
  `create-profile` replaces self-registration, so no program without the key can create a user
  that auto-connect would join to every profile. (My call.)
- The existing `login` route keeps working in desktop mode (CLI-made or copied users can still
  sign in by email), but the profile screen does not use it.
- `POST /api/v1/desktop/set-password` `{password}` (authenticated, desktop mode only): a
  passwordless profile sets a password directly. On a server, passwordless users keep setting
  one through the emailed code, as today.
- `POST /api/v1/desktop/remove-password` `{password}` (authenticated, desktop mode only): a profile
  with a password removes it after confirming the current one (wrong password -> the same error
  as `update-password`). The user becomes passwordless (`AlgorithmNone`, no hash). It is a
  credential change like `update-password`: taken under the user row lock, it bumps
  `credentials_generation` and revokes the user's other sessions, keeping the current one and
  PATs. Not available on a server (a passwordless server account would have no way to sign in
  without a provider).
- Sessions minted here are ordinary `session` tokens (sliding 30 days).
- These routes are not exposed through MCP and are listed in apiparity scenarios only if the
  harness can run desktop mode; otherwise a dedicated test in `internal/server` covers them and
  the apiparity route guard is taught that they exist only in desktop mode (builder's call on
  the mechanism; goldens stay unchanged).

### 3. Profile screen (SPA, desktop mode)

- Replaces the sign-in and registration pages in desktop mode (routes redirect to it).
- No profiles yet: "Create your profile" form: Name, Email (helper text: only your identity if
  you later move to a server; nothing is sent to it), Password (optional, with a line saying a
  forgotten password can only be reset from Terminal). Submits `create-profile`.
- Profiles exist: tiles (avatar + name, a lock icon when the profile has a password), "Add
  profile" (the same form). Picking a passwordless profile calls `open-profile` with its id; one
  with a password shows a password field for that profile and calls `open-profile` with the id
  and the password.
- Sketch:

```
          Econumo
   Who is using Econumo?

   [ (A) Anna ]  [ (D) Dmitry 🔒 ]  [ + Add profile ]
```

- Settings: "Sign out" becomes "Switch profile" in desktop mode. It is today's sign-out path
  (`logout-user` revokes the session server-side; the client clears the token, the query cache
  and the IndexedDB transaction store, and bumps the epoch), except that it keeps every app lock
  and returns to the profile screen. Relaunching without switching reopens the last profile with
  its stored session, behind that profile's lock. (My call.) "Set a password" appears for passwordless profiles
  (calls `set-password`); "Change password" and "Remove password" (asks for the current
  password, calls `remove-password`) for profiles with one. After removing it, the profile's tile
  loses its lock icon and opens with one click.
- Connections page and invite codes hidden in desktop mode; share dialogs keep working off the
  connection list (every local profile is connected).
- New user actions fire `METRICS` events (create profile, open profile, switch profile, set
  password, remove password); strings in all 11 catalogues; the regression plan's desktop section is updated.

### 4. Per-user app lock (both modes)

- Lock config and attempt counter move from the device keys (`econumo.appLock`,
  `econumo.appLock.attempts`) to per-user keys (`econumo.appLock.<userId>`,
  `econumo.appLock.attempts.<userId>`). The per-tab `fresh`/`seen` sessionStorage markers stay
  per tab but record the user id they were set for, so a switch to another user never skips that
  user's lock.
- The gate (`RequireAuth`) needs the signed-in user's id before rendering anything: it is stored
  alongside the token at every sign-in/open-profile, so the lock applies before data is shown.
- Sessions from before the update have a token but no stored id. The gate takes the id from the
  persisted current-user query cache; if that is unavailable (cache cleared, offline first start)
  and a legacy device lock exists, it shows the lock screen against the legacy lock, fails
  closed, and finishes the migration once the id is known. (My call.)
- Signing out (server) and switching profile (desktop) keep the user's lock. "Forgot PIN" still
  signs out and removes that user's lock, as today.
- Migration: on the first load after the update, a legacy device lock is moved to the signed-in
  user's key; with nobody signed in, it moves to the next user who signs in on that device (on
  desktop, whoever opens a profile first; acceptable because desktop builds have only existed
  for testing). No lock is dropped. (My call.)

### 5. Existing databases

- A desktop database with several users (or one copied from a server) shows them all as
  profiles; users with a password ask for it.
- Auto-connect does not run for them retroactively (use `connection:connect-all`).

## Testing

- Go: auto-connect in each creation path (register, CLI, external provisioning, create-profile),
  inactive users skipped, same transaction (a failed insert creates no connections), flag off =
  today; `connection:connect-all` idempotent; desktop routes refuse a missing/wrong key with the
  frozen 401, are not mounted in server mode, open-profile refuses a password profile,
  create-profile with and without a password; set-password and remove-password desktop-only;
  remove-password refuses a wrong current password, revokes other sessions, keeps the current
  one, and the profile then opens without a password.
- apiparity/mcpparity goldens unchanged.
- Web: profile screen states (no profiles, tiles, password prompt), the key read from the
  fragment and stripped, Switch profile keeps locks, per-user lock keys and the migration,
  lock applies per user after a switch.
- Mac: two profiles, one with a password and a PIN, the other without; switch both ways; share a
  budget between them without an invite code; relaunch opens the last profile behind its lock.

## Left to the builder

- The `desktop` package layout and its port names, the port name for auto-connect, and how `RequireAuth` reads the stored user id.
- Profile screen styling within the app's existing design language.

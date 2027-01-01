# Embedded apps

Status: design, awaiting approval. Econumo side only.

> **2026-12-09: the settings surface is dropped.** The manifest no longer has `settings`
> (the parser ignores it like any unknown key), `init` no longer carries `surface`, and
> `get-app-list` no longer returns `settings`. Econumo's own settings for an app (access,
> notification switches, Open, Uninstall, re-approval) are a popup over Settings > Apps
> (`/settings/apps/<id>` opens the list with it) and over the app itself (the header's gear,
> `?settings=1` on `/apps/<id>`, Back closes it, the app's frame stays). That popup is the
> only settings place: an app that wants settings shows them in its own page. The popup has
> no Activity section. Sections below that describe a settings surface or
> `/settings/apps/<id>` as a page are superseded.

> **2026-12-13: the consent shows only when the app is opened.** The settings popup never
> shows the consent: for an app not allowed yet it has the app's card, its address (an app
> installed by address), the description and a single Close. The row menu's Allow opens
> the app itself (`/apps/<id>`), whose page shows the consent. What the notes around this one
> say about re-approval in the popup, its consent and its Not now / Allow footer is superseded.

> **2026-12-10: list actions, popup footer, one Activity entry.** Each row of Settings >
> Apps has the categories' row menu (3 dots on desktop, a tap-on-row sheet on a phone):
> Allow (not allowed yet or changed: opens the popup's consent, never approves by itself),
> Settings (every app; the same popup), Check for updates (an app installed by address),
> and Uninstall last; no Open (the sidebar opens apps) (confirmation, then the row goes; the list stays). Uninstall
> and Check for updates live only there: the popup has no Open, Uninstall or Check for
> updates in any state. The popup's footer is Not now / Allow for the consent, Cancel / Save
> for an allowed app with notifications (the two switches are a draft; Save posts one
> `set-app-notifications` only when something changed, then closes; Cancel, X, Escape and
> Back discard it), and a single Close otherwise. An app installed by address shows its
> address (origin, read-only, labelled "App address") above Access in every state, the
> consent included; official apps do not. The Activity page is reached only from Profile >
> Security: no Apps toolbar button, no Connected apps links; its crumbs are always Settings
> > Profile. This supersedes the Activity entry points described below.

## Intent

Econumo should become software each person can shape for themselves. The route chosen for
custom UI is an app platform: a separate web app, registered as an OAuth app, is shown inside
Econumo's own shell. Econumo stays the owner of identity, data and permissions; the app owns
its pixels and its own data.

Two steps were agreed:

1. **This design: apps that live at their own address.** First the Econumo author's own
   (share, then family functions such as a calendar and a kitchen assistant), shipped
   outside Econumo's release cycle; a user can also install an app by its address.
2. **Later: user-made apps.** An app generated for one user and stored and served by Econumo
   itself. Not designed here, but step 1 must not close the door on it.

## Decided in the conversation

- Apps are embedded OAuth apps.
- An app is either **global** (registered by the operator) or **installed by a user**.
  Global apps are installed for everyone automatically and initialized for a user on their
  first run. A custom app is initialized during its installation.
- A user can uninstall any app, global ones included; uninstalling revokes its tokens.
- If an installed app has no valid approval when the user taps it, for whatever reason,
  Econumo asks them to approve it again. This one path serves global apps on first run and
  apps whose approval was lost or revoked.
- An app has three surfaces: a **launcher** (sidebar entry), a **page** (frame) and a
  **settings** view (frame).
- The launcher is drawn by Econumo, never framed: the logo, the name, an optional short
  text, and a dot on the logo while the app has notifications waiting. Tapping it loads the app's
  frame.
- When a user connects an app, the app asks for access: **read-only or full write**. Start
  with these two levels; move to per-area permissions later.
- Apps may call Econumo's API from their server and from the browser.
- There is a contract for apps: a manifest the app keeps available at all times, from which
  Econumo loads its URLs, logo and the rest.
- Uninstalling an app also ends the user's standalone connection to it.
- A global app the user uninstalled stays in the same Apps section and comes back with one
  click.
- Every app has a settings page in Econumo: its settings frame plus the uninstall action.
- Users can install apps by address by default; it is their choice.
- Launchers have one form, the big slot that looks like an account: an "Apps" group under
  the account folders, each app drawn like an account (row on desktop, tile on phones).
  There are no small icon launchers. The user rearranges the list in the Apps settings. Settled on
  mockups made from the running app.
- There is an audit log so the user can see what apps do. Everything is stored, reads
  included; the user is shown each write and a daily summary of reads.
- An app can send the user notifications, delivered through the channels the user set up
  for Econumo's own notifications. On that app's settings page in Econumo the user controls
  two things separately: whether the app's notifications are sent, and whether the dot is
  shown on the launcher.
- Shares are created from inside Econumo (share's page surface).
- An app uses its own token. The frame is given something by the shell that the app
  validates on its end; the choice made is a one-time code the app redeems with Econumo
  (approach A below).

Everything else in this document is the designer's call unless marked otherwise.

## Goals

- A global app with a manifest shows its launcher to every user with no action from them.
  The first tap asks for the access the app requests; after approval the app runs.
- A user can install an app by its address, approving it in the same flow, and can
  uninstall any app.
- A frame learns who the user is, and the app gets its own access and refresh tokens,
  without redirects, popups or anything stored in the frame, so it works in Safari and in
  the iPhone home-screen PWA. The app keeps working with its tokens after the frame closes.
- An app approved for write access can call the API as the user, except the routes closed to
  every app.
- Every API route is classified for app access, enforced by a guard test, so the later move
  to per-area permissions is a change of table and consent text, not of mechanism.
- A user can see what each app did with their data: every change, and a daily summary of
  what it read. This covers every OAuth app, MCP clients included.
- An app can notify the user through Econumo's notification channels, and the user can
  switch that off per app.
- The shell-to-app contract is small, versioned and identical for all frames.
- share.econumo.com can be embedded. It is the acceptance case.

## Non-goals

- User-made or AI-generated apps, and storing or serving app code (step 2).
- Per-area permissions ("see accounts, add transactions") and per-account limits. Prepared
  for, not built. Until they exist a calendar can only ask for `read`, which carries
  transactions. What "the household" is belongs to that step.
- Widening today's `read` scope. It stays the nine `GET` paths of
  `middleware.ReadScopePaths` (so it does not include budgets); an app that needs more asks
  for `write` until per-area permissions exist.
- An audit log of the user's own sessions and personal tokens, exporting the log, and
  alerts on app activity.
- Apps as widgets on dashboards or inside existing screens.
- Custom dashboards and custom transaction fields (separate work).
- The changes inside share and the new apps themselves (other repositories).
- A published SDK package. A short protocol document and a reference client are enough.

## Anti-goals

- App code never runs on Econumo's origin and never sees the session token.
- The sidebar never shows app-supplied markup, never loads anything from an app's server
  (logos are copies Econumo keeps), and never waits on one.
- An app cannot widen its own access: access comes from the manifest the user approved.
- No app, whatever it was granted, reaches account-security routes.
- No new top banner; no code or token is issued for an app before the user approved it.

## Constraints from the existing system

- The OAuth server exists only when `ECONUMO_URL` is a secure origin. Without it there are no
  apps: the Settings entry and the sidebar section are absent.
- Econumo answers `frame-ancestors 'none'`; that stays. Econumo frames apps, never the
  reverse, and consent is never shown inside a frame.
- CORS is same-origin by default (`ECONUMO_CORS_ALLOW_ORIGIN`), with frozen method, header
  and max-age values. The API authenticates by bearer token only, never by cookie, so
  letting another origin read responses gives it nothing it has no token for.
- A grant holds one scope. `read` admits `GET` on `middleware.ReadScopePaths` only; `mcp`
  only `/mcp`. Nothing outside `/mcp` can write with an OAuth token today.
- Credential mints follow the repo rule: user row lock first, insert fenced by
  `credentials_generation` inside the SQL.
- `readonly` users get 402 on POSTs outside `middleware.ReadonlyAllowedPaths`, whatever the
  token; a writing app of an expired trial therefore gets 402 on its writes with no new code.
- A self-registered app belongs to its first approver; global apps come only from the CLI. A
  global app's grants for one user coexist up to `MaxGlobalGrantsPerUser`.
- Server-side fetches of user-supplied addresses go through the SSRF guard the SimpleFIN
  provider uses.

## Approaches

**A. Silent sign-in: the shell hands the frame a one-time code (chosen).** The user's
approval is stored as an install record. When a frame needs to know the user, the shell
obtains a normal authorization code for that app, allowed only because the approval exists,
and posts it to the frame. The app redeems it at the existing `/oauth/token` and holds its
own access and refresh tokens, exactly as a standalone connection does. One grant model;
exchange, refresh and replay protection are reused; the app keeps access after the frame
closes; an app with no server can redeem from the browser, since the token endpoint already
answers cross-origin.

**B. The shell mints a short-lived token and it is the only token.** Simplest for the app,
but no access once the frame is closed, which fails share. This was the earlier draft.

**C. A signed assertion the app verifies locally, plus the app's own token from a normal
redirect.** No call to redeem, but it proves identity only, so the app still needs a second
mechanism to get its token, and Econumo keeps only a hash of an app's secret, so a signing
key would be new. Can be added later as an optimisation for apps that redeem often.

**D. The app runs normal OAuth itself inside the frame.** Storage inside third-party frames
is partitioned in Safari and popups from frames are blocked. Fine for an app's standalone
site, poor when embedded.

**E. Econumo proxies the app under its own address.** App code would run with Econumo's
origin and the user's full session. Ruled out.

Dmitry picked A.

For access rights three granularities were weighed: two levels (read-only or full write);
per area, read or write; per area and per account. Dmitry picked two levels now, per area
later. Per account is ruled out for now.

## Design

### Manifest: the app contract

Every embeddable app serves its manifest at a fixed address for as long as it exists:

```
https://<app origin>/.well-known/econumo.json
```

```json
{
  "version": 1,
  "name": "Share",
  "names": { "ru": "..." },
  "description": "Publish a page from your Econumo data.",
  "descriptions": { "ru": "..." },
  "logo": "/static/logo.svg",
  "icon": "<fallback: a name from icons/icons.json>",
  "website": "https://share.econumo.com",
  "access": "read",
  "page": "/embed",
  "settings": "/embed/settings"
}
```

- The app's **origin is the address the manifest was fetched from**; it is not a field.
  `logo`, `page` and `settings` are paths on that origin. `page` is required. Origins are
  https (http only on loopback).
- `logo` is an SVG or PNG of at most 64 KB. Econumo's server downloads it with the manifest
  (size and type checked), keeps a copy and returns it inside `get-app-list` as a data URL
  shown in an `<img>`, so the browser never contacts the app for it, an SVG cannot run
  script, no public image route is needed, and the logo is there offline.
  `icon` (a catalogue name) is used when there is no usable logo.
- `description` appears on the approval screen and on Settings → Apps.
- `access` is `read` or `write`. An unknown value or version is refused. It is a single
  word now; the per-area step replaces it with a list under a new manifest version.
- The manifest has no launcher field: every launcher has the same form, built from the
  name and logo. A later version can add one.
- Unknown fields are ignored, so an app can serve a newer manifest to an older Econumo.

**Econumo keeps a copy and refreshes it.** The stored copy (table `oauth_apps`, one row per
embeddable client: the JSON manifest, its name, the logo and the fetch and check times; the
origin stays on `oauth_clients`) is what every request uses;
the app's server is never on the path of rendering the shell. Econumo refetches each
embeddable app's manifest about once a day in the background, on "Check for updates", and
on `app:update <id> --refresh`. A failed or invalid fetch keeps the previous copy and logs a
WARN with the client id; it never disables the app.

**Global apps** are tied to their address by the operator:

```
app:register <name> --app-url <https origin>  # fetches the manifest, registers a global app
app:update <id> --app-url <https origin>      # make an existing app embeddable, or move it
app:update <id> --refresh
app:update <id> --no-app-url                  # the app stops being embeddable
```

`app:show` and `app:list` print whether an app is embeddable, its origin, its access and
when the manifest was last fetched. Operator-registered addresses are trusted and skip the
private-address guard, so a self-hoster can run an app on their LAN. The app's origin is
added to the client's redirect URIs; the command's other arguments work as today. An
embeddable client is public (PKCE, no secret) unless the operator registers it with one: a
browser-only app cannot keep a secret, and an app serving many Econumo instances would need
one per instance.

**User-installed apps.** On Settings → Apps the user enters an address. Econumo's server
fetches its manifest through the SSRF guard (https only, size and time limits, no redirects
to another host) and validates it. The user is shown the approval screen for what was
fetched; approving stores a non-global client owned by that user, visible only to them,
together with its approved install record, in one transaction, and marks the client used
so the unused-client purge leaves it alone. Declining stores nothing.
Installing an app the user already has returns the existing one. Background refreshes of
user-installed apps go through the same guard. Installs are rate-limited per user, and
gated by `ECONUMO_APPS_USER_INSTALL` (default off, which leaves only global apps), documented
in `docs/full.env.example`.

**Manifest changes.** A refresh that changes `access`, moving an app with `--app-url`, and
`--no-app-url` clear every user's approval of the app and revoke its grants in the same
transaction: the next tap asks again with the new facts. Every other change (names, logo,
paths) applies silently. The shell therefore never posts a code to an
origin, or for an access, the user did not approve. "Access" here means the whole
permission snapshot: origin, `access` and `notifications` (see Hardening rules).

### Limited to some Econumo servers (`issuers`)

An optional manifest field `issuers` lists the Econumo origins the app works with: 1 to 10
canonical origins (https, http only on loopback; no path, wildcard, user info, query, default
port or duplicate), at most 200 bytes each, validated by `model.ParseAppManifest` and kept in
the stored copy. Absent means any server. "This server" is the canonical form of the OAuth
issuer (`ECONUMO_URL`, lower-cased, default port dropped); with the OAuth server off there is
none, so every app that lists issuers counts as excluded. In the shell the refusal comes from
`issue-app-code`: the frame loads, and is replaced by the notice when the app asks to sign in
(then the shell stops mounting it for that view); an app that never asks to sign in renders,
with no token to call the API with.

- While the stored copy excludes this server, `preview-app`, `install-app` (by address and by
  id), `approve-app` and `issue-app-code` refuse with `authserver.app_not_for_server`
  (`messageCode`, every catalogue). The CLI refuses `app:register --app-url`,
  `app:update --app-url` and `app:preinstall` before storing; `app:update --refresh` stores the
  new copy as the daily poller would and then exits with an error naming the exclusion.
  `app:show` prints the list and marks an exclusion.
- An installed app that becomes excluded (a refresh, or a change of `ECONUMO_URL`) stays
  listed (unlike an inert app) but is not openable or approvable (the shell shows the
  `not_for_server` notice through `appRefusalOf`; the redirect-flow consent refuses it too),
  its tokens get the frozen 401 (`GrantApp` reads the derived
  column `oauth_apps.issuers`, newline-joined, so no manifest is parsed per request), the token
  endpoint refuses its codes and refresh tokens with `invalid_grant` before consuming them,
  its notification deliveries are held and its rows, Inbox section and dots hidden. Its origin
  keeps its CORS answer (its tokens are refused anyway), and the poller, "Check for updates"
  and `--refresh` keep refreshing it so a fixed manifest is picked up. Nothing is deleted or revoked: the column stores
  the list, not a verdict, so a manifest that lists the server again, or an `ECONUMO_URL`
  that matches again, restores everything at once.
- The field is a courtesy to other operators, not a security boundary: anyone can serve a copy
  of the manifest. The app's own `trustedIssuers`, its server's issuer check and
  `frame-ancestors` remain the enforcement.

### HTTP and private addresses (`ECONUMO_APPS_ALLOW_HTTP`)

Added 2026-12-11 at the owner's request, for household servers whose apps live on the LAN.
Default false; with it off the behavior is exactly as above. On, an app installed by
address may use plain `http://` on any host and a private, link-local, CGNAT or loopback
address: the origin is normalized with `model.NormalizeAppOriginAllowingHTTP`, the
manifest and logo are fetched with the private-address guard lifted
(`FetchPolicy{AllowPrivate, AllowHTTP}`; same-origin redirects, at most 3, 10 s, the size
limits and no proxy are unchanged) and the manifest's `website` may be any http URL. Global
apps keep their trusted fetch and are unaffected either way. The request DTOs cannot read
the switch, so an http address passes `Validate` and the service answers the same field
error when the switch is off (a request with another error still answers the address
error first, as before).

Turning it off makes every app installed by an address that needs the allowance inert,
through the same `inert` check as `ECONUMO_APPS_USER_INSTALL` (unlisted, not refreshed,
no CORS answer, frozen 401, codes and refreshes refused, nothing deleted); turning it on
restores them. Owner decision: "needs the allowance" reads the origin literal only
(`model.AppOriginNeedsHTTPAllowance`: non-https, `localhost`/`*.localhost`, or an IP
literal that is not public), never DNS. An https name that resolved to a private address
while the switch was on stays listed when it is turned off; its daily refresh then fails at
the guard and keeps the old copy.

Security: while on, any signed-in user can make the server fetch addresses on its private
network, so it suits only instances whose users are trusted. The OAuth server's rule is not
relaxed (`ECONUMO_URL` https, or http on loopback), so Econumo served at
`http://192.168.x.x` has no apps. A browser refuses an http frame inside an https page
(mixed content) except on `localhost`/`127.0.0.1`. The SPA reads `APPS_ALLOW_HTTP` (the
OAuth server, `ECONUMO_APPS`, user install and this switch) to accept such origins in
`isCanonicalAppOrigin` and to show the install field's local placeholder and hint.

### Master switch (`ECONUMO_APPS`)

Added after the five pull requests, at the owner's request ("we should disable apps by
default, so they aren't visible for the end user"): `ECONUMO_APPS`, default false, stored
inverted as `AppsDisabled` so a zero config keeps apps on in tests. Off, every embeddable
client (global ones included) is inert exactly as an app installed by address is while
`ECONUMO_APPS_USER_INSTALL` is off: unlisted, not approvable, launchable, updatable or
refreshed, its tokens get the frozen 401, `/oauth/token` refuses its codes and refreshes,
its origin gets no CORS answer, install and preview by address answer
`authserver.app_install_disabled`, and its notifications are held (deliveries kept until
their lifetime, nothing listed, no dots). `uninstall-app`, `revoke-connected-app`, user
deletion and the CLI keep working; nothing is deleted. `ECONUMO_APPS_USER_INSTALL` matters
only while it is on. The SPA config `APPS` is the OAuth server AND this switch; with it
false the SPA shows nothing about apps, makes no apps request, and `/apps/*` and
`/settings/apps*` go home. The activity log is the exception: it records every OAuth grant,
MCP clients included, and personal tokens, so its page (`/settings/profile/activity`) has
no gate at all and asks for no apps list. Clients with no app URL (MCP) are unaffected.

### Installed, initialized, uninstalled

- A global app with a manifest is **installed for every user**: its launcher is in the
  sidebar with no action from them. A user-installed app is installed for its owner.
- An app is **initialized** for a user when they approve it, which is stored on the install
  record. No grant exists yet; the app obtains one when it first redeems a code.
  A user-installed app is initialized during installation. A global app is initialized on
  the user's first run.
- **Tapping a launcher with no valid approval shows Econumo's approval screen in place of
  the frame**, whatever the reason: a global app never run, an approval cleared by a manifest
  change or by a reclaim. The screen
  shows the name, "Official" for a global app or the origin's host for a user-installed
  one, the description, and what the access means in words (read: accounts, transactions, categories, tags,
  labels, currencies and your profile; write: read your data, add, change and import
  transactions and comment on budgets, but not edit or delete accounts, categories, budgets
  or settings; amended 2026-12-11, see the access section). Approve records the approval and loads the frame; Not now
  returns to the previous page. Approval involves no redirect; the app gets its tokens
  afterwards by redeeming a code (see Install record and grants). A readonly user may
  approve an app of either access: a `write` token cannot write for them anyway.
- A token the app lost or let expire is not the user's problem: while the approval stands,
  the app asks for a code and redeems it, with no prompt.
- **Uninstall** works on any app and always revokes every grant and token the user has for
  it, a standalone connection to the same app included.
  For a user-installed app it also deletes the client. For a global app it sets the install record
  to uninstalled, which removes the launcher; the app stays
  listed on Settings → Apps under available apps, and installing it again puts the launcher
  back, to be approved on the next tap. There is no separate hide or disconnect: on the
  Connected apps page an embeddable app's row offers Uninstall, not Revoke.

### Installed for everyone (app:preinstall)

Added 2026-12-13. The operator may approve a global app for every user, so it opens with no
approval screen: `econumo app:preinstall <id> [--notifications]`.

- **The snapshot.** The command stores the operator's approval on `oauth_apps`: the origin, the
  access and whether the manifest asked for notifications (all from the manifest as stored
  now), whether notifications are granted (`--notifications`, refused when the manifest does
  not ask), and the time. Only this command creates it, under the client's exclusive lock with
  a re-read; registration, install by address, `make-global` and attaching an app URL never do.
  It needs a global app with a fetched manifest; an app installed by address and a plain
  client are refused. While `ECONUMO_APPS` is off the command warns and the app stays inert.
- **Who it applies to.** A user with NO install row for the app: users who exist now and users
  created later. A user who has a row keeps it, whatever its state, so an uninstalled app stays
  uninstalled and an approval stays the user's.
- **Requested and granted.** Without `--notifications` the app still opens; it may not notify.
  An install made from the snapshot records `approved_by_operator` and
  `operator_notifications_requested`; its approved permissions are what was GRANTED. It counts
  as approved while the manifest asks for exactly the origin, access and notifications the
  operator saw (`OAuthAppInstall.Covers`); a user's own approval still needs an exact match.
  `get-app-list` adds `approvedByOperator` and `notificationsGranted`; the settings popup shows
  the notification switches only when granted, and one quiet line "installed by the
  administrator". A user who wants notifications the operator withheld has no path in the
  popup; `approve-app` with `notificationsAcknowledged` replaces the operator's approval with
  the user's own (exact snapshot), which is what a future "Allow notifications" control would
  call.
- **Project on GET, store on POST.** `get-app-list` shows the snapshot as approved and writes
  nothing. The row is stored (insert if absent, then re-read) only by `issue-app-code` and
  `set-app-notifications`, under the live-session user lock, then the client's share lock.
  Never from an app token, the notification worker or the redirect flow. A readonly user may
  open the app (both routes are on the readonly allowlist).
- **Consent required.** A third install state, `consent_required`, keeps the operator's
  approval from applying again to a user whose approval was taken away:
  `revoke-connected-app`, `app:disconnect --user`, and the approvals dropped by a reclaim, a
  deactivation or a deletion mark become `consent_required` (cleared like an uninstalled
  mark). Installing an uninstalled app again also gives `consent_required`. The user approves
  in the usual screen. A user who never opened the app has no row and stays eligible.
- **Changes.** A refresh or `app:update --app-url` that changes the origin, the access or the
  notifications (either way) clears the snapshot in the same transaction and voids the
  approvals as before; a cosmetic refresh and a failed fetch keep it. Running the command
  again restores it for every user without a row. `app:preinstall <id> --off` clears it and is
  prospective: users who already opened the app keep their approval (`app:disconnect`
  revokes them). A full `app:disconnect` clears it too. `invalidateApp` never clears it by
  itself (an uninstall goes through it).
- **Unchanged.** Activity, CORS, the inert rules and the route table. `app:list` shows a FOR
  EVERYONE column and `app:show` an "Installed for everyone" line.

### Install record and grants

- New table (both engines), one row per user per app: state (approved, uninstalled, and
  since 2026-12-13 consent_required, see Installed for everyone), the
  access and origin that were approved, timestamps. It is the user's approval, the
  "uninstalled" mark for a global app, and what the code route checks. The launcher
  order is a user option.
- New route `issue-app-code` (below) returns a standard authorization code for an approved
  install: bound to the client, the user, the frame's PKCE challenge, the approved access
  as scope, and the current `credentials_generation`; redirect URI is the manifest origin.
  Same lifetime and single use as today's codes.
- The app redeems the code at `/oauth/token` with `redirect_uri` = its origin and its PKCE
  verifier (plus its secret if it has one), and receives a normal grant with a rotating
  refresh token. The exchange is extended deliberately, see Hardening rules.
- A user's grants for one embeddable app coexist under the existing cap
  (`MaxGlobalGrantsPerUser`, least recently used retired), for user-installed apps too, so a
  browser-only app open on a phone and a desktop does not knock itself out. A server-backed
  app keeps the newest tokens per user.
- The redirect consent flow is unchanged for an embeddable client (share's standalone
  site): it grants `read` or `mcp` as today, never `write`, and neither needs nor creates
  an install record. Its grants are among those Uninstall revokes. A standalone site that
  registered itself as a different client is a different app to Econumo and is untouched.
- The Connected apps page lists these grants as it does today, grouped under the app.
- Reclaim and deactivate revoke grants as today and clear the user's approvals.
  `app:disconnect` and `app:delete` clear approvals with the grants.

### Access: read and write

- New token scope `write`, granted only through an approved install whose access is `write`.
  The redirect consent flow keeps granting `read` or `mcp` as today.
- A `write` token is admitted on every `/api/v1` route classified **app-allowed**, `GET` and
  `POST`, and is refused with the frozen 401 on every route classified **app-denied** and on
  `/mcp`.
- App-denied: everything that changes or reveals how the account is signed into or who may
  act for it: password, email change, sessions, personal tokens, linked sign-in providers,
  the `authserver` and `oauth` routes, every `apps/` route but the three an app calls with its
  own token, account deletion, and `import/ingest-*`. The builder
  proposes the full list in the plan for Dmitry to read; when unsure, deny.
- Narrowed by the owner on 2026-12-11: a `write` app reads the user's data (accounts,
  budgets, plan, reports, classifications, dictionaries, transactions, recurring payments,
  import history, and the connection list so it can match users), writes transactions and
  budget comments, and uses only the import routes that bring data in (CSV import,
  import or retry a queued event, `reimport-link`). Every structure, settings and recurring
  write, and the queue's skip/discard, rules and suggestions, is app-denied: 46 app-allowed
  routes. A denied route may keep its activity action (`tokenOnly`) so a full personal
  token's request there still reads "Category: added"; no app token is admitted there.
  Owner decisions (2026-12-11): a CSV import by an app creates the accounts, categories,
  payees, tags and labels its rows name that do not exist yet, as intended, so users can build
  their own import apps. The connection list stays readable as it is: an app such as a family
  calendar needs to know who the user's family is. Import rules, suggestions, and the queue's
  skip and discard stay closed. The queued-event routes create only the transaction and start
  no AI job.
- The classification is a table in `internal/web/middleware` beside `ReadScopePaths`, with a
  guard test (in the manner of the apiparity route guard) that fails when a registered route
  is in neither list. In the per-area step each app-allowed entry gains an area and a level.
- An app's writes are ordinary writes: they bump revisions, appear on the user's other
  devices, are refused with 402 for a `readonly` user, and carry no idempotency guard (the guard
  applies to `full`-scope tokens only; extending it to apps is not part of this step).
- The operation log line of a request made with an app token carries `client_id`.

### Activity log

> **Note, 2026-12-13.** The log became a general audit module (owner decision: it will grow
> beyond apps). Names below are the ones this design was built with; the code now uses: table
> `audit_events` (was `app_activity`), route `GET /api/v1/audit/get-audit-event-list` (was
> `GET /api/v1/apps/get-app-activity-list`, swagger tag `Audit`), error code
> `audit.cursor_invalid` (was `authserver.activity_cursor_invalid`), i18n namespace `audit.*`
> (was `apps.activity.*`), Go feature `internal/audit` (repository, writer, purge, list; out
> of `internal/authserver`, whose hourly pass now purges only expired authorization codes),
> SPA `web/src/features/audit`, tests `internal/test/audittest`. Behaviour and the
> user-visible text ("Activity") are unchanged.

Built as its own step after the access classification, which it depends on.

- **What is recorded.** Every request authenticated by an OAuth token (scopes `mcp`, `read`,
  `write`), so embedded apps and MCP clients such as Claude alike, and (owner decision of
  2026-12-10) every request made with a live personal token, scopes `full` and `ingest`,
  which is logged as its own app: the token id stands in for the client and the grant, the
  token's label at request time is the name, and a `source` column (`app` | `token`) tells
  them apart. A personal token has no ceiling. Its request to a route the table gives no
  action is "Request: read" or "Request: sent"; an Apple Wallet ingest is "Bank transaction:
  received"; on `/mcp` its tool calls are recorded like an OAuth client's. Never sessions,
  and never a token that does not resolve (expired, revoked). An app's `set-app-launcher`
  and `/oauth/token` are not activity.
- **Every request is a row**, reads and writes alike: when, user, client, the app's name at
  the time, action, outcome (`ok`, `refused` for a handled error, `failed` for a 500), and
  the id and type of the thing touched where the handler knows it. Refused requests are
  kept: an app that keeps trying something it may not do is worth seeing.
- **Shown as writes in full, reads summarised.** The list gives each write its own entry
  and folds reads into one entry per app, action and day (the viewer's day, from
  `X-Timezone`), with a count and the time of the last one. The summary is computed when
  the list is read; nothing is pre-aggregated, so the presentation can change later
  without touching what is stored.
- **Volume.** A polling app writes a row per poll; so does a polling script with a personal
  token, which has no per-grant ceiling. Growth is bounded by the 90-day purge
  and by the API's rate limits, the table is indexed for the list (user, time) and for the
  purge (time), and the purge deletes in batches.
- **Actions.** Each action is a subject and a verb from two small fixed sets (subjects:
  transaction, account, budget, plan, category, ...; verbs: read, added, changed, deleted,
  moved, merged, archived, ...). For REST they are two more columns of the app-access
  classification table, so the guard test that requires every route to be classified also
  requires every app-allowed route to have an action. For `/mcp` they come from the tool:
  each registered tool declares its subject and verb, with a guard in `mcpparity` style
  that every tool has one; a tool's read-only annotation decides read or write.
- **No content.** Rows hold ids and codes only: no request bodies, amounts, names or text
  from the user's data, the same rule as the logs. The app's name is the one exception.
- **Never in the way.** Recording happens after the response is decided, in its own
  statement; a failure to record logs a WARN and changes nothing for the caller.
- **Lifetime.** Rows are purged after 90 days by the existing housekeeping. They carry no
  foreign key to the client or the token and keep the name, so the activity of an
  uninstalled or deleted app, or of a deleted token, stays visible until it ages out. Deleting the user deletes their rows.
- **Shared data.** Activity belongs to the user whose token made the request, including
  changes it made on accounts and budgets shared with them. Other members do not see it.
- **Where the user sees it.** One combined list at `/settings/profile/activity` (Settings →
  Profile → Security → Activity, on every install, desktop included), newest first,
  filterable by app or token, intro "What apps and API tokens did with your data."; that
  row is its only entry, and its back and breadcrumbs always lead to Profile. A token is named by its label with a muted "API
  token" mark. An entry reads
  "Subject: verb" ("Transaction: added"), which composes in every language without
  grammatical agreement, with the time, the app, the outcome when it is not `ok`, and a
  link to the thing when it still exists and has a page. A read summary reads "Transactions:
  read 14 times". Subjects and verbs are catalogue keys in all 11 locales.
- **Route.** `GET /api/v1/apps/get-app-activity-list` (optional app id, cursor), session
  only, app-denied.
- One new table on both engines; `enginecompare` covers the list.

### Notifications from apps

Built as its own step, after `feature/low-balance-notifications` is merged: that branch
adds the `notification` feature this section extends (settings with a daily time range, the
Inbox as the authoritative list, one external channel per installation chosen by
`ECONUMO_NOTIFY_URL` with Telegram first, verified destinations, a `Sender` per provider,
and a leased worker that delivers inside the user's time range).

- **Sending.** `POST /api/v1/apps/send-app-notification`, called by the app with its
  own token (`read` or `write`; an explicit exception like `set-app-launcher`):
  `{id, text, path?, expiresAt?}`. `text` is plain, at most 200 characters. `path` is a
  path inside the app, opened at `/apps/:appId?p=<path>`. `id` is the app's own key: sending
  the same id again replaces the text of a notification not yet dismissed and sends
  nothing twice. `POST clear-app-notification {id}` withdraws one (the event passed).
- **Where it goes.** The same places as Econumo's own notifications, under the same user
  settings: an "Apps" section in the Inbox (the app's logo and name, the text, tap opens
  the app at `path`, dismissable), counted in the Inbox badge; and a copy to the user's
  connected external channel, sent only inside their time range, as plain text with the
  app's name and a link to Econumo. The Inbox switch on the Notifications page applies to
  app notifications as it does to low-balance warnings.
- **The user's control.** Each app's settings page in Econumo has two switches, both on by
  default:
  - "Send notifications": the app's notifications appear in the Inbox and go to the
    external channel. Off: they do neither, and that app's entries leave the Inbox.
  - "Show a dot on the icon": the launcher shows a dot while the app has notifications
    waiting. Off: no dot.
  A notification is stored while either switch is on, and dropped when both are off. In
  every case the route answers the app the same way, so an app cannot tell what the user
  chose and nag about it. The Notifications page lists the apps that may notify, each
  linking to its switches.
- **The dot on the launcher.** Shown while the app has at least one notification that is
  not dismissed, withdrawn or expired; Econumo computes it and returns it with
  `get-app-list` as a boolean. It is a dot on the logo's corner, the same as the update dot
  on Settings, in the sidebar row, the phone tile and the rail. No number. It replaces the
  app-pushed mark of earlier drafts: an app lights it by sending a notification and puts
  it out with `clear-app-notification`, typically when the user has seen the thing inside
  the app. Dismissing in the Inbox puts it out too. With sending off and the dot on, the
  app's own page is where the user reads them.
- **Asked for up front.** The manifest gains `"notifications": true`; only such an app may
  send, and the approval screen then adds "Send you notifications". A manifest refresh
  that turns it on asks the user again, like an access change.
- **Limits.** A per-user, per-app rate limit on sends (own scope); at most 20 undismissed
  notifications per user per app, the oldest dropped; a default lifetime of 7 days, at most
  30. Uninstalling an app removes its notifications. A notification never reorders
  launchers.
- **Readonly users** keep receiving them; the two routes join `ReadonlyAllowedPaths`.
- **Storage and delivery.** Decided: once the branch is merged, the `notifications` table is
  restructured to be universal, and an app notification is one more kind in it beside the
  low-balance warning. Today its rows are specific to low-balance warnings (required
  account and payment columns, text computed at send time). The restructure is the first
  task of this step: a new migration on both engines, above the branch's (which will
  already be on `main`, and so in production), with a table rebuild on SQLite, keeping
  every existing row and the low-balance behaviour byte-identical (its goldens must not
  move). The universal shape carries what every kind needs (user, kind, state, the
  identity that makes a repeat an update, timestamps, expiry) and keeps kind-specific
  facts apart from it: for a warning the account and payment, for an app the client, the
  app's id for the notification, the text and the path. Destinations, deliveries, the
  worker's lease, the time range and the `Sender` are kept; the worker itself becomes
  kind-aware (see Hardening rules). App notifications are listed by their own route,
  `get-app-notification-list`; `get-notification-list` keeps returning low-balance
  warnings only, because SPA bundles already loaded in browsers treat every item of that
  list as a low-balance warning.
- **Activity log.** Sends are recorded like any other app request ("Notification: sent").
- **No content from Econumo's data** is added to the message by Econumo; the text is the
  app's own. The AI allowlist is not involved.

### Routes (all under `/api/v1/apps/`)

Every app-specific route is in the path module `/api/v1/apps/` (swagger tag `Apps`); the
handlers stay in `internal/authserver/api` and `internal/notification/api`. The module holds
Econumo's own app management, session only, and the routes an app calls with its own token
(`set-app-launcher`, `send-app-notification`, `clear-app-notification`); a new app-only route
goes there too. The OAuth server's consent and connections stay under
`/api/v1/authserver/`.

| Route | Purpose |
|---|---|
| `GET get-app-list` | the caller's apps (global and own): id, localized name and description, logo (Econumo's copy, inline as a data URL) or icon, origin, surfaces, launcher text and notification dot, access, `isGlobal`, `isInstalled`, `isApproved` |
| `POST preview-app` | fetch a manifest from an address and return it; stores nothing |
| `POST install-app` | by address: fetch again, refuse if origin or access differ from what was previewed, store the client and its approved install record. By id: put a global app back |
| `POST update-app` | refetch an app's manifest now ("Check for updates"; user-installed apps, owner only) |
| `POST uninstall-app` | revoke the user's grants and tokens for the app; delete a user-installed client, or set a global app's install record to uninstalled |
| `POST set-app-order` | the caller's order of launchers |
| `POST approve-app` | record the approval of an installed app (idempotent) |
| `POST issue-app-code` | `{id, codeChallenge}` → `{code}` for an approved install; a coded error when there is no valid approval, which the shell answers with the approval screen |
| `POST set-app-launcher` | called by the APP with its own token: `{text}` for the token's user and client |
| `POST set-app-notifications` | the caller's two notification switches for one app |

- Every route in the table except `set-app-launcher` accepts only a `session` token of
  scope `full`; a PAT or an OAuth token gets the frozen 401. `model.Principal` carries no
  token kind, so the handler asks by token id through the user feature's `IsLiveSession`
  (NOT `IsTokenLive`, which is true for a personal token too), under the user row lock for
  the routes that write an approval or mint a code. These routes are
  app-denied.
- `issue-app-code` is sent WITHOUT an `Idempotency-Key`: it is not a retried write, a replay
  must return a code and not 409, and a key per call would fill `idempotency_keys`. It
  takes the user row lock and captures the generation like `approve-authorization`.
- `set-app-launcher` is admitted for a `read` or `write` token of an embeddable app and for
  nothing else (not a session): an explicit exception in the scope gate, since `read`
  otherwise admits only `GET`, and in the app-denied rule for the `apps/` module. It writes only the caller's own launcher text: up to 40
  characters, plain text. It is allowed for a readonly user.
- `approve-app`, `uninstall-app`, `issue-app-code`, `set-app-order`, `set-app-notifications`
  and `set-app-launcher`
  join `ReadonlyAllowedPaths`
  unconditionally, so an expired trial keeps its apps and can still approve one. A `write`
  token held for a readonly user cannot write: every route in `ReadonlyAllowedPaths` is
  app-denied (apart from the app's own launcher and notification routes), and the
  middleware answers its other POSTs with 402.
  `preview-app`, `install-app` and `update-app` are ordinary writes (402 for readonly).
- Per-user rate limits on `issue-app-code`, on `set-app-launcher` and on `preview-app` with `install-app` (own
  scopes).
- Every new route gets apiparity scenarios, error codes in the catalogue and all 11 locales.

### Browser calls from apps (CORS)

- A request to `/api/v1/*` whose `Origin` is the origin of an
  embeddable app (global, or installed by anyone) gets the same CORS answer a configured
  `ECONUMO_CORS_ALLOW_ORIGIN` entry gets today: the origin reflected with `Vary: Origin`
  and the frozen method, header and max-age values. Preflights carry no token, so the
  decision is by origin alone, from an in-memory set reloaded from the database at most
  once a minute (CLI commands run in another process, so there is nothing to notify).
- This grants no access by itself: every route still needs a bearer token, and an app
  token is still limited by its scope and the app-denied list.
- Defence in depth: a request made with an app token that carries an `Origin` header other
  than that app's origin is refused with the frozen 401.
- `/oauth/token` already answers any origin, so a frame can redeem its code directly.

### Shell

Amended 2027-01-01: launchers now stand among the accounts in the user's folders, in one order;
see `2027-01-01-apps-and-accounts-order-design.md`.

- **Launchers.** An "Apps" group in the sidebar below all account folders, drawn like an
  account folder: a heading with the same chevron, collapsible with the state remembered,
  no total. Absent when the user has no installed apps.
  - Desktop: each app is a row like an account row: the logo in the 36px square, the name,
    and the pushed text on the second line where a balance sits (one line, truncated; the
    row is one line when there is no text). The notification dot sits on the logo's
    corner. The open
    app's row has the selected-account look.
  - Phone (the sidebar is the home screen): each app is a tile in the same grid as account
    tiles: logo, name, the pushed text where the balance sits.
  - Collapsed rail: the logos as icon buttons after the account icons, behind a thin
    separator, with the dot; name and text in the tooltip. Collapsing the Apps group does
    not remove them from the rail.
  - Order is the user's, set by dragging on Settings → Apps (the existing `SortableList`),
    stored in a user option; new apps go to the end. A dot never reorders.
  - Every launcher is Econumo's own component; nothing in it comes from the app but the
    name, the logo copy, the text and the dot Econumo computes.
- **Page.** `/apps/:appId` renders, inside the normal layout, a slim Econumo header (the
  app's logo and name, a gear linking to its settings page; on phones also the usual back
  arrow) and the frame filling the rest. The app's own path travels
  in a query parameter (`/apps/:appId?p=<path>`), not in the URL path, because the service
  worker does not serve the shell for paths that look like files; it is passed to the app
  and kept in sync (see `route`), so reload, back and deep links work. Without a valid approval, this route shows the approval screen.
- **Settings.** `/settings/apps/:appId` renders the settings frame (only with a valid
  approval; without one, the header and the approval prompt) under a header that
  carries the app's name, its access in words, Uninstall and, for a user-installed app,
  Check for updates. An app with no settings surface gets the header alone. `/settings/apps`
  lists installed apps, then global apps the user uninstalled (with Install), and holds the
  install-by-address field.
- **Frame.** `sandbox="allow-scripts allow-same-origin allow-forms allow-popups
  allow-downloads"`, no top navigation, `referrerpolicy="no-referrer"`. While the frame has
  not said `ready`, the shell shows its usual loader; after 10 seconds, an error state with
  Retry. Offline, both routes show `OfflineNotice` instead of a frame; a frame mounted
  online stays through a connectivity loss, with the notice above it.
- Frames live inside `RequireAuth`, so the app lock hides them.
- The shell never holds an app's tokens.

### Shell-to-app contract (version 1)

`postMessage`, JSON objects `{econumo: 1, type, ...}`. The shell posts only to the manifest
origin and accepts messages only from the frame's own window with that origin.

| From | Type | Payload |
|---|---|---|
| app | `ready` | none; the app is listening |
| shell | `init` | `issuer`, `clientId`, `userId`, `surface` (`page`/`settings`), `path`, `language`, `theme` (`light`/`dark`), `timezone` |
| shell | `theme`, `language` | the new value |
| shell | `route` | `path`, when the user navigates the shell (back/forward) |
| app | `route` | `path`; the shell replaces its own URL |
| app | `navigate` | `to`: an Econumo path such as `/budget`; the shell routes there |
| app | `launcher` | `text`; updates the sidebar row at once |
| app | `authorize` | `codeChallenge` (PKCE S256); asks for a one-time code |
| shell | `code` | `code`, or `error` when the approval is gone (the shell then shows the approval screen) |

`navigate` is honoured only for routes inside the signed-in application layout. Anything
else (`/oauth/*`, `/login`, `/logout`, `/register`, absolute URLs, another app's routes) is
ignored. Unknown types are ignored by both sides. The contract is documented in `docs/apps.md` with a
reference client of about a hundred lines.

**Identity.** The only proof of who is looking is a redeemed code: the app exchanges it at
`{issuer}/oauth/token`, then reads `GET {issuer}/api/v1/user/get-user-data` with the access
token, and keys its users by `(issuer, user id)`. `userId` in `init` is a hint, never proof
(anything in a message can be forged in the user's own browser): an app that keeps its own
session uses it only to notice that a different user is looking and to ask for a code. An
app with no reliable session in the frame (Safari) asks for a code on every open.
`clientId` in `init` is the id this Econumo instance gave the app, needed for the exchange;
it differs per instance. An app serving one instance checks `issuer` against its
configuration. An app serving many treats each issuer as a separate tenant: an instance
can only vouch for its own users, so nothing one instance asserts reaches another's data.
This goes in `docs/apps.md`.

### Launcher content

- The text is pushed by the app: its server calls `set-app-launcher` with its
  own token whenever it changes, and Econumo stores it per user and app (on the install
  record). `get-app-list` returns it with the notification dot, so the sidebar makes no request to
  any app, shows both offline from the cached list, and shows nothing before approval. The
  SPA refetches the list on the Inbox's schedule so the dot stays current.
- Time-based text ("Dinner tonight") is the app's job to refresh on its own schedule.
- An open frame's `launcher` message updates the row at once for this tab; it is not
  stored. The app is expected to push the same value.
- Uninstall and a cleared approval drop the stored values.

### Hardening rules (Codex review of 2026-12-07, against the code after #552)

These take precedence over anything above that reads differently.

**Permission snapshot.** The consent-bearing facts of a manifest are its origin, `access`
and `notifications`. The install record stores the snapshot the user approved. Preview and
install compare the whole snapshot; a refresh that changes any part of it invalidates
approvals. Every check below is against the stored snapshot, never the live manifest.

**Codes are bound to what was approved.**
- `issue-app-code` takes the app id, the PKCE challenge and the origin of the frame the
  shell is about to post to. It is refused unless that origin equals the approved one and
  the approval is current. The shell drops a response that arrives after the frame was
  unmounted or the user changed, so a stale tab cannot receive a code for a moved app.
- A code row carries the approval it was issued under. The exchange refuses a code whose
  approval is no longer current, so nothing issued before an invalidation can turn into a
  grant after it.
- Invalidating an approval (manifest change, uninstall, `app:disconnect`, `app:delete`,
  reclaim, deactivate) deletes the user's outstanding codes for that client and revokes the
  grants and tokens in one transaction, serialized against minting.
- Lock order stays users before client. A manifest refresh that invalidates cannot simply
  extend `UpdateGlobalApp`, which locks the client first: it follows `DisconnectApp`'s
  protocol (collect the affected users, lock them in id order, then the client, re-read,
  retry if the set grew), and the set now includes users who have an approval but no grant.

**Exchange and scopes, extended on purpose.**
- Grants of an embeddable client coexist under `MaxGlobalGrantsPerUser` whether or not the
  client is global; an ordinary self-registered client keeps today's replacement.
- The OAuth token insert accepts `write`; the gate that drops OAuth tokens when the OAuth
  server is disabled recognises it; `write` never becomes a scope a personal token can
  have; the redirect consent flow's scope selection is unchanged.

**The write boundary is a reviewed table, default deny.** The plan contains the complete
method-and-path table for Dmitry to read before the PR is marked ready. A route not in it
is denied, and the guard requires every registered route, conditional ones included (the
desktop routes the parity scanner skips today), to be classified exactly once. Denied
without discussion, besides sign-in and security: anything that delegates or shares access
(connections, account and budget access grants and invites), import credentials and
provider setup (not only `ingest-*`), billing links, notification settings and channel
controls, the analytics and AI privacy switches, every `authserver` and `oauth` route, and
every `apps/` route but `send-app-notification` and `clear-app-notification`.

**Notifications need the approved capability.** `send-app-notification` and
`clear-app-notification` require a current approved install whose snapshot has
notifications, for the token's own user and client; a grant from the redirect flow alone
cannot notify. User and client always come from the token. Ids are namespaced by user and
client. No destination or identity is ever taken from the request.

**Notification details.**
- Reusing an id: while a notification is waiting, a repeat updates it. After the user
  dismissed it, the id stays dismissed until its expiry, so it cannot come back. After the
  app withdrew it or it expired or was evicted, the id is free again.
- Turning "Send notifications" off cancels that app's pending deliveries.
- An external copy is attempted only until the earlier of the notification's expiry and the
  dispatcher's existing 24-hour delivery lifetime.
- The worker becomes kind-aware in the universal-table step: reconciliation, eligibility,
  expiry and rendering are per kind (today reconciliation resolves every active row absent
  from the payment projection, and dispatch renders a low-balance message unconditionally).
  Kept as they are: lease fencing, destination and sender identity, the
  delivery-before-notification lock order, and terminal outcomes for ambiguous sends.
- The universal migration keeps every notification AND every delivery row with its id and
  state, using the migrator's foreign-key-safe rebuild; an upgrade test seeds every state.
  A lost delivery row would send a message twice.

**Manifest and path limits.** Name at most 60 characters, description 200, translations
only for the 11 known languages, the document at most 64 KB. Every path (manifest, `route`,
`navigate`, a notification's `path`) starts with `/`, has no scheme, host, backslash, `..`
segment or control character, and is at most 200 bytes. The approval screen has the
same protection against a click landing on a button that just appeared as the existing
consent page.

**Guarded fetching is shared infrastructure.** The SSRF-safe transport moves out of the
SimpleFIN provider into `internal/infra` (a feature cannot import another feature), and is
used for manifests, logos and every refresh. SimpleFIN's private-host override does not
apply to apps.

**Frontend and wire compatibility.**
- `get-connected-app-list` keeps its shape: ids are grants. Grouping by app is done in the
  SPA from additive fields (`clientId`, `isEmbeddable`).
- The apps list lives under its own query root so it can be persisted for offline
  launchers; the `authserver` root stays unpersisted, and codes and consent state are never
  cached.
- `issue-app-code` is exempt from the SPA's Idempotency-Key interceptor.

**Decided while planning PR 1.**
- `approve-app` carries the snapshot the user was shown (origin, access, notifications) and
  is refused when it differs from the stored one, so a refresh between rendering the
  approval screen and the click cannot make the user approve facts they never saw.
- `revoke-connected-app` on a grant of an embeddable client also clears the user's approval
  of that app and their outstanding codes, so a revoke really ends access. The route's
  shape does not change.
- The launcher order is the `apps_order` user option; `users_options.value` becomes `TEXT`
  on PostgreSQL to hold it.
- Attaching an app address to an existing client that had none revokes nothing: nobody has
  approved an embedded app yet, and the connections users already have (share, Claude) were
  approved on their own terms. Only a change of an already approved permission snapshot
  invalidates. A move to a new origin still does.
- Grants of an embeddable client share one cap per user (`MaxGlobalGrantsPerUser`):
  redirect-flow grants and embedded sign-ins count together, least recently used retired.
- A manifest that drops its logo clears the stored one; a logo that merely failed to
  download keeps the previous copy.
- The app-origin set for CORS reloads at most once a minute with a five-second limit; a
  failed or timed-out reload keeps the previous set, and before the first load no app
  origin is allowed.
- App paths are validated after percent-decoding as well (control and format characters,
  double-encoded dot segments).
- The CLI's `user:change-password` and `user:deactivate` did not revoke OAuth grants (the
  CLI container never wired the grant revoker), contrary to the documented behaviour. PR 1
  fixes that, because those commands must also clear app approvals.

**Activity log scope.**
- REST: every request with an OAuth token, including those refused by the scope gate or
  with 402; the auth middleware attributes them before its early returns. A request to an
  app-denied or unclassified route is recorded as refused under a generic action.
- MCP: tool calls only. Protocol traffic (initialize, list, prompts) is not activity. A
  tool that answers with a tool-error result is `refused` even though HTTP says 200, so
  the outcome comes from per-tool instrumentation, without changing tool schemas or
  goldens.
- A ceiling on requests per OAuth grant (own rate-limit scope, new variable in
  `docs/full.env.example`, generous default) bounds the log's growth; there is no general
  API throttle today. The purge runs on a timer, not as a side effect of token exchanges.

**App developers' identity guidance (`docs/apps.md`).** A page can forge `init`, so a
server-backed app must treat `issuer` as untrusted input: accept only a canonical https
origin, refuse redirects and private addresses when it calls the issuer, and tie issuer,
client id, verifier and the returned code to one authorization attempt.

### Frontend rules (Codex review of 2026-12-07 for pull request 2, against the backend as built)

These take precedence over the Shell and contract sections above where they differ.

**The API is the one pull request 1 built**, not the sketches above: `AppView` has `page`,
`settings`, `launcherText` and boolean flags (no `surfaces` object, no dot yet);
`preview-app {url}` returns the canonical origin and an `existingId`; `install-app` takes
`{id}` or `{url, access, notifications}` and the SPA sends the preview's canonical origin
as `url`, so editing the field cannot change what is approved; `approve-app {id, origin,
access, notifications}`; `issue-app-code {id, codeChallenge, origin}`; `set-app-order
{ids}`. A duplicate install can return an existing, still unapproved app: follow the
returned flags. `notifications` travels in snapshots but has no UI in this step.

**Telling refusals apart.** The app routes' refusals (`app_not_approved`,
`manifest_changed`, `app_not_found`, `app_not_installed`, `app_busy`, `too_many_apps`) all
arrive as HTTP 400 with translated text. The SPA must never compare translated messages or
treat every 400 as a lost approval. The plan finds how the SPA tells coded errors apart
today and uses it; if there is no such mechanism, the app routes' errors gain an additive
`messageCode` field, existing fields unchanged. Each refusal has its own transition:
approve again, refresh and review, gone or uninstalled, validation, rate limit, retry.

**A frame belongs to one user, one app and one mount.** Each frame and each authorization
attempt is bound to the session token, user id, backend, client, origin, surface and a
unique mount generation; all are re-checked before a code is requested and again before
it is delivered. A frame is torn down, and its pending hand-off dropped, on sign-out, a
session change in another tab (today only the app lock triggers a reload there), the app
lock, navigation away, and a manifest or approval change. When the iframe itself loads
again (the app navigated inside its frame), the element stays: the pending hand-off is
dropped and a new generation starts, so only the handshake repeats. Tearing the frame
down there would restart a multi-page app on every page change. A session change in
another tab removes the frame first; then, where an app lock is configured, the existing
automatic reload happens as it does today, and where none is, a notice with Reload is
shown and nothing reloads by itself. React
StrictMode mounts twice: authorize requests are correlated to the generation, and a
duplicate `ready` never mints a second code. Retry makes a new generation.

**The message dispatcher.** A message is acted on only if it is an object with
`econumo === 1`, a known `type` for its direction, a valid payload, `event.origin` equal
to the approved origin and `event.source` equal to the current frame's window. Only
`authorize` obtains a credential, one request in flight per generation, and the `code`
reply echoes the app's `codeChallenge` so the app can tie it to its own attempt. `ready`
initializes; a repeated `ready` re-sends `init` and never requests a code. `route` updates the current app's
`p`. `navigate` goes through an explicit allowlist. `launcher` changes only this app's
text in this tab, cut to 40 characters with control characters removed. The shell never
forwards API calls and never accepts a client, user or origin named by the app. `title`,
`resize` and `focus` requests do not exist. Everything else does nothing.

**Navigation.**
- `navigate` is an allowlist of exact shell destinations with their permitted parameters
  (home, an account, budget, plan, reports, inbox), not "anything inside the layout": the
  layout also holds security and settings routes and other apps.
- `p` is built with `URLSearchParams`, never by concatenation or by resolving against the
  shell's origin, and obeys the path rules after decoding, on `route` messages and on
  direct links alike.
- The frame survives changes of `p`; a `route` from the shell is not echoed back.
  A `route` from the app replaces the URL (`replace: true` only when the app says so;
  default is push, so Back steps through the app's pages).
- A signed-out deep link to an app is remembered through sign-in, as narrowly validated
  as the OAuth consent redirect is today.

**The approval screen** reuses the consent page's protection (visible and focused, real
pointer movement or key input, the 500 ms delay, disarm on blur), restarted whenever the
facts on screen change. It submits exactly the snapshot it shows; after
`manifest_changed` it shows the new facts and asks again. No app message can approve or
install. The approval replaces the frame, it is never shown over it.

**The frame.** `sandbox="allow-scripts allow-same-origin allow-forms allow-popups
allow-downloads"`: scripts run; the app keeps its own origin and storage; forms submit;
popups open and stay sandboxed (no `allow-popups-to-escape-sandbox`); downloads work;
no top navigation. A frame on the shell's own origin is refused outright (scripts plus
same-origin would be the shell). The shell's header, title and size are its own. Logos
are bounded `<img>` elements with a broken-image and catalogue-icon fallback, never
inline SVG, HTML or `<object>`.

**Offline and persistence.** The apps list has its own query root and is persisted for
launchers: metadata and logos only, never preview or consent state, codes, verifiers or
transient launcher text. A cached `isApproved` never authorizes a live frame; a frame
needs a fresh list. Logos (up to 50 at 64 KB) must not crowd the shared snapshot: the
plan sets a size policy. Sign-out clears the cache and a late response must not refill it.

**Page states.** Loading; app missing; global app uninstalled (offer Install); not
approved (approval screen); offline; list or code request failed (Retry); frame never
ready after 10 seconds (Retry). Another tab uninstalling an app is noticed on focus,
reconnect and the list's refetch, and removes the live frame. Phones: full-height frame
with its own scrolling, safe areas, a Back that always has somewhere to go. The settings
frame is not capped to the settings column's width. The shell sends the resolved light or
dark theme and follows the OS.

**Backend additions in pull request 2.**
- `get-connected-app-list` gains `clientId` and `isEmbeddable`; grant ids stay. The page
  groups an embeddable app's rows by client and offers Uninstall (`uninstall-app` with the
  client id); ordinary rows keep Revoke.
- The runtime config says whether apps exist at all and whether installing by address is
  on, so an empty list is not ambiguous.
- `ECONUMO_APPS_USER_INSTALL` defaults OFF (owner decision 2026-12-12): config, its test, `docs/full.env.example` and
  `CLAUDE.md` together.

**Readonly users** get 402 on preview, install and update; approve, uninstall, order and
code issue work. The approval screen has its own copy; it does not reuse the redirect
consent's readonly text.

**Repo rules for this step.** Analytics at the shared success points: install, approve,
uninstall, open, update, reorder (no activity event yet); properties are access, global
and surface only, never name, origin, launcher text or `p`. Every write, dragging
included, reads `useOnline`; both offline guards pass. Keys in all 11 locales. Regression
plan gets this step's outcomes and corrects the existing Connected apps assertions for
embeddable clients. `docs/apps.md` shows app-owned PKCE, `redirect_uri` equal to the
app's origin, the token exchange made without the shell's bearer, correlation of one
attempt, and the issuer guidance.

### Activity log rules (Codex review of 2026-12-07 for pull request 3, against the code as built)

These take precedence over the "Activity log" section and the "Activity log scope" rules
above where they differ.

**Whose activity.** The owner of a row is the user of the token that made the request,
never an account's or budget's owner or members. Every query, aggregation, filter option
and cursor lookup starts with that user. The list route is session only (`IsLiveSession`;
a personal token and every OAuth scope get the frozen 401 before filters are looked at).
An unknown, foreign or deleted app id in the filter gives the same empty result, with no
lookup that could reveal whether the client exists. A cursor is bound to the user, the
filter and the timezone it was made for.

**What a row may hold.** Fixed codes and ids only: time, user, client id, grant id, app
name, subject, verb, read-or-write, outcome, count, and the type and id of the thing
touched. Nothing is copied from the operation log, errors, URLs, query strings, MCP
arguments or results, or tool names. A denied or unclassified request is recorded under
one fixed generic action with no route and no resource id.
- The app name is the one app-controlled text: the manifest's name for an embeddable app,
  otherwise the OAuth client's name; control characters removed, cut to 60 characters,
  rendered as text. It is captured when the token is resolved (the grant-to-app resolution
  returns it), so recording needs no second lookup.
- No foreign key to clients or grants (a user-installed app's client is deleted on
  uninstall; dead grants are purged), so history outlives both. A foreign key to the user
  with cascade, so a delayed insert cannot bring back a deleted user's history.
  Deactivating a user keeps the history.

**Where a request is recorded.** A typed accumulator is installed outside the recover
middleware. Authentication fills in the attribution as soon as an OAuth token resolves,
before the scope gate, the Origin check and the 402 rule; the outcome is finalized once
after recover returns, so a panic (even after headers were written) is one `failed` row.
Outcomes: 2xx is `ok`; a handled refusal (4xx, 402, 429) is `refused`; anything else is
`failed`. OAuth requests never enter the idempotency replay (it is for full-scope tokens
only); that stays so. Not recorded, by decision: requests whose token never resolves
(the OAuth server disabled, an inert app, an invalid token), requests to public or
unmatched routes, `set-app-launcher`, and `/oauth/token`.

**MCP.** Tool calls are recorded by SDK receiving middleware around `tools/call` only;
`initialize`, lists, prompts, ping and notifications are not activity. The action comes
from private per-tool metadata (subject, verb; the existing read-only annotation decides
read or write; an archive toggle picks its verb at run time); an unknown tool gets the
generic action. A result with `isError` is `refused`; an internal failure the helper
already knows about is `failed`; a tool panic is recovered there and is `failed`. A tool
call refused before dispatch (scope, 402, the ceiling) is one `refused` row under the
generic action. Tool schemas, annotations and goldens do not change.

**The request ceiling.** One limit per grant (surviving token refresh), counted with
reserve, successes and refusals alike, for every OAuth token that resolves to a grant
(embedded apps, MCP clients, a `read` token on REST); sessions and personal tokens are
unaffected. New variable `ECONUMO_RATE_LIMIT_APP` (requests per
minute per grant, default 300, `0` turns it off), documented in `docs/full.env.example`;
not subject to the shared per-IP backstop. MCP protocol traffic counts against it. Over
the ceiling the answer is the frozen 429 with `Retry-After`.

**Storage is bounded without dropping the owner's "everything is stored".** Rows have a
`count`. Requests refused by the ceiling are folded into one row per grant per minute
with a count, so a flooding app cannot write more rows per minute than its ceiling plus
one. A request that names no resource folds with its repeats of the same minute (same
user, source, client or token, grant, subject, verb, kind and outcome) into one row with a
count: merged within a write batch, then by the `fold_key` upsert across batches, on the
same bounded queue. A request naming a resource stays one row; the viewer shows an entry
with a count above 1 as "Transactions: added 3 times".

**Recording is never in the way.** Finished accumulators go to a bounded in-memory queue
drained by one writer that inserts in batches, outside any business transaction, with its
own time limit. When the queue is full the entry is dropped and counted, and a WARN with
the number dropped is logged at most once a minute. On shutdown the writer drains for a
bounded time before the database closes. A crash can lose what was queued; that is
accepted and stated.

**Purge.** On boot and on a timer, 90 days, in bounded batches, cancellable; started and
stopped like the notification worker.

**The action table.** `AppAccessRoutes` values become a small struct (access, subject,
verb, read or write), zero value still deny; method alone does not decide read or write
(`preview-rule` is a POST that reads). The plan lists subject and verb for every
app-allowed route and every MCP tool; the guards require them. MCP's catalogue is its
own: it includes tools whose REST counterparts are denied to apps.

**The list.** Viewer-day boundaries are computed in Go from the IANA timezone
(`X-Timezone`; missing or invalid means UTC) and passed to both engines as plain
intervals. One merged query (run over a run of days, see "Decided while implementing pull
request 3"): individual write rows UNION ALL reads grouped by client, subject,
verb and day, with counts per outcome so refused reads do not vanish; the app name of a
summary is that of its latest row; paging is keyset after the aggregation. The first page
fixes a watermark (the newest row id at that moment); later pages see only rows up to it,
so arrivals do not reshuffle earlier pages. The cursor carries the watermark, the
timezone, the filter and the position, and is refused when any of them does not match.
Links are resolved with the viewer's current access; a deleted or inaccessible thing is
plain text.

**UI.** The Activity section on an app's settings page sits outside the approval, missing
and frame states (it shows whenever the page does). The combined page
`/settings/profile/activity` (formerly `/settings/apps/activity`) is a row of Profile →
Security, its only entry. The response has discriminated entries (write, read
summary) with outcome counts, the app filter options (apps that have history, by stored
name), the timezone used and the next cursor. States: loading, empty, offline (not
available offline), first-load error with Try again, paging error. The activity queries
are never persisted. `appAppActivityView` carries no identifiers.

**Tests the plan must include.** Recording with real OAuth tokens on REST and on `/mcp`
(the MCP parity suite uses a session today); isolation between users on a shared account;
DST and timezone day boundaries; ties; rows arriving during paging; user deletion; the
purge; upgrade; translation coverage for the subject and verb keys, which are built at
run time and invisible to the `t()` scanner.

**Decided while planning pull request 3.**
- A refused `POST /mcp` with a resolved OAuth token is one `refused` row under the generic
  action whatever its JSON-RPC method (the refusal happens before the body is read);
  admitted protocol traffic is never recorded.
- In a JSON-RPC batch each tool call after the first reserves another unit of the grant's
  ceiling; over it that call answers a tool error with the 429 message and is folded.
- Folded ceiling rows are reads, so they join the day's summary ("Requests: denied N
  times"); a denied request takes read or write from its method.
- Only accounts become links (the only per-thing page today); other ids are stored.
- The MCP edge now recovers a tool panic for every caller and answers a tool error; before,
  a panic in a tool handler ended the process.
- With the OAuth server disabled, `mcp`-scoped OAuth tokens are refused at resolution like
  the other OAuth scopes; the 401 on the wire is unchanged.
- The app filter accepts any client id that appears in the caller's own history, so a
  removed app stays filterable; any other id gives the empty result, with no lookup outside
  the caller's rows. (This replaces "a deleted app id gives the empty result" above.)
- The cursor is not signed. Editing it can only change the editor's own paging, since every
  query is scoped to the caller; it is validated strictly all the same.
- The ceiling bounds one grant, not one app: each sign-in is a new grant, up to ten live
  per app per user. Ceiling refusals are folded in memory before any database work, so a
  flooding grant cannot fill the recorder's queue.
- A request refused before dispatch by authorization (scope gate, Origin check, the 402
  rule, the ceiling) is recorded under the generic action even on an app-allowed route; a
  request refused by the operation itself keeps the route's action.
- Activity is not shown offline, even when a list was cached.

**Decided while implementing pull request 3.**
- Resources are reported only after the OUTERMOST transaction commits
  (`activity.ReportCommitted`). Several app-allowed routes (posting a recurring payment, the
  imports) run the reporting use cases inside their own transaction, where the use case's
  own commit is only a savepoint release.
- A row carries a resource only when exactly one distinct resource was reported and its
  type is the action's subject or a transaction (a recurring post or an import names the
  transaction it created); otherwise it carries none.
- The debt `changed` verb is set by reconcile only, when a statement of the same date is
  replaced.
- The list page runs the merged query over runs of whole viewer days, starting at the
  cursor's day. The runs end 1, 2, 4, 8 ... days back from the cursor's day, so their
  lengths are 1, 1, 2, 4, 8, 16, 32 and the remaining 28 days; they stop when the page is
  full or the 92 days are covered. Runs do not overlap, so each day is summed at most once,
  and only the first run applies the cursor's keyset. That is at most 8 statements per page,
  plus the watermark and app-filter reads, with no transaction around them. It is exact,
  because every entry's time lies inside its own day, and consistent under the watermark;
  only a folded row's count can grow between statements, as it can between pages. The
  reason is measured: for one user with 100,000 rows, the list statement for the first page
  took 1.6-2.7 s on SQLite and 130 ms on PostgreSQL over the whole window, and 3 ms and
  7.5 ms with the runs. An extra index did not help. The known slow case is a user whose
  reads collapse into few summaries per day (one client, one kind of read, as a polling app
  makes): a page then spans many days, up to the whole window. Measured with about one
  summary per day, about 55,000 reads summed for the first page and 250,000 rows in the
  table, the first page takes 279 ms on SQLite and 293 ms on PostgreSQL, growing linearly
  with the reads summed.
- The app-filter options are read on every page with a loose index scan: a recursive query
  seeks the next client id on the `(user_id, client_id, id)` index one step at a time and
  takes each client's name from its newest row, so the cost follows the number of clients,
  not of rows. Measured for one user with 250,000 rows over 3 clients (plus 50 users with
  1,000 rows each), the options read went from 328 ms to 0.2 ms on SQLite and from 1.38 s to
  0.6 ms on PostgreSQL; the whole first page through the use case went from 329 ms to 5.2 ms
  on SQLite and from 1.32 s to 3.6 ms on PostgreSQL.
- The list window is closed on both sides: from the start of the oldest of the 92 days to
  the end of the viewer's today, for writes and summaries alike. A row stamped after the
  viewer's today ends (clock skew between instances) is not listed until that day comes.
- A cursor whose time lies outside the years 1-9999 is refused with the cursor error
  (PostgreSQL has no year 0).
- With the OAuth server disabled, `mcp`-scoped tokens are refused when the token is
  resolved, so nothing is attributed, counted against the ceiling or recorded.
- The per-call ceiling in a JSON-RPC batch does not depend on the MCP edge recording
  anything: it holds whenever the request was attributed. It does need the request's
  accumulator, which the HTTP activity middleware installs; production wires both from one
  recorder.
- Recorder: drops are counted in events, so a lost folded row counts its whole count. The
  write-failed WARN is logged at most once a minute, like the drop WARN. The writer's
  shutdown drain waits on its own timer (its 5 s budget plus 1 s) after the 10 s HTTP
  shutdown, so the worst-case shutdown is about 16 s.
- The MCP SDK (stateless JSON mode) does not cancel a tool's context when the client
  disconnects, and the HTTP handler waits for the tool: the call finishes and is recorded.
- Each purge statement has its own 30 s limit.
- `endAppsSession` also clears the activity queries. An app's settings page hides the
  Activity section while the session-changed notice shows. This narrows "it shows whenever the page does" above.
- Known limits kept: the log is best effort; an over-ceiling `set-app-launcher` gets the
  429 and leaves no row (that path is never recorded); `X-Timezone: Local` is accepted by the
  existing timezone middleware, so days are then the server's.

### Universal notifications rules (Codex review of 2026-12-08 for pull request 4, against the code as built)

These take precedence over "Notifications from apps" and the notification parts of
"Hardening rules" above where they differ. The baseline changed after those were written:
a notification now fans out to every destination of every offered provider (Telegram and
web push, chosen per user; the Inbox is a switch), `Sender` takes
`Message{Text, Push, Lifetime, Deadline}`, the low-balance floor depends on the account
kind, and the approved snapshot with its `approval_id` exists since pull request 1.

**Scope of pull request 4.** One migration per engine, kind-aware reading and writing, and
the worker's kind seams, with `low_balance` as the only kind that exists. No app rows, no
route, no setting, no string and no user-visible change. It is not a new notification
framework: the delivery machinery is not rewritten.

**Table shape: typed nullable columns in the same table.** `notifications` keeps its name,
its columns and every stored value. `account_id`, `payment_kind` and `payment_id` become
nullable, and the app columns are added now so pull request 5 needs no second migration of
this table: `client_id`, `approval_id` (the approved generation that accepted the message,
a captured value, not a foreign key), `app_notification_id` (the app's own key, opaque
text of 1 to 200 characters), `app_text`, `app_path`, `expires_at`. A JSON column and per-kind side tables were
weighed and declined (two known kinds; moving the existing facts would enlarge the
migration and the rekey). The app columns are the last six columns on both engines
(PostgreSQL can only append, and the adapters convert whole rows).

- One CHECK constraint states the shape per kind: a `low_balance` row has the account and
  the payment identity and no app column; an `app` row has the client, approval, app key
  (1 to 200 characters), text (1 to 200 characters), expiry and `activated_at`, no account
  or payment fact, state `active` or `dismissed` only. The key's bound is in the CHECK
  because the app chooses the key and it sits in a unique index: PostgreSQL refuses an
  oversized index entry while SQLite stores it. Low-balance amounts stay nullable (retention clears them).
- Foreign keys: user and account as today; `(user_id, client_id)` to `oauth_app_installs`
  with cascade, as a backstop only. No payment foreign key (payment ids are polymorphic
  and posting rekeys them).
- Indexes: `notifications_identity_uniq` becomes partial (`WHERE kind = 'low_balance'`);
  `notifications_user_state_idx` and `notifications_payment_idx` stay; new partial indexes
  for apps: unique `(user_id, client_id, app_notification_id)`, `(user_id, client_id,
  first_seen_at, id)` over active rows (the cap of 20), `(expires_at, id)` (cleanup).
- Full path validation stays in Go (the shared path validator); SQL checks only length and
  the leading slash.

**Migration.** Version above every migration on this stack and on `main` at build time.
- SQLite: a rebuild (`notifications_new`, explicit column-by-column copy, drop, rename,
  indexes), with the plain `PRAGMA foreign_keys = OFF/ON` statements the migrator hoists;
  `notification_deliveries` is not touched, the old table is never renamed first, and no
  `INSERT OR REPLACE` is used.
- PostgreSQL: `ALTER TABLE` in the migration's transaction (drop three `NOT NULL`s, add
  columns, the constraint, the foreign key, replace the identity index, add the app
  indexes). No rebuild and no rewrite of stored values. The file starts with
  `SET LOCAL lock_timeout = '5s'`: a boot that cannot get its locks fails with nothing
  applied and is retried at the next start.
- Destination `data` is never re-encoded (its raw text takes part in compare-and-set).
  Lease, cursors, claims and outcomes are not reset; a `sending` row stays `sending`.
- Because every old column, name and value is kept, the previous binary keeps working
  against the new schema until pull request 5 writes app rows. From then a rollback past
  pull request 4 is unsafe; pull request 5 says so in its description.

**Proof of the migration.** The notification tables are in no published release, so the
release upgrade suite cannot seed them. A migration test on both engines builds the schema
up to the version before this one, seeds it, applies the migration and compares every old
column of every row exactly (and again after a second boot). The seed holds: each
notification state; each delivery status; both payment identities (a transaction with an
empty `due_at_key`, a recurring occurrence with a date key); several recipients for one
payment; Telegram plus several push destinations for one notification; delivery history
whose destination is already gone (legal: there is no destination foreign key); attempts
above zero, claim fields, error kinds, sent times, deferred attempts; and a retained
notification whose amounts were cleared. The seeded lease is held in the future so nothing
moves the fixture; the ordinary move of an expired `sending` claim to `unknown` after the
upgrade has its own test. The SQLite test opens the database as production does, with
foreign keys on; with them off a dropped parent cannot cascade and a broken rebuild would
pass.

**Kind seams.** A small registry of kind handlers plus explicitly named low-balance
operations; an unknown kind never falls through to payment rendering: its delivery is held
and rescheduled (it stays pending, attempts and error kind untouched, a rate-limited
warning), then skipped once the delivery lifetime has passed. Per place:
- Reconciliation, rekey, conflict subqueries (both sides), candidate and orphan cleanup and
  the 90-day clearing of facts: low-balance only, with `kind = 'low_balance'` in the SQL.
- Hydration: common fields first, then the facts of the row's kind; an app row's NULL
  account or payment is never parsed.
- Dispatch preparation, eligibility, the stale rule (payment date before the user's today)
  and rendering (text and push payload): per kind. The low-balance consistent snapshot and
  its rule-change check between projection and claim stay as they are.
- One effective-lifetime function used by hold, park, prepare and retry; low balance keeps
  activation plus 24 hours.
- `get-notification-list` selects low-balance rows explicitly and keeps its DTO; dismissal
  is a common ownership and state transition. Dismissal writes only the state and its time
  (`SaveLowBalance` rewrites the low-balance facts).
- Not kind-specific and left alone: the push-device sweep, the test send, the settings
  (the range and channels are common, `lowBalance` belongs to its kind), and the revocation
  of destinations on reclaim and deactivation.
- Untouched: lease fencing, destination and sender identity, the
  delivery-before-notification lock order, claim fencing, detached outcome writes and
  terminal outcomes for ambiguous sends.

**Byte-identical behaviour.** The six notification goldens do not move
(`notification_settings`, `notification_channels`, `notification_channel_link`,
`notification_list`, `notification_push_devices`, `notification_test_send`), nor does any
other golden. Deterministic fixtures of the exact Telegram text and the exact push payload
bytes are added BEFORE the refactor and must be equal after it. Engine comparison stays
green.

**Decided now for pull request 5** (so the table fits; built there, not here):
- Econumo's `id` is the UUID of one incarnation; the app's key is separate. An active
  repeat updates text, path and expiry in place, keeps the id, the activation time and
  every delivery outcome, and creates no delivery. A repeat of a dismissed key succeeds
  and changes nothing. Withdrawal, expiry and eviction delete the incarnation, deliveries
  first, which frees the key; an expired incarnation of the same key is deleted in the
  sending transaction before the lookup.
- The cap of 20 counts unexpired active rows, evicts by `(first_seen_at, id)`, and a
  repeat does not refresh that order. Send, clear, the cap and switch changes are
  serialized per user and app.
- Both switches off deletes every stored notification of that app for that user,
  dismissed rows included, and so frees their keys (owner ruling of 2026-12-08 for pull
  request 5; it replaces a sentence here that kept a dismissed row). With only one
  switch off nothing is deleted, so a dismissed key stays dismissed.
- Sending off skips pending deliveries and never resets a finished outcome; turning it
  back on sends no backlog.
- An app notification is eligible only while the install is approved with notifications
  and its `approval_id` equals the row's. Lists and the dot filter expiry at read time.
- An app's external lifetime is the earlier of its expiry and activation plus 24 hours.
- Invalidation of an app removes its notifications through a port wired in
  `internal/server`: users locked in id order, then the client, as today; deliveries
  deleted before notifications; then the approval or client. Dispatch takes no user or
  client lock after a delivery or notification lock; its capability read during
  preparation is the cutoff, and a send already admitted may finish.
- Invalidation deletes install rows today (`DeleteClientOAuthAppApprovals`,
  `DeleteClientUserOAuthAppApprovals`, `DeleteUserOAuthAppApprovals`,
  `DeleteOAuthAppUninstalledMark`). The foreign key's cascade would then remove
  notifications before their deliveries, the reverse of the dispatcher's order, so the
  cleanup port deletes deliveries, then notifications, BEFORE those statements, in the
  same transaction.
- User deletion meets the same rule: the mark runs `RevokeAllForUser` (`DeleteForUser`,
  then the approvals); the wipe's `DeleteAppsOwnedBy` runs invalidation (`DeleteForClient`
  for every user of each app the user owned, then approvals and the client), and its last
  notification step (`DeleteForUserWipe`) removes any row of any kind still held by the
  user, deliveries first, before the users row goes.
- Uninstall keeps the install row (`state = 'uninstalled'`), so the cascade does nothing
  there: the cleanup port removes the app's notifications explicitly.
- Invalidation removes dismissed rows too: after the user approves the app again, a key
  dismissed before may be sent again (the approval is a new generation). A dismissed row
  is kept until its expiry within one approval only.
- The recipient's time range check (`inWindow`, `nextWindowCheck`, `messageBounds`) is
  called only from the low-balance handler since the move; pull request 5 lifts it into a
  shared helper in a move-only commit before its own handler uses it.

### App notification rules (Codex review of 2026-12-08 for pull request 5, against the code as built)

These take precedence over "Notifications from apps", "Notification details" and the
"Decided now for pull request 5" list above where they differ. Stale there: the manifest
capability, the approved snapshot and the table are already built; the universal migration
is pull request 4; a notification fans out to every destination of every offered provider;
a path is at most 200 bytes.

**One pull request.** Backend, delivery, the visible consent and the user's controls ship
together: delivery without the controls would be unsafe. The first commit is the move-only
lift of the recipient's time range helpers into a shared file inside `notification`. The
acknowledgement check in both writers of the permission is ONE commit; the approval screen that sends the
acknowledgement is the last code commit, after the switches, the dot and the Inbox
section, so no intermediate commit lets an app notify without shown consent or before
every control exists.

**Ownership.** `notification` owns send, clear, the app list, the app kind handler,
storage, deliveries, expiry, eviction and dismissal. `authserver` owns the capability, the
approval generation, whether an app is available or inert, and the two per-app switches
with their route. Two ports, typed in `model`, wired in `internal/server` AND in the CLI
container, sharing the caller's transaction: `notification` asks `authserver` for a locked
access check (send, clear), the client share lock alone (dismissal of an app row), a
non-locking eligibility read (dispatch) and install facts in a batch (list); `authserver`
asks `notification` to delete an app's notifications (by client and optional user, by
user), to skip an app's pending deliveries for one user (Send turned off), and for which
apps have a notification waiting (the dot), in one batch.

**Consent that was shown.** Approvals stored before this pull request accepted
`notifications: true` from a screen that never showed it, and bundles already loaded can
still send that body. So: the approval request carries an explicit acknowledgement that
only the new screen sends; an approval without it never grants notifications (the stored
snapshot has them off, and the user is asked again like for any other difference from the
manifest). No release ever stored an approval, so the branch's own migrations simply create
the install table with the switches; nothing is turned off. An app
can notify only on a snapshot granted with the acknowledgement. Consent is per user and
app, not per grant: the access check reads the install, so a token minted before a
re-approval may send after it.

**Switches.** `notify_send` and `notify_dot` on `oauth_app_installs`, both on by default
(columns of the table as migration 20261216000000 creates it). `get-app-list`
gains, per app, `notificationSettings: {send, dot}` and the computed `hasNotifications`;
`notifications` stays the manifest capability. `POST /api/v1/apps/set-app-notifications`
(live session, app-denied, readonly-allowed) sets both absolutely. A new approval starts
with both on: the user has just been shown "It will be able to send you notifications."
again. Turning Send off skips that app's pending deliveries at once, with error kind `off`. Turning it on sends no backlog, whatever
state a delivery was in: the install stores `notify_send_since` (same table), always
a whole second computed in Go, set to the approval's time truncated to the second at a
new approval and, each time Send goes from off to on, to the
next whole second after the change. An app notification is externally eligible only
while Send is on AND its activation time is not before `notify_send_since`; otherwise
its delivery is skipped for good (error kind `off`) the next time the handler prepares
it, whichever way it came back to pending: a temporary failure, Retry-After, a send that
was not attempted, or an outcome recorded late. This is part of the non-locking
eligibility read; a finished outcome is never rewritten. The tie: times have second
precision, so a notification activated in the second of the change or earlier gets no
external copy, and one the app sends in the rest of that second is stored and listed but
not delivered externally; at an approval a notification of the approval's own second is
eligible (nothing exists from before it). A change of Dot, or saving Send on while it is
on, does not move it; the list and the dot do not read it. Turning both off deletes ALL
of that user's stored notifications of the app, dismissed ones included, deliveries
first, and so frees their ids; with only one switch off nothing is deleted.

**Routes** (all under `/api/v1`):
- `POST apps/send-app-notification` and `POST apps/clear-app-notification`:
  the embedded app's own OAuth token, `read` or `write`, through an explicit
  method-and-path exception (`ReadScopePaths` is not enlarged); a session or personal
  token fails the own-app check. Classified app-allowed with activity "Notification: sent"
  (new verb `sent`) and "Notification: removed", kind write; readonly-allowed. The
  middleware's `Idempotency-Key` is ignored: the app's id is the key. Limits, per user and
  client across grants, one-minute window, own scopes, counted whatever the outcome: 20
  sends, 120 clears; the per-grant ceiling still applies. The budget is charged exactly
  once per request, after the own-app principal check and BEFORE the body is decoded or
  validated, so malformed JSON, an oversized body and invalid fields count too; a caller
  that is not an app is refused before any charge. Every accepted request answers
  the same empty success (stored, updated, dropped, dismissed, no destination): no id, no
  count, no status. Equal responses are promised, equal timing is not. Uninstalling
  revokes the app's tokens, so a send after an uninstall answers the frozen 401, not
  `app_notifications_not_approved`; that code is for a live token whose install lacks the
  permission.
- `GET apps/get-app-notification-list`: live session, app-denied.
- `POST notification/dismiss-notification` (existing): keeps its authentication for
  low-balance rows; an app row needs a live session. Dismissing a row of an inert app is
  allowed: it only hides.
- `get-notification-list` never returns app rows.

**Validation** (`model.SendAppNotificationRequest.Validate`). The refused set: every
control and format character (U+0000 included, which PostgreSQL cannot store; bidi
controls and zero-width characters included), the line and paragraph separators U+2028 and
U+2029, U+FFFD (what the JSON decoder leaves of invalid UTF-8) and the blank fillers U+115F,
U+1160, U+3164, U+FFA0 and U+2800 (`model.IsBlankFiller`, used by notification validation
only, so no stored manifest becomes invalid). The id: 1 to 200 code points,
compared exactly, never trimmed, refused on the whole set. The text: at most 200 code
points, refused on the whole set except U+200D, the zero-width joiner, so emoji sequences
work; a text that renders as nothing (only spaces, joiners, variation selectors U+FE00 to
U+FE0F and fillers) is refused as empty. The path, absent stored as NULL:
`model.ValidAppPath` (at most 200 bytes, one leading `/`, no backslash; the set minus the
fillers refused in the raw string, and in the part before `?` or `#` once percent-decoded;
no `..` segment raw, decoded once or twice), plus the fillers refused in the raw string;
and the whole path, query and fragment included, must percent-decode and is checked
decoded: the decoded string holds nothing of the set and no filler.
Expiry: `YYYY-MM-DD HH:MM:SS` exactly (it must re-format to the string sent: no fraction,
no surrounding space), UTC, default 7 days from now, an explicit one in the future and at
most 30 days ahead. The activity log never holds the id, text or path.

**Send, in one transaction.** Lock the user row; through the port take the client share
lock and re-check the presenting token (still live, this user, this client), the app
(available, not inert) and the install (approved, notifications granted, its
`approval_id`); read the switches. Then: delete that user's and app's expired rows of
every state (deliveries first), so an expired incarnation of the id is gone and the cap
below counts unexpired active rows only (an expired row never pushes out a live one);
look the id up. Dismissed and unexpired: nothing changes. Active:
update text, path, expiry and the update time only, with a conditional update that cannot
undo a dismissal; no delivery is created. Absent with both switches off: nothing is
stored. Absent otherwise: evict the oldest active rows beyond 19 by `(first_seen_at, id)`,
deliveries first; insert the row (active at once, the captured `approval_id`); when it
is externally eligible (Send on and now not before `notify_send_since`), create
deliveries exactly as a low-balance warning does (`createDeliveries`: one per
destination of every offered provider). Clear: the same checks, then deliveries and the
row, a dismissed one included; a missing id succeeds. Clear does not recall a message
already handed to a provider.

**Lock order, everywhere.** User, then client (share for send, clear, dismissal of an app
row and switch changes; exclusive for invalidation, users in id order), then deliveries,
then notifications. Dispatch keeps lease, delivery, notification and takes no user or
client lock afterwards. Dismissal of an app row takes the user lock first, then the client
share lock, then its notification lock, so it serializes with send and clear (a send that
read the row as active commits before the dismissal reads it), and writes only the state
and its time. The expiry sweep fences the worker's lease first and then locks its users (in id order),
the order of the daily reminder's fenced writes (fence, then the user row); the reverse let
a stale worker's sweep and the live worker's reminder deadlock on PostgreSQL. A request
holding a user row for long therefore also holds back the worker's lease renewal, as it
already did for the reminder.

**The app kind.** `NotificationKindApp` with typed facts and its own hydration; a handler
beside `lowBalanceKind`. Eligible while: the user is active; apps are on and the app is
embeddable and not inert under `ECONUMO_APPS_USER_INSTALL`; the install is approved with
notifications and its `approval_id` equals the row's; Send is on and the row's activation
is not before `notify_send_since`; the row is active and not expired. An inert app's deliveries are held, not skipped. The external lifetime is the
earlier of the expiry and activation plus 24 hours. The time range and push deadline are
the shared helpers. The Inbox switch hides the Apps section and its part of the badge; it
does not stop external copies or the dot.

**Rendering.** Telegram: a fixed localized attribution line naming the app, the app's
text, then a line with Econumo's link to `/apps/<client id>` (with the encoded `p` when
there is a path). No parse mode and no entities are ever sent, so nothing of the app's is
markup; a literal URL in the text may still be made clickable by Telegram, and the docs
say so. As defence in depth the external messages drop control and format characters
(except U+200D) and the two separators from the stored text at render, without cutting it
or changing the row; the attribution line is fixed, and the app's name in it is
`CleanName`d (separators and fillers dropped too). Web push: payload version 1 with the
incarnation id as tag, the attributed title,
the text as body, the same Econumo path as `url`, and the deadline as `expires`. In the
SPA app names and texts are text nodes in bidi-isolated elements, never linkified. An app
notification never takes the look or title of Econumo's own warnings.

**Cleanup.** In the same transaction and BEFORE the statement that removes or changes the
approval, deliveries first: in `dropClientAccess` (disconnect, delete, a manifest refresh
that changes permissions either way, `--no-app-url`, uninstall, revoke of an embedded
grant), in `RevokeAllForUser` (reclaim, deactivation), before an uninstalled mark is
removed (only when a mark exists and is being removed: an install request for a global
app that is already approved deletes nothing), and on client deletion for every state.
Migration 20261218000000 adds a partial index led by the client
(`notifications (client_id, user_id, expires_at) WHERE client_id IS NOT NULL`) for these deletes. A failure rolls the invalidation back.
With `ECONUMO_APPS_USER_INSTALL` off nothing is deleted: lists and dots hide, tokens are
refused, deliveries are held. Expired rows are deleted by the leased worker (also with no
external provider configured), at start and regularly, 100 rows per transaction, selected
by `(expires_at, id)`, re-checked under the user lock (the users locked before the lease is
fenced), deliveries first.

**The dot and the list.** `hasNotifications` comes from one batched query over the
eligible `(client, approval)` pairs: active, unexpired rows of that generation. False with
the Dot switch off, no current grant, another generation, an uninstalled or inert app,
nothing active. Send off and the Inbox switch off do not put it out. The current grant
is read with a narrow batch query that returns client ids only. The list returns the
incarnation id, the client id, the app's name and logo (an app map beside the items, not
repeated per row), the text, the path and the expiry, newest activation first then id,
`items` never null; it needs Send on and the Inbox switch on.

**Frontend.** The approval screen shows "It will be able to send you notifications." and
sends the acknowledgement; the app's settings page has the two switches; the Notifications page
lists the apps that may notify, each linking to its switches; the dot sits on the logo in
the sidebar row, the rail and the phone tile, announced through each launcher button's
accessible description (the rail button's own label would hide text placed inside it);
the Inbox gains an "Apps" section counted in the badge. The section, its part of the
badge and the dot are rendered only from a SUCCESSFUL response of the current session
received after mount, while online: never from a list kept in memory offline, after a
failed refresh, or from a previous session. In `web/src/features/apps` (`answers.ts`):
the state is live only after a real server answer that landed since the observer mounted
and since the browser's connectivity last changed, with no failed fetch since; a cache
write (`setQueryData`, a restored snapshot) never counts. The Inbox does not read "All
caught up" while that answer is still on its way. The per-app switches stay disabled
offline, while saving and until the apps list is fresh; a failed save shows an inline
message and keeps the old values. The dot is white on the selected launcher (a ring in the
surface's colour in every state); while the desktop Apps group is collapsed no dot shows
anywhere (known limit). A tap opens
the app at the path and does not dismiss. Dismissal and the switches are disabled offline
(`useOnline`), not queued. Both lists poll each minute as they do today, refetch on focus
and reconnect, and are invalidated by dismissal, a switch change, uninstall, refresh and
approval, by a change of the common Inbox switch (the notification list) and by revoking
an embedded app in Connected apps (both lists); session teardown clears them and late
answers, of queries and of mutations alike, are fenced. Metrics (categorical
properties only): `appAppNotificationSendChanged`, `appAppNotificationDotChanged`,
`appAppNotificationOpened`, `appAppNotificationDismissed`. All 11 locales; the
Notifications page introduction is broadened beyond low balance and stays
channel-neutral.

**Docs.** `docs/apps.md` replaces "reserved" with the whole contract: request and
response, limits, the text, id, path and expiry rules, the approved-install requirement
and re-approval, what a repeat does and does not do, how long a dismissed id stays
dismissed (until its expiry, a clear, or the user turning both switches off), clear and reuse (a late retry of clear can remove a newer notification with the
same id), fan-out, the 24-hour external cutoff, no delivery receipt, that the user's
settings are not disclosed, clickable links in Telegram, and revocation on uninstall and
reclaim. The pull request description repeats: once app rows exist, a rollback past pull
request 4 is unsafe.

**Rollback.** Once app rows exist in `notifications`, rolling back past pull request 4 is
unsafe. The pull request description and the release notes must repeat this.

**Known limits.** The persisted apps list keeps `notificationSettings`: the switches render
from it disabled until a live answer, and nothing can be written from it. The Notifications
page's list of apps that may notify is shown from the cached apps list, which carries no
notification state. The stricter character rule of this pull request (U+2028, U+2029,
U+FFFD and invalid UTF-8 refused in manifest paths, origin and website through the shared
`isAppInvisible`) applies to manifests too; acceptable because no release has shipped
embedded apps yet, so no stored manifest predates it. A manifest refused at refresh keeps
its old stored copy.

**Known follow-up, outside this pull request.** `httpx.Decode` answers 500 for a truncated
JSON body such as `{` on every JSON route (it does not map `io.ErrUnexpectedEOF` to a
validation error). Pre-existing; the two app routes charge their budget before decoding,
so such a request still counts.

## Build order

A stack of pull requests, each green in CI and safe to deploy alone, since `main` is
production. Each goes through its own plan, plan review and agent review.

1. **Platform backend.** Schema, guarded fetching, CLI, install lifecycle, the route
   classification and its guard, session checks, codes and their invalidation, CORS.
   Ships dark: `ECONUMO_APPS_USER_INSTALL` defaults OFF in this PR and no global app has a
   manifest, so nothing is reachable. Existing OAuth behaviour and goldens unchanged.
2. **Platform frontend.** Settings → Apps, the approval screen, launchers, the app page and
   frame handshake, `docs/apps.md`. Turns the user-install default ON. No notification
   switches, permission lines or dots yet.
3. **Activity log.** Storage, attribution, REST and MCP instrumentation, the request
   ceiling, the purge and the UI together.
4. **Universal notifications table.** The migration and the kind-aware worker with
   low-balance as its only kind. Existing JSON, goldens and delivery history unchanged.
   No app rows, no send route.
5. **Notifications from apps.** The manifest capability and its approval line, send and
   clear, the Inbox section, the two switches, delivery, the dot.

### Rules of the repository

- Analytics: `appAppActivityView`, `appAppInstall`, `appAppUninstall`, `appAppApprove`, `appAppOpen` (with the surface), fired in the shared hooks. The property is the app's
  access and whether it is global, never its name or origin.
- Offline: install, uninstall, approve and update read `useOnline`; the routed pages
  show `OfflineNotice`.
- Regression plan: new section for Apps (global app appears, first-run approval for read
  and for write, approval asked again after an access change, launcher on desktop, rail and phone, page, settings,
  install by address with approval, uninstall of a custom and of a global app, reinstall, an app notification in the Inbox and in the external channel, the dot on the launcher and the two per-app switches, the activity list after an app's write and after its reads, offline, readonly, app lock, phone 📱).
- `CLAUDE.md`: the MCP/OAuth section gains the install record, silent sign-in, the `write` scope and its
  route classification and the manifest; Configuration gains the new variable.
- Logging: `client_id` and `grant_id` on the operation line; never the origin's query or the
  launcher text.

## Left to the builder

- The exact option name and shape for the apps order.
- The sets of activity subjects and verbs, proposed in the plan with the classification
  table, and which handlers report the id of the thing they changed.
- The columns of the universal `notifications` table and where the kind-specific facts
  live (columns, a JSON column or per-kind side tables).
- The list query that merges write rows with per-day read summaries under one cursor.
- Whether the manifest is validated by a hand-written `Validate()` in `model` (expected).
- Wording of the consent text and of every new string.
- The install table's exact columns and name.
- How the page route keeps one frame instance alive across `route` changes.
- The migration version, above every released migration.
- How the manifest origin is registered as the client's redirect URI for the exchange.

## Open questions for Dmitry

None.

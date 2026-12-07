# Embedded apps

Status: design, awaiting approval. Econumo side only.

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
- An app can register three surfaces: a **launcher** (sidebar entry), a **page** (frame) and
  a **settings** view (frame).
- The launcher is drawn by Econumo, never framed: a button that may be an icon alone, with a
  little customization (name, an optional notification mark, an optional short text). Its
  format must leave room for more customization later. Tapping it loads the app's frame.
- When a user connects an app, the app asks for access: **read-only or full write**. Start
  with these two levels; move to per-area permissions later.
- Shares are created from inside Econumo (share's page surface).
- A framed app acts as the user through a token handed to it by the shell (approach A below).

Everything else in this document is the designer's call unless marked otherwise.

## Goals

- A global app with a manifest shows its launcher to every user with no action from them.
  The first tap asks for the access the app requests; after approval the app runs.
- A user can install an app by its address, approving it in the same flow, and can
  uninstall any app.
- A frame gets a scoped, short-lived token without running OAuth itself and without storing
  anything, so it works in Safari and in the iPhone home-screen PWA.
- An app approved for write access can call the API as the user, except the routes closed to
  every app.
- Every API route is classified for app access, enforced by a guard test, so the later move
  to per-area permissions is a change of table and consent text, not of mechanism.
- The shell-to-app contract is small, versioned and identical for all frames.
- share.econumo.com can be embedded. It is the acceptance case.

## Non-goals

- User-made or AI-generated apps, and storing or serving app code (step 2).
- Per-area permissions ("see accounts, add transactions") and per-account limits. Prepared
  for, not built. Until they exist a calendar can only ask for `read`, which carries
  transactions; whether the household is the user's accepted connections is still open.
- Widening today's `read` scope. It stays the nine `GET` paths of
  `middleware.ReadScopePaths` (so it does not include budgets); an app that needs more asks
  for `write` until per-area permissions exist.
- Apps as widgets on dashboards or inside existing screens.
- Custom dashboards and custom transaction fields (separate work).
- The changes inside share and the new apps themselves (other repositories).
- A published SDK package. A short protocol document and a reference client are enough.

## Anti-goals

- App code never runs on Econumo's origin and never sees the session token.
- The sidebar never shows app-supplied markup or images, and never waits on an app's server.
- An app cannot widen its own access: access comes from the manifest the user approved.
- No app, whatever it was granted, reaches account-security routes.
- No new top banner; nothing is requested from an app, and no token exists for it, before
  the user has approved it.

## Constraints from the existing system

- The OAuth server exists only when `ECONUMO_URL` is a secure origin. Without it there are no
  apps: the Settings entry and the sidebar section are absent.
- Econumo answers `frame-ancestors 'none'`; that stays. Econumo frames apps, never the
  reverse, and consent is never shown inside a frame.
- CORS is same-origin by default (`ECONUMO_CORS_ALLOW_ORIGIN`). This design does not change
  it: an app calls Econumo's API from its own server, not from the frame.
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

**A. The shell hands the frame a token (chosen).** The user approves the app once at the top
level. Whenever a frame opens, the shell asks Econumo for a short-lived token for that app
and user and posts it to the frame's registered origin. Works in partitioned-storage
browsers, keeps consent out of frames, and a later stored app gets its token the same way.
Costs one mint route, the handshake and manifest storage.

**B. The app runs normal OAuth itself.** Nothing new on the server, but storage inside
third-party frames is partitioned in Safari, popups from frames are blocked, and the launcher
has no token until the app was opened. Fine for an app's standalone site, poor when embedded.

**C. Econumo proxies the app under its own address.** No cross-origin work, but app code
would run with Econumo's origin and the user's full session, and step 2 could never be made
safe. Ruled out.

Dmitry picked A. An app may still support B for its standalone site.

For access rights three granularities were weighed: two levels (read-only or full write);
per area, read or write; per area and per account. Dmitry picked two levels now, per area
later. Per account is ruled out for now.

## Design

### Manifest

An embeddable app is an OAuth app carrying a manifest, stored as one JSON text column on
`oauth_clients` (both engines, new migration).

```json
{
  "version": 1,
  "name": "Share",
  "names": { "ru": "..." },
  "icon": "<a name from icons/icons.json>",
  "origin": "https://share.econumo.com",
  "access": "read",
  "page": "/embed",
  "settings": "/embed/settings",
  "launcher": { "display": "full", "url": "/embed/launcher" }
}
```

- `origin` is an https origin (http only on loopback); `page`, `settings` and
  `launcher.url` are paths on it. `page` is required; the rest is optional.
- `icon` is a name from the shared catalogue `icons/icons.json`. No remote images.
- `access` is `read` or `write`. An unknown value or version is refused. The field is a
  single word now; the per-area step replaces it with a list under a new manifest version.
- `launcher` is an object so customization can grow without a new version. `display` is
  `full` (icon and name, the default) or `icon` (icon alone, name as the tooltip and
  accessible label). `url`, if present, serves the live mark and text (see Launcher content).

**Global apps** get their manifest from the operator:

```
app:update <id> --manifest <file|https-url>     # validates, stores a copy
app:update <id> --no-manifest                   # the app stops being embeddable
```

`app:show` and `app:list` print whether an app is embeddable and its access.

**User-installed apps.** On Settings → Apps the user enters an address. Econumo's server
fetches `https://<host>/.well-known/econumo-app.json` through the SSRF guard (https only,
size and time limits, no redirects to another host), validates it and requires its `origin`
to equal the address's origin. The user is shown the approval screen for what was fetched;
approving stores a non-global client owned by that user, visible only to them, together
with its embed grant, in one transaction. Declining stores nothing. Installing an app the
user already has returns the existing one. "Check for updates" refetches. Installs are
rate-limited per user, and gated by `ECONUMO_APPS_USER_INSTALL` (default on; off leaves only
global apps), documented in `docs/full.env.example`.

**Manifest changes.** Econumo never refetches on its own. A change that alters `origin` or
`access` (by `app:update` or "Check for updates"), and `--no-manifest`, revoke every live
embed grant of the app in the same transaction: the next tap asks again with the new facts.
Other changes keep grants. The shell therefore never posts a token to an origin, or with an
access, the user did not approve.

### Installed, initialized, uninstalled

- A global app with a manifest is **installed for every user**: its launcher is in the
  sidebar with no action from them. A user-installed app is installed for its owner.
- An app is **initialized** for a user when they approve it, which creates the embed grant.
  A user-installed app is initialized during installation. A global app is initialized on
  the user's first run.
- **Tapping a launcher with no live embed grant shows Econumo's approval screen in place of
  the frame**, whatever the reason: a global app never run, a grant revoked by a manifest
  change, by the Connected apps page, by a reclaim or by the 90-day idle expiry. The screen
  shows the name, "Official" for a global app or the origin's host for a user-installed
  one, and what the access means in words (read: accounts, transactions, categories, tags,
  payees, currencies and your profile; write: everything you can do in Econumo except your
  sign-in and security settings). Approve creates the grant and loads the frame; Not now
  returns to the previous page. There is no redirect and no code exchange, because the
  party receiving tokens is Econumo's own shell.
- Without a live grant the launcher is the static row only: no request goes to the app.
- **Uninstall** works on any app and always revokes the user's embed grant and its tokens.
  For a user-installed app it also deletes the client. For a global app it records the app
  as uninstalled for that user (a user option), which removes the launcher; the app stays
  listed on Settings → Apps under available apps, and installing it again puts the launcher
  back, to be approved on the next tap. There is no separate hide or disconnect.

### Embed grant

- New column `oauth_grants.kind` (`code` default, `embed`). At most one live embed grant per
  user per app. Embed grants are not counted or retired by `MaxGlobalGrantsPerUser`, and a
  code exchange for the same app never revokes them. Their refresh-token hash is the hash of
  a random secret nobody is given. The grant's scope is the manifest's access at approval.
- The existing Connected apps page lists embed grants too, labelled as shown in Econumo.
  Revoking one there leaves the app installed; the next tap asks again.
- Reclaim, deactivate, `app:disconnect` and `app:delete` treat embed grants like any grant.
- The 90-day idle expiry applies; minting a token counts as use. Today only the refresh
  path moves `last_used_at` and `expires_at`, so the mint needs a new touch query on both
  engines.
- An embed grant and a code-flow grant of the same app (share connected standalone) are
  independent: both are listed on Connected apps, Uninstall revokes only the embed grant,
  and revoking the standalone one leaves the embedded app approved.

### Access: read and write

- New token scope `write`, issued only under an embed grant in this step (the code flow
  keeps granting `read` or `mcp` as today).
- A `write` token is admitted on every `/api/v1` route classified **app-allowed**, `GET` and
  `POST`, and is refused with the frozen 401 on every route classified **app-denied** and on
  `/mcp`.
- App-denied: everything that changes or reveals how the account is signed into or who may
  act for it: password, email change, sessions, personal tokens, linked sign-in providers,
  the `authserver` and `oauth` routes, account deletion, and `import/ingest-*`. The builder
  proposes the full list in the plan for Dmitry to read; when unsure, deny.
- The classification is a table in `internal/web/middleware` beside `ReadScopePaths`, with a
  guard test (in the manner of the apiparity route guard) that fails when a registered route
  is in neither list. In the per-area step each app-allowed entry gains an area and a level.
- An app's writes are ordinary writes: they bump revisions, appear on the user's other
  devices, are refused with 402 for a `readonly` user, and carry no idempotency guard unless
  the app sends a key.
- The operation log line of a request made with an app token carries `client_id`.

### Routes (all under `/api/v1/authserver/`)

| Route | Purpose |
|---|---|
| `GET get-app-list` | the caller's apps (global and own): id, localized name, icon, origin, surfaces, launcher display, access, `isGlobal`, `isInstalled`, `isApproved` |
| `POST preview-app` | fetch a manifest from an address and return it; stores nothing |
| `POST install-app` | by address: fetch again, refuse if origin or access differ from what was previewed, store the client and its embed grant. By id: put a global app back |
| `POST update-app` | refetch a user-installed app's manifest |
| `POST uninstall-app` | revoke the embed grant and tokens; delete a user-installed client, or mark a global app uninstalled for the caller |
| `POST approve-app` | create the embed grant for an installed app (idempotent: an existing live one is returned) |
| `POST issue-app-token` | mint an access token under the live embed grant; a coded error when there is none, which the shell answers with the approval screen |

- `approve-app` and `issue-app-token` accept only a `session` token of scope `full`; a PAT or
  an OAuth token gets the frozen 401. `model.Principal` carries no token kind today (a
  full-scope PAT is indistinguishable from a session), so the kind is added to the principal
  and checked in the handler. Every other route in the table except `get-app-list` follows the
  same rule. All of these are app-denied.
- `issue-app-token` is sent WITHOUT an `Idempotency-Key`: a mint is not a retried write, a
  replay must return a token and not 409, and a key per mint would fill `idempotency_keys`.
- `issue-app-token` takes the user row lock, captures the generation, and inserts through
  the existing fenced `IssueOAuthAccessToken`. Token lifetime 15 minutes (not the 1 hour of
  exchanged tokens: nothing revokes these on sign-out). Returns `{token, expiresAt}`.
- `approve-app`, `uninstall-app` and `issue-app-token` join `ReadonlyAllowedPaths`
  unconditionally, so an expired trial keeps its apps and can still approve one. A `write`
  token minted for a readonly user is harmless: the middleware answers its POSTs with 402.
  `preview-app`, `install-app` and `update-app` are ordinary writes (402 for readonly).
- Per-user rate limits on `issue-app-token` and on `preview-app` with `install-app` (own
  scopes).
- Every new route gets apiparity scenarios, error codes in the catalogue and all 11 locales.

### Shell

- **Sidebar.** A section below the main navigation and above the account tree lists the
  user's installed apps. Each row is Econumo's own component: icon,
  name (omitted for `display: icon`; such rows sit side by side), optional mark (a dot),
  optional short text (one line, truncated by the shell, at most 40 characters kept, `full`
  rows only). In the collapsed rail: icon with the dot. The user can reorder rows; stored in
  a user option. On phones the section is part of the sidebar shown on the home screen.
- **Page.** `/apps/:appId/*` renders the frame inside the normal layout. The rest of the
  path is passed to the app and kept in sync (see `route`), so reload, back and deep links
  work. Without a live grant, this route shows the approval screen.
- **Settings.** `/settings/apps/:appId` renders the settings frame under a header that
  carries the app's name, its access in words, Uninstall and, for a user-installed app,
  Check for updates. An app with no settings surface gets the header alone. `/settings/apps`
  lists installed apps, then global apps the user uninstalled (with Install), and holds the
  install-by-address field.
- **Frame.** `sandbox="allow-scripts allow-same-origin allow-forms allow-popups
  allow-downloads"`, no top navigation, `referrerpolicy="no-referrer"`. While the frame has
  not said `ready`, the shell shows its usual loader; after 10 seconds, an error state with
  Retry. Offline, both routes show `OfflineNotice` instead of a frame.
- Frames live inside `RequireAuth`, so the app lock hides them.
- Tokens are held in memory, one per app, shared by its frames and its launcher fetch, and
  renewed shortly before expiry. They are dropped on sign-out and on user change.

### Shell-to-app contract (version 1)

`postMessage`, JSON objects `{econumo: 1, type, ...}`. The shell posts only to the manifest
origin and accepts messages only from the frame's own window with that origin.

| From | Type | Payload |
|---|---|---|
| app | `ready` | none; the app is listening |
| shell | `init` | `token`, `expiresAt`, `issuer`, `surface` (`page`/`settings`), `path`, `language`, `theme` (`light`/`dark`), `timezone` |
| shell | `token` | a renewed `token`, `expiresAt` |
| shell | `theme`, `language` | the new value |
| shell | `route` | `path`, when the user navigates the shell (back/forward) |
| app | `route` | `path`; the shell replaces its own URL |
| app | `navigate` | `to`: an Econumo path such as `/budget`; the shell routes there |
| app | `launcher` | `mark`, `text`; updates the sidebar row at once |
| app | `token` | asks for a fresh token |

`navigate` is honoured only for routes inside the signed-in application layout. Anything
else (`/oauth/*`, `/login`, `/logout`, `/register`, absolute URLs, another app's routes) is
ignored. Unknown types are ignored by both sides. The contract is documented in `docs/apps.md` with a
reference client of about a hundred lines.

**Identity for the app's server.** The app's backend verifies a token by calling
`GET {issuer}/api/v1/user/get-user-data` with it and keys its users by `(issuer, user id)`.
It must only trust issuers it has been configured for, because any Econumo instance can
register the app and assert its own user ids. This goes in `docs/apps.md`.

### Launcher content

- With a `launcher.url` in the manifest and a live embed grant, the shell requests it with the
  app token as bearer and reads `{"mark": bool, "text": string}`. The app must allow
  Econumo's origin in CORS. Anything else (error, timeout of 5 seconds, wrong shape) leaves
  the row as icon and name.
- Refreshed after sign-in once the shell is interactive, when the tab regains focus (at most
  once a minute per app), and when the app's page closes. The last answer is cached per user
  and app and shown offline without the mark.
- This request never goes through the SPA's `api` client, which attaches the session token.
- An open frame's `launcher` message replaces the row's content immediately.

### Rules of the repository

- Analytics: `appAppInstall`, `appAppUninstall`, `appAppApprove`, `appAppOpen` (with the surface), fired in the shared hooks. The property is the app's
  access and whether it is global, never its name or origin.
- Offline: install, uninstall, approve and update read `useOnline`; the routed pages
  show `OfflineNotice`.
- Regression plan: new section for Apps (global app appears, first-run approval for read
  and for write, approval asked again after a revoke, launcher forms, page, settings,
  install by address with approval, uninstall of a custom and of a global app, reinstall, offline, readonly, app lock, phone 📱).
- `CLAUDE.md`: the MCP/OAuth section gains the embed grant, the `write` scope and its route
  classification, the mint route and the manifest; Configuration gains the new variable.
- Logging: `client_id` and `grant_id` on the operation line; never the origin's query or the
  launcher text.

## Left to the builder

- The exact option names and shapes for sidebar order and uninstalled global apps.
- Whether the manifest is validated by a hand-written `Validate()` in `model` (expected).
- Wording of the consent text and of every new string.
- Query shapes for the embed-grant uniqueness (a partial unique index, or a check under the
  user row lock).
- How the page route keeps one frame instance alive across `route` changes.
- The migration version, above every released migration.
- Whether an embed-only client needs redirect URIs at all.

## Open questions for Dmitry

1. Does share need Econumo data after the frame is closed (a viewer opening a share link
   later, a share that refreshes)? An embed token lasts 15 minutes, has no refresh token and
   exists only while the owner's Econumo is open. If yes, share keeps its standalone
   connection for that and the embedded page is only where shares are created and managed,
   or the grant model here must change.
2. Share's API calls: this design assumes an app talks to Econumo from its server. If a
   frame must call Econumo from the browser, registered app origins need CORS on the routes
   their access admits, which is an addition to this design.
3. Sidebar placement: below navigation and above accounts is a guess.
4. User installs on the cloud instance: on by default here. A user-installed app can ask for
   write access to that user's own data after their approval; turn the default off if the
   cloud should carry only your apps at first.

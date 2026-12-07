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
- No new top banner; no code or token is issued for an app before the user approved it.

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
with its approved install record, in one transaction. Declining stores nothing. Installing an app the
user already has returns the existing one. "Check for updates" refetches. Installs are
rate-limited per user, and gated by `ECONUMO_APPS_USER_INSTALL` (default on; off leaves only
global apps), documented in `docs/full.env.example`.

**Manifest changes.** Econumo never refetches on its own. A change that alters `origin` or
`access` (by `app:update` or "Check for updates"), and `--no-manifest`, clear every user's
approval of the app and revoke its grants in the same transaction: the next tap asks again
with the new facts. Other changes keep both. The shell therefore never posts a code to an
origin, or for an access, the user did not approve.

### Installed, initialized, uninstalled

- A global app with a manifest is **installed for every user**: its launcher is in the
  sidebar with no action from them. A user-installed app is installed for its owner.
- An app is **initialized** for a user when they approve it, which is stored on the install
  record. No grant exists yet; the app obtains one when it first redeems a code.
  A user-installed app is initialized during installation. A global app is initialized on
  the user's first run.
- **Tapping a launcher with no valid approval shows Econumo's approval screen in place of
  the frame**, whatever the reason: a global app never run, an approval cleared by a manifest
  change, by revoking the app on the Connected apps page or by a reclaim. The screen
  shows the name, "Official" for a global app or the origin's host for a user-installed
  one, and what the access means in words (read: accounts, transactions, categories, tags,
  payees, currencies and your profile; write: everything you can do in Econumo except your
  sign-in and security settings). Approve records the approval and loads the frame; Not now
  returns to the previous page. There is no redirect and no code exchange, because the
  party receiving tokens is Econumo's own shell.
- A token the app lost or let expire is not the user's problem: while the approval stands,
  the app asks for a code and redeems it, with no prompt.
- **Uninstall** works on any app and always revokes every grant and token the user has for
  it, a standalone connection to the same app included.
  For a user-installed app it also deletes the client. For a global app it records the app
  as uninstalled for that user (a user option), which removes the launcher; the app stays
  listed on Settings → Apps under available apps, and installing it again puts the launcher
  back, to be approved on the next tap. There is no separate hide or disconnect.

### Install record and grants

- New table (both engines), one row per user per app: state (approved, uninstalled), the
  access and origin that were approved, timestamps. It is the user's approval, the
  "uninstalled" mark for a global app, and what the code route checks. The sidebar order
  stays a user option.
- New route `issue-app-code` (below) returns a standard authorization code for an approved
  install: bound to the client, the user, the frame's PKCE challenge, the approved access
  as scope, and the current `credentials_generation`; redirect URI is the manifest origin.
  Same lifetime and single use as today's codes.
- The app redeems the code at `/oauth/token` with `redirect_uri` = its origin and its PKCE
  verifier (plus its secret if it has one). The existing exchange runs unchanged and yields
  a normal grant with a rotating refresh token.
- One live grant per user per embeddable app: an exchange replaces the user's earlier grants
  for that app, global apps included (an exception to the coexistence rule, which exists
  for clients like Claude that have no manifest). The app keeps the newest tokens per user.
- The Connected apps page lists these grants as it does today. Revoking there also clears
  the approval, so the next tap asks again.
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
| `POST install-app` | by address: fetch again, refuse if origin or access differ from what was previewed, store the client and its approved install record. By id: put a global app back |
| `POST update-app` | refetch a user-installed app's manifest |
| `POST uninstall-app` | revoke the user's grants and tokens for the app; delete a user-installed client, or mark a global app uninstalled for the caller |
| `POST approve-app` | record the approval of an installed app (idempotent) |
| `POST issue-app-code` | `{id, codeChallenge}` → `{code}` for an approved install; a coded error when there is no valid approval, which the shell answers with the approval screen |
| `POST set-app-launcher` | called by the APP with its own token: `{mark, text}` for the token's user and client |

- `approve-app` and `issue-app-code` accept only a `session` token of scope `full`; a PAT or
  an OAuth token gets the frozen 401. `model.Principal` carries no token kind today (a
  full-scope PAT is indistinguishable from a session), so the kind is added to the principal
  and checked in the handler. Every other route in the table except `get-app-list` follows the
  same rule. All of these are app-denied.
- `issue-app-code` is sent WITHOUT an `Idempotency-Key`: it is not a retried write, a replay
  must return a code and not 409, and a key per call would fill `idempotency_keys`. It
  takes the user row lock and captures the generation like `approve-authorization`.
- `set-app-launcher` is admitted for a `read` or `write` token of an embeddable app and for
  nothing else (not a session). It writes only the caller's own launcher state: `mark`
  boolean, `text` up to 40 characters, plain text. It is allowed for a readonly user.
- `approve-app`, `uninstall-app` and `issue-app-code` join `ReadonlyAllowedPaths`
  unconditionally, so an expired trial keeps its apps and can still approve one. A `write`
  token held for a readonly user is harmless: the middleware answers its POSTs with 402.
  `preview-app`, `install-app` and `update-app` are ordinary writes (402 for readonly).
- Per-user rate limits on `issue-app-code`, on `set-app-launcher` and on `preview-app` with `install-app` (own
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
  work. Without a valid approval, this route shows the approval screen.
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
- The shell never holds an app's tokens.

### Shell-to-app contract (version 1)

`postMessage`, JSON objects `{econumo: 1, type, ...}`. The shell posts only to the manifest
origin and accepts messages only from the frame's own window with that origin.

| From | Type | Payload |
|---|---|---|
| app | `ready` | none; the app is listening |
| shell | `init` | `issuer`, `userId`, `surface` (`page`/`settings`), `path`, `language`, `theme` (`light`/`dark`), `timezone` |
| shell | `theme`, `language` | the new value |
| shell | `route` | `path`, when the user navigates the shell (back/forward) |
| app | `route` | `path`; the shell replaces its own URL |
| app | `navigate` | `to`: an Econumo path such as `/budget`; the shell routes there |
| app | `launcher` | `mark`, `text`; updates the sidebar row at once |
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
app with no reliable session in the frame (Safari) asks for a code on every open. The app
must only trust issuers it has been configured for, because any Econumo instance can
register the app and assert its own user ids. This goes in `docs/apps.md`.

### Launcher content

- The mark and the text are pushed by the app: its server calls `set-app-launcher` with its
  own token whenever they change, and Econumo stores them per user and app (on the install
  record). `get-app-list` returns them, so the sidebar makes no request to any app, shows
  them offline from the cached list, and shows nothing before approval.
- Time-based text ("Dinner tonight") is the app's job to refresh on its own schedule.
- An open frame's `launcher` message updates the row at once for this tab; it is not
  stored. The app is expected to push the same values.
- Uninstall and a cleared approval drop the stored values.

### Rules of the repository

- Analytics: `appAppInstall`, `appAppUninstall`, `appAppApprove`, `appAppOpen` (with the surface), fired in the shared hooks. The property is the app's
  access and whether it is global, never its name or origin.
- Offline: install, uninstall, approve and update read `useOnline`; the routed pages
  show `OfflineNotice`.
- Regression plan: new section for Apps (global app appears, first-run approval for read
  and for write, approval asked again after a revoke, launcher forms, page, settings,
  install by address with approval, uninstall of a custom and of a global app, reinstall, offline, readonly, app lock, phone 📱).
- `CLAUDE.md`: the MCP/OAuth section gains the install record, silent sign-in, the `write` scope and its
  route classification and the manifest; Configuration gains the new variable.
- Logging: `client_id` and `grant_id` on the operation line; never the origin's query or the
  launcher text.

## Left to the builder

- The exact option names and shapes for sidebar order and uninstalled global apps.
- Whether the manifest is validated by a hand-written `Validate()` in `model` (expected).
- Wording of the consent text and of every new string.
- The install table's exact columns and name.
- How the page route keeps one frame instance alive across `route` changes.
- The migration version, above every released migration.
- How the manifest origin is registered as the client's redirect URI for the exchange.

## Open questions for Dmitry

1. Do apps call Econumo's API from their server or from the browser? The token endpoint
   already answers cross-origin, so a frame can redeem a code itself, but the API does not:
   this design assumes API calls come from the app's server. Calls from a frame would mean
   opening CORS to registered app origins on the routes their access admits.
2. Uninstalling an embedded app also ends a standalone connection to the same app, because
   there is one grant per user per app. Say so if share's standalone site should survive it.
3. Sidebar placement: below navigation and above accounts is a guess.
4. User installs on the cloud instance: on by default here. A user-installed app can ask for
   write access to that user's own data after their approval; turn the default off if the
   cloud should carry only your apps at first.

# Embedded apps

Status: design, awaiting approval. Econumo side only.

## Intent

Econumo should become software each person can shape for themselves. The route chosen for
custom UI is an app platform: a separate web app, registered as an OAuth app, is shown inside
Econumo's own shell. Econumo stays the owner of identity, data and permissions; the app owns
its pixels and its own data.

Two steps were agreed:

1. **This design: first-party apps.** Apps built by the Econumo author (share first, then
   family functions such as a calendar and a kitchen assistant), shipped outside Econumo's
   release cycle.
2. **Later: user-made apps.** An app generated for one user and stored and served by Econumo
   itself. Not designed here, but step 1 must not close the door on it.

## Decided in the conversation

- Apps are embedded OAuth apps; step 1 is first-party apps, step 2 user-made apps.
- An app can register three surfaces: a **launcher** (sidebar entry), a **page** (frame) and
  a **settings** view (frame).
- The launcher is drawn by Econumo, never framed: an icon, the name, an optional notification
  mark and an optional short text. It opens the page.
- Shares are created from inside Econumo (share's page surface).
- A framed app acts as the user through a token handed to it by the shell (approach A below).

Everything else in this document is the designer's call unless marked otherwise.

## Goals

- A registered app appears in Settings, can be turned on by a user, and then has a sidebar
  launcher, a full-page frame and a settings frame.
- A frame gets a scoped, short-lived token without running OAuth itself and without storing
  anything, so it works in Safari and in the iPhone home-screen PWA.
- The shell-to-app contract is small, versioned and identical for all frames.
- share.econumo.com can be embedded with its existing `read` scope. It is the acceptance case.

## Non-goals

- User-made or AI-generated apps, and storing or serving app code (step 2).
- New data scopes: budgets, writes, or a household/identity scope. Share needs only `read`.
  A calendar or kitchen app should not be given `read` (it carries transactions); a narrow
  identity + household scope is the first follow-up, to be designed when that app exists.
  Whether the household is the user's accepted connections is an open product question.
- Apps as widgets on dashboards or inside existing screens.
- Custom dashboards and custom transaction fields (separate work).
- The changes inside share and the new apps themselves (other repositories).
- A published SDK package. A short protocol document and a reference client are enough.

## Anti-goals

- App code never runs on Econumo's origin and never sees the session token.
- The sidebar never shows app-supplied markup or images, and never waits on an app's server.
- An app cannot widen its own access: scope comes from the registration and the user's
  approval only.
- No new top banner; nothing is fetched from an app for a user who has not turned it on.

## Constraints from the existing system

- The OAuth server exists only when `ECONUMO_URL` is a secure origin. Without it there are no
  apps: the Settings entry and the sidebar section are absent.
- Econumo answers `frame-ancestors 'none'`; that stays. Econumo frames apps, never the
  reverse, and consent is never shown inside a frame.
- CORS is same-origin by default (`ECONUMO_CORS_ALLOW_ORIGIN`). This design does not change
  it: an app calls Econumo's API from its own server, not from the frame.
- A grant holds one scope. `read` admits `GET` on `middleware.ReadScopePaths` only.
- Credential mints follow the repo rule: user row lock first, insert fenced by
  `credentials_generation` inside the SQL.
- `readonly` users get 402 on POSTs outside `middleware.ReadonlyAllowedPaths`.
- Global apps come only from the CLI (`app:register`); a global app's grants for one user
  coexist up to `MaxGlobalGrantsPerUser`, least recently used revoked beyond it.

## Approaches

**A. The shell hands the frame a token (chosen).** The user turns the app on once at the top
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

## Design

### Manifest

An embeddable app is a **global** OAuth app carrying a manifest. Stored as one JSON text
column on `oauth_clients` (both engines, new migration), set by the CLI:

```
app:update <id> --manifest <file|https-url>     # validates, stores a copy
app:update <id> --no-manifest                   # the app stops being embeddable
```

```json
{
  "version": 1,
  "name": "Share",
  "names": { "ru": "..." },
  "icon": "<a name from icons/icons.json>",
  "origin": "https://share.econumo.com",
  "scope": "read",
  "page": "/embed",
  "settings": "/embed/settings",
  "launcher": "/embed/launcher"
}
```

- `origin` is an https origin (http only on loopback); `page`, `settings`, `launcher` are
  paths on it. `page` is required; the other two are optional.
- `icon` is a name from the shared catalogue `icons/icons.json`. No remote images.
- `scope` is `read` in this step. An unknown scope or version is refused at registration.
- A URL given to the CLI is fetched once; Econumo never refetches on its own. An app's
  release that changes the manifest needs `app:update` again.
- `app:show` and `app:list` print whether an app is embeddable.
- A manifest change that alters `origin` or `scope`, and `--no-manifest`, revoke every live
  embed grant of the app in the same transaction (designer's call): users turn the app on
  again and see the new facts. The CLI prints how many were revoked. Other changes keep
  grants. The shell therefore never posts a token to an origin the user did not approve.

### Turning an app on

Settings gets an **Apps** page (`/settings/apps`) listing embeddable apps with their state.
"Turn on" shows what the existing consent page shows (name, "Official", what the scope lets
the app read) and creates an **embed grant** directly: no redirect and no code exchange,
because the party receiving tokens is Econumo's own shell.

- New column `oauth_grants.kind` (`code` default, `embed`). At most one live embed grant per
  user per app. Embed grants are not counted or retired by `MaxGlobalGrantsPerUser`, and a
  code exchange for the same app never revokes them. Their refresh-token hash is the hash of
  a random secret nobody is given.
- "Turn off" revokes the embed grant and its tokens, like `revoke-connected-app`. The
  existing Connected apps page lists embed grants too, labelled as shown in Econumo.
- Reclaim, deactivate, `app:disconnect` and `app:delete` treat embed grants like any grant.
- The 90-day idle expiry applies; minting a token counts as use. Today only the refresh
  path moves `last_used_at` and `expires_at`, so the mint needs a new touch query on both
  engines.
- An embed grant and a code-flow grant of the same app (share connected standalone) are
  independent (designer's call): both are listed on Connected apps, "Turn off" revokes only
  the embed grant, and revoking the standalone one leaves the embedded app on.

### Routes (all under `/api/v1/authserver/`)

| Route | Purpose |
|---|---|
| `GET get-app-list` | embeddable apps: id, localized name, icon, origin, surfaces, scope, `isEnabled` |
| `POST enable-app` | create the embed grant (idempotent: an existing live one is returned) |
| `POST disable-app` | revoke it |
| `POST issue-app-token` | mint an access token under the live embed grant |

- `enable-app` and `issue-app-token` accept only a `session` token of scope `full`; a PAT or
  an OAuth token gets the frozen 401. `model.Principal` carries no token kind today (a
  full-scope PAT is indistinguishable from a session), so the kind is added to the principal
  and checked in the handler. The other two routes accept what the rest of the API accepts.
- `issue-app-token` is sent WITHOUT an `Idempotency-Key`: a mint is not a retried write, a
  replay must return a token and not 409, and a key per mint would fill `idempotency_keys`.
- `issue-app-token` takes the user row lock, captures the generation, and inserts through
  the existing fenced `IssueOAuthAccessToken`. Token lifetime 15 minutes (not the 1 hour of
  exchanged tokens: nothing revokes these on sign-out). Returns `{token, expiresAt}`.
- `enable-app`, `disable-app` and `issue-app-token` join `ReadonlyAllowedPaths`
  unconditionally, so an expired trial keeps its apps. The allowlist is a static path map;
  when a writing scope exists, the handlers refuse it for a readonly caller with 402.
- Per-user rate limit on `issue-app-token` (own scope).
- Every new route gets apiparity scenarios, error codes in the catalogue and all 11 locales.

### Shell

- **Sidebar.** A section below the main navigation and above the account tree lists the
  user's enabled apps. Each row is Econumo's own component: icon, name, optional mark (a
  dot), optional short text (one line, truncated by the shell, at most 40 characters kept).
  In the collapsed rail: icon with the dot. The user can reorder and hide rows; stored in a
  user option. On phones the section is part of the sidebar shown on the home screen.
- **Page.** `/apps/:appId/*` renders the frame inside the normal layout. The rest of the
  path is passed to the app and kept in sync (see `route`), so reload, back and deep links
  work.
- **Settings.** `/settings/apps/:appId` renders the settings frame under a header that
  carries the app's name, its scope in words and "Turn off".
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

- With a `launcher` path in the manifest, the shell requests `GET origin+launcher` with the
  app token as bearer and reads `{"mark": bool, "text": string}`. The app must allow
  Econumo's origin in CORS. Anything else (error, timeout of 5 seconds, wrong shape) leaves
  the row as icon and name.
- Refreshed after sign-in once the shell is interactive, when the tab regains focus (at most
  once a minute per app), and when the app's page closes. The last answer is cached per user
  and app and shown offline without the mark.
- This request never goes through the SPA's `api` client, which attaches the session token.
- An open frame's `launcher` message replaces the row's content immediately.

### Rules of the repository

- Analytics: `appAppEnable`, `appAppDisable`, `appAppOpen` (with the surface), fired in the
  shared hooks.
- Offline: enable/disable read `useOnline`; the two routed pages show `OfflineNotice`.
- Regression plan: new section for Apps (turn on, launcher, page, settings, turn off,
  offline, readonly, app lock, phone 📱).
- `CLAUDE.md`: the MCP/OAuth section gains the embed grant, the mint route and the manifest.
- Logging: `client_id` and `grant_id` on the operation line; never the origin's query or the
  launcher text.

## Left to the builder

- The exact option name and shape for sidebar order and hidden apps.
- Whether the manifest is validated by a hand-written `Validate()` in `model` (expected).
- Wording of the consent text and of every new string.
- Query shapes for the embed-grant uniqueness (a partial unique index, or a check under the
  user row lock).
- How the page route keeps one frame instance alive across `route` changes.
- The migration version, above every released migration.

## Open questions for Dmitry

1. Does share need Econumo data after the frame is closed (a viewer opening a share link
   later, a share that refreshes)? An embed token lasts 15 minutes, has no refresh token and
   exists only while the owner's Econumo is open. If yes, share keeps its standalone
   connection for that and the embedded page is only where shares are created and managed,
   or the grant model here must change.
2. Share's API calls: this design assumes share talks to Econumo from its server. If share's
   frame must call Econumo from the browser, registered app origins need CORS on the routes
   their scope admits, which is an addition to this design.
3. Sidebar placement: below navigation and above accounts is a guess.
4. Household for the family apps: left out here on purpose; needs a decision before the
   calendar.

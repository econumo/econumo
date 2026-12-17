# Embedded apps

An OAuth client with an app URL, shown inside Econumo in a frame: server rules, the three
`ECONUMO_APPS*` switches, app notifications and the SPA side. Fuller sources: spec
`2026-11-29-embedded-apps-design.md` (app notifications: its section "App notification rules"),
spec `2026-12-13-app-permissions-and-ai-design.md` (the permission list and app AI), plan
`2026-12-14-app-ai.md`, guide `docs/apps.md`. The OAuth server underneath is in `mcp-oauth-server.md`, the record of
what apps did in `audit-log.md`.

## Server

**Embedded apps** (spec `2026-11-29-embedded-apps-design.md`; routes in
`internal/authserver/api/routes.go`): an OAuth client with an app URL is embeddable. Off
unless `ECONUMO_APPS=true` (see Configuration switches below).

- Manifest at `<origin>/.well-known/econumo.json`, validated by `model.ParseAppManifest`; the
  re-marshalled copy, its name and the logo are stored in `oauth_apps` (one row per client
  with an `app_origin`, written with it under the client row lock; a client with an origin and
  no row fails closed), refreshed daily by a poller (an atomic claim per app) and by `app:update --refresh`; a failed fetch keeps the old copy. A
  global (operator) app's address is trusted; every user address goes through
  `internal/infra/safefetch` (SSRF guard, no proxy; SimpleFIN's private-host override never
  applies). Apps exist only via `app:register|update --app-url` or a user install. A manifest
  `issuers` list without this server's issuer (none while the OAuth server is off) refuses
  preview, install, approve, `issue-app-code` and the CLI (`authserver.app_not_for_server`)
  and closes an installed app while keeping it listed (tokens 401, codes/refreshes refused,
  notifications held and hidden; CORS and refreshes unchanged), read from the derived
  `oauth_apps.issuers` column; nothing is deleted.
- Permissions (`model.Permission`): the manifest's `permissions` list of `read`, `users`,
  `write`, `import`, `notifications`, `ai`, with at least `read` or `users`; an unknown name, a
  repeat, neither of the two, or `write`/`import` without `read` (their answers carry account
  data) makes the manifest invalid. `read`, `users`, `write`, `import` are required (all or nothing at
  approval), `notifications` and `ai` are optional (on by default on the consent, switchable
  later). `ai` is for global apps only (`aiNeedsGlobal`, `authserver.app_ai_not_allowed`): the
  calls run on the operator's provider. It is checked at preview, install, approve,
  `set-app-permissions` and refresh (a refresh to such a manifest is refused like an invalid
  one and keeps the stored copy), and again on every AI call (the client must be global
  NOW, so an app no longer global gets `app_ai_not_approved`).
  Stored as `model.PermissionSet`, the names sorted and space-joined. An approval covers the
  live manifest (`model.covered`, the one rule of the user's and the operator's approval) only
  when origin and requested set are equal, every required name is granted and nothing
  unrequested is. Any change of the manifest's list, an optional name included, is a
  permission change.
- `oauth_app_installs`: one row per (user, client), `approved` (the approved permission
  snapshot = origin + `requested_permissions`, what was granted in `granted_permissions`,
  and a fresh UUIDv7 `approval_id`),
  `uninstalled` or `consent_required` (an approval taken away by revoke, `app:disconnect --user`,
  reclaim, deactivate or deletion mark, a client-wide invalidation, or a user's Install;
  `app:install` never approves it). Checks read the stored snapshot, never the live manifest.
- Official apps are opt-in (`installed`, `internal/authserver/operator_install.go`): a user
  with no row does not have a global app; an app installed by address stays on its owner's.
  Install by `id` (`Repo.Reinstall`) writes `consent_required` for no row or an `uninstalled`
  mark and nothing for an app already installed, so an operator approval stays. `approve-app`
  answers `authserver.app_not_installed` for an app not installed; the other routes need an
  approved row. `install-app` is `LapsedOK`, so a read-only account can install an official app
  by `id` and approve it; its handler answers 402 to one installing by address (a new client).
  Install by the address of an official app the user has not installed resolves to that app:
  preview reports no `existingId` (only an installed app is "already installed") and shows the
  stored copy, not the live manifest, since the consent given on it approves the app against
  that copy. Uninstalling an official app the user has no row for writes none, so an
  `uninstalled` mark always means the user removed the app (and keeps `app:install` away). The upgrade keeps every launcher: command step `20261226000000`
  (`migration:materialize-app-preinstalls`) turns each stored `app:preinstall` approval that
  still covered the manifest into approved operator rows for the active users without one and
  clears it (an unreadable app only loses its snapshot; a client-wide invalidation before the
  boot clears it too), then `20261226000001.sql` gives every user a `consent_required` row for
  each other global app. A user inactive at the upgrade gets a `consent_required` row, as
  deactivation already takes approvals away. `app:install` (and the boot step) writes one
  transaction that locks the users in id order and then the client, the order invalidation
  uses, and installs nothing if the app changed meanwhile. Install by the address of an official app the user does not have puts it back and
  approves it in one transaction. `app:make-global` gives an owner with no install row a
  `consent_required` one, so the app stays on their launcher. A change of an
  approved snapshot (refresh, uninstall, `app:disconnect|delete`, reclaim, deactivate,
  `revoke-connected-app` on its grant) runs ONE `invalidateApp`: codes, approvals (a client-wide
  run turns them all into `consent_required`, so the app stays installed), grants and
  tokens in one transaction, users locked in id order, then the client. Attaching an app URL
  to a client that had none revokes nothing.
- `app:install <id> [--notifications] [--ai]` (`InstallForUsers`): under the exclusive client
  lock, ONE approved row (`approved_by_operator`, a fresh `approval_id`, every required name
  granted, `notifications` and `ai` each only with its flag and only when requested) for each
  active user not marked for deletion who has no install row (`ListUsersWithoutInstall`); the
  insert skips a row written meanwhile. Nothing standing is stored: later users install the
  app themselves, and a re-run reaches only users still without a row. The legacy
  `oauth_apps.preinstall_*` columns are read only by the upgrade step above; they stay until
  that step is removed.
- User deletion: the mark drops the user's app notifications (`DeleteForUser`), approvals,
  codes and grants (`RevokeAllForUser`); the wipe deletes the apps the user owns (installed by
  address) through `invalidateApp` (`DeleteAppsOwnedBy`, skipping one made global or deleted
  meanwhile), which drops every user's notifications from them, before its notification step
  (`DeleteForUserWipe`, every kind); the rest of the user's install rows go with the user-row
  cascade. Audit log rows (`audit_events`) of other users are kept.
- Silent sign-in: `issue-app-code` (its caller sends no `Idempotency-Key`: the server exempts
  nothing, and a replay must return a code) mints a code of scope `app` bound to the approved
  origin and `approval_id`; the grant keeps that `approval_id` (`oauth_grants.approval_id`:
  set means an app grant, NULL a redirect-flow one). The exchange refuses a code whose
  approval is no longer current, the gate admits an app token only while its grant's
  `approval_id` is the install's current one (`GrantApp.Current`; else the frozen 401), and
  the refresh answers `invalid_grant` then. An `approve-app` that mints a new `approval_id`
  revokes the user's app grants of that client in its transaction (redirect-flow grants
  stay), so they leave Connected apps and the grant cap at once. The granted set is read from the install row on
  every request, so `set-app-permissions` acts at once with no new token. Every session app
  route takes only a live `session` token (`IsLiveSession`, checked before the
  disabled-server check); the five app-only routes take only an app grant's token.
- Optional permissions: `set-app-permissions` (`{id, permissions, permission, on}`:
  `permissions` the list the screen showed, refused as changed when it is not the
  manifest's; `permission` ONE optional name the manifest asks for, `on` its new state)
  under the user lock then the client share lock keeps the `approval_id` and the tokens, and changes only that name in
  `granted_permissions`, the others keeping their stored state. One name per call, not the
  whole optional set (part 1's `grant` body, replaced by part 2): a page holding a stale
  set could otherwise switch back on a permission withdrawn meanwhile in another tab or
  device (AI switched off elsewhere, restored by a notifications click). Withdrawing `notifications` deletes the app's deliveries then
  notifications for the user; granting it again turns every switch on with
  `notify_send_since` the next second. Allowed for a read-only account.
- Routes: every app-specific route is in the path module `/api/v1/apps/` (swagger tag `Apps`;
  no Go package of its own: handlers stay in `authserver/api` and `notification/api`). The
  module's session-only routes are the SPA's app management (`get-app-list`, `preview-app`,
  `install-app`, `update-app`, `uninstall-app`, `approve-app`, `set-app-order`,
  `set-app-notifications`, `set-app-permissions`, `issue-app-code`,
  `get-app-notification-list`); the only ones an app's own token may call are
  `set-app-launcher`, `send-app-notification`, `clear-app-notification`, `ask-ai` and
  `make-ai-decision`. A new app-only
  route goes there too. The audit log's list route is outside the module
  (`GET /api/v1/audit/get-audit-event-list`, see `audit-log.md`). The OAuth server's consent
  and connections
  (`get-authorization-request`, `approve-authorization`, `decline-authorization`,
  `get-connected-app-list`, `revoke-connected-app`) stay in `/api/v1/authserver/`.
- Scope `app` (OAuth only, never a PAT; `write` is no longer minted) is admitted by
  `middleware.AppAccessRoutes`, the one route table (entries carry `Permission`, `UsersOK`, `AppOnly`,
  `RedirectRead`, `LapsedOK` and the audit action): on a route whose `Permission` is in the
  grant's set, on a `UsersOK` route when the set has `users`, and as a `POST` on the `AppOnly`
  routes. `read` is every app-allowed read, the connection list included; `users` only
  `user/get-user-data` and `connection/get-connection-list` (guard `TestGuard_UsersRoutes`),
  whose handler empties `sharedAccounts` for a grant without `read`
  (`middleware.NoFinancialReadFromCtx`): a route joining `UsersOK` must leave account data out
  the same way; `write` the transaction and budget-comment writes; `import` the
  CSV import, import/retry a queued event and `reimport-link` (a CSV import still creates the
  accounts, categories, payees, tags and labels its rows name). No structure, settings,
  recurring, rule or suggestion write (`tokenOnly` keeps those routes' activity wording for
  personal tokens), no account-security, sharing, billing or authserver route. `AppOnly`
  (`set-app-launcher`, no permission; `send-app-notification` and `clear-app-notification`,
  whose handlers check `notifications` and answer the coded
  `authserver.app_notifications_not_approved`; `ask-ai` and `make-ai-decision`, whose handlers
  check `ai`, see App AI below) admits any app grant and nothing else: a session, a `full`
  PAT, an `mcp` or a redirect-flow `read` token gets the frozen 401.
  Every new `/api/v1` route must be classified there (guard
  `internal/test/apiparity/app_access_guard_test.go`). An app token with an `Origin` header
  other than its app's gets the frozen 401.
- Migrations `20261222000000` (the permission columns of `oauth_app_installs` and
  `oauth_apps`, stored manifests rewritten to `permissions`, every approval reset to
  `consent_required`, every operator approval cleared, app notifications deleted) and
  `20261223000000` (scope `app`, `oauth_grants.approval_id`) both revoke the grants, codes
  and tokens of embeddable clients, except `mcp` ones (the embedded flow never minted `mcp`;
  a client given an app URL keeps its redirect-flow MCP connections): apps were never on in
  a release.
- CORS: only while the OAuth server is enabled, `/api/v1/` answers every embeddable client's
  origin like an `ECONUMO_CORS_ALLOW_ORIGIN` entry; the set (`authserver.AppOriginCache`)
  reloads at most once a minute with a 5 s limit and fails closed; an install or uninstall
  invalidates it after its commit (CLI changes, another process, wait the minute).
- Shell: `/apps/:appId` (`?p=` the app's path); apps have no settings surface. Econumo's own
  settings for an app are one popup (`AppSettingsDialog`) over the app (`?settings=1`) and over
  Settings > Apps (`/settings/apps/:appId`), URL-driven so Back closes it. The popup
  does not show the consent: the consent shows only when the user opens the app, and an
  installed app waiting for consent shows a dot and "Action required" in the sidebar. Guide
  `docs/apps.md`; every session app route but `get-app-notification-list`, the two app
  notification routes, the two AI routes and the audit list route add `messageCode` to
  coded refusals (`httpx.WithMessageCode`); `set-app-launcher` does not.

## App AI

`apps/ask-ai` and `apps/make-ai-decision` (`internal/authserver/ai.go`, handlers in
`authserver/api/apps.go`, shapes and caps in `model/app_ai_dto.go`; guide `docs/apps.md` AI):

- Refusal order: the middleware's frozen 401 (wrong credential, stale approval, wrong
  Origin) and 402 (read-only: the routes are not `LapsedOK`); then `AdmitAppAI`, before the
  body is read: `checkAppAI` in a short transaction (user row lock, then the client share
  lock inside `lockAppGrant`; `ai` granted and the client global, else
  `app_ai_not_approved`), the charge (429), and whether the server can answer this kind of
  call (`app_ai_unavailable`: `ask-ai` needs the chat model, `make-ai-decision` the decision
  model); then the body (whole body read under its cap plus one byte, trailing bytes
  included; decoder; `Validate()`); for `ask-ai` with a schema, `app_ai_unavailable` when
  the server has no JSON-schema support (`AppAI.Schemas`, the DSN's `json` flag) whatever
  the schema's form (its name and size are already validated), and `ai.Schema.Check` only
  on a server that has it; then `recheckAppAI` right before the provider request (the same
  transaction again plus the user's `AIActive`: `app_ai_not_approved` or `app_ai_off`); then
  the provider (`app_ai_failed`, or `app_ai_unavailable` for ANY provider 400 to a
  schema-carrying request: the client cannot tell a refused schema from, say, a prompt over
  the context window, so the app reads it as unavailable for that request alone). A body
  read error (not an oversize) is a static validation error on `body`: the error text names
  the client's address and reaches neither the answer nor the access log. Every coded refusal is a
  fieldless 400 with `messageCode`; validation errors have the static `Msg` "Validation
  failed" and their detail in the field errors only, so the access log holds no content.
- No provider call inside a transaction or under a lock; the provider gets a context of its
  own with the route's deadline (60 s ask, 30 s decisions), and the handler extends the
  write deadline to that plus 15 s once the body is in.
- Limits: two in-memory limiters (`ratelimit`, scope `RateScopeAppAI`, pinned), 20 a minute
  and 300 a day, keyed by user and client so every grant of one app shares them, charged
  together under `aiMu` (a day refusal releases the minute slot). Fixed, no env var. Charged
  after the grant check, so a refused or malformed request with a granted token counts.
- A client of its own: `ai.New` with the same config plus `NoRedirect`, so an app's schema
  never trips the shared client's sticky schema switch, and a request never follows a
  redirect to another host. Calls go through `AskStrict` (see `ai.md`). `AppAI` is set
  without any AI too, so an approved app gets `app_ai_unavailable`, charged, not a 401.
- Nothing of a request or reply is stored or logged; a failure is one WARN "app AI call
  failed" with the user id, the client id and `ai.LogAttrs(err)`. `Idempotency-Key` is
  ignored. Audit: subject `ai`, verbs `asked` / `decided`, kind write.
- SPA: `init.ai {ask, decisions}` (`AppFrameHost.initAi`): `ai` granted, `AI_ENABLED` /
  `AI_DECISIONS_ENABLED`, user data loaded and `userAiActive`. Computed when the frame
  starts, so for an app granted `ai` on a server with AI the host shows its loader instead
  of mounting the frame until the user query has data (after a cache-busting release the
  user may load after the frame would start); a failed or paused (offline) user load, or one still retrying after 5 s (`USER_WAIT_MS`), starts it with AI off, and
  the wait is latched so a later refetch never unmounts a started frame: a grant change restarts the frame (`liveBinding` compares the granted set), a
  change of the user's AI option or of the server does not. Switching `ai` on fires
  `appAppAiAllowed`.

## Configuration switches

- `ECONUMO_APPS` (default OFF) is the embedded apps master switch, stored inverted as
  `AppsDisabled` (a zero `config.Config` keeps apps on). Off makes EVERY embeddable client,
  global ones included, inert like a by-address app in the next bullet, install/preview by address
  answer `authserver.app_install_disabled`, app notifications are held (deliveries kept until
  their lifetime, not listed, no dots), and the SPA's `APPS` is false: nothing about apps
  shows, no apps request, `/apps/*` and `/settings/apps*` go home (`AppsOnly`), except that
  Connected apps still lists an embedded app the user opened before, with Uninstall
  (`uninstall-app` keeps working). The audit
  log is not part of the switch: it records MCP clients and personal tokens too, so its page
  (`/settings/profile/activity`) has no gate. MCP clients without an app URL,
  `uninstall-app`, `revoke-connected-app` and the CLI are unaffected.
- `ECONUMO_APPS_USER_INSTALL` (default OFF, matters only while `ECONUMO_APPS` is on) lets
  users install apps by address (at most 50 each, `authserver.too_many_apps`); stored inverted as
  `AppsUserInstallDisabled`, so a zero `config.Config` (tests, apiparity) has it on. Off
  leaves only global apps: an app installed by address is kept but unlisted, not approvable,
  launchable, updatable or refreshed, its origin gets no CORS answer, its tokens the frozen
  401, and `/oauth/token` refuses its codes and refreshes; `uninstall-app` still removes it.
  Nothing is deleted, so turning it back on restores everything.
- `ECONUMO_APPS_ALLOW_HTTP` (default off) lets an app installed by address use `http://` and
  a private or loopback address (manifest and logo fetched without the SSRF private-address
  guard; same-origin redirects, limits and no proxy unchanged; the OAuth server's https rule
  untouched). Off makes such an app inert like the switch above; the check reads the origin
  literal only (`model.AppOriginNeedsHTTPAllowance`), never DNS. Served as `APPS_ALLOW_HTTP`.

## App notifications

**App notifications** (owned by `notification`; spec section "App notification rules",
migration `20261218000000`; guide `docs/apps.md` Notifications):

- Routes: `apps/send-app-notification` and `apps/clear-app-notification` take only an app
  grant's token (`AppOnly` in the route table), are readonly-allowed (`LapsedOK`), ignore `Idempotency-Key`, and
  answer the same empty success whatever happened. Their own limiter (20 sends / 120 clears
  per user and app per sliding minute) is charged in the handler BEFORE the body is
  decoded. `apps/get-app-notification-list`, `apps/set-app-notifications` and dismissal
  of an app row need a live session; `get-notification-list` never returns app rows.
- Consent: only an approval whose `granted_permissions` has `notifications` grants them
  (switched off at approval, or with `set-app-permissions`: the coded refusal);
  checks read the install, per user and app, not per grant. Switches `notify_send`,
  `notify_dot`, `notify_status` (all on at each approval and each grant of notifications,
  unless `notify` says otherwise); Send off skips pending deliveries (`error_kind` `off`);
  `notify_send_since` (a whole second set in Go) means no backlog: a row activated before it
  never goes out externally. Every switch off withdraws the permission and deletes every row
  of the app for the user, dismissed ones included.
- Launcher text: `set-app-launcher` needs no permission and always stores, but the app view
  lists `launcherText` only while the approval grants `notifications` and `notify_status` is
  on (`appView`); the SPA's `useLauncherText` applies the same gate to a live frame's
  `launcher` message. The app is never told the text is hidden (no app-visible settings).
- The SPA consent shows `notifications` as one optional row; the settings popup shows a
  Notifications section (saved at once): Allow notifications (the permission) and, while on,
  Alerts (`send`), Badge (`dot`) and Status text (`status`). Each change is one call:
  `set-app-permissions` (switching notifications on) and `approve-app`/`install-app` take an
  optional `notify` `{send, dot, status}`, stored in the grant's transaction
  (`applyNotifyChoice`), so a Send meant to stay off is never on. `status` is optional
  everywhere (absent keeps the stored one, on for a new grant) so a client that knows only
  Send and Dot never turns it off; all off (status absent counts as off) is refused
  (`notify` invalid choice). `set-app-notifications` with every switch off (status absent counts
  as off when Send and Dot are) withdraws the
  permission (`dropAppNotifications`, then the grant without it). The SPA sends every
  switch-on as `set-app-permissions` with `notify`: a grant the install already holds
  applies the choice (`restoreNotifyChoice`), so a stale list never refuses it. Migration
  `20261224000000` withdrew it from installs saved with Send and Dot off before;
  `20261225000000` added `notify_status`.
- Cleanup of the app's rows (deliveries first) runs before every statement that removes or
  changes an approval, in the same transaction. Cap: 20 active rows per user and app,
  oldest evicted; expired rows deleted by the leased worker.
- Lock order: user, client (share; exclusive for invalidation), deliveries, notifications.
  Dispatch: lease, delivery, notification, never a user or client lock after. The expiry
  sweep: the lease fence, then its users (id order), like the reminder pass.
- Characters: id, text and path refuse Cc/Cf, U+2028/9, U+FFFD and the fillers
  `model.IsBlankFiller`; only the text allows U+200D; `expiresAt` must re-format exactly.
- SPA (`web/src/features/apps/answers.ts`): the Inbox Apps section, its badge share and the
  dots render only from a real server answer since mount and since the last connectivity
  change, never from cache writes.

## SPA

- **Embedded apps** (`web/src/features/apps`, spec `2026-11-29-embedded-apps-design.md`): only
  with the config `APPS` (OAuth server on AND `ECONUMO_APPS`; off, the routes go home through
  `AppsOnly`; the activity page is not an apps page: its code is in
  `web/src/features/audit`) and in a tab at the issuer's origin (`appsAvailable()`; elsewhere nothing about
  apps shows). The
  `['apps']` query is persisted with logos trimmed (`trimPersistedApps`); a frame mounts only
  from a list fetched after mount (`useAppView`). `frameController.ts` binds each handshake to
  a generation (a repeated `ready` or a later frame `load` starts one, with 10 s for its `ready`;
  the first `ready` is due 20 s after the controller is created however often the frame loads;
  `failed` stops it for good; one authorize in flight;
  session, user, app and origin re-checked around `issue-app-code`, sent without an
  `Idempotency-Key`). `protocol.ts` holds the validator, path rules and `navigate` allowlist;
  refusals map by `appRefusalOf`, never by message. Every session end runs `endAppsSession` (and `endAuditSession` for the audit page);
  a session change in another tab is final for an open app view (notice with Reload, or the
  app lock's reload).

## Code reset

An app that keeps its code in the browser (a service worker and Cache Storage on its origin)
declares `offline: true`, and Econumo can clear that code through the app's reset page
without running any of it (spec `2026-12-15-embedded-apps-offline-design.md`, plan
`2026-12-15-app-reset.md`; guide `docs/apps.md` "Keeping the app's code in the browser").

- Server (`internal/authserver/manifest_fetch.go`, `model/app.go`): a manifest saying
  `offline: true` makes the fetcher also GET `<origin>/.well-known/econumo-reset.html`
  (`model.AppResetPath`) next to the logo, with the policy's own client but no redirect
  followed. A definite miss (any status but 200, 408, 429 and 5xx, every 3xx included; a media
  type other than `text/html`; over 64 KB; no `Econumo app reset` title) stores the manifest
  with `offline` false. No answer, 408, 429 or 5xx sets `FetchedApp.OfflineUnknown`, which
  `storedApp` resolves in one place: the value held for the same origin, else false. `offline`
  is not a permission: a change of it alone keeps approvals and tokens. Served as
  `AppView.offline`. Frame paths (`page`, a notification's path) go through
  `ValidAppFramePath`, which also refuses `/.well-known` and anything under it once or twice
  percent-decoded; `logo` does not.
- `codeReset.ts`: a reset is owed while two `localStorage` keys per origin differ,
  `econumo-app-reset:<origin>` (the id last requested, a UUID) and
  `econumo-app-reset-done:<origin>` (the id last completed). `oweReset` writes a new request;
  a run writes only the id its frame cleared, so a request made meanwhile is never lost.
  `runOwedReset` joins a run in progress in this tab, takes the Web Lock
  `econumo-app-reset:<origin>` (given up after 15 s, `RESET_LOCK_TIMEOUT_MS`), re-reads the
  ids before every frame and before `done`, and inserts a hidden frame of the reset page with
  the app sandbox; the answer counts only from that frame's window, origin and id, within
  10 s (`RESET_TIMEOUT_MS`); one `ok: false` gets one retry after 500 ms. A failed frame
  whose id is no longer the owed one (a reset asked for during the run) is followed by a frame
  for the newer id; `failed` comes only while the failed id is still owed. The connection is
  TanStack's `onlineManager`, as for the host (on desktop it stays online whatever the WebView
  reports, `lib/appQueryClient.ts`). A run started offline answers `failed` before it asks for
  the lock, and going offline ends a running frame or lock wait at once as `failed`, so no
  stale run is left for a Try again to join or to answer `done` after the host showed the
  notice; the host's listener and this one may fire in either order. A lock granted after
  that is released without a frame. It refuses a non-canonical or shell origin. The keys
  name an origin, never a user: they survive sign-out and Clear the cache and reload. Without
  writable storage the ids live in memory for the page.
- A third key, `econumo-app-reset-failures:<origin>` (`<id> <count>`), counts the failed runs
  of one requested id: `clearOwed` adds one when the frame gets no `ok: true` with the
  connection up. A lock wait given up and a failure without a connection (or ended by going
  offline) do not count; a malformed value or another id's reads as 0; it falls back to
  memory like the other keys, and nothing is cleaned on success (a new id starts from 0).
  `resetBeforeOpen(origin)` is owed and fewer than `RESET_OPEN_ATTEMPTS` (3) failures of the
  owed id: after three, a new frame no longer waits for a reset page that cannot answer in the
  browser (a CSP or `frame-ancestors` that blocks it), which would otherwise cost 10 to 25 s
  and the notice on every open. The reset stays owed (`isResetOwed`), and Reset app, uninstall,
  the automatic repair and Try again still run it.
- A reset leaves working frames alone, in every tab: only Reset app replaces the frame in its
  own tab. The worker of a frame that survives answers from the network without its cache.
  Refilling that cache is the app's side, not Econumo's: the apps in `econumo-apps` ask
  their worker on every open to download its own build again when it is missing.
- The host (`AppFrameHost.tsx`, attempts in `useFrameAttempts.ts`): every reset goes through
  `startReset(reason)`, which disposes the controller, takes the frame away (`flushSync`, so
  the iframe is gone before the reset page runs), raises the attempt number, owes a reset (a
  new id for `auto` and `settings`, for `retry` only when nothing is owed, so Try again keeps
  the failure count; none for `owed`) and runs it; a result counts only for the current attempt
  of a mounted host. Session changes, the app lock's reload, a page refusal and a connection
  drop during a reset end the attempt too; the drop only while the app still has
  `offline: true` (otherwise the run's failure opens the frame). A break is no `ready` in
  time or `failed`; only online breaks of an app with `offline: true` count.

  | Event | App with `offline: true`, online | App without it, or offline |
  |---|---|---|
  | A new frame (mount, Try again, reconnect) while `resetBeforeOpen` (owed, fewer than three failed runs of its id), except Open anyway | `startReset('owed')`, then the frame | the frame |
  | First counted break in this host | `startReset('auto')`, reopen at the same path; `appAppReset` `auto` | today's notice; `failed` from an app with `offline: true` while offline owes a reset |
  | Broken again | the `timeout` or `failed` notice; Try again is `startReset('retry')`, and every attempt from here opens `app.page` (also reported through `onAppRoute`) | today's Try again |
  | `resetRef` called (Reset app over the app) | `startReset('settings')`, reopen at the address's path; routes the old frame reported under the popup are dropped; the break count drops to at most 1, so the next break is broken again (the notice), not another automatic reset | not offered |
  | Reset failed, or the connection dropped during it | `reset_failed`: "Could not reset the app" with Try again (`startReset('retry')`, same owed id) and Open anyway, both disabled offline | |
  | Open anyway | the frame for one attempt, the reset still owed; its break shows the notice, no automatic reset | |
  | A refusal the page handles | `gone` and the page's state | same |
  | Another refusal, an invalid address, no live binding | `refused` (the `failed` text); Try again asks for no new reset | same |
  | `offline` turns false during a reset | a failure opens the frame instead of the notice | |

  `holdFrame` (AppPage, while its popup is open, also at mount under `?settings=1`) makes no
  new frame and runs no timers; a frame that exists stays. The frame comes on release.
- Reset app (`AppSettingsDialog`, `useResetApp` in `queries.ts`): shown for an installed,
  approved app for this server with `appCodeResettable` (`offline: true` and not a shell
  origin), disabled offline, before a fresh list, while it runs and while a permission save
  runs. Over the app it calls the host's `resetRef`; with no host mounted, and in Settings >
  Apps, it runs `resetAppCode` itself. A run that throws or rejects counts as `failed`. `done`
  toasts and fires `appAppReset` `settings` once per click, also after the popup closed; a
  failure shows the text as an alert in the popup, as an error toast when the popup of Settings
  > Apps closed meanwhile, and over the app as the host's notice. Nothing is reported after a
  session change.
- Uninstall reads the app's origin from the cached list before the request and, on success,
  runs `resetAppCode` without awaiting it. Clear the cache and reload (`useFullReload`) owes,
  online only, a reset for every listed `appCodeResettable` app, installed or not, before it
  reloads; each runs on that app's next open. An app at Econumo's own origin is never offered
  or owed a reset.
- Owed and retry resets fire no event; an `auto` reset finished by a new host (the popup
  closed with a switched permission) is not tracked.

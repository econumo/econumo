# Embedded apps

An OAuth client with an app URL, shown inside Econumo in a frame: server rules, the three
`ECONUMO_APPS*` switches, app notifications and the SPA side. Fuller sources: spec
`2026-11-29-embedded-apps-design.md` (app notifications: its section "App notification rules"),
spec `2026-12-13-app-permissions-and-ai-design.md` (the permission list and app AI), plan
`2026-12-14-app-ai.md`, spec `2026-12-15-embedded-apps-offline-design.md` (code reset, saved
data, opening offline), spec `2026-12-21-app-data-deletion-design.md` (data deletion
requests), spec `2026-12-22-app-mcp-servers-design.md` (an app's own MCP server), spec
`2027-01-01-apps-and-accounts-order-design.md` (apps among the accounts), guide
`docs/apps.md`. The OAuth server underneath is in `mcp-oauth-server.md`, the record of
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
  `uninstalled` mark always means the user removed the app (and keeps `app:install` away). The upgrade keeps every launcher: command step `20261227000000`
  (`migration:materialize-app-preinstalls`) turns each stored `app:preinstall` approval that
  still covered the manifest into approved operator rows for the active users without one and
  clears it (an unreadable app only loses its snapshot; a client-wide invalidation before the
  boot clears it too), then `20261227000001.sql` gives every user a `consent_required` row for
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
- `app:install <id> [--notifications] [--ai]` (`InstallForUsers`): under the exclusive client lock,
  ONE approved row (`approved_by_operator`, a fresh `approval_id`, every required name granted,
  `notifications` and `ai` each only with its flag and only when requested) for each active user not
  marked for deletion who has no install row (`ListUsersWithoutInstall`); the insert skips a row
  written meanwhile. The same transaction places the app for each of these users, so it holds their
  rows and the client longer than the inserts alone would. Each placing has its own savepoint: a user
  with a malformed stored id or key gets the app without a place and a warning in the log, any other
  error stops the run for everybody. Nothing standing is stored: later users
  install the app themselves, and a re-run reaches only users still without a row. The legacy
  `oauth_apps.preinstall_*` columns are read only by the upgrade step above; they stay until that
  step is removed.
- Order among the accounts (`internal/account/placement.go`, called through
  `authserver.AppPlacer`; storage and keys in `database.md`): every path that makes an app
  installed places it in its own transaction, under the user row lock, so two installs cannot
  both make the folder. An app that stands in a folder, a hidden one too, keeps its place.
  Otherwise it goes: to the end of the `is_apps` folder when that is visible; right after the
  user's last installed app in a visible folder; to the end of a visible folder named like the
  default, which takes the mark; to a new marked folder at the end ("Apps" in the user's STORED
  language, numbered when the name is taken), with "General" made before it for a user with no
  folder. An installed app without a place (`folderId: null`, `sortKey: ""`) is listed last.
  `get-app-list` also carries the kept place of an uninstalled official app: look at `isInstalled`.
- `move-app` (`{id, afterId, folderId}`, `afterId` an account or an app, null = front) and
  `set-app-order` lock the user row (live session), then share-lock the clients they write; the
  user lock alone does not stop an operator's delete. `set-app-order` serves tabs of an older
  build: it hands the places of the named apps that stand in visible folders out again in the
  given order, and ignores every other id. With apps off `move-app` answers `app_not_found` and
  `set-app-order` succeeds; neither writes.
- `migration:place-apps` (step `20270102000001`, `PlaceInstalledApps`) places the apps installed
  before the table existed: each user's in the saved `apps_order` (read by nothing else), then by
  creation, whatever the switches say, one transaction per user.
  `migration:materialize-app-preinstalls` runs before the table exists and so installs without
  placing. A user with a malformed stored id or key is skipped with a warning (their apps are listed
  last); any other error stops the boot and the step runs again.
- User deletion: the mark drops the user's app notifications (`DeleteForUser`), approvals,
  codes and grants (`RevokeAllForUser`); the wipe deletes the apps the user owns (installed by
  address) through `invalidateApp` (`DeleteAppsOwnedBy`, skipping one made global or deleted
  meanwhile), which drops every user's notifications from them, before its notification step
  (`DeleteForUserWipe`, every kind); the rest of the user's install rows go with the user-row
  cascade. Audit log rows (`audit_events`) of other users are kept. The wipe's first step,
  before any of that, is `QueueDataDeletionsForWipe`: a `user_deleted` data deletion request
  for each install row the app signed in at its current origin (not `uninstalled`, the stored
  manifest has `dataDeletion`), owned apps included; it only reads and inserts, no client
  lock, and the dispatcher's next tick sends it (no wake from inside the transaction).
- An app's own MCP server (manifest `mcp`): `AppView.mcpUrl` is its address, `""` when the manifest
  names none, the origin is plain http off loopback, or the app is not available here.
  `AppSettingsDialog` shows it for an approved app, official or installed by address
  (`AppMcpSection`, titled "MCP connector"): information with a copy button (`appMcpUrlCopy`), no
  switch, and working offline. A list saved by an earlier build lacks the field and shows no
  section. `ConsentPage` has an app variant (`appId` set) with the granted permissions and the
  `appReady: false` state, both with "From {host}" (`appHost`) for an app installed by address,
  which chose its own name; an approval refused with a 400 fetches the request again, so the page
  shows the app as it is now. `resourceName` in the connected apps list names the app an assistant
  is connected to (both it and an app's own `clientName` are the stored manifest's name in the
  request's language, not the one the client was registered with; an unreadable manifest falls back
  to the stored default name); such a row is never merged into the app's card. Sign-in, tokens and how a
  connection ends: `mcp-oauth-server.md`.
- Data deletion requests (`internal/authserver/datadeletion*.go`, spec
  `2026-12-21-app-data-deletion-design.md`): an app whose stored manifest has `dataDeletion` is
  asked to delete a user's data on its server. Rows in `oauth_app_data_deletions` (migration
  `20261229000000`; `client_id` and `user_id` without foreign keys, on `wipeguard`'s handled
  list, since they outlive the user app's client and the wiped user; `issuer`, `origin`, `url`
  and `reason` `uninstalled`/`user_deleted` fixed at the event). Only a **connected** install
  gets one: `oauth_app_installs.connected_origin`, set to the code's origin by every app-grant
  code exchange in its transaction and never cleared (revoke, approval loss,
  `consent_required` keep it); the migration backfilled it for rows whose user has an app grant
  (`approval_id` set, revoked or not) of that client: `approved_origin` for approved rows (for an
  official app only by a grant of the row's current `approval_id`: a move revokes the old
  origin's grants and resets the approval), a user
  app's `app_origin` for its `consent_required` ones (they keep no origin; a user app never
  moves). An official app's `consent_required` rows stay NULL: its move is what resets them,
  so its current origin may never have met the user. `dataDeletionDue`: the
  OAuth server on (no issuer otherwise; so desktop mode queues nothing), the manifest has
  `dataDeletion`, the row exists and is not `uninstalled`, and `connected_origin` equals the
  app's current origin (an official app moved to a new address asks nothing, the old address
  is forgotten). Queued in the event's transaction: `UninstallApp`'s `after` hook, on the
  install row read under the locks in `before` (a repeated uninstall adds nothing; the
  dispatcher is woken after the commit, only when a row was queued), and the wipe's first
  step (above). Nothing for revoke, `app:disconnect`, reclaim, deactivate, a deletion mark, a
  permission change or `app:delete`.
  While a user has a row for an origin, `issue-app-code` for any app at that origin answers
  the coded `authserver.app_data_deletion_pending` (by origin: a reinstall by address is a new
  client at the same origin), and the exchange of an app code at that origin, or of any code
  (redirect flow included) of a client whose app is at that origin, answers
  `invalid_grant` (rolled back, so the code is kept), so the app never has to tell old data
  from new. Installing and approving stay allowed.
  The dispatcher (`DataDeletionDispatcher`, started by `serve` once the public listener is
  bound, so a boot pass never meets a refused confirmation, and awaited with the workers) runs
  at once, every 30 s and on a wake. Each run purges rows older than 30 days, rows exhausted
  (15 attempts) whose lease expired and, while the OAuth server is on, rows of another issuer
  (warn log with the count); then, only while the OAuth server and `ECONUMO_APPS` are on,
  passes of up to 10 attempts on up to 4 workers, each claiming right before its own send, no
  transaction around a send; a pass that used all 10 is followed by another at once. A claim
  takes the due row with the fewest attempts, then the earliest `next_attempt_at`, then `id`,
  so one app that keeps failing cannot hold back anyone's first attempt. A claim writes a new `token_hash` (the lease: every later write is conditioned on it, so a
  stale worker cannot touch the attempt that replaced it), `confirmed = 0`, `attempts + 1`
  and `claimed_until` now + 2 min; times are whole seconds (PostgreSQL rounds, SQLite
  truncates). The POST (30 s, no redirects, answer read up to 64 KB and discarded) goes
  through the open client only while the client exists, is global and still at the row's
  origin (decided at send time), else through the `safefetch` guard, never proxied, with
  `http://` refused unless `ECONUMO_APPS_ALLOW_HTTP` (which also lifts the private-address
  guard, as for the manifest fetch). 2xx with `confirmed = 1` deletes the row; anything else
  clears the hash and reschedules at 1 min, 5 min, 30 min, 2 h, 6 h, then every 12 h; the 15th
  failure deletes it (warn log). Logs carry `deletion_id`, `client_id`, `attempt`, `status`
  and an error class (`timeout`, `blocked_address`, `network`, `status`), never the token, URL
  or user id.
  Confirmation: `POST /oauth/app-data-deletion` (`internal/authserver/oauthhttp`, public, form
  body only, 64 KB) answers 200 `{id, user_id, origin, reason, requested_at}` (RFC 3339 UTC,
  like the other `/oauth` JSON) for a row whose `token_hash` matches, whose lease is ahead
  and whose `client_id` is the one sent, and sets `confirmed`; every refusal is the bare
  400 `{"error":"invalid_request"}`. It works whatever the app's state (client deleted or
  moved, apps off, an excluded issuer); 404 while the OAuth server is off, checked before the
  throttle: its own limiter keyed by the caller address (scope `oauth_app_data_deletion`, 60
  refused calls a minute; `Reserve` before the form is read, `Release` for anything but a
  400, so an app confirming a drained backlog from one address is never throttled), 429
  `{"error":"temporarily_unavailable"}` with `Retry-After`.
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
- The approval named to the SPA (its saved data is bound to it): `AppView.approval` is the
  install's `approval_id` while `isApproved`, else `""` (`app:install` writes a real approved row,
  so an operator's approval has its id from the start); `issue-app-code` answers `{code, approval}` from the same
  transaction; `uninstall-app` and `revoke-connected-app` answer `AppRemovalResult`
  `{appId, approval}`, read inside the server's transaction: `approval` is `""` when nothing was
  approved (an official app the user never installed included), both are `""` for a revoked
  client that is not an embedded app.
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
  `install-app`, `update-app`, `uninstall-app`, `approve-app`, `set-app-order`, `move-app`,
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
- Shell: `/apps/:appId` (`?p=` the app's path); apps have no settings surface. On a phone
  the header's app name is a menu (`AppSwitcher`): Econumo (the home list) and the launcher's
  apps in sidebar order, without those in hidden folders but the open one; the current app leads to its start page. The shell draws no Back: an app shows its own on inner pages, and the
  browser's Back steps through them. Econumo's own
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
  the wait is latched so a later refetch never unmounts a started frame: a grant change restarts the frame (`appFrameKey` compares the granted set), a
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
  (`uninstall-app` keeps working, and queues a data deletion request that waits unsent until
  apps are on again or it is 30 days old). The audit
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
  `['apps']` query is persisted with logos trimmed and its session stamp (`trimPersistedApps`);
  an online frame mounts only when the app is `'applicable'` in an answer to a request started
  after the view's mount (`useAppView`, `freshSince` plus `liveApp`; see Saved data and opening
  offline). `frameController.ts` binds each handshake to
  a generation (a repeated `ready` or a later frame `load` starts one, with 10 s for its `ready`;
  the first `ready` is due 20 s after the controller is created however often the frame loads,
  10 s for a frame opened offline;
  `failed` stops it for good; one authorize in flight; the frame is shown (`onReveal`, once per
  controller) at the first `init`, or for a document whose `ready` carried `paints: true` at its
  `painted` and at most `FRAME_PAINT_WAIT_MS` (3 s) after that `init`, the wait never restarted;
  meanwhile the host keeps the frame `opacity-0` and `inert` under the delayed loader, not
  `invisible` (Firefox runs about one animation frame a second in an invisible cross-origin
  frame); `HostState` `ready` and the open events stay at the `init`; every message checked against the
  frame's transport binding, `route`, `navigate` and `launcher` against the live grant too;
  `issue-app-code` sent without an
  `Idempotency-Key`). `protocol.ts` holds the validator, path rules and `navigate` allowlist;
  refusals map by `appRefusalOf`, never by message; `data_deletion_pending` ends the frame and
  `AppFrameHost` shows the server's text with Try again instead of the general failure. The
  uninstall confirmation (Settings > Apps and Connected apps, `uninstallQuestion`) adds
  `apps.app.uninstallDeletesData` when `AppView.deletesData` (the stored manifest has
  `dataDeletion`). Every session end runs `endAppsSession` (and `endAuditSession` for the audit page);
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
  drop during a reset (the browser going offline, or a list attempt ending without a
  response) end the attempt too; the drop only while the app still has
  `offline: true` (otherwise the run's failure opens the frame). A break is no `ready` in
  time or `failed`; only online breaks of an app with `offline: true` count.

  | Event | App with `offline: true`, online | App without it, or offline (the browser, or the list read offline) |
  |---|---|---|
  | A new frame (mount, Try again, reconnect) while `resetBeforeOpen` (owed, fewer than three failed runs of its id), except Open anyway | `startReset('owed')`, then the frame | the frame; the reset stays owed (an open from saved data runs none) |
  | First counted break in this host | the row the frame observed is marked suspect; `appAppReset` `auto` as the reset starts; `startReset('auto')`, reopen at the same path with `saved: null`, a frame that never saves | today's notice; `failed` from an app with `offline: true` while offline marks the row suspect and owes a reset, then shows the offline notice for a frame opened from saved data, the `failed` notice for one mounted online |
  | Broken again | the `timeout` or `failed` notice; Try again is `startReset('retry')`, and every attempt from here opens `app.page` (also reported through `onAppRoute`) | today's Try again |
  | `resetRef` called (Reset app over the app) | `startReset('settings')`, which also deletes the app's saved rows (`resetAppAndRows`), reopen at the address's path; routes the old frame reported under the popup are dropped; the break count drops to at most 1, so the next break is broken again (the notice), not another automatic reset | not offered |
  | Reset failed, or the connection dropped during it | `reset_failed`: "Could not reset the app" with Try again (`startReset('retry')`, same owed id) and Open anyway, both disabled offline | |
  | Open anyway | the frame for one attempt, the reset still owed; its break shows the notice, no automatic reset | |
  | A refusal the page handles | `gone` and the page's state | same |
  | Another refusal, an invalid address, no live binding | `refused` (the `failed` text); Try again asks for no new reset | same |
  | `offline` turns false during a reset | a failure opens the frame instead of the notice | |

  `holdFrame` (AppPage, while its popup is open, also at mount under `?settings=1`) makes no
  new frame and runs no timers; a frame that exists stays. The frame comes on release.
- Reset app (`AppSettingsDialog`, `useResetApp` in `queries.ts`): shown for an installed,
  approved app for this server with `appCodeResettable` (`offline: true` and not a shell
  origin), disabled offline and while the list reads offline for the app (`view.listOffline`,
  also with the browser online: it would delete the only readable copy), before a fresh list,
  while it runs and while a permission save runs. A saved record is deleted with it, which the
  hint does not say. Over the app it calls the host's `resetRef`; with
  no host mounted, and in Settings > Apps, it runs `resetAppAndRows` itself: one owed code
  reset and `deleteAppRows(appId)` together, reported `done` only when both went
  (`resetAppReported`). A deletion not committed within 1.5 s moves the app's repair key
  instead (the rows become unusable, saving ends in every tab), before the reopen. The stop key
  stays, so frames in other tabs keep working and may save again. A run that throws or rejects
  counts as `failed`. `appAppReset` `settings` fires once per click as the reset starts; `done`
  toasts, also after the popup closed; a
  failure shows the text as an alert in the popup, as an error toast when the popup of Settings
  > Apps closed meanwhile, and over the app as the host's notice. Nothing is reported after a
  session change.
- Uninstall reads the app's origin from the cached list before the request and, on success,
  runs `resetAppCode` without awaiting it (its saved data goes through the removal answer,
  below). Clear the cache and reload (`useFullReload`) is refused, with the offline toast,
  while the browser is offline or, with apps available and a session, while the app list is
  not resolved (`listResolved`, client-wide: a browser drop, an attempt without a response or
  4 s without one, until a later successful answer); outside recovery, with the browser online,
  it first asks for the list (`probeAppList`, the phone layout may have nothing watching it)
  and waits up to 4 s, then decides. Otherwise it owes a reset for every listed `appCodeResettable` app,
  installed or not, which runs on that app's next open, and deletes every saved row
  (`deleteAllSavedRows`), moving every repair key when that does not commit within 1.5 s
  (`common.app.error` toast). An app at Econumo's own origin is never offered or owed a reset.
- Owed and retry resets fire no event.

## Saved data and opening offline

An app with `offline: true` may keep one opaque string in Econumo's browser storage, delivered in
`init.saved`, so it opens offline with what it last showed (spec
`2026-12-15-embedded-apps-offline-design.md`, its amendment and "Calls made here"; plan
`2026-12-16-app-saved-data.md`; guide `docs/apps.md` "Saved data"). Everything is in
`web/src/features/apps`; the server only names the approval (Server, above). Econumo never reads
inside the string and never persists a token, code or verifier.

**The record** (`savedStore.ts`): IndexedDB database `econumo-apps` (version 1, store `saved`,
key `[userId, issuer, appId]`), never a store in `econumo`: raising that database's version
would leave a rolled-back build unable to open its transactions. A row holds `origin`,
`approval`, `permissions`, `granted`, `offline`, `session` (the session hash it was written
under), `stop` and `repair` (the app's key values then), `launcher` (name, icon, origin, page,
`isGlobal`, `notForServer`, the logo when at most 16,384 characters), `data`, `savedAt`,
`confirmedAt` (epoch ms) and `suspect`.

- Every transaction is bounded at 1.5 s (`run`); given up, it is aborted and reads as
  `'unavailable'`. Only an IndexedDB error, not a stall, turns the store off for the tab
  (`turnSavedStoreOff`); deletions still run while it is off, a failed write (a full disk)
  included, unless the database cannot be opened at all. A
  `putRecord` that gave up may still have committed.
- `readRecord` and `listRecords` delete malformed and expired rows (confirmation over 7 days,
  save over 30 days) and return the rest, oversize ones included: every reader filters with
  `recordCurrent`, `withinAge` and the size, plus `matchesEntry` online or `offlineOpenable`
  offline (`savedEligibility.ts`).
- `putRecord` first sweeps the unusable rows in the same transaction (another user or
  session, a key value not current, expired, over 1 MB), then writes only while the session
  is current with no deletion pending, the row's user is the session's, `recordCurrent` holds
  on keys read inside the transaction and the frame's `stillMay()` holds; the least recently
  saved other rows go until all rows fit in 10 MB.
- Bytes are erased at start (`eraseAtStart` in `main.tsx`, before the router, at most 1.5 s),
  on every new session hash (`installAppsSessionListener`), and by each write's sweep.
  Signed out, every row goes; a token whose hash is unknown erases nothing.

**Two keys per app** (`appKeys.ts`), both in `localStorage`, replaced whole, never allowlisted
in `signOutStorage.ts`:

- `econumo-app-stop:<appId>`, the authority: JSON `{id, approval, origin, permissions,
  granted, offline, allowed, revoked}`, `id` random per write, the sets sorted. The fields are
  not secrets (the list's own data). `grantOf` (every field) and `accessOf` (approval and
  origin, or `revoked`) are the comparisons; `classify(key, next)` names a loss (a permission or
  grant gone, another approval or origin, `offline` or `allowed` turned off, revoked) against
  the key itself, also after a restart with no list. A stored key always has `revoked: false`:
  every writer refuses revoked fields, and an absent key already matches nothing.
- `econumo-app-repair:<appId>`, the repair generation: a random string.
- A record is usable (`recordCurrent`) only while its `session`, `stop` and `repair` equal the
  current hash and key values and it is not suspect. A missing or unreadable key matches
  nothing.

| Key | Written by | Removed or moved by |
|---|---|---|
| Stop | `ensureAppKeys` at an online pin, when missing, from the applicable entry; `writeAuthority` from `establish` (an applicable answer or a mutation answer with a new grant); `materializeStop` (`""` to the approval a first code named, only while the key still holds `""`); `withdrawStop` (the same fields under a new id) | `removeStop` on any loss (`lossOn`), an `'absent'` answer, a refusal, a removal answer, a code naming another approval, `save(null)`; `removeStopsWhere` for `disabled`; `removeAllStopKeys` at sign-out (`retireSession`) and before an account deletion request; a write that fails removes the key |
| Repair | `ensureAppKeys` when missing | `moveRepair` by `markSuspect`, by a Reset app whose row deletion did not commit; `moveAllRepairKeys` by Clear the cache and reload in the same case; the sign-out clear of local data |

- Removing is synchronous and lock-free, so a record is unusable at once in every tab, also if
  this tab closes right after. Writing is a read, check and write under the Web Lock
  `econumo-app-authority:<appId>` (`runUnderLock`, decided within 1.5 s): `underAuthorityLock`
  refuses unless the token is the one the work started under, no deletion is pending for it,
  the app's epoch is unchanged and the writer was not invalidated meanwhile, and each write
  states the value it replaces. A lock not decided in time, no `navigator.locks`, or a
  `setItem` that throws (storage full) turns the store off for the tab; removals still run.
- Other tabs hear the keys through the `storage` event; `onAppKeysChanged` delivers both
  this tab's writes and those.
- `authorityTick()` is one monotonic counter for epochs, list starts, drops and mounts. Each
  app has an epoch (`bumpAuthorityEpoch`), the issuer one more (`bumpIssuerEpoch`,
  `authorityEpoch` is the larger); `endSessionAuthority` (every `setToken`, through
  `onSignedIn`, and `retireSession`) clears the in-memory authority and exemptions and moves
  the issuer epoch, voiding any work of the old session still waiting.
- With the store off (no session hash, no locks, storage full, an IndexedDB error), saving is
  off and the authority rule runs against an in-memory trusted authority per tab
  (`trustedAuthority`, T) instead of the key; a surviving key that differs from a fresh answer
  is removed. Signing in and withdrawing still work.

**Session hash** (`sessionHash.ts`): SHA-256 of the session token, hex, through `crypto.subtle`,
computed once per token (at load, after every `setToken`, on a `storage` event for the token)
and read synchronously by `sessionHashNow()`, which compares the token string first. Without
`crypto.subtle` there is no hash and the store is off; a digest that resolves after the token
changed is dropped. A new hash erases the rows of other sessions.

**Locks** (`webLocks.ts`): the save lock `econumo-app-save:<appId>` is asked for with
`ifAvailable` by a frame that may save (online, keyed, not under approval `""`, not the
automatic reopen); the decision is the callback within 1.5 s (`holdLockIfAvailable`; a grant
after that is released at once), and the lock lives as long as the frame. A frame that did not
get it never replaces the data, also after the holder closes. The authority lock is the short
one above.

**The list answer** (`appListQuery.ts`, `listAnswer.ts`):

- The query function is the single dispatch point (`fetchAppsForSession`). It takes a
  `ListStart` (token, tick, drop serial, a snapshot of the keys, T and pending writers of every
  keyed, pending or mounted app), opens a list attempt, and sends with its own 15 s abort
  (`ListAttemptTimeoutError`), apart from the query's signal. On a response that is an app list,
  `applyLosses` runs
  at once, so negative evidence counts also from an answer the query then cancels or does not
  apply; the array, with cache edits replayed (below), carries a `ListAnswer` in a
  `WeakMap` keyed by that very array. The query runs with `structuralSharing: false`; a
  `setQueryData` array or a restored one carries no answer.
- `installAnswerWatch`: a non-manual success whose array carries an answer becomes
  `lastAppliedAnswer(client)` (kept per `QueryClient`, so mutation edits do not lose it) and
  runs `applyAnswer`. A `ListAnswer` holds the frozen entries, the session hash, the start, and
  the per-app results once `publishResults` accepts them (same selected answer, token and drop
  serial).
- `answerState(answer, appId)`, in this order: `'inconclusive'` when the answer started before
  the latest drop, or the app's epoch moved after the result's `since` (a move the answer made
  itself, `ownMoves`, does not count); `'pending'` before results; an app without a result is
  `'absent'` unless the entry is installed, approved and allowed (then `'inconclusive'`); else
  the result. `applicableEntry`, `whenSettled(client, appId, ms)`, `freshSince(client, tick)`
  (a non-manual success started after the tick) and `useAnswerSerial` (every result, epoch
  move and drop notifies) are the readers. A new online frame needs `freshSince` since the
  view's mount and the app `'applicable'` (`AppView.liveApp`).
- Persisted lists carry the session stamp of the data: `listSessionOf` reads the answer's
  session or the stamp registered at restore (`registerRestoredStamp`); `updateCachedApps`
  carries it (`carryStamp`). `trimPersistedApps` writes the apps query only while the token is the
  one the snapshot was queued under and the list has a stamp, without `launcherText` and dots; `restorePersistedApps` keeps only a
  list stamped with the current session hash, so without `crypto.subtle` (plain HTTP) the list
  is never persisted (spec: a missing stamp drops it). A restored list fills the launcher and
  authorizes nothing. `appsEpoch` (`dropQueuedPersistedApps`) still drops a queued snapshot at
  a session end.

**The authority rule** (`authority.ts`): one epoch per app; any received loss invalidates, only
a fresh answer establishes.

- `applyLosses` (every received list answer) judges each app's key, T, pending writers and the
  selected answer's applicable entry against the new entry; a missing entry speaks only for an
  app this tab holds something for, a revoked entry speaks outright. Any such evidence moves the
  epoch, but the key and T go only when the answer is a loss against the holder snapshotted when
  its request started, of the same access (`lossSince`; mutation answers follow the same rule):
  an old poll that only lacks a grant added since leaves the newer key, while a real loss also
  removes a key rewritten meanwhile under the same access (a withdrawal's replacement). `lossOn` removes the key, clears T,
  invalidates pending writers, clears the launcher override and holds the launcher text,
  moves the epoch and asks for a fresh answer (`requestFreshAnswer`), also when nothing was
  removed but the move voids an applicable result (a cancelled request from before an
  approval answering late). Nothing ever writes a reduced or revoked value.
- `applyAnswer` runs `establish` for every app of the answer, keyed or mounted: under the
  authority lock it acts only while the start still holds (token, no deletion pending for a
  grant, drop serial, still the selected answer, the epoch, the key's id, the repair key and T
  as at the start). Absence removes the key and T; a new grant writes a new key and moves the
  epoch; an equal grant keeps it. A refused app reads `'inconclusive'` and asks for a fresh
  answer; while this session's deletion is pending it is deferred and asked for once the
  deletion is refused (`onDeletionRefused`).
- Mutation answers: `applyMutationAnswer` (install, approve, update, permissions,
  notifications: a loss as above, a gain through `establish`, then one fresh answer, which during
  recovery it asks for itself, since the hook's own refetch then only marks the list stale);
  `applyRemoval` (uninstall, and revoke in Connected apps, matching the answered approval and,
  for uninstall, the cached origin; an answer with `appId: ""` says nothing);
  `applyRefusal` for `not_approved`, `manifest_changed`, `not_found`, `not_installed`,
  `not_for_server` (the frame's access) and `disabled` (every stop key, T, writer and launcher
  override of the issuer, the issuer epoch); `applyCodeAnswer` (a code naming another approval
  than the frame's non-empty one).
- `confirmedAt`: kept per tab and token for each app and approval, moved by an applicable
  answer (its receive time) and by a posted code (`renewConfirmations`), and written forward
  into matching current rows still within age (`renewConfirmedAt`, only forward). A save
  stores the confirmation known in memory, or its own time. Cache edits and restored lists
  never move it.
- During an account deletion (`DeleteDataPage`: `removeAllStopKeys`, then
  `beginDeletionPending(token)` until the answer) no authority is written and nothing is saved
  for that session; a refusal asks for a fresh list (through the client of the latest applied
  answer when no answer was held back).

**A frame** (`frameController.ts`, `savedFrame.ts`, `savedWriter.ts`, `AppFrameHost.tsx`):

- The transport binding `{frameId, appId, origin, source, token, userId, backend}` is taken at
  mount (from the live entry online, the record offline) and never reads the grant; `ready`,
  `painted`, `failed`, `init`, the offline `authorize` answer and `save(null)` need only it (plus the
  token, user, backend and the open app lock). Posting a code and a string save need the live
  applicable entry and the stop key too. A code that meets a `'pending'` or `'inconclusive'`
  answer waits for one that is neither, until its attempt ends (15 s, or a drop), and asks once
  for a fresh answer when inconclusive: on a first open the pin writes the stop key while a list
  is on its way, so that list is always refused and the next one decides. A first `authorize` the
  host refuses (the app absent or with another grant, no such answer in time,
  a refused materialization, a code no longer valid) fails the frame at once with Try again, as
  a first code that never comes does; a refused renewal keeps the frame.
- A `launcher` text is bound to the frame's stop key id (`launcherStopId`): the pin's, or a key
  the frame wrote itself while it is current (its withdrawal, its materialization, not a key it
  found `'already'` materialized); a key moved by anything else hides it.
- A page refusal and a `manifest_changed` approval ask for a list request started after them
  (`requestFreshAnswer`), also during recovery, so the gone check and Allow settle.
- The pin (`pinFrame`): online from the applicable entry (`pinSlot` waits up to 10 s for one,
  asking for a fresh answer), creating missing keys (`ensureAppKeys`); without a hash, with
  the store off or the key not creatable the pin has `keys: null` (no saving, sign-in and
  withdrawal still work). Offline from the record, whose session and keys must still be the
  current ones; nothing is created. A frame never takes a pin, saved data, a route, a
  `navigate` or a `launcher` from an entry or record of another origin than its binding.
- Delivery (`deliver`, just before `init`): online, after the app reads `'applicable'` (at
  most 3 s) and never for a frame opened under `""` or the automatic reopen; after the save lock
  decision; the row read again must carry the pin's origin, session, stop and repair, be
  current and within age, and online match the entry (`matchesEntry`: installed, approved, the
  same non-empty approval, origin, allowed, permissions, granted, `offline` on both). An
  answer that lands during the read is waited for too (at most 1.5 s): its `'pending'` moment is
  not a miss, which would also end saving for that frame. A miss
  is `saved: null` online and the offline notice offline. A stop or repair key moved while
  `init` was built sends `saved: null` online; offline the frame goes with the notice. The last
  posted `init` decides what the frame holds: a document that reloads in the same iframe and gets
  the row saves again, and a frame pinned again online before its first `init` counts nothing as
  withheld yet. Neither `confirmedAt` nor `savedAt` may lie in the future (`withinAge`).
- Saving (`canSave`): online, the save lock held, keys current, no deletion pending, the
  mount read finished and found no usable row it did not deliver, not opened under `""`, the
  applicable entry's grant equal to the pin's with `offline: true`, and a code posted since the
  latest drop. While the only obstacle is a `'pending'` answer the string is queued, and the
  write waits for that answer (at most 1.5 s), still one entry per frame; the record is built
  after the wait, with the confirmation that answer renewed. The app posts a string once. `queueSave` writes at
  most once a second per frame, the last string wins; a drop cancels what is queued; `putRecord`
  checks again inside its transaction, and a refused write is tried once more after the wait, unless a
  newer string came meanwhile.
- Withdrawal: the controller passes `save(null)` from any frame that ever posted a code,
  online or offline. `canWithdraw` needs the session and a stop key that is absent or of the
  frame's access; `withdrawStop` registers the frame's exemption with a new id, removes the
  key (listeners fire now and see it), then writes the removed fields under that id with the
  authority lock while the key is still absent and the epoch unchanged; `deleteRecordIf`
  deletes the row of that approval, origin and session (one a newer session saved while the lock
  was waited on stays). That frame never saves a string again.
- A stop move (`onAppKeysChanged`, and on `visibilitychange` / `pageshow`, `resumable`) ends
  saving and removes only a frame that received a non-null `saved` or saved a string, except
  the exempt withdrawing frame: online the `refused` state and a list refetch, offline the
  notice. Other frames stay, also on a return to the tab. A repair move only ends saving.
- A current server never lists an approved app under approval `""`, so this rule and the code
  behind it are inert, kept until a follow-up removes them. Under approval `""` the frame gets
  `saved: null` and never saves; its first code is accepted against `""`, materializes the key
  (`materializeApproval`) and the named approval then stands in for `""`.
- A drop (`noteDrop`): a pending `authorize` is answered `offline`, the right to save goes, the
  queued string is dropped, and `online: false` follows; `online: true` comes once an
  applicable answer after the drop shows the identity the frame holds.
- The host is keyed by `appFrameKey` (id, origin, sets, approval, `offline`, token; not
  `page`): a page change applies on the next open, the default path is pinned at mount
  (`AppView.pinnedPage`).

**Connectivity and recovery** (`listState.ts`, `connectivity.ts`):

- `dropSerial()` moves when the browser goes offline and when a list attempt ends without an
  HTTP response. A gateway status (502, 503, 504: a proxy in front of a stopped server) or a 2xx
  whose body is not the app list (`isAppList`, `ListAnswerMalformedError`: an array whose every
  entry has `id`, `origin` and `approval` strings, `permissions` and `granted` string arrays,
  and `offline`, `isInstalled`, `isApproved`, `isGlobal` and `notForServer` booleans, every
  field the authority rule reads) counts as no response, applies no losses and withdraws
  nothing. Any other HTTP error, a 500 included, is
  an answer: it never opens offline, and a 401 ends the session.
- Each attempt arms a 4 s fallback. `listResolved(client)` is false from a drop or that
  fallback until a successful answer started after it; the fallback counts from just before
  its attempt's start, so that attempt's own late answer resolves it (a slow server); it is client state and survives the
  last view leaving. Each app view retains its app (`useListRecovery`): a retained app is
  offline from that moment until an answer started after it shows it `'applicable'` or
  `'absent'` with the browser online (`useListOffline`, `AppView.listOffline`); a client-wide
  success that leaves it `'inconclusive'` clears nothing. The 4 s fallback decides only how a
  view opens; a running frame goes offline only on a drop.
- While some retained app is offline (`recoveryActive`), one scheduler per `QueryClient` owns
  every list request: at 5, 10, 20, then every 60 s it grants one permit when no list request
  is on the wire; any other dispatch (a TanStack retry, focus, polling, a mount, a refetch)
  waits for a permit without sending, and the query's `retry` is off. Global invalidations
  pass `notAppsDuringRecovery(client)`, and `requestAppsRefetch` only marks the list stale.
- App names come translated by the request's `Accept-Language`, so a language change in Settings
  asks for one more answer (`useRefreshAppLanguage`, a `requestFreshAnswer`): a request already on
  the wire asked in the old language. It does not wait for `update-language`, which is best effort.
- Outside recovery the list behaves as before: invalidations cancel an in-flight fetch with
  data, polling every 60 s, `appsRetry`. Cache edits made while a request is on the wire
  (`recordCacheEdit`) are replayed onto its answer. `listSettledSince(client, tick)` is what
  `ApproveAppPanel` and the `gone` check count (never a `setQueryData`), and
  `requestFreshAnswer(client, tick)` joins a request started after the tick or starts one
  trailing fetch once the one in flight settles. Every invalidation an app mutation awaits is
  bounded at 15 s. With apps unavailable nothing is retained and the browser alone decides.

**Opening offline** (`AppViewBody.tsx`, `useOfflineRecord.ts`): one host element in both
modes, so the iframe survives going back online. The same path opens an app with a usable record
at once online, while the view's own list answer is pending (the early open, table below): the
page never shows Econumo's loader for it. Each slot carries a pin generation: the hand-over moves
it, a pin finishing under an older one installs nothing, and `initPayload` starts again when it
moved meanwhile. The loader in the app area (`AppLoader.tsx`) shows only 500 ms after the page's
mount, one deadline shared by the view and the host, at once after it. Counting: one open event per
host, never revised (a host that counted an offline open adds no `appAppOpen` for a later online
frame); an early host counts `appAppOpen` at its hand-over or `appAppOpenOffline` when the list reads
offline first, for the slot that said `ready`. Online, an installed, approved app that this
page's config (read at load) does not allow (`allowedHere`; a switch turned on since) is never
applicable: the page shows "The app couldn't be opened." with Reload instead of the loader.
`useOfflineRecord` reads the app's row (given up after 1.5 s, dropped when the session or keys moved during the read). The offline gate
(`offlineOpenable`): the app lock open, the record `offline`, current (session, stop, repair,
not suspect), within age (`confirmedAt` at most 7 days old and not in the future, `savedAt` at
most 30 days), and the app allowed by this launch's config (`allowedHere`: `APPS`, for an app
not global `APPS_USER_INSTALL` and `APPS_ALLOW_HTTP` when `originNeedsHttpAllowance`).

| Event | Result |
|---|---|
| A frame mounted online is running and the connection drops (the 4 s fallback alone does not) | it stays; `online: false`; `authorize` answered `offline`; string saves stop; it ends with the notice at `confirmDeadline()` when it received saved data |
| No frame, the list reads offline, `offlineOpenable(record)` | host in `offline` mode from `recordAsApp(record)`: the line above the frame once it shows, `init.online: false`, `init.saved`; no owed reset runs; recovery refetches run |
| No frame, online, the view's own answer not in yet (`fresh` false), no list error seen since the mount, no reset owed (`resetBeforeOpen`), no early frame yet in this mount, `offlineOpenable(record)` | the **early open** (spec `2026-12-18-apps-open-from-saved-at-once-design.md`): the same `offline` host, `early: true`, without the line until the list reads offline; the view's answer then hands it over or removes it as below |
| An early frame that has not yet read the list offline (`earlyOffline` false), an HTTP error answer (after the query's own retries), or a reset owed when the answer arrives | frame removed: the list error, or the online frame that resets first. The error latch is seeded at mount from the query's cached status: a query in error without data reads as pending on its first render |
| An early frame that sent `failed` before the answer | the offline notice, a reset owed; the answer brings it online through that reset |
| The same, not openable, or the read gave up | `OfflineNotice force` |
| The offline state cleared by an answer started before the view's mount | the frame stays as it is until the view's own answer (`fresh`) decides, below |
| An applicable answer after the latest drop showing the identity the frame was opened with | the same iframe, re-pinned from the live entry: `online: true`, the line goes, `authorize` answered again; saving needs that new code |
| An applicable answer that differs, or the app `'absent'` | frame removed, the stop key removed when the authority was lost, the state the list gives |
| An HTTP error while offline | offline view and record stay, recovery goes on; a 401 ends the session |
| `confirmDeadline()` reached (7 days from the confirmation, 30 from the save, whichever comes first) | frame closed, the notice |
| No `ready` within 10 s of the offline frame's creation (with or without a `load`) | the notice; the record stays |
| `failed` from the frame opened offline | the notice; the row is marked suspect and a code reset owed for the next online open |
| A stop move for this app | the frame goes with the notice if it received saved data or saved a string; others stay |

The line (`OfflineSavedLine`): "Offline. Saved {ago}. You can read but not change anything.",
`ago` from `Intl.RelativeTimeFormat`. `appAppOpenOffline` fires at the first `ready` of a frame
opened offline. The launcher adds, from `useOfflineLaunchers`, every app with an offline-openable
record that the list's installed entries lack (an entry marked uninstalled in a restored list
does not hide it), with no launcher text. Code resets wait while the list reads offline, also
with the browser online (Code reset, above).

**Suspect records**: an online break of an app with `offline: true` (level 2) and any `failed`
of one mark the row the frame observed (`readSettled`, also a row its mount read finds later)
suspect, only while the frame's session and keys are still current: `markSuspect` compares the
row's `savedAt`, moves the repair key and marks it in one transaction (1.5 s, never awaited by
the reopen). A suspect row is not delivered until a newer frame saves.

**When saved data goes**

| Event | Wired in | What happens |
|---|---|---|
| Sign-out | `retireSession` (`lib/retiredSession.ts`) from `LogoutPage`, `signOutLocally`, `api/client.ts` | every stop key and the token removed synchronously, before any request; bytes at the next erase |
| Expired session (401), deletion confirmed by a 401 | `expireSession`, `finishDeletionCleanup` (`api/client.ts`) | the same |
| Account deletion | `DeleteDataPage` | every stop key removed before `schedule-user-deletion`, nothing written or saved while it is pending; the token after the answer |
| Sign-in (any `setToken`), another user | `onSignedIn` → `endSessionAuthority`; the new hash → `eraseUnusable` | other sessions' rows unusable (`session` differs), erased |
| Sign-out or user change in another tab | `storage` events on the token and keys; `installAppsSessionListener` | the same, seen through the token and the stop keys |
| A received list answer with the app lost (missing, uninstalled, not approved, not allowed, another approval or origin, fewer permissions or grants, `offline: false`) | `applyLosses`, `establish` | its stop key removed (unusable at once); bytes at the next erase |
| `authorize` refused as not approved, changed, not found, not installed, not for this server | `applyRefusal` from the host's `issueCode` | that app's stop key |
| `authorize` refused as `disabled` | `applyRefusal` | every app's stop key |
| A code naming another approval | `codeAnswerRetires` → `applyCodeAnswer` | that app's stop key; the frame goes |
| Uninstall; revoke in Connected apps | `applyRemoval` (`apps/queries.ts`, `authserver/queries.ts`) | that approval's stop key, without waiting for the list |
| A mutation answer with a loss | `applyMutationAnswer` | that app's stop key |
| `save(null)` | `savedFrame.withdraw` | stop key replaced under a new id, the row deleted |
| Reset app | `resetAppAndRows` | the app's rows deleted (or its repair key moved); keys stay |
| Clear the cache and reload | `deleteAllSavedRows` | every row deleted (or every repair key moved) |
| A broken open (level 2, `failed`) | `markSuspect` | the row kept, never delivered, until a newer save |
| 7 days without a confirmation, 30 days since the save | `withinAge`; `readRecord`, `listRecords`, the sweep | unusable when read, deleted |
| Start of the app | `eraseAtStart` | rows of another user or session, unusable, expired or oversize; all when signed out |

**Operator withdrawal**: an operator sets the manifest's `offline` to false and runs
`app:update <id> --refresh`; the next list answer on each device is a loss (`offline` turned
off) and removes the stop key at once, and the bytes go at the next erase. There is no command
of its own.

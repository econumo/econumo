# Repository Guidelines

Guidance for AI agents working in this repository. Keep this file compact: rules, invariants
and pointers. Feature-level detail lives in the code and in `docs/superpowers/specs/`.

## Project Overview

Econumo is a self-hosted personal finance and budgeting application.

- **Backend**: Go (JSON API + embedded SPA server), vertical feature packages; the Go module is
  the repo root.
- **Frontend**: React 19 + Vite + TypeScript SPA (Tailwind 4 / shadcn, TanStack Query, Zustand)
  in `web/`.
- **Database**: SQLite (default) or PostgreSQL, selected at runtime by `DATABASE_URL`.

The production artifact is one self-contained Go binary in a distroless image
(`ghcr.io/econumo/econumo`) that serves the API and the SPA (`go:embed`, `web/embed.go`) and
runs migrations on boot. Releases also attach `econumo-linux-{amd64,arm64}` + `SHA256SUMS`.
There is a single edition.

## Development Commands

```bash
make go-test         # SMOKE: build + vet + gofmt + OpenAPI-docs-fresh + sqlite tests + coverage gate (GO_COVER_MIN, 80)
make test            # FULL: go-test + sqlite-vs-PostgreSQL suites + release upgrade suite + frontend suite
make test-repo-pgsql # repo/unit suite against PostgreSQL
make test-upgrade    # upgrade databases written by published release binaries to this checkout
make ai-eval         # AI prompts against a real model (needs ECONUMO_AI_DSN; never part of go-test)
make go-build        # compile ./econumo (regenerates OpenAPI docs first)
make go-run          # run the server locally (reads .env)
make go-lint         # build + vet + gofmt + OpenAPI-docs-fresh check
make swagger         # regenerate the committed OpenAPI docs

go test ./...
go run ./cmd/econumo serve
go run ./cmd/econumo user:create "Name" user@example.test secret

make web-install | web-run | web-test | web-lint | web-bundle   # pnpm install | dev (:9000, proxies /api to :8181) | vitest | oxlint | build
```

`make test` auto-provisions PostgreSQL through the compose stack, or set
`DATABASE_TEST_PGSQL_URL`.

### Publishing

- `make publish-dev`: the `dev` channel on the private R2 bucket. `dev` and `edge` are R2
  channels only; neither has a docker image.
- **Edge**: every push to `main` that changes the binary runs
  `.github/workflows/publish-edge.yml` (pushes touching only `docs/`, `.claude/` or Markdown
  outside the embedded `prompts/` publish nothing) and moves the `edge` R2 channel;
  production follows `edge`. No tag, no GitHub release. An edge build reports the
  highest published GitHub release as its `VERSION` (`.github/scripts/latest-release.sh`), so
  What's new, the update notice and new-account seeding behave as on that release; only
  `VERSION_REF` (the commit) tells edge builds apart. A release of the newest version
  re-dispatches Publish Edge, so `edge` is always main's head.
- **Releases** (`latest` + `vX.Y.Z`) are cut only by `.github/workflows/publish-release.yml`;
  see the `publish-release` skill. A release from `main` auto-creates `release/vX.Y.Z`;
  hotfixes dispatch from a `release/*` branch copied by hand. `latest` moves only for the
  highest version.
- **R2 (ship)**: the same workflows publish the linux binaries, `deploy/ship/econumo.service`
  and `deploy/ship/econumo.env.example` with [ship](https://github.com/dmtrkzntsv/ship):
  `make ship-dist` stages `dist/ship/` (`SHIP_SKIP_BUILD=1` reuses `release-out/`),
  `make ship-publish VERSION=… CHANNELS=…` publishes. The unit is a TEMPLATE: only ship's
  placeholders (`{{SERVICE}} {{USER}} {{BIN}} {{BIN_DIR}} {{ENV_FILE}} {{DATA_DIR}} {{RUN_DIR}}
  {{UNIT}}`), and no `DynamicUser=`/`StateDirectory=`/`RuntimeDirectory=`. Credentials:
  `SHIP_R2_ENDPOINT`, `SHIP_R2_ACCESS_KEY_ID`, `SHIP_R2_SECRET_ACCESS_KEY`.

### Branch naming

- `feature/<slug>`: the default for every change that is not a bug fix (chores, docs,
  refactors, CI included).
- `bug/<slug>`: bug fixes.
- `release/vX.Y.Z`: reserved for releases, never for development.

## Rules for every change

- **Regression plan**: any change to user-observable behavior updates the affected items of
  `docs/regression-test-plan.md` in the same PR (verifiable outcomes, accurate 📱 markers).
- **Analytics**: every new user-facing feature/action fires an event: add a key to `METRICS`
  (`web/src/lib/metrics.ts`, `app`-prefixed camelCase) and call `trackEvent` at the success
  point, preferably in the shared hook. `metrics-coverage.test.ts` fails on a key never fired.
- **Offline**: a new write control reads `useOnline` (or is listed with a reason in
  `OFFLINE_EXEMPT` / `OFFLINE_VIA_SHARED`, `web/src/lib/offline-coverage.test.ts`); a routed
  page shows `OfflineNotice` or is listed in `offline-notice-coverage.test.ts`.
- **Attention items** go to the Inbox (`web/src/features/inbox`, `useInbox()`), never a new
  top banner (reserved for subscription, server-version and install notices).
- **i18n**: every catalogue in `locales/` carries every key (`en` is the reference). Plurals
  are one pipe-joined value read by `pluralPick`, not i18next suffixes.
- **Env vars**: a new variable is documented in `docs/full.env.example` (and `.env.example`
  only if most setups need it). App-owned config is prefixed `ECONUMO_`.
- **Goldens**: regenerate with `UPDATE_GOLDEN=1 go test ./internal/test/{apiparity,mcpparity}/`,
  then inspect the diff. Never hand-edit a golden.
- **Transaction writes** bump the account revision and assign sort keys (see Database);
  `revisionguard` fails otherwise.
- **AI prompts** obey the data allowlist (see AI integration); each prompt builder has a guard
  test on its exact key set.
- **Comments**: only exceptional scenarios and non-obvious business or frozen-contract
  rationale (the why). No comments restating a name or signature, no section dividers. Leave
  Swagger `// @…` blocks and `// Code generated … DO NOT EDIT.` markers intact.
- **App activity**: a new app-allowed route or MCP tool names its activity subject and verb; a
  new subject gets its `apps.activity.subject.*` and `apps.activity.subjects.*` keys, a new
  verb its `apps.activity.verb.*` key (guard `i18ntest/activity_keys_test.go`).

## Architecture

### Backend layout

```
cmd/econumo/main.go      entrypoint: serve / healthcheck / resource:action commands
internal/
  shared/                dependency-free kernel: vo, errs, datetime, port, reqctx, sortkey, activity
  model/                 every feature's entities, value objects and request/result DTOs
                         (<feature>.go, <feature>_dto.go); imports only shared
  <feature>/             behavior only: <verb>.go use cases on a Service, repository.go
                         (interfaces), ports.go (capabilities other features provide)
    repo/                repository implementation (engine-adapter pattern)
    api/                 HTTP handlers + routes.go (RegisterAPI)
    mcp/                 MCP tools (ten features)
  infra/                 storage (sqlc, migrations), idempotency, auth, clock, ai,
                         mailer, i18n, ratelimit, oidc, instance, txrevision, txorder, handoff, telegram
  web/                   HTTP edge infra: middleware, router, httpx (envelope), endpoint, spa,
                         apidoc, mcp
  server/                composition root: server.BuildAPI wires every feature (binary AND
                         tests); glue_*.go hold the cross-feature adapters
  cli/ config/ logging/ version/ test/
```

Features (20): `account`, `admin`, `authserver`, `budget`, `category`, `connection`,
`currency`, `debt`, `desktop`, `imports`, `label`, `notification`, `oauth`, `onboarding`, `payee`, `recurring`,
`system`, `tag`, `transaction`, `user`. `desktop` holds the `/api/v1/desktop` routes, the
per-launch key check and thin handlers; credential use cases stay in `user`. `authserver` is
Econumo as an OAuth SERVER for MCP clients; `oauth` is Econumo as a CLIENT of
Google/Apple/OIDC. `imports` (not `import`, a keyword) keeps
each provider in a subpackage (`applewallet`, `simplefin`) registered in
`internal/server/services.go`. Reports are hosted by `budget` (`report_*.go`).

**Dependency rule**: features never import features. The consuming feature declares a small
interface in its own package (typed in `model`) and `internal/server` wires an adapter
(`glue_<feature>_<purpose>.go`). Shared leaves never import a feature; `model` depends only on
`shared`. Enforced by `internal/test/archtest`, which auto-detects feature packages.

**Engine-adapter (sqlc) pattern**: sqlc generates one package per engine (`gen/sqlite`,
`gen/pgsql`). A repo declares a `querier` interface in the canonical (sqlite) types, has two
thin adapters (`sqlite.go` passthrough, `pgsql.go` conversion shim) chosen once in the
constructor, and writes each method once with no per-driver branching. Reference repos:
`internal/{tag,user,currency}/repo`. Exceptions: `internal/budget/repo/read.go` and
`internal/authserver/repo/activity_list.go` are hand-built dynamic SQL and branch by design.

**API handlers** are thin named methods (the name carries the swag block) calling
`internal/web/endpoint`: `Handle` (auth + JSON body), `HandleNoBody`, `HandlePublic`, which do
require-user/decode/`Validate()`/call/envelope in a frozen order. Hand-written exceptions: CSV
export, multipart import, query-param reads, login's raw `{token,user}`.

**Design decisions**: one binary with both engines linked in; SQLite is the reference engine
and PostgreSQL must match byte-for-byte; stdlib-first (`net/http.ServeMux`, plain middleware,
hand-written `Validate()`, stdlib CLI); no assembler layer (services return result DTOs).

### MCP endpoint and OAuth server

`/mcp` is a second HTTP edge on the root mux, outside `/api`: the official Go SDK's Streamable
HTTP handler in stateless JSON-response mode, same bearer auth as REST. Shared infra in
`internal/web/mcp/`; features register tools from `internal/<feature>/mcp/`. Its golden suite
is `internal/test/mcpparity/`.

`internal/authserver` is a hand-written OAuth 2.1 server so MCP clients connect by URL (guide
`docs/mcp-setup.md`, spec `2026-10-03-mcp-oauth-design.md`):

- Enabled only when `ECONUMO_URL` is an `https://` origin with no path (plain http only on
  loopback). Otherwise the five public routes answer a JSON 404 and already-issued OAuth
  tokens stop being admitted.
- Dynamic client registration (`POST /oauth/register`), PKCE S256 only, consent at the SPA
  route `/oauth/authorize` (the SPA calls `get-authorization-request` then
  `approve-authorization`/`decline-authorization`). Token errors are RFC 6749 JSON, not the
  envelope.
- Scopes: requested scopes containing `read` and not `mcp` grant `read`; anything else grants
  `mcp`. `mcp` tokens are admitted only on `/mcp`; `read` tokens only on `GET` of the nine
  paths in `middleware.ReadScopePaths` (an embedded app's `read` token also reaches `POST`
  `set-app-launcher` and the two app notification routes). Everything else gets the frozen 401.
- Access tokens are `eco_oat_` rows, fixed 1 h; refresh tokens rotate, a replay of an old one
  revokes the grant (the most recent one within 60 s is only refused). A new code exchange
  replaces the user's other grants for that client, except for a global or embeddable app,
  whose grants for one user coexist (two Claude accounts on one Econumo account, one embedded
  app per device; redirect-flow and app grants share the cap) up to `MaxGlobalGrantsPerUser`,
  beyond which the least recently used one is revoked.
- A self-registered app belongs to its first approver (`authserver.app_not_yours` for anyone
  else, checked before the redirect URI); global apps come from the CLI's `app:register`.
- The reclaim (`reset-password`, `user:change-password`) and `user:deactivate` (API and CLI)
  revoke every grant and clear app approvals; `update-password` keeps them, like PATs.

**Embedded apps** (spec `2026-11-29-embedded-apps-design.md`; routes in
`internal/authserver/api/routes.go`): an OAuth client with an app URL is embeddable. Off
unless `ECONUMO_APPS=true` (see Configuration).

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
- `oauth_app_installs`: one row per (user, client), `approved` (the approved permission
  snapshot = origin + `access` + `notifications`, and a fresh UUIDv7 `approval_id`),
  `uninstalled` or `consent_required` (an approval taken away by revoke, `app:disconnect --user`,
  reclaim, deactivate or deletion mark, or a reinstall: never covered by the operator's
  approval again). Checks read the stored snapshot, never the live manifest. A change of an
  approved snapshot (refresh, uninstall, `app:disconnect|delete`, reclaim, deactivate,
  `revoke-connected-app` on its grant) runs ONE `invalidateApp`: codes, approvals, grants and
  tokens in one transaction, users locked in id order, then the client. Attaching an app URL
  to a client that had none revokes nothing.
- `app:preinstall <id> [--notifications] | --off`: the operator's approval of a global
  fetched app for every user with NO install row (later users too), stored on `oauth_apps`,
  created only by that command. `get-app-list` projects it (`approvedByOperator`,
  `notificationsGranted`) and writes nothing; `issue-app-code` and `set-app-notifications`
  store the row (`approved_by_operator`, granted permissions; `OAuthAppInstall.Covers`) under
  the user lock then the client share lock. A permission-changing refresh or `--app-url`, and
  a full `app:disconnect`, clear it; `--off` is prospective.
- User deletion: the mark drops the user's app notifications (`DeleteForUser`), approvals,
  codes and grants (`RevokeAllForUser`); the wipe deletes the apps the user owns (installed by
  address) through `invalidateApp` (`DeleteAppsOwnedBy`, skipping one made global or deleted
  meanwhile), which drops every user's notifications from them, before its notification step
  (`DeleteForUserWipe`, every kind); the rest of the user's install rows go with the user-row
  cascade. App activity rows of other users are kept.
- Silent sign-in: `issue-app-code` (its caller sends no `Idempotency-Key`: the server exempts
  nothing, and a replay must return a code) mints a code bound to the approved origin and
  `approval_id`; the exchange refuses a code whose approval is no longer current. Every app
  route takes only a live `session` token (`IsLiveSession`, checked before the
  disabled-server check), except `set-app-launcher`, which takes the app's own token.
- Routes: every app-specific route is in the path module `/api/v1/apps/` (swagger tag `Apps`;
  no Go package of its own: handlers stay in `authserver/api` and `notification/api`). The
  module's session-only routes are the SPA's app management (`get-app-list`, `preview-app`,
  `install-app`, `update-app`, `uninstall-app`, `approve-app`, `set-app-order`,
  `set-app-notifications`, `issue-app-code`, `get-app-activity-list`,
  `get-app-notification-list`); the only ones an app's own token may call are
  `set-app-launcher`, `send-app-notification` and `clear-app-notification`. A new app-only
  route goes there too. The OAuth server's consent and connections
  (`get-authorization-request`, `approve-authorization`, `decline-authorization`,
  `get-connected-app-list`, `revoke-connected-app`) stay in `/api/v1/authserver/`.
- Scope `write` (OAuth only, never a PAT) is admitted only on routes `middleware.AppAccessRoutes`
  allows: reads, transaction and budget-comment writes, and the import routes that bring data in
  (CSV import, import/retry a queued event, `reimport-link`); no structure, settings, recurring,
  rule or suggestion write (`tokenOnly` keeps those routes' activity wording for personal
  tokens; a CSV import still creates the accounts, categories, payees, tags and labels its rows
  name), no account-security, sharing, billing or authserver route, and no
  `apps/` route but `send-app-notification` and `clear-app-notification` (`set-app-launcher`
  is listed as denied and admitted by its own exception, for read tokens too). Every new
  `/api/v1` route must be classified there (guard
  `internal/test/apiparity/app_access_guard_test.go`). An app token with an `Origin` header
  other than its app's gets the frozen 401.
- CORS: only while the OAuth server is enabled, `/api/v1/` answers every embeddable client's
  origin like an `ECONUMO_CORS_ALLOW_ORIGIN` entry; the set (`authserver.AppOriginCache`)
  reloads at most once a minute with a 5 s limit and fails closed; an install or uninstall
  invalidates it after its commit (CLI changes, another process, wait the minute).
- Shell: `/apps/:appId` (`?p=` the app's path); apps have no settings surface. Econumo's own
  settings for an app are one popup (`AppSettingsDialog`) over the app (`?settings=1`) and over
  Settings > Apps (`/settings/apps/:appId`), URL-driven so Back closes it; guide `docs/apps.md`;
  the ten session app routes and the two app notification routes add `messageCode` to coded
  refusals (`httpx.WithMessageCode`).

**App notifications** (owned by `notification`; spec section "App notification rules",
migration `20261218000000`; guide `docs/apps.md` Notifications):

- Routes: `apps/send-app-notification` and `apps/clear-app-notification` take only the
  embedded app's own `read`/`write` token (explicit exception in the auth gate, not
  `ReadScopePaths`), are app-allowed and readonly-allowed, ignore `Idempotency-Key`, and
  answer the same empty success whatever happened. Their own limiter (20 sends / 120 clears
  per user and app per sliding minute) is charged in the handler BEFORE the body is
  decoded. `apps/get-app-notification-list`, `apps/set-app-notifications` and dismissal
  of an app row need a live session; `get-notification-list` never returns app rows.
- Consent: only a snapshot approved with `notificationsAcknowledged` grants notifications;
  checks read the install, per user and app, not per grant. Switches `notify_send`/`notify_dot` (both on at each approval); Send off
  skips pending deliveries (`error_kind` `off`); `notify_send_since` (a whole second set in
  Go) means no backlog: a row activated before it never goes out externally. Both off
  deletes every row of the app for the user, dismissed ones included.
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

**Activity log** (`app_activity`, owned by `authserver`): every request made with an OAuth
token that resolves to a grant (embedded apps and MCP clients, `source` `app`) or with a live
personal token, full or ingest (`source` `token`: the token id stands in for client and grant,
its label at request time for the name, no ceiling); never sessions, an app's
`set-app-launcher`, `/oauth/token` or a token that does not resolve (expired, revoked).

- The accumulator `internal/shared/activity` is installed by `middleware.Activity` outside
  Recover (a panic is one `failed` row); the auth middleware attributes the request once the
  grant resolves, before the scope gate, the Origin check and the 402. A refusal before
  dispatch, or an app's request to an app-denied route, is the generic `request: denied`; a
  dispatched request keeps its route's action, an app-denied route's too (a personal token's
  "Category: added"). A personal token's admitted request to a route the table gives no
  action is `request: read`/`request: sent` (`activity.Unclassified`), and
  ingest is `import_event: received` (`middleware.TokenRouteAction`). MCP tool calls are recorded by receiving middleware
  (`internal/web/mcp/activity.go`), which also recovers a tool panic for every caller.
- Actions come from `AppAccessRoutes` and `webmcp.AddTool` (guards in apiparity and
  mcpparity). A row names a resource only when one distinct resource was reported, of the
  action's subject or a transaction, after the OUTERMOST transaction commits
  (`activity.ReportCommitted`); only accounts become links.
- One bounded queue (4096) and one writer, batches of 200, ids minted at flush. Ceiling
  refusals fold in memory into one row per grant and minute. A row naming no resource folds
  with its repeats (same user, source, client or token, grant, subject, verb, kind, outcome
  and minute) into one row with a count (`fold_key` `r|…`: merged in the batch, then by the
  fold key's upsert), for apps and personal tokens alike; a row naming a resource stays one
  per request, and the SPA shows a count above 1 ("Transactions: added 3 times"). Best effort: a crash, a full
  queue or a full fold map loses entries, counted in a once-a-minute WARN; a request never
  waits. Purge after 90 days, on boot and hourly (the same pass deletes expired authorization
  codes, 1000 per statement). Rows are each viewer's own history: they
  outlive an uninstalled or deleted app (including one deleted with its owner's user wipe) or a
  deleted token, and go only with their own user.
- `get-app-activity-list` is session only (`IsLiveSession`), keyset-paged under a watermark,
  days from `X-Timezone`; SPA at `/settings/profile/activity` (Profile → Security, on every
  install, desktop included; its only entry, crumbs Settings > Profile), queries never
  persisted and cleared by `endAppsSession`.

### Frontend

`web/src/`: `pages/` (routes), `features/`, `components/` (shadcn-style), `api/`, `hooks/`,
`app/` (providers, router, i18n), `lib/`, `test/`. The shadcn CLI is not a dependency: add
components with `pnpm dlx shadcn add`. Lint is oxlint, tests are vitest.

- **Runtime config** (`window.econumoConfig`, `/econumo-config.js`): the Go server generates
  the whole document (`internal/web/router`, written by `internal/web/spa`);
  `web/public/econumo-config.js` is only the fallback for `pnpm dev` without a backend.
  `VERSION` is the real running version and has no env override; `VERSION_LABEL`
  (`ECONUMO_VERSION`) is display text only; `VERSION_REF` is the source revision. Persisted
  caches are keyed by `getCacheBuster()` = `VERSION+VERSION_REF`. A change to the stored shape
  that could be read by a build sharing that key bumps `FORMAT_VERSION` in
  `transactionStore.ts`.
- **Transactions live in IndexedDB**, not the localStorage query cache: database `econumo`
  (`web/src/lib/db.ts`) with stores `pendingWrites`, `importKeys`, `accountTransactions`,
  `meta`. `transactionStore.ts` is the only reader/writer; errors never surface, and an epoch
  bumped on login/logout fences in-flight syncs. The `['transactions']` query is the
  revision-driven sync (`web/src/features/transactions/{sync.ts,revisionTracking.ts}`): it
  compares stored bucket revisions with `transactionsRevision` from `get-account-list` and
  downloads only stale accounts through `get-account-transaction-list`. Spec
  `2026-10-11-transactions-indexeddb-sync-design.md`.
- **Offline writes** (`web/src/features/pendingWrites`, spec
  `2026-11-08-offline-writes-design.md`): add/edit/delete a transaction and set a budget limit
  work offline. Operations queue in IndexedDB with one `Idempotency-Key` each, one sender
  (`sender.ts`, under a Web Lock), entry point `submit.ts`. Caches keep server rows only;
  waiting changes are overlaid at read time (`overlay.ts`). Refused changes show in the
  Inbox's "Not saved" section. Every other write is disabled offline through `useOnline`.
- **Service worker** (`web/sw/sw.js`, production only): precaches the shell so the PWA starts
  offline; never intercepts `/api`, `/mcp`, OAuth routes, `/.well-known`, `/health`; caches
  nothing user-specific.
- **App lock** (`web/src/features/appLock`, spec `2026-11-11-app-lock-design.md`): a per-device
  PIN or pattern, frontend only, never sent to the server, no biometrics. The gate is in
  `RequireAuth`, which renders `LockScreen` instead of its outlet. Hidden in desktop mode:
  no Settings row, its route goes home, and a stored lock is ignored.
- **Embedded apps** (`web/src/features/apps`, spec `2026-11-29-embedded-apps-design.md`): only
  with the config `APPS` (OAuth server on AND `ECONUMO_APPS`; off, the routes go home through
  `AppsOnly`; the activity page is not an apps page) and in a tab at the issuer's origin (`appsAvailable()`; elsewhere nothing about
  apps shows). The
  `['apps']` query is persisted with logos trimmed (`trimPersistedApps`); a frame mounts only
  from a list fetched after mount (`useAppView`). `frameController.ts` binds each handshake to
  a generation (a repeated `ready` or a later frame `load` starts one; one authorize in flight;
  session, user, app and origin re-checked around `issue-app-code`, sent without an
  `Idempotency-Key`). `protocol.ts` holds the validator, path rules and `navigate` allowlist;
  refusals map by `appRefusalOf`, never by message. Every session end runs `endAppsSession`;
  a session change in another tab is final for an open app view (notice with Reload, or the
  app lock's reload).
- **Onboarding / Getting started** (`web/src/features/onboarding`, `internal/onboarding`, specs
  `2026-11-01-onboarding-day-0-design.md`, `2026-12-09-onboarding-notifications-design.md`): steps
  `categories`, `accounts`, `plan`, then client-side `notifications` (phone only) and `connect` (the server still accepts
  `import` / `!import`).
  The client is thin: each of
  `save-categories`, `save-accounts`, `save-plan`, `finish-import` is ONE server write in one
  transaction (user row lock, then the step-done check), idempotent through the `Idempotency-Key`
  (a done step answers 200 with its mappings; no body id). `finish-import` adds the upload's
  `accountIds` to the budget (the first call with no budget builds it over every visible own
  account). Progress
  is the `onboarding` user option; `completed` is terminal and written only by
  `complete-onboarding`. The `notifications` entry (`~notifications` = hand-off pending, which
  blocks only auto-completion) is written only by `set-notifications-step`, `turn-on-reminder` and
  `complete-onboarding` with `skipHandoff`; a skip survives a later turn-on, so a skipped step is
  locked. Push permission is asked only by `useThisDevice.turnOn`, inside the tap.
  Onboarding never creates debts.
- **CSV import** (`web/src/features/csvImport`, spec `2026-11-16-csv-import-wizard-design.md`):
  the step wizard behind Getting started's "Import a file" link and Settings → Data; `prepareRows` builds
  both the preview and the upload. During onboarding every upload that landed rows or created
  accounts is finalised (`importFinalize.ts`, keyed per upload, persisted per user).
  With AI on it also reads a PDF, photo or text statement
  (spec `2026-12-01-statement-file-import-design.md`) after a per-file consent dialog. The
  mapping also takes `categoryId`, `payeeId`, `tagId` and `labelIds` keys, which carry
  `classify-rows`' answers into the upload.
- **Analytics** (`web/src/lib/analytics.ts`, the only file naming the vendor): identified
  only (nothing is sent without a session), hashed user id, synthetic `$host` so a
  self-hosted hostname never appears in a payload. Sent only by official builds: CI's publish
  workflows, `desktop-mac.yml` and `ship-dist` stamp `-X …version.Analytics=on` (served as `PRODUCT_ANALYTICS`,
  checked on the artifact by `.github/scripts/check-analytics-build.sh`); every other build
  sends nothing. Then gated by the per-user `analytics` option
  (`update-analytics`). The per-user `ai` option (`update-ai`) is the AI opt-out.
- **Other surfaces**: Reports (`/reports`: net worth, spending and cash flow, over My accounts only; the API's `budgetId` scope, which reuses `BuildBudgetPlan`, is no longer used by the SPA), the sidebar "What's new" card
  (`features/whatsNew`, driven by `last_seen_version`), the feedback form
  (`features/feedback`, posted from the browser).

### i18n

Catalogues `locales/<lang>.json` (11: `de en es fr it nl pl pt ru uk zh`) are shared by both
stacks: Go embeds them (`locales/embed.go`), the SPA imports them. Keys are namespaced like
`web/src/features/<name>` plus `common`, `errors` (the error-code catalogue) and `emails`.
`{var}` placeholders in both stacks. The backend (`internal/infra/i18n`) renders emails and
coded error messages; language = `Accept-Language` → stored `users.language` → `en`. To add a
language use the `add-language` skill. Guards in `internal/test/i18ntest`: key and placeholder
parity, frontend `t()` coverage, two-way coverage with `errs.AllCodes`, mail keys.

## Testing

- `*_test.go` per package on sqlite through `internal/test/dbtest`. Always open test SQLite
  through `dbtest` (the production opener), never a raw `sql.Open`. `dbtest.New(t)` picks the
  engine by `DBTEST_ENGINE`; raw SQL in tests uses `db.Rebind`, and decimals compare as
  normalized `vo.Decimal`.
- `internal/test/apiparity/`: every registered route replayed against the real
  `server.BuildAPI` handler and diffed against goldens in `testdata/golden/`. Guards: every
  route has a scenario, counts never shrink, no orphan golden. If route files move, update
  `handlerGlobs` in `guard_test.go`.
- `internal/test/mcpparity/`: the same for `/mcp`.
- `internal/test/enginecompare/` (tag `enginecompare`): the catalogues on SQLite and
  PostgreSQL must answer byte-identically.
- `internal/test/revisionguard/`: fails when an account's transaction fingerprint changes
  without its revision moving, or a row is stored without sort keys.
- `internal/test/activitytest/`: app activity recorded end to end with real OAuth and personal tokens
  through `apiparity.WithActivity()` and `FlushActivity` (REST and MCP rows, resources,
  verbs, isolation), plus the per-grant request ceiling tests.
- `internal/test/upgradetest/` (tag `upgrade`, linux): boots each minor line's released
  binary, seeds it, then upgrades to this checkout and requires a schema equal to a fresh
  install's and the same reads. Intended behavior changes are listed in `intended`.
- AI evals (tag `aieval`): `internal/{imports,onboarding}/aieval_test.go` drive the production
  prompt builders against a real model, in English and Russian; an area fails under
  `aieval.PassThreshold` (0.90). Fix the prompt or the case, never lower the threshold.
- Helpers: `internal/test/fixture`, `authstub` (the bearer token IS the user id),
  `internal/infra/oidc/oidctest` (in-process fake OpenID provider).

## Configuration

The server reads `.env`. `docs/full.env.example` documents every setting; `.env.example` is
the quick-start subset. Non-obvious points:

- `DATABASE_URL` (`sqlite:///abs/path` or `postgres://…`) and `PORT` are required and come
  from `.env`. Bare names are reserved for ecosystem standards (`PORT`, `DATABASE_URL`,
  `MAILER_DSN`, `SQLITE_BUSY_TIMEOUT`, `OPEN_EXCHANGE_RATES_TOKEN`).
- Config parsing is strict: a malformed value fails at boot. Boolean fields whose default is
  on are stored inverted (`PasswordLoginDisabled`, `SimpleFINDisabled`, `FeedbackDisabled`)
  so a zero `config.Config` in tests keeps them on.
- `ECONUMO_URL`: the public URL. Shown as the emails' Open Econumo button and last
  plain-text line, required by every sign-in provider slot (callbacks derive from it), and
  the issuer of the MCP OAuth server.
- `ECONUMO_PASSWORD_LOGIN=false` refuses every password flow with
  `user.password_login_disabled` and requires at least one provider slot.
- `ECONUMO_AUTO_CONNECT` (default off): every new user (sign-up, provider sign-in,
  `user:create`) is connected, in its creating transaction, to every active user with a
  verified email. A sign-up still behind `ECONUMO_EMAIL_VERIFICATION` is connected only
  when its email is verified (confirm-email, reset-password, `user:verify-email`), in that
  transaction. Each transaction sees only committed users, so on PostgreSQL two
  overlapping sign-ups or verifications can miss each other; `connection:connect-all`
  connects existing users and repairs such pairs.
- `ECONUMO_TRIAL`: trial days for self-registered users (`0` = permanent full access); after
  it they are `readonly` (HTTP 402 on writes).
- `ECONUMO_ADMIN_PORT` + `ECONUMO_ADMIN_TOKEN`: a second, private listener for the payment
  portal (`/admin/set-access`, `/admin/user-context`, `/admin/affiliate-users`,
  `/admin/marketing-users`, `/admin/deleted-users`), never on the public mux. The token
  (random, at least 32 chars) is also the HMAC key for billing links (`ECONUMO_BILLING_URL`),
  `econumo://` AI gateway tokens and the `econumo-access:v1` bearer of the server's
  `get-access` call to billing (`GET /api/v1/user/get-billing-access`, cached per user).
- `ECONUMO_AFFILIATES`: comma-separated `program:cookie` pairs; on new accounts the first
  program whose cookie holds a valid code is copied into the write-once, server-only user
  options `affiliate` (program) and `affiliate_code`, only when `ECONUMO_BILLING_URL` is also
  set; billing reads them on the admin listener (`/admin/affiliate-users?since=…`, optional `program=…`).
- `ECONUMO_INACTIVE_USER_MONTHS` (mark idle users, 30-day months, `0` = never; also the
  default of the per-user period), `ECONUMO_USER_DELETION_DAYS`
  (wipe this long after the mark, `0` = only `user:delete`), `ECONUMO_INACTIVE_USER_EXCLUDE` (emails or `*` patterns).
- Provider slots `ECONUMO_OAUTH_GOOGLE_*`, `ECONUMO_OAUTH_APPLE_*`, `ECONUMO_OIDC_*` are each
  all-or-nothing. Apple's key is a file path (`_PRIVATE_KEY_FILE`).
  `ECONUMO_OIDC_TRUST_EMAIL` treats the custom issuer's email as verified. See
  `docs/oidc-setup.md`.
- `ECONUMO_NOTIFY_TELEGRAM_TOKEN` (BotFather token) and `ECONUMO_NOTIFY_WEBPUSH_KEY` (VAPID
  private key from `econumo notify:webpush-key`; needs an `https://` `ECONUMO_URL` origin,
  ignored in desktop mode) switch the external channels on, independently; both unset = Inbox
  only. A non-empty `ECONUMO_NOTIFY_URL` fails boot (replaced). Guide `docs/webpush-setup.md`.
  Telegram is polling only (a bot with a webhook answers 409 and linking becomes unavailable),
  private chats only; one worker per database under a 2-minute lease, released on shutdown;
  every account is re-checked each `ECONUMO_NOTIFY_CHECK_INTERVAL` (default `1h`, 1m to 1h: the
  narrowest range is one hour). Guide `docs/telegram-setup.md`.
- `MAILER_DSN`: empty = console transport (stdout); `resend://<key>`, `smtp://` (STARTTLS
  required), `smtps://`. Parse errors never echo the DSN.
- `ECONUMO_AI_DSN`: `openrouter://<key>@host` or `econumo://`
  `…?model=<chat>&decision_model=<decisions>`, each optional, at least one; `json` defaults on. `openai://` and `anthropic://` are deprecated (chat only,
  one boot WARN, `decision_model` refused). Unset = AI off.
- `ECONUMO_IMPORT_SIMPLEFIN` (default on) switches the SimpleFIN provider; Apple Wallet import
  is always on. `ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS` lifts the SimpleFIN SSRF guard.
- `ECONUMO_APPS` (default OFF) is the embedded apps master switch, stored inverted as
  `AppsDisabled` (a zero `config.Config` keeps apps on). Off makes EVERY embeddable client,
  global ones included, inert like a by-address app in the next bullet, install/preview by address
  answer `authserver.app_install_disabled`, app notifications are held (deliveries kept until
  their lifetime, not listed, no dots), and the SPA's `APPS` is false: nothing about apps
  shows, no apps request, `/apps/*` and `/settings/apps*` go home (`AppsOnly`), except that
  Connected apps still lists an embedded app the user opened before, with Uninstall
  (`uninstall-app` keeps working). The activity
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
- `ECONUMO_IMPORT_BRIDGES`: up to 10 `Name=URL` operator bridges (SimpleFIN-protocol
  services), each the provider `bridge:<id>` (id = name lowercased, spaces to dashes) pinned
  to its origin (`http` and private hosts allowed, no SSRF guard, proxy or redirects).
  Errors name the entry's position, never its URL. Guide `docs/import-bridges.md`.
- Rate limits (`ECONUMO_RATE_LIMIT_*`) are in-memory. **No limit may be shared by unrelated
  callers**: email-keyed limits count per address AND client IP under a per-address ceiling;
  `ECONUMO_RATE_LIMIT_IP` is per endpoint per client IP. The client IP comes from
  `ECONUMO_CLIENT_IP_HEADER` / `ECONUMO_CLIENT_IP_TRUSTED_PROXIES` (`middleware.ClientIP`) and
  is never logged. Over-limit is the frozen 429 envelope.
- `ECONUMO_RATE_LIMIT_APP` (default 300, `0` = off): requests per minute per OAuth GRANT, on
  its own one-minute limiter (not `ECONUMO_RATE_LIMIT_WINDOW`), never IP-counted, reserved by
  the auth middleware before any refusal, so refused requests count; 429 with `Retry-After`
  on REST and `/mcp` (each extra tool call in a JSON-RPC batch costs one more). The bound is
  per grant, not per app: one app can hold up to `MaxGlobalGrantsPerUser` (10) live grants
  per user.
- `ECONUMO_DATA_SALT` and `ECONUMO_ANALYTICS` are deprecated: each is read only by its
  one-time migration (`data:remove-salt`, `migration:seed-analytics-option`).
- `X-Timezone` header: the caller's IANA timezone for day-boundary math; persisted to
  `users.timezone`, which `/mcp` (only) falls back to.

### Logging

Structured `log/slog`, static messages, details as fields; UUIDs only, never PII (no emails,
bodies, query strings, client IPs). One operation line per request (message = operation name,
INFO/WARN/ERROR by status, with `request_id`, `status`, `route`, `user_id`, `timezone`) plus a
DEBUG transport line. Enrich the operation line with `reqctx.AddLogAttr(ctx, key, value)`.
`ECONUMO_LOG_LEVEL`, or `-v`/`-vv`/`-vvv`/`-q` on any command.

## Database

- SQLite via pure-Go `modernc.org/sqlite` (CGO off); PostgreSQL via `pgx/v5` stdlib, simple
  protocol.
- **Queries**: edit `internal/infra/storage/sqlc/query/{sqlite,pgsql}/*.sql`, then
  `sqlc generate` (config `internal/infra/storage/sqlc/sqlc.yaml`). Keep `.sql` files
  ASCII-only, comments included: a multibyte character silently truncates the generated SQL
  and fails at runtime as `incomplete input`.
- **Migrations** live in `internal/infra/storage/migrations/{sqlite,pgsql}` and run on boot;
  both engines keep the same version set. A new migration needs a version above every
  RELEASED one; on a `release/*` hotfix branch, above every migration on `main` (production
  runs `main`). A dropped SQLite column is repaired with a table rebuild. A SQLite rebuild's
  `PRAGMA foreign_key_check` covers the whole database: test a rebuild through the production
  opener (`sqlite.New().Open`, foreign keys on) with seeded child rows, and a migration test
  whose seed dangles foreign keys stops at its own version (`runThrough`).
- **Command steps** (`migrations.RegisterCommand(version, "migration:<slug>")`) run a CLI
  command between SQL files with no surrounding transaction, so they must be idempotent. They
  run TODAY's code against the schema at their version: number a step above every migration
  its code depends on, and when a later migration changes what it writes, move the step to a
  new version and leave a `SELECT 1;` no-op at the old one.
- **SQLite datetimes** are bare `Y-m-d H:i:s` UTC text; every connection is opened with
  `_time_format=datetime&_timezone=UTC` (`sqlite.WithFrozenTimeFormat`).
  `currencies_rates.published_at` is the one DATE column (`Y-m-d`, bound as text).
- **Transaction revisions**: `accounts.transactions_revision` moves by exactly +1 per
  committed DB transaction that changes anything the account's downloaded transaction list
  carries. The bump lives inside the repository method doing the write, through
  `internal/infra/txrevision` (`Bump`, or `BumpWhere` BEFORE rows change or go), flushed once
  before COMMIT in sorted id order.
- **Transaction order**: within a day, rows are ordered by fractional keys
  (`internal/shared/sortkey`), never time of day: `transactions.sort_key` on the source
  account, `recipient_sort_key` on a transfer's recipient. Order is day DESC, the listed
  account's key DESC, then `id`. Keys are assigned in the storage layer only
  (`internal/infra/txorder`); `move-transaction` writes one key and renumbers nothing else.
- **`idempotency_keys`**: one row per `(user_id, idempotency_key)`, owned by
  `internal/infra/idempotency`, purged after 90 days.
- **Currency deletion is always soft** (`currencies.is_deleted`): accounts and transactions
  cascade from the row.

## CLI / management commands

`cmd/econumo/main.go` dispatches `serve`, `healthcheck`, and `resource:action` commands in
`internal/cli` (in the image: `docker exec <container> /app/econumo user:create …`):

```
user:create|change-email|change-password|activate|deactivate|verify-email|set-access|show|mark-deleted|list-pending-deletion|delete|purge-deleted
currency:update-rates|show-rate-gaps|backfill-rates|add
connection:connect-all      # link every active verified user to every other (what ECONUMO_AUTO_CONNECT does for new users)
token:purge [days]
data:remove-salt            # decrypt legacy salted emails; run with the old salt still set
data:import-sqlite [--force] <sqlite-path>   # copy a SQLite database into PostgreSQL
app:register|list|show|update|make-global|rotate-secret|disconnect|delete|preinstall   # MCP OAuth clients
bridge:list|rename|delete   # import bridge connections; rename/delete with the server stopped (docs/import-bridges.md)
icons:reassign --categories (<email>|--all) [--dry-run]   # AI re-picks category icons
migration:*                 # idempotent boot steps, also runnable by hand
```

`user:change-password` is the account reclaim (see Authentication). `app:register` creates a
global app and prints its secret once. CLI-created users never get a trial.

## API conventions

- **Two methods**: `GET` for reads, `POST` for every write, deletes included. One POST read:
  `import/list-external-accounts` (the bridge access URL must never reach a query string).
- **Paths**: `/api/v1/{module}/{action}-{subject}`, kebab-case, verb first, lists end in
  `-list` (`get-account-list`, `create-category`, `set-limit`).
- **Auth**: `Authorization: Bearer <token>`. Public routes: login, register, remind-password,
  reset-password, confirm-email, resend-verification-code, `/api/doc`, `/api/doc.json`, and
  the six public `oauth` routes.
- **Desktop routes**: `/api/v1/desktop/*` is mounted only in desktop mode, behind
  `X-Econumo-Desktop-Key` (a per-launch key passed to the window in the URL fragment), checked
  before the body or bearer.
- **Read-only access**: a `readonly` caller gets HTTP 402 on any `POST` outside the
  middleware's allowlist (account security actions, `update-analytics`, `update-ai`,
  `update-ai-suggestions`, `update-number-format`, `update-last-seen-version`, `update-inactivity-period`,
  `request-user-deletion`/`confirm-user-deletion`/`schedule-user-deletion`,
  `delete-connection`, declining or approving a `read` authorization, the app routes
  `approve-app`, `uninstall-app`, `issue-app-code`, `set-app-order`, `set-app-launcher`,
  `set-app-notifications`, `send-app-notification`, `clear-app-notification`). `GET` is never
  restricted.
- **`Idempotency-Key`** (`internal/web/middleware/idempotency.go`): the SPA sends a UUIDv7 on
  every `POST`. The server checks the table BEFORE the handler and records the key inside the
  request's own DB transaction. A replay answers HTTP 409 with `common.operation_locked` and
  an additive `resourceId`. A non-2xx releases the key unless the handler pinned it
  (`reqctx.PinIdempotency`: create/update/delete-transaction, `set-limit`, accept-suggestion,
  create-account/category/label/payee/tag/currency/recurring, post-recurring, create-comment).
  Those creates ignore a body `id` (the server mints it) and record the new id for the replay's
  `resourceId` (create-budget, clone-budget, folder, envelope and import-rule creates still take
  an entity id from the body); onboarding steps, CSV import chunks and other
  writes with no resource replay without one. Absent key = no guard (MCP, other clients).
- **Errors** are rendered in the caller's language when they carry a catalogue code
  (`internal/shared/errs/codes.go`); code-less errors keep literal English.
- Responses are gzipped (`middleware.Compress`) except small or already-compressed bodies.
- The private admin surface returns a real 404 for an unknown user; the public API does not.

## Authentication

- Opaque bearer tokens, stored as `hex(sha256(token))` in `access_tokens`. Kinds: `session`
  (sliding 30 days, touched at most every 5 minutes), `personal` (PAT, fixed optional expiry,
  shown once), `oauth` (MCP OAuth server). Scopes: `full`, `ingest` (PAT that may only call
  `/api/v1/import/ingest-*`), `mcp`, `read`, `write` (OAuth only, embedded apps, never a
  personal token). There is no token refresh for sessions.
- The `user` feature owns authentication; the middleware seam is
  `middleware.TokenAuthenticator`.
- **Revocation**: `update-password` rotates the credential and revokes the OTHER sessions,
  keeping PATs and linked identities. `user:deactivate` revokes sessions and PATs.
  `reset-password` and CLI `user:change-password` are the account RECLAIM
  (`user.reclaimCredentials`): they revoke every session and PAT, drop pending grants, and
  unlink every external identity whose provider vouches for a different address. Data sharing
  (connections, budget grants) is never touched.
- **Credentials fence** (`users.credentials_generation`): any flow that reads evidence and
  writes later captures the generation and presents it at write time; session and identity
  inserts are conditional on it INSIDE the SQL (`…IfGeneration`). Checking in Go would be the
  race. It is paired with the user row lock (`Repository.LockRow`): every write to an existing
  user row and every credential mint takes it before reading. Reset, verification and
  email-change codes are issued and consumed under the same lock.
- **Provider sign-in** (`internal/oauth`): state-carrying redirect, verified ID token, then a
  one-time 60-second handoff code exchanged for a session, bound to a flow secret held by the
  client that started it. Auto-link by verified email happens only into a PASSWORDLESS
  account; a match on an account with a password is refused (`account_exists_password`). An
  unverified email is refused for every intent. A link started from Settings writes nothing
  on the callback: the authenticated `complete-link` does. Identities are keyed by
  `(provider, issuer, subject)`.
- Every change to the set of sign-in methods emails the owner a notice, CC'd to the addresses
  the linked providers reported. Code emails are never CC'd.

## Wire & data contract (frozen)

Clients parse exact JSON and the production database holds data in these formats. Do not
clean them up.

- **Envelope** (`internal/web/httpx/envelope.go`):
  - 200: `{"success": true, "message": "", "data": <payload>}`
  - handled error (default 400): `{"success": false, "message", "code": <int>, "errors": {field: [messages]}}`,
    `errors` always present.
  - 500: `{"success": false, "message", "code": 0, "exceptionType"}`, no `errors`; detail goes
    to logs only.
  - 501: `errors` is the array `[]`. 429: message `"Too many attempts. Try again later."`.
  - JSON is encoded with HTML escaping disabled.
- **401 messages** are exact: `"Access token not found"` (missing/malformed header) and
  `"Invalid access token"` (anything else).
- **Tokens**: `eco_ses_` / `eco_pat_` / `eco_oat_` + `base64.RawURLEncoding` of 32 random bytes.
- **Passwords** are versioned by `users.algorithm`: `sha512` (legacy: 500 iterations, base64,
  salt merged as `password{salt}`), `argon2id` (every new hash, PHC string), `none`
  (passwordless). Unknown values fail closed.
- **Emails**: `users.email` holds `model.NormalizeEmail(email)`, computed in Go, unique. The
  legacy `identifier` column holds the row's own id. Emails are stored as plaintext.
- **Encodings**: datetimes `"2006-01-02 15:04:05"` (no zone); `isArchived` and similar flags
  are int `0`/`1`; category `type` is `"expense"`/`"income"`; ids are TEXT, new ones UUIDv7,
  existing ones never rewritten; `avatar` is `"<icon>:<color>"`.
- Route paths and methods are contract. Login takes `username` + `password` and returns
  `{"token","user"}`; register returns the user without a token.
- Validation strings are exact and asserted in `en`.

## Domain behaviours

### Budgets

- **Membership** is explicit (`budgets_accounts`); soft-deleted members keep counting. An
  account leaves only while it has no transactions between the budget start and the caller's
  current month (`budget.account_not_removable`). Deleting an account writes a correction so
  its balance is zero, and that invariant self-heals on later edits.
- **Lifecycle**: optional end month (`ended_at`) and an archived flag; archived = hidden and
  read-only (403 `budget.archived`). `clone-budget` is an owner-or-admin deep copy.
- **Period start day** (1-28): a period keeps its key `YYYY-MM-01`; only the date window
  shifts. One helper per stack: `model.PeriodWindow`/`model.PeriodOf`,
  `web/src/features/budgets/period.ts`. Day-1 budgets stay byte-identical.
- **Savings** is a per-budget membership flag (`budgets_accounts.is_savings`), not an account
  type; only the account's owner sets it. Savings rows are `structure.savings`, never in
  `structure.elements`. "Saved" is the net of everyday↔savings transfers only.
- **Plans**: a plan of 0 is stored and is a plan; `set-limit` with `amount: null` removes it.
  `get-budget` distinguishes them with `isBudgeted`.
- **Visibility**: an element shows when it has spending or a limit.
- **Upcoming money** (projected recurring templates and real rows dated after the caller's
  today) is a HINT on the plan number (`upcoming` fields), never part of spent, Available or
  any total. Figures are money dated up to today (`internal/budget/dated_read.go`).
- **Account balance** "as of end of today" uses the caller's timezone.
- **Rates**: conversions use each month's average rate; a month without one borrows the
  latest earlier rate, never face value. The import converter alone reads unfilled rates.
- **Category type matches transaction type** (`transaction.category_type_mismatch`), except
  on an update keeping the stored category and type.
- **Recurring** templates advance with month-end clamping from a persisted scheduled day;
  posting is manual, guarded by `Idempotency-Key` and by the optional `expectedNextPaymentAt`
  occurrence check (`recurring.occurrence_moved`).

### Debts (`internal/debt`, `web/src/features/debts`)

Specs: `2026-11-13-debts-on-elements-design.md` (the current model),
`2026-11-13-debt-rate-changes-design.md`, `2026-11-14-debts-without-fixed-payments-design.md`.

- A debt is a loan tracked on ONE expense element of ONE budget: a top-level expense category
  or an envelope. It is not an account and not a budget row; the element keeps its own plans,
  spending and totals. Name, icon and currency are the element's. One active debt per element
  plus paid-off ones whose lives never overlap.
- Access is the budget's: no accepted access = not found, readers read, owner/admin/user
  write, archived budget = 403.
- **Payments are exactly the money the element's Spent counts** (untagged expenses in its
  categories on member accounts, within the debt's life). No rules or filters. Splits
  (`debts_payments`) are materialized by the debt sync on read; stored splits are never
  recomputed.
- **Terms** are the contract's facts. The setup trio (amount borrowed, start date, last
  payment date) makes the origin snapshot; without it the debt is not set up (`isSetUp` 0, no
  figures). Statements (`reconcile-debt`) append snapshots and keep the loan's implied rate.
  A correction rewrites the origin in place and drops the stored splits.
- **Rate changes** (`debts_rate_changes`) set a yearly rate and payment from a date.
  Schedule `none` ("Return by a date") has payment 0, no dues, and refuses rate changes.
- **Paid off is a status**, set only by `mark-debt-paid-off` and undone by `reopen-debt`,
  never by the balance reaching 0. `isPaidOff` is a display flag from the balance.
- A planned extra is the element's plan above the scheduled payment. Elements carry an
  additive `debt` object on `get-budget` / `get-budget-plan`.
- **Lock order**: the debt's budget row (`LockBudget`) before any element row, budgets in id
  order, everywhere. Every debt write runs its sync, write and presenting read in ONE
  transaction (`inOneTx`). `Views`/`Timelines` are read-only so budget builders never invert
  the lock.
- A category with an active debt cannot join an envelope (`budget.element_has_debt`); use
  `move-debt`. Category deletes and merges are never refused: they go through category's
  `DebtUsage` port (`Prepare`/`Release`/`Reassign`).
- SPA: reached from the element's row menu; the only way in is `DebtReviewScreen` (tabs
  Overview, Balance, Settings, Danger zone).

### User deletion (`internal/user/deletion_*.go`, spec `2026-11-26-user-deletion-design.md`)

- Mark, then wipe. A mark revokes every session, PAT and grant; a new sign-in cancels it. Marks come
  from Settings "Delete my data" (password + emailed code), the daily inactivity pass, or
  `user:mark-deleted`; `user:list-pending-deletion` lists them.
- The Settings flow is three calls: `request-user-deletion` (password, emails a code),
  `confirm-user-deletion` (checks the code, marks nothing), `schedule-user-deletion` (the code
  again; marks, within 15 minutes of the confirm).
- Desktop mode (`DeletionConfig.Desktop`): password only if the profile has one, no email and no
  code step (`request-user-deletion`, for the user's own session only, stores the request
  confirmed and returns its code), and
  `schedule-user-deletion` marks AND wipes in one transaction under the wipe's locks; inactivity
  and timed deletion are forced off.
- Household rule: a user connected to an active user is never marked inactive, and an
  inactive mark is released (also re-checked inside the wipe) once a connected user is active.
- Inactivity period per user: the `inactivity_months` option, else `ECONUMO_INACTIVE_USER_MONTHS`
  (`model.InactivityMonths`). Choices are half, equal, double the setting
  (`model.InactivityChoices`, `update-inactivity-period`); a stored value outside them stays
  valid (lifetime accounts were seeded 36). Partners are measured against the candidate's period.
- The wipe (daily after `ECONUMO_USER_DELETION_DAYS`, or `user:delete`) is one transaction:
  the global wipe lock, the budget rows in id order, the user row, then the owned accounts;
  notification deliveries go before their notifications (the dispatcher's order), never by
  the cascade. On PostgreSQL a top-level wipe sets `lock_timeout` 400 ms after the wipe lock
  and retries the whole wipe on 55P03/40P01/40001 (at most 4 attempts): it yields to
  writers whose lock orders differ.
  Every cross-feature step is a method on the owning feature, sequenced in
  `internal/server/glue_user_wipe.go`; partners keep their rows (transfers become corrections).
- After a top-level wipe commits (`TxManager.InTx` read first; nested never sends), the row's
  address gets `emails.data_deleted` only if it was verified; best effort, never in desktop mode.
- `users_audit` (mark, cancel, deleted, lifetime re-grant) outlives the user row; billing reads
  deletions on `/admin/deleted-users`. `internal/test/wipeguard`: every foreign key to `users`
  cascades, and a user column without one is on its handled list.

### Low balance notifications (`internal/notification`, `internal/infra/telegram`)

Spec `2026-12-04-low-balance-notifications-design.md`. Warns every user with WRITE access (the
owner, or an accepted admin/user share: the transactions' write rule; read-only members are
never told) when an account (not deleted, not in THAT user's hidden folders) cannot cover an
upcoming payment (unposted recurring payments and transactions entered in advance). Each
recipient has their own row, rule, range of hours (`notify_from`/`notify_to`, default 9-22),
Inbox switch (`notify_inbox`: off hides the list only), timezone, dismissal and message; the
look-ahead is fixed at 3 days; a share revoked or made read-only resolves that member's rows. A
warning needs two checks at least 4 minutes apart; it lands in the Inbox "Low balance" section
and goes to the user's external channels: several per installation, chosen independently per
user (Inbox, Telegram, web push); every connected destination (the Telegram chat, each push
device) gets at most one copy per warning (an ambiguous send is never retried). Web push is per
device, offered once per browser profile on the cloud (spec
`2026-12-06-web-push-notifications-design.md`, guide `docs/webpush-setup.md`); the push carries
the full warning whatever the App lock (owner decision: "Always show a full message, accept the
risk"); explicit sign-out removes this device's push, a revoked session reads "Signed out", and
devices inactive for 90 days are deleted. Operators choose the channels
(`ECONUMO_NOTIFY_TELEGRAM_TOKEN`, `ECONUMO_NOTIFY_WEBPUSH_KEY`). Notification copy is
channel-neutral: a channel is named only in its own row and messages (the Telegram message links
the Inbox only while that user's Inbox switch is on). Telegram linking is a 6-digit code and
needs a session, not a PAT; credential reclaim and `user:deactivate` unlink it and delete push
devices. Readonly users keep these settings and warnings.
`notifications` is shared by kinds (migrations `20261215000000` and `20261218000000`):
`low_balance`, `daily_reminder` and `app` (see App notifications) have handlers
(`internal/notification/kind*.go`, `Service.kinds`); every low-balance statement carries
`kind = 'low_balance'` except the shared insert and update, which the repository refuses for an
app row (`get-notification-list` returns low-balance rows and today's reminder only), a row of an
unknown kind hydrates with its common fields only, and
a delivery of an unhandled kind is never rendered as a payment: it stays pending, rescheduled
every 15 minutes with a rate-limited WARN, and is skipped (`error_kind` `kind`) 24 hours after
its activation.

**Daily reminder** (`kind` `daily_reminder`, spec `2026-12-09-onboarding-notifications-design.md`):
opt-in, per user, one row per user-local day (`due_at_key` = the date, unique per user) on the same
`notifications` table and channels; about no account or payment. Options `notify_reminder`
(absent = off) and `notify_reminder_hour` (default 20, clamped on every read into
`[notify_from, notify_to-1]`); the hour gates only CREATION, so moving it later never takes back a
shown reminder. `RemindPass` runs every 5 minutes: it creates today's row (under the user row
lock, re-judged) for an opted-in, active, unmarked user with full access, a writable account and
no transaction created today (`created_at`, by the user or on an account they own: Wallet taps
count), and `expires_at` is the day's `notify_to` close or the local midnight. Lifecycle, one
rule: only the pass and `update-reminder` resolve rows; dispatch and the list only JUDGE
(`openReminderVerdict`) and never write, and the dispatcher re-reads the row and settings right
before the provider call (`sendable`). Settings go through their own route `update-reminder`
(also open to readonly users, who are shown the reminder as paused and never get one); the full
settings save keeps the reminder fields. The daily purge deletes reminder rows (and their
deliveries) 7 days after `first_seen_at`. A per-kind `CHECK` (`notifications_kind_shape_check`)
pins each kind's columns: a reminder has no account, payment or amounts, and is born `active` with
`activated_at` and `expires_at`. Reminder links are `<ECONUMO_URL>/?add=transaction&src=…`
(`useAddTransactionLink` opens the form after sign-in and unlock).
The floor is per account kind (`model.AccountKinds()`, spec `2026-12-07-account-kinds-design.md`):
`none`/`checking` at minus the limit (0 unset), `credit_card` likewise but never warns without
one, `savings` at 0; the account `type` field is retired (always 0).

### Transaction import (`internal/imports`)

Spec `2026-08-15-transaction-import-design.md`. 37 routes under `/api/v1/import/`; no MCP
surface.

- One `import_sources` row per user per provider. Apple Wallet is a push provider (scope
  `ingest` PATs): a card starts `unmapped` and its events queue until mapped to an OWNED
  account or ignored. Ingest never fails the request on a bad transaction.
- SimpleFIN is a pull provider: the browser encrypts the access URL with a
  passphrase-wrapped key; the server stores only ciphertext. The plaintext URL travels in
  request bodies and is never persisted, logged or put in an error.
- **Bridges** (spec `2026-12-08-import-bridges-design.md`): enabled providers are a positive
  registry wired in `internal/server/services.go` (SimpleFIN, then each `bridge:<id>`, one
  `simplefin.Client` each); a source whose provider is not enabled is hidden and refused with
  `import.provider_unsupported`, its data kept. `claim-setup-token` takes an optional
  `provider` (empty = `simplefin`), the six pull routes mount while SimpleFIN or any bridge
  is enabled, and `get-bridge-list` (always mounted) returns names, never addresses. A bridge source is shown under its CONFIGURED name everywhere (the server
  fills it into results); one passphrase-wrapped key serves SimpleFIN and every bridge.
- **Pending rows** (spec `2026-12-09-pending-bank-transactions-design.md`): bridges only
  (`simplefin.Options.Pending`); a snapshot of the bank's holds, not transactions (no
  revision bump, no counters, never in balances). Stored per mapping in
  `import_pending_transactions` (at most 200), written under the source-then-link lock with
  a server credential check and a per-source fetch number (`import_sources.pending_fetch_seq`
  vs `import_account_links.pending_applied_seq`). Removed by a complete view (every
  unreported row, whatever its date), by 14 days unreported (on every write), and by mapping
  changes, reconnect and disconnect. `import_sources.pending_enabled` (owner,
  `update-source-pending`) only hides: the sync still stores them.
  `get-pending-transaction-list` serves readable accounts' rows of active mappings.
- The matcher (a pure function of event, candidates and `ECONUMO_IMPORT_*` thresholds)
  adopts an existing transaction before creating one. Deleting an imported transaction leaves
  a tombstone so it never comes back; `reimport-link` undoes that.
- **Rules** belong to the account OWNER, not the importer. `classify` rules only fill empty
  fields; `skip` rules win. A rule's category reaches only transactions of its own kind.
- **AI rule suggestions** (spec `2026-11-11-ai-import-rule-suggestions-design.md`): after a
  live import leaves rows unclassified, a background job proposes a rule, landing in the
  owner's Inbox. One open suggestion per (owner, merchant, type); one owner's jobs run one at
  a time. The same AI pass also ASSIGNS the category and payee to those transactions that
  still have NO category (a rule- or hand-set category means nothing is assigned, even an
  empty payee; empty fields only, under a transaction row lock, like a rule's write; the link
  then reads `assigned_by = 'ai'`, which keeps an agreeing rule suggestion listed). The link's
  `assigned_by` (`rule`/`ai`/NULL) is rewritten by every write of its applied snapshot; a path
  that leaves the transaction's classification alone keeps it; a hand edit that changes any
  field the transaction carries (`update-transaction`, MCP update/bulk, a `move-transaction`
  into another day; a save with no change or a same-day reorder does not count) clears it via the transaction feature's `HandEditListener` (the importer's
  own writes use `AutomatedUpdateTransaction*`). The AI's payee also clears an Apple Pay tap's
  description while it is still the merchant text. A missing payee is created only for a merchant the AI flags `wellKnown`
  whose name no payee carries (an archived one included), and, for a row with similar payees
  (step 2's candidates), only when the payee decision answered "none" at or above its
  threshold; no decision model or no such answer = no new payee for that row. A rule
  suggestion may carry such a name (`payee_name`), created when the user saves the rule. Spec
  `2026-11-22-ai-import-suggestion-settings-design.md`. User options `ai_suggest_rules` and
  `ai_suggest_fill` (assign; `update-ai-suggestions`, absent = on); both off = no AI call.
- **CSV import** (`transaction/import-transaction-list`) into another user's shared account:
  only the owner or an admin of it may add categories, payees, tags or labels to the owner's
  lists; a user-role member's rows use the owner's existing names and leave a new one empty.

### AI integration (`internal/infra/ai`)

Two kinds of call, each with its own model (`model=` chat, `decision_model=` decisions, via
OpenRouter). **Chat** (completions): step 1 of the import job (rule suggestions and automatic
category/payee assignment), `suggest-match-text`, the CSV import wizard's
`suggest-import-columns`, `read-statement` and `import/classify-rows` (rules plus AI
category/payee for the rows of a file import; Auto-categorize also covers file imports, and the
`ai` and `ai_suggest_fill` options gate it as they gate the import job). **Decisions** (`/api/alpha/decisions`, one yes/no or pick-one answer
per question with a confidence): onboarding savings detection (one 0-1 yes/no probability per
account, threshold 0.5), icon suggestions while typing plus the onboarding/import icon review
(one choice per item over the 255-icon catalogue, described in `icons/descriptions.json`,
threshold 0.1) and the import payee pick (step 2 of the import job, one choice per row over
candidates + none, threshold 0.5; runs only with both models). System prompts are Markdown
files in the top-level `prompts/`; reply schemas live in `internal/{imports,onboarding}/prompts.go`
and `internal/transaction/suggest_columns.go`.

- **Data allowlist, every prompt**: category names and types; payee, tag, label, envelope and
  account names; currency codes; language; timezone; a transaction's type and the bank's payee text (for file imports, the row's merchant text from
  `classify-rows`, sanitized by `merchantText`: amounts, emails, dates and long digit runs removed);
  opaque per-request keys (`a1`, `c1`, `p1`); CSV column header names and browser-computed
  column types (accepted exception, decided 2026-11-27: with no header row, first-row cells may
  reach the AI when they read as neither dates nor numbers; the content check in
  `web/src/features/csvImport` catches the rest). NEVER amounts, balances, plans, dates, descriptions/memos, entity ids, user
  names or emails. **One explicit exception, statement reading** (`transaction/read-statement`,
  `internal/transaction/read_statement.go`): the WHOLE statement file (dates, amounts,
  descriptions, holder names) goes to the AI, only after the user confirms the per-file consent
  dialog, only while Import files is on, and only on `openrouter://`/`econumo://` (flag
  `AI_STATEMENTS_ENABLED`). Nothing of it is stored or logged; failures are shown, not swallowed.
- **Icons**: every new category, envelope and account starts on the placeholder
  `radio_button_unchecked` (catalogue entry 256, never an AI choice) in the API, MCP, CSV import
  and SPA. A category never gets an AI icon another non-archived category of the user shows
  (the import review assigns across items from the decision probabilities; typing suggestions
  drop taken icons via the client `exclude` plus saved categories). Envelopes (typing kind
  `envelope`) avoid only the same budget's other envelopes (client `exclude`) and may share with
  categories; accounts may share icons (top pick). Spec `2026-11-29-distinct-ai-icons-design.md`.
- **Import files switch**: the AI reading of imported files (the CSV wizard's
  `suggest-import-columns` and `read-statement`) runs only while
  `AIFactsInfo.ImportFilesAIInactive()` is false: AI active and user option `ai_import_files`
  (`update-ai-suggestions`, absent = on); off answers empty roles (`outcome=opted_out`; `read-statement` answers `statement_unavailable`).
- **Icon switch and on-create icons** (spec `2026-11-30-ai-suggest-icons-design.md`): every
  icon request (typing suggestion, import review, new items) passes ONE gate,
  `onboarding.mayAskIcons`: decision model, AI active, user option `ai_suggest_icons`
  (`update-ai-suggestions`, absent = on). A category, account or envelope created on the
  placeholder from any client calls its feature's `CreatedIcons` port inside the create's
  transaction; `server.CreatedIcons` defers through `TxManager.AfterCommit` to
  `AssignCreatedIcons` (one background request per transaction, owner and kind; the category
  or account owner, the budget owner for envelopes), which writes only over the placeholder.
  What a CSV import creates for the importer is skipped there (`transaction.ImportingUser`): the
  import's own review covers it.
- **No fallback between kinds**: a decision call needs `decision_model`; without it savings,
  icon suggestions and the import payee pick among candidates are off (a chat-only DSN, or a
  deprecated scheme, loses them, while exact payee matches and new payees for rows with no
  candidates still work; a decisions-only DSN keeps them and loses the chat features). OpenRouter limits 200 questions
  and 255 options per request, so an icon request carries at most 25 questions, a review at
  most 100 items, each request only its own items. The SPA flag `AI_DECISIONS_ENABLED`
  gates icon suggestion and the review refresh.
- A user with the `ai` option off sends nothing; the option is re-read right before each
  provider call.
- AI never fails a request: a failure, timeout or unusable reply changes nothing and logs a
  WARN with ids and `err_type` only. Each job has its own per-user rate-limit scope.
- Icons are kept only from the shared catalogue `icons/icons.json` and applied with a
  conditional update, so an icon the user picked is never repainted.

## Deployment

- Image `ghcr.io/econumo/econumo`: `:latest` + `:vX.Y.Z`, releases only. `dev` and `edge`
  (main's head, production) exist only as R2 channels. Dockerfile:
  `deployment/docker/Dockerfile`.
- Self-hosting: root `docker-compose.yml` + `.env.example`; Docker-free:
  `docs/run-without-docker.md` (`make release-binaries` builds the same artifacts).
- **Desktop app** (spec `2026-12-01-desktop-app-design.md`, guide `docs/desktop.md`):
  `cmd/desktop` runs the server on `127.0.0.1` in desktop mode inside a native shell: Cocoa/WebKit
  on macOS (`shell_darwin.{go,m}`, the only cgo in the repo), Win32 + WebView2 on Windows
  (`shell_windows.go`, pure Go via `wailsapp/go-webview2`; spec
  `2026-12-05-desktop-windows-design.md`); other platforms build a stub. Mac: `make desktop-mac`
  / `desktop-mac-dmg` on a Mac or the manual `desktop-mac.yml`; Windows: `make desktop-windows`
  (NSIS per-user installer, any OS) or the manual `desktop-windows.yml` (build + smoke on a
  Windows runner). Signing only from env vars and secrets; never attached to releases or R2. Desktop mode (`config.ApplyDesktopMode`) forces, among others,
  `AllowRegistration=false` and `AutoConnect=true`; users are profiles on one computer (spec
  `2026-12-02-desktop-profiles-design.md`).

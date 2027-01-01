# Repository Guidelines

Guidance for AI agents working in this repository. Every session loads this file, so keep it
compact: the general layout, the rules for every change, the frozen contracts and pointers.
Feature-level detail (a feature's invariants, lock orders, limits, per-variable configuration)
goes to `docs/internals/<area>.md`, not here; designs live in `docs/superpowers/specs/`. Read
the area's file before touching the area (index: "Where the detail lives", at the end).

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

**Publishing**: `dev` and `edge` are R2 channels only (no docker image). `make publish-dev`
moves `dev`; every push to `main` that changes the binary moves `edge`, which production
follows. Releases (`latest` + `vX.Y.Z`) are cut only by `.github/workflows/publish-release.yml`
(the `publish-release` skill). Detail: `docs/internals/publishing-and-deployment.md`.

**Branch naming**: `feature/<slug>` is the default for every change that is not a bug fix
(chores, docs, refactors, CI included); `bug/<slug>` for bug fixes; `release/vX.Y.Z` is
reserved for releases, never for development.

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
- **AI prompts** obey the data allowlist (`docs/internals/ai.md`); each prompt builder has a guard
  test on its exact key set.
- **Comments**: only exceptional scenarios and non-obvious business or frozen-contract
  rationale (the why). No comments restating a name or signature, no section dividers. Leave
  Swagger `// @…` blocks and `// Code generated … DO NOT EDIT.` markers intact.
- **App standard**: a change to what an embedded app sees (manifest, handshake, token reach,
  `docs/apps.md`, `docs/apps/econumo-app.js`) is followed by the same change to the
  `build-econumo-app` skill in the `econumo/skills` repository.
- **Bridge protocol**: a change to what Econumo sends a bridge or accepts from one
  (`docs/import-bridges.md`, `internal/imports/simplefin`, pending rows, limits) is followed by
  the same change to the `build-econumo-bridge` skill in `econumo/skills` and to
  `econumo/bridge-example` (`PROTOCOL.md`, the checker). The drafted next protocol is
  `docs/econumo-bridges.md`: a change there also changes its spec and the vectors.
- **Audit log**: a new app-allowed route or MCP tool names its subject and verb for the audit
  log; a new subject gets its `audit.subject.*` and `audit.subjects.*` keys, a new verb its
  `audit.verb.*` key (guard `i18ntest/audit_keys_test.go`). Every new `/api/v1` route is
  classified in `middleware.AppAccessRoutes` (guard `apiparity/app_access_guard_test.go`).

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

Features (21): `account`, `admin`, `audit`, `authserver`, `budget`, `category`, `connection`,
`currency`, `debt`, `desktop`, `imports`, `label`, `notification`, `oauth`, `onboarding`, `payee`, `recurring`,
`system`, `tag`, `transaction`, `user`. `desktop` holds the `/api/v1/desktop` routes, the
per-launch key check and thin handlers; credential use cases stay in `user`. `authserver` is
Econumo as an OAuth SERVER for MCP clients; `oauth` is Econumo as a CLIENT of
Google/Apple/OIDC. `imports` (not `import`, a keyword) keeps
each provider in a subpackage (`applewallet`, `simplefin`) registered in
`internal/server/services.go`. Reports are hosted by `budget` (`report_*.go`). `audit` owns the
audit log (`audit_events`).

**Dependency rule**: features never import features. The consuming feature declares a small
interface in its own package (typed in `model`) and `internal/server` wires an adapter
(`glue_<feature>_<purpose>.go`). Shared leaves never import a feature; `model` depends only on
`shared`. Enforced by `internal/test/archtest`, which auto-detects feature packages.

**Engine-adapter (sqlc) pattern**: sqlc generates one package per engine (`gen/sqlite`,
`gen/pgsql`). A repo declares a `querier` interface in the canonical (sqlite) types, has two
thin adapters (`sqlite.go` passthrough, `pgsql.go` conversion shim) chosen once in the
constructor, and writes each method once with no per-driver branching. Reference repos:
`internal/{tag,user,currency}/repo`. Exceptions: `internal/budget/repo/read.go` and
`internal/audit/repo/list.go` are hand-built dynamic SQL and branch by design.

**API handlers** are thin named methods (the name carries the swag block) calling
`internal/web/endpoint`: `Handle` (auth + JSON body), `HandleNoBody`, `HandlePublic`, which do
require-user/decode/`Validate()`/call/envelope in a frozen order. Hand-written exceptions: CSV
export, multipart import, query-param reads, login's raw `{token,user}`.

**Design decisions**: one binary with both engines linked in; SQLite is the reference engine
and PostgreSQL must match byte-for-byte; stdlib-first (`net/http.ServeMux`, plain middleware,
hand-written `Validate()`, stdlib CLI); no assembler layer (services return result DTOs).

`/mcp` is a second HTTP edge on the root mux, outside `/api`, with the same bearer auth as REST;
`internal/authserver` makes Econumo an OAuth 2.1 server for MCP clients and embedded apps
(`docs/internals/mcp-oauth-server.md`, `embedded-apps.md`); `internal/audit` records what their
tokens and personal tokens did (`audit-log.md`).

### Frontend

`web/src/`: `pages/` (routes), `features/`, `components/` (shadcn-style), `api/`, `hooks/`,
`app/` (providers, router, i18n), `lib/`, `test/`. The shadcn CLI is not a dependency: add
components with `pnpm dlx shadcn add`. Lint is oxlint, tests are vitest.

- **Runtime config** (`window.econumoConfig`, `/econumo-config.js`) is generated by the Go
  server; `web/public/econumo-config.js` is only the fallback for `pnpm dev` without a backend.
  Persisted caches are keyed by `getCacheBuster()` = `VERSION+VERSION_REF`.
- **Transactions live in IndexedDB** (`web/src/lib/db.ts`), not the localStorage query cache;
  `transactionStore.ts` is the only reader/writer; the `['transactions']` query is the
  revision-driven sync.
- **Offline writes** (`web/src/features/pendingWrites`): add/edit/delete a transaction and set
  a budget limit queue offline; every other write is disabled offline through `useOnline`.
- **Service worker** (`web/sw/sw.js`, production only): precaches the shell; never intercepts
  `/api`, `/mcp`, OAuth routes, `/.well-known`, `/health`.

Detail, and app lock, embedded apps, onboarding, CSV import, analytics:
`docs/internals/frontend.md`.

### i18n

Catalogues `locales/<lang>.json` (11 languages) are shared by both stacks: Go embeds them, the
SPA imports them. Keys are namespaced like `web/src/features/<name>` plus `common`, `errors`
(the error-code catalogue) and `emails`. Guards: `internal/test/i18ntest`. To add a language
use the `add-language` skill. Detail: `docs/internals/i18n.md`.

## Testing

Always open test SQLite through `internal/test/dbtest` (the production opener), never a raw
`sql.Open`; `dbtest.New(t)` picks the engine by `DBTEST_ENGINE`. Suites in `internal/test/`
(detail: `docs/internals/testing.md`):

- `apiparity/`: every registered route replayed against the real `server.BuildAPI` handler and
  diffed against goldens; `mcpparity/`: the same for `/mcp`.
- `enginecompare/` (tag `enginecompare`): SQLite and PostgreSQL must answer byte-identically.
- `revisionguard/` (transaction revisions and sort keys), `archtest/` (the dependency rule),
  `wipeguard/` (foreign keys to `users`), `audittest/` (the audit log end to end).
- `upgradetest/` (tag `upgrade`, linux): databases of released binaries upgraded to this checkout.
- AI evals (tag `aieval`): fix the prompt or the case, never lower the threshold.
- Helpers: `fixture`, `authstub` (the bearer token IS the user id).

## Configuration and logging

The server reads `.env`. `docs/full.env.example` documents every setting; `.env.example` is
the quick-start subset; the non-obvious points are in `docs/internals/configuration.md`.

- `DATABASE_URL` (`sqlite:///abs/path` or `postgres://…`) and `PORT` are required. Bare names
  are reserved for ecosystem standards; app-owned config is prefixed `ECONUMO_`.
- Config parsing is strict: a malformed value fails at boot (four older settings are lenient,
  see `docs/internals/configuration.md`; parse new ones strictly). Boolean fields whose default is
  on are stored inverted (`PasswordLoginDisabled`, `SimpleFINDisabled`, `FeedbackDisabled`)
  so a zero `config.Config` in tests keeps them on.
- Rate limits are in-memory, and no limit may be shared by unrelated callers.
- **Logging**: structured `log/slog`, static messages, details as fields; UUIDs only, never PII
  (no emails, bodies, query strings, client IPs). Enrich the request's operation line with
  `reqctx.AddLogAttr(ctx, key, value)`.

## Database

Full rules: `docs/internals/database.md`.

- SQLite via pure-Go `modernc.org/sqlite` (CGO off); PostgreSQL via `pgx/v5` stdlib.
- **Queries**: edit `internal/infra/storage/sqlc/query/{sqlite,pgsql}/*.sql`, then
  `sqlc generate` (config `internal/infra/storage/sqlc/sqlc.yaml`). Keep `.sql` files
  ASCII-only, comments included: a multibyte character silently truncates the generated SQL.
- **Migrations** (`internal/infra/storage/migrations/{sqlite,pgsql}`) run on boot; both engines
  keep the same version set. A new migration needs a version above every RELEASED one; on a
  `release/*` hotfix branch, above every migration on `main`. A dropped SQLite column is
  repaired with a table rebuild. Command steps (`migrations.RegisterCommand`) must be idempotent.
- **SQLite datetimes** are bare `Y-m-d H:i:s` UTC text.
- **Transaction revisions**: `accounts.transactions_revision` moves by exactly +1 per committed
  DB transaction that changes anything the account's downloaded transaction list carries; the
  bump lives inside the repository method doing the write (`internal/infra/txrevision`).
- **Transaction order**: fractional keys within a day (`internal/shared/sortkey`), assigned in
  the storage layer only (`internal/infra/txorder`).
- `idempotency_keys` is owned by `internal/infra/idempotency`. Currency deletion is always soft
  (`currencies.is_deleted`).

## CLI / management commands

`cmd/econumo/main.go` dispatches `serve`, `healthcheck`, and `resource:action` commands in
`internal/cli`. Notes on each: `docs/internals/cli.md`.

```
user:create|change-email|change-password|activate|deactivate|verify-email|set-access|show|mark-deleted|list-pending-deletion|delete|purge-deleted
currency:update-rates|show-rate-gaps|backfill-rates|add      connection:connect-all
token:purge [days]      data:remove-salt      data:import-sqlite [--force] <sqlite-path>
app:register|list|show|update|make-global|rotate-secret|disconnect|delete|install
bridge:add|remove|list|rename|delete      icons:reassign --categories (<email>|--all) [--dry-run]
migration:*      # idempotent boot steps, also runnable by hand
```

## API conventions

Full text (public routes, the read-only allowlist, pinned keys): `docs/internals/api.md`.

- **Two methods**: `GET` for reads, `POST` for every write, deletes included. One POST read:
  `import/list-external-accounts` (the bridge access URL must never reach a query string).
- **Paths**: `/api/v1/{module}/{action}-{subject}`, kebab-case, verb first, lists end in
  `-list` (`get-account-list`, `create-category`, `set-limit`).
- **Auth**: `Authorization: Bearer <token>`. A `readonly` caller gets HTTP 402 on any `POST`
  outside the middleware's allowlist; `GET` is never restricted.
- **`Idempotency-Key`** (`internal/web/middleware/idempotency.go`): the SPA sends a UUIDv7 on
  every `POST`. A replay answers HTTP 409 with `common.operation_locked` and an additive
  `resourceId`. Absent key = no guard (MCP, other clients).
- **Errors** are rendered in the caller's language when they carry a catalogue code
  (`internal/shared/errs/codes.go`); code-less errors keep literal English.

## Authentication

Detail (revocation, the credentials fence, provider sign-in): `docs/internals/authentication.md`.

- Opaque bearer tokens, stored as `hex(sha256(token))` in `access_tokens`. Kinds: `session`,
  `personal` (PAT), `oauth` (MCP OAuth server). Scopes: `full`, `ingest`, `mcp`, `read`, `app`
  (OAuth only, embedded apps). The `user` feature owns authentication (seam `middleware.TokenAuthenticator`).
- Every write to an existing user row and every credential mint takes the user row lock
  (`Repository.LockRow`) before reading; session and identity inserts are conditional on
  `users.credentials_generation` INSIDE the SQL (`…IfGeneration`).
- `reset-password` and CLI `user:change-password` are the account RECLAIM; `update-password`
  revokes only the OTHER sessions.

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

## Deployment

Image `ghcr.io/econumo/econumo` (`:latest` + `:vX.Y.Z`, releases only; Dockerfile
`deployment/docker/Dockerfile`). Self-hosting: root `docker-compose.yml` + `.env.example`, or
`docs/run-without-docker.md`. The desktop app is `cmd/desktop` (`docs/desktop.md`). Detail:
`docs/internals/publishing-and-deployment.md`.

## Where the detail lives

Internals are `docs/internals/<file>`, specs `docs/superpowers/specs/<file>`, guides `docs/<file>`.
Read the internals file before touching the area.

| Read before touching | Internals | Specs and guides |
| --- | --- | --- |
| Routes, handlers, read-only access, `Idempotency-Key` | `api.md` | `2026-12-06-idempotency-key-creates-design.md` |
| Sessions, tokens, passwords, provider sign-in, reclaim | `authentication.md` | `2026-09-07-oauth-login-design.md`, `oidc-setup.md` |
| Queries, migrations, revisions, sort keys | `database.md` | `2026-08-02-fractional-sort-keys-design.md` |
| Tests, goldens, guards | `testing.md` | |
| Environment variables, rate limits, logging | `configuration.md` | `full.env.example` |
| CLI commands | `cli.md` | |
| Catalogues, error codes, languages | `i18n.md` | `2026-07-15-i18n-design.md` |
| The SPA: config, IndexedDB, offline, app lock, onboarding, CSV import, analytics | `frontend.md` | `2026-10-11-transactions-indexeddb-sync-design.md`, `2026-11-08-offline-writes-design.md` |
| `/mcp`, the OAuth server, scopes, grants | `mcp-oauth-server.md` | `2026-10-03-mcp-oauth-design.md`, `mcp-setup.md` |
| Embedded apps, app notifications, `ECONUMO_APPS*` | `embedded-apps.md` | `2026-11-29-embedded-apps-design.md`, `apps.md` |
| The audit log (Activity page) | `audit-log.md` | |
| Budgets, plans, periods, savings, recurring | `budgets.md` | `2026-10-28-budget-period-start-day-design.md` and the other budget specs |
| Debts | `debts.md` | `2026-11-13-debts-on-elements-design.md` |
| User deletion, inactivity | `user-deletion.md` | `2026-11-26-user-deletion-design.md` |
| Low balance, daily reminder, Telegram, web push | `notifications.md` | `2026-12-04-low-balance-notifications-design.md`, `telegram-setup.md`, `webpush-setup.md` |
| Imports: Apple Wallet, SimpleFIN, bridges, rules | `imports.md` | `2026-08-15-transaction-import-design.md`, `import-bridges.md`, `econumo-bridges.md` (draft) |
| AI prompts, decisions, icons | `ai.md` | `2026-11-28-ai-decisions-design.md` |
| Publishing, releases, image, self-hosting, desktop app | `publishing-and-deployment.md` | `desktop.md`, `run-without-docker.md`, the `publish-release` skill |

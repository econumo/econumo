# Database

Engines, queries (sqlc), migrations and the storage invariants. Related specs:
`2026-08-02-fractional-sort-keys-design.md`, `2027-01-01-apps-and-accounts-order-design.md`,
`2026-10-11-transactions-indexeddb-sync-design.md` (revisions), `2026-12-06-idempotency-key-creates-design.md`.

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
- **Order of accounts and apps** (`internal/account/{order,placement}.go`):
  `accounts_options.sort_key` and `app_placements.sort_key` are ONE key space per user, so
  whatever computes a key counts both kinds as siblings (`orderItems`, `nextKey`); ties sort by
  id. Keys mean something only inside a folder: the order shown is folder position, key, id,
  rows without a folder last. An anchored placement first repairs the mixed list (`repairKeys`):
  one empty or repeated key and it is resequenced, each changed key saved to its own table, so a
  move can rewrite other rows' keys.
  Account rows and `AppView` carry the key as `sortKey` (MCP answers do not): the client merges
  two lists fetched at different moments, whose dense positions would disagree. It is opaque,
  compared bytewise, never computed by a client; `position` stays the index among accounts.
- **`app_placements`**: one row per `(user_id, app_id)`, kept when an official app is uninstalled
  (a reinstall puts it back), gone with the user or the client; `folder_id` is set to NULL when
  its folder goes, but `replace-folder` moves the rows first. `folders.is_apps` marks the folder
  new apps go to, at most one per user (partial unique index), never sent to a client. Only
  `SetAppsFolder` moves it, not a folder's upsert: a stale save must not bring an old mark back.
- **Default account folder** (`account.Service.DefaultFolder`): the first visible folder that is not
  apps-only (marked or holding an app, and no live account); else a hidden "General" that is not
  apps-only, shown again; else a new "General", numbered when the name is taken. Used by
  onboarding's `save-accounts`, the legacy `import-transaction-list` and a blank `folderId` where
  that is accepted (no folder at all, or no account while a folder holds an app or is marked); never
  pick a folder by another rule. To create the account too, use `CreateAccountInDefaultFolder`: a
  refused account then leaves no folder behind.
- **`idempotency_keys`**: one row per `(user_id, idempotency_key)`, owned by
  `internal/infra/idempotency`, purged after 90 days.
- **Currency deletion is always soft** (`currencies.is_deleted`): accounts and transactions
  cascade from the row.
- **`instance_settings`**: instance-wide key/value state, no foreign keys. Today it holds only
  `rates.last_fetch_at`, the last download for today that stored a rate: rates carry the
  provider's publication date (none on weekends, per currency with Frankfurter), so the
  updater cannot judge freshness from `currencies_rates` itself.

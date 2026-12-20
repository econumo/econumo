# Seeded currencies and a rates provider DSN Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Seed the 173 global currencies on every instance (hidden for existing users) and
download rates daily by default from a provider picked by `ECONUMO_CURRENCY_DSN`
(Frankfurter default, ECB, Open Exchange Rates), with an existing
`OPEN_EXCHANGE_RATES_TOKEN` keeping today's behaviour.

**Architecture:** A frozen generated migration (both engines) adds the currencies, their
hidden rows and an `instance_settings` table. `config.Load` resolves the provider, key,
URL and base. `internal/currency/repo` gets a Frankfurter and an ECB loader beside the Open
Exchange Rates one, picked once at wiring. The updater ticks hourly and decides freshness
from `rates.last_fetch_at`. No UI change.

**Tech Stack:** Go (stdlib HTTP, encoding/xml, archive/zip, encoding/csv), sqlc sqlite + pgsql.

**Spec:** `docs/superpowers/specs/2026-12-20-desktop-global-currencies-design.md`

## Global Constraints

- Migration version `20261228000000` in `migrations/sqlite` and `migrations/pgsql` (above
  `20261227000001`, the newest on `main`; recheck before committing, bump if `main` moved).
- Migration stamp `2026-12-20 00:00:00`.
- `.sql` files ASCII only; after query edits run `sqlc generate -f internal/infra/storage/sqlc/sqlc.yaml`; pgsql queries use `$n`.
- Env names: `ECONUMO_CURRENCY_DSN`, `ECONUMO_CURRENCY_BASE`, `OPEN_EXCHANGE_RATES_TOKEN`, `ECONUMO_CURRENCY_UPDATE_INTERVAL` (default now 1, 0 off, max 31).
- Provider names (config): `frankfurter`, `ecb`, `openexchangerates`. Default hosts:
  `api.frankfurter.dev`, `www.ecb.europa.eu`, `openexchangerates.org`.
- `instance_settings` key: `rates.last_fetch_at`, value `YYYY-MM-DD HH:MM:SS` UTC.
- No key in any error string or log record; a DSN parse error never quotes the DSN.
- No SPA change, no new route, no new error code.
- Go: `/usr/local/go/bin/go` (`GOTOOLCHAIN=go1.27.1` if the default is refused).
- Comments only for the non-obvious why.
- Each task ends with a commit whose message ends with
  `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. A server that sets `OPEN_EXCHANGE_RATES_TOKEN`: provider, base, request (`base`,
   `symbols`, `show_alternative=1`) exactly as today, a DSN beside it ignored. Tasks 2, 3.
2. A fresh database whose first Frankfurter answer has a row dated tomorrow: the next tick
   still fetches when due. Task 5.
3. Upgrading a database with a user, a global `GBP` and that user's custom `EUR`: nothing
   of theirs changes, the new globals are hidden for them. Task 1.
4. An instance configured with `ecb://` whose existing users had EUR hidden by the
   migration: EUR, the base, is never reported hidden. Task 6.
5. A transport error whose text contains the Open Exchange Rates App ID: neither the
   returned error nor any log record carries it. Task 3.

---

### Task 1: The seed migration

**Files:**
- Create: `internal/currency/seedgen/main.go` (`package main`), `internal/currency/seedgen/codes.txt`
- Create (generated, committed): `internal/infra/storage/migrations/sqlite/20261228000000.sql`, `internal/infra/storage/migrations/pgsql/20261228000000.sql`
- Test: `internal/infra/storage/migrations/migration_20261228_test.go`, `migration_20261228_pgsql_test.go` (pattern of `migration_20261227_test.go` / `_pgsql_test.go`: `migrate.Run` with the migrations below the version, a fixture, then `runThrough`)

**Interfaces:**
- Produces: table `instance_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at <engine datetime as the other tables> NOT NULL)`; 173 globals.

- [ ] **Step 1: Fill `codes.txt` once**: one line per spec-appendix code,
  `CODE UUIDv7 SYMBOLHEX DIGITS`, sorted by code; ids from `vo.NewId()`, symbol hex of
  `currency.Symbol(code)`, digits `currency.FractionDigits(code)` (a throwaway snippet, not
  kept). Write the generator: reads `codes.txt` only, writes both files (insert-if-absent
  per code, the `CROSS JOIN … WHERE … ON CONFLICT DO NOTHING` hide statement, the
  `instance_settings` table), SQLite symbol `CAST(X'<hex>' AS TEXT)` when non-ASCII else a
  quoted literal, PostgreSQL `U&'\XXXX'` (`\+XXXXXX` above U+FFFF); refuses to overwrite an
  existing file unless `-force`. Run `go run ./internal/currency/seedgen`.
- [ ] **Step 2: Write the tests** (sqlite file; pgsql file skips without `DATABASE_TEST_PGSQL_URL`):
  - `TestMigration20261228_FreshDatabase`: 173 globals, codes equal `codes.txt`; USD keeps
    the id the earlier seed gave it; every global's symbol and digits equal the
    `codes.txt` values and every symbol is valid UTF-8; `EUR` = `€`, `JPY` digits 0, `BTC`
    symbol `BTC`; `instance_settings` exists and is empty.
  - `TestMigration20261228_ExistingData`: before the version insert user A, a global `GBP`
    with its own id, A's custom `EUR` (rate `0.9`); run through: GBP keeps its id, not
    hidden for A; the custom EUR keeps id, owner, rate `0.9`; a new global `EUR` exists and
    is hidden for A; every other new global is hidden for A; user B inserted afterwards has
    no hidden rows.
  - `TestSeedMigration_Files` (no database): both files ASCII; `(code, id)` pairs parsed
    from each file equal `codes.txt`; each hide statement lists exactly those ids; running
    the generator into a temp dir reproduces both files byte for byte.
- [ ] **Step 3: Run** `go test ./internal/infra/storage/migrations/ -run '20261228|SeedMigration'` → PASS; then `go test ./internal/test/apiparity/ ./internal/test/mcpparity/ ./internal/test/wipeguard/`; a golden that lists currencies changes: `UPDATE_GOLDEN=1`, read the diff (only added currencies, hidden ones marked hidden).
- [ ] **Step 4: Commit** `feat(currency): Seed the global currency list`.

### Task 2: Resolve the rates provider in config

**Files:**
- Modify: `internal/config/config.go` (fields, parsing, interval default 1); `internal/config/desktop.go` only if a test shows desktop needs it (it should not: `prepareEnv` clears every `ECONUMO_*` and the token)
- Create: `internal/config/currency_dsn.go`
- Test: `internal/config/currency_dsn_test.go`, existing config tests updated for the interval default

**Interfaces:**
- Produces on `config.Config`:
  ```go
  CurrencyProvider    string // "frankfurter" | "ecb" | "openexchangerates"
  CurrencyProviderURL string // https://<host> (http with ?insecure=true)
  CurrencyAPIKey      string // the Open Exchange Rates App ID; never logged
  CurrencyBase        string // resolved base, 3-4 upper-case letters
  ```
  `OpenExchangeRatesToken` stays (CLI and tests read it).
  `func resolveCurrencyProvider(token, dsn, base string, baseSet bool) (provider, url, key, resolvedBase, warn string, err error)`.

- [ ] **Step 1: Write failing tests**, one per row of the spec's resolution table, plus:
  unset everything → `frankfurter`, `https://api.frankfurter.dev`, `USD`;
  `frankfurter://localhost:8080?insecure=true` → `http://localhost:8080`;
  `openexchangerates://abc@` → default host, key `abc`, base `USD`;
  token set + `ecb://` → openexchangerates, warn mentions `ECONUMO_CURRENCY_DSN`;
  token set + malformed DSN → no error;
  errors (each message must not contain `secretkey`): `ftp://x`, `frankfurter://secretkey@host`,
  `ecb://secretkey@host`, `openexchangerates://host` (no key), `frankfurter://?base=U1`,
  `ecb://?base=USD`, `ecb://` with `ECONUMO_CURRENCY_BASE=GBP`,
  `frankfurter://?base=EUR` with `ECONUMO_CURRENCY_BASE=GBP`, `openexchangerates://secretkey@%zz`;
  base `DOGE` accepted; `ECONUMO_CURRENCY_UPDATE_INTERVAL` unset → 1, `0` → 0, `32` → error;
  `Load` in desktop mode (only `DATABASE_URL`, `PORT`, `ECONUMO_MODE=desktop` set) → frankfurter, USD, interval 1.
- [ ] **Step 2: Run** `go test ./internal/config/` → FAIL.
- [ ] **Step 3: Implement**; the WARN is logged by `config.Load` with the variable name only.
- [ ] **Step 4: Run** `go test ./internal/config/ ./cmd/desktop/` → PASS.
- [ ] **Step 5: Commit** `feat(config): Pick the rates provider from ECONUMO_CURRENCY_DSN`.

### Task 3: Loaders

**Files:**
- Modify: `internal/currency/repo/openexchangerates.go` (error sanitising only; base URL settable)
- Create: `internal/currency/repo/frankfurter.go`, `internal/currency/repo/ecb.go`, `internal/currency/repo/loader.go` (shared HTTP get with size cap, rate formatting and validation, `NewRateLoader`)
- Test: `internal/currency/repo/frankfurter_test.go`, `ecb_test.go`, `openexchangerates_test.go` (extend), with `testdata/` fixtures (a small daily XML, a 90-day XML excerpt, a small zip holding a CSV of a few dates)

**Interfaces:**
- Consumes: Task 2 config fields.
- Produces:
  ```go
  // internal/currency/repo/loader.go
  func NewRateLoader(provider, baseURL, key string, now func() time.Time) (currency.RateLoader, error)
  func NewLoader(token string, now func() time.Time) *Loader // kept for existing callers and tests
  ```
  each loader satisfies `currency.RateLoader` (`Load(ctx, date, base, symbols) ([]model.RateInput, error)`).

- [ ] **Step 1: Write failing tests** against `httptest` servers:
  - Frankfurter: path `/v2/rates`, query `base=USD`, no `quotes`; a past date adds
    `date=YYYY-MM-DD`; the spec's sample answer (`BTC` 2026-12-19, `EUR` 2026-12-21, `GGP`,
    `XAU`) with today 2026-12-20 and symbols `EUR,BTC,XAU` → three rows, `EUR` dated
    2026-12-20 (capped), `BTC` 2026-12-19, `GGP` dropped, `EUR` rate `"0.93381000"`;
    an answer whose `base` is `EUR` → error; `[]` → error; a rate `0.000000001` dropped;
    two `EUR` rows → the newer date wins; a 5 MiB body → error.
  - ECB: today → `/stats/eurofxref/eurofxref-daily.xml`, base `EUR`, units per EUR as
    given; a date 10 days back → `eurofxref-hist-90d.xml`, the fix of that date; a Sunday
    → the Friday fix under Friday's date; a date 200 days back → `eurofxref-hist.zip`, and
    a second call for another old date makes no second request; `1998-12-31` → error;
    `N/A` cells skipped; requested base other than `EUR` → error.
  - Open Exchange Rates: request unchanged (`app_id`, `base=USD`, `symbols`,
    `show_alternative=1`, latest vs historical); a 401 with a body containing the key →
    error text has neither body nor key; a `RoundTripper` failing with an error whose text
    holds the key → error text without it; capture `slog` across these: no record holds
    the key.
  - `NewRateLoader("nope", …)` → error.
- [ ] **Step 2: Run** `go test ./internal/currency/repo/ -run 'Frankfurter|ECB|Loader|OpenExchange'` → FAIL.
- [ ] **Step 3: Implement.** Parse rates with `strconv.ParseFloat`, write
  `FormatFloat(r, 'f', 8, 64)`, drop a result `<= 0`. ECB history parsed into
  `map[date]map[code]string` once per loader (mutex-guarded); only a successful parse is
  cached. Zip caps: 4 MiB compressed, 16 MiB uncompressed.
- [ ] **Step 4: Run** `go test ./internal/currency/...` → PASS.
- [ ] **Step 5: Commit** `feat(currency): Frankfurter and ECB rate loaders`.

### Task 4: Wire the loader and the base

**Files:**
- Modify: `internal/server/services.go:400-420` (loader from `NewRateLoader(cfg.CurrencyProvider, cfg.CurrencyProviderURL, cfg.CurrencyAPIKey, clk.Now)`, updater enabled when `cfg.CurrencyUpdateIntervalDays > 0`, the old "interval without token" WARN removed), `internal/cli/container.go:150` (same loader), `internal/cli/currency_commands.go` (help text: "from the configured provider"); `cmd/desktop/main.go:70-76` unchanged
- Test: `internal/server/rates_wiring_test.go`, an `internal/cli` test for update-rates against a fake provider URL, a `cmd/desktop` test that `ECONUMO_CURRENCY_DSN` is not passed to a terminal command

- [ ] **Step 1: Write failing tests**: a server built with `CurrencyProviderURL` pointing at
  an `httptest` Frankfurter → `Workers.Rates` enabled with interval 1; interval 0 →
  disabled; base `EUR` with provider `ecb` on a migrated database → boot succeeds (EUR now
  exists); `currency:update-rates` with the fake Frankfurter stores rates and prints the
  count.
- [ ] **Step 2: Run** `go test ./internal/server/ ./internal/cli/ ./cmd/desktop/ -run 'Rates|UpdateRates|Env'` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same → PASS.
- [ ] **Step 5: Commit** `feat(currency): Download rates from the configured provider`.

### Task 5: Freshness from the last successful fetch

**Files:**
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/currency_write.sql` (`GetInstanceSetting :one`, `UpsertInstanceSetting :exec`), regenerate; the currency write repo (two methods); `internal/currency/admin.go` (`LastFetchAt`, `MarkFetched`); `internal/currency/rateupdater.go`; `internal/cli/currency_commands.go` (update-rates marks a fetch that stored at least one rate)
- Test: `internal/currency/rateupdater_test.go`, a repo test on both engines

**Interfaces:**
- Produces: `rateStore` becomes
  ```go
  type rateStore interface {
      LastFetchAt(ctx context.Context) (time.Time, bool, error)
      MarkFetched(ctx context.Context, at time.Time) error
      AvailableCodes(ctx context.Context) ([]string, error)
      UpdateRates(ctx context.Context, rates []model.RateInput) (int, error)
  }
  ```
  `StartPolling` ticks every hour (a `tick time.Duration` field, short in tests).

- [ ] **Step 1: Write failing tests** (fake clock, loader, store): no `last_fetch_at` →
  fetches at start and marks; marked 2 h ago, interval 1 day → no fetch; marked 23 h 30 m
  ago → fetch (interval minus one hour); a loader error → no mark, the next tick fetches
  again; `UpdateRates` returning 0 → no mark; repo: `MarkFetched` then `LastFetchAt`
  round-trips on both engines; `currency:update-rates` marks after storing rates.
- [ ] **Step 2: Run** `go test ./internal/currency/... ./internal/cli/ -run 'RateUpdater|Fetch|UpdateRates'` → FAIL.
- [ ] **Step 3: Implement**; keep `LatestRateDate` / `GetLatestRateDate` only if another caller uses it (grep), otherwise delete it and its queries.
- [ ] **Step 4: Run** `go test -race ./internal/currency/...` → PASS.
- [ ] **Step 5: Commit** `feat(currency): Refresh rates by the last successful fetch`.

### Task 6: The base is never hidden

**Files:**
- Modify: `internal/currency/read.go` (`GetCurrencyList`: the configured base's row gets `isHidden = 0`); the `ReadService` constructor if it does not yet know the base
- Test: `internal/currency/read_test.go`

- [ ] **Step 1: Write the failing test**: a hidden row for the base id → the item's
  `IsHidden` is 0; a hidden row for another global → 1.
- [ ] **Step 2: Run** `go test ./internal/currency/ -run CurrencyList` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/currency/... ./internal/test/apiparity/` → PASS.
- [ ] **Step 5: Commit** `fix(currency): Never report the base currency hidden`.

### Task 7: Custom currencies after the seed, docs, final checks

**Files:**
- Test: `internal/server/currency_seed_test.go`
- Modify: `docs/full.env.example`, `docs/internals/configuration.md`, `docs/desktop.md`, `docs/superpowers/specs/2026-12-01-desktop-app-design.md` §1b, `docs/regression-test-plan.md`

- [ ] **Step 1: Write the tests** through the real API on a migrated database: a user's
  custom `EUR` (inserted directly, `user_id` set, rate `0.9`) can be edited and deleted;
  creating a custom `GBP` → field error `code` / `currency.already_exists`; showing the
  global `EUR` through the existing visibility route makes both EURs visible in
  `get-currency-list`.
- [ ] **Step 2: Run** them → PASS (fix code if not).
- [ ] **Step 3: Write the docs** per the spec's Docs, Compatibility and Network sections;
  `full.env.example` shows the DSN forms, the token's precedence, interval default 1 and
  `0` to turn downloads off, and which provider covers what (ECB: 30 currencies).
- [ ] **Step 4: Run** `make go-test` → PASS, and `go test -race ./internal/currency/...`.
- [ ] **Step 5: Smoke test**: build, run `ECONUMO_MODE=desktop` on a fresh database with
  network, wait for the first fetch, check `get-currency-rate-list` has today's Frankfurter
  rates and a EUR account shows a converted USD total. Keep the output for the demo.
- [ ] **Step 6: Commit** `docs(currency): Document the rates providers`.

# Desktop currencies and downloaded rates Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Seed 173 global currencies on every instance (hidden for existing users), and let
the desktop app download rates with the user's own Open Exchange Rates App ID entered in
Settings › Currencies.

**Architecture:** A frozen SQL migration (both engines) adds the currencies, their hidden
rows and an `instance_settings` table. A `DesktopRates` service in `internal/currency` owns
the App ID and an hourly schedule and reuses the OXR `Loader` (now token-per-call, typed
and sanitised errors). Three desktop-only routes reach it through a port in
`internal/desktop`. The SPA gets a desktop variant of the Currencies page.

**Tech Stack:** Go (stdlib HTTP, sqlc sqlite + pgsql), React 19 + TanStack Query, vitest.

**Spec:** `docs/superpowers/specs/2026-12-20-desktop-global-currencies-design.md`

## Global Constraints

- Migration version `20261228000000` in both `migrations/sqlite` and `migrations/pgsql`
  (above `20261227000001`, the newest on `main`; check again before committing and bump
  if `main` moved).
- Fixed migration stamp `2026-12-20 00:00:00` for `created_at` of every inserted row.
- `.sql` files ASCII only; `sqlc generate -f internal/infra/storage/sqlc/sqlc.yaml` after
  query edits; same queries for both engines (pgsql uses `$1..$n`).
- Routes: `GET /api/v1/desktop/get-rates-settings`, `POST /api/v1/desktop/set-rates-token`,
  `POST /api/v1/desktop/remove-rates-token`; mounted only in desktop mode with
  `keyed(authMw(...))`; `denied` in `middleware.AppAccessRoutes`.
- New error codes: `CodeCurrencyRatesTokenRejected = "currency.rates_token_rejected"`,
  `CodeCurrencyRatesUnreachable = "currency.rates_unreachable"`, field `token`.
- New env var `ECONUMO_RATE_LIMIT_RATES_TOKEN` (default 5), scope `"rates-token"`,
  documented in `docs/full.env.example`.
- `instance_settings` keys: `openexchangerates.token`, `openexchangerates.last_fetch_at`,
  `openexchangerates.last_error` (`rejected` | `unreachable` | `""`).
- The App ID never appears in a response, an error string or a log line.
- Every SPA change is behind `isDesktop()`. New strings in all 11 `locales/*.json` (en
  reference; registers: de Sie, nl u, fr vous, pt European).
- Go: `/usr/local/go/bin/go`, `GOTOOLCHAIN=go1.27.1` if the default is refused.
- Comments only for the non-obvious why; swag blocks on new handlers.
- Commit after each task, messages ending with
  `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. A desktop user who already owns a custom EUR: after the migration they must still see
   one EUR (their custom) in every picker, and onboarding must not swap it. Tests in Task 7.
2. A fresh desktop database with no rate rows: USD is locked in Settings (base id from
   `get-rates-settings`). Test in Task 7.
3. Remove pressed while a slow save is in flight: no App ID may remain stored. Test in Task 3.
4. A provider error body or transport error that contains the App ID: nothing with it is
   returned or logged. Test in Task 2.
5. Upgrading a server whose users already exist: no new currency appears in their pickers.
   Test in Task 1.

---

### Task 1: The seed migration

**Files:**
- Create: `internal/currency/seedgen/main.go` (`package main`), `internal/currency/seedgen/codes.txt` (the 173 codes from the spec appendix, one per line)
- Create: `internal/infra/storage/migrations/sqlite/20261228000000.sql`, `internal/infra/storage/migrations/pgsql/20261228000000.sql` (generated, then committed)
- Test: `internal/infra/storage/migrations/seed_currencies_test.go`

**Interfaces:**
- Produces: table `instance_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at <engine datetime> NOT NULL)`; 173 global currencies.

- [ ] **Step 1: Write the generator.** It reads `codes.txt`, gives each code a UUIDv7
  (`vo.NewId`, generated once; the ids then live in the committed SQL), symbol
  `currency.Symbol(code)`, digits `currency.FractionDigits(code)`, and writes both files
  in the three steps of the spec (insert-if-absent, hide for existing users by id + stamp,
  create `instance_settings`). Non-ASCII symbol bytes: SQLite `CAST(X'<hex>' AS TEXT)`,
  PostgreSQL `U&'\<4 hex>'` (or `\+<6 hex>` above U+FFFF). Run it:
  `go run ./internal/currency/seedgen`.
- [ ] **Step 2: Write failing tests** (through `dbtest`, both engines):
  `TestSeedCurrencies_FreshDatabase` (after migrations: 173 globals whose codes equal
  `codes.txt`; USD keeps the id the earlier seed gave it; `EUR` symbol `€`, `JPY` digits 0,
  `BTC` symbol `BTC`), `TestSeedCurrencies_ExistingUsersHidden` (run migrations up to the
  previous version, insert a user and a global `EUR` with its own id, run the rest: EUR keeps
  its id and is not hidden; every other new code is hidden for that user; a user created
  afterwards has none hidden), `TestSeedCurrencies_ASCII` (the two files are ASCII).
  Use the migration runner's "up to version" entry point if one exists; otherwise apply
  the files directly in the test.
- [ ] **Step 3: Run** `go test ./internal/infra/storage/migrations/ -run SeedCurrencies` → PASS
  (sqlite; also `DBTEST_ENGINE=pgsql` when `DATABASE_TEST_PGSQL_URL` is set). Run
  `go test ./internal/test/wipeguard/ ./internal/test/apiparity/` → PASS (goldens that list
  currencies may change: `UPDATE_GOLDEN=1`, then read the diff).
- [ ] **Step 4: Commit** `feat(currency): Seed the global currency list`.

### Task 2: Loader with a per-call App ID and safe errors

**Files:**
- Modify: `internal/currency/repo/openexchangerates.go`, `internal/currency/rateupdater.go` (the `RateLoader` interface), `internal/server/services.go` (server passes its token)
- Test: `internal/currency/repo/openexchangerates_test.go`, `internal/currency/rateupdater_test.go`

**Interfaces:**
- Produces: `type RateLoader interface { Load(ctx context.Context, token string, date time.Time, base string, symbols []string) ([]model.RateInput, error) }`;
  `type ProviderError struct{ Status int }` with `Error() string` (`"open exchange rates answered <status>"`), in `internal/currency` so the service can `errors.As` it;
  `NewLoader(now func() time.Time) *Loader`; `NewRateUpdater(enabled bool, intervalDays int, base, token string, loader RateLoader, svc rateStore, clock port.Clock)`.

- [ ] **Step 1: Write failing tests** against an `httptest` server:
  `TestLoader_NoBaseParamForUSD` (query has no `base`, has `symbols`, `app_id`);
  `TestLoader_ProviderError` (401 with a body containing the App ID → `errors.As` gives
  `ProviderError{401}`, error string has no App ID); `TestLoader_TransportErrorHidesToken`
  (closed server → error string has no App ID); `TestLoader_RejectsBadResponse` (timestamp
  0, base other than requested, empty rates, a rate ≤ 0 → error);
  `TestRateUpdater_PassesToken`.
- [ ] **Step 2: Run** `go test ./internal/currency/... -run 'Loader_|RateUpdater_'` → FAIL.
- [ ] **Step 3: Implement.** Transport errors: return
  `fmt.Errorf("open exchange rates request failed: %w", unwrapURLError(err))` where the
  `*url.Error` is replaced by its inner `Err`. Keep the existing debug line.
- [ ] **Step 4: Run** `go test ./internal/currency/... ./internal/cli/...` → PASS.
- [ ] **Step 5: Commit** `refactor(currency): Pass the rates App ID per call and keep it out of errors`.

### Task 3: DesktopRates service and its store

**Files:**
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/currency_write.sql` (queries `GetInstanceSetting`, `UpsertInstanceSetting`, `DeleteInstanceSetting`, `GetLatestRateDateForBase`), regenerate
- Create: `internal/currency/repo/settings.go` (repo, engine-adapter pattern like `manage.go`)
- Create: `internal/currency/desktoprates.go`
- Modify: `internal/shared/errs/codes.go` (two codes)
- Test: `internal/currency/desktoprates_test.go` (fakes), `internal/currency/repo/settings_integration_test.go`

**Interfaces:**
- Consumes: Task 2 `RateLoader`, `ProviderError`; `WriteService.AvailableCodes`, `UpdateRates`; `port.TxRunner`, `port.Clock`.
- Produces:
  ```go
  type RatesSettingsStore interface {
      Get(ctx context.Context, key string) (string, bool, error)
      Set(ctx context.Context, key, value string, now time.Time) error
      Delete(ctx context.Context, key string) error
      LatestRateDate(ctx context.Context, baseID string) (time.Time, bool, error)
  }
  type RatesSettings struct { TokenSet bool; LatestRateDate *string; LastError string; BaseCurrencyId string } // model, json: tokenSet, latestRateDate, lastError, baseCurrencyId
  func NewDesktopRates(store RatesSettingsStore, loader RateLoader, rates rateStore, tx port.TxRunner, clock port.Clock, base model.BaseCurrency) *DesktopRates
  func (d *DesktopRates) Settings(ctx context.Context) (*model.RatesSettings, error)
  func (d *DesktopRates) SetToken(ctx context.Context, token string) (*model.RatesSettings, error)
  func (d *DesktopRates) RemoveToken(ctx context.Context) (*model.RatesSettings, error)
  func (d *DesktopRates) StartPolling(ctx context.Context) // hourly, plus once at start
  ```

- [ ] **Step 1: Write failing tests**
  - `TestDesktopRates_SetToken_Success`: loader returns 2 rates → token stored, `last_fetch_at`
    = now, `last_error` empty, result `TokenSet` true and `LatestRateDate` set.
  - `TestDesktopRates_SetToken_Rejected`: loader returns `ProviderError{401}` → field error
    `token` / `CodeCurrencyRatesTokenRejected`; nothing stored, no rates written.
  - `TestDesktopRates_SetToken_Unreachable`: other error or `UpdateRates` wrote 0 →
    `CodeCurrencyRatesUnreachable`; nothing stored.
  - `TestDesktopRates_SetToken_Validation`: `""`, 129 chars, non-printable → validation error on `token`.
  - `TestDesktopRates_RemoveDuringSave`: loader blocks until released; start SetToken, call
    RemoveToken from another goroutine, release → after both, no token stored.
  - `TestDesktopRates_Tick`: no token → loader not called; `last_fetch_at` 2 h ago → not
    called; 21 h ago → called with the stored token; a failure writes `last_error`.
  - `TestDesktopRates_SettingsNeverReturnsToken`: JSON of `Settings` has no token value.
  - Repo: `TestSettingsRepo_RoundTrip` on both engines.
- [ ] **Step 2: Run** `go test ./internal/currency/... -run 'DesktopRates|SettingsRepo'` → FAIL.
- [ ] **Step 3: Implement.** One `sync.Mutex` held by SetToken, RemoveToken and the tick
  for their whole run; HTTP fetch outside `tx.WithTx`, rate upsert + settings writes inside
  it. `LatestRateDate` reads the newest rate whose base is `base.ID`.
- [ ] **Step 4: Run** `go test ./internal/currency/...` → PASS.
- [ ] **Step 5: Commit** `feat(currency): Download rates with a stored App ID on the desktop`.

### Task 4: Desktop config, routes and wiring

**Files:**
- Modify: `internal/config/desktop.go` (`CurrencyBase = "USD"`, `OpenExchangeRatesToken = ""`, `CurrencyUpdateIntervalDays = 0`), `internal/config/config.go` (`RateLimitRatesToken`, env `ECONUMO_RATE_LIMIT_RATES_TOKEN`, default 5)
- Modify: `internal/desktop/ports.go` (`Rates` interface: `Settings`, `SetToken`, `RemoveToken` as Task 3), `internal/desktop/api/handlers.go`, `internal/desktop/api/routes.go`
- Create: `internal/server/glue_desktop_rates.go` (adapter; applies the limiter with scope `"rates-token"` keyed by user id before `SetToken`)
- Modify: `internal/server/services.go` (build `DesktopRates` in desktop mode, register the scope, pass to handlers), `internal/server/server.go` (start `DesktopRates.StartPolling` in desktop mode where `Rates.StartPolling` starts)
- Modify: `internal/web/middleware/appaccess.go` (3 × `denied`)
- Modify: `docs/full.env.example`; regenerate swagger (`make swagger`)
- Test: `internal/server/desktop_rates_test.go`, `internal/config/desktop_test.go`

**Interfaces:**
- Consumes: Task 3.
- Produces: `model.SetRatesTokenRequest{Token string \`json:"token"\`}` with `Validate()`; handlers `GetRatesSettings` (`endpoint.HandleNoBody`), `SetRatesToken`, `RemoveRatesToken` (`endpoint.Handle`). `NewHandlers(profiles desktop.Profiles, rates desktop.Rates)`.

- [ ] **Step 1: Write failing tests** with the helpers in `desktop_profiles_test.go`
  (inject a fake `RateLoader` through the server's test seams; add a seam if none fits):
  not mounted in server mode (404 ×3); no key / key without bearer / bearer without key →
  401; fake loader 401 → 400 `currency.rates_token_rejected` and `get-rates-settings` says
  `tokenSet: false`; success → `tokenSet: true`, `latestRateDate` set, rates visible in
  `get-currency-rate-list`, response body never contains the token; remove → `tokenSet:
  false`; 6th set within the window → 429; read-only caller → 402 on the POSTs;
  `ApplyDesktopMode` overrides `ECONUMO_CURRENCY_BASE=EUR` and a token in the environment.
- [ ] **Step 2: Run** `go test ./internal/server/ ./internal/config/ -run 'DesktopRates|DesktopMode'` → FAIL.
- [ ] **Step 3: Implement**, then `make swagger`.
- [ ] **Step 4: Run** `go test ./internal/server/ ./internal/desktop/... ./internal/web/... ./internal/config/ ./internal/test/apiparity/ ./internal/test/archtest/` and `make go-lint` → PASS.
- [ ] **Step 5: Commit** `feat(desktop): Add routes to set the rates App ID`.

### Task 5: SPA data layer

**Files:**
- Modify: `web/src/api/desktop.ts` (`getRatesSettings`, `setRatesToken(token)`, `removeRatesToken()`, with the key header), its DTO types
- Modify: `web/src/app/queryKeys.ts` (`ratesSettings: ['ratesSettings']`)
- Modify: `web/src/features/currencies/queries.ts` (`useRatesSettings` with `enabled: isDesktop()`, `refetchInterval: 15 * 60_000`; `useSetRatesToken`; `useRemoveRatesToken`; `useInvalidateOnNewRates()` that invalidates `currencyRates`, `budget`, `budgetPlan`, `reportFlow`, `reportNetWorth` when `latestRateDate` changes)
- Modify: `web/src/lib/metrics.ts` (`RATES_TOKEN_SET: 'appRatesTokenSet'`, `RATES_TOKEN_REMOVE: 'appRatesTokenRemove'`)
- Modify: `web/src/features/currencies/selectable.ts` (desktop: drop a `global` whose code equals an `own` live custom's code, in both functions)
- Test: `web/src/api/desktop.test.ts`, `web/src/features/currencies/selectable.test.ts`, `web/src/features/currencies/queries.test.tsx`

- [ ] **Step 1: Write failing tests**: API calls send the key header and right paths; the
  hooks track the metrics; `useInvalidateOnNewRates` invalidates the listed keys on a date
  change and not on the first load; `selectableCurrencies`/`usableCurrencies` on desktop hide
  global `EUR` when an own live custom `EUR` exists, keep it when the custom is deleted, and
  keep both in server mode.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/api/desktop.test.ts src/features/currencies` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the tests and `pnpm vitest run src/lib/metrics-coverage.test.ts` → PASS.
- [ ] **Step 5: Commit** `feat(currencies): Desktop rates settings queries`.

### Task 6: Desktop Currencies page

**Files:**
- Create: `web/src/features/currencies/RatesCard.tsx`
- Modify: `web/src/features/currencies/CurrenciesPage.tsx` (on desktop: no create button, rates card above the list, desktop info note, base id from `useRatesSettings().data.baseCurrencyId` when present, "My currencies" section only with live own customs plus the note on typed rates; call `useInvalidateOnNewRates()`)
- Modify: `locales/*.json` (keys under `classifications.currencies.desktop.*`, errors `currency.rates_token_rejected` / `currency.rates_unreachable` under `errors`)
- Test: `web/src/features/currencies/CurrenciesPage.test.tsx`, `web/src/features/currencies/RatesCard.test.tsx`

- [ ] **Step 1: Write failing tests** (desktop mode): no "Create currency"; card without App
  ID shows the sign-up link (`https://openexchangerates.org/signup/free`), input and Save,
  plus the "not converted correctly" line only when 2+ enabled currencies are in use; Save
  calls `setRatesToken`, shows a spinner, shows the server's field error under the input;
  with App ID: last update date, Remove calls `removeRatesToken`, `lastError` texts for
  `rejected` and `unreachable`; USD switch locked with an empty rate list; "My currencies"
  hidden without live customs; server mode renders today's page (existing tests stay green).
- [ ] **Step 2: Run** `pnpm vitest run src/features/currencies` → FAIL.
- [ ] **Step 3: Implement**; writes read `useOnline`; the input is `type="password"` with
  `autoComplete="off"`.
- [ ] **Step 4: Run** `pnpm vitest run` (i18n, metrics, offline guards included), `pnpm lint`, `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat(currencies): Exchange rates card on the desktop Currencies page`.

### Task 7: Same-code safety, docs and the end-to-end check

**Files:**
- Test: `internal/server/desktop_rates_test.go` (add), `web/src/features/onboarding/AccountsStep.test.tsx` (add)
- Modify: `docs/desktop.md`, `docs/superpowers/specs/2026-12-01-desktop-app-design.md` §1b, `docs/regression-test-plan.md`

- [ ] **Step 1: Write the tests**: server — a profile with a custom `EUR` and the seeded
  global `EUR` hidden: `get-currency-list` lists both, `user/update-currency` with the
  custom's id keeps the custom; SPA — onboarding on desktop with an own custom `EUR` offers
  one EUR (the custom) and saving keeps its id; Settings on desktop with no rates locks USD.
- [ ] **Step 2: Run** them → PASS (fix the code if not).
- [ ] **Step 3: Write the docs** per the spec's Docs section.
- [ ] **Step 4: Run** `make go-test` → PASS.
- [ ] **Step 5: Commit** `docs(desktop): Document currencies and downloaded rates`.

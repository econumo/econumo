# Desktop world currencies Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** In desktop mode, users add currencies from a hard-coded ISO list (onboarding and
Settings), shared by every profile, with an optional fixed rate per currency.

**Architecture:** Three desktop-only routes in `internal/desktop/api` call a `Currencies`
port, which a glue adapter in `internal/server` maps onto the currency feature's
`ManageService`. Global rows reuse `currencies.rate` for a fixed rate, which now beats a
dated rate in both the converter and the rate list. The SPA adds one shared picker sheet
used by onboarding and a desktop variant of the Currencies page.

**Tech Stack:** Go (stdlib HTTP, sqlc for sqlite and pgsql), React 19 + TanStack Query,
vitest.

**Spec:** `docs/superpowers/specs/2026-12-20-desktop-global-currencies-design.md`

## Global Constraints

- Routes: `GET /api/v1/desktop/get-currency-catalog`, `POST /api/v1/desktop/add-currency`,
  `POST /api/v1/desktop/set-currency-rate`; mounted only when `cfg.Desktop()`; wrapped
  `keyed(authMw(...))`; `denied` in `middleware.AppAccessRoutes`. No MCP tool.
- Error codes reused, no new ones: unknown code → field `code`, `errs.CodeCurrencyNotAvailable`;
  caller owns a live custom with the code → field `code`, `errs.CodeCurrencyAlreadyExists`;
  rate on the base → `errs.CodeCurrencyBaseImmutable`; custom id on set-rate → `errs.NewAccessDenied("")`;
  bad rate → `validateRate` (existing).
- Rates are stored and entered "X per 1 base unit"; the SPA does no rate arithmetic.
- Every SPA change is behind `isDesktop()`; server builds keep today's screens.
- `.sql` files ASCII only; run `sqlc generate` (config `internal/infra/storage/sqlc/sqlc.yaml`)
  after query edits; both engines get the same queries.
- Go via `/usr/local/go/bin/go` with `GOTOOLCHAIN=go1.27.1` if the default is refused.
- New user-facing strings in all 11 `locales/*.json` (en is the reference; check each
  catalogue's register before writing: de Sie, nl u, fr vous, pt European).
- Comments only for non-obvious why; swag `// @…` blocks on new handlers.
- Commit after each task; messages end with
  `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. A profile that owns a custom EUR while another profile adds global EUR: the owner must
   see one EUR (their custom) in every picker and list. Test in Task 6 and Task 8.
2. Fresh database with no rate rows: the base currency is still known (from the catalogue
   response) so the base row is locked and gets no rate action. Test in Task 8.
3. Double click / retry on "Add": two `add-currency` calls return the same id, one row.
   Test in Task 3 (service, both engines) and Task 6 (sheet ignores a second pick while pending).
4. A hidden existing global (including a non-catalogue historic code) picked in the sheet
   is shown with `show-currency`, never sent to `add-currency`. Test in Task 6.
5. Clearing a fixed rate when a dated row exists returns the dated rate, not "no rate".
   Test in Task 4.

---

### Task 1: The catalogue

**Files:**
- Create: `internal/currency/catalog.go`
- Test: `internal/currency/catalog_test.go`

**Interfaces:**
- Produces: `func CatalogCodes() []string` (sorted copy), `func InCatalog(code string) bool`
  (expects an upper-case code).

- [ ] **Step 1: Write the failing tests**

`TestCatalog_Wellformed`: every code matches `^[A-Z]{3}$`, no duplicates, sorted, and
`currencyNames[code]`, `currencySymbols[code]` exist (the ICU maps in `names.go`; a code
missing there fails with its name). `TestCatalog_ExpectedSet`: `CatalogCodes()` equals a
literal expected slice in the test (the reviewed set, so an edit to the list shows up as a
test diff). `TestCatalog_Excludes`: none of `XAU XAG XPT XPD XDR XSU XUA XTS XXX XBA XBB
XBC XBD BOV CHE CHW CLF COU MXV USN UYI UYW` and no historic code (`DEM`, `FRF`, `HRK`,
`SLL`, `ZWL`, `VEF`, `MRO`, `STD`) is in it; `XAF XOF XPF XCD` are.

- [ ] **Step 2: Run** `go test ./internal/currency/ -run TestCatalog` → FAIL (undefined).

- [ ] **Step 3: Implement** `catalogCodes` from ISO 4217 List One (fetch the current list
  from the SIX maintenance agency page, `https://www.six-group.com/en/products-services/financial-information/data-standards.html`,
  List One XML; if unreachable, use your knowledge of the list as of 2026 and say so in the
  file comment). Header comment names the source and the date taken. Active codes only,
  minus the exclusions above. If a needed code has no ICU entry in `names.go` (e.g. `XCG`,
  `ZWG`), drop it from the list and note it in the comment rather than editing the
  generated file.

- [ ] **Step 4: Run** the tests → PASS.

- [ ] **Step 5: Commit** `feat(currency): Add the ISO currency list the desktop app offers`.

### Task 2: Storage queries

**Files:**
- Modify: `internal/infra/storage/sqlc/query/sqlite/currency_write.sql`,
  `internal/infra/storage/sqlc/query/pgsql/currency_write.sql`, generated `gen/sqlite`, `gen/pgsql`
- Modify: `internal/currency/repo/manage.go` (querier interface, both adapters, methods)
- Modify: `internal/currency/manage.go` (`ManageModel` interface)
- Test: `internal/currency/repo/manage_integration_test.go`

**Interfaces:**
- Produces on `ManageModel` / `*currencyrepo.ManageRepo`:
  - `InsertGlobalCurrencyIfAbsent(ctx, c model.CurrencyRecord) error` — insert with
    `ON CONFLICT (code) WHERE user_id IS NULL DO NOTHING`;
  - `GetGlobalCurrencyByCode(ctx, code string) (model.CurrencyRecord, error)` — `errs.NotFound` when absent;
  - `SetCurrencyRate(ctx, id string, rate *string) error` — `UPDATE currencies SET rate = ? WHERE id = ? AND user_id IS NULL`;
  - `ListGlobalCurrencies(ctx) ([]model.CurrencyRecord, error)` — live globals (id, code, rate).
- `ListUsedGlobalCurrencyCodes` gains `AND c.rate IS NULL` (both engines).

- [ ] **Step 1: Write failing integration tests** (through `dbtest.New(t)`):
  `TestManageRepo_InsertGlobalIfAbsent` (second insert of `EUR` is a no-op; one row; a
  custom `EUR` of some user does not conflict), `TestManageRepo_SetCurrencyRate` (set,
  read back via `GetCurrencyRecord`, set `nil` clears; a custom id is untouched),
  `TestWriteRepo_UsedCodesSkipFixedRate` (a used global with a rate is not listed).
- [ ] **Step 2: Run** `go test ./internal/currency/repo/ -run 'InsertGlobalIfAbsent|SetCurrencyRate|UsedCodesSkipFixedRate'` → FAIL.
- [ ] **Step 3: Write the queries** in both engines (ASCII, `;` at the end of the last line),
  `sqlc generate`, then the querier methods and adapters following the existing
  `InsertUserCurrency` pattern.
- [ ] **Step 4: Run** the tests with `DBTEST_ENGINE=sqlite` and, if
  `DATABASE_TEST_PGSQL_URL` is set, `DBTEST_ENGINE=pgsql` → PASS.
- [ ] **Step 5: Commit** `feat(currency): Add queries for shared currencies and their rates`.

### Task 3: Use cases

**Files:**
- Create: `internal/currency/desktop.go`
- Modify: `internal/model/currency_dto.go`
- Test: `internal/currency/desktop_test.go` (fake `ManageModel`), plus one engine test in
  `internal/currency/repo/manage_integration_test.go` for concurrent adds

**Interfaces:**
- Consumes: Task 1 `InCatalog`, `CatalogCodes`; Task 2 repo methods; existing
  `DisplayName`, `Symbol`, `FractionDigits`, `validateRate`, `s.base`.
- Produces (model):
  ```go
  type CurrencyCatalogItem struct { Code, Name, Symbol string; FractionDigits int; CurrencyId *string; Rate *string } // json: code,name,symbol,fractionDigits,currencyId,rate
  type GetCurrencyCatalogResult struct { BaseCurrencyId string `json:"baseCurrencyId"`; Items []CurrencyCatalogItem `json:"items"` }
  type AddCurrencyRequest struct { Code string `json:"code"` }        // Validate(): non-empty
  type AddCurrencyResult struct { Item CurrencyListItem `json:"item"` }
  type SetCurrencyRateRequest struct { Id string `json:"id"`; Rate *string `json:"rate"` } // Validate(): id is a UUID
  type SetCurrencyRateResult struct{}
  ```
- Produces (service):
  - `func (s *ManageService) CurrencyCatalog(ctx, userID vo.Id) (*model.GetCurrencyCatalogResult, error)`
  - `func (s *ManageService) AddGlobalCurrency(ctx, userID vo.Id, req model.AddCurrencyRequest) (*model.AddCurrencyResult, error)`
  - `func (s *ManageService) SetGlobalCurrencyRate(ctx, userID vo.Id, req model.SetCurrencyRateRequest) (*model.SetCurrencyRateResult, error)`

- [ ] **Step 1: Write failing tests**
  - `TestAddGlobalCurrency_Creates`: `{code:"eur"}` → one insert with code `EUR`, name
    `DisplayName("EUR")`, symbol `Symbol("EUR")`, digits `FractionDigits("EUR")`, rate nil;
    result item scope `global`, isHidden 0.
  - `TestAddGlobalCurrency_Existing`: global exists → no new row, same id returned.
  - `TestAddGlobalCurrency_NotInCatalog`: `DEM` → field error `code` / `CodeCurrencyNotAvailable`.
  - `TestAddGlobalCurrency_OwnCustom`: caller owns live custom `EUR` → field error `code` /
    `CodeCurrencyAlreadyExists`; another user's custom `EUR` → succeeds.
  - `TestSetGlobalCurrencyRate`: `"0.92"` on a global → stored; `nil` → cleared; custom id →
    AccessDenied; base id → `CodeCurrencyBaseImmutable`; `"0"` → `CodeCurrencyRateInvalid`.
  - `TestCurrencyCatalog`: `BaseCurrencyId == base.ID`; EUR with a global row carries its id
    and fixed rate, GBP without one has nil id; items sorted by code.
  - Engine test `TestAddGlobalCurrency_Concurrent`: 8 goroutines add `JPY` → all return the
    same id, one row (both engines).
- [ ] **Step 2: Run** `go test ./internal/currency/ -run 'GlobalCurrency|CurrencyCatalog'` → FAIL.
- [ ] **Step 3: Implement** in `desktop.go`. `AddGlobalCurrency`: upper-case, `InCatalog`,
  own-custom check (`OwnerCodeExists`), then inside `s.tx.WithTx`:
  `InsertGlobalCurrencyIfAbsent` + `GetGlobalCurrencyByCode`. Build the item with the read
  side's naming (`DisplayName` fallback, as `read.go:currencyName`). `SetGlobalCurrencyRate`:
  `GetCurrencyRecord`; custom → AccessDenied; `id == s.base.ID` → base immutable;
  non-nil rate → `validateRate`; `SetCurrencyRate`.
- [ ] **Step 4: Run** the tests → PASS.
- [ ] **Step 5: Commit** `feat(currency): Add, list and rate shared currencies for the desktop`.

### Task 4: Fixed rate beats a dated rate

**Files:**
- Modify: `internal/currency/read.go` (`rateList`)
- Modify: `internal/currency/repo/convertor_provider.go` (`withFixedRates`)
- Test: `internal/currency/read_test.go` or the existing `read_history_test.go`;
  `internal/currency/repo/convertor_provider_test.go`

**Interfaces:** none new.

- [ ] **Step 1: Write failing tests**
  - `TestRateList_GlobalFixedRateServed`: visible global with `Rate "0.9"` and no dated row →
    one item rate `0.9`.
  - `TestRateList_FixedRateReplacesDated`: global with dated `0.8` and fixed `0.9` → exactly
    one item for it, rate `0.9`; ranged history the same, dated `from`.
  - `TestRateList_ClearedFixedRateShowsDated`: fixed nil, dated `0.8` → `0.8`.
  - `TestWithFixedRates_Replaces`: AVG row `0.8` and fixed `0.9` for the same id →
    `AverageRates` and `StoredRates` return one entry `0.9`.
- [ ] **Step 2: Run** `go test ./internal/currency/... -run 'RateList_|WithFixedRates'` → FAIL.
- [ ] **Step 3: Implement**: in `rateList`, drop the `v.UserID == nil` skip and skip dated
  rows whose currency has a fixed rate among `visible`; in `withFixedRates`, build the fixed
  map first and omit AVG rows whose id is in it.
- [ ] **Step 4: Run** `go test ./internal/currency/...` → PASS (existing tests stay green).
- [ ] **Step 5: Commit** `feat(currency): Let a currency's fixed rate win over a published one`.

### Task 5: Desktop routes

**Files:**
- Modify: `internal/desktop/ports.go` (add `Currencies` interface), `internal/desktop/api/handlers.go`
  (new `Handlers` field + 3 handlers), `internal/desktop/api/routes.go`
- Create: `internal/server/glue_desktop_currencies.go`
- Modify: `internal/server/services.go` (pass the adapter to `handlerdesktop.NewHandlers`)
- Modify: `internal/web/middleware/appaccess.go` (3 entries, `denied`)
- Regenerate: swagger (`make swagger`)
- Test: `internal/server/desktop_currencies_test.go`

**Interfaces:**
- Consumes: Task 3 service methods and DTOs.
- Produces: `desktop.Currencies` with `CurrencyCatalog`, `AddCurrency`, `SetCurrencyRate`
  (same signatures as Task 3 minus the `Global` naming); `NewHandlers(profiles desktop.Profiles, currencies desktop.Currencies)`.
  Handlers: GET via `endpoint.HandleNoBody`-style require-user call, POSTs via `endpoint.Handle`.

- [ ] **Step 1: Write failing tests** using the helpers in `desktop_profiles_test.go`
  (`desktopServerDB`, `desktopCall`):
  `TestDesktopCurrencies_NotMountedInServerMode` (404 each),
  `TestDesktopCurrencies_NeedKeyAndBearer` (no key 401, key without bearer 401, bearer
  without key 401), `TestDesktopCurrencies_Flow` (catalogue lists `EUR` with null id and a
  `baseCurrencyId`; add `EUR` → 200 with item; catalogue now has its id; set rate `0.92` →
  `get-currency-rate-list` carries it), `TestDesktopCurrencies_ReadonlyRefused` (402 on the
  POSTs), `TestDesktopCurrencies_TwoProfilesCustomCode` (profile A custom `EUR`; A's add →
  400 `currency.already_exists`; B's add → 200).
  Plus `appaccess_test.go`'s guard passes with the new routes classified.
- [ ] **Step 2: Run** `go test ./internal/server/ -run DesktopCurrencies` → FAIL.
- [ ] **Step 3: Implement** port, adapter (glue only forwards), handlers with swag blocks
  (`@Tags Desktop`, key header param), routes, appaccess entries; `make swagger`.
- [ ] **Step 4: Run** `go test ./internal/server/ ./internal/desktop/... ./internal/web/... ./internal/test/apiparity/ ./internal/test/archtest/` → PASS; `make go-lint` → clean.
- [ ] **Step 5: Commit** `feat(desktop): Add routes to add currencies and set their rates`.

### Task 6: SPA data layer and the shared sheet

**Files:**
- Modify: `web/src/api/desktop.ts` (`getCurrencyCatalog`, `addCurrency(code)`, `setCurrencyRate(id, rate|null)`, all with the key header), types in the existing desktop types file
- Modify: `web/src/features/currencies/queries.ts` (`useCurrencyCatalog`, `useAddCurrency`, `useSetCurrencyRate`; shared `invalidateConverted(queryClient)` also used by `useUpdateCurrency`)
- Modify: `web/src/lib/metrics.ts` (`CURRENCY_ADD: 'appCurrencyAdd'`, `CURRENCY_RATE_SET: 'appCurrencyRateSet'`)
- Create: `web/src/features/currencies/WorldCurrencySheet.tsx`, `web/src/features/currencies/desktopCurrencies.ts`
- Test: `web/src/api/desktop.test.ts`, `web/src/features/currencies/WorldCurrencySheet.test.tsx`, `web/src/features/currencies/desktopCurrencies.test.ts`

**Interfaces:**
- Produces:
  - `useCurrencyCatalog()` → query (`enabled: isDesktop()`), key `queryKeys.currencyCatalog`.
  - `useAddCurrency()` mutation `(vars: {code: string; source: 'onboarding' | 'settings'}) => Promise<CurrencyListItemDto>`; on success tracks `CURRENCY_ADD` with `{source}`, awaits `queryClient.refetchQueries({queryKey: queryKeys.currencies})`, invalidates the catalogue.
  - `useSetCurrencyRate()` mutation `({id, rate}: {id: Id; rate: string | null})`; tracks `CURRENCY_RATE_SET`; calls `invalidateConverted`.
  - `invalidateConverted(qc)`: invalidates `queryKeys.currencies`, `currencyRates`, `currencyCatalog`, and the budget and report key prefixes.
  - `visibleCurrencies(list, isDesktopMode): CurrencyListItemDto[]` in `desktopCurrencies.ts`: drops `isDeleted`, and on desktop drops a `global` whose code equals an `own` live custom's code. Every desktop list and picker in Tasks 7–8 goes through it.
  - `<WorldCurrencySheet open title exclude={Set<Id>} source onClose onPicked={(id: Id) => void} />`.

- [ ] **Step 1: Write failing tests**
  - api: the three calls send `X-Econumo-Desktop-Key` and the right paths/bodies.
  - `visibleCurrencies`: own custom `EUR` hides global `EUR`; deleted rows dropped; server mode keeps both.
  - sheet: groups "On this computer" (enabled globals, own customs, hidden ones) and "All
    currencies" (catalogue items with `currencyId: null`); searching `pound` ranks by name;
    picking a catalogue row calls `addCurrency('GBP')` then `onPicked(newId)`; picking a
    hidden global calls `showCurrency(id)` (never `addCurrency`), including a code absent
    from the catalogue; a second pick while one is pending does nothing; an API error shows
    under the search field and keeps the sheet open; `exclude` ids are not listed.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/api/desktop.test.ts src/features/currencies` → FAIL.
- [ ] **Step 3: Implement**; sheet built on `PickerSheet` + `rankByName` like
  `CurrencyListSheet`; row label `CODE · Name`; disabled controls when `!useOnline()`.
  New keys under `classifications.currencies.world_sheet.*` (title from the caller,
  `on_this_computer`, `all_currencies`, `shared_hint` "Currencies you add are available to
  every profile on this computer.") in all 11 catalogues.
- [ ] **Step 4: Run** the tests plus `pnpm vitest run src/lib/metrics-coverage.test.ts src/lib/offline-coverage.test.ts` → PASS.
- [ ] **Step 5: Commit** `feat(currencies): Add the desktop currency picker`.

### Task 7: Onboarding

**Files:**
- Modify: `web/src/features/onboarding/CurrenciesBlock.tsx`, `web/src/features/onboarding/AccountsStep.tsx`
- Test: `web/src/features/onboarding/CurrenciesBlock.test.tsx` (create if absent), existing AccountsStep tests

**Interfaces:**
- Consumes: Task 6 `WorldCurrencySheet`, `visibleCurrencies`.

- [ ] **Step 1: Write failing tests**: on desktop (`window.econumoConfig.APP_MODE = 'desktop'`)
  "Add currency" opens `WorldCurrencySheet` with `source="onboarding"` and `exclude` = main +
  extras; picking adds the chip with the new currency's code; the main picker uses the same
  sheet with no exclusion and sets main; with 2+ currencies chosen the hint reads
  `onboarding.currencies.rates_later` ("Set exchange rates later in Settings › Currencies.");
  in server mode the old `CurrencyListSheet` is used and the hint is absent.
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding` → FAIL.
- [ ] **Step 3: Implement**; no change to the step's save path or draft shape; the region
  guess code is left as is.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(onboarding): Add any currency during desktop onboarding`.

### Task 8: Settings › Currencies on desktop

**Files:**
- Create: `web/src/features/currencies/DesktopCurrenciesPage.tsx`, `web/src/features/currencies/CurrencyRateDialog.tsx`
- Modify: `web/src/features/currencies/CurrenciesPage.tsx` (render `DesktopCurrenciesPage` when `isDesktop()`)
- Test: `web/src/features/currencies/DesktopCurrenciesPage.test.tsx`

**Interfaces:**
- Consumes: Task 6 hooks, sheet, `visibleCurrencies`; catalogue `baseCurrencyId` and per-item `rate`.

- [ ] **Step 1: Write failing tests**
  - Header button `classifications.currencies.desktop.add_currency` opens the sheet with
    `source="settings"`; after a pick of a non-base currency the rate dialog opens for it.
  - Globals list: caption `CODE · symbol · 1 USD = 0.92 EUR` for a fixed rate, `no_rate` text
    otherwise; menu "Set rate…"/"Edit rate…"; no Delete; switch locks for base and main kept;
    base row has no rate action even with zero rate rows (base id from the catalogue).
  - Rate dialog reads `1 USD = [x] EUR`, prefilled with the stored string unchanged, "Remove
    rate" when set (calls `setCurrencyRate(id, null)`), copy `rate_shared_hint` ("Used by
    every profile on this computer, for past months too.").
  - "My custom currencies" section only when the profile owns live customs, with Edit/Delete;
    no "Create currency" anywhere.
  - Notice `missing_rates` ("Totals across currencies are wrong until every currency has a
    rate: {{codes}}") shown when 2+ enabled currencies and a non-base one lacks a rate; hidden otherwise.
  - Info note uses `classifications.currencies.desktop.info` (shared on this computer, rates
    not downloaded).
  - A global whose code matches an own custom is not listed.
- [ ] **Step 2: Run** `pnpm vitest run src/features/currencies` → FAIL.
- [ ] **Step 3: Implement**, reusing `ClassificationList` as `CurrenciesPage` does; all new
  keys in all 11 catalogues; writes read `useOnline`.
- [ ] **Step 4: Run** `pnpm vitest run src/features/currencies src/lib` and `pnpm lint`,
  `pnpm typecheck` (or `pnpm tsc -b`) → PASS.
- [ ] **Step 5: Commit** `feat(currencies): Desktop currencies page with shared currencies and rates`.

### Task 9: Docs

**Files:**
- Modify: `docs/desktop.md` (a "Currencies" section), `docs/superpowers/specs/2026-12-01-desktop-app-design.md` §1b (one line pointing to the new design), `docs/regression-test-plan.md` (desktop items: onboarding add EUR as main and GBP as extra; Settings add JPY then set and remove a rate; existing custom still editable, no Create; a second profile sees added currencies; Cloud in the desktop window unchanged)

- [ ] **Step 1: Edit** the three files.
- [ ] **Step 2: Run** `make go-test` (smoke) and `cd web && pnpm vitest run` for the
  i18n/metrics guards → PASS.
- [ ] **Step 3: Commit** `docs(desktop): Document adding currencies on the desktop app`.

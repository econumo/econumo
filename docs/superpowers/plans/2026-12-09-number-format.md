# Number Format Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A per-user Number format (stored recipe) drives one amount helper for every amount in the SPA and for low-balance notification text.

**Architecture:** The browser derives a *recipe* (marks, grouping, symbol position) from `Intl` and stores it as the `number_format` user option. One `apply` algorithm, implemented in Go (`internal/shared/moneyfmt`) and TS (`web/src/lib/numberFormat/`), is pinned byte-for-byte by one shared vectors file. The SPA helper wraps `apply` with exact/whole/short/signed/parts/percent/editable forms; every display call site moves onto it.

**Tech Stack:** Go 1.27 (stdlib, existing `vo.DecimalNumber`), React 19 + TS, TanStack Query, Vitest, `Intl`.

**Spec:** `docs/superpowers/specs/2026-12-08-number-format-design.md` (read it first; it is the source of every rule below).

## Global Constraints

- Option name `number_format`; value = canonical JSON, keys in order `locale, decimal, group, groupSizes, minGrouping, symbol, space`, every key required.
- `decimal` ∈ {`.`, `,`}; `group` ∈ {`,` `.` U+0020 U+00A0 U+202F `'` U+2019 ""}; `decimal` ≠ `group`; `groupSizes` ∈ {`[3]`, `[3,2]`}; `minGrouping` ∈ {1, 2}; `symbol` ∈ {`before`, `after`}; `space` boolean (missing = invalid); `locale` language[-Script]-Region, ≤ 35 chars.
- Minus is U+2212 in all display output; a value that rounds to zero has no sign; label separator is U+00A0.
- Amounts reach formatters as decimal strings, never `Number`.
- Route `POST /api/v1/user/update-number-format`, body `{"recipe": {...}, "onlyIfUnset": bool}`, response `{"user": CurrentUserResult}`; on the readonly allowlist.
- Metric key `NUMBER_FORMAT_CHANGE: 'appNumberFormatChange'`, fired once after a successful manual save, never on capture.
- No stored recipe ⇒ notification text byte-identical to today (`12.50 USD`).
- Comments only for non-obvious why (CLAUDE.md); `.sql` untouched (no migration).
- Web typecheck: `cd web && pnpm exec tsc -b` (the root tsconfig lists no files; plain `tsc --noEmit` is a false green).
- Go: `GOTOOLCHAIN=go1.27.1 /usr/local/go/bin/go` (go is not on PATH). Web: `cd web && pnpm vitest run <file>`.
- Run only the tests for what a task changes locally; full suites run in CI.

## Review Focus

1. A seeded negative or many-digit amount in an edit form saved untouched → saves unchanged (Task 7 test `untouched seeded balance saves unchanged`).
2. Ambiguous paste `1.234` in a `.`-grouping recipe without the private MIME mark → rejected, never 1.234 or 1234 silently (Task 7 test).
3. Capture racing a manual pick (capture response lands last) → cache keeps the manual value (Task 5 test `late capture does not revert a pick`).
4. Custom symbol containing `{needed}` or bidi characters → message shows the cleaned symbol, amounts intact (Task 4 test).
5. Format changed at a fixed width → fit pass re-runs (Task 10 test on `useReportFit` key, Task 9 on Budget fit key).

---

### Task 1: Go `moneyfmt` package and the shared vectors file

**Files:**
- Create: `internal/shared/moneyfmt/recipe.go`, `internal/shared/moneyfmt/format.go`, `internal/shared/moneyfmt/moneyfmt_test.go`
- Create: `web/src/lib/money_vectors.json`

**Interfaces:**
- Produces (Go, package `moneyfmt`):
  - `type Recipe struct { Locale, Decimal, Group string; GroupSizes []int; MinGrouping int; Symbol string; Space bool }` with JSON tags `locale, decimal, group, groupSizes, minGrouping, symbol, space` (field order = canonical key order).
  - `func Parse(raw string) (Recipe, bool)`: decodes, requires every key present (decode into `map[string]json.RawMessage`, require exactly the seven keys with exact case, then decode each; `encoding/json`'s case-insensitive struct matching must not accept `SPACE`; a `null` value for any key → not ok), returns `ok=false` when invalid.
  - `func (r Recipe) Validate() error` (plain error; the API layer wraps it).
  - `func (r Recipe) JSON() string`: canonical JSON.
  - `func Label(symbol, code string) string`: drop `unicode.IsControl`, `unicode.Cf`, `utf8.RuneError`; trim; empty → code.
  - `func Format(amount vo.DecimalNumber, r Recipe, label string, decimals int, signed bool) string`.
- Vectors file schema: `[{"name","amount","recipe":{...},"symbol","code","decimals","signed","want"}]`.

- [ ] **Step 1: Write `web/src/lib/money_vectors.json`** with at least these cases (all `want` hand-computed per spec "Applying a recipe"):
  - en-US `[3]` `,` `.` before/no space: `1234567.891`, dec 2 → `$1,234,567.89`; `-1234.5` → `−$1,234.50`; signed `+` `12` → `+$12.00`.
  - de-DE after/space: `-1234.5` → `−1.234,50 €` (U+00A0 before €).
  - en-IN `[3,2]`: `1234567` dec 0 → `₹12,34,567`.
  - pl-PL `minGrouping` 2, group U+00A0, after/space: `1234.5` → `1234,50 zł`; `12345.5` → `12 345,50 zł`.
  - letter label before with `space:false`: symbol `CHF`, `1234` → `CHF 1,234.00`.
  - group `'`, U+2019, U+202F, U+0020, `""` (no grouping) one case each.
  - Write every U+00A0/U+202F/U+2212 in `want` as a JSON `\u` escape, so the expectation is visible.
  - label with a control character (`"\u0007$"`) → `$`.
  - zero: `-0.001` dec 2 → `$0.00` (no sign); signed zero → `$0.00`.
  - rounding half away from zero as `vo.Decimal.Round` does: `2.345` dec 2 → `$2.35`.
  - label: symbol `"‮$"` → `$`; symbol `"​"` code `XYZ` → label `XYZ`; symbol `{needed}` → kept verbatim (template safety is Task 4).
  - empty label (`symbol:"", code:""`) → number only.
- [ ] **Step 2: Write failing Go tests** in `moneyfmt_test.go`: `TestVectors` reads `../../../web/src/lib/money_vectors.json`, for each case `Format(vo.NewDecimal(c.Amount), c.Recipe, Label(c.Symbol, c.Code), c.Decimals, c.Signed) == c.Want`; `TestParse` (key `SPACE` instead of `space` → not ok; `"space":null` or `"group":null` → not ok; extra key → not ok; valid canonical string round-trips via `JSON()`; missing `space` → not ok; `decimal == group` → not ok; `groupSizes [2]` → not ok; locale `sr-Latn-RS` ok; locale 36 chars → not ok; garbage → not ok).
- [ ] **Step 3: Run** `GOTOOLCHAIN=go1.27.1 /usr/local/go/bin/go test ./internal/shared/moneyfmt/` → FAIL (undefined).
- [ ] **Step 4: Implement** `recipe.go` and `format.go`. Grouping: integer digits grouped only when `len ≥ 3 + MinGrouping`; first group from the right is `GroupSizes[0]`, the rest `GroupSizes[last]`. Locale check: `^[a-z]{2,3}(-[A-Z][a-z]{3})?-([A-Z]{2}|\d{3})$`. Label separator: U+00A0 if the label's rune adjacent to the number is a letter or digit, else U+00A0 if `Space`, else none.
- [ ] **Step 5: Run** the same command → PASS. `go vet ./internal/shared/moneyfmt/`.
- [ ] **Step 6: Commit** `feat: moneyfmt recipe and formatter with shared vectors`.

### Task 2: TS recipe, derivation and `applyRecipe`

**Files:**
- Create: `web/src/lib/numberFormat/recipe.ts`, `web/src/lib/numberFormat/apply.ts`, `web/src/lib/numberFormat/recipe.test.ts`, `web/src/lib/numberFormat/apply.test.ts`

**Interfaces:**
- Consumes: `money_vectors.json` (Task 1); `@/lib/decimal` (`round`, `normalize`, `isNegative`, `isZero`, `abs`).
- Produces:
  - `interface NumberRecipe { locale: string; decimal: '.' | ','; group: string; groupSizes: [3] | [3, 2]; minGrouping: 1 | 2; symbol: 'before' | 'after'; space: boolean }`
  - `parseRecipe(raw: string | null | undefined): NumberRecipe | null` (same rules as Go `Parse`).
  - `recipeJson(r: NumberRecipe): string` (canonical key order).
  - `recipeKey(r: NumberRecipe): string` (stable short key for memo/fit keys; `recipeJson` is fine).
  - `canonicalLocale(tag: string): string` (getCanonicalLocales, drop `-u-`/`-x-` extensions, `new Intl.Locale(t).maximize()` for a missing region, rebuild `lang[-Script]-Region`; script kept only if the input had one; invalid → `'en-US'`).
  - `deriveRecipe(locale: string): NumberRecipe` (spec "Deriving the recipe"; probes with `{ numberingSystem: 'latn', style: 'currency', currency: 'USD', currencyDisplay: 'narrowSymbol' }`; spacing from the positive probe; invalid result → `deriveRecipe('en-US')`).
  - `EN_US_RECIPE: NumberRecipe`.
  - `currencyLabel(symbol: string | undefined, code: string | undefined): string`.
  - `applyRecipe(amount: string, r: NumberRecipe, label: string, decimals: number, signed?: boolean): string`.
  - `applyDecimalText(text: string, r: NumberRecipe, label: string, minDecimals: number, maxDecimals: number): string`: formats a canonical decimal string by its digits (no `@/lib/decimal`, which truncates to 8 places), for CSV source previews and summaries up to 20 decimals.
  - `numberParts(amount, r, label, decimals, signed?): { sign: string; number: string; label: string; separator: string; labelFirst: boolean }` (applyRecipe = join of these).

- [ ] **Step 1: Failing tests.** `apply.test.ts`: `it.each(vectors)` → `applyRecipe(v.amount, v.recipe, currencyLabel(v.symbol, v.code), v.decimals, v.signed)` equals `v.want`. `recipe.test.ts`: `parseRecipe` mirrors Task 1 `TestParse` cases (exact keys: `SPACE` or an extra key → null); `applyDecimalText('0.12345678901234567891', enUS, '', 2, 20)` keeps all 20 digits; `canonicalLocale('en')==='en-US'`, `('ru')==='ru-RU'`, `('de-DE-u-nu-arab')==='de-DE'`, `('sr-Latn-RS')==='sr-Latn-RS'`, `('xx-invalid!!')==='en-US'`; `deriveRecipe('en-US')` deep-equals `{locale:'en-US',decimal:'.',group:',',groupSizes:[3],minGrouping:1,symbol:'before',space:false}`; `deriveRecipe('de-DE')` has `decimal ','`, `group '.'`, `symbol 'after'`, `space true`; `deriveRecipe('en-IN').groupSizes` is `[3,2]`; `deriveRecipe('pl-PL').minGrouping` is 2; `deriveRecipe('de-AT').group` is `'.'` (monetary, not the plain-number space); `deriveRecipe('de-CH').space` equals whether the runtime's POSITIVE probe `new Intl.NumberFormat('de-CH',{style:'currency',currency:'USD',currencyDisplay:'narrowSymbol'}).formatToParts(1234567.5)` has a literal between currency and number (compute it in the test; never from the negative probe); `deriveRecipe('ar-EG').decimal` ∈ {'.', ','}; every derived recipe for the spec's locale list passes `parseRecipe(recipeJson(r))`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/lib/numberFormat` → FAIL.
- [ ] **Step 3: Implement** the four files.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(web): number format recipe, derivation and apply`.

### Task 3: `update-number-format` route

**Files:**
- Modify: `internal/model/user.go` (const `OptionNumberFormat = "number_format"`, `func (u *User) NumberFormat() (moneyfmt.Recipe, bool)`, `func (u *User) SetNumberFormat(r moneyfmt.Recipe, id vo.Id, now time.Time)` like `SetInactivityMonths`)
- Modify: `internal/model/user_dto.go` (`UpdateNumberFormatRequest{ Recipe *json.RawMessage \`json:"recipe"\`; OnlyIfUnset *bool \`json:"onlyIfUnset"\` }` (nil → validation error `onlyIfUnset`, `errs.CodeIsBlank`; Swagger documents `recipe` with an explicit `moneyfmt.Recipe` object schema via `swaggertype`/a doc struct, not a byte slice) with `Validate()` using `moneyfmt.Parse` → field error key `recipe`, `errs.CodeInvalidFormat`; `UpdateNumberFormatResult{ User CurrentUserResult }`)
- Modify: `internal/user/profile.go` (`UpdateNumberFormat`), `internal/user/api/ai.go` or a new `internal/user/api/number_format.go` (handler + swag block), `internal/user/api/routes.go`
- Modify: `internal/web/middleware/auth.go` readonly allowlist + `middleware_test.go`
- Modify: `internal/test/apiparity` scenario + golden (`UPDATE_GOLDEN=1`), regenerate OpenAPI (`make swagger`)
- Test: `internal/user/profile_test.go` (or the file holding `UpdateAI` tests)

**Interfaces:**
- Consumes: `moneyfmt.Parse`, `Recipe.JSON`.
- Produces: `func (s *Service) UpdateNumberFormat(ctx context.Context, userID vo.Id, req model.UpdateNumberFormatRequest) (*model.UpdateNumberFormatResult, error)`; `(*model.User).NumberFormat()` used by Task 4.

- [ ] **Step 1: Failing tests:** manual save stores `recipe.JSON()` and returns it in `user.options`; `onlyIfUnset:true` with a stored valid value leaves it unchanged and returns the stored one; `onlyIfUnset:true` over a stored *invalid* value writes; invalid body (missing `space`, or `onlyIfUnset` missing/null) → validation error, stored value unchanged; readonly stub POST passes the middleware.
- [ ] **Step 2: Run** `go test ./internal/user/... ./internal/web/middleware/` → FAIL.
- [ ] **Step 3: Implement** with the same transaction and `LockRow`-then-read as `s.mutate` (`internal/user/usecase.go`), but `mutate` always calls `repo.Save`: for `OnlyIfUnset` with a valid stored recipe, skip `Save` entirely. Test asserts zero `Save` calls on that branch with a counting repo wrapper (timestamps can't prove it: the upsert writes unchanged values).
- [ ] **Step 4: Run** tests → PASS; `make swagger` FIRST (parity guards read the generated doc), then `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`, inspect the diff; `make go-lint`.
- [ ] **Step 5: Commit** `feat: update-number-format route`.

### Task 4: Notifications follow the recipe

**Files:**
- Modify: `internal/infra/i18n/i18n.go` (`Lookup`: single-pass interpolation) + its test
- Modify: `internal/notification/ports.go` (`AccountFacts.Currency` → returns `CurrencyInfo{Code, Symbol string; FractionDigits int}`; `UserFacts.NumberFormat(ctx, userID) (moneyfmt.Recipe, bool, error)`)
- Modify: `internal/server/glue_notification_facts.go` (+ the user facts adapter) for the new port shapes
- Modify: `internal/notification/message.go` (`MessageFacts` gains `Symbol string`, `Recipe *moneyfmt.Recipe`; render amounts via `moneyfmt.Format` when `Recipe != nil`, else today's `formatMoney`), `dispatch.go` (fill them), `push_payload.go`
- Modify: `internal/notification/list.go` + `internal/model/notification_dto.go` (`NotificationListItem` adds `CurrencySymbol`, `CurrencyCode`; `GetNotificationListResult` adds `NumberFormat *string \`json:"numberFormat"\`` = stored canonical JSON or null). `Amount`/`Needed` strings unchanged.
- Test: `internal/notification/message_test.go`, `list_test.go`, the notification fakes implementing `UserFacts`/`AccountFacts`, `internal/server/glue_notification_facts_test.go`, `internal/infra/i18n/i18n_test.go`; api/mcp goldens.

**Interfaces:**
- Consumes: `moneyfmt.Format`, `moneyfmt.Label`, `(*model.User).NumberFormat` (Task 3).
- Produces: list wire fields `currencySymbol`, `currencyCode`, `numberFormat` (Task 11 consumes).

- [ ] **Step 1: Failing tests:** `i18n`: template `"{a} {b}"` with `a:"{b}"`, `b:"{a}"` → `"{b} {a}"` (fails under either map order of the old loop). `message`: no recipe → exact legacy string (keep an existing assertion); de-DE recipe, symbol `€`, amount `1234.5`, needed `0.001`, 2 decimals → amount `1.234,50 €` and needed `0,01 €` (rounded up, as `formatNeeded`); symbol `"{needed}"` → payment amount text contains the literal `{needed}` label, needed value appears exactly once; symbol `"‮€"` → `€`. `dispatch`: a warning for a recipient with a stored de-DE recipe, delivered through the fake Telegram and web-push senders, carries `1.234,50 €`-style amounts in the delivered text/body (end to end, not via hand-built `MessageFacts`); `list`: item has `currencySymbol`/`currencyCode`; result `numberFormat` is the stored JSON, or null.
- [ ] **Step 2: Run** `go test ./internal/notification/ ./internal/infra/i18n/` → FAIL.
- [ ] **Step 3: Implement.** Keep `formatNeeded`'s round-up as the step producing the decimal, then format that decimal (round-up result must not be re-rounded down).
- [ ] **Step 4: Run** → PASS; `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/`, inspect; `make swagger` if DTO docs change; `go vet ./...`.
- [ ] **Step 5: Commit** `feat: low balance messages follow the number format`.

### Task 5: SPA setting state, capture and cache merging

**Files:**
- Modify: `web/src/api/dto/user.ts` (`NUMBER_FORMAT: 'number_format'`), `web/src/api/user.ts` (or wherever `userApi.updateAi` lives: `updateNumberFormat(recipe, onlyIfUnset)`), `web/src/features/user/queries.ts`, `web/src/lib/metrics.ts`
- Create: `web/src/features/numberFormat/useNumberFormat.ts`, `web/src/features/numberFormat/useCaptureNumberFormat.ts`, tests beside them
- Modify: every writer of `queryKeys.user` outside `queries.ts` too: `features/onboarding/useDay0*`, `onboardingProgress.ts`, `finishImport.ts` (grep `setQueryData(queryKeys.user` / `queryKeys.user` across `web/src`)
- Modify (draft guards, BEFORE capture is mounted): `features/settings/ProfilePage.tsx` (name draft), `features/accounts/AccountDialog.tsx`, `features/budgets/BudgetDialog.tsx`, `features/budgets/EnvelopeDialog.tsx`: seed on open / edited-record change, not on every user-object change
- Modify: the authenticated app shell (where other once-per-session effects run, e.g. `RequireAuth`/`ApplicationLayout`) to mount `useCaptureNumberFormat()`, last in this task

**Interfaces:**
- Consumes: Task 2 (`parseRecipe`, `deriveRecipe`, `canonicalLocale`, `recipeJson`).
- Produces:
  - `useNumberRecipe(): NumberRecipe` = stored valid recipe, else `deriveRecipe(canonicalLocale(navigator.language))` memoised.
  - `useUpdateNumberFormat()` mutation `(recipe: NumberRecipe) => …` (manual; fires `NUMBER_FORMAT_CHANGE` on success).
  - `useCaptureNumberFormat(): void`.
  - Cache rule, one helper `writeUser(queryClient, user, source)` used by EVERY writer of `queryKeys.user` (the hooks in `queries.ts`, onboarding, finish-import, transaction sync's user refresh in `revisionTracking.ts`):
    - `source: 'format'` (both format mutations): merge ONLY the `number_format` option into the cached user (like `useUpdateAi`'s `withOptionsFrom`), and only if this save's sequence number (taken when it started) is newer than the last applied format write.
    - `source: 'mutation'` (every other mutation response): replace the user but keep the cached `number_format`.
    - `source: 'fetch'` (the `useUserData` `queryFn`, and the user refresh in transaction sync): replace the user wholesale, unless a format write was applied after this fetch started (then keep the cached `number_format`).
    - The sequence counter lives in module memory keyed by the signed-in user id (not `transactionStore`'s epoch, which a reload also bumps) and resets on sign-out.
    - A failed format save invalidates the user query; the resulting fetch is adopted by the rule above.

- [ ] **Step 1: Failing tests:** capture posts once with `onlyIfUnset:true` when option absent and online; does not post when a valid option exists; offline → posts after `online` event, once; a failed capture does not loop. Manual save then a capture response resolving later → cached `number_format` is the manual value (`late capture does not revert a pick`). A name-save response carrying an older `number_format` keeps the newer one. A failed manual save triggers a user refetch, and the refetched server recipe (different from the local one) is what the cache then holds; a successful pick after that failure is not overwritten by the recovery fetch if the fetch started earlier. A successful rename followed by a late capture response keeps both the new name and the cached format. An online capture failure followed by one `online` event retries exactly once and succeeds. A delayed capture response while the Profile name, Account, Budget and Envelope dialogs have edited fields leaves the typed values intact. `NUMBER_FORMAT_CHANGE` fires once after a manual save and zero times on capture. `useNumberRecipe` returns the stored recipe, falls back to the derived one when the stored value is invalid.
- [ ] **Step 2: Run** `pnpm vitest run src/features/numberFormat src/features/user` → FAIL.
- [ ] **Step 3: Implement.** Session memory resets on login/logout (hook into the same place the epoch bumps, `transactionStore` epoch or the auth store's sign-out).
- [ ] **Step 4: Run** → PASS; `pnpm vitest run src/lib/metrics-coverage.test.ts`.
- [ ] **Step 5: Commit** `feat(web): number format setting state and capture`.

### Task 6: The money helper

**Files:**
- Modify: `web/src/lib/money.ts` (add the new functions; the old exports stay untouched until Task 12 deletes them, so every task compiles on its own)
- Modify: `web/src/lib/money.test.ts` (add tests for the new functions), Create: `web/src/features/numberFormat/useMoneyFormat.ts` + test

**Interfaces:**
- Consumes: Task 2 `applyRecipe`, `numberParts`, `currencyLabel`; Task 5 `useNumberRecipe`; `i18n.language`.
- Produces (pure functions take a `MoneyCtx = { recipe: NumberRecipe; lang: string }`; the hook `useMoneyFormat()` returns them bound):
  - `exact(amount: string, currency?: CurrencyLike | null, opts?: { label?: boolean; extraDigits?: boolean; decimals?: number }): string` (`extraDigits` = old `useNativePrecision:false`; `decimals` overrides, used by Inbox wire precision; CSV previews do NOT use `exact`, they use `applyDecimalText`)
  - `whole(amount, currency?, opts?: { label?: boolean }): string`
  - `short(amount: string, currency?, opts?: { label?: boolean; digits?: 0 | 1 }): string` (compact on `lang`, numeric part regrouped through the recipe from `formatToParts`, falls back to `exact` when the result would read 0 for a nonzero amount)
  - `signed(amount: string, format: (a: string) => string): string` (old `signedMoney` semantics)
  - `parts(amount, currency?, opts?) : ReturnType<typeof numberParts>`
  - `percent(value: string | number, mode: 'whole' | 'change' | 'rate2' | 'sale', opts?: { signed?: boolean; numberOnly?: boolean }): string` (`change` = today's `percent()` precision; `rate2` = debt rates; `numberOnly` drops `%` for catalogue strings that carry it)
  - `editable(amount: string): string` (ASCII `-`, no grouping, `.`, every stored digit; pure, no recipe)
  - `CurrencyLike = { symbol: string; code: string; fractionDigits: number }` (code required, so every caller supplies the label fallback)

- [ ] **Step 1: Failing tests** (fixed recipes en-US, de-DE, ru-RU, en-IN): exact `1234.5` EUR de → `1.234,50 €`; extraDigits keeps `0.123456` beyond 2 decimals as today; whole `765.43` → `765 …`; short `1234567` en lang/de recipe → `1,2M …` (regrouped mark), ru lang → contains `млн`; short `999950` → `1M`; short `0.04` → exact form; short input `'1049.99999999'` rounded by caller to `'1050'` → `1.1K`; short never calls `Number` on input with >15 significant digits (`'1049999999.99999999'` → `1B`/`1,0 Mrd.`-style per lang, not `1.1B`); signed zero → no sign; percent modes; `editable('-1000000000.00000001')` returns it unchanged; `editable('1e-8')`-style never produced (`editable('-0.00000001') === '-0.00000001'`).
- [ ] **Step 2: Run** `pnpm vitest run src/lib/money.test.ts src/features/numberFormat` → FAIL.
- [ ] **Step 3: Implement** the functions and the hook.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(web): one money helper over the number format`.

### Task 7: Parsing amounts in

**Files:**
- Create: `web/src/lib/numberFormat/parseAmountInput.ts` + test
- Modify: `web/src/lib/amountText.ts` (+test): `canonicalAmountText(raw, recipe)` (recipe REQUIRED, so no caller keeps the old reading); pass it through the debt form's validation, previews and payload (`useDebtForm.ts`) and the account dialog's credit-limit validation and payload
- Modify: `web/src/components/CalculatorInput.tsx`, `web/src/lib/calculator.ts` (+tests): literal passthrough on Enter and both `=` paths; paste via `parseAmountInput`
- Modify: `web/src/features/accounts/AccountDialog.tsx` (Save validation on the decimal string), `web/src/features/budgets/PlanSheet.tsx` (`handleCopy` adds `application/x-econumo-amount` with the editable value; `handlePaste` and cell editors use `parseAmountInput`), `web/src/features/budgets/limitAmount.ts`
- Modify: paste handlers of their own on the inputs the grid handler skips: `PlanCellInput` (Plan cell editor), the debt amount fields (`debtFields`), the credit-limit field, the transfer-recipient amount field
- Modify: `web/src/features/debts/useDebtForm.ts`, `web/src/features/transactions/useTransactionForm.ts`, `web/src/features/recurring/useRecurringForm.ts`: seeds use `editable()`

**Interfaces:**
- Consumes: `NumberRecipe`, `editable` (Task 6).
- Produces: `parseAmountInput(text: string, recipe: NumberRecipe, opts?: { raw?: boolean; allowFormula?: boolean; labels?: string[] }): { kind: 'empty' } | { kind: 'formula'; text: string } | { kind: 'amount'; value: string } | { kind: 'invalid' }`. Only the listed `labels` (the field's currency symbol and code; the user's currencies' labels where a field has no single currency) may be stripped; any other letters reject the text.

- [ ] **Step 1: Failing tests:** de-DE recipe: `'1.234'` unmarked → invalid; same with `raw:true` → `1.234`; `'−1.234 ¥'` → `-1234`; `'1.234,56'` → `1234.56`; ru recipe `'−12,50 €'` → `-12.5`; `'1,2M'`, `'1,2 M'` (fr), `'1,2 млн'` (ru) → invalid (pasted and submitted through the Plan grid: nothing commits); `''` → empty; `'=2+3'` with `allowFormula` → formula. `canonicalAmountText('1,234', deRecipe)` → `'1.234'`, with enUS → `'1234'`; typing `1,234` into the debt amount field and the credit-limit field under de-DE submits `1.234` in the request payload. Calculator: Enter, typed `=`, keypad `=` on `'-1000000000.00000001'` keep it; pasting `−12,50 €` (ru) gives `-12.5`. AccountDialog: untouched seeded balance `-1000000000.00000001` is submitted unchanged (`untouched seeded balance saves unchanged`); `-0.00000001` passes validation. Transaction form: editing a transfer seeds both amounts in editable form and submits them unchanged. Plan: a real copy then paste round-trip, with the clipboard stub returning data **per MIME type** (fix the existing stub in `PlanSheet.test.tsx` that returns one text for every type): marked `1.234` commits 1.234; unmarked `1.234` (de-DE) commits nothing; same for a paste into an open `PlanCellInput`, a debt field and the credit-limit field.
- [ ] **Step 2: Run** the touched test files → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(web): amount input reads the number format`.

### Task 8: Settings → Profile → Number format

**Files:**
- Create: `web/src/features/settings/NumberFormatDialog.tsx` (+ test), `web/src/features/numberFormat/locales.ts` (curated ~80 language-region tags)
- Modify: `web/src/features/settings/ProfilePage.tsx` (+ test): row after Language, value = sample `exact('1234.56', defaultCurrency)`
- Modify: `locales/*.json` (11): `user.page.settings.profile.number_format.{label,title,search_placeholder}`
- Modify: `web/src/lib/offline-coverage.test.ts` only if the dialog is not covered by `useOnline` directly

**Interfaces:**
- Consumes: `useUpdateNumberFormat`, `useNumberRecipe` (Task 5), `deriveRecipe`, `applyRecipe` (Task 2), `rankByName` (`@/lib/search`), the `LanguageDialog` sheet pattern.

- [ ] **Step 1: Failing tests:** the row shows the sample from the stored recipe; every picker option shows its own sample (`applyRecipe('1234.56', deriveRecipe(tag), currencyLabel(c.symbol, c.code), c.fractionDigits)` for the default currency `c`; JPY shows no decimals); picking `de-CH` posts `onlyIfUnset:false` with `deriveRecipe('de-CH')` and fires the metric; current tag absent from the curated list still appears; search `schw` finds `Schweiz (Deutsch)` in a `de` UI; offline → row disabled, and going offline while the picker is open makes a choice send no mutation. Entry labels via `Intl.DisplayNames` (region; language added where the curated list has two tags with one region).
- [ ] **Step 2: Run** → FAIL. **Step 3: Implement** (copy in all 11 catalogues; check each catalogue's register: de Sie, nl u, fr vous, pt European). **Step 4: Run** → PASS, plus `go test ./internal/test/i18ntest/`.
- [ ] **Step 5: Commit** `feat(web): Number format setting in Profile`.

### Task 9: Migrate Budget, Plan and debts

**Files:** `features/budgets/{BudgetTable,BudgetTransactionsDialog,cellMoney,debtRow,debtSummary,ElementSheet,LimitEditor,MonthFit,MonthFlows,PastDebtsDialog,PhoneMonthView,PlanRows,PlanSelectionHint,PlanSheet,PlanTotalsLines,UpcomingPaymentsPanel,BudgetPage,BudgetDialog,EnvelopeDialog}.tsx/ts`, `features/debts/{DebtReviewScreen,DebtSettingsForm,RateChangesCard,useDebtForm,useDebtMoney,rateChanges}.ts(x)` and their tests.

**Interfaces:** Consumes Task 6 `useMoneyFormat`, `recipeKey`.

- Also: `features/budgets/CutAmount.tsx` (fit key adds `recipeKey`); catalogue key `budgets.page.sheet.converted` takes one complete formatted amount instead of amount + currency (all 11 catalogues).

- [ ] **Step 1: Update tests first:** existing expectations rewritten for the en-US recipe where they assert today's text (`1,234.56 $` becomes `$1,234.56`); add: Budget fit key includes `recipeKey`; ElementSheet measurement key includes it; `cellMoney` keeps its thresholds (whole-rounded ≥ 1000) and `1049.99999999` at fit 2 → `1.1K`; outgoing amounts negated with `sub('0', amount)` from `@/lib/decimal`, not unary `-`; `CutAmount` re-measures when the recipe changes at a fixed width; (draft guards are Task 5).
- [ ] **Step 2: Run** the touched tests → FAIL. **Step 3: Migrate** each file; `cutForms` works from the decimal amount. **Step 4: Run** → PASS; `cd web && pnpm exec tsc -b`.
- [ ] **Step 5: Commit** `refactor(web): budget and debts use the money helper`.

### Task 10: Migrate Reports

**Files:** `features/reports/{CashFlowReport,NetWorthReport,reportFormat,ReportList,ReportTransactionsDialog,SpendingChange,SpendingCharts,SpendingReport,useReportFit}.ts(x)` and tests; `components/ui/chart.tsx` tooltip `toLocaleString` if it shows amounts.

- [ ] **Step 1: Tests first:** the drill-down's outgoing amount `12345678901.00499999` with a currency whose symbol cleans to empty shows the code and ends in `.00` (negated with `sub('0', …)`); `useReportFit` and Spending Breakdown keys include `recipeKey` + label + precision (no `exact('1')`/`whole('1')` probes); tooltips format original decimal strings carried in chart data (`'12345678901.00499999'` → `…901.00`); `spending_top` share and `saved_rate` pass number-only percent; card policies unchanged (report cards whole units; Net worth Change computed as today).
- [ ] **Step 2-4:** FAIL → migrate → PASS.
- [ ] **Step 5: Commit** `refactor(web): reports use the money helper`.

### Task 11: Migrate accounts, transactions, search, inbox, imports, CSV, currencies

**Files:** `features/accounts/{accountCredit,AccountDialog,AccountPage,AccountsSettingsPage,AccountTile,SidebarAccountTree}`, `features/transactions/{ExportCsvDialog,TransactionDialog,TransactionRow,ViewTransactionDialog,useAccountTransactions}`, `features/search/{SearchRows,useGlobalSearch}` + `lib/search.ts`, `features/inbox/{FailedWritesSection,LowBalanceSection}` + `features/notifications/queries.ts` + `api/dto` for the list, `features/imports/{AppleWalletHistoryPage,ImportedTapDialog,ImportRunPage,QueueSections}`, `features/csvImport/{accountView,stepSummary,columnLabels,steps/AmountStep,steps/PreviewStep}`, `features/currencies/CurrenciesPage`, `features/access/SubscriptionBanner`, `features/onboarding/balance.ts` (keep its own paired parser), `features/recurring/RecurringDialog.tsx` (account-picker balances).

- Catalogue keys that place currency next to an amount take one complete formatted amount (all 11 catalogues): `imports.queue.card_amount`, `currencies…rate_caption` (`1 {base} = …`) and budgets `conversion_rate` (`1 {defaultCurrency} = …`): both sides become fully formatted amounts (test a before-label recipe on both sides).
- Inbox API boundary: `web/src/api/notification.ts` `getNotificationList()` returns `{ items, numberFormat }`; the cache, `useInbox` counts, dismissal's optimistic `.filter` and `InboxPage` move to that shape; a previously persisted array in the cache is read as `{ items: array, numberFormat: null }`, and items lacking `currencySymbol`/`currencyCode` resolve them from the cached currency by `currencyId` (wire precision kept); a format save invalidates the list.

- [ ] **Step 1: Tests first:** `TransactionRow` uses `parts` (label position follows recipe; unsigned global transfers unchanged; cross-currency side unchanged); search: shared `amountSearchKeys(amount: string, currency: CurrencyLike, recipe): string[]` (each transfer side with its own currency) used by global and account search, recipe in both memoised index keys; USD wire `7` gives `7.00` keys, JPY gives `7`; searching `1250` does not return a row displayed as `12,50` (de); `1 250,00` query is one term (space and U+00A0), `−12,50` matches an expense, both transfer amounts searchable; a missing account currency or a null recipient amount still yields the wire key for every available amount; Inbox formats with list-level `numberFormat` (test with a list recipe that differs from the profile recipe) and item `currencySymbol`/`currencyCode`, exactly the wire decimals; account tile fit key includes `recipeKey` and re-measures on a recipe change; CSV source preview and step summary (via `applyDecimalText`, min = currency decimals, max 20): `1.2` → `1.20`, `0.12345678901234567891` keeps every digit; Wallet queue rows use the code as label; account tile thresholds unchanged. (Draft guards are Task 5.)
- [ ] **Step 2-4:** FAIL → migrate → PASS.
- [ ] **Step 5: Commit** `refactor(web): remaining screens use the money helper`.

### Task 12: Remove the old helpers, regression plan, final checks

**Files:** `web/src/lib/money.ts` (delete `moneyFormat`, `formatNumber`, `addThousandSeparators`, `compactAmount`, `MoneyFormatOptions`), `features/reports/reportFormat.ts` (delete `useMoney`, `useCompactMoney`, `compactNumber`, `percent`, `signedMoney` if moved), `docs/regression-test-plan.md`.

- [ ] **Step 1:** `grep -rnE "moneyFormat|compactAmount|addThousandSeparators|useCompactMoney|toLocaleString\(|Intl\.NumberFormat\(" web/src --include=*.ts --include=*.tsx | grep -v lib/numberFormat` (tests INCLUDED: `money.test.ts` and both PlanSheet test files import retired helpers; migrate their assertions) → only dates/non-amount uses remain; delete the old helpers.
- [ ] **Step 2:** Regression plan: add the Number format item (capture on first open, change in Profile, app-wide effect, Telegram/push text, Inbox, paste of a negative, ambiguous paste refused, search by amount in a decimal-comma format, a change at fixed width refits) with 📱 markers; update items quoting an amount's exact look.
- [ ] **Step 3: Visual pass:** run the app (`run` skill / `make go-run` + `make web-run`), set `de-DE`, `ru-RU`, `en-IN` in turn, check Budget, Plan, Reports, account tiles and the sidebar with long amounts (billions, many decimals) at phone and desktop widths; screenshot each.
- [ ] **Step 4:** `cd web && pnpm lint && pnpm exec tsc -b` and `pnpm vitest run src/lib src/features/numberFormat`; `make go-lint`; `go test ./internal/shared/moneyfmt/ ./internal/notification/ ./internal/user/... ./internal/test/apiparity/`.
- [ ] **Step 5: Commit** `chore: drop old money helpers; regression plan for number format`.

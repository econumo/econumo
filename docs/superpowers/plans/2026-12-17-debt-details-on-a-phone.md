# Debt details on a phone Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The debt review screen (Overview, Balance tab) reads cleanly on a phone with large amounts: no touching numbers, nothing wider than the screen.

**Architecture:** One hook, `useDebtTableFit`, picks a per-table fit level by measured width (wrapping `useFitLevel`) and formats cells with `cellMoney` (no currency symbol); the three debt tables (payments, statements, rate changes) render one-line rows at levels 0-1 and two-line rows (date row, amounts row) at levels 2-3. A small `FitText` steps headline font sizes down. Pure frontend; no API, no catalogue keys.

**Tech Stack:** React 19, TypeScript, Tailwind 4, vitest + Testing Library (jsdom: no layout, so tests fake `clientWidth`/`scrollWidth` or mock `useFitLevel`).

**Spec:** `docs/superpowers/specs/2026-12-17-debt-details-on-a-phone-design.md`

## Global Constraints

- Level scale for every debt table: 0 one line exact, 1 one line whole, 2 two lines whole, 3 two lines short. `cellMoney` fit per level: `FIT = [0, 1, 1, 2]`.
- Table cells carry no currency symbol; the Payments heading names it once as `PAYMENTS · <currencyLabel>` (`currencyLabel(symbol, code)` from `@/lib/numberFormat/recipe`); no suffix while the currency is unknown.
- The Loan card keeps the symbol on each figure (`useDebtMoney`, unchanged).
- Every amount cell `whitespace-nowrap`; Payments amount cells `pl-3`, Balance tables keep `pl-2`.
- The table wrapper is `overflow-x-auto`: the last level may scroll inside the card, never the page.
- `title` on a cell only when its text differs from the level-0 text.
- No new i18n keys, no API change. Comments only for non-obvious why (CLAUDE.md).
- Run web tests from `web/`: `pnpm exec vitest run <path>`; lint `pnpm exec oxlint src/features/debts`; typecheck `pnpm exec tsc -b --noEmit` (or the `web-lint` make target).

## Review Focus

- A forecast unfolded ("Show N more payments") brings wider rows: the content key must include them so the level re-fits (test in Task 2).
- A statement replaced by a larger one on the same date (same row count): the key changes (test in Task 3: key built from rendered texts).
- A debt not set up (`splits` false: Date + Payment only) at a stacked level: one amount column, spans still right (test in Task 2).
- Read-only Balance tab (no delete column) at a stacked level: date row spans the amount columns only (test in Task 3).
- Amounts just under 1,000 (999.49 vs 999.50) and negatives follow `cellMoney`'s threshold (test in Task 1).

---

### Task 1: `useDebtTableFit` and `debtCell`

**Files:**
- Create: `web/src/features/debts/useDebtTableFit.ts`
- Test: `web/src/features/debts/useDebtTableFit.test.tsx`

**Interfaces:**
- Consumes: `useFitLevel(count, floor, contentKey)` (`@/hooks/useFitLevel`), `cellMoney(amount, currency, fit, money)` (`@/features/budgets/cellMoney`), `useMoneyFormat()`, `recipeKey` (as `MonthFit.tsx` imports it).
- Produces:
  - `export const DEBT_FIT_LEVELS = 4`
  - `export function debtCell(amount: string, currency: CurrencyDto | undefined, level: number, money: MoneyFormatter): string` — `cellMoney(amount, currency, FIT[level], money)`.
  - `export function useDebtTableFit(currency: CurrencyDto | undefined, contentKey: string): { level: number; stacked: boolean; ref: (el: HTMLElement | null) => void; cell: (amount: string) => string; title: (amount: string) => string | undefined }` — `stacked = level >= 2`; the key passed to `useFitLevel` is `` `${recipeKey(money.recipe)}|${currency?.id ?? ''}|${contentKey}` ``; `title(a)` returns `debtCell(a, currency, 0, money)` when it differs from `cell(a)`, else `undefined`.

- [ ] **Step 1: Write failing tests** (en recipe, USD-like currency `{ fractionDigits: 2, symbol: '$', code: 'USD' }` and IDR-like `{ fractionDigits: 2, symbol: 'Rp', code: 'IDR' }`; build `money` with `moneyFormatter({ recipe, lang: 'en' })` as other tests do):
  - `debtCell writes each level`: `'4321098765.43'` → level 0 `'4,321,098,765.43'`, 1 `'4,321,098,765'`, 2 `'4,321,098,765'`, 3 `'4.3B'`.
  - `debtCell keeps cellMoney's threshold`: `'999.49'` at level 1 → `'999.49'`; `'999.50'` at level 1 → `'1,000'`; `'-999.49'` → `'−999.49'`; `'-1234.56'` at 1 → `'−1,235'`.
  - `debtCell never carries the symbol`: no `$` in any level's output for `'3456.78'`.
  - `useDebtTableFit steps to a stacked level`: a probe component (pattern of `useFitLevel.test.tsx`: define `clientWidth`/`scrollWidth` on the ref'd element, needs per level `[500, 400, 300, 200]`, width 350) renders `level 2`, `stacked true`.
  - `title only when shortened`: at level 0 `title('3456.78')` is `undefined`; at level 1 `title('3456.78')` is `'3,456.78'` and `title('12.50')` is `undefined`.
  - `restarts on a content key change`: as `useFitLevel.test.tsx` does for its key.
- [ ] **Step 2: Run** `pnpm exec vitest run src/features/debts/useDebtTableFit.test.tsx` — FAIL (module not found).
- [ ] **Step 3: Implement** the module per Interfaces.
- [ ] **Step 4: Run** — PASS.
- [ ] **Step 5: Commit** `feat(web): Fit level helper for debt tables`.

### Task 2: Payments table on a phone

**Files:**
- Modify: `web/src/features/debts/DebtReviewScreen.tsx` (`PaymentCells`, `PaymentsTable`, `PaymentsSection`, `ReviewContent`)
- Test: `web/src/features/debts/DebtReviewScreen.test.tsx`

**Interfaces:**
- Consumes: `useDebtTableFit`, `currencyLabel`.
- Produces: `PaymentsSection` / `PaymentsTable` take `currency: CurrencyDto | undefined` instead of `amount: (value: string) => string`.

Layout decisions (from the spec): at `stacked`, the header row drops the Date `<th>`; each entry is a date `<tr>` (`data-testid` stays on the date row: `debt-payment` / `debt-forecast-payment`; one `<td colSpan={amountColumns}>` with the date, the "overdue" tag, top border, muted italic kept for projected rows) followed by an amounts `<tr>` (`data-testid="debt-payment-amounts"`, no top border). `amountColumns` = 1 without splits, else 4 (Principal stays `hidden sm:table-cell` and counts in colSpan as today). Full-width rows ("Show N more payments", "Recorded") use `colSpan = amountColumns + (stacked ? 0 : 1)`. Content key: the joined `debtDay` text, overdue flag and the exact cell text (`debtCell(..., 0, ...)`) of every rendered row, plus `splits`. Wrapper `<div ref={ref} className="overflow-x-auto">` around the `<table>`. Heading: `{t('debts.details.payments')}` then, when the currency is known, `<span aria-hidden={false} className="normal-case">· {currencyLabel(currency.symbol, currency.code)}</span>` in the same `h3` (muted already).

- [ ] **Step 1: Update and add tests.**
  - Change existing assertions on payment cells to symbol-less text (e.g. line 521 → `['Nov 5, 2026', '100.00']`); keep Loan card/top-card assertions with the symbol.
  - `names the currency once in the Payments heading`: heading text `Payments · $`; no `$` inside any `debt-payment` row.
  - `stacks dates over amounts when the table is narrow`: `vi.mock('@/hooks/useFitLevel', ...)` returning `[2, () => {}]` (scope the mock to a `describe` via `vi.doMock` + dynamic import, or a module-level mock with a mutable level variable reset in `beforeEach`); assert the header row has no `Date` columnheader, each `debt-payment` row has one cell spanning 4 (`colSpan`), each is followed by a `debt-payment-amounts` row with 4 cells, and the "Recorded" row's cell has `colSpan` 4.
  - `stacked, a debt not set up spans one column`: same with the not-set-up fixture: amounts rows have 1 cell, date cell `colSpan` 1.
  - `level 3 shortens and keeps the exact amount in a title`: with a large fixture amount (`'4321098765.43'`), the cell reads `4.3B` and has `title="4,321,098,765.43"`.
  - `unfolding the forecast changes the fit key`: spy on the mocked `useFitLevel`, click "Show N more payments", assert the third argument changed.
- [ ] **Step 2: Run** `pnpm exec vitest run src/features/debts/DebtReviewScreen.test.tsx` — the new tests FAIL.
- [ ] **Step 3: Implement** per the layout decisions; amount cells `whitespace-nowrap py-1.5 pl-3 text-right`, date cell `whitespace-nowrap` at levels 0-1.
- [ ] **Step 4: Run** the file — PASS; `pnpm exec oxlint src/features/debts` clean.
- [ ] **Step 5: Commit** `fix(web): Debt payments table fits a phone`.

### Task 3: Balance tab (statements, rate changes, summaries)

**Files:**
- Modify: `web/src/features/debts/DebtBalanceTab.tsx`, `web/src/features/debts/RateChangesCard.tsx`
- Create: `web/src/features/debts/FitText.tsx`
- Test: `web/src/features/debts/DebtBalanceTab.test.tsx` (create; render through `DebtReviewScreen` as the existing Balance tests in `DebtReviewScreen.test.tsx` do if mounting the tab alone needs too much setup), `web/src/features/debts/FitText.test.tsx`

**Interfaces:**
- Consumes: `useDebtTableFit`, `debtDay`.
- Produces: `export function FitText({ sizes, contentKey, className, children }: { sizes: readonly string[]; contentKey: string; className?: string; children: ReactNode }): JSX.Element` — a block element whose class is `sizes[level]` (`useFitLevel(sizes.length, 0, contentKey)`, default overflow test on itself) plus `[overflow-wrap:anywhere]` at the last level.

Decisions: both tables use the stacked structure of Task 2 (date row spanning the amount columns; the delete button cell stays on the amounts row, so read-only tables have no such column and the date row spans only the amount columns). The notes (`debts.balance.origin`, `debts.balance.paid_off`, `debts.rates.from_terms`) become `<span className="block whitespace-normal text-xs text-muted-foreground">` under the date; the date itself is a `whitespace-nowrap` span. Cells via `cell()` with `title()`; the currency is `useCurrencies()` by `details.item.currencyId` (the tab already has `details`). Summary rows: container `flex flex-wrap items-center justify-between gap-x-3 gap-y-1`, label block `min-w-0 flex-1 basis-40`, figure block `ml-auto text-right`. The balance figure is `<FitText sizes={['text-2xl', 'text-xl', 'text-lg']} contentKey={text}>`. Wrapper `overflow-x-auto` with the fit `ref` around each table. Content key: joined date text, note flags and level-0 cell texts of every row.

- [ ] **Step 1: Write failing tests:**
  - `statement cells carry no symbol` and `the summary still names it` (`432,109.87` in a cell; `$432,109.87` in `debt-balance-summary`).
  - `the origin note sits under the date`: the first `debt-reconciliation` row's date cell holds `Apr 1, 2026` and a separate element with text `Amount borrowed`.
  - `stacked statements put the delete button on the amounts row` (mocked level 2): date row has one cell with `colSpan` 3 (Statement, Econumo (hidden below `sm` but rendered), Difference), the amounts row holds the delete button. Rate table stacked: date cell `colSpan` 2 (Rate, Payment).
  - `stacked, read-only`: no delete column; date cell spans the amount columns only.
  - Rate card: `from the start note under the label`, cells without symbol, `Rate today` summary keeps `$… a month`.
  - `FitText steps the font down while the text overflows` (faked widths): renders `text-xl` when level 0 overflows; at the last level the class includes `[overflow-wrap:anywhere]`.
- [ ] **Step 2: Run** the two test files — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `pnpm exec vitest run src/features/debts` — all PASS (the existing Balance assertions in `DebtReviewScreen.test.tsx` updated for symbol-less cells).
- [ ] **Step 5: Commit** `fix(web): Debt Balance tab fits a phone`.

### Task 4: Loan card and Overview headline

**Files:**
- Modify: `web/src/features/debts/DebtReviewScreen.tsx` (`Figure`, the Loan card values, the top card)
- Test: `web/src/features/debts/DebtReviewScreen.test.tsx`

**Interfaces:**
- Consumes: `FitText` (Task 3).
- Produces: `Figure` accepts `parts?: string[]` (joined with ` · `) besides `children`.

Decisions: `Figure` row `flex flex-wrap items-baseline justify-between gap-x-3`, `dt` `shrink-0`, `dd` `ml-auto min-w-0 text-right`. With `parts`, each part is `<span className="whitespace-nowrap">` and the separators are plain ` · ` text between spans (so the existing `toHaveTextContent('$1,200.00 · Oct 1, 2026')` assertions keep passing). Use `parts` for Balance today (amount, rate), Borrowed (amount, date) and Payment (amount, schedule). The top card's `text-3xl` lines ("Paid so far" amount, the Return-by "left" line) become `FitText` with `['text-3xl', 'text-2xl', 'text-xl']`; "N payments left" stays as is.

- [ ] **Step 1: Write failing test** `Loan figures break at the separator`: `figure('Borrowed')` contains two `whitespace-nowrap` spans with texts `$1,200.00` and `Oct 1, 2026`, and its text is still `$1,200.00 · Oct 1, 2026`.
- [ ] **Step 2: Run** — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `pnpm exec vitest run src/features/debts`, `pnpm exec oxlint src/features/debts`, typecheck — PASS / clean.
- [ ] **Step 5: Commit** `fix(web): Debt Loan card and headline fit a phone`.

### Task 5: Regression plan and on-device check (orchestrator, not a subagent)

**Files:**
- Modify: `docs/regression-test-plan.md` (Debts: the review screen item around "Overview is read-only", "Future payments", "Balance tab", "Rate changes")

- [ ] **Step 1:** Edit the items per the spec's "Regression plan" section: payment cells without the symbol and "PAYMENTS · CA$"; on a 360 px phone with billion amounts the table goes whole units, then date on its own line, then short forms, never wider than the screen (scrolls inside its card at worst), exact amount in the tooltip; Balance summary wraps the figure under the label; "Amount borrowed" / "Marked paid off" / "from your loan's terms" under the date; headline amounts shrink.
- [ ] **Step 2:** Re-run the demo sweep (CAD with a space-grouped, symbol-after format at 402/360, IDR at 390/360/320, light and dark): the checker reports nothing in the dialog; look at each screenshot.
- [ ] **Step 3: Commit** `docs: Regression plan for debt details on a phone`.

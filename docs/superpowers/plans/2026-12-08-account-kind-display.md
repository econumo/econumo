# Account type and credit left display — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Show each account's type and, for cards and overdrafts with a limit, how much is left, on the phone tiles, the desktop sidebar, the account page header and Settings → Accounts.

**Architecture:** One pure helper (`accountCredit.ts`) computes the credit facts from an `AccountDto` with decimal-string math and builds the display strings through `t`. Each surface renders those strings with its own styling; only the phone tile draws a bar (`CreditStrip`). Display only: no API, no write, no analytics, no offline gating.

**Tech Stack:** React 19 + TypeScript, Tailwind 4, i18next (`useTranslation`), vitest + Testing Library + msw, decimal helpers in `web/src/lib/decimal.ts`, `moneyFormat` in `web/src/lib/money.ts`.

**Spec:** `docs/superpowers/specs/2026-12-08-account-kind-display-design.md` (read it first; it has the sketches).

## Global Constraints

- All text grey. The only coloured element anywhere is the phone tile's bottom strip: grey (`bg-muted-foreground/60`), amber (`bg-amber-500`) at used/limit ≥ 0.9, red (`bg-destructive`) over the limit; white fill on a selected tile. Track `bg-muted-foreground/15` (selected: `bg-white/25`).
- No warning icon anywhere (tile, sidebar, header). Over the limit is said in words only.
- No bar in the sidebar or the account header.
- No bold for hierarchy (house rule).
- Amounts never truncate; the account name and the type label truncate first.
- Every new string in all 11 catalogues `locales/{de,en,es,fr,it,nl,pl,pt,ru,uk,zh}.json` (`en` is the reference; `{var}` placeholders; registers per catalogue: de Sie, nl u, fr vous, pt European).
- Shown only for kind `credit_card` or `checking` with a stored limit (`negativeLimit` non-null; `"0"` IS a stored limit, per `internal/model/account_dto.go`); a checking account shows the left line (tile, sidebar) only while its balance is below 0.
- Credit figures use `moneyFormat(x, account.currency, { useNativePrecision: false })` so a fractional shortfall (limit `999.999`, balance `-1000`) reads `0.001 $ over limit`, never `0.00 $`.
- A selected phone tile does not exist in the app (compact `/` has no account id and `/account/:id` hides the tree): no selected-tile requirement or test.
- Comments only for non-obvious why (repo rule).
- `docs/regression-test-plan.md` updated in this PR.

## Review Focus

1. Card with a positive balance (paid ahead): left = limit + balance, above the limit, strip empty — must not show negative or NaN. (Task 1 test.)
2. Absent/`null` `negativeLimit` or absent `kind` (older servers): nothing extra, no crash. Limit `"0"`: a card at `-5` reads `5.00 $ over limit`, ratio 1 (no division by zero); a card at `0` reads `0.00 $ left`, ratio 0. (Task 1 tests.)
3. Exactly at the limit (balance = -limit): "0.00 $ left", strip full, not "over". (Task 1 test.)
4. Selected desktop sidebar row on the magenta background: left/over text in white tones. (Task 3 test checks the classes.)
5. Long amounts (e.g. -1,234,567.89 $) on a 2-column phone tile: the left line must not be clipped; it steps down through `useFitLevel` (Task 2) and the tile keeps 108px. Verified in a real browser in the final UI review (jsdom has no layout).

---

### Task 1: Credit facts helper and strings

**Files:**
- Create: `web/src/features/accounts/accountCredit.ts`
- Test: `web/src/features/accounts/accountCredit.test.ts`
- Modify: `locales/*.json` (all 11), new keys under `accounts.credit`

**Interfaces:**
- Produces:
  ```ts
  export interface AccountCredit {
    kind: 'credit_card' | 'checking'
    limit: string      // normalized decimal string, >= 0
    available: string  // limit + balance, may be negative
    ratio: number      // max(0, -balance) / limit, clamped to [0, 1]; limit 0: 1 when used > 0, else 0
    over: boolean      // available < 0
    inUse: boolean     // balance < 0
  }
  export function accountCredit(account: AccountDto): AccountCredit | null
  /** card: always when credit exists; checking: only while inUse */
  export function hasLeftLine(credit: AccountCredit | null): boolean
  /** tile + sidebar: "{amount} left" | "{amount} over limit" (amount positive).
   *  whole = true formats amounts of at least 1 in whole units ({ ...account.currency, fractionDigits: 0 } with useNativePrecision true);
   *  amounts below 1 keep their exact digits */
  export function leftText(credit: AccountCredit, account: AccountDto, t: TFunction, whole?: boolean): string
  /** header: "{a} left of {l}" | "{a} over the {l} limit" | "{a} over the {l} overdraft" | "Overdraft {l}" (checking not in use) */
  export function headerCreditText(credit: AccountCredit, account: AccountDto, t: TFunction): string
  /** settings suffix parts after the balance: [type, "limit {l}" | "overdraft {l}"], omitting unset parts; [] for kind none/unknown */
  export function settingsParts(account: AccountDto, t: TFunction): string[]
  /** type label or null for none/unknown/absent */
  export function kindLabel(account: AccountDto, t: TFunction): string | null
  ```
  Credit amounts are formatted with `moneyFormat(value, account.currency, { useNativePrecision: false })`. `TFunction` is `import type { TFunction } from 'i18next'`. `kindLabel` returns a label only for `checking`, `savings`, `credit_card` (literal keys), null for `none`, absent or any unknown wire value.

- [ ] **Step 1: Write the failing tests** in `accountCredit.test.ts` using a minimal `AccountDto` factory built on `fixtureUsd` / `fixtureOwner` from `@/test/fixtures` and `const t = i18n.getFixedT('en')` from the configured `@/app/i18n` (a bare i18next instance would not interpolate `{amount}`):
  - `accountCredit` returns null for kind `none`, `savings`, absent kind, `negativeLimit` null/absent.
  - limit `"0"`: card `-5` → `available: '-5'`, `ratio: 1`, `over: true`; card `0` → `ratio: 0`, `over: false`.
  - card limit `999.999`, balance `-1000` → `leftText` `'0.001 $ over limit'`.
  - `kindLabel` → `'Credit card'`; unknown kind `'brokerage'` → null.
  - `leftText(..., true)` for limit `2000000`, balance `-765432.1` → `'1,234,568 $ left'`; for the `0.001` shortfall → `'0.001 $ over limit'`.
  - card balance `-300`, limit `1000` → `{ available: '700', ratio: 0.3, over: false, inUse: true }`.
  - card balance `-1000`, limit `1000` → `available: '0'`, `ratio: 1`, `over: false`.
  - card balance `-1050`, limit `1000` → `available: '-50'`, `ratio: 1`, `over: true`.
  - card balance `100`, limit `1000` → `available: '1100'`, `ratio: 0`, `inUse: false`.
  - `hasLeftLine`: card not in use → true; checking balance `2340.5` → false; checking `-120`, limit `500` → true.
  - `leftText`: `'700.00 $ left'`; over → `'50.00 $ over limit'`.
  - `headerCreditText`: `'700.00 $ left of 1,000.00 $'`; card over → `'50.00 $ over the 1,000.00 $ limit'`; checking over (balance `-600`, limit `500`) → `'100.00 $ over the 500.00 $ overdraft'`; checking `2340.5` → `'Overdraft 500.00 $'`.
  - `settingsParts`: card limit 1000 → `['Credit card', 'limit 1,000.00 $']`; card no limit → `['Credit card']`; checking → `['Checking', 'overdraft 500.00 $']`; savings → `['Savings']`; none → `[]`.
  (Use the exact `moneyFormat` output of the fixture currency; adjust the `$` placement to what `moneyFormat` prints.)

- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/accounts/accountCredit.test.ts` — Expected: FAIL (module not found).

- [ ] **Step 3: Add the keys** to `locales/en.json` under `accounts` → `"credit"`:
  ```json
  "credit": {
    "left": "{amount} left",
    "over_limit": "{amount} over limit",
    "left_of": "{amount} left of {limit}",
    "over_the_limit": "{amount} over the {limit} limit",
    "over_the_overdraft": "{amount} over the {limit} overdraft",
    "overdraft": "Overdraft {amount}",
    "limit_short": "limit {amount}",
    "overdraft_short": "overdraft {amount}"
  }
  ```
  and natural translations in the other 10 catalogues (match how each catalogue already words `accounts.form.limit.credit_limit` / `accounts.form.limit.overdraft`). Reuse the existing `accounts.kind.*` labels for the type via a literal switch per kind (the literal-key scanner in `internal/test/i18ntest` then sees them).

- [ ] **Step 4: Implement `accountCredit.ts`** with `add`, `cmp`, `div`, `isNegative`, `isZero`, `normalize`, `abs` from `@/lib/decimal` (no `Number()` on money except for `ratio`, which is display-only: `Math.min(1, Number(div(used, limit)))`, with the limit-0 rule above checked before dividing).

- [ ] **Step 5: Run** the test file, then `cd .. && go test ./internal/test/i18ntest/` — Expected: PASS both.

- [ ] **Step 6: Commit** `feat: Account credit facts and strings`.

### Task 2: Phone home tile ("financial face")

**Files:**
- Create: `web/src/features/accounts/CreditStrip.tsx`
- Create: `web/src/features/accounts/AccountTile.tsx` — `export function AccountTile({ account, onOpen }: { account: AccountDto; onOpen: () => void })`, the whole tile button (hooks such as `useFitLevel` must live here, at a component's top level, never inside the `map`)
- Modify: `web/src/features/accounts/SidebarAccountTree.tsx` (compact branch renders `<AccountTile>`; remove `SharedAvatars`)
- Test: `web/src/features/accounts/SidebarAccountTree.test.tsx` (create; render like other feature tests with msw `coreHandlers({ accounts })` and `mockViewport(true)` as in `AccountPage.test.tsx`)

**Interfaces:**
- Consumes: Task 1 `accountCredit`, `hasLeftLine`, `leftText`, `kindLabel`.
- Produces: `export function CreditStrip({ credit, selected }: { credit: AccountCredit; selected: boolean })` (return type inferred) — `absolute inset-x-0 bottom-0 h-1` track + fill `block h-full` with `style={{ width: ratio*100 + '%' }}` (no minimum width), colours per Global Constraints, `aria-hidden`, `data-testid="credit-strip-fill"` on the fill.

Tile layout (spec "The phone tile"), fixed `h-[108px]`, `p-3 pb-2`, `overflow-hidden rounded-2xl`, `relative flex flex-col items-start`:
1. name `w-full truncate text-sm leading-5`
2. balance `mt-0.5 leading-5`, `text-sm font-medium` muted (as today)
3. a fixed `h-4` slot: when `hasLeftLine`, `text-[11px] leading-4 tabular-nums whitespace-nowrap` with `leftText`; tone `text-muted-foreground/50`, over the limit `text-muted-foreground`. Empty slot otherwise. The line must never be clipped: the slot is `w-full min-w-0` (so its `clientWidth` is the tile's, not the text's) and carries the ref of `useFitLevel(2, 0, contentKey)` (`web/src/hooks/useFitLevel.ts`); level 1 renders `leftText(..., true)`. Selected-tile tones are not needed (see Global Constraints).
4. footer `mt-auto flex w-full min-w-0 items-center justify-between gap-2 pb-1`: left group `flex min-w-0 items-center gap-1.5` = `EntityIcon` `text-xl text-entity-icon` + `kindLabel` as `truncate text-[11px] text-muted-foreground`; right = shared avatars (owner + `sharedAccess`) `size-5 border border-econumo-card`, `-space-x-1.5`, only when shared, wrapper labelled with the existing translated `t('accounts.page.toolbar.shared_with')` (check its exact shape in `locales/en.json`) instead of the literal "shared".
5. `CreditStrip` when `accountCredit` is non-null (cards without a limit get none; a checking account in the black: `ratio` 0 → no strip — render the strip only when `hasLeftLine`).
The old top-right `SharedAvatars` cluster and the top icon are removed.

- [ ] **Step 1: Write failing tests**: tile button for card `-300`/`1000` has an accessible name containing `700.00 $ left` and `Credit card`; the button has class `h-[108px]`; strip fill width `30%` with grey class, `-900` → `90%` amber, `-1000` → `100%` amber, `-1050` → `100%` `bg-destructive` and text `50.00 $ over limit`; checking `2340.5` with limit shows no `left` text and no strip but shows `Checking`; card with `negativeLimit: null` shows `Credit card` and no strip; kind `none` shows no type text; a shared account's tile name includes the translated shared label.
- [ ] **Step 2: Run** `pnpm vitest run src/features/accounts/SidebarAccountTree.test.tsx` — FAIL.
- [ ] **Step 3: Implement** `CreditStrip.tsx` and the tile.
- [ ] **Step 4: Run** the test, `pnpm vitest run src/features/accounts`, `pnpm exec tsc -b --noEmit` (or `pnpm build` typecheck part) and `pnpm lint` — PASS.
- [ ] **Step 5: Commit** `feat: Phone account tiles show type and credit left`.

### Task 3: Desktop sidebar row

**Files:**
- Modify: `web/src/features/accounts/SidebarAccountTree.tsx` (non-compact branch)
- Test: `web/src/features/accounts/SidebarAccountTree.test.tsx` (extend, `mockViewport(false)`)

**Interfaces:** Consumes Task 1 `accountCredit`, `hasLeftLine`, `leftText`.

Fixture note: tile tests (Task 2) render compact (`mockViewport(true)`) at `/`; these row tests render desktop at `/account/<id>` to get a selected row.

The balance line becomes `flex flex-wrap items-baseline gap-x-1` with the balance span, then (when `hasLeftLine`) a `text-[11px] tabular-nums` span: `<span aria-hidden="true">·</span>` + `leftText`. Tone: `text-muted-foreground/40` (selected `text-white/45`); over the limit `text-muted-foreground/70` (selected `text-white/70`). No strip, no icon, no type. The row button's `title` becomes `"{name} — {balance} · {leftText}"` when there is a left line.

- [ ] **Step 1: Failing tests**: row for card `-300`/`1000` has text `700.00 $ left` and a `·`, class `text-muted-foreground/40`; over → `50.00 $ over limit` with class `text-muted-foreground/70`; the selected row (route `/account/<id>`) uses `text-white/45` / `text-white/70`; checking in the black → no `left`; no `credit-strip-fill` in the desktop tree.
- [ ] **Step 2: Run** — FAIL. **Step 3: Implement.** **Step 4: Run** tests, tsc, lint — PASS.
- [ ] **Step 5: Commit** `feat: Desktop sidebar shows credit left after the balance`.

### Task 4: Account page header

**Files:**
- Modify: `web/src/features/accounts/AccountPage.tsx` (compact header ~L204-239, desktop header ~L252-287)
- Test: `web/src/features/accounts/AccountPage.test.tsx` (extend; override the account list via msw so `a1` is a card with `kind: 'credit_card'`, `negativeLimit: '1000'`, balance `-300`)

**Interfaces:** Consumes Task 1 `accountCredit`, `headerCreditText`, `kindLabel`.

- Type line under the name on both layouts: `text-xs text-muted-foreground`, omitted for none/unknown.
- Desktop: the balance `<p data-testid="account-balance">` and, when `accountCredit` is non-null, a sibling `text-[13px] text-muted-foreground/70 tabular-nums` span `· {headerCreditText}` on the same line (`flex flex-wrap items-baseline gap-x-1.5`).
- Phone: balance row stays `[balance] [shared avatars]` exactly as today (avatars must stay beside the balance); when credit exists, `headerCreditText` on its own line under that row, `text-xs text-muted-foreground/70 tabular-nums`, no dot.
- No bar, no icon. Card without a limit / other kinds: only the type line.

- [ ] **Step 1: Failing tests** (desktop and `mockViewport(true)`): `Credit card` and `700.00 $ left of 1,000.00 $` render; on desktop a `·` precedes it; on the phone no `·`, and for an `a1` given one accepted `sharedAccess` member the avatars sit in the same row as `account-balance` (`screen.getByTestId('account-balance').parentElement` contains the avatars wrapper) while the credit text is outside that row; balance `-1050` → `50.00 $ over the 1,000.00 $ limit`; checking `2340.5` limit `500` → `Overdraft 500.00 $`; the existing `renders the header balance…` test still passes.
- [ ] **Step 2: Run** `pnpm vitest run src/features/accounts/AccountPage.test.tsx` — FAIL. **Step 3: Implement.** **Step 4: Run** tests, tsc, lint — PASS.
- [ ] **Step 5: Commit** `feat: Account page header shows type and credit left`.

### Task 5: Settings → Accounts list and regression plan

**Files:**
- Modify: `web/src/features/accounts/AccountsSettingsPage.tsx:81` (`AccountRow` secondary line)
- Test: `web/src/features/accounts/AccountsSettingsPage.test.tsx` (extend)
- Modify: `docs/regression-test-plan.md` §4 Accounts & folders (after the Account dialog items, ~L690)

**Interfaces:** Consumes Task 1 `settingsParts`.

Secondary line: same element and classes as today, holding separate spans joined by `·` separators: the balance (`moneyFormat(account.balance, account.currency)`, unchanged), the type span (`min-w-0 truncate`, truncates first), the limit span (`whitespace-nowrap`); the line is `flex min-w-0 items-baseline gap-x-1`; `AccountRow` gets its own `const { t } = useTranslation()`. A limit of `"0"` shows `limit 0.00 $`.

- [ ] **Step 1: Failing test**: a card row reads `-300.00 $ · Credit card · limit 1,000.00 $`; checking `… · Checking · overdraft 500.00 $`; kind none reads only the balance.
- [ ] **Step 2: Run** — FAIL. **Step 3: Implement.** **Step 4: Run** — PASS.
- [ ] **Step 5: Regression plan**: add 📱-marked items for (a) phone tiles: fixed height, left line, over-limit words, type in footer, avatars bottom-right, strip colours grey/amber ≥90%/red, card without a limit shows type only, checking shows the line only below 0, long amounts step down to whole units instead of being cut; (b) desktop sidebar (no 📱) `balance · X left` light, over limit slightly darker, no strip, selected row white; (c) account header desktop `balance · X left of L`, phone the same text under the balance without the dot and avatars beside the balance, over-limit and `Overdraft L` wordings, no bar; (d) Settings list `balance · type · limit L` / `overdraft L`; (e) dark mode legible; (f) no warning icon anywhere.
- [ ] **Step 6: Commit** `feat: Settings account list shows type and limit; regression plan`.

### Task 6: Full checks

- [ ] `cd web && pnpm vitest run && pnpm lint && pnpm build` — PASS.
- [ ] Browser check (Playwright, real server + seeded accounts) at 320px and 390px wide, light and dark: a card with balance `-765432.12345678` and limit `2000000`, a long account name, Russian and German UI: the tile left line steps to whole units and is never cut; sidebar, header and Settings never cut an amount. Known, out of scope: the tile balance itself has no fitting today; many shared avatars may crowd the footer (same as today's cluster).
- [ ] `cd .. && go test ./internal/test/i18ntest/` — PASS.
- [ ] Push the branch, open a draft PR (body mentions `@dmtrkzntsv`), wait for CI green.

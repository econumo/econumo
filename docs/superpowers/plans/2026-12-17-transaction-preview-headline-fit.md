# Transaction preview headline fit Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The transaction preview's headline amount and the control beside it stay inside the sheet on a 320 px phone.

**Architecture:** `ViewTransactionDialog`'s hero amount row uses `useFitLevel` (4 levels) measured on a full-width wrapper; levels step the font, then stack the control under the amount, then allow a break anywhere.

**Tech Stack:** React 19, Tailwind 4, vitest + Testing Library (jsdom).

**Spec:** `docs/superpowers/specs/2026-12-17-transaction-preview-headline-fit-design.md`

## Global Constraints

- Only `web/src/features/transactions/ViewTransactionDialog.tsx` changes in the UI.
- Level 0 markup renders exactly as today apart from the wrapper's `w-full justify-center` and the amount's `min-w-0 max-w-full whitespace-nowrap`.
- Levels: 0 row `text-2xl`; 1 row `text-xl`; 2 stacked `text-xl`; 3 stacked `text-lg whitespace-normal [overflow-wrap:anywhere]`.
- Comments only for the non-obvious why (repo rule); no new i18n keys, no analytics event (no new action).
- Run only the touched test files locally: `cd web && pnpm exec vitest run src/features/transactions/ViewTransactionDialog.test.tsx` and `pnpm exec tsc -b --noEmit` / `pnpm lint`.

## Review Focus

- A control appearing after open (going online, a pending write settling): `contentKey` includes `showMakeRecurring` and `isPostedFromRecurring`, so the pass restarts — test in Task 1.
- Disabled Make recurring (`canChange` false) when stacked: still rendered and disabled — test in Task 1.
- The template glyph variant stacks like the button — test in Task 1.
- An amount too long for every level: ends at level 3 with the break class (CSS keeps it inside) — test in Task 1; checked in a browser at the end.
- Desktop dialog / wide phone: ordinary amounts stay at level 0 — covered by the existing tests (jsdom: everything fits) plus a level-0 assertion in Task 1.

---

### Task 1: Fit levels in the transaction preview hero

**Files:**
- Modify: `web/src/features/transactions/ViewTransactionDialog.tsx` (the hero amount row, currently the `<span className="flex items-center gap-2">` block after the hero name)
- Test: `web/src/features/transactions/ViewTransactionDialog.test.tsx`

**Interfaces:**
- Consumes: `useFitLevel(count, floor, contentKey, beforeCheck?, overflows?)` from `@/hooks/useFitLevel` → `[level, refCallback]`.
- Produces (for tests): wrapper `data-testid="tx-hero-amount-row"` with `data-fit={level}`; amount span `data-testid="tx-hero-amount"`; the left spacer(s) carry `data-testid="tx-hero-spacer"`.

- [ ] **Step 1: Write the failing tests** (new `describe('hero amount fit', …)` in the test file)

Stub layout per test with `vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get')` and `'scrollWidth'`: for an element with `data-testid="tx-hero-amount"` return `clientWidth = 180` and `scrollWidth = needs[Number(el.closest('[data-fit]')?.getAttribute('data-fit'))]`; other elements return 300 for both. Restore mocks in `afterEach`.

- `it('keeps the row at text-2xl while the amount fits')`: `needs = [150,150,150,150]`, `onMakeRecurring` given → row `data-fit="0"`, amount has class `text-2xl`, one `tx-hero-spacer` present, button inside the row and the amount precedes it.
- `it('steps the font down before stacking')`: `needs = [200,170,170,170]` → `data-fit="1"`, amount `text-xl`, spacer present.
- `it('stacks Make recurring under an amount that does not fit in the row')`: `needs = [250,220,170,170]` → `data-fit="2"`, no `tx-hero-spacer`, wrapper has `flex-col`, clicking "Make recurring" calls `onMakeRecurring`.
- `it('keeps a disabled Make recurring when stacked')`: same needs, `canChange: false` → button present and disabled.
- `it('stacks the template glyph the same way')`: `transaction` with `recurringId: 'r1'`, needs as stacked → `data-fit="2"`, no spacer, the non-button "Recurring transaction" glyph is inside the wrapper.
- `it('lets an amount too long for every level break anywhere')`: `needs = [400,400,400,400]` → `data-fit="3"`, amount has `text-lg` and `[overflow-wrap:anywhere]`, not `whitespace-nowrap`.

- [ ] **Step 2: Run them, expect failures** (`data-fit` / testids missing)

Run: `cd web && pnpm exec vitest run src/features/transactions/ViewTransactionDialog.test.tsx`
Expected: the 6 new tests FAIL, existing ones pass.

- [ ] **Step 3: Implement in `ViewTransactionDialog.tsx`**

- `const LEVELS = 4`; `const [fit, fitRef] = useFitLevel(LEVELS, 0, `${headline}|${showMakeRecurring}|${isPostedFromRecurring}`, undefined, amountOverflows)` with a module-level `amountOverflows(el)` that finds `[data-testid="tx-hero-amount"]` inside `el` and returns `a.scrollWidth > a.clientWidth + 1` (false when missing).
- `stacked = fit >= 2`. Wrapper: `ref={fitRef} data-testid="tx-hero-amount-row" data-fit={fit}`, class `flex w-full justify-center items-center gap-2` plus `flex-col gap-1` when stacked (row otherwise).
- Spacers render only when `!stacked`.
- Amount span classes: size `['text-2xl','text-xl','text-xl','text-lg'][fit]`, always `min-w-0 max-w-full font-semibold tabular-nums ${amountClass}`, plus `whitespace-nowrap` for levels 0–2 and `whitespace-normal [overflow-wrap:anywhere]` at 3.
- Control order unchanged (amount, then button/glyph). Keep the existing spacer comment; add one line on why the wrapper (not the amount) is measured.

- [ ] **Step 4: Run tests, typecheck, lint**

Run: `cd web && pnpm exec vitest run src/features/transactions/ViewTransactionDialog.test.tsx && pnpm exec tsc -b --noEmit && pnpm lint`
Expected: all pass.

- [ ] **Step 5: Commit**

`git commit -m "fix(web): Transaction preview headline fits a narrow phone"` (with the Co-Authored-By trailer).

### Task 2: Regression plan

**Files:**
- Modify: `docs/regression-test-plan.md` (the transaction preview area; find the item describing the preview hero / Make recurring, near the "Account sharing" role item, or the transactions section's preview item)

- [ ] **Step 1:** Add one item (📱): "On a 320 px phone, a transaction whose amount is in the billions (or has a long currency code) opens a preview whose amount and Make recurring button (or recurring glyph) stay inside the sheet's side padding: the amount first gets smaller, then the button moves under it; an ordinary amount at 360 px and on desktop looks as before." Match the file's checkbox and marker style.
- [ ] **Step 2:** Commit `docs: Regression plan for the transaction preview headline on a narrow phone`.

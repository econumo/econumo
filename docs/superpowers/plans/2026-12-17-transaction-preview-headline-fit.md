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
- Consumes: `useFitLevel(count, floor, contentKey, beforeCheck?, overflows?)` from `@/hooks/useFitLevel` → `[level, refCallback]` (a `ResizeObserver` shim exists in `web/src/test/setup.ts`).
- Produces (for tests only): wrapper `data-testid="tx-hero-amount-row"` with `data-fit={level}`; amount span `data-testid="tx-hero-amount"`; each spacer `data-testid="tx-hero-spacer"`. Production code never looks elements up by test id: the overflow check reads the amount through a `useRef`.

- [ ] **Step 1: Write the failing tests** (new `describe('hero amount fit', …)` in the test file)

Layout model (jsdom has none). Before rendering, replace the `clientWidth` and `scrollWidth` getters on `Element.prototype` with `Object.defineProperty` (keep the original descriptors and restore them in `afterEach`; use `function () {}` getters so `this` is the element). Only `[data-testid="tx-hero-amount"]` is modelled; every other element falls through to the original getter. For the amount:
- `available` = 288 when the closest `[data-testid="tx-hero-amount-row"]` has `data-fit >= 2` or no control is rendered; otherwise 288 − 104 (button) or 288 − 64 (glyph: 24 + 24 + 2×8). Determine the control from the row's content (`button[aria-label="Make recurring"]` / the glyph's label). Throw if the row or `data-fit` is missing, so a broken harness fails loudly.
- `intrinsic` = `wide` when the amount has class `text-2xl`, `mid` for `text-xl`, `small` for `text-lg` (per-test variables).
- `clientWidth = available`, `scrollWidth = Math.max(available, intrinsic)`.

Extend `renderView` to return `rerender`-able output: return the `render` result and a `rerenderWith(overrides)` that re-renders the same `QueryClientProvider` + client with new props.

Tests (every one passes `onMakeRecurring: vi.fn()` unless it says otherwise):
- `it('keeps the row at text-2xl while the amount fits')`: wide 150 → `data-fit="0"`; wrapper has `w-full`, `justify-center`, `gap-2`, not `flex-col`; amount has `text-2xl min-w-0 max-w-full whitespace-nowrap`; one spacer; the button follows the amount.
- `it('steps the font down before stacking')`: wide 250, mid 170 → `data-fit="1"`, amount `text-xl whitespace-nowrap`, spacer present, not `flex-col`.
- `it('stacks Make recurring under an amount that does not fit in the row')`: wide 250, mid 220 → `data-fit="2"`; no spacer; wrapper `flex-col gap-1 items-center`, not `gap-2`; amount `text-xl whitespace-nowrap`; clicking Make recurring calls the callback.
- `it('keeps a disabled Make recurring when stacked')`: as above with `canChange: false` → button present, disabled.
- `it('keeps the template glyph in the row where the button would stack')`: `recurringId: 'r1'`, no `onMakeRecurring`, wide 250, mid 210 → `data-fit="1"` (210 fits 224, not 184), spacer present.
- `it('stacks the template glyph when it does not fit beside it')`: `recurringId: 'r1'`, wide 260, mid 240 → `data-fit="2"`, no spacer, the non-button "Recurring transaction" glyph inside the wrapper.
- `it('ends at the break-anywhere level when the stacked amount is still too wide')` (the last level is chosen, never measured): wide 400, mid 400 → `data-fit="3"`; amount has `text-lg max-w-full whitespace-normal [overflow-wrap:anywhere]`, not `whitespace-nowrap`.
- `it('restarts the fit when Make recurring appears or goes')`: wide 300, mid 220. Without `onMakeRecurring` → `data-fit="1"` (300 > 288, 220 fits). `rerenderWith({ onMakeRecurring: vi.fn() })` → `data-fit="2"` (220 > 184). `rerenderWith({ onMakeRecurring: undefined })` → back to `data-fit="1"`.
- `it('steps a figure without a control down to the last size without a spacer')`: no `onMakeRecurring`, wide 400, mid 400 → `data-fit="3"`, no spacer, no button.

- [ ] **Step 2: Run them, expect failures** (testids / `data-fit` missing)

Run: `cd web && pnpm exec vitest run src/features/transactions/ViewTransactionDialog.test.tsx`
Expected: the new tests FAIL, existing ones pass.

- [ ] **Step 3: Implement in `ViewTransactionDialog.tsx`**

- `const amountRef = useRef<HTMLSpanElement>(null)`; `const [fit, fitRef] = useFitLevel(4, 0, `${headline}|${showMakeRecurring}|${isPostedFromRecurring}`, undefined, () => { const a = amountRef.current; return a !== null && a.scrollWidth > a.clientWidth + 1 })`.
- `stacked = fit >= 2`. Wrapper: `ref={fitRef}`, test attributes above, class `flex w-full items-center justify-center ${stacked ? 'flex-col gap-1' : 'gap-2'}` (never both gaps).
- Spacers render only when `!stacked`; keep their `shrink-0` and sizes.
- Amount span: `ref={amountRef}`, classes `min-w-0 max-w-full font-semibold tabular-nums ${amountClass}` + size `['text-2xl','text-xl','text-xl','text-lg'][fit]` + `whitespace-nowrap` (0–2) or `whitespace-normal [overflow-wrap:anywhere]` (3).
- Control order unchanged (amount, then button/glyph). Keep the spacer comment; add one line saying the wrapper, not the amount, is measured because the amount widens when it stacks and the hook would read that as the box growing.

- [ ] **Step 4: Run tests, typecheck, lint**

Run: `cd web && pnpm exec vitest run src/features/transactions/ViewTransactionDialog.test.tsx && pnpm exec tsc -b --noEmit && pnpm lint`
Expected: all pass.

- [ ] **Step 5: Commit**

`git commit -m "fix(web): Transaction preview headline fits a narrow phone"` (with the Co-Authored-By trailer).

### Task 2 (controller, not a sub-agent): browser check

Run the branch on synthetic data; at 320 px, 360 px and 1440 px open a preview with a billions-sized IDR amount and an ordinary one, with the button and with the template glyph; wait for fonts, then read bounding boxes: the amount's and the control's left/right must lie within the sheet body's content box (body rect ± 16 px padding). Force level 3 with a long custom currency code and check the amount's text wraps inside (its `getClientRects()` lie within the body). Also note whether the account card row under the hero stays inside; if not, file a draft task rather than widening this change.

### Task 3: Regression plan

**Files:**
- Modify: `docs/regression-test-plan.md` (the transaction preview area; find the item describing the preview hero / Make recurring, near the "Account sharing" role item, or the transactions section's preview item)

- [ ] **Step 1:** Add one item (📱): "On a 320 px phone, a transaction whose amount is in the billions (or has a long currency code) opens a preview whose amount and Make recurring button (or recurring glyph) stay inside the sheet's side padding: the amount first gets smaller, then the button moves under it; an ordinary amount at 360 px and on desktop looks as before." Match the file's checkbox and marker style.
- [ ] **Step 2:** Commit `docs: Regression plan for the transaction preview headline on a narrow phone`.

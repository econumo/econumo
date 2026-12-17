# Debt details on a phone

Problem: the debt review screen looks messy on a
phone with large numbers; check the other screens too; short forms of big numbers
are allowed.

## What breaks

Reproduced on a demo with a space-grouped, symbol-after number format (`3 456,78 CA$`: space
grouping, comma decimal, symbol after) at 360, 390 and 402 px, and with IDR
amounts in the billions:

1. **Overview, Payments table** (the screen that breaks first). Each row holds four full
   amounts, each with its currency symbol, in cells with no padding and no
   `whitespace-nowrap`: neighbouring amounts touch (`3 456,78 CA$2 112,34 CA$430 765,43 CA$`)
   and dates wrap onto two lines. With IDR the table runs past the card and off
   the screen.
2. **Balance tab, statements card.** The large balance squeezes its label and
   hint into a narrow column (four lines at 360 px); the date cell wraps to two or
   three lines because "Amount borrowed" sits inline after the date; with IDR the
   difference column runs off the card.
3. **Balance tab, rate changes card.** Same inline note ("From the start from
   your loan's terms") wrapping; date, rate and payment touch at 360 px.
4. **Overview, Loan card.** Fits today, but "amount · date" and
   "amount · rate" are one unbreakable value; a longer amount has no way to wrap.

Swept the other phone screens with the same data (home, account page,
Budget, Plan, row sheet, Reports, Inbox, settings lists) with an overlap /
off-screen checker plus a visual pass: no problem outside the debt screen. The
long-numbers audit (#547) already fitted Budget, Plan and the row sheet.

## Design

Reuse the long-numbers pattern (#545, #547): a table-wide fit level chosen by
measured width (`useFitLevel`), amounts written by `cellMoney` (exact, then whole
units from a thousand up, then short), the exact amount in a `title` when a cell
shows less. And the house rule from #591: a list of amounts in one currency names
the currency once.

### Currency named once

- Payments table: cells carry no currency symbol. The PAYMENTS heading names
  it once, muted, after the heading text: `PAYMENTS · CA$` (the currency label
  the debt's amounts use elsewhere, `money.label`-equivalent: the currency's
  symbol, or its code when it has none). No new catalogue string.
- Balance tab: the statements and rate tables drop the symbol; each card's top
  line already names the currency ("432 109,87 CA$", "3 500,00 CA$ a month").
- The Loan card keeps the symbol on each figure: its rows mix amounts with dates
  and rates, and each is read alone.

### Fit levels (Payments table)

One level for the whole table, re-chosen when the width or the rows change:

| level | row layout | amounts |
| --- | --- | --- |
| 0 | one line: date, payment, interest, (principal, ≥ sm), balance | exact |
| 1 | one line | whole units from 1,000 up |
| 2 | two lines on the row: the date alone on the first, the amounts under it | whole units |
| 3 | two lines | short ("5,9 G") from 1,000 up, only where shorter |

Why stack before going short: a mortgage's consecutive balances differ by about
0.15%, so a one-decimal short form makes every Balance cell read the same
("5,9 G"). Stacking frees the date's width (about a quarter of the row), which is
enough for three whole IDR billions on a 360 px phone. Short is the last resort
(a 320 px phone with huge amounts), where the `title` keeps the exact amount.

At level 2+ the date cell becomes a full-width row (`colSpan`) above the amount
cells, and the header's Date cell is empty. The "overdue" tag stays with the
date. Folded rows, the "Show N more payments" row and the "Recorded" line are
unchanged.

All cells get `whitespace-nowrap`; amount cells get left padding (`pl-3`) so two
amounts never touch at any level; the date cell is `whitespace-nowrap` at level
0–1 too (at those levels it fits, or the level steps on).

Desktop is unaffected in practice: the dialog is about 52rem wide, so level 0
always fits there.

### Balance tab

- Summary rows (Balance today, Rate today): wrap instead of squeeze. The label
  block takes `min-w-0 flex-1 basis-40`, the figure stays on its line; when both
  cannot share a line the figure moves under the label, right-aligned
  (`flex-wrap`).
- The notes "Amount borrowed", "Marked paid off" and "from your loan's terms"
  move under the date (a block line, muted, small) instead of inline after it; the
  date itself is `whitespace-nowrap`.
- Statements and rate tables: no symbol, `whitespace-nowrap` cells with left
  padding (already there), and the same fit level helper with levels 0, 1 and 3 of
  the table above (exact, whole, short; no stacking: these rows are distinct
  values, not a running balance, and have two to four columns).

### Loan card

`Figure` values made of parts joined by " · " render each part `whitespace-nowrap`
with the separator between them able to break, so a long amount puts the date
or the rate on the next line, right-aligned, instead of overflowing. The
"contract: <date>" note after Last payment wraps the same way.

### Shared code

`web/src/features/debts/useDebtTableFit.ts`: wraps `useFitLevel` with the
debt's currency and number recipe in the content key and returns the level, the
ref for the measured element, `cell(amount)` (the amount at the level, no
symbol, via `cellMoney`) and `title(amount)` (the exact amount when the level
shortens it, else undefined). The level count is a parameter (4 for Payments, 3
for the Balance tables, mapping index 2 to short there). The measured element is
a wrapper `div` around the table (`scrollWidth > clientWidth` is the overflow
test, as in `useFitLevel`'s default).

## Out of scope

- Reports show amounts in the user's base currency; the sweep found nothing there.
- Settings form inputs show raw digits; they fit at 360 px.
- No server change, no new API field, no new catalogue key.

## Tests

- Unit (`useDebtTableFit` / formatter): each level's output for an IDR billion,
  a CAD thousand and an amount below 1,000 (never shortened); `title` only when
  shortened.
- `DebtReviewScreen.test.tsx`: payment cells carry no currency symbol, the
  heading names it once; jsdom has no layout, so the tests see level 0.
- `DebtBalanceTab` tests (if any assert symbols): updated the same way.
- Manual (demo, recorded in the PR): CAD with a space-grouped, symbol-after format at 402 px and
  IDR at 360 and 320 px, light and dark; the overlap checker reports nothing on
  Overview (with future payments open) and Balance.

## Regression plan

Update the 📱 review-screen items in `docs/regression-test-plan.md`: Overview
(payments table without symbols, currency in the heading, fits a 360 px phone
with billions, rows stack before amounts shorten, exact amount on hover), Balance
tab (summary wraps, notes under the date, tables without symbols), Rate changes
(note under the date).

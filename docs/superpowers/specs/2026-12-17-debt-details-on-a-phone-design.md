# Debt details on a phone

Problem: the debt review screen looks messy on a
phone with large numbers; check the other screens too; short forms of big numbers
are allowed.

## What breaks

Reproduced on a demo with a space-grouped, symbol-after number format (`3 456,78 CA$`: space
grouping, comma decimal, symbol after) at 360, 390 and 402 px, and with IDR
amounts in the billions:

1. **Overview, Payments table** (the screen that breaks first). On a phone each row holds
   three full amounts (Principal is hidden below `sm`), each with its currency symbol, in cells with no padding and no
   `whitespace-nowrap`: neighbouring amounts touch (`3 456,78 CA$2 112,34 CA$430 765,43 CA$`)
   and dates wrap onto two lines. With IDR the table runs past the card and off
   the screen.
2. **Balance tab, statements card.** The large balance squeezes its label and
   hint into a narrow column (four lines at 360 px); the date cell wraps to two or
   three lines because "Amount borrowed" sits inline after the date; with IDR the
   difference column runs off the card.
3. **Balance tab, rate changes card.** Same inline note ("From the start from
   your loan's terms") wrapping; date, rate and payment touch at 360 px.
4. **Overview, Loan card.** Fits today; a longer amount has nowhere to go but
   off the card (the label and value share one non-wrapping row, and an amount with
   non-breaking group marks is one word).
5. **Headline amounts** (top card's "Paid so far" / Return-by line at
   `text-3xl`, the Balance tab's balance at `text-2xl`) can be wider than a phone
   card with IDR.

Swept the other phone screens with the same data (home, account page,
Budget, Plan, row sheet, Reports, Inbox, settings lists) with an overlap /
off-screen checker plus a visual pass: no problem outside the debt screen. The
long-numbers audit (#547) already fitted Budget, Plan and the row sheet.

## Design

Reuse the long-numbers pattern (#545, #547): a table-wide fit level chosen by
measured width (`useFitLevel`), amounts written by `cellMoney` (exact, then whole
units, then short), the exact amount in a `title` when a cell shows less. And the
house rule from #591: a list of amounts in one currency names the currency once.

`useFitLevel` keeps its behaviour: within a pass the level only steps down; a new
pass starts on a content-key change, a font load or the element growing by more
than 24 px (its scrollbar hysteresis). So a table that would just fit after a
small widening stays at the level it has until the next pass. That is the same
trade-off Budget and Net worth already make.

### Currency named once

- Payments table: cells carry no currency symbol. The PAYMENTS heading names it
  once, muted, after the heading text (`PAYMENTS · CA$`), using `currencyLabel`
  (`@/lib/numberFormat/recipe`: the symbol, or the code when it has none). No new
  catalogue string. `PaymentsSection` gets the debt's `CurrencyDto` (looked up by
  `ReviewContent`, which already does). While the currency list has not loaded the
  heading has no suffix and cells fall back to `cellMoney`'s two decimals; the
  list is cached, so this is a first-load-only state.
- Balance tab: the statements and rate tables drop the symbol; each card's top
  line already names the currency ("432 109,87 CA$", "3 500,00 CA$ a month").
- The Loan card keeps the symbol on each figure: its rows mix amounts with dates
  and rates, and each is read alone.

### Fit levels (all three debt tables)

One helper and one level scale for the Payments, statements and rate tables. One
level per table, chosen by its own width:

| level | rows | amounts (`cellMoney` fit) |
| --- | --- | --- |
| 0 | one line per entry | exact (0) |
| 1 | one line per entry | whole units (1) |
| 2 | two lines per entry: the date line, then the amounts line | whole units (1) |
| 3 | two lines per entry | short where shorter (2) |

The thresholds are `cellMoney`'s own (an amount that rounds to 1,000 or more in
its currency's digits loses decimals or shortens; below that it stays exact), so
the debt tables shorten exactly as Budget does.

Why stack before going short: a mortgage's consecutive balances (and a run of
monthly statements) differ by fractions of a percent, so a one-decimal short form
makes them read the same ("5,9 G"). Stacking frees the date's width (about a
quarter of the row), which is enough for three whole IDR billions on a 360 px
phone. Short is the last resort.

**When the last level still does not fit** (a 320 px phone with huge amounts, a
long translation, a 12-digit currency's small amounts), the wrapper is
`overflow-x-auto`: the table scrolls inside its card. It never pushes the
page or the dialog sideways, as it does today.

**Stacked structure** (levels 2 and 3):

- The header row has the amount headers only: no Date header, so every amount
  header sits over its amounts.
- Each entry is two `<tr>`s: a date row (one `<td colSpan={amount columns}>`
  holding the date, its "overdue" tag or its note, left-aligned, the entry's top
  border) and an amounts row (no top border). The delete button (Balance tables,
  editable) sits on the amounts row, in its own last column as today.
- `colSpan` of the full-width rows ("Show N more payments", "Recorded", the
  forms) is the table's column count at the current level: amount columns (+1 for
  the delete column) when stacked, +1 for the date when not.
- The Principal column stays hidden below `sm` (CSS), at every level: on a phone
  a set-up debt's row has three amounts (payment, interest, balance), a debt not
  set up one.
- Screen readers read the date row, then the amounts row with their column
  headers; the pair is kept together by order.

**Cells**: every amount cell is `whitespace-nowrap` with left padding (`pl-3` for
Payments; the Balance tables already have `pl-2`), so two amounts never touch.
The date is `whitespace-nowrap` on its own span; a note beside it ("Amount
borrowed", "Marked paid off", "from your loan's terms") is a separate block span
under the date with `whitespace-normal`, so it wraps inside the cell and never
sets the column's minimum width. "From the start" (the derived rate row) wraps too
(it is text, not a date).

**Title**: a cell's `title` is the exact amount only when its text differs from
the exact form (not every cell at a level above 0).

**Content key**: the fit restarts when anything that changes a width changes.
The key is the joined exact text of every rendered amount and date (folded or
unfolded forecast rows included as rendered), plus the language, the recipe, the
number of columns (splits, read-only) and the overdue flags. A statement replaced
by a larger one on the same date changes the key.

### Large single amounts

The headline amounts (the Overview's top card: "Paid so far" and the Return-by
"… left" line at `text-3xl`; the Balance tab's balance at `text-2xl`) can be wider
than a phone card with IDR. They step their font size down with `useFitLevel`
(3xl → 2xl → xl; 2xl → xl → lg), and as a last resort wrap anywhere
(`[overflow-wrap:anywhere]`) instead of overflowing. The summary rows (Balance
today, Rate today) wrap: the label block is `min-w-0 flex-1 basis-40`, the figure
block `ml-auto`; when both cannot share a line the figure moves under the label,
right-aligned (`flex-wrap`), instead of squeezing the label into a narrow column.

### Loan card

`Figure` becomes `flex flex-wrap` with the value `ml-auto min-w-0 text-right`: a
value that cannot sit beside its label moves under it, right-aligned. Values made
of parts joined by " · " render each part as a `whitespace-nowrap` span with
breakable separators, so "amount · date" puts the date on its own line before the
amount itself would be broken. Today's text already has breakable spaces, but an
amount like "5 952 535 700,00 IDR" (non-breaking group marks) is one long word;
the parts make the break fall at the separator.

### Shared code

`web/src/features/debts/useDebtTableFit.ts`:

```ts
useDebtTableFit(currency: CurrencyDto | undefined, contentKey: string): {
  level: 0 | 1 | 2 | 3
  stacked: boolean            // level >= 2
  ref: (el: HTMLElement | null) => void   // the table's wrapper div
  cell: (amount: string) => string        // cellMoney at FIT[level], no symbol
  title: (amount: string) => string | undefined // exact text when cell() differs
}
```

with `FIT = [0, 1, 1, 2]` mapping the debt level to `cellMoney`'s fit, the recipe
and language folded into the content key. A pure `debtCell(amount, currency,
level, money)` is exported for unit tests. The tables pass the key built from
their rendered rows.

## Out of scope

- Reports show amounts in the user's base currency; the sweep found nothing there.
- Settings form inputs show raw digits; they fit at 360 px.
- No server change, no new API field, no new catalogue key.

## Tests

- Unit (`debtCell`): each level's output for an IDR billion, a CAD thousand,
  999.49 / 999.50 / 999.99 and their negatives (the `cellMoney` threshold), a
  zero-decimal currency; `title` only when the text differs from exact.
- `useDebtTableFit` with faked layout (as `useFitLevel.test.tsx` fakes
  `clientWidth` / `scrollWidth`): steps 0 → 1 → 2 → 3 as the needed width
  shrinks; a content-key change restarts the pass.
- `DebtReviewScreen.test.tsx`: payment cells carry no currency symbol and the
  heading names it once; with `useFitLevel` mocked to level 2, the header has no
  Date cell, each payment renders a date row and an amounts row, and the
  "Recorded" and "Show N more payments" rows span the amount columns.
- `DebtBalanceTab` / rate card: no symbol in table cells; the "Amount borrowed"
  and "from your loan's terms" notes render in their own span under the date;
  stacked layout with the delete button on the amounts row.
- Manual (demo, recorded in the PR): CAD with a space-grouped, symbol-after format at 402 and 360
  px, IDR at 390, 360 and 320 px, light and dark, Overview with future payments
  open and unfolded, Balance with statements and rate changes; an overlap /
  off-screen checker reports nothing, and the screenshots show which level each
  table took.

Known limit (unchanged from Budget and Plan): on a phone the exact amount of a
shortened cell is only in its `title`; whole units lose only the cents, and the
short form is the last level. Raised for Budget before and left as is.

## Regression plan

Update the 📱 review-screen items in `docs/regression-test-plan.md`: Overview
(payments table without symbols, currency in the heading, fits a 360 px phone
with billions: whole units, then the date on its own line, then short forms;
never wider than the screen; large headline amounts shrink), Balance tab (summary
wraps, notes under the date, tables without symbols, same fitting), Rate changes
(note under the date).

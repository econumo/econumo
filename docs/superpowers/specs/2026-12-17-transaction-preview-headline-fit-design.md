# Transaction preview: the headline amount fits a narrow phone

## Problem

The transaction preview (the phone sheet that opens on a tap on a transaction
row, and the desktop dialog) centres the amount in a row with one control
beside it:

- a hand-entered transaction: the 44 px **Make recurring** button (a two-arrow
  icon), with a 44 px spacer on the opposite side that keeps the amount
  optically centred;
- a transaction posted from a template: a 24 px recurring glyph with a 24 px
  spacer;
- otherwise nothing.

The amount is `text-2xl` and never shrinks. On a 320 px phone the sheet body is
288 px wide (`px-4`); the button, its spacer and two 8 px gaps take 104 px,
which leaves about 184 px for the amount. A long figure does not fit, so the
row grows past the sheet's padding and the button runs to the screen edge or
past it. Example: an income of +1 500 000 000,00 IDR is about 250 px wide at
`text-2xl`, and its Make recurring button ends at 336 px on a 320 px screen.
At 360 px and wider ordinary amounts fit.

## Change

The hero row steps through four renderings, the first that fits wins
(`useFitLevel`, already on main):

| level | layout | amount size |
| --- | --- | --- |
| 0 | row: spacer · amount · control (today) | `text-2xl` |
| 1 | row | `text-xl` |
| 2 | stacked: amount on its own line, the control centred under it, no spacer | `text-xl` |
| 3 | stacked | `text-lg`, may break anywhere |

- Stepping the font first keeps the familiar row for most amounts; stacking
  frees the 104 px only when one step is not enough. The last level allows a
  break inside the figure rather than painting past the sheet (the same rule
  the debt headlines use).
- The stacked control keeps its size and its place in the tab order (after the
  amount); only its position changes.
- Without a control, levels 2 and 3 differ from 1 only in size: the spacer is
  absent anyway.
- The measured element is the hero row's wrapper, whose width is the body's
  and does not change between levels. Measuring the amount itself would make
  it wider when it stacks, which `useFitLevel` reads as "the box grew" and
  restarts the pass: a loop. The overflow check reads the amount span inside
  the wrapper (`scrollWidth > clientWidth + 1`); the amount is `min-w-0
  whitespace-nowrap` (until level 3) so a figure too wide shows as overflow
  instead of widening the row.
- `contentKey` is the formatted headline plus which control is present, so a
  different transaction or a control appearing starts a new pass.

Normal amounts at 360 px and wider, and on the desktop dialog, render exactly
as today (level 0).

### Decided without asking

- The task text calls the control a "currency switch". There is no currency
  switch in the preview; the only control beside the amount is Make recurring,
  whose icon reads like a switch. Reproduced at 320 px with synthetic data: it
  is that button.
- `FitText` from the open debt-details branch is not used: it is not on main,
  and a component that only steps font size cannot express the stacked
  layout. The hook it wraps is on main and is used directly.

## Scope

`web/src/features/transactions/ViewTransactionDialog.tsx` only (the recurring
dialog and budget rows reuse this body, so they get the same behaviour).

## Tests

- Unit (jsdom has no layout, so widths are stubbed as in
  `useFitLevel.test.tsx`): level 0 renders the row with the spacer and
  `text-2xl`; an amount that overflows at levels 0 and 1 renders stacked with
  no spacer, and the Make recurring button still works; the posted-from-template
  glyph stacks the same way.
- Browser: 320 px and 360 px with a billions-sized IDR amount and an ordinary
  one, hand-entered and posted-from-template.
- Regression plan: a line under the transaction preview item.

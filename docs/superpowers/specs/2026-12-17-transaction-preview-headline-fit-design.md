# Transaction preview: the headline amount fits a narrow phone

## Problem

The transaction preview (the phone sheet that opens on a tap on a transaction
row, and the desktop dialog) centres the amount in a row with one control
beside it:

- the 44 px **Make recurring** button (a two-arrow icon), with a 44 px spacer
  on the opposite side that keeps the amount optically centred. It shows when
  the caller offers the action, the transaction has no template behind it, no
  write is waiting for it and the app is online (`showMakeRecurring`);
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
- The measured element is the hero row's wrapper. Today that row is an
  intrinsically sized flex item of the `items-center` hero column, so it gets
  `w-full` (and `justify-center` to keep short amounts centred): its width is
  then the body's and does not change between levels. Measuring the amount
  itself would make it wider when it stacks, which `useFitLevel` reads as "the
  box grew" and restarts the pass: a loop.
- The overflow check (a custom `overflows` for the hook) reads the amount span
  inside the wrapper: `scrollWidth > clientWidth + 1`. For that to report a
  figure too wide instead of letting it widen the row, the amount is
  `min-w-0 max-w-full whitespace-nowrap` at levels 0-2, in the row (where it
  may shrink as a flex item) and stacked (where `max-w-full` caps it at the
  wrapper's width; the stacked wrapper is `flex-col items-center`).
- Level 3 is never measured (the hook stops at the last level), so CSS alone
  keeps it inside: `whitespace-normal` plus `[overflow-wrap:anywhere]` within
  `max-w-full`. Amounts are formatted with non-breaking spaces, so only
  `anywhere` lets them break.
- `contentKey` is the formatted headline plus which control is rendered
  (`showMakeRecurring`, `isPostedFromRecurring`): a control appearing or going
  (going offline, a write settling) changes the width the amount has without
  resizing the wrapper, so it must start a new pass. Two transactions with the
  same headline and control lay out the same, so sharing a key is fine.
- The hook restarts from level 0 only when the wrapper grows by more than
  24 px (or on new content or a font load). A sheet stacked at 320 px and then
  widened by less than that stays stacked until reopened; accepted, as for the
  debt tables.
- Without a control, level 2 renders like level 1 (there is nothing to move);
  the extra pass costs one layout and is not special-cased.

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
dialog and budget rows reuse this body, so they get the same behaviour). The
account cards under the hero repeat the amount at `text-sm` beside a
truncating account name; at 320 px they fit a billions-sized amount, so they
are not changed here.

## Tests

- Unit (jsdom has no layout, so widths are stubbed as in
  `useFitLevel.test.tsx`): level 0 renders the row with the spacer and
  `text-2xl`; level 1 keeps the row and spacer at `text-xl`; an amount that
  overflows at levels 0 and 1 renders stacked with no spacer, and the Make
  recurring button still works (and stays disabled when `canChange` is false);
  the posted-from-template glyph stacks the same way; an amount that overflows
  everywhere ends at level 3 with the break-anywhere class.
- Browser: 320 px and 360 px, and the desktop dialog, with a billions-sized IDR
  amount and an ordinary one, with the button and with the template glyph;
  check from bounding boxes that the amount and the control stay inside the
  sheet body's padding. An amount long enough to reach level 3 (a long
  custom currency code) is checked to wrap inside.
- Regression plan: a line under the transaction preview item.

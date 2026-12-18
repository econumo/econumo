# Hidden-account transfer alignment on the account page

## Problem

On the desktop account page (`web/src/features/accounts/AccountPage.tsx`) every row ends
with a ⋮ menu (`Button size="icon"`, i.e. `size-8`, `mt-0.5`). The menu renders only when
`canTouchRow(transaction)` holds. A transfer whose other account the viewer cannot see
(on a shared account, the other side is an account not shared with them; the row reads
"Transfer from [Hidden account]") fails that check, so it renders no menu and nothing
takes its place. The row's flex content then stretches into the menu's column and its
amount sits at the right edge, 32 px to the right of every other amount.

## Fix

When the row is on desktop (`!isCompact`) and has no menu, render an invisible placeholder
of the menu's box: `<span className="mt-0.5 size-8 shrink-0" aria-hidden="true" />`. It
reserves the column for every row without a menu (whatever the reason `canTouchRow`
fails), so the fix is not specific to hidden transfers. On compact (phone) layouts rows
have no menu column at all, so no placeholder is rendered there.

The placeholder is not focusable and hidden from assistive technology; the row's click
target (the preview) is unchanged.

## Tests

- `AccountPage.test.tsx`: on desktop, a transfer from an account not in the viewer's list
  has no `actions <id>` button and has an `aria-hidden` placeholder carrying the menu
  button's size classes; a row with a menu has no placeholder. On compact, no row has a
  placeholder.
- Manual (headless Chromium, two users, a shared account): the right edges of the amount
  cells of the hidden-transfer row and a row with a menu are equal.
- `docs/regression-test-plan.md`: a desktop item for the alignment.

## Out of scope

Whether such rows should get a menu at all (they are read-only to this viewer by design).

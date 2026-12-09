# Showing account type and credit left

Status: approved 2026-12-08.

## Why

Accounts gained a type (`none`, `checking`, `savings`, `credit_card`) and an optional limit
(overdraft for checking, credit limit for cards) in #573, but both are visible only inside the
account dialog. People want to see at a glance how much money is still left on a card or an
overdraft, without the account list taking more space or losing its calm look.

## Goals, non-goals, anti-goals

- Goal: on the phone home tiles and the desktop sidebar, see how much is left on any account
  with a limit, and whether it is near or over the limit.
- Goal: see each account's type where it helps (tile footer, account page, Settings).
- Non-goal: account pickers in the transaction dialog, budgets, reports, MCP.
- Anti-goal: tiles of different heights; colour on text; three different wordings for one idea;
  anything that crowds the tile.

## Approaches considered

Explored in a throwaway spike in the real UI with Codex reviews (2026-12-08):

1. Corner figure: today's tile, with "700.00 $ / left" in the empty top-right corner. Kept the
   familiar tile but collided with the shared-account avatars.
2. Two zones: identity row on top (icon, name, avatars), money at the bottom. Truncated names on
   shared accounts.
3. Ledger rows (one column) and a 148px financial face: readable but half the density or 37%
   taller.
4. **Financial face at today's height (chosen)**: name, balance, "left" line, then a footer with
   the icon, the type and the avatars. Reads top to bottom, never truncates the name for
   avatars, gives the type a home at no extra height.

## The phone tile (approved)

Fixed height 108px for every account (`h-[108px]`, the current tile height), 2-column grid as
today.

```
┌──────────────────┐
│ Visa             │  name: text-sm, one line, truncated
│ -300.00 $        │  balance: text-sm font-medium, muted
│ 700.00 $ left    │  left line: text-[11px], muted-foreground at 50%
│                  │
│ ▭ Credit card ○○ │  footer: icon text-xl, type text-[11px] muted, avatars right
└▰▰▰▰──────────────┘  4px strip on the bottom edge, clipped by the corners
```

- **Left line**: `available = limit + balance`. Shown for credit cards with a limit, and for
  checking accounts with an overdraft limit only while the balance is below 0. One wording:
  "{amount} left". Over the limit: "{amount} over limit" with the amount positive, at the
  regular muted grey (not the 50% one) so the only warning in words stays readable.
  Otherwise the line's slot is empty, so the balance sits at the same place on every tile.
- **Strip**: the same accounts get a 4px bar along the tile's bottom edge, its fill = used / limit
  (capped at full, no artificial minimum). Grey normally, amber at 90% used or more, red over the
  limit. It is the only coloured element; all text stays grey.
- **Footer**: the account icon (20px), then the type name for `checking`, `savings`,
  `credit_card` (nothing for `none` or an unknown kind), truncated first; shared accounts show
  the owner and members as 20px avatars on the right. The old top-right avatar cluster goes.
- **Credit card without a limit**: no left line, no strip; the footer still says "Credit card".
- **Accessibility**: the strip is decorative; the tile's accessible name includes the left line
  and "shared". The over-limit state is never colour-only (the words say it). No warning icon anywhere: words only.

## Desktop sidebar rows (chosen)

Rows keep their layout and height (icon square, name, balance). No strip, no icon, no type label
(the sidebar is for scanning).

```
▣  Visa
   -300.00 $ · 700.00 $ left          left part: text-[11px], muted-foreground at 40%
▣  Store card
   -1,050.00 $ · 50.00 $ over limit   over limit: same size, muted-foreground at 70%
```

- The same accounts as the tile's left line; the part after the dot wraps under the balance on
  a narrow sidebar rather than truncating either amount.
- Selected (magenta) row: white at 45% for "left", 70% for "over limit".
- Over the limit is told by words only; the slightly stronger grey keeps it readable.

## Account page header (chosen, desktop and phone)

The same pattern as the sidebar, spelled out:

```
VISA ▣ ○○
Credit card                                  type: text-xs muted, under the name
-300.00 $ · 700.00 $ left of 1,000.00 $      after the balance: text-[13px], muted at 70%
```

No strip in the header: the words carry it.

- Over the limit: "-1,050.00 $ · 50.00 $ over the 1,000.00 $ limit" (checking: "over the
  500.00 $ overdraft").
- A checking account in the black: "2,340.50 $ · Overdraft 500.00 $".
- A card without a limit, and every other account: the type line only.
- Phone: the same text on its own line under the balance (text-xs, muted at 70%), with no
  dot. Desktop keeps it on the balance line after the dot, wrapping under it if the window is
  narrow; amounts never truncate.
- Accounts of kind `none` show no type line.

## Settings → Accounts list (chosen)

The secondary line becomes "{balance} · {type} · limit {limit}" (checking: "overdraft
{limit}"), parts omitted when unset.

## Constraints

- Amounts are never truncated; long amounts use the existing long-number fitting. The type
  label truncates first.
- New strings go through i18n in all 11 catalogues ("{amount} left", "{amount} over limit",
  "{amount} left of {limit}", "{amount} over the {limit} limit", "{amount} over the {limit}
  overdraft", "Overdraft {amount}", "limit {amount}", "overdraft {amount}").
- Display only: no new write, so no analytics event and no offline gating.
- `docs/regression-test-plan.md` gets items for the tile, sidebar, header and Settings states
  (plain, card, near limit, over limit, card without limit, overdraft in use / unused, shared).
- Dark mode: the same tokens; amber and red strips stay legible.

## Left to the builder

- Sharing the availability math between the tile, sidebar and header (one helper next to the
  account queries).
- Exact pixel spacing inside the 108px budget, verified with long names, long amounts and the
  longest locale.

# Number format: one amount helper, regional output

Status: draft, awaiting owner approval (2026-12-08).

## Why

Amounts look different from screen to screen, and every one of them is written in one
hard-coded style: `1,234.56 $` (comma groups, dot decimals, symbol after) in every language.
The owner wants two things together:

1. **Consistency**: one helper behind every amount the app shows, so two screens never write
   the same figure differently, and the short forms (`1.2M`) come from the same place.
2. **Regional friendliness**: amounts follow the reader's conventions: separators, grouping,
   and where the currency symbol goes (`$1,234.56`, `1.234,56 €`, `1 234,56 ₽`, `1'234.56 CHF`).

Low-balance notifications (Telegram, web push) must read exactly like the app.

## Goals

- A per-user **Number format** setting, stored on the server, used by every device and by
  notifications.
- One SPA helper that formats every amount from that setting, including the short forms.
- Server notification text formatted from the same setting, identical to the app's output.

## Non-goals

- CSV export (stays plain machine-readable numbers), emails, MCP tool output.
- Typing amounts with thousands separators. Amount fields keep accepting what they accept today.
- A symbol position stored per currency. The region decides it, not the currency.
- Short forms on the server.

## Anti-goals (failure even if it "works")

- A notification that writes an amount differently from the app for the same user.
- A short form that hides a sign or makes a nonzero amount read 0, or rounds across a
  boundary (the existing rules below must survive the merge).
- A screen that fit its numbers before and now overflows or truncates them.

## Approaches considered

1. **Each stack uses its own library** (browser `Intl` in the SPA, `golang.org/x/text` in Go).
   Every region, little code, but two rule data sets and Go's weak currency formatting, so
   Telegram can drift from the app with nothing to catch it.
2. **Our own format table** (JSON embedded by both stacks, ~30 regions, one shared test
   vector file). Identical everywhere, but the picker is limited to the listed regions and short
   forms need suffixes in all 11 catalogues.
3. **The browser works out the format and the server stores it** (chosen). The browser derives
   a small *recipe* (separators, grouping, symbol position) from `Intl` for a locale tag and saves
   it with the tag. Both stacks apply that recipe with the same rules. Every region is available,
   server text matches the app by construction, and Go needs no rule data.

Owner picked 3.

## Design

### The stored setting

User option `number_format` (in `users_options`, no migration). Its value is JSON:

```json
{"locale":"de-CH","decimal":".","group":"’","groupSizes":[3],"minGrouping":1,"symbol":"after","space":true}
```

- `locale`: the BCP 47 tag the user chose (or that was captured). The SPA uses it for short
  forms and percentages through `Intl`.
- `decimal`, `group`: the marks. `group` may be empty (no grouping).
- `groupSizes`: `[3]`, or `[3,2]` for Indian-style grouping (`12,34,567`).
- `minGrouping`: `1`, or `2` where the locale groups only from five digits (`pl-PL`, `es-ES`
  write `1234,56` but `12 345,67`).
- `symbol`: `before` | `after`; `space`: whether a space separates symbol and number.

Route `POST /api/v1/user/update-number-format` (owner of the option: `user` feature), body = the
object above. Server validation (hand-written `Validate()`): locale is a well-formed tag of at
most 35 characters; `decimal` is `.` or `,`; `group` is one of `,` `.` space, U+00A0, U+202F,
`'`, U+2019, or empty; `decimal` ≠ `group`; `groupSizes` is `[3]` or `[3,2]`; `minGrouping` is 1 or
2; `symbol` is one of the two values. Stored values that fail validation on read are treated as absent. The route is on
the readonly allowlist (like `update-ai`). The user DTO already returns options, so the SPA reads
it from the user query.

### Capture

Owner's rule: **store the browser's format when the option is empty, then rely on the stored
value.**

- When the signed-in app has the user loaded and `number_format` is absent, it derives the recipe
  for `navigator.language` and saves it, once. A tag without a region (`en`) is resolved the way
  `Intl` resolves it.
- After that, the stored value is used on every device. There is no live "Automatic" option.
- Until a user has opened the app once after release, the server has no recipe. Notifications then
  keep today's exact output (builder call: no regression for users who never return).
- The SPA, before the capture lands (first paint, offline first start), formats with the recipe
  derived from `navigator.language` in memory.

### Deriving the recipe (SPA)

From `Intl.NumberFormat(locale).formatToParts(-1234567.891)`, the same for `1234.5` (for
`minGrouping`), and a currency-style call (`style: 'currency', currency: 'EUR'`): read the decimal
and group parts, the group sizes from the integer parts, and whether the currency part precedes
the number and whether a literal space sits between them.

Builder calls, from the review:
- Derivation always uses Latin digits (`-u-nu-latn` on the tag), so `ar-EG` and other
  non-Latin numbering systems still produce `.`/`,` marks. If a derived recipe still fails the
  server's validation, the `en-US` recipe is used and saved with the user's tag (capture saves it
  once, never retries on every load).
- Browsers' data differ in small ways (`'` vs `’` for `de-CH`). The recipe saved is the one the
  browser that saved it produced. Every device then applies that stored recipe, so all devices
  agree; nothing re-derives it. One function, unit-tested over a set of locales (`en-US`, `de-DE`, `de-CH`, `fr-FR`,
`ru-RU`, `en-IN`, `ja-JP`, `pt-PT`, `nl-NL`, `pl-PL`, `zh-CN`) with their expected recipes.

### Applying a recipe (both stacks, same rules)

`apply(amount, recipe, currency)`: round to the requested decimals (the caller's rule, as today),
group the integer part by `groupSizes`, join with `decimal`, place the currency **symbol** per
`symbol`/`space`, and put the minus sign first (`−$1,234.56`, `−1.234,56 €`). The minus is U+2212
in both stacks (builder call; reports already use it). A zero has no sign. Grouping starts at four digits when `minGrouping` is 1, at five when it is 2.

Space between symbol and number (builder call): a space is always used when the symbol's edge
next to the number is a letter (`CHF 1,234.56`, `1 234,56 zł`, user symbols like `BTC`), as `Intl`
itself does; otherwise the recipe's `space` decides (`$1,234.56`, `1.234,56 €`).

Shared test vectors (a JSON file next to the SPA helper, read by a Go test too, as
`web/src/lib/decimal_vectors.json` is) pin identical output on both sides: amount, recipe,
symbol, decimals → expected text.

### SPA helper

One module (`web/src/lib/money.ts` reworked) and one hook that reads the user's recipe. It replaces
`moneyFormat`, `useMoney`, `useCompactMoney`, `cellMoney`'s formatting, `cutForms` and
`compactAmount`. The API is the builder's call; it must offer:

- exact form (currency decimals, or the extra-digits behavior `moneyFormat` has today where a
  caller asks for it), with or without the symbol;
- whole-units form;
- short form (`1.2M`, `1,2 млн`) via `Intl` compact notation, with the symbol placed per the
  recipe. The digits and decimal mark are rewritten to the recipe's (built from `formatToParts`),
  so a short form never uses different marks from the exact form beside it. The suffix words
  (`M`, `Mio.`, `млн`) follow the **UI language**, not the format region: words are language,
  marks are region (builder call). Percentages likewise: `Intl` on the UI language, marks from
  the recipe;
- a signed form (`+`/`−`), like `signedMoney`.

Rules carried over unchanged:
- every form starts from the amount rounded as the exact form shows it;
- only amounts of a thousand or more lose decimals or get shortened;
- a short form is used only where it is shorter than the whole form;
- below one unit, the exact form is shown (never `0` for a nonzero amount);
- an amount that rounds to zero carries no sign.

Each screen keeps deciding *when* to shorten (Budget/Plan fit levels, Reports `CutAmount`,
Net worth fit levels). Only the formatting moves into the helper. All ~58 `moneyFormat` call
sites and the `Intl.NumberFormat(i18n.language, …)` amount/percent calls (CSV import previews,
debt rates, reports percent, subscription banner) move to the helper. `cutForms` today recovers the
number by stripping `,` from formatted text; it must work from the decimal amount instead.

Amount input: `canonicalAmountText` and the calculator keep accepting what they accept today.
Where a field is pre-filled from a formatted amount (account dialog, debt form), it is pre-filled
in a form those parsers read back. The builder checks that a `1.234,56` or `1 234,56` user can
open and save each such form unchanged.

### Server

`internal/notification/message.go` `formatMoney`/`formatNeeded` take the recipient's recipe (read
with the other per-recipient settings) and apply it, with the currency **symbol** instead of the
code, matching the app (builder call). Without a recipe: today's output, unchanged. The Inbox list
API keeps returning plain decimal strings (the SPA formats them).

### Settings → Profile

A **Number format** row under Preferences, right after Language, whose value is a sample:
`1.234,56 €`-style, built from the stored recipe and the user's default currency. It opens a
searchable picker (`rankByName`) of locale tags. Each entry shows the region name in the UI
language (`Intl.DisplayNames`), the language where a region has several (`Schweiz (Deutsch)`,
`Suisse (français)`), and a sample amount. The list is a curated set of common language-region
tags shipped in the SPA, plus the user's current tag if it isn't in it. Choosing one derives the
recipe and saves it. Disabled offline (`useOnline`).

### Rules-for-every-change items

- Analytics: `appNumberFormatChange` fired when the user picks a format (not on capture).
- i18n: row label, picker title, search placeholder in all 11 catalogues.
- Offline: the picker reads `useOnline`.
- Regression plan: a Number format item (capture, change, app-wide effect, Telegram/push text) and
  updated wording wherever an item quotes an amount's exact look.
- API parity golden for the new route; `middleware` readonly allowlist test.

## Left to the builder

- The helper's exact API and file split; the curated locale list.
- Order of the call-site migration (one PR is fine; screens with fit logic need a visual check
  with long amounts and a `de-DE`/`ru-RU`/`en-IN` recipe).

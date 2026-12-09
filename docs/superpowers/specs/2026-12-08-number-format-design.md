# Number format: one amount helper, regional output

Status: implemented, revised after Codex review rounds 1-4 (2026-12-09).

## Why

Amounts look different from screen to screen, and every one of them is written in one
hard-coded style: `1,234.56 $` (comma groups, dot decimals, symbol after) in every language.
The owner wants two things together:

1. **Consistency**: one helper behind every amount the app shows, so two screens never write
   the same figure differently, and the short forms (`1.2M`) come from the same place.
2. **Regional friendliness**: amounts follow the reader's conventions: separators, grouping,
   and where the currency symbol goes (`$1,234.56`, `1.234,56 €`, `1 234,56 ₽`, `1'234.56`).

Low-balance notifications (Telegram, web push) must read exactly like the app.

## Goals

- A per-user **Number format** setting, stored on the server, used by every device and by
  notifications.
- One SPA helper that formats every displayed amount from that setting, including the short
  forms and the percentages.
- Server notification text formatted from the same setting, identical to the app's output.

## Non-goals

- CSV export (stays plain machine-readable numbers), emails, MCP tool output, the Inbox list API
  (keeps returning plain decimal strings).
- Typing amounts with thousands separators. Amount fields keep accepting what they accept today.
- A symbol position stored per currency. The region decides it, not the currency.
- Short forms on the server.
- Changing *when* any screen rounds or shortens. Only *how* the result is written changes.

## Anti-goals (failure even if it "works")

- A notification that writes an amount differently from the app for a user with a stored format.
- Saving a form changes an amount the user didn't touch (sign, digits, or value).
- A short form that hides a sign or makes a nonzero amount read 0, or rounds across a boundary
  because the amount went through a float.
- A screen that fit its numbers before and now overflows or truncates them, including right
  after the format changes.
- An automatic capture overwriting a format the user picked.

## Approaches considered

1. **Each stack uses its own library** (browser `Intl` in the SPA, `golang.org/x/text` in Go).
   Every region, little code, but two rule data sets and Go's weak currency formatting, so
   Telegram can drift from the app with nothing to catch it.
2. **Our own format table** (JSON embedded by both stacks, ~30 regions, one shared test
   vector file). Identical everywhere, but the picker is limited to the listed regions and short
   forms need suffixes in all 11 catalogues.
3. **The browser works out the format and the server stores it** (chosen by the owner). The
   browser derives a small *recipe* (separators, grouping, symbol position) from `Intl` for a
   locale tag and saves it with the tag. Both stacks apply that recipe with the same rules. Server
   text matches the app by construction, and Go needs no rule data.

## Design

### The stored setting

User option `number_format` in `users_options` (VARCHAR(256), no migration). Its value is the
canonical JSON of the recipe, keys in this order, every key required:

```json
{"locale":"de-DE","decimal":",","group":".","groupSizes":[3],"minGrouping":1,"symbol":"after","space":true}
```

- `locale`: canonical BCP 47 tag, language, optional script, region, no extensions (`de-DE`,
  `en-IN`, `sr-Latn-RS`).
- `decimal`, `group`: the monetary marks. `group` may be empty (no grouping).
- `groupSizes`: `[3]`, or `[3,2]` for Indian-style grouping (`12,34,567`).
- `minGrouping`: `1`, or `2` where the locale groups only from five digits (`pl-PL`, `es-ES`
  write `1234,56` but `12 345,67`).
- `symbol`: `before` | `after`; `space`: whether a space separates a punctuation symbol (`$`,
  `€`) from the number.

The SPA adds `number_format` to its `UserOptions` key union and parses the string with the same
validation as the server; an invalid stored value is treated as absent on both stacks.

### Routes

One route, `POST /api/v1/user/update-number-format` (feature `user`), body:

```json
{"recipe": { ...as above... }, "onlyIfUnset": false}
```

- `onlyIfUnset: false` (the picker): writes the recipe.
- `onlyIfUnset: true` (automatic capture): writes only if the stored value is absent or invalid.
  The check and the write happen under the user row lock (`Repository.LockRow`), so a capture
  from a second device that lands after a manual pick changes nothing.
- Either way the response is the refreshed user (as `update-ai` returns), so the client adopts the
  value that won.
- Validation (hand-written `Validate()`): locale well-formed, language[-Script]-Region, at most 35
  characters; `decimal` is `.` or `,`; `group` is one of `,` `.` U+0020, U+00A0, U+202F, `'`,
  U+2019, or empty; `decimal` ≠ `group`; `groupSizes` `[3]` or `[3,2]`; `minGrouping` 1 or 2;
  `symbol` one of the two; `space` a boolean (missing = invalid, not false).
- On the readonly allowlist (like `update-ai`), with its middleware test. Swagger block, regenerated
  OpenAPI docs, API parity scenario and golden.

### Capture

Owner's rule: **store the browser's format when the option is empty, then rely on the stored
value.**

- Once per signed-in user per app start, when the user is loaded, online, and `number_format` is
  absent or invalid, the SPA derives the recipe for the browser's locale and sends it with
  `onlyIfUnset: true`. If it fails or the app is offline, it retries on reconnect (not in a loop).
- The browser tag is canonicalised: `Intl.getCanonicalLocales`, extensions dropped, and a missing
  region filled by `new Intl.Locale(tag).maximize()` (`en` → `en-US`, `ru` → `ru-RU`). If the result
  is still invalid or over 35 characters, `en-US` is used.
- Until the stored value is known (first paint, offline first start), the SPA formats with the
  in-memory recipe for the browser locale. Users with no stored recipe get today's notification
  text unchanged. Parity between app and notifications is guaranteed for users with a stored
  recipe.
- Cache merging: the session remembers the `number_format` value of its latest *successful*
  format save (manual or capture). Every write of the user into the cache (format saves, and the
  name, default-currency and other profile saves that replace the whole user) keeps that value
  over an older one in the response, so no older response undoes a pick on screen. A failed save
  refetches the user to learn the winning value.
- Capture must not reset any open form: every form that seeds its draft from the user object
  (Profile name, account dialog, budget dialog, envelope dialog, and any other found while
  migrating) seeds on open or on a change of the edited record, not on every user change. Tested
  with a delayed capture while typing.

### Deriving the recipe (SPA)

All probes use `Intl.NumberFormat(locale, { numberingSystem: 'latn', style: 'currency', currency:
'USD', currencyDisplay: 'narrowSymbol' })`, so the marks are the **monetary** ones (`de-AT` groups
money with `.`, plain numbers with a space; `fr-CH` uses `.` for money) and the spacing comes from a
punctuation symbol (`$`), not a letter code:

- `formatToParts(-1234567.5)`: decimal and group marks, `groupSizes` from the integer parts, whether
  the currency part comes before or after the number.
- `formatToParts(1234567.5)` (positive): whether a literal sits between symbol and number. Spacing
  comes from the positive probe because some locales drop the space next to a minus (`de-CH`
  gives `$-1'234.50` but `$ 1'234.50`).
- `formatToParts(1234.5)`: `minGrouping` (2 when `1234` is not grouped).
- If the derived recipe fails validation, the `en-US` recipe is used with tag `en-US`.

Browsers differ in small ways (ICU versions give `de-CH` `'` or `’`, the symbol before or after).
The recipe saved is what the saving browser produced; every device then applies that stored
recipe, so all devices agree. Nothing re-derives it after saving.

Tests: derivation over real locales (`en-US`, `de-DE`, `de-AT`, `de-CH`, `fr-CH`, `fr-FR`, `ru-RU`,
`en-IN`, `es-ES`, `es-MX`, `pl-PL`, `ja-JP`, `ar-EG`) checks the recipe shape and the
monetary-vs-plain distinction loosely enough to survive ICU updates; byte-exact output tests use
fixed recipes (below).

### Applying a recipe (both stacks, same rules)

`apply(amount, recipe, label, decimals)` where `amount` is a decimal string, never a float:

1. Round to `decimals` (the caller's rule, unchanged from today) as a decimal string.
2. Group the integer part by `groupSizes`, only when it has at least `3 + minGrouping` digits.
3. Join with `decimal`.
4. Place the label: before or after per `symbol`. Separator: U+00A0 when the label's edge next to
   the number is a letter or digit (`CHF 1,234.56`, `1 234,56 zł`, `BTC`), else U+00A0 when
   `space`, else nothing (`$1,234.56`, `1.234,56 €`).
5. Sign first: `−` (U+2212) before everything (`−$1,234.56`, `−1.234,56 €`). An amount that rounds
   to zero carries no sign. A signed form puts `+` there instead for positives.

The **label** comes from `label(symbol, code)`, one rule on both stacks: the symbol with control
and bidirectional-format characters removed (as notification names are cleaned today), trimmed;
empty after cleaning → the code. Every formatter receives both symbol and code (report formatters
included), never a pre-chosen string. Callers that show a code (Apple Wallet queue rows,
external currencies) pass the code as the label.

**One physical vectors file**, `web/src/lib/money_vectors.json`, imported by the Vitest suite and
read by a Go test by relative path: amount, recipe, symbol, code, decimals, signed → expected text
(label resolution included, with a symbol that cleans to empty). It
covers grouping (`[3]`, `[3,2]`, `minGrouping` 2), every group mark, letter and punctuation labels,
both positions, zero and negative zero, rounding, and bidi/control labels. Legacy notification
text keeps its own Go assertions.

### SPA helper

`web/src/lib/money.ts` reworked, with one hook (`useMoneyFormat`) that returns formatters bound to
the user's recipe and UI language. It replaces `moneyFormat`, `useMoney`, `useCompactMoney`,
`compactNumber`, `cellMoney`'s formatting, `cutForms`, `compactAmount` and `percent`. The API's
naming is the builder's call; it must offer:

- **exact**: the currency's decimals, or `moneyFormat`'s current extra-digits mode where a caller
  uses it today, with or without the label;
- **whole**: whole units;
- **short**: `Intl` compact notation on the **UI language** (its scale and words: `1.2M` in English,
  `1,2 млн` in Russian; words follow the language: shown to the owner, not objected to), with the numeric part rewritten
  through the recipe (decimal mark and grouping, so a German axis never shows `12.345` next to a
  US-formatted amount), label placed per the recipe.
  Input is the decimal string **as the caller displays it** (already rounded to the caller's
  precision, so Plan's `1049.99999999` shown as `1050` shortens to `1.1K`), never a `Number()`.
  Ordinary rounding may promote the unit (`999950` → `1M`); that is correct rounding, allowed. When
  shortening would make a nonzero amount read 0 (a chart tick of `0.04`), the exact form is used;
- **signed**: `+`/`−`, like `signedMoney`;
- **parts**: the ordered pieces (sign, number, label, separator) for rows that style the label
  separately (`TransactionRow`);
- **percent**: `Intl` percent on the UI language with explicit precision modes for each current
  caller (debt rates two decimals, report changes as `percent()` today, sale percent), numeric part
  through the recipe. Where a catalogue string already carries `%` (the sale banner, report
  `spending_top` share, Cash flow `saved_rate`), a number-only form is passed;
- **editable**: the value for pre-filling an input: ASCII `-`, no grouping, `.` decimal, every
  stored digit. This is what transaction, transfer, recurring and import seeds use, never a
  display form. Onboarding's balance prefill keeps its locale-aware format paired with its own
  parser.

Each screen keeps its current policy for when to round or shorten, thresholds included (account
tiles drop decimals under a thousand, report cards use whole units, Budget cells test the
whole-rounded amount against 1,000, account credit keeps a real 0.001 overage, Net worth's Change
is computed as today). Only the writing moves into the helper. Sign changes use decimal negation,
not unary `-` on a number (budget and report transaction dialogs). `cutForms` works from the
decimal amount, not by stripping `,` from text.

**Call sites in scope**: every `moneyFormat`/`useMoney`/`useCompactMoney`/`compactAmount`/
`cellMoney`/`percent` caller; every `Intl.NumberFormat(i18n.language, …)` used for an amount or
percent (CSV import previews and summaries, debt rates, subscription banner); and screens that
assemble a sign or label around a number themselves (`TransactionRow`, CSV `accountView`, Apple
Wallet `QueueSections`, the currency settings rate caption that prints `rate.rate`). Their JSX and
translation placeholders move with them. Unsigned global transfers and the correct account side on
cross-currency transfers stay as they are.

**Paste and parsing.** One shared function, `parseAmountInput(text, recipe, { raw })`, is the
only way pasted text becomes an amount in any money input: the Plan grid and its open cell editors,
the calculator input (account balance, transaction, recurring), and the debt and credit-limit
fields. It validates the whole text before stripping anything:

1. Empty text clears, as today; a formula (`=…` or an expression the calculator accepts today) is
   kept as today.
2. `raw`: the grid's own copy puts the editable form on the clipboard together with a private
   MIME type (`application/x-econumo-amount`); a paste carrying it is read as the editable form.
3. Without the mark, text that matches the editable form (`^-?\d+(\.\d+)?$`) is read as such
   **unless** it is also a valid grouped display under the recipe (`1.234` when the recipe groups
   with `.`): that text is ambiguous and rejected.
4. Otherwise it is parsed as the user's display form with the recipe: label and group marks
   removed, the recipe's decimal mark read as the decimal point, `−` or `-` as minus (`−1.234 ¥` in
   a `.`-grouping recipe is `-1234`; `−12,50 €` in a `,`-decimal recipe is `-12.5`).
5. Anything else, short forms included, is rejected.

`canonicalAmountText` (typed text in the debt and credit-limit fields) becomes recipe-aware: when the
recipe's decimal mark is `,`, a lone `,` is always the decimal mark (`1,234` is 1.234).

The calculator keeps a plain signed decimal literal verbatim on Enter and on both `=` paths
(typed and keypad) instead of evaluating it through a float, and the account dialog's Save
validation checks the decimal string, not a `Number` (`-0.00000001` is valid). Balance and other
seeds use the editable form. An untouched seeded `-1000000000.00000001` saves unchanged. Nothing
else in parsing changes.

**Search** (global search and the account page's search share one amount-key builder): keys are
generated from the signed decimal value and the recipe (the grouped display form, the ungrouped
form with the recipe's decimal mark, and the wire form), with `−` and `-` both accepted. Both
amounts of a transfer stay searchable, as today. The query tokenizer keeps a number written with
the recipe's group marks (`1 250,00`, with an ordinary or non-breaking space) as one term instead
of splitting it at the space. Removing every `,` from a display form is gone (it would make `12,50`
match `1250`; the existing regression test stays). The memoised transaction and recurring indexes
include the recipe in their keys.

**Layout after a change**: fit measurements include a stable recipe key (Budget fit key, the
Budget element sheet's measurement key, `useReportFit`, Spending Breakdown, account tile fit,
`CutAmount`), so changing the format at a fixed width re-runs the fit pass. The `exact('1')` and
`whole('1')` probes in report fit keys are replaced by the recipe key plus the currency's label and
precision.

**No floats on the way to the formatter**: chart data keep the original decimal strings beside
their numeric coordinates, and tooltips format the strings (Net worth, Spending). CSV previews and
summaries pass parsed decimal strings, not `Number`s, through a decimal-string formatter that keeps
their current precision (up to 20 fractional digits) instead of the eight-digit money path.

### Server

`internal/notification`:

- The payable amount and the shortfall are computed once as canonical decimals with today's rules
  (`formatNeeded` rounds up so `0.001` reads `0.01`, and filters float noise). The Inbox list API
  serialises those decimals exactly as today.
- The message renderer applies the recipient's recipe (read with the other per-recipient settings)
  through the Go `apply`, with the cleaned symbol as label. The account currency port carries the
  symbol alongside the code and decimals.
- No stored recipe: today's text, byte for byte (`12.50 USD`).

The message template is interpolated in one pass (`internal/infra/i18n` `T` replaces placeholders
by scanning the template once, never re-scanning inserted values), so a symbol such as `{needed}`
can't pull another value into the text.

Inbox: `LowBalanceSection` formats `amount` and `needed` with exactly the decimals the wire string
carries (the server already rounded them to the currency's current precision), so Inbox never
disagrees with push because of a cached currency. The list item gains additive `currencySymbol`
and `currencyCode` fields (golden updated), and the label comes from them, not from the day-old
currency cache. The list response also carries the user's effective `numberFormat` (the stored
recipe, or null), additively at list level, and the Inbox formats with it, so a format changed on
another device shows in the Inbox as soon as push uses it.

### Settings → Profile

A **Number format** row under Preferences, right after Language, whose value is a sample
(`1.234,56 €`-style) built from the stored recipe and the user's default currency. It opens a
searchable picker (`rankByName`) of locale tags. Each entry shows the region name in the UI language
(`Intl.DisplayNames`), the language where a region has several (`Schweiz (Deutsch)`,
`Suisse (français)`), and a sample amount. The list is a curated set of common language-region tags
shipped in the SPA (about 80), plus the user's current tag if it isn't in it. Only those are offered.
Choosing one derives the recipe in this browser and saves it with `onlyIfUnset: false`.
Disabled offline (`useOnline`). `appNumberFormatChange` fires after a successful manual save
(not on capture).

### Rules-for-every-change items

- Analytics: `appNumberFormatChange` (above).
- i18n: row label, picker title, search placeholder in all 11 catalogues.
- Offline: the picker reads `useOnline`; capture waits for the connection.
- Regression plan: a Number format item (capture, change, app-wide effect, Telegram/push text,
  paste of a negative, search by amount in a decimal-comma format) and updated wording wherever an
  item quotes an amount's exact look.
- Env vars: none.

## Left to the builder

- The helper's exact API names and file split; the curated locale list.
- Order of the call-site migration. Screens with fit logic need a visual check with long amounts
  and `de-DE`, `ru-RU`, `en-IN` recipes.

# Desktop: add world currencies — design

Date: 2026-12-20
Status: approved journey, pre-implementation
Supersedes: section 1b ("Currencies on a new desktop database") of
`2026-12-01-desktop-app-design.md`.

## Problem

A new desktop database holds one currency, USD (migrations seed only it; the desktop
adds none). In desktop mode a user who keeps money in another currency has two bad options:

- in onboarding the Accounts step's "Add currency" sheet is empty and there is no way to
  create a currency there;
- in Settings › Currencies the only action is "Create currency": a five-field form (name,
  code, symbol, decimals, rate) that makes a *custom* currency, private to that profile,
  so a second profile on the same computer cannot use it. The page's note also speaks of
  "everyone on this server" and rates that "update automatically", neither of which holds
  on desktop.

Example: a user who budgets in euros opens the app for the first time. The main currency is
USD, the picker is empty, and to get EUR they must type "Euro", "EUR", "€", 2 and an
exchange rate in Settings first.

## Decisions

| Topic | Decision |
|---|---|
| What is created | A **global** currency (`currencies.user_id` NULL), shared by every profile on the computer |
| Where the list comes from | A list of current ISO 4217 currencies **hard-coded in the server** (`internal/currency`), served to the desktop SPA. No free-form code entry |
| Metadata | Name, symbol, fraction digits come from the existing ICU tables (`names.go`); never typed |
| Where | Onboarding (Accounts step: "Add currency" and the main-currency picker) and Settings › Currencies |
| Region guess | None added. No "Suggested" group, no geo preselection |
| Exchange rate | Optional **fixed rate** on the global row (`currencies.rate`, as customs have), applied to every period; entered relative to the profile's main currency |
| Custom currencies | Existing ones stay listed, editable and deletable on desktop; **creating** new ones is no longer offered on desktop |
| Delete / rename a global | Not offered (another profile may use it). Per-profile Enable/Disable stays |
| API | Desktop-only routes under `/api/v1/desktop/`, mounted only in desktop mode, behind the per-launch key plus bearer. No MCP tool, no server-mode route |
| Cloud and self-hosted | Unchanged: `isDesktop()` is false there, the routes are absent |

## The catalogue

`internal/currency/catalog.go`: `var catalogCodes = []string{...}`, the active ISO 4217
alphabetic codes as of 2026 (about 155). Left out: historic and withdrawn codes, precious
metals and fund/test codes (`XAU`, `XAG`, `XPT`, `XPD`, `XDR`, `XSU`, `XUA`, `XTS`, `XXX`,
`XBA`–`XBD`, `BOV`, `CHE`, `CHW`, `CLF`, `COU`, `MXV`, `USN`, `UYI`, `UYW`). The
supranational `XAF`, `XOF`, `XPF`, `XCD`, `XCG` stay.

A guard test checks that every catalogue code has a name, symbol and digits entry in the
ICU tables, is three upper-case letters and appears once.

A currency already in the database whose code is not in the catalogue (a historic code
added by `currency:add`) stays usable; the catalogue only limits what can be *added*.

## API (desktop mode only)

Both routes are registered by `internal/desktop/api/routes.go` with the `auth` wrapper
(desktop key, then bearer). The desktop package declares a small `Currencies` port in
`internal/desktop/ports.go`; `internal/server/glue_desktop_currencies.go` adapts the currency
feature's service to it (features never import features).

### `GET /api/v1/desktop/get-currency-catalog`

`data.items[]`: `{code, name, symbol, fractionDigits, currencyId}` for every catalogue
code, ordered by code. `currencyId` is the global row's id when one exists, else `null`.
The SPA merges it with `get-currency-list` (which already carries `isHidden` per global) to
show "On this computer" vs "All currencies".

### `POST /api/v1/desktop/add-currency`

Request `{code}`. Normalised to upper case; must be in the catalogue (field error on `code` with the
existing `currency.not_available` code otherwise).

| State | Result |
|---|---|
| No global with that code | Insert it (id UUIDv7, ICU name/symbol/digits, rate NULL) |
| Global exists | Reuse it |
| Caller has hidden it | Show it for the caller (clear the hidden row) |
| Caller owns a live custom with that code | Field error on `code` with the existing `currency.already_exists` (the pickers would otherwise show two EUR rows for one user) |

Another profile's custom with the same code does not block it: the unique indexes are
partial (`UNIQ_currencies_code_global` on globals, `UNIQ_currencies_user_code` per owner) and
`GetCurrencyIDByCodeForUser` already prefers the caller's own row.

Idempotent and race-safe: insert inside a transaction; a unique-index conflict on the
global code re-reads the existing row instead of failing. Response `data`: the currency as
`get-currency-list` shapes one item (`CurrencyListItemDto`), so the SPA can drop it into its
cache.

### `POST /api/v1/desktop/set-currency-rate`

Request `{id, rate}`, `rate` a decimal string per 1 **base** unit, or `null` to clear it.
Allowed for a global currency only (a custom keeps `update-currency`, so a custom id
answers AccessDenied like other foreign targets); the base currency itself cannot get a
rate (`currency.base_immutable`). Validation reuses `validateRate`. Any profile may set it: the
rate belongs to the shared currency, like the currency itself.

The storage stays "X per 1 base unit" so the converter, `get-currency-rate-list` and every
client keep one contract. Entering against the main currency is a SPA concern (below).

### Access classification

All three routes are `denied` in `middleware.AppAccessRoutes`, as the other desktop routes
are; embedded apps never reach them, so no audit subject or verb is needed. They are not in
the read-only allowlist (a read-only caller gets 402 on the two POSTs, as on any write).
`apiparity` skips `internal/desktop/api/routes.go` by design; the routes are covered by
`internal/server` desktop tests instead (key missing → 401, server mode → 404).

## Rates on globals

Today the fixed-rate column is read for customs only in one place and wins nowhere:

- `ReadService.rateList` serves fixed rates only for rows with `UserID != nil`: drop that
  condition so a global's fixed rate is served too.
- `RateProvider.withFixedRates` appends fixed rates after the period averages, and
  `convert()` takes the first match, so a dated OXR row would win. Change it so a fixed rate
  **replaces** any averaged row for the same currency. On desktop globals have no dated rows
  unless someone ran `currency:update-rates` with their own token; if they did, the typed
  rate the user chose wins, which is what they see in Settings.
- `rateList` likewise drops the dated row of a currency that has a fixed rate.

On a server nobody can set a global's rate (the route is desktop-only and `currency:add`
leaves it NULL), so server behaviour does not change. A migration is not needed: the
column exists on every row.

Missing rates keep today's behaviour (1:1 fallback); the rate field and the "no rate yet"
caption in Settings are how the user fixes it.

## SPA

`isDesktop()` switches every change below; the server build keeps today's code paths.

### Shared picker

`features/currencies/WorldCurrencySheet.tsx`: a `PickerSheet` (the same component as the
onboarding sheet, fuzzy `rankByName` search over code and name) with two groups:

1. "On this computer": globals in `get-currency-list` (enabled first) plus the user's own
   customs;
2. "All currencies": catalogue entries without a `currencyId`.

Picking a group-2 row calls `add-currency` (spinner on the row, error under the search
field, sheet stays open on failure), then hands the new id to the caller. Picking a hidden
global also calls `add-currency` (it shows it). Hooks in `features/currencies/queries.ts`:
`useCurrencyCatalog` (enabled only on desktop), `useAddCurrency`, `useSetCurrencyRate`; on
success they invalidate the currency list, rates and catalogue queries.

### Onboarding (Accounts step)

`CurrenciesBlock`'s "Add currency" and main-currency sheets use `WorldCurrencySheet` on
desktop. A picked currency is created at once (not deferred to Save): the account rows need
real ids, and an added currency is harmless if onboarding is abandoned. When an extra
currency is added the block shows its rate field (below); empty is allowed. The step's
draft keeps ids only, as today.

### Settings › Currencies (desktop)

- Header button "Add currency" opens `WorldCurrencySheet`; after a pick the sheet shows
  the optional rate field for the new currency ("Later" / "Save rate").
- One list of globals: name, then `CODE · symbol · rate caption` or "no rate yet"; row
  menu "Set rate…" / "Edit rate…" opens the rate dialog; the Enable/Disable switch and its
  base/main locks stay; no Delete.
- A "My custom currencies" section appears only when the profile owns live customs, with
  today's Edit/Delete. "Create currency" is not offered.
- The info note gets desktop wording: currencies are shared by the profiles on this
  computer, rates are not downloaded, enter one to see totals across currencies.

### Rate entry

Shown as `1 <main> = [ x ] <this>`. The SPA stores `x × mainPerBase` (`mainPerBase` = 1 when
the main currency is the base). If the main currency is not the base and has no rate yet,
the field reads `1 <base> = [ x ] <this>` instead and a hint says the main currency needs a
rate first, so no value is ever stored against a missing reference. The caption in Settings
uses the same rule. Rounded to 8 places, as `validateRate` requires.

### Analytics, offline, i18n

- `METRICS`: `appCurrencyAdd` (fired in `useAddCurrency` on success, with
  `source: onboarding|settings`) and `appCurrencyRateSet`.
- Offline: the desktop pins `onlineManager` online, but the new controls still read
  `useOnline` like every write control.
- New keys in all 11 catalogues (sheet groups, rate field and hint, desktop info note).
  The errors reuse existing codes, so `errors` needs no new entries.

## Docs

- `docs/desktop.md`: currencies section (world list, shared, optional rate).
- `docs/superpowers/specs/2026-12-01-desktop-app-design.md` §1b: point to this design.
- `docs/regression-test-plan.md`: desktop items for onboarding pick, Settings add, rate,
  existing custom kept.
- Swagger regenerated for the three routes.

## Testing

- Go unit: catalogue guard; `AddCurrency` for desktop (new, existing, hidden, own custom,
  unknown code, concurrent insert); `SetGlobalRate` (global ok, custom refused, base refused,
  clear); `rateList` and `withFixedRates` precedence with a fixed global rate and a dated row.
- `internal/server` desktop test: routes need the key and bearer, are absent in server mode.
- Both engines through `dbtest` (the repo methods are new sqlc queries in both
  `query/sqlite` and `query/pgsql`).
- Vitest: `WorldCurrencySheet` groups and pick → add; onboarding block on desktop vs server;
  Currencies page desktop layout; rate entry conversion (main = base, main with rate, main
  without rate).
- Demo: desktop-mode build, new profile, add EUR as main in onboarding, add GBP with a rate,
  see it in Settings.

## Out of scope

Downloading exchange rates (OXR key or a feed), rate history, adding currencies from other
pickers (account dialog), changing the base currency, converting existing customs to globals.

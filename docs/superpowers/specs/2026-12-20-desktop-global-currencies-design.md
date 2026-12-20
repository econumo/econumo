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
| Exchange rate | Optional **fixed rate** on the global row (`currencies.rate`, as customs have), applied to every period, shared by every profile; entered in Settings as `1 USD = x` (the instance base), like a custom currency's rate today |
| Custom currencies | Existing ones stay listed, editable and deletable on desktop; **creating** new ones is no longer offered on desktop |
| Delete / rename a global | Not offered (another profile may use it). Per-profile Enable/Disable stays |
| API | Desktop-only routes under `/api/v1/desktop/`, mounted only in desktop mode, behind the per-launch key plus bearer. No MCP tool, no server-mode route |
| Cloud and self-hosted | Unchanged: `isDesktop()` is false there, the routes are absent |

## The catalogue

`internal/currency/catalog.go`: `var catalogCodes = []string{...}`, the active codes of ISO
4217 List One (the SIX maintenance agency's published list; the file names the amendment
and date it was taken from), about 155. Left out: historic and withdrawn codes, precious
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

`data`: `{baseCurrencyId, items[]}`. `baseCurrencyId` is the boot-resolved base: the SPA
otherwise reads it from the first rate row, and a fresh database has no rates.
`items[]`: `{code, name, symbol, fractionDigits, currencyId, rate}` for every catalogue
code, ordered by code; names from `DisplayName` (the read side's fallback, so a picked
row and the refreshed list agree). `currencyId` is the global row's id when one exists,
else `null`; `rate` is that row's **fixed** rate (string) or `null`, which tells Settings a
typed rate from a published (dated) one. Existing globals whose code is not in the
catalogue are not listed here; they reach the SPA through `get-currency-list` as today.

### `POST /api/v1/desktop/add-currency`

Request `{code}`. Normalised to upper case; must be in the catalogue (field error on `code` with the
existing `currency.not_available` code otherwise).

| State | Result |
|---|---|
| No global with that code | Insert it (id UUIDv7, ICU name/symbol/digits, rate NULL) |
| Global exists | Reuse it |
| Caller owns a live custom with that code | Field error on `code` with the existing `currency.already_exists` (the pickers would otherwise show two EUR rows for one user) |

A hidden existing global is not this route's job: the SPA shows it with the existing
`show-currency` by id, which also covers globals outside the catalogue. When the route
finds the global already there it returns it unchanged.

Another profile's custom with the same code does not block it: the unique indexes are
partial (`UNIQ_currencies_code_global` on globals, `UNIQ_currencies_user_code` per owner).
That profile would then see two EUR rows, so on desktop the SPA leaves out of every list
and picker a global whose code equals one of the caller's own live customs (the custom
keeps working; the global stays reachable for the other profiles). Profile currency and
every reference are stored as ids, so nothing resolves by code across the two. A
two-profile test covers it.

Idempotent and race-safe on both engines: `INSERT ... ON CONFLICT (code) WHERE user_id IS
NULL DO NOTHING` (new query `InsertGlobalCurrencyIfAbsent`, sqlite and pgsql), then read the
row by code. No failed statement inside the transaction, so PostgreSQL never aborts it.
Response `data`: the row in the `get-currency-list` item shape, built by the read side's
mapper.

### `POST /api/v1/desktop/set-currency-rate`

Request `{id, rate}`, `rate` a decimal string per 1 **base** unit, or `null` to clear it.
Allowed for a global currency only (a custom keeps `update-currency`, so a custom id
answers AccessDenied like other foreign targets); the base currency itself cannot get a
rate (`currency.base_immutable`). Validation reuses `validateRate`. Any profile may set it: the
rate belongs to the shared currency, like the currency itself.

The storage and the entry are both "X per 1 base unit": the converter,
`get-currency-rate-list` and every client keep one contract, the SPA does no arithmetic,
and a private custom never becomes the reference for a shared rate.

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
- `rateList` likewise drops the dated row of a currency that has a fixed rate. Clearing
  a fixed rate brings a dated one back if one exists; on desktop that means "no rate yet"
  in practice.
- `StoredRates` (the import guard against converting with a rate from another time) also
  goes through `withFixedRates`, so a fixed global rate counts as coverage for every
  period, as a custom's does today. Intended: the user chose one rate for all periods.
- `currency:show-rate-gaps` / `backfill-rates` report published (dated) coverage; a global
  with a fixed rate is left out of `ListUsedGlobalCurrencyCodes` (both engines) so it does
  not show gaps for every month.
- The unranged `updatedAt` of a fixed rate stays the synthetic creation time (cosmetic, as
  for customs).

On a server nobody can set a global's rate (the route is desktop-only and `currency:add`
leaves it NULL), so server behaviour does not change while that holds. A database brought
from the desktop to a server (`data:import-sqlite`) keeps its typed rates and they win
there too; that is documented, and a test pins the precedence. A migration is not needed:
the column exists on every row.

Missing rates keep today's converter: each missing leg of a conversion is skipped (no rate
for EUR with GBP at 0.8 per USD turns 100 GBP into 125 "EUR"). Changing that is out of
scope; instead Settings shows a notice on desktop while two or more enabled currencies are
in use and any non-base one of them has no rate: "Totals across currencies are wrong until
every currency has a rate: <codes>". Rates are shared and re-value past months, so the rate
dialog says so ("Used by every profile on this computer, for past months too").

## SPA

`isDesktop()` switches every change below; the server build keeps today's code paths.

### Shared picker

`features/currencies/WorldCurrencySheet.tsx`: a `PickerSheet` (the same component as the
onboarding sheet, fuzzy `rankByName` search over code and name) with two groups:

1. "On this computer": globals in `get-currency-list` (enabled first) plus the user's own
   customs;
2. "All currencies": catalogue entries without a `currencyId`.

Soft-deleted rows never appear; a global matching an own live custom's code is left out
(above). Each caller passes an `exclude` set (onboarding extras: those already chosen;
Settings: everything already enabled) and gets back `(id)`.

Picking a group-2 row calls `add-currency`; picking a hidden global (or a hidden own
custom) calls `show-currency`. A spinner sits on the row, an error under the search field,
and the sheet stays open on failure. The id is handed to the caller only after the currency
list has been refetched (`await queryClient.refetchQueries(['currencies'])`), so chips and
account rows never hold an id their options lack. Hooks in
`features/currencies/queries.ts`: `useCurrencyCatalog` (enabled only on desktop),
`useAddCurrency`, `useSetCurrencyRate`. A rate change invalidates the currency list,
rates and catalogue, plus the budget and report queries, because the server converts
those with the rate. (`useUpdateCurrency` invalidates only the first two today, so a
custom's rate edit leaves budgets stale until the next refetch; the new helper is shared
with it.)

### Onboarding (Accounts step)

`CurrenciesBlock`'s "Add currency" and main-currency sheets use `WorldCurrencySheet` on
desktop. A picked currency is created at once (not deferred to Save): the account rows need
real ids, and an added currency is harmless if onboarding is abandoned. The step's draft
keeps ids only, as today. Onboarding asks for no rate: with two or more currencies chosen
the block's hint says "Set exchange rates later in Settings › Currencies". That keeps the
step's save path unchanged.

### Settings › Currencies (desktop)

- Header button "Add currency" opens `WorldCurrencySheet`; after a pick (not the base)
  the rate dialog opens for the new currency, which the user may dismiss.
- One list of globals: name, then `CODE · symbol · rate caption` or "no rate yet"; row
  menu "Set rate…" / "Edit rate…" opens the rate dialog; the Enable/Disable switch and its
  base/main locks stay; no Delete.
- A "My custom currencies" section appears only when the profile owns live customs, with
  today's Edit/Delete. "Create currency" is not offered.
- The info note gets desktop wording: currencies are shared by the profiles on this
  computer, rates are not downloaded, enter one to see totals across currencies.

### Rate entry

The rate dialog reads `1 USD = [ x ] EUR` (the base and the currency), prefilled with the
stored fixed rate string as is, validated like a custom's rate, with "Remove rate" when one
is set. Never offered for the base. The Settings caption shows the same pair, as custom
rows do today. (The journey sketched "1 <main> = x"; entering against the base avoids
deriving a shared rate from another, possibly missing or private, rate, and needs no
decimal arithmetic in the SPA.)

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

- Go unit: catalogue guard (also a reviewed expected code set, so an accidental edit
  shows in review); `AddCurrency` for desktop (new, existing, hidden, own custom,
  unknown code, concurrent insert); `SetGlobalRate` (global ok, custom refused, base refused,
  clear); `rateList` and `withFixedRates` precedence with a fixed global rate and a dated row.
- `internal/server` desktop test: no key → 401, key without bearer → 401, bearer without
  key → 401, server mode → 404, read-only caller → 402 on the POSTs, embedded-app token
  denied; two profiles (custom EUR owner and a profile adding global EUR).
- Rate precedence over `AverageRates`, `StoredRates`, latest and ranged rate lists, with a
  fixed global over a dated row, then cleared.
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

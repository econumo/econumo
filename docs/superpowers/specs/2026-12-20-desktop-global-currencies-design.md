# Desktop: the world's currencies and downloaded rates — design

Date: 2026-12-20
Status: approved direction, pre-implementation
Supersedes: section 1b ("Currencies on a new desktop database") of
`2026-12-01-desktop-app-design.md`, and for the desktop its postponed non-goal "exchange
rates entered in the app (a user-supplied Open Exchange Rates key)".

## Problem

A new desktop database holds one currency, USD: migrations seed only it, and the desktop
adds none. In desktop mode a user who keeps money in another currency is stuck:

- in onboarding the Accounts step's "Add currency" sheet is empty;
- in Settings › Currencies the only action is "Create currency", a five-field form that
  makes a custom currency private to one profile, with a typed rate;
- the desktop app never downloads rates: it does not read `OPEN_EXCHANGE_RATES_TOKEN`, so
  there is no way to give it one short of running the CLI from a terminal.

Example: a user who budgets in euros and keeps a pound account opens the app for the first
time. The main currency is USD and the picker is empty. Even after typing "Euro" and
"British Pound" with two rates in Settings, totals across the two use those typed numbers
forever.

## Decisions

| Topic | Decision |
|---|---|
| Currencies | One migration inserts the 173 global currencies the hosted instance has (the set Open Exchange Rates prices) as global rows, on every instance, skipping codes that exist |
| Existing users | Each currency the migration adds is hidden for every user that exists when it runs, so nobody's pickers fill up; users created later see all and choose in onboarding |
| Onboarding | Unchanged. It already hides every global and shows the chosen ones on save |
| Rates on desktop | Settings › Currencies (desktop only) takes the user's own Open Exchange Rates App ID; the app then downloads the latest rates on its own, about once a day |
| Rates on servers | Unchanged (`OPEN_EXCHANGE_RATES_TOKEN` + `ECONUMO_CURRENCY_UPDATE_INTERVAL`) |
| Custom currencies on desktop | Existing ones stay editable and deletable, on their typed rates; "Create currency" is not offered on desktop |
| API | Desktop-only routes under `/api/v1/desktop/`, mounted only in desktop mode, behind the per-launch key plus bearer. No MCP tool |
| Cloud and self-hosted SPA | Unchanged: `isDesktop()` is false there |

Why the user's own App ID: the Open Exchange Rates terms grant a "limited right to use the
information" and forbid profiting from "the sale or provision of information obtained on
or through our site" and to "reproduce, duplicate, copy or re-sell any part of our site",
and an App ID must not be disclosed to third parties. Serving our rates to the app, or
building our key into it, is therefore out without a written licence. A user with their
own App ID is their own customer; the free plan covers personal use (1,000 requests a
month, latest rates, USD base).

## The migration

`internal/infra/storage/migrations/{sqlite,pgsql}/<version>.sql`, the same version in both,
above every migration on `main` and every released one.

1. Insert one row per code of the list (Appendix), only when no global row has that code:
   `INSERT INTO currencies (id, code, symbol, created_at, name, fraction_digits, user_id, rate)
   SELECT '<uuid>', '<CODE>', <symbol>, '<stamp>', NULL, <digits>, NULL, NULL
   WHERE NOT EXISTS (SELECT 1 FROM currencies WHERE code = '<CODE>' AND user_id IS NULL);`
   - `id`: a UUIDv7 fixed in the file, one per code; `<stamp>` a fixed literal
     (`2026-12-20 00:00:00`), the same in every row, so step 2 names exactly the rows this
     migration added (id and stamp);
   - `name` NULL, as for every global today (the read side names globals from the ICU
     table, falling back to the code); `symbol` and `fraction_digits` as `Symbol` and
     `FractionDigits` give them today, which is what `currency:add` would write. Codes
     without ICU data (`BTC`, `GGP`, `IMP`, `JEP`, `XAG`, `XAU`, `XDR`, `XPD`, `XPT`) get the
     code as symbol and 2 digits, as on the hosted instance.
2. Hide the new rows for existing users:
   `INSERT INTO users_hidden_currencies (user_id, currency_id, created_at)
   SELECT u.id, c.id, '<stamp>' FROM users u JOIN currencies c
   ON c.id IN (<the fixed ids>) AND c.created_at = '<stamp>'
   ON CONFLICT (user_id, currency_id) DO NOTHING;`
   A code that already existed kept its own id, so this step never hides it.
3. Create `instance_settings` (below).

The `.sql` files must stay ASCII, so a non-ASCII symbol is an escaped literal: SQLite
`CAST(X'E282AC' AS TEXT)`, PostgreSQL `U&'\20AC'`. The files are written once by a
generator kept for provenance (`internal/currency/seedgen/main.go`, `package main`, run
with `go run ./internal/currency/seedgen`), from a frozen input `internal/currency/seedgen/codes.txt`.
Once released the migration is frozen; a later list change is a new migration. A test
checks the migration's set of codes equals `codes.txt` and that every symbol literal
decodes to valid UTF-8.

Cost: rows in `users_hidden_currencies` = existing users × codes the instance lacked. On
the hosted instance (which has all 173) it is zero; a self-hosted server with USD only and
a few dozen users gains a few thousand rows. On every server the updater's `symbols`
request grows to the full list, which Open Exchange Rates prices anyway.

## Rates on the desktop

### Configuration

`ApplyDesktopMode` forces `CurrencyBase = "USD"` (the free plan's only base; every desktop
database so far uses USD), clears `OpenExchangeRatesToken`, and sets the interval to the
desktop schedule below, so a stray environment value can change none of it.

### Where the App ID lives

A new table, both engines, created by the migration above:
`instance_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at <datetime> NOT NULL)`.
It has no foreign key to `users` (`wipeguard` is untouched). Keys:
`openexchangerates.token`, `openexchangerates.last_fetch_at` (UTC, when the last successful
fetch ran), `openexchangerates.last_error` (`rejected` | `unreachable` | empty).

The desktop database sits in the user's own data folder, which already holds every
financial record; the App ID is a key for a read-only rates service. No route returns it.
It belongs to the installation, not a profile: any profile may set or remove it, and it
outlives profile deletion (documented in `docs/desktop.md`; Remove is the way out).

### Fetching

A `DesktopRates` service in the currency feature (`internal/currency/desktoprates.go`)
owns the App ID and the schedule; one mutex serialises save, remove and the scheduled
fetch, so they never interleave (a fetch holds it for at most the HTTP timeout, 20 s).

- `Refresh(ctx, token)`: load the latest rates with that App ID, validate, then in one
  transaction upsert the rates, write `last_fetch_at`, clear `last_error`, and (on save)
  store the token. Fetch outside the transaction, write inside it, so a failed save
  changes nothing.
- Validation of a response: `timestamp > 0`, base equals `USD`, at least one rate, every
  rate positive, and `UpdateRates` wrote at least one row. Anything else is `unreachable`.
- The schedule: a ticker every hour while the app runs (and once at start). It fetches
  only when an App ID is set and `last_fetch_at` is older than 20 hours, so a closed or
  sleeping laptop catches up on the next tick and a failing provider is retried hourly,
  at most about 720 requests a month in the worst case (the free plan allows 1,000). A
  failure records `last_error`.

The `Loader` changes:

- the App ID is a per-call argument instead of a field, so the stored value is used without
  rebuilding anything (the server passes `cfg.OpenExchangeRatesToken` as today);
- errors are typed and sanitised: `*ProviderError{Status int}` for a non-200 answer (the
  body is dropped, it may echo the request), and a transport error is rewrapped without
  the request URL (a `*url.Error` carries `app_id` in its query). A test asserts that no
  error string or log line holds the App ID;
- when the base is `USD` the `base` parameter is not sent (the free plan rejects a `base`
  other than the default).

The server's `RateUpdater` keeps its behaviour, now calling the loader with its token.

Past months use the existing snapping to the nearest stored rate (the earliest rate's month
for anything before it), so history before the first download converts at the first
downloaded rates. The Settings card says so.

### Routes (desktop mode only)

Registered in `internal/desktop/api/routes.go` with `auth` (key, then bearer). The desktop
package declares a `Rates` port (`internal/desktop/ports.go`), adapted to `DesktopRates`
in `internal/server/glue_desktop_rates.go`.

| Route | Request | Response `data` | Notes |
|---|---|---|---|
| `GET /api/v1/desktop/get-rates-settings` | none | `{tokenSet, latestRateDate, lastFetchAt, lastError, baseCurrencyId}` | `latestRateDate` `YYYY-MM-DD` of the newest stored USD-based rate, or null; `lastFetchAt` the last successful fetch (UTC) or null, the SPA's signal that rates changed; `lastError` `""`, `rejected` or `unreachable`; never the token |
| `POST /api/v1/desktop/set-rates-token` | `{token}` | the same as get | Trimmed; 1–128 printable ASCII. `Refresh` with the new token; stored only if it succeeds. 401/403 → field error `token`, new code `currency.rates_token_rejected`; anything else → field error `token`, new code `currency.rates_unreachable`. Per-user limit `ECONUMO_RATE_LIMIT_RATES_TOKEN` (default 5 per window), since each call reaches the provider |
| `POST /api/v1/desktop/remove-rates-token` | `{}` | the same as get | Clears the token and `last_error`; stored rates stay |

All three are `denied` in `middleware.AppAccessRoutes`, like the other desktop routes, so
no audit subject is needed; the POSTs are outside the read-only allowlist. `apiparity`
skips `internal/desktop/api/routes.go` by design; the `internal/server` desktop tests cover
them.

## Custom and global currencies with the same code

An existing desktop user who made a custom EUR now also has a global EUR (hidden for them
by the migration). The read side already lists both, and `GetCurrencyIDByCodeForUser`
resolves a code to the user's own custom first. Onboarding's account save maps the chosen
id to a code and back, so a user who picked the global EUR while owning a custom EUR would
end with the custom. To keep that from happening, on desktop the SPA's
`selectableCurrencies` and `usableCurrencies` (`features/currencies/selectable.ts`) leave
out a global whose code equals one of the user's own live customs. The custom keeps working
on its typed rate; Settings says that custom currencies keep their own rate and downloaded
rates apply to the currencies above. Converting customs to globals stays out of scope.

## SPA (Settings › Currencies, desktop only)

`isDesktop()` switches these; the server build keeps today's page.

- "Create currency" is not shown. The "My currencies" section shows only when the profile
  owns live customs, with today's Edit/Delete and the note above.
- The base id comes from `get-rates-settings` (`baseCurrencyId`), not from the first rate
  row, which a fresh database does not have, so USD is locked from the start.
- Info note: "These currencies are on this computer and shared by its profiles. Turn on
  the ones you use."
- An "Exchange rates" card above the list:
  - no App ID: "Rates are not downloaded. Enter an Open Exchange Rates App ID (free for
    personal use) to download them every day." with a link to
    `https://openexchangerates.org/signup/free` (opens in the default browser), an input
    and Save. When the profile's live accounts use two or more currencies it adds: "Until then, totals
    across currencies are not converted correctly."
  - App ID set: "Rates download every day. Last update: <date>. Months before the first
    download use the first rates." plus Remove; the input stays so a new App ID can replace
    the old one. `lastError` `rejected` shows "Open Exchange Rates refused this App ID.";
    `unreachable` shows "The last download failed; it is retried every hour."
  - Save shows a spinner; a server error appears under the field.
- Hooks in `features/currencies/queries.ts`: `useRatesSettings` (refetches every 15 minutes
  on desktop), `useSetRatesToken`, `useRemoveRatesToken`. When `lastFetchAt` changes
  (a save or a background download; a same-day refetch keeps `latestRateDate`), the currency rates, budgets and reports are
  invalidated, because the server converts them with the new rates. The watcher runs in the
  application layout, so it works on whatever page is open.
- `METRICS`: `appRatesTokenSet`, `appRatesTokenRemove`. The writes read `useOnline`.
- New keys in all 11 catalogues; the two error codes go in `errors` and
  `internal/shared/errs/codes.go`.

## Docs

- `docs/desktop.md`: a currencies and rates section (App ID, schedule, what stays local).
- `docs/full.env.example`: `ECONUMO_RATE_LIMIT_RATES_TOKEN`.
- `docs/superpowers/specs/2026-12-01-desktop-app-design.md` §1b: point here.
- `docs/regression-test-plan.md`: desktop items (a fresh profile picks EUR in onboarding;
  Settings has no Create; App ID saved, rates appear; a bad App ID is refused; Remove) and a
  server item (an existing user sees no new currencies after upgrading until they turn
  them on).
- Swagger regenerated.

## Testing

- Migration, through `dbtest` on both engines: a fresh database gets every code and USD
  keeps its id; a database with an existing user and an existing `EUR` keeps EUR's id and
  visibility while that user gets every new code hidden; a user created afterwards sees all;
  codes equal `codes.txt`. The release upgrade suite runs in CI.
- Loader: request has no `base` for USD, carries `symbols`; a 401 gives
  `ProviderError{401}`; a transport error and a provider body echoing the App ID leave no
  trace of it in the error string.
- `DesktopRates`: no token → no fetch; fresh `last_fetch_at` → no fetch; stale → fetch;
  invalid responses rejected and nothing written; a failed save stores nothing; save and
  remove serialised (remove during a slow save leaves no token).
- Routes (`internal/server`): absent in server mode; key and bearer required; fake provider
  answering 401 → `currency.rates_token_rejected`, no token stored; success → token stored,
  rates in `get-currency-rate-list`; get never returns the token; remove clears it; rate
  limit; read-only caller 402 on POSTs; desktop config forces base USD.
- Vitest: the desktop page (no Create, card states and errors, base locked with no rates,
  Remove, a global hidden behind an own custom of the same code); the server page unchanged.
- Demo: desktop-mode build; a fresh profile picks EUR in onboarding; Settings shows the
  card; a fake App ID is refused. (A real App ID is needed to show downloaded rates.)

## Out of scope

Typed per-currency rates, a picker that creates currencies, importing rate history, other
rate providers, changing the base currency, converting existing customs to globals, and any
onboarding change.

## Appendix: the 173 codes

AED AFN ALL AMD ANG AOA ARS AUD AWG AZN BAM BBD BDT BGN BHD BIF BMD BND BOB BRL BSD BTC
BTN BWP BYN BZD CAD CDF CHF CLF CLP CNH CNY COP CRC CUC CUP CVE CZK DJF DKK DOP DZD EGP ERN
ETB EUR FJD FKP GBP GEL GGP GHS GIP GMD GNF GTQ GYD HKD HNL HRK HTG HUF IDR ILS IMP INR IQD
IRR ISK JEP JMD JOD JPY KES KGS KHR KMF KPW KRW KWD KYD KZT LAK LBP LKR LRD LSL LYD MAD MDL
MGA MKD MMK MNT MOP MRU MUR MVR MWK MXN MYR MZN NAD NGN NIO NOK NPR NZD OMR PAB PEN PGK PHP
PKR PLN PYG QAR RON RSD RUB RWF SAR SBD SCR SDG SEK SGD SHP SLE SLL SOS SRD SSP STD STN SVC
SYP SZL THB TJS TMT TND TOP TRY TTD TWD TZS UAH UGX USD UYU UZS VEF VES VND VUV WST XAF XAG
XAU XCD XCG XDR XOF XPD XPF XPT YER ZAR ZMW ZWG ZWL

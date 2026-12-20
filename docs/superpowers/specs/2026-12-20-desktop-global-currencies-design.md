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
| Rates on desktop | Settings › Currencies (desktop only) takes an Open Exchange Rates App ID; the app then downloads rates on its own, once a day |
| Rates on servers | Unchanged (`OPEN_EXCHANGE_RATES_TOKEN` + `ECONUMO_CURRENCY_UPDATE_INTERVAL`) |
| Custom currencies on desktop | Existing ones stay editable and deletable; "Create currency" is not offered on desktop |
| API | Desktop-only routes under `/api/v1/desktop/`, mounted only in desktop mode, behind the per-launch key plus bearer. No MCP tool |
| Cloud and self-hosted SPA | Unchanged: `isDesktop()` is false there |

The list is the codes of the hosted instance's global currencies, which is the set Open
Exchange Rates publishes rates for (currencies, plus `BTC`, `CNH`, metals `XAU` `XAG` `XPD`
`XPT`, `XDR`, and a few retired codes the provider still serves such as `HRK`, `VEF`). Only
the codes are copied; ids, symbols and digits are this repository's own. A deployment that
already has a code keeps its row and id.

## The migration

`internal/infra/storage/migrations/{sqlite,pgsql}/<version>.sql`, the same version in both,
above every migration on `main` and every released one.

1. Insert one row per code of the list (below), only when no global row has that code:
   `INSERT INTO currencies (id, code, symbol, created_at, name, fraction_digits, user_id, rate)
   SELECT '<uuid>', '<CODE>', <symbol>, <now>, NULL, <digits>, NULL, NULL
   WHERE NOT EXISTS (SELECT 1 FROM currencies WHERE code = '<CODE>' AND user_id IS NULL);`
   - `id`: a UUIDv7 fixed in the file, one per code, so both engines and every instance
     write the same ids and step 2 can name exactly the rows this migration added;
   - `name` NULL, as for every global today (the read side names globals from the ICU
     table); `symbol` and `fraction_digits` from `names.go` (`Symbol`, `FractionDigits`);
   - `created_at` in each engine's stored format (SQLite: bare `Y-m-d H:i:s` UTC text).
2. Hide the new rows for existing users:
   `INSERT INTO users_hidden_currencies (user_id, currency_id, created_at)
   SELECT u.id, c.id, <now> FROM users u JOIN currencies c ON c.id IN (<the fixed ids>)
   ON CONFLICT (user_id, currency_id) DO NOTHING;` A code that already existed kept its own
   id, so this step never hides it.

The `.sql` files must stay ASCII, so a non-ASCII symbol is written as an escaped literal:
SQLite `CAST(X'E282AC' AS TEXT)`, PostgreSQL `U&'\20AC'`. A small generator committed next
to `gen_names.sh` (`internal/currency/gen_seed_migration.go`, run with `go run`) writes both
files from `seedCodes`.

`seedCodes` (`internal/currency/seed_codes.go`): the 173 codes, sorted. A guard test checks
that the list is sorted and unique, that every code is three upper-case letters, and that
`Symbol` and `FractionDigits` give the values the migration wrote (a code without an ICU
entry (`BTC`, `GGP`, `IMP`, `JEP`, `XAG`, `XAU`, `XDR`, `XPD`, `XPT`) falls back to the code as its name and symbol and to 2 digits, as on the hosted instance and
exactly as `currency:add` would). Another test checks that the committed migration files
equal the generator's output. The migration is frozen once released: a later change to the
list is a new migration.

Why server-wide: desktop and server share one migration set by rule. On a server that
already has these currencies (prod) the migration changes nothing; on one that has fewer,
users gain currencies they can turn on, and no picker changes until they do.

## Rates on the desktop

### Where the token lives

A new table in the same migration, both engines:
`instance_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at <datetime> NOT NULL)`.
It has no foreign key to `users`, so `wipeguard` is untouched. Key `openexchangerates.token`.
The desktop database sits in the user's own data folder, which already holds every
financial record; the token is an API key for a read-only rates service. No route returns
it and nothing logs it (the loader already keeps it out of its debug line).

The currency feature gets a `RatesSettings` port (`Token`, `SetToken`, `ClearToken`),
implemented in `internal/currency/repo` over new queries on both engines.

### The updater

`RateUpdater` gets its token from a source function instead of the boot config. On a
server the source returns `cfg.OpenExchangeRatesToken`, and the updater is enabled exactly
as today. In desktop mode:

- the updater always starts, with a 1-day interval, and reads the token from the store on
  every tick; with no token it skips quietly;
- `Loader` takes the token per call, so the store's current value is used without
  rebuilding anything;
- `RefreshNow(ctx, token)` fetches the latest rates now, ignoring the freshness skip,
  stores them and returns the published date. Saving a token uses it.

The Open Exchange Rates free plan serves only the latest rates with USD as base. The
desktop's base is USD, and the updater asks only `latest.json` for today, so a free App ID
works. Past months use the existing snapping to the nearest stored rate (the earliest
rate's month for anything before it), as on a server whose feed started late.

### Routes (desktop mode only)

Registered in `internal/desktop/api/routes.go` with `auth` (key, then bearer). The desktop
package declares a `Rates` port (`internal/desktop/ports.go`), adapted to the currency
feature in `internal/server/glue_desktop_rates.go`.

| Route | Request | Response `data` | Notes |
|---|---|---|---|
| `GET /api/v1/desktop/get-rates-settings` | none | `{tokenSet: bool, latestRateDate: "YYYY-MM-DD" or null}` | Never carries the token |
| `POST /api/v1/desktop/set-rates-token` | `{token}` | `{latestRateDate}` | Trimmed; 1–128 printable ASCII. Runs `RefreshNow` with the new token first and stores the token only if the fetch succeeds. A 401/403 from the provider → field error `token`, new code `currency.rates_token_rejected`; any other failure → field error `token`, new code `currency.rates_unreachable`. Per-user rate limit (a new limit `ECONUMO_RATE_LIMIT_RATES_TOKEN`, default 5 per window), since each call reaches the provider |
| `POST /api/v1/desktop/remove-rates-token` | `{}` | `{}` | Clears the token; stored rates stay |

Any profile may set or remove the token: the rates are shared by every profile on the
computer, like the currencies. All three routes are `denied` in `middleware.AppAccessRoutes`,
like the other desktop routes, so no audit subject is needed; the POSTs are outside the
read-only allowlist. `apiparity` skips `internal/desktop/api/routes.go` by design; the
`internal/server` desktop tests cover them.

## SPA (Settings › Currencies, desktop only)

`isDesktop()` switches these; the server build keeps today's page.

- "Create currency" is not shown. The "My currencies" section shows only when the profile
  owns live customs, with today's Edit/Delete.
- The info note reads: "These currencies are on this computer and shared by its profiles.
  Turn on the ones you use."
- An "Exchange rates" card sits above the list:
  - no token: "Rates are not downloaded. Enter an Open Exchange Rates App ID to download
    them every day.", a link to the free sign-up page
    (`https://openexchangerates.org/signup/free`, which opens in the default browser), an
    input and Save;
  - token set: "Rates download every day. Last update: <date>." and Remove. Saving a new
    App ID replaces the old one, so the input stays available.
  - Save shows a spinner; a server error appears under the field.
- Hooks in `features/currencies/queries.ts`: `useRatesSettings`, `useSetRatesToken`,
  `useRemoveRatesToken`. A successful save invalidates the currency rates, budgets and
  reports, because the server converts them with the new rates.
- `METRICS`: `appRatesTokenSet`, `appRatesTokenRemove`. The writes read `useOnline`.
- New keys in all 11 catalogues; the two new error codes go in `errors` and in
  `internal/shared/errs/codes.go`.

## Docs

- `docs/desktop.md`: a currencies and rates section.
- `docs/full.env.example`: `ECONUMO_RATE_LIMIT_RATES_TOKEN`.
- `docs/superpowers/specs/2026-12-01-desktop-app-design.md` §1b: point here.
- `docs/regression-test-plan.md`: desktop items (a fresh profile picks EUR in onboarding;
  Settings has no Create; App ID saved, rates appear, a bad App ID is refused, Remove) and
  a server item (an existing user sees no new currencies after upgrading until they turn
  them on).
- Swagger regenerated.

## Testing

- Migration, through `dbtest` on both engines: a fresh database gets every code and USD
  keeps its id; a database with an existing user and an existing `EUR` keeps EUR's id and
  visibility, and that user has every new code hidden; a user created afterwards sees all.
  The release upgrade suite runs in CI.
- Generator guard: the committed SQL equals the generator's output.
- Updater: empty token source → no fetch; token present → fetch with that token;
  `RefreshNow` ignores freshness.
- Routes (`internal/server`): absent in server mode; key and bearer required; set with a
  fake loader answering 401 → `currency.rates_token_rejected` and no token stored; success →
  token stored and rates in `get-currency-rate-list`; get never returns the token; remove
  clears it; rate limit; a read-only caller gets 402 on the POSTs.
- Vitest: the desktop page (no Create, both card states, errors, Remove); the server page
  unchanged.

## Out of scope

Typed per-currency rates, a picker that creates currencies, importing rate history, other
rate providers, changing the base currency, converting existing customs to globals, and any
onboarding change.

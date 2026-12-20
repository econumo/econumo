# The world's currencies and a choice of rates providers — design

Date: 2026-12-20
Status: approved direction, pre-implementation
Supersedes: section 1b ("Currencies on a new desktop database") of
`2026-12-01-desktop-app-design.md`, and its non-goal "exchange rates in the app".

## Problem

A new database holds one currency, USD: migrations seed only it. Rates come only from Open
Exchange Rates, which needs a registered App ID; without one an instance has no rates at
all. The desktop app never reads a token. So on the desktop, and on a self-hosted server
without a token:

- the onboarding "Add currency" sheet is empty;
- Settings › Currencies offers only "Create currency", a private currency with a typed
  rate;
- nothing ever downloads a rate.

Example: someone who keeps a euro and a pound account opens the desktop app for the first
time. The main currency is USD and the picker is empty; after typing two custom currencies
and two rates, every total uses those typed numbers forever.

## Decisions

| Topic | Decision |
|---|---|
| Currencies | One migration inserts the 173 global currencies the hosted instance has as global rows, on every instance, skipping codes that exist |
| Existing users | Each currency the migration adds is hidden for every user that exists when it runs; they enable more in Settings › Currencies as today. Users created later see all, and onboarding picks theirs as today |
| Rates | A new setting `ECONUMO_CURRENCY_DSN` picks the provider and carries the base currency. Providers: Frankfurter (default, base USD), the European Central Bank (base EUR), Open Exchange Rates (base USD unless overridden) |
| Compatibility | When `OPEN_EXCHANGE_RATES_TOKEN` is set, it wins over the DSN: Open Exchange Rates with that token and `ECONUMO_CURRENCY_BASE`, exactly as today |
| Schedule | Rates update daily by default (`ECONUMO_CURRENCY_UPDATE_INTERVAL` defaults to 1; 0 turns the in-process update off) |
| Desktop | Nothing desktop-specific: it gets the defaults (Frankfurter, USD, daily) |
| UI | Unchanged: onboarding, Settings and every other screen stay as they are |

## The migration

`internal/infra/storage/migrations/{sqlite,pgsql}/<version>.sql`, the same version in both,
above every migration on `main` and every released one.

1. Insert one row per code of the list (Appendix), only when no global row has that code:
   `INSERT INTO currencies (id, code, symbol, created_at, name, fraction_digits, user_id, rate)
   SELECT '<uuid>', '<CODE>', <symbol>, '<stamp>', NULL, <digits>, NULL, NULL
   WHERE NOT EXISTS (SELECT 1 FROM currencies WHERE code = '<CODE>' AND user_id IS NULL);`
   - `id`: a UUIDv7 fixed per code; `<stamp>` a fixed literal (`2026-12-20 00:00:00`) in
     every row, so step 2 names exactly the rows this migration added (id and stamp);
   - `name` NULL as for every global today (the read side names globals from the ICU table,
     falling back to the code); `symbol` and `fraction_digits` as `Symbol` and
     `FractionDigits` give them today, which is what `currency:add` would write. Codes
     without ICU data (`BTC`, `GGP`, `IMP`, `JEP`, `XAG`, `XAU`, `XDR`, `XPD`, `XPT`) get the
     code as symbol and 2 digits, as on the hosted instance.
   - A user's custom currency with the same code is not a global and is left alone: the
     new global sits next to it, hidden for that user.
2. Hide the new rows for existing users:
   `INSERT INTO users_hidden_currencies (user_id, currency_id, created_at)
   SELECT u.id, c.id, '<stamp>' FROM users u JOIN currencies c
   ON c.id IN (<the fixed ids>) AND c.created_at = '<stamp>'
   ON CONFLICT (user_id, currency_id) DO NOTHING;`

The `.sql` files stay ASCII, so a non-ASCII symbol is an escaped literal: SQLite
`CAST(X'E282AC' AS TEXT)`, PostgreSQL `U&'\20AC'`. A generator kept for provenance
(`internal/currency/seedgen/main.go`, `package main`) writes both files from a frozen input
`internal/currency/seedgen/codes.txt` (`CODE UUID` per line); it never makes ids and
refuses to overwrite an existing file. Once released the migration is frozen; a later
change to the list is a new migration.

Cost: rows in `users_hidden_currencies` = existing users × codes the instance lacked. On
the hosted instance it is zero; a server with USD only and a few dozen users gains a few
thousand rows.

## Rates providers

### `ECONUMO_CURRENCY_DSN`

Same shape as `ECONUMO_AI_DSN` and `MAILER_DSN`: the scheme picks the provider, the
userinfo is the key, the host is the server (optional, the provider's public host by
default), `base` is the base currency.

| DSN | Provider | Base |
|---|---|---|
| (unset) | `frankfurter://api.frankfurter.dev?base=<ECONUMO_CURRENCY_BASE or USD>` | as written |
| `frankfurter://[host][?base=XXX]` | Frankfurter, `https://<host>/v2/rates` (a self-hosted Frankfurter works) | any code, default USD |
| `ecb://[host]` | ECB euro reference rates, `https://<host>/stats/eurofxref/…` (default host `www.ecb.europa.eu`) | EUR only; any other `base` fails at boot |
| `openexchangerates://<appid>@[host][?base=XXX]` | Open Exchange Rates | default USD; another base needs a paid plan |

Resolution, in `config.Load`, into `CurrencyProvider`, `CurrencyProviderURL`,
`CurrencyAPIKey`, `CurrencyBase`:

1. `OPEN_EXCHANGE_RATES_TOKEN` set: Open Exchange Rates with that token, base
   `ECONUMO_CURRENCY_BASE` (default USD). A DSN set as well is ignored with a boot WARN
   that names the variable (never the key).
2. Otherwise the DSN, or the default row above when it is unset.
3. `ECONUMO_CURRENCY_BASE` set and the DSN names a different `base`: boot error, so the
   base cannot change by accident (a base change makes stored rates inert).

Strict parsing like the other DSNs: unknown scheme, a key on `frankfurter://` or `ecb://`,
a missing key on `openexchangerates://`, a base that is not three letters: boot errors. A
parse error never quotes the DSN (it may hold a key). Hosts are `https`; `?insecure=true`
allows `http` for a local mirror.

The base must exist as a global currency at boot, as today; after the migration EUR and
every common base do.

### Loaders

`RateLoader.Load(ctx, date, base, symbols) ([]model.RateInput, error)` keeps its shape; one
implementation per provider in `internal/currency/repo`, picked once in
`internal/server/services.go` and `internal/cli/container.go`:

- `frankfurter.go`: `GET /v2/rates?base=<base>&quotes=<symbols>` (plus `&date=YYYY-MM-DD`
  for a past date). The answer is a list of `{date, base, quote, rate}`; each row keeps
  its own date (quotes are published on different days). Rows for codes not asked are
  dropped.
- `ecb.go`: today's rates from `eurofxref-daily.xml`; a past date within 90 days from
  `eurofxref-hist-90d.xml`, older ones from `eurofxref-hist.zip` (CSV), parsed once per
  process and kept in memory for the backfill command's many dates. Rates are units per
  EUR, base EUR. A date without a fix (weekend, TARGET holiday) takes the latest earlier
  fix.
- `openexchangerates.go`: today's loader, unchanged in behaviour.

All three: 30 s timeout, at most 4 MiB read, rates parsed as decimals and written with
8 places, a rate that is not positive after formatting is dropped, an answer with no
usable rate is an error. Errors and logs never carry a key: the Open Exchange Rates loader
stops returning the transport's `*url.Error` (its text holds the request URL and the App
ID) and the provider's body.

Every provider has some codes it does not price (the ECB has 30 currencies; Frankfurter
lacks a few retired codes). Those keep no rate and convert 1:1, as a currency without a
rate does today; the docs say which provider covers what.

### Schedule

`ECONUMO_CURRENCY_UPDATE_INTERVAL` now defaults to 1 day (0 turns the in-process update off;
cron users keep `currency:update-rates`). The updater runs whenever the interval is above
0, since a provider is always configured. Its freshness check reads the newest rate whose
base is the configured base, so rates left from an earlier base do not hold back a refresh.

A failed fetch is logged and tried again at the next tick, as today. The first fetch on a
new database stores today's rates; months before that convert at the first stored rates.
`currency:backfill-rates` fills history from whichever provider is configured.

### Attribution

Frankfurter asks for none; the ECB must be named when its data is reproduced. The docs
name the source of each provider, and nothing in the app republishes the rates.

## Compatibility

| Instance today | After upgrading |
|---|---|
| Token set, interval set | Same: Open Exchange Rates, same base, same schedule |
| Token set, interval unset (cron) | Same provider; the in-process update now also runs daily and skips when the cron already fetched |
| No token | Starts fetching Frankfurter daily against its base (USD unless `ECONUMO_CURRENCY_BASE` says otherwise) |
| Desktop | Frankfurter daily, base USD; `currency:*` commands run from a terminal still pass `OPEN_EXCHANGE_RATES_TOKEN` and now also `ECONUMO_CURRENCY_DSN` through |

## Docs

- `docs/full.env.example`: the DSN with the three providers, the new interval default,
  the token's precedence; `.env.example` unchanged.
- `docs/internals/configuration.md`: resolution order and the base rule.
- `docs/desktop.md`: rates come from Frankfurter daily.
- `docs/superpowers/specs/2026-12-01-desktop-app-design.md` §1b: point here.
- `docs/regression-test-plan.md`: a fresh database offers every currency in onboarding;
  rates appear after the first daily run; an upgraded user's pickers are unchanged.
- `internal/cli` help text for the rate commands.

## Testing

- Migration, both engines: fresh database has 173 globals equal to `codes.txt`, USD keeps
  its id, every symbol decodes to valid UTF-8; an existing user, an existing global `GBP`
  and that user's custom `EUR` survive (ids, owner, rate) while every new global is hidden
  for that user and a user created later sees all; both files list the same `(code, id)`
  pairs.
- Config: each DSN form; the token winning over a DSN; base conflicts; parse errors that
  never contain the key; interval default 1 and 0 off; desktop gets the default.
- Loaders against `httptest` servers: request shape (Frankfurter `base`/`quotes`/`date`,
  ECB file choice by date, OXR no `base` for USD), per-row dates, unknown rows dropped,
  zero-after-format dropped, errors with no key in text or logs.
- Updater: freshness scoped to the configured base.
- A live smoke run in the demo: a fresh desktop-mode database gets today's Frankfurter
  rates and converts a EUR account into a USD total.

## Out of scope

UI changes of any kind, typed rates, choosing a provider in the app, automatic history
import, changing the base currency of an existing instance, converting customs to globals.

## Appendix: the 173 codes

AED AFN ALL AMD ANG AOA ARS AUD AWG AZN BAM BBD BDT BGN BHD BIF BMD BND BOB BRL BSD BTC
BTN BWP BYN BZD CAD CDF CHF CLF CLP CNH CNY COP CRC CUC CUP CVE CZK DJF DKK DOP DZD EGP ERN
ETB EUR FJD FKP GBP GEL GGP GHS GIP GMD GNF GTQ GYD HKD HNL HRK HTG HUF IDR ILS IMP INR IQD
IRR ISK JEP JMD JOD JPY KES KGS KHR KMF KPW KRW KWD KYD KZT LAK LBP LKR LRD LSL LYD MAD MDL
MGA MKD MMK MNT MOP MRU MUR MVR MWK MXN MYR MZN NAD NGN NIO NOK NPR NZD OMR PAB PEN PGK PHP
PKR PLN PYG QAR RON RSD RUB RWF SAR SBD SCR SDG SEK SGD SHP SLE SLL SOS SRD SSP STD STN SVC
SYP SZL THB TJS TMT TND TOP TRY TTD TWD TZS UAH UGX USD UYU UZS VEF VES VND VUV WST XAF XAG
XAU XCD XCG XDR XOF XPD XPF XPT YER ZAR ZMW ZWG ZWL

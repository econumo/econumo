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
| Schedule | Rates update daily by default (`ECONUMO_CURRENCY_UPDATE_INTERVAL`, or the DSN's `interval`, defaults to 1; 0 turns the in-process update off) |
| Desktop | Nothing desktop-specific: it gets the defaults (Frankfurter, USD, daily) |
| UI | Unchanged: onboarding, Settings and every other screen stay as they are |

## The migration

`internal/infra/storage/migrations/{sqlite,pgsql}/<version>.sql`, the same version in both,
above every migration on `main` and every released one.

1. Insert one row per code of the list (Appendix), only when no global row has that code:
   `INSERT INTO currencies (id, code, symbol, created_at, name, fraction_digits, user_id, rate)
   SELECT '<uuid>', '<CODE>', <symbol>, '<stamp>', NULL, <digits>, NULL, NULL
   WHERE NOT EXISTS (SELECT 1 FROM currencies WHERE code = '<CODE>' AND user_id IS NULL)
   AND NOT EXISTS (SELECT 1 FROM currencies WHERE id = '<uuid>');`
   No duplicate by code (a global with that code exists) or by id (any row has that id);
   running the file twice inserts nothing new.
   - `id`: the id the hosted instance gives that code (its USD already equals the seeded
     USD), so every instance ends up with the same global ids and data stays portable
     between cloud, self-hosted and desktop; `<stamp>` a fixed literal (`2026-12-20 00:00:00`) in
     every row, so step 2 names exactly the rows this migration added (id and stamp);
   - `name` NULL as for every global today (the read side names globals from the ICU table,
     falling back to the code); `symbol` and `fraction_digits` exactly as the hosted
     instance stores them, so every instance shows the same thing (mostly 2 digits, also for
     JPY or KWD; 8 for XCG and ZWG; RUB as `₽`). Correcting them toward ISO 4217 is a
     separate change, made on the hosted instance and here together.
   - A user's custom currency with the same code is not a global and is left alone: the
     new global sits next to it, hidden for that user.
2. Hide the new rows for existing users (the `WHERE` keeps SQLite from reading the
   upsert's `ON` as a join constraint):
   `INSERT INTO users_hidden_currencies (user_id, currency_id, created_at)
   SELECT u.id, c.id, '<stamp>' FROM users u CROSS JOIN currencies c
   WHERE c.id IN (<the fixed ids>) AND c.created_at = '<stamp>' AND c.user_id IS NULL
   ON CONFLICT (user_id, currency_id) DO NOTHING;`
3. Create `instance_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at
   <datetime> NOT NULL)`, no foreign key; the rates updater keeps `rates.last_fetch_at`
   there (below).

The configured base is never shown as hidden: the read side ignores a hidden row for the
base currency (a new instance configured with `ecb://` gets EUR as its base, and EUR may
have been hidden for its existing users by step 2; the base could never be hidden before
either).

The `.sql` files stay ASCII, so a non-ASCII symbol is an escaped literal: SQLite
`CAST(X'E282AC' AS TEXT)`, PostgreSQL `U&'\20AC'`. A generator kept for provenance
(`internal/currency/seedgen/main.go`, `package main`) writes both files from a frozen input
`internal/currency/seedgen/codes.txt` (`CODE UUID SYMBOL-HEX DIGITS` per line, the symbol
as UTF-8 hex), filled from the hosted instance's currency table; it never makes ids
or reads ICU data, so the same input always gives the same SQL, and it refuses to
overwrite an existing file (no force switch; `-out <dir>` lets a test regenerate into a
temporary folder). An instance that already had a code keeps its own id, so code must still look currencies
up by code, not by these ids. Once released the migration is frozen; a later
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
`CurrencyAPIKey`, `CurrencyBase`. `ECONUMO_CURRENCY_BASE` is read as set or unset (not
defaulted first), and an empty DSN counts as unset.

| `OPEN_EXCHANGE_RATES_TOKEN` | DSN | DSN `base` | `ECONUMO_CURRENCY_BASE` | Result |
|---|---|---|---|---|
| set | any (ignored, boot WARN naming the variable, not parsed) | – | set / unset | Open Exchange Rates with the token, base `ECONUMO_CURRENCY_BASE` or USD: today's behaviour |
| unset | unset | – | set / unset | Frankfurter, base `ECONUMO_CURRENCY_BASE` or USD |
| unset | `frankfurter://` or `openexchangerates://` | given | unset, or equal | that provider, the DSN's base |
| unset | `frankfurter://` or `openexchangerates://` | given | different | boot error |
| unset | `frankfurter://` or `openexchangerates://` | absent | set / unset | that provider, base `ECONUMO_CURRENCY_BASE` or USD |
| unset | `ecb://` | absent or `EUR` | unset or `EUR` | ECB, base EUR |
| unset | `ecb://` | other | any | boot error |
| unset | `ecb://` | – | other than `EUR` | boot error |

A base is 3 or 4 letters, like the codes `currency:add` accepts (`DASH`, `DOGE`).
Strict parsing like the other DSNs: unknown scheme, a key on `frankfurter://` or `ecb://`,
a missing key on `openexchangerates://`, a malformed base: boot errors. A
parse error never quotes the DSN (it may hold a key). Hosts are `https`; `?insecure=true`
allows `http` for a local mirror.

Amendment: every scheme also takes `interval=<days>` (0-31, default 1, 0 = no in-process
download), resolved against `ECONUMO_CURRENCY_UPDATE_INTERVAL` like the base: either alone
wins, both must agree (else a boot error naming both), neither gives 1. With
`OPEN_EXCHANGE_RATES_TOKEN` set the DSN is not parsed, so only the variable counts.

The base must exist as a global currency at boot, as today; after the migration EUR and
every common base do.

### Loaders

`RateLoader.Load(ctx, date, base, symbols) ([]model.RateInput, error)` keeps its shape; one
implementation per provider in `internal/currency/repo`, picked once in
`internal/server/services.go` and `internal/cli/container.go`:

- `frankfurter.go`: `GET /v2/rates?base=<base>` (plus `&date=YYYY-MM-DD` for a past
  date), without a symbol list, so a code the provider does not know cannot fail the whole
  request; rows for codes not asked are dropped locally. The answer is a list of
  `{date, base, quote, rate}`; each row keeps its own publication date (quotes are
  published on different days), capped at the requested date (a row dated after it, which
  happens across time zones, is stored under the requested date).
- `ecb.go`: today's rates from `eurofxref-daily.xml`; a past date within 90 days from
  `eurofxref-hist-90d.xml`, older ones from `eurofxref-hist.zip` (CSV), parsed once per
  process and kept in memory for the backfill command's many dates (only a successful
  parse is kept). Rates are units per EUR, base EUR. A date without a fix (weekend, TARGET
  holiday) returns the latest earlier fix under its own publication date, looking back at
  most 7 days in the file that holds the date, else the full history; a date before the
  history starts (1999-01-04) is an error. The zip is read up to 4 MiB compressed and
  16 MiB uncompressed.
- `openexchangerates.go`: today's loader and request, unchanged (it still sends `base`
  and `show_alternative=1`), except that its errors and logs stop carrying the App ID: no
  transport `*url.Error` (its text holds the request URL) and no provider body.

Frankfurter and ECB: 30 s timeout, at most 4 MiB read (except the history zip), rates
written with 8 places as today's column holds (PostgreSQL `NUMERIC(16, 8)`); a rate that
is not finite, not positive after formatting, or not below 10^8 (the column's integer
digits) is dropped; the answer's base must equal the requested one; one row
per code (the newest wins); an answer with no usable rate is an error. Very small rates
(BTC per USD) lose precision at 8 places, as they already do with Open Exchange Rates.

Every provider has some codes it does not price (the ECB has 30 currencies; Frankfurter
lacks a few retired codes). Those keep no rate and convert 1:1, as a currency without a
rate does today; the docs say which provider covers what.

### Schedule

`ECONUMO_CURRENCY_UPDATE_INTERVAL` now defaults to 1 day (0 turns the in-process update off;
cron users keep `currency:update-rates`). The updater runs whenever the interval is above
0, since a provider is always configured.

Freshness is the time of the last successful fetch, `rates.last_fetch_at` in
`instance_settings`, written by the updater and by `currency:update-rates` (today's date) after a
fetch that stored at least one rate, not the newest publication date (Frankfurter's dates differ
per currency and can run a day ahead). The updater ticks hourly: it fetches when the last
success is at least the interval old, so a running instance keeps a daily cadence, and a
failed attempt (offline at start, provider down) records nothing and is retried at the
next hourly tick rather than a day later. Only a fetch for today marks success:
`currency:update-rates <past date>` and `currency:backfill-rates` store history without
touching `last_fetch_at`. Without a stored
`last_fetch_at` (an upgraded instance) it fetches once at start. A failure is logged at
WARN, as today.

Amendment: a fetch for today (the updater, and `currency:update-rates` for today's UTC date)
stores every row under today's date, not the publication dates the loaders return, as the Open
Exchange Rates `latest` request did; history loads keep the provider's dates.

The first fetch on a new database stores today's rates; months before that convert at the
first stored rates. `currency:backfill-rates` fills history from whichever provider is
configured; with ECB, weekends and holidays have no fix of their own, so its day-level gap
report always lists them (the monthly report, which conversion uses, does not).

### Attribution

Frankfurter asks for none; the ECB must be named when its data is reproduced. The docs
name the source of each provider, and nothing in the app republishes the rates.

## Compatibility

| Instance today | After upgrading |
|---|---|
| Token set, interval set | Same: Open Exchange Rates, same base, same schedule |
| Token set, interval unset (cron) | Same provider; the in-process update now also runs daily and skips when the cron already fetched |
| No token | Starts fetching Frankfurter daily against its base (USD unless `ECONUMO_CURRENCY_BASE` says otherwise) |
| Desktop | Frankfurter daily, base USD. `currency:*` commands from a terminal keep passing only `OPEN_EXCHANGE_RATES_TOKEN` through (Open Exchange Rates, base USD, the app's base); no DSN, so a terminal run cannot write rates against another base |
| Token removed later | The instance moves to Frankfurter at the same base; dates both fetched keep the newer value, older Open Exchange Rates rows stay |
| `ecb://` on an instance with USD-based rates | A base change: the boot WARN about the base already fires, old rates and custom currencies' typed rates (stored against the old base) no longer match. The docs recommend `ecb://` only for a new instance |

Custom currencies: creating one already refuses a code that exists as a global
(`currency.already_exists`), so after the migration a custom currency can no longer take
one of the 173 codes; the user turns the global on in Settings › Currencies instead, which
gets downloaded rates. Existing customs stay, keep their typed rates, and can be edited
and deleted; deleting one and recreating it with the same code is refused for the same
reason.

Rates and their source: a provider switch overwrites the dates both providers fetched and
keeps the rest; rates carry no provider. A tokenless server that maintains rates by hand
or by import and wants nothing downloaded sets `ECONUMO_CURRENCY_UPDATE_INTERVAL=0`; the
release notes say so, since upgrading starts the download.

Network: the request carries only the base code (Frankfurter, ECB) or today's request
(Open Exchange Rates); no instance data. The desktop app now contacts
`api.frankfurter.dev` daily, as it already contacts `econumo.com` for the release feed;
`docs/desktop.md` lists both.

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
  ECB file choice by date, OXR request unchanged incl. `base=USD`), per-row dates, unknown rows dropped,
  zero-after-format dropped, errors with no key in text or logs.
- Updater: `last_fetch_at` drives freshness (a future-dated row does not skip a fetch);
  a failure is retried at the next hourly tick; an upgraded instance without
  `last_fetch_at` fetches at start; `currency:update-rates` writes it.
- Read side: the base is never reported hidden.
- Custom currencies after the migration: a user's custom `EUR` keeps working (edit,
  delete) next to the hidden global `EUR`; enabling the global shows both.
- A live smoke run in the demo: a fresh desktop-mode database gets today's Frankfurter
  rates and converts a EUR account into a USD total.

## Out of scope

UI changes of any kind, typed rates, choosing a provider in the app, automatic history
import, changing the base currency of an existing instance, converting customs to globals,
marking currencies a provider does not price (they convert 1:1 as today), debts in the
rate-gap census (an existing gap, filed separately).

## Appendix: the 173 codes

AED AFN ALL AMD ANG AOA ARS AUD AWG AZN BAM BBD BDT BGN BHD BIF BMD BND BOB BRL BSD BTC
BTN BWP BYN BZD CAD CDF CHF CLF CLP CNH CNY COP CRC CUC CUP CVE CZK DJF DKK DOP DZD EGP ERN
ETB EUR FJD FKP GBP GEL GGP GHS GIP GMD GNF GTQ GYD HKD HNL HRK HTG HUF IDR ILS IMP INR IQD
IRR ISK JEP JMD JOD JPY KES KGS KHR KMF KPW KRW KWD KYD KZT LAK LBP LKR LRD LSL LYD MAD MDL
MGA MKD MMK MNT MOP MRU MUR MVR MWK MXN MYR MZN NAD NGN NIO NOK NPR NZD OMR PAB PEN PGK PHP
PKR PLN PYG QAR RON RSD RUB RWF SAR SBD SCR SDG SEK SGD SHP SLE SLL SOS SRD SSP STD STN SVC
SYP SZL THB TJS TMT TND TOP TRY TTD TWD TZS UAH UGX USD UYU UZS VEF VES VND VUV WST XAF XAG
XAU XCD XCG XDR XOF XPD XPF XPT YER ZAR ZMW ZWG ZWL

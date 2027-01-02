# Configuration and logging

The non-obvious points of the settings. `docs/full.env.example` documents every variable and is
the fuller source; `.env.example` is the quick-start subset. The embedded apps switches
(`ECONUMO_APPS`, `ECONUMO_APPS_USER_INSTALL`, `ECONUMO_APPS_ALLOW_HTTP`) are in
`embedded-apps.md`, section Configuration switches.

The server reads `.env`. `docs/full.env.example` documents every setting; `.env.example` is
the quick-start subset. Non-obvious points:

- `DATABASE_URL` (`sqlite:///abs/path` or `postgres://…`) and `PORT` are required and come
  from `.env`. Bare names are reserved for ecosystem standards (`PORT`, `DATABASE_URL`,
  `MAILER_DSN`, `SQLITE_BUSY_TIMEOUT`, `OPEN_EXCHANGE_RATES_TOKEN`).
- Config parsing is strict: a malformed value fails at boot. Four older settings are lenient
  and silently keep their default instead: `ECONUMO_ALLOW_REGISTRATION`,
  `ECONUMO_CHECK_UPDATES`, `SQLITE_BUSY_TIMEOUT` (`getBool`/`getInt`) and
  `ECONUMO_LOG_LEVEL` (`logging.ParseLevel`). Parse a new setting strictly.
- Boolean fields whose default is on are stored inverted (`PasswordLoginDisabled`,
  `SimpleFINDisabled`, `FeedbackDisabled`) so a zero `config.Config` in tests keeps them on.
- `ECONUMO_URL`: the public URL. Shown as the emails' Open Econumo button and last
  plain-text line, required by every sign-in provider slot (callbacks derive from it), and
  the issuer of the MCP OAuth server.
- `ECONUMO_PASSWORD_LOGIN=false` refuses every password flow with
  `user.password_login_disabled` and requires at least one provider slot.
- `ECONUMO_AUTO_CONNECT` (default off): every new user (sign-up, provider sign-in,
  `user:create`) is connected, in its creating transaction, to every active user with a
  verified email. A sign-up still behind `ECONUMO_EMAIL_VERIFICATION` is connected only
  when its email is verified (confirm-email, reset-password, `user:verify-email`), in that
  transaction. Each transaction sees only committed users, so on PostgreSQL two
  overlapping sign-ups or verifications can miss each other; `connection:connect-all`
  connects existing users and repairs such pairs.
- `ECONUMO_TRIAL`: trial days for self-registered users (`0` = permanent full access); after
  it they are `readonly` (HTTP 402 on writes).
- `ECONUMO_ADMIN_PORT` + `ECONUMO_ADMIN_TOKEN`: a second, private listener for the payment
  portal (`/admin/set-access`, `/admin/user-context`, `/admin/affiliate-users`,
  `/admin/marketing-users`, `/admin/deleted-users`), never on the public mux. The token
  (random, at least 32 chars) is also the HMAC key for billing links (`ECONUMO_BILLING_URL`),
  `econumo://` AI gateway tokens and the `econumo-access:v1` bearer of the server's
  `get-access` call to billing (`GET /api/v1/user/get-billing-access`, cached per user).
- `ECONUMO_AFFILIATES`: comma-separated `program:cookie` pairs; on new accounts the first
  program whose cookie holds a valid code is copied into the write-once, server-only user
  options `affiliate` (program) and `affiliate_code`, only when `ECONUMO_BILLING_URL` is also
  set; billing reads them on the admin listener (`/admin/affiliate-users?since=…`, optional `program=…`).
- `ECONUMO_INACTIVE_USER_MONTHS` (mark idle users, 30-day months, `0` = never; also the
  default of the per-user period), `ECONUMO_USER_DELETION_DAYS`
  (wipe this long after the mark, `0` = only `user:delete`), `ECONUMO_INACTIVE_USER_EXCLUDE` (emails or `*` patterns).
- Provider slots `ECONUMO_OAUTH_GOOGLE_*`, `ECONUMO_OAUTH_APPLE_*`, `ECONUMO_OIDC_*` are each
  all-or-nothing. Apple's key is a file path (`_PRIVATE_KEY_FILE`).
  `ECONUMO_OIDC_TRUST_EMAIL` treats the custom issuer's email as verified. See
  `docs/oidc-setup.md`.
- `ECONUMO_NOTIFY_TELEGRAM_TOKEN` (BotFather token) and `ECONUMO_NOTIFY_WEBPUSH_KEY` (VAPID
  private key from `econumo notify:webpush-key`; needs an `https://` `ECONUMO_URL` origin,
  ignored in desktop mode) switch the external channels on, independently; both unset = Inbox
  only. A non-empty `ECONUMO_NOTIFY_URL` fails boot (replaced). Guide `docs/webpush-setup.md`.
  Telegram is polling only (a bot with a webhook answers 409 and linking becomes unavailable),
  private chats only; one worker per database under a 2-minute lease, released on shutdown;
  every account is re-checked each `ECONUMO_NOTIFY_CHECK_INTERVAL` (default `1h`, 1m to 1h: the
  narrowest range is one hour). Guide `docs/telegram-setup.md`.
- `MAILER_DSN`: empty = console transport (stdout); `resend://<key>`, `smtp://` (STARTTLS
  required), `smtps://`. Parse errors never echo the DSN.
- `ECONUMO_AI_DSN`: `openrouter://<key>@host` or `econumo://`
  `…?model=<chat>&decision_model=<decisions>`, each optional, at least one; `json` defaults on. `openai://` and `anthropic://` are deprecated (chat only,
  one boot WARN, `decision_model` refused). Unset = AI off.
- Exchange rates (`internal/config/currency_dsn.go`, design
  `docs/superpowers/specs/2026-12-20-desktop-global-currencies-design.md`). Resolution order:
  1. `OPEN_EXCHANGE_RATES_TOKEN` set: Open Exchange Rates with that token and
     `ECONUMO_CURRENCY_BASE` (default USD), as before the DSN existed; a set
     `ECONUMO_CURRENCY_DSN` is not parsed, only named in one boot WARN.
  2. `ECONUMO_CURRENCY_DSN` set (empty counts as unset): `frankfurter://[host][?base=]`,
     `ecb://[host]` or `openexchangerates://<appid>@[host][?base=]`, each also taking
     `interval=<days>`; userinfo is the key, the host defaults to the provider's public one,
     `https` unless `?insecure=true`.
  3. Neither: Frankfurter against `ECONUMO_CURRENCY_BASE` (default USD).

  The base rule: `ECONUMO_CURRENCY_BASE` is read as set or unset; a DSN `base` and a set
  `ECONUMO_CURRENCY_BASE` that differ fail boot; `ecb://` is EUR only (any other base from
  either source fails boot). A base is 3 or 4 letters and must exist as a global currency at
  boot. Unknown scheme, a key on `frankfurter://`/`ecb://`, no key on `openexchangerates://`
  fail boot; the error never quotes the DSN. The cadence follows the same rule: the DSN's
  `interval` and `ECONUMO_CURRENCY_UPDATE_INTERVAL` (empty = unset) must agree when both are
  given, either alone wins, neither means 1 day (0 = no in-process download, max 31; anything
  else, or a repeated `interval`, fails boot); with the token set only the variable counts. The updater ticks hourly and fetches when
  `instance_settings` `rates.last_fetch_at` (the last fetch for today that stored a rate, UTC)
  is at least the interval old, missing or in the future; a failed attempt is retried at the
  next tick. Provider coverage: the ECB prices 30 currencies, Frankfurter nearly every listed
  one; an unpriced currency converts 1:1. Requests carry only the base code (Frankfurter, ECB)
  or Open Exchange Rates' usual request; no instance data.
- `ECONUMO_IMPORT_SIMPLEFIN` (default on) switches the SimpleFIN provider; the desktop shell
  always starts its local server with it off. Apple Wallet import is always on. `ECONUMO_IMPORT_ALLOW_PRIVATE_HOSTS` lifts the SimpleFIN SSRF guard.

- `ECONUMO_IMPORT_BRIDGES`: up to 10 `Name=URL` operator bridges (SimpleFIN-protocol
  services), each the provider `bridge:<id>` (id = name lowercased, spaces to dashes) pinned
  to its origin (`http` and private hosts allowed, no SSRF guard, proxy or redirects).
  Errors name the entry's position, never its URL. Guide `docs/import-bridges.md`.
- Bridges of the Econumo bridge protocol have no variable: `bridge:add` stores them
  (`docs/econumo-bridges.md`). Their limits per user are `ECONUMO_RATE_LIMIT_BRIDGE_START`,
  `_ANSWER` and `_SEARCH`; banks with their own sign-in page need `ECONUMO_URL`.
- Rate limits (`ECONUMO_RATE_LIMIT_*`) are in-memory. **No limit may be shared by unrelated
  callers**: email-keyed limits count per address AND client IP under a per-address ceiling;
  `ECONUMO_RATE_LIMIT_IP` is per endpoint per client IP. The client IP comes from
  `ECONUMO_CLIENT_IP_HEADER` / `ECONUMO_CLIENT_IP_TRUSTED_PROXIES` (`middleware.ClientIP`) and
  is never logged. Over-limit is the frozen 429 envelope.
- `ECONUMO_RATE_LIMIT_APP` (default 300, `0` = off): requests per minute per OAuth GRANT, on
  its own one-minute limiter (not `ECONUMO_RATE_LIMIT_WINDOW`), never IP-counted, reserved by
  the auth middleware before any refusal, so refused requests count; 429 with `Retry-After`
  on REST and `/mcp` (each extra tool call in a JSON-RPC batch, 50 messages at most, costs one more). The bound is
  per grant, not per app: one app can hold up to `MaxGlobalGrantsPerUser` (10) live grants
  per user.
- `ECONUMO_DATA_SALT` and `ECONUMO_ANALYTICS` are deprecated: each is read only by its
  one-time migration (`data:remove-salt`, `migration:seed-analytics-option`).
- `X-Timezone` header: the caller's IANA timezone for day-boundary math; persisted to
  `users.timezone`, which `/mcp` (only) falls back to.

## Logging

Structured `log/slog`, static messages, details as fields; UUIDs only, never PII (no emails,
bodies, query strings, client IPs). One operation line per request (message = operation name,
INFO/WARN/ERROR by status, with `request_id`, `status`, `route`, `user_id`, `timezone`) plus a
DEBUG transport line. Enrich the operation line with `reqctx.AddLogAttr(ctx, key, value)`.
`ECONUMO_LOG_LEVEL`, or `-v`/`-vv`/`-vvv`/`-q` on any command.

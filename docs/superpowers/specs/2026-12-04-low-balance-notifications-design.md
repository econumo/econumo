# Low balance warnings for upcoming payments (Inbox + Telegram)

## Intent

Direct debits (electricity every second month, a loan, a subscription) take
money from an account on a known date. The user needs to know, early enough to
move money, when an account will NOT cover an upcoming payment. Today nothing
warns: the Inbox "Due" section only lists recurring payments whose date has
already arrived, and only while the app is open.

One notification: **low balance**.

> Checking won't cover Electricity (120.00 EUR) on 12 Dec: 40.00 EUR short.

An upcoming payment is any money due to leave the account: an unposted
recurring payment, or a real transaction entered with a future date.

Delivered to the **Inbox** and to **Telegram** first. Web push is wanted later,
as another channel driver; the design must make it one more sender, not a
rework.

## Goals

- One rule per user: "warn me when an account can't cover a payment in the
  next N days" (on/off, N), plus the hour notifications may start each day.
- The server decides when a warning is due, records it once, and delivers it to
  every connected channel. The Inbox reads the same records.
- Telegram through ONE Econumo bot per server: the operator configures a bot
  token; a user links their chat from Settings with a one-time deep link.
- A channel abstraction (`Sender`) shaped so web push, email or others are new
  drivers only.
- Settings page **Settings -> Profile -> Notifications** holding channels and
  the rule.

## Non-goals (v1)

- Reminders for upcoming payments regardless of balance (decided: not now).
- Web push, email or any channel other than Inbox and Telegram.
- Notifications about anything else (budgets over plan, import problems, debts).
- Per-account or per-payment settings.
- Telegram group chats; private chats only.
- MCP tools for notification settings.
- A webhook mode for the Telegram bot (polling only).

## Anti-goals

- The same warning sent twice (restart, retry, two ticks, overlapping deploy).
- A Telegram message at night.
- A warning the Inbox shows but Telegram never sent, or the reverse.
- Any data reaching Telegram for a user who has not connected it.
- A bot token, chat id or link code in logs or error messages.
- Breaking a server without a bot token: Telegram simply isn't offered.

## Approaches

1. **Server decides and records (chosen).** A background job projects every
   watched account's balance over the next N days in the owner's timezone and
   writes one warning row per payment that the account can't cover. A
   dispatcher delivers rows to connected channels with retries. The Inbox lists
   the same rows. One source of truth; a new channel is one more `Sender`.
2. Inbox computed in the SPA (like "Due" today), server repeats the logic only
   for Telegram. Faster to ship, but the rule lives in Go and TypeScript and
   drifts. Rejected.

Telegram linking: **one Econumo bot per server** (chosen) vs. each user
bringing their own bot token and chat id. Own-bot is send-only and simpler but
awkward for non-technical users and impossible to make one-tap on
app.econumo.com. Rejected.

Settings location: **Settings -> Profile -> Notifications** (decided by the
user). Not "Connected apps": that page lists apps that read Econumo over MCP
and appears only with an https `ECONUMO_URL`; Telegram must work on plain-http
home servers.

## Behaviour

### Which accounts, who is told

Accounts the user OWNS, not deleted, not in one of the user's hidden folders
(hidden folders are out of the way on purpose; the server filters at creation
so Inbox and Telegram agree). The owner is told about every payment on the
account, whoever entered it (a partner's rent on my joint account concerns my
account). Members of a shared account are not warned in v1.

### Projection

For each watched account, with `today` in the owner's timezone and the window
`today .. today + N` (N 1-14, default 3):

1. Start: the account balance as of the end of today (the existing
   "as of end of today" balance; real rows dated up to today).
2. Events in the window, in date order:
   - real transactions dated after today, both directions (they are real:
     future-dated income counts, future-dated expenses and outgoing transfers
     are payments);
   - unposted recurring occurrences that take money OUT of the account
     (expense templates and transfer templates whose source is this account,
     any owner), active, not past their end date; every occurrence in the
     window, not only the next one (a weekly template can fall twice);
   - overdue unposted recurring occurrences (still waiting under "Due") count
     as leaving today.
   - Scheduled (unposted) recurring income and incoming transfer templates are
     NOT added: deliberately conservative.
3. Same-day order: money in before money out, then real rows before
   templates, then by id. (Builder's call; it only affects which payment is
   named first on a day.)
4. Walk the events keeping a running balance. Every outgoing event (payment)
   after which the running balance is below zero is **uncovered**; its
   shortfall is `-running balance` capped at the payment's amount.

Amounts are in the account's currency (a template's and a transaction's amount
on its source account are already in that currency).

### Warnings

One warning row per uncovered payment, keyed by
`(account, payment kind: transaction|recurring, payment id, payment date)`.
Created the first time the payment is uncovered.

- If the account later covers it (money moved in, payment deleted, posted,
  skipped, date moved), the row is **resolved** and leaves the Inbox; no
  "all good" message is sent.
- If it becomes uncovered again, the same row reopens (`resolved_at` cleared,
  shortfall updated) and shows in the Inbox again, but nothing new is sent to
  Telegram (once per payment occurrence). The Inbox shows the latest
  shortfall; the Telegram message carried the first.
- Once the payment date has passed the row is resolved (a posted payment shows
  in the account; an unposted template is under "Due").
- The user can dismiss a row; it is never shown or reopened again.
- A posted recurring occurrence becomes a real transaction with a new id: the
  recurring row resolves and, if still uncovered, the transaction gets its own
  row; it must NOT be sent again. Dedupe for Telegram is therefore also checked
  on `(account, payment date, amount)` within one day: if an equal warning was
  already sent, the new row is created as already delivered. (Builder's call
  how to express it; the point is no duplicate message after posting.)

### Timing

- Setting: **notification hour**, 0-23, default 9. Warnings are created and
  delivered from that hour until 22:00 in the owner's timezone; outside, nothing
  is created and pending deliveries wait for the next window. An hour of 22 or
  23 means a window from that hour to midnight. A user without a stored
  timezone uses UTC.
- The job ticks every 5 minutes (only in `serve`). A shortage found mid-day is
  warned about immediately, within the window.
- Telegram: when several warnings for the same user become due in one tick,
  they are sent as ONE message listing them (oldest date first).

### Channels

- **Inbox**: always on. A new "Low balance" section, placed before "Due"
  (it needs action sooner than an overdue post). Each row: account, payment
  name (payee, else category, else description, as the Due section names it;
  for a transfer, "to <account>"), amount, date ("today", "tomorrow", date),
  shortfall in red. Tapping opens the account page on that date (or the
  recurring payment for a template). Dismiss action. Rows count in the Inbox
  badge.
- **Telegram**: when connected, each new row is sent once (batched per tick as
  above). Plain text in the user's language, with a link to the Inbox
  (`ECONUMO_URL/inbox`) when `ECONUMO_URL` is set.

### Telegram bot

- Config: `ECONUMO_TELEGRAM_BOT_TOKEN`. Unset = Telegram not offered (the
  settings page shows only the Inbox). At boot the server calls `getMe` once
  to learn the bot username; failure logs a WARN and retries with backoff in
  the background (boot does not fail); until it succeeds Telegram shows as
  unavailable. A malformed token (not `digits:chars`) fails boot like other
  strict config.
- Linking: "Connect Telegram" calls `create-telegram-link`, which returns
  `https://t.me/<bot>?start=<code>`. The code is 32 random bytes, base64url,
  stored hashed (sha256) with the user id, valid 10 minutes, single use, one
  pending code per user (a new one replaces the old).
- The server long-polls `getUpdates` (timeout 30 s) in `serve`. On a private
  `/start <code>` with a valid code it stores the chat id on the user and
  replies "Connected to Econumo" in the user's language; an invalid or expired
  code gets a localized "This link has expired, open Econumo to get a new one".
  Other messages get a short help reply. Non-private chats are ignored. The
  update offset is persisted so a restart does not replay updates. A 409 (a
  second poller, e.g. an overlapping deploy) logs one WARN and backs off 60 s.
- One chat per user; one user per chat (linking a chat already linked to
  another user moves it; the old user is disconnected).
- Disconnect: from Settings (`disconnect-telegram`), by `/stop` in the bot, or
  automatically when Telegram answers 403 (bot blocked / chat gone).
- `reclaimCredentials` (reset-password, `user:change-password`) and
  `user:deactivate` disconnect Telegram: the chat belongs to whoever held the
  account. Deleting a user deletes everything.

### Settings page

```
Settings -> Profile -> Notifications

  Channels
    Inbox                                   always on
    Telegram   Connected  [Disconnect]      (or [Connect Telegram])
               (row hidden when the server has no bot)

  Low balance
    Warn when an account can't cover a payment   [on]
    Look ahead                                    [3] days
    Send notifications from                       [09:00]
```

"Connect Telegram" opens the deep link in a new tab; the page polls settings
until the chat appears or the code expires. Writes are disabled offline
(`useOnline`).

## Data

Migration (both engines, one version above every released one):

- Settings: user options `notify_low_balance` (absent = on),
  `notify_days` (absent = 3), `notify_hour` (absent = 9). (Builder may use a
  table instead.)
- `telegram_links`: `user_id` PK, `chat_id` unique, `connected_at`.
- `telegram_link_codes`: `code_hash` PK, `user_id` unique, `expires_at`.
- `telegram_state`: single row, `update_offset`.
- `notifications`: `id`, `user_id`, `kind` (`low_balance`), `account_id`,
  `payment_kind` (`transaction` | `recurring`), `payment_id`, `payment_date`,
  `amount`, `shortfall`, `created_at`, `updated_at`, `resolved_at`,
  `dismissed_at`. Unique `(user_id, account_id, payment_kind, payment_id,
  payment_date)`. `kind` exists so later kinds (reminders) fit the same table.
- `notification_deliveries`: `notification_id`, `channel`, `status`
  (`pending|leased|sent|failed|skipped`), `attempts`, `next_attempt_at`,
  `lease_until`, `error_kind`, `sent_at`. PK `(notification_id, channel)`.
  Created only for channels connected when the notification is created.

Purge notifications (and deliveries) 90 days after their payment date. Account
or transaction deletion: rows referencing them resolve on the next tick (no
FK cascade needed; the builder may add one).

## Delivery

Twillingate's dispatcher pattern (`internal/inbox/dispatch.go` there):

- Polls due deliveries every 5 s, up to 50 per pass, 30 s timeout per send.
- Claim before send: a conditional update (`pending` or expired lease ->
  `leased` until now + 2 min); only the claimer sends.
- `Sender` interface: `Channel() string`, `Send(ctx, recipient, Message) error`;
  errors classified permanent (4xx except 408/429; 403 also disconnects
  Telegram) or temporary (network, 5xx, 408, 429 honouring `retry_after`).
- Backoff 1 m, 5 m, 15 m, then hourly, inside the user's window. Skipped when
  the notification is resolved or dismissed, the payment date has passed, or
  after 6 window hours of failures.
- A send that succeeded but whose status write failed is kept in memory and
  only the write is retried, so nothing is sent twice.
- Messages are rendered at send time in the user's language
  (`internal/infra/i18n`, new `notifications` namespace).

## API

New feature package `internal/notification` (archtest auto-detects it); it
reads accounts, balances, transactions, recurring templates, folders and user
timezone/language through ports wired in `internal/server`
(`glue_notification_*.go`).

- `GET  /api/v1/notification/get-settings`: rule fields and `telegram`:
  `{available, connected, connectedAt}`.
- `POST /api/v1/notification/update-settings`
- `POST /api/v1/notification/create-telegram-link`: `{url, expiresAt}`
- `POST /api/v1/notification/disconnect-telegram`
- `GET  /api/v1/notification/get-notification-list`: active rows for the Inbox,
  with live display names.
- `POST /api/v1/notification/dismiss-notification`

Readonly users (402 on writes): `update-settings`, Telegram connect/disconnect
and dismiss are allowed (receiving notices, not changing data) and added to the
middleware allowlist. Readonly users keep receiving warnings.

## Rules the repo requires

- apiparity goldens for every new route; regression plan items; METRICS events
  (`appNotificationSettingsUpdated`, `appTelegramConnected`,
  `appTelegramDisconnected`, `appNotificationDismissed`); offline coverage;
  i18n keys in all 11 catalogues (bot replies and messages included);
  `ECONUMO_TELEGRAM_BOT_TOKEN` in `docs/full.env.example`; a user doc on
  creating the bot with BotFather.
- Logging: user/notification/account ids and `err_type` only; never chat ids,
  tokens, codes, amounts or names.

## Left to the builder

- User options vs. a settings table.
- Exact message wording per language; Inbox row layout within the existing
  Inbox style.
- Whether the job and the dispatcher share one goroutine.
- SPA refresh of the notification list: refetch on Inbox open and window
  focus; transaction, recurring and account mutations invalidate it.

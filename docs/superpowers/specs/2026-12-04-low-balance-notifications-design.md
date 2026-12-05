# Low balance warnings for upcoming payments (Inbox + Telegram)

## Intent

Direct debits (electricity every second month, a loan, a subscription) take
money from an account on a known date. The user needs to know, early enough to
move money, when an account will NOT cover an upcoming payment. Today nothing
warns: the Inbox "Due" section only lists recurring payments whose date has
already arrived, and only while the app is open.

One notification: **low balance**.

> Checking needs 40.00 EUR more to cover Electricity (120.00 EUR) on 12 Dec.

An upcoming payment is money due to leave the account on a day from today on:
an unposted recurring payment, or a real transaction entered with a date from
today on.

Delivered to the **Inbox** and to **Telegram** first. Web push is wanted later,
as another channel driver; the design must make it one more sender, not a
rework.

## Goals

- One rule per user: "warn me when an account can't cover a payment in the
  next N days" (on/off, N), plus the hour notifications may start each day.
- The server decides when a warning is due and records it; the Inbox is the
  authoritative list. Telegram (and later channels) deliver a copy of each new
  warning at most once.
- Telegram through ONE Econumo bot per server: the operator configures a bot
  token; a user links their private chat from Settings and confirms it there.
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
- Running several Econumo processes against one database as a supported
  setup. Only a brief overlap during a deploy must stay safe (no duplicate
  sends, no lost bot commands).

## Anti-goals

- The same warning sent to Telegram twice (restart, retry, two ticks, deploy
  overlap, the payment being posted).
- A Telegram message at night.
- Any data reaching a Telegram chat its Econumo user did not confirm in an
  authenticated session.
- Another user's private account name reaching a warning.
- A bot token, chat id, link code or `ECONUMO_URL` credentials in logs, errors
  or messages.
- Breaking a server without a bot token: Telegram simply isn't offered.
- A warning that flickers out of a projection that never existed (half-read
  state mid-post).

Accepted limitation: Telegram's `sendMessage` has no idempotency key, so an
ambiguous send (request written, response lost) is NOT retried; the Inbox still
holds the warning. "At most once" wins over "at least once".

## Approaches

1. **Server decides and records (chosen).** A background job projects every
   watched account's balance over the next N days in the owner's timezone and
   reconciles one warning row per uncovered payment. A dispatcher delivers new
   rows to connected channels. The Inbox lists the same rows. One source of
   truth; a new channel is one more `Sender`.
2. Inbox computed in the SPA (like "Due" today), server repeats the logic only
   for Telegram. Faster to ship, but the rule lives in Go and TypeScript and
   drifts. Rejected.

Telegram linking: **one Econumo bot per server** (chosen) vs. each user
bringing their own bot token and chat id. Own-bot is awkward for non-technical
users and impossible to make one-tap on app.econumo.com. Rejected.

Settings location: **Settings -> Profile -> Notifications** (decided by the
user). Not "Connected apps": that page lists apps that read Econumo over MCP
and appears only with an https `ECONUMO_URL`; Telegram must work on plain-http
home servers.

## Behaviour

### Which accounts, who is told

Accounts the user OWNS, not deleted, not in one of the user's hidden folders.
The owner is told about every payment on the account, whoever entered it (a
partner's rent on my joint account concerns my account). Members of a shared
account are not warned in v1.

Eligibility (rule on, account owned and not deleted, not hidden, payment within
the window) is checked at reconciliation, again when the Inbox lists rows, and
again right before each send. A row that stops being eligible is resolved.

### Clock

Each reconciliation captures ONE instant and the owner's stored timezone
(`users.timezone`, UTC when unset or invalid). `today` is the local calendar
date at that instant. All date bounds are calendar midnights in the repo's
wall-clock convention (the same one account balances and recurring dates use),
derived from that local date, never from the process or request zone. The
window is `[today, today + N + 1)` (exclusive end), N 1-14, default 3. Tests
cover the last included day at 23:59 local and a DST change.

### Projection (per watched account)

1. **Opening balance:** the account balance from every stored transaction
   dated BEFORE today (`< today`), computed with the same SQL semantics as the
   existing balance (stored amounts of each leg).
2. **Events**, each a signed delta for THIS account from stored values
   (`vo.Decimal`, never floats):
   - real transactions dated in the window: an expense `-amount`; income
     `+amount`; a transfer `-amount` on its source account and
     `+amount_recipient` (the stored recipient leg) on its recipient account; a
     transfer between two legs of the same account nets both legs;
   - unposted recurring occurrences that take money OUT of this account
     (expense templates, transfer templates whose source is this account; any
     owner), from `model.ProjectOccurrences(template, today, today + N + 1)`,
     which already handles end dates, month-end clamping and collapsing an
     overdue backlog to its first occurrence;
   - scheduled (unposted) recurring income and incoming transfer templates are
     NOT added: deliberately conservative.
3. **Day order:** days ascending. Within a day: all credits first; then real
   debits in the account's own transaction order (oldest sort key first, i.e.
   the order the account list shows bottom-up); then template debits by
   `DueAt`, then template id. (Deterministic; credits first because money that
   arrives the same day is usually there before the debit.)
4. Walk the events with a running balance. A **payment** is an event with a
   strictly negative delta. A payment is **uncovered** when the running balance
   after it is below zero. Its **needed** amount is `-running balance` after it
   (uncapped: what must be moved in to cover this payment and everything before
   it). Acceptance example: opening 60, same day real debits 70 then 20 in sort
   order: the 70 is uncovered (needs 10), the 20 is uncovered (needs 30).
5. **Overdue template occurrences** (`IsOverdue`, filed today) reduce the
   running balance as day-`today` template debits but never create or reopen a
   warning of their own: the Inbox "Due" section already asks about them.
6. A real debit dated today stays a payment all of today (a direct debit can
   land in the evening); from tomorrow it is history.

### Warning identity

- A real transaction's warning is keyed by the transaction id alone; its date,
  amount and account may change and the row follows (date/amount/needed
  updated, resolved if it moved to an ineligible account).
- A recurring occurrence's warning is keyed by `(template id, DueAt)`.
- **Posting carries identity over.** `recurring.Post` reads the template under
  its row lock before `Advance`; at that point it calls a new
  `PostedListener` port (wired to the notification feature, in the same DB
  transaction) with `(template id, DueAt, created transaction id)`. The
  notification feature rekeys any row for `(template id, DueAt)` to
  `(transaction, id)`, keeping its delivery and dismissal state. Posting with
  an edited amount or date therefore never sends a second message.
- Editing a template's next date creates a new occurrence identity (a user
  action; a fresh warning is acceptable). Skip and Complete resolve the row.

### Reconciliation

- One worker goroutine (started only by `serve`) ticks every 5 minutes and
  reconciles users one at a time: users with the rule on and at least one
  owned account, plus users holding active or candidate rows (so ineligible
  rows get resolved too).
- Each user's reconciliation reads its inputs in ONE database transaction
  that gives a consistent snapshot (SQLite: a single read transaction;
  PostgreSQL: `REPEATABLE READ` for that transaction), and writes the row
  changes and delivery rows in a second, short write transaction that first
  re-reads the rows it changes (row version check), so an older overlapping
  tick cannot reopen what a newer one resolved.
- **Confirmation:** a newly uncovered payment first becomes a `candidate`. It
  becomes an active warning (shown in the Inbox, deliveries created) only if a
  later reconciliation, at least 4 minutes after, still finds it uncovered.
  This absorbs half-entered state (an expense entered before the matching
  transfer in) and any transient read.
- Active row still uncovered: amount, date and needed updated. No longer
  uncovered (top-up, deleted, skipped, completed, ineligible, past date):
  resolved; no "all good" message. Uncovered again later (same identity):
  reopened, needed updated, shown again; Telegram is not sent again if it was
  already sent or its outcome is unknown. If it resolved before its first send
  and reopens, its pending delivery is kept (still sent once).
- A dismissed row is never shown or reopened again.
- A row resolves when its payment date is before `today`.
- Rows are created only inside the user's notification window (below);
  reconciliation of existing rows (resolve, update) runs at any hour.

### Timing

- Setting: **notification hour**, 5-21, default 9. Window `[hour:00, 22:00)`
  in the owner's timezone, half-open. Candidates may be found at any hour;
  they are promoted to active warnings only inside the window. Every send is
  rechecked against the window immediately before the network call.
- A pending delivery outside the window waits for the next window.
- A delivery is skipped (never sent) when its row is resolved or dismissed
  at send time, its payment date has passed, its link was replaced or
  removed, or 24 hours have passed since the warning became active.

### Channels

- **Inbox** (authoritative, always on): a "Low balance" section placed before
  "Due". Each row: account, payment name (payee, else category, else
  description; a transfer "to <recipient account>" when the owner can see that
  account, else "Transfer" with no name), amount, date ("today", "tomorrow",
  date), needed amount in red. Tapping opens the account page; real
  transactions scroll to their date (the page's existing initial scroll
  otherwise skips future rows), recurring occurrences open the recurring
  payment's editor. No Post/Skip on these rows. Dismiss action. Rows count in
  the Inbox badge and take part in `useInbox` loading, error and offline state.
  The SPA refetches the list on Inbox open, on window focus, every 60 s while
  the app is visible, and after transaction, recurring and account mutations.
- **Telegram:** one message per warning when it becomes active (the first
  window send). Plain text, user's language, with a link to the Inbox built
  from the parsed `ECONUMO_URL` scheme+host+path only (no userinfo, query or
  fragment), omitted when `ECONUMO_URL` is unset. Names follow the same rules
  as the Inbox (owner's authorized view; hidden recipient -> "Transfer").

### Telegram bot

- Config: `ECONUMO_TELEGRAM_BOT_TOKEN`. Unset = Telegram not offered. A
  malformed token (not `<digits>:<chars>`) fails boot like other strict config.
  The worker (not `server.Build`) calls `getMe` when it starts, retrying in the
  background; until it succeeds, and while `getUpdates` answers 409 (a webhook
  is set or another poller runs), connecting is unavailable but existing links
  still show and can be disconnected. The bot's numeric id from `getMe` is
  stored with each link and with the update offset: links made with another bot
  id are inactive (shown as "Reconnect needed").
- The Telegram client is the only code that sees the token; every error it
  returns is a classified sentinel (`permanent`, `temporary`, `unknown`,
  `blocked`) with no URL, body or token. Tests use a sentinel token and assert
  it never appears in logs or errors.

#### Linking (two-step, confirmed in Econumo)

1. Settings -> "Connect Telegram" calls `create-telegram-link` (authenticated,
   under the user row lock, binding the code to the user's
   `credentials_generation`). It returns `https://t.me/<bot>?start=<code>`:
   32 random bytes base64url, stored as sha256, valid 10 minutes, one per user
   (a new one replaces the old). The deep link is never logged.
2. The user presses Start. The poller, on a private `/start <code>`,
   atomically consumes the code (exists, unexpired, generation matches, user
   active) and creates a PENDING pairing `(user, chat id, Telegram display
   name, bot id)`, valid 10 minutes. The bot replies "Return to Econumo and
   confirm" (user's language). Invalid/expired code: "This link has expired,
   open Econumo to get a new one".
3. The Settings page, polling `get-settings`, shows "Connect Telegram account
   <display name>?" with Confirm / Cancel. `confirm-telegram-link`
   (authenticated, user row lock, generation check) turns the pairing into the
   link; if that chat was linked to another user, that link is removed (its
   pending deliveries are skipped). The bot then says "Connected to Econumo".
   Nothing is ever sent to a chat that has not been confirmed.

#### Polling

- Long poll `getUpdates` (timeout 30 s). Each update's effect and the new
  offset (stored per bot id) commit in ONE transaction; only then is the next
  offset requested. Polling is guarded by a lease row per bot id (renewed each
  poll, 2 minute expiry) so an overlapping deploy has one poller.
- `/stop` removes the chat's link (if any). Other messages get a short help
  reply. Non-private chats are ignored.

#### Disconnect and credential events

- Settings `disconnect-telegram`, `/stop`, or a `blocked` (403) result: the
  link row is deleted and its pending deliveries skipped. A 403 applies only
  to the link id the failed delivery was bound to.
- `reclaimCredentials` (reset-password, `user:change-password`) and
  `user:deactivate` delete the user's link, codes and pending pairings and skip
  pending deliveries, inside their own transaction, through a port wired in
  BOTH the HTTP server and the CLI container (even with no bot configured).
  The generation bump also fences any code or confirmation in flight.
- Deleting a user deletes everything.

### Settings page

```
Settings -> Profile -> Notifications

  Channels
    Inbox                                   always on
    Telegram   Connected  [Disconnect]      (or [Connect Telegram])
               (row hidden when the server has no bot token)

  Low balance
    Warn when an account can't cover a payment   [on]
    Look ahead                                    [3] days   (1-14)
    Send notifications from                       [09:00]    (05:00-21:00)
```

Writes are disabled offline (`useOnline`).

## Data

Migration (both engines, one version above every released one):

- Settings: user options `notify_low_balance` (absent = on), `notify_days`
  (absent = 3), `notify_hour` (absent = 9), written together through the user
  feature's locked mutation (`LockRow` then save), validated together.
- `telegram_links`: `id` PK, `user_id` unique, `bot_id`, `chat_id` unique,
  `display_name`, `connected_at`.
- `telegram_link_codes`: `code_hash` PK, `user_id` unique,
  `credentials_generation`, `expires_at`.
- `telegram_pairings`: `user_id` PK, `bot_id`, `chat_id`, `display_name`,
  `credentials_generation`, `expires_at`.
- `telegram_bot_state`: `bot_id` PK, `update_offset`, `lease_owner`,
  `lease_until`.
- `notifications`: `id`, `user_id`, `kind` (`low_balance`), `state`
  (`candidate|active|resolved|dismissed`), `account_id`, `payment_kind`
  (`transaction|recurring`), `payment_id`, `due_at` (recurring identity date;
  NULL for transactions), `payment_date`, `amount`, `needed`, `first_seen_at`,
  `activated_at`, `updated_at`, `resolved_at`, `version`. Unique
  `(user_id, payment_kind, payment_id, due_at)` (with a NULL-safe expression
  or a sentinel date for transactions; builder's call). `kind` lets later
  kinds (reminders) share the table.
- `notification_deliveries`: `notification_id`, `channel`, `link_id`,
  `status` (`pending|sending|sent|unknown|failed|skipped`), `attempts`,
  `next_attempt_at`, `claim_id`, `claim_until`, `error_kind`, `sent_at`. PK
  `(notification_id, channel)`. Created when the row becomes active, for
  channels linked at that moment, bound to that `link_id`.

Purge notifications (and deliveries) 90 days after `payment_date`; candidates
older than a day are deleted.

## Delivery

- Polls due deliveries every 5 s. Each delivery is claimed individually right
  before its send: a conditional update `pending (due) -> sending` setting
  `claim_id` and `claim_until = now + 2 min`; only the claimer sends. Before the network call it re-checks: row
  active, delivery's `link_id` still the user's current link, inside the
  window.
- Outcomes:
  - confirmed `200`: `sent` (status write fenced by `claim_id`; if that write
    fails it is retried in memory, never re-sent);
  - `permanent` (4xx other than 403/408/429): `failed`;
  - `blocked` (403): `failed`, link removed (only if it is still that
    `link_id`);
  - `temporary` (connection refused before the request was written, 5xx,
    408, 429 honouring `retry_after`): back to `pending` with backoff 1 m,
    5 m, 15 m, then hourly;
  - `unknown` (timeout or connection loss after the request was written, or a
    process that died holding a claim): `unknown`, never re-sent
    automatically.
- A `sending` row whose claim expired becomes `unknown` (the process may have
  sent it), not `pending`.
- `Sender` interface: `Channel() string`, `Send(ctx, recipient, Message)
  error` returning the classified errors above.
- Messages are rendered at send time in the user's language
  (`internal/infra/i18n`, new `notifications` namespace); one warning per
  message keeps it far below Telegram's 4096-character limit.

## API

New feature package `internal/notification` (archtest auto-detects it); it
reads accounts, balances, transactions, recurring templates, folders and user
timezone/language/generation through ports wired in `internal/server`
(`glue_notification_*.go`). `server.Build` returns the worker UNSTARTED;
`serve` starts and cancels it (like the existing pollers). The clock and the
Telegram client are injected; tests use fakes.

- `GET  /api/v1/notification/get-settings`: `{lowBalance: {enabled, days,
  hour}, telegram: {available, connected, displayName, connectedAt,
  reconnectNeeded, pending: {displayName, expiresAt} | null}}`.
- `POST /api/v1/notification/update-settings`: `{enabled, days, hour}`.
- `POST /api/v1/notification/create-telegram-link`: `{url, expiresAt}`.
- `POST /api/v1/notification/confirm-telegram-link`
- `POST /api/v1/notification/cancel-telegram-link`
- `POST /api/v1/notification/disconnect-telegram`
- `GET  /api/v1/notification/get-notification-list`: the caller's active
  rows, ordered by `payment_date`, then account name, then id; names resolved
  through the caller's authorized view.
- `POST /api/v1/notification/dismiss-notification`: `{id}`, scoped to the
  caller.

Every query is scoped to the authenticated `user_id`. Readonly users (402 on
writes): all the POSTs above are allowed (receiving notices, not changing
data), added to `middleware.ReadonlyAllowedPaths` (not `ReadScopePaths`).
Readonly users keep receiving warnings.

apiparity: a scenario per route; the `start=` code in the link golden is
normalized by a narrowly scoped rule.

## Rules the repo requires

- apiparity goldens; regression plan items; METRICS events
  (`appNotificationSettingsUpdated`, `appTelegramConnected`,
  `appTelegramDisconnected`, `appNotificationDismissed`); offline coverage;
  i18n keys in all 11 catalogues (bot replies and messages included);
  `ECONUMO_TELEGRAM_BOT_TOKEN` in `docs/full.env.example`; a user doc on
  creating the bot with BotFather.
- Logging: user/notification/account ids and `err_type` only; never chat ids,
  display names, tokens, codes, deep links, amounts or account names.

## Left to the builder

- Exact message wording per language; Inbox row layout within the existing
  Inbox style.
- Whether the reconciler and the dispatcher share one goroutine.
- How the unique key handles the NULL `due_at`.

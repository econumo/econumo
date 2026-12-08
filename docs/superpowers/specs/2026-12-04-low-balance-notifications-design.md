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
  next 3 days" (on/off), plus the daily range of hours notifications may be
  shown and sent in, and an Inbox switch.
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

### One channel per installation (decided 2026-12-05)

The operator chooses ONE external channel for the whole installation; users
never pick between channels. The channel is the scheme of one URL,
`ECONUMO_NOTIFY_URL`; Telegram (`telegram://<bot-token>@telegram`) is the first
and only one built now. The cloud (app.econumo.com) will use web push only and
does not configure a bot; until web push exists, cloud users get the Inbox
section only. Web push will be another scheme of the same variable, so two
channels are never active together. The Inbox
section is not a channel and is always on.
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
   watched account's balance over the next 3 days in each recipient's timezone and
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

Every user with WRITE access to the account is told (decided 2026-12-05): the
owner and every member whose accepted share lets them add transactions (the
same rule the SPA's `canWriteToAccount` uses; read-only members are not told).
Each recipient is judged on their own: the account must not be deleted and not
be in one of THAT user's hidden folders, and their own rule, range and Inbox switch
apply. A recipient is told about every payment on the
account, whoever entered it. Each recipient has their own warning row (own
dismissal, own Telegram message).

Eligibility (rule on, write access, account not deleted, not hidden, payment within
the window) is checked at reconciliation, again when the Inbox lists rows, and
again right before each send. A row that stops being eligible is resolved.

### Clock

Each reconciliation captures ONE instant and the recipient's stored timezone
(`users.timezone`, UTC when unset or invalid). `today` is the local calendar
date at that instant. All date bounds are calendar midnights in the repo's
wall-clock convention (the same one account balances and recurring dates use),
derived from that local date, never from the process or request zone. The
window is `[today, today + 4)` (exclusive end; look-ahead fixed at 3 days). Tests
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
     (expense templates, transfer templates whose source is this account and
     whose recipient is another account; a same-account transfer template has
     a zero delta and is ignored; any owner), from `model.ProjectOccurrences(template, today, today + N + 1)`,
     which already handles end dates, month-end clamping and collapsing an
     overdue backlog to its first occurrence;
   - scheduled (unposted) recurring income and incoming transfer templates are
     NOT added: deliberately conservative.
3. **Day order:** days ascending. Within a day: all credits first; then
   debits that are NOT payments (history: spent and entered today, overdue
   template occurrences); then real payments in the account's own transaction
   order (oldest sort key first, i.e. the order the account list shows
   bottom-up); then template payments by `DueAt`, then template id.
   (Deterministic; money already gone today is applied before testing today's
   upcoming payments, so a coffee recorded this morning cannot hide an evening
   direct debit entered yesterday.)
4. Walk the events with a running balance. A **payment** is an event with a
   strictly negative delta that is either a template occurrence (not overdue)
   or a real transaction ENTERED IN ADVANCE: dated after today, or dated today
   but created (recipient tz) before today. Money spent today and entered today
   (a coffee, an account's opening-balance correction, which is dated at
   creation) reduces the running balance but is history, not an upcoming
   payment, and never gets a warning. The account's **kind** sets its
   **floor** (spec `2026-12-07-account-kinds-design.md`, "Balance rules"):
   `none` and `checking` stop at minus the below-zero limit, or 0 when none
   is set (`none` never takes a limit); `credit_card` stops at minus its
   limit and never warns while no limit is set; `savings` stops at 0. A limit
   counts only for a kind that takes one; an unknown kind behaves as `none`.
   There is no opening-balance exception: an account that opens below its
   floor warns about its next payment. A payment is **uncovered** when the
   running balance after it is below the floor (equal is covered). Its
   **needed** amount is `floor - running balance` after it (uncapped: what
   must be moved in to cover this payment and everything before it); it is
   kept exact and shown rounded UP to the currency's decimal places, so a
   0.001 shortfall reads 0.01. Acceptance examples (kind `none`): opening 60,
   same day real debits 70 then 20 in sort order: the 70 is uncovered (needs
   10), the 20 is uncovered (needs 30). Opening 50, 60 spent today and
   entered today, rent 500 tomorrow: the rent is uncovered (needs 510).
   Opening 0 and a payment of 20: uncovered (needs 20). Opening -50 and a
   payment of 20: uncovered (needs 70). A credit card at -1800 with limit
   2000: a payment of 200 is covered, 300 needs 100; the same card with no
   limit, or at -1200 with a monthly 15 subscription and no limit, never
   warns. A dispatch whose projection was read under another kind or limit
   than the account has at its claim neither sends nor resolves; the next
   dispatch projects again.
5. **Overdue template occurrences** (`IsOverdue`, filed today) reduce the
   running balance as day-`today` history debits but never create or reopen a
   warning of their own: the Inbox "Due" section already asks about them.
   Accepted limitation: account balance corrections carry no marker; one dated
   at creation counts as history, but if a browser in a timezone ahead of the
   recipient's stored one dates it tomorrow it can be warned about once.
6. A real debit entered in advance and dated today stays a payment all of
   today (a direct debit can land in the evening); from tomorrow it is
   history. Accepted gap: a debit entered after the window closes and dated
   tomorrow is first seen tomorrow, when it already counts as entered in
   advance (created before its date), so it is still warned about.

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

- **One worker per database.** The notification worker (reconciler,
  dispatcher and Telegram poller) runs only while it holds the single
  `notification_worker_lease` row (owner = random id per process, expiry
  2 minutes, renewed every 30 s). Every write the worker makes (row changes,
  delivery claims and outcomes, poller offsets and update effects) happens in a
  transaction that first checks, with a conditional update, that this process
  still owns an unexpired lease (a fencing token: the lease row carries a
  generation that increments on takeover and is compared). A process that lost
  the lease stops all three loops and retries acquiring every 30 s. This is
  what makes a deploy overlap safe; there is no further per-row versioning.
- Every `ECONUMO_NOTIFY_CHECK_INTERVAL` (default 1 h, 1 m to 1 h; the first pass runs when the worker starts) the reconciler processes users one at a time: users with
  the rule on and at least one account they can write to, plus users holding candidate or
  active rows (so ineligible rows get resolved too). It reads a user's inputs
  in ONE transaction that gives a consistent snapshot (SQLite: one read
  transaction; PostgreSQL: `REPEATABLE READ`), then writes the outcome in a
  short fenced write transaction. API writes (dismiss, posting rekey) and the
  worker serialize on the notification row (`SELECT ... FOR UPDATE` on
  PostgreSQL; SQLite's single writer).
- **Confirmation:** a newly uncovered payment is stored as a `candidate` at
  any hour, with `first_seen_at`. A candidate found covered again is deleted
  (so `first_seen_at` restarts next time). A candidate is promoted to an active
  warning (shown in the Inbox, deliveries created, `activated_at` set) by a
  reconciliation inside the user's window that still finds it uncovered and
  runs at least 4 minutes after `first_seen_at`. This absorbs half-entered
  state (an expense entered before the matching transfer in).
- Active row still uncovered: amount, date and needed updated. No longer
  uncovered (top-up, deleted, skipped, completed, ineligible, past date):
  resolved; no "all good" message. Uncovered again later (same identity):
  reopened (at any hour, it is already known), needed updated, shown again;
  Telegram is not sent again if it was already sent, failed or unknown. A
  delivery still `pending` while its row is resolved is PARKED (the dispatcher
  only sends for active rows) and is sent if the row reopens within its
  lifetime; its 24-hour lifetime counts from the FIRST `activated_at`.
- A dismissed row is never shown or reopened again.
- A row resolves when its payment date is before `today`.
- Promotion happens only inside the user's notification window (below);
  candidates and the reconciliation of existing rows (resolve, update,
  reopen) run at any hour.

### Timing

- The check interval is `ECONUMO_NOTIFY_CHECK_INTERVAL`, default 1 h, at most 1 h: the
  narrowest notification range is one hour, and a longer interval with a fixed phase
  could never run inside it, so its candidates would never be promoted. A candidate is
  promoted only by a later check at least 4 minutes after it was first seen, so with
  the default a new shortage shows up 1-2 hours after it is entered (sooner after
  a restart, or when a posting or edit triggers a re-projection).
- Setting: **notification range** start-end (see Settings page), default 09:00-22:00. Window `[start:00, end:00)`
  in the recipient's timezone, half-open. Candidates may be found at any hour;
  they are promoted to active warnings only inside the window. Every send is
  rechecked against the window immediately before the network call.
- A pending delivery outside the window waits for the next window.
- A delivery is skipped (never sent) when its row is dismissed, its payment
  date has passed, its link was replaced or removed, or 24 hours have passed
  since the row's first activation. While the row is resolved it is parked
  (see Reconciliation).

### Channels

- **Inbox** (authoritative, always on): a "Low balance" section placed before
  "Due". Each row: account, payment name (payee, else category, else
  description; a transfer "to <recipient account>" when the recipient can see that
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
  fragment), omitted when `ECONUMO_URL` is unset and when that recipient's
  Inbox switch is off (the link would lead to a list they hid). Names follow the same rules
  as the Inbox (recipient's authorized view; hidden recipient -> "Transfer").
  Every variable text (account, payee, category, description) is cut to 64
  characters with an ellipsis, so a message stays far below Telegram's 4096
  characters; amount, date and needed amount are never shortened. If the
  rendered message would still exceed 4096 characters, the Inbox link is
  dropped.

### Telegram bot

- Config: `ECONUMO_NOTIFY_URL`, one shoutrrr-style URL naming the
  installation's channel: `telegram://<bot-token>@telegram`. Unset = no
  external channel (Inbox only). A malformed URL or token (not
  `<digits>:<chars>`), a `chats` parameter (users link their own chats), an
  unknown parameter or any other scheme ("unsupported notification channel",
  naming only the scheme) fails boot like other strict config; errors never
  repeat the URL. Future channels (smtp, whatsapp, webpush) become new schemes.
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

1. Settings -> "Connect Telegram" calls `start-channel-link {provider: "telegram"}` (authenticated,
   under the user row lock, binding the code to the user's
   `credentials_generation`). It returns `https://t.me/<bot>?start=<code>`:
   32 random bytes base64url, stored as sha256, valid 10 minutes, one per user
   (a new one replaces the old). The deep link is never logged.
2. The user presses Start. The poller, on a private `/start <code>`,
   atomically consumes the code (exists, unexpired, generation matches, user
   active) and creates a PENDING pairing with an immutable `id`, `(user, chat
   id, Telegram display name, bot id)`, a random 6-digit challenge (stored
   hashed), valid 10 minutes; it replaces any earlier pairing of that user. The
   bot replies with the challenge: "Your Econumo code: 123456. Enter it in
   Econumo to finish connecting." Invalid/expired code: "This link has expired,
   open Econumo to get a new one". These replies answer a message the person
   just sent, so they ignore the notification window and carry no financial
   data.
3. The Settings page, polling `get-settings`, shows "Enter the code Telegram
   sent to <display name>" with a code field, Confirm and Cancel.
   `confirm-channel-link {provider, verificationId, code}` (authenticated session, user row
   lock, generation check, the exact pairing id, unexpired, challenge matches;
   5 wrong codes delete the pairing) turns the pairing into the link; if that
   chat was linked to another user, that link is removed (its pending
   deliveries are skipped). `cancel-channel-link {provider, verificationId}` deletes only
   that pairing. The bot then says "Connected to Econumo". Nothing about money
   is ever sent to a chat that has not been confirmed.
4. **Session only.** `start-channel-link` and `confirm-channel-link` require
   the caller's token to be a `session` (not a PAT or OAuth token) and, under
   the user row lock, re-check that this token is still a live session of the
   user (the PAT-creation precedent in `internal/user/pat.go`), so a request
   that waited behind a password reclaim fails.

#### Polling

- Long poll `getUpdates` (timeout 30 s), only while holding the worker lease.
  Each update's effect and the new offset (stored per bot id) commit in ONE
  fenced transaction, which also skips any update whose id is below the stored
  offset (already processed by someone else); only then is the next offset
  requested.
- Telegram picks update ids at random after a week without updates, so a
  stored offset older than 6 days (`offset_updated_at`) is first CLEARED in a
  fenced transaction, then the poll omits `offset` (every earlier update was
  already confirmed), and the first committed update sets the new offset.
- A poll asks for at most 20 updates. A response over the 1 MiB read cap is
  asked for again with half the limit, down to 1; a single update still over
  the cap, or one the client cannot read, is returned with its id only, so it
  is confirmed without effect. An update whose handling fails 3 times in a row
  (a lost lease does not count) is confirmed without effect and logged.
- `/stop` removes the link of THAT bot id and chat (if any) and deletes
  pending pairings for that bot and chat. Other messages get a short help
  reply. Non-private chats are ignored.

#### Disconnect and credential events

- Settings `disconnect-channel {provider: "telegram"}`, `/stop`, or a `blocked` (403) result: the
  link row is deleted and its pending deliveries skipped. A 403 applies only
  to the link id the failed delivery was bound to.
- Send boundary: the dispatcher's claim transaction checks the link row and
  sets the delivery to `sending`; disconnect, reclaim and reassignment delete
  the link and skip non-`sending` deliveries in their own transaction. So no
  send STARTS after a disconnect commits; a request already claimed (at most
  one per chat, seconds) may still complete. This is the contract.
- A stored link stays visible with Disconnect in Settings even when the bot
  token is removed or the bot is unavailable, so a connection can always be
  revoked.
- `reclaimCredentials` (reset-password, `user:change-password`) and
  `user:deactivate` delete the user's link, codes and pending pairings and skip
  pending deliveries, inside their own transaction, through a port wired in
  BOTH the HTTP server and the CLI container (even with no bot configured).
  The generation bump also fences any code or confirmation in flight.
- Deleting a user deletes everything.

### Settings page

Redesigned 2026-12-06 (product owner): time range first, one toggle per use
case, channels last. General copy (intro, hints, labels) is channel-neutral:
channel names appear only in their own rows and in channel messages, because a
channel may be disabled or not configured and so invisible.

```
Settings -> Profile -> Notifications

  Send notifications between   [09:00] and [22:00]

  What to notify about
    Low balance - an account can't cover an upcoming payment   [on]

  Channels
    Inbox                                         [on]
    Telegram   Connected - Dmitry   [Disconnect]   (or [Connect Telegram])
               (row hidden when no channel is configured AND the user has no
                stored destination; a stored one always keeps Disconnect)
```

- Time range: whole hours, start 05:00-22:00, end 06:00-23:00, start < end,
  same day (no overnight range). Default 09:00-22:00. It applies to every
  channel: candidates are promoted (and Telegram sends happen) only inside
  `[start, end)` in the recipient's timezone.
- Look-ahead is FIXED at 3 days (decided 2026-12-06); there is no setting.
- Inbox toggle (default on): off = low-balance warnings are not listed in the
  Inbox and do not count in its badge (`get-notification-list` returns no
  items). Warnings are still reconciled, so Telegram keeps working and turning
  the Inbox back on shows the current ones at once. The rest of the Inbox
  (invites, imports, due payments) is unaffected.
- Telegram stays Connect / Disconnect.
- The Channels section is drawn from get-settings' `channels` list, in its
  order, through a `provider -> row` registry (Inbox toggle row, Telegram
  connect row); a provider the SPA has no row for renders nothing, and no
  channel is shown that the server did not list.

Writes are disabled offline (`useOnline`).

## Data

Migration (both engines, one version above every released one):

- Settings: user options `notify_low_balance` (absent = on), `notify_inbox`
  (absent = on), `notify_from` (absent = 9), `notify_to` (absent = 22), written together through the user
  feature's locked mutation (`LockRow` then save), validated together.
- Provider-neutral destination tables (decided 2026-12-05, reviewed with
  Codex): nothing in the schema is Telegram-shaped; Telegram today, email,
  WhatsApp and web push later use the same three tables.
  - `notification_destinations`: one VERIFIED destination. `id` (immutable;
    a reconnect creates a new id), `user_id`, `provider` (`telegram`, later
    `email`, `whatsapp`, `webpush`), `address` (NOT NULL: Telegram chat id as
    text, later an email address, phone, push endpoint), `sender_instance_id`
    (TEXT, NOT NULL, '' when the provider has none; Telegram: the bot's numeric
    id from getMe), `display_name`, `data` (TEXT holding JSON validated by a
    typed Go encoder; provider extras such as push keys; '{}' for Telegram),
    `connected_at`. Unique `(provider, address)`. Whether a user may hold one or
    several destinations of a provider is the provider adapter's policy,
    enforced under the user row lock: Telegram (and later email/WhatsApp) =
    one per user; web push = one per browser subscription.
  - `notification_verifications`: link attempts in progress. `id` (immutable,
    the pairing id the SPA confirms), `user_id`, `provider`, `stage`
    (`token` = the deep-link code waiting for /start; `challenge` = the code the
    user must type into Econumo), `secret_hash` (sha256, unique), `address`,
    `sender_instance_id`, `display_name` (NULL/'' at stage token),
    `attempts`, `credentials_generation`, `expires_at`. At most one row per
    `(user_id, provider, stage)` (partial unique index or upsert by those
    keys), so a new Connect replaces only the earlier token and a challenge
    already shown stays usable, exactly as today. Email will start directly at
    stage `challenge` bound to the submitted address.
  - `notification_cursors`: `(provider, sender_instance_id)` PK,
    `update_offset`, `offset_updated_at`. Per bot, so switching bots and back
    never reuses another bot's offset.
  Rules carried over unchanged: /stop deletes the active destination for
  (provider, sender_instance_id, address) and skips its pending deliveries,
  and deletes every challenge for that sender instance and address, in the same
  fenced update transaction. Confirm, in one transaction under the user row
  lock: consume the exact challenge (caller, provider, id, stage, unexpired,
  generation, constant-time compare, wrong guesses committed, 5th deletes),
  find the displaced destinations (the user's previous one for a
  single-destination provider; any destination with the same provider and
  address, across sender instances and users), skip their pending deliveries,
  delete them, then insert the new destination; a unique conflict rolls the
  whole confirm back. Reclaim/deactivate skip pending deliveries of all the
  user's destinations and delete all their destinations and verifications.
- `notification_worker_lease`: single row, `owner`, `generation`,
  `expires_at`.
- `notifications`: `id`, `user_id`, `kind` (`low_balance`), `state`
  (`candidate|active|resolved|dismissed`), `account_id`, `payment_kind`
  (`transaction|recurring`), `payment_id`, `due_at` (recurring identity date;
  NULL for transactions), `payment_date`, `amount`, `needed`, `first_seen_at`,
  `activated_at`, `updated_at`, `resolved_at`. Unique
  `(user_id, payment_kind, payment_id, due_at)` (with a NULL-safe expression
  or a sentinel date for transactions; builder's call). `kind` lets later
  kinds (reminders) share the table.
- `notification_deliveries`: `notification_id`, `destination_id`, `provider`,
  `status` (`pending|sending|sent|unknown|failed|skipped`), `attempts`,
  `next_attempt_at`, `claim_id`, `claim_until`, `error_kind`, `sent_at`. PK
  `(notification_id, destination_id)`. Created when the row first becomes
  active: one per verified destination of the installation's provider that
  the user holds at that moment (several for web push devices). The claim
  re-checks that exact destination id still exists for that user, provider and
  current sender instance; a late 403 removes only that destination. Deleting
  a destination keeps its delivery history (no cascade delete; skipped
  instead).

Retention: 90 days after `payment_date`, a row's financial and display facts
(`amount`, `needed`, `payment_date`) are cleared and its deliveries deleted,
but the identity row (keys, state, whether a message was sent or its outcome
unknown) is KEPT while the template or transaction it names exists, so a late
post or a redated transaction never warns twice and a dismissal stays final.
Identity rows whose payment no longer exists are deleted. Candidates older
than a day are deleted.

## Delivery

- Polls due deliveries every 5 s. Each delivery is claimed individually right
  before its send: a conditional update `pending (due) -> sending` setting
  `claim_id` and `claim_until = now + 2 min`; only the claimer sends. In the
  claim transaction it re-checks: row active, delivery's `destination_id` still the
  user's destination for the current sender instance, inside the window, and, by RE-PROJECTING that one
  account from a fresh snapshot, that the payment still exists, still belongs
  to the warned account, and is still uncovered (a top-up or a moved payment
  between promotion and send resolves the row instead of sending). The
  needed amount in the message comes from this fresh projection. The
  projection is read just before the claim in one read snapshot (PostgreSQL
  `REPEATABLE READ`; the claim transaction itself is `READ COMMITTED`, where
  the opening balance and the window could see different commits); the claim
  transaction then checks that the locked row still has the same user,
  account and identity, and otherwise puts the delivery back for the next
  pass. Because the snapshot closed before the claim, the claim transaction
  also re-checks the recipient (active, rule on, account still among the ones
  they can write to outside hidden folders); a recipient who lost any of that
  in the gap is treated as covered (the row resolves, nothing is sent).
- Outcomes are written with a context detached from the worker's (bounded at
  5 s), so a result reached while the server shuts down is still recorded
  rather than left `sending` and turned `unknown` after the restart.
- Outcomes:
  - confirmed `200`: `sent` (status write fenced by `claim_id`; if that write
    fails it is retried in memory, never re-sent);
  - `permanent` (4xx other than 403/408/429): `failed`;
  - `blocked` (403): `failed`, link removed (only if it is still that
    `destination_id`);
  - `temporary` (failures known to precede transmission: DNS failure,
    connection refused, TLS handshake failure; and 429, honouring the
    `retry_after` the sanitized error carries): back to `pending` with backoff
    1 m, 5 m, 15 m, then hourly;
  - `unknown` (any 5xx including 502/504, 408, a timeout, or connection loss
    after the request was written, or a process that died holding a claim):
    `unknown`, never re-sent automatically.
- Each send has a 15 s deadline.
- A `sending` row whose claim expired becomes `unknown` (the process may have
  sent it), not `pending`.
- `Sender` interface: `Provider() string`, `SenderInstance() (string, bool)`
  (Telegram: the bot id from getMe, unknown until it answers), `Send(ctx,
  recipient, Message) error` returning the classified errors above. The
  recipient is the destination (`provider`, `address`, `sender_instance_id`);
  the Telegram sender parses the chat id from the address.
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

Notification channels are a server-described LIST and every channel route is
generic (decided 2026-12-06): the SPA never assumes which channels exist. Today
the list is the Inbox plus at most one external channel (the installation's
`ECONUMO_NOTIFY_URL` provider: Telegram today, email/WhatsApp/web push later).

- `GET  /api/v1/notification/get-settings`: `{range: {from, to},
  lowBalance: {enabled}, channels: [...]}`. Every channel entry is
  `{provider, kind}` plus the provider's own fields; `kind` is `toggle`
  (switched through `update-settings`) or `link` (connected through the
  `*-channel-link` routes).
  - Inbox, always first: `{provider: "inbox", kind: "toggle", toggleable: true,
    enabled}`.
  - Telegram: `{provider: "telegram", kind: "link", available, checking,
    connected, reconnectNeeded, displayName, connectedAt,
    pending: {id, displayName, expiresAt} | null}`.
    `checking` is true while a token is configured but the bot is not known yet
    (`getMe` has not answered) or `getUpdates` answers 409: `available` is then
    false and `reconnectNeeded` is not computed, so the SPA polls every 10 s
    until `checking` clears. Otherwise the open Settings page refetches every
    30 s (faster while a link or pairing is under way), so a bot change or a
    newly configured bot shows without a reload.
  - An external channel is listed when the installation offers it (its
    provider is configured, even while `checking`) or the user still has a
    stored destination of it (so it can be disconnected); otherwise it is
    omitted. The SPA renders rows through a `provider -> row` registry and
    renders nothing for a provider it does not know.
- `POST /api/v1/notification/update-settings`: `{from, to, lowBalance, inbox}`
  (hours as integers; booleans), validated together. The Inbox switch stays a
  per-user preference here rather than a generic channel toggle map: the Inbox
  is the only toggle channel, and link channels are never switched on or off
  through this route.
- `POST /api/v1/notification/start-channel-link`: `{provider}` ->
  `{provider, url?, expiresAt}` (`url` is what the user opens, telegram: the
  t.me deep link).
- `POST /api/v1/notification/confirm-channel-link`:
  `{provider, verificationId, code}`.
- `POST /api/v1/notification/cancel-channel-link`: `{provider, verificationId}`.
- `POST /api/v1/notification/disconnect-channel`: `{provider}`; works whether
  or not the installation still offers the provider.
- On the four link routes a blank `provider` is a field error; the Inbox or a
  provider the server does not know is refused with
  `notification.channel_unsupported` (400) before any write. The service
  keeps the shared rules (session only and presenter-live under the user row
  lock, the clock read after the lock, generation binding, counted attempts,
  the exact verification id) and dispatches what differs to a per-provider
  linker (availability, the start URL, the post-confirm reply).
- `GET  /api/v1/notification/get-notification-list`: the caller's active
  rows, ordered by `payment_date`, then account name, then id. Item:
  `{id, kind, accountId, accountName, currencyId, paymentKind, paymentId,
  paymentDate ("Y-m-d"), name, amount, needed}`; `amount` and `needed` are
  decimal strings in the WARNED ACCOUNT's currency (`currencyId`), `name` is
  resolved through the caller's authorized view (hidden recipient ->
  `null`, the SPA shows "Transfer"). The read re-validates each row: from one
  read snapshot it re-projects each watched account that has active rows
  (once per account), and an item is listed only while its identity is still
  uncovered there, with the fresh date, amount and needed amount; a top-up, a
  redate out of the window, a deleted or skipped payment, a transfer template
  whose recipient was deleted, or an account the caller can no longer write
  to omits the whole item at once (the next reconciliation resolves the row;
  the list writes nothing). The Inbox Retry action refetches this
  query too.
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
  (`appNotificationSettingsUpdated`, `appNotificationChannelConnected` and
  `appNotificationChannelDisconnected` with a `provider` property,
  `appNotificationDismissed`); offline coverage;
  i18n keys in all 11 catalogues (bot replies and messages included);
  `ECONUMO_NOTIFY_URL` in `docs/full.env.example`; a user doc on
  creating the bot with BotFather.
- Logging: user/notification/account ids and `err_type` only; never chat ids,
  display names, tokens, codes, deep links, amounts or account names.
- Config: the existing `ECONUMO_URL` validation error quotes the raw value
  (`internal/config/config.go`); change it to a value-free message, and make the
  new token validation value-free too. The sentinel-secret test covers a
  malformed credential-bearing `ECONUMO_URL`. The `.env` loader's parse
  warning (`cmd/econumo/main.go`, `loadDotEnv`) logs the parser error, which
  can quote a value (an unterminated quote on the token line); make it
  value-free and cover it in the same test.

## Left to the builder

- Exact message wording per language; Inbox row layout within the existing
  Inbox style.
- How the unique key handles the NULL `due_at`.

# Notifications

Low balance warnings, the daily reminder and the external channels (Inbox, Telegram, web push):
`internal/notification`, `internal/infra/telegram`. Fuller sources: the specs named below; guides
`docs/telegram-setup.md` and `docs/webpush-setup.md`. App notifications share the table and are in
`embedded-apps.md`.

## Low balance notifications

Spec `2026-12-04-low-balance-notifications-design.md`. Warns every user with WRITE access (the
owner, or an accepted admin/user share: the transactions' write rule; read-only members are
never told) when an account (not deleted, not in THAT user's hidden folders) cannot cover an
upcoming payment (unposted recurring payments and transactions entered in advance). Each
recipient has their own row, rule, range of hours (`notify_from`/`notify_to`, default 9-22),
Inbox switch (`notify_inbox`: off hides the list only), timezone, dismissal and message; the
look-ahead is fixed at 3 days; a share revoked or made read-only resolves that member's rows. A
warning needs two checks at least 4 minutes apart; it lands in the Inbox "Low balance" section
and goes to the user's external channels: several per installation, chosen independently per
user (Inbox, Telegram, web push); every connected destination (the Telegram chat, each push
device) gets at most one copy per warning (an ambiguous send is never retried). Web push is per
device, offered once per browser profile on the cloud (spec
`2026-12-06-web-push-notifications-design.md`, guide `docs/webpush-setup.md`); the push carries
the full warning whatever the App lock (owner decision: "Always show a full message, accept the
risk"); explicit sign-out removes this device's push, a revoked session reads "Signed out", and
devices inactive for 90 days are deleted. Operators choose the channels
(`ECONUMO_NOTIFY_TELEGRAM_TOKEN`, `ECONUMO_NOTIFY_WEBPUSH_KEY`). Notification copy is
channel-neutral: a channel is named only in its own row and messages (the Telegram message links
the Inbox only while that user's Inbox switch is on). Telegram linking is a 6-digit code and
needs a session, not a PAT; credential reclaim and `user:deactivate` unlink it and delete push
devices. Readonly users keep these settings and warnings.
`notifications` is shared by kinds (migrations `20261215000000` and `20261218000000`):
`low_balance`, `daily_reminder` and `app` (see `embedded-apps.md`, App notifications) have handlers
(`internal/notification/kind*.go`, `Service.kinds`); every low-balance statement carries
`kind = 'low_balance'` except the shared insert and update, which the repository refuses for an
app row (`get-notification-list` returns low-balance rows and today's reminder only), a row of an
unknown kind hydrates with its common fields only, and
a delivery of an unhandled kind is never rendered as a payment: it stays pending, rescheduled
every 15 minutes with a rate-limited WARN, and is skipped (`error_kind` `kind`) 24 hours after
its activation.

## Account kinds and the floor

The floor is per account kind (`model.AccountKinds()`, spec `2026-12-07-account-kinds-design.md`):
`none`/`checking` at minus the limit (0 unset), `credit_card` likewise but never warns without
one, `savings` at 0; the account `type` field is retired (always 0).

## Daily reminder

**Daily reminder** (`kind` `daily_reminder`, spec `2026-12-09-onboarding-notifications-design.md`):
opt-in, per user, one row per user-local day (`due_at_key` = the date, unique per user) on the same
`notifications` table and channels; about no account or payment. Options `notify_reminder`
(absent = off) and `notify_reminder_hour` (default 20, clamped on every read into
`[notify_from, notify_to-1]`); the hour gates only CREATION, so moving it later never takes back a
shown reminder. `RemindPass` runs every 5 minutes: it creates today's row (under the user row
lock, re-judged) for an opted-in, active, unmarked user with full access, a writable account and
no transaction created today (`created_at`, by the user or on an account they own: Wallet taps
count), and `expires_at` is the day's `notify_to` close or the local midnight. Lifecycle, one
rule: only the pass and `update-reminder` resolve rows; dispatch and the list only JUDGE
(`openReminderVerdict`) and never write, and the dispatcher re-reads the row and settings right
before the provider call (`sendable`). Settings go through their own route `update-reminder`
(also open to readonly users, who are shown the reminder as paused and never get one); the full
settings save keeps the reminder fields. The daily purge deletes reminder rows (and their
deliveries) 7 days after `first_seen_at`. A per-kind `CHECK` (`notifications_kind_shape_check`)
pins each kind's columns: a reminder has no account, payment or amounts, and is born `active` with
`activated_at` and `expires_at`. Reminder links are `<ECONUMO_URL>/?add=transaction&src=…`
(`useAddTransactionLink` opens the form after sign-in and unlock).

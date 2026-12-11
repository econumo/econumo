# Onboarding: install the app, turn on notifications, and an evening reminder

Status: design, 2026-12-09. Owner decisions are marked **(Dmitry)**; calls made while writing are
marked **(call)** and may be overruled.

## Why

Analytics (Twillingate project 9, new users first seen 2026-09-20..11-30, analytics opt-outs and
dev/test/beta builds left out, N=212; "stayed" = active 7+ days after the first day):

- Entering transactions on **2+ different days in week 1**: 82% stayed, against 17% for one day
  and 10% for none. 5+ transactions in the first 3 days: 71% against 12% with none.
- A transaction entered **on a phone** in week 1: 63% stayed; desktop only: 16%.
- Importing a file: 22% stayed, the same as not importing.
- The onboarding Import step (since 2026-11-10): cloud 19 reached it, 0 imported; self-hosted
  72 reached it, 12 imported. The median time before skipping it was about 10 seconds. Several
  users who skipped it imported from Settings → Data a few hours later.

So onboarding should get people onto their phone and back the next day, not ask for a file
first. The evening reminder is the "come back and log" nudge, and it gives a concrete reason to
install the app and allow notifications.

## Goals

1. An **evening reminder** notification: "you haven't logged anything today", sent through every
   channel the user has connected, only on days with nothing logged.
2. Onboarding drops the **Import** and **Add to home screen** steps; a small "Import a file" link
   sits on the Categories and Accounts steps.
3. A phone-only onboarding step, **Install the app**, then **Turn on notifications** inside the
   installed app, which also switches the evening reminder on.

## Non-goals

- Telegram or any other channel in onboarding **(Dmitry)**. Self-hosters set Telegram up
  themselves and switch the reminder on in Settings.
- Desktop installs **(Dmitry)**: desktop never sees the new step.
- Changing Plan or Connect **(Dmitry)**.
- Other notification kinds (payment due, weekly summary). The step copy may say "and more later"
  only in general terms.
- Analytics of installed-app usage (an "opened as installed app" tag): offered, not decided;
  out of this design unless Dmitry asks.

## Anti-goals

- Nobody gets the reminder without asking for it **(Dmitry: the most deliberate option)**.
- No reminder on a day the user already logged something, and none outside their notification
  hours.
- Onboarding must not promise notifications the installation cannot send.

## Approaches

**Reminder.**
1. *A second notification kind in the existing notification system* (chosen, **Dmitry**). It
   reuses the per-user timezone and hours, the reconcile loop, deliveries to every connected
   destination with retries and at-most-once per destination, the Inbox list and the lease that
   keeps one worker per database. Costs a schema change because today's `notifications` rows are
   shaped around an account and a payment.
2. *A separate small timer that sends straight to the senders.* Less code, but it re-implements
   delivery and its guarantees, has no Inbox entry and no record of what was sent, so a restart
   near the reminder hour can double-send or skip. Rejected.
3. *A reminder scheduled on the device.* Web apps cannot schedule local notifications. Dropped.

**Onboarding step.** One sensible way: replace the `home_screen` step with a `notifications`
step holding two screens (install, then notifications), so progress, skip and done work as
for every other step.

## Part 1: the evening reminder (first PR)

### Behaviour

- New notification kind `daily_reminder` next to `low_balance`.
- New user options:
  - `notify_reminder`: on/off. Absent = **off** for every user, existing and new **(Dmitry)**.
    Switched on by the onboarding notifications step (Part 2) or by the new switch in Settings.
  - `notify_reminder_hour`: whole hour in the user's timezone, default **20** **(call)**.
- When the reconcile pass sees, for a user with the reminder on, that the user-local time is at
  or after the reminder hour, inside the user's notification hours (`notify_from`/`notify_to`),
  and **nothing was logged today**, it creates at most **one** reminder for that user-local date.
  It goes active at once (no 4-minute candidate wait: nothing is half-entered here) **(call)**.
- "Nothing logged today" **(call)**: no transaction row created during the user's local today
  (by `created_at`, read in the user's timezone) that the user authored, or that landed on an
  account the user owns (so an Apple Wallet tap or bridge import counts as logged). The builder
  picks the cheapest correct query; a recurring post by the user counts too.
- The reminder **resolves** when something is logged later that day (next reconcile pass, or
  sooner if the transaction write path can poke it cheaply; not required), and at the end of the
  user-local day. Pending deliveries of a resolved reminder are not sent, as for low balance.
- The hour picker in Settings offers only hours inside the user's notification hours **(call)**;
  if the user later narrows the hours so the reminder hour falls outside, no reminder is sent and
  Settings shows the reminder hour as clamped to the nearest allowed hour on the next save.
- Who gets it **(call)**: active users with the reminder on and **full or trial access**. A
  `readonly` user (expired trial, writes refused) gets no reminder, since they cannot log; their
  switch stays visible but the reminder is not created.
- Timing **(call)**: the reminder rides the existing reconcile pass (`ECONUMO_NOTIFY_CHECK_INTERVAL`,
  default 1 h), so "20:00" arrives between 20:00 and the next pass. Acceptable; the cloud can lower
  the interval.
- Channels: every destination the user has connected (web push devices, Telegram), plus the
  Inbox when the user's Inbox switch is on **(Dmitry: all channels; user picks which to connect)**.
- Inbox: a "Today" item, "You haven't logged anything today", with an **Add transaction**
  action; it disappears when resolved and can be dismissed for the day.
- Lifetime **(call)**: a reminder's deliveries expire at the user's local midnight on **every**
  channel (push TTL, and Telegram/any held delivery is skipped after it), never sent the next day.
  The existing push cut at the `notify_to` hour also applies.
- Copy is channel-neutral outside each channel's own message (see the notification copy rule):
  title "Anything to log today?", body "You haven't added any spending today. It takes a
  minute." **(call, wording open to Dmitry)**. All 11 catalogues get the keys.
- A push or Telegram tap opens the app on the transaction form (or the home page with the form
  open) **(call)**.

### Data and code paths

Today a `notifications` row carries `account_id`, `payment_kind`, `payment_id`, `due_at_key`,
and its unique index `notifications_identity_uniq` is `(user_id, payment_kind, payment_id,
due_at_key)` without `kind`. **(call)** Keep one table: the reminder's identity is
`(user_id, kind = daily_reminder, local_date)`, guaranteed unique by the index (add `kind` to it,
or a partial unique index for reminders; the builder picks, both engines identical). The
payment-shaped columns become nullable for reminders, or hold non-NULL placeholders; the builder
picks whichever keeps the existing low-balance code simplest. Check the user-wipe and
revisionguard tests.

This is more than a schema change: the dispatch path is account-shaped today
(`readDispatchSnapshot` re-projects the account, `prepare` calls `eligibleAccount` which needs
low balance on and treats a missing account as covered, `prepare` skips a nil `PaymentDate` as
past, `messageFacts` dereferences `Amount`/`Needed`, `RenderPush` links `/account/<id>`), and
`readInputs` returns nothing when low balance is off. Reconcile, dispatch, rendering and the
`get-notification-list` rows each need a per-kind branch. Keep low-balance behaviour
byte-identical (goldens must not change for it).

`UsersToReconcile` today lists users who can write to a live account and keep warnings on; it
must also list users with the reminder on.

### Settings → Notifications

Routes are `GET /api/v1/notification/get-settings` and `POST /api/v1/notification/update-settings`
(a full replace of `from`, `to`, `lowBalance`, `inbox`); they gain `reminder` and `reminderHour`
(additive). The onboarding Turn on writes through the same route with the full object
**(call)**, or the builder may add a narrow route if that is cleaner.

Under the existing "Low balance" toggle, a **Daily reminder** toggle and, while on, an hour
picker ("Remind me at 20:00"). The send-test buttons stay as they are.

### Analytics

New `METRICS` keys (names the builder's): reminder switched on/off (with `source`:
`settings` | `onboarding`), reminder hour changed, and a reminder opened from a push or Telegram
tap if the landing URL can carry a marker. Server-side sends are not analytics events.

## Part 2: onboarding (second PR, stacked on PR 1, merges after it)

### Step list

`categories`, `accounts`, `plan`, `notifications` (new, conditional), `connect`.

- `import` leaves the list. The server keeps accepting `import` and `!import` answers so saved
  progress and `finish-import` keep working; the client no longer offers the step.
- `home_screen` (a per-device, client-only step) is removed, on every server. Servers without push
  get no install step in onboarding; the install banner and the after-onboarding popup still
  nudge phones **(Dmitry: "Add to home screen … we can leave outside"; the new step only where
  push works)**.
- **Import a file** link: a small text button in a corner of the Categories and Accounts steps
  (top right on desktop, under the heading on phones **(call)**). It opens the same import wizard
  the Import step used. After a successful import the flow behaves as the Import step does today
  (budget, review of the imported categories and accounts, AI icons/savings), so the step the
  user is on shows the imported rows. The builder decides how `finish-import` is reached from
  there; nothing about the import wizard itself changes.

### The `notifications` step

Shown only when **all** hold:
- the server offers web push (the push channel is available with a public key; today only the
  cloud configures it **(Dmitry)**);
- the device is a phone (iPhone or Android; not iPad **(call)**, not desktop, not the desktop app);
- the user's reminder is off (if push is already on for this device but the reminder is off,
  screen 2 becomes a one-tap "Turn on the evening reminder") **(call)**.

Screens:

| Where the user is | Screen |
|---|---|
| Phone browser, app not installed | **Install the app**: on Android the browser's install dialog; on iPhone the existing install instructions. One line on why: an evening reminder to log the day and warnings before a payment can't go through. After installing: "Open Econumo from your home screen to continue." |
| Installed app (standalone) | **Turn on notifications**: "Turn on" asks the browser's permission, enrols this device as a push destination and switches `notify_reminder` on. Then the step is done. |

- Notifications are turned on only in the installed app **(Dmitry)**. On iPhone that is a platform
  limit; on Android a browser tab could enrol, so the step enforces it as a product rule: screen 2
  never appears in a browser tab. (The existing Settings push row and home-page push card keep
  their current behaviour.)
- Progress is on the server, so opening the installed app resumes at screen 2. On iPhone the
  installed app may need a fresh sign-in; this is checked on a real device during the build
  and, if so, the screen 1 text says so.
- Skip works as on any other step and leaves the reminder off. Permission denied = the step stays
  open with a short explanation and Skip **(call)**.
- Step state is stored like the others (`notifications` / `!notifications` in the onboarding
  option). The server's list of valid step keys gains `notifications`.

### Analytics

Reuse `onboarding_step_done` / `onboarding_step_skip` with `step: notifications`; add events for
screen 1 shown, install accepted (existing `install_app_open`/`install_app_accept` with
`source: onboarding`), screen 2 shown, permission granted/denied.

## Shared rules this touches

- `docs/regression-test-plan.md`: new items for the reminder (Settings, Inbox, push, Telegram,
  nothing-logged rule, hours) and the new step list; remove the Import and home screen step items.
- i18n: every catalogue gets every new key; plurals none.
- Offline: the Settings switch and hour picker read `useOnline`; the onboarding Turn on button
  too.
- Env vars: none new.
- Goldens: `notification/get-settings`, `notification/update-settings` and `get-notification-list` gain fields; regenerate
  with `UPDATE_GOLDEN=1`.

## Left to the builder

Query shapes, the migration details, where exactly the reminder check sits in reconcile, the
Inbox component, push payload fields, the exact METRICS names, and test layout.

## UX review (Codex, 2026-12-09) — folded in, these override anything above

**Install hand-off (screen 1).**
- One stepper segment for both screens. Heading "Install Econumo", one line giving the reason:
  "Install the app so Econumo can remind you in the evening to record the day's spending. You'll
  choose whether to turn the reminder on next." (changed 2026-12-10 at the owner's request: the
  screen says why the app is worth installing)
- iPhone: the Share → Add to Home Screen steps inline (including "Open as Web App" where iOS
  shows it), then "Open the Econumo icon on your Home Screen to continue. If asked, sign in with
  the same account." (The installed app does not share Safari's localStorage token, so a sign-in
  is expected; confirm on a real iPhone.)
- Android: primary "Install app" only while the browser's native prompt is available; otherwise
  (Firefox, or a dismissed one-shot Chromium prompt) the menu instructions. Ghost "Skip" left in
  `StepFooter`.
- Accepting the install (Android) or tapping "Done" (iPhone) does NOT mark the step done: the
  step stays open so the installed app resumes on it, including when the user jumped to another
  step meanwhile. Onboarding must not auto-complete before push settings have loaded.
- A phone that skipped this step does not get the post-onboarding install popup.

**Notifications (screen 2, installed app only).**
- Heading "Get a daily reminder"; text "On days with no new transactions, we'll remind you after
  {time} here and anywhere else you get Econumo notifications." ({time} = the configured hour,
  localized.) No promise about failing payments.
- Primary "Turn on daily reminder", ghost "Skip".
- Permission is requested directly on the tap. Only after this device's enrolment is confirmed
  (the existing `turnOn` resolves before enrolment finishes, so wait for it) is the reminder
  switched on and the step answered, with one narrow, retryable write (a dedicated route is
  fine). If that save fails, retry only the save.
- Push already on for this device, reminder off: the same screen, one tap saves the reminder.
- Reminder already on (set elsewhere) but this phone has no push: "Notify this phone" instead.
- Permission denied: "Notifications are blocked on this phone", primary "Continue", secondary
  "How to allow notifications". A dismissed (not denied) prompt offers "Try again".

**Reminder correctness.**
- "Today" = `created_at` between the two local midnights in the user's timezone (real instants,
  not the UTC-typed labels `localDay` returns for projections).
- Re-check "nothing logged today" right before each delivery and when the Inbox list is read; a
  reminder whose day got a transaction resolves and is not sent.
- Deliveries expire at the earlier of the notification-hours close and local midnight, on every
  channel; the service worker must drop an expired reminder push instead of showing its generic
  fallback alert.
- Uniqueness: a partial unique index on `(user_id, due_at_key)` (the local date) restricted to
  `kind = 'daily_reminder'`, identical on both engines. (Adding `kind` to the existing index does
  not help while payment ids are NULL.)
- Paused while the user has no writable live account (as well as when readonly).

**Inbox.** Under "Today", a plain card "Anything to log today?" with a visible primary "Add
transaction" and a trailing ghost "Dismiss for today". Saving a transaction or dismissing clears
the item and badge; cancelling the form keeps it. Inbox, push and Telegram all use one link that
opens the transaction form once, surviving sign-in and app lock (today the form has no route and
login only preserves OAuth consent, so a deep link such as `/?add=transaction` plus a
post-login return is part of the work).

**Settings.** Below Low balance, the existing labelled `Switch` row "Daily reminder" with
"Only on days with no new transactions". While on, an `OptionSelect` "Remind me after" with a
localized hour. Narrowing the notification hours moves the reminder hour into range in the same
save and shows it. If every delivery method is off: "Choose where to receive reminders below."

**Import a file link.** Under the intro text on phones, beside the heading on desktop, 44 px tap
target, "Save and continue" stays primary. The wizard opens over the step and returns to the same
edits and scroll position with the imported rows visible. The wizard already calls
`finish-import`; keep its partial-result dialog and offer "Retry setup" when finalisation fails
so successful rows are never uploaded twice. Categories already completed before an import from
Accounts stay locked; the AI savings review runs only when finalisation creates the budget.

## UX review round 2 (Codex) — also folded in, overriding the above

- **Push expiry**: iOS requires a visible notification for every push received, so the service
  worker does NOT drop expired reminders. Expiry is enforced before dispatch and through the push
  TTL only; the spec promises a send cutoff, not a display cutoff.
- **Capability**: the step shows screen 2 only when this browser's push support check (the
  existing device checks: push APIs, service worker) passes, not merely when the server has a
  key. Capability lookup or enrolment failure shows "Try again" and "Continue"; onboarding never
  waits indefinitely (a bounded wait, then the step behaves as unavailable).
- **Import from Accounts**: visible accounts created by an import started on the Accounts step
  join the onboarding budget even when Categories already created it (`FinishImport` /
  `SaveAccounts` must add them).
- **Hour clamping**: the reminder hour is clamped into the notification hours on first enable as
  well as on later range edits, so the offered "{time}" is always one that can fire. The new
  settings fields are optional on `update-settings`: a client that omits them keeps the saved
  reminder choice and hour.
- **Durable resume**: starting the install hand-off is recorded on the server for the user (the
  builder picks how, e.g. a marker in the onboarding option that is not a done/skip answer), and
  the installed app resumes on the notifications step even if earlier steps are unanswered.
- **Offline boundary**: eligibility counts transactions the server has received by dispatch time.
  The client hides the Inbox reminder while a transaction add is waiting to be sent, and a cached
  reminder card or badge from an earlier local day is hidden.
- **Consent copy**: screen 2 also says "This phone will get your other Econumo notifications too,
  such as low-balance warnings." before the permission prompt.

## UX review round 3 (Codex) — folded in

- **Older clients**: reminders are NOT added to `get-notification-list.items` (old clients render
  every item as a low-balance warning). They come in a separate additive field (e.g.
  `reminder`, at most one: today's open one), so an already-open older tab keeps working.
- **Re-check everything before each send**: opt-in still on, writable access, the current
  reminder hour already reached, inside the hours, nothing logged today. Any failing check
  resolves the reminder and skips its pending deliveries (switching it off cancels queued
  Telegram retries).
- **Cross-device hand-off**: while the install hand-off marker is set and the notifications step
  is unanswered, no device auto-completes onboarding; desktop shows the step as "Waiting for your
  phone" with Skip, so it can still be finished from there.
- **Budget membership per import**: every successful onboarding import (from Categories or
  Accounts, first or later) adds its visible new accounts to the onboarding budget; creating the
  budget and the AI review stay one-time.
- **On-time firing**: the worker runs a reminder-only pass at the start of every hour (a minute
  after the boundary) in addition to the regular reconcile interval, so a reminder at hour H is
  sent near H:01 and always has push TTL left inside the hours. The hour picker offers only hours
  up to one before `notify_to`.
- **Retention**: reminder rows and their deliveries are purged a few days after their local date
  (builder picks, e.g. 7 days); no long history of no-entry days is kept.
- **Telegram without ECONUMO_URL**: the reminder is sent as plain text; the "Add transaction"
  link is included only when a public URL is configured.

## UX review round 4 (Codex) — folded in, replacing the conflicting round-3 points

- **Desktop never shows the step** (Dmitry's phone-only decision; replaces "Waiting for your
  phone"). The hand-off stays pending on the server and blocks only *automatic* completion; the
  desktop's existing **Complete setup** action ends it explicitly (answering the step as skipped).
- **Timing**: a reminder-only pass runs every 5 minutes (cheap: only users with the reminder on
  whose local hour has just been reached and who have no reminder for today), so a reminder at
  H fires by about H:05 in any timezone, including half-hour offsets.
- **Typed account vs imported account** (round 5): when an import started from Accounts creates
  an account whose name matches an unsaved typed row (case-insensitive), the two become ONE row:
  the imported account's review row, carrying the user's typed currency and balance as edits
  (the existing review row already edits currency and balance through a correction). If the
  typed balance differs from the imported one, the row shows both before saving and the typed one
  wins unless changed. Never a duplicate account, never a lost edit **(call)**.
- **No writable account**: if the user has no account they can log to, screen 2 says reminders
  start once they add one, and Settings shows the reminder as paused with that reason.

## Round 5 (Codex) — folded in

- Typed vs imported account: see the round-4 bullet, rewritten.
- Screen 1 always shows "Already installed? Open Econumo from your home screen to continue." so
  people the browser cannot detect as having installed are not stuck.

## Round 6 (Codex) — folded in

- Merge carries only the typed fields the user actually changed. An untouched default currency or
  empty balance never overrides the imported account's. If the user explicitly chose a different
  currency than the import's, the row shows both and asks which is right; currency changes never
  convert amounts.
- Budget membership per import applies only to a budget the user can write; with a read-only
  shared budget the import still finishes and its accounts stay outside it (as the Accounts step
  already does), never a stuck "Retry setup".

## Round 7 (Codex) — folded in; design settled

- Inbox reads apply the same full re-check as a send (switch, current hour, writable access,
  nothing logged), so a reminder moved later or switched off disappears from the Inbox at once.
- Opening Connect's setup links (Apple Wallet, SimpleFIN) does not end a pending install
  hand-off; only "Complete setup" (or answering the notifications step) does.

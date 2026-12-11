# Onboarding notifications and the daily reminder: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An opt-in daily reminder ("Anything to log today?") sent through the Inbox, web push and Telegram on days with nothing logged, and an onboarding without the Import and Add to home screen steps that gets phone users into the installed app with notifications on.

**Architecture:** The reminder is a second kind (`daily_reminder`) in the `notifications` table and worker. A self-contained migration makes the payment-shaped columns nullable, adds `expires_at` and a per-kind shape CHECK. A kind-handler seam (named like PR #580's) splits dispatch per kind so low balance stays byte-identical. A 5-minute reminder pass creates and resolves rows, and the Inbox gets an additive `reminder` field. Onboarding drops two client steps and adds a phone-only `notifications` step whose entry only its own endpoints write; `complete-onboarding` enforces the install hand-off.

**Tech Stack:** Go (net/http, sqlc on SQLite + PostgreSQL), React 19 + TanStack Query + Zustand, vitest.

**Spec:** `docs/superpowers/specs/2026-12-09-onboarding-notifications-design.md` (the "UX review round N" sections override earlier text).

## Global Constraints

- **Two stacked PRs.** Part 1 (Tasks 0-11) is PR 1 on `feature/daily-reminder`, cut at Task 11's commit and green on its own. Part 2 (Tasks 12-18) is PR 2, based on `feature/daily-reminder`; it merges only after PR 1 has merged.
- **No dependency on PR #580.** This work merges first; the migration is correct on fresh installs and upgrades on both engines.
- `notify_reminder` absent = **off** (Dmitry). `notify_reminder_hour` defaults to **20**; valid hours are `[notify_from, notify_to - 1]`, and every settings write clamps the stored hour under the user row lock.
- Copy (en): title "Anything to log today?", body "You haven't added any spending today. It takes a minute."; Inbox "Add transaction", "Dismiss for today". Copy names no channel outside each channel's own row.
- Reminders never appear in `get-notification-list.items`: a separate `reminder` field, `{id, date, expiresAt}` or `null`.
- Low-balance behaviour, texts and goldens stay byte-identical.
- Onboarding steps: `categories`, `accounts`, `plan`, `notifications` (phone only), `connect`. The server keeps accepting `import`, `!import` and `finish-import`.
- Migration version **20261215000000** on both engines (main is at `20261214000000`).
- **CLAUDE.md rules:** every key in all 11 catalogues; every new action fires a `METRICS` key (added in the task with its first caller); every write control reads `useOnline`; regression plan updated; goldens via `UPDATE_GOLDEN=1`; `.sql` ASCII-only; comments explain why only.
- **Local runs only:** package-level `go test`, single vitest files, `pnpm exec tsc -b`. Full suites run in CI.

Shell setup for every Go command below:
```bash
export GOTOOLCHAIN=go1.27.1; GO=/usr/local/go/bin/go; SQLC=~/go/bin/sqlc
# PostgreSQL-tagged tests: export DATABASE_TEST_PGSQL_URL=postgres://… (make test provisions one)
```
Web commands run in `web/`.

## Invariants

Tasks cite these by letter; a task that seems to need an exception is wrong, not the invariant.

**A. Reminder lifecycle.**
- **Judging.** `judgeReminder(user, now)` answers "is today's reminder still due for this user now?"; it is the only judge. The only expiry is `effectiveExpiry(n, settings, now) = min(stored expires_at, today's current notify_to close, next local midnight)`. The pass, dispatch, the list read, push TTL and the Telegram send all use these two.
- **Pre-send re-read.** Right before the provider call, dispatch re-reads the reminder row's status and the user's reminder settings (a plain read, with no cross-instance lock) and recomputes `effectiveExpiry`. It abandons the send (marks the delivery skipped) when the row is resolved, the user opted out, or the expiry has passed. The remaining millisecond window between that read and the send is accepted; low balance has the same shape.
- **Who resolves.** Only the reminder pass and the reminder settings write (`update-reminder`) resolve rows. Each does it in its own transaction: user row lock first, then the row's pending deliveries skipped, then the notification resolved (the order in `repo/lockorder_pgsql_test.go`). `update-reminder` resolves in the same transaction as the settings change.
- **Who only judges.** Dispatch skips its own claimed delivery when the reminder is not due or `now >= effectiveExpiry`. The list read hides the card and returns `effectiveExpiry` as `expiresAt`. Neither touches sibling deliveries or the row.
- **Telegram.** The Telegram send context's deadline is bounded by the expiry, which is checked again right before the provider call.
- **The pass, open rows.** Every open reminder row is re-judged and resolved when no longer due.
- **The pass, new candidates.** They come from one batched read of opted-in users with their settings, timezone and latest reminder date. Hour and date are filtered in Go. Inside the fenced write, under the user row lock, eligibility is re-checked before the insert, and `createDeliveries` gets the inserted notification id and the user id.

**B. Onboarding progress.**
- **Who writes the entry.** The stored `notifications` entry (`notifications`, `!notifications`, `~notifications`) changes only through its own endpoints:
  - `set-notifications-step` `{handoff | skipped | done}`, where `done` completes the step without touching the reminder setting (device-only enrolment);
  - `turn-on-reminder`, used only by the explicit "Turn on daily reminder" tap;
  - `complete-onboarding` with `skipHandoff`.

  These write through a direct model method (`SetNotificationsStep`) that bypasses the progress merger. `keepServerSteps` keeps the stored entry in all three forms whatever `update-onboarding` sends.
- **Terminal states.** Under the user lock, when onboarding is completed or the option is absent, `set-notifications-step`, the step part of `turn-on-reminder` and `finish-import` return the current state and write nothing.
- **Replays.** Hand-off, skip, done and turn-on each use their own Idempotency-Key. On a 409 replay the client fetches the user and settles against that operation's postcondition (`~`, `!` or done).
- **What the client trusts.** The client adopts the progress every response returns. On any refusal of `complete-onboarding` it refetches the user. It never branches on an error code, because the envelope carries only an int code and a localized message.
- **Reachability.** The phone check comes first: the step is never listed on desktop, even with a pending marker. On a phone, a pending hand-off stays listed and reachable until a confirmed write, whatever the capability does. On any device the marker only blocks auto-completion; desktop Complete setup (`skipHandoff`) clears it.
- **Permission request.** `useThisDevice.turnOn` is the only code that requests push permission, and it does so inside the tap.
- **Connect links.** `coreStepsDone` stays the independent guard for finishing from the Connect links: the Apple Wallet and SimpleFIN links never complete onboarding while a core step is open.
- **Install hand-off.** Install instructions and actions appear only after the marker write succeeds; on failure the step offers Retry and Skip. Android after `appinstalled` (`installMode()` is null) gets its own "Installed. Open Econumo from your home screen" state.

**C. Import finalisation.**
- **Keyed by upload.** Finalisation is keyed by user + upload id, not by the `import` step.
  - Each upload record (`{uploadId, accountIds, key, state}`) is persisted in localStorage per user.
  - Pending and failed records are restored after a reload, and only `finish-import` is retried; a new upload stays blocked while one has failed.
  - Only retries of the same upload coalesce.
  - The wizard calls this shared finaliser for either entry point (onboarding link or Settings → Data) whenever the importing user's onboarding is active (regression item at `docs/regression-test-plan.md:468`).
- **Which ids count.** `createdAccountIds` comes from the upload's own account-create attempts. Outstanding attempts are recovered (replayed under their retained keys) before existing names are filtered out, so a lost create response still counts.
- **Server side.** `finish-import` writes nothing once onboarding is completed (Invariant B). It ignores ids that no longer qualify (deleted, hidden, not the caller's) and adds the rest. There is no id cap of its own beyond the request body limit.

## Review Focus

1. **A stale desktop tab completes onboarding over a pending phone hand-off.** The server refuses, and the client refetches (Task 12, Task 15).
2. **A transaction saved, or the reminder switched off, between the dispatch snapshot and the claim, or the clock passing the close after the claim.** There is no send on any channel (Task 6).
3. **Disqualifying settings changes.** A user at UTC+5:30 or UTC-10 near midnight, or a user shortening `notify_to`, sees the card and push end at the same instant everywhere (Tasks 5-7, 9).
4. **A skip followed by a stale Categories save and a delayed turn-on.** The skip stands and the reminder stays off (Task 12).
5. **Two imports in one onboarding, with a lost account-create response.** Each import's own accounts join the budget, and only those (Task 16).

---

## Part 1: the daily reminder (PR 1)

### Task 0: Rebase onto main

- [ ] **Step 1:** `git fetch origin && git rebase origin/main`.
- [ ] **Step 2:** `ls internal/infra/storage/migrations/sqlite | tail -1` prints `20261214000000.sql`. If a newer migration exists, use the next free version instead of `20261215000000` everywhere.

### Task 1: Migration, queries, repository and every caller

**Files:**
- Create:
  - `internal/infra/storage/migrations/{sqlite,pgsql}/20261215000000.sql`
  - `internal/infra/storage/migrations/migration_20261215_test.go`
  - `migration_20261215_pgsql_test.go` (`//go:build enginecompare`)
- Modify:
  - `internal/test/dbtest/{db.go,pgsql.go}`: add `NewSQLiteAt(t, version)` and `NewPostgresAt(t, version)`, which apply migrations up to and including `version` through the production openers, and `(*DB).MigrateAll(t)`
  - `internal/infra/storage/sqlc/query/{sqlite,pgsql}/notifications.sql` and the gen
  - `internal/infra/storage/sqlc/notifications_smoke_test.go`
  - `internal/notification/repo/{repo.go,sqlite.go,pgsql.go}`
  - `internal/notification/{repository.go,reconcile.go,list.go,fakes_test.go}`
  - `internal/server/glue_notification_facts_test.go` and any other server/wipe test that calls a renamed method
  - `internal/model/notification.go`, `internal/test/fixture/entities.go`
- Test: the two migration tests, `internal/notification/repo/repo_integration_test.go`, `internal/notification/reconcile_test.go`

**Interfaces:**
- **Model:**
  - `NotificationKindDailyReminder = "daily_reminder"` and `Notification.ExpiresAt *time.Time`.
  - A NULL `account_id` / `payment_id` hydrates as a zero `vo.Id`, a NULL `payment_kind` as `""`; zero values write NULL.
- **Repository:** low-balance reads filter `kind = 'low_balance'`.
  - Renames: `ListLowBalance` (was `ListForUser`), `UsersWithOpenLowBalance` (was `UsersWithOpenRows`).
  - New:
    - `Dismiss(ctx, id, now)`: state only, any kind.
    - `InsertReminder(ctx, n) (inserted bool, err error)`.
    - `HasReminder(ctx, userID, date)`.
    - `OpenReminders(ctx, userID)`.
    - `UsersWithOpenReminders(ctx)`.
    - `ResolveReminderTx(ctx, id, now) (bool, error)`: skips the row's pending deliveries, then resolves the row while it is `active`. It runs inside the caller's transaction, after the caller has taken the user row lock (Invariant A).
  - `Purge` also deletes reminder deliveries, then reminder rows, older than 7 days by `first_seen_at`.
- **SQLite migration:**
  - Rebuild the table per `20261031000012.sql`, with `PRAGMA foreign_keys = OFF` around the swap.
  - The new table has the 20261207 columns, with `account_id`, `payment_kind` and `payment_id` nullable, plus `expires_at DATETIME DEFAULT NULL` and:
```sql
CONSTRAINT notifications_kind_shape_check CHECK (
  (kind = 'low_balance' AND account_id IS NOT NULL AND payment_kind IS NOT NULL AND payment_id IS NOT NULL AND expires_at IS NULL)
  OR (kind = 'daily_reminder' AND account_id IS NULL AND payment_kind IS NULL AND payment_id IS NULL
      AND payment_date IS NULL AND amount IS NULL AND needed IS NULL AND due_at_key <> ''
      AND activated_at IS NOT NULL AND expires_at IS NOT NULL AND state IN ('active', 'resolved', 'dismissed')))
```
  - Indexes: `notifications_identity_uniq` keeps its columns, now `WHERE kind = 'low_balance'`. Add `notifications_reminder_uniq ON (user_id, due_at_key) WHERE kind = 'daily_reminder'`. Recreate the other two indexes.
- **PostgreSQL migration:**
  - `DROP NOT NULL` on the three columns.
  - `ADD COLUMN expires_at TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL`.
  - The same CHECK.
  - Recreate the identity index as partial, and create the reminder index.

- [ ] **Step 1: Failing migration tests.** Write one shared body for both engines; SQLite opens with `dbtest.NewSQLiteAt(t, "20261214000000")` and PostgreSQL with `dbtest.NewPostgresAt`. The tests:
  - `TestMigration20261215_Upgrade` / `TestMigration20261215Pgsql_Upgrade`: seed a low-balance row plus a delivery, then call `MigrateAll`. The row and the delivery are unchanged, the foreign-key check is clean, and both unique indexes exist.
  - `…_Fresh`: a fresh install has the same index list.
  - `…_ShapeCheck`:
    - a low-balance row with NULL `payment_id` is rejected;
    - a reminder row with an `account_id` is rejected;
    - a valid reminder row is accepted;
    - a duplicate `(user_id, due_at_key)` reminder is rejected;
    - a low-balance row with the same `due_at_key` is accepted.
- [ ] **Step 2: Run** `"$GO" test ./internal/infra/storage/migrations/ -run 20261215` and `"$GO" test -tags enginecompare ./internal/infra/storage/migrations/ -run 20261215Pgsql` → FAIL.
- [ ] **Step 3: Write** both migrations and the queries:
  - `DismissNotification`
  - `InsertDailyReminder`: `ON CONFLICT … DO NOTHING`
  - `CountDailyRemindersForDate`
  - `ListOpenDailyReminders`
  - `ListUserIDsWithOpenDailyReminders`
  - `SkipPendingDeliveriesForNotification`
  - `ResolveDailyReminder`
  - the two purge deletes

  Add `expires_at` to every column list, then run `$SQLC generate -f internal/infra/storage/sqlc/sqlc.yaml`.
- [ ] **Step 4: Implement** the repository, and update every caller, fake and fixture of the renamed methods in this same task.
- [ ] **Step 5: Tests:**
  - `TestReconcile_LeavesActiveReminderAlone`
  - `TestRepo_InsertReminderOncePerDate`
  - `TestRepo_ListLowBalanceSkipsReminders`
  - `TestRepo_ResolveReminderTx`: two destinations → both skipped, the row resolved, and a second call returns false.
  - `TestRepo_PurgeDropsRemindersAfterSevenDays`
  - `TestRepo_ReminderNullsRoundTrip`
- [ ] **Step 6: Run** the Step 2 commands, plus `"$GO" test ./internal/infra/storage/sqlc/ ./internal/notification/... ./internal/server/ ./internal/test/wipetest/ ./internal/test/wipeguard/` → PASS.
- [ ] **Step 7: Commit** `feat: notifications table takes a daily reminder kind`

### Task 2: Model: settings, options, DTOs

**Files:**
- Modify: `internal/model/{notification.go,notification_dto.go,user.go}`
- Test: `internal/model/user_test.go` (`TestUser_SetNotifySettings_AppendsThenUpdates` supplies six ids; update its option count and full-struct expectations near line 564), `internal/model/notification_dto_test.go`

**Interfaces:**
- **Settings:**
  - `NotifySettings` gains `Reminder bool` and `ReminderHour int`; the defaults are off and 20.
  - `ClampReminderHour(hour, from, to int) int` returns `min(max(hour, from), to-1)`.
- **Options:**
  - Names: `notify_reminder` (only `"1"` is on) and `notify_reminder_hour`.
  - Reads clamp the hour into the returned range; `SetNotifySettings` writes both options, with the hour clamped.
- **DTOs:**
  - `NotificationReminder{Enabled, Hour, Paused}`, with `Paused` one of `""`, `"readonly"`, `"noAccount"`, carried in `NotificationSettings.Reminder`.
  - `UpdateReminderRequest{Reminder *bool; ReminderHour *int}` with `Apply(cur NotifySettings) NotifySettings`: omitted fields keep their current value, and the hour is clamped. `UpdateNotificationSettingsRequest` stays the full replace of the existing fields, carries no reminder fields, and its `Apply` keeps the stored reminder (hour re-clamped).
  - `NotificationReminderItem{Id, Date, ExpiresAt}` in `GetNotificationListResult.Reminder`.
  - `Settings()` stays until Task 3 moves its caller.
- **Validation:** `reminderHour` outside 5..22 returns `errs.CodeOutOfRange`.

- [ ] **Step 1: Failing tests:**
  - `TestNotifySettings_ReminderDefaultsOff`
  - `…ReminderHourClampedToRange`
  - `TestSetNotifySettings_ClampsHour`
  - `TestUpdateReminderRequest_ApplyKeepsOmitted`, `TestUpdateNotificationSettingsRequest_ApplyKeepsReminder`
  - `…_ValidateReminderHour`
- [ ] **Step 2: Run** `"$GO" test ./internal/model/` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `"$GO" test ./internal/model/ ./internal/notification/...` → PASS.
- [ ] **Step 5: Commit** `feat: daily reminder settings in the user options`

### Task 3: Facts from the user and transaction features

**Files:**
- Modify:
  - `internal/infra/storage/sqlc/query/{sqlite,pgsql}/{users.sql,transactions.sql}` and the gen
  - `internal/user/repo/*`, `internal/user/notify.go`
  - `internal/transaction/repo/{repo.go,adapters.go}`
  - `internal/notification/{ports.go,settings.go,fakes_test.go}`
  - `internal/notification/api/settings_test.go` (the fake's `UpdateNotifySettings` signature)
  - `internal/server/{glue_notification_user.go,glue_notification_facts.go}`
  - `internal/model/notification_dto.go` (delete `Settings()`)
- Test: `internal/user/repo/owners_test.go`, `internal/transaction/repo/repo_integration_test.go`, `internal/user/notify_test.go`, `internal/server/glue_notification_user_test.go`

**Interfaces:**
- **`notification.UserFacts`:**
  - `UpdateNotifySettings(ctx, userID, apply func(model.NotifySettings) model.NotifySettings) (before, after model.NotifySettings, err error)`: takes the user row lock and must be called inside the caller's transaction (Invariant A).
  - `WriteAccess(ctx, userID, now) (bool, error)`: the user is active and `EffectiveAccessLevel(now) == AccessLevelFull`.
  - `HasWritableAccount(ctx, userID) (bool, error)`: the user owns a live account, or holds an accepted admin or user grant on one.
  - `ReminderCandidates(ctx) ([]model.ReminderCandidate, error)`: one row per active opted-in user with `{UserID, Timezone, Settings, LatestReminderDate}`.
- **`notification.TransactionFacts`:** `LoggedBetween(ctx, userID, from, until time.Time) (bool, error)`, with UTC bounds and a half-open range. A row counts when it was authored by the user, or sits on either side of an account the user owns. Implemented by the SQL `ExistsTransactionCreatedForUser`, two `EXISTS` branches.

- [ ] **Step 1: Failing tests:**
  - `TestUserRepo_ReminderCandidates`: includes the latest reminder date; excludes users who are opted out or inactive.
  - `TestUserRepo_HasWritableAccount`: owner, user grant, read-only grant, deleted accounts.
  - `TestTransactionRepo_ExistsCreatedBetweenForUser`:
    - a row the user authored;
    - a partner's row on an owned account;
    - a transfer into an owned account;
    - a row exactly at `until`;
    - a partner's row on the partner's own account.
  - `TestNotifySettings_UpdateApplyUnderLock`
  - `TestNotificationUsers_WriteAccess`
- [ ] **Step 2: Run** `"$GO" test ./internal/user/... ./internal/transaction/repo/ ./internal/server/ -run 'Reminder|Writable|CreatedBetween|WriteAccess|ApplyUnderLock'` → FAIL.
- [ ] **Step 3: Implement**, regenerate sqlc, and wire the glue.
- [ ] **Step 4: Run** the same tests, plus `"$GO" build ./... && "$GO" test ./internal/notification/...` → PASS.
- [ ] **Step 5: Commit** `feat: reminder facts from users and transactions`

### Task 4: Kind-handler seam, low balance moved unchanged

**Files:**
- Create: `internal/notification/{kind.go,kind_low_balance.go}`
- Modify: `internal/notification/{dispatch.go,usecase.go}`
- Test: `internal/notification/dispatch_test.go`

**Interfaces** (#580's names):
- `kindHandler{lifetime(n); snapshot(ctx, n, now); prepare(ctx, preparing) (verdict, error)}`
- `verdict`, with the constructors `sendMessage`, `skipDelivery(reason)` and `waitUntil(t)`
- `Service.kinds` and `handlerOf(n)`, which returns nil for a kind with no handler
- `lifetimeOf(n)`, used by `hold`, `park` and `prepare`
- `lowBalanceKind` is today's code, moved verbatim.
- **No handler:** the delivery waits `unhandledRecheck = 15 * time.Minute` until `(ActivatedAt or FirstSeenAt) + deliveryLifetime`, then is skipped as `"kind"`.

- [ ] **Step 1: Failing test** `TestPrepare_UnhandledKindWaitsThenSkips`: a schema-valid reminder row on a `Service` whose `kinds` lacks `daily_reminder` waits 15 minutes, is skipped as `kind` after its end, and sends nothing.
- [ ] **Step 2: Run** `"$GO" test ./internal/notification/ -run UnhandledKind` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `"$GO" test ./internal/notification/...` → PASS, with no existing expectation edited.
- [ ] **Step 5: Commit** `refactor: notification dispatch per kind, low balance unchanged`

### Task 5: Judge, expiry and the 5-minute pass (Invariant A)

**Files:**
- Create: `internal/notification/{reminder.go,reminder_test.go}`
- Modify: `internal/notification/{worker.go,worker_test.go,fakes_test.go}`

**Interfaces:**
- **`reminderDay{loc, date, start, end, close}`** comes from `reminderDayOf(now, loc, to)`: `start` and `end` are the real local midnights, and `close` is today's `notify_to`.
- **`judgeReminder(ctx, userID, now) (day reminderDay, ns model.NotifySettings, due bool, err error)`** checks, in order:
  1. settings on, a location, and the local hour inside `[hour, to)`;
  2. `WriteAccess`;
  3. `HasWritableAccount`;
  4. not `LoggedBetween(day.start, day.end)`.
- **`effectiveExpiry(n, day) time.Time`** returns `min(*n.ExpiresAt, day.close, day.end)`.
- **`RemindPass(ctx, now, fence) error`:**
  - **Open rows.** For each user from `UsersWithOpenReminders`: when a row is not due, or its `DueAtKey` is not today, open a fenced transaction that locks the user row, re-judges, and calls `ResolveReminderTx`.
  - **New candidates.** From one `ReminderCandidates` read, keep users whose local time is reached and whose `LatestReminderDate` is before today. For each, open a fenced transaction: lock the user row, call `judgeReminder` again, then `InsertReminder{… ExpiresAt: day.close capped by day.end}`. If the insert happened, call `createDeliveries(n.ID, userID)`.
  - No write transaction opens when nothing changes.
- **Worker:** `reminderLoop` runs every 5 minutes inside `hold`; `ErrLeaseLost` stops it.

- [ ] **Step 1: Failing tests:**
  - `TestReminderDayOf_HalfHourZone`: Kolkata at `18:40Z` → the next date, with midnight at 18:30Z.
  - `TestEffectiveExpiry_ShortenedAndExtended`: shortening the close moves the expiry earlier; extending it never moves it past the stored value.
  - `TestRemindPass_CreatesOnceAndDelivers`
  - `…NothingWhenLogged`, `…WhenReadonly`, `…WhenNoWritableAccount`
  - `…SameSecondCommitCounts`, `…YesterdayCountsNot`
  - `…ResolvesOpenRowWhenLoggedLater`: an Inbox-only reminder exists, then a transaction is saved → resolved on the next pass, never reactivated.
  - `…ResolvesYesterdaysRow`
  - `…OptOutBeforeInsert`: the opt-out commits after the candidate read → no insert.
  - `…NoWriteWhenNothingChanges`: the fence is not called.
  - `TestWorker_RunsReminderPass`
- [ ] **Step 2: Run** `"$GO" test ./internal/notification/ -run 'Reminder|RemindPass|EffectiveExpiry'` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same → PASS.
- [ ] **Step 5: Commit** `feat: daily reminder pass every five minutes`

### Task 6: Delivery and rendering (Invariant A, judge only)

**Files:**
- Create: `internal/notification/kind_daily_reminder.go`
- Modify: `internal/notification/{dispatch.go,message.go,push_payload.go,sender_telegram.go,usecase.go}`, all 11 `locales/*.json`
- Test: `internal/notification/{message_test.go,push_payload_test.go,dispatch_test.go,sender_telegram_test.go}`, `internal/notification/repo/lockorder_pgsql_test.go`

**Interfaces:**
- **`dailyReminderKind`:**
  - `lifetime` = `*n.ExpiresAt`.
  - `prepare` uses `s.timeNow()` and calls `judgeReminder`. It returns `skipDelivery("resolved")` when the row is not active, not due or not today, and `skipDelivery("expired")` when `now >= effectiveExpiry` or the push TTL is empty. Otherwise it sends `Message{Deadline: effectiveExpiry}`.
  - It never resolves the row or touches siblings.
- **Send boundary:** `dispatch` bounds the send context with `context.WithDeadline(ctx, msg.Deadline)` when the deadline is set, and, right before calling the sender, does the pre-send re-read of Invariant A (`ReminderSendable(ctx, n, now)`: row status, reminder settings, recomputed expiry), skipping the delivery when it fails. Low-balance messages skip this hook. The Telegram adapter honours the context deadline, and a `Retry-After` past the deadline skips as `expired`.
- **Rendering:**
  - `AddTransactionURL(appURL, src)` is the origin of `ECONUMO_URL` plus `/?add=transaction&src=<src>`, or `""` when unset.
  - `RenderReminder(lang, url)` adds the line `notifications.reminder.open` only when the URL is set.
  - `RenderReminderPush` uses `/?add=transaction&src=push`.
  - Keys: `notifications.reminder.{title,body,open}`.
- **Test hook:** a new `beforeClaim` hook in the test env runs between the snapshot read and the claim transaction's start.

- [ ] **Step 1: Failing tests:**
  - `TestRenderReminder_WithAndWithoutURL`, `TestAddTransactionURL`, `TestRenderReminderPush`
  - `TestDispatch_ReminderLoggedBeforeClaim`: `beforeClaim` commits a real transaction → nothing is sent, and only this delivery is skipped.
  - `TestDispatch_ReminderSwitchedOffBeforeClaim`
  - `TestDispatch_ReminderShortenedWindow`: the push TTL ends at the new close.
  - `TestDispatch_ClockPassesExpiryAfterClaim`: advance the clock between the claim and the send → zero Telegram requests.
  - `TestDispatch_OptOutOrShorterCloseAfterClaim`: an opt-out, or a close moved from 22 to 21 after the claim → the delivery is skipped and nothing is sent.
  - `TestDispatch_ReminderTelegramRetryAfterPastExpiry`
  - Run both engines: the dispatch tests through `dbtest.New`, and with `DBTEST_ENGINE=pgsql`.
- [ ] **Step 2: Run** `"$GO" test ./internal/notification/... -run 'Reminder|AddTransactionURL|ExpiryAfterClaim' && "$GO" test ./internal/test/i18ntest/` → FAIL.
- [ ] **Step 3: Implement**, with keys in all 11 catalogues.
- [ ] **Step 4: Run** the same, plus `"$GO" test ./internal/notification/...` and `DATABASE_TEST_PGSQL_URL=… "$GO" test -tags enginecompare ./internal/notification/repo/ -run LockOrder` → PASS.
- [ ] **Step 5: Commit** `feat: send the daily reminder by push and Telegram`

### Task 7: API fields, settings resolve, goldens

**Files:**
- Modify:
  - `internal/notification/{settings.go,list.go}`
  - `internal/notification/api/{settings.go,list.go,routes.go}` (swag)
  - `internal/web/middleware` readonly allowlist: unchanged (readonly users get no reminder, so `update-reminder` is refused like other writes)
  - `internal/test/apiparity/{harness.go,catalogue_notification.go}`, goldens, OpenAPI docs
- Test: `internal/notification/{settings_test.go,list_test.go}`

**Interfaces:**
- **`GetSettings`** fills `Reminder.Paused`: `"readonly"` without write access, `"noAccount"` without a writable account.
- **`UpdateSettings`** keeps today's full-replace contract for the existing fields; the stored reminder is kept and its hour re-clamped. When the narrowed range ends today's reminder early, the pass resolves the row and dispatch already respects the new close (Invariant A).
- **`UpdateReminder`** (`POST /api/v1/notification/update-reminder` `{reminder?, reminderHour?}`, Idempotency-Key like any POST) runs one transaction:
  1. `UpdateNotifySettings(req.Apply)`, which merges only the given fields under the user row lock;
  2. a re-judge of today's open reminder against the new settings;
  3. `ResolveReminderTx` when it is no longer due.
- **`List`** only judges:
  - `reminder` is nil when the Inbox switch is off, there is no open row for today, the reminder is not due, or `now >= effectiveExpiry`;
  - otherwise `expiresAt = effectiveExpiry`.
- **apiparity:** a scenario-level clock option in the harness pins `now` to an eligible instant.

- [ ] **Step 1: Failing tests:**
  - `TestGetSettings_ReminderPausedReadonly`, `…NoAccount`
  - `TestUpdateSettings_KeepsReminder`, `…RangeNarrowMovesHour`
  - `TestUpdateReminder_HourOnlyKeepsLowBalanceAndRange`
  - `TestUpdateReminder_SwitchOffResolvesInSameTx`: with two destinations, both are skipped. An overlapping on-write from another device, committed after the off-write, does not revive the row.
  - `TestList_ExpiresAtIsEffective`: shortening `to` moves `expiresAt` earlier; extending it never moves it past the stored value.
  - `TestList_NotDueHidesWithoutWriting`
  - `TestList_ReminderHiddenWhenInboxOff`
- [ ] **Step 2: Run** `"$GO" test ./internal/notification/... -run 'Reminder|RangeNarrow|SwitchOff|ExpiresAt|NotDue'` → FAIL.
- [ ] **Step 3: Implement.** Add these scenarios:
  - `get-notification-list-reminder`: the pinned clock, an opted-in writable user, and an active row for that date. Assert the reminder id and the low-balance `items` separately before regenerating.
  - `update-reminder-on`
  - `update-reminder-hour-clamped`
  - `err:update-reminder-hour-range`
  - `err:update-reminder-readonly` (402)
- [ ] **Step 4:** `make swagger && UPDATE_GOLDEN=1 "$GO" test ./internal/test/apiparity/`. Inspect the diff: it adds only `reminder` fields.
- [ ] **Step 5: Run** `"$GO" test ./internal/notification/... ./internal/test/apiparity/` → PASS.
- [ ] **Step 6: Commit** `feat: reminder fields on notification settings and list`

### Task 8: Settings → Notifications

**Files:**
- Modify: `web/src/api/dto/notification.ts`, `web/src/features/notifications/{queries.ts,NotificationsPage.tsx}`, `web/src/lib/metrics.ts`, locales
- Test: `web/src/features/notifications/{NotificationsPage.test.tsx,queries.test.tsx}`

**Interfaces:**
- **DTOs:**
  - `NotificationReminderDto {enabled, hour, paused}`
  - `NotificationSettingsDto.reminder?`, optional because older cached shapes lack it
  - `UpdateReminderDto {reminder?, reminderHour?}`
  - `NotificationListDto.reminder?`
- **Saving:**
  - `toBody` and `latestSettings` are unchanged; the settings body never carries reminder fields.
  - The reminder switch and the hour picker use a separate `useUpdateReminder` mutation that sends only the edited field to `update-reminder`.
  - The hour shown is the server's answer.
- **Page:**
  - The switch `notify-reminder` ("Daily reminder", hint "Only on days with no new transactions").
  - While it is on, the picker `notify-reminder-hour` ("Remind me after"), offering `from`..`to-1`.
  - The paused lines.
  - `…reminder_no_channel` when no channel is on.
  - Every control is `disabled={!online}`.
- **METRICS:**
  - `NOTIFICATION_REMINDER_ON` / `_OFF`, with `source: 'settings' | 'onboarding'`, fired only when `enabled` actually flips in the server's answer;
  - `NOTIFICATION_REMINDER_HOUR`.

- [ ] **Step 1: Failing tests:**
  - **Switch on:** it sends `reminder: true` and fires ON with `source`.
  - **Narrow saves:** an hour edit sends only `reminderHour`, so another device's low-balance or range change stands; an Inbox toggle sends no reminder fields.
  - **Picker:** it offers 9..19.
  - **Clamping:** the hour shown is clamped from the server's answer.
  - **Paused:** the paused line shows.
  - **Offline:** it disables the controls.
- [ ] **Step 2: Run** `pnpm vitest run src/features/notifications/NotificationsPage.test.tsx src/features/notifications/queries.test.tsx` → FAIL.
- [ ] **Step 3: Implement**, with keys in all 11 catalogues.
- [ ] **Step 4: Run** the same, plus `pnpm vitest run src/lib/metrics-coverage.test.ts src/lib/offline-coverage.test.ts` and `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: daily reminder switch and hour in notification settings`

### Task 9: Inbox reminder card

**Files:**
- Create: `web/src/features/inbox/{ReminderSection.tsx,ReminderSection.test.tsx}`
- Modify:
  - `web/src/api/notification.ts` and `web/src/features/notifications/queries.ts`: `getNotificationList` and `toNotificationList` keep `reminder`, with `null` for old cached shapes; dismiss nulls a matching `reminder`
  - `web/src/features/inbox/{useInbox.ts,InboxPage.tsx}`
  - `web/src/features/pendingWrites/sender.ts`
  - `web/src/lib/metrics.ts`, locales
- Test: `web/src/features/inbox/useInbox.test.tsx`, `web/src/features/notifications/queries.test.tsx`, `web/src/features/pendingWrites/sender.test.ts`

**Interfaces:**
- **Visibility:** the card shows while `Date.now() < expiresAt` and no `tx-create` waits. `useInbox` sets a timer at `expiresAt` and re-checks on `visibilitychange`, and `count` includes the card.
- **Section:** `InboxPage` opens with `inbox.sections.today` → `ReminderSection`:
  - "Add transaction" calls `openTransactionModal({})` directly, also offline, and fires `NOTIFICATION_REMINDER_OPEN {source: 'inbox'}`, a key introduced here;
  - "Dismiss for today", disabled offline.
- **`sender.ts`:** one `clearReminder(queryClient)` nulls the cached `reminder` and invalidates `queryKeys.notifications`. It runs on every `tx-create` confirmation: `confirmChange`, and the replay path `settleReplayed` / `acknowledge`.

- [ ] **Step 1: Failing tests:**
  - **Real query:** a list with `reminder` reaches the card and the badge.
  - **Old cached shape:** reads as `null`.
  - **Dismiss** clears the card.
  - **Saves:** a confirmed save clears it, and so does a replayed (409) save.
  - **Offline:** an add opens the form, and cancelling keeps the card.
  - **Midnight:** with fake timers and offline, the card hides at `expiresAt`.
- [ ] **Step 2: Run** `pnpm vitest run src/features/inbox/ src/features/notifications/queries.test.tsx src/features/pendingWrites/sender.test.ts` → FAIL.
- [ ] **Step 3: Implement**, with keys in all 11 catalogues.
- [ ] **Step 4: Run** the same, plus the metrics and offline coverage tests and `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: daily reminder card in the Inbox`

### Task 10: External links open the transaction form

**Files:**
- Create: `web/src/features/transactions/{useAddTransactionLink.ts,useAddTransactionLink.test.tsx}`
- Modify:
  - `web/src/app/layouts/ApplicationLayout.tsx`
  - `web/src/features/authserver/postLoginRedirect.ts`
  - `web/src/api/client.ts`
  - `web/src/app/RequireAuth.test.tsx`

**Interfaces:**
- **Landing URLs:** `/?add=transaction&src=push|telegram`, used only by external links. `postLoginRedirect` extends its existing allowlist (which keeps `/oauth/authorize`) with these two, in both save and restore.
- **`useAddTransactionLink()`:**
  1. Remember the link at once.
  2. Wait for a fresh, token-bound user fetch (`staleTime: 0`, tagged with the token it was sent with); a success served from the persisted cache does not count.
  3. Open the modal once, fire `NOTIFICATION_REMINDER_OPEN {source}`, clear the remembered link, and strip the query with `replace`.
- **`client.ts`:** before redirecting a 401 to login, remember `pathname + search`. Only allowlisted links stick.

- [ ] **Step 1: Failing tests:**
  - **Expired token:** an expired token with a populated cache and a delayed 401 → login → the modal opens once.
  - **Allowlist:** an unknown `src` is not remembered; a signed-out `/oauth/authorize?…` still returns there after login.
  - **App lock:** locked → no modal; unlock → it opens once.
  - **Re-render:** it does not reopen the modal.
- [ ] **Step 2: Run** `pnpm vitest run src/features/transactions/useAddTransactionLink.test.tsx src/app/RequireAuth.test.tsx` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same plus `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: reminder links open the transaction form after sign-in and unlock`

### Task 11: Part 1 docs (end of PR 1)

**Files:** `docs/regression-test-plan.md` (12b), `CLAUDE.md` (the low balance notifications paragraph)

- [ ] **Step 1: Regression plan, 12b items** (📱 where relevant):
  - Settings: the switch, the hour picker, clamping and the paused states; an hour edit leaves another device's low-balance and range changes intact; readonly users cannot switch it on.
  - Inbox: add (also offline), dismiss, cleared on save, hidden at the close and at midnight.
  - Push and Telegram taps when signed out, expired or locked.
  - Telegram with and without `ECONUMO_URL`.
  - Nothing is sent on a day with a transaction (including an Apple Wallet tap), outside the hours, or to a readonly user.
- [ ] **Step 2: CLAUDE.md:**
  - the `daily_reminder` kind and its options;
  - the 5-minute pass;
  - Invariant A in one sentence;
  - 7-day retention;
  - the shape CHECK.
- [ ] **Step 3:** `make go-lint` → OK.
- [ ] **Step 4: Commit** `docs: daily reminder in the regression plan and CLAUDE.md`.
- [ ] **Step 5: PR 1.** The coordinator cuts `feature/daily-reminder` here and opens PR 1. Its body carries the Rollout note below.

---

## Part 2: onboarding (PR 2, based on `feature/daily-reminder`, merges after PR 1)

### Task 12: Server: step key, own endpoints, enforced hand-off, per-import accounts (Invariants B, C)

**Files:**
- Modify:
  - `internal/model/{user_dto.go,user.go,onboarding_dto.go}`
  - `internal/shared/errs/codes.go`
  - `internal/user/{onboarding.go,notify.go}`, `internal/user/api/onboarding.go`
  - `internal/onboarding/{ports.go,steps.go,review.go}`, `internal/onboarding/api/{handler.go,routes.go}`
  - `internal/test/apiparity/{catalogue_onboarding.go,catalogue_user.go}`, goldens, OpenAPI docs, locales (`errors.*`)
- Test:
  - `internal/model/{user_dto_onboarding_test.go,user_test.go}`
  - `internal/user/api/user_edge_test.go`
  - `internal/onboarding/{service_test.go,integration_test.go}`

**Interfaces:**
- **Option format:**
  - `onboardingSteps` gains `"notifications"`, and `Validate` accepts `~notifications`.
  - `keepServerSteps` keeps the stored `notifications` entry in any of its three forms and drops whatever `next` carries for it (Invariant B).
  - `MarkOnboardingStep` drops a pending `~notifications`.
- **`set-notifications-step` `{state: "handoff" | "skipped" | "done"}`** (`POST /api/v1/onboarding/set-notifications-step`), under the user row lock, through `model.User.SetNotificationsStep` (no merger). With onboarding completed or the option absent it writes nothing (Invariant B). Otherwise:
  - `handoff` writes `~notifications` only when there is no entry;
  - `skipped` writes `!notifications` unless the step is done;
  - `done` writes `notifications` and never touches the reminder setting;
  - it returns the user.
- **`turn-on-reminder`** (`POST /api/v1/onboarding/turn-on-reminder`):
  - In one transaction it calls `begin(StepNotifications)`. Only while onboarding is active and the step is open (absent or `~`) does it call `Users.TurnOnReminder` and write `notifications` through `SetNotificationsStep`.
  - It returns `{user, turnedOn bool}`; `turnedOn` is true only when this call flipped the setting.
  - A skipped, done, completed or replayed call returns the current state and changes nothing.
- **`complete-onboarding`** takes an optional `{skipHandoff bool}`; a missing body is accepted.
  - While `~notifications` is pending and `skipHandoff` is false, it refuses with `CodeOnboardingHandoffPending` ("Finish setting up on your phone, or skip it.").
  - With `skipHandoff`, it writes `!notifications` and completes in the same transaction.
- **`finish-import` `{accountIds}`:**
  - It validates the UUID format only.
  - It adds every id that is the caller's own live, visible account to the writable `DefaultBudget`, and ignores the rest (Invariant C).
  - With onboarding completed or the option absent it writes nothing and returns the current state.
  - Creating the budget and `startReview` stay first-call only.
  - A read-only budget adds nothing and the call still succeeds.

- [ ] **Step 1: Failing tests:**
  - `TestSetOnboardingProgress_KeepsNotificationsEntry`: each of the three forms survives a `next` that omits it or carries another form.
  - `TestSkipThenStaleSaveThenTurnOn`: `!notifications`, then a stale Categories save, then `turn-on-reminder` → the reminder stays off and `turnedOn` is false.
  - `TestSetNotificationsStep_HandoffOnlyFromAbsent`, `…SkipNotOverDone`
  - `TestCompleteOnboarding_RefusedWhileHandoffPending`, `…SkipHandoffCompletes`, `…NoBodyStillWorks`
  - `TestTurnOnReminder_OpenStep`, `…ReplayChangesNothing`
  - `TestSetNotificationsStep_DoneKeepsReminderOff`: reminder switched off elsewhere, then `done` → it stays off
  - `TestLateHandoffAfterCompletion_WritesNothing`, `TestFinishImport_AfterCompletion_WritesNothing`
  - `TestFinishImport_OnlyGivenAccounts`: two imports and a replay; an unrelated account stays out.
  - `TestFinishImport_IgnoresHiddenAndForeign`
  - `TestFinishImport_ManyAccounts`: 150 ids.
  - `TestFinishImport_ReadOnlyBudget`
- [ ] **Step 2: Run** `"$GO" test ./internal/model/ ./internal/onboarding/... ./internal/user/... -run 'Notifications|Handoff|TurnOn|FinishImport|CompleteOnboarding|StaleSave'` → FAIL.
- [ ] **Step 3: Implement.** Add the error text to all catalogues, and these scenarios:
  - `set-notifications-step`
  - `turn-on-reminder`
  - `turn-on-reminder-skipped-step`
  - `err:turn-on-reminder-readonly`
  - `err:complete-onboarding-handoff-pending`
  - `complete-onboarding-skip-handoff`
  - `finish-import-account-ids`

  Then run `make swagger && UPDATE_GOLDEN=1 "$GO" test ./internal/test/apiparity/` and inspect.
- [ ] **Step 4: Run** `"$GO" test ./internal/model/ ./internal/onboarding/... ./internal/user/... ./internal/test/apiparity/ ./internal/test/i18ntest/` → PASS.
- [ ] **Step 5: Commit** `feat: onboarding notifications step on the server`

### Task 13: Client plumbing for the step (no list change yet)

**Files:**
- Create: `web/src/features/onboarding/{useNotificationsStep.ts,notificationsStepApi.ts}`
- Modify:
  - `web/src/features/onboarding/{onboardingProgress.ts,draft.ts}`
  - `web/src/api/{onboarding.ts,user.ts}`, `web/src/features/user/queries.ts`
  - `web/src/lib/platform.ts`
  - `web/src/features/install/{installPrompt.ts,InstallSteps.tsx,useInstallStepsContent.ts}`
  - `web/src/features/notifications/push/useThisDevice.ts`
- Test: `onboardingProgress.test.ts`, `useNotificationsStep.test.tsx`, `web/src/features/install/installPrompt.test.ts`

**Interfaces:**
- **Keys:** `Day0Step` and `StoredStepKey` add `'notifications'`; `StoredStepKey` keeps `'import'`. The client never puts `notifications` in an `update-onboarding` body.
- **`notificationsStepApi.ts`:**
  - `writeHandoff`, `skipNotifications`, `markNotificationsDone` and `turnOnReminderStep` call the Task 12 routes, each under its own Idempotency-Key (never shared between operations).
  - On a 409 replay each fetches the user and settles against its own postcondition: `~notifications`, `!notifications`, or done.
  - Each writes the returned user into the cache (Invariant B).
  - `turnOnReminderStep` fires `NOTIFICATION_REMINDER_ON {source: 'onboarding'}` only when `turnedOn` is true.
- **`completeOnboarding({skipHandoff?})`:** on any non-2xx it invalidates and refetches the user, then rethrows.
- **`lib/platform.ts`:** `isAndroid()`, `isPhone()`.
- **Install modes:** `InstructionMode` adds `'android_chrome'` (the ⋮ menu path); the iOS steps gain the line `install.steps.ios_open_web_app`.
- **`useNotificationsStep()`** returns `{ status: 'pending' | 'shown' | 'hidden' | 'error'; screen: 'install' | 'turnOn'; … }`.
  - It is `hidden` off a phone, always. On a phone it is `shown` when the stored entry is `~notifications`, whatever the capability (Invariant B).
  - Otherwise it is `shown` only when `isPhone() && !isDesktop()`, webpush is available, and not (reminder on and push on here).
  - Screen 2 needs `isStandalone()`, a token-bound channel read and `workerSupportsPush()`, bounded at 5 s; then `error` (Try again / Continue).
- **`useThisDevice().turnOn`** returns its result. It stays the only permission request (Invariant B).

- [ ] **Step 1: Failing tests:**
  - `withStepState` and `handoffPending`
  - an `update-onboarding` body never contains `notifications`
  - a refusal of complete refetches the user
  - `useNotificationsStep`:
    - desktop → `hidden`;
    - a phone with push → `shown/install`;
    - a phone with the marker pending, after the server key is removed → still `shown`;
    - desktop with the marker pending → `hidden`;
    - a handshake failure → `error` after 5 s;
    - an iPad → `hidden`.
  - `installMode()` on Android Chrome with no prompt → `android_chrome`
  - `turnOnReminderStep` does not fire ON for a replay
  - a lost hand-off response: the retry gets a 409 and settles on `~notifications`; a following Skip uses a new key
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/onboardingProgress.test.ts src/features/onboarding/useNotificationsStep.test.tsx src/features/install/installPrompt.test.ts` → FAIL.
- [ ] **Step 3: Implement**, with keys in all 11 catalogues.
- [ ] **Step 4: Run** the same plus `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: onboarding notifications step plumbing`

### Task 14: NotificationsStep component (Invariant B)

**Files:**
- Create: `web/src/features/onboarding/{NotificationsStep.tsx,NotificationsStep.test.tsx}`
- Modify: `web/src/lib/metrics.ts`, locales

**Interfaces:** `NotificationsStep(props: StepBodyProps)`. Nothing renders it until Task 15; tests render it directly.
- **Screen 1, install (not standalone):**
  - On first show it awaits `writeHandoff`. Until that succeeds it shows only progress, or an error with Retry and Skip.
  - After success:
    - the heading "Install Econumo";
    - iPhone: the iOS steps (including "Open as Web App") and "After installing, open Econumo from your home screen and sign in.";
    - Android with a prompt: "Install app";
    - Android with no prompt: the menu steps;
    - Android after `appinstalled` (mode `null`): "Installed. Open Econumo from your home screen.";
    - "Already installed?";
    - Skip calls `skipNotifications` and marks the install popup shown.
  - No button there marks the step done. Every button is disabled offline.
- **Screen 2, turn on:** the heading, the text with `{time}`, the consent line, and the no-account line when paused.
  - **Primary button:**
    - reminder off → "Turn on daily reminder": `useThisDevice().turnOn()` unless push is already on here, then `turnOnReminderStep`;
    - reminder already on, this phone not enrolled → "Notify this phone": `useThisDevice().turnOn()`, then `markNotificationsDone`, never `turn-on-reminder`.
  - **Outcomes:**
    - `on` → the button's save (above), then `onDone`;
    - `denied` → the blocked line, with Continue (= skip) and "How to allow";
    - `dismissed` → Try again;
    - `failed` → Try again plus Continue;
    - a failed save → Try again, which retries only the save.
  - The step stays rendered until the save is confirmed, even if enrolment changed `useNotificationsStep` meanwhile. Disabled offline.
- **METRICS:**
  - `ONBOARDING_INSTALL_SHOWN`: after the marker succeeds;
  - `ONBOARDING_REMINDER_SHOWN`;
  - `ONBOARDING_PUSH_PERMISSION` (`result`).

- [ ] **Step 1: Failing tests:**
  - **Delayed marker write:** no install steps until the write resolves.
  - **Failed marker write:** Retry and Skip, with no install steps.
  - **Android after `appinstalled`:** shows the installed line.
  - **Standalone with a delayed enrolment:** it posts `turn-on-reminder` once, then calls `onDone`.
  - **Enrolment succeeds but the save fails:** Try again stays visible, and a retry does not re-enrol.
  - **Permission:** denied → Continue skips; dismissed → Try again.
  - **Permission request count:** one per tap, made only by `useThisDevice`.
  - **Notify this phone after a remote opt-out:** enrolment finishes → `set-notifications-step done`, no `turn-on-reminder`, the reminder stays off.
  - **Offline:** disables every button.
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/NotificationsStep.test.tsx` → FAIL.
- [ ] **Step 3: Implement**, with keys in all 11 catalogues.
- [ ] **Step 4: Run** the same plus `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: onboarding notifications step screens`

### Task 15: Step list, hand-off and completion (Invariant B)

**Files:**
- Modify: `web/src/features/onboarding/{useOnboardingSteps.ts,OnboardingPage.tsx,ConnectStep.tsx,Stepper.tsx}` (drop the `key === 'import'` branch near line 98)
- Delete: `web/src/features/onboarding/{ImportStep.tsx,ImportStep.test.tsx,InstallStep.tsx,InstallStep.test.tsx,homeScreen.ts}`
- Test: `web/src/features/onboarding/{useOnboardingSteps.test.tsx,OnboardingPage.test.tsx,Stepper.test.tsx}`

**Interfaces:**
- **Step list:** `OnboardingStepKey = 'categories' | 'accounts' | 'plan' | 'notifications' | 'connect'`.
  - `notifications` is listed only on a phone (`isPhone() && !isDesktop()`) and while `useNotificationsStep().status !== 'hidden'`; never on desktop, even with a pending marker.
  - `ready` waits while that status is `pending`.
  - `allResolved` is false while the hand-off is pending.
- **`OnboardingPage`:**
  - It opens on `notifications` when standalone with the hand-off pending.
  - Auto-complete waits on a pending hand-off; desktop then shows "Finish on your phone, or complete setup here."
  - A refused completion relies on the refetch and shows no error.
  - The header Complete setup sends `skipHandoff: true`.
- **`ConnectStep`:**
  - The footer "Complete setup" sends `skipHandoff: true`.
  - The Apple Wallet and SimpleFIN links mark `connect` done and navigate. They complete only when `coreStepsDone` and no hand-off is pending.
- **Keys:** remove `onboarding.import_step.*`, `onboarding.install_step.*`, `steps_nav.import` and `steps_nav.home_screen` once `rg` finds no use. Add `steps_nav.notifications` and `notifications_step.waiting`.

- [ ] **Step 1: Failing tests:**
  - **Desktop:** it lists no `notifications` step with any stored entry; with `~notifications` it does not auto-complete, shows the waiting line, and Complete setup (`skipHandoff`) clears the marker.
  - **Phone:** with push, the step comes before `connect`.
  - **Auto-complete:** none before the status settles, and none while the hand-off is pending.
  - **Explicit completion:** the header and the Connect footer post `skipHandoff`.
  - **Links:** with a core step open and no marker, the Wallet and SimpleFIN links do not complete; with the marker pending, they do not complete either.
  - **Stale tab:** a stale tab answered with the real localized 400 refetches and shows the waiting line.
  - **Standalone:** it opens on `notifications`.
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/useOnboardingSteps.test.tsx src/features/onboarding/OnboardingPage.test.tsx src/features/onboarding/Stepper.test.tsx` → FAIL.
- [ ] **Step 3: Implement**, and delete the old steps.
- [ ] **Step 4: Run** the same, plus `"$GO" test ./internal/test/i18ntest/` and `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: onboarding steps without import and home screen`

### Task 16: Import a file from Categories and Accounts (Invariant C)

**Files:**
- Create: `web/src/features/onboarding/{ImportFileLink.tsx,ImportFileLink.test.tsx,importFinalize.ts}`
- Modify:
  - `web/src/features/csvImport/{upload.ts,ImportWizard.tsx}`
  - `web/src/features/onboarding/{finishImport.ts,useDay0.ts,CategoriesStep.tsx,AccountsStep.tsx}`
  - `web/src/api/onboarding.ts`, `web/src/lib/metrics.ts`, locales
- Test: `web/src/features/onboarding/{finishImport.test.ts,OnboardingImport.test.tsx}`, `web/src/features/csvImport/upload.test.ts`

**Interfaces:**
- **`upload.ts`:**
  - `ensureAccounts` first replays outstanding create attempts under their retained keys and only then filters existing names.
  - `ImportResult.createdAccountIds` lists every account this upload created, a failed-chunk retry's included.
- **`importFinalize.ts`** is a Zustand store persisted to localStorage per user, keyed by `${userId}:${uploadId}`:
  - each entry holds `{uploadId, ids, key, state: 'pending' | 'failed' | 'done'}`, where `key` is the finalisation Idempotency-Key;
  - on load it restores pending and failed entries and retries only `finish-import`;
  - `finalize(key)` coalesces only calls for the same key, and calls `finishImportStep(queryClient, ids)`;
  - the old module-wide `inFlight` and the `import` draft key go away.
- **When finalisation runs:** `ImportWizard` mints an `uploadId` per upload and, whatever its entry point (onboarding link or Settings → Data), calls the shared finaliser whenever the importing user's onboarding is active, on every path that landed rows: `imported > 0`, `unconfirmed > 0`, or a retried chunk. The wizard's drop area stays disabled while that user has a failed entry.
- **`ImportFileLink({ step })`** is the text button "Import a file":
  - it reads the store, so a failure still shows after switching steps;
  - while any entry is `pending` or `failed`, it shows the error and "Retry setup", and blocks a new upload;
  - it fires `ONBOARDING_IMPORT_OPEN {step}`;
  - it sits under the intro on phones and beside the heading on desktop.

- [ ] **Step 1: Failing tests:**
  - **Lost account-create response:** followed by a successful upload, the account is in `accountIds`.
  - **Replay-only result:** it finalises.
  - **Failed finalisation:** after a chunk retry, the failure shows Retry setup on Accounts too, after switching steps, and the link stays blocked until the retry succeeds.
  - **A second import while the first is settling:** it finalises separately with its own ids.
  - **Reload after a failed finalisation:** Retry setup is restored, the upload stays blocked, and the retry sends only `finish-import`.
  - **Settings → Data mid-onboarding:** it finalises (budget created, review started).
  - **Typed rows on Categories:** they survive.
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/ImportFileLink.test.tsx src/features/onboarding/finishImport.test.ts src/features/onboarding/OnboardingImport.test.tsx src/features/csvImport/upload.test.ts` → FAIL.
- [ ] **Step 3: Implement**, with keys in all 11 catalogues.
- [ ] **Step 4: Run** the same plus `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: import a file from the Categories and Accounts steps`

### Task 17: Typed account meets imported account

**Files:**
- Create: `web/src/features/onboarding/{mergeImported.ts,mergeImported.test.ts}`
- Modify: `web/src/features/onboarding/{draft.ts,AccountsStep.tsx}`, locales
- Test: `web/src/features/onboarding/AccountsStep.test.tsx`

**Interfaces:**
- **`AccountRow.edited?: {balance?, currency?, icon?}`:**
  - Set only by the user's own input handlers.
  - Legacy drafts are normalized on load: only unambiguous evidence counts, i.e. `iconPicked: true` as `icon` and a non-zero typed balance as `balance`. A legacy `"0"` balance, or a legacy currency that differs from the import, is ambiguous and shows the conflict choice; it is never silently applied or dropped.
  - The Cash filter keeps a row with any flag.
- **`mergeImportedAccounts(rows, imported)`** returns `{rows, balanceEdits, iconEdits, conflicts}`.
  - `imported` holds only this session's `createdAccountIds` accounts.
  - An unsaved row merges into the first account with the same trimmed, case-insensitive name.
  - Only flagged fields carry over:
    - **balance:** typed wins; the imported balance is noted when it differs;
    - **currency:** a difference is a conflict, with no pick;
    - **icon:** goes into `iconEdits`.
- **Saving:** Save is disabled while a currency conflict is unanswered. The prompt is "Which currency is right?", with two chips; choosing never converts. The note reads "Imported balance: {amount}".

- [ ] **Step 1: Failing tests:**
  - **Unit tests:**
    - a prefilled currency with no flag → no conflict;
    - a balance of 100 against 80 → the edit plus a note;
    - EUR against USD → a conflict;
    - an icon → appears in `iconEdits`;
    - a non-imported account never merges;
    - two rows against one account → the second stays a row;
    - a legacy draft keeps a non-zero balance and its icon;
    - a legacy `"0"` against an imported 80, or a legacy EUR against USD, shows the choice instead of submitting either.
  - **Component test:** the `save-accounts` body has no new Cash, and the `balances`, `currencies` and `icons` entries share the imported Cash's id. Save stays disabled until the currency is chosen.
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/mergeImported.test.ts src/features/onboarding/AccountsStep.test.tsx` → FAIL.
- [ ] **Step 3: Implement**, with keys in all 11 catalogues.
- [ ] **Step 4: Run** the same plus `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: an imported account takes over the typed row of the same name`

### Task 18: Part 2 docs

**Files:** `docs/regression-test-plan.md`, `CLAUDE.md`

- [ ] **Step 1: Regression plan, section 3** (📱 on phone items):
  - Remove the Import and Add to home screen step items.
  - Add Import a file:
    - only this import's accounts join the budget;
    - Retry setup across steps;
    - the merge.
  - Add the phone step:
    - the iPhone Safari → installed app → screen 2 flow;
    - the Android prompt, menu and post-install paths;
    - permission denied and dismissed;
    - push or the reminder already on.
  - Add the desktop rules:
    - it waits for the phone;
    - Complete setup skips;
    - a stale tab is refused.
  - Add: no install popup after a skip.
- [ ] **Step 2: Regression items outside section 3:** the CSV wizard entry point and the PDF drop test name Settings → Data and the Import a file link.
- [ ] **Step 3: CLAUDE.md:**
  - Onboarding paragraph:
    - the step list;
    - `import` kept server-side;
    - Invariant B in one sentence;
    - `turn-on-reminder` (explicit tap only) and `set-notifications-step` (handoff, skip, done);
    - `finish-import` `accountIds`.
  - CSV import paragraph: replace "Getting started's Import step" with the Import a file link.
- [ ] **Step 4:** `make go-lint && (cd web && pnpm lint)` → OK.
- [ ] **Step 5: Commit** `docs: onboarding notifications step in the regression plan and CLAUDE.md`

---

## Rollout note (goes into the PR 1 body)

There are no staged readers. A binary from before this change reads every notification row and scans `account_id`, `payment_kind` and `payment_id` into strings. Once any user opts in, a reminder row has NULLs there, so a rollback, or a rolling deploy where old and new instances overlap, can break notification reads on the old binary.

To roll back, delete the reminder rows first:
```sql
DELETE FROM notification_deliveries WHERE notification_id IN (SELECT id FROM notifications WHERE kind = 'daily_reminder');
DELETE FROM notifications WHERE kind = 'daily_reminder';
```
Then start the old binary.

## After merge: rebasing PR #580

Rebase PR #580 (`feature/embedded-apps-notifications-table`) after this work:
- **Migration number:** renumber its migration above `20261215000000`.
- **What it drops:** what ours already adds — the nullable `account_id`, `payment_kind` and `payment_id`, `expires_at`, and the partial `notifications_identity_uniq`.
- **What it keeps:** its app columns and indexes, plus an `app` branch added to `notifications_kind_shape_check` beside the `daily_reminder` branch.
- **Kind map:** its `kinds` map adds `dailyReminderKind`.
- **SQLite table copy:**
  - It must carry `expires_at` across, or a populated reminder fails the CHECK.
  - It must recreate `notifications_reminder_uniq`, which a rebuild otherwise loses.

The iPhone sign-in after installing is expected. Confirm it on a real iPhone, and adjust the iOS hint only if it differs.

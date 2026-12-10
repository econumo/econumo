# Onboarding notifications and the daily reminder: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An opt-in daily reminder ("Anything to log today?") sent through the Inbox, web push and Telegram on days with nothing logged, and an onboarding without the Import and Add to home screen steps that gets phone users into the installed app with notifications on.

**Architecture:** The reminder is a second kind (`daily_reminder`) in the `notifications` table and worker. A self-contained migration makes the payment-shaped columns nullable, adds `expires_at` and a per-kind shape CHECK. A kind-handler seam (named like PR #580's) splits dispatch per kind so low balance stays byte-identical. A 5-minute reminder pass creates and resolves rows, and the Inbox gets an additive `reminder` field. Onboarding drops two client steps and adds a phone-only `notifications` step. Its install hand-off is a `~notifications` marker in the onboarding option, which the server enforces on `complete-onboarding`. One narrow route turns the reminder on and answers the step.

**Tech Stack:** Go (net/http, sqlc on SQLite + PostgreSQL), React 19 + TanStack Query + Zustand, vitest.

**Spec:** `docs/superpowers/specs/2026-12-09-onboarding-notifications-design.md` (the "UX review round N" sections override earlier text).

## Global Constraints

- **Two PRs.** Part 1 (Tasks 0-11) is a commit series that is green on its own. The coordinator cuts `feature/daily-reminder` at Task 11's commit for PR 1. Part 2 (Tasks 12-18) continues on top as PR 2, stacked on it.
- **No dependency on PR #580.** This work merges first, and the migration must be correct on fresh installs and upgrades on both engines.
- `notify_reminder` absent = **off** for every user (Dmitry).
- `notify_reminder_hour` defaults to **20**. Valid hours are `[notify_from, notify_to - 1]`, and every settings write clamps the stored hour into that range under the user row lock.
- **When a reminder is due:**
  - the switch is on and the user is active;
  - `EffectiveAccessLevel(now) == AccessLevelFull`, the same gate as transaction writes;
  - the user has at least one writable live account;
  - the local hour is at or past the reminder hour and inside `[from, to)`;
  - no transaction was created in `[local midnight, next local midnight)`, compared in UTC, that the user authored or that sits on either side of an account the user owns.
- **Reminder rows:**
  - at most one per user per local date;
  - created `active` at once;
  - never reactivated once resolved or dismissed;
  - a failed re-check resolves the row and skips its pending deliveries.
- **Delivery cutoff:** the earliest of the stored `expires_at`, the current local `notify_to` close and local midnight. It applies on every channel: push TTL and Telegram retries. The service worker is unchanged; it still shows expired pushes, as iOS requires.
- Copy (en): title "Anything to log today?", body "You haven't added any spending today. It takes a minute."; Inbox "Add transaction", "Dismiss for today". Copy names no channel outside each channel's own row.
- Reminders never appear in `get-notification-list.items`. They come in a separate `reminder` field: `{id, date, expiresAt}` or `null`.
- Low-balance behaviour, texts and goldens stay byte-identical.
- **Onboarding steps:** `categories`, `accounts`, `plan`, `notifications` (only on an eligible device), `connect`. The server keeps accepting `import`, `!import` and `finish-import`.
- **Settings writes:** the client sends `reminder` / `reminderHour` only when the user edits those controls.
- **Turn-on consent:** `turn-on-reminder` never changes consent on a done, skipped, completed or replayed step.
- Migration version **20261215000000** on both engines (main is at `20261214000000`).
- **CLAUDE.md rules:**
  - every key goes into all 11 locale catalogues;
  - every new action fires a `METRICS` key;
  - every write control reads `useOnline`;
  - update the regression plan;
  - regenerate goldens with `UPDATE_GOLDEN=1`;
  - keep `.sql` files ASCII-only;
  - comments explain why only.
- **Local runs only:** package-level `go test`, single vitest files, `pnpm exec tsc -b`. Full suites run in CI.

Shell setup for every Go command below:
```bash
export GOTOOLCHAIN=go1.27.1; GO=/usr/local/go/bin/go; SQLC=~/go/bin/sqlc
# PostgreSQL-tagged tests need: export DATABASE_TEST_PGSQL_URL=postgres://… (make test provisions one; see Makefile)
```
Web commands run in `web/`.

## Review Focus

1. **A stale desktop tab completes onboarding over a pending phone hand-off.** The server refuses (Task 12), and only an explicit skip completes.
2. **A transaction saved, or the reminder switched off, between the dispatch snapshot and the claim.** No send: the full re-check runs inside the claim (Task 6).
3. **A user at UTC+5:30 or UTC-10 near midnight, and a commit in the dispatch second.** Real local midnights, with the next midnight as the upper bound (Task 5). An open offline Inbox hides the card at `expiresAt` (Task 9).
4. **A second onboarding import with an unrelated visible account outside the budget.** Only this import's account ids join the budget (Task 12).
5. **A push tap with an expired token and a populated cache, or with the app lock on.** The link survives the delayed 401, sign-in and unlock, then opens the form once (Task 10).

---

## Part 1: the daily reminder (PR 1)

### Task 0: Rebase onto main

- [ ] **Step 1:** `git fetch origin && git rebase origin/main`.
- [ ] **Step 2:** `ls internal/infra/storage/migrations/sqlite | tail -1` prints `20261214000000.sql`. If a newer migration exists, use the next free version in place of `20261215000000` everywhere.

### Task 1: Migration, queries, repository and every caller

**Files:**
- Create:
  - `internal/infra/storage/migrations/{sqlite,pgsql}/20261215000000.sql`
  - `internal/infra/storage/migrations/migration_20261215_test.go`
  - `internal/infra/storage/migrations/migration_20261215_pgsql_test.go` (`//go:build enginecompare`)
- Modify:
  - `internal/infra/storage/sqlc/query/{sqlite,pgsql}/notifications.sql` and the generated gen
  - `internal/infra/storage/sqlc/notifications_smoke_test.go`
  - `internal/notification/repo/{repo.go,sqlite.go,pgsql.go}`
  - `internal/notification/{repository.go,reconcile.go,list.go,fakes_test.go}`
  - `internal/model/notification.go`
  - `internal/test/fixture/entities.go`, plus any wipetest or wipeguard file that calls a renamed method
- Test:
  - the two migration tests
  - `internal/notification/repo/repo_integration_test.go`
  - `internal/notification/reconcile_test.go`

**Interfaces:**
- **Model:**
  - `NotificationKindDailyReminder NotificationKind = "daily_reminder"` and `Notification.ExpiresAt *time.Time`.
  - NULL `account_id` / `payment_id` hydrate as a zero `vo.Id`, NULL `payment_kind` as `""`; zero values write NULL.
- **`notification.Repository`:** low-balance reads filter `kind = 'low_balance'`. Renamed methods and their callers change in this task:
  - `ListLowBalance(ctx, userID vo.Id, states ...model.NotificationState)` (was `ListForUser`)
  - `UsersWithOpenLowBalance(ctx)` (was `UsersWithOpenRows`)
  - `Dismiss(ctx, id vo.Id, now time.Time) error` — a state-only UPDATE for any kind, used by `Service.Dismiss`
  - `InsertReminder(ctx, n *model.Notification) (inserted bool, err error)`
  - `HasReminder(ctx, userID vo.Id, date string) (bool, error)` — any state
  - `OpenReminders(ctx, userID vo.Id) ([]*model.Notification, error)`
  - `UsersWithOpenReminders(ctx) ([]vo.Id, error)`
  - `ResolveReminder(ctx, id vo.Id, now time.Time) (bool, error)` — one transaction: skip the row's pending deliveries first (the dispatcher's lock order), then set it `resolved` only while it is `active`
  - `Purge` also deletes reminder deliveries, then reminder rows, where `first_seen_at < now - reminderRetention` (`7 * 24 * time.Hour`)
- **SQLite migration:** rebuild per `20261031000012.sql`, with `PRAGMA foreign_keys = OFF` around the swap.
  - `notifications_new` has the 20261207 columns, except that `account_id`, `payment_kind` and `payment_id` default to NULL. It adds `expires_at DATETIME DEFAULT NULL`, keeps the same foreign keys and state CHECK, and adds:
```sql
CONSTRAINT notifications_kind_shape_check CHECK (
  (kind = 'low_balance' AND account_id IS NOT NULL AND payment_kind IS NOT NULL AND payment_id IS NOT NULL AND expires_at IS NULL)
  OR (kind = 'daily_reminder' AND account_id IS NULL AND payment_kind IS NULL AND payment_id IS NULL
      AND payment_date IS NULL AND amount IS NULL AND needed IS NULL AND due_at_key <> ''
      AND activated_at IS NOT NULL AND expires_at IS NOT NULL AND state IN ('active', 'resolved', 'dismissed')))
```
  - Indexes: `notifications_identity_uniq` stays on the same columns, now `WHERE kind = 'low_balance'`; add `notifications_reminder_uniq ON (user_id, due_at_key) WHERE kind = 'daily_reminder'`; recreate `notifications_user_state_idx` and `notifications_payment_idx`.
- **PostgreSQL migration:**
  - `ALTER COLUMN … DROP NOT NULL` on the three columns;
  - `ADD COLUMN expires_at TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL`;
  - `ADD CONSTRAINT notifications_kind_shape_check` with the same CHECK;
  - drop and recreate `notifications_identity_uniq` as a partial index;
  - create `notifications_reminder_uniq`.
- **New queries:**
  - `DismissNotification :execrows`
  - `InsertDailyReminder :execrows` with `ON CONFLICT (user_id, due_at_key) WHERE kind = 'daily_reminder' DO NOTHING`
  - `CountDailyRemindersForDate :one`
  - `ListOpenDailyReminders :many`
  - `ListUserIDsWithOpenDailyReminders :many`
  - `SkipPendingDeliveriesForNotification :exec`
  - `ResolveDailyReminder :execrows`
  - `DeleteOldDailyReminderDeliveries :exec`
  - `DeleteOldDailyReminders :exec`
  - Add `expires_at` to every column list.

- [ ] **Step 1: Failing migration tests.** Write a shared `checkReminderSchema(t, db, rebind, migrate)` in the style of `migration_20261209_test.go`. SQLite uses `runUpTo(t, "reminder", "20261214000000")` then `runAll`; PostgreSQL uses the schema-per-test pattern of `migration_20261209_pgsql_test.go`. The tests:
  - `TestMigration20261215_UpgradeKeepsRowsDeliveriesIndexes`: seed a low-balance row plus a delivery before migrating. After migrating, the row and the delivery are unchanged, `PRAGMA foreign_key_check` is empty (SQLite), and both unique indexes exist.
  - `TestMigration20261215_FreshInstall`: a migrate-all run on an empty database has the same index list.
  - `TestMigration20261215_ShapeCheck`:
    - a low-balance row with NULL `payment_id` is rejected;
    - a reminder row with an `account_id` is rejected;
    - a valid reminder row is accepted;
    - a second reminder row for the same `(user_id, due_at_key)` is rejected;
    - a low-balance row with the same `due_at_key` is accepted.
- [ ] **Step 2: Run** `"$GO" test ./internal/infra/storage/migrations/ -run 20261215` and `"$GO" test -tags enginecompare ./internal/infra/storage/migrations/ -run 20261215Pgsql` → FAIL.
- [ ] **Step 3: Write** both migrations, add a one-line header on why SQLite needs a rebuild, update the queries, and run `$SQLC generate -f internal/infra/storage/sqlc/sqlc.yaml`.
- [ ] **Step 4: Implement** the repository, then update every caller, fake and fixture of the renamed methods: `reconcile.go`, `list.go`, `fakes_test.go`, `notifications_smoke_test.go`, `fixture/entities.go`, and the wipe tests.
- [ ] **Step 5: Tests:**
  - `TestReconcile_LeavesActiveReminderAlone` in `reconcile_test.go`: with low balance off, an active reminder stays `active` and is not written.
  - In `repo_integration_test.go`:
    - `TestRepo_InsertReminderOncePerDate`: the second insert returns `inserted=false`.
    - `TestRepo_ListLowBalanceSkipsReminders`
    - `TestRepo_ResolveReminderSkipsDeliveriesFirst`: with two destinations, both deliveries end `skipped` and the row `resolved`; a second call returns false.
    - `TestRepo_PurgeDropsRemindersAfterSevenDays`: a 6-day-old reminder is kept; an 8-day-old one is deleted along with its delivery.
    - `TestRepo_ReminderNullsRoundTrip`
- [ ] **Step 6: Run** the Step 2 commands plus `"$GO" test ./internal/infra/storage/sqlc/ ./internal/notification/... ./internal/test/wipetest/ ./internal/test/wipeguard/ ./internal/test/revisionguard/` → PASS.
- [ ] **Step 7: Commit** `feat: notifications table takes a daily reminder kind`

### Task 2: Model: settings, options, DTOs

**Files:**
- Modify: `internal/model/{notification.go,notification_dto.go,user.go}`
- Test: `internal/model/user_test.go` (including updating `TestUser_SetNotifySettings_AppendsThenUpdates`, which must supply six option ids), `internal/model/notification_dto_test.go`

**Interfaces:**
- **Settings:**
  - `NotifyReminderHourDef = 20`.
  - `NotifySettings` gains `Reminder bool` and `ReminderHour int`.
  - `DefaultNotifySettings()` returns the reminder off with hour 20.
  - `func ClampReminderHour(hour, from, to int) int` returns `min(max(hour, from), to-1)`.
- **Options:**
  - Names: `OptionNotifyReminder = "notify_reminder"` and `OptionNotifyReminderHour = "notify_reminder_hour"`.
  - `User.NotifySettings()` treats only `"1"` as on. It reads the hour through `intOptionInRange(…, NotifyFromMin, NotifyToMax-1, 20)`, then clamps it into the returned range.
  - `SetNotifySettings` writes both options, with the hour clamped.
- **DTOs:**
  - Reminder setting:
    - `NotificationReminder{Enabled bool "enabled"; Hour int "hour"; Paused string "paused"}`;
    - `ReminderPausedReadonly = "readonly"`, `ReminderPausedNoAccount = "noAccount"`;
    - `NotificationSettings.Reminder`.
  - `UpdateNotificationSettingsRequest` gains `Reminder *bool "reminder,omitempty"` and `ReminderHour *int "reminderHour,omitempty"`, plus `func (r UpdateNotificationSettingsRequest) Apply(cur NotifySettings) NotifySettings`. Omitted fields keep `cur`, and the hour is clamped. `Settings()` stays until Task 3 moves its caller.
  - Inbox item:
    - `NotificationReminderItem{Id string "id"; Date string "date"; ExpiresAt string "expiresAt"}` (`"2006-01-02 15:04:05"` UTC);
    - `GetNotificationListResult.Reminder *NotificationReminderItem "reminder"`.
- **Validation:** `reminderHour` outside `5..22` returns key `reminderHour` with `errs.CodeOutOfRange`.

- [ ] **Step 1: Failing tests:**
  - `TestNotifySettings_ReminderDefaultsOff`
  - `TestNotifySettings_ReminderHourClampedToRange`: from 9, to 20, hour 22 → 19.
  - `TestSetNotifySettings_ClampsHour`: from 9, to 12, hour 20 → stored `"11"`.
  - `TestUpdateNotificationSettingsRequest_ApplyKeepsOmitted`
  - `TestUpdateNotificationSettingsRequest_ValidateReminderHour`: 4 and 23 are rejected; 5 and 22 are valid.
- [ ] **Step 2: Run** `"$GO" test ./internal/model/` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `"$GO" test ./internal/model/ ./internal/notification/...` → PASS.
- [ ] **Step 5: Commit** `feat: daily reminder settings in the user options`

### Task 3: Facts from the user and transaction features

**Files:**
- Modify:
  - `internal/infra/storage/sqlc/query/{sqlite,pgsql}/{users.sql,transactions.sql}` and the generated gen
  - `internal/user/repo/{repo.go,sqlite.go,pgsql.go}`
  - `internal/user/notify.go`
  - `internal/transaction/repo/{repo.go,adapters.go}`
  - `internal/notification/{ports.go,settings.go,fakes_test.go}`
  - `internal/server/{glue_notification_user.go,glue_notification_facts.go}`
  - `internal/model/notification_dto.go` (delete `Settings()`)
- Test:
  - `internal/user/repo/owners_test.go`
  - `internal/transaction/repo/repo_integration_test.go`
  - `internal/user/notify_test.go`
  - `internal/server/glue_notification_user_test.go`

**Interfaces:**
- **`notification.UserFacts`:**
  - `UpdateNotifySettings(ctx, userID vo.Id, apply func(model.NotifySettings) model.NotifySettings) error` — `apply` runs on the stored settings under the user row lock. `Service.UpdateSettings` passes `req.Apply`.
  - `WriteAccess(ctx, userID vo.Id, now time.Time) (bool, error)` — active and `EffectiveAccessLevel(now) == AccessLevelFull`.
  - `HasWritableAccount(ctx, userID vo.Id) (bool, error)` — owns a live account, or holds an accepted admin/user grant on one; accounts in hidden folders count.
  - `ReminderUsers(ctx) ([]vo.Id, error)` — active users with `notify_reminder = '1'`.
- **`notification.TransactionFacts`:** `LoggedBetween(ctx, userID vo.Id, from, until time.Time) (bool, error)`. Callers pass UTC instants.
- **User repo:**
  - `ListActiveIDsWithReminder` (SQL `ListActiveUserIDsWithReminderOn :many`)
  - `HasWritableAccount` (SQL `UserHasWritableAccount :one`, the EXISTS pair of `ListActiveUserIDsWithWritableAccounts`)
- **Transaction repo:** `ExistsCreatedBetweenForUser(ctx, userID vo.Id, from, until time.Time) (bool, error)`, with SQL `ExistsTransactionCreatedForUser :one`:
```sql
SELECT EXISTS (SELECT 1 FROM transactions t WHERE t.user_id = sqlc.arg(user_id) AND t.created_at >= sqlc.arg(from_at) AND t.created_at < sqlc.arg(until_at))
    OR EXISTS (SELECT 1 FROM transactions t JOIN accounts a ON a.id = t.account_id OR a.id = t.account_recipient_id
               WHERE a.user_id = sqlc.arg(user_id) AND t.created_at >= sqlc.arg(from_at) AND t.created_at < sqlc.arg(until_at));
```

- [ ] **Step 1: Failing tests:**
  - `TestUserRepo_ListActiveIDsWithReminder`
  - `TestUserRepo_HasWritableAccount`: owner → true; accepted user-role grant → true; read-only grant → false; deleted accounts only → false.
  - `TestTransactionRepo_ExistsCreatedBetweenForUser`:
    - a row authored by the user → true;
    - a partner's row on an owned account → true;
    - a partner's transfer into an owned account → true;
    - a row at `until` → false;
    - a partner's row on the partner's own account → false.
  - `TestNotifySettings_UpdateApplyUnderLock`
  - `TestNotificationUsers_WriteAccess`: readonly → false; inactive → false.
- [ ] **Step 2: Run** `"$GO" test ./internal/user/... ./internal/transaction/repo/ ./internal/server/ -run 'Reminder|Writable|CreatedBetween|WriteAccess|ApplyUnderLock'` → FAIL.
- [ ] **Step 3: Implement**, regenerate sqlc, and wire the glue.
- [ ] **Step 4: Run** the same tests plus `"$GO" build ./... && "$GO" test ./internal/notification/...` → PASS.
- [ ] **Step 5: Commit** `feat: reminder facts from users and transactions`

### Task 4: Kind-handler seam, low balance moved unchanged

**Files:**
- Create: `internal/notification/kind.go`, `internal/notification/kind_low_balance.go`
- Modify: `internal/notification/{dispatch.go,usecase.go}`
- Test: `internal/notification/dispatch_test.go`

**Interfaces** (#580's names):
```go
type kindHandler interface {
	lifetime(n *model.Notification) (end time.Time, ok bool)
	snapshot(ctx context.Context, n *model.Notification, now time.Time) (any, error)
	prepare(ctx context.Context, p preparing) (verdict, error)
}
type preparing struct { n *model.Notification; dest *model.Destination; now, lifetime time.Time; snap any }
type verdict struct { action verdictAction; reason string; next time.Time; msg Message }
func sendMessage(Message) verdict; func skipDelivery(string) verdict; func waitUntil(time.Time) verdict
func (s *Service) handlerOf(n *model.Notification) kindHandler       // nil for an unknown kind
func (s *Service) lifetimeOf(n *model.Notification) (time.Time, bool) // used by hold, park and prepare
```
- `Service.kinds` is set in `NewService` to `{low_balance: lowBalanceKind{s}}`.
- `lowBalanceKind` is today's snapshot and the post-destination part of `prepare`, moved verbatim. Its lifetime is `ActivatedAt + deliveryLifetime`.
- **Unknown kind:** the delivery waits `unhandledRecheck = 15 * time.Minute` until `FirstSeenAt + deliveryLifetime`, then is skipped with error kind `"kind"`.

- [ ] **Step 1: Failing test** `TestPrepare_UnknownKindWaitsThenSkips`: kind `"other"` waits 15 minutes before its end, is skipped as `kind` after it, and nothing is sent.
- [ ] **Step 2: Run** `"$GO" test ./internal/notification/ -run UnknownKind` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `"$GO" test ./internal/notification/...` → PASS, with no edits to existing expectations.
- [ ] **Step 5: Commit** `refactor: notification dispatch per kind, low balance unchanged`

### Task 5: Reminder judgement and the 5-minute pass

**Files:**
- Create: `internal/notification/reminder.go`, `internal/notification/reminder_test.go`
- Modify: `internal/notification/{worker.go,worker_test.go,fakes_test.go}`

**Interfaces:**
```go
type reminderDay struct {
	loc        *time.Location
	date       string    // user-local Y-m-d
	start, end time.Time // this and the next real local midnight
	expires    time.Time // min(end, today's notify_to close)
}
func reminderDayOf(now time.Time, loc *time.Location, to int) reminderDay
func reminderTimeReached(s model.NotifySettings, local time.Time) bool
// judgeReminder: settings, location, time reached, then WriteAccess, HasWritableAccount,
// LoggedBetween(day.start.UTC(), day.end.UTC()); IsActive not-found → errRecipientGone.
func (s *Service) judgeReminder(ctx context.Context, userID vo.Id, now time.Time) (day reminderDay, ns model.NotifySettings, due bool, err error)
func (s *Service) ReminderUsersToCheck(ctx context.Context) ([]vo.Id, error) // ReminderUsers ∪ UsersWithOpenReminders
func (s *Service) RemindUser(ctx context.Context, userID vo.Id, now time.Time, fence func(context.Context) error) error
```
- **`RemindUser`** prefilters in a read snapshot, cheapest checks first:
  1. Settings and location.
  2. Open reminders from an earlier date, or today's reminder when the time is no longer reached, are marked for resolution.
  3. If the reminder time is reached and `!HasReminder(date)`, run the heavy checks.
- It opens the fenced write transaction only when something changes. In it, `ShareLockRecipient` runs first (false → return); resolves go through `ResolveReminder`, and a create is `InsertReminder{Kind: daily_reminder, State: active, DueAtKey: date, FirstSeenAt/ActivatedAt/UpdatedAt: now, ExpiresAt: &day.expires}` followed, if inserted, by `createDeliveries`.
- **Worker:** `reminderEvery = 5 * time.Minute`; `reminderLoop` starts in `hold` beside `reconcileLoop`, and `ErrLeaseLost` stops it.

- [ ] **Step 1: Failing tests:**
  - `TestReminderDayOf_HalfHourZone`: `Asia/Kolkata`, now `2026-12-09T18:40Z` → date `2026-12-10`, start `18:30Z`, end `2026-12-10T18:30Z`.
  - `TestReminderDayOf_ExpiresAtClose`
  - `TestReminderTimeReached`: 19:59 → false; 20:00 → true; hour 20 with `to` 20 → false.
  - `TestRemindUser_CreatesOnceAndDelivers`
  - `TestRemindUser_NothingWhenLogged`, `…WhenReadonly`, `…WhenNoWritableAccount`, `…WhenOff`
  - `TestRemindUser_SameSecondCommitCounts`: a transaction created within the same second as `now` counts.
  - `TestRemindUser_YesterdayCountsNot`: a transaction at 23:30 local yesterday does not count.
  - `TestRemindUser_NoWriteOutsideHours`: the fence is never called.
  - `TestRemindUser_NoWriteWhenTodaysExists`
  - `TestRemindUser_ResolvesWhenLoggedLaterAndNeverReactivates`
  - `TestRemindUser_ResolvesYesterdaysRow`
  - `TestWorker_RunsReminderPass`
- [ ] **Step 2: Run** `"$GO" test ./internal/notification/ -run 'Reminder|RemindUser'` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same → PASS.
- [ ] **Step 5: Commit** `feat: daily reminder pass every five minutes`

### Task 6: Reminder delivery and rendering

**Files:**
- Create: `internal/notification/kind_daily_reminder.go`
- Modify: `internal/notification/{message.go,push_payload.go,usecase.go}`, all 11 `locales/*.json`
- Test: `internal/notification/{message_test.go,push_payload_test.go,dispatch_test.go}`

**Interfaces:**
- `dailyReminderKind{s}` is registered in `Service.kinds`:
  - `lifetime(n)` = `*n.ExpiresAt`.
  - `snapshot` returns nil.
  - `prepare` runs inside the claim transaction with a fresh clock (`s.timeNow`):
    - state not `active` → `skipDelivery("resolved")`;
    - `judgeReminder`; if it fails, or the day's `date != n.DueAtKey` → `ResolveReminder`, then `skipDelivery("resolved")`;
    - `cutoff = minTime(*n.ExpiresAt, day.expires)`; `now >= cutoff` → `skipDelivery("expired")`;
    - push with `pushTTL(now, cutoff)` not ok → `skipDelivery("expired")`;
    - otherwise send `Message{Lifetime: cutoff, Deadline: cutoff}`.
- `func AddTransactionURL(appURL, src string) string` returns the origin of `ECONUMO_URL` plus `/?add=transaction&src=<src>`, keeping no path, userinfo, query or fragment. It returns `""` when no URL is set. `Service.addURL = AddTransactionURL(AppURL, "telegram")`.
- `RenderReminder(lang, addURL string) string` = title + `"\n"` + body, plus `"\n\n" + T("notifications.reminder.open", {url})` when the URL is set.
- `RenderReminderPush(lang string, id vo.Id, expires time.Time) PushContent` with `URL: "/?add=transaction&src=push"`.
- Locale keys: `notifications.reminder.{title,body,open}`, with `open` = "Add a transaction: {url}".

- [ ] **Step 1: Failing tests:**
  - `TestRenderReminder_WithAndWithoutURL`
  - `TestAddTransactionURL`: `https://app.example.test/base/` → `https://app.example.test/?add=transaction&src=telegram`; `""` → `""`.
  - `TestRenderReminderPush`
  - `TestDispatch_ReminderLoggedBetweenSnapshotAndClaim`: use the `e.onFence[2]` hook as in `kind_test.go` to commit a transaction there → nothing sent, the row `resolved`.
  - `TestDispatch_ReminderSwitchedOffBetweenSnapshotAndClaim`: same, but switch the reminder off.
  - `TestDispatch_ReminderShortenedWindow`: the row expires at 22:00 and the user moves `to` to 21 while still eligible → the push TTL ends at 21:00.
  - `TestDispatch_ReminderTelegramRetryAfterPastCutoff`: a `Retry-After` past the cutoff → `skipped` / `expired`.
- [ ] **Step 2: Run** `"$GO" test ./internal/notification/ -run 'Reminder|AddTransactionURL' && "$GO" test ./internal/test/i18ntest/` → FAIL.
- [ ] **Step 3: Implement**, and add the keys to all 11 catalogues.
- [ ] **Step 4: Run** the same plus `"$GO" test ./internal/notification/...` → PASS.
- [ ] **Step 5: Commit** `feat: send the daily reminder by push and Telegram`

### Task 7: API fields, resolving on disqualifying changes, goldens

**Files:**
- Modify:
  - `internal/notification/{settings.go,list.go}`
  - `internal/notification/api/{settings.go,list.go}` (swag)
  - `internal/test/apiparity/catalogue_notification.go`, goldens, OpenAPI docs
- Test: `internal/notification/{settings_test.go,list_test.go}`

**Interfaces:**
- **`GetSettings`** fills `Reminder`. `Paused` is `"readonly"` when `!WriteAccess`, otherwise `"noAccount"` when `!HasWritableAccount`, otherwise `""`.
- **`UpdateSettings`**, after the settings write, calls `s.settleReminder(ctx, userID, now)`. That runs `judgeReminder` and resolves today's open reminder when it no longer qualifies, through `ResolveReminder` in its own transaction.
- **`List`** adds `res.Reminder` from `s.listReminder` inside the read snapshot. It is nil when:
  - the Inbox switch is off;
  - there is no open reminder for today;
  - the reminder is not due — in that case `List` calls `settleReminder` after the snapshot closes, so the row is resolved.

  The item carries `expiresAt = ExpiresAt` (UTC).
- **Swagger:** the `reminder` fields, with `reminder` / `reminderHour` optional (omitted = kept; the hour is clamped).

- [ ] **Step 1: Failing tests:**
  - `TestGetSettings_ReminderPausedReadonly`, `…NoAccount`
  - `TestUpdateSettings_OmittedReminderKept`
  - `TestUpdateSettings_RangeNarrowMovesHour`
  - `TestUpdateSettings_SwitchOffResolvesAndSkipsDeliveries`: with two destinations, both are skipped.
  - `TestList_HourMovedLaterResolves`: move the hour later, read the list (reminder null), move the hour back → still null, and the row is `resolved`.
  - `TestList_ReminderSeparateFromItems`
  - `TestList_ReminderHiddenWhenInboxOff`
- [ ] **Step 2: Run** `"$GO" test ./internal/notification/... -run 'Reminder|Omitted|RangeNarrow|HourMoved|SwitchOff'` → FAIL.
- [ ] **Step 3: Implement.** Add apiparity scenarios:
  - `get-notification-list-reminder`: seed an opted-in user with a writable account, timezone `UTC`, `notify_to` 23 and hour 5, plus an active reminder whose `due_at_key` comes from the parity clock's date. Before regenerating, assert the response's `reminder.id` equals the seeded id and that `items` is empty.
  - `update-settings-reminder-on`
  - `update-settings-reminder-hour-clamped`
  - `err:update-settings-reminder-hour-range`
- [ ] **Step 4:** `make swagger && UPDATE_GOLDEN=1 "$GO" test ./internal/test/apiparity/`, then inspect the diff: only `reminder` fields are added.
- [ ] **Step 5: Run** `"$GO" test ./internal/notification/... ./internal/test/apiparity/` → PASS.
- [ ] **Step 6: Commit** `feat: reminder fields on notification settings and list`

### Task 8: Settings → Notifications

**Files:**
- Modify:
  - `web/src/api/dto/notification.ts`
  - `web/src/features/notifications/{queries.ts,NotificationsPage.tsx}`
  - `web/src/lib/metrics.ts`
  - locales
- Test: `web/src/features/notifications/{NotificationsPage.test.tsx,queries.test.tsx}`

**Interfaces:**
- **DTO:**
  - `NotificationReminderDto {enabled; hour; paused: '' | 'readonly' | 'noAccount'}`
  - `NotificationSettingsDto.reminder?` (older cached shapes lack it)
  - `UpdateNotificationSettingsDto.reminder?` and `reminderHour?`
  - `NotificationListDto.reminder?: {id, date, expiresAt} | null`
- **`queries.ts`:**
  - `toBody` never includes the reminder fields.
  - `useUpdateNotificationSettings` accepts an optional reminder part, which `save({reminder})` / `save({reminderHour})` send.
  - Range edits send no reminder fields; the server clamps the hour, and `withBody` applies the server's answer.
  - Export `clampReminderHour(hour, from, to)` for the optimistic view.
- **Page:** below Low balance:
  - `Switch id="notify-reminder"`, label `notifications.settings.reminder` "Daily reminder", hint `…reminder_hint` "Only on days with no new transactions".
  - While it is on, `OptionSelect id="notify-reminder-hour"` (`…reminder_hour` "Remind me after"), offering hours from `from` to `to-1`.
  - Paused lines: `…reminder_paused_readonly`, `…reminder_paused_no_account`.
  - `…reminder_no_channel` "Choose where to receive reminders below." shows when the Inbox is off, Telegram is not connected and there is no active push device.
  - Every control is `disabled={!online}`.
- **METRICS:**
  - `NOTIFICATION_REMINDER_ON: 'appNotificationReminderOn'`, with `source: 'settings' | 'onboarding'`;
  - `NOTIFICATION_REMINDER_OFF: 'appNotificationReminderOff'`;
  - `NOTIFICATION_REMINDER_HOUR: 'appNotificationReminderHourChanged'`.

- [ ] **Step 1: Failing tests:**
  - turning the switch on sends `{…range, lowBalance, inbox, reminder: true}` and fires the ON event;
  - an Inbox toggle sends no `reminder` or `reminderHour` (a stale tab cannot re-enable it);
  - the picker offers 9..19 for a 9-20 range;
  - changing `to` shows the hour clamped from the server's answer;
  - the paused `noAccount` line shows;
  - offline disables the controls.
- [ ] **Step 2: Run** `pnpm vitest run src/features/notifications/NotificationsPage.test.tsx src/features/notifications/queries.test.tsx` → FAIL.
- [ ] **Step 3: Implement**, with keys in all 11 catalogues.
- [ ] **Step 4: Run** the same, plus `pnpm vitest run src/lib/metrics-coverage.test.ts src/lib/offline-coverage.test.ts` and `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: daily reminder switch and hour in notification settings`

### Task 9: Inbox reminder card

**Files:**
- Create: `web/src/features/inbox/{ReminderSection.tsx,ReminderSection.test.tsx}`
- Modify:
  - `web/src/api/notification.ts` (`getNotificationList` keeps `reminder ?? null`)
  - `web/src/features/notifications/queries.ts` (`toNotificationList` keeps `reminder`, defaulting to `null` for old cached shapes; the dismiss cache update also nulls a matching `reminder`)
  - `web/src/features/inbox/{useInbox.ts,InboxPage.tsx}`
  - `web/src/features/pendingWrites/sender.ts`
  - `web/src/lib/metrics.ts`
  - locales
- Test: `web/src/features/inbox/useInbox.test.tsx`, `web/src/features/notifications/queries.test.tsx`

**Interfaces:**
- **`Inbox.reminder: {id, date, expiresAt} | null`:** shown only while `Date.now() < parseUtcDateTime(expiresAt)` and no `tx-create` op is waiting.
  - `useInbox` sets a timer to re-render at `expiresAt` and re-checks on `visibilitychange`.
  - `count` adds 1 for it.
- **`InboxPage`:** the first section is `inbox.sections.today`, holding `ReminderSection`:
  - a card titled `inbox.reminder.title`;
  - primary `inbox.reminder.add`, which navigates to the shared `/?add=transaction&src=inbox` link (Task 10);
  - ghost `inbox.reminder.dismiss`, using `useDismissNotification`, disabled offline.
- **`confirmChange`:** on `tx-create`, including a replayed save, null `reminder` in the cached list, then invalidate `queryKeys.notifications`.
- **METRICS:** `NOTIFICATION_REMINDER_OPEN: 'appNotificationReminderOpened'`, with `source: 'inbox' | 'push' | 'telegram'`; fired by Task 10's hook.

- [ ] **Step 1: Failing tests:**
  - **Real query, mocked HTTP:** a response with `reminder` reaches the card and the badge.
  - **Old cached shape:** a cached list without `reminder` reads as `null`.
  - **Dismiss** clears the card and the badge.
  - **Transaction save:** a confirmed `tx-create` clears them; cancelling the form keeps them.
  - **Pending write:** the card hides while a `tx-create` waits.
  - **Midnight:** an Inbox left open across `expiresAt`, with fake timers and offline, hides the card.
- [ ] **Step 2: Run** `pnpm vitest run src/features/inbox/ src/features/notifications/queries.test.tsx` → FAIL.
- [ ] **Step 3: Implement**, with keys in all 11 catalogues.
- [ ] **Step 4: Run** the same, plus the metrics and offline coverage tests and `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: daily reminder card in the Inbox`

### Task 10: Deep link to the transaction form

**Files:**
- Create: `web/src/features/transactions/{useAddTransactionLink.ts,useAddTransactionLink.test.tsx}`
- Modify:
  - `web/src/app/layouts/ApplicationLayout.tsx`
  - `web/src/features/authserver/postLoginRedirect.ts`
  - `web/src/api/client.ts`
  - `web/src/app/RequireAuth.test.tsx`

**Interfaces:**
- **Landing route:** one supported route, `/?add=transaction&src=<push|telegram|inbox>`, used by all three sources.
- **`postLoginRedirect.ts`:** also remembers exactly those three URLs and nothing else.
- **`useAddTransactionLink(): void`**, called in `ApplicationLayout`:
  1. On seeing `add=transaction`, it calls `rememberPostLoginRedirect(link)` at once.
  2. It then waits for a fresh, token-bound success: a `fetchQuery` of the user with `staleTime: 0`, tagged with the token it was sent with. A success served from the persisted cache does not count.
  3. It calls `openTransactionModal({})` once, fires `NOTIFICATION_REMINDER_OPEN {source: src}`, calls `clearPostLoginRedirect()`, and strips `add` / `src` with `replace`.
- **`client.ts`:** before `navigateTo('/login?reason=expired')`, it calls `rememberPostLoginRedirect(location.pathname + location.search)` (only allowlisted URLs stick).

- [ ] **Step 1: Failing tests:**
  - **Expired token, populated cache:** a stored but expired token, a populated persisted cache and a delayed 401 at `/?add=transaction&src=push` → login → sign-in assigns the link → the modal opens once.
  - **Allowlist:** an unknown `src` is not remembered.
  - **App lock:** locked → no modal; unlock → it opens once.
  - **Re-render** does not reopen the modal.
- [ ] **Step 2: Run** `pnpm vitest run src/features/transactions/useAddTransactionLink.test.tsx src/app/RequireAuth.test.tsx` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same plus `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: reminder links open the transaction form after sign-in and unlock`

### Task 11: Part 1 docs (end of PR 1)

**Files:** `docs/regression-test-plan.md` (12b), `CLAUDE.md` (Low balance notifications paragraph)

- [ ] **Step 1: Regression plan, 12b items** (📱 where relevant):
  - Settings: the switch, hour picker and clamping, plus the paused states.
  - Inbox: the Today card — add, dismiss, cleared on save, hidden at midnight.
  - Push and Telegram tap: opens the form when signed out, expired or locked.
  - Telegram with and without `ECONUMO_URL`.
  - Nothing is sent on a day with a transaction, including an Apple Wallet tap.
  - Nothing outside the notification hours, and nothing for readonly users.
- [ ] **Step 2: CLAUDE.md**, in the notifications paragraph:
  - the `daily_reminder` kind and its options;
  - the 5-minute pass;
  - the cutoff rule;
  - 7-day retention;
  - the shape CHECK.
- [ ] **Step 3:** `make go-lint` → OK.
- [ ] **Step 4: Commit** `docs: daily reminder in the regression plan and CLAUDE.md`. The coordinator cuts `feature/daily-reminder` here.

---

## Part 2: onboarding (PR 2, stacked on PR 1)

### Task 12: Server: step key, enforced hand-off, turn-on route, per-import accounts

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
  - `internal/onboarding/service_test.go`

**Interfaces:**
- **Option format:**
  - `onboardingSteps` gains `"notifications"`.
  - `Validate` accepts `~notifications` (the `~` prefix only for `handoffSteps = {"notifications": true}`), with one entry per key.
- **`keepServerSteps`:**
  - `serverSteps` gains `"notifications"`.
  - The marker is merged with answers taking precedence: a stored answer (`notifications` or `!notifications`) drops an incoming `~notifications`, and a stored `~notifications` survives a `next` that has no entry for the step.
  - `MarkOnboardingStep` drops `"~"+step`.
- **`complete-onboarding`** takes an optional body `CompleteOnboardingRequest{SkipHandoff bool "skipHandoff"}`. Use `endpoint.Handle`; if it refuses an empty body, decode optionally in a hand-written handler, since older clients send none.
  - Under the lock, when `~notifications` is pending and `!SkipHandoff`, it refuses with `CodeOnboardingHandoffPending` (`user.onboarding_handoff_pending`, message "Finish setting up on your phone, or skip it.").
  - With `SkipHandoff`, it completes in the same transaction.
- **`turn-on-reminder`:**
  - `UserSteps.TurnOnReminder(ctx, userID vo.Id) error`, implemented in user as `UpdateNotifySettings` with `Reminder = true`.
  - `onboarding.Service.TurnOnReminder(ctx, userID, model.OnboardingTurnOnReminderRequest) (*model.OnboardingTurnOnReminderResult, error)`: in one transaction, `begin(StepNotifications)`. Only when the step is open (not done, skipped, completed or absent) does it call `Users.TurnOnReminder` and then `finish`; otherwise it returns the locked user and changes nothing. A replay under a fresh key therefore never changes consent.
  - Route `POST /api/v1/onboarding/turn-on-reminder`.
- **`finish-import`:**
  - `OnboardingFinishImportRequest{AccountIds []string "accountIds"}` — UUIDs, at most 100.
  - Each call checks that every id is the caller's own live account outside a hidden folder (invalid ones fail validation with key `accountIds`). When onboarding is in progress and `DefaultBudget` is writable, it adds exactly those ids via `AddAccount`.
  - Creating the budget and `startReview` stay first-call only.
  - A read-only budget adds nothing and the call still succeeds.

- [ ] **Step 1: Failing tests:**
  - `TestUpdateOnboardingRequest_HandoffMarker`
  - `TestSetOnboardingProgress_AnswerBeatsLateMarker`: stored `!notifications`, then `next` `categories,~notifications` → `categories,!notifications`.
  - `TestSetOnboardingProgress_KeepsMarker`
  - `TestMarkOnboardingStep_DropsHandoffMarker`
  - `TestCompleteOnboarding_RefusedWhileHandoffPending`, `…SkipHandoffCompletes`
  - `TestTurnOnReminder_OpenStepSwitchesOnAndMarks`
  - `TestTurnOnReminder_SkippedStepChangesNothing`: `!notifications` with the reminder off → it stays off.
  - `TestTurnOnReminder_CompletedChangesNothing`
  - `TestFinishImport_OnlyThisImportsAccounts`: an unrelated visible account stays outside the budget across two imports and a replay.
  - `TestFinishImport_ForeignOrHiddenIdRejected`
  - `TestFinishImport_ReadOnlyBudgetAddsNothing`
- [ ] **Step 2: Run** `"$GO" test ./internal/model/ ./internal/onboarding/ ./internal/user/... -run 'Handoff|Marker|TurnOnReminder|FinishImport|CompleteOnboarding'` → FAIL.
- [ ] **Step 3: Implement.** Add i18n for the error code to all catalogues, plus these apiparity scenarios:
  - `turn-on-reminder`
  - `turn-on-reminder-skipped-step`
  - `err:turn-on-reminder-readonly`
  - `err:complete-onboarding-handoff-pending`
  - `complete-onboarding-skip-handoff`
  - `finish-import-account-ids`
  - `err:finish-import-foreign-id`

  Then run `make swagger && UPDATE_GOLDEN=1 "$GO" test ./internal/test/apiparity/` and inspect.
- [ ] **Step 4: Run** `"$GO" test ./internal/model/ ./internal/onboarding/... ./internal/user/... ./internal/test/apiparity/ ./internal/test/i18ntest/` → PASS.
- [ ] **Step 5: Commit** `feat: onboarding notifications step on the server`

### Task 13: Client plumbing for the step (no list change yet)

**Files:**
- Create: `web/src/features/onboarding/{useNotificationsStep.ts,turnOnReminder.ts}`
- Modify:
  - `web/src/features/onboarding/{onboardingProgress.ts,draft.ts}`
  - `web/src/api/onboarding.ts`, `web/src/api/user.ts` (`completeOnboarding(opts?: {skipHandoff?: boolean})`)
  - `web/src/features/user/queries.ts` (`useCompleteOnboarding` passes it)
  - `web/src/lib/platform.ts`
  - `web/src/features/install/{installPrompt.ts,InstallSteps.tsx,useInstallStepsContent.ts}`
  - `web/src/features/notifications/push/useThisDevice.ts`
- Test: `onboardingProgress.test.ts`, `useNotificationsStep.test.tsx` (new), `web/src/features/install/installPrompt.test.ts`

**Interfaces:**
- **Step keys and draft:** `Day0Step` adds `'notifications'`. `StoredStepKey` adds `'notifications'` (keeping `'import'`).
- **`onboardingProgress.ts`:**
  - `HANDOFF_MARKER = '~notifications'`
  - `handoffPending(option): boolean`
  - `withStepState` drops `~key` too
  - `writeHandoffMarker(queryClient): Promise<boolean>` — awaited, and resolves false on a failed save instead of swallowing it
- **`lib/platform.ts`:** `isAndroid()`, `isPhone()` (iPhone, or Android with `Mobile`).
- **Install modes:** `InstructionMode` adds `'android_chrome'` (menu ⋮ → Install app / Add to Home screen). `installMode()` returns it for Android Chromium without a pending prompt. iOS steps gain an "Open as Web App" line (`install.steps.ios_open_web_app`).
- **`useNotificationsStep(): { status: 'pending' | 'shown' | 'hidden' | 'error'; screen: 'install' | 'turnOn'; reminderOn; pushOnHere; hour; paused; retry }`:**
  - Eligibility is `isPhone() && !isDesktop()`, the settings' webpush channel `available` with a `publicKey`, and not (`reminderOn && pushOnHere`).
  - Screen 2 requires `isStandalone()` plus a token-bound `fetchPushChannel` and `workerSupportsPush()`.
  - Lookups are bounded at `NOTIFICATIONS_STEP_WAIT_MS = 5000`, then `error` (Try again / Continue).
- **`turnOnReminderStep(queryClient): Promise<void>`:** `sendStep(…, 'notifications', key => turnOnOnboardingReminder({idempotencyKey: key}))`, then `writeUser`, then invalidate notification settings, then track `NOTIFICATION_REMINDER_ON {source: 'onboarding'}` when the returned option shows the step done.
- **`useThisDevice().turnOn`** returns `Promise<TurnOnResult | null>`.

- [ ] **Step 1: Failing tests:**
  - `withStepState('categories,~notifications', 'notifications', 'done')` → `categories,notifications`
  - `handoffPending`
  - `writeHandoffMarker` resolves false on a 500
  - `useNotificationsStep`: desktop → `hidden`; Android phone with push → `shown/install`; standalone with a worker handshake failure → `error` after 5 s; an iPad → `hidden`
  - `installMode()` on Android Chrome without a prompt → `android_chrome`
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/onboardingProgress.test.ts src/features/onboarding/useNotificationsStep.test.tsx src/features/install/installPrompt.test.ts` → FAIL.
- [ ] **Step 3: Implement**, with install keys in all 11 catalogues.
- [ ] **Step 4: Run** the same plus `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: onboarding notifications step plumbing`

### Task 14: NotificationsStep component

**Files:**
- Create: `web/src/features/onboarding/{NotificationsStep.tsx,NotificationsStep.test.tsx}`
- Modify: `web/src/features/install/InstallPopup.tsx` (unchanged API; the step calls `markInstallPopupShown`), `web/src/lib/metrics.ts`, locales

**Interfaces:** `NotificationsStep(props: StepBodyProps)`, using `useNotificationsStep`. It is rendered by nothing until Task 15; tests render it directly.
- **Screen 1, install (not standalone):** `writeHandoffMarker` runs on first show, with an error line and Try again if it fails.
  - Heading `onboarding.notifications_step.install_heading` "Install Econumo"; `…install_text`.
  - iPhone: `<InstallSteps mode="ios" />` and `…ios_continue`.
  - Android: primary `…install` "Install app" when the mode is `prompt`, otherwise `<InstallSteps mode={mode} />` and Done.
  - Always shows `…already_installed`.
  - Done never marks the step done.
  - Skip (ghost) calls `markInstallPopupShown()` and `onSkip`.
  - Done, Skip and Try again are disabled offline.
- **Screen 2, turn on:**
  - Heading `…reminder_heading`; `…reminder_text` with `{time}` = `formatHour(hour)`; `…consent`; `…no_account` when paused.
  - The primary button depends on state:
    - push already on → `…turn_on`, which saves only;
    - reminder on but this phone has no push → `…notify_phone`;
    - otherwise `…turn_on`, which calls `Notification.requestPermission()` inside the click, then awaits `turnOn`.
  - Outcomes:
    - `on` → `turnOnReminderStep`, then `onDone`;
    - `denied` → `…blocked`, with `…continue` (= skip) and `…how_to_allow`;
    - `dismissed` → `…try_again`;
    - `failed` → `…try_again` + `…continue`;
    - a failed save offers `…try_again`, which retries only the save.
  - Disabled offline.
- **METRICS:**
  - `ONBOARDING_INSTALL_SHOWN: 'appOnboardingInstallShown'`;
  - `ONBOARDING_REMINDER_SHOWN: 'appOnboardingReminderShown'`;
  - `ONBOARDING_PUSH_PERMISSION: 'appOnboardingPushPermission'` (`result`);
  - install events through `useInstallApp().start('onboarding')`.

- [ ] **Step 1: Failing tests:**
  - **First show (iPhone browser):** `~notifications` is written on show, before any Done (an iPhone that never comes back to Safari is covered), and the iOS steps include "Open as Web App".
  - **Android Chrome** without a prompt shows the menu steps.
  - **Standalone turn-on:** it waits for a delayed enrolment, then posts `turn-on-reminder` once and calls `onDone`.
  - **Permission outcomes:** denied → Continue skips; dismissed → Try again.
  - **Failed save:** Try again re-posts without re-enrolling.
  - **Push already on:** the tap posts only the save.
  - **Skip** marks the popup as shown.
  - **Offline** disables Done, Skip and Try again.
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/NotificationsStep.test.tsx` → FAIL.
- [ ] **Step 3: Implement**, with keys in all 11 catalogues.
- [ ] **Step 4: Run** the same plus `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: onboarding notifications step screens`

### Task 15: Step list, hand-off and completion rules

**Files:**
- Modify: `web/src/features/onboarding/{useOnboardingSteps.ts,OnboardingPage.tsx,ConnectStep.tsx}`
- Delete: `web/src/features/onboarding/{ImportStep.tsx,ImportStep.test.tsx,InstallStep.tsx,InstallStep.test.tsx,homeScreen.ts}`
- Test: `web/src/features/onboarding/{useOnboardingSteps.test.tsx,OnboardingPage.test.tsx,Stepper.test.tsx}` (Stepper fixtures drop `import`)

**Interfaces:**
- **Step list:** `OnboardingStepKey = 'categories' | 'accounts' | 'plan' | 'notifications' | 'connect'`.
  - `notifications` is listed only while `useNotificationsStep().status !== 'hidden'`, whatever its stored answer, so desktop never lists it.
  - `ready` waits while the status is `pending`.
  - `allResolved` is false while `handoffPending`.
- **`OnboardingPage`:**
  - Default `active` is `notifications` when `isStandalone()` and the hand-off is pending.
  - `answer()` does not complete while the hand-off is pending; desktop then shows `onboarding.notifications_step.waiting`.
  - `finish()` treats `user.onboarding_handoff_pending` as "not resolved", not as an error.
  - The header Complete setup calls `completeOnboarding({skipHandoff: true})`.
- **`ConnectStep`:** `onCompleteSetup(to, doneKey, {explicit})`.
  - The footer "Complete setup" passes `explicit: true`, which completes with `skipHandoff`.
  - The Apple Wallet and SimpleFIN links pass `explicit: false`: they mark `connect` done and navigate, and complete only when no hand-off is pending.
- **Removed keys:** `onboarding.import_step.*`, `onboarding.install_step.*`, `steps_nav.import` and `steps_nav.home_screen`, in all 11 catalogues once `rg` shows no use. Add `steps_nav.notifications` and `notifications_step.waiting`.

- [ ] **Step 1: Failing tests:**
  - **Step list:** desktop with a phone's `!notifications` lists no `notifications`; a phone with push lists it before `connect`.
  - **Auto-complete:** none before the step status settles; none on desktop with the marker pending, where the waiting line shows.
  - **With the marker pending:**
    - the header Complete setup posts `skipHandoff`;
    - the Connect footer posts `skipHandoff`;
    - the Apple Wallet link marks `connect` done, navigates, and does not complete;
    - the SimpleFIN link does the same.
  - **Stale tab:** a stale desktop auto-complete answered `onboarding_handoff_pending` shows the waiting line.
  - **Standalone** opens on `notifications`.
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/useOnboardingSteps.test.tsx src/features/onboarding/OnboardingPage.test.tsx src/features/onboarding/Stepper.test.tsx` → FAIL.
- [ ] **Step 3: Implement** and delete the old steps.
- [ ] **Step 4: Run** the same, plus `"$GO" test ./internal/test/i18ntest/` and `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: onboarding steps without import and home screen`

### Task 16: Import a file from Categories and Accounts

**Files:**
- Create: `web/src/features/onboarding/{ImportFileLink.tsx,ImportFileLink.test.tsx}`
- Modify:
  - `web/src/features/csvImport/{upload.ts,ImportWizard.tsx}`
  - `web/src/features/onboarding/{finishImport.ts,useDay0.ts,CategoriesStep.tsx,AccountsStep.tsx}`
  - `web/src/api/onboarding.ts`, `web/src/lib/metrics.ts`, locales
- Test: `web/src/features/onboarding/{finishImport.test.ts,OnboardingImport.test.tsx}`

**Interfaces:**
- **`ImportResult.createdAccountIds: string[]`:** the ids `ensureAccounts` created or recovered from a replay. A failed-chunk retry merges in what it creates.
- **`finishImportStep(queryClient, accountIds: string[]): Promise<boolean>`:** sends `{accountIds}`. It no longer returns early once `import` is done, but still returns early once onboarding is over.
- **Finalisation state in the wizard:** it holds one state per import, `'idle' | 'pending' | 'failed' | 'done'`. Every path that landed rows runs it: `imported > 0`, `unconfirmed > 0`, or a successful failed-chunk retry. Its error is surfaced through a new `onFinalize?(state, retry)` prop instead of being swallowed. The prop is optional: Settings → Data keeps today's behaviour.
- **`ImportFileLink({ onImportResult })`:**
  - a text button `onboarding.import_file.link` "Import a file" (`min-h-11`);
  - it opens `ImportWizard`;
  - while finalisation is `pending` or `failed`, it shows the error and `onboarding.import_file.retry` "Retry setup", which re-runs finalisation only, and blocks a new upload until finalisation is `done`;
  - it fires `ONBOARDING_IMPORT_OPEN: 'appOnboardingImportOpen'` with `step`;
  - placement: under the intro text on phones, beside the heading on desktop.

- [ ] **Step 1: Failing tests:**
  - **Both steps:** the link shows, and finishing sends `accountIds` equal to the created ids.
  - **Lost response:** a replay-only result (`unconfirmed > 0`, `imported 0`) still finalises.
  - **Retry path:** a chunk retry that succeeds, then a failed finalisation, shows Retry setup; the link stays blocked until it succeeds.
  - **Second import** (from Accounts) sends only its own ids.
  - **Form state:** typed rows on Categories survive an import.
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/ImportFileLink.test.tsx src/features/onboarding/finishImport.test.ts src/features/onboarding/OnboardingImport.test.tsx` → FAIL.
- [ ] **Step 3: Implement**, with keys in all 11 catalogues.
- [ ] **Step 4: Run** the same plus `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: import a file from the Categories and Accounts steps`

### Task 17: Typed account meets imported account

**Files:**
- Create: `web/src/features/onboarding/{mergeImported.ts,mergeImported.test.ts}`
- Modify: `web/src/features/onboarding/{draft.ts,AccountsStep.tsx}`, locales
- Test: `web/src/features/onboarding/AccountsStep.test.tsx`

**Interfaces:**
- **`AccountRow` gains `edited?: { balance?: true; currency?: true; icon?: true }`.** It is set only by the user's own input handlers and kept in the draft. Defaults such as the prefilled `currencyId`, the Cash row and suggestions never set it. The Cash filter keeps a row with any `edited` flag.
- **Merge function:**
```ts
export interface AccountConflict { importedBalance?: string; typedCurrencyId?: Id; importedCurrencyId?: Id }
export interface ImportedMerge {
  rows: AccountRow[]; balanceEdits: Record<Id, string>; iconEdits: Record<Id, string>; conflicts: Record<Id, AccountConflict>
}
export function mergeImportedAccounts(rows: AccountRow[], imported: ExistingAccount[]): ImportedMerge
```
- **Matching:** `imported` holds only the accounts whose ids are in this import's `createdAccountIds` (Task 16). An unsaved row merges into the first imported account with the same trimmed, case-insensitive name.
- **What carries over:** only fields flagged in `edited`.
  - **Balance:** the typed balance wins, and the imported balance is noted when it differs.
  - **Currency:** when it differs, there is a conflict and no pick.
  - **Icon:** the picked icon goes to `iconEdits`.
- **Saving:** Save is disabled while any currency conflict is unanswered (`onboarding.accounts.merge_currency` "Which currency is right?", two chips; choosing sets `picked` and never converts). The balance note reads `onboarding.accounts.merge_balance` ("Imported balance: {amount}").

- [ ] **Step 1: Failing tests:**
  - **Unit tests** (`mergeImported.test.ts`):
    - a prefilled currency without `edited` → no conflict;
    - an edited balance of 100 against an imported 80 → an edit of 100 plus a note of 80;
    - an edited currency of EUR against USD → a conflict;
    - an edited icon → it appears in `iconEdits`;
    - a non-imported account never merges;
    - two typed rows against one account → the second stays a row.
  - **Component test** (`AccountsStep.test.tsx`): after an import creates "Cash", the submitted `save-accounts` body has no new Cash, and the revision for the imported Cash carries the typed balance, the chosen currency and the picked icon. Save stays disabled until the currency is chosen.
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/mergeImported.test.ts src/features/onboarding/AccountsStep.test.tsx` → FAIL.
- [ ] **Step 3: Implement**, with keys in all 11 catalogues.
- [ ] **Step 4: Run** the same plus `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: an imported account takes over the typed row of the same name`

### Task 18: Part 2 docs

**Files:** `docs/regression-test-plan.md`, `CLAUDE.md`

- [ ] **Step 1: Regression plan, section 3.**
  - Remove: the Import and Add to home screen step items.
  - Add Import a file on Categories and Accounts:
    - only this import's accounts join the budget;
    - Retry setup;
    - the typed vs imported merge.
  - Add the phone-only notifications step:
    - iPhone Safari → install → the installed app resumes on screen 2 after sign-in;
    - the Android prompt and menu paths;
    - permission denied and dismissed;
    - push already on, and the reminder already on.
  - Add the desktop rules:
    - desktop never lists the step;
    - it waits on a pending hand-off until Complete setup;
    - a stale tab gets refused.
  - Add: no install popup after a skip.
  - Mark phone items 📱.
- [ ] **Step 2: Regression plan, items outside section 3** that point at the removed Import step: the CSV wizard entry point and the PDF drop test now name Settings → Data and the Import a file link.
- [ ] **Step 3: CLAUDE.md.**
  - Onboarding paragraph:
    - the step list;
    - `import` kept server-side;
    - the `~notifications` marker and its enforcement;
    - `turn-on-reminder`;
    - `finish-import` `accountIds`.
  - CSV import paragraph: replace "Getting started's Import step" with the Import a file link.
- [ ] **Step 4:** `make go-lint && (cd web && pnpm lint)` → OK.
- [ ] **Step 5: Commit** `docs: onboarding notifications step in the regression plan and CLAUDE.md`

---

## After merge: rebasing PR #580

PR #580 (`feature/embedded-apps-notifications-table`) is rebased after this work. Its migration must move above `20261215000000`. It must drop what ours already adds:
- the nullable `account_id`, `payment_kind` and `payment_id`;
- `expires_at`;
- the partial `notifications_identity_uniq`.

It keeps only the app columns and indexes, and extends `notifications_kind_shape_check` with its `app` branch, keeping the `daily_reminder` branch. Its `kinds` map adds `dailyReminderKind`.

The iPhone sign-in after installing is expected; confirm it on a real iPhone and adjust `…ios_continue` only if it differs.

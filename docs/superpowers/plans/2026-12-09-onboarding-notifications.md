# Onboarding notifications and the daily reminder: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An opt-in daily reminder ("Anything to log today?") sent through the Inbox, web push and Telegram on days with nothing logged, and an onboarding without the Import and Add to home screen steps that gets phone users into the installed app with notifications on.

**Architecture:** The reminder is a second kind (`daily_reminder`) in the existing `notifications` table and worker: a migration makes the payment-shaped columns nullable and adds `expires_at`; a small kind-handler seam (named like PR #580's) splits dispatch per kind so low balance stays byte-identical; a 5-minute reminder pass creates and resolves rows; Inbox gets an additive `reminder` field. Onboarding drops two client steps, adds a phone-only `notifications` step whose install hand-off is a `~notifications` marker in the onboarding option, and one narrow route that turns the reminder on and answers the step.

**Tech Stack:** Go (net/http, sqlc on SQLite + PostgreSQL), React 19 + TanStack Query + Zustand, vitest.

**Spec:** `docs/superpowers/specs/2026-12-09-onboarding-notifications-design.md` (the "UX review round N" sections override earlier text).

## Global Constraints

- One branch, one PR; Part 1 (Tasks 1-11) is committed before Part 2 (Tasks 12-17).
- `notify_reminder` absent = **off** for every user (Dmitry). Nobody gets a reminder without switching it on.
- `notify_reminder_hour` default **20**; valid hours are `[notify_from, notify_to - 1]`; every write clamps the hour into that range (first enable and range edits included).
- Reminder fires only when: switch on, user active, effective access not `readonly`, at least one writable live account, local hour ≥ reminder hour, local hour inside `[from, to)`, and no transaction created (by `created_at`, between the two real local midnights) that the user authored or that sits on an account the user owns (either side).
- At most one reminder per user per local date; created `active` at once (no 4-minute wait); never reactivated once resolved or dismissed.
- Delivery cutoff = earlier of the local `notify_to` close and local midnight, on every channel (push TTL, Telegram retry lifetime). The service worker does NOT drop an expired reminder push (iOS needs a visible notification).
- Copy (en): push/Telegram title "Anything to log today?", body "You haven't added any spending today. It takes a minute."; Inbox card "Anything to log today?", buttons "Add transaction", "Dismiss for today". Channel-neutral outside each channel's own row.
- Reminders are NOT in `get-notification-list.items`; they come in a separate additive `reminder` field (at most one, today's).
- Low-balance behaviour and its goldens/texts stay byte-identical.
- Onboarding steps: `categories`, `accounts`, `plan`, `notifications` (conditional), `connect`. The server keeps accepting `import` / `!import` and `finish-import`.
- The `notifications` step appears only on a phone (iPhone or Android phone; not iPad, not desktop, not the desktop app), when the server offers push with a public key, this browser passes the push support check, and not (reminder on AND this device enrolled). Screen 2 only in the installed app (standalone).
- Migration version **20261215000000** on both engines (main is at `20261214000000`; the embedded-apps stack holds `20261210`-`20261213`).
- CLAUDE.md rules: 11 locale catalogues carry every key; every new action fires a `METRICS` key; write controls read `useOnline`; regression plan updated; goldens regenerated with `UPDATE_GOLDEN=1`, never hand-edited; `.sql` files ASCII-only; comments only for the why.
- Local runs only: package-level `go test`, single vitest files, `pnpm exec tsc -b`. Full suites run in CI.

Shell shorthands used below: `GO="GOTOOLCHAIN=go1.27.1 /usr/local/go/bin/go"`, `SQLC=~/go/bin/sqlc`, web commands run in `web/`.

## Review Focus

1. **A low-balance reconcile touching a reminder row.** `apply`/`decide` resolve any active row they did not project; an active reminder must survive `ReconcileUser`. Pinned in Task 4.
2. **A user in UTC+5:30 or UTC-10 near midnight.** "Today" must be the two real local midnights, not `localDay`'s UTC-typed labels; a transaction created at 23:30 local yesterday must not count. Pinned in Task 5.
3. **Narrowing hours after enabling** (`to` 21 with hour 20, then `to` 20). The hour moves to 19 in the same save; a stored out-of-range hour never fires. Pinned in Tasks 2 and 8.
4. **A second onboarding import** (Categories first, then Accounts). Its visible new accounts join the writable onboarding budget; no second budget, no second AI review. Pinned in Task 12.
5. **A push tap with an expired session or app lock on.** `/?add=transaction` must survive `/login?reason=expired` and the lock screen and open the form once. Pinned in Task 10.

---

## Part 1: the daily reminder

### Task 0: Rebase onto main

**Files:** none.

- [ ] **Step 1:** `git fetch origin && git rebase origin/main` (the branch carries only spec commits; main has migration `20261214000000`).
- [ ] **Step 2:** `ls internal/infra/storage/migrations/sqlite | tail -1` prints `20261214000000.sql`. If a newer one exists, use the next free `2026121X000000` everywhere this plan says `20261215000000`.
- [ ] **Step 3:** `git show origin/main:internal/infra/storage/migrations/sqlite/` lists no `20261212000000.sql` (PR #580). If #580 has merged, Task 1 becomes: no new column work, add `'daily_reminder'` to `notifications_kind_shape_check` (reminder shape: account/payment columns NULL, `expires_at` NOT NULL, app columns NULL) through #580's rebuild pattern, keep its indexes, add `notifications_reminder_uniq`; and Task 4 reuses #580's `kind.go` instead of creating it.

### Task 1: Migration, queries, repository

**Files:**
- Create: `internal/infra/storage/migrations/sqlite/20261215000000.sql`, `internal/infra/storage/migrations/pgsql/20261215000000.sql`, `internal/infra/storage/migrations/migration_20261215_test.go`, `internal/infra/storage/migrations/migration_20261215_pgsql_test.go`
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/notifications.sql`, regenerated `internal/infra/storage/sqlc/gen/{sqlite,pgsql}/*`, `internal/notification/repo/{repo.go,sqlite.go,pgsql.go}`, `internal/notification/repository.go`, `internal/model/notification.go`
- Test: `internal/notification/repo/repo_integration_test.go`

**Interfaces:**
- Produces (model): `const NotificationKindDailyReminder NotificationKind = "daily_reminder"`; `Notification.ExpiresAt *time.Time`. NULL `account_id`/`payment_id` hydrate as zero `vo.Id`, NULL `payment_kind` as `""`; zero values write NULL.
- Produces (`notification.Repository`), renaming and adding:
  - `ListLowBalance(ctx, userID vo.Id, states ...model.NotificationState) ([]*model.Notification, error)` (was `ListForUser`, now `kind = 'low_balance'` only)
  - `UsersWithOpenLowBalance(ctx) ([]vo.Id, error)` (was `UsersWithOpenRows`)
  - `Dismiss(ctx, id vo.Id, now time.Time) error` (state-only UPDATE, any kind; not-found when gone)
  - `InsertReminder(ctx, n *model.Notification) (inserted bool, err error)`
  - `HasReminder(ctx, userID vo.Id, date string) (bool, error)` (any state)
  - `OpenReminders(ctx, userID vo.Id) ([]*model.Notification, error)` (state `active`)
  - `UsersWithOpenReminders(ctx) ([]vo.Id, error)`
  - `ResolveReminder(ctx, id vo.Id, now time.Time) (bool, error)` (only while `active`)
  - `Purge` also deletes reminder deliveries, then reminder rows, with `first_seen_at < now - 7 days` (`reminderRetention = 7 * 24 * time.Hour`).

- [ ] **Step 1: Write the failing migration tests**

`TestMigration20261215_RebuildKeepsRowsAndDeliveries` (sqlite, `PRAGMA foreign_keys = ON` like `migration_20261209_test.go`): seed one low-balance row and one delivery at `20261214000000`, migrate up, assert both rows equal before/after, `PRAGMA foreign_key_check` empty, and inserting a row with NULL `account_id`, NULL `payment_kind`, NULL `payment_id`, kind `daily_reminder` succeeds. `TestMigration20261215_ReminderUnique`: a second `daily_reminder` row with the same `(user_id, due_at_key)` fails; a `low_balance` row with the same `due_at_key` does not. Same pair in `_pgsql_test.go`.

- [ ] **Step 2: Run** `$GO test ./internal/infra/storage/migrations/ -run 20261215` → FAIL (no migration).

- [ ] **Step 3: Write the migrations**

SQLite: rebuild per `20261031000012.sql` (`PRAGMA foreign_keys = OFF` … `ON`): `notifications_new` with the 20261207 columns, except `account_id TEXT DEFAULT NULL`, `payment_kind TEXT DEFAULT NULL`, `payment_id TEXT DEFAULT NULL`, plus `expires_at DATETIME DEFAULT NULL` last; same FKs and state CHECK; copy, drop, rename; then:
```sql
CREATE UNIQUE INDEX notifications_identity_uniq ON notifications (user_id, payment_kind, payment_id, due_at_key) WHERE kind = 'low_balance';
CREATE UNIQUE INDEX notifications_reminder_uniq ON notifications (user_id, due_at_key) WHERE kind = 'daily_reminder';
CREATE INDEX notifications_user_state_idx ON notifications (user_id, state);
CREATE INDEX notifications_payment_idx ON notifications (payment_kind, payment_id);
```
PostgreSQL: `ALTER COLUMN … DROP NOT NULL` on the three columns, `ADD COLUMN expires_at TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL`, drop and recreate `notifications_identity_uniq` as partial, create `notifications_reminder_uniq`. A one-line header comment says why (rebuild: SQLite cannot drop NOT NULL).

- [ ] **Step 4: Queries** in both `notifications.sql` (ASCII only): add `expires_at` to every SELECT/INSERT/UPDATE column list; add `AND kind = 'low_balance'` to the renamed `ListLowBalanceNotificationsByUser`, `ListLowBalanceNotificationsByUserStates`, `ListUserIDsWithOpenLowBalance`; new `DismissNotification :execrows`, `InsertDailyReminder :execrows` (`ON CONFLICT (user_id, due_at_key) WHERE kind = 'daily_reminder' DO NOTHING`), `CountDailyRemindersForDate :one`, `ListOpenDailyReminders :many`, `ListUserIDsWithOpenDailyReminders :many`, `ResolveDailyReminder :execrows` (`WHERE id = ? AND kind = 'daily_reminder' AND state = 'active'`), `DeleteOldDailyReminderDeliveries :exec`, `DeleteOldDailyReminders :exec`. Run `$SQLC generate -f internal/infra/storage/sqlc/sqlc.yaml`.

- [ ] **Step 5: Repository**: implement the Interfaces above in `repo.go` + both adapters; update `querier`; `Purge` runs the two reminder deletes (deliveries first) inside its transaction. Callers of the renamed methods (`reconcile.go`, `list.go`) switch names in this task; `list.go`'s `Dismiss` calls `repo.Dismiss`.

- [ ] **Step 6: Tests** `TestReconcile_LeavesActiveReminderAlone` in `internal/notification/reconcile_test.go` (fake repo holds an active `daily_reminder` row; `ReconcileUser` with low balance off leaves it `active`, no write on it), and repo tests in `repo_integration_test.go`: `TestRepo_InsertReminderOncePerDate` (second insert returns `inserted=false`), `TestRepo_ListLowBalanceSkipsReminders`, `TestRepo_ResolveReminderOnlyActive`, `TestRepo_PurgeDropsRemindersAfterSevenDays` (6-day-old kept, 8-day-old and its delivery gone), `TestRepo_ReminderNullsRoundTrip` (Get returns zero AccountID/PaymentID, `""` PaymentKind, the ExpiresAt).

- [ ] **Step 7: Run** `$GO test ./internal/infra/storage/migrations/ ./internal/notification/... ./internal/test/wipetest/ ./internal/test/wipeguard/ ./internal/test/revisionguard/` → PASS.

- [ ] **Step 8: Commit** `feat: notifications table takes a daily reminder kind`

### Task 2: Model: settings, options, DTOs

**Files:**
- Modify: `internal/model/notification.go`, `internal/model/notification_dto.go`, `internal/model/user.go`
- Test: `internal/model/user_test.go`, `internal/model/notification_dto_test.go` (create if absent)

**Interfaces:**
- Produces:
  - `NotifyReminderHourDef = 20`; `NotifySettings{LowBalance, Inbox bool; From, To int; Reminder bool; ReminderHour int}`; `DefaultNotifySettings()` adds `Reminder: false, ReminderHour: 20`.
  - `func ClampReminderHour(hour, from, to int) int` → `min(max(hour, from), to-1)`.
  - `OptionNotifyReminder = "notify_reminder"`, `OptionNotifyReminderHour = "notify_reminder_hour"`.
  - `User.NotifySettings()` reads `Reminder` (only `"1"` is on) and `ReminderHour` (`intOptionInRange(…, NotifyFromMin, NotifyToMax-1, 20)`), then clamps it into the range it returns. `SetNotifySettings` writes both, hour clamped.
  - `type NotificationReminder struct { Enabled bool \`json:"enabled"\`; Hour int \`json:"hour"\`; Paused string \`json:"paused"\` }`, `ReminderPausedReadonly = "readonly"`, `ReminderPausedNoAccount = "noAccount"`; `NotificationSettings.Reminder NotificationReminder \`json:"reminder"\``.
  - `UpdateNotificationSettingsRequest` gains `Reminder *bool \`json:"reminder,omitempty"\``, `ReminderHour *int \`json:"reminderHour,omitempty"\``; `Settings()` is replaced by `func (r UpdateNotificationSettingsRequest) Apply(cur NotifySettings) NotifySettings` (omitted fields keep `cur`, hour clamped).
  - `type NotificationReminderItem struct { Id string \`json:"id"\`; Date string \`json:"date"\` }`; `GetNotificationListResult.Reminder *NotificationReminderItem \`json:"reminder"\``.

- [ ] **Step 1: Failing tests**
  - `TestNotifySettings_ReminderDefaultsOff`: user without options → `Reminder == false`, `ReminderHour == 20`.
  - `TestNotifySettings_ReminderHourClampedToRange`: options from 9, to 20, hour 22 → `ReminderHour == 19`.
  - `TestSetNotifySettings_ClampsHour`: Set `{From: 9, To: 12, Reminder: true, ReminderHour: 20}` → stored `notify_reminder_hour` `"11"`, `notify_reminder` `"1"`.
  - `TestUpdateNotificationSettingsRequest_ApplyKeepsOmitted`: cur `{Reminder: true, ReminderHour: 18}`, request without the fields → both kept; with `reminderHour: 21` and `to: 21` → 20.
  - `TestUpdateNotificationSettingsRequest_ValidateReminderHour`: `reminderHour: 4` and `23` → field error key `reminderHour`, code `errs.CodeOutOfRange`; `5`..`22` valid.
- [ ] **Step 2: Run** `$GO test ./internal/model/ -run 'Notify|Reminder'` → FAIL.
- [ ] **Step 3: Implement** the Interfaces.
- [ ] **Step 4: Run** the same → PASS.
- [ ] **Step 5: Commit** `feat: daily reminder settings in the user options`

### Task 3: Facts from the user and transaction features

**Files:**
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/users.sql`, `…/transactions.sql`, regenerated gen; `internal/user/repo/{repo.go,sqlite.go,pgsql.go}`, `internal/user/notify.go`, `internal/transaction/repo/repo.go` (+ `adapters.go`), `internal/notification/ports.go`, `internal/server/glue_notification_user.go`, `internal/server/glue_notification_facts.go`, `internal/notification/settings.go`
- Test: `internal/user/repo/owners_test.go`, `internal/transaction/repo/repo_integration_test.go`, `internal/server/glue_notification_user_test.go`, `internal/user/notify_test.go`

**Interfaces:**
- Produces (`notification.UserFacts`):
  - `UpdateNotifySettings(ctx, userID vo.Id, apply func(model.NotifySettings) model.NotifySettings) error` (was a value; `apply` runs under the user row lock)
  - `WriteAccess(ctx, userID vo.Id, now time.Time) (bool, error)` (active and `EffectiveAccessLevel(now) != readonly`)
  - `HasWritableAccount(ctx, userID vo.Id) (bool, error)` (owns a live account or holds an accepted admin/user grant on one; hidden folders count)
  - `ReminderUsers(ctx) ([]vo.Id, error)` (active users with `notify_reminder = '1'`)
- Produces (`notification.TransactionFacts`): `LoggedBetween(ctx, userID vo.Id, from, until time.Time) (bool, error)`.
- Produces (user repo): `ListActiveIDsWithReminder(ctx) ([]vo.Id, error)`, `HasWritableAccount(ctx, id vo.Id) (bool, error)`; SQL `ListActiveUserIDsWithReminderOn :many`, `UserHasWritableAccount :one` (the EXISTS pair of `ListActiveUserIDsWithWritableAccounts`).
- Produces (transaction repo): `ExistsCreatedBetweenForUser(ctx, userID vo.Id, from, until time.Time) (bool, error)`; SQL `ExistsTransactionCreatedForUser :one`:
```sql
SELECT EXISTS (SELECT 1 FROM transactions t WHERE t.user_id = sqlc.arg(user_id) AND t.created_at >= sqlc.arg(from_at) AND t.created_at < sqlc.arg(until_at))
    OR EXISTS (SELECT 1 FROM transactions t JOIN accounts a ON a.id = t.account_id OR a.id = t.account_recipient_id
               WHERE a.user_id = sqlc.arg(user_id) AND t.created_at >= sqlc.arg(from_at) AND t.created_at < sqlc.arg(until_at));
```
- `user.Service.UpdateNotifySettings(ctx, userID, apply func(model.NotifySettings) model.NotifySettings) error` reads `u.NotifySettings()` inside `mutate`, writes `apply(cur)`.
- `notification.Service.UpdateSettings` calls `users.UpdateNotifySettings(ctx, userID, req.Apply)`.

- [ ] **Step 1: Failing tests**: `TestUserRepo_ListActiveIDsWithReminder` (on+active listed; off, absent and inactive not); `TestUserRepo_HasWritableAccount` (owner; accepted user-role grant; read-only grant false; only deleted accounts false); `TestTransactionRepo_ExistsCreatedBetweenForUser` (authored in window true; partner-authored on owned account true; partner-authored transfer INTO owned account true; created at `until` false; partner row on partner account false); `TestNotifySettings_UpdateApplyUnderLock` (apply receives the stored settings); `TestNotificationUsers_WriteAccess` (readonly → false, inactive → false).
- [ ] **Step 2: Run** `$GO test ./internal/user/... ./internal/transaction/repo/ ./internal/server/ -run 'Reminder|Writable|CreatedBetween|WriteAccess|UpdateApply'` → FAIL.
- [ ] **Step 3: Implement**, regenerate sqlc, wire glue (`NotificationUsers`, `NotificationTransactions`; add the repo methods to their glue interfaces).
- [ ] **Step 4: Run** the same → PASS; `$GO build ./...` OK.
- [ ] **Step 5: Commit** `feat: reminder facts from users and transactions`

### Task 4: Kind-handler seam, low balance moved unchanged

**Files:**
- Create: `internal/notification/kind.go`, `internal/notification/kind_low_balance.go`
- Modify: `internal/notification/dispatch.go`, `internal/notification/usecase.go`, `internal/notification/reconcile.go`
- Test: `internal/notification/reconcile_test.go`, `internal/notification/dispatch_test.go` (unchanged expectations)

**Interfaces** (names follow PR #580 so the later merge is mechanical):
```go
type kindHandler interface {
	lifetime(n *model.Notification) (end time.Time, ok bool)
	snapshot(ctx context.Context, n *model.Notification, now time.Time) (any, error)
	prepare(ctx context.Context, p preparing) (verdict, error)
}
type preparing struct { n *model.Notification; dest *model.Destination; now, lifetime time.Time; snap any }
type verdict struct { action verdictAction; reason string; next time.Time; msg Message }
func sendMessage(Message) verdict; func skipDelivery(reason string) verdict; func waitUntil(time.Time) verdict
func (s *Service) handlerOf(n *model.Notification) kindHandler       // nil for unknown kind
func (s *Service) lifetimeOf(n *model.Notification) (time.Time, bool) // used by hold, park, prepare
```
- `Service.kinds map[model.NotificationKind]kindHandler`, set in `NewService` to `{low_balance: lowBalanceKind{s}}`.
- `lowBalanceKind.lifetime` = `ActivatedAt + deliveryLifetime`; its `snapshot`/`prepare` are today's `readDispatchSnapshot` body and the part of `prepare` after the destination checks, moved verbatim. A row of an unknown kind is skipped with error kind `"kind"`.
- `ReconcileUser`/`apply`/`UsersToReconcile` use `ListLowBalance`/`UsersWithOpenLowBalance` only.

- [ ] **Step 1: Failing test** `TestPrepare_UnknownKindSkipped` in `dispatch_test.go`: a pending delivery of a row with kind `"other"` → delivery `skipped` with error kind `kind`, nothing sent.
- [ ] **Step 2: Run** `$GO test ./internal/notification/ -run UnknownKind` → FAIL.
- [ ] **Step 3: Implement** the seam; `prepare` keeps the shared checks (lock, gone, dismissed, `lifetimeOf`, destination, push session/expired/repair) then calls `h.prepare`.
- [ ] **Step 4: Run** `$GO test ./internal/notification/...` → PASS with no edits to existing expectations (the byte-identical guard).
- [ ] **Step 5: Commit** `refactor: notification dispatch per kind, low balance unchanged`

### Task 5: Reminder judgement and the 5-minute pass

**Files:**
- Create: `internal/notification/reminder.go`, `internal/notification/reminder_test.go`
- Modify: `internal/notification/worker.go`, `internal/notification/worker_test.go`, `internal/notification/fakes_test.go`

**Interfaces:**
```go
type reminderDay struct {
	loc        *time.Location
	date       string    // user-local Y-m-d
	start, end time.Time // the two real local midnights
	expires    time.Time // min(end, today's notify_to close)
}
func reminderDayOf(now time.Time, loc *time.Location, to int) reminderDay
// reminderTimeReached: s.Reminder, hour reached, hour and local time inside [From, To).
func reminderTimeReached(s model.NotifySettings, local time.Time) bool
// judgeReminder is the full check of a send and of an Inbox read.
func (s *Service) judgeReminder(ctx context.Context, userID vo.Id, now time.Time) (day reminderDay, ns model.NotifySettings, due bool, err error)
func (s *Service) ReminderUsersToCheck(ctx context.Context) ([]vo.Id, error) // ReminderUsers ∪ UsersWithOpenReminders
func (s *Service) RemindUser(ctx context.Context, userID vo.Id, now time.Time, fence func(context.Context) error) error
```
- `judgeReminder` order (cheap first): `IsActive` (not-found → `errRecipientGone`), settings, location, `reminderTimeReached`, `WriteAccess`, `HasWritableAccount`, `LoggedBetween(day.start, now)`.
- `LoggedBetween` is called with `day.start.UTC()` and `now.UTC()` (`created_at` is a zone-less column on both engines).
- `RemindUser`: reads in `WithReadSnapshot` (judge, `HasReminder(date)`, `OpenReminders`); then `WithTx`: `fence`, `ShareLockRecipient` (false → return nil), resolve each open reminder whose `DueAtKey != day.date`, or today's when `!due`; when `due` and none for today, `InsertReminder{ID: vo.NewId(), Kind: daily_reminder, State: active, DueAtKey: day.date, FirstSeenAt/ActivatedAt/UpdatedAt: now, ExpiresAt: &day.expires}` and, if inserted, `createDeliveries`.
- Worker: `reminderEvery = 5 * time.Minute`; `reminderLoop(ctx, lease, lost)` started in `hold` beside `reconcileLoop`; per user, `ErrLeaseLost` stops the loop like `reconcileAll`.

- [ ] **Step 1: Failing tests** (fake clock, fake facts):
  - `TestReminderDayOf_HalfHourZone`: `Asia/Kolkata`, now `2026-12-09T18:40Z` (00:10 local on the 10th) → date `2026-12-10`, start `2026-12-09T18:30Z`.
  - `TestReminderDayOf_ExpiresAtClose`: to 22 → expires at 22:00 local; to 23 → 23:00 local (before midnight).
  - `TestReminderTimeReached`: hour 20, local 19:59 false, 20:00 true; from 9 to 20 with hour 20 false.
  - `TestRemindUser_CreatesOnceAndDelivers`: due user with one Telegram destination → one active row, one pending delivery; second call → still one row.
  - `TestRemindUser_NothingWhenLogged` / `…WhenReadonly` / `…WhenNoWritableAccount` / `…WhenOff` → no row.
  - `TestRemindUser_YesterdayCountsNot`: transaction created 23:30 local yesterday → row created today.
  - `TestRemindUser_ResolvesWhenLoggedLater`: active row, then `LoggedBetween` true → row `resolved`; a later call creates nothing (never reactivated).
  - `TestRemindUser_ResolvesYesterdaysRow`: open row dated yesterday → resolved.
  - `TestWorker_RunsReminderPass`: worker with `reminderEvery` shortened in test → `RemindUser` called for listed users.
- [ ] **Step 2: Run** `$GO test ./internal/notification/ -run 'Reminder|RemindUser'` → FAIL.
- [ ] **Step 3: Implement** the Interfaces.
- [ ] **Step 4: Run** the same → PASS.
- [ ] **Step 5: Commit** `feat: daily reminder pass every five minutes`

### Task 6: Reminder delivery and rendering

**Files:**
- Create: `internal/notification/kind_daily_reminder.go`
- Modify: `internal/notification/message.go`, `internal/notification/push_payload.go`, `internal/notification/usecase.go`, all 11 `locales/*.json`
- Test: `internal/notification/message_test.go`, `internal/notification/push_payload_test.go`, `internal/notification/dispatch_test.go`

**Interfaces:**
- `dailyReminderKind{s *Service}` registered in `Service.kinds`.
  - `lifetime(n)` = `*n.ExpiresAt`, ok only when `ExpiresAt` and `ActivatedAt` are set.
  - `snapshot` = `reminderSnap{date string; due bool}` from `judgeReminder(now)`.
  - `prepare`: state not `active` → `skipDelivery("resolved")`; `snap.date != n.DueAtKey || !snap.due` → `ResolveReminder` then `skipDelivery("resolved")`; push with `pushTTL(now, lifetime)` not ok → `skipDelivery("expired")`; else `sendMessage(Message{Lifetime: lifetime, Deadline: lifetime, …})`.
- `func AddTransactionURL(appURL, src string) string`: like `InboxURL` but path `+"/"` and query `add=transaction&src=<src>`; `""` without `ECONUMO_URL`. `Service.addURL` = `AddTransactionURL(AppURL, "telegram")`.
- `func RenderReminder(lang, addURL string) string` = title + `"\n"` + body, plus `"\n\n" + T("notifications.reminder.open", {url})` when `addURL != ""`.
- `func RenderReminderPush(lang string, notificationID vo.Id, expires time.Time) PushContent{Tag: id, Title: T("notifications.reminder.title"), Body: T("notifications.reminder.body"), URL: "/?add=transaction&src=push", Expires: expires.Unix()}`.
- Locale keys (every catalogue): `notifications.reminder.title`, `notifications.reminder.body`, `notifications.reminder.open` (`"Add a transaction: {url}"`).

- [ ] **Step 1: Failing tests**: `TestRenderReminder_WithAndWithoutURL` (exact en text both ways), `TestAddTransactionURL` (`https://app.example.test/base/` → `https://app.example.test/base/?add=transaction&src=telegram`; `""` → `""`; userinfo dropped), `TestRenderReminderPush` (URL, tag, expires), `TestDispatch_ReminderSkippedAfterLogging` (pending delivery, logged now → delivery `skipped` `resolved`, row `resolved`), `TestDispatch_ReminderTelegramRetryStopsAtCutoff` (temporary failure 2 min before expiry → `skipped` `expired`), `TestDispatch_ReminderPushTTL` (TTL = seconds to expiry), `TestDispatch_ReminderSwitchedOffCancels`.
- [ ] **Step 2: Run** `$GO test ./internal/notification/ -run 'Reminder|AddTransactionURL'` and `$GO test ./internal/test/i18ntest/` → FAIL.
- [ ] **Step 3: Implement**, add the keys to all 11 catalogues (translated, register per locale).
- [ ] **Step 4: Run** the same plus `$GO test ./internal/notification/...` → PASS.
- [ ] **Step 5: Commit** `feat: send the daily reminder by push and Telegram`

### Task 7: API fields, Inbox field, goldens

**Files:**
- Modify: `internal/notification/settings.go`, `internal/notification/list.go`, `internal/notification/api/settings.go`, `internal/notification/api/list.go` (swag text), `internal/test/apiparity/catalogue_notification.go`, goldens under `internal/test/apiparity/testdata/golden/`, generated OpenAPI docs
- Test: `internal/notification/settings_test.go`, `internal/notification/list_test.go`, `internal/notification/api/settings_test.go`

**Interfaces:**
- `GetSettings` fills `Reminder{Enabled: ns.Reminder, Hour: ns.ReminderHour, Paused: …}`: `"readonly"` when `!WriteAccess`, else `"noAccount"` when `!HasWritableAccount`, else `""`.
- `List` adds `res.Reminder, err = s.listReminder(ctx, userID)` inside the same read snapshot, outside the low-balance gates: nil when the Inbox switch is off, when today's row is not `active`, or when `judgeReminder` says not due.
- Swagger: describe `reminder` on get-settings, `reminder`/`reminderHour` (optional; omitted keeps the saved choice; hour clamped into `[from, to-1]`) on update-settings, `reminder` (`{id, date}` or null) on get-notification-list.

- [ ] **Step 1: Failing tests**: `TestGetSettings_ReminderPausedReadonly`, `TestGetSettings_ReminderPausedNoAccount`, `TestUpdateSettings_OmittedReminderKept`, `TestUpdateSettings_RangeNarrowMovesHour` (hour 21, save `to: 21` → response hour 20), `TestList_ReminderFieldSeparateFromItems` (active reminder → `items` empty, `reminder.id` set), `TestList_ReminderHiddenWhenInboxOff`, `TestList_ReminderHiddenOnceLogged`.
- [ ] **Step 2: Run** `$GO test ./internal/notification/... -run 'Reminder|Omitted|RangeNarrow'` → FAIL.
- [ ] **Step 3: Implement**; add apiparity scenarios `update-settings-reminder-on`, `update-settings-reminder-hour-clamped`, `err:update-settings-reminder-hour-range`, `get-notification-list-reminder` (seed an active reminder row through `internal/test/fixture`).
- [ ] **Step 4: Regenerate** `make swagger` and `UPDATE_GOLDEN=1 $GO test ./internal/test/apiparity/`; inspect: only `reminder` fields added, low-balance bodies unchanged.
- [ ] **Step 5: Run** `$GO test ./internal/notification/... ./internal/test/apiparity/` → PASS.
- [ ] **Step 6: Commit** `feat: reminder fields on notification settings and list`

### Task 8: Settings → Notifications

**Files:**
- Modify: `web/src/api/dto/notification.ts`, `web/src/features/notifications/queries.ts`, `web/src/features/notifications/NotificationsPage.tsx`, `web/src/lib/metrics.ts`, all 11 `locales/*.json`
- Test: `web/src/features/notifications/NotificationsPage.test.tsx`, `web/src/features/notifications/queries.test.tsx`

**Interfaces:**
- DTO: `NotificationReminderDto { enabled: boolean; hour: number; paused: '' | 'readonly' | 'noAccount' }`; `NotificationSettingsDto.reminder?: NotificationReminderDto` (optional: a cached older shape); `UpdateNotificationSettingsDto.reminder?: boolean; reminderHour?: number`; `NotificationListDto.reminder?: { id: string; date: string } | null`.
- `queries.ts`: `export const NOTIFY_REMINDER_HOUR_DEF = 20`; `export function clampReminderHour(hour: number, from: number, to: number): number`; `toBody`/`withBody` carry `reminder`/`reminderHour` when present.
- Page: below Low balance, `Switch` `id="notify-reminder"` (label `notifications.settings.reminder` "Daily reminder", hint `notifications.settings.reminder_hint` "Only on days with no new transactions"); while on, `OptionSelect` `id="notify-reminder-hour"` (label `notifications.settings.reminder_hour` "Remind me after", options `from..to-1` via `formatHour`); paused line `notifications.settings.reminder_paused_readonly` / `_no_account`; when the switch is on and Inbox is off, no Telegram connected and no `active` push device: `notifications.settings.reminder_no_channel` "Choose where to receive reminders below." `save()` clamps `reminderHour` locally when `from`/`to` change. All controls `disabled={!online}`.
- METRICS: `NOTIFICATION_REMINDER_ON: 'appNotificationReminderOn'` (`source: 'settings' | 'onboarding'`), `NOTIFICATION_REMINDER_OFF: 'appNotificationReminderOff'` (`source: 'settings'`), `NOTIFICATION_REMINDER_HOUR: 'appNotificationReminderHourChanged'`, fired on mutation success.

- [ ] **Step 1: Failing tests**: switch hidden hour picker until on; toggling sends `{…, reminder: true, reminderHour: 20}` and fires `appNotificationReminderOn` with `source: 'settings'`; with range 9-20 the picker offers 9..19; changing `to` to 18 with hour 19 sends `reminderHour: 17`; paused `noAccount` shows its line; offline disables both controls.
- [ ] **Step 2: Run** `pnpm vitest run src/features/notifications/NotificationsPage.test.tsx src/features/notifications/queries.test.tsx` → FAIL.
- [ ] **Step 3: Implement**; add keys to all 11 catalogues.
- [ ] **Step 4: Run** the same, `pnpm vitest run src/lib/metrics-coverage.test.ts src/lib/offline-coverage.test.ts`, `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: daily reminder switch and hour in notification settings`

### Task 9: Inbox reminder card

**Files:**
- Create: `web/src/features/inbox/ReminderSection.tsx`, `web/src/features/inbox/ReminderSection.test.tsx`
- Modify: `web/src/features/inbox/useInbox.ts`, `web/src/features/inbox/InboxPage.tsx`, `web/src/features/pendingWrites/sender.ts`, `web/src/lib/metrics.ts`, locales
- Test: `web/src/features/inbox/useInbox.test.tsx`

**Interfaces:**
- `Inbox.reminder: { id: string; date: string } | null`: the list's `reminder` only when `isToday(date)` (`web/src/lib/datetime.ts`) and no `tx-create` op is waiting in pending writes. `count` adds 1 for it.
- `InboxPage`: first section, title `inbox.sections.today` "Today", `<ReminderSection id={…} />`: plain card `inbox.reminder.title`, primary `inbox.reminder.add` → `openTransactionModal({})` + `trackEvent(METRICS.NOTIFICATION_REMINDER_OPEN, { source: 'inbox' })`; trailing ghost `inbox.reminder.dismiss` → existing `useDismissNotification` (disabled offline).
- `confirmChange` in `sender.ts`: on `tx-create`, `invalidateQueries({ queryKey: queryKeys.notifications })`.
- METRICS: `NOTIFICATION_REMINDER_OPEN: 'appNotificationReminderOpened'` (`source: 'inbox' | 'push' | 'telegram'`).

- [ ] **Step 1: Failing tests**: `useInbox` counts a today reminder; hides one dated yesterday; hides it while a `tx-create` waits; `ReminderSection` Add opens the modal and fires the event; Dismiss posts `dismiss-notification` with the id; cancelling the modal keeps the card.
- [ ] **Step 2: Run** `pnpm vitest run src/features/inbox/` → FAIL.
- [ ] **Step 3: Implement**; keys in all 11 catalogues.
- [ ] **Step 4: Run** the same + metrics/offline coverage tests + `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: daily reminder card in the Inbox`

### Task 10: Deep link to the transaction form

**Files:**
- Create: `web/src/features/transactions/useAddTransactionLink.ts`, `web/src/features/transactions/useAddTransactionLink.test.tsx`
- Modify: `web/src/app/layouts/ApplicationLayout.tsx`, `web/src/features/authserver/postLoginRedirect.ts`, `web/src/api/client.ts`, `web/src/app/RequireAuth.test.tsx`

**Interfaces:**
- `useAddTransactionLink(): void` (called once in `ApplicationLayout`): when `searchParams.get('add') === 'transaction'`, it first `rememberPostLoginRedirect`s the full link, waits for `useUserData()` to succeed (a confirmed session), then calls `openTransactionModal({})` once, fires `NOTIFICATION_REMINDER_OPEN` with `source` = `src` when it is `push` or `telegram`, calls `clearPostLoginRedirect()`, and removes `add` and `src` with `setSearchParams(…, { replace: true })`. An expired token therefore leaves the link remembered when the 401 sends the user to `/login?reason=expired`.
- `postLoginRedirect.ts`: also remembers exactly `/?add=transaction`, `/?add=transaction&src=push`, `/?add=transaction&src=telegram` (exact match; anything else still refused).
- `client.ts`: before `navigateTo('/login?reason=expired')`, `rememberPostLoginRedirect(window.location.pathname + window.location.search)`.

- [ ] **Step 1: Failing tests**: the hook opens the modal once after the user query succeeds and clears the params (re-render does not reopen); flow test: stored but expired token at `/?add=transaction&src=push` → user query 401 → `/login?reason=expired` → sign-in assigns `/?add=transaction&src=push` → modal opens; `RequireAuth` without a token remembers `/?add=transaction&src=push` and refuses `/?add=transaction&src=evil`; with the app locked the modal does not open until unlock, then opens once.
- [ ] **Step 2: Run** `pnpm vitest run src/features/transactions/useAddTransactionLink.test.tsx src/app/RequireAuth.test.tsx` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same + `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: reminder links open the transaction form after sign-in and unlock`

### Task 11: Part 1 docs

**Files:** `docs/regression-test-plan.md` (section 12b), `CLAUDE.md` (Low balance notifications paragraph: second kind `daily_reminder`, options `notify_reminder`/`notify_reminder_hour`, 5-minute pass, 7-day retention, cutoff rule), `docs/webpush-setup.md` / `docs/telegram-setup.md` only if they list notification kinds.

- [ ] **Step 1:** Add 12b items: Settings switch + hour picker + clamping on range edit; paused states; Inbox "Today" card (add, dismiss, gone after saving, hidden next day); push tap → form (signed out, locked); Telegram text with and without `ECONUMO_URL`; no reminder on a day with a transaction (including an Apple Wallet tap); none outside hours; none for readonly. Mark phone items 📱.
- [ ] **Step 2:** `make go-lint` → OK.
- [ ] **Step 3: Commit** `docs: daily reminder in the regression plan and CLAUDE.md`

---

## Part 2: onboarding

### Task 12: Server: step key, hand-off marker, turn-on route, repeat imports

**Files:**
- Modify: `internal/model/user_dto.go`, `internal/model/user.go`, `internal/model/onboarding_dto.go`, `internal/user/notify.go`, `internal/onboarding/{ports.go,steps.go,review.go}`, `internal/onboarding/api/{handler.go,routes.go}`, `internal/test/apiparity/catalogue_onboarding.go`, goldens, OpenAPI docs
- Test: `internal/model/user_dto_onboarding_test.go`, `internal/model/user_test.go`, `internal/onboarding/service_test.go`, `internal/user/notify_test.go`

**Interfaces:**
- `onboardingSteps` gains `"notifications"`; `Validate` also accepts `~notifications` (the `~` prefix only for keys in `handoffSteps = {"notifications": true}`), one entry per key.
- `keepServerSteps`: `serverSteps` gains `"notifications"`; a stored `~notifications` is kept when `next` has no entry for `notifications`.
- `User.MarkOnboardingStep` also drops `"~"+step`.
- `const StepNotifications = "notifications"` in `internal/onboarding/steps.go`.
- `UserSteps.TurnOnReminder(ctx, userID vo.Id) error`; `user.Service.TurnOnReminder` = `UpdateNotifySettings` with `Reminder = true` (hour clamped by `SetNotifySettings`).
- `onboarding.Service.TurnOnReminder(ctx, userID vo.Id, req model.OnboardingTurnOnReminderRequest) (*model.OnboardingTurnOnReminderResult, error)`: one tx: `begin(StepNotifications)`, `Users.TurnOnReminder`, then `finish(StepNotifications)` when the step was open, else the locked user. `OnboardingTurnOnReminderRequest struct{}` (Validate nil), `OnboardingTurnOnReminderResult{ User CurrentUserResult \`json:"user"\` }`.
- Route `POST /api/v1/onboarding/turn-on-reminder` (`endpoint.Handle`, swag block).
- `FinishImport`: when onboarding is in progress (option set and not `completed`) and `DefaultBudget` finds a **writable** budget, every call (first or later) adds each `ownVisibleAccountIDs` account through `Budgets.AddAccount` (idempotent for members). Budget creation and `startReview` stay first-call only. A read-only budget adds nothing and the call still succeeds.

- [ ] **Step 1: Failing tests**:
  - `TestUpdateOnboardingRequest_HandoffMarker`: `categories,~notifications` valid; `~plan` invalid; `notifications,~notifications` invalid.
  - `TestSetOnboardingProgress_KeepsHandoffMarker`: stored `~notifications`, next `categories` → `categories,~notifications`; next `!notifications` → `!notifications`.
  - `TestMarkOnboardingStep_DropsHandoffMarker`.
  - `TestTurnOnReminder_MarksStepAndSwitchesOn` (option `categories,~notifications` → `categories,notifications`, `notify_reminder` `1`, hour 20 clamped to `to-1` when `to` is 20); `TestTurnOnReminder_StepDoneStillTurnsOn`.
  - `TestFinishImport_SecondImportAddsAccounts`: first call creates the budget; create another visible account; second call → account is a member, no second budget, review not restarted.
  - `TestFinishImport_ReadOnlyBudgetAddsNothing`.
  - `TestFinishImport_AfterCompletionAddsNothing`.
- [ ] **Step 2: Run** `$GO test ./internal/model/ ./internal/onboarding/ ./internal/user/ -run 'Handoff|TurnOnReminder|FinishImport'` → FAIL.
- [ ] **Step 3: Implement**; apiparity scenarios `turn-on-reminder`, `turn-on-reminder-replay-done`, `err:turn-on-reminder-readonly`, `finish-import-second-call`; `make swagger`; `UPDATE_GOLDEN=1 $GO test ./internal/test/apiparity/`; inspect.
- [ ] **Step 4: Run** `$GO test ./internal/model/ ./internal/onboarding/... ./internal/user/... ./internal/test/apiparity/` → PASS.
- [ ] **Step 5: Commit** `feat: onboarding notifications step on the server`

### Task 13: Step list, hand-off and completion rules

**Files:**
- Modify: `web/src/features/onboarding/{onboardingProgress.ts,useOnboardingSteps.ts,OnboardingPage.tsx,Stepper.tsx,draft.ts}`, `web/src/lib/platform.ts`
- Delete: `web/src/features/onboarding/{ImportStep.tsx,ImportStep.test.tsx,InstallStep.tsx,InstallStep.test.tsx,homeScreen.ts}`
- Create: `web/src/features/onboarding/useNotificationsStep.ts`
- Test: `web/src/features/onboarding/useOnboardingSteps.test.tsx`, `onboardingProgress.test.ts`, `OnboardingPage.test.tsx`

**Interfaces:**
- `OnboardingStepKey = 'categories' | 'accounts' | 'plan' | 'notifications' | 'connect'`; `StoredStepKey = OnboardingStepKey | 'import'`; `Day0Step` adds `'notifications'`.
- `onboardingProgress.ts`: `HANDOFF_MARKER = '~notifications'`; `handoffPending(option: string | null): boolean` (marker present, step unanswered); `withStepState` also drops `~key`; `writeHandoffMarker(queryClient): Promise<void>` (no-op once answered or marked).
- `lib/platform.ts`: `isAndroid(): boolean`, `isPhone(): boolean` (`isIPhone()` or Android UA with `Mobile`).
- `useNotificationsStep(): { status: 'pending' | 'shown' | 'hidden'; reminderOn: boolean; pushOnHere: boolean; hour: number }` — `hidden` unless `isPhone() && !isDesktop()`, the webpush channel is `available` with a `publicKey`, `pushSupport() !== 'unsupported'`, and not (`reminderOn && pushOnHere`); `pending` while settings load, at most `NOTIFICATIONS_STEP_WAIT_MS = 5000`, then `hidden` (also on error).
- `useOnboardingSteps`: keys `categories, accounts, plan, notifications (when shown or answered), connect`; `ready` also waits for `useNotificationsStep().status !== 'pending'`; `allResolved` is false while `handoffPending(option)`; returns `handoffPending`.
- `OnboardingPage`: default `active` is `notifications` when `isStandalone()` and the step is open and `handoffPending`, else the first open step; `answer()` does not `finish()` while `handoffPending`; with every listed step answered and the hand-off pending, the body shows `onboarding.notifications_step.waiting` ("Continue on your phone, or choose Complete setup."); only the header Complete setup (no `doneKey`) ends a pending hand-off: it writes `!notifications`, then completes. Connect's links and its finish button (`onCompleteSetup(to, 'connect')`) mark `connect` done and navigate to `to` without completing onboarding while the hand-off is pending (round 7). `STEP_BODIES` loses `import`/`home_screen`, gains `notifications: NotificationsStep` (Task 14).

- [ ] **Step 1: Failing tests**: desktop list is `categories, accounts, plan, connect`; a phone with push lists `notifications` before `connect`; no auto-complete before notification settings load; auto-complete after the bounded wait times out with the step hidden; marker pending blocks auto-complete on desktop and shows the waiting line; header Complete setup writes `!notifications` then completes; with the hand-off pending, Connect's Apple Wallet link marks `connect` done, navigates, and neither completes nor writes `!notifications`; standalone with the marker opens on `notifications` while `categories` is open; `withStepState('categories,~notifications', 'notifications', 'done')` → `categories,notifications`.
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/useOnboardingSteps.test.tsx src/features/onboarding/onboardingProgress.test.ts src/features/onboarding/OnboardingPage.test.tsx` → FAIL.
- [ ] **Step 3: Implement**; delete the two steps, `homeScreen.ts` and their tests; remove their locale keys (`onboarding.import_step.*`, `onboarding.install_step.*`, `onboarding.steps_nav.import`, `onboarding.steps_nav.home_screen`) from all 11 catalogues once `rg` shows no reference; add `onboarding.steps_nav.notifications`, `onboarding.notifications_step.waiting`.
- [ ] **Step 4: Run** the same + `$GO test ./internal/test/i18ntest/` + `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: onboarding steps without import and home screen`

### Task 14: The notifications step (two screens)

**Files:**
- Create: `web/src/features/onboarding/NotificationsStep.tsx`, `web/src/features/onboarding/NotificationsStep.test.tsx`, `web/src/features/onboarding/turnOnReminder.ts`
- Modify: `web/src/api/onboarding.ts`, `web/src/features/notifications/push/useThisDevice.ts`, `web/src/features/install/InstallPopup.tsx`, `web/src/lib/metrics.ts`, locales

**Interfaces:**
- API: `turnOnOnboardingReminder({ idempotencyKey }): Promise<{ user: CurrentUserDto }>` → `POST /api/v1/onboarding/turn-on-reminder`.
- `turnOnReminder.ts`: `turnOnReminderStep(queryClient: QueryClient): Promise<void>` via `sendStep(…, 'notifications', …)`, then `writeUser`, invalidate `queryKeys.notificationSettings`, `trackEvent(NOTIFICATION_REMINDER_ON, { source: 'onboarding' })`.
- `useThisDevice().turnOn` returns `Promise<TurnOnResult | null>` (`null` = not started); existing callers ignore it.
- Screen 1 (not standalone): heading `onboarding.notifications_step.install_heading` "Install Econumo"; text `…install_text` "Add the app, then choose whether to get a daily reminder."; iPhone: `<InstallSteps mode="ios" />` inline, `…ios_continue` ("Open the Econumo icon on your Home Screen to continue. If asked, sign in with the same account."), button `…done` "Done"; Android: primary `…install` "Install app" only when `useInstallApp().mode === 'prompt'`, otherwise `<InstallSteps mode={mode} />` + "Done"; always `…already_installed` ("Already installed? Open Econumo from your home screen to continue."); ghost Skip in `StepFooter`. Install accepted or Done → `writeHandoffMarker` (never marks done). `useInstallApp().start('onboarding')` keeps `install_app_open`/`install_app_accept` with `source: 'onboarding'`.
- Screen 2 (standalone): heading `…reminder_heading` "Get a daily reminder"; text `…reminder_text` ("On days with no new transactions, we'll remind you after {time} here and anywhere else you get Econumo notifications.", `{time}` = `formatHour(hour)`); `…consent` ("This phone will get your other Econumo notifications too, such as low-balance warnings."); `…no_account` when the settings say `paused: 'noAccount'`. Primary: `pushOnHere` → `…turn_on` saves only; `reminderOn && !pushOnHere` → `…notify_phone` "Notify this phone"; else `…turn_on` "Turn on daily reminder": `Notification.requestPermission()` inside the click, await `turnOn` result: `on` → `turnOnReminderStep` then `onDone()`; `denied` → `…blocked` "Notifications are blocked on this phone" with primary `…continue` (= `onSkip`) and secondary `…how_to_allow` (inline steps text `…how_to_allow_text`); `dismissed` → `…try_again`; `failed` → `…try_again` + `…continue`. A failed save shows `…try_again` that retries only `turnOnReminderStep`. Primary disabled offline.
- Skip on this step also calls `markInstallPopupShown()` (no post-onboarding popup on this device).
- METRICS: `ONBOARDING_INSTALL_SHOWN: 'appOnboardingInstallShown'`, `ONBOARDING_REMINDER_SHOWN: 'appOnboardingReminderShown'`, `ONBOARDING_PUSH_PERMISSION: 'appOnboardingPushPermission'` (`result: 'granted' | 'denied' | 'dismissed'`); `onboarding_step_done`/`_skip` come from `useOnboardingSteps`.

- [ ] **Step 1: Failing tests**: browser iPhone shows screen 1 with the iOS steps and the already-installed line; Done writes `~notifications` and leaves the step open; standalone shows screen 2 with `{time}` = 20 formatted; Turn on with permission granted and enrolment `on` posts `turn-on-reminder` once and calls `onDone`; enrolment resolving after a delay → the save waits for it; denied → blocked text + Continue skips; dismissed → Try again; save failure → Try again re-posts without re-enrolling; push already on → one tap posts only the save; Skip marks the install popup shown.
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/NotificationsStep.test.tsx` → FAIL.
- [ ] **Step 3: Implement**; keys in all 11 catalogues.
- [ ] **Step 4: Run** the same + metrics/offline coverage + `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: onboarding notifications step`

### Task 15: Import a file from Categories and Accounts

**Files:**
- Create: `web/src/features/onboarding/ImportFileLink.tsx`, `web/src/features/onboarding/ImportFileLink.test.tsx`
- Modify: `web/src/features/onboarding/{CategoriesStep.tsx,AccountsStep.tsx,finishImport.ts}`, `web/src/features/onboarding/OnboardingImport.test.tsx`, `web/src/features/onboarding/finishImport.test.ts`, locales, `web/src/lib/metrics.ts`

**Interfaces:**
- `ImportFileLink({ onImportResult }: { onImportResult?: StepBodyProps['onImportResult'] })`: text button `onboarding.import_file.link` "Import a file" (`min-h-11`, 44 px), opens `ImportWizard`; `onComplete` passes failures to `onImportResult` and calls `day0.finishImport()` when `imported > 0`; on `day0.error` shows the message and `onboarding.import_file.retry` "Retry setup" (calls `day0.finishImport()` only, never re-uploads); disabled while `day0.pending`. Fires `METRICS.ONBOARDING_IMPORT_OPEN: 'appOnboardingImportOpen'` with `step`.
- Placement: under the intro text on phones (`useIsCompact()`), beside the heading on desktop; "Save and continue" stays the primary. Both steps keep their form state (the wizard is a dialog over the mounted step).
- `finishImport.ts` `run()`: no longer returns early when `import` is already done; still returns false when onboarding is over.

- [ ] **Step 1: Failing tests**: the link renders on both steps; a finished import calls finish-import; a second import from Accounts after one from Categories calls finish-import again; a failed finish shows Retry setup and retrying does not reopen the wizard; typed rows on Categories survive an import; `finishImportStep` posts when `import` is already done.
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/ImportFileLink.test.tsx src/features/onboarding/finishImport.test.ts src/features/onboarding/OnboardingImport.test.tsx` → FAIL.
- [ ] **Step 3: Implement**; keys in all 11 catalogues.
- [ ] **Step 4: Run** the same + `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: import a file from the Categories and Accounts steps`

### Task 16: Typed account meets imported account

**Files:**
- Create: `web/src/features/onboarding/mergeImported.ts`, `web/src/features/onboarding/mergeImported.test.ts`
- Modify: `web/src/features/onboarding/AccountsStep.tsx`, locales
- Test: `web/src/features/onboarding/AccountsStep.test.tsx`

**Interfaces:**
```ts
export interface AccountConflict { importedBalance?: string; typedCurrencyId?: Id; importedCurrencyId?: Id }
export interface ImportedMerge {
  rows: AccountRow[]                       // typed rows left after merging
  balanceEdits: Record<Id, string>         // typed balances carried onto imported accounts
  conflicts: Record<Id, AccountConflict>
}
export function mergeImportedAccounts(rows: AccountRow[], existing: ExistingAccount[], known: ReadonlySet<Id>): ImportedMerge
```
- Rules: an unsaved row (no `accountId`) merges into the first account not in `known` whose trimmed name matches case-insensitively; the row disappears. Only changed fields travel: a non-empty `balance` becomes a balance edit (typed wins) and, when it differs from the imported balance, `conflicts[id].importedBalance`; a non-empty `currencyId` different from the account's sets `typedCurrencyId`/`importedCurrencyId` and no pick until the user answers. `currencyId: ''` and `balance: ''` never override. A picked icon goes to `iconEdits`.
- `AccountsStep` keeps `known` (ids at mount plus ids merged), runs the merge when `existing` gains ids, shows under the row `onboarding.accounts.merge_balance` ("Imported balance: {amount}") and, for a currency conflict, `onboarding.accounts.merge_currency` ("Which currency is right?") with the two currency chips; choosing sets `picked` (no conversion).

- [ ] **Step 1: Failing tests** (`mergeImported.test.ts`): "cash" typed matches imported "Cash"; untouched default currency and empty balance leave the import's; typed 100 vs imported 80 → edit 100 + conflict `importedBalance: '80'`; explicit EUR vs imported USD → conflict, no pick; accounts in `known` never merge; two typed rows, one account → the second stays a row. `AccountsStep.test.tsx`: after an import adds "Cash", one row shows with the typed balance and the imported-balance note; saving sends no new account named Cash.
- [ ] **Step 2: Run** `pnpm vitest run src/features/onboarding/mergeImported.test.ts src/features/onboarding/AccountsStep.test.tsx` → FAIL.
- [ ] **Step 3: Implement**; keys in all 11 catalogues.
- [ ] **Step 4: Run** the same + `pnpm exec tsc -b` → PASS.
- [ ] **Step 5: Commit** `feat: an imported account takes over the typed row of the same name`

### Task 17: Part 2 docs

**Files:** `docs/regression-test-plan.md` (section 3), `CLAUDE.md` (Onboarding paragraph: steps `categories`, `accounts`, `plan`, `notifications`, `connect`; `import` kept server-side; `~notifications` hand-off marker; `turn-on-reminder`; Import a file link).

- [ ] **Step 1:** Remove the Import and Add to home screen step items; add: Import a file on Categories and Accounts (second import joins the budget, Retry setup, typed vs imported merge), phone-only notifications step (iPhone Safari → install → installed app resumes on screen 2 after sign-in; Android prompt and menu paths; denied/dismissed; push already on; reminder already on), desktop never shows it and waits on a pending hand-off until Complete setup, no install popup after a skip. Mark 📱.
- [ ] **Step 2:** `make go-lint` and `pnpm lint` → OK.
- [ ] **Step 3: Commit** `docs: onboarding notifications step in the regression plan and CLAUDE.md`

---

## Notes for the executor

- PR #580 (`feature/embedded-apps-notifications-table`, migration `20261212000000`) rebuilds the same table with the same nullable columns and `expires_at`, plus app columns and a `kind` shape CHECK. Whichever lands second must: renumber nothing here (this migration is above it) but add `'daily_reminder'` to #580's CHECK, and fold `dailyReminderKind` into #580's `kinds` map. The seam in Task 4 uses #580's names for that reason.
- The iPhone sign-in after installing is expected (the installed app does not share Safari's storage); confirm on a real iPhone and adjust `…ios_continue` only if it differs.

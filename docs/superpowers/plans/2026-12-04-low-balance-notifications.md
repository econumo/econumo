# Low Balance Notifications Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Warn an account's owner, in the Inbox and on Telegram, when the account will not cover a payment due in the next N days.

**Architecture:** A new feature package `internal/notification` owns a pure projection, a reconciler (warning rows), a dispatcher (deliveries through a `Sender`), and the Telegram linking flow. One fenced worker lease in the database guards all background work, which runs only under `serve`. The SPA gets a Settings → Profile → Notifications page and an Inbox "Low balance" section that reads the server's rows.

**Tech Stack:** Go (stdlib `net/http`, sqlc, SQLite + PostgreSQL), React 19 + TanStack Query, vitest.

**Spec:** `docs/superpowers/specs/2026-12-04-low-balance-notifications-design.md` (read it in full; this plan does not repeat its behaviour rules, it says where each one lives and which test pins it).

## Global Constraints

- Every repo rule in `CLAUDE.md` applies. The ones this plan touches most:
  - features never import features (ports + `internal/server/glue_notification_*.go`);
  - the engine-adapter sqlc pattern (`internal/tag/repo` is the reference);
  - `.sql` files ASCII-only, with `;` at the end of the statement line, never on its own line;
  - every new i18n key in all 11 `locales/*.json`;
  - apiparity goldens are regenerated with `UPDATE_GOLDEN=1`, never hand-edited;
  - comments explain only the why.
- Migration version `20261205000000`, the same file name in `internal/infra/storage/migrations/{sqlite,pgsql}`.
- Money is `vo.Decimal` end to end; never `float64` arithmetic.
- Env var: `ECONUMO_NOTIFY_URL` (shoutrrr-style; only `telegram://<bot-token>@telegram`, token format `^[0-9]+:[A-Za-z0-9_-]+$`; `chats`, unknown parameters and other schemes refused). Malformed values fail boot with a value-free error.
- Defaults: rule on, look-ahead 3 days (range 1-14), notification hour 9 (range 5-21). The window `[hour:00, 22:00)` is in the owner's timezone (`users.timezone`, else UTC).
- Timing:
  - reconcile tick 5 min, dispatcher poll 5 s;
  - worker lease 2 min, renewed every 30 s;
  - candidate promotion needs at least 4 min after `first_seen_at`;
  - delivery lifetime 24 h from the first `activated_at`;
  - send deadline 15 s, claim 2 min;
  - link code 10 min, pairing 10 min, 6-digit challenge, 5 wrong tries;
  - backoff 1 m, 5 m, 15 m, then hourly;
  - stale offset 6 days;
  - name truncation 64 chars;
  - Telegram limit 4096 chars;
  - retention 90 days.
- Logs: ids and `err_type` only. Never chat ids, display names, tokens, codes, deep links, amounts or account names.
- Run Go with `GOTOOLCHAIN=go1.27.1 /usr/local/go/bin/go`. Run the frontend from `web/` with `pnpm`.
- Locally, run only the package tests you changed and `make go-lint`. The full suite runs in CI.

## Review Focus

1. **Account in another currency than the user's profile.** Amounts and needed are shown in the account's currency, never converted. Pinned in Task 3 (`TestProject_UsesAccountCurrencyLegs`) and Task 11 (the list item carries `currencyId`).
2. **Owner in a timezone far from UTC near midnight** (UTC-8 at 23:30, UTC+14 at 00:10). The window bounds and "entered in advance" use the owner's local date. Pinned in Task 3 (`TestProject_WindowBoundsInOwnerZone`) and Task 6 (`TestReconcile_OwnerZoneMidnight`).
3. **User with no notification options stored** (every existing user after the upgrade). Defaults apply and warnings are produced. Pinned in Task 5 (`TestSettings_DefaultsWhenAbsent`).
4. **Server without a bot token.** No Telegram calls, no worker poller, the settings page hides the Telegram row, and Inbox warnings still work. Pinned in Task 12 (`TestBuild_NoTokenNoPoller`) and Task 13 (`NotificationsPage hides Telegram when unavailable`).
5. **Deleted, archived-into-hidden-folder, or shared-away account with an active warning.** The row leaves the Inbox and no message is sent. Pinned in Task 6 (`TestReconcile_ResolvesIneligible`) and Task 11 (`TestList_OmitsMovedPayment`).

---

### Task 1: Config, secret hygiene, env docs

**Files:**
- Modify: `internal/config/config.go` (new field `Notify config.Notify{Provider, TelegramToken}` parsed from `ECONUMO_NOTIFY_URL` in `internal/config/notify.go`; the `ECONUMO_URL` error becomes value-free at :370)
- Modify: `cmd/econumo/main.go` (`loadDotEnv` warning value-free, around :143)
- Modify: `docs/full.env.example` (document `ECONUMO_NOTIFY_URL`: the telegram URL, BotFather, unset = Inbox only)
- Test: `internal/config/config_test.go`, `cmd/econumo/main_test.go` (create if absent)

**Interfaces:**
- Produces: `config.Config.Notify` (zero = no external channel; `Notify.Telegram()`).

- [ ] **Step 1: Write failing tests**
  - `TestLoad_TelegramToken`: valid `123:abc-_X` is stored. `abc` fails, and the error string does not contain `abc`. Unset gives `""`.
  - `TestLoad_AppURLErrorIsValueFree`: `ECONUMO_URL=ftp://user:SENTINELSECRET@x` fails, and the error does not contain `SENTINELSECRET`.
  - `TestLoadDotEnv_ParseErrorIsValueFree`: a temp `.env` with `ECONUMO_NOTIFY_URL="telegram://123:SENTINELSECRET@telegram` (unterminated quote). Capture `slog` output and assert it does not contain `SENTINELSECRET`.
- [ ] **Step 2: Run them and confirm they fail.** `go test ./internal/config/ ./cmd/econumo/ -run 'Telegram|ValueFree'`
- [ ] **Step 3: Implement.** Make the parse warning log only a static message plus `err_type`.
- [ ] **Step 4: Run the tests and confirm they pass.**
- [ ] **Step 5: Commit** `feat: ECONUMO_NOTIFY_URL config; value-free config errors`

### Task 2: Schema, sqlc queries, model types

**Files:**
- Create: `internal/infra/storage/migrations/{sqlite,pgsql}/20261205000000.sql`
- Create: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/notifications.sql`, `notification_destinations.sql`
- Regenerate: `sqlc generate` (config `internal/infra/storage/sqlc/sqlc.yaml`)
- Create: `internal/model/notification.go`, `internal/model/notification_dto.go`
- Test: `internal/infra/storage/migrations` existing parity tests (both engines keep the same version set)

**Tables (exact columns are in the spec's Data section):**
- `notifications`, `notification_deliveries`
- `notification_destinations`, `notification_verifications`, `notification_cursors` (provider-neutral; they replaced the
  first draft's `telegram_links`, `telegram_link_codes`, `telegram_pairings` and `telegram_bot_state`)
- `notification_worker_lease`, seeded with one row: `owner=''`, `generation=0`, `expires_at` in the past

Uniqueness on `notifications`: `(user_id, payment_kind, payment_id, due_at_key)`, where `due_at_key` is TEXT NOT NULL: `Y-m-d` for recurring, `''` for transactions. Use this instead of a nullable `due_at` in the key.

Datetimes follow the repo convention (`Y-m-d H:i:s` UTC text on SQLite). Ids are TEXT.

**Interfaces (`internal/model/notification.go`):**

```go
type NotificationKind string        // "low_balance"
type NotificationState string       // "candidate","active","resolved","dismissed"
type PaymentKind string             // "transaction","recurring"
type DeliveryStatus string          // "pending","sending","sent","unknown","failed","skipped"
type Notification struct {
    ID, UserID, AccountID vo.Id
    Kind NotificationKind; State NotificationState
    PaymentKind PaymentKind; PaymentID vo.Id; DueAtKey string
    PaymentDate *time.Time; Amount, Needed *vo.Decimal
    FirstSeenAt time.Time; ActivatedAt, ResolvedAt *time.Time; UpdatedAt time.Time
}
type Delivery struct {
    NotificationID vo.Id; DestinationID vo.Id; Provider string; Status DeliveryStatus
    Attempts int; NextAttemptAt time.Time; ClaimID string; ClaimUntil *time.Time
    ErrorKind string; SentAt *time.Time
}
type Destination struct { ID, UserID vo.Id; Provider, Address, SenderInstanceID, DisplayName string; Data DestinationData; ConnectedAt time.Time }
type Verification struct { ID, UserID vo.Id; Provider string; Stage VerificationStage; SecretHash, Address, SenderInstanceID, DisplayName string; Attempts int; Generation int64; ExpiresAt time.Time }
```

DTOs (`notification_dto.go`), JSON names exactly as the spec's API section:
- `NotificationSettings{LowBalance{Enabled bool; Days int; Hour int}; Telegram TelegramStatus}`
- `UpdateNotificationSettingsRequest{Enabled bool; Days int; Hour int}` with `Validate()` for days 1-14 and hour 5-21; the messages are catalogue-coded errors
- `CreateTelegramLinkResult{Url, ExpiresAt string}`
- `ConfirmTelegramLinkRequest{PairingId, Code string}`
- `CancelTelegramLinkRequest{PairingId string}`
- `NotificationListItem{Id, Kind, AccountId, AccountName, CurrencyId, PaymentKind, PaymentId, PaymentDate string; Name *string; Amount, Needed string}`
- `GetNotificationListResult{Items []NotificationListItem}`
- `DismissNotificationRequest{Id string}`

- [ ] **Step 1:** Write the migrations and queries (inserts, upserts, state transitions, claim conditional updates, lease acquire/renew with generation compare, purge).
- [ ] **Step 2:** `sqlc generate`. Confirm the build compiles: `go build ./...`
- [ ] **Step 3:** `go test ./internal/infra/storage/... ./internal/test/dbtest/...` passes, and the engines' version sets match.
- [ ] **Step 4: Commit** `feat: notification and telegram schema`

### Task 3: Pure projection

**Files:**
- Create: `internal/notification/projection.go`
- Test: `internal/notification/projection_test.go`

**Interfaces:**
- Produces:

```go
type ProjectedEvent struct {
    Date time.Time                 // calendar midnight, repo wall-clock convention
    Delta vo.Decimal               // signed, this account
    Payment bool                   // eligible to warn (entered in advance, or a non-overdue template)
    Kind model.PaymentKind; ID vo.Id; DueAtKey string
    SortKey string                 // real rows: account-side sort key; "" for templates
    Amount vo.Decimal              // positive amount leaving the account
}
type ProjectionInput struct {
    Opening vo.Decimal             // balance of rows dated < today
    Today time.Time; Until time.Time // [Today, Until) where Until = Today+N+1
    Real []RealTx                  // rows dated in [Today, Until) touching the account
    Templates []*model.RecurringTransaction
    AccountID vo.Id
}
type RealTx struct { ID vo.Id; Type model.TransactionType; AccountID vo.Id; RecipientID *vo.Id;
    Amount, AmountRecipient vo.Decimal; SpentAt, CreatedAt time.Time; SortKey, RecipientSortKey string }
type Uncovered struct { Kind model.PaymentKind; ID vo.Id; DueAtKey string; Date time.Time; Amount, Needed vo.Decimal }
func Project(in ProjectionInput) []Uncovered
```

The spec's Projection section is the algorithm:
- deltas from stored legs;
- a same-account transfer nets to zero;
- templates come from `model.ProjectOccurrences(t, in.Today, in.Until)`, and only outgoing ones count (expense, or a transfer from this account to another);
- overdue occurrences become non-payment debits on today;
- "entered in advance" means dated after today, or created on an earlier local date than today;
- day order: credits, then non-payment debits, then real payments by ascending sort key, then template payments by `DueAt` then template id;
- uncovered when the running balance after the event is below zero; `Needed = -running`.

All `time.Time` values are already in the owner's wall clock; this function does no zone math.

- [ ] **Step 1: Write the failing tests**, each a table case:
  - `TestProject_SpecExample`: opening 60, same day real debits 70 then 20 (sort keys a < b), both entered in advance. Expect `[{70, needed 10}, {20, needed 30}]`.
  - `TestProject_TodaysSpendingAppliedFirst`: opening 100, an 80 debit dated today and created yesterday (key a), a 30 debit dated today and created today (key b). Expect one uncovered: the 80, needed 10.
  - `TestProject_CorrectionDatedTodayIsHistory`: opening 0, an expense of 50 dated and created today. Expect none.
  - `TestProject_OverdueTemplateReducesButNeverWarns`: opening 100, an overdue template of 90, a template of 20 due tomorrow. Expect only the 20, needed 10.
  - `TestProject_IncomeTemplatesIgnoredRealIncomeCounts`: opening 0, an income template of 100 tomorrow, a real income of 50 tomorrow, a template expense of 40 tomorrow. Expect none, since the real income covers it.
  - `TestProject_SameAccountTransferTemplateZero`: expect none.
  - `TestProject_UsesAccountCurrencyLegs`: the account is the recipient of a real transfer with amount 100 and amount_recipient 80, then a 90 expense. Expect needed 10.
  - `TestProject_WeeklyTemplateTwiceInWindow`: N=14, weekly 30, opening 50. Expect the second occurrence, needed 10.
  - `TestProject_WindowBoundsInOwnerZone`: a payment dated exactly `Until` is excluded; one dated `Until-1day` is included.
  - `TestProject_OverdrawnOpeningNeededIsFullDeficit`: opening -50, a 20 payment. Expect needed 70.
  - `TestProject_ZeroDeltaNeverWarns`: expect none.
- [ ] **Step 2: Run them and confirm they fail.** `go test ./internal/notification/ -run TestProject`
- [ ] **Step 3: Implement `Project`.**
- [ ] **Step 4: Run them and confirm they pass.**
- [ ] **Step 5: Commit** `feat(notification): balance projection`

### Task 4: Repository and worker lease

**Files:**
- Create: `internal/notification/repository.go` (interfaces), `internal/notification/repo/{repo.go,sqlite.go,pgsql.go,telegram.go,lease.go}`
- Modify: `internal/infra/storage/backend/tx.go`: add `func (m *TxManager) WithReadSnapshot(ctx context.Context, fn func(ctx context.Context) error) error`. PostgreSQL uses `&sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}`. SQLite uses a plain read transaction (WAL gives a snapshot from the first read). Choose by driver name the way the manager already knows it, or by a constructor flag.
- Test: `internal/notification/repo/repo_integration_test.go` (both engines via `dbtest.New`), `internal/infra/storage/backend/tx_snapshot_test.go`

**Interfaces (`internal/notification/repository.go`):**

```go
type Repository interface {
    ListForUser(ctx context.Context, userID vo.Id, states ...model.NotificationState) ([]*model.Notification, error)
    Get(ctx context.Context, id vo.Id) (*model.Notification, error)
    Insert(ctx context.Context, n *model.Notification) error
    Save(ctx context.Context, n *model.Notification) error       // full row update by id
    LockRow(ctx context.Context, id vo.Id) error                 // FOR UPDATE on pgsql, no-op on sqlite
    Rekey(ctx context.Context, templateID vo.Id, dueAtKey string, txID vo.Id) error
    Purge(ctx context.Context, now time.Time) error
    InsertDelivery(ctx context.Context, d model.Delivery) error
    ClaimDelivery(ctx context.Context, notificationID, destinationID vo.Id, claimID string, now, until time.Time) (bool, error)
    FinishDelivery(ctx context.Context, d model.Delivery) error    // fenced by d.ClaimID
    DueDeliveries(ctx context.Context, now time.Time, limit int) ([]model.Delivery, error)
    ExpireClaims(ctx context.Context, now time.Time) error         // sending + expired claim -> unknown
    SkipPendingForDestination(ctx context.Context, destinationID vo.Id) error
}
type DestinationRepository interface {
    Destinations(ctx context.Context, userID vo.Id, provider string) ([]model.Destination, error)
    Destination(ctx context.Context, id vo.Id) (*model.Destination, error)          // nil,nil when gone
    DestinationByAddress(ctx context.Context, provider, senderInstanceID, address string) (*model.Destination, error)
    ConnectDestination(ctx context.Context, d model.Destination, displaced []vo.Id) error // removes displaced + same address, then inserts
    RemoveDestination(ctx context.Context, id vo.Id) error                          // skips its pending deliveries
    PutVerification(ctx context.Context, v model.Verification) error                // replaces the user's row of that provider+stage
    Verification(ctx context.Context, userID vo.Id, provider string, stage model.VerificationStage) (*model.Verification, error)
    ConsumeToken(ctx context.Context, provider, secretHash string, now time.Time) (userID vo.Id, generation int64, ok bool, err error)
    DeleteVerification(ctx context.Context, v model.Verification) error
    BumpChallengeAttempts(ctx context.Context, v model.Verification) (int, error)
    DeleteChallengesForAddress(ctx context.Context, provider, senderInstanceID, address string) error
    Cursor(ctx context.Context, provider, senderInstanceID string) (offset int64, updatedAt time.Time, err error)
    SetCursor(ctx context.Context, provider, senderInstanceID string, offset int64, now time.Time) error
    ClearCursor(ctx context.Context, provider, senderInstanceID string) error
    RevokeUser(ctx context.Context, userID vo.Id) error                             // destinations + verifications
}
type Lease interface {
    Acquire(ctx context.Context, owner string, now time.Time) (generation int64, ok bool, err error)
    Renew(ctx context.Context, owner string, generation int64, now time.Time) (bool, error)
    Fence(ctx context.Context, owner string, generation int64, now time.Time) error // inside a tx; errLeaseLost if not held
}
var ErrLeaseLost = errors.New("notification worker lease lost")
```

- [ ] **Step 1: Write failing integration tests.**
  - `TestRepo_InsertUniqueIdentity`: a second insert of the same identity fails.
  - `TestRepo_RekeyKeepsState`: an active row with delivery `sent` is rekeyed to (transaction, id). State and delivery are kept.
  - `TestRepo_ClaimOnlyOnce`: two claims and only one returns true.
  - `TestRepo_ExpiredClaimBecomesUnknown`.
  - `TestRepo_PurgeKeepsIdentity`: a row whose payment_date is 91 days old has amount, needed and payment_date cleared, deliveries deleted, identity kept. A row whose payment no longer exists is deleted. A candidate older than a day is deleted.
  - `TestLease_FenceAfterTakeover`: owner A acquires, the lease expires, B acquires, and A's `Fence` returns `ErrLeaseLost`.
  - `TestTelegram_LinkReplacesChatOwner`: linking chat 7 to user B removes user A's link.
  - `TestTelegram_ConsumeCodeOnce`.
  - `TestTxManager_ReadSnapshotSeesStableData` (pgsql: a concurrent committed insert is invisible inside the snapshot; sqlite: smoke only).
- [ ] **Step 2: Run them and confirm they fail.** `go test ./internal/notification/repo/ ./internal/infra/storage/backend/`
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run them and confirm they pass**, also with `DBTEST_ENGINE=pgsql` if PostgreSQL is available locally. Otherwise CI covers it.
- [ ] **Step 5: Commit** `feat(notification): repositories and worker lease`

### Task 5: Settings (user options) and the settings endpoints

**Files:**
- Modify: `internal/model/user.go`:
  - constants `OptionNotifyLowBalance = "notify_low_balance"`, `OptionNotifyDays = "notify_days"`, `OptionNotifyHour = "notify_hour"`;
  - `func (u *User) NotifySettings() (enabled bool, days, hour int)` returning defaults on, 3, 9 when absent or invalid;
  - `func (u *User) SetNotifySettings(enabled bool, days, hour int, newID func() vo.Id, now time.Time)`.
- Create: `internal/user/notify.go`: `func (s *Service) UpdateNotifySettings(ctx context.Context, userID vo.Id, enabled bool, days, hour int) error` (the locked mutation; mirror `update-ai-suggestions`). Also `func (s *Service) NotifySettings(ctx context.Context, userID vo.Id) (bool, int, int, error)`.
- Create: `internal/notification/ports.go` (all ports this feature consumes, see below), `internal/notification/usecase.go` (`Service`, `NewService`), `internal/notification/settings.go`
- Create: `internal/notification/api/{handler.go,routes.go,settings.go}`, `internal/server/glue_notification_user.go`
- Modify: `internal/server/server.go` (wire the service and `RegisterAPI`), `internal/web/middleware/auth.go` (`ReadonlyAllowedPaths` += the 6 notification POSTs: update-settings, create-telegram-link, confirm-telegram-link, cancel-telegram-link, disconnect-telegram, dismiss-notification)
- Test: `internal/model/user_test.go`, `internal/notification/settings_test.go`, `internal/notification/api/settings_test.go`

**Interfaces (`internal/notification/ports.go`, the full list for later tasks too):**

```go
type UserFacts interface {
    NotifySettings(ctx context.Context, userID vo.Id) (enabled bool, days, hour int, err error)
    UpdateNotifySettings(ctx context.Context, userID vo.Id, enabled bool, days, hour int) error
    Location(ctx context.Context, userID vo.Id) (*time.Location, error)   // stored tz, UTC fallback
    Language(ctx context.Context, userID vo.Id) (string, error)
    LockRow(ctx context.Context, userID vo.Id) error
    Generation(ctx context.Context, userID vo.Id) (int64, error)
    IsActive(ctx context.Context, userID vo.Id) (bool, error)
    PresenterIsLiveSession(ctx context.Context, userID, tokenID vo.Id) (bool, error)
    UsersToReconcile(ctx context.Context) ([]vo.Id, error)              // active users owning a non-deleted account
}
type AccountFacts interface {
    WatchedAccounts(ctx context.Context, userID vo.Id) ([]WatchedAccount, error) // owned, not deleted, not in user's hidden folders
    OpeningBalance(ctx context.Context, accountID vo.Id, before time.Time) (vo.Decimal, error)
    AccountName(ctx context.Context, viewerID, accountID vo.Id) (name string, visible bool, err error)
}
type WatchedAccount struct { ID vo.Id; Name string; CurrencyID vo.Id }
type TransactionFacts interface {
    InWindow(ctx context.Context, accountID vo.Id, from, until time.Time) ([]RealTx, error)
    PaymentName(ctx context.Context, viewerID, txID vo.Id) (*string, error)  // nil when hidden recipient
    StillDebits(ctx context.Context, txID, accountID vo.Id) (bool, error)
}
type RecurringFacts interface {
    OutgoingTemplates(ctx context.Context, accountID vo.Id) ([]*model.RecurringTransaction, error) // active, any owner
    TemplateName(ctx context.Context, viewerID, templateID vo.Id) (*string, error)
    TemplateStillDebits(ctx context.Context, templateID, accountID vo.Id, dueAtKey string) (bool, error)
}
```

`PaymentName` and `TemplateName` follow the Inbox naming rule: payee, else category, else description; for a transfer, the recipient account's name if the viewer sees it, else nil. Names are truncated to 64 runes plus `…`.

- [ ] **Step 1: Write failing tests.**
  - `TestSettings_DefaultsWhenAbsent`: a fresh user gives `{true,3,9}`.
  - `TestSettings_ValidateRanges`: days 0 and 15 fail, hour 4 and 22 fail, with coded errors.
  - `TestSettings_UpdatePersistsUnderLock`: update, then read back.
  - `TestSettings_ReadonlyAllowed`: a readonly user may POST update-settings (200).
  - `get-settings` shows `telegram.available=false` when the token is empty.
- [ ] **Step 2: Run them and confirm they fail.**
- [ ] **Step 3: Implement** `GET /api/v1/notification/get-settings` and `POST /api/v1/notification/update-settings` with swag blocks and `endpoint.Handle`/`HandleNoBody`. Add i18n keys for the validation messages (all 11 catalogues; add the codes to `errs` so `i18ntest` two-way coverage passes).
- [ ] **Step 4: Run them and confirm they pass.** `go test ./internal/model/ ./internal/user/ ./internal/notification/... ./internal/test/i18ntest/`
- [ ] **Step 5: Commit** `feat(notification): settings`

### Task 6: Reconciler

**Files:**
- Create: `internal/notification/reconcile.go`, `internal/server/glue_notification_facts.go` (adapters for `AccountFacts`, `TransactionFacts`, `RecurringFacts`; the SQL lives in the owning features' repos as new read methods with tests there)
- Test: `internal/notification/reconcile_test.go` (fake facts plus a real repo on sqlite), `internal/server/glue_notification_facts_test.go`

**Interfaces:**
- Consumes: `Project` (Task 3), `Repository`, `Lease` (Task 4), the ports (Task 5).
- Produces:
  - `func (s *Service) ReconcileUser(ctx context.Context, userID vo.Id, now time.Time, fence func(ctx context.Context) error) error`
  - `func (s *Service) ProjectAccount(ctx context.Context, userID vo.Id, accountID vo.Id, now time.Time) ([]Uncovered, error)` (used again by the dispatcher)

Inputs are read inside `TxManager.WithReadSnapshot`. Writes happen in one `WithTx` that first calls `fence(ctx)`. The transitions follow the spec's Reconciliation section:
- candidate: insert, delete when covered, promote only inside the window and ≥4 min after first seen, creating a delivery for each destination of the installation's provider, bound to its `destination_id`;
- active: update amount, date and needed, or resolve;
- resolved: reopen at any hour;
- dismissed: terminal;
- past date: resolve.

Ineligible rows (account no longer watched, rule off) resolve. Rule off means no candidates and all active rows resolved.

- [ ] **Step 1: Write failing tests** (fake clock, owner zone `America/Vancouver` unless stated):
  - `TestReconcile_CandidateThenPromote`: first tick at 10:00 creates a candidate. A tick at 10:03 does not promote. A tick at 10:05 promotes, and a pending telegram delivery exists if linked.
  - `TestReconcile_NoPromotionOutsideWindow`: found at 23:00, still a candidate at 08:59, promoted at 09:00 or later.
  - `TestReconcile_CoveredCandidateDeleted`.
  - `TestReconcile_ResolveAndReopenNoSecondDelivery`: active and sent, then a top-up resolves it, then going short again reopens it with no new delivery.
  - `TestReconcile_ReopenParkedDeliveryStillPending`.
  - `TestReconcile_DismissedNeverReopens`.
  - `TestReconcile_ResolvesIneligible`: covers an account deleted, an account moved into a hidden folder, and the rule turned off.
  - `TestReconcile_PastDateResolves`.
  - `TestReconcile_OwnerZoneMidnight`: owner `Pacific/Kiritimati` (UTC+14) at 2026-12-05 00:10 local (10:10 UTC on Dec 4). A payment dated Dec 5 counts as today.
  - `TestReconcile_LeaseLostWritesNothing`: the fence returns `ErrLeaseLost`, so no rows change.
- [ ] **Step 2: Run them and confirm they fail.**
- [ ] **Step 3: Implement** the reconciler and the facts adapters, including new read queries in `account`, `transaction` and `recurring` repos with their own repo tests.
- [ ] **Step 4: Run them and confirm they pass.** `go test ./internal/notification/... ./internal/server/ ./internal/account/... ./internal/transaction/... ./internal/recurring/... ./internal/test/archtest/`
- [ ] **Step 5: Commit** `feat(notification): reconciler`

### Task 7: Posting carries identity over

**Files:**
- Modify: `internal/recurring/ports.go`: `type PostedListener interface { RecurringPosted(ctx context.Context, templateID vo.Id, dueAt time.Time, txID vo.Id) error }`
- Modify: `internal/recurring/post.go`: after `GetByID` under `LockRow` and BEFORE `rt.Advance`, call `s.posted.RecurringPosted(ctx, rtID, rt.NextPaymentAt, created.Item.Id)` when the listener is set. Add the setter `SetPostedListener`. Use the created transaction id from the result type that `CreateTransactionFromRecurring` returns.
- Create: `internal/notification/rekey.go` (`func (s *Service) RecurringPosted(...)` calls `repo.Rekey` with the `Y-m-d` key), `internal/server/glue_notification_recurring.go`
- Test: `internal/recurring/post_test.go` (listener called once with the pre-advance date and rolled back with the tx), `internal/notification/rekey_test.go`

- [ ] **Step 1: Write failing tests.**
  - `TestPost_NotifiesListenerWithScheduledDate`: template next date 2026-12-12, post dated 2026-12-04 with an edited amount. The listener gets 2026-12-12 and the new tx id.
  - `TestRekey_NoSecondTelegramAfterPost`: an active row for (template, 2026-12-12) with delivery sent, then post. A reconcile then sees the real transaction uncovered. The row (now transaction-keyed) stays active with no new delivery.
- [ ] **Step 2: Run them and confirm they fail.** **Step 3: Implement.** **Step 4: Run them and confirm they pass.**
- [ ] **Step 5: Commit** `feat(notification): keep warning identity when a recurring payment is posted`

### Task 8: Telegram client

**Files:**
- Create: `internal/infra/telegram/client.go`, `internal/infra/telegram/errors.go`, `internal/infra/telegram/fake.go` (an in-memory fake for other packages' tests)
- Test: `internal/infra/telegram/client_test.go` (`httptest.Server`)

**Interfaces:**

```go
type Client interface {
    GetMe(ctx context.Context) (Bot, error)
    GetUpdates(ctx context.Context, offset *int64, timeout time.Duration) ([]Update, error)
    SendMessage(ctx context.Context, chatID int64, text string) error
}
type Bot struct { ID int64; Username string }
type Update struct { ID int64; ChatID int64; ChatType string; FromName string; Text string }
var ( ErrPermanent, ErrTemporary, ErrUnknown, ErrBlocked, ErrConflict = errors.New(...) )
type RetryAfterError struct{ After time.Duration }   // wraps ErrTemporary
func New(token string, httpClient *http.Client, baseURL string) Client // baseURL default https://api.telegram.org
```

Classification follows the spec's Delivery section:
- 403 is blocked; 409 is conflict;
- 429 is temporary with `retry_after`;
- other 4xx are permanent;
- 5xx and 408 are unknown;
- DNS, connection-refused and TLS-handshake errors before the request was written are temporary;
- a timeout or reset after writing is unknown.

Errors never wrap the transport error (which carries the URL).

- [ ] **Step 1: Write failing tests:**
  - `TestClient_ClassifiesStatus` (table of status to sentinel);
  - `TestClient_RetryAfter`;
  - `TestClient_ErrorsNeverContainToken`: token `1:SENTINELSECRET`; every error path's `err.Error()` and the captured slog output exclude `SENTINELSECRET`;
  - `TestClient_GetUpdatesOmitsOffsetWhenNil`;
  - `TestClient_PrivateChatParsing`.
- [ ] **Step 2: Run them and confirm they fail.** **Step 3: Implement.** **Step 4: Run them and confirm they pass.**
- [ ] **Step 5: Commit** `feat: Telegram bot client`

### Task 9: Linking flow, poller, credential revocation

**Files:**
- Create: `internal/notification/link.go` (create, confirm, cancel, disconnect), `internal/notification/poller.go` (`/start`, `/stop`, help, offset handling), `internal/notification/revoke.go` (`func (s *Service) RevokeAllForUser(ctx, userID) error`)
- Create: `internal/notification/api/telegram.go` (4 handlers; create and confirm read `middleware.TokenIDFromCtx`)
- Modify: `internal/user/ports.go` + `internal/user/reclaim.go` + `internal/user/admin.go` (`AdminDeactivate`): add a port `NotificationChannels interface{ RevokeAllForUser(ctx context.Context, userID vo.Id) error }` with setter `SetNotificationChannels`, called inside both transactions
- Modify: `internal/server/server.go` and `internal/cli/container.go` (wire the revoker in both)
- Add i18n keys (all 11): bot replies `notifications.telegram.challenge` (`{code}`), `.expired`, `.connected`, `.help`, `.stopped`
- Test: `internal/notification/link_test.go`, `internal/notification/poller_test.go`, `internal/user/reclaim_test.go` additions, `internal/cli` wiring test (reclaim via CLI deletes the link)

**Interfaces:**
- Consumes: `telegram.Client` (Task 8), `DestinationRepository`, `Lease` (Task 4), `UserFacts` (Task 5).
- Produces:
  - `func (s *Service) CreateTelegramLink(ctx context.Context, userID, tokenID vo.Id) (*model.CreateTelegramLinkResult, error)`
  - `ConfirmTelegramLink(ctx, userID, tokenID vo.Id, req model.ConfirmTelegramLinkRequest) (*struct{}, error)`
  - `CancelTelegramLink(ctx, userID vo.Id, req model.CancelTelegramLinkRequest) (*struct{}, error)`
  - `DisconnectTelegram(ctx, userID vo.Id) (*struct{}, error)`
  - `func (p *Poller) RunOnce(ctx context.Context, fence func(context.Context) error) error`

Error codes (new, catalogued): `notification.telegram_unavailable`, `notification.session_required`, `notification.pairing_not_found`, `notification.pairing_code_invalid`.

- [ ] **Step 1: Write failing tests.**
  - `TestCreateLink_RequiresSession`: a PAT token id is refused with `session_required`; a revoked session is refused.
  - `TestCreateLink_ReplacesPreviousCode`.
  - `TestPoller_StartCreatesPairingAndSendsChallenge`: the fake client records a message containing a 6-digit code; a pairing is stored hashed.
  - `TestPoller_StartExpiredCode`: the expired-link reply is sent and no pairing is created.
  - `TestPoller_IgnoresGroupChats`.
  - `TestConfirm_WrongCodeFiveTimesDeletesPairing`.
  - `TestConfirm_WrongPairingIDRefused`: pairing replaced, so the old id is refused.
  - `TestConfirm_MovesChatFromOtherUser`: the other user's pending deliveries are skipped.
  - `TestPoller_StopRemovesOnlyThatBotChat`.
  - `TestPoller_StaleOffsetCleared`: offset updated 7 days ago, so it is cleared under the fence and `GetUpdates` is called with nil offset.
  - `TestPoller_SkipsUpdateBelowOffset`.
  - `TestPoller_EffectAndOffsetAtomic`: when the fence fails mid-update, neither the effect nor the offset is written.
  - `TestReclaim_RevokesTelegram` and `TestDeactivate_RevokesTelegram` (server and CLI wiring).
  - `TestDisconnect_WorksWithoutToken`: the token is empty but a stored link exists, so disconnect succeeds.
- [ ] **Step 2: Run them and confirm they fail.** **Step 3: Implement.** **Step 4: Run them and confirm they pass**, including `go test ./internal/test/i18ntest/`.
- [ ] **Step 5: Commit** `feat(notification): Telegram linking with in-app confirmation`

### Task 10: Dispatcher and message rendering

**Files:**
- Create: `internal/notification/sender.go`, `internal/notification/sender_telegram.go`, `internal/notification/dispatch.go`, `internal/notification/message.go`
- Add i18n keys (all 11): `notifications.lowBalance.message` (`{account} {name} {amount} {date} {needed}`), `notifications.lowBalance.transfer`, `notifications.lowBalance.openInbox` (`{url}`)
- Test: `internal/notification/dispatch_test.go`, `internal/notification/message_test.go`

**Interfaces:**

```go
type Message struct { Text string }
type Recipient struct { UserID, DestinationID vo.Id; Provider, Address, SenderInstanceID string }
type Sender interface { Provider() string; SenderInstance() (string, bool); Send(ctx context.Context, r Recipient, m Message) error } // errors: telegram sentinels
func (s *Service) DispatchOnce(ctx context.Context, now time.Time, fence func(context.Context) error) error
func RenderLowBalance(lang string, f MessageFacts, inboxURL string) string
type MessageFacts struct { Account, Name string; Amount, Needed vo.Decimal; CurrencyCode string; Date time.Time; Today time.Time }
func InboxURL(appURL string) string // scheme+host+path+"/inbox"; "" when unset or unparsable
```

Flow per due delivery, following the spec's Delivery section:
1. `ExpireClaims`.
2. The claim, inside a fenced tx, checks:
   - the row is active;
   - `destination_id` still exists for that user, provider and current sender instance;
   - the time is inside the window;
   - the lifetime has not passed;
   - the payment date has not passed;
   - a fresh `ProjectAccount` still lists this payment as uncovered on this account (otherwise the row is resolved and the delivery skipped).
3. Render with the fresh needed amount.
4. Send under a 15 s context.
5. Record the outcome fenced by `claim_id`. If the `sent` write fails, it is retried in memory and never re-sent.

On `ErrBlocked`, delete the link only if it is still that link id and skip its other pending deliveries. On `RetryAfterError`, the next attempt is `max(backoff, After)`.

- [ ] **Step 1: Write failing tests:**
  - `TestDispatch_SendsOnceAndMarksSent`;
  - `TestDispatch_OutsideWindowWaits`;
  - `TestDispatch_ResolvedRowParked` (no send, status stays pending);
  - `TestDispatch_TopUpBetweenPromotionAndSendResolves`;
  - `TestDispatch_5xxBecomesUnknownNoRetry`;
  - `TestDispatch_TemporaryBacksOff` (1m, 5m, 15m, 60m);
  - `TestDispatch_BlockedRemovesThatLinkOnly`;
  - `TestDispatch_LinkReplacedSkips`;
  - `TestDispatch_LifetimeExpiredSkips`;
  - `TestDispatch_SentWriteFailureNeverResends`;
  - `TestMessage_TruncatesNamesKeepsAmounts` (a 300-char description gives a 64-rune name plus `…`; the output under 4096 still holds the amount, date and needed);
  - `TestMessage_DropsLinkWhenTooLong`;
  - `TestInboxURL_StripsCredentials` (`https://u:p@host/base?q#f` gives `https://host/base/inbox`);
  - `TestMessage_HiddenRecipientSaysTransfer`.
- [ ] **Step 2: Run them and confirm they fail.** **Step 3: Implement.** **Step 4: Run them and confirm they pass.**
- [ ] **Step 5: Commit** `feat(notification): dispatcher and Telegram messages`

### Task 11: Inbox list and dismiss endpoints, apiparity

**Files:**
- Create: `internal/notification/list.go`, `internal/notification/api/list.go`
- Create: `internal/test/apiparity/catalogue_notification.go` (a scenario for each of the 8 routes: settings get/update, link create/confirm/cancel, disconnect, list, dismiss; seed rows directly through the repo for list and dismiss). Seams provide a fake telegram client and a fixed clock.
- Modify: `internal/test/apiparity/normalize.go` (a narrow rule for `?start=<code>` in `create-telegram-link`)
- Regenerate goldens: `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`; also `make swagger`
- Test: `internal/notification/list_test.go`

**Interfaces:**
- Produces:
  - `func (s *Service) List(ctx context.Context, userID vo.Id) (*model.GetNotificationListResult, error)`
  - `func (s *Service) Dismiss(ctx context.Context, userID vo.Id, req model.DismissNotificationRequest) (*struct{}, error)`

`List` returns active rows, ordered by payment_date, then account name, then id. Each row is re-validated: the account is still owned by the caller, and `StillDebits` or `TemplateStillDebits` holds; otherwise the item is omitted. `Dismiss` is scoped to the caller (a foreign id gives 404-style "not found", catalogued `notification.not_found`).

- [ ] **Step 1: Write failing tests:**
  - `TestList_OrderAndFields` (EUR account for a USD-profile user: `currencyId` is the account's, decimal strings);
  - `TestList_OmitsMovedPayment` (the tx moved to another user's account is omitted);
  - `TestList_HiddenRecipientNameNull`;
  - `TestDismiss_ForeignIDNotFound`;
  - `TestDismiss_ReadonlyAllowed`.
- [ ] **Step 2: Run them and confirm they fail.** **Step 3: Implement.** **Step 4: Run them and confirm they pass**, plus apiparity with goldens regenerated (inspect the diff) and `make go-lint`.
- [ ] **Step 5: Commit** `feat(notification): Inbox list and dismiss endpoints`

### Task 12: Worker wiring

**Files:**
- Create: `internal/notification/worker.go`: `type Worker struct{...}`, `func NewWorker(svc *Service, lease Lease, poller *Poller /* nil without token */, clock port.Clock, owner string) *Worker`, `func (w *Worker) Start(ctx context.Context)`. Start runs the lease loop, then the reconcile tick (every 5 min plus a daily `Purge`), the dispatch poll (every 5 s), and the poller loop, which runs only with a token: `GetMe` with background backoff, then long poll. On `ErrConflict` it logs one WARN and backs off 60 s. Losing the lease stops the loops until it is reacquired.
- Modify: `internal/server/server.go`: `Build` returns `(http.Handler, http.Handler, Workers, error)` where `type Workers struct{ Rates *appcurrency.RateUpdater; Notifications *appnotification.Worker }`. Update every caller (listed by `grep -rn "server\.Build(" --include=*.go`). Add `Seams.Telegram telegram.Client` (nil = real client from config when the token is set).
- Modify: `cmd/econumo/main.go`: `workers.Notifications.Start(ctx)` next to the rate updater.
- Test: `internal/notification/worker_test.go`, `internal/server/notification_build_test.go`

- [ ] **Step 1: Write failing tests:**
  - `TestBuild_NoTokenNoPoller` (worker built, poller nil, no HTTP calls);
  - `TestBuild_WorkerNotStarted` (`BuildAPI` performs no background activity: the fake client records zero calls after 100 ms);
  - `TestWorker_StopsOnLeaseLoss`;
  - `TestWorker_ConflictBacksOff`.
- [ ] **Step 2: Run them and confirm they fail.** **Step 3: Implement.** **Step 4: Run them and confirm they pass.** `go test ./internal/notification/... ./internal/server/ ./cmd/econumo/`
- [ ] **Step 5: Commit** `feat(notification): background worker under serve`

### Task 13: Settings → Profile → Notifications page

**Files:**
- Create: `web/src/api/notification.ts`, `web/src/api/dto/notification.ts`
- Create: `web/src/features/notifications/{queries.ts,NotificationsPage.tsx,TelegramConnect.tsx,NotificationsPage.test.tsx}`
- Modify:
  - `web/src/app/router-pages.ts` (`SETTINGS_NOTIFICATIONS = '/settings/profile/notifications'`);
  - `web/src/app/routes.tsx`;
  - `web/src/features/settings/ProfilePage.tsx` (a link row next to App lock);
  - `web/src/lib/metrics.ts` (`appNotificationSettingsUpdated`, `appTelegramConnected`, `appTelegramDisconnected`);
  - `web/src/lib/offline-coverage.test.ts` / `offline-notice-coverage.test.ts` if needed;
  - `locales/*.json` (all 11, namespace `notifications`).
- Test: `NotificationsPage.test.tsx`

Layout per the spec's Settings mockup:
- Telegram row states: not available and no link (hidden), connect, waiting for Start (polls `get-settings` every 2 s for up to 10 min after opening the link), code entry (6-digit input with Confirm and Cancel, bound to `pending.id`), connected (display name, Disconnect), reconnect needed.
- Writes are disabled offline via `useOnline`, and the page shows `OfflineNotice`.

- [ ] **Step 1: Write failing tests:**
  - `NotificationsPage hides Telegram when unavailable`;
  - `shows Disconnect for a stored link when unavailable`;
  - `connect opens the deep link and shows code entry when pending appears`;
  - `confirm sends pairingId and code and fires appTelegramConnected`;
  - `rejects out-of-range days/hour before submit`;
  - `controls disabled offline`.
- [ ] **Step 2: Run them and confirm they fail.** `pnpm vitest run src/features/notifications`
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run them and confirm they pass**, plus `pnpm vitest run src/lib` (the coverage guards), `pnpm lint` and `pnpm tsc --noEmit` (or the repo's typecheck script).
- [ ] **Step 5: Commit** `feat(web): Notifications settings page with Telegram linking`

### Task 14: Inbox "Low balance" section

**Files:**
- Create: `web/src/features/inbox/LowBalanceSection.tsx`, `LowBalanceSection.test.tsx`
- Modify:
  - `web/src/features/inbox/useInbox.ts`: add `lowBalance: NotificationListItem[]`, included in the count, loading, error, offline and the Retry refetch;
  - `InboxPage.tsx`: the section goes before Due;
  - `web/src/lib/metrics.ts`: `appNotificationDismissed`;
  - invalidate `['notifications']` from transaction, recurring and account mutation hooks (the shared hooks that already invalidate their own lists).
- Test: `useInbox.test.ts` additions, `LowBalanceSection.test.tsx`

Query: `refetchOnWindowFocus`, `refetchInterval: 60_000` while the document is visible. Row content and tap targets follow the spec's Channels (Inbox) bullet: account page scrolled to the date for transactions, the recurring editor for templates. A null `name` renders the translated "Transfer". No Post/Skip actions.

- [ ] **Step 1: Write failing tests:**
  - `low balance rows count in the badge`;
  - `section renders before Due with needed in red`;
  - `dismiss calls the endpoint and fires appNotificationDismissed`;
  - `retry refetches notifications`;
  - `null name shows Transfer`.
- [ ] **Step 2: Run them and confirm they fail.** **Step 3: Implement.** **Step 4: Run them and confirm they pass.** `pnpm vitest run src/features/inbox src/lib`
- [ ] **Step 5: Commit** `feat(web): Low balance section in the Inbox`

### Task 15: Docs and regression plan

**Files:**
- Modify: `docs/regression-test-plan.md`: items for the settings page, Telegram connect/confirm/disconnect, a warning appearing and resolving, posting not re-sending, quiet hours, and the readonly user. Mark 📱 where the phone layout matters.
- Create: `docs/telegram-setup.md`: create a bot with BotFather, set `ECONUMO_NOTIFY_URL=telegram://<bot-token>@telegram`, restart, connect from Settings, and note that only private chats are supported and no webhook may be set on the bot.
- Modify: `CLAUDE.md`, compactly: the `notification` feature in the feature list (19), `ECONUMO_NOTIFY_URL` under Configuration, one Domain behaviours bullet pointing at the spec.

- [ ] **Step 1:** Write the docs.
- [ ] **Step 2:** Run `make go-lint` and `pnpm --dir web lint`, and confirm both are clean.
- [ ] **Step 3: Commit** `docs: low balance notifications`

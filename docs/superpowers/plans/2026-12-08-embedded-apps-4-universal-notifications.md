# Embedded apps, PR 4: Universal notifications table — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the `notifications` table able to hold a second kind of notification (an app's) and make the notification worker kind-aware, with `low_balance` the only kind that exists, so that nothing a user, an API client or a recipient can observe changes.

**Architecture:** One migration per engine (`20261212000000`: a table rebuild on SQLite, `ALTER TABLE` on PostgreSQL) makes the three low-balance facts nullable and adds the six app columns, one shape CHECK, a composite foreign key to `oauth_app_installs` and the app indexes. Every low-balance statement gets `kind = 'low_balance'` in its SQL and every low-balance repository operation is named as such; hydration reads the common fields first and the facts of the row's kind after. The dispatcher looks a notification's kind up in a small registry (`Service.kinds`): the handler owns the snapshot read before the claim, the preparation inside the claim transaction (eligibility, the stale rule, rendering) and the lifetime; a delivery of a kind with no handler is never rendered: it is held and rescheduled with a rate-limited warning, then skipped at the end of the delivery lifetime. The delivery machinery (lease, claims, outcomes, senders, destinations) is not rewritten.

**Tech Stack:** Go 1.27 (stdlib, `log/slog`), sqlc v1.30.0 (sqlite + pgsql packages, engine-adapter pattern), SQLite via `modernc.org/sqlite`, PostgreSQL via `pgx/v5`, the repository's migration runner (`internal/infra/storage/migrate`).

**Spec:** `docs/superpowers/specs/2026-11-29-embedded-apps-design.md`. Precedence, highest first: "Universal notifications rules (Codex review of 2026-12-08 for pull request 4, against the code as built)", then "Notifications from apps", then "Build order" item 4 and "Rules of the repository". The Codex review those rules came from is `/tmp/pr4-codex-design-review.md` (not in the repository); where it and the code disagree this plan follows the code and says so under "Where the code corrected the review or the spec". NOT in this PR: anything in "Decided now for pull request 5", any route, setting, string, locale key, metric or UI.

## Global Constraints

Every task's requirements implicitly include this section and the "Decisions" and "Shared contracts" sections below. Spec text is quoted verbatim.

**Scope and invariants (spec, verbatim):**

- "One migration per engine, kind-aware reading and writing, and the worker's kind seams, with `low_balance` as the only kind that exists. No app rows, no route, no setting, no string and no user-visible change. It is not a new notification framework: the delivery machinery is not rewritten."
- "`notifications` keeps its name, its columns and every stored value. `account_id`, `payment_kind` and `payment_id` become nullable, and the app columns are added now so pull request 5 needs no second migration of this table: `client_id`, `approval_id` (the approved generation that accepted the message, a captured value, not a foreign key), `app_notification_id` (the app's own key, opaque text), `app_text`, `app_path`, `expires_at`."
- "One CHECK constraint states the shape per kind: a `low_balance` row has the account and the payment identity and no app column; an `app` row has the client, approval, app key, text (1 to 200 characters), expiry and `activated_at`, no account or payment fact, state `active` or `dismissed` only. Low-balance amounts stay nullable (retention clears them)."
- "Foreign keys: user and account as today; `(user_id, client_id)` to `oauth_app_installs` with cascade, as a backstop only. No payment foreign key (payment ids are polymorphic and posting rekeys them)."
- "Indexes: `notifications_identity_uniq` becomes partial (`WHERE kind = 'low_balance'`); `notifications_user_state_idx` and `notifications_payment_idx` stay; new partial indexes for apps: unique `(user_id, client_id, app_notification_id)`, `(user_id, client_id, first_seen_at, id)` over active rows (the cap of 20), `(expires_at, id)` (cleanup)."
- "SQLite: a rebuild (`notifications_new`, explicit column-by-column copy, drop, rename, indexes), with the plain `PRAGMA foreign_keys = OFF/ON` statements the migrator hoists; `notification_deliveries` is not touched, the old table is never renamed first, and no `INSERT OR REPLACE` is used."
- "PostgreSQL: `ALTER TABLE` in the migration's transaction (drop three `NOT NULL`s, add columns, the constraint, the foreign key, replace the identity index, add the app indexes). No rebuild and no rewrite of stored values."
- "Destination `data` is never re-encoded (its raw text takes part in compare-and-set). Lease, cursors, claims and outcomes are not reset; a `sending` row stays `sending`."
- "A small registry of kind handlers plus explicitly named low-balance operations; an unknown kind never falls through to payment rendering: its delivery is held and rescheduled (it stays pending, attempts and error kind untouched, a rate-limited warning), then skipped once the delivery lifetime has passed."
- "Reconciliation, rekey, conflict subqueries (both sides), candidate and orphan cleanup and the 90-day clearing of facts: low-balance only, with `kind = 'low_balance'` in the SQL."
- "Hydration: common fields first, then the facts of the row's kind; an app row's NULL account or payment is never parsed."
- "Dispatch preparation, eligibility, the stale rule (payment date before the user's today) and rendering (text and push payload): per kind. The low-balance consistent snapshot and its rule-change check between projection and claim stay as they are."
- "One effective-lifetime function used by hold, park, prepare and retry; low balance keeps activation plus 24 hours."
- "`get-notification-list` selects low-balance rows explicitly and keeps its DTO; dismissal is a common ownership and state transition."
- "Not kind-specific and left alone: the push-device sweep, the test send, the settings (the range and channels are common, `lowBalance` belongs to its kind), and the revocation of destinations on reclaim and deactivation."
- "Untouched: lease fencing, destination and sender identity, the delivery-before-notification lock order, claim fencing, detached outcome writes and terminal outcomes for ambiguous sends."
- "The six notification goldens do not move (`notification_settings`, `notification_channels`, `notification_channel_link`, `notification_list`, `notification_push_devices`, `notification_test_send`), nor does any other golden. Deterministic fixtures of the exact Telegram text and the exact push payload bytes are added BEFORE the refactor and must be equal after it. Engine comparison stays green."

**Repo rules (CLAUDE.md and the user's standing rules):**

- Features never import features; `internal/model` imports only `shared`. `internal/test/archtest` enforces it. Nothing in this PR needs a new port or glue file.
- Engine-adapter pattern for every sqlc query: the repo declares the `querier` in the SQLite generated types, `sqlite.go` passes through, `pgsql.go` converts. `pgsql.go` converts whole generated structs (`sqlitegen.Notification(x)`), so both engines' `notifications` tables must list their columns in the same order.
- `.sql` files ASCII only, comments included; a `;` never on its own line.
- Migrations: the same version on both engines, above every released one and above every migration on `main`. Highest in this checkout: `20261211000000` (both engines). Highest on `main` today: `20261208000000`. This PR uses `20261212000000`; before merging, list `internal/infra/storage/migrations/sqlite/` on `main` again and renumber if anything there is at or above it.
- Frozen wire contract: no route, envelope, DTO, error text, golden, OpenAPI document or locale key changes. `git diff --stat main -- internal/test/apiparity/testdata internal/test/mcpparity/testdata locales internal/web/apidoc web` must stay empty for this PR's commits.
- Goldens are never hand-edited and never regenerated in this PR. A golden that moves is a bug in the task that moved it.
- Logging: static messages, ids and codes only. The one new line is WARN `notification kind not handled` with `notification_id` and `kind`, at most once a minute per kind.
- Comments: only exceptional scenarios and non-obvious why. No comment restates a name; no section dividers.
- Analytics, offline guards, i18n, env vars, regression plan: nothing to add (no user-observable behaviour changes). If a task finds itself adding any of them, it has left the scope: stop and report.
- Every task leaves `go build ./... && go vet ./...` clean and the listed tests green. Implementers commit only (one commit per task, trailer `Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>`); the controller pushes.

**Commands:**

- Go: `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1` first, in every shell.
- sqlc: `cd internal/infra/storage/sqlc && ~/go/bin/sqlc generate` (v1.30.0; the generated headers must still read `sqlc v1.30.0`).
- PostgreSQL (container `econumo-apps-pg`): `CGO_ENABLED=0 DBTEST_ENGINE=pgsql DATABASE_TEST_PGSQL_URL='postgres://econumo:econumo@127.0.0.1:55432/econumo_test?sslmode=disable' go test -tags enginecompare <packages>`. Without `-tags enginecompare` the run silently uses SQLite. This is "the pgsql command" below.
- Local runs stay light: only the packages a task names, never `-race`, never `make test`, never the whole `./internal/...`. Two Go test runs never at the same time.

**What CI covers, what an implementer runs:**

| Check | Where |
|---|---|
| The task's packages on SQLite; `go build ./... && go vet ./...`; `gofmt -l` on touched files | locally, every task |
| The task's packages on PostgreSQL with the pgsql command | locally, Tasks 2, 3, 5, 6, 7 |
| `make go-test` (build, vet, gofmt, OpenAPI fresh, whole SQLite suite, coverage gate 80) | CI ("smoke"), every push |
| Engine comparison (`make test-engines`) and the whole repo suite on PostgreSQL (`make test-repo-pgsql`, which includes `lockorder_pgsql_test.go` and both migration twins) | CI |
| Release upgrade suite (`make test-upgrade`: every published line upgraded to this checkout, schema equal to a fresh install's on both engines) | CI |
| Frontend suite | CI (nothing in `web/` changes) |
| apiparity and mcpparity goldens | CI; locally only `go test ./internal/test/apiparity/ -run 'Guard'` is light enough, and Task 8 runs the package once |

## Decisions taken where the spec leaves a choice

- **Migration version `20261212000000`** on both engines (see Repo rules for the re-check).
- **Column order: the six app columns go at the END of the table on both engines**, in the order `client_id, approval_id, app_notification_id, app_text, app_path, expires_at`. PostgreSQL's `ADD COLUMN` can only append, and the PostgreSQL adapter converts whole structs. Verified in a throwaway copy: with this order `sqlc generate` emits identical `Notification` structs for both engines and `go build ./...` passes.
- **One SQL text for the CHECK and the indexes on both engines.** `length()` counts characters for text on both, so the review's `char_length` on PostgreSQL is not needed. The existing state CHECK keeps its form (unnamed on SQLite, as created; untouched on PostgreSQL). New names: constraint `notifications_kind_shape_check`, PostgreSQL foreign key `notifications_app_install_fkey`, indexes `notifications_app_identity_uniq`, `notifications_app_oldest_idx`, `notifications_app_expiry_idx`.
- **The CHECK also closes the kind list:** a row whose kind is neither `low_balance` nor `app` is refused by the database. "Unknown kind" in Go therefore means, in practice, an `app` row met by a binary with no app handler.
- **The composite foreign key needs no new key:** `oauth_app_installs` has `PRIMARY KEY (user_id, client_id)` on both engines (`20261210000000.sql`), `UUID`/`UUID` on PostgreSQL to match the new `client_id UUID`. With `client_id` NULL (every low-balance row) neither engine enforces it (`MATCH SIMPLE`; SQLite skips a child key with a NULL). Deleting an install row removes its app notifications and, through the existing delivery foreign key, their deliveries, identically on both engines (asserted in Task 2). No dedicated index serves the cascade lookup: it uses `notifications_user_state_idx` (leading `user_id`), which is enough for a per-user handful of rows.
- **The migration test opens SQLite through the production opener** (`sqlite.New().Open`, foreign keys ON), not through the package's `runUpTo` (a raw `sql.Open`, foreign keys OFF). With foreign keys off, `DROP TABLE notifications` cannot cascade, so a migration that forgot its `PRAGMA` lines would pass. Verified by mutation: with the two `PRAGMA` lines deleted the test fails with `no seeded rows in notification_deliveries`.
- **Exact comparison** renders every pre-migration column of the six notification tables as `typeof(col) || ':' || quote(col)` on SQLite and `pg_typeof(col)::text || ':' || col::text` on PostgreSQL, so a change of storage class in the NUMERIC columns shows as well as a change of value.
- **Two older migration tests stop at their own version.** The runner's `PRAGMA foreign_key_check` covers the whole database, and `TestMigration20261115000100ReplacesAnEarlierDebtShape` and `TestMigration20261129000000BackfillsAssignedBy` seed rows with dangling foreign keys and then run every migration; the new rebuild would fail them. They get a helper `runThrough(t, db, version)` (migrations up to and including their target) instead of `runAll`. What they assert does not change.
- **sqlc effects, all absorbed in Task 2.** `Notification.AccountID`, `.PaymentKind`, `.PaymentID` become `*string`; the model gains `ClientID, ApprovalID, AppNotificationID, AppText, AppPath *string` and `ExpiresAt *time.Time`; the parameters `InsertNotificationParams.{AccountID,PaymentKind,PaymentID}`, `UpdateNotificationParams.{AccountID,PaymentKind,PaymentID}` and `PaymentID`/`PaymentID_2` of `RekeyNotificationParams`, `DeleteNotificationRekeyConflictParams` and `DeleteNotificationRekeyConflictDeliveriesParams` become `*string`. The three notification SELECTs must list all 21 columns in table order, or sqlc emits per-query row types and `pgsql.go` stops compiling. Call sites: only `internal/notification/repo/repo.go` (the adapters convert whole structs and need no edit).
- **Model shape: `model.Notification` stays flat.** `AccountID`, `PaymentKind`, `PaymentID`, `DueAtKey`, `PaymentDate`, `Amount`, `Needed` are documented as the low-balance facts, zero for any other kind. A nested facts struct would rewrite every line of the reconciler and its tests for no gain with one kind.
- **How much `app` Go code: none.** No `NotificationKindApp` constant, no app facts on the model, no app handler, no write path. What exists: the schema; hydration that reads the common fields of ANY row and never fails on, or parses the facts of, a kind it does not know; and the registry with one entry. Pull request 5 adds the constant, the facts, the handler and the writes. Tests plant an `app` row by SQL (a new test fixture builder) to prove the seams.
- **An unhandled kind is held and rescheduled, then skipped at the end of the delivery lifetime** (decided after the plan review; it replaces this plan's first answer, a terminal skip). While `now` is before `unhandledEnd(n)` = (`activated_at`, or `first_seen_at` when that is NULL) + the existing 24-hour `deliveryLifetime`, the delivery stays `pending` with `next_attempt_at = now + 15 minutes` (`unhandledRecheck`), attempts NOT incremented, `error_kind` unchanged. At or after that time it becomes `skipped` with `error_kind = 'kind'`, so an orphaned kind is rescheduled at most 96 times and never forever. Both the claim path (`prepare`) and the park path do this, the row never reaches `readInputs`, a destination read or a sender, and each time one WARN is logged, at most once a minute per kind. Why not a terminal skip at once: this binary keeps renewing the worker lease while a pull request 5 process is already accepting app notifications (`worker.go`, the renew loop), and a `skipped` delivery is out of the pending-only due query (`ListDueNotificationDeliveries`) for good, so the external copies would be lost. In `prepare` the check sits AFTER the dismissed check (dismissal is common to every kind, so a dismissed row of any kind is skipped as `dismissed` at once, as a build that handles the kind would do) and BEFORE the lifetime check.
- **Rescheduling cannot starve or reorder low-balance deliveries.** The due query orders by `next_attempt_at, notification_id, destination_id` with a limit of 50 per provider, and the dispatcher runs every 5 seconds. A rescheduled row's `next_attempt_at` moves 15 minutes ahead inside its own claim transaction, so it leaves the head of the list at once; the rows behind it are in the next batch, 5 seconds later. One such row costs one short transaction (a claim, a row lock, one read, one write; no projection, no send) at most once per 15 minutes, it never sets `stopUntil`, so it never stops a Telegram batch or holds a push service, and no low-balance row's `next_attempt_at` is written, so their order among themselves is what it was. Pinned by `TestDispatch_UnhandledKindDoesNotStarveLowBalance` (Task 6).
- **The PostgreSQL migration bounds its lock waits:** its first statement is `SET LOCAL lock_timeout = '5s'`. The `ALTER TABLE`s (and `DROP INDEX`) take ACCESS EXCLUSIVE on `notifications`; adding the foreign key takes SHARE ROW EXCLUSIVE on `oauth_app_installs` (readers of it go on, writers wait). Without a timeout a single long reader of `notifications` makes the migration wait without limit, and every later reader and writer queues behind the waiting lock. With it the migration fails after 5 seconds per lock wait, nothing is applied, the server does not start, and the next start tries again. The locks, once taken, are held to the end of the migration transaction, including the validation scans of the CHECK and the foreign key, which read the whole table (retention clears a warning's facts and keeps the row, so the table grows with history; no claim about its size is made here). Verified in the throwaway copy: `sqlc generate` accepts the `SET` in the schema directory, and the blocker test of Task 2 passes.
- **Registry shape:** `Service.kinds map[model.NotificationKind]kindHandler`, filled in `NewService` with `model.NotificationKindLowBalance: lowBalanceKind{s}`. `kindHandler` is an unexported interface in `internal/notification/kind.go` (see Shared contracts). It has three methods because the current `prepare` interleaves common and low-balance checks; the handler takes the whole low-balance stretch in its existing order and calls shared helpers for the common pieces inside it.
- **Move, do not reorder.** The order of the checks in `prepare` is observable through `error_kind` and `next_attempt_at`, which tests assert. Task 7 moves code between files and replaces `return skip(...)`/`return wait(...)` with returned verdicts; it changes no condition and no order.
- **Dismissal is a narrow update.** `Save` rewrites every column including the low-balance facts, so a "common" dismissal through it would write a zero account id onto another kind's row. New query `DismissNotification` sets `state = 'dismissed'` and `updated_at` by id; `Service.Dismiss` keeps its lock, ownership and state checks. Under the row lock the stored result for a low-balance row is identical to today's.
- **Low-balance writes cannot touch another kind:** `InsertNotification` writes the literal `'low_balance'` (its `kind` parameter goes away); `UpdateNotification` no longer sets `kind` and has `AND kind = 'low_balance'` in its WHERE, so saving over another kind's row affects nothing and returns not-found.
- **Renames, in their own commit (Task 4):** `ListForUser` -> `ListLowBalance`, `Insert` -> `InsertLowBalance`, `Save` -> `SaveLowBalance`, `DeleteCandidate` -> `DeleteLowBalanceCandidate`, `UsersWithOpenRows` -> `UsersWithOpenLowBalance`, `Rekey` -> `RekeyLowBalance`. `Get`, `LockRow` and the delivery methods are common and keep their names. `Purge` keeps its name: it is the retention pass (low-balance rows, scoped in SQL, plus expired verifications). sqlc query names are not renamed (their SQL is scoped instead), which keeps the generated diff small. `RenderLowBalance` and `RenderPush` keep their names and bodies.
- **Fixtures sit at the sender boundary:** the exact `Text` the Telegram client receives and the exact `Payload` bytes and `Deadline` the web push client receives, through `DispatchOnce`, with pinned ids and UTC as the recipient's zone (the expiry in the payload must not depend on the zone database). Renderer-only fixtures would miss the facts, deadline and Inbox-link wiring that Task 7 moves. They are inline literals; no task after Task 1 may edit that file.
- **No test with a predecessor binary.** The review asks for one; the spec does not. The previous binary names every column in every notification statement (15-column INSERT, SELECT and UPDATE in `notifications.sql`), every old column keeps its name and type, the new columns are nullable with no default to satisfy, and every row it writes satisfies the low-balance branch of the CHECK. (Open points 2.)

## Where the code corrected the review or the spec

1. **Column order (review).** The review's "equivalent final shape" puts the app columns in the middle of the table on both engines. PostgreSQL cannot do that with `ALTER TABLE`, and the adapters need the same order on both engines. The app columns go last on both.
2. **The migration test mechanism (spec: "builds the schema up to the version before this one").** The existing tests' helper opens SQLite with foreign keys off, which hides exactly the failure this test exists for. The test uses the production opener and is proven by mutation.
3. **The whole-database foreign key check (neither document).** `migrate.go` runs `PRAGMA foreign_key_check` with no table argument inside a hoisted migration. Two existing migration tests break on it (fixed with `runThrough`), and a self-hosted SQLite database that already holds a dangling foreign key anywhere will refuse this migration (Open points 3). Task 2 pins that such a failure rolls the whole migration back and loses nothing.
4. **`Save` rewrites `kind` and every fact (review table, `list.go:144`: "Common ownership/state transition").** True only with a narrow update; through `Save` it is not common. Hence `DismissNotification`.
5. **Statements the review's table does not list** but that need the kind predicate: `ListNotificationsByUser`, `ListNotificationsByUserStates`, `ListUserIDsWithOpenNotifications` (an `app` row is `active`, so its user would become a reconciliation target), `DeleteNotificationCandidate`, `UpdateNotification`.
6. **The snapshot read comes before the claim.** `dispatchOne` calls `readDispatchSnapshot`, which runs `readInputs` on the row's account, before `prepare`. The kind check must sit in both places, or an unhandled row's NULL account reaches the projection first.
7. **Generated types (review silent).** Three model fields and nine parameter fields become pointers (Decisions).
8. **`char_length` and a named state constraint (review SQL).** Not needed; see Decisions.
9. **Line references.** The review's references into `reconcile.go`, `dispatch.go`, `list.go`, `repo/repo.go`, `worker.go`, `sweep.go`, `revoke.go`, `test_send.go`, `invalidate.go`, the upgrade suite and `migrate.go` were checked and hold. `internal/model/notification_dto.go:249` is a push-device field, not the list item, and `settings.go:15` is a blank line; neither changes a conclusion.
10. **"The seeded lease is held in the future so nothing moves the fixture" (spec).** A migration test starts no worker, so nothing could move it. The seed keeps the future-held lease anyway, as one more value that must survive.

11. **The plan review of 2026-12-08 (Codex, on this plan).** Its five findings were checked against the code and all hold: `hold` tolerates a not-found read with a nil notification (`dispatch.go`, `hold`); the worker renews its lease for as long as the process lives and the due query reads only `pending` rows; `applyMigration` runs a PostgreSQL file and its version row on one transaction, so `SET LOCAL` works there; `DeleteOrphanNotifications` declares no alias `n`; the architecture test is `TestDependencyRule`. Running Task 5's SQL in the throwaway copy found one more error of this plan's own: on PostgreSQL, saving a hydrated app row with its kind forced to `low_balance` fails with `invalid input syntax for type uuid: ""` (the zero account id), not with not-found. The test now saves a well-formed low-balance row that carries the app row's id.

## Shared contracts

Names used by more than one task.

### The migration (Task 2), verified on both engines in a throwaway copy

`internal/infra/storage/migrations/sqlite/20261212000000.sql`:

```sql
-- Universal notifications: the low balance facts become nullable and the app
-- columns are added, so an app notification is one more kind in this table.
-- A rebuild: SQLite cannot drop NOT NULL or add a table constraint in place.
-- Foreign keys are off while the old table is dropped, so its deliveries stay.
PRAGMA foreign_keys = OFF;
CREATE TABLE notifications_new
(
    id                    TEXT          NOT NULL
    , user_id             TEXT          NOT NULL
    , kind                TEXT          NOT NULL
    , state               TEXT          NOT NULL
    , account_id          TEXT          DEFAULT NULL
    , payment_kind        TEXT          DEFAULT NULL
    , payment_id          TEXT          DEFAULT NULL
    , due_at_key          TEXT          NOT NULL DEFAULT ''
    , payment_date        DATETIME      DEFAULT NULL
    , amount              NUMERIC(19,8) DEFAULT NULL
    , needed              NUMERIC(19,8) DEFAULT NULL
    , first_seen_at       DATETIME      NOT NULL
    , activated_at        DATETIME      DEFAULT NULL
    , resolved_at         DATETIME      DEFAULT NULL
    , updated_at          DATETIME      NOT NULL
    , client_id           TEXT          DEFAULT NULL
    , approval_id         TEXT          DEFAULT NULL
    , app_notification_id TEXT          DEFAULT NULL
    , app_text            TEXT          DEFAULT NULL
    , app_path            TEXT          DEFAULT NULL
    , expires_at          DATETIME      DEFAULT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (account_id) REFERENCES accounts (id) ON DELETE CASCADE
    , FOREIGN KEY (user_id, client_id) REFERENCES oauth_app_installs (user_id, client_id) ON DELETE CASCADE
    , CHECK (state IN ('candidate', 'active', 'resolved', 'dismissed'))
    , CONSTRAINT notifications_kind_shape_check CHECK (
        (kind = 'low_balance'
            AND account_id IS NOT NULL AND payment_kind IS NOT NULL AND payment_id IS NOT NULL
            AND client_id IS NULL AND approval_id IS NULL AND app_notification_id IS NULL
            AND app_text IS NULL AND app_path IS NULL AND expires_at IS NULL)
        OR
        (kind = 'app'
            AND state IN ('active', 'dismissed')
            AND account_id IS NULL AND payment_kind IS NULL AND payment_id IS NULL
            AND due_at_key = '' AND payment_date IS NULL AND amount IS NULL AND needed IS NULL
            AND client_id IS NOT NULL AND approval_id IS NOT NULL
            AND app_notification_id IS NOT NULL AND length(app_notification_id) BETWEEN 1 AND 200
            AND app_text IS NOT NULL AND length(app_text) BETWEEN 1 AND 200
            AND (app_path IS NULL OR (length(app_path) BETWEEN 1 AND 200 AND substr(app_path, 1, 1) = '/'))
            AND expires_at IS NOT NULL AND activated_at IS NOT NULL AND resolved_at IS NULL)
    )
);
INSERT INTO notifications_new (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at)
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at
FROM notifications;
DROP TABLE notifications;
ALTER TABLE notifications_new RENAME TO notifications;
CREATE UNIQUE INDEX notifications_identity_uniq ON notifications (user_id, payment_kind, payment_id, due_at_key) WHERE kind = 'low_balance';
CREATE UNIQUE INDEX notifications_app_identity_uniq ON notifications (user_id, client_id, app_notification_id) WHERE kind = 'app';
CREATE INDEX notifications_app_oldest_idx ON notifications (user_id, client_id, first_seen_at, id) WHERE kind = 'app' AND state = 'active';
CREATE INDEX notifications_app_expiry_idx ON notifications (expires_at, id) WHERE kind = 'app';
CREATE INDEX notifications_user_state_idx ON notifications (user_id, state);
CREATE INDEX notifications_payment_idx ON notifications (payment_kind, payment_id);
PRAGMA foreign_keys = ON;
```

`internal/infra/storage/migrations/pgsql/20261212000000.sql`:

```sql
-- Universal notifications: the low balance facts become nullable and the app
-- columns are added, so an app notification is one more kind in this table.
-- Altered in place: no stored value is rewritten.
-- The ALTERs take ACCESS EXCLUSIVE on notifications and the foreign key takes
-- SHARE ROW EXCLUSIVE on oauth_app_installs. A session already holding either
-- table must fail this migration fast (it is retried at the next boot) instead
-- of queueing every other reader and writer behind the waiting lock.
SET LOCAL lock_timeout = '5s';
ALTER TABLE notifications ALTER COLUMN account_id DROP NOT NULL;
ALTER TABLE notifications ALTER COLUMN payment_kind DROP NOT NULL;
ALTER TABLE notifications ALTER COLUMN payment_id DROP NOT NULL;
ALTER TABLE notifications ADD COLUMN client_id UUID DEFAULT NULL;
ALTER TABLE notifications ADD COLUMN approval_id UUID DEFAULT NULL;
ALTER TABLE notifications ADD COLUMN app_notification_id TEXT DEFAULT NULL;
ALTER TABLE notifications ADD COLUMN app_text TEXT DEFAULT NULL;
ALTER TABLE notifications ADD COLUMN app_path TEXT DEFAULT NULL;
ALTER TABLE notifications ADD COLUMN expires_at TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_shape_check CHECK (
        (kind = 'low_balance'
            AND account_id IS NOT NULL AND payment_kind IS NOT NULL AND payment_id IS NOT NULL
            AND client_id IS NULL AND approval_id IS NULL AND app_notification_id IS NULL
            AND app_text IS NULL AND app_path IS NULL AND expires_at IS NULL)
        OR
        (kind = 'app'
            AND state IN ('active', 'dismissed')
            AND account_id IS NULL AND payment_kind IS NULL AND payment_id IS NULL
            AND due_at_key = '' AND payment_date IS NULL AND amount IS NULL AND needed IS NULL
            AND client_id IS NOT NULL AND approval_id IS NOT NULL
            AND app_notification_id IS NOT NULL AND length(app_notification_id) BETWEEN 1 AND 200
            AND app_text IS NOT NULL AND length(app_text) BETWEEN 1 AND 200
            AND (app_path IS NULL OR (length(app_path) BETWEEN 1 AND 200 AND substr(app_path, 1, 1) = '/'))
            AND expires_at IS NOT NULL AND activated_at IS NOT NULL AND resolved_at IS NULL)
    );
ALTER TABLE notifications ADD CONSTRAINT notifications_app_install_fkey
    FOREIGN KEY (user_id, client_id) REFERENCES oauth_app_installs (user_id, client_id) ON DELETE CASCADE;
DROP INDEX notifications_identity_uniq;
CREATE UNIQUE INDEX notifications_identity_uniq ON notifications (user_id, payment_kind, payment_id, due_at_key) WHERE kind = 'low_balance';
CREATE UNIQUE INDEX notifications_app_identity_uniq ON notifications (user_id, client_id, app_notification_id) WHERE kind = 'app';
CREATE INDEX notifications_app_oldest_idx ON notifications (user_id, client_id, first_seen_at, id) WHERE kind = 'app' AND state = 'active';
CREATE INDEX notifications_app_expiry_idx ON notifications (expires_at, id) WHERE kind = 'app';
```

How the PostgreSQL file meets the runner (`applyMigration`, the branch without hoisting): the file is split into statements and each runs with `tx.ExecContext` on ONE `*sql.Tx`, followed by the version row, then `COMMIT`. `SET LOCAL` therefore covers every later statement of the file and ends with the transaction. A statement that fails returns the error from `migrate.Run`; the deferred `Rollback` undoes the whole file, the version is not recorded, the boot fails, and the next boot runs the file again from its first statement.

How the SQLite file meets the runner (`internal/infra/storage/migrate/migrate.go`, `applyMigration`): the two `PRAGMA foreign_keys` statements are removed from the body; `OFF` runs on a pinned connection before `BEGIN`; the rest runs in one transaction; `PRAGMA foreign_key_check` gates it before the version row is written; the connection's previous setting is restored afterwards whatever happened. With foreign keys off, `DROP TABLE notifications` deletes no delivery, and `notification_deliveries`' foreign key (which names `notifications`) binds to the renamed table again. It is written like the repository's other rebuilds (`20260730000000.sql`, `20261031000012.sql`): new table, copy, drop, rename, indexes, between the two PRAGMA lines.

### `internal/notification/repository.go` after Tasks 4 and 5

```go
type Repository interface {
	// Get reads a row of any kind: the common fields always, the facts of a
	// kind this build knows.
	Get(ctx context.Context, id vo.Id) (*model.Notification, error)
	LockRow(ctx context.Context, id vo.Id) error
	// Dismiss marks a row of any kind dismissed; not-found when it is gone.
	Dismiss(ctx context.Context, id vo.Id, now time.Time) error // Task 5

	ListLowBalance(ctx context.Context, userID vo.Id, states ...model.NotificationState) ([]*model.Notification, error)
	InsertLowBalance(ctx context.Context, n *model.Notification) error
	SaveLowBalance(ctx context.Context, n *model.Notification) error
	// DeleteLowBalanceCandidate removes the row only while it is still a candidate.
	DeleteLowBalanceCandidate(ctx context.Context, id vo.Id) error
	// UsersWithOpenLowBalance lists the users holding candidate or active warnings.
	UsersWithOpenLowBalance(ctx context.Context) ([]vo.Id, error)
	RekeyLowBalance(ctx context.Context, templateID vo.Id, dueAtKey string, txID vo.Id, now time.Time) error
	Purge(ctx context.Context, now time.Time) error

	// InsertDelivery, Deliveries, ClaimDelivery, FinishDelivery, HoldDelivery,
	// DueDeliveries, ExpireClaims, SkipPendingForDestination: unchanged.
}
```

`InsertLowBalance` and `SaveLowBalance` return `notification.ErrNotLowBalance` (new, `errors.New("notification is not a low balance warning")`) for a row whose `Kind` is anything else, before any SQL.

### `internal/notification/kind.go` (Task 6 adds `lifetime`; Task 7 adds the rest)

```go
// kindHandler is what the dispatcher needs from one kind of notification.
type kindHandler interface {
	// lifetime is when the notification stops being worth sending; ok is
	// false while it has none (never activated).
	lifetime(n *model.Notification) (end time.Time, ok bool)
	// snapshot reads, inside the caller's read snapshot and before the claim,
	// what prepare judges the notification by.
	snapshot(ctx context.Context, n *model.Notification, now time.Time) (any, error)
	// prepare runs inside the claim transaction, after the checks every kind
	// shares: the row lock, dismissed, the lifetime and the destination.
	prepare(ctx context.Context, p preparing) (verdict, error)
}

type preparing struct {
	n        *model.Notification
	dest     *model.Destination
	now      time.Time
	lifetime time.Time
	// snap is the handler's own snapshot, nil when the row was gone then.
	snap any
}

type verdictAction int

const (
	verdictSend verdictAction = iota
	verdictSkip
	verdictWait
)

type verdict struct {
	action verdictAction
	reason string    // verdictSkip: the delivery's error_kind
	next   time.Time // verdictWait: the next attempt
	msg    Message   // verdictSend
}

func sendMessage(msg Message) verdict
func skipDelivery(reason string) verdict
func waitUntil(next time.Time) verdict

// handlerOf answers nil for a kind this build does not handle, and for nil.
func (s *Service) handlerOf(n *model.Notification) kindHandler
// lifetimeOf is the one lifetime rule of hold, park, prepare and, through
// Message.Lifetime, retry. ok is false for an unhandled kind too.
func (s *Service) lifetimeOf(n *model.Notification) (end time.Time, ok bool)

// unhandledRecheck is how long a delivery of a kind this build has no handler
// for waits between looks: a build that handles the kind may hold the lease by then.
const unhandledRecheck = 15 * time.Minute

// unhandledEnd is when such a delivery stops being rescheduled and is
// skipped: the delivery lifetime counted from activation, or from first sight
// for a row never activated.
func unhandledEnd(n *model.Notification) time.Time

// unhandledWarnDue is whether the warning for kind may be logged at now: at
// most once a minute per kind. It records now when it answers true.
func (s *Service) unhandledWarnDue(kind model.NotificationKind, now time.Time) bool
// warnUnhandled logs WARN "notification kind not handled" (notification_id,
// kind) when unhandledWarnDue allows.
func (s *Service) warnUnhandled(n *model.Notification, now time.Time)
```

### Test fixture (Task 5)

```go
// internal/test/fixture/entities.go
// AppNotification seeds one notifications row of kind 'app'; the user's
// install of the client must exist. No production code writes such a row yet.
type AppNotification struct {
	ID, UserID, ClientID, ApprovalID string // ID "" = a new id
	State                            string // "" = "active"
	Key, Text                        string // "" = "k1", "Hello"
	FirstSeenAt, ExpiresAt           time.Time // zero = the builder's now, now + 7 days
}
func (b *Builder) AppNotification(n AppNotification) string
```

## File map

| File | Task | Change |
|---|---|---|
| `internal/notification/render_fixture_test.go` | 1 | new: the exact text and payload bytes at the sender boundary |
| `internal/infra/storage/migrations/{sqlite,pgsql}/20261212000000.sql` | 2 | new |
| `internal/infra/storage/migrations/migration_20261212_test.go`, `migration_20261212_pgsql_test.go` | 2 | new |
| `internal/infra/storage/migrations/migration_20260803_test.go`, `migration_20261115000100_test.go`, `migration_20261129000000_test.go` | 2 | `runThrough` and its two users |
| `internal/infra/storage/sqlc/query/{sqlite,pgsql}/notifications.sql` | 2, 5 | 21-column SELECTs (2); kind predicates, `DismissNotification` (5) |
| `internal/infra/storage/sqlc/gen/{sqlite,pgsql}/*` | 2, 5 | regenerated |
| `internal/notification/repo/repo.go` | 2, 4, 5 | pointers (2); renames (4); kind-aware hydration, guards, `Dismiss` (5) |
| `internal/notification/repo/{sqlite,pgsql}.go` | 5 | `DismissNotification` entry |
| `internal/notification/repo/upgrade_claims_test.go`, `upgrade_claims_pgsql_test.go` | 3 | new |
| `internal/infra/storage/sqliteimport/import_test.go` | 3 | one more test |
| `internal/notification/repository.go` | 4, 5 | renames; `Dismiss`, `ErrNotLowBalance` |
| `internal/notification/{reconcile,list,rekey,dispatch}.go`, every caller in tests, `internal/server/*_test.go`, `internal/test/apiparity/catalogue_notification.go` | 4 | renames only |
| `internal/model/notification.go` | 5 | the struct's comment |
| `internal/test/fixture/entities.go` | 5 | `AppNotification` |
| `internal/notification/repo/kind_integration_test.go`, `internal/notification/other_kind_test.go` | 5, 6 | new (`kind_test.go` already exists and is about ACCOUNT kinds; do not add to it) |
| `internal/notification/list.go` | 5 | `Dismiss` uses `repo.Dismiss` |
| `internal/notification/kind.go`, `kind_low_balance.go`, `kind_internal_test.go` | 6, 7 | new |
| `internal/notification/usecase.go` | 6 | `kinds` field and its one entry |
| `internal/notification/dispatch.go` | 6, 7 | `lifetimeOf`, the unhandled-kind hold and skip (6); the low-balance stretch moves out (7) |
| `internal/notification/dispatch_test.go` | 6 | one added field (`getGone`) on the test env, nothing else |
| `CLAUDE.md`, the spec | 8 | pointers and corrections |

## Review Focus

1. **A SQLite database opened as production opens it (foreign keys ON) must keep every delivery through the rebuild.** A dropped parent cascades when the PRAGMA lines are missing or not hoisted. Test `TestMigration20261212_KeepsNotificationsAndDeliveries` through the production opener, plus the mutation step, in Task 2.
2. **A SQLite database that already holds a dangling foreign key somewhere** must fail the migration whole and keep the old table, its rows and its deliveries, with foreign keys back on. Test `TestMigration20261212_RollsBackWholeOnAForeignKeyViolation` in Task 2.
3. **A row of a kind this build has no handler for** (an `app` row after a rollback from pull request 5, or during its deploy) must never be rendered as a payment, never crash the reconciler, the list, the purge or the dispatcher, never loop in `deferFailing`, never lose its external copies while a newer build could still send them, and never be rescheduled forever. Tests `TestRepo_GetReadsAnotherKindsCommonFields`, `TestReconcile_LeavesAnotherKindAlone`, `TestRepo_PurgeAndRekeyLeaveAnotherKind` (Task 5) and `TestDispatch_UnhandledKindIsHeldThenSkipped`, `TestDispatch_UnhandledKindBehindAnUnwrittenOutcomeIsHeld`, `TestDispatch_UnhandledKindDoesNotStarveLowBalance`, `TestDispatch_ServiceHoldOfAVanishedNotification` (Task 6).
4. **A delivery that was `sending` when the upgrade ran** must come out `sending`, and then become `unknown` (never `pending`, never sent again) once its claim expires. The migration test's exact dump (Task 2) and `TestRepo_ClaimSeededBeforeTheUpgradeExpiresToUnknown` (Task 3).
5. **A retained warning whose amounts and date were cleared** (NULL facts on a low-balance row) must migrate exactly and still hydrate. The seed row `unKept` (Task 2) and `TestRepo_LowBalanceRowWithClearedFactsHydrates` (Task 5).

---

### Task 1: Fixtures of the exact Telegram text and push payload bytes

Also read: Global Constraints and Decisions ("Fixtures sit at the sender boundary").

**Files:**
- Create: `internal/notification/render_fixture_test.go`

**Interfaces:**
- Consumes: the existing test harness (`newDispatchEnv`, `newPushEnv`, `e.link`, `e.device`, `e.dispatch`, `e.repo`, `e.names.labels`) in package `notification_test`.
- Produces: `TestFixture_TelegramText`, `TestFixture_PushPayload`, and the helper `pinWarning`. Task 4 changes ONE token in this file (`e.repo.Insert` -> `e.repo.InsertLowBalance`); no other task edits it, and its literals never change.

This task changes no production code. The test must PASS as written against the current code: the literals below were captured from it. If one fails, the harness was misread; do not edit a literal to make it pass, stop and report.

- [ ] **Step 1: Write the test file** exactly as follows (note the `&`, `<`, `>` escapes inside the raw-string payload literal: they are the six ASCII characters each, as `encoding/json` writes them).

```go
package notification_test

import (
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// What a recipient gets, byte for byte, at the sender boundary. These
// literals were captured before the worker became kind-aware: a change here
// is a change users see.

var (
	fixAccount = vo.MustParseId("0d000000-0000-7000-8000-0000000000a1")
	fixPayment = vo.MustParseId("0d000000-0000-7000-8000-0000000000b1")
	fixWarning = vo.MustParseId("0d000000-0000-7000-8000-0000000000c1")
)

// pinWarning gives the env one warning with fixed ids: a 120.5 debit on Dec 7
// against 50.25, promoted at 10:05 on Dec 5. The clock is UTC so the payload's
// expiry does not depend on the zone database.
func pinWarning(e *dispatchEnv, label notification.PaymentLabel) {
	e.t.Helper()
	e.loc = time.UTC
	e.users.locs[e.user] = time.UTC
	e.f.Account(fixture.Account{ID: fixAccount.String(), UserID: e.user.String(), Name: "Checking"})
	e.account = fixAccount
	e.facts.watched[e.user] = []notification.WatchedAccount{{ID: fixAccount, Name: "Checking", CurrencyID: vo.MustParseId(fixture.USD)}}
	e.addTx(model.TransactionTypeIncome, "50.25", date(2026, 12, 1), date(2026, 12, 1))
	e.facts.txs = append(e.facts.txs, notification.RealTx{
		ID: fixPayment, Type: model.TransactionTypeExpense, AccountID: fixAccount, Amount: vo.NewDecimal("120.5"),
		SpentAt: date(2026, 12, 7), CreatedAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), SortKey: "a0",
	})
	e.names.labels[fixPayment] = label
	seen := e.at(2026, 12, 5, 10, 0)
	day, amount, needed := date(2026, 12, 7), vo.NewDecimal("120.5"), vo.NewDecimal("70.25")
	if err := e.repo.Insert(e.ctx, &model.Notification{
		ID: fixWarning, UserID: e.user, AccountID: fixAccount,
		Kind: model.NotificationKindLowBalance, State: model.NotificationCandidate,
		PaymentKind: model.PaymentKindTransaction, PaymentID: fixPayment,
		PaymentDate: &day, Amount: &amount, Needed: &needed, FirstSeenAt: seen, UpdatedAt: seen,
	}); err != nil {
		e.t.Fatal(err)
	}
	e.reconcile(e.at(2026, 12, 5, 10, 5))
	if n := e.state(model.NotificationActive); !n.ID.Equal(fixWarning) {
		e.t.Fatalf("warning = %+v", n)
	}
}

func labelled(kind notification.NameKind, name string) notification.PaymentLabel {
	if name == "" {
		return notification.PaymentLabel{Kind: kind}
	}
	return notification.PaymentLabel{Kind: kind, Name: &name}
}

func TestFixture_TelegramText(t *testing.T) {
	for _, tc := range []struct {
		name, lang string
		inbox      bool
		label      notification.PaymentLabel
		want       string
	}{
		{
			"payment with the Inbox link", "en", true, labelled(notification.NameKindPayment, `R&D <Lab> "A"`),
			"Low balance ahead on Checking.\nR&D <Lab> \"A\": 120.50 USD, due on Dec 7.\nAdd 70.25 USD to cover it.\n\nOpen the Inbox: https://econumo.example/app/inbox",
		},
		{
			"named transfer, Inbox off", "ru", false, labelled(notification.NameKindTransfer, "Savings"),
			"Скоро не хватит денег на счёте Checking.\nПеревод на Savings: 120.50 USD, срок: 7 декабря.\nПополните счёт на 70.25 USD, чтобы покрыть платёж.",
		},
		{
			"unnamed transfer", "de", true, labelled(notification.NameKindTransfer, ""),
			"Niedriger Kontostand auf Checking absehbar.\nÜberweisung: 120.50 USD, fällig am 7. Dez.\nZahlen Sie 70.25 USD ein, um die Zahlung zu decken.\n\nPosteingang öffnen: https://econumo.example/app/inbox",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newDispatchEnv(t)
			e.users.langs[e.user] = tc.lang
			e.users.settings[e.user] = model.NotifySettings{LowBalance: true, Inbox: tc.inbox, From: 9, To: 22}
			link := e.link()
			pinWarning(e, tc.label)

			e.dispatch(e.at(2026, 12, 5, 10, 6))
			sent := e.client.Sent()
			if len(sent) != 1 {
				t.Fatalf("sent %d messages, want 1", len(sent))
			}
			if sent[0].ChatID != link.ChatID || sent[0].Text != tc.want {
				t.Fatalf("chat %d, text:\n%q\nwant:\n%q", sent[0].ChatID, sent[0].Text, tc.want)
			}
		})
	}
}

func TestFixture_PushPayload(t *testing.T) {
	for _, tc := range []struct {
		name, lang string
		label      notification.PaymentLabel
		want       string
	}{
		{
			"payment", "en", labelled(notification.NameKindPayment, `R&D <Lab> "A"`),
			`{"v":1,"tag":"0d000000-0000-7000-8000-0000000000c1","title":"Low balance","body":"Low balance ahead on Checking.\nR\u0026D \u003cLab\u003e \"A\": 120.50 USD, due on Dec 7.\nAdd 70.25 USD to cover it.","url":"/account/0d000000-0000-7000-8000-0000000000a1","expires":1796508000}`,
		},
		{
			"unnamed payment", "ru", labelled(notification.NameKindPayment, ""),
			`{"v":1,"tag":"0d000000-0000-7000-8000-0000000000c1","title":"Низкий остаток","body":"Скоро не хватит денег на счёте Checking.\nПлатёж: 120.50 USD, срок: 7 декабря.\nПополните счёт на 70.25 USD, чтобы покрыть платёж.","url":"/account/0d000000-0000-7000-8000-0000000000a1","expires":1796508000}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newPushEnv(t)
			e.users.langs[e.user] = tc.lang
			dev := e.device("phone", nil)
			pinWarning(e.dispatchEnv, tc.label)

			e.dispatch(e.at(2026, 12, 5, 10, 6))
			msgs := e.fake.Messages()
			if len(msgs) != 1 {
				t.Fatalf("sent %d messages, want 1", len(msgs))
			}
			// The window closes at 22:00, before the 24 hours since activation.
			if msgs[0].Endpoint != dev.Address || !msgs[0].Deadline.Equal(e.at(2026, 12, 5, 22, 0)) {
				t.Fatalf("endpoint %q, deadline %s", msgs[0].Endpoint, msgs[0].Deadline)
			}
			if got := string(msgs[0].Payload); got != tc.want {
				t.Fatalf("payload:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}
```

- [ ] **Step 2: Run it**

Run: `go test ./internal/notification/ -run 'TestFixture_' -v`
Expected: PASS, five subtests.

- [ ] **Step 3: Check it bites.** Temporarily change `"notifications.push.title"` to another key in `internal/notification/push_payload.go`, run the same command, see `TestFixture_PushPayload` FAIL, and restore the file (`git diff --stat` must show only the new test file).

- [ ] **Step 4: Commit**

```bash
git add internal/notification/render_fixture_test.go
git commit -m "test: exact Telegram text and push payload bytes of a low balance warning"
```

### Task 2: The migration, its proof, and the regenerated queries

**Reviewer: stronger model. Data-loss sensitive: a wrong rebuild deletes every delivery row and with it the record of what was already sent.**

Also read: Global Constraints, Decisions, "Where the code corrected the review or the spec" 1 to 3 and 7, and Shared contracts ("The migration").

**Files:**
- Create: `internal/infra/storage/migrations/sqlite/20261212000000.sql`, `internal/infra/storage/migrations/pgsql/20261212000000.sql`, `internal/infra/storage/migrations/migration_20261212_test.go`, `internal/infra/storage/migrations/migration_20261212_pgsql_test.go`
- Modify: `internal/infra/storage/migrations/migration_20260803_test.go` (add `runThrough`), `migration_20261115000100_test.go`, `migration_20261129000000_test.go`, `internal/infra/storage/sqlc/query/{sqlite,pgsql}/notifications.sql`, generated `internal/infra/storage/sqlc/gen/{sqlite,pgsql}/{models.go,notifications.sql.go}`, `internal/notification/repo/repo.go`

**Interfaces:**
- Consumes: nothing from Task 1.
- Produces: the schema of Shared contracts; `TestMigration20261212Pgsql_FailsCleanlyBehindALockAndAppliesAfter`; `sqlitegen.Notification` with 21 fields; `checkUniversalNotifications` and the `un…` id constants in package `migrations_test`; `runThrough(t *testing.T, db *sql.DB, version string)`.

- [ ] **Step 1: Write the failing tests.** `migration_20261212_test.go`:

```go
package migrations_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
)

const universalNotificationsVersion = "20261212000000"

// Opened like production (foreign keys ON): with them off, dropping the old
// table could not cascade and a migration without its PRAGMA lines would pass.
func TestMigration20261212_KeepsNotificationsAndDeliveries(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.New().Open(ctx, "file:universal_notifications?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	run := func(before string) {
		t.Helper()
		var ms []migrate.Migration
		for _, f := range migrations.SQLite() {
			if before == "" || f.Version < before {
				ms = append(ms, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
			}
		}
		if err := migrate.Run(ctx, db, ms, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
			t.Fatalf("migrations before %q: %v", before, err)
		}
	}
	run(universalNotificationsVersion)
	exact := func(col string) string { return "typeof(" + col + ") || ':' || quote(" + col + ")" }
	checkUniversalNotifications(t, db, func(q string) string { return q }, exact, func() { run("") })

	var fk int
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys after the migration = %d, err %v", fk, err)
	}
	got := indexNames(t, db, `SELECT name || CASE WHEN sql LIKE '%WHERE%' THEN ' partial' ELSE '' END FROM sqlite_master
		WHERE type = 'index' AND tbl_name = 'notifications' AND sql IS NOT NULL ORDER BY 1`)
	if !slices.Equal(got, notificationIndexes) {
		t.Fatalf("indexes = %v, want %v", got, notificationIndexes)
	}
	var leftovers int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE name = 'notifications_new' OR sql LIKE '%notifications_new%'`).Scan(&leftovers); err != nil || leftovers != 0 {
		t.Fatalf("notifications_new left in the schema: %d, err %v", leftovers, err)
	}
}

// A database that already holds a dangling foreign key anywhere fails the
// rebuild's foreign_key_check: the whole migration rolls back and the old
// table keeps its rows and deliveries.
func TestMigration20261212_RollsBackWholeOnAForeignKeyViolation(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.New().Open(ctx, "file:universal_notifications_rollback?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	set := func(before string) []migrate.Migration {
		var ms []migrate.Migration
		for _, f := range migrations.SQLite() {
			if before == "" || f.Version < before {
				ms = append(ms, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
			}
		}
		return ms
	}
	if err := migrate.Run(ctx, db, set(universalNotificationsVersion), migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
			VALUES ('` + unUser1 + `', '` + unUser1 + `', 'u@x.test', 'U', 'face:sky', 'x', 's', 'argon2id', '2026-12-01 10:00:00', '2026-12-01 10:00:00', TRUE)`,
		`INSERT INTO currencies (id, code, symbol, created_at) VALUES ('` + unCur + `', 'UNT', 'U', '2026-12-01 10:00:00')`,
		`INSERT INTO accounts (id, currency_id, user_id, name, type, icon, created_at, updated_at)
			VALUES ('` + unAcc1 + `', '` + unCur + `', '` + unUser1 + `', 'Checking', 0, 'wallet', '2026-12-01 10:00:00', '2026-12-01 10:00:00')`,
		`INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, first_seen_at, updated_at)
			VALUES ('` + unActive + `', '` + unUser1 + `', 'low_balance', 'active', '` + unAcc1 + `', 'transaction', '` + unTx1 + `', '2026-12-01 10:00:00', '2026-12-01 10:00:00')`,
		`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, next_attempt_at)
			VALUES ('` + unActive + `', '` + unTg1 + `', 'telegram', 'sent', '2026-12-01 10:00:00')`,
		`PRAGMA foreign_keys = OFF`,
		`INSERT INTO notification_destinations (id, user_id, provider, address, connected_at)
			VALUES ('` + unTg1 + `', '` + unUser2 + `', 'telegram', '1001', '2026-12-01 10:00:00')`,
		`PRAGMA foreign_keys = ON`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	err = migrate.Run(ctx, db, set(""), migrate.WithCommandRunner(migrate.NoCommands))
	if err == nil || !strings.Contains(err.Error(), "foreign_key_check") {
		t.Fatalf("migration over a dangling foreign key: %v", err)
	}
	for q, want := range map[string]int{
		`SELECT COUNT(*) FROM notifications`:                                                             1,
		`SELECT COUNT(*) FROM notification_deliveries`:                                                   1,
		`SELECT COUNT(*) FROM sqlite_master WHERE name = 'notifications_new'`:                            0,
		`SELECT COUNT(*) FROM pragma_table_info('notifications') WHERE name = 'client_id'`:               0,
		`SELECT COUNT(*) FROM schema_migrations WHERE version = '` + universalNotificationsVersion + `'`: 0,
		`SELECT foreign_keys FROM pragma_foreign_keys`:                                                   1,
	} {
		var n int
		if err := db.QueryRowContext(ctx, q).Scan(&n); err != nil || n != want {
			t.Errorf("%s = %d, want %d (err %v)", q, n, want, err)
		}
	}
}

var notificationIndexes = []string{
	"notifications_app_expiry_idx partial",
	"notifications_app_identity_uniq partial",
	"notifications_app_oldest_idx partial",
	"notifications_identity_uniq partial",
	"notifications_payment_idx",
	"notifications_user_state_idx",
}

// notificationDumps lists every column the tables had before the migration.
var notificationDumps = []struct {
	table, order string
	cols         []string
}{
	{"notifications", "id", []string{"id", "user_id", "kind", "state", "account_id", "payment_kind", "payment_id", "due_at_key", "payment_date", "amount", "needed", "first_seen_at", "activated_at", "resolved_at", "updated_at"}},
	{"notification_deliveries", "notification_id, destination_id", []string{"notification_id", "destination_id", "provider", "status", "attempts", "next_attempt_at", "claim_id", "claim_until", "error_kind", "sent_at"}},
	{"notification_destinations", "id", []string{"id", "user_id", "provider", "address", "sender_instance_id", "display_name", "data", "connected_at"}},
	{"notification_verifications", "id", []string{"id", "user_id", "provider", "stage", "secret_hash", "address", "sender_instance_id", "display_name", "attempts", "credentials_generation", "expires_at"}},
	{"notification_cursors", "provider, sender_instance_id", []string{"provider", "sender_instance_id", "update_offset", "offset_updated_at"}},
	{"notification_worker_lease", "id", []string{"id", "owner", "generation", "expires_at"}},
}

const (
	unUser1   = "0c000000-0000-7000-8000-000000000001"
	unUser2   = "0c000000-0000-7000-8000-000000000002"
	unCur     = "0c000000-0000-7000-8000-000000000010"
	unAcc1    = "0c000000-0000-7000-8000-000000000011"
	unAcc2    = "0c000000-0000-7000-8000-000000000012"
	unTx1     = "0c000000-0000-7000-8000-000000000021"
	unTx2     = "0c000000-0000-7000-8000-000000000022"
	unTx3     = "0c000000-0000-7000-8000-000000000023"
	unTpl1    = "0c000000-0000-7000-8000-000000000031"
	unTpl2    = "0c000000-0000-7000-8000-000000000032"
	unTg1     = "0c000000-0000-7000-8000-000000000041"
	unPush1   = "0c000000-0000-7000-8000-000000000042"
	unPush2   = "0c000000-0000-7000-8000-000000000043"
	unTg2     = "0c000000-0000-7000-8000-000000000044"
	unGone    = "0c000000-0000-7000-8000-000000000049"
	unCand    = "0c000000-0000-7000-8000-000000000051"
	unActive  = "0c000000-0000-7000-8000-000000000052"
	unActive2 = "0c000000-0000-7000-8000-000000000053"
	unRes     = "0c000000-0000-7000-8000-000000000054"
	unDis     = "0c000000-0000-7000-8000-000000000055"
	unKept    = "0c000000-0000-7000-8000-000000000056"
	unVerif   = "0c000000-0000-7000-8000-000000000061"
	unClient  = "0c000000-0000-7000-8000-000000000071"
	unApprove = "0c000000-0000-7000-8000-000000000072"
	unAppRow  = "0c000000-0000-7000-8000-000000000081"
)

// checkUniversalNotifications is shared with the PostgreSQL twin
// (enginecompare tag). exact renders one column so that a change of value or
// of storage type shows.
func checkUniversalNotifications(t *testing.T, db *sql.DB, rebind func(string) string, exact func(col string) string, migrate func()) {
	t.Helper()
	ctx := context.Background()
	exec := func(q string, args ...any) error {
		_, err := db.ExecContext(ctx, rebind(q), args...)
		return err
	}
	mustExec := func(q string, args ...any) {
		t.Helper()
		if err := exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	count := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, rebind(q), args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	dump := func() []string {
		t.Helper()
		var out []string
		for _, d := range notificationDumps {
			parts := make([]string, len(d.cols))
			for i, c := range d.cols {
				parts[i] = "'" + c + "=' || coalesce(" + exact(c) + ", 'NULL')"
			}
			rows, err := db.QueryContext(ctx, "SELECT "+strings.Join(parts, " || ' ' || ")+" FROM "+d.table+" ORDER BY "+d.order)
			if err != nil {
				t.Fatalf("dump %s: %v", d.table, err)
			}
			n := 0
			for rows.Next() {
				var line string
				if err := rows.Scan(&line); err != nil {
					t.Fatal(err)
				}
				out = append(out, d.table+": "+line)
				n++
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
			rows.Close()
			if n == 0 {
				t.Fatalf("no seeded rows in %s", d.table)
			}
		}
		return out
	}

	const ts = "'2026-12-01 10:00:00'"
	for i, u := range []string{unUser1, unUser2} {
		mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
			VALUES (?, ?, ?, 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, u, u, fmt.Sprintf("u%d@x.test", i))
	}
	mustExec(`INSERT INTO currencies (id, code, symbol, created_at) VALUES (?, 'UNT', 'U', `+ts+`)`, unCur)
	for _, a := range []string{unAcc1, unAcc2} {
		mustExec(`INSERT INTO accounts (id, currency_id, user_id, name, type, icon, created_at, updated_at)
			VALUES (?, ?, ?, 'Checking', 0, 'wallet', `+ts+`, `+ts+`)`, a, unCur, unUser1)
	}
	dest := func(id, user, provider, address, instance, data string) {
		mustExec(`INSERT INTO notification_destinations (id, user_id, provider, address, sender_instance_id, display_name, data, connected_at)
			VALUES (?, ?, ?, ?, ?, 'Phone', ?, `+ts+`)`, id, user, provider, address, instance, data)
	}
	dest(unTg1, unUser1, "telegram", "1001", "42", "{}")
	// Odd spacing and key order: the stored text takes part in compare-and-set.
	dest(unPush1, unUser1, "webpush", "https://push.example/a", "key1", `{"auth": "YQ",  "p256dh":"cA","sessionId":"0c000000-0000-7000-8000-0000000000aa"}`)
	dest(unPush2, unUser1, "webpush", "https://push.example/b", "key1", `{"p256dh":"cA","auth":"YQ","failures":2,"expired":true}`)
	dest(unTg2, unUser2, "telegram", "1002", "42", "{}")

	note := func(id, user, state, account, paymentKind, paymentID, dueAtKey, facts, activated, resolved string) {
		mustExec(`INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at)
			VALUES (?, ?, 'low_balance', ?, ?, ?, ?, ?, `+facts+`, '2026-12-01 09:00:00', `+activated+`, `+resolved+`, `+ts+`)`,
			id, user, state, account, paymentKind, paymentID, dueAtKey)
	}
	note(unCand, unUser1, "candidate", unAcc1, "transaction", unTx1, "", "'2026-12-03 00:00:00', 120, 70", "NULL", "NULL")
	note(unActive, unUser1, "active", unAcc1, "recurring", unTpl1, "2026-12-04", "'2026-12-04 00:00:00', 120.5, 69.99999999", "'2026-12-01 09:05:00'", "NULL")
	// The same payment warns a second recipient.
	note(unActive2, unUser2, "active", unAcc1, "recurring", unTpl1, "2026-12-04", "'2026-12-04 00:00:00', 120.5, 69.99999999", "'2026-12-01 09:06:00'", "NULL")
	note(unRes, unUser1, "resolved", unAcc2, "transaction", unTx2, "", "'2026-12-02 00:00:00', 0.001, 0.00000001", "'2026-12-01 09:05:00'", "'2026-12-01 09:30:00'")
	note(unDis, unUser1, "dismissed", unAcc2, "transaction", unTx3, "", "'2026-12-03 00:00:00', 15, 5", "'2026-12-01 09:05:00'", "NULL")
	// Retention cleared the facts and kept the identity.
	note(unKept, unUser1, "resolved", unAcc1, "recurring", unTpl2, "2026-08-01", "NULL, NULL, NULL", "'2026-08-01 09:05:00'", "'2026-08-01 10:00:00'")

	delivery := func(notification, destination, provider, status string, attempts int, next, claimID, claimUntil, errorKind, sentAt string) {
		mustExec(`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, attempts, next_attempt_at, claim_id, claim_until, error_kind, sent_at)
			VALUES (?, ?, ?, ?, ?, `+next+`, ?, `+claimUntil+`, ?, `+sentAt+`)`, notification, destination, provider, status, attempts, claimID, errorKind)
	}
	delivery(unActive, unTg1, "telegram", "sent", 1, "'2026-12-01 09:05:00'", "claim-1", "NULL", "", "'2026-12-01 09:05:07'")
	delivery(unActive, unPush1, "webpush", "pending", 2, "'2026-12-01 10:20:00'", "claim-2", "NULL", "temporary", "NULL")
	delivery(unActive, unPush2, "webpush", "sending", 0, "'2026-12-01 09:05:00'", "claim-3", "'2026-12-01 10:02:00'", "", "NULL")
	// History of a destination that was removed: there is no destination foreign key.
	delivery(unActive, unGone, "telegram", "skipped", 0, "'2026-12-01 09:05:00'", "", "NULL", "", "NULL")
	delivery(unActive2, unTg2, "telegram", "unknown", 1, "'2026-12-01 09:06:00'", "claim-4", "NULL", "claim_expired", "NULL")
	delivery(unRes, unTg1, "telegram", "failed", 1, "'2026-12-01 09:05:00'", "claim-5", "NULL", "permanent", "NULL")
	delivery(unDis, unPush1, "webpush", "skipped", 0, "'2026-12-01 09:05:00'", "claim-6", "NULL", "dismissed", "NULL")

	mustExec(`INSERT INTO notification_verifications (id, user_id, provider, stage, secret_hash, address, sender_instance_id, display_name, attempts, credentials_generation, expires_at)
		VALUES (?, ?, 'telegram', 'challenge', 'hash', '1003', '42', 'Chat', 2, 3, '2026-12-01 10:10:00')`, unVerif, unUser2)
	mustExec(`INSERT INTO notification_cursors (provider, sender_instance_id, update_offset, offset_updated_at) VALUES ('telegram', '42', 123456789012, ` + ts + `)`)
	// Held far in the future: nothing may move the fixture.
	mustExec(`UPDATE notification_worker_lease SET owner = 'another-process', generation = 7, expires_at = '2099-01-01 00:00:00' WHERE id = 1`)

	before := dump()
	migrate()
	if after := dump(); !slices.Equal(before, after) {
		t.Fatalf("rows changed by the migration:\nbefore %s\nafter  %s", strings.Join(before, "\n       "), strings.Join(after, "\n       "))
	}
	// A second boot applies nothing.
	migrate()
	if after := dump(); !slices.Equal(before, after) {
		t.Fatalf("rows changed by a second run:\nbefore %s\nafter  %s", strings.Join(before, "\n       "), strings.Join(after, "\n       "))
	}
	if n := count(`SELECT COUNT(*) FROM notifications WHERE client_id IS NULL AND approval_id IS NULL AND app_notification_id IS NULL
		AND app_text IS NULL AND app_path IS NULL AND expires_at IS NULL`); n != 6 {
		t.Fatalf("rows with empty app columns: %d, want 6", n)
	}

	// The shape per kind. No Go code writes an app row in this pull request.
	mustExec(`INSERT INTO oauth_clients (id, name, redirect_uris, created_at, owner_user_id, is_global) VALUES (?, 'App', '[]', `+ts+`, ?, FALSE)`, unClient, unUser1)
	mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, approved_access, approved_notifications, approval_id, approved_at, created_at, updated_at)
		VALUES (?, ?, 'approved', 'https://app.example', 'read', TRUE, ?, `+ts+`, `+ts+`, `+ts+`)`, unUser1, unClient, unApprove)
	app := func(id, user, state, key, text, path, expires, activated string, account any) error {
		return exec(`INSERT INTO notifications (id, user_id, kind, state, account_id, client_id, approval_id, app_notification_id, app_text, app_path, expires_at, first_seen_at, activated_at, updated_at)
			VALUES (?, ?, 'app', ?, ?, ?, ?, ?, ?, `+path+`, `+expires+`, `+ts+`, `+activated+`, `+ts+`)`, id, user, state, account, unClient, unApprove, key, text)
	}
	const exp = "'2026-12-08 10:00:00'"
	refused := map[string]error{
		"a candidate app row":    app(unAppRow, unUser1, "candidate", "k", "Hi", "NULL", exp, ts, nil),
		"an app row on account":  app(unAppRow, unUser1, "active", "k", "Hi", "NULL", exp, ts, unAcc1),
		"an empty text":          app(unAppRow, unUser1, "active", "k", "", "NULL", exp, ts, nil),
		"a text of 201":          app(unAppRow, unUser1, "active", "k", strings.Repeat("é", 201), "NULL", exp, ts, nil),
		"an empty app key":       app(unAppRow, unUser1, "active", "", "Hi", "NULL", exp, ts, nil),
		"a relative path":        app(unAppRow, unUser1, "active", "k", "Hi", "'inbox'", exp, ts, nil),
		"no expiry":              app(unAppRow, unUser1, "active", "k", "Hi", "NULL", "NULL", ts, nil),
		"never activated":        app(unAppRow, unUser1, "active", "k", "Hi", "NULL", exp, "NULL", nil),
		"a user with no install": app(unAppRow, unUser2, "active", "k", "Hi", "NULL", exp, ts, nil),
		"a low balance row with an app text": exec(`INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, app_text, first_seen_at, updated_at)
			VALUES (?, ?, 'low_balance', 'candidate', ?, 'transaction', ?, 'Hi', `+ts+`, `+ts+`)`, unAppRow, unUser1, unAcc1, unAppRow),
		"a low balance row with no account": exec(`INSERT INTO notifications (id, user_id, kind, state, payment_kind, payment_id, first_seen_at, updated_at)
			VALUES (?, ?, 'low_balance', 'candidate', 'transaction', ?, `+ts+`, `+ts+`)`, unAppRow, unUser1, unAppRow),
		"an unknown kind": exec(`INSERT INTO notifications (id, user_id, kind, state, first_seen_at, updated_at)
			VALUES (?, ?, 'other', 'active', `+ts+`, `+ts+`)`, unAppRow, unUser1),
		"a second low balance row of one identity": exec(`INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, first_seen_at, updated_at)
			VALUES (?, ?, 'low_balance', 'candidate', ?, 'transaction', ?, `+ts+`, `+ts+`)`, unAppRow, unUser1, unAcc1, unTx1),
	}
	for what, err := range refused {
		if err == nil {
			t.Errorf("%s was stored", what)
		}
	}
	if err := app(unAppRow, unUser1, "active", "k", strings.Repeat("é", 200), "'/inbox'", exp, ts, nil); err != nil {
		t.Fatalf("a valid app row: %v", err)
	}
	if err := app(unApprove, unUser1, "dismissed", "k", "Hi", "NULL", exp, ts, nil); err == nil {
		t.Error("a second row of one app key was stored")
	}
	mustExec(`INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, next_attempt_at) VALUES (?, ?, 'telegram', 'pending', `+ts+`)`, unAppRow, unTg1)
	lowBalance := count(`SELECT COUNT(*) FROM notifications WHERE kind = 'low_balance'`)
	mustExec(`DELETE FROM oauth_app_installs WHERE user_id = ? AND client_id = ?`, unUser1, unClient)
	if n := count(`SELECT COUNT(*) FROM notifications WHERE kind = 'app'`); n != 0 {
		t.Fatalf("app rows after their install went: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM notification_deliveries WHERE notification_id = ?`, unAppRow); n != 0 {
		t.Fatalf("deliveries of a removed app row: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM notifications WHERE kind = 'low_balance'`); n != lowBalance {
		t.Fatalf("low balance rows after an install went: %d, want %d", n, lowBalance)
	}
	// Deliveries still hang off their notification after the rebuild.
	mustExec(`DELETE FROM accounts WHERE id = ?`, unAcc2)
	if n := count(`SELECT COUNT(*) FROM notification_deliveries WHERE notification_id IN (?, ?)`, unRes, unDis); n != 0 {
		t.Fatalf("deliveries of a deleted account's warnings: %d", n)
	}
}
```

`migration_20261212_pgsql_test.go`:

```go
//go:build enginecompare

package migrations_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/pgsql"
)

func TestMigration20261212Pgsql_KeepsNotificationsAndDeliveries(t *testing.T) {
	url := os.Getenv("DATABASE_TEST_PGSQL_URL")
	if url == "" {
		t.Skip("DATABASE_TEST_PGSQL_URL not set")
	}
	db, err := pgsql.OpenDB(url)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	const schema = "test_migration_20261212"
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %[1]s CASCADE; CREATE SCHEMA %[1]s; SET search_path TO %[1]s`, schema)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
		_ = db.Close()
	})
	run := func(before string) {
		t.Helper()
		var ms []migrate.Migration
		for _, f := range migrations.Pgsql() {
			if before == "" || f.Version < before {
				ms = append(ms, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
			}
		}
		if err := migrate.Run(ctx, db, ms, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
			t.Fatalf("migrations before %q: %v", before, err)
		}
	}
	run(universalNotificationsVersion)
	rebind := func(q string) string {
		var b strings.Builder
		n := 0
		for _, r := range q {
			if r == '?' {
				n++
				fmt.Fprintf(&b, "$%d", n)
				continue
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	exact := func(col string) string { return "pg_typeof(" + col + ")::text || ':' || " + col + "::text" }
	checkUniversalNotifications(t, db, rebind, exact, func() { run("") })

	got := indexNames(t, db, `SELECT indexname || CASE WHEN indexdef LIKE '%WHERE%' THEN ' partial' ELSE '' END FROM pg_indexes
		WHERE schemaname = '`+schema+`' AND tablename = 'notifications' AND indexname <> 'notifications_pkey' ORDER BY 1`)
	if !slices.Equal(got, notificationIndexes) {
		t.Fatalf("indexes = %v, want %v", got, notificationIndexes)
	}
}

// A session that holds notifications makes the migration give up at its lock
// timeout with nothing applied; the next run, with the session gone, applies it.
func TestMigration20261212Pgsql_FailsCleanlyBehindALockAndAppliesAfter(t *testing.T) {
	url := os.Getenv("DATABASE_TEST_PGSQL_URL")
	if url == "" {
		t.Skip("DATABASE_TEST_PGSQL_URL not set")
	}
	db, err := pgsql.OpenDB(url)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	const schema = "test_migration_20261212_lock"
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %[1]s CASCADE; CREATE SCHEMA %[1]s; SET search_path TO %[1]s`, schema)); err != nil {
		t.Fatal(err)
	}
	blocker, err := pgsql.OpenDB(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = blocker.Close()
		_, _ = db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
		_ = db.Close()
	})
	var before, all []migrate.Migration
	for _, f := range migrations.Pgsql() {
		m := migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command}
		all = append(all, m)
		if f.Version < universalNotificationsVersion {
			before = append(before, m)
		}
	}
	if err := migrate.Run(ctx, db, before, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatal(err)
	}
	state := func() (appColumns, recorded int, accountNullable string) {
		t.Helper()
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.columns
			WHERE table_schema = $1 AND table_name = 'notifications' AND column_name IN ('client_id', 'approval_id', 'app_notification_id', 'app_text', 'app_path', 'expires_at')`, schema).Scan(&appColumns); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRowContext(ctx, `SELECT is_nullable FROM information_schema.columns
			WHERE table_schema = $1 AND table_name = 'notifications' AND column_name = 'account_id'`, schema).Scan(&accountNullable); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations WHERE version = $1`, universalNotificationsVersion).Scan(&recorded); err != nil {
			t.Fatal(err)
		}
		return appColumns, recorded, accountNullable
	}

	held, err := blocker.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := held.ExecContext(ctx, `LOCK TABLE `+schema+`.notifications IN ACCESS SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	err = migrate.Run(ctx, db, all, migrate.WithCommandRunner(migrate.NoCommands))
	if err == nil || !strings.Contains(err.Error(), "lock timeout") {
		t.Fatalf("migration behind a held lock: err = %v, want a lock timeout", err)
	}
	if cols, recorded, nullable := state(); cols != 0 || recorded != 0 || nullable != "NO" {
		t.Fatalf("after the refused run: app columns=%d recorded=%d account_id nullable=%s, want nothing applied", cols, recorded, nullable)
	}

	if err := held.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Run(ctx, db, all, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatalf("migration with the lock gone: %v", err)
	}
	if cols, recorded, nullable := state(); cols != 6 || recorded != 1 || nullable != "YES" {
		t.Fatalf("after the retry: app columns=%d recorded=%d account_id nullable=%s", cols, recorded, nullable)
	}
}
```

The seed covers the spec's list: each notification state (`unCand`, `unActive`, `unRes`, `unDis`); each delivery status (pending, sending, sent, unknown, failed, skipped); both payment identities (transactions with `due_at_key = ''`, recurring occurrences with a date key); two recipients of one payment (`unActive`, `unActive2`); Telegram plus two push destinations for one notification; history of a destination that is gone (`unGone`); attempts above zero, claim ids, a claim deadline, error kinds, a sent time, a deferred attempt; a retained row with cleared facts (`unKept`); raw destination `data` with odd spacing; a verification, a cursor and a lease held until 2099.

- [ ] **Step 2: Run them to see them fail**

Run: `go test ./internal/infra/storage/migrations/ -run 'TestMigration20261212'`
(The PostgreSQL twin, including the lock test, runs in Step 9: it needs the build tag and the database.)
Expected: FAIL. `…KeepsNotificationsAndDeliveries` fails at the query naming `client_id` (`no such column`); `…RollsBackWhole…` fails because the run returns no error.

- [ ] **Step 3: Add the two migration files** with exactly the SQL of Shared contracts. Check: ASCII only (`LC_ALL=C grep -nP '[^\x00-\x7F]' internal/infra/storage/migrations/*/20261212000000.sql` prints nothing); no `;` alone on a line.

- [ ] **Step 4: Add `runThrough`** to `migration_20260803_test.go`, next to `runAll`:

```go
// runThrough applies the migrations up to and including version. A test whose
// seed leaves foreign keys dangling stops there: a later rebuild migration
// checks the whole database's foreign keys.
func runThrough(t *testing.T, db *sql.DB, version string) {
	t.Helper()
	var upTo []migrate.Migration
	for _, f := range migrations.SQLite() {
		if f.Version <= version {
			upTo = append(upTo, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
		}
	}
	if err := migrate.Run(context.Background(), db, upTo, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatalf("target migration: %v", err)
	}
}
```

In `TestMigration20261115000100ReplacesAnEarlierDebtShape` replace its `runAll(t, db)` with `runThrough(t, db, debtsVersion)`; in `TestMigration20261129000000BackfillsAssignedBy` replace `runAll(t, db)` with `runThrough(t, db, "20261129000000")`. Change nothing else in those tests. (`TestMigration20261115000100CreatesTheDebtTables` keeps `runAll`: it seeds nothing.)

- [ ] **Step 5: Make the queries return the whole row.** In BOTH `query/sqlite/notifications.sql` and `query/pgsql/notifications.sql`, the SELECT list of `GetNotification`, `ListNotificationsByUser` and `ListNotificationsByUserStates` becomes, in this order:

```sql
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, client_id, approval_id, app_notification_id, app_text, app_path, expires_at
```

Nothing else in those files changes in this task. Run `sqlc generate` (Commands). Expected: `git diff --stat internal/infra/storage/sqlc/gen` shows only `models.go` and `notifications.sql.go` in each engine; both `Notification` structs are identical; the three queries still return `Notification` (no `GetNotificationRow` type appears).

- [ ] **Step 6: The smallest adaptation of `internal/notification/repo/repo.go`**, so the tree builds and behaves as before (kind-aware hydration is Task 5):
  - `Insert` and `Save`: `AccountID`, `PaymentKind`, `PaymentID` are passed as pointers to the same strings.
  - `Rekey`: `PaymentID` and `PaymentID_2` of the three parameter structs are passed as pointers.
  - `hydrateNotification`: if any of `row.AccountID`, `row.PaymentKind`, `row.PaymentID` is nil, return `errors.New("notification row without its low balance facts")`; otherwise dereference and continue as today.
  - One unexported helper `func ptr(s string) *string { return &s }` if no equivalent exists in the package.

- [ ] **Step 7: Run on SQLite**

Run: `go build ./... && go vet ./internal/notification/... ./internal/infra/storage/... && go test ./internal/infra/storage/migrations/ ./internal/infra/storage/migrate/ ./internal/notification/... ./internal/infra/storage/sqliteimport/`
Expected: PASS, including Task 1's fixtures.

- [ ] **Step 8: The mutation check.** Delete the two `PRAGMA foreign_keys` lines from the SQLite migration, run `go test ./internal/infra/storage/migrations/ -run 'TestMigration20261212_Keeps'`. Expected: FAIL with `no seeded rows in notification_deliveries`. Restore the two lines (`git diff` on the file must be empty against the Step 3 content) and run again: PASS. Write the observed failure line in the task report.

- [ ] **Step 9: Run on PostgreSQL** with the pgsql command for `./internal/infra/storage/migrations/ ./internal/infra/storage/sqliteimport/ ./internal/notification/repo/ ./internal/notification/`.
Expected: PASS. Then `-run 'TestMigration20261212' -v` on `./internal/infra/storage/migrations/` with the same command: both `TestMigration20261212Pgsql_KeepsNotificationsAndDeliveries` and `TestMigration20261212Pgsql_FailsCleanlyBehindALockAndAppliesAfter` RUN (not skipped) and pass; the lock test takes a little over 5 seconds, the migration's own timeout. Prove the lock test bites: delete the `SET LOCAL lock_timeout` line, run it with `-timeout 60s`, see it hang until the test timeout kills it (the migration waits for the lock), and restore the line.

- [ ] **Step 10: Guards.** Three separate commands, each must PASS: `go test ./internal/test/archtest/` (no `-run` filter: the architecture test is `TestDependencyRule`); `go test ./internal/infra/storage/migrations/` (the whole package: version parity of the two engines and every migration test); `(cd internal/infra/storage/sqlc && ~/go/bin/sqlc generate) && git diff --exit-code -- internal/infra/storage/sqlc/gen` after the generated files are staged (`git add internal/infra/storage/sqlc/gen` first: the command then proves a second generation changes nothing). `git status --short internal/test` is empty (no golden moved).

- [ ] **Step 11: Commit**

```bash
git add internal/infra/storage internal/notification/repo/repo.go
git commit -m "feat: notifications table takes a second kind (migration 20261212000000 on both engines)"
```

### Task 3: Behaviour after the upgrade

Also read: Global Constraints; Review Focus 4.

**Files:**
- Create: `internal/notification/repo/upgrade_claims_test.go`, `internal/notification/repo/upgrade_claims_pgsql_test.go`
- Modify: `internal/infra/storage/sqliteimport/import_test.go`

**Interfaces:**
- Consumes: migration `20261212000000` (Task 2); `notificationrepo.NewRepo(driver, tx)`, `Repo.ExpireClaims`, `backend.NewTxManager`.
- Produces: tests only.

This task adds no production code. Its tests pass as soon as they are written (Task 2 made them true); the "fail first" check is the mutation in Step 2.

- [ ] **Step 1: Write the tests.**

`upgrade_claims_test.go` (package `repo_test`, no build tag) holds a shared check and the SQLite test; the PostgreSQL twin (`//go:build enginecompare`) builds its own schema `test_upgrade_claims` exactly as `migration_20261212_pgsql_test.go` does and calls the same check.

```go
// checkClaimSurvivesTheUpgrade seeds, on a schema migrated to just before
// 20261212000000, one user, one currency, one account, one active low balance
// notification and three deliveries of it:
//   A: status 'sending', claim_id 'claim-a', claim_until '2026-12-01 10:02:00', attempts 1
//   B: status 'sending', claim_id 'claim-b', claim_until '2026-12-01 10:30:00', attempts 0
//   C: status 'pending', claim_id '', attempts 2, next_attempt_at '2026-12-01 10:20:00'
// then calls migrate(), then repo.ExpireClaims(ctx, 2026-12-01 10:05:00 UTC), and asserts:
//   A: status 'unknown', error_kind 'claim_expired', claim_until NULL, claim_id 'claim-a', attempts 1, sent_at NULL
//   B: status 'sending', claim_id 'claim-b', claim_until unchanged
//   C: status 'pending', attempts 2, next_attempt_at unchanged
func checkClaimSurvivesTheUpgrade(t *testing.T, db *sql.DB, driver string, rebind func(string) string, migrate func())

func TestRepo_ClaimSeededBeforeTheUpgradeExpiresToUnknown(t *testing.T) // sqlite.New().Open(ctx, "file:upgrade_claims?mode=memory&cache=shared"), driver "sqlite"
func TestRepoPgsql_ClaimSeededBeforeTheUpgradeExpiresToUnknown(t *testing.T) // pgsql.OpenDB(url), SetMaxOpenConns(1), driver "postgresql"
```

The repo under test is `notificationrepo.NewRepo(driver, backend.NewTxManager(db))`. Seed with the same INSERT statements as `checkUniversalNotifications` (users, currencies, accounts, notifications, notification_deliveries; copy their column lists).

`sqliteimport/import_test.go`, modelled on the file's `oauth_app_installs` test: `TestImport_CopiesNotifications` — a source SQLite database (already fully migrated by `dbtest`) with one low-balance notification (amount `120.5`, needed `69.99999999`, the six app columns NULL) and one `sent` delivery of it copies to PostgreSQL with the same values, the app columns still NULL. It is PostgreSQL-only like its neighbours (same build tag and skip rule as the tests around it).

- [ ] **Step 2: Run** `go test ./internal/notification/repo/ -run 'ClaimSeededBeforeTheUpgrade' -v` — Expected: PASS. Then prove it bites: in the test, change the expected status of A to `pending`, see it FAIL, restore.

- [ ] **Step 3: Run on PostgreSQL** with the pgsql command for `./internal/notification/repo/ ./internal/infra/storage/sqliteimport/` with `-run 'ClaimSeededBeforeTheUpgrade|CopiesNotifications' -v`. Expected: PASS, none skipped.

- [ ] **Step 4: Commit**

```bash
git add internal/notification/repo/upgrade_claims_test.go internal/notification/repo/upgrade_claims_pgsql_test.go internal/infra/storage/sqliteimport/import_test.go
git commit -m "test: a claim in flight during the notifications upgrade expires to unknown; data import copies notifications"
```

### Task 4: Low-balance repository operations are named as such (rename only)

Also read: Global Constraints; Decisions ("Renames"); Shared contracts (`repository.go`).

**Files:**
- Modify: `internal/notification/repository.go`, `internal/notification/repo/repo.go`, `internal/notification/{reconcile,list,rekey}.go`, every test file the compiler names (expected: `internal/notification/*_test.go`, `internal/notification/api/list_test.go`, `internal/notification/repo/*_test.go`, `internal/server/glue_notification_facts_test.go`, `internal/server/glue_notification_recipients_test.go`, `internal/server/notification_sweep_pgsql_test.go`, `internal/test/apiparity/catalogue_notification.go`)

**Interfaces:**
- Consumes: nothing new.
- Produces: the six renamed methods of Shared contracts on `notification.Repository` and `*notificationrepo.Repo`. No signature changes, no body changes.

A rename-only commit: the reviewer checks that every changed line differs only by one of the six names. That is what keeps the existing tests valid as proof for the tasks after it.

- [ ] **Step 1: Rename** the six methods in the interface and on `*Repo`: `ListForUser` -> `ListLowBalance`, `Insert` -> `InsertLowBalance`, `Save` -> `SaveLowBalance`, `DeleteCandidate` -> `DeleteLowBalanceCandidate`, `UsersWithOpenRows` -> `UsersWithOpenLowBalance`, `Rekey` -> `RekeyLowBalance`. Move the interface's method comments with them.

- [ ] **Step 2: Let the compiler list the callers.** Run `go build ./... && go vet ./...` and, for files behind the build tag, `go vet -tags enginecompare ./internal/notification/... ./internal/server/...`. Fix each reported call site by changing the method name only. Do not use a blind text replace for `.Insert(` or `.Save(`: other repositories have methods of those names. Two test names follow their subject: `TestRepo_ListForUserFiltersStates` -> `TestRepo_ListLowBalanceFiltersStates`, `TestRepo_UsersWithOpenRows` -> `TestRepo_UsersWithOpenLowBalance`.

- [ ] **Step 3: Verify the diff is rename-only.** `git diff -U0 | grep '^[-+]' | grep -v '^[-+][-+]' | sed -E 's/ListLowBalance|ListForUser/X/g; s/InsertLowBalance|Insert\b/X/g; s/SaveLowBalance|Save\b/X/g; s/DeleteLowBalanceCandidate|DeleteCandidate/X/g; s/UsersWithOpenLowBalance|UsersWithOpenRows/X/g; s/RekeyLowBalance|Rekey\b/X/g; s/^[-+]//' | sort | uniq -c | awk '$1 % 2 == 1'` prints nothing but re-wrapped comment lines (every changed line appears once removed and once added after the names are masked).

- [ ] **Step 4: Run** `go test ./internal/notification/... ./internal/server/ -run 'Notification|Fixture|Repo|Dispatch|Reconcile|List|Dismiss|Rekey|Push|Worker|Lease' ` and `go test ./internal/test/apiparity/ -run 'Guard'`. Expected: PASS. `git status --short internal/test/apiparity/testdata` empty.

- [ ] **Step 5: Commit**

```bash
git add -A internal/notification internal/server internal/test/apiparity/catalogue_notification.go
git commit -m "refactor: low balance repository operations are named as such"
```

### Task 5: Kind-scoped SQL, kind-aware hydration and common dismissal

**Reviewer: stronger model. Data-loss sensitive: this task edits the DELETE and UPDATE statements of the purge and the rekey.**

Also read: Global Constraints; Decisions ("Model shape", "How much app Go code", "Dismissal is a narrow update", "Low-balance writes cannot touch another kind"); corrections 4 and 5; Shared contracts.

**Files:**
- Create: `internal/notification/repo/kind_integration_test.go`, `internal/notification/other_kind_test.go`
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/notifications.sql`, generated `gen/{sqlite,pgsql}/notifications.sql.go` (+ `querier.go`), `internal/notification/repo/{repo,sqlite,pgsql}.go`, `internal/notification/repository.go`, `internal/notification/list.go`, `internal/model/notification.go`, `internal/test/fixture/entities.go`

**Interfaces:**
- Consumes: the renamed repository methods (Task 4); the schema (Task 2); `fixture.OAuthClient`, `fixture.OAuthAppInstall`.
- Produces: `installApp(e *harness) (client, approval string)`, `plantApp(e *harness, client, approval, key string, activated time.Time, dest vo.Id, provider string) vo.Id` and `const unhandledWarning` in `other_kind_test.go` (package `notification_test`; the repository tests in package `repo_test` have their own, different `plantApp(t, e)`); `Repository.Dismiss(ctx, id, now) error`; `notification.ErrNotLowBalance`; `fixture.AppNotification` / `(*Builder).AppNotification` (Shared contracts); hydration that returns a row of any kind.

The statements below are the complete text of every statement this task changes or adds, per engine. They were run in a throwaway copy: `sqlc generate` succeeds on them, and the repository tests pass on both engines with an `app` row present. Replace each named statement in the query file with this text; every statement not listed (`GetNotification`, `LockNotificationRow`, every delivery, lease, destination, verification and cursor statement) stays as it is. Note the two orphan statements: the delivery one uses the alias `n` it declares, the notification one has no alias and qualifies with the table name; both gain parentheses around the old `OR`.

`internal/infra/storage/sqlc/query/sqlite/notifications.sql`:

```sql
-- name: InsertNotification :exec
INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at)
VALUES (?, ?, 'low_balance', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListNotificationsByUser :many
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, client_id, approval_id, app_notification_id, app_text, app_path, expires_at
FROM notifications
WHERE user_id = ? AND kind = 'low_balance'
ORDER BY first_seen_at, id;

-- name: ListNotificationsByUserStates :many
-- states is a JSON array of state names.
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, client_id, approval_id, app_notification_id, app_text, app_path, expires_at
FROM notifications
WHERE user_id = sqlc.arg(user_id) AND kind = 'low_balance' AND state IN (SELECT j.value FROM (SELECT CAST(sqlc.arg(states) AS TEXT) AS s) w, json_each(w.s) j)
ORDER BY first_seen_at, id;

-- name: UpdateNotification :execrows
UPDATE notifications
SET state = ?, account_id = ?, payment_kind = ?, payment_id = ?, due_at_key = ?, payment_date = ?, amount = ?, needed = ?, first_seen_at = ?, activated_at = ?, resolved_at = ?, updated_at = ?
WHERE id = ? AND kind = 'low_balance';

-- name: DismissNotification :execrows
-- Any kind: only the state and its time are written.
UPDATE notifications SET state = 'dismissed', updated_at = ? WHERE id = ?;

-- name: RekeyNotification :execrows
-- A posted recurring template becomes a transaction: the row keeps its state
-- and deliveries and only changes identity.
UPDATE notifications
SET payment_kind = 'transaction', payment_id = ?, due_at_key = '', updated_at = ?
WHERE kind = 'low_balance' AND payment_kind = 'recurring' AND payment_id = ? AND due_at_key = ?;

-- name: DeleteNotificationRekeyConflictDeliveries :exec
-- Deliveries go before their notification, the dispatcher's lock order.
DELETE FROM notification_deliveries
WHERE notification_id IN (
  SELECT n.id FROM notifications n
  WHERE n.kind = 'low_balance' AND n.payment_kind = 'transaction' AND n.payment_id = ? AND n.due_at_key = ''
    AND EXISTS (SELECT 1 FROM notifications r WHERE r.user_id = n.user_id AND r.kind = 'low_balance' AND r.payment_kind = 'recurring' AND r.payment_id = ? AND r.due_at_key = ?));

-- name: DeleteNotificationRekeyConflict :exec
-- A row already keyed by the transaction yields to the recurring row being
-- rekeyed onto it: the recurring row carries the delivery and dismissal history.
DELETE FROM notifications
WHERE notifications.kind = 'low_balance' AND notifications.payment_kind = 'transaction' AND notifications.payment_id = ? AND notifications.due_at_key = ''
  AND EXISTS (SELECT 1 FROM notifications r WHERE r.user_id = notifications.user_id AND r.kind = 'low_balance' AND r.payment_kind = 'recurring' AND r.payment_id = ? AND r.due_at_key = ?);

-- name: DeleteStaleNotificationCandidates :exec
DELETE FROM notifications WHERE kind = 'low_balance' AND state = 'candidate' AND first_seen_at < ?;

-- name: DeleteOrphanNotificationDeliveries :exec
DELETE FROM notification_deliveries
WHERE notification_id IN (
  SELECT n.id FROM notifications n
  WHERE n.kind = 'low_balance'
    AND ((n.payment_kind = 'transaction' AND NOT EXISTS (SELECT 1 FROM transactions t WHERE t.id = n.payment_id))
      OR (n.payment_kind = 'recurring' AND NOT EXISTS (SELECT 1 FROM recurring_transactions r WHERE r.id = n.payment_id))));

-- name: DeleteOrphanNotifications :exec
DELETE FROM notifications
WHERE notifications.kind = 'low_balance'
  AND ((notifications.payment_kind = 'transaction' AND NOT EXISTS (SELECT 1 FROM transactions t WHERE t.id = notifications.payment_id))
    OR (notifications.payment_kind = 'recurring' AND NOT EXISTS (SELECT 1 FROM recurring_transactions r WHERE r.id = notifications.payment_id)));

-- name: DeleteExpiredNotificationDeliveries :exec
-- Run before ClearExpiredNotificationFacts: it selects by payment_date.
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT id FROM notifications WHERE kind = 'low_balance' AND payment_date IS NOT NULL AND payment_date < ?);

-- name: ClearExpiredNotificationFacts :exec
UPDATE notifications
SET amount = NULL, needed = NULL, payment_date = NULL, updated_at = ?
WHERE kind = 'low_balance' AND payment_date IS NOT NULL AND payment_date < ?;

-- name: DeleteNotificationCandidate :execrows
DELETE FROM notifications WHERE id = ? AND kind = 'low_balance' AND state = 'candidate';

-- name: ListUserIDsWithOpenNotifications :many
SELECT DISTINCT user_id FROM notifications WHERE kind = 'low_balance' AND state IN ('candidate', 'active') ORDER BY user_id;
```

`internal/infra/storage/sqlc/query/pgsql/notifications.sql` (`InsertNotification` and `UpdateNotification` are renumbered: the `kind` parameter is gone):

```sql
-- name: InsertNotification :exec
INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at)
VALUES ($1, $2, 'low_balance', $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14);

-- name: ListNotificationsByUser :many
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, client_id, approval_id, app_notification_id, app_text, app_path, expires_at
FROM notifications
WHERE user_id = $1 AND kind = 'low_balance'
ORDER BY first_seen_at, id;

-- name: ListNotificationsByUserStates :many
-- states is a JSON array of state names.
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, client_id, approval_id, app_notification_id, app_text, app_path, expires_at
FROM notifications
WHERE user_id = sqlc.arg(user_id) AND kind = 'low_balance' AND state IN (SELECT jsonb_array_elements_text(CAST(sqlc.arg(states)::text AS jsonb)))
ORDER BY first_seen_at, id;

-- name: UpdateNotification :execrows
UPDATE notifications
SET state = $1, account_id = $2, payment_kind = $3, payment_id = $4, due_at_key = $5, payment_date = $6, amount = $7, needed = $8, first_seen_at = $9, activated_at = $10, resolved_at = $11, updated_at = $12
WHERE id = $13 AND kind = 'low_balance';

-- name: DismissNotification :execrows
-- Any kind: only the state and its time are written.
UPDATE notifications SET state = 'dismissed', updated_at = $1 WHERE id = $2;

-- name: RekeyNotification :execrows
-- A posted recurring template becomes a transaction: the row keeps its state
-- and deliveries and only changes identity.
UPDATE notifications
SET payment_kind = 'transaction', payment_id = $1, due_at_key = '', updated_at = $2
WHERE kind = 'low_balance' AND payment_kind = 'recurring' AND payment_id = $3 AND due_at_key = $4;

-- name: DeleteNotificationRekeyConflictDeliveries :exec
-- Deliveries go before their notification, the dispatcher's lock order.
DELETE FROM notification_deliveries
WHERE notification_id IN (
  SELECT n.id FROM notifications n
  WHERE n.kind = 'low_balance' AND n.payment_kind = 'transaction' AND n.payment_id = $1 AND n.due_at_key = ''
    AND EXISTS (SELECT 1 FROM notifications r WHERE r.user_id = n.user_id AND r.kind = 'low_balance' AND r.payment_kind = 'recurring' AND r.payment_id = $2 AND r.due_at_key = $3));

-- name: DeleteNotificationRekeyConflict :exec
-- A row already keyed by the transaction yields to the recurring row being
-- rekeyed onto it: the recurring row carries the delivery and dismissal history.
DELETE FROM notifications
WHERE notifications.kind = 'low_balance' AND notifications.payment_kind = 'transaction' AND notifications.payment_id = $1 AND notifications.due_at_key = ''
  AND EXISTS (SELECT 1 FROM notifications r WHERE r.user_id = notifications.user_id AND r.kind = 'low_balance' AND r.payment_kind = 'recurring' AND r.payment_id = $2 AND r.due_at_key = $3);

-- name: DeleteStaleNotificationCandidates :exec
DELETE FROM notifications WHERE kind = 'low_balance' AND state = 'candidate' AND first_seen_at < $1;

-- name: DeleteOrphanNotificationDeliveries :exec
DELETE FROM notification_deliveries
WHERE notification_id IN (
  SELECT n.id FROM notifications n
  WHERE n.kind = 'low_balance'
    AND ((n.payment_kind = 'transaction' AND NOT EXISTS (SELECT 1 FROM transactions t WHERE t.id = n.payment_id))
      OR (n.payment_kind = 'recurring' AND NOT EXISTS (SELECT 1 FROM recurring_transactions r WHERE r.id = n.payment_id))));

-- name: DeleteOrphanNotifications :exec
DELETE FROM notifications
WHERE notifications.kind = 'low_balance'
  AND ((notifications.payment_kind = 'transaction' AND NOT EXISTS (SELECT 1 FROM transactions t WHERE t.id = notifications.payment_id))
    OR (notifications.payment_kind = 'recurring' AND NOT EXISTS (SELECT 1 FROM recurring_transactions r WHERE r.id = notifications.payment_id)));

-- name: DeleteExpiredNotificationDeliveries :exec
-- Run before ClearExpiredNotificationFacts: it selects by payment_date.
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT id FROM notifications WHERE kind = 'low_balance' AND payment_date IS NOT NULL AND payment_date < $1);

-- name: ClearExpiredNotificationFacts :exec
UPDATE notifications
SET amount = NULL, needed = NULL, payment_date = NULL, updated_at = $1
WHERE kind = 'low_balance' AND payment_date IS NOT NULL AND payment_date < $2;

-- name: DeleteNotificationCandidate :execrows
DELETE FROM notifications WHERE id = $1 AND kind = 'low_balance' AND state = 'candidate';

-- name: ListUserIDsWithOpenNotifications :many
SELECT DISTINCT user_id FROM notifications WHERE kind = 'low_balance' AND state IN ('candidate', 'active') ORDER BY user_id;
```

Generated effects: `InsertNotificationParams` and `UpdateNotificationParams` lose `Kind`; `DismissNotificationParams{UpdatedAt time.Time, ID string}` appears, identical on both engines.

- [ ] **Step 1: Add the fixture builder** `AppNotification` to `internal/test/fixture/entities.go` (Shared contracts): one INSERT of `id, user_id, kind ('app'), state, client_id, approval_id, app_notification_id, app_text, expires_at, first_seen_at, activated_at (= FirstSeenAt), updated_at`, through `b.insert` like its neighbours.

- [ ] **Step 2: Write the failing tests.**

`internal/notification/repo/kind_integration_test.go` (package `repo_test`, through `newEnv`; a helper `plantApp(t, e) vo.Id` seeds `fixture.OAuthClient{OwnerUserID: user}`, `fixture.OAuthAppInstall{UserID, ClientID, Origin: "https://app.example", Access: "read", Notifications: true, ApprovalID: <new id>}`, one `fixture.AppNotification` whose `FirstSeenAt` is `t0` minus one year, and one pending delivery of it via `e.repo.InsertDelivery`; a helper `rowText(t, e, id) string` dumps every column of the row with `e.db.Rebind`):

```go
func TestRepo_GetReadsAnotherKindsCommonFields(t *testing.T)
// Get(app id): no error; Kind == "app"; State == active; UserID == e.userID; ID == app id;
// ActivatedAt != nil; AccountID.IsZero() && PaymentID.IsZero() && PaymentKind == "" && Amount == nil.

func TestRepo_LowBalanceRowWithClearedFactsHydrates(t *testing.T)
// a resolved low balance row saved with PaymentDate, Amount, Needed nil: Get and ListLowBalance return it,
// the three nil, AccountID and PaymentID set.

func TestRepo_LowBalanceReadsLeaveOutAnotherKind(t *testing.T)
// user holds one active low balance row and the app row: ListLowBalance(user) and ListLowBalance(user, active)
// return exactly the low balance row. A second user holding ONLY an app row is absent from UsersWithOpenLowBalance.

func TestRepo_PurgeAndRekeyLeaveAnotherKind(t *testing.T)
// before := rowText(app); Purge(t0); RekeyLowBalance(newId, "2026-12-07", newId, t0);
// DeleteLowBalanceCandidate(app id): rowText(app) == before and its delivery is still pending.
// (Purge still deletes a stale low balance candidate in the same run.)

func TestRepo_LowBalanceWritesRefuseAnotherKind(t *testing.T)
// n := Get(app id); SaveLowBalance(n) is ErrNotLowBalance.
// forged := a well-formed low balance row (e.notification(active, transaction, vo.NewId(), "")) with forged.ID = app id:
// SaveLowBalance(forged) is a NotFoundError (the WHERE has the kind). rowText(app) is unchanged both times.
// (Do not force n.Kind on the hydrated app row instead: its zero account id is not a UUID, and PostgreSQL
// refuses the statement before the WHERE is reached.)
// InsertLowBalance(&model.Notification{Kind: "app", ...}) is ErrNotLowBalance.

func TestRepo_DismissAnyKind(t *testing.T)
// Dismiss(app id, t0+1h): state dismissed, updated_at t0+1h, app_text and expires_at unchanged.
// Dismiss(low balance id, t0+1h): state dismissed; account_id, payment ids, amount, needed, activated_at unchanged.
// Dismiss(vo.NewId(), ...) is a NotFoundError.
```

`internal/notification/other_kind_test.go` (package `notification_test`, through `newHarness`). It starts with these helpers, which Task 6 reuses unchanged (`dispatchEnv` embeds `*harness`); verified in the throwaway copy:

```go
package notification_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const unhandledWarning = "notification kind not handled"

// plantApp seeds an app notification (a kind this build has no handler for)
// activated at the given time, with one pending delivery to dest due then.
func plantApp(e *harness, client, approval, key string, activated time.Time, dest vo.Id, provider string) vo.Id {
	e.t.Helper()
	id := vo.NewId()
	at := activated.UTC()
	if _, err := e.db.Raw.ExecContext(e.ctx, e.db.Rebind(`INSERT INTO notifications (id, user_id, kind, state, client_id, approval_id, app_notification_id, app_text, expires_at, first_seen_at, activated_at, updated_at)
		VALUES (?, ?, 'app', 'active', ?, ?, ?, 'Hello', ?, ?, ?, ?)`), id.String(), e.user.String(), client, approval, key, at.AddDate(0, 0, 7), at, at, at); err != nil {
		e.t.Fatal(err)
	}
	if err := e.repo.InsertDelivery(e.ctx, model.Delivery{NotificationID: id, DestinationID: dest, Provider: provider, Status: model.DeliveryPending, NextAttemptAt: at}); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// installApp approves an app for the user, so app notifications can be planted.
func installApp(e *harness) (client, approval string) {
	client = e.f.OAuthClient(fixture.OAuthClient{OwnerUserID: e.user.String()})
	approval = vo.NewId().String()
	e.f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: e.user.String(), ClientID: client, Origin: "https://app.example", Access: "read", Notifications: true, ApprovalID: approval})
	return client, approval
}
```

In the four tests below "plantApp" means `installApp(h)` then `plantApp(h, client, approval, "k1", <one hour before the test's first reconcile>, link.ID, model.ProviderTelegram)` where `link := h.link()` is made once per test and reused (a test that also needs the link must not call `h.link()` a second time); the import block above lists `errors` and `fmt`, which only Task 6's tests use, so leave them out until then; "the app row's text dump" is every column of the row read with `h.db.Rebind`:

```go
func TestReconcile_LeavesAnotherKindAlone(t *testing.T)
// plantApp (it makes the link); h.shortOfRent(); two reconciles (10:00, 10:05): exactly one low balance row, active,
// one delivery of it; the app row's text dump is unchanged and it has no new delivery.

func TestUsersToReconcile_IgnoresAnotherKind(t *testing.T)
// h.users.owners is empty and the user holds only the app row: svc.UsersToReconcile returns no one.

func TestList_LeavesOutAnotherKind(t *testing.T)
// plantApp plus one promoted warning: svc.List returns one item, the warning's.

func TestDismiss_IsCommonAcrossKinds(t *testing.T)
// svc.Dismiss(owner, app id) succeeds and the row is dismissed; a second call succeeds and changes nothing;
// svc.Dismiss(another user, app id) is the notification-not-found ValidationError (errs.CodeNotificationNotFound).
```

- [ ] **Step 3: Run** `go test ./internal/notification/... -run 'AnotherKind|AnyKind|ClearedFacts|CommonAcrossKinds|IgnoresAnotherKind'` — Expected: FAIL (compile: `Dismiss`, `ErrNotLowBalance` undefined; then `Get` returning the facts error on the app row).

- [ ] **Step 4: Implement.**
  - Edit both query files as listed; `sqlc generate`; add `DismissNotification` to `querier`, `sqlite.go`, `pgsql.go`.
  - `hydrateNotification`: parse `ID` and `UserID`, set `Kind`, `State`, `FirstSeenAt`, `ActivatedAt`, `ResolvedAt`, `UpdatedAt`; then `if n.Kind == model.NotificationKindLowBalance`, require the three pointers (the Task 2 error otherwise), parse `AccountID` and `PaymentID`, set `PaymentKind`, `DueAtKey`, `PaymentDate`, `Amount`, `Needed`. For any other kind return the row with the common fields only: no error, nothing else read.
  - `InsertLowBalance`, `SaveLowBalance`: `if n.Kind != model.NotificationKindLowBalance { return notification.ErrNotLowBalance }` first; drop `Kind` from both parameter literals.
  - `(*Repo).Dismiss`: run `DismissNotification` with `now.UTC().Truncate(time.Second)`; zero rows -> `errs.NewNotFound("Notification not found")`.
  - `Service.Dismiss` (`list.go`): keep everything up to and including the `NotificationDismissed` early return; replace the two lines that set the state and call `SaveLowBalance` with `return s.repo.Dismiss(ctx, id, s.clock.Now())`.
  - `model.Notification`'s comment: say that `AccountID`, `PaymentKind`, `PaymentID`, `DueAtKey`, `PaymentDate`, `Amount` and `Needed` are the low-balance facts and stay zero for a row of another kind.

- [ ] **Step 5: Run on SQLite** `go build ./...`, then `go vet ./internal/notification/... ./internal/model/... ./internal/test/fixture/...` (no pipe: a pipe would hide its exit status), then `go test ./internal/notification/... ./internal/test/fixture/ ./internal/test/archtest/` and `go test ./internal/server/ -run 'Notification'`. Expected: PASS, Task 1's fixtures included, with `internal/notification/render_fixture_test.go` untouched by this task.

- [ ] **Step 6: Run on PostgreSQL** with the pgsql command for `./internal/notification/...` and `./internal/server/ -run 'Notification'`. Expected: PASS, including `TestRepo_PurgeTakesDeliveriesBeforeNotifications` and `TestRepo_RekeyConflictTakesDeliveriesBeforeNotifications` (the lock order did not move).

- [ ] **Step 7: Guards.** `LC_ALL=C grep -nP '[^\x00-\x7F]' internal/infra/storage/sqlc/query/*/notifications.sql` prints nothing; `git status --short internal/test/apiparity/testdata internal/test/mcpparity/testdata` empty.

- [ ] **Step 8: Commit**

```bash
git add internal/infra/storage/sqlc internal/notification internal/model/notification.go internal/test/fixture/entities.go
git commit -m "feat: low balance statements select their kind; a row of any kind hydrates and dismisses"
```

### Task 6: The kind registry, one lifetime rule, and the unhandled kind

**Reviewer: stronger model. Security sensitive: the rule that a row of an unhandled kind is never rendered or sent as a payment lives here, and so does a path that could crash the worker (a nil notification).**

Also read: Global Constraints; Decisions ("An unhandled kind is held and rescheduled", "Rescheduling cannot starve", "Registry shape"); corrections 6 and 11; Shared contracts (`kind.go`).

**Files:**
- Create: `internal/notification/kind.go`, `internal/notification/kind_low_balance.go`, `internal/notification/kind_internal_test.go`
- Modify: `internal/notification/usecase.go`, `internal/notification/dispatch.go`, `internal/notification/other_kind_test.go`, `internal/notification/dispatch_test.go` (one added field)

**Interfaces:**
- Consumes: hydration of any kind and `fixture.AppNotification` (Task 5).
- Produces: `kindHandler` with ONE method so far, `lifetime`; `lowBalanceKind{s *Service}`; `Service.kinds`; `(*Service).handlerOf`; `(*Service).lifetimeOf`; `unhandledRecheck`; `unhandledEnd`; `(*Service).unhandledWarnDue`; `(*Service).warnUnhandled` (all in Shared contracts). Task 7 adds `snapshot` and `prepare` to the interface.

**The nil rule.** `repo.Get` answers `(nil, NotFoundError)` for a row that is gone, and `hold`, `park` and `prepare` each tolerate that. No new call may read a field of the notification before the not-found and error answers of its call site were handled. The four call sites, each checked against the code:

| Call site | Where the notification can be nil | What the new code must do |
|---|---|---|
| `hold` | after `Get`, when `err` is a not-found (today's code continues and holds the delivery) | call `lifetimeOf` only inside `if err == nil { ... }` |
| `park` | after `Get`, in the `switch` | the new cases go AFTER `case errors.As(err, &nf)` and `case err != nil`; Go evaluates cases in order |
| `readDispatchSnapshot` | after the row read | the handler lookup goes after the not-found answer and the error return |
| `prepare` | after `Get` | the new check goes after `skip("gone")` and the error return |

`handlerOf(nil)` answers nil as well, so a mistake here degrades to "no handler" and not to a crash; the order above is still required, because `unhandledEnd` reads the row.

- [ ] **Step 1: The regression test for the vanished row, before any production change.** It must PASS against the code as it is and after this task. Add ONE field to `dispatchEnv` in `dispatch_test.go` (nothing else in that file changes):

```go
	// getGone makes every notification read answer not-found, standing in
	// for a row deleted after the due list was read.
	getGone bool
```

and in `other_kind_test.go` (package `notification_test`; `hookedRepo`, `pushBatch` and `pushSender.onSend` exist):

```go
func (r hookedRepo) Get(ctx context.Context, id vo.Id) (*model.Notification, error) {
	if r.e.getGone {
		return nil, errs.NewNotFound("Notification not found")
	}
	return r.Repository.Get(ctx, id)
}

// The notification of a row held for a failing push service can be gone by
// the time of the hold (deleted after the due list was read): the hold
// tolerates it.
func TestDispatch_ServiceHoldOfAVanishedNotification(t *testing.T) {
	first, second := "https://one.push.example/a", "https://one.push.example/b"
	e, sender, n, _, b := pushBatch(t, first, second, map[string]error{first: notification.ErrSendTemporary})
	before := e.deliveryTo(n, b.ID)
	sender.onSend = func() { e.getGone = true }

	e.clock.t = e.at(2026, 12, 5, 10, 6)
	if err := e.svc.DispatchOnce(e.ctx, model.ProviderWebPush, e.at(2026, 12, 5, 10, 6), e.lease()); err != nil {
		t.Fatalf("dispatch = %v", err)
	}
	e.getGone = false
	if sender.attempts() != 1 {
		t.Fatalf("attempts = %d, want 1", sender.attempts())
	}
	d := e.deliveryTo(n, b.ID)
	if d.Status != model.DeliveryPending || d.Attempts != 0 || !d.NextAttemptAt.After(before.NextAttemptAt) {
		t.Fatalf("held delivery = %+v, want pending and moved from %s", d, before.NextAttemptAt)
	}
}
```

Run: `go test ./internal/notification/ -run 'ServiceHoldOfAVanished|PushFailure' -v` — Expected: PASS (verified against the current code in the throwaway copy). It pins the tolerated behaviour (a hold of a vanished row neither fails nor crashes). It does not by itself catch a `lifetimeOf(n)` placed before the `err` test, because `handlerOf(nil)` answers nil by design: that nil answer, pinned by `TestLifetimeOf`, is the guard against the crash, and the `if err == nil` order of Step 4 is the rule a reviewer checks.

- [ ] **Step 2: Write the failing tests.**

`kind_internal_test.go` (package `notification`, like `push_payload_test.go`):

```go
func TestLifetimeOf(t *testing.T)
// s := NewService(Deps{})
// low balance, ActivatedAt 2026-12-05 10:05 UTC -> (2026-12-06 10:05 UTC, true)
// low balance, ActivatedAt nil -> (_, false)
// Kind "app", ActivatedAt set -> (_, false); s.handlerOf of it == nil; s.handlerOf of a low balance row != nil
// s.handlerOf(nil) == nil; s.lifetimeOf(nil) -> (_, false), no panic

func TestUnhandledEnd(t *testing.T)
// ActivatedAt 2026-12-05 10:00 UTC, FirstSeenAt 2026-12-05 09:00 UTC -> 2026-12-06 10:00 UTC
// ActivatedAt nil, FirstSeenAt 2026-12-05 09:00 UTC -> 2026-12-06 09:00 UTC
// (the second case cannot be planted in the database: the CHECK requires activated_at on an app row)

func TestUnhandledWarnDue(t *testing.T)
// s := NewService(Deps{}); t0 := 2026-12-05 10:06:00 UTC
// ("app", t0) true; ("app", t0+59s) false; ("other", t0+59s) true; ("app", t0+60s) true; ("app", t0+61s) false
```

`other_kind_test.go` gains these four tests (through `newDispatchEnv`; `captureWarnings` and `countMessage` are in `worker_test.go`; `installApp`, `plantApp` and the constant `unhandledWarning` are Task 5's). They were run in the throwaway copy against the implementation of Step 4 and pass on both engines; the clock of the env stands still within one `e.dispatch`, which is why the times are exact. The park test uses `e.finishErr`, the hook that keeps an outcome write failing (a numbered fence failure is one-shot).

```go
func TestDispatch_UnhandledKindIsHeldThenSkipped(t *testing.T) {
	e := newDispatchEnv(t)
	logs := captureWarnings(t)
	link := e.link()
	client, approval := installApp(e.harness)
	start := e.at(2026, 12, 5, 10, 0)
	app := plantApp(e.harness, client, approval, "k1", start, link.ID, model.ProviderTelegram)
	before := e.delivery(app)

	check := func(at time.Time, status model.DeliveryStatus, next time.Time, kind string, warnings int) {
		t.Helper()
		e.dispatch(at)
		d := e.delivery(app)
		if e.client.attempts() != 0 || d.Status != status || !d.NextAttemptAt.Equal(next) || d.Attempts != 0 || d.ErrorKind != kind || d.ClaimUntil != nil || d.SentAt != nil {
			t.Fatalf("at %s: attempts=%d delivery=%+v, want %s next %s kind %q", at, e.client.attempts(), d, status, next, kind)
		}
		if got := countMessage(logs.warnings(), unhandledWarning); got != warnings {
			t.Fatalf("at %s: warnings = %d, want %d", at, got, warnings)
		}
	}
	check(start.Add(6*time.Minute), model.DeliveryPending, start.Add(21*time.Minute), before.ErrorKind, 1)
	check(start.Add(7*time.Minute), model.DeliveryPending, start.Add(21*time.Minute), before.ErrorKind, 1)
	check(start.Add(21*time.Minute), model.DeliveryPending, start.Add(36*time.Minute), before.ErrorKind, 2)
	check(start.Add(24*time.Hour), model.DeliverySkipped, start.Add(36*time.Minute), "kind", 3)
	check(start.Add(25*time.Hour), model.DeliverySkipped, start.Add(36*time.Minute), "kind", 3)
}

func TestDispatch_DismissedUnhandledKindIsSkippedAsDismissed(t *testing.T) {
	e := newDispatchEnv(t)
	logs := captureWarnings(t)
	link := e.link()
	client, approval := installApp(e.harness)
	start := e.at(2026, 12, 5, 10, 0)
	app := plantApp(e.harness, client, approval, "k1", start, link.ID, model.ProviderTelegram)
	if _, err := e.db.Raw.ExecContext(e.ctx, e.db.Rebind(`UPDATE notifications SET state = 'dismissed' WHERE id = ?`), app.String()); err != nil {
		t.Fatal(err)
	}
	e.dispatch(start.Add(6 * time.Minute))
	if d := e.delivery(app); d.Status != model.DeliverySkipped || d.ErrorKind != "dismissed" || countMessage(logs.warnings(), unhandledWarning) != 0 {
		t.Fatalf("delivery = %+v warnings = %v", d, logs.warnings())
	}
}

func TestDispatch_UnhandledKindBehindAnUnwrittenOutcomeIsHeld(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, link := e.promoted()
	logs := captureWarnings(t)
	e.finishErr[link.ID] = errors.New("write keeps failing")
	at := e.at(2026, 12, 5, 10, 6)
	e.dispatch(at)
	if d := e.delivery(n.ID); e.client.attempts() != 1 || d.Status != model.DeliverySending {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
	client, approval := installApp(e.harness)
	app := plantApp(e.harness, client, approval, "k1", at, link.ID, model.ProviderTelegram)
	before := e.delivery(app)

	e.dispatch(at.Add(time.Minute))
	d := e.delivery(app)
	if e.client.attempts() != 1 || d.Status != model.DeliveryPending || !d.NextAttemptAt.Equal(at.Add(16*time.Minute)) || d.Attempts != 0 || d.ErrorKind != before.ErrorKind {
		t.Fatalf("parked delivery = %+v", d)
	}
	if got := countMessage(logs.warnings(), unhandledWarning); got != 1 {
		t.Fatalf("warnings = %d, want 1", got)
	}
	e.dispatch(at.Add(24 * time.Hour))
	if d := e.delivery(app); e.client.attempts() != 1 || d.Status != model.DeliverySkipped || d.ErrorKind != "kind" || d.Attempts != 0 {
		t.Fatalf("delivery past its lifetime = %+v", d)
	}
}

func TestDispatch_UnhandledKindDoesNotStarveLowBalance(t *testing.T) {
	e := newDispatchEnv(t)
	n, _, link := e.promoted()
	logs := captureWarnings(t)
	client, approval := installApp(e.harness)
	start := e.at(2026, 12, 5, 10, 0)
	var apps []vo.Id
	for i := range 60 {
		apps = append(apps, plantApp(e.harness, client, approval, fmt.Sprintf("k%d", i+1), start, link.ID, model.ProviderTelegram))
	}
	at := start.Add(6 * time.Minute)
	e.dispatch(at)
	if e.client.attempts() != 0 {
		t.Fatalf("attempts after the first batch = %d, want 0", e.client.attempts())
	}
	e.dispatch(at)
	if d := e.delivery(n.ID); e.client.attempts() != 1 || d.Status != model.DeliverySent {
		t.Fatalf("attempts=%d delivery=%+v", e.client.attempts(), d)
	}
	for _, id := range apps {
		if d := e.delivery(id); d.Status != model.DeliveryPending || !d.NextAttemptAt.Equal(at.Add(15*time.Minute)) || d.Attempts != 0 {
			t.Fatalf("app delivery = %+v", d)
		}
	}
	if got := countMessage(logs.warnings(), unhandledWarning); got != 1 {
		t.Fatalf("warnings = %d, want 1", got)
	}
}
```

- [ ] **Step 3: Run** `go test ./internal/notification/ -run 'LifetimeOf|UnhandledEnd|UnhandledWarnDue|UnhandledKind'` — Expected: FAIL (compile; and once it compiles without the dispatcher changes, the app row reaches `readInputs` and `deferFailing`: the delivery ends `pending` with `error_kind = 'prepare'` and `Attempts` 1).

- [ ] **Step 4: Implement.**
  - `kind.go`: the `kindHandler` interface with `lifetime` only; `handlerOf` (nil for a nil row, else `s.kinds[n.Kind]`, nil when absent); `lifetimeOf` (`false` when the handler is nil, else the handler's answer); `unhandledRecheck`; `unhandledEnd` (`ActivatedAt`, or `FirstSeenAt` when it is nil, plus `deliveryLifetime`); `unhandledWarnDue` (a mutex and a `map[model.NotificationKind]time.Time` held by value on the Service, the map made on first use so a Service built without `NewService` does not crash; true when the kind has no entry or `now` is at least one minute after it, and then stores `now`); `warnUnhandled` (when due: `slog.Warn("notification kind not handled", "notification_id", n.ID.String(), "kind", string(n.Kind))`).
  - `kind_low_balance.go`: `type lowBalanceKind struct{ s *Service }`; `lifetime` returns `n.ActivatedAt.Add(deliveryLifetime), true`, or `false` when `ActivatedAt` is nil.
  - `usecase.go`: fields `kinds map[model.NotificationKind]kindHandler` and the warning limiter's state; in `NewService`, after `s` is built, `s.kinds = map[model.NotificationKind]kindHandler{model.NotificationKindLowBalance: lowBalanceKind{s}}`.
  - `dispatch.go`, four places, nothing else:
    1. `hold`: the bound becomes

       ```go
       if err == nil {
       	if end, ok := s.lifetimeOf(n); ok {
       		until = minTime(until, end)
       	}
       }
       ```

       The outer `if err == nil` is the nil rule: never `if end, ok := s.lifetimeOf(n); err == nil && ok`, whose initializer runs first. A low-balance row gets the same bound as today; an unhandled row gets none here (its end is enforced when it next comes due, in `prepare` or `park`).
    2. `park`: in its switch, after the not-found and error cases, two cases: `case s.handlerOf(n) == nil && now.Before(unhandledEnd(n)):` -> `s.warnUnhandled(n, now)`, `d.NextAttemptAt = now.Add(unhandledRecheck)` (the status stays the `pending` set above, `ErrorKind` untouched); `case s.handlerOf(n) == nil:` -> `s.warnUnhandled(n, now)`, `Skipped`, `"kind"`. The lifetime case becomes a `default:` with `if end, ok := s.lifetimeOf(n); !ok || !now.Before(end)` -> `Skipped`, `"expired"` (unchanged for a low-balance row, never-activated included).
    3. `readDispatchSnapshot`: after the row was read and its not-found answer and error return, `if s.handlerOf(n) == nil { return nil, nil }` (a nil snapshot, before `readInputs`).
    4. `prepare`: after the dismissed check and before the lifetime check:

       ```go
       if s.handlerOf(n) == nil {
       	s.warnUnhandled(n, now)
       	if now.Before(unhandledEnd(n)) {
       		return wait(now.Add(unhandledRecheck))
       	}
       	return skip("kind")
       }
       ```

       `wait` leaves `ErrorKind` and `Attempts` as they are. The expired check then uses `end, ok := s.lifetimeOf(n)` (`!ok || !now.Before(end)` -> `skip("expired")`); the later `lifetime := n.ActivatedAt.Add(deliveryLifetime)` becomes `lifetime := end`.

- [ ] **Step 5: Run on SQLite** `go test ./internal/notification/...`. Expected: PASS, Step 1's test included. Then: `git diff --stat HEAD -- internal/notification/render_fixture_test.go internal/notification/multidest_test.go internal/notification/sender_webpush_test.go internal/notification/kind_test.go` is empty, and `git diff --numstat HEAD -- internal/notification/dispatch_test.go` shows lines added and `0` removed (the one field). The tests that pin lifetime, hold and park behaviour were not edited: `TestDispatch_LifetimeExpiredSkips`, `TestDispatch_HeldRowStopsAtItsLifetime`, `TestDispatch_SentWriteFailureNeverResends`, `TestDispatch_TemporaryBacksOff`.

- [ ] **Step 6: Run on PostgreSQL** with the pgsql command for `./internal/notification/`. Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/notification
git commit -m "feat: notification kinds are looked up in a registry; an unhandled kind is held, then skipped at the end of its lifetime"
```

### Task 7: Low-balance preparation moves behind its handler (a move, no behaviour)

Also read: Global Constraints; Decisions ("Move, do not reorder"); Shared contracts (`kind.go`).

**Files:**
- Modify: `internal/notification/kind.go`, `internal/notification/kind_low_balance.go`, `internal/notification/dispatch.go`

**Interfaces:**
- Consumes: Task 6's registry.
- Produces: the full `kindHandler` (`lifetime`, `snapshot`, `prepare`), `preparing`, `verdict` and its three constructors (Shared contracts); in `dispatch.go` the shared helper

```go
// messageBounds is the lifetime and deadline of a message to dest: a push is
// also bounded by the close of the recipient's window. sendable is false for
// a push too close to its deadline to be worth sending.
func messageBounds(dest *model.Destination, view recipientView, now, lifetime time.Time) (msg Message, sendable bool)
```

No test file changes in this task. The proof is that every existing test passes unedited, Task 1's fixtures first.

What moves, and where the line is drawn (line numbers of `dispatch.go` before Task 6):

| Today | After |
|---|---|
| `type dispatchSnapshot`, `sameRule` (403-420) | `kind_low_balance.go`, renamed `lowBalanceSnapshot` |
| `readDispatchSnapshot`: the row read and the not-found answer | stays; then `h := s.handlerOf(n)` (nil -> nil snapshot, Task 6) and `snap, err = h.snapshot(ctx, n, now)`; the function now returns `any` |
| `readDispatchSnapshot`: `readInputs`, `Project`, the kind and limit copy (434-446) | `lowBalanceKind.snapshot`, returning `*lowBalanceSnapshot` |
| `prepare`: row lock, read, dismissed, unhandled kind, expired, destination and web push device checks (467-513) | stay, in this order |
| `prepare`: from "A rekey or a move committed after the snapshot" through the rendering (514-594) | `lowBalanceKind.prepare`, in the SAME order: snapshot identity mismatch -> `waitUntil(now)`; `eligibleAccount`; rule change -> `waitUntil(now)`; the uncovered lookup; the stale date -> `skipDelivery("past")`; state not active -> `waitUntil(now.Add(parkRecheck))`; outside the window -> `waitUntil(nextWindowCheck(view, now))`; `decide` and `SaveLowBalance`; not uncovered -> `waitUntil(now.Add(parkRecheck))`; `messageBounds` (not sendable -> `waitUntil(msg.Deadline)`); `messageFacts`; language; `RenderPush` or `RenderLowBalance` -> `sendMessage(msg)` |
| the lifetime/deadline/`pushTTL` lines (568-578) | `messageBounds` in `dispatch.go`, called from the handler at the same point |
| `prepare`: building the `sendJob` and `Recipient` (595-602) | stays, after the handler returns `verdictSend` |
| `eligibleAccount`, `messageFacts` (605-655) | `kind_low_balance.go`, still methods of `*Service` |
| `nextWindowCheck`, everything about outcomes, `hold`, `park`, `deferFailing` | stay |

Rules for the move:
- A nil or foreign-typed `p.snap` is today's `snap == nil`: `ls, _ := p.snap.(*lowBalanceSnapshot)`; `ls == nil` -> `waitUntil(now)`.
- `skip(reason)` in the common code keeps writing `Skipped` with the delivery's own `NextAttemptAt` and the reason; `wait(next)` keeps writing `Pending`, `next`, and leaves `ErrorKind` as it is. The common code maps `verdictSkip` -> `skip(v.reason)`, `verdictWait` -> `wait(v.next)`.
- No condition, constant, log line or call order changes. If a line cannot move without changing one, stop and report instead of adapting it.

- [ ] **Step 1: Record the baseline.** `go test ./internal/notification/... -count=1 2>&1 | tail -5` PASS before touching anything.

- [ ] **Step 2: Extend `kind.go`** with `snapshot`, `prepare`, `preparing`, `verdict`, `verdictAction` and the three constructors exactly as in Shared contracts.

- [ ] **Step 3: Move the code** per the table.

- [ ] **Step 4: Run on SQLite** `go build ./... && go vet ./internal/notification/... && go test ./internal/notification/... -count=1`. Expected: PASS. Then `git diff --stat HEAD -- 'internal/notification/*_test.go' internal/notification/repo internal/notification/api` must be EMPTY, and `go test ./internal/notification/ -run 'TestFixture_' -v` shows five passing subtests.

- [ ] **Step 5: Run on PostgreSQL** with the pgsql command for `./internal/notification/...` and `./internal/server/ -run 'Notification'` (the read-snapshot test `glue_notification_snapshot_pgsql_test.go` and the recipients tests exercise the moved snapshot and eligibility). Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal/notification
git commit -m "refactor: low balance dispatch preparation lives behind its kind handler"
```

### Task 8: Docs, spec corrections and the full check

Also read: "Where the code corrected the review or the spec".

**Files:**
- Modify: `CLAUDE.md`, `docs/superpowers/specs/2026-11-29-embedded-apps-design.md`

**Interfaces:**
- Consumes: everything above.
- Produces: documentation only. `docs/regression-test-plan.md` is NOT touched: no user-observable behaviour changed.

- [ ] **Step 1: `CLAUDE.md`**, two additions, compact:
  - Section "Low balance notifications": one sentence. "`notifications` is shared by kinds (migration `20261212000000`): `low_balance` is the only kind with a handler (`internal/notification/kind*.go`, `Service.kinds`); every low-balance statement carries `kind = 'low_balance'`, a row of another kind hydrates with its common fields only, and a delivery of an unhandled kind is never rendered as a payment: it stays pending, rescheduled every 15 minutes with a rate-limited WARN, and is skipped (`error_kind` `kind`) 24 hours after its activation."
  - Section "Database", Migrations bullet: one sentence. "A SQLite rebuild's `PRAGMA foreign_key_check` covers the whole database: test a rebuild through the production opener (`sqlite.New().Open`, foreign keys on) with seeded child rows, and a migration test whose seed dangles foreign keys stops at its own version (`runThrough`)."
- [ ] **Step 2: The spec**, in "Universal notifications rules": after the "Table shape" paragraph add "The app columns are the last six columns on both engines (PostgreSQL can only append, and the adapters convert whole rows)."; in "Proof of the migration" add "The SQLite test opens the database as production does, with foreign keys on; with them off a dropped parent cannot cascade and a broken rebuild would pass."; in "Kind seams" add "Dismissal writes only the state and its time (`Save` rewrites the low-balance facts)."; in "Table shape", where PostgreSQL's `ALTER TABLE` is described, add "The file starts with `SET LOCAL lock_timeout = '5s'`: a boot that cannot get its locks fails with nothing applied and is retried at the next start." Change nothing else there. (The sentence about an unknown kind in "Kind seams" was already rewritten together with this plan: held and rescheduled, then skipped after the delivery lifetime.)
- [ ] **Step 2b: The generated queries are fresh.** `(cd internal/infra/storage/sqlc && ~/go/bin/sqlc generate) && git diff --exit-code -- internal/infra/storage/sqlc/gen`. Expected: exit status 0 and no output (the committed generated files are exactly what the query and migration files produce). A diff means a task committed stale generated code: commit the regenerated files in this task and say so in its report.
- [ ] **Step 3: `make go-lint`** (build, vet, gofmt, OpenAPI docs fresh). Expected: PASS, and `git status --short` shows only the two documents.
- [ ] **Step 4: The one heavier local run**, alone: `go test ./internal/test/apiparity/ ./internal/test/mcpparity/ ./internal/test/i18ntest/ ./internal/test/archtest/ ./internal/test/revisionguard/`. Expected: PASS and `git status --short internal/test` empty (no golden written).
- [ ] **Step 5: The scope check.** `git diff --stat main...HEAD -- web locales internal/web internal/test/apiparity/testdata internal/test/mcpparity/testdata docs/regression-test-plan.md docs/full.env.example .env.example` lists nothing from this PR's commits (compare against the branch point of this PR, `git merge-base HEAD origin/feature/embedded-apps-activity` if the stack's lower PRs are not on `main` yet).
- [ ] **Step 6: Commit**

```bash
git add CLAUDE.md docs/superpowers/specs/2026-11-29-embedded-apps-design.md
git commit -m "docs: notification kinds and the rebuild-migration test rule"
```

- [ ] **Step 7 (controller, not an implementer):** re-check the migration version against `main`; push; open the draft PR against the stack's previous branch with a bare @dmtrkzntsv in the body; wait for CI (smoke, engine comparison, the repo suite on PostgreSQL, the release upgrade suite); run the `agent-review` skill; fix and push until green; mark ready. The PR description states: no user-visible change; the previous binary runs against the new schema; a PostgreSQL boot that cannot get its locks within 5 seconds fails and is retried at the next start; from pull request 5 on a rollback past this PR is unsafe (spec); a self-hosted SQLite database with a dangling foreign key will refuse the migration with a `foreign_key_check` message (Open points 3).

## Open points

1. **What an unhandled kind costs during pull request 5's deploy and after a rollback.** Decided (coordinator, after the plan review): held and rescheduled every 15 minutes, skipped 24 hours after activation. What remains: an app notification accepted while a process of THIS build holds the worker lease has its external copies delayed, by up to 15 minutes after a pull request 5 process takes the lease (the row waits for its rescheduled time); a web push whose window closed meanwhile is judged by pull request 5's own rules. After a rollback from pull request 5 its app deliveries are rescheduled for a day and then skipped; the notifications themselves stay in the table, unlisted by this build. Pull request 5's plan should say whether 15 minutes is acceptable for its first deploy or whether the lease should be handed over first.
2. **No run of the predecessor binary against the migrated schema.** The review asks for it, the spec does not, and the release upgrade suite cannot do it (the notification tables are in no published release). The argument from the explicit column lists is in Decisions. If Dmitry wants the proof, it is a manual check on a copy of production before the deploy: boot the previous edge build against the migrated copy, open the Inbox, dismiss a warning.
3. **The whole-database foreign key check at boot.** This is the first hoisted rebuild since `20261031000012` (v1.7.2). A SQLite database with a dangling foreign key in ANY table refuses the migration and the server does not start, with a message naming the tables; nothing is lost (Task 2 pins the rollback). Databases only ever written by Econumo with foreign keys on cannot be in that state, and every database that upgraded through v1.7.2 passed the same check then. It is worth one line in the release notes rather than a narrower check: changing the runner is outside this PR.
4. **PostgreSQL locks at boot.** The migration takes ACCESS EXCLUSIVE on `notifications` and SHARE ROW EXCLUSIVE on `oauth_app_installs` and holds them until it commits; each lock wait is bounded at 5 seconds by `SET LOCAL lock_timeout`, after which the boot fails cleanly and the next start retries (Task 2 tests both halves). Not bounded: the time the locks are HELD, which includes the validation scans of the new CHECK and foreign key over the whole table. Splitting those into `NOT VALID` plus a later `VALIDATE CONSTRAINT` would shorten the exclusive hold; it is left out because it needs a second migration file per engine and the spec asks for one. If production's `notifications` table turns out large, that split is the follow-up.
5. **No index dedicated to the install cascade.** The cascade's lookup by `(user_id, client_id)` uses the `user_id`-leading index. The spec fixes the index set and says pull request 5 needs no second migration of this table; if pull request 5's explicit delivery-first cleanup wants its own index it can add one without touching the table's shape.
6. **`RenderPush` keeps its generic name** although it renders a low-balance push. Renaming it would edit the tests that prove this PR moved nothing; pull request 5 names its own renderer and can rename this one in a rename-only commit.
7. **The fixtures use UTC, not the harness's America/Vancouver.** On this machine the zone database gives Vancouver UTC-7 in December 2026; another machine's may give UTC-8, and the payload's `expires` would differ. The existing tests compute their expectations from the same zone and are unaffected.
8. **The migration version** must be re-checked against `main` on the day of the merge (Task 8, Step 7).

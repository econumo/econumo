# Embedded Apps 5: Notifications From Apps Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An embedded app whose manifest asks for it, and whose user saw and accepted "Send you notifications", can send, replace and withdraw short notifications that reach the user's Inbox, launcher dot and external channels under the user's own switches.

**Architecture:** `notification` owns the app kind end to end (send, clear, list, dismissal, the kind handler, expiry); `authserver` owns consent, the approval generation and the two per-app switches. They meet through two ports typed in `model` and wired in `internal/server` and in the CLI container, always inside the caller's transaction (the transaction travels in `ctx`). One additive migration adds the switches, the moment Send was last turned on and a cleanup index, and turns off every permission stored before consent was shown.

**Tech Stack:** Go (stdlib `net/http`, sqlc on SQLite and PostgreSQL), React 19 + TanStack Query + vitest, the existing leased notification worker, Telegram and web push senders.

**Spec:** `docs/superpowers/specs/2026-11-29-embedded-apps-design.md`. The section "App notification rules (Codex review of 2026-12-08 for pull request 5 ...)" is settled and wins over every earlier section. Then, in this order: "Universal notifications rules", "Notifications from apps", "Frontend rules", "Activity log rules", "Hardening rules", "Rules of the repository".

**Branch:** `feature/embedded-apps-app-notifications`, stacked on pull request 4 (`feature/embedded-apps-universal-notifications`). Worktree: `.claude/worktrees/embedded-apps-app-notifications`. Work only there.

## Global Constraints

- Features never import features. A consumer declares a small interface in its own package, typed in `model`; `internal/server` wires an adapter in `glue_<feature>_<purpose>.go`. `internal/test/archtest` enforces it.
- Engine-adapter sqlc pattern: edit `internal/infra/storage/sqlc/query/{sqlite,pgsql}/*.sql`, run `sqlc generate` (`~/go/bin/sqlc`, v1.30.0, from `internal/infra/storage/sqlc`), write each repo method once. `.sql` files are ASCII only and never have a `;` on a line of its own.
- Shipped migrations are never edited. The new one is `20261213000000` on both engines (the branch's highest is `20261212000000`, `main`'s is `20261208000000`).
- Lock order, everywhere: user row, then client (share for send, clear, dismissal of an app row and a switch change; exclusive for invalidation, users in id order), then deliveries, then notifications. Dispatch keeps lease, delivery, notification and takes no user or client lock afterwards. The expiry sweep (Task 10) takes its users (in id order) before the lease row, then deliveries and notifications: no fenced transaction locks a user row, so a request holding a user row stalls only the sweep, never the rest of the leased worker.
- Every accepted send or clear answers exactly `{"success":true,"message":"","data":{}}`. No id, count or status. The user's switches are never disclosed to the app.
- The activity log never holds a notification's id, text or path. Logs carry UUIDs only.
- Low-balance behaviour and its goldens do not move. `get-notification-list` never returns app rows.
- Notification copy is channel-neutral: no general text names Telegram, push or the Inbox. A channel is named only in its own row and messages.
- Attention items go to the Inbox, never a new banner. No bold for UI hierarchy.
- i18n: every catalogue in `locales/` (`de en es fr it nl pl pt ru uk zh`) carries every key; registers: de Sie, nl u, fr vous, pt European. Plurals are one pipe-joined value. This plan gives every new string in all 11 languages.
- Analytics: each new user action fires an event from `METRICS` (`web/src/lib/metrics.ts`); a key is added in the task that fires it (`metrics-coverage.test.ts` fails on a key never fired). Properties are categorical only.
- Offline: a new write control reads `useOnline` and is disabled offline, never queued (`web/src/lib/offline-coverage.test.ts`).
- Goldens are regenerated with `UPDATE_GOLDEN=1 go test ./internal/test/{apiparity,mcpparity}/`, the diff inspected, never hand-edited.
- Comments only for a non-obvious why. Swagger `// @...` blocks on every handler; `make swagger` after a route or DTO change.
- No new environment variable.
- Commit trailer on every commit: `Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>`.
- In shell heredocs never put JavaScript template interpolation or backticks: write such files with a file-writing tool.
- Never push from a task. The controller pushes and opens the pull request.

### Commands

```bash
export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1
go build ./... && go vet ./...
gofmt -l internal cmd                       # must print nothing
go test ./internal/<pkg>/...                 # SQLite, light
CGO_ENABLED=0 DBTEST_ENGINE=pgsql \
  DATABASE_TEST_PGSQL_URL='postgres://econumo:econumo@127.0.0.1:55432/econumo_test?sslmode=disable' \
  go test -tags enginecompare <pkgs>         # PostgreSQL; without the tag it silently runs SQLite
# Flags end the package list: `go test ./a -run X ./b` never tests ./b and filters ./a.
# Put every package before the first flag, and give a -run filter its own command.
cd web && pnpm exec vitest run <files> && pnpm exec tsc -b && pnpm lint
```

### What runs where

| Check | Local, per task | CI |
|---|---|---|
| build, vet, gofmt, the touched packages' tests on SQLite | yes | yes |
| `internal/test/archtest`, `internal/test/i18ntest`, the apiparity guards and the touched scenarios | yes, when the task touches them | yes |
| the touched packages on PostgreSQL (`-tags enginecompare`) | yes, for tasks marked PG | yes |
| `make go-test` (coverage gate), `make test`, `-race`, `enginecompare` catalogues, `upgradetest`, full vitest | no | yes |
| vitest for the touched files, `tsc -b`, `pnpm lint` | yes | yes |

## Decisions taken where the spec leaves a choice

1. **The acknowledgement is a request field.** `notificationsAcknowledged` (boolean, default false) on `approve-app` and `install-app`. The stored `approved_notifications` now means "granted with the acknowledgement": it is `req.notifications && req.notificationsAcknowledged`. No new column: the migration and the change of its only two writers are one commit (Task 2), so nothing writes `true` into it without the acknowledgement at any point.
2. **Approval order** in `ApproveApp`: (a) the manifest's permissions differ from the request's (`origin`, `access`, `notifications`): `manifest_changed`, as today; (b) the install is already approved for the manifest's permissions: success, nothing written (a stale tab cannot downgrade a consented install); (c) compute `stored` = the request's permissions with `Notifications = notifications && acknowledged`; (d) the install is already approved for `stored`: success, nothing written (a bundle that never sends the acknowledgement mints one approval, not one per click); (e) otherwise delete the app's notifications for this user through the port, then upsert a new approval generation. Old grants are not revoked: only the notification bit can differ here, because any other manifest change already ran `invalidateApp`.
3. **A new approval starts with both switches on**; the upsert resets them when the approval id changes, exactly as it resets `launcher_text`. The uninstalled mark resets them too. `notify_send_since` (Decision 15) is the approval's time, truncated to the second, on a new approval and NULL on the uninstalled mark.
4. **Both switches off deletes all** of that user's stored notifications of the app, dismissed ones included, deliveries first; their ids are free again (owner ruling of 2026-12-08; the spec's older sentence that kept a dismissed row is replaced in the same commit as this plan). With only one switch off nothing is deleted: Send off alone skips the pending deliveries and keeps the rows for the dot; Dot off alone only hides the dot.
5. **A refused send has one code**, `authserver.app_notifications_not_approved` (HTTP 400, like the other app refusals), for: no approved install, or an approved one whose stored snapshot has notifications off (the manifest never asked, or the approval came without the acknowledgement). The check reads the stored snapshot, never the live manifest (Hardening rules). A token that is no longer live, belongs to another client or user, or whose app is unavailable or inert gets the frozen 401 `"Invalid access token"`.
6. **The limiter is its own instance** with a one-minute sliding window, constant rather than configurable (`ratelimit.New`, `Reserve` only, key `<user id>:<client id>`), like the grant ceiling's. The shared `authLimiter` uses the configurable `cfg.RateLimitWindow`. The handler charges it exactly once per request, right after the own-app principal check and before the body is decoded or validated, so malformed JSON, an oversized body and invalid fields are counted like every other outcome. The use cases do not charge.
7. **The cap counts unexpired active rows only.** Under the user lock a send first deletes that user's and app's expired rows of every state (deliveries first), then counts the active rows left and evicts by `(first_seen_at, id)`. An expired row can therefore never push out a live one. Dismissed rows are not counted and are kept until they expire, the app clears them or both switches go off: that is what keeps a dismissed id dismissed.
8. **A stored row of another approval generation** found under the same id is treated like an expired incarnation: deleted, then the id is free. It cannot normally exist (cleanup runs before every approval change); the branch keeps the invariant "a user's stored app rows belong to the current generation" self-healing.
9. **The dot needs a current grant**: `authserver` reads the client ids of the user's unrevoked, unexpired grants with one narrow query (`ListGrantedOAuthClientIDs`: no refresh hash, no redirect data) and the waiting pairs through the port, one query each per `get-app-list`, and only when the user has an approved notifying app.
10. **Held deliveries** (apps off, or an inert app) are looked at again every 15 minutes (`appHoldRecheck`, the value `unhandledRecheck` already uses); the common lifetime check ends them at the earlier of expiry and activation plus 24 hours.
11. **One new index**, `notifications_app_client_idx (client_id, user_id) WHERE kind = 'app'`, in this pull request's migration: a delete by client, or by client and user, no longer scans other apps' and users' rows (dismissed rows are outside the cap of 20, so their number is not bounded by it). Additive on both engines, no rebuild.
12. **The Inbox "Apps" section is last**, after Sharing: an app's notice never outranks Econumo's own items.
13. **Text is stored exactly as sent** and refused, not cleaned, when it holds a control or format character other than the zero-width joiner U+200D (kept so emoji sequences such as a family, a profession or the rainbow flag pass), a line or paragraph separator (U+2028, U+2029: a renderer may break a line there, which would break the fixed attribution layout), U+FFFD (what the JSON decoder leaves of invalid UTF-8), or one of the blank fillers U+115F, U+1160, U+3164 (Hangul) and U+2800 (braille blank), which are neither control nor format characters but render as nothing. A text that is empty after dropping joiners, variation selectors U+FE00 to U+FE0F, the fillers and surrounding space is refused as empty. The path is refused on what `ValidAppPath` refuses (U+200D included) plus the fillers. Precisely (`validAppNotificationPath`): `ValidAppPath` checks control, format, separator characters and U+FFFD in the raw string and, percent-decoded, only in the part before `?` or `#`; the fillers are checked in the raw string and in the whole string percent-decoded, a check skipped when the whole string does not decode. So a percent-encoded control or format character in the query or fragment is not refused, nor an encoded filler next to a malformed escape in the query. The id is refused on every control and format character (a tab, a bidi override, a zero-width character, U+0000), the two separators, the fillers and U+FFFD. An id is compared byte for byte, never trimmed. The filler rule lives in the notification validation only (`model.IsBlankFiller`), not in the shared `isAppInvisible`, so no manifest already stored becomes invalid on its next refresh. The expiry must re-format to exactly the string sent, so a fraction of a second or surrounding space is refused (`time.Parse` accepts a fraction the stored second would drop). At render the external messages drop control and format characters except U+200D, and the two separators, from the stored text (no length cut, the stored row unchanged), and `CleanName` drops the separators and the fillers from the app's name as well.
14. **Cross-feature PostgreSQL race tests** live in `internal/server` (tag `enginecompare`), the only package that may build both services with their real repositories and the glue. They force each order with a barrier (the `pause(t, hook, fn)` helper and the two-sided, two-pool rig of `notification_sweep_pgsql_test.go`); rounds of uncontrolled goroutines prove nothing about which side won and are not used.
15. **Turning Send on sends no backlog, whatever state a delivery was in.** The install stores `notify_send_since`, always a whole second computed in Go (never left to a column's own rounding: PostgreSQL's `TIMESTAMP(0)` rounds a fraction up half the time, SQLite's text format drops it): the approval's time truncated to the second at a new approval and, each time Send goes from off to on, the next whole second after the change (`now` truncated to the second, plus one second). An app notification is externally eligible only while Send is on and its `activated_at` is not before `notify_send_since` (NULL: no bound); `model.AppSendEligible` is the one place that says so. Otherwise the kind handler ends the delivery as `skipped` with error kind `off` the next time it prepares it, whatever returned it to `pending`: a temporary failure, Retry-After, a send that was not attempted, or an outcome recorded late. The check is part of the non-locking eligibility read, so dispatch still takes no user or client lock after a delivery lock (checked against `dispatch.go`: every path that returns a delivery to `pending` ends in a later `prepare`; a stale `sending` claim ends as the terminal `unknown` and is never sent again). Turning Send off still skips the pending deliveries at once. A terminal outcome is never rewritten. **The tie:** stored times have second precision, so everything activated in the second of the change or earlier is before the new bound and gets no external copy; a notification the app sends in the rest of that same second is stored and listed but gets no external copy either (the send creates deliveries only when `AppSendEligible(send, since, now)`). At an approval the bound is the approval's own second and a notification of that same second is eligible on both engines (the send truncates its `now` the same way): nothing exists from before a new approval, cleanup ran first. A change of Dot, or saving Send on while it is on, never moves the bound.
16. **Unknown-kind coverage survives.** Pull request 4's tests use the kind `app` as "a kind with no handler". Once `app` has one, a test-only seam in `internal/notification/export_test.go` removes a handler from one service's registry, so those tests keep proving what they proved.

## Where the code corrected the review or the spec

Each line was checked against the code of this branch. Where they differ, the code wins and the plan follows the code.

| Review or spec says | The code says | The plan does |
|---|---|---|
| The middleware's `Idempotency-Key` must be ignored on send and clear. | `internal/web/middleware/idempotency.go` guards `TokenScopeFull` only; an app's `read` or `write` token is never guarded. | No code. Task 9 pins it with a test (two identical sends with one key both answer 200). |
| The two routes are app-allowed and readonly-allowed. | `TestGuard_ReadonlyAllowedPathsAreAppDenied` requires every readonly-allowed path to be app-denied, with one exception for the launcher. | Task 9 extends that named exception to the two routes. |
| `notification` asks `authserver` for a locked access check, an eligibility read and install facts; `authserver` asks for deletes and waiting apps. | Turning Send off must skip deliveries already pending (a lazy skip at dispatch would release a backlog when Send goes off and on inside the time range wait); dismissal of an app row needs the client share lock; `user.Credentials` cannot answer which grant a token belongs to. | Two more port methods (`SkipPending`, `LockForDismiss`) and one credentials method (`OAuthTokenGrant`). The spec's Ownership paragraph is corrected in the same commit as this plan. |
| "Limits ... one-minute window, own scopes." | The shared limiter's window is `cfg.RateLimitWindow`. | Decision 6. |
| The id is "valid UTF-8". | `encoding/json` replaces invalid bytes with U+FFFD before `Validate()` runs, so invalid input cannot be told from a literal U+FFFD; PostgreSQL refuses U+0000 in `text` (`SELECT chr(0)`: "null character not permitted") and SQLite's `length()` stops at it (`length('a\0b')` is 1, checked with the system SQLite), which would defeat the table's CHECK. | An id holding U+FFFD or U+0000 is refused. The spec's Validation paragraph is corrected. |
| Cleanup runs "before the statement that removes or changes the approval". | Confirmed, and it matters more than stated: `notifications` has `FOREIGN KEY (user_id, client_id) REFERENCES oauth_app_installs ON DELETE CASCADE` and deliveries cascade from notifications, so a bare approval delete would lock notifications before deliveries, against the lock order. The uninstalled mark is an upsert that keeps the row, so nothing would cascade there at all. | Explicit deletes first, everywhere (Task 5). |
| A migration that turns the stored permission off could make the poller invalidate apps. | `RefreshApp` compares the client's stored manifest permissions with the fetched ones, never an install row; the migration touches installs only. | No loop, no revocation. Pinned by the migration test (grant, token and code survive). |
| Dismissal "takes the user lock before its notification lock". | `Service.Dismiss` today locks the notification row first and takes no user lock. | The low-balance path is untouched; an app row is detected by an unlocked read and dismissed in its own transaction in the right order (Task 11). |
| `dismiss-notification` "keeps its authentication for low-balance rows". | It is `denied` in `AppAccessRoutes`: no app token reaches it for any row. Sessions and personal tokens do. | The only new refusal is a personal token on an app row (Task 11). |
| The access check compares the install with the manifest. | Hardening rules and `CLAUDE.md`: checks read the stored snapshot, never the live manifest. | `LockForNotify`, the eligibility read, the list facts and the dot read `state` and `approved_notifications` of the install only (Decision 5). |
| The service worker may need to learn app links. | `web/sw/sw.js` accepts any version 1 payload whose `url` starts with one `/` and opens `pathname + search + hash`. | No worker change; a test pins an app deep link (Task 15). |
| Several goldens hold the app view. | Only `apps_lifecycle.golden` and `apps_launcher.golden` contain `"isApproved"`. | Those two, and Task 2's own new golden, change in Task 6 (two new fields per app), and only there. Task 2 adds its own scenario and changes no existing golden. |
| "A dismissed row is kept until its expiry even when both switches go off" (Universal notifications rules). | The owner ruled the other way on 2026-12-08: both off deletes everything of that app for that user. `DeleteAppNotificationsByClientUser` already deletes every state. | Decision 4; the spec's sentence is replaced in the same commit as this plan; a test sends a dismissed id again after off and on (Task 8). |
| Limits are "counted whatever the outcome". | `endpoint.Handle` requires the user, then decodes and validates (`httpx.DecodeValidate`), then calls the use case: a charge inside the use case never sees a malformed or invalid body. | The two handlers check the own-app principal, charge once, then call `endpoint.Handle` (Decision 6, Task 9). |
| Send off "skips pending deliveries"; on again "sends no backlog". | `dispatch.go` returns a claimed delivery to `pending` on a temporary failure, on Retry-After and on a send that was not attempted, and writes outcomes detached from the claim; a skip of `pending` rows alone misses a delivery that was `sending` at that moment. | Decision 15: `notify_send_since`. |
| Putting back a global app cleans its notifications. | `putBackGlobal` also runs for an install request of an already approved global app, where `DeleteUninstalledMark` matches no row. | Cleanup only when the install row read under the locks is in state `uninstalled` (Task 5). |
| A test posts to the user's deactivation route. | There is no deactivation HTTP route and no user-deletion command: deactivation is `(*user.Service).AdminDeactivate` and the CLI's `user:deactivate`. | Tested through those two (Task 5). |

### After the migration: the new normal state

An approved install whose snapshot has notifications off while the manifest asks for them, with live grants, is now a normal state (every install of such an app right after the upgrade, and every approval from a bundle that does not send the acknowledgement). Traced through the code:

- `get-app-list` / `viewApp`: `isApproved` false (`IsApprovedFor(manifest permissions)` fails), `isInstalled` true. The SPA shows the approval screen in place of the frame (`AppViewBody`).
- `issue-app-code`: refuses with `app_not_approved` (it requires `IsApprovedFor`). No new token until the user approves again.
- Grants and tokens issued earlier keep working for data access and refresh (`token.go` checks only that the app is not inert); nothing is revoked. They cannot send: the access check requires an approved install whose stored snapshot has notifications.
- `set-app-launcher` still writes (it needs `state = 'approved'` only).
- The daily poller and `RefreshApp`: no change detected, nothing invalidated.
- Re-approval from the new screen: a new approval id, switches on, old grants kept, old codes die (`approvalCurrent`).
- An app that never asked for notifications: its snapshot already had them off; the migration's UPDATE does not touch its row beyond the three new columns' defaults.
- A bundle loaded before the deploy and an app that asks for notifications: Allow stores a snapshot with notifications off and the screen stays (one approval generation, then no-ops) until the tab reloads. The stack is not on `main`, so such bundles exist only on development deployments.

## Shared contracts

Names here are used exactly by every task.

### Migration `20261213000000` (Task 2), verified on both engines in a throwaway copy

`internal/infra/storage/migrations/sqlite/20261213000000.sql`:

```sql
-- Per-app notification switches, both on by default, and the moment Send was
-- last turned on. The permission stored so far was accepted from an approval
-- screen that never showed it, so it is turned off everywhere: the user is
-- asked again. The index serves cleanup by client.
ALTER TABLE oauth_app_installs ADD COLUMN notify_send BOOLEAN DEFAULT '1' NOT NULL;
ALTER TABLE oauth_app_installs ADD COLUMN notify_dot BOOLEAN DEFAULT '1' NOT NULL;
ALTER TABLE oauth_app_installs ADD COLUMN notify_send_since DATETIME DEFAULT NULL;
UPDATE oauth_app_installs SET approved_notifications = false WHERE approved_notifications = true;
CREATE INDEX notifications_app_client_idx ON notifications (client_id, user_id) WHERE kind = 'app';
```

`internal/infra/storage/migrations/pgsql/20261213000000.sql`: the same comment, UPDATE and index, with

```sql
ALTER TABLE oauth_app_installs ADD COLUMN notify_send BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE oauth_app_installs ADD COLUMN notify_dot BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE oauth_app_installs ADD COLUMN notify_send_since TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL;
```

Additive on both engines: no table rebuild (no column is dropped or retyped, no CHECK changes), and the three columns are last, in this order, on both engines so the generated structs line up. The index is partial like the table's three other `kind = 'app'` indexes. SQLite's `EXPLAIN QUERY PLAN` uses it for `DeleteAppNotificationsByClient` and for the subselects of the by-client and by-client-and-user delivery deletes. `notify_send_since` stays NULL on every existing row: those rows hold no permission after the UPDATE, and the next approval sets it.

Pull request 4's `migration_20261212_test.go` and `migration_20261212_pgsql_test.go` migrate to the latest version and then compare the exact index list of `notifications`; with this migration they must stop at their own version (their `migrateUp` argument becomes `func() { run(appNotifySwitchesVersion) }`, which runs every migration below 20261213). Checked: with that change they pass on both engines beside the new test.

### Install queries (Tasks 2 and 6), both engines (`?` becomes `$n` on PostgreSQL)

In `oauth_server.sql`: `GetOAuthAppInstall` selects `..., updated_at, notify_send, notify_dot, notify_send_since`; `ListVisibleOAuthApps` adds `i.notify_send AS install_notify_send, i.notify_dot AS install_notify_dot, i.notify_send_since AS install_notify_send_since`; and

```sql
-- UpsertApprovedOAuthAppInstall: the INSERT names one more column, notify_send_since, with one more
-- parameter last (the 10th on both engines, so the parameter structs line up); the repository binds
-- in.NotifySendSince, which the service sets to the approval's time truncated to the second.
-- After the launcher_text line of the ON CONFLICT branch:
    notify_send = CASE WHEN oauth_app_installs.approval_id = excluded.approval_id THEN oauth_app_installs.notify_send ELSE true END,
    notify_dot = CASE WHEN oauth_app_installs.approval_id = excluded.approval_id THEN oauth_app_installs.notify_dot ELSE true END,
    notify_send_since = CASE WHEN oauth_app_installs.approval_id = excluded.approval_id THEN oauth_app_installs.notify_send_since ELSE excluded.notify_send_since END,
-- (not excluded.approved_at: the clock has sub-second precision, clock.Real is time.Now().UTC(), and the two engines
-- store it differently: SQLite's datetime text drops the fraction, PostgreSQL's TIMESTAMP(0) rounds it, up half the time)

-- in SetOAuthAppInstallUninstalled, after launcher_text = ''
    notify_send = true,
    notify_dot = true,
    notify_send_since = NULL,

-- name: SetOAuthAppNotifySwitches :execrows
-- notify_send_since moves only when Send goes from off to on.
UPDATE oauth_app_installs
SET notify_send_since = CASE WHEN notify_send = false AND sqlc.arg(send) = true THEN sqlc.arg(since) ELSE notify_send_since END,
    notify_send = sqlc.arg(send), notify_dot = sqlc.arg(dot), updated_at = sqlc.arg(now)
WHERE user_id = sqlc.arg(user_id) AND client_id = sqlc.arg(client_id) AND state = 'approved';
-- PostgreSQL needs the casts sqlc.arg(send)::boolean (both uses) and sqlc.arg(since)::timestamp.

-- name: ListGrantedOAuthClientIDs :many  (Task 6; replaces ListUnrevokedGrants on the dot's path)
SELECT DISTINCT client_id FROM oauth_grants
WHERE user_id = ? AND revoked_at IS NULL AND expires_at > ?;
```

All of these were generated with `sqlc generate` on both engines in the throwaway copy and `go build ./...` passed, the extra INSERT parameter included.

### Notification queries (Task 3), both engines

`<cols>` is the column list `GetNotification` already selects. After every change run `go test ./internal/infra/storage/sqlc/` (it guards the query files and the generated code).

```sql
-- name: GetAppNotification :one
SELECT <cols> FROM notifications
WHERE kind = 'app' AND user_id = ? AND client_id = ? AND app_notification_id = ?;

-- name: InsertAppNotification :exec
INSERT INTO notifications (id, user_id, kind, state, first_seen_at, activated_at, updated_at, client_id, approval_id, app_notification_id, app_text, app_path, expires_at)
VALUES (?, ?, 'app', 'active', ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateActiveAppNotification :execrows
-- Conditional on the state: a dismissal that won the row is never undone.
UPDATE notifications SET app_text = ?, app_path = ?, expires_at = ?, updated_at = ?
WHERE id = ? AND kind = 'app' AND state = 'active';

-- name: ListActiveAppNotificationIDs :many
SELECT id FROM notifications
WHERE kind = 'app' AND state = 'active' AND user_id = ? AND client_id = ?
ORDER BY first_seen_at, id;

-- name: DeleteAppDeliveriesOfNotification :exec
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT n.id FROM notifications n WHERE n.id = ? AND n.kind = 'app');

-- name: DeleteAppNotification :execrows
DELETE FROM notifications WHERE id = ? AND kind = 'app';

-- name: DeleteAppDeliveriesByClient :exec
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT n.id FROM notifications n WHERE n.kind = 'app' AND n.client_id = ?);

-- name: DeleteAppNotificationsByClient :execrows
DELETE FROM notifications WHERE kind = 'app' AND client_id = ?;

-- name: DeleteAppDeliveriesByClientUser :exec
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT n.id FROM notifications n WHERE n.kind = 'app' AND n.client_id = ? AND n.user_id = ?);

-- name: DeleteAppNotificationsByClientUser :execrows
DELETE FROM notifications WHERE kind = 'app' AND client_id = ? AND user_id = ?;

-- name: DeleteAppDeliveriesByUser :exec
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT n.id FROM notifications n WHERE n.kind = 'app' AND n.user_id = ?);

-- name: DeleteAppNotificationsByUser :execrows
DELETE FROM notifications WHERE kind = 'app' AND user_id = ?;

-- name: DeleteExpiredAppDeliveriesOf :exec
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT n.id FROM notifications n WHERE n.kind = 'app' AND n.user_id = ? AND n.client_id = ? AND n.expires_at <= ?);

-- name: DeleteExpiredAppNotificationsOf :execrows
DELETE FROM notifications WHERE kind = 'app' AND user_id = ? AND client_id = ? AND expires_at <= ?;

-- name: ListAppNotificationsByUser :many
SELECT <cols> FROM notifications
WHERE kind = 'app' AND state = 'active' AND user_id = ? AND expires_at > ?
ORDER BY activated_at DESC, id;

-- name: ListWaitingAppNotificationPairs :many
SELECT DISTINCT client_id, approval_id FROM notifications
WHERE kind = 'app' AND state = 'active' AND user_id = ? AND expires_at > ?;

-- name: ListExpiredAppNotifications :many
SELECT id, user_id FROM notifications
WHERE kind = 'app' AND expires_at <= ?
ORDER BY expires_at, id
LIMIT 100;

-- name: SkipPendingDeliveriesForApp :exec
UPDATE notification_deliveries SET status = 'skipped', error_kind = 'off'
WHERE status = 'pending' AND notification_id IN (
  SELECT n.id FROM notifications n WHERE n.kind = 'app' AND n.user_id = ? AND n.client_id = ?);
```

All of the above were generated with `sqlc generate` on both engines in the throwaway copy, and `go build ./...` passed afterwards.

### `internal/model` (Tasks 2, 3, 4)

```go
// app.go (Task 2): OAuthAppInstall gains
NotifySend      bool
NotifyDot       bool
NotifySendSince *time.Time // nil: no bound
// app.go (Task 8)
func HasAppInvisible(s string) bool // true when s holds a control or format character or a line or paragraph separator (isAppInvisible), U+FFFD included

// notification.go (Task 3)
const NotificationKindApp NotificationKind = "app"

type AppNotificationFacts struct {
	ClientID   vo.Id
	ApprovalID vo.Id
	Key        string    // the app's own id for the notification
	Text       string
	Path       string    // "" when the app gave none (stored NULL)
	ExpiresAt  time.Time
}
// Notification gains: App *AppNotificationFacts (non-nil exactly when Kind == NotificationKindApp)

// app_notify.go (new, Task 3): what the two features say to each other
type AppNotifyAccess struct {
	ApprovalID vo.Id
	Send, Dot  bool
	SendSince  *time.Time
}

// AppSendEligible reports whether a notification activated at activatedAt may
// go to external channels: Send is on and the activation is not before the
// moment Send was last turned on. Both times are compared at second precision.
func AppSendEligible(send bool, since *time.Time, activatedAt time.Time) bool

type AppNotifyState int

const (
	AppNotifyAllowed AppNotifyState = iota + 1
	AppNotifyHeld    // apps are off, or the app is inert: keep the delivery
	AppNotifyGone    // no app, no approved install with notifications: skip it
)

type AppNotifyEligibility struct {
	State      AppNotifyState
	ApprovalID vo.Id
	Send       bool
	SendSince  *time.Time
	Name       string // localized manifest name
}

type AppNotifyFacts struct {
	ClientID, ApprovalID vo.Id
	Name, Logo, Icon     string
	Send, Dot            bool
}

type AppNotificationPair struct{ ClientID, ApprovalID vo.Id }
```

### Ports

`internal/notification/ports.go` (Task 3 declares, Task 4 implements in `authserver`):

```go
// AppFacts is what authserver knows about an app's right to notify.
type AppFacts interface {
	// LockForNotify runs in the caller's transaction with the user's row
	// already locked. It takes the client share lock and re-checks the
	// presenting token, the app and the install.
	LockForNotify(ctx context.Context, userID, clientID, tokenID vo.Id) (model.AppNotifyAccess, error)
	// LockForDismiss takes the client share lock alone; errs.NotFound when the client is gone.
	LockForDismiss(ctx context.Context, userID, clientID vo.Id) error
	// NotifyEligibility takes no lock.
	NotifyEligibility(ctx context.Context, userID, clientID vo.Id, lang string) (model.AppNotifyEligibility, error)
	// NotifyingApps lists the user's apps that may notify right now (approved,
	// the stored snapshot has notifications, not inert); empty while apps are off.
	NotifyingApps(ctx context.Context, userID vo.Id, lang string) ([]model.AppNotifyFacts, error)
}
```

`internal/authserver/ports.go` (Task 5):

```go
// AppNotifications is what the notification feature does for an app's rows.
// Every method runs in the caller's transaction and deletes deliveries first.
type AppNotifications interface {
	DeleteForClient(ctx context.Context, clientID vo.Id, userID *vo.Id) error
	DeleteForUser(ctx context.Context, userID vo.Id) error
	SkipPending(ctx context.Context, clientID, userID vo.Id) error
	Waiting(ctx context.Context, userID vo.Id, now time.Time) ([]model.AppNotificationPair, error)
}
func (s *Service) SetAppNotifications(p AppNotifications) // nil (bare test services) = no notifications exist
```

`internal/authserver/ports.go`, `Credentials` gains (Task 4; implemented in `internal/user/oauth_tokens.go`):

```go
// OAuthTokenGrant returns the grant of the user's live OAuth access token;
// ok is false when the token is not the user's, not live or not an OAuth token.
OAuthTokenGrant(ctx context.Context, userID, tokenID vo.Id) (grantID vo.Id, ok bool, err error)
```

Glue: `internal/server/glue_notification_apps.go` (`NewNotificationApps(*appauthserver.Service) appnotification.AppFacts`) and `internal/server/glue_authserver_notifications.go` (`NewAuthServerNotifications(*appnotification.Service) appauthserver.AppNotifications`). Both are plain pass-throughs: the transaction is in `ctx`.

### Routes

| Method and path | Token | `AppAccessRoutes` | Readonly | Body | Answer |
|---|---|---|---|---|---|
| `POST /api/v1/notification/send-app-notification` | the app's own OAuth token, `read` or `write` | `writes(activity.SubjectNotification, activity.VerbSent)` | allowed | `{"id","text","path"?,"expiresAt"?}` | `{}` |
| `POST /api/v1/notification/clear-app-notification` | the same | `writes(activity.SubjectNotification, activity.VerbRemoved)` | allowed | `{"id"}` | `{}` |
| `GET /api/v1/notification/get-app-notification-list` | live session | denied | n/a | none | `{"items":[...],"apps":{...}}` |
| `POST /api/v1/notification/dismiss-notification` (existing) | unchanged; an app row needs a live session | unchanged | unchanged | `{"id"}` | unchanged |
| `POST /api/v1/authserver/set-app-notifications` | live session | denied | allowed | `{"id","send","dot"}` | the app view |
| `POST /api/v1/authserver/approve-app`, `install-app` (existing) | unchanged | unchanged | unchanged | gain `"notificationsAcknowledged"` | unchanged |

Wire shapes:

```json
// send-app-notification request
{"id": "rent-2026-12", "text": "Rent is due tomorrow", "path": "/bills/7", "expiresAt": "2026-12-20 09:00:00"}

// get-app-notification-list data
{"items": [{"id": "<notification uuid>", "appId": "<client uuid>", "text": "Rent is due tomorrow", "path": "/bills/7", "expiresAt": "2026-12-20 09:00:00"}],
 "apps": {"<client uuid>": {"name": "Notes", "logo": "data:image/png;base64,...", "icon": "extension"}}}

// each app of get-app-list gains
"notificationSettings": {"send": true, "dot": true}, "hasNotifications": false
```

`items` is never null and `apps` is never null; `path` is `""` when the app gave none; `apps` holds only apps with an item.

DTOs (`internal/model/notification_dto.go`, `internal/model/app_dto.go`):

```go
type SendAppNotificationRequest struct {
	ID        string  `json:"id"`
	Text      string  `json:"text"`
	Path      *string `json:"path"`
	ExpiresAt *string `json:"expiresAt"`
}
type ClearAppNotificationRequest struct {
	ID string `json:"id"`
}
type AppNotificationItem struct {
	ID        string `json:"id"`
	AppID     string `json:"appId"`
	Text      string `json:"text"`
	Path      string `json:"path"`
	ExpiresAt string `json:"expiresAt"`
}
type AppNotificationApp struct {
	Name string `json:"name"`
	Logo string `json:"logo"`
	Icon string `json:"icon"`
}
type GetAppNotificationListResult struct {
	Items []AppNotificationItem         `json:"items"`
	Apps  map[string]AppNotificationApp `json:"apps"`
}
// app_dto.go
type AppNotificationSettings struct {
	Send bool `json:"send"`
	Dot  bool `json:"dot"`
}
type SetAppNotificationsRequest struct {
	ID   string `json:"id"`
	Send *bool  `json:"send"`
	Dot  *bool  `json:"dot"`
}
// AppView gains, after LauncherText:
//   NotificationSettings AppNotificationSettings `json:"notificationSettings"`
//   HasNotifications     bool                    `json:"hasNotifications"`
// ApproveAppRequest and InstallAppRequest gain:
//   NotificationsAcknowledged bool `json:"notificationsAcknowledged"`
```

Validation (exact English strings, field then message; the shape is the one `SetAppLauncherRequest.Validate` uses):

| Field | Rule | Message |
|---|---|---|
| `id` | 1 to 200 code points, `!model.HasAppInvisible(id)` (every control and format character, U+2028, U+2029, U+FFFD) and no `model.IsBlankFiller` rune | `Id must be 1 to 200 characters` |
| `text` | not blank after dropping U+200D, U+FE00 to U+FE0F and the fillers, then `strings.TrimSpace` | `Text must not be empty` |
| `text` | at most 200 code points | `Text must be at most 200 characters` |
| `text` | no control or format character except U+200D, no U+2028, U+2029, U+FFFD, no `model.IsBlankFiller` rune (U+115F, U+1160, U+3164, U+2800) | `Text must not contain control characters` |
| `path` | absent or null, or `model.ValidAppPath` and no filler, raw or percent-encoded | `Path is not valid` |
| `expiresAt` | absent or null, or parses with `datetime.Layout` (UTC) and re-formats to exactly the string sent | `Expiry is not valid` |
| `expiresAt` | after now and at most 30 days ahead (checked in the use case before any lock, same error shape) | `Expiry must be in the future and at most 30 days ahead` |
| `send`, `dot` (`set-app-notifications`) | both present | `Send and dot are required` (field `send`) |

Constants (`internal/notification/app.go`): `AppNotificationDefaultLifetime = 7 * 24 * time.Hour`, `AppNotificationMaxLifetime = 30 * 24 * time.Hour`, `AppNotificationsPerApp = 20`, `RateScopeAppNotifySend = "app-notify-send"` (20 per minute), `RateScopeAppNotifyClear = "app-notify-clear"` (120 per minute), `appHoldRecheck = 15 * time.Minute`.

### Rendering (Task 7)

```go
// internal/notification/message_app.go
type AppMessageFacts struct {
	ClientID   vo.Id
	Name, Text string
	Path       string // "" when none
}
func AppLinkPath(clientID vo.Id, path string) string // "/apps/<id>", plus "?p=" + url.QueryEscape(path) when path != ""
func AppBaseURL(appURL string) string                // ECONUMO_URL reduced to scheme and host like InboxURL, "" when unusable
func RenderAppNotification(lang string, f AppMessageFacts, baseURL string) string
func RenderAppPush(lang string, f AppMessageFacts, notificationID vo.Id, expires time.Time) PushContent
```

Telegram text, exactly three lines joined by `\n` (two when `baseURL` is empty), no parse mode, no entities:

```
App: Notes
Rent is due tomorrow
Open in Econumo: https://econumo.test/apps/0190c4c2-7a3b-7c8d-9e0f-123456789abc?p=%2Fbills%2F7
```

Push payload (version 1, through the existing `encodePush`): `tag` the notification's id, `title` `App: Notes`, `body` the text, `url` `/apps/0190c4c2-7a3b-7c8d-9e0f-123456789abc?p=%2Fbills%2F7`, `expires` the deadline's Unix time. The name goes through `CleanName`; the text (Telegram and push body) drops control and format characters except U+200D, and U+2028/U+2029, with no length cut. `url.QueryEscape` and the SPA's `appSearchParams` encode alike (a space is `+`).

### Locale keys (all 11 catalogues; the task that first uses a key adds it)

| Key | en | de | es | fr | it | nl | pl | pt | ru | uk | zh |
|---|---|---|---|---|---|---|---|---|---|---|---|
| `apps.activity.verb.sent` (T9) | sent | gesendet | enviado | envoyé | inviato | verzonden | wysłano | enviado | отправлено | надіслано | 已发送 |
| `errors.authserver.app_notifications_not_approved` (T4) | This app isn't approved to send notifications. | Diese App darf keine Benachrichtigungen senden. | Esta aplicación no tiene permiso para enviar notificaciones. | Cette application n'est pas autorisée à envoyer des notifications. | Questa app non è autorizzata a inviare notifiche. | Deze app mag geen meldingen sturen. | Ta aplikacja nie ma zgody na wysyłanie powiadomień. | Esta aplicação não tem permissão para enviar notificações. | Этому приложению не разрешено присылать уведомления. | Цьому застосунку не дозволено надсилати сповіщення. | 此应用未获准发送通知。 |
| `notifications.app.title` (T7) | App: {name} | App: {name} | Aplicación: {name} | Application : {name} | App: {name} | App: {name} | Aplikacja: {name} | Aplicação: {name} | Приложение: {name} | Застосунок: {name} | 应用：{name} |
| `notifications.app.open` (T7) | Open in Econumo: {url} | In Econumo öffnen: {url} | Abrir en Econumo: {url} | Ouvrir dans Econumo : {url} | Apri in Econumo: {url} | Open in Econumo: {url} | Otwórz w Econumo: {url} | Abrir no Econumo: {url} | Открыть в Econumo: {url} | Відкрити в Econumo: {url} | 在 Econumo 中打开：{url} |
| `apps.approval.notifications` (T16) | It will be able to send you notifications. | Sie kann Ihnen Benachrichtigungen senden. | Podrá enviarte notificaciones. | Elle pourra vous envoyer des notifications. | Potrà inviarti notifiche. | De app kan u meldingen sturen. | Będzie mogła wysyłać Ci powiadomienia. | Poderá enviar-lhe notificações. | Оно сможет присылать вам уведомления. | Він зможе надсилати вам сповіщення. | 它将能够向您发送通知。 |
| `apps.app.notifications` (T13) | Notifications | Benachrichtigungen | Notificaciones | Notifications | Notifiche | Meldingen | Powiadomienia | Notificações | Уведомления | Сповіщення | 通知 |
| `apps.app.notifySend` (T13) | Send notifications | Benachrichtigungen senden | Enviar notificaciones | Envoyer des notifications | Invia notifiche | Meldingen sturen | Wysyłaj powiadomienia | Enviar notificações | Присылать уведомления | Надсилати сповіщення | 发送通知 |
| `apps.app.notifySendHint` (T13) | Notifications from this app reach you the same way as Econumo's own. | Benachrichtigungen dieser App erreichen Sie auf demselben Weg wie die von Econumo. | Las notificaciones de esta aplicación te llegan igual que las de Econumo. | Les notifications de cette application vous parviennent de la même façon que celles d'Econumo. | Le notifiche di questa app ti arrivano allo stesso modo di quelle di Econumo. | Meldingen van deze app bereiken u op dezelfde manier als die van Econumo. | Powiadomienia z tej aplikacji docierają do Ciebie tak samo jak powiadomienia Econumo. | As notificações desta aplicação chegam-lhe da mesma forma que as do Econumo. | Уведомления этого приложения приходят так же, как уведомления самого Econumo. | Сповіщення цього застосунку надходять так само, як сповіщення самого Econumo. | 此应用的通知会以与 Econumo 自身通知相同的方式送达。 |
| `apps.app.notifyDot` (T13) | Show a dot on the icon | Punkt am Symbol anzeigen | Mostrar un punto en el icono | Afficher un point sur l'icône | Mostra un punto sull'icona | Stip op het pictogram tonen | Pokazuj kropkę na ikonie | Mostrar um ponto no ícone | Показывать точку на значке | Показувати крапку на значку | 在图标上显示圆点 |
| `apps.app.notifyDotHint` (T13) | The dot stays while the app has notifications waiting. | Der Punkt bleibt, solange die App wartende Benachrichtigungen hat. | El punto se muestra mientras la aplicación tenga notificaciones pendientes. | Le point reste affiché tant que l'application a des notifications en attente. | Il punto resta finché l'app ha notifiche in attesa. | De stip blijft staan zolang de app meldingen voor u heeft. | Kropka jest widoczna, dopóki aplikacja ma oczekujące powiadomienia. | O ponto mantém-se enquanto a aplicação tiver notificações por ver. | Точка видна, пока у приложения есть непросмотренные уведомления. | Крапку видно, доки застосунок має непереглянуті сповіщення. | 只要该应用有待处理的通知，圆点就会一直显示。 |
| `apps.app.notifyFailed` (T13) | Couldn't save. Try again. | Speichern fehlgeschlagen. Versuchen Sie es erneut. | No se pudo guardar. Inténtalo de nuevo. | Enregistrement impossible. Réessayez. | Impossibile salvare. Riprova. | Opslaan is mislukt. Probeer het opnieuw. | Nie udało się zapisać. Spróbuj ponownie. | Não foi possível guardar. Tente novamente. | Не удалось сохранить. Попробуйте ещё раз. | Не вдалося зберегти. Спробуйте ще раз. | 无法保存，请重试。 |
| `notifications.settings.apps` (T13) | Apps | Apps | Aplicaciones | Applications | App | Apps | Aplikacje | Aplicações | Приложения | Застосунки | 应用 |
| `notifications.settings.apps_hint` (T13) | These apps may send you notifications. Open an app to change that. | Diese Apps dürfen Ihnen Benachrichtigungen senden. Öffnen Sie eine App, um das zu ändern. | Estas aplicaciones pueden enviarte notificaciones. Abre una aplicación para cambiarlo. | Ces applications peuvent vous envoyer des notifications. Ouvrez une application pour modifier ce réglage. | Queste app possono inviarti notifiche. Apri un'app per cambiare questa impostazione. | Deze apps mogen u meldingen sturen. Open een app om dat te wijzigen. | Te aplikacje mogą wysyłać Ci powiadomienia. Otwórz aplikację, aby to zmienić. | Estas aplicações podem enviar-lhe notificações. Abra uma aplicação para alterar isso. | Эти приложения могут присылать вам уведомления. Откройте приложение, чтобы это изменить. | Ці застосунки можуть надсилати вам сповіщення. Відкрийте застосунок, щоб це змінити. | 这些应用可以向你发送通知。打开应用即可更改。 |
| `notifications.settings.about` (T13, changed) | Econumo notifies you about things that need your attention, such as an account that won't have enough money for an upcoming payment. | Econumo benachrichtigt Sie über Dinge, die Ihre Aufmerksamkeit brauchen, zum Beispiel wenn auf einem Konto nicht genug Geld für eine anstehende Zahlung sein wird. | Econumo te avisa de lo que necesita tu atención, por ejemplo cuando una cuenta no tendrá suficiente dinero para un pago próximo. | Econumo vous avertit de ce qui demande votre attention, par exemple lorsqu'un compte n'aura pas assez d'argent pour un paiement à venir. | Econumo ti avvisa di ciò che richiede la tua attenzione, ad esempio quando un conto non avrà abbastanza denaro per un pagamento in arrivo. | Econumo waarschuwt u voor zaken die uw aandacht vragen, bijvoorbeeld wanneer een rekening niet genoeg geld heeft voor een komende betaling. | Econumo powiadamia o sprawach, które wymagają uwagi, na przykład gdy na koncie zabraknie pieniędzy na nadchodzącą płatność. | O Econumo avisa sobre o que precisa da sua atenção, por exemplo quando uma conta não vai ter dinheiro suficiente para um pagamento próximo. | Econumo сообщит о том, что требует внимания, например если на счёте не хватит денег на предстоящий платёж. | Econumo повідомить про те, що потребує уваги, наприклад якщо на рахунку забракне грошей на майбутній платіж. | 当有事情需要你留意时，Econumo 会提醒你，例如某个账户的钱不足以支付即将到来的付款。 |
| `apps.sidebar.hasNotifications` (T14) | {name}: notifications waiting | {name}: wartende Benachrichtigungen | {name}: notificaciones pendientes | {name} : notifications en attente | {name}: notifiche in attesa | {name}: meldingen | {name}: oczekujące powiadomienia | {name}: notificações por ver | {name}: есть уведомления | {name}: є сповіщення | {name}：有待处理的通知 |
| `inbox.sections.apps` (T15) | Apps | Apps | Aplicaciones | Applications | App | Apps | Aplikacje | Aplicações | Приложения | Застосунки | 应用 |
| `inbox.apps.open` (T15) | Open {name} | {name} öffnen | Abrir {name} | Ouvrir {name} | Apri {name} | {name} openen | Otwórz {name} | Abrir {name} | Открыть {name} | Відкрити {name} | 打开 {name} |
| `inbox.apps.dismiss` (T15) | Dismiss | Verwerfen | Descartar | Ignorer | Ignora | Negeren | Odrzuć | Ignorar | Скрыть | Приховати | 忽略 |

`inbox.apps.dismiss` copies each catalogue's `inbox.low_balance.dismiss`. The `notifications.*` keys in `zh` keep that namespace's `你`; the `apps.*` keys keep `您`.

## File map

| File | Task | Responsibility |
|---|---|---|
| `internal/notification/window.go` (new) | 1, 7 | the recipient's time range helpers (moved), then `timeRange` |
| `internal/infra/storage/migrations/{sqlite,pgsql}/20261213000000.sql`, `migration_20261213_test.go`, `migration_20261213_pgsql_test.go` (new); `migration_20261212_test.go`, `migration_20261212_pgsql_test.go` (scoped to their version) | 2 | the switches, `notify_send_since`, the client index, the permission turned off, the proof |
| `internal/infra/storage/sqlc/query/{sqlite,pgsql}/oauth_server.sql`, `notifications.sql`, `gen/**` | 2, 3, 6 | queries above |
| `internal/model/app.go`, `app_dto.go`, `notification.go`, `notification_dto.go`, `app_notify.go` (new) | 2 to 11 | types above |
| `internal/authserver/install.go` | 2, 5, 6 | the acknowledgement; cleanup before a replaced approval and before an uninstalled mark is removed; the app view's new fields |
| `internal/authserver/notify.go` (new), `ports.go`, `internal/shared/errs/codes.go` | 4 | the four `AppFacts` methods, the refusal code |
| `internal/authserver/notify_switches.go` (new), `internal/authserver/api/apps.go` | 6 | `SetAppNotifySwitches`, the dot helper, the handler beside `SetAppOrder` |
| `internal/user/oauth_tokens.go`; the fakes `stubCreds` (`internal/authserver/api/endpoints_test.go`), `fakeCreds` (`internal/authserver/oauthhttp/handler_test.go`), `internal/authserver/helpers_test.go` | 4 | `OAuthTokenGrant` |
| `internal/authserver/invalidate.go`, `grants.go` | 5 | cleanup first in `dropClientAccess` and `RevokeAllForUser` |
| `internal/authserver/repo/{repo,sqlite,pgsql}.go`, `internal/notification/repo/{repo,sqlite,pgsql}.go` | 2, 3, 6 | adapters and hydration |
| `internal/notification/app.go` (new) | 3, 5, 8 | constants, cleanup methods, send and clear |
| `internal/notification/kind_app.go`, `message_app.go`, `message_app_fixture_test.go` (new); `export_test.go`, `kind_internal_test.go`, `other_kind_test.go` | 7 | the handler and rendering; the unknown-kind tests keep their meaning through a test-only seam |
| `internal/notification/api/{routes.go,app.go (new)}`, `internal/web/middleware/{auth.go,appaccess.go}`, `internal/shared/activity/activity.go` | 6, 9, 11 | routes, the exception, classifications, `VerbSent` |
| `internal/notification/app_sweep.go` (new), `worker.go` | 10 | expiry |
| `internal/notification/app_list.go` (new), `list.go`, `internal/notification/api/list.go` | 11 | the list; dismissal of an app row (`Handlers.DismissNotification` passes the token id) |
| `internal/server/{glue_notification_apps.go,glue_authserver_notifications.go (new),server.go}`, `internal/cli/container.go` | 4, 5, 9 | wiring |
| `internal/server/app_notify_lock_pgsql_test.go` (new) | 5, 6, 8, 9, 10, 11 | barrier-controlled races on PostgreSQL, real wiring, two pools |
| `internal/test/fixture/entities.go`, `internal/test/apiparity/{fixture_apps.go,catalogue_apps.go,catalogue_app_notifications.go (new)}`, guards, `testdata/golden/*` | 2, 6, 9, 11 | fixtures and scenarios |
| `web/src/api/{apps.ts,notification.ts}`, `web/src/api/dto/{apps.ts,notification.ts}`, `web/src/app/queryKeys.ts`, `web/src/lib/{metrics.ts,queryPersist.ts}` | 12 | client plumbing |
| `web/src/features/apps/{queries.ts,session.ts,persist.ts}`, `web/src/features/notifications/queries.ts`, `web/src/features/authserver/queries.ts` | 12 | hooks (beside `useAppMutation`, which is private to `queries.ts`), teardown, the two missing invalidations |
| `web/src/features/apps/AppSettingsPage.tsx`, `web/src/features/notifications/NotificationsPage.tsx` | 13 | switches, the apps list |
| `web/src/features/apps/SidebarApps.tsx` | 14 | the dot |
| `web/src/features/inbox/{AppNotificationsSection.tsx (new),useInbox.ts,InboxPage.tsx}`, `web/sw/sw.test.ts` | 15 | the Inbox section |
| `web/src/features/apps/{AppApproval.tsx,ApproveAppPanel.tsx,InstallByAddress.tsx}` | 16 | consent, last |
| `docs/apps.md`, `docs/regression-test-plan.md`, `CLAUDE.md`, the spec | 17 | docs |

## Review Focus

Inputs and conditions the spec implies that are most likely to bite a person, each pinned by a test in the task named:

1. **A send racing an uninstall or a reclaim** leaves no row and no delivery behind, and never deadlocks, whichever wins (Tasks 5 and 9, PostgreSQL, both orders forced).
2. **A user dismissed a notification and the app sends the same id again**: it stays dismissed, the text does not change, nothing is delivered, until the dismissed row expires, the app clears it or the user turns both switches off (Tasks 6 and 8).
3. **The app sends while the user's switches are both off, then the user turns them on**: nothing appears from before, and the app saw the same answer throughout (Tasks 6 and 8).
4. **The user turns Send off and on again while a message is on its way** (claimed, failed for now, told to retry later, not attempted, or its outcome recorded late): the old notice is never sent afterwards (Task 7 and Task 9, PostgreSQL).
5. **A text built to look like Econumo's own warning or to hide its sender** (bidi overrides, zero-width characters, a newline followed by "Low balance") is refused at the route, and what is delivered always starts with the attribution line (Tasks 7 and 8).
6. **A path that is not an app path** (`//evil.test`, a scheme, a backslash, 201 bytes) is refused at the route, and the Inbox opens the app without `p` if a stored path is ever unusable (Tasks 8 and 15).
7. **A user with read-only access (trial ended)** still receives, dismisses and switches; the app's send is not answered 402 (Tasks 6, 9, 11).
8. **An approval sent by a screen that did not show the line** never lets the app notify, whatever `notifications` it carries, including right after the upgrade (Task 2).
9. **A phone that went offline, a failed refresh, or a sign-out in another tab** shows no app notice, no badge count from apps and no dot from what an earlier response said (Tasks 12, 14, 15).
10. **A token revoked after the middleware admitted the request** stores nothing (Task 9, PostgreSQL).

---

Every task below starts with: read the Global Constraints, Decisions, corrections and Shared contracts sections of this plan; names listed there are used exactly. Tasks marked **[security]** or **[data]** get the careful reviewer. Tasks marked **PG** also run their packages on PostgreSQL locally.

### No intermediate commit lets an app notify without shown consent

An app can store or deliver a notification only for an install whose stored `approved_notifications` is true (`LockForNotify`, the eligibility read, the list facts and the dot all read that column and nothing else). Task 2 turns the column off everywhere and, in the same commit, makes both of its writers require the acknowledgement. No screen sends the acknowledgement before Task 16. Per task:

| Task | Why no install can hold the permission, or use it, after this commit |
|---|---|
| 1 | A move only. The branch still has no route that stores an app notification. |
| 2 | The migration sets the column false on every row; `ApproveApp` and `insertUserApp`, its only writers, now store `notifications && notificationsAcknowledged`; no client sends the field. A bundle loaded earlier replays bodies without it (tested: after the upgrade, the old approve and install bodies never grant). |
| 3 | Types and repository methods only; nothing calls them from a route. |
| 4 | The access check exists and refuses every install (the column is false everywhere); still no send route. |
| 5 | Cleanup only deletes. |
| 6 | The switches route changes two columns of an approved install and deletes or skips; it cannot set the permission. |
| 7 | The handler prepares deliveries of rows that cannot exist yet, and skips any whose install lacks the permission. |
| 8 | The send use case exists but has no route; it calls `LockForNotify` first, which refuses every install. |
| 9 | The routes are live and refuse every app with `authserver.app_notifications_not_approved`: the column is false everywhere and only an acknowledged approval can set it. A hand-made request with `notificationsAcknowledged: true` is the user's own live session saying so, not the app. |
| 10, 11 | Expiry deletes; the list and dismissal read and hide. |
| 12 | Client plumbing. The DTOs gain `notificationsAcknowledged`, but no component sets it. |
| 13, 14, 15 | The switches, the dot and the Inbox section: every control the consent sentence promises now exists, still with nothing to show. |
| 16 | The approval screen shows the sentence and sends the acknowledgement. This is the first commit after which an install can hold the permission, and cleanup (5), the switches (6, 13), the handler (7), limits (9), expiry (10), the user's list and dismissal (11, 15) and the dot (14) are all in place. |
| 17 | Docs. |

### Task 1: The time range helpers move to their own file (move only)

**Files:**
- Create: `internal/notification/window.go`
- Modify: `internal/notification/reconcile.go`, `internal/notification/dispatch.go`

**Interfaces:**
- Produces (unchanged names, new home): `type recipientView`, `func (v recipientView) inWindow(now time.Time) bool`, `func localDay(now time.Time, loc *time.Location) (today, until time.Time)`, `func messageBounds(dest *model.Destination, view recipientView, now, lifetime time.Time) (Message, bool)`, `func nextWindowCheck(view recipientView, now time.Time) time.Time`.

- [ ] **Step 1: Move** the five declarations above, with their comments, byte for byte into `window.go` (package `notification`). Nothing else changes; no test is added or edited.

- [ ] **Step 2: Verify the move changed nothing**

Run: `go build ./... && go vet ./internal/notification/ && go test ./internal/notification/... && git diff --stat`
Expected: PASS; `git diff -M --stat` shows only the three files, and `git diff | grep '^[-+]' | grep -v '^[-+][-+]' | sed 's/^.//' | sort | uniq -c | awk '$1 % 2'` prints at most import lines (every other removed line is added once).

- [ ] **Step 3: Commit**

```bash
git add internal/notification
git commit -m "refactor(notification): the recipient's time range helpers move to window.go (move only)"
```

---

### Task 2: The migration and the acknowledgement, in one commit [security] [data] PG

The migration turns every stored permission off; the two writers of `approved_notifications` (`ApproveApp` and `insertUserApp`, the only ones: CLI registration, refresh and token refresh never write it) stop accepting it without the acknowledgement. They land together: with the migration alone, a bundle already loaded could write `true` again between two commits and nothing would ever turn it off.

**Files:**
- Create: `internal/infra/storage/migrations/sqlite/20261213000000.sql`, `internal/infra/storage/migrations/pgsql/20261213000000.sql`
- Create: `internal/infra/storage/migrations/migration_20261213_test.go`, `internal/infra/storage/migrations/migration_20261213_pgsql_test.go`
- Modify: `internal/infra/storage/migrations/migration_20261212_test.go`, `migration_20261212_pgsql_test.go` (their `migrateUp` argument becomes `func() { run(appNotifySwitchesVersion) }` instead of `func() { run("") }`: they assert the exact index list of `notifications` as migration 20261212 leaves it, and this migration adds an index)
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/oauth_server.sql`, regenerate `internal/infra/storage/sqlc/gen/**`
- Modify: `internal/model/app.go`, `internal/model/app_dto.go`, `internal/authserver/repository.go`, `internal/authserver/repo/{repo,sqlite,pgsql}.go`, `internal/authserver/install.go`
- Modify: `internal/test/fixture/entities.go` (the `OAuthAppInstall` fixture gains `NotifySendOff`, `NotifyDotOff bool`, inverted so the zero value is the column default, and `NotifySendSince time.Time`, zero = NULL; the INSERT names the three columns and binds `!in.NotifySendOff`, `!in.NotifyDotOff`)
- Modify: `internal/test/apiparity/fixture_apps.go` (`SeedNotifyingApp`: a global app "Alerts", `AppAlertsClientID`, `AppAlertsOrigin = "https://alerts.example.test"`, manifest with `"notifications": true` and `access` `read`, no install), `internal/test/apiparity/catalogue_apps.go`, one new golden
- Test: `internal/authserver/repo/repo_integration_test.go`, `internal/authserver/install_test.go`, `internal/authserver/userinstall_test.go`

**Interfaces:**
- Produces: `model.OAuthAppInstall.NotifySend`, `.NotifyDot` (bool), `.NotifySendSince *time.Time`; `Repository.SetNotifySwitches(ctx context.Context, userID, clientID vo.Id, send, dot bool, since, now time.Time) (int64, error)` (rows changed; 0 when the install is not approved; `since` is stored only when Send goes from off to on); `ApproveAppRequest.NotificationsAcknowledged`, `InstallAppRequest.NotificationsAcknowledged` (`json:"notificationsAcknowledged"`); in `install.go`, `func grantedPermissions(want model.AppPermissions, acknowledged bool) model.AppPermissions` (returns `want` with `Notifications = want.Notifications && acknowledged`).

- [ ] **Step 1: Write the failing migration test** (shared body, one driver per engine, the layout of `migration_20261212_test.go` and `migration_20261212_pgsql_test.go`)

```go
const appNotifySwitchesVersion = "20261213000000"

// migration_20261213_test.go: TestMigration20261213_SwitchesOnAndStoredPermissionOff opens SQLite like production
// (sqlite.New().Open, "file:app_notify_switches?mode=memory&cache=shared"), runs every migration below the version,
// then calls checkAppNotifySwitches(t, db, identity rebind, run all).
// migration_20261213_pgsql_test.go (//go:build enginecompare): TestMigration20261213Pgsql_SwitchesOnAndStoredPermissionOff
// does the same in its own schema test_migration_20261213 with the ?-to-$n rebind. Both drivers copy their
// 20261212 counterparts line for line apart from the names. The shared body, as run on both engines:

// Shared by both engines. Seeds, at the schema right before the migration, two
// users, one app, an approved install that holds the notifications permission
// with a live grant, token, code and an app notification with a delivery, an
// approved install without the permission and an uninstalled mark; then proves
// the migration turns the permission off, adds both switches on, and touches
// nothing else (the approval id, grants, tokens, codes, the notification).
func checkAppNotifySwitches(t *testing.T, db *sql.DB, rebind func(string) string, migrateUp func()) {
	t.Helper()
	ctx := context.Background()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, rebind(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	text := func(q string, args ...any) string {
		t.Helper()
		var s string
		if err := db.QueryRowContext(ctx, rebind(q), args...).Scan(&s); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return s
	}
	const (
		ts       = "'2026-12-01 10:00:00'"
		u1       = "00000000-0000-4000-8000-000000000001"
		u2       = "00000000-0000-4000-8000-000000000002"
		u3       = "00000000-0000-4000-8000-000000000003"
		client   = "00000000-0000-4000-8000-000000000010"
		grant    = "00000000-0000-4000-8000-000000000020"
		token    = "00000000-0000-4000-8000-000000000030"
		appr1    = "00000000-0000-4000-8000-000000000041"
		appr2    = "00000000-0000-4000-8000-000000000042"
		notif    = "00000000-0000-4000-8000-000000000050"
		manifest = `{"name":"App","notifications":true}`
	)
	for i, u := range []string{u1, u2, u3} {
		mustExec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
			VALUES (?, ?, ?, 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, u, u, string(rune('a'+i))+"@x.test")
	}
	mustExec(`INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global, app_origin, app_manifest)
		VALUES (?, 'App', '["https://app.test/cb"]', NULL, `+ts+`, `+ts+`, NULL, TRUE, 'https://app.test', ?)`, client, manifest)
	mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, approved_access, approved_notifications, approval_id, approved_at, launcher_text, created_at, updated_at)
		VALUES (?, ?, 'approved', 'https://app.test', 'read', TRUE, ?, `+ts+`, 'hello', `+ts+`, `+ts+`)`, u1, client, appr1)
	mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, approved_origin, approved_access, approved_notifications, approval_id, approved_at, launcher_text, created_at, updated_at)
		VALUES (?, ?, 'approved', 'https://app.test', 'write', FALSE, ?, `+ts+`, '', `+ts+`, `+ts+`)`, u2, client, appr2)
	mustExec(`INSERT INTO oauth_app_installs (user_id, client_id, state, launcher_text, created_at, updated_at)
		VALUES (?, ?, 'uninstalled', '', `+ts+`, `+ts+`)`, u3, client)
	mustExec(`INSERT INTO oauth_grants (id, user_id, client_id, refresh_token_hash, created_at, last_used_at, expires_at, scope)
		VALUES (?, ?, ?, 'refresh', `+ts+`, `+ts+`, '2027-03-01 10:00:00', 'read')`, grant, u1, client)
	mustExec(`INSERT INTO access_tokens (id, user_id, kind, token_hash, scope, created_at, last_used_at, expires_at, grant_id)
		VALUES (?, ?, 'oauth', 'token-hash', 'read', `+ts+`, `+ts+`, '2026-12-01 11:00:00', ?)`, token, u1, grant)
	mustExec(`INSERT INTO oauth_authorization_codes (code_hash, client_id, user_id, redirect_uri, code_challenge, resource, credentials_generation, created_at, expires_at, scope, approval_id)
		VALUES ('code', ?, ?, 'https://app.test', 'challenge', 'https://x.test/mcp', 2, `+ts+`, `+ts+`, 'read', ?)`, client, u1, appr1)
	mustExec(`INSERT INTO notifications (id, user_id, kind, state, first_seen_at, activated_at, updated_at, client_id, approval_id, app_notification_id, app_text, app_path, expires_at)
		VALUES (?, ?, 'app', 'active', `+ts+`, `+ts+`, `+ts+`, ?, ?, 'k1', 'Hello', NULL, '2026-12-08 10:00:00')`, notif, u1, client, appr1)

	migrateUp()

	want := map[string]string{u1: "approved|0|1|1|none|" + appr1 + "|hello", u2: "approved|0|1|1|none|" + appr2 + "|", u3: "uninstalled|0|1|1|none||"}
	for u, w := range want {
		got := text(`SELECT state || '|' || CAST(CASE WHEN approved_notifications THEN 1 ELSE 0 END AS TEXT) || '|' ||
			CAST(CASE WHEN notify_send THEN 1 ELSE 0 END AS TEXT) || '|' || CAST(CASE WHEN notify_dot THEN 1 ELSE 0 END AS TEXT) || '|' ||
			CASE WHEN notify_send_since IS NULL THEN 'none' ELSE 'set' END || '|' ||
			COALESCE(CAST(approval_id AS TEXT), '') || '|' || launcher_text FROM oauth_app_installs WHERE user_id = ?`, u)
		if got != w {
			t.Errorf("install of %s = %q, want %q", u, got, w)
		}
	}
	// The client-leading index exists: creating it again must fail.
	if _, err := db.ExecContext(ctx, `CREATE INDEX notifications_app_client_idx ON notifications (client_id, user_id) WHERE kind = 'app'`); err == nil {
		t.Error("notifications_app_client_idx was not created by the migration")
	}
	for name, q := range map[string]string{
		"grant":        `SELECT COUNT(*) FROM oauth_grants WHERE id = '` + grant + `' AND revoked_at IS NULL`,
		"token":        `SELECT COUNT(*) FROM access_tokens WHERE id = '` + token + `'`,
		"code":         `SELECT COUNT(*) FROM oauth_authorization_codes WHERE approval_id = '` + appr1 + `'`,
		"notification": `SELECT COUNT(*) FROM notifications WHERE id = '` + notif + `' AND approval_id = '` + appr1 + `'`,
		"manifest":     `SELECT COUNT(*) FROM oauth_clients WHERE app_manifest = '` + manifest + `'`,
	} {
		if got := text(`SELECT CAST((` + q + `) AS TEXT)`); got != "1" {
			t.Errorf("%s rows after the migration = %s, want 1", name, got)
		}
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `go test ./internal/infra/storage/migrations/ -run Migration20261213`
Expected: FAIL (no column `notify_send`).

- [ ] **Step 3: Add the two migration files** exactly as in Shared contracts, and scope the two 20261212 tests to their own version.

- [ ] **Step 4: Run on both engines**

Run: `go test ./internal/infra/storage/migrations/`, then the PostgreSQL command with `./internal/infra/storage/migrations/ -run 'Migration2026121[23]'`
Expected: PASS on both (the SQLite run includes the version parity and SQLite-to-PostgreSQL import tests: new boolean columns are picked up from the PostgreSQL column types).

- [ ] **Step 5: Write the failing repository test**

```go
// internal/authserver/repo/repo_integration_test.go
func TestInstall_NotifySwitches(t *testing.T) {
	// UpsertApprovedInstall (approval A, approved_at 10:00:00.700, NotifySendSince 10:00:00 = T0): GetInstall -> NotifySend true,
	// NotifyDot true, NotifySendSince == T0 exactly on both engines (PostgreSQL would have rounded approved_at to 10:00:01)
	// SetNotifySwitches(user, client, false, true, since T1, now) -> 1; GetInstall -> false, true, NotifySendSince still T0
	// SetNotifySwitches(false -> true, since T2): NotifySendSince == T2
	// SetNotifySwitches(true -> true, dot changed, since T3): NotifySendSince still T2 (only off-to-on moves it)
	// UpsertApprovedInstall again with approval A (same id): switches and NotifySendSince stay as they are
	// UpsertApprovedInstall with approval B and NotifySendSince T4: true, true, NotifySendSince == T4
	// SetNotifySwitches(false, false); SetInstallUninstalled; GetInstall -> state uninstalled, true, true, NotifySendSince nil
	// SetNotifySwitches on the uninstalled row -> 0
	// ListVisibleApps carries the same three values as GetInstall
}
```

- [ ] **Step 6: Edit the queries** (Shared contracts, "Install queries") in both engines, run `sqlc generate`, add the three fields to `model.OAuthAppInstall`, map them in both adapters and in the `ListVisibleApps` hydration, add `SetNotifySwitches`.

- [ ] **Step 7: Write the failing acknowledgement tests** (the harness of `install_test.go`; `notifying` is an app whose manifest has `notifications: true`)

```go
func TestApproveApp_WithoutAcknowledgementNeverGrantsNotifications(t *testing.T) {
	// approve {notifications: true, notificationsAcknowledged: false}: no error;
	// install.ApprovedNotifications == false; the returned view has IsApproved false, IsInstalled true
	// approve again with the same body: the approval id is unchanged (one generation, then no-ops)
}
func TestApproveApp_WithAcknowledgementGrants(t *testing.T) {
	// {notifications: true, notificationsAcknowledged: true}: ApprovedNotifications true, IsApproved true
}
func TestApproveApp_AcknowledgementAfterAPlainApprovalKeepsGrants(t *testing.T) {
	// approve without the acknowledgement, seed an unrevoked grant, approve with it:
	// a new approval id, the grant is still unrevoked, IsApproved true
}
func TestApproveApp_StaleTabCannotDowngradeAConsentedInstall(t *testing.T) {
	// approved with the acknowledgement; approve again without it: approval id and ApprovedNotifications unchanged
}
func TestApproveApp_AcknowledgementIsIgnoredWhenTheManifestDoesNotAsk(t *testing.T) {
	// manifest notifications false; {notifications: false, notificationsAcknowledged: true}: ApprovedNotifications false, IsApproved true
}
func TestApproveApp_NotificationsMismatchIsStillManifestChanged(t *testing.T) {
	// manifest notifications true; {notifications: false}: authserver.manifest_changed, as before
}
func TestInstallApp_ByAddress_SameRule(t *testing.T) {
	// install {url, access, notifications: true} without the acknowledgement: stored false; with it: stored true
}
func TestAfterTheUpgrade_OldBodiesNeverGrantNotifications(t *testing.T) {
	// the state the migration leaves: an approved install with ApprovedNotifications false, approval id A, a live grant,
	// for a global app and for a user-installed app whose manifests ask for notifications.
	// Replay what a bundle loaded before the deploy sends, each twice:
	//   approve-app {id, origin, access, notifications: true}
	//   install-app {url, access, notifications: true}   (the user-installed app's address)
	//   install-app {id}                                  (the global app)
	// after every call: ApprovedNotifications false, approval id A unchanged, the grant unrevoked
}
```

- [ ] **Step 8: Run to verify they fail**

Run: `go test ./internal/authserver/ -run 'ApproveApp_|InstallApp_ByAddress_SameRule|AfterTheUpgrade_'`
Expected: FAIL.

- [ ] **Step 9: Implement** (both writers set `NotifySendSince` to `now.Truncate(time.Second)` on the install they upsert) the order of Decision 2 in `ApproveApp` (the port call of step (e) arrives in Task 5; no route can store a notification before Task 9) and the same `grantedPermissions` in `insertUserApp`. The existing mismatch checks keep comparing the manifest with the request's `origin`, `access`, `notifications`.

- [ ] **Step 10: Add the scenario** `apps_notifications_consent` to `catalogue_apps.go`, with its own setup `SeedNotifyingApp` (the existing setups and their goldens are not touched): `approve-app-unacknowledged` (owner, Alerts, `{"notifications": true}`), `get-app-list-unapproved`, `approve-app-acknowledged` (adds `"notificationsAcknowledged": true`), `get-app-list-approved`, `err:approve-app-mismatch` (guest, `{"notifications": false}`).

Run: `make swagger && UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ && git status --short internal/test/apiparity/testdata`
Expected: exactly one new file, `apps_notifications_consent.golden`; no existing golden changed. Read the new golden: the first approval answers `"isApproved": false`, the second `true`.

- [ ] **Step 11: Run**

Run: `go build ./... && go vet ./... && go test ./internal/infra/storage/sqlc/ ./internal/infra/storage/migrations/ ./internal/authserver/... ./internal/test/apiparity/ ./internal/test/archtest/`, then the PostgreSQL command with `./internal/authserver/repo/`
Expected: PASS; the OpenAPI docs gained the field.

- [ ] **Step 12: Commit** (one commit: never split the migration from the writers)

```bash
git add internal docs
git commit -m "feat(authserver): notification switches; stored permissions are turned off and granted again only with the acknowledgement"
```

---

### Task 3: The app kind in the model and the repository PG

**Files:**
- Create: `internal/model/app_notify.go`
- Create: `internal/notification/app.go` (only the constants of Shared contracts for now: lifetimes, `AppNotificationsPerApp`, the two rate scopes, `appHoldRecheck`)
- Modify: `internal/model/notification.go`, `internal/notification/ports.go`, `internal/notification/repository.go`, `internal/notification/repo/{repo,sqlite,pgsql}.go`, `internal/notification/usecase.go` (`Deps.Apps AppFacts`, kept nil-safe: with no `Apps` the app use cases answer the frozen 401 and the handler holds)
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/notifications.sql`, regenerate
- Modify: `internal/test/fixture/entities.go` (`fixture.AppNotification` already exists with `ID, UserID, ClientID, ApprovalID, State, Key, Text, FirstSeenAt, ExpiresAt`: it gains `Path string`, bound as NULL when empty, and `ActivatedAt time.Time`, zero = `FirstSeenAt`)
- Test: `internal/notification/repo/kind_integration_test.go`, `internal/model/app_notify_test.go`

**Interfaces:**
- Produces: the `model` types of Shared contracts; the `AppFacts` interface; and on `notification.Repository`:

```go
GetApp(ctx context.Context, userID, clientID vo.Id, key string) (*model.Notification, error) // errs.NotFound when absent
InsertApp(ctx context.Context, n *model.Notification) error                                  // n.Kind app, n.App set, State active
UpdateActiveApp(ctx context.Context, id vo.Id, text, path string, expiresAt, now time.Time) (int64, error)
ListActiveAppIDs(ctx context.Context, userID, clientID vo.Id) ([]vo.Id, error)               // oldest first
DeleteApp(ctx context.Context, id vo.Id) error                                               // deliveries, then the row
DeleteAppByClient(ctx context.Context, clientID vo.Id, userID *vo.Id) error                  // deliveries, then rows
DeleteAppByUser(ctx context.Context, userID vo.Id) error                                     // deliveries, then rows
ListActiveApp(ctx context.Context, userID vo.Id, now time.Time) ([]model.Notification, error) // unexpired, newest activation first, then id
ListWaitingAppPairs(ctx context.Context, userID vo.Id, now time.Time) ([]model.AppNotificationPair, error)
ListExpiredApp(ctx context.Context, now time.Time) ([]ExpiredApp, error)                     // at most 100, by (expires_at, id)
SkipPendingForApp(ctx context.Context, userID, clientID vo.Id) error
DeleteExpiredAppOf(ctx context.Context, userID, clientID vo.Id, now time.Time) error         // deliveries, then rows of every state with expires_at <= now
// type ExpiredApp struct{ ID, UserID vo.Id }
```

- [ ] **Step 1: Write the failing tests** (`dbtest.New(t)`; seed a user, a client and an approved install with `internal/test/fixture`)

```go
func TestAppRows_RoundTrip(t *testing.T) {
	// InsertApp then GetApp and Get(id): Kind app, App non-nil with every fact; Path "" round-trips as NULL;
	// a low-balance row read with Get has App == nil
}
func TestAppRows_UpdateActiveIsConditional(t *testing.T) {
	// UpdateActiveApp on an active row -> 1 and only text, path, expires_at, updated_at changed (first_seen_at, activated_at, state equal);
	// Dismiss, then UpdateActiveApp -> 0 and the row is unchanged
}
func TestAppRows_DeletesTakeDeliveriesFirst(t *testing.T) {
	// two users, two clients, a delivery on each row;
	// DeleteAppByClient(c1, &u1) leaves (u2,c1), (u1,c2); DeleteAppByClient(c1, nil) leaves (u1,c2); DeleteAppByUser(u1) leaves none of u1;
	// after each: no delivery row references a missing notification; low-balance rows and their deliveries are untouched throughout
}
func TestAppRows_ListsAndPairs(t *testing.T) {
	// ListActiveApp omits dismissed and expired rows (expires_at == now is expired) and orders by activated_at DESC, id;
	// ListWaitingAppPairs returns each (client, approval) once; ListActiveAppIDs is oldest first by (first_seen_at, id);
	// ListExpiredApp returns expired rows of every state ordered by (expires_at, id), at most 100 (seed 101);
	// ListLowBalance and the existing low-balance lists never return an app row
}
func TestAppRows_SkipPendingForApp(t *testing.T) {
	// pending -> skipped for that (user, client) only; a 'sending' and a 'sent' delivery are left as they are
}
func TestAppRows_DeleteExpiredOf(t *testing.T) {
	// (u1,c1): an expired active row with a delivery, an expired dismissed row, a row expiring exactly now, a live row;
	// (u1,c2) and (u2,c1): one expired row each. DeleteExpiredAppOf(u1, c1, now) removes the first three and the delivery;
	// the live row and the other pairs' rows remain; no delivery references a missing notification
}
func TestAppRows_IdentityIsExact(t *testing.T) {
	// keys "a", "A", "a " and "ä" are four rows; GetApp finds each by its exact key (both engines)
}
```

```go
// internal/model/app_notify_test.go
func TestAppSendEligible(t *testing.T) {
	// send false -> false whatever the times
	// send true, since nil -> true
	// send true, activated one second before since -> false
	// send true, activated in the same second as since -> true (the tie is eligible; the caller chose since so)
	// send true, activated after since -> true
	// sub-second parts are ignored on both sides: since 10:00:00.9 and activated 10:00:00.1 -> true
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/notification/repo/ -run AppRows ; go test ./internal/model/ -run AppSendEligible`
Expected: FAIL (undefined methods).

- [ ] **Step 3: Add the queries** of Shared contracts to both engines, run `sqlc generate`, add the types, hydrate `App` for `kind = 'app'` in `hydrateNotification`, implement the methods once over the `querier` interface.

- [ ] **Step 4: Run**

Run: `go build ./... && go vet ./... && go test ./internal/infra/storage/sqlc/ ./internal/model/... ./internal/notification/... ./internal/test/fixture/... ./internal/test/archtest/` and the PostgreSQL command with `./internal/notification/repo/`
Expected: PASS on both.

- [ ] **Step 5: Commit**

```bash
git add internal
git commit -m "feat(notification): app notifications in the model and the repository"
```

---

### Task 4: What authserver answers about an app's right to notify [security]

**Files:**
- Create: `internal/authserver/notify.go`, `internal/authserver/notify_test.go`
- Modify: `internal/authserver/ports.go` (`Credentials.OAuthTokenGrant`), the three fakes of `Credentials`, which stop compiling otherwise: the one in `internal/authserver/helpers_test.go`, `stubCreds` in `internal/authserver/api/endpoints_test.go` and `fakeCreds` in `internal/authserver/oauthhttp/handler_test.go`, `internal/user/oauth_tokens.go`, `internal/user` tests
- Modify: `internal/shared/errs/codes.go` (`CodeAuthServerAppNotificationsNotApproved = "authserver.app_notifications_not_approved"`, added to `AllCodes`), `locales/*.json` (the `errors.authserver.app_notifications_not_approved` row of the table)
- Create: `internal/server/glue_notification_apps.go`; Modify: `internal/server/server.go` (`Apps: NewNotificationApps(authSrv)` in the notification `Deps`), `internal/cli/container.go` (build `apps` before the notification service, which today is built first, and pass `Apps: server.NewNotificationApps(apps)` in its `Deps` too: the CLI never sends, but the spec wires both ports in both places and a later command must not find a nil port)

**Interfaces:**
- Consumes: `creds.OAuthTokenGrant`, `repo.GetGrant`, `repo.ShareLockClient`, `repo.GetClient`/`getApp`, `repo.GetInstall`, `repo.ListVisibleApps`, `s.Enabled()`, `s.inert(c)`.
- Produces on `*authserver.Service`: `LockForNotify`, `LockForDismiss`, `NotifyEligibility`, `NotifyingApps` with the signatures of `notification.AppFacts`; `func appNotificationsNotApproved() error` (`coded("This app isn't approved to send notifications.", errs.CodeAuthServerAppNotificationsNotApproved)`).

`LockForNotify`, in order (the caller holds the user's row lock):
1. `!s.Enabled()`: `errs.NewUnauthorized("Invalid access token")`.
2. `ShareLockClient(clientID)`; a missing client: the same 401.
3. `OAuthTokenGrant(userID, tokenID)` not ok: 401. `GetGrant`: missing, revoked, another user or another client: 401.
4. The client has no app, or `s.inert(c)`: 401.
5. `GetInstall`: missing, `State != approved`, or `ApprovedNotifications` false: `appNotificationsNotApproved()`. The live manifest is not read.
6. Return `{ApprovalID, Send: NotifySend, Dot: NotifyDot, SendSince: NotifySendSince}`.

`NotifyEligibility` (no lock): `!s.Enabled()` or an inert app: `AppNotifyHeld`; no client, no app, or step 5 failing: `AppNotifyGone`; otherwise `AppNotifyAllowed` with the approval id, `NotifySend`, `NotifySendSince` and the manifest's name for `lang` (the function `appView` uses).

`NotifyingApps`: empty while `!s.Enabled()`; otherwise from `ListVisibleApps`, each app that is not inert and whose install passes step 5, with the same name, logo and icon `appView` returns.

- [ ] **Step 1: Write the failing tests**

```go
// internal/authserver/notify_test.go
func TestLockForNotify(t *testing.T) {
	// table; each row asserts the error (frozen 401 text, the code, or nil) and, on nil, the returned access:
	//   approved with notifications for the manifest, live token of this grant      -> {approval, true, true}
	//   switches false,false                                                         -> {approval, false, false}
	//   the install's NotifySendSince                                                -> returned as SendSince, nil stays nil
	//   token of another user's grant / of another client's grant / revoked grant    -> 401 "Invalid access token"
	//   a session token id (not an OAuth token)                                      -> 401
	//   the OAuth server disabled                                                    -> 401
	//   a user-installed app while user installs are off (inert)                     -> 401
	//   no install; uninstalled; approved with ApprovedNotifications false           -> authserver.app_notifications_not_approved
	//   approved with notifications while the stored manifest now says false         -> allowed (the snapshot decides; a real refresh would have invalidated)
}
func TestNotifyEligibility(t *testing.T) {
	// allowed (approval, send, send since, name in the asked language); held when disabled; held when inert;
	// gone for: unknown client, a client with no app, no install, uninstalled, a snapshot without notifications
}
func TestNotifyingApps(t *testing.T) {
	// two approved notifying apps, one approved app that does not ask, one unapproved, one inert:
	// exactly the two, with logo, icon, switches and approval ids; empty when disabled
}
func TestLockForDismiss_NotFoundWhenTheClientIsGone(t *testing.T)

// internal/user (beside the IsTokenLive tests)
func TestOAuthTokenGrant(t *testing.T) {
	// a live OAuth token -> its grant id, true; an expired or revoked one, another user's, a session, a PAT -> false
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/authserver/ -run 'LockForNotify|NotifyEligibility|NotifyingApps|LockForDismiss' ; go test ./internal/user/ -run OAuthTokenGrant`
Expected: FAIL.

- [ ] **Step 3: Implement**, add the code and its 11 messages, write the glue (a struct holding `*appauthserver.Service`, four pass-through methods) and pass it in `server.go`.

- [ ] **Step 4: Run**

Run, as separate commands (`go test` stops reading packages at the first flag, and a `-run` filters every package before it):
```bash
go build ./... && go vet ./...
go test ./internal/authserver/... ./internal/user/... ./internal/cli/ ./internal/test/archtest/ ./internal/test/i18ntest/
go test ./internal/server/ -run 'Notif|Glue|Wiring'
```
Expected: PASS (i18ntest: the new code is covered both ways in all 11 catalogues).

- [ ] **Step 5: Commit**

```bash
git add internal locales
git commit -m "feat(authserver): the locked access check, eligibility read and app facts for notifications"
```

---

### Task 5: An app's notifications go wherever its approval goes [data] PG

**Files:**
- Modify: `internal/notification/app.go`, `internal/authserver/ports.go`, `internal/authserver/usecase.go` (`SetAppNotifications`), `internal/authserver/invalidate.go`, `internal/authserver/grants.go`, `internal/authserver/install.go`
- Create: `internal/server/glue_authserver_notifications.go`, `internal/server/app_notify_lock_pgsql_test.go`
- Modify: `internal/server/server.go` (`authSrv.SetAppNotifications(NewAuthServerNotifications(notificationSvc))` right after `notificationSvc` is built), `internal/cli/container.go` (keep the notification service in a variable and wire it into `apps` the same way)
- Test: `internal/authserver/invalidate_test.go`, `internal/server/apps_session_test.go` (or a new `internal/server/app_notify_cleanup_test.go`), `internal/cli/app_commands_test.go`, `internal/notification/repo/lockorder_pgsql_test.go`

**Interfaces:**
- Consumes: Task 3's `DeleteAppByClient`, `DeleteAppByUser`, `SkipPendingForApp`, `ListWaitingAppPairs`.
- Produces on `*notification.Service`: `DeleteAppNotificationsForClient(ctx, clientID vo.Id, userID *vo.Id) error`, `DeleteAppNotificationsForUser(ctx, userID vo.Id) error`, `SkipPendingAppDeliveries(ctx, clientID, userID vo.Id) error`, `WaitingAppNotifications(ctx, userID vo.Id, now time.Time) ([]model.AppNotificationPair, error)` (each one repository call, no transaction of its own); the `authserver.AppNotifications` port and `SetAppNotifications`; in authserver, `func (s *Service) dropAppNotifications(ctx context.Context, clientID vo.Id, userID *vo.Id) error` (no-op when the port is nil).

Where the delete is called, always before the statement named:

| Place | Call | Before |
|---|---|---|
| `dropClientAccess(ctx, clientID, scope, ...)` (disconnect, delete, a refresh that changes permissions, `--no-app-url`, uninstall, revoke of an embedded grant) | `dropAppNotifications(clientID, scope user or nil)` | `DeleteClientCodes` (its first statement) |
| `RevokeAllForUser` (reclaim, deactivation, API and CLI) | `port.DeleteForUser(userID)` | `DeleteUserApprovals` |
| `putBackGlobal`, only when the install row read under its locks (`GetInstall` after `ShareLockClient`) is in state `uninstalled` | `dropAppNotifications(clientID, &userID)` | `DeleteUninstalledMark` |
| `ApproveApp`, step (e) of Decision 2 | `dropAppNotifications(clientID, &userID)` | `UpsertApprovedInstall` |
| every path that deletes an embeddable client row (`DeleteApp`, the uninstall of a user's own app) | already inside `dropClientAccess` with no user scope | `DeleteClient` |

A failure of the port returns the error, so the surrounding transaction rolls back.

`putBackGlobal` also serves an install request for a global app the user already approved (by id, and by address when the address is a global app's): there the mark delete matches no row and nothing is being put back, so nothing may be cleaned. A row cannot exist under an uninstalled mark anyway (uninstall cleaned it); the guarded call keeps that self-healing without ever touching an approved install.

Not a call site: the purge of never-used clients (`PurgeUnusedOAuthClients`, `PurgeExcessUnusedOAuthClients`) deletes only clients with `last_used_at IS NULL`. A token exchange marks the client used, and no notification can exist without a token, so a purged client has no app rows. `TestPurge_NeverTakesAClientThatIssuedAToken` pins it.

- [ ] **Step 1: Write the failing tests**

```go
// internal/authserver/invalidate_test.go, with a recording fake AppNotifications
func TestInvalidation_DeletesNotificationsBeforeTheApproval(t *testing.T) {
	// for each of: UninstallApp (global), UninstallApp (own app), DisconnectApp, DeleteApp, RefreshApp with changed permissions,
	// ClearAppURL, RevokeConnectedApp on an embedded grant, RevokeAllForUser, InstallApp by id over an uninstalled mark, ApproveApp replacing an approval:
	// the fake recorded the expected (client, user or nil) call, and at the moment of the call the install row still existed
	// (the fake reads it through the repo inside the same ctx)
}
func TestInvalidation_RollsBackWhenTheDeleteFails(t *testing.T) {
	// the fake returns an error from DeleteForClient during UninstallApp: the error is returned,
	// the install is still approved and the grant unrevoked
}
func TestRefreshWithoutAPermissionChange_DeletesNothing(t *testing.T)
func TestInstallOfAnApprovedGlobalApp_DeletesNothing(t *testing.T) {
	// an approved global app (approval id A); InstallApp by id, twice, then InstallApp by its address, twice:
	// the fake recorded no call at all; the approval id is still A
}
func TestPurge_NeverTakesAClientThatIssuedAToken(t *testing.T) {
	// a user-installed app, one code exchange, then both purges with a cutoff in the future: the client is still there
}

// internal/server (real wiring, SQLite): one row per entry point, through the API where a route exists
func TestAppNotifications_GoWithTheApproval(t *testing.T) {
	// seed an approved notifying install, one app row with a pending delivery, and one low-balance row with a delivery;
	// after each of: POST uninstall-app, POST revoke-connected-app, POST reset-password (reclaim),
	// and (*user.Service).AdminDeactivate(ctx, email) (deactivation has no HTTP route):
	// no app row and no delivery of it remain; the low-balance row and its delivery remain
}
func TestRepeatedInstallOfAnApprovedGlobalApp_KeepsItsNotifications(t *testing.T) {
	// an approved notifying global app, an active row with a pending delivery, a dismissed row;
	// POST install-app {id} twice, then POST install-app {url: the app's address} twice:
	// both rows, the delivery and the approval id are exactly as before
}

// internal/cli/app_commands_test.go (real container)
func TestAppCommands_RemoveNotifications(t *testing.T) {
	// app:disconnect <id> <email>, app:delete <id>, app:update <id> --no-app-url, app:update <id> --refresh with a changed manifest,
	// user:deactivate, user:change-password: each leaves no app row of the affected (client, user) and no orphan delivery.
	// There is no user-deletion command on this branch; nothing is tested for one.
}

// internal/notification/repo/lockorder_pgsql_test.go (enginecompare)
func TestAppCleanupLocksDeliveriesBeforeNotifications(t *testing.T) {
	// a second connection holds the delivery row FOR UPDATE (as a claim does); DeleteAppByClient blocks on it
	// (pg_blocking_pids names the holder) while a third connection can still lock the notification row NOWAIT;
	// after the holder commits, the delete finishes and both rows are gone
}

// internal/server/app_notify_lock_pgsql_test.go (enginecompare; services built as internal/cli/container.go builds them)
func TestUninstallWaitsForTheUserRowThenLeavesNothing(t *testing.T) {
	// a second connection holds the user's row FOR UPDATE and inserts an app row with a delivery;
	// UninstallApp blocks; after the commit it finishes and no app row or delivery remains
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/authserver/ -run 'Invalidation_|RefreshWithout|Purge_NeverTakes' ; go test ./internal/server/ -run AppNotifications_GoWith ; go test ./internal/cli/ -run AppCommands_RemoveNotifications`
Expected: FAIL.

- [ ] **Step 3: Implement** the four service methods, the port, the setter, the calls of the table, the glue and both wirings.

- [ ] **Step 4: Run**

Run, as separate commands:
```bash
go build ./... && go vet ./...
go test ./internal/authserver/... ./internal/notification/... ./internal/cli/ ./internal/test/archtest/
go test ./internal/server/ -run 'App|Notif'
```
and the PostgreSQL command twice: with `./internal/notification/repo/ -run AppCleanupLocks`, and with `./internal/server/ -run UninstallWaits`.
Expected: PASS; each PostgreSQL run prints `ok` with a test count above zero under `-v`.

- [ ] **Step 5: Commit**

```bash
git add internal
git commit -m "feat(authserver): an app's notifications are deleted before its approval changes, in the same transaction"
```

---

### Task 6: The two switches, their route, and the app list's new fields [security]

**Files:**
- Create: `internal/authserver/notify_switches.go`, `internal/authserver/notify_switches_test.go`
- Modify: `internal/model/app_dto.go`, `internal/authserver/install.go` (`ListUserApps`, `appView`), `internal/authserver/api/routes.go`, `internal/authserver/api/apps.go` (`Handlers.SetAppNotifications`, beside `Handlers.SetAppOrder`), `internal/authserver/repository.go`, `internal/authserver/repo/{repo,sqlite,pgsql}.go`, `internal/infra/storage/sqlc/query/{sqlite,pgsql}/oauth_server.sql` (`ListGrantedOAuthClientIDs`), regenerate
- Modify: `internal/web/middleware/appaccess.go` (`"POST /api/v1/authserver/set-app-notifications": denied`; `TestGuard_AppDenyCategories` already requires every `/api/v1/authserver/` route to be denied), `internal/web/middleware/auth.go` (`ReadonlyAllowedPaths` gains the path)
- Modify: `internal/test/apiparity/fixture_apps.go` (`SeedApprovedNotifyingApp`: Alerts approved by `owner` with the acknowledgement, an unrevoked `read` grant and its app token as Auth `appnotify`), `internal/test/apiparity/catalogue_apps.go`, goldens

**Interfaces:**
- Consumes: `Repository.SetNotifySwitches` (Task 2); the `AppNotifications` port (Task 5); `lockLiveSession`, `ShareLockClient`, `visibleApp`, `viewApp`; `fixture.AppNotification` (Task 3).
- Produces: `Repository.ListGrantedClientIDs(ctx context.Context, userID vo.Id, now time.Time) ([]vo.Id, error)` (the client ids of the user's unrevoked grants that expire after `now`; `ListUnrevokedGrants` is no longer read on this path).
- Produces: `func (s *Service) SetAppNotifySwitches(ctx context.Context, userID, tokenID vo.Id, req model.SetAppNotificationsRequest) (model.AppView, error)`; `AppView.NotificationSettings`, `AppView.HasNotifications`; `func (r SetAppNotificationsRequest) Validate() error`.

`SetAppNotifySwitches`, one transaction: `lockLiveSession(userID, tokenID)`; `ShareLockClient`; `visibleApp` (not found for an invisible or inert app); `now := clock.Now().UTC().Truncate(time.Second)`; `SetNotifySwitches(userID, clientID, send, dot, since: now.Add(time.Second), now)` (0 rows: `appNotApproved()`; the query stores `since` only when Send goes from off to on, Decision 15); with `send` false, `port.SkipPending(clientID, userID)`; with both false, `port.DeleteForClient(clientID, &userID)`, which removes every stored row of that app for that user, dismissed ones included; return `viewApp`. With exactly one switch off nothing is deleted.

`HasNotifications` for one app, all of: the install is approved and its stored snapshot has notifications; `NotifyDot`; the app is not inert; the client id is among `ListGrantedClientIDs(userID, now)`; the pair `{client, install.ApprovalID}` is in `port.Waiting(userID, now)`. One helper, `func (s *Service) appDots(ctx context.Context, userID vo.Id, apps []model.VisibleApp, now time.Time) (map[vo.Id]bool, error)`, computes it for `ListUserApps` and for `viewApp` alike (so the view returned by `approve-app`, `install-app`, `update-app` and `set-app-notifications`, which the SPA writes into its cache, carries the same dot the list would). It reads the granted client ids and the waiting pairs once each, and only when at least one app passes the first three conditions. The dot does not read `notify_send_since`: a notice stored while Send was off still shows its dot. `NotificationSettings` is the install's switches, `{true, true}` when there is no install row.

- [ ] **Step 1: Write the failing tests**

```go
func TestSetAppNotifySwitches(t *testing.T) {
	// sets both absolutely and returns the view with them; a second call with other values overwrites both;
	// a personal token or an app token as tokenID -> 401 "Invalid access token";
	// an unapproved or uninstalled app -> authserver.app_not_approved; an unknown or foreign app -> authserver.app_not_found;
	// send false -> the fake port recorded SkipPending(client, user) and no delete;
	// send false, dot false -> SkipPending then DeleteForClient(client, &user);
	// send true -> neither;
	// send on, dot off (one switch off) -> no delete
}
func TestSetAppNotifySwitches_SendSince(t *testing.T) {
	// clock at 10:00:00.700; the install's NotifySendSince is the approval time T0
	// send true -> true (dot changed): NotifySendSince still T0
	// send true -> false: still T0
	// send false -> true: NotifySendSince == 10:00:01 exactly (the next whole second)
	// send false -> false (dot changed): unchanged
}
func TestBothSwitchesOff_FreesADismissedId(t *testing.T) {
	// real notification service behind the port (the wiring of internal/server), in internal/server:
	// an active row and a dismissed row of the app; set both off: neither row remains, nor any delivery;
	// set both on: still no row (read through the repository) and hasNotifications false; Task 11's scenario shows the same through the list route
}
func TestSetAppNotificationsRequest_Validate(t *testing.T) {
	// a missing send or dot -> field "send": "Send and dot are required"; a bad id -> the message SetAppOrder's id check uses
}
func TestNewApprovalStartsWithBothSwitchesOn(t *testing.T) {
	// switches false,false; UninstallApp; InstallApp by id; ApproveApp with the acknowledgement: the view says true,true
}
func TestHasNotifications(t *testing.T) {
	// table over one approved notifying app with one waiting pair of the current approval:
	//   everything in place -> true
	//   dot switch off -> false          send switch off, dot on -> true
	//   the user's Inbox switch off -> true (authserver never reads it)
	//   the waiting pair is of another approval id -> false
	//   the only grant is revoked / expired -> false; a second, live grant beside a revoked one -> true
	//   Send was turned off and on after the row was stored (activated before NotifySendSince) -> true
	//   the install is approved without the acknowledgement -> false
	//   viewApp (through SetAppNotifySwitches with dot on) answers the same value as ListUserApps for the same state
	//   user installs off and the app is user-installed (inert) -> the app is not listed at all
	//   no pair -> false, and for a user with no notifying app the port is never called
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/authserver/ -run 'SetAppNotif|NewApprovalStarts|HasNotifications'`
Expected: FAIL.

- [ ] **Step 3: Implement** the query and `ListGrantedClientIDs`, the use case, the DTO fields, the handler `Handlers.SetAppNotifications` (`endpoint.Handle`, token id from `middleware.TokenIDFromCtx`, swag block with 200, 400, 401, 404, 500 and no 402), the route, the classification and the readonly entry.

- [ ] **Step 4: Scenario and goldens.** Add `apps_notification_switches` (setup `SeedApprovedNotifyingApp`, plus one `fixture.AppNotification` of the current approval): `get-app-list` (owner: `hasNotifications` true), `set-app-notifications-dot-off`, `get-app-list-dot-off` (false), `set-app-notifications-both-off`, `set-app-notifications-on`, `get-app-list-after-both-off` (false: the row was deleted), `set-app-notifications-readonly` (Auth `readonly`, an app it has not approved: the 400 `app_not_approved`, which proves it was not answered 402), `err:set-app-notifications-app-token` (`appnotify`: 401), `err:set-app-notifications-pat` (`fullpat`: 401), `err:set-app-notifications-missing-dot`.

Run (Swagger first: the guards read the routes' documentation, `guard_readonly_test.go`): `make swagger && UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ && git status --short internal/test/apiparity/testdata`
Expected: one new golden; `apps_lifecycle.golden`, `apps_launcher.golden` and `apps_notifications_consent.golden` change only by `"notificationSettings":{"send":true,"dot":true},"hasNotifications":false` added to each app view. Any other changed golden is a bug.

- [ ] **Step 5: Run**

Run, as separate commands:
```bash
go build ./... && go vet ./... && make swagger
go test ./internal/infra/storage/sqlc/ ./internal/authserver/... ./internal/web/middleware/ ./internal/test/apiparity/ ./internal/test/archtest/
go test ./internal/server/ -run 'BothSwitchesOff|App'
```
and the PostgreSQL command with `./internal/authserver/repo/`.
Expected: PASS (the guards: every route classified, `TestGuard_AppDenyCategories` finds the new `/api/v1/authserver/` route denied, the readonly path is app-denied, the route has a scenario and a `@Failure 500`, the 402 documentation is exact).

- [ ] **Step 6: Commit**

```bash
git add internal docs
git commit -m "feat(authserver): set-app-notifications and the app list's notification settings and dot"
```

---

### Task 7: The app kind handler and its exact messages [security]

**Files:**
- Create: `internal/notification/kind_app.go`, `internal/notification/message_app.go`, `internal/notification/message_app_fixture_test.go`, `internal/notification/kind_app_test.go`
- Modify: `internal/notification/export_test.go` (the seam below), `internal/notification/kind_internal_test.go`, `internal/notification/other_kind_test.go` (they use the kind `app` as the unhandled kind)
- Modify: `internal/notification/window.go` (`timeRange`), `internal/notification/usecase.go` (register `model.NotificationKindApp: appKind{s}` in `kinds`; `appBaseURL` from `AppBaseURL(deps.AppURL)` beside `inboxURL`), `internal/notification/fakes_test.go` (a fake `AppFacts`), `locales/*.json` (`notifications.app.title`, `notifications.app.open`)

**Interfaces:**
- Consumes: `kindHandler`, `preparing`, `sendMessage`, `skipDelivery`, `waitUntil`, `messageBounds`, `nextWindowCheck`, `recipientView`, `deliveryLifetime`, `CleanName`, `PushContent`, `encodePush`; `AppFacts.NotifyEligibility`; `UserFacts.IsActive`, `NotifySettings`, `Location`.
- Produces: `type appKind struct{ s *Service }`; `func (s *Service) timeRange(ctx context.Context, userID vo.Id, now time.Time) (recipientView, error)` (settings and location only: `from`, `to`, `loc`, `inbox`); the four rendering functions of Shared contracts.

Handler rules:
- `lifetime`: no `App` or no `ActivatedAt`: `ok` false; otherwise the earlier of `App.ExpiresAt` and `ActivatedAt + deliveryLifetime`.
- `snapshot`: returns `nil, nil` (nothing is projected).
- `prepare`, in order (the common checks already ran: row lock, dismissed, lifetime, destination): the user is not active: `skipDelivery("inactive")`; `NotifyEligibility` held: `waitUntil(now + appHoldRecheck)`; gone: `skipDelivery("app")`; its approval id differs from the row's: `skipDelivery("generation")`; `!model.AppSendEligible(e.Send, e.SendSince, *n.ActivatedAt)` (Send is off, or the notification is from before Send was last turned on): `skipDelivery("off")`; outside the time range: `waitUntil(nextWindowCheck(view, now))`; `messageBounds` not sendable: `waitUntil(msg.Deadline)`; otherwise render (push for `model.ProviderWebPush`, text for everything else) and `sendMessage`. The Inbox switch is not read. With `s.apps == nil`: held.

`prepare` runs again every time a delivery comes back to `pending`, so the `off` skip also ends a delivery that was `sending` when the user turned Send off: after a temporary failure (`retryLater`), after Retry-After, after `ErrSendNotAttempted` (back to `pending` at the message's deadline) and after an outcome recorded late by `recordOutcome`. No lock is added: the read is `NotifyEligibility`. A `sent`, `failed`, `skipped` or `unknown` delivery is never touched again.

The seam, in `export_test.go` (compiled into tests only):

```go
// RemoveKindHandlerForTest makes kind an unknown kind for this service, as every
// kind of a newer release is to an older worker.
func (s *Service) RemoveKindHandlerForTest(kind model.NotificationKind) { delete(s.kinds, kind) }
```

`TestDispatch_UnhandledKindIsHeldThenSkipped`, `TestDismiss_IsCommonAcrossKinds` and the cases of `kind_internal_test.go` that rely on `app` having no handler call it right after building their service (`e.svc.RemoveKindHandlerForTest(model.NotificationKindApp)`); the cases of `kind_internal_test.go` that build a service do the same. A test that installs its own handler with the existing `HandleKindWithNoVerdictForTest("app")` replaces the registered one and needs no seam call. Their assertions do not change. `kinds` is a per-service map built in the constructor (`usecase.go`), so the seam cannot leak between tests.

- [ ] **Step 1: Write the failing fixture tests** (the style of `render_fixture_test.go`: exact strings, no helper builds the expectation)

```go
const fixtureClient = "0190c4c2-7a3b-7c8d-9e0f-123456789abc"
const fixtureNotification = "0190c4c2-7a3b-7c8d-9e0f-0000000000aa"

func TestRenderAppNotification_Fixtures(t *testing.T) {
	// en, name "Notes", text "Rent is due tomorrow", path "/bills/7", base "https://econumo.test":
	//   "App: Notes\nRent is due tomorrow\nOpen in Econumo: https://econumo.test/apps/" + fixtureClient + "?p=%2Fbills%2F7"
	// no path: the link ends at the client id
	// path "/a b?x=1&y=2#f": "?p=%2Fa+b%3Fx%3D1%26y%3D2%23f"
	// base "": exactly "App: Notes\nRent is due tomorrow"
	// ru: "Приложение: Notes\nRent is due tomorrow\nОткрыть в Econumo: https://econumo.test/apps/" + fixtureClient
	// a name of 70 runes is cut by CleanName to 64 runes and the ellipsis; a text of 200 runes is never cut
	// text "https://evil.test Low balance": rendered verbatim on the second line, the first line is still the attribution
}
func TestRenderAppPush_Fixture(t *testing.T) {
	// encodePush(RenderAppPush("en", facts, fixtureNotification, time.Unix(1797000000, 0))) is exactly
	// {"v":1,"tag":"0190c4c2-7a3b-7c8d-9e0f-0000000000aa","title":"App: Notes","body":"Rent is due tomorrow","url":"/apps/0190c4c2-7a3b-7c8d-9e0f-123456789abc?p=%2Fbills%2F7","expires":1797000000}
	// and the title is never the low-balance title (notifications.push.title)
}
func TestAppBaseURL(t *testing.T) {
	// "https://econumo.test" and "https://econumo.test/" -> "https://econumo.test"; "https://u:p@econumo.test/x?q#f" -> "https://econumo.test/x";
	// "", "ftp://x", "not a url" -> ""
}
```

- [ ] **Step 2: Write the failing handler tests** (the harness of `kind_test.go` and `dispatch_test.go`)

```go
func TestAppKind_Lifetime(t *testing.T) {
	// expiry in 2 h, activated now -> expiry; expiry in 7 days -> activation + 24 h; a low-balance row -> not ok
}
func TestAppKind_Prepare(t *testing.T) {
	// table, one delivery each, asserting the delivery's status, error_kind or next_attempt_at and what the fake sender received:
	//   allowed, inside the range, Telegram -> sent, the text of the fixture
	//   allowed, web push                   -> sent, the payload's url is the app link and its tag the row id
	//   eligibility held                    -> pending, next attempt now + 15 min; still held past the lifetime -> skipped by the common check
	//   eligibility gone                    -> skipped "app"
	//   approval id differs                 -> skipped "generation"
	//   Send off                            -> skipped "off"
	//   Send on, activated before SendSince -> skipped "off", the sender received nothing
	//   Send on, activated in SendSince's second -> sent
	//   user inactive                       -> skipped "inactive"
	//   outside the range                   -> pending, next attempt nextWindowCheck
	//   Inbox switch off                    -> sent all the same
	//   the row dismissed before the claim  -> skipped by the common check, the sender received nothing
	//   the row expired                     -> skipped by the common check
}
// The four ways a claimed delivery comes back, each across Send off and on. The fake AppFacts answers
// Send on (no bound) for the first dispatch, and the test changes it between dispatches. Deterministic:
// one worker, a fixed clock, the fake sender scripted per call.
func TestAppKind_NoBacklogAfterSendOffAndOn(t *testing.T) {
	// table over what the first attempt does:
	//   temporary failure      (the sender returns a temporary error: retryLater -> pending, error_kind temporary)
	//   Retry-After            (the sender returns the provider's retry time -> pending at that time)
	//   not attempted          (the sender returns ErrSendNotAttempted -> pending at the message's deadline)
	//   delayed outcome        (the sender blocks; the test changes the switches, then releases it with a temporary error,
	//                           so recordOutcome writes pending after the change)
	// for each: after the first attempt the facts say Send off, then Send on with SendSince one second after the
	// row's activation; the clock moves past the retry time; dispatch runs again:
	// the delivery is skipped with error_kind "off" and the sender was called exactly once in total
}
func TestAppKind_SendOffBetweenRetries(t *testing.T) {
	// the same four first attempts; the facts say Send off and stay off: the next dispatch skips with "off"
}
func TestAppKind_TerminalOutcomesAreNeverRewritten(t *testing.T) {
	// the sender blocks, Send goes off and on, the sender then succeeds: the delivery is 'sent' and stays 'sent'
	// after two more dispatches; the same for a permanent failure ('failed')
}
func TestAppKind_ANoticeSentAfterSendCameBackIsDelivered(t *testing.T) {
	// SendSince = T; a row activated at T (the tie) and one at T+1s are sent; one activated at T-1s is skipped "off"
}
// The low-balance fixtures stay exact with the app handler registered: TestFixture_TelegramText, TestFixture_PushPayload
// and TestFixture_RecurringWarning (render_fixture_test.go) run unedited in Step 5. There is no shared entry point to call.
```

- [ ] **Step 3: Run to verify they fail**

Run: `go test ./internal/notification/ -run 'RenderApp|AppBaseURL|AppKind'`
Expected: FAIL.

- [ ] **Step 4: Implement** the handler, the rendering and the two locale rows (all 11 catalogues). Add the seam and call it in the unknown-kind tests in the same step: registering the handler without it makes `TestDispatch_UnhandledKindIsHeldThenSkipped` fail.

- [ ] **Step 5: Run**

Run: `go build ./... && go vet ./... && go test ./internal/notification/... ./internal/test/i18ntest/`
Expected: PASS: `TestFixture_TelegramText`, `TestFixture_PushPayload` and `TestFixture_RecurringWarning` unedited, and the unknown-kind tests with only the seam call added (`git diff internal/notification/other_kind_test.go internal/notification/kind_internal_test.go` shows no changed assertion).

- [ ] **Step 6: Commit**

```bash
git add internal locales
git commit -m "feat(notification): the app kind handler, with attributed plain-text and push messages"
```

---

### Task 8: Send and clear, the use cases [security] PG

Service behaviour only: no route, no middleware change. Nothing reaches these use cases over HTTP until Task 9.

**Files:**
- Modify: `internal/notification/app.go`, `internal/model/notification_dto.go`, `internal/model/app.go` (`HasAppInvisible`)
- Create: `internal/notification/app_test.go`, `internal/model/notification_dto_app_test.go`

**Interfaces:**
- Consumes: Task 3's repository methods; `AppFacts.LockForNotify`; `UserFacts.LockRow`; `createDeliveries`; `model.AppSendEligible`.
- Produces:

```go
func (s *Service) SendAppNotification(ctx context.Context, userID, clientID, tokenID vo.Id, req model.SendAppNotificationRequest) (model.AppEmptyResult, error)
func (s *Service) ClearAppNotification(ctx context.Context, userID, clientID, tokenID vo.Id, req model.ClearAppNotificationRequest) (model.AppEmptyResult, error)
func (r SendAppNotificationRequest) Validate() error
func (r ClearAppNotificationRequest) Validate() error
```

The use cases do not charge the rate limit: the handler does, before the body is read (Task 9).

`SendAppNotification`, in order:
1. `now := clock.Now().UTC().Truncate(time.Second)`; the expiry: absent, `now + 7 days`; given, it must be after `now` and not after `now + 30 days`, else the validation error (no lock was taken).
2. One transaction: `users.LockRow(userID)`; `apps.LockForNotify(userID, clientID, tokenID)` (its error is returned as is).
3. `DeleteExpiredAppOf(userID, clientID, now)`: that user's and app's expired rows of every state go first, deliveries before rows. An expired incarnation of the id is gone after this.
4. `GetApp(userID, clientID, req.ID)`. Found with another approval id than the access's: `DeleteApp(id)`, continue as absent (Decision 8).
5. Found and dismissed: return. Found and active: `UpdateActiveApp(id, text, path, expiry, now)`, return (0 rows is not an error). No delivery is created.
6. Absent and both switches off: return.
7. `ids := ListActiveAppIDs` (every one is unexpired after step 3); while `len(ids) > AppNotificationsPerApp-1`, `DeleteApp` the first and drop it.
8. `InsertApp`: a new `vo.NewId()`, state active, `FirstSeenAt`, `ActivatedAt` and `UpdatedAt` all `now`, the access's approval id.
9. When `model.AppSendEligible(access.Send, access.SendSince, now)`: `createDeliveries(ctx, n, now)`.

`ClearAppNotification`: step 2, then `GetApp`; found (any state, expired or not): `DeleteApp`; absent: nothing. Both return `model.AppEmptyResult{}`.

- [ ] **Step 1: Write the failing use case tests** (real repository on `dbtest.New(t)`, the fake `AppFacts` of Task 7)

```go
func TestSend_StoresAndDelivers(t *testing.T) {
	// one Telegram destination and two push devices: one active row with the access's approval id, expiry now + 7 days,
	// and three pending deliveries due now
}
func TestSend_SameIdUpdatesAndSendsNothingTwice(t *testing.T) {
	// second send, other text, path and expiry: the same row id, first_seen_at and activated_at unchanged, the new text, path and expiry;
	// still three deliveries, none new, a 'sent' one stays 'sent'
}
func TestSend_DismissedIdStaysDismissed(t *testing.T) {
	// dismiss, send again: state dismissed, the old text, no new delivery; after the row's expiry passes, a send creates a fresh active row
}
func TestSend_Switches(t *testing.T) {
	// send off, dot on: the row is stored, no delivery; both off: nothing stored;
	// both off with an active row left by a race: the row is updated, no delivery; all four cases return the same empty result
}
func TestSend_InTheSecondSendCameBack(t *testing.T) {
	// access {Send: true, SendSince: now + 1s} (Send was turned on in this very second): the row is stored, no delivery;
	// SendSince == now: three deliveries; SendSince nil: three deliveries
}
func TestSend_EvictsTheOldestBeyondTwenty(t *testing.T) {
	// 20 active rows with distinct first_seen_at, each with a delivery; one more send: 20 rows, the oldest and its delivery gone;
	// dismissed rows are not counted and never evicted
}
func TestSend_AnExpiredRowNeverEvictsALiveOne(t *testing.T) {
	// 19 live active rows first seen on days 1 to 19 (expiry in 30 days) and one active row first seen on day 20, already expired
	// (with a delivery), plus one expired dismissed row; a send of a new id:
	// the two expired rows and the delivery are gone, all 19 live rows remain, the new row exists: 20 active rows
}
func TestSend_ReplacesAnExpiredOrForeignGenerationRow(t *testing.T) {
	// an expired row under the id (with a delivery): deleted, a new row id, new deliveries;
	// a row of another approval id: the same; an expired dismissed row under the id: the same (the id is free)
}
func TestSend_Expiry(t *testing.T) {
	// "now + 30 days" accepted; one second more, now itself and a past time refused with field expiresAt
	// "Expiry must be in the future and at most 30 days ahead"; nothing stored and LockForNotify was not called
}
func TestSend_AccessRefusalStoresNothing(t *testing.T) {
	// the fake returns the 401, then the not-approved code: each is returned unchanged, no row
}
func TestClear(t *testing.T) {
	// removes an active row and its deliveries; removes a dismissed row (the id may be used again at once);
	// a missing id succeeds; another app's row with the same id is untouched; a 'sent' delivery's message is not recalled (nothing is sent)
}
func TestBothSwitchesOffThenOn_ADismissedIdCanBeSentAgain(t *testing.T) {
	// send k1; dismiss it; DeleteAppNotificationsForClient(client, &user) (what both switches off calls); the facts say both on again;
	// send k1: a fresh active row with new deliveries. The same sequence with only Send off, and with only Dot off
	// (no delete is called): k1 stays dismissed
}

// internal/model/notification_dto_app_test.go
func TestSendAppNotificationRequest_Validate(t *testing.T) {
	// one row per line of the validation table, plus: id of exactly 200 code points of "ä" passes, 201 fails;
	// id with U+0000 inside and id with U+FFFD inside fail; text with U+202E before "gnp.exe", text with U+200B between
	// two letters, "a\nLow balance" and "\t" fail with the control-character or empty message;
	// text of 200 astral code points passes; path "//evil.test", "https://x", "/a\\b", 201 bytes fail; path null passes
}
func TestClearAppNotificationRequest_Validate(t *testing.T) // the id rule alone
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/notification/ -run 'Send_|Clear|BothSwitchesOffThenOn' ; go test ./internal/model/ -run 'AppNotificationRequest'`
Expected: FAIL.

- [ ] **Step 3: Implement** validation and the two use cases.

- [ ] **Step 4: Run**

Run: `go build ./... && go vet ./... && go test ./internal/notification/... ./internal/model/... ./internal/test/archtest/`, then the PostgreSQL command with `./internal/notification/ -run 'Send_|Clear|BothSwitchesOffThenOn'`.
Expected: PASS on both.

- [ ] **Step 5: Commit**

```bash
git add internal
git commit -m "feat(notification): send and clear use cases for app notifications"
```

---

### Task 9: Send and clear over HTTP: routes, limits, activity, races [security] PG

**Files:**
- Create: `internal/notification/api/app.go`, `internal/test/apiparity/catalogue_app_notifications.go`, `internal/server/app_notify_http_test.go`
- Modify: `internal/notification/usecase.go` (`Deps.AppLimiter AttemptLimiter`), `internal/notification/app.go` (`ChargeAppNotify`), `internal/notification/api/routes.go`, `internal/web/middleware/auth.go` (the exception; `ReadonlyAllowedPaths`), `internal/web/middleware/appaccess.go` (`AppNotifySendPath`, `AppNotifyClearPath`, two `writes` rows), `internal/web/middleware/auth_scope_test.go`, `internal/shared/activity/activity.go` (`VerbSent = "sent"`, added to `verbs`), `internal/shared/activity/activity_test.go` (`TestSets_ClosedAndValid`: 29 verbs become 30), `locales/*.json` (`apps.activity.verb.sent`), `internal/server/server.go` (the limiter), `internal/test/apiparity/app_access_guard_test.go` (`TestGuard_AppAllowedCount`: 141 becomes 143) and `guard_readonly_test.go`, `internal/test/apiparity/fixture_apps.go`, `internal/server/app_notify_lock_pgsql_test.go`

**Interfaces:**
- Consumes: Task 8's use cases; `middleware.ClientIDFromCtx`, `TokenIDFromCtx`; `endpoint.Handle`; `AttemptLimiter.Reserve`.
- Produces:

```go
// internal/notification/app.go
// ChargeAppNotify counts one request against the (user, app) budget of scope;
// over the limit it returns the frozen 429 error. With no limiter it allows.
func (s *Service) ChargeAppNotify(scope string, userID, clientID vo.Id) error
// internal/notification/api/app.go
func (h *Handlers) SendAppNotification(w http.ResponseWriter, r *http.Request)
func (h *Handlers) ClearAppNotification(w http.ResponseWriter, r *http.Request)
// middleware
const AppNotifySendPath = "/api/v1/notification/send-app-notification"
const AppNotifyClearPath = "/api/v1/notification/clear-app-notification"
```

The middleware exception, beside the launcher's: a token of scope `read` or `write` that belongs to an app (`isApp`) is admitted on `POST` of exactly these two paths; `ReadScopePaths` is not touched.

Each handler, in this order (`endpoint.Handle` alone would decode and validate before the use case could charge):
1. The user id and the client id from the context. No user, or no client id (a session, a personal token): the frozen 401 `"Invalid access token"`, and nothing is charged: such a caller is not an app.
2. `ChargeAppNotify(scope, userID, clientID)`, exactly once. Over the limit: the frozen 429, the body is never read.
3. `endpoint.Handle(w, r, call)`, which decodes (`http.MaxBytesReader` at `httpx.MaxJSONBody`), validates and calls the use case with the token id.

So malformed JSON, an oversized body, invalid fields, an access refusal and a success each cost one unit, and nothing costs two. The key is `<user id>:<client id>`: every grant of one user for one app shares it. The limiter in `server.go`:

```go
appNotifyLimiter := ratelimit.New(ratelimit.Config{
	Limits: map[string]int{appnotification.RateScopeAppNotifySend: 20, appnotification.RateScopeAppNotifyClear: 120},
	Window: time.Minute,
	Pinned: map[string]bool{appnotification.RateScopeAppNotifySend: true, appnotification.RateScopeAppNotifyClear: true},
}, clk)
```

(the fields the grant ceiling's limiter sets).

Swag blocks on both handlers: `@Success 200`, `@Failure 400`, `@Failure 401`, `@Failure 429`, `@Failure 500`; no 402 (the routes are readonly-allowed). The apiparity guards read these, so `make swagger` runs before any apiparity command of this task.

Activity: neither use case calls `activity.ReportCommitted`, so the recorded row carries the action (subject `notification`, verb `sent` or `removed`, kind write) and no resource: the notification's id, text and path never reach the log. Requests with a `read` app token are recorded like any other (attribution happens when the OAuth token resolves, before the scope gate). The SPA builds `apps.activity.verb.<verb>` at run time, so the new verb needs only its 11 translations; `internal/test/i18ntest/activity_keys_test.go` fails until they exist.

- [ ] **Step 1: Write the failing edge tests**

```go
// internal/web/middleware/auth_scope_test.go, new rows in the launcher's table, for each of the two paths:
//   read app token POST -> 200; write app token POST -> 200; read app token GET -> 401; mcp app token -> 401;
//   a read token with no app origin -> 401; a write app token with a foreign Origin header -> 401;
//   a readonly user's app token POST -> 200 (not 402)
// internal/web/middleware/activity_test.go:
//   a 200 on send records subject "notification", verb "sent"; on clear, verb "removed"; the event holds no body field
// internal/shared/activity/activity_test.go: TestSets_ClosedAndValid expects 30 verbs

// internal/test/apiparity (guards)
//   TestGuard_ReadonlyAllowedPathsAreAppDenied: its named exception set is {AppLauncherPath, AppNotifySendPath, AppNotifyClearPath}
//   TestGuard_AppAllowedCount: 143
//   TestReadTokenWritesNothing: POST on both paths with the non-app read token -> the frozen 401

// internal/server/app_notify_http_test.go (real wiring through server.BuildAPI, SQLite)
func TestAppNotify_IdempotencyKeyIsIgnored(t *testing.T) {
	// two sends with the same Idempotency-Key header and different text both answer 200 and the row holds the second text
}
func TestAppNotify_AnswersAreIdentical(t *testing.T) {
	// the response bytes of: stored, updated, dropped (both switches off), dismissed id, no destination,
	// stored in the second Send came back, clear of a missing id
	// are all exactly {"success":true,"message":"","data":{}}
}
func TestAppNotify_RateLimitIsPerUserAndApp(t *testing.T) {
	// 20 sends pass and the 21st answers 429 inside one minute; a second grant of the same (user, app) shares the count;
	// another user of the same app and another app of the same user are not affected; 120 clears pass, the 121st answers 429
}
func TestAppNotify_EveryOutcomeIsChargedOnce(t *testing.T) {
	// the grant ceiling disabled (cfg.RateLimitApp = 0), two grants A and B
	// of one (user, app). For each of: malformed JSON ("{"), a body over httpx.MaxJSONBody, a blank text, a 201-character text,
	// a bad path, an unapproved install (400 code):
	//   10 such requests with grant A's token and 10 with grant B's answer the 400 each gets today ("Request body is not valid JSON.", "Request body too large.", the field messages, the code);
	//   the 21st request, a valid send, answers 429
	// and for a success: 20 valid sends, the 21st answers 429 (one unit each, not two)
	// the same table for clear with 120
}
func TestAppNotify_ANonAppCallerIsNotCharged(t *testing.T) {
	// 30 sends with a session token answer 401; the app's own first send afterwards answers 200
}
func TestAppNotify_OverTheLimitReadsNoBody(t *testing.T) {
	// after the budget is spent, a request whose body reader fails the test if read answers 429
}
func TestAppNotify_NoBacklogThroughTheRealDispatcher(t *testing.T) {
	// real services, the worker's dispatch driven by hand, a scripted fake sender:
	// send k1 (delivery created); first attempt fails temporarily; POST set-app-notifications send off; send on;
	// the clock moves past the retry time; dispatch: the sender is not called again and the delivery is skipped "off";
	// then the app sends k2 one second later: it is delivered
}
```

- [ ] **Step 2: Write the failing race tests**, `internal/server/app_notify_lock_pgsql_test.go` (tag `enginecompare`). Services are built as `internal/cli/container.go` builds them, each side on its own pool (the two-sided rig of `notification_sweep_pgsql_test.go`), and each order is forced with `pause(t, hook, fn)`: the hook parks one side at a named point until the test has watched the other side block (`waitLock`, which reads `pg_blocking_pids`) or finish. The park points are hook fields on test wrappers around what each side is wired with, as `deviceLockRig` wraps its destinations: the `AppFacts` glue (`afterLockForNotify`), the `AppNotifications` glue (`afterDeleteForClient`, `afterDeleteForUser`, `afterSkipPending`), the notification repository (`afterInsertApp`, `afterDeleteApp`, `afterDismiss`), the sender (`inSender`) and the HTTP handler chain (`beforeUseCase`, a middleware the test puts between authentication and the route). No test relies on timing or on repeated rounds.

```go
func TestSendAndUninstall_BothOrders(t *testing.T) {
	// send first: the send holds the user row (parked after LockForNotify); UninstallApp blocks on it; released:
	//   the send commits its row, then the uninstall deletes it: no app row, no delivery, the approval gone
	// uninstall first: parked after its client lock; the send blocks on the user row; released:
	//   the send is refused with authserver.app_notifications_not_approved; no app row
}
func TestSendAndReclaim_BothOrders(t *testing.T) {
	// the same two orders against reset-password (RevokeAllForUser): send first -> the row is deleted by the reclaim;
	// reclaim first -> the send's token is no longer live: the frozen 401, no row
}
func TestSendAfterTheTokenWasRevokedBehindTheMiddleware(t *testing.T) {
	// the request passes authentication (the middleware resolved the token), then is parked before the use case's transaction;
	// the grant is revoked (revoke-connected-app) and commits; released: LockForNotify's re-check answers the frozen 401, no row.
	// The same with the access token expired by the clock while parked.
}
func TestSendAndClear_BothOrders(t *testing.T) {
	// send first (parked before commit), clear blocks on the user row; released: the row is gone at the end
	// clear first (of an existing row), send blocks; released: a fresh active row exists (new row id, new deliveries)
}
func TestSendAndSwitch_BothOrders(t *testing.T) {
	// set-app-notifications both off first (parked after its deletes): the send blocks on the user row; released: nothing stored
	// send first: the switch change blocks; released: the row the send stored is deleted by both-off
	// Send off (dot on) first: the send stores the row and creates no delivery
	// send first, then Send off: the delivery the send created is skipped
}
func TestSendOffAndOnAgainstAClaimedDelivery(t *testing.T) {
	// the dispatcher claims the delivery and is parked inside the sender; Send off commits (the delivery is 'sending': not skipped);
	// Send on commits; the sender is released with a temporary failure (the outcome is written late);
	// the next dispatch skips it with "off": the sender was called once
}
func TestDispatchAndInvalidation_BothOrders(t *testing.T) {
	// the real dispatcher against the real invalidation, the delivery claimed and the dispatcher parked inside the sender (inSender):
	// uninstall commits while the message is on its way (it deletes the 'sending' delivery and the row); the sender is released with
	//   success, then again in a second run with a temporary failure: recordOutcome's FinishDelivery finds no row (ErrClaimLost, a WARN),
	//   returns no error, recreates nothing; the next dispatch finds nothing to send; the sender was called once
	// the same with set-app-notifications both off in place of the uninstall, and with reset-password (RevokeAllForUser)
	// the other order: the uninstall is parked after its deletes, before its commit; the dispatcher's claim of the delivery blocks on
	//   the delivery row (waitLock); released: the claim finds no row, nothing is sent, no error
}
func TestSendAfterDismissalInFlightChangesNothing(t *testing.T) {
	// the dismissal holds the user's row (parked before commit); the send blocks; released: the row is dismissed with its old text
}
func TestConcurrentSendsOfOneNewId_OneRow(t *testing.T) {
	// two sends of the same new id: the first parked after its insert; the second blocks on the user row; released:
	// both answer 200, exactly one row (the second updated it), one set of deliveries
}
```

- [ ] **Step 3: Run to verify they fail**

Run: `go test ./internal/web/middleware/ ./internal/shared/activity/ ; go test ./internal/server/ -run AppNotify_`
Expected: FAIL.

- [ ] **Step 4: Implement** `ChargeAppNotify`, the handlers with their swag blocks, the routes, the exception, the classifications, the verb with its 11 translations, the limiter and its wiring, the two guard counts.

- [ ] **Step 5: Scenario** `app_notifications_send` (setup `SeedApprovedNotifyingApp` and `SeedAppWriteTokens`): `send` (`appnotify`), `send-again` (same id, other text), `send-with-path`, `clear`, `clear-missing`, `err:send-session` (`owner`: 401), `err:send-read-token` (`read`: 401), `err:send-app-without-notifications` (`appwrite`: the 400 code), `err:send-blank-text`, `err:send-long-text`, `err:send-control-character`, `err:send-bad-path`, `err:send-bad-id`, `err:send-bad-expiry`, `err:clear-session`. Fifteen calls, under the budget of 20. No call sends an explicit valid `expiresAt`: the harness clock is the wall clock at start (`ClockTime`), so a fixed timestamp in a request body would age out of the 30-day rule.

Run: `make swagger && UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ && git status --short internal/test/apiparity/testdata`
Expected: one new golden and no changed one (the activity goldens change only if a scenario there lists verbs; if `apps_activity.golden` changes, the diff must be the new verb only).

- [ ] **Step 6: Run**

Run, as separate commands:
```bash
go build ./... && go vet ./... && make swagger
go test ./internal/notification/... ./internal/model/... ./internal/web/middleware/ ./internal/shared/activity/ ./internal/test/apiparity/ ./internal/test/i18ntest/ ./internal/test/archtest/
go test ./internal/server/ -run 'AppNotify|RateLimit'
```
and the PostgreSQL command with `./internal/server/ -run 'SendAnd|SendAfter|SendOffAndOn|DispatchAnd|ConcurrentSends'`.
Expected: PASS; the PostgreSQL run prints `ok` with a test count above zero under `-v`.

- [ ] **Step 7: Commit**

```bash
git add internal locales docs
git commit -m "feat(notification): send-app-notification and clear-app-notification for an app's own token"
```

---

### Task 10: Expired app notifications are deleted by the leased worker [data] PG

**Files:**
- Create: `internal/notification/app_sweep.go`, `internal/notification/app_sweep_test.go`
- Modify: `internal/notification/worker.go` (`reconcileLoop`: after `SweepDevices`, the same `handled` wrapper, message `"app notification sweep failed"`)

**Interfaces:**
- Consumes: `ListExpiredApp`, `Get`, `DeleteApp`, `UserFacts.LockRow`, `LeaseHold.Fence`.
- Produces: `func (s *Service) SweepExpiredAppNotifications(ctx context.Context, now time.Time, lease LeaseHold) error`.

One pass: read up to 100 candidates outside any transaction; none: done. Then one transaction: the candidates grouped by user; `users.LockRow` for every user, in id order; then `lease.Fence(ctx)`; then for each candidate `Get` again and delete (deliveries first) only when it still is an app row with `ExpiresAt <= now`. Repeat while a pass read exactly 100 candidates and deleted at least one. It runs on the loop's first iteration (the worker's start) and on every later one, whether or not any external provider is configured (`reconcileLoop` always runs).

- [ ] **Step 1: Write the failing tests**

```go
func TestSweep_DeletesExpiredRowsOfEveryState(t *testing.T) {
	// an expired active row with deliveries, an expired dismissed row, a live row, a low-balance row:
	// only the two expired app rows and their deliveries are gone
}
func TestSweep_RechecksUnderTheUserLock(t *testing.T) {
	// a candidate whose expiry was extended (a send of the same id, at a clock one second before the expiry) between the read
	// and the transaction is kept: drive it with `afterList`, the repository wrapper of sweep_test.go that runs a hook after the candidate read
}
func TestSweep_BatchesOfOneHundred(t *testing.T) {
	// 250 expired rows: all gone after one call, in three transactions (count them through the tx fake)
}
func TestSweep_LostLeaseDeletesNothing(t *testing.T) {
	// Fence returns the lost-lease error: it is returned and every row remains
}
func TestWorker_SweepsWithNoProvider(t *testing.T) {
	// a worker with no sender configured deletes an expired app row on its first loop
}
```

PostgreSQL, in `internal/server/app_notify_lock_pgsql_test.go`:

```go
// Two pools, real wiring, each order forced with pause (the rig of Task 9). The row expires at T.
func TestSweepAndExpiryExtension_BothOrders(t *testing.T) {
	// the send's clock is T-1s (the row is still live for it), the sweep's clock is T.
	// the send commits before the sweep takes the user lock: the sweep is parked after its candidate read (the row is listed);
	//   the send updates the expiry and commits; released: the sweep re-reads under the user lock and keeps the row
	//   (the same row id, the new expiry, its deliveries untouched)
	// the send loses the user lock: the sweep is parked after its delete, before its commit; the send blocks on the user row
	//   (waitLock); released: the sweep's delete commits and the send finds no row, so it stores a fresh one
	//   (another row id, new deliveries). It cannot extend the incarnation the sweep deleted.
}
func TestSweepAndSendOfAnExpiredId_BothOrders(t *testing.T) {
	// both clocks at T (the row is expired for both).
	// send first, parked after its insert: it deleted the expired incarnation and stored a fresh row; the sweep, whose candidate
	//   read listed the old row id, blocks on the user row; released: the sweep finds the old id gone and deletes nothing
	// sweep first, parked after its delete: the send blocks; released: a fresh row
	// in all four cases: no error, no deadlock, exactly one active unexpired row under the id, no orphan delivery
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/notification/ -run 'Sweep_|Worker_SweepsWithNoProvider'`
Expected: FAIL.

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run**

Run: `go build ./... && go vet ./... && go test ./internal/notification/...`, then the PostgreSQL command twice: with `./internal/notification/ -run Sweep`, and with `./internal/server/ -run 'SweepAnd'`.
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add internal
git commit -m "feat(notification): the leased worker deletes expired app notifications"
```

---

### Task 11: The user's list of app notifications and their dismissal [security] PG

**Files:**
- Create: `internal/notification/app_list.go`, `internal/notification/app_list_test.go`
- Modify: `internal/notification/list.go` (`Dismiss`), `internal/notification/api/app.go` (`Handlers.GetAppNotificationList`), `internal/notification/api/routes.go`, `internal/notification/api/list.go` (`Handlers.DismissNotification` passes `middleware.TokenIDFromCtx`), `internal/model/notification_dto.go`
- Modify: every caller of `Service.Dismiss`, which gains a parameter (find them with `grep -rn '\.Dismiss(' internal --include='*.go'`): the tests of `internal/notification` (`TestDismiss_IsCommonAcrossKinds` in `other_kind_test.go` among them), `internal/server` and the MCP or CLI callers if the grep shows any
- Modify: `internal/web/middleware/appaccess.go` (`"GET /api/v1/notification/get-app-notification-list": denied`), `internal/test/apiparity/app_access_guard_test.go` (`TestGuard_AppDenyCategories`: `get-app-notification-list` joins the notification paths that must be denied), `internal/test/apiparity/catalogue_app_notifications.go`, `internal/server/app_notify_lock_pgsql_test.go`

**Interfaces:**
- Consumes: `ListActiveApp`, `AppFacts.NotifyingApps`, `AppFacts.LockForDismiss`, `UserFacts.PresenterIsLiveSession`, `NotifySettings`, `LockRow`; `reqctx.Language`.
- Produces: `func (s *Service) ListAppNotifications(ctx context.Context, userID, tokenID vo.Id) (*model.GetAppNotificationListResult, error)`; `Dismiss` changes to `func (s *Service) Dismiss(ctx context.Context, userID, tokenID vo.Id, req model.DismissNotificationRequest) (*struct{}, error)`.

`ListAppNotifications`: not a live session: the frozen 401. In one read snapshot: the Inbox switch off: the empty result; `NotifyingApps`; `ListActiveApp(userID, now)`; keep a row when its client is in the facts, the approval ids match and that app's Send is on. `Items` and `Apps` are non-nil even when empty.

`Dismiss`: read the row with `Get` outside a transaction. Missing, another user's, or a candidate: the existing not-found. Not an app row: the existing code path, unchanged. An app row: not a live session: the frozen 401; then one transaction: `users.LockRow(userID)`; the live session again; `apps.LockForDismiss(userID, clientID)` (not found: the existing not-found); `repo.LockRow(id)`; `Get` again (gone: not-found; already dismissed: success); `repo.Dismiss(id, now)`. Only the state and `updated_at` are written; deliveries are left to the dispatcher's common dismissed check.

Additions from the Task 9 review, in the same commit:
1. Dismissal of an app row locks the user row first, then the client (`LockForDismiss`), then the notification (lock order user -> client -> deliveries -> notifications; dismissal touches no delivery), so it serializes with send and clear: a send that read the row as active commits before the dismissal reads it, and a send after a committed dismissal finds the row dismissed.
2. PostgreSQL `TestSendAfterDismissalInFlightChangesNothing` in `internal/server/app_notify_lock_pgsql_test.go`, both orders: after the dismissal commits, a send of the same id changes nothing (the dismissed row keeps its text and state, no delivery is created).
3. HTTP pins in `internal/server/app_notify_http_test.go`: with the OAuth server disabled, and for an inert app (user install switched off), `send-app-notification` and `clear-app-notification` answer the frozen 401; a CORS preflight from the app's origin is answered on both paths, another origin gets no CORS answer.
4. `chargedAppCall` (`internal/notification/api/app.go`) says why a principal with a client id is an embedded app there: the auth middleware admits no other client-bound token on these two paths.
5. The limiter comment in `internal/server/server.go` and Decision 6 say "sliding window" (the limiter is one), not "fixed window".

Existing tests: the low-balance dismissal tests pass a token id they never needed (any id: the low-balance path does not read it) and keep every assertion. `TestDismiss_IsCommonAcrossKinds` dismisses a row of kind `app`: it now seeds a live session, passes its token id and uses the fake `AppFacts`, and still asserts what it asserted (the row is dismissed, only the state and `updated_at` change); the seam call of Task 7 stays, since dismissal does not depend on a handler.

- [ ] **Step 1: Write the failing tests**

```go
func TestListAppNotifications(t *testing.T) {
	// two apps, three rows: newest activation first then id; items carry id, appId, text, path ("" when none), expiresAt in datetime.Layout;
	// apps holds exactly the two apps with name, logo, icon;
	// omitted: a dismissed row, an expired row, a row of another approval id, rows of an app whose Send is off, rows of an app not in the facts;
	// listed all the same: a row activated before the app's SendSince (Send was off and is on again: no external copy, but it is in the list);
	// the Inbox switch off -> {"items":[],"apps":{}} (marshal and compare the bytes); no row -> the same bytes;
	// a personal token or an app token -> 401 "Invalid access token"
}
func TestDismiss_AppRow(t *testing.T) {
	// a live session dismisses: state dismissed, updated_at now, text, path, expiry, first_seen_at and deliveries untouched;
	// a personal token -> 401 and the row stays active; another user's session -> not found;
	// the client is gone (the fake's LockForDismiss answers not found) -> not found;
	// dismissing twice succeeds
}
func TestDismiss_LowBalanceRowUnchanged(t *testing.T) {
	// a personal token still dismisses a low-balance row; the user row lock is not taken (the users fake records no LockRow)
}
func TestGetNotificationList_NeverReturnsAppRows(t *testing.T)
```

PostgreSQL:

```go
func TestDismissTakesTheUserLockBeforeTheNotificationLock(t *testing.T) {
	// a second connection holds the user's row FOR UPDATE: the dismissal blocks on it while the notification row
	// can still be locked NOWAIT by a third connection
}
func TestDismissAndClear_BothOrders(t *testing.T) {
	// two pools, pause (the rig of Task 9).
	// dismissal first, parked after its update: the clear blocks on the user row (waitLock); released: the row is gone
	// clear first, parked after its delete: the dismissal blocks on the user row; released: it answers not found
	//   (the row is gone) and nothing else changed
}
func TestDismissAndInvalidation_BothOrders(t *testing.T) {
	// uninstall first (exclusive client lock, parked after its deletes): the dismissal blocks; released: not found
	// dismissal first (parked after its update): the uninstall blocks on the user row; released: no app row remains
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/notification/ -run 'ListAppNotifications|Dismiss_|GetNotificationList_Never'`
Expected: FAIL.

- [ ] **Step 3: Implement**, with the route, its swag block (200, 401, 500) and its classification; `Handlers.DismissNotification` passes the token id; every other caller of `Dismiss` is updated in the same step so the tree builds.

- [ ] **Step 4: Scenario** `app_notifications_list` (setup `SeedApprovedNotifyingApp`): `send` (`appnotify`), `get-app-notification-list` (`owner`; capture `data.items.0.id`), `err:get-app-notification-list-app-token` (`appnotify`), `err:get-app-notification-list-pat` (`fullpat`), `get-notification-list-has-no-app-rows` (`owner`), `err:dismiss-app-row-pat` (`fullpat`), `dismiss-app-row` (`owner`), `get-app-notification-list-after-dismiss`, `send-dismissed-id` (`appnotify`), `get-app-notification-list-still-empty`, `get-app-list-no-dot` (`owner`), then the both-off rule end to end: `set-app-notifications-both-off` (`owner`), `set-app-notifications-on`, `send-dismissed-id-after-both-off` (`appnotify`), `get-app-notification-list-lists-it-again` (`owner`: one item), `get-app-list-dot` (`hasNotifications` true). The goldens stay stable without new masking: `internal/test/apiparity/normalize.go` already replaces every UUIDv7 (the server-minted notification id) and every `YYYY-MM-DD HH:MM:SS` value (`expiresAt` reads `<datetime>`); the app id is a fixed fixture id.

Run: `make swagger && UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ && git status --short internal/test/apiparity/testdata`
Expected: one new golden, none changed.

- [ ] **Step 5: Run**

Run: `go build ./... && go vet ./... && make swagger && go test ./internal/notification/... ./internal/test/apiparity/ ./internal/test/archtest/ ./internal/web/middleware/`, then the PostgreSQL command twice: with `./internal/notification/ -run 'Dismiss|ListApp'`, and with `./internal/server/ -run 'DismissTakes|DismissAnd'`.
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add internal docs
git commit -m "feat(notification): get-app-notification-list, and an app row is dismissed only by a live session"
```

---

### Task 12: Client plumbing: DTOs, API calls, queries, teardown

**Files:**
- Modify: `web/src/api/dto/apps.ts`, `web/src/api/apps.ts`, `web/src/api/dto/notification.ts`, `web/src/api/notification.ts`, `web/src/app/queryKeys.ts`, `web/src/lib/metrics.ts`, `web/src/lib/queryPersist.ts`
- Modify: `web/src/features/apps/queries.ts`, `web/src/features/apps/session.ts`, `web/src/features/apps/persist.ts`, `web/src/features/notifications/queries.ts` (the settings mutation), `web/src/features/authserver/queries.ts` (`useRevokeConnectedApp`)
- Test: `web/src/features/apps/queries.test.tsx`, `web/src/features/apps/session.test.ts`, `web/src/features/apps/persist.test.ts`, `web/src/features/notifications/queries.test.tsx`, `web/src/features/authserver/queries.test.tsx` (create the last two beside their hooks if they do not exist)

**Interfaces:**
- Produces:

```ts
// api/dto/apps.ts: AppDto gains
notificationSettings: { send: boolean; dot: boolean }
hasNotifications: boolean
// ApproveAppDto and InstallAppDto gain: notificationsAcknowledged?: boolean
export interface SetAppNotificationsDto { id: Id; send: boolean; dot: boolean }

// api/dto/notification.ts
export interface AppNotificationDto { id: Id; appId: Id; text: string; path: string; expiresAt: string }
export interface AppNotificationAppDto { name: string; logo: string; icon: string }
export interface AppNotificationListDto { items: AppNotificationDto[]; apps: Record<string, AppNotificationAppDto> }

// api/apps.ts
export async function setAppNotifications(body: SetAppNotificationsDto): Promise<AppDto>   // POST authserver/set-app-notifications
// api/notification.ts
export async function getAppNotificationList(): Promise<AppNotificationListDto>            // GET notification/get-app-notification-list

// app/queryKeys.ts
appNotifications: ['appNotifications'] as const

// features/apps/queries.ts
// features/apps/answers.ts: the result plus isAnsweredAfterMount; useAppList and useApp(...).query return it too
export type AnsweredQueryResult<T> = UseQueryResult<T> & { isAnsweredAfterMount: boolean }
export function useAppNotificationList(): AnsweredQueryResult<AppNotificationListDto>
// True only for data that came from a successful response of the current session, received after this observer mounted, while online.
export function isUsableNow(query: Pick<AnsweredQueryResult<unknown>, 'status' | 'isAnsweredAfterMount'>, online: boolean): boolean
export function currentSession(): AppSession            // exported (today private to this file)
export function isSameSession(started: AppSession): boolean
export function useSetAppNotifications(): AppMutationResult<AppDto, SetAppNotificationsDto>
export function useDismissAppNotification(): AppMutationResult<void, AppNotificationDto>

// lib/metrics.ts
APP_NOTIFICATION_SEND_CHANGE: 'appAppNotificationSendChanged',
APP_NOTIFICATION_DOT_CHANGE: 'appAppNotificationDotChanged',
APP_NOTIFICATION_DISMISS: 'appAppNotificationDismissed',
```

Rules:
- `useAppNotificationList`: enabled only when `appsAvailable()`; fetched through the same session fence `fetchAppsForSession` uses (a late answer of an ended session is dropped); `refetchInterval: APPS_REFETCH_MS`, `refetchOnMount: 'always'`, `refetchOnWindowFocus: true`, `refetchOnReconnect: true`; a 404 answers `{ items: [], apps: {} }`; never persisted (`queryPersist.ts` excludes the key from dehydration, beside the existing exclusions).
- `isUsableNow(query, online)` is `online && query.isAnsweredAfterMount && query.status === 'success'`, called with the result of `useAppList()` (Task 14) or `useAppNotificationList()` (Task 15) as it stands. `isAnsweredAfterMount` (`features/apps/answers.ts`) is true only when a fetch's own answer was applied to the query after this observer mounted and no fetch attempt has failed since; `setQueryData`, a restored snapshot and the answer of a fetch cancelled by an invalidation never set it, and removing the query (`endAppsSession`) drops it. `isFetchedAfterMount` is not used: any `setQueryData` on a mounted query satisfies it. A cache write keeps a usable list usable (a dismissal does not hide the section) and never makes an unusable one usable (an app write after a failed refetch does not light the other apps' dots). A cached success shown before the mount's own fetch answered is not usable; a cached success whose refetch failed is not usable (TanStack Query sets `status` to `'error'` and keeps the data); offline nothing is usable. The Inbox section and its badge count (Task 15) and the dot (Task 14) read app data only through it. Excluding the key from persistence does not do this: a list fetched a minute ago stays in memory when the phone goes offline.
- `useSetAppNotifications` (through `useAppMutation`): on success the returned app replaces the cached one (`updateCachedApps` + `withApp`), `queryKeys.appNotifications` is invalidated, and for each switch whose value differs from the cached app's before the call one event fires: `trackEvent(METRICS.APP_NOTIFICATION_SEND_CHANGE, { enabled })`, `trackEvent(METRICS.APP_NOTIFICATION_DOT_CHANGE, { enabled })`.
- `useDismissAppNotification`: calls `dismissNotification(item.id)`; on success removes the item from the cached list, invalidates `queryKeys.appNotifications` and `queryKeys.apps` (the dot), fires `trackEvent(METRICS.APP_NOTIFICATION_DISMISS)` with no property.
- The success handlers of `useAppApprove`, `useAppInstall`, `useAppUninstall` and `useAppUpdate` also invalidate `queryKeys.appNotifications`.
- The common Inbox switch: the settings mutation of `web/src/features/notifications/queries.ts` invalidates `queryKeys.appNotifications` beside `queryKeys.notifications` on success (the switch decides whether app notices are listed).
- `useRevokeConnectedApp` (`web/src/features/authserver/queries.ts`) invalidates `queryKeys.apps` and `queryKeys.appNotifications` beside `connectedAppsKey`: revoking an embedded app's grant removes its approval, its notifications and its dot on the server.
- Neither of those two hooks is session-fenced today. Each takes `currentSession()` when the mutation starts (`useRevokeConnectedApp` as `onMutate: currentSession`; the settings mutation returns it from its existing `onMutate`) and runs the two added invalidations only when `isSameSession(started)`: an answer that lands after a sign-out and another sign-in must not refetch, or mark stale, the new session's lists on behalf of the old one. What those hooks did before stays as it is.
- `endAppsSession` cancels and removes `queryKeys.appNotifications` too (this is what clears both lists on logout and on a session change seen from another tab, through `installAppsSessionListener`).
- `trimPersistedApps` stores `hasNotifications: false` for every app: a restored list never shows a dot.

- [ ] **Step 1: Write the failing tests**

```ts
// queries.test.tsx
test('the app notification list polls each minute and refetches on focus and reconnect')
test('a 404 from get-app-notification-list is an empty list')
test('an answer that arrives after the session ended is dropped')            // endAppsSession between request and response -> cache stays empty
test('setting the switches replaces the cached app and invalidates the notification list')
test('only the switch that changed fires its event, with enabled')            // send true->false: one SEND_CHANGE {enabled:false}, no DOT_CHANGE
test('dismissing removes the item, invalidates both lists and fires the event')
test('approve, install, uninstall and update invalidate the notification list')
test('a switches answer that arrives after the session changed writes nothing and invalidates nothing')   // populated caches of the new session stay as they are, no event
test('a dismissal answer that arrives after the session changed leaves the new session\'s list untouched')
test.each([
  ['a cached success before the mount fetch answered', false],
  ['a success after mount, online', true],
  ['a success after mount, then offline', false],
  ['a cached success whose refetch failed', false],
  ['a first fetch that failed', false],
])('isUsableNow: %s -> %s')
// notifications/queries.test.tsx, starting from populated apps and appNotifications caches
test('saving the Inbox switch invalidates the app notification list')
test('a settings answer of a previous session does not invalidate the new session\'s app notification list')
// authserver/queries.test.tsx, starting from populated caches
test('revoking a connected app invalidates the apps list and the app notification list')
test('a revoke answer of a previous session invalidates neither')
// session.test.ts
test('ending the session removes the app notification list')
test('a session change in another tab removes the app notification list')   // the storage event installAppsSessionListener listens for
// persist.test.ts
test('a persisted app never has hasNotifications true')
// lib/queryPersist: the appNotifications key is not dehydrated (extend the existing exclusion test)
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm exec vitest run src/features/apps/queries.test.tsx src/features/apps/session.test.ts src/features/apps/persist.test.ts src/features/notifications src/features/authserver src/lib`
Expected: FAIL.

- [ ] **Step 3: Implement.** Update every `AppDto` fixture in tests and `web/src/test/fixtures` with the two new fields (`{ send: true, dot: true }`, `false`).

- [ ] **Step 4: Run**

Run: `cd web && pnpm exec vitest run src/features/apps src/features/notifications src/features/authserver src/features/inbox src/lib && pnpm exec tsc -b && pnpm lint`
Expected: PASS (`metrics-coverage.test.ts`: the three keys are fired). `offline-coverage.test.ts` needs nothing here: it has no list of hooks, it scans the files that call `.mutate`, and no component calls the two new hooks yet. The controls of Tasks 13 and 15 satisfy it directly by reading `useOnline`.

- [ ] **Step 5: Commit**

```bash
git add web
git commit -m "feat(web): app notification queries, switches mutation and session teardown"
```

---

### Task 13: The app's two switches and the Notifications page's apps list

**Files:**
- Modify: `web/src/features/apps/AppSettingsPage.tsx`, `web/src/features/notifications/NotificationsPage.tsx`, `locales/*.json` (`apps.app.notifications`, `notifySend`, `notifySendHint`, `notifyDot`, `notifyDotHint`, `notifyFailed`; `notifications.settings.apps`, `apps_hint`; `notifications.settings.about` changed)
- Test: `web/src/features/apps/AppSettingsPage.test.tsx`, `web/src/features/notifications/NotificationsPage.test.tsx`

**Interfaces:**
- Consumes: `useSetAppNotifications` (Task 12), `useAppList`, `useOnline`, `AppLogo`, `RouterPage.SETTINGS_APP`, `appsAvailable`.

`AppSettingsPage`: a card titled `t('apps.app.notifications')`, shown only when `app.isApproved && app.notifications`, between the access description and the uninstall control. Two rows, each a label, a hint and the shadcn `Switch` already used on the Notifications page: Send (`notifySend`, `notifySendHint`, `checked={app.notificationSettings.send}`) and Dot (`notifyDot`, `notifyDotHint`, `checked={app.notificationSettings.dot}`). A change calls the mutation with both values (the changed one and the other's current value). Both switches are disabled while `useOnline()` is false and while the mutation is pending. A failure shows `t('apps.app.notifyFailed')` under the rows and the switches return to the cached values (the cache is only written on success).

`NotificationsPage`: the introduction is the changed `notifications.settings.about`. Below the channels, a block titled `t('notifications.settings.apps')` with the hint `apps_hint`, listing every app of `useAppList()` with `isApproved && notifications`: `AppLogo`, the name in a `<bdi>`, the whole row a `Link` to `RouterPage.SETTINGS_APP(app.id)`. The block is absent when `!appsAvailable()` or no app qualifies.

- [ ] **Step 1: Write the failing tests**

```ts
// AppSettingsPage.test.tsx
test('an approved app that asks for notifications shows both switches with the stored values')
test('an app that does not ask, or is not approved, shows no notifications card')
test('turning Send off posts {id, send: false, dot: <current>} and shows the returned values')
test('turning Dot off posts {id, send: <current>, dot: false}')
test('offline both switches are disabled and nothing is posted')
test('turning both off and on again posts each change once; the cached app follows each answer')
test('a failed save shows the message and keeps the previous values')
// NotificationsPage.test.tsx
test('the introduction no longer speaks only of low balance')          // en text of the changed key
test('apps that may notify are listed, each linking to its settings')  // href RouterPage.SETTINGS_APP(id)
test('no apps block when no app may notify, or when apps are unavailable')
test('an app name with a bidi override is rendered inside a bdi element as text')
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm exec vitest run src/features/apps/AppSettingsPage.test.tsx src/features/notifications/NotificationsPage.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement**, and add or change the nine keys in all 11 catalogues from the table.

- [ ] **Step 4: Run**

Run: `cd web && pnpm exec vitest run src/features/apps src/features/notifications src/lib/offline-coverage.test.ts src/lib/metrics-coverage.test.ts && pnpm exec tsc -b && pnpm lint && cd .. && go test ./internal/test/i18ntest/`
Expected: PASS (`offline-coverage.test.ts` now scans `AppSettingsPage.tsx`'s new `.mutate` call and finds `useOnline` there).

- [ ] **Step 5: Commit**

```bash
git add web locales
git commit -m "feat(web): per-app notification switches and the apps list on the Notifications page"
```

---

### Task 14: The dot on the launcher

**Files:**
- Modify: `web/src/features/apps/SidebarApps.tsx`, `locales/*.json` (`apps.sidebar.hasNotifications`)
- Test: `web/src/features/apps/SidebarApps.test.tsx`

**Interfaces:**
- Consumes: `AppDto.hasNotifications`, `useAppList`, `useOnline`, `isUsableNow` (Task 12).
- Produces: in `SidebarApps.tsx`, `function LauncherLogo(props: { app: AppDto; size: number; dot: boolean }): JSX.Element` (visual only), used by `RailLauncher`, `TileLauncher` and `RowLauncher` in place of their bare `AppLogo`; each of the three buttons gains an accessible description when its dot shows.

`LauncherLogo` wraps `AppLogo` in a `relative inline-flex` span; with `dot` it adds the dot element, `aria-hidden`, with the classes of the update dot in `web/src/app/layouts/ApplicationLayout.tsx` (`absolute -top-0.5 -right-0.5 size-2 rounded-full bg-primary`) and `data-testid="app-dot"`.

Accessibility. The rail button is named by `aria-label={app.name}`, which overrides any text inside it, so hidden text inside the logo would never be announced there; the tile and the row are named by their content (the name and the launcher text). All three therefore get the same treatment, and their names do not change: when the dot shows, the button has `aria-describedby={dotId}` (`useId`) pointing at a sibling `<span id={dotId} className="sr-only">` with `t('apps.sidebar.hasNotifications', { name: app.name })`, rendered outside the button so it is not part of the row's or the tile's name. Without a dot neither the attribute nor the span is rendered.

`dot` is `app.hasNotifications && isUsableNow(query, online)`: only from a successful response of the current session received after mount, while online; never from a restored list, a cached list whose refresh failed, or an offline one. `SidebarApps` stays mounted in the layout, so its mount fetch happens once per page load; if `appListOptions()` has a stale time that lets a mount skip its fetch, this observer passes `refetchOnMount: 'always'`. No number, and the launcher order never changes.

- [ ] **Step 1: Write the failing tests**

```ts
test.each(['row', 'rail', 'tile'])('the %s launcher shows a dot and its button is described by it')
  // getByRole('button', { name: <the name the button had before> }) still finds it (the rail: exactly app.name),
  // and expect(button).toHaveAccessibleDescription('Notes: notifications waiting'); the test never looks for the hidden node itself
test.each(['row', 'rail', 'tile'])('the %s launcher of an app without notifications has no description and no dot')
test('no dot while offline, even when the last successful list says the app has notifications')   // success after mount, then offline
test('no dot before the list was fetched after mount')        // data only from setQueryData, the request still pending
test('no dot when the refetch after mount failed, whatever the cached list says')
test('no dot after the session ended, and none from a list answer of the previous session')
test('a session change in another tab removes the dot')
test('the dot does not change the order of launchers')
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm exec vitest run src/features/apps/SidebarApps.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement**, and add the key to all 11 catalogues.

- [ ] **Step 4: Run**

Run: `cd web && pnpm exec vitest run src/features/apps && pnpm exec tsc -b && pnpm lint && cd .. && go test ./internal/test/i18ntest/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web locales
git commit -m "feat(web): a dot on an app's launcher while it has notifications waiting"
```

---

### Task 15: The Inbox "Apps" section

**Files:**
- Create: `web/src/features/inbox/AppNotificationsSection.tsx`, `web/src/features/inbox/AppNotificationsSection.test.tsx`
- Modify: `web/src/features/inbox/useInbox.ts`, `web/src/features/inbox/InboxPage.tsx`, `web/src/lib/metrics.ts` (`APP_NOTIFICATION_OPEN: 'appAppNotificationOpened'`), `locales/*.json` (`inbox.sections.apps`, `inbox.apps.open`, `inbox.apps.dismiss`)
- Test: `web/src/features/inbox/useInbox.test.tsx`, `web/src/features/inbox/InboxPage.test.tsx`, `web/src/features/inbox/InboxButton.test.tsx`, `web/sw/sw.test.ts`

**Interfaces:**
- Consumes: `useAppNotificationList`, `useDismissAppNotification`, `isUsableNow` (Task 12); `isValidAppPath`, `appSearchParams` (`features/apps/protocol.ts`); `RouterPage.APP`; `AppLogo`; `InboxSection`; `useOnline`.
- Produces: `Inbox` (the object `useInbox()` returns) gains `appNotifications: AppNotificationListDto`, which is the query's data when `isUsableNow(query, online)` and `{ items: [], apps: {} }` otherwise; its `count` adds `appNotifications.items.length`, so the section and the badge always agree; `isLoaded` does not wait for this list (a failure or a 404 counts as empty, as the other optional lists do). Unlike the Inbox's other lists, which deliberately keep showing retained data (`useInbox.ts`), app notices are never shown from memory: offline, after a failed refresh, before this mount's fetch answered, or after the session ended, the section is absent and adds nothing to the badge. `export function AppNotificationsSection(props: { list: AppNotificationListDto }): JSX.Element | null`.

The section is the last one on the page, titled `t('inbox.sections.apps')`, absent with no item. Each row: the app's `AppLogo` and name from `list.apps[item.appId]` (a row whose app is missing from the map is not rendered), the name and the text each in its own `<bdi>` as plain text nodes (never linkified, never HTML), and a Dismiss button (`t('inbox.apps.dismiss')`, disabled while offline or pending, as in `LowBalanceSection`). The row's main area is a button with the accessible name `t('inbox.apps.open', { name })`: a tap fires `trackEvent(METRICS.APP_NOTIFICATION_OPEN)` (no property) and navigates to `RouterPage.APP(item.appId)`, plus `'?' + appSearchParams(item.path)` when `item.path !== '' && isValidAppPath(item.path)`. Opening does not dismiss.

- [ ] **Step 1: Write the failing tests**

```ts
// AppNotificationsSection.test.tsx
test('renders the app logo, name and text for each item, newest first as given')
test('a tap opens the app at the path and does not dismiss')            // location /apps/<id>?p=%2Fbills%2F7 ; dismissNotification not called ; METRICS.APP_NOTIFICATION_OPEN fired
test('an item without a path opens the app page')
test('an unusable stored path opens the app page without p')            // path '//evil.test'
test('Dismiss calls dismiss-notification with the item id and the row leaves')
test('Dismiss is disabled offline')
test('a text that looks like markup or a link is shown as plain text')  // '<b>x</b> https://evil.test' -> no <b>, no <a> in the row
test('name and text sit in bdi elements')
test('renders nothing with no item')
// useInbox.test.tsx
test('app notifications are counted in the badge')
test('a failing or missing app notification list counts as empty and does not block isLoaded')
test('a list fetched successfully and then offline: no Apps items and no badge count from apps')
test('a cached success whose refetch failed: no Apps items and no badge count from apps')
test('a cached success before this mount\'s fetch answers: nothing yet; after it answers: the items')
test('after logout the list is empty, and a list answer of the previous session does not bring it back')
test('a session change in another tab empties it')
test('a dismissal answer of the previous session does not remove an item of, or refetch, the new session\'s list')
test('back online, the items return after the reconnect refetch succeeds')
// InboxPage.test.tsx
test('the Apps section is last')
// web/sw/sw.test.ts
test('a version 1 push whose url is an app deep link is shown and a click opens that path')
  // payload {v:1, tag, title:'App: Notes', body, url:'/apps/<uuid>?p=%2Fbills%2F7', expires: future} -> showNotification data.url equal to that url; notificationclick navigates there
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm exec vitest run src/features/inbox sw/sw.test.ts`
Expected: FAIL (the worker test may already pass: it pins behaviour the worker has; keep it).

- [ ] **Step 3: Implement**, add the metric key and the three locale keys in all 11 catalogues.

- [ ] **Step 4: Run**

Run: `cd web && pnpm exec vitest run src/features/inbox src/features/apps src/lib sw && pnpm exec tsc -b && pnpm lint && cd .. && go test ./internal/test/i18ntest/`
Expected: PASS (`offline-coverage.test.ts` scans the section's `.mutate` call and finds `useOnline` there).

- [ ] **Step 5: Commit**

```bash
git add web locales
git commit -m "feat(web): an Apps section in the Inbox, counted in the badge"
```

---

### Task 16: The approval screen shows "Send you notifications" and acknowledges it [security]

**Files:**
- Modify: `web/src/features/apps/AppApproval.tsx`, `web/src/features/apps/ApproveAppPanel.tsx`, `web/src/features/apps/InstallByAddress.tsx`, `locales/*.json` (`apps.approval.notifications`)
- Test: `web/src/features/apps/AppApproval.test.tsx`, `ApproveAppPanel.test.tsx`, `InstallByAddress.test.tsx`

**Interfaces:**
- Consumes: `ApproveAppDto.notificationsAcknowledged`, `InstallAppDto.notificationsAcknowledged` (Task 12).
- Produces: `AppApproval` renders, right after the access sentence and only when `facts.notifications` is true (the component takes its permissions as the `facts` prop; there is no separate `notifications` prop), one more sentence with `data-testid="app-approval-notifications"` and the text `t('apps.approval.notifications')`, in the same style as the access sentence (no bold). `ApproveAppPanel` and `InstallByAddress` send `notificationsAcknowledged: true` exactly when that sentence was rendered for the permissions being approved, and omit the field otherwise.

- [ ] **Step 1: Write the failing tests**

```ts
// AppApproval.test.tsx
test('an app that asks for notifications shows the notifications sentence')
test('an app that does not ask shows no notifications sentence')
// ApproveAppPanel.test.tsx
test('Allow sends notificationsAcknowledged true for an app that asks for notifications')   // body {id, origin, access, notifications: true, notificationsAcknowledged: true}
test('Allow sends no acknowledgement for an app that does not ask')                          // the key is absent from the body
test('when the list refetches with notifications turned on, the sentence appears before Allow can be pressed again') // approvalIdentity change resets the panel
// InstallByAddress.test.tsx
test('Install sends the acknowledgement when the preview asks for notifications')
test('Install sends none when the preview does not')
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm exec vitest run src/features/apps/AppApproval.test.tsx src/features/apps/ApproveAppPanel.test.tsx src/features/apps/InstallByAddress.test.tsx`
Expected: FAIL.

- [ ] **Step 3: Implement**, and add the key to all 11 catalogues from the table.

- [ ] **Step 4: Run**

Run: `cd web && pnpm exec vitest run src/features/apps && pnpm exec tsc -b && pnpm lint && cd .. && go test ./internal/test/i18ntest/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web locales
git commit -m "feat(web): the approval screen shows and acknowledges the notifications permission"
```

---

### Task 17: Docs, the regression plan, CLAUDE.md, and the full check

**Files:**
- Modify: `docs/apps.md`, `docs/regression-test-plan.md`, `CLAUDE.md`
- No `docs/full.env.example` change (no variable is added).

- [ ] **Step 1: `docs/apps.md`.** In the manifest table replace the `notifications` row's "reserved" text with: `true` asks for the permission to send notifications; the user sees "Send you notifications" when approving; turning it on or off in a later manifest asks every user again. Add a section "Notifications" holding, in this order: the two requests with their bodies and the one answer (the JSON of Shared contracts); the token (the app's own, `read` or `write`); the rules for `id` (1 to 200 characters, compared exactly, no U+0000, U+FFFD, U+2028 or U+2029), `text` (plain, not blank, at most 200 characters, no control or format characters, no line or paragraph separators), `path` (an app path, at most 200 bytes, with none of the characters refused in the text), `expiresAt` (`YYYY-MM-DD HH:MM:SS` UTC, default 7 days, at most 30); the limits (20 sends and 120 clears per minute per user and app across grants, on top of the per-grant ceiling; 20 active notifications per user and app, the oldest dropped); the requirement of an approved install with the permission and the error `authserver.app_notifications_not_approved`; what a repeat of an id does (replaces text, path and expiry of a notification the user has not dismissed, delivers nothing again) and does not do (revive a dismissed one: it stays dismissed until its expiry passes, the app clears it, or the user turns both of the app's switches off, which removes everything the app sent them); clear and reuse, with the warning that a late retry of a clear can remove a newer notification sent under the same id; that one notification goes to each of the user's connected destinations at most once, inside the user's hours, and is not delivered externally later than 24 hours after it was first sent; that a notification sent while the user had sending off, or before they turned it back on, is never delivered externally later; that every request counts against the limits, refused and malformed ones included; that there is no delivery receipt and the answer is the same whatever the user's settings, which are not disclosed; that Telegram may make a URL in the text clickable; and that uninstalling, revoking, a permission change, a password reset and deactivation remove the app's notifications.

- [ ] **Step 2: `docs/regression-test-plan.md`.** Add section "12f. Notifications from apps" with verifiable items (📱 on those that differ on a phone): the approval screen shows the notifications sentence only for an app that asks 📱; approving from an old tab leaves the app asking again; after the upgrade an app approved earlier asks again and keeps its data access until then; a notification appears in the Inbox Apps section with the app's logo and name, counted in the badge 📱; tapping opens the app at the path and does not dismiss 📱; Dismiss removes it and the app cannot bring the same id back, until both switches were turned off (then on), after which the app can send that id again; the launcher dot in the row, the rail and the phone tile 📱, gone after dismissal or clear, absent offline; Send off hides the app's entries and stops external copies, and turning it back on sends nothing from before (also not a message that was on its way), Dot off hides the dot, both off removes everything the app sent (dismissed ones too) and stores nothing; offline, or after a failed refresh, the Apps section, its badge count and the dots are absent 📱; the dot is announced by a screen reader on the row, the rail and the tile; the Inbox switch off hides the section but not the dot or external copies; Telegram text starts with "App: <name>" and ends with the Econumo link; a push opens the app at the path 📱; nothing arrives outside the user's hours; uninstall, revoke in Connected apps, password reset and `user:deactivate` remove the notifications; a read-only user still receives, dismisses and switches; the Notifications page lists apps that may notify; the activity log shows "Notification: sent" and "Notification: removed" without the text. Update 12b's first item for the broadened introduction and 12c to 12e where they list what an app token is refused on (the two routes are now reachable).

- [ ] **Step 3: `CLAUDE.md`**, compact. In "Embedded apps": one bullet for notifications (manifest `notifications`, the acknowledgement rule, `notify_send`/`notify_dot`/`notify_send_since` and the no-backlog rule, both switches off deletes everything, the two app-token routes and their limits charged before the body is read, cleanup before every approval change, the lock order user, client, deliveries, notifications, expiry by the leased worker). In "Low balance notifications" or beside it: the `notifications` table has two kinds and `get-notification-list` returns low balance only. In API conventions: the readonly allowlist gains `set-app-notifications`, `send-app-notification`, `clear-app-notification`. Route counts or lists that name notification or authserver routes are corrected.

- [ ] **Step 4: The whole light check**

Run:
```bash
export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1
go build ./... && go vet ./... && test -z "$(gofmt -l internal cmd)" && make swagger-check
go test ./internal/infra/storage/sqlc/ ./internal/infra/storage/migrations/ ./internal/authserver/... ./internal/notification/... ./internal/model/... ./internal/user/... ./internal/shared/activity/ ./internal/web/middleware/ ./internal/cli/ ./internal/test/archtest/ ./internal/test/i18ntest/ ./internal/test/apiparity/
cd web && pnpm exec tsc -b && pnpm lint && pnpm exec vitest run src/features/apps src/features/inbox src/features/notifications src/lib sw
```
Expected: PASS; `make swagger-check` (the Makefile's freshness check, the one `go-lint` runs) reports the committed OpenAPI docs fresh, which a `git diff --exit-code docs/` could not do here: this task's own uncommitted edits are under `docs/`. `git status --short internal/test/apiparity/testdata` is clean (no golden drifted since its task).

- [ ] **Step 5: Commit**

```bash
git add docs CLAUDE.md
git commit -m "docs: notifications from apps in the app guide, the regression plan and CLAUDE.md"
```

- [ ] **Step 6: Hand back to the controller**, which pushes, opens the draft pull request against pull request 4's branch (body mentions @dmtrkzntsv and repeats: once app rows exist, a rollback past pull request 4 is unsafe), waits for CI (`make test`: PostgreSQL parity, `enginecompare`, the upgrade suite, the coverage gate, full vitest) and runs the `agent-review` skill.

---

## Open points

Decided here so the work is not blocked; each can be reversed in review without touching the other tasks.

1. **Bundles loaded before the deploy** cannot approve an app that asks for notifications: Allow stores a snapshot with the permission off and the approval screen stays until the tab reloads. Accepted: the stack is not on `main`, so only development deployments have such bundles, and the alternative (granting data access silently while withholding notifications) would show the app as approved while the manifest says otherwise, which every other check reads as "not approved".
2. **One refusal code for a send without the permission** (`authserver.app_notifications_not_approved`), rather than reusing `authserver.app_not_approved`, whose text speaks of opening the app.
3. **The Apps section is last in the Inbox** (Decision 12).
4. **Held deliveries are re-read every 15 minutes** (Decision 10); the spec gives no interval.
5. **The second in which Send is turned back on gets no external copy** (Decision 15): a notice the app sends in the rest of that second is stored and listed, not delivered externally. The other choice (a bound equal to the change's own second) would let a notice from that second, sent while Send was still off, out afterwards.
6. **App notices are never shown from memory** (Task 12's `isUsableNow`): right after a page load, and after each navigation to the Inbox, the Apps section and the dots appear only when that mount's request has answered. The Inbox's other sections keep showing retained data; this one differs on purpose (the review's finding 4).
7. **Settled by the owner on 2026-12-08, no longer open:** both switches off deletes everything, dismissed rows included; every request is charged before its body is read; the client index is added now; the approval screen ships last.
8. **Not prototyped:** the send, clear, dismissal and sweep transactions, the kind handler and their race tests; the frontend. **Prototyped** in a throwaway copy (`/tmp/pr5-scratch`, from `git archive HEAD`): the migration as written here (three columns, the UPDATE, the index) with its seeded test on SQLite and PostgreSQL, beside pull request 4's two index-list tests scoped to their version (all pass on both engines, with the whole `migrations` package on SQLite); every query of Shared contracts, the off-to-on `CASE`, the extra INSERT parameter, `ListGrantedOAuthClientIDs` and the two expired-row deletes included, through `sqlc generate` on both engines followed by `go build ./...`; SQLite's query plans for the by-client deletes with the new index; and the U+0000 behaviour of both engines.

# Embedded Apps 5: Notifications From Apps Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An embedded app whose manifest asks for it, and whose user saw and accepted "Send you notifications", can send, replace and withdraw short notifications that reach the user's Inbox, launcher dot and external channels under the user's own switches.

**Architecture:** `notification` owns the app kind end to end (send, clear, list, dismissal, the kind handler, expiry); `authserver` owns consent, the approval generation and the two per-app switches. They meet through two ports typed in `model` and wired in `internal/server` and in the CLI container, always inside the caller's transaction (the transaction travels in `ctx`). One additive migration adds the switches and turns off every permission stored before consent was shown.

**Tech Stack:** Go (stdlib `net/http`, sqlc on SQLite and PostgreSQL), React 19 + TanStack Query + vitest, the existing leased notification worker, Telegram and web push senders.

**Spec:** `docs/superpowers/specs/2026-11-29-embedded-apps-design.md`. The section "App notification rules (Codex review of 2026-12-08 for pull request 5 ...)" is settled and wins over every earlier section. Then, in this order: "Universal notifications rules", "Notifications from apps", "Frontend rules", "Activity log rules", "Hardening rules", "Rules of the repository".

**Branch:** `feature/embedded-apps-app-notifications`, stacked on pull request 4 (`feature/embedded-apps-universal-notifications`). Worktree: `.claude/worktrees/embedded-apps-app-notifications`. Work only there.

## Global Constraints

- Features never import features. A consumer declares a small interface in its own package, typed in `model`; `internal/server` wires an adapter in `glue_<feature>_<purpose>.go`. `internal/test/archtest` enforces it.
- Engine-adapter sqlc pattern: edit `internal/infra/storage/sqlc/query/{sqlite,pgsql}/*.sql`, run `sqlc generate` (`~/go/bin/sqlc`, v1.30.0, from `internal/infra/storage/sqlc`), write each repo method once. `.sql` files are ASCII only and never have a `;` on a line of its own.
- Shipped migrations are never edited. The new one is `20261213000000` on both engines (the branch's highest is `20261212000000`, `main`'s is `20261208000000`).
- Lock order, everywhere: user row, then client (share for send, clear, dismissal of an app row and a switch change; exclusive for invalidation, users in id order), then deliveries, then notifications. Dispatch keeps lease, delivery, notification and takes no user or client lock afterwards.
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

1. **The acknowledgement is a request field.** `notificationsAcknowledged` (boolean, default false) on `approve-app` and `install-app`. The stored `approved_notifications` now means "granted with the acknowledgement": it is `req.notifications && req.notificationsAcknowledged`. No new column: after the migration nothing else writes `true` into it (Task 3 changes the only two writers).
2. **Approval order** in `ApproveApp`: (a) the manifest's permissions differ from the request's (`origin`, `access`, `notifications`): `manifest_changed`, as today; (b) the install is already approved for the manifest's permissions: success, nothing written (a stale tab cannot downgrade a consented install); (c) compute `stored` = the request's permissions with `Notifications = notifications && acknowledged`; (d) the install is already approved for `stored`: success, nothing written (a bundle that never sends the acknowledgement mints one approval, not one per click); (e) otherwise delete the app's notifications for this user through the port, then upsert a new approval generation. Old grants are not revoked: only the notification bit can differ here, because any other manifest change already ran `invalidateApp`.
3. **A new approval starts with both switches on**; the upsert resets them when the approval id changes, exactly as it resets `launcher_text`. The uninstalled mark resets them too.
4. **Both switches off deletes** that user's stored notifications of the app (the spec stores a notification "while either switch is on"). Turning Send off alone skips the pending deliveries and keeps the rows for the dot.
5. **A refused send has one code**, `authserver.app_notifications_not_approved` (HTTP 400, like the other app refusals), for: no approved install, or an approved one whose stored snapshot has notifications off (the manifest never asked, or the approval came without the acknowledgement). The check reads the stored snapshot, never the live manifest (Hardening rules). A token that is no longer live, belongs to another client or user, or whose app is unavailable or inert gets the frozen 401 `"Invalid access token"`.
6. **The limiter is its own instance** with a fixed one-minute window (`ratelimit.New`, `Reserve` only, key `<user id>:<client id>`), like the grant ceiling's. The shared `authLimiter` uses the configurable `cfg.RateLimitWindow`. A request that fails validation (HTTP 400 before any database work) is not counted; everything else is counted before the transaction, whatever the outcome.
7. **Eviction counts active rows only**, expired ones included until the sweep removes them (the oldest go first, so an expired row is evicted before a live one). Dismissed rows are kept until they expire: that is what keeps a dismissed id dismissed.
8. **A stored row of another approval generation** found under the same id is treated like an expired incarnation: deleted, then the id is free. It cannot normally exist (cleanup runs before every approval change); the branch keeps the invariant "a user's stored app rows belong to the current generation" self-healing.
9. **The dot needs a current grant**: `authserver` reads the user's unrevoked, unexpired grants with the existing `ListUnrevokedGrants` and the waiting pairs through the port, one query each per `get-app-list`.
10. **Held deliveries** (apps off, or an inert app) are looked at again every 15 minutes (`appHoldRecheck`, the value `unhandledRecheck` already uses); the common lifetime check ends them at the earlier of expiry and activation plus 24 hours.
11. **No new index.** Deletes by client alone scan the three partial `kind = 'app'` indexes' rows; app rows are few (20 active per user and app).
12. **The Inbox "Apps" section is last**, after Sharing: an app's notice never outranks Econumo's own items.
13. **Text is stored exactly as sent** and refused, not cleaned, when it holds a control or format character. An id is compared byte for byte, never trimmed.
14. **Cross-feature PostgreSQL race tests** live in `internal/server` (tag `enginecompare`), the only package that may build both services with their real repositories and the glue.

## Where the code corrected the review or the spec

Each line was checked against the code of this branch. Where they differ, the code wins and the plan follows the code.

| Review or spec says | The code says | The plan does |
|---|---|---|
| The middleware's `Idempotency-Key` must be ignored on send and clear. | `internal/web/middleware/idempotency.go` guards `TokenScopeFull` only; an app's `read` or `write` token is never guarded. | No code. Task 9 pins it with a test (two identical sends with one key both answer 200). |
| The two routes are app-allowed and readonly-allowed. | `TestGuard_ReadonlyAllowedPathsAreAppDenied` requires every readonly-allowed path to be app-denied, with one exception for the launcher. | Task 9 extends that named exception to the two routes. |
| `notification` asks `authserver` for a locked access check, an eligibility read and install facts; `authserver` asks for deletes and waiting apps. | Turning Send off must skip deliveries already pending (a lazy skip at dispatch would release a backlog when Send goes off and on inside the time range wait); dismissal of an app row needs the client share lock; `user.Credentials` cannot answer which grant a token belongs to. | Two more port methods (`SkipPending`, `LockForDismiss`) and one credentials method (`OAuthTokenGrant`). The spec's Ownership paragraph is corrected in the same commit as this plan. |
| "Limits ... one-minute window, own scopes." | The shared limiter's window is `cfg.RateLimitWindow`. | Decision 6. |
| The id is "valid UTF-8". | `encoding/json` replaces invalid bytes with U+FFFD before `Validate()` runs, so invalid input cannot be told from a literal U+FFFD; PostgreSQL refuses U+0000 in `text` (`SELECT chr(0)`: "null character not permitted") and SQLite's `length()` stops at it (`length('a\0b')` is 1, checked with the system SQLite), which would defeat the table's CHECK. | An id holding U+FFFD or U+0000 is refused. The spec's Validation paragraph is corrected. |
| Cleanup runs "before the statement that removes or changes the approval". | Confirmed, and it matters more than stated: `notifications` has `FOREIGN KEY (user_id, client_id) REFERENCES oauth_app_installs ON DELETE CASCADE` and deliveries cascade from notifications, so a bare approval delete would lock notifications before deliveries, against the lock order. The uninstalled mark is an upsert that keeps the row, so nothing would cascade there at all. | Explicit deletes first, everywhere (Task 6). |
| A migration that turns the stored permission off could make the poller invalidate apps. | `RefreshApp` compares the client's stored manifest permissions with the fetched ones, never an install row; the migration touches installs only. | No loop, no revocation. Pinned by the migration test (grant, token and code survive). |
| Dismissal "takes the user lock before its notification lock". | `Service.Dismiss` today locks the notification row first and takes no user lock. | The low-balance path is untouched; an app row is detected by an unlocked read and dismissed in its own transaction in the right order (Task 11). |
| `dismiss-notification` "keeps its authentication for low-balance rows". | It is `denied` in `AppAccessRoutes`: no app token reaches it for any row. Sessions and personal tokens do. | The only new refusal is a personal token on an app row (Task 11). |
| The access check compares the install with the manifest. | Hardening rules and `CLAUDE.md`: checks read the stored snapshot, never the live manifest. | `LockForNotify`, the eligibility read, the list facts and the dot read `state` and `approved_notifications` of the install only (Decision 5). |
| The service worker may need to learn app links. | `web/sw/sw.js` accepts any version 1 payload whose `url` starts with one `/` and opens `pathname + search + hash`. | No worker change; a test pins an app deep link (Task 16). |
| Several goldens hold the app view. | Only `apps_lifecycle.golden` and `apps_launcher.golden` contain `"isApproved"`. | Those two change in Task 7 (two new fields per app), and only there. Task 3 adds its own scenario and changes no existing golden. |

### After the migration: the new normal state

An approved install whose snapshot has notifications off while the manifest asks for them, with live grants, is now a normal state (every install of such an app right after the upgrade, and every approval from a bundle that does not send the acknowledgement). Traced through the code:

- `get-app-list` / `viewApp`: `isApproved` false (`IsApprovedFor(manifest permissions)` fails), `isInstalled` true. The SPA shows the approval screen in place of the frame (`AppViewBody`).
- `issue-app-code`: refuses with `app_not_approved` (it requires `IsApprovedFor`). No new token until the user approves again.
- Grants and tokens issued earlier keep working for data access and refresh (`token.go` checks only that the app is not inert); nothing is revoked. They cannot send: the access check requires an approved install whose stored snapshot has notifications.
- `set-app-launcher` still writes (it needs `state = 'approved'` only).
- The daily poller and `RefreshApp`: no change detected, nothing invalidated.
- Re-approval from the new screen: a new approval id, switches on, old grants kept, old codes die (`approvalCurrent`).
- An app that never asked for notifications: its snapshot already had them off; the migration's UPDATE does not touch its row beyond the two new columns' defaults.
- A bundle loaded before the deploy and an app that asks for notifications: Allow stores a snapshot with notifications off and the screen stays (one approval generation, then no-ops) until the tab reloads. The stack is not on `main`, so such bundles exist only on development deployments.

## Shared contracts

Names here are used exactly by every task.

### Migration `20261213000000` (Task 2), verified on both engines in a throwaway copy

`internal/infra/storage/migrations/sqlite/20261213000000.sql`:

```sql
-- Per-app notification switches, both on by default. The permission stored so
-- far was accepted from an approval screen that never showed it, so it is
-- turned off everywhere: the user is asked again.
ALTER TABLE oauth_app_installs ADD COLUMN notify_send BOOLEAN DEFAULT '1' NOT NULL;
ALTER TABLE oauth_app_installs ADD COLUMN notify_dot BOOLEAN DEFAULT '1' NOT NULL;
UPDATE oauth_app_installs SET approved_notifications = false WHERE approved_notifications = true;
```

`internal/infra/storage/migrations/pgsql/20261213000000.sql`: the same comment and UPDATE, with

```sql
ALTER TABLE oauth_app_installs ADD COLUMN notify_send BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE oauth_app_installs ADD COLUMN notify_dot BOOLEAN NOT NULL DEFAULT true;
```

Additive on both engines: no table rebuild (no column is dropped or retyped, no CHECK changes), and both columns are last on both engines so the generated structs line up.

### Install queries (Task 2), both engines (`?` becomes `$n` on PostgreSQL)

In `oauth_server.sql`: `GetOAuthAppInstall` selects `..., updated_at, notify_send, notify_dot`; `ListVisibleOAuthApps` adds `i.notify_send AS install_notify_send, i.notify_dot AS install_notify_dot`; and

```sql
-- in UpsertApprovedOAuthAppInstall, after the launcher_text line
    notify_send = CASE WHEN oauth_app_installs.approval_id = excluded.approval_id THEN oauth_app_installs.notify_send ELSE true END,
    notify_dot = CASE WHEN oauth_app_installs.approval_id = excluded.approval_id THEN oauth_app_installs.notify_dot ELSE true END,

-- in SetOAuthAppInstallUninstalled, after launcher_text = ''
    notify_send = true,
    notify_dot = true,

-- name: SetOAuthAppNotifySwitches :execrows
UPDATE oauth_app_installs SET notify_send = ?, notify_dot = ?, updated_at = ?
WHERE user_id = ? AND client_id = ? AND state = 'approved';
```

### Notification queries (Task 4), both engines

`<cols>` is the column list `GetNotification` already selects.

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

-- name: DeleteDeliveriesOfNotification :exec
DELETE FROM notification_deliveries WHERE notification_id = ?;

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
UPDATE notification_deliveries SET status = 'skipped'
WHERE status = 'pending' AND notification_id IN (
  SELECT n.id FROM notifications n WHERE n.kind = 'app' AND n.user_id = ? AND n.client_id = ?);
```

All of the above were generated with `sqlc generate` on both engines in the throwaway copy, and `go build ./...` passed afterwards.

### `internal/model` (Tasks 2, 4, 5)

```go
// app.go (Task 2): OAuthAppInstall gains
NotifySend bool
NotifyDot  bool
// app.go (Task 9)
func HasAppInvisible(s string) bool // true when s holds a control or format character (isAppInvisible), U+FFFD included

// notification.go (Task 4)
const NotificationKindApp = "app"

type AppNotificationFacts struct {
	ClientID   vo.Id
	ApprovalID vo.Id
	Key        string    // the app's own id for the notification
	Text       string
	Path       string    // "" when the app gave none (stored NULL)
	ExpiresAt  time.Time
}
// Notification gains: App *AppNotificationFacts (non-nil exactly when Kind == NotificationKindApp)

// app_notify.go (new, Task 4): what the two features say to each other
type AppNotifyAccess struct {
	ApprovalID vo.Id
	Send, Dot  bool
}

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

`internal/notification/ports.go` (Task 4 declares, Task 5 implements in `authserver`):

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

`internal/authserver/ports.go` (Task 6):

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

`internal/authserver/ports.go`, `Credentials` gains (Task 5; implemented in `internal/user/oauth_tokens.go`):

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
| `id` | 1 to 200 code points, no U+0000, no U+FFFD | `Id must be 1 to 200 characters` |
| `text` | not blank after `strings.TrimSpace` | `Text must not be empty` |
| `text` | at most 200 code points | `Text must be at most 200 characters` |
| `text` | `!model.HasAppInvisible(text)` | `Text must not contain control characters` |
| `path` | absent or null, or `model.ValidAppPath` | `Path is not valid` |
| `expiresAt` | absent or null, or parses with `datetime.Layout` (UTC) | `Expiry is not valid` |
| `expiresAt` | after now and at most 30 days ahead (checked in the use case, same error shape) | `Expiry must be in the future and at most 30 days ahead` |
| `send`, `dot` (`set-app-notifications`) | both present | `Send and dot are required` (field `send`) |

Constants (`internal/notification/app.go`): `AppNotificationDefaultLifetime = 7 * 24 * time.Hour`, `AppNotificationMaxLifetime = 30 * 24 * time.Hour`, `AppNotificationsPerApp = 20`, `RateScopeAppNotifySend = "app-notify-send"` (20 per minute), `RateScopeAppNotifyClear = "app-notify-clear"` (120 per minute), `appHoldRecheck = 15 * time.Minute`.

### Rendering (Task 8)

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

Push payload (version 1, through the existing `encodePush`): `tag` the notification's id, `title` `App: Notes`, `body` the text, `url` `/apps/0190c4c2-7a3b-7c8d-9e0f-123456789abc?p=%2Fbills%2F7`, `expires` the deadline's Unix time. The name goes through `CleanName`. `url.QueryEscape` and the SPA's `appSearchParams` encode alike (a space is `+`).

### Locale keys (all 11 catalogues; the task that first uses a key adds it)

| Key | en | de | es | fr | it | nl | pl | pt | ru | uk | zh |
|---|---|---|---|---|---|---|---|---|---|---|---|
| `apps.activity.verb.sent` (T9) | sent | gesendet | enviado | envoyé | inviato | verzonden | wysłano | enviado | отправлено | надіслано | 已发送 |
| `errors.authserver.app_notifications_not_approved` (T5) | This app isn't approved to send notifications. | Diese App darf keine Benachrichtigungen senden. | Esta aplicación no tiene permiso para enviar notificaciones. | Cette application n'est pas autorisée à envoyer des notifications. | Questa app non è autorizzata a inviare notifiche. | Deze app mag geen meldingen sturen. | Ta aplikacja nie ma zgody na wysyłanie powiadomień. | Esta aplicação não tem permissão para enviar notificações. | Этому приложению не разрешено присылать уведомления. | Цьому застосунку не дозволено надсилати сповіщення. | 此应用未获准发送通知。 |
| `notifications.app.title` (T8) | App: {name} | App: {name} | Aplicación: {name} | Application : {name} | App: {name} | App: {name} | Aplikacja: {name} | Aplicação: {name} | Приложение: {name} | Застосунок: {name} | 应用：{name} |
| `notifications.app.open` (T8) | Open in Econumo: {url} | In Econumo öffnen: {url} | Abrir en Econumo: {url} | Ouvrir dans Econumo : {url} | Apri in Econumo: {url} | Open in Econumo: {url} | Otwórz w Econumo: {url} | Abrir no Econumo: {url} | Открыть в Econumo: {url} | Відкрити в Econumo: {url} | 在 Econumo 中打开：{url} |
| `apps.approval.notifications` (T13) | It will be able to send you notifications. | Sie kann Ihnen Benachrichtigungen senden. | Podrá enviarte notificaciones. | Elle pourra vous envoyer des notifications. | Potrà inviarti notifiche. | De app kan u meldingen sturen. | Będzie mogła wysyłać Ci powiadomienia. | Poderá enviar-lhe notificações. | Оно сможет присылать вам уведомления. | Він зможе надсилати вам сповіщення. | 它将能够向您发送通知。 |
| `apps.app.notifications` (T14) | Notifications | Benachrichtigungen | Notificaciones | Notifications | Notifiche | Meldingen | Powiadomienia | Notificações | Уведомления | Сповіщення | 通知 |
| `apps.app.notifySend` (T14) | Send notifications | Benachrichtigungen senden | Enviar notificaciones | Envoyer des notifications | Invia notifiche | Meldingen sturen | Wysyłaj powiadomienia | Enviar notificações | Присылать уведомления | Надсилати сповіщення | 发送通知 |
| `apps.app.notifySendHint` (T14) | Notifications from this app reach you the same way as Econumo's own. | Benachrichtigungen dieser App erreichen Sie auf demselben Weg wie die von Econumo. | Las notificaciones de esta aplicación te llegan igual que las de Econumo. | Les notifications de cette application vous parviennent de la même façon que celles d'Econumo. | Le notifiche di questa app ti arrivano allo stesso modo di quelle di Econumo. | Meldingen van deze app bereiken u op dezelfde manier als die van Econumo. | Powiadomienia z tej aplikacji docierają do Ciebie tak samo jak powiadomienia Econumo. | As notificações desta aplicação chegam-lhe da mesma forma que as do Econumo. | Уведомления этого приложения приходят так же, как уведомления самого Econumo. | Сповіщення цього застосунку надходять так само, як сповіщення самого Econumo. | 此应用的通知会以与 Econumo 自身通知相同的方式送达。 |
| `apps.app.notifyDot` (T14) | Show a dot on the icon | Punkt am Symbol anzeigen | Mostrar un punto en el icono | Afficher un point sur l'icône | Mostra un punto sull'icona | Stip op het pictogram tonen | Pokazuj kropkę na ikonie | Mostrar um ponto no ícone | Показывать точку на значке | Показувати крапку на значку | 在图标上显示圆点 |
| `apps.app.notifyDotHint` (T14) | The dot stays while the app has notifications waiting. | Der Punkt bleibt, solange die App wartende Benachrichtigungen hat. | El punto se muestra mientras la aplicación tenga notificaciones pendientes. | Le point reste affiché tant que l'application a des notifications en attente. | Il punto resta finché l'app ha notifiche in attesa. | De stip blijft staan zolang de app meldingen voor u heeft. | Kropka jest widoczna, dopóki aplikacja ma oczekujące powiadomienia. | O ponto mantém-se enquanto a aplicação tiver notificações por ver. | Точка видна, пока у приложения есть непросмотренные уведомления. | Крапку видно, доки застосунок має непереглянуті сповіщення. | 只要该应用有待处理的通知，圆点就会一直显示。 |
| `apps.app.notifyFailed` (T14) | Couldn't save. Try again. | Speichern fehlgeschlagen. Versuchen Sie es erneut. | No se pudo guardar. Inténtalo de nuevo. | Enregistrement impossible. Réessayez. | Impossibile salvare. Riprova. | Opslaan is mislukt. Probeer het opnieuw. | Nie udało się zapisać. Spróbuj ponownie. | Não foi possível guardar. Tente novamente. | Не удалось сохранить. Попробуйте ещё раз. | Не вдалося зберегти. Спробуйте ще раз. | 无法保存，请重试。 |
| `notifications.settings.apps` (T14) | Apps | Apps | Aplicaciones | Applications | App | Apps | Aplikacje | Aplicações | Приложения | Застосунки | 应用 |
| `notifications.settings.apps_hint` (T14) | These apps may send you notifications. Open an app to change that. | Diese Apps dürfen Ihnen Benachrichtigungen senden. Öffnen Sie eine App, um das zu ändern. | Estas aplicaciones pueden enviarte notificaciones. Abre una aplicación para cambiarlo. | Ces applications peuvent vous envoyer des notifications. Ouvrez une application pour modifier ce réglage. | Queste app possono inviarti notifiche. Apri un'app per cambiare questa impostazione. | Deze apps mogen u meldingen sturen. Open een app om dat te wijzigen. | Te aplikacje mogą wysyłać Ci powiadomienia. Otwórz aplikację, aby to zmienić. | Estas aplicações podem enviar-lhe notificações. Abra uma aplicação para alterar isso. | Эти приложения могут присылать вам уведомления. Откройте приложение, чтобы это изменить. | Ці застосунки можуть надсилати вам сповіщення. Відкрийте застосунок, щоб це змінити. | 这些应用可以向你发送通知。打开应用即可更改。 |
| `notifications.settings.about` (T14, changed) | Econumo notifies you about things that need your attention, such as an account that won't have enough money for an upcoming payment. | Econumo benachrichtigt Sie über Dinge, die Ihre Aufmerksamkeit brauchen, zum Beispiel wenn auf einem Konto nicht genug Geld für eine anstehende Zahlung sein wird. | Econumo te avisa de lo que necesita tu atención, por ejemplo cuando una cuenta no tendrá suficiente dinero para un pago próximo. | Econumo vous avertit de ce qui demande votre attention, par exemple lorsqu'un compte n'aura pas assez d'argent pour un paiement à venir. | Econumo ti avvisa di ciò che richiede la tua attenzione, ad esempio quando un conto non avrà abbastanza denaro per un pagamento in arrivo. | Econumo waarschuwt u voor zaken die uw aandacht vragen, bijvoorbeeld wanneer een rekening niet genoeg geld heeft voor een komende betaling. | Econumo powiadamia o sprawach, które wymagają uwagi, na przykład gdy na koncie zabraknie pieniędzy na nadchodzącą płatność. | O Econumo avisa sobre o que precisa da sua atenção, por exemplo quando uma conta não vai ter dinheiro suficiente para um pagamento próximo. | Econumo сообщит о том, что требует внимания, например если на счёте не хватит денег на предстоящий платёж. | Econumo повідомить про те, що потребує уваги, наприклад якщо на рахунку забракне грошей на майбутній платіж. | 当有事情需要你留意时，Econumo 会提醒你，例如某个账户的钱不足以支付即将到来的付款。 |
| `apps.sidebar.hasNotifications` (T15) | {name}: notifications waiting | {name}: wartende Benachrichtigungen | {name}: notificaciones pendientes | {name} : notifications en attente | {name}: notifiche in attesa | {name}: meldingen | {name}: oczekujące powiadomienia | {name}: notificações por ver | {name}: есть уведомления | {name}: є сповіщення | {name}：有待处理的通知 |
| `inbox.sections.apps` (T16) | Apps | Apps | Aplicaciones | Applications | App | Apps | Aplikacje | Aplicações | Приложения | Застосунки | 应用 |
| `inbox.apps.open` (T16) | Open {name} | {name} öffnen | Abrir {name} | Ouvrir {name} | Apri {name} | {name} openen | Otwórz {name} | Abrir {name} | Открыть {name} | Відкрити {name} | 打开 {name} |
| `inbox.apps.dismiss` (T16) | Dismiss | Verwerfen | Descartar | Ignorer | Ignora | Negeren | Odrzuć | Ignorar | Скрыть | Приховати | 忽略 |

`inbox.apps.dismiss` copies each catalogue's `inbox.low_balance.dismiss`. The `notifications.*` keys in `zh` keep that namespace's `你`; the `apps.*` keys keep `您`.

## File map

| File | Task | Responsibility |
|---|---|---|
| `internal/notification/window.go` (new) | 1, 8 | the recipient's time range helpers (moved), then `timeRange` |
| `internal/infra/storage/migrations/{sqlite,pgsql}/20261213000000.sql`, `migration_20261213_test.go`, `migration_20261213_pgsql_test.go` (new) | 2 | the switches, the permission turned off, the proof |
| `internal/infra/storage/sqlc/query/{sqlite,pgsql}/oauth_server.sql`, `notifications.sql`, `gen/**` | 2, 4 | queries above |
| `internal/model/app.go`, `app_dto.go`, `notification.go`, `notification_dto.go`, `app_notify.go` (new) | 2 to 11 | types above |
| `internal/authserver/install.go` | 3, 6 | the acknowledgement; cleanup before a replaced approval and before the uninstalled mark is removed |
| `internal/authserver/notify.go` (new), `ports.go`, `errors` in `appcode.go` | 5, 7 | the four `AppFacts` methods, `SetAppNotifySwitches` |
| `internal/user/oauth_tokens.go` | 5 | `OAuthTokenGrant` |
| `internal/authserver/invalidate.go`, `grants.go` | 6 | cleanup first in `dropClientAccess` and `RevokeAllForUser` |
| `internal/authserver/repo/{repo,sqlite,pgsql}.go`, `internal/notification/repo/{repo,sqlite,pgsql}.go` | 2, 4 | adapters and hydration |
| `internal/notification/app.go` (new) | 4, 6, 9 | constants, cleanup methods, send and clear |
| `internal/notification/kind_app.go`, `message_app.go`, `message_app_fixture_test.go` (new) | 8 | the handler and rendering |
| `internal/notification/app_sweep.go` (new), `worker.go` | 10 | expiry |
| `internal/notification/app_list.go` (new), `list.go` | 11 | the list; dismissal of an app row |
| `internal/notification/api/{routes.go,app.go (new)}`, `internal/authserver/api/routes.go` and its handlers | 7, 9, 11 | routes |
| `internal/web/middleware/{auth.go,appaccess.go}`, `internal/shared/activity/activity.go` | 7, 9, 11 | the exception, classifications, `VerbSent` |
| `internal/server/{glue_notification_apps.go,glue_authserver_notifications.go (new),server.go}`, `internal/cli/container.go` | 5, 6, 9 | wiring |
| `internal/server/app_notify_lock_pgsql_test.go` (new) | 6, 9, 11 | races on PostgreSQL |
| `internal/test/apiparity/{fixture_apps.go,catalogue_apps.go,catalogue_app_notifications.go (new)}`, guards, `testdata/golden/*` | 3, 7, 9, 11 | scenarios |
| `web/src/api/{apps.ts,notification.ts}`, `web/src/api/dto/{apps.ts,notification.ts}`, `web/src/app/queryKeys.ts`, `web/src/lib/{metrics.ts,queryPersist.ts}` | 12 | client plumbing |
| `web/src/features/apps/{queries.ts,session.ts,persist.ts}` | 12 | hooks (beside `useAppMutation`, which is private to `queries.ts`), teardown |
| `web/src/features/apps/{AppApproval.tsx,ApproveAppPanel.tsx,InstallByAddress.tsx}` | 13 | consent |
| `web/src/features/apps/AppSettingsPage.tsx`, `web/src/features/notifications/NotificationsPage.tsx` | 14 | switches, the apps list |
| `web/src/features/apps/{SidebarApps.tsx,AppLogo.tsx}` | 15 | the dot |
| `web/src/features/inbox/{AppNotificationsSection.tsx (new),useInbox.ts,InboxPage.tsx}`, `web/sw/sw.test.ts` | 16 | the Inbox section |
| `docs/apps.md`, `docs/regression-test-plan.md`, `CLAUDE.md`, the spec | 17 | docs |

## Review Focus

Inputs and conditions the spec implies that are most likely to bite a person, each pinned by a test in the task named:

1. **A send racing an uninstall or a reclaim** leaves no row and no delivery behind, and never deadlocks (Task 6 and Task 9, PostgreSQL).
2. **A user dismissed a notification and the app sends the same id again**: it stays dismissed, the text does not change, nothing is delivered, until the dismissed row expires (Task 9).
3. **The app sends while the user's switches are both off, then the user turns them on**: nothing appears from before, and the app saw the same answer throughout (Tasks 7 and 9).
4. **A text built to look like Econumo's own warning or to hide its sender** (bidi overrides, zero-width characters, a newline followed by "Low balance") is refused at the route, and what is delivered always starts with the attribution line (Tasks 8 and 9).
5. **A path that is not an app path** (`//evil.test`, a scheme, a backslash, 201 bytes) is refused at the route, and the Inbox opens the app without `p` if a stored path is ever unusable (Tasks 9 and 16).
6. **A user with read-only access (trial ended)** still receives, dismisses and switches; the app's send is not answered 402 (Tasks 7, 9, 11).
7. **An approval sent by a screen that did not show the line** never lets the app notify, whatever `notifications` it carries (Task 3).

---

Every task below starts with: read the Global Constraints, Decisions, corrections and Shared contracts sections of this plan; names listed there are used exactly. Tasks marked **[security]** or **[data]** get the careful reviewer. Tasks marked **PG** also run their packages on PostgreSQL locally.

Safety of every intermediate commit: no install can hold the notifications permission until a screen sends the acknowledgement, and no screen does before Task 13. Tasks 2 and 3 land first, so from Task 3 on `approved_notifications = true` exists nowhere; the send route (Task 9) refuses every app until Task 13, and by then cleanup (Task 6), the switches (Task 7), the handler (Task 8), expiry (Task 10) and the user's list and dismissal (Task 11) are all in place.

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

### Task 2: The migration, its proof, and the install's two switches [data] PG

**Files:**
- Create: `internal/infra/storage/migrations/sqlite/20261213000000.sql`, `internal/infra/storage/migrations/pgsql/20261213000000.sql`
- Create: `internal/infra/storage/migrations/migration_20261213_test.go`, `internal/infra/storage/migrations/migration_20261213_pgsql_test.go`
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/oauth_server.sql`, regenerate `internal/infra/storage/sqlc/gen/**`
- Modify: `internal/model/app.go`, `internal/authserver/repository.go`, `internal/authserver/repo/{repo,sqlite,pgsql}.go`, `internal/test/fixture/entities.go` (the `OAuthAppInstall` fixture gains `NotifySendOff`, `NotifyDotOff bool`, inverted so the zero value is the column default; the INSERT names both columns and binds `!in.NotifySendOff`, `!in.NotifyDotOff`)
- Test: `internal/authserver/repo/repo_integration_test.go`

**Interfaces:**
- Produces: `model.OAuthAppInstall.NotifySend`, `.NotifyDot`; `Repository.SetNotifySwitches(ctx context.Context, userID, clientID vo.Id, send, dot bool, now time.Time) (int64, error)` (rows changed; 0 when the install is not approved).

- [ ] **Step 1: Write the failing migration test** (shared body, one driver per engine, the layout of `migration_20261212_test.go` and `migration_20261212_pgsql_test.go`)

```go
const appNotifySwitchesVersion = "20261213000000"

// migration_20261213_test.go: TestMigration20261213_SwitchesOnAndStoredPermissionOff opens SQLite like production
// (sqlite.New().Open, "file:app_notify_switches?mode=memory&cache=shared"), runs every migration below the version,
// then calls checkAppNotifySwitches(t, db, identity rebind, run all).
// migration_20261213_pgsql_test.go (//go:build enginecompare): TestMigration20261213Pgsql_SwitchesOnAndStoredPermissionOff
// does the same in its own schema test_migration_20261213 with the ?-to-$n rebind. Both drivers copy their
// 20261212 counterparts line for line apart from the names. The shared body, as run on both engines:

// Shared by both engines. Seeds, at the schema right before the migration, three
// users, one app, an approved install that holds the notifications permission
// with a live grant, token, code and an app notification, an approved install
// without the permission and an uninstalled mark; then proves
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

	want := map[string]string{u1: "approved|0|1|1|" + appr1 + "|hello", u2: "approved|0|1|1|" + appr2 + "|", u3: "uninstalled|0|1|1||"}
	for u, w := range want {
		got := text(`SELECT state || '|' || CAST(CASE WHEN approved_notifications THEN 1 ELSE 0 END AS TEXT) || '|' ||
			CAST(CASE WHEN notify_send THEN 1 ELSE 0 END AS TEXT) || '|' || CAST(CASE WHEN notify_dot THEN 1 ELSE 0 END AS TEXT) || '|' ||
			COALESCE(CAST(approval_id AS TEXT), '') || '|' || launcher_text FROM oauth_app_installs WHERE user_id = ?`, u)
		if got != w {
			t.Errorf("install of %s = %q, want %q", u, got, w)
		}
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

- [ ] **Step 3: Add the two migration files** exactly as in Shared contracts.

- [ ] **Step 4: Run on both engines**

Run: `go test ./internal/infra/storage/migrations/` and the PostgreSQL command with `./internal/infra/storage/migrations/ -run Migration20261213`
Expected: PASS on both (the SQLite run includes the version parity and SQLite-to-PostgreSQL import tests: new boolean columns are picked up from the PostgreSQL column types).

- [ ] **Step 5: Write the failing repository test**

```go
// internal/authserver/repo/repo_integration_test.go
func TestInstall_NotifySwitches(t *testing.T) {
	// UpsertApprovedInstall (approval A): GetInstall -> NotifySend true, NotifyDot true
	// SetNotifySwitches(user, client, false, true, now) -> 1; GetInstall -> false, true
	// UpsertApprovedInstall again with approval A (same id): switches stay false, true
	// UpsertApprovedInstall with approval B: switches are true, true again
	// SetNotifySwitches(false, false); SetInstallUninstalled; GetInstall -> state uninstalled, true, true
	// SetNotifySwitches on the uninstalled row -> 0
	// ListVisibleApps carries the same switches as GetInstall
}
```

- [ ] **Step 6: Edit the queries** (Shared contracts, "Install queries") in both engines, run `sqlc generate`, add the two fields to `model.OAuthAppInstall`, map them in both adapters and in the `ListVisibleApps` hydration, add `SetNotifySwitches`.

- [ ] **Step 7: Run**

Run: `go build ./... && go vet ./... && go test ./internal/authserver/... ./internal/test/archtest/` and the PostgreSQL command with `./internal/authserver/repo/`
Expected: PASS.

- [ ] **Step 8: Commit**

```bash
git add internal
git commit -m "feat(authserver): per-app notification switches; permissions stored before consent was shown are turned off"
```

---

### Task 3: An approval grants notifications only with the acknowledgement [security]

**Files:**
- Modify: `internal/model/app_dto.go`, `internal/authserver/install.go`
- Test: `internal/authserver/install_test.go`, `internal/authserver/userinstall_test.go`
- Modify: `internal/test/apiparity/fixture_apps.go` (`SeedNotifyingApp`: a global app "Alerts", `AppAlertsClientID`, `AppAlertsOrigin = "https://alerts.example.test"`, manifest with `"notifications": true` and `access` `read`, no install), `internal/test/apiparity/catalogue_apps.go`, one new golden

**Interfaces:**
- Consumes: `Repository.GetInstall`, `UpsertApprovedInstall`, `model.OAuthAppInstall.IsApprovedFor`.
- Produces: `ApproveAppRequest.NotificationsAcknowledged`, `InstallAppRequest.NotificationsAcknowledged` (`json:"notificationsAcknowledged"`); in `install.go`, `func grantedPermissions(want model.AppPermissions, acknowledged bool) model.AppPermissions` (returns `want` with `Notifications = want.Notifications && acknowledged`).

- [ ] **Step 1: Write the failing tests** (the harness of `install_test.go`; `notifying` is an app whose manifest has `notifications: true`)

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
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/authserver/ -run 'ApproveApp_|InstallApp_ByAddress_SameRule'`
Expected: FAIL.

- [ ] **Step 3: Implement** the order of Decision 2 in `ApproveApp` (the port call of step (e) arrives in Task 6; leave the place marked by the code order, not by a comment) and the same `grantedPermissions` in `insertUserApp`. The existing mismatch checks keep comparing the manifest with the request's `origin`, `access`, `notifications`.

- [ ] **Step 4: Add the scenario** `apps_notifications_consent` to `catalogue_apps.go`, with its own setup `SeedNotifyingApp` (seeds only the Alerts app, unapproved; the existing setups and their goldens are not touched): `approve-app-unacknowledged` (owner, Alerts, `{"notifications": true}`), `get-app-list-unapproved`, `approve-app-acknowledged` (adds `"notificationsAcknowledged": true`), `get-app-list-approved`, `err:approve-app-mismatch` (guest, `{"notifications": false}`).

Run: `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ && git status --short internal/test/apiparity/testdata`
Expected: exactly one new file, `apps_notifications_consent.golden`; no existing golden changed. Read the new golden: the first approval answers `"isApproved": false`, the second `true`.

- [ ] **Step 5: Run**

Run: `go build ./... && go vet ./... && go test ./internal/authserver/... ./internal/test/apiparity/ && make swagger && git status --short docs`
Expected: PASS; the OpenAPI docs gain the field.

- [ ] **Step 6: Commit**

```bash
git add internal docs
git commit -m "feat(authserver): an approval grants notifications only when the screen acknowledged showing them"
```

---

### Task 4: The app kind in the model and the repository PG

**Files:**
- Create: `internal/model/app_notify.go`
- Create: `internal/notification/app.go` (only the constants of Shared contracts for now: lifetimes, `AppNotificationsPerApp`, the two rate scopes, `appHoldRecheck`)
- Modify: `internal/model/notification.go`, `internal/notification/ports.go`, `internal/notification/repository.go`, `internal/notification/repo/{repo,sqlite,pgsql}.go`, `internal/notification/usecase.go` (`Deps.Apps AppFacts`, kept nil-safe: with no `Apps` the app use cases answer the frozen 401 and the handler holds)
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/notifications.sql`, regenerate
- Test: `internal/notification/repo/kind_integration_test.go`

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
func TestAppRows_IdentityIsExact(t *testing.T) {
	// keys "a", "A", "a " and "ä" are four rows; GetApp finds each by its exact key (both engines)
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/notification/repo/ -run AppRows`
Expected: FAIL (undefined methods).

- [ ] **Step 3: Add the queries** of Shared contracts to both engines, run `sqlc generate`, add the types, hydrate `App` for `kind = 'app'` in `hydrateNotification`, implement the methods once over the `querier` interface.

- [ ] **Step 4: Run**

Run: `go build ./... && go vet ./... && go test ./internal/notification/... ./internal/test/archtest/` and the PostgreSQL command with `./internal/notification/repo/`
Expected: PASS on both.

- [ ] **Step 5: Commit**

```bash
git add internal
git commit -m "feat(notification): app notifications in the model and the repository"
```

---

### Task 5: What authserver answers about an app's right to notify [security]

**Files:**
- Create: `internal/authserver/notify.go`, `internal/authserver/notify_test.go`
- Modify: `internal/authserver/ports.go` (`Credentials.OAuthTokenGrant`), `internal/authserver/helpers_test.go` (the fake credentials), `internal/user/oauth_tokens.go`, `internal/user` tests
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
6. Return `{ApprovalID, Send: NotifySend, Dot: NotifyDot}`.

`NotifyEligibility` (no lock): `!s.Enabled()` or an inert app: `AppNotifyHeld`; no client, no app, or step 5 failing: `AppNotifyGone`; otherwise `AppNotifyAllowed` with the approval id, `NotifySend` and the manifest's name for `lang` (the function `appView` uses).

`NotifyingApps`: empty while `!s.Enabled()`; otherwise from `ListVisibleApps`, each app that is not inert and whose install passes step 5, with the same name, logo and icon `appView` returns.

- [ ] **Step 1: Write the failing tests**

```go
// internal/authserver/notify_test.go
func TestLockForNotify(t *testing.T) {
	// table; each row asserts the error (frozen 401 text, the code, or nil) and, on nil, the returned access:
	//   approved with notifications for the manifest, live token of this grant      -> {approval, true, true}
	//   switches false,false                                                         -> {approval, false, false}
	//   token of another user's grant / of another client's grant / revoked grant    -> 401 "Invalid access token"
	//   a session token id (not an OAuth token)                                      -> 401
	//   the OAuth server disabled                                                    -> 401
	//   a user-installed app while user installs are off (inert)                     -> 401
	//   no install; uninstalled; approved with ApprovedNotifications false           -> authserver.app_notifications_not_approved
	//   approved with notifications while the stored manifest now says false         -> allowed (the snapshot decides; a real refresh would have invalidated)
}
func TestNotifyEligibility(t *testing.T) {
	// allowed (approval, send, name in the asked language); held when disabled; held when inert;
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

### Task 6: An app's notifications go wherever its approval goes [data] PG

**Files:**
- Modify: `internal/notification/app.go`, `internal/authserver/ports.go`, `internal/authserver/usecase.go` (`SetAppNotifications`), `internal/authserver/invalidate.go`, `internal/authserver/grants.go`, `internal/authserver/install.go`
- Create: `internal/server/glue_authserver_notifications.go`, `internal/server/app_notify_lock_pgsql_test.go`
- Modify: `internal/server/server.go` (`authSrv.SetAppNotifications(NewAuthServerNotifications(notificationSvc))` right after `notificationSvc` is built), `internal/cli/container.go` (keep the notification service in a variable and wire it into `apps` the same way)
- Test: `internal/authserver/invalidate_test.go`, `internal/server/apps_session_test.go` (or a new `internal/server/app_notify_cleanup_test.go`), `internal/cli/app_commands_test.go`, `internal/notification/repo/lockorder_pgsql_test.go`

**Interfaces:**
- Consumes: Task 4's `DeleteAppByClient`, `DeleteAppByUser`, `SkipPendingForApp`, `ListWaitingAppPairs`.
- Produces on `*notification.Service`: `DeleteAppNotificationsForClient(ctx, clientID vo.Id, userID *vo.Id) error`, `DeleteAppNotificationsForUser(ctx, userID vo.Id) error`, `SkipPendingAppDeliveries(ctx, clientID, userID vo.Id) error`, `WaitingAppNotifications(ctx, userID vo.Id, now time.Time) ([]model.AppNotificationPair, error)` (each one repository call, no transaction of its own); the `authserver.AppNotifications` port and `SetAppNotifications`; in authserver, `func (s *Service) dropAppNotifications(ctx context.Context, clientID vo.Id, userID *vo.Id) error` (no-op when the port is nil).

Where the delete is called, always before the statement named:

| Place | Call | Before |
|---|---|---|
| `dropClientAccess(ctx, clientID, scope, ...)` (disconnect, delete, a refresh that changes permissions, `--no-app-url`, uninstall, revoke of an embedded grant) | `dropAppNotifications(clientID, scope user or nil)` | `DeleteClientCodes` (its first statement) |
| `RevokeAllForUser` (reclaim, deactivation, API and CLI) | `port.DeleteForUser(userID)` | `DeleteUserApprovals` |
| `putBackGlobal` | `dropAppNotifications(clientID, &userID)` | `DeleteUninstalledMark` |
| `ApproveApp`, step (e) of Decision 2 | `dropAppNotifications(clientID, &userID)` | `UpsertApprovedInstall` |
| every path that deletes an embeddable client row (`DeleteApp`, the uninstall of a user's own app) | already inside `dropClientAccess` with no user scope | `DeleteClient` |

A failure of the port returns the error, so the surrounding transaction rolls back.

Not a call site: the purge of never-used clients (`PurgeUnusedOAuthClients`, `PurgeExcessUnusedOAuthClients`) deletes only clients with `last_used_at IS NULL`. A token exchange marks the client used, and no notification can exist without a token, so a purged client has no app rows. `TestPurge_NeverTakesAClientThatIssuedAToken` pins it.

- [ ] **Step 1: Write the failing tests**

```go
// internal/authserver/invalidate_test.go, with a recording fake AppNotifications
func TestInvalidation_DeletesNotificationsBeforeTheApproval(t *testing.T) {
	// for each of: UninstallApp (global), UninstallApp (own app), DisconnectApp, DeleteApp, RefreshApp with changed permissions,
	// ClearAppURL, RevokeConnectedApp on an embedded grant, RevokeAllForUser, putBackGlobal via InstallApp by id, ApproveApp replacing an approval:
	// the fake recorded the expected (client, user or nil) call, and at the moment of the call the install row still existed
	// (the fake reads it through the repo inside the same ctx)
}
func TestInvalidation_RollsBackWhenTheDeleteFails(t *testing.T) {
	// the fake returns an error from DeleteForClient during UninstallApp: the error is returned,
	// the install is still approved and the grant unrevoked
}
func TestRefreshWithoutAPermissionChange_DeletesNothing(t *testing.T)
func TestPurge_NeverTakesAClientThatIssuedAToken(t *testing.T) {
	// a user-installed app, one code exchange, then both purges with a cutoff in the future: the client is still there
}

// internal/server (real wiring, SQLite): one row per entry point, through the API
func TestAppNotifications_GoWithTheApproval(t *testing.T) {
	// seed an approved notifying install, one app row with a pending delivery, and one low-balance row with a delivery;
	// after each of: POST uninstall-app, POST revoke-connected-app, POST reset-password (reclaim), POST the user's deactivation route:
	// no app row and no delivery of it remain; the low-balance row and its delivery remain
}

// internal/cli/app_commands_test.go (real container)
func TestAppCommands_RemoveNotifications(t *testing.T) {
	// app:disconnect <id> <email>, app:delete <id>, app:update <id> --no-app-url, app:update <id> --refresh with a changed manifest,
	// user:deactivate, user:change-password: each leaves no app row of the affected (client, user) and no orphan delivery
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

### Task 7: The two switches, their route, and the app list's new fields [security]

**Files:**
- Create: `internal/authserver/notify_switches.go`, `internal/authserver/notify_switches_test.go`
- Modify: `internal/model/app_dto.go`, `internal/authserver/install.go` (`ListUserApps`, `appView`), `internal/authserver/api/routes.go` and the handler file beside `SetAppOrder`'s
- Modify: `internal/web/middleware/appaccess.go` (`"POST /api/v1/authserver/set-app-notifications": denied`; `TestGuard_AppDenyCategories` already requires every `/api/v1/authserver/` route to be denied), `internal/web/middleware/auth.go` (`ReadonlyAllowedPaths` gains the path)
- Modify: `internal/test/fixture` (`fixture.AppNotification{ID, UserID, ClientID, ApprovalID, Key, Text, Path, State, FirstSeenAt, ExpiresAt}` inserting one `kind = 'app'` row), `internal/test/apiparity/fixture_apps.go` (`SeedApprovedNotifyingApp`: Alerts approved by `owner` with the acknowledgement, an unrevoked `read` grant and its app token as Auth `appnotify`), `internal/test/apiparity/catalogue_apps.go`, goldens

**Interfaces:**
- Consumes: `Repository.SetNotifySwitches` (Task 2); the `AppNotifications` port (Task 6); `lockLiveSession`, `ShareLockClient`, `visibleApp`, `viewApp`; `Repository.ListUnrevokedGrants`.
- Produces: `func (s *Service) SetAppNotifySwitches(ctx context.Context, userID, tokenID vo.Id, req model.SetAppNotificationsRequest) (model.AppView, error)`; `AppView.NotificationSettings`, `AppView.HasNotifications`; `func (r SetAppNotificationsRequest) Validate() error`.

`SetAppNotifySwitches`, one transaction: `lockLiveSession(userID, tokenID)`; `ShareLockClient`; `visibleApp` (not found for an invisible or inert app); `SetNotifySwitches` (0 rows: `appNotApproved()`); with `send` false, `port.SkipPending(clientID, userID)`; with both false, `port.DeleteForClient(clientID, &userID)`; return `viewApp`.

`HasNotifications` for one app, all of: the install is approved and its stored snapshot has notifications; `NotifyDot`; the app is not inert; the user has an unrevoked grant for the client whose `ExpiresAt` is after now; the pair `{client, install.ApprovalID}` is in `port.Waiting(userID, now)`. One helper, `func (s *Service) appDots(ctx context.Context, userID vo.Id, apps []<the visible-app type>, now time.Time) (map[vo.Id]bool, error)`, computes it for `ListUserApps` and for `viewApp` alike (so the view returned by `approve-app`, `install-app`, `update-app` and `set-app-notifications`, which the SPA writes into its cache, carries the same dot the list would). It reads the grants and the waiting pairs once each, and only when at least one app passes the first three conditions. `NotificationSettings` is the install's switches, `{true, true}` when there is no install row.

- [ ] **Step 1: Write the failing tests**

```go
func TestSetAppNotifySwitches(t *testing.T) {
	// sets both absolutely and returns the view with them; a second call with other values overwrites both;
	// a personal token or an app token as tokenID -> 401 "Invalid access token";
	// an unapproved or uninstalled app -> authserver.app_not_approved; an unknown or foreign app -> authserver.app_not_found;
	// send false -> the fake port recorded SkipPending(client, user) and no delete;
	// send false, dot false -> SkipPending then DeleteForClient(client, &user);
	// send true -> neither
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
	//   the only grant is revoked / expired -> false
	//   the install is approved without the acknowledgement -> false
	//   viewApp (through SetAppNotifySwitches with dot on) answers the same value as ListUserApps for the same state
	//   user installs off and the app is user-installed (inert) -> the app is not listed at all
	//   no pair -> false, and for a user with no notifying app the port is never called
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/authserver/ -run 'SetAppNotif|NewApprovalStarts|HasNotifications'`
Expected: FAIL.

- [ ] **Step 3: Implement** the use case, the DTO fields, the handler (`endpoint.Handle`, token id from `middleware.TokenIDFromCtx`, swag block without a 402), the route, the classification and the readonly entry.

- [ ] **Step 4: Scenario and goldens.** Add `apps_notification_switches` (setup `SeedApprovedNotifyingApp`, plus one `fixture.AppNotification` of the current approval): `get-app-list` (owner: `hasNotifications` true), `set-app-notifications-dot-off`, `get-app-list-dot-off` (false), `set-app-notifications-both-off`, `set-app-notifications-on`, `get-app-list-after-both-off` (false: the row was deleted), `set-app-notifications-readonly` (Auth `readonly`, an app it has not approved: the 400 `app_not_approved`, which proves it was not answered 402), `err:set-app-notifications-app-token` (`appnotify`: 401), `err:set-app-notifications-pat` (`fullpat`: 401), `err:set-app-notifications-missing-dot`.

Run: `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ && git status --short internal/test/apiparity/testdata`
Expected: one new golden; `apps_lifecycle.golden`, `apps_launcher.golden` and `apps_notifications_consent.golden` change only by `"notificationSettings":{"send":true,"dot":true},"hasNotifications":false` added to each app view. Any other changed golden is a bug.

- [ ] **Step 5: Run**

Run: `go build ./... && go vet ./... && make swagger && go test ./internal/authserver/... ./internal/web/middleware/ ./internal/test/apiparity/ ./internal/test/archtest/`
Expected: PASS (the guards: every route classified, the readonly path is app-denied, the route has a scenario, the 402 documentation is exact).

- [ ] **Step 6: Commit**

```bash
git add internal docs
git commit -m "feat(authserver): set-app-notifications and the app list's notification settings and dot"
```

---

### Task 8: The app kind handler and its exact messages [security]

**Files:**
- Create: `internal/notification/kind_app.go`, `internal/notification/message_app.go`, `internal/notification/message_app_fixture_test.go`, `internal/notification/kind_app_test.go`
- Modify: `internal/notification/window.go` (`timeRange`), `internal/notification/usecase.go` (register `model.NotificationKindApp: appKind{s}` in `kinds`; `appBaseURL` from `AppBaseURL(deps.AppURL)` beside `inboxURL`), `internal/notification/fakes_test.go` (a fake `AppFacts`), `locales/*.json` (`notifications.app.title`, `notifications.app.open`)

**Interfaces:**
- Consumes: `kindHandler`, `preparing`, `sendMessage`, `skipDelivery`, `waitUntil`, `messageBounds`, `nextWindowCheck`, `recipientView`, `deliveryLifetime`, `CleanName`, `PushContent`, `encodePush`; `AppFacts.NotifyEligibility`; `UserFacts.IsActive`, `NotifySettings`, `Location`.
- Produces: `type appKind struct{ s *Service }`; `func (s *Service) timeRange(ctx context.Context, userID vo.Id, now time.Time) (recipientView, error)` (settings and location only: `from`, `to`, `loc`, `inbox`); the four rendering functions of Shared contracts.

Handler rules:
- `lifetime`: no `App` or no `ActivatedAt`: `ok` false; otherwise the earlier of `App.ExpiresAt` and `ActivatedAt + deliveryLifetime`.
- `snapshot`: returns `nil, nil` (nothing is projected).
- `prepare`, in order (the common checks already ran: row lock, dismissed, lifetime, destination): the user is not active: `skipDelivery("inactive")`; `NotifyEligibility` held: `waitUntil(now + appHoldRecheck)`; gone: `skipDelivery("app")`; its approval id differs from the row's: `skipDelivery("generation")`; Send off: `skipDelivery("send_off")`; outside the time range: `waitUntil(nextWindowCheck(view, now))`; `messageBounds` not sendable: `waitUntil(msg.Deadline)`; otherwise render (push for `model.ProviderWebPush`, text for everything else) and `sendMessage`. The Inbox switch is not read. With `s.apps == nil`: held.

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
	//   Send off                            -> skipped "send_off"
	//   user inactive                       -> skipped "inactive"
	//   outside the range                   -> pending, next attempt nextWindowCheck
	//   Inbox switch off                    -> sent all the same
	//   the row dismissed before the claim  -> skipped by the common check, the sender received nothing
	//   the row expired                     -> skipped by the common check
}
func TestAppKind_LowBalanceFixturesUnchanged(t *testing.T) // runs the existing fixture tests' entry point once more after registration
```

- [ ] **Step 3: Run to verify they fail**

Run: `go test ./internal/notification/ -run 'RenderApp|AppBaseURL|AppKind'`
Expected: FAIL.

- [ ] **Step 4: Implement** the handler, the rendering and the two locale rows (all 11 catalogues).

- [ ] **Step 5: Run**

Run: `go build ./... && go vet ./... && go test ./internal/notification/... ./internal/test/i18ntest/`
Expected: PASS, the existing `render_fixture_test.go` included, unedited.

- [ ] **Step 6: Commit**

```bash
git add internal locales
git commit -m "feat(notification): the app kind handler, with attributed plain-text and push messages"
```

---

### Task 9: Send and clear [security] PG

**Files:**
- Modify: `internal/notification/app.go`, `internal/notification/usecase.go` (`Deps.AppLimiter AttemptLimiter`), `internal/model/notification_dto.go`, `internal/model/app.go` (`HasAppInvisible`)
- Create: `internal/notification/app_test.go`, `internal/notification/api/app.go`, `internal/test/apiparity/catalogue_app_notifications.go`
- Modify: `internal/notification/api/routes.go`, `internal/web/middleware/auth.go` (the exception; `ReadonlyAllowedPaths`), `internal/web/middleware/appaccess.go` (`AppNotifySendPath`, `AppNotifyClearPath`, two `writes` rows), `internal/web/middleware/auth_scope_test.go`, `internal/shared/activity/activity.go` (`VerbSent = "sent"`, added to `verbs`), `locales/*.json` (`apps.activity.verb.sent`), `internal/server/server.go` (the limiter), `internal/test/apiparity/app_access_guard_test.go` and the readonly guard, `internal/server/app_notify_lock_pgsql_test.go`

**Interfaces:**
- Consumes: Task 4's repository methods; `AppFacts.LockForNotify`; `UserFacts.LockRow`; `createDeliveries`; `middleware.ClientIDFromCtx`, `TokenIDFromCtx`.
- Produces:

```go
func (s *Service) SendAppNotification(ctx context.Context, userID, clientID, tokenID vo.Id, req model.SendAppNotificationRequest) (model.AppEmptyResult, error)
func (s *Service) ClearAppNotification(ctx context.Context, userID, clientID, tokenID vo.Id, req model.ClearAppNotificationRequest) (model.AppEmptyResult, error)
func (r SendAppNotificationRequest) Validate() error
func (r ClearAppNotificationRequest) Validate() error
// middleware
const AppNotifySendPath = "/api/v1/notification/send-app-notification"
const AppNotifyClearPath = "/api/v1/notification/clear-app-notification"
```

The middleware exception, beside the launcher's: a token of scope `read` or `write` that belongs to an app (`isApp`) is admitted on `POST` of exactly these two paths; `ReadScopePaths` is not touched. Handlers are `endpoint.Handle`; a request with no client id in its context (a session, a personal token) answers `errs.NewUnauthorized("Invalid access token")` before the use case. The limiter in `server.go`:

```go
appNotifyLimiter := ratelimit.New(ratelimit.Config{
	Limits: map[string]int{appnotification.RateScopeAppNotifySend: 20, appnotification.RateScopeAppNotifyClear: 120},
	Window: time.Minute,
	Pinned: map[string]bool{appnotification.RateScopeAppNotifySend: true, appnotification.RateScopeAppNotifyClear: true},
}, clk)
```

(the fields the grant ceiling's limiter sets; the use case calls `Reserve(scope, userID+":"+clientID)` only).

`SendAppNotification`, in order:
1. `Reserve` (over the limit: the frozen 429).
2. `now := clock.Now().UTC()`; the expiry: absent, `now + 7 days`; given, it must be after `now` and not after `now + 30 days`, else the validation error.
3. One transaction: `users.LockRow(userID)`; `apps.LockForNotify(userID, clientID, tokenID)` (its error is returned as is).
4. `GetApp(userID, clientID, req.ID)`. Found and (`ExpiresAt <= now` or its approval id differs from the access's): `DeleteApp(id)`, continue as absent.
5. Found and dismissed: return. Found and active: `UpdateActiveApp(id, text, path, expiry, now)`, return (0 rows is not an error). No delivery is created.
6. Absent and both switches off: return.
7. `ids := ListActiveAppIDs`; while `len(ids) > AppNotificationsPerApp-1`, `DeleteApp` the first and drop it.
8. `InsertApp`: a new `vo.NewId()`, state active, `FirstSeenAt`, `ActivatedAt` and `UpdatedAt` all `now`, the access's approval id.
9. With Send on: `createDeliveries(ctx, n, now)`.

`ClearAppNotification`: steps 1 and 3, then `GetApp`; found (any state): `DeleteApp`; absent: nothing. Both return `model.AppEmptyResult{}`.

Activity: neither use case calls `activity.ReportCommitted`, so the recorded row carries the action (subject `notification`, verb `sent` or `removed`, kind write) and no resource: the notification's id, text and path never reach the log. Requests with a `read` app token are recorded like any other (attribution happens when the OAuth token resolves, before the scope gate). The SPA builds `apps.activity.verb.<verb>` at run time, so the new verb needs only its 11 translations; `internal/test/i18ntest/activity_keys_test.go` fails until they exist.

- [ ] **Step 1: Write the failing use case tests** (real repository on `dbtest.New(t)`, the fake `AppFacts` of Task 8, a fake limiter)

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
func TestSend_EvictsTheOldestBeyondTwenty(t *testing.T) {
	// 20 active rows with distinct first_seen_at, each with a delivery; one more send: 20 rows, the oldest and its delivery gone;
	// dismissed rows are not counted and never evicted
}
func TestSend_ReplacesAnExpiredOrForeignGenerationRow(t *testing.T) {
	// an expired row under the id (with a delivery): deleted, a new row id, new deliveries;
	// a row of another approval id: the same
}
func TestSend_Expiry(t *testing.T) {
	// "now + 30 days" accepted; one second more, now itself and a past time refused with field expiresAt
	// "Expiry must be in the future and at most 30 days ahead"; nothing stored
}
func TestSend_AccessRefusalStoresNothing(t *testing.T) {
	// the fake returns the 401, then the not-approved code: each is returned unchanged, no row, and the limiter was still charged once each
}
func TestSend_OverTheLimit(t *testing.T) {
	// the fake limiter refuses: the frozen 429, LockForNotify was never called
}
func TestClear(t *testing.T) {
	// removes an active row and its deliveries; removes a dismissed row (the id may be used again at once);
	// a missing id succeeds; another app's row with the same id is untouched; a 'sent' delivery's message is not recalled (nothing is sent)
}
func TestSendAppNotificationRequest_Validate(t *testing.T) {
	// one row per line of the validation table, plus: id of exactly 200 code points of "ä" passes, 201 fails;
	// id "a\x00b" and "a�b" fail; text "‮gnp.exe", "a​b", "a\nLow balance", "\t" fail with the control-character
	// or empty message; text of 200 astral code points passes; path "//evil.test", "https://x", "/a\\b", 201 bytes fail; path null passes
}
```

- [ ] **Step 2: Write the failing edge tests**

```go
// internal/web/middleware/auth_scope_test.go, new rows in the launcher's table, for each of the two paths:
//   read app token POST -> 200; write app token POST -> 200; read app token GET -> 401; mcp app token -> 401;
//   a read token with no app origin -> 401; a write app token with a foreign Origin header -> 401;
//   a readonly user's app token POST -> 200 (not 402)
// internal/web/middleware/activity_test.go:
//   a 200 on send records subject "notification", verb "sent"; on clear, verb "removed"; the event holds no body field

// internal/test/apiparity (guards)
//   TestGuard_ReadonlyAllowedPathsAreAppDenied: its named exception set is {AppLauncherPath, AppNotifySendPath, AppNotifyClearPath}
//   TestReadTokenWritesNothing: POST on both paths with the non-app read token -> the frozen 401

// internal/server (real wiring)
func TestAppNotify_IdempotencyKeyIsIgnored(t *testing.T) {
	// two sends with the same Idempotency-Key header and different text both answer 200 and the row holds the second text
}
func TestAppNotify_AnswersAreIdentical(t *testing.T) {
	// the response bytes of: stored, updated, dropped (both switches off), dismissed id, no destination, clear of a missing id
	// are all exactly {"success":true,"message":"","data":{}}
}
func TestAppNotify_RateLimitIsPerUserAndApp(t *testing.T) {
	// 20 sends pass and the 21st answers 429 inside one minute; a second grant of the same (user, app) shares the count;
	// another user of the same app and another app of the same user are not affected; 120 clears pass, the 121st answers 429
}

// internal/server/app_notify_lock_pgsql_test.go (enginecompare)
func TestSendWaitsForInvalidationThenIsRefused(t *testing.T) {
	// a second connection holds the client row FOR UPDATE (as invalidateApp does); the send blocks on it (pg_blocking_pids);
	// the holder deletes the approval and commits; the send returns the refusal and no app row exists
}
func TestSendAfterDismissalInFlightChangesNothing(t *testing.T) {
	// a second connection holds the user's row FOR UPDATE and dismisses the row; the send blocks; after the commit
	// the row is dismissed with its old text
}
func TestConcurrentSendsOfOneId_OneRow(t *testing.T) {
	// two sends of the same new id from two goroutines: both succeed, exactly one row, one set of deliveries
}
```

- [ ] **Step 3: Run to verify they fail**

Run: `go test ./internal/notification/ -run 'Send_|Clear|SendAppNotificationRequest' ; go test ./internal/web/middleware/ ; go test ./internal/server/ -run AppNotify_`
Expected: FAIL.

- [ ] **Step 4: Implement** validation, the use cases, the handlers (swag blocks: 200, 400, 401, 429; no 402), the routes, the exception, the classifications, the verb with its 11 translations, the limiter and its wiring.

- [ ] **Step 5: Scenario** `app_notifications_send` (setup `SeedApprovedNotifyingApp` and `SeedAppWriteTokens`): `send` (`appnotify`), `send-again` (same id, other text), `send-with-path`, `clear`, `clear-missing`, `err:send-session` (`owner`: 401), `err:send-read-token` (`read`: 401), `err:send-app-without-notifications` (`appwrite`: the 400 code), `err:send-blank-text`, `err:send-long-text`, `err:send-control-character`, `err:send-bad-path`, `err:send-bad-id`, `err:send-bad-expiry`, `err:clear-session`. No call sends an explicit valid `expiresAt`: the harness clock is the wall clock at start (`ClockTime`), so a fixed timestamp in a request body would age out of the 30-day rule.

Run: `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ && git status --short internal/test/apiparity/testdata`
Expected: one new golden and no changed one (the activity goldens change only if a scenario there lists verbs; if `apps_activity.golden` changes, the diff must be the new verb only).

- [ ] **Step 6: Run**

Run, as separate commands:
```bash
go build ./... && go vet ./... && make swagger
go test ./internal/notification/... ./internal/model/... ./internal/web/middleware/ ./internal/shared/activity/ ./internal/test/apiparity/ ./internal/test/i18ntest/ ./internal/test/archtest/
go test ./internal/server/ -run 'AppNotify|RateLimit'
```
and the PostgreSQL command twice: with `./internal/notification/ -run 'Send_|Clear'`, and with `./internal/server/ -run 'SendWaits|SendAfterDismissal|ConcurrentSends'`.
Expected: PASS.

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

One pass: read up to 100 candidates outside any transaction; none: done. Then one transaction: `lease.Fence(ctx)`; the candidates grouped by user, users in id order; for each user `users.LockRow`, then for each of its candidates `Get` again and delete (deliveries first) only when it still is an app row with `ExpiresAt <= now`. Repeat while a pass read exactly 100 candidates and deleted at least one. It runs on the loop's first iteration (the worker's start) and on every later one, whether or not any external provider is configured (`reconcileLoop` always runs).

- [ ] **Step 1: Write the failing tests**

```go
func TestSweep_DeletesExpiredRowsOfEveryState(t *testing.T) {
	// an expired active row with deliveries, an expired dismissed row, a live row, a low-balance row:
	// only the two expired app rows and their deliveries are gone
}
func TestSweep_RechecksUnderTheUserLock(t *testing.T) {
	// a candidate whose expiry was extended (a send of the same id) between the read and the transaction is kept:
	// drive it with the repository wrapper the existing sweep tests use to run a hook after the first read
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
func TestSweepAndSendOfTheSameId_NoDeadlock(t *testing.T) {
	// an expired row; the sweep and a send of its id run concurrently 50 times: neither errors,
	// and afterwards exactly one active unexpired row exists under the id
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/notification/ -run 'Sweep_|Worker_SweepsWithNoProvider'`
Expected: FAIL.

- [ ] **Step 3: Implement.**

- [ ] **Step 4: Run**

Run: `go build ./... && go vet ./... && go test ./internal/notification/...`, then the PostgreSQL command twice: with `./internal/notification/ -run Sweep`, and with `./internal/server/ -run SweepAndSend`.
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
- Modify: `internal/notification/list.go` (`Dismiss`), `internal/notification/api/app.go`, `internal/notification/api/routes.go`, the handler of `dismiss-notification`, `internal/model/notification_dto.go`
- Modify: `internal/web/middleware/appaccess.go` (`"GET /api/v1/notification/get-app-notification-list": denied`), `internal/test/apiparity/app_access_guard_test.go` (`TestGuard_AppDenyCategories`: `get-app-notification-list` joins the notification paths that must be denied), `internal/test/apiparity/catalogue_app_notifications.go`, `internal/server/app_notify_lock_pgsql_test.go`

**Interfaces:**
- Consumes: `ListActiveApp`, `AppFacts.NotifyingApps`, `AppFacts.LockForDismiss`, `UserFacts.PresenterIsLiveSession`, `NotifySettings`, `LockRow`; `reqctx.Language`.
- Produces: `func (s *Service) ListAppNotifications(ctx context.Context, userID, tokenID vo.Id) (*model.GetAppNotificationListResult, error)`; `Dismiss` changes to `func (s *Service) Dismiss(ctx context.Context, userID, tokenID vo.Id, req model.DismissNotificationRequest) (*struct{}, error)`.

`ListAppNotifications`: not a live session: the frozen 401. In one read snapshot: the Inbox switch off: the empty result; `NotifyingApps`; `ListActiveApp(userID, now)`; keep a row when its client is in the facts, the approval ids match and that app's Send is on. `Items` and `Apps` are non-nil even when empty.

`Dismiss`: read the row with `Get` outside a transaction. Missing, another user's, or a candidate: the existing not-found. Not an app row: the existing code path, unchanged. An app row: not a live session: the frozen 401; then one transaction: `users.LockRow(userID)`; the live session again; `apps.LockForDismiss(userID, clientID)` (not found: the existing not-found); `repo.LockRow(id)`; `Get` again (gone: not-found; already dismissed: success); `repo.Dismiss(id, now)`. Only the state and `updated_at` are written; deliveries are left to the dispatcher's common dismissed check.

- [ ] **Step 1: Write the failing tests**

```go
func TestListAppNotifications(t *testing.T) {
	// two apps, three rows: newest activation first then id; items carry id, appId, text, path ("" when none), expiresAt in datetime.Layout;
	// apps holds exactly the two apps with name, logo, icon;
	// omitted: a dismissed row, an expired row, a row of another approval id, rows of an app whose Send is off, rows of an app not in the facts;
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
func TestDismissAndClearOfTheSameRow_NoDeadlock(t *testing.T) {
	// 50 rounds of a concurrent dismissal and clear: neither errors with a deadlock; the row is gone at the end
}
```

- [ ] **Step 2: Run to verify they fail**

Run: `go test ./internal/notification/ -run 'ListAppNotifications|Dismiss_|GetNotificationList_Never'`
Expected: FAIL.

- [ ] **Step 3: Implement**, with the route, its swag block and its classification; the dismissal handler passes the token id.

- [ ] **Step 4: Scenario** `app_notifications_list` (setup `SeedApprovedNotifyingApp`): `send` (`appnotify`), `get-app-notification-list` (`owner`; capture `data.items.0.id`), `err:get-app-notification-list-app-token` (`appnotify`), `err:get-app-notification-list-pat` (`fullpat`), `get-notification-list-has-no-app-rows` (`owner`), `err:dismiss-app-row-pat` (`fullpat`), `dismiss-app-row` (`owner`), `get-app-notification-list-after-dismiss`, `send-dismissed-id` (`appnotify`), `get-app-notification-list-still-empty`, `get-app-list-no-dot` (`owner`). The goldens stay stable without new masking: `internal/test/apiparity/normalize.go` already replaces every UUIDv7 (the server-minted notification id) and every `YYYY-MM-DD HH:MM:SS` value (`expiresAt` reads `<datetime>`); the app id is a fixed fixture id.

Run: `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ && git status --short internal/test/apiparity/testdata`
Expected: one new golden, none changed.

- [ ] **Step 5: Run**

Run: `go build ./... && go vet ./... && make swagger && go test ./internal/notification/... ./internal/test/apiparity/ ./internal/test/archtest/ ./internal/web/middleware/`, then the PostgreSQL command twice: with `./internal/notification/ -run 'Dismiss|ListApp'`, and with `./internal/server/ -run 'DismissTakes|DismissAndClear'`.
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
- Modify: `web/src/features/apps/queries.ts`, `web/src/features/apps/session.ts`, `web/src/features/apps/persist.ts`
- Test: `web/src/features/apps/queries.test.tsx`, `web/src/features/apps/session.test.ts`, `web/src/features/apps/persist.test.ts`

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
export function useAppNotificationList(): UseQueryResult<AppNotificationListDto>
export function useSetAppNotifications(): AppMutationResult<AppDto, SetAppNotificationsDto>
export function useDismissAppNotification(): AppMutationResult<void, AppNotificationDto>

// lib/metrics.ts
APP_NOTIFICATION_SEND_CHANGE: 'appAppNotificationSendChanged',
APP_NOTIFICATION_DOT_CHANGE: 'appAppNotificationDotChanged',
APP_NOTIFICATION_DISMISS: 'appAppNotificationDismissed',
```

Rules:
- `useAppNotificationList`: enabled only when `appsAvailable()`; fetched through the same session fence `fetchAppsForSession` uses (a late answer of an ended session is dropped); `refetchInterval: APPS_REFETCH_MS`, `refetchOnWindowFocus: true`, `refetchOnReconnect: true`; a 404 answers `{ items: [], apps: {} }`; never persisted (`queryPersist.ts` excludes the key from dehydration, beside the existing exclusions).
- `useSetAppNotifications` (through `useAppMutation`): on success the returned app replaces the cached one (`updateCachedApps` + `withApp`), `queryKeys.appNotifications` is invalidated, and for each switch whose value differs from the cached app's before the call one event fires: `trackEvent(METRICS.APP_NOTIFICATION_SEND_CHANGE, { enabled })`, `trackEvent(METRICS.APP_NOTIFICATION_DOT_CHANGE, { enabled })`.
- `useDismissAppNotification`: calls `dismissNotification(item.id)`; on success removes the item from the cached list, invalidates `queryKeys.appNotifications` and `queryKeys.apps` (the dot), fires `trackEvent(METRICS.APP_NOTIFICATION_DISMISS)` with no property.
- The success handlers of `useAppApprove`, `useAppInstall`, `useAppUninstall` and `useAppUpdate` also invalidate `queryKeys.appNotifications`.
- `endAppsSession` cancels and removes `queryKeys.appNotifications` too.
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
// session.test.ts
test('ending the session removes the app notification list')
// persist.test.ts
test('a persisted app never has hasNotifications true')
// lib/queryPersist: the appNotifications key is not dehydrated (extend the existing exclusion test)
```

- [ ] **Step 2: Run to verify they fail**

Run: `cd web && pnpm exec vitest run src/features/apps/queries.test.tsx src/features/apps/session.test.ts src/features/apps/persist.test.ts src/lib`
Expected: FAIL.

- [ ] **Step 3: Implement.** Update every `AppDto` fixture in tests and `web/src/test/fixtures` with the two new fields (`{ send: true, dot: true }`, `false`).

- [ ] **Step 4: Run**

Run: `cd web && pnpm exec vitest run src/features/apps src/features/notifications src/features/inbox src/lib && pnpm exec tsc -b && pnpm lint`
Expected: PASS (`metrics-coverage.test.ts`: the three keys are fired; `offline-coverage.test.ts`: the two new write hooks are listed where the file lists the other app hooks, with the reason that their controls read `useOnline` in Tasks 14 and 16).

- [ ] **Step 5: Commit**

```bash
git add web
git commit -m "feat(web): app notification queries, switches mutation and session teardown"
```

---

### Task 13: The approval screen shows "Send you notifications" and acknowledges it [security]

**Files:**
- Modify: `web/src/features/apps/AppApproval.tsx`, `web/src/features/apps/ApproveAppPanel.tsx`, `web/src/features/apps/InstallByAddress.tsx`, `locales/*.json` (`apps.approval.notifications`)
- Test: `web/src/features/apps/AppApproval.test.tsx`, `ApproveAppPanel.test.tsx`, `InstallByAddress.test.tsx`

**Interfaces:**
- Consumes: `ApproveAppDto.notificationsAcknowledged`, `InstallAppDto.notificationsAcknowledged` (Task 12).
- Produces: `AppApproval` renders, right after the access sentence and only when its `notifications` prop is true, one more sentence with `data-testid="app-approval-notifications"` and the text `t('apps.approval.notifications')`, in the same style as the access sentence (no bold). `ApproveAppPanel` and `InstallByAddress` send `notificationsAcknowledged: true` exactly when that sentence was rendered for the permissions being approved, and omit the field otherwise.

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

### Task 14: The app's two switches and the Notifications page's apps list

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
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web locales
git commit -m "feat(web): per-app notification switches and the apps list on the Notifications page"
```

---

### Task 15: The dot on the launcher

**Files:**
- Modify: `web/src/features/apps/SidebarApps.tsx`, `locales/*.json` (`apps.sidebar.hasNotifications`)
- Test: `web/src/features/apps/SidebarApps.test.tsx`

**Interfaces:**
- Consumes: `AppDto.hasNotifications`, `useAppList`, `useOnline`.
- Produces: in `SidebarApps.tsx`, `function LauncherLogo(props: { app: AppDto; size: number; dot: boolean }): JSX.Element`, used by `RailLauncher`, `TileLauncher` and `RowLauncher` in place of their bare `AppLogo`.

`LauncherLogo` wraps `AppLogo` in a `relative inline-flex` span; with `dot` it adds the dot element (the exact classes of the update dot on the Settings entry of the sidebar: read them there and reuse them, `aria-hidden`), positioned on the logo's top right corner, and a `sr-only` span with `t('apps.sidebar.hasNotifications', { name: app.name })`. `dot` is `app.hasNotifications && online && query.isFetchedAfterMount`: never from a restored or offline list. No number, and the launcher order never changes.

- [ ] **Step 1: Write the failing tests**

```ts
test.each(['row', 'rail', 'tile'])('the %s launcher shows a dot with accessible text for an app with notifications')
test('no dot for an app without notifications')
test('no dot while offline, even when the cached app says it has notifications')
test('no dot before the list was fetched after mount')        // data only from setQueryData, the request still pending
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

### Task 16: The Inbox "Apps" section

**Files:**
- Create: `web/src/features/inbox/AppNotificationsSection.tsx`, `web/src/features/inbox/AppNotificationsSection.test.tsx`
- Modify: `web/src/features/inbox/useInbox.ts`, `web/src/features/inbox/InboxPage.tsx`, `web/src/lib/metrics.ts` (`APP_NOTIFICATION_OPEN: 'appAppNotificationOpened'`), `locales/*.json` (`inbox.sections.apps`, `inbox.apps.open`, `inbox.apps.dismiss`)
- Test: `web/src/features/inbox/useInbox.test.tsx`, `web/src/features/inbox/InboxPage.test.tsx`, `web/src/features/inbox/InboxButton.test.tsx`, `web/sw/sw.test.ts`

**Interfaces:**
- Consumes: `useAppNotificationList`, `useDismissAppNotification` (Task 12); `isValidAppPath`, `appSearchParams` (`features/apps/protocol.ts`); `RouterPage.APP`; `AppLogo`; `InboxSection`; `useOnline`.
- Produces: `Inbox` (the object `useInbox()` returns) gains `appNotifications: AppNotificationListDto`; its `count` adds `appNotifications.items.length`; `isLoaded` does not wait for this list (a failure or a 404 counts as empty, as the other optional lists do). `export function AppNotificationsSection(props: { list: AppNotificationListDto }): JSX.Element | null`.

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
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web locales
git commit -m "feat(web): an Apps section in the Inbox, counted in the badge"
```

---

### Task 17: Docs, the regression plan, CLAUDE.md, and the full check

**Files:**
- Modify: `docs/apps.md`, `docs/regression-test-plan.md`, `CLAUDE.md`
- No `docs/full.env.example` change (no variable is added).

- [ ] **Step 1: `docs/apps.md`.** In the manifest table replace the `notifications` row's "reserved" text with: `true` asks for the permission to send notifications; the user sees "Send you notifications" when approving; turning it on or off in a later manifest asks every user again. Add a section "Notifications" holding, in this order: the two requests with their bodies and the one answer (the JSON of Shared contracts); the token (the app's own, `read` or `write`); the rules for `id` (1 to 200 characters, compared exactly, no U+0000 or U+FFFD), `text` (plain, not blank, at most 200 characters, no control or format characters), `path` (an app path, at most 200 bytes), `expiresAt` (`YYYY-MM-DD HH:MM:SS` UTC, default 7 days, at most 30); the limits (20 sends and 120 clears per minute per user and app across grants, on top of the per-grant ceiling; 20 active notifications per user and app, the oldest dropped); the requirement of an approved install with the permission and the error `authserver.app_notifications_not_approved`; what a repeat of an id does (replaces text, path and expiry of a notification the user has not dismissed, delivers nothing again) and does not do (revive a dismissed one: it stays dismissed until its expiry passes or the app clears it); clear and reuse, with the warning that a late retry of a clear can remove a newer notification sent under the same id; that one notification goes to each of the user's connected destinations at most once, inside the user's hours, and is not delivered externally later than 24 hours after it was first sent; that there is no delivery receipt and the answer is the same whatever the user's settings, which are not disclosed; that Telegram may make a URL in the text clickable; and that uninstalling, revoking, a permission change, a password reset and deactivation remove the app's notifications.

- [ ] **Step 2: `docs/regression-test-plan.md`.** Add section "12f. Notifications from apps" with verifiable items (📱 on those that differ on a phone): the approval screen shows the notifications sentence only for an app that asks 📱; approving from an old tab leaves the app asking again; after the upgrade an app approved earlier asks again and keeps its data access until then; a notification appears in the Inbox Apps section with the app's logo and name, counted in the badge 📱; tapping opens the app at the path and does not dismiss 📱; Dismiss removes it and the app cannot bring the same id back; the launcher dot in the row, the rail and the phone tile 📱, gone after dismissal or clear, absent offline; Send off hides the app's entries and stops external copies, Dot off hides the dot, both off stores nothing; the Inbox switch off hides the section but not the dot or external copies; Telegram text starts with "App: <name>" and ends with the Econumo link; a push opens the app at the path 📱; nothing arrives outside the user's hours; uninstall, revoke in Connected apps, password reset and `user:deactivate` remove the notifications; a read-only user still receives, dismisses and switches; the Notifications page lists apps that may notify; the activity log shows "Notification: sent" and "Notification: removed" without the text. Update 12b's first item for the broadened introduction and 12c to 12e where they list what an app token is refused on (the two routes are now reachable).

- [ ] **Step 3: `CLAUDE.md`**, compact. In "Embedded apps": one bullet for notifications (manifest `notifications`, the acknowledgement rule, `notify_send`/`notify_dot`, the two app-token routes and their limits, cleanup before every approval change, the lock order user, client, deliveries, notifications, expiry by the leased worker). In "Low balance notifications" or beside it: the `notifications` table has two kinds and `get-notification-list` returns low balance only. In API conventions: the readonly allowlist gains `set-app-notifications`, `send-app-notification`, `clear-app-notification`. Route counts or lists that name notification or authserver routes are corrected.

- [ ] **Step 4: The whole light check**

Run:
```bash
export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1
go build ./... && go vet ./... && test -z "$(gofmt -l internal cmd)" && make swagger && git diff --exit-code docs/ internal/web/apidoc 2>/dev/null
go test ./internal/authserver/... ./internal/notification/... ./internal/model/... ./internal/web/middleware/ ./internal/cli/ ./internal/test/archtest/ ./internal/test/i18ntest/ ./internal/test/apiparity/ ./internal/infra/storage/migrations/
cd web && pnpm exec tsc -b && pnpm lint && pnpm exec vitest run src/features/apps src/features/inbox src/features/notifications src/lib sw
```
Expected: PASS; `git status --short internal/test/apiparity/testdata` is clean (no golden drifted since its task).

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
2. **Requests that fail validation are not charged to the rate limit.** They cost no database work; the per-grant ceiling still counts them. If "counted whatever the outcome" must include them, the two handlers become hand-written (charge before decoding) and nothing else changes.
3. **Both switches off deletes the user's stored notifications of that app** (Decision 4). The spec says a notification is "stored while either switch is on"; it does not say what happens to rows stored earlier. Keeping them would bring old notices back when a switch is turned on again.
4. **One refusal code for a send without the permission** (`authserver.app_notifications_not_approved`), rather than reusing `authserver.app_not_approved`, whose text speaks of opening the app.
5. **The Apps section is last in the Inbox** (Decision 12).
6. **No index for deletes by client alone** (Decision 11). If app rows grow large, add `(client_id) WHERE kind = 'app'` in a later migration.
7. **Held deliveries are re-read every 15 minutes** (Decision 10); the spec gives no interval.
8. **The dot reads the user's grants on each `get-app-list`** only when the user has an approved notifying app; the list is fetched once a minute per open tab.
9. **Not prototyped:** the send, clear, dismissal and sweep transactions and their PostgreSQL race tests; the frontend. Prototyped in a throwaway copy (`/tmp/pr5-scratch`, from `git archive HEAD`): the migration with its seeded test on SQLite and PostgreSQL (both pass, with the whole `migrations` package on SQLite), every query of Shared contracts through `sqlc generate` on both engines followed by `go build ./...`, and the U+0000 behaviour of both engines.

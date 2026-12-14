# App permission list Implementation Plan (part 1 of 2: no AI)

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace an embedded app's `access` + `notifications` with one `permissions` list (`read`, `write`, `import`, `notifications`), bind permissions to the grant, and check them in one route table.

**Architecture:** A `model.PermissionSet` (canonical sorted string) is what a manifest asks, what an install stores as requested and granted, and what the auth middleware checks against one route table. Embedded-flow codes, grants and tokens carry scope `app` and the approval id; the granted set is read from the install row on every request. Optional permissions (`notifications` now, `ai` in part 2) are granted per user and can be changed without a new approval.

**Tech Stack:** Go (stdlib, sqlc, SQLite + PostgreSQL), React 19 + TypeScript + vitest.

**Spec:** `docs/superpowers/specs/2026-12-13-app-permissions-and-ai-design.md`. Part 2 (the `ai` permission and the two AI routes) has its own plan; this plan must leave `ai` an UNKNOWN name (a manifest listing it is invalid).

## Global Constraints

- Read `docs/internals/embedded-apps.md`, `mcp-oauth-server.md`, `database.md`, `testing.md` before starting.
- Released and frozen: redirect-flow scopes `mcp` and `read` (the nine GETs), a missing or unknown scope grants `mcp`, `mcp read` grants `mcp`; the 401 texts; the envelope; validation strings.
- Lock order: user, client (share; exclusive for invalidation), deliveries, notifications.
- Migrations: never edit `20261216..18` (they are on `main`, production follows edge). New versions `20261220000000` and `20261221000000`, same set for both engines; a changed SQLite CHECK is a table rebuild. SQLite datetimes are bare `Y-m-d H:i:s` UTC. `.sql` files ASCII only, no `;` alone on a line.
- Queries: edit `internal/infra/storage/sqlc/query/{sqlite,pgsql}/*.sql`, run `sqlc generate`; repos keep the engine-adapter pattern.
- Go toolchain: `/usr/local/go/bin/go` with `GOTOOLCHAIN` as the repo pins it. Tests open databases through `internal/test/dbtest`.
- Goldens: `UPDATE_GOLDEN=1 go test ./internal/test/{apiparity,mcpparity}/`, then read the diff; never hand-edit.
- Every catalogue in `locales/` carries every key; check each language's register before writing.
- Comments: only non-obvious why. Logging: ids only.
- Locally run only the unit tests of the packages a task touches plus `go build ./... && go vet ./...`; full suites, PostgreSQL and enginecompare run in CI.
- Commit after every task; push after every task (the machine can restart).

## Review Focus

1. A manifest with an unknown name, a repeat, no `read`, or only the old `access` field is invalid at preview, install and refresh; a failed refresh keeps the stored copy (Task 3 tests).
2. A stale tab approving or changing permissions with a requested set that no longer equals the manifest's gets `authserver.manifest_changed` and writes nothing (Tasks 3 and 5).
3. A token or refresh token of a grant whose approval was replaced or reset stops working at once: 401 on the API, `invalid_grant` on refresh (Task 4).
4. A redirect-flow grant of an embeddable client, a session and a full personal token all get the frozen 401 on `set-app-launcher` and the two notification routes (Task 4).
5. A read-only (lapsed) user: an app token's `POST` to a `write`/`import` route answers 402, `set-app-launcher` and `set-app-permissions` still work (Tasks 2 and 5).

---

### Task 1: Permission vocabulary

**Files:**
- Create: `internal/model/permission.go`, `internal/model/permission_test.go`

**Interfaces — Produces:**

```go
type Permission string
const (
    PermissionRead          Permission = "read"
    PermissionWrite         Permission = "write"
    PermissionImport        Permission = "import"
    PermissionNotifications Permission = "notifications"
)
// AppPermissionNames is every known name, in display order.
var AppPermissionNames = []Permission{PermissionRead, PermissionWrite, PermissionImport, PermissionNotifications}
func (p Permission) Optional() bool            // true only for notifications
// PermissionSet is canonical: known names, sorted, space-joined; "" is empty. Comparable with ==.
type PermissionSet string
func NewPermissionSet(names ...Permission) PermissionSet   // sorts, dedups; panics on an unknown name
func ParsePermissionSet(stored string) (PermissionSet, error) // a stored column; errors unless already canonical
func ParseRequestedPermissions(names []string) (PermissionSet, error) // manifest and request lists
func (s PermissionSet) Has(p Permission) bool
func (s PermissionSet) List() []Permission      // AppPermissionNames order
func (s PermissionSet) Names() []string         // same order; never nil
func (s PermissionSet) Required() PermissionSet // without optional names
func (s PermissionSet) Optional() PermissionSet
func (s PermissionSet) Contains(o PermissionSet) bool
func (s PermissionSet) With(p ...Permission) PermissionSet
func (s PermissionSet) Without(p ...Permission) PermissionSet
```

- [ ] **Step 1: Failing tests** in `permission_test.go`: `TestParseRequestedPermissions` (table: `["read"]` ok; `["write","read"]` gives `"read write"`; `[]`, `nil`, `["write"]` (no read), `["read","read"]`, `["read","ai"]`, `["read","Read"]`, `["read",""]` all error), `TestPermissionSet_Canonical` (`NewPermissionSet(write, read) == NewPermissionSet(read, write)`; `ParsePermissionSet("write read")` errors; `ParsePermissionSet("")` is empty, no error), `TestPermissionSet_RequiredOptional` (`"notifications read write"`: Required `"read write"`, Optional `"notifications"`), `TestPermissionSet_ListOrder` (List of `"import notifications read write"` is read, write, import, notifications).
- [ ] **Step 2:** `go test ./internal/model/ -run 'Permission'` fails (undefined).
- [ ] **Step 3:** Implement. `ParseRequestedPermissions` requires a non-empty list of known names, no repeats, `read` present.
- [ ] **Step 4:** Tests pass. **Step 5:** Commit `feat(model): app permission vocabulary`.

### Task 2: One route table (behaviour unchanged)

Pure refactor: the same requests are admitted and refused as before; apiparity goldens must not change.

**Files:**
- Modify: `internal/web/middleware/appaccess.go`, `auth.go`, `activity.go`
- Modify tests: `internal/web/middleware/*_test.go`, `internal/test/apiparity/app_access_guard_test.go`, `guard_test.go`, `guard_readonly_test.go`, `read_scope_writes_test.go`, `internal/test/mcpparity/actions_test.go`

**Interfaces — Produces:**

```go
// AppRoute (the name and the map name AppAccessRoutes stay)
type AppRoute struct {
    Permission   model.Permission // what an app grant needs; "" = no app token
    AppOnly      bool             // launcher and the notification routes: any app grant, nothing else
    RedirectRead bool             // one of the frozen nine GETs of a redirect-flow read token
    LapsedOK     bool             // POST allowed for a read-only account
    Subject activity.Subject; Verb activity.Verb; Kind activity.Kind
}
func (r AppRoute) AppReachable() bool // Permission != "" || AppOnly
```

- `AppAccess`, `AppAllowed`, `AppDenied`, `ReadScopePaths` and `ReadonlyAllowedPaths` are deleted. Constructors: `reads(s)` sets `PermissionRead`; `writes(s, v)` sets `PermissionWrite`; new `imports(s, v)` sets `PermissionImport` for exactly `POST transaction/import-transaction-list`, `import/import-queued-event`, `import/retry-event`, `import/reimport-link`; `redirectRead(r)` marks the nine; `lapsedOK(r)` marks every former `ReadonlyAllowedPaths` entry; the launcher is `AppOnly` with the launcher's current action; the two notification routes are `AppOnly` and keep their `writes(...)` action (their handlers check the permission). The long `ReadonlyAllowedPaths` comment moves above `lapsedOK`.
- `auth.go` admission in this task, by today's scopes: `read` on `GET` with `RedirectRead`; app token (`AppOrigin != ""`) with scope `read` or `write` on `AppOnly` `POST`; app token with scope `write` on a route whose `Permission` is `read`, `write` or `import`. The 402 rule reads `LapsedOK`.

- [ ] **Step 1:** Rewrite the guards first (they fail to compile): `TestGuard_RedirectReadRoutesAreRegisteredGETs` (exactly nine, each `GET`, each `PermissionRead`), `TestGuard_LapsedOKRoutesArePOSTs` (each a registered `POST`; none `AppReachable` except the launcher and the two notification routes), `TestGuard_AppReachableCount` (46), `TestGuard_ImportRoutes` (exactly the four above carry `PermissionImport`), and keep the deny-category, action-completeness and stale-route guards on the new fields. `preview-rule` and every route denied today stay with `Permission == ""`.
- [ ] **Step 2:** Refactor table and middleware.
- [ ] **Step 3:** `go test ./internal/web/middleware/ ./internal/test/apiparity/ ./internal/test/mcpparity/` passes with NO golden change (`git status` shows none under `testdata/golden`).
- [ ] **Step 4:** Commit `refactor(middleware): one route table for app, redirect-read and lapsed rules`.

### Task 3: Manifest `permissions`, requested and granted sets

**Files:**
- Create: `internal/infra/storage/migrations/{sqlite,pgsql}/20261220000000.sql`, `internal/infra/storage/migrations/migration_20261220_test.go`
- Modify: `internal/model/app.go`, `app_dto.go`; `internal/infra/storage/sqlc/query/{sqlite,pgsql}/oauth_server.sql` (+ generated); `internal/authserver/repo/{repo,sqlite,pgsql}.go`; `internal/authserver/{install,appcode,preinstall,manifest,notify,notify_switches,apps,usecase}.go`; `internal/authserver/api/apps.go` (swagger text); `internal/cli/app_commands.go`; `internal/infra/storage/sqliteimport` if it names the columns; fixtures `internal/test/fixture/entities.go`, `internal/test/apiparity/{fixture_apps,catalogue_apps,catalogue_app_notifications}.go`, `internal/test/wipetest/fixture.go`; the tests of all of these; goldens.

**Interfaces — Produces:**

```go
// model/app.go
type AppManifest struct { ...; Permissions []Permission `json:"permissions"`; ... } // Access, Notifications removed
func (m AppManifest) Asks(origin string) AppPermissions   // replaces Permissions(origin)
type AppPermissions struct { Origin string; Requested PermissionSet } // comparable
type AppPreinstall struct { Origin string; Requested, Granted PermissionSet; At time.Time }
func (p *AppPreinstall) Covers(want AppPermissions) bool  // same origin and Requested
type OAuthAppInstall struct { ...; Approved *AppPermissions; Granted PermissionSet; ApprovedByOperator bool; ... } // OperatorNotificationsRequested removed
// Covers: approved, *Approved == p, Granted.Contains(p.Requested.Required()), p.Requested.Contains(Granted)
func (i *OAuthAppInstall) Covers(p AppPermissions) bool
func (i *OAuthAppInstall) IsApprovedFor(p AppPermissions) bool // deleted; callers use Covers
// model/app_dto.go (JSON)
AppView / AppPreviewResult: "permissions": []string (requested); AppView also "granted": []string; "access", "notifications", "notificationsGranted" removed; "approvedByOperator" stays
InstallAppRequest (by url) and ApproveAppRequest: "permissions": []string (what the screen showed), "grant": []string (the optional names the user switched on); "access", "notifications", "notificationsAcknowledged" removed
// authserver
func (s *Service) PreinstallApp(ctx context.Context, id vo.Id, grant []model.Permission) (model.AppPreinstall, error)
var ErrPreinstallPermissionNotRequested // replaces ErrPreinstallNotificationsNotRequested; wraps the name
func legacyScope(granted model.PermissionSet) model.TokenScope // write if it has write or import, else read; DELETED in Task 4
```

Decisions:
- Manifest validation: `ParseRequestedPermissions(m.Permissions)`; any failure is `invalid("permissions")`. Unknown JSON fields are still dropped, so an old manifest (only `access`) fails for the missing list.
- A request's `permissions` must parse and equal the manifest's requested set, else `authserver.manifest_changed`; `grant` must hold only optional names that are requested, else the frozen choice validation error on `grant`. Granted = requested.Required() + grant.
- Approval is idempotent on (requested, granted) equal to the stored row; otherwise it drops the app's notifications for the user and stores a NEW approval id (as today). Granting `notifications` stores `notify_send_since`.
- `notifyApproved(in)` reads `in.Granted.Has(PermissionNotifications)`.
- Operator approval: `PreinstallApp` refuses a `grant` name that is not optional or not requested; the materialized install has `Granted = preinstall.Granted`, `ApprovedByOperator = true`.
- `issue-app-code` stores `Scope: legacyScope(in.Granted)` (until Task 4).
- CLI: `app:list` header `PERMISSIONS` replaces `ACCESS` (space-joined names); `app:show` prints `Permissions: ...`; `app:preinstall <id> [--notifications] | --off` keeps its flags, maps `--notifications` to `grant`, prints `Installed for everyone: <origin>, permissions <names>, granted <names>.`; `preinstallNotifications` stays (allowed / withheld / not asked).

Migration `20261220000000` (both engines, same result):
- `oauth_app_installs`: `approved_access`, `approved_notifications`, `operator_notifications_requested` are replaced by `requested_permissions TEXT DEFAULT NULL` and `granted_permissions TEXT DEFAULT NULL`. Every `approved` row becomes `consent_required` with the approval fields cleared (`launcher_text` '' too); `uninstalled` and `consent_required` rows are kept. CHECKs, both sides spelled out: approved needs origin, both sets non-NULL and non-empty, approval id and time; the other states need them NULL and `approved_by_operator = false`. The notifying CHECK becomes `state <> 'approved' OR granted_permissions NOT LIKE '%notifications%' OR notify_send_since IS NOT NULL`. The index is recreated. Before the reset: delete the delivery rows of `notifications` rows with `kind = 'app'`, then those rows (the composite FK to installs must still hold after the rebuild).
- `oauth_apps`: `preinstall_access`, `preinstall_notifications_requested`, `preinstall_notifications_granted` are replaced by `preinstall_requested TEXT DEFAULT NULL`, `preinstall_granted TEXT DEFAULT NULL`; every preinstall is cleared. `manifest` is rewritten with the engine's JSON functions: `permissions` = `["read","write","import"]` for `access: write`, `["read"]` otherwise, plus `"notifications"` when `notifications` was true; `access` and `notifications` removed.
- Every unrevoked grant of a client with an `app_origin` is revoked, its access tokens revoked, its outstanding codes deleted.

- [ ] **Step 1: Migration test** `TestMigration20261220_ResetsApprovalsAndRewritesManifests`, in the style of `migration_20261216_test.go`: seed at `20261218` one approved install (write, notifications), one uninstalled, a preinstalled app with manifest `{"version":1,"name":"N","access":"write","page":"/","notifications":true}`, a live grant, token and code, and an app notification with a delivery; migrate; assert the approved row is `consent_required` with NULL sets, the uninstalled row is unchanged, the preinstall is cleared, `model.ParseAppManifest(stored)` succeeds with permissions `read, write, import, notifications`, the grant and token have `revoked_at`, the code and the notification are gone. Run on both engines in CI (`DBTEST_ENGINE=pgsql` with `-tags enginecompare`).
- [ ] **Step 2: Model tests** in `internal/model/app_test.go`: manifest parsing (Review Focus 1 table), `TestInstallCovers` (requested `notifications read write`: granted `read write` covers; granted `notifications read write` covers; granted `read` does not; a different requested set does not; granted with an unrequested name does not), `TestPreinstallCovers`.
- [ ] **Step 3: Service tests** in `internal/authserver`: approve with `grant: []` stores no notifications and a later approve with `grant: ["notifications"]` mints a new approval id; approve with a stale `permissions` list answers `manifest_changed` and writes nothing; `grant: ["write"]` is a validation error; a preinstalled app opens for a user with no row and stores `Granted` from the operator; a manifest refresh that only adds `notifications` invalidates (approval gone, grants revoked).
- [ ] **Step 4:** Write the migrations, queries (`sqlc generate`), repo, model and services until the above and the existing suites compile and pass; update fixtures to the new columns and JSON.
- [ ] **Step 5:** Regenerate apiparity goldens; the diff must show only `access`/`notifications`/`notificationsGranted` replaced by `permissions`/`granted` in app views and the new request bodies. `make swagger`.
- [ ] **Step 6:** `go build ./... && go vet ./... && go test ./internal/model/ ./internal/authserver/... ./internal/cli/ ./internal/infra/storage/... ./internal/test/apiparity/ ./internal/test/wipetest/`. Commit `feat(apps): manifest permissions list, requested and granted sets`.

### Task 4: Scope `app`, grant binding, enforcement by permission

**Files:**
- Create: `internal/infra/storage/migrations/{sqlite,pgsql}/20261221000000.sql`, `migration_20261221_test.go`
- Modify: `internal/model/{token,authserver}.go`; `internal/user/repo/accesstoken.go`; `internal/authserver/{appcode,token,authorize,appgrant,notify,launcher}.go` and repo + queries (`GetGrantApp`, `InsertGrant`); `internal/server/{glue_readscope,glue_timezone}.go`; `internal/web/middleware/auth.go`; apiparity fixtures (`SeedAppWriteTokens` etc.), `harness.go` auth names, catalogue; `internal/test/audittest`; their tests; goldens.

**Interfaces — Produces:**

```go
const TokenScopeApp TokenScope = "app"       // TokenScopeWrite is deleted
type OAuthGrant struct { ...; ApprovalID *vo.Id }   // set iff Scope == TokenScopeApp
type GrantApp struct { ...; Scope TokenScope; Current bool; Granted PermissionSet }
// Current: the grant is an app grant, the install is approved and its approval_id equals the grant's.
type Principal struct { ...; Permissions PermissionSet } // "" unless an admitted app grant
```

Decisions:
- Migration `20261221000000`: `oauth_grants` gains `approval_id TEXT DEFAULT NULL` with CHECK `(approval_id IS NULL AND scope IN ('mcp','read')) OR (approval_id IS NOT NULL AND scope = 'app')`; the codes CHECK becomes the same pair (SQLite: rebuild `oauth_authorization_codes`; PostgreSQL: drop and add `oauth_authorization_codes_approval_scope_check`). Before it: delete codes with an approval id; revoke unrevoked grants and tokens with scope `write`, and those with scope `read` whose client has an `app_origin` (Task 3 already revoked them; this is the fence for rows minted between the two versions). If `access_tokens.scope` carries a CHECK, it takes `app`.
- `issue-app-code` stores `Scope: TokenScopeApp`; the exchange copies the code's approval id to the grant; `tokenResponse` answers `scope: "app"`. `legacyScope` is deleted. `InsertOAuthIfGeneration` accepts `mcp`, `read`, `app`.
- Redirect flow: `grantedScope` is unchanged for `mcp`, `read`, missing and unknown names, but a request whose scope fields include `write`, `import`, `notifications` or `app` is refused with OAuth error `invalid_scope` (redirected like the other authorization errors; shown by `get-authorization-request` the way an invalid request is today).
- Gate (`glue_readscope.go`): the OAuth-disabled refusal covers `mcp`, `read`, `app`. For a grant token it loads `GrantApp`; a token with scope `app` whose `GrantApp.Current` is false gets the frozen 401; otherwise `p.Permissions = GrantApp.Granted`. `glue_timezone.go` skips `read` and `app`.
- Middleware: `isApp := p.Scope == model.TokenScopeApp`. Admit: `full` on any route that is not `AppOnly`; `ingest`, `mcp` as today; `read` on `GET` with `RedirectRead`; `app` on `AppOnly` routes and on routes whose `Permission` is in `p.Permissions`. The Origin check applies whenever `p.AppOrigin != ""` (redirect grants of an embeddable client included, as today).
- Refresh (`token.go`): for a grant with an approval id, inside the transaction after the user lock take the client share lock and require the install approved with the same approval id, else `invalid_grant` (no rotation).
- `LockForNotify` and the launcher keep their own grant checks and additionally require `g.ApprovalID` current (they already run under the locks).

- [ ] **Step 1: Tests first.** Middleware table test `TestAuth_AppPermissionAdmission`: granted `read` reaches `GET budget/get-budget` and `GET connection/get-connection-list` (200) and is 401 on `POST transaction/create-transaction` and on the CSV import; `read write` reaches the transaction write, 401 on the import; `import read` reaches the import, 401 on the transaction write; every set reaches the launcher and the notification routes; a session, a full personal token, an `mcp` token and a redirect `read` token of the same embeddable client are 401 on those three (Review Focus 4). Gate test: grant approval id differs from the install's gives 401; install `consent_required` gives 401. Token test `TestRefresh_RefusesReplacedApproval` (Review Focus 3). Authorize test: `scope=write` and `scope=mcp import` give `invalid_scope`; `scope=`, `scope=foo`, `scope=mcp read` still grant `mcp`. Timezone test: an `app` token with `X-Timezone` writes nothing. Lapsed test (Review Focus 5): app token `POST create-comment` is 402, launcher 200.
- [ ] **Step 2:** Migration test `TestMigration20261221_BindsGrantsToApprovals` (a `mcp` and a redirect `read` grant survive unrevoked with NULL approval id; a `write` grant is revoked; inserting a code with an approval id and scope `read` now fails).
- [ ] **Step 3:** Implement. Rename the apiparity auth name `appwrite` to `app` (granted `read write import`), add `appread` (granted `read`), keep `appnotify`.
- [ ] **Step 4:** Regenerate goldens. Expected diff: `"scope":"app"` in app token answers; `app_write_scope` shows the same admissions as before for the full set; a new catalogue case `app_read_scope` (the `appread` token: 200 on a budget read and the connection list, 401 on a transaction write). Nothing in `read_scope`, `authserver_consent`, `oauth_flows` changes except the `invalid_scope` cases you add.
- [ ] **Step 5:** `go build ./... && go vet ./... && go test ./internal/web/middleware/ ./internal/server/ ./internal/authserver/... ./internal/user/... ./internal/test/apiparity/ ./internal/test/audittest/ ./internal/test/mcpparity/`. Commit `feat(apps): scope app, grants bound to the approval, admission by permission`.

### Task 5: Changing optional permissions (`apps/set-app-permissions`)

**Files:**
- Create: `internal/authserver/permissions.go`, `permissions_test.go`
- Modify: `internal/model/app_dto.go`, `internal/authserver/api/{apps,routes}.go`, repo + queries, `internal/web/middleware/appaccess.go` (classify: no app token, `LapsedOK`), apiparity catalogue (`apps_permissions`), goldens, swagger.

**Interfaces — Produces:**

```go
type SetAppPermissionsRequest struct { ID string `json:"id"`; Permissions []string `json:"permissions"`; Grant []string `json:"grant"` }
func (s *Service) SetAppPermissions(ctx context.Context, userID, tokenID vo.Id, req model.SetAppPermissionsRequest) (model.AppView, error)
// repo: updates granted_permissions of an approved install whose approval_id is unchanged; since is stored only when notifications are added
SetGrantedPermissions(ctx context.Context, userID, clientID, approvalID vo.Id, granted model.PermissionSet, notifySince *time.Time, now time.Time) (int64, error)
```

Decisions: `POST /api/v1/apps/set-app-permissions`, live session only (`appRoute`), allowed for a read-only account, `messageCode` on coded refusals like the other session app routes. Under the user lock then the client share lock: load the visible app (not excluded); materialize an operator approval when the user has no row; require `in.Covers(manifest.Asks(origin))` else `app_not_approved`; `permissions` must equal the manifest's requested set else `manifest_changed`; `grant` only optional requested names else the choice validation error; new granted = `Required() + grant`. No change is a no-op. Removing `notifications` runs `dropAppNotifications` for the user first (deliveries, then notifications); adding it sets `notify_send`, `notify_dot` on and `notify_send_since` to the next whole second. The approval id is NOT changed and nothing is invalidated. Answers the app view.

- [ ] **Step 1: Tests:** grant then withdraw `notifications` keeps the approval id and the app's token keeps working; withdrawing deletes the app's stored notifications; granting again sets a later `notify_send_since`; stale `permissions` gives `manifest_changed` (Review Focus 2); `grant: ["read"]` is a validation error; a personal token and an app token get what the other session app routes give them; a read-only user succeeds (Review Focus 5); an operator-approved app with no row is materialized then changed.
- [ ] **Step 2:** Implement; classify the route; add the apiparity case; regenerate goldens; `make swagger`.
- [ ] **Step 3:** `go test ./internal/authserver/... ./internal/test/apiparity/`. Commit `feat(apps): set-app-permissions for optional permissions`.

### Task 6: Catalogue strings

**Files:** `locales/*.json` (all 11).

New keys (English; translate each in its catalogue's register):

| Key | English |
| --- | --- |
| `apps.permission.read` | Read your data |
| `apps.permission.readHint` | It will see your accounts, transactions, budgets, plans, reports, categories, tags, payees, labels, debts, recurring payments, import history and who you share accounts with. It can't change anything. |
| `apps.permission.write` | Add and change transactions |
| `apps.permission.writeHint` | It will be able to add, change and delete transactions and comment on budgets. It can't edit your accounts, categories or budgets, or change your settings. |
| `apps.permission.import` | Import data |
| `apps.permission.importHint` | It will be able to import files and bank transactions. An import can add accounts, categories, payees, tags and labels. |
| `apps.permission.notifications` | Send you notifications |
| `apps.permission.optional` | Optional |
| `apps.permission.saveFailed` | Couldn't save. Try again. |

Removed: `apps.app.readAccess`, `apps.app.writeAccess`, `apps.app.notifyAccess`, `apps.approval.readAccess`, `apps.approval.writeAccess` (after Task 7 stops using them; do the removal in Task 7's commit). `apps.approval.readonly` stays.

- [ ] **Step 1:** Add the keys to all 11 catalogues. **Step 2:** `go test ./internal/test/i18ntest/`. **Step 3:** Commit `feat(i18n): app permission strings`.

### Task 7: SPA

**Files:** `web/src/api/dto/apps.ts`, `web/src/api/apps.ts`, `web/src/features/apps/{AppAccessList,AppApproval,ApproveAppPanel,InstallByAddress,AppSettingsDialog,AppFrameHost,useAppView,queries,protocol,AppsSettingsPage}.tsx|ts`, `web/src/features/notifications/NotificationsPage.tsx`, `web/src/features/authserver/ConnectedAppsPage.tsx`, `web/src/lib/metrics.ts`, and their tests.

**Interfaces — Produces:**

```ts
export type AppPermission = 'read' | 'write' | 'import' | 'notifications'
export const OPTIONAL_APP_PERMISSIONS: AppPermission[] = ['notifications']
// AppDto / AppPreviewDto: permissions: AppPermission[]; AppDto also granted: AppPermission[]
// InstallAppDto (by url), ApproveAppDto, SetAppPermissionsDto: { permissions: AppPermission[]; grant: AppPermission[] }
export function setAppPermissions(dto: SetAppPermissionsDto): Promise<AppDto>   // api/apps.ts
export function useSetAppPermissions()                                          // queries.ts
METRICS.APP_PERMISSIONS_SET                                                     // 'appAppPermissionsSet', props { permission, on, global }
InitPayload.permissions: AppPermission[]                                        // the granted names
```

Decisions:
- `AppAccessList({permissions, granted?, onToggle?})`: one row per requested permission in `read, write, import, notifications` order, title `apps.permission.<name>`, hint `<name>Hint` where one exists. An optional permission's row carries a switch: on the consent screen it is local state, OFF by default; in the settings popup it reflects `granted` and calls `setAppPermissions` (disabled offline through `useOnline`; failure shows `apps.permission.saveFailed` and reverts).
- Approve and install send `permissions` (as rendered) and `grant` (the optional switches that are on). The Allow arming key (`approvalIdentity`) covers the permission list.
- The settings popup shows the notification switches only while `granted` has `notifications`; the Notifications page filter uses the same.
- `appFrameKey` and `liveBinding` use the permission list and the granted list, so a change remounts the frame; `init` carries `permissions` = granted.
- Metrics props that carried `access` carry `permissions` (the requested names joined by a space).
- Read-only note on the approval screen shows when the list has `write` or `import`.

- [ ] **Step 1:** Update the test fixtures and write the new cases first: consent renders one row per permission with the optional switch off; Allow sends `grant: []` by default and `["notifications"]` after the switch; the popup switch calls `set-app-permissions` and fires `APP_PERMISSIONS_SET`; the switch is disabled offline; `init` contains `permissions`; a granted change remounts the frame.
- [ ] **Step 2:** Implement; remove the old keys from the catalogues (Task 6 note).
- [ ] **Step 3:** In `web/`: `pnpm vitest run src/features/apps src/api src/features/notifications src/features/authserver src/lib` and `pnpm oxlint`; `tsc --noEmit`. `go test ./internal/test/i18ntest/`.
- [ ] **Step 4:** Commit `feat(web): app permission list, optional permission switches`.

### Task 8: App standard, docs, regression plan

**Files:** `docs/apps.md`, `docs/apps/econumo-app.js`, `docs/apps/econumo-app.d.ts`, `web/src/features/apps/referenceClient.test.ts`, `docs/internals/{embedded-apps,mcp-oauth-server,authentication,audit-log,api}.md`, `CLAUDE.md` (the Audit log rule and the Authentication scopes line), `docs/regression-test-plan.md` (12a, 12c, 12d, 12f).

- `docs/apps.md`: the manifest example and field table (`permissions` replaces `access` and `notifications`; what each name reaches, the four import routes named; optional permissions), the `init` row (`permissions`), Tokens (`scope` is `app`; "What a token reaches" by permission; app routes take only an app's own token), Notifications (granted per user, switchable in the popup), Installing (`app:preinstall` wording).
- SDK: `readInit` accepts and returns `permissions` (an array of strings; absent reads as `[]`); the `.d.ts` adds `permissions: string[]` to `EconumoInit`.
- Regression plan: rewrite the affected items with verifiable outcomes; add items for an optional permission switched off at consent, switched in the popup, a read-only app seeing budgets, an import-only app.

- [ ] **Step 1:** SDK test first in `referenceClient.test.ts`: an `init` with `permissions: ['read']` is returned; one without it yields `[]`; a non-array is refused like the other malformed fields.
- [ ] **Step 2:** Edit SDK and docs. **Step 3:** `pnpm vitest run src/features/apps/referenceClient.test.ts`; `make go-lint`.
- [ ] **Step 4:** Commit `docs: app permission list in the app standard and internals`.

### After the tasks

- Whole-branch review, the `agent-review` skill, draft PR against `main` with @dmtrkzntsv, CI green (it runs PostgreSQL, enginecompare, the upgrade suite and the frontend suite), then mark ready.
- Follow-up in `econumo/skills` (`build-econumo-app`): the same manifest, `init` and token changes (CLAUDE.md "App standard" rule). Separate PR in that repository once this one is merged.

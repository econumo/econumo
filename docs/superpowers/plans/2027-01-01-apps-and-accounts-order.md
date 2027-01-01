# One order for apps and accounts: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Accounts and installed apps are rows of one user-ordered list inside the user's folders, moved by a long press in the sidebar.

**Architecture:** The `account` feature owns the order: a new `app_placements` table shares one per-user key space with `accounts_options`. `authserver` reaches it through an `AppPlacer` port wired in `internal/server`. The SPA merges the two fetched lists by sort key into one tree (`web/src/features/sidebar`) that the sidebar, the settings page and the phone's app menu use.

**Tech Stack:** Go, sqlc (SQLite + PostgreSQL), React 19, TanStack Query, dnd-kit, vitest.

**Spec:** `docs/superpowers/specs/2027-01-01-apps-and-accounts-order-design.md` (read it with this plan; it holds the reasons and the exact rules).

## Global Constraints

- Work in this worktree only. Commit after each task; do not push. Never use bare `git stash`.
- Go is not on PATH: `export PATH=$PATH:/usr/local/go/bin:$HOME/go/bin`. Run only the tests of the packages you touch; full suites run in CI.
- Both engines: every query exists in `query/sqlite` and `query/pgsql`; `.sql` files are ASCII only, and the `;` ends the last line of the query. Regenerate with `sqlc generate` (config `internal/infra/storage/sqlc/sqlc.yaml`).
- Never hand-edit a golden: `UPDATE_GOLDEN=1 go test ./internal/test/{apiparity,mcpparity}/`, then read the diff.
- Features never import features. Comments say why, never restate a name.
- Public repository: nothing personal, no session links, made-up data in tests.
- Commit messages end with `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`.

## Review Focus

1. An app is installed for a user who has never created an account or folder: the first account lands in "General", above "Apps", not inside "Apps" (Task 2, `TestCreateAccount_BlankFolder_AppsOnly`).
2. A database whose accounts have no order rows: dropping an app between two such accounts lands exactly there (Task 3, `TestMoveApp_BetweenKeylessAccounts`).
3. The apps request fails or is slow while accounts are loaded: the sidebar still shows every account (Task 7, `accounts show while the app list is missing`).
4. A finger scrolls a long phone list starting on a tile: it scrolls and neither lifts nor opens a row (Task 8, `a swipe is not a lift`).
5. Another device deletes the folder or the anchor while this tab drags: an error toast or an appended row, and the real order after the refetch, never a lost row (Task 3, `TestMoveApp_MissingAnchorAppends`; Task 8, `a refused move restores the order`).

---

### Task 1: Placement storage

**Files:**
- Create: `internal/infra/storage/migrations/{sqlite,pgsql}/20270102000000.sql`, `internal/account/repo/placement.go`
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/folders.sql`, generated code, `internal/model/account.go` (Folder), `internal/account/repository.go`, `internal/account/repo/folder.go`
- Test: `internal/account/repo/placement_test.go`

**Interfaces:**
- Produces, in `model`:
  - `Folder.IsApps bool` with `MarkApps()` and `UnmarkApps()`
  - `type AppPlacement struct { AppID vo.Id; FolderID *vo.Id; SortKey sortkey.Key }`
- Produces, in `account` (added to `FolderRepository`, implemented by `FolderRepo`, so `NewService` keeps its signature):

```go
type PlacementStore interface {
	PlacementsByUser(ctx context.Context, userID vo.Id) ([]model.AppPlacement, error)
	SavePlacement(ctx context.Context, userID vo.Id, p model.AppPlacement, now time.Time) error // upsert
	// SavePlacementKey writes the key alone, so a repair never touches the folder.
	SavePlacementKey(ctx context.Context, userID, appID vo.Id, key sortkey.Key, now time.Time) error
	MovePlacements(ctx context.Context, fromFolderID, toFolderID vo.Id, now time.Time) error
	// ClearAppsFolder takes the mark off every folder of the user.
	ClearAppsFolder(ctx context.Context, userID vo.Id) error
}
```

- [ ] **Step 1:** Migration, both engines. `app_placements(user_id, app_id, folder_id NULL, sort_key NOT NULL DEFAULT '', created_at, updated_at)`, primary key `(user_id, app_id)`, FKs `user_id -> users ON DELETE CASCADE`, `app_id -> oauth_clients ON DELETE CASCADE`, `folder_id -> folders ON DELETE SET NULL`, index on `folder_id`. Column types follow `oauth_app_installs` (pgsql `UUID`, `TIMESTAMP(0)`), `sort_key TEXT COLLATE "C"` on pgsql. `ALTER TABLE folders ADD COLUMN is_apps BOOLEAN NOT NULL DEFAULT false` (`DEFAULT '0'` on sqlite), then `CREATE UNIQUE INDEX uniq_folders_user_apps ON folders (user_id) WHERE is_apps` (sqlite: `WHERE is_apps = 1`).
- [ ] **Step 2:** Write failing repo tests on `dbtest.New(t)`: save then read a placement; saving again updates folder and key; deleting the folder leaves the row with a nil folder; deleting the client deletes the row; `MovePlacements`; `IsApps` survives `Save`/`ListByUser`; a second marked folder for one user is refused by the index, and accepted after `ClearAppsFolder`.
- [ ] **Step 3:** Run `go test ./internal/account/repo/`, expect a compile failure.
- [ ] **Step 4:** Add the queries (`is_apps` joins every `folders` select and the upsert, as the LAST column) and implement the store with the sqlite/pgsql adapters as in `folder.go`.
- [ ] **Step 5:** Run `go test ./internal/account/... ./internal/test/wipeguard/ ./internal/test/archtest/ ./internal/infra/storage/...`, expect PASS. Older command steps run today's code before this migration exists: confirm that none registered in `migrations/commands.go` reads `folders`.
- [ ] **Step 6:** Commit `feat(account): Store where each app stands in the folder list`.

### Task 2: One key space for accounts

**Files:**
- Create: `internal/account/order.go`, `internal/account/order_test.go`
- Modify: `internal/account/{move,create,access,folder_usecase,usecase}.go`, `internal/model/account_dto.go`
- Test: also `internal/account/api/first_account_folder_test.go`, goldens

**Interfaces:**
- Consumes: Task 1.
- Produces, in `internal/account/order.go`:

```go
// orderItems is the user's accounts and placed apps, sorted by key, then id.
func (s *Service) orderItems(ctx context.Context, userID vo.Id, accts []*model.Account) ([]orderItem, error)
// placeAfter repairs empty or repeated keys, then returns the key that puts
// movedID right after afterID ("" = front, unknown = end). movedID need not be listed:
// it drops movedID from items if present and calls sortkey.Place, not MoveWithin.
func (s *Service) placeAfter(ctx context.Context, userID vo.Id, movedID, afterID string, items []orderItem) (sortkey.Key, error)
// nextKey is past every key of the user, of either kind (replaces nextAccountKey).
func (s *Service) nextKey(ctx context.Context, userID vo.Id) (sortkey.Key, error)
```
  with `orderItem{ sortkey.Item; isApp bool }`. The repair runs `sortkey.Resequence` over the whole list when any key is empty or equals its predecessor, and saves each changed key through `SaveSortKey` or `SavePlacementKey` by kind, and in `items`, before placing.
- Produces on the wire: `model.AccountResult.SortKey string` (`json:"sortKey"`).

- [ ] **Step 1:** Failing service tests in `order_test.go`:
  - `TestMoveAccount_AfterAnApp`: order A, app, B; moving B after A then after the app gives `A, B, app` and `A, app, B` by key.
  - `TestMoveAccount_RepairsRepeatedKeys`: two accounts and an app share one key; moving a fourth row after the middle one lands between the middle one and the next, and the other three keep their id order and the app its folder.
  - `TestMoveAccount_DeletedFolder`: an unknown `folderId` keeps today's behaviour, the account ends up in no folder and is still listed with `folderId: null` (the sidebar shows it in the trailing group).
  - `TestCreateAccount_KeyPastApps` and `TestAcceptAccess_KeyPastApps`: the last row is an app; the new account's key is greater.
  - `TestReplaceFolder_MovesApps`; `TestReplaceFolder_SameFolder` is a `ValidationError` on field `replaceId` and deletes nothing.
  - `TestCreateAccount_BlankFolder_AppsOnly`: folders are only "Apps" (marked, one placement) and no account: 200, folder "General" created; with an empty "General" before "Apps": goes there; with one account already: the existing blank error; an unknown id: the existing not-found error; with the Apps folder renamed "General": the new folder is "General 2". The same exception through `AcceptAccess`.
- [ ] **Step 2:** Run `go test ./internal/account/`, expect FAIL.
- [ ] **Step 3:** Implement. `CreateAccount` saves the account before it resolves the folder, so "the user has no account" must be read before the save. Reuse an existing error code and message for the same-folder case (look in `internal/shared/errs/codes.go`; add a code with all 11 translations only if none fits). `createNumberedFolder(ctx, userID, name string, apps bool) (*model.Folder, error)` holds the "name, name 2, name 3" rule; Task 3 uses it too.
- [ ] **Step 4:** Fill `SortKey` in every path that returns an account: `readAccountList`, `buildAccountResult` callers in create and update, transaction embeds (they use `AccountListForUser`; verify). Pending invites keep `""`. MCP outputs must not gain the field.
- [ ] **Step 5:** `go test ./internal/account/... ./internal/transaction/... ./internal/connection/...`, regenerate goldens (`apiparity` gains `sortKey` on accounts only; `mcpparity` must not change), `make swagger`.
- [ ] **Step 6:** Commit `feat(account): Order accounts among placed apps`.

### Task 3: Placing and moving apps

**Files:**
- Create: `internal/account/placement.go`, `internal/account/placement_test.go`

**Interfaces:**
- Consumes: Tasks 1 and 2.
- Produces on `*account.Service`:

```go
// PlaceApp gives an installed app its first place (spec, "Placing an installed
// app"). installed are the user's installed apps. No-op when it stands in a folder.
func (s *Service) PlaceApp(ctx context.Context, userID, appID vo.Id, installed []vo.Id, folderName string) error
// MoveApp puts the app after afterID ("" = front) in the user's folder.
func (s *Service) MoveApp(ctx context.Context, userID, appID vo.Id, afterID string, folderID vo.Id) error
// ReorderApps hands the places of the named apps that stand in visible folders
// out again in the given order.
func (s *Service) ReorderApps(ctx context.Context, userID vo.Id, ids []vo.Id) error
// AppPlacements is folder-first: folder position, key, id; folderless last.
func (s *Service) AppPlacements(ctx context.Context, userID vo.Id) ([]model.AppPlacement, error)
```

- [ ] **Step 1:** Failing tests:
  - `TestPlaceApp`, table: marked visible folder -> its end; marked folder hidden and another app in a visible folder -> right after that app in that folder; no marked folder, a visible folder named "Apps" -> its end, and it becomes marked; only a hidden "Apps" -> new "Apps 2", marked, the old mark gone; no folders -> "General" then "Apps"; folders but none fitting -> "Apps" appended last; already placed in a folder -> unchanged; placed but its folder was deleted -> placed again; rule 2 picks the last installed app in folder-first order whatever the order of `installed`, which is a set; a leftover placement of an uninstalled app does not count.
  - `TestPlaceApp_ChineseName`: name "应用" is accepted.
  - `TestMoveApp_BetweenKeylessAccounts`, `TestMoveApp_MissingAnchorAppends`, `TestMoveApp_FirstPlacement` (no row yet), `TestMoveApp_ForeignFolder` (`AccessDenied`), `TestMoveApp_Front` (`afterID ""` sorts before every account).
  - `TestReorderApps`: three visible apps in two folders swap places as named; an app in a hidden folder and an unplaced one stay; no account key changes.
- [ ] **Step 2:** Run, expect FAIL. **Step 3:** Implement; each method opens `s.tx.WithTx` (it nests). **Step 4:** Run `go test ./internal/account/`, expect PASS, and the same with `DBTEST_ENGINE=pgsql` if `DATABASE_TEST_PGSQL_URL` is available.
- [ ] **Step 5:** Commit `feat(account): Place, move and reorder apps`.

### Task 4: Apps API

**Files:**
- Create: `internal/server/glue_authserver_placement.go` (+ test)
- Modify: `internal/authserver/{ports,usecase,install,apps,operator_install}.go`, `internal/authserver/api/{routes,apps}.go`, `internal/model/app_dto.go`, `internal/server/services.go`, `internal/cli/container.go`, `internal/web/middleware/appaccess.go` and the read-only allowlist beside `set-app-order`
- Test: `internal/authserver/install_test.go`, `internal/authserver/api/`, `internal/test/apiparity` (scenario + goldens)

**Interfaces:**
- Consumes: Task 3.
- Produces:

```go
// ports.go; nil = nothing is placed (tests)
type AppPlacer interface {
	PlaceApp(ctx context.Context, userID, appID vo.Id, installed []vo.Id) error
	MoveApp(ctx context.Context, userID, appID vo.Id, afterID string, folderID vo.Id) error
	ReorderApps(ctx context.Context, userID vo.Id, ids []vo.Id) error
	AppPlacements(ctx context.Context, userID vo.Id) ([]model.AppPlacement, error)
}
func (s *Service) SetAppPlacer(p AppPlacer)
func (s *Service) MoveApp(ctx context.Context, userID, tokenID vo.Id, req model.MoveAppRequest) (model.AppView, error)
// glue: folder name = i18n.T(stored language, "apps.sidebar.group", nil)
func NewAppPlacer(accounts *appaccount.Service, users *userrepo.Repo) *AppPlacer
```
  `model.MoveAppRequest{ID string "id"; AfterID *string "afterId"; FolderID string "folderId"}` with `Validate()` (id and folderId: "This value should not be blank."). `AppView` gains `FolderID *string` (`folderId`) and `SortKey string` (`sortKey`). Route `POST /api/v1/apps/move-app`.

- [ ] **Step 1:** Failing tests: each of the five install paths of the spec calls the placer once inside its transaction, with the user's installed apps, and a failing placer rolls the install back; `MaterializePreinstalls` calls it never (it shares `installEachUser`: add a `place bool` parameter); uninstall keeps the placement; `MoveApp` refuses an app that is not installed (`appNotInstalled()`), writes nothing with apps disabled, and answers the view with the new `folderId`; `SetAppOrder` passes only installed apps to `ReorderApps` and no longer writes the option; `ListUserApps` follows `AppPlacements`, unplaced apps last by creation; `viewApp` and `appView` carry the placement, asserted on the answers of install, approve, update, set-app-permissions and move.
- [ ] **Step 2:** Run, expect FAIL. **Step 3:** Implement. Keep `AppOrderStore.GetAppOrder` (Task 5 reads it), drop its setter and the user service's `SetAppOrder` if nothing else calls it. `MoveApp` follows `SetAppOrder`'s session check (`appRoute`) and locks the live session as `approveApp` does. Services are built after `authSrv` in both composition roots: call `SetAppPlacer` once `accountSvc` exists. The CLI container wires no order store today: add `SetAppOrderStore(userSvc)` there too, or Task 5 would lose the saved order.
- [ ] **Step 4:** Classify the route `lapsedOK(denied)`, add it to the read-only allowlist, add an apiparity scenario (install, move to the front, list), run `make swagger`, regenerate goldens.
- [ ] **Step 5:** `go test ./internal/authserver/... ./internal/server/ ./internal/web/... ./internal/cli/ ./internal/test/{apiparity,mcpparity,archtest,audittest,i18ntest}/`, expect PASS. Commit `feat(apps): Keep installed apps in the account folders`.

### Task 5: Upgrade existing installations

**Files:**
- Create: `internal/authserver/place_existing.go` (+ test), `internal/infra/storage/migrations/migration_20270102_test.go`
- Modify: `internal/infra/storage/migrations/commands.go`, `internal/cli/migration_commands.go`, the expected list in `migration_20260817_test.go`, `docs/internals/cli.md` if it lists the steps

**Interfaces:**
- Consumes: Task 4's placer, `AppOrderStore.GetAppOrder`.
- Produces: `func (s *Service) PlaceInstalledApps(ctx context.Context) (int, error)`; command `migration:place-apps`, registered as `20270102000001`.

- [ ] **Step 1:** Failing tests: a user with `apps_order` "c,a" and installed a, b, c gets the folder order c, a, b; an `uninstalled` row is skipped; an app installed by address with an approved row, and one with no row at all, are both placed; an app that is inert now is placed; with apps disabled everything is placed; a deactivated user is covered; a user with no installed app gets no folder; a second run places nothing and keeps a later manual order. One test runs the command through the real CLI container with an `apps_order` that differs from creation order.
- [ ] **Step 2:** Implement: list users that own an app client or have an install row (new query, both engines), one transaction per user, `installed()` decides, order = option ids first, the rest by client `created_at`, `id`.
- [ ] **Step 3:** Migration test from a database stopped before `20261227000000` with a preinstall snapshot, and one stopped before `20270102000000`: both end with the apps placed in the "Apps" folder in launcher order.
- [ ] **Step 4:** Run the touched packages. Commit `feat(apps): Put the apps already installed into an Apps folder`.

### Task 6: The combined tree on the client

**Files:**
- Create: `web/src/features/sidebar/{sidebarTree,sidebarDrop}.ts` with tests, `web/src/features/sidebar/useMoveRow.ts` with test
- Modify: `web/src/api/dto/{account,apps}.ts`, `web/src/api/apps.ts`, `web/src/features/apps/queries.ts`, `web/src/features/accounts/queries.ts`, `web/src/features/csvImport/{wizard,upload}.ts`, `ImportWizard.tsx`, `AccountDialog.tsx`, `SharingSection.tsx`, `web/src/lib/offline-coverage.test.ts`

**Interfaces (Produces):**

```ts
// dto: AccountDto.sortKey?: string; AppDto.folderId?: Id | null; AppDto.sortKey?: string
// (optional: a cache restored from the previous build lacks them)
export type SidebarRow = { kind: 'account'; id: Id; account: AccountDto } | { kind: 'app'; id: Id; app: AppDto }
export interface SidebarGroup {
  folder: FolderDto
  rows: SidebarRow[]
  /** null when the group holds no account */
  total: string | null
  currency: CurrencyDto | null
  /** a group that is no folder: takes no drops */
  synthetic: boolean
}
export const LOOSE_ACCOUNTS_ID = '0'
export const LOOSE_APPS_ID = 'apps'
export function mergeRows(accounts: AccountDto[], apps: AppDto[]): SidebarRow[]
export function buildSidebarTree(input: {
  accounts: AccountDto[]; folders: FolderDto[]; apps: AppDto[]; userCurrency: CurrencyDto | null
  exchange: ExchangeFn; names: { accounts: string; apps: string }; includeEmpty?: boolean; includeHidden?: boolean
}): SidebarGroup[]
export function orderedApps(apps: AppDto[], folders: FolderDto[], opts?: { hidden?: 'keep' | 'drop'; keepId?: Id }): AppDto[]
export function defaultAccountFolderId(folders: FolderDto[] | undefined, accounts: AccountDto[] | undefined, apps: AppDto[] | undefined): Id | null

export type DropTarget = { kind: 'row'; id: Id; side: 'before' | 'after' } | { kind: 'folder'; folderId: Id }
export interface RowMove { row: SidebarRow; folderId: Id; afterId: Id | null; localAfterId: Id | null }
/** null: nothing changes, or the target takes no drops. With appAnchors false afterId is the nearest account above. */
export function resolveDrop(groups: SidebarGroup[], activeId: Id, target: DropTarget, appAnchors: boolean): RowMove | null
export function applyRowMove(groups: SidebarGroup[], move: RowMove): SidebarGroup[]

export function useMoveRow(): { move: (m: RowMove) => void; pending: RowMove | null }
// apps/queries.ts
export function useMoveApp(): AppMutationResult<AppDto, { id: Id; afterId: Id | null; folderId: Id }>
```

- [ ] **Step 1:** Failing tests, `sidebarTree.test.ts`: accounts keys a0,a2 and app a1 give account, app, account; the same after the first account is gone from one list only; an app with no key goes to the trailing apps group; a row whose folder is not in the folder list goes to its trailing group; hidden folder hides both kinds; an app-only folder has `total: null`; totals ignore apps (keep every case of `accountsTree.test.ts`); `orderedApps` is folder-first and keeps `keepId` from a hidden folder; `defaultAccountFolderId` skips a folder holding an app and no account, keeps an empty one, and is null when none is left.
- [ ] **Step 2:** Failing tests, `sidebarDrop.test.ts`: before and after a row, to another folder, folder end, own slot = null, before the first row = `afterId null`, synthetic target = null, dragging out of a synthetic group works, `localAfterId` is the nearest account above in the folder, `appAnchors: false`.
- [ ] **Step 3:** Implement both; delete `accountsTree.ts` when Task 7 removes its last user.
- [ ] **Step 4:** Hooks. `useMoveAccount` takes an optional `localAfterId` used for the cache patch instead of `afterId`. `useMoveApp`: `authority: 'entry'` as `useAppUpdate`, event `METRICS.APP_REORDER`. `useAppOrder` and `setAppOrder` stay until Task 9, which removes their last caller. `useMoveRow` sends one or the other, then refetches accounts and apps, and clears `pending` only after both settle; a failure clears it at once and toasts. Tests: pending survives until the refetches end, also when one fails; error path; a second `move` while one is pending is ignored. `useReplaceFolder` and app install/approve also refetch what the spec's "Cache" item names; `useAccountItemEffects` refetches folders when the item's folder is not cached.
- [ ] **Step 5:** Replace each `folders[0]` default and `newAccountFolderId` by `defaultAccountFolderId`, tests for the changed callers.
- [ ] **Step 6:** `cd web && pnpm vitest run src/features/sidebar src/features/accounts src/features/apps src/features/csvImport src/features/inbox src/lib && pnpm tsc -b --noEmit && pnpm lint` (use the repo's own scripts if they differ), expect PASS. Commit `feat(web): Merge accounts and apps into one sidebar tree`.

### Task 7: The sidebar shows one list

**Files:**
- Create: `web/src/features/sidebar/SidebarTree.tsx`, `web/src/features/accounts/AccountRow.tsx`, `web/src/features/apps/AppLauncher.tsx`, `SidebarTree.test.tsx`
- Modify: `web/src/app/layouts/ApplicationLayout.tsx`, `web/src/features/apps/AppSwitcher.tsx`
- Delete: `SidebarAccountTree.tsx`, `SidebarApps.tsx`, `accountsTree.ts` (their tests move, no case is dropped)

**Interfaces:**
- Consumes: `buildSidebarTree`, `orderedApps`, `useLauncherApps`.
- Produces: `SidebarTree({ collapsed?: boolean })`; `AccountRow({ account, selected, pending, onOpen })` (desktop row); `AppLauncher({ app, variant: 'rail' | 'tile' | 'row', selected, onOpen })`, which works out dot and action itself.

- [ ] **Step 1:** Failing tests: an app keyed between two accounts shows between them in the row, tile and rail layouts; an app-only folder shows no amount; `accounts show while the app list is missing`; no accounts but an app: both the create-account prompt and the app show; unplaced apps show in a trailing "Apps" group that keeps `appsOpen`; the switcher lists in sidebar order without hidden ones except the open one.
- [ ] **Step 2:** Implement by moving the existing markup unchanged; tile heights match in a mixed grid row (`AccountTile` is 108 px high, so the app tile is too). **Step 3:** Same commands as Task 6, expect PASS. Commit `feat(web): Show apps among the accounts in the sidebar`.

### Task 8: Long press to move

**Files:**
- Create: `web/src/features/sidebar/SidebarDrag.tsx`, `SidebarDrag.test.tsx`
- Modify: `SidebarTree.tsx`, `web/src/features/accounts/HistoryDrag.tsx` (export `HOLD_MS`)

**Interfaces:**
- Consumes: `resolveDrop`, `applyRowMove`, `useMoveRow`, `snapRowToPointer`, `isUsableNow`, `useOnline`, the read-only check other account writes use.
- Produces: `SidebarDragProvider({ groups, layout: 'list' | 'grid', canLift, onMove, renderOverlay, children })`, `useSidebarRow(id)` -> `{ ref, listeners, lifted, line: 'before' | 'after' | null, justDragged }`, `useSidebarFolder(id)` -> `{ ref, lit }`; pure `targetAt(rects, pointer, layout): DropTarget | null`.

- [ ] **Step 1:** Failing tests for `targetAt`: list halves are upper/lower; grid halves are left/right, in reading order over two and three columns; the gap after the last tile, a folder header and a folded folder give `{kind:'folder'}`; a synthetic group gives null.
- [ ] **Step 2:** Failing component tests (fake timers): a 500 ms touch then a move sends `move-app`; the same with a mouse on an account sends `move-account` with the app as `afterId`; a short press opens; `a swipe is not a lift` (12 px before 500 ms); the click that ends a drag opens nothing; offline, a pending move, a read-only account row and a record-only app do not lift, a read-only user's app does; `a refused move restores the order`; no drag in the rail.
- [ ] **Step 3:** Implement with `useDraggable`/`useDroppable` (no `SortableContext`): `TouchSensor` and `MouseSensor`, `{ delay: HOLD_MS, tolerance: 8 }`, `DragOverlay`, dnd-kit's autoscroll on the sidebar's scroll container. Rows are never moved in the DOM during a drag. Rows get `select-none [-webkit-touch-callout:none]` and prevent the context menu while lifted. While `pending` is set the tree shown is `applyRowMove(tree, pending)`. Give a screen reader no drag role: the keyboard way is Settings.
- [ ] **Step 4:** Same commands, expect PASS. Commit `feat(web): Move sidebar rows with a long press`.

### Task 9: Settings pages

**Files:**
- Modify: `web/src/features/accounts/{AccountsSettingsPage.tsx,accountOrdering.ts}`, `web/src/features/apps/AppsSettingsPage.tsx`, their tests, `locales/*.json`

**Interfaces:** `FolderBucket.accountIds` becomes `rowIds` (both kinds); `rowMoveFrom(groups: SidebarGroup[], buckets: FolderBucket[], id: Id, appAnchors: boolean): RowMove | null` replaces `accountMoveFrom`: null for a synthetic target, `localAfterId` = nearest account above, `afterId` the nearest account too when `appAnchors` is false; `bucketsFromTree(groups: SidebarGroup[]): FolderBucket[]` replaces `bucketsFromAccounts`.

- [ ] **Step 1:** Failing tests: an app shows in its folder with a grip and opens the app's settings; dragging it by keyboard sends `move-app`, an account after an app sends `afterId` = the app; the live preview stays until `useMoveRow` is done; Delete shows on the first folder when it holds no account, on no folder when it is the only one; deleting sends the first other visible folder as `replaceId`, or the first other one; Settings > Apps lists in folder-first order and has no grips.
- [ ] **Step 2:** Implement. Grips follow the sidebar's rules for lifting (online, nothing pending, read-only accounts not, apps only from a usable list). Remove `useAppOrder` and `setAppOrder`, their tests and mocks. Unplaced apps are listed in a trailing group without drops, as in the sidebar.
- [ ] **Step 3:** Locales, all 11: `apps.settings.description` no longer says to drag here; both pages' help lines say, in `en`: "Press and hold a row in the menu to move it." Follow each catalogue's register. Keep the delete-folder confirmation true (it names where the rows go, apps included).
- [ ] **Step 4:** Web tests plus `go test ./internal/test/i18ntest/`, expect PASS. Commit `feat(web): Order apps and accounts together in Settings`.

### Task 10: Docs

**Files:** `docs/regression-test-plan.md`, `docs/internals/{embedded-apps,database,frontend,cli}.md`, `docs/apps.md`

- [ ] **Step 1:** Regression plan: rewrite the items on the sidebar's Apps group, launcher order, folder deletion and the Apps onboarding step; add items for first install, long press on phone and desktop, moving between folders, deleting the Apps folder and installing again, upgrade of an installation with apps.
- [ ] **Step 2:** Internals: the shared key space, the repair, placement rules, `migration:place-apps`, why the key is on the wire (amend `2026-08-02-fractional-sort-keys-design.md` with one line pointing to the new spec). `docs/apps.md`: where the launcher shows.
- [ ] **Step 3:** Check whether `docs/apps.md` or the `build-econumo-app` skill lists account fields or the launcher group; if the skill does, report it: it needs a companion change in `econumo/skills`.
- [ ] **Step 4:** Commit `docs: Describe the shared order of apps and accounts`.

### Task 11: Check in a real browser

- [ ] Build and run the branch on a scratch SQLite database under the session's temp folder with about 25 accounts in three folders and two installed test apps. With Playwright at 390x844 (touch emulation through CDP `Input.dispatchTouchEvent`) and 1440x900: a swipe starting on a tile scrolls; a hold lifts; holding near the edge scrolls the list; a drop across folders stays after a reload; the click after a drop opens nothing; a folded folder takes a drop; dark and light themes. Fix what fails, with a test where vitest can hold it. Stop the server and delete the database.

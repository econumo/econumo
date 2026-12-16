# App Saved Data and Opening Offline Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An embedded app the user opened before opens offline, in its own interface, with the last data it saved; online, the same data shows at once while fresh data loads. First user: Checklists.

**Architecture:** Econumo keeps one opaque string per app in its own IndexedDB database `econumo-apps`, written only by the app through a `save` message and erased by Econumo alone. Epochs in `localStorage` make every deletion instant and visible to every tab; IndexedDB only erases the bytes later. When the network is gone, or the app list has had no HTTP answer for 4 seconds, and the restored list, the saved record and the 7-day approval confirmation all agree, the frame host mounts the app with `init.online: false` and `init.saved`, answers `authorize` with `error: "offline"`, and switches the same frame to online once an applied server answer confirms the approval.

**Tech Stack:** Go (`internal/model`, `internal/authserver`), React 19 + TypeScript + vitest + `fake-indexeddb` (`web/src/features/apps`), `econumo/skills`, `econumo-apps` (TypeScript, Go, Playwright).

**Spec:** `docs/superpowers/specs/2026-12-15-embedded-apps-offline-design.md`, sections "App standard changes", "Econumo" (Server, Saved data store, Offline opening, Online opening), "Cache reset" (levels 2 to 4 where they touch saved data), "When saved data is deleted without being asked", "Dials", "econumo-apps" (Checklists), "Testing". Read `docs/internals/embedded-apps.md` and the previous plan, `docs/superpowers/plans/2026-12-15-app-reset.md`, too.

**Branch and order:** `feature/apps-saved-data` off `main`. PR #637 (notification switches) touches `internal/model/app_dto.go`, the apps goldens and Swagger: start Task 2 after it merges, or rebase onto it and regenerate. Econumo merges first, then `econumo/skills`, then `econumo-apps`.

**Not in this plan:** Share's saved report list (its own small change once Checklists works); writing offline (spec, "Later: writing offline"); keeping a frame alive in the background.

## Decisions that refine the spec

Task 1 writes these into the spec.

1. **Task 0 gates the build.** The report came from an installed iPhone app in airplane mode. WebKit may drop a third-party frame's worker or Cache Storage; then nothing here opens Checklists offline on that phone. If Task 0 fails, stop and take it back to the design (approach 3 of the spec), not to the plan.
2. **Saved data is not given to a self-repair reopen** (level 2). A record is marked suspect after an online break (no `ready` in time, `failed`) as well as an offline `failed`, and a suspect record is never handed out until the app saves again.
3. **`confirmedAt` comes from two server answers only**: an applied (non-manual, non-cancelled) list answer of this session in which the app is approved with that approval, and an `issue-app-code` answer (the server checked the approval to issue it). The shell keeps the latest such time per identity in memory and stamps it on a record it creates. Restored lists and `setQueryData` never move it.
4. **"No answer" for the 4-second wait** means no HTTP response from any attempt of the list query since the view mounted (a network error, a request still hanging); a cancelled attempt counts for nothing. An HTTP error is an answer. On reconnect a hanging list request is cancelled and fetched again.
5. **Two kinds of deletion.** *Teardown* (sign-out, session change, approval gone, uninstall, revoke, a refusal) rotates the epoch and removes every frame of the app in every tab. *Reset* (Reset app, Clear the cache and reload) rotates the epoch, so no older frame can save again, but leaves working frames in other tabs alone, as the reset spec says; Reset app replaces its own tab's frame.
6. **Sign-out fences first.** Before the sign-out request, the shell writes a marker naming the session's token; while it is set for the current token, nothing is read, written or delivered. A tab killed mid-sign-out leaves the marker, and start finishes the erase.
7. **Checklists' Today page and agenda are not saved**: offline, Today shows "Available online" and the list page leaves out what needs the agenda. Shop lists are checklists.
8. **Browser tests with saved data run in `econumo-apps` CI, not in Econumo's**: that repo already runs Chromium (`code-cache.yml`) and holds Checklists. The new job builds Econumo from a given ref and runs the real shell with a persistent profile (Task 12).
9. **The operator cannot delete saved data directly**: `offline: false` and `app:update <id> --refresh` deletes it on every device at the next list answer (spec, level 5). Documented, no CLI.
10. **`failed` after `client_outdated`** loses an unsent draft only in an app opened online; saved data never holds a draft. Noted for the writing-offline design.

## Global Constraints

- Manifest `offline` and the reset page are already shipped (#635); this plan adds no manifest field.
- `init` gains `online: boolean` (absent reads `true`) and `saved: { data: string, savedAt: string } | null` (`savedAt` RFC 3339 UTC; `null` unless the manifest says `offline`).
- Shell to app: `{econumo: 1, type: "online", online: boolean}` after `init`, when the state changes.
- App to shell: `{econumo: 1, type: "save", data: string | null}`; accepted only from an app whose live list entry says `offline: true`, while the frame is in online mode, in a generation to which a code was delivered, up to 1 MB of UTF-8 (`1_048_576` bytes). Anything else is ignored.
- `authorize` while offline → `{econumo: 1, type: "code", codeChallenge, error: "offline"}` at once; the reference client rejects with `Error('offline')`. On `online: false` the client also rejects an `authorize` still waiting.
- Dials (shell constants): 7 days without a confirmed approval (then the record is deleted); 30 days since the save; 4 s wait for the list; 1 MB per app, 10 MB in all; 1 save a second per app, last wins; `ready` 10 s (existing); IndexedDB operations at start and sign-out give up after 1.5 s.
- Database `econumo-apps`, store `saved`, key `[userId, issuer, appId]`; never a store in `econumo`.
- `localStorage`: `econumo-apps-epoch` (all apps), `econumo-apps-epoch:<appId>`, `econumo-apps-signing-out` (token hash). A missing epoch matches nothing; if an epoch cannot be written, the store is off for the tab (fail closed).
- `BroadcastChannel` name `econumo-apps-saved`, messages `{kind: 'teardown' | 'reset', appId: string | null}`.
- Never persist a token, code or verifier; Econumo never reads inside `data`.
- An older app and an older Econumo keep working: unknown `init` fields and messages are ignored.
- `docs/apps/econumo-app.js` and `.d.ts` stay plain, without dependencies; `econumo-apps` copies them unchanged (hash-checked).
- All 11 catalogues in `locales/` get every new key, in the register each already uses. New events go into `METRICS`. Comments explain only what is not obvious.

## Review Focus

1. **Signed out (also interrupted), then offline**: no app opens with the previous user's data in any tab, also when the deleting tab was killed or IndexedDB stalled (Tasks 3, 4).
2. **The phone says online but the server never answers**: the app opens offline after 4 seconds; a late answer that withdraws the approval removes the frame and the record (Task 7).
3. **Approval or permissions change while a frame runs**, also under the open settings popup: that frame can no longer save (Tasks 6, 7).
4. **A confirmed tick in Checklists followed only by "unchanged" polls**: the tick is in the saved copy (Task 11).
5. **One failed list poll while offline**: the launcher keeps the app and the restored list still opens it (Task 5).

---

### Task 0: Does an iPhone keep the app's code? (gate)

Not code. Offline today Econumo creates no frame, so the check inserts one by hand. Ask Dmitry to run this on the installed iPhone app, Safari Web Inspector attached to the Econumo page:

1. Online, open Checklists twice (production, worker on).
2. Quit the installed app, airplane mode on, reopen it on any page. In the console of the Econumo page:

```js
const f = document.createElement('iframe')
f.sandbox = 'allow-scripts allow-same-origin allow-forms allow-popups allow-downloads'
f.src = '<checklists origin>/app/'
f.style.cssText = 'position:fixed;inset:0;width:100%;height:100%;z-index:9999;background:#fff'
addEventListener('message', (e) => console.log('from app', e.origin, JSON.stringify(e.data)))
document.body.append(f)
```

Pass: the Checklists page draws (its own loading view, not Safari's error page) and the console logs `{"econumo":1,"type":"ready"}` from the Checklists origin. Fail: stop here (Decision 1). Desktop Chromium needs no check: the spec measured it.

### Task 1: The standard, the reference client, the spec

**Files:**
- Modify: `docs/apps/econumo-app.js`, `docs/apps/econumo-app.d.ts`, `docs/apps.md`, the spec
- Test: `web/src/features/apps/referenceClient.test.ts`

**Interfaces:**
- Produces (reference client): `EconumoInit.online: boolean`, `EconumoInit.saved: { data: string; savedAt: string } | null`, `frame.on('online', (online: boolean) => void)`, `frame.save(data: string | null): boolean` (false over 1 MB of UTF-8, nothing sent), `authorize` rejects `Error('offline')` on `error: "offline"` and, on `online: false`, any request still waiting. `frame.init` still resolves once.

- [ ] **Step 1: Write the failing tests**: `init` without `online` reads `true`; `saved` passes through when an object of two strings, else `null`; `on('online')` fires on `{type: 'online', online: false}` and ignores a non-boolean; `save('x')` posts `{econumo: 1, type: 'save', data: 'x'}`, `save(null)` posts `data: null`, `'é'.repeat(524_289)` returns false and posts nothing; a `code` answer with `error: 'offline'` rejects with `Error('offline')`; an `authorize` waiting when `online: false` arrives rejects at once, and the next call posts a new challenge.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/referenceClient.test.ts` → FAIL.
- [ ] **Step 3: Implement** in the client and the `.d.ts`. In `docs/apps.md`: the new `init` fields, `online`, `save`, `error: "offline"`; the spec's author rules about saved data (schema number inside the string, only confirmed data, part ages, `online: false` disables writes and every network call, including ones started outside pages); the dials an author meets.
- [ ] **Step 4: Run** the same command → PASS. Write Decisions 2 to 10 into the spec under "Calls made here". **Commit** `feat(apps): Saved data and online state in the app standard`.

### Task 2: The server says which approval stands

**Files:**
- Modify: `internal/model/app_dto.go`, `internal/authserver/install.go` (`appView`), `internal/authserver/appcode.go`, `web/src/api/dto/apps.ts`, `web/src/features/apps/queries.ts`, the frontend app fixtures the compiler names
- Test: `internal/authserver/*_test.go` beside the existing `appView` and `IssueAppCode` tests, apiparity goldens, Swagger

**Interfaces:**
- Produces: `AppView.Approval string \`json:"approval"\``: the stored install's `approval_id` while `IsApproved` comes from it, else `""` (also for an operator approval not yet stored); `IssueAppCodeResult.Approval string \`json:"approval"\``: the `ApprovalID` the code was issued under, from the same transaction. Frontend: `AppDto.approval: string`, `IssueAppCodeResultDto.approval: string`; `appApproval(app: AppDto): string` in `queries.ts` (`""` when a restored list lacks the field).

- [ ] **Step 1: Write the failing tests**: approved install → `approval` is its id; not approved, not installed, operator-preinstalled before the first code → `""`; `issue-app-code` on a preinstalled app answers the newly stored install's id and the next list says the same; repeating the same consent keeps the id (`install.go` keeps it for an identical approval); a new approval after a revoke changes it.
- [ ] **Step 2: Run** `go test ./internal/authserver/` → FAIL.
- [ ] **Step 3: Implement.** Add `approval: ''` to the typed app fixtures.
- [ ] **Step 4: Run** `make swagger`, `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/`, inspect the diff (only the two fields), `make go-test`, `cd web && pnpm tsc -b && pnpm vitest run src/features/apps` → PASS. **Commit** `feat(apps): Name the standing approval in the app list and the code answer`.

### Task 3: The saved data store

**Files:**
- Create: `web/src/features/apps/savedData.ts`, `web/src/features/apps/savedData.test.ts`

**Interfaces:**
- Produces:

```ts
export const SAVED_APP_MAX_BYTES = 1_048_576
export const SAVED_TOTAL_MAX_BYTES = 10_485_760
export const SAVED_MAX_AGE_MS = 30 * 24 * 3600_000
export const OFFLINE_CONFIRM_MAX_MS = 7 * 24 * 3600_000
export const SAVE_INTERVAL_MS = 1_000
export const SAVED_IDB_TIMEOUT_MS = 1_500
export interface SavedIdentity { userId: string; issuer: string; appId: string; origin: string; approval: string; permissions: AppPermission[]; granted: AppPermission[] }
export interface FrameEpochs { all: string; app: string }
export interface SavedRecord extends SavedIdentity { epochs: FrameEpochs; data: string; savedAt: number; confirmedAt: number; suspect: boolean }
export type DeletionKind = 'teardown' | 'reset'
/** Noted for each new iframe; creates a missing epoch; null when epochs cannot be written (store off). */
export function frameEpochs(appId: string): FrameEpochs | null
/** Synchronous: epochs current, no sign-out marker for the current token, token and user as given. */
export function stillCurrent(epochs: FrameEpochs, appId: string, session: { token: string; userId: string }): boolean
/** A record if identity, epochs, 30 days since the save and 7 days since confirmedAt (max with the memory confirmation) allow; deletes it otherwise (conditionally, see Step 3). null when off, on timeout, or suspect. */
export function readSaved(identity: SavedIdentity, session: { token: string; userId: string }, now?: number): Promise<SavedRecord | null>
/** Coalesced per app (SAVE_INTERVAL_MS, last wins); dropped unless stillCurrent at write time; confirmedAt from the memory confirmation; never over SAVED_APP_MAX_BYTES. */
export function writeSaved(identity: SavedIdentity, epochs: FrameEpochs, data: string, session: { token: string; userId: string }): void
/** A server answer in which this approval stood (Decision 3): memory map by identity, and confirmedAt of a matching row. */
export function confirmApproval(identity: SavedIdentity, at: number): void
export function markSuspect(userId: string, appId: string): Promise<void>
/** Rotates the app's epoch (synchronous), announces, then erases conditionally. */
export function deleteSaved(appId: string, kind: DeletionKind): Promise<void>
/** Rotates the all-apps epoch, announces, then erases conditionally. */
export function deleteAllSaved(kind: DeletionKind): Promise<void>
/** Deletes (teardown) every app of `userId` whose identity is not in `live`, stored or only pending. */
export function reconcileSaved(userId: string, live: Map<string, SavedIdentity>): Promise<void>
/** This tab's and other tabs' deletions, from the broadcast and from `storage` events on the epoch keys. */
export function onSavedDeleted(fn: (appId: string | null, kind: DeletionKind) => void): () => void
export function beginSignOut(token: string): void
export function endSignOut(): void
/** At start, bounded by SAVED_IDB_TIMEOUT_MS: finishes an interrupted sign-out; erases rows of another user (all when userId is null), with old epochs, or past either age. Reads wait for it. */
export function sweepSaved(userId: string | null): Promise<void>
export function confirmedForOffline(record: SavedRecord, now: number): boolean
export function resetSavedDataForTests(): void
```

- [ ] **Step 1: Write the failing tests** (`fake-indexeddb/auto`, fake timers):
  - Eligibility field by field: a record differing in any identity field is deleted on read, not skipped.
  - Epochs: a write from a frame that noted the old epochs, after `deleteSaved`, lands nowhere, also when the deletion falls between the message and the IndexedDB commit; a missing epoch makes every record unreadable; `stillCurrent` false after another tab rotates the key (write it directly), and `onSavedDeleted` fires from the `storage` event when the broadcast is missed.
  - Order: `deleteSaved` announces before its erase; with an `open` that never succeeds the announcement still arrives and the record is unreadable at once.
  - Conditional erase: a new save under the new epoch that commits before the old erase runs survives it; a delayed read of an obsolete identity does not delete a newer row.
  - Ages: deleted on read and by `sweepSaved` 30 days after the save, and 7 days after `confirmedAt` with no newer memory confirmation; `confirmedForOffline` false at 7 days + 1 ms and for a future `confirmedAt`.
  - First save: `confirmApproval` before any row exists, then `writeSaved` → the row carries that `confirmedAt`; another approval's confirmation does not count.
  - Coalescing: three writes in 300 ms → one put with the last data; another after 1 s. Total over 10 MB drops the least recently saved app first.
  - Suspect: `readSaved` returns `null` for a suspect record; a new `writeSaved` clears it.
  - Sign-out marker: with `beginSignOut(token)` for the current token, reads return `null`, writes and `frameEpochs` are refused; `sweepSaved` with a leftover marker erases everything and clears it.
  - `reconcileSaved` deletes an app missing from `live` whose first save is still pending in the coalescing interval.
  - Failures: an IndexedDB error turns the store off for the tab; `localStorage.setItem` throwing makes `frameEpochs` return `null` and reads return `null`; `sweepSaved` resolves within 1.5 s against a stalled transaction.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/savedData.test.ts` → FAIL.
- [ ] **Step 3: Implement** with raw IndexedDB as `web/src/lib/db.ts` does (no new dependency), one connection, `onversionchange` closes it. Erases are conditional: in one read-write transaction, delete a row only if its epochs are older than the current ones (or its identity is the one invalidated). Size is UTF-8 bytes of `data`. The sign-out marker holds a hash of the token, never the token.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): A saved data store per app`.

### Task 4: When saved data goes without being asked

**Files:**
- Modify: `web/src/features/apps/session.ts`, `web/src/features/apps/queries.ts`, `web/src/features/apps/answers.ts`, `web/src/features/auth/localSignOut.ts`, `web/src/features/auth/LogoutPage.tsx`, `web/src/api/client.ts` (`expireSession`), `web/src/features/auth/queries.ts` and `oauthQueries.ts` (sign-in), `web/src/features/authserver/queries.ts` (revoke), `web/src/main.tsx`
- Test: `session.test.ts`, `answers` and `queries.test.tsx`, `localSignOut`, `LogoutPage`, `client` and `ConnectedAppsPage` tests

**Interfaces:**
- Consumes: Task 3.
- Produces: `endAppsSession` also calls `deleteAllSaved('teardown')` and returns its promise. A list-answer hook in `answers.ts`'s cache subscription: on an applied, non-manual `success` of `queryKeys.apps` whose session is still current, `reconcileSaved(userId, live)` with `live` = the identity of every app that is installed, approved, not `notForServer`, `offline: true`, not at Econumo's origin, and `confirmApproval` for each of them.

- [ ] **Step 1: Write the failing tests**, one per row of the spec's table:
  - An applied list answer deletes the record of an app missing, uninstalled, unapproved, `notForServer`, `offline: false`, or with another approval, origin, permissions or granted; a cancelled older fetch that resolves after a newer answer changes nothing; `setQueryData` and a restored list change nothing; a `SessionChangedError` changes nothing.
  - Sign-out (`LogoutPage`): `beginSignOut` and `deleteAllSaved` before `logout()` is sent, with a delayed `logout()`: a second tab that refetches meanwhile mounts no frame and writes nothing; `signOutLocally` waits for the erase at most 1.5 s.
  - Expired session through the real 401 interceptor (`expireSession`), account deletion (`signOutLocally`): all records gone.
  - A session change in another tab (`installAppsSessionListener`): all gone, also in this tab.
  - Sign-in as another user: the previous user's records are gone before the first list (`sweepSaved(newUserId)`).
  - Uninstall success, also from the Uninstall of `ConnectedAppsPage` for an embedded app: that app's record gone (`teardown`) without waiting for the list; a direct revoke of a grant: capture the grant's `clientId` before the mutation, delete on success when the session is unchanged.
  - Start (`main.tsx`): `sweepSaved(getSessionUserId())` is started before the router mounts and never blocks it more than 1.5 s; offline reads wait for it.
  - An owed code reset is still owed after sign-out (unchanged from #635).
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/features/auth src/features/authserver src/api` → FAIL.
- [ ] **Step 3: Implement.** Refusals, `save: null`, Reset app and Clear the cache and reload are wired in Tasks 7 and 8, where their code is.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): Delete saved data with the session, the approval or the app`.

### Task 5: The last good list survives a failed refresh

**Files:**
- Modify: `web/src/lib/queryPersist.ts`, `web/src/features/apps/persist.ts`
- Test: `web/src/lib/queryPersist.test.ts`, `persist.test.ts`, `SidebarApps.test.tsx`

**Interfaces:**
- Produces: the apps query is written with its data whatever its status (as `isHeldBridgeList` does for bridges), still fenced by session and epoch in `trimPersistedApps`. Every persisted query, in any status, is written with `error: null`, `fetchFailureCount: 0`, `fetchFailureReason: null`.

- [ ] **Step 1: Write the failing tests**: a successful list, then a poll that fails with a real Axios network error while being retried (status still `success`) and then fails for good (status `error`): both written snapshots hold the list and neither holds the request's `Authorization` header or any error; restored in a new client the launcher shows the app; a list queued before a sign-out is still not written; `hasNotifications` stays `false`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/lib/queryPersist.test.ts src/features/apps/persist.test.ts src/features/apps/SidebarApps.test.tsx` → FAIL.
- [ ] **Step 3: Implement**: generalize `isHeldBridgeList` into a held-list check for both keys; strip the failure fields in the same `persistClient` wrapper for every query.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `fix(apps): Keep the last good app list through a failed refresh`.

### Task 6: The controller: `save`, `online`, `authorize` offline

**Files:**
- Modify: `web/src/features/apps/protocol.ts`, `frameController.ts`, `AppFrameHost.tsx` (the deps only: online state, `saved: null`, `onSave` and `onCodeIssued` as no-ops until Task 7)
- Test: `protocol.test.ts`, `frameController.test.ts`

**Interfaces:**
- Consumes: Task 1 (message shapes), Task 2 (`IssueAppCodeResultDto.approval`).
- Produces:
  - `InitPayload` gains `online: boolean` and `saved: { data: string; savedAt: string } | null`.
  - `ShellMessage` gains `{econumo: 1; type: 'online'; online: boolean}` and `{econumo: 1; type: 'code'; codeChallenge: string; error: 'offline'}`; `AppMessage` gains `{type: 'save'; data: string | null}`; `SAVE_MAX_BYTES = 1_048_576` in `protocol.ts`.
  - `FrameControllerDeps` gains `isOnline(): boolean`, `mayKeepData(): boolean` (the live list entry still says `offline: true` and the frame's identity, approval included, is unchanged), `onSave(data: string | null): void`, `onCodeIssued(approval: string): void`.
  - `FrameController` gains `setOnline(online: boolean): void`.

- [ ] **Step 1: Write the failing tests**:
  - `parseAppMessage`: `save` with a string up to 1 MB of UTF-8 or `null` accepted; over 1 MB, a number, a missing `data` → `null`.
  - `save` (string or `null`) reaches `onSave` only when: a code was delivered in this generation, after the last `setOnline(true)`; `isOnline()`; `mayKeepData()`. A refused code, a new generation, `setOnline(false)` (until a new code after reconnect) and `mayKeepData()` false each block it.
  - `authorize` while `isOnline()` is false → `{type: 'code', codeChallenge, error: 'offline'}` at once, no `issueCode`; a new challenge still offline gets the same.
  - A code request in flight at `setOnline(false)`: its late answer is dropped and an `authorize` after `setOnline(true)` is sent at once.
  - `setOnline` posts `{type: 'online', online}` only after `init` and only on a change; `init` carries `online` and `saved` from `initPayload()`.
  - A delivered code calls `onCodeIssued(result.approval)`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/protocol.test.ts src/features/apps/frameController.test.ts src/features/apps/AppFrameHost.test.tsx` → FAIL.
- [ ] **Step 3: Implement**; a connection epoch in the controller drops answers from before a drop. The host passes `useOnline()` through and keeps today's behavior otherwise.
- [ ] **Step 4: Run** the same command and `pnpm tsc -b` → PASS. **Commit** `feat(apps): Save and online messages in the frame controller`.

### Task 7: Opening offline, the line above the frame, back online

**Files:**
- Create: `web/src/features/apps/offlineOpen.ts`, `offlineOpen.test.ts`
- Modify: `useAppView.ts`, `AppViewBody.tsx`, `AppFrameHost.tsx`, `useFrameAttempts.ts`, `AppPage.tsx`, `queries.ts` (list fetch on reconnect), `web/src/components/OfflineNotice.tsx`, `web/src/lib/metrics.ts`, `locales/*.json`
- Test: `AppFrameHost.test.tsx`, `AppPage.test.tsx`, `useAppView` tests, `offline-notice-coverage.test.ts` if it needs the new prop

**Interfaces:**
- Consumes: Tasks 3 to 6.
- Produces:
  - `OFFLINE_LIST_WAIT_MS = 4_000` in `offlineOpen.ts`.
  - `offlineOpenable(app: AppDto | undefined, record: SavedRecord | null, ctx: { now: number; locked: boolean }): boolean`: `offline`; installed, approved, not `notForServer`, not Econumo's origin; a record, not suspect, `confirmedForOffline`; lock open.
  - `useSavedRecord(identity: SavedIdentity | null): { record: SavedRecord | null; loaded: boolean }`: a result is dropped if the identity or session changed while it was read.
  - `AppView` gains `answered: boolean` (an applied server answer of the list after this view mounted and after the last connectivity change: the existing `isAnsweredAfterMount`, replacing `fresh` as the gate) and `listStalled: boolean` (Decision 4).
  - `AppView.liveApp`: the unfrozen list entry; `AppViewBody` passes it beside the frozen one, and every saved-data check uses it.
  - `AppFrameHostProps` gains `mode: 'online' | 'offline'`, `saved: SavedRecord | null` and `liveApp: AppDto`. `useFrameAttempts` takes `online` as the effective state (browser online and the list not stalled) and uses it instead of `onlineManager.isOnline()`.
  - `OfflineNotice` gains `force?: boolean`.
  - `METRICS.APP_OPEN_OFFLINE = 'appAppOpenOffline'`, fired at the first `ready` of a frame mounted offline.

Copy (`apps.frame`, en): `offlineSaved`: "Offline. Saved {{ago}}. You can read but not change anything." (`ago` from `Intl.RelativeTimeFormat` in the UI language, e.g. "12 minutes ago").

| Event | Result |
|---|---|
| A frame mounted online is running and the connection drops | it stays where it is (precedence over the offline path); gets `online: false`; `authorize` answered `offline`; saves stop |
| No frame, browser offline or `listStalled`, `offlineOpenable` | host in `offline` mode: line above the frame, `init.online: false`, `init.saved` from the record; no owed reset is run |
| The same but not `offlineOpenable` | `OfflineNotice force` |
| An applied list answer after reconnect: installed, approved, same approval (or `""` → the approval its code answer named), same `appFrameKey`, `offline` and `notForServer` unchanged | the same iframe element: `setOnline(true)`, line removed; the app authorizes again |
| An applied answer that differs in any of these | frame removed, `deleteSaved(teardown)`, the state the list gives |
| Until that answer lands after reconnect | the offline frame stays mounted (no loader replaces it) |
| Online mount from an applied answer, record readable (7 days and offline conditions aside) | `init.saved` from the record, `init.online: true` |
| Self-repair reopen (level 2) | `init.saved: null` |
| Just before `init` is posted | `stillCurrent` and the identity check again, synchronously; otherwise `saved: null` |
| Each new iframe of the host (reset, Try again) | its own `frameEpochs` |
| `save` accepted by the controller | `writeSaved` with the live identity and the latest approval of list and code answer; `null` → `deleteSaved(teardown)` |
| A code answer names an approval while the cached list says `""` | the cached entry is updated (not a confirmation for `answers.ts`); `confirmApproval` with it |
| Refusal `not_approved`, `manifest_changed`, `not_found`, `not_installed`, `not_for_server` | `deleteSaved(teardown)`, then as today |
| Online break (no `ready` in time, `failed`) of an app with `offline: true` | `markSuspect`, then as today (#635) |
| No `ready` in 10 s offline | the offline notice replaces the frame; record kept |
| `failed` offline | the offline notice, `markSuspect`, reset owed (as today) |
| Offline frame reaches 7 days since `confirmedAt` while open | frame closed, the offline notice |
| `onSavedDeleted(teardown)` for this app or all | its frame removed; offline mode shows the notice, online mode refetches the list |
| `onSavedDeleted(reset)` from another tab | the frame stays; its saves are dropped by the epoch |
| `pagehide`; `visibilitychange` to visible; `pageshow` | frame hidden on `pagehide`; before it shows again: session, lock, `stillCurrent`, approval and 7 days |
| On reconnect | a list request still hanging is cancelled and fetched again (`cancelRefetch`) |

- [ ] **Step 1: Write the failing tests**: one per row; and "a list that hangs opens offline after 4 s; a 500 then a hanging retry does not count as no answer; a 500 shows the list error"; "`setQueryData` on the list does not make it answered"; "offline mount after a restart from the restored list only, lock open"; "app lock on: notice, no frame"; "sign-out in another tab while the offline frame is open: session notice, no record"; "a permission switched off under the open popup: the old frame's `save` is dropped"; "revoke and re-approve with the same permissions: the old frame cannot save"; "stalled list with an owed reset: no reset runs, the app opens offline"; "a record read for one identity, then the origin changes before it resolves: no `saved`"; "a deletion between read and `ready`: `saved: null`"; `APP_OPEN_OFFLINE` once. Use the real `savedData` with `fake-indexeddb`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/lib/offline-notice-coverage.test.ts` → FAIL.
- [ ] **Step 3: Implement.** One rendering place for the host in `AppViewBody`, so the iframe element survives the switch between modes; the line is a sibling above it. The online mount still needs an applied answer of this view.
- [ ] **Step 4: Run** the same command, `pnpm vitest run src/lib` (metrics and offline coverage) and `pnpm tsc -b` → PASS.
- [ ] **Step 5: Translate** `offlineSaved`; `go test ./internal/test/i18ntest/` → PASS. **Commit** `feat(apps): Open an app offline with its saved data`.

### Task 8: Reset levels delete saved data

**Files:**
- Modify: `web/src/features/apps/queries.ts` (`useResetApp`, `oweResetOfListedApps`), `AppSettingsDialog.tsx`, `web/src/features/transactions/useFullReload.ts`, `locales/*.json`
- Test: `AppSettingsDialog.test.tsx`, `queries.test.tsx`, `useFullReload.test.tsx`

**Interfaces:**
- Consumes: Task 3 (`deleteSaved(appId, 'reset')`, `deleteAllSaved('reset')`), `useSavedRecord` (Task 7).

Copy (`apps.app`, en): `resetSavedHint`: "The data this app saved on this device is deleted too."

- [ ] **Step 1: Write the failing tests**: Reset app deletes that app's saved data (`reset`) before the reset runs and shows `resetSavedHint` under `resetHint` when a record exists; a frame of the app in another tab keeps working and cannot save; Clear the cache and reload deletes every app's saved data at once (online only, as today) and leaves open frames.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/features/transactions/useFullReload.test.tsx` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command → PASS. **Translate**; `go test ./internal/test/i18ntest/` → PASS. **Commit** `feat(apps): Reset levels also delete saved data`.

### Task 9: Docs and the regression plan

**Files:**
- Modify: `docs/internals/embedded-apps.md`, `docs/internals/frontend.md`, `docs/regression-test-plan.md` (section 12d, 📱 marks)

- [ ] **Step 1: Document.** Internals: the store (database, key, epochs, sign-out marker, broadcast, the two deletion kinds, limits), the deletion table and where each row is wired, `confirmedAt`, the gate and the table of Task 7, operator removal (Decision 9). Frontend: the `econumo-apps` database next to `econumo`. Regression plan: open Checklists online twice, then offline (airplane mode 📱) → readable with the line; sign out → an offline open shows the notice; uninstall → same; Econumo hanging with the browser online → opens after ~4 s; back online → the line goes and ticking works; Reset app → the saved data is gone.
- [ ] **Step 2: Run** `make go-lint` and `cd web && pnpm lint && pnpm tsc -b && pnpm vitest run src/features/apps src/lib`. **Commit** `docs(apps): Saved data and opening offline`. Then `agent-review`, a draft PR, and ready once CI is green.

### Task 10: `econumo/skills`: `build-econumo-app`

**Files:** `skills/build-econumo-app` in `econumo/skills`, feature branch, its own PR.

- [ ] **Step 1: Update** the contract (`init.online`, `init.saved`, `online`, `save`, `error: "offline"`), copy `econumo-app.js` and `.d.ts`, the dials an author meets, an offline pass in `local-testing.md`. The starter app moves its page and routes under `/app/` (its worker's scope, so `/.well-known/` stays outside), gets a worker and saves its one list. The review checklist gains: no token in `save`, a schema number in the string, only confirmed data saved, every write control disabled and no network call with `online: false`, worker scope outside `/.well-known/`.
- [ ] **Step 2: Check** that the copied files equal `docs/apps/`; the starter opens offline and its reset page is not controlled by the worker. **Commit**, push, draft PR; merge after Econumo's.

### Task 11: `econumo-apps`: the package and Checklists

In `econumo-apps`, feature branch, synced from Econumo's merge commit.

**Files:** `packages/econumo-app/upstream/*` (sync), `packages/econumo-app/src/{bootstrap,session,connection,api}.ts`, `apps/checklists/web/src/app/{mount.tsx,ChecklistsLayout.tsx}`, `apps/checklists/web/src/api/checklists.ts`, `apps/checklists/web/src/features/checklist/{queue.ts,dialogs.tsx}`, new `apps/checklists/web/src/features/saved/`, `ChecklistsPage.tsx`, `ChecklistPage.tsx`, `TodayPage.tsx`, the app's catalogues, skills `offline-econumo-app`, `style-econumo-app`, `docs/architecture.md`

- [ ] **Step 1: The package.** `init.online` and the `online` message drive one `offline` state. While offline the shared transport refuses every request to the app's API (also with a token in hand) and `renew()` rejects `Error('offline')` without retrying; `online: false` invalidates a session start in flight and ignores its late result; `online: true` starts a new one. Tests in the package, with the real upstream client: a rapid offline/online sends a new challenge.
- [ ] **Step 2: The saved parts.** One string `{v: 1, list: {at, data}, checklists: {[id]: {at, openedAt, revision, data}}}`, a module that owns it. Fed by confirmed server answers only: the list answer, each checklist answer, and each confirmed write response before it is merged into the query cache (`queue.ts`), comparing revisions; an `unchanged` answer moves `at` only. Never from the React Query cache or the queue's pending writes. Most recently opened first until about 900 KB; a list answer drops checklists no longer in it but keeps the saved contents of those still in it; a 404 and a confirmed leave or delete drop that one; an answer for a checklist dropped since it was requested is ignored. Parts over 30 days are dropped. `frame.save` after each change. Tests: a confirmed tick followed only by `unchanged` polls is in the string; a queued, unanswered write is not; removal then a late detail answer does not bring it back; a list refresh keeps contents saved earlier.
- [ ] **Step 3: Opening with `saved`.** On both modes the list and saved checklists render from `saved` before sign-in finishes; online, fresh answers replace them. Offline: a checklist not saved shows "Open this list online first"; contents older than their list entry show "Changed since. Go online to update"; Today shows "Available online" (Decision 7); every write control is disabled; no request starts from mount (the timezone post), the layout's queries, polling, focus or pointer-down prefetch. Tests: zero API calls through mount, navigation, polling and focus offline, also after a drop with a token in hand; a delayed online sign-in shows the saved list first.
- [ ] **Step 4: Commit**, push, `agent-review`, draft PR.

### Task 12: `econumo-apps` CI: the real shell in a browser

**Files:** `packages/saved-data-e2e` (new), `.github/workflows/saved-data-e2e.yml`, skill `run-app-in-local-econumo`

- [ ] **Step 1: The job** builds Econumo from an input ref (default `main`) and Checklists from the branch, starts both, and runs Playwright with a persistent profile (`launchPersistentContext`) against the real shell. Cases: open twice online, then a fresh navigation offline → readable with the line; browser closed and reopened offline → readable; Econumo's list and the app's API hanging (routes that never answer, not refused) with the browser online → opens after ~4 s; a late list answer that withdrew the approval → frame and record gone; sign out, also with the logout request held and the tab closed during it → no record in IndexedDB `econumo-apps` (read directly), and an offline open shows the notice after signing in as a second user; back online → a tick goes through; Reset app → record gone, a second tab keeps working.
- [ ] **Step 2: Run** it in CI on the branch → green. The same script is runnable by hand from the skill. Safari, Firefox and the installed iPhone app stay manual (📱 in the regression plan).
- [ ] **Step 3: Commit**, push; mark the PR ready once CI is green. Merge right after Econumo's and the skill's.

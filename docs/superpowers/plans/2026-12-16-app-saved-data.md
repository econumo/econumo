# App Saved Data and Opening Offline Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An embedded app the user opened before opens offline, in its own interface, with the last data it saved; online, the same data shows at once while fresh data loads. First user: Checklists.

**Architecture:** Econumo keeps one opaque string per app in its own IndexedDB database `econumo-apps`, written only by the app through a `save` message and erased by Econumo alone. When the network is gone (or the app list does not answer within 4 seconds) and the restored list, the saved record and the 7-day approval confirmation all agree, the frame host mounts the app with `init.online: false` and `init.saved`, answers `authorize` with `error: "offline"`, and switches the same frame to online once a real list answer confirms the approval.

**Tech Stack:** Go (`internal/model`, `internal/authserver`), React 19 + TypeScript + vitest + `fake-indexeddb` (`web/src/features/apps`), `econumo/skills`, `econumo-apps` (TypeScript, Go).

**Spec:** `docs/superpowers/specs/2026-12-15-embedded-apps-offline-design.md`, sections "App standard changes", "Econumo" (Server, Saved data store, Offline opening, Online opening), "When saved data is deleted without being asked", "Dials", "econumo-apps" (Checklists), "Testing". Read `docs/internals/embedded-apps.md` and the previous plan, `docs/superpowers/plans/2026-12-15-app-reset.md`, too.

**Branch and order:** `feature/apps-saved-data` off `main`. PR #637 (notification switches) touches `internal/model/app_dto.go`, the apps goldens and Swagger: start Task 2 after it merges, or rebase onto it and regenerate. Econumo merges first, then `econumo/skills`, then `econumo-apps`.

**Not in this plan:** Share's saved report list (its own small change once Checklists works); writing offline (spec, "Later: writing offline"); keeping a frame alive in the background.

## Decisions that refine the spec

Task 1 writes these into the spec.

1. **Task 0 gates the build.** The report came from an installed iPhone app in airplane mode. WebKit may drop a third-party frame's worker or Cache Storage; then nothing in this plan opens Checklists offline on that phone (the user gets the offline notice, as now). If Task 0 fails, stop and take it back to the design (approach 3 of the spec), not to the plan.
2. **Saved data is not shown to an app opened by self-repair** (level 2), and a record marked suspect is not handed out at all until the app replaces it.
3. **`confirmedAt` comes from two server answers only**: a list answer of this session in which the app is approved with the record's approval, and an `issue-app-code` answer (the server checked the approval to issue it). Restored lists and `setQueryData` never move it.
4. **The 4-second wait** counts from the view's mount, and only a fetch that failed without an HTTP response (Axios error with no `response`), or no answer at all yet, counts as "no answer". An HTTP error is an answer.
5. **Checklists' Today page and agenda are not saved**: offline, Today shows "Available online" and the list page leaves out what needs the agenda. Shop lists are checklists.
6. **No browser tests in Econumo's CI in this round**, as in the reset plan: Econumo's CI has no browser setup. The scripted Chromium check in `econumo-apps` (Task 10) gains the saved-data cases the spec lists for CI (offline after a full browser restart, a server that hangs, sign-out leaves no record).
7. **The operator cannot delete saved data directly**: `offline: false` and `app:update <id> --refresh` deletes it on every device at the next list answer (spec, level 5). Documented, no CLI.
8. **`failed` after `client_outdated`** loses an unsent draft only in an app opened online; with writing offline out of scope, saved data never holds a draft. Documented for the writing-offline design.

## Global Constraints

- Manifest `offline` and the reset page are already shipped (#635); this plan adds no manifest field.
- `init` gains `online: boolean` (absent reads `true`) and `saved: { data: string, savedAt: string } | null` (`savedAt` RFC 3339 UTC; `null` unless the manifest says `offline`).
- Shell to app: `{econumo: 1, type: "online", online: boolean}` after `init`, when the state changes.
- App to shell: `{econumo: 1, type: "save", data: string | null}`; accepted only from an app with `offline: true`, in a generation to which a code was delivered, up to 1 MB of UTF-8 (`1_048_576` bytes). Anything else is ignored.
- `authorize` while offline → `{econumo: 1, type: "code", codeChallenge, error: "offline"}` at once; the reference client rejects with `Error('offline')`.
- Dials (shell constants): 7 days without a confirmed approval; 30 days since the save; 4 s wait for the list; 1 MB per app, 10 MB in all; 1 save a second per app, last wins; `ready` 10 s (existing).
- Database `econumo-apps`, store `saved`, key `[userId, issuer, appId]`; never a store in `econumo`.
- Epochs in `localStorage`: `econumo-apps-epoch` (all apps) and `econumo-apps-epoch:<appId>`; a missing epoch matches nothing.
- `BroadcastChannel` name `econumo-apps-saved`.
- Never persist a token, code or verifier; Econumo never reads inside `data`.
- An older app and an older Econumo keep working: unknown `init` fields and messages are ignored.
- `docs/apps/econumo-app.js` and `.d.ts` stay plain, without dependencies; `econumo-apps` copies them unchanged (hash-checked).
- All 11 catalogues in `locales/` get every new key, in the register each already uses. New events go into `METRICS`. Comments explain only what is not obvious.

## Review Focus

1. **Signed out, then offline**: no app opens with the previous user's data, in this tab or another, also if the tab was killed mid-erase (Tasks 3, 4).
2. **The phone says online but the server never answers**: the app opens offline after 4 seconds, and a late answer that withdraws the approval removes the frame and the record (Task 7).
3. **Approval withdrawn on another device, this one offline**: the app opens offline for at most 7 days after the last confirmation, then the notice (Tasks 3, 7).
4. **An app opened offline posts `save`**: ignored, so the one readable copy is never overwritten by what the app could not fetch (Task 6).
5. **One failed list poll while offline**: the launcher keeps the app and the restored list still opens it (Task 5).

---

### Task 0: Does an iPhone keep the app's code? (gate)

Not code. Ask Dmitry to run this on the installed iPhone app, Safari Web Inspector attached to the Checklists frame (memory: iOS PWA, measure on device):

1. Open Checklists twice online (production, `offline: true`, worker on).
2. Quit the installed app, reopen it, open Checklists again, then in the frame's console: `(await navigator.serviceWorker.getRegistrations()).length` and `await caches.keys()`.
3. Airplane mode, quit, reopen; in the frame's console with the app view open: the same two lines (the frame shows the notice today; that is fine).

Pass: a registration and the current build's cache in steps 2 and 3. Fail: stop here (Decision 1). Desktop Chromium does not need this check: the spec measured it.

### Task 1: The standard, the reference client, the spec

**Files:**
- Modify: `docs/apps/econumo-app.js`, `docs/apps/econumo-app.d.ts`, `docs/apps.md`, the spec
- Test: `web/src/features/apps/referenceClient.test.ts`

**Interfaces:**
- Produces (reference client): `EconumoInit.online: boolean`, `EconumoInit.saved: { data: string; savedAt: string } | null`, `frame.on('online', (online: boolean) => void)`, `frame.save(data: string | null): boolean` (false over 1 MB of UTF-8, nothing sent), `authorize` rejects `Error('offline')` on `error: "offline"`. `frame.init` still resolves once.

- [ ] **Step 1: Write the failing tests**: `init` without `online` reads `true`; `saved` passes through when well formed and reads `null` when not an object of two strings; `on('online')` fires on `{type: 'online', online: false}` and ignores a non-boolean; `save('x')` posts `{econumo: 1, type: 'save', data: 'x'}`, `save(null)` posts `data: null`, a string of 1 MB + 1 byte of UTF-8 (`'é'.repeat(524_289)`) returns false and posts nothing; a `code` answer with `error: 'offline'` rejects with `Error('offline')` and the next `authorize` uses a new challenge.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/referenceClient.test.ts` → FAIL.
- [ ] **Step 3: Implement** in the client and the `.d.ts`. In `docs/apps.md`: the new `init` fields, `online`, `save`, `error: "offline"`, the author rules of the spec's "Rules for authors" that concern saved data (schema number inside the string, only confirmed data, part ages, `online: false` disables writes and the network), the dials an author meets.
- [ ] **Step 4: Run** the same command → PASS. Write Decisions 2 to 8 into the spec under "Calls made here". **Commit** `feat(apps): Saved data and online state in the app standard`.

### Task 2: The server says which approval stands

**Files:**
- Modify: `internal/model/app_dto.go`, `internal/authserver/install.go` (`appView`), `internal/authserver/appcode.go`
- Test: `internal/authserver/*_test.go` (next to the existing `appView` and `IssueAppCode` tests), apiparity goldens, Swagger

**Interfaces:**
- Produces: `AppView.Approval string \`json:"approval"\``: the install's `approval_id` while `IsApproved` comes from a stored install, else `""` (also for an operator approval not yet stored); `IssueAppCodeResult.Approval string \`json:"approval"\``: the `ApprovalID` the code was issued under, from the same transaction. Frontend: `AppDto.approval: string`, `IssueAppCodeResultDto.approval: string`.

- [ ] **Step 1: Write the failing tests**: approved install → `approval` equals its id; not approved, not installed, operator-preinstalled before the first code → `""`; after `issue-app-code` on a preinstalled app the answer's `approval` equals the newly stored install's id and the next list says the same; a re-approval changes it.
- [ ] **Step 2: Run** `go test ./internal/authserver/` → FAIL.
- [ ] **Step 3: Implement**; add the two fields to `web/src/api/dto/apps.ts`; `appApproval(app: AppDto): string` in `queries.ts` (`""` when a restored list lacks the field).
- [ ] **Step 4: Run** `make swagger`, `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/`, inspect the diff (only the two fields), `make go-test` and `cd web && pnpm tsc -b` → PASS. **Commit** `feat(apps): Name the standing approval in the app list and the code answer`.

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
export interface SavedIdentity { userId: string; issuer: string; appId: string; origin: string; approval: string; permissions: AppPermission[]; granted: AppPermission[] }
export interface SavedRecord extends SavedIdentity { epochAll: string; epochApp: string; data: string; savedAt: number; confirmedAt: number; suspect: boolean }
export interface FrameEpochs { all: string; app: string }
/** Noted by a frame when it mounts; creates a missing epoch. */
export function frameEpochs(appId: string): FrameEpochs
/** The record if every identity field, both epochs and its age (30 days) allow it; deletes it otherwise. null when the store is off. */
export function readSaved(identity: SavedIdentity, now?: number): Promise<SavedRecord | null>
/** Coalesced per app, at most once per SAVE_INTERVAL_MS, last wins; dropped when `epochs` is no longer current or the token/user changed. */
export function writeSaved(identity: SavedIdentity, epochs: FrameEpochs, data: string, token: string): void
/** A server answer in which this approval stood (Decision 3); moves confirmedAt of a matching record. */
export function confirmApproval(userId: string, appId: string, approval: string, at: number): void
export function markSuspect(userId: string, appId: string): Promise<void>
/** New app epoch (synchronous), then erase, then announce. */
export function deleteSaved(appId: string): Promise<void>
/** New all-apps epoch (synchronous), then erase everything, then announce. */
export function deleteAllSaved(): Promise<void>
/** Another tab's or this tab's deletion: appId, or null for all. */
export function onSavedDeleted(fn: (appId: string | null) => void): () => void
/** At start: erases rows of another user (all when userId is null), with old epochs, or over 30 days. */
export function sweepSaved(userId: string | null): Promise<void>
/** Whether a record may open offline now: confirmedAt within 7 days and not in the future. */
export function confirmedForOffline(record: SavedRecord, now: number): boolean
export function resetSavedDataForTests(): void
```

- [ ] **Step 1: Write the failing tests** (`fake-indexeddb/auto`, fake timers):
  - Eligibility field by field: a record differing in any of `userId`, `issuer`, `appId`, `origin`, `approval`, `permissions`, `granted` is deleted on read, not skipped.
  - Epochs: a write after `deleteSaved` from a frame that noted the old epochs lands nowhere; a deletion between the write's message and its IndexedDB commit leaves no readable record; a missing epoch in `localStorage` (cleared by hand) makes every record unreadable; a record with an old epoch is erased by `sweepSaved` and before each write.
  - A stalled IndexedDB (an `open` that never succeeds): `deleteAllSaved` still makes every record unreadable at once (the epoch), and `readSaved` resolves `null`.
  - A tab that missed the broadcast: after `deleteSaved` in another tab (write the epoch key directly), `readSaved` in this tab returns `null`.
  - Coalescing: three writes in 300 ms → one IndexedDB put with the last data; one more after 1 s.
  - Limits: a total over 10 MB drops the least recently saved app first; a record over 30 days is deleted on read and by `sweepSaved` even with a fresh `confirmedAt`; `confirmedForOffline` false at 7 days + 1 ms and for a `confirmedAt` in the future.
  - `confirmApproval` with another approval does not move `confirmedAt`.
  - Any IndexedDB error turns the store off for the tab: reads `null`, writes dropped, no throw.
  - `onSavedDeleted` fires in this tab and through `BroadcastChannel` (where defined).
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/savedData.test.ts` → FAIL.
- [ ] **Step 3: Implement** with raw IndexedDB as `web/src/lib/db.ts` does (no new dependency), one connection, `onversionchange` closes it. Size is measured as UTF-8 bytes of `data`. Each read and write checks `getToken()` and `getSessionUserId()` against the identity's user and the writer's token.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): A saved data store per app`.

### Task 4: When saved data goes without being asked

**Files:**
- Modify: `web/src/features/apps/session.ts`, `web/src/features/apps/queries.ts`, `web/src/features/auth/localSignOut.ts`, `web/src/features/auth/LogoutPage.tsx`, `web/src/features/auth/queries.ts` and `oauthQueries.ts` (sign-in), `web/src/features/authserver/queries.ts` (revoke), `web/src/main.tsx`
- Create: `web/src/features/apps/savedReconcile.ts`, `savedReconcile.test.ts`
- Test: `session.test.ts`, `queries.test.tsx`, `localSignOut` and `LogoutPage` tests

**Interfaces:**
- Consumes: Task 3.
- Produces: `reconcileSaved(apps: AppDto[], userId: string, at: number): Promise<void>` in `savedReconcile.ts`: the one function that applies the spec's table to a real list answer (deletes the record of every app missing, uninstalled, not approved, `notForServer`, `offline: false`, or with another approval, origin, permissions or granted; calls `confirmApproval` for the rest). `endAppsSession` also calls `deleteAllSaved()` and returns its promise.

- [ ] **Step 1: Write the failing tests**, one per row of the spec's table:
  - `fetchAppsForSession` success of the same session runs `reconcileSaved` with the answer; a `SessionChangedError` runs nothing; a restored list and `setQueryData` run nothing.
  - Sign-out (`LogoutPage`): `deleteAllSaved` is called before `logout()` is sent; `signOutLocally` waits for the erase at most 1.5 s (a stalled IndexedDB does not hold the redirect).
  - 401 / expired session and account deletion (both through `signOutLocally`): all records gone.
  - A session change in another tab (`installAppsSessionListener`): all gone in this tab too.
  - Sign-in as another user: records of the previous user are gone before the first list (`sweepSaved(newUserId)`).
  - Uninstall success, and revoke in Connected apps of an embeddable app (`ConnectedAppDto.clientId`): that app's record gone without waiting for the list.
  - Start (`main.tsx`): `sweepSaved(getSessionUserId())` runs before the router mounts any app view.
  - An owed code reset is still owed after sign-out (unchanged from #635).
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/features/auth src/features/authserver` → FAIL.
- [ ] **Step 3: Implement.** `authorize` refusals and `save: null` are wired in Task 7, where the host has them.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): Delete saved data with the session, the approval or the app`.

### Task 5: The last good list survives a failed refresh

**Files:**
- Modify: `web/src/lib/queryPersist.ts`, `web/src/features/apps/persist.ts`
- Test: `web/src/lib/queryPersist.test.ts`, `persist.test.ts`, `SidebarApps.test.tsx`

**Interfaces:**
- Produces: the apps query is written with its data whatever its status (as `isHeldBridgeList` does for bridges: status rewritten to `success`), still fenced by session and epoch in `trimPersistedApps`.

- [ ] **Step 1: Write the failing tests**: after a successful list then two failed polls (status `error`, data kept), the written snapshot still holds the list; restored in a new client the launcher shows the app; a list queued before a sign-out is still not written (existing test keeps passing); `hasNotifications` is still `false` in the snapshot.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/lib/queryPersist.test.ts src/features/apps/persist.test.ts src/features/apps/SidebarApps.test.tsx` → FAIL.
- [ ] **Step 3: Implement**: generalize `isHeldBridgeList` into a held-list check for both keys.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `fix(apps): Keep the last good app list through a failed refresh`.

### Task 6: The controller: `save`, `online`, `authorize` offline

**Files:**
- Modify: `web/src/features/apps/protocol.ts`, `frameController.ts`, `web/src/api/apps.ts` (if the code answer type lives there)
- Test: `protocol.test.ts`, `frameController.test.ts`

**Interfaces:**
- Consumes: Task 1 (message shapes), Task 2 (`IssueAppCodeResultDto.approval`).
- Produces:
  - `InitPayload` gains `online: boolean` and `saved: { data: string; savedAt: string } | null`.
  - `ShellMessage` gains `{econumo: 1; type: 'online'; online: boolean}` and `{econumo: 1; type: 'code'; codeChallenge: string; error: 'offline'}`; `AppMessage` gains `{type: 'save'; data: string | null}`; `SAVE_MAX_BYTES = 1_048_576` in `protocol.ts`.
  - `FrameControllerDeps` gains `isOnline(): boolean`, `onSave(data: string | null): void`, `onCodeIssued(approval: string): void`.
  - `FrameController` gains `setOnline(online: boolean): void`.

- [ ] **Step 1: Write the failing tests**:
  - `parseAppMessage`: `save` with a string up to 1 MB of UTF-8 or `null` accepted; over 1 MB, a number, a missing `data` → `null`.
  - `save` before any code was delivered in this generation → `onSave` not called; after a delivered code → called; after a refused code only → not called; a new generation (load, second `ready`) needs a new code.
  - `authorize` while `isOnline()` is false → `{type: 'code', codeChallenge, error: 'offline'}` at once, no `issueCode` call; the same challenge again is ignored, a new one while still offline gets the same answer.
  - A code request in flight when `setOnline(false)` is called: its late answer is dropped, `inFlight` cleared, so an `authorize` after `setOnline(true)` is sent at once.
  - `setOnline` posts `{type: 'online', online}` only after `init` and only on a change; `init` carries `online` and `saved` from `initPayload()`.
  - A delivered code calls `onCodeIssued(result.approval)`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/protocol.test.ts src/features/apps/frameController.test.ts` → FAIL.
- [ ] **Step 3: Implement**; a connection epoch in the controller drops answers from before a drop.
- [ ] **Step 4: Run** the same command and `pnpm tsc -b` → PASS. **Commit** `feat(apps): Save and online messages in the frame controller`.

### Task 7: Opening offline, the line above the frame, back online

**Files:**
- Create: `web/src/features/apps/offlineOpen.ts`, `offlineOpen.test.ts`
- Modify: `useAppView.ts`, `AppViewBody.tsx`, `AppFrameHost.tsx`, `useFrameAttempts.ts`, `AppPage.tsx`, `web/src/components/OfflineNotice.tsx`, `web/src/lib/metrics.ts`, `locales/*.json`
- Test: `AppFrameHost.test.tsx`, `AppPage.test.tsx`, `offline-notice-coverage.test.ts` if it needs the new prop

**Interfaces:**
- Consumes: Tasks 3, 4, 6.
- Produces:
  - `OFFLINE_LIST_WAIT_MS = 4_000` in `offlineOpen.ts`.
  - `offlineOpenable(app: AppDto | undefined, record: SavedRecord | null, ctx: { now: number; locked: boolean; userId: string | null }): boolean`: manifest `offline`; installed, approved, not `notForServer`, not Econumo's origin; a record; `confirmedForOffline`; not suspect; lock open.
  - `useSavedRecord(app: AppDto | undefined): { record: SavedRecord | null; loaded: boolean }`.
  - `AppView` gains `listStalled: boolean`: no answer after `OFFLINE_LIST_WAIT_MS` from mount, or the last fetch failed without an HTTP response.
  - `AppFrameHostProps` gains `mode: 'online' | 'offline'` and `saved: SavedRecord | null`.
  - `OfflineNotice` gains `force?: boolean` (shown even while the browser says online).
  - `METRICS.APP_OPEN_OFFLINE = 'appAppOpenOffline'`, fired at the first `ready` of a frame mounted offline.

Copy (`apps.frame`, en): `offlineSaved`: "Offline. Saved {{ago}}. You can read but not change anything." (`ago` from `Intl.RelativeTimeFormat` in the UI language, e.g. "12 minutes ago").

| Event | Result |
|---|---|
| Browser offline, or `listStalled`, and `offlineOpenable` | host in `offline` mode: line above the frame, `init.online: false`, `init.saved` from the record |
| The same but not `offlineOpenable` | `OfflineNotice force` (today's notice, also when the browser claims online) |
| A fresh list answer arrives: app installed, approved, same approval, same `appFrameKey` | the same frame: `setOnline(true)`, line removed; the app authorizes again |
| A fresh list answer that differs in any of these | frame removed, `deleteSaved`, the state the list gives |
| Online mount, `offlineOpenable` minus the 7-day and offline conditions | `init.saved` from the record, `init.online: true` |
| Self-repair reopen (level 2) | `init.saved: null` |
| Frame opened online, connection drops | stays, gets `online: false`; `authorize` answered `offline` |
| `save` (controller accepted it) | `writeSaved` with the identity of the live app and the latest approval of list and code answer; `null` → `deleteSaved` |
| Refusal `not_approved`, `manifest_changed`, `not_found`, `not_installed`, `not_for_server` | `deleteSaved`, then as today |
| No `ready` in 10 s offline | the offline notice replaces the frame; record kept |
| `failed` offline | the offline notice, `markSuspect`, reset owed (as today) |
| Offline frame reaches 7 days since `confirmedAt` while open | frame closed, the offline notice |
| `onSavedDeleted` for this app or all | its frame removed; offline mode shows the notice, online mode refetches the list |
| `pagehide` | frame hidden; on `pageshow` with `persisted`: session, lock, approval and 7 days checked again before it shows |

- [ ] **Step 1: Write the failing tests**: one per row; and "a list that hangs (never settles) opens offline after 4 s, a list that answers 500 shows the list error, never offline"; "offline mount, then the restored list's approval differs from the late answer: frame gone, record gone"; "offline mount after a restart with a list restored from storage only (no fetch yet), lock open"; "app lock on: notice, no frame"; "the user signs out in another tab while the offline frame is open: session notice, no record"; "the frame's `save` in offline mode is ignored"; `APP_OPEN_OFFLINE` fires once. Use a real `savedData` with `fake-indexeddb`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/lib/offline-notice-coverage.test.ts` → FAIL.
- [ ] **Step 3: Implement.** The `fresh` gate stays the only way to mount online; the offline path is a second, separate condition in `AppViewBody` before the `!online` branch. The host notes `frameEpochs(app.id)` when it mounts and passes them to `writeSaved`. The line is Econumo's, above the frame, not over it.
- [ ] **Step 4: Run** the same command, then `pnpm vitest run src/lib` (metrics and offline coverage) and `pnpm tsc -b` → PASS.
- [ ] **Step 5: Translate** `offlineSaved`; run `go test ./internal/test/i18ntest/` → PASS. **Commit** `feat(apps): Open an app offline with its saved data`.

### Task 8: Docs and the regression plan

**Files:**
- Modify: `docs/internals/embedded-apps.md`, `docs/internals/frontend.md`, `docs/regression-test-plan.md` (section 12d, 📱 marks), `CLAUDE.md` only if a frozen contract changed (it did not)

- [ ] **Step 1: Document.** Internals: the store (database, key, epochs, broadcast, limits), the deletion table and where each row is wired, `confirmedAt`, the offline gate and the table of Task 7, operator removal (Decision 7). Frontend: the `econumo-apps` database next to `econumo`. Regression plan: open Checklists online twice, then offline (airplane mode 📱) → readable with the line; sign out → offline open shows the notice; uninstall → same; server hanging (stop it with the browser online) → opens after ~4 s; back online → the line goes and ticking works.
- [ ] **Step 2: Run** `make go-lint` and `cd web && pnpm lint && pnpm tsc -b && pnpm vitest run src/features/apps src/lib`. **Commit** `docs(apps): Saved data and opening offline`. Then `agent-review`, a draft PR, and ready once CI is green.

### Task 9: `econumo/skills`: `build-econumo-app`

**Files:** `skills/build-econumo-app` in `econumo/skills`, feature branch, its own PR.

- [ ] **Step 1: Update** the contract (`init.online`, `init.saved`, `online`, `save`, `error: "offline"`), copy `econumo-app.js` and `.d.ts`, the dials an author meets, `local-testing.md` gains an offline pass, the starter app gets the worker and a `save` of its one list, and the review checklist gains: no token in `save`, a schema number in the string, only confirmed data saved, every write control disabled with `online: false`, no network call offline.
- [ ] **Step 2: Check** that the copied files equal `docs/apps/`. **Commit**, push, draft PR; merge after Econumo's.

### Task 10: `econumo-apps`: Checklists saves and reads offline

In `econumo-apps`, feature branch. Sync from Econumo's merge commit.

**Files:** `packages/econumo-app/upstream/*` (sync), `packages/econumo-app/src/{bootstrap,session,connection}.ts`, `apps/checklists/web/src/api/checklists.ts`, a new `apps/checklists/web/src/features/saved/` (store of parts, schema number), `ChecklistsPage.tsx`, `ChecklistPage.tsx`, `TodayPage.tsx`, every write control in Checklists, `locales` of the app, `packages/code-cache-e2e`, skills `offline-econumo-app`, `run-app-in-local-econumo`, `style-econumo-app`, `docs/architecture.md`

- [ ] **Step 1: The package.** `init.online` and the `online` message drive an `offline` state; while offline `renew()` rejects with `Error('offline')` without a retry loop; `online: true` starts the session. Tests in the package.
- [ ] **Step 2: Saving.** One string: `{v: 1, list: {at, data}, checklists: {[id]: {at, openedAt, data}}}`. Built from server answers (the list query and each checklist query's fetch results), never from the React Query cache or the write queue. Contents of checklists opened on this device, most recently opened first, until the string is about 900 KB. A list answer drops checklists no longer in it; a 404 drops that one. Parts over 30 days are dropped. `frame.save` after each change, the shell coalesces. Tests: a write queued but not answered is not in the string; a checklist removed from the list leaves the string.
- [ ] **Step 3: Reading offline.** Opened with `online: false`: the list and the saved checklists render from `saved`; a checklist not saved shows "Open this list online first"; contents older than their list entry show "Changed since. Go online to update"; Today shows "Available online" (Decision 5); every write control is disabled; no request to the app's API. On `online: true`: authorize, fetch, replace. Tests for each.
- [ ] **Step 4: Browser check** (`run-app-in-local-econumo`, Task 7 of the reset plan's script extended): open twice, go offline in DevTools → readable; restart the browser offline → readable; app server and Econumo hanging (not refusing) → opens after ~4 s; sign out → offline open shows the notice; back online → ticking works. Run against Econumo's branch.
- [ ] **Step 5: Commit**, push, `agent-review`, draft PR, ready once CI is green. Merge right after Econumo's and the skill's.

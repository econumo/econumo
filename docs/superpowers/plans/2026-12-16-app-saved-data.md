# App Saved Data and Opening Offline Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An embedded app the user opened before opens offline, in its own interface, with the last data it saved; online, the same data shows at once while fresh data loads. First user: Checklists.

**Architecture:** Econumo keeps one opaque string per app in its own IndexedDB database `econumo-apps`, beside the app's launcher entry, so the record alone decides an offline open. Two `localStorage` keys per app make every withdrawal instant in every tab: `econumo-app-stop:<appId>` (the authority) and `econumo-app-repair:<appId>` (the repair generation); a record is usable only while the hash of the current session token and both key values equal the ones it was written under. One frame per app may replace the data (Web Lock `econumo-app-save:<appId>`), only online and only with a code delivered after the latest connection drop; any frame that ever got a code may withdraw (`save(null)`). Sign-out removes every stop key and the token synchronously before anything else.

**Tech Stack:** Go (`internal/model`, `internal/authserver`), React 19 + TypeScript + vitest + `fake-indexeddb` (`web/src/features/apps`, `web/src/features/auth`, `web/src/api`, `web/src/lib`), `econumo/skills`, `econumo-apps` (TypeScript, Go, Playwright).

**Spec:** `docs/superpowers/specs/2026-12-15-embedded-apps-offline-design.md`. The section "Amendment 2026-12-16" is authoritative (cuts 1 to 4, the record as offline truth, stop and repair keys, suspect records, IndexedDB stalls, Checklists, Known limits, Testing); the body sections were rewritten to match it. Read `docs/internals/embedded-apps.md` and `docs/superpowers/plans/2026-12-15-app-reset.md` too.

**Branch and order:** Econumo on `feature/apps-saved-data` (Tasks 1 to 12, one PR), then `econumo/skills` (Task 13), then `econumo-apps` (Tasks 14 and 15). Each later repo starts from the merge commit before it.

**Not in this plan:** Share's saved report list (its own small change once Checklists works); writing offline (spec, "Later: writing offline"); keeping a frame alive in the background.

## Decisions that refine the spec

Task 12 writes these into the spec under "Calls made here, not by the owner".

1. **Account deletion removes the stop keys, not the token, before the request.** Spec lines 341-342 and 631 ask for the token too, but `DeleteDataPage.submitSchedule` keeps the user on the step after a 400 (code expired), a 429 and an immediate deletion's 500, which needs the session. Removing every stop key first already makes every record unusable at once in every tab; the token goes after the answer as today (`signOutLocally`, or `finishDeletionCleanup` on a 401). Needs the owner's OK; if the token must go first, Task 3 sends the schedule request with the captured token (as the logout request) and a refused request ends on the login page.
2. **`offline` is already on the list.** `AppView.Offline` / `AppDto.offline` shipped in #635; Task 2 adds only `approval` to the list.
3. **`saved` and the frame's own moves.** "A frame that received `saved`" (spec line 253) means a non-null `saved`: an empty-approval frame (Cut 3), which gets `saved: null` and never saves a string, is not removed when its own first code materializes the approval. The frame whose `save(null)` removed the stop key is exempt from its own move while the key is still absent ("the lock tells", line 255: nothing was written since).
4. **The authority hash is synchronous**: `cyrb53` over the JSON of the fields, hex. Every comparison must be synchronous; secrecy is not needed (sign-out removes the keys).
5. **"After a sign-in"** (line 159) is the first time a session hash is computed for a new token string: rows of another session are erased then, at start, and before each write.
6. **The list's session stamp** rides beside the data, not in it, keyed by the `Query` (structural sharing keeps the previous array or copies it, so an array key would miss). The query function puts a `ListStamp` (session hash and the `ListStart` key snapshot, both taken at fetch start) in a slot for the fetch it runs (one fetch per query at a time); `answers.ts`'s cache subscription moves it to a `WeakMap<Query, ListStamp>` on that fetch's non-manual `success`. The persister writes it into the dehydrated apps entry as `econumoSession` and drops an entry on restore whose stamp is missing or not the current session's. The cached data stays `AppDto[]`.
7. **Revoking a client that is not an embedded app** answers `appId: ""`, `approval: ""`.
8. **Browser tests with saved data run in `econumo-apps` CI** (amendment, Testing), against Econumo built from a given ref with a persistent profile (Task 15).
9. **Checklists' Today page and agenda are not saved**: offline, Today shows "Available online" and the list page leaves out what needs the agenda.
10. **The operator cannot delete saved data directly**: `offline: false` and `app:update <id> --refresh` deletes it on every device at the next list answer. Documented, no CLI.

## Global Constraints

- Go is `/usr/local/go/bin/go`; prefix commands with `GOTOOLCHAIN=go1.27.1` if the module asks for it. Web commands run in `web/`.
- No new route, so no `middleware.AppAccessRoutes` entry and no audit subject or verb; the changed answers (`get-app-list`, `issue-app-code`, `uninstall-app`, `revoke-connected-app`) regenerate goldens with `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/` and Swagger with `make swagger`. Never hand-edit a golden.
- `init` gains `online: boolean` (absent reads `true`) and `saved: { data: string, savedAt: string } | null` (`savedAt` RFC 3339 UTC). `saved` is present (also as `null`) exactly when the shell takes `save`; it is `null` unless the live entry says `offline: true` and a usable record matches.
- Shell to app: `{econumo: 1, type: "online", online: boolean}` after `init`, on a change. `authorize` while offline: `{econumo: 1, type: "code", codeChallenge, error: "offline"}` at once.
- App to shell: `{econumo: 1, type: "save", data: string | null}`; a string only up to 1 MB of UTF-8 (`1_048_576` bytes).
- Dials (shell constants): 7 days from `confirmedAt` (not in the future); 30 days from `savedAt`; 4 s list wait before opening offline; 15 s per list attempt, then retries at 5, 10, 20, then every 60 s; 15 s per `issue-app-code`; the reference client waits 20 s for a code, one attempt; 1.5 s for every IndexedDB read the opening waits for, for every lock decision and for a reset's row deletion; 1 MB per app, 10 MB in all, least recently saved goes first; 1 string save a second per app, last wins, `null` never coalesced; `ready` 10 s, first `ready` 20 s (existing).
- `localStorage`: `econumo-app-stop:<appId>` = JSON `{id, grant, access}`, `econumo-app-repair:<appId>` = a random string. Both are replaced whole, never written back to an older value, never allowlisted in `web/src/lib/signOutStorage.ts` (a sign-out clears them; the kept prefix `econumo-app-reset` matches neither). A missing or unreadable key matches nothing.
- Web Locks: `econumo-app-save:<appId>` (lifetime of a frame, `ifAvailable`), `econumo-app-authority:<appId>` (short read-check-write). Without `navigator.locks` the store is off and apps open online as today; removals still run.
- IndexedDB: database `econumo-apps` (never a store in `econumo`), store `saved`, key `[userId, issuer, appId]`. Any IndexedDB failure turns the store off for the tab.
- Never persist a token, code or verifier; Econumo never reads inside `data`.
- An older app and an older shell keep working: unknown `init` fields and messages are ignored.
- `docs/apps/econumo-app.js` and `.d.ts` stay plain, without dependencies; `econumo-apps` and the skill copy them unchanged (hash-checked).
- All 11 catalogues in `locales/` get every new key, in the register each already uses (de Sie, nl u, fr vous, pt European). New events go into `METRICS`. Comments only for the non-obvious why.
- **Known limits** (spec, "Known limits"): races between several tabs within the same moment are accepted. Add no cross-tab coordination beyond what a task names; a reviewer who finds one points to that section.
- The shipped `appsEpoch` in `persist.ts` / `queryPersist.ts` stays; none of the old plan's epochs, sign-out marker or `BroadcastChannel` are built.

## Review Focus

1. **`localStorage` full** (the Vue `store/*` case on the owner's iPhone): the stop key cannot be created at mount, so the app opens and signs in online with saving off, and a later sign-out still signs out. Test in Task 4 (`ensureAppKeys` with a throwing `setItem`) and Task 9 (host with full storage opens online, `saved: null`).
2. **No Web Locks** (an older WebView, a desktop shell build): apps open online exactly as today, `saved: null`, no save accepted, offline open shows the notice. Test in Task 9.
3. **IndexedDB that never answers** (iOS after a background kill): the online open goes on after 1.5 s with `saved: null` and that frame never saves; offline shows the notice, not a spinner. Test in Task 9 and Task 10.
4. **First open of an operator-preinstalled app** (`approval: ""`): it opens and signs in, saves nothing in that frame, and its first code does not remove it; the second open saves; an offline open after only the first open shows the notice. Test in Task 9.
5. **A server that hangs rather than refuses** with the browser online: the view opens offline after 4 s, every attempt is aborted at 15 s and retried on schedule, and the first answer that shows the app brings the same frame back online. Test in Task 10 (fake timers, an Axios adapter that never settles).

---

### Task 0: Does an iPhone keep the app's code? (gate) — DONE

- [x] Passed on the owner's installed iPhone app on 2026-12-16 (airplane mode, relaunched): a Checklists frame inserted by hand loaded its cached build and said `ready` (spec, amendment). Approach 2 stands.

### Task 1: The standard and the reference client

**Files:**
- Modify: `docs/apps/econumo-app.js`, `docs/apps/econumo-app.d.ts`, `docs/apps.md`
- Test: `web/src/features/apps/referenceClient.test.ts`

**Interfaces:**
- Produces (reference client): `EconumoInit.online: boolean`; `EconumoInit.saved?: { data: string; savedAt: string } | null` (absent: the shell does not take `save`); `frame.on('online', (online: boolean) => void)`; `frame.save(data: string | null): boolean`; `authorize` rejects `Error('offline')`; `CODE_TIMEOUT_MS = 20_000`, one attempt.

- [ ] **Step 1: Write the failing tests** in `referenceClient.test.ts`:
  - `init without online reads true`; `init keeps saved absent apart from null` (`'saved' in info` false for an older shell, `info.saved === null` for `saved: null`, an object of two strings passes, anything else reads `null`).
  - `on('online') fires on a boolean and ignores anything else`.
  - `save posts a string and null`: `save('x')` → `true`, posts `{econumo: 1, type: 'save', data: 'x'}`; `save(null)` → `true`, `data: null`.
  - `save refuses without a shell that announced saving`: before `init`, and after an `init` without `saved` → `false`, nothing posted.
  - `save refuses over 1 MB of UTF-8`: `'é'.repeat(524_289)` → `false`, nothing posted; `'é'.repeat(524_288)` → `true`; a number → `false`.
  - `authorize rejects offline`: a `code` answer `{error: 'offline'}` → `Error('offline')`; an `authorize` waiting when `{type: 'online', online: false}` arrives rejects at once with `Error('offline')`, and the next call posts a new challenge.
  - `authorize waits 20 s, one attempt`: no answer → one `authorize` posted, `Error('timeout')` at 20 000 ms.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/referenceClient.test.ts` → FAIL.
- [ ] **Step 3: Implement** in the client and the `.d.ts`. `docs/apps.md`: the `init` fields, `online`, `save` (string only from the app's one saving frame, online, with a code delivered after the latest drop; `null` from any frame that got a code; `true` means validated and posted, never stored), `error: "offline"`, the author rules of the spec's "Rules for authors" about saved data (schema number inside the string, only confirmed data, `save(null)` at once on a confirmed loss of access, part ages, `online: false` disables writes and every network call, abandon a session start in flight on `online: false`), and the dials an author meets.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): Saved data and online state in the app standard`.

### Task 2: The server names the approval

**Files:**
- Modify: `internal/model/app_dto.go`, `internal/model/authserver_dto.go`, `internal/authserver/install.go` (`appView`, `UninstallApp`), `internal/authserver/appcode.go`, `internal/authserver/grants.go`, `internal/authserver/api/apps.go`, `internal/authserver/api/authserver.go`, `web/src/api/dto/apps.ts`, `web/src/api/apps.ts`, `web/src/api/authserver.ts`, `web/src/features/apps/queries.ts`, the typed app fixtures the compiler names
- Test: `internal/authserver/install_test.go`, `appcode_test.go`, `grants_test.go`, apiparity goldens, Swagger

**Interfaces:**
- Produces (Go): `AppView.Approval string \`json:"approval"\``: the stored install's `ApprovalID` while `IsApproved` comes from it, else `""` (an operator approval not yet stored included). `IssueAppCodeResult.Approval string \`json:"approval"\``: the `in.ApprovalID` the code was issued under, same transaction. `model.AppRemovalResult{AppID string \`json:"appId"\`; Approval string \`json:"approval"\`}`, answered by `uninstall-app` (replacing `AppEmptyResult` there only) and `revoke-connected-app` (replacing `RevokeConnectedAppResult`); `RevokeConnectedApp(ctx, userID, grantID) (model.AppRemovalResult, error)`; `UninstallApp(...) (model.AppRemovalResult, error)`.
- Produces (web): `AppDto.approval: string`, `IssueAppCodeResultDto.approval: string`, `AppRemovalDto { appId: string; approval: string }`; `uninstallApp(id): Promise<AppRemovalDto>`, `revokeConnectedApp(id): Promise<AppRemovalDto>`; `appApproval(app: AppDto): string` in `queries.ts` (`""` when a restored list lacks the field).

- [ ] **Step 1: Write the failing tests**:
  - `TestAppView_Approval`: approved install → its id; not approved, not installed, uninstalled, operator-preinstalled before its first code → `""`.
  - `TestIssueAppCode_AnswersApproval`: a preinstalled app's first code answers the newly stored id and the next list says the same; repeating the same consent keeps the id; a new approval after a revoke changes it.
  - `TestUninstallApp_AnswersRemovedApproval`: answers `{appId, approval}` read in the attempt that committed (read inside `inv.before`, under the locks; a skipped attempt's value is discarded); `""` for a preinstalled app never opened.
  - `TestRevokeConnectedApp_AnswersAppAndApproval`: an embedded app's grant → its client id and the approval dropped, read inside the transaction after `lockUsersAndClient`; an MCP client → `{"", ""}`.
- [ ] **Step 2: Run** `go test ./internal/authserver/` → FAIL.
- [ ] **Step 3: Implement.** Update the two handlers' `@Success` blocks to `data=model.AppRemovalResult`. Add `approval: ''` to the typed fixtures.
- [ ] **Step 4: Run** `make swagger`, `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/`, inspect the diff (only `approval`, `appId`), `make go-test`, `cd web && pnpm tsc -b && pnpm vitest run src/features/apps src/api src/features/authserver` → PASS. **Commit** `feat(apps): Name the approval in the app list, the code answer and removals`.

### Task 3: Session-safe sign-out and account deletion

Changes LogoutPage, `signOutLocally` and the 401 path for every user, apps or not.

**Files:**
- Create: `web/src/features/apps/appKeys.ts` (the leaf part only), `web/src/lib/retiredSession.ts`, `web/src/lib/signOutStorage.test.ts`
- Modify: `web/src/api/client.ts` (request interceptor, `expireSession`, `finishDeletionCleanup`, `resumeDeletionCleanup`), `web/src/api/user.ts` (`logout`), `web/src/api/notification.ts` (`removeChannelDevice`), `web/src/features/notifications/push/operations.ts` (`signOutPush`), `web/src/features/auth/localSignOut.ts`, `web/src/features/auth/LogoutPage.tsx`, `web/src/features/settings/DeleteDataPage.tsx`, `docs/regression-test-plan.md` (section 2, Logout; section 12, data deletion)
- Test: `localSignOut.test.ts`, `LogoutPage.test.tsx`, `web/src/api/client.test.ts`, `DeleteDataPage.test.tsx`, `signOutStorage.test.ts`

**Interfaces:**
- Produces:
  - `appKeys.ts`: `STOP_KEY_PREFIX = 'econumo-app-stop:'`, `REPAIR_KEY_PREFIX = 'econumo-app-repair:'`, `removeAllStopKeys(): void` (every `econumo-app-stop:` key, synchronous, never throws).
  - `retiredSession.ts`: `interface RetiredSession { token: string; userId: string | null; base: string }`; `retireSession(): RetiredSession | null` — captures token, user (`getSessionUserId()`, else the cached user's id) and `backendHost()`, then `removeAllStopKeys()`, then `removeToken()`, all synchronous; `null` when no token. `noNewSession(): boolean` — `getToken() === null`.
  - `AxiosRequestConfig.retired?: { token: string; base: string; push: boolean }`: the interceptor sends `Bearer <token>` and never reads `getToken()`; it cancels the request unless its URL's origin is `new URL(base).origin` and, with `push`, also the page's origin (today's `pushOriginOk`, against the captured base); the desktop-shell rule still runs first. Its 401 is owned (no `expireSession`).
  - `logout(retired: RetiredSession): Promise<LogoutResultDto>` posts to `${retired.base}/api/v1/user/logout-user`. `signOutPush(retired: RetiredSession, boundMs?)` replaces `signOutPush(ctx: PushContext, …)`; `removeChannelDevice` takes `{ token, base }` and sends `retired: {…, push: true}`.
  - `signOutLocally(opts?: { keepPendingWrites?: boolean; keepAppLock?: boolean; retired?: RetiredSession | null })`: retires the session itself when `retired` is not given; resets analytics when it retired one; every storage step after the retirement (app lock config, `clearSignedOutStorage`, `clearPersistedQueryCache`, `clearPendingWrites`, drafts) runs only while `noNewSession()`; in-memory steps (`endAppsSession`, `endAuditSession`) always run.

- [ ] **Step 1: Write the failing tests**:
  - `signOutStorage.test.ts`: `clears stop and repair keys`: `econumo-app-stop:a`, `econumo-app-repair:a` gone after `clearSignedOutStorage()`; `econumo-app-reset:https://x` and `econumo-app-reset-done:https://x` kept.
  - `LogoutPage.test.tsx`: `retires the session before any request`: at the moment `removeChannelDevice` and `logout-user` are sent, `localStorage` has no `token` and no `econumo-app-stop:` key, and both carry `Authorization: Bearer <old token>` and go to the captured base; `logout-user held forever, tab closed`: token and stop keys already gone; `server address changed meanwhile`: requests still go to the captured base; `a sign-in in another tab during the logout request`: the new `token`, its query cache and its app lock config survive; `USER_LOGOUT carries the outgoing user` and analytics is reset after it.
  - `client.test.ts`: `retired requests ignore the current token`; `retired push request to another origin is cancelled`; `a 401 on a retired request ends nothing`; `expireSession removes every stop key before the token`.
  - `localSignOut.test.ts`: `retires when called with a token` (stop keys and token removed first, in that order); `leaves a new session alone` (a token stored between retirement and the awaits: no storage step runs).
  - `DeleteDataPage.test.tsx`: `stop keys go before the schedule request` (none left when it is sent; the token is still there); `a 429 keeps the step and the session`; `success signs out` (token gone, redirect as today); `finishDeletionCleanup and resumeDeletionCleanup retire first`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/lib/signOutStorage.test.ts src/features/auth src/api/client.test.ts src/features/settings/DeleteDataPage.test.tsx src/features/notifications` → FAIL.
- [ ] **Step 3: Implement.** LogoutPage: `const retired = retireSession()` first; then `signOutPush(retired)`, `logout(retired)`, `trackEvent(USER_LOGOUT)`, `signOutLocally({ ...opts, retired })`, `signOutPushLocal(retired.userId, hashes)` only while `noNewSession()`; the redirect rules stay. `expireSession`: `retireSession()` replaces `removeToken()`. DeleteDataPage: `removeAllStopKeys()` right before `scheduleDeletion.mutateAsync` (Decision 1). Leave `econumo-app-stop:`/`econumo-app-repair:` out of `KEPT_PREFIXES`.
- [ ] **Step 4: Run** the same command and `pnpm tsc -b` → PASS.
- [ ] **Step 5: Regression plan.** Section 2, Logout: "with the server hanging (devtools: block `logout-user`), Log out still lands on the login page; devtools localStorage holds no `token`, `econumo-app-stop:` or `econumo-app-repair:` key while the request is pending". Section 12, deletion: "Confirm deletion: while `schedule-user-deletion` is pending no `econumo-app-stop:` key is left; a wrong code keeps the step signed in". **Commit** `fix(auth): Retire the session before the sign-out requests`.

### Task 4: Session hash, stop and repair keys, locks

**Files:**
- Create: `web/src/features/apps/sessionHash.ts`, `web/src/features/apps/webLocks.ts`, tests beside them and `appKeys.test.ts`
- Modify: `web/src/features/apps/appKeys.ts`

**Interfaces:**
- Consumes: Task 3 (`STOP_KEY_PREFIX`, `REPAIR_KEY_PREFIX`, `removeAllStopKeys`).
- Produces:

```ts
// sessionHash.ts
export function hashToken(token: string): Promise<string>          // SHA-256 hex, crypto.subtle
export function sessionHashNow(): string | null                    // sync: known hash of getToken(), compared by token string first
export function ensureSessionHash(): Promise<string | null>
export function onNewSessionHash(fn: (hash: string) => void): () => void  // first hash per token string (Decision 5)
// webLocks.ts
export const LOCK_DECISION_MS = 1_500
export interface HeldLock { release(): void }
export function holdLockIfAvailable(name: string): Promise<HeldLock | null>  // decided in the callback; rejection, 1.5 s without a callback, or no navigator.locks → null (a late grant is released at once)
export function runUnderLock<T>(name: string, fn: () => T): Promise<{ ran: true; value: T } | { ran: false }>  // waits 1.5 s, a late callback does nothing
// appKeys.ts (adds)
export interface StopValue { id: string; grant: string; access: string }
export interface Authority { grant: string; access: string }
export const ACCESS_REVOKED = 'revoked'
export interface AuthorityEntry { origin: string; approval: string; permissions: AppPermission[]; granted: AppPermission[]; offline: boolean; installed: boolean; approved: boolean; allowed: boolean }
export function authorityOf(e: AuthorityEntry): Authority     // access = ACCESS_REVOKED unless installed, approved, allowed
export function accessOf(approval: string, origin: string): string
export function readStop(appId: string): StopValue | null
export function readRepair(appId: string): string | null
export function removeStop(appId: string, byFrame?: string): void          // sync, no lock; notes the remover
export function removeStopsWhere(pred: (appId: string, v: StopValue) => boolean): void
export function removedByFrame(appId: string): string | null              // the frame whose save(null) removed it, while the key is still absent
export function writeAuthority(appId: string, replaces: StopValue | null, next: Authority): Promise<StopValue | null>
export function ensureAppKeys(appId: string, from: Authority): Promise<{ stop: StopValue; repair: string } | null>
export function moveRepair(appId: string): boolean
export function savedStoreOff(): boolean
export function turnSavedStoreOff(): void
export function onAppKeysChanged(fn: (appId: string | null, kind: 'stop' | 'repair') => void): () => void  // this tab's writes and `storage` events
```

- [ ] **Step 1: Write the failing tests** (fake `navigator.locks` as in `codeReset.test.ts`):
  - `sessionHash.test.ts`: `hash is known only for the token it was computed for` (replace the token → `sessionHashNow()` null until `ensureSessionHash()`); `onNewSessionHash fires once per token`.
  - `webLocks.test.ts`: `ifAvailable decides in the callback` (held by another → `null`); `no callback in 1.5 s → null and a late grant is released`; `rejection → null`; `no navigator.locks → null`; `runUnderLock gives up after 1.5 s`.
  - `appKeys.test.ts`: `writeAuthority replaces only the value it names` (key changed meanwhile → `null`, key unchanged); `a new id on every write`; `removeStop is synchronous and needs no lock`; `writing the same grant and access moves nothing`; `a throwing setItem removes the key and turns the store off` (also from `ensureAppKeys`, Review Focus 1); `no Web Locks: ensureAppKeys → null, store off, removeStop still works` (Review Focus 2); `unreadable JSON reads as null`; `onAppKeysChanged fires for this tab's writes and for storage events of both prefixes`; `removedByFrame is cleared by any later write`; `authorityOf: a revoked, unapproved or not allowed entry has access 'revoked'; a different granted set moves grant but not access`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/sessionHash.test.ts src/features/apps/webLocks.test.ts src/features/apps/appKeys.test.ts` → FAIL.
- [ ] **Step 3: Implement.** `grant` = `cyrb53(JSON.stringify([approval, origin, permissions, granted, offline, allowed]))`, `access` = `cyrb53(JSON.stringify([approval, origin]))` (Decision 4). Authority lock name `econumo-app-authority:<appId>`.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): Stop and repair keys per app`.

### Task 5: The record store

**Files:**
- Create: `web/src/features/apps/savedStore.ts`, `web/src/features/apps/savedEligibility.ts`, tests beside them

**Interfaces:**
- Consumes: Task 4.
- Produces:

```ts
// savedStore.ts
export const SAVED_APP_MAX_BYTES = 1_048_576
export const SAVED_TOTAL_MAX_BYTES = 10_485_760
export const SAVED_MAX_AGE_MS = 30 * 86_400_000
export const OFFLINE_CONFIRM_MAX_MS = 7 * 86_400_000
export const SAVED_IDB_TIMEOUT_MS = 1_500
export interface RecordKey { userId: string; issuer: string; appId: string }
export interface SavedLauncher { name: string; icon: string; origin: string; page: string; isGlobal: boolean; logo: string }  // logo '' when over 16 KB
export interface SavedRecord extends RecordKey {
  origin: string; approval: string; permissions: AppPermission[]; granted: AppPermission[]; offline: boolean
  session: string; stop: string /* StopValue.id */; repair: string; launcher: SavedLauncher
  data: string; savedAt: number; confirmedAt: number; suspect: boolean
}
export type Unavailable = 'unavailable'   // store off, IndexedDB error, or 1.5 s passed
export function readRecord(key: RecordKey): Promise<SavedRecord | null | Unavailable>
export function listRecords(userId: string, issuer: string): Promise<SavedRecord[] | Unavailable>
export function putRecord(next: SavedRecord, stillCurrent: () => boolean): Promise<'stored' | 'refused' | Unavailable>  // stillCurrent runs synchronously inside the transaction just before put
export function deleteRecordIf(key: RecordKey, pred: (row: SavedRecord) => boolean): Promise<void>
export function markSuspect(key: RecordKey, observedSavedAt: number, stillCurrent: () => boolean): Promise<boolean>  // same savedAt → moveRepair, then mark, one transaction
export function deleteAppRows(appId: string | null): Promise<boolean>  // a reset; null = every app; false when not committed in 1.5 s
export function eraseUnusable(ctx: { userId: string | null; sessionHash: string | null; now: number }): Promise<void>
export function renewConfirmedAt(key: RecordKey, approval: string, at: number): Promise<void>
export function resetSavedStoreForTests(): Promise<void>
// savedEligibility.ts
export interface KeysNow { sessionHash: string | null; stop: StopValue | null; repair: string | null }
export function keysNow(appId: string): KeysNow
export function recordCurrent(r: SavedRecord, k: KeysNow): boolean      // session, stop id, repair equal; not suspect
export function withinAge(r: SavedRecord, now: number): boolean          // confirmedAt ≤ 7 days and not in the future; savedAt ≤ 30 days
export function offlineEndsAt(r: SavedRecord): number                    // min(confirmedAt + 7 d, savedAt + 30 d)
export function originNeedsHttpAllowance(origin: string): boolean        // mirror of model.AppOriginNeedsHTTPAllowance
export function allowedHere(e: { origin: string; isGlobal: boolean; notForServer: boolean }): boolean  // APPS available; not global → APPS_USER_INSTALL, and APPS_ALLOW_HTTP when the origin needs it; not Econumo's origin
export function offlineOpenable(r: SavedRecord | null, ctx: { now: number; locked: boolean; keys: KeysNow }): boolean
export function matchesEntry(r: SavedRecord, e: AppDto): boolean         // installed, approved with r.approval, allowedHere, same permissions and granted, offline true
export function recordAsApp(r: SavedRecord): AppDto
```

- [ ] **Step 1: Write the failing tests** (`fake-indexeddb/auto`, fake timers):
  - `savedEligibility.test.ts`: `offlineOpenable field by field` (each of: suspect, another session hash, stop id or repair not current, `confirmedAt` 7 d + 1 ms old, `confirmedAt` in the future, `savedAt` 30 d + 1 ms old, `APPS` off, a non-global app with `APPS_USER_INSTALL` off, an `http://192.168.1.2` origin without `APPS_ALLOW_HTTP`, lock closed → false; all met → true); `originNeedsHttpAllowance` matches the Go cases of `internal/model/app_test.go` (copy the table); `matchesEntry` false on any differing field.
  - `savedStore.test.ts`: `putRecord refuses when stillCurrent turns false` (a stop removed between the call and the transaction → nothing stored); `deleteRecordIf checks the row inside its transaction` (a newer row written meanwhile survives); `eraseUnusable deletes only unusable, expired or oversize rows` (another session, a key not current, 30 days, > 1 MB; a current row stays); `total over 10 MB drops the least recently saved app`; `markSuspect leaves a newer row alone and moves the repair key only with the mark`; `deleteAppRows reports false on a stalled transaction` and `reads give up after 1.5 s with 'unavailable'` (a never-completing request); `an IndexedDB error turns the store off`; `opening uses database econumo-apps, never econumo`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/savedStore.test.ts src/features/apps/savedEligibility.test.ts` → FAIL.
- [ ] **Step 3: Implement** with raw IndexedDB as `web/src/lib/db.ts` does (no new dependency), one connection, `onversionchange` closes it. Size is UTF-8 bytes of `data`.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): A saved data store with the launcher entry`.

### Task 6: The app list: session stamp, kept list, attempts and drops

**Files:**
- Create: `web/src/features/apps/connectivity.ts`, `connectivity.test.ts`
- Modify: `web/src/features/apps/queries.ts` (`fetchAppsForSession`, `appListOptions`), `web/src/features/apps/persist.ts`, `web/src/lib/queryPersist.ts`, `web/src/api/apps.ts` (`getAppList` takes `{ signal, timeout }`)
- Test: `queries.test.tsx`, `persist.test.ts`, `web/src/lib/queryPersist.test.ts`, `SidebarApps.test.tsx`

**Interfaces:**
- Consumes: Task 4 (`ensureSessionHash`, `sessionHashNow`).
- Produces:

```ts
// connectivity.ts
export const LIST_ATTEMPT_TIMEOUT_MS = 15_000
export const LIST_RETRY_DELAYS_MS = [5_000, 10_000, 20_000, 60_000]   // the last repeats
export const OFFLINE_LIST_WAIT_MS = 4_000
export function dropSerial(): number              // moves when onlineManager goes offline and when a list attempt ends with no HTTP response
export function onDrop(fn: () => void): () => void
export function beginListAttempt(): number
export function endListAttempt(attempt: number, gotResponse: boolean): void
export function useListStalled(mountedAt: number): boolean  // since mountedAt: no HTTP response for 4 s while an attempt runs, or the latest attempt ended without one and none answered since
// queries.ts
export interface ListStamp { session: string; start: ListStart }   // ListStart: Task 7, a snapshot of key ids; Task 6 stores it as given
export function appsListStamp(client: QueryClient): ListStamp | null   // the stamp of the applied answer the cache holds (Decision 6)
export function appsRetryDelay(failureCount: number, err: Error): number
```

- [ ] **Step 1: Write the failing tests**:
  - `connectivity.test.ts`: `an attempt with no response at 15 s is aborted and counts as a drop`; `retries at 5, 10, 20, then every 60 s after no response` (fake timers); `an HTTP error is a response` (no drop, `appsRetry` as today, `failureCount < 2`); `useListStalled after 4 s without a response; a 500 then a hanging retry is not stalled until 4 s after the retry started` ; `onlineManager offline moves dropSerial`.
  - `queries.test.tsx`, through a real `QueryClient` and two different answers: `the stamp follows the applied answer` (after the second answer `appsListStamp` names the second fetch's session and start); `token replaced while the request runs → SessionChangedError, no stamp for the new session`; `setQueryData leaves the stamp of the last fetch`.
  - `persist.test.ts` / `queryPersist.test.ts`: `stored apps entry carries econumoSession and no launcherText`; `restore drops an apps entry whose stamp is missing or another session's` (both the throttled write and the `shrinkOnQuota` retry); `a successful list, then a poll failing while retried (status success) and failing for good (status error): both snapshots hold the list, no Authorization header, no error`; `restored in a new client the launcher shows the app`; `hasNotifications stays false`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/connectivity.test.ts src/features/apps/queries.test.tsx src/features/apps/persist.test.ts src/lib/queryPersist.test.ts src/features/apps/SidebarApps.test.tsx` → FAIL.
- [ ] **Step 3: Implement.** `isHeldBridgeList` becomes `isHeldList` for the bridge list and `queryKeys.apps`. The stamp is written in `trimPersistedApps` and checked in a restore wrapper beside `withTransactionRestore` that awaits `ensureSessionHash()`; a restored list re-registers its stamp.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): A stamped app list that survives a failed refresh`.

### Task 7: Authority changes and the deletion table

**Files:**
- Create: `web/src/features/apps/authority.ts`, `authority.test.ts`
- Modify: `queries.ts` (`fetchAppsForSession`, every app mutation's `onSuccess`, `useAppUninstall`), `answers.ts` (positive hook), `session.ts` (`installAppsSessionListener`), `launcherStore.ts`, `web/src/features/authserver/queries.ts` (`useRevokeConnectedApp`), `web/src/main.tsx`
- Test: `authority.test.ts`, `queries.test.tsx`, `session.test.ts`, `launcherStore.test.ts`, `ConnectedAppsPage` test

**Interfaces:**
- Consumes: Tasks 2 (`appApproval`, `AppRemovalDto`), 4, 5, 6.
- Produces:

```ts
export interface ListStart { token: string; keys: Map<string, { stop: string | null; repair: string | null }> }
export function startListRequest(): ListStart       // called by the query function; reaches applyPositiveAnswer through the ListStamp (Decision 6)
export function applyNegativeEvidence(list: AppDto[], started: ListStart): void     // any HTTP answer of the list, applied or not
export function applyPositiveAnswer(list: AppDto[], started: ListStart): 'applied' | 'refetch'  // an applied, non-manual answer only (answers.ts)
export function applyEntryAnswer(entry: AppDto, started: AppSession): void          // permission, approval, manifest mutations
export function applyRemoval(removed: AppRemovalDto, origin: string | null, started: AppSession): void  // uninstall, revoke; origin captured from the cached list before the mutation (as codeCachedOrigin), null when the list lacks the app
export function applyRefusal(appId: string, refusal: AppRefusal, access: string): void
export function materializeApproval(appId: string, approval: string, origin: string): Promise<void>
export function confirmedAt(appId: string, approval: string): number | null         // the latest real server answer in which this approval stood
export function launcherTextHeld(appId: string): boolean                            // true from a stop move until the next applicable answer
```

- [ ] **Step 1: Write the failing tests**, one per row of the spec's deletion table and the stop-key rules:
  - `negative evidence moves the stop key when the authority changed`: a list answer where the app is missing, uninstalled, not approved, `notForServer`, under another approval, origin, permissions or `granted`, or `offline: false` → `readStop(appId)` null at once; the same evidence from an answer the query library cancelled counts; evidence about another session or another `access` than the key's does nothing; a revocation before any mount on this device creates a `revoked` key.
  - `positive answer applies only with unchanged keys`: keys changed since `startListRequest()` → `'refetch'`, key untouched; unchanged and different grant → key written through `writeAuthority`; a notification switch with an equal grant moves nothing; `setQueryData` and a restored list change nothing; `confirmedAt` moves only on applied answers and code answers.
  - `refusals`: `not_approved`, `manifest_changed`, `not_found`, `not_installed`, `not_for_server` → that app's key removed; `disabled` → every stop key removed.
  - `removals`: uninstall success and revoke success (`{appId, approval}`) remove the key only while its `access` is `accessOf(approval, origin)`; a delayed answer for an older approval leaves a newer key alone; with the origin unknown (a revoke from Connected apps of an app the cached list lacks) the key is removed (fails closed; the next mount creates it again); `appId: ""` does nothing; a revoke started under another session does nothing.
  - `materializeApproval moves "" to the approval once` (a second tab that already wrote it → nothing moves).
  - `a stop move clears the launcher text` (override and list text) until the next applicable answer.
  - `erase at start and after a sign-in`: `main.tsx` starts `eraseUnusable` before the router, never blocking it more than 1.5 s; `onNewSessionHash` erases the previous session's rows; a session change in another tab (`installAppsSessionListener`) ends the apps session as today.
  - `an expired session through the real 401 interceptor`: every stop key gone (Task 3), records unusable.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/features/authserver` → FAIL.
- [ ] **Step 3: Implement.** One function applies the table to each list answer: negative in the query function itself on any HTTP answer (before the cache applies it), positive in `answers.ts`'s cache subscription on `success && !manual`. Removals go through `removeStop` (synchronous); writes through `writeAuthority`.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): Withdraw saved data with the authority that saved it`.

### Task 8: The controller: `save`, `online`, `authorize` offline, Cut 3

**Files:**
- Modify: `web/src/features/apps/protocol.ts`, `frameController.ts`
- Test: `protocol.test.ts`, `frameController.test.ts`

**Interfaces:**
- Consumes: Task 1 (shapes), Task 2 (`IssueAppCodeResultDto.approval`), Task 6 (`dropSerial`).
- Produces:
  - `protocol.ts`: `SAVE_MAX_BYTES = 1_048_576`, `CODE_REQUEST_TIMEOUT_MS = 15_000`; `InitPayload` gains `online: boolean` and `saved?: { data: string; savedAt: string } | null`; `ShellMessage` gains `{econumo: 1; type: 'online'; online: boolean}` and `{econumo: 1; type: 'code'; codeChallenge: string; error: 'offline'}`; `AppMessage` gains `{type: 'save'; data: string | null}`.
  - `FrameControllerDeps` gains `isOnline(): boolean`, `onCode(approval: string): 'post' | 'refuse'` (the host's Cut 3 decision), `onSave(data: string): void` (called only with a code since the latest drop, online), `onWithdraw(): void` (called only after any code in the frame's life), `onDrop(): void`.
  - `FrameController` gains `setOnline(online: boolean): void` and `noteDrop(): void`.

- [ ] **Step 1: Write the failing tests**:
  - `parseAppMessage`: `save` with a string up to 1 MB of UTF-8 or `null` accepted; over 1 MB, a number, missing `data` → `null`.
  - `save before a code is refused`; `save after a drop needs a new code` (`noteDrop()` then `save('x')` → no `onSave`; a code after `setOnline(true)` → `onSave`); `save(null) after any code reaches onWithdraw, also offline and after a drop`; `save(null) before any code is ignored`.
  - `authorize while offline answers error offline at once, no issueCode`.
  - `a drop answers a pending authorize with offline and drops its late success; a late not_approved is still reported` (`onRefusal`).
  - `issue-app-code bounded at 15 s`: no answer → in-flight cleared, the next `authorize` is sent; the late success is dropped, a late refusal applied.
  - `onCode 'refuse' posts nothing` (Cut 3: the host refused the approval).
  - `setOnline posts online only after init and only on a change`; `init carries online and saved from initPayload()`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/protocol.test.ts src/features/apps/frameController.test.ts` → FAIL.
- [ ] **Step 3: Implement.** A connection serial in the controller drops answers from before a drop.
- [ ] **Step 4: Run** the same command and `pnpm tsc -b` → PASS. **Commit** `feat(apps): Save, withdraw and online in the frame controller`.

### Task 9: The frame host saves and delivers (online)

**Files:**
- Create: `web/src/features/apps/savedFrame.ts`, `savedFrame.test.ts`, `web/src/features/apps/savedWriter.ts`, `savedWriter.test.ts`
- Modify: `AppFrameHost.tsx`, `useAppView.ts` (`liveApp`, the answered entry), `AppViewBody.tsx` (passes `liveApp`)
- Test: `AppFrameHost.test.tsx`

**Interfaces:**
- Consumes: Tasks 4 to 8.
- Produces:

```ts
// savedFrame.ts: one per frame (iframe element), created at mounting acceptance
export interface FramePin { frameId: string; appId: string; userId: string; issuer: string; token: string; sessionHash: string
  origin: string; approval: string; permissions: AppPermission[]; granted: AppPermission[]; offline: boolean
  stop: StopValue; repair: string; emptyApproval: boolean }
export function pinFrame(from: AppDto | SavedRecord): Promise<FramePin | null>   // ensureAppKeys; null → saving off, frame still opens online
export interface SavedFrame {
  readonly pin: FramePin | null
  readonly writer: boolean               // holds econumo-app-save:<appId>
  readonly receivedSaved: boolean        // a non-null saved was posted (Decision 3)
  readonly savedString: boolean
  deliver(live: AppDto | null): Promise<{ data: string; savedAt: string } | null | 'gone'>
  canSave(): boolean                     // writer, pin current, no withheld usable row, read finished, not emptyApproval, live offline true, list confirmed since the drop
  canWithdraw(): boolean                 // same session; stop access equals the pin's (or the materialized approval's)
  save(data: string): void
  withdraw(): void
  noteListConfirmed(live: AppDto): void
  noteDrop(): void
  noteCode(approval: string): 'post' | 'refuse'
  dispose(): void                        // cancels the queued write, releases the lock
}
export function createSavedFrame(pin: FramePin | null, opts: { mode: 'online' | 'offline'; autoReopen: boolean }): Promise<SavedFrame>
// savedWriter.ts
export const SAVE_INTERVAL_MS = 1_000
export function queueSave(pin: FramePin, launcher: SavedLauncher, data: string): void
export function cancelQueuedSave(frameId: string): void
```

`AppFrameHostProps` gains `liveApp: AppDto` (the unfrozen entry; every saved-data check uses it, never the copy the settings popup freezes).

- [ ] **Step 1: Write the failing tests** (`fake-indexeddb`, fake locks):
  - `savedFrame.test.ts`: `only the frame that got the save lock saves`; `a frame that missed it never saves, also after the holder closed`; `deliver re-reads the row after the lock settled and returns null when the pin or the live entry differs`; `deliver withholds a suspect row`; `a read that gave up (1.5 s) → null and canSave false` (Review Focus 3); `emptyApproval: saved null, never saves, its first code naming an approval is 'post'; a code naming another approval than a non-empty pin's is 'refuse' and moves the stop key while the pin's approval is still its access` (Review Focus 4); `withdraw removes the stop key synchronously and deletes the row, not coalesced, from a non-writer, after a drop and with the store off`; `a writer that can no longer save (stop moved, wrong approval) cancels its queued write and releases the lock`; `the frame whose save(null) removed the key is not removed by that move`; `a moved stop key ends saving; frames with receivedSaved or savedString are removed; others stay`; `a moved repair key ends saving and removes no frame`; `full storage at pin → null, frame opens, saved null` (Review Focus 1); `no Web Locks → canSave false, saved null` (Review Focus 2).
  - `savedWriter.test.ts`: `three saves in 300 ms → one put with the last data`; `rows of another session are erased before the write`; `a drop cancels the queued write`; `a put after a stop move is refused inside the transaction`.
  - `AppFrameHost.test.tsx`: `init.saved from a matching record only after an applied answer since the mount`; `init.saved present as null for an app with offline true and no record, and for an app with offline false` (it may still withdraw); `a pagehide hides the frame; a pageshow from the back-forward cache or a visibilitychange to visible shows it only after session, lock, keys, approval and expiry checks`; `a permission switched off under the open settings popup: the old frame's save is dropped`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps` → FAIL.
- [ ] **Step 3: Implement.** The host creates the `SavedFrame` when its `FrameInstance` is created; a new iframe (reset, Try again) gets its own. The lock request starts with the frame; `deliver` waits for its decision (1.5 s at most).
- [ ] **Step 4: Run** the same command and `pnpm tsc -b` → PASS. **Commit** `feat(apps): One saving frame per app, delivering its saved data`.

### Task 10: Opening offline, the line above the frame, back online, the launcher

**Files:**
- Create: `web/src/features/apps/OfflineSavedLine.tsx`, `web/src/features/apps/useOfflineRecord.ts`
- Modify: `useAppView.ts` (`listStalled`), `AppViewBody.tsx`, `AppFrameHost.tsx` (`mode`), `useFrameAttempts.ts`, `SidebarApps.tsx`, `web/src/components/OfflineNotice.tsx` (`force?: boolean`), `web/src/lib/metrics.ts`, `locales/*.json`
- Test: `AppFrameHost.test.tsx`, `AppPage.test.tsx`, `SidebarApps.test.tsx`, `web/src/lib/offline-notice-coverage.test.ts` if it needs the prop

**Interfaces:**
- Consumes: Tasks 5 to 9.
- Produces: `useOfflineRecord(appId: string): { record: SavedRecord | null; loaded: boolean }` (a result is dropped if the session or keys changed while it was read; `loaded` true with `null` after 1.5 s); `AppView.listStalled: boolean`, `AppView.liveApp: AppDto | undefined`; `AppFrameHostProps.mode: 'online' | 'offline'` and `record: SavedRecord | null`; `OfflineNotice({ force?: boolean })`; `METRICS.APP_OPEN_OFFLINE = 'appAppOpenOffline'`, fired at the first `ready` of a frame mounted offline; `useOfflineLaunchers(): AppDto[]` (records passing `offlineOpenable` whose app the installed, visible list entries lack).

Copy (`apps.frame`, en): `offlineSaved`: "Offline. Saved {{ago}}. You can read but not change anything." (`ago` from `Intl.RelativeTimeFormat` in the UI language).

| Event | Result |
|---|---|
| A frame mounted online is running and the connection drops | it stays; `online: false`; `authorize` answered `offline`; string saves stop |
| No frame, browser offline or `listStalled`, `offlineOpenable(record)` | host in `offline` mode from `recordAsApp(record)`: the line above the frame, `init.online: false`, `init.saved`; no owed reset runs |
| The same, not openable, or the read gave up | `OfflineNotice force` |
| An applicable list answer after reconnect showing the pinned identity (approval, permissions, granted, `offline`, allowed) | the same iframe: `setOnline(true)`, the line goes, `authorize` answered again; saving needs that new code |
| An applicable answer that differs | frame removed, stop key moved if the authority changed, the state the list gives |
| An HTTP error after the 4 s fallback | offline view and record stay, the list keeps retrying; a 401 ends the session |
| The offline view reaches `offlineEndsAt(record)` | frame closed, the notice |
| No `ready` in 10 s offline | the notice replaces the frame; record kept |
| A stop move for this app while offline | frame removed with the notice |

- [ ] **Step 1: Write the failing tests**, one per row, and: `a list that hangs opens offline after 4 s` (Review Focus 5: an Axios adapter that never settles; also aborted at 15 s and retried at 5 s); `a 500 does not open offline before the fallback`; `offline mount after a restart from the record alone, with no restored list`; `app lock on: notice, no frame`; `a restored list marking the app uninstalled does not hide a usable newer record` (launcher and page); `the launcher shows an app from its record when the list lacks it, and no launcher text from a restored list`; `a record read for one identity, then the keys move before it resolves: no saved`; `APP_OPEN_OFFLINE once`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/lib/offline-notice-coverage.test.ts` → FAIL.
- [ ] **Step 3: Implement.** One rendering place for the host in `AppViewBody`, so the iframe element survives the switch between modes; the line is a sibling above it. The online mount still needs a list this view fetched.
- [ ] **Step 4: Run** the same command, `pnpm vitest run src/lib` (metrics and offline coverage) and `pnpm tsc -b` → PASS.
- [ ] **Step 5: Translate** `offlineSaved` in all 11 catalogues; `go test ./internal/test/i18ntest/` → PASS. **Commit** `feat(apps): Open an app offline from its saved record`.

### Task 11: Resets and suspect records

**Files:**
- Modify: `web/src/features/apps/useFrameAttempts.ts`, `AppFrameHost.tsx`, `queries.ts` (`useResetApp`, `oweResetOfListedApps`), `AppSettingsDialog.tsx`, `web/src/features/transactions/useFullReload.ts`, `locales/*.json`
- Test: `AppFrameHost.test.tsx`, `AppSettingsDialog.test.tsx`, `queries.test.tsx`, `useFullReload.test.tsx`

**Interfaces:**
- Consumes: Task 5 (`markSuspect`, `deleteAppRows`), Task 4 (`moveRepair`), Task 9 (`createSavedFrame(…, { autoReopen })`).

Copy (`apps.app`, en): `resetSavedHint`: "The data this app saved on this device is deleted too."

- [ ] **Step 1: Write the failing tests**:
  - `level 2 marks the observed row suspect` (no `ready` in time or `failed` online, from a frame whose session, stop and repair are current) and moves the repair key; `the automatic reopen gets saved null and, with a usable row withheld, never saves`; `the mark is bounded at 1.5 s and the reopen does not wait for it`.
  - `failed offline`: the notice, the row marked suspect, a reset owed for the next online open.
  - `Reset app deletes the app's rows and leaves both keys`; `shows resetSavedHint when a record exists`; `rows not deleted within 1.5 s: the repair key moves and the reset reports failure`; `a frame in another tab keeps working`.
  - `Clear the cache and reload deletes every app's rows at once` (online only, as today), leaves keys and open frames.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/features/transactions/useFullReload.test.tsx` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command → PASS. **Translate** `resetSavedHint`; `go test ./internal/test/i18ntest/` → PASS. **Commit** `feat(apps): Resets delete saved data; broken opens mark it suspect`.

### Task 12: Docs, the regression plan, review

**Files:**
- Modify: `docs/internals/embedded-apps.md`, `docs/internals/frontend.md`, `docs/regression-test-plan.md` (section 12d, 📱 marks), the spec ("Calls made here": Decisions 1 to 10)

- [ ] **Step 1: Document.** Internals: the record and its fields, the two keys per app and who moves them, the save lock and the authority lock, the session hash, the deletion table and where each row is wired, `confirmedAt`, the offline gate and the table of Task 10, the list's attempts and drops, Decision 1 on account deletion, operator removal (Decision 10). Frontend: the `econumo-apps` database next to `econumo`, the retired-session sign-out. Regression plan 12d: open Checklists online twice, then offline (airplane mode 📱) → readable with the line; reload offline → still readable; sign out → an offline open shows the notice; uninstall → same; Econumo hanging with the browser online → opens after about 4 s; back online → the line goes and ticking works; Reset app → the saved data is gone, a second tab keeps working; a preinstalled app's first open saves nothing, the second does.
- [ ] **Step 2: Run** `make go-lint` and `cd web && pnpm lint && pnpm tsc -b && pnpm vitest run src/features/apps src/features/auth src/lib src/api`. **Commit** `docs(apps): Saved data and opening offline`. Then `agent-review`, a draft PR, ready once CI is green.

### Task 13: `econumo/skills`: `build-econumo-app`

**Files:** `skills/build-econumo-app/{SKILL.md, references/contract.md, references/local-testing.md, references/service-worker.md, assets/econumo-app.js, assets/econumo-app.d.ts, assets/app.js}` in `econumo/skills`, feature branch, its own PR.

- [ ] **Step 1: Update** the contract (`init.online`, `init.saved` absent vs `null`, `online`, `save` and its `true`, `error: "offline"`, the 20 s code wait), copy `econumo-app.js` and `.d.ts` from Econumo's merge commit, the dials an author meets, an offline pass in `local-testing.md` (open twice, go offline, reload). The starter app saves its one list with a schema number and withdraws on a confirmed loss. The review checklist gains: no token in `save`, a schema number in the string, only confirmed data saved, `save(null)` on a confirmed loss of access, every write control disabled and no network call with `online: false`, a session start abandoned on `online: false`.
- [ ] **Step 2: Check** that the copied files equal `docs/apps/` (`sha256sum`); the starter opens offline in a local Econumo. **Commit**, push, draft PR; merge after Econumo's.

### Task 14: `econumo-apps`: the package and Checklists

In `econumo-apps`, feature branch, synced from Econumo's merge commit.

**Files:** `packages/econumo-app/upstream/*` (sync, `SHA256SUMS`), `packages/econumo-app/src/{session,connection,api,worker,bootstrap}.ts`, `apps/checklists/web/src/api/checklists.ts`, `apps/checklists/web/src/features/checklist/{queue.ts,dialogs.tsx}`, new `apps/checklists/web/src/features/saved/{savedCopy.ts,savedCopy.test.ts}`, `apps/checklists/web/src/app/{mount.tsx,ChecklistsLayout.tsx}`, `apps/checklists/web/src/pages/{ChecklistsPage,TodayPage}.tsx`, `features/checklist/ChecklistPage.tsx`, the app's catalogues, `.claude/skills/{offline-econumo-app,style-econumo-app}`, `docs/architecture.md`

**Interfaces:**
- Consumes: Econumo's `docs/apps/econumo-app.js` from Task 1 (`init.online`, `init.saved`, `on('online')`, `save(): boolean`).
- Produces (package): `Econumo.offline(): boolean`, `Econumo.onOffline(fn: (offline: boolean) => void): () => void`, `Econumo.save(data: string | null): boolean` (passes to the frame); `AppSession.renew()` rejects `Error('offline')` while offline. Checklists: `savedCopy.ts` exports `SAVED_SCHEMA = 1`, `readSavedCopy(saved: EconumoInit['saved']): SavedCopy | null`, `recordListAnswer`, `recordChecklistAnswer`, `dropChecklist(id: string)` (drops every copy, then `save(null)`).

- [ ] **Step 1: The package.** `init.online` and the `online` message drive one `offline` state (`econumo().offline(): boolean`, `onOffline(fn)`). While offline the shared transport refuses every request to the app's API (also with a token in hand) and `renew()` rejects `Error('offline')` without retrying; `online: false` abandons a session start in flight and ignores its late result; `online: true` starts a new one. Registration, the worker check and `update()` run on online opens only. Tests with the real upstream client: `a rapid offline/online sends a new challenge`; `no request while offline, also with a token`.
- [ ] **Step 2: The saved copy** (`savedCopy.ts`). One string `{v: 1, list: {at, data}, checklists: {[id]: {at, openedAt, revision, data}}}`. Fed by confirmed server answers only (the list answer, each checklist answer, each confirmed write response before it is merged into the query cache in `queue.ts`), in the order of `newer()`/`keepNewer()`: an answer older than the saved revision never replaces it, `unchanged` renews only the matching revision. A part missing or of another revision is fetched in full. Most recently opened first until about 900 KB; parts over 30 days dropped. Only a checklist-level absence (the list omits it, a 404 on the checklist, a confirmed leave or delete) removes its part: the frame drops it from the saved string, the detail and list caches and the agenda, then `save(null)` at once (writer or not); an answer to a request started before that removal is dropped for that checklist. `frame.save` after each change. Tests: `a confirmed tick followed only by unchanged polls is in the string`; `a queued, unanswered write is not`; `removal then a late detail answer does not bring it back`; `a list refresh keeps contents saved earlier`; `an item 404 removes nothing`; `a string with another schema number is not used`.
- [ ] **Step 3: Opening with `saved`.** Both modes render the list and saved checklists from `saved` before sign-in finishes; online, fresh answers replace them. Offline: a checklist not saved shows "Open this list online first"; contents older than their list entry show "Changed since. Go online to update"; another schema shows "Open this app online once to update its saved data" (with `ready` sent); Today shows "Available online" (Decision 9); every write control is disabled; no request from mount (the timezone post), the layout's queries, polling, focus or pointer-down prefetch. The in-memory write queue of a frame mounted online pauses offline and resumes in order on `online: true`. Tests: `zero API calls through mount, navigation, polling and focus offline, also after a drop with a token in hand`; `a delayed online sign-in shows the saved list first`; `the queue resumes in order after online true`.
- [ ] **Step 4: Run** in `packages/econumo-app` `pnpm test && pnpm lint && pnpm typecheck` and in `apps/checklists/web` `pnpm test && pnpm lint && pnpm build`; skills `offline-econumo-app` (the saved copy rules) and `style-econumo-app` (disabled controls, the saved-data notices), `docs/architecture.md`. **Commit**, push, `agent-review`, draft PR.

### Task 15: `econumo-apps` CI: the real shell in a browser

**Files:** `packages/saved-data-e2e` (new, beside `code-cache-e2e`), `.github/workflows/saved-data-e2e.yml`, `.claude/skills/run-app-in-local-econumo/SKILL.md`

- [ ] **Step 1: The job** builds Econumo from an input ref (default `main`) and Checklists from the branch, starts both, and runs Playwright with a persistent profile (`launchPersistentContext`) against the real shell. Cases: open twice online, then a fresh navigation offline → readable with the line; browser closed and reopened offline → readable; Econumo's list and the app's API hanging (routes that never answer) with the browser online → opens after about 4 s; a late list answer that withdrew the approval → frame gone and the record unusable; sign out, also with `logout-user` held and the tab closed during it → no `econumo-app-stop:` key and no usable record (IndexedDB `econumo-apps` read directly), and after signing in as a second user an offline open shows the notice; a second tab of the same app cannot save (its `save` changes nothing in IndexedDB); back online → a tick goes through; Reset app → record gone, a second tab keeps working.
- [ ] **Step 2: Run** it in CI on the branch → green. The same script runs by hand from the skill. Safari, Firefox and the installed iPhone app stay manual (📱 in the regression plan).
- [ ] **Step 3: Commit**, push; mark the PR ready once CI is green. Merge right after Econumo's and the skill's.

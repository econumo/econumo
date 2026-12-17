# App Saved Data and Opening Offline Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An embedded app the user opened before opens offline, in its own interface, with the last data it saved; online, the same data shows at once while fresh data loads. First user: Checklists.

**Architecture:** Econumo keeps one opaque string per app in its own IndexedDB database `econumo-apps`, beside the app's launcher entry, so the record alone decides an offline open. Two `localStorage` keys per app make every withdrawal instant in every tab: `econumo-app-stop:<appId>` (the authority) and `econumo-app-repair:<appId>` (the repair generation); a record is usable only while the hash of the current session token and both key values equal the ones it was written under. One frame per app may replace the data (Web Lock `econumo-app-save:<appId>`), only online and only with a code delivered after the latest connection drop and after an applicable list answer; any frame that ever got a code may withdraw (`save(null)`). Sign-out removes every stop key and the token synchronously before anything else.

**Tech Stack:** Go (`internal/model`, `internal/authserver`), React 19 + TypeScript + vitest + `fake-indexeddb` + msw (`web/src/features/apps`, `web/src/features/auth`, `web/src/api`, `web/src/lib`), `econumo/skills`, `econumo-apps` (TypeScript, Go, Playwright).

**Spec:** `docs/superpowers/specs/2026-12-15-embedded-apps-offline-design.md`. The section "Amendment 2026-12-16" is authoritative (cuts 1 to 4, the record as offline truth, stop and repair keys, suspect records, IndexedDB stalls, Checklists, Known limits, Testing); the body sections were rewritten to match it. Read `docs/internals/embedded-apps.md` and `docs/superpowers/plans/2026-12-15-app-reset.md` too.

**Branch and order:** Econumo on `feature/apps-saved-data` (Tasks 1 to 12, one PR), then `econumo/skills` (Task 13), then `econumo-apps` (Tasks 14 and 15). Each later repo starts from the merge commit before it.

**Not in this plan:** Share's saved report list (its own small change once Checklists works); writing offline (spec, "Later: writing offline"); keeping a frame alive in the background.

## Decisions that refine the spec

Task 12 writes these into the spec under "Calls made here, not by the owner" (Decision 1 is already in the spec).

1. **Account deletion** (spec lines 342-344, 633): every stop key is removed synchronously before `schedule-user-deletion`; the token goes after the answer as today. A 400 restarts the deletion steps, a 429 keeps the current step, an immediate deletion's 500 keeps the step; all three stay signed in.
2. **`offline` is already on the list.** `AppView.Offline` / `AppDto.offline` shipped in #635; Task 2 adds only `approval`.
3. **A frame and its own moves.** "A frame that received `saved`" (spec line 253) means a non-null `saved`: an empty-approval frame (Cut 3) gets `saved: null`, never saves a string, and is not removed when its own first code materializes the approval. A `save(null)` removes the stop key synchronously, then writes, under the authority lock and only while the key is still absent, a fresh `id` with the same `grant` and `access`; the withdrawing frame notes that id and is exempt from its own move while the key is absent or holds that id (spec line 255, "no other write came between"). It still never saves a string again.
4. **The authority fingerprint is synchronous**: `cyrb53` (53-bit, hex) over `JSON.stringify` of the fields with `permissions` and `granted` sorted. Every comparison is synchronous; secrecy is not needed (sign-out removes the keys). The fields themselves are kept in memory per tab (`ListStart.prev`, Task 6) to tell a loss from an addition.
5. **"After a sign-in"** (spec line 159) is every `setToken` call: an additive listener list in `web/src/lib/storage.ts` (`onSignedIn`, beside the app lock's single `setSignInListener`) hashes the new token and erases rows of other sessions; also at start and before each write.
6. **The list answer the shell trusts** is a `ListAnswer` kept per `Query` (`WeakMap<Query, ListAnswer>`), never the query's mutable data: the entries the server sent (frozen), the session hash and the drop serial taken at fetch start, the `ListStart` snapshot, and whether `applyPositiveAnswer` called it applicable. The query function fills a slot for the fetch it runs (one fetch per query at a time); `answers.ts` moves it to the `Query` on that fetch's non-manual `success`. `setQueryData` never creates or changes one. Delivery, reconnect, saving and `confirmedAt` read only an applicable `ListAnswer` that started after the latest drop.
7. **Persisted lists carry the hash captured when the snapshot is queued** (from the live `ListAnswer`), through both persistence writes (the `localStorage` snapshot and the IndexedDB `putSnapshot`); restore filters the apps entry after it chose its snapshot and registers the restored list as "restored" (it fills the launcher, never authorizes anything). `ListStart` (it holds the token) is never serialized.
8. **Revoking a client that is not an embedded app** answers `appId: ""`, `approval: ""`.
9. **Browser tests with saved data run in `econumo-apps` CI** (amendment, Testing), against Econumo built from a given ref with a persistent profile (Task 15).
10. **Checklists' Today page and agenda are not saved**: offline, Today shows "Available online" and the list page leaves out what needs the agenda.
11. **Withdrawal by the operator**: `offline: false` and `app:update <id> --refresh` make every record unusable at the next list answer on each device (a stop-key move, at once); the bytes are erased later (at start, before a write, after a sign-in). No CLI.
12. **The list's offline recovery is its own schedule**, not the query's retry: `appsRetry` stays finite (the notifications query and every mutation awaiting an invalidation rely on it); while an app view is offline or stalled, it refetches the list at 5, 10, 20, then every 60 s.

## Global Constraints

- Go is `/usr/local/go/bin/go`; prefix commands with `GOTOOLCHAIN=go1.27.1` if the module asks for it. Web commands run in `web/`; Go commands (i18n checks included) from the repository root.
- No new route, so no `middleware.AppAccessRoutes` entry and no audit subject or verb. Goldens: `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/` (covers every endpoint answering `AppView`); Swagger: `make swagger`. Never hand-edit a golden.
- `init` gains `online: boolean` (absent reads `true`) and `saved: { data: string, savedAt: string } | null` (`savedAt` RFC 3339 UTC). This shell always sends `saved` (also as `null`, also for an app with `offline: false`, so it may withdraw); it is non-null only when the live entry says `offline: true` and a usable record matches.
- Shell to app: `{econumo: 1, type: "online", online: boolean}` after `init`, on a change. `authorize` while offline: `{econumo: 1, type: "code", codeChallenge, error: "offline"}` at once.
- App to shell: `{econumo: 1, type: "save", data: string | null}`; a string only up to 1 MB of UTF-8 (`1_048_576` bytes).
- Dials (shell constants): 7 days from `confirmedAt` (not in the future); 30 days from `savedAt`; 4 s list wait before opening offline; 15 s per list attempt; offline recovery refetches at 5, 10, 20, then every 60 s; 15 s per `issue-app-code`; the reference client waits 20 s for a code, one attempt; the package's session start 15 s; 1.5 s for every IndexedDB read the opening waits for, every lock decision and a reset's row deletion; the code-reset lock wait stays 15 s; 5 s for the logout request; 1 MB per app, 10 MB in all, least recently saved goes first; 1 string save a second per app, last wins, `null` never coalesced; `ready` 10 s, first `ready` 20 s (existing).
- `localStorage`: `econumo-app-stop:<appId>` = JSON `{id, grant, access}`, `econumo-app-repair:<appId>` = a random string. Both are replaced whole, never written back to an older value, never allowlisted in `web/src/lib/signOutStorage.ts` (a sign-out clears them; the kept prefix `econumo-app-reset` matches neither). A missing or unreadable key matches nothing.
- Web Locks: `econumo-app-save:<appId>` (lifetime of a frame, `ifAvailable`), `econumo-app-authority:<appId>` (short read-check-write). Without `navigator.locks` the store is off and apps open online as today; removals still run.
- IndexedDB: database `econumo-apps` (never a store in `econumo`), store `saved`, key `[userId, issuer, appId]`. Any IndexedDB failure turns the store off for the tab.
- Never persist a token, code or verifier; Econumo never reads inside `data`.
- An older app and an older shell keep working: unknown `init` fields and messages are ignored.
- `docs/apps/econumo-app.js` and `.d.ts` stay plain, without dependencies; `econumo-apps` and the skill copy them unchanged (hash-checked).
- All 11 catalogues in `locales/` get every new key, in the register each already uses (de Sie, nl u, fr vous, pt European). New events go into `METRICS`. Comments only for the non-obvious why. Existing offline rules stay: `OfflineNotice` keeps `className` and its marker for `offline-notice-coverage.test.ts`; write controls keep their `useOnline` guards.
- **Known limits** (spec, "Known limits"): races between several tabs within the same moment are accepted. Add no cross-tab coordination beyond what a task names; a reviewer who finds one points to that section.
- The shipped `appsEpoch` in `persist.ts` / `queryPersist.ts` stays; none of the old plan's epochs, sign-out marker or `BroadcastChannel` are built.

## Review Focus

1. **`localStorage` full** (the Vue `store/*` case on the owner's iPhone): the stop key cannot be created at mount, so the app opens and signs in online with saving off, can still withdraw, and a later sign-out still signs out. Tests in Task 4 (`ensureAppKeys` with a throwing `setItem`) and Task 9.
2. **No Web Locks** (an older WebView, a desktop shell build): apps open online exactly as today, `saved: null`, no string save accepted, offline open shows the notice. Test in Task 9.
3. **IndexedDB that never answers** (iOS after a background kill): the online open goes on after 1.5 s with `saved: null` and that frame never saves; offline shows the notice, not a spinner. Tests in Tasks 9 and 10.
4. **First open of an operator-preinstalled app** (`approval: ""`): it opens and signs in, saves nothing in that frame, and its first code does not remove it; the second open saves; an offline open after only the first open shows the notice. Test in Task 9.
5. **A server that hangs rather than refuses** with the browser online: the view opens offline after 4 s, every attempt is aborted at 15 s and refetched on the recovery schedule, and the first applicable answer that shows the app brings the same frame back online. Test in Task 10, in an msw suite whose handler never answers and honours the abort.

---

### Task 0: Does an iPhone keep the app's code? (gate) — DONE

- [x] Passed on the owner's installed iPhone app on 2026-12-16 (airplane mode, relaunched): a Checklists frame inserted by hand loaded its cached build and said `ready` (spec, amendment). Approach 2 stands.

### Task 1: The standard and the reference client

**Files:**
- Modify: `docs/apps/econumo-app.js`, `docs/apps/econumo-app.d.ts`, `docs/apps.md`
- Test: `web/src/features/apps/referenceClient.test.ts` (replace the exact `init` assertion near line 108 and the two-attempt tests near lines 498-565)

**Interfaces:**
- Produces (reference client): `EconumoInit.online: boolean`; `EconumoInit.saved?: { data: string; savedAt: string } | null` (absent: an older shell that does not take `save`); `frame.on('online', (online: boolean) => void)`; `frame.save(data: string | null): boolean`; `authorize` rejects `Error('offline')`; `CODE_TIMEOUT_MS = 20_000`, one attempt.

- [ ] **Step 1: Write the failing tests** in `referenceClient.test.ts`:
  - `init without online reads true`; `init keeps saved absent apart from null` (`'saved' in info` false for an older shell, `info.saved === null` for `saved: null`, an object of two strings passes, anything else reads `null`).
  - `on('online') fires on a boolean and ignores anything else`.
  - `save posts a string and null`: `save('x')` → `true`, posts `{econumo: 1, type: 'save', data: 'x'}`; `save(null)` → `true`, `data: null`.
  - `save refuses without a shell that announced saving`: before `init`, and after an `init` without `saved` → `false`, nothing posted.
  - `save refuses over 1 MB of UTF-8`: `'é'.repeat(524_289)` → `false`; `'é'.repeat(524_288)` → `true`; a number → `false`.
  - `authorize rejects offline`: a `code` answer `{error: 'offline'}` → `Error('offline')`; an `authorize` waiting when `{type: 'online', online: false}` arrives rejects at once, and the next call posts a new challenge.
  - `authorize waits 20 s, one attempt`: no answer → one `authorize` posted, `Error('timeout')` at 20 000 ms.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/referenceClient.test.ts` → FAIL.
- [ ] **Step 3: Implement** in the client and the `.d.ts`. `docs/apps.md`: the `init` fields, `online`, `save` (string only from the app's one saving frame, online, with a code delivered after the latest drop; `null` from any frame that got a code; `true` means validated and posted, never stored), `error: "offline"`, the author rules of the spec's "Rules for authors" about saved data, and the dials an author meets.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): Saved data and online state in the app standard`.

### Task 2: The server names the approval

**Files:**
- Modify: `internal/model/app_dto.go`, `internal/model/authserver_dto.go`, `internal/authserver/install.go` (`appView`, `UninstallApp`), `internal/authserver/appcode.go`, `internal/authserver/grants.go`, `internal/authserver/api/apps.go` and `api/authserver.go` (the typed handler callbacks), the single-result `RevokeConnectedApp` callers in `internal/authserver/{grants,invalidate,preinstall}_test.go` and `internal/server/app_notify_lock_pgsql_test.go:666`, `web/src/api/dto/apps.ts`, `web/src/api/apps.ts`, `web/src/api/authserver.ts`, `web/src/features/apps/queries.ts` (`useAppUninstall` result type, `appApproval`), `web/src/features/authserver/queries.ts`, the typed app fixtures the compiler names
- Test: `internal/authserver/install_test.go`, `appcode_test.go`, `grants_test.go`; `web/src/api/apps.test.ts` (the uninstall assertion near line 87); the uninstall and revoke mocks in `AppsSettingsPage.test.tsx` and the Connected apps settings test; apiparity goldens; Swagger

**Interfaces:**
- Produces (Go): `AppView.Approval string \`json:"approval"\``: the stored install's `ApprovalID` while `IsApproved` comes from it, else `""`. `IssueAppCodeResult.Approval string \`json:"approval"\``: the `in.ApprovalID` the code was issued under, same transaction. `model.AppRemovalResult{AppID string \`json:"appId"\`; Approval string \`json:"approval"\`}`, answered by `uninstall-app` and `revoke-connected-app`; `UninstallApp(...) (model.AppRemovalResult, error)`; `RevokeConnectedApp(ctx, userID, grantID) (model.AppRemovalResult, error)`.
- Produces (web): `AppDto.approval: string`, `IssueAppCodeResultDto.approval: string`, `AppRemovalDto { appId: string; approval: string }`; `uninstallApp(id): Promise<AppRemovalDto>`, `revokeConnectedApp(id): Promise<AppRemovalDto>`; `useAppUninstall(): AppMutationResult<AppRemovalDto, UninstallTarget>`; `appApproval(app: AppDto): string` (`""` when a restored list lacks the field).

- [ ] **Step 1: Write the failing tests**:
  - `TestAppView_Approval`: approved install → its id; not approved, not installed, uninstalled, operator-preinstalled before its first code → `""`.
  - `TestIssueAppCode_AnswersApproval`: a preinstalled app's first code answers the newly stored id and the next list says the same; repeating the same consent keeps the id; a new approval after a revoke changes it.
  - `TestUninstallApp_AnswersRemovedApproval`: `{appId, approval}` read inside `inv.before` of the attempt that committed (a skipped attempt's value is discarded); `""` for a preinstalled app never opened.
  - `TestRevokeConnectedApp_AnswersAppAndApproval`: an embedded app's grant → its client id and the approval dropped, read inside the transaction after `lockUsersAndClient`; an MCP client → `{"", ""}`.
- [ ] **Step 2: Run** `go test ./internal/authserver/` → FAIL.
- [ ] **Step 3: Implement.** Update both handlers' `@Success` to `data=model.AppRemovalResult`. Add `approval: ''` to typed fixtures; mocks answer `{appId, approval}`.
- [ ] **Step 4: Run** `make swagger`, `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/`, inspect the diff (only `approval`, `appId`), `go test ./internal/server/ ./internal/authserver/`, `make go-test`, `cd web && pnpm tsc -b && pnpm vitest run src/features/apps src/api src/features/authserver src/features/settings` → PASS. **Commit** `feat(apps): Name the approval in the app list, the code answer and removals`.

### Task 3: Session-safe sign-out and account deletion

Changes LogoutPage, `signOutLocally`, push sign-out and the 401 path for every user, apps or not.

**Files:**
- Create: `web/src/features/apps/appKeys.ts` (the leaf part only), `web/src/lib/retiredSession.ts`, `web/src/lib/signOutStorage.test.ts`
- Modify: `web/src/api/client.ts` (request interceptor, `expireSession`, `finishDeletionCleanup`, `resumeDeletionCleanup`, `signOutDevicePush`), `web/src/api/user.ts` (`logout`), `web/src/api/notification.ts` (new `removeChannelDeviceRetired`), `web/src/features/notifications/push/operations.ts` (`signOutPush`, `signOutPushLocal`), `web/src/lib/metrics.ts` (`trackEvent` option), `web/src/features/auth/localSignOut.ts`, `web/src/features/auth/LogoutPage.tsx`, `web/src/features/settings/DeleteDataPage.tsx`, `docs/regression-test-plan.md` (section 2, Logout; section 12, data deletion)
- Test: `localSignOut.test.ts`, `LogoutPage.test.tsx` (update its ordering assertions), `web/src/api/client.test.ts`, `DeleteDataPage.test.tsx`, `signOutStorage.test.ts`, the push operations test

**Interfaces:**
- Produces:
  - `appKeys.ts`: `STOP_KEY_PREFIX = 'econumo-app-stop:'`, `REPAIR_KEY_PREFIX = 'econumo-app-repair:'`, `removeAllStopKeys(): void` (synchronous, never throws).
  - `retiredSession.ts`: `interface RetiredSession { token: string; userId: string | null; base: string }`; `retireSession(): RetiredSession | null` — captures token, user (`getSessionUserId()`, else the cached user's id) and `backendHost()`, then `removeAllStopKeys()`, then `removeToken()`, synchronously; `null` when no token (stop keys still removed). `noNewSession(): boolean` — `getToken() === null`.
  - `AxiosRequestConfig.retired?: { token: string; base: string; push: boolean }`: the interceptor sends `Bearer <token>` and never reads `getToken()`; it cancels unless the URL's origin is `new URL(base).origin` and, with `push`, also the page's origin; the desktop-shell rule runs first; its 401 is owned. The existing `pushToken` path and `removeChannelDevice(auth, body)` stay unchanged for `PushRow.tsx` and `operations.ts:404`.
  - `removeChannelDeviceRetired(retired: RetiredSession, deviceId: Id): Promise<void>`; `logout(retired: RetiredSession): Promise<LogoutResultDto>` posts to `${retired.base}/api/v1/user/logout-user` with `timeout: LOGOUT_TIMEOUT_MS = 5_000`; `signOutPush(retired: RetiredSession, boundMs?): Promise<string[]>` (its steps after each await, `forgetPushState` and unsubscribe included, run only while `noNewSession()`).
  - `trackEvent(metric, props?, opts?: { asSession?: RetiredSession })`: with `asSession`, the `hasToken()` gate reads the captured session; consent and build checks stay.
  - `signOutLocally(opts?: { keepPendingWrites?: boolean; keepAppLock?: boolean; retired?: RetiredSession | null })`: retires the session itself when `retired` is `undefined`; resets analytics when a session was retired; every storage step after retirement (app lock config, `clearSignedOutStorage`, `clearPersistedQueryCache`, `clearPendingWrites`, drafts) runs only while `noNewSession()`; in-memory steps (`endAppsSession`, `endAuditSession`) always run.

- [ ] **Step 1: Write the failing tests**:
  - `signOutStorage.test.ts`: `clears stop and repair keys`: `econumo-app-stop:a`, `econumo-app-repair:a` gone; `econumo-app-reset:https://x`, `econumo-app-reset-done:https://x` kept.
  - `LogoutPage.test.tsx` (real push operations, msw): `retires the session before any request`: when `remove-channel-device` and `logout-user` are sent, `localStorage` has no `token` and no `econumo-app-stop:` key, and both carry `Bearer <old token>` to the captured base; `a logout request that never answers ends on the login page after 5 s`; `server address changed meanwhile`: requests still go to the captured base; `a sign-in in another tab during the logout request`: the new `token`, its query cache, its push state and its app lock config survive; `USER_LOGOUT is captured` (the analytics sink receives it with the outgoing identity) and analytics is reset after it.
  - `client.test.ts`: `retired requests ignore the current token`; `retired push request to another origin is cancelled`; `a 401 on a retired request ends nothing`; `expireSession removes every stop key before the token`; `PushRow's removeChannelDevice still needs the current session`.
  - `localSignOut.test.ts`: `retires when called with a token` (stop keys, then token); `leaves a new session alone` (a token stored between retirement and the awaits: no storage step runs).
  - `DeleteDataPage.test.tsx`: `stop keys go before the schedule request` (none left when sent; the token still there); `a 400 restarts the steps signed in`; `a 429 keeps the step and the session`; `success signs out`; `finishDeletionCleanup and resumeDeletionCleanup retire first and pass the captured user to signOutDevicePush` (a null user skips push).
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/lib/signOutStorage.test.ts src/features/auth src/api/client.test.ts src/features/settings/DeleteDataPage.test.tsx src/features/notifications` → FAIL.
- [ ] **Step 3: Implement.** LogoutPage, one synchronous block: `const retired = retireSession()`; then `signOutPush(retired)`, `logout(retired)`, `trackEvent(USER_LOGOUT, undefined, { asSession: retired })`, `signOutLocally({ ...opts, retired })`, `signOutPushLocal(retired.userId, hashes)` only while `noNewSession()`; the redirect rules stay. `expireSession`: `retireSession()` replaces `removeToken()`. DeleteDataPage: `removeAllStopKeys()` right before `scheduleDeletion.mutateAsync`.
- [ ] **Step 4: Run** the same command and `pnpm tsc -b` → PASS.
- [ ] **Step 5: Regression plan.** Section 2, Logout: "with `logout-user` blocked in devtools, Log out still lands on the login page within about 5 s; while it is pending, localStorage holds no `token` and no `econumo-app-stop:` key; after it, no `econumo-app-repair:` key either". Section 12, deletion: "while `schedule-user-deletion` is pending no `econumo-app-stop:` key is left; a wrong code restarts the steps signed in; a 429 keeps the step". **Commit** `fix(auth): Retire the session before the sign-out requests`.

### Task 4: Session hash, stop and repair keys, locks

**Files:**
- Create: `web/src/features/apps/sessionHash.ts`, `web/src/features/apps/webLocks.ts`, tests beside them and `appKeys.test.ts`
- Modify: `web/src/features/apps/appKeys.ts`, `web/src/lib/storage.ts` (`onSignedIn`)

**Interfaces:**
- Consumes: Task 3 (`STOP_KEY_PREFIX`, `REPAIR_KEY_PREFIX`, `removeAllStopKeys`).
- Produces:

```ts
// storage.ts (adds; setSignInListener stays the app lock's)
export function onSignedIn(fn: () => void): () => void   // called by setToken after the session is stored
// sessionHash.ts
export function hashToken(token: string): Promise<string>          // SHA-256 hex, crypto.subtle
export function sessionHashNow(): string | null                    // sync: known hash of getToken(), compared by token string first
export function ensureSessionHash(): Promise<string | null>
export function onNewSessionHash(fn: (hash: string) => void): () => void  // fires once per token string; hashing starts from onSignedIn, at start and on a token storage event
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
export function authorityOf(e: AuthorityEntry): Authority     // Decision 4; access = ACCESS_REVOKED unless installed, approved, allowed
export function accessOf(approval: string, origin: string): string
export function readStop(appId: string): StopValue | null
export function readRepair(appId: string): string | null
export function removeStop(appId: string): void                           // sync, no lock
export function removeStopsWhere(pred: (appId: string, v: StopValue) => boolean): void
export function writeAuthority(appId: string, replaces: StopValue | null | 'absent', next: Authority): Promise<StopValue | null>  // under econumo-app-authority:<appId>; writes only while the key still holds `replaces` ('absent': no key)
export function withdrawStop(appId: string): Promise<StopValue | null>    // removeStop, then writeAuthority(appId, 'absent', same grant and access) with a fresh id (Decision 3)
export function ensureAppKeys(appId: string, from: Authority): Promise<{ stop: StopValue; repair: string } | null>
export function moveRepair(appId: string): boolean
export function moveAllRepairKeys(): void                                  // every econumo-app-repair: key present
export function savedStoreOff(): boolean
export function turnSavedStoreOff(): void
export function onAppKeysChanged(fn: (appId: string | null, kind: 'stop' | 'repair') => void): () => void  // this tab's writes and `storage` events
```

- [ ] **Step 1: Write the failing tests** (fake `navigator.locks` as in `codeReset.test.ts`):
  - `sessionHash.test.ts`: `hash is known only for the token it was computed for`; `onNewSessionHash fires once per token, also for a same-tab setToken (password and OAuth sign-in both go through setToken)`.
  - `webLocks.test.ts`: `ifAvailable decides in the callback`; `no callback in 1.5 s → null and a late grant is released`; `rejection → null`; `no navigator.locks → null`; `runUnderLock gives up after 1.5 s`.
  - `appKeys.test.ts`: `writeAuthority replaces only the value it names`; `a new id on every write`; `removeStop is synchronous and needs no lock`; `withdrawStop leaves the key absent if another write came first`; `writing the same grant and access moves nothing`; `a throwing setItem removes the key and turns the store off` (also from `ensureAppKeys`, Review Focus 1); `no Web Locks: ensureAppKeys → null, store off, removeStop still works` (Review Focus 2); `unreadable JSON reads as null`; `onAppKeysChanged fires for this tab's writes and for storage events of both prefixes`; `authorityOf sorts permissions; revoked, unapproved or not allowed → access 'revoked'; another granted set moves grant but not access`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/sessionHash.test.ts src/features/apps/webLocks.test.ts src/features/apps/appKeys.test.ts` → FAIL.
- [ ] **Step 3: Implement.**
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
export function readRecord(key: RecordKey, now: number): Promise<SavedRecord | null | Unavailable>  // deletes and returns null for a row past either age
export function listRecords(userId: string, issuer: string, now: number): Promise<SavedRecord[] | Unavailable>
export function putRecord(next: SavedRecord, stillCurrent: () => boolean): Promise<'stored' | 'refused' | Unavailable>  // erases rows of other sessions first; stillCurrent runs synchronously inside the transaction just before put
export function deleteRecordIf(key: RecordKey, pred: (row: SavedRecord) => boolean): Promise<void>
export function markSuspect(key: RecordKey, observedSavedAt: number, stillCurrent: () => boolean): Promise<boolean>  // same savedAt → moveRepair, then mark, one transaction, bounded 1.5 s
export function deleteAppRows(appId: string | null): Promise<boolean>  // a reset; null = every app; false when not committed in 1.5 s
export function eraseUnusable(ctx: { userId: string | null; sessionHash: string | null; now: number }): Promise<void>
export function renewConfirmedAt(key: RecordKey, approval: string, at: number, keys: KeysNow): Promise<void>  // only a current, within-age row of this session and approval
export function resetSavedStoreForTests(): Promise<void>
// savedEligibility.ts
export interface KeysNow { sessionHash: string | null; stop: StopValue | null; repair: string | null }
export function keysNow(appId: string): KeysNow
export function recordCurrent(r: SavedRecord, k: KeysNow): boolean      // session, stop id, repair equal; not suspect
export function withinAge(r: SavedRecord, now: number): boolean          // confirmedAt ≤ 7 days and not in the future; savedAt ≤ 30 days
export function offlineEndsAt(r: Pick<SavedRecord, 'confirmedAt' | 'savedAt'>): number  // min(confirmedAt + 7 d, savedAt + 30 d)
export function originNeedsHttpAllowance(origin: string): boolean        // mirror of model.AppOriginNeedsHTTPAllowance
export function allowedHere(e: { origin: string; isGlobal: boolean; notForServer: boolean }): boolean
export function offlineOpenable(r: SavedRecord | null, ctx: { now: number; locked: boolean; keys: KeysNow }): boolean
export function matchesEntry(r: SavedRecord, e: AppDto): boolean         // installed, approved with r.approval, allowedHere, same permissions and granted, offline true
export function recordAsApp(r: SavedRecord): AppDto
```

- [ ] **Step 1: Write the failing tests** (`fake-indexeddb/auto`, fake timers):
  - `savedEligibility.test.ts`: `offlineOpenable field by field` (each of: suspect, another session hash, stop id or repair not current, `confirmedAt` 7 d + 1 ms old, in the future, `savedAt` 30 d + 1 ms old, `APPS` off, a non-global app with `APPS_USER_INSTALL` off, an `http://192.168.1.2` origin without `APPS_ALLOW_HTTP`, lock closed → false; all met → true); `originNeedsHttpAllowance` matches the Go cases (copy the table from `internal/model`); `matchesEntry` false on any differing field.
  - `savedStore.test.ts`: `putRecord refuses when stillCurrent turns false`; `putRecord erases another session's row first`; `deleteRecordIf checks the row inside its transaction`; `readRecord deletes a row past 7 days without confirmation or 30 days since the save`; `renewConfirmedAt does not revive an expired, foreign-session or other-approval row`; `eraseUnusable deletes only unusable, expired or oversize rows`; `total over 10 MB drops the least recently saved app`; `markSuspect leaves a newer row alone and moves the repair key only with the mark`; `deleteAppRows reports false on a stalled transaction`; `reads give up after 1.5 s with 'unavailable'`; `an IndexedDB error turns the store off`; `opening uses database econumo-apps, never econumo`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/savedStore.test.ts src/features/apps/savedEligibility.test.ts` → FAIL.
- [ ] **Step 3: Implement** with raw IndexedDB as `web/src/lib/db.ts` does (no new dependency), one connection, `onversionchange` closes it. Size is UTF-8 bytes of `data`.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): A saved data store with the launcher entry`.

### Task 6: The app list: answers, stamp, kept list, attempts and drops

**Files:**
- Create: `web/src/features/apps/connectivity.ts`, `web/src/features/apps/listAnswer.ts`, tests beside them
- Modify: `web/src/features/apps/queries.ts` (`fetchAppsForSession`), `web/src/features/apps/answers.ts`, `web/src/features/apps/persist.ts`, `web/src/lib/queryPersist.ts` (`queueSession`, `fencedForWrite`, the restore in `withTransactionRestore`), `web/src/api/apps.ts` (`getAppList(opts: { timeout: number; signal: AbortSignal })`)
- Test: `queries.test.tsx` (msw, unmocked), `persist.test.ts`, `web/src/lib/queryPersist.test.ts`, `SidebarApps.test.tsx`

**Interfaces:**
- Consumes: Task 4 (`ensureSessionHash`, `sessionHashNow`, `readStop`, `readRepair`).
- Produces:

```ts
// connectivity.ts
export const LIST_ATTEMPT_TIMEOUT_MS = 15_000
export const LIST_RECOVERY_DELAYS_MS = [5_000, 10_000, 20_000, 60_000]   // the last repeats (Decision 12)
export const OFFLINE_LIST_WAIT_MS = 4_000
export function dropSerial(): number              // moves when onlineManager goes offline and when a list attempt ends with no HTTP response
export function onDrop(fn: () => void): () => void
export function beginListAttempt(): number
export function endListAttempt(attempt: number, gotResponse: boolean): void
export function useListStalled(mountedAt: number): boolean  // since mountedAt: no HTTP response for 4 s while an attempt runs, or the latest attempt ended without one and none answered since
export function useListRecovery(active: boolean): void       // refetchQueries(apps) on LIST_RECOVERY_DELAYS_MS while active; never through invalidateQueries
// listAnswer.ts
export interface ListStart { token: string; dropSerial: number; keys: Map<string, { stop: StopValue | null; repair: string | null }>; prev: Map<string, AuthorityEntry> }  // prev: this tab's last applicable entries
export interface ListAnswer { session: string; start: ListStart; entries: ReadonlyMap<string, AppDto>; applicable: boolean | null }  // null until Task 7 decides
export function startListRequest(): ListStart
export function appliedListAnswer(client: QueryClient): ListAnswer | null   // Decision 6; never from setQueryData or a restored list
export function answerAfterLatestDrop(a: ListAnswer): boolean               // a.start.dropSerial === dropSerial()
export function persistedListSession(): string | null                      // the applied answer's session, read when a snapshot is queued (Decision 7)
```

- [ ] **Step 1: Write the failing tests**:
  - `connectivity.test.ts`: `an attempt with no response at 15 s is aborted and counts as a drop`; `an HTTP error is a response`; `useListStalled after 4 s without a response; a 500 then a hanging attempt is not stalled until 4 s after it started`; `onlineManager offline moves dropSerial`; `useListRecovery refetches at 5, 10, 20, then every 60 s while active and stops when inactive`.
  - `queries.test.tsx` (msw): `appsRetry stays finite` (the existing "ends in an error after two retries" still passes); `a pending install awaiting the list invalidation settles while the server hangs` (abort-aware handler, 15 s); `a received answer is processed even when the query is cancelled` (the transport has its own `AbortController` for the 15 s limit, not the query's signal).
  - `listAnswer.test.ts` (a real `QueryClient`, two different answers): `the applied answer follows the second fetch` (its entries, session and start); `setQueryData changes neither the answer nor its entries`; `token replaced while the request runs → SessionChangedError, no answer`; `an answer started before a drop is not after the latest drop`.
  - `persist.test.ts` / `queryPersist.test.ts`: `stored apps entry carries econumoSession captured at enqueue and no launcherText, in both the localStorage snapshot and putSnapshot`; `restore drops an apps entry whose stamp is missing or another session's, after choosing between the two stores`; `a restored list never yields appliedListAnswer`; `no ListStart token in either store`; `a successful list, then a poll failing while retried and failing for good: both snapshots hold the list, no Authorization header, no error`; `restored in a new client the launcher shows the app`; `hasNotifications stays false`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/connectivity.test.ts src/features/apps/listAnswer.test.ts src/features/apps/queries.test.tsx src/features/apps/persist.test.ts src/lib/queryPersist.test.ts src/features/apps/SidebarApps.test.tsx` → FAIL.
- [ ] **Step 3: Implement.** `isHeldBridgeList` becomes `isHeldList` for the bridge list and `queryKeys.apps`. `queueSession` also records `persistedListSession()`; `fencedForWrite` writes it as `econumoSession`.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): Trusted list answers and a kept list`.

### Task 7: Authority changes and the deletion table

**Files:**
- Create: `web/src/features/apps/authority.ts`, `authority.test.ts`
- Modify: `queries.ts` (`fetchAppsForSession`, `useAppMutation` passes the started session to `onSuccess`, every app mutation's `onSuccess`, `useAppUninstall`), `answers.ts`, `session.ts` (`installAppsSessionListener`), `launcherStore.ts`, `web/src/features/authserver/queries.ts` (`useRevokeConnectedApp`), `web/src/main.tsx`
- Test: `authority.test.ts`, `queries.test.tsx`, `session.test.ts`, `launcherStore.test.ts`, the Connected apps test

**Interfaces:**
- Consumes: Tasks 2, 4, 5, 6.
- Produces:

```ts
export function applyNegativeEvidence(list: AppDto[], start: ListStart): void     // any HTTP answer of the list, applied or not; losses only
export function applyPositiveAnswer(answer: ListAnswer): boolean                  // sets answer.applicable; false → the list is fetched again
export function applyEntryAnswer(entry: AppDto, started: AppSession): void        // permission, approval, manifest mutations
export function applyRemoval(removed: AppRemovalDto, origin: string | null, started: AppSession): void  // origin captured before the mutation; null when unknown
export function applyRefusal(appId: string, refusal: AppRefusal, ctx: { session: AppSession; access: string }): void
export function materializeApproval(appId: string, approval: string, origin: string): Promise<'moved' | 'already' | 'refused'>
export function confirmedAt(appId: string, approval: string): number | null       // latest applicable answer or code answer in which this approval stood
export function launcherTextHeld(appId: string): boolean                          // true from a stop move until the next applicable answer
```

A **loss** for an app, against the key's `access` (and, when known, `start.prev`): missing, uninstalled, not approved, not allowed here, another approval or origin, `offline: false`, or a permission or grant in `prev` no longer present. Anything else that changes the authority (an addition, an equal set with new fields) is positive and needs an applicable answer.

- [ ] **Step 1: Write the failing tests**, one per row of the spec's deletion table and the stop-key rules, each checking the record is unusable at once and erased later:
  - `losses move the stop key from any received answer`: each loss above → `readStop` null at once; the same from an answer the query library cancelled; an addition in a cancelled answer moves nothing; evidence for another session or another `access` than the key's does nothing; a revocation before any mount creates a `revoked` key.
  - `positive answers apply only with unchanged keys`: keys changed since start → `false` and a refetch, key untouched; unchanged with a new grant → written via `writeAuthority`; a notification switch with an equal grant moves nothing; `setQueryData` and a restored list change nothing; `confirmedAt` moves only on applicable answers and code answers.
  - `refusals`: `not_approved`, `manifest_changed`, `not_found`, `not_installed`, `not_for_server` → that app's key removed when `ctx.session` is current and `ctx.access` is the key's; `disabled` → every stop key removed.
  - `removals`: uninstall and revoke success remove the key only while its `access` is `accessOf(approval, origin)`; unknown origin → removed (fails closed); `appId: ""` → nothing; another session → nothing.
  - `materializeApproval moves "" to the approval once` (already written by another tab → `'already'`).
  - `a stop move clears the launcher text` until the next applicable answer.
  - `erase at start and after a sign-in`: `main.tsx` starts `eraseUnusable` before the router, never blocking it more than 1.5 s; `onNewSessionHash` erases the previous session's rows; a session change in another tab ends the apps session as today; `sign-out during a write`: the put is refused inside its transaction.
  - `an expired session through the real 401 interceptor`: every stop key gone, records unusable.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/features/authserver` → FAIL.
- [ ] **Step 3: Implement.** Negative evidence runs in the query function on any HTTP answer, before the cache applies it; positive in `answers.ts` on `success && !manual`. Removals use `removeStop`; writes `writeAuthority`.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): Withdraw saved data with the authority that saved it`.

### Task 8: The controller: async init, `save`, `online`, code attempts

**Files:**
- Modify: `web/src/features/apps/protocol.ts`, `frameController.ts`, `AppFrameHost.tsx` (wires the new deps with stubs: `initPayload` resolves `online` from `useOnline()` and `saved: null`; `onCode` resolves `'post'`; `onSave`, `onWithdraw` no-ops until Task 9)
- Test: `protocol.test.ts`, `frameController.test.ts`

**Interfaces:**
- Consumes: Task 1 (shapes), Task 2 (`IssueAppCodeResultDto.approval`), Task 6 (`dropSerial`).
- Produces:
  - `protocol.ts`: `SAVE_MAX_BYTES = 1_048_576`, `CODE_REQUEST_TIMEOUT_MS = 15_000`; `InitPayload` gains `online: boolean` and `saved: { data: string; savedAt: string } | null`; `ShellMessage` gains `{econumo: 1; type: 'online'; online: boolean}` and `{econumo: 1; type: 'code'; codeChallenge: string; error: 'offline'}`; `AppMessage` gains `{type: 'save'; data: string | null}`.
  - `FrameControllerDeps`: `initPayload(): Promise<InitPayload>` (was synchronous); `issueCode(req): Promise<IssueAppCodeResultDto>` (the host's wrapper applies refusal evidence itself, Task 9); `onCode(approval: string): Promise<'post' | 'refuse'>`; `isOnline(): boolean`; `onSave(data: string): void`; `onWithdraw(): void`; `onDrop(): void`.
  - `FrameController` gains `setOnline(online: boolean): void` and `noteDrop(): void`.

Order of operations:
- **`ready`**: new generation if needed; `await deps.initPayload()`; then recheck generation, window and binding (the deps recheck authority); post `init`; mark `initDone`. An `authorize` before `initDone` is ignored (the reference client sends none before `init`).
- **`authorize`**: offline → `error: 'offline'` at once. Else a new attempt id; `issueCode` with a 15 s deadline; on success recheck attempt id, generation, binding and connection serial, then `await deps.onCode(approval)`, recheck the same again, then post the code (or nothing on `'refuse'`). A timed-out or superseded attempt's success is dropped; its refusal still reaches the host wrapper, which applies it independently of the controller.

- [ ] **Step 1: Write the failing tests**:
  - `parseAppMessage`: `save` with a string up to 1 MB of UTF-8 or `null` accepted; over 1 MB, a number, missing `data` → `null`.
  - `init waits for initPayload and is dropped if the generation changed meanwhile`; `authorize before init is ignored`.
  - `save before a code is refused`; `save after a drop needs a new code`; `save(null) after any code reaches onWithdraw, also offline and after a drop`; `save(null) before any code is ignored`.
  - `authorize while offline answers error offline at once, no issueCode`.
  - `attempt A times out at 15 s, B starts, A succeeds late → A dropped, B posted`; `A settles after unmount → nothing posted`; `onCode 'refuse' posts nothing`; `the frame changes during onCode → nothing posted`.
  - `setOnline posts online only after init and only on a change`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/protocol.test.ts src/features/apps/frameController.test.ts src/features/apps/AppFrameHost.test.tsx` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command and `pnpm tsc -b` → PASS. **Commit** `feat(apps): Async init, save and code attempts in the frame controller`.

### Task 9: The frame host saves, withdraws and delivers (online)

**Files:**
- Create: `web/src/features/apps/savedFrame.ts`, `savedFrame.test.ts`, `web/src/features/apps/savedWriter.ts`, `savedWriter.test.ts`
- Modify: `AppFrameHost.tsx`, `useAppView.ts` (`liveApp`, the applied answer), `AppViewBody.tsx`
- Test: `AppFrameHost.test.tsx`

**Interfaces:**
- Consumes: Tasks 4 to 8.
- Produces:

```ts
// savedFrame.ts: one per iframe element, created at mounting acceptance
export interface FramePin { frameId: string; appId: string; userId: string; issuer: string; token: string; sessionHash: string
  origin: string; approval: string; permissions: AppPermission[]; granted: AppPermission[]; offline: boolean
  keys: { stop: StopValue; repair: string } | null   // null: storage full or no locks → saving off, withdrawal still possible
  emptyApproval: boolean }
export function pinFrame(from: AppDto | SavedRecord): Promise<FramePin | null>   // null only without a session hash
export interface Observed { savedAt: number; confirmedAt: number }
export interface SavedFrame {
  readonly pin: FramePin | null
  readonly writer: boolean
  readonly receivedSaved: boolean        // a non-null saved was posted (Decision 3)
  readonly savedString: boolean
  readonly observed: Observed | null     // the row read at mount, then the row actually delivered
  readonly delivered: Observed | null
  deliver(answer: ListAnswer | null): Promise<{ data: string; savedAt: string } | null | 'gone'>  // 'gone' offline only
  canSave(): boolean       // writer; keys current; read finished; no usable row withheld; not emptyApproval; an applicable answer after the latest drop shows the pin; a code since that drop
  canWithdraw(): boolean   // same session; stop access equals the pin's (or the materialized approval's)
  save(data: string): void
  withdraw(): Promise<void>                 // withdrawStop, notes the new id (exempt), deleteRecordIf; never coalesced
  noteCode(approval: string): Promise<'post' | 'refuse'>  // Cut 3; may wait for materializeApproval (≤ 1.5 s)
  noteAnswer(answer: ListAnswer): void
  noteDrop(): void
  dispose(): void                        // cancels the queued write, releases the save lock
}
export function createSavedFrame(pin: FramePin | null, opts: { mode: 'online' | 'offline'; autoReopen: boolean }): SavedFrame  // starts the save-lock request and the row read
// savedWriter.ts
export const SAVE_INTERVAL_MS = 1_000
export function queueSave(pin: FramePin, launcher: SavedLauncher, data: string): void
export function cancelQueuedSave(frameId: string): void
```

`deliver` order: wait for the save-lock decision (≤ 1.5 s), then re-read the row in its own transaction (≤ 1.5 s); build `saved` only if the row carries the pin's identity and keys, passes `recordCurrent` and `withinAge`, and (online) `matchesEntry` of the applicable answer's entry after the latest drop; record it as `delivered`. A changed row during the lock wait is the row checked. The host's `initPayload` awaits `deliver` and then rechecks binding before resolving. `AppFrameHostProps` gains `liveApp: AppDto | null` (the unfrozen entry of the applied answer; `null` offline), used by every saved-data check instead of the popup's frozen copy. The host's `issueCode` wrapper calls `applyRefusal` with the session and access captured at request start, before handing the error to the controller.

On `noteCode(approval)`: equal to the pin's (or an empty pin's first code) → `materializeApproval` if the pin is empty, then `'post'`; another approval than a non-empty pin's → if the key's access is still the pin's, `removeStop`, then `'refuse'`; the host then removes the frame and refetches the list.

- [ ] **Step 1: Write the failing tests** (`fake-indexeddb`, fake locks):
  - `savedFrame.test.ts`: `only the frame that got the save lock saves`; `a frame that missed it never saves, also after the holder closed`; `deliver re-reads after the lock and returns null when the row changed to another identity`; `deliver withholds a suspect row`; `a read that gave up (1.5 s) → null and canSave false` (Review Focus 3); `emptyApproval: saved null, never saves, its first code 'post' and not removed by its own move; another approval than a non-empty pin's → 'refuse' and the stop key removed` (Review Focus 4); `withdraw from a non-writer, after a drop, offline and with keys null`; `the withdrawing frame stays after its own move (also offline) and is removed by a later write`; `a writer that can no longer save cancels its queued write and releases the lock`; `a moved stop key removes frames with receivedSaved or savedString; others stay`; `a moved repair key ends saving and removes no frame`; `full storage at pin → keys null, frame opens online, saved null, withdraw works` (Review Focus 1); `no Web Locks → canSave false, saved null` (Review Focus 2); `an answer from before the latest drop, or a setQueryData edit, does not enable saving`.
  - `savedWriter.test.ts`: `three saves in 300 ms → one put with the last data`; `rows of another session are erased before the write`; `a drop cancels the queued write`; `a put after a stop move is refused inside the transaction`.
  - `AppFrameHost.test.tsx`: `init.saved from a matching record only after an applicable answer since the mount`; `init.saved present as null with no record, and for an app with offline false`; `a refusal for attempt A applies after unmount`; `pagehide hides the frame; pageshow from the back-forward cache or visibilitychange to visible shows it only after session, lock, keys, approval and expiry checks`; `a permission switched off under the open settings popup: the old frame's save is dropped`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps` → FAIL.
- [ ] **Step 3: Implement.** A new iframe (reset, Try again) gets its own `SavedFrame`.
- [ ] **Step 4: Run** the same command and `pnpm tsc -b` → PASS. **Commit** `feat(apps): One saving frame per app, delivering its saved data`.

### Task 10: Opening offline, the line above the frame, back online, the launcher

**Files:**
- Create: `web/src/features/apps/OfflineSavedLine.tsx`, `web/src/features/apps/useOfflineRecord.ts`
- Modify: `useAppView.ts` (`listStalled`, `useListRecovery`), `AppViewBody.tsx`, `AppFrameHost.tsx` (`mode`), `useFrameAttempts.ts`, `SidebarApps.tsx`, `web/src/components/OfflineNotice.tsx` (`force?: boolean`, `className` kept), `web/src/lib/metrics.ts`, `locales/*.json`
- Test: `AppFrameHost.test.tsx`, `AppPage.test.tsx`, `SidebarApps.test.tsx`, an msw suite `web/src/features/apps/offlineOpen.test.tsx` (real list fetch, for Review Focus 5), `web/src/lib/offline-notice-coverage.test.ts`

**Interfaces:**
- Consumes: Tasks 5 to 9.
- Produces: `useOfflineRecord(appId: string): { record: SavedRecord | null; loaded: boolean }` (dropped if session or keys changed while read; `loaded` with `null` after 1.5 s); `AppView.listStalled: boolean`, `AppView.liveApp: AppDto | null`; `AppFrameHostProps.mode: 'online' | 'offline'`, `record: SavedRecord | null`; `OfflineNotice({ className?, force? })`; `METRICS.APP_OPEN_OFFLINE = 'appAppOpenOffline'` at the first `ready` of a frame mounted offline; `useOfflineLaunchers(): AppDto[]` (records passing `offlineOpenable` whose app the installed, visible list entries lack).

Copy (`apps.frame`, en): `offlineSaved`: "Offline. Saved {{ago}}. You can read but not change anything." (`ago` from `Intl.RelativeTimeFormat` in the UI language).

| Event | Result |
|---|---|
| A frame mounted online is running and the connection drops | it stays; `online: false`; `authorize` answered `offline`; string saves stop; its expiry follows `delivered` (none delivered: it keeps running as today) |
| No frame, browser offline or `listStalled`, `offlineOpenable(record)` | host in `offline` mode from `recordAsApp(record)`: the line, `init.online: false`, `init.saved`; no owed reset runs; recovery refetches run |
| The same, not openable, or the read gave up | `OfflineNotice force` |
| An applicable answer after the latest drop showing the pinned identity (approval, permissions, granted, `offline`, allowed) | the same iframe: `setOnline(true)`, the line goes, `authorize` answered again; saving needs that new code |
| An applicable answer that differs | frame removed, stop key moved if the authority changed, the state the list gives |
| An HTTP error after the 4 s fallback | offline view and record stay, recovery continues; a 401 ends the session |
| `offlineEndsAt(delivered)` reached, without navigation | frame closed, the notice |
| No `ready` in 10 s offline | the notice replaces the frame; record kept |
| A stop move for this app while offline | frame removed with the notice (not the withdrawing frame, Decision 3) |

- [ ] **Step 1: Write the failing tests**, one per row, and: `a list that hangs opens offline after 4 s, aborted at 15 s, refetched at 5 s` (msw handler that never answers and honours the abort, Review Focus 5); `a 500 does not open offline before the fallback`; `offline mount after a restart from the record alone`; `app lock on: notice, no frame`; `a restored list marking the app uninstalled does not hide a usable newer record`; `the launcher shows an app from its record when the list lacks it, with no launcher text from a restored list`; `a record read for one identity, then the keys move before it resolves: no saved`; `an online frame going offline expires at offlineEndsAt(delivered)`; `APP_OPEN_OFFLINE once`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/lib/offline-notice-coverage.test.ts` → FAIL.
- [ ] **Step 3: Implement.** One rendering place for the host in `AppViewBody`, so the iframe element survives the switch between modes; the line is a sibling above it. The online mount still needs a list this view fetched.
- [ ] **Step 4: Run** the same command, `pnpm vitest run src/lib` and `pnpm tsc -b` → PASS.
- [ ] **Step 5: Translate** `offlineSaved` in all 11 catalogues; from the repository root `go test ./internal/test/i18ntest/` → PASS. **Commit** `feat(apps): Open an app offline from its saved record`.

### Task 11: Resets and suspect records

**Files:**
- Modify: `web/src/features/apps/useFrameAttempts.ts`, `AppFrameHost.tsx`, `queries.ts` (`useResetApp`, `oweResetOfListedApps`), `AppSettingsDialog.tsx`, `web/src/features/transactions/useFullReload.ts`, `locales/*.json`
- Test: `AppFrameHost.test.tsx`, `AppSettingsDialog.test.tsx`, `queries.test.tsx`, `useFullReload.test.tsx` (update the existing reset-failure and event tests)

**Interfaces:**
- Consumes: Task 5 (`markSuspect`, `deleteAppRows`), Task 4 (`moveRepair`, `moveAllRepairKeys`), Task 9 (`SavedFrame.observed`, `createSavedFrame(…, { autoReopen })`).

Copy (`apps.app`, en): `resetSavedHint`: "The data this app saved on this device is deleted too."

- [ ] **Step 1: Write the failing tests**:
  - `level 2 marks the observed row suspect` (the row read at mount, or the one delivered; no `ready` in time or `failed` online, from a frame whose session, stop and repair are current) and moves the repair key; `the automatic reopen gets saved null and, with a usable row withheld, never saves`; `the mark is bounded at 1.5 s and the reopen does not wait for it`.
  - `failed offline`: the notice, the observed row suspect, a reset owed for the next online open.
  - `Reset app deletes the app's rows and leaves both keys`; `shows resetSavedHint when a record exists`; `rows not deleted within 1.5 s: the repair key moves and the reset reports failure`; `success only when both the row deletion and the code reset succeeded`; `a frame in another tab keeps working`.
  - `Clear the cache and reload deletes every app's rows`; `not committed within 1.5 s: every repair key present moves (apps absent from the list included) and the action reports failure`; keys and open frames stay.
  - `appReset fires when a reset starts` (spec lines 717-719: `source: 'auto'` at level 2, `'settings'` at level 3), not on its success; the code-reset lock wait stays 15 s.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/features/transactions/useFullReload.test.tsx` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command → PASS. **Translate** `resetSavedHint`; from the repository root `go test ./internal/test/i18ntest/` → PASS. **Commit** `feat(apps): Resets delete saved data; broken opens mark it suspect`.

### Task 12: Docs, the regression plan, review

**Files:**
- Modify: `docs/internals/embedded-apps.md`, `docs/internals/frontend.md`, `docs/regression-test-plan.md` (section 12d, 📱 marks), the spec ("Calls made here": Decisions 2 to 12)

- [ ] **Step 1: Document.** Internals: the record and its fields, the two keys per app and who moves them, the save and authority locks, the session hash, `ListAnswer`, the deletion table and where each row is wired, `confirmedAt`, the offline gate and the table of Task 10, the list's attempts, drops and recovery, operator withdrawal (Decision 11). Frontend: the `econumo-apps` database next to `econumo`, the retired-session sign-out. Regression plan 12d: replace the item at about line 6295 ("an app page opened offline shows the offline notice and no app") with: opened before and saved → readable offline with the line; never opened or never saved → the notice. Add: open Checklists online twice, then offline (airplane mode 📱) → readable with the line; reload offline → still readable; sign out, sign back in, go offline → the notice; uninstall → the notice; Econumo hanging with the browser online → opens after about 4 s; back online → the line goes and ticking works; Reset app → the saved data is gone, a second tab keeps working; a preinstalled app's first open saves nothing, the second does.
- [ ] **Step 2: Run** `make go-lint` and `cd web && pnpm lint && pnpm tsc -b && pnpm vitest run src/features/apps src/features/auth src/lib src/api`. **Commit** `docs(apps): Saved data and opening offline`. Then `agent-review`, a draft PR, ready once CI is green.

### Task 13: `econumo/skills`: `build-econumo-app`

**Files:** `skills/build-econumo-app/{SKILL.md, references/contract.md, references/local-testing.md, references/service-worker.md, assets/econumo-app.js, assets/econumo-app.d.ts, assets/app.js, assets/index.html, assets/econumo.json, assets/serve.py}` plus a new `assets/sw.js`, in `econumo/skills`, feature branch, its own PR.

- [ ] **Step 1: Update** the contract (`init.online`, `init.saved` absent vs `null`, `online`, `save` and its `true`, `error: "offline"`, the 20 s code wait), copy `econumo-app.js` and `.d.ts` from Econumo's merge commit, the dials an author meets. The starter becomes an offline app: `econumo.json` gets `"offline": true` and `"page": "/app/"`; its page and routes move under `/app/`; `sw.js` scoped to `/app/` precaches the build (`cache: 'reload'`), registered with `updateViaCache: 'none'`; `serve.py` serves `/app/sw.js` with `Cache-Control: no-cache`, `econumo-reset.html` at `/.well-known/econumo-reset.html` (outside the worker's scope, `no-store`) and every `/app/*` path with the page. It saves its one list with a schema number and withdraws on a confirmed loss. `local-testing.md` gains an offline pass (open twice, go offline, reload) and a reset pass (Reset app, then the reset page leaves no worker). The review checklist gains: no token in `save`, a schema number, only confirmed data saved, `save(null)` on a confirmed loss, every write control disabled and no network call with `online: false`, a session start abandoned on `online: false`.
- [ ] **Step 2: Check** that the copied files equal `docs/apps/` (`sha256sum`); the starter opens offline in a local Econumo and passes the reset pass. **Commit**, push, draft PR; merge after Econumo's.

### Task 14: `econumo-apps`: the package and Checklists

In `econumo-apps`, feature branch, synced from Econumo's merge commit.

**Files:** `packages/econumo-app/upstream/*` (sync, `SHA256SUMS`), `packages/econumo-app/src/{session,connection,api,worker,bootstrap,testing}.ts`, `apps/checklists/web/src/api/checklists.ts`, `apps/checklists/web/src/features/checklist/{queue.ts,dialogs.tsx}`, `apps/checklists/web/src/pages/NewChecklistDialog.tsx`, new `apps/checklists/web/src/features/saved/{savedCopy.ts,savedCopy.test.ts}`, `apps/checklists/web/src/app/{mount.tsx,ChecklistsLayout.tsx}`, `apps/checklists/web/src/pages/{ChecklistsPage,TodayPage}.tsx`, `features/checklist/ChecklistPage.tsx`, `.claude/skills/{offline-econumo-app,style-econumo-app}`, `docs/architecture.md`, `docs/adding-an-app.md`

**Interfaces:**
- Consumes: Econumo's `docs/apps/econumo-app.js` (Task 1).
- Produces (package): `Econumo.offline(): boolean`, `Econumo.onOffline(fn: (offline: boolean) => void): () => void`, `Econumo.save(data: string | null): boolean`; `AppSession.renew()` rejects `Error('offline')` while offline; `SESSION_START_TIMEOUT_MS = 15_000`. Checklists: `savedCopy.ts` exports `SAVED_SCHEMA = 1`, `SAVED_BUDGET_BYTES = 900_000`, `readSavedCopy(saved: EconumoInit['saved']): SavedCopy | null`, `recordListAnswer(answer)`, `recordChecklistAnswer(id, answer, requestedAt)`, `dropChecklist(id: string)` (drops every copy, then `save(null)`), `removedSince(id: string, requestedAt: number): boolean`.

Checklists has no catalogues: new strings are inline English, as the app does today.

- [ ] **Step 1: The package.** `init.online` and the `online` message drive one `offline` state. While offline the shared transport refuses every request to the app's API (also with a token in hand); `renew()` rejects `Error('offline')` without retrying. The session start has a 15 s deadline over the fetch and the body: on timeout the pending start is cleared and a late success ignored; `online: false` abandons a start in flight; `online: true` starts a new one. After every await, `authedFetch` retries, the queue's `flush()`, session queries and worker registration, check and `update()` recheck `offline` (all of them only on online opens). `src/testing.ts`: the fake shell's `init` gains `online` and `saved`, and answers `authorize` with `error: 'offline'` while offline. Tests with the real upstream client: `a rapid offline/online sends a new challenge`; `no request while offline, also with a token`; `a hung session-start body times out at 15 s and the next start works`; `a drop during worker registration skips the check and update()`.
- [ ] **Step 2: The saved copy** (`savedCopy.ts`). One string `{v: 1, list: {at, data}, checklists: {[id]: {at, openedAt, revision, data}}}`. Fed by confirmed server answers only, before they are merged into any cache: the list answer, each checklist answer, each confirmed write in `queue.ts`, and the raw answers of create (`NewChecklistDialog.tsx`), rename and membership changes (`dialogs.tsx`) and list reorder (`moveChecklist`). Order as `newer()`/`keepNewer()`: an older revision never replaces a saved one; `unchanged` renews only the matching revision. A missing part or one of another revision is fetched in full. Most recently opened first until 900 000 UTF-8 bytes; parts over 30 days dropped. Only a checklist-level absence (the list omits it, a 404 on the checklist, a confirmed leave or delete) removes its part: `dropChecklist` clears the saved string, the detail and list caches, the agenda, `TodayPage`'s `kept` rows and `sheetItem`, then sends `save(null)` at once; every response (queue `run()` after its await, detail, agenda) is checked with `removedSince` before it touches any cache. `frame.save` after each change. Tests: `a confirmed tick followed only by unchanged polls is in the string`; `a queued, unanswered write is not`; `an older revision does not replace a newer one`; `unchanged for another revision renews nothing`; `a part over 30 days is dropped`; `the budget counts UTF-8 bytes and keeps the most recently opened`; `create, rename, members and reorder answers reach the string`; `removal then a late detail answer, a late agenda answer and a successful queued write do not bring it back, and Today no longer shows its kept item`; `an item 404 removes nothing`; `a string with another schema number is not used`.
- [ ] **Step 3: Opening with `saved`.** Both modes render the list and saved checklists from `saved` before sign-in finishes; online, fresh answers replace them. Offline: a checklist not saved shows "Open this list online first"; contents older than their list entry show "Changed since. Go online to update"; another schema shows "Open this app online once to update its saved data" (with `ready` sent); Today shows "Available online" (Decision 10); every write control is disabled; no request from mount (the timezone post), the layout's queries, polling, focus or pointer-down prefetch. The in-memory write queue of a frame mounted online pauses offline and resumes in order on `online: true`. Tests: `zero API calls through mount, navigation, polling and focus offline, also after a drop with a token in hand`; `a delayed online sign-in shows the saved list first`; `the queue resumes in order after online true`.
- [ ] **Step 4: Run** in `packages/econumo-app` `pnpm test && pnpm lint && pnpm typecheck` and in `apps/checklists/web` `pnpm test && pnpm lint && pnpm build`; skills `offline-econumo-app` (the saved copy rules) and `style-econumo-app` (disabled controls, the saved-data notices), `docs/architecture.md`, `docs/adding-an-app.md` (saving and `online: false` for a new app). **Commit**, push, `agent-review`, draft PR.

### Task 15: `econumo-apps` CI: the real shell in a browser

**Files:** `packages/saved-data-e2e` (new, beside `code-cache-e2e`), `pnpm-lock.yaml`, `.github/workflows/saved-data-e2e.yml`, `.claude/skills/run-app-in-local-econumo/SKILL.md`

- [ ] **Step 1: The job** builds Econumo from an input ref (default `main`) and Checklists from the branch, starts both, and runs Playwright with a persistent profile (`launchPersistentContext`) against the real shell. Cases: open twice online, then a fresh navigation offline → readable with the line; browser closed and reopened offline → readable; Econumo's list and the app's API hanging (routes that never answer) with the browser online → opens after about 4 s; a late list answer that withdrew the approval → frame gone and the record unusable; sign out, also with `logout-user` held and the tab closed during it → no `econumo-app-stop:` key and no usable record (IndexedDB `econumo-apps` read directly), then sign in as a second user, go offline → the app page shows the notice; a second tab of the same app posts a valid save with distinct data (asserted from the app side) and, after waiting past the 1 s coalescing, IndexedDB still holds the first tab's data; back online → a tick goes through; Reset app → record gone, a second tab keeps working.
- [ ] **Step 2: Commit** the package, the workflow and the updated `pnpm-lock.yaml`, push the branch, and run the job in CI → green. The same script runs by hand from the skill. Safari, Firefox and the installed iPhone app stay manual (📱 in the regression plan).
- [ ] **Step 3:** Mark the PR ready once CI is green. Merge right after Econumo's and the skill's.

## Review round 1

Codex's 19 findings (2026-12-16) were all taken; the plan above carries each fix. Nothing was rejected. Notes:

- D1 is now in the spec (lines 342-344, 633); the alternate token-first flow is gone.
- D4: canonical ordering added; the fields live in `ListStart.prev`.
- D10 (now 11): immediate invalidation and later erasure are told apart.
- Multi-tab races stay accepted (Known limits); none of the fixes adds cross-tab coordination.

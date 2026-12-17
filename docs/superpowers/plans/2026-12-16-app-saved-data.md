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

1. **Account deletion** (spec lines 342-344, 633): every stop key is removed synchronously before `schedule-user-deletion`; the token goes after the answer as today. A 400 restarts the deletion steps, a 429 keeps the current step, and only the app's own immediate-deletion failure envelope (`isAppServerError`, a 500 of an immediate deletion) keeps the step; all three stay signed in.
2. **`offline` is already on the list.** `AppView.Offline` / `AppDto.offline` shipped in #635; Task 2 adds only `approval`.
3. **A frame and its own moves.** "A frame that received `saved`" (spec line 253) means a non-null `saved`: an empty-approval frame (Cut 3) gets `saved: null`, never saves a string, and is not removed when its own first code materializes the approval. A `save(null)` first registers the frame's exemption with a pre-generated replacement id, then removes the stop key synchronously (listeners fire now, and see the exemption), then writes that id with the same authority fields under the authority lock, only while the key is still absent. The frame is exempt while the key is absent or holds that id (spec line 255, "no other write came between"); its pin is unchanged and it never saves a string again.
4. **The stop key stores its authority as plain fields** (replaces the spec's `grant` and `access` hashes; Task 12 updates spec lines 207-212): `{id, approval, origin, permissions, granted, offline, allowed, revoked}`, `permissions` and `granted` sorted. They are not secrets (the same data as the app list) and sign-out removes them. `grantOf(v)` and `accessOf(v)` are synchronous projections for comparisons, and a loss (a permission or grant gone, an approval or origin changed, `offline` off, revoked) is classified against the key itself, also after a restart without a live list.
5. **"After a sign-in"** (spec line 159) is every `setToken` call: an additive listener list in `web/src/lib/storage.ts` (`onSignedIn`, beside the app lock's single `setSignInListener`) hashes the new token and erases rows of other sessions; also at start and before each write.
6. **The list answer the shell trusts** is metadata attached to the exact array the query function returned (`WeakMap<AppDto[], ListAnswer>`); the apps query runs with `structuralSharing: false`, so the cache holds that very array. A `ListAnswer` holds the entries the server sent (frozen), the session hash and drop serial taken at that fetch's start, its `ListStart`, and the per-app results of `applyAnswer` once they are complete. A cancelled fetch's array never reaches the cache, so it cannot lend its metadata to another; `setQueryData` makes a new array without metadata. Delivery, reconnect, saving and `confirmedAt` read only an app whose result in the cached array's `ListAnswer` is applicable and whose fetch started after the latest drop.
7. **Persisted lists carry a session stamp tied to the data**: when a snapshot is queued, `listSessionOf(data)` reads the cached array's `ListAnswer`, or, for a restored array, the stamp registered on it at hydration (`WeakMap<AppDto[], string>`, session-only). It goes through both writes (the `localStorage` snapshot and `putSnapshot`); every restore path filters the apps entry after choosing its snapshot and registers the stamp on the hydrated array, so restore, an unrelated persist and restore again keep the list. A restored list fills the launcher and authorizes nothing. `ListStart` (it holds the token) is never serialized.
8. **Revoking a client that is not an embedded app** answers `appId: ""`, `approval: ""`.
9. **Browser tests with saved data run in `econumo-apps` CI** (amendment, Testing), against Econumo built from a given ref with a persistent profile (Task 15).
10. **Checklists' Today page and agenda are not saved**: offline, Today shows "Available online" and the list page leaves out what needs the agenda.
11. **Withdrawal by the operator**: `offline: false` and `app:update <id> --refresh` make every record unusable at the next list answer on each device (a stop-key move, at once); the bytes are erased later (at start, before a write, after a sign-in). No CLI.
12. **One recovery schedule.** While an app view is offline or stalled (`recoveryActive()`), the apps query's own retry and 60 s polling are off and recovery refetches at 5, 10, 20, then every 60 s with `cancelRefetch: false`, so it never cancels an attempt still inside its 15 s; otherwise `appsRetry` (finite, shared with notifications) and polling run as today. The view stays offline through HTTP errors until an applicable success. Every invalidation an app or Connected apps mutation awaits is bounded at 15 s (`INVALIDATION_WAIT_MS`), so a hanging server cannot leave a mutation pending.
13. **Reconnect identity leaves out `page`**: `appFrameKey()` and `liveBinding()` compare authority fields, not the manifest's `page`; a page change applies on the next open instead of replacing the running frame.

## Global Constraints

- Go is `/usr/local/go/bin/go`; prefix commands with `GOTOOLCHAIN=go1.27.1` if the module asks for it. Web commands run in `web/`; Go commands (i18n checks included) from the repository root.
- No new route, so no `middleware.AppAccessRoutes` entry and no audit subject or verb. Goldens: `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/` (covers every endpoint answering `AppView`); Swagger: `make swagger`. Never hand-edit a golden.
- `init` gains `online: boolean` (absent reads `true`) and `saved: { data: string, savedAt: string } | null` (`savedAt` RFC 3339 UTC). This shell always sends `saved` (also as `null`, also for an app with `offline: false`, so it may withdraw); it is non-null only when the live entry says `offline: true` and a usable record matches.
- Shell to app: `{econumo: 1, type: "online", online: boolean}` after `init`, on a change. `authorize` while offline: `{econumo: 1, type: "code", codeChallenge, error: "offline"}` at once.
- App to shell: `{econumo: 1, type: "save", data: string | null}`; a string only up to 1 MB of UTF-8 (`1_048_576` bytes).
- Dials (shell constants): 7 days from `confirmedAt` (not in the future); 30 days from `savedAt`; 4 s list wait before opening offline; 15 s per list attempt; offline recovery refetches at 5, 10, 20, then every 60 s; 15 s per `issue-app-code`; the reference client waits 20 s for a code, one attempt; the package's session start 15 s; 1.5 s for every IndexedDB read the opening waits for, every lock decision and a reset's row deletion; the code-reset lock wait stays 15 s; 5 s for the logout request (the whole sign-out ends within 10 s: push 3 s, logout 5 s, local push 1 s, local clean-up bounds); 1 MB per app, 10 MB in all, least recently saved goes first; 1 string save a second per app, last wins, `null` never coalesced; `ready` 10 s, first `ready` 20 s (existing).
- `localStorage`: `econumo-app-stop:<appId>` = JSON `{id, approval, origin, permissions, granted, offline, allowed, revoked}` (Decision 4), `econumo-app-repair:<appId>` = a random string. Both are replaced whole, never written back to an older value, never allowlisted in `web/src/lib/signOutStorage.ts` (a sign-out clears them; the kept prefix `econumo-app-reset` matches neither). A missing or unreadable key matches nothing.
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
- Modify: `web/src/api/client.ts` (request interceptor, `expireSession`, `finishDeletionCleanup`, `resumeDeletionCleanup`, `signOutDevicePush`), `web/src/api/user.ts` (`logout`), `web/src/api/notification.ts` (new `removeChannelDeviceRetired`), `web/src/features/notifications/push/operations.ts` (`signOutPush`, `signOutPushLocal`), `web/src/lib/metrics.ts` (`trackEvent` option), `web/src/features/auth/localSignOut.ts`, `web/src/features/auth/LogoutPage.tsx`, `web/src/features/settings/DeleteDataPage.tsx`, `web/src/lib/analytics.ts` (`resetAnalyticsIdentity` guard), the destructive steps `clearTransactions` (`web/src/lib/transactionStore.ts`), `clearPendingWrites` and the SimpleFIN `forgetKey` (each takes a `stillRetired` predicate rechecked after its database opens), `docs/regression-test-plan.md` (section 2, Logout; section 12, data deletion)
- Test: `localSignOut.test.ts`, `LogoutPage.test.tsx` (update its ordering assertions), `web/src/api/client.test.ts`, `DeleteDataPage.test.tsx`, `signOutStorage.test.ts`, `web/src/features/notifications/push/operations.test.ts` (the `signOutPush` cases near lines 852-1045 take a `RetiredSession` with `base`)

**Interfaces:**
- Produces:
  - `appKeys.ts`: `STOP_KEY_PREFIX = 'econumo-app-stop:'`, `REPAIR_KEY_PREFIX = 'econumo-app-repair:'`, `removeAllStopKeys(): void` (synchronous, never throws).
  - `retiredSession.ts`: `interface RetiredSession { token: string; userId: string | null; base: string }`; `retireSession(): RetiredSession | null` — captures token, user (`getSessionUserId()`, else the cached user's id) and `backendHost()`, then `removeAllStopKeys()`, then `removeToken()`, synchronously; `null` when no token (stop keys still removed). `noNewSession(): boolean` — `getToken() === null`.
  - `AxiosRequestConfig.retired?: { token: string; base: string; push: boolean }`: the interceptor sends `Bearer <token>` and never reads `getToken()`; it cancels unless the URL's origin is `new URL(base).origin` and, with `push`, also the page's origin; the desktop-shell rule runs first; its 401 is owned. The existing `pushToken` path and `removeChannelDevice(auth, body)` stay unchanged for `PushRow.tsx` and `operations.ts:404`.
  - `removeChannelDeviceRetired(retired: RetiredSession, deviceId: Id): Promise<void>`; `logout(retired: RetiredSession): Promise<LogoutResultDto>` posts to `${retired.base}/api/v1/user/logout-user` with `timeout: LOGOUT_TIMEOUT_MS = 5_000`; `signOutPush(retired: RetiredSession & { userId: string }, boundMs?): Promise<string[]>` (its steps after each await, `forgetPushState` and unsubscribe included, run only while `noNewSession()`); push is skipped when there is no retired session or no user.
  - `trackEvent(metric, props?, opts?: { asSession?: RetiredSession })`: with `asSession`, the `hasToken()` gate reads the captured session; consent and build checks stay. `USER_LOGOUT` is tracked synchronously right after `retireSession()`, before any await, while the analytics identity is still the outgoing user's.
  - `resetAnalyticsIdentity(opts?: { onlyIf?: () => boolean })`: `forgetAuthMethods()` runs only while `onlyIf()` holds.
  - `signOutLocally(opts?: { keepPendingWrites?: boolean; keepAppLock?: boolean; retired?: RetiredSession | null })`: retires the session itself when `retired` is `undefined`; resets analytics when a session was retired; every storage step after retirement (app lock config, `clearSignedOutStorage`, `clearPersistedQueryCache`, `clearPendingWrites`, drafts, the auth methods) runs only while `noNewSession()`, checked again at the destructive operation itself after any database open (`stillRetired` predicate); in-memory steps (`endAppsSession`, `endAuditSession`) always run.

- [ ] **Step 1: Write the failing tests**:
  - `signOutStorage.test.ts`: `clears stop and repair keys`: `econumo-app-stop:a`, `econumo-app-repair:a` gone; `econumo-app-reset:https://x`, `econumo-app-reset-done:https://x` kept.
  - `LogoutPage.test.tsx` (real push operations, msw): `retires the session before any request`: when `remove-channel-device` and `logout-user` are sent, `localStorage` has no `token` and no `econumo-app-stop:` key, and both carry `Bearer <old token>` to the captured base; `a logout request that never answers ends on the login page after 5 s`; `server address changed meanwhile`: requests still go to the captured base; `a sign-in in another tab during the logout request`: the new `token`, its query cache, its transactions and pending writes (sign-in lands while their database opens), its push state, its auth methods and its app lock config survive; `no token at sign-out` (`retireSession()` null): local clean-up runs, no push, no logout request; `a session with no user id`: push skipped, logout sent; `USER_LOGOUT is captured` (the analytics sink receives it with the outgoing identity) and analytics is reset after it.
  - `client.test.ts`: `retired requests ignore the current token`; `retired push request to another origin is cancelled`; `a 401 on a retired request ends nothing`; `expireSession removes every stop key before the token`; `PushRow's removeChannelDevice still needs the current session`.
  - `localSignOut.test.ts`: `retires when called with a token` (stop keys, then token); `leaves a new session alone` (a token stored between retirement and the awaits: no storage step runs).
  - `DeleteDataPage.test.tsx`: `stop keys go before the schedule request` (none left when sent; the token still there); `a 400 restarts the steps signed in`; `a 429 keeps the step and the session`; `success signs out`; `finishDeletionCleanup, resumeDeletionCleanup and the direct success path (DeleteDataPage.tsx:333) retire first and pass the captured user to signOutDevicePush` (a null user skips push).
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/lib/signOutStorage.test.ts src/features/auth src/api/client.test.ts src/features/settings/DeleteDataPage.test.tsx src/features/notifications` → FAIL.
- [ ] **Step 3: Implement.** LogoutPage, one synchronous block: `const retired = retireSession()`, then `trackEvent(USER_LOGOUT, undefined, { asSession: retired })` when `retired` is not null; then (with `retired` and its `userId`) `signOutPush`, (with `retired`) `logout`, then `signOutLocally({ ...opts, retired })`, `signOutPushLocal(userId, hashes)` only while `noNewSession()`; without a token today's tokenless path. The redirect rules stay. `expireSession`: `retireSession()` replaces `removeToken()`. DeleteDataPage: `removeAllStopKeys()` right before `scheduleDeletion.mutateAsync`.
- [ ] **Step 4: Run** the same command and `pnpm tsc -b` → PASS.
- [ ] **Step 5: Regression plan.** Section 2, Logout: "with `logout-user` blocked in devtools, Log out still lands on the login page within 10 s; while it is pending, localStorage holds no `token` and no `econumo-app-stop:` key; after it, no `econumo-app-repair:` key either". Section 12, deletion: "while `schedule-user-deletion` is pending no `econumo-app-stop:` key is left; a wrong code restarts the steps signed in; a 429 keeps the step". **Commit** `fix(auth): Retire the session before the sign-out requests`.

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
export function hashToken(token: string): Promise<string | null>   // SHA-256 hex; null without crypto.subtle (an insecure context): the store is off for the tab, online opening unaffected
export function sessionHashNow(): string | null                    // sync: known hash of getToken(), compared by token string first
export function ensureSessionHash(): Promise<string | null>
export function onNewSessionHash(fn: (hash: string) => void): () => void  // fires once per token string; hashing starts from onSignedIn, at start and on a token storage event
// webLocks.ts
export const LOCK_DECISION_MS = 1_500
export interface HeldLock { release(): void }
export function holdLockIfAvailable(name: string): Promise<HeldLock | null>  // decided in the callback; rejection, 1.5 s without a callback, or no navigator.locks → null (a late grant is released at once)
export function runUnderLock<T>(name: string, fn: () => T): Promise<{ ran: true; value: T } | { ran: false }>  // waits 1.5 s, a late callback does nothing
// appKeys.ts (adds)
export interface AuthorityFields { approval: string; origin: string; permissions: AppPermission[]; granted: AppPermission[]; offline: boolean; allowed: boolean; revoked: boolean }  // sorted sets (Decision 4)
export interface StopValue extends AuthorityFields { id: string }
export interface AuthorityEntry { origin: string; approval: string; permissions: AppPermission[]; granted: AppPermission[]; offline: boolean; installed: boolean; approved: boolean; allowed: boolean }
export function authorityOf(e: AuthorityEntry): AuthorityFields     // revoked unless installed, approved, allowed
export function grantOf(f: AuthorityFields): string                 // synchronous comparison projection
export function accessOf(f: Pick<AuthorityFields, 'approval' | 'origin' | 'revoked'>): string
export type AuthorityChange = 'same' | 'loss' | 'gain'              // loss: revoked, approval or origin changed, offline off, a permission or grant gone; gain: only additions
export function classify(key: AuthorityFields, next: AuthorityFields): AuthorityChange
export function readStop(appId: string): StopValue | null
export function readRepair(appId: string): string | null
export function removeStop(appId: string): void                           // sync, no lock
export function removeStopsWhere(pred: (appId: string, v: StopValue) => boolean): void
export type WriteResult = { result: 'written'; stop: StopValue } | { result: 'changed' | 'unavailable' }  // changed: the key no longer held `replaces`; unavailable: lock late, storage failed (key removed, store off)
export function writeAuthority(appId: string, replaces: StopValue | 'absent', next: AuthorityFields, id?: string): Promise<WriteResult>  // under econumo-app-authority:<appId>
export function materializeStop(appId: string, approval: string, expected: AuthorityFields): Promise<WriteResult>  // only while the key holds approval '' with every other field equal to expected
export function withdrawStop(appId: string, frameId: string): Promise<WriteResult>  // Decision 3: exemption with a pre-generated id, then removeStop, then writeAuthority(appId, 'absent', same fields, id)
export function exemptFrame(appId: string): string | null                 // the frame exempt from the current move: key absent or holding its replacement id
export function ensureAppKeys(appId: string, from: AuthorityFields): Promise<{ stop: StopValue; repair: string } | null>
export function moveRepair(appId: string): boolean
export function moveAllRepairKeys(): void                                  // every econumo-app-repair: key present
export function savedStoreOff(): boolean
export function turnSavedStoreOff(): void
export function onAppKeysChanged(fn: (appId: string | null, kind: 'stop' | 'repair') => void): () => void  // this tab's writes and `storage` events
```

- [ ] **Step 1: Write the failing tests** (fake `navigator.locks` as in `codeReset.test.ts`):
  - `sessionHash.test.ts`: `hash is known only for the token it was computed for`; `onNewSessionHash fires once per token, also for a same-tab setToken (password and OAuth sign-in both go through setToken)`.
  - `webLocks.test.ts`: `ifAvailable decides in the callback`; `no callback in 1.5 s → null and a late grant is released`; `rejection → null`; `no navigator.locks → null`; `runUnderLock gives up after 1.5 s`.
  - `appKeys.test.ts`: `writeAuthority replaces only the value it names` (`'changed'` otherwise, `'unavailable'` on a late lock); `a new id on every write`; `removeStop is synchronous and needs no lock`; `withdrawStop: listeners fired by the removal already see exemptFrame(appId) === frameId; another write first → key left absent, exemption ends with that write`; `materializeStop moves '' only with every other field as expected`; `classify: after a restart (fields from the stored key only) a dropped notifications grant under the same approval is a loss, an added one a gain, an equal one same`; `a throwing setItem removes the key and turns the store off` (also from `ensureAppKeys`, Review Focus 1); `no Web Locks: ensureAppKeys → null, store off, removeStop still works` (Review Focus 2); `unreadable JSON reads as null`; `onAppKeysChanged fires for this tab's writes and for storage events of both prefixes`; `authorityOf sorts permissions; uninstalled, unapproved or not allowed → revoked; another granted set changes grantOf but not accessOf`; `hashToken without crypto.subtle → null, store off`.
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
export function putRecord(next: SavedRecord, stillMay: () => boolean): Promise<'stored' | 'refused' | Unavailable>  // eraseUnusable first; stillMay (keys current and the writer's live predicate, Task 9) runs synchronously inside the transaction just before put
export function deleteRecordIf(key: RecordKey, pred: (row: SavedRecord) => boolean): Promise<void>
export function markSuspect(key: RecordKey, observedSavedAt: number, stillCurrent: () => boolean): Promise<boolean>  // same savedAt → moveRepair, then mark, one transaction, bounded 1.5 s
export function deleteAppRows(appId: string | null): Promise<boolean>  // a reset; null = every app; false when not committed in 1.5 s
export function eraseUnusable(ctx: { userId: string | null; sessionHash: string | null; now: number }): Promise<void>  // other user or session, a key not current (rechecked per row inside the transaction), expired, oversize; never called with an unknown hash while a token exists
export function renewConfirmedAt(rows: Array<{ key: RecordKey; approval: string }>, at: number): Promise<void>  // per row inside one transaction: only a current, within-age row of this session and approval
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
  - `savedStore.test.ts`: `putRecord refuses when stillCurrent turns false`; `putRecord erases every unusable row first`; `deleteRecordIf checks the row inside its transaction`; `readRecord deletes a row past 7 days without confirmation or 30 days since the save`; `renewConfirmedAt does not revive an expired, foreign-session or other-approval row`; `eraseUnusable deletes only unusable, expired or oversize rows`; `total over 10 MB drops the least recently saved app`; `markSuspect leaves a newer row alone and moves the repair key only with the mark`; `deleteAppRows reports false on a stalled transaction`; `reads give up after 1.5 s with 'unavailable'`; `an IndexedDB error turns the store off`; `opening uses database econumo-apps, never econumo`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/savedStore.test.ts src/features/apps/savedEligibility.test.ts` → FAIL.
- [ ] **Step 3: Implement** with raw IndexedDB as `web/src/lib/db.ts` does (no new dependency), one connection, `onversionchange` closes it. Size is UTF-8 bytes of `data`.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): A saved data store with the launcher entry`.

### Task 6: The app list: answers, stamp, kept list, attempts and drops

**Files:**
- Create: `web/src/features/apps/connectivity.ts`, `web/src/features/apps/listAnswer.ts`, tests beside them
- Modify: `web/src/features/apps/queries.ts` (`fetchAppsForSession`, `appListOptions`: `structuralSharing: false`, `retry` and `refetchInterval` off while `recoveryActive()`, `invalidateAppsAndNotices` bounded), `web/src/features/authserver/queries.ts` (bounded invalidations), `web/src/features/apps/answers.ts`, `web/src/features/apps/persist.ts`, `web/src/lib/queryPersist.ts` (`queueSession`, `fencedForWrite`, every restore return path of `withTransactionRestore`), `web/src/api/apps.ts` (`getAppList(opts: { timeout: number; signal: AbortSignal })`, every caller)
- Test: `queries.test.tsx` (msw, unmocked), `persist.test.ts`, `web/src/lib/queryPersist.test.ts` (seed the cases near lines 459 and 687 with stamped data), `web/src/api/apps.test.ts` (the `getAppList()` call near line 83), `SidebarApps.test.tsx`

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
export function recoveryActive(): boolean
export function useListRecovery(active: boolean): void       // Decision 12: refetchQueries(apps, { cancelRefetch: false }) on LIST_RECOVERY_DELAYS_MS while active
export const INVALIDATION_WAIT_MS = 15_000
export function boundedInvalidate(client: QueryClient, filters: InvalidateQueryFilters): Promise<void>  // resolves at the latest after 15 s
// listAnswer.ts
export interface ListStart { token: string; dropSerial: number; keys: Map<string, { stop: StopValue | null; repair: string | null }> }
export type AppAnswerResult = 'applicable' | 'refetch'                      // per app, from Task 7's applyAnswer
export interface ListAnswer { session: string; start: ListStart; entries: ReadonlyMap<string, AppDto>; results: ReadonlyMap<string, AppAnswerResult> | null }  // null until applyAnswer completed
export function startListRequest(): ListStart
export function attachAnswer(list: AppDto[], answer: ListAnswer): void      // on the exact array the query function returns (Decision 6)
export function answerOf(list: AppDto[] | undefined): ListAnswer | null
export function appliedListAnswer(client: QueryClient): ListAnswer | null   // answerOf(the cached array) after a non-manual success; never from setQueryData or a restored list
export function applicableEntry(a: ListAnswer, appId: string): AppDto | null  // results complete, 'applicable', started after the latest drop
export function registerRestoredStamp(list: AppDto[], session: string): void
export function listSessionOf(list: AppDto[] | undefined): string | null     // answer's session or restored stamp (Decision 7)
```

- [ ] **Step 1: Write the failing tests**:
  - `connectivity.test.ts`: `an attempt with no response at 15 s is aborted and counts as a drop`; `an HTTP error is a response`; `useListStalled after 4 s without a response; a 500 then a hanging attempt is not stalled until 4 s after it started`; `onlineManager offline moves dropSerial`; `useListRecovery refetches at 5, 10, 20, then every 60 s while active and stops when inactive`; `recovery never cancels an attempt inside its 15 s, with and without cached data` (request start times asserted); `while recovery is active the query's retries and 60 s polling do not run`.
  - `queries.test.tsx` (msw): `appsRetry stays finite` (the existing "ends in an error after two retries" still passes); `a pending install, uninstall and revoke awaiting their invalidations settle within 15 s while the server hangs` (abort-aware handler; apps, notifications and connected apps); `a received answer is processed even when the query is cancelled` (the transport has its own `AbortController` for the 15 s limit, not the query's signal).
  - `listAnswer.test.ts` (a real `QueryClient`, two different answers): `the applied answer follows the second fetch` (its entries, session and start); `overlapping fetches: a cancelled fetch completing before or after the successful one, with identical or different contents, never lends its metadata`; `setQueryData changes neither the answer nor its entries`; `token replaced while the request runs → SessionChangedError, no answer`; `an answer started before a drop is not after the latest drop`.
  - `persist.test.ts` / `queryPersist.test.ts`: `stored apps entry carries econumoSession captured at enqueue and no launcherText, in both the localStorage snapshot and putSnapshot`; `restore drops an apps entry whose stamp is missing or another session's, after choosing between the two stores`; `a restored list never yields appliedListAnswer`; `restore, an unrelated cache update persists, restore again: the launcher list survives`; `no ListStart token in either store`; `a successful list, then a poll failing while retried and failing for good: both snapshots hold the list, no Authorization header, no error`; `restored in a new client the launcher shows the app`; `hasNotifications stays false`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/connectivity.test.ts src/features/apps/listAnswer.test.ts src/features/apps/queries.test.tsx src/features/apps/persist.test.ts src/lib/queryPersist.test.ts src/features/apps/SidebarApps.test.tsx` → FAIL.
- [ ] **Step 3: Implement.** `isHeldBridgeList` becomes `isHeldList` for the bridge list and `queryKeys.apps`. `queueSession` also records `listSessionOf(the cached apps array)`; `fencedForWrite` writes it as `econumoSession`; every restore path filters, then `registerRestoredStamp` on the hydrated array.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): Trusted list answers and a kept list`.

### Task 7: Authority changes and the deletion table

**Files:**
- Create: `web/src/features/apps/authority.ts`, `authority.test.ts`
- Modify: `queries.ts` (`fetchAppsForSession`, `useAppMutation` passes the started session to `onSuccess`, every app mutation's `onSuccess`, `useAppUninstall`), `answers.ts`, `session.ts` (`installAppsSessionListener`), `launcherStore.ts` (overrides bound to a stop id), `AppFrameHost.tsx` (`onLauncher` passes the frame's pinned stop id), `SidebarApps.tsx` (listed text only from an applicable answer), `web/src/features/authserver/queries.ts` (`useRevokeConnectedApp`), `web/src/main.tsx`
- Test: `authority.test.ts`, `queries.test.tsx`, `session.test.ts`, `launcherStore.test.ts`, the Connected apps test

**Interfaces:**
- Consumes: Tasks 2, 4, 5, 6.
- Produces:

```ts
export function applyLosses(list: AppDto[], start: ListStart): void              // any HTTP answer, applied or not; for each app whose classify(key, entry) is 'loss' (same session, key unchanged since start): removeStop now, then writeAuthority(appId, 'absent', the revoked or reduced fields)
export function applyAnswer(answer: ListAnswer): Promise<ReadonlyMap<string, AppAnswerResult>>  // applied answers only; per app: 'same' → applicable; 'loss' → as applyLosses, applicable once written; 'gain' → writeAuthority(appId, start stop, fields): 'written' → applicable, 'changed' | 'unavailable' or keys moved since start → 'refetch'. Sets answer.results when every app is done; any 'refetch' refetches the list once
export function applyEntryAnswer(entry: AppDto, started: AppSession): Promise<void>  // permission, approval, manifest mutations: the same per-app rule
export function applyRemoval(removed: AppRemovalDto, origin: string | null, started: AppSession): void  // origin captured before the mutation; null when unknown
export function applyRefusal(appId: string, refusal: AppRefusal, ctx: { session: AppSession; access: string }): void
export function materializeApproval(appId: string, approval: string, expected: AuthorityFields): Promise<'moved' | 'already' | 'refused'>  // materializeStop; 'already' when the key holds that approval with the expected fields
export function confirmedAt(appId: string, approval: string): number | null       // latest applicable answer or posted code in which this approval stood
export function renewConfirmations(answer: ListAnswer | { appId: string; approval: string }): Promise<void>  // renewConfirmedAt for every applicable app with an approval, opened or not
export function launcherTextHeld(appId: string): boolean                          // true from a stop move until the next applicable answer
// launcherStore.ts
export function setLauncherOverride(appId: Id, text: string, stopId: string): void  // shown only while readStop(appId)?.id === stopId
```

A **loss** is `classify(key, authorityOf(entry))` returning `'loss'` against the stored key fields (Decision 4): missing, uninstalled, not approved, not allowed here, another approval or origin, `offline` turned off, or a permission or grant gone. An entry equal to the key (an already revoked key included) is `'same'` and moves nothing. Additions are `'gain'` and need an applicable answer.

- [ ] **Step 1: Write the failing tests**, one per row of the spec's deletion table and the stop-key rules, each checking the record is unusable at once and erased later:
  - `losses move the stop key from any received answer`: each loss above → the old key gone at once, then a key with the new (revoked or reduced) fields; the same from an answer the query library cancelled; an addition in a cancelled answer moves nothing; a repeated revoked or unapproved entry moves nothing; evidence for another session does nothing; a revocation before any mount creates a revoked key; `after a restart with no live list, a cancelled answer dropping notifications under the same approval is a loss, one adding it is not`.
  - `applyAnswer reports per app`: keys changed since start → that app `'refetch'`, others applicable; a late authority lock → `'refetch'`; a notification switch with an equal grant → `'same'`; `results` is null until every write finished; `setQueryData` and a restored list change nothing; `confirmedAt` moves only on applicable answers and posted codes.
  - `renewals`: an applicable answer renews `confirmedAt` of every current record with that approval, also of an app not opened in this tab; an expired or foreign row is not renewed.
  - `refusals`: `not_approved`, `manifest_changed`, `not_found`, `not_installed`, `not_for_server` → that app's key removed when `ctx.session` is current and `ctx.access` is the key's; `disabled` → every stop key removed.
  - `removals`: uninstall and revoke success remove the key only while its `access` is `accessOf(approval, origin)`; unknown origin → removed (fails closed); `appId: ""` → nothing; another session → nothing.
  - `materializeApproval moves "" to the approval once, only with the expected fields` (already written by another tab → `'already'`; another grant meanwhile → `'refused'`).
  - `a stop move clears the launcher text` until the next applicable answer; `an override from a frame pinned to an older stop id is not shown`; `listed text comes only from an applicable answer`.
  - `erase at start and after a sign-in`: `main.tsx` starts `eraseUnusable` once the session hash is known (signed out: everything), before the router, never blocking it more than 1.5 s, and never with an unknown hash while a token exists; `onNewSessionHash` erases the previous session's rows; a session change in another tab ends the apps session as today; `sign-out during a write`: the put is refused inside its transaction.
  - `an expired session through the real 401 interceptor`: every stop key gone, records unusable.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/features/authserver` → FAIL.
- [ ] **Step 3: Implement.** `applyLosses` runs in the query function on any HTTP answer, before the cache applies it; `applyAnswer` and `renewConfirmations` from `answers.ts` on `success && !manual` of an array carrying a `ListAnswer`. Removals use `removeStop`; writes `writeAuthority`.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): Withdraw saved data with the authority that saved it`.

### Task 8: The controller: async init, `save`, `online`, code attempts

**Files:**
- Modify: `web/src/features/apps/protocol.ts`, `frameController.ts`, `AppFrameHost.tsx` (wires the new deps with stubs: `initPayload` resolves `online` from `useOnline()` and `saved: null`; `onCode` resolves `'post'`; `onSave`, `onWithdraw` no-ops until Task 9)
- Test: `protocol.test.ts`, `frameController.test.ts`

**Interfaces:**
- Consumes: Task 1 (shapes), Task 2 (`IssueAppCodeResultDto.approval`), Task 6 (`dropSerial`).
- Produces:
  - `protocol.ts`: `SAVE_MAX_BYTES = 1_048_576`, `CODE_REQUEST_TIMEOUT_MS = 15_000`; `InitPayload` gains `online: boolean` and `saved: { data: string; savedAt: string } | null`; `ShellMessage` gains `{econumo: 1; type: 'online'; online: boolean}` and `{econumo: 1; type: 'code'; codeChallenge: string; error: 'offline'}`; `AppMessage` gains `{type: 'save'; data: string | null}`.
  - `FrameControllerDeps`: `initPayload(): Promise<InitPayload | 'abort'>` (was synchronous; `'abort'` when an offline frame's eligibility is gone, `deliver` returned `'gone'`); `onInitAborted(): void` (the host removes the frame and shows the forced offline notice); `initStillValid(): boolean` (synchronous final recheck: session, keys, pin, and offline the full offline eligibility of Task 10); `issueCode(req): Promise<IssueAppCodeResultDto>` (the host's wrapper applies refusal evidence itself, Task 9); `onCode(approval: string): Promise<'post' | 'refuse'>`; `codeStillValid(approval: string): boolean` (synchronous, Task 9); `onCodePosted(approval: string): void`; `isOnline(): boolean`; `onSave(data: string): void`; `onWithdraw(): void`; `onDrop(): void`.
  - `FrameController` gains `setOnline(online: boolean): void` and `noteDrop(): void`.

Order of operations:
- **`ready`**: new generation if needed; `await deps.initPayload()`; `'abort'` → `deps.onInitAborted()`, nothing posted. Else recheck generation, window and binding, then `deps.initStillValid()`, then post `init` in the same task (no await between the last check and `postMessage`); mark `initDone`. A failed recheck behaves as `'abort'`. An `authorize` before `initDone` is ignored (the reference client sends none before `init`).
- **`authorize`**: offline → `error: 'offline'` at once. Else a new attempt id, recorded as the outstanding challenge; `issueCode` with a 15 s deadline; on success recheck attempt id, generation, binding and connection serial, then `await deps.onCode(approval)`, recheck the same again plus `deps.codeStillValid(approval)`, then post the code and call `deps.onCodePosted(approval)` in the same task (nothing on `'refuse'` or a failed check). A timed-out or superseded attempt's success is dropped; its refusal still reaches the host wrapper, which applies it independently of the controller.
- **`noteDrop`**: an outstanding challenge is answered with `{type:'code', codeChallenge, error:'offline'}` and cleared (its attempt id is retired, so a late success is dropped); the code-since-drop flag clears.

- [ ] **Step 1: Write the failing tests**:
  - `parseAppMessage`: `save` with a string up to 1 MB of UTF-8 or `null` accepted; over 1 MB, a number, missing `data` → `null`.
  - `init waits for initPayload and is dropped if the generation changed meanwhile`; `initPayload 'abort' → onInitAborted, no init posted`; `initStillValid false at the last moment → no init, onInitAborted`; `authorize before init is ignored`.
  - `a drop with an outstanding authorize posts error offline for that challenge; its late success posts nothing` (the shell message itself, not the reference client's rejection); `codeStillValid false after onCode → nothing posted, onCodePosted not called`.
  - Existing `frameController.test.ts:75-118` (synchronous init) rewritten to await the async `initPayload`.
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
  readonly approval: string              // the pin's, or the first approval materialized for an empty pin; kept for later codes and reconnects
  canSave(): boolean       // mounted; writer lock held; keys current; read finished; no usable row withheld; not emptyApproval;
                           // the live applicable entry after the latest drop has offline: true and equals the pin's authority; a code posted since that drop
  canWithdraw(): 'yes' | 'unavailable' | 'no'  // 'no': another session, or the stop key readable and its access differs from accessOf(pin with this.approval);
                           // 'unavailable': storage or repair key unreadable (removal still allowed, Decision 3)
  save(data: string): void                  // queueSave(pin, launcher, data, () => this.canSave())
  withdraw(): Promise<void>                 // withdrawStop(appId, frameId) (exemption first), deleteRecordIf; never coalesced
  noteCode(approval: string): Promise<'post' | 'refuse'>  // Cut 3; may wait for materializeApproval (≤ 1.5 s)
  codeStillValid(approval: string): boolean // approval === this.approval and grantOf(live applicable entry) equals the key's fields; never the popup's frozen grant
  noteCodePosted(approval: string): void    // the only place the code-since-drop flag is set
  noteAnswer(answer: ListAnswer): void
  noteDrop(): void
  dispose(): void                        // cancels the queued write, releases the save lock
}
export function createSavedFrame(pin: FramePin | null, opts: { mode: 'online' | 'offline'; autoReopen: boolean }): SavedFrame  // starts the save-lock request and the row read
// savedWriter.ts
export const SAVE_INTERVAL_MS = 1_000
// stillMay runs inside the put transaction, right before put; false → the write is dropped
export function queueSave(pin: FramePin, launcher: SavedLauncher, data: string, stillMay: () => boolean): void
export function cancelQueuedSave(frameId: string): void
```

`deliver` order: wait for the save-lock decision (≤ 1.5 s), then re-read the row in its own transaction (≤ 1.5 s); build `saved` only if the row carries the pin's identity and keys, passes `recordCurrent` and `withinAge`, and (online) `matchesEntry` of the applicable answer's entry after the latest drop; record it as `delivered`. A changed row during the lock wait is the row checked. The host's `initPayload` awaits `deliver`, maps `'gone'` to `'abort'`, and then rechecks binding before resolving. `AppFrameHostProps` gains `liveApp: AppDto | null` (the unfrozen entry of the applied answer; `null` offline), used by every saved-data check instead of the popup's frozen copy. The host's `issueCode` wrapper calls `applyRefusal` with the session and access captured at request start, before handing the error to the controller.

On `noteCode(approval)`: equal to `this.approval` → `'post'`; an empty pin's first code → `materializeApproval(appId, approval, authorityOf(live applicable entry))`; `'written'` → `this.approval = approval`, `'post'`; `'changed'`/`'unavailable'` → `'refuse'`. Another approval than a non-empty `this.approval` → if the key's access is still the pin's, `removeStop`, then `'refuse'`; the host then removes the frame and refetches the list. The controller calls `codeStillValid` right before posting (a permission switched under the same approval during `onCode` refuses) and `noteCodePosted` after it; authorization is recorded only there.

`AppFrameHost.liveBinding()` and every saved-data check read `liveApp`, never the popup's frozen copy. The host's launcher overrides go through `setLauncherOverride(appId, text, pin.keys.stop.id)` (Task 7), so a frame whose stop moved cannot restore withdrawn text.

- [ ] **Step 1: Write the failing tests** (`fake-indexeddb`, fake locks):
  - `savedFrame.test.ts`: `only the frame that got the save lock saves`; `a frame that missed it never saves, also after the holder closed`; `deliver re-reads after the lock and returns null when the row changed to another identity`; `deliver withholds a suspect row`; `a read that gave up (1.5 s) → null and canSave false` (Review Focus 3); `emptyApproval: saved null, never saves, its first code 'post' and not removed by its own move; another approval than a non-empty pin's → 'refuse' and the stop key removed` (Review Focus 4); `withdraw from a non-writer, after a drop, offline and with keys null`; `the withdrawing frame stays after its own move (also offline): the same-tab removal and replacement notifications fire after the exemption is registered, and the frame keeps its original pin` and `is removed by a later write`; `canWithdraw: unreadable storage or repair key → 'unavailable' and withdrawal proceeds; a readable key with another access → 'no'`; `an empty pin materializes with the live grant; a permission switched off during onCode under the same approval → nothing posted, no code-since-drop`; `the materialized approval is used by the next code and by a reconnecting frame`; `a writer that can no longer save cancels its queued write and releases the lock`; `a moved stop key removes frames with receivedSaved or savedString; others stay`; `a moved repair key ends saving and removes no frame`; `full storage at pin → keys null, frame opens online, saved null, withdraw works` (Review Focus 1); `no Web Locks → canSave false, saved null` (Review Focus 2); `an answer from before the latest drop, or a setQueryData edit, does not enable saving`.
  - `savedWriter.test.ts`: `three saves in 300 ms → one put with the last data`; `rows of another session are erased before the write`; `a drop cancels the queued write`; `a put after a stop move is refused inside the transaction`; `stillMay false inside a delayed transaction (the frame disposed, or a drop, while the transaction waited) → no put`; `a string save from an app whose live entry has offline false is refused`.
  - `AppFrameHost.test.tsx`: `init.saved from a matching record only after an applicable answer since the mount`; `init.saved present as null with no record, and for an app with offline false`; `a refusal for attempt A applies after unmount`; `pagehide hides the frame; pageshow from the back-forward cache or visibilitychange to visible shows it only after session, lock, keys, approval and expiry checks`; `a permission switched off under the open settings popup: the old frame's save is dropped`; `deliver 'gone' offline → initPayload 'abort', frame removed, forced notice shown`; `a launcher override from a frame whose stop moved is ignored`.
  - Existing `AppFrameHost.test.tsx:171-214` (synchronous init) rewritten to await init.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps` → FAIL.
- [ ] **Step 3: Implement.** A new iframe (reset, Try again) gets its own `SavedFrame`.
- [ ] **Step 4: Run** the same command and `pnpm tsc -b` → PASS. **Commit** `feat(apps): One saving frame per app, delivering its saved data`.

### Task 10: Opening offline, the line above the frame, back online, the launcher

**Files:**
- Create: `web/src/features/apps/OfflineSavedLine.tsx`, `web/src/features/apps/useOfflineRecord.ts`
- Modify: `useAppView.ts` (`listStalled`, `useListRecovery`, `appFrameKey` without `page`, Decision 13), `AppViewBody.tsx`, `AppFrameHost.tsx` (`mode`), `useFrameAttempts.ts`, `SidebarApps.tsx`, `web/src/components/OfflineNotice.tsx` (`force?: boolean`, `className` kept), `web/src/lib/metrics.ts`, `locales/*.json`
- Test: `AppFrameHost.test.tsx`, `AppPage.test.tsx`, `SidebarApps.test.tsx`, an msw suite `web/src/features/apps/offlineOpen.test.tsx` (real list fetch, for Review Focus 5), `web/src/lib/offline-notice-coverage.test.ts`

**Interfaces:**
- Consumes: Tasks 5 to 9.
- Produces: `useOfflineRecord(appId: string): { record: SavedRecord | null; loaded: boolean }` (dropped if session or keys changed while read; `loaded` with `null` after 1.5 s); `AppView.listStalled: boolean`, `AppView.liveApp: AppDto | null`; `AppFrameHostProps.mode: 'online' | 'offline'`, `record: SavedRecord | null`; `OfflineNotice({ className?, force? })`; `METRICS.APP_OPEN_OFFLINE = 'appAppOpenOffline'` at the first `ready` of a frame mounted offline; `useOfflineLaunchers(): AppDto[]` (records passing `offlineOpenable` whose app the installed, visible list entries lack).

Copy (`apps.frame`, en): `offlineSaved`: "Offline. Saved {ago}. You can read but not change anything." (single braces, `web/src/app/i18n.ts:32-36`; `ago` from `Intl.RelativeTimeFormat` in the UI language).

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

- [ ] **Step 1: Write the failing tests**, one per row, and: `a list that hangs opens offline after 4 s; the request is aborted at 15 s, never earlier, and the next one starts at the first recovery point after the abort` (request start times asserted, with and without cached data) (msw handler that never answers and honours the abort, Review Focus 5); `a 500 does not open offline before the fallback`; `offline mount after a restart from the record alone`; `app lock on: notice, no frame`; `a restored list marking the app uninstalled does not hide a usable newer record`; `the launcher shows an app from its record when the list lacks it, with no launcher text from a restored list`; `a record read for one identity, then the keys move before it resolves: no saved`; `an online frame going offline expires at offlineEndsAt(delivered)`; `APP_OPEN_OFFLINE once`; `the line renders "Saved 5 minutes ago"` (the interpolated text, not the placeholder); `a page-only change in the answer keeps the reconnecting iframe` (`appFrameKey` and `liveBinding` ignore `page`).
  - Existing `AppPage.test.tsx` updated: `:265` (a list error) and `:286` (a failed first fetch with a cached list) split into an HTTP error (the failed state, as today) and a missing response (offline after 4 s); `:456` (approving opens the app though the refetch after it fails) becomes: the app opens only after an applicable answer shows the approval; a failed refetch leaves the failed state.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/lib/offline-notice-coverage.test.ts` → FAIL.
- [ ] **Step 3: Implement.** One rendering place for the host in `AppViewBody`, so the iframe element survives the switch between modes; the line is a sibling above it. The online mount still needs a list this view fetched.
- [ ] **Step 4: Run** the same command, `pnpm vitest run src/lib` and `pnpm tsc -b` → PASS.
- [ ] **Step 5: Translate** `offlineSaved` in all 11 catalogues, each with `{ago}` in single braces; from the repository root `go test ./internal/test/i18ntest/` → PASS. **Commit** `feat(apps): Open an app offline from its saved record`.

### Task 11: Resets and suspect records

**Files:**
- Modify: `web/src/features/apps/useFrameAttempts.ts` (`startReset`), `AppFrameHost.tsx`, `AppPage.tsx` (the `onReset` fallback without a host), `queries.ts` (`useResetApp`, `oweResetOfListedApps`), `AppSettingsDialog.tsx`, `web/src/features/transactions/useFullReload.ts`, `locales/*.json`
- Test: `AppFrameHost.test.tsx`, `AppSettingsDialog.test.tsx`, `queries.test.tsx`, `useFullReload.test.tsx` (update the existing reset-failure and event tests)

**Interfaces:**
- Consumes: Task 5 (`markSuspect`, `deleteAppRows`), Task 4 (`moveRepair`, `moveAllRepairKeys`), Task 9 (`SavedFrame.observed`, `createSavedFrame(…, { autoReopen })`).

Reset order: `startReset('settings')` (today `useFrameAttempts.ts:148-160` calls `openFrame()` as soon as the code reset is `'done'`) runs the code reset and `deleteAppRows(userId, issuer, appId)` together and calls `openFrame()` only after both settle; the rows not deleted within 1.5 s → `moveRepair(appId)` first, then the reopen, and the result is `'failed'`. The `AppPage.tsx` fallback (no host: `resetAppCode` alone today) runs the same pair through one helper, `resetAppAndRows(app): Promise<ResetResult>` in `queries.ts`, which `useResetApp` also uses; combining only in `useResetApp` would be too late for the host path.

Copy (`apps.app`, en): `resetSavedHint`: "The data this app saved on this device is deleted too."

- [ ] **Step 1: Write the failing tests**:
  - `level 2 marks the observed row suspect` (the row read at mount, or the one delivered; no `ready` in time or `failed` online, from a frame whose session, stop and repair are current) and moves the repair key; `the automatic reopen gets saved null and, with a usable row withheld, never saves`; `the mark is bounded at 1.5 s and the reopen does not wait for it`.
  - `failed offline`: the notice, the observed row suspect, a reset owed for the next online open.
  - `Reset app deletes the app's rows and leaves both keys`; `shows resetSavedHint when a record exists`; `rows not deleted within 1.5 s: the repair key moves and the reset reports failure`; `success only when both the row deletion and the code reset succeeded`; `code reset done, row deletion stalled: no reopen before the repair key moved, then the reopen gets saved null`; `the same through the AppPage fallback without a host`; `a frame in another tab keeps working`.
  - `Clear the cache and reload deletes every app's rows`; `not committed within 1.5 s: every repair key present moves (apps absent from the list included) and the action reports failure`; keys and open frames stay.
  - `appReset fires when a reset starts` (spec lines 717-719: `source: 'auto'` at level 2, `'settings'` at level 3), not on its success; the code-reset lock wait stays 15 s.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/features/transactions/useFullReload.test.tsx` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command → PASS. **Translate** `resetSavedHint`; from the repository root `go test ./internal/test/i18ntest/` → PASS. **Commit** `feat(apps): Resets delete saved data; broken opens mark it suspect`.

### Task 12: Docs, the regression plan, review

**Files:**
- Modify: `docs/internals/embedded-apps.md`, `docs/internals/frontend.md`, `docs/regression-test-plan.md` (section 12d, 📱 marks), the spec ("Calls made here": Decisions 2 to 13; lines 207-212, the stop key's plain authority fields of Decision 4)

- [ ] **Step 1: Document.** Internals: the record and its fields, the two keys per app and who moves them, the save and authority locks, the session hash, `ListAnswer`, the deletion table and where each row is wired, `confirmedAt`, the offline gate and the table of Task 10, the list's attempts, drops and recovery, operator withdrawal (Decision 11). Frontend: the `econumo-apps` database next to `econumo`, the retired-session sign-out. Regression plan 12d: replace the item at about line 6295 ("an app page opened offline shows the offline notice and no app") with: opened before and saved → readable offline with the line; never opened or never saved → the notice. Add: open Checklists online twice, then offline (airplane mode 📱) → readable with the line; reload offline → still readable; sign out, sign back in, go offline → the notice; uninstall → the notice; Econumo hanging with the browser online → opens after about 4 s; back online → the line goes and ticking works; Reset app → the saved data is gone, a second tab keeps working; a preinstalled app's first open saves nothing, the second does.
- [ ] **Step 2: Run** `make go-lint` and `cd web && pnpm lint && pnpm tsc -b && pnpm vitest run src/features/apps src/features/auth src/lib src/api`. **Commit** `docs(apps): Saved data and opening offline`. Then `agent-review`, a draft PR, ready once CI is green.

### Task 13: `econumo/skills`: `build-econumo-app`

**Files:** `skills/build-econumo-app/{SKILL.md, references/contract.md, references/local-testing.md, references/service-worker.md, assets/econumo-app.js, assets/econumo-app.d.ts, assets/app.js, assets/index.html, assets/econumo.json, assets/serve.py}` plus a new `assets/sw.js`, in `econumo/skills`, feature branch, its own PR.

- [ ] **Step 1: Update** the contract (`init.online`, `init.saved` absent vs `null`, `online`, `save` and its `true`, `error: "offline"`, the 20 s code wait), copy `econumo-app.js` and `.d.ts` from Econumo's merge commit, the dials an author meets. The starter becomes an offline app: `econumo.json` gets `"offline": true` and `"page": "/app/"`; its page and routes move under `/app/`; `sw.js` scoped to `/app/` precaches the build (`cache: 'reload'`), registered with `updateViaCache: 'none'`; `serve.py` serves `/app/sw.js` with `Cache-Control: no-cache`, `econumo-reset.html` at `/.well-known/econumo-reset.html` (outside the worker's scope, `no-store`); under `/app/` an existing file first, and the page only for a navigation (`Accept: text/html`, no file extension), so a missing script is a 404, never HTML. The worker: install fetches the complete build list into a new versioned cache and fails the install if any entry fails; `activate` switches to it and deletes caches older than the previous one (the previous build kept for pages still open); `fetch` answers navigations with the cached page and assets from the cache, network on a miss (the response stored when ok); `/app/api/` and anything outside `/app/` pass through untouched; the page calls `registration.update()` only while `Econumo.offline()` is false; a missing cache entry offline is refilled at the next online open. It saves its one list with a schema number and withdraws on a confirmed loss. `local-testing.md` gains an offline pass (open twice, go offline, reload; a missing `.js` under `/app/` answers 404) and a reset pass: close the app, Reset app from Settings, then check in the browser's application panel that no worker and no cache remain for the origin before opening the app again (reopening registers it anew, so the check must come first). The review checklist gains: no token in `save`, a schema number, only confirmed data saved, `save(null)` on a confirmed loss, every write control disabled and no network call with `online: false`, a session start abandoned on `online: false`.
- [ ] **Step 2: Check** that the copied files equal `docs/apps/` (`sha256sum`); the starter opens offline in a local Econumo and passes the reset pass. **Commit**, push, draft PR; merge after Econumo's.

### Task 14: `econumo-apps`: the package and Checklists

In `econumo-apps`, feature branch, synced from Econumo's merge commit.

**Files:** `packages/econumo-app/upstream/*` (sync, `SHA256SUMS`), `packages/econumo-app/src/{session,connection,api,worker,bootstrap,testing}.ts`, `packages/ui/src/app/session.ts`, `apps/checklists/web/src/api/checklists.ts`, `apps/checklists/web/src/features/checklist/{queue.ts,dialogs.tsx,useItemEdit.ts}`, `apps/checklists/web/src/pages/NewChecklistDialog.tsx`, new `apps/checklists/web/src/features/saved/{savedCopy.ts,savedCopy.test.ts}`, `apps/checklists/web/src/app/{mount.tsx,ChecklistsLayout.tsx}`, `apps/checklists/web/src/pages/{ChecklistsPage,TodayPage}.tsx`, `features/checklist/ChecklistPage.tsx`, `.claude/skills/{offline-econumo-app,style-econumo-app}`, `docs/architecture.md`, `docs/adding-an-app.md`

**Interfaces:**
- Consumes: Econumo's `docs/apps/econumo-app.js` (Task 1).
- Produces (package): `Econumo.offline(): boolean`, `Econumo.onOffline(fn: (offline: boolean) => void): () => void`, `Econumo.save(data: string | null): boolean`; `AppSession.renew()` rejects `Error('offline')` while offline; `SESSION_START_TIMEOUT_MS = 15_000`. Checklists: `savedCopy.ts` exports `SAVED_SCHEMA = 1`, `SAVED_BUDGET_BYTES = 900_000`, `readSavedCopy(saved: EconumoInit['saved']): SavedCopy | null`, `recordListAnswer(answer, requestedAt: number)` (entries with `removedSince(id, requestedAt)` are left out), `recordChecklistAnswer(id, answer, requestedAt)`, `noteOpened(id: string)` (the only writer of `openedAt`), `dropChecklist(id: string)` (drops every copy, then `save(null)`), `removedSince(id: string, requestedAt: number): boolean`; `ChecklistQueue.dispose()` also empties `state.entries`, so a later `flush()` sends nothing.

Checklists has no catalogues: new strings are inline English, as the app does today.

- [ ] **Step 1: The package.** `init.online` and the `online` message drive one `offline` state. While offline the shared transport refuses every request to the app's API (also with a token in hand); `renew()` rejects `Error('offline')` without retrying. The session start has a 15 s deadline over the fetch and the body: on timeout the pending start is cleared and a late success ignored; `online: false` abandons a start in flight; `online: true` starts a new one. After every await, `authedFetch` retries, the queue's `flush()`, session queries (`packages/ui/src/app/session.ts` included) and worker registration, check and `update()` recheck `offline` (all of them only on online opens). A reconnect's renewal answering `client_outdated` calls `failed()`, as `bootstrap.ts:52` already does for the initial renewal. `src/testing.ts`: the fake shell's `init` gains `online` and `saved`, and answers `authorize` with `error: 'offline'` while offline. Tests with the real upstream client: `a rapid offline/online sends a new challenge`; `no request while offline, also with a token`; `a hung session-start body times out at 15 s and the next start works`; `a drop during worker registration skips the check and update()`; `a reconnect renewal answering client_outdated calls failed()`.
- [ ] **Step 2: The saved copy** (`savedCopy.ts`). One string `{v: 1, list: {at, data}, checklists: {[id]: {at, openedAt, revision, data}}}`. Fed by confirmed server answers only, before they are merged into any cache: the list answer, each checklist answer, each confirmed write in `queue.ts`, and the raw answers of create (`NewChecklistDialog.tsx`), rename and membership changes (`dialogs.tsx`) and list reorder (`moveChecklist`; the saved list follows the same `listMoves` rule as the cache: a list answer started before a move still pending or since superseded is not recorded). `openedAt` is set only by `noteOpened(id)`, called when a checklist page mounts; pointer-down prefetch and Today writes record contents without touching it. Order as `newer()`/`keepNewer()`: an older revision never replaces a saved one; `unchanged` renews only the matching revision. A missing part or one of another revision is fetched in full. Most recently opened first until 900 000 UTF-8 bytes; parts over 30 days dropped. Only a checklist-level absence (the list omits it, a 404 on the checklist, a confirmed leave or delete) removes its part: `dropChecklist` clears the saved string, the detail and list caches, the agenda, `TodayPage`'s `kept` rows and `sheetItem`, then sends `save(null)` at once; every response (list, reorder, queue `run()` after its await, detail, agenda) is checked with `removedSince` before it touches any cache. `dropChecklist` also disposes that checklist's queue, dismisses its pending Undo toasts (`useItemEdit.ts:158-163`, the action dropped), closes its detail sheet and editor, and `useItemEdit`'s save on unmount is skipped for a removed checklist. `frame.save` after each change. Tests: `a confirmed tick followed only by unchanged polls is in the string`; `a queued, unanswered write is not`; `an older revision does not replace a newer one`; `unchanged for another revision renews nothing`; `a part over 30 days is dropped`; `the budget counts UTF-8 bytes and keeps the most recently opened`; `create, rename, members and reorder answers reach the string`; `removal then a late detail answer, a late agenda answer and a successful queued write do not bring it back, and Today no longer shows its kept item`; `an item 404 removes nothing`; `a string with another schema number is not used`; `withdrawal with a pending list fetch, a pending reorder, an open editor and an Undo toast: none brings the checklist back, flush() sends nothing, the Undo does nothing`; `prefetch and a Today write do not change openedAt`; `a saved part of another revision than the list entry is fetched in full`.
- [ ] **Step 3: Opening with `saved`.** Both modes render the list and saved checklists from `saved` before sign-in finishes; online, fresh answers replace them. Offline: a checklist not saved shows "Open this list online first"; contents older than their list entry show "Changed since. Go online to update"; another schema shows "Open this app online once to update its saved data" (with `ready` sent); Today shows "Available online" (Decision 10); every write control is disabled; no request from mount (the timezone post), the layout's queries, polling, focus or pointer-down prefetch. The in-memory write queue of a frame mounted online pauses offline and resumes in order on `online: true`. Tests: `zero API calls through mount, navigation, polling and focus offline, also after a drop with a token in hand`; `a delayed online sign-in shows the saved list first`; `the queue resumes in order after online true`.
- [ ] **Step 4: Run** in `packages/econumo-app` `pnpm test && pnpm lint && pnpm typecheck` and in `apps/checklists/web` `pnpm test && pnpm lint && pnpm build`; skills `offline-econumo-app` (the saved copy rules) and `style-econumo-app` (disabled controls, the saved-data notices), `docs/architecture.md`, `docs/adding-an-app.md` (saving and `online: false` for a new app). **Commit**, push, `agent-review`, draft PR.

### Task 15: `econumo-apps` CI: the real shell in a browser

**Files:** `packages/saved-data-e2e` (new, beside `code-cache-e2e`), `pnpm-lock.yaml`, `.github/workflows/saved-data-e2e.yml`, `.claude/skills/run-app-in-local-econumo/SKILL.md`

- [ ] **Step 1: The job** builds Econumo from an input ref (default `main`) and Checklists from the branch, starts both, and runs Playwright with a persistent profile (`launchPersistentContext`) against the real shell. Positive controls: each case seeds a checklist with a known name and item through the API, opens it, and before any destructive step reads IndexedDB `econumo-apps` directly to confirm a committed save carrying that item (a case without it fails, not passes); the reconnect tick is confirmed from the server (the item read back through the API), not from the UI. Cases: open twice online, then a fresh navigation offline → readable with the line; browser closed and reopened offline → readable; Econumo's list and the app's API hanging (routes that never answer) with the browser online → opens after about 4 s; a late list answer that withdrew the approval → frame gone and the record unusable; sign out, also with `logout-user` held and the tab closed during it → no `econumo-app-stop:` key and no usable record (IndexedDB `econumo-apps` read directly), then sign in as a second user, go offline → the app page shows the notice; a second tab of the same app posts a valid save with distinct data (asserted from the app side) while the first tab makes no change (no tick, no navigation, polling idle), and, after waiting past the 1 s coalescing, IndexedDB still holds the first tab's data; back online → a tick goes through; Reset app → record gone, a second tab keeps working.
- [ ] **Step 2: Commit** the package, the workflow and the updated `pnpm-lock.yaml`, push the branch, and run the job in CI → green. The same script runs by hand from the skill. Safari, Firefox and the installed iPhone app stay manual (📱 in the regression plan).
- [ ] **Step 3:** Mark the PR ready once CI is green. Merge right after Econumo's and the skill's.

## Review round 1

Codex's 19 findings (2026-12-16) were all taken; the plan above carries each fix. Nothing was rejected. Notes:

- D1 is now in the spec (lines 342-344, 633); the alternate token-first flow is gone.
- D4: canonical ordering added (round 2 moved the fields into the stop key itself; `ListStart.prev` is gone).
- D10 (now 11): immediate invalidation and later erasure are told apart.
- Multi-tab races stay accepted (Known limits); none of the fixes adds cross-tab coordination.

## Review round 2

Codex round 2 (`/tmp/codex-plan4-final.md`, 2026-12-16): 7 of the 19 earlier findings settled, the 12 partial ones and 20 new findings all taken, each checked against the code first. Nothing was rejected.

1. Restart classification: the stop key stores plain authority fields (Decision 4); `classify` works without a live list; spec text in Task 12.
2. `writeAuthority` returns a per-call `WriteResult`, `applyAnswer` a per-app `ReadonlyMap<string, AppAnswerResult>` after the locked writes; unchanged `offline:false`/unapproved entries classify `'same'`; materialization is separate from replacement (Tasks 4, 7).
3. Answer metadata on the exact returned array (`WeakMap`, `structuralSharing: false`); overlapping cancelled fetches tested in both orders (Decision 6, Task 6).
4. Code acceptance compares the live full grant right before posting (`codeStillValid`), materialization takes the expected fields, the first materialized approval is kept, authorization recorded only at posting (Tasks 8, 9).
5. Withdrawal registers its exemption before removal and keeps its pin; `canWithdraw` tells `'unavailable'` from `'no'` (Decision 3, Tasks 4, 9).
6. `canSave` requires live `offline: true`; `queueSave(…, stillMay)` rechecks inside the put transaction (Task 9).
7. Tokenless and userless sign-out, `operations.test.ts:852-1045`, `DeleteDataPage.tsx:333` (Task 3).
8. Destructive steps recheck at the operation; logout analytics before clean-up; `resetAnalyticsIdentity({onlyIf})`; deadline 10 s (Task 3).
9. Renewal wired for unopened apps; erasure before every write; startup erase only with a known hash; no `crypto.subtle` → store off (Tasks 4, 5, 7).
10. Restored stamp kept through re-persistence; every restore path filtered; restore → persist → restore tested (Decision 7, Task 6).
11. One recovery schedule that never cancels an attempt, retries and polling off during it, invalidations bounded at 15 s, HTTP errors keep the offline view (Decision 12, Tasks 6, 10).
12. `initPayload` may return `'abort'` → `onInitAborted`; final synchronous recheck before posting; a drop answers the outstanding challenge with `error: 'offline'` (Task 8).
13. Launcher overrides bound to the stop id; listed text only from an applicable answer; `appFrameKey`/`liveBinding` ignore `page` (Decision 13, Tasks 7, 9, 10).
14. Reset reopens only after the code reset and the row deletion settle, the `AppPage.tsx` fallback included (Task 11).
15. Checklists: every response guarded by `removedSince` (list and reorder too), disposed queues emptied, Undo toasts dismissed, editor and sheet closed (Task 14).
16. `noteOpened` sets `openedAt`; `listMoves` order kept; full reads on differing revisions; `packages/ui/src/app/session.ts`; reconnect `client_outdated` → `failed()` (Task 14).
17. Existing tests named for update: `apps.test.ts:83`, `frameController.test.ts:75-118`, `AppFrameHost.test.tsx:171-214`, `AppPage.test.tsx:265,286,456`, `queryPersist.test.ts:459,687` (Tasks 6, 8, 9, 10).
18. `{ago}` in single braces, rendered text asserted (Task 10).
19. Starter serving: files first, page only for navigations, complete-build install, previous build kept, update only online, refill, API passed through; reset pass checked with the app closed (Task 13).
20. e2e positive controls: seeded checklist, a committed save confirmed before each destructive case, a quiescent first writer, the reconnect tick read from the server (Task 15).

# App Saved Data and Opening Offline Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** An embedded app the user opened before opens offline, in its own interface, with the last data it saved; online, the same data shows at once while fresh data loads. First user: Checklists.

**Architecture:** Econumo keeps one opaque string per app in its own IndexedDB database `econumo-apps`, beside the app's launcher entry, so the record alone decides an offline open. Two `localStorage` keys per app make every withdrawal instant in every tab: `econumo-app-stop:<appId>` (the authority) and `econumo-app-repair:<appId>` (the repair generation); a record is usable only while the hash of the current session token and both key values equal the ones it was written under. One frame per app may replace the data (Web Lock `econumo-app-save:<appId>`), only online and only with a code delivered after the latest connection drop and after an applicable list answer; any frame that ever got a code may withdraw (`save(null)`). Sign-out removes every stop key and the token synchronously before anything else.

**Tech Stack:** Go (`internal/model`, `internal/authserver`), React 19 + TypeScript + vitest + `fake-indexeddb` + msw (`web/src/features/apps`, `web/src/features/auth`, `web/src/api`, `web/src/lib`), `econumo/skills`, `econumo-apps` (TypeScript, Go, Playwright).

**Spec:** `docs/superpowers/specs/2026-12-15-embedded-apps-offline-design.md`. The section "Amendment 2026-12-16" is authoritative (cuts 1 to 4, the record as offline truth, stop and repair keys, suspect records, IndexedDB stalls, Checklists, Known limits, Testing); the body sections were rewritten to match it. Read `docs/internals/embedded-apps.md` and `docs/superpowers/plans/2026-12-15-app-reset.md` too.

**Branch and order:** Econumo on `feature/apps-saved-data` (Tasks 1 to 12, one PR), then `econumo/skills` (Task 13), then `econumo-apps` (Tasks 14 and 15). Each repository branches from its own `main`; `econumo/skills` and `econumo-apps` copy the reference client from Econumo's merge commit and record that SHA.

**Not in this plan:** Share's saved report list (its own small change once Checklists works); writing offline (spec, "Later: writing offline"); keeping a frame alive in the background.

## Decisions that refine the spec

Task 12 writes these into the spec under "Calls made here, not by the owner" (Decision 1 is already in the spec).

1. **Account deletion** (spec lines 342-344, 633): every stop key is removed synchronously before `schedule-user-deletion`; the token goes after the answer as today. A 400 restarts the deletion steps, a 429 keeps the current step, and only the app's own immediate-deletion failure envelope (`isAppServerError`, a 500 of an immediate deletion) keeps the step; all three stay signed in.
2. **`offline` is already on the list.** `AppView.Offline` / `AppDto.offline` shipped in #635; Task 2 adds only `approval`.
3. **A frame and its own moves.** "A frame that received `saved`" (spec line 253) means a non-null `saved`: an empty-approval frame (Cut 3) gets `saved: null`, never saves a string, and is not removed when its own first code materializes the approval. A `save(null)` first registers the frame's exemption with a pre-generated replacement id, then removes the stop key synchronously (listeners fire now, and see the exemption), then writes that id with the same authority fields under the authority lock, only while the key is still absent. The frame is exempt while the key is absent or holds that id (spec line 255, "no other write came between"); its pin is unchanged and it never saves a string again.
4. **The stop key stores its authority as plain fields** (replaces the spec's `grant` and `access` hashes; Task 12 updates spec lines 207-212): `{id, approval, origin, permissions, granted, offline, allowed, revoked}`, `permissions` and `granted` sorted. They are not secrets (the same data as the app list) and sign-out removes them. `grantOf(v)` and `accessOf(v)` are synchronous projections for comparisons, and a loss (a permission or grant gone, an approval or origin changed, `offline` off, revoked) is classified against the key itself, also after a restart without a live list.
5. **"After a sign-in"** (spec line 159) is every `setToken` call: an additive listener list in `web/src/lib/storage.ts` (`onSignedIn`, beside the app lock's single `setSignInListener`) hashes the new token and erases rows of other sessions; also at start and before each write.
6. **The list answer the shell trusts** is metadata attached to the exact array the query function returned (`WeakMap<AppDto[], ListAnswer>`); the apps query runs with `structuralSharing: false`, so the cache holds that very array. A `ListAnswer` holds the entries the server sent (frozen), the session hash and drop serial taken at that fetch's start, its `ListStart`, and the per-app results of `applyAnswer` once they are complete. A cancelled fetch's array never reaches the cache, so it cannot lend its metadata to another; `setQueryData` makes a new array without metadata. The trusted answer is then also kept per `QueryClient` (`lastAppliedAnswer`, replaced only by the next non-manual success carrying metadata), so a mutation's `setQueryData` (`queries.ts:316-329` makes new arrays) changes the cache without losing it; mutations move authority on their own (Task 7). `applyAnswer` publishes its per-app results through a subscribed serial (`useSyncExternalStore`) after rechecking that the session, the selected answer and the drop serial are unchanged. Delivery, reconnect, saving and `confirmedAt` read only an app whose state in `lastAppliedAnswer` is `'applicable'` and whose fetch started after the latest drop. States: `'pending'` (results not yet published: delivery and reconnect wait, bounded by their own allowance, and follow a newer selected answer), `'inconclusive'` (a `'refetch'` result, an answer started before the latest drop, or an app invalidated by a mutation or negative evidence: nothing proven either way), `'absent'` (a published answer after the latest drop that lacks the app or shows it revoked). Mount freshness counts only non-manual successes whose fetch started after the view's mount (`ListStart.at`), never `setQueryData` (`useAppView.ts:81-84` counts any data update today).
7. **Persisted lists carry a session stamp tied to the data**: when a snapshot is queued, `listSessionOf(data)` reads the cached array's `ListAnswer`, or, for a restored array, the stamp registered on it at hydration (`WeakMap<AppDto[], string>`, session-only). It goes through both writes (the `localStorage` snapshot and `putSnapshot`); every restore path filters the apps entry after choosing its snapshot and registers the stamp on the hydrated array, so restore, an unrelated persist and restore again keep the list. `updateCachedApps` carries the stamp (`carryStamp(prev, next)`) to the array it makes, so a mutation followed by a failed refetch still persists the list. A restored list fills the launcher and authorizes nothing. `ListStart` (it holds the token) is never serialized.
8. **Revoking a client that is not an embedded app** answers `appId: ""`, `approval: ""`.
9. **Browser tests with saved data run in `econumo-apps` CI** (amendment, Testing), against Econumo built from a given ref with a persistent profile (Task 15).
10. **Checklists' Today page and agenda are not saved**: offline, Today shows "Available online" and the list page leaves out what needs the agenda.
11. **Withdrawal by the operator**: `offline: false` and `app:update <id> --refresh` make every record unusable at the next list answer on each device (a stop-key move, at once); the bytes are erased later (at start, before a write, after a sign-in). No CLI.
12. **One recovery schedule, one owner.** One scheduler per `QueryClient` (`listRecovery(client)`), reference-counted by the mounted app views (the page and the settings dialog both mount `useAppView`). The offline state is sticky in that scheduler: set by a browser drop, by an attempt that ended without an HTTP response (at once, spec lines 508-511) or by 4 s without one; cleared only by an applicable success, never by an HTTP error (an HTTP error never opens offline either). The 4 s fallback decides only how a view opens; a running frame goes offline only when `dropSerial` moves (a browser drop or an attempt that ended without a response), so a slow answer never leaves a challenge or a queued save alive under a view that reads offline. Every apps refetch trigger goes through `requestAppsRefetch(client)` (`queries.ts:70` refetch on mount, the invalidations at `queries.ts:411,439,552-553`, `ApproveAppPanel.tsx:85,98`, `useAppView.ts:84`, the direct `query.refetch()` of Try again at `AppViewBody.tsx:75` and `AppsSettingsPage.tsx:108`, Connected apps): while recovery is active it invalidates with `refetchType: 'none'` and lets the scheduler fetch (`cancelRefetch: false`), otherwise it behaves as today. The global invalidations (`ApplicationLayout.tsx:169`, `refreshRestoredQueries` at `queryPersist.ts:403`) pass a predicate that leaves the apps query to the scheduler during recovery, and the apps query's `refetchOnWindowFocus` and `refetchOnReconnect` are off while recovery is active. Requests carry a serial: a view that mounts while a request started before its mount is in flight joins it and then schedules one trailing fetch, so freshness (`freshSince`) is decided by a request started after the mount. While it is set (`recoveryActive(client)`), the apps query's own retry and 60 s polling are off and recovery refetches at 5, 10, 20, then every 60 s with `cancelRefetch: false`, so it never cancels an attempt still inside its 15 s; otherwise `appsRetry` (finite, shared with notifications) and polling run as today. The view stays offline through HTTP errors until an applicable success. Every invalidation an app or Connected apps mutation awaits is bounded at 15 s (`INVALIDATION_WAIT_MS`), so a hanging server cannot leave a mutation pending.
13. **Reconnect identity leaves out `page`**: `appFrameKey()` and the frame's bindings compare authority fields, not the manifest's `page`; a page change applies on the next open instead of replacing the running frame. The default path is pinned at mount (`AppViewBody.tsx:131` passes `path ?? pinnedPage`), so a changed `page` sends no route to the running frame; `AppPage.tsx:75-80` compares the popup's pending route with the same pinned default (`p ?? pinnedPage`, shared through `AppView.pinnedPage`).
14. **Transport binding apart from authority.** A frame's message binding is `{frameId, appId, origin, source window, token, userId, backend}` (immutable, taken at mount from the live entry online or the record offline) plus the synchronous checks that the token, effective user and backend are still these and the app lock is open (`AppFrameHost.tsx:215-228`); it never reads the live grant. `ready`, `failed`, `init`, offline `authorize` answers and `save(null)` need only it. Authority checks (the live applicable entry, the stop key) gate only posting a code and string saves; withdrawal has its own access rule (`canWithdraw`). Online authorization works when the shell's session hashing fails or Web Locks or storage are unavailable (the reference client itself needs `crypto.subtle` for PKCE and reports `pkce_unavailable`, so "no crypto" means only the shell's hash): then there is no session hash or keys, saving is off, `applyAnswer` writes no keys and answers `'applicable'` for an app the answer shows unchanged or gained (no refetch loop); negative evidence still removes any existing key synchronously and marks the app `'inconclusive'` with its launcher override cleared until a fresh applicable answer; the pin has `sessionHash: null` and `keys: null`, and a code is checked against the live entry and the pin alone.
15. **Persistence is bound to the session the in-memory cache belongs to.** The cross-user persistence bug is pre-existing on `main` and is fixed by its own PR, `bug/cache-persist-after-user-switch` (from `origin/main`, merged before Task 3): a session binding captured at session start, persistence writes dropped when the binding is stale, an owner check on the `localStorage` snapshot at restore, and an owner recheck in `adopt`. This plan does not re-implement it. Task 3 builds on that binding, adds only what saved data still needs (the binding suspended first by `retireSession`; the transaction-bucket write sites that PR may not cover), and verifies the whole as acceptance checks.

## Global Constraints

- Go is `/usr/local/go/bin/go`; prefix commands with `GOTOOLCHAIN=go1.27.1` if the module asks for it. Web commands run in `web/`; Go commands (i18n checks included) from the repository root.
- No new route, so no `middleware.AppAccessRoutes` entry and no audit subject or verb. Goldens: `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/` (covers every endpoint answering `AppView`); Swagger: `make swagger`. Never hand-edit a golden.
- `init` gains `online: boolean` (absent reads `true`) and `saved: { data: string, savedAt: string } | null` (`savedAt` RFC 3339 UTC). This shell always sends `saved` (also as `null`, also for an app with `offline: false`, so it may withdraw); it is non-null only when the live entry says `offline: true` and a usable record matches.
- Shell to app: `{econumo: 1, type: "online", online: boolean}` after `init`, on a change. `authorize` while offline: `{econumo: 1, type: "code", codeChallenge, error: "offline"}` at once.
- App to shell: `{econumo: 1, type: "save", data: string | null}`; a string only up to 1 MB of UTF-8 (`1_048_576` bytes).
- Dials (shell constants): 7 days from `confirmedAt` (not in the future); 30 days from `savedAt`; 4 s list wait before opening offline; 15 s per list attempt; offline recovery refetches at 5, 10, 20, then every 60 s; 15 s per `issue-app-code`; the reference client waits 20 s for a code, one attempt; the package's session start 15 s; 1.5 s for every IndexedDB read the opening waits for, every lock decision and a reset's row deletion; the code-reset lock wait stays 15 s; 5 s for the logout request; the whole sign-out ends within 10 s, enforced as one elapsed budget from retirement (push ≤ 3 s, logout ≤ 5 s, local push ≤ 1 s, the desktop logout hand-off, each capped by what is left); 1 MB per app, 10 MB in all, least recently saved goes first; 1 string save a second per app, last wins, `null` never coalesced; `ready` 10 s, first `ready` 20 s (existing) online; offline, 10 s from frame creation, with or without a `load` event.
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
- Test: `internal/authserver/install_test.go`, `appcode_test.go`, `grants_test.go`, `internal/authserver/api/endpoints_test.go:238,274` (both revoke variants assert the exact `{appId, approval}` instead of `{}`); `web/src/api/apps.test.ts` (the uninstall assertion near line 87, and `issueAppCode` near lines 44-46 answering and asserting `approval`); the revoke fixtures in `web/src/features/authserver/queries.test.tsx` (lines 27 and 40 answer `{appId, approval}`); the uninstall and revoke mocks in `AppsSettingsPage.test.tsx` and the Connected apps settings test; apiparity goldens; Swagger

**Interfaces:**
- Produces (Go): `AppView.Approval string \`json:"approval"\``: the stored install's `ApprovalID` while `IsApproved` comes from it, else `""`. `IssueAppCodeResult.Approval string \`json:"approval"\``: the `in.ApprovalID` the code was issued under, same transaction. `model.AppRemovalResult{AppID string \`json:"appId"\`; Approval string \`json:"approval"\`}`, answered by `uninstall-app` and `revoke-connected-app`; `UninstallApp(...) (model.AppRemovalResult, error)`; `RevokeConnectedApp(ctx, userID, grantID) (model.AppRemovalResult, error)`.
- Produces (web): `AppDto.approval: string`, `IssueAppCodeResultDto.approval: string`, `AppRemovalDto { appId: string; approval: string }`; `uninstallApp(id): Promise<AppRemovalDto>`, `revokeConnectedApp(id): Promise<AppRemovalDto>`; `useAppUninstall(): AppMutationResult<AppRemovalDto, UninstallTarget>`; `appApproval(app: AppDto): string` (`""` when a restored list lacks the field).

- [ ] **Step 1: Write the failing tests**:
  - `TestAppView_Approval`: approved install → its id; not approved, not installed, uninstalled, operator-preinstalled before its first code → `""`.
  - `TestIssueAppCode_AnswersApproval`: a preinstalled app's first code answers the newly stored id and the next list says the same; repeating the same consent keeps the id; a new approval after a revoke changes it.
  - `TestUninstallApp_AnswersRemovedApproval`: `{appId, approval}` read inside `inv.before` of the attempt that committed (a skipped attempt's value is discarded); `""` for a preinstalled app never opened.
  - `TestRevokeConnectedApp_AnswersAppAndApproval`: an embedded app's grant → its client id and the approval dropped, read inside the transaction after `lockUsersAndClient`; an MCP client → `{"", ""}`.
- [ ] **Step 2: Run** `go test ./internal/authserver/` → FAIL.
- [ ] **Step 3: Implement.** Update both handlers' `@Success` to `data=model.AppRemovalResult`. Typed fixtures get a realistic approval (`'appr-1'` for an approved app, `''` only for a preinstalled app before its first code), so later code-acceptance rules (a non-empty code approval) hold for them; mocks answer `{appId, approval}`.
- [ ] **Step 4: Run** `make swagger`, `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/`, inspect the diff (only `approval`, `appId`), `go test ./internal/server/ ./internal/authserver/`, `make go-test`, `cd web && pnpm tsc -b && pnpm vitest run src/features/apps src/api src/features/authserver src/features/settings` → PASS. **Commit** `feat(apps): Name the approval in the app list, the code answer and removals`.

### Task 3: Session-safe sign-out and account deletion

Changes LogoutPage, `signOutLocally`, push sign-out and the 401 path for every user, apps or not.

**Files:**
- Create: `web/src/features/apps/appKeys.ts` (the leaf part only), `web/src/lib/retiredSession.ts`, `web/src/lib/signOutStorage.test.ts`
- Modify: `web/src/api/client.ts` (request interceptor, `expireSession`, `finishDeletionCleanup`, `resumeDeletionCleanup`, `signOutDevicePush`), `web/src/api/user.ts` (`logout`), `web/src/api/notification.ts` (new `removeChannelDeviceRetired`), `web/src/features/notifications/push/operations.ts` (`signOutPush`, `signOutPushLocal`), `web/src/lib/metrics.ts` (`trackEvent` option), `web/src/features/auth/localSignOut.ts`, `web/src/features/auth/LogoutPage.tsx`, `web/src/features/settings/DeleteDataPage.tsx`, `web/src/lib/analytics.ts` (`resetAnalyticsIdentity` guard), the destructive steps `clearTransactions` (`web/src/lib/transactionStore.ts`), `clearPendingWrites` and the SimpleFIN `forgetKey` (each takes a `stillRetired` predicate rechecked after its database opens), the push helpers `signOutPushLocal`, `signOutPushDevice`, `unsubscribeIfOwned`, `closeNotifications` (`operations.ts:121,518,576,586`; each takes a caller predicate `stillValid: () => boolean`, rechecked after every await before a destructive step: sign-out passes `noNewSession` (also to the `signOutPushLocal` call in LogoutPage), enrollment's `replacedGone` branch at `operations.ts:280` and `turnOffPush` at `:439` pass `() => current(ctx)` and recheck it after the await before writing push state), the bucket write sites listed below (only those `bug/cache-persist-after-user-switch` left unbound), `web/src/lib/transactionStore.ts` (the binding argument on `putBuckets`, `deleteBuckets` and the foreign-read `adopt`), `web/src/lib/signOutBudget.ts` (new), `docs/regression-test-plan.md` (section 2, Logout; section 12, data deletion)
- Test: `localSignOut.test.ts`, `LogoutPage.test.tsx` (update its ordering assertions), `web/src/api/client.test.ts`, `DeleteDataPage.test.tsx`, `signOutStorage.test.ts`, `web/src/features/notifications/push/operations.test.ts` (the `signOutPush` cases near lines 852-1045 take a `RetiredSession` with `base`, and remove the active fixture token before exercising retired clean-up), `web/src/lib/queryPersist.test.ts`, `web/src/lib/transactionStore.test.ts`. Existing tests migrated (one line each):
  - `queryPersist.test.ts:504-536` (persists queued around `endAppsSession`): fixtures set the session binding first; a write after the binding went stale expects nothing written.
  - `queryPersist.test.ts:542-555`: the whole stale snapshot is rejected, not filtered.
  - `client.test.ts:34`, `DeleteDataPage.test.tsx:65` and the push tests in `operations.test.ts`: their mocks of the push helpers accept and forward the `stillValid` predicate.
  - `LogoutPage.test.tsx:44`: its `resetAnalyticsIdentity` mock forwards the `{ onlyIf }` option (and the `trackEvent` mock the `{ asSession }` option).

**Interfaces:**
- Produces:
  - `appKeys.ts`: `STOP_KEY_PREFIX = 'econumo-app-stop:'`, `REPAIR_KEY_PREFIX = 'econumo-app-repair:'`, `removeAllStopKeys(): void` (synchronous, never throws).
  - `retiredSession.ts`: `interface RetiredSession { token: string; userId: string | null; base: string }`; `retireSession(): RetiredSession | null` — captures token, user (`getSessionUserId()`, else the cached user's id) and `backendHost()`, then `removeAllStopKeys()`, then `removeToken()`, synchronously; `null` when no token (stop keys still removed). `noNewSession(): boolean` — `getToken() === null`.
  - `AxiosRequestConfig.retired?: { token: string; base: string; push: boolean }`: the interceptor sends `Bearer <token>` and never reads `getToken()`; it cancels unless the URL's origin is `new URL(base).origin` and, with `push`, also the page's origin; the desktop-shell rule runs first; its 401 is owned. The existing `pushToken` path and `removeChannelDevice(auth, body)` stay unchanged for `PushRow.tsx` and `operations.ts:404`.
  - `removeChannelDeviceRetired(retired: RetiredSession, deviceId: Id): Promise<void>`; `logout(retired: RetiredSession): Promise<LogoutResultDto>` posts to `${retired.base}/api/v1/user/logout-user` with `timeout: LOGOUT_TIMEOUT_MS = 5_000`; `signOutPush(retired: RetiredSession & { userId: string }, boundMs?): Promise<string[]>` (its steps after each await, `forgetPushState` and unsubscribe included, run only while `noNewSession()`); push is skipped when there is no retired session or no user.
  - `trackEvent(metric, props?, opts?: { asSession?: RetiredSession })`: with `asSession`, the `hasToken()` gate reads the captured session; consent and build checks stay. `USER_LOGOUT` is tracked synchronously right after `retireSession()`, before any await, while the analytics identity is still the outgoing user's.
  - `resetAnalyticsIdentity(opts?: { onlyIf?: () => boolean })`: `forgetAuthMethods()` runs only while `onlyIf()` holds.
  - `signOutBudget.ts`: `SIGN_OUT_BUDGET_MS = 10_000`; `startSignOutBudget(): { left(): number; bounded<T>(p: Promise<T>, capMs: number): Promise<T | undefined> }` — every sign-out step after retirement is `bounded(step, min(cap, left()))`.
  - Builds on `bug/cache-persist-after-user-switch` (Decision 15): its session binding, under whatever names that PR gives it. `retireSession()` marks that binding stale synchronously before it removes the token, so nothing the outgoing cache does afterwards is written.
  - Bucket write sites, each carrying the originating binding (captured where the work starts) to the store, which skips a stale operation inside its transaction without clearing anything and without counting it as a failure (a stale skip must not reach `guarded()`'s store-disabling path): `revisionTracking.ts:131` (`flushWriteThrough` → `putBuckets`, today without `at`), `revisionTracking.ts:364` (`transactionsQueryFn` → `putBuckets`), `revisionTracking.ts:379` (`transactionsQueryFn` → `deleteBuckets`), `queryPersist.ts:64` (`loadSeed` → `deleteBuckets`), `queryPersist.ts:142` (`copyToStore` → `putSnapshot`), `transactionStore.ts:149` (the `adopt` after a foreign read in `readBuckets`); `putBuckets(userId, buckets, at?, binding)`, `deleteBuckets(ids, at?, binding)`, `putSnapshot(userId, snapshot, at?, binding)`.
  - Acceptance checks Task 3 verifies against the merged PR (and completes where one fails): both restore candidates (the `localStorage` snapshot and the IndexedDB copy) owner-checked before one is chosen, also signed out and when seeding rejects the owner (`queryPersist.ts:153-176`); the binding captured before the asynchronous restore and rechecked before hydration; the binding set at bootstrap, after a local sign-in and on the session-user recovery path; subscribed `endAppsSession`/`endAuditSession` removals after another tab's sign-in write nothing.
  - `operations.ts`: `unsubscribeIfOwned(userId, extra, stillValid)`, `closeNotifications(stillValid)`, `signOutPushLocal(userId, hashes, stillValid)`, `signOutPushDevice(userId, stillValid)`.
  - `signOutLocally(opts?: { keepPendingWrites?: boolean; keepAppLock?: boolean; retired?: RetiredSession | null })`: retires the session itself when `retired` is `undefined`; resets analytics when a session was retired; every storage step after retirement (app lock config, `clearSignedOutStorage`, `clearPersistedQueryCache`, `clearPendingWrites`, drafts, the auth methods) runs only while `noNewSession()`, checked again at the destructive operation itself after any database open (`stillRetired` predicate); in-memory steps (`endAppsSession`, `endAuditSession`) always run.

- [ ] **Step 1: Write the failing tests**:
  - `signOutStorage.test.ts`: `clears stop and repair keys`: `econumo-app-stop:a`, `econumo-app-repair:a` gone; `econumo-app-reset:https://x`, `econumo-app-reset-done:https://x` kept.
  - `LogoutPage.test.tsx` (real push operations, msw): `retires the session before any request`: when `remove-channel-device` and `logout-user` are sent, `localStorage` has no `token` and no `econumo-app-stop:` key, and both carry `Bearer <old token>` to the captured base; `a logout request that never answers ends on the login page after 5 s`; `server address changed meanwhile`: requests still go to the captured base; `a sign-in in another tab during the logout request`: the new `token`, its query cache, its transactions and pending writes (sign-in lands while their database opens), its push state, its auth methods and its app lock config survive; `no token at sign-out` (`retireSession()` null): local clean-up runs, no push, no logout request; `a session with no user id`: push skipped, logout sent; `USER_LOGOUT is captured` (the analytics sink receives it with the outgoing identity) and analytics is reset after it.
  - `client.test.ts`: `retired requests ignore the current token`; `retired push request to another origin is cancelled`; `a 401 on a retired request ends nothing`; `expireSession removes every stop key before the token`; `PushRow's removeChannelDevice still needs the current session`.
  - `localSignOut.test.ts`: `retires when called with a token` (stop keys, then token); `leaves a new session alone` (a token stored between retirement and the awaits: no storage step runs).
  - Acceptance (`queryPersist.test.ts`, `transactionStore.test.ts`, real `PersistQueryClientProvider`, fake timers past the throttle): `another tab signs in as user B; this tab's endAppsSession and endAuditSession removals write nothing`; `the same through this tab's own sign-out and expireSession`; `A's localStorage snapshot is not restored for B, also signed out and when seeding rejects it`; `a sign-in during the asynchronous restore: nothing hydrated`; `each bucket write site above, delayed past a sign-in as B: B's store untouched and the store not disabled`.
  - `DeleteDataPage.test.tsx`: `a delayed schedule success or an owned 401 arriving after a new sign-in retires nothing` (the request's session is captured before `DeleteDataPage.tsx:275`).
  - `operations.test.ts`: `a sign-in landing during signOutPushLocal, signOutPushDevice, unsubscribeIfOwned or closeNotifications leaves the new session's subscription and state alone`; `turnOffPush still unsubscribes while signed in`.
  - `LogoutPage.test.tsx`: `every step hanging (push, logout, local push, desktop hand-off) still ends within 10 s of retirement`.
  - `DeleteDataPage.test.tsx`: `stop keys go before the schedule request` (none left when sent; the token still there); `a 400 restarts the steps signed in`; `a 429 keeps the step and the session`; `success signs out`; `finishDeletionCleanup, resumeDeletionCleanup and the direct success path (DeleteDataPage.tsx:333) retire first and pass the captured user to signOutDevicePush` (a null user skips push).
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/lib/signOutStorage.test.ts src/lib/queryPersist.test.ts src/lib/transactionStore.test.ts src/features/auth src/api/client.test.ts src/features/settings/DeleteDataPage.test.tsx src/features/notifications` → FAIL.
- [ ] **Step 3: Implement.** LogoutPage, one synchronous block: `const retired = retireSession()`, then `trackEvent(USER_LOGOUT, undefined, { asSession: retired })` when `retired` is not null; then, under one `startSignOutBudget()`, (with `retired` and its `userId`) `signOutPush` (a timed-out `bounded` result reads as `[]`), (with `retired`) `logout`, then `signOutLocally({ ...opts, retired })`, `signOutPushLocal(userId, hashes, noNewSession)`, and the desktop `openInBrowser` hand-off, each `bounded` by what is left; without a token today's tokenless path. The redirect rules stay. `expireSession`: `retireSession()` replaces `removeToken()`. DeleteDataPage: the session is captured, then `removeAllStopKeys()`, right before `scheduleDeletion.mutateAsync` (`:275`); its success and owned-401 paths retire only that captured session.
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
// every write names the session it originates from (the list request's or mutation's token, not getToken() at call time) and writes only while
// getToken() is still that token inside the lock, so a write queued before a retirement cannot recreate a key for the next session;
// check runs inside the lock after the replaces comparison (false → 'changed', nothing written)
export interface WriteOpts { token: string; check?: () => boolean; id?: string }
export function writeAuthority(appId: string, replaces: StopValue | 'absent', next: AuthorityFields, opts: WriteOpts): Promise<WriteResult>  // under econumo-app-authority:<appId>
export function materializeStop(appId: string, approval: string, expected: AuthorityFields, opts: WriteOpts): Promise<WriteResult>  // only while the key holds approval '' with every other field equal to expected; approval must be non-empty
export function withdrawStop(appId: string, frameId: string, token: string): Promise<WriteResult>  // Decision 3: exemption with a pre-generated id, then removeStop, then writeAuthority(appId, 'absent', same fields, { token, id })
export function exemptFrame(appId: string): string | null                 // the frame exempt from the current move: key absent or holding its replacement id
export function ensureAppKeys(appId: string, from: AuthorityFields, token: string): Promise<{ stop: StopValue; repair: string } | 'stale' | 'unavailable'>  // 'stale': token no longer current or the key moved meanwhile (the mount is abandoned); 'unavailable': storage or locks failed (saving off)
export function moveRepair(appId: string): boolean
export function moveAllRepairKeys(): void                                  // every econumo-app-repair: key present
export function savedStoreOff(): boolean
export function turnSavedStoreOff(): void
export function onAppKeysChanged(fn: (appId: string | null, kind: 'stop' | 'repair') => void): () => void  // this tab's writes and `storage` events
```

- [ ] **Step 1: Write the failing tests** (fake `navigator.locks` as in `codeReset.test.ts`):
  - `sessionHash.test.ts`: `hash is known only for the token it was computed for`; `onNewSessionHash fires once per token, also for a same-tab setToken (password and OAuth sign-in both go through setToken)`.
  - `webLocks.test.ts`: `ifAvailable decides in the callback`; `no callback in 1.5 s → null and a late grant is released`; `rejection → null`; `no navigator.locks → null`; `runUnderLock gives up after 1.5 s`.
  - `appKeys.test.ts`: `retirement while writeAuthority, materializeStop or withdrawStop waits for the lock → nothing written, also after a new sign-in`; `a write whose origin token is not getToken() at call time writes nothing`; `check false inside the lock → 'changed'`; `writeAuthority replaces only the value it names` (`'changed'` otherwise, `'unavailable'` on a late lock); `a new id on every write`; `removeStop is synchronous and needs no lock`; `withdrawStop: listeners fired by the removal already see exemptFrame(appId) === frameId; another write first → key left absent, exemption ends with that write`; `materializeStop moves '' only with every other field as expected`; `classify: after a restart (fields from the stored key only) a dropped notifications grant under the same approval is a loss, an added one a gain, an equal one same`; `a throwing setItem removes the key and turns the store off` (also from `ensureAppKeys`, Review Focus 1); `no Web Locks: ensureAppKeys → 'unavailable', store off, removeStop still works` (Review Focus 2); `ensureAppKeys after a retirement or a concurrent key move → 'stale', nothing written`; `unreadable JSON reads as null`; `onAppKeysChanged fires for this tab's writes and for storage events of both prefixes`; `authorityOf sorts permissions; uninstalled, unapproved or not allowed → revoked; another granted set changes grantOf but not accessOf`; `hashToken without crypto.subtle → null, store off`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/sessionHash.test.ts src/features/apps/webLocks.test.ts src/features/apps/appKeys.test.ts` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): Stop and repair keys per app`.

### Task 5: The record store

**Files:**
- Create: `web/src/features/apps/savedStore.ts`, `web/src/features/apps/savedEligibility.ts`, tests beside them

**Interfaces:**
- Consumes: Task 2 (`appApproval`), Task 4.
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
export function deleteAppRows(appId: string | null, token: string | null): Promise<boolean>  // a reset; null = every app; false when not committed in 1.5 s, and then abandoned:
  // a late open or transaction start does nothing (an abandoned flag checked in every callback; a started transaction is aborted), and nothing is deleted unless getToken() is still token
export function eraseUnusable(ctx: { token: string | null; userId: string | null; sessionHash: string | null; now: number }): Promise<void>  // other user or session, a key not current (rechecked per row inside the transaction), expired, oversize; never called with an unknown hash while a token exists; inside the transaction, before any delete, getToken() must still be ctx.token (a signed-out sweep: still signed out), else it deletes nothing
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
export function entryOf(app: AppDto): AuthorityEntry                       // installed: isInstalled, approved: isApproved, approval: appApproval(app), allowed: allowedHere(app)
export function offlineOpenable(r: SavedRecord | null, ctx: { now: number; locked: boolean; keys: KeysNow }): boolean
export function matchesEntry(r: SavedRecord, e: AppDto): boolean         // installed, approved with r.approval, allowedHere, same permissions and granted, offline true
export function recordAsApp(r: SavedRecord): AppDto
```

- [ ] **Step 1: Write the failing tests** (`fake-indexeddb/auto`, fake timers):
  - `savedEligibility.test.ts`: `offlineOpenable field by field` (each of: suspect, another session hash, stop id or repair not current, `confirmedAt` 7 d + 1 ms old, in the future, `savedAt` 30 d + 1 ms old, `APPS` off, a non-global app with `APPS_USER_INSTALL` off, an `http://192.168.1.2` origin without `APPS_ALLOW_HTTP`, lock closed → false; all met → true); `originNeedsHttpAllowance` matches the Go cases (copy the table from `internal/model`); `matchesEntry` false on any differing field.
  - `savedStore.test.ts`: `putRecord refuses when stillCurrent turns false`; `putRecord erases every unusable row first`; `deleteRecordIf checks the row inside its transaction`; `readRecord deletes a row past 7 days without confirmation or 30 days since the save`; `renewConfirmedAt does not revive an expired, foreign-session or other-approval row`; `eraseUnusable deletes only unusable, expired or oversize rows`; `a retirement or a new sign-in while eraseUnusable waits for its transaction → nothing deleted` (also the signed-out startup sweep followed by a sign-in); `total over 10 MB drops the least recently saved app`; `markSuspect leaves a newer row alone and moves the repair key only with the mark`; `deleteAppRows reports false on a stalled transaction`; `a stalled deletion abandoned at 1.5 s, then a replacement save committed, then the deletion's open resumes: the replacement survives`; `a sign-out while the deletion waits: nothing deleted`; `reads give up after 1.5 s with 'unavailable'`; `an IndexedDB error turns the store off`; `opening uses database econumo-apps, never econumo`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/savedStore.test.ts src/features/apps/savedEligibility.test.ts` → FAIL.
- [ ] **Step 3: Implement** with raw IndexedDB as `web/src/lib/db.ts` does (no new dependency), one connection, `onversionchange` closes it. Size is UTF-8 bytes of `data`.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): A saved data store with the launcher entry`.

### Task 6: The app list: answers, stamp, kept list, attempts and drops

**Files:**
- Create: `web/src/features/apps/connectivity.ts`, `web/src/features/apps/listAnswer.ts`, tests beside them
- Modify: `web/src/features/apps/queries.ts` (`fetchAppsForSession`, `appListOptions`: `structuralSharing: false`, `retry` and `refetchInterval` off while `recoveryActive(client)`, the triggers at lines 70, 411, 439, 552-553 through `requestAppsRefetch`, `invalidateAppsAndNotices` bounded, `updateCachedApps` carries the stamp), `web/src/features/apps/useAppView.ts` (`useListOffline`, `useListRecovery`, `freshSince`, line 84), `web/src/features/apps/ApproveAppPanel.tsx` (lines 85, 98), `web/src/features/authserver/queries.ts` (bounded invalidations), `web/src/features/apps/answers.ts`, `web/src/features/apps/persist.ts`, `web/src/lib/queryPersist.ts` (`queueSession`, `fencedForWrite`, every restore return path of `withTransactionRestore`), `web/src/api/apps.ts` (`getAppList(opts: { timeout: number; signal: AbortSignal })`, every caller)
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
export function beginListAttempt(client: QueryClient): number
export function endListAttempt(client: QueryClient, attempt: number, gotResponse: boolean): void
export interface ListRecovery { retain(): () => void; offline(): boolean; subscribe(fn: () => void): () => void }
export function listRecovery(client: QueryClient): ListRecovery   // one per QueryClient (Decision 12): sticky offline, one schedule, ref-counted by mounted views
export function useListOffline(client: QueryClient): boolean                    // listRecovery(client).offline(): browser drop, an attempt ended without a response (at once), or 4 s without one; cleared only by an applicable success
export function recoveryActive(client: QueryClient): boolean
export function useListRecovery(client: QueryClient, active: boolean): void  // retains the client's one scheduler while active: refetchQueries(apps, { cancelRefetch: false }) on LIST_RECOVERY_DELAYS_MS
export function requestAppsRefetch(client: QueryClient): Promise<void>      // every apps refetch trigger (Decision 12); during recovery: invalidate with refetchType 'none', the scheduler fetches
export function notAppsDuringRecovery(client: QueryClient): (q: Query) => boolean  // predicate for the global invalidations
export function listRequestSerial(client: QueryClient): number                // ordering for freshness and the trailing fetch
export const INVALIDATION_WAIT_MS = 15_000
export function boundedInvalidate(client: QueryClient, filters: InvalidateQueryFilters): Promise<void>  // resolves at the latest after 15 s
// listAnswer.ts
export interface ListStart { token: string; at: number; dropSerial: number; keys: Map<string, { stop: StopValue | null; repair: string | null }> }
export type AppAnswerResult = 'applicable' | 'refetch' | 'inconclusive'     // per app, from Task 7's applyAnswer
export interface ListAnswer { session: string | null /* null without crypto.subtle (Decision 14) */; token: string; receivedAt: number; start: ListStart
  entries: ReadonlyMap<string, AppDto>; lossWrites: ReadonlyMap<string, Promise<LossWrite>>  /* Task 7's first pass */
  results: ReadonlyMap<string, AppAnswerResult> | null }  // null until published
export interface LossWrite { result: WriteResult; startMatched: boolean }  // startMatched: stop and repair were both still the start values immediately before the reduction
export function startListRequest(): ListStart
export function attachAnswer(list: AppDto[], answer: ListAnswer): void      // on the exact array the query function returns (Decision 6)
export function answerOf(list: AppDto[] | undefined): ListAnswer | null
export function lastAppliedAnswer(client: QueryClient): ListAnswer | null   // set on a non-manual success of an array carrying a ListAnswer; kept through setQueryData; never from a restored list; cleared by endAppsSession
export function publishResults(client: QueryClient, a: ListAnswer, results: ReadonlyMap<string, AppAnswerResult>): boolean  // only while a is still lastAppliedAnswer, a.token is getToken() and no drop since a.start; bumps the serial
export function useAnswerSerial(client: QueryClient): number                // useSyncExternalStore over publications
export type AnswerState = { state: 'pending' } | { state: 'inconclusive' } | { state: 'absent' } | { state: 'applicable'; entry: AppDto }
export function answerState(a: ListAnswer | null, appId: string): AnswerState  // Decision 6: 'absent' only for a published answer after the latest drop lacking the app or showing it revoked
export function whenSettled(client: QueryClient, appId: string, withinMs: number): Promise<AnswerState>  // waits while 'pending', following a newer selected answer
export function freshSince(client: QueryClient, mountedAt: number): boolean  // lastAppliedAnswer's start.at >= mountedAt (replaces the data-count test at useAppView.ts:81-84)
export function applicableEntry(a: ListAnswer | null, appId: string): AppDto | null  // answerState(…).entry when applicable
export function registerRestoredStamp(list: AppDto[], session: string): void
export function carryStamp(prev: AppDto[] | undefined, next: AppDto[]): void  // the session of prev (answer or stamp) registered on next
export function listSessionOf(list: AppDto[] | undefined): string | null     // answer's session or registered stamp (Decision 7)
```

- [ ] **Step 1: Write the failing tests**:
  - `connectivity.test.ts`: `an attempt with no response at 15 s is aborted and counts as a drop`; `an HTTP error is a response`; `useListOffline after 4 s without a response, and at once when an attempt ends without one`; `a 500 never sets it`; `offline → reconnect → 500 → success: offline until the applicable success, a 500 does not clear it`; `onlineManager offline moves dropSerial`; `useListRecovery refetches at 5, 10, 20, then every 60 s while active and stops when the last view releases it`; `the page and the settings dialog mounted together run one schedule` (request count asserted); `a polling observer (SidebarApps), a mount, a mutation invalidation, ApproveAppPanel's refetch and Try again during recovery start no extra request and cancel nothing`; `with no view owning recovery, appsRetry and polling run as today`; `Try again (AppViewBody, AppsSettingsPage), ApplicationLayout's and refreshRestoredQueries' global invalidations, focus and reconnect during recovery start no apps request`; `a view mounting during a sidebar request started before it gets a trailing fetch and becomes fresh from it`; `the 4 s fallback opens a view offline without moving dropSerial; a running frame stays online`; `recovery never cancels an attempt inside its 15 s, with and without cached data` (request start times asserted); `while recovery is active the query's retries and 60 s polling do not run`.
  - `queries.test.tsx` (msw): `appsRetry stays finite` (the existing "ends in an error after two retries" still passes); `a pending install, uninstall and revoke awaiting their invalidations settle within 15 s while the server hangs` (abort-aware handler; apps, notifications and connected apps); `a received answer is processed even when the query is cancelled` (the transport has its own `AbortController` for the 15 s limit, not the query's signal).
  - `listAnswer.test.ts` (a real `QueryClient`, two different answers): `the applied answer follows the second fetch` (its entries, session and start); `a mutation's setQueryData keeps lastAppliedAnswer`; `results published after a drop, a session change or a newer answer are discarded`; `a component re-renders when results are published` (pending → applicable); `a 'refetch' result and a pre-drop answer read 'inconclusive', not 'absent'`; `whenSettled follows a newer answer selected while pending`; `freshSince ignores setQueryData`; `overlapping fetches: a cancelled fetch completing before or after the successful one, with identical or different contents, never lends its metadata`; `setQueryData changes neither the answer nor its entries`; `token replaced while the request runs → SessionChangedError, no answer`; `an answer started before a drop is not after the latest drop`.
  - `persist.test.ts` / `queryPersist.test.ts`: `stored apps entry carries econumoSession captured at enqueue and no launcherText, in both the localStorage snapshot and putSnapshot`; `restore drops an apps entry whose stamp is missing or another session's, after choosing between the two stores`; `a restored list never yields appliedListAnswer`; `restore, an unrelated cache update persists, restore again: the launcher list survives`; `mutation → failed refetch → persist → restart: the list is restored`; `no ListStart token in either store`; `a successful list, then a poll failing while retried and failing for good: both snapshots hold the list, no Authorization header, no error`; `restored in a new client the launcher shows the app`; `hasNotifications stays false`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/connectivity.test.ts src/features/apps/listAnswer.test.ts src/features/apps/queries.test.tsx src/features/apps/persist.test.ts src/lib/queryPersist.test.ts src/features/apps/SidebarApps.test.tsx` → FAIL.
- [ ] **Step 3: Implement.** `isHeldBridgeList` becomes `isHeldList` for the bridge list and `queryKeys.apps`. `listRecovery`'s offline flag is `AppView`'s new source (there is no existing stalled flag). Every trigger named in Decision 12 is rewritten to `requestAppsRefetch`. `queueSession` also records `listSessionOf(the cached apps array)`; `fencedForWrite` writes it as `econumoSession`; every restore path filters, then `registerRestoredStamp` on the hydrated array.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): Trusted list answers and a kept list`.

### Task 7: Authority changes and the deletion table

**Files:**
- Create: `web/src/features/apps/authority.ts`, `authority.test.ts`
- Modify: `queries.ts` (`fetchAppsForSession`, `useAppMutation` extends its existing `AppSession` context (`queries.ts:221-285`) to `AppMutationContext` with both key snapshots and keeps its session guards; the uninstall, revoke and issue-code request wrappers apply negative evidence (`applyRemoval`, `applyRefusal`, `applyCodeAnswer`), every app mutation's `onSuccess`, `useAppUninstall`; `useSetAppNotify`'s cached no-op result at `queries.ts:480-482` applies nothing), `answers.ts`, `session.ts` (`installAppsSessionListener`), `launcherStore.ts` (overrides bound to a stop id), `AppFrameHost.tsx` (compiles against the new signature with `readStop(appId)?.id ?? null` read at the call; Task 9 replaces it with the pinned id), `SidebarApps.tsx` (listed text only from an applicable answer), `web/src/features/authserver/queries.ts` (`useRevokeConnectedApp`), `web/src/main.tsx`
- Test: `authority.test.ts`, `queries.test.tsx`, `session.test.ts`, `launcherStore.test.ts`, the Connected apps test; the `setLauncherOverride` callers `web/src/api/client.test.ts:679`, `web/src/features/auth/LogoutPage.test.tsx:168`, `SidebarApps.test.tsx:152` onward and `queries.test.tsx:222-223,263,377` take the stop id; the remaining `{}` uninstall fixtures answer `{appId, approval}` (moved here from Task 11)

**Interfaces:**
- Consumes: Tasks 2, 4, 5, 6.
- Produces:

```ts
// queries.ts: the existing AppSession guards stay; the context gains the key snapshots
export interface AppMutationContext extends AppSession { keys: Map<string, { stop: StopValue | null; repair: string | null }> }
export function mutationContext(appIds: string[] | 'all'): AppMutationContext   // 'all' when the id is not known before the request (install by address, Connected apps revoke)
// TanStack's onMutate result never reaches mutationFn (queries.ts:258-270), so the context is captured inside the request wrapper, right before the request,
// and handed to both the wrapper's own negative evidence and onSuccess (returned alongside the data); onMutate keeps returning currentSession() for the existing guards
export function withAppContext<TData, TVars>(ids: (v: TVars) => string[] | 'all', fn: (v: TVars, ctx: AppMutationContext) => Promise<TData>): (v: TVars) => Promise<{ data: TData; ctx: AppMutationContext }>
export function reduce(key: AuthorityFields, next: AuthorityFields): AuthorityFields  // the "negative write" column of the table below; never an addition
export interface PositiveCheck { token: string; startStop: StopValue | null; startRepair: string | null; ownReduction: string | null /* stop id this answer's first pass wrote, only when startMatched */; stillSelected(): boolean }
export function applyLosses(list: AppDto[], start: ListStart): ReadonlyMap<string, Promise<LossWrite>>
  // any HTTP answer, applied or not, in the query function before the cache sees it; the "negative" column for each app whose class is 'loss'
  // (or absent key with a revoked or missing entry), only while getToken() is start.token and accessOf(current key) equals accessOf(start key):
  // removeStop now (and clearLauncherOverride), then writeAuthority(appId, 'absent', reduce(key, next), { token: start.token }). Never writes an addition.
export function applyAnswer(answer: ListAnswer): Promise<ReadonlyMap<string, AppAnswerResult>>
  // applied answers only. Per app: awaits its lossWrites entry if any; then the "positive" column: writeAuthority(appId, base, next, { token: answer.token, check })
  // where check (inside the lock) requires getToken() === answer.token, the repair value still start's, no drop since start, the answer still selected
  // (lastAppliedAnswer), and the key still the start value, or this answer's own reduction when its LossWrite had startMatched (a reduction written over a key
  // another write had already moved proves nothing about the start state). 'written' → applicable; anything else → the loss stays, 'refetch' (a refetch is requested).
  // An app invalidated after start (invalidateAppAuthority's per-app epoch is newer than start.at) publishes 'inconclusive' and requests a refetch.
  // Store off (Decision 14): no writes; A is compared with the app's previous trusted authority (the last applicable entry) instead of a key: equal or gain → 'applicable',
  // loss → 'inconclusive'. Then publishResults.
export function applyEntryAnswer(client: QueryClient, entry: AppDto, ctx: AppMutationContext): Promise<void>  // permission, approval, manifest mutations: invalidateAppAuthority first, then both passes against ctx.keys with { token: ctx.token }
export function invalidateAppAuthority(client: QueryClient, appId: string): void  // bumps the app's authority epoch: its state reads 'inconclusive' (never 'pending', kept for work in progress),
  // its launcher override is cleared, a refetch is requested, and no answer started before the epoch can publish it 'applicable'
export function applyRemoval(client: QueryClient, removed: AppRemovalDto, origin: string | null, ctx: AppMutationContext): Promise<void>  // in the request wrapper, before onSuccess callers:
  // absent key → the revoked replacement (table row 2); a key whose approval equals removed.approval exactly (and its origin, when known) → removeStop, the revoked
  // replacement, invalidateAppAuthority; a key of another approval → nothing
export function applyRefusal(client: QueryClient, appId: string, refusal: AppRefusal, ctx: { token: string; access: string }): Promise<void>  // same rule as applyRemoval
export function applyCodeAnswer(client: QueryClient, appId: string, approval: string, ctx: { token: string; effectiveApproval: string; origin: string; firstMaterialization: boolean }): Promise<void>
  // every successful issue-app-code answer, in the request wrapper, whether or not it is posted (spec lines 408-411), compared with the requesting frame's effective
  // approval and origin (not the key's): another non-empty approval → removeStop, revoked replacement, invalidateAppAuthority; exempt when firstMaterialization (an empty pin's first code)
export function materializeApproval(appId: string, approval: string, expected: AuthorityFields, token: string): Promise<'moved' | 'already' | 'refused' | 'unavailable'>  // materializeStop; 'already': the key holds that approval with the expected fields (another tab); 'unavailable': lock or storage failed
export function confirmedAt(appId: string, approval: string): number | null       // latest applicable answer's or posted code's receivedAt in which this approval stood; monotonic
export function renewConfirmations(src: ListAnswer | { appId: string; approval: string; token: string; at: number }): Promise<void>  // renewConfirmedAt (never backwards) for the originating session and approval; at = the server answer's receipt time
export function onConfirmed(appId: string, fn: (approval: string, at: number) => void): () => void  // a running frame moves its confirmation deadline (Task 9)
export function launcherTextHeld(appId: string): boolean                          // true from a stop move or invalidateAppAuthority until the next applicable answer
// launcherStore.ts
export function setLauncherOverride(appId: Id, text: string, stopId: string | null): void  // shown only while readStop(appId)?.id === stopId; null (store off): while its token is current and no invalidation came
export function clearLauncherOverride(appId: Id): void
```

**Authority transitions.** `K` is the current stop key (or absent), `A = authorityOf(entryOf(entry))` (revoked when missing, uninstalled, unapproved or not allowed here). The negative column runs for any HTTP answer, a removal, a refusal or a code answer; the positive column only for an applied answer (with `check`) or a mutation's own answer. Approval `''` in `K` is "not yet known": `''` → a non-empty approval is materialization, not a change. `reduce` keeps `K`'s approval and origin.

| Input (`K` → `A`) | Class | Negative write | Positive write |
|---|---|---|---|
| absent → eligible | gain | nothing | `A` |
| absent → revoked or missing (uninstall, revoke, refusal before any mount) | loss | `{approval: A.approval, origin: A.origin or '', permissions: [], granted: [], offline: false, allowed: false, revoked: true}` | nothing |
| live → revoked or missing | loss | `{...K, revoked: true}` | nothing |
| revoked → revoked | same | nothing | nothing |
| revoked → eligible, same or another approval (reapproved, reinstalled) | gain | nothing | `A` |
| live `X` → eligible `Y`, `X` and `Y` non-empty and different (replacement approval), or another origin | loss, then gain | `{...K, revoked: true}` | `A`, replacing that revoked value |
| live `''` → eligible `Y`, every other field equal (materialization by a code or the list) | gain | nothing | `A` (a code uses `materializeStop`) |
| live `''` → eligible `Y` with a permission, grant or `offline` removed (materialization from settings with a changed grant, `permissions.go`) | loss, then gain | `reduce(K, A)`: approval stays `''`, the intersections | `A` |
| live `X` → `X` with removals and additions (mixed) | loss, then gain | `reduce(K, A)` | `A` |
| live `X` → `X` with additions only | gain | nothing | `A` |
| live `X` → `X` with a permission or grant removed only | loss | `reduce(K, A)` (= `A`) | nothing (the reduction already equals `A`: same) |
| live `X` → `X` with `offline` true → false only | loss | `reduce(K, A)`: `offline: false` | nothing (same) |
| live `''` → eligible `Y` with additions only | gain | nothing | `A` |
| live `X` → `''` (the server lost the approval) | loss | `{...K, revoked: true}` | nothing |
| equal (also revoked → revoked) | same | nothing | nothing; the app is applicable |

The negative condition "accessOf(current key) equals accessOf(start key)" holds trivially for an absent key at start and now (row 2 applies). A negative-only row ends applicable once the reduction is written and equals `A`; otherwise as `applyAnswer` says. `classify(K, A)` returns the class column; `'loss, then gain'` is reported as `'loss'` by `classify` and gains in the positive pass. An entry equal to the key (an already revoked key included) moves nothing.

- [ ] **Step 1: Write the failing tests**, one per row of the spec's deletion table and the stop-key rules, each checking the record is unusable at once and erased later:
  - `losses move the stop key from any received answer`: each loss above → the old key gone at once, then a key with the reduced fields; the same from an answer the query library cancelled; an addition in a cancelled answer moves nothing; `a loss and an addition together from a cancelled answer → reduced only, the addition never written`; `a grant change under the same approval between start and answer does not block the loss`; `another approval in the key since start → the loss is not applied`; `a successful fetch: applyAnswer waits for its own loss write and gains from it, no second removal`; a repeated revoked or unapproved entry moves nothing; evidence for another session does nothing; a revocation before any mount creates a revoked key; `after a restart with no live list, a cancelled answer dropping notifications under the same approval is a loss, one adding it is not`.
  - `applyAnswer reports per app`: keys changed since start → that app `'refetch'`, others applicable; a late authority lock → `'refetch'`; a notification switch with an equal grant → `'same'`; `results` is null until every write finished; `setQueryData` and a restored list change nothing; `confirmedAt` moves only on applicable answers and posted codes; `store off (no crypto, no locks or full storage): no key written, every app applicable, no refetch`; `a component sees pending, then applicable, after the writes finish`.
  - `renewals`: an applicable answer renews `confirmedAt` of every current record with that approval, also of an app not opened in this tab, at the answer's `receivedAt`; never backwards; an expired or foreign row is not renewed; `onConfirmed` fires for a running frame.
  - `refusals`: `not_approved`, `manifest_changed`, `not_found`, `not_installed`, `not_for_server` → that app's key removed when `ctx.token` is still `getToken()` and `ctx.access` is the key's; `disabled` → every stop key removed.
  - `removals`: uninstall and revoke success remove the key only while its approval is exactly the returned one (and its origin, when known); `appId: ""` → nothing; another session → nothing.
  - `materializeApproval moves "" to the approval once, only with the expected fields` (already written by another tab → `'already'`; another grant meanwhile → `'refused'`); `the next list answer naming that approval classifies 'same'`.
  - `transitions`: one test per row of the table, through the negative pass alone (a cancelled answer) and through both passes.
  - `a reduction written over a key a mutation had already moved (AI withdrawn meanwhile) does not let the same answer's positive pass restore AI`; `an older selected answer publishing after a mutation's invalidation leaves that app inconclusive and requests a refetch`; `store off: a grant loss against the previous trusted authority is inconclusive`; `context captured in the wrapper reaches onSuccess`; `a code answer with another approval than the frame's effective one revokes; an empty pin's first code does not`.
  - `positive writes from a stale answer`: `a repair move, a grant change, a drop, a newer selected answer or a new session between start and the locked write → no positive write, the loss kept, 'refetch'`; `a mixed answer gains from its own reduction only when the positive checks pass`.
  - `store off`: `an earlier session-valid key is still removed by negative evidence; the app is inconclusive, not applicable, until a fresh answer`; `a permission mutation followed by a failed refetch leaves the app pending, not applicable`; `a token-bound launcher override is cleared by an authority change`.
  - `negative evidence in the wrapper`: `uninstall, revoke and a refusal before any mount leave a revoked key`; `a late code answer naming another approval, never posted, still revokes`; `removal with another approval than the key's moves nothing`.
  - `mutations`: `a permission mutation compares against the context's keys, not the current ones`; `install by address and Connected apps revoke snapshot every key`; `the existing AppSession guards still drop an answer of another session`; `useSetAppNotify's cached no-op answer moves nothing`.
  - `a stop move clears the launcher text` until the next applicable answer; `an override from a frame pinned to an older stop id is not shown`; `listed text comes only from an applicable answer`.
  - `erase at start and after a sign-in`: `main.tsx` starts `eraseUnusable` once the session hash is known (signed out: everything), before the router, never blocking it more than 1.5 s, and never with an unknown hash while a token exists; `onNewSessionHash` erases the previous session's rows; a session change in another tab ends the apps session as today; `sign-out during a write`: the put is refused inside its transaction.
  - `an expired session through the real 401 interceptor`: every stop key gone, records unusable.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/features/authserver` → FAIL.
- [ ] **Step 3: Implement.** `applyLosses` runs in the query function on any HTTP answer, before the cache applies it, and its map goes into the `ListAnswer`; `applyAnswer` from `answers.ts` on `success && !manual` of an array carrying a `ListAnswer`, then `renewConfirmations(answer)` once its results are published; a posted code renews through `renewConfirmations({ appId, approval, token, at })` (Task 9). Removals, refusals and code answers apply their negative evidence in the request wrappers, independently of posting and of `onSuccess`; writes use `writeAuthority`.
- [ ] **Step 4: Run** the same command → PASS. **Commit** `feat(apps): Withdraw saved data with the authority that saved it`.

### Task 8: The controller: async init, `save`, `online`, code attempts

**Files:**
- Modify: `web/src/features/apps/protocol.ts`, `frameController.ts`, `AppFrameHost.tsx` (wires the new deps with stubs: `initPayload` resolves `online` from `useOnline()` and `saved: null`; `onCode` resolves `'post'`; `codeStillValid` keeps today's grant comparison against the live entry (`AppFrameHost.tsx:215-228`) until Task 9, so the changed-grant tests at `AppFrameHost.test.tsx:574-602` keep passing; `onSave`, `onWithdraw` no-ops until Task 9; the controller is created from the transport binding, Decision 14)
- Test: `protocol.test.ts`, `frameController.test.ts`, and every synchronous-`ready` helper and assertion this task breaks (each awaits `init` after `ready`): `frameController.test.ts:75-118,127-159,442-468`; `AppFrameHost.test.tsx:171-214,241-301,353-354,369,427-428,458-608,790`, and its offline refusal and timeout assertions at `:874-907` (now an `error: 'offline'` answer and the 10 s offline limit); `AppPage.test.tsx:138-143,844-845,883-884,983-984`; the reload tests at `frameController.test.ts:169-263` and the refusal tests at `AppFrameHost.test.tsx:683-736` await `init` too

**Interfaces:**
- Consumes: Task 1 (shapes), Task 2 (`IssueAppCodeResultDto.approval`), Task 6 (`dropSerial`).
- Produces:
  - `protocol.ts`: `SAVE_MAX_BYTES = 1_048_576`, `CODE_REQUEST_TIMEOUT_MS = 15_000`; `InitPayload` gains `online: boolean` and `saved: { data: string; savedAt: string } | null`; `ShellMessage` gains `{econumo: 1; type: 'online'; online: boolean}` and `{econumo: 1; type: 'code'; codeChallenge: string; error: 'offline'}`; `AppMessage` gains `{type: 'save'; data: string | null}`.
  - `TransportBinding { frameId: string; appId: string; origin: string; token: string; userId: string; backend: string }` (immutable; `appId` is what `frameController.ts:136` sends to `issueCode`) replaces the grant-bearing binding in `createFrameController(binding, deps)` and in `handleMessage`'s check (`frameController.ts:180`); `deps.transportBinding(): TransportBinding | null` replaces `deps.liveBinding()` and returns null, synchronously, when the token, effective user or backend differ from the binding or the app lock is closed (the checks of `AppFrameHost.tsx:215-228`, without the grant).
  - `FrameControllerDeps`: `initPayload(): Promise<{ payload: Omit<InitPayload, 'online'>; candidate: DeliveryCandidate | null } | 'abort'>` (was synchronous; `online` is computed by the controller from `isOnline()` in the task that posts; `onInitPosted(candidate)` commits the delivery only after the actual post; `'abort'` only when an offline frame's delivery failed: `deliver` returned `'gone'`; online, lost eligibility yields `saved: null`); `onInitAborted(): void` (the host removes the frame and shows the forced offline notice); `initStillValid(): 'ok' | 'saved-null' | 'abort'` (synchronous final recheck: online a lost record → `'saved-null'`; offline the full offline eligibility of Task 10, else `'abort'`); `offlineMode(): boolean` (the ready limit is 10 s from frame creation, not the 20 s first-ready limit); `issueCode(req): Promise<IssueAppCodeResultDto>` (the host's wrapper applies refusal evidence itself, Task 9); `onCode(approval: string): Promise<'post' | 'refuse'>`; `codeStillValid(approval: string): boolean` (synchronous, Task 9); `onCodePosted(approval: string, receivedAt: number): void` (`receivedAt`: when `issueCode` resolved); `onInitPosted(candidate: DeliveryCandidate | null): void`; `isOnline(): boolean`; `onSave(data: string): void`; `onWithdraw(): void`; `onDrop(): void`.
  - `FrameController` gains `setOnline(online: boolean): void` and `noteDrop(): void`.
  - Shared types defined here (new `web/src/features/apps/savedTypes.ts`), used by Task 9: `Observed { savedAt: number; confirmedAt: number }`, `DeliveryCandidate { saved: { data: string; savedAt: string }; observed: Observed }`.

Order of operations:
- **`ready`**: new generation if needed; a `ready` while an `initPayload` of the same generation is pending is ignored (the reference client sends `ready` and repeats it once after 2 s, `READY_RETRY_MS`, `econumo-app.js:192-197`, within the 3 s of lock and read allowance). When `frameLoaded()` starts a new generation that carries a `ready` received before the load (today's ready-before-load rule, `frameController.ts:207-221`) while an `initPayload` is pending, the stale completion is discarded and the controller starts `initPayload` for the new generation itself, since the client may send no further `ready`. `await deps.initPayload()`; then, if the generation or window changed meanwhile, discard the completion silently (the newer generation runs its own). `'abort'` → `deps.onInitAborted()`, nothing posted. Else recheck the transport binding and `deps.initStillValid()`: `'saved-null'` posts `init` with `saved: null`, `'abort'` as above; post in the same task (no await between the last check and `postMessage`) with `online: deps.isOnline()` read then, then `deps.onInitPosted(candidate)` (`null` when downgraded to `saved: null`); mark `initDone`. A discarded or aborted completion commits nothing. An `authorize` before `initDone` is ignored (the reference client sends none before `init`).
- **`authorize`**: offline → `error: 'offline'` at once. Else a new attempt id, recorded as the outstanding challenge; `issueCode` with a 15 s deadline; on success recheck attempt id, generation, binding and connection serial, then `await deps.onCode(approval)`, recheck the same again plus `deps.codeStillValid(approval)`, then post the code and call `deps.onCodePosted(approval, receivedAt)` in the same task (nothing on `'refuse'` or a failed check). A timed-out or superseded attempt's success is dropped; its refusal still reaches the host wrapper, which applies it independently of the controller.
- **`noteDrop`**: an outstanding challenge is answered with `{type:'code', codeChallenge, error:'offline'}` and cleared (its attempt id is retired, so a late success is dropped); the code-since-drop flag clears.

- [ ] **Step 1: Write the failing tests**:
  - `parseAppMessage`: `save` with a string up to 1 MB of UTF-8 or `null` accepted; over 1 MB, a number, missing `data` → `null`.
  - `init waits for initPayload; a completion for an older generation is discarded silently and the newer one posts`; `ready repeated once after 2 s while initPayload waits → one initPayload, one init`; `initPayload 'abort' → onInitAborted, no init posted`; `initStillValid 'saved-null' online → init with saved null`; `'abort' offline at the last moment → no init, onInitAborted`; `authorize before init is ignored`; `offline mode: no ready within 10 s of creation, no load event → timed out`.
  - `messages need only the transport binding`: `ready`, `failed`, an offline `authorize` answer and `save(null)` are handled with a changed or absent live grant; a token, user or backend change, or the app lock closing, drops them; `the lock closes, or the user changes, while initPayload waits → no init`; `issueCode is called with the binding's appId`.
  - `delivery commits only after the post`: `a discarded completion, an abort and a 'saved-null' downgrade leave onInitPosted uncalled or called with null`; `online in init is read at the post`.
  - `a drop with an outstanding authorize posts error offline for that challenge; its late success posts nothing` (the shell message itself, not the reference client's rejection); `codeStillValid false after onCode → nothing posted, onCodePosted not called`.
  - Every synchronous-`ready` helper named under Files rewritten to await the async `initPayload` in this task, so Step 2's command covers the host tests too.
  - With the real reference client: `ready before load, then the load during initPayload → one init, for the new generation`; `no ready after the single retry: the carried ready still gets its init`.
  - `save before a code is refused`; `save after a drop needs a new code`; `save(null) after any code reaches onWithdraw, also offline and after a drop`; `save(null) before any code is ignored`.
  - `authorize while offline answers error offline at once, no issueCode`.
  - `attempt A times out at 15 s, B starts, A succeeds late → A dropped, B posted`; `A settles after unmount → nothing posted`; `onCode 'refuse' posts nothing`; `the frame changes during onCode → nothing posted`.
  - `setOnline posts online only after init and only on a change`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps/protocol.test.ts src/features/apps/frameController.test.ts src/features/apps/AppFrameHost.test.tsx src/features/apps/AppPage.test.tsx` → FAIL.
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
export interface FramePin { frameId: string; appId: string; userId: string; issuer: string; token: string; sessionHash: string | null
  fields: AuthorityFields                            // the authority at mount: authorityOf(entryOf(live entry)) online, the record's offline
  keys: { stop: StopValue; repair: string } | null   // null: no crypto, storage full or no locks → saving off; online sign-in and withdrawal still work (Decision 14)
  emptyApproval: boolean }
export function pinFrame(from: AppDto | SavedRecord): Promise<FramePin | 'stale'>   // without a session hash, or ensureAppKeys 'unavailable': sessionHash or keys null (saving off); 'stale' (ensureAppKeys 'stale'): the mount is abandoned and retried from the current state
// Observed and DeliveryCandidate come from savedTypes.ts (Task 8)
export interface SavedFrame {
  readonly pin: FramePin | null
  readonly writer: boolean
  readonly receivedSaved: boolean        // a non-null saved was posted (Decision 3)
  readonly savedString: boolean
  readonly initialObserved: Observed | null  // the row read at mount, recorded when the read finishes, whether or not ready ever comes
  readonly observed: Observed | null     // delivered ?? initialObserved: what a level-2 suspect mark targets
  readonly delivered: Observed | null
  deliver(answer: ListAnswer | null): Promise<DeliveryCandidate | null | 'gone'>  // 'gone' offline only; online waits whenSettled(app, within the lock+read allowance) first
  commitDelivery(c: DeliveryCandidate | null): void  // called by onInitPosted: only now do delivered and receivedSaved change
  readonly approval: string              // the pin's, or the first approval materialized for an empty pin; kept for later codes and reconnects (the frame's effective identity)
  confirmDeadline(): number              // min(confirmedAt + 7 d, delivered.savedAt + 30 d); moved forward by onConfirmed for this session and approval, never past the saved-data age; enforced only while the frame is offline
  canSave(): boolean       // onlineManager.isOnline() read synchronously; mounted; writer lock held; keys current; read finished; no usable row withheld; not emptyApproval;
                           // the live applicable entry after the latest drop has offline: true and equals the pin's authority; a code posted since that drop
  canWithdraw(): 'yes' | 'unavailable' | 'no'  // 'no': another session, or the stop key readable and its access differs from accessOf(pin with this.approval);
                           // 'unavailable': storage or repair key unreadable (removal still allowed, Decision 3)
  save(data: string): void                  // queueSave(pin, launcher, data, () => this.canSave())
  withdraw(): Promise<void>                 // withdrawStop(appId, frameId, pin.token) (exemption first), deleteRecordIf; never coalesced
  noteCode(approval: string): Promise<'post' | 'refuse'>  // Cut 3; may wait for materializeApproval (≤ 1.5 s); while the app's answer state is 'pending' it awaits
                                                          // whenSettled within what is left of the attempt's 15 s, so a poll in progress never costs the client its only attempt;
                                                          // 'absent' → 'refuse' and the host removes the frame; 'inconclusive' → 'refuse' and a refetch
  codeStillValid(approval: string): boolean // approval non-empty and === this.approval; with A = {...pin.fields, approval: this.approval}: grantOf(A) equals grantOf of the stop key
                                            // (when keys exist) and of the live applicable entry after the latest drop; only for an originally empty pin is a live approval ''
                                            // read as this.approval (the amendment's substitution); never the popup's frozen grant
  noteCodePosted(approval: string, receivedAt: number): void  // the only place the code-since-drop flag is set; renews at receivedAt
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

`deliver` order: online, wait while the app's answer state is `'pending'` (`whenSettled`, within the same allowance; `'inconclusive'` or `'absent'` → `null`); wait for the save-lock decision (≤ 1.5 s), then re-read the row in its own transaction (≤ 1.5 s); build `saved` only if the row carries the pin's identity and keys, passes `recordCurrent` and `withinAge`, and (online) `matchesEntry` of the applicable answer's entry after the latest drop; return it as a candidate; `commitDelivery` records it as `delivered` and `observed` only once `init` was posted with it. A changed row during the lock wait is the row checked. The host's `initPayload` awaits `deliver`, maps `'gone'` to `'abort'`, and then rechecks binding before resolving. `AppFrameHostProps` gains `liveApp: AppDto | null` (the unfrozen entry of the applied answer; `null` offline), used by every saved-data check instead of the popup's frozen copy. The host's `issueCode` wrapper calls `applyRefusal` with the session and access captured at request start, before handing the error to the controller.

On `noteCode(approval)`: `''` → `'refuse'`; equal to `this.approval` → `'post'`; an empty pin's first code → with keys, `materializeApproval(appId, approval, pin.fields)`: `'moved'` or `'already'` → `this.approval = approval`, `'post'`; `'refused'` → `'refuse'`; `'unavailable'` → `this.approval = approval`, `'post'`, and this frame's keys become null (saving off, sign-in unaffected); without keys (Decision 14) → `this.approval = approval`, `'post'`. Another approval than a non-empty `this.approval` → `'refuse'` (the issue-code wrapper already applied that answer as negative evidence through `applyCodeAnswer`, posted or not, Task 7); the host then removes the frame and refetches the list. `appFrameKey` and the reconnect comparison use the frame's effective identity: a live approval equal to `this.approval` matches a frame pinned with `''`, so the empty-approval frame is not remounted by the list answer naming its approval. The controller calls `codeStillValid` right before posting (a permission switched under the same approval during `onCode` refuses) and `noteCodePosted` after it; authorization is recorded only there, and `noteCodePosted` calls `renewConfirmations({ appId, approval, token: pin.token, at: receivedAt })`; `onConfirmed` moves `confirmDeadline` (Task 10's expiry timer reads it).

The host's `transportBinding()` (Decision 14) reads only the frame id, app id, origin, token, user, backend and the app lock, so an offline frame (`liveApp` null) and a frame whose grant changed still receive `ready`, `failed`, offline `authorize` answers and `save(null)`; every authority check reads `liveApp`, never the popup's frozen copy. The host's launcher overrides go through `setLauncherOverride(appId, text, pin.keys?.stop.id ?? null)` (Task 7), so a frame whose stop moved cannot restore withdrawn text.

- [ ] **Step 1: Write the failing tests** (`fake-indexeddb`, fake locks):
  - `savedFrame.test.ts`: `only the frame that got the save lock saves`; `a frame that missed it never saves, also after the holder closed`; `deliver re-reads after the lock and returns null when the row changed to another identity`; `deliver withholds a suspect row`; `a read that gave up (1.5 s) → null and canSave false` (Review Focus 3); `emptyApproval: saved null, never saves, its first code 'post' and not removed by its own move; another approval than a non-empty pin's → 'refuse' and the stop key removed` (Review Focus 4); `withdraw from a non-writer, after a drop, offline and with keys null`; `the withdrawing frame stays after its own move (also offline): the same-tab removal and replacement notifications fire after the exemption is registered, and the frame keeps its original pin` and `is removed by a later write`; `canWithdraw: unreadable storage or repair key → 'unavailable' and withdrawal proceeds; a readable key with another access → 'no'`; `an empty pin materializes with the pinned fields, the code is posted, and the next list answer naming the approval keeps the frame online`; `materializeApproval 'already' → posted`; `a list and key both changed to another grant → the code is refused for this pin`; `a permission switched off during onCode under the same approval → nothing posted, no code-since-drop`; `the materialized approval is used by the next code and by a reconnecting frame`; `the next list answer naming the materialized approval does not remount the frame`; `a code with approval '' is refused`; `a non-empty pin is never matched by a live approval ''`; `materializeApproval 'unavailable' → the code is posted, saving off for this frame`; `with the shell's hashing failing (crypto.subtle present for the client's PKCE), without Web Locks and with full storage: a normal and a preinstalled app sign in online, saved null, no list refetch loop`; `the confirmation deadline follows a later applicable answer's receivedAt, never the saved-data age`; `deliver waits for pending results and follows a newer answer`; `a frame failing before ready while the mount read is delayed: once the read finishes, the suspect mark targets that row`; `a poll publishing 'pending' during onCode: the code is posted once results are applicable`; `an 'absent' answer removes the running frame`; `a save at the moment the browser goes offline, before dropSerial moved, is refused`; `confirmDeadline is not enforced online`; `a writer that can no longer save cancels its queued write and releases the lock`; `a moved stop key removes frames with receivedSaved or savedString; others stay`; `a moved repair key ends saving and removes no frame`; `full storage at pin → keys null, frame opens online, saved null, withdraw works` (Review Focus 1); `no Web Locks → canSave false, saved null` (Review Focus 2); `an answer from before the latest drop, or a setQueryData edit, does not enable saving`.
  - `savedWriter.test.ts`: `three saves in 300 ms → one put with the last data`; `rows of another session are erased before the write`; `a drop cancels the queued write`; `a put after a stop move is refused inside the transaction`; `stillMay false inside a delayed transaction (the frame disposed, or a drop, while the transaction waited) → no put`; `a string save from an app whose live entry has offline false is refused`.
  - `AppFrameHost.test.tsx`: `an offline frame receives ready and failed, and a save(null) after a permission change is a withdrawal`; `init.saved from a matching record only after an applicable answer since the mount`; `init.saved present as null with no record, and for an app with offline false`; `a refusal for attempt A applies after unmount`; `pagehide hides the frame; pageshow from the back-forward cache or visibilitychange to visible shows it only after session, lock, keys, approval and expiry checks`; `a permission switched off under the open settings popup: the old frame's save is dropped`; `deliver 'gone' offline → initPayload 'abort', frame removed, forced notice shown`; `a launcher override from a frame whose stop moved is ignored`.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps` → FAIL.
- [ ] **Step 3: Implement.** A new iframe (reset, Try again) gets its own `SavedFrame`.
- [ ] **Step 4: Run** the same command and `pnpm tsc -b` → PASS. **Commit** `feat(apps): One saving frame per app, delivering its saved data`.

### Task 10: Opening offline, the line above the frame, back online, the launcher

**Files:**
- Create: `web/src/features/apps/OfflineSavedLine.tsx`, `web/src/features/apps/useOfflineRecord.ts`
- Modify: `useAppView.ts` (`listOffline` from `useListOffline`, `useListRecovery`, `appFrameKey` without `page`, Decision 13), `AppViewBody.tsx` (`path ?? pinnedPage`, the default path pinned at mount), `AppPage.tsx` (the pending-route comparison at lines 75-80 uses `pinnedPage`), `AppFrameHost.tsx` (`mode`), `useFrameAttempts.ts`, `SidebarApps.tsx`, `web/src/components/OfflineNotice.tsx` (`force?: boolean`, `className` kept), `web/src/lib/metrics.ts`, `locales/*.json`
- Test: `AppFrameHost.test.tsx`, `AppPage.test.tsx`, `SidebarApps.test.tsx`, an msw suite `web/src/features/apps/offlineOpen.test.tsx` (real list fetch, for Review Focus 5), `web/src/lib/offline-notice-coverage.test.ts`

**Interfaces:**
- Consumes: Tasks 5 to 9.
- Produces: `useOfflineRecord(appId: string): { record: SavedRecord | null; loaded: boolean }` (dropped if session or keys changed while read; `loaded` with `null` after 1.5 s); `AppView.listOffline: boolean`, `AppView.pinnedPage: string` (Decision 13), `AppView.liveApp: AppDto | null`; `AppFrameHostProps.mode: 'online' | 'offline'`, `record: SavedRecord | null`; `OfflineNotice({ className?, force? })`; `METRICS.APP_OPEN_OFFLINE = 'appAppOpenOffline'` at the first `ready` of a frame mounted offline; `useOfflineLaunchers(): AppDto[]` (records passing `offlineOpenable` whose app the installed, visible list entries lack).

Copy (`apps.frame`, en): `offlineSaved`: "Offline. Saved {ago}. You can read but not change anything." (single braces, `web/src/app/i18n.ts:32-36`; `ago` from `Intl.RelativeTimeFormat` in the UI language).

| Event | Result |
|---|---|
| A frame mounted online is running and the connection drops (`dropSerial` moves; the 4 s opening fallback alone does not) | it stays; `online: false`; `authorize` answered `offline`; string saves stop; while offline its expiry follows `confirmDeadline()` (none delivered: it keeps running as today) |
| An answer after the latest drop showing the app `'absent'` | frame removed, the state the list gives |
| No frame, `listOffline` (browser offline, an attempt ended without a response, or 4 s without one), `offlineOpenable(record)` | host in `offline` mode from `recordAsApp(record)`: the line, `init.online: false`, `init.saved`; no owed reset runs; recovery refetches run |
| The same, not openable, or the read gave up | `OfflineNotice force` |
| An applicable answer after the latest drop showing the pinned identity (approval, permissions, granted, `offline`, allowed) | the same iframe: `setOnline(true)`, the line goes, `authorize` answered again; saving needs that new code |
| An applicable answer that differs | frame removed, stop key moved if the authority changed, the state the list gives |
| An HTTP error while offline (after the fallback or a reconnect) | offline view and record stay, recovery continues until an applicable success; a 401 ends the session |
| `savedFrame.confirmDeadline()` reached (from `delivered`, moved by later confirmations), without navigation | frame closed, the notice |
| No `ready` within 10 s of the offline frame's creation (also with no `load`, e.g. no worker) | the notice replaces the frame; record kept |
| A stop move for this app while offline | a frame that received a non-null `saved` or saved a string is removed with the notice (not the withdrawing frame, Decision 3); others stay |

- [ ] **Step 1: Write the failing tests**, one per row, and: `a list that hangs opens offline after 4 s; the request is aborted at 15 s, never earlier, and the next one starts at the first recovery point after the abort` (request start times asserted, with and without cached data) (msw handler that never answers and honours the abort, Review Focus 5); `a 500 does not open offline before the fallback`; `a request failing without a response opens offline at once` (spec lines 508-511); `offline → reconnect → 500 → success: the view stays offline until the success`; `offline mount after a restart from the record alone`; `app lock on: notice, no frame`; `a restored list marking the app uninstalled does not hide a usable newer record`; `the launcher shows an app from its record when the list lacks it, with no launcher text from a restored list`; `a record read for one identity, then the keys move before it resolves: no saved`; `an online frame going offline expires at offlineEndsAt(delivered)`; `APP_OPEN_OFFLINE once`; `the line renders "Saved 5 minutes ago"` (the interpolated text, not the placeholder); `a page-only change in the answer keeps the reconnecting iframe and sends no route` (Decision 13); `an offline frame with no load and no ready is replaced by the notice at 10 s`.
  - `mount freshness`: `a setQueryData success after the mount does not start a frame; only a non-manual success fetched after the mount does` (`freshSince`, Decision 6); `a page change while the popup holds a reported route: the comparison uses the pinned default, no history entry, no route sent`.
  - Existing `AppPage.test.tsx` updated: `:539-549` (a list failing with `Error('down')`, a missing response) answers with an HTTP error so it still tests the refusal path, plus a copy with the missing response, seeded with a usable saved record, that opens offline and still removes the frame on the authoritative refusal; `:265` (a list error) and `:286` (a failed first fetch with a cached list) split into an HTTP error (the failed state, as today) and a missing response (offline at once); `:579-597` (a changed page path remounts) becomes: a changed page neither remounts nor sends a route, changed grants still remount; `:456` (approving opens the app though the refetch after it fails) becomes: the app opens only after an applicable answer shows the approval; a failed refetch leaves the failed state.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/lib/offline-notice-coverage.test.ts` → FAIL. (`AppPage.tsx` keeps its literal `<OfflineNotice` marker, which `offline-notice-coverage.test.ts` scans.)
- [ ] **Step 3: Implement**, `offlineSaved` added to `locales/en.json` first (the rendered-text test needs it). One rendering place for the host in `AppViewBody`, so the iframe element survives the switch between modes; the line is a sibling above it. The online mount still needs a list fetched after this view's mount (`freshSince`).
- [ ] **Step 4: Run** the same command, `pnpm vitest run src/lib` and `pnpm tsc -b` → PASS.
- [ ] **Step 5: Translate** `offlineSaved` in the other 10 catalogues, each with `{ago}` in single braces; from the repository root `go test ./internal/test/i18ntest/` → PASS. **Commit** `feat(apps): Open an app offline from its saved record`.

### Task 11: Resets and suspect records

**Files:**
- Modify: `web/src/features/apps/useFrameAttempts.ts` (`startReset`), `AppFrameHost.tsx`, `AppPage.tsx` (the `onReset` fallback without a host), `queries.ts` (`useResetApp`, `oweResetOfListedApps`), `AppSettingsDialog.tsx`, `web/src/features/transactions/useFullReload.ts`, `locales/*.json`
- Test: `AppFrameHost.test.tsx`, `AppSettingsDialog.test.tsx`, `queries.test.tsx`, `useFullReload.test.tsx` (update the existing reset-failure and event tests)

**Interfaces:**
- Consumes: Task 5 (`markSuspect`, `deleteAppRows`), Task 4 (`moveRepair`, `moveAllRepairKeys`), Task 9 (`SavedFrame.observed`, `createSavedFrame(…, { autoReopen })`).

Reset order: `startReset('settings')` (today `useFrameAttempts.ts:148-160` calls `openFrame()` as soon as the code reset is `'done'`) runs the code reset and `deleteAppRows(appId, getToken())` (Task 5's signature) together and decides the reopen only after both settle, from the two outcomes kept apart: `resetAppAndRows(app): Promise<{ code: ResetResult; rows: boolean }>` in `queries.ts`. Rows not deleted within 1.5 s → the deletion is abandoned (Task 5) and, while the initiating token is still current, `moveRepair(appId)` before any reopen. The reopen follows `code` as today (`'done'` → reopen; failed and the app offline-capable → `reset_failed`); the popup reports success only when `code` is `'done'` and `rows` is true. The `AppPage.tsx` fallback (no host: `resetAppCode` alone today) and `useResetApp` use the same helper; combining only in `useResetApp` would be too late for the host path.

Resets read the effective offline state (`useListOffline(client)` or the browser offline), not browser connectivity alone, since the browser stays online while the list hangs: the manual Reset app button (`AppSettingsDialog.tsx:100`), the owed reset at open (`useFrameAttempts.ts:53`) and level 4, Clear the cache and reload (`useFullReload.ts:61-84`), are all held while it reads offline, so the only readable copy is never erased during the fallback. Level 4's repair moves run only while its initiating token is current, and its "reloading" toast is replaced by the failure message when the row deletion fails.

Copy (`apps.app`, en): `resetSavedHint`: "The data this app saved on this device is deleted too."

- [ ] **Step 1: Write the failing tests**:
  - `level 2 marks the observed row suspect` (the row read at mount, or the one delivered; no `ready` in time or `failed` online, from a frame whose session, stop and repair are current) and moves the repair key; `the automatic reopen gets saved null and, with a usable row withheld, never saves`; `the mark is bounded at 1.5 s and the reopen does not wait for it`.
  - `failed offline`: the notice, the observed row suspect, a reset owed for the next online open.
  - `Reset app deletes the app's rows and leaves both keys`; `shows resetSavedHint when a record exists`; `rows not deleted within 1.5 s: the repair key moves and the reset reports failure`; `success only when both the row deletion and the code reset succeeded`; `code reset done, row deletion stalled: no reopen before the repair key moved, then the reopen gets saved null`; `the same through the AppPage fallback without a host`; `a frame in another tab keeps working`.
  - `with the list hanging and the browser online: Reset app, an owed reset and Clear the cache and reload are held and the saved row stays`; `a sign-in during level 4 stops its repair moves`; `level 4 with a failed deletion shows the failure, not the success toast`.
  - `Clear the cache and reload deletes every app's rows`; `not committed within 1.5 s: every repair key present moves (apps absent from the list included) and the action reports failure`; keys and open frames stay.
  - `appReset fires when a reset starts` (spec lines 717-719: `source: 'auto'` at level 2, `'settings'` at level 3), not on its success; the code-reset lock wait stays 15 s. Existing `AppPage.test.tsx:892-893` and `:1247` (no `settings` event on a failed reset, the `auto` event lost on remount) and `queries.test.tsx:1111` (no event after a failed reset) are updated to the event at start.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/apps src/features/transactions/useFullReload.test.tsx` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command → PASS. **Translate** `resetSavedHint`; from the repository root `go test ./internal/test/i18ntest/` → PASS. **Commit** `feat(apps): Resets delete saved data; broken opens mark it suspect`.

### Task 12: Docs, the regression plan, review

**Files:**
- Modify: `docs/internals/embedded-apps.md`, `docs/internals/frontend.md`, `docs/regression-test-plan.md` (section 12d, 📱 marks), the spec ("Calls made here": Decisions 2 to 15; lines 207-212, the stop key's plain authority fields of Decision 4)

- [ ] **Step 1: Document.** Internals: the record and its fields, the two keys per app and who moves them, the save and authority locks, the session hash, `ListAnswer`, the deletion table and where each row is wired, the authority transition table of Task 7, `confirmedAt`, the offline gate and the table of Task 10, the list's attempts, drops and recovery, operator withdrawal (Decision 11). Frontend: the `econumo-apps` database next to `econumo`, the retired-session sign-out, persistence bound to the cache's session (Decision 15). Regression plan 12d: replace the item at about line 6295 ("an app page opened offline shows the offline notice and no app") with: opened before and saved → readable offline with the line; never opened or never saved → the notice. Add: open Checklists online twice, then offline (airplane mode 📱) → readable with the line; reload offline → still readable; sign out, sign back in, go offline → the notice; uninstall → the notice; Econumo hanging with the browser online → opens after about 4 s; back online → the line goes and ticking works; Reset app → the saved data is gone, a second tab keeps working; a preinstalled app's first open saves nothing, the second does; with Checklists saved and closed, remove only its service worker and code cache in the browser's application panel (not Reset app, which deletes the row), check that the `econumo-apps` row is still there, go offline and open it → the notice within about 10 s of the app page opening, in Safari, Firefox and the installed iPhone app 📱.
- [ ] **Step 2: Run** `make go-lint` and `cd web && pnpm lint && pnpm tsc -b && pnpm vitest run src/features/apps src/features/auth src/lib src/api`. **Commit** `docs(apps): Saved data and opening offline`. Then `agent-review`, a draft PR, ready once CI is green.

### Task 13: `econumo/skills`: `build-econumo-app`

**Files:** `skills/build-econumo-app/{SKILL.md, references/contract.md, references/local-testing.md, references/service-worker.md, assets/econumo-app.js, assets/econumo-app.d.ts, assets/app.js, assets/index.html, assets/econumo.json, assets/serve.py}` plus a new `assets/sw.js`, in `econumo/skills`, a feature branch from its own `main`, its own PR.

- [ ] **Step 1: Update** the contract (`init.online`, `init.saved` absent vs `null`, `online`, `save` and its `true`, `error: "offline"`, the 20 s code wait), copy `econumo-app.js` and `.d.ts` from Econumo's merge commit, the dials an author meets. The starter becomes an offline app: `econumo.json` gets `"offline": true` and `"page": "/app/"`; its page and routes move under `/app/`; `sw.js` scoped to `/app/` precaches the build (`cache: 'reload'`), registered with `updateViaCache: 'none'`; `serve.py` serves `/app/sw.js` with `Cache-Control: no-cache`, `econumo-reset.html` at `/.well-known/econumo-reset.html` (outside the worker's scope, `no-store`); under `/app/` an existing file first, and the page only for a navigation (`Accept: text/html`, no file extension), so a missing script is a 404, never HTML. The worker: install fetches the complete build list into a new versioned cache and fails the install if any entry fails; `activate` switches to it and deletes caches older than the previous one (the previous build kept for pages still open); `fetch` answers navigations with the cached `/app/index.html` and assets from the current build's cache, network on a miss (not stored); `/app/api/` and anything outside `/app/` pass through untouched; the starter (plain `connectEconumoFrame`, no package) tracks `online` itself from `init.online` and `frame.on('online')`; on `online: true` it calls `authorize` once for a fresh code before its next save (its refresh-token renewal at `app.js:32-44` keeps API calls working but cannot restore saving after a drop, which needs a code delivered after it); and calls `registration.update()` and the worker's self-check message only while online. The worker follows `references/service-worker.md` sections 5 and 8 as written: `skipWaiting()` on install; reads with `caches.match(request, { cacheName })`; the explicit online self-check refills a missing entry of the current build only from that build's list (never storing an arbitrary successful miss); the precache list fetches `/app/index.html` itself during install (a real request, served as a file by `serve.py`), and navigations are answered from that cached entry; and the kill switch is kept. It saves its one list with a schema number and withdraws on a confirmed loss. `local-testing.md` gains an offline pass (open twice, go offline, reload; a missing `.js` under `/app/` answers 404) and a reset pass: close the app, Reset app from Settings, then check in the browser's application panel that no worker and no cache remain for the origin before opening the app again (reopening registers it anew, so the check must come first). The review checklist gains: no token in `save`, a schema number, only confirmed data saved, `save(null)` on a confirmed loss, every write control disabled and no network call with `online: false`, a session start abandoned on `online: false`.
- [ ] **Step 2: Check** that the copied files equal `docs/apps/` (`sha256sum`); the starter opens offline in a local Econumo and passes the reset pass. **Commit**, push, draft PR; merge after Econumo's.

### Task 14: `econumo-apps`: the package and Checklists

In `econumo-apps`, a feature branch from its own `main`, synced from Econumo's merge SHA by the procedure in `packages/econumo-app/upstream/UPSTREAM.md` (copy, `SHA256SUMS`, the recorded commit hash, its own commit).

**Files:** `packages/econumo-app/upstream/*` (sync, `SHA256SUMS`), `packages/econumo-app/src/{session,connection,api,worker,bootstrap,testing}.ts`, `packages/ui/src/app/session.ts`, `apps/checklists/web/src/api/checklists.ts`, `apps/checklists/web/src/features/checklist/{queue.ts,dialogs.tsx,useItemEdit.ts,useTick.ts,ItemRow.tsx,DetailsSheet.tsx}`, `apps/checklists/web/src/pages/NewChecklistDialog.tsx`, new `apps/checklists/web/src/features/saved/{savedCopy.ts,savedCopy.test.ts}`, `apps/checklists/web/src/app/{mount.tsx,ChecklistsLayout.tsx}`, `apps/checklists/web/src/pages/{ChecklistsPage,TodayPage}.tsx`, `features/checklist/ChecklistPage.tsx`, `.claude/skills/{offline-econumo-app,style-econumo-app}`, `docs/architecture.md`, `docs/adding-an-app.md`

**Interfaces:**
- Consumes: Econumo's `docs/apps/econumo-app.js` (Task 1).
- Produces (package): `Econumo.offline(): boolean`, `Econumo.onOffline(fn: (offline: boolean) => void): () => void`, `Econumo.save(data: string | null): boolean`; `AppSession.renew()` rejects `Error('offline')` while offline; `SESSION_START_TIMEOUT_MS = 15_000`. Checklists: `savedCopy.ts` exports `SAVED_SCHEMA = 1`, `SAVED_BUDGET_BYTES = 900_000`, `readSavedCopy(saved: EconumoInit['saved']): SavedCopy | null`, `recordListAnswer(answer, requestedAt: number)` (entries with `removedSince(id, requestedAt)` are left out), `recordChecklistAnswer(id, answer, requestedAt)`, `noteOpened(id: string)` (the only writer of `openedAt`; until it, a checklist's contents stay in memory and are left out of the string), `dropChecklist(id: string)` (drops every copy, then `save(null)`), `removedSince(id: string, requestedAt: number): boolean`; `ChecklistQueue.dispose()` also empties `state.entries`, makes `push()` a no-op, and `queueFor` evicts the disposed queue (`queue.ts:387-393` keeps it today), so neither a later `flush()` nor a pagehide sends anything and a re-shared checklist gets a fresh queue. Deadlines through both package layers: `ApiClient.fetch(path, init?, opts?: { deadlineMs?: number })` (`api.ts:94-96`) passes `opts` to `authedFetch(session, input, init, fetchImpl, opts?)` (`session.ts:173`), keeping the injected `fetchImpl` and the existing network-error classification; a fresh deadline starts after each authorization (the first token and every renewal before a retry) and covers reading the body. Checklists' `call()` (`api/checklists.ts:25-30` starts its 15 s signal before authorization today) passes `deadlineMs` instead of its own signal.

Checklists has no catalogues: new strings are inline English, as the app does today.

- [ ] **Step 1: The package.** `init.online` and the `online` message drive one `offline` state. While offline the shared transport refuses every request to the app's API (also with a token in hand); `renew()` rejects `Error('offline')` without retrying. The session start has a 15 s deadline over the fetch and the body: on timeout the pending start is cleared and a late success ignored; `online: false` abandons a start in flight; `online: true` starts a new one. After every await, `authedFetch` retries, the queue's `flush()`, session queries (`packages/ui/src/app/session.ts` included) and worker registration, check and `update()` recheck `offline` (all of them only on online opens). A reconnect's renewal answering `client_outdated` calls `failed()`, as `bootstrap.ts:52` already does for the initial renewal. `src/testing.ts`: the fake shell's `init` gains `online` and `saved`, and answers `authorize` with `error: 'offline'` while offline. Tests with the real upstream client: `a slow sign-in (12 s) followed by a first API request lasting 4 s: it succeeds`, `a renewal before a retry starts a fresh deadline`, `a body read past the deadline fails as a timeout`, `an injected fetch is still used`, with deadlines enabled (the current test mode disables them); `a rapid offline/online sends a new challenge`; `no request while offline, also with a token`; `a hung session-start body times out at 15 s and the next start works`; `a drop during worker registration skips the check and update()`; `a reconnect renewal answering client_outdated calls failed()`.
- [ ] **Step 2: The saved copy** (`savedCopy.ts`). One string `{v: 1, list: {at, data}, checklists: {[id]: {at, openedAt, revision, data}}}`. Fed by confirmed server answers only, before they are merged into any cache: the list answer, each checklist answer, each confirmed write in `queue.ts`, and the raw answers of create (`NewChecklistDialog.tsx`), rename and membership changes (`dialogs.tsx`) and list reorder (`moveChecklist`). Every list answer first drops the checklists it omits (`dropChecklist`), also while moves are pending or superseded and from an intermediate reorder answer; only then does the `listMoves` rule (`api/checklists.ts:82-87,103-107`) decide whether its order is recorded. `openedAt` is set only by `noteOpened(id)`, called when a checklist page mounts; pointer-down prefetch and Today writes keep their contents in memory only, and the string holds contents only of checklists with an `openedAt` (spec lines 693-695, 779-780). Order as `newer()`/`keepNewer()`: an older revision never replaces a saved one; `unchanged` renews only the matching revision. A missing part or one of another revision is fetched in full. The list is budgeted first: if its serialized form alone exceeds 900 000 UTF-8 bytes, it is saved reduced (per entry: id, name, revision and counts, no member details); if that still exceeds the budget, nothing new is saved and `save(null)` is sent, so offline shows "Open this app online once to update its saved data" rather than an old copy. Then checklists, most recently opened first, until 900 000 UTF-8 bytes in all; parts over 30 days dropped. Only a checklist-level absence (the list omits it, a 404 on the checklist, a confirmed leave or delete) removes its part: `dropChecklist` clears the saved string, the detail and list caches, the agenda, `TodayPage`'s `kept` rows and `sheetItem`, then sends `save(null)` at once; every response (list, reorder, queue `run()` after its await, detail, agenda) is checked with `removedSince` before it touches any cache. Confirmed absence is handled at the API boundary, only from a server 404 answering a checklist endpoint that names that checklist (detail, prefetch, item writes, connections and membership operations, a queued write — `queue.ts:296-300` only refreshes today — or a `flush()` keepalive answer, `queue.ts:105-114` ignores answers today), never from an `ApiError` made from a session-start failure (`api.ts:84-103` copies its status; the package marks those `source: 'session'`) and never from `get-agenda`, which names no checklist; such answers and any ambiguous one are reconciled through a list fetch, which drops what it omits. A confirmed absence calls `dropChecklist`; a reorder 404 may concern `afterId` (`internal/checklist/repo/repo.go:443,492`), so it refetches the list and drops only what that list omits. The mounted `ChecklistPage` subscribes to removal and clears its observed detail and title (`ChecklistPage.tsx:41-48,91-98`). `dropChecklist` also disposes and evicts that checklist's queue, dismisses its pending Undo toasts (`useItemEdit.ts:158-163` and the repeating-item Undo of `useTick.ts:47-76`, both actions dropped), closes its detail sheet and editor, and `useItemEdit`'s save on unmount is skipped for a removed checklist. `frame.save` after each change. Tests: `a confirmed tick followed only by unchanged polls is in the string`; `a queued, unanswered write is not`; `an older revision does not replace a newer one`; `unchanged for another revision renews nothing`; `a part over 30 days is dropped`; `the budget counts UTF-8 bytes and keeps the most recently opened`; `a list over the budget is saved reduced; one still over it sends save(null)`; `create, rename, members and reorder answers reach the string`; `removal then a late detail answer, a late agenda answer and a successful queued write do not bring it back, and Today no longer shows its kept item`; `an item 404 removes nothing`; `a string with another schema number is not used`; `withdrawal with a pending list fetch, a pending reorder, an open editor and an Undo toast: none brings the checklist back, flush() sends nothing, the Undo does nothing`; `prefetch and a Today write do not change openedAt, and with spare budget the serialized string holds no contents of a never-opened checklist`; `an omission in a list answer during a pending move drops the checklist`; `a repeating item's Undo toast is dismissed on withdrawal`; `withdrawal, then pagehide: nothing sent; re-shared later: a fresh queue`; `a 404 on prefetch, on a queued write and on a flush answer drops the checklist and clears the open page and its title`; `a reorder 404 for a deleted afterId drops nothing until the list omits it`; `a saved part of another revision than the list entry is fetched in full`.
- [ ] **Step 3: Opening with `saved`.** Both modes render the list and saved checklists from `saved` before sign-in finishes; online, fresh answers replace them. Offline: a checklist not saved shows "Open this list online first"; contents older than their list entry show "Changed since. Go online to update"; another schema shows "Open this app online once to update its saved data" (with `ready` sent); Today shows "Available online" (Decision 10); every write control is disabled (`ItemRow.tsx` and `DetailsSheet.tsx` included); no request from mount (the timezone post), the layout's queries, polling, focus or pointer-down prefetch. The in-memory write queue of a frame mounted online pauses offline and resumes in order on `online: true`; so does the list-move chain (`listChain`, `api/checklists.ts:93-116`): a queued move waits instead of reaching the offline transport (which would reject it, decrement `pending` and lose it), checks `removedSince` for both ids before dispatch, and resumes in order. The move carries a validity check through authorization and retry: an offline rejection before dispatch (`Error('offline')` from the transport, also during a renewal) puts the move back at the head of the chain without touching `listMoves.pending`; only a server answer or a confirmed refusal settles it. Tests: `zero API calls through mount, navigation, polling and focus offline, also after a drop with a token in hand`; `a delayed online sign-in shows the saved list first`; `the queue resumes in order after online true`; `two list moves with a drop between them: both sent in order after online true, none lost`; `a drop during a renewal before a move is dispatched: the move waits and is sent once`; `withdrawal during a renewal: the queued move for that checklist is dropped`; `a session-start failure with status 404 drops nothing`; `an agenda 404 drops nothing`.
- [ ] **Step 4: Run** in `packages/econumo-app` `pnpm test && pnpm lint && pnpm typecheck`, in `packages/ui` and `apps/share/web` `pnpm test` (the transport change reaches them), and in `apps/checklists/web` `pnpm test && pnpm lint && pnpm build`; skills `offline-econumo-app` (the saved copy rules) and `style-econumo-app` (disabled controls, the saved-data notices), `docs/architecture.md`, `docs/adding-an-app.md` (saving and `online: false` for a new app). **Commit**, push, `agent-review`, draft PR.

### Task 15: `econumo-apps` CI: the real shell in a browser

**Files:** `packages/saved-data-e2e` (new, beside `code-cache-e2e`), `pnpm-lock.yaml`, `.github/workflows/saved-data-e2e.yml`, `.claude/skills/run-app-in-local-econumo/SKILL.md`

- [ ] **Step 1: The job** builds Econumo from an input ref (default `main`) and Checklists from the branch, starts both, and runs Playwright with a persistent profile (`launchPersistentContext`) against the real shell. Positive controls: each case seeds a checklist with a known name and item through the API, opens it, and before any destructive step reads IndexedDB `econumo-apps` directly to confirm a committed save carrying that item (a case without it fails, not passes); the reconnect tick is confirmed from the server (the item read back through the API), not from the UI. Cases: open twice online, then a fresh navigation offline → readable with the line; browser closed and reopened offline → readable; Econumo's list and the app's API hanging (routes that never answer) with the browser online → opens after about 4 s; a late list answer that withdrew the approval → frame gone and the record unusable; sign out, also with `logout-user` held and the tab closed during it → no `econumo-app-stop:` key and no usable record (IndexedDB `econumo-apps` read directly), then sign in as a second user, go offline → the app page shows the notice; a second tab of the same app (the two `issue-app-code` HTTP responses, intercepted, name the same approval, and each tab's challenge receives the code answered for it; codes themselves differ per request, `appcode.go`) posts a valid save with distinct data while the first tab makes no change (no tick, no navigation, polling idle), and, after waiting past the 1 s coalescing, IndexedDB still holds the first tab's data; positive control: with the first tab closed, a fresh tab, the sole writer, posts the same payload and IndexedDB holds it; back online → a tick goes through; Reset app with the app closed in every tab (so no immediate replacement save can hide the result) → record gone, then a second tab opened afterwards works; missing worker: with the app closed, unregister only its worker and delete only its code cache through the DevTools protocol, assert the row is still usable, go offline, open the app and assert the notice within 10 s of the iframe's creation (the shell's offline limit).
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

## Review round 3

Codex round 3 (`/tmp/codex-plan5-final.md`, 2026-12-16): 8 of the 20 round-2 findings settled; the 12 partial ones and the 23 findings below were all taken, each checked against the code first. Nothing was rejected. No task was renumbered: moving the pieces fixed the order (finding 18).

1. Losses: one first pass in the query function returns per-app writes (`ListAnswer.lossWrites`) that `applyAnswer` awaits and gains from; applied by session and current access, not an unchanged key; `reduce` never writes an addition; absent-key revocation, materialization and mixed cases spelled out (Task 7).
2. `writeAuthority`, `materializeStop`, `withdrawStop` write only while the token captured at the call is current; `eraseUnusable` rechecks its session inside the transaction, startup sweep included (Tasks 4, 5).
3. First code: `'moved'`/`'already'` post, `'refused'` refuses; `codeStillValid` compares the pinned fields with the materialized approval substituted, against the key and the live entry (Task 9).
4. Online authorization without crypto, locks or storage: no hash or keys, saving off, every app applicable with no refetch loop, `pinFrame` never null (Decision 14, Tasks 6, 7, 9).
5. Transport binding (frame id, origin, token, backend) apart from authority; offline frames handle `ready`, `failed`, offline answers and `save(null)`; the offline stop-move row qualified (Decision 14, Tasks 8, 9, 10).
6. Persister fenced by the owner captured at queue time for the whole snapshot, both paths; real-persister test with throttle timers (Decision 15, Task 3).
7. `lastAppliedAnswer` per `QueryClient`, kept through `setQueryData`; `carryStamp` keeps the persistence stamp through mutation updates (Decisions 6, 7, Task 6).
8. `publishResults` with rechecks and a subscribed serial; `answerState` tells pending from absent; renewal from published results and posted codes with the answer's `receivedAt` (Tasks 6, 7, 9).
9. `MutationStart` snapshot, `entryOf(AppDto)`, `accessOf` called with one object, the `useSetAppNotify` no-op excluded, unknown origin compares the returned approval (Tasks 5, 7).
10. Stale init completions discarded silently, online loss → `saved: null`, abort only for failed offline delivery, repeated `ready` ignored while init is pending (Task 8).
11. One recovery scheduler per `QueryClient`, ref-counted; sticky offline cleared only by an applicable success; a missing response opens offline at once (spec 508-511) (Decision 12, Tasks 6, 10).
12. One 10 s elapsed budget from retirement, desktop hand-off included; push helpers recheck after every await; `operations.test.ts` drops the active token first (Task 3).
13. Repeating-item Undo dismissed; disposed queues evicted and inert (Task 14).
14. Omissions processed before the `listMoves` filter, intermediate reorder answers included (Task 14).
15. Unopened checklists stay in memory until `noteOpened`; the string holds only opened ones (Task 14).
16. API deadline starts after the token; tested with deadlines on; `ItemRow.tsx`, `DetailsSheet.tsx` disabled offline (Task 14).
17. `endpoints_test.go:238,274`, `apps.test.ts:44-46`, the authserver revoke fixtures (Task 2).
18. Task 7 no longer consumes Task 9's pin (reads the key at the call until Task 9); Task 8 migrates every synchronous-`ready` helper; the `setLauncherOverride` callers updated in Task 7.
19. Default path pinned at mount; `AppPage.test.tsx:579-597` reversed for page changes; no route sent (Decision 13, Task 10).
20. `deleteAppRows(appId)` everywhere; `resetAppAndRows` keeps code and rows outcomes apart; `AppPage.test.tsx:892-893,1247` updated (Task 11).
21. Offline ready limit 10 s from creation without `load`; regression case in Safari, Firefox, iPhone (Global Constraints, Tasks 8, 10, 12).
22. Starter tracks `online` itself; worker follows `service-worker.md` sections 5 and 8; no arbitrary misses stored; explicit precached page URL (Task 13).
23. English string before the rendered-text test; `UPSTREAM.md` sync; `packages/ui` and Share tests run (Tasks 10, 14).

## Review round 4

Codex round 4 (`/tmp/codex-plan6-final.md`, 2026-12-16): 10 of the 23 round-3 findings settled; the 13 partial ones and the 21 findings below were all taken, each checked against the code first. Nothing was rejected.

1. Persistence bound to the cache's own session (`bindPersistence`, `suspendPersistence` first in every session end), both write paths, `adopt` rechecks its owner inside the transaction; real-provider tests with a cross-tab sign-in and a delayed open. Pre-existing on `main` (the code in `queryPersist.ts`, `apps/session.ts`, `transactionStore.ts` is unchanged on this branch), fixed in Task 3 (Decision 15).
2. Explicit authority transition table (absent, revoked, reapproved, replacement, materialization by code and from settings with a changed grant, mixed, lost approval), one test per row through each pass (Task 7).
3. Positive writes carry the originating token and both start key values; `check` inside the lock (session, repair, drop, still selected, key = start or own reduction); otherwise the loss stays and the list is refetched (Tasks 4, 7).
4. Store off: negative evidence still removes keys and marks the app inconclusive; `invalidateAppAuthority` after authority mutations; token-bound overrides cleared (Decision 14, Task 7).
5. Transport binding keeps `appId`, `userId` and the lock check; tests for lock and user change during init (Decision 14, Task 8).
6. `pending` / `inconclusive` / `absent` / `applicable`; `whenSettled` before delivery; mount freshness from `ListStart.at` via `freshSince` (Decision 6, Tasks 6, 9, 10).
7. Effective identity in `appFrameKey`; substitution only for originally empty pins; empty code approval refused; `'unavailable'` materialization degrades to saving off; the no-crypto test is the shell's hashing only (Decision 14, Task 9).
8. Negative evidence in the request wrappers (`applyRemoval`, `applyRefusal`, `applyCodeAnswer`), exact approval matching, revoked replacement for absent keys (Task 7).
9. `requestAppsRefetch` for every trigger, client-scoped recovery functions, ordinary retries without a recovery owner; no stalled flag existed (Decision 12, Task 6).
10. `DeliveryCandidate` committed by `onInitPosted` after the post; `online` read at the post (Tasks 8, 9).
11. `receivedAt` carried to posting and renewal, monotonic; `confirmDeadline` moved by `onConfirmed` (Tasks 7, 9, 10).
12. `AppMutationContext` extends `AppSession` with both key snapshots; `'all'` when the id is unknown; guards kept (Task 7).
13. Push helpers take a caller predicate, `turnOffPush` unaffected; a timed-out push reads `[]` (Task 3).
14. Abandoned reset deletion does nothing late and checks its session; replacement-save test (Tasks 5, 11).
15. `listChain` pauses and resumes in order; two moves with a drop tested (Task 14).
16. Confirmed absence at the API boundary (prefetch, queued writes, flush answers); reorder 404 confirmed by the list; open page and title cleared (Task 14).
17. Deadline options through `ApiClient.fetch` and `authedFetch`, fresh per authorization, covering the body (Task 14).
18. The named tests migrated in Tasks 3, 8, 10, 11.
19. `AppPage.tsx:75-80` uses the pinned default (Decision 13, Task 10).
20. Missing-worker check without Reset app; real precache fetch of `/app/index.html`; second-writer code and sole-writer positive control (Tasks 12, 13, 15).
21. Each repository branches from its own `main`, synced by Econumo's merge SHA; Task 12 documents Decisions 2-15.

## Review round 5

Codex round 5 (`/tmp/codex-plan7-final.md`, 2026-12-16): 6 of the 21 round-4 findings settled; the 15 partial ones and the 17 findings below were all taken, each checked against the code first. Nothing was rejected.

1. Restore ownership: Task 3 builds on `bug/cache-persist-after-user-switch` (merged first) and verifies as acceptance checks both restore candidates owner-checked before selection (also signed out and when seeding rejects), the binding captured before and rechecked after the asynchronous restore, binding at bootstrap, local sign-in and the session-user recovery path (Decision 15, Task 3).
2. Bucket write sites listed and bound: `revisionTracking.ts:131,364,379`, `queryPersist.ts:64,142`, `transactionStore.ts:149`; a stale skip never reaches `guarded()`'s store-disabling path (Task 3).
3. An answer's own reduction substitutes for the start key only when both start keys still matched just before it (`LossWrite.startMatched`) (Tasks 6, 7).
4. Per-app authority epoch: invalidated apps read `'inconclusive'` (never `'pending'`), older answers cannot publish them applicable, a refetch is requested; without keys, losses are judged against the previous trusted authority (Task 7).
5. Table rows added: pure removal, `offline` true → false, `''` → `Y` with additions; absent-key revocation and equal/negative-only results stated; code answers compared with the frame's effective approval and origin, first materialization exempt (Task 7).
6. Context captured in the request wrapper (`withAppContext`); `client` and the originating token passed explicitly (`applyEntryAnswer`, `applyRemoval`, `applyRefusal`, `applyCodeAnswer`, `materializeApproval`); `ensureAppKeys` tells `'stale'` from `'unavailable'`; renewal names its token (Tasks 4, 7, 9).
7. Direct `refetch()` calls, global invalidations, focus and reconnect controlled during recovery; request serial and a trailing fetch for a view that joins a pre-mount request (Decision 12, Task 6).
8. The 4 s fallback only decides opening; running frames follow `dropSerial`; saves check online synchronously; `noteCode` waits for pending results within its budget; `'absent'` removes the frame; the confirmation deadline applies only offline (Decision 12, Tasks 9, 10).
9. `initialObserved` recorded at the mount read, apart from delivery; pre-ready failure tested (Task 9).
10. Resets (manual, owed, level 4) read the effective offline state; level 4 repair moves session-checked; its failure replaces the success toast (Task 11).
11. Enrollment's `replacedGone` and `turnOffPush` pass `() => current(ctx)`; LogoutPage passes `noNewSession` to `signOutPushLocal`; the deletion request's session captured before `DeleteDataPage.tsx:275` (Task 3).
12. Checklist absence only from a 404 of a checklist endpoint naming it, never from session-start errors or `get-agenda`; ambiguous answers reconciled by the list; moves survive an offline rejection during renewal (Task 14).
13. Shared types in Task 8; the stub keeps today's grant check; realistic approvals in fixtures (Task 2); uninstall fixtures moved to Task 7.
14. Migrations listed one line each in Tasks 3, 7, 8, 10.
15. The reference client retries `ready` once; a carried `ready` across `frameLoaded()` starts init for the new generation; tested with the real client (Task 8).
16. Starter authorizes afresh on reconnect; Checklists budgets the list first, reduced or `save(null)` when too large (Tasks 13, 14).
17. Approvals compared from the intercepted HTTP responses; the missing-worker deadline measured from iframe creation; the reset assertion run with the app closed (Task 15).

# App Data Deletion Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** When a user uninstalls an embedded app (or their account is wiped), Econumo asks the
app's server to delete the user's data through a stored, retried, confirmable request.

**Architecture:** A manifest field `dataDeletion` opts in. The event writes a row to
`oauth_app_data_deletions` inside the event's own transaction (never a separate one); a dispatcher in `authserver` claims rows
(the token hash is the lease), POSTs a one-time token to the app, and the app confirms the
token at `POST /oauth/app-data-deletion`, which returns the user id and origin. A row ends on a
2xx after a confirmation, or is given up. While a row is open for (user, origin),
`issue-app-code` refuses.

**Tech Stack:** Go (sqlc, SQLite + PostgreSQL), React SPA (vitest), i18n catalogues.

**Spec:** `docs/superpowers/specs/2026-12-21-app-data-deletion-design.md`

## Global Constraints

- Manifest field `dataDeletion`: `ValidAppPath` rules (may lie under `/.well-known`), and no `?` or `#`. Not a permission: no approval change.
- Request body exactly `{"econumo": 1, "type": "delete-user-data", "issuer", "clientId", "token"}`; token = `base64.RawURLEncoding` of 32 random bytes; stored only as hex SHA-256.
- Confirm answer 200 `{"id","user_id","origin","reason","requested_at"}` (`requested_at` RFC 3339 UTC); every refusal 400 `{"error":"invalid_request"}`; 429 when throttled; 404 while the OAuth server is off; form body only.
- `reason`: `uninstalled` | `user_deleted`.
- Delivery: 30 s timeout, no redirects, answer read ≤ 64 KB; schedule 1 min, 5 min, 30 min, 2 h, 6 h, then 12 h; give up after attempt 15; rows older than 30 days deleted always; lease 2 min; ≤ 10 rows per 30 s tick.
- Coded refusal `authserver.app_data_deletion_pending`, text "This app is still deleting your earlier data. Try again in a few minutes."
- Copy: uninstall "{name} will also be asked to delete the data it keeps about you."; account deletion "Apps you connected are asked to delete the data they keep about you."
- Migrations: version `20261229000000` on both engines (above every released one; `main` tops at `20261228000000`). `.sql` ASCII only; `;` on the statement's last line.
- Logs: deletion id, `client_id`, attempt, status code or a static error class. Never token, URL, user id.
- Every catalogue in `locales/` gets every new key.

## Review Focus

1. A malicious app relaying its genuine token and its own client id to another app: the confirmation must return the row's stored origin, also after the client was deleted or moved; Task 5 test `TestConfirm_ReturnsRowOriginAfterClientGoneOrMoved`.
2. Two dispatchers or a stale worker after the lease expired: every write after the claim is conditioned on the token hash; Task 5 test `TestDispatch_StaleLeaseCannotFinish`.
3. An app answering 2xx without confirming (SPA fallback page): row retried, not dropped; Task 5 test `TestDispatch_2xxWithoutConfirmRetries`.
4. Repeated uninstall of an official app (row already `uninstalled`): no second request; Task 3 test `TestUninstall_RepeatedAddsNoDeletion`.
5. OAuth server off for a while: the queue survives (only age-based cleanup); Task 5 test `TestDispatch_OAuthOffKeepsRows`.

---

### Task 1: Manifest field and AppView flag

**Files:**
- Modify: `internal/model/app.go` (`AppManifest`, `ParseAppManifest` validation)
- Modify: `internal/model/app_dto.go` (`AppView.DeletesData bool \`json:"deletesData"\``)
- Modify: `internal/authserver/apps.go` or wherever `AppView` is built (`viewApp`): `DeletesData = stored manifest DataDeletion != ""`
- Modify: `web/src/api/dto/apps.ts` (`deletesData: boolean`)
- Test: `internal/model/app_test.go`

**Interfaces:**
- Produces: `AppManifest.DataDeletion string \`json:"dataDeletion,omitempty"\``; `AppView.DeletesData`.

- [ ] **Step 1: Failing test** `TestParseAppManifest_DataDeletion`: `"/econumo/delete"` and `"/.well-known/econumo-delete"` accepted and kept; `"econumo"`, `"//x"`, `"/a?b"`, `"/a#b"`, `"/../x"` invalid; absent → `""`; a manifest re-marshalled keeps the field.
- [ ] **Step 2:** `go test ./internal/model/ -run DataDeletion` → FAIL.
- [ ] **Step 3:** Add the field; validate with `ValidAppPath(p) && !strings.ContainsAny(p, "?#")`. Set `DeletesData` in the view builder. Confirm the permission snapshot ignores the field (grep the snapshot code; add an assertion to the existing "offline is not a permission" test if one exists).
- [ ] **Step 4:** `go test ./internal/model/ ./internal/authserver/` → PASS; `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`, inspect diff (only `deletesData` added).
- [ ] **Step 5:** Commit `feat(apps): Read dataDeletion from the manifest`.

### Task 2: Storage (migration, queries, repository)

**Files:**
- Create: `internal/infra/storage/migrations/sqlite/20261229000000.sql`, `.../pgsql/20261229000000.sql`
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/oauth_server.sql`; run `sqlc generate` in `internal/infra/storage/sqlc`
- Modify: `internal/authserver/repo/{repo.go,sqlite.go,pgsql.go}`, `internal/authserver/repository.go`, `internal/model/` (new `AppDataDeletion` entity in `app.go`)
- Modify: `internal/test/wipeguard/*.go` (`handledLooseIDs["oauth_app_data_deletions.user_id"] = "must outlive the wipe: the app is asked to delete the user's data after it"`)
- Test: `internal/authserver/repo/datadeletion_test.go`

**Schema:** table per spec (`id, client_id, user_id, issuer, origin, url, reason, token_hash DEFAULT '', confirmed DEFAULT 0, attempts DEFAULT 0, next_attempt_at, claimed_until, created_at`), index `(next_attempt_at)`, index `(user_id, origin)`, partial unique index on `token_hash WHERE token_hash <> ''`. Column `oauth_app_installs.connected_origin TEXT DEFAULT NULL`; backfill `connected_origin = approved_origin` for `state='approved'` rows having an `oauth_grants` row with `approval_id IS NOT NULL` for the same user and client.

**Interfaces (Repository, all `ctx` first):**
- `InsertDataDeletion(d model.AppDataDeletion) error`
- `HasOpenDataDeletion(userID vo.Id, origin string) (bool, error)`
- `ClaimDataDeletion(now, leaseUntil time.Time, tokenHash string) (*model.AppDataDeletion, error)` — one due row (`next_attempt_at <= now AND claimed_until <= now AND attempts < 15`, oldest first), sets `token_hash`, `confirmed=0`, `attempts+1`, `claimed_until`; not-found error when none. SQLite: `UPDATE … WHERE id = (SELECT … LIMIT 1) AND claimed_until <= ? RETURNING *`; PostgreSQL: `FOR UPDATE SKIP LOCKED` in the subselect.
- `ConfirmDataDeletion(tokenHash string, clientID vo.Id, now time.Time) (*model.AppDataDeletion, error)` — sets `confirmed=1` where `token_hash=? AND client_id=? AND claimed_until > ?`, returns the row; not-found otherwise.
- `FinishDataDeletion(id vo.Id, tokenHash string) (bool, error)` — delete where `id` and `token_hash` and `confirmed=1`.
- `RescheduleDataDeletion(id vo.Id, tokenHash string, next, now time.Time) (bool, error)` — `token_hash=''`, `claimed_until=now`, `next_attempt_at=next` where `id` and `token_hash`.
- `GiveUpDataDeletion(id vo.Id, tokenHash string) (bool, error)`
- `PurgeDataDeletions(now, olderThan time.Time, issuer string) (int64, error)` — deletes `created_at < olderThan`, rows with `attempts >= 15 AND claimed_until <= now` (a crash on the last attempt), and, when `issuer != ""`, `issuer <> ?`.
- `SetConnectedOrigin(userID, clientID vo.Id, origin string) error`
- `model.OAuthAppInstall.ConnectedOrigin string` mapped by every install read; approval writes, `consent_required` resets and `SetInstallUninstalled` never touch the column.

- [ ] **Step 1: Failing repo tests** (via `dbtest.New(t)`, both engines in CI): insert → claim returns it with attempts 1; second claim before lease end → not found; confirm with wrong client → not found; confirm after `claimed_until` → not found; finish without confirm → false; stale lease: reclaim, CONFIRM the new attempt, then finish / reschedule / give up with the old hash → each false and the new attempt's row unchanged; reschedule clears hash; claim skips `attempts >= 15`; purge removes an exhausted row once its lease expired; purge by age and by issuer (empty issuer purges by age only); `HasOpenDataDeletion` true until finished; migration backfill sets `connected_origin` only for approved rows with an app grant.
- [ ] **Step 2:** `go test ./internal/authserver/repo/ -run DataDeletion` → FAIL.
- [ ] **Step 3:** Write migrations, queries (ASCII, `;` placement), `sqlc generate`, adapters, repo methods; wipeguard entry.
- [ ] **Step 4:** `go test ./internal/authserver/repo/ ./internal/test/wipeguard/` → PASS; `DBTEST_ENGINE=pgsql` run if `DATABASE_TEST_PGSQL_URL` is set, else leave to CI.
- [ ] **Step 5:** Commit `feat(apps): Store app data deletion requests`.

### Task 3: Connected origin, enqueue on uninstall, block codes

**Files:**
- Modify: `internal/authserver/token.go` (in `exchange`'s transaction, after `InsertGrant`, when `code.ApprovalID != nil`: `SetConnectedOrigin(code.UserID, c.ID, <approved origin of the install>)`)
- Modify: `internal/authserver/install.go` (`UninstallApp`)
- Modify: `internal/authserver/appcode.go` (`IssueAppCode`)
- Create: `internal/authserver/datadeletion.go` (`queueDataDeletion`, wake channel)
- Modify: `internal/shared/errs/codes.go` (`CodeAuthServerAppDataDeletionPending = "authserver.app_data_deletion_pending"`, also in the list), `locales/*.json` `errors.authserver.app_data_deletion_pending`
- Test: `internal/authserver/datadeletion_test.go`

**Interfaces:**
- Produces: `func (s *Service) queueDataDeletion(ctx context.Context, userID vo.Id, c *model.OAuthClient, in *model.OAuthAppInstall, reason string) error` (runs in the caller's transaction) — no-op unless `in != nil`, `in.State != uninstalled`, `in.ConnectedOrigin == current app origin`, stored manifest `DataDeletion != ""`; inserts with `issuer = s.Issuer()`, `url = origin + path`, `next_attempt_at = claimed_until = created_at = now`. `func (s *Service) WakeDataDeletions()` (non-blocking send on a buffered chan of 1), called after a commit that queued.
- Consumes: Task 2 repo methods; Task 1 `DataDeletion`.

- [ ] **Step 1: Failing tests:** `TestExchange_SetsConnectedOrigin`; `TestUninstall_QueuesDeletion_UserApp` (row with origin, url, reason `uninstalled`, client deleted, row survives); `TestUninstall_QueuesDeletion_GlobalApp`; `TestUninstall_NeverConnectedQueuesNothing`; `TestUninstall_NoDataDeletionFieldQueuesNothing`; `TestUninstall_RepeatedAddsNoDeletion`; `TestUninstall_MovedOriginQueuesNothing` (connected at A, app now at B); `TestIssueAppCode_RefusedWhileDeletionOpen` (coded `authserver.app_data_deletion_pending`, also for a new user app at the same origin); `TestIssueAppCode_AllowedAfterFinish`; `TestExchange_RefusedWhileDeletionOpen` (a code issued for another client at the same origin before the uninstall answers `invalid_grant`); `TestUninstall_ConnectedSurvivesApprovalLoss` (exchange → revoke → uninstall still queues); `TestUninstall_RollbackLeavesNoRow` (failing `after` step after the queue).
- [ ] **Step 2:** `go test ./internal/authserver/ -run 'DataDeletion|ConnectedOrigin|Uninstall_|IssueAppCode_'` → FAIL.
- [ ] **Step 3:** Implement. In `UninstallApp`'s `before` hook read the install row and the client (it already reads `in`); queue in `after` before `DeleteClient` / `SetInstallUninstalled`. Wake after `invalidateApp` returns nil. In `IssueAppCode`, check `HasOpenDataDeletion(userID, app origin)` before minting, inside its transaction; in `exchange`, for a code with `ApprovalID`, the same check under the user lock → `errInvalidGrant`.
- [ ] **Step 4:** `go test ./internal/authserver/ ./internal/test/i18ntest/` → PASS.
- [ ] **Step 5:** Commit `feat(apps): Ask an uninstalled app to delete the user's data`.

### Task 4: Enqueue on user wipe

**Files:**
- Modify: `internal/authserver/wipe.go` (new `QueueDataDeletionsForWipe(ctx, userID vo.Id) error`)
- Modify: `internal/server/glue_user_wipe.go` (interface + the step placed first in `steps`, so it runs before `DeleteAppsOwnedBy` and the cascade); no wake: the next 30 s tick sends it
- Modify: `internal/authserver/repository.go` (+ query `ListUserInstalls(userID)` if none exists)
- Test: `internal/authserver/wipe_test.go`, `internal/server/` wipe test

**Interfaces:** reuses `queueDataDeletion(..., "user_deleted")` per install row of the user (owned apps included, rows `uninstalled` skipped by the helper). Takes no client lock (reads only).

- [ ] **Step 1: Failing tests:** `TestWipe_QueuesDeletionForConnectedApps` (official + owned user app; both rows exist after the wipe, reason `user_deleted`, owned client gone); `TestWipe_SkipsUninstalledAndNeverConnected`; `TestWipe_RollbackLeavesNoRow`.
- [ ] **Step 2:** run → FAIL. **Step 3:** implement. **Step 4:** `go test ./internal/authserver/ ./internal/server/ -run Wipe ./internal/test/wipeguard/` → PASS.
- [ ] **Step 5:** Commit `feat(apps): Ask apps to delete a wiped user's data`.

### Task 5: Dispatcher

**Files:**
- Create: `internal/authserver/datadeletion_dispatch.go`
- Modify: `internal/server/services.go`, `internal/server/server.go` (`Workers.DataDeletions *appauthserver.DataDeletionDispatcher`, started where `Apps` is started in `serve`)
- Test: `internal/authserver/datadeletion_dispatch_test.go`

**Interfaces:**
- Produces (in `datadeletion.go`): `func (s *Service) ConfirmDataDeletion(ctx context.Context, token, clientID string) (model.AppDataDeletionConfirmation, error)` — hash the token, `repo.ConfirmDataDeletion`, any miss or malformed id → `ErrDataDeletionInvalid`; needs only the OAuth server enabled, not apps. `model.AppDataDeletionConfirmation{ID, UserID, Origin, Reason string; RequestedAt time.Time}` (origin and the rest from the row, never from the client).
- Produces: `NewDataDeletionDispatcher(s *Service, open *http.Client, guarded *http.Client) *DataDeletionDispatcher`; `(*DataDeletionDispatcher).StartPolling(ctx)` (ALWAYS starts, unlike the manifest refresher: the purge runs while OAuth or apps are off; tick 30 s and on `WakeDataDeletions`); `(*DataDeletionDispatcher).RunOnce(ctx) ` for tests. Clients: guarded = `safefetch.NewClient(Options{Timeout: 30s, AllowPrivate: <ECONUMO_APPS_ALLOW_HTTP as the manifest fetcher uses it>})` with `CheckRedirect` returning `http.ErrUseLastResponse`; open = same without the guard. Reuse the manifest fetcher's scheme policy for the URL.
- Backoff: `var dataDeletionBackoff = []time.Duration{time.Minute, 5*time.Minute, 30*time.Minute, 2*time.Hour, 6*time.Hour, 12*time.Hour}` (last repeats); `const dataDeletionMaxAttempts = 15`.

`RunOnce`: purge (always; issuer filter only while `s.Enabled()`); return unless `s.Enabled()` and apps are on; up to 10 times: new token → claim → choose client (open only if the client exists, `IsGlobal`, and its origin equals the row's) → POST JSON → 2xx: `FinishDataDeletion`; if it returns false (not confirmed) or non-2xx/error: give up when `attempts >= 15`, else reschedule `now + backoff[min(attempts-1, 5)]`. Error class for logs: `"timeout" | "blocked_address" | "network" | "status"`.

- [ ] **Step 1: Failing tests** with `httptest` servers and a fake clock: `TestDispatch_ConfirmedAndAnswered2xxDeletesRow` (the test server calls the confirm service method with the token from the body, then answers 204); `TestDispatch_2xxWithoutConfirmRetries`; `TestDispatch_5xxReschedulesWithBackoff` (next attempt +1 min, then +5 min); `TestDispatch_GivesUpAfter15`; `TestDispatch_StaleLeaseCannotFinish`; `TestDispatch_OAuthOffKeepsRows`; `TestDispatch_PurgesAfter30Days` (also while apps are off); `TestDispatch_RedirectNotFollowed`; `TestDispatch_UserAppUsesGuard` (loopback test server refused for a row whose client is not official, accepted for an official one with matching origin); `TestDispatch_BodyShape` (exact JSON keys, token 43 chars, no user id); `TestDispatch_StartPollingPurgesWithOAuthOff` (started with the OAuth server disabled, an expired row goes, a fresh one stays); `TestConfirm_ReturnsRowOriginAfterClientGoneOrMoved`; `TestConfirm_WorksWithAppsOff`. Guard tests use `httptest.NewTLSServer` with the test client trusting its certificate and private addresses NOT allowed: a row for a deleted or user client is refused (`blocked_address`), an official client whose current origin equals the row's is accepted, and one whose origin changed is refused. The confirmed-delivery test's server calls `svc.ConfirmDataDeletion` with the token from the body.
- [ ] **Step 2:** run → FAIL. **Step 3:** implement. **Step 4:** `go test ./internal/authserver/ ./internal/server/` → PASS.
- [ ] **Step 5:** Commit `feat(apps): Deliver app data deletion requests`.

### Task 6: Confirmation endpoint

**Files:**
- Modify: `internal/authserver/oauthhttp/handler.go` (`AppDataDeletionPath = "/oauth/app-data-deletion"`, `POST` only (server to server, no preflight); calls Task 5's `ConfirmDataDeletion`; form body only (`r.PostForm`, body capped at 64 KB), Basic auth ignored, every refusal written as exactly `{"error":"invalid_request"}` with no `error_description`; rate limit per client IP, scope `oauth_app_data_deletion`, 60/min, its own `ratelimit.Limiter` passed into `Handler`)
- Modify: `internal/web/router/router.go` (add the path to the OAuth list), `internal/server/services.go` (limiter)
- Test: `internal/authserver/oauthhttp/handler_test.go`, `internal/authserver/datadeletion_test.go`

**Interfaces:** renders Task 5's `model.AppDataDeletionConfirmation` as the spec's snake_case JSON with `requested_at` RFC 3339 UTC.

- [ ] **Step 1: Failing tests:** valid token + client → 200 with exact keys, `confirmed` set; wrong client → 400 `invalid_request`; unknown token, malformed id, token in the query string only, malformed form, oversized body, client id only in Basic auth → 400 with the body exactly `{"error":"invalid_request"}`; after the lease → 400; OAuth server off → 404; 61st call in a minute from one address → 429.
- [ ] **Step 2:** run → FAIL. **Step 3:** implement. **Step 4:** `go test ./internal/authserver/... ./internal/web/router/ ./internal/test/apiparity/` → PASS (regenerate goldens only if a golden covers `/oauth`).
- [ ] **Step 5:** Commit `feat(apps): Let apps confirm a data deletion request`.

### Task 7: SPA and copy

**Files:**
- Modify: `web/src/features/apps/AppsSettingsPage.tsx` (uninstall confirm adds `apps.…uninstallDeletesData` when `deletesData`)
- Modify: `web/src/features/apps/errors.ts` (`'authserver.app_data_deletion_pending': 'data_deletion_pending'`) and the frame-refusal text map that renders those kinds
- Modify: the Delete my data explain list (component rendering `delete_data.explain.*`): new `explain.apps` line
- Modify: `locales/*.json` (11) for the three new keys
- Test: `AppsSettingsPage.test.tsx`, `errors.test.ts`, `AppPage.test.tsx` (refusal shows the text), the delete-data page test

- [ ] **Step 1: Failing vitest tests:** uninstall dialog shows "Checklists will also be asked to delete the data it keeps about you." only when `deletesData`; a refused code with `messageCode: 'authserver.app_data_deletion_pending'` shows "This app is still deleting your earlier data. Try again in a few minutes."; the explain list shows the apps line.
- [ ] **Step 2:** `cd web && pnpm vitest run src/features/apps src/features/<delete-data dir>` → FAIL.
- [ ] **Step 3:** implement + translate (respect `locale-register`: de Sie, nl u, fr vous, pt European).
- [ ] **Step 4:** vitest → PASS; `pnpm lint`; `go test ./internal/test/i18ntest/`.
- [ ] **Step 5:** Commit `feat(apps): Tell the user an uninstalled app deletes their data`.

### Task 8: Documentation and regression plan

**Files:** `docs/apps.md` (manifest table row, new section "Deleting the user's data" after Installing: request, confirming, the app's checks, 2xx rule, the sign-in block; Identity section: the confirmation is the second proof of identity; Limits table), `docs/internals/embedded-apps.md` (server bullets: table, dispatcher, connected origin, code block), `docs/internals/user-deletion.md` (wipe queues requests), `docs/regression-test-plan.md` (uninstall of an app with `dataDeletion` → request delivered; reopen blocked meanwhile; account deletion), `docs/apps/econumo-app.d.ts` only if it types the manifest.

- [ ] **Step 1:** Write the docs. **Step 2:** `make go-lint` → PASS (OpenAPI docs fresh). **Step 3:** Commit `docs(apps): Document app data deletion`.

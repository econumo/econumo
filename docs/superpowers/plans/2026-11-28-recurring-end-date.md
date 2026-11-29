# Recurring End Date, Complete and Uncomplete Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Recurring transactions get an optional inclusive end date, complete automatically after their last payment, can be completed by hand from the row menu, and stay findable/editable/uncompletable in a collapsed "Completed" block in Settings.

**Architecture:** Soft completion: two nullable columns (`ends_at`, `completed_at`) on `recurring_transactions`. The model owns the rules (`Advance` completes past the end, `Complete`, `Uncomplete`); the service enforces "completed cannot be posted/skipped". The list API returns every template; the SPA filters active ones through one hook, and the budget projection skips completed rows and stops at `ends_at`.

**Tech Stack:** Go (sqlc, SQLite + PostgreSQL migrations), React 19 + TanStack Query + vitest.

**Spec:** `docs/superpowers/specs/2026-11-28-recurring-end-date-design.md`

## Global Constraints

- Wire fields are additive: `endsAt`, `completedAt` as `"2006-01-02 15:04:05"` or `null`; request `endsAt` in the same layout as `nextPaymentAt`.
- Update request: `endsAt` absent = keep stored value; `null` or `""` = clear. Create: absent/null/empty = no end.
- End-date comparisons are by calendar day (`year, month, day` of the wall-clock value), inclusive.
- New routes: `POST /api/v1/recurring/complete-recurring-transaction` and `POST /api/v1/recurring/uncomplete-recurring-transaction`, body `{id}`; both idempotent no-ops when already in the target state.
- New error code `recurring.completed` (catalogue `errors`, all 11 locales); create with end date before next payment fails on field `endsAt` with code `recurring.ends_before_next_payment`.
- Migration version `20261128000000` on both engines; `.sql` files ASCII only.
- New analytics keys `appRecurringComplete`, `appRecurringUncomplete` (no recurring events exist today; the spec's "reuse create/update events" has nothing to reuse, so end-date edits fire no event).
- Complete and Uncomplete are disabled offline (`useOnline`).
- Comments: only the non-obvious why (CLAUDE.md rule).
- Every i18n key in all 11 catalogues (`de en es fr it nl pl pt ru uk zh`); check each catalogue's register (de Sie, nl u, fr vous, pt European).

## Review Focus

1. Last payment falls exactly on the end date and `nextPaymentAt` has a time of day (e.g. `2027-03-15 09:30:00`, end `2027-03-15`): it must be due, projected and postable; completion happens only after posting/skipping it. → Task 1 test `TestAdvance_CompletesOnlyAfterLastPaymentOnEndDay`, Task 2 projection test.
2. An older SPA bundle sends update without `endsAt`: the stored end date survives. → Task 3 API test `TestUpdate_AbsentEndsAtKeepsStored`.
3. Post replay (same `Idempotency-Key`/id) of the final payment must not double-complete or error; and a post on an already-completed series answers `recurring.completed`. → Task 3 test `TestPost_CompletedSeriesRefused`.
4. Monthly series on day 31 with end date 2027-02-28: clamping gives Feb 28 as a payment, which is on the end date and counts. → Task 1 test `TestAdvance_ClampedLastPaymentCounts`.
5. A posted transaction whose template is completed: badge and "Ended {date}" row still render and open the series; it does not appear in Inbox, account virtual rows or search. → Task 6 tests.

---

### Task 1: Model rules

**Files:**
- Modify: `internal/model/recurring.go` (struct, `RecurringNewState`, `recurringFrom`, `Update`, `Advance`)
- Modify: `internal/model/recurring_projection.go`
- Test: `internal/model/recurring_test.go`, `internal/model/recurring_projection_test.go`

**Interfaces:**
- Produces:
  - fields `EndsAt *time.Time`, `CompletedAt *time.Time` on `RecurringTransaction` and `RecurringNewState`
  - `func (rt *RecurringTransaction) IsCompleted() bool`
  - `func (rt *RecurringTransaction) Complete(now time.Time)` — sets `CompletedAt` only if nil, bumps `UpdatedAt` only then
  - `func (rt *RecurringTransaction) Uncomplete(now time.Time)` — no-op if active; clears `CompletedAt`; if `EndsBeforeNextPayment()` also clears `EndsAt`
  - `func (rt *RecurringTransaction) EndsBeforeNextPayment() bool` — `EndsAt != nil` and the day of `EndsAt` < the day of `NextPaymentAt`
  - `func sameOrBeforeDay(a, b time.Time) bool` (unexported helper, calendar-day compare)
  - `Advance(now)`: after moving the date, `if rt.EndsBeforeNextPayment() { rt.Complete(now) }`
  - `Update(s, now)`: copies `s.EndsAt` (the service has already resolved keep/clear); if active and `EndsBeforeNextPayment()`, completes
  - `ProjectOccurrences`: returns nil for a completed template; stops before the first occurrence whose `DueAt` day is after `EndsAt`'s day

- [ ] **Step 1: Write failing tests**
  - `TestAdvance_CompletesOnlyAfterLastPaymentOnEndDay`: monthly, next `2027-02-15 09:30:00`, ends `2027-03-15 00:00:00`; `Advance` → next `2027-03-15 09:30`, `IsCompleted()==false`; `Advance` again → `IsCompleted()==true`, `CompletedAt` equals `now`.
  - `TestAdvance_ClampedLastPaymentCounts`: monthly, scheduled day 31, next `2027-01-31`, ends `2027-02-28`; first `Advance` → next `2027-02-28`, not completed.
  - `TestAdvance_NoEndNeverCompletes`.
  - `TestComplete_Idempotent`: second `Complete(later)` keeps the first `CompletedAt` and `UpdatedAt`.
  - `TestUpdate_EndBeforeNextPaymentCompletes`, `TestUncomplete_ClearsCompleted`, `TestUncomplete_NaturalEndClearsEndDate` (ended by reaching its end → `EndsAt` nil, active), `TestUncomplete_KeepsLaterEndDate` (stopped early → `EndsAt` kept).
  - `TestProjectOccurrences_StopsAtEndDay`: weekly from `2027-03-01 10:00`, ends `2027-03-15`, until `2027-04-01` → due dates `03-01, 03-08, 03-15` only.
  - `TestProjectOccurrences_CompletedProjectsNothing`.
- [ ] **Step 2: Run** `GOTOOLCHAIN=go1.27.1 /usr/local/go/bin/go test ./internal/model/ -run 'Advance|Complete|Uncomplete|ProjectOccurrences|Update_End'` → FAIL (undefined fields/methods).
- [ ] **Step 3: Implement** the Interfaces above.
- [ ] **Step 4: Run** the same command → PASS; then `go test ./internal/model/` → PASS.
- [ ] **Step 5: Commit** `feat(recurring): end date and completion rules in the model`.

### Task 2: Storage

**Files:**
- Create: `internal/infra/storage/migrations/sqlite/20261128000000.sql`, `internal/infra/storage/migrations/pgsql/20261128000000.sql`
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/recurring_transactions.sql` (select + upsert incl. both columns), regenerate with `sqlc generate` (config `internal/infra/storage/sqlc/sqlc.yaml`)
- Modify: `internal/recurring/repo/repo.go` (`Save`, `list` SELECT/Scan, `hydrate`), `internal/recurring/repo/pgsql.go` (conversion shim for the two nullable times)
- Modify: `internal/server/glue_budget_recurring.go` only if it filters/copies fields (check); `internal/budget/projected_read.go` needs no change beyond Task 1 (`ProjectOccurrences` handles completed/end)
- Test: `internal/recurring/repo/repo_integration_test.go`, `internal/budget/` projected tests (existing file holding upcoming tests)

**Interfaces:**
- Consumes: Task 1 fields.
- Produces: `Repository.Save/GetByID/ListByAccountIDs` round-trip `EndsAt`, `CompletedAt`.

SQL: SQLite `ALTER TABLE recurring_transactions ADD COLUMN ends_at DATETIME DEFAULT NULL;` and same for `completed_at`; PostgreSQL `TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL`. Keep `ListByAccountIDs` returning completed rows (the SPA needs them).

- [ ] **Step 1: Failing tests**: `TestRepo_RoundTripsEndAndCompleted` (save with both set, `GetByID` and `ListByAccountIDs` return equal values; save with nil returns nil); budget test `TestUpcoming_SkipsCompletedAndStopsAtEnd` (one completed template contributes nothing; one ending mid-month contributes only occurrences up to its end day).
- [ ] **Step 2: Run** `go test ./internal/recurring/repo/ ./internal/budget/ -run 'RoundTripsEnd|SkipsCompleted'` → FAIL.
- [ ] **Step 3: Implement** migrations, queries, regenerate, repo mapping.
- [ ] **Step 4: Run** the same → PASS; `DBTEST_ENGINE=pgsql` run of the repo test if a local PostgreSQL is available (recipe in memory `go-toolchain-env`), else leave to CI.
- [ ] **Step 5: Commit** `feat(recurring): store ends_at and completed_at`.

### Task 3: Service, DTOs, route

**Files:**
- Modify: `internal/model/recurring_dto.go`, `internal/recurring/{create,update,post,skip,usecase}.go`
- Create: `internal/recurring/complete.go`
- Modify: `internal/recurring/api/{handler.go,recurring.go,routes.go}` (swag block for the new handler)
- Modify: `internal/shared/errs/codes.go` (`CodeRecurringCompleted = "recurring.completed"`, `CodeRecurringEndsBeforeNextPayment = "recurring.ends_before_next_payment"`, add both to `AllCodes`), `locales/*.json` `errors.recurring.*`
- Test: `internal/model/recurring_dto_test.go`, `internal/recurring/api/recurring_endpoints_test.go`

**Interfaces:**
- Produces:
  - `RecurringTransactionResult` + `EndsAt *string \`json:"endsAt"\``, `CompletedAt *string \`json:"completedAt"\``
  - `CreateRecurringTransactionRequest.EndsAt *string \`json:"endsAt"\``
  - `UpdateRecurringTransactionRequest`, to tell absent from null: `EndsAt json.RawMessage \`json:"endsAt"\`` decoded by `func (r UpdateRecurringTransactionRequest) EndsAtChange() (set bool, value *time.Time, err error)` (absent → `set=false`; `null`/`""` → `set=true,nil`)
  - `Validate()` on both: `endsAt`, when a non-empty string, must parse with `datetime.Layout` (field `endsAt`, `common.invalid_format`)
  - `CompleteRecurringTransactionRequest{Id}` / `CompleteRecurringTransactionResult{Item RecurringTransactionResult}`; same pair `UncompleteRecurringTransaction...`
  - `func (s *Service) CompleteRecurringTransaction(ctx, userID vo.Id, req model.CompleteRecurringTransactionRequest) (*model.CompleteRecurringTransactionResult, error)` — write access as skip; `rt.Complete(now)`; save; returns item with labels
  - `func (s *Service) UncompleteRecurringTransaction(...)` — same shape, `rt.Uncomplete(now)`
  - post/skip: after `GetByID` + access check, `if rt.IsCompleted()` return `errs.ValidationError{Msg: "recurring.completed", MsgCode: errs.CodeRecurringCompleted}`
  - create: if `EndsBeforeNextPayment()` → field error on `endsAt`, code `recurring.ends_before_next_payment`
  - update: resolve `EndsAtChange` (keep when absent); `rt.Update(...)`; an update of a completed template keeps it completed (and `Update` must not complete-check a completed one again)
  - post result: unchanged shape (SPA invalidates the list, Task 5)

- [ ] **Step 1: Failing tests** (API level, harness in `harness_test.go`):
  - `TestCreate_EndsBeforeFirstPaymentRefused` (400, `errors.endsAt`)
  - `TestPost_LastPaymentCompletes` (ends = next payment's day; post → list item has `completedAt` non-null)
  - `TestPost_CompletedSeriesRefused`, `TestSkip_CompletedSeriesRefused` (message is `recurring.completed` rendered in en)
  - `TestComplete_CompletesAndIsIdempotent` (two calls, same `completedAt`; reader without write access → same error as skip)
  - `TestUpdate_AbsentEndsAtKeepsStored`, `TestUpdate_NullEndsAtClears`
  - `TestUpdate_CompletedStaysCompleted`, `TestUncomplete_Reactivates` (list shows `completedAt: null`; natural end → `endsAt: null`), `TestUncomplete_ActiveIsNoop`
  - DTO: `TestUpdateRequest_EndsAtChange` table (absent / null / "" / valid / malformed)
- [ ] **Step 2: Run** `go test ./internal/recurring/... ./internal/model/` → FAIL.
- [ ] **Step 3: Implement** the Interfaces; add en + 10 translations of the two error strings (en: "This recurring transaction has ended." / "The end date must be on or after the next payment.").
- [ ] **Step 4: Run** the same → PASS; `go test ./internal/test/i18ntest/` → PASS.
- [ ] **Step 5: Commit** `feat(recurring): end date, Complete and Uncomplete in the API`.

### Task 4: Goldens and docs

**Files:**
- Modify: `internal/test/apiparity/catalogue_recurring.go` (new scenario `recurring_end_and_complete`: create with `endsAt`, post last payment, list, update without `endsAt`, uncomplete, complete, post refused, uncomplete again, list)
- Regenerate: `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`; `make swagger`
- Modify: `docs/regression-test-plan.md` (recurring create/edit, Inbox Due, upcoming hints, Settings Completed block, Complete, Uncomplete, posted transaction "Ended" row; 📱 markers)

- [ ] **Step 1: Add scenario**, run `go test ./internal/test/apiparity/` → FAIL (missing golden; route guard demands a scenario for the new route).
- [ ] **Step 2: Regenerate** goldens + swagger; inspect the diff: existing recurring goldens gain only `"endsAt": null, "completedAt": null`.
- [ ] **Step 3: Run** `make go-test` → PASS.
- [ ] **Step 4: Commit** `test(recurring): goldens for end date and Complete; regression plan`.

### Task 5: SPA data layer

**Files:**
- Modify: `web/src/api/dto/recurring.ts` (`endsAt: string | null` on create DTO; `completedAt: string | null` on `RecurringDto`), `web/src/api/recurring.ts` (`completeRecurring(id)`, `uncompleteRecurring(id)`)
- Modify: `web/src/features/recurring/queries.ts`
- Modify: `web/src/lib/metrics.ts` (`appRecurringComplete`, `appRecurringUncomplete`)
- Test: `web/src/features/recurring/queries.test.tsx`

**Interfaces:**
- Produces:
  - `useRecurring()` unchanged: ALL templates (badge lookups, Settings)
  - `useActiveRecurring()`: same query, `select` = sorted + `completedAt === null`
  - `useCompleteRecurring()`: mutation; on success replace item, invalidate budget upcoming, `trackEvent(METRICS.appRecurringComplete)`
  - `useUncompleteRecurring()`: same, fires `appRecurringUncomplete`
  - `usePostRecurring()` and `useSkipRecurring()` additionally invalidate `queryKeys.recurring` after success (the last payment may have completed the series)
- [ ] **Step 1: Failing tests**: `useActiveRecurring` filters completed; `useCompleteRecurring` replaces the item with the returned `completedAt`; post invalidates the recurring query.
- [ ] **Step 2: Run** `cd web && pnpm vitest run src/features/recurring/queries.test.tsx` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(web): recurring end date data layer`.

### Task 6: SPA surfaces

**Files:**
- Modify: `useInbox.ts`, `DueRecurringSection.tsx`, `useGlobalSearch.ts`, `useAccountTransactions.ts` → `useActiveRecurring()`. `AccountPage.tsx` and `GlobalSearchDialog.tsx` keep `useRecurring()` for lookups by id.
- Modify: `web/src/features/transactions/ViewTransactionDialog.tsx`: new prop `recurringEndedAt?: string`; when set the row reads `{schedule} · {t('recurring.ended', {date})}` and still calls `onOpenRecurring`. Pass it from `AccountPage.tsx` (and `GlobalSearchDialog.tsx` if it renders the dialog) as the template's `completedAt`.
- Modify: `web/src/features/recurring/RecurringSettingsPage.tsx`: active list as today; below, a collapsed block `t('settings.recurring.completed_block', {count})` (closed by default, absent when 0) listing completed sorted by `completedAt` desc, each with "Ended {date}". Row menu (desktop dropdown and compact sheet): active = Post · Edit · Complete · Delete (Complete opens a confirm dialog with the spec's copy); completed = Edit · Uncomplete · Delete. Complete/Uncomplete disabled when `!online`.
- Modify: `web/src/features/recurring/ViewRecurringDialog.tsx`: completed → "Ended {date}" line, no Post/Skip footer buttons; shows "Until {date}" when `endsAt` set.
- Modify: `web/src/features/recurring/RecurringDialog.tsx` + `useRecurringForm.ts`: optional "Ends on" date field under Schedule with clear; form value `endsAt: string | null` (stored as `YYYY-MM-DD 00:00:00`); edit always sends `endsAt` (null when cleared).
- Modify: `locales/*.json` (`recurring.modal.form.ends_on.label`, `.clear`, `recurring.complete`, `recurring.complete_confirm.title/body/confirm`, `recurring.uncomplete`, `recurring.until`, `recurring.ended`, `settings.recurring.completed_block` as a pluralPick value)
- Modify: `web/src/lib/offline-coverage.test.ts` only if the new controls need listing (they read `useOnline`, so they shouldn't).
- Tests: `RecurringSettingsPage.test.tsx`, `ViewRecurringDialog.test.tsx`, `RecurringDialog.test.tsx`, `useRecurringForm.test.ts`, `useInbox.test.tsx`, `AccountPage.test.tsx`

- [ ] **Step 1: Failing tests**:
  - Settings: completed block hidden with 0, collapsed with N, expands to show "Ended …"; completed not in active list.
  - Inbox: overdue completed template not counted/listed.
  - Account page: completed template yields no virtual row; posted transaction of a completed template shows "Ended {date}" in its details and the row opens the series.
  - Row menu: active shows Complete (confirm → `completeRecurring`), completed shows Uncomplete (→ `uncompleteRecurring`) and no Post; both disabled offline.
  - Preview: completed hides Post/Skip.
  - Dialog: end date round-trips; clearing sends `endsAt: null`.
- [ ] **Step 2: Run** those files with `pnpm vitest run …` → FAIL.
- [ ] **Step 3: Implement**; translations for all 11 catalogues.
- [ ] **Step 4: Run** the files → PASS; `pnpm tsc --noEmit` (or `make web-lint`) and the guard tests `metrics-coverage`, `offline-coverage`, `i18ntest` → PASS.
- [ ] **Step 5: Commit** `feat(web): recurring end date, Completed block, Complete/Uncomplete`.

### Task 7: Ship

- [ ] Push `feature/recurring-end-date`, open a draft PR (body mentions @dmtrkzntsv), wait for CI green, run the `agent-review` skill, fix findings, mark ready.
- [ ] Run the real app (not msw) and click through: create with end, post last, Settings Completed block, Complete, Uncomplete, transaction "Ended" row.

# Idempotency-Key on every create (#461) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Retire the body-`id` claim (`OperationGuard`) on the eleven former callers so `Idempotency-Key` is the only create dedup, with the server-side guards (occurrence check, link lock) and SPA key handling the design requires.

**Architecture:** Server tasks first, each leaving the tree building and green: new guards (occurrence check, link lock), then each feature stops claiming while the `ops` parameters stay (unused), then one task deletes the guard and every `ops` parameter. SPA tasks follow: one shared kept-key module, then the sites that use it. Docs, goldens, MCP and CORS close the server side.

**Tech Stack:** Go 1.27 (`GOTOOLCHAIN=go1.27.1`, go at `/usr/local/go/bin`), sqlc, SQLite + PostgreSQL; React 19, TanStack Query, vitest, oxlint, pnpm.

**Spec:** `docs/superpowers/specs/2026-12-06-idempotency-key-creates-design.md` (D1-D8 below refer to it). Codex review rounds: `/home/dmitry/dev/econumo/research/461/`.

## Global Constraints

- Never let a client-supplied id become an entity id (#443).
- The `operation_requests_ids` table and its migrations stay untouched in this PR (drop is a follow-up).
- New error code: `recurring.occurrence_moved`, constant `errs.CodeRecurringOccurrenceMoved`, registered in `errs.AllCodes`, present in all 11 `locales/*.json` (`en` reference text: "This payment was already posted or skipped.").
- apiparity/mcpparity scenario counts never shrink; goldens only via `UPDATE_GOLDEN=1`, diff inspected.
- `.sql` files ASCII only; `sqlc generate` after query edits; a `;` never alone on a line.
- Comments: only the why. Keep swag blocks accurate; `make swagger` after DTO changes.
- Every Go task ends with `go build ./... && go vet ./...` plus its package tests; PostgreSQL-only tests use `DBTEST_ENGINE=pgsql` with `DATABASE_TEST_PGSQL_URL` (or run in CI).
- Every SPA task ends with `pnpm vitest run <touched tests>`, `pnpm lint`, `pnpm exec tsc --noEmit` in `web/`.
- Commit per task: `feat:`/`refactor:`/`docs:` prefix, ending with the `Co-Authored-By` line from the session.

## Review Focus

1. A CSV chunk or onboarding step whose nested create pinned, then failed and rolled back: a resend with the same key must run, not answer 409 (Task 3 `TestImportChunkRollbackReleasesKey`).
2. Two overlapping `import-queued-event` (and import vs skip) on two PostgreSQL connections: one transaction, link linked to it (Task 2).
3. Quick Post tapped on a stale occurrence, including the final one: `occurrence_moved`, never a second transaction, never `recurring.completed` (Task 1, Task 9).
4. Kept key: no answer, edit, Save → 409 → only the fields edited after the first unanswered attempt are overlaid (Task 8).
5. A replay of each create answers 409 with the created id, and the same ignored body id under two keys makes two entities (Task 3).

---

### Task 1: Occurrence check on post/skip-recurring (D3)

**Files:**
- Modify: `internal/shared/errs/codes.go` (constant + `AllCodes`), `locales/*.json` (key `errors.recurring.occurrence_moved` or the catalogue's existing layout for `recurring.completed`), `internal/model/recurring_dto.go` (`PostRecurringTransactionRequest`, `SkipRecurringTransactionRequest`), `internal/recurring/post.go`, `internal/recurring/skip.go`, `internal/recurring/usecase.go` (helper).
- Test: `internal/recurring/api/end_date_test.go` (or a new `internal/recurring/api/occurrence_test.go`).

**Interfaces:**
- Produces: field `ExpectedNextPaymentAt *string \`json:"expectedNextPaymentAt,omitempty"\`` on both request DTOs (validated as `datetime.Layout` when present, blank → absent); `func errOccurrenceMoved() error` returning a `errs.NewValidation` with one `FieldError{Key: "expectedNextPaymentAt", Code: errs.CodeRecurringOccurrenceMoved}`.

- [ ] Step 1: tests: (a) post with `expectedNextPaymentAt` ≠ stored → 400, `errors.expectedNextPaymentAt` present, zero transactions created, template unchanged; (b) matching value → 200; (c) absent → 200 (today's behavior); (d) completed series + stale value → `occurrence_moved`, not `recurring.completed`; (e) completed series + matching value → `recurring.completed`; (f) skip: (a)-(c) for skip.
- [ ] Step 2: run, expect FAIL.
- [ ] Step 3: implement. Post: the early unlocked `read.IsCompleted()` check runs the occurrence comparison FIRST (stale → `errOccurrenceMoved`); after `LockRow` + re-read, compare again before `Advance` (so a concurrent post is caught under the lock and the insert rolls back). Skip: compare after its lock + read, before the completed check.
- [ ] Step 4: `go test ./internal/recurring/... ./internal/test/i18ntest/` PASS; commit.

### Task 2: Import link lock and composite resources (D2, D1 import rows)

**Files:**
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/imports.sql` (lock query), `internal/imports/repository.go` (`LockLink`), `internal/imports/repo/*` (both adapters), `internal/imports/queue.go` (import + `flipLink`), `internal/imports/accountlink.go` (placement loop, ignore loop), `internal/imports/ingest.go` (retry/reimport/full-scope ingest resource), `internal/imports/accountlink.go` link-account resource.
- Test: new `internal/imports/link_lock_pgsql_test.go` (pattern: `internal/payee/create_lock_pgsql_test.go`), `internal/server/idempotency_test.go`.

**Interfaces:**
- Produces: `LockLink(ctx context.Context, id vo.Id) error` on the imports `Repository` (pgsql `SELECT id FROM import_transaction_links WHERE id = $1 FOR UPDATE`; sqlite a plain `SELECT id ...` since SQLite serialises writers, as `recurring` `LockRow` does; `sql.ErrNoRows` → not found).

- [ ] Step 1: tests: pgsql two-connection (synchronised with a barrier) import vs import → one transaction, link `linked` to it, loser `import.link_not_queued`; import vs skip both orders → never `linked` overwritten by `skipped`, at most one transaction; same-label double import → loser gets `import.link_not_queued`, not 500; server harness: link-account / retry-event / reimport-link with a key, replay → 409 with no `resourceId`; import-queued-event replay → 409 with the transaction id.
- [ ] Step 2: run, expect FAIL.
- [ ] Step 3: implement: every link writer locks then re-reads the link (via `GetLink`) BEFORE writing labels, the transaction or the status; bulk loops lock in id order after the card mapping, and skip links whose re-read status no longer qualifies; `flipLink` keeps its per-endpoint code. Composites call `reqctx.SetIdempotencyResource(ctx, "")` after their nested creates (link-account, retry-event, reimport-link, full-scope ingest); import-queued-event sets the transaction id after `UpdateLink`.
- [ ] Step 4: `go test ./internal/imports/... ./internal/server/ -run 'Idempotency|Import'` PASS (pgsql test in CI if no local pgsql); commit.

### Task 3: Creates stop claiming (D1)

The `ops` constructor parameters and `port.OperationGuard` stay in this task (unused fields are fine); Task 6 removes them.

**Files:**
- Modify: `internal/{account,category,label,payee,tag}/create.go`, `internal/currency/manage.go`, `internal/recurring/create.go`, `internal/recurring/post.go` (stop forwarding `req.Id`, `refusePostOfCompleted` → `errCompleted()`, set the transaction id resource after the advance), `internal/transaction/create.go`, `internal/model/{account,category,label,payee,tag,currency,recurring,transaction}_dto.go` (drop `Id` and its blank check from the create requests and `PostRecurringTransactionRequest`), every literal setting those fields (`internal/server/glue_transaction.go`, `internal/onboarding/steps.go`, `internal/imports/{ingest,queue}.go`, MCP tools, tests), `internal/server/glue_transaction.go` + `internal/transaction/import.go` (CSV chunk clears its resource after nested creates).
- Test: `internal/server/idempotency_test.go`; the features' `*_test.go` that assert "Operation is locked".

**Interfaces:**
- Consumes: Task 1's `errCompleted` semantics.
- Produces: create use cases set `SetIdempotencyResource(ctx, id)` + `PinIdempotency(ctx)` inside their tx after the last write.

- [ ] Step 1: tests in `idempotency_test.go`: table over create-account, -category, -label, -payee, -tag, -currency, -recurring-transaction, -transaction: same key twice → second 409 with `resourceId` = first `item.id`; two keys, same ignored body `id`, distinct names/codes → two entities; no body `id` → 200. post-recurring replay (non-final and final) → 409 with the transaction id. `TestImportChunkRollbackReleasesKey`: a chunk with a new category whose transaction write fails (injected) → non-2xx, resend with the same key runs; a successful chunk's key row has no resource.
- [ ] Step 2: run, expect FAIL.
- [ ] Step 3: implement; convert each feature's "Operation is locked" test into a "body id ignored" test (do not delete scenarios).
- [ ] Step 4: `go test ./internal/{account,category,label,payee,tag,currency,recurring,transaction,imports,onboarding}/... ./internal/server/` PASS; commit.

### Task 4: create-comment mints its id (D4)

**Files:** `internal/budget/comments.go`, `internal/model/budget_dto.go` (`CreateCommentRequest`: drop `Id`), `internal/budget/mcp/mcp.go:431`, `internal/budget/comments_test.go`, `internal/test/apiparity/catalogue_budget_comments.go`.

- [ ] Step 1: tests: body `id` X → stored comment id ≠ X; a body id equal to another author's comment id → new comment, other row untouched; same key twice through the server harness → 409 with the comment id; foreign-budget update/delete tests unchanged.
- [ ] Step 2: FAIL; Step 3: implement (`vo.NewId()`, drop claim + retry branch + its re-check, resource + pin; apiparity comment scenarios capture the returned id instead of hard-coding it); Step 4: `go test ./internal/budget/ -run Comment ./internal/server/` PASS; commit.

### Task 5: Onboarding drops the claim (D5)

**Files:** `internal/onboarding/{steps.go,review.go,ports.go}`, onboarding request DTOs in `internal/model`, `internal/server/onboarding_steps_test.go`, `internal/server/onboarding_import_test.go`, `internal/test/apiparity/catalogue_onboarding.go`.

- [ ] Step 1: tests: each step without `id` → 200; replay after commit with a fresh key → 200 and the step done, rows counted once; same key → 409; concurrent double submit writes once; the tests that expected another step's body id to block a step are converted to "id ignored".
- [ ] Step 2: FAIL; Step 3: implement (`Ops` field stays in `Steps` until Task 6 but is unused; `begin`/`finish` keep the lock, step-done and terminal handling; steps clear the resource); apiparity "blank id" scenarios must not complete a step that a later positive scenario needs (reorder or use a fresh user); Step 4: `go test ./internal/onboarding/... ./internal/server/ -run Onboard` PASS; commit.

### Task 6: Delete the guard (D7)

**Files:** delete `internal/infra/operation/`, `internal/infra/storage/sqlc/query/{sqlite,pgsql}/operations.sql`; remove `port.OperationGuard`, every `ops`/`Ops` field and constructor parameter (`internal/{account,budget,category,currency,label,payee,recurring,tag,transaction}/usecase.go`, `internal/onboarding/ports.go`), the category repo guard methods and adapters (`internal/category/repo/repo.go:186` onward), wiring in `internal/server/server.go`, `internal/cli/container.go`, every test harness in the grep list (`grep -rln "OperationGuard\|NewGuard\|operation_requests_ids" internal`), and `internal/category/repo/repo_integration_test.go`'s raw-table test.

- [ ] Step 1: `sqlc generate` (config `internal/infra/storage/sqlc/sqlc.yaml`); delete and rewire.
- [ ] Step 2: `grep -rn "OperationGuard\|operation\.NewGuard\|GetOperationId" internal cmd` → no matches; `operation_requests_ids` appears only in migrations.
- [ ] Step 3: `go build ./... && go vet ./... && go test ./internal/... ` (sqlite) PASS, `go test ./internal/test/archtest/` PASS; commit.

### Task 7: MCP, CORS, docs, goldens (D8)

**Files:** `internal/{account,category,label,payee,tag,transaction}/mcp/mcp.go` (drop `Id:` from create requests; budget folder/envelope/clone tools untouched), `internal/web/middleware/middleware.go:178` + its CORS test, swagger output (`make swagger`), `internal/test/apiparity/harness.go` (per-call keys where a scenario reuses one on purpose; assert 409 + id + stored count before normalisation), goldens, `CLAUDE.md`, `docs/regression-test-plan.md`.

- [ ] Step 1: edits; `make swagger`.
- [ ] Step 2: `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/`; inspect: expected changes only (blank-`id` errors gone, comment ids, new `occurrence_moved` scenario added in `catalogue_recurring.go`); counts never shrink.
- [ ] Step 3: CLAUDE.md: API conventions (Idempotency-Key is the only create dedup, body ids ignored, MCP unguarded, the pinned list now includes every create, comment, post-recurring), Onboarding ("user row lock, then the step-done check", no operation-id claim), Recurring ("posting is guarded by Idempotency-Key and the occurrence check"), Architecture list drops `operation` from `infra/`. Regression plan: comment retry, onboarding replay, recurring double tap / stale tap, queued import double submit, suggested payee after a lost answer.
- [ ] Step 4: `make go-test` PASS; commit.

### Task 8: SPA kept-key module + recurring create, post dialog, queued import (D6)

**Files:**
- Create: `web/src/lib/keptKey.ts`, `web/src/lib/keptKey.test.ts`.
- Modify: `web/src/api/recurring.ts` (`createRecurring`, `postRecurring`, `skipRecurring` take `WriteOptions`; payload types drop `id`, add `expectedNextPaymentAt`), `web/src/api/imports.ts` (`importQueuedEvent` takes `WriteOptions`), `web/src/api/dto/recurring.ts`, `web/src/features/recurring/{useRecurringForm.ts,RecurringDialog.tsx,queries.ts}`, `web/src/features/transactions/{TransactionDialog.tsx,useTransactionForm.ts}`, `web/src/features/imports/queries.ts` (import-queued mutation).

**Interfaces:**
- Produces (`keptKey.ts`):
  - `type Answer = { kind: 'ok'; data: T } | { kind: 'replay'; resourceId: string | null } | { kind: 'refused'; error: unknown } | { kind: 'unsettled'; error: unknown }`
  - `function classify(error: unknown): 'replay' | 'refused' | 'unsettled'` — 409 with `common.operation_locked` → replay; no response, 5xx, 401, 402, 429 → unsettled; any other 4xx → refused.
  - `class KeptKey { key(): string; readonly kept: boolean; markEditedField(name: string): void; editedFields(): ReadonlySet<string>; }` — mints a UUIDv7; after an `unsettled` answer it becomes `kept` and starts recording edited fields; a `refused` answer while not kept mints a new key.
  - `async function sendWithKeptKey<T>(kk: KeptKey, send: (key: string) => Promise<T>): Promise<Answer<T>>` — applies the rules: under a kept key a `refused` answer triggers ONE resend with the same key (2xx → ok, 409 → replay, else refused with the key kept).
  - one `invalidate*` function per flow (recurring create, post, queued import) holding the success invalidations (recurring, budget upcoming, low-balance warnings, transactions, accounts; import also queue, source history, sources, suggestions), called by `onSuccess` and the replay path.
- Replay path: fetch fresh (`queryClient.fetchQuery` of the recurring list with `staleTime: 0`, or force the transactions sync and read the row by id from `transactionStore`); entity found and equal on `editedFields()` → success; found and different → toast "an earlier save went through", reopen the entity's edit dialog with only `editedFields()` overlaid; not found → message "your save went through; the item is no longer available", form keeps values and key.

- [ ] Step 1: unit tests for `classify`, `KeptKey`, `sendWithKeptKey` (each rule in D6 incl. 402-after-lost keeps key, refusal-under-kept-key single resend → 409 / 2xx / refusal); hook/dialog tests: no answer → edit amount → Save sends current payload with the same key; 409 → fetch → equal closes, different reopens with only the edited field; not found keeps form and key.
- [ ] Step 2: FAIL; Step 3: implement; quick-post-style `expectedNextPaymentAt` is sent by the post dialog too (the occurrence it opened for); Step 4: vitest/lint/tsc PASS; commit.

### Task 9: SPA quick Post, comments, suggested payee, CSV accounts, onboarding, body ids (D6)

**Files:** `web/src/features/recurring/postPayload.ts` (drop `id`, add `expectedNextPaymentAt`), `web/src/features/accounts/AccountPage.tsx`, `web/src/features/inbox/DueRecurringSection.tsx`, `web/src/features/search/GlobalSearchDialog.tsx`, skip callers, `web/src/features/budgets/{CommentThread.tsx,queries.ts}`, `web/src/api/budget.ts`, `web/src/features/imports/queries.ts` (`useCreateSuggestedPayee`), `web/src/features/csvImport/upload.ts`, `web/src/features/onboarding/{useDay0.ts,finishImport.ts,draft.ts}`, `web/src/features/accounts/AccountDialog.tsx`, `web/src/features/classifications/queries.ts`, `web/src/features/currencies/queries.ts`, matching `web/src/api/*.ts` and DTO types.

- [ ] Step 1: tests: quick Post sends `expectedNextPaymentAt`; `errors.expectedNextPaymentAt` (via `apiFieldErrors`) or a replay → success invalidations, no error toast; comments: one key per pending (budget, element, period, text), 200 replaces the optimistic row with `data.item`, replay refetches, Edit/Delete disabled on a row without a server id; suggested payee: lost answer then replay → payee list refetched and resolved; csv `ensureAccounts` sends no `requestId`; onboarding: draft with `ops` loads, a step's key persists with the draft step, replay → user refetched and step re-called with a fresh key when mappings are needed; no create payload carries `id`.
- [ ] Step 2: FAIL; Step 3: implement; Step 4: vitest (touched + `metrics-coverage`, `offline-coverage`), lint, tsc PASS; commit.

### Task 10: Verify, PR, review

- [ ] `make go-test` and `make web-test` locally on the touched scope; push `feature/idempotency-key-creates`; draft PR (template headings, bare @dmtrkzntsv, "Closes #461" only for the in-scope part, follow-ups listed); CI green (pgsql, upgrade, frontend).
- [ ] `agent-review` with `CODEX_REVIEW_MODEL=gpt-6.2-astra` (max effort) plus Daybreak; fix, re-run until clean; mark ready.
- [ ] File follow-up issues: table drop (with the verification list from the spec), entity-id creates, middleware hardening, import link races, recurring edit `nextPaymentAt` rewind, MCP stable keys.

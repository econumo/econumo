# Idempotency-Key on every create; drop operation_requests_ids — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One dedup mechanism for writes: `Idempotency-Key`. The body-`id` claim
(`port.OperationGuard`, `internal/infra/operation`, table `operation_requests_ids`) is removed.

**Architecture:** Create use cases stop claiming a body id and instead record the created id as
the idempotency resource and pin the key, but only when they serve the request's own endpoint
(opt-in context mark), never when called inside another request (CSV import, onboarding, import
queue). Body ids become ignored fields. The table is dropped by a migration on both engines.

**Tech Stack:** Go (stdlib HTTP, sqlc, SQLite + PostgreSQL), React/TS SPA (TanStack Query, axios).

**Spec:** GitHub issue econumo/econumo#461 (no separate design doc).

## Analysis (what the issue missed)

`OperationGuard.Claim` has eleven callers, two more than the issue lists:

| Caller | Body `id` today |
|---|---|
| `account/create.go`, `transaction/create.go` | operation id; already set resource + pin |
| `category`, `label`, `payee`, `tag`, `currency/manage.go`, `recurring/create.go` | operation id; no resource, no pin |
| `budget/comments.go` create-comment | **the comment's own id** (client-minted entity id); a claim hit re-reads and answers 200 |
| `recurring/post.go` (+ `refusePostOfCompleted`) | operation id forwarded to create-transaction |
| `onboarding/steps.go`, `onboarding/review.go` `begin`/`finish` | step op id; real replay rule is "step done" under the user row lock |

Non-endpoint callers of these use cases (why pinning must be opt-in):
`server/glue_transaction.go` (CSV `import-transaction-list` creates account/category/tag/payee/label
mid-chunk, sent with a stable per-chunk key), `onboarding/steps.go` (category, account),
`imports/queue.go` and `imports/ingest.go` (create-transaction). If an inner create pinned and the
chunk then failed, "try the rest" would get a 409 replay and silently skip rows.

SPA senders: `AccountDialog`, `classifications/queries.ts` (x4), `currencies/queries.ts`,
`CommentThread` + `budgets/queries.ts useCreateComment`, `recurring/postPayload.ts`,
`csvImport/upload.ts` (`requestId`), `imports/queries.ts useCreateSuggestedPayee` (`opId` retry
logic), `onboarding/useDay0.ts` + `finishImport.ts` (`ops[step]`), `RecurringDialog` payload.
Only CommentThread, the suggested payee, csvImport and onboarding reuse a body id across
attempts; every other site mints one per click, the same as the interceptor's per-call key.
Mutation `retry` is TanStack's default (0). MCP tools mint a fresh id per call (no protection).

Out of scope (follow-up issue): creates whose body id IS the entity id and never used the guard:
`create-budget` (`id`), `clone-budget` (`newId`), budget `create-folder`, `create-envelope`,
`create-import-rule`.

## Decisions (confirmed by Dmitry 2026-12-06)

Task 6 (the table drop) ships as a follow-up PR after this one has run on edge.

1. Body `id` on these creates, post-recurring and onboarding steps: **ignored, no end date.** The
   decoder ignores unknown fields (`httpx/decode.go`), so old clients keep working. Clients older
   than #458 (no key) lose double-submit protection.
2. **Table drop one deploy later**, in a follow-up PR: production follows `edge`, and once dropped
   the previous binary fails every create, so there is no rollback. This PR stops writing the
   table but keeps it.
3. create-comment: **server mints the comment id** (wire change: response id ≠ request id).
4. Onboarding steps: **drop the claim**, keep "step done" → 200 with the current user.
5. post-recurring: **Idempotency-Key only**; `refusePostOfCompleted` becomes `errCompleted()`
   (the middleware answers a replay before the handler).
6. MCP: **stays unguarded**; tools stop sending ids.
7. `X-Request-Id`: **removed from the CORS allow-list** (the SPA stopped sending it in #458, already
   released); the server-minted response header stays.

## Global Constraints

- Never let a client-supplied id become an entity id (the #443 IDOR).
- `make test-upgrade` stays green; older databases still hold `operation_requests_ids` rows.
- New migration version above every released one and above main's latest (`20261207000000` after #552).
- apiparity/mcpparity scenario counts never shrink: convert scenarios, don't delete them.
- Goldens only via `UPDATE_GOLDEN=1`; inspect the diff.
- Comments: only the why (CLAUDE.md rule); keep swag blocks accurate, then `make swagger`.

## Review Focus

1. A CSV chunk that creates a category then fails, retried with the same key: must re-run, not 409
   (Task 1 test `TestImportChunkInnerCreateDoesNotPin`).
2. A create whose response is lost, retried with the same key: 409 with `resourceId` = created id,
   for every create (Task 2 table test).
3. Two creates with the same body `id` and different keys: both succeed, two entities (Task 2).
4. Comment retried with the same key after a lost answer: one comment, edit/delete of the shown
   row hits the server id (Task 3 + Task 7 vitest).
5. Onboarding step replayed after commit with a fresh key: 200 with the step done, nothing written
   twice (Task 4).

---

### Task 1: Opt-in idempotency ownership in reqctx

**Files:**
- Modify: `internal/shared/reqctx/reqctx.go`
- Modify: `internal/web/endpoint/*.go` (or the create handlers) to mark ownership
- Test: `internal/shared/reqctx/reqctx_test.go`, `internal/server/idempotency_test.go`

**Interfaces:**
- Produces: `reqctx.OwnIdempotency(ctx) context.Context` (marks this ctx as the endpoint's own
  operation); `reqctx.SetIdempotencyResource` and `reqctx.PinIdempotency` become no-ops unless the
  ctx carries the mark. Existing callers (transaction update/delete, set-limit, accept-suggestion)
  must keep working: their handlers get the mark too.

- [ ] Step 1: test: `PinIdempotency` on a ctx without `OwnIdempotency` leaves `IdempotencyPinned` false; with it, true. Same for the resource.
- [ ] Step 2: test `TestImportChunkInnerCreateDoesNotPin` (server): an import-transaction-list chunk that creates a category and then fails returns non-2xx and releases its key (a resend with the same key is processed, not 409).
- [ ] Step 3: run, expect FAIL.
- [ ] Step 4: implement; mark in each handler that owns a pinning write (create-*, post-recurring, update/delete/move-transaction, set-limit, accept-suggestion, create-account). Decide one place: an `endpoint.HandleOwned` variant or a one-line wrap in the handler.
- [ ] Step 5: `go test ./internal/shared/reqctx/ ./internal/server/ -run Idempotency` PASS; commit.

### Task 2: Creates stop claiming (account, category, label, payee, tag, currency, recurring, transaction)

**Files:** each `internal/<feature>/create.go` (currency: `manage.go`), `usecase.go` constructors,
`internal/model/<feature>_dto.go` (drop `Id` + blank check), `internal/server/server.go` wiring,
the features' `*_test.go`, `internal/server/idempotency_test.go`.

**Interfaces:** Consumes Task 1. Produces Service constructors without the `ops` parameter.

- [ ] Step 1: table test in `idempotency_test.go` over the eight create routes: same key twice → second is 409, `resourceId` = first response's `item.id`; no `id` in body → 200; same body `id` with two keys → two distinct ids.
- [ ] Step 2: run, expect FAIL (blank `id` refused; no resourceId for category etc.).
- [ ] Step 3: implement: remove claim/MarkHandled/opID; call `SetIdempotencyResource(ctx, id)` + `PinIdempotency(ctx)` inside the tx after the last write; convert each feature's "Operation is locked" test into a "body id ignored" test.
- [ ] Step 4: `go test ./internal/{account,category,label,payee,tag,currency,recurring,transaction}/... ./internal/server/` PASS; commit.

### Task 3: create-comment mints its id

**Files:** `internal/budget/comments.go`, `internal/model/budget_dto.go` (`CreateCommentRequest`),
`internal/budget/comments_test.go`.

- [ ] Step 1: tests: body `id` X → stored comment id ≠ X; same key twice → 409 with the comment id; existing "retry returns own row" and IDOR re-check tests become these.
- [ ] Step 2: FAIL; Step 3: implement (drop claim, retry branch, re-check; `vo.NewId()`; resource + pin); Step 4: `go test ./internal/budget/ -run Comment` PASS; commit.

### Task 4: post-recurring and onboarding

**Files:** `internal/recurring/post.go`, `internal/model/recurring_dto.go`
(`PostRecurringTransactionRequest`), `internal/onboarding/{steps.go,review.go,ports.go}`,
onboarding DTOs, their tests.

- [ ] Step 1: tests: replay (same key) of the post that completes a series → 409, not `recurring.completed`; post without `id` → 200, created transaction id is the resource. Onboarding: each step without `id` → 200; replay after commit with a new key → 200, step done, rows counted once.
- [ ] Step 2: FAIL; Step 3: implement (`Ops` removed from `onboarding.Steps`; `begin` keeps the lock + step-done check; `refusePostOfCompleted` → `errCompleted()`); Step 4: `go test ./internal/recurring/... ./internal/onboarding/...` PASS; commit.

### Task 5: MCP, CORS, docs, goldens

**Files:** `internal/{account,budget,category,label,payee,tag,transaction}/mcp/mcp.go`,
`internal/web/middleware/middleware.go:178` + its test, swagger output, goldens, `CLAUDE.md`,
`docs/regression-test-plan.md`.

- [ ] Step 1: drop `Id:` from MCP create requests; remove `X-Request-Id` from Allow-Headers; update the CORS test.
- [ ] Step 2: `make swagger`; `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/`; inspect: only blank-`id` errors and the comment id change; convert any scenario that asserted a blank-`id` error rather than deleting it.
- [ ] Step 3: CLAUDE.md: API conventions (key is the only create dedup, body ids ignored, MCP unguarded, pinned list), onboarding ("operation-id claim"), Recurring ("idempotent on the client transaction id"). Regression plan: comment retry, onboarding replay, recurring double tap, suggested payee after a lost answer.
- [ ] Step 4: `make go-lint` and the two parity suites PASS; commit.

### Task 6a (this PR): Remove the guard code, keep the table

**Files:** delete `internal/infra/operation/`, `port.OperationGuard` in
`internal/shared/port/port.go`, `internal/infra/storage/sqlc/query/{sqlite,pgsql}/operations.sql`.

- [ ] Step 1: delete; `sqlc generate`; the table stays, so the previous binary still runs against the new schema.
- [ ] Step 2: `go build ./... && go test ./internal/infra/... ./internal/test/archtest/`; commit.

### Task 6b (follow-up PR, after edge has run this one): Drop the table

- [ ] Migration `internal/infra/storage/migrations/{sqlite,pgsql}/<next version>.sql`: `DROP TABLE IF EXISTS operation_requests_ids;` (check indexes/FKs first).
- [ ] `data:import-sqlite` from a SQLite file that still has the table must tolerate it.
- [ ] Upgrade suite in CI.

### Task 7: SPA

**Files:** `web/src/api/{account,category,payee,tag,label,currency,recurring,budget,onboarding}.ts`
DTO types, the senders listed in Analysis, their tests.

- [ ] Step 1: tests: `useCreateComment` sends one Idempotency-Key per pending post, a 409 replay counts as success and the optimistic row takes the server id; `useCreateSuggestedPayee` with a lost answer then 409 replay → returns the payee from `resourceId`; `ensureAccounts` sends no `requestId`.
- [ ] Step 2: FAIL; Step 3: implement: drop `id` from create payloads; CommentThread keeps `{text, idempotencyKey}`; suggested payee uses `opId` as the key and reads `replayOf(err)?.resourceId`; onboarding drops `ops`/`claimedElsewhere` (a persisted draft with `ops` must still load).
- [ ] Step 4: `pnpm vitest run <touched files>`, `pnpm lint`, `pnpm tsc --noEmit` PASS; commit.

### Task 8: Verify and review

- [ ] Push `feature/idempotency-key-creates`, draft PR (mention @dmtrkzntsv), CI green (pgsql, upgrade, frontend run there).
- [ ] `agent-review` with `CODEX_REVIEW_MODEL=gpt-6.2-astra` at max effort (and Daybreak for backend); fix findings, re-run until clean; mark ready.
- [ ] Open the follow-up issue for the entity-id creates (and the table drop if deferred).

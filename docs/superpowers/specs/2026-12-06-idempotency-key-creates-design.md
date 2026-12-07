# Idempotency-Key on every create; retire operation_requests_ids (#461) — design

Status: design, round 2 (after Codex review round 1). Frontend and backend always ship together. Issue: econumo/econumo#461.

## Goal

One dedup mechanism for writes: `Idempotency-Key` (middleware + `idempotency_keys`). The body-`id`
claim (`port.OperationGuard`, `internal/infra/operation`, the category repo's own guard,
table `operation_requests_ids`) is retired. No client-supplied value becomes an entity id on the
paths touched here.

## Confirmed decisions (Dmitry, 2026-12-06)

1. A body `id` on the affected creates, post-recurring and onboarding steps is **accepted and
   ignored, with no end date** (the decoder ignores unknown fields; the Go DTO field goes).
2. **The table is dropped one deploy later**, in a follow-up PR.
3. create-comment: **the server mints the comment id**.
4. Onboarding steps: **drop the claim**; "step done" under the user row lock stays the replay rule.
5. post-recurring: **Idempotency-Key only**.
6. MCP: **stays unguarded**; tools stop sending body ids. Retrying an MCP create can duplicate it,
   as it can today (the tools mint a fresh id per call).
7. `X-Request-Id`: **removed from the CORS allow-list**; the server-minted response header stays.
   Only a cross-origin client older than v1.8.0 (#458) sends it; the SPA is same-origin and the
   Capacitor app is not in use.

## Inventory

`OperationGuard.Claim` callers: account, category, label, payee, tag, currency (create-currency),
recurring create, transaction create (optional id), budget create-comment (id = the comment's own
id), recurring post (+ `refusePostOfCompleted`), onboarding `begin`/`finish` (steps.go,
review.go). Guard implementations: `internal/infra/operation.Guard` and the category repo
(`category/repo/repo.go:186`, both engine adapters). Constructed in `internal/server/server.go`,
`internal/cli/container.go` and test harnesses.

Paths that reach these creates inside another request: CSV `import-transaction-list`
(`server/glue_transaction.go`, one outer transaction per chunk), onboarding steps (one
transaction), `import-queued-event` (`imports/queue.go`, one transaction, then a fallible read),
import ingest/sync/retry/reimport/account-link (`imports/ingest.go` and callers; sync commits once
per account), AI import assignment (`imports/suggest_assign.go`, payees through the CSV adapter).

Clients that reuse one body id across attempts while the interceptor mints a fresh header per
call (mutations run with `retry: false`, so "attempt" = the user pressing Save again after an
error or a lost answer):

| Site | Today's protection |
|---|---|
| `useRecurringForm` create-recurring (id minted when the form opens) | body id |
| `TransactionDialog` post-recurring (form id) | body id |
| `useTransactionForm` import-queued-event (form id → nested create-transaction) | body id |
| `CommentThread` pending post | body id = comment id, 200 with own row on retry |
| `useCreateSuggestedPayee` (`opId`) | body id + name refusal |
| `csvImport/upload.ts ensureAccounts` | already sends a stable key too |
| onboarding `useDay0.ts` / `finishImport.ts` (`ops[step]`) | step done |

Every other site mints its id per click (same as a per-call key).

## Design

### D1 Server: creates record their result, composites override it

Create use cases (account, category, label, payee, tag, currency, recurring, transaction,
comment) drop the claim and, inside their transaction after the last write, call
`reqctx.SetIdempotencyResource(ctx, id)` and `reqctx.PinIdempotency(ctx)` (account and
transaction already do).

A child that pins inside a composite's single transaction is correct: if that transaction rolls
back the key goes with it, and if it commits the whole operation is durable, so keeping the key
on a failed post-commit read is right. What a child gets wrong is the resource id. So every
composite endpoint sets its own resource after its nested calls, inside its transaction:

| Composite | Resource it records |
|---|---|
| post-recurring | the created transaction id, set after the schedule advance |
| import-queued-event | the created transaction id, after `UpdateLink` (as the child does today) |
| CSV import chunk | `""` (none); the chunk result is not one resource |
| onboarding steps | `""` |
| ingest/sync/retry/reimport/account-link | unchanged (ingest uses `ingest` scope tokens, unguarded) |

No `OwnIdempotency` mark (round 1 showed it cannot say which transaction completed a request and
would drop the queue's existing pin).

### D2 import-queued-event gets its own concurrency guard

Without the shared body id, two overlapping submissions can both read `queued` and create two
transactions. The link moves out of `queued`/`skipped` with a conditional transition (lock the
link row, or `UPDATE ... WHERE status IN ('queued','skipped')` and refuse on 0 rows) in the same
transaction as the create, so the loser rolls back with `import.link_not_queued`.

### D3 post-recurring

Stop forwarding `req.Id`; `refusePostOfCompleted` becomes `errCompleted()`. A replay of the post
that completed a series is answered 409 by the middleware before the handler. A fresh key against
a completed series still gets `recurring.completed`.

### D4 create-comment

Server-minted id; the claim, the retry-returns-own-row branch and its re-check go. Foreign-budget
update/delete tests stay. A legacy body id equal to someone else's comment id is ignored (never
returns or touches their row).

### D5 Onboarding

`Ops` leaves `onboarding.Steps`; `begin` keeps the user row lock, the step-done check and the
terminal handling. Replay with a fresh key → 200 with the step done; replay with the recorded key
→ 409 (the SPA already refetches on any error). Server tests that expect a body id used by another
step to block a step are converted.

### D6 SPA: stop sending body ids; stable keys where an id was reused

The binary embeds the SPA it ships with (Dmitry, 2026-12-06: frontend and backend always ship
together), so there is no old-SPA/new-server window to design for. The SPA stops sending the body
ids above in this PR.

Each site in the reuse table gets a stable `idempotencyKey` for the life of the form/pending
operation (`writeConfig({ idempotencyKey })`), and treats a 409 replay as success:
- recurring create / post-recurring / import-queued-event: on replay, invalidate the affected
  queries (recurring list, transactions, accounts, import queue) and close as if saved; the 409
  has no `item`/`accounts`/`nextPaymentAt`.
- comments: key scoped to (budget, element, period, text); on 200 replace the optimistic row with
  `data.item`; on replay refetch the thread; Edit/Delete of a row disabled until it has its
  server id.
- suggested payee: `opId` becomes the key; on replay refetch the owner's payee list and resolve
  as today (archived / merged / deleted handling unchanged). Payee, rule and acceptance keep
  distinct keys (the store is keyed by user + key only).
- csvImport `ensureAccounts`: drop `requestId`, keep its key.
- onboarding: drop `ops`/`claimedElsewhere`; persisted drafts with `ops` still load.
- ordinary transaction create keeps its local form id (it keys the offline queue), which the
  wire adapter already strips.

### D7 Retire the guard code (this PR), drop the table (follow-up)

This PR deletes `internal/infra/operation`, `port.OperationGuard`, the category repo's guard
methods and adapters, `query/{sqlite,pgsql}/operations.sql` (regenerate sqlc) and every
constructor argument. The table stays, so the previous binary still runs on the new schema.
Follow-up PR: migration above `20261207000000` dropping the table on both engines, with an
upgrade check. It waits one deploy because a rollback to a binary that still claims ids would fail
every create on a database without the table.

### D8 MCP, CORS, docs

MCP create tools stop setting `Id` (budget/folder/envelope/clone tools keep the entity ids they
need). Remove `X-Request-Id` from Allow-Headers. `make swagger`. CLAUDE.md (API conventions,
onboarding wording, recurring "idempotent on the client transaction id"), regression test plan.

## Tests that matter

- Real server harness (`internal/server/idempotency_test.go`): each create route, same key twice →
  409 with `resourceId` = first `item.id`; the same ignored body id with two keys and different
  names/codes → two entities; no body id → 200.
- CSV chunk with an inner create: success records no child resource; an injected failure rolls
  back and a resend with the same key is processed.
- post-recurring: replay of a non-final and of the final post → 409 with the transaction id; fresh
  key on a completed series → `recurring.completed`.
- import-queued-event: two overlapping submissions → one transaction, link linked to it; read
  failure after commit → resend with the same key → 409 with the transaction id.
- comments: replay → 409 with the comment id; legacy foreign body id ignored.
- onboarding: each step without id, replay after commit (fresh key → 200; same key → 409),
  concurrent tabs write once.
- apiparity: the harness gets per-call keys where scenarios now depend on them; comment scenarios
  capture returned ids; onboarding "blank id" scenarios must not complete the step and empty the
  later positive scenario. Counts never shrink.
- Vitest for each SPA site in D6.

## Out of scope (follow-up issues)

- Creates whose body id IS the entity id: `create-budget`, `clone-budget` (`newId`), budget
  `create-folder`, `create-envelope`, `create-import-rule`.
- Idempotency middleware hardening: `Find` errors fail open; a malformed key disables the guard;
  two concurrent same-key requests → the loser gets a 500 (no duplicate write); a request that
  commits several transactions (rule apply, SimpleFIN sync) records the key in the first one.
- An optional stable key for MCP write tools.

## Accepted risks

- A cross-origin client older than v1.8.0 fails CORS preflight (decision 7).

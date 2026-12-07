# Idempotency-Key on every create; retire operation_requests_ids (#461) — design

Status: design, round 10 (after Codex review rounds 1-9). Frontend and backend always ship together. Issue: econumo/econumo#461.

## Goal

One dedup mechanism for the former body-`id` creates (the eleven `OperationGuard.Claim` callers;
account-folder and debt creates already mint ids and are untouched): `Idempotency-Key` (middleware + `idempotency_keys`). The body-`id`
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
| `link-account` (map a card), `retry-event`, `reimport-link`, Apple Wallet ingest with a full-scope token | `""`, set after the nested creates (their 200 is a source/run/event, not one transaction) |
| SimpleFIN sync, rule apply (several commits) | unchanged; deferred with the middleware hardening |

No `OwnIdempotency` mark (round 1 showed it cannot say which transaction completed a request and
would drop the queue's existing pin).

### D2 Import links: lock and re-read before any transition

Without the shared body id, two overlapping `import-queued-event` submissions can both read
`queued` and create two transactions; and a skip, card map or card ignore that read the link
earlier can overwrite a committed `linked` with a stale `skipped`, making the event importable
again. Rule for every writer that moves a link (import-queued-event, skip/unskip, link-account's
placement loop, ignore-account's skip loop): inside its transaction, take a row lock on the link
(new `Repository.LockLink(ctx, id)`, `SELECT ... FOR UPDATE` on PostgreSQL; the SQLite engine
already serialises writers, as `recurring` `LockRow` does) and re-read it BEFORE writing anything
else (applied labels included, whose `(link_id, label_id)` key would otherwise 500 the loser).
Scope: the writers whose race this PR creates or widens by removing the shared body id. The
pre-existing `reimport-link` (tombstone check, then delete-and-recreate with the same id) and
`unlink-account` (event cleanup from an unlocked scan) races are filed as a follow-up.
A single-link endpoint whose re-read status no longer qualifies refuses with its existing code
(`import.link_not_queued` for import and skip, `import.link_not_skipped` for unskip); a bulk loop
skips that link. Operations that touch the card mapping keep today's order: card mapping first,
then the links in id order. Links are locked in id order. Tests use two
synchronised PostgreSQL connections, both interleavings (import vs import, import vs skip).

### D3 post-recurring

Stop forwarding `req.Id`; `refusePostOfCompleted` becomes `errCompleted()`. A replay of the post
that completed a series is answered 409 by the middleware before the handler. A fresh key against
a completed series still gets `recurring.completed`.

Precedence when the caller sends `expectedNextPaymentAt`: a value different from the stored
date answers `recurring.occurrence_moved` even when the series is completed (the final payment's
stale second tap is "already done", not an error); a completed series whose stored date still
matches answers `recurring.completed`. The refusal is a field error keyed `expectedNextPaymentAt`
in the envelope's `errors` map (the frozen envelope has no string code; the field key is how the
SPA tells it from other 400s).

Occurrence check (compare-and-set): `post-recurring-transaction` and `skip-recurring-transaction`
take an optional `expectedNextPaymentAt` (`Y-m-d H:i:s`, the occurrence the caller shows). Under
the template row lock, a value that differs from the stored `nextPaymentAt` refuses the whole
operation (the created transaction rolls back with it) with a new validation code
`recurring.occurrence_moved` (`errs.CodeRecurringOccurrenceMoved`, all 11 catalogues). The SPA
always sends it; MCP and other clients may omit it (no check, as today). This, not client key
bookkeeping, is what stops a stale view (a second entry point, a cache restored after reload, a
double tap with a fresh key) from posting the next occurrence; a deliberately re-dated template
posts normally because its stored date matches what the caller shows.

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
- recurring create / post-recurring (dialog) / import-queued-event: the form holds one key. While
  no attempt has gone unanswered, a handler refusal (a 4xx after the key lookup) lets the next
  Save mint a new key, as today. Once any attempt under the key has no settled answer (no answer,
  5xx, or a refusal issued before the key lookup: 401, 402 read-only, 429), the form keeps that
  key for the rest of its life: the server can never be shown not to commit that attempt later,
  and the kept key is what makes a late commit visible. Rules under a kept key:
  - every Save sends the CURRENT form under the kept key. A 2xx saved exactly that payload.
  - a 409 replay means an earlier attempt under the key committed, with whatever payload it
    carried. The SPA fetches the committed entity fresh by `resourceId` (the recurring template,
    or the created transaction). The form records which fields the user edited after the first
    unanswered attempt. Form equal to the entity on those fields → success. Otherwise it never
    writes the difference behind the user's back: it tells them an earlier save went through and
    reopens that entity in its edit form with ONLY those edited fields filled in on top of the
    fresh values (every untouched field, `nextPaymentAt` included, keeps the fresh server value,
    so a payment posted meanwhile is never rewound); saving that is an ordinary update with its
    own key.
  - the fetch finds no entity: it may be deleted, or no longer visible to this user (moved to an
    account they cannot read), and for a post or import its occurrence or link stays consumed even
    after a delete. So the user is told the save went through and the item is no longer available;
    the form keeps its values AND its key (a further Save gets the same answer). Making a
    replacement is a separate, explicit action: closing the form and starting a new one.
  - a handler refusal under a kept key may be caused by the earlier attempt having landed while
    this one waited on a lock (`import.link_not_queued`, `recurring.occurrence_moved`), so the
    SPA makes ONE automatic resend under the same key: a 2xx finishes the Save as a success, a
    409 follows the replay rule; otherwise the refusal is shown, and the key is still kept.
  - the kept key lives as long as the form; a form closed by navigation loses it (accepted risk
    below).
  - either way run the SAME invalidations as the acknowledged success path (recurring, budget
    upcoming figures, low-balance warnings, transactions, accounts; for import also queue, source
    history, sources, suggestions), factored into one function each hook's `onSuccess` and the
    replay path call; the replay path never feeds the 409 envelope to code reading `item`,
    `accounts` or `nextPaymentAt`.
- recurring quick Post (Account page, Inbox Due section, global search): a key per tap (as today)
  plus `expectedNextPaymentAt` = the occurrence shown. `recurring.occurrence_moved` (and a replay)
  mean the occurrence is already handled: refresh with the success invalidations, no error toast.
- comments: key scoped to (budget, element, period, text); on 200 replace the optimistic row with
  `data.item`; on replay refetch the thread; Edit/Delete of a row disabled until it has its
  server id.
- suggested payee: `opId` becomes the key; on replay refetch the owner's payee list and resolve
  as today (archived / merged / deleted handling unchanged). Payee, rule and acceptance keep
  distinct keys (the store is keyed by user + key only).
- csvImport `ensureAccounts`: drop `requestId`, keep its key.
- onboarding: drop `ops`/`claimedElsewhere`; persisted drafts with `ops` still load. A step's
  key lives with the draft step; a 409 replay is success: refetch the user (step shows done) and
  re-call the step with a fresh key when the screen needs its returned mappings (the server
  answers a done step with 200 and the current mappings).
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
- post/skip-recurring with a stale `expectedNextPaymentAt` → `recurring.occurrence_moved`, no
  transaction left behind; matching or absent value → posts.
- post-recurring: replay of a non-final and of the final post → 409 with the transaction id; fresh
  key on a completed series → `recurring.completed`.
- import-queued-event: two overlapping submissions, and import vs skip, on two PostgreSQL
  connections → one transaction, link linked to it; read failure after commit → resend with the
  same key → 409 with the transaction id.
- link-account / retry-event / reimport-link with a key: replay → 409 with no child resource.
- SPA: no answer, edit, Save → the current payload under the kept key; 200 → done; 409 → fetch
  by resourceId, equal → done, different → reopen with the edit pending, nothing else written; a
  handler 4xx with no unanswered attempt → next Save uses a new key; 402 after a lost answer keeps
  the key; a handler refusal under a kept key triggers one same-key resend (409 → replay path) and
  the key stays kept; final-payment stale tap
  → `occurrence_moved` (field `expectedNextPaymentAt`), not `recurring.completed`; quick Post tapped twice, or
  from Account then Inbox, or after a reload on a stale cache → one transaction, the second read
  as done via `occurrence_moved` or the replay.
- comments: replay → 409 with the comment id; legacy foreign body id ignored.
- onboarding: each step without id, replay after commit (fresh key → 200; same key → 409),
  concurrent tabs write once.
- apiparity: the harness gets per-call keys where scenarios now depend on them; retry scenarios
  reuse the key on purpose and assert the exact 409, the original id and the stored count before
  normalisation (an `err:` label alone would accept a 200); comment scenarios
  capture returned ids; onboarding "blank id" scenarios must not complete the step and empty the
  later positive scenario. Counts never shrink.
- Vitest for each SPA site in D6.

## Out of scope (follow-up issues)

- A recurring edit form submits the `nextPaymentAt` it displayed, so a post from another session
  while the form is open is rewound by its Save. This is true of every recurring edit today; the
  recovery reopen in D6 inherits it rather than adding it.
- Import link races that exist today independently of this change: concurrent `reimport-link`
  (delete-and-recreate with the same id) and `unlink-account` clearing `event_id` of a link another
  request just linked.

- Creates whose body id IS the entity id: `create-budget`, `clone-budget` (`newId`), budget
  `create-folder`, `create-envelope`, `create-import-rule`.
- Idempotency middleware hardening: `Find` errors fail open; a malformed key disables the guard;
  two concurrent same-key requests → the loser gets a 500 (no duplicate write); a request that
  commits several transactions (rule apply, SimpleFIN sync) records the key in the first one.
- An optional stable key for MCP write tools.

## Verification owed by the table-drop follow-up

A retained key with a null resource across the upgrade; editing a comment created before it;
booting the preceding guard-free binary on the dropped schema on both engines; `data:import-sqlite`
refusing a mismatched migration set, then importing a migrated copy.

## Accepted risks

- A form left open with a kept key for longer than the server's 90-day key retention can, on its
  next Save, duplicate an entity whose earlier save had landed.
- A form's kept key does not outlive the form: a session expiring mid-save (the 401
  redirects to sign-in) or a page reload, followed by a fresh Save of the same form, can duplicate
  a recurring template or a comment whose first save had landed. Recurring posts and queued
  imports stay safe through the occurrence check and the link lock.

- A cross-origin client older than v1.8.0 fails CORS preflight (decision 7).

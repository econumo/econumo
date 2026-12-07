# Idempotency-Key on every create (#461) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Retire the body-`id` claim (`OperationGuard`) on the eleven former callers so `Idempotency-Key` is the only create dedup, with the server-side guards (occurrence check, link lock) and SPA key handling the design requires.

**Architecture:** Server tasks first, each leaving the tree building and every test green, goldens included: parity harness support, new guards (occurrence check, link lock), then each feature stops claiming while the `ops` parameters stay (unused), then one task deletes the guard and every `ops` parameter. SPA tasks follow: one shared kept-key module with the API/DTO changes and their quick callers, then the dialogs, then the remaining sites.

**Tech Stack:** Go 1.27 (`GOTOOLCHAIN=go1.27.1`, go at `/usr/local/go/bin`), sqlc v1.30 via `go generate ./internal/infra/storage/sqlc`, SQLite + PostgreSQL; React 19, TanStack Query, vitest, oxlint, pnpm.

**Spec:** `docs/superpowers/specs/2026-12-06-idempotency-key-creates-design.md` (D1-D8 below refer to it). Codex review rounds: `/home/dmitry/dev/econumo/research/461/`.

## Global Constraints

- Never let a client-supplied id become an entity id (#443).
- The `operation_requests_ids` table, its migrations and its generated `OperationRequestsID` model stay in this PR (the drop is a follow-up).
- New error code: `recurring.occurrence_moved`, constant `errs.CodeRecurringOccurrenceMoved`, registered in `errs.AllCodes`; catalogue key `occurrence_moved` as a sibling of `completed` inside the existing `errors.recurring` object (`locales/en.json` ~line 3088) in all 11 locales. `en`: "This payment was already posted or skipped." Respect each catalogue's register (de Sie, nl u, fr vous, pt European).
- The replay answer (`httpx.WriteReplay`) is HTTP 409 with numeric `code: 409`, a translated `message`, `errors: {}` and an optional `resourceId`; it carries NO string code. Clients detect a replay by status 409 only.
- apiparity/mcpparity scenario counts never shrink. A task that changes a response regenerates the affected goldens IN THAT TASK (`UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ ./internal/test/mcpparity/`), inspects the diff, then runs the same command without `UPDATE_GOLDEN` and sees it pass. Never hand-edit a golden.
- `.sql` files ASCII only; a `;` never alone on a line.
- A task that changes a request DTO updates the handler's swag annotation text (descriptions that promise body-id replay) and runs `make swagger` in that task.
- Comments: only the why. Keep `// @…` blocks and generated markers.
- Go task check: `go build ./... && go vet ./...`, then the task's listed `go test` packages (no `-run` flag between packages). PostgreSQL tests: `DBTEST_ENGINE=pgsql DATABASE_TEST_PGSQL_URL=… go test -tags enginecompare -count=1 …` (throwaway pgsql recipe in memory `go-toolchain-env.md`); when no local PostgreSQL is available, the task records that the test must run in the PostgreSQL CI job, and Task 11 checks the CI log shows it executed (`-v` output names the test).
- SPA task check, in `web/`: `pnpm vitest run <touched tests>`, `pnpm lint`, `pnpm exec tsc -b`.
- Commit per task (`feat:`/`refactor:`/`docs:`/`test:` prefix), ending with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. A CSV chunk or onboarding step whose nested create pinned, then failed and rolled back: a same-key resend must run, not answer 409 (Task 3, Task 5).
2. Two overlapping `import-queued-event` (and import vs skip) on two PostgreSQL connections: exactly one transaction, the link linked to it (Task 2).
3. Quick Post on a stale occurrence, including the final one: `occurrence_moved`, never a second transaction, never `recurring.completed` (Task 1, Task 8).
4. Kept key: no answer, edit, Save → 409 → only the fields edited after the first unanswered attempt are overlaid, reopened in update mode (Task 9).
5. A replay of each create answers 409 with the created id; the same ignored body id under two keys makes two entities (Task 3).

---

### Task 0: apiparity per-call keys and raw replay assertions

**Files:** `internal/test/apiparity/apiparity.go` (`Call`), `internal/test/apiparity/harness.go` (`Harness.Replay`), `internal/test/apiparity/smoke_test.go`.

**Produces (new `Call` fields, next to the existing `CaptureIDInto`/`PathID`):**
- `IdempotencyKey string`: sent as `Idempotency-Key` when non-empty; empty = header absent (today's behavior).
- `ExpectStatus int`: when non-zero it REPLACES the default check (2xx, or non-2xx for an `err:` label) with an exact status check.
- `ExpectResourceID *string`: when set, the raw response's `resourceId` must equal `*ExpectResourceID` (point it at an earlier call's `CaptureIDInto` variable); `ExpectNoResourceID bool` asserts the field is absent.
These checks run on the raw response BEFORE UUID normalisation; a mismatch fails the test and stops golden generation before any file is written, also under `UPDATE_GOLDEN=1`. Earlier ids are reused through the existing `CaptureIDInto` / `PathID` mechanism (and the same pointer read when building a later body).

- [ ] Step 1: unit test in `smoke_test.go`: `create-transaction` (it already records its id as the key's resource) with key K and `CaptureIDInto: &first`, then the same request with K → `ExpectStatus: 409, ExpectResourceID: &first` passes; a deliberately wrong expectation fails without writing a golden.
- [ ] Step 2: implement; existing goldens unchanged (`go test ./internal/test/apiparity/` passes without `UPDATE_GOLDEN`).
- [ ] Step 3: commit `test: apiparity per-call idempotency keys`.

### Task 1: Occurrence check on post/skip-recurring (D3)

**Files:**
- Modify: `internal/shared/errs/codes.go` (constant + `AllCodes`), `locales/*.json` (11), `internal/model/recurring_dto.go` (`PostRecurringTransactionRequest`, `SkipRecurringTransactionRequest` and their `Validate`), `internal/recurring/post.go`, `internal/recurring/skip.go`, `internal/recurring/usecase.go` (helper), `internal/recurring/api/recurring.go` (swag text), `internal/test/apiparity/catalogue_recurring.go` (one stale-occurrence scenario for post and one for skip).
- Test: new `internal/recurring/api/occurrence_test.go`; extend the mid-post trigger test in `internal/recurring/api/end_date_test.go` (~line 300).

**Produces:**
- `ExpectedNextPaymentAt *string \`json:"expectedNextPaymentAt,omitempty"\`` on both requests. Omitted (nil) bypasses the check; a supplied value must parse as `datetime.Layout` or `Validate` returns a field error keyed `expectedNextPaymentAt`.
- `func errOccurrenceMoved() error`: a validation error with field `expectedNextPaymentAt` → message code `errs.CodeRecurringOccurrenceMoved`.

- [ ] Step 1: tests (post requests keep a valid legacy `id` until Task 3):
  - post: stale value → 400 with `errors.expectedNextPaymentAt` (exact `en` message), zero transactions, template unchanged; matching → 200; omitted → 200; malformed → 400 field error.
  - post on a completed series: stale → `occurrence_moved`; matching → `recurring.completed`.
  - extend the mid-post trigger test: the trigger moves `next_payment_at` during the insert (and a variant that also sets `completed_at`); request carries the pre-trigger value → `occurrence_moved` field error; the refusal rolls back the trigger's own changes too, so assert the PRE-REQUEST `next_payment_at` and `completed_at`, and zero posted transactions.
  - skip: stale/matching/omitted/malformed, and completed stale/matching, same expectations.
- [ ] Step 2: run, expect FAIL.
- [ ] Step 3: implement. Post: compare right after the first read's access check (before the unlocked completed check), and again immediately after the locked re-read, BEFORE the completed check and `RecurringPosted`. Keep the insert-before-lock order. Skip (`internal/recurring/skip.go`): compare after `checkWriteAccess` (~line 28) and before the `IsCompleted` check (~31).
- [ ] Step 4: regenerate + inspect + re-run parity goldens; `make swagger`; `go test ./internal/recurring/... ./internal/model ./internal/test/i18ntest ./internal/test/apiparity ./internal/test/mcpparity` PASS; commit.

### Task 2: Import link lock and composite resources (D2, D1 import rows)

**Files:**
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/imports.sql` (new `LockImportLink`), regenerate (`go generate ./internal/infra/storage/sqlc`), `internal/imports/repository.go` (`LockLink`), `internal/imports/repo/` (querier interface + both adapters), `internal/imports/queue.go` (`ImportQueuedEvent`, `flipLink` for skip/unskip), `internal/imports/accountlink.go` (link-account placement loop, ignore-account skip loop, link-account resource), `internal/imports/ingest.go` (retry-event, reimport-link, full-scope Apple Wallet ingest resources).
- Test: new `internal/imports/link_lock_pgsql_test.go` (model on `internal/imports/tipadopt_lock_pgsql_test.go`: two one-connection PostgreSQL pools on the same test schema, a barrier holding the first writer inside its transaction while the second attempts); `internal/server/idempotency_test.go`.

**Produces:** `LockLink(ctx context.Context, id vo.Id) error` on the imports `Repository`: pgsql `SELECT id FROM import_transaction_links WHERE id = $1 FOR UPDATE`; sqlite the same SELECT without `FOR UPDATE` (writers are serialised). No row → the existing not-found error.

- [ ] Step 1: tests.
  - pgsql (`TestImportLink…`, build tag as the model file, distinct legacy transaction ids per call so the still-active operation guard cannot decide the outcome): import then skip → skip gets `import.link_not_queued`; skip then import → both succeed (manual import accepts a skipped link); import vs import (same label too) → one success, the other `import.link_not_queued`. In EVERY case: exactly one transaction, its id on the `linked` link, exactly one label association per applicable label.
  - ordering: three-day match window, equal amounts, queued payments on days 8 and 10 (the day-8 link has the lower id), existing transactions on days 5 and 10 → mapping the card adopts both existing transactions and creates none.
  - server harness: fail only the imports feature's `AccountReader.AccountListForUser`. `BuildAPI` builds that reader inline (`internal/server/server.go` ~568), so add an optional imports-only reader decorator to the server wiring (a field on the build options/seams that `newIdempotencyHarness` in `internal/server/idempotency_test.go` can set); the decorator overrides ONLY `AccountListForUser` and delegates the rest. Do NOT use `breakAccountList()`, which also breaks the nested transaction create. → first response 500, one committed linked transaction, same-key resend → 409 with `resourceId == link.transaction_id`.
  - server harness, fixtures that really create a child transaction: link-account, retry-event, reimport-link, full-scope Apple Wallet ingest with a key → stored key row resource NULL, replay → 409 with no `resourceId`.
- [ ] Step 2: run, expect FAIL.
- [ ] Step 3: implement. Every link writer calls `LockLink` then re-reads the link (`GetLink`) BEFORE any write (labels, transaction, status); the status check uses the re-read row and keeps each endpoint's code (`import.link_not_queued` for import/skip, `import.link_not_skipped` for unskip). Bulk loops (placement, ignore): after the card mapping lock, lock and re-read the candidate links in ascending id order (deadlock-free), drop those whose re-read status no longer qualifies, then PROCESS the qualifying rows in the existing `external_posted_at DESC, id` order (`imports.sql` ~160; `convertQueued` in `accountlink.go` ~189 relies on it: the matcher, `matcher.go` ~56, picks the nearest eligible transaction and excludes ones already linked from the same source). `import-queued-event` calls `SetIdempotencyResource(ctx, transactionID)` after `UpdateLink`; link-account, retry-event, reimport-link and full-scope ingest call `SetIdempotencyResource(ctx, "")` after their nested creates.
- [ ] Step 4: `go test ./internal/imports/... ./internal/server` PASS; `go vet -tags enginecompare ./internal/imports/...`; set `GOFLAGS=-v` on the existing `make test-repo-pgsql` step in `.github/workflows/go-tests.yml` (~158) so CI prints named passes; `DBTEST_ENGINE=pgsql go test -tags enginecompare -count=1 -v ./internal/imports -run '^TestImportLink'` PASS (or recorded for CI); regenerate/inspect parity if responses changed; commit.

### Task 3: Creates stop claiming (D1)

The `ops` constructor parameters and `port.OperationGuard` stay (unused) until Task 6.

**Files:**
- Use cases (each sets `SetIdempotencyResource(ctx, id)` AND `PinIdempotency(ctx)` inside its transaction after the last write, so a failure while building the response after commit keeps the key): `internal/{account,category,label,payee,tag}/create.go`, `internal/currency/manage.go`, `internal/recurring/create.go`, `internal/recurring/post.go` (stop forwarding `req.Id`; replace the `refusePostOfCompleted` call with `errCompleted()`; `SetIdempotencyResource(ctx, created.Item.Id)` + `PinIdempotency` after `Save`), `internal/transaction/create.go`.
- DTOs in `internal/model/{account,category,label,payee,tag,currency,recurring,transaction}_dto.go`: drop `Id` and its validation from the CREATE requests and `PostRecurringTransactionRequest`; the shared recurring validator keeps id validation for update/skip/delete. Add/adjust `internal/model/*_dto_test.go`.
- Readers: `internal/account/api/account.go:33` and `internal/category/api/category.go:34` log `res.Item.Id` on success instead of `req.Id`.
- Literals: `internal/server/glue_transaction.go`, `internal/onboarding/steps.go`, `internal/imports/{ingest,queue}.go`, the six MCP create tools (`internal/{account,category,label,payee,tag,transaction}/mcp/mcp.go`), every test literal.
- Test doubles: `internal/imports/ingest_test.go` (~152) and `internal/imports/api/harness_test.go` (~273) fakes mint one id per create (`vo.NewId()`), insert/label/return under it; dependent fixtures use the returned id.
- CSV chunk: the chunk use case (`internal/transaction/import.go`) calls `SetIdempotencyResource(ctx, "")` after its nested creates.
- Swag text for the changed handlers; parity catalogues for blank-id scenarios (`internal/test/apiparity/catalogue_*.go`).
- Test: `internal/server/idempotency_test.go`; features' tests asserting "Operation is locked".

- [ ] Step 1: tests.
  - `idempotency_test.go` table over create-account, -category, -label, -payee, -tag, -currency, -recurring-transaction, -transaction: same key twice → second 409, `resourceId` = first `data.item.id`; two keys, same ignored body `id`, distinct names/codes → two entities, neither with that id; no body `id` → 200.
  - post-recurring replay (a non-final and the final occurrence) → 409 with the transaction id, one transaction, one label join (move the assertion of `internal/recurring/api/label_test.go` ~328 here); a fresh key on the now-completed final series → `recurring.completed`.
  - category post-commit failure: make the post-commit list read fail (seam as in Task 2) → 500; same key → 409 with the stored category id; exactly one row.
  - CSV rollback: inject a `SaveTransaction` failure AFTER the row created a new category (not a malformed row: those are counted as skipped and return 200) → non-2xx, no category, no transaction, no key row; remove the failure, resend the same multipart body + key → 200, one import; resend again → 409 without `resourceId`.
  - Former "Operation is locked" tests get fixture-specific outcomes, not a blanket rule. A second post to a series whose final payment already landed (`internal/recurring/api/end_date_test.go` ~121) must still leave ONE transaction: same key → 409 (server harness); fresh key with the old `expectedNextPaymentAt` → `occurrence_moved`; fresh key with the advanced date or none → `recurring.completed`. Direct service creates (`internal/label/create_test.go` ~55 etc.) use distinct valid names. Otherwise the feature-level test (service calls, or `api/` harnesses whose authenticator has no idempotency store, e.g. `internal/label/create_test.go` ~55, `internal/recurring/api/harness_test.go` ~145) becomes "body id ignored" (two entities); the keyed-replay assertions live in the real server harness (`internal/server/idempotency_test.go`) above.
  - Parity: keep the empty create-account request as a 400 for `name`, `currencyId`, `icon` (`negative_paths.golden` ~38, without `id` now); add a separate valid 200 case carrying an ignored `id`.
- [ ] Step 2: run, expect FAIL.
- [ ] Step 3: implement.
- [ ] Step 4: `make swagger`; regenerate/inspect/re-run parity goldens (blank-id error cases disappear from the affected catalogues; keep the scenario count: a fixture whose SOLE validation error was `id` becomes a "body id ignored" 200 scenario; fixtures with other errors stay 400 without the `id` entry); `go vet -tags enginecompare ./internal/... && go vet -tags aieval ./internal/...` (tagged tests such as `internal/payee/create_lock_pgsql_test.go` ~82 and `internal/transaction/handedit_pgsql_test.go` ~41 build the removed fields); `go test ./internal/{account,category,label,payee,tag,currency,recurring,transaction,imports,onboarding}/... ./internal/model ./internal/server ./internal/test/apiparity ./internal/test/mcpparity` PASS; commit.

### Task 4: create-comment mints its id (D4)

**Files:** `internal/budget/comments.go`, `internal/model/budget_dto.go` (`CreateCommentRequest` drops `Id`), `internal/budget/mcp/mcp.go` (~431), `internal/budget/comments_test.go`, `internal/budget/period_read_test.go`, `internal/budget/api/savings_lock_pgsql_test.go` (~240), `internal/test/apiparity/catalogue_budget_comments.go`, budget swag text.

- [ ] Step 1: tests: body `id` X → stored comment id ≠ X; a body id equal to another author's comment id → a new comment, the other row untouched; same key twice through the server harness → 409 with the comment id, one row.
- [ ] Step 2: FAIL.
- [ ] Step 3: implement: `vo.NewId()`, drop the claim, the retry-returns-own-row branch and its re-check; `SetIdempotencyResource` + `PinIdempotency` after the insert. Parity: `CaptureIDInto: &ownerID` and `CaptureIDInto: &guestID` on the creates, used by later edit/delete calls; the owner's retry reuses the owner's key with `ExpectStatus: 409, ExpectResourceID: &ownerID`; stored count checked.
- [ ] Step 4: `make swagger`; regenerate/inspect/re-run parity; `go test ./internal/budget/... ./internal/model ./internal/server ./internal/test/apiparity ./internal/test/mcpparity` PASS; `go vet -tags enginecompare ./internal/budget/...`; commit.

### Task 5: Onboarding drops the claim (D5)

**Files:** `internal/onboarding/{steps.go,review.go}`, onboarding request DTOs in `internal/model`, `internal/onboarding/api/handler.go` (swag text ~29), `internal/server/onboarding_steps_test.go`, `internal/server/onboarding_import_test.go`, `internal/test/apiparity/catalogue_onboarding.go`.

- [ ] Step 1: tests.
  - Add an `idempotencyKey` argument to the onboarding HTTP test helper.
  - Extend the last-row-fails tests (~473 categories, ~621 accounts, and `TestSavePlan_FailureRollsBackAndNoBudgetIsAnError` ~736): after rollback no key row; corrected same-key resend → 200; same key again → 409 without `resourceId`. finish-import gets its own `{}` case (200) and keyed-replay case (409).
  - Fresh key after commit → 200, the step done, row counts unchanged AND the original row-key mappings returned.
  - ADD a concurrent-tabs test on PostgreSQL (the dbtest pool has one connection, `internal/test/dbtest/pgsql.go` ~60, so open two one-connection pools as in Task 2, synchronised with a barrier): two save-accounts with distinct keys → both 200 with the original mapping, exactly one row per account.
  - Cross-step tests that relied on another step's body id now assert the id is ignored.
  - Move the newly successful no-`id` case out of the shared validation fixture (~494, import ~218) into its own user so it cannot complete a step another case needs.
- [ ] Step 2: FAIL.
- [ ] Step 3: implement: steps stop calling `Ops` (field stays until Task 6); `begin`/`finish` keep the lock, step-done and terminal handling; each step calls `SetIdempotencyResource(ctx, "")`. Parity: isolate blank-id successes from the owner's later writes (own user), keep a same-key 409 case and a fresh-key 200 case.
- [ ] Step 4: `make swagger`; regenerate/inspect/re-run parity; `go test ./internal/onboarding/... ./internal/model ./internal/server ./internal/test/apiparity` PASS; `go vet -tags enginecompare ./internal/server/...`; pgsql test PASS or recorded for CI; commit.

### Task 6: Delete the guard (D7)

- [ ] Step 1, in order: delete `internal/infra/storage/sqlc/query/{sqlite,pgsql}/operations.sql`; remove the stale operation comments in both `categories.sql`; delete the generated `operations.sql.go` in `gen/sqlite` and `gen/pgsql` (sqlc does not remove obsolete files); run `go generate ./internal/infra/storage/sqlc` from the repo root; confirm the `OperationRequestsID` model is still generated.
- [ ] Step 2: delete `internal/infra/operation/` (with `guard_integration_test.go`); remove `port.OperationGuard`; remove every `ops`/`Ops` field and constructor parameter (`internal/{account,budget,category,currency,label,payee,recurring,tag,transaction}` service constructors, `internal/onboarding` `Steps`); remove the category repo's operation query aliases, interface methods and guard methods (stop before `hydrate`) and the raw-table test in `repo_integration_test.go`; rewire `internal/server/server.go` (`operationrepo.NewGuard`, ~380) and `internal/cli/container.go`; fix every caller passing `repo` or `nil` for the guard, test harnesses included.
- [ ] Step 3: `grep -rn "OperationGuard\|NewGuard\|Claim(\|MarkHandled(\|GetOperationId\|InsertOperationId\|MarkOperationHandled\|refusePostOfCompleted" internal cmd` → no matches (inspect any unrelated `Claim(` hit); `operation_requests_ids` appears only in migrations and the generated model.
- [ ] Step 4: `go build ./... && go vet ./... && go vet -tags enginecompare ./internal/... && go vet -tags aieval ./internal/...`; `go test ./internal/...` PASS; commit.

### Task 7: MCP check, CORS, docs (D8)

**Files:** `internal/web/middleware/middleware.go` (~178) and `middleware_test.go` (~153), `CLAUDE.md`, `docs/regression-test-plan.md`.

- [ ] Step 1: confirm no MCP create tool sets `Id` (done in Tasks 3/4; budget/folder/envelope/clone tools keep theirs).
- [ ] Step 2: remove `X-Request-Id` from `Access-Control-Allow-Headers`; update that expectation and keep the assertions that the server-minted `X-Request-Id` response header is still exposed.
- [ ] Step 3: CLAUDE.md, scoped to the affected creates: API conventions (`Idempotency-Key` dedups the eleven former claim callers; their body `id` is ignored; the pinned list adds category/label/payee/tag/currency/recurring create, post-recurring, create-comment; MCP unguarded); Onboarding ("one server write in one transaction (user row lock, then the step-done check)", no operation-id claim); Recurring (posting guarded by `Idempotency-Key` and the occurrence check); Backend layout drops `operation` from `infra/`. Regression plan: comment retry, onboarding replay, recurring double tap and stale tap, queued import double submit, suggested payee after a lost answer, recurring dialog lost answer then edit.
- [ ] Step 4: `make go-test` PASS (full smoke: build, vet, gofmt, OpenAPI fresh, sqlite tests, coverage); commit.

### Task 8: SPA kept-key module, API/DTO changes, quick Post/Skip (D6)

**Files:**
- Create: `web/src/lib/keptKey.ts`, `web/src/lib/keptKey.test.ts`.
- Modify: `web/src/api/recurring.ts` (`createRecurring`, `updateRecurring`, `postRecurring`, `skipRecurring` take `WriteOptions`), `web/src/api/dto/recurring.ts`, `web/src/api/imports.ts` (`importQueuedEvent` takes `WriteOptions`), `web/src/api/dto/imports.ts` (~157 nested create), `web/src/features/recurring/{postPayload.ts,postPayload.test.ts,queries.ts,useRecurringForm.ts}` (`buildRecurringPayload` ~140 returns a create DTO without `id`; the dialog adds `form.id` only for update, `RecurringDialog.tsx` ~108), `web/src/features/transactions/TransactionDialog.tsx` (~223: post passes `expectedNextPaymentAt` from `params.postRecurring.nextPaymentAt`; queued import passes the field-by-field nested payload), `web/src/features/imports/queries.ts` (`useImportQueuedEvent` ~367 invalidations), `web/src/features/accounts/AccountPage.tsx` (~513), `web/src/features/inbox/DueRecurringSection.tsx` (~66), `web/src/features/search/GlobalSearchDialog.tsx` (~331), their tests.

**Produces (`keptKey.ts`):**
- `type Answer<T> = { kind: 'ok'; data: T } | { kind: 'replay'; resourceId: string | null } | { kind: 'refused'; error: unknown } | { kind: 'unsettled'; error: unknown } | { kind: 'user_changed' }` (returned immediately, with no request, when the user changed before either send; the dialog keeps its values and key and does not enter the refusal resend path)
- `classify(error): 'replay' | 'refused' | 'unsettled'`: Axios `response.status === 409` → replay (read optional string `response.data.resourceId`); no response, 5xx, 401, 402, 429 → unsettled; other 4xx → refused.
- `class KeptKey { key(): string; readonly kept: boolean; beginAttempt(): void; markEdited(field: string): void; edited(): ReadonlySet<string> }`: mints a UUIDv7 with the client's existing minting helper. `beginAttempt()` is called when a send starts; edits marked from then on (also while the request is pending) are recorded for that attempt and retained if it becomes `unsettled` (the key becomes `kept` and keeps recording); if the attempt settles otherwise, the attempt's record is dropped unless the key was already kept; `refused` while not kept rotates the key; `replay` never rotates.
- `KeptKey` is bound to the user id of the first attempt (from the auth store); `sendWithKeptKey` checks the current user before every send (first Save, later Saves, the automatic resend) and the caller checks it before applying a replay result; a different user → a local `user_changed` outcome, no request, the form keeps its values (a new KeptKey is minted only on a fresh open).
- `sendWithKeptKey<T>(kk, send: (key: string) => Promise<T>): Promise<Answer<T>>`: under a kept key, a `refused` answer triggers ONE same-key resend (2xx → ok, 409 → replay, else refused, key kept).

**DTO/wire rules:**
- `RecurringDto` gets an explicit `id: Id`; `CreateRecurringDto` has no `id`; `updateRecurring` takes `UpdateRecurringDto = CreateRecurringDto & { id: Id }`.
- Post and nested queued-import payloads are built by functions that construct the wire object field by field (no spread of the form DTO), so the local transaction id never reaches the wire; skip keeps its target template `id`.
- Post and skip send `expectedNextPaymentAt` = the template's displayed `nextPaymentAt` (the occurrence the user acted on), separate from the editable posting date.
- Ordinary transaction create keeps its offline id and its wire adapter (`web/src/api/transaction.ts` ~27) untouched.

- [ ] Step 1: tests.
  - `keptKey.test.ts`: real replay envelope (status 409, localized `message` in a non-English locale, `errors: {}`), with and without `resourceId` → replay, key unchanged, no second send; 402/401/429/5xx/network after send → unsettled and kept; a refusal under a kept key → exactly one resend with the same header, then each of 2xx / 409 / refusal; a refusal while not kept → next `key()` differs.
  - `postPayload.test.ts`: the existing `first.id` assertion becomes "no `id` on the wire", `expectedNextPaymentAt` present.
  - Quick Post: the msw fixture applies a given occurrence at most once and records each request's `Idempotency-Key` and `expectedNextPaymentAt`; two taps (Account then Inbox) carry different keys and the same date, exactly one transaction is stored; the second answers `occurrence_moved` (`apiFieldErrors(err, 'expectedNextPaymentAt')`) → preview dismissed, success invalidations run, no error toast; a stale preview restored after remount, including the final payment; Global Search's caller the same; a replay 409 → same quiet path. Skip the same.
- [ ] Step 2: FAIL.
- [ ] Step 3: implement. The quick callers treat `occurrence_moved` and replay as handled; the post mutation still rejects with the raw error so Task 9's dialog can apply its own rules. One `invalidateAfterRecurringWrite` (recurring, budget upcoming, low-balance, transactions, accounts) and one `invalidateAfterQueuedImport` (those + import queue, source history, sources, suggestions), used by the success handlers (after their cache patches, which stay success-only because they read `item`, `accounts`, `nextPaymentAt`) and by the replay path. The handled replay and stale-occurrence paths reject the mutation, which skips the app-wide `MutationCache.onSuccess` (`web/src/lib/appQueryClient.ts` ~45/~62), so they also call `invalidateAfterWrite(queryClient)`; tests assert the flow report, net-worth report and import suggestion keys are invalidated alongside the feature keys.
- [ ] Step 4: vitest (touched + `metrics-coverage`, `offline-coverage`), lint, `tsc -b` PASS; commit.

### Task 9: SPA dialogs: recurring create, post dialog, queued import (D6)

**Files:** `web/src/features/recurring/{useRecurringForm.ts,RecurringDialog.tsx}` (~390), `web/src/features/transactions/{TransactionDialog.tsx,useTransactionForm.ts}` (~223, ~581), `web/src/features/imports/queries.ts`, `locales/*.json` (two UI keys), their tests.

- [ ] Step 1: tests, for each of the three flows (recurring create, post dialog, queued import):
  - no answer → user edits a field → Save sends the CURRENT payload with the SAME header.
  - then 409: fresh read equal on edited fields → success path (dialog closes, invalidations).
  - 409 with the server row differing on an edited field AND an untouched field changed meanwhile (for recurring: an advanced `nextPaymentAt`) → toast, dialog reopened in UPDATE mode on the server id, showing fresh values with only the edited fields overlaid; zero writes on reopen; an explicit Save sends an update with its own new key.
  - delayed answer: Save pending, the user toggles a label, the request then fails unanswered; the server meanwhile advanced `nextPaymentAt`; Save → 409 → the reopened form holds the toggled label AND the advanced date.
  - post dialog / queued import: Save → 409, the fresh GET held open, the user changes the description, the GET resolves → the reopened form has the new description and the server's untouched classification; data loading that auto-patches classification marks nothing.
  - recurring from a transaction: lost answer, the user changes ONLY the schedule, server advanced `nextPaymentAt` → 409 → the reopened form and the following update keep the server's advanced date.
  - late recovery: GET held open, the user cancels and opens a different form, the old GET resolves → the second form and its edits are untouched. Same with the same-key resend POST held open and a second form of the SAME dialog type opened and edited, then the POST returns 200 → the second form stays open with its edits.
  - hidden folder: a post or queued import into an account in a hidden folder → 409 → the transaction is found and reopened with the user's edit intact (not "no longer available").
  - invalid input during the held GET: the user types `12abc`, the saved amount is `12` → reopened with `12abc`, not closed.
  - user switch: lost answer, another tab signs in as a different user who can write to the same account → the dialog's next Save, the automatic resend and any replay result are refused locally; zero POSTs under the second user.
  - calculator amount: lost answer, amount typed as `5+5`; server saved `10` → 409 closes as success; server row `9` → reopened form shows `5+5`, and an explicit Save sends `10`. A recovered category edit on a queued import still triggers the import-rule prompt on explicit Save.
  - transfer across currencies: lost answer, the user edits only the source amount, the server's recipient amount was corrected elsewhere → 409 → the reopened form and the following update keep the server's recipient amount.
  - an older recurring-list request held in flight when the 409 arrives does not satisfy the fresh read.
  - 409 and the fresh read succeeds without the id → "saved, no longer available" message, values and key kept; a FAILED fresh read → retry message, values and key kept.
- [ ] Step 2: FAIL.
- [ ] Step 3: implement. Fresh read: recurring → `await recurringApi.getRecurringList()` started after the 409 (NOT `fetchQuery`, which can join an in-flight pre-commit fetch), find by id; transactions → `await transactionApi.getAccountTransactionList()` with no account ids (NOT `getTransactionList()`, which omits accounts in hidden folders), find `resourceId` in `items` and resolve its author from `authors` (not the IndexedDB store, which writes in the background). Only a successful read without a match means unavailable. Reopen by remounting the dialog with a React `key` (or an explicit reset) in update mode with the server id. Mark by user INTENT, never by state diff: each user action marks exactly the field its own control edits; values a reducer DERIVES from that edit are never marked. Examples: a source-amount edit marks only `amount` (the recalculated `amountRecipient`, `TransactionDialog.tsx` ~150/~439, is marked only when the user types in its own input); a schedule selection marks only `schedule` even though `useRecurringForm` (~184) recomputes `nextPaymentAt` from the source transaction; `nextPaymentAt` is marked only when the user operates a date control. Keep Save pending (a recovery state the button reads) from the send through the fresh read, with fields still editable; capture a per-open form token at submit and check it before closing or replacing a form on EVERY outcome (direct 200, same-key resend 200, replay recovery, refusal): Cancel or opening another form makes a late result a no-op for the UI (the success invalidations still run). Track USER actions only: automatic patches (e.g. `TransactionDialog.tsx` ~132 `patch(scrubbed)` when classification data loads) go through an unmarked path. Recovery reads the form's CURRENT edited values when the fresh read resolves, not the values captured when Save started, so an edit made while the request or the GET is pending survives. Mechanism: each user action in `useRecurringForm` (~180) and `useTransactionForm` (~231) supplies the fields it intentionally edits; only those fields are checked for a value change before calling `markEdited`; automatic patches supply no fields (a classification toggle that passes the whole form to `patch` supplies only the toggled field, and the schedule changes that bypass `patch` in `RecurringDialog.tsx` ~146/~286 supply `schedule`). Comparison and reopen: validate each marked amount with the submit validator first (invalid input such as `12abc`, which `evaluatedAmount` would read as `12`, counts as DIFFERENT and keeps its raw text on reopen), then compare valid amounts by their submitted numeric value (calculator text such as `5+5` evaluates through `web/src/lib/decimal.ts` ~28 as it does on submit); reopen by initializing the edit form from the FETCHED server DTO (so `ruleDiff`, `TransactionDialog.tsx` ~246, still sees the server row and the import-rule prompt still works), then overlay the marked RAW inputs onto form state (so calculator text is not normalized by the edit initializer, `useRecurringForm.ts` ~71). New UI keys (both messages) in all 11 catalogues.
- [ ] Step 4: vitest, lint, `tsc -b`, `go test ./internal/test/i18ntest` PASS; commit.

### Task 10: SPA comments, suggested payee, CSV accounts, onboarding, remaining body ids (D6)

**Files:** `web/src/features/budgets/{CommentThread.tsx,queries.ts}` (~820), `web/src/api/budget.ts` (~282), `web/src/features/imports/{queries.ts,RulePromptDialog.tsx}` (~451), `web/src/features/csvImport/upload.ts` (~222), `web/src/features/onboarding/{useDay0.ts,finishImport.ts,draft.ts,onboardingRoutes.test-utils.ts}`, `web/src/features/accounts/AccountDialog.tsx`, `web/src/features/classifications/queries.ts`, `web/src/features/currencies/queries.ts`, matching `web/src/api/*.ts` and DTOs.

Scope of "no body `id`": create-account, -category, -label, -payee, -tag, -currency, -recurring, create-comment, post-recurring, the nested queued-import payload, and the four onboarding writes (save-categories, save-accounts, save-plan, finish-import: `web/src/api/onboarding.ts` ~121; finish-import sends `{}`). Budget, clone, budget folder/envelope and import rule creates KEEP their entity ids.

- [ ] Step 1: tests.
  - Comments: one key per pending (budget, element, period, text); pending rows carry an explicit `pending` marker; `createComment` resolves to an unwrapped `BudgetCommentDto` and only the matching pending row is replaced by it; Edit/Delete disabled while pending; a 409 refetches the thread and settles the composer with no rollback and no error toast.
  - Suggested payee (`web/src/features/imports/queries.ts` ~143, `suggestionRule.ts` ~41): on 409, `await payeeApi.getPayeeList()` started after the 409 (no joined query); record the confirmed create (`op.created = true`, kept) BEFORE awaiting the read, so a failed read keeps both the key and that state and creates nothing; a replacement create (new key) is allowed only after a successful owner-list read confirms the payee is absent. Tests: the payee POST loses its answer, the second payee POST gets a real 409 → the list is read and the payee resolved; a failed lookup → no third POST, then the next Save with a successful read confirming absence (payee deleted or merged) → exactly one replacement POST with a fresh key; both payee attempts share a header; the rule and the acceptance use distinct keys; the rule keeps its entity id.
  - CSV: the serialized create-account body has no `id`; a retry reuses the header.
  - Onboarding: FIRST change the mock (`onboardingRoutes.test-utils.ts`) to store committed keys per (user, header) and mappings per (step, row), answering a reused header with 409, and make its user GET read the committed `srv.option` so a refetch observes the completed step; register that handler BEFORE `coreHandlers` in `useDay0.test.tsx` (~37), whose fixed user GET (`web/src/test/fixtures.ts` ~403) would shadow it. Hold that GET after the 409 and assert the fresh-key mappings POST starts only after the GET returns the completed step. Client: replace `ops`/`claimedElsewhere` in `useDay0.ts` (~80) and `draft.ts` with a persisted per-step key passed through `writeConfig`, reading legacy draft data without error; assert the top-level `id` is absent on all four routes. Then: commit then lost response → same-key resend 409 → awaited user refetch; mappings still needed → fresh-key resend 200 with the mappings; a legacy draft with `ops` loads; remount keeps independent per-step keys.
- [ ] Step 2: FAIL.
- [ ] Step 3: implement.
- [ ] Step 4: vitest (touched + `metrics-coverage`, `offline-coverage`), lint, `tsc -b` PASS; commit.

### Task 11: Verify, PR, review

- [ ] `make go-test` and `make web-test` (full suites) PASS locally.
- [ ] Push `feature/idempotency-key-creates`; draft PR (repo template headings, bare @dmtrkzntsv, links #461, lists the follow-ups); CI green, and the PostgreSQL job's `-v` log shows `TestImportLink…` and the other pgsql tests executed.
- [ ] Review: `CODEX_REVIEW_MODEL=gpt-6.2-astra CODEX_REVIEW_EFFORT=max bash ~/.claude/skills/agent-review/scripts/review.sh --no-push --only codex,daybreak` (per the `agent-review` skill); fix, re-run until clean; mark the PR ready.
- [ ] File follow-up issues: table drop (with the spec's verification list), entity-id creates, middleware hardening, import link races (reimport-link, unlink-account), recurring edit `nextPaymentAt` rewind, MCP stable keys.

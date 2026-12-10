# Pending bank transactions Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A purchase an operator bridge reports as pending shows on its Econumo account right
after a sync, as a read-only "Pending at bank · not counted yet" card that never changes a
number.

**Architecture:** The bridge client (a `simplefin.Client` with `Options.Pending`) sends
`pending=1` and returns pending rows apart from booked rows. The imports sync stores them as a
per-mapping snapshot in a new table `import_pending_transactions`, replaced by each complete
sync under a credential and fetch-order fence, in the same transaction as the account's booked
rows. One new read, `GET /api/v1/import/get-pending-transaction-list`, serves every readable
account's rows to an in-memory SPA query that draws the account-page card, the balance hint
and the sidebar/tile marks.

**Tech Stack:** Go (stdlib `net/http`, sqlc, SQLite + PostgreSQL), React 19 + TypeScript
(TanStack Query, vitest, oxlint, lucide-react).

**Spec:** `docs/superpowers/specs/2026-12-09-pending-bank-transactions-design.md`. Every
decision in it stands. Readings this plan had to choose are listed under Open points at the end.

**Task packets:** an executor receives one task section plus Global Constraints. Each task
repeats what it needs (file lists, contracts, rules) and never points at another task for
content.

## Global Constraints

- Pending rows come ONLY from operator bridges (`bridge:<id>`). SimpleFIN is unchanged: no
  `pending=1` is sent to it, its pending rows are dropped exactly as today (a malformed
  pending row still becomes a failed event), and its sync writes nothing pending. The switch
  is `simplefin.Options.Pending`, set to `true` only for bridges in
  `importPullProviders` (`internal/server/services.go`).
- Pending rows are not transactions: no import event, no ledger link, no matcher, rules or
  AI, no run counter (imported, matched, queued, skipped, failed, amounts updated), no
  account revision bump (`txrevision`), no sort keys, nothing in IndexedDB, never in a
  balance, budget, report or low-balance warning.
- An **active mapping** is an `import_account_links` row with `mode = "import"` (the spec's
  "map"; the code's constant is `model.ImportAccountLinkModeImport`), a non-nil
  `account_id`, that account not deleted (and not missing), and the source's OWNER still
  having write access to it (owner, or accepted admin/user grant: `Service.writeAccess`).
  This is the dormant-mapping rule of `internal/imports/ingest.go` `resolve`.
- Pending row read rules: `id` required (trimmed, non-empty); `amount` a trimmed string
  matching `^-?[0-9]+(\.[0-9]+)?$`, stored VERBATIM (`"-4.50"` stays `"-4.50"`, never through
  `vo.Decimal`); time = `transacted_at` if an integer above 0, else `posted` if above 0, else
  none, where a time counts only when `1 <= n <= 253402300799` (9999-12-31 23:59:59 UTC,
  the last second both engines' timestamp columns hold), so an out-of-range `transacted_at`
  falls back to `posted`, then to none; an `id` containing a NUL byte (`\x00`) drops the
  row (PostgreSQL text cannot hold it); `payee` and `description` have every NUL removed,
  are trimmed and cut to 255 runes; anything that is not the expected JSON type reads as
  absent. An unreadable pending row is dropped silently, and never fails the booked rows.
- Currency of a stored row: the bank account's `currency` as fetched (`ExternalAccount.Currency`,
  trimmed), never converted.
- Fetch number: for a bridge source, before the transaction fetch is dispatched and outside
  any transaction, `seq := repo.NextPendingFetchSeq(src.ID)` runs ONE statement
  (`UPDATE import_sources SET pending_fetch_seq = pending_fetch_seq + 1 WHERE id = ? RETURNING pending_fetch_seq`).
  Each link stores `pending_applied_seq`, written on EVERY pending write by a sync (upsert or
  inactive-mapping clear). A write applies only when `seq > pending_applied_seq` of the link
  as read under its lock; otherwise it writes nothing. Two fetches sent within one second
  still get distinct, ordered numbers. A link that link-account or ignore-account creates
  or changes (remap, relink after unlink, map over ignore) gets
  `pending_applied_seq = ` the source's CURRENT `pending_fetch_seq`, read under the source
  lock, so a fetch already in flight can never publish its holds on the new mapping.
- Fetch-sent moment: `sentAt := s.clk.Now().UTC().Truncate(time.Second)`, taken right
  before the fetch. Used for `first_seen_at`/`last_seen_at`, the 14-day rule, the
  completeness test and `pending_checked_at`; never for ordering.
- Credential fence (server-side only): the pending write is skipped when the source's
  `credential_ciphertext` read under the source row lock differs from the one read before
  the fetch. Booked rows are processed either way.
- Lock order wherever pending rows of a bridge source are touched (sync, link, ignore,
  unlink, reconnect, disconnect), on PostgreSQL:
  1. `FOR KEY SHARE` on the source owner's `users` row (`KeyShareUser`);
  2. the source row (`LockSourceForPending`, `FOR NO KEY UPDATE`, returns the ciphertext and
     the current `pending_fetch_seq`);
  3. `FOR KEY SHARE` on every account the step will touch, in id order (`KeyShareAccount`:
     sync the link's mapped account; link-account the old and the new account; ignore and
     unlink the old account);
  4. the link (`LockAccountLink`, which returns the full current row the decision is made
     from), then transaction rows (`lockTipTargets`), then pending rows.
  Why: the user wipe (`internal/user/deletion_wipe.go` `lockForWipe` then
  `internal/server/glue_user_wipe.go` `Erase`) takes the user row `FOR UPDATE`, then the
  user's accounts `FOR UPDATE` (`LockAccountsByOwner`), then deletes, and the delete cascades
  `users` → `import_sources` → `import_account_links` and `accounts` →
  `import_account_links`. A sync holding the source or the link and then inserting a booked
  transaction (`transactions.user_id` and `account_id` foreign keys take `FOR KEY SHARE`)
  would wait on the wipe while the wipe waits on its source or link: a deadlock. Taking the
  key-share locks first makes both orders user → source/account → link. `FOR KEY SHARE`
  conflicts only with `FOR UPDATE`/delete, so it never waits on `LockRow` (`FOR NO KEY
  UPDATE`) or on other syncs. SQLite has no row locks: the four lock queries are plain
  SELECTs there. In sync these locks are taken at the START of the account's transaction.
  Non-bridge sources (SimpleFIN, Apple Wallet ingest) take no new lock.
- Activity checks (account deleted, owner write access) that fail with a database error
  fail the account's transaction; only a definite answer makes a mapping inactive.
- A pending fetch whose answer reported errors (`ErrorsReported`) but none readable as a
  warning adds one generic run error `"The bridge reported a problem with this sync"`
  (`bridgeErrorsMessage` in `sync.go`), so the run is `partial` and the sync messages say so.
- Complete view of now: the fetch's `ErrorsReported` is false (the answer's `errors` list was
  empty) AND the request's exclusive end (`FetchRequest.EndDate`) is not before `sentAt`.
  Only a complete view removes rows and sets `pending_checked_at = sentAt`
  (`pending_checked_at` is set by nothing else).
- Removal, complete view only: a stored row of the mapping that this answer did not report is
  deleted when it has no time, OR its time is inside `[FetchRequest.StartDate,
  FetchRequest.EndDate)` (start inclusive, end exclusive), OR its `last_seen_at` is strictly
  before `sentAt - 14*24h`. Otherwise kept.
- `pendingCount`: per committed mapping write, the mapping's stored rows after removal and
  the cap (kept older rows included), summed.
- Cap: at most 200 rows per mapping; keep undated first, then time descending, then
  `external_id` ascending; delete the rest.
- Wire: `GET /api/v1/import/get-pending-transaction-list`, always mounted, data
  `{"items":[{"id","accountId","sourceId","sourceName","payee","description","amount","currency","date","checkedAt"}]}`,
  `items` never `null`. `date` and `checkedAt` are UTC `"2006-01-02 15:04:05"` or `""`.
  Order: `accountId` ascending, then undated first, then `date` descending, then `id`
  ascending. `sourceName` is the bridge's configured display name; `sourceId` the import
  source's id (two users can connect the same named bridge to one shared account). The read
  runs in ONE read snapshot. Sync result gains a top-level additive integer `pendingCount`.
- Access to the new route: a `full`-scope token gets 200 (a `readonly` account too); no
  token, `read`, `ingest` and `mcp` tokens get the frozen 401. No MCP surface.
- Migration version `20261214000000` in BOTH `internal/infra/storage/migrations/sqlite` and
  `.../pgsql` (open branches already use 20261210 to 20261213).
- SQL files ASCII-only, a `;` never on its own line (end the statement's last line with it);
  regenerate with `(cd internal/infra/storage/sqlc && ~/go/bin/sqlc generate)` after every
  query edit. No `sqlc.slice`/`ANY(` (the repo has none): read per account, merge in Go.
  NULL ordering differs between engines: sort "undated first" in Go, never in SQL.
- Comments: only non-obvious why; none restating a name or signature. Leave Swagger `// @…`
  blocks intact; run `make swagger` whenever a handler block or a request/result DTO changes
  (`make go-test` fails on stale docs).
- Goldens only via `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/`, then inspect the
  diff; never hand-edit a golden.
- UI: hierarchy by card, tint and size, never bold (`font-medium`/`font-semibold` not added).
  The feature adds no write control, so no `useOnline` change. Every user-facing string is a
  catalogue key present in ALL 11 catalogues (`de en es fr it nl pl pt ru uk zh`, `en` the
  reference, same `{placeholders}`); registers: de Sie, nl u, fr vous, pt European. Each UI
  task adds its own keys to all 11.
- Analytics: no source or bridge name, payee or amount in any event property.
- Working directories: Go, `make` and `git` from the repo root; `pnpm` from `web/`. Go first:
  `export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`. Local verification is narrow
  (the touched Go packages; `pnpm vitest run <files>`; `pnpm exec tsc -b` (the type half of
  `pnpm build`); `pnpm lint`); full suites run in CI. `dbtest.New` tests run on both
  engines in CI.
- Non-goals stay untouched: editing/categorizing/moving a pending row, pairing with settled
  rows or Apple Wallet taps, pending rows offline after a cold start, the
  `econumo/bridge-example` repository.

## Review Focus

1. **SimpleFIN stays exactly as today.** A SimpleFIN client never sends `pending`, drops
   `"pending": true` rows, still forwards a malformed pending row as a failed event, and its
   sync takes no pending lock and writes nothing pending. A bridge sends `pending=1` on the
   transaction fetch only, never with `balances-only`. Tests: Task 1
   (`TestPending_SimpleFINUnchanged`, `TestPending_BridgeAsksOnTransactionFetchOnly`,
   `TestImportPullProviders_PendingOnlyForBridges`), Task 3
   (`TestPendingSync_NotAskedWritesNothing`), Task 4 (`TestImportPending_RealBridgeEndToEnd`).
2. **Removal only on a complete view.** An answer with warnings, or a historical range, only
   upserts; a complete view deletes undated, in-range and 14-day-stale rows and keeps an
   out-of-range row seen within 14 days. Tests: Task 3 (`TestPendingSync_RemovalRule`,
   `TestPendingSync_IncompleteViewsOnlyUpsert`).
3. **A stale fetch never writes, and nothing deadlocks.** A reconnect during the fetch, or a
   fetch whose number is not above the link's `pending_applied_seq` (a later-sent fetch
   finished first, even within the same second), leaves the stored rows untouched while
   booked rows still import; a failed fetch or an account missing from the answer changes
   nothing; the source lock comes before the link everywhere, so a remap and a sync on two
   PostgreSQL connections both finish. Tests: Task 3
   (`TestPendingSync_ReconnectDuringFetchWritesNothing`, `TestPendingSync_ReversedCompletion`,
   `TestPendingSync_AppliedSeqSkips`, `TestPendingSync_FailedFetchOrMissingAccountChangesNothing`,
   `TestPendingSync_ActivityErrorKeepsRows`, `TestPendingSync_ReversedCompletionWarningOnly`,
   `TestPendingSync_RemapDuringFetch`, `TestPendingSync_UnlinkRelinkDuringFetch`,
   `TestPendingLock_RemapVersusSync`, `TestWipe_PendingSyncVersusAccountOwnerWipe`).
4. **Who sees what.** The read lists only rows of active mappings of enabled bridges on
   accounts the caller can read (own or accepted share, read-only included); a removed
   bridge, an ignored/unmapped mapping, a deleted account, or a source owner who lost write
   access hides them, even from the account's owner; an unaccepted or revoked share sees
   nothing; all reads share one snapshot; `mcp`, `read`, `ingest` and no token get 401.
   Tests: Task 4 (`TestPendingRead_*`, apiparity `import_bridge_pending`,
   `import_pending_no_providers`), Task 3
   (`TestPendingCleanup_MappingChanges`).
5. **A hold changes no number.** The balance, the run counters, the account revision and the
   transaction list are unchanged by pending rows; the balance hint is extra text, a mixed
   currency hint reads "N pending"; the query is never persisted, so a cold start offline shows
   no card, while a warm page keeps showing it offline; a hold that settles becomes exactly one
   booked transaction. Tests: Task 3 (`TestPendingSync_StoresRowsForActiveMapping`,
   `TestPendingSync_HoldThenSettlement`), Task 4 (`TestImportPending_PendingOnlyChangesNothing`),
   Task 5 (`queryPersist` test), Task 6 (`pendingBank.test.ts`, `AccountPage.test.tsx`).

---

## File Structure

Backend:
- `internal/model/imports.go`: `ExternalPendingTransaction`, `ImportPendingTransaction`,
  `ImportPendingView`, `ImportAccountLink.PendingCheckedAt`, `ImportAccountLink.PendingAppliedSeq`.
- `internal/model/imports_dto.go`: `SyncImportSourceResult.PendingCount`,
  `ImportPendingTransactionResult`, `GetImportPendingTransactionListResult`.
- `internal/imports/simplefin/client.go`: `Options.Pending`, pending parsing.
- `internal/imports/provider.go`: `FetchResult.Pending`, `.PendingAsked`, `.ErrorsReported`.
- `internal/imports/{repository.go,ports.go,service.go,sync.go,accountlink.go,source.go}`,
  new `internal/imports/{pending.go,pending_read.go,pending_sync_test.go,pending_read_test.go,pending_lock_pgsql_test.go}`.
- `internal/server/import_pending_test.go`, `internal/imports/repo/pending_test.go`,
  `internal/imports/simplefin/pending_test.go`, `internal/server/import_pull_providers_test.go`.
- `internal/imports/repo/{repo.go,sqlite.go,pgsql.go}`, new `internal/imports/repo/pending.go`.
- `internal/infra/storage/sqlc/query/{sqlite,pgsql}/imports.sql`, generated `gen/{sqlite,pgsql}`,
  `internal/infra/storage/migrations/{sqlite,pgsql}/20261214000000.sql`.
- `internal/imports/api/{routes.go,pending.go}`; `internal/server/services.go`.
- `internal/test/fixture/imports.go`, `internal/test/wipeguard/guard.go`,
  `internal/test/apiparity/{apiparity.go,stubprovider.go,harness.go,catalogue_import.go,guard_test.go,catalogue_test.go}`.

Frontend (`web/src/`):
- `api/dto/imports.ts`, `api/imports.ts`, `app/queryKeys.ts`, `lib/queryPersist.ts`,
  `lib/metrics.ts`, `test/fixtures.ts`.
- `features/imports/{queries.ts,sidebarSync.ts,syncMessage.ts,PullSourcePage.tsx}`,
  `app/layouts/ApplicationLayout.tsx`.
- `features/accounts/{pendingBank.ts,PendingBankCard.tsx,PendingMark.tsx,AccountPage.tsx,AccountTile.tsx,SidebarAccountTree.tsx}`.
- `locales/*.json` (11).

Docs: `docs/regression-test-plan.md` (5d), `docs/import-bridges.md`, `CLAUDE.md`.

---

### Task 1: Bridge client asks for pending rows and returns them apart

**Rules:** commands run from the repo root; Go needs
`export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`; comments only for a non-obvious
why.

**Files:**
- Modify: `internal/model/imports.go` (add `ExternalPendingTransaction` after `ExternalTransaction`)
- Modify: `internal/imports/provider.go` (`FetchResult`)
- Modify: `internal/imports/simplefin/client.go` (`Options`, `Client`, `New`,
  `FetchTransactions`, `fetch`; new unexported helpers)
- Modify: `internal/server/services.go` (`importPullProviders`, bridge entries only)
- Create: `internal/imports/simplefin/pending_test.go` (package `simplefin_test`)
- Create: `internal/server/import_pull_providers_test.go` (package `server`: the function is
  unexported)
- Test (existing, must stay green untouched): `internal/imports/simplefin/{client_test.go,bridge_test.go,guard_test.go,event_test.go}`

**Interfaces:**
- Consumes: `model.BridgeOrigin`, `simplefin.Options{AllowHTTP, AllowPrivateHosts, Client, Origin, Dial}`,
  `signedDecimalRe` (already in `internal/imports/simplefin/event.go`, same package).
- Produces:
  ```go
  // internal/model/imports.go
  type ExternalPendingTransaction struct {
      ExternalAccountID string
      ID                string     // trimmed, non-empty
      Amount            string     // signed decimal text exactly as reported (trimmed)
      Payee             string     // trimmed, at most 255 runes
      Description       string     // trimmed, at most 255 runes
      At                *time.Time // UTC; nil = the bank gave no time
  }

  // internal/imports/provider.go
  type FetchResult struct {
      Accounts       []model.ExternalAccount
      Transactions   []model.ExternalTransaction
      Warnings       []string
      Pending        []model.ExternalPendingTransaction
      PendingAsked   bool // the request carried pending=1
      ErrorsReported bool // the answer's errors list was not empty
  }

  // internal/imports/simplefin/client.go
  type Options struct { /* existing fields */ ; Pending bool }
  ```
  `simplefin.New` keeps its signature; `Options.Pending` is allowed with or without `Origin`.

Behaviour:
- `FetchTransactions` adds `pending=1` to the query when the client was built with
  `Pending: true`; `ListAccounts` (`balances-only=1`) never does.
- `fetch` sets `PendingAsked` to whether this request carried `pending=1` and
  `ErrorsReported = len(doc.Errors) > 0` (an errors entry `warnings()` cannot read still
  counts).
- Row loop when the request carried `pending=1`, BEFORE today's typed decode:
  ```go
  var flag struct{ Pending bool `json:"pending"` }
  if json.Unmarshal(raw, &flag) == nil && flag.Pending {
      if p, ok := readPending(a.ID, raw); ok {
          out.Pending = append(out.Pending, p)
      }
      continue
  }
  // today's code, unchanged
  ```
  When the request did not carry `pending=1` the loop is today's code byte for byte
  (typed decode first, a decode failure forwarded as a raw row, `t.Pending` skipped).
- `readPending(accountID string, raw json.RawMessage) (model.ExternalPendingTransaction, bool)`
  decodes into a struct of `json.RawMessage` fields (`id`, `amount`, `posted`,
  `transacted_at`, `payee`, `description`); a string field that is not a JSON string reads
  as `""`; a time field counts only when it is a JSON number with an integer value in
  `1..253402300799` (decode through `json.Number`, `strconv.ParseInt`; an out-of-range
  `transacted_at` falls back to `posted`, then to no time); an `id` containing `"\x00"`
  drops the row; `strings.ReplaceAll(v, "\x00", "")` on payee and description before trimming
  and cutting. Rules: see Global Constraints.

- [ ] **Step 1: Write failing tests** in `internal/imports/simplefin/pending_test.go`. Use an
  `httptest.Server` serving `GET /simplefin/accounts` with Basic auth `user:s3cret` (the
  pattern of `newBridge` in `client_test.go`; give the helper a new name,
  `newPendingBridge(t, doc string) (*httptest.Server, *[]url.Values)`, recording each
  request's `r.URL.Query()`). Bridge clients are built with
  `simplefin.New(simplefin.Options{Origin: &origin, Pending: true})`, `origin` from
  `model.ParseBridgeOrigin(srv.URL)`; the access URL is
  `strings.Replace(srv.URL, "http://", "http://user:s3cret@", 1) + "/simplefin"`.
  - `TestPending_BridgeAsksOnTransactionFetchOnly` (Review Focus 1): `FetchTransactions` with
    a start and end → recorded query `Get("pending") == "1"`, `Has("start-date")`,
    `Has("end-date")`; `ListAccounts` → `Get("balances-only") == "1"` and `!Has("pending")`.
    Compare parsed values, never the encoded string.
  - `TestPending_RowsReturnedApart`: one account `ACT-1` with rows
    ```json
    {"id":"TRN-1","posted":1755900000,"amount":"-12.50","payee":"Blue Bottle","description":"COFFEE"},
    {"id":"P-1","posted":0,"transacted_at":1755899000,"amount":" -4.50 ","payee":" Corner Coffee ","description":"Card payment","pending":true},
    {"id":"P-2","posted":1755900500,"amount":"-62.18","payee":"Green Grocer","description":"Card payment","pending":true},
    {"id":"P-3","posted":0,"amount":"1","pending":true},
    {"id":" P-4 ","posted":"soon","transacted_at":"x","amount":"-1.00","payee":7,"pending":true},
    {"id":"  ","amount":"-1","pending":true},
    {"id":"P-6","amount":"abc","pending":true},
    {"id":"P-7","amount":12,"pending":true}
    ```
    Assert:
    ```go
    if len(res.Transactions) != 1 || res.Transactions[0].ID != "TRN-1" { t.Fatalf(...) }
    at1, at2 := time.Unix(1755899000, 0).UTC(), time.Unix(1755900500, 0).UTC()
    want := []model.ExternalPendingTransaction{
        {ExternalAccountID: "ACT-1", ID: "P-1", Amount: "-4.50", Payee: "Corner Coffee", Description: "Card payment", At: &at1},
        {ExternalAccountID: "ACT-1", ID: "P-2", Amount: "-62.18", Payee: "Green Grocer", Description: "Card payment", At: &at2},
        {ExternalAccountID: "ACT-1", ID: "P-3", Amount: "1"},
        {ExternalAccountID: "ACT-1", ID: "P-4", Amount: "-1.00"},
    }
    // compare field by field (At by value, nil vs non-nil); res.PendingAsked == true
    ```
  - `TestPending_LongTextIsCut`: payee and description of 300 `"é"` → each exactly 255 runes.
  - `TestPending_HostileValuesDoNotSpoilBookedRows`: one account with the valid booked row
    `TRN-1` and holds `{"id":"P\u0000X","amount":"-1","pending":true}` (dropped),
    `{"id":"P-N","amount":"-1","payee":"Cor\u0000ner","description":"a\u0000b","pending":true}`
    (payee `"Corner"`, description `"ab"`),
    `{"id":"P-T","amount":"-1","transacted_at":253402300800,"posted":1755900000,"pending":true}`
    (time = posted), `{"id":"P-U","amount":"-1","transacted_at":253402300800,"posted":9999999999999,"pending":true}`
    (no time), `{"id":"P-M","amount":"-1","transacted_at":253402300799,"pending":true}`
    (time = 9999-12-31 23:59:59 UTC) → `res.Transactions` is exactly `[TRN-1]` and the four
    holds read as stated.
  - `TestPending_ErrorsReported`: `"errors":[{"code":1}]` → `len(res.Warnings) == 0` and
    `res.ErrorsReported == true`; `"errors":[]` → `false`; `"errors":["x"]` → `true`.
  - `TestPending_SimpleFINUnchanged` (Review Focus 1): a client built with
    `simplefin.New(simplefin.Options{AllowHTTP: true, AllowPrivateHosts: true})` (no
    `Pending`) against the same document plus a row
    `{"id":"P-9","posted":"soon","amount":"-1.00","pending":true}`:
    recorded query `!Has("pending")`; `res.PendingAsked == false`; `len(res.Pending) == 0`;
    `res.Transactions` holds `TRN-1` (with `ID` set) and exactly THREE raw-only rows
    (`ID == ""`) whose `Raw` contain `"P-4"`, `"P-7"` and `"P-9"` respectively (each fails
    today's typed decode: `posted` or `amount` of the wrong JSON type, so each takes today's
    failed-event path); P-1, P-2, P-3 and P-6 (decodes, `pending` true) are absent.
  - `TestPending_BridgeWithoutPendingOption`: `Options{Origin: &origin}` (no `Pending`) →
    `!Has("pending")`, `PendingAsked == false`, pending rows absent.
- [ ] **Step 2: Write the failing wiring test** in `internal/server/import_pull_providers_test.go`:
  `TestImportPullProviders_PendingOnlyForBridges`: `cfg := config.Config{}` with
  `cfg.ImportBridges = []model.ImportBridge{{ID: "example", Name: "Example", Origin: model.BridgeOrigin{Scheme: "http", Host: "bridge.test", Port: 8192}}}`
  → `out := importPullProviders(cfg)`; `len(out) == 2`; `out[0].name == "simplefin"` and
  `!out[0].options.Pending`; `out[1].name == "bridge:example"` and `out[1].options.Pending`.
- [ ] **Step 3: Run** `go test ./internal/imports/simplefin/ ./internal/server/ -run 'Pending|ImportPullProviders' -count=1`.
  Expected: FAIL (unknown field `Pending`).
- [ ] **Step 4: Implement** the `model`, `FetchResult`, client and `importPullProviders`
  changes above (bridges: `simplefin.Options{Origin: &origin, Pending: true}`; SimpleFIN's
  options unchanged).
- [ ] **Step 5: Run** `go test ./internal/imports/... ./internal/server/ -count=1` and
  `go vet ./internal/imports/... ./internal/server/`. Expected: PASS, existing client tests
  untouched.
- [ ] **Step 6: Commit**
  `git add internal/model/imports.go internal/imports/provider.go internal/imports/simplefin/client.go internal/imports/simplefin/pending_test.go internal/server/services.go internal/server/import_pull_providers_test.go`,
  message `feat: bridge client reads pending rows apart (pending=1, bridges only)`.

### Task 2: Storage: table, link and source columns, queries, repository

**Rules:** commands run from the repo root; Go needs
`export PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=go1.27.1`; SQL files ASCII-only, a `;`
never on its own line; regenerate sqlc after every query edit with
`(cd internal/infra/storage/sqlc && ~/go/bin/sqlc generate)`; never hand-edit `gen/`. Nothing
here bumps `txrevision`.

**Files:**
- Create: `internal/infra/storage/migrations/sqlite/20261214000000.sql`,
  `internal/infra/storage/migrations/pgsql/20261214000000.sql`
- Modify: `internal/infra/storage/sqlc/query/sqlite/imports.sql`,
  `internal/infra/storage/sqlc/query/pgsql/imports.sql`; regenerated
  `internal/infra/storage/sqlc/gen/{sqlite,pgsql}/*`
- Modify: `internal/model/imports.go` (`ImportAccountLink.PendingCheckedAt`,
  `ImportAccountLink.PendingAppliedSeq`, two new types)
- Modify: `internal/imports/repository.go` (thirteen methods)
- Modify: `internal/imports/repo/repo.go` (aliases, `querier`, `accountLinkFromRow`),
  `internal/imports/repo/sqlite.go`, `internal/imports/repo/pgsql.go`
- Create: `internal/imports/repo/pending.go`, `internal/imports/repo/pending_test.go`
  (package `repo_test`)
- Modify: `internal/test/fixture/imports.go` (three builders)
- Modify: `internal/test/wipeguard/guard.go` (`handledLooseIDs`)

**Interfaces:**
- Consumes: the existing repo patterns (`r.q`, `r.db(ctx)`, `errs.NewNotFound`, the
  `pgsqlQuerier`/`sqliteQuerier` adapters; reference file `internal/imports/repo/bridge.go`).
  The aliases `sourceRow = sqlitegen.ImportSource` and `accountLinkRow =
  sqlitegen.ImportAccountLink` only hold while every query that returns them selects EVERY
  column of the table in table order.
- Produces:
  ```go
  // internal/model/imports.go
  type ImportAccountLink struct {
      /* existing fields */
      PendingCheckedAt  *time.Time // set only by a complete view
      PendingAppliedSeq int64      // the fetch number of the last pending write
  }

  type ImportPendingTransaction struct {
      ID            vo.Id
      AccountLinkID vo.Id
      ExternalID    string
      Amount        string // verbatim
      Currency      string
      Payee         string
      Description   string
      TransactedAt  *time.Time
      FirstSeenAt   time.Time
      LastSeenAt    time.Time
  }

  // one stored row with what the read needs about its mapping and source
  type ImportPendingView struct {
      ImportPendingTransaction
      AccountID        vo.Id
      Mode             string
      PendingCheckedAt *time.Time
      SourceID         vo.Id
      SourceUserID     vo.Id
      Provider         string
  }

  // internal/imports/repository.go (added to Repository)
  // NextPendingFetchSeq increments the source's fetch counter in ONE statement and returns
  // the new value; run outside any transaction, before the fetch is sent.
  NextPendingFetchSeq(ctx context.Context, sourceID vo.Id) (int64, error)
  // LockSourceForPending takes the source row lock (FOR NO KEY UPDATE on PostgreSQL) and
  // returns its ciphertext (nil when none) and its current pending_fetch_seq;
  // errs.NotFound when the source is gone.
  LockSourceForPending(ctx context.Context, sourceID vo.Id) (credential *string, fetchSeq int64, err error)
  // KeyShareUser / KeyShareAccount take FOR KEY SHARE on the users / accounts row (a plain
  // read on SQLite); errs.NotFound when the row is gone.
  KeyShareUser(ctx context.Context, userID vo.Id) error
  KeyShareAccount(ctx context.Context, accountID vo.Id) error
  // LockAccountLink takes the link's row lock (FOR UPDATE on PostgreSQL) and returns the
  // full current row; errs.NotFound when gone.
  LockAccountLink(ctx context.Context, linkID vo.Id) (*model.ImportAccountLink, error)
  SetAccountLinkPendingAppliedSeq(ctx context.Context, linkID vo.Id, seq int64) error
  SetAccountLinkPendingCheckedAt(ctx context.Context, linkID vo.Id, at time.Time) error
  // UpsertPendingTransaction keys on (account link, external id): an existing row keeps
  // its id and first_seen_at; every other column is replaced.
  UpsertPendingTransaction(ctx context.Context, p *model.ImportPendingTransaction) error
  ListPendingByAccountLink(ctx context.Context, linkID vo.Id) ([]model.ImportPendingTransaction, error)
  DeletePendingTransaction(ctx context.Context, id vo.Id) error
  // ClearPendingByAccountLink deletes the link's rows and sets its pending_checked_at NULL
  // (pending_applied_seq is kept).
  ClearPendingByAccountLink(ctx context.Context, linkID vo.Id) error
  // ClearPendingBySource does the same for every link of the source.
  ClearPendingBySource(ctx context.Context, sourceID vo.Id) error
  // ListPendingByAccount: the rows of every link (any mode) whose account_id is accountID.
  ListPendingByAccount(ctx context.Context, accountID vo.Id) ([]model.ImportPendingView, error)

  // internal/test/fixture/imports.go
  type ImportPendingTransaction struct {
      ID, AccountLinkID, ExternalID, Amount, Currency, Payee, Description string
      TransactedAt            *time.Time
      FirstSeenAt, LastSeenAt time.Time // zero = the builder's now
  }
  func (b *Builder) ImportPendingTransaction(p ImportPendingTransaction) string // Amount "" -> "-1.00", Currency "" -> "USD"
  func (b *Builder) ImportAccountLinkPendingState(linkID string, appliedSeq int64, checkedAt *time.Time)
  func (b *Builder) ImportSourcePendingFetchSeq(sourceID string, seq int64)
  ```
  `model.ImportSource` gains no field: `sourceFromRow` ignores `pending_fetch_seq`.

DDL, SQLite (`20261214000000.sql`):
```sql
ALTER TABLE import_sources ADD COLUMN pending_fetch_seq INTEGER NOT NULL DEFAULT 0;
ALTER TABLE import_account_links ADD COLUMN pending_checked_at DATETIME DEFAULT NULL;
ALTER TABLE import_account_links ADD COLUMN pending_applied_seq INTEGER NOT NULL DEFAULT 0;
CREATE TABLE import_pending_transactions
(
    id                TEXT NOT NULL
    , account_link_id TEXT NOT NULL
    , external_id     TEXT NOT NULL
    , amount          TEXT NOT NULL
    , currency        TEXT NOT NULL
    , payee           TEXT NOT NULL
    , description     TEXT NOT NULL
    , transacted_at   DATETIME DEFAULT NULL
    , first_seen_at   DATETIME NOT NULL
    , last_seen_at    DATETIME NOT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (account_link_id) REFERENCES import_account_links (id) ON DELETE CASCADE
    , UNIQUE (account_link_id, external_id)
);
```
PostgreSQL: the same with `BIGINT NOT NULL DEFAULT 0` for the two counters, `id UUID`,
`account_link_id UUID`, every datetime `TIMESTAMP(0) WITHOUT TIME ZONE`
(`pending_checked_at TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL`). No foreign key to
`users`: the rows cascade from the link, which cascades from the source, which cascades from
the user.

Queries (write each in both files; SQLite `?`, PostgreSQL `$n`):
- Every existing query that returns `ImportSource` (`GetImportSourceByID`,
  `GetImportSourceByUserProvider`, `ListImportSourcesByUser` and any other `SELECT` of the
  full source row) appends `, pending_fetch_seq`; every query that returns
  `ImportAccountLink` (`GetImportAccountLinkByID`, `ListImportAccountLinksBySource`) appends
  `, pending_checked_at, pending_applied_seq`. After `sqlc generate`,
  `grep -n "Row struct" internal/infra/storage/sqlc/gen/*/imports.sql.go` must list no new
  `…Row` type for these queries; a new one means a SELECT list was missed.
- `NextImportSourcePendingFetchSeq :one`:
  `UPDATE import_sources SET pending_fetch_seq = pending_fetch_seq + 1 WHERE id = ? RETURNING pending_fetch_seq;`
  (both engines support `RETURNING`; one statement, so two concurrent syncs never draw the
  same number).
- `LockImportSourceForPending :one`: `SELECT credential_ciphertext, pending_fetch_seq FROM import_sources WHERE id = ?`
  plus ` FOR NO KEY UPDATE` on PostgreSQL.
- `KeyShareImportUser :one`: `SELECT id FROM users WHERE id = ?` plus ` FOR KEY SHARE` on
  PostgreSQL; `KeyShareImportAccount :one`: the same on `accounts` (the shape of
  `notifications.sql`'s key-share queries). `FOR NO KEY UPDATE`, not `FOR UPDATE`: the
  foreign-key checks of rows inserted under the source (`import_runs`, `import_events`) take
  `FOR KEY SHARE`, which `FOR UPDATE` would block.
- `LockImportAccountLink :one`: every column of `import_account_links` in table order
  (so it returns `ImportAccountLink`) `WHERE id = ?`, plus ` FOR UPDATE` on PostgreSQL.
- The SQLite copies of the four lock queries carry
  `-- No row lock on SQLite: the one connection already serializes writers.` as
  `LockImportLink` does.
- `SetImportAccountLinkPendingAppliedSeq :exec`: `UPDATE import_account_links SET pending_applied_seq = ? WHERE id = ?`
- `SetImportAccountLinkPendingCheckedAt :exec`: `UPDATE import_account_links SET pending_checked_at = ? WHERE id = ?`
- `UpsertImportPendingTransaction :exec`:
  `INSERT INTO import_pending_transactions (id, account_link_id, external_id, amount, currency, payee, description, transacted_at, first_seen_at, last_seen_at) VALUES (…10…) ON CONFLICT (account_link_id, external_id) DO UPDATE SET amount = excluded.amount, currency = excluded.currency, payee = excluded.payee, description = excluded.description, transacted_at = excluded.transacted_at, last_seen_at = excluded.last_seen_at`
- `ListImportPendingTransactionsByAccountLink :many`: all ten columns `WHERE account_link_id = ? ORDER BY id`
- `DeleteImportPendingTransaction :exec`: `WHERE id = ?`
- `DeleteImportPendingTransactionsByAccountLink :exec`: `WHERE account_link_id = ?`
- `ClearImportAccountLinkPendingCheckedAt :exec`: `UPDATE import_account_links SET pending_checked_at = NULL WHERE id = ?`
- `DeleteImportPendingTransactionsBySource :exec`:
  `DELETE FROM import_pending_transactions WHERE account_link_id IN (SELECT id FROM import_account_links WHERE source_id = ?)`
- `ClearImportAccountLinksPendingCheckedAtBySource :exec`: `UPDATE import_account_links SET pending_checked_at = NULL WHERE source_id = ?`
- `ListImportPendingTransactionsByAccount :many`:
  `SELECT p.id, p.account_link_id, p.external_id, p.amount, p.currency, p.payee, p.description, p.transacted_at, p.first_seen_at, p.last_seen_at, l.account_id, l.mode, l.pending_checked_at, l.source_id, s.user_id AS source_user_id, s.provider FROM import_pending_transactions p JOIN import_account_links l ON l.id = p.account_link_id JOIN import_sources s ON s.id = l.source_id WHERE l.account_id = ? ORDER BY p.id`

`ClearPendingByAccountLink`/`ClearPendingBySource` run their two statements in the caller's
transaction (`r.db(ctx)`); the service always calls them inside one.

- [ ] **Step 1: Write failing tests** in `internal/imports/repo/pending_test.go`, reusing
  `setup(t)`, `userA`, `acct1`, `usdID`, `fixedTime` from `repo_integration_test.go`; seed a
  source and links with `fixture` (`f.ImportSource`, `f.ImportAccountLink`). Every test runs
  through `dbtest.New`, so CI runs it on both engines.
  - `TestRepo_PendingUpsertKeepsIDAndFirstSeen`: upsert `{ExternalID: "P-1", Amount: "-4.50", FirstSeenAt: t0, LastSeenAt: t0}`,
    then upsert a new `vo.NewId()` with `Amount: "-4.75", Payee: "Corner Coffee", FirstSeenAt: t1, LastSeenAt: t1`
    → `ListPendingByAccountLink` returns one row: the FIRST id, `Amount == "-4.75"`,
    `Payee == "Corner Coffee"`, `FirstSeenAt.Equal(t0)`, `LastSeenAt.Equal(t1)`.
  - `TestRepo_PendingAmountAndTimeRoundTrip`: `Amount "-4.50"` reads back `"-4.50"`;
    `TransactedAt nil` reads back nil; `TransactedAt = fixedTime.Add(90*time.Minute)` reads
    back equal, in UTC.
  - `TestRepo_PendingClearByLinkAndBySource`: source A with links L1, L2 and source B with
    L3, two rows each, every link's checked-at set and applied seq 7.
    `ClearPendingByAccountLink(L1)` → L1 has 0 rows, `PendingCheckedAt == nil`,
    `PendingAppliedSeq == 7` (read via `GetAccountLink`), L2 and L3 untouched.
    `ClearPendingBySource(A)` → L2 empty and nil, L3 still 2 rows and set.
  - `TestRepo_PendingCascades`: rows on a link; `DeleteAccountLink` → `ListPendingByAccountLink` empty;
    rows on another link; `DeleteSource` → empty; rows on a third link of userA's source,
    then `db.Raw.ExecContext(ctx, db.Rebind("DELETE FROM users WHERE id = ?"), userA)` →
    `SELECT COUNT(*) FROM import_pending_transactions` is 0 (the user-deletion cascade).
  - `TestRepo_PendingListByAccount`: a link L1 (mode `import`, account `acct1`) on a source of
    provider `bridge:example` with 2 rows, and a link on another account with 1 row →
    `ListPendingByAccount(acct1)` returns exactly the 2 rows with `AccountID == acct1`,
    `Mode == "import"`, `Provider == "bridge:example"`, `SourceUserID == userA`,
    `SourceID`, `AccountLinkID == L1`, and `PendingCheckedAt` as set.
  - `TestRepo_NextPendingFetchSeq`: a new source → 1, then 2, then 3; another source starts at
    1; `GetSource` still works (the full-row SELECTs carry the new column); an unknown id is
    `errs.AsNotFound`.
  - `TestRepo_LockSourceForPending`: returns the seeded ciphertext and the source's
    `pending_fetch_seq` (3 after three `NextPendingFetchSeq` calls); `nil` ciphertext for a
    source without one; `errs.AsNotFound` true for an unknown id.
  - `TestRepo_KeyShare`: `KeyShareUser(userA)` and `KeyShareAccount(acct1)` return nil;
    unknown ids are `errs.AsNotFound`.
  - `TestRepo_LockAccountLink`: returns the full row (mode, account id, external id,
    `PendingCheckedAt`, `PendingAppliedSeq` as set by `SetAccountLinkPendingCheckedAt` /
    `SetAccountLinkPendingAppliedSeq`); `GetAccountLink` and `ListAccountLinksBySource`
    carry the same two values; an unknown id is `errs.AsNotFound`.
- [ ] **Step 2: Run** `go test ./internal/imports/repo/ -run 'Pending|LockSourceForPending|LockAccountLink|KeyShare' -count=1`.
  Expected: FAIL (undefined methods).
- [ ] **Step 3: Implement** the migrations, queries (then regenerate and run the `Row struct`
  grep above), model fields and types, `Repository` additions, `repo/pending.go` (methods
  above; `sql.ErrNoRows` → `errs.NewNotFound`), the adapters in `sqlite.go`/`pgsql.go`
  (pass-through and struct conversion, as the neighbouring methods do), `accountLinkFromRow`
  mapping the two new fields, the three fixture builders, and in
  `internal/test/wipeguard/guard.go` `handledLooseIDs` the entry
  `"import_pending_transactions.external_id": "provider id, not an Econumo id",`.
- [ ] **Step 4: Run** `go build ./... && go vet ./internal/imports/... ./internal/test/...` and
  `go test ./internal/imports/... ./internal/test/wipeguard/ ./internal/infra/storage/... -count=1`.
  Expected: PASS (the wipeguard would fail without the new entry; the existing imports tests
  compile because test repositories embed `imports.Repository`).
- [ ] **Step 5: Commit**
  `git add internal/infra/storage/migrations internal/infra/storage/sqlc internal/model/imports.go internal/imports/repository.go internal/imports/repo internal/test/fixture/imports.go internal/test/wipeguard/guard.go`,
  message `feat: import_pending_transactions table and repository`.

### Task 3: Sync stores the pending snapshot; mapping changes clear it

**Files:**
- Create: `internal/imports/pending.go` (sync-side helpers), `internal/imports/pending_sync_test.go`
  (package `imports_test`), `internal/imports/pending_lock_pgsql_test.go`
  (`//go:build enginecompare`, package `imports_test`),
  `internal/test/wipetest/pending_lock_pgsql_test.go` (`//go:build enginecompare`, package
  `wipetest`)
- Modify: `internal/imports/sync.go`, `internal/imports/accountlink.go` (`LinkAccount`,
  `IgnoreAccount`, `UnlinkAccount`), `internal/imports/source.go` (`CreateSource`,
  `DeleteSource`)
- Modify: `internal/model/imports_dto.go` (`SyncImportSourceResult.PendingCount`)
- Modify (fake): `internal/imports/sync_test.go` `fakeProvider` gains
  `pending []model.ExternalPendingTransaction`, `pendingAsked bool`, `errorsReported bool`,
  `lastReq imports.FetchRequest`, all copied into / recorded from `FetchTransactions`.
- Regenerated: `internal/web/apidoc/docs/` via `make swagger`; apiparity goldens whose
  sync result gains `"pendingCount": 0`.

**Interfaces:**
- Consumes (from the client and storage work, already merged on the branch):
  `imports.FetchResult{Accounts, Transactions, Warnings, Pending []model.ExternalPendingTransaction, PendingAsked bool, ErrorsReported bool}`;
  `model.ExternalPendingTransaction{ExternalAccountID, ID, Amount, Payee, Description string; At *time.Time}`;
  `model.ImportPendingTransaction`, `model.ImportAccountLink.{PendingCheckedAt *time.Time, PendingAppliedSeq int64}`;
  repository methods `NextPendingFetchSeq`, `LockSourceForPending` (source row,
  `FOR NO KEY UPDATE` on PostgreSQL, returns the ciphertext and the current
  `pending_fetch_seq`), `KeyShareUser`, `KeyShareAccount` (`FOR KEY SHARE`; plain reads on
  SQLite; NotFound when gone), `LockAccountLink` (link row, returns the full current row),
  `SetAccountLinkPendingAppliedSeq`,
  `SetAccountLinkPendingCheckedAt`, `UpsertPendingTransaction`, `ListPendingByAccountLink`,
  `DeletePendingTransaction`, `ClearPendingByAccountLink`, `ClearPendingBySource`; fixture
  builders `f.ImportPendingTransaction(fixture.ImportPendingTransaction{…})`,
  `f.ImportAccountLinkPendingState(linkID, appliedSeq, checkedAt)`,
  `f.ImportSourcePendingFetchSeq(sourceID, seq)`.
- Produces:
  ```go
  // internal/model/imports_dto.go
  type SyncImportSourceResult struct {
      Run          ImportRunResult         `json:"run"`
      Accounts     []ExternalAccountResult `json:"accounts"`
      PendingCount int                     `json:"pendingCount"`
  }
  ```
  `PendingCount`: for every mapping whose pending write ran (active, not fenced) and whose
  account transaction COMMITTED, the number of that mapping's stored rows after removal and
  the cap (older kept rows included), summed; 0 when the fetch did not ask.

**Lock order (every path that touches pending rows of a bridge source):**
`KeyShareUser(src.UserID)` → `LockSourceForPending(src.ID)` → `KeyShareAccount` on each
account the step touches, in id order → `LockAccountLink` / the link write → transaction
rows → pending rows. Why: the PostgreSQL user wipe locks the user row `FOR UPDATE`, then the
user's accounts `FOR UPDATE`, then its delete cascades into `import_sources` and (from
`accounts`) into `import_account_links`; a sync that held the source or the link and then
inserted a booked transaction (key-share on `transactions.user_id` / `account_id`) would
deadlock with it. Key-share first makes every order user → source → account → link.
`KeyShare*` conflicts only with `FOR UPDATE`/delete, so it never waits on `LockRow` (`FOR NO
KEY UPDATE`), `lockTipTargets` or another sync. "Bridge source" =
`_, ok := model.ImportBridgeProviderID(src.Provider); ok`. Non-bridge sources (SimpleFIN,
Apple Wallet ingest) take no new lock anywhere, so their paths keep today's order.

**Algorithm (`Sync` / `syncAccount`):**
- In `Sync`, only for a bridge source, right before the fetch and outside any transaction
  (use `fin`): `seq, err := s.repo.NextPendingFetchSeq(fin, src.ID)` (an error fails the run
  like a fetch error would, after `finishRun`; follow the fetch-error branch).
- After a successful fetch, when the source is a bridge, `fetched.PendingAsked`,
  `fetched.ErrorsReported` and `len(fetched.Warnings) == 0` (the bridge sent `errors`
  entries that are not readable strings): append
  `model.ImportRunError{Message: bridgeErrorsMessage}` with
  `const bridgeErrorsMessage = "The bridge reported a problem with this sync"` next to
  `accountFailedMessage`, so the run ends `partial`. Then
  `sentAt := s.clk.Now().UTC().Truncate(time.Second)` and
  `fetchReq := FetchRequest{StartDate: start, EndDate: end.AddDate(0, 0, 1)}` (pass
  `fetchReq` to the fetch).
- After a successful fetch, only when the source is a bridge AND `fetched.PendingAsked`:
  ```go
  ps := &pendingSync{
      seq:        seq,
      credential: src.CredentialCiphertext, // read before the fetch by pullSource
      sentAt:     sentAt,
      start:      fetchReq.StartDate,
      end:        fetchReq.EndDate,
      complete:   !fetched.ErrorsReported && !fetchReq.EndDate.Before(sentAt),
      rows:       map[string][]model.ExternalPendingTransaction{}, // by external account id
  }
  ```
  fill `ps.rows[r.ExternalAccountID]` from `fetched.Pending`, and pass `ps` (nil otherwise)
  as a new last parameter of `syncAccount`. After the loop set `PendingCount: ps.count`
  (0 for nil).
- In `syncAccount`, when `ps != nil`, at the START of the `WithTx` callback, before
  `lockTipTargets`: `gate, err := s.pendingGate(ctx, src, account.ID, ps)`; an error fails
  the account like any other (rolls back). After the booked rows loop:
  `n, err := s.storePending(ctx, gate, account, ps)`. Add `n` to `ps.count` only after
  `WithTx` returned nil (next to `*created = append(...)`).
- `pendingGate` (in `pending.go`) returns `gate{link *model.ImportAccountLink, write, clear bool}`:
  0. `s.repo.KeyShareUser(ctx, src.UserID)`; NotFound → empty gate (the user is gone);
     other error → return it.
  1. `cred, _, err := s.repo.LockSourceForPending(ctx, src.ID)`; NotFound → empty gate (the
     source was deleted); any other error → return it.
  2. `!equalCredential(cred, ps.credential)` (both nil, or both non-nil and equal) → empty
     gate (a reconnect happened since the fetch was sent).
  3. Under the source lock no link of this source can change except by an account-delete
     cascade: `links := ListAccountLinksBySource`,
     `l := findAccountLink(links, NormalizeExternalAccountID(account.ID))`; none → empty gate.
  3a. If `l.AccountID != nil`: `s.repo.KeyShareAccount(ctx, *l.AccountID)`; NotFound →
     empty gate (the account and, by cascade, the link are gone); other error → return it.
  4. `cur, err := s.repo.LockAccountLink(ctx, l.ID)`; NotFound → empty gate. Decide ONLY from
     `cur` from here on.
  5. `cur.PendingAppliedSeq >= ps.seq` → empty gate (a fetch sent later already wrote).
  6. Active mapping: `cur.Mode == model.ImportAccountLinkModeImport && cur.AccountID != nil`;
     `s.accounts.AccountDeleted(ctx, *cur.AccountID)`: NotFound → inactive, any other error
     → return it, true → inactive; `s.writeAccess(ctx, src.UserID, *cur.AccountID)`: an
     error → return it, not writable → inactive. Active → `{link: cur, write: true}`;
     inactive → `{link: cur, clear: true}`. A database error never reads as "inactive", so a
     transient failure cannot clear holds.
- `storePending(ctx, gate, account, ps) (int, error)`:
  - empty gate → `0, nil`, no statement.
  - `clear` → `ClearPendingByAccountLink(link.ID)`, `SetAccountLinkPendingAppliedSeq(link.ID, ps.seq)`, `0`.
  - `write`: upsert each row of `ps.rows[account.ID]` as
    `{ID: vo.NewId(), AccountLinkID: link.ID, ExternalID: row.ID, Amount: row.Amount, Currency: strings.TrimSpace(account.Currency), Payee, Description, TransactedAt: row.At, FirstSeenAt: ps.sentAt, LastSeenAt: ps.sentAt}`
    (the upsert keeps an existing row's id and first_seen_at; with the same `ID` twice in
    one answer the last wins). If `ps.complete`: list the link's stored rows, delete each row
    NOT in this answer that matches the removal rule, then
    `SetAccountLinkPendingCheckedAt(link.ID, ps.sentAt)`. Then the cap. Then
    `SetAccountLinkPendingAppliedSeq(link.ID, ps.seq)` (every write, complete or not).
    Return the length of the final stored list.
  - Removal rule, complete view only, for a stored row not in the answer (start inclusive,
    end exclusive, "older than 14 days" strict):
    ```go
    drop := p.TransactedAt == nil ||
        (!p.TransactedAt.Before(ps.start) && p.TransactedAt.Before(ps.end)) ||
        p.LastSeenAt.Before(ps.sentAt.Add(-14 * 24 * time.Hour))
    ```
  - Cap (after removal, every write): list again; if more than 200, sort undated first,
    then `TransactedAt` descending, then `ExternalID` ascending, and delete from index 200 on.
- Pending rows of an account the answer did not list are never touched. A failed fetch
  returns before any of this. No `txrevision`, no run counter, no event, no ledger link.

**Cleanup on mapping changes** (same transaction as the change; bridge sources only; the
lock order above):
- `LinkAccount`: right after `ownedSource` (before the links are listed):
  `KeyShareUser(src.UserID)`, `_, fetchSeq, err := LockSourceForPending(src.ID)`; after the
  links are listed: `KeyShareAccount` on the existing link's account (if any) and the
  target account, in id order (one call when equal); then the link write. Existing-link
  branch, after `UpdateAccountLink`: `ClearPendingByAccountLink(existing.ID)` and
  `SetAccountLinkPendingAppliedSeq(existing.ID, fetchSeq)`. New-link branch, after
  `InsertAccountLink`: `SetAccountLinkPendingAppliedSeq(newID, fetchSeq)` (a relink after
  unlink). Every fetch drawn before this moment has a number ≤ `fetchSeq`, so none of them
  can publish holds on the new mapping; the next sync refills it. With the source lock
  taken first, `convertQueued`'s `import_runs` insert (a `FOR KEY SHARE` check on the
  source) is compatible with it and never waits on a sync that holds the link.
- `IgnoreAccount`: the same locks (old account only); existing-link branch, after
  `UpdateAccountLink`: `ClearPendingByAccountLink(existing.ID)` and
  `SetAccountLinkPendingAppliedSeq(existing.ID, fetchSeq)`; new-link branch:
  `SetAccountLinkPendingAppliedSeq(newID, fetchSeq)`.
- `UnlinkAccount`: the same locks (old account only); the rows cascade with the link.
- `CreateSource` reconnect branch (after `userLock.LockRow`, before `ReconnectSource`):
  `KeyShareUser`, `LockSourceForPending`; after `ReconnectSource`: `ClearPendingBySource(src.ID)`.
- `DeleteSource`: `KeyShareUser`, `LockSourceForPending` before `DeleteSource` (rows cascade).

- [ ] **Step 1: Write failing tests** in `internal/imports/pending_sync_test.go`. Helper
  `bridgeHarness(t) (*harness, *fakeProvider, string)`: `setup(t)`, source
  `fixture.ImportSource{ID: bankSource, UserID: userA, Provider: "bridge:example", Name: "Example", CredentialCiphertext: "v1:iv:ct"}`,
  `h.svc.EnableProvider("bridge:example", "Example", simplefin.Parser{})`,
  `h.svc.RegisterProvider("bridge:example", p)` with account `ACT-1` USD and
  `p.pendingAsked = true`; mapping `h.f.ImportAccountLink(fixture.ImportAccountLink{SourceID: bankSource, ExternalAccountID: "ACT-1", AccountID: acct1})`
  (its id is the third return). Helper `pend(id, amount string, at *time.Time)` builds an
  `ExternalPendingTransaction` on `ACT-1`. `now` is the fixed clock (2026-08-20 12:00 UTC);
  `syncReq()` covers 2026-08-01..2026-08-31, so the exclusive end 2026-09-01 is not before
  `sentAt` (complete when no errors). Read stored rows with `h.repo.ListPendingByAccountLink`
  and the link with `h.repo.GetAccountLink`. Decorating repos go through `h.withRepo`, which
  rebuilds the service: call `EnableProvider("bridge:example", …)` and `RegisterProvider(…)`
  again afterwards (as `TestSync_ReconnectRightBeforeTheClosingWriteKeepsTheNewCredential`
  re-registers its provider).
  - `TestPendingSync_StoresRowsForActiveMapping` (Review Focus 5): two pending rows
    (`"-4.50"` dated, `"-62.18"` undated) and one booked row → `res.PendingCount == 2`;
    stored rows have `Amount` exactly `"-4.50"`/`"-62.18"`, `Currency == "USD"`,
    `FirstSeenAt == LastSeenAt == now`; `PendingCheckedAt == now`; `PendingAppliedSeq == 1`;
    the run counts only the booked row (`ImportedCount == 1`, every other counter 0);
    `len(h.txns.created) == 1`.
  - `TestPendingSync_NotAskedWritesNothing` (Review Focus 1): SimpleFIN `bankHarness` with
    `p.pending` set but `pendingAsked = false` → `PendingCount == 0`, no stored rows,
    `PendingCheckedAt == nil`, and a decorating repo (`lockSpyRepo` embedding
    `imports.Repository`, counting `NextPendingFetchSeq`, `LockSourceForPending`,
    `KeyShareUser`, `KeyShareAccount` and `LockAccountLink`) records 0 calls. Also a SimpleFIN `LinkAccount` records 0 calls.
  - `TestPendingSync_RemovalRule` (Review Focus 2): seed stored rows with
    `f.ImportPendingTransaction`: `U` undated; `START` dated exactly 2026-08-01 00:00
    (inclusive start: dropped); `END` dated exactly 2026-09-01 00:00 (exclusive end, seen
    yesterday: kept); `OLD` dated 2026-07-01 with `LastSeenAt` 2026-08-01 (19 days: dropped);
    `EDGE` dated 2026-07-01 with `LastSeenAt` exactly `now - 14*24h` (not older: kept);
    `KEEP` dated 2026-07-01 with `LastSeenAt` 2026-08-15 (kept); `ANCIENT` dated 2026-01-01
    with `LastSeenAt` 2026-07-01, which the answer re-reports (kept, `LastSeenAt` becomes
    `now`, id and `FirstSeenAt` kept). Answer: `ANCIENT` and a new `NEW`. → stored ids exactly
    `{END, EDGE, KEEP, ANCIENT, NEW}`; `PendingCheckedAt == now`; `PendingCount == 5`.
  - `TestPendingSync_IncompleteViewsOnlyUpsert` (Review Focus 2): seed `U`, `IN` (2026-08-10),
    `OLD` as above; case A `p.errorsReported = true`; case B `syncReq` with `EndDate`
    `2026-08-10` (exclusive end 2026-08-11 before `now`). Answer `NEW` plus `IN` with amount
    `"-5.00"` → stored ids `{U, IN, OLD, NEW}`, `IN` has the new amount and `LastSeenAt == now`
    with id and `FirstSeenAt` kept, `PendingCheckedAt` unchanged (nil), `PendingAppliedSeq`
    moved to this sync's number, `PendingCount == 4`.
  - `TestPendingSync_ReconnectDuringFetchWritesNothing` (Review Focus 3): seed `OLD1`;
    `p.onFetch` calls `h.repo.ReconnectSource(ctx, bankSource, "Example", "v1:new", now)`
    → after sync stored ids still `{OLD1}`, the link's checked-at and applied seq unchanged,
    the booked row still imported (`ImportedCount == 1`); `PendingCount == 0`.
  - `TestPendingSync_ReversedCompletion` (Review Focus 3): two syncs sent within the same
    second (the fixed clock gives both the same `sentAt`). Seed `OLD1`. Sync A's `onFetch`
    (first call only) runs sync B to completion: B's answer is `{B1}` (complete), A's answer
    is `{A1}`. Implement with a provider whose answer depends on a call counter. After both:
    stored ids `{B1}` (A drew number 1, B number 2; A's write is skipped because the link's
    applied seq 2 ≥ 1, so A neither adds `A1` nor removes anything), `PendingAppliedSeq == 2`,
    A's result `PendingCount == 0`, B's `== 1`; A's booked rows still imported.
  - `TestPendingSync_ReversedCompletionWarningOnly` (Review Focus 3): as above, but B's
    answer is `{B1}` with `errorsReported = true` (incomplete, upsert only) and A's is a
    complete `{A1}` → stored ids `{OLD1, B1}`: B upserted without removing, A (older) wrote
    nothing and removed nothing; `PendingAppliedSeq == 2`; `PendingCheckedAt` nil.
  - `TestPendingSync_RemapDuringFetch` (Review Focus 3): seed `OLD1`; `p.onFetch` calls
    `h.svc.LinkAccount` remapping `ACT-1` to `acctB` (`h.accounts.shared = true`, so userA
    writes it) → after the sync the link points at `acctB`, holds NO rows (the in-flight
    fetch drew 1, the remap set applied seq to the source's current 1), `PendingCount == 0`.
  - `TestPendingSync_UnlinkRelinkDuringFetch`: `p.onFetch` calls `UnlinkAccount` then
    `LinkAccount` of `ACT-1` to `acct1` → the new link holds no rows after the sync and
    its `PendingAppliedSeq` equals the source's `pending_fetch_seq` at relink time; the next
    sync (draws 2) stores the answer's rows.
  - `TestPendingSync_BridgeErrorsWithoutWarnings`: `p.errorsReported = true`, no warnings,
    one hold → the run is `partial` with one error whose message is
    `"The bridge reported a problem with this sync"`, the hold is stored, `PendingCount == 1`.
  - `TestPendingSync_AppliedSeqSkips`: `f.ImportSourcePendingFetchSeq(bankSource, 4)` and
    `f.ImportAccountLinkPendingState(link, 9, nil)`, seed `OLD1` → the sync draws 5 ≤ 9:
    nothing changes. Then `ImportAccountLinkPendingState(link, 5, nil)` → the next sync draws
    6 > 5 and writes.
  - `TestPendingSync_FailedFetchOrMissingAccountChangesNothing` (Review Focus 3): seed
    `OLD1`; `p.err = imports.ErrProviderUnavailable` → sync errors, rows, checked-at and
    applied seq unchanged. Then `p.err = nil`, `p.accounts` lists only `ACT-2` → `ACT-1`'s
    rows unchanged.
  - `TestPendingSync_InactiveMappingClears`: seed `OLD1`, then make the mapping inactive in
    each sub-test: `h.accounts.deleted = true`; and a mapping to `acctB` with
    `h.accounts.shared = false` (no write access) → after sync the link has no rows,
    `PendingCheckedAt == nil`, `PendingCount == 0`.
  - `TestPendingSync_ActivityErrorKeepsRows`: a decorating `AccountReader` (or the fake's
    error switch, added to `fakeAccounts` as `deletedErr error`) whose `AccountDeleted`
    returns a non-NotFound error → the account fails (run partial), `OLD1` still stored.
  - `TestPendingSync_CapAt200`: 205 dated rows (`P-000`..`P-204`, one minute apart) plus 2
    undated, and 3 rows `T-c`, `T-a`, `T-b` sharing the oldest kept timestamp → 200 stored:
    both undated, then newest first, and among the tied rows the lowest `ExternalID` kept
    first; `PendingCount == 200`.
  - `TestPendingSync_RollbackDropsCountOnlyForThatAccount`: two mapped accounts `ACT-1` and
    `ACT-2` with one pending row each; a decorating repo failing `UpsertPendingTransaction`
    for `ACT-2`'s link only → `ACT-2` fails (run partial, its booked rows rolled back, no
    pending rows), `ACT-1` keeps its row, `PendingCount == 1`.
  - `TestPendingSync_HoldThenSettlement` (Review Focus 5): sync 1 answers only the hold
    `H-1` (`"-4.50"`, dated today) → 1 stored, `ImportedCount == 0`, every counter 0,
    `len(h.txns.created) == 0`; sync 2 (same id settles) answers the booked row `H-1` and no
    pending → 1 booked transaction, 0 holds; sync 3 repeats sync 2 → still 1 transaction, 0
    holds. Repeat with the booked row under a different id `B-1` → the same outcome.
  - `TestPendingCleanup_MappingChanges` (Review Focus 4): seed rows and a checked-at on the
    link, then each of: `LinkAccount` to another owned account (remap) → rows gone,
    checked-at nil; `IgnoreAccount` → gone; `UnlinkAccount` → gone (cascade);
    `CreateSource` with a new `CredentialCiphertext` for `bridge:example` → every link of
    the source empty and nil; `DeleteSource` → gone. Use the request DTOs the existing
    `accountlink_test.go` / `source_test.go` use.
  In `internal/imports/pending_lock_pgsql_test.go`, following
  `internal/imports/link_lock_pgsql_test.go` (`onePool`, `waitOnLock`):
  - `TestPendingLock_RemapVersusSync` (Review Focus 3): sync parked inside its account
    transaction right after `LockAccountLink` (a decorating repo that blocks on a channel
    there); on the second pool `LinkAccount` remaps `ACT-1` to `acctB` → it is blocked on a
    lock (the source row) while the sync is parked; release the sync → both finish without
    error (no deadlock, no 40P01), the link points at `acctB` and holds no rows. The second
    service is NOT `secondWriter` as is: that helper enables only Apple Wallet and SimpleFIN
    and builds `&fakeAccounts{db: db2}`, which denies userA write access to `acctB`. Build a
    `secondBridgeWriter` beside it: the same pool setup, `&fakeAccounts{db: db2, shared: true}`,
    `registerParsers(svc)` plus `svc.EnableProvider("bridge:example", "Example", simplefin.Parser{})`
    and `svc.RegisterProvider("bridge:example", p)`. Skips unless `DBTEST_ENGINE=pgsql` as the
    neighbouring file does.
  In `internal/test/wipetest/pending_lock_pgsql_test.go` (`//go:build enginecompare`), following
  `TestWipe_ImportQueueWriterWins` in `import_lock_pgsql_test.go` (its `lockRig`, `wipe`,
  `sqlState`; the wipe lives outside `internal/imports`, so the race is tested here):
  - `TestWipe_PendingSyncVersusAccountOwnerWipe` (Review Focus 3): userA's `bridge:example`
    source maps `ACT-1` to an account owned by user B and shared to userA with write
    access; the bridge answer has one booked row and one hold. Park the sync inside its
    account transaction right after `LockAccountLink`; start user B's wipe on the rig's
    other pool and wait until it is blocked (it waits on the account key-share the sync
    took, not on the link); release the sync. Assert the sync returns no error and
    `sqlState` of neither side is `40P01`, the booked transaction was written, then the
    wipe completes (`wipeResult` without error, retries allowed) and the account, the link
    and the hold are gone.
  - `TestWipe_PendingSyncVersusSourceOwnerWipe`: the same with userA (the source owner)
    wiped while the sync is parked after `LockSourceForPending` → no 40P01; the wipe
    finishes after the sync commits; source, links and holds are gone.
- [ ] **Step 2: Run** `go test ./internal/imports/ -run 'PendingSync|PendingCleanup' -count=1`.
  Expected: FAIL (`PendingCount` undefined, fake fields unused).
- [ ] **Step 3: Implement** the DTO field, `pending.go` (`pendingSync`, `gate`,
  `pendingGate`, `storePending`, `equalCredential`), the `Sync`/`syncAccount` changes and
  the five lock/cleanup changes, and `bridgeErrorsMessage`. Keep the existing comments of `Sync`; add one short
  why-comment on the fetch number and one on the lock order.
- [ ] **Step 4: Run** `go test ./internal/imports/... -count=1`, then `make swagger`, then
  `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ -count=1` and
  `git diff --stat internal/test/apiparity/testdata` (only sync results gain
  `"pendingCount": 0`), then `go test ./internal/test/apiparity/ ./internal/test/mcpparity/ ./internal/test/revisionguard/ -count=1`
  and `make go-lint`. With a PostgreSQL URL available:
  `DBTEST_ENGINE=pgsql go test -tags enginecompare ./internal/imports/ ./internal/test/wipetest/ -run 'PendingLock|PendingSync' -count=1`
  (otherwise CI runs it). Expected: PASS.
- [ ] **Step 5: Commit**
  `git add internal/imports internal/model/imports_dto.go internal/test/apiparity/testdata internal/web/apidoc/docs`,
  message `feat: imports sync stores pending bank rows behind a credential and fetch-order fence`.

### Task 4: Read route `get-pending-transaction-list`

**Files:**
- Modify: `internal/model/imports_dto.go` (two result types)
- Modify: `internal/imports/ports.go` (`ReadableAccounts`, `ReadSnapshotRunner`),
  `internal/imports/service.go` (fields + `SetReadableAccounts`, `SetReadSnapshot`)
- Create: `internal/imports/pending_read.go`, `internal/imports/pending_read_test.go`
  (package `imports_test`)
- Create: `internal/imports/api/pending.go` (handler with swag block)
- Modify: `internal/imports/api/routes.go` (always-mounted route, next to `get-bridge-list`)
- Modify: `internal/server/services.go` (`importsSvc.SetReadableAccounts(accountSvc)`,
  `importsSvc.SetReadSnapshot(txm)`)
- Create: `internal/server/import_pending_test.go` (package `server_test`)
- Modify: `internal/test/apiparity/stubprovider.go`, `harness.go` (two harness options and
  their seeds, three Auth labels), `apiparity.go` (two `Scenario` fields),
  `catalogue_import.go`, `guard_test.go` (`minRoutes` 156 → 157 with a dated comment line),
  `catalogue_test.go` (`min` 103 → 105 with a dated comment line); new goldens via
  `UPDATE_GOLDEN=1`.
- Regenerated: `internal/web/apidoc/docs/` via `make swagger`.

**Interfaces:**
- Consumes: `Repository.ListPendingByAccount(ctx, accountID) ([]model.ImportPendingView, error)`
  where `ImportPendingView` embeds `ImportPendingTransaction` (`ID, AccountLinkID, ExternalID,
  Amount, Currency, Payee, Description, TransactedAt *time.Time, FirstSeenAt, LastSeenAt`) and
  adds `AccountID vo.Id, Mode string, PendingCheckedAt *time.Time, SourceID vo.Id,
  SourceUserID vo.Id, Provider string`. `*appaccount.Service` already has
  `AvailableAccountIDs(ctx, userID) ([]vo.Id, error)` (own + accepted shares, not deleted,
  hidden folders included). `*backend.TxManager` has
  `WithReadSnapshot(ctx, fn func(ctx context.Context) error) error` (used by
  `internal/notification`, whose `usecase.go` declares it in its own `TxManager` port).
  Fixture builders `ImportPendingTransaction`, `ImportAccountLinkPendingState`.
- Produces:
  ```go
  // internal/imports/ports.go
  type ReadableAccounts interface {
      AvailableAccountIDs(ctx context.Context, userID vo.Id) ([]vo.Id, error)
  }
  // one consistent snapshot for every read of the pending list
  type ReadSnapshotRunner interface {
      WithReadSnapshot(ctx context.Context, fn func(ctx context.Context) error) error
  }
  // internal/imports/service.go
  func (s *Service) SetReadableAccounts(r ReadableAccounts)
  func (s *Service) SetReadSnapshot(r ReadSnapshotRunner)
  func (s *Service) GetPendingTransactionList(ctx context.Context, userID vo.Id) (*model.GetImportPendingTransactionListResult, error)

  // internal/model/imports_dto.go
  type ImportPendingTransactionResult struct {
      Id          string `json:"id"`
      AccountId   string `json:"accountId"`
      SourceId    string `json:"sourceId"`
      SourceName  string `json:"sourceName"`
      Payee       string `json:"payee"`
      Description string `json:"description"`
      Amount      string `json:"amount"`
      Currency    string `json:"currency"`
      Date        string `json:"date"`      // UTC "2006-01-02 15:04:05" or ""
      CheckedAt   string `json:"checkedAt"` // UTC "2006-01-02 15:04:05" or ""
  }
  type GetImportPendingTransactionListResult struct {
      Items []ImportPendingTransactionResult `json:"items"`
  }
  ```
- Route: `mux.Handle("GET /api/v1/import/get-pending-transaction-list", auth(h.GetPendingTransactionList))`,
  outside the `providers.Pull` block. Handler body `endpoint.HandleNoBody(w, r, h.svc.GetPendingTransactionList)`.
  Swag block in the style of `GetBridgeList` in `api/source.go`: Summary
  `List pending bank transactions`, Description `Returns the pending (not yet booked)
  transactions operator bridges reported at their last sync, for every account the caller can
  read. Read-only: they are not transactions and change no balance.`, `@Router
  /api/v1/import/get-pending-transaction-list [get]`, 200/401/500 like `GetBridgeList`.

**Algorithm (`GetPendingTransactionList`):** everything below runs inside ONE
`s.snapshot.WithReadSnapshot(ctx, …)` callback (a nil `snapshot`, as in unit tests that do
not set it, falls back to `s.tx.WithTx`), so a share revoked or an account deleted while the
list is read cannot leak rows written after it.
1. `ids := s.readable.AvailableAccountIDs(ctx, userID)` (a nil `readable` answers empty items).
2. For each id: `rows := s.repo.ListPendingByAccount(ctx, id)`. Keep a row only when ALL hold:
   `_, isBridge := model.ImportBridgeProviderID(row.Provider)` is true AND
   `s.providerEnabled(row.Provider)`; `row.Mode == model.ImportAccountLinkModeImport`;
   `s.accounts.AccountDeleted(ctx, row.AccountID)` is false (NotFound hides; any other error
   fails the request); `s.writeAccess(ctx, row.SourceUserID, row.AccountID)` is writable (an
   error fails the request; cache per (owner, account) within the call).
3. Map: `Id: row.ID.String()`, `AccountId: row.AccountID.String()`,
   `SourceId: row.SourceID.String()`, `SourceName: s.providerName(row.Provider)` (the
   configured display name), `Payee`, `Description`, `Amount` verbatim, `Currency`,
   `Date: optionalTime(utcPtr(row.TransactedAt))`, `CheckedAt: optionalTime(utcPtr(row.PendingCheckedAt))`;
   `optionalTime` (in `service.go`) formats `datetime.Layout` and gives `""` for nil without
   converting zones, so add `func utcPtr(t *time.Time) *time.Time { if t == nil { return nil }; u := t.UTC(); return &u }`.
4. Sort in Go: `AccountId` ascending, undated (`TransactedAt == nil`) first, then
   `TransactedAt` descending, then `Id` ascending. `Items` is `make([]…, 0)`, never nil.

**Parity stub (`stubprovider.go`):** add `stubPendingURL = "https://u:p@bridge.example/pending"`
handled by both `ListAccounts` (returns `stubAccounts()`) and `FetchTransactions`, which
returns `stubAccounts()`, no booked rows, no warnings, `PendingAsked: true`, and
```go
at := ClockTime.Add(-2 * time.Hour).UTC().Truncate(time.Second)
…
Pending: []model.ExternalPendingTransaction{
    {ExternalAccountID: "ACT-CHK", ID: "chk-p1", Amount: "-4.50", Payee: "Corner Coffee", Description: "Corner Coffee", At: &at},
    {ExternalAccountID: "ACT-CHK", ID: "chk-p2", Amount: "-62.18", Payee: "Green Grocer", Description: "Green Grocer"},
},
```
(`harness.go` keeps `stubProvider{}` for both provider entries; the URL alone selects the
pending answer). The normaliser rewrites datetimes and UUIDv7 ids by shape, so `date`,
`checkedAt` and the minted ids are stable in goldens.

**Parity harness additions:**
- `Scenario` gains `PendingShares bool` and `NoPullProviders bool`, mapped in
  `HarnessOptions` to `WithPendingShares()` and `WithoutPullProviders()`.
- `WithPendingShares()` seeds, after `Seed`: user `ShareGuestID`
  (`"0d000000-0000-0000-0000-000000000001"`, `share-guest@example.test`) with an ACCEPTED
  guest-role grant on `SharedAccount` (`f.AccountAccess(SharedAccount, ShareGuestID, int(model.RoleGuest))`);
  user `SharePendingID` (`…000000000002`, `share-pending@example.test`) with an UNACCEPTED
  grant (`f.AccountAccessPending(SharedAccount, SharePendingID, int(model.RoleUser))`); each
  with a session token minted like the readonly user's; and an OAuth token of the owner with
  scope `mcp` (`McpToken = "eco_oat_owner-mcp-token-0000000000000000000000000000"`, sized like
  `ReadToken`). Auth labels `"share_guest"`, `"share_pending"`, `"mcp"` resolve to them
  (fatal without the option), documented on `Call.Auth`.
- `WithoutPullProviders()` sets `cfg.SimpleFINDisabled = true` and no bridges.

**Parity scenarios** (in `catalogue_import.go`, after `import_bridge_connect_sync`):
- `import_bridge_pending` (`PendingShares: true`): guest `create-source` (`bridge:example`,
  name `Example`, ciphertext `v1:aXY=:Y3Q=`, capture id); guest `link-account` of `ACT-CHK`
  to `SharedAccount` with the body the existing link-account scenarios use; guest
  `sync-source` with `stubPendingURL`, `startDate` `ClockTime-30d` and no `endDate` (a
  complete view); then `get-pending-transaction-list` as `guest` (2 items, chk-p2 undated
  first, `sourceName` `"Example"`), `owner` (accepted user-role share: same 2),
  `share_guest` (accepted guest-role, read-only: same 2), `share_pending` (unaccepted:
  `items: []`), `readonly` (no access: `[]`); errors with `ExpectStatus: 401` for `""`,
  `ingest`, `read` and `mcp`; then guest `account/revoke-access` removing the owner's grant
  (the body the `revoke-access` call in `catalogue_account.go` uses, with `SharedAccount`
  and `OwnerID`) and owner `get-pending-transaction-list` → `[]` (revoked); then guest
  `ignore-account` of `ACT-CHK` and guest `get-pending-transaction-list` → `[]`.
- `import_pending_no_providers` (`NoPullProviders: true`): owner
  `get-pending-transaction-list` → 200 `{"items":[]}` (the route is always mounted).

- [ ] **Step 1: Write failing tests.**
  `internal/imports/pending_read_test.go` (harness `setup(t)`; add
  `h.svc.SetReadableAccounts(fakeReadable{"<user>": {ids…}})`, a map-backed fake defined in
  the test file; seed with `f.ImportSource`, `f.ImportAccountLink`,
  `f.ImportPendingTransaction`, `f.ImportAccountLinkPendingState`;
  `h.svc.EnableProvider("bridge:example", "Example", simplefin.Parser{})`):
  - `TestPendingRead_ListsActiveBridgeRows`: rows `b` dated 10:00, `a` dated 11:00, `u`
    undated on acct1 → items in order `u, a, b`; `SourceName == "Example"`,
    `SourceId == bankSource`; `Amount` verbatim (`"-4.50"`); `Date == "2026-08-20 11:00:00"`
    for `a`, `""` for `u`; `CheckedAt == "2026-08-20 12:00:00"`.
  - `TestPendingRead_HidesDisabledBridgeAndSimpleFIN`: rows on a `bridge:gone` source (not
    enabled) and on a `simplefin` source → not listed.
  - `TestPendingRead_HidesInactiveMappings`: rows on an `ignore` link → not listed; rows on
    acct1 while `h.accounts.deleted = true` → not listed (the fake readable still returns
    acct1; the explicit `AccountDeleted` step hides them); a mapping by userB's source to
    acct1 where userB has no write access → not listed.
  - `TestPendingRead_OnlyReadableAccounts`: rows on acct1 and acctB, readable lists only acct1
    → only acct1's rows.
  - `TestPendingRead_RunsInOneSnapshot`: `h.svc.SetReadSnapshot(spy)` where `spy` counts
    calls and runs `fn` on `h.db.TX` → exactly one call, and `AvailableAccountIDs` was called
    from inside it (the fake records a ctx value the spy sets).
  - `TestPendingRead_EmptyIsNotNull`: no rows → `Items != nil`, `len == 0`; JSON-marshalled
    result equals `{"items":[]}`.
  `internal/server/import_pending_test.go`:
  - `TestImportPending_RealBridgeEndToEnd` (Review Focus 1): following
    `TestImportBridges_RealClientIsPinned` in `import_bridges_test.go`, start an
    `httptest.Server` bridge that records each request's query and answers `/accounts` with
    one account `ACT-1` (USD) holding one booked row and, when `pending=1` is in the query,
    also `{"id":"P-1","amount":"-4.50","payee":"Corner Coffee","transacted_at":<unix>,"pending":true}`.
    Configure it as bridge `Example`; create the source, link `ACT-1` to an owned account
    (`s.f.Account(fixture.Account{UserID: s.user, Name: "Card"})`), sync. Assert: the
    transaction fetch's query has `pending=1`; a `balances-only=1` request (from
    `list-external-accounts`) does not; the sync result has `pendingCount == 1`; the booked
    row imported once; `GET /api/v1/import/get-pending-transaction-list` returns one item
    with `sourceName "Example"`, `amount "-4.50"`, `accountId` = the linked account.
  - `TestImportPending_PendingOnlyChangesNothing` (Review Focus 5): the same bridge first
    answers only the hold (no booked row). Read `get-account-list` (balance and
    `transactionsRevision` of the account) and `get-account-transaction-list` before and
    after the sync → identical; the run's counters are all 0; the list shows the hold. Then
    the bridge answers the booked row (same id `P-1`, no pending) → one transaction, the list
    is empty; a third identical sync → still one transaction. Repeat the settlement with a
    different booked id.
  - `TestImportPending_HostileHoldKeepsBookedRow`: the bridge answers a valid booked row
    and holds with a NUL in the payee and `transacted_at` 253402300800 → the sync returns
    200, the booked row is imported, the holds are listed (payee without NUL, `date` from
    `posted` or `""`). Runs on both engines in CI (PostgreSQL rejects NUL in text and
    years past 9999).
  - `TestImportPending_ReconnectClears`: after a sync with a hold, `create-source` for the
    same bridge with a new `credentialCiphertext` → the list is empty.
  - `TestImportPending_SimpleFINServerSendsNoPending`: the same document served to the
    plain SimpleFIN provider, injected through `server.Seams.ImportProviders["simplefin"]` as
    `simplefin.New(simplefin.Options{AllowHTTP: true, AllowPrivateHosts: true})` (SimpleFIN's
    production options plus the two switches a loopback test server needs; `Pending` unset as
    in production) with the access URL pointing at the test server → no request carries
    `pending`, the sync result `pendingCount == 0`, the list `items` is `[]`.
- [ ] **Step 2: Run** `go test ./internal/imports/ ./internal/server/ -run 'PendingRead|ImportPending' -count=1`.
  Expected: FAIL (undefined `SetReadableAccounts`, 404 on the route).
- [ ] **Step 3: Implement** the DTOs, ports, service method, handler, route, wiring, stub,
  harness options and the two scenarios; raise the two parity floors with comments
  `// 156 -> 157 on 2026-12-09: import/get-pending-transaction-list.` and
  `// 103 -> 105 on 2026-12-09: +import_bridge_pending, import_pending_no_providers`.
- [ ] **Step 4: Run** `make swagger`, `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/ -count=1`,
  inspect `git diff internal/test/apiparity/testdata` (two new goldens; no existing golden
  changes, since the extra seeds exist only under `WithPendingShares`), then
  `go test ./internal/imports/... ./internal/server/ ./internal/test/apiparity/ ./internal/web/... -count=1`
  and `make go-lint`. Expected: PASS.
- [ ] **Step 5: Commit**
  `git add internal/model/imports_dto.go internal/imports internal/server internal/test/apiparity internal/web/apidoc/docs`,
  message `feat: get-pending-transaction-list for pending bank rows`.

### Task 5: SPA data layer and sync messages

All paths are under `web/src/` unless they start with `locales/`; run `pnpm` from `web/`.

**Files:**
- Modify: `api/dto/imports.ts` (`SyncImportSourceResultDto.pendingCount`, new
  `ImportPendingTransactionDto`), `api/imports.ts` (`getPendingTransactionList`),
  `app/queryKeys.ts` (`importPending`), `lib/queryPersist.ts` (exclude it),
  `lib/queryPersist.test.ts`
- Modify: `features/imports/queries.ts` (`usePendingBankTransactions`, invalidations),
  `features/imports/sidebarSync.ts` (`afterPullSync`, `SidebarSyncTotals.pending`)
- Create: `features/imports/syncMessage.ts`, `features/imports/syncMessage.test.ts`
- Modify: `features/imports/PullSourcePage.tsx` (toast via `pageSyncToast`),
  `app/layouts/ApplicationLayout.tsx` (toast via `sidebarSyncToast`)
- Modify: `test/fixtures.ts` (`importPending: [] as unknown[]` in the data, handler
  `http.get('*/api/v1/import/get-pending-transaction-list', () => envelope({ items: data.importPending }))`
  next to the `get-bridge-list` one in `coreHandlers`)
- Modify: `locales/*.json` (11 catalogues: six keys)
- Modify (existing tests that break on the new shapes): `app/layouts/ApplicationLayout.test.tsx`
  (the `syncPullSourcesIfDue` mock values, e.g. line ~585, gain `pending: 0`),
  `features/imports/queries.test.tsx` (the `IMPORT_SYNC` expectation at line ~288 gains
  `pending: 0`), `features/imports/sidebarSync.test.ts` (every totals expectation, lines ~70,
  106, 154, 175, 210, 248, 343, gains `pending: 0`).

**Interfaces:**
- Produces:
  ```ts
  // api/dto/imports.ts
  export interface SyncImportSourceResultDto { run: ImportRunDto; accounts: ExternalAccountDto[]; pendingCount?: number } // absent from an older server
  export interface ImportPendingTransactionDto {
    id: Id; accountId: Id; sourceId: Id; sourceName: string; payee: string; description: string
    amount: string; currency: string; date: string; checkedAt: string // UTC "YYYY-MM-DD HH:mm:ss" or ""
  }
  // api/imports.ts: 404 (a server without the route) reads as no rows, like getBridgeList
  export async function getPendingTransactionList(opts?: { signal?: AbortSignal }): Promise<ImportPendingTransactionDto[]> // passes opts.signal to api.get, as getBridgeList does
  // app/queryKeys.ts
  importPending: ['importPending'] as const,
  // features/imports/queries.ts
  export function usePendingBankTransactions(): UseQueryResult<ImportPendingTransactionDto[]>
  // features/imports/syncMessage.ts
  export interface SyncToast { tone: 'success' | 'warning'; text: string }
  export function pageSyncToast(t: TFunction, run: ImportRunDto, pending: number): SyncToast | null
  export function sidebarSyncToast(t: TFunction, totals: SidebarSyncTotals): SyncToast | null
  // features/imports/sidebarSync.ts
  export interface SidebarSyncTotals { imported: number; matched: number; failed: number; pending: number }
  ```
- `usePendingBankTransactions`: `useQuery({ queryKey: queryKeys.importPending, queryFn: ({ signal }) => importsApi.getPendingTransactionList({ signal }), staleTime: TEN_MINUTES, refetchOnWindowFocus: true })`
  (use the `t` type and `TEN_MINUTES` import the neighbouring hooks use). The account page,
  tiles and sidebar (later work) all read this one hook.
- Refresh `queryKeys.importPending` in: `afterPullSync`; `useApplyImportAccount` (shared
  by link, ignore and unlink); `useCreateImportSource` and `useDeleteImportSource`
  `onSuccess`. Each refresh is one helper in `queries.ts`:
  ```ts
  export async function refreshPendingBank(queryClient: QueryClient): Promise<void> {
    // a GET started before the write would otherwise land after it and be taken as fresh
    await queryClient.cancelQueries({ queryKey: queryKeys.importPending, exact: true })
    await queryClient.invalidateQueries({ queryKey: queryKeys.importPending, exact: true })
  }
  ```
  called as `void refreshPendingBank(queryClient)` (`sidebarSync.ts` imports it). The
  sidebar sync button already invalidates every query.
- `queryPersist.ts`: add `query.queryKey[0] !== queryKeys.importPending[0] &&` with the
  comment `// a hold is "now" at the bank: a restored list would show holds long settled`.
- `afterPullSync`: `trackEvent(METRICS.IMPORT_SYNC, { trigger, imported, matched, pending: result.pendingCount ?? 0, from })`.
  `syncPullSourcesIfDue`: totals start `{ imported: 0, matched: 0, failed: 0, pending: 0 }`
  and add `result.pendingCount ?? 0`.

**Messages** (`syncMessage.ts`; `t` from i18next as the callers have it):
- `pageSyncToast(t, run, pending)`:
  - `run.status === 'partial' && pending > 0` → warning
    `imports.simplefin.sync.partial_pending_toast {imported, matched, pending}` (a sync with
    warnings can still commit holds; the failure part is in the text). `partial` with no
    pending, and `failed`, stay `null` as today (the run page and Inbox show them).
  - `completed`: `pending > 0 && imported + matched === 0` → success
    `imports.simplefin.sync.pending_only_toast {pending}`; `pending > 0` → success
    `imports.simplefin.sync.done_pending_toast {imported, matched, pending}`; else the
    existing success `imports.simplefin.sync.done_toast {imported, matched}`.
- `sidebarSyncToast(t, totals)`: `imported + matched > 0` → with `pending > 0`
  `imports.data_page.sync_all_done_pending {imported, matched, failed, pending}`, else the
  existing `imports.data_page.sync_all_done` (tone warning when `failed > 0`, else success);
  `imported + matched === 0 && pending > 0` → with `failed > 0` warning
  `imports.data_page.sync_all_pending_failed {pending, failed}`, else success
  `imports.data_page.sync_all_pending_only {pending}`; else `null`.
- `PullSourcePage.tsx` line ~116 becomes
  `const msg = pageSyncToast(t, result.run, result.pendingCount ?? 0); if (msg) toast[msg.tone](msg.text)`,
  moved out of the `completed` check (the helper decides). `ApplicationLayout.tsx` line ~163:
  `const msg = totals && sidebarSyncToast(t, totals); if (msg) toast[msg.tone](msg.text)`
  (sonner has `toast.warning`).

**Catalogue keys** (`en` text below; translate for the other ten with the same placeholders,
de Sie, nl u, fr vous, pt European; "pending at bank" = the bank has not booked it yet):
- `imports.simplefin.sync.done_pending_toast`: `"{imported} imported, {matched} matched, {pending} pending at bank"`
- `imports.simplefin.sync.pending_only_toast`: `"Nothing new imported, {pending} pending at bank"`
- `imports.data_page.sync_all_done_pending`: `"{imported} imported, {matched} matched, {failed} failed, {pending} pending at bank"`
- `imports.data_page.sync_all_pending_only`: `"Nothing new imported, {pending} pending at bank"`
- `imports.simplefin.sync.partial_pending_toast`: `"Synced with problems: {imported} imported, {matched} matched, {pending} pending at bank"`
- `imports.data_page.sync_all_pending_failed`: `"Nothing new imported, {pending} pending at bank, {failed} failed"`

- [ ] **Step 1: Write failing tests.**
  - `features/imports/syncMessage.test.ts` with a `t` that returns `key + JSON.stringify(vars)`:
    completed 2/1 imported/matched + 0 pending → `done_toast`; + 3 pending →
    `done_pending_toast` with `pending: 3`; 0/0 + 2 pending → `pending_only_toast`; 0/0 + 0
    → `done_toast` (unchanged: a completed empty sync still says "0 imported, 0 matched");
    `status: 'partial'` (a warning) with 2 committed holds → warning `partial_pending_toast`
    with `pending: 2`; `partial` with 0 pending → `null`; `failed` → `null`. Sidebar
    (`{imported, matched, failed, pending}`): `{1,0,0,0}` → success `sync_all_done`;
    `{1,0,1,2}` → warning `sync_all_done_pending`; `{0,0,0,2}` → success
    `sync_all_pending_only`; `{0,0,1,2}` (one source failed, another found holds) → warning
    `sync_all_pending_failed`; `{0,0,1,0}` → `null`.
  - `lib/queryPersist.test.ts` (Review Focus 5, cold offline): a successful `['importPending']`
    query is not dehydrated, and a client restored from the persisted state has no
    `['importPending']` data (follow the file's existing exclusion tests, e.g.
    `importMatchText`).
  - `features/imports/queries.test.tsx`, stale-GET case: hold a first
    `get-pending-transaction-list` response (an msw handler awaiting a promise) that would
    return one hold, run a successful `useIgnoreImportAccount` while it is outstanding, then
    release it and let the refetch answer `[]` → the hook's data ends `[]` (the held request
    was aborted: its `request.signal.aborted` is true in the handler).
  - `features/imports/queries.test.tsx`: `['importPending']` is invalidated after a
    successful link (`useLinkImportAccount`), ignore, unlink, `useCreateImportSource`
    (reconnect: an existing source id with a new ciphertext) and `useDeleteImportSource`
    (disconnect); and `useSyncImportSource`'s `IMPORT_SYNC` event carries `pending` from
    `pendingCount`.
  - `features/imports/sidebarSync.test.ts` (or the file testing `afterPullSync`): after a
    sync result with `pendingCount: 2`, `trackEvent` got `pending: 2`, the
    `['importPending']` query was invalidated, and `syncPullSourcesIfDue` totals carry
    `pending: 2`. Fixtures without `pendingCount` read as 0.
- [ ] **Step 2: Run** `pnpm vitest run src/features/imports/syncMessage.test.ts src/lib/queryPersist.test.ts src/features/imports/sidebarSync.test.ts src/features/imports/queries.test.tsx`.
  Expected: FAIL.
- [ ] **Step 3: Implement** the DTOs, API function, key, persistence exclusion, hook,
  invalidations, totals, messages, the two call sites, the msw default handler, the six
  keys in all 11 catalogues, and the `pending: 0` additions to the existing tests listed
  under Files.
- [ ] **Step 4: Run** the three test files again, then
  `pnpm vitest run src/features/imports src/app/layouts src/lib/metrics-coverage.test.ts src/lib/queryPersist.test.ts`,
  `go test ./internal/test/i18ntest/ -count=1` (from the repo root), `pnpm exec tsc -b` and `pnpm lint`. Expected: PASS.
- [ ] **Step 5: Commit**
  `git add web/src locales`, message `feat(web): pending bank rows query and sync messages`.

### Task 6: Account page card and balance hint

All paths are under `web/src/` unless they start with `locales/`; run `pnpm` from `web/`.

**Files:**
- Create: `features/accounts/pendingBank.ts`, `features/accounts/pendingBank.test.ts`
- Create: `features/accounts/PendingBankCard.tsx`
- Modify: `features/accounts/AccountPage.tsx`, `features/accounts/AccountPage.test.tsx`
- Modify: `lib/metrics.ts` (`ACCOUNT_PENDING_SHOW: 'appAccountPendingShow'`, next to the
  other `ACCOUNT_*` keys)
- Modify: `locales/*.json` (11 catalogues: the `accounts.pending.*` keys below except `mark`)

**Interfaces:**
- Consumes: `usePendingBankTransactions()` from `features/imports/queries.ts` (one in-memory
  query over `GET /api/v1/import/get-pending-transaction-list`, items
  `ImportPendingTransactionDto { id, accountId, sourceId, sourceName, payee, description, amount, currency, date, checkedAt }`
  where `date`/`checkedAt` are UTC `"YYYY-MM-DD HH:mm:ss"` or `""`, server-sorted: per
  account undated first, then date descending); `test/fixtures.ts` `coreHandlers` serves it
  from `data.importPending` (default `[]`); `useMoneyFormat()` (`money.exact(amount, currency)`),
  `codeCurrency(code)` from `lib/money.ts`, `add`/`isZero` from `lib/decimal.ts`,
  `parseUtcDateTime`, `formatShortInstantDay(utc, lang)` from `lib/datetime.ts`.
- Produces (`pendingBank.ts`, pure):
  ```ts
  export function pendingForAccount(items: ImportPendingTransactionDto[] | undefined, accountId: Id): ImportPendingTransactionDto[] // server order kept
  export function accountIdsWithPending(items: ImportPendingTransactionDto[] | undefined): Set<Id>
  export type PendingHint = { kind: 'sum'; amount: string } | { kind: 'count'; count: number }
  // null for no rows; 'count' when any row's currency differs from accountCurrencyCode
  export function pendingHint(rows: ImportPendingTransactionDto[], accountCurrencyCode: string): PendingHint | null
  // the oldest non-empty checkedAt among rows, or ''
  export function oldestCheckedAt(rows: ImportPendingTransactionDto[]): string
  // more than one distinct sourceId: two users can connect bridges of the same name to one
  // shared account, so names cannot tell sources apart
  export function showsSourceNames(rows: ImportPendingTransactionDto[]): boolean
  export const PENDING_CARD_ROWS = 5
  ```
  `PendingBankCard({ account, rows }: { account: AccountDto; rows: ImportPendingTransactionDto[] })`
  renders nothing for no rows.

**Card** (placed directly before `<HistoryDragProvider` in `AccountPage.tsx`, both layouts):
- A tinted rounded card (`rounded-xl bg-econumo-card/60` or the tint the inbox cards use; no
  border weight, no bold), `role="region"`, `aria-label` = the heading text,
  `data-testid="pending-bank-card"`, full width.
- Heading: `t('accounts.pending.heading', { count })` in `text-sm text-muted-foreground`.
- Rows (`data-testid="pending-bank-row"`, a plain `div`, never a button or link, no drag
  handle, `text-muted-foreground`): a lucide `Clock` icon (`size-4`, `aria-hidden`), payee,
  description (truncate), the date (`formatShortInstantDay(row.date, lang)`, or
  `t('accounts.pending.no_date')` when `date === ''`), the source name when
  `showsSourceNames(rows)`, and the signed amount
  `money.signed(row.amount, (a) => money.exact(a, cur, { extraDigits: true }))` with
  `cur = row.currency === account.currency.code ? account.currency : codeCurrency(row.currency)`
  (a refund hold reads `+…`, a purchase `−…`),
  `tabular-nums`.
- Shows the first `PENDING_CARD_ROWS` rows; when more, a ghost text button
  `t('accounts.pending.show_all', { count })` expands to all (local state, resets on account
  change).
- Last line: from `oldestCheckedAt(rows)`: when empty, nothing; when it is today in local
  time, `t('accounts.pending.checked_today', { time })` with
  `time = new Intl.DateTimeFormat(lang, { hour: '2-digit', minute: '2-digit' }).format(parseUtcDateTime(at))`;
  otherwise `t('accounts.pending.checked', { date: formatShortInstantDay(at, lang) })`.
- Analytics: on the first render with rows in this page load (a module-level
  `let pendingShown = false`), `trackEvent(METRICS.ACCOUNT_PENDING_SHOW, { rows: rows.length })`
  in an effect; never again until reload. No payee, amount, source or bridge name.

**Balance hint** (both headers, as its own line BELOW the whole balance row: the compact
header's `<span className="flex items-center gap-2">` holding the balance and avatars, and
the desktop header's `<div className="flex flex-wrap items-baseline gap-x-1.5">` holding the
balance and credit text, are horizontal flex rows, so the hint goes after that element, not
inside it; the balance text itself is untouched): a `<p data-testid="account-pending-hint">`,
`text-xs text-muted-foreground/70` (compact) / `text-[13px] text-muted-foreground/70`
(desktop): `pendingHint` `sum` → `t('accounts.pending.balance_sum', { amount: money.signed(sum, (a) => money.exact(a, account.currency, { extraDigits: true })) })`;
`count` → `t('accounts.pending.balance_count', { count })`; null → nothing.

**Catalogue keys** (`en` text; translate for the other ten with the same placeholders; every
`{count}` stands alone as a number beside a noun-free phrase, so no plural forms are needed;
a translation that would need one rephrases to keep the number standalone):
- `accounts.pending.heading`: `"Pending at bank · {count} · not counted yet"`
- `accounts.pending.no_date`: `"Seen at last sync"`
- `accounts.pending.checked_today`: `"Bank checked today at {time}"`
- `accounts.pending.checked`: `"Bank checked {date}"`
- `accounts.pending.show_all`: `"Show all {count}"`
- `accounts.pending.balance_sum`: `"{amount} pending"`
- `accounts.pending.balance_count`: `"{count} pending"`

- [ ] **Step 1: Write failing tests.**
  - `features/accounts/pendingBank.test.ts` (Review Focus 5): `pendingHint` sums
    `"-4.50"` and `"-62.18"` in `USD` to `"-66.68"`; one `EUR` row among `USD` rows →
    `{ kind: 'count', count: 3 }`; no rows → null. `oldestCheckedAt` skips `''` and picks
    the earliest. `showsSourceNames` false for one `sourceId`, true for two `sourceId`s
    that share a `sourceName`; a positive sum keeps its sign for `money.signed`.
    `pendingForAccount` keeps server order and filters by account; `undefined` → `[]`.
  - `features/accounts/AccountPage.test.tsx` (Review Focus 5), with `data.importPending`
    set to two USD rows on the page's account (`"-4.50"` Corner Coffee dated, `"-62.18"`
    Green Grocer undated, `checkedAt` set) plus one row on another account:
    the card shows the heading with 2, both payees, "Seen at last sync" for the undated row,
    and no row is a button/link (`within(card).queryAllByRole('button')` is empty with ≤5
    rows); `account-balance` text equals what it shows with `importPending: []`
    (render twice and compare); `account-pending-hint` reads the formatted `-66.68`
    followed by "pending"; with 7 rows only 5 show until "Show all 7" is clicked; with
    `importPending: []` neither the card nor the hint exists; `trackEvent` was called once
    with `METRICS.ACCOUNT_PENDING_SHOW` and `{ rows: 2 }` (spy the module the page imports;
    reset the module flag between tests with `vi.resetModules` or an exported
    `__resetPendingShownForTests`); the hint is not inside the element that holds
    `account-balance` (`balance.parentElement` does not contain the hint). Two rows with
    different `sourceId` and the same `sourceName` show the source on each row; one
    `sourceId` shows none. Warm offline: after the card rendered, set
    `onlineManager.setOnline(false)` and trigger a refetch/focus → the card is still shown
    (restore online in cleanup).
    Fractional foreign hold: a USD account with an `EUR` row `"-0.40"` → the row reads a
    formatted `0.40` with the EUR label and a minus (not `0`): `codeCurrency` has
    `fractionDigits: 0` and only `extraDigits` keeps the cents; the hint reads "1 pending".
- [ ] **Step 2: Run** `pnpm vitest run src/features/accounts/pendingBank.test.ts src/features/accounts/AccountPage.test.tsx`.
  Expected: FAIL.
- [ ] **Step 3: Implement** `pendingBank.ts`, `PendingBankCard.tsx`, the page changes, the
  metric key and the seven keys in all 11 catalogues.
- [ ] **Step 4: Run** the two files again, then
  `pnpm vitest run src/features/accounts src/lib/metrics-coverage.test.ts`,
  `go test ./internal/test/i18ntest/ -count=1` (repo root), `pnpm exec tsc -b` and `pnpm lint`.
  Expected: PASS.
- [ ] **Step 5: Commit** `git add web/src locales`, message
  `feat(web): pending at bank card and balance hint on the account page`.

### Task 7: Clock mark on the sidebar, rail and account tile

All paths are under `web/src/` unless they start with `locales/`; run `pnpm` from `web/`.

**Files:**
- Create: `features/accounts/PendingMark.tsx`
- Modify: `features/accounts/SidebarAccountTree.tsx`, `features/accounts/AccountTile.tsx`
- Modify (tests): `features/accounts/SidebarAccountTree.test.tsx`,
  `features/accounts/AccountTile.test.tsx`
- Modify: `locales/*.json` (11 catalogues: `accounts.pending.mark`)

**Interfaces:**
- Consumes: `usePendingBankTransactions()` (`features/imports/queries.ts`) and
  `accountIdsWithPending(items): Set<Id>` (`features/accounts/pendingBank.ts`); msw default
  `data.importPending` in `test/fixtures.ts` (items
  `{ id, accountId, sourceId, sourceName, payee, description, amount, currency, date, checkedAt }`).
- Produces:
  ```tsx
  // a lucide Clock, size-3.5, with role="img" and aria-label = t('accounts.pending.mark')
  export function PendingMark({ className }: { className?: string }) // return type inferred
  ```
- `SidebarAccountTree` calls the hook ONCE and computes the set; it passes
  `pending={set.has(account.id)}` down. Desktop row: the mark after the name inside the name
  line (`selected ? 'text-white/70' : 'text-muted-foreground'`). Collapsed rail: a small mark
  in the button's corner (`absolute right-0.5 top-0.5`, the button gains `relative`) and the
  title AND its explicit `aria-label` (today `account.name`) both gain ` · ` +
  `t('accounts.pending.mark')`, so the button's accessible name includes the pending state. `AccountTile` gains an optional prop
  `pending?: boolean` (default false; the tree passes it) and shows the mark after the name.
- Catalogue key: `accounts.pending.mark`: `"Pending bank transactions"` (all 11).

- [ ] **Step 1: Write failing tests.** `SidebarAccountTree.test.tsx`: with
  `data.importPending` holding one row on account A, the desktop row of A contains
  `getByRole('img', { name: 'Pending bank transactions' })` and account B's row does not;
  the collapsed rail (`collapsed`) shows the mark for A only and A's button is found by
  `getByRole('button', { name: /Pending bank transactions/ })`; with `importPending: []` no
  mark anywhere. `AccountTile.test.tsx`: `pending` true → mark present, absent by default.
- [ ] **Step 2: Run** `pnpm vitest run src/features/accounts/SidebarAccountTree.test.tsx src/features/accounts/AccountTile.test.tsx`.
  Expected: FAIL.
- [ ] **Step 3: Implement** `PendingMark.tsx`, the tree and tile changes, the key in all 11
  catalogues.
- [ ] **Step 4: Run** `pnpm vitest run src/features/accounts src/app/layouts src/features/recurring/quickActions.test.tsx`,
  `go test ./internal/test/i18ntest/ -count=1` (repo root), `pnpm exec tsc -b` and `pnpm lint`.
  Expected: PASS.
- [ ] **Step 5: Commit** `git add web/src locales`, message
  `feat(web): clock mark on accounts with pending bank rows`.

### Task 8: Docs: regression plan, bridge guide, CLAUDE.md

**Files:**
- Modify: `docs/regression-test-plan.md` (section 5d, the import bridges block, before
  `## 6.`)
- Modify: `docs/import-bridges.md` (Accounts section, lines ~179-236: the request block,
  the date-range bullet, the "skipped" bullet and the failed-row bullet)
- Modify: `CLAUDE.md` (Transaction import: `35 routes` → `36 routes`; one bullet)

**Content:**
- Regression plan, new items in 5d in the file's style (numbered, verifiable outcome, 📱
  marker only where the item is checked on a phone):
  Items 1 and 4 need a bridge that answers `pending=1`; the example bridge gains that in a
  separate companion change to `econumo/bridge-example` (not in this plan), so mark them in
  the plan text as depending on it ("needs bridge-example with pending rows").
  1. A bridge that supports `pending=1` (the example bridge before its noon UTC): Sync →
     the toast adds "N pending at bank"; the account page shows "Pending at bank · N · not
     counted yet" above the list with clock-marked muted rows that cannot be opened, dragged
     or selected; the balance is unchanged and "<sum> pending" shows under it. 📱 the card is
     full width above the list.
  2. A sync that imports nothing but finds holds says "Nothing new imported, N pending at
     bank" (source page and sidebar button).
  3. The sidebar row, the collapsed rail and the phone tile show a clock mark on that
     account only; a screen reader reads the rail button with "Pending bank transactions".
  3a. A sync with a warning that still found holds says "Synced with problems: …, N pending
     at bank"; a sidebar pass where one source failed and another found holds says
     "Nothing new imported, N pending at bank, 1 failed".
  3b. Offline with the account page already open: the card stays; a cold start offline
     shows no card.
  4. After the bank settles the purchase (the example bridge after noon UTC), the next sync
     removes the hold and imports the booked row once.
  5. Ignore or remap the bank account → its holds disappear at once; disconnect the bridge
     → gone; reconnect → gone until the next sync.
  6. A plain SimpleFIN source never shows pending rows.
  7. A member with read-only access to a shared account sees the same card; a hold never
     appears in a budget, report or low-balance warning.
- `docs/import-bridges.md`, Accounts section:
  - Request block: add the line
    `GET <access URL path>/accounts?start-date=…&end-date=…&pending=1` as what a transaction
    fetch sends (the `balances-only=1` request never carries `pending`).
  - Date-range bullet: say the `start-date <= posted < end-date` filter is the rule for
    BOOKED rows; pending rows are "now" and should all be returned whatever the range (a
    pending row without a time is fine).
  - Replace the "skipped" bullet with: `pending=1` is optional; a bridge that supports it
    returns not-yet-booked rows in the same `transactions` list with `"pending": true`
    (`id` required, `amount` a signed decimal string, optional `transacted_at` or `posted`
    in Unix seconds, `payee`, `description`); a pending row's id may differ from the
    settled row's, but never return the same id as both pending and booked in one answer;
    Econumo shows them read-only on the mapped account, replaces them on every sync whose
    answer has no `errors` and whose range reaches now, keeps at most 200 per mapped bank
    account (per mapping: each Econumo mapping of an external account has its own 200),
    and never counts them in balances; a bridge without support ignores `pending=1` and
    returns booked rows only. Plain SimpleFIN is never asked.
  - Failed-row bullet: "A booked transaction Econumo cannot read is recorded as a failed
    row in the run; an unreadable pending row is dropped silently (its booked row will
    come)."
- Do not edit `econumo/bridge-example` (`PROTOCOL.md`, the noon transition, the checker):
  that is the separate companion change.
- `CLAUDE.md` Transaction import section: `35 routes` → `36 routes`, and after the Bridges
  bullet a compact bullet: "**Pending rows** (spec `2026-12-09-pending-bank-transactions-design.md`):
  bridges only (`simplefin.Options.Pending`), stored per mapping in
  `import_pending_transactions` (at most 200 per mapping), written under the source-then-link
  lock with a server credential check and a per-source fetch number
  (`import_sources.pending_fetch_seq` vs `import_account_links.pending_applied_seq`),
  removed only by a complete view; not transactions (no revision bump, no counters, never in
  balances);
  `get-pending-transaction-list` serves readable accounts' rows of active mappings."

- [ ] **Step 1:** Read the three places to edit and match their style.
- [ ] **Step 2:** Make the edits above.
- [ ] **Step 3: Run** `grep -n "36 routes" CLAUDE.md` and `grep -n "pending" docs/import-bridges.md`.
  Expected: one route-count hit; the new paragraph and the request line present, no
  "skipped" wording left, the cap stated per mapping.
- [ ] **Step 4:** `git diff --stat` shows only the three files.
- [ ] **Step 5: Commit** `git add docs/regression-test-plan.md docs/import-bridges.md CLAUDE.md`,
  message `docs: pending bank rows in the regression plan, bridge guide and CLAUDE.md`.

---

## Open points

Readings this plan chose where the spec left room or could not be built as written:

1. **"map" mode**: the code's link modes are `import`/`ignore`; "map" in the spec is `import`.
2. **"Nothing new" message**: no such string exists today; a completed empty sync still says
   "0 imported, 0 matched". Chosen: a new "Nothing new imported, N pending at bank" for the
   pending-only case; the empty case is unchanged.
3. **SimpleFIN malformed pending rows**: kept as failed events (today's behaviour); the
   pending flag is read first only when the client asked for pending rows.
4. **Migration version** `20261214000000`, above the versions open branches already use.
5. **Fence locks** are taken only for bridge sources, so SimpleFIN syncs and mapping
   changes take no new lock.
6. **Who reads**: accepted shares via `AvailableAccountIDs` (read-only grants included);
   the source owner's write access is re-checked per row (the dormant-mapping rule); the
   whole read runs in one read snapshot.
7. **Regression items 1 and 4** depend on the companion `econumo/bridge-example` change
   (pending rows until noon UTC, `PROTOCOL.md`, checker), which is tracked separately.
8. **pendingCount** counts each written mapping's stored rows after removal and the cap
   (kept older rows included), per the spec's wording.
9. **Tie-breaks**: cap by `external_id`, read by row id; amounts verbatim (`"-4.50"`).
10. **Fetch-order fence replaces the spec's timestamp fence.** The spec says a write is
    skipped when `pending_checked_at` is later than the fetch's send moment. Whole-second
    timestamps cannot order two sends in one second, and a warning or historical answer
    never moves `pending_checked_at`, so an older complete answer could erase its upserts.
    The plan uses a per-source counter drawn before each bridge fetch and a per-mapping
    `pending_applied_seq` written on every pending write; `pending_checked_at` is kept and
    set only by a complete view. The spec's fence sentence is being updated to match.
11. **Credential check stays server-side.** The check compares the ciphertext read before
    the fetch with the one under the source lock; it does not catch a tab that decrypted the
    old URL before a reconnect and sends it afterwards. Declined a client-sent fingerprint:
    a bridge serves one person's feed whatever the credential, booked rows have the same
    exposure today, and the spec asks for no client change.
12. **Partial sync with holds** gets its own warning toast ("Synced with problems: …");
    a partial or failed sync without holds keeps today's silence. A bridge whose `errors`
    entries are unreadable still makes the run partial (`bridgeErrorsMessage`).
14. **Wipe lock order**: pending paths key-share the source owner's user row and the
    mapped account before the source/link locks, matching the wipe's user → accounts →
    cascade order (`deletion_wipe.go`, `glue_user_wipe.go`). The wipe already sets a 400 ms
    `lock_timeout` and retries, so before this the likely outcome was a wipe retry rather
    than a stuck pair; the order removes the cycle itself.
13. **Source names on rows** are decided by distinct `sourceId` (additive wire field), not
    by name: two users can connect bridges of the same name to one shared account.

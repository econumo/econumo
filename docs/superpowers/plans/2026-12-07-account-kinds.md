# Account Kinds Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Accounts get a user-chosen kind (Not set / Checking / Savings / Credit card) with
an optional "may go below zero by" amount, and the low-balance check uses the kind's rule.

**Architecture:** A kind catalogue in `internal/model` (key, balance rule, whether it takes
a limit, region, program, enabled). Two new `accounts` columns (`kind`, `negative_limit`)
written by their own UPDATE so an unrelated account save can never overwrite them; the old
int `type` is retired to a constant `0`. The account feature validates and stores kind +
limit; the notification feature receives them through `WatchedAccount` and
`notification.Project` applies the rule. The SPA reads the enabled kinds from the runtime
config and edits them in `AccountDialog`.

**Tech Stack:** Go (sqlc, SQLite + PostgreSQL), React 19 + TypeScript (vitest).

**Spec:** `docs/superpowers/specs/2026-12-07-account-kinds-design.md`. Related:
`docs/superpowers/specs/2026-12-04-low-balance-notifications-design.md`.

## Global Constraints

- Kind keys (stable, never renamed): `none`, `checking`, `savings`, `credit_card`. Order in
  the catalogue and picker: `none`, `checking`, `savings`, `credit_card`.
- Every existing and new account starts as `none`. Nothing sets a kind automatically (CSV
  import, MCP without `kind`, onboarding, bank imports all leave `none`).
- Rules: `none` and `checking` = floor at `-limit`, 0 when unset (`none` never takes a
  limit); `credit_card` = floor at `-limit`, never warns when no limit is set; `savings` =
  never below 0. A limit counts only for a kind that takes one. No opening-negative skip.
- `needed` = `floor - running` where `floor` = `-limit` (limit-taking kind with a limit) or
  0. Uncovered when `running < floor` (equal is covered).
- Wire: `type` stays in every account result and is always `0`. New fields `kind` (string)
  and `negativeLimit` (normalized decimal string or `null`) are additive and always present.
  A pending-invitation placeholder in `get-account-list` carries the real `kind` and
  `negativeLimit: null` (like its balance "0").
- Requests: `kind` absent on create = `none`; absent on update = unchanged.
  `negativeLimit` absent = unchanged (update) / none (create); `null` = clear. Switching to a
  kind without a limit clears the stored limit. Any client-sent `type` is ignored.
- Kind validity: a kind being SET (create, or update to a different kind) must be enabled;
  a stored kind keeps its rule from the full catalogue even if no longer enabled, and an
  update that leaves it unchanged is accepted.
- Limit validity: decimal, `>= 0`, at most 8 decimal places, below 10^11 (fits
  NUMERIC(19, 8)); `0` is stored and differs from `null`.
- Who may set kind/limit: whoever may update the account today (`requireOwnerAdmin`).
- Changing kind/limit never bumps `transactions_revision`.
- New migration version `20261208000000` (both engines): `kind` TEXT NOT NULL DEFAULT
  'none', `negative_limit` NUMERIC(19, 8) NULL, `UPDATE accounts SET type = 0`. The
  `migration:zero-deleted-accounts` command moves to `20261208000001` (it reads accounts
  through the changed queries), leaving `SELECT 1;` at `20261101000000` on both engines.
- SQL files ASCII-only; regenerate sqlc after query edits (`sqlc generate`, config
  `internal/infra/storage/sqlc/sqlc.yaml`). `negative_limit` maps to `*string` through the
  existing nullable NUMERIC(19,8) override, like `amount_recipient`; it shares the SQLite
  precision behaviour of every money column (accepted, not changed here).
- MCP input names follow the MCP convention (snake_case like `currency_id`): `kind`,
  `negative_limit`. `list_accounts` returns the REST shape (`negativeLimit`).
- i18n: every key in all 11 catalogues (`de en es fr it nl pl pt ru uk zh`), `en` the
  reference; respect each catalogue's register (de Sie, nl u, fr vous, pt European).
- Comments: only non-obvious why; no section dividers.
- Go toolchain: `/usr/local/go/bin/go` with `GOTOOLCHAIN=go1.27.1` if `go` is not on PATH.
- Goldens only via `UPDATE_GOLDEN=1 go test ./internal/test/{apiparity,mcpparity}/`, then
  inspect the diff. OpenAPI docs via `make swagger`.
- Local verification is light (the touched packages, `make go-test`, one vitest file set,
  the typecheck); the full `make test` (engine compare, PostgreSQL, upgrade suite) runs in
  CI on the PR.

## Review Focus

- An old cached SPA or an overlapping rename must never undo another save's kind/limit:
  the account upsert does not write `kind`/`negative_limit`; only the dedicated UPDATE
  does, and only when the request changes them. Tests in Tasks 2 and 3.
- Limits `"0"`, `"1000.125"`, `"12.34"` round-trip; `"-5"`, `"abc"`, `true`, `"1e12"`,
  `"0.000000001"` are refused on `negativeLimit`. Task 3.
- A user-role member of a shared account cannot change the kind (same refusal as any
  other update by them); a pending invitee never sees the limit. Task 3.
- A `none` account negative before today with an upcoming payment now warns, needed =
  shortfall below zero (the accepted behaviour change). Task 5.
- The dialog: switching to Savings/Not set hides the limit and sends `negativeLimit: null`;
  a negative formula (`1-5`) is refused in the field; server field errors land on the
  field; a name-only save sends neither `kind` nor `negativeLimit`. Task 6.

---

### Task 1: Kind catalogue and Account entity

**Files:**
- Create: `internal/model/account_kind.go`, `internal/model/account_kind_test.go`
- Modify: `internal/model/account.go` (drop `AccountType`, `TypeCash`, `TypeCreditCard`,
  `Type` field; add `Kind`, `NegativeLimit`, `SetKind`; `NewAccount` sets `KindNone`),
  `internal/test/fixture/entities.go` (drop the `Type` field and its `a.Type == 0` default;
  the fixture writes literal 0 into `accounts.type` and gains `Kind string` (default
  `"none"`) and `NegativeLimit *string`), every caller that passes `Type:` to
  `fixture.Account` (e.g. `internal/account/repo/access_integration_test.go`,
  `internal/test/enginecompare/scenarios_test.go`; find them with
  `grep -rn 'fixture.Account{' internal`), every compile error from the removal
  (`internal/account/repo` hydrate, `internal/account/usecase.go`: `Type: 0`), and
  `internal/account/api/account_endpoints_test.go` (its `type: 2` assertion becomes 0
  here, since the wire value changes in this task). The fixture writes the new `kind` /
  `negative_limit` columns only from Task 2 on (they do not exist yet). Historical
  migration seeds and the CLI pre-membership tests that insert raw legacy rows into
  OLD schemas keep their old values; `internal/infra/storage/sqliteimport/import_test.go`
  inserts into a migrated database and switches to 0 in Task 2, as does the account
  insert in `TestMigrationZeroDeletedAccounts_CommandAndRunner`
  (`internal/cli/commands_test.go`, after `cliEnv` migrates).

**Interfaces:**
- Produces:
  ```go
  type AccountKind string
  const (
      KindNone       AccountKind = "none"
      KindChecking   AccountKind = "checking"
      KindSavings    AccountKind = "savings"
      KindCreditCard AccountKind = "credit_card"
  )
  type BalanceRule int
  const (
      RuleFloor       BalanceRule = iota + 1
      RuleNonNegative
  )
  type AccountKindInfo struct {
      Key               AccountKind
      Rule              BalanceRule
      TakesLimit        bool   // checking, credit_card
      WarnsWithoutLimit bool   // none, checking: true; credit_card: false; savings: true
      Region            string // "" for universal kinds
      Program           string // "" now; reserved for registered-account programs
      Enabled           bool   // universal kinds: true
  }
  func AccountKinds() []AccountKindInfo                    // enabled kinds, catalogue order
  func LookupAccountKind(k AccountKind) (AccountKindInfo, bool) // full catalogue, enabled or not
  func KindOrNone(k AccountKind) AccountKindInfo           // lookup, unknown -> none's info
  // Account gains: Kind AccountKind; NegativeLimit *vo.DecimalNumber
  func (a *Account) SetKind(kind AccountKind, limit *vo.DecimalNumber, now time.Time) (changed bool)
  ```
  `SetKind` stores `limit` only when the kind `TakesLimit` (else nil), compares decimals by
  value, bumps `UpdatedAt` and returns true only on a real change.

- [ ] **Step 1: Write failing tests** in `account_kind_test.go`:
  `TestAccountKindsOrder` (keys `[none checking savings credit_card]`),
  `TestLookupAccountKind` (none Floor/no limit/warns; checking Floor/limit/warns; savings
  NonNegative/no limit; credit_card Floor/limit/!warns; `"tfsa"` not found;
  `KindOrNone("tfsa").Key == KindNone`), `TestSetKindClearsLimitForKindWithoutLimit`
  (credit_card+2000 then savings → nil, changed true), `TestSetKindNoChange` (same kind,
  `2000` vs `2000.00` → changed false, UpdatedAt unchanged).
- [ ] **Step 2:** `go test ./internal/model/ -run 'AccountKind|SetKind'` → FAIL (undefined).
- [ ] **Step 3:** Implement; remove `AccountType`; fix compile errors (`go build ./... &&
  go vet ./... && go vet -tags enginecompare,upgrade ./internal/test/...`).
- [ ] **Step 4:** `go test ./internal/model/ ./internal/account/...` → PASS.
- [ ] **Step 5:** Commit `feat: Account kind catalogue`.

### Task 2: Storage (migration, sqlc, repo)

**Files:**
- Create: `internal/infra/storage/migrations/{sqlite,pgsql}/20261208000000.sql` and a
  `SELECT 1;` SQL file at `20261101000000` on both engines (the command's old version;
  the loader registers SQL files and commands separately, so NO SQL file at
  `20261208000001`).
- Modify: `internal/infra/storage/migrations/commands.go` (move
  `migration:zero-deleted-accounts` to `20261208000001`, comment updated) and its order
  test; `internal/infra/storage/sqlc/query/{sqlite,pgsql}/accounts.sql`: every SELECT of
  account columns adds `kind, negative_limit`; `UpsertAccount` inserts `type` as literal 0
  and `kind`, `negative_limit` from params, and its `ON CONFLICT DO UPDATE` does NOT touch
  `type`, `kind` or `negative_limit`; new `-- name: UpdateAccountKind :exec`
  `UPDATE accounts SET kind = ?, negative_limit = ?, updated_at = ? WHERE id = ?`;
  regenerated `gen/`; `internal/account/repo/{repo.go,sqlite.go,pgsql.go}` (`accountRow`
  gains `Kind string`, `NegativeLimit *string`; hydrate parses the limit to
  `*vo.DecimalNumber`; repository gains `SaveKind(ctx, a *model.Account) error` calling
  `UpdateAccountKind`); `internal/account/repository.go` interface;
  `internal/test/upgradetest/snapshot.go` (`intended` entry `before: "v1.9.0"`, path regexp
  for the account results' `.type` value, why "the int account type was retired; kind
  replaces it"); `internal/test/upgradetest/upgrade_test.go`: after the upgrade, query the
  upgraded database directly (both engines) for EVERY `accounts` row including deleted
  ones, asserting `type = 0`, `kind = 'none'`, `negative_limit IS NULL`, and that the
  seed's rows are among them. Before upgrading, when the source database's recorded
  migration versions lack `20261208000000`, the test sets one live seeded account's
  `type` to 1 directly in the old database (the old releases write only 2), keeping the
  deleted type-2 account. After upgrading, `get-account-list` items must carry the keys
  `type` (0), `kind` ("none") and `negativeLimit` (null) — asserted explicitly, since
  `compareSubset` ignores new keys; the fixture (`internal/test/fixture/entities.go`) now writes
  `kind` / `negative_limit`; `internal/infra/storage/sqliteimport/import_test.go` inserts
  `type` 0.
- Test: `internal/account/repo/kind_test.go` (via `dbtest.New(t)`), the migrations
  command-order test.

**Interfaces:**
- Consumes: Task 1 `Account.Kind`, `Account.NegativeLimit`, `KindNone`.
- Produces: `Repository.SaveKind(ctx context.Context, a *model.Account) error`; `Save`
  (upsert) persists kind/limit only on insert; `GetByID`, `ListAvailable`, `ListWatched`,
  `ListDeleted` return both fields.

- [ ] **Step 1: Write failing tests** in `kind_test.go`:
  - `TestAccountKindRoundTrip`: insert via `Save` with `KindCreditCard` + `1000.125`, read
    back by id and via `ListWatched` → equal; raw `SELECT type FROM accounts WHERE id = ?`
    (via `db.Rebind`) = 0.
  - `TestUpsertDoesNotOverwriteKind`: save credit_card+500, then `SaveKind` to checking+50,
    then `Save` a stale copy (credit_card+500, new name) → name updated, kind checking,
    limit 50.
  - `TestSaveKindClears`: `SaveKind` with savings/nil → NULL limit.
  - Migration command test: the order test lists `zero-deleted-accounts` at
  `20261208000001`. `dbtest.New` skips command bodies, so run the existing real-boot
  tests in `internal/cli/commands_test.go` (fresh install and pre-membership migrations)
  in Step 4.
- [ ] **Step 2:** run → FAIL.
- [ ] **Step 3:** Implement migrations, queries, `sqlc generate`, repo.
- [ ] **Step 4:** `go test ./internal/account/... ./internal/infra/storage/...
  ./internal/cli/...` → PASS (PostgreSQL and upgrade suites run in CI).
- [ ] **Step 5:** Commit `feat: Store account kind and limit`.

### Task 3: API (create/update validation, results, error codes, goldens)

**Files:**
- Create: `internal/model/optional_decimal.go` (+ `_test.go`),
  `internal/account/kind.go` (resolution helper), `internal/account/kind_test.go`,
  `internal/account/api/account_kind_test.go`.
- Modify: `internal/model/account_dto.go` (`AccountResult` adds `Kind string
  \`json:"kind"\``, `NegativeLimit *string \`json:"negativeLimit" swaggertype:"string"
  extensions:"x-nullable"\``; doc comment: `type` retired, always 0; `CreateAccountRequest`
  and `UpdateAccountRequest` add `Kind OptionalKind \`json:"kind" swaggertype:"string"\`` and `NegativeLimit
  OptionalDecimal \`json:"negativeLimit" swaggertype:"string" extensions:"x-nullable"\``,
  with swag comments: create — absent or null = no limit; update — absent = unchanged,
  null = clear; a decimal string or number, 0 is a stored limit, at most 8 decimals and
  below 10^11; `kind` absent = `none` on create, unchanged on update),
  `internal/account/{create.go,update.go,usecase.go}` (pending placeholder:
  `NegativeLimit: nil`), `internal/shared/errs/codes.go` (+ `AllCodes`), `locales/*.json`
  (`errors`), apiparity scenarios + goldens, mcpparity goldens (the `list_accounts` shape
  changes here), OpenAPI docs, `internal/account/api/account_endpoints_test.go` (the
  `type: 2` assertion becomes 0), existing onboarding and CSV-import tests (add an
  assertion that created accounts read `kind "none"`, `negativeLimit null`).

**Interfaces:**
- Consumes: Task 1 `LookupAccountKind`, `KindOrNone`, `SetKind`; Task 2 `SaveKind`.
- Produces:
  ```go
  // OptionalDecimal: Set=false when the key is absent; Set=true, Value=nil for null;
  // Value is the raw decimal text for a JSON string or number. Any other JSON type sets
  // Invalid=true (reported as account.limit_invalid on negativeLimit, not a decode error).
  type OptionalDecimal struct { Set bool; Value *string; Invalid bool }
  // OptionalKind: Set=false when absent; a JSON string fills Value; null or any other
  // JSON type sets Invalid=true (reported as account.kind_invalid on kind).
  type OptionalKind struct { Set bool; Value string; Invalid bool }
  func (o *OptionalDecimal) UnmarshalJSON(b []byte) error
  // internal/account/kind.go
  func resolveKind(stored *model.Account, reqKind model.OptionalKind, reqLimit model.OptionalDecimal) (model.AccountKind, *vo.DecimalNumber, error)
  ```
  `stored` is nil on create. Rules (errors are `errs` validation errors with the field key):
  1. `reqKind.Invalid` → `kind` / `account.kind_invalid`. kind = `reqKind.Value` if
     `Set`, else stored kind, else `none`. If kind differs from the
     stored one (or create) and is not an enabled catalogue kind → `kind` /
     `account.kind_invalid`.
  2. If `reqLimit.Invalid` or its value is not a decimal, negative, has more than 8
     decimals or is `>= 10^11` → `negativeLimit` / `account.limit_invalid`.
  3. limit = parsed `reqLimit.Value` if `Set`; else stored limit (update) / nil (create).
  4. If `reqLimit.Set` with a non-nil value and the kind does not take a limit →
     `negativeLimit` / `account.limit_not_allowed`. A stored limit carried by rule 3 is
     dropped silently by `SetKind`.
  Codes and `en` messages:
  - `account.kind_invalid`: "Choose an account type from the list."
  - `account.limit_not_allowed`: "This account type has no overdraft or credit limit."
  - `account.limit_invalid`: "Enter an amount of zero or more."

  Service wiring: create resolves before insert and the insert carries kind/limit. Update
  resolves after the existing `requireOwnerAdmin` + `GetByID`; when `SetKind` reports a
  change, call `SaveKind` (in the same tx; never via the upsert). After the writes, re-read
  the account (`GetByID`, same tx) and build the response from that row, so a rename that
  overlapped another save returns the committed kind/limit. Results:
  `Kind: string(acct.Kind)`, `NegativeLimit` normalized string or nil, `Type: 0`.

- [ ] **Step 1: Write failing tests.**
  Service level (`internal/account/kind_test.go`, table over `resolveKind`): every rule
  above with the code asserted, including `"0"` → 0 (not nil), `"12.34"`, `"1000.125"`,
  `"-5"`, `"abc"`, `"1e12"`, `"0.000000001"`, `Invalid` → limit_invalid; savings + `"10"` →
  limit_not_allowed; savings with no limit in request but a stored one → resolver returns
  the stored limit carried forward (no error), and after `SetKind` the account's limit is
  nil (assert both);
  `"tfsa"` → kind_invalid; a stored disabled kind kept unchanged → ok (construct the stored
  account with a kind absent from `AccountKinds()` by using an unknown key, e.g. `"ca_tfsa"`
  — `LookupAccountKind` fails, unchanged kind is accepted).
  `optional_decimal_test.go`: absent / `null` / `"12.5"` / `12.5` / `true` (Invalid);
  `OptionalKind`: absent / `"checking"` / `null` (Invalid) / `5` (Invalid). Endpoint:
  `kind: null` on update → `errors.kind` with the kind_invalid message.
  Endpoint level (`account_kind_test.go`, existing harness): create without kind → `kind
  "none"`, `negativeLimit null`, `type 0`; credit card + `"2000"`; old-client update body
  (no kind/limit) keeps both; `null` clears; switch to savings drops the limit; savings +
  `"10"` → HTTP 400, envelope `code` 400, `errors.negativeLimit` == ["This account type has
  no overdraft or credit limit."]; `negativeLimit: true` → `errors.negativeLimit` with the
  limit_invalid message; user-role member update refused as before; a pending invitee's
  list entry has `negativeLimit null` and, after accepting, the real limit; a kind-only
  edit leaves `transactionsRevision` unchanged; a kind + balance edit bumps it exactly once;
  the update response is built from the re-read row: a service test with a repository
  wrapper whose `Save` first calls the real `SaveKind` to set limit 1000 (simulating a
  commit that landed after the service read 500) → response and database both 1000; the
  test fails if the final re-read is removed.
- [ ] **Step 2:** run → FAIL.
- [ ] **Step 3:** Implement; codes in `AllCodes` and all 11 catalogues; apiparity scenarios
  for create/update with kind and limit; `UPDATE_GOLDEN=1 go test
  ./internal/test/apiparity/ ./internal/test/mcpparity/` and inspect the diff (additive
  `kind`/`negativeLimit`, `type` → 0, the new scenarios, nothing else); `make swagger` and
  check `negativeLimit` is a nullable string in request and result schemas.
- [ ] **Step 4:** `make go-test` → PASS.
- [ ] **Step 5:** Commit `feat: Set account kind and limit through the API`.

### Task 4: MCP

**Files:**
- Modify: `internal/account/mcp/mcp.go` (`createAccountInput` adds `Kind *string
  \`json:"kind,omitempty" jsonschema:"account type: none, checking, savings or
  credit_card; defaults to none"\`` and `NegativeLimit *string
  \`json:"negative_limit,omitempty" jsonschema:"overdraft (checking) or credit limit
  (credit_card) as a decimal string, e.g. 2000.00; only for those types"\``; a nil
  `NegativeLimit` is absent, a non-nil one (even `""`) is passed as set so validation
  refuses `""`; likewise a nil `Kind` is absent (→ `none`) and a non-nil `""` reaches
  validation (→ `kind_invalid`; MCP's schema decoding cannot carry an explicit null
  distinctly, so read `kind` presence from the raw `req.Params.Arguments` JSON into
  `model.OptionalKind`: explicit null → kind_invalid like REST), so
  refuses `""`; `createAccountResult` adds `Kind string \`json:"kind"\`` and
  `NegativeLimit *string \`json:"negative_limit"\`` (present, null when unset)),
  mcpparity scenario + golden, `internal/account/mcp/mcp_test.go`.

**Interfaces:**
- Consumes: Task 3 request fields and `resolveKind` behaviour.
- [ ] **Step 1: Write failing test** `TestCreateAccountToolKind`: kind `credit_card`, limit
  `"500"` → result `kind`, `negative_limit "500"`; kind `""` → tool error with the
  kind_invalid message and no account created; `kind: null` → the same error, no
  account created; no kind → `kind "none"`,
  `negative_limit null`; `"0"` → `"0"`; `""` → tool error with the limit_invalid message;
  savings + `"10"` → tool error with the limit_not_allowed message; `list_accounts` items
  carry `kind` and `negativeLimit`; `tools/list` schema shows both new inputs.
- [ ] **Step 2:** run → FAIL. **Step 3:** implement, `UPDATE_GOLDEN=1 go test
  ./internal/test/mcpparity/`, inspect diff. **Step 4:** `go test ./internal/account/...
  ./internal/test/mcpparity/` → PASS.
- [ ] **Step 5:** Commit `feat: Account kind in MCP`.

### Task 5: Low-balance rule

**Files:**
- Modify: `internal/notification/ports.go` (`WatchedAccount` adds `Kind model.AccountKind`,
  `NegativeLimit *vo.DecimalNumber`), `internal/server/glue_notification_facts.go` (fill
  them from the repo row), `internal/notification/projection.go` (`ProjectionInput` adds
  `Kind`, `NegativeLimit`; `Project` drops the opening-negative skip, applies the rule),
  `internal/notification/reconcile.go` (`readAccount(ctx, a WatchedAccount, view)` copies
  kind/limit into the input; `readInputs` passes `a`), `internal/notification/list.go`
  (passes its `WatchedAccount`), `internal/notification/projection_test.go`, fakes,
  `internal/notification/dispatch.go` (carry kind/limit on the dispatch snapshot; in
  `prepare`, BEFORE applying either result (still uncovered → send, or covered →
  resolve), re-read the watched account and compare its current `Kind` and
  `NegativeLimit` with the snapshot's; on a mismatch keep the warning active, send
  nothing, and leave it for the next dispatch, which projects afresh),
  `internal/notification/{list.go,message.go}` (the shown needed amount is rounded UP to
  the currency's fraction digits, so a 0.001 shortfall reads 0.01, never 0.00; the
  projection keeps the exact value),
  `docs/superpowers/specs/2026-12-04-low-balance-notifications-design.md` (step 4: replace
  the "tracked negative on purpose" sentences and never-warn examples with the kind rules
  and a pointer to the account-kinds spec).
- Test: `internal/notification/projection_test.go`, a server-level test next to
  `glue_notification_facts.go` (or the existing notification integration test) using the
  real adapter.

**Interfaces:**
- Consumes: Task 1 `KindOrNone`, `AccountKindInfo`; Task 2 `ListWatched` fields.
- `Project`:
  ```
  info := KindOrNone(in.Kind)
  limit := in.NegativeLimit; if !info.TakesLimit { limit = nil }
  if info.Rule == RuleFloor && limit == nil && !info.WarnsWithoutLimit { return nil }
  floor := 0; if limit != nil { floor = -limit }
  uncovered when e.Payment && running < floor; Needed = floor - running
  ```
- [ ] **Step 1: Write failing tests** in `projection_test.go`:
  - `TestNoneOpeningNegativeNowWarns`: opening `-50`, payment 20 → needed 70 (replaces the
    old "opening negative never warns" tests).
  - `TestNoneIgnoresStrayLimit`: kind none with limit 100, opening 0, payment 20 → needed 20.
  - `TestCreditCardWithinLimit` (−1800, limit 2000, payment 150 → none);
    `TestCreditCardExactlyAtLimit` (−1800, limit 2000, payment 200 → none);
    `TestCreditCardOverLimit` (payment 300 → needed 100);
    `TestCreditCardWithoutLimitNeverWarns` (−1200, payment 15 → none);
    `TestCreditCardZeroLimit` (opening 10, limit 0, payment 20 → needed 10).
  - `TestCheckingOverdraft`: opening 0, limit 100, payment 150 → needed 50; limit nil,
    payment 20 → needed 20.
  - `TestSavingsOpeningNegativeWarns`: opening −10, payment 5 → needed 15.
  - `TestUnknownKindBehavesAsNone`: kind `"ca_tfsa"`, opening −5, payment 5 → needed 10.
  - Existing acceptance tests pass with `Kind: KindNone`.
  - Display: a USD card at 0 with limit `9.999` and a `10.00` payment → Inbox item and
    Telegram text both show `0.01`.
  - Server-level, real adapter (extend `internal/server/glue_notification_facts_test.go`,
    which already drives delivery): a credit card with limit 2000 at −1800 and a 300
    recurring payment due tomorrow; two in-window reconciles at least 4 minutes apart
    promote the warning and queue its delivery; the Inbox shows needed 100. Two subtests
    from that state: (a) `SaveKind` raises the limit to 3000, then the Inbox hides it and
    `DispatchOnce` sends nothing; (b) `SaveKind` raises the limit to 3000, then
    `ReconcileUser` (no dispatch) moves the row from active to resolved.
  - Dispatch races (existing hook in `dispatch_test.go` between snapshot and claim):
    (a) the limit is cleared at the hook while the snapshot was uncovered → nothing sent,
    delivery pending; (b) the snapshot is covered (−150, limit 200) and the limit drops to
    100 at the hook → the warning is NOT resolved, and the next dispatch sends needed 50.
- [ ] **Step 2:** run → FAIL. **Step 3:** implement; update the low-balance spec.
  **Step 4:** `go test ./internal/notification/... ./internal/server/...` → PASS.
- [ ] **Step 5:** Commit `feat: Low balance follows the account kind`.

### Task 6: SPA (runtime config, dialog, i18n, analytics, docs)

**Files:**
- Modify: `internal/web/router/router.go` (override `ACCOUNT_KINDS`: array of
  `{"key": string, "limit": bool}` from `model.AccountKinds()` in order) + its test,
  `web/public/econumo-config.js` (the four entries, for `pnpm dev`), `web/src/lib/config.ts`
  (`ACCOUNT_KINDS?: {key: string; limit: boolean}[]`; `getAccountKinds()` falls back to the
  four universal kinds when absent), `web/src/api/dto/account.ts` (`AccountType` const
  removed; `type: number` with `/** @deprecated always 0 */`; `kind?: string`;
  `negativeLimit?: string | null` — optional because an older backend omits them),
  `web/src/api/account.ts` (`CreateAccountForm` / `UpdateAccountForm` gain optional
  `kind?: string` and `negativeLimit?: string | null`),
  `web/src/features/accounts/{AccountDialog.tsx,queries.ts}`,
  `web/src/features/accounts/AccountDialog.test.tsx`, `web/src/lib/metrics.ts`
  (`ACCOUNT_KIND_SET: 'appAccountKindSet'`), `locales/*.json`,
  `internal/test/i18ntest/` (a test that every `model.AccountKinds()` key has
  `accounts.kind.<key>` in every catalogue, since the SPA builds those keys dynamically),
  `docs/regression-test-plan.md` (replace the item at the "never warns, even" line with the
  per-kind behaviour; add the dialog items), `CLAUDE.md` (one line under Low balance: rules
  per kind, `type` retired), every TS error from the DTO change (mocks/msw fixtures using
  `type: 1|2` become `type: 0, kind: 'none', negativeLimit: null`).

**Interfaces:**
- Consumes: Task 3 wire fields; runtime `ACCOUNT_KINDS`.
- i18n keys (`en`): `accounts.form.kind.label` "Type"; `accounts.kind.none` "Not set",
  `accounts.kind.checking` "Checking", `accounts.kind.savings` "Savings",
  `accounts.kind.credit_card` "Credit card"; `accounts.form.limit.overdraft` "Overdraft",
  `accounts.form.limit.credit_limit` "Credit limit", `accounts.form.limit.placeholder`
  "Optional", `accounts.form.limit.credit_hint` "Without a credit limit, low balance
  warnings are off for this card.", `accounts.form.limit.overdraft_hint` "Warnings start
  below minus this amount.", `accounts.form.limit.negative` "Enter an amount of zero or
  more."
- Dialog behaviour:
  - The Type select and limit field render only when the backend supports kinds: on edit,
    the loaded account carries `kind`; on create, at least one account in the list carries
    `kind`, or the list is empty and the API host is the page's own origin (reuse the
    origin check `mcpUrl()` uses in `config.ts`). Otherwise the dialog works as today.
  - Select (the project's existing select component used in other dialogs) after
    Currency; options = `getAccountKinds()` labelled `accounts.kind.<key>`; a current kind
    not in the list is shown as the selected value labelled by its key, and its limit field
    shows when the account has a non-null `negativeLimit`.
  - Limit field (kinds with `limit`): a plain decimal `Input` (`inputMode="decimal"`, no
    calculator) with the selected currency's code as the unit, label
    overdraft/credit_limit, hint beneath; empty allowed. Extract the grouping step of
    `plainAmount` (`web/src/features/debts/useDebtForm.ts`) into
    `canonicalAmountText(raw: string): string | null` in `web/src/lib/` (separators
    resolved, NOT normalized: `2,000` → `2000`, `2,000.00` → `2000.00`, `1,5` → `1.5`);
    `plainAmount` keeps its behaviour by calling it then normalizing. The dialog validates
    the canonical text itself — it must match `^\d+(\.\d{1,8})?$` and be below 10^11 —
    and posts that text unnormalized, else `accounts.form.limit.negative` ("Enter an amount of zero or more.")
    on the field. Blank → `null`, `0` → `"0"`.
  - Save sends `kind` only when it differs from the loaded value (create: when not
    `none`) and `negativeLimit` only when it changed: presence first (null vs a value,
    so `null` ↔ `"0"` is a change), then numeric equality when both are present; or when
    the kind change cleared it (`null`). A name-only edit sends neither. (The dialog
    keeps sending its balance as today; that pre-existing behaviour is out of scope.)
  - Server field errors `kind` / `negativeLimit` from the envelope are shown on the
    matching control (extend the dialog's existing `useFormErrors` handling).
  - `submit()` returns early when offline (the form's Enter path, not just the button).
  - After a successful save whose sent body included `kind` or `negativeLimit`, and whose
    response matches each submitted field (kind by string; a non-null limit numerically,
    so `2000.00` sent / `2000` returned matches; `null` by presence), fire
    `trackEvent(METRICS.ACCOUNT_KIND_SET, { kind: <returned kind> })` once.

- [ ] **Step 1: Write failing tests** in `AccountDialog.test.tsx`:
  - limit field hidden for Not set and Savings; "Credit limit" + hint for Credit card;
    "Overdraft" for Checking; currency code shown as the unit;
  - create credit card with `2000` posts `kind: 'credit_card'`, `negativeLimit: '2000'`;
  - edit card to Savings posts `kind: 'savings'`, `negativeLimit: null`; reopening shows no
    limit field;
  - rename only posts neither `kind` nor `negativeLimit`; `2000` → `2000.00` posts no
    `negativeLimit` and fires no event;
  - `-5` and `1-5` show the limit error and post nothing; `1000.125` posts `'1000.125'`;
    `0.00000001` and `99999999999.12345678` post exactly as typed; `1,5` posts `'1.5'`,
    `2,000` posts `'2000'`, `2,000.00` posts `'2000.00'`; `0.000000009` (9 decimals)
    shows the error and posts nothing; the debt form's existing tests still pass;
  - on a credit card, limit empty → `0` posts `'0'` and `0` → empty posts `null`, each
    firing one event;
  - a 400 with `errors.negativeLimit` shows that message under the limit field;
  - Enter while offline posts nothing, also after going back online;
  - one `appAccountKindSet {kind}` on a successful limit-only edit (`500` → `2000.00`,
    server returns `'2000'`); none on a failed save;
  - an account without `kind` (older backend) shows no Type select;
  - router test: `ACCOUNT_KINDS` lists the four keys in order, `limit` true only for
    checking and credit_card; i18ntest kind-label test.
- [ ] **Step 2:** `pnpm --dir web exec vitest run src/features/accounts/AccountDialog.test.tsx` → FAIL.
- [ ] **Step 3:** Implement; all 11 locale catalogues; regression plan; CLAUDE.md line.
- [ ] **Step 4:** `pnpm --dir web exec vitest run src/features/accounts src/lib`,
  `pnpm --dir web build` (runs the app typecheck), `pnpm --dir web lint`,
  `go test ./internal/web/... ./internal/test/i18ntest/` → PASS.
- [ ] **Step 5:** Commit `feat: Account type and limit in the account dialog`.

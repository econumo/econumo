# Account Kinds Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Accounts get a user-chosen kind (Not set / Checking / Savings / Credit card) with
an optional "may go below zero by" amount, and the low-balance check uses the kind's rule.

**Architecture:** A kind catalogue in `internal/model` (key, balance rule, whether it takes
a limit, region, program). Two new `accounts` columns (`kind`, `negative_limit`); the old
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
- Rules: `none` and `checking` = floor at `-limit`, limit 0 when unset (`none` never takes a
  limit); `credit_card` = floor at `-limit`, never warns when no limit is set; `savings` =
  never below 0. No opening-negative skip for any kind.
- `needed` = `-(running + limit)` for a floor kind with a limit, `-running` otherwise.
- Wire: `type` stays in every account result and is always `0`. New fields `kind` (string)
  and `negativeLimit` (normalized decimal string or `null`) are additive.
- Requests: `kind` absent on create = `none`; absent on update = unchanged.
  `negativeLimit` absent on update = unchanged; `null` = clear. Switching to a kind without
  a limit clears the stored limit. Any client-sent `type` is ignored.
- Who may set kind/limit: whoever may update the account today (`requireOwnerAdmin`).
- Changing kind/limit never bumps `transactions_revision`.
- New migration version `20261208000000` (both engines); column `negative_limit`
  NUMERIC(19, 8) NULL, `kind` TEXT NOT NULL DEFAULT 'none'; `UPDATE accounts SET type = 0`.
- SQL files ASCII-only; regenerate sqlc after query edits (`sqlc generate`, config
  `internal/infra/storage/sqlc/sqlc.yaml`).
- i18n: every key in all 11 catalogues (`de en es fr it nl pl pt ru uk zh`), `en` the
  reference; respect each catalogue's register (de Sie, nl u, fr vous, pt European).
- Comments: only non-obvious why; no section dividers.
- Go toolchain: `/usr/local/go/bin/go` with `GOTOOLCHAIN=go1.27.1` if `go` is not on PATH.
- Goldens only via `UPDATE_GOLDEN=1 go test ./internal/test/{apiparity,mcpparity}/`, then
  inspect the diff. OpenAPI docs via `make swagger`.

## Review Focus

- An old cached SPA (no `kind`/`negativeLimit` in its update body) renaming a credit card
  must keep the card's kind and limit. Test in Task 3.
- A limit sent with three-plus decimals (e.g. `1000.125` for a 3-decimal currency) or as
  `"0"` round-trips exactly; `"-5"`, `"abc"` are refused on `negativeLimit`. Test in Task 3.
- An account shared with a user-role member: that member cannot change the kind (same
  error as any other update by them). Test in Task 3.
- A `none` account already negative before today with an upcoming payment now warns, with
  needed = shortfall below zero (the accepted behaviour change). Test in Task 5.
- The dialog's limit field disappears when switching to Savings/Not set and the save sends
  `negativeLimit: null`; reopening shows no stale limit. Test in Task 6.

---

### Task 1: Kind catalogue and Account entity

**Files:**
- Create: `internal/model/account_kind.go`, `internal/model/account_kind_test.go`
- Modify: `internal/model/account.go` (drop `AccountType`, `TypeCash`, `TypeCreditCard`,
  `Type` field; add `Kind`, `NegativeLimit`, `SetKind`), `internal/test/fixture/entities.go`
  (the `a.Type == 0` default goes; default `Kind` to `KindNone`), every compile error the
  removal surfaces (repo `hydrateAccount`, `usecase.go` result building: set `Type: 0`).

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
      RuleFloor       BalanceRule = iota + 1 // may go below zero by the limit
      RuleNonNegative                         // never below zero
  )
  type AccountKindInfo struct {
      Key               AccountKind
      Rule              BalanceRule
      TakesLimit        bool   // checking, credit_card
      WarnsWithoutLimit bool   // none, checking: true; credit_card: false
      Region            string // "" for universal kinds
      Program           string // "" now; reserved for registered-account programs
  }
  func AccountKinds() []AccountKindInfo               // ordered, enabled kinds
  func LookupAccountKind(k AccountKind) (AccountKindInfo, bool)
  // Account gains: Kind AccountKind; NegativeLimit *vo.DecimalNumber
  func (a *Account) SetKind(kind AccountKind, limit *vo.DecimalNumber, now time.Time)
  // NewAccount sets Kind = KindNone.
  ```
  `SetKind` stores `limit` only when the kind `TakesLimit` (otherwise nil), bumps
  `UpdatedAt` only on a real change (compare decimals by value). Validation lives in the
  service (Task 3), not here.

- [ ] **Step 1: Write failing tests** in `account_kind_test.go`:
  `TestAccountKindsOrder` (keys equal `[none checking savings credit_card]`),
  `TestLookupAccountKind` (each key found with: none Floor/no limit/warns; checking
  Floor/limit/warns; savings NonNegative/no limit; credit_card Floor/limit/!warns; `"tfsa"`
  not found), `TestSetKindClearsLimitForKindWithoutLimit` (credit_card+2000 then savings →
  `NegativeLimit == nil`), `TestSetKindNoChangeKeepsUpdatedAt` (same kind, limit `2000` vs
  `2000.00` → UpdatedAt unchanged).
- [ ] **Step 2:** `go test ./internal/model/ -run 'AccountKind|SetKind'` → FAIL (undefined).
- [ ] **Step 3:** Implement; remove `AccountType` and fix compile errors across the repo
  (`go build ./... && go vet ./...`).
- [ ] **Step 4:** `go test ./internal/model/ ./internal/account/...` → PASS.
- [ ] **Step 5:** Commit `feat: Account kind catalogue`.

### Task 2: Storage (migration, sqlc, repo)

**Files:**
- Create: `internal/infra/storage/migrations/sqlite/20261208000000.sql`,
  `internal/infra/storage/migrations/pgsql/20261208000000.sql`
- Modify: `internal/infra/storage/sqlc/query/{sqlite,pgsql}/accounts.sql` (every SELECT of
  accounts columns adds `kind, negative_limit`; `UpsertAccount` writes `type` as literal 0
  and sets `kind`, `negative_limit` on insert and conflict), regenerated `gen/`, 
  `internal/account/repo/{repo.go,sqlite.go,pgsql.go}` (`accountRow` gains the two fields;
  hydrate/save map them; read `negative_limit` the way `internal/transaction/repo` reads
  `transactions.amount` on each engine, as a normalized decimal string),
  `internal/test/upgradetest/snapshot.go` (`intended` entry, `before` `"v1.9.0"`, path
  regexp matching `get-account-list $.items[...].type` and any other account-result `type`
  the snapshot reads, why "the int account type was retired; kind replaces it").
- Test: `internal/account/repo/*_test.go` (via `dbtest.New(t)`).

**Interfaces:**
- Consumes: Task 1 `Account.Kind`, `Account.NegativeLimit`.
- Produces: repository `Save`/`GetByID`/`ListAvailable`/`ListWatched` round-trip both fields.

- [ ] **Step 1: Write failing test** `TestAccountKindRoundTrip`: save an account with
  `KindCreditCard` + limit `1000.125`, read back by id and via `ListWatched` → kind equal,
  limit `"1000.125"`; save with `KindNone`/nil → nil; raw `SELECT type FROM accounts` (with
  `db.Rebind`) = 0 for the saved row. Also `TestMigrationSetsTypeZero` if the repo has a
  migration test pattern; otherwise covered by upgradetest.
- [ ] **Step 2:** run → FAIL.
- [ ] **Step 3:** Write migrations (SQLite: `ALTER TABLE accounts ADD COLUMN kind TEXT NOT
  NULL DEFAULT 'none'`, `ADD COLUMN negative_limit NUMERIC(19, 8) DEFAULT NULL`,
  `UPDATE accounts SET type = 0`; PostgreSQL the same in its dialect), edit queries,
  `sqlc generate`, update repo.
- [ ] **Step 4:** `go test ./internal/account/... ./internal/infra/storage/...` and
  `DBTEST_ENGINE=pgsql` equivalent via `make test-repo-pgsql` if PostgreSQL is available
  (otherwise leave to CI) → PASS.
- [ ] **Step 5:** Commit `feat: Store account kind and limit`.

### Task 3: API (create/update validation, results, error codes)

**Files:**
- Modify: `internal/model/account_dto.go` (`AccountResult` adds
  `Kind string \`json:"kind"\``, `NegativeLimit *string \`json:"negativeLimit"\``; doc
  comment says `type` is retired, always 0; `CreateAccountRequest` adds
  `Kind *string \`json:"kind"\``, `NegativeLimit OptionalDecimal \`json:"negativeLimit"\``;
  same two on `UpdateAccountRequest`), `internal/account/{create.go,update.go,usecase.go}`,
  `internal/shared/errs/codes.go` (+ `AllCodes`), `locales/*.json` (`errors` namespace),
  goldens + `apiparity` scenarios for create/update with kind, OpenAPI docs.
- Create: `internal/model/optional_decimal.go` (+ test).
- Test: `internal/account/api/account_kind_test.go`.

**Interfaces:**
- Consumes: Task 1 `LookupAccountKind`, `SetKind`; Task 2 storage.
- Produces:
  ```go
  // OptionalDecimal distinguishes an absent JSON key (Set=false) from null (Set=true, Value=nil).
  type OptionalDecimal struct { Set bool; Value *string }
  func (o *OptionalDecimal) UnmarshalJSON(b []byte) error
  ```
  Codes and `en` messages (field key in parentheses):
  - `account.kind_invalid` (`kind`): "Choose an account type from the list."
  - `account.limit_not_allowed` (`negativeLimit`): "This account type has no overdraft or credit limit."
  - `account.limit_invalid` (`negativeLimit`): "Enter an amount of zero or more."

  Resolution in the service (both create and update, inside the existing tx after the
  access check): kind = request kind, else (create) `none` / (update) stored kind; unknown
  key → `kind_invalid`. Limit = request value if `Set`, else (update, kind unchanged or
  still `TakesLimit`) stored limit, else nil. A non-nil limit on a kind without
  `TakesLimit` → `limit_not_allowed` — EXCEPT when `Set` is false (the stored limit is
  silently dropped by `SetKind`). Unparsable or negative → `limit_invalid`. Then
  `acct.SetKind(kind, limit, now)`. Result: `Kind: string(acct.Kind)`,
  `NegativeLimit` = normalized `vo.Decimal` string or nil, `Type: 0`.

- [ ] **Step 1: Write failing tests** (endpoint level, `authstub` harness used by
  `account_endpoints_test.go`):
  - `TestCreateAccountDefaultsToNone`: create without kind → result `kind "none"`,
    `negativeLimit null`, `type 0`.
  - `TestCreateCreditCardWithLimit`: kind `credit_card`, limit `"2000"` → `"2000"`.
  - `TestUpdateWithoutKindKeepsKindAndLimit` (old client body: no `kind`, no
    `negativeLimit`) → kind/limit unchanged after rename.
  - `TestUpdateNullLimitClears` → `negativeLimit null`, kind unchanged.
  - `TestSwitchToSavingsDropsLimit` (body `kind: savings`, no `negativeLimit`) → limit null.
  - `TestLimitOnSavingsRefused` (`kind: savings`, `negativeLimit: "10"`) → 400, field
    `negativeLimit`, code `account.limit_not_allowed`.
  - `TestLimitValidation`: `"-5"`, `"abc"` → `account.limit_invalid`; `"0"` stored as `"0"`;
    `"1000.125"` exact.
  - `TestUnknownKindRefused`: `"tfsa"` → `account.kind_invalid`.
  - `TestUserRoleMemberCannotChangeKind`: shared user-role member update → same refusal
    as an ordinary update by them.
  - `TestKindChangeDoesNotBumpRevision`: `transactionsRevision` unchanged.
  - `optional_decimal_test.go`: absent / null / `"12.5"` / `12.5` (number) cases.
- [ ] **Step 2:** run → FAIL.
- [ ] **Step 3:** Implement; add codes to `AllCodes` and all 11 catalogues; add apiparity
  scenarios; `UPDATE_GOLDEN=1 go test ./internal/test/apiparity/` and inspect the diff
  (only additive `kind`/`negativeLimit`, `type` → 0, new scenarios); `make swagger`.
- [ ] **Step 4:** `make go-test` → PASS (includes i18ntest, apiparity, OpenAPI freshness,
  coverage gate).
- [ ] **Step 5:** Commit `feat: Set account kind and limit through the API`.

### Task 4: MCP

**Files:**
- Modify: `internal/account/mcp/mcp.go` (`createAccountInput` adds
  `Kind string \`json:"kind,omitempty" jsonschema:"account type: none, checking, savings or credit_card; defaults to none"\``
  and `NegativeLimit string \`json:"negative_limit,omitempty" jsonschema:"overdraft (checking) or credit limit (credit_card) as a decimal string; only for those types"\``;
  `createAccountResult` adds `kind`, `negative_limit` (omitempty)), mcpparity scenario +
  golden, `internal/account/mcp/mcp_test.go`.

**Interfaces:**
- Consumes: Task 3 request fields (empty MCP string → absent).
- [ ] **Step 1: Write failing test** `TestCreateAccountToolKind`: kind `credit_card`, limit
  `"500"` → result kind and limit; `list_accounts` item carries `kind`, `negativeLimit`;
  kind `savings` + limit → tool error with the `limit_not_allowed` message.
- [ ] **Step 2:** run → FAIL. **Step 3:** implement, `UPDATE_GOLDEN=1 go test
  ./internal/test/mcpparity/`, inspect diff. **Step 4:** `go test ./internal/account/...
  ./internal/test/mcpparity/` → PASS.
- [ ] **Step 5:** Commit `feat: Account kind in MCP`.

### Task 5: Low-balance rule

**Files:**
- Modify: `internal/notification/ports.go` (`WatchedAccount` adds `Kind model.AccountKind`,
  `NegativeLimit *vo.DecimalNumber`), `internal/server/glue_notification_facts.go` (fill
  them), `internal/notification/projection.go` (`ProjectionInput` adds `Kind`,
  `NegativeLimit`; `Project` drops the opening-negative skip and applies the rule),
  `internal/notification/reconcile.go` (`readAccount(ctx, a WatchedAccount, view)` copies
  kind/limit into the input), `internal/notification/list.go` (pass the `WatchedAccount`),
  `internal/notification/projection_test.go`, fakes in `fakes_test.go`,
  `docs/superpowers/specs/2026-12-04-low-balance-notifications-design.md` (step 4: replace
  the "tracked negative on purpose" sentences and the never-warn examples with the kind
  rules and a pointer to the account-kinds spec).

**Interfaces:**
- Consumes: Task 1 `LookupAccountKind`, `AccountKindInfo`; Task 2 `ListWatched` fields.
- `Project` algorithm (unknown kind = treat as `none`):
  ```
  info := lookup(in.Kind)
  if info.Rule == RuleFloor && in.NegativeLimit == nil && !info.WarnsWithoutLimit { return nil }
  floor := 0; if RuleFloor && limit != nil { floor = -limit }
  uncovered when e.Payment && running < floor; Needed = floor - running
  ```
- [ ] **Step 1: Write failing tests** in `projection_test.go`:
  - `TestNoneOpeningNegativeNowWarns`: opening `-50`, payment 20 → uncovered, needed 70.
  - `TestCreditCardWithinLimit`: opening `-1800`, limit 2000, payment 150 → none.
  - `TestCreditCardOverLimit`: opening `-1800`, limit 2000, payment 300 → needed 100.
  - `TestCreditCardWithoutLimitNeverWarns`: opening `-1200`, payment 15 → none.
  - `TestCheckingOverdraft`: opening 0, limit 100, payment 150 → needed 50; limit nil,
    payment 20 → needed 20.
  - `TestSavingsOpeningNegativeWarns`: opening `-10`, payment 5 → needed 15.
  - Existing acceptance tests (opening 60, 70 then 20; opening 50 / rent 500; opening 0 /
    20) keep passing with `Kind: KindNone`; the existing "opening negative never warns"
    tests are rewritten to the new expectation (`TestNoneOpeningNegativeNowWarns`
    replaces them).
  - Reconcile-level test: a watched credit card with limit reaches `Project` with the
    limit (fake `AccountFacts` returns it).
- [ ] **Step 2:** run → FAIL. **Step 3:** implement; update the low-balance spec.
  **Step 4:** `go test ./internal/notification/... ./internal/server/...` → PASS.
- [ ] **Step 5:** Commit `feat: Low balance follows the account kind`.

### Task 6: SPA (runtime config, dialog, i18n, analytics, docs)

**Files:**
- Modify: `internal/web/router/router.go` (override `ACCOUNT_KINDS`: array of
  `{"key": string, "limit": bool}` from `model.AccountKinds()` in order) + its test,
  `web/public/econumo-config.js` (same four entries for `pnpm dev`), `web/src/lib/config.ts`
  (`ACCOUNT_KINDS?: {key: string; limit: boolean}[]`; `getAccountKinds()` falling back to
  the four universal kinds when absent), `web/src/api/dto/account.ts` (`AccountType` const
  removed; `type: number` with a `/** @deprecated always 0 */`; `kind: string`;
  `negativeLimit: string | null`; create/update request types gain optional `kind`,
  `negativeLimit?: string | null`), `web/src/features/accounts/{AccountDialog.tsx,queries.ts}`,
  `web/src/features/accounts/AccountDialog.test.tsx`, `web/src/lib/metrics.ts`
  (`ACCOUNT_KIND_SET: 'appAccountKindSet'`), `locales/*.json`,
  `docs/regression-test-plan.md`, `CLAUDE.md` (one Domain line under Low balance: rules per
  kind and that `type` is retired), any other TS compile error from the DTO change
  (fixtures, msw handlers).

**Interfaces:**
- Consumes: Task 3 wire fields; runtime `ACCOUNT_KINDS`.
- i18n keys (`en`): `accounts.form.kind.label` "Type";
  `accounts.kind.none` "Not set", `accounts.kind.checking` "Checking",
  `accounts.kind.savings` "Savings", `accounts.kind.credit_card` "Credit card";
  `accounts.form.limit.overdraft` "Overdraft", `accounts.form.limit.credit_limit`
  "Credit limit", `accounts.form.limit.placeholder` "Optional",
  `accounts.form.limit.credit_hint` "Without a credit limit, low balance warnings are off
  for this card.", `accounts.form.limit.overdraft_hint` "Warnings start below minus this
  amount."
- Dialog: a select (the project's existing select/picker component used elsewhere in
  dialogs) after Currency, options from `getAccountKinds()` labelled
  `accounts.kind.<key>`; when the account's current kind is not in the list, it is shown as
  the current value (label falls back to the key). When the chosen kind has `limit`, an
  amount field (same `CalculatorInput` + formula validation as balance, empty allowed)
  labelled overdraft/credit_limit by kind with the hint beneath. Save sends `kind` and
  `negativeLimit` (evaluated amount string, or `null` when empty or the kind has no limit).
  Disabled offline like the other fields. `trackEvent(METRICS.ACCOUNT_KIND_SET, { kind })`
  after a successful save that changed kind or limit (create counts when kind ≠ `none`).

- [ ] **Step 1: Write failing tests** in `AccountDialog.test.tsx`:
  - limit field hidden for Not set and Savings, shown with "Credit limit" + hint for Credit
    card and "Overdraft" for Checking;
  - creating a credit card with limit `2000` posts `kind: 'credit_card'`,
    `negativeLimit: '2000'`;
  - editing a card to Savings posts `negativeLimit: null`; reopening shows no limit field;
  - an empty limit posts `null`;
  - `appAccountKindSet` fired on a kind change, not on a rename;
  - router test: `ACCOUNT_KINDS` lists the four keys in order with `limit` true for
    checking and credit_card only.
- [ ] **Step 2:** `pnpm --dir web vitest run src/features/accounts/AccountDialog.test.tsx` → FAIL.
- [ ] **Step 3:** Implement; all 11 locale catalogues; regression plan items (account
  dialog Type + limit 📱; low balance per kind: card within/over limit, card without limit,
  Not set negative account warns); CLAUDE.md line.
- [ ] **Step 4:** `pnpm --dir web vitest run src/features/accounts src/lib` (incl.
  metrics/offline coverage), `pnpm --dir web exec tsc --noEmit` (or the repo's typecheck
  script), `pnpm --dir web lint`, `go test ./internal/web/... ./internal/test/i18ntest/` →
  PASS.
- [ ] **Step 5:** Commit `feat: Account type and limit in the account dialog`.

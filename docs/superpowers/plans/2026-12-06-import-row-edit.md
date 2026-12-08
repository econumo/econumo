# Edit a Row on Check Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Clicking a row on the import wizard's Check step opens the standard transaction dialog in a draft mode; every field (expense/income, account, date, amount, description, category, payee, tag, labels) is editable, Save puts the values on that row only, and Check and the upload use them.

**Architecture:** `TransactionForm` (inside `web/src/features/transactions/TransactionDialog.tsx`) gains a `draft` mode that returns values instead of saving and lists proposed new names. The wizard stores a per-row `edit` in `RowFix`, applied last in `prepareRows`; the upload sends the account as a new `accountId` id column on `import-transaction-list`.

**Tech Stack:** Go (`internal/transaction`), React 19 + TypeScript (vitest).

**Spec:** `docs/superpowers/specs/2026-12-06-import-row-edit-design.md`

Execution notes: tasks run sequentially. Go: `/usr/local/go/bin/go`, `GOTOOLCHAIN=go1.27.1`. Write code with Write/Edit (the Bash tool empties `${...}` in heredocs). Targeted tests only; CI runs the rest. Stacked on `feature/import-ai-classify` (#557).

## Global Constraints

- The draft dialog writes nothing to the server (no create/update, no inline create request, no live-dialog toast or metric).
- Types offered in draft: expense and income only.
- Account picker in draft: accounts the user can write to (`writableAccounts`), any of them.
- An edit applies to its row only; it wins over file, rules and AI; edited fields are never re-classified.
- Proposed new categories/payees are listed with a "New" mark; inline "new" in draft adds a proposed name only when `canCreate` (else inline create hidden).
- Upload: existing entities as id columns (`categoryId`, `payeeId`, `tagId`, `labelIds`), new names as name columns only with `canCreate`, account as `accountId` id column; server revalidates `accountId` (writable by the caller, not deleted) and FAILS the row with the existing account error when invalid (never falls back to another account).
- The live dialog's behaviour and existing tests are unchanged.
- Metric `appTransactionImportRowEdit` (no props) when a draft save changes a row. i18n in all 11 catalogues; regression plan; goldens via `UPDATE_GOLDEN=1`; `make swagger`.

## Review Focus

- An edited row whose account becomes unwritable before import: the row fails visibly, never lands elsewhere. → Task 1 `TestImport_AccountIdColumnInvalidFailsRow`.
- An edited category of the other type after changing expense→income: cleared/re-picked, never written across types. → Task 2 `draft type switch clears a category of the other type`.
- Classification re-runs after an edit elsewhere: the edited row's fields stay as edited. → Task 3 `edited fields survive a re-classification`.
- Undo edit restores the classified values exactly. → Task 3 `undo edit restores the row`.
- A proposed new name typed in the dialog without the right to create: not offered. → Task 2 `inline create hidden without canCreate`.

## Revisions after the Codex review (binding; override anything above that conflicts)

R1. Account in the draft: options are "Keep this row's account" (default; covers new-account and account-from-column rows) plus every writable existing account. Only a row the user redirected gets a non-blank `accountId` cell; every other row's cell stays blank so its existing destination (override / name column / new account) is unchanged. Accounts are created only for rows that still need them.
R2. Per-row destination drives the row's display currency, the owner lists in the dialog's pickers, and `canCreate` (owner or admin of that account). Moving a row to another account clears its rule/AI category, payee, tag and labels (they belonged to the old owner) — the user picks new ones in the dialog — and the row is not re-classified.
R3. Server (Task 1): accept `Mapping.AccountID` as an account source in the initial mapping guard; a request-level account override that is invalid must not abort rows whose `accountId` cell is valid (fail only rows depending on it); an invalid/foreign/deleted `accountId` cell fails that row with the existing CSV message "Account not found for provided accountId" (no deleted-specific code). Request-level category/payee/tag/label overrides apply to a row only when they belong to that row's resolved owner (validate all four per row). Tests through the real multipart handler: ID-column-only upload; stale override + valid cell; default account A + row redirected to shared account B + overrides of A → overrides dropped for that row.
R4. Classification inputs come from the ORIGINAL mapped cells (`fileRowOf`), never from edited values: an edited description is never sent to classify-rows; edits don't change classify request keys (no new runs from edits). Test: a distinctive edited memo appears in the upload, never in a classify-rows request body.
R5. Edits are stored separately from rule/AI answers and applied last; answers for fields the user edited are ignored; rule-applied tag/labels/skip of an edited row are kept unless the user changed them. Test: edit category+payee on a rule-tagged row, the tag stays; Undo restores everything.
R6. `pruneFixes` and "Skip again" preserve `edit`; Undo removes only `edit`. Test: save an edit, change a mapping answer, return to Check, inspect the posted row (incl. a row that first needed an inline date fix).
R7. Tags/labels in the draft can be existing (id) or pending names (from the file, rules or typed in the dialog). Server: when a row has both a non-blank `labelIds` cell and a non-blank labels name cell, use the UNION (ids resolved + names find-or-created per the create right) instead of ids-only; tag: id wins, else name. Clearing all labels in the draft clears both cells. Tests: keep a new file label + add an existing one; clear all.
R8. Draft dialog: tag and label selection shown for income as well; the `+` creators (category, payee, tag, label) create only pending names in draft (no request), and only with `canCreate`. No-write test exercises them, then Cancel.
R9. `prepareRows` revalidates an edited/classified category against the row's FINAL signed amount (drop it when the type no longer matches, including proposed names). Test: save an expense category, flip the amount direction in the wizard → category dropped on Check and in the upload.
R10. `buildUpload` enables the description column from effective rows (an edited description on a file with no description column is uploaded); the draft's "YYYY-MM-DD HH:MM:SS" is split into day/time once. An edited date moves the row on Check but keeps its file-row identity in the upload.
R11. Draft amount: the form evaluates the expression and requires a magnitude > 0 (zero and negative results rejected with the form's validation message); the sign comes from the chosen type.
R12. Isolate live-dialog side effects in draft: no transaction-draft recovery storage read/write, no live metrics (date/save), no exchange-rate fetch, no pending writes. Test: seed a recovery draft, open + cancel a row edit, assert storage/pending writes/metrics untouched.
R13. Row interaction: the Check row becomes ONE row-edit button (keyboard accessible) replacing the value buttons that navigated to steps (step navigation stays in the sidebar); "Skip again" / "Import anyway" are sibling buttons whose clicks don't open the editor. Update the existing test that expects an amount click to navigate.

---

### Task 1: `accountId` id column on the CSV import (server)

**Files:** `internal/model/transaction_view.go` (`ImportMapping.AccountID string`), `internal/transaction/api/import.go` (parse `accountId`), `internal/transaction/import.go` (per-row resolution), Swagger, apiparity scenario + golden, tests in `internal/transaction/import_ids_test.go`.

**Interfaces:** mapping key `accountId` names a column of account ids. A non-blank cell wins over the `account` name column and the request `accountId` override for that row; the account must be one the importer may write to (same check the account name path and override use) and not deleted; otherwise the row fails with the existing account error code/message (`transaction.account_not_available` or the deleted-account code the path uses today).

- [ ] **Step 1: Failing tests:** `TestImport_AccountIdColumn` (row goes to the id's account, over a name column and over the override); `TestImport_AccountIdColumnInvalidFailsRow` (foreign/unwritable id → row error, other rows import); `TestImport_AccountIdColumnDeleted` → the deleted-account row error; blank cell → today's behaviour.
- [ ] **Step 2–4:** implement; `go test ./internal/transaction/... ./internal/test/apiparity/`; apiparity scenario `import-transaction-list-account-id`; `UPDATE_GOLDEN=1`; `make swagger`.
- [ ] **Step 5: Commit** `feat(transaction): CSV import accepts an account id column`.

### Task 2: draft mode for the transaction dialog

**Files:** `web/src/features/transactions/TransactionDialog.tsx` (export `TransactionForm` with an optional `draft` prop), `useTransactionForm.ts` if needed, tests in `TransactionDialog.test.tsx` (or a new `TransactionDraft.test.tsx`).

**Interfaces:**
```ts
export interface DraftValues {
  type: 'expense' | 'income'; accountId: Id; date: string /* "YYYY-MM-DD HH:MM:SS" */; amount: string /* positive decimal */
  description: string
  category: { id: Id } | { newName: string } | null
  payee: { id: Id } | { newName: string } | null
  tagId: Id | null; labelIds: Id[]
}
export interface DraftOptions {
  initial: DraftValues
  accounts: AccountDto[]                       // writable accounts
  proposed: { categories: { name: string; income: boolean }[]; payees: string[] }
  canCreate: boolean
  onSave: (values: DraftValues) => void
  onUndo?: () => void                          // shown as "Undo edit" when the row has an edit
}
export function TransactionForm(props: { params: OpenTransactionParams; onDone: () => void; draft?: DraftOptions }): JSX.Element
```
- Draft: title "Edit row"; type switch expense/income only; account select from `draft.accounts`; category/payee pickers list the account owner's items (as live) + `proposed` ("New" mark); inline create → a `newName` value (no request) only when `canCreate`; Save → `onSave(values)` + `onDone()`; no network call of any kind; switching type clears a category of the other type.

- [ ] **Step 1: Failing tests:** `draft save returns values without a request` (msw asserts no POST); `draft offers expense and income only`; `draft lists proposed names with New`; `inline create hidden without canCreate`; `inline create adds a proposed name with canCreate`; `draft type switch clears a category of the other type`; existing live tests still pass.
- [ ] **Step 2–4:** implement; from web/ `pnpm exec vitest run src/features/transactions/TransactionDialog.test.tsx` (+ new file) and `pnpm build`.
- [ ] **Step 5: Commit** `feat(transactions): Draft mode for the transaction dialog`.

### Task 3: wizard row edits — Check, effective rows, upload

**Files:** `web/src/features/csvImport/prepare.ts` (`RowFix.edit`, apply in `prepareRows`, `buildUpload` `accountId` column), `classify.ts` (exclude edited fields from requests), `steps/PreviewStep.tsx` (row click → draft dialog; "Edited" mark), `ImportWizard.tsx` (wire `setFix`, proposed names from classification + file), `web/src/lib/metrics.ts`, `locales/*.json`, `docs/regression-test-plan.md`; tests in `prepare.test.ts`, `classify.test.ts`, `steps/PreviewStep.test.tsx`.

**Interfaces:**
- `RowFix` gains `edit?: Partial<{ type: 'expense'|'income'; accountId: Id; date: string; amount: string; description: string; category: {id: Id; name: string} | {newName: string} | null; payee: same | null; tagId: Id | null; labelIds: Id[] }>` — only changed fields.
- `prepareRows` applies `edit` after classification: signed amount from type+amount, date, description, per-row account, category/payee/tag/labels; the row is marked `edited`.
- `classifyChunks`: an edited row's request omits it when category AND payee are edited; otherwise asks only for the fields not edited (send the row; ignore answers for edited fields when applying).
- `buildUpload`: `accountId` column when any row has an edited account (other rows carry the import's account id); id/name columns as Global Constraints.
- Check: rows clickable (keyboard accessible, `role="button"`), open `TransactionForm` with `draft` prefilled from the row as shown; "Edited" mark; "Undo edit" removes `edit`.

- [ ] **Step 1: Failing tests:** `prepareRows` applies an edit over AI/rule values; `edited fields survive a re-classification`; `undo edit restores the row`; an edited account → `accountId` column in the upload with other rows' account ids; a new name from the dialog goes up as a name column only with `canCreate`; clicking a row opens the draft dialog prefilled; saving changes Check and fires the metric once; left-out rows keep today's inline fixes.
- [ ] **Step 2–4:** implement; from web/ `pnpm exec vitest run src/features/csvImport/prepare.test.ts src/features/csvImport/classify.test.ts src/features/csvImport/steps/PreviewStep.test.tsx` and `pnpm build`; `go test ./internal/test/i18ntest/`.
- [ ] **Step 5: Commit** `feat(csv-import): Edit a row on Check with the transaction dialog`.

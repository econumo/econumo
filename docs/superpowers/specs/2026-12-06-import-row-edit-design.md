# Edit a row on Check with the standard transaction dialog

## Why

Rules and AI make mistakes (a wrong category, a raw payee, a misread amount from a PDF).
Today the only per-row controls on Check are "type a date/amount" for unreadable rows and
"Import anyway / Skip again". Fixing anything else means importing and then editing each
transaction. Product owner, 2026-12-06: clicking a row on Check should open the standard
transaction dialog, with every field editable, so errors are fixed before import.

## Decisions (product owner, 2026-12-06)

- **Approach A:** reuse the standard transaction dialog in a draft mode (no second form).
- **Every field editable**, including the account (any account the user can write to).
- **Types: expense and income only** — no transfer in this dialog.
- **A fix applies to that row only** (no "apply to similar rows", no rule creation).
- The pickers include the proposed new categories and payees (from rules/AI/the file) that
  don't exist yet.

## Goals

- Click (tap) any importable row on Check → the standard dialog opens prefilled with exactly
  what Check shows for that row; Save puts the values back on that row; Check and the upload
  show/write the edited values.
- Nothing is written to the server by the dialog.

## Non-goals

- Transfers; editing several rows at once; turning an edit into an import rule.
- Editing left-out rows' reasons beyond today's inline fixes (a left-out row becomes
  editable once it's importable).

## How it works

- **Dialog split:** the form part of `TransactionDialog` (fields, validation, pickers, inline
  "new category/payee") becomes a component usable in two modes:
  - *live* (today): saves through the existing create/update path — behaviour unchanged;
  - *draft*: `onSave(values)` returns the form values to the caller; no request, no toast,
    no metric of the live dialog; the type switch offers expense/income only; the account
    picker lists accounts the user can write to (the wizard's existing `writableAccounts`).
- **Pickers in draft mode:** existing categories/payees/tags/labels of the account owner (as
  the live dialog for that account) plus the import's proposed new names, shown with a "New"
  mark; typing a new name in the inline create adds a proposed new name (created at import,
  as today's name columns) instead of calling the server — only when the user may add to the
  owner's lists (`canCreate`), else inline create is hidden, as on a shared account today.
- **Row edits:** stored in the wizard per file row (extends `RowFix` with an `edit` record:
  type, account, date, amount, description, category, payee, tag, labels — each optional,
  only fields the user changed). `prepareRows` applies the edit last, so it wins over the
  file, rules and AI; an edited row is never re-classified (excluded from classify requests
  for the fields it fixed).
- **Upload:** edited values go up like classified ones: existing entities as id columns
  (`categoryId`, `payeeId`, `tagId`, `labelIds`), new names as name columns (only with
  `canCreate`), and the account as a new **`accountId` id column** on
  `import-transaction-list` (server, revalidated at write: the caller must be allowed to
  write to it, not deleted; invalid → the row fails with the existing account error, so the
  user sees it rather than it landing elsewhere). Rows without an edit keep today's account
  handling. An edited amount/type is written as the signed amount; an edited date as the row
  date.
- **Check:** an edited row shows a small "Edited" mark and the edited values; no "Undo edit"
  (removed 2026-12-07, Dmitry: it looked bad in the dialog); saving the file's values back
  leaves no edit. Rows stay sorted by date (an edited date
  moves the row).
- Mobile: the dialog opens as the same sheet it is on phones.

## Rules every change carries

- i18n (11 catalogues) for the new strings ("Edited", "New" mark if new).
- Analytics: `appTransactionImportRowEdit` when a draft save changes a row.
- Regression plan items; goldens for the `accountId` mapping key (apiparity scenario);
  `make swagger`.

## Left to the builder

- How the dialog component is split (props shape), as long as the live dialog's behaviour and
  tests are unchanged.
- The exact look of the "Edited" and "New" marks.

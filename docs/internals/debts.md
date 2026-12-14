# Debts

Loans tracked on budget elements: `internal/debt`, `web/src/features/debts`.

Specs: `2026-11-13-debts-on-elements-design.md` (the current model),
`2026-11-13-debt-rate-changes-design.md`, `2026-11-14-debts-without-fixed-payments-design.md`.

- A debt is a loan tracked on ONE expense element of ONE budget: a top-level expense category
  or an envelope. It is not an account and not a budget row; the element keeps its own plans,
  spending and totals. Name, icon and currency are the element's. One active debt per element
  plus paid-off ones whose lives never overlap.
- Access is the budget's: no accepted access = not found, readers read, owner/admin/user
  write, archived budget = 403.
- **Payments are exactly the money the element's Spent counts** (untagged expenses in its
  categories on member accounts, within the debt's life). No rules or filters. Splits
  (`debts_payments`) are materialized by the debt sync on read; stored splits are never
  recomputed.
- **Terms** are the contract's facts. The setup trio (amount borrowed, start date, last
  payment date) makes the origin snapshot; without it the debt is not set up (`isSetUp` 0, no
  figures). Statements (`reconcile-debt`) append snapshots and keep the loan's implied rate.
  A correction rewrites the origin in place and drops the stored splits.
- **Rate changes** (`debts_rate_changes`) set a yearly rate and payment from a date.
  Schedule `none` ("Return by a date") has payment 0, no dues, and refuses rate changes.
- **Paid off is a status**, set only by `mark-debt-paid-off` and undone by `reopen-debt`,
  never by the balance reaching 0. `isPaidOff` is a display flag from the balance.
- A planned extra is the element's plan above the scheduled payment. Elements carry an
  additive `debt` object on `get-budget` / `get-budget-plan`.
- **Lock order**: the debt's budget row (`LockBudget`) before any element row, budgets in id
  order, everywhere. Every debt write runs its sync, write and presenting read in ONE
  transaction (`inOneTx`). `Views`/`Timelines` are read-only so budget builders never invert
  the lock.
- A category with an active debt cannot join an envelope (`budget.element_has_debt`); use
  `move-debt`. Category deletes and merges are never refused: they go through category's
  `DebtUsage` port (`Prepare`/`Release`/`Reassign`).
- SPA: reached from the element's row menu; the only way in is `DebtReviewScreen` (tabs
  Overview, Balance, Settings, Danger zone).

# Budgets

Budget behaviour: membership, lifecycle, period start day, savings, plans, upcoming money,
rates and recurring. Fuller sources: specs `2026-08-16-budget-account-membership-design.md`,
`2026-08-17-budget-lifecycle-design.md`, `2026-10-28-budget-period-start-day-design.md`,
`2026-09-12-budget-savings-design.md`, `2026-10-24-budget-upcoming-as-plan-design.md`,
`2026-07-14-recurring-transactions-design.md`. Debts on budget elements: `debts.md`.

- **Membership** is explicit (`budgets_accounts`); soft-deleted members keep counting. An
  account leaves only while it has no transactions between the budget start and the caller's
  current month (`budget.account_not_removable`). Deleting an account writes a correction so
  its balance is zero, and that invariant self-heals on later edits.
- **Lifecycle**: optional end month (`ended_at`) and an archived flag; archived = hidden and
  read-only (403 `budget.archived`). `clone-budget` is an owner-or-admin deep copy.
- **Period start day** (1-28): a period keeps its key `YYYY-MM-01`; only the date window
  shifts. One helper per stack: `model.PeriodWindow`/`model.PeriodOf`,
  `web/src/features/budgets/period.ts`. Day-1 budgets stay byte-identical.
- **Savings** is a per-budget membership flag (`budgets_accounts.is_savings`), not an account
  type; only the account's owner sets it. Savings rows are `structure.savings`, never in
  `structure.elements`. "Saved" is the net of everyday↔savings transfers only.
- **Plans**: a plan of 0 is stored and is a plan; `set-limit` with `amount: null` removes it.
  `get-budget` distinguishes them with `isBudgeted`.
- **Visibility**: an element shows when it has spending or a limit.
- **Upcoming money** (projected recurring templates and real rows dated after the caller's
  today) is a HINT on the plan number (`upcoming` fields), never part of spent, Available or
  any total. Figures are money dated up to today (`internal/budget/dated_read.go`).
- **Account balance** "as of end of today" uses the caller's timezone.
- **Rates**: conversions use each month's average rate; a month without one borrows the
  latest earlier rate, never face value. The import converter alone reads unfilled rates.
- **Category type matches transaction type** (`transaction.category_type_mismatch`), except
  on an update keeping the stored category and type.
- **Recurring** templates advance with month-end clamping from a persisted scheduled day;
  posting is manual, guarded by `Idempotency-Key` and by the optional `expectedNextPaymentAt`
  occurrence check (`recurring.occurrence_moved`).

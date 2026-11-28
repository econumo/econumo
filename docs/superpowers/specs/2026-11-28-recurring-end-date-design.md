# Recurring transactions: end date and Stop

## Intent

A recurring transaction today repeats forever: posting or skipping only moves
`next_payment_at` one step on. Real series end (the last loan payment, a
cancelled subscription). The user wants:

1. an optional **end date** on a recurring transaction; once its last payment
   on or before that date is posted or skipped, the series is **completed** and
   no longer displayed as an active series;
2. a manual **Stop** that completes a series right away;
3. completed series still **findable** (a collapsed block in Settings) and
   **editable**, because people will stop one by mistake and need it back.

## Goals

- Optional end date on create and edit.
- Automatic completion when the schedule moves past the end date.
- A Stop action on a recurring transaction.
- A completed series disappears from every place that shows or expects
  recurring payments, except a collapsed "Completed" block in Settings.
- A completed series can be edited and resumed.

## Non-goals

- "Ends after N payments".
- Completed series anywhere other than the Settings block (no Inbox, search,
  budget or account-history presence).
- Any change to transactions already posted from a series.

## Anti-goals

- Payments projected or flagged as due after the end date.
- A series with nothing left to pay that still sits in the Inbox or lists.
- Losing the repeat badge on transactions posted by a now-completed series.

## Approaches

- **A. Soft completion (picked).** Two nullable columns, `ends_at` and
  `completed_at`. Completed rows stay in the table and are filtered out of
  every active display. Posted transactions keep resolving their template, so
  their repeat badge stays, and a completed series can be listed, edited and
  resumed.
- **B. Delete on completion.** Only `ends_at`; reaching it or Stop deletes the
  row like Delete. Less work, but Stop duplicates Delete and posted
  transactions lose their badge. Rejected.

## Behaviour (decided)

- **End date** is a date (stored like `next_payment_at`, `00:00:00`), inclusive:
  a payment due on the end date is still a payment. Null = repeats forever.
- **Completion**: after `post` or `skip` advances the schedule, if `ends_at` is
  set and the new `next_payment_at` is after `ends_at`, set `completed_at = now`
  in the same transaction.
- **Edit**: saving an end date earlier than the (new) next payment completes the
  series on save (it has nothing left to pay). On **create** this is a
  validation error on `endsAt` instead (a series that never pays is a mistake).
- **Stop**: new route `POST /api/v1/recurring/complete-recurring-transaction`
  `{id}`, same write-access rule as skip; sets `completed_at = now`. Stopping an
  already-completed series is a no-op success (idempotent).
- **Completed series** cannot be posted or skipped: those answer a coded
  validation error `recurring.completed` (new catalogue key in all 11 locales).
  They can be **updated** (Save keeps them completed) and deleted.
- **Resume**: `update-recurring-transaction` gains an optional `resume: true`.
  It saves the form and clears `completed_at` in one write, with the create
  rule applied: an end date before the next payment is a validation error on
  `endsAt` (so a resumed series always has something to pay). `resume` on an
  active series is ignored. A plain Save of a completed series never resumes
  it, so fixing a typo on an ended series doesn't bring it back.
- **Settings**: active series as today; below them a collapsed
  "Completed (N)" block (closed by default, hidden when N = 0) listing
  completed series, newest completion first, each showing "Ended {date}".
  Tapping one opens the same preview/edit flow as an active series.
- **Hidden everywhere else**:
  - Settings active list, Inbox Due section and count, account history
    virtual rows, global search, transaction dialog's "post recurring" paths;
  - backend projections: Budget/Plan upcoming hints and the upcoming-payments
    panel (`internal/budget/projected_read.go`) skip completed templates, and
    `model.ProjectOccurrences` stops at `ends_at` for active ones (also the
    front-end projections, if any, that expand a template into future rows).
- **Repeat badge**: posted transactions still find their template (by
  `recurringId`) even when it is completed.
- **Posted transaction's "Recurring · Monthly" row** (`ViewTransactionDialog`,
  wired from `AccountPage`/global search via `onOpenRecurring`): for a
  completed template it reads "Recurring · Monthly · Ended {date}" (date =
  `completedAt`'s day) (decided by the user). Since completed series are now
  editable, the row still opens the series like an active one (my call).

## Wire contract

- `RecurringTransactionResult` gains additive `endsAt` and `completedAt`
  (`"2006-01-02 15:04:05"` or `null`).
- Create/update requests gain optional `endsAt` (same datetime layout as
  `nextPaymentAt`). On create, absent/null/empty = no end. On **update**,
  absent = keep the stored end date, `null`/empty = clear it (my call: an
  older precached SPA bundle that doesn't know the field must not wipe an end
  date set on another device; same absent-vs-empty rule as `post`'s
  `labelIds`).
- All end-date comparisons (completion in `Advance`, the create/edit checks,
  `ProjectOccurrences`) compare **calendar days**, since `nextPaymentAt` can
  carry a time of day (my call; keeps the end date inclusive).
- `get-recurring-transaction-list` keeps returning **all** templates, completed
  included, so badges resolve; the SPA filters. (Builder may instead keep a
  server-side filter plus a lookup, but the list-returns-all route is simplest.)
- `post-recurring-transaction` result unchanged (`nextPaymentAt` still
  reported); the SPA invalidates the recurring list after post/skip/stop as
  today.

## Frontend

- `RecurringDialog`: optional "Ends on" date field under Schedule, with a clear
  button; empty = never.
- `ViewRecurringDialog` (the preview): a "Stop" action next to Delete with a
  short confirmation ("No more payments will be expected. Transactions already
  posted stay."). Disabled offline via `useOnline` (Stop is not an offline
  write).
- One shared selector of active templates (`completedAt == null`) used by every
  display; badge lookups and the Settings Completed block use the full list.
- Completed series in `ViewRecurringDialog`: shows "Ended {date}", no
  Post/Skip/Stop; Edit and Delete stay. `RecurringDialog` for a completed
  series shows a short "This series has ended" note and a **Resume** button
  beside Save (Save and resume in one write). Resume disabled offline.
- Analytics: `appRecurringResume` on Resume success.
- Preview shows the end date when set ("Until 15 Mar 2027").
- Analytics: `appRecurringStop` fired on Stop success; end date set reuses the
  existing create/update events (builder may add a property, not a new key).
- i18n: new keys in all 11 catalogues (field label, Stop, confirmation,
  "Until {date}", `errors` entry for `recurring.completed`, endsAt validation).

## Backend

- Migration (both engines, version above every released one, e.g.
  `20261128000000`): `ALTER TABLE recurring_transactions ADD ends_at`,
  `ADD completed_at` (nullable datetime). Update sqlc queries
  (select/upsert), regenerate.
- Model: `EndsAt *time.Time`, `CompletedAt *time.Time`; `Advance` completes when
  past the end; `Complete(now)`; `IsCompleted()`.
- Upgrade test (`internal/test/upgradetest`): schema equality should just pass;
  no intended-behaviour entry expected.
- Goldens: add scenarios for the new route and fields, regenerate apiparity.
  No MCP surface for recurring.
- Regression plan: update recurring items (create/edit end date, Stop, Inbox
  Due, upcoming hints) with 📱 markers.

## Left to the builder

- Exact copy and placement of Stop in the preview, date-picker component reuse.
- Whether the completion check lives in `Advance` or the service.
- Test layout (model unit tests for completion/projection, API tests for the
  route and errors, SPA tests for filtering and the dialog).

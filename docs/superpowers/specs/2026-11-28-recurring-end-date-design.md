# Recurring transactions: end date, Complete and Uncomplete

## Intent

A recurring transaction today repeats forever: posting or skipping only moves
`next_payment_at` one step on. Real series end (the last loan payment, a
cancelled subscription). The user wants:

1. an optional **end date** on a recurring transaction; once its last payment
   on or before that date is posted or skipped, the series is **completed** and
   no longer displayed as an active series;
2. a manual **Complete** action that completes a series right away;
3. completed series still **findable** (a collapsed block in Settings) and
   **editable**, with an **Uncomplete** action, because people will complete
   one by mistake and need it back.

## Goals

- Optional end date on create and edit.
- Automatic completion when the schedule moves past the end date.
- Complete and Uncomplete as row-menu actions.
- A completed series disappears from every place that shows or expects
  recurring payments, except a collapsed "Completed" block in Settings.
- A completed series can be edited and uncompleted.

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
  uncompleted.
- **B. Delete on completion.** Only `ends_at`; reaching it or Complete deletes the
  row like Delete. Less work, but Complete duplicates Delete and posted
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
- **Complete**: new route `POST /api/v1/recurring/complete-recurring-transaction`
  `{id}`, same write-access rule as skip; sets `completed_at = now`. Completing
  an already-completed series is a no-op success (idempotent).
- **Uncomplete**: new route
  `POST /api/v1/recurring/uncomplete-recurring-transaction` `{id}`, same access
  rule; clears `completed_at`. If the end date is before the next payment (always
  the case for a series that ended by reaching its end date), it also clears the
  end date, so the series repeats again from its next payment; the user edits it
  to set a new end. Uncompleting an active series is a no-op success.
  (Decided by the user, replacing an earlier "Resume inside the edit form".)
- **Completed series** cannot be posted or skipped: those answer a coded
  validation error `recurring.completed` (new catalogue key in all 11 locales).
  They can be **updated** (Save never changes the status) and deleted.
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
  wired from `AccountPage` only via `onOpenRecurring`): for a completed
  template it reads "Recurring · Monthly · Ended {date}" (date =
  `completedAt`'s day) (decided by the user). Since completed series are now
  editable, the row still opens the series like an active one (my call). The
  global-search transaction preview has never shown a recurring row and is
  unchanged (a possible follow-up).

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
  reported); the SPA invalidates the recurring list after post/skip/complete/
  uncomplete.

## Frontend

- `RecurringDialog`: optional "Ends on" date field under Schedule, with a clear
  button; empty = never.
- **Row menu** in Settings (desktop ⋮ dropdown and the compact bottom sheet in
  `RecurringSettingsPage`): active series: Post · Edit · **Complete** · Delete;
  completed series: Edit · **Uncomplete** · Delete. Complete asks for
  confirmation ("No more payments will be expected. Transactions already
  posted stay."); Uncomplete does not. Both disabled offline via `useOnline`.
- One shared selector of active templates (`completedAt == null`) used by every
  display; badge lookups and the Settings Completed block use the full list.
- Completed series in `ViewRecurringDialog`: shows "Ended {date}", no
  Post/Skip; the schedule row still opens the plain edit form.
- `RecurringDialog` is the same plain form for active and completed series.
- Preview shows the end date when set ("Until 15 Mar 2027").
- Analytics: `appRecurringComplete` and `appRecurringUncomplete` on success
  (there are no recurring events today, so setting an end date fires none).
- i18n: new keys in all 11 catalogues (field label, Complete, Uncomplete, confirmation,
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
- Regression plan: update recurring items (create/edit end date, Complete, Uncomplete, Inbox
  Due, upcoming hints) with 📱 markers.

## Left to the builder

- Date-picker component reuse.
- Whether the completion check lives in `Advance` or the service.
- Test layout (model unit tests for completion/projection, API tests for the
  route and errors, SPA tests for filtering and the dialog).

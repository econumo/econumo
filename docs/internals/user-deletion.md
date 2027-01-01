# User deletion

Mark, then wipe: `internal/user/deletion_*.go`. Fuller source: spec
`2026-11-26-user-deletion-design.md`. What happens to a deleted user's embedded apps:
`embedded-apps.md`. Settings: `ECONUMO_INACTIVE_USER_MONTHS`, `ECONUMO_USER_DELETION_DAYS`,
`ECONUMO_INACTIVE_USER_EXCLUDE` (`configuration.md`).

- Mark, then wipe. A mark revokes every session, PAT and grant; a new sign-in cancels it. Marks come
  from Settings "Delete my data" (password + emailed code), the daily inactivity pass, or
  `user:mark-deleted`; `user:list-pending-deletion` lists them.
- The Settings flow is three calls: `request-user-deletion` (password, emails a code),
  `confirm-user-deletion` (checks the code, marks nothing), `schedule-user-deletion` (the code
  again; marks, within 15 minutes of the confirm).
- Desktop mode (`DeletionConfig.Desktop`): password only if the profile has one, no email and no
  code step (`request-user-deletion`, for the user's own session only, stores the request
  confirmed and returns its code), and
  `schedule-user-deletion` marks AND wipes in one transaction under the wipe's locks; inactivity
  and timed deletion are forced off.
- Household rule: a user connected to an active user is never marked inactive, and an
  inactive mark is released (also re-checked inside the wipe) once a connected user is active.
- Inactivity period per user: the `inactivity_months` option, else `ECONUMO_INACTIVE_USER_MONTHS`
  (`model.InactivityMonths`). Choices are half, equal, double the setting
  (`model.InactivityChoices`, `update-inactivity-period`); a stored value outside them stays
  valid (lifetime accounts were seeded 36). Partners are measured against the candidate's period.
- The wipe (daily after `ECONUMO_USER_DELETION_DAYS`, or `user:delete`) is one transaction:
  the global wipe lock, the budget rows in id order, the user row, then the owned accounts;
  notification deliveries go before their notifications (the dispatcher's order), never by
  the cascade. On PostgreSQL a top-level wipe sets `lock_timeout` 400 ms after the wipe lock
  and retries the whole wipe on 55P03/40P01/40001 (at most 4 attempts): it yields to
  writers whose lock orders differ.
  Every cross-feature step is a method on the owning feature, sequenced in
  `internal/server/glue_user_wipe.go`; partners keep their rows (transfers become corrections).
- The wipe's first step queues a `user_deleted` data deletion request for every embedded app
  the user connected (signed in at its current origin, not uninstalled, manifest with
  `dataDeletion`), owned apps included (`authserver.QueueDataDeletionsForWipe`). First, because
  `DeleteAppsOwnedBy` and the user-row cascade remove the install rows and clients it reads;
  it reads only each install's client, state and connected origin (a row whose permissions no
  longer decode cannot block the wipe), and share-locks other users' clients after the user row
  (user, client, the order every writer uses), so an operator's `app:delete` either commits
  first and nothing is asked or waits for the wipe. The user's own apps are not locked there:
  `DeleteAppsOwnedBy` locks their grantees' user rows before the client, and an earlier client
  lock would invert that order. Its rows exist only if the wipe commits.
  The requests outlive the user (no foreign key) and go out on the dispatcher's next pass. The
  mark queues nothing: it can be cancelled. Nothing is queued while the OAuth server is off, so
  a desktop wipe asks no app. Detail: `embedded-apps.md`.
- A wipe can commit between two reads of a partner's request. The account list is therefore read in
  one snapshot (`account.buildAccountList`, `WithReadSnapshot`), and a transaction edit, delete or
  move resolves the author before its commit, so a saved change never answers "User not found"
  because its author or a shared account's owner has just been deleted.
- After a top-level wipe commits (`TxManager.InTx` read first; nested never sends), the row's
  address gets `emails.data_deleted` only if it was verified; best effort, never in desktop mode.
- `users_audit` (mark, cancel, deleted, lifetime re-grant) outlives the user row; billing reads
  deletions on `/admin/deleted-users`. `internal/test/wipeguard`: every foreign key to `users`
  cascades, and a user column without one is on its handled list.

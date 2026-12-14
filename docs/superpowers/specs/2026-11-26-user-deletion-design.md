# User deletion

Status: design, 2026-11-26. Revised the same day after a review against the code (currency
cascade, three-user disconnect, debts, lifetime re-grant, activity, guard test).

## Intent

A user can delete their Econumo data, and users nobody has used for a long time are marked for
deletion automatically. Deletion is a two-step process: the user is MARKED, and later WIPED.
Any sign-in between the two removes the mark. Wiping first unwinds everything the user shares
(the existing member-removal and grant-unwind code), then deletes the `users` row and lets the
database cascade remove everything the user owns or wrote. Every transaction removed from a
partner's account is replaced by a correction on the same date, so the partner's balances stay
right on every day. An audit table records the deletion history and lets a returning
lifetime-access customer get lifetime access back, once.

## Goals

- Three ways to mark: self-service in Settings, inactivity, CLI.
- Wiping after a configurable delay (`ECONUMO_USER_DELETION_DAYS`, 0 = never automatically),
  or by hand with the CLI.
- A sign-in on a marked user removes the mark.
- After a wipe nothing personal remains readable: no email, name or avatar, no financial data.
- Lifetime access survives deletion: registering again with the same email grants it again,
  one time per deletion and only to someone who proved the mailbox.
- Billing can learn about wiped users by polling, and cancel subscriptions on its side.
- Inactivity marking is off by default; specific users can be excluded; a user connected
  to an active user is never marked or wiped for inactivity.
- A wipe either completes or changes nothing, and a wipe that cannot complete is visible to the
  operator.

## Non-goals

- Cancelling subscriptions inside Econumo (billing does it from the poll; separate billing PR).
- Carrying trials or time-limited access over to a new account.
- Restoring data after a wipe. A wipe is final.
- Reminder emails, a "restored" email. The deletion emails are the inactivity notice, the
  confirmation code of the self-service flow and the deleted notice (see "The deleted notice").
- Any new MCP tool. One additive field does show on `/mcp`: `list_connections` returns the
  same result as `get-connection-list`, so it carries `deletionMarkedAt` too.

## Anti-goals

- A partner losing data beyond what "stop sharing" and deleting things by hand would do.
- Two remaining users losing what they share with EACH OTHER because a third user was wiped.
- A self-hosted server silently marking family members (inactivity is off by default).
- A table, or a foreign key two hops away from `users`, added later and escaping or blocking
  the wipe unnoticed.
- A leaked database revealing who used to have an account. One accepted exception: an unkeyed
  email hash for deleted LIFETIME customers only (see `users_audit`).

## Configuration (documented in `docs/full.env.example`)

| variable | default | meaning |
|---|---|---|
| `ECONUMO_INACTIVE_USER_MONTHS` | `0` | mark users with no activity for this many 30-day months (the default of the per-user period, see Inactivity); `0` = off; at most 600 |
| `ECONUMO_USER_DELETION_DAYS` | `0` | wipe marked users this many days after the mark; `0` = never automatically (CLI only) |
| `ECONUMO_INACTIVE_USER_EXCLUDE` | empty | comma-separated emails or `*` patterns the inactivity job never marks |

Strict parsing like every other setting: negative numbers, malformed values and day counts
above 36500 fail at boot.
Exclude entries are compared with `model.NormalizeEmail`. In an entry `*` is always a wildcard
matching any run of characters (`@` and `.` included); everything else is literal (no `?`, no
classes, no escaping) and the entry must cover the whole address, so `tester+*@example.com`
protects every plus-tag of that mailbox. Excluded users can still be marked by
themselves or the CLI.

## Data

### `users` (new columns, both engines, one migration above every released version)

| column | meaning |
|---|---|
| `deletion_marked_at DATETIME NULL` | when the user was marked; NULL = not marked |
| `deletion_reason TEXT NOT NULL DEFAULT ''` | `self_initiated`, `inactive` or `cli` while marked |
| `last_active_at DATETIME NULL` | last credential mint or token use, to the day |

`last_active_at` backfill: the migration time, for every existing user. Token rows are no
evidence either way (expired and revoked ones are purged by `token:purge`), and any older
stamp would break the promise that on the day this ships nobody is closer to being marked
than a full threshold: with a 7-day threshold, a token last used 20 days ago would mark its
user on the first pass. A new user gets `last_active_at = created_at`, so an account that was
registered and never signed in ages from its registration; the job reads
`COALESCE(last_active_at, created_at)`.

None of the three columns is part of the generic `UpsertUser` save. Each is written only by its
own statement: `ClearActiveBudget` (`internal/server/glue_budget.go`) reads and saves a user row
without the row lock, and a stale whole-row save must not be able to erase a mark or move the
activity stamp back.

### `users_audit` (new)

`id`, `user_id` (TEXT, no foreign key), `event`, `email_hash` (NULL except below), `ref_id`
(NULL except on a re-grant, unique), `details` (JSON text), `created_at` (whole seconds, like
every stored datetime: the admin cursor compares seconds). Indexes on `(event, created_at)`
and `(email_hash, created_at)`.
Events now:

| event | details | `email_hash` |
|---|---|---|
| `deletion_marked` | `{"reason": "self_initiated" \| "inactive" \| "cli"}` | NULL |
| `deletion_cancelled` | `{"reason": <the mark's reason>, "cause": "sign_in" \| "active_connection" \| "inactivity_off"}` | NULL |
| `deleted` | `{"reason": <the mark's reason>, "lifetimeAccess": true \| false}` | set only when `lifetimeAccess` is true |
| `lifetime_regranted` | `{"fromUserId": <the wiped user's id>, "deletedEventId": <id of the `deleted` row it consumes>}`; `user_id` is the NEW user | set |

`email_hash` = lowercase hex SHA-256 of `model.NormalizeEmail(address)`. It is stored only where
the re-grant needs it: a user who was not a lifetime customer leaves no trace of their address.
More event types can be added later without a migration. Accepted limit: the hash is unkeyed,
so someone with a list of addresses can test it against the lifetime rows; plaintext never
leaks. A keyed hash was rejected because a lost key would silently break lifetime re-grants on
self-hosted servers.

## Marking

All three paths: under the user row lock, set `deletion_marked_at = now`, `deletion_reason`,
bump `credentials_generation`, revoke every access token of all three kinds (session, PAT,
OAuth) AND every OAuth grant, write a `deletion_marked` audit row. Both sweeps are needed, as
in `AdminDeactivate`: `Authenticate` reads the `access_tokens` row, not the grant, so revoking
only the grant would stop refreshes while an issued OAuth bearer kept working for up to an
hour. A test presents the old bearer right after the mark and expects the frozen 401. The
generation bump is also what `AdminDeactivate` does, for this reason: a
password login, a provider handoff or an OAuth code exchange that read its evidence before the
mark must not be able to mint a credential after it (the inserts are conditional on the
generation). A pending self-service deletion code is such a grant as well: a password
change and both reclaim paths delete it, like a pending email change, and it is bound to the
address it was sent to: after an email change the old code is refused. The invariant: a marked user has no live credential, and the only mint that can
reach one is a fresh session, which clears the mark (below). Marking an already-marked user is
an error for the CLI and impossible from the API (no session survives the mark).

### 1. Self-service (Settings)

- `POST /api/v1/user/request-user-deletion` `{password}`: verifies the password (rate limited
  like other password checks), then emails a confirmation code with the email-change code
  machinery (hashing, expiry, attempt caps). A passwordless user (provider sign-in only) sends no
  password; the code alone confirms. Under the user row lock it refuses a user who is already
  marked with the credentials fence's 401 "Invalid access token" (no row, no email): a handler
  that authenticated just before a mark can read the user after it, past the fence.
- `POST /api/v1/user/confirm-user-deletion` `{code}`: checks the code (rate limited; its expiry
  and the address it was sent to are re-checked under the user row lock) and stamps the request
  `confirmed_at`. It marks nobody and revokes nothing, so the page can refuse a wrong code before
  the download step. Repeating it with the right code while the code is valid succeeds again
  and keeps the first stamp. No email is sent.
- `POST /api/v1/user/schedule-user-deletion` `{code}`: the emailed code again (same field and
  validation as the confirm). Without it, any other full-scope credential of the same user (a
  second signed-in device, a personal token) could finish a deletion within the 15 minutes
  without ever having seen the code. In one transaction under the user row lock, requires a
  confirmed request, then the presented code (a wrong one changes nothing: the row and its
  confirmation stay), then a confirmation at most 15 minutes old
  (`model.DeletionScheduleWindow`, clock read under the lock; the code's own 10-minute expiry is
  not checked here) on an account that still carries the address the code was sent to, then
  deletes the request and marks the user with reason `self_initiated`. No request, an
  unconfirmed one or a wrong code: "The confirmation code is not valid."; a confirmation older
  than 15 minutes: "The code is expired", and the stale request is deleted. Refused guesses
  count in the confirm's attempt counter (same scope and key), so the two routes together
  allow no more guesses than the confirm alone; a success clears it. The per-IP backstop
  (`ECONUMO_RATE_LIMIT_IP`, per endpoint) is counted under its own scope
  `schedule-user-deletion`, so a confirm never spends the schedule call's allowance.
- A confirmed request is still a grant under the current credential: a password change, both
  reclaim paths, an operator's email change and any mark drop it, and a new
  `request-user-deletion` replaces it unconfirmed.
- All three are on the readonly allowlist.
- SPA: Settings danger zone, "Delete my data". The first step's box "What will be deleted":
  what gets deleted, that people the user shares with lose access to the shared accounts and
  budgets, and that they keep their own data, which includes transactions the user entered in
  their accounts and the descriptions of transfers with them. For someone with at least one
  connection the box ends with a note that sharing stays until the data is deleted, with a link
  to Settings → Shared access to remove a connection sooner (product owner, 2026-12-05:
  requesting the deletion disconnects no one). Nothing is said about a
  subscription: billing handles it on its side (decided by the product owner after the final
  reviews). Four steps (product owner, 2026-12-05): (1) the password (skipped without one) ->
  (2) "Enter the code": the emailed code and "Continue", an ordinary request to
  `confirm-user-deletion` that gives up after 30 seconds (a repeat is safe: the confirm is
  idempotent), showing the page's no-response message with the code kept in the field; a
  wrong code is refused here. The password is cleared as soon as step 1 succeeds, so a later
  return to step 1 asks for it in an empty field -> (3) "Confirm deletion": the card
  "Download your data" offers "Download my transactions"; only a tap downloads the CSV export
  of the transactions in the accounts the user OWNS (existing
  `GET /api/v1/transaction/export-transaction-list`), nothing downloads by itself -> (4) the
  red "Schedule deletion", under the sentence that signing in within the period cancels the
  deletion, locked until the download succeeded, there was nothing to export, or the person
  chose "Continue without the file" (offered only after a failed download); once unlocked it
  stays unlocked. It calls `schedule-user-deletion` with the code confirmed at step 2; a
  refusal (no confirmed code, or its 15 minutes passed) returns to step 1 with the server's
  message, to ask for a new code, except a 429 (an attempt limit answered before the
  confirmation was read), which stays on step 3 with the message and keeps the code, the
  download state and the unlock ->
  local sign-out at once (the
  session is already revoked; a closed tab must not leave cached data behind; every path that
  ends the session this way, the interrupted ones too, also runs the local half of a push
  sign-out for that user, bounded to one second: this device's push subscription, its push
  state and the warnings it shows go, with no request to the server) -> the sign-in
  page showing "Your data will be deleted in N days. Sign in before then to keep it." with N
  from `ECONUMO_USER_DELETION_DAYS` (served to the SPA as `USER_DELETION_DAYS` in the runtime
  config), or, when that is 0, "Your data will be deleted after a manual review of your
  request. Sign in before then to keep it." A page pointed at another server (custom API
  host) does not know that server's period and says only "Your data is scheduled for
  deletion. Sign in to keep it."
  "Schedule deletion" is also refused while the stored offline queue is still loading or
  changes made offline are still waiting to be sent (sign-out drops them, and the CSV holds
  server rows only), and while a download is running (the sign-out would cut it off). The
  download button is disabled under the same queue conditions,
  offline and while running; a tap fetches the account list fresh (a failed account list
  counts as a failed download), then the CSV. Refused changes do not block. If the tab dies between the server's commit
  and the response, a flag set before the request makes the next refused request finish the
  local clean-up. The flag is a timestamp and counts for ten minutes, so an ordinary expired
  session later on is never mistaken for a deletion; a sign-in removes it. A refusal (4xx
  other than 401) removes it only when no earlier attempt was pending: after an attempt that
  got no response, the refusal can be that attempt's own consumed request (it marked the
  user), so the flag goes back to that attempt's time (its 10 minutes are not extended by later
  taps) and a 401 within them finishes the clean-up. A successful `request-user-deletion`
  removes the flag: this session answered, so no earlier final request marked the account, and
  the new request row refuses a late arrival of the old one. The flag is only changed while
  storage still holds the value the changer owns (the stamp this tap wrote; the value seen when
  the code request was sent), since another tab may have removed or re-stamped it; the code
  request's removal runs in the mutation hook, so it happens even if the page unmounted. All of
  this belongs
  to the schedule request (the code check is an ordinary request). While it is in flight, a
  401 on any other request, in any tab, does nothing (its outcome decides): the marker is a
  heartbeat in local storage, refreshed every 2 seconds while the request is in flight (and,
  on success, until the page's own clean-up finished) and live for 10 seconds, so a tab that
  died mid-request stops muting 401s within seconds; the request gives up after 60 seconds.
  Once the deletion is believed committed, a second key records the local clean-up as owed
  until the sign-out finished; the next start of the app finishes the clean-up before
  rendering, so a tab closed midway leaves nothing behind. A sign-in drops the key: from then
  on the stores hold a live session's data, which a later start must not clear. Only a
  definite refusal (a 4xx other than 401) removes the flag, while a 5xx is treated like no
  response, since a proxy's 502/504 can arrive after the mark committed. The schedule
  request's own 401 is read by the page (a schedule that committed but lost its response is
  answered 401 on a retry): when a flag from an earlier attempt that got no response was
  already pending, it finishes the clean-up; otherwise the session was revoked before this
  attempt and it is an ordinary expired session (nothing is wiped, the offline queue stays).
  Offline-disabled via `useOnline`. Analytics event on a successful schedule.
- A failed CSV download says so; the same button tries again (which reloads the account list
  first), and "Continue without the file" lets the person schedule without it.
- The existing export lists live accounts only (`ListExportAccountsForUser` skips deleted
  ones). The card no longer says so (product owner, 2026-12-05): "Download a file with the
  transactions of your accounts. You can schedule the deletion once you have it."

### 2. Inactivity

- Daily job (below). When `ECONUMO_INACTIVE_USER_MONTHS` > 0, every user with
  `last_active_at` older than their own period (below) PLUS ONE DAY, not marked, `is_active = 1`, not excluded,
  and with no
  ACTIVE connected user is marked with reason `inactive` and receives ONE email: "Under our
  policy we delete the data of users inactive for <period>. If you want to keep your data,
  sign in." (11 catalogues; period rendered from the setting; includes `ECONUMO_URL` when set).
- A connection made AFTER an inactive mark (a partner accepting an invite code issued just
  before it; codes live five minutes) is not handled at that moment: the next daily release
  and the check inside the wipe both see it.
- Household rule (agreed 2026-11-26): a user is neither marked nor wiped for inactivity while
  a connected user is active. "Active connection" has one definition, used everywhere below:
  a row in `users_connections` to a user who is NOT marked and whose own `last_active_at` is
  within the candidate's own period plus one day. The extra day, here and in the first
  bullet, covers the stamp's precision: real use can be up to 24 hours newer than the stamp,
  and both errors must fall on the side of keeping data. A marked partner does not count:
  someone who just asked
  for their own deletion must not keep the other alive. Direct connections only, shared data
  or not. The owner of a budget or account may never sign in while their partner uses that
  data every day; inactivity is a property of the household, not of one login.
- The rule guards three moments, because a household can change after the mark:
  1. marking: the job skips a user with an active connection;
  2. release: every daily pass cancels `inactive` marks of users who now have an active
     connection (`deletion_cancelled`, cause `active_connection`, no email). Typical case:
     both partners were marked, one signed in. This step runs whatever
     `ECONUMO_USER_DELETION_DAYS` is, so the pending list and the partner's Inbox row stay
     true when wipes are manual;
  3. wipe: the same check runs inside the wipe transaction (step 1), for the job,
     `user:purge-deleted` and `user:delete` alike. An `inactive` mark with an active connection
     is cancelled instead of wiped.
- Inactivity switched off: with `ECONUMO_INACTIVE_USER_MONTHS` back at 0 the policy that made
  these marks is gone, and "active connection" has no window left to measure. The daily pass
  then releases EVERY `inactive` mark (cause `inactivity_off`), and a wipe refuses an
  `inactive` mark the same way. Other reasons are untouched.
- When everyone in a household is inactive, each member is marked and emailed. If the household
  goes quiet again after a release, its members are marked and emailed again.
- The rule is about the `inactive` reason only. A user who asked for deletion themselves is
  wiped whatever their partners do, and so is a user marked from the CLI.
- A failed send logs a WARN and leaves the user unmarked, to retry on the next pass; nobody is
  marked without the notice going out. The console transport counts as sent.
- Sending takes time, so after it, under the row lock, everything the selection relied on is
  read again: still active, still unmarked, own stamp still older than the cutoff, the address
  still the one notified, still no active connection. A user who signed in while their notice
  was being sent is not marked. The release pass is fenced the same way: it cancels only the
  inactive mark it listed, never a mark made after it.
- "ONE email" is the normal case, not a guarantee: the send comes before the mark, so if the
  send succeeds and the mark then fails (or the process stops in between), the next pass sends
  the notice again. A second copy of a deletion warning is the harmless direction; a stored
  delivery state to prevent it is not worth a column.
- Paying users are not exempt.


#### Per-user inactivity period (added 2026-11-27)

1. `ECONUMO_INACTIVE_USER_MONTHS` is the switch and the default period, in months; a month
   is 30 days. 0 (default) deletes no inactive account and offers users nothing. Strict, a
   whole number from 0 to 600.
2. User option `inactivity_months`: an integer in a string, not seeded at registration, not
   server-only. Absent, empty, unparsable or non-positive = the server setting.
3. Effective period of a user, in months: the option when it holds a positive integer,
   otherwise the server setting (`model.InactivityMonths`, one place). Days are months * 30.
4. Choices (`model.InactivityChoices`): half the setting (integer division, left out when 0),
   the setting, its double; 12 gives 6, 12, 24. A stored value outside today's choices (the
   seeded 36, or a choice made under an older setting) stays valid on read.
5. Marking, release and the wipe's re-check use the user's own period. The listing query
   selects users idle longer than 30 days plus one (the shortest period any account can
   have) with their option value; Go applies each candidate's period, and checks the
   household with that period BEFORE the notice so nobody is mailed on every pass. Under the
   row lock the option is read again. A connected user counts as active when unmarked and
   active within the CANDIDATE's period, whatever their own. Setting 0 still marks nobody
   and releases every inactive mark.
6. The notice keeps its copy; `{days}` is the user's own period in days.
7. `POST /api/v1/user/update-inactivity-period` `{"months": 6}` accepts only one of today's
   choices; anything else, a missing or non-integer value, and every value while the setting
   is 0 is a 400 "This value is not valid." on `months`. On the read-only allowlist. The
   current user carries `inactivityMonths` (effective, 0 when off) and `inactivityChoices`
   (`[]` when off).
8. `migration:seed-lifetime-inactivity` (command step 20261209000001, also runnable by hand)
   gives every user with `access_level = 'full'` and no `access_until` and no option the value
   36, once; accounts that become lifetime later start at the default.
9. SPA: the choice is the row "Automatic deletion after inactivity", showing the current
   period, at the top of Settings → Profile → Delete my data, above the password, shown only
   when `inactivityMonths` > 0; it opens a dialog of the periods where a tap saves and closes. The Profile page
   lists "Delete my data" alone under "Danger zone".

### 3. CLI

```
user:mark-deleted <email>         # mark with reason cli; no email
user:list-pending-deletion        # marked users: id, email, reason, marked at, auto-wipe date (or "manual")
user:delete <email>               # wipe now; refuses a user who is not marked
user:purge-deleted                # one pass of the release + wipe job, by hand
```

`user:delete` on an `inactive` mark that the household rule cancels says so ("not deleted: the
inactivity mark no longer applies (a connected user is active, or inactivity marking is
off); the mark was removed") and exits non-zero. An operator who wants
that user gone anyway runs `user:mark-deleted` (reason `cli`, outside the rule) and then
`user:delete`: the override is a deliberate second command, not a flag.

`user:delete` prints why a wipe failed and exits non-zero. `user:purge-deleted` continues past
a failed user, prints one line per failure (user id and the reason) and exits non-zero when any
failed. With `ECONUMO_USER_DELETION_DAYS=0` nothing is wiped by age, so `user:delete` is the
only way a wipe runs and its exit code is how a stuck wipe is noticed.

## Activity and cancelling a mark

`last_active_at` moves on every credential mint (a new session, an OAuth code exchange, an
OAuth refresh) and when a token is touched. Any of the user's own tokens counts, including
Apple Wallet ingest PATs and MCP OAuth tokens. The refresh matters: an OAuth access token is
minted with `last_used_at = now` and the touch only fires five minutes later, so an MCP client
that works in short bursts would otherwise never register as active.

The stamp has day precision. It is one conditional statement,
`UPDATE users SET last_active_at = :now WHERE id = :id AND (last_active_at IS NULL OR
last_active_at < :now - 24h)`, issued next to the token write (the NULL arm matters: without
it a row that was never stamped could not be stamped, and an active user would age from
`created_at`): at most one extra write per user per day (the earlier "no extra
writes" was wrong: `Touch` writes `access_tokens`, not `users`). It is a blind, monotonic
update, so it is the one write to a user row that does not take the row lock first; on
PostgreSQL it waits behind a holder of that lock, which is correct. On a token use it is issued
BEFORE the token touch: an inactivity mark holds the row lock for its whole transaction, so
the stamp either lands before the mark's re-check (and prevents the mark) or waits behind it,
after which the touch finds the token revoked and the request is refused. A failed stamp is
logged and never fails the request.

Session creation (`createSession`, the one place sessions are minted: password login, provider
handoff, login after a password reset) clears `deletion_marked_at` and `deletion_reason` on a
marked user and writes `deletion_cancelled` (cause `sign_in`), inside the row lock it already
takes. No sign-in flow is listed by hand, so a flow added later cancels the mark too. The
other way a mark goes is the household rule (cause `active_connection`, see Inactivity).
Either way tokens revoked at marking are not restored, and data was never touched.

## What connected users see while a user is marked

`get-connection-list` carries an additive `deletionMarkedAt` on each connected user (empty when
not marked). The Inbox "Sharing" section shows one row per marked connection: "<name>'s data is
scheduled for deletion. The accounts and budgets they share with you will disappear, and
transfers with their accounts will become corrections." No date in the copy: the wipe may be
manual. The row disappears when the mark is cancelled or the user is wiped. It is the only
notice a partner gets; without it the first sign is missing accounts. 11 catalogues; no email.

## Wiping

Runs from the daily job for users marked at least `ECONUMO_USER_DELETION_DAYS` ago (skipped when
0), and from `user:delete`. One database transaction per user: it commits whole or rolls back
whole.

### Prerequisite fixes (own commits, each with its regression test)

All three are bugs today, independent of deletion, that this change would spread.

**1.** Today's delete-connection removes a third user. `ConnectionBudgetRevoker.revokeDirection`
(`internal/server/glue_connection.go`) walks `ListForUser`, which returns budgets the user owns
AND budgets shared with them. So when A and B are both members of C's budget, disconnecting A
from B removes B from C's budget and deletes B's rows there (reproduced with a throwaway test
during the review). The fix: only budgets OWNED by one of the two users are touched, and the
removals of both directions run in one pass ordered by budget id.

**2.** `ClearActiveBudget` (`internal/server/glue_budget.go`) reads a user and saves the whole
row through `UpsertUser` without the row lock. On PostgreSQL a password or email change that
commits between that read and that save is written back to its old value. The wipe calls this
for every member of every budget it unwinds. The fix: take that user's row lock, then clear
the `budget` option with one conditional statement on `users_options` (`... WHERE user_id = ?
AND name = 'budget' AND value = ?`), never through the user aggregate. The lock matters too:
a profile save writes back every option it read.

**3.** The CLI never installs the MCP grant revoker (`internal/cli/container.go`), and the
revocation is a silent no-op without it: `user:deactivate` and `user:change-password` leave an
MCP client able to refresh its access. Marking from the CLI would inherit this. The fix is
one line of wiring, with a test.

### Lock order (a requirement; the plan proves it with a two-connection PostgreSQL test)

1. Every budget the wipe will touch, in id order, through the debt feature's budget lock. Its
   `Prepare` must be first in a transaction (`internal/category/ports.go`), so budgets come
   before the user row.
2. The user row. The mark is re-checked after this lock, never before. For an `inactive`
   mark, the user rows of the connected users follow at once, in id order, before the
   household check: a partner's sign-in writes that row, so it either lands before the check
   (and the mark is cancelled) or waits for the wipe; it cannot land between the check and
   the delete.
   The wipe's lock on it is the strong one (`FOR UPDATE` on PostgreSQL). The ordinary row
   lock (`FOR NO KEY UPDATE`) lets an insert that references `users.id` through, so a
   request that authenticated before the mark could still add a row authored by the user to
   a partner's account after step 5 scanned it, and the cascade would delete that row.
3. Every account the user owns, in id order (`FOR UPDATE` on PostgreSQL). A transaction
   write on an account bumps that account's revision and takes foreign-key locks on its row,
   so it now waits for the wipe. Without this, a partner whose access the wipe has unwound
   but not yet committed could still commit a transfer from or into the user's account
   after step 6 scanned it; the cascade would then delete that transfer with no correction
   on the partner's side. After the wipe commits, the waiting write fails on the missing
   account. The two-connection test covers exactly this interleaving.
4. Everything else. Any other user row is locked only late, right before its active-budget
   pointer is cleared. `RevokeAccess`, `DeclineAccess` and member removal take the budget lock
   first as well (changed here), so a partner revoking the user mid-wipe waits instead of deadlocking.

Before any of these, a wipe takes one global wipe lock (an advisory lock on PostgreSQL), so
two wipes never run at once: the `deleted` audit rows then become visible in the order of
their timestamps, which is what the billing cursor needs.

The set of budgets is read before it is locked, so it is read AGAIN once the locks are held;
a budget that joined in that window (a shared budget cloned meanwhile) makes the wipe stop
before it changes anything. That ends the attempt: the transaction rolls back and the user
stays marked for the next pass or the next `user:delete`.

### The wipe yields (added 2026-12-08)

Ordinary writers lock the rows the wipe needs in orders that do not agree with each other
(the import queue takes its link and then writes on the account; `ApplyRule`, the AI
assignment, `DeleteTransaction` and a transaction edit take the transaction row and move the
account's revision only at their commit; `LinkAccount` writes the account mapping before it
locks the queued links), so no single wipe order fits them all. Instead, on PostgreSQL, a
top-level wipe backs out when it has to wait, and tries again:

- Right after the global wipe lock (so wipes still queue behind each other under the
  session's own settings), the wipe transaction caps `lock_timeout` at 400 ms for the rest of
  the transaction (`set_config(..., true)`); 400 ms is a ceiling: a shorter timeout the role
  or database already sets is kept.
  Every later lock wait of the attempt, row locks inside foreign-key cascades included,
  fails after at most 400 ms (sooner under a shorter configured timeout) with SQLSTATE
  55P03, and the attempt rolls back whole. 400 ms is below
  PostgreSQL's default one-second `deadlock_timeout`, so in a lock cycle the wipe usually
  times out before the detector picks a victim.
- `Wipe` retries the whole transaction on 55P03, 40P01 (deadlock) or 40001 (serialization
  failure) only, from any statement of a top-level attempt, the wait for the global wipe lock
  included (it fails with 55P03 only under a configured `lock_timeout`), at most 4 attempts, waiting about 200 ms, 600 ms and 1.5 s (with jitter)
  between them outside any transaction. Each attempt re-takes the locks and re-reads the
  mark, so a mark cancelled meanwhile ends `not_marked` and a household release
  `released`. Any other error, an ambiguous connection or commit error included, is
  returned at once. Each retried attempt logs one WARN `deletion: wipe will retry`
  (`user_id`, `attempt`, `err_type`).
- When the attempts run out, the error is returned as before: the daily pass records the
  user as failed (`err_type` = `sqlstate 55P03` or similar), goes on with the next user and
  tries again at its next run; `user:delete` prints the error and can be rerun.
- The `deleted` audit row, the `/admin/deleted-users` feed and the revision writes come from
  the one attempt that committed; the deleted notice is sent once, after that commit.
- A wipe nested in a caller's transaction, the desktop schedule path and SQLite make one
  attempt and set nothing.

These are best-effort guarantees. The other transaction can still occasionally be the one
PostgreSQL aborts (it may have waited longer than the wipe, so its detector fires first, or
a deployment may lower `deadlock_timeout`), and a writer that commits per row (`ApplyRule`)
or pins its idempotency key may not replay cleanly.

### Steps

1. Take the locks above; re-check the user is still marked (a sign-in may have cancelled it).
   An age-based wipe (the job, `user:purge-deleted`) also requires `deletion_marked_at` to be
   the value it selected: a user who signed in and was marked again while the wipe waited
   has a new mark whose period has just started. `user:delete` has no such condition.
   For reason `inactive`, check the household rule here, under the lock: with an active
   connection the mark is cancelled, the transaction commits that and nothing else.
2. Read `lifetimeAccess` = `access_level = full AND access_until IS NULL`, and the email.
3. Unwind sharing, selected by ACCESS ROWS, not by `users_connections` (an access row without a
   connection must not survive as an orphan):
   - every budget the user is a member of: the existing `RemoveMember`, whose
     `removeMemberRecords` deletes the elements, savings rows, account memberships and envelope
     links the member leaves behind (`budgets_elements.external_id` has no foreign key, so the
     cascade alone would orphan them with their plans and comments);
   - every budget the user owns: each member's active-budget pointer is cleared (the budget
     itself goes in step 9);
   - every account grant in either direction: the existing `unwindGrant` (folder placement,
     per-account options, the grant row);
   - invites and connection rows go with the cascade.
   The pairwise `DeleteConnection` is not called: the wipe needs "everything of this user",
   never "everything between these two".
4. Debts on the user's categories in OTHER users' budgets are deleted through the debt
   feature's `Release`, exactly as deleting the category does. `removeMemberRecords` keeps such
   a debt on purpose ("shows again if the category returns"); here the category never returns,
   and `debts.element_external_id` has no foreign key, so without this step the rows stay
   forever.
5. Rows the user wrote into another user's account (`transactions.user_id` = the user,
   `account_id` owned by someone else) stay as they are: a row written into another user's
   account already uses that account owner's categories, payees, tags and labels
   (`checkReferences`, `internal/transaction/usecase.go`). The wipe only reassigns `user_id` to
   the owner of `account_id`, the SOURCE account; everything else (description, date, order,
   amounts, category, payee, tag, labels) is untouched. A transfer the user wrote between two
   other users' accounts follows the same rule. Selection is by these columns alone, so an
   EX-partner's account is covered: a row left with `user_id` = the user would be deleted by
   the cascade.
6. Transfers between one of the user's accounts and another user's account lose their other
   side, so the surviving side becomes a correction on that account:
   - other account -> user's account: an expense on the other account for `amount`;
   - user's account -> other account: an income on the other account for `amount_recipient`.
     A legacy row with a NULL `amount_recipient` gets NO correction: the balance query sums
     `amount_recipient`, so that transfer never counted on the recipient's balance, and an
     income for `amount` would add money that was never there.
   The correction keeps the original's `spent_at` and its position in the day on that side
   (`sort_key`, or `recipient_sort_key` for the recipient side), is authored by the account's
   owner, and its description is "Original transaction deleted: <original description>" (just
   "Original transaction deleted" when empty; truncated to 255). Transfers carry no category,
   payee or tag. Then the originals are deleted (the cascade would remove the second kind and
   only NULL the recipient of the first). Wording of the note is English, like the existing
   account-deleted correction (`internal/account/zero.go`).
7. Custom currencies someone else still uses are MOVED, not deleted. A currency of the user
   referenced by a row another user owns (an account, a budget, a budget element or a debt in
   their budget) gets `user_id` = that owner (the lowest user id when several). If the new
   owner already has a live custom currency with the same code, the moved one arrives
   soft-deleted (`is_deleted = 1`): it keeps resolving for the rows that use it, and the unique
   index on live `(user_id, code)` is not hit. Amounts, rates and rate history are untouched.
   The currency list query (`GetUserCurrencyListView`) shows a foreign custom currency only
   through access rows; it is extended to the currencies used by budgets the caller OWNS
   (budget, element and debt currency) and by accounts the caller owns, so a second surviving
   owner still gets the currency
   and its rates from the API. That also closes the same gap for a budget owner today.
   Why: `currencies.user_id` cascades, `budgets.currency_id` is NOT NULL with `SET NULL` and
   `debts.currency_id` is `NO ACTION`, so the delete in step 9 fails on both engines; and
   `accounts.currency_id` cascades, so a partner's account in the user's currency (prevented
   today only by `EnsureUsable`, not by the schema) would be deleted with all its rows.
8. Rows the cascade cannot reach, deleted or cleared here: `idempotency_keys` and
   `oauth_states` of the user (no foreign key; a request that was already in flight when the
   user was marked can still add one such row after this sweep: it holds ids only and expires
   by age, 90 days and 10 minutes, so no foreign key and no SQLite table rebuild was added
   for it); `applied_category_id`, `applied_payee_id`,
   `applied_tag_id`, `applied_rule_id` on other users' import links that point at the user's
   entities. One exception is accepted: a partner's tap skipped by the user's rule (rules are
   the account owner's) and committed after this clear keeps that rule's id in
   `applied_rule_id`. It is harmless: an owner deleting a rule leaves the same, and no reader
   needs the rule to exist. OAuth apps the user owns are deleted through the authserver's existing delete
   path, which revokes the access tokens of every grant: on an upgraded database an app can
   have grants of OTHER users (migration `20261108000000` gave each app to its earliest
   grantee), the cascade would drop those grants, and their issued bearers, which have no
   foreign key to the grant, would keep working until they expire.
9. `DELETE FROM budgets WHERE user_id = ?`, then `DELETE FROM users WHERE id = ?`. The budgets
   go first on purpose: with the user's own budget in the user's own custom currency, SQLite
   fires the currency's `SET NULL` on the still-present budget and fails, while a fresh
   PostgreSQL happens to delete the budget first. Nothing may depend on that order. The cascade
   then removes the user's accounts with every transaction in them, their comments, categories,
   tags, payees, labels, folders, remaining currencies, recurring templates (including ones on
   other users' accounts, and other users' templates that transfer into the user's accounts),
   imports, options, identities, tokens, OAuth grants and the OAuth apps they own, and the
   code/request tables.
   The notification step (added 2026-12-08) runs between the two deletes of this step, after
   `budgets.DeleteOwned` and immediately before the users row is deleted: every
   `notifications` row of the user and every one about an account the user owns, whoever
   receives it, is deleted by the notification feature's `DeleteForUserWipe` with their `notification_deliveries` FIRST. The
   cascade from the users or accounts row would lock a notification before its deliveries,
   the reverse of the dispatcher, which claims a delivery and then locks its notification: a
   wipe overlapping a dispatch then deadlocked on PostgreSQL (`TestWipe_DispatcherClaimDoesNotDeadlock`).
   It runs after the template and account locks (a recurring post holds its template while it
   rekeys warnings) and after the user row lock, which the API's channel writes (device, link,
   disconnect) take before touching deliveries. The poller's stop, the dispatcher's
   destination removal and the device sweep take no user row; they stay consistent with the
   wipe because they take deliveries before the destination. Destinations and verifications
   still go with the users row's cascade: no delivery references a destination by foreign key.
   The notification worker's reconcile plans its writes from an unlocked listing (create a
   candidate, promote, resolve, retarget, delete a candidate; dismissed rows and rows with
   nothing to change are not in the plan) and, only when the plan is not empty, takes the
   recipient's users row and the accounts the plan writes on (the warning's account, plus the
   new one of a retarget or a created candidate's) with `FOR KEY SHARE`, users first and
   accounts in id order, before any notification row; it then locks each planned row, decides
   again on the locked state and writes only when every account that write needs is in the
   locked set. The wipe holds those rows `FOR UPDATE` from before its notification step until
   it commits, so a reconcile that writes for the wiped user or on one of the wiped user's
   accounts waits for the wipe and then skips what is gone (no users row: nothing is written;
   no account row: its warnings are skipped), instead of promoting or retargeting a warning
   between the step's two deletes. A reconcile with nothing to write takes no lock, and a
   recipient wiped before the reconcile's first read is skipped, not reported as a failure.
   Besides the wipe, an email change also holds the users row at `FOR UPDATE` strength (the
   unique index on `users.email`), so it and a reconcile can briefly wait on each other; it
   takes no notification row, so there is no cycle.
   What remains (the multi-row delivery updates, whose row order inside one statement can
   differ from the wipe's, and the daily purge's stale-candidate delete) is covered by the
   wipe backing out and retrying (see "The wipe yields").
10. Rows of other users that pointed at the user's categories, payees or tags are left with
    those fields empty by the existing `SET NULL`. A test asserts every other user's account
    balance at every date is unchanged by the wipe.
11. Every other user's account changed by steps 3-10 gets its revision bumped once. The
    affected account ids are registered BEFORE the rows change or go (`txrevision.BumpWhere`
    in the step that changes them): after a reassignment or a cascade no predicate finds
    them any more. `txrevision` deduplicates and flushes once before COMMIT.
12. Write the `deleted` audit row (old user id, reason, `lifetimeAccess`, and the email hash
    only when `lifetimeAccess` is true).

What a partner sees: transfers with the user's accounts become corrections on the same dates
(balances on every day, net worth and account order unchanged; the original description kept).
Rows the user wrote into the partner's accounts stay whole, now authored by the partner, but
lose their import link (the user's import source is gone), so a later import of the same bank
data is matched by the matcher, not by the link. A custom currency of the user that the
partner's budget used is now the partner's. A partner's budget recalculates without the user's
accounts and categories, and a debt tracked on one of the user's categories is gone. A debt on
the partner's own element loses the payment splits that came from transactions on the user's
accounts (`debts_payments.transaction_id` cascades), because those payments no longer exist in
the budget; the plan checks how such a debt's balance reads afterwards. All intended -
the same end state as the user disconnecting everyone and deleting everything by hand. Two
partners who share with each other keep everything they share.

### The deleted notice (added 2026-12-08)

The product owner asked for a final email once an account is actually deleted. Settled in three
review rounds:

- **Recipient (D1)**: the address on the user row at wipe time, only when the row's
  `email_verified` is true, both read under the wipe's row lock. Otherwise nothing is sent and
  the wipe goes on. This accepts addresses verified only by the grandfathering migration
  `20260721000000`, installs with verification off (every registration is created verified),
  and an operator's `user:change-email` or a provider's address drift after the mark: the
  notice follows the row's current address. Rejected alternative (review 2): proof bound to
  the mark (self-service) and no notice where no such proof exists (inactive, operator,
  grandfathered). It would leave out exactly the users who did not press a button themselves,
  whom the product owner most wants told, and needs a new column invalidated on every address
  change and cancellation, for a best-effort courtesy email. The message carries no claim about
  who asked and no personal data, and that mailbox already receives the account's reset codes
  and, on the inactivity path, the earlier and more alarming "scheduled for deletion" notice.
- **When (D2)**: once per `Wipe` that ends `deleted` and owned the outermost transaction: the
  daily job and `user:purge-deleted`, and `user:delete`. Never for `not_marked` or `released`,
  never in desktop mode (its schedule erases without `Wipe`, and `user:delete` there sends
  nothing either), and not at all without a deletion sender.
- **Boundary (D3)**: `Wipe` reads `TxManager.InTx` before its own `WithTx`; an unwired port
  counts as nested. Only a top-level wipe sends, after `WithTx` returned, so after the commit.
  A wipe nested in a caller's transaction never sends, whatever that transaction does.
- **Failure (D4)**: best effort, one attempt, no outbox and no retry, with a 30-second context
  deadline (a bound only for transports that honour it; the send is inline, so a slow
  transport delays the next user of a pass). A panic in the transport is a send failure too
  (recovered inside the send, `err_type` = `panic:<type of the value>`, never the value, which
  may quote the address). A failure logs a WARN `deletion: deleted notice
  failed` with `user_id` and `err_type` only, and changes nothing: the outcome, the pass's
  counts, the CLI's result, the `deleted` audit row and `/admin/deleted-users` stay as they
  would be without it. The language is the `users.language` of the same locked state read;
  empty or unsupported reads as `en`.
- **Text (D5)**: `emails.data_deleted` in all 11 catalogues: "Your Econumo account was
  deleted" / "Your Econumo account has been deleted.", then a second paragraph "We hope to see
  you again. Here are the Econumo website and our GitHub repository:" (worded to assume no
  choice by the reader, since the notice also follows inactivity and operator deletions) /
  "This cannot be undone. No action is needed." Anonymous greeting, no code, no link to the
  instance and no "Open Econumo" button; two fixed links, https://econumo.com and
  https://github.com/econumo/econumo, the same on every installation, shown as two buttons
  labelled "econumo.com" and "GitHub"; the preheader is the first sentence only. One
  recipient, no CC.
- **Not included (D6)**: no email to the people the account shared with, no analytics event, no
  setting or opt-out, no change to `/admin/deleted-users`, and no statement about data, backups,
  billing or lifetime access in the email.

### When a wipe fails

Nothing is half-applied. The job logs one ERROR per failed user (user id and an error type,
never the email or the message of a constraint error) and a summary line with the counts of
wiped and failed users; `user:delete` and `user:purge-deleted` exit non-zero (see CLI). The user
stays marked and is tried again. No failure is expected in normal operation: a failing wipe is
a bug in this change or a schema change the guard test missed, which is why it is an ERROR.

### Guard tests

**Schema guard** (both engines). It walks the foreign-key graph from `users` and fails when:

- a foreign key to `users(id)` is not `ON DELETE CASCADE`;
- anywhere in the set of tables a user delete can reach, a foreign key is `NO ACTION`/`RESTRICT`,
  or `SET NULL` on a NOT NULL column, and is not on the handled list. The list today, computed
  from the schema at this revision, is exactly `budgets.currency_id` and `debts.currency_id`,
  each naming the step that clears it (7 and 9). The remaining `SET NULL` keys are on nullable
  columns and are intended;
- an id-like column has no foreign key and is not on the second list, which names for each
  what the wipe does with it: `users_audit.user_id` (kept on purpose), `idempotency_keys.user_id`
  and `.resource_id` (step 8), `oauth_states.link_user_id` (step 8),
  `budgets_elements.external_id` (step 3), `debts.element_external_id` (step 4),
  `import_transaction_links.applied_*` (step 8), `import_suggestions.category_id`/`payee_id`
  and `access_tokens.grant_id` (the row is the user's own and cascades), and the external ids
  of import providers (not Econumo ids).

A new table, key or id column therefore fails the build until someone decides what the wipe
does with it.

`data:import-sqlite` refuses a non-empty target by counting `users`. A target whose last user
was wiped still holds `users_audit` (lifetime entitlements, deletions billing has not polled),
so the check counts that table too.

**Wipe test** (both engines, through `dbtest`). Fixture: the user; a partner with a shared
account and a shared budget each way; an EX-partner holding rows the user wrote; a third user
who shares a budget with both the user and the partner; cross transfers in both directions; a
comment; a debt on the user's category in the partner's budget; a legacy transfer with a NULL
`amount_recipient`; an OAuth app the user owns that another user also has a grant on; the
user's custom currency as
the currency of their own budget, of the partner's budget, of a partner budget element and of
a partner debt. It asserts: the delete succeeds; every other user's balance at every date; the
rows and authors of steps 5-6; the partner budget and debt still resolve their currency; the
partner and the third user still share their budget; no row anywhere names the wiped id except
`users_audit`; `revisionguard` passes.

## Registering again

- The old address is free (the row is gone), so registration creates a NEW user with a new id,
  onboarding, and the normal trial rules.
- Lifetime means `access_level = full` with `access_until = NULL`, as defined in
  `2026-07-19-cloud-monetization-trial-access-design.md` ("paid (one-off / lifetime core)").
  That pair is the whole definition (agreed 2026-11-26): no other condition. It follows that
  a CLI-created user and a `user:set-access full` without a date count as lifetime, and that
  on a server without trials, where the pair is everyone's default, every deleted user is
  recorded as lifetime and leaves an email hash; the re-grant changes nothing there.
  Assumption to confirm with billing before building: a SUBSCRIPTION always carries an
  `access_until`; if billing ever writes `full` + NULL for a subscriber, that
  subscriber would be remembered as lifetime.
- The re-grant: when the address's hash has a `deleted` row with `lifetimeAccess: true` that
  no `lifetime_regranted` row names in `deletedEventId`, the new user gets
  `access_level = full`, `access_until = NULL`, and a `lifetime_regranted` row naming that
  `deleted` row is written in the same transaction, with `ref_id` = that row's id. `ref_id` is
  unique, so the database itself refuses a second claim (two accounts racing, or two legacy
  spellings of one address). The match is by that reference, never by which row is newer: `created_at` has one-second precision, and a wipe and a sign-up can
  share a second. So the same deletion never grants twice: without it, a customer could re-register,
  move the new account to another address, and register the old address again for a second
  lifetime account, without end. Deleting the re-granted account writes a new `deleted` row and
  re-arms it.
- The re-grant needs proof of the mailbox, because the hash is all that ties the new user to
  the old one. It happens at the moment a newly registered account's address is proven: a
  provider sign-up (the provider verified the address), the verification code being confirmed
  when `ECONUMO_EMAIL_VERIFICATION` is on, a password reset completed with its emailed code
  by an account that was still unverified (an already verified account resetting its password
  gets nothing), or an operator command that creates or vouches for the account (`user:create`,
  `user:verify-email`). An EXISTING account that moves to the address by an email change is
  not re-granted: the feature is about registering again, and the operator can vouch with
  `user:verify-email`. A password
  registration with the gate off proves nothing (`NewUser` starts with `email_verified = true`)
  and gets no automatic re-grant. The operator's `user:verify-email <email>` vouches for the
  mailbox and runs the same re-grant, consuming the deletion. `user:set-access` is NOT the
  way: it would leave the deletion unconsumed, ready to grant a second account.
- Trials and time-limited access are never carried over.

## Billing / admin listener

- New `GET /admin/deleted-users?since=<datetime>` on the private admin listener, built like
  `/admin/affiliate-users`: the `deleted` audit rows since the date (`userId`, `deletedAt`,
  `reason`, `lifetimeAccess`), oldest first, with the same composite cursor as
  `ListAffiliateUsers` (`since` plus an after-id): a batch of wipes shares one second, and a
  page that ends inside it must neither skip nor repeat rows. Wipes are serialized and each
  writes its `deleted` row last, so rows appear in cursor order and a forward-only cursor
  misses nothing on one server whose clock does not go back. For a clock that is set back, or app servers whose clocks differ: re-read
  a short overlap and skip ids already processed. Billing polls it and cancels subscriptions
  (separate billing PR). `lifetimeAccess` is there so billing keeps a lifetime purchase instead
  of treating it as cancelled.
- `/admin/user-context` for a wiped user answers the existing 404; a marked user shows additive
  `deletionMarkedAt`, `deletionReason`.
- Open item for the billing PR, not decided here: a re-granted user has full access in Econumo
  under a new id that billing has never seen, so the billing view shows no purchase. Billing
  needs the link from the new id to the old one (the `lifetime_regranted` row has both); the
  field that carries it is designed with the billing change.

## Outside the database

The wipe covers Econumo's database. It does not reach, and the user-facing text must not
promise:

- analytics events (a hashed user id and a synthetic host; never an email or a name);
- what the user sent through the feedback form;
- the mail provider's delivery logs (the deleted notice is sent after the wipe, so a provider
  may keep a delivery record of it);
- billing's own records (billing learns of the wipe from the poll and applies its own rules);
- database backups;
- server logs. Econumo's own log lines carry ids only, with one exception: the console mail
  transport (the default when `MAILER_DSN` is empty) prints each message to stdout with its
  recipient and body, so the deletion code email, the inactivity notice and the deleted
  notice leave the address in the container log (or on the operator's terminal for the CLI).

Browser data: the device that confirms the deletion signs out locally, which clears its
caches. Other devices are signed out by their next refused request, but that path only drops
the token: their cached copy stays in the browser until the next sign-in on that device,
which clears it (checked in the code: `web/src/api/client.ts`, `LogoutPage.tsx`,
`queryPersist.ts`). Clearing on a refused request was not added: the same path serves an
expired session, where it would drop changes still waiting to be sent.

## Daily job

In-process like `currency/rateupdater`, started by `serve`: shortly after boot, then every 24 h,
single-flight. Order: release `inactive` marks the household rule no longer allows, wipe
expired marks (skipped when `ECONUMO_USER_DELETION_DAYS` is 0), then inactivity marking. The
release runs first so a partner who came back saves the other before any wipe is tried. Each
user is independent; a failed release or inactivity mark logs a WARN with the user id (never
the email) and continues, a failed wipe logs an ERROR (see "When a wipe fails").
`user:purge-deleted` runs the release and the wipe step by hand, with the same age rule: at 0
the release still runs and only the wipe is skipped.

## Desktop app

The desktop app (spec `2026-12-02-desktop-profiles-design.md`) sends no email and has no
operator, so its "Delete my data" deletes at once (product owner's decision, 2026-12-05):

- `config.ApplyDesktopMode` forces `ECONUMO_INACTIVE_USER_MONTHS=0`,
  `ECONUMO_USER_DELETION_DAYS=0` and an empty exclusion list: no inactivity marks (they need an
  emailed notice), and nothing waits for a timed wipe. The daily job runs and finds nothing.
- `request-user-deletion` answers only the user's own session (kind `session`): a personal or
  OAuth token gets a 403 (`auth.invalid_credentials`) and no code, because the code is the proof
  for an immediate wipe and a passwordless profile has no other gate. It checks the password
  only when the profile has one, sends no email, stores the request already confirmed
  (`confirmed_at` read under the row lock) and returns `{"code"}`. On a server any full-scope
  credential may call it as before (the emailed code is the gate), the field is never filled
  and the response stays `{}`.
- `schedule-user-deletion` keeps every check, refusal and counter of the server flow, but takes
  the wipe's locks (`LockWipes`, the budget rows, `LockRowForWipe`) and, after the mark (its
  `deletion_marked` audit row included), runs the wipe's tail (`eraseMarked`, shared with
  `Wipe`) in the same transaction. A failure rolls everything back: no mark, the confirmed
  request and the session stay, and the call may be repeated. The household rule does not
  apply (it is for inactivity marks).
- The request's `Idempotency-Key` row is written by the request's commit hook inside the
  wipe's own transaction, after its work (after `Erase` deleted the user's keys). The
  idempotency store's `DeleteByUser` (wipe step 8) therefore also deletes the user's rows again
  in a `BeforeCommit` hook, which runs after the commit hook and right before COMMIT, and only
  while no `users` row with that id exists (a hook survives a rolled-back savepoint, so an
  undone nested wipe never takes a living user's keys). A wrong code or a failed wipe rolls the
  transaction back, so its key was never recorded and can be sent again. The window-passed
  refusal is the exception: it commits (the stale request row is deleted, the key recorded with
  it) and answers 400, and the middleware then releases the key as for any non-2xx. Server
  callers of the wipe (CLI, daily job) carry no key; the hook only repeats an empty DELETE.
- The route extends its own write deadline to 5 minutes (`middleware.ExtendWriteDeadline`),
  matching the page's wait, so a wipe that outlasts the server's 60-second write timeout still
  answers.
- "Deleted" means deleted from the database. The desktop app keeps the backups of its last 7
  starts (`backups/` in its data folder); backups made before the deletion keep the user's data
  until newer ones replace them, or until the files are removed by hand.
- `confirm-user-deletion` is unused on desktop. `user:mark-deleted` / `user:delete` keep
  working on a desktop database, and opening a marked profile cancels its mark like a sign-in.
- The page skips the code step when the response carries a code, keeps the required download,
  says the data is deleted right away, and lands on the profile screen with
  "Your data was deleted." (`reason=data-deleted`, shown by the profile screen and by the
  sign-in page in any mode; `deletion-scheduled` also shows it in desktop mode, where the
  interceptor's clean-up after a lost response still lands). The page's last-step wording, the
  timeout (5 minutes) and the error rules follow the server's answer: a request that returned a
  code makes the flow immediate even if the page's own config said server. Only the app's own
  500 means the transaction rolled back: HTTP 500 with the JSON exception envelope
  `{"success":false,"message":...,"code":0}` (plus `exceptionType` on the panic path) and no
  `errors` key, which every handled error carries. It clears the tap's clean-up flag like a
  refusal and keeps the step; any other 5xx, another body, or no response keeps the flag. An expired or
  invalid code returns to step 1 with "This took too long. Continue again to delete your data.".

## Rules this change must follow

Regression plan items, a `METRICS` key, `useOnline`, i18n parity in 11 catalogues (UI, the
Inbox row, the inactivity email, error codes), `docs/full.env.example`, apiparity goldens for
the new routes and the additive `deletionMarkedAt`, mcpparity goldens for `list_connections`,
both migration engines, the wipe and guard
tests on both engines, the PostgreSQL lock-order test, revisionguard, slog with ids only,
comment rules.

## Approaches considered

- **Wipe**: unwind sharing, then delete the `users` row and let the database cascade (chosen; a
  new table that cascades from `users` is covered automatically, and the schema guard catches
  the keys that do not) vs keeping the row as a tombstone and deleting root tables in code (an
  explicit list that must grow with the schema).
- **Partner rows**: rows written into partner accounts reassigned to the account owner,
  cross-user transfers replaced by same-date corrections (chosen; balances right on every day,
  no schema change) vs one correction per account dated today (past balances shift) vs
  converting each cross-user row in place vs dropping the foreign key on `transactions.user_id`
  (SQLite table rebuild, "Deleted" author handling).
- **Unwind first** (chosen) vs relying on the cascade alone: budget elements point at
  categories and tags without a foreign key, so only the existing member-removal code cleans
  them. **By access rows** (chosen) vs calling delete-connection per connected user: the
  pairwise path is the one with the three-user bug, and it misses access rows that have no
  connection.
- **A custom currency others still use**: move it to that owner (chosen; one UPDATE, numbers
  and rates keep their meaning) vs switching the partner's budget, elements and debts to
  another currency (every plan and debt amount silently changes meaning) vs copying the
  currency per owner (rate history to copy, three tables to repoint).
- **Lifetime memory**: generic `users_audit` table (chosen) vs a dedicated lifetime table. The
  audit table also records the history and takes future events. **One-time re-grant** through a
  `lifetime_regranted` row (chosen; no mutable state, the newest row decides) vs a `used` flag
  on the `deleted` row.
- **Email hash**: only on lifetime rows (chosen) vs on every event (a deleted free user would
  stay testable against an address list forever, for no feature).
- **Inactivity and households**: never mark or wipe a user connected to an active user
  (chosen; one join, checked at marking, daily and inside the wipe) vs counting only partners
  who share an account or budget (more precise, a larger query, and wrong on the unsafe side
  when a share is missed) vs counting other users' writes into the user's accounts and budgets
  as activity (an activity write on every partner write) vs marking anyway and relying on the
  Inbox notice (the partner can only watch).
- **Subscription cancel**: billing polls `deleted-users` (chosen) vs Econumo calling billing.
- **Scheduling**: in-process daily job + CLI (chosen) vs host cron; the image has no cron.

## Calls made by the designer, for review

- Passwordless users confirm with the code alone.
- The inactivity notice must be sent before the mark is written; a failed send retries daily.
- Sharing is unwound at wipe time, not at marking, so a cancelled mark loses nothing.
- Marking revokes PATs and OAuth grants too; cancelling the mark does not bring them back.
- `user:delete` refuses unmarked users (run `user:mark-deleted` first).
- Recurring templates the user made on partners' accounts are deleted with the user, and so
  are partners' templates that transfer into the user's accounts.
- Correction description is English, like the existing account-deleted correction.
- AGREED 2026-11-26: a user connected to an active user is neither marked nor wiped for
  inactivity. Mine, on top of that: a marked partner does not count as active; direct
  connections only (A-B-C with only C active protects B, not A); `user:delete` obeys the rule
  too, and the operator's override is `user:mark-deleted` first.
- NEW: connected users see an Inbox row while a user is marked, without a date. It tells a
  partner that the user asked for deletion. Alternative: no notice at all.
- NEW: the email hash is kept only for deleted lifetime customers.
- NEW: the lifetime re-grant works once per deletion and needs proof of the mailbox; a
  password registration with the verification gate off gets none.
- NEW (replaces "partner debts move to the budget currency"): a custom currency someone else
  still uses moves to that owner.
- NEW: debts on the user's categories in partners' budgets are deleted, as a category delete
  does.
- NEW: the activity stamp has day precision (one conditional write per user per day).
- NEW: the delete-connection three-user bug is fixed in this change.
- NEW (second review): switching inactivity off releases every `inactive` mark.
- NEW (second review): eligibility adds one day to the threshold, for the stamp's precision.
- NEW (second review): existing users are backfilled with the migration time, not token use.
- NEW (second review): with the verification gate off, `user:verify-email` is the operator's
  way to re-grant lifetime access; `user:set-access` is not.
- NEW (second review): the deletion dialog says the CSV leaves out accounts deleted earlier.
  Alternative: an export that includes them.
- NEW (second review): `ClearActiveBudget` is fixed to write only the option.
- AGREED 2026-11-26: lifetime is `full` with no end date and nothing else. A reviewer asked to
  exclude servers without trials; declined.
- NEW (second review): the single inactivity email is best effort (a crash between send and
  mark can repeat it). Alternative: a stored delivery state.
- NEW: a failed wipe is an ERROR in the log and a non-zero CLI exit; there is no stored
  failure state.

## Left to the builder

Package layout of the wipe, code length/expiry reuse, job jitter, email and Inbox copy, the
exact password rate-limit scope, how the wipe reaches the member-removal, grant-unwind and
debt-release code across features (ports and glue, all on the wipe's transaction).

# Marketing contacts sync (Econumo → billing → Resend)

## Intent

Dmitry runs marketing campaigns for the hosted Econumo (app.econumo.com) from Resend
Broadcasts. Resend needs the user list with enough fields to segment it: who the user is,
whether they still use the app, whether they pay, which language to write in. Today the
data lives only in Econumo's database and billing's database.

The billing service already talks to Econumo's private admin listener and knows who pays,
so billing owns the sync: it pulls users from Econumo, adds its payment facts, and keeps
contacts in Resend up to date on a schedule. Nobody uploads files by hand.

## Goals

- A private admin endpoint in Econumo that lists every user with the fields marketing needs.
- A billing worker that keeps Resend contacts in step with Econumo, daily.
- Unsubscribes made in Resend are never undone by a sync.
- Contacts of users who left (deleted, deactivated, changed email) are removed, keeping their opt-outs.

## Non-goals

- No marketing opt-out inside Econumo (decided: opting out happens only through Resend's
  unsubscribe link). No new user option, no Settings UI, no i18n.
- No Resend → Econumo write-back (webhooks).
- Nothing for self-hosted instances: the endpoint lives on the admin listener, which only
  exists when `ECONUMO_ADMIN_PORT`/`ECONUMO_ADMIN_TOKEN` are set; billing is the only caller.
- No campaign content, templates or broadcasts.

## Anti-goals

- A sync that re-subscribes someone who unsubscribed.
- A sync that deletes or rewrites Resend contacts billing did not put there.
- Leaking PII into logs (emails, names): log counts and ids only, on both sides.

## Approaches considered

1. **CLI command writing a CSV, uploaded by hand.** Simplest, no Resend dependency, but a
   monthly manual chore, no payment status, and deleted users linger in Resend.
2. **Econumo pushes to Resend itself.** No files, but puts marketing plumbing and a Resend key
   into the binary self-hosters run, and Econumo does not know who pays.
3. **Billing pulls from Econumo's admin listener and syncs Resend** (chosen). Billing already
   has the admin client, token and background workers, and it alone knows paid status.

## Econumo side

`GET /admin/marketing-users` on the private admin listener (`internal/admin/api/routes.go`),
same auth and envelope as `/admin/affiliate-users`.

- Query: `afterUserId` (optional, a valid id; keyset cursor), `limit` (optional, 1-500,
  default 500). Ordered by `users.id`. A page shorter than `limit` is the last.
- Returns every user, active or not; the caller filters. Each item:

  | field | source |
  |-------|--------|
  | `userId` | `users.id` |
  | `email` | `model.NormalizeEmail(users.email)`: canonical even for a legacy spelling kept on a collision |
  | `name` | `users.name` |
  | `language` | `users.language` |
  | `isActive` | `users.is_active` (int 0/1, like other flags) |
  | `emailVerified` | `users.email_verified` (int 0/1) |
  | `accessLevel` | effective level against the clock, as `/admin/user-context` reports it |
  | `accessUntil` | `users.access_until`, frozen layout or `""` |
  | `createdAt` | `users.created_at`, frozen layout |
  | `lastActiveAt` | `last_used_at` of the user's newest `session` token (one ordered `LIMIT 1` lookup per user), frozen layout or `""` |
  | `onboarding` | `completed`, `in_progress`, or `""` when the option is absent (accounts that predate onboarding) |

- `lastActiveAt` comes from session tokens because `users.last_active_at` does not exist on
  `main` yet (it arrives with #513, account deletion). Whichever of the two PRs merges second
  switches the query to `COALESCE(users.last_active_at, <session max>)`. Session rows are
  purged with expired tokens, so a long-absent user may show `""`; that reads as "not seen
  recently", which is the right segment anyway.
- sqlc queries for both engines; the engine-adapter repo pattern; route registered in
  apiparity-style guards if the admin surface has them (check `internal/admin` tests); one
  operation log attr with the row count.
- Tests: handler validation (bad cursor, bad limit), paging across two pages, field mapping
  including inactive and unverified users and the three onboarding states, both engines via
  `dbtest`.

## Billing side

### Econumo client

`econumo.Client` gains `MarketingUsers(ctx, afterUserID string, limit int) ([]MarketingUser, error)`
in `internal/econumo` (HTTP implementation next to `UserContext`).

### Plan status

Derived for each user, in this order, from billing's own tables (user as beneficiary) and
the Econumo fields:

- `lifetime`: a paid, unrefunded lifetime purchase.
- `subscriber`: a subscription whose status keeps access (`active`, `past_due`, `trialing`
  if Paddle reports it).
- `former`: paid at some point, none of the above now (cancelled, refunded, expired).
- `trial`: never paid, `accessLevel` is `full` and `accessUntil` is after the run's now.
- `none`: anything else (never paid, readonly, permanent full access or an expired trial).

Paid status comes from the same rules that grant access (`repo.Access`), so a refunded
subscription whose row still reads active is `former`.

### Resend client

A small stdlib HTTP client with an API key, like `internal/econumo/http.go`. Per-contact
calls, not the CSV import: the import's handling of an omitted `unsubscribed` column and of
property columns is not documented well enough to bet opt-outs on. The builder confirms each
call's exact shape against https://resend.com/docs/api-reference before coding it:

- create contact (`email`, `first_name`, `properties`, segment if configured, `unsubscribed`
  only when forcing an opt-out, see below), returns the contact id;
- update contact by id (`first_name`, `properties`; never `unsubscribed: false`);
- get contact by id (to read `unsubscribed`);
- delete contact by id; a 404 counts as done.
- add contact to segment; list and create contact properties (custom properties must
  exist before a contact uses them; a managed key with a non-string type stops the run).
- Creating an email that already exists in Resend: the existing contact is adopted only
  when its `user_id` property is this user's id (billing created it earlier and lost the
  row). Any other existing contact is left untouched and counted as a conflict.
- Every request carries a `User-Agent` (Resend refuses requests without one).
- Rate limit: 10 req/s per team. The client paces itself (about 1 request per 600 ms) and
  retries 429/5xx with backoff; other 4xx fail that contact, not the run.

### Sync worker

`internal/marketing` (name is the builder's call), a ticker worker started like
`internal/grants`. Runs once a day (and once shortly after boot), only when the Resend key is
configured; otherwise it never starts.

Billing tables (new migration):

- `marketing_contacts (user_id PK, email, resend_contact_id, payload_hash, segment_id, synced_at)`:
  the contacts billing manages. Only contacts recorded here are ever updated or deleted,
  and one contact id belongs to one user.
- `marketing_optouts (email_hash PK, created_at)`: sha256 of the normalized email of every
  contact that was unsubscribed when billing deleted it, plus the user's new address on an
  email change once that address is verified.
- `marketing_optout_users (user_id PK)`: the same opt-out keyed by account, so it follows
  the user across email changes made while they were ineligible.
- An opt-out is released when a removal reads the contact as subscribed again (the person
  resubscribed in Resend).

Each run:

0. Runs hold a Postgres advisory lock, so two billing instances never sync at once.
1. Page through `/admin/marketing-users` until a short page. Any error, or a `data: null`
   page, ends the run with no writes to Resend.
2. Eligible = `isActive = 1` and `emailVerified = 1`. Two eligible users sharing one
   address are both skipped for creates and updates that run.
3. Payload per eligible user: `email`, `first_name` (the user's name, whole), properties
   `user_id`, `language`, `access_level`, `access_until`, `plan`, `created_at`,
   `last_active_at`, `onboarding` (all strings; dates `YYYY-MM-DD`, empty when unknown).
4. Removals first (so an email change frees the address before it is re-created):
   a tracked row whose user is no longer eligible, no longer returned, or whose email
   changed → get the contact (a missing `unsubscribed` field is an error, not "subscribed");
   if `unsubscribed`, record the opt-out; delete the contact unless another row points at
   it; delete the row.
   **Mass-removal guard** (true deletions only; email-change replacements always run): if
   deletions would exceed 10% of tracked rows and more than 5, or cover every tracked row
   when more than 5 are tracked, skip them and log an ERROR. `RESEND_ALLOW_MASS_REMOVAL=true`
   approves the batch that tripped the guard: the flag is consumed at once, and later runs
   may finish that same set of users, while any other mass deletion is guarded again.
5. Upserts:
   - no tracked row → create; `unsubscribed: true` when the email's hash or the user id has
     an opt-out, otherwise the field is omitted; record the row.
   - tracked row with an unchanged `payload_hash`, synced within 7 days, and properties not
     just recreated → nothing.
   - tracked row with a changed payload → update by id (a 404 means someone deleted it in
     Resend: create it again right away, a deletion in Resend is not an opt-out). Store the new hash.
   - when `RESEND_SEGMENT_ID` differs from the row's `segment_id` (a failed join, a switched
     segment), join the segment and store it on success.
6. Log one line: counts (pulled, eligible, created, updated, unchanged, removed, failed,
   removals_skipped), duration. No emails.

A run that fails midway is safe to repeat: rows are written per contact as each call
succeeds, and deletes treat 404 as done.

### Configuration

Billing env, documented where billing documents its env (`.env.example` / README):
`RESEND_API_KEY` (enables the worker; must be a full-access key, a sending-only key gets
401 `restricted_api_key`), optional `RESEND_SEGMENT_ID`, and `RESEND_ALLOW_MASS_REMOVAL`
(one-shot approval, see the guard).

### Tests

Fake Econumo and fake Resend (httptest) driving whole runs: first sync creates each eligible
contact with the right fields and no `unsubscribed`; an unchanged second run makes no Resend
calls; a deactivated user's contact is removed, and if it was unsubscribed its opt-out is
kept and a later re-create sends `unsubscribed: true`; an email change keeps an opt-out; a
contact billing does not track is never touched; an Econumo error makes no Resend writes;
the mass-removal guard; pagination; plan derivation for each state; 429 retry.

Before the first production run, run once in a separate Resend team with a separate
billing database: contacts are global to a team, so a throwaway segment does not isolate
the test.

Known gaps, accepted: Resend topic opt-outs are not carried across a replacement (no topics
are used); an unsubscribe landing between the removal's read and its delete is lost (needs
Resend webhooks); a contact deleted by hand in Resend comes back on the next sync.

## Delivery

Two PRs, Econumo first (billing's client depends on the endpoint):

1. econumo: `feature/marketing-contacts-sync` — endpoint, queries, tests, this spec.
   No user-observable change, so `docs/regression-test-plan.md` and analytics are untouched.
2. billing: worker, Resend client, migration for `marketing_contacts`, config, tests.

## Left to the builder

Package and type names and how the worker is wired into billing's server start.

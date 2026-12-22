# App data deletion on uninstall

## Problem

Uninstalling an embedded app ends its access in Econumo (approval, codes, grants and tokens
go, a user app's client row is deleted), but the app's own server keeps whatever it stored
about the user: checklists, reports, a copy of the profile, sealed refresh tokens. Nothing
tells the app that the user left. Example: a user with three checklists in a checklist app
uninstalls it from Settings > Apps; the lists stay in the app's database for good, and so do
the user's name and avatar it copied from Econumo.

Goal: Econumo asks the app's server to delete the user's data, reliably, and nobody else can
make that request in Econumo's name.

## Constraints that shape the design

- User-installed apps are public OAuth clients: no secret. Official apps may be either.
- Econumo has no signing key or JWKS today; key management only for this is heavy.
- Uninstall revokes every token of the user's app grants in the same transaction, so the app
  cannot confirm with its own token.
- A user app's client row is deleted on uninstall; what the app confirms against must outlive
  `DeleteClient`.
- No network call inside `invalidateApp`'s locks, and uninstall must succeed while the app is
  down: the request is stored and delivered later, with retries.
- Apps key their data by (issuer, Econumo user id) (`docs/apps.md`, Identity). A multi-tenant
  app installed by address has a different client id on every Econumo and for every user.

## The app's side (the standard)

### Opting in

A new optional manifest field, not a permission (like `offline`):

| Field | Rules |
|---|---|
| `dataDeletion` | a path on the app's origin where Econumo posts data deletion requests: the path rules of `logo` (it may lie under `/.well-known`), and no `?` or `#` |

An app without it gets nothing posted. Adding, changing or removing it needs no new approval.

### The request

```
POST <origin><dataDeletion>
Content-Type: application/json

{"econumo": 1, "type": "delete-user-data", "issuer": "https://econumo.example.com",
 "clientId": "0193…", "token": "<base64url, no padding, of 32 random bytes: 43 characters>"}
```

The body names no user: the app learns who from the confirmation, so a forged body proves
nothing.

### Confirming

Before deleting anything, the app confirms the token:

```
POST {issuer}/oauth/app-data-deletion
Content-Type: application/x-www-form-urlencoded

token=…&client_id=<clientId from the body>
```

Rules for the app:

- Confirm only at an issuer it already signed a user in at (an app serving one Econumo: its
  configured issuer, compared exactly; a multi-tenant app: a list of issuers kept apart from
  its user rows, so deleting an issuer's last user does not make the next retry unknown).
  Never at an issuer it has never seen: that would let anyone make the app's server post to
  an address of their choice. No redirects, an HTTPS issuer (plain `http://` only on
  loopback), a short timeout, and a multi-tenant app connects through a guard that refuses
  private addresses at connection time (DNS can change after the sign-in).
- 200 `{"id": "…", "user_id": "…", "origin": "https://checklists.example.com",
  "reason": "uninstalled" | "user_deleted", "requested_at": "2026-12-21T10:00:00Z"}`.
  The app checks `origin` equals its own origin exactly; anything else is refused. This is
  what stops a relay: a malicious app that receives a genuine token when a user uninstalls
  it, and forwards the body to another app, gets the malicious app's origin back.
- 400 `{"error": "invalid_request"}` for an unknown, finished or replaced token, a
  `client_id` that does not match, or a malformed form (one answer for all). 429 when
  throttled: answer the request with a non-2xx, Econumo retries. 404 while the OAuth server
  is off, as `/oauth/token`. Fields only from the form body, as `/oauth/token`.
- The token is usable only while that attempt is in flight: Econumo issues a new one for
  every attempt and kills the old one when the attempt ends.

### What the app does

1. Confirm. Then, in one transaction, delete the user's sessions, stored tokens, profile copy
   and what they own. Econumo signs the user in to the app again only after the request is
   finished (see Reinstall), so everything the app holds for the user at that moment is
   older than the uninstall. What the user owns is the
   app's call; data others share follows the app's rules (the checklist app deletes lists
   the user owns, members included, and removes the user from lists they only joined).
   Background work for the user stops or finds the user gone.
2. Answer 2xx only after that transaction committed, also when there was nothing to delete.
   Econumo counts a 2xx as done only when the token was confirmed during that attempt; a 2xx
   without a confirmation is retried, as is any other answer or none within 30 seconds.
3. The same `id` may arrive again (a retry after a lost answer); deleting twice is not an
   error.

## Econumo's side

### Who gets a request

An app has **connected** a user once it exchanged a code for them: only then does it know who
they are. A new column `oauth_app_installs.connected_origin`, set to the approved origin by
every successful authorization-code exchange of an app grant (in the exchange's
transaction) and never cleared by revocation, approval loss or `consent_required`. A request
goes out only while it equals the app's current origin: an official app moved to a new
address, which the user never opened there, learns nothing about them (the old address gets
nothing either: Econumo does not keep its manifest; documented as an operator's migration
duty). The migration backfills it for rows whose user has an app grant
(`oauth_grants.approval_id` set, revoked or not) of that client: `approved_origin` for approved
rows (an official app's only by a grant of the current approval), a user app's `app_origin` for its `consent_required` rows, which keep no origin (a user
app never moves; an official app's move is what resets its rows, so they stay NULL). Accepted: every approval mints a new id, so a user who approved an official app again at the
same address and has not opened it since is left NULL and is not asked; the next open sets it.

| Event | Request |
|---|---|
| The user uninstalls an app with a connected install row, and the row was not already `uninstalled` | yes, `reason: uninstalled` |
| An app the user never connected (an official app installed by the operator and never opened, a row from the upgrade, an install never approved) | no: the app never learned who the user is |
| The user's account is wiped (`user:delete`, timed deletion, desktop deletion) | yes, `reason: user_deleted`, for every connected install row that is not `uninstalled`, apps the user owns included |
| Deletion mark (cancelable), revoke under Connected apps, `app:disconnect`, reclaim, deactivate, a permission change, an approval lost | no: the user can come back to their data |
| Operator `app:delete` | no: the operator runs the app and decides about its data |

Only an app whose stored manifest has `dataDeletion` at the event gets a request, at its
address at the event.

### Storage

New table `oauth_app_data_deletions` (one migration per engine, version above every released
one):

| Column | |
|---|---|
| `id` | TEXT PK, UUIDv7 |
| `client_id` | TEXT, no foreign key (a user app's client is deleted with the uninstall) |
| `user_id` | TEXT, no foreign key (it must outlive the wipe; on `wipeguard`'s handled list) |
| `issuer` | the server's issuer at the event |
| `origin` | the app's origin at the event |
| `url` | origin + `dataDeletion` at the event |
| `reason` | `uninstalled` / `user_deleted` |
| `token_hash` | hex SHA-256 of the live attempt's token; `''` between attempts |
| `confirmed` | 0/1, set by a confirmation of the live token |
| `attempts` | INTEGER, counted when an attempt is claimed |
| `next_attempt_at` | datetime, `created_at` at first |
| `claimed_until` | datetime, `created_at` at first |
| `created_at` | datetime |

Rows are written in the event's transaction: inside `UninstallApp`'s `after` hook (the prior
state read under the locks, so a repeated uninstall adds nothing), and for a wipe by a new
authserver method run as the first app step of the wipe, before `DeleteAppsOwnedBy` and the
user-row cascade remove the rows it reads. A row is deleted when delivered or given up.

### Delivery

A dispatcher in `authserver`, started once the public listener is bound (a confirmation
must be able to arrive), ticks every 30 seconds:

1. Always (also while apps or the OAuth server are off): delete rows older than 30 days with
   a warning log; while the OAuth server is on, also rows whose `issuer` is no longer its
   issuer (while it is off there is no issuer to compare, so nothing else goes).
2. Only while the OAuth server and `ECONUMO_APPS` are on: passes of up to 10 rows on up to 4
   workers; a pass that used all 10 is followed by another at once. Each worker claims one
   due row (`next_attempt_at <= now AND claimed_until <= now`; the fewest attempts first, then
   the earliest `next_attempt_at`, so a failing app cannot hold back first attempts) right
   before its own send by writing a new
   `token_hash`, `confirmed = 0`, `attempts + 1` and `claimed_until = now + 2 min` in one
   conditional update. The token hash is the lease: every later write is conditioned on it,
   so a stale worker can neither rotate a newer attempt's token nor finish or reschedule it.
3. POST with a 30-second limit, no redirects, the answer read up to 64 KB and discarded.
   The client: the `safefetch` guard unless the client still exists, is an official app now
   and its current origin equals the row's (decided at send time, so an operator's deletion,
   an address change or a user app made official never trusts an address the operator did
   not register); the scheme policy of the manifest fetch, `ECONUMO_APPS_ALLOW_HTTP` included
   (the app's tokens already travel the same way under that setting).
4. 2xx and `confirmed = 1`: delete the row. Otherwise: `token_hash = ''`,
   `claimed_until = now`, `next_attempt_at` from the schedule 1 min, 5 min, 30 min, 2 h,
   6 h, then every 12 h. After the 15th attempt the row is deleted with a warning log.
   A crash mid-attempt leaves the lease to expire; the attempt was already counted.
5. Logs carry the deletion id, `client_id`, attempt and the status code or the class of a
   network error (a static string, never the `url.Error` text, which holds the URL).
   Never the token, the URL or the user id.

Confirming (`/oauth/app-data-deletion`, public, a form like `/oauth/token`) answers 200 for a
row whose `token_hash` matches, whose `claimed_until` is still ahead and whose `client_id` is
the one sent, and sets `confirmed = 1`. It is throttled per caller address (own limiter, not
shared with the token endpoint). It works whatever the app's state (an excluded issuer,
installing by address off, the client deleted).

### Reinstall

A request is never cancelled. While the user has an open request for an origin,
`issue-app-code` for any app at that origin refuses with the coded
`authserver.app_data_deletion_pending` ("This app is still deleting your earlier data. Try
again in a few minutes."), and the shell shows that text where the frame would be. So a
deletion always finishes before the app can sign the user in again, and the app never has to
tell old data from new. Installing and approving again stay allowed. The dispatcher is woken
right after an uninstall commits, so a reachable app is done within seconds; an app that
cannot be reached cannot be used anyway, and the block ends when the request is given up.
A sign-in that completed before the uninstall but writes the app's user row after the
deletion leaves only a profile copy with revoked tokens (the exchange happens before the
uninstall commits, the request is sent after it, so the window is the app's own write after a
completed exchange). Accepted: the tokens are dead, Econumo's API refuses them, and the app's
next refresh marks the user for a new sign-in.

### User interface

My call: uninstalling always asks the app to delete; no choice. The uninstall confirmation
adds, for an app with `dataDeletion` (new `AppView.deletesData`): "{name} will also be asked
to delete the data it keeps about you." The account deletion screen adds: "Apps you connected
are asked to delete the data they keep about you." (11 locales each.)

### Declined review points

- A stale tab's uninstall uninstalling a newer install: the uninstall already acts by app id,
  and the user's click on Uninstall for that app is the intent whatever the tab's age; the
  `Idempotency-Key` stops replays.
- Tracking every origin an app ever had: an official app's address change is the operator's
  migration; the request goes to the app's address at the event.
- A warning that changed between loading the dialog and the click: the window is one daily
  refresh, and the user chose to remove the app either way.

- Plain `http://` delivery under `ECONUMO_APPS_ALLOW_HTTP`: that setting already sends the
  app's codes and access tokens in plain text on the home network; the deletion token reveals
  less than those.
- Two installs at one origin (a user app installed before the operator registered the same
  address as an official app): removing either asks for deletion of the data both share.
  Installing an official app's address already resolves to the official app, so this needs
  an operator change after the fact.

## Companion work

- `econumo/skills`, `build-econumo-app`: the field, the request, confirming and its checks,
  the sign-in block, the 2xx rule.
- `econumo/econumo-apps`: the confirm call in `internal/econumo`, the handler in
  `internal/econumoapp`, the user deletion in `appauth`;
  Checklists removes memberships and assignments that have no foreign key; Share and
  Checklists declare `dataDeletion`.

## Out of scope

- Signed (JWT) requests and a JWKS endpoint.
- Telling the app about revocations that keep the install.
- A per-user choice to keep the app's data.

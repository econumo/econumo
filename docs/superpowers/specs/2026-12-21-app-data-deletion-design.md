# App data deletion on uninstall

## Problem

Uninstalling an embedded app ends its access in Econumo (approval, codes, grants and tokens
go, a user app's client row is deleted), but the app's own server keeps whatever it stored
about the user: checklists, reports, cached profile, sealed refresh tokens. Nothing tells the
app that the user left. Example: a user with three checklists in a checklist app uninstalls
it from Settings > Apps; the lists stay in the app's database for good, and so does the
user's name and avatar it copied from Econumo.

Goal: Econumo asks the app's server to delete the user's data, reliably, without letting
anyone else make that request.

## Constraints that shape the design

- User-installed apps are public OAuth clients: no secret. Official apps may be either.
- Econumo has no signing key or JWKS today; adding key management only for this is heavy.
- Uninstall revokes every token of the user's app grants in the same transaction, so the
  app cannot be told "use your token to confirm".
- A user app's client row is deleted on uninstall; whatever the app verifies against must
  outlive `DeleteClient`.
- No network call may run inside `invalidateApp`'s locks, and uninstall must succeed while
  the app is down: the request is persisted and delivered later, with retries.
- An address a user installed is fetched only through `internal/infra/safefetch` (the same
  policy as the manifest fetch, `ECONUMO_APPS_ALLOW_HTTP` included); an official app's
  address is trusted.
- Apps key their data by (issuer, Econumo user id) (`docs/apps.md`, Identity).

## The app's side (the standard)

### Opting in

A new optional manifest field, not a permission (like `offline`):

| Field | Rules |
|---|---|
| `dataDeletion` | a path on the app's origin where Econumo posts data deletion requests; the path rules of `logo` (may lie under `/.well-known`) |

An app without it gets nothing posted. Adding, changing or removing it needs no new
approval. The stored manifest's value at the moment of the event is used.

### The request

```
POST <origin><dataDeletion>
Content-Type: application/json
User-Agent: Econumo/<version>

{"econumo": 1, "type": "delete-user-data", "issuer": "https://econumo.example.com",
 "clientId": "0193…", "token": "<43 characters>"}
```

The body names no user. The app learns who from the confirmation, so a forged body proves
nothing.

### Confirming

Before deleting anything the app confirms the token at the issuer named in the body, but
only if that issuer is one it works with (its own `ECONUMO_URL`, or its `issuers` list):

```
POST {issuer}/oauth/app-data-deletion
Content-Type: application/x-www-form-urlencoded

token=…&client_id=<its client id>
```

- 200 `{"user_id": "…", "reason": "uninstalled" | "user_deleted", "requested_at": "2026-…Z"}`:
  the request is genuine and still open.
- 400 `{"error": "invalid_request"}`: the token is unknown, already answered, replaced by a
  newer attempt, given up, or belongs to another `client_id` (one answer for all, so the
  endpoint reveals nothing). 404 while the OAuth server is off, as `/oauth/token`.
- No client authentication: a user app has no secret and may have no client row any more.
  The token (32 random bytes) is the proof; Econumo stores only its SHA-256. Matching
  `client_id` stops a malicious app from relaying a token it received to another app's
  endpoint: the other app sends its own `client_id`, which does not match.
- Rate limited per client id (own limiter).

### What the app does

1. Check the issuer, confirm, then delete the user's data for (issuer, `user_id`): their
   sessions, stored tokens, profile copy and everything they own. What the user owns is the
   app's call; data others share with the user follows the app's own rules (the checklist
   app deletes lists the user owns, members included, and removes the user from lists they
   only joined).
2. Answer 2xx only after the deletion committed (also when there was nothing to delete).
   Any other answer, or none within 30 seconds, is retried.
3. Confirm before answering: the token stops working once Econumo has the 2xx, and each
   retry carries a new token.
4. A request is idempotent: deleting a user twice is not an error.

## Econumo's side

### When a request is made

| Event | Request |
|---|---|
| The user uninstalls an app they have an install row for (official app) or own (app installed by address) | yes, `reason: uninstalled` |
| An official app the user never installed (no row) | no (nothing was ever shared) |
| The user's account is wiped (`user:delete`, timed deletion, desktop deletion) | yes, `reason: user_deleted`, for every app the user has an install row for that is not `uninstalled`, owned apps included |
| Deletion mark (cancelable), revoke under Connected apps, `app:disconnect`, reclaim, deactivate, a permission change, the user's approval lost | no: the user can come back to their data |
| Operator `app:delete` | no: the operator runs the app and decides about its data |

Only apps whose stored manifest has `dataDeletion` get a request.

### Storage

New table `oauth_app_data_deletions` (both engines, one migration each, version above every
released one):

| Column | |
|---|---|
| `id` | TEXT PK, UUIDv7 |
| `client_id` | TEXT, no foreign key (a user app's client is deleted with the uninstall) |
| `user_id` | TEXT, no foreign key (must outlive a wipe; listed in `wipeguard`'s handled columns) |
| `origin` | the app origin at the event |
| `url` | origin + `dataDeletion`, copied at the event |
| `trusted` | 1 for an official app (address trusted), 0 for one installed by address |
| `reason` | `uninstalled` / `user_deleted` |
| `token_hash` | hex SHA-256 of the current attempt's token, `''` before the first attempt; unique when not empty |
| `attempts` | INTEGER |
| `next_attempt_at`, `claimed_until`, `created_at` | datetimes (bare UTC text on SQLite) |

A row is written in the same transaction as the event (inside `invalidateApp`'s `after`
hook for an uninstall, inside the wipe for a deletion), so a rolled-back uninstall leaves no
request. A row is deleted on a 2xx or when given up. Nothing else about the user is kept.

### Delivery

A dispatcher in `authserver` (started like the manifest poller), every 30 seconds while
the OAuth server and `ECONUMO_APPS` are on:

1. Claim due rows atomically (`claimed_until = now + 2 min` where `next_attempt_at <= now`
   and `claimed_until <= now`), at most 20 per tick, so several processes never send the
   same row at once.
2. For each: a new token, its hash written to the row (the previous attempt's token dies),
   then the POST: 30-second limit, no redirects, body read up to 64 KB and discarded, the
   `safefetch` client for an untrusted row, a plain one for a trusted row.
3. 2xx: delete the row (only while `token_hash` is still this attempt's, so a concurrent
   reclaim does not lose a row). Otherwise `attempts + 1`, `next_attempt_at` from the
   schedule 1 min, 5 min, 30 min, 2 h, 6 h, then every 12 h; after 20 attempts (about
   8 days) the row is deleted and a warning logged (`client_id`, deletion id, attempts;
   never the URL's query, never the user).
4. While apps are off nothing is attempted, so nothing is given up either.

Confirming (`/oauth/app-data-deletion`) answers 200 only for a row whose `token_hash`
matches and whose `client_id` equals the one sent, and only while its claim is live (an
attempt in flight). It works whatever the app's state (excluded issuer, install by address
off, client deleted): the user's right to deletion does not depend on it.

### Reinstall

Installing an app again (install by id, install by address, which mints a new client) deletes
the user's open requests for the same origin in the install's transaction: the user came back
before the app was reached, so the app keeps the data rather than deleting what the user is
about to use. A request already confirmed in flight may still delete; the reinstall then
starts empty, as if the request had arrived first. Documented as an edge case.

### User interface

My call: uninstall always asks the app to delete; no choice. The uninstall confirmation adds,
for an app with `dataDeletion` (new `AppView.deletesData`):
"{name} will also be asked to delete the data it keeps about you." (11 locales). The account
deletion screen does not change (it already says everything is deleted).

### Logging and audit

Delivery logs `client_id`, deletion id, attempt and status code; never the token, URL or user.
No audit event: the uninstall itself is the user's action and is already recorded where
uninstalls are.

## Companion work

- `econumo/skills`, `build-econumo-app`: the new field, the request, confirming, what to
  delete, the 2xx rule.
- `econumo/econumo-apps`: shared handler in `internal/econumoapp` + confirm call in
  `internal/econumo`, user deletion in `appauth` (cascade); Checklists removes memberships
  without a foreign key; Share and Checklists declare `dataDeletion`.

## Out of scope

- Signed (JWT) requests and a JWKS endpoint.
- Telling the app about revocations that keep the install.
- A per-user choice to keep the app's data.

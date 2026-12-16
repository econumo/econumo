# One permission list for apps, and AI for global apps

Status: approved by the owner 2026-12-13 (permission list, two AI routes, the defaults
listed under "Decided"). Plan for part 1: `docs/superpowers/plans/2026-12-13-app-permissions.md`.

## Intent

Embedded apps should be able to use AI through Econumo, without bringing their own key.
Using AI is a permission, and today's permissions are a mix: a token scope (`read`,
`write`), a manifest flag (`notifications`), three route tables and hard-coded path
exceptions. Before adding a fourth kind, there is ONE permission list, declared the same
way, stored the same way and checked in one place. AI is then one more entry in it,
open to global (operator-registered) apps only.

Embedded apps (#522) are in no release and off by default, so the manifest and its
storage may change without compatibility. The OAuth scopes `mcp` and `read` are released
and frozen.

## Goals

- One vocabulary of five permissions, the same words in the manifest, the consent screen,
  storage and the route table: `read`, `write`, `import`, `notifications`, `ai`.
- An app that only reads no longer has to ask for `write` to see budgets and reports.
- Permissions belong to a grant, not to a client: a token never gains a permission the
  user approved in another flow.
- Two AI routes an app calls with its own token: `ask-ai` (text in, text or JSON out) and
  `make-ai-decision` (yes/no and pick-one answers with a confidence).
- AI only for a global app, only after the user's own approval of that app's AI use,
  only while the user's `ai` switch is on, with a cost limit per user and app.

## Non-goals

- Per-area permissions (accounts, budgets, reports separately). The stored set makes
  them additive later.
- A read/write split of the `mcp` scope, and tightening what a personal token may
  approve. Separate follow-up.
- Files, images, tools, streaming or model choice in the AI routes.
- Per-app usage attribution at the `econumo://` gateway (a billing change). v1 keeps the
  per-user attribution and counts per app locally.

## Anti-goals

- A token that gains AI, or any permission, without a consent that named it.
- An app degrading Econumo's own AI features for other users.
- AI content (prompts, replies, decision state) in logs or the audit log.

## Approaches considered

1. **Dotted per-area permissions** (`data.read`, `transactions.write`, …, about ten).
   Least privilege, but nearly every app would list most of them, consent gets longer,
   and each manifest change asks every user again. Rejected for now.
2. **Tier plus capabilities** (`access: read|write` and separate flags). Keeps today's
   shape, but `write` still hides import (which creates accounts and categories) and
   the connection list (other people's data).
3. **One flat list of five** (chosen by the owner, 2026-12-13): `read`, `write`,
   `import`, `notifications`, `ai`. Each is one consent sentence. A separate `people`
   permission for the connection list was dropped by the owner: `read` includes it,
   since the account list already shows who each shared account is shared with.

For AI: curated routes (e.g. `suggest-category`) versus general ones. A global app
already reads amounts and memos and has its own backend, so Econumo's AI data allowlist
protects nothing against it; curated routes would not serve "an app gets an LLM". The
owner chose general routes, two of them (2026-12-13). The allowlist stays for Econumo's
own prompts.

## Amendment, 2026-12-14: `users`

The owner added a sixth permission after all. Dropping `people` was right for apps that have
`read`, but an app such as a shared checklist needs only the people and had to ask for every
account and transaction. `users` (required when listed, any app) reaches `user/get-user-data`
and `connection/get-connection-list`, the latter with an empty `sharedAccounts` for a grant
without `read`. `read` keeps reaching both. A manifest needs at least `read` or `users`;
`write` and `import` need `read`. Where the text below says `read` is in every manifest, this
amendment wins.

## The permissions

| Permission | Reaches | Who may ask |
| --- | --- | --- |
| `read` | every route today's table classifies as an app-allowed read, the connection list included | any app; required in every manifest |
| `write` | transaction writes and budget comment writes | any app |
| `import` | `transaction/import-transaction-list`, `import/import-queued-event`, `import/retry-event`, `import/reimport-link` (a CSV import still creates the accounts, categories, payees, tags and labels its rows name) | any app |
| `notifications` | `apps/send-app-notification`, `apps/clear-app-notification` | any app |
| `ai` | `apps/ask-ai`, `apps/make-ai-decision` | global apps only |

- `set-app-launcher` needs no permission: any approved app's token reaches it.
- `read`, `write` and `import` are **required**: the user approves all of the
  ones the manifest lists, or the app does not open. `notifications` and `ai` are
  **optional**: they can be withheld at approval and switched on or off later in the
  app's settings popup, without a new consent for the rest. This is how notifications
  already behave under an operator's approval; AI joins the same rule.
- An app's CSV import keeps starting Econumo's own icon review without `ai`: that is
  Econumo's feature under the user's own switches, not the app's use of AI.

### Manifest

`access` and `notifications` are replaced by one field; `version` stays 1 (nothing was
released):

```json
{ "version": 1, "name": "Kitchen", "page": "/", "permissions": ["read", "write", "ai"] }
```

Validation: a non-empty list of known names, no repeats, `read` present. An unknown name
makes the manifest invalid (a permission must never be dropped silently from a consent).
A manifest listing `ai` from an app that is not global is refused at preview, install
and refresh with `authserver.app_ai_not_allowed`; `app:make-global` on such an app makes
it valid, and every user is asked again as for any permission change.

### Redirect-flow OAuth clients (frozen)

- `read` keeps meaning the nine `ReadScopePaths` GETs; `mcp` keeps meaning `/mcp`.
  A missing or unknown scope keeps granting `mcp`, `mcp read` keeps granting `mcp`.
- The five new names requested through the redirect flow are refused with
  `invalid_scope` rather than falling through to `mcp`: today
  `scope=write` alone silently grants full MCP access.
- The five permissions are granted only through the embedded flow (`issue-app-code`).

## Storage

- `oauth_app_installs` stores TWO sets next to the origin, each as the names sorted and
  space-joined: `requested_permissions` (the manifest's list the consent showed) and
  `granted_permissions`. An approval covers the live manifest only when the origin and
  the requested set are equal to it, every required permission requested is granted,
  and nothing unrequested is granted (this replaces both `Covers` rules, personal and
  operator). ANY change of the manifest's list, a withheld optional one included, is a
  permission change: one `invalidateApp`, everyone asked again.
- `oauth_apps` preinstall: the same two sets. `app:preinstall <id> [--notifications]
  [--ai]`: the operator's approval grants each optional permission only when its flag
  is passed and the manifest asks for it (`--ai` is refused for a manifest without
  `ai`). A user covered by it can still switch either off for themselves.
- `oauth_grants` gains the `approval_id` the code was issued under; a grant with one is
  an `app` grant, one without is a `redirect` grant (no separate flow column). An `app` grant's permissions are
  read from the install row it points to, so switching `ai` or `notifications` off acts
  at once and switching them on needs no new token; a `redirect` grant never reads the
  install row.
- Scope `app` replaces `read`/`write` for the embedded flow everywhere: the code, the
  grant, the exchange, the refresh, the token response's `scope` and
  `access_tokens.scope`. The CHECK constraints of migration `20261216000000` (both
  engines) and the token repository's OAuth insert allowlist
  (`internal/user/repo/accesstoken.go`) take `app`; a personal token still takes only
  `full` and `ingest`. `write` is no longer minted.
- Every place that treats `read`/`write` as "an OAuth token" treats `app` the same: the
  disabled-server gate (`glue_readscope.go`) and the timezone write skip
  (`glue_timezone.go`), which would otherwise let an app token write a user setting.
- An `app` token is admitted only when its grant is live, has flow `app`, belongs to
  the token's user and client, and its `approval_id` is the install's CURRENT one;
  anything missing or inconsistent is the frozen 401. The refresh checks the same,
  under the user lock then the client share lock (today it checks no approval).
  `Principal` carries the resolved granted set.
- Migration (both engines; NEW versions, since `20261216..18` are on `main` and
  production follows edge): convert the columns; because the consent text changes
  (`read` is wider, `write` narrower), every existing approval becomes
  `consent_required`, every preinstall is cleared, and the grants, codes and tokens of
  embeddable clients are revoked. Apps were never on in a release, so this touches test
  data only. The stored manifest JSON is unmarshalled directly on read,
  so the migration also rewrites each stored manifest to the new field
  (`access: write` becomes `read write import`, `access: read` becomes `read`,
  `notifications: true` adds `notifications`). Deliveries, then notifications, of the
  reset approvals are deleted first, as before every approval change.

A change of an optional permission by the user is NOT an invalidation and keeps the
`approval_id`. It is one session-only route, allowed for a read-only account,
`apps/set-app-permissions` (it absorbs what `set-app-notifications` decides about the
permission; the Send and Dot switches stay there). Under the user lock then the client
share lock it: materializes the install row from an operator approval when there is
none; refuses a stale snapshot (the caller sends the requested set it saw); accepts
only optional names the manifest requests; refuses `ai` for an app that is not global.
Withdrawing `notifications` deletes the app's deliveries then notifications for the
user in the same transaction; granting it again resets `notify_send_since`. A change of
`ai` alone touches no notification.

## Enforcement: one route table

`AppAccessRoutes`, `ReadScopePaths`, `ReadonlyAllowedPaths` and the path exceptions in
the auth switch become one table, keyed `METHOD /path`:

```go
type Route struct {
    Permission   Permission // "" = no app token
    RedirectRead bool       // one of the frozen nine
    LapsedOK     bool       // POST allowed for a read-only account
    Subject, Verb, Kind     // audit action, as today
}
```

The auth middleware admits: `full` anywhere; `ingest` on its prefix; `mcp` on `/mcp`;
a `redirect` grant's `read` on `RedirectRead` GETs; an `app` grant on a route whose
`Permission` is in its granted set (and `set-app-launcher`). The Origin check, the
frozen 401 text, the grant ceiling and the 402 rule are unchanged. The apiparity guard
keeps requiring every `/api/v1` route to be classified, and gains: every `RedirectRead`
route is a GET, every `LapsedOK` route is a POST, `preview-rule` and the other reads
denied today stay denied.

## The AI routes

Both `POST`, in `/api/v1/apps/`, taking only an `app` grant's token.

**App routes are for apps only** (owner, 2026-12-13): the five routes an app calls
(`set-app-launcher`, `send-app-notification`, `clear-app-notification`, `ask-ai`,
`make-ai-decision`) answer the frozen 401 to every other credential: a session, a
personal token of any scope (`full` included, which passes the middleware's scope
switch, so the refusal is in the route table as "app grant only"), an `mcp` token and a
redirect-flow `read` token, even of the same client. No MCP tool wraps them. The
apiparity guard asserts it per route and per credential kind.

The middleware
admits every `app` token on them (as on the notification routes), so a wrong token or
Origin is the frozen 401 and a read-only account the usual 402, both before anything is
charged; a valid app token without the permission gets a coded refusal it can match on,
as notifications do today. Then, in this order, each refusal a coded 400 with
`messageCode` unless noted:

1. the grant has `ai` (`authserver.app_ai_not_approved`);
2. the client is global right now (same code; covers an app un-made global);
3. the per-user-and-app limit (429): 20 calls a minute and 300 a day, both routes
   together, charged before the body is decoded (fixed, no env var, like app notifications);
4. AI is configured for this kind of call (`authserver.app_ai_unavailable`):
   `ask-ai` needs `model=`, `make-ai-decision` needs `decision_model=`;
5. right before EACH request to the provider (the calls are single-attempt,
   `CompleteOnce`-style: no retry happens without this check): the approval is still
   current with `ai` granted, the client is still global, and the user's `ai` option
   is on with full access (`AIActive`); off answers `authserver.app_ai_off`;
6. a provider failure, timeout or unusable reply answers `authserver.app_ai_failed`
   (unlike Econumo's own AI, which fails silently: an app must be able to tell).

`Idempotency-Key` is ignored, as on the notification routes.

### `apps/ask-ai`

```json
{ "system": "…", "prompt": "…", "schema": { "name": "reply", "json": { … } } }
→ { "text": "…" }
```

- `system` at most 8 KB, `prompt` at most 64 KB, `schema` optional and at most 16 KB.
  The reply is capped (output token limit) and the call has a 60 s deadline.
- A schema must pass `ai.Schema.Check` (the structured-output subset) before anything is
  sent; a failure is a validation error naming the path. With a schema, `text` is the
  JSON document as a string. A schema is never dropped silently: when the endpoint
  cannot enforce schemas (the DSN's `json` flag off, or the schema rejected) the call
  answers `authserver.app_ai_unavailable`, and a reply that is not valid JSON answers
  `authserver.app_ai_failed`.
- Econumo chooses the model; the request has no model field.

### `apps/make-ai-decision`

The provider's decisions call, as Econumo uses it:

```json
{ "state": { … },
  "questions": { "q1": { "type": "yesno", "instructions": "…",
                         "criteria": { "true": "…", "false": "…" } },
                 "q2": { "type": "choice", "instructions": "…",
                         "criteria": { "a": "…", "b": "…" } } } }
→ { "answers": { "q1": { "type": "yesno", "value": 0.92, "confidence": 0.8 },
                 "q2": { "type": "choice", "choice": "a", "confidence": 0.7,
                         "probabilities": { "a": 0.7, "b": 0.3 } } } }
```

- The whole body at most 256 KB (the decoder's own cap is 1 MiB); at most 25 questions,
  50 options per choice, `state` at most 16 KB, each instruction or description at most
  2 KB, question ids and option keys `[a-z0-9_]{1,32}`. A `yesno` question's criteria
  are exactly `true` and `false`. `yesno` is the wire name of the provider's `noul`.
- A refused, missing or mistyped answer, or a choice that is not one of the options, is
  returned as `{ "type": "none" }`, never as a verdict.

### Isolation, privacy, audit

- App calls use their OWN `ai.Client` instance (same DSN): the shared client stops
  sending schemas for the whole process after one rejected schema, which an app must not
  be able to cause for Econumo's own features. On the app client a rejected schema fails
  that one call and changes nothing for the next (no sticky state, so one app cannot
  switch schemas off for another), and the caller-chosen schema name is never logged.
- The data allowlist does not apply to what an app sends (the consent says so); it keeps
  applying to every prompt Econumo builds. Nothing of a request or reply is stored or
  logged; a failure logs ids and `err_type` only.
- Audit: subject `ai`, verbs `asked` and `decided`, kind write, with the app and grant;
  new `audit.subject.ai`, `audit.subjects.ai`, `audit.verb.asked`, `audit.verb.decided`.
- The `econumo://` gateway keeps seeing the user only.

## What the user sees

- Consent sentences, one per permission, in every catalogue. `ai`: "It will be able to
  send your data, including amounts and transaction descriptions, to the AI provider."
  `read` names the connection list: "It will see your data, including who you share
  accounts with."
- The optional choices on the consent screen are explicit and unchecked by default
  (today's notifications acknowledgement only records that the sentence was shown).
- The handshake's `init` gains `permissions` (the granted names) and
  `ai: { ask: bool, decisions: bool }` (granted AND configured AND the user's switch
  on). It is a snapshot taken when the frame starts: a later change is seen through the
  coded refusals, and the shell restarts the frame when the popup that changed a
  permission closes. The shell and `econumo-app.js` change together (the SDK copies
  named fields only); its AI helpers keep the issuer binding and the redirect refusal of
  the existing API helper.
- Analytics: `appAppAiAllowed` when the user switches an app's AI on.

## Also changes

`docs/apps.md` (manifest, "What a token reaches", a new AI section, limits),
`docs/apps/econumo-app.js` (helpers for the two routes), `docs/internals/embedded-apps.md`,
`mcp-oauth-server.md`, `ai.md`, `audit-log.md`, `docs/regression-test-plan.md`, the
`app:*` CLI output (PERMISSIONS column), and the `build-econumo-app` skill in
`econumo/skills`.

## Build order

1. **Permission model**: manifest `permissions`, storage and migration, grant flow,
   the single route table, consent and settings UI, docs and skill. No AI.
2. **AI routes**: the `ai` permission's eligibility rule, the two routes, limits, the
   separate client, audit, SDK helpers, docs and skill.

## Left to the builder

Column and index names, the exact error-code constants, the output token cap, how the
SPA lays out the optional-permission acknowledgements, and the wording of the new
strings in the ten other languages (register per catalogue).

## Decided (owner, 2026-12-13)

- Route names `ask-ai` and `make-ai-decision`.
- Limits 20 calls a minute and 300 a day per user and app.
- A redirect-flow request for one of the new names is refused.
- The migration resets existing approvals.
- An app's CSV import keeps starting Econumo's own icon review without `ai`.
- App AI goes to the same per-user accounting as Econumo's own AI on the cloud.
- `app:preinstall` may grant `ai` with `--ai`.

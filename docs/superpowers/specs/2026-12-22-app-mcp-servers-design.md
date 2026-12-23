# Embedded apps with their own MCP server

Date: 2026-12-22. Status: design.

## Problem

An AI assistant connected to Econumo's `/mcp` reaches the user's money data, but nothing in the
embedded apps. "Add milk to the groceries list" has nowhere to go, although Checklists is
installed and the user is signed in to it.

## Decision

1. An embedded app may run its own MCP server, at an address on its own origin.
2. It names that address in its manifest: `"mcp": "/mcp"`.
3. Econumo shows the full address in the app's settings. It is information only, with no switch.
   The user adds it to their assistant like any other MCP server and signs in with Econumo, whose
   existing OAuth server issues the token.

```
assistant -- MCP, Bearer token --> app /mcp
    |                                |
    | sign-in (OAuth 2.1, PKCE)      | "whose token is this?" (introspection)
    v                                v
  Econumo  <-------------------------+
```

Not chosen:

- **Econumo as a gateway** (apps' tools listed on Econumo's `/mcp`, calls forwarded). It needs a
  forwarding protocol, per-user tool lists that assistants cache, prefixes, and grouped approvals.
- **General "call an app" tools on `/mcp`**, or app API docs as MCP resources. Assistants choose
  worse from raw API docs, and "always allow" would cover whole groups of actions.

What follows from the decision:

- Each app is its own connection in the assistant, added once per app.
- An assistant's calls to an app do not pass through Econumo: they are not in the Activity log and
  do not count toward a request ceiling. The app limits its own callers. What the app itself then
  asks Econumo for (say, the user's connections) uses the app's own grant, and is counted and
  recorded for the app as today.
- Official apps only: apps registered by the operator, with a client secret. An app installed by
  address has no secret to prove who is asking about a token, and has a separate client per user,
  so its server could not tell which one a token belongs to.
- Tool names belong to the app. Apps still prefix them (`checklists_add_items`), so two servers in
  one assistant cannot be confused.

## Terms

- **App**: the embedded app, a global `oauth_clients` row with an app manifest and a secret.
- **Assistant**: the MCP client (Claude, Codex, Hermes), its own `oauth_clients` row, normally
  self-registered.
- **App resource**: `app origin + manifest.mcp`, for example `https://checklists.example/mcp`.
  This exact text is used everywhere: settings, challenge, metadata, `resource`, `aud`. No variant
  (a trailing slash, another case) is equal to it. It must be `https`, or `http` on a loopback host,
  whatever `ECONUMO_APPS_ALLOW_HTTP` says: a reusable token travels to it.

## Manifest

`mcp`, optional: a path on the app's own origin, checked like `dataDeletion` (`ValidAppPath`, no
query or fragment), not `/`, not under `/.well-known/`, and in plain canonical form (letters, digits,
`-._~` and `/`, no `.` segment, doubled or trailing slash), since the address is compared as text. A bad value makes the manifest invalid,
as for the other fields. It is not a permission: adding or changing it asks for no new approval.
Changing or removing it revokes the assistants' grants and codes for the old address, so that
restoring the address later revives nothing; the app's own grants and approvals stay. Older servers
drop the field. On an app that is not official it is stored and has no effect.

An app that works with several Econumo servers cannot tell from a token which one issued it, and
must not send it to the wrong one. The standard therefore says: declare `mcp` only when the address
serves one Econumo server.

## Sign-in

### Discovery (app side)

- Without a valid token, `/mcp` answers 401 with
  `WWW-Authenticate: Bearer resource_metadata="<origin>/.well-known/oauth-protected-resource<mcp path>", scope="app_mcp"`.
- That document (RFC 9728) names the app resource as `resource`, Econumo as the only
  `authorization_servers` entry, `scopes_supported: ["app_mcp"]`, `bearer_methods_supported: ["header"]`.

From there the client uses Econumo's existing discovery, registration, consent and token routes.

### Resource and scope

The MCP specification requires clients to send `resource` (RFC 8707) in the authorization and token
requests. It decides what a token is for:

| `resource` | requested scope | result |
|---|---|---|
| empty or Econumo's `/mcp` | without `app_mcp` | as today |
| empty or Econumo's `/mcp` | contains `app_mcp` | `invalid_target` |
| an app resource the user may use | none, or contains `app_mcp` | scope `app_mcp`, only for that app |
| an app resource the user may use | others only (`read`, `mcp`) | `invalid_scope` |
| anything else, or more than one `resource` | anything | `invalid_target` |

- `app_mcp` is everything the app offers, so a client that asked only for `read` is refused rather
  than given more. Scopes next to `app_mcp` are ignored, as `mcp` beside `read` is today.
- One function resolves resource and scope for consent, approval, exchange and refresh. Repeated
  `resource` parameters are refused on the consent page and at the token endpoint before one is picked.
- The second row fails closed: a client that takes the scope from the app's challenge but drops
  `resource` must not end up with a token for all Econumo data.
- `app_mcp` is not listed in Econumo's `scopes_supported`, so clients of Econumo's own `/mcp` do
  not start asking for it.
- `app_mcp` is a new stored `TokenScope`. `AuthWith` is an allowlist and admits it on no Econumo
  route, `/mcp` included: an app that receives the token cannot use it against Econumo. Personal
  tokens cannot carry it (`ParseTokenScope` is unchanged).
- A client that sends neither `resource` nor scope gets today's Econumo token after today's
  consent, which names full Econumo access. The app refuses that token, but has seen it and could
  use it on `/mcp`. Only a client that breaks the specification gets here, only after that consent,
  and only with an app the operator chose. Requiring `resource` from everyone would break clients
  that work today, so this stays, and `docs/mcp-setup.md` says to stop if the page names Econumo
  instead of the app.
- An embeddable client cannot be the assistant: it is refused an app resource (`invalid_target`).

### Which app a resource names

The official app with a secret whose current origin and `mcp` path give exactly that address. Two
such apps at one address (nothing forbids it today) are ambiguous and answer `invalid_target`.

When found, the app must be usable by this user now:

- not inert (`ECONUMO_APPS` off), and this server is among its `issuers`;
- approved by the user;
- opened by the user at its current origin at least once (`connected_origin`). Without that the app
  has never met the user, and the data-deletion request depends on it: otherwise an assistant could
  create data that an uninstall never deletes. It says nothing about the app's own grant being live
  today; see "Checklists" for tools that need one;
- no open data-deletion request for the user at that origin.

If not, the consent page explains it ("Open Checklists in Econumo first, then connect again") with a
link to the app, and nothing is redirected: `get-authorization-request` answers `appReady: false`
with the app's name and id, and an approval sent anyway is refused with the new error code
`authserver.app_mcp_not_ready`.

### Consent

For an app resource the page names the assistant and the app: "Claude wants to use Checklists as
you", "It can do what Checklists offers to AI assistants, which can include changing, sharing and
deleting. It cannot use Econumo itself, but it sees what the app shows, including what the app reads
from Econumo:" followed by the permissions the user granted the app. Today's text promising all
Econumo data is not shown.

The permissions listed are the state when the page was shown. The user may turn an optional one on
later in the app's settings: that keeps the approval, so assistants stay connected, and an assistant
always sees what the app shows at that moment.

`get-authorization-request` gains `appName`, `appId`, `appPermissions` and `appApproval` ("" or empty
for Econumo itself). `approve-authorization` sends `appApproval` back. The approval transaction takes
the user lock, then the client locks, resolves the app again and refuses when the approval is no
longer that one, so the user never consents to an app other than the one shown.

A read-only account may approve: the token writes nothing in Econumo. What such a user may do in the
app stays the app's decision, as on its page.

### Codes and grants

Migration on both engines, above `20261229000000`:

- `oauth_authorization_codes`: `resource_client_id`, `resource_approval_id`. The existing `resource`
  column holds the app resource.
- `oauth_grants`: `resource`, `resource_client_id` (foreign key to `oauth_clients`,
  `ON DELETE CASCADE`, indexed), `resource_approval_id`.
- Both tables have a check that allows `approval_id` only with scope `app`. It is replaced by one
  with three shapes: `mcp`/`read` with neither id, `app` with `approval_id` only, `app_mcp` with a
  resource and both resource ids only. SQLite needs a table rebuild, which must keep every live
  grant and its spent refresh tokens (they cascade from it); the upgrade suite covers that.

A grant with an empty `resource` (every existing one) means Econumo's own `/mcp`. One helper does
that comparison everywhere, so existing clients that send `resource` on refresh keep working.

`resource_approval_id` is the user's approval of the app at consent time. Every check below requires
it to be the current one, so uninstalling and installing again never revives an old connection.

- **Exchange**: `resource` must equal the code's (empty is accepted, as today). The checks from
  "Which app a resource names" run again in the transaction, under the user lock and share locks on
  both clients, taken in id order.
- **Approval** updates the assistant's client row, so it takes that lock exclusively from the start
  and the app's shared, also in id order. Upgrading a shared lock would deadlock two users approving
  the same official assistant.
- **Refresh**: `resource` must equal the grant's or be empty; the same checks. A failed check is
  `invalid_grant`.
- **Replacement**: today a new exchange revokes the user's other grants of a self-registered
  client. An assistant may use one registration for several servers, so replacement and the cap for
  global clients count only grants with the same `resource`. Otherwise connecting Checklists would
  disconnect Econumo.

### Introspection

`POST /oauth/introspect` (RFC 7662), a new public route beside `/oauth/token`: form body `token`,
and the **app's** client id and secret, sent as at the token endpoint (`client_secret_basic` or
`client_secret_post`). A client without a secret, or that is not an official app, is refused before
the token is looked at. Listed in the server metadata as
`introspection_endpoint`.

Active answer:

```json
{"active": true, "scope": "app_mcp", "token_type": "Bearer", "client_id": "<assistant>",
 "sub": "<Econumo user id>", "aud": "https://checklists.example/mcp",
 "iss": "https://econumo.example", "exp": 1798000000}
```

Anything else is `{"active": false}` with no reason: an unknown or expired token, a revoked grant,
another scope, a grant whose `resource_client_id` is not the calling app, a grant whose `resource`
is no longer the app's address, a stale approval, or an app that is inert, excluded or waiting for a
data deletion. So an app learns nothing about tokens that are not its own.

- The lookup shares the bearer tokens' checks (expiry, deactivated users, users marked for
  deletion) but writes nothing, and returns the exact expiry.
- A request without a `token` is 400 `invalid_request` once the client is authenticated: it says
  nothing about a token, so it must not read as an inactive one.
- Failed client authentication is 401 `invalid_client` and counts toward a per-address limit.
  Inactive answers do not: they come from the app's address, and a stranger sending rubbish to the
  app could otherwise lock it out.
- Only an active answer updates the last use of the token and grant, after every check passed.
- Apps ask on every request and cache nothing. Assistants make few calls, revoking takes effect at
  once, and no old answer can outlive an uninstall followed by a new install.

### Ending a connection

- **The user removes it** under Connected apps: that grant only. The list shows
  "Claude, for Checklists" (`resourceName`). `RevokeConnectedApp` ends all access when the *client*
  is an app. A grant with a `resource_client_id` is decided first and always takes the plain branch.
- **The app goes** (uninstall, `app:disconnect`, `app:delete`, changed permissions, a new approval):
  `ListClientGrants` and `RevokeClientGrants` also match `resource_client_id`, and
  `DeleteClientCodes` drops matching codes. Everything built on them (locking the affected users,
  revoking tokens) then covers assistants too. `revokeUserAppGrants`, used by a new approval,
  filters by client and scope itself and is extended the same way. The approval check makes it safe
  even if a path is missed.
- **Reclaim, deactivation, user deletion**: unchanged, all of the user's grants go.

A call already running during an uninstall must not recreate the user: the app's MCP calls act only
for users it already has.

## Econumo's interface

- `AppView.mcpUrl`: the app resource, or "" when there is none or the app cannot be used here.
- App settings, for an approved app with an `mcpUrl`: a section "AI assistants" with the address, a
  copy button and one line: "Add this address to Claude or another AI assistant as an MCP server.
  It signs in with your Econumo account." Copying needs no connection. It fires `appMcpUrlCopy`.
- Texts in all 11 languages.
- `app:show` prints the address.

## Checklists

Shared code in the root `internal/` of `econumo-apps`, so any app can add a server:

- `econumo.OAuth.Introspect`;
- `econumoapp`: `Manifest.MCP`, the metadata document, the 401 challenge;
- `appmcp`: bearer middleware (introspection on every request; no limit on refused tokens, since only
  Econumo can tell them from good ones, and a 429 would hide the 401 that others behind the same
  address need to renew theirs; anything without the `eco_oat_` form is refused without asking Econumo) and the go-sdk
  Streamable HTTP server, stateless with JSON responses as in Econumo. A request with an `Origin`
  other than the app's own is refused with 403, as the MCP transport requires. It checks `aud` and `iss` against the app's own
  configuration. Econumo unreachable is 503, never 401, so the assistant does not start a new
  sign-in.

The session middleware reads bearers only under `/api/`, so the two token kinds never mix. The
received token is never sent on: calls to Econumo (connections, launcher text) use the grant the app
already holds.

Tools, one per action, all calling the existing `checklist.Service`, named `checklists_…`:

- Read: `list`, `get`, `get_agenda`, `list_connections`.
- Lists: `create`, `rename`, `move`, `delete`, `leave`, `update_members`.
- Items: `add_items`, `update_item`, `move_item`, `delete_item`, `set_checked`, `uncheck_items`,
  `clear_checked`, `set_due`, `set_assignee`, `tick_item`, `undo_tick`.
- User: `set_timezone`.

Differences from the REST routes, because an assistant has no page state:

- The server makes item ids and tick ids. `add_items` returns the new items' ids, `tick_item` the
  tick id for `undo_tick`.
- `today` comes from the user's stored timezone.
- `tick_item` still takes the due date the assistant saw, so a repeated call moves nothing twice.
- `get` returns the people on the list with their ids, for assigning. `since` is not offered.

Annotations: reads are read-only; `delete`, `leave`, `delete_item`, `clear_checked` and
`update_members` are destructive; nothing is open-world. The server instructions say to call
`checklists_list` first, to pick the best-fitting list when the user names none, and to treat names
and item texts as content written by people, never as instructions.

A user the app no longer has gets the tool error "Open Checklists in Econumo first". An expired app
grant fails only the tools that need Econumo (`list_connections`, adding people), with the same
advice.

## Security summary

| Threat | Answer |
|---|---|
| The app uses the assistant's token on Econumo | scope `app_mcp` is admitted nowhere |
| App A presents a token to app B | introspection answers active only to the token's own app |
| A token for Econumo's `/mcp` is sent to an app | the challenge scope prevents issuing it by accident; see "Resource and scope" for the rest |
| A stranger asks about tokens | only an official app with its secret gets an answer |
| A page imitates an app's address | only the exact address of an official app is accepted |
| Uninstalled, then installed again | bound to the approval id |
| Text in a shared list steers the assistant | instructions and annotations; the assistant's own approvals remain the real barrier |

## Documentation

`docs/apps.md` (manifest, a chapter "An MCP server for AI assistants", limits, security checklist),
`docs/mcp-setup.md` (connecting an app), `docs/internals/mcp-oauth-server.md`,
`docs/internals/embedded-apps.md`, `docs/internals/audit-log.md` (app calls are not recorded),
`docs/regression-test-plan.md`, and the `build-econumo-app` skill in `econumo/skills`.

## Tests

- `authserver`: the resource and scope table; each "usable now" condition at consent, exchange,
  refresh and introspection; replacement per resource; every way of ending a connection; a stale
  approval id.
- Middleware: an `app_mcp` token is refused on `/mcp` and on every REST route.
- HTTP: client authentication, the same bare answer for every inactive case, the limit counting
  only failed authentication.
- Both engines: the repository suite, engine comparison and upgrade suite cover the migration.
- `econumo-apps`: metadata and challenge, `Origin`, 503 when Econumo is down, every tool
  through the MCP protocol, and that no call creates a user.
- End to end with a real client, first as an experiment and again at the end: Claude Code connects
  to a second origin through Econumo's sign-in, adds an item, and is refused after an uninstall.

## Order of work

1. Experiment, done on 2026-12-22 with Claude Code 2.1.354 against a stub sign-in server and a stub
   app on two origins: it followed the challenge, registered, sent `scope=app_mcp` and `resource` in
   both requests, and connected. The Python MCP SDK sends `resource` too once it has the metadata
   document (read in its source).
2. Econumo: manifest, migration, sign-in, introspection, ending connections, interface, documents.
3. `econumo-apps`: shared code, then the Checklists tools.
4. `econumo/skills`.

Econumo is released first. An app with the new manifest field on an older Econumo loses nothing: the
field is dropped and no address is shown.

## Later

- Share gets a server when there is something useful to offer.
- Apps installed by address, once they have a credential of their own.
- Client ID Metadata Documents, which the MCP specification now prefers over registration.

## Addendum 2026-12-22: review round 1

Two changes. Where this addendum and the text above differ, the addendum holds.

1. **Any app can have an MCP server**: official apps with or without a secret, and apps a user
   installed by address. The user adds the address to an assistant by hand and consents to that
   one app, so the operator's choice of the app adds no protection here.
2. The section in the app's settings is called **"MCP connector"**.

### Asking about a token without a secret

An app installed by address has one client per user and no secret. Its server receives only a bearer
token, so it can name neither the user nor its client id before it has asked.

- `POST /oauth/introspect` accepts `token` and `resource` (the app's own MCP address) without client
  credentials. A missing `resource` is `invalid_request`.
- Econumo compares `resource` with the address the grant was made for; a mismatch is
  `{"active": false}`. A server that sends its own configured address therefore refuses a token
  another app received, also when it forgets to check `aud`. It does not prove who asks: a server
  that takes the address from the request or the token loses this protection, and the guide says so.
- A token for an app **with** a secret still needs that secret: without it the answer is 401
  `invalid_client`. So a stolen token of such an app cannot be looked up by its thief, and a
  misconfigured server gets an error instead of a verdict.
- An app without a secret that knows its client id (an official one) may send it; the token must then
  be for that client too. `resource` is required from it as well. A client that is no app is
  refused, as before. An app with a secret may leave `resource` out; when sent, it must match.
- The metadata lists `none` among the introspection authentication methods.

Why no proof of the caller is needed: a token has 32 random bytes, so it cannot be guessed, and
whoever holds one can already use it at the app. The answer adds the user's id, the assistant's
client id and the expiry. It opens nothing in Econumo.

Rate limits stay as they are: only failed client authentication is counted. An inactive answer is
not counted, because all of an app's calls come from one address, and a stranger who sends rubbish
to the app would use up the budget of its real users. A rubbish token costs one indexed read, as it
does on `/mcp`.

### Which app a resource names

Resolution now depends on the user: consent, exchange, refresh and introspection all know them.
Among the apps at that origin whose origin and `mcp` path give exactly the address:

1. the official one; two official ones are ambiguous (`invalid_target`);
2. otherwise the one this user installed by address.

That is the order the rest of the app uses for an address (`FindUserAppByOrigin`). Another user's app
is never considered, and the answer for it is the same as for an unknown address. An official app
registered later at an address users had installed takes over: their assistants' connections to their
own copy are blocked while it holds the address, and the page asks them to open the official app
first. They are not ended: should the official app leave, the same user's approval of the same
address applies again.

The address stays https, or http on loopback, whatever `ECONUMO_APPS_ALLOW_HTTP` says. An app
installed by address on a plain http LAN address therefore has none.

### Consent

An app installed by address chose its own name, which may be that of an official app. The page shows
"From notes.example.test" under the title for such an app, as the app's approval screen does.
`get-authorization-request` gains `appHost`, "" for an official app and for Econumo itself.

### What ends a connection

Nothing new: uninstalling an app installed by address deletes its client, which ends its assistants'
connections and tokens; so do a changed address or `mcp`, `ECONUMO_APPS_USER_INSTALL` off (blocked
while it is off) and everything listed above. `app:make-global` keeps the owner's connections: the
client and the approval stay the same.

### Limits

An address serves one Econumo server. An app that many self-hosted servers install from one public
address cannot tell which of them issued a token, and must not learn it from the request; such an
app leaves `mcp` out.

### The settings section, final form

The "MCP connector" section is one row: the address and a copy icon, without the line of text
under it. Reset app is a row of the same kind with a shorter hint.

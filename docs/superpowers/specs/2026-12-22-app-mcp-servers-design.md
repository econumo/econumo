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
- App calls do not pass through Econumo: they are not in the Activity log and do not count toward
  a grant's request ceiling. The app limits its own callers.
- Tool names belong to the app. Apps still prefix them (`checklists_add_items`), so two servers in
  one assistant cannot be confused.

## Terms

- **App**: the embedded app, an `oauth_clients` row with an app manifest.
- **Assistant**: the MCP client (Claude, Codex, Hermes), its own `oauth_clients` row, normally
  self-registered.
- **App resource**: `app origin + manifest.mcp`, for example `https://checklists.example/mcp`.

## Manifest

`mcp`, optional: a path on the app's own origin, checked like `dataDeletion` (`ValidAppPath`, no
query or fragment), not `/`, and not under `/.well-known/`. A bad value makes the manifest invalid,
as for the other fields. It is not a permission: adding or changing it asks for no new approval.
Older servers drop the field and ignore it.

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
| an app resource the user may use | anything | scope `app_mcp`, only for that app |
| anything else | anything | `invalid_target` |

- An app resource always yields `app_mcp`, whatever was asked: that is never more than requested,
  and some clients request every scope they find.
- The second row fails closed: a client that takes the scope from the app's challenge but drops
  `resource` must not end up with a token for all Econumo data.
- `app_mcp` is not listed in Econumo's `scopes_supported`, so clients of Econumo's own `/mcp` do
  not start asking for it.
- `app_mcp` is a new stored `TokenScope`. `AuthWith` is an allowlist and admits it on no Econumo
  route, `/mcp` included: an app that receives the token cannot use it against Econumo. Personal
  tokens cannot carry it (`ParseTokenScope` is unchanged).
- A client that sends neither `resource` nor scope gets today's Econumo token after today's
  consent, which names full Econumo access. The app refuses that token. Only a client that breaks
  the specification can get here.

### Which app a resource names

Among the apps visible to the user (global, or their own), the one whose current origin and `mcp`
path match exactly, one trailing slash ignored; a global app wins over the user's own at the same
origin. An app the user cannot see answers like an unknown address, so another user's private app
is not revealed.

When found, the app must be usable by this user now:

- not inert (`ECONUMO_APPS`, `ECONUMO_APPS_USER_INSTALL`, `ECONUMO_APPS_ALLOW_HTTP`), and this server
  is among its `issuers`;
- approved by the user;
- opened by the user at its current origin at least once (`connected_origin`). Without that the app
  does not know the user and holds no Econumo grant of theirs. The data-deletion request also
  depends on it: otherwise an assistant could create data that an uninstall never deletes;
- no open data-deletion request for the user at that origin.

If not, the consent page explains it ("Open Checklists in Econumo first, then connect again") with a
link to the app, and nothing is redirected. New error code `authserver.app_mcp_not_ready`.

### Consent

For an app resource the page names the assistant and the app: "Claude wants to use Checklists as
you", "It can do what Checklists offers to AI assistants, which can include changing, sharing and
deleting. It gets no access to your Econumo data." Today's text promising all Econumo data is not
shown. `get-authorization-request` gains `appName` and `appId` ("" for Econumo itself).

A read-only account may approve: the token writes nothing in Econumo. What such a user may do in the
app stays the app's decision, as on its page.

### Codes and grants

Migration on both engines, above `20261229000000`:

- `oauth_authorization_codes`: `resource_client_id`, `resource_approval_id`. The existing `resource`
  column holds the app resource.
- `oauth_grants`: `resource` (empty for Econumo's own), `resource_client_id` (foreign key to
  `oauth_clients`, `ON DELETE CASCADE`, indexed), `resource_approval_id`.

`resource_approval_id` is the user's approval of the app at consent time. Every check below requires
it to be the current one, so uninstalling and installing again never revives an old connection.

- **Exchange**: `resource` must equal the code's (empty is accepted, as today). The checks from
  "Which app a resource names" run again in the transaction, under the user lock and share locks on
  both clients, taken in id order.
- **Refresh**: `resource` must equal the grant's or be empty; the same checks. A failed check is
  `invalid_grant`.
- **Replacement**: today a new exchange revokes the user's other grants of a self-registered
  client. An assistant may use one registration for several servers, so replacement and the cap for
  global clients count only grants with the same `resource`. Otherwise connecting Checklists would
  disconnect Econumo.

### Introspection

`POST /oauth/introspect` (RFC 7662), a new public route beside `/oauth/token`: form body `token`,
and the **app's** client authentication exactly as at the token endpoint (`client_secret_basic` or
`client_secret_post`; a public app sends only `client_id`). Listed in the server metadata as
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

- The token goes through the same lookup as every bearer token, so expiry, deactivated users and
  users marked for deletion are covered in one place.
- Failed client authentication is 401 `invalid_client` and counts toward a per-address limit.
  Inactive answers do not: they come from the app's address, and a stranger sending rubbish to the
  app could otherwise lock it out.
- An active answer updates the grant's last use like a normal request does.
- Apps may cache an active answer for at most 60 seconds and never past `exp`. Revoking an
  assistant therefore takes effect within a minute; the standard says so.

### Ending a connection

- **The user removes it** under Connected apps: that grant only. The list shows
  "Claude, for Checklists" (`resourceName`). `RevokeConnectedApp` ends all access when the *client*
  is an app; here the client is the assistant, so the plain branch applies.
- **The app goes** (uninstall, `app:disconnect`, `app:delete`, changed permissions, a new approval):
  `ListClientGrants` and `RevokeClientGrants` also match `resource_client_id`, and
  `DeleteClientCodes` drops matching codes. Everything built on them (locking the affected users,
  revoking tokens) then covers assistants too. The approval check makes it safe even if a path is
  missed.
- **Reclaim, deactivation, user deletion**: unchanged, all of the user's grants go.

After an uninstall, a cached answer could let a call reach the app for up to 60 seconds. The app must
not recreate the user: its MCP calls act only for users it already has, and its deletion handler
drops the user's cached answers.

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
- `appmcp`: bearer middleware (introspection, a cache keyed by the token's hash, 60 s for active
  and 10 s for inactive answers, bounded; a per-address limit on refused tokens; anything without
  the `eco_oat_` form is refused without asking Econumo) and the go-sdk Streamable HTTP server,
  stateless with JSON responses as in Econumo. It checks `aud` and `iss` against the app's own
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
| A token for Econumo's `/mcp` is sent to an app | inactive; the challenge scope prevents issuing it by accident |
| A page imitates an app's address | only the exact address of an app visible to the user is accepted |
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
- `econumo-apps`: metadata and challenge, cache and limit, 503 when Econumo is down, every tool
  through the MCP protocol, and that no call creates a user.
- End to end with a real client, first as an experiment and again at the end: Claude Code connects
  to a second origin through Econumo's sign-in, adds an item, and is refused after an uninstall.

## Order of work

1. Experiment: the smallest version of the sign-in with a stub app and a real client. It confirms
   that clients send `resource` and accept a sign-in server on another origin. If not, the design
   changes before more is built.
2. Econumo: manifest, migration, sign-in, introspection, ending connections, interface, documents.
3. `econumo-apps`: shared code, then the Checklists tools.
4. `econumo/skills`.

Econumo is released first. An app with the new manifest field on an older Econumo loses nothing: the
field is dropped and no address is shown.

## Later

- Share gets a server when there is something useful to offer.
- Client ID Metadata Documents, which the MCP specification now prefers over registration.

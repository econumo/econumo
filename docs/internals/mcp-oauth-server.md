# MCP endpoint and OAuth server

The `/mcp` edge and `internal/authserver`, Econumo as an OAuth 2.1 SERVER for MCP clients.
Fuller sources: spec `2026-10-03-mcp-oauth-design.md`, for apps' own MCP servers spec
`2026-12-22-app-mcp-servers-design.md`, guide `docs/mcp-setup.md`. Embedded apps
build on this server: see `embedded-apps.md`. Requests made with its tokens are recorded in the
audit log: see `audit-log.md`.

## The `/mcp` endpoint

`/mcp` is a second HTTP edge on the root mux, outside `/api`: the official Go SDK's Streamable
HTTP handler in stateless JSON-response mode, same bearer auth as REST. Shared infra in
`internal/web/mcp/`; features register tools from `internal/<feature>/mcp/`. Its golden suite
is `internal/test/mcpparity/`.

- **No open streams**: the server declares its capabilities itself (`capabilities()`), without
  list-changed or resource notifications. With the SDK's defaults `subscriptions/listen` opens
  an event stream in spite of the JSON mode, which outlives a revoked token and holds up the
  shutdown. A capability a client can subscribe to must not be added without solving both.
- **Batches**: at most 50 messages in one JSON-RPC batch, else HTTP 400 and nothing runs
  (`batch.go`). Protocol versions from 2025-06-18 on have no batches at all.

## OAuth server

`internal/authserver` is a hand-written OAuth 2.1 server so MCP clients connect by URL (guide
`docs/mcp-setup.md`, spec `2026-10-03-mcp-oauth-design.md`):

- Enabled only when `ECONUMO_URL` is an `https://` origin with no path (plain http only on
  loopback). Otherwise the seven public routes (the three discovery documents, `/oauth/register`,
  `/oauth/token`, `/oauth/introspect`, `/oauth/app-data-deletion`) answer a JSON 404 and already-issued OAuth
  tokens stop being admitted.
- Dynamic client registration (`POST /oauth/register`), PKCE S256 only, consent at the SPA
  route `/oauth/authorize` (the SPA calls `get-authorization-request` then
  `approve-authorization`/`decline-authorization`). Token errors are RFC 6749 JSON, not the
  envelope.
- Scopes (frozen; for `resource` empty or Econumo's own `/mcp`, else see the next section): requested scopes containing `read` and not `mcp` grant `read`; anything
  else grants `mcp`, except that a request naming `users`, `write`, `import`, `notifications`, `ai` or
  `app` (alone or next to `read`/`mcp`) is refused with `invalid_scope` (app permissions are granted only through the embedded
  flow, scope `app`: `embedded-apps.md`). `mcp` tokens are admitted only on `/mcp`; `read`
  tokens only on `GET` of the nine `RedirectRead` routes of `middleware.AppAccessRoutes`,
  never on the five app-only routes (`set-app-launcher`, the two notification routes,
  `ask-ai`, `make-ai-decision`), even of the same client. Everything else gets the frozen 401.
- Expired authorization codes are deleted on boot and hourly, 1000 per statement
  (`authserver.CodePurger`).
- Access tokens are `eco_oat_` rows, fixed 1 h; refresh tokens rotate, a replay of an old one
  revokes the grant (the most recent one within 60 s is only refused). A new code exchange
  replaces the user's other grants for that client, except for a global or embeddable app,
  whose grants for one user coexist (two Claude accounts on one Econumo account, one embedded
  app per device; redirect-flow and app grants share the cap) up to `MaxGlobalGrantsPerUser`,
  beyond which the least recently used one is revoked.
- A self-registered app belongs to its first approver (`authserver.app_not_yours` for anyone
  else, checked before the redirect URI); global apps come from the CLI's `app:register`.
- The reclaim (`reset-password`, `user:change-password`) and `user:deactivate` (API and CLI)
  revoke every grant and clear app approvals; `update-password` keeps them, like PATs.

## Assistants connected to an app's own MCP server

An app with a manifest `mcp` path, official or installed by address, is an OAuth resource of its
own: `appAddress` = `app_origin` + `mcp`, compared as exact text
(`internal/authserver/appresource.go`); https, or http on loopback, whatever
`ECONUMO_APPS_ALLOW_HTTP` says.
The app side of the protocol is the guide's chapter "An MCP server for AI assistants"
(`docs/apps.md`).

- `resolveTarget` is the one rule for what `resource` and `scope` ask for, at consent, approval,
  exchange and refresh. Empty or Econumo's `/mcp`: as above, but `app_mcp` there is `invalid_target`
  (a client that dropped the `resource` must not get all Econumo data). An app's address: scope
  `app_mcp`, asked for or left out; other scopes alone are `invalid_scope`. Anything else, two
  official apps at one address, an embeddable client asking, or a repeated `resource`:
  `invalid_target`. The SPA joins repeated values with a space and `get-authorization-request` does
  the same, so they name nothing; the token endpoint counts them.
- `appAt` depends on the user: at one address the official app wins, else the one this user
  installed (each user has their own client). `FindAppsByOrigin` reads only global apps and the
  user's own, so another user's app gives the answer of an unknown address. An official app
  registered later at such an address blocks the connections to users' own copies without ending
  them; `app:make-global` keeps the owner's.
- `app_mcp` is not in `scopes_supported` (clients of `/mcp` would start asking for it), no
  personal token can carry it, and `AuthWith` admits it nowhere: `user.Service.Authenticate`
  refuses it before any write (no last use, activity or timezone).
- `appReady`: the user can connect now. The app is not inert and serves this issuer, is approved
  under the live manifest, has signed the user in at its current origin (`connected_origin`,
  which a data deletion request depends on) and has no open deletion there. The consent page gets
  `appReady: false` and offers to open the app; an approval sent anyway is
  `authserver.app_mcp_not_ready`. A read-only account may approve.
- `approve-authorization` carries `appApproval`, the approval the page showed, and refuses
  another. The permissions listed there are the state when the page was shown: the user turning
  an optional one on later keeps the `approval_id`, so assistants stay connected.
- Codes and grants store `resource`, `resource_client_id` and `resource_approval_id`; `resource`
  `""` on a grant is Econumo's own (`sameResource`). Every exchange, refresh and introspection
  requires that approval to be the current one. Replacement and the cap for global clients count
  grants of the same `resource` only, so one registration can hold Econumo and several apps.
- Lock order: the user row, then the client rows in id order, each in its strongest mode from
  the start (`lockClients`): approval locks the assistant exclusively and the app shared,
  exchange and refresh share both.
- `POST /oauth/introspect` (RFC 7662). An app with a secret must show it, and may add `resource`.
  One without a secret sends `resource`, its own configured address, and may leave out the client
  id: installed by address, it has a client per user and can't know which before the answer. A sent
  `resource` or client id that is not the grant's is inactive. A token for an app with a secret,
  asked about without it, is 401 `invalid_client`, checked after the resource and before the app's
  state, so a misconfigured server gets an error and not a verdict. A client that is no app is
  refused. Without a secret nothing proves who asks, and nothing needs to: whoever holds a token can
  already use it at the app. Every token not good for that app now is a bare `{"active": false}`; a
  failure to find out is an error, which the app answers as 503. Only refused client authentication
  is limited (60 a minute per address), and only after the check, since all of an app's calls come
  from one address. An active answer stamps the last use of token and grant; it does not prolong the
  grant, only a refresh does.
- Ending: uninstall, `app:disconnect`, `app:delete`, a changed permission list or a new approval
  of the app takes the assistants' grants and codes along (`IsFor`, `RevokeClientGrants`,
  `DeleteClientCodes`). A changed or removed `mcp` path ends only those (`dropAssistants`), also
  from the daily refresh, and is logged as "app mcp address changed, assistants disconnected"
  with the client id and the number of grants. Revoking such a connection under Connected apps
  ends that grant alone, also when the assistant has become an app itself.
- Replaying a spent refresh token while the app is off (`ECONUMO_APPS`) or lists another server
  in `issuers` is refused and revokes nothing, as for the app's own grants.
- An assistant's calls to the app never reach Econumo: no audit row, no
  `ECONUMO_RATE_LIMIT_APP`.

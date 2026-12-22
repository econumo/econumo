# MCP endpoint and OAuth server

The `/mcp` edge and `internal/authserver`, Econumo as an OAuth 2.1 SERVER for MCP clients.
Fuller sources: spec `2026-10-03-mcp-oauth-design.md`, guide `docs/mcp-setup.md`. Embedded apps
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
  loopback). Otherwise the six public routes (the three discovery documents, `/oauth/register`,
  `/oauth/token`, `/oauth/app-data-deletion`) answer a JSON 404 and already-issued OAuth
  tokens stop being admitted.
- Dynamic client registration (`POST /oauth/register`), PKCE S256 only, consent at the SPA
  route `/oauth/authorize` (the SPA calls `get-authorization-request` then
  `approve-authorization`/`decline-authorization`). Token errors are RFC 6749 JSON, not the
  envelope.
- Scopes (frozen): requested scopes containing `read` and not `mcp` grant `read`; anything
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

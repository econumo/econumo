# Authentication

Tokens, revocation, the credentials fence and provider sign-in. Fuller sources: specs
`2026-07-10-opaque-tokens-sessions-design.md`, `2026-07-09-credentials-algorithm-design.md`,
`2026-09-07-oauth-login-design.md`; guide `docs/oidc-setup.md`. The OAuth SERVER for MCP clients
is a different thing: `mcp-oauth-server.md`.

- Opaque bearer tokens, stored as `hex(sha256(token))` in `access_tokens`. Kinds: `session`
  (sliding 30 days, touched at most every 5 minutes), `personal` (PAT, fixed optional expiry,
  shown once), `oauth` (MCP OAuth server). Scopes: `full`, `ingest` (PAT that may only call
  `/api/v1/import/ingest-*`), `mcp`, `read` (OAuth redirect flow), `app` (OAuth, embedded
  apps; what it reaches is the approval's granted permissions, see `embedded-apps.md`); the
  OAuth ones are never a personal token's. There is no token refresh for sessions.
- The `user` feature owns authentication; the middleware seam is
  `middleware.TokenAuthenticator`.
- **Revocation**: `update-password` rotates the credential and revokes the OTHER sessions,
  keeping PATs and linked identities. `user:deactivate` revokes sessions and PATs.
  `reset-password` and CLI `user:change-password` are the account RECLAIM
  (`user.reclaimCredentials`): they revoke every session and PAT, drop pending grants, and
  unlink every external identity whose provider vouches for a different address. Data sharing
  (connections, budget grants) is never touched.
- **Credentials fence** (`users.credentials_generation`): any flow that reads evidence and
  writes later captures the generation and presents it at write time; session and identity
  inserts are conditional on it INSIDE the SQL (`…IfGeneration`). Checking in Go would be the
  race. It is paired with the user row lock (`Repository.LockRow`): every write to an existing
  user row and every credential mint takes it before reading. Reset, verification and
  email-change codes are issued and consumed under the same lock.
- **Provider sign-in** (`internal/oauth`): state-carrying redirect, verified ID token, then a
  one-time 60-second handoff code exchanged for a session, bound to a flow secret held by the
  client that started it. Auto-link by verified email happens only into a PASSWORDLESS
  account; a match on an account with a password is refused (`account_exists_password`). An
  unverified email is refused for every intent. A link started from Settings writes nothing
  on the callback: the authenticated `complete-link` does. Identities are keyed by
  `(provider, issuer, subject)`.
- Every change to the set of sign-in methods emails the owner a notice, CC'd to the addresses
  the linked providers reported. Code emails are never CC'd.

# Sign in with Apple token revocation

Status: approved by the owner 2026-12-13 (encrypted storage, revoke on the account wipe only;
scope reduced the same day, see "Deliberately dropped").

## Why

Apple requires an app that offers Sign in with Apple to revoke the user's Apple tokens when the
account is deleted (App Review 5.1.1(v), Apple's `/auth/revoke` endpoint). It blocks the Mac App
Store submission of the desktop app, whose Cloud choice signs in to `app.econumo.com`. Today the
server exchanges the Apple code at Apple's token endpoint but drops the `refresh_token`, so there
is nothing to revoke.

## Goals

- Keep each Apple identity's refresh token, encrypted at rest, and revoke it at Apple when the
  account is wiped.
- Never fail or slow down a user action because Apple is unreachable.

## Non-goals and anti-goals

- No revocation for Google or the custom OIDC provider (no such requirement).
- No use of the refresh token for anything else: it is never refreshed, read back to the user,
  logged, or put in an error, a golden or an API response.
- Identities created before this ships carry no token and cannot be revoked until their next
  Apple sign-in stores one. No backfill is possible.

## Design

- **Key.** New optional setting `ECONUMO_OAUTH_APPLE_TOKEN_KEY`: 32 random bytes, standard
  base64 (`openssl rand -base64 32`). Malformed = boot failure without echoing the value. Absent
  while the Apple slot is configured = tokens are not stored and one boot WARN says revocation
  is off. Not part of the Apple slot's all-or-nothing rule, so existing installations keep
  booting. Desktop mode ignores it (no providers there). Documented in `docs/full.env.example`
  and `docs/oidc-setup.md`.
- **Cipher.** AES-256-GCM, random 12-byte nonce, stored as text `v1:` + base64(nonce ||
  ciphertext). The identity row id is the additional data, so a ciphertext copied to another
  row does not decrypt.
- **Storage.** One nullable column, `users_identities.refresh_token_enc` (both engines, one
  migration numbered above every migration on `main`). Write-only for the API: no list or
  lookup query selects it; only the wipe reads it.
- **Capture.** The oidc client decodes `refresh_token` from the token response. The callback
  stores it, sealed, wherever it writes an Apple identity, inside the same fenced write:
  provider sign-in creating the identity, sign-up, auto-link, and a returning sign-in (the
  newest token replaces the older one; a response without one keeps the stored value). An
  auto-link that repoints the slot's row to another issuer/subject keeps only the new token, or
  none; the old one is dropped, not revoked. A Settings link writes its identity in
  `complete-link`, a later request, so it stores no token; the identity gets one on its next
  Apple sign-in.
- **Revoke.** Only in the account wipe: the inactivity pass, `schedule-user-deletion`'s desktop
  wipe (a no-op there, no providers) and `user:delete`. The wipe reads the tokens of the user's
  Apple identities inside its transaction, before the cascade removes the rows (`FOR UPDATE` on
  PostgreSQL, so a returning sign-in cannot store a newer token in between; SQLite's single
  writer already serializes them), and registers the revoke with `TxManager.AfterCommit`, so a
  rolled-back wipe revokes nothing and a nested call fires only on the outermost COMMIT. A hook
  survives a rolled-back savepoint, so before decrypting it checks the identity row is gone and
  skips with a WARN if it is still there. After commit it calls `POST
  https://appleid.apple.com/auth/revoke` (`client_id`, the existing ES256 `client_secret` JWT,
  `token`, `token_type_hint=refresh_token`) inline, best effort, with a 5 s timeout on a
  detached context. Never retried; a failure or a token that no longer decrypts (key changed)
  logs one WARN with the identity id and `err_type` only, and the wipe stays committed. The CLI
  commands that wipe (`user:delete`, `user:purge-deleted`) build the same services as `serve`,
  so they revoke and refuse to run with an unusable Apple key, like the server refuses to boot;
  other commands do not need the key.
- **Tests.** Cipher round trip and tamper/row-swap rejection; key parsing (absent, malformed,
  desktop); token decoded and stored on sign-in, sign-up, auto-link, re-sign-in and repoint; no
  storage without the key or for other providers; the wipe revokes once after commit (request
  body checked against a fake Apple endpoint, `oidctest`), a rolled-back wipe revokes nothing,
  Apple down logs one WARN and the wipe still commits; unlink and reclaim revoke nothing; a
  guard that no API response or log line carries the token.

## Deliberately dropped

The first implementation also revoked on Settings unlink, on the credential reclaim
(reset-password, `user:change-password`) and on a repoint, carried link tokens on
`oauth_handoffs` into `complete-link`, and ran revokes on a background dispatcher drained at
shutdown. All of it was removed:

- Apple requires revocation on account deletion only; unlink and reclaim are not required.
- A revoke ends Apple's whole grant for the app, so every non-wipe path needed race handling
  (a post-commit re-check that no identity still holds the subject, `DELETE ... RETURNING` on
  handoffs, lock-order changes in `complete-link`). Those races cost more than they are worth.
- Deleting or overwriting an identity row drops its token; nothing else is needed for the
  paths that are not deletions.
- An inline 5 s call after the wipe commits is cheap: the wipe is a background pass or a CLI
  command, never a user request.

## Approaches considered

1. Plain column, no encryption: simplest; owner preferred encryption at rest.
2. Encryption with a key derived from the Apple `.p8` key: no new setting, but rotating the
   Apple key silently orphans every stored token. Rejected for that coupling.
3. **Chosen:** a dedicated optional key setting, AES-GCM with the row id bound in.

## Left to the builder

Where the cipher lives (`internal/infra/oidc`) and how the revoke client is injected for tests
(`oauth.Service.EnableAppleRevocation`, wired in `internal/server/services.go`).

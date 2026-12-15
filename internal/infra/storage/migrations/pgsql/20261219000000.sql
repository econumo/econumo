-- Sign in with Apple token revocation (docs/superpowers/specs/2026-12-13-apple-token-revocation-design.md).
-- refresh_token_enc holds an Apple identity's refresh token, sealed with
-- ECONUMO_OAUTH_APPLE_TOKEN_KEY and bound to the row id; it is read only by the
-- account wipe, to revoke the token once the account is gone.
ALTER TABLE users_identities ADD COLUMN refresh_token_enc TEXT;

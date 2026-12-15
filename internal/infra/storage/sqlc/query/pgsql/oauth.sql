-- OAuth feature queries: identities, in-flight states, one-shot handoffs.

-- name: GetIdentityByProviderSubject :one
SELECT id, user_id, provider, issuer, subject, email, created_at, updated_at
FROM users_identities
WHERE provider = $1 AND issuer = $2 AND subject = $3;

-- name: GetIdentityByUserProvider :one
SELECT id, user_id, provider, issuer, subject, email, created_at, updated_at
FROM users_identities
WHERE user_id = $1 AND provider = $2;

-- name: ListIdentitiesByUser :many
SELECT id, user_id, provider, issuer, subject, email, created_at, updated_at
FROM users_identities
WHERE user_id = $1
ORDER BY created_at, id;

-- name: CountIdentitiesByUser :one
SELECT COUNT(*) FROM users_identities WHERE user_id = $1;

-- name: InsertIdentityIfGeneration :execrows
-- See the sqlite sibling.
INSERT INTO users_identities (id, user_id, provider, issuer, subject, email, created_at, updated_at, refresh_token_enc)
SELECT sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(provider), sqlc.arg(issuer), sqlc.arg(subject), sqlc.arg(email),
       sqlc.arg(created_at), sqlc.arg(updated_at), sqlc.narg(refresh_token_enc)
WHERE EXISTS (SELECT 1 FROM users u WHERE u.id = sqlc.arg(owner_id) AND u.credentials_generation = sqlc.arg(credentials_generation));

-- name: UpdateIdentityIfGeneration :execrows
UPDATE users_identities
SET issuer = sqlc.arg(issuer), subject = sqlc.arg(subject), email = sqlc.arg(email), updated_at = sqlc.arg(updated_at),
    refresh_token_enc = COALESCE(sqlc.narg(refresh_token_enc), refresh_token_enc)
WHERE users_identities.id = sqlc.arg(id)
  AND EXISTS (SELECT 1 FROM users u WHERE u.id = users_identities.user_id AND u.credentials_generation = sqlc.arg(credentials_generation));

-- name: GetIdentityRefreshToken :one
-- Read only by the account wipe, under a row lock so a returning sign-in cannot
-- store a newer token between this read and the cascade delete.
SELECT id, refresh_token_enc FROM users_identities WHERE user_id = $1 AND provider = $2 FOR UPDATE;

-- name: IdentityExists :one
SELECT EXISTS (SELECT 1 FROM users_identities WHERE id = $1);

-- name: ClearIdentityRefreshToken :exec
UPDATE users_identities SET refresh_token_enc = NULL WHERE id = $1;

-- name: DeleteIdentityByUserProvider :execrows
DELETE FROM users_identities WHERE user_id = $1 AND provider = $2;

-- name: InsertOAuthState :exec
INSERT INTO oauth_states (state_hash, provider, nonce, code_verifier, flow_hash, client, intent, link_user_id, created_at, expires_at, return_port, return_nonce)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12);

-- name: GetOAuthState :one
SELECT state_hash, provider, nonce, code_verifier, flow_hash, client, intent, link_user_id, created_at, expires_at, return_port, return_nonce
FROM oauth_states
WHERE state_hash = $1;

-- name: DeleteOAuthState :execrows
DELETE FROM oauth_states WHERE state_hash = $1;

-- name: DeleteOAuthStatesByLinkUser :execrows
DELETE FROM oauth_states WHERE link_user_id = $1;

-- name: DeleteExpiredOAuthStates :execrows
DELETE FROM oauth_states WHERE expires_at < $1;

-- name: InsertOAuthHandoff :exec
INSERT INTO oauth_handoffs (code_hash, kind, user_id, provider, issuer, subject, email, flow_hash, id_token, created_at, expires_at, credentials_generation)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12);

-- name: GetOAuthHandoff :one
SELECT code_hash, kind, user_id, provider, issuer, subject, email, flow_hash, id_token, created_at, expires_at, credentials_generation
FROM oauth_handoffs
WHERE code_hash = $1;

-- name: DeleteOAuthHandoff :execrows
DELETE FROM oauth_handoffs WHERE code_hash = $1;

-- name: DeleteOAuthHandoffsByUser :execrows
DELETE FROM oauth_handoffs WHERE user_id = $1;

-- name: DeleteOAuthHandoffsByUserProvider :execrows
DELETE FROM oauth_handoffs WHERE user_id = $1 AND provider = $2;

-- name: DeleteExpiredOAuthHandoffs :execrows
DELETE FROM oauth_handoffs WHERE expires_at < $1;

-- name: GetUserByID :one
SELECT id, email, name, avatar, password, salt, created_at, updated_at, is_active, algorithm, access_level, access_until, timezone, email_verified, credentials_generation
FROM users
WHERE id = ?;

-- name: ListUserIDs :many
SELECT id FROM users;

-- name: ListActiveUserIDs :many
SELECT id FROM users WHERE is_active = TRUE ORDER BY created_at, id;

-- name: ListConnectableUserIDs :many
-- Auto-connect candidates: an unverified address is connected only once it
-- is verified.
SELECT id FROM users WHERE is_active = TRUE AND email_verified = TRUE ORDER BY created_at, id;

-- name: InsertUser :exec
INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpsertUser :exec
INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active, access_level, access_until, email_verified)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
    identifier = excluded.identifier,
    email      = excluded.email,
    name       = excluded.name,
    avatar = excluded.avatar,
    password   = excluded.password,
    salt       = excluded.salt,
    algorithm  = excluded.algorithm,
    updated_at = excluded.updated_at,
    is_active  = excluded.is_active,
    access_level = excluded.access_level,
    access_until = excluded.access_until,
    email_verified = excluded.email_verified;

-- name: LockUserRow :exec
-- The row lock behind every existing-row write and credential mint (see
-- user.Repository.LockRow). SQLite has no row-level lock modes, so this stays
-- a no-op UPDATE to take the row's write lock; the single-writer pool already
-- serializes concurrent transactions regardless, so the extra tuple version
-- this writes per call is not worth chasing here (unlike PostgreSQL, which
-- uses SELECT ... FOR NO KEY UPDATE instead, see the pgsql query).
UPDATE users SET updated_at = updated_at WHERE id = ?;

-- name: BumpUserCredentialsGeneration :execrows
UPDATE users SET credentials_generation = credentials_generation + 1 WHERE id = ?;

-- name: UpdateUserPasswordIfGeneration :execrows
-- The opportunistic legacy-hash upgrade writes ONLY the credential columns and
-- only under the generation the login verified the hash under, so a reset
-- committing mid-login is never overwritten by a stale aggregate save.
UPDATE users SET password = ?, salt = ?, algorithm = ?, updated_at = ?
WHERE id = ? AND credentials_generation = ?;

-- name: UpdateUserEmailIfPasswordlessAndGeneration :execrows
-- The oauth email-drift mirror writes the provider's new address onto the
-- primary email only while the account is still passwordless and still at the
-- generation the callback resolved it under: a password reset committing after
-- those checks must keep the recovered account's own address.
UPDATE users SET email = ?, email_verified = 1, updated_at = ?
WHERE id = ? AND credentials_generation = ? AND algorithm = 'none';

-- name: UpdateUserEmailIfGeneration :execrows
-- The confirm-email-change path writes ONLY the email columns, under the
-- generation it read after taking the user row's lock, so a stale aggregate can
-- never be saved over an account a reset has just reclaimed.
UPDATE users SET email = ?, email_verified = 1, updated_at = ?
WHERE id = ? AND credentials_generation = ?;

-- name: UpdateUserLanguage :exec
UPDATE users SET language = ? WHERE id = ?;

-- name: GetUserTimezone :one
SELECT timezone FROM users WHERE id = ?;

-- name: UpdateUserTimezone :exec
UPDATE users SET timezone = ? WHERE id = ?;

-- name: GetUserLanguage :one
SELECT language FROM users WHERE id = ?;

-- name: GetUserByEmail :one
SELECT id, email, name, avatar, password, salt, created_at, updated_at, is_active, algorithm, access_level, access_until, timezone, email_verified, credentials_generation
FROM users
WHERE email = sqlc.arg(normalized) OR email = sqlc.arg(exact)
-- A row that collided when addresses were normalized keeps its own spelling, so the
-- account that exact spelling names wins over the normalized one.
ORDER BY email = ?2 DESC
LIMIT 1;

-- name: ExistsUserByEmail :one
SELECT EXISTS(SELECT 1 FROM users WHERE email = sqlc.arg(normalized) OR email = sqlc.arg(exact));

-- name: ListUserEmailsOldestFirst :many
SELECT id, email FROM users ORDER BY created_at, id;

-- name: GetUserIDByExactEmail :one
SELECT id FROM users WHERE email = sqlc.arg(email);

-- name: SetUserEmail :exec
UPDATE users SET email = sqlc.arg(email) WHERE id = sqlc.arg(id);

-- name: ListActiveUserIDsWithWritableAccounts :many
-- Active users who own a live account or hold an accepted admin/user grant on
-- one (the transaction feature's write-access rule): low balance recipients.
-- A user who turned the warnings off is left out; their open rows still
-- resolve through the notification feature's own list.
SELECT u.id FROM users u
WHERE u.is_active = 1
AND NOT EXISTS (
  SELECT 1 FROM users_options o
  WHERE o.user_id = u.id AND o.name = 'notify_low_balance' AND o.value = '0')
AND (
  EXISTS (SELECT 1 FROM accounts a WHERE a.user_id = u.id AND a.is_deleted = 0)
  OR EXISTS (
    SELECT 1 FROM accounts_access aa JOIN accounts a ON a.id = aa.account_id
    WHERE aa.user_id = u.id AND aa.is_accepted = 1 AND aa.role IN (0, 1) AND a.is_deleted = 0))
ORDER BY u.id;

-- name: ListMarketingUsers :many
-- The newest session is joined by its id from one ordered LIMIT 1 lookup per
-- user (not MAX, which types as an untyped value, and not a NOT EXISTS self
-- join, which rescans the user's tokens per candidate). Ties on last_used_at
-- fall to the higher token id. The repo reports users.last_active_at (the
-- activity stamp the inactivity rule reads) when set, else the session's
-- last_used_at; a SQL COALESCE would be typed NOT NULL by sqlc.
SELECT u.id, u.email, u.name, u.language, u.is_active, u.email_verified, u.access_level, u.access_until, u.created_at, t.last_used_at, u.last_active_at, o.value AS onboarding
FROM users u
LEFT JOIN access_tokens t ON t.id = (
    SELECT n.id FROM access_tokens n
    WHERE n.user_id = u.id AND n.kind = 'session'
    ORDER BY n.last_used_at DESC, n.id DESC
    LIMIT 1
)
LEFT JOIN users_options o ON o.user_id = u.id AND o.name = 'onboarding'
WHERE u.id > sqlc.arg(after_user_id)
ORDER BY u.id
LIMIT sqlc.arg(row_limit);

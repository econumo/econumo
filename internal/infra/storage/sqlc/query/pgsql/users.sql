-- name: GetUserByID :one
SELECT id, email, name, avatar, password, salt, created_at, updated_at, is_active, algorithm, access_level, access_until, timezone, email_verified, credentials_generation
FROM users
WHERE id = $1;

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
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11);

-- name: UpsertUser :exec
INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active, access_level, access_until, email_verified)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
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

-- name: LockUserRow :one
-- The row lock behind every existing-row write and credential mint (see
-- user.Repository.LockRow). FOR NO KEY UPDATE is the same lock mode the old
-- no-op UPDATE took (it touched no key column), without writing a tuple
-- version per login: self-conflicting, so the two-pool test and the reclaim
-- ordering are unchanged. Plain FOR UPDATE would be strictly stronger and
-- also conflict with FOR KEY SHARE, the lock every FK check against this row
-- takes from ~24 child tables, so it would block concurrent inserts of any
-- row belonging to this user. The adapter maps no-rows to success: a missing
-- user must keep succeeding silently.
SELECT id FROM users WHERE id = $1 FOR NO KEY UPDATE;

-- name: BumpUserCredentialsGeneration :execrows
UPDATE users SET credentials_generation = credentials_generation + 1 WHERE id = $1;

-- name: UpdateUserPasswordIfGeneration :execrows
-- The opportunistic legacy-hash upgrade writes ONLY the credential columns and
-- only under the generation the login verified the hash under, so a reset
-- committing mid-login is never overwritten by a stale aggregate save.
UPDATE users SET password = $1, salt = $2, algorithm = $3, updated_at = $4
WHERE id = $5 AND credentials_generation = $6;

-- name: UpdateUserEmailIfPasswordlessAndGeneration :execrows
-- The oauth email-drift mirror writes the provider's new address onto the
-- primary email only while the account is still passwordless and still at the
-- generation the callback resolved it under: a password reset committing after
-- those checks must keep the recovered account's own address.
UPDATE users SET email = $1, email_verified = TRUE, updated_at = $2
WHERE id = $3 AND credentials_generation = $4 AND algorithm = 'none';

-- name: UpdateUserEmailIfGeneration :execrows
-- See the sqlite sibling: the confirm-email-change path writes only the email
-- columns, under the generation read after the row lock.
UPDATE users SET email = $1, email_verified = TRUE, updated_at = $2
WHERE id = $3 AND credentials_generation = $4;

-- name: UpdateUserLanguage :exec
UPDATE users SET language = $1 WHERE id = $2;

-- name: GetUserTimezone :one
SELECT timezone FROM users WHERE id = $1;

-- name: UpdateUserTimezone :exec
UPDATE users SET timezone = $1 WHERE id = $2;

-- name: GetUserLanguage :one
SELECT language FROM users WHERE id = $1;

-- name: GetUserByEmail :one
SELECT id, email, name, avatar, password, salt, created_at, updated_at, is_active, algorithm, access_level, access_until, timezone, email_verified, credentials_generation
FROM users
WHERE email = sqlc.arg(normalized) OR email = sqlc.arg(exact)
-- A row that collided when addresses were normalized keeps its own spelling, so the
-- account that exact spelling names wins over the normalized one.
ORDER BY email = sqlc.arg(exact) DESC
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
WHERE u.is_active = true
AND NOT EXISTS (
  SELECT 1 FROM users_options o
  WHERE o.user_id = u.id AND o.name = 'notify_low_balance' AND o.value = '0')
AND (
  EXISTS (SELECT 1 FROM accounts a WHERE a.user_id = u.id AND a.is_deleted = false)
  OR EXISTS (
    SELECT 1 FROM accounts_access aa JOIN accounts a ON a.id = aa.account_id
    WHERE aa.user_id = u.id AND aa.is_accepted = true AND aa.role IN (0, 1) AND a.is_deleted = false))
ORDER BY u.id;

-- name: ListReminderCandidates :many
-- Active users who opted in to the daily reminder, with the raw option values
-- (the model applies the defaults and the clamp) and the newest reminder day.
-- The reminder row is joined by its id from one ordered LIMIT 1 lookup: a
-- MAX would be typed as an untyped value.
SELECT u.id, u.timezone,
  lb.value AS notify_low_balance, ib.value AS notify_inbox,
  nf.value AS notify_from, nt.value AS notify_to,
  rh.value AS notify_reminder_hour, n.due_at_key AS latest_reminder_date
FROM users u
JOIN users_options r ON r.user_id = u.id AND r.name = 'notify_reminder' AND r.value = '1'
LEFT JOIN users_options lb ON lb.user_id = u.id AND lb.name = 'notify_low_balance'
LEFT JOIN users_options ib ON ib.user_id = u.id AND ib.name = 'notify_inbox'
LEFT JOIN users_options nf ON nf.user_id = u.id AND nf.name = 'notify_from'
LEFT JOIN users_options nt ON nt.user_id = u.id AND nt.name = 'notify_to'
LEFT JOIN users_options rh ON rh.user_id = u.id AND rh.name = 'notify_reminder_hour'
LEFT JOIN notifications n ON n.id = (
  SELECT x.id FROM notifications x
  WHERE x.user_id = u.id AND x.kind = 'daily_reminder'
  ORDER BY x.due_at_key DESC LIMIT 1)
WHERE u.is_active = true AND u.deletion_marked_at IS NULL
ORDER BY u.id;

-- name: IsUserMarkedForDeletion :one
SELECT EXISTS (SELECT 1 FROM users WHERE id = sqlc.arg(id) AND deletion_marked_at IS NOT NULL);

-- name: HasWritableAccount :one
-- The transaction feature's write rule: an owned live account, or an accepted
-- admin or user grant on one.
SELECT EXISTS (
  SELECT 1 FROM accounts a
  WHERE a.is_deleted = false
    AND (
      a.user_id = sqlc.arg(user_id)
      OR EXISTS (
        SELECT 1 FROM accounts_access aa
        WHERE aa.account_id = a.id AND aa.user_id = sqlc.arg(user_id) AND aa.is_accepted = true AND aa.role IN (0, 1))));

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

-- Write-side queries for the account module (PostgreSQL: $N placeholders). See
-- the sqlite variant for documentation.

-- name: GetAccountByID :one
SELECT id, currency_id, user_id, name, type, icon, is_deleted, created_at, updated_at, transactions_revision, kind, negative_limit
FROM accounts
WHERE id = $1;

-- name: ListDeletedAccounts :many
SELECT id, currency_id, user_id, name, type, icon, is_deleted, created_at, updated_at, transactions_revision, kind, negative_limit
FROM accounts WHERE is_deleted = TRUE ORDER BY id;

-- name: ListAvailableAccounts :many
-- Available accounts: own OR ACCEPTED shared via accounts_access, not deleted
-- (see the sqlite variant, incl. the pending-grant and ORDER BY rationale). $1
-- is reused for both sides so the param stays single.
SELECT DISTINCT a.id, a.currency_id, a.user_id, a.name, a.type, a.icon, a.is_deleted, a.created_at, a.updated_at, a.transactions_revision, a.kind, a.negative_limit
FROM accounts a
LEFT JOIN accounts_access aa ON aa.account_id = a.id
WHERE a.is_deleted = false AND (a.user_id = $1 OR (aa.user_id = $1 AND aa.is_accepted = true))
ORDER BY a.created_at, a.id;

-- name: CountAvailableAccounts :one
SELECT COUNT(*) FROM (
    SELECT DISTINCT a.id
    FROM accounts a
    LEFT JOIN accounts_access aa ON aa.account_id = a.id
    WHERE a.is_deleted = false AND (a.user_id = $1 OR (aa.user_id = $1 AND aa.is_accepted = true))
) t;

-- name: GetAccountTransactionsRevision :one
SELECT transactions_revision FROM accounts WHERE id = $1;

-- name: UpsertAccount :exec
-- type is retired and always 0. kind and negative_limit are written here only
-- on insert: UpdateAccountKind is their one later write, so a copy of the
-- account loaded before a kind change cannot bring the old kind back.
INSERT INTO accounts (id, currency_id, user_id, name, type, icon, is_deleted, created_at, updated_at, kind, negative_limit)
VALUES ($1, $2, $3, $4, 0, $5, $6, $7, $8, $9, $10)
ON CONFLICT (id) DO UPDATE SET
    currency_id = excluded.currency_id,
    name        = excluded.name,
    icon        = excluded.icon,
    is_deleted  = excluded.is_deleted,
    updated_at  = excluded.updated_at;

-- name: UpdateAccountKind :exec
UPDATE accounts SET kind = $1, negative_limit = $2, updated_at = $3 WHERE id = $4;

-- name: GetAccountOption :one
SELECT account_id, user_id, created_at, updated_at, sort_key
FROM accounts_options
WHERE account_id = $1 AND user_id = $2;

-- name: ListAccountOptionsByUser :many
SELECT account_id, user_id, created_at, updated_at, sort_key
FROM accounts_options
WHERE user_id = $1;

-- name: UpsertAccountOption :exec
INSERT INTO accounts_options (account_id, user_id, created_at, updated_at, sort_key)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (account_id, user_id) DO UPDATE SET
    sort_key   = excluded.sort_key,
    updated_at = excluded.updated_at;

-- name: ListAccountIDsByOwner :many
-- Every account the user owns, soft-deleted ones included (the reports).
SELECT id FROM accounts WHERE user_id = $1 ORDER BY id;

-- name: LockAccountsByOwner :many
-- Taken by the user wipe: FOR UPDATE conflicts with the FOR KEY SHARE that an
-- insert referencing the account takes, so no write lands on an account while
-- its owner is being deleted. Id order keeps concurrent lockers deadlock-free.
SELECT id FROM accounts WHERE user_id = $1 ORDER BY id FOR UPDATE;

-- name: ReplaceAccountIcon :execrows
-- A compare-and-set on the icon of a live account: one whose icon changed since
-- it was read, or that was deleted, is left alone and nothing is written.
UPDATE accounts SET icon = $1, updated_at = $2
WHERE id = $3 AND user_id = $4 AND icon = $5 AND is_deleted = FALSE;

-- name: ListWatchedAccounts :many
-- The live accounts the user may write to (owned, or an accepted admin/user
-- grant: the transaction feature's write-access rule) outside the user's
-- hidden folders: the accounts low balance warnings watch for this user.
SELECT a.id, a.currency_id, a.user_id, a.name, a.type, a.icon, a.is_deleted, a.created_at, a.updated_at, a.transactions_revision, a.kind, a.negative_limit
FROM accounts a
WHERE a.is_deleted = false
  AND (a.user_id = $1 OR EXISTS (
    SELECT 1 FROM accounts_access aa
    WHERE aa.account_id = a.id AND aa.user_id = $1 AND aa.is_accepted = true AND aa.role IN (0, 1)))
  AND NOT EXISTS (
    SELECT 1 FROM accounts_folders af JOIN folders f ON f.id = af.folder_id
    WHERE af.account_id = a.id AND f.user_id = $1 AND f.is_visible = false)
ORDER BY a.created_at, a.id;

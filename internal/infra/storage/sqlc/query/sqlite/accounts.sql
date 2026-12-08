-- Write-side queries for the account module (SQLite). Accounts are soft-deleted
-- (is_deleted); per-user ordering lives in accounts_options; folder membership
-- in accounts_folders. The balance is NOT stored -- it is computed from the
-- transactions table (see account_balance.sql).

-- name: GetAccountByID :one
SELECT id, currency_id, user_id, name, type, icon, is_deleted, created_at, updated_at, transactions_revision, kind, negative_limit
FROM accounts
WHERE id = ?;

-- name: ListDeletedAccounts :many
SELECT id, currency_id, user_id, name, type, icon, is_deleted, created_at, updated_at, transactions_revision, kind, negative_limit
FROM accounts WHERE is_deleted = 1 ORDER BY id;

-- name: ListAvailableAccounts :many
-- Available accounts: own OR ACCEPTED shared via accounts_access, not deleted.
-- A pending (not yet accepted) grant confers no access here -- it only rides
-- get-account-list as an inert entry appended separately (see
-- Service.buildAccountList). DISTINCT collapses duplicate rows when multiple
-- grants exist. ORDER BY pins creation order (id tie-break) so both engines
-- return the same row order: get-account-list serves this order (reversed)
-- directly, and an unordered DISTINCT differs between SQLite and PostgreSQL
-- query plans.
SELECT DISTINCT a.id, a.currency_id, a.user_id, a.name, a.type, a.icon, a.is_deleted, a.created_at, a.updated_at, a.transactions_revision, a.kind, a.negative_limit
FROM accounts a
LEFT JOIN accounts_access aa ON aa.account_id = a.id
WHERE a.is_deleted = 0 AND (a.user_id = ? OR (aa.user_id = ? AND aa.is_accepted = 1))
ORDER BY a.created_at, a.id;

-- name: CountAvailableAccounts :one
SELECT COUNT(*) FROM (
    SELECT DISTINCT a.id
    FROM accounts a
    LEFT JOIN accounts_access aa ON aa.account_id = a.id
    WHERE a.is_deleted = 0 AND (a.user_id = ? OR (aa.user_id = ? AND aa.is_accepted = 1))
) t;

-- name: GetAccountTransactionsRevision :one
SELECT transactions_revision FROM accounts WHERE id = ?;

-- name: UpsertAccount :exec
-- type is retired and always 0. kind and negative_limit are written here only
-- on insert: UpdateAccountKind is their one later write, so a copy of the
-- account loaded before a kind change cannot bring the old kind back.
INSERT INTO accounts (id, currency_id, user_id, name, type, icon, is_deleted, created_at, updated_at, kind, negative_limit)
VALUES (?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
    currency_id = excluded.currency_id,
    name        = excluded.name,
    icon        = excluded.icon,
    is_deleted  = excluded.is_deleted,
    updated_at  = excluded.updated_at;

-- name: UpdateAccountKind :exec
UPDATE accounts SET kind = ?, negative_limit = ?, updated_at = ? WHERE id = ?;

-- name: GetAccountOption :one
SELECT account_id, user_id, created_at, updated_at, sort_key
FROM accounts_options
WHERE account_id = ? AND user_id = ?;

-- name: ListAccountOptionsByUser :many
SELECT account_id, user_id, created_at, updated_at, sort_key
FROM accounts_options
WHERE user_id = ?;

-- name: UpsertAccountOption :exec
INSERT INTO accounts_options (account_id, user_id, created_at, updated_at, sort_key)
VALUES (?, ?, ?, ?, ?)
ON CONFLICT (account_id, user_id) DO UPDATE SET
    sort_key   = excluded.sort_key,
    updated_at = excluded.updated_at;

-- name: ListAccountIDsByOwner :many
-- Every account the user owns, soft-deleted ones included (the reports).
SELECT id FROM accounts WHERE user_id = ? ORDER BY id;

-- name: ReplaceAccountIcon :execrows
-- A compare-and-set on the icon of a live account: one whose icon changed since
-- it was read, or that was deleted, is left alone and nothing is written.
UPDATE accounts SET icon = ?, updated_at = ?
WHERE id = ? AND user_id = ? AND icon = ? AND is_deleted = FALSE;

-- name: ListWatchedAccounts :many
-- The live accounts the user may write to (owned, or an accepted admin/user
-- grant: the transaction feature's write-access rule) outside the user's
-- hidden folders: the accounts low balance warnings watch for this user.
SELECT a.id, a.currency_id, a.user_id, a.name, a.type, a.icon, a.is_deleted, a.created_at, a.updated_at, a.transactions_revision, a.kind, a.negative_limit
FROM accounts a
WHERE a.is_deleted = 0
  AND (a.user_id = ?1 OR EXISTS (
    SELECT 1 FROM accounts_access aa
    WHERE aa.account_id = a.id AND aa.user_id = ?1 AND aa.is_accepted = 1 AND aa.role IN (0, 1)))
  AND NOT EXISTS (
    SELECT 1 FROM accounts_folders af JOIN folders f ON f.id = af.folder_id
    WHERE af.account_id = a.id AND f.user_id = ?1 AND f.is_visible = 0)
ORDER BY a.created_at, a.id;

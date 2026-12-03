-- Write-side queries for the category module (PostgreSQL engine, $N placeholders).

-- name: GetCategoryByID :one
SELECT id, user_id, name, type, icon, is_archived, created_at, updated_at, sort_key
FROM categories
WHERE id = $1;

-- name: CountCategoriesByOwner :one
SELECT COUNT(*) FROM categories WHERE user_id = $1;

-- name: ListCategoriesByOwner :many
SELECT id, user_id, name, type, icon, is_archived, created_at, updated_at, sort_key
FROM categories
WHERE user_id = $1
ORDER BY sort_key, id;

-- name: UpsertCategory :exec
INSERT INTO categories (id, user_id, name, type, icon, is_archived, created_at, updated_at, sort_key)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (id) DO UPDATE SET
    user_id     = excluded.user_id,
    name        = excluded.name,
    sort_key    = excluded.sort_key,
    type        = excluded.type,
    icon        = excluded.icon,
    is_archived = excluded.is_archived,
    updated_at  = excluded.updated_at;

-- name: DeleteCategory :exec
DELETE FROM categories WHERE id = $1;

-- name: ReassignCategoryTransactions :exec
UPDATE transactions SET category_id = $1 WHERE category_id = $2;

-- The operation_requests_ids idempotency queries moved to operations.sql (shared
-- across modules that take a client-supplied operation id).

-- name: ReassignCategoryRecurring :exec
UPDATE recurring_transactions SET category_id = $1 WHERE category_id = $2;

-- name: ListCategoriesByIDs :many
-- ids is a JSON array of category ids (see the sqlite variant).
SELECT id, user_id, name, type, icon, is_archived, created_at, updated_at, sort_key
FROM categories
WHERE id IN (SELECT CAST(e AS uuid) FROM jsonb_array_elements_text(CAST(sqlc.arg(ids)::text AS jsonb)) e);

-- name: ReplaceCategoryIcon :execrows
-- A compare-and-set on the icon: a category whose icon changed since it was
-- read is left alone, and nothing is written.
UPDATE categories SET icon = $1, updated_at = $2
WHERE id = $3 AND user_id = $4 AND icon = $5;

-- name: LockCategoryRow :one
-- Taken by a delete or merge after the debt budgets are locked and before the
-- debts attached to the category are deleted or moved: FOR UPDATE conflicts
-- with the FOR KEY SHARE a debt create takes on the row, so the delete or
-- merge waits for that write to commit and then sees its debt.
SELECT id FROM categories WHERE id = $1 FOR UPDATE;

-- name: LockKeptCategoryRow :one
-- The merge target's lock. The target is kept, so it needs no FOR UPDATE, and
-- FOR NO KEY UPDATE lets the FOR KEY SHARE of a foreign key check pass: a
-- transaction moved onto the target while the merge runs does not wait on it
-- holding its row, which the merge's reassignment would then wait for
-- (deadlock).
SELECT id FROM categories WHERE id = $1 FOR NO KEY UPDATE;

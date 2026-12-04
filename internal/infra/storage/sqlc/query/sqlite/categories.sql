-- Write-side queries for the category module. The read-side queries live in
-- category_read.sql to keep the CQRS boundary visible (matching users.sql vs
-- user_read.sql).

-- name: GetCategoryByID :one
SELECT id, user_id, name, type, icon, is_archived, created_at, updated_at, sort_key
FROM categories
WHERE id = ?;

-- name: CountCategoriesByOwner :one
SELECT COUNT(*) FROM categories WHERE user_id = ?;

-- name: ListCategoriesByOwner :many
-- The owner's categories ordered by sort key; used by move-categorie (load,
-- place the moved row, save it) and as the basis for the returned list.
SELECT id, user_id, name, type, icon, is_archived, created_at, updated_at, sort_key
FROM categories
WHERE user_id = ?
ORDER BY sort_key, id;

-- name: UpsertCategory :exec
INSERT INTO categories (id, user_id, name, type, icon, is_archived, created_at, updated_at, sort_key)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
    user_id     = excluded.user_id,
    name        = excluded.name,
    sort_key    = excluded.sort_key,
    type        = excluded.type,
    icon        = excluded.icon,
    is_archived = excluded.is_archived,
    updated_at  = excluded.updated_at;

-- name: DeleteCategory :exec
-- Transactions referencing this category have category_id set to NULL via the
-- ON DELETE SET NULL FK, matching the PHP delete-mode behaviour.
DELETE FROM categories WHERE id = ?;

-- name: ReassignCategoryTransactions :exec
-- Replace-mode: point every transaction on the old category at the new one
-- before the old category is deleted (mirrors TransactionRepository::replaceCategory).
UPDATE transactions SET category_id = ? WHERE category_id = ?;

-- The operation_requests_ids idempotency queries moved to operations.sql (shared
-- across modules that take a client-supplied operation id).

-- name: ReassignCategoryRecurring :exec
-- The recurring half of ReassignCategoryTransactions. Its absence is what made
-- the old delete-category replace mode lossy: templates were left pointing at a
-- category about to be deleted, and the FK silently nulled them.
UPDATE recurring_transactions SET category_id = ? WHERE category_id = ?;

-- name: ListCategoriesByIDs :many
-- ids is a JSON array of category ids: one round trip whoever owns them.
SELECT id, user_id, name, type, icon, is_archived, created_at, updated_at, sort_key
FROM categories
WHERE id IN (SELECT j.value FROM (SELECT CAST(sqlc.arg(ids) AS TEXT) AS ids) w, json_each(w.ids) j);

-- name: ReplaceCategoryIcon :execrows
-- A compare-and-set on the icon: a category whose icon changed since it was
-- read is left alone, and nothing is written.
UPDATE categories SET icon = ?, updated_at = ?
WHERE id = ? AND user_id = ? AND icon = ?;

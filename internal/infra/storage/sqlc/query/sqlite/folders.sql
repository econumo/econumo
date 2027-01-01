-- Write-side queries for folders + the accounts_folders membership join
-- (SQLite). A folder belongs to a user, has a sort key and an is_visible flag,
-- and contains accounts via accounts_folders.

-- name: GetFolderByID :one
SELECT id, user_id, name, is_visible, created_at, updated_at, sort_key, is_apps
FROM folders
WHERE id = ?;

-- name: ListFoldersByUser :many
-- The user's folders. Ordering is applied by the caller/assembler (by sort key).
SELECT id, user_id, name, is_visible, created_at, updated_at, sort_key, is_apps
FROM folders
WHERE user_id = ?;

-- name: CountFoldersByUser :one
SELECT COUNT(*) FROM folders WHERE user_id = ?;

-- name: UpsertFolder :exec
-- is_apps is written here only for a new row, and changed by SetAppsFolder: a
-- save of a folder loaded before the mark moved cannot bring the old mark back.
INSERT INTO folders (id, user_id, name, is_visible, created_at, updated_at, sort_key, is_apps)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
    name       = excluded.name,
    sort_key   = excluded.sort_key,
    is_visible = excluded.is_visible,
    updated_at = excluded.updated_at;

-- name: DeleteFolder :exec
DELETE FROM folders WHERE id = ?;

-- name: ListFolderAccountIDs :many
-- Account ids in a folder (the accounts_folders join).
SELECT account_id FROM accounts_folders WHERE folder_id = ?;

-- name: ListFolderMembershipsByUser :many
-- All (folder_id, account_id) memberships for a user's folders. Lets the caller
-- resolve "which folder contains account X" in one query.
SELECT af.folder_id, af.account_id
FROM accounts_folders af
JOIN folders f ON f.id = af.folder_id
WHERE f.user_id = ?;

-- name: AddAccountToFolder :exec
INSERT INTO accounts_folders (folder_id, account_id)
VALUES (?, ?)
ON CONFLICT (folder_id, account_id) DO NOTHING;

-- name: RemoveAccountFromFolder :exec
DELETE FROM accounts_folders WHERE folder_id = ? AND account_id = ?;

-- name: RemoveAccountFromAllFolders :exec
DELETE FROM accounts_folders WHERE account_id = ?;

-- name: ClearOtherAppsFolders :exec
UPDATE folders SET is_apps = 0 WHERE user_id = ? AND id <> ? AND is_apps = 1;

-- name: MarkAppsFolder :execrows
UPDATE folders SET is_apps = 1 WHERE user_id = ? AND id = ?;

-- name: ListAppPlacementsByUser :many
SELECT user_id, app_id, folder_id, sort_key, created_at, updated_at
FROM app_placements
WHERE user_id = ?
ORDER BY app_id;

-- name: UpsertAppPlacement :exec
INSERT INTO app_placements (user_id, app_id, folder_id, sort_key, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT (user_id, app_id) DO UPDATE SET
    folder_id  = excluded.folder_id,
    sort_key   = excluded.sort_key,
    updated_at = excluded.updated_at;

-- name: UpdateAppPlacementKey :exec
UPDATE app_placements SET sort_key = ?, updated_at = ? WHERE user_id = ? AND app_id = ?;

-- name: MoveAppPlacements :exec
UPDATE app_placements SET folder_id = sqlc.arg(to_folder_id), updated_at = sqlc.arg(updated_at) WHERE folder_id = sqlc.arg(from_folder_id);

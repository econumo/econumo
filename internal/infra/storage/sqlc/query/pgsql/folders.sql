-- Write-side queries for folders + accounts_folders (PostgreSQL: $N
-- placeholders). See the sqlite variant for documentation.

-- name: GetFolderByID :one
SELECT id, user_id, name, is_visible, created_at, updated_at, sort_key, is_apps
FROM folders
WHERE id = $1;

-- name: ListFoldersByUser :many
SELECT id, user_id, name, is_visible, created_at, updated_at, sort_key, is_apps
FROM folders
WHERE user_id = $1;

-- name: CountFoldersByUser :one
SELECT COUNT(*) FROM folders WHERE user_id = $1;

-- name: UpsertFolder :exec
-- is_apps is written here only for a new row, and changed by SetAppsFolder: a
-- save of a folder loaded before the mark moved cannot bring the old mark back.
INSERT INTO folders (id, user_id, name, is_visible, created_at, updated_at, sort_key, is_apps)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (id) DO UPDATE SET
    name       = excluded.name,
    sort_key   = excluded.sort_key,
    is_visible = excluded.is_visible,
    updated_at = excluded.updated_at;

-- name: DeleteFolder :exec
DELETE FROM folders WHERE id = $1;

-- name: ListFolderAccountIDs :many
SELECT account_id FROM accounts_folders WHERE folder_id = $1;

-- name: ListFolderMembershipsByUser :many
SELECT af.folder_id, af.account_id
FROM accounts_folders af
JOIN folders f ON f.id = af.folder_id
WHERE f.user_id = $1;

-- name: AddAccountToFolder :exec
INSERT INTO accounts_folders (folder_id, account_id)
VALUES ($1, $2)
ON CONFLICT (folder_id, account_id) DO NOTHING;

-- name: RemoveAccountFromFolder :exec
DELETE FROM accounts_folders WHERE folder_id = $1 AND account_id = $2;

-- name: RemoveAccountFromAllFolders :exec
DELETE FROM accounts_folders WHERE account_id = $1;

-- name: ClearOtherAppsFolders :exec
UPDATE folders SET is_apps = false WHERE user_id = $1 AND id <> $2 AND is_apps = true;

-- name: MarkAppsFolder :execrows
UPDATE folders SET is_apps = true WHERE user_id = $1 AND id = $2;

-- name: ListAppPlacementsByUser :many
SELECT user_id, app_id, folder_id, sort_key, created_at, updated_at
FROM app_placements
WHERE user_id = $1
ORDER BY app_id;

-- name: UpsertAppPlacement :exec
INSERT INTO app_placements (user_id, app_id, folder_id, sort_key, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (user_id, app_id) DO UPDATE SET
    folder_id  = excluded.folder_id,
    sort_key   = excluded.sort_key,
    updated_at = excluded.updated_at;

-- name: UpdateAppPlacementKey :exec
UPDATE app_placements SET sort_key = $1, updated_at = $2 WHERE user_id = $3 AND app_id = $4;

-- name: MoveAppPlacements :exec
UPDATE app_placements SET folder_id = sqlc.arg(to_folder_id), updated_at = sqlc.arg(updated_at) WHERE folder_id = sqlc.arg(from_folder_id);

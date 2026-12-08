-- name: InsertAppActivity :exec
-- The EXISTS guard skips a user deleted before the statement runs.
INSERT INTO app_activity (id, user_id, client_id, grant_id, app_name, subject, verb, kind, outcome, count, resource_type, resource_id, fold_key, occurred_at)
SELECT sqlc.arg(id)::uuid, sqlc.arg(user_id)::uuid, sqlc.arg(client_id)::uuid, sqlc.arg(grant_id)::uuid, sqlc.arg(app_name)::text, sqlc.arg(subject)::text, sqlc.arg(verb)::text,
    sqlc.arg(kind)::text, sqlc.arg(outcome)::text, sqlc.arg(count)::integer, sqlc.narg(resource_type)::text, sqlc.narg(resource_id)::text, sqlc.narg(fold_key)::text, sqlc.arg(occurred_at)::timestamp
WHERE EXISTS (SELECT 1 FROM users WHERE users.id = sqlc.arg(user_id)::uuid);

-- name: UpsertFoldedAppActivity :exec
-- A repeat of the fold key adds its count and keeps the first row's id and time.
INSERT INTO app_activity (id, user_id, client_id, grant_id, app_name, subject, verb, kind, outcome, count, resource_type, resource_id, fold_key, occurred_at)
SELECT sqlc.arg(id)::uuid, sqlc.arg(user_id)::uuid, sqlc.arg(client_id)::uuid, sqlc.arg(grant_id)::uuid, sqlc.arg(app_name)::text, sqlc.arg(subject)::text, sqlc.arg(verb)::text,
    sqlc.arg(kind)::text, sqlc.arg(outcome)::text, sqlc.arg(count)::integer, sqlc.narg(resource_type)::text, sqlc.narg(resource_id)::text, sqlc.narg(fold_key)::text, sqlc.arg(occurred_at)::timestamp
WHERE EXISTS (SELECT 1 FROM users WHERE users.id = sqlc.arg(user_id)::uuid)
ON CONFLICT (fold_key) DO UPDATE SET count = app_activity.count + excluded.count;

-- name: PurgeAppActivity :execrows
DELETE FROM app_activity WHERE id IN (SELECT p.id FROM app_activity p WHERE p.occurred_at < sqlc.arg(before) LIMIT sqlc.arg(max_rows)::integer);

-- name: GetAppActivityWatermark :one
SELECT id FROM app_activity WHERE user_id = $1 ORDER BY id DESC LIMIT 1;

-- name: ListAppActivityClients :many
-- Each client's name is that of its newest row; the caller sorts by name.
SELECT a.client_id, a.app_name FROM app_activity a
WHERE a.user_id = $1 AND a.id = (
    SELECT b.id FROM app_activity b WHERE b.user_id = a.user_id AND b.client_id = a.client_id ORDER BY b.id DESC LIMIT 1
);

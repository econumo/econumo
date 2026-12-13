-- name: InsertAppActivity :exec
-- The EXISTS guard skips a user deleted before the statement runs.
INSERT INTO app_activity (id, user_id, client_id, grant_id, app_name, source, subject, verb, kind, outcome, count, resource_type, resource_id, fold_key, occurred_at)
SELECT sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(client_id), sqlc.arg(grant_id), sqlc.arg(app_name), sqlc.arg(source), sqlc.arg(subject), sqlc.arg(verb),
    sqlc.arg(kind), sqlc.arg(outcome), sqlc.arg(count), sqlc.narg(resource_type), sqlc.narg(resource_id), sqlc.narg(fold_key), sqlc.arg(occurred_at)
WHERE EXISTS (SELECT 1 FROM users WHERE users.id = sqlc.arg(user_id));

-- name: UpsertFoldedAppActivity :exec
-- A repeat of the fold key adds its count and keeps the first row's id and time.
INSERT INTO app_activity (id, user_id, client_id, grant_id, app_name, source, subject, verb, kind, outcome, count, resource_type, resource_id, fold_key, occurred_at)
SELECT sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(client_id), sqlc.arg(grant_id), sqlc.arg(app_name), sqlc.arg(source), sqlc.arg(subject), sqlc.arg(verb),
    sqlc.arg(kind), sqlc.arg(outcome), sqlc.arg(count), sqlc.narg(resource_type), sqlc.narg(resource_id), sqlc.narg(fold_key), sqlc.arg(occurred_at)
WHERE EXISTS (SELECT 1 FROM users WHERE users.id = sqlc.arg(user_id))
ON CONFLICT (fold_key) WHERE fold_key IS NOT NULL DO UPDATE SET count = app_activity.count + excluded.count;

-- name: PurgeAppActivity :execrows
DELETE FROM app_activity WHERE id IN (SELECT p.id FROM app_activity p WHERE p.occurred_at < sqlc.arg(before) LIMIT sqlc.arg(max_rows));

-- name: GetAppActivityWatermark :one
SELECT id FROM app_activity WHERE user_id = ? ORDER BY id DESC LIMIT 1;

-- name: ListAppActivityClients :many
-- A loose index scan: each step seeks the next client id on the
-- (user_id, client_id, id) index, so the cost follows the number of clients,
-- not of rows. Each client's name and source are those of its newest row, and
-- the caller sorts.
WITH RECURSIVE c(client_id) AS (
    SELECT (SELECT f.client_id FROM app_activity f WHERE f.user_id = sqlc.arg(user_id) ORDER BY f.client_id LIMIT 1)
    UNION ALL
    SELECT (SELECT n.client_id FROM app_activity n WHERE n.user_id = sqlc.arg(user_id) AND n.client_id > c.client_id ORDER BY n.client_id LIMIT 1)
    FROM c WHERE c.client_id IS NOT NULL
)
SELECT c.client_id, (SELECT b.app_name FROM app_activity b WHERE b.user_id = sqlc.arg(user_id) AND b.client_id = c.client_id ORDER BY b.id DESC LIMIT 1) AS app_name,
    (SELECT s.source FROM app_activity s WHERE s.user_id = sqlc.arg(user_id) AND s.client_id = c.client_id ORDER BY s.id DESC LIMIT 1) AS source
FROM c WHERE c.client_id IS NOT NULL;

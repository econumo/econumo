-- name: ListImportBridges :many
SELECT id, name, address, secret, answer_key_seen, removed_at, created_at, updated_at
FROM import_bridges
WHERE removed_at IS NULL
ORDER BY id COLLATE "C";

-- name: UpsertImportBridge :exec
INSERT INTO import_bridges (id, name, address, secret, answer_key_seen, removed_at, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, NULL, $6, $7)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, address = excluded.address, secret = excluded.secret,
    answer_key_seen = excluded.answer_key_seen, removed_at = NULL, updated_at = excluded.updated_at;

-- name: RemoveImportBridge :execrows
UPDATE import_bridges SET secret = '', removed_at = $1, updated_at = $2 WHERE id = $3 AND removed_at IS NULL;

-- name: MarkImportBridgeAnswerKeySeen :exec
UPDATE import_bridges SET answer_key_seen = true WHERE id = $1;

-- name: ListImportEBridgeConnections :many
-- Only connected sources: a row without a login id is an unfinished sign-in.
SELECT provider, COUNT(*) AS connections FROM import_sources
WHERE provider LIKE 'ebridge:%' AND login_id IS NOT NULL
GROUP BY provider
ORDER BY provider COLLATE "C";

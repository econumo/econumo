-- name: ListImportBridges :many
SELECT id, name, address, secret, answer_key_seen, removed_at, created_at, updated_at
FROM import_bridges
WHERE removed_at IS NULL
ORDER BY id;

-- name: UpsertImportBridge :exec
-- A key once seen stays seen until the bridge is removed.
INSERT INTO import_bridges (id, name, address, secret, answer_key_seen, removed_at, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, NULL, ?, ?)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, address = excluded.address, secret = excluded.secret,
    answer_key_seen = CASE WHEN import_bridges.removed_at IS NULL AND import_bridges.answer_key_seen = '1' THEN '1' ELSE excluded.answer_key_seen END,
    removed_at = NULL, updated_at = excluded.updated_at;

-- name: RemoveImportBridge :execrows
UPDATE import_bridges SET secret = '', removed_at = ?, updated_at = ? WHERE id = ? AND removed_at IS NULL;

-- name: MarkImportBridgeAnswerKeySeen :exec
UPDATE import_bridges SET answer_key_seen = '1' WHERE id = ?;

-- name: ListImportEBridgeConnections :many
-- Only connected sources: a row without a login id is an unfinished sign-in.
SELECT provider, COUNT(*) AS connections FROM import_sources
WHERE provider LIKE 'ebridge:%' AND login_id IS NOT NULL
GROUP BY provider
ORDER BY provider;

-- name: SetImportSourceLogin :execrows
-- The number is compared again: a sign-out in between keeps the login out.
UPDATE import_sources SET login_id = ?, name = ?, updated_at = ? WHERE id = ? AND connection_number = ?;

-- name: EndImportSourceConnection :exec
-- NULL stays NULL: a source that never connected stays out of every list.
UPDATE import_sources SET connection_number = connection_number + 1,
    login_id = CASE WHEN login_id IS NULL THEN NULL ELSE '' END, updated_at = ? WHERE id = ?;

-- name: SetImportAccountLinkPendingFetchedAt :exec
UPDATE import_account_links SET pending_fetched_at = ? WHERE id = ?;

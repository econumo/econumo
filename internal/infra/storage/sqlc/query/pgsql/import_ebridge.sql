-- name: ListImportBridges :many
SELECT id, name, address, secret, answer_key_seen, removed_at, created_at, updated_at
FROM import_bridges
WHERE removed_at IS NULL
ORDER BY id COLLATE "C";

-- name: UpsertImportBridge :exec
-- A key once seen stays seen until the bridge is removed.
INSERT INTO import_bridges (id, name, address, secret, answer_key_seen, removed_at, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, NULL, $6, $7)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, address = excluded.address, secret = excluded.secret,
    answer_key_seen = CASE WHEN import_bridges.removed_at IS NULL AND import_bridges.answer_key_seen = true THEN true ELSE excluded.answer_key_seen END,
    removed_at = NULL, updated_at = excluded.updated_at;

-- name: RemoveImportBridge :execrows
UPDATE import_bridges SET removed_at = $1, updated_at = $2 WHERE id = $3 AND removed_at IS NULL;

-- name: MarkImportBridgeAnswerKeySeen :exec
UPDATE import_bridges SET answer_key_seen = true WHERE id = $1;

-- name: ListImportEBridgeConnections :many
-- Only connected sources: a row without a login id is an unfinished sign-in.
SELECT provider, COUNT(*) AS connections FROM import_sources
WHERE provider LIKE 'ebridge:%' AND login_id IS NOT NULL
GROUP BY provider
ORDER BY provider COLLATE "C";

-- name: SetImportSourceLogin :execrows
-- The number is compared again: a sign-out in between keeps the login out.
UPDATE import_sources SET login_id = $1, name = $2, updated_at = $3 WHERE id = $4 AND connection_number = $5;

-- name: EndImportSourceConnection :exec
-- NULL stays NULL: a source that never connected stays out of every list.
UPDATE import_sources SET connection_number = connection_number + 1,
    login_id = CASE WHEN login_id IS NULL THEN NULL ELSE '' END, updated_at = $1 WHERE id = $2;

-- name: SetImportAccountLinkPendingFetchedAt :exec
UPDATE import_account_links SET pending_fetched_at = $1 WHERE id = $2;

-- name: PutImportBridgeConnection :one
INSERT INTO import_bridge_connections (source_id, connection_id, ciphertext, revision, updated_at)
VALUES ($1, $2, $3, 1, $4)
ON CONFLICT (source_id) DO UPDATE SET connection_id = excluded.connection_id, ciphertext = excluded.ciphertext,
    revision = import_bridge_connections.revision + 1, updated_at = excluded.updated_at
RETURNING revision;

-- name: GetImportBridgeConnection :one
SELECT source_id, connection_id, ciphertext, revision, updated_at FROM import_bridge_connections WHERE source_id = $1;

-- name: DeleteImportBridgeConnection :exec
DELETE FROM import_bridge_connections WHERE source_id = $1;

-- name: ListImportBridgeConnectionSources :many
SELECT c.source_id FROM import_bridge_connections c JOIN import_sources s ON s.id = c.source_id
WHERE s.user_id = $1 ORDER BY c.source_id;

-- name: PutImportBridgeTicket :exec
INSERT INTO import_bridge_tickets (connection_id, provider, ticket, attempts, next_attempt_at, created_at)
VALUES ($1, $2, $3, 0, $4, $5)
ON CONFLICT (connection_id) DO UPDATE SET ticket = excluded.ticket, attempts = 0, next_attempt_at = excluded.next_attempt_at;

-- name: ListDueImportBridgeTickets :many
-- A ticket whose connection is still stored is in use and never sent.
SELECT t.connection_id, t.provider, t.ticket, t.attempts, t.next_attempt_at, t.created_at
FROM import_bridge_tickets t
WHERE t.next_attempt_at <= $1
  AND NOT EXISTS (SELECT 1 FROM import_bridge_connections c WHERE c.connection_id = t.connection_id)
ORDER BY t.next_attempt_at, t.connection_id
LIMIT 100;

-- name: ClaimImportBridgeTicket :execrows
-- Of two passes that read the same row only one moves the count.
UPDATE import_bridge_tickets SET attempts = attempts + 1, next_attempt_at = $1 WHERE connection_id = $2 AND ticket = $3 AND attempts = $4;

-- name: PostponeImportBridgeTicket :exec
UPDATE import_bridge_tickets SET next_attempt_at = $1 WHERE connection_id = $2 AND ticket = $3;

-- name: DeleteImportBridgeTicket :exec
DELETE FROM import_bridge_tickets WHERE connection_id = $1 AND ticket = $2;

-- name: CountImportBridgeTickets :many
-- Those still to be sent: the connection is over, or will be because its
-- bridge was removed.
SELECT t.provider, COUNT(*) AS tickets FROM import_bridge_tickets t
WHERE NOT EXISTS (SELECT 1 FROM import_bridge_connections c WHERE c.connection_id = t.connection_id)
   OR EXISTS (SELECT 1 FROM import_bridges b WHERE b.removed_at IS NOT NULL AND t.provider LIKE 'ebridge:' || b.id || ':%')
GROUP BY t.provider
ORDER BY t.provider COLLATE "C";

-- name: GetImportBridge :one
-- Also a removed one: its last connections are still to be ended.
SELECT id, name, address, secret, answer_key_seen, removed_at, created_at, updated_at
FROM import_bridges WHERE id = $1;

-- name: ListConnectionsOfRemovedImportBridges :many
SELECT s.id, s.user_id FROM import_bridge_connections c
JOIN import_sources s ON s.id = c.source_id
JOIN import_bridges b ON s.provider LIKE 'ebridge:' || b.id || ':%'
WHERE b.removed_at IS NOT NULL
ORDER BY s.id;

-- name: ListUnfinishedImportBridgeSources :many
-- An empty login id is a source that was signed out: its new sign-in began
-- when a connection is stored.
SELECT s.id, s.user_id FROM import_sources s
WHERE s.provider LIKE 'ebridge:%' AND s.updated_at < $1
  AND (s.login_id IS NULL OR (s.login_id = '' AND EXISTS (SELECT 1 FROM import_bridge_connections c WHERE c.source_id = s.id)))
ORDER BY s.id
LIMIT 100;

-- name: ForgetRemovedImportBridges :exec
UPDATE import_bridges SET secret = ''
WHERE removed_at < $1 AND secret <> ''
  AND NOT EXISTS (SELECT 1 FROM import_bridge_tickets t WHERE t.provider LIKE 'ebridge:' || import_bridges.id || ':%')
  AND NOT EXISTS (SELECT 1 FROM import_bridge_connections c JOIN import_sources s ON s.id = c.source_id WHERE s.provider LIKE 'ebridge:' || import_bridges.id || ':%');

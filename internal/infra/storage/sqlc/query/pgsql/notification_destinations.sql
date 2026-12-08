-- name: ListNotificationDestinationsByUser :many
SELECT id, user_id, provider, address, sender_instance_id, display_name, data, connected_at
FROM notification_destinations
WHERE user_id = $1 AND provider = $2
ORDER BY connected_at, id;

-- name: ListNotificationDestinationRefsByUser :many
-- providers is a JSON array of provider names. Only ids and providers: data
-- is never decoded here.
SELECT id, provider
FROM notification_destinations
WHERE user_id = sqlc.arg(user_id) AND provider IN (SELECT jsonb_array_elements_text(CAST(sqlc.arg(providers)::text AS jsonb)))
ORDER BY connected_at, id;

-- name: GetNotificationDestination :one
SELECT id, user_id, provider, address, sender_instance_id, display_name, data, connected_at
FROM notification_destinations
WHERE id = $1;

-- name: GetNotificationDestinationByAddress :one
SELECT id, user_id, provider, address, sender_instance_id, display_name, data, connected_at
FROM notification_destinations
WHERE provider = $1 AND sender_instance_id = $2 AND address = $3;

-- name: ListNotificationDestinationIDsByAddress :many
-- Every sender instance and user: an address belongs to one destination.
SELECT id FROM notification_destinations WHERE provider = $1 AND address = $2 ORDER BY id;

-- name: UpdateNotificationDestinationData :execrows
-- A compare-and-set on the mutable fields: a row whose data or display name
-- changed since it was read is left alone and nothing is written.
UPDATE notification_destinations SET data = sqlc.arg(new_data), display_name = sqlc.arg(new_display_name)
WHERE id = sqlc.arg(id) AND data = sqlc.arg(old_data) AND display_name = sqlc.arg(old_display_name);

-- name: ListNotificationDestinationsByProvider :many
-- Every user's: the inactive device sweep reads the data as stored.
SELECT id, user_id, provider, address, sender_instance_id, display_name, data, connected_at
FROM notification_destinations
WHERE provider = $1
ORDER BY id;

-- name: DeleteNotificationDestinationIfData :execrows
-- A compare-and-set delete: a row whose data changed since it was read stays.
DELETE FROM notification_destinations WHERE id = sqlc.arg(id) AND data = sqlc.arg(data);

-- name: InsertNotificationDestination :exec
INSERT INTO notification_destinations (id, user_id, provider, address, sender_instance_id, display_name, data, connected_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8);

-- name: DeleteNotificationDestination :exec
DELETE FROM notification_destinations WHERE id = $1;

-- name: DeleteNotificationDestinationsByUser :exec
DELETE FROM notification_destinations WHERE user_id = $1;

-- name: GetPushDestinationByAddress :one
-- Every sender instance: a device keeps its endpoint across a key rotation.
SELECT id, user_id, provider, address, sender_instance_id, display_name, data, connected_at
FROM notification_destinations
WHERE provider = 'webpush' AND address = sqlc.arg(address);

-- name: InsertNotificationDestinationIfAbsent :one
-- Another user's enrolment may take the address between the check and this
-- insert: no row comes back then.
INSERT INTO notification_destinations (id, user_id, provider, address, sender_instance_id, display_name, data, connected_at)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(provider), sqlc.arg(address), sqlc.arg(sender_instance_id), sqlc.arg(display_name), sqlc.arg(data), sqlc.arg(connected_at))
ON CONFLICT DO NOTHING
RETURNING id;

-- name: SkipPendingDeliveriesForUserDestination :exec
-- Ownership is checked here, so a foreign or other-provider id skips nothing.
UPDATE notification_deliveries SET status = 'skipped'
WHERE status = 'pending' AND destination_id IN (
  SELECT d.id FROM notification_destinations d
  WHERE d.id = sqlc.arg(id) AND d.user_id = sqlc.arg(user_id) AND d.provider = sqlc.arg(provider));

-- name: DeleteNotificationDestinationOfUser :exec
DELETE FROM notification_destinations
WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id) AND provider = sqlc.arg(provider);

-- name: SkipPendingDeliveriesForUserProvider :exec
UPDATE notification_deliveries SET status = 'skipped'
WHERE status = 'pending' AND destination_id IN (
  SELECT d.id FROM notification_destinations d
  WHERE d.user_id = sqlc.arg(user_id) AND d.provider = sqlc.arg(provider));

-- name: DeleteNotificationDestinationsOfUserProvider :exec
DELETE FROM notification_destinations WHERE user_id = sqlc.arg(user_id) AND provider = sqlc.arg(provider);

-- name: CountNotificationDestinationsOfUser :one
SELECT COUNT(*) FROM notification_destinations WHERE user_id = sqlc.arg(user_id) AND provider = sqlc.arg(provider);

-- name: ListOldestNotificationDestinationIDs :many
SELECT id FROM notification_destinations
WHERE user_id = sqlc.arg(user_id) AND provider = sqlc.arg(provider) AND id <> sqlc.arg(except_id)
ORDER BY connected_at, id
LIMIT sqlc.arg(n);

-- name: DeleteNotificationVerificationByStage :exec
DELETE FROM notification_verifications WHERE user_id = $1 AND provider = $2 AND stage = $3;

-- name: InsertNotificationVerification :exec
INSERT INTO notification_verifications (id, user_id, provider, stage, secret_hash, address, sender_instance_id, display_name, attempts, credentials_generation, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11);

-- name: GetNotificationVerificationByStage :one
SELECT id, user_id, provider, stage, secret_hash, address, sender_instance_id, display_name, attempts, credentials_generation, expires_at
FROM notification_verifications
WHERE user_id = $1 AND provider = $2 AND stage = $3;

-- name: ConsumeNotificationToken :one
DELETE FROM notification_verifications
WHERE provider = $1 AND stage = 'token' AND secret_hash = $2 AND expires_at > $3
RETURNING user_id, credentials_generation;

-- name: DeleteNotificationVerification :exec
DELETE FROM notification_verifications WHERE id = $1 AND provider = $2 AND stage = $3;

-- name: BumpNotificationChallengeAttempts :one
UPDATE notification_verifications SET attempts = attempts + 1
WHERE id = $1 AND provider = $2 AND stage = 'challenge'
RETURNING attempts;

-- name: DeleteNotificationChallengesForAddress :exec
DELETE FROM notification_verifications
WHERE provider = $1 AND sender_instance_id = $2 AND address = $3 AND stage = 'challenge';

-- name: DeleteNotificationVerificationsByUser :exec
DELETE FROM notification_verifications WHERE user_id = $1;

-- name: DeleteExpiredNotificationVerifications :exec
DELETE FROM notification_verifications WHERE expires_at <= $1;

-- name: GetNotificationCursor :one
SELECT provider, sender_instance_id, update_offset, offset_updated_at
FROM notification_cursors
WHERE provider = $1 AND sender_instance_id = $2;

-- name: PutNotificationCursor :exec
INSERT INTO notification_cursors (provider, sender_instance_id, update_offset, offset_updated_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (provider, sender_instance_id) DO UPDATE SET
    update_offset = excluded.update_offset
    , offset_updated_at = excluded.offset_updated_at;

-- name: DeleteNotificationCursor :exec
DELETE FROM notification_cursors WHERE provider = $1 AND sender_instance_id = $2;

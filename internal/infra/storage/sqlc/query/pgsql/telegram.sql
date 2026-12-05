-- name: GetTelegramLinkByUser :one
SELECT id, user_id, bot_id, chat_id, display_name, connected_at
FROM telegram_links
WHERE user_id = $1;

-- name: ListTelegramLinkIDsByUserOrChat :many
SELECT id FROM telegram_links WHERE user_id = $1 OR chat_id = $2 ORDER BY id;

-- name: GetTelegramLinkByChat :one
SELECT id, user_id, bot_id, chat_id, display_name, connected_at
FROM telegram_links
WHERE bot_id = $1 AND chat_id = $2;

-- name: InsertTelegramLink :exec
INSERT INTO telegram_links (id, user_id, bot_id, chat_id, display_name, connected_at)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: DeleteTelegramLinkByUser :exec
DELETE FROM telegram_links WHERE user_id = $1;

-- name: DeleteTelegramLinkByChat :exec
DELETE FROM telegram_links WHERE chat_id = $1;

-- name: DeleteTelegramLink :exec
DELETE FROM telegram_links WHERE id = $1;

-- name: PutTelegramLinkCode :exec
INSERT INTO telegram_link_codes (code_hash, user_id, credentials_generation, expires_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id) DO UPDATE SET
    code_hash = excluded.code_hash
    , credentials_generation = excluded.credentials_generation
    , expires_at = excluded.expires_at;

-- name: ConsumeTelegramLinkCode :one
DELETE FROM telegram_link_codes
WHERE code_hash = $1 AND expires_at > $2
RETURNING user_id, credentials_generation;

-- name: DeleteTelegramLinkCodeByUser :exec
DELETE FROM telegram_link_codes WHERE user_id = $1;

-- name: DeleteExpiredTelegramLinkCodes :exec
DELETE FROM telegram_link_codes WHERE expires_at <= $1;

-- name: PutTelegramPairing :exec
INSERT INTO telegram_pairings (id, user_id, bot_id, chat_id, display_name, challenge_hash, attempts, credentials_generation, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (user_id) DO UPDATE SET
    id = excluded.id
    , bot_id = excluded.bot_id
    , chat_id = excluded.chat_id
    , display_name = excluded.display_name
    , challenge_hash = excluded.challenge_hash
    , attempts = excluded.attempts
    , credentials_generation = excluded.credentials_generation
    , expires_at = excluded.expires_at;

-- name: GetTelegramPairingByUser :one
SELECT id, user_id, bot_id, chat_id, display_name, challenge_hash, attempts, credentials_generation, expires_at
FROM telegram_pairings
WHERE user_id = $1;

-- name: DeleteTelegramPairing :exec
DELETE FROM telegram_pairings WHERE id = $1;

-- name: DeleteTelegramPairingsForChat :exec
DELETE FROM telegram_pairings WHERE bot_id = $1 AND chat_id = $2;

-- name: DeleteTelegramPairingByUser :exec
DELETE FROM telegram_pairings WHERE user_id = $1;

-- name: BumpTelegramPairingAttempts :one
UPDATE telegram_pairings SET attempts = attempts + 1 WHERE id = $1 RETURNING attempts;

-- name: DeleteExpiredTelegramPairings :exec
DELETE FROM telegram_pairings WHERE expires_at <= $1;

-- name: GetTelegramBotState :one
SELECT bot_id, update_offset, offset_updated_at FROM telegram_bot_state WHERE bot_id = $1;

-- name: PutTelegramBotState :exec
INSERT INTO telegram_bot_state (bot_id, update_offset, offset_updated_at)
VALUES ($1, $2, $3)
ON CONFLICT (bot_id) DO UPDATE SET
    update_offset = excluded.update_offset
    , offset_updated_at = excluded.offset_updated_at;

-- name: DeleteTelegramBotState :exec
DELETE FROM telegram_bot_state WHERE bot_id = $1;

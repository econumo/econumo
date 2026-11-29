-- name: GetRecurringTransactionByID :one
SELECT id, user_id, account_id, account_recipient_id, category_id, payee_id, tag_id,
       type, amount, description, schedule, next_payment_at, scheduled_day, created_at, updated_at, ends_at, completed_at
FROM recurring_transactions
WHERE id = $1;

-- name: LockRecurringTransactionRow :one
-- Taken by every template write before it reads the row: Save upserts every
-- column, so without it a concurrent post, skip or update would write back
-- the status or schedule it read before another write committed. FOR NO KEY
-- UPDATE lets the FOR KEY SHARE of a posted transaction's foreign key pass.
SELECT id FROM recurring_transactions WHERE id = $1 FOR NO KEY UPDATE;

-- name: LockRecurringTransactionRowForDelete :one
-- The delete's lock. Plain FOR UPDATE conflicts with the FOR KEY SHARE a post's
-- transaction insert takes through its recurring_id foreign key, so the post
-- waits for the delete; with NO KEY UPDATE the delete would wait on that key
-- share while the post waits on the delete's lock (deadlock).
SELECT id FROM recurring_transactions WHERE id = $1 FOR UPDATE;

-- name: UpsertRecurringTransaction :exec
INSERT INTO recurring_transactions (id, user_id, account_id, account_recipient_id, category_id, payee_id, tag_id,
                                    type, amount, description, schedule, next_payment_at, scheduled_day, ends_at, completed_at, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
ON CONFLICT (id) DO UPDATE SET
    account_id = excluded.account_id
    , account_recipient_id = excluded.account_recipient_id
    , category_id = excluded.category_id
    , payee_id = excluded.payee_id
    , tag_id = excluded.tag_id
    , type = excluded.type
    , amount = excluded.amount
    , description = excluded.description
    , schedule = excluded.schedule
    , next_payment_at = excluded.next_payment_at
    , scheduled_day = excluded.scheduled_day
    , ends_at = excluded.ends_at
    , completed_at = excluded.completed_at
    , updated_at = excluded.updated_at;

-- name: DeleteRecurringTransaction :exec
DELETE FROM recurring_transactions WHERE id = $1;

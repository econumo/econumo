-- Write + read queries for the transaction module (SQLite). A transaction
-- belongs to a user + account, has a type (0 expense, 1 income, 2 transfer),
-- an amount, an optional recipient account + amount (transfers), and optional
-- category/payee/tag (non-transfers). Listing filters by account id sets the
-- app layer computes (excluding deleted/hidden-folder accounts).

-- name: GetTransactionByID :one
SELECT id, user_id, account_id, account_recipient_id, category_id, payee_id, tag_id, description, created_at, updated_at, spent_at, type, amount, amount_recipient, recurring_id, sort_key, recipient_sort_key
FROM transactions
WHERE id = ?;

-- name: UpsertTransaction :exec
-- recurring_id is intentionally absent from the DO UPDATE SET list below: it
-- records where the row came from, so editing a posted instance must not
-- overwrite its provenance.
INSERT INTO transactions (id, user_id, account_id, account_recipient_id, category_id, payee_id, tag_id, description, created_at, updated_at, spent_at, type, amount, amount_recipient, recurring_id, sort_key, recipient_sort_key)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (id) DO UPDATE SET
    account_id           = excluded.account_id,
    account_recipient_id = excluded.account_recipient_id,
    category_id          = excluded.category_id,
    payee_id             = excluded.payee_id,
    tag_id               = excluded.tag_id,
    description          = excluded.description,
    updated_at           = excluded.updated_at,
    spent_at             = excluded.spent_at,
    type                 = excluded.type,
    amount               = excluded.amount,
    amount_recipient     = excluded.amount_recipient,
    sort_key             = excluded.sort_key,
    recipient_sort_key   = excluded.recipient_sort_key;

-- name: LinkTransactionToRecurring :exec
-- The one write that touches recurring_id on an existing row: an explicit
-- "make recurring from this transaction" link. UpsertTransaction deliberately
-- never updates the column, so the link needs its own statement.
UPDATE transactions SET recurring_id = ?, updated_at = ? WHERE id = ?;

-- name: DeleteTransaction :exec
DELETE FROM transactions WHERE id = ?;

-- name: ListTransactionsByAccount :many
-- Transactions on an account (as source or recipient) in list order: newest
-- day first, then the row's place in that day on THIS account's side
-- (sort_key as the source, recipient_sort_key as a transfer's recipient), then
-- id. The time of day takes no part.
SELECT id, user_id, account_id, account_recipient_id, category_id, payee_id, tag_id, description, created_at, updated_at, spent_at, type, amount, amount_recipient, recurring_id, sort_key, recipient_sort_key
FROM transactions
WHERE account_id = sqlc.arg(account_id) OR account_recipient_id = sqlc.arg(account_id)
ORDER BY substr(spent_at, 1, 10) DESC,
    -- ?1 is sqlc.arg(account_id): sqlc's SQLite engine does not rewrite
    -- sqlc.arg() inside ORDER BY, so the numbered parameter is spelled out.
    CASE WHEN account_id = ?1 THEN sort_key ELSE recipient_sort_key END DESC,
    id;

-- name: ExistsTransactionCreatedForUser :one
-- Whether any row was created in [from_at, until_at) that the user wrote or
-- that sits on either side of an account the user owns. Three separate
-- EXISTS so each one is driven by its own index (user_id, account_id,
-- account_recipient_id) instead of one OR scanning the table.
SELECT EXISTS (SELECT 1 WHERE
  EXISTS (
    SELECT 1 FROM transactions t
    WHERE t.user_id = sqlc.arg(user_id)
      AND t.created_at >= sqlc.arg(from_at) AND t.created_at < sqlc.arg(until_at))
  OR EXISTS (
    SELECT 1 FROM transactions t
    WHERE t.account_id IN (SELECT a.id FROM accounts a WHERE a.user_id = sqlc.arg(user_id))
      AND t.created_at >= sqlc.arg(from_at) AND t.created_at < sqlc.arg(until_at))
  OR EXISTS (
    SELECT 1 FROM transactions t
    WHERE t.account_recipient_id IN (SELECT a.id FROM accounts a WHERE a.user_id = sqlc.arg(user_id))
      AND t.created_at >= sqlc.arg(from_at) AND t.created_at < sqlc.arg(until_at)));

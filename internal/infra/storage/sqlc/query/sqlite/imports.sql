-- Transaction import: sources, the push-event inbox, runs, and the link
-- ledger. Liveness/tombstone logic lives in Go (model.ImportTransactionLink).

-- name: InsertImportSource :exec
INSERT INTO import_sources (id, user_id, provider, name, credential_ciphertext, status, last_synced_at, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetImportSourceByID :one
SELECT id, user_id, provider, name, credential_ciphertext, status, last_synced_at, created_at, updated_at, pending_fetch_seq, pending_enabled, connection_number, login_id, sync_interval_hours
FROM import_sources
WHERE id = ?;

-- name: InsertImportEvent :execrows
-- The (source_id, payload_hash) unique index makes a re-fired push a no-op;
-- the caller reads the row count to learn whether this payload was new.
INSERT INTO import_events (id, source_id, run_id, payload, payload_hash, status, parse_error, received_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (source_id, payload_hash) DO NOTHING;

-- name: GetImportEventByID :one
SELECT id, source_id, run_id, payload, payload_hash, status, parse_error, received_at
FROM import_events
WHERE id = ?;

-- name: UpdateImportEventStatus :exec
-- Note: sets run_id too so a processed event records the run that consumed it.
UPDATE import_events SET status = ?, parse_error = ?, run_id = ? WHERE id = ?;

-- name: InsertImportRun :exec
INSERT INTO import_runs (id, user_id, source_id, provider, params, status, imported_count, matched_count, skipped_count, failed_count, queued_count, amounts_updated_count, trigger, errors, started_at, finished_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetImportRunByID :one
SELECT id, user_id, source_id, provider, params, status, imported_count, matched_count, skipped_count, failed_count, queued_count, amounts_updated_count, trigger, errors, started_at, finished_at
FROM import_runs
WHERE id = ?;

-- name: UpdateImportRun :exec
UPDATE import_runs
SET status = ?, imported_count = ?, matched_count = ?, skipped_count = ?, failed_count = ?, queued_count = ?, amounts_updated_count = ?, errors = ?, finished_at = ?
WHERE id = ?;

-- name: InsertImportTransactionLink :exec
INSERT INTO import_transaction_links (id, source_id, run_id, event_id, external_account_id, external_transaction_id, transaction_id, status, external_payee, external_description, external_amount, external_currency, external_posted_at, applied_category_id, applied_payee_id, applied_tag_id, applied_rule_id, imported_at, assigned_by)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetImportTransactionLinkByExternalKey :one
-- Card identity is case-insensitive (Apple Wallet may report the same card
-- with different casing between taps), so the account-id half of the key
-- folds case; external_transaction_id stays exact.
SELECT id, source_id, run_id, event_id, external_account_id, external_transaction_id, transaction_id, status, external_payee, external_description, external_amount, external_currency, external_posted_at, applied_category_id, applied_payee_id, applied_tag_id, applied_rule_id, imported_at, assigned_by
FROM import_transaction_links
WHERE source_id = sqlc.arg(source_id) AND lower(external_account_id) = lower(sqlc.arg(external_account_id)) AND external_transaction_id = sqlc.arg(external_transaction_id);

-- name: ClearImportTransactionLinksAssignedBy :exec
-- A hand edit that changed the transaction: nobody but the user
-- classified it any more.
UPDATE import_transaction_links SET assigned_by = NULL
WHERE transaction_id = ? AND assigned_by IS NOT NULL;

-- name: ClearImportTransactionSiblingLinksAI :exec
-- A rule has just written the transaction's classification through another
-- of its rows, so the AI's no longer stands.
UPDATE import_transaction_links SET assigned_by = NULL
WHERE transaction_id = ? AND id <> ? AND assigned_by = 'ai';

-- name: ListImportTransactionLinksByTransaction :many
SELECT id, source_id, run_id, event_id, external_account_id, external_transaction_id, transaction_id, status, external_payee, external_description, external_amount, external_currency, external_posted_at, applied_category_id, applied_payee_id, applied_tag_id, applied_rule_id, imported_at, assigned_by
FROM import_transaction_links
WHERE transaction_id = ?
ORDER BY imported_at, id;

-- name: GetImportSourceByUserProvider :one
SELECT id, user_id, provider, name, credential_ciphertext, status, last_synced_at, created_at, updated_at, pending_fetch_seq, pending_enabled, connection_number, login_id, sync_interval_hours
FROM import_sources
WHERE user_id = ? AND provider = ?
ORDER BY created_at, id
LIMIT 1;

-- name: ListImportSourcesByUser :many
SELECT id, user_id, provider, name, credential_ciphertext, status, last_synced_at, created_at, updated_at, pending_fetch_seq, pending_enabled, connection_number, login_id, sync_interval_hours
FROM import_sources
WHERE user_id = ?
ORDER BY created_at, id;

-- name: DeleteImportSource :exec
DELETE FROM import_sources WHERE id = ?;

-- name: InsertImportAccountLink :exec
INSERT INTO import_account_links (id, source_id, external_account_id, external_name, external_currency, account_id, mode, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateImportAccountLink :exec
UPDATE import_account_links SET external_currency = ?, account_id = ?, mode = ?, updated_at = ? WHERE id = ?;

-- name: DeleteImportAccountLink :exec
DELETE FROM import_account_links WHERE id = ?;

-- name: GetImportAccountLinkByID :one
SELECT id, source_id, external_account_id, external_name, external_currency, account_id, mode, created_at, updated_at, pending_checked_at, pending_applied_seq, pending_fetched_at
FROM import_account_links
WHERE id = ?;

-- name: ListImportAccountLinksBySource :many
SELECT id, source_id, external_account_id, external_name, external_currency, account_id, mode, created_at, updated_at, pending_checked_at, pending_applied_seq, pending_fetched_at
FROM import_account_links
WHERE source_id = ?
ORDER BY created_at, id;

-- name: DeleteImportEvent :exec
DELETE FROM import_events WHERE id = ?;

-- name: DeleteImportTransactionLink :exec
DELETE FROM import_transaction_links WHERE id = ?;

-- name: ListImportEventsBySourceStatus :many
SELECT id, source_id, run_id, payload, payload_hash, status, parse_error, received_at
FROM import_events
WHERE source_id = ? AND status = ?
ORDER BY received_at DESC, id;

-- name: GetImportTransactionLinkByID :one
SELECT id, source_id, run_id, event_id, external_account_id, external_transaction_id, transaction_id, status, external_payee, external_description, external_amount, external_currency, external_posted_at, applied_category_id, applied_payee_id, applied_tag_id, applied_rule_id, imported_at, assigned_by
FROM import_transaction_links
WHERE id = ?;

-- name: LockImportLink :one
-- No row lock on SQLite: the one connection already serializes writers.
SELECT id FROM import_transaction_links WHERE id = ?;

-- name: UpdateImportTransactionLink :exec
UPDATE import_transaction_links
SET run_id = ?, transaction_id = ?, status = ?, external_amount = ?, external_currency = ?, applied_category_id = ?, applied_payee_id = ?, applied_tag_id = ?, applied_rule_id = ?, assigned_by = ?
WHERE id = ?;

-- name: ListImportTransactionLinksBySource :many
SELECT id, source_id, run_id, event_id, external_account_id, external_transaction_id, transaction_id, status, external_payee, external_description, external_amount, external_currency, external_posted_at, applied_category_id, applied_payee_id, applied_tag_id, applied_rule_id, imported_at, assigned_by
FROM import_transaction_links
WHERE source_id = ?
ORDER BY external_posted_at DESC, id;

-- name: ListImportTransactionLinksBySourcePage :many
SELECT id, source_id, run_id, event_id, external_account_id, external_transaction_id, transaction_id, status, external_payee, external_description, external_amount, external_currency, external_posted_at, applied_category_id, applied_payee_id, applied_tag_id, applied_rule_id, imported_at, assigned_by
FROM import_transaction_links
WHERE source_id = ?
ORDER BY external_posted_at DESC, id DESC
LIMIT ? OFFSET ?;

-- name: DeleteQueuedImportTransactionLinksByExternalAccount :exec
DELETE FROM import_transaction_links WHERE source_id = sqlc.arg(source_id) AND lower(external_account_id) = lower(sqlc.arg(external_account_id)) AND status = 'queued';

-- name: MarkImportSourceSynced :exec
UPDATE import_sources SET last_synced_at = ?, updated_at = ? WHERE id = ?;

-- name: TouchImportSource :exec
UPDATE import_sources SET updated_at = ? WHERE id = ?;

-- name: ReconnectImportSource :exec
UPDATE import_sources SET name = ?, credential_ciphertext = ?, updated_at = ? WHERE id = ?;

-- name: UpsertImportCredentialKey :exec
INSERT INTO import_credential_keys (user_id, wrapped_data_key, kdf, revision, public_key, private_key_ciphertext, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (user_id) DO UPDATE SET wrapped_data_key = excluded.wrapped_data_key, kdf = excluded.kdf, revision = excluded.revision,
    public_key = excluded.public_key, private_key_ciphertext = excluded.private_key_ciphertext, updated_at = excluded.updated_at;

-- name: GetImportCredentialKey :one
SELECT user_id, wrapped_data_key, kdf, created_at, updated_at, revision, public_key, private_key_ciphertext
FROM import_credential_keys
WHERE user_id = ?;

-- name: DeleteImportCredentialKey :exec
DELETE FROM import_credential_keys WHERE user_id = ?;

-- name: ListImportRunsByUser :many
SELECT id, user_id, source_id, provider, params, status, imported_count, matched_count, skipped_count, failed_count, queued_count, amounts_updated_count, trigger, errors, started_at, finished_at
FROM import_runs
WHERE user_id = ?
ORDER BY started_at DESC, id DESC
LIMIT ?;

-- name: ListImportRunsBySource :many
SELECT id, user_id, source_id, provider, params, status, imported_count, matched_count, skipped_count, failed_count, queued_count, amounts_updated_count, trigger, errors, started_at, finished_at
FROM import_runs
WHERE user_id = ? AND source_id = ?
ORDER BY started_at DESC, id DESC
LIMIT ?;

-- name: ListImportTransactionLinksByRun :many
SELECT id, source_id, run_id, event_id, external_account_id, external_transaction_id, transaction_id, status, external_payee, external_description, external_amount, external_currency, external_posted_at, applied_category_id, applied_payee_id, applied_tag_id, applied_rule_id, imported_at, assigned_by
FROM import_transaction_links
WHERE run_id = ?
ORDER BY imported_at, id;

-- name: InsertImportRule :exec
INSERT INTO import_rules (id, user_id, source_id, action, match_field, match_type, match_value, is_case_sensitive, target_category_id, target_payee_id, target_tag_id, priority, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateImportRule :exec
UPDATE import_rules
SET source_id = ?, action = ?, match_field = ?, match_type = ?, match_value = ?, is_case_sensitive = ?, target_category_id = ?, target_payee_id = ?, target_tag_id = ?, priority = ?, updated_at = ?
WHERE id = ?;

-- name: DeleteImportRule :exec
DELETE FROM import_rules WHERE id = ?;

-- name: GetImportRuleByID :one
SELECT id, user_id, source_id, action, match_field, match_type, match_value, is_case_sensitive, target_category_id, target_payee_id, target_tag_id, priority, created_at, updated_at
FROM import_rules
WHERE id = ?;

-- name: ListImportRulesByUser :many
SELECT id, user_id, source_id, action, match_field, match_type, match_value, is_case_sensitive, target_category_id, target_payee_id, target_tag_id, priority, created_at, updated_at
FROM import_rules
WHERE user_id = ?
ORDER BY priority, created_at, id;

-- name: DeleteImportRuleLabels :exec
DELETE FROM import_rule_labels WHERE rule_id = ?;

-- name: InsertImportRuleLabel :exec
INSERT INTO import_rule_labels (rule_id, label_id) VALUES (?, ?);

-- name: ListImportRuleLabels :many
SELECT rule_id, label_id FROM import_rule_labels WHERE rule_id = ? ORDER BY label_id;

-- name: ListImportRuleLabelsByUser :many
SELECT rl.rule_id, rl.label_id
FROM import_rule_labels rl
JOIN import_rules r ON r.id = rl.rule_id
WHERE r.user_id = ?
ORDER BY rl.rule_id, rl.label_id;

-- name: DeleteImportLinkAppliedLabels :exec
DELETE FROM import_link_applied_labels WHERE link_id = ?;

-- name: InsertImportLinkAppliedLabel :exec
INSERT INTO import_link_applied_labels (link_id, label_id) VALUES (?, ?);

-- name: ListImportLinkAppliedLabels :many
SELECT link_id, label_id FROM import_link_applied_labels WHERE link_id = ? ORDER BY label_id;

-- name: ListImportTransactionLinksByUser :many
SELECT l.id, l.source_id, l.run_id, l.event_id, l.external_account_id, l.external_transaction_id, l.transaction_id, l.status, l.external_payee, l.external_description, l.external_amount, l.external_currency, l.external_posted_at, l.applied_category_id, l.applied_payee_id, l.applied_tag_id, l.applied_rule_id, l.imported_at, l.assigned_by
FROM import_transaction_links l
JOIN import_sources s ON s.id = l.source_id
WHERE s.user_id = ?
ORDER BY l.imported_at, l.id;

-- Rows other users imported into accounts the user owns (a card mapped onto
-- a shared account): the owner's rules classify them, so applying one of
-- those rules reaches them too.
-- name: ListImportTransactionLinksIntoUserAccounts :many
SELECT l.id, l.source_id, l.run_id, l.event_id, l.external_account_id, l.external_transaction_id, l.transaction_id, l.status, l.external_payee, l.external_description, l.external_amount, l.external_currency, l.external_posted_at, l.applied_category_id, l.applied_payee_id, l.applied_tag_id, l.applied_rule_id, l.imported_at, l.assigned_by
FROM import_transaction_links l
JOIN import_sources s ON s.id = l.source_id
JOIN transactions t ON t.id = l.transaction_id
JOIN accounts a ON a.id = t.account_id
WHERE a.user_id = ? AND s.user_id <> a.user_id
ORDER BY l.imported_at, l.id;

-- name: InsertImportSuggestion :exec
INSERT INTO import_suggestions (id, user_id, match_field, match_text, category_id, payee_id, transaction_type, status, created_at, updated_at, payee_name)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: TouchOpenImportSuggestion :execrows
UPDATE import_suggestions SET updated_at = ? WHERE id = ? AND status = 'open';

-- name: InsertImportSuggestionLink :exec
INSERT INTO import_suggestion_links (suggestion_id, link_id) VALUES (?, ?) ON CONFLICT (suggestion_id, link_id) DO NOTHING;

-- name: GetImportSuggestionByID :one
SELECT id, user_id, match_field, match_text, category_id, payee_id, transaction_type, status, created_at, updated_at, payee_name
FROM import_suggestions
WHERE id = ?;

-- name: ListOpenImportSuggestionsByUser :many
SELECT id, user_id, match_field, match_text, category_id, payee_id, transaction_type, status, created_at, updated_at, payee_name
FROM import_suggestions
WHERE user_id = ? AND status = 'open'
ORDER BY created_at, id;

-- name: ListImportSuggestionLinks :many
SELECT suggestion_id, link_id FROM import_suggestion_links WHERE suggestion_id = ? ORDER BY link_id;

-- name: ListOpenImportSuggestionLinksByUser :many
SELECT sl.suggestion_id, sl.link_id
FROM import_suggestion_links sl
JOIN import_suggestions s ON s.id = sl.suggestion_id
WHERE s.user_id = ? AND s.status = 'open'
ORDER BY sl.suggestion_id, sl.link_id;

-- name: LockImportSuggestion :execrows
UPDATE import_suggestions SET status = status WHERE id = ?;

-- name: DeleteImportSuggestionLink :exec
DELETE FROM import_suggestion_links WHERE suggestion_id = ? AND link_id = ?;

-- name: DeleteImportSuggestion :exec
DELETE FROM import_suggestions WHERE id = ?;

-- Clearing other users' import links that point at a deleted user's entities.
-- The four applied_* columns have no foreign key; the user's own links go
-- with the import_sources cascade.

-- name: ClearImportLinkAppliedCategoryOfUser :exec
UPDATE import_transaction_links SET applied_category_id = NULL
WHERE applied_category_id IN (SELECT x.id FROM categories x WHERE x.user_id = ?1)
  AND source_id NOT IN (SELECT s.id FROM import_sources s WHERE s.user_id = ?1);

-- name: ClearImportLinkAppliedPayeeOfUser :exec
UPDATE import_transaction_links SET applied_payee_id = NULL
WHERE applied_payee_id IN (SELECT x.id FROM payees x WHERE x.user_id = ?1)
  AND source_id NOT IN (SELECT s.id FROM import_sources s WHERE s.user_id = ?1);

-- name: ClearImportLinkAppliedTagOfUser :exec
UPDATE import_transaction_links SET applied_tag_id = NULL
WHERE applied_tag_id IN (SELECT x.id FROM tags x WHERE x.user_id = ?1)
  AND source_id NOT IN (SELECT s.id FROM import_sources s WHERE s.user_id = ?1);

-- name: ClearImportLinkAppliedRuleOfUser :exec
UPDATE import_transaction_links SET applied_rule_id = NULL
WHERE applied_rule_id IN (SELECT x.id FROM import_rules x WHERE x.user_id = ?1)
  AND source_id NOT IN (SELECT s.id FROM import_sources s WHERE s.user_id = ?1);

-- name: ListImportBridgeConnections :many
SELECT provider, COUNT(*) AS connections FROM import_sources
WHERE provider LIKE 'bridge:%'
GROUP BY provider
ORDER BY provider;

-- name: ListImportSourceIDsByProvider :many
SELECT id FROM import_sources WHERE provider = ? ORDER BY id;

-- name: RenameImportSourcesProvider :execrows
UPDATE import_sources SET provider = ?, name = ? WHERE provider = ?;

-- name: RenameImportRunsProvider :exec
UPDATE import_runs SET provider = ? WHERE provider = ?;

-- name: NextImportSourcePendingFetchSeq :one
UPDATE import_sources SET pending_fetch_seq = pending_fetch_seq + 1 WHERE id = ? RETURNING pending_fetch_seq;

-- name: LockImportSourceForPending :one
-- No row lock on SQLite: the one connection already serializes writers.
SELECT credential_ciphertext, pending_fetch_seq FROM import_sources WHERE id = ?;

-- name: KeyShareImportUser :one
-- No row lock on SQLite: the one connection already serializes writers.
SELECT id FROM users WHERE id = ?;

-- name: KeyShareImportAccount :one
-- No row lock on SQLite: the one connection already serializes writers.
SELECT id FROM accounts WHERE id = ?;

-- name: LockImportAccountLink :one
-- No row lock on SQLite: the one connection already serializes writers.
SELECT id, source_id, external_account_id, external_name, external_currency, account_id, mode, created_at, updated_at, pending_checked_at, pending_applied_seq, pending_fetched_at
FROM import_account_links
WHERE id = ?;

-- name: SetImportAccountLinkPendingAppliedSeq :exec
UPDATE import_account_links SET pending_applied_seq = ? WHERE id = ?;

-- name: SetImportAccountLinkPendingCheckedAt :exec
UPDATE import_account_links SET pending_checked_at = ? WHERE id = ?;

-- name: UpsertImportPendingTransaction :exec
INSERT INTO import_pending_transactions (id, account_link_id, external_id, amount, currency, payee, description, transacted_at, first_seen_at, last_seen_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT (account_link_id, external_id) DO UPDATE SET amount = excluded.amount, currency = excluded.currency, payee = excluded.payee, description = excluded.description, transacted_at = excluded.transacted_at, last_seen_at = excluded.last_seen_at;

-- name: ListImportPendingTransactionsByAccountLink :many
SELECT id, account_link_id, external_id, amount, currency, payee, description, transacted_at, first_seen_at, last_seen_at
FROM import_pending_transactions
WHERE account_link_id = ?
ORDER BY id;

-- name: DeleteImportPendingTransaction :exec
DELETE FROM import_pending_transactions WHERE id = ?;

-- name: DeleteImportPendingTransactionsByAccountLink :exec
DELETE FROM import_pending_transactions WHERE account_link_id = ?;

-- name: ClearImportAccountLinkPendingCheckedAt :exec
UPDATE import_account_links SET pending_checked_at = NULL WHERE id = ?;

-- name: DeleteImportPendingTransactionsBySource :exec
DELETE FROM import_pending_transactions WHERE account_link_id IN (SELECT id FROM import_account_links WHERE source_id = ?);

-- name: ClearImportAccountLinksPendingCheckedAtBySource :exec
UPDATE import_account_links SET pending_checked_at = NULL WHERE source_id = ?;

-- name: ListImportPendingTransactionsByAccount :many
SELECT p.id, p.account_link_id, p.external_id, p.amount, p.currency, p.payee, p.description, p.transacted_at, p.first_seen_at, p.last_seen_at, l.account_id, l.mode, l.pending_checked_at, l.source_id, s.user_id AS source_user_id, s.provider, s.pending_enabled AS source_pending_enabled, s.name AS source_name
FROM import_pending_transactions p
JOIN import_account_links l ON l.id = p.account_link_id
JOIN import_sources s ON s.id = l.source_id
WHERE l.account_id = ?
ORDER BY p.id;

-- name: SetImportSourcePendingEnabled :exec
UPDATE import_sources SET pending_enabled = ?, updated_at = ? WHERE id = ?;

-- name: SetImportSourceSyncInterval :exec
UPDATE import_sources SET sync_interval_hours = ?, updated_at = ? WHERE id = ?;

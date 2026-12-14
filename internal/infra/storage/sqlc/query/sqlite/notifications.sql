-- name: InsertNotification :exec
INSERT INTO notifications (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, expires_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetNotification :one
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, expires_at, client_id, approval_id, app_notification_id, app_text, app_path
FROM notifications
WHERE id = ?;

-- name: ListNotificationsByUser :many
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, expires_at, client_id, approval_id, app_notification_id, app_text, app_path
FROM notifications
WHERE user_id = ? AND kind = 'low_balance'
ORDER BY first_seen_at, id;

-- name: ListNotificationsByUserStates :many
-- states is a JSON array of state names.
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, expires_at, client_id, approval_id, app_notification_id, app_text, app_path
FROM notifications
WHERE user_id = sqlc.arg(user_id) AND kind = 'low_balance' AND state IN (SELECT j.value FROM (SELECT CAST(sqlc.arg(states) AS TEXT) AS s) w, json_each(w.s) j)
ORDER BY first_seen_at, id;

-- name: UpdateNotification :execrows
UPDATE notifications
SET kind = ?, state = ?, account_id = ?, payment_kind = ?, payment_id = ?, due_at_key = ?, payment_date = ?, amount = ?, needed = ?, first_seen_at = ?, activated_at = ?, resolved_at = ?, updated_at = ?, expires_at = ?
WHERE id = ? AND kind <> 'app';

-- name: LockNotificationRow :exec
SELECT id FROM notifications WHERE id = ?;

-- name: RekeyNotification :execrows
-- A posted recurring template becomes a transaction: the row keeps its state
-- and deliveries and only changes identity.
UPDATE notifications
SET payment_kind = 'transaction', payment_id = ?, due_at_key = '', updated_at = ?
WHERE kind = 'low_balance' AND payment_kind = 'recurring' AND payment_id = ? AND due_at_key = ?;

-- name: DeleteNotificationRekeyConflictDeliveries :exec
-- Deliveries go before their notification, the dispatcher's lock order.
DELETE FROM notification_deliveries
WHERE notification_id IN (
  SELECT n.id FROM notifications n
  WHERE n.kind = 'low_balance' AND n.payment_kind = 'transaction' AND n.payment_id = ? AND n.due_at_key = ''
    AND EXISTS (SELECT 1 FROM notifications r WHERE r.user_id = n.user_id AND r.kind = 'low_balance' AND r.payment_kind = 'recurring' AND r.payment_id = ? AND r.due_at_key = ?));

-- name: DeleteNotificationRekeyConflict :exec
-- A row already keyed by the transaction yields to the recurring row being
-- rekeyed onto it: the recurring row carries the delivery and dismissal history.
DELETE FROM notifications
WHERE notifications.kind = 'low_balance' AND notifications.payment_kind = 'transaction' AND notifications.payment_id = ? AND notifications.due_at_key = ''
  AND EXISTS (SELECT 1 FROM notifications r WHERE r.user_id = notifications.user_id AND r.kind = 'low_balance' AND r.payment_kind = 'recurring' AND r.payment_id = ? AND r.due_at_key = ?);

-- name: DeleteStaleNotificationCandidates :exec
DELETE FROM notifications WHERE kind = 'low_balance' AND state = 'candidate' AND first_seen_at < ?;

-- name: DeleteOrphanNotificationDeliveries :exec
DELETE FROM notification_deliveries
WHERE notification_id IN (
  SELECT n.id FROM notifications n
  WHERE n.kind = 'low_balance'
    AND ((n.payment_kind = 'transaction' AND NOT EXISTS (SELECT 1 FROM transactions t WHERE t.id = n.payment_id))
      OR (n.payment_kind = 'recurring' AND NOT EXISTS (SELECT 1 FROM recurring_transactions r WHERE r.id = n.payment_id))));

-- name: DeleteOrphanNotifications :exec
DELETE FROM notifications
WHERE notifications.kind = 'low_balance'
  AND ((notifications.payment_kind = 'transaction' AND NOT EXISTS (SELECT 1 FROM transactions t WHERE t.id = notifications.payment_id))
    OR (notifications.payment_kind = 'recurring' AND NOT EXISTS (SELECT 1 FROM recurring_transactions r WHERE r.id = notifications.payment_id)));

-- name: DeleteExpiredNotificationDeliveries :exec
-- Run before ClearExpiredNotificationFacts: it selects by payment_date.
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT id FROM notifications WHERE kind = 'low_balance' AND payment_date IS NOT NULL AND payment_date < ?);

-- name: ClearExpiredNotificationFacts :exec
UPDATE notifications
SET amount = NULL, needed = NULL, payment_date = NULL, updated_at = ?
WHERE kind = 'low_balance' AND payment_date IS NOT NULL AND payment_date < ?;

-- name: InsertNotificationDelivery :exec
INSERT INTO notification_deliveries (notification_id, destination_id, provider, status, attempts, next_attempt_at, claim_id, claim_until, error_kind, sent_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: GetNotificationDelivery :one
SELECT notification_id, destination_id, provider, status, attempts, next_attempt_at, claim_id, claim_until, error_kind, sent_at
FROM notification_deliveries
WHERE notification_id = ? AND destination_id = ?;

-- name: ListNotificationDeliveries :many
SELECT notification_id, destination_id, provider, status, attempts, next_attempt_at, claim_id, claim_until, error_kind, sent_at
FROM notification_deliveries
WHERE notification_id = ?
ORDER BY destination_id;

-- name: ListDueNotificationDeliveries :many
SELECT notification_id, destination_id, provider, status, attempts, next_attempt_at, claim_id, claim_until, error_kind, sent_at
FROM notification_deliveries
WHERE provider = ? AND status = 'pending' AND next_attempt_at <= ?
ORDER BY next_attempt_at, notification_id, destination_id
LIMIT ?;

-- name: ClaimNotificationDelivery :execrows
UPDATE notification_deliveries
SET status = 'sending', claim_id = ?, claim_until = ?
WHERE notification_id = ? AND destination_id = ? AND status = 'pending' AND next_attempt_at <= ?;

-- name: FinishNotificationDelivery :execrows
-- Fenced by claim_id: a delivery re-claimed after an expiry is not touched.
UPDATE notification_deliveries
SET status = ?, attempts = ?, next_attempt_at = ?, claim_until = NULL, error_kind = ?, sent_at = ?
WHERE notification_id = ? AND destination_id = ? AND claim_id = ? AND status IN ('sending', 'unknown');

-- name: HoldNotificationDelivery :exec
-- Only a row still due moves: one rescheduled meanwhile keeps its own time.
UPDATE notification_deliveries SET next_attempt_at = ?
WHERE notification_id = ? AND destination_id = ? AND status = 'pending' AND next_attempt_at <= ?;

-- name: ExpireNotificationClaims :exec
-- The process that held the claim may have sent the message.
UPDATE notification_deliveries
SET status = 'unknown', claim_until = NULL, error_kind = 'claim_expired'
WHERE status = 'sending' AND claim_until < ?;

-- name: SkipPendingDeliveriesForDestination :exec
UPDATE notification_deliveries SET status = 'skipped' WHERE destination_id = ? AND status = 'pending';

-- name: SkipPendingDeliveriesForUserDestinations :exec
UPDATE notification_deliveries SET status = 'skipped'
WHERE status = 'pending' AND destination_id IN (SELECT d.id FROM notification_destinations d WHERE d.user_id = ?);

-- name: AcquireNotificationLease :one
UPDATE notification_worker_lease
SET owner = ?, generation = generation + 1, expires_at = ?
WHERE id = 1 AND (expires_at <= ? OR owner = ?)
RETURNING generation;

-- name: RenewNotificationLease :execrows
UPDATE notification_worker_lease
SET expires_at = ?
WHERE id = 1 AND owner = ? AND generation = ? AND expires_at > ?;

-- name: ReleaseNotificationLease :execrows
UPDATE notification_worker_lease
SET expires_at = ?
WHERE id = 1 AND owner = ? AND generation = ?;

-- name: FenceNotificationLease :execrows
-- A write that takes the row lock held until COMMIT: a takeover cannot slip in
-- between the check and the caller's writes.
UPDATE notification_worker_lease
SET expires_at = expires_at
WHERE id = 1 AND owner = ? AND generation = ? AND expires_at > ?;

-- name: DeleteNotificationCandidate :execrows
DELETE FROM notifications WHERE id = ? AND kind = 'low_balance' AND state = 'candidate';

-- name: ListUserIDsWithOpenNotifications :many
SELECT DISTINCT user_id FROM notifications WHERE kind = 'low_balance' AND state IN ('candidate', 'active') ORDER BY user_id;

-- name: GetAppNotification :one
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, expires_at, client_id, approval_id, app_notification_id, app_text, app_path
FROM notifications
WHERE kind = 'app' AND user_id = ? AND client_id = ? AND app_notification_id = ?;

-- name: InsertAppNotification :exec
INSERT INTO notifications (id, user_id, kind, state, first_seen_at, activated_at, updated_at, client_id, approval_id, app_notification_id, app_text, app_path, expires_at)
VALUES (?, ?, 'app', 'active', ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateActiveAppNotification :execrows
-- Conditional on the state: a dismissal that won the row is never undone.
UPDATE notifications SET app_text = ?, app_path = ?, expires_at = ?, updated_at = ?
WHERE id = ? AND kind = 'app' AND state = 'active';

-- name: ListActiveAppNotificationIDs :many
SELECT id FROM notifications
WHERE kind = 'app' AND state = 'active' AND user_id = ? AND client_id = ?
ORDER BY first_seen_at, id;

-- name: DeleteAppDeliveriesOfNotification :exec
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT n.id FROM notifications n WHERE n.id = ? AND n.kind = 'app');

-- name: DeleteAppNotification :execrows
DELETE FROM notifications WHERE id = ? AND kind = 'app';

-- name: DeleteAppDeliveriesByClient :exec
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT n.id FROM notifications n WHERE n.kind = 'app' AND n.client_id = ?);

-- name: DeleteAppNotificationsByClient :execrows
DELETE FROM notifications WHERE kind = 'app' AND client_id = ?;

-- name: DeleteAppDeliveriesByClientUser :exec
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT n.id FROM notifications n WHERE n.kind = 'app' AND n.client_id = ? AND n.user_id = ?);

-- name: DeleteAppNotificationsByClientUser :execrows
DELETE FROM notifications WHERE kind = 'app' AND client_id = ? AND user_id = ?;

-- name: DeleteAppDeliveriesByUser :exec
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT n.id FROM notifications n WHERE n.kind = 'app' AND n.user_id = ?);

-- name: DeleteAppNotificationsByUser :execrows
DELETE FROM notifications WHERE kind = 'app' AND user_id = ?;

-- name: DeleteExpiredAppDeliveriesOf :exec
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT n.id FROM notifications n WHERE n.kind = 'app' AND n.user_id = ? AND n.client_id = ? AND n.expires_at <= ?);

-- name: DeleteExpiredAppNotificationsOf :execrows
DELETE FROM notifications WHERE kind = 'app' AND user_id = ? AND client_id = ? AND expires_at <= ?;

-- name: ListAppNotificationsByUser :many
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, expires_at, client_id, approval_id, app_notification_id, app_text, app_path
FROM notifications
WHERE kind = 'app' AND state = 'active' AND user_id = ? AND expires_at > ?
ORDER BY activated_at DESC, id;

-- name: ListWaitingAppNotificationPairs :many
SELECT DISTINCT client_id, approval_id FROM notifications
WHERE kind = 'app' AND state = 'active' AND user_id = ? AND expires_at > ?;

-- name: ListExpiredAppNotifications :many
SELECT id, user_id FROM notifications
WHERE kind = 'app' AND expires_at <= ?
ORDER BY expires_at, id
LIMIT 100;

-- name: SkipPendingDeliveriesForApp :exec
UPDATE notification_deliveries SET status = 'skipped', error_kind = 'off'
WHERE status = 'pending' AND notification_id IN (
  SELECT n.id FROM notifications n WHERE n.kind = 'app' AND n.user_id = ? AND n.client_id = ?);

-- name: DeleteNotificationDeliveriesForUserWipe :exec
-- Every row the user holds, of any kind, and every low balance warning about
-- an account the user owns, whoever receives it. Deliveries go before their
-- notifications, the dispatcher's lock order.
DELETE FROM notification_deliveries
WHERE notification_id IN (
  SELECT n.id FROM notifications n
  WHERE n.user_id = sqlc.arg(user_id)
     OR n.account_id IN (SELECT a.id FROM accounts a WHERE a.user_id = sqlc.arg(user_id)));

-- name: DeleteNotificationsForUserWipe :exec
DELETE FROM notifications
WHERE notifications.user_id = sqlc.arg(user_id)
   OR notifications.account_id IN (SELECT a.id FROM accounts a WHERE a.user_id = sqlc.arg(user_id));

-- name: ShareLockNotificationRecipient :many
-- A reconcile write takes this before any notification row: it waits for a
-- wipe that holds the users row FOR UPDATE, then finds the row gone.
SELECT id FROM users WHERE id = sqlc.arg(id);

-- name: ShareLockNotificationAccount :many
SELECT id FROM accounts WHERE id = sqlc.arg(id);

-- name: DismissNotification :execrows
-- State only, whatever the kind: the caller has already judged the row.
UPDATE notifications SET state = 'dismissed', updated_at = ? WHERE id = ?;

-- name: InsertDailyReminder :execrows
-- One reminder per user and local day: a repeat answers zero rows.
INSERT INTO notifications (id, user_id, kind, state, due_at_key, first_seen_at, activated_at, updated_at, expires_at)
VALUES (?, ?, 'daily_reminder', 'active', ?, ?, ?, ?, ?)
ON CONFLICT (user_id, due_at_key) WHERE kind = 'daily_reminder' DO NOTHING;

-- name: CountDailyRemindersForDate :one
SELECT COUNT(*) FROM notifications WHERE user_id = ? AND kind = 'daily_reminder' AND due_at_key = ?;

-- name: ListOpenDailyReminders :many
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, expires_at, client_id, approval_id, app_notification_id, app_text, app_path
FROM notifications
WHERE user_id = ? AND kind = 'daily_reminder' AND state = 'active'
ORDER BY first_seen_at, id;

-- name: ListUserIDsWithOpenDailyReminders :many
SELECT DISTINCT user_id FROM notifications WHERE kind = 'daily_reminder' AND state = 'active' ORDER BY user_id;

-- name: SkipPendingDeliveriesForNotification :exec
-- Only an open daily reminder's deliveries: a low-balance warning is never touched.
UPDATE notification_deliveries SET status = 'skipped'
WHERE notification_id = ? AND status = 'pending'
  AND notification_id IN (SELECT n.id FROM notifications n WHERE n.kind = 'daily_reminder' AND n.state = 'active');

-- name: ResolveDailyReminder :execrows
UPDATE notifications SET state = 'resolved', resolved_at = ?, updated_at = ?
WHERE id = ? AND kind = 'daily_reminder' AND state = 'active';

-- name: DeleteExpiredReminderDeliveries :exec
-- Deliveries go before their notifications, the dispatcher's lock order.
DELETE FROM notification_deliveries
WHERE notification_id IN (SELECT id FROM notifications WHERE kind = 'daily_reminder' AND first_seen_at < ?);

-- name: DeleteExpiredReminders :exec
DELETE FROM notifications WHERE kind = 'daily_reminder' AND first_seen_at < ?;

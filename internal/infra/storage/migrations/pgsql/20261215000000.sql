-- A second notification kind, the daily reminder, shares the table. A reminder
-- is about no account or payment, so those columns become nullable, and a CHECK
-- pins the exact shape of each kind. expires_at is the reminder's own deadline.
-- The identity index now covers low-balance rows only; a reminder is unique per
-- (user, day) through due_at_key.
ALTER TABLE notifications ALTER COLUMN account_id DROP NOT NULL;
ALTER TABLE notifications ALTER COLUMN payment_kind DROP NOT NULL;
ALTER TABLE notifications ALTER COLUMN payment_id DROP NOT NULL;
ALTER TABLE notifications ADD COLUMN expires_at TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_shape_check CHECK (
    (kind = 'low_balance' AND account_id IS NOT NULL AND payment_kind IS NOT NULL AND payment_id IS NOT NULL AND expires_at IS NULL)
    OR (kind = 'daily_reminder' AND account_id IS NULL AND payment_kind IS NULL AND payment_id IS NULL
        AND payment_date IS NULL AND amount IS NULL AND needed IS NULL AND due_at_key <> ''
        AND activated_at IS NOT NULL AND expires_at IS NOT NULL AND state IN ('active', 'resolved', 'dismissed')));
DROP INDEX notifications_identity_uniq;
CREATE UNIQUE INDEX notifications_identity_uniq ON notifications (user_id, payment_kind, payment_id, due_at_key) WHERE kind = 'low_balance';
CREATE UNIQUE INDEX notifications_reminder_uniq ON notifications (user_id, due_at_key) WHERE kind = 'daily_reminder';

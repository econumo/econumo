-- App notifications: one more kind in the notifications table, beside low
-- balance and the daily reminder. The app columns are added, a foreign key ties
-- a row to its app install, and the shape CHECK gains the app kind. Altered in
-- place: no stored value is rewritten.
-- The ALTERs take ACCESS EXCLUSIVE on notifications and the foreign key takes
-- SHARE ROW EXCLUSIVE on oauth_app_installs. A session already holding either
-- table must fail this migration fast (it is retried at the next boot) instead
-- of queueing every other reader and writer behind the waiting lock.
SET LOCAL lock_timeout = '5s';
ALTER TABLE notifications ADD COLUMN client_id UUID DEFAULT NULL;
ALTER TABLE notifications ADD COLUMN approval_id UUID DEFAULT NULL;
ALTER TABLE notifications ADD COLUMN app_notification_id TEXT DEFAULT NULL;
ALTER TABLE notifications ADD COLUMN app_text TEXT DEFAULT NULL;
ALTER TABLE notifications ADD COLUMN app_path TEXT DEFAULT NULL;
ALTER TABLE notifications DROP CONSTRAINT notifications_kind_shape_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_shape_check CHECK (
    (kind = 'low_balance' AND account_id IS NOT NULL AND payment_kind IS NOT NULL AND payment_id IS NOT NULL AND expires_at IS NULL
        AND client_id IS NULL AND approval_id IS NULL AND app_notification_id IS NULL AND app_text IS NULL AND app_path IS NULL)
    OR (kind = 'daily_reminder' AND account_id IS NULL AND payment_kind IS NULL AND payment_id IS NULL
        AND payment_date IS NULL AND amount IS NULL AND needed IS NULL AND due_at_key <> ''
        AND activated_at IS NOT NULL AND expires_at IS NOT NULL AND state IN ('active', 'resolved', 'dismissed')
        AND client_id IS NULL AND approval_id IS NULL AND app_notification_id IS NULL AND app_text IS NULL AND app_path IS NULL)
    OR (kind = 'app'
        AND state IN ('active', 'dismissed')
        AND account_id IS NULL AND payment_kind IS NULL AND payment_id IS NULL
        AND due_at_key = '' AND payment_date IS NULL AND amount IS NULL AND needed IS NULL
        AND client_id IS NOT NULL AND approval_id IS NOT NULL
        AND app_notification_id IS NOT NULL AND length(app_notification_id) BETWEEN 1 AND 200
        AND app_text IS NOT NULL AND length(app_text) BETWEEN 1 AND 200
        AND (app_path IS NULL OR (octet_length(app_path) BETWEEN 1 AND 200 AND substr(app_path, 1, 1) = '/' AND substr(app_path, 1, 2) <> '//'))
        AND expires_at IS NOT NULL AND activated_at IS NOT NULL AND resolved_at IS NULL));
ALTER TABLE notifications ADD CONSTRAINT notifications_app_install_fkey
    FOREIGN KEY (user_id, client_id) REFERENCES oauth_app_installs (user_id, client_id) ON DELETE CASCADE;
CREATE UNIQUE INDEX notifications_app_identity_uniq ON notifications (user_id, client_id, app_notification_id) WHERE kind = 'app';
CREATE INDEX notifications_app_oldest_idx ON notifications (user_id, client_id, first_seen_at, id) WHERE kind = 'app' AND state = 'active';
CREATE INDEX notifications_app_expiry_idx ON notifications (expires_at, id) WHERE kind = 'app';
-- Led by the client for an app's cleanup; also serves the cascade from
-- oauth_app_installs, whose DELETE carries no kind predicate.
CREATE INDEX notifications_app_client_idx ON notifications (client_id, user_id, expires_at) WHERE client_id IS NOT NULL;

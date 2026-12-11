-- Per-app notification switches, both on by default, and the moment Send was
-- last turned on. The permission stored so far was accepted from an approval
-- screen that never showed it, so it is turned off everywhere: the user is
-- asked again. The index serves cleanup by client.
-- A session already holding either table must fail this migration fast (it is
-- retried at the next boot) instead of queueing everyone behind the waiting lock.
SET LOCAL lock_timeout = '5s';
ALTER TABLE oauth_app_installs ADD COLUMN notify_send BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE oauth_app_installs ADD COLUMN notify_dot BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE oauth_app_installs ADD COLUMN notify_send_since TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL;
UPDATE oauth_app_installs SET approved_notifications = false WHERE approved_notifications = true;
CREATE INDEX notifications_app_client_idx ON notifications (client_id, user_id) WHERE kind = 'app';

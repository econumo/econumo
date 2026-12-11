-- Per-app notification switches, both on by default, and the moment Send was
-- last turned on. The permission stored so far was accepted from an approval
-- screen that never showed it, so it is turned off everywhere: the user is
-- asked again. The index serves cleanup by client.
ALTER TABLE oauth_app_installs ADD COLUMN notify_send BOOLEAN DEFAULT '1' NOT NULL;
ALTER TABLE oauth_app_installs ADD COLUMN notify_dot BOOLEAN DEFAULT '1' NOT NULL;
ALTER TABLE oauth_app_installs ADD COLUMN notify_send_since DATETIME DEFAULT NULL;
UPDATE oauth_app_installs SET approved_notifications = false WHERE approved_notifications = true;
CREATE INDEX notifications_app_client_idx ON notifications (client_id, user_id) WHERE kind = 'app';

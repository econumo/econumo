-- App notifications: the Status text switch, the third one under Allow
-- notifications. Off hides the app's launcher text; the app may still set it.
ALTER TABLE oauth_app_installs ADD COLUMN notify_status BOOLEAN NOT NULL DEFAULT true;

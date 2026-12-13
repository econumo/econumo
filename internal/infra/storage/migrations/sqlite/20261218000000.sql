-- App notifications: one more kind in the notifications table, beside low
-- balance and the daily reminder. The app columns are added, a foreign key ties
-- a row to its app install, and the shape CHECK gains the app kind. A rebuild:
-- SQLite cannot add a table constraint in place. Foreign keys are off while the
-- old table is dropped, so its deliveries stay.
PRAGMA foreign_keys = OFF;
CREATE TABLE notifications_new
(
    id                    TEXT          NOT NULL
    , user_id             TEXT          NOT NULL
    , kind                TEXT          NOT NULL
    , state               TEXT          NOT NULL
    , account_id          TEXT          DEFAULT NULL
    , payment_kind        TEXT          DEFAULT NULL
    , payment_id          TEXT          DEFAULT NULL
    , due_at_key          TEXT          NOT NULL DEFAULT ''
    , payment_date        DATETIME      DEFAULT NULL
    , amount              NUMERIC(19,8) DEFAULT NULL
    , needed              NUMERIC(19,8) DEFAULT NULL
    , first_seen_at       DATETIME      NOT NULL
    , activated_at        DATETIME      DEFAULT NULL
    , resolved_at         DATETIME      DEFAULT NULL
    , updated_at          DATETIME      NOT NULL
    , expires_at          DATETIME      DEFAULT NULL
    , client_id           TEXT          DEFAULT NULL
    , approval_id         TEXT          DEFAULT NULL
    , app_notification_id TEXT          DEFAULT NULL
    , app_text            TEXT          DEFAULT NULL
    , app_path            TEXT          DEFAULT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (account_id) REFERENCES accounts (id) ON DELETE CASCADE
    , FOREIGN KEY (user_id, client_id) REFERENCES oauth_app_installs (user_id, client_id) ON DELETE CASCADE
    , CHECK (state IN ('candidate', 'active', 'resolved', 'dismissed'))
    , CONSTRAINT notifications_kind_shape_check CHECK (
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
            AND (app_path IS NULL OR (length(CAST(app_path AS BLOB)) BETWEEN 1 AND 200 AND substr(app_path, 1, 1) = '/' AND substr(app_path, 1, 2) <> '//'))
            AND expires_at IS NOT NULL AND activated_at IS NOT NULL AND resolved_at IS NULL)
    )
);
INSERT INTO notifications_new (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, expires_at)
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at, expires_at
FROM notifications;
DROP TABLE notifications;
ALTER TABLE notifications_new RENAME TO notifications;
CREATE UNIQUE INDEX notifications_identity_uniq ON notifications (user_id, payment_kind, payment_id, due_at_key) WHERE kind = 'low_balance';
CREATE UNIQUE INDEX notifications_reminder_uniq ON notifications (user_id, due_at_key) WHERE kind = 'daily_reminder';
CREATE UNIQUE INDEX notifications_app_identity_uniq ON notifications (user_id, client_id, app_notification_id) WHERE kind = 'app';
CREATE INDEX notifications_app_oldest_idx ON notifications (user_id, client_id, first_seen_at, id) WHERE kind = 'app' AND state = 'active';
CREATE INDEX notifications_app_expiry_idx ON notifications (expires_at, id) WHERE kind = 'app';
-- Led by the client for an app's cleanup; also serves the cascade from
-- oauth_app_installs, whose DELETE carries no kind predicate.
CREATE INDEX notifications_app_client_idx ON notifications (client_id, user_id, expires_at) WHERE client_id IS NOT NULL;
CREATE INDEX notifications_user_state_idx ON notifications (user_id, state);
CREATE INDEX notifications_payment_idx ON notifications (payment_kind, payment_id);
PRAGMA foreign_keys = ON;

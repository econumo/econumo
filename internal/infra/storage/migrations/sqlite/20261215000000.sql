-- A second notification kind, the daily reminder, shares the table. A reminder
-- is about no account or payment, so those columns become nullable, and a CHECK
-- pins the exact shape of each kind. expires_at is the reminder's own deadline.
-- The identity index now covers low-balance rows only; a reminder is unique per
-- (user, day) through due_at_key.
PRAGMA foreign_keys = OFF;
CREATE TABLE notifications_new
(
    id              TEXT          NOT NULL
    , user_id       TEXT          NOT NULL
    , kind          TEXT          NOT NULL
    , state         TEXT          NOT NULL
    , account_id    TEXT          DEFAULT NULL
    , payment_kind  TEXT          DEFAULT NULL
    , payment_id    TEXT          DEFAULT NULL
    , due_at_key    TEXT          NOT NULL DEFAULT ''
    , payment_date  DATETIME      DEFAULT NULL
    , amount        NUMERIC(19,8) DEFAULT NULL
    , needed        NUMERIC(19,8) DEFAULT NULL
    , first_seen_at DATETIME      NOT NULL
    , activated_at  DATETIME      DEFAULT NULL
    , resolved_at   DATETIME      DEFAULT NULL
    , updated_at    DATETIME      NOT NULL
    , expires_at    DATETIME      DEFAULT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (account_id) REFERENCES accounts (id) ON DELETE CASCADE
    , CHECK (state IN ('candidate', 'active', 'resolved', 'dismissed'))
    , CONSTRAINT notifications_kind_shape_check CHECK (
        (kind = 'low_balance' AND account_id IS NOT NULL AND payment_kind IS NOT NULL AND payment_id IS NOT NULL AND expires_at IS NULL)
        OR (kind = 'daily_reminder' AND account_id IS NULL AND payment_kind IS NULL AND payment_id IS NULL
            AND payment_date IS NULL AND amount IS NULL AND needed IS NULL AND due_at_key <> ''
            AND activated_at IS NOT NULL AND expires_at IS NOT NULL AND state IN ('active', 'resolved', 'dismissed')))
);
INSERT INTO notifications_new (id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at)
SELECT id, user_id, kind, state, account_id, payment_kind, payment_id, due_at_key, payment_date, amount, needed, first_seen_at, activated_at, resolved_at, updated_at
FROM notifications;
DROP TABLE notifications;
ALTER TABLE notifications_new RENAME TO notifications;
CREATE UNIQUE INDEX notifications_identity_uniq ON notifications (user_id, payment_kind, payment_id, due_at_key) WHERE kind = 'low_balance';
CREATE UNIQUE INDEX notifications_reminder_uniq ON notifications (user_id, due_at_key) WHERE kind = 'daily_reminder';
CREATE INDEX notifications_user_state_idx ON notifications (user_id, state);
CREATE INDEX notifications_payment_idx ON notifications (payment_kind, payment_id);
PRAGMA foreign_keys = ON;

-- Low balance notifications. due_at_key is the recurring template's due date
-- (Y-m-d), or '' for a transaction, so the identity key never holds a NULL.
CREATE TABLE telegram_links
(
    id             UUID     NOT NULL
    , user_id      UUID     NOT NULL
    , bot_id       BIGINT   NOT NULL
    , chat_id      BIGINT   NOT NULL
    , display_name TEXT     NOT NULL
    , connected_at TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX telegram_links_user_uniq ON telegram_links (user_id);
CREATE UNIQUE INDEX telegram_links_chat_uniq ON telegram_links (chat_id);

CREATE TABLE telegram_link_codes
(
    code_hash                TEXT     NOT NULL
    , user_id                UUID     NOT NULL
    , credentials_generation BIGINT   NOT NULL
    , expires_at             TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (code_hash)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX telegram_link_codes_user_uniq ON telegram_link_codes (user_id);

CREATE TABLE telegram_pairings
(
    id                       UUID     NOT NULL
    , user_id                UUID     NOT NULL
    , bot_id                 BIGINT   NOT NULL
    , chat_id                BIGINT   NOT NULL
    , display_name           TEXT     NOT NULL
    , challenge_hash         TEXT     NOT NULL
    , attempts               SMALLINT NOT NULL DEFAULT 0
    , credentials_generation BIGINT   NOT NULL
    , expires_at             TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX telegram_pairings_user_uniq ON telegram_pairings (user_id);
CREATE INDEX telegram_pairings_chat_idx ON telegram_pairings (bot_id, chat_id);

CREATE TABLE telegram_bot_state
(
    bot_id              BIGINT   NOT NULL
    , update_offset     BIGINT   NOT NULL
    , offset_updated_at TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (bot_id)
);

CREATE TABLE notification_worker_lease
(
    id           SMALLINT NOT NULL
    , owner      TEXT     NOT NULL
    , generation BIGINT   NOT NULL
    , expires_at TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (id)
    , CHECK (id = 1)
);
INSERT INTO notification_worker_lease (id, owner, generation, expires_at) VALUES (1, '', 0, '1970-01-01 00:00:00');

CREATE TABLE notifications
(
    id              UUID          NOT NULL
    , user_id       UUID          NOT NULL
    , kind          TEXT          NOT NULL
    , state         TEXT          NOT NULL
    , account_id    UUID          NOT NULL
    , payment_kind  TEXT          NOT NULL
    , payment_id    UUID          NOT NULL
    , due_at_key    TEXT          NOT NULL DEFAULT ''
    , payment_date  TIMESTAMP(0) WITHOUT TIME ZONE      DEFAULT NULL
    , amount        NUMERIC(19,8) DEFAULT NULL
    , needed        NUMERIC(19,8) DEFAULT NULL
    , first_seen_at TIMESTAMP(0) WITHOUT TIME ZONE      NOT NULL
    , activated_at  TIMESTAMP(0) WITHOUT TIME ZONE      DEFAULT NULL
    , resolved_at   TIMESTAMP(0) WITHOUT TIME ZONE      DEFAULT NULL
    , updated_at    TIMESTAMP(0) WITHOUT TIME ZONE      NOT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (account_id) REFERENCES accounts (id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX notifications_identity_uniq ON notifications (user_id, payment_kind, payment_id, due_at_key);
CREATE INDEX notifications_user_state_idx ON notifications (user_id, state);
CREATE INDEX notifications_payment_idx ON notifications (payment_kind, payment_id);

CREATE TABLE notification_deliveries
(
    notification_id   UUID     NOT NULL
    , channel         TEXT     NOT NULL
    , link_id         UUID     NOT NULL
    , status          TEXT     NOT NULL
    , attempts        SMALLINT NOT NULL DEFAULT 0
    , next_attempt_at TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , claim_id        TEXT     NOT NULL DEFAULT ''
    , claim_until     TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL
    , error_kind      TEXT     NOT NULL DEFAULT ''
    , sent_at         TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL
    , PRIMARY KEY (notification_id, channel)
    , FOREIGN KEY (notification_id) REFERENCES notifications (id) ON DELETE CASCADE
);
CREATE INDEX notification_deliveries_due_idx ON notification_deliveries (status, next_attempt_at);
CREATE INDEX notification_deliveries_link_idx ON notification_deliveries (link_id);

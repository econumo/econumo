-- Low balance notifications. due_at_key is the recurring template's due date
-- (Y-m-d), or '' for a transaction, so the identity key never holds a NULL.
-- Destinations, verifications and cursors are provider-neutral: a destination
-- is one verified address (a Telegram chat today); deleting one keeps its
-- delivery history, whose pending rows are skipped instead.
CREATE TABLE notification_destinations
(
    id                   UUID     NOT NULL
    , user_id            UUID     NOT NULL
    , provider           TEXT     NOT NULL
    , address            TEXT     NOT NULL
    , sender_instance_id TEXT     NOT NULL DEFAULT ''
    , display_name       TEXT     NOT NULL DEFAULT ''
    , data               TEXT     NOT NULL DEFAULT '{}'
    , connected_at       TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , CHECK (provider <> '')
    , CHECK (address <> '')
);
CREATE UNIQUE INDEX notification_destinations_address_uniq ON notification_destinations (provider, address);
CREATE INDEX notification_destinations_user_idx ON notification_destinations (user_id, provider);

CREATE TABLE notification_verifications
(
    id                       UUID     NOT NULL
    , user_id                UUID     NOT NULL
    , provider               TEXT     NOT NULL
    , stage                  TEXT     NOT NULL
    , secret_hash            TEXT     NOT NULL
    , address                TEXT     NOT NULL DEFAULT ''
    , sender_instance_id     TEXT     NOT NULL DEFAULT ''
    , display_name           TEXT     NOT NULL DEFAULT ''
    , attempts               SMALLINT NOT NULL DEFAULT 0
    , credentials_generation BIGINT   NOT NULL
    , expires_at             TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , CHECK (provider <> '')
    , CHECK (stage IN ('token', 'challenge'))
    , CHECK (stage <> 'challenge' OR address <> '')
);
CREATE UNIQUE INDEX notification_verifications_secret_uniq ON notification_verifications (secret_hash);
CREATE UNIQUE INDEX notification_verifications_user_stage_uniq ON notification_verifications (user_id, provider, stage);
CREATE INDEX notification_verifications_address_idx ON notification_verifications (provider, sender_instance_id, address);

CREATE TABLE notification_cursors
(
    provider             TEXT     NOT NULL
    , sender_instance_id TEXT     NOT NULL
    , update_offset      BIGINT   NOT NULL
    , offset_updated_at  TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (provider, sender_instance_id)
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
    , CHECK (state IN ('candidate', 'active', 'resolved', 'dismissed'))
);
CREATE UNIQUE INDEX notifications_identity_uniq ON notifications (user_id, payment_kind, payment_id, due_at_key);
CREATE INDEX notifications_user_state_idx ON notifications (user_id, state);
CREATE INDEX notifications_payment_idx ON notifications (payment_kind, payment_id);

CREATE TABLE notification_deliveries
(
    notification_id   UUID     NOT NULL
    , destination_id  UUID     NOT NULL
    , provider        TEXT     NOT NULL
    , status          TEXT     NOT NULL
    , attempts        SMALLINT NOT NULL DEFAULT 0
    , next_attempt_at TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , claim_id        TEXT     NOT NULL DEFAULT ''
    , claim_until     TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL
    , error_kind      TEXT     NOT NULL DEFAULT ''
    , sent_at         TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL
    , PRIMARY KEY (notification_id, destination_id)
    , FOREIGN KEY (notification_id) REFERENCES notifications (id) ON DELETE CASCADE
    , CHECK (status IN ('pending', 'sending', 'sent', 'unknown', 'failed', 'skipped'))
);
CREATE INDEX notification_deliveries_due_idx ON notification_deliveries (provider, status, next_attempt_at);
CREATE INDEX notification_deliveries_destination_idx ON notification_deliveries (destination_id);

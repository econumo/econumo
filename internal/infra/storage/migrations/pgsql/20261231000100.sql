-- One connection for all devices of a user (docs/econumo-bridges.md). The server
-- encrypts it to public_key; only a device that knows the passphrase opens it.
ALTER TABLE import_credential_keys ADD COLUMN revision BIGINT NOT NULL DEFAULT 1;
ALTER TABLE import_credential_keys ADD COLUMN public_key TEXT NOT NULL DEFAULT '';
ALTER TABLE import_credential_keys ADD COLUMN private_key_ciphertext TEXT NOT NULL DEFAULT '';
CREATE TABLE import_bridge_connections
(
    source_id       UUID NOT NULL
    , connection_id TEXT NOT NULL
    , ciphertext    TEXT NOT NULL
    , revision      BIGINT NOT NULL
    , updated_at    TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (source_id)
    , FOREIGN KEY (source_id) REFERENCES import_sources (id) ON DELETE CASCADE
);
-- What a bridge needs to end a connection at the bank. No foreign key: a row
-- outlives the connection, its source and its user until the bridge confirmed.
CREATE TABLE import_bridge_tickets
(
    connection_id     TEXT NOT NULL
    , provider        TEXT NOT NULL
    , ticket          TEXT NOT NULL
    , attempts        BIGINT NOT NULL DEFAULT 0
    , next_attempt_at TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , created_at      TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (connection_id)
);
CREATE INDEX import_bridge_tickets_next_idx ON import_bridge_tickets (next_attempt_at);

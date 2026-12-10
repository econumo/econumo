ALTER TABLE import_sources ADD COLUMN pending_fetch_seq BIGINT NOT NULL DEFAULT 0;
ALTER TABLE import_sources ADD COLUMN pending_enabled BOOLEAN DEFAULT true NOT NULL;
ALTER TABLE import_account_links ADD COLUMN pending_checked_at TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL;
ALTER TABLE import_account_links ADD COLUMN pending_applied_seq BIGINT NOT NULL DEFAULT 0;
CREATE TABLE import_pending_transactions
(
    id                UUID NOT NULL
    , account_link_id UUID NOT NULL
    , external_id     TEXT NOT NULL
    , amount          TEXT NOT NULL
    , currency        TEXT NOT NULL
    , payee           TEXT NOT NULL
    , description     TEXT NOT NULL
    , transacted_at   TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL
    , first_seen_at   TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , last_seen_at    TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (account_link_id) REFERENCES import_account_links (id) ON DELETE CASCADE
    , UNIQUE (account_link_id, external_id)
);

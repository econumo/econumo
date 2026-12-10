ALTER TABLE import_sources ADD COLUMN pending_fetch_seq INTEGER NOT NULL DEFAULT 0;
ALTER TABLE import_sources ADD COLUMN pending_enabled BOOLEAN DEFAULT '1' NOT NULL;
ALTER TABLE import_account_links ADD COLUMN pending_checked_at DATETIME DEFAULT NULL;
ALTER TABLE import_account_links ADD COLUMN pending_applied_seq INTEGER NOT NULL DEFAULT 0;
CREATE TABLE import_pending_transactions
(
    id                TEXT NOT NULL
    , account_link_id TEXT NOT NULL
    , external_id     TEXT NOT NULL
    , amount          TEXT NOT NULL
    , currency        TEXT NOT NULL
    , payee           TEXT NOT NULL
    , description     TEXT NOT NULL
    , transacted_at   DATETIME DEFAULT NULL
    , first_seen_at   DATETIME NOT NULL
    , last_seen_at    DATETIME NOT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (account_link_id) REFERENCES import_account_links (id) ON DELETE CASCADE
    , UNIQUE (account_link_id, external_id)
);

-- Bridges of the Econumo bridge protocol (docs/econumo-bridges.md), added by
-- command. The id is the name in lower case: the same name is the same bridge.
CREATE TABLE import_bridges
(
    id                TEXT NOT NULL
    , name            TEXT NOT NULL
    , address         TEXT NOT NULL
    , secret          TEXT NOT NULL
    , answer_key_seen BOOLEAN DEFAULT '0' NOT NULL
    , removed_at      DATETIME DEFAULT NULL
    , created_at      DATETIME NOT NULL
    , updated_at      DATETIME NOT NULL
    , PRIMARY KEY (id)
);
ALTER TABLE import_sources ADD COLUMN connection_number INTEGER NOT NULL DEFAULT 0;
ALTER TABLE import_sources ADD COLUMN login_id TEXT DEFAULT NULL;
ALTER TABLE import_account_links ADD COLUMN pending_fetched_at DATETIME DEFAULT NULL;

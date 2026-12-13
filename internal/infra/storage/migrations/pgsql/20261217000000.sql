-- Activity of OAuth clients (embedded apps, MCP clients) and personal access
-- tokens: ids and codes only. A token row (source 'token') carries the token id
-- as client_id and grant_id. No foreign key to clients, grants or tokens, so
-- history outlives an uninstalled app or a deleted token.
CREATE TABLE audit_events
(
    id              UUID NOT NULL
    , user_id       UUID NOT NULL
    , client_id     UUID NOT NULL
    , grant_id      UUID NOT NULL
    , app_name      TEXT NOT NULL
    , source        TEXT NOT NULL
    , subject       TEXT NOT NULL
    , verb          TEXT NOT NULL
    , kind          TEXT NOT NULL
    , outcome       TEXT NOT NULL
    , count         INTEGER DEFAULT 1 NOT NULL
    , resource_type TEXT DEFAULT NULL
    , resource_id   UUID DEFAULT NULL
    , fold_key      TEXT DEFAULT NULL
    , occurred_at   TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , CHECK (source IN ('app', 'token'))
    , CHECK (kind IN ('read', 'write'))
    , CHECK (outcome IN ('ok', 'refused', 'failed'))
    , CHECK (count >= 1)
    , CHECK ((resource_type IS NULL) = (resource_id IS NULL))
    -- A row naming a resource is one request: never folded or merged.
    , CHECK (resource_id IS NULL OR (fold_key IS NULL AND count = 1))
    , CHECK (source <> 'token' OR client_id = grant_id)
);
CREATE INDEX IDX_audit_events_user_occurred ON audit_events (user_id, occurred_at);
CREATE INDEX IDX_audit_events_user_client ON audit_events (user_id, client_id, id);
CREATE INDEX IDX_audit_events_user_id ON audit_events (user_id, id);
CREATE INDEX IDX_audit_events_occurred ON audit_events (occurred_at);
CREATE UNIQUE INDEX UNIQ_audit_events_fold_key ON audit_events (fold_key) WHERE fold_key IS NOT NULL;

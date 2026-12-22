-- An embedded app may run its own MCP server, which an assistant signs in to
-- through Econumo: such a code and grant carry scope app_mcp, the app's
-- address, the app's client and the approval of the app they were issued
-- under. A grant with an empty resource is for Econumo's own /mcp, as every
-- grant stored before this version is.
-- Both tables are rebuilt, because their CHECKs change. Foreign keys are off:
-- dropping oauth_grants would otherwise delete every oauth_refresh_tokens_spent
-- row through its cascade. The new table takes the old name (never the
-- reverse), so that reference stays valid.
PRAGMA foreign_keys = OFF;
CREATE TABLE oauth_authorization_codes_new
(
    code_hash                TEXT NOT NULL
    , client_id              TEXT NOT NULL
    , user_id                TEXT NOT NULL
    , redirect_uri           TEXT NOT NULL
    , code_challenge         TEXT NOT NULL
    , resource               TEXT NOT NULL
    , credentials_generation INTEGER NOT NULL
    , created_at             DATETIME NOT NULL
    , expires_at             DATETIME NOT NULL
    , scope                  TEXT NOT NULL DEFAULT 'mcp'
    , approval_id            TEXT DEFAULT NULL
    , resource_client_id     TEXT DEFAULT NULL
    , resource_approval_id   TEXT DEFAULT NULL
    , PRIMARY KEY (code_hash)
    , FOREIGN KEY (client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (resource_client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , CHECK ((scope IN ('mcp', 'read') AND approval_id IS NULL AND resource_client_id IS NULL AND resource_approval_id IS NULL)
        OR (scope = 'app' AND approval_id IS NOT NULL AND resource_client_id IS NULL AND resource_approval_id IS NULL)
        OR (scope = 'app_mcp' AND approval_id IS NULL AND resource <> '' AND resource_client_id IS NOT NULL AND resource_approval_id IS NOT NULL))
);
INSERT INTO oauth_authorization_codes_new (code_hash, client_id, user_id, redirect_uri, code_challenge, resource,
    credentials_generation, created_at, expires_at, scope, approval_id)
SELECT code_hash, client_id, user_id, redirect_uri, code_challenge, resource,
    credentials_generation, created_at, expires_at, scope, approval_id
FROM oauth_authorization_codes;
DROP TABLE oauth_authorization_codes;
ALTER TABLE oauth_authorization_codes_new RENAME TO oauth_authorization_codes;
CREATE INDEX IDX_oauth_codes_expires_at ON oauth_authorization_codes (expires_at);
CREATE INDEX IDX_oauth_codes_client_user ON oauth_authorization_codes (client_id, user_id);
CREATE INDEX IDX_oauth_codes_user_id ON oauth_authorization_codes (user_id);
CREATE INDEX IDX_oauth_codes_resource_client ON oauth_authorization_codes (resource_client_id, user_id);

CREATE TABLE oauth_grants_new
(
    id                        TEXT NOT NULL
    , user_id                 TEXT NOT NULL
    , client_id               TEXT NOT NULL
    , refresh_token_hash      TEXT NOT NULL
    , prev_refresh_token_hash TEXT DEFAULT NULL
    , rotated_at              DATETIME DEFAULT NULL
    , created_at              DATETIME NOT NULL
    , last_used_at            DATETIME NOT NULL
    , expires_at              DATETIME NOT NULL
    , revoked_at              DATETIME DEFAULT NULL
    , scope                   TEXT NOT NULL DEFAULT 'mcp'
    , approval_id             TEXT DEFAULT NULL
    , resource                TEXT NOT NULL DEFAULT ''
    , resource_client_id      TEXT DEFAULT NULL
    , resource_approval_id    TEXT DEFAULT NULL
    , PRIMARY KEY (id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , FOREIGN KEY (resource_client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , CHECK ((scope IN ('mcp', 'read') AND approval_id IS NULL AND resource_client_id IS NULL AND resource_approval_id IS NULL)
        OR (scope = 'app' AND approval_id IS NOT NULL AND resource_client_id IS NULL AND resource_approval_id IS NULL)
        OR (scope = 'app_mcp' AND approval_id IS NULL AND resource <> '' AND resource_client_id IS NOT NULL AND resource_approval_id IS NOT NULL))
);
INSERT INTO oauth_grants_new (id, user_id, client_id, refresh_token_hash, prev_refresh_token_hash, rotated_at,
    created_at, last_used_at, expires_at, revoked_at, scope, approval_id)
SELECT id, user_id, client_id, refresh_token_hash, prev_refresh_token_hash, rotated_at,
    created_at, last_used_at, expires_at, revoked_at, scope, approval_id
FROM oauth_grants;
DROP TABLE oauth_grants;
ALTER TABLE oauth_grants_new RENAME TO oauth_grants;
CREATE UNIQUE INDEX UNIQ_oauth_grants_refresh ON oauth_grants (refresh_token_hash);
CREATE INDEX IDX_oauth_grants_user_id ON oauth_grants (user_id);
CREATE INDEX IDX_oauth_grants_client ON oauth_grants (client_id, revoked_at, created_at, id);
CREATE INDEX IDX_oauth_grants_resource_client ON oauth_grants (resource_client_id, revoked_at);
PRAGMA foreign_keys = ON;

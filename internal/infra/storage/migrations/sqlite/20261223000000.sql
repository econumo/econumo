-- Embedded apps: an app's code and grant carry scope app and the approval they
-- were issued under; a code or grant without an approval is the redirect
-- flow's (mcp or read). Scope write is no longer minted. Rows minted between
-- 20261222000000 and this version are fenced first: app codes are deleted, and
-- write grants and tokens and the read ones of embeddable clients are revoked.
-- Every write grant, revoked ones included, becomes a dead read grant, so the
-- new CHECK holds for every row. A grant of any other scope (only a hand
-- edit makes one) is revoked with its tokens and becomes a dead mcp grant.
-- oauth_authorization_codes is rebuilt: its CHECK is a column constraint.
-- Foreign keys are off for the rebuild.
PRAGMA foreign_keys = OFF;
DELETE FROM oauth_authorization_codes WHERE approval_id IS NOT NULL;

UPDATE access_tokens SET revoked_at = strftime('%Y-%m-%d %H:%M:%S', 'now')
WHERE revoked_at IS NULL AND kind = 'oauth' AND (scope = 'write' OR (scope = 'read' AND grant_id IN (
    SELECT g.id FROM oauth_grants g JOIN oauth_clients c ON c.id = g.client_id WHERE c.app_origin IS NOT NULL)));
UPDATE oauth_grants SET revoked_at = strftime('%Y-%m-%d %H:%M:%S', 'now')
WHERE revoked_at IS NULL AND (scope = 'write' OR (scope = 'read' AND client_id IN (
    SELECT id FROM oauth_clients WHERE app_origin IS NOT NULL)));
UPDATE oauth_grants SET scope = 'read' WHERE scope = 'write';
UPDATE access_tokens SET revoked_at = strftime('%Y-%m-%d %H:%M:%S', 'now')
WHERE revoked_at IS NULL AND kind = 'oauth' AND grant_id IN (
    SELECT id FROM oauth_grants WHERE scope NOT IN ('mcp', 'read'));
UPDATE oauth_grants SET revoked_at = COALESCE(revoked_at, strftime('%Y-%m-%d %H:%M:%S', 'now')), scope = 'mcp'
WHERE scope NOT IN ('mcp', 'read');

ALTER TABLE oauth_grants ADD COLUMN approval_id TEXT DEFAULT NULL
    CHECK ((approval_id IS NULL AND scope IN ('mcp', 'read')) OR (approval_id IS NOT NULL AND scope = 'app'));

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
    , PRIMARY KEY (code_hash)
    , FOREIGN KEY (client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , CHECK ((approval_id IS NULL AND scope IN ('mcp', 'read')) OR (approval_id IS NOT NULL AND scope = 'app'))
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
PRAGMA foreign_keys = ON;

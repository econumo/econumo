-- Embedded apps: one permission list replaces access and notifications. An
-- install and an operator approval store two sets, each the names sorted and
-- space-joined: what the manifest asked for and what was granted. The consent
-- text changes, so every approval is reset to consent_required, every operator
-- approval is cleared, and the grants, tokens and codes of embeddable clients
-- are revoked, except the mcp ones: the embedded flow never minted mcp, and a
-- client given an app URL keeps its redirect-flow MCP connections. The stored
-- manifests are rewritten to the new field. Both tables
-- are rebuilt: SQLite cannot drop a column a CHECK names. Foreign keys are off
-- for the rebuild, so nothing cascades: the app notifications (deliveries
-- first) are deleted by hand.
PRAGMA foreign_keys = OFF;
DELETE FROM notification_deliveries WHERE notification_id IN (SELECT id FROM notifications WHERE kind = 'app');
DELETE FROM notifications WHERE kind = 'app';

CREATE TABLE oauth_app_installs_new
(
    user_id                  TEXT NOT NULL
    , client_id              TEXT NOT NULL
    , state                  TEXT NOT NULL
    , approved_origin        TEXT DEFAULT NULL
    , approval_id            TEXT DEFAULT NULL
    , approved_at            DATETIME DEFAULT NULL
    , launcher_text          TEXT DEFAULT '' NOT NULL
    , created_at             DATETIME NOT NULL
    , updated_at             DATETIME NOT NULL
    , notify_send            BOOLEAN DEFAULT '1' NOT NULL
    , notify_dot             BOOLEAN DEFAULT '1' NOT NULL
    , notify_send_since      DATETIME DEFAULT NULL
    -- An approval made from the operator's (app:preinstall). false on any other row.
    , approved_by_operator   BOOLEAN DEFAULT '0' NOT NULL
    -- What the approval asked (the manifest's list) and granted, sorted and space-joined.
    , requested_permissions  TEXT DEFAULT NULL
    , granted_permissions    TEXT DEFAULT NULL
    , PRIMARY KEY (user_id, client_id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    -- consent_required: on the launcher, but the user must approve again; an
    -- operator approval never applies to it (a revoked or reinstalled app).
    , CHECK (state IN ('approved', 'uninstalled', 'consent_required'))
    -- Both sides spelled out: a NULL inside IN () makes a CHECK unknown, which passes.
    , CHECK ((state = 'approved' AND approved_origin IS NOT NULL AND approved_origin <> ''
            AND requested_permissions IS NOT NULL AND requested_permissions <> ''
            AND granted_permissions IS NOT NULL AND granted_permissions <> ''
            AND approval_id IS NOT NULL AND approved_at IS NOT NULL)
        OR (state IN ('uninstalled', 'consent_required') AND approved_origin IS NULL
            AND requested_permissions IS NULL AND granted_permissions IS NULL
            AND approval_id IS NULL AND approved_at IS NULL AND launcher_text = ''
            AND approved_by_operator = false))
    , CHECK (length(launcher_text) <= 40)
    -- A notifying approval always bounds Send: NULL would deliver a backlog.
    , CHECK (state <> 'approved' OR granted_permissions NOT LIKE '%notifications%' OR notify_send_since IS NOT NULL)
);
INSERT INTO oauth_app_installs_new (user_id, client_id, state, launcher_text, created_at, updated_at, notify_send, notify_dot,
    notify_send_since)
SELECT user_id, client_id,
    CASE WHEN state = 'approved' THEN 'consent_required' ELSE state END,
    '', created_at,
    CASE WHEN state = 'approved' THEN strftime('%Y-%m-%d %H:%M:%S', 'now') ELSE updated_at END,
    CASE WHEN state = 'approved' THEN true ELSE notify_send END,
    CASE WHEN state = 'approved' THEN true ELSE notify_dot END,
    CASE WHEN state = 'approved' THEN NULL ELSE notify_send_since END
FROM oauth_app_installs;
DROP TABLE oauth_app_installs;
ALTER TABLE oauth_app_installs_new RENAME TO oauth_app_installs;
CREATE INDEX IDX_oauth_app_installs_client_state_user ON oauth_app_installs (client_id, state, user_id);

CREATE TABLE oauth_apps_new
(
    client_id    TEXT NOT NULL
    , name       TEXT NOT NULL
    , manifest   TEXT NOT NULL
    , logo_type  TEXT DEFAULT NULL
    , fetched_at DATETIME NOT NULL
    , checked_at DATETIME DEFAULT NULL
    , logo       BLOB DEFAULT NULL
    -- The operator's approval for every user (app:preinstall): the permissions
    -- the manifest asked for and those it grants.
    , preinstall_origin    TEXT DEFAULT NULL
    , preinstalled_at      DATETIME DEFAULT NULL
    -- The manifest's issuers, one per line (NULL: any server), so the request
    -- gate can judge an app's tokens without parsing the manifest.
    , issuers              TEXT DEFAULT NULL
    , preinstall_requested TEXT DEFAULT NULL
    , preinstall_granted   TEXT DEFAULT NULL
    , PRIMARY KEY (client_id)
    , FOREIGN KEY (client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , CHECK ((logo IS NULL AND logo_type IS NULL) OR (logo IS NOT NULL AND logo_type IS NOT NULL AND logo_type IN ('image/png', 'image/svg+xml')))
    , CHECK (issuers IS NULL OR issuers <> '')
    , CHECK ((preinstall_origin IS NULL AND preinstall_requested IS NULL AND preinstall_granted IS NULL AND preinstalled_at IS NULL)
        OR (preinstall_origin IS NOT NULL AND preinstall_origin <> ''
            AND preinstall_requested IS NOT NULL AND preinstall_requested <> ''
            AND preinstall_granted IS NOT NULL AND preinstall_granted <> '' AND preinstalled_at IS NOT NULL))
);
-- The stored copy is unmarshalled on read without validation: access write
-- becomes read write import, access read becomes read, notifications true adds
-- notifications, in the display order the server stores.
INSERT INTO oauth_apps_new (client_id, name, manifest, logo_type, fetched_at, checked_at, logo, issuers)
SELECT client_id, name,
    json_remove(json_set(manifest, '$.permissions', json(
        CASE WHEN json_extract(manifest, '$.access') = 'write' THEN
            CASE WHEN json_type(manifest, '$.notifications') = 'true' THEN '["read","write","import","notifications"]' ELSE '["read","write","import"]' END
        ELSE
            CASE WHEN json_type(manifest, '$.notifications') = 'true' THEN '["read","notifications"]' ELSE '["read"]' END
        END)), '$.access', '$.notifications'),
    logo_type, fetched_at, checked_at, logo, issuers
FROM oauth_apps;
DROP TABLE oauth_apps;
ALTER TABLE oauth_apps_new RENAME TO oauth_apps;

UPDATE access_tokens SET revoked_at = strftime('%Y-%m-%d %H:%M:%S', 'now')
WHERE revoked_at IS NULL AND grant_id IN (
    SELECT g.id FROM oauth_grants g JOIN oauth_clients c ON c.id = g.client_id
    WHERE c.app_origin IS NOT NULL AND g.scope <> 'mcp');
UPDATE oauth_grants SET revoked_at = strftime('%Y-%m-%d %H:%M:%S', 'now')
WHERE revoked_at IS NULL AND scope <> 'mcp' AND client_id IN (SELECT id FROM oauth_clients WHERE app_origin IS NOT NULL);
DELETE FROM oauth_authorization_codes WHERE scope <> 'mcp' AND client_id IN (SELECT id FROM oauth_clients WHERE app_origin IS NOT NULL);
PRAGMA foreign_keys = ON;

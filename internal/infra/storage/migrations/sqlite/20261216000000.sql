-- Embedded apps: an embeddable client has an app origin, and oauth_apps keeps
-- Econumo's copy of its manifest and logo; oauth_app_installs is a user's
-- approval of an app (or the mark that a global app was uninstalled, or must be
-- approved again); a code issued for an app names the approval.
-- An app origin belongs to a global client or to one with an owner: an
-- ownerless one would escape the per-owner unique index (NULLs never conflict).
ALTER TABLE oauth_clients ADD COLUMN app_origin TEXT DEFAULT NULL
    CHECK (app_origin IS NULL OR (app_origin <> '' AND (is_global = true OR owner_user_id IS NOT NULL)));
CREATE UNIQUE INDEX UNIQ_oauth_clients_owner_app_origin ON oauth_clients (owner_user_id, app_origin)
    WHERE app_origin IS NOT NULL AND is_global = false;
CREATE INDEX IDX_oauth_clients_app_origin ON oauth_clients (app_origin, is_global) WHERE app_origin IS NOT NULL;

CREATE TABLE oauth_apps
(
    client_id    TEXT NOT NULL
    , name       TEXT NOT NULL
    , manifest   TEXT NOT NULL
    , logo_type  TEXT DEFAULT NULL
    , fetched_at DATETIME NOT NULL
    , checked_at DATETIME DEFAULT NULL
    , logo       BLOB DEFAULT NULL
    -- The operator's approval for every user (app:preinstall): the permissions
    -- it covers, and whether it grants the notifications the manifest asks for.
    , preinstall_origin                   TEXT DEFAULT NULL
    , preinstall_access                   TEXT DEFAULT NULL
    , preinstall_notifications_requested  BOOLEAN DEFAULT '0' NOT NULL
    , preinstall_notifications_granted    BOOLEAN DEFAULT '0' NOT NULL
    , preinstalled_at                     DATETIME DEFAULT NULL
    -- The manifest's issuers, one per line (NULL: any server), so the request
    -- gate can judge an app's tokens without parsing the manifest.
    , issuers                             TEXT DEFAULT NULL
    , PRIMARY KEY (client_id)
    , FOREIGN KEY (client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , CHECK ((logo IS NULL AND logo_type IS NULL) OR (logo IS NOT NULL AND logo_type IS NOT NULL AND logo_type IN ('image/png', 'image/svg+xml')))
    , CHECK (issuers IS NULL OR issuers <> '')
    , CHECK ((preinstall_origin IS NULL AND preinstall_access IS NULL AND preinstalled_at IS NULL
            AND preinstall_notifications_requested = false AND preinstall_notifications_granted = false)
        OR (preinstall_origin IS NOT NULL AND preinstall_origin <> '' AND preinstall_access IS NOT NULL
            AND preinstall_access IN ('read', 'write') AND preinstalled_at IS NOT NULL
            AND (preinstall_notifications_granted = false OR preinstall_notifications_requested = true)))
);

-- A code with an approval is an app's silent sign-in (its approved access); one
-- without is the redirect flow's (mcp or read). A column CHECK: SQLite cannot add
-- a table constraint without a rebuild.
ALTER TABLE oauth_authorization_codes ADD COLUMN approval_id TEXT DEFAULT NULL
    CHECK ((approval_id IS NULL AND scope IN ('mcp', 'read')) OR (approval_id IS NOT NULL AND scope IN ('read', 'write')));

CREATE TABLE oauth_app_installs
(
    user_id                  TEXT NOT NULL
    , client_id              TEXT NOT NULL
    , state                  TEXT NOT NULL
    , approved_origin        TEXT DEFAULT NULL
    , approved_access        TEXT DEFAULT NULL
    , approved_notifications BOOLEAN DEFAULT '0' NOT NULL
    , approval_id            TEXT DEFAULT NULL
    , approved_at            DATETIME DEFAULT NULL
    , launcher_text          TEXT DEFAULT '' NOT NULL
    , created_at             DATETIME NOT NULL
    , updated_at             DATETIME NOT NULL
    , notify_send            BOOLEAN DEFAULT '1' NOT NULL
    , notify_dot             BOOLEAN DEFAULT '1' NOT NULL
    , notify_send_since      DATETIME DEFAULT NULL
    -- An approval made from the operator's (app:preinstall): it covers the
    -- manifest while origin, access and the notifications it asked for match,
    -- whether or not notifications were granted. false on any other row.
    , approved_by_operator             BOOLEAN DEFAULT '0' NOT NULL
    , operator_notifications_requested BOOLEAN DEFAULT '0' NOT NULL
    , PRIMARY KEY (user_id, client_id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    -- consent_required: on the launcher, but the user must approve again; an
    -- operator approval never applies to it (a revoked or reinstalled app).
    , CHECK (state IN ('approved', 'uninstalled', 'consent_required'))
    -- Both sides spelled out: a NULL inside IN () makes a CHECK unknown, which passes.
    , CHECK ((state = 'approved' AND approved_origin IS NOT NULL AND approved_origin <> ''
            AND approved_access IS NOT NULL AND approved_access IN ('read', 'write')
            AND approval_id IS NOT NULL AND approved_at IS NOT NULL
            AND ((approved_by_operator = false AND operator_notifications_requested = false)
                OR (approved_by_operator = true AND (approved_notifications = false OR operator_notifications_requested = true))))
        OR (state IN ('uninstalled', 'consent_required') AND approved_origin IS NULL AND approved_access IS NULL
            AND approved_notifications = false AND approval_id IS NULL AND approved_at IS NULL AND launcher_text = ''
            AND approved_by_operator = false AND operator_notifications_requested = false))
    , CHECK (length(launcher_text) <= 40)
    -- A notifying approval always bounds Send: NULL would deliver a backlog.
    , CHECK (state <> 'approved' OR approved_notifications = false OR notify_send_since IS NOT NULL)
);
CREATE INDEX IDX_oauth_app_installs_client_state_user ON oauth_app_installs (client_id, state, user_id);

-- An app's invalidation reads and revokes its grants and deletes its codes by
-- client (and user); a user's reclaim deletes their codes.
CREATE INDEX IDX_oauth_grants_client ON oauth_grants (client_id, revoked_at, created_at, id);
CREATE INDEX IDX_oauth_codes_client_user ON oauth_authorization_codes (client_id, user_id);
CREATE INDEX IDX_oauth_codes_user_id ON oauth_authorization_codes (user_id);

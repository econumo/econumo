-- Embedded apps: an embeddable client has an app origin, and oauth_apps keeps
-- Econumo's copy of its manifest and logo; oauth_app_installs is a user's
-- approval of an app (or the mark that a global app was uninstalled); a code
-- issued for an app names the approval.
-- An app origin belongs to a global client or to one with an owner: an
-- ownerless one would escape the per-owner unique index (NULLs never conflict).
ALTER TABLE oauth_clients ADD COLUMN app_origin TEXT DEFAULT NULL
    CHECK (app_origin IS NULL OR (app_origin <> '' AND (is_global = true OR owner_user_id IS NOT NULL)));
CREATE UNIQUE INDEX UNIQ_oauth_clients_owner_app_origin ON oauth_clients (owner_user_id, app_origin)
    WHERE app_origin IS NOT NULL AND is_global = false;

CREATE TABLE oauth_apps
(
    client_id    TEXT NOT NULL
    , name       TEXT NOT NULL
    , manifest   TEXT NOT NULL
    , logo_type  TEXT DEFAULT NULL
    , fetched_at DATETIME NOT NULL
    , checked_at DATETIME DEFAULT NULL
    , logo       BLOB DEFAULT NULL
    , PRIMARY KEY (client_id)
    , FOREIGN KEY (client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , CHECK ((logo IS NULL AND logo_type IS NULL) OR (logo IS NOT NULL AND logo_type IS NOT NULL AND logo_type IN ('image/png', 'image/svg+xml')))
);

ALTER TABLE oauth_authorization_codes ADD COLUMN approval_id TEXT DEFAULT NULL;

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
    , PRIMARY KEY (user_id, client_id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , CHECK (state IN ('approved', 'uninstalled'))
    , CHECK (state <> 'approved' OR (approved_origin IS NOT NULL AND approved_access IN ('read', 'write') AND approval_id IS NOT NULL))
);
CREATE INDEX IDX_oauth_app_installs_client_id ON oauth_app_installs (client_id);

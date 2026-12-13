-- Embedded apps: an embeddable client keeps Econumo's copy of its manifest and
-- logo; oauth_app_installs is a user's approval of an app (or the mark that a
-- global app was uninstalled); a code issued for an app names the approval.
ALTER TABLE oauth_clients ADD COLUMN app_origin TEXT DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_manifest TEXT DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_logo BLOB DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_logo_type TEXT DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_manifest_fetched_at DATETIME DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_manifest_checked_at DATETIME DEFAULT NULL;
CREATE UNIQUE INDEX UNIQ_oauth_clients_owner_app_origin ON oauth_clients (owner_user_id, app_origin)
    WHERE app_origin IS NOT NULL AND is_global = false;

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
    , notify_send            BOOLEAN DEFAULT '1' NOT NULL
    , notify_dot             BOOLEAN DEFAULT '1' NOT NULL
    , notify_send_since      DATETIME DEFAULT NULL
    , created_at             DATETIME NOT NULL
    , updated_at             DATETIME NOT NULL
    , PRIMARY KEY (user_id, client_id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , CHECK (state IN ('approved', 'uninstalled'))
    , CHECK (state <> 'approved' OR (approved_origin IS NOT NULL AND approved_access IN ('read', 'write') AND approval_id IS NOT NULL))
);
CREATE INDEX IDX_oauth_app_installs_client_id ON oauth_app_installs (client_id);

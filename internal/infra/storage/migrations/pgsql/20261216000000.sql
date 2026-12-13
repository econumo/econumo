-- Embedded apps: an embeddable client keeps Econumo's copy of its manifest and
-- logo; oauth_app_installs is a user's approval of an app (or the mark that a
-- global app was uninstalled); a code issued for an app names the approval.
-- The ALTERs take ACCESS EXCLUSIVE on oauth_clients, oauth_authorization_codes
-- and users_options, and the foreign keys take SHARE ROW EXCLUSIVE on users and
-- oauth_clients. A session already holding one of them must fail this migration
-- fast (it is retried at the next boot) instead of queueing every other reader
-- and writer behind the waiting lock.
SET LOCAL lock_timeout = '5s';
ALTER TABLE oauth_clients ADD COLUMN app_origin TEXT DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_manifest TEXT DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_logo BYTEA DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_logo_type TEXT DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_manifest_fetched_at TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL;
ALTER TABLE oauth_clients ADD COLUMN app_manifest_checked_at TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL;
CREATE UNIQUE INDEX UNIQ_oauth_clients_owner_app_origin ON oauth_clients (owner_user_id, app_origin)
    WHERE app_origin IS NOT NULL AND is_global = false;

ALTER TABLE oauth_authorization_codes ADD COLUMN approval_id UUID DEFAULT NULL;

CREATE TABLE oauth_app_installs
(
    user_id                  UUID NOT NULL
    , client_id              UUID NOT NULL
    , state                  TEXT NOT NULL
    , approved_origin        TEXT DEFAULT NULL
    , approved_access        TEXT DEFAULT NULL
    , approved_notifications BOOLEAN NOT NULL DEFAULT false
    , approval_id            UUID DEFAULT NULL
    , approved_at            TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL
    , launcher_text          TEXT DEFAULT '' NOT NULL
    , notify_send            BOOLEAN NOT NULL DEFAULT true
    , notify_dot             BOOLEAN NOT NULL DEFAULT true
    , notify_send_since      TIMESTAMP(0) WITHOUT TIME ZONE DEFAULT NULL
    , created_at             TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , updated_at             TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (user_id, client_id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (client_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , CHECK (state IN ('approved', 'uninstalled'))
    , CHECK (state <> 'approved' OR (approved_origin IS NOT NULL AND approved_access IN ('read', 'write') AND approval_id IS NOT NULL))
);
CREATE INDEX IDX_oauth_app_installs_client_id ON oauth_app_installs (client_id);

-- apps_order holds up to 50 client ids; VARCHAR(256) fits six.
ALTER TABLE users_options ALTER COLUMN value TYPE TEXT;

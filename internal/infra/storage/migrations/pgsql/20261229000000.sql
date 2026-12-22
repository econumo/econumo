-- App data deletion: a request for an app's server to delete a user's data,
-- stored in the event's transaction and retried until the app confirms it or
-- it is given up. No foreign keys: the row outlives the user's wipe and the
-- deletion of a user app's client.
CREATE TABLE oauth_app_data_deletions
(
    id                UUID NOT NULL
    , client_id       UUID NOT NULL
    , user_id         UUID NOT NULL
    , issuer          TEXT NOT NULL
    , origin          TEXT NOT NULL
    , url             TEXT NOT NULL
    , reason          TEXT NOT NULL
    -- hex SHA-256 of the live attempt's token, '' between attempts: the lease.
    , token_hash      TEXT DEFAULT '' NOT NULL
    , confirmed       BOOLEAN NOT NULL DEFAULT false
    , attempts        BIGINT NOT NULL DEFAULT 0
    , next_attempt_at TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , claimed_until   TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , created_at      TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (id)
    , CHECK (reason IN ('uninstalled', 'user_deleted'))
);
CREATE INDEX IDX_oauth_app_data_deletions_next_attempt ON oauth_app_data_deletions (next_attempt_at);
CREATE INDEX IDX_oauth_app_data_deletions_user_origin ON oauth_app_data_deletions (user_id, origin);
CREATE UNIQUE INDEX UNIQ_oauth_app_data_deletions_token_hash ON oauth_app_data_deletions (token_hash) WHERE token_hash <> '';

-- The origin an app learned the user at: set by the code exchange of an app
-- grant, never cleared. Backfilled for installs whose user the app has
-- already signed in (an app grant exists, revoked or not): an approved one
-- with its approved origin, for an official app only by a grant of the
-- current approval (a move revokes the grants of the old origin and resets
-- the approval); a user app's install that lost its approval
-- (consent_required keeps no origin) with the client's app origin, which a
-- user app never changes. An official app's move is what resets its installs
-- to consent_required, so its current origin may never have met the user.
ALTER TABLE oauth_app_installs ADD COLUMN connected_origin TEXT DEFAULT NULL;
UPDATE oauth_app_installs SET connected_origin = approved_origin
WHERE state = 'approved' AND EXISTS (
    SELECT 1 FROM oauth_grants g JOIN oauth_clients c ON c.id = g.client_id
    WHERE g.user_id = oauth_app_installs.user_id AND g.client_id = oauth_app_installs.client_id AND g.approval_id IS NOT NULL
      AND (NOT c.is_global OR g.approval_id = oauth_app_installs.approval_id));
UPDATE oauth_app_installs SET connected_origin = (
    SELECT c.app_origin FROM oauth_clients c WHERE c.id = oauth_app_installs.client_id)
WHERE state = 'consent_required' AND EXISTS (
    SELECT 1 FROM oauth_clients c
    WHERE c.id = oauth_app_installs.client_id AND NOT c.is_global AND c.owner_user_id IS NOT NULL)
  AND EXISTS (
    SELECT 1 FROM oauth_grants g
    WHERE g.user_id = oauth_app_installs.user_id AND g.client_id = oauth_app_installs.client_id AND g.approval_id IS NOT NULL);

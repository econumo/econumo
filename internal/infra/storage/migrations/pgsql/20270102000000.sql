-- One order for apps and accounts: where each app stands in the user's folder
-- list. sort_key shares one key space per user with accounts_options.sort_key.
-- A row outlives the uninstall of an official app, so a reinstall puts the app
-- back where it was.
-- The ALTER takes ACCESS EXCLUSIVE on folders and the foreign keys take SHARE
-- ROW EXCLUSIVE on users, oauth_clients and folders. A session already holding
-- one of them must fail this migration fast (it is retried at the next boot)
-- instead of queueing every other reader and writer behind the waiting lock.
SET LOCAL lock_timeout = '5s';
CREATE TABLE app_placements
(
    user_id      UUID NOT NULL
    , app_id     UUID NOT NULL
    , folder_id  UUID DEFAULT NULL
    , sort_key   TEXT COLLATE "C" NOT NULL DEFAULT ''
    , created_at TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , updated_at TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (user_id, app_id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (app_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , FOREIGN KEY (folder_id) REFERENCES folders (id) ON DELETE SET NULL
);
CREATE INDEX IDX_app_placements_folder ON app_placements (folder_id);
-- Serves the cascade from oauth_clients: the primary key leads with the user.
CREATE INDEX IDX_app_placements_app ON app_placements (app_id);

-- The folder newly installed apps go to, at most one per user.
ALTER TABLE folders ADD COLUMN is_apps BOOLEAN NOT NULL DEFAULT false;
CREATE UNIQUE INDEX uniq_folders_user_apps ON folders (user_id) WHERE is_apps;

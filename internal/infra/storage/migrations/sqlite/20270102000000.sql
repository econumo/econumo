-- One order for apps and accounts: where each app stands in the user's folder
-- list. sort_key shares one key space per user with accounts_options.sort_key.
-- A row outlives the uninstall of an official app, so a reinstall puts the app
-- back where it was.
CREATE TABLE app_placements
(
    user_id      TEXT NOT NULL
    , app_id     TEXT NOT NULL
    , folder_id  TEXT DEFAULT NULL
    , sort_key   TEXT DEFAULT '' NOT NULL
    , created_at DATETIME NOT NULL
    , updated_at DATETIME NOT NULL
    , PRIMARY KEY (user_id, app_id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (app_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , FOREIGN KEY (folder_id) REFERENCES folders (id) ON DELETE SET NULL
);
CREATE INDEX IDX_app_placements_folder ON app_placements (folder_id);
-- Serves the cascade from oauth_clients: the primary key leads with the user.
CREATE INDEX IDX_app_placements_app ON app_placements (app_id);

-- The folder newly installed apps go to, at most one per user.
ALTER TABLE folders ADD COLUMN is_apps BOOLEAN DEFAULT '0' NOT NULL;
CREATE UNIQUE INDEX uniq_folders_user_apps ON folders (user_id) WHERE is_apps = 1;

-- One order for apps and accounts: where an app stands that its user put into a
-- folder. An app without a row is listed after the folders. sort_key shares one
-- key space per user with accounts_options.sort_key.
-- A row outlives the uninstall of an official app, so a reinstall puts the app
-- back where it was.
CREATE TABLE app_placements
(
    user_id      TEXT NOT NULL
    , app_id     TEXT NOT NULL
    , folder_id  TEXT NOT NULL
    , sort_key   TEXT DEFAULT '' NOT NULL
    , created_at DATETIME NOT NULL
    , updated_at DATETIME NOT NULL
    , PRIMARY KEY (user_id, app_id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (app_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , FOREIGN KEY (folder_id) REFERENCES folders (id) ON DELETE CASCADE
);
CREATE INDEX IDX_app_placements_folder ON app_placements (folder_id);
-- Serves the cascade from oauth_clients: the primary key leads with the user.
CREATE INDEX IDX_app_placements_app ON app_placements (app_id);

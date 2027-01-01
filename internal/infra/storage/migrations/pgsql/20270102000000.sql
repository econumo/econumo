-- One order for apps and accounts: where an app stands that its user put into a
-- folder. An app without a row is listed after the folders. sort_key shares one
-- key space per user with accounts_options.sort_key.
-- A row outlives the uninstall of an official app, so a reinstall puts the app
-- back where it was.
-- The foreign keys take SHARE ROW EXCLUSIVE on users, oauth_clients and folders.
-- A session already writing to one of them must fail this migration fast (it is
-- retried at the next boot) instead of queueing every other writer behind the
-- waiting lock.
SET LOCAL lock_timeout = '5s';
CREATE TABLE app_placements
(
    user_id      UUID NOT NULL
    , app_id     UUID NOT NULL
    , folder_id  UUID NOT NULL
    , sort_key   TEXT COLLATE "C" NOT NULL DEFAULT ''
    , created_at TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , updated_at TIMESTAMP(0) WITHOUT TIME ZONE NOT NULL
    , PRIMARY KEY (user_id, app_id)
    , FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE
    , FOREIGN KEY (app_id) REFERENCES oauth_clients (id) ON DELETE CASCADE
    , FOREIGN KEY (folder_id) REFERENCES folders (id) ON DELETE CASCADE
);
CREATE INDEX IDX_app_placements_folder ON app_placements (folder_id);
-- Serves the cascade from oauth_clients: the primary key leads with the user.
CREATE INDEX IDX_app_placements_app ON app_placements (app_id);

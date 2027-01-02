-- How long the app's sync button leaves a source alone after its last sync.
ALTER TABLE import_sources ADD COLUMN sync_interval_hours INTEGER NOT NULL DEFAULT 24;

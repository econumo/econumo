-- A desktop sign-in returns to the app's 127.0.0.1 listener: its port and the
-- attempt's nonce ride on the state row. Zero/empty for every other client.
ALTER TABLE oauth_states ADD COLUMN return_port INTEGER NOT NULL DEFAULT 0;
ALTER TABLE oauth_states ADD COLUMN return_nonce TEXT NOT NULL DEFAULT '';

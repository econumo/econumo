-- Account kinds: every account starts as 'none' with no below-zero limit. The
-- int type column is retired and kept at 0 for the frozen wire field.
ALTER TABLE accounts ADD COLUMN kind TEXT NOT NULL DEFAULT 'none';
ALTER TABLE accounts ADD COLUMN negative_limit NUMERIC(19, 8) DEFAULT NULL;
UPDATE accounts SET type = 0;

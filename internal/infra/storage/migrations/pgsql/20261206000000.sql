-- VARCHAR(255) refused a longer note with a 500 on PostgreSQL only; SQLite never
-- enforced the length, so TEXT makes both engines accept the same notes.
ALTER TABLE transactions ALTER COLUMN description TYPE TEXT;
ALTER TABLE recurring_transactions ALTER COLUMN description TYPE TEXT;

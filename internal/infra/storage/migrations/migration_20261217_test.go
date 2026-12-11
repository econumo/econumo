package migrations_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"
)

var appActivityIndexes = []string{
	"idx_app_activity_occurred",
	"idx_app_activity_user_client",
	"idx_app_activity_user_id",
	"idx_app_activity_user_occurred",
	"uniq_app_activity_fold_key",
}

func TestMigration20261217_AppActivityTable(t *testing.T) {
	db := runUpTo(t, "app_activity_schema", "20261217000000")
	runAll(t, db)
	got := indexNames(t, db, `SELECT lower(name) FROM sqlite_master WHERE type = 'index' AND tbl_name = 'app_activity' AND sql IS NOT NULL ORDER BY 1`)
	if !slices.Equal(got, appActivityIndexes) {
		t.Fatalf("indexes = %v, want %v", got, appActivityIndexes)
	}
	checkAppActivityConstraints(t, db, func(q string) string { return q })
}

func indexNames(t *testing.T, db *sql.DB, q string) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func checkAppActivityConstraints(t *testing.T, db *sql.DB, rebind func(string) string) {
	t.Helper()
	ctx := context.Background()
	const (
		ts   = "'2026-12-09 10:00:00'"
		user = "00000000-0000-4000-8000-000000000001"
	)
	if _, err := db.ExecContext(ctx, rebind(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
		VALUES (?, ?, 'u@x.test', 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`), user, user); err != nil {
		t.Fatal(err)
	}
	insertFrom := func(id, source, kind, outcome string, count int) error {
		_, err := db.ExecContext(ctx, rebind(`INSERT INTO app_activity (id, user_id, client_id, grant_id, app_name, source, subject, verb, kind, outcome, count, occurred_at)
			VALUES (?, ?, '00000000-0000-4000-8000-000000000002', '00000000-0000-4000-8000-000000000003', 'Notes', ?, 'transaction', 'added', ?, ?, ?, `+ts+`)`),
			id, user, source, kind, outcome, count)
		return err
	}
	insert := func(id, kind, outcome string, count int) error { return insertFrom(id, "app", kind, outcome, count) }
	if err := insert("00000000-0000-4000-8000-000000000010", "write", "ok", 1); err != nil {
		t.Fatalf("a valid row: %v", err)
	}
	if err := insert("00000000-0000-4000-8000-000000000011", "x", "ok", 1); err == nil {
		t.Fatal("kind 'x' passed the CHECK")
	}
	if err := insert("00000000-0000-4000-8000-000000000012", "read", "maybe", 1); err == nil {
		t.Fatal("outcome 'maybe' passed the CHECK")
	}
	if err := insert("00000000-0000-4000-8000-000000000013", "read", "ok", 0); err == nil {
		t.Fatal("count 0 passed the CHECK")
	}
	if err := insertFrom("00000000-0000-4000-8000-000000000014", "token", "read", "ok", 1); err != nil {
		t.Fatalf("a token row: %v", err)
	}
	if err := insertFrom("00000000-0000-4000-8000-000000000015", "user", "read", "ok", 1); err == nil {
		t.Fatal("source 'user' passed the CHECK")
	}
}

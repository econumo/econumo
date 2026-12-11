package migrations_test

import (
	"reflect"
	"testing"

	"github.com/econumo/econumo/internal/test/dbtest"
)

// The app migrations were renumbered above the daily reminder's: a database
// at the reminder's version upgrades to the schema of a fresh install.
func TestMigrationsFromReminderVersionEqualFresh(t *testing.T) {
	upgraded := dbtest.NewSQLiteAt(t, "20261215000000")
	upgraded.MigrateAll(t)
	got, want := sqliteSchema(t, upgraded), sqliteSchema(t, dbtest.NewSQLite(t))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("upgraded schema:\n%v\nfresh:\n%v", got, want)
	}
}

func sqliteSchema(t *testing.T, db *dbtest.DB) []string {
	t.Helper()
	rows, err := db.Raw.Query(`SELECT type || ' ' || name || ': ' || COALESCE(sql, '') FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' ORDER BY type, name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

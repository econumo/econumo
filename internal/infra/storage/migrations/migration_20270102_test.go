package migrations_test

import (
	"context"
	"database/sql"
	"slices"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
)

const (
	apUser    = "00000000-0000-4000-8000-0000000006a1"
	apVisible = "00000000-0000-4000-8000-0000000006f1"
	apHidden  = "00000000-0000-4000-8000-0000000006f2"
	apApp     = "00000000-0000-4000-8000-0000000006b1"
)

func TestMigration20270102_LeavesTheFolders(t *testing.T) {
	db, err := sqlite.New().Open(context.Background(), "file:app_placements?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var all []migrate.Migration
	for _, f := range migrations.SQLite() {
		all = append(all, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
	}
	checkAppPlacementsUpgrade(t, db, func(q string) string { return q }, all)
}

// checkAppPlacementsUpgrade upgrades a database that holds an installed app and a
// saved launcher order. It is shared with the PostgreSQL twin (enginecompare tag).
func checkAppPlacementsUpgrade(t *testing.T, db *sql.DB, rebind func(string) string, all []migrate.Migration) {
	t.Helper()
	ctx := context.Background()
	i := slices.IndexFunc(all, func(m migrate.Migration) bool { return m.Version == "20270102000000" })
	if i < 0 {
		t.Fatal("no migration 20270102000000")
	}
	if err := migrate.Run(ctx, db, all[:i], migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, rebind(q), args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	const ts = "'2026-12-01 10:00:00'"
	exec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
		VALUES (?, ?, 'ap@x.test', 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, apUser, apUser)
	exec(`INSERT INTO folders (id, user_id, name, sort_key, is_visible, created_at, updated_at) VALUES
		(?, ?, 'Main', 'a0', TRUE, `+ts+`, `+ts+`), (?, ?, 'Old', 'a1', FALSE, `+ts+`, `+ts+`)`, apVisible, apUser, apHidden, apUser)
	exec(`INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global, app_origin)
		VALUES (?, 'C', '["https://c.test/cb"]', NULL, `+ts+`, NULL, NULL, TRUE, 'https://c.test')`, apApp)
	exec(`INSERT INTO oauth_app_installs (user_id, client_id, state, launcher_text, created_at, updated_at)
		VALUES (?, ?, 'consent_required', '', `+ts+`, `+ts+`)`, apUser, apApp)
	exec(`INSERT INTO users_options (id, user_id, name, value, created_at, updated_at)
		VALUES ('00000000-0000-4000-8000-0000000006d1', ?, 'apps_order', ?, `+ts+`, `+ts+`)`, apUser, apApp)
	folders := func() []string {
		t.Helper()
		return idsInKeyOrder(t, db, rebind(`SELECT name || ' ' || sort_key || ' ' || CASE WHEN is_visible THEN 'shown' ELSE 'hidden' END
			FROM folders WHERE user_id = ? ORDER BY sort_key`), apUser)
	}
	before := folders()

	if err := migrate.Run(ctx, db, all, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if got := folders(); !slices.Equal(got, before) {
		t.Errorf("folders %v, want %v", got, before)
	}
	var placed int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM app_placements`).Scan(&placed); err != nil || placed != 0 {
		t.Errorf("%d placements %v, want none", placed, err)
	}
	if got := idsInKeyOrder(t, db, rebind(`SELECT value FROM users_options WHERE user_id = ? AND name = 'apps_order'`), apUser); !slices.Equal(got, []string{apApp}) {
		t.Errorf("saved order %v", got)
	}
}

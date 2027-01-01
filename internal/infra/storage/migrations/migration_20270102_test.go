package migrations_test

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"testing"

	"github.com/econumo/econumo/internal/cli"
	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
)

const (
	paUserA      = "00000000-0000-4000-8000-0000000006a1"
	paUserB      = "00000000-0000-4000-8000-0000000006a2"
	paFolder     = "00000000-0000-4000-8000-0000000006f1"
	paPreinstall = "00000000-0000-4000-8000-0000000006b1"
	paOfficial   = "00000000-0000-4000-8000-0000000006b2"
	paByAddress  = "00000000-0000-4000-8000-0000000006b3"
)

// placeAppsUpgrades are the two databases migration:place-apps meets: one from
// before official apps were opt-in, whose installs the older command step
// writes in the same boot, and one that already holds its install rows.
var placeAppsUpgrades = map[string]struct {
	before string // the first version the database has not seen
	seed   func(exec func(q string, args ...any))
}{
	"before_opt_in": {before: "20261227000000", seed: func(exec func(q string, args ...any)) {
		exec(`UPDATE oauth_apps SET preinstall_origin = 'https://p.test', preinstall_requested = 'read', preinstall_granted = 'read',
			preinstalled_at = '2026-12-10 00:00:00' WHERE client_id = ?`, paPreinstall)
	}},
	"before_placements": {before: "20270102000000", seed: func(exec func(q string, args ...any)) {
		for _, user := range []string{paUserA, paUserB} {
			for _, app := range []string{paPreinstall, paOfficial} {
				exec(`INSERT INTO oauth_app_installs (user_id, client_id, state, launcher_text, created_at, updated_at)
					VALUES (?, ?, 'consent_required', '', '2026-12-28 00:00:00', '2026-12-28 00:00:00')`, user, app)
			}
		}
	}},
}

func TestMigration20270102_PlacesInstalledApps(t *testing.T) {
	for name, up := range placeAppsUpgrades {
		t.Run(name, func(t *testing.T) {
			db, err := sqlite.New().Open(context.Background(), "file:place_apps_"+name+"?mode=memory&cache=shared")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			var all []migrate.Migration
			for _, f := range migrations.SQLite() {
				all = append(all, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
			}
			checkPlaceApps(t, db, sqlite.Name, func(q string) string { return q }, all, up.before, up.seed)
		})
	}
}

// checkPlaceApps is shared with the PostgreSQL twin (enginecompare tag).
func checkPlaceApps(t *testing.T, db *sql.DB, driver string, rebind func(string) string, all []migrate.Migration, before string, seed func(exec func(q string, args ...any))) {
	t.Helper()
	ctx := context.Background()
	i := slices.IndexFunc(all, func(m migrate.Migration) bool { return m.Version >= before })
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
	for i, u := range []string{paUserA, paUserB} {
		exec(`INSERT INTO users (id, identifier, email, name, avatar, password, salt, algorithm, created_at, updated_at, is_active)
			VALUES (?, ?, ?, 'U', 'face:sky', 'x', 's', 'argon2id', `+ts+`, `+ts+`, TRUE)`, u, u, fmt.Sprintf("pa-%d@x.test", i))
	}
	exec(`INSERT INTO folders (id, user_id, name, sort_key, is_visible, created_at, updated_at) VALUES (?, ?, 'Main', 'a0', TRUE, `+ts+`, `+ts+`)`, paFolder, paUserA)
	// Created in the order official, by address, preinstalled.
	for _, c := range []struct {
		id, created, origin string
		owner               any
	}{
		{paPreinstall, "2026-12-03 00:00:00", "https://p.test", nil},
		{paOfficial, "2026-12-01 00:00:00", "https://o.test", nil},
		{paByAddress, "2026-12-02 00:00:00", "https://a.test", paUserA},
	} {
		exec(`INSERT INTO oauth_clients (id, name, redirect_uris, secret_hash, created_at, last_used_at, owner_user_id, is_global, app_origin)
			VALUES (?, 'C', '["https://c.test/cb"]', NULL, ?, NULL, ?, ?, ?)`, c.id, c.created, c.owner, c.owner == nil, c.origin)
		exec(`INSERT INTO oauth_apps (client_id, name, manifest, fetched_at)
			VALUES (?, 'C', '{"version":1,"name":"C","permissions":["read"],"page":"/"}', `+ts+`)`, c.id)
	}
	exec(`INSERT INTO users_options (id, user_id, name, value, created_at, updated_at)
		VALUES ('00000000-0000-4000-8000-0000000006d1', ?, 'apps_order', ?, `+ts+`, `+ts+`)`, paUserA, paPreinstall+","+paByAddress)
	seed(exec)

	runner := cli.MigrationCommandRunner(config.Config{DatabaseDriver: driver, CurrencyBase: "USD", AppsDisabled: true}, db)
	if err := migrate.Run(ctx, db, all, migrate.WithCommandRunner(runner)); err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	check := func(when string) {
		t.Helper()
		for user, want := range map[string][]string{
			paUserA: {paPreinstall, paByAddress, paOfficial},
			// The saved order is another user's: creation decides.
			paUserB: {paOfficial, paPreinstall},
		} {
			got := idsInKeyOrder(t, db, rebind(`SELECT p.app_id FROM app_placements p JOIN folders f ON f.id = p.folder_id
				WHERE p.user_id = ? AND f.user_id = p.user_id AND f.name = 'Apps' AND f.is_apps = TRUE ORDER BY p.sort_key`), user)
			if !slices.Equal(got, want) {
				t.Errorf("%s: apps of %s %v, want %v", when, user, got, want)
			}
		}
		if got, want := idsInKeyOrder(t, db, rebind(`SELECT name FROM folders WHERE user_id = ? ORDER BY sort_key`), paUserA), []string{"Main", "Apps"}; !slices.Equal(got, want) {
			t.Errorf("%s: folders %v, want %v", when, got, want)
		}
	}
	check("after the upgrade")
	if err := runner(ctx, "migration:place-apps"); err != nil {
		t.Fatal(err)
	}
	check("after a second run")
}

//go:build enginecompare

package migrations_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/pgsql"
)

// The PostgreSQL twin of TestMigration20270102_PlacesInstalledApps.
func TestMigration20270102Pgsql_PlacesInstalledApps(t *testing.T) {
	url := os.Getenv("DATABASE_TEST_PGSQL_URL")
	if url == "" {
		t.Skip("DATABASE_TEST_PGSQL_URL not set")
	}
	for name, up := range placeAppsUpgrades {
		t.Run(name, func(t *testing.T) { upgradePgsqlPlacingApps(t, url, up.before, up.seed) })
	}
}

func upgradePgsqlPlacingApps(t *testing.T, url, before string, seed func(exec func(q string, args ...any))) {
	t.Helper()
	db, err := pgsql.OpenDB(url)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	const schema = "test_migration_20270102"
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %[1]s CASCADE; CREATE SCHEMA %[1]s; SET search_path TO %[1]s`, schema)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
		_ = db.Close()
	})
	var all []migrate.Migration
	for _, f := range migrations.Pgsql() {
		all = append(all, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
	}
	rebind := func(q string) string {
		var b strings.Builder
		n := 0
		for _, r := range q {
			if r == '?' {
				n++
				fmt.Fprintf(&b, "$%d", n)
				continue
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	checkPlaceApps(t, db, "postgresql", rebind, all, before, seed)
}

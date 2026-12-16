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

// The PostgreSQL twin of TestMigration20261224_WithdrawsNotificationsWithBothSwitchesOff.
func TestMigration20261224Pgsql_WithdrawsNotificationsWithBothSwitchesOff(t *testing.T) {
	url := os.Getenv("DATABASE_TEST_PGSQL_URL")
	if url == "" {
		t.Skip("DATABASE_TEST_PGSQL_URL not set")
	}
	db, err := pgsql.OpenDB(url)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	ctx := context.Background()
	const schema = "test_migration_20261224"
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %[1]s CASCADE; CREATE SCHEMA %[1]s; SET search_path TO %[1]s`, schema)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
		_ = db.Close()
	})
	run := func(through string) {
		t.Helper()
		var ms []migrate.Migration
		for _, f := range migrations.Pgsql() {
			if f.Version <= through {
				ms = append(ms, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
			}
		}
		if err := migrate.Run(ctx, db, ms, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
			t.Fatalf("migrations through %q: %v", through, err)
		}
	}
	run("20261223999999")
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
	checkNotifyBothOff(t, db, rebind, func() { run(notifyBothOffVersion) })
}

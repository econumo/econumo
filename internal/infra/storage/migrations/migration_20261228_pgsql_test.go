//go:build enginecompare

package migrations_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/pgsql"
)

func openPgsqlBeforeSeed(t *testing.T, schema string) (*sql.DB, func(through string)) {
	t.Helper()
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
	run("20261227999999")
	return db, run
}

func pgsqlRebind(q string) string {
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

// The PostgreSQL twin of TestMigration20261228_FreshDatabase.
func TestMigration20261228Pgsql_FreshDatabase(t *testing.T) {
	db, run := openPgsqlBeforeSeed(t, "test_migration_20261228_fresh")
	run(seedVersion)
	checkSeedFresh(t, db, readSeedCodes(t))
}

// The PostgreSQL twin of TestMigration20261228_ExistingData.
func TestMigration20261228Pgsql_ExistingData(t *testing.T) {
	db, run := openPgsqlBeforeSeed(t, "test_migration_20261228_existing")
	checkSeedExisting(t, db, readSeedCodes(t), pgsqlRebind,
		func() { run(seedVersion) },
		func() {
			if _, err := db.ExecContext(context.Background(), seedSQL(t, "pgsql")); err != nil {
				t.Fatalf("second run: %v", err)
			}
		})
}

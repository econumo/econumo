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

// The PostgreSQL twin of TestMigration20261220_ResetsApprovalsAndRewritesManifests.
func TestMigration20261220Pgsql_ResetsApprovalsAndRewritesManifests(t *testing.T) {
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
	const schema = "test_migration_20261220"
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
	run("20261219999999")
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
	checkAppPermissions(t, db, rebind, func() { run(appPermissionsVersion) })

	var checks []string
	rows, err := db.QueryContext(ctx, `SELECT conname FROM pg_constraint c JOIN pg_class r ON r.oid = c.conrelid
		JOIN pg_namespace n ON n.oid = r.relnamespace
		WHERE n.nspname = $1 AND r.relname IN ('oauth_app_installs', 'oauth_apps') AND c.contype = 'c' ORDER BY conname`, schema)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		checks = append(checks, name)
	}
	rows.Close()
	want := "oauth_app_installs_approval_check oauth_app_installs_launcher_text_check oauth_app_installs_notify_bound_check " +
		"oauth_app_installs_state_check oauth_apps_check oauth_apps_issuers_check oauth_apps_preinstall_check"
	if got := strings.Join(checks, " "); got != want {
		t.Fatalf("CHECK constraints:\n%s\nwant:\n%s", got, want)
	}
}

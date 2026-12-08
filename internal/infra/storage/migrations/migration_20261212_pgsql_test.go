//go:build enginecompare

package migrations_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/pgsql"
)

func TestMigration20261212Pgsql_KeepsNotificationsAndDeliveries(t *testing.T) {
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
	const schema = "test_migration_20261212"
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %[1]s CASCADE; CREATE SCHEMA %[1]s; SET search_path TO %[1]s`, schema)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
		_ = db.Close()
	})
	run := func(before string) {
		t.Helper()
		var ms []migrate.Migration
		for _, f := range migrations.Pgsql() {
			if before == "" || f.Version < before {
				ms = append(ms, migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command})
			}
		}
		if err := migrate.Run(ctx, db, ms, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
			t.Fatalf("migrations before %q: %v", before, err)
		}
	}
	run(universalNotificationsVersion)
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
	exact := func(col string) string { return "pg_typeof(" + col + ")::text || ':' || " + col + "::text" }
	checkUniversalNotifications(t, db, rebind, exact, func() { run(appNotifySwitchesVersion) })

	got := indexDefinitions(t, db, `SELECT replace(indexdef, '`+schema+`.', '') FROM pg_indexes
		WHERE schemaname = '`+schema+`' AND tablename = 'notifications' AND indexname <> 'notifications_pkey' ORDER BY indexname`)
	if !slices.Equal(got, notificationIndexesPgsql) {
		t.Fatalf("indexes:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(notificationIndexesPgsql, "\n"))
	}
}

var notificationIndexesPgsql = []string{
	"CREATE INDEX notifications_app_expiry_idx ON notifications USING btree (expires_at, id) WHERE (kind = 'app'::text)",
	"CREATE UNIQUE INDEX notifications_app_identity_uniq ON notifications USING btree (user_id, client_id, app_notification_id) WHERE (kind = 'app'::text)",
	"CREATE INDEX notifications_app_oldest_idx ON notifications USING btree (user_id, client_id, first_seen_at, id) WHERE ((kind = 'app'::text) AND (state = 'active'::text))",
	"CREATE UNIQUE INDEX notifications_identity_uniq ON notifications USING btree (user_id, payment_kind, payment_id, due_at_key) WHERE (kind = 'low_balance'::text)",
	"CREATE INDEX notifications_payment_idx ON notifications USING btree (payment_kind, payment_id)",
	"CREATE INDEX notifications_user_state_idx ON notifications USING btree (user_id, state)",
}

// A session that holds notifications makes the migration give up at its lock
// timeout with nothing applied; the next run, with the session gone, applies it.
func TestMigration20261212Pgsql_FailsCleanlyBehindALockAndAppliesAfter(t *testing.T) {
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
	const schema = "test_migration_20261212_lock"
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS %[1]s CASCADE; CREATE SCHEMA %[1]s; SET search_path TO %[1]s`, schema)); err != nil {
		t.Fatal(err)
	}
	blocker, err := pgsql.OpenDB(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = blocker.Close()
		_, _ = db.ExecContext(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`)
		_ = db.Close()
	})
	var before, all []migrate.Migration
	for _, f := range migrations.Pgsql() {
		m := migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command}
		all = append(all, m)
		if f.Version < universalNotificationsVersion {
			before = append(before, m)
		}
	}
	if err := migrate.Run(ctx, db, before, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatal(err)
	}
	state := func() (appColumns, recorded int, accountNullable string) {
		t.Helper()
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.columns
			WHERE table_schema = $1 AND table_name = 'notifications' AND column_name IN ('client_id', 'approval_id', 'app_notification_id', 'app_text', 'app_path', 'expires_at')`, schema).Scan(&appColumns); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRowContext(ctx, `SELECT is_nullable FROM information_schema.columns
			WHERE table_schema = $1 AND table_name = 'notifications' AND column_name = 'account_id'`, schema).Scan(&accountNullable); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations WHERE version = $1`, universalNotificationsVersion).Scan(&recorded); err != nil {
			t.Fatal(err)
		}
		return appColumns, recorded, accountNullable
	}

	held, err := blocker.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := held.ExecContext(ctx, `LOCK TABLE `+schema+`.notifications IN ACCESS SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	err = migrate.Run(ctx, db, all, migrate.WithCommandRunner(migrate.NoCommands))
	if err == nil || !strings.Contains(err.Error(), "lock timeout") {
		t.Fatalf("migration behind a held lock: err = %v, want a lock timeout", err)
	}
	if cols, recorded, nullable := state(); cols != 0 || recorded != 0 || nullable != "NO" {
		t.Fatalf("after the refused run: app columns=%d recorded=%d account_id nullable=%s, want nothing applied", cols, recorded, nullable)
	}

	if err := held.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Run(ctx, db, all, migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatalf("migration with the lock gone: %v", err)
	}
	if cols, recorded, nullable := state(); cols != 6 || recorded != 1 || nullable != "YES" {
		t.Fatalf("after the retry: app columns=%d recorded=%d account_id nullable=%s", cols, recorded, nullable)
	}
}

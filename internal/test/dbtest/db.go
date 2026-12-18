// Package dbtest provides shared test helpers for spinning up a migrated
// database and a TxManager. It centralizes what every handler/repo test
// previously duplicated (open + migrate + single-connection pin) so repository
// tests, app-service tests, and the engine-comparison suite all build their
// fixtures the same way.
//
// It is a TEST-ONLY package (imported only from *_test.go files). It is a normal
// package — not itself under _test.go — so it can be imported across packages;
// it must therefore avoid pulling production wiring it doesn't need.
package dbtest

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"testing"

	_ "modernc.org/sqlite" // register the pure-Go sqlite driver for tests

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/sqlite"
)

// DB bundles a migrated *sql.DB with a TxManager over it, plus the engine name.
// Tests use TX for repos (which take a *backend.TxManager) and DB.Raw for direct
// seeding/assertions.
type DB struct {
	Raw    *sql.DB
	TX     *backend.TxManager
	Engine string // "sqlite" or "postgresql"
	// DSN names the test's own PostgreSQL database; empty on SQLite.
	DSN string
}

// Rebind converts a query written with sqlite-style '?' placeholders to the
// engine's dialect, so raw verification SQL in a test runs on either engine
// ('?' -> '$1','$2',... on PostgreSQL; unchanged on sqlite). Use it whenever a
// test issues raw SQL through DB.Raw/DB.TX instead of a repository method.
func (d *DB) Rebind(query string) string {
	if d.Engine != "postgresql" {
		return query
	}
	var b strings.Builder
	n := 0
	for i := 0; i < len(query); i++ {
		if query[i] == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			continue
		}
		b.WriteByte(query[i])
	}
	return b.String()
}

// NewSQLite opens a fresh in-memory SQLite database through the production
// opener, runs every migration, and returns it pinned to a single connection
// (SQLite's shared-cache in-memory DB needs MaxOpenConns(1) so all statements
// see the same data and the single writer rule holds). It is closed
// automatically at test end.
func NewSQLite(t testing.TB) *DB {
	t.Helper()
	return newSQLite(t, "")
}

// NewSQLiteAt is NewSQLite with only the migrations up to and including
// version applied, for a test that seeds the previous schema and then calls
// MigrateAll.
func NewSQLiteAt(t testing.TB, version string) *DB {
	t.Helper()
	return newSQLite(t, version)
}

func newSQLite(t testing.TB, upTo string) *DB {
	t.Helper()
	// A per-test-named shared-cache in-memory DB: isolated between tests, shared
	// across this test's (single) connection. sqlite.Backend.Open applies the
	// production connection settings: the frozen datetime layout, foreign-key
	// enforcement, and the single-connection cap.
	raw, err := sqlite.New().Open(context.Background(), "file:"+t.Name()+"?mode=memory&cache=shared")
	if err != nil {
		t.Fatalf("dbtest: open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })

	if err := migrate.Run(context.Background(), raw, toMigrations(upToVersion(migrations.SQLite(), upTo)), migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatalf("dbtest: migrate sqlite: %v", err)
	}
	return &DB{Raw: raw, TX: backend.NewTxManager(raw), Engine: "sqlite"}
}

// upToVersion keeps the files whose version is at most upTo; "" keeps all.
func upToVersion(files []migrations.File, upTo string) []migrations.File {
	if upTo == "" {
		return files
	}
	var out []migrations.File
	for _, f := range files {
		if f.Version <= upTo {
			out = append(out, f)
		}
	}
	return out
}

// MigrateAll applies every outstanding migration of the DB's engine, as a boot
// does; the runner skips the ones already recorded.
func (d *DB) MigrateAll(t testing.TB) {
	t.Helper()
	var all []migrations.File
	if d.Engine == "postgresql" {
		all = migrations.Pgsql()
	} else {
		all = migrations.SQLite()
	}
	if err := migrate.Run(context.Background(), d.Raw, toMigrations(all), migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
		t.Fatalf("dbtest: migrate all: %v", err)
	}
}

// toMigrations adapts the embedded migration files to the runner's type.
func toMigrations(files []migrations.File) []migrate.Migration {
	out := make([]migrate.Migration, len(files))
	for i, f := range files {
		out[i] = migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command}
	}
	return out
}

// Exec runs a statement against the raw DB, failing the test on error. A thin
// helper for seeding fixture rows in tests.
func (d *DB) Exec(t testing.TB, query string, args ...any) {
	t.Helper()
	if _, err := d.Raw.ExecContext(context.Background(), query, args...); err != nil {
		t.Fatalf("dbtest: exec %q: %v", query, err)
	}
}

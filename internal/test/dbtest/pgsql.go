//go:build enginecompare

// PostgreSQL test opener, compiled ONLY under the `enginecompare` build tag so
// the fast (sqlite-only) suite never pulls pgx or requires a running
// Postgres. Build/run with: go test -tags enginecompare ./...
//
// It connects to the Postgres named by DATABASE_TEST_PGSQL_URL (e.g.
// postgres://econumo:econumo@localhost:5432/econumo_test?sslmode=disable). Each
// test gets a private DATABASE cloned from a pre-migrated template
// (CREATE DATABASE ... TEMPLATE), dropped at test end. Cloning costs a small
// fraction of running every migration per test. The role needs CREATEDB. If
// the env var is unset the test is SKIPPED (not failed), so the tag can be
// enabled in CI where Postgres is available and skipped locally.
package dbtest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	neturl "net/url"
	"os"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/infra/storage/migrate"
	"github.com/econumo/econumo/internal/infra/storage/migrations"
	"github.com/econumo/econumo/internal/infra/storage/pgsql"
)

// PgsqlURLEnv is the env var naming the test Postgres connection URL.
const PgsqlURLEnv = "DATABASE_TEST_PGSQL_URL"

const (
	// Bump templateFormat when what a template holds changes without the
	// migration set changing (e.g. the runner's bookkeeping), so a stale
	// template is never cloned.
	templateFormat = "v1"
	templatePrefix = "econumo_tpl_"
	testDBPrefix   = "econumo_t_"
	// A test or build database this old belongs to a run that was killed
	// before its cleanup; no live test runs this long.
	orphanAge = 6 * time.Hour
	// templateLockKey serializes template builds across test processes on
	// one base database. Advisory locks are per database, so processes on
	// different base databases can still build at once (see buildTemplate).
	templateLockKey = int64(0x65636f6e756d6f) // "econumo"
)

// NewPostgres clones a fresh database for this test from the template that
// holds every PostgreSQL migration, and returns a DB on it. The database is
// dropped on cleanup. SKIPS the test when DATABASE_TEST_PGSQL_URL is unset.
func NewPostgres(t testing.TB) *DB {
	t.Helper()
	return newPostgres(t, "")
}

// NewPostgresAt is NewPostgres with only the migrations up to and including
// version applied; MigrateAll applies the rest. It migrates an empty database
// instead of cloning the template.
func NewPostgresAt(t testing.TB, version string) *DB {
	t.Helper()
	return newPostgres(t, version)
}

func newPostgres(t testing.TB, upTo string) *DB {
	t.Helper()
	url := os.Getenv(PgsqlURLEnv)
	if url == "" {
		t.Skipf("dbtest: %s not set — skipping PostgreSQL engine test", PgsqlURLEnv)
	}
	ctx := context.Background()
	admin, err := adminPool(url)
	if err != nil {
		t.Fatalf("dbtest: postgres (%s): %v", PgsqlURLEnv, err)
	}

	source := "template0"
	if upTo == "" {
		if source, err = ensureTemplate(url, admin); err != nil {
			t.Fatalf("dbtest: postgres template: %v", err)
		}
	}
	name, err := stampedName(testDBPrefix, time.Now())
	if err != nil {
		t.Fatalf("dbtest: %v", err)
	}
	if _, err := admin.ExecContext(ctx, fmt.Sprintf(`CREATE DATABASE %q TEMPLATE %q`, name, source)); err != nil {
		t.Fatalf("dbtest: create database %s from %s: %v", name, source, err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE)`, name))
	})

	dsn := withDatabase(url, name)
	// The production opener (pgx, simple protocol), so the engine-parity suite
	// exercises the exact driver + protocol mode the server runs.
	raw, err := openPing(ctx, dsn)
	if err != nil {
		t.Fatalf("dbtest: open postgres %s: %v", name, err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	// One connection, as on SQLite: the suites are written against it.
	raw.SetMaxOpenConns(1)

	if upTo != "" {
		if err := migrate.Run(ctx, raw, toMigrationsPg(upToVersion(migrations.Pgsql(), upTo)), migrate.WithCommandRunner(migrate.NoCommands)); err != nil {
			t.Fatalf("dbtest: migrate postgres: %v", err)
		}
	}
	return &DB{Raw: raw, TX: backend.NewTxManager(raw), Engine: "postgresql", DSN: dsn}
}

// OpenPool opens one more single-connection pool on the test's database, for
// a test that needs a second session (row locks, races). It is closed at test
// end, before the database is dropped.
func (d *DB) OpenPool(t testing.TB) *sql.DB {
	t.Helper()
	if d.DSN == "" {
		t.Fatalf("dbtest: OpenPool needs a PostgreSQL DB; engine is %q", d.Engine)
	}
	raw, err := openPing(context.Background(), d.DSN)
	if err != nil {
		t.Fatalf("dbtest: open a second pool: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	raw.SetMaxOpenConns(1)
	return raw
}

func openPing(ctx context.Context, dsn string) (*sql.DB, error) {
	raw, err := pgsql.OpenDB(dsn)
	if err != nil {
		return nil, err
	}
	if err := raw.PingContext(ctx); err != nil {
		_ = raw.Close()
		return nil, err
	}
	return raw, nil
}

var (
	adminOnce sync.Once
	adminDB   *sql.DB
	adminErr  error

	templateOnce sync.Once
	templateName string
	templateErr  error
)

// adminPool is the process's pool on the database DATABASE_TEST_PGSQL_URL
// names; it only creates and drops the test databases.
func adminPool(url string) (*sql.DB, error) {
	adminOnce.Do(func() {
		adminDB, adminErr = openPing(context.Background(), url)
		if adminDB != nil {
			adminDB.SetMaxOpenConns(4)
		}
	})
	return adminDB, adminErr
}

// ensureTemplate returns the template for the current migration set, building
// it if no process has yet. Its name carries a hash of the set, so a changed
// migration gets a new template; it is built under a name of its own and
// renamed only when complete, so a crashed build is never cloned.
func ensureTemplate(url string, admin *sql.DB) (string, error) {
	templateOnce.Do(func() {
		templateName, templateErr = buildTemplate(context.Background(), url, admin, migrations.Pgsql())
	})
	return templateName, templateErr
}

func buildTemplate(ctx context.Context, url string, admin *sql.DB, files []migrations.File) (string, error) {
	// The advisory lock belongs to a session: lock and unlock on one pinned
	// connection, not the pool.
	conn, err := admin.Conn(ctx)
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close() }()
	// A clone keeps the template's object owners, so another role gets a
	// template of its own.
	var role string
	if err := conn.QueryRowContext(ctx, `SELECT current_user`).Scan(&role); err != nil {
		return "", err
	}
	name := templatePrefix + templateFormat + "_" + migrationSetHash(role, files)
	build, err := stampedName(name+"_b", time.Now())
	if err != nil {
		return "", err
	}
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, templateLockKey); err != nil {
		return "", fmt.Errorf("lock: %w", err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `SELECT pg_advisory_unlock($1)`, templateLockKey)
	}()

	dropOrphans(ctx, conn, time.Now())

	var exists bool
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists); err != nil {
		return "", err
	}
	if exists {
		return name, nil
	}
	if _, err := conn.ExecContext(ctx, fmt.Sprintf(`CREATE DATABASE %q TEMPLATE template0`, build)); err != nil {
		return "", err
	}
	settled := false
	defer func() {
		if !settled {
			dropDatabase(context.Background(), conn, build)
		}
	}()
	raw, err := openPing(ctx, withDatabase(url, build))
	if err != nil {
		return "", err
	}
	raw.SetMaxOpenConns(1)
	err = migrate.Run(ctx, raw, toMigrationsPg(files), migrate.WithCommandRunner(migrate.NoCommands))
	// RENAME and every CREATE DATABASE ... TEMPLATE fail while a session is
	// connected to the source.
	_ = raw.Close()
	if err != nil {
		return "", fmt.Errorf("migrate: %w", err)
	}
	// Configured before the rename publishes it, so a template is never seen
	// half set up.
	if _, err := conn.ExecContext(ctx, fmt.Sprintf(`ALTER DATABASE %q WITH ALLOW_CONNECTIONS false`, build)); err != nil {
		return "", err
	}
	if _, err := conn.ExecContext(ctx, fmt.Sprintf(`ALTER DATABASE %q RENAME TO %q`, build, name)); err != nil {
		// A process on another base database finished the same template first.
		dropDatabase(ctx, conn, build)
		settled = true
		if conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists) == nil && exists {
			return name, nil
		}
		return "", err
	}
	settled = true
	return name, nil
}

func dropDatabase(ctx context.Context, conn *sql.Conn, name string) {
	_, _ = conn.ExecContext(ctx, fmt.Sprintf(`DROP DATABASE IF EXISTS %q WITH (FORCE)`, name))
}

// dropOrphans drops the test and build databases of runs killed before their
// cleanup. Best effort: a failure leaves them for the next run.
func dropOrphans(ctx context.Context, conn *sql.Conn, now time.Time) {
	rows, err := conn.QueryContext(ctx, `SELECT datname FROM pg_database WHERE datname LIKE 'econumo\_t%'`)
	if err != nil {
		return
	}
	var stale []string
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil && isOrphan(name, now) {
			stale = append(stale, name)
		}
	}
	_ = rows.Close()
	for _, name := range stale {
		dropDatabase(ctx, conn, name)
	}
}

// stampedName is <prefix><unix seconds>_<random>, so an orphan's age is
// readable from its name.
func stampedName(prefix string, now time.Time) (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + strconv.FormatInt(now.Unix(), 10) + "_" + hex.EncodeToString(b[:]), nil
}

var stampedRE = regexp.MustCompile(`^(?:` + testDBPrefix + `|` + templatePrefix + `v\d+_[0-9a-f]{16}_b)(\d+)_[0-9a-f]{12}$`)

func isOrphan(name string, now time.Time) bool {
	m := stampedRE.FindStringSubmatch(name)
	if m == nil {
		return false
	}
	sec, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return false
	}
	return now.Sub(time.Unix(sec, 0)) > orphanAge
}

// migrationSetHash identifies a role's migration set by every field the
// runner reads.
func migrationSetHash(role string, files []migrations.File) string {
	h := sha256.New()
	fmt.Fprintf(h, "%d:%s\x00", len(role), role)
	for _, f := range files {
		fmt.Fprintf(h, "%d:%s\x00%d:%s\x00%d:%s\x00", len(f.Version), f.Version, len(f.SQL), f.SQL, len(f.Command), f.Command)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// withDatabase points a URL or keyword/value connection string at database.
func withDatabase(dsn, database string) string {
	if u, err := neturl.Parse(dsn); err == nil && (u.Scheme == "postgres" || u.Scheme == "postgresql") {
		u.Path = "/" + database
		u.RawPath = ""
		// A dbname or database parameter would override the path, and a
		// search_path of the base database's schemas is wrong in a fresh one.
		q := u.Query()
		q.Del("dbname")
		q.Del("database")
		q.Del("search_path")
		u.RawQuery = q.Encode()
		return u.String()
	}
	// A later keyword overrides an earlier one.
	return dsn + " dbname='" + database + "'"
}

func toMigrationsPg(files []migrations.File) []migrate.Migration {
	out := make([]migrate.Migration, len(files))
	for i, f := range files {
		out[i] = migrate.Migration{Version: f.Version, SQL: f.SQL, Command: f.Command}
	}
	return out
}

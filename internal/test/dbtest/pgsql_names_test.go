//go:build enginecompare

package dbtest

import (
	"testing"
	"time"

	"github.com/econumo/econumo/internal/infra/storage/migrations"
)

func TestWithDatabase(t *testing.T) {
	for in, want := range map[string]string{
		"postgres://u:p@localhost:5432/base?sslmode=disable":    "postgres://u:p@localhost:5432/econumo_t_1?sslmode=disable",
		"postgresql://localhost/base":                           "postgresql://localhost/econumo_t_1",
		"postgres://localhost/base?dbname=base&sslmode=disable": "postgres://localhost/econumo_t_1?sslmode=disable",
		"postgres://localhost/base?search_path=custom":          "postgres://localhost/econumo_t_1",
		"postgres://localhost/base?database=base":               "postgres://localhost/econumo_t_1",
		"host=localhost dbname=base user=u":                     "host=localhost dbname=base user=u dbname='econumo_t_1'",
	} {
		if got := withDatabase(in, "econumo_t_1"); got != want {
			t.Errorf("withDatabase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTestDBNamesAgeIntoOrphans(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, prefix := range []string{testDBPrefix, templatePrefix + templateFormat + "_" + migrationSetHash("econumo", migrations.Pgsql()) + "_b"} {
		name, err := stampedName(prefix, now)
		if err != nil {
			t.Fatal(err)
		}
		if len(name) > 63 {
			t.Fatalf("%q is over the 63-char identifier limit", name)
		}
		if isOrphan(name, now.Add(orphanAge-time.Minute)) {
			t.Fatalf("%q is an orphan before %s", name, orphanAge)
		}
		if !isOrphan(name, now.Add(orphanAge+time.Minute)) {
			t.Fatalf("%q is not an orphan after %s", name, orphanAge)
		}
	}
	for _, other := range []string{"econumo_test", "econumo_tpl_v1_0123456789abcdef", "econumo_t_x_y", "econumo_t_123", "econumo_t_1700000000_backup", "econumo_tpl_backup_b1700000000_0123456789ab", "econumo_test_1700000000_0123456789ab"} {
		if isOrphan(other, now) {
			t.Errorf("%q counted as an orphan", other)
		}
	}
}

func TestMigrationSetHashSeesEveryField(t *testing.T) {
	base := []migrations.File{{Version: "1", SQL: "CREATE TABLE a (x int)"}}
	h := migrationSetHash("econumo", base)
	if migrationSetHash("other", base) == h {
		t.Error("another role hashes like the base set")
	}
	for _, changed := range [][]migrations.File{
		{{Version: "2", SQL: "CREATE TABLE a (x int)"}},
		{{Version: "1", SQL: "CREATE TABLE a (y int)"}},
		{{Version: "1", SQL: "CREATE TABLE a (x int)", Command: "migration:x"}},
		append(append([]migrations.File{}, base...), migrations.File{Version: "3", SQL: "SELECT 1"}),
	} {
		if migrationSetHash("econumo", changed) == h {
			t.Errorf("%+v hashes like the base set", changed)
		}
	}
}

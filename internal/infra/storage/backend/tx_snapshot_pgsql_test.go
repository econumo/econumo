//go:build enginecompare

package backend_test

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/pgsql"
	"github.com/econumo/econumo/internal/test/dbtest"
)

func TestTxManager_ReadSnapshotIsolatedOnPostgres(t *testing.T) {
	db := newProbeDB(t)
	if db.Engine != "postgresql" {
		t.Skipf("engine is %q (run with DBTEST_ENGINE=pgsql)", db.Engine)
	}
	ctx := context.Background()

	err := db.TX.WithReadSnapshot(ctx, func(ctx context.Context) error {
		_, werr := db.TX.Querier(ctx).ExecContext(ctx, "INSERT INTO snap_probe (id) VALUES (3)")
		return werr
	})
	if err == nil {
		t.Fatal("a write inside the read snapshot succeeded")
	}

	var schema string
	if err := db.Raw.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema); err != nil {
		t.Fatal(err)
	}
	other, err := pgsql.OpenDB(os.Getenv(dbtest.PgsqlURLEnv))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	other.SetMaxOpenConns(1)
	if _, err := other.ExecContext(ctx, fmt.Sprintf(`SET search_path TO %q`, schema)); err != nil {
		t.Fatal(err)
	}

	err = db.TX.WithReadSnapshot(ctx, func(ctx context.Context) error {
		before := countProbe(t, ctx, db.TX.Querier(ctx))
		if _, err := other.ExecContext(ctx, "INSERT INTO snap_probe (id) VALUES (4)"); err != nil {
			return err
		}
		if after := countProbe(t, ctx, db.TX.Querier(ctx)); after != before {
			t.Errorf("snapshot saw a concurrent commit: %d -> %d rows", before, after)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := countProbe(t, ctx, db.Raw); n != 2 {
		t.Fatalf("after the snapshot: %d rows, want 2", n)
	}
}

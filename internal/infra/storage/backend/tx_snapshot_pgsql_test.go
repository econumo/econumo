//go:build enginecompare

package backend_test

import (
	"context"
	"testing"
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

	other := db.OpenPool(t)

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

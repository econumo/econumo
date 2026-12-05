package backend_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"github.com/econumo/econumo/internal/infra/storage/backend"
	"github.com/econumo/econumo/internal/test/dbtest"
)

func countProbe(t *testing.T, ctx context.Context, q backend.DBTX) int {
	t.Helper()
	var n int
	if err := q.QueryRowContext(ctx, "SELECT COUNT(*) FROM snap_probe").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func newProbeDB(t *testing.T) *dbtest.DB {
	t.Helper()
	db := dbtest.New(t)
	db.Exec(t, "CREATE TABLE snap_probe (id INTEGER NOT NULL)")
	db.Exec(t, "INSERT INTO snap_probe (id) VALUES (1)")
	return db
}

func TestTxManager_ReadSnapshotSeesStableData(t *testing.T) {
	db := newProbeDB(t)
	ctx := context.Background()

	sentinel := errors.New("boom")
	err := db.TX.WithReadSnapshot(ctx, func(ctx context.Context) error {
		if _, ok := db.TX.Querier(ctx).(*sql.Tx); !ok {
			t.Fatal("fn does not run in a transaction")
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("fn error not returned: %v", err)
	}

	err = db.TX.WithTx(ctx, func(ctx context.Context) error {
		if _, err := db.TX.Querier(ctx).ExecContext(ctx, "INSERT INTO snap_probe (id) VALUES (2)"); err != nil {
			return err
		}
		return db.TX.WithReadSnapshot(ctx, func(ctx context.Context) error {
			if n := countProbe(t, ctx, db.TX.Querier(ctx)); n != 2 {
				t.Errorf("nested snapshot sees %d rows, want the outer transaction's 2", n)
			}
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

//go:build enginecompare

package repo_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/econumo/econumo/internal/infra/storage/pgsql"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
)

// The dispatcher locks a delivery row, then its notification. A delete that
// reaches the delivery only through the cascade locks the notification first,
// so the two deadlock; deletes must take the deliveries first.
func TestRepo_PurgeTakesDeliveriesBeforeNotifications(t *testing.T) {
	e := newEnv(t)
	n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
	assertDeliveryLockedFirst(t, e, n, func(ctx context.Context) error { return e.repo.Purge(ctx, t0) })
}

func TestRepo_RekeyConflictTakesDeliveriesBeforeNotifications(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	template, txID := vo.NewId(), vo.NewId()
	mustNoErr(t, e.repo.Insert(ctx, e.notification(model.NotificationActive, model.PaymentKindRecurring, template, "2026-12-07")))
	conflicting := e.notification(model.NotificationActive, model.PaymentKindTransaction, txID, "")
	assertDeliveryLockedFirst(t, e, conflicting, func(ctx context.Context) error {
		return e.repo.Rekey(ctx, template, "2026-12-07", txID, t0)
	})
}

func assertDeliveryLockedFirst(t *testing.T, e env, n *model.Notification, deleteOp func(context.Context) error) {
	t.Helper()
	if e.db.Engine != "postgresql" {
		t.Skipf("row locks need real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", e.db.Engine)
	}
	ctx := context.Background()
	mustNoErr(t, e.repo.Insert(ctx, n))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(n.ID, model.DeliveryPending)))

	dispatcher := secondPool(t, e.db)
	held, err := dispatcher.BeginTx(ctx, nil)
	mustNoErr(t, err)
	defer func() { _ = held.Rollback() }()
	var holderPID int
	mustNoErr(t, held.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&holderPID))
	if _, err := held.ExecContext(ctx, "SELECT 1 FROM notification_deliveries WHERE notification_id = $1 FOR UPDATE", n.ID.String()); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- deleteOp(ctx) }()

	probe := secondPool(t, e.db)
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting bool
		mustNoErr(t, probe.QueryRowContext(ctx,
			"SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY (pg_blocking_pids(pid)))", holderPID).Scan(&waiting))
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("delete finished while the delivery was locked: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the delete never waited for the locked delivery")
		}
		time.Sleep(10 * time.Millisecond)
	}

	ptx, err := probe.BeginTx(ctx, nil)
	mustNoErr(t, err)
	_, err = ptx.ExecContext(ctx, "SELECT 1 FROM notifications WHERE id = $1 FOR UPDATE NOWAIT", n.ID.String())
	_ = ptx.Rollback()
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "55P03" {
		t.Fatal("the delete locked the notification before its delivery")
	}
	mustNoErr(t, err)

	mustNoErr(t, held.Rollback())
	mustNoErr(t, <-done)
	if _, _, ok := e.deliveryState(t, n.ID); ok {
		t.Fatal("delivery kept after the delete")
	}
}

func secondPool(t *testing.T, db *dbtest.DB) *sql.DB {
	t.Helper()
	ctx := context.Background()
	var schema string
	mustNoErr(t, db.Raw.QueryRowContext(ctx, "SELECT current_schema()").Scan(&schema))
	raw, err := pgsql.OpenDB(os.Getenv(dbtest.PgsqlURLEnv))
	mustNoErr(t, err)
	t.Cleanup(func() { _ = raw.Close() })
	raw.SetMaxOpenConns(1)
	if _, err := raw.ExecContext(ctx, fmt.Sprintf(`SET search_path TO %q`, schema)); err != nil {
		t.Fatal(err)
	}
	return raw
}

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
	"github.com/econumo/econumo/internal/test/fixture"
)

// The dispatcher locks a delivery row, then its notification. A delete that
// reaches the delivery only through the cascade locks the notification first,
// so the two deadlock; deletes must take the deliveries first. A reconcile
// write takes the recipient's users row and its accounts (FOR KEY SHARE)
// before any notification row: see internal/test/wipetest's reconcile tests.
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

// An uninstall, a client delete or a reclaim deletes the app's rows while the
// dispatcher may hold one of their deliveries.
func TestAppCleanupLocksDeliveriesBeforeNotifications(t *testing.T) {
	for name, del := range map[string]func(context.Context, env, appPair) error{
		"by client and user": func(ctx context.Context, e env, p appPair) error {
			return e.repo.DeleteAppByClient(ctx, p.client, &p.user)
		},
		"by client": func(ctx context.Context, e env, p appPair) error {
			return e.repo.DeleteAppByClient(ctx, p.client, nil)
		},
		"by user": func(ctx context.Context, e env, p appPair) error {
			return e.repo.DeleteAppByUser(ctx, p.user)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			p := installedApp(t, e, e.userID)
			n := e.appNotification(p, "k1", "Hello", "")
			lockDeliveryFirst(t, e, n, func(ctx context.Context) error { return e.repo.InsertApp(ctx, n) },
				func(ctx context.Context) error { return del(ctx, e, p) })
			if _, _, ok := e.deliveryState(t, n.ID); ok {
				t.Fatal("delivery kept after the delete")
			}
			if exists(t, e, n.ID) {
				t.Fatal("the app notification is still there")
			}
		})
	}
}

func TestRepo_DeleteForUserWipeTakesDeliveriesBeforeNotifications(t *testing.T) {
	t.Run("the user's own warning", func(t *testing.T) {
		e := newEnv(t)
		n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
		assertDeliveryLockedFirst(t, e, n, func(ctx context.Context) error { return e.repo.DeleteForUserWipe(ctx, e.userID) })
	})
	t.Run("another user's warning about the user's account", func(t *testing.T) {
		e := newEnv(t)
		n := e.notification(model.NotificationActive, model.PaymentKindTransaction, vo.NewId(), "")
		n.UserID = vo.MustParseId(e.f.User(fixture.User{Email: "partner@notification.test"}))
		assertDeliveryLockedFirst(t, e, n, func(ctx context.Context) error { return e.repo.DeleteForUserWipe(ctx, e.userID) })
	})
}

// The reminder pass and the settings write resolve a reminder under the user
// row lock, then skip its deliveries, then resolve the row: the dispatcher's
// delivery-then-notification order, so the two never deadlock.
func TestLockOrder_ResolveReminderTakesDeliveriesBeforeNotification(t *testing.T) {
	e := newEnv(t)
	n := e.reminder("2026-12-05", t0)
	insert := func(ctx context.Context) error { _, err := e.repo.InsertReminder(ctx, n); return err }
	resolve := func(ctx context.Context) error {
		return e.db.TX.WithTx(ctx, func(ctx context.Context) error {
			_, err := e.repo.ResolveReminderTx(ctx, n.ID, t0)
			return err
		})
	}
	lockDeliveryFirst(t, e, n, insert, resolve)
	if status, _, ok := e.deliveryState(t, n.ID); !ok || status != string(model.DeliverySkipped) {
		t.Fatalf("delivery = %q (found %v), want skipped", status, ok)
	}
}

func assertDeliveryLockedFirst(t *testing.T, e env, n *model.Notification, deleteOp func(context.Context) error) {
	t.Helper()
	lockDeliveryFirst(t, e, n, func(ctx context.Context) error { return e.repo.Insert(ctx, n) }, deleteOp)
	if _, _, ok := e.deliveryState(t, n.ID); ok {
		t.Fatal("delivery kept after the delete")
	}
}

// lockDeliveryFirst holds n's delivery locked while op runs and fails when op
// locks the notification before it gets the delivery.
func lockDeliveryFirst(t *testing.T, e env, n *model.Notification, insert, op func(context.Context) error) {
	t.Helper()
	if e.db.Engine != "postgresql" {
		t.Skipf("row locks need real connections; engine is %q (run with DBTEST_ENGINE=pgsql)", e.db.Engine)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	mustNoErr(t, insert(ctx))
	mustNoErr(t, e.repo.InsertDelivery(ctx, e.delivery(n.ID, model.DeliveryPending)))

	// db.Raw has ONE connection, which op holds while it waits: every other
	// pool must be opened before op starts.
	dispatcher := secondPool(ctx, t, e.db)
	probe := secondPool(ctx, t, e.db)

	held, err := dispatcher.BeginTx(ctx, nil)
	mustNoErr(t, err)
	var holderPID int
	mustNoErr(t, held.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&holderPID))
	if _, err := held.ExecContext(ctx, "SELECT 1 FROM notification_deliveries WHERE notification_id = $1 FOR UPDATE", n.ID.String()); err != nil {
		_ = held.Rollback()
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() { done <- op(ctx) }()
	finished := false
	// On any early exit release op so it gives db.Raw's connection
	// back before the schema cleanup needs it.
	defer func() {
		_ = held.Rollback()
		if !finished {
			cancel()
			<-done
		}
	}()

	for {
		var waiting bool
		mustNoErr(t, probe.QueryRowContext(ctx,
			"SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY (pg_blocking_pids(pid)))", holderPID).Scan(&waiting))
		if waiting {
			break
		}
		select {
		case err := <-done:
			finished = true
			t.Fatalf("the operation finished while the delivery was locked: %v", err)
		case <-ctx.Done():
			t.Fatal("the operation never waited for the locked delivery")
		case <-time.After(10 * time.Millisecond):
		}
	}

	ptx, err := probe.BeginTx(ctx, nil)
	mustNoErr(t, err)
	_, err = ptx.ExecContext(ctx, "SELECT 1 FROM notifications WHERE id = $1 FOR UPDATE NOWAIT", n.ID.String())
	_ = ptx.Rollback()
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "55P03" {
		t.Fatal("the operation locked the notification before its delivery")
	}
	mustNoErr(t, err)

	mustNoErr(t, held.Rollback())
	select {
	case err := <-done:
		finished = true
		mustNoErr(t, err)
	case <-ctx.Done():
		t.Fatal("the operation did not finish after the delivery lock was released")
	}
}

func secondPool(ctx context.Context, t *testing.T, db *dbtest.DB) *sql.DB {
	t.Helper()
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

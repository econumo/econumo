package notification_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/vo"
)

// afterExpiredList runs hook once the sweep has read its candidates, standing
// in for a write that commits between the read and the sweep's transaction.
type afterExpiredList struct {
	notification.Repository
	hook func()
}

func (r afterExpiredList) ListExpiredApp(ctx context.Context, now time.Time) ([]notification.ExpiredApp, error) {
	rows, err := r.Repository.ListExpiredApp(ctx, now)
	if err == nil && r.hook != nil {
		r.hook()
	}
	return rows, err
}

type countingTx struct {
	notification.TxManager
	n int
}

func (c *countingTx) WithTx(ctx context.Context, fn func(context.Context) error) error {
	c.n++
	return c.TxManager.WithTx(ctx, fn)
}

// sweeper is the env's service over repo and tx instead of the env's own.
func (e *sendEnv) sweeper(repo notification.Repository, tx notification.TxManager) *notification.Service {
	return notification.NewService(notification.Deps{
		Repo: repo, Destinations: e.tg.r, Users: e.users, Clock: e.clock, TelegramAvailable: true,
		Tx: tx, Accounts: e.names, Transactions: e.names, Recurring: e.names,
		TelegramClient: e.client, AppURL: "https://econumo.test", Apps: e.apps,
	})
}

func (e *sendEnv) sweepApps(svc *notification.Service, now time.Time) {
	e.t.Helper()
	if err := svc.SweepExpiredAppNotifications(e.ctx, now, openLease); err != nil {
		e.t.Fatalf("sweep at %s: %v", now, err)
	}
}

func (e *sendEnv) lowBalanceRows() int {
	return e.count("SELECT COUNT(*) FROM notifications WHERE kind = 'low_balance'")
}

func TestSweep_DeletesExpiredRowsOfEveryState(t *testing.T) {
	e := newSendEnv(t)
	expired := e.store("expired", stored{expires: e.now, delivery: true})
	dismissed := e.store("dismissed", stored{expires: e.now.Add(-time.Hour), dismissed: true})
	live := e.store("live", stored{expires: e.now.Add(time.Second), delivery: true})
	paymentDate := e.now.AddDate(0, 0, 2)
	amount, needed := vo.NewDecimal("10"), vo.NewDecimal("5")
	if err := e.repo.InsertLowBalance(e.ctx, &model.Notification{
		ID: vo.NewId(), UserID: e.user, AccountID: e.account, Kind: model.NotificationKindLowBalance, State: model.NotificationCandidate,
		PaymentKind: model.PaymentKindTransaction, PaymentID: vo.NewId(), PaymentDate: &paymentDate, Amount: &amount, Needed: &needed,
		FirstSeenAt: e.now.AddDate(0, 0, -40), UpdatedAt: e.now.AddDate(0, 0, -40),
	}); err != nil {
		t.Fatal(err)
	}

	e.sweepApps(e.svc, e.now)

	e.wantGone(expired)
	e.wantGone(dismissed)
	if n := e.row("live"); n == nil || n.ID != live {
		t.Fatalf("live row = %+v, want it kept", n)
	}
	e.wantDeliveries(live, 1)
	if n := e.lowBalanceRows(); n != 1 {
		t.Fatalf("%d low balance rows, want the one kept", n)
	}
}

func TestSweep_RechecksUnderTheUserLock(t *testing.T) {
	e := newSendEnv(t)
	expiry := e.now.Add(time.Hour)
	id := e.store("k1", stored{expires: expiry, delivery: true})
	svc := e.sweeper(afterExpiredList{Repository: e.repo, hook: func() {
		e.clock.t = expiry.Add(-time.Second)
		e.send("k1", "Extended")
	}}, e.db.TX)

	e.sweepApps(svc, expiry)

	n := e.row("k1")
	if n == nil || n.ID != id || n.App.Text != "Extended" || !n.App.ExpiresAt.After(expiry) {
		t.Fatalf("row = %+v, want the same row extended past %s", n, expiry)
	}
	e.wantDeliveries(id, 1)
}

func TestSweep_BatchesOfOneHundred(t *testing.T) {
	e := newSendEnv(t)
	for i := range 250 {
		e.store(fmt.Sprintf("k%03d", i), stored{expires: e.now.Add(-time.Minute)})
	}
	tx := &countingTx{TxManager: e.db.TX}

	e.sweepApps(e.sweeper(e.repo, tx), e.now)

	if n := e.appRows(); n != 0 {
		t.Fatalf("%d app rows left", n)
	}
	if tx.n != 3 {
		t.Fatalf("%d transactions, want 3", tx.n)
	}
}

func TestSweep_StopsWhenAFullBatchDeletesNothing(t *testing.T) {
	e := newSendEnv(t)
	for i := range 100 {
		e.store(fmt.Sprintf("k%03d", i), stored{expires: e.now.Add(-time.Minute)})
	}
	tx := &countingTx{TxManager: e.db.TX}
	// The list answers a full batch at a later time than the sweep's, so the
	// recheck under the lock keeps every row: one pass, then the sweep stops.
	if err := e.sweeper(lateList{e.repo, e.now}, tx).SweepExpiredAppNotifications(e.ctx, e.now.Add(-time.Hour), openLease); err != nil {
		t.Fatal(err)
	}

	if n := e.appRows(); n != 100 {
		t.Fatalf("%d app rows, want every row kept", n)
	}
	if tx.n != 1 {
		t.Fatalf("%d transactions, want 1", tx.n)
	}
}

// lateList lists the rows expired at its own time, whatever the caller asks.
type lateList struct {
	notification.Repository
	at time.Time
}

func (r lateList) ListExpiredApp(ctx context.Context, _ time.Time) ([]notification.ExpiredApp, error) {
	return r.Repository.ListExpiredApp(ctx, r.at)
}

func TestSweep_LostLeaseDeletesNothing(t *testing.T) {
	e := newSendEnv(t)
	e.store("k1", stored{expires: e.now.Add(-time.Minute), delivery: true})
	e.store("k2", stored{expires: e.now.Add(-time.Minute), dismissed: true})
	var calls []string
	e.users.onLock = func() { calls = append(calls, "user") }
	lost := notification.LeaseHold{Generation: 1, Fence: func(context.Context) error {
		calls = append(calls, "lease")
		return notification.ErrLeaseLost
	}}

	err := e.svc.SweepExpiredAppNotifications(e.ctx, e.now, lost)

	if !errors.Is(err, notification.ErrLeaseLost) {
		t.Fatalf("err = %v, want the lease lost", err)
	}
	if want := []string{"user", "lease"}; !slices.Equal(calls, want) {
		t.Fatalf("calls = %v, want %v: the user rows are locked before the fence", calls, want)
	}
	if n := e.appRows(); n != 2 {
		t.Fatalf("%d app rows, want both kept", n)
	}
	if n := e.allDeliveries(); n != 1 {
		t.Fatalf("%d deliveries, want the one kept", n)
	}
}

func TestWorker_SweepsWithNoProvider(t *testing.T) {
	e := newSendEnv(t)
	id := e.store("k1", stored{expires: e.now.Add(-time.Minute), delivery: true})
	svc := notification.NewService(notification.Deps{
		Repo: e.repo, Destinations: e.tg.r, Users: e.users, Tx: e.db.TX, Clock: fixedClock{e.now},
	})
	if p := svc.Providers(); len(p) != 0 {
		t.Fatalf("providers = %v, want none", p)
	}
	w := notification.NewWorker(svc, &fakeLease{}, nil, fixedClock{e.now}, "w1")
	w.SetTimingsForTest(time.Hour, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	done := w.Start(ctx)
	defer func() { cancel(); <-done }()

	eventually(t, "the expired row to be deleted", func() bool { return e.appRows() == 0 })
	e.wantGone(id)
}

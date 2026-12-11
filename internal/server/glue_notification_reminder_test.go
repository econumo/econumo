package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	appnotification "github.com/econumo/econumo/internal/notification"
	notificationrepo "github.com/econumo/econumo/internal/notification/repo"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	transactionrepo "github.com/econumo/econumo/internal/transaction/repo"
	userrepo "github.com/econumo/econumo/internal/user/repo"
)

type reminderClock struct{ t time.Time }

func (c reminderClock) Now() time.Time { return c.t }

// failingResolve fails ResolveReminderTx after it wrote, so the test sees
// whether the settings write committed without it.
type failingResolve struct {
	appnotification.Repository
	fail bool
}

var errResolve = errors.New("resolve failed")

func (r failingResolve) ResolveReminderTx(ctx context.Context, id vo.Id, now time.Time) (bool, error) {
	ok, err := r.Repository.ResolveReminderTx(ctx, id, now)
	if r.fail && err == nil {
		return ok, errResolve
	}
	return ok, err
}

type reminderSQLEnv struct {
	db    *dbtest.DB
	svc   *appnotification.Service
	repo  *notificationrepo.Repo
	users *NotificationUsers
	user  vo.Id
	n     vo.Id
}

// newReminderSQLEnv stores, on real SQLite, an opted-in user with an account
// and two Telegram chats, today's active reminder and a pending delivery to
// each chat.
func newReminderSQLEnv(t *testing.T, failResolve bool) reminderSQLEnv {
	t.Helper()
	db := dbtest.NewSQLite(t)
	f := fixture.New(t, db)
	ctx := context.Background()
	user := vo.MustParseId(f.User(fixture.User{}))
	f.Account(fixture.Account{UserID: user.String(), Name: "Checking"})
	now := time.Date(2026, 12, 10, 20, 30, 0, 0, time.UTC)
	users := NewNotificationUsers(newTimezoneTestUserSvc(t, db), userrepo.NewRepo(db.Engine, db.TX))
	if _, _, err := users.UpdateNotifySettings(ctx, user, func(s model.NotifySettings) model.NotifySettings {
		s.Reminder, s.ReminderHour = true, 20
		return s
	}); err != nil {
		t.Fatal(err)
	}
	repo := notificationrepo.NewRepo(db.Engine, db.TX)
	dests := notificationrepo.NewDestinationRepo(db.Engine, db.TX)
	svc := appnotification.NewService(appnotification.Deps{
		Repo: failingResolve{Repository: repo, fail: failResolve}, Destinations: dests, Users: users,
		Transactions: NewNotificationTransactions(transactionrepo.NewRepo(db.Engine, db.TX), nil),
		Tx:           db.TX, Clock: reminderClock{now},
	})
	expires := time.Date(2026, 12, 10, 22, 0, 0, 0, time.UTC)
	activated := now.Add(-30 * time.Minute)
	n := &model.Notification{
		ID: vo.NewId(), UserID: user, Kind: model.NotificationKindDailyReminder, State: model.NotificationActive,
		DueAtKey: "2026-12-10", FirstSeenAt: activated, ActivatedAt: &activated, UpdatedAt: activated, ExpiresAt: &expires,
	}
	if ok, err := repo.InsertReminder(ctx, n); err != nil || !ok {
		t.Fatalf("insert reminder: %v %v", ok, err)
	}
	for _, chat := range []string{"5001", "5002"} {
		d := model.Destination{ID: vo.NewId(), UserID: user, Provider: model.ProviderTelegram, Address: chat,
			SenderInstanceID: "7", DisplayName: "Chat", ConnectedAt: activated}
		if err := dests.ConnectDestination(ctx, d, nil); err != nil {
			t.Fatal(err)
		}
		if err := repo.InsertDelivery(ctx, model.Delivery{NotificationID: n.ID, DestinationID: d.ID, Provider: d.Provider,
			Status: model.DeliveryPending, NextAttemptAt: activated}); err != nil {
			t.Fatal(err)
		}
	}
	return reminderSQLEnv{db: db, svc: svc, repo: repo, users: users, user: user, n: n.ID}
}

func (e reminderSQLEnv) state(t *testing.T) (model.NotificationState, []model.DeliveryStatus, bool) {
	t.Helper()
	ctx := context.Background()
	n, err := e.repo.Get(ctx, e.n)
	if err != nil {
		t.Fatal(err)
	}
	ds, err := e.repo.Deliveries(ctx, e.n)
	if err != nil {
		t.Fatal(err)
	}
	var statuses []model.DeliveryStatus
	for _, d := range ds {
		statuses = append(statuses, d.Status)
	}
	ns, err := e.users.NotifySettings(ctx, e.user)
	if err != nil {
		t.Fatal(err)
	}
	return n.State, statuses, ns.Reminder
}

func TestUpdateReminder_OffResolvesWithRealStores(t *testing.T) {
	e := newReminderSQLEnv(t, false)
	off := false
	if _, err := e.svc.UpdateReminder(context.Background(), e.user, vo.NewId(), model.UpdateReminderRequest{Reminder: &off}); err != nil {
		t.Fatal(err)
	}
	state, deliveries, on := e.state(t)
	if state != model.NotificationResolved || on || len(deliveries) != 2 ||
		deliveries[0] != model.DeliverySkipped || deliveries[1] != model.DeliverySkipped {
		t.Fatalf("state %s, deliveries %v, reminder on %v; want resolved, both skipped, off", state, deliveries, on)
	}
}

// A failure after the resolve rolls the settings write back with it: the two
// share one transaction.
func TestUpdateReminder_OffRollsBackTogether(t *testing.T) {
	e := newReminderSQLEnv(t, true)
	off := false
	if _, err := e.svc.UpdateReminder(context.Background(), e.user, vo.NewId(), model.UpdateReminderRequest{Reminder: &off}); !errors.Is(err, errResolve) {
		t.Fatalf("err = %v, want the injected failure", err)
	}
	state, deliveries, on := e.state(t)
	if state != model.NotificationActive || !on || len(deliveries) != 2 ||
		deliveries[0] != model.DeliveryPending || deliveries[1] != model.DeliveryPending {
		t.Fatalf("state %s, deliveries %v, reminder on %v; want everything as before", state, deliveries, on)
	}
}

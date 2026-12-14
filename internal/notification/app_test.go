package notification_test

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/notification"
	"github.com/econumo/econumo/internal/shared/datetime"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// sendEnv is an app env whose user has one Telegram chat and two push
// devices, so a delivered notification gets three deliveries.
type sendEnv struct {
	*appEnv
	push  *pushSender
	chat  tgLink
	token vo.Id
	now   time.Time
}

func newSendEnv(t *testing.T) *sendEnv {
	t.Helper()
	a := newAppEnv(t)
	p := &pushSender{}
	a.svc.AddSenderForTest(p)
	link := a.link()
	a.connectDevice(testPush, "phone")
	a.connectDevice(testPush, "laptop")
	now := a.at(2026, 12, 5, 10, 0)
	a.clock.t = now
	return &sendEnv{appEnv: a, push: p, chat: link, token: vo.NewId(), now: now.UTC()}
}

func (e *sendEnv) setAccess(send, dot bool, since *time.Time) {
	e.apps.mu.Lock()
	defer e.apps.mu.Unlock()
	e.apps.access = model.AppNotifyAccess{ApprovalID: e.approval, Send: send, Dot: dot, SendSince: since}
}

func (e *sendEnv) sendReq(req model.SendAppNotificationRequest) error {
	e.t.Helper()
	res, err := e.svc.SendAppNotification(e.ctx, e.user, e.app, e.token, req)
	if err == nil && res != (model.AppEmptyResult{}) {
		e.t.Fatalf("result = %+v, want empty", res)
	}
	return err
}

func (e *sendEnv) send(key, text string) {
	e.t.Helper()
	if err := e.sendReq(model.SendAppNotificationRequest{ID: key, Text: text}); err != nil {
		e.t.Fatalf("send %q: %v", key, err)
	}
}

func (e *sendEnv) clear(key string) {
	e.t.Helper()
	res, err := e.svc.ClearAppNotification(e.ctx, e.user, e.app, e.token, model.ClearAppNotificationRequest{ID: key})
	if err != nil || res != (model.AppEmptyResult{}) {
		e.t.Fatalf("clear %q = %+v, %v", key, res, err)
	}
}

// row is the user's row of the env's app under key, nil when there is none.
func (e *sendEnv) row(key string) *model.Notification {
	return e.rowOf(e.app, key)
}

func (e *sendEnv) rowOf(client vo.Id, key string) *model.Notification {
	e.t.Helper()
	n, err := e.repo.GetApp(e.ctx, e.user, client, key)
	var nf *errs.NotFoundError
	if errors.As(err, &nf) {
		return nil
	}
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *sendEnv) count(query string) int {
	e.t.Helper()
	var n int
	if err := e.db.Raw.QueryRowContext(e.ctx, query).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *sendEnv) appRows() int {
	return e.count("SELECT COUNT(*) FROM notifications WHERE kind = 'app'")
}

func (e *sendEnv) activeRows() int {
	return e.count("SELECT COUNT(*) FROM notifications WHERE kind = 'app' AND state = 'active'")
}

func (e *sendEnv) allDeliveries() int {
	return e.count("SELECT COUNT(*) FROM notification_deliveries")
}

type stored struct {
	client, approval vo.Id
	firstSeen        time.Time
	expires          time.Time
	dismissed        bool
	delivery         bool
}

// store inserts a row under key directly; zero fields take the env's app and
// approval, first seen a day ago and expiring in a week.
func (e *sendEnv) store(key string, s stored) vo.Id {
	e.t.Helper()
	if s.client.IsZero() {
		s.client = e.app
	}
	if s.approval.IsZero() {
		s.approval = e.approval
	}
	if s.firstSeen.IsZero() {
		s.firstSeen = e.now.AddDate(0, 0, -1)
	}
	if s.expires.IsZero() {
		s.expires = e.now.AddDate(0, 0, 7)
	}
	n := &model.Notification{
		ID: vo.NewId(), UserID: e.user, Kind: model.NotificationKindApp, State: model.NotificationActive,
		FirstSeenAt: s.firstSeen, ActivatedAt: &s.firstSeen, UpdatedAt: s.firstSeen,
		App: &model.AppNotificationFacts{ClientID: s.client, ApprovalID: s.approval, Key: key, Text: "old " + key, Path: "/old", ExpiresAt: s.expires},
	}
	if err := e.repo.InsertApp(e.ctx, n); err != nil {
		e.t.Fatal(err)
	}
	if s.delivery {
		if err := e.repo.InsertDelivery(e.ctx, model.Delivery{NotificationID: n.ID, DestinationID: e.chat.ID, Provider: model.ProviderTelegram, Status: model.DeliveryPending, NextAttemptAt: s.firstSeen}); err != nil {
			e.t.Fatal(err)
		}
	}
	if s.dismissed {
		e.dismiss(n.ID)
	}
	return n.ID
}

func (e *sendEnv) dismiss(id vo.Id) {
	e.t.Helper()
	if err := e.repo.Dismiss(e.ctx, id, e.now); err != nil {
		e.t.Fatal(err)
	}
}

func (e *sendEnv) wantDeliveries(id vo.Id, n int) []model.Delivery {
	e.t.Helper()
	ds := e.deliveries(id)
	if len(ds) != n {
		e.t.Fatalf("deliveries of %s = %+v, want %d", id, ds, n)
	}
	return ds
}

func (e *sendEnv) wantGone(id vo.Id) {
	e.t.Helper()
	var n int
	if err := e.db.Raw.QueryRowContext(e.ctx, e.db.Rebind("SELECT COUNT(*) FROM notifications WHERE id = ?"), id.String()).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	if n != 0 {
		e.t.Fatalf("row %s still stored", id)
	}
	e.wantDeliveries(id, 0)
}

func TestSend_StoresAndDelivers(t *testing.T) {
	e := newSendEnv(t)
	var calls []string
	e.users.onLock = func() { calls = append(calls, "user") }
	e.apps.onLock = func() { calls = append(calls, "app") }

	e.send("rent-2026-12", "Rent is due tomorrow")

	if fmt.Sprint(calls) != "[user app]" {
		t.Fatalf("locks = %v, want the user row first", calls)
	}
	if got := e.apps.locked[0]; !got[0].Equal(e.user) || !got[1].Equal(e.app) || !got[2].Equal(e.token) {
		t.Fatalf("LockForNotify(%v), want user, client, token", got)
	}
	n := e.row("rent-2026-12")
	if n == nil || n.State != model.NotificationActive || !n.App.ApprovalID.Equal(e.approval) ||
		n.App.Text != "Rent is due tomorrow" || n.App.Path != "" || !n.App.ExpiresAt.Equal(e.now.Add(7*24*time.Hour)) {
		t.Fatalf("row = %+v / %+v", n, n.App)
	}
	if !n.FirstSeenAt.Equal(e.now) || !n.ActivatedAt.Equal(e.now) || !n.UpdatedAt.Equal(e.now) {
		t.Fatalf("times = %v %v %v, want %v", n.FirstSeenAt, n.ActivatedAt, n.UpdatedAt, e.now)
	}
	for _, d := range e.wantDeliveries(n.ID, 3) {
		if d.Status != model.DeliveryPending || !d.NextAttemptAt.Equal(e.now) {
			t.Fatalf("delivery = %+v, want pending now", d)
		}
	}
}

func TestSend_KeepsTextAndPathAsGiven(t *testing.T) {
	e := newSendEnv(t)
	path, expires := "/bills/7?x=1", e.now.Add(48*time.Hour).UTC().Format(datetime.Layout)
	if err := e.sendReq(model.SendAppNotificationRequest{ID: " k ", Text: "  Rent  ", Path: &path, ExpiresAt: &expires}); err != nil {
		t.Fatal(err)
	}
	n := e.row(" k ")
	if n == nil || n.App.Text != "  Rent  " || n.App.Path != path || !n.App.ExpiresAt.Equal(e.now.Add(48*time.Hour)) {
		t.Fatalf("row = %+v", n)
	}
	if e.row("k") != nil {
		t.Fatal("the id was trimmed")
	}
}

func TestSend_SameIdUpdatesAndSendsNothingTwice(t *testing.T) {
	e := newSendEnv(t)
	e.send("k1", "first")
	first := e.row("k1")
	e.dispatch(e.now)
	for _, d := range e.wantDeliveries(first.ID, 3) {
		if d.Status != model.DeliverySent {
			t.Fatalf("delivery = %+v, want sent", d)
		}
	}

	e.clock.t = e.now.Add(time.Hour)
	path, expires := "/new", e.now.Add(72*time.Hour).UTC().Format(datetime.Layout)
	if err := e.sendReq(model.SendAppNotificationRequest{ID: "k1", Text: "second", Path: &path, ExpiresAt: &expires}); err != nil {
		t.Fatal(err)
	}
	n := e.row("k1")
	if !n.ID.Equal(first.ID) || !n.FirstSeenAt.Equal(first.FirstSeenAt) || !n.ActivatedAt.Equal(*first.ActivatedAt) {
		t.Fatalf("row = %+v, want the same row with its first times", n)
	}
	if n.App.Text != "second" || n.App.Path != "/new" || !n.App.ExpiresAt.Equal(e.now.Add(72*time.Hour)) || !n.UpdatedAt.Equal(e.now.Add(time.Hour)) {
		t.Fatalf("row = %+v / %+v", n, n.App)
	}
	for _, d := range e.wantDeliveries(n.ID, 3) {
		if d.Status != model.DeliverySent {
			t.Fatalf("delivery = %+v, want still sent", d)
		}
	}
	if e.allDeliveries() != 3 {
		t.Fatalf("deliveries = %d, want 3", e.allDeliveries())
	}
}

func TestSend_DismissedIdStaysDismissed(t *testing.T) {
	e := newSendEnv(t)
	expires := e.now.Add(2 * time.Hour).UTC().Format(datetime.Layout)
	if err := e.sendReq(model.SendAppNotificationRequest{ID: "k1", Text: "first", ExpiresAt: &expires}); err != nil {
		t.Fatal(err)
	}
	first := e.row("k1")
	e.dismiss(first.ID)
	before := e.allDeliveries()

	e.send("k1", "again")
	n := e.row("k1")
	if !n.ID.Equal(first.ID) || n.State != model.NotificationDismissed || n.App.Text != "first" {
		t.Fatalf("row = %+v / %+v, want the dismissed row unchanged", n, n.App)
	}
	if e.allDeliveries() != before {
		t.Fatalf("deliveries = %d, want %d", e.allDeliveries(), before)
	}

	e.clock.t = e.now.Add(2 * time.Hour)
	e.send("k1", "after expiry")
	n = e.row("k1")
	if n.ID.Equal(first.ID) || n.State != model.NotificationActive || n.App.Text != "after expiry" {
		t.Fatalf("row = %+v / %+v, want a fresh active row", n, n.App)
	}
	e.wantGone(first.ID)
	e.wantDeliveries(n.ID, 3)
}

func TestSend_Switches(t *testing.T) {
	e := newSendEnv(t)

	e.setAccess(false, true, nil)
	e.send("dot-only", "stored")
	if n := e.row("dot-only"); n == nil || n.State != model.NotificationActive {
		t.Fatalf("row = %+v, want stored", n)
	}

	e.setAccess(false, false, nil)
	e.send("both-off", "dropped")
	if e.row("both-off") != nil {
		t.Fatal("a send with both switches off was stored")
	}

	e.send("dot-only", "updated by a race")
	if n := e.row("dot-only"); n.App.Text != "updated by a race" {
		t.Fatalf("row = %+v, want updated", n.App)
	}
	if e.allDeliveries() != 0 {
		t.Fatalf("deliveries = %d, want 0", e.allDeliveries())
	}

	e.setAccess(true, false, nil)
	e.send("send-only", "delivered")
	e.wantDeliveries(e.row("send-only").ID, 3)
}

func TestSend_InTheSecondSendCameBack(t *testing.T) {
	e := newSendEnv(t)
	later, now := e.now.Add(time.Second), e.now

	e.setAccess(true, true, &later)
	e.send("k1", "stored only")
	e.wantDeliveries(e.row("k1").ID, 0)

	e.setAccess(true, true, &now)
	e.send("k2", "delivered")
	e.wantDeliveries(e.row("k2").ID, 3)

	e.setAccess(true, true, nil)
	e.send("k3", "delivered")
	e.wantDeliveries(e.row("k3").ID, 3)
}

func TestSend_EvictsTheOldestBeyondTwenty(t *testing.T) {
	e := newSendEnv(t)
	start := e.now.AddDate(0, 0, -25)
	dismissed := []vo.Id{
		e.store("d1", stored{firstSeen: start.Add(-time.Hour), dismissed: true, delivery: true}),
		e.store("d2", stored{firstSeen: start.Add(-time.Minute), dismissed: true}),
	}
	var active []vo.Id
	for i := range notification.AppNotificationsPerApp {
		active = append(active, e.store(fmt.Sprintf("a%02d", i), stored{firstSeen: start.AddDate(0, 0, i), delivery: true}))
	}

	e.send("new", "newest")

	if got := e.activeRows(); got != notification.AppNotificationsPerApp {
		t.Fatalf("active rows = %d, want %d", got, notification.AppNotificationsPerApp)
	}
	e.wantGone(active[0])
	for _, id := range active[1:] {
		e.wantDeliveries(id, 1)
	}
	for _, id := range dismissed {
		if n := e.get(id); n.State != model.NotificationDismissed {
			t.Fatalf("dismissed row = %+v", n)
		}
	}
	e.wantDeliveries(dismissed[0], 1)
	e.wantDeliveries(e.row("new").ID, 3)
}

func TestSend_AnExpiredRowNeverEvictsALiveOne(t *testing.T) {
	e := newSendEnv(t)
	day := func(d int) time.Time { return time.Date(2026, 11, d, 12, 0, 0, 0, time.UTC) }
	var live []vo.Id
	for d := 1; d <= 19; d++ {
		live = append(live, e.store(fmt.Sprintf("live%02d", d), stored{firstSeen: day(d), expires: e.now.AddDate(0, 0, 30), delivery: true}))
	}
	expired := e.store("expired", stored{firstSeen: day(20), expires: e.now, delivery: true})
	expiredDismissed := e.store("expired-dismissed", stored{firstSeen: day(21), expires: e.now.Add(-time.Hour), dismissed: true})

	e.send("new", "newest")

	e.wantGone(expired)
	e.wantGone(expiredDismissed)
	for _, id := range live {
		e.wantDeliveries(id, 1)
	}
	if got := e.activeRows(); got != 20 {
		t.Fatalf("active rows = %d, want 20", got)
	}
	if e.row("new") == nil {
		t.Fatal("the new row was not stored")
	}
}

func TestSend_ReplacesAnExpiredOrForeignGenerationRow(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  func(e *sendEnv) stored
	}{
		{name: "expired", row: func(e *sendEnv) stored { return stored{expires: e.now, delivery: true} }},
		{name: "another approval", row: func(e *sendEnv) stored { return stored{approval: vo.NewId(), delivery: true} }},
		{name: "dismissed under another approval", row: func(e *sendEnv) stored {
			return stored{approval: vo.NewId(), dismissed: true, delivery: true}
		}},
		{name: "expired and dismissed", row: func(e *sendEnv) stored {
			return stored{expires: e.now.Add(-time.Minute), dismissed: true, delivery: true}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newSendEnv(t)
			old := e.store("k1", tc.row(e))

			e.send("k1", "fresh")

			e.wantGone(old)
			n := e.row("k1")
			if n == nil || n.ID.Equal(old) || n.State != model.NotificationActive || n.App.Text != "fresh" || !n.App.ApprovalID.Equal(e.approval) {
				t.Fatalf("row = %+v", n)
			}
			e.wantDeliveries(n.ID, 3)
		})
	}
}

func TestSend_Expiry(t *testing.T) {
	e := newSendEnv(t)
	e.clock.t = e.clock.t.Add(500 * time.Millisecond)
	refused := map[string]string{
		"a second past 30 days": e.now.Add(notification.AppNotificationMaxLifetime + time.Second).UTC().Format(datetime.Layout),
		"now":                   e.now.UTC().Format(datetime.Layout),
		"in the past":           e.now.Add(-time.Hour).UTC().Format(datetime.Layout),
	}
	for name, at := range refused {
		err := e.sendReq(model.SendAppNotificationRequest{ID: "k", Text: "t", ExpiresAt: &at})
		var v *errs.ValidationError
		if !errors.As(err, &v) || len(v.Fields) != 1 || v.Fields[0].Key != "expiresAt" ||
			v.Fields[0].Message != "Expiry must be in the future and at most 30 days ahead" {
			t.Fatalf("%s: err = %#v", name, err)
		}
	}
	if e.appRows() != 0 || e.apps.lockCalls() != 0 {
		t.Fatalf("rows = %d, LockForNotify calls = %d, want none", e.appRows(), e.apps.lockCalls())
	}

	at := e.now.Add(notification.AppNotificationMaxLifetime).UTC().Format(datetime.Layout)
	if err := e.sendReq(model.SendAppNotificationRequest{ID: "k", Text: "t", ExpiresAt: &at}); err != nil {
		t.Fatal(err)
	}
	if n := e.row("k"); n == nil || !n.App.ExpiresAt.Equal(e.now.Add(notification.AppNotificationMaxLifetime)) {
		t.Fatalf("row = %+v", n)
	}
}

func TestSend_AccessRefusalStoresNothing(t *testing.T) {
	e := newSendEnv(t)
	for _, refusal := range []error{
		errs.NewUnauthorized("Invalid access token"),
		&errs.ValidationError{Msg: "This app isn't approved to send notifications.", MsgCode: errs.CodeAuthServerAppNotificationsNotApproved},
	} {
		e.apps.lockErr = refusal
		if err := e.sendReq(model.SendAppNotificationRequest{ID: "k", Text: "t"}); err != refusal {
			t.Fatalf("send err = %v, want %v unchanged", err, refusal)
		}
		if _, err := e.svc.ClearAppNotification(e.ctx, e.user, e.app, e.token, model.ClearAppNotificationRequest{ID: "k"}); err != refusal {
			t.Fatalf("clear err = %v, want %v unchanged", err, refusal)
		}
	}
	if e.appRows() != 0 || e.allDeliveries() != 0 {
		t.Fatalf("rows = %d, deliveries = %d, want none", e.appRows(), e.allDeliveries())
	}
}

func TestSendAndClear_WithoutAppFactsAnswerTheFrozen401(t *testing.T) {
	e := newSendEnv(t)
	svc := notification.NewService(notification.Deps{
		Repo: e.repo, Destinations: e.harness.tg.r, Users: e.users, Clock: e.clock, Tx: e.db.TX,
		Accounts: e.names, Transactions: e.names, Recurring: e.names,
	})
	_, sendErr := svc.SendAppNotification(e.ctx, e.user, e.app, e.token, model.SendAppNotificationRequest{ID: "k", Text: "t"})
	_, clearErr := svc.ClearAppNotification(e.ctx, e.user, e.app, e.token, model.ClearAppNotificationRequest{ID: "k"})
	for _, err := range []error{sendErr, clearErr} {
		var u *errs.UnauthorizedError
		if !errors.As(err, &u) || u.Msg != "Invalid access token" {
			t.Fatalf("err = %v, want the frozen 401", err)
		}
	}
	if e.appRows() != 0 {
		t.Fatalf("rows = %d, want none", e.appRows())
	}
}

func TestClear(t *testing.T) {
	e := newSendEnv(t)
	var calls []string
	e.users.onLock = func() { calls = append(calls, "user") }
	e.apps.onLock = func() { calls = append(calls, "app") }

	e.send("active", "a")
	active := e.row("active")
	e.clear("active")
	e.wantGone(active.ID)
	if fmt.Sprint(calls[len(calls)-2:]) != "[user app]" {
		t.Fatalf("locks = %v, want the user row first", calls)
	}
	if got := e.apps.locked[len(e.apps.locked)-1]; !got[0].Equal(e.user) || !got[1].Equal(e.app) || !got[2].Equal(e.token) {
		t.Fatalf("LockForNotify(%v), want user, client, token", got)
	}

	dismissed := e.store("dismissed", stored{dismissed: true, delivery: true})
	e.clear("dismissed")
	e.wantGone(dismissed)
	e.send("dismissed", "again")
	if n := e.row("dismissed"); n == nil || n.State != model.NotificationActive || n.App.Text != "again" {
		t.Fatalf("row = %+v, want a fresh active row", n)
	}

	expired := e.store("expired", stored{expires: e.now.Add(-time.Hour), delivery: true})
	e.clear("expired")
	e.wantGone(expired)

	e.clear("missing")

	other := vo.MustParseId(e.f.OAuthClient(fixture.OAuthClient{OwnerUserID: e.user.String()}))
	e.f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: e.user.String(), ClientID: other.String(), Origin: "https://other.example", Access: "read", Notifications: true, ApprovalID: vo.NewId().String()})
	foreign := e.store("shared-id", stored{client: other, delivery: true})
	e.send("shared-id", "mine")
	e.clear("shared-id")
	if e.row("shared-id") != nil {
		t.Fatal("the app's own row was not cleared")
	}
	if n := e.rowOf(other, "shared-id"); n == nil || !n.ID.Equal(foreign) {
		t.Fatalf("the other app's row = %+v, want untouched", n)
	}
	e.wantDeliveries(foreign, 1)
}

func TestClear_DoesNotRecallASentMessage(t *testing.T) {
	e := newSendEnv(t)
	e.send("k1", "sent")
	e.dispatch(e.now)
	attempts := e.push.attempts()
	if attempts != 2 {
		t.Fatalf("push attempts = %d, want 2", attempts)
	}
	e.clear("k1")
	e.dispatch(e.now.Add(time.Minute))
	if e.push.attempts() != attempts || e.row("k1") != nil || e.allDeliveries() != 0 {
		t.Fatalf("attempts = %d, row = %+v, deliveries = %d", e.push.attempts(), e.row("k1"), e.allDeliveries())
	}
}

func TestBothSwitchesOffThenOn_ADismissedIdCanBeSentAgain(t *testing.T) {
	for _, tc := range []struct {
		name      string
		send, dot bool
		fresh     bool
	}{
		{name: "both off", fresh: true},
		{name: "send off", dot: true},
		{name: "dot off", send: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newSendEnv(t)
			e.send("k1", "first")
			first := e.row("k1")
			e.dismiss(first.ID)

			e.setAccess(tc.send, tc.dot, nil)
			if !tc.send && !tc.dot {
				if err := e.svc.DeleteAppNotificationsForClient(e.ctx, e.app, &e.user); err != nil {
					t.Fatal(err)
				}
			}
			e.setAccess(true, true, nil)

			e.send("k1", "second")
			n := e.row("k1")
			if !tc.fresh {
				if !n.ID.Equal(first.ID) || n.State != model.NotificationDismissed || n.App.Text != "first" {
					t.Fatalf("row = %+v / %+v, want still dismissed", n, n.App)
				}
				return
			}
			if n.ID.Equal(first.ID) || n.State != model.NotificationActive || n.App.Text != "second" {
				t.Fatalf("row = %+v / %+v, want a fresh active row", n, n.App)
			}
			e.wantGone(first.ID)
			e.wantDeliveries(n.ID, 3)
		})
	}
}

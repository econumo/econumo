package authserver

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// switchesPort is the notification feature with an ordered log of what was
// asked of it and the waiting pairs it answers with.
type switchesPort struct {
	ops          []string
	waiting      []model.AppNotificationPair
	waitingCalls int
}

func (p *switchesPort) DeleteForClient(_ context.Context, clientID vo.Id, userID *vo.Id) error {
	user := "all"
	if userID != nil {
		user = userID.String()
	}
	p.ops = append(p.ops, fmt.Sprintf("delete %s %s", clientID, user))
	return nil
}

func (p *switchesPort) DeleteForUser(_ context.Context, userID vo.Id) error {
	p.ops = append(p.ops, "delete-user "+userID.String())
	return nil
}

func (p *switchesPort) SkipPending(_ context.Context, clientID, userID vo.Id) error {
	p.ops = append(p.ops, fmt.Sprintf("skip %s %s", clientID, userID))
	return nil
}

func (p *switchesPort) Waiting(context.Context, vo.Id, time.Time) ([]model.AppNotificationPair, error) {
	p.waitingCalls++
	return p.waiting, nil
}

// switches turns Status text off only with both others, so false, false is
// every switch off.
func switches(id vo.Id, send, dot bool) model.SetAppNotificationsRequest {
	return switches3(id, send, dot, send || dot)
}

func switches3(id vo.Id, send, dot, status bool) model.SetAppNotificationsRequest {
	return model.SetAppNotificationsRequest{ID: id.String(), Send: &send, Dot: &dot, Status: &status}
}

func (n notifyFixture) setSwitches(t *testing.T, send, dot bool) model.AppView {
	t.Helper()
	return n.setSwitches3(t, send, dot, send || dot)
}

func (n notifyFixture) setSwitches3(t *testing.T, send, dot, status bool) model.AppView {
	t.Helper()
	v, err := n.s.SetAppNotifySwitches(ctx, n.user, session, switches3(n.alerts, send, dot, status))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestSetAppNotifySwitches(t *testing.T) {
	n := newNotifyFixture(t)
	p := &switchesPort{}
	n.s.SetAppNotifications(p)
	skip := fmt.Sprintf("skip %s %s", n.alerts, n.user)
	del := fmt.Sprintf("delete %s %s", n.alerts, n.user)

	steps := []struct {
		send, dot, status bool
		ops               []string
	}{
		{true, true, true, nil},
		{false, true, true, []string{skip}},
		{true, false, false, nil},
		{false, false, true, []string{skip}},
		{false, false, false, []string{del}},
	}
	for _, st := range steps {
		p.ops = nil
		want := model.AppNotificationSettings{Send: st.send, Dot: st.dot, Status: st.status}
		v := n.setSwitches3(t, st.send, st.dot, st.status)
		if v.NotificationSettings != want || v.ID != n.alerts.String() {
			t.Fatalf("%+v: view %+v", want, v)
		}
		in := mustInstall(t, n.s, n.user, n.alerts)
		if in.NotifySwitches() != want {
			t.Fatalf("%+v: stored %+v", want, in.NotifySwitches())
		}
		if !slices.Equal(p.ops, st.ops) {
			t.Fatalf("%+v: port %v, want %v", want, p.ops, st.ops)
		}
		if in.Granted.Has(model.PermissionNotifications) != !want.AllOff() {
			t.Fatalf("%+v: granted %q", want, in.Granted)
		}
	}
	// Every switch off withdrew the permission: the switches answer as for an approval without it.
	if _, err := n.s.SetAppNotifySwitches(ctx, n.user, session, switches(n.alerts, true, true)); !hasCode(err, errs.CodeAuthServerAppNotificationsNotApproved) {
		t.Fatalf("after every switch off: %v", err)
	}
	n.setNotifications(t, true)

	p.ops = nil
	for name, token := range map[string]vo.Id{"personal token": vo.NewId(), "app token": n.token} {
		_, err := n.s.SetAppNotifySwitches(ctx, n.user, token, switches(n.alerts, false, false))
		if !isInvalidToken(err) {
			t.Errorf("%s: %v, want the frozen 401", name, err)
		}
	}
	if in := mustInstall(t, n.s, n.user, n.alerts); !in.NotifySend || !in.NotifyDot || len(p.ops) != 0 {
		t.Fatalf("a refused call changed something: %+v %v", in, p.ops)
	}

	notes := n.globalNotes(t)
	if _, err := n.s.SetAppNotifySwitches(ctx, n.user, session, switches(notes, false, false)); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("unapproved: %v", err)
	}
	if _, err := n.s.ApproveApp(ctx, n.user, session, approveReq(notes, notesApproval())); err != nil {
		t.Fatal(err)
	}
	p.ops = nil
	if _, err := n.s.SetAppNotifySwitches(ctx, n.user, session, switches(notes, false, false)); !hasCode(err, errs.CodeAuthServerAppNotificationsNotApproved) {
		t.Fatalf("approved without the notifications permission: %v", err)
	}
	if in := mustInstall(t, n.s, n.user, notes); !in.NotifySend || !in.NotifyDot || len(p.ops) != 0 {
		t.Fatalf("a refused call changed something: %+v %v", in, p.ops)
	}
	if _, err := n.s.UninstallApp(ctx, n.user, session, model.AppIDRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	p.ops = nil
	if _, err := n.s.SetAppNotifySwitches(ctx, n.user, session, switches(notes, false, false)); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("uninstalled: %v", err)
	}
	other := newUser(t, n.db, fixture.User{})
	foreign := n.installCalendar(t, other)
	for name, id := range map[string]vo.Id{"unknown": vo.NewId(), "foreign": foreign} {
		if _, err := n.s.SetAppNotifySwitches(ctx, n.user, session, switches(id, false, false)); !hasCode(err, errs.CodeAuthServerAppNotFound) {
			t.Errorf("%s: %v, want app_not_found", name, err)
		}
	}
	if len(p.ops) != 0 {
		t.Fatalf("a refused call reached the port: %v", p.ops)
	}
}

func TestSetAppNotifySwitches_SendSince(t *testing.T) {
	n := newNotifyFixture(t)
	clock := n.s.clock.(*fixedClock)
	t0 := mustInstall(t, n.s, n.user, n.alerts).NotifySendSince
	if t0 == nil || !t0.Equal(clock.t.Truncate(time.Second)) {
		t.Fatalf("approval bound %v", t0)
	}
	clock.t = time.Date(2026, 10, 3, 13, 0, 0, 700_000_000, time.UTC)
	next := time.Date(2026, 10, 3, 13, 0, 1, 0, time.UTC)
	steps := []struct {
		name      string
		send, dot bool
		want      time.Time
	}{
		{"on to on, dot changed", true, false, *t0},
		{"on to off", false, true, *t0},
		{"off to on", true, true, next},
		{"on to off again", false, true, next},
		{"off to off", false, true, next},
	}
	for i, st := range steps {
		if i == 4 {
			clock.Advance(time.Hour)
		}
		n.setSwitches(t, st.send, st.dot)
		if got := mustInstall(t, n.s, n.user, n.alerts).NotifySendSince; got == nil || !got.Equal(st.want) {
			t.Fatalf("%s: since %v, want %v", st.name, got, st.want)
		}
	}
}

func TestSetAppNotificationsRequest_Validate(t *testing.T) {
	yes := true
	id := vo.NewId().String()
	cases := []struct {
		name string
		req  model.SetAppNotificationsRequest
		key  string
		msg  string
	}{
		{"missing send", model.SetAppNotificationsRequest{ID: id, Dot: &yes}, "send", "Send and dot are required"},
		{"missing dot", model.SetAppNotificationsRequest{ID: id, Send: &yes}, "send", "Send and dot are required"},
		{"bad id", model.SetAppNotificationsRequest{ID: "nope", Send: &yes, Dot: &yes}, "id", "This value is not a valid UUID."},
		{"blank id", model.SetAppNotificationsRequest{Send: &yes, Dot: &yes}, "id", "This value should not be blank."},
	}
	for _, c := range cases {
		v, ok := errs.AsValidation(c.req.Validate())
		if !ok || len(v.Fields) != 1 || v.Fields[0].Key != c.key || v.Fields[0].Message != c.msg {
			t.Errorf("%s: %+v", c.name, v)
		}
	}
	if err := (model.SetAppNotificationsRequest{ID: id, Send: &yes, Dot: new(bool)}).Validate(); err != nil {
		t.Fatalf("valid request: %v", err)
	}
}

func TestNewApprovalStartsWithBothSwitchesOn(t *testing.T) {
	n := newNotifyFixture(t)
	n.setSwitches(t, false, false)
	if _, err := n.s.UninstallApp(ctx, n.user, session, model.AppIDRequest{ID: n.alerts.String()}); err != nil {
		t.Fatal(err)
	}
	if _, err := n.s.InstallApp(ctx, n.user, session, model.InstallAppRequest{ID: n.alerts.String()}); err != nil {
		t.Fatal(err)
	}
	v, err := n.s.ApproveApp(ctx, n.user, session, alertsApproval(n.alerts, true))
	if err != nil {
		t.Fatal(err)
	}
	if v.NotificationSettings != (model.AppNotificationSettings{Send: true, Dot: true, Status: true}) || !v.IsApproved {
		t.Fatalf("view %+v", v)
	}
	if in := mustInstall(t, n.s, n.user, n.alerts); !in.NotifySend || !in.NotifyDot || !in.NotifyStatus {
		t.Fatalf("stored %+v", in)
	}
}

func listDot(t *testing.T, n notifyFixture, id vo.Id) (listed, dot bool) {
	t.Helper()
	views, err := n.s.ListUserApps(ctx, n.user, session)
	if err != nil {
		t.Fatal(err)
	}
	v := viewByID(views, id)
	if v == nil {
		return false, false
	}
	return true, v.HasNotifications
}

func TestHasNotifications(t *testing.T) {
	type rig struct {
		notifyFixture
		port *switchesPort
		app  vo.Id
	}
	cases := []struct {
		name  string
		setup func(t *testing.T, r *rig)
		want  bool
	}{
		{"everything in place", func(*testing.T, *rig) {}, true},
		{"dot switch off", func(t *testing.T, r *rig) { r.setSwitches(t, true, false) }, false},
		{"send switch off, dot on", func(t *testing.T, r *rig) { r.setSwitches(t, false, true) }, true},
		{"the Inbox switch off", func(t *testing.T, r *rig) {
			off := "0"
			fixture.New(t, r.db).Option(r.user.String(), model.OptionNotifyInbox, &off)
		}, true},
		{"a pair of another approval", func(t *testing.T, r *rig) {
			r.port.waiting = []model.AppNotificationPair{{ClientID: r.app, ApprovalID: vo.NewId()}}
		}, false},
		{"the only grant revoked", func(t *testing.T, r *rig) {
			if _, err := r.s.repo.RevokeGrant(ctx, r.grant, r.s.clock.Now()); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"the only grant expired", func(t *testing.T, r *rig) {
			r.s.clock.(*fixedClock).Advance(GrantIdleTTL)
		}, false},
		{"a live grant beside a revoked one", func(t *testing.T, r *rig) {
			if _, err := r.s.repo.RevokeGrant(ctx, r.grant, r.s.clock.Now()); err != nil {
				t.Fatal(err)
			}
			r.oauthToken(t, r.user, r.app)
		}, true},
		{"Send turned off and on after the row was stored", func(t *testing.T, r *rig) {
			r.setSwitches(t, false, true)
			r.s.clock.(*fixedClock).Advance(time.Minute)
			r.setSwitches(t, true, true)
		}, true},
		{"no pair", func(t *testing.T, r *rig) { r.port.waiting = nil }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := rig{notifyFixture: newNotifyFixture(t), port: &switchesPort{}}
			r.app = r.alerts
			r.s.SetAppNotifications(r.port)
			r.port.waiting = []model.AppNotificationPair{{ClientID: r.app, ApprovalID: *mustInstall(t, r.s, r.user, r.app).ApprovalID}}
			c.setup(t, &r)
			listed, dot := listDot(t, r.notifyFixture, r.app)
			if !listed || dot != c.want {
				t.Fatalf("listed %v, hasNotifications %v, want %v", listed, dot, c.want)
			}
			in := mustInstall(t, r.s, r.user, r.app)
			v, err := r.s.SetAppNotifySwitches(ctx, r.user, session, switches(r.app, in.NotifySend, in.NotifyDot))
			if err != nil {
				t.Fatal(err)
			}
			if v.HasNotifications != c.want {
				t.Fatalf("the switches' view says %v, the list %v", v.HasNotifications, c.want)
			}
		})
	}

	t.Run("approved without the acknowledgement", func(t *testing.T) {
		a := newAppsFixture(t)
		alerts := a.globalAlerts(t)
		if _, err := a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, false)); err != nil {
			t.Fatal(err)
		}
		n := notifyFixture{appsFixture: a, alerts: alerts}
		n.grant, n.token = n.oauthToken(t, a.user, alerts)
		p := &switchesPort{waiting: []model.AppNotificationPair{{ClientID: alerts, ApprovalID: *mustInstall(t, a.s, a.user, alerts).ApprovalID}}}
		a.s.SetAppNotifications(p)
		if listed, dot := listDot(t, n, alerts); !listed || dot {
			t.Fatalf("listed %v, hasNotifications %v", listed, dot)
		}
		if p.waitingCalls != 0 {
			t.Fatalf("the port was asked %d times for a user with no notifying app", p.waitingCalls)
		}
	})

	t.Run("an inert app is not listed", func(t *testing.T) {
		n := newNotifyFixture(t)
		ping := n.userPing(t)
		n.oauthToken(t, n.user, ping)
		p := &switchesPort{waiting: []model.AppNotificationPair{
			{ClientID: ping, ApprovalID: *mustInstall(t, n.s, n.user, ping).ApprovalID},
		}}
		n.s.SetAppNotifications(p)
		if listed, dot := listDot(t, n, ping); !listed || !dot {
			t.Fatalf("before: listed %v, hasNotifications %v", listed, dot)
		}
		n.s.SetUserInstall(false)
		if listed, _ := listDot(t, n, ping); listed {
			t.Fatal("an inert app is listed")
		}
	})

	t.Run("no notifying app never asks the port", func(t *testing.T) {
		a := newAppsFixture(t)
		notes := a.globalNotes(t)
		if _, err := a.s.ApproveApp(ctx, a.user, session, approveReq(notes, notesApproval())); err != nil {
			t.Fatal(err)
		}
		p := &switchesPort{}
		a.s.SetAppNotifications(p)
		views, err := a.s.ListUserApps(ctx, a.user, session)
		if err != nil {
			t.Fatal(err)
		}
		if v := viewByID(views, notes); v == nil || v.HasNotifications ||
			v.NotificationSettings != (model.AppNotificationSettings{Send: true, Dot: true, Status: true}) {
			t.Fatalf("view %+v", v)
		}
		if p.waitingCalls != 0 {
			t.Fatalf("the port was asked %d times", p.waitingCalls)
		}
	})
}

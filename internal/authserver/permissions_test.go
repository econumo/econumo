package authserver

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func alertsPermissions(id vo.Id, grant ...string) model.SetAppPermissionsRequest {
	return model.SetAppPermissionsRequest{ID: id.String(), Permissions: []string{"read", "notifications"}, Grant: append([]string{}, grant...)}
}

func (n notifyFixture) setPermissions(t *testing.T, grant ...string) model.AppView {
	t.Helper()
	v, err := n.s.SetAppPermissions(ctx, n.user, session, alertsPermissions(n.alerts, grant...))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The app's token reaches the request gate as current, with the set it has now.
func (n notifyFixture) tokenGrants(t *testing.T) model.PermissionSet {
	t.Helper()
	g, err := n.s.GrantApp(ctx, n.grant)
	if err != nil || !g.Live || !g.Current {
		t.Fatalf("the app's grant: %+v %v", g, err)
	}
	return g.Granted
}

func TestSetAppPermissions_KeepsTheApproval(t *testing.T) {
	n := newNotifyFixture(t)
	p := &switchesPort{}
	n.s.SetAppNotifications(p)
	approval := *mustInstall(t, n.s, n.user, n.alerts).ApprovalID
	del := fmt.Sprintf("delete %s %s", n.alerts, n.user)

	v := n.setPermissions(t)
	if grantsNotifications(&v) || !v.IsApproved {
		t.Fatalf("withdrawn: view %+v", v)
	}
	in := mustInstall(t, n.s, n.user, n.alerts)
	if !in.ApprovalID.Equal(approval) || in.Granted != model.NewPermissionSet(model.PermissionRead) {
		t.Fatalf("withdrawn: stored %+v", in)
	}
	if got := n.tokenGrants(t); got != model.NewPermissionSet(model.PermissionRead) {
		t.Fatalf("withdrawn: the token grants %q", got)
	}
	if !slices.Equal(p.ops, []string{del}) {
		t.Fatalf("withdrawn: port %v, want the app's notifications deleted", p.ops)
	}

	p.ops = nil
	v = n.setPermissions(t, "notifications")
	if !grantsNotifications(&v) {
		t.Fatalf("granted: view %+v", v)
	}
	if in := mustInstall(t, n.s, n.user, n.alerts); !in.ApprovalID.Equal(approval) || !in.Granted.Has(model.PermissionNotifications) {
		t.Fatalf("granted: stored %+v", in)
	}
	if got := n.tokenGrants(t); !got.Has(model.PermissionNotifications) {
		t.Fatalf("granted: the token grants %q", got)
	}
	if len(p.ops) != 0 {
		t.Fatalf("granting reached the port: %v", p.ops)
	}

	// The same set again writes nothing.
	n.s.clock.(*fixedClock).Advance(time.Hour)
	before := mustInstall(t, n.s, n.user, n.alerts)
	n.setPermissions(t, "notifications")
	if after := mustInstall(t, n.s, n.user, n.alerts); !after.UpdatedAt.Equal(before.UpdatedAt) || len(p.ops) != 0 {
		t.Fatalf("a no-op wrote: %v -> %v, port %v", before.UpdatedAt, after.UpdatedAt, p.ops)
	}
}

func TestSetAppPermissions_GrantAgainTurnsTheSwitchesOn(t *testing.T) {
	n := newNotifyFixture(t)
	clock := n.s.clock.(*fixedClock)
	n.setSwitches(t, false, false)
	first := mustInstall(t, n.s, n.user, n.alerts).NotifySendSince
	n.setPermissions(t)
	if in := mustInstall(t, n.s, n.user, n.alerts); in.NotifySend || in.NotifyDot || !sameSecond(in.NotifySendSince, first) {
		t.Fatalf("withdrawing changed the switches: %+v", in)
	}
	clock.t = time.Date(2026, 10, 3, 15, 0, 0, 700_000_000, time.UTC)
	v := n.setPermissions(t, "notifications")
	if v.NotificationSettings != (model.AppNotificationSettings{Send: true, Dot: true}) {
		t.Fatalf("view %+v", v)
	}
	in := mustInstall(t, n.s, n.user, n.alerts)
	want := time.Date(2026, 10, 3, 15, 0, 1, 0, time.UTC)
	if !in.NotifySend || !in.NotifyDot || in.NotifySendSince == nil || !in.NotifySendSince.Equal(want) {
		t.Fatalf("granted again: %+v, since %v, want %v", in, in.NotifySendSince, want)
	}
}

func TestSetAppPermissions_Refusals(t *testing.T) {
	n := newNotifyFixture(t)
	p := &switchesPort{}
	n.s.SetAppNotifications(p)
	approval := *mustInstall(t, n.s, n.user, n.alerts).ApprovalID
	unchanged := func(name string) {
		t.Helper()
		in := mustInstall(t, n.s, n.user, n.alerts)
		if !in.ApprovalID.Equal(approval) || !in.Granted.Has(model.PermissionNotifications) || len(p.ops) != 0 {
			t.Fatalf("%s changed something: %+v %v", name, in, p.ops)
		}
	}

	for name, token := range map[string]vo.Id{"personal token": vo.NewId(), "app token": n.token} {
		if _, err := n.s.SetAppPermissions(ctx, n.user, token, alertsPermissions(n.alerts)); !isInvalidToken(err) {
			t.Errorf("%s: %v, want the frozen 401", name, err)
		}
		unchanged(name)
	}

	stale := model.SetAppPermissionsRequest{ID: n.alerts.String(), Permissions: []string{"read"}, Grant: []string{}}
	if _, err := n.s.SetAppPermissions(ctx, n.user, session, stale); !hasCode(err, errs.CodeAuthServerManifestChanged) {
		t.Fatalf("stale permissions: %v", err)
	}
	unchanged("stale permissions")

	for _, grant := range [][]string{{"read"}, {"write"}, {"bogus"}} {
		_, err := n.s.SetAppPermissions(ctx, n.user, session, alertsPermissions(n.alerts, grant...))
		if v, ok := errs.AsValidation(err); !ok || len(v.Fields) != 1 || v.Fields[0].Key != "grant" {
			t.Fatalf("grant %v: %v", grant, err)
		}
		unchanged(fmt.Sprint("grant ", grant))
	}

	notes := n.globalNotes(t)
	notesReq := model.SetAppPermissionsRequest{ID: notes.String(), Permissions: []string{"read", "write", "import"}, Grant: []string{}}
	if _, err := n.s.SetAppPermissions(ctx, n.user, session, notesReq); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("unapproved: %v", err)
	}
	if in := n.install(t, n.user, notes); in != nil {
		t.Fatalf("an unapproved app got a row: %+v", in)
	}
	if _, err := n.s.SetAppPermissions(ctx, n.user, session, alertsPermissions(vo.NewId())); !hasCode(err, errs.CodeAuthServerAppNotFound) {
		t.Fatalf("unknown app: %v", err)
	}
}

// A manifest change clears the approval; the list the screen showed before it
// is stale, and the answer says so rather than that the app is unapproved.
func TestSetAppPermissions_ManifestChangedBeforeUnapproved(t *testing.T) {
	n := newNotifyFixture(t)
	n.f.serve(alertsOrigin, notesManifest("Alerts", true, true), nil)
	if _, err := n.s.RefreshApp(ctx, n.alerts); err != nil {
		t.Fatal(err)
	}
	if v := n.viewOf(t, n.user, n.alerts); v == nil || v.IsApproved {
		t.Fatalf("the manifest change kept the approval: %+v", v)
	}
	if _, err := n.s.SetAppPermissions(ctx, n.user, session, alertsPermissions(n.alerts)); !hasCode(err, errs.CodeAuthServerManifestChanged) {
		t.Fatalf("the list from before the change: %v", err)
	}
	current := model.SetAppPermissionsRequest{ID: n.alerts.String(), Permissions: []string{"read", "write", "import", "notifications"}}
	if _, err := n.s.SetAppPermissions(ctx, n.user, session, current); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("the current list of an unapproved app: %v", err)
	}
}

func TestSetAppPermissions_MaterializesTheOperatorApproval(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.preinstalledNotes(t, true, false)
	if in := a.install(t, a.user, notes); in != nil {
		t.Fatalf("a row before the first use: %+v", in)
	}
	req := model.SetAppPermissionsRequest{ID: notes.String(), Permissions: []string{"read", "write", "import", "notifications"},
		Grant: []string{"notifications"}}
	v, err := a.s.SetAppPermissions(ctx, a.user, session, req)
	if err != nil {
		t.Fatal(err)
	}
	if !v.IsApproved || !v.ApprovedByOperator || !grantsNotifications(&v) {
		t.Fatalf("view %+v", v)
	}
	in := a.install(t, a.user, notes)
	if in == nil || !in.ApprovedByOperator || in.ApprovalID == nil || !in.Granted.Has(model.PermissionNotifications) ||
		!in.NotifySend || !in.NotifyDot {
		t.Fatalf("stored %+v", in)
	}
}

func TestSetAppPermissionsRequest_Validate(t *testing.T) {
	cases := []struct {
		name string
		req  model.SetAppPermissionsRequest
		msg  string
	}{
		{"blank id", model.SetAppPermissionsRequest{}, "This value should not be blank."},
		{"bad id", model.SetAppPermissionsRequest{ID: "nope"}, "This value is not a valid UUID."},
	}
	for _, c := range cases {
		v, ok := errs.AsValidation(c.req.Validate())
		if !ok || len(v.Fields) != 1 || v.Fields[0].Key != "id" || v.Fields[0].Message != c.msg {
			t.Errorf("%s: %+v", c.name, v)
		}
	}
	if err := (model.SetAppPermissionsRequest{ID: vo.NewId().String()}).Validate(); err != nil {
		t.Fatalf("valid request: %v", err)
	}
}

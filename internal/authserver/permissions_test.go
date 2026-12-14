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

func switchReq(id vo.Id, shown []string, permission string, on bool) model.SetAppPermissionsRequest {
	return model.SetAppPermissionsRequest{ID: id.String(), Permissions: shown, Permission: permission, On: &on}
}

func alertsSwitch(id vo.Id, on bool) model.SetAppPermissionsRequest {
	return switchReq(id, []string{"read", "notifications"}, "notifications", on)
}

func (n notifyFixture) setNotifications(t *testing.T, on bool) model.AppView {
	t.Helper()
	v, err := n.s.SetAppPermissions(ctx, n.user, session, alertsSwitch(n.alerts, on))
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

func isFieldError(err error, key string) bool {
	v, ok := errs.AsValidation(err)
	return ok && len(v.Fields) == 1 && v.Fields[0].Key == key
}

func TestSetAppPermissions_KeepsTheApproval(t *testing.T) {
	n := newNotifyFixture(t)
	p := &switchesPort{}
	n.s.SetAppNotifications(p)
	approval := *mustInstall(t, n.s, n.user, n.alerts).ApprovalID
	del := fmt.Sprintf("delete %s %s", n.alerts, n.user)

	v := n.setNotifications(t, false)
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
	v = n.setNotifications(t, true)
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

	// The same state again writes nothing.
	n.s.clock.(*fixedClock).Advance(time.Hour)
	before := mustInstall(t, n.s, n.user, n.alerts)
	n.setNotifications(t, true)
	if after := mustInstall(t, n.s, n.user, n.alerts); !after.UpdatedAt.Equal(before.UpdatedAt) || len(p.ops) != 0 {
		t.Fatalf("a no-op wrote: %v -> %v, port %v", before.UpdatedAt, after.UpdatedAt, p.ops)
	}
}

func TestSetAppPermissions_GrantAgainTurnsTheSwitchesOn(t *testing.T) {
	n := newNotifyFixture(t)
	clock := n.s.clock.(*fixedClock)
	n.setSwitches(t, false, false)
	first := mustInstall(t, n.s, n.user, n.alerts).NotifySendSince
	n.setNotifications(t, false)
	if in := mustInstall(t, n.s, n.user, n.alerts); in.NotifySend || in.NotifyDot || !sameSecond(in.NotifySendSince, first) {
		t.Fatalf("withdrawing changed the switches: %+v", in)
	}
	clock.t = time.Date(2026, 10, 3, 15, 0, 0, 700_000_000, time.UTC)
	v := n.setNotifications(t, true)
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
		if _, err := n.s.SetAppPermissions(ctx, n.user, token, alertsSwitch(n.alerts, false)); !isInvalidToken(err) {
			t.Errorf("%s: %v, want the frozen 401", name, err)
		}
		unchanged(name)
	}

	stale := switchReq(n.alerts, []string{"read"}, "notifications", false)
	if _, err := n.s.SetAppPermissions(ctx, n.user, session, stale); !hasCode(err, errs.CodeAuthServerManifestChanged) {
		t.Fatalf("stale permissions: %v", err)
	}
	unchanged("stale permissions")

	// A direct call bypasses Validate: a required name is refused, never removed.
	for _, name := range []string{"read", "write", "bogus", "", "ai"} {
		_, err := n.s.SetAppPermissions(ctx, n.user, session, switchReq(n.alerts, []string{"read", "notifications"}, name, false))
		if !isFieldError(err, "permission") {
			t.Fatalf("permission %q: %v", name, err)
		}
		unchanged(fmt.Sprintf("permission %q", name))
	}
	noState := model.SetAppPermissionsRequest{ID: n.alerts.String(), Permissions: []string{"read", "notifications"}, Permission: "notifications"}
	if _, err := n.s.SetAppPermissions(ctx, n.user, session, noState); !isFieldError(err, "on") {
		t.Fatalf("on missing: %v", err)
	}
	unchanged("on missing")

	notes := n.globalNotes(t)
	notesReq := switchReq(notes, []string{"read", "write", "import"}, "notifications", true)
	if _, err := n.s.SetAppPermissions(ctx, n.user, session, notesReq); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("unapproved: %v", err)
	}
	if in := n.install(t, n.user, notes); in != nil {
		t.Fatalf("an unapproved app got a row: %+v", in)
	}
	if _, err := n.s.SetAppPermissions(ctx, n.user, session, alertsSwitch(vo.NewId(), false)); !hasCode(err, errs.CodeAuthServerAppNotFound) {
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
	if _, err := n.s.SetAppPermissions(ctx, n.user, session, alertsSwitch(n.alerts, false)); !hasCode(err, errs.CodeAuthServerManifestChanged) {
		t.Fatalf("the list from before the change: %v", err)
	}
	current := switchReq(n.alerts, []string{"read", "write", "import", "notifications"}, "notifications", false)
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
	req := switchReq(notes, []string{"read", "write", "import", "notifications"}, "notifications", true)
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

const assistantOrigin = "https://assistant.example.test"

var assistantAsks = []string{"read", "notifications", "ai"}

// globalAssistant registers the operator's Assistant app, which asks for
// notifications and ai, and approves it for the user with both granted.
func (n notifyFixture) globalAssistant(t *testing.T) vo.Id {
	t.Helper()
	n.f.serve(assistantOrigin, model.AppManifest{Version: 1, Name: "Assistant", Permissions: assistantAsks, Page: "/"}, nil)
	c, _, err := n.s.RegisterEmbeddableApp(ctx, "Assistant", assistantOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	req := model.ApproveAppRequest{ID: c.ID.String(), Origin: assistantOrigin, Permissions: assistantAsks, Grant: []string{"notifications", "ai"}}
	if _, err := n.s.ApproveApp(ctx, n.user, session, req); err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func TestSetAppPermissions_ChangesOnlyTheNamedPermission(t *testing.T) {
	n := newNotifyFixture(t)
	assistant := n.globalAssistant(t)
	approval := *mustInstall(t, n.s, n.user, assistant).ApprovalID
	for i, step := range []struct {
		name string
		on   bool
		want model.PermissionSet
	}{
		{"ai", false, "notifications read"},
		{"notifications", false, "read"},
		{"notifications", true, "notifications read"},
	} {
		if _, err := n.s.SetAppPermissions(ctx, n.user, session, switchReq(assistant, assistantAsks, step.name, step.on)); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		in := mustInstall(t, n.s, n.user, assistant)
		if in.Granted != step.want || !in.ApprovalID.Equal(approval) {
			t.Fatalf("step %d: %+v, want granted %q under the same approval", i, in, step.want)
		}
	}
}

func TestSetAppPermissions_AIDoesNotTouchNotifications(t *testing.T) {
	n := newNotifyFixture(t)
	assistant := n.globalAssistant(t)
	p := &switchesPort{}
	n.s.SetAppNotifications(p)
	on := false
	if _, err := n.s.SetAppNotifySwitches(ctx, n.user, session, model.SetAppNotificationsRequest{ID: assistant.String(), Send: &on, Dot: &on}); err != nil {
		t.Fatal(err)
	}
	p.ops = nil
	before := mustInstall(t, n.s, n.user, assistant)
	n.s.clock.(*fixedClock).Advance(time.Hour)
	for _, state := range []bool{false, true} {
		if _, err := n.s.SetAppPermissions(ctx, n.user, session, switchReq(assistant, assistantAsks, "ai", state)); err != nil {
			t.Fatal(err)
		}
		in := mustInstall(t, n.s, n.user, assistant)
		if in.Granted.Has(model.PermissionAI) != state || !in.Granted.Has(model.PermissionNotifications) ||
			in.NotifySend || in.NotifyDot || !sameSecond(in.NotifySendSince, before.NotifySendSince) || len(p.ops) != 0 {
			t.Fatalf("ai %v: %+v, port %v", state, in, p.ops)
		}
	}
}

func TestSetAppPermissionsRequest_Validate(t *testing.T) {
	on := true
	cases := []struct {
		name string
		req  model.SetAppPermissionsRequest
		msg  string
	}{
		{"blank id", model.SetAppPermissionsRequest{Permission: "notifications", On: &on}, "This value should not be blank."},
		{"bad id", model.SetAppPermissionsRequest{ID: "nope", Permission: "notifications", On: &on}, "This value is not a valid UUID."},
	}
	for _, c := range cases {
		v, ok := errs.AsValidation(c.req.Validate())
		if !ok || len(v.Fields) != 1 || v.Fields[0].Key != "id" || v.Fields[0].Message != c.msg {
			t.Errorf("%s: %+v", c.name, v)
		}
	}
	if err := (model.SetAppPermissionsRequest{ID: vo.NewId().String(), Permission: "ai", On: &on}).Validate(); err != nil {
		t.Fatalf("valid request: %v", err)
	}
}

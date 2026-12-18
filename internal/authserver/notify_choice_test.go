package authserver

import (
	"fmt"
	"slices"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func isNotifyChoiceRefusal(err error) bool {
	v, ok := errs.AsValidation(err)
	return ok && len(v.Fields) == 1 && v.Fields[0].Key == "notify" && v.Fields[0].Code == errs.CodeInvalidChoice
}

func wantSwitches(t *testing.T, s *Service, user, client vo.Id, send, dot bool) {
	t.Helper()
	in := mustInstall(t, s, user, client)
	if !in.Granted.Has(model.PermissionNotifications) || in.NotifySend != send || in.NotifyDot != dot {
		t.Fatalf("stored %+v, want notifications granted with send %v dot %v", in, send, dot)
	}
}

func TestApproveApp_StoresTheNotifyChoiceWithTheGrant(t *testing.T) {
	for _, c := range []model.AppNotifyChoice{{Send: false, Dot: true}, {Send: true, Dot: false}, {Send: true, Dot: true}} {
		a := newAppsFixture(t)
		alerts := a.globalAlerts(t)
		req := alertsApproval(alerts, true)
		req.Notify = &c
		v, err := approveApp(t, a.s, a.user, session, req)
		if err != nil {
			t.Fatal(err)
		}
		if v.NotificationSettings != (model.AppNotificationSettings{Send: c.Send, Dot: c.Dot, Status: true}) {
			t.Fatalf("%+v: view %+v", c, v.NotificationSettings)
		}
		wantSwitches(t, a.s, a.user, alerts, c.Send, c.Dot)
	}
}

func TestApproveApp_NotifyWithoutTheGrantIsIgnored(t *testing.T) {
	a := newAppsFixture(t)
	alerts := a.globalAlerts(t)
	req := alertsApproval(alerts, false)
	req.Notify = &model.AppNotifyChoice{Send: false, Dot: true}
	if _, err := approveApp(t, a.s, a.user, session, req); err != nil {
		t.Fatal(err)
	}
	if in := mustInstall(t, a.s, a.user, alerts); in.Granted.Has(model.PermissionNotifications) || !in.NotifySend || !in.NotifyDot {
		t.Fatalf("stored %+v", in)
	}
}

func TestNotifyChoice_BothOffIsRefused(t *testing.T) {
	a := newAppsFixture(t)
	alerts := a.globalAlerts(t)
	off := &model.AppNotifyChoice{}
	req := alertsApproval(alerts, true)
	req.Notify = off
	if err := req.Validate(); !isNotifyChoiceRefusal(err) {
		t.Fatalf("approve Validate: %v", err)
	}
	if _, err := approveApp(t, a.s, a.user, session, req); !isNotifyChoiceRefusal(err) {
		t.Fatalf("approve: %v", err)
	}
	if in, err := a.s.repo.GetInstall(ctx, a.user, alerts); err != nil || in.State != model.AppInstallConsentRequired {
		t.Fatalf("a refused approval changed the install: %+v %v", in, err)
	}
	install := model.InstallAppRequest{URL: pingOrigin, Permissions: []string{"read", "notifications"}, Grant: []string{"notifications"}, Notify: off}
	if err := install.Validate(); !isNotifyChoiceRefusal(err) {
		t.Fatalf("install Validate: %v", err)
	}
	if _, err := a.s.InstallApp(ctx, a.user, session, install); !isNotifyChoiceRefusal(err) {
		t.Fatalf("install: %v", err)
	}
	sw := alertsSwitch(alerts, true)
	sw.Notify = off
	if err := sw.Validate(); !isNotifyChoiceRefusal(err) {
		t.Fatalf("set-app-permissions Validate: %v", err)
	}
	if _, err := a.s.SetAppPermissions(ctx, a.user, session, sw); !isNotifyChoiceRefusal(err) {
		t.Fatalf("set-app-permissions: %v", err)
	}
}

func TestInstallApp_StoresTheNotifyChoiceWithTheGrant(t *testing.T) {
	n := newNotifyFixture(t)
	n.f.serve(pingOrigin, notesManifest("Ping", false, true), nil)
	v, err := n.s.InstallApp(ctx, n.user, session, model.InstallAppRequest{URL: pingOrigin, Permissions: []string{"read", "notifications"},
		Grant: []string{"notifications"}, Notify: &model.AppNotifyChoice{Send: false, Dot: true}})
	if err != nil {
		t.Fatal(err)
	}
	wantSwitches(t, n.s, n.user, vo.MustParseId(v.ID), false, true)
}

func TestSetAppPermissions_GrantStoresTheNotifyChoice(t *testing.T) {
	n := newNotifyFixture(t)
	n.setNotifications(t, false)
	req := alertsSwitch(n.alerts, true)
	req.Notify = &model.AppNotifyChoice{Send: false, Dot: true}
	v, err := n.s.SetAppPermissions(ctx, n.user, session, req)
	if err != nil {
		t.Fatal(err)
	}
	if v.NotificationSettings != (model.AppNotificationSettings{Send: false, Dot: true, Status: true}) {
		t.Fatalf("view %+v", v.NotificationSettings)
	}
	wantSwitches(t, n.s, n.user, n.alerts, false, true)

	// Already granted (a retry, another device): the choice is applied all the same.
	p := &switchesPort{}
	n.s.SetAppNotifications(p)
	req.Notify = &model.AppNotifyChoice{Send: true, Dot: false}
	if _, err := n.s.SetAppPermissions(ctx, n.user, session, req); err != nil {
		t.Fatal(err)
	}
	wantSwitches(t, n.s, n.user, n.alerts, true, false)
	req.Notify = &model.AppNotifyChoice{Send: false, Dot: true}
	if _, err := n.s.SetAppPermissions(ctx, n.user, session, req); err != nil {
		t.Fatal(err)
	}
	wantSwitches(t, n.s, n.user, n.alerts, false, true)
	if want := []string{fmt.Sprintf("skip %s %s", n.alerts, n.user)}; !slices.Equal(p.ops, want) {
		t.Fatalf("port %v, want %v", p.ops, want)
	}
}

func TestApproveApp_RepeatAppliesTheNotifyChoice(t *testing.T) {
	n := newNotifyFixture(t)
	approval := mustInstall(t, n.s, n.user, n.alerts).ApprovalID
	req := alertsApproval(n.alerts, true)
	req.Notify = &model.AppNotifyChoice{Send: false, Dot: true}
	if _, err := approveApp(t, n.s, n.user, session, req); err != nil {
		t.Fatal(err)
	}
	wantSwitches(t, n.s, n.user, n.alerts, false, true)
	if in := mustInstall(t, n.s, n.user, n.alerts); !in.ApprovalID.Equal(*approval) {
		t.Fatal("a repeated consent minted a new approval")
	}
}

func TestNotifyChoice_Status(t *testing.T) {
	n := newNotifyFixture(t)
	off, on := false, true
	req := alertsSwitch(n.alerts, true)

	// Only Status text changes on a granted app: still stored.
	req.Notify = &model.AppNotifyChoice{Send: true, Dot: true, Status: &off}
	v, err := n.s.SetAppPermissions(ctx, n.user, session, req)
	if err != nil {
		t.Fatal(err)
	}
	if want := (model.AppNotificationSettings{Send: true, Dot: true}); v.NotificationSettings != want {
		t.Fatalf("status off: view %+v", v.NotificationSettings)
	}

	// A choice without status keeps the stored one.
	req.Notify = &model.AppNotifyChoice{Send: false, Dot: true}
	if _, err := n.s.SetAppPermissions(ctx, n.user, session, req); err != nil {
		t.Fatal(err)
	}
	if in := mustInstall(t, n.s, n.user, n.alerts); in.NotifyStatus || in.NotifySend || !in.NotifyDot {
		t.Fatalf("status absent: stored %+v", in)
	}

	// Status text alone is a grant; nothing on at all is refused.
	only := &model.AppNotifyChoice{Status: &on}
	if err := model.AppNotifyFieldError(only); err != nil {
		t.Fatalf("status only: %v", err)
	}
	if err := model.AppNotifyFieldError(&model.AppNotifyChoice{Status: &off}); !isNotifyChoiceRefusal(err) {
		t.Fatalf("every switch off: %v", err)
	}
	n.setNotifications(t, false)
	req.Notify = only
	if v, err = n.s.SetAppPermissions(ctx, n.user, session, req); err != nil {
		t.Fatal(err)
	}
	if want := (model.AppNotificationSettings{Status: true}); v.NotificationSettings != want || !slices.Contains(v.Granted, "notifications") {
		t.Fatalf("status only grant: view %+v %v", v.NotificationSettings, v.Granted)
	}
}

func TestSetAppNotifySwitches_StatusAbsentKeepsIt(t *testing.T) {
	n := newNotifyFixture(t)
	n.setSwitches3(t, true, true, false)
	send, dot := false, true
	v, err := n.s.SetAppNotifySwitches(ctx, n.user, session, model.SetAppNotificationsRequest{ID: n.alerts.String(), Send: &send, Dot: &dot})
	if err != nil {
		t.Fatal(err)
	}
	if want := (model.AppNotificationSettings{Dot: true}); v.NotificationSettings != want {
		t.Fatalf("view %+v", v.NotificationSettings)
	}

	// Both off without status: off too, so the permission is withdrawn.
	n.setSwitches3(t, true, true, true)
	dot = false
	v, err = n.s.SetAppNotifySwitches(ctx, n.user, session, model.SetAppNotificationsRequest{ID: n.alerts.String(), Send: &send, Dot: &dot})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(v.Granted, "notifications") || v.NotificationSettings != (model.AppNotificationSettings{}) {
		t.Fatalf("both off without status: %+v %v", v.NotificationSettings, v.Granted)
	}
}

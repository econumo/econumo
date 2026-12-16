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
		v, err := a.s.ApproveApp(ctx, a.user, session, req)
		if err != nil {
			t.Fatal(err)
		}
		if v.NotificationSettings != (model.AppNotificationSettings{Send: c.Send, Dot: c.Dot}) {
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
	if _, err := a.s.ApproveApp(ctx, a.user, session, req); err != nil {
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
	if _, err := a.s.ApproveApp(ctx, a.user, session, req); !isNotifyChoiceRefusal(err) {
		t.Fatalf("approve: %v", err)
	}
	if _, err := a.s.repo.GetInstall(ctx, a.user, alerts); !isNotFound(err) {
		t.Fatalf("a refused approval wrote an install: %v", err)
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
	if v.NotificationSettings != (model.AppNotificationSettings{Send: false, Dot: true}) {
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
	if _, err := n.s.ApproveApp(ctx, n.user, session, req); err != nil {
		t.Fatal(err)
	}
	wantSwitches(t, n.s, n.user, n.alerts, false, true)
	if in := mustInstall(t, n.s, n.user, n.alerts); !in.ApprovalID.Equal(*approval) {
		t.Fatal("a repeated consent minted a new approval")
	}
}

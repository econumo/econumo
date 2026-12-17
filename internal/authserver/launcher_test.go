package authserver

import (
	"errors"
	"testing"

	"github.com/econumo/econumo/internal/infra/ratelimit"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func launcherText(t *testing.T, a appsFixture, id vo.Id) string {
	t.Helper()
	in, err := a.s.repo.GetInstall(ctx, a.user, id)
	if isNotFound(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return in.LauncherText
}

func listedLauncherText(t *testing.T, a appsFixture, id vo.Id) string {
	t.Helper()
	views, err := a.s.ListUserApps(ctx, a.user, session)
	if err != nil {
		t.Fatal(err)
	}
	v := viewByID(views, id)
	if v == nil {
		t.Fatalf("app %s is not listed", id)
	}
	return v.LauncherText
}

// appToken gives the user a live OAuth token of an app grant of their current
// approval of the client (a made-up one when there is none).
func (a appsFixture) appToken(t *testing.T, user, client vo.Id) vo.Id {
	t.Helper()
	token := vo.NewId()
	a.creds.addOAuthToken(user, token, insertAppGrant(t, a.s, user, client))
	return token
}

func TestSetAppLauncher_StoresCleanText(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	if _, err := a.s.SetAppLauncher(ctx, a.user, notes, a.appToken(t, a.user, notes), model.SetAppLauncherRequest{Text: "Dinner‮ tonight\n"}); err != nil {
		t.Fatal(err)
	}
	in, err := a.s.repo.GetInstall(ctx, a.user, notes)
	if err != nil || in.LauncherText != "Dinner tonight" {
		t.Fatalf("%+v %v", in, err)
	}
	if got := listedLauncherText(t, a, notes); got != "" {
		t.Fatalf("listed without notifications: %q", got)
	}
}

func TestLauncherText_ShowsUnderNotificationsWithStatusText(t *testing.T) {
	n := newNotifyFixture(t)
	if _, err := n.s.SetAppLauncher(ctx, n.user, n.alerts, n.token, model.SetAppLauncherRequest{Text: "3 left"}); err != nil {
		t.Fatal(err)
	}
	steps := []struct {
		name string
		set  func()
		want string
	}{
		{"every switch on", func() {}, "3 left"},
		{"Status text off", func() { n.setSwitches3(t, true, true, false) }, ""},
		{"Status text on", func() { n.setSwitches3(t, false, false, true) }, "3 left"},
		{"notifications withdrawn", func() { n.setNotifications(t, false) }, ""},
		{"notifications allowed again", func() { n.setNotifications(t, true) }, "3 left"},
	}
	for _, st := range steps {
		st.set()
		if got := listedLauncherText(t, n.appsFixture, n.alerts); got != st.want {
			t.Fatalf("%s: listed %q, want %q", st.name, got, st.want)
		}
		if got := launcherText(t, n.appsFixture, n.alerts); got != "3 left" {
			t.Fatalf("%s: stored %q", st.name, got)
		}
	}
}

func TestSetAppLauncher_NotApproved(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	_, err := a.s.SetAppLauncher(ctx, a.user, notes, a.appToken(t, a.user, notes), model.SetAppLauncherRequest{Text: "Hi"})
	if !isInvalidToken(err) {
		t.Fatalf("%v", err)
	}
	if _, err := a.s.repo.GetInstall(ctx, a.user, notes); err == nil {
		t.Fatal("an install row was written")
	}
}

func TestSetAppLauncher_OtherUsersInstallUntouched(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	other := newUser(t, a.db, fixture.User{})
	_, err := a.s.SetAppLauncher(ctx, other, notes, a.appToken(t, other, notes), model.SetAppLauncherRequest{Text: "Hi"})
	if !isInvalidToken(err) {
		t.Fatalf("%v", err)
	}
	_, err = a.s.SetAppLauncher(ctx, other, notes, a.appToken(t, a.user, notes), model.SetAppLauncherRequest{Text: "Hi"})
	if !isInvalidToken(err) {
		t.Fatalf("%v", err)
	}
	if got := launcherText(t, a, notes); got != "" {
		t.Fatalf("the approver's text became %q", got)
	}
}

func TestSetAppLauncher_ChargesTheRateLimit(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	l := &countingLimiter{}
	a.s.limiter = l
	if _, err := a.s.SetAppLauncher(ctx, a.user, notes, a.appToken(t, a.user, notes), model.SetAppLauncherRequest{Text: "Hi"}); err != nil {
		t.Fatal(err)
	}
	l.allowedAndReserved(t, RateScopeAppLauncher+":"+a.user.String()+":"+notes.String())
}

func TestSetAppLauncher_RateLimited(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	limited := errs.NewTooManyRequestsRetryAfter(ratelimit.Message, 30)
	l := &countingLimiter{err: limited}
	a.s.limiter = l
	_, err := a.s.SetAppLauncher(ctx, a.user, notes, a.appToken(t, a.user, notes), model.SetAppLauncherRequest{Text: "Hi"})
	if !errors.Is(err, limited) {
		t.Fatalf("%v", err)
	}
	if len(l.calls) != 1 || l.calls[0] != RateScopeAppLauncher+":"+a.user.String()+":"+notes.String() {
		t.Fatalf("%v", l.calls)
	}
	if got := launcherText(t, a, notes); got != "" {
		t.Fatalf("text stored: %q", got)
	}
}

func TestSetAppLauncher_ClearedByUninstall(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.approvedNotes(t)
	token := a.appToken(t, a.user, notes)
	if _, err := a.s.SetAppLauncher(ctx, a.user, notes, token, model.SetAppLauncherRequest{Text: "Hi"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.UninstallApp(ctx, a.user, session, model.AppIDRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	_, err := a.s.SetAppLauncher(ctx, a.user, notes, token, model.SetAppLauncherRequest{Text: "Again"})
	if !isInvalidToken(err) {
		t.Fatalf("after uninstall: %v", err)
	}
	if _, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.ApproveApp(ctx, a.user, session, approveReq(notes, notesApproval())); err != nil {
		t.Fatal(err)
	}
	if got := launcherText(t, a, notes); got != "" {
		t.Fatalf("reinstalled with %q", got)
	}
}

// A live app grant of a replaced approval writes nothing, though the app is
// approved.
func TestSetAppLauncher_ReplacedApprovalIsRefused(t *testing.T) {
	a := newAppsFixture(t)
	alerts := a.globalAlerts(t)
	if _, err := a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, false)); err != nil {
		t.Fatal(err)
	}
	before := *mustInstall(t, a.s, a.user, alerts).ApprovalID
	if _, err := a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, true)); err != nil {
		t.Fatal(err)
	}
	if after := mustInstall(t, a.s, a.user, alerts).ApprovalID; after.Equal(before) {
		t.Fatal("granting notifications kept the approval id")
	}
	stale := vo.NewId()
	a.creds.addOAuthToken(a.user, stale, insertAppGrantUnder(t, a.s, a.user, alerts, before))
	_, err := a.s.SetAppLauncher(ctx, a.user, alerts, stale, model.SetAppLauncherRequest{Text: "Stale"})
	if !isInvalidToken(err) {
		t.Fatalf("a replaced approval's token: %v", err)
	}
	if got := mustInstall(t, a.s, a.user, alerts).LauncherText; got != "" {
		t.Fatalf("launcher text %q", got)
	}
	if _, err := a.s.SetAppLauncher(ctx, a.user, alerts, a.appToken(t, a.user, alerts), model.SetAppLauncherRequest{Text: "Now"}); err != nil {
		t.Fatalf("the current approval's token: %v", err)
	}
}

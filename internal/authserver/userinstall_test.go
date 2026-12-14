package authserver

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// userInstallRig has the global Notes app and the Calendar app installed by
// address, both approved by the user, each with a code and a token.
type userInstallRig struct {
	appsFixture
	clock                *fixedClock
	notes, calendar      vo.Id
	notesCode, calCode   string
	notesGrant, calGrant vo.Id
	calRefresh           string
}

func newUserInstallRig(t *testing.T) userInstallRig {
	t.Helper()
	a := newAppsFixture(t)
	r := userInstallRig{appsFixture: a, clock: a.s.clock.(*fixedClock)}
	r.notes = a.approvedNotes(t)
	r.calendar = a.installCalendar(t, a.user)
	r.notesCode = a.issue(t, r.notes, notesOrigin)
	r.calCode = a.issue(t, r.calendar, calendarOrigin)
	r.notesGrant = r.connect(t, r.notes, notesOrigin).grant
	cal := r.connect(t, r.calendar, calendarOrigin)
	r.calGrant, r.calRefresh = cal.grant, cal.refresh
	return r
}

type connected struct {
	grant   vo.Id
	refresh string
}

func (r userInstallRig) connect(t *testing.T, id vo.Id, origin string) connected {
	t.Helper()
	tr, err := exchangeApp(r.s, id, origin, r.issue(t, id, origin))
	if err != nil {
		t.Fatal(err)
	}
	g, err := r.s.repo.GetGrantByRefreshHash(ctx, hashSecret(tr.RefreshToken))
	if err != nil {
		t.Fatal(err)
	}
	return connected{grant: g.ID, refresh: tr.RefreshToken}
}

func (r userInstallRig) listed(t *testing.T) []vo.Id {
	t.Helper()
	views, err := r.s.ListUserApps(ctx, r.user, session)
	if err != nil {
		t.Fatal(err)
	}
	var ids []vo.Id
	for _, v := range views {
		ids = append(ids, vo.MustParseId(v.ID))
	}
	return ids
}

func TestUserInstallOff_UserAppIsInert(t *testing.T) {
	r := newUserInstallRig(t)
	r.s.SetUserInstall(false)

	if got := r.listed(t); !slices.Equal(got, []vo.Id{r.notes}) {
		t.Fatalf("listed %v, want only the global app", got)
	}
	if _, err := r.s.ApproveApp(ctx, r.user, session, model.ApproveAppRequest{ID: r.calendar.String(), Origin: calendarOrigin, Permissions: []string{"read"}}); !hasCode(err, errs.CodeAuthServerAppNotFound) {
		t.Errorf("approve-app: %v", err)
	}
	if _, err := r.s.IssueAppCode(ctx, r.user, session, appCodeReq(r.calendar, calendarOrigin)); !hasCode(err, errs.CodeAuthServerAppNotFound) {
		t.Errorf("issue-app-code: %v", err)
	}
	fetches := r.f.callCount()
	if _, err := r.s.UpdateUserApp(ctx, r.user, session, model.AppIDRequest{ID: r.calendar.String()}); !hasCode(err, errs.CodeAuthServerAppNotFound) {
		t.Errorf("update-app: %v", err)
	}
	if r.f.callCount() != fetches {
		t.Error("update-app fetched an inert app")
	}
	if origins, err := r.s.AppOrigins(ctx); err != nil || !slices.Equal(origins, []string{notesOrigin}) {
		t.Errorf("origins %v %v", origins, err)
	}
	if _, err := r.s.GrantApp(ctx, r.calGrant); !isNotFound(err) {
		t.Errorf("grant of an inert app: %v", err)
	}
	codes := codeCount(t, r.db, r.user)
	if _, err := exchangeApp(r.s, r.calendar, calendarOrigin, r.calCode); err == nil {
		t.Error("an inert app's code was exchanged")
	} else {
		wantOAuth(t, err, "invalid_grant")
	}
	if codeCount(t, r.db, r.user) != codes {
		t.Error("the refused exchange burnt the code")
	}
	if _, err := refreshSecret(r.s, r.calendar.String(), "", r.calRefresh); err == nil {
		t.Error("an inert app's grant was refreshed")
	} else {
		wantOAuth(t, err, "invalid_grant")
	}

	if _, err := exchangeApp(r.s, r.notes, notesOrigin, r.notesCode); err != nil {
		t.Errorf("global exchange: %v", err)
	}
	if g, err := r.s.GrantApp(ctx, r.notesGrant); err != nil || !g.ClientID.Equal(r.notes) || g.AppOrigin != notesOrigin {
		t.Errorf("global grant: %+v %v", g, err)
	}
	if _, err := r.s.IssueAppCode(ctx, r.user, session, appCodeReq(r.notes, notesOrigin)); err != nil {
		t.Errorf("global issue-app-code: %v", err)
	}

	if _, err := r.s.SetAppOrder(ctx, r.user, session, model.SetAppOrderRequest{IDs: []string{r.calendar.String(), r.notes.String()}}); err != nil {
		t.Fatal(err)
	}
	if got := r.order.order[r.user]; !slices.Equal(got, []string{r.notes.String()}) {
		t.Errorf("stored order %v, want only the global app", got)
	}

	r.s.SetUserInstall(true)
	if got := r.listed(t); !slices.Equal(got, []vo.Id{r.notes, r.calendar}) {
		t.Fatalf("back on: listed %v", got)
	}
	if v := viewByID(mustList(t, r), r.calendar); v == nil || !v.IsApproved {
		t.Fatalf("back on: the approval is gone: %+v", v)
	}
	if origins, _ := r.s.AppOrigins(ctx); !slices.Contains(origins, calendarOrigin) {
		t.Errorf("back on: origins %v", origins)
	}
	if _, err := r.s.GrantApp(ctx, r.calGrant); err != nil {
		t.Errorf("back on: grant %v", err)
	}
	if _, err := exchangeApp(r.s, r.calendar, calendarOrigin, r.calCode); err != nil {
		t.Errorf("back on: the code issued before is refused: %v", err)
	}
	if _, err := refreshSecret(r.s, r.calendar.String(), "", r.calRefresh); err != nil {
		t.Errorf("back on: refresh %v", err)
	}
}

func mustList(t *testing.T, r userInstallRig) []model.AppView {
	t.Helper()
	views, err := r.s.ListUserApps(ctx, r.user, session)
	if err != nil {
		t.Fatal(err)
	}
	return views
}

func TestUserInstallOff_UninstallStillWorks(t *testing.T) {
	r := newUserInstallRig(t)
	r.s.SetUserInstall(false)
	if _, err := r.s.UninstallApp(ctx, r.user, session, model.AppIDRequest{ID: r.calendar.String()}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.s.repo.GetClient(ctx, r.calendar); !isNotFound(err) {
		t.Fatalf("the user app was not deleted: %v", err)
	}
	r.s.SetUserInstall(true)
	if got := r.listed(t); !slices.Equal(got, []vo.Id{r.notes}) {
		t.Fatalf("listed %v", got)
	}
}

func TestUserInstallOff_RefreshSkipsUserApps(t *testing.T) {
	r := newUserInstallRig(t)
	r.s.SetUserInstall(false)
	r.clock.Advance(ManifestRefreshInterval + time.Hour)
	calls := r.f.callCount()
	if n := r.s.RefreshDueApps(ctx); n != 1 {
		t.Fatalf("refreshed %d", n)
	}
	if got := r.f.callCount() - calls; got != 1 || r.f.lastCall().origin != notesOrigin {
		t.Fatalf("fetches %d, last %+v", got, r.f.lastCall())
	}
	r.s.SetUserInstall(true)
	if n := r.s.RefreshDueApps(ctx); n != 1 || r.f.lastCall().origin != calendarOrigin {
		t.Fatalf("back on: refreshed %d, last %+v", n, r.f.lastCall())
	}
}

// A client registered through the redirect consent flow has no app URL: the
// switch leaves it alone.
func TestUserInstallOff_RegisteredClientsUnaffected(t *testing.T) {
	r := newUserInstallRig(t)
	r.s.SetUserInstall(false)
	clientID, code := approve(t, r.s, r.user)
	tr, err := exchange(r.s, clientID, code)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := refreshSecret(r.s, clientID, "", tr.RefreshToken); err != nil {
		t.Fatal(err)
	}
	grants, err := r.s.repo.ListClientGrants(ctx, vo.MustParseId(clientID))
	if err != nil || len(grants) != 1 {
		t.Fatalf("%+v %v", grants, err)
	}
	if g, err := r.s.GrantApp(ctx, grants[0].ID); err != nil || g.ClientID.String() != clientID || g.AppOrigin != "" {
		t.Fatalf("%+v %v", g, err)
	}
}

func TestInstallApp_CapOnAppsInstalledByAddress(t *testing.T) {
	a := newAppsFixture(t)
	a.globalNotes(t)
	origin := func(i int) string { return fmt.Sprintf("https://app%d.example.test", i) }
	install := func(i int) (model.AppView, error) {
		return a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: origin(i), Permissions: []string{"read"}})
	}
	for i := range model.AppOrderMax + 1 {
		a.f.serve(origin(i), notesManifest("App", model.TokenScopeRead, false), nil)
	}
	for i := range model.AppOrderMax {
		if _, err := install(i); err != nil {
			t.Fatalf("app %d: %v", i, err)
		}
	}
	before := clientCount(t, a.db)
	if _, err := install(model.AppOrderMax); !hasCode(err, errs.CodeAuthServerTooManyApps) {
		t.Fatalf("app %d: %v", model.AppOrderMax, err)
	}
	if clientCount(t, a.db) != before {
		t.Fatal("the refused install stored a client")
	}
	if _, err := install(0); err != nil {
		t.Fatalf("an installed app is returned at the cap: %v", err)
	}
	other := newUser(t, a.db, fixture.User{})
	if _, err := a.s.InstallApp(ctx, other, session, model.InstallAppRequest{URL: origin(model.AppOrderMax), Permissions: []string{"read"}}); err != nil {
		t.Fatalf("another user's cap: %v", err)
	}
}

func TestRefreshDueApps_GlobalAppsFirst(t *testing.T) {
	a := newAppsFixture(t)
	clock := a.s.clock.(*fixedClock)
	a.installCalendar(t, a.user)
	clock.Advance(time.Second)
	a.globalNotes(t)
	clock.Advance(ManifestRefreshInterval + time.Hour)
	calls := a.f.callCount()
	if n := a.s.RefreshDueApps(ctx); n != 2 {
		t.Fatalf("refreshed %d", n)
	}
	a.f.mu.Lock()
	got := a.f.calls[calls:]
	a.f.mu.Unlock()
	if len(got) != 2 || got[0].origin != notesOrigin || got[1].origin != calendarOrigin {
		t.Fatalf("fetch order %+v, want the global app first", got)
	}
}

func TestAppRoutes_AnotherUsersAppIsNotFound(t *testing.T) {
	a := newAppsFixture(t)
	other := newUser(t, a.db, fixture.User{})
	foreign := a.installCalendar(t, other)
	id := model.AppIDRequest{ID: foreign.String()}
	for name, call := range map[string]func() error{
		"approve-app": func() error {
			_, err := a.s.ApproveApp(ctx, a.user, session, model.ApproveAppRequest{ID: foreign.String(), Origin: calendarOrigin, Permissions: []string{"read"}})
			return err
		},
		"issue-app-code": func() error {
			_, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(foreign, calendarOrigin))
			return err
		},
		"update-app": func() error {
			_, err := a.s.UpdateUserApp(ctx, a.user, session, id)
			return err
		},
		"uninstall-app": func() error {
			_, err := a.s.UninstallApp(ctx, a.user, session, id)
			return err
		},
	} {
		if err := call(); !hasCode(err, errs.CodeAuthServerAppNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := a.s.repo.GetClient(ctx, foreign); err != nil {
		t.Fatalf("the other user's app: %v", err)
	}
	if _, err := a.s.repo.GetInstall(ctx, a.user, foreign); !isNotFound(err) {
		t.Fatalf("an install row was written: %v", err)
	}
	if codeCount(t, a.db, a.user) != 0 {
		t.Fatal("a code was stored")
	}
}

func TestInstallApp_ByAddress_SameRule(t *testing.T) {
	for _, ack := range []bool{false, true} {
		a := newAppsFixture(t)
		a.f.serve(calendarOrigin, notesManifest("Calendar", model.TokenScopeRead, true), nil)
		a.s.clock.(*fixedClock).Advance(700 * time.Millisecond)
		since := a.s.clock.Now().Truncate(time.Second)
		var grant []string
		if ack {
			grant = []string{"notifications"}
		}
		v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: calendarOrigin, Permissions: []string{"read", "notifications"}, Grant: grant})
		if err != nil || !v.IsApproved || slices.Contains(v.Granted, "notifications") != ack {
			t.Fatalf("granted %v: %+v %v", ack, v, err)
		}
		in, err := a.s.repo.GetInstall(ctx, a.user, vo.MustParseId(v.ID))
		if err != nil || in.Approved == nil || in.Granted.Has(model.PermissionNotifications) != ack || in.NotifySendSince == nil ||
			!in.NotifySendSince.Equal(since) {
			t.Fatalf("acknowledged %v: stored %+v %v", ack, in, err)
		}
	}
}

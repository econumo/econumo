package authserver

import (
	"errors"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

const otherServer = "https://other-econumo.example.test"

func notesFor(issuers ...string) model.AppManifest {
	m := notesManifest("Notes", true, false)
	m.Issuers = issuers
	return m
}

func TestIssuers_ListingThisServerWorks(t *testing.T) {
	a := newAppsFixture(t)
	a.f.serve(notesOrigin, notesFor(otherServer, testURL), appLogo)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := approveApp(t, a.s, a.user, session, approveReq(c.ID, notesApproval())); err != nil {
		t.Fatal(err)
	}
	if err := a.issueFor(a.user, c.ID); err != nil {
		t.Fatalf("an app listing this server: %v", err)
	}
}

func TestIssuers_RefusalsForAnotherServer(t *testing.T) {
	a := newAppsFixture(t)
	a.f.serve(notesOrigin, notesFor(otherServer), appLogo)
	if _, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, false); !errors.Is(err, ErrAppNotForServer) {
		t.Fatalf("app:register: %v", err)
	}
	if n := clientCount(t, a.db); n != 0 {
		t.Fatalf("a refused registration stored %d clients", n)
	}
	a.f.serve(calendarOrigin, model.AppManifest{Version: 1, Name: "Calendar", Permissions: []string{"read"}, Page: "/", Issuers: []string{otherServer}}, appLogo)
	if _, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: calendarOrigin}); !hasCode(err, errs.CodeAuthServerAppNotForServer) {
		t.Fatalf("preview-app: %v", err)
	}
	if _, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: calendarOrigin, Permissions: []string{"read"}}); !hasCode(err, errs.CodeAuthServerAppNotForServer) {
		t.Fatalf("install-app: %v", err)
	}

	notes := a.globalNotes(t)
	a.f.serve("https://moved.example.test", notesFor(otherServer), appLogo)
	if _, err := a.s.SetAppURL(ctx, notes, "https://moved.example.test"); !errors.Is(err, ErrAppNotForServer) {
		t.Fatalf("app:update --app-url: %v", err)
	}
	if c, _ := a.s.repo.GetClient(ctx, notes); c.App.Origin != notesOrigin {
		t.Fatalf("a refused move stored %s", c.App.Origin)
	}
}

// A refresh that drops this server keeps the app listed but closed, its
// tokens refused, and nothing deleted; one that lists it again restores it.
func TestIssuers_RefreshRemovesAndRestoresTheServer(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	if _, err := approveApp(t, a.s, a.user, session, approveReq(notes, notesApproval())); err != nil {
		t.Fatal(err)
	}
	code := a.issue(t, notes, notesOrigin)
	tr, err := exchangeApp(a.s, notes, notesOrigin, code)
	if err != nil {
		t.Fatal(err)
	}
	grants, err := a.s.repo.ListUnrevokedGrants(ctx, a.user)
	if err != nil || len(grants) != 1 {
		t.Fatalf("grants = %v %v", grants, err)
	}
	grant := grants[0].Grant.ID

	a.f.serve(notesOrigin, notesFor(otherServer), appLogo)
	if _, err := a.s.RefreshApp(ctx, notes); err != nil {
		t.Fatal(err)
	}
	c, _ := a.s.repo.GetClient(ctx, notes)
	if !a.s.ExcludesThisServer(*c) {
		t.Fatal("the refreshed copy must exclude this server")
	}
	if v := a.viewOf(t, a.user, notes); v == nil || !v.IsInstalled || !v.NotForServer {
		t.Fatalf("an excluded app stays listed: %+v", v)
	}
	if err := a.issueFor(a.user, notes); !hasCode(err, errs.CodeAuthServerAppNotForServer) {
		t.Fatalf("issue-app-code: %v", err)
	}
	if _, err := approveApp(t, a.s, a.user, session, approveReq(notes, notesApproval())); !hasCode(err, errs.CodeAuthServerAppNotForServer) {
		t.Fatalf("approve-app: %v", err)
	}
	if _, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: notes.String()}); !hasCode(err, errs.CodeAuthServerAppNotForServer) {
		t.Fatalf("install-app by id: %v", err)
	}
	if _, err := a.s.GrantApp(ctx, grant); err == nil {
		t.Fatal("an excluded app's token must be refused at the request gate")
	}
	if _, err := refreshWith(a.s, notes.String(), tr.RefreshToken); err == nil {
		t.Fatal("an excluded app's refresh token must be refused")
	}
	if e, err := a.s.NotifyEligibility(ctx, a.user, notes, "en"); err != nil || e.State != model.AppNotifyHeld {
		t.Fatalf("deliveries are held: %+v %v", e, err)
	}
	if _, err := a.s.InstallForUsers(ctx, notes, nil); !errors.Is(err, ErrAppNotForServer) {
		t.Fatalf("app:install: %v", err)
	}
	if _, err := a.s.DescribeAuthorization(ctx, a.user, authReq(notes.String())); !hasCode(err, errs.CodeAuthServerAppNotForServer) {
		t.Fatalf("redirect-flow consent: %v", err)
	}
	if in := a.install(t, a.user, notes); in == nil || in.State != model.AppInstallApproved {
		t.Fatalf("nothing is deleted: %+v", in)
	}

	a.f.serve(notesOrigin, notesFor(otherServer, testURL), appLogo)
	if _, err := a.s.RefreshApp(ctx, notes); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.GrantApp(ctx, grant); err != nil {
		t.Fatalf("listing the server again restores the token: %v", err)
	}
	if _, err := refreshWith(a.s, notes.String(), tr.RefreshToken); err != nil {
		t.Fatalf("listing the server again restores the refresh: %v", err)
	}
	if err := a.issueFor(a.user, notes); err != nil {
		t.Fatalf("listing the server again restores the launch: %v", err)
	}
}

func TestIssuers_ThisServerIsComparedCanonically(t *testing.T) {
	s := NewService(nil, nil, nil, nil, nil, "https://Econumo.Example.TEST:443/")
	c := model.OAuthClient{ID: vo.NewId(), App: &model.OAuthClientApp{Manifest: notesFor("https://econumo.example.test")}}
	if s.ExcludesThisServer(c) {
		t.Fatal("an ECONUMO_URL with upper case, a default port and a slash must match its canonical form")
	}
}

func TestIssuers_DisabledOAuthServerExcludesListedApps(t *testing.T) {
	s := &Service{}
	listed := model.OAuthClient{ID: vo.NewId(), App: &model.OAuthClientApp{Manifest: notesFor(testURL)}}
	open := model.OAuthClient{ID: vo.NewId(), App: &model.OAuthClientApp{Manifest: notesFor()}}
	if !s.ExcludesThisServer(listed) || s.ExcludesThisServer(open) {
		t.Fatal("with no issuer an app that lists issuers is excluded, one that lists none is not")
	}
}

func TestIssuers_ExcludedAppNotificationsHidden(t *testing.T) {
	n := newNotifyFixture(t)
	setStoredManifest(t, n.s, n.alerts, func(m *model.AppManifest) { m.Issuers = []string{otherServer} })
	if got, err := n.s.NotifyingApps(ctx, n.user, "en"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("notifying apps %+v %v", got, err)
	}
	if got, err := n.s.NotifyEligibility(ctx, n.user, n.alerts, "en"); err != nil || got.State != model.AppNotifyHeld {
		t.Fatalf("eligibility %+v %v", got, err)
	}
	setStoredManifest(t, n.s, n.alerts, func(m *model.AppManifest) { m.Issuers = []string{otherServer, testURL} })
	if got, err := n.s.NotifyingApps(ctx, n.user, "en"); err != nil || len(got) != 1 {
		t.Fatalf("listed again: %+v %v", got, err)
	}
}

// Saving the switches of an operator-installed app that no longer lists this
// server is refused and leaves the install as it was.
func TestIssuers_SwitchesOfAnExcludedOperatorInstalledApp(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.installedNotes(t, true, true)
	before := a.install(t, a.user, notes)
	m := notesManifest("Notes", true, true)
	m.Issuers = []string{otherServer}
	a.f.serve(notesOrigin, m, appLogo)
	if _, err := a.s.RefreshApp(ctx, notes); err != nil {
		t.Fatal(err)
	}
	on := true
	req := model.SetAppNotificationsRequest{ID: notes.String(), Send: &on, Dot: &on}
	if _, err := a.s.SetAppNotifySwitches(ctx, a.user, session, req); !hasCode(err, errs.CodeAuthServerAppNotForServer) {
		t.Fatalf("set-app-notifications: %v", err)
	}
	if in := a.install(t, a.user, notes); in == nil || !in.ApprovalID.Equal(*before.ApprovalID) {
		t.Fatalf("a refused save changed the install: %+v", in)
	}
}

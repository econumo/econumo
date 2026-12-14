package authserver

import (
	"errors"
	"sync"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// preinstalledNotes registers the operator's Notes app with the given manifest
// notifications and installs it for everyone.
func (a appsFixture) preinstalledNotes(t *testing.T, asks, grant bool) vo.Id {
	t.Helper()
	a.f.serve(notesOrigin, notesManifest("Notes", model.TokenScopeWrite, asks), appLogo)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var perms []model.Permission
	if grant {
		perms = notificationsGrant
	}
	if _, err := a.s.PreinstallApp(ctx, c.ID, perms); err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func (a appsFixture) viewOf(t *testing.T, user, id vo.Id) *model.AppView {
	t.Helper()
	views, err := a.s.ListUserApps(ctx, user, session)
	if err != nil {
		t.Fatal(err)
	}
	return viewByID(views, id)
}

func (a appsFixture) install(t *testing.T, user, id vo.Id) *model.OAuthAppInstall {
	t.Helper()
	in, err := a.s.repo.GetInstall(ctx, user, id)
	if isNotFound(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func (a appsFixture) issueFor(user, id vo.Id) error {
	_, err := a.s.IssueAppCode(ctx, user, session, appCodeReq(id, notesOrigin))
	return err
}

func TestPreinstall_OpensWithoutConsentForEveryUser(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.preinstalledNotes(t, false, false)

	v := a.viewOf(t, a.user, notes)
	if v == nil || !v.IsInstalled || !v.IsApproved || !v.ApprovedByOperator || grantsNotifications(v) {
		t.Fatalf("view = %+v", v)
	}
	if a.install(t, a.user, notes) != nil {
		t.Fatal("the app list must not write an install row")
	}

	code, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin))
	if err != nil {
		t.Fatalf("first launch: %v", err)
	}
	in := a.install(t, a.user, notes)
	if in == nil || in.State != model.AppInstallApproved || !in.ApprovedByOperator || in.Granted != "import read write" ||
		*in.Approved != (model.AppPermissions{Origin: notesOrigin, Requested: "import read write"}) {
		t.Fatalf("materialized install = %+v", in)
	}
	tr, err := exchangeApp(a.s, notes, notesOrigin, code.Code)
	if err != nil || tr.Scope != "write" {
		t.Fatalf("exchange = %+v %v", tr, err)
	}
	if a.issueFor(a.user, notes) != nil || a.install(t, a.user, notes).ApprovalID.String() != in.ApprovalID.String() {
		t.Fatal("a second launch must reuse the stored approval")
	}

	later := newUser(t, a.db, fixture.User{})
	if v := a.viewOf(t, later, notes); v == nil || !v.IsApproved || !v.ApprovedByOperator {
		t.Fatalf("a user created later: %+v", v)
	}
	if err := a.issueFor(later, notes); err != nil {
		t.Fatalf("a user created later must open it: %v", err)
	}
}

func TestPreinstall_NotificationsWithheldOrGranted(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.preinstalledNotes(t, true, false)
	on := true
	switches := model.SetAppNotificationsRequest{ID: notes.String(), Send: &on, Dot: &on}

	v := a.viewOf(t, a.user, notes)
	if !v.IsApproved || !asksNotifications(v) || grantsNotifications(v) {
		t.Fatalf("withheld view = %+v", v)
	}
	if _, err := a.s.SetAppNotifySwitches(ctx, a.user, session, switches); !hasCode(err, errs.CodeAuthServerAppNotificationsNotApproved) {
		t.Fatalf("switches without the notifications grant: %v", err)
	}
	code, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin))
	if err != nil {
		t.Fatalf("withheld notifications must still open the app: %v", err)
	}
	withheld := a.install(t, a.user, notes)
	if withheld.Granted != "import read write" || withheld.Approved.Requested != "import notifications read write" {
		t.Fatalf("withheld install = %+v", withheld)
	}
	if tr, err := exchangeApp(a.s, notes, notesOrigin, code.Code); err != nil || tr.Scope != "write" {
		t.Fatalf("exchange = %+v %v", tr, err)
	}
	grants, err := a.s.repo.ListUnrevokedGrants(ctx, a.user)
	if err != nil || len(grants) != 1 {
		t.Fatalf("grants = %v %v", grants, err)
	}
	if g, err := a.s.GrantApp(ctx, grants[0].Grant.ID); err != nil || g.AppOrigin != notesOrigin {
		t.Fatalf("the app's token must be admitted: %+v %v", g, err)
	}
	if e, err := a.s.NotifyEligibility(ctx, a.user, notes, "en"); err != nil || e.State != model.AppNotifyGone {
		t.Fatalf("a send must store nothing: %+v %v", e, err)
	}

	// The user's own acknowledged consent replaces the operator's approval.
	ack := model.ApproveAppRequest{ID: notes.String(), Origin: notesOrigin, Permissions: []string{"read", "write", "import", "notifications"}, Grant: []string{"notifications"}}
	if _, err := a.s.ApproveApp(ctx, a.user, session, ack); err != nil {
		t.Fatal(err)
	}
	own := a.install(t, a.user, notes)
	if own.ApprovedByOperator || !own.Granted.Has(model.PermissionNotifications) || own.ApprovalID.Equal(*withheld.ApprovalID) {
		t.Fatalf("the user's own approval = %+v", own)
	}
	if _, err := a.s.SetAppNotifySwitches(ctx, a.user, session, switches); err != nil {
		t.Fatalf("switches after the user's own consent: %v", err)
	}
	if v := a.viewOf(t, a.user, notes); !v.IsApproved || v.ApprovedByOperator || !grantsNotifications(v) {
		t.Fatalf("view after the user's own consent = %+v", v)
	}

	if _, err := a.s.PreinstallApp(ctx, notes, notificationsGrant); err != nil {
		t.Fatal(err)
	}
	other := newUser(t, a.db, fixture.User{})
	if v := a.viewOf(t, other, notes); !v.IsApproved || !grantsNotifications(v) {
		t.Fatalf("granted view = %+v", v)
	}
	// The settings popup may be the first thing the user opens.
	if _, err := a.s.SetAppNotifySwitches(ctx, other, session, switches); err != nil {
		t.Fatalf("switches with the grant: %v", err)
	}
	if in := a.install(t, other, notes); !in.ApprovedByOperator || !in.Granted.Has(model.PermissionNotifications) {
		t.Fatalf("granted install = %+v", in)
	}
	third := newUser(t, a.db, fixture.User{})
	if err := a.issueFor(third, notes); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.PreinstallApp(ctx, notes, nil); err != nil {
		t.Fatal(err)
	}
	if v := a.viewOf(t, third, notes); !grantsNotifications(v) {
		t.Fatal("a re-run is prospective: a materialized user keeps what they got")
	}
}

func TestPreinstall_Refusals(t *testing.T) {
	a := newAppsFixture(t)
	calendar := a.installCalendar(t, a.user)
	if _, err := a.s.PreinstallApp(ctx, calendar, nil); !errors.Is(err, ErrAppNotGlobal) {
		t.Fatalf("an app installed by address: %v", err)
	}
	plain, _, err := a.s.RegisterGlobalApp(ctx, "Claude", []string{"https://claude.example.test/cb"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.PreinstallApp(ctx, plain.ID, nil); !errors.Is(err, ErrAppNotEmbeddable) {
		t.Fatalf("a plain client: %v", err)
	}
	if _, err := a.s.PreinstallApp(ctx, vo.NewId(), nil); err == nil {
		t.Fatal("an unknown app")
	}
	notes := a.globalNotes(t)
	if _, err := a.s.PreinstallApp(ctx, notes, notificationsGrant); !errors.Is(err, ErrPreinstallPermissionNotRequested) {
		t.Fatalf("--notifications for a manifest that does not ask: %v", err)
	}
	if c, _ := a.s.repo.GetClient(ctx, notes); c.App.Preinstall != nil {
		t.Fatal("a refused preinstall stored a snapshot")
	}
}

func TestPreinstall_AddressAppMadeGlobalGetsNothing(t *testing.T) {
	a := newAppsFixture(t)
	calendar := a.installCalendar(t, a.user)
	if err := a.s.MakeAppGlobal(ctx, calendar); err != nil {
		t.Fatal(err)
	}
	other := newUser(t, a.db, fixture.User{})
	if c, _ := a.s.repo.GetClient(ctx, calendar); c.App.Preinstall != nil {
		t.Fatal("make-global must not install for everyone")
	}
	if v := a.viewOf(t, other, calendar); v == nil || v.IsApproved || v.ApprovedByOperator {
		t.Fatalf("view = %+v", v)
	}
	if _, err := a.s.IssueAppCode(ctx, other, session, appCodeReq(calendar, calendarOrigin)); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("launch: %v", err)
	}
}

func TestPreinstall_UninstallStaysUninstalled(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.preinstalledNotes(t, false, false)
	if _, err := a.s.UninstallApp(ctx, a.user, session, model.AppIDRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	if v := a.viewOf(t, a.user, notes); v.IsInstalled || v.IsApproved {
		t.Fatalf("view = %+v", v)
	}
	if err := a.issueFor(a.user, notes); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("an uninstalled app opened: %v", err)
	}
	if v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: notes.String()}); err != nil || !v.IsInstalled || v.IsApproved {
		t.Fatalf("reinstall = %+v %v", v, err)
	}
	if in := a.install(t, a.user, notes); in.State != model.AppInstallConsentRequired {
		t.Fatalf("a reinstalled app needs the user's consent: %+v", in)
	}
	if _, err := a.s.ApproveApp(ctx, a.user, session, approveReq(notes, notesApproval())); err != nil {
		t.Fatal(err)
	}
	if in := a.install(t, a.user, notes); in.State != model.AppInstallApproved || in.ApprovedByOperator {
		t.Fatalf("the user's own approval = %+v", in)
	}
}

func TestPreinstall_RevokeAndReclaimNeedConsent(t *testing.T) {
	for name, drop := range map[string]func(a appsFixture, user, notes vo.Id){
		"revoke-connected-app": func(a appsFixture, user, notes vo.Id) {
			grants, err := a.s.repo.ListUnrevokedGrants(ctx, user)
			if err != nil || len(grants) != 1 {
				t.Fatalf("grants = %v %v", grants, err)
			}
			if err := a.s.RevokeConnectedApp(ctx, user, grants[0].Grant.ID); err != nil {
				t.Fatal(err)
			}
		},
		"app:disconnect --user": func(a appsFixture, user, notes vo.Id) {
			if _, err := a.s.DisconnectApp(ctx, notes, &user); err != nil {
				t.Fatal(err)
			}
		},
		"reclaim": func(a appsFixture, user, _ vo.Id) {
			if _, err := a.s.RevokeAllForUser(ctx, user); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			a := newAppsFixture(t)
			notes := a.preinstalledNotes(t, false, false)
			code, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := exchangeApp(a.s, notes, notesOrigin, code.Code); err != nil {
				t.Fatal(err)
			}
			neverOpened := newUser(t, a.db, fixture.User{})

			drop(a, a.user, notes)

			if in := a.install(t, a.user, notes); in == nil || in.State != model.AppInstallConsentRequired {
				t.Fatalf("install = %+v", in)
			}
			if v := a.viewOf(t, a.user, notes); !v.IsInstalled || v.IsApproved || v.ApprovedByOperator {
				t.Fatalf("view = %+v", v)
			}
			if err := a.issueFor(a.user, notes); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
				t.Fatalf("the operator's approval applied again: %v", err)
			}
			if err := a.issueFor(neverOpened, notes); err != nil {
				t.Fatalf("a user who never opened it stays eligible: %v", err)
			}
		})
	}
}

func TestPreinstall_ManifestChangeClearsAndRerunRestores(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.preinstalledNotes(t, false, false)
	if err := a.issueFor(a.user, notes); err != nil {
		t.Fatal(err)
	}

	cosmetic := notesManifest("Notes and more", model.TokenScopeWrite, false)
	a.f.serve(notesOrigin, cosmetic, appLogo)
	if _, err := a.s.RefreshApp(ctx, notes); err != nil {
		t.Fatal(err)
	}
	if c, _ := a.s.repo.GetClient(ctx, notes); c.App.Preinstall == nil || a.install(t, a.user, notes) == nil {
		t.Fatal("a cosmetic refresh must keep the snapshot and the approvals")
	}

	a.f.serve(notesOrigin, notesManifest("Notes and more", model.TokenScopeWrite, true), appLogo)
	if _, err := a.s.RefreshApp(ctx, notes); err != nil {
		t.Fatal(err)
	}
	if c, _ := a.s.repo.GetClient(ctx, notes); c.App.Preinstall != nil {
		t.Fatal("a permission change must clear the snapshot")
	}
	if a.install(t, a.user, notes) != nil {
		t.Fatal("a permission change must void the approvals")
	}
	other := newUser(t, a.db, fixture.User{})
	for _, u := range []vo.Id{a.user, other} {
		if v := a.viewOf(t, u, notes); v.IsApproved {
			t.Fatalf("approved after the change: %+v", v)
		}
		if err := a.issueFor(u, notes); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
			t.Fatalf("opened after the change: %v", err)
		}
	}

	if _, err := a.s.PreinstallApp(ctx, notes, notificationsGrant); err != nil {
		t.Fatal(err)
	}
	for _, u := range []vo.Id{a.user, other} {
		if err := a.issueFor(u, notes); err != nil {
			t.Fatalf("re-running must restore: %v", err)
		}
	}
}

func TestPreinstall_SetAppURLWithNewPermissionsClears(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.preinstalledNotes(t, false, false)
	const moved = "https://notes2.example.test"
	a.f.serve(moved, notesManifest("Notes", model.TokenScopeWrite, false), appLogo)
	if _, err := a.s.SetAppURL(ctx, notes, moved); err != nil {
		t.Fatal(err)
	}
	if c, _ := a.s.repo.GetClient(ctx, notes); c.App.Preinstall != nil {
		t.Fatal("a new origin must clear the snapshot")
	}
}

func TestPreinstall_OffIsProspective(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.preinstalledNotes(t, false, false)
	if err := a.issueFor(a.user, notes); err != nil {
		t.Fatal(err)
	}
	if cleared, err := a.s.StopPreinstall(ctx, notes); err != nil || !cleared {
		t.Fatalf("StopPreinstall = %v %v", cleared, err)
	}
	if cleared, err := a.s.StopPreinstall(ctx, notes); err != nil || cleared {
		t.Fatalf("a second StopPreinstall = %v %v", cleared, err)
	}
	if err := a.issueFor(a.user, notes); err != nil {
		t.Fatalf("a materialized user keeps the app: %v", err)
	}
	other := newUser(t, a.db, fixture.User{})
	if err := a.issueFor(other, notes); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("a user who never opened it must consent: %v", err)
	}
}

func TestPreinstall_FullDisconnectClears(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.preinstalledNotes(t, false, false)
	if err := a.issueFor(a.user, notes); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.DisconnectApp(ctx, notes, nil); err != nil {
		t.Fatal(err)
	}
	if c, _ := a.s.repo.GetClient(ctx, notes); c.App.Preinstall != nil {
		t.Fatal("a full disconnect must clear the snapshot")
	}
	if err := a.issueFor(a.user, notes); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("opened after a full disconnect: %v", err)
	}
}

func TestPreinstall_AppsOff(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.preinstalledNotes(t, false, false)
	a.s.SetAppsEnabled(false)
	if v := a.viewOf(t, a.user, notes); v != nil {
		t.Fatalf("listed with apps off: %+v", v)
	}
	if err := a.issueFor(a.user, notes); err == nil {
		t.Fatal("opened with apps off")
	}
	if a.install(t, a.user, notes) != nil {
		t.Fatal("materialized with apps off")
	}
}

// Concurrent first launches against a permission change and an uninstall:
// whatever the order, no approval survives that the current manifest does not
// cover, and the uninstalling user ends uninstalled.
func TestPreinstall_ConcurrentFirstLaunches(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.preinstalledNotes(t, false, false)
	users := make([]vo.Id, 6)
	for i := range users {
		users[i] = newUser(t, a.db, fixture.User{})
	}
	a.f.serve(notesOrigin, notesManifest("Notes", model.TokenScopeRead, false), appLogo)
	var wg sync.WaitGroup
	for _, u := range users {
		wg.Go(func() { _ = a.issueFor(u, notes) })
	}
	wg.Go(func() {
		if _, err := a.s.UninstallApp(ctx, users[0], session, model.AppIDRequest{ID: notes.String()}); err != nil {
			t.Error(err)
		}
	})
	wg.Go(func() {
		if _, err := a.s.RefreshApp(ctx, notes); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()

	c, err := a.s.repo.GetClient(ctx, notes)
	if err != nil {
		t.Fatal(err)
	}
	if c.App.Preinstall != nil {
		t.Fatal("the permission change must leave no snapshot")
	}
	perms := c.App.Manifest.Asks(c.App.Origin)
	for i, u := range users {
		in := a.install(t, u, notes)
		if i == 0 {
			if in == nil || in.State != model.AppInstallUninstalled {
				t.Fatalf("the uninstalling user: %+v", in)
			}
			continue
		}
		if in != nil && in.State == model.AppInstallApproved && !in.Covers(perms) {
			t.Fatalf("user %d kept an approval the manifest no longer covers: %+v", i, in)
		}
		if err := a.issueFor(u, notes); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
			t.Fatalf("user %d opened after the change: %v", i, err)
		}
	}
}

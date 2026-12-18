package authserver

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// installedNotes registers the operator's Notes app with the given manifest
// notifications and installs it for the users who exist now (app:install).
func (a appsFixture) installedNotes(t *testing.T, asks, grant bool) vo.Id {
	t.Helper()
	a.f.serve(notesOrigin, notesManifest("Notes", true, asks), appLogo)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var perms []model.Permission
	if grant {
		perms = notificationsGrant
	}
	if _, err := a.s.InstallForUsers(ctx, c.ID, perms); err != nil {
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

func TestInstallForUsers_ApprovesTheUsersOfNowOnly(t *testing.T) {
	a := newAppsFixture(t)
	second := newUser(t, a.db, fixture.User{})
	notes := a.globalNotes(t)

	got, err := a.s.InstallForUsers(ctx, notes, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Installed < 2 || got.Origin != notesOrigin || got.Requested != "import read write" || got.Granted != "import read write" {
		t.Fatalf("InstallForUsers = %+v", got)
	}
	for _, u := range []vo.Id{a.user, second} {
		in := a.install(t, u, notes)
		if in == nil || in.State != model.AppInstallApproved || !in.ApprovedByOperator || in.Granted != "import read write" ||
			*in.Approved != (model.AppPermissions{Origin: notesOrigin, Requested: "import read write"}) {
			t.Fatalf("install = %+v", in)
		}
		if v := a.viewOf(t, u, notes); !v.IsInstalled || !v.IsApproved || !v.ApprovedByOperator {
			t.Fatalf("view = %+v", v)
		}
	}
	code, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin))
	if err != nil {
		t.Fatalf("launch with no consent screen: %v", err)
	}
	if tr, err := exchangeApp(a.s, notes, notesOrigin, code.Code); err != nil || tr.Scope != "app" {
		t.Fatalf("exchange = %+v %v", tr, err)
	}

	later := newUser(t, a.db, fixture.User{})
	if v := a.viewOf(t, later, notes); v == nil || v.IsInstalled || v.IsApproved {
		t.Fatalf("a user created later installs it themselves: %+v", v)
	}
	if err := a.issueFor(later, notes); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("a user created later opened it: %v", err)
	}
	if again, err := a.s.InstallForUsers(ctx, notes, nil); err != nil || again.Installed != 1 {
		t.Fatalf("a re-run installs only for the new user: %+v %v", again, err)
	}
	if err := a.issueFor(later, notes); err != nil {
		t.Fatal(err)
	}
}

func TestInstallForUsers_KeepsEveryExistingRow(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	uninstalled := newUser(t, a.db, fixture.User{})
	optIn(t, a.s, uninstalled, notes)
	if _, err := a.s.UninstallApp(ctx, uninstalled, session, model.AppIDRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	pending := newUser(t, a.db, fixture.User{})
	optIn(t, a.s, pending, notes)
	own := newUser(t, a.db, fixture.User{})
	if _, err := approveApp(t, a.s, own, session, approveReq(notes, notesApproval())); err != nil {
		t.Fatal(err)
	}
	ownBefore := a.install(t, own, notes)
	inactive := newUser(t, a.db, fixture.User{})
	a.db.Exec(t, a.db.Rebind(`UPDATE users SET is_active = false WHERE id = ?`), inactive.String())
	marked := newUser(t, a.db, fixture.User{})
	a.db.Exec(t, a.db.Rebind(`UPDATE users SET deletion_marked_at = '2026-12-01 00:00:00' WHERE id = ?`), marked.String())

	got, err := a.s.InstallForUsers(ctx, notes, nil)
	if err != nil || got.Installed != 1 {
		t.Fatalf("only the user with no row: %+v %v", got, err)
	}
	if in := a.install(t, a.user, notes); in == nil || !in.ApprovedByOperator {
		t.Fatalf("the user with no row = %+v", in)
	}
	if in := a.install(t, uninstalled, notes); in.State != model.AppInstallUninstalled {
		t.Fatalf("an uninstalled app came back: %+v", in)
	}
	if in := a.install(t, pending, notes); in.State != model.AppInstallConsentRequired {
		t.Fatalf("an approval the user owes was given for them: %+v", in)
	}
	if in := a.install(t, own, notes); in.ApprovedByOperator || !in.ApprovalID.Equal(*ownBefore.ApprovalID) {
		t.Fatalf("the user's own approval was replaced: %+v", in)
	}
	for _, u := range []vo.Id{inactive, marked} {
		if in := a.install(t, u, notes); in != nil {
			t.Fatalf("an inactive or marked user got the app: %+v", in)
		}
	}
}

func TestInstallForUsers_NotificationsWithheldOrGranted(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.installedNotes(t, true, false)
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
	if tr, err := exchangeApp(a.s, notes, notesOrigin, code.Code); err != nil || tr.Scope != "app" {
		t.Fatalf("exchange = %+v %v", tr, err)
	}
	if e, err := a.s.NotifyEligibility(ctx, a.user, notes, "en"); err != nil || e.State != model.AppNotifyGone {
		t.Fatalf("a send must store nothing: %+v %v", e, err)
	}

	// The user's own acknowledged consent replaces the operator's approval.
	ack := model.ApproveAppRequest{ID: notes.String(), Origin: notesOrigin, Permissions: []string{"read", "write", "import", "notifications"}, Grant: []string{"notifications"}}
	if _, err := approveApp(t, a.s, a.user, session, ack); err != nil {
		t.Fatal(err)
	}
	own := a.install(t, a.user, notes)
	if own.ApprovedByOperator || !own.Granted.Has(model.PermissionNotifications) || own.ApprovalID.Equal(*withheld.ApprovalID) {
		t.Fatalf("the user's own approval = %+v", own)
	}
	if _, err := a.s.SetAppNotifySwitches(ctx, a.user, session, switches); err != nil {
		t.Fatalf("switches after the user's own consent: %v", err)
	}

	other := newUser(t, a.db, fixture.User{})
	if _, err := a.s.InstallForUsers(ctx, notes, notificationsGrant); err != nil {
		t.Fatal(err)
	}
	if v := a.viewOf(t, other, notes); !v.IsApproved || !grantsNotifications(v) {
		t.Fatalf("granted view = %+v", v)
	}
	// The settings popup may be the first thing the user opens.
	if _, err := a.s.SetAppNotifySwitches(ctx, other, session, switches); err != nil {
		t.Fatalf("switches with the grant: %v", err)
	}
}

func TestInstallForUsers_Refusals(t *testing.T) {
	a := newAppsFixture(t)
	calendar := a.installCalendar(t, a.user)
	if _, err := a.s.InstallForUsers(ctx, calendar, nil); !errors.Is(err, ErrAppNotGlobal) {
		t.Fatalf("an app installed by address: %v", err)
	}
	plain, _, err := a.s.RegisterGlobalApp(ctx, "Claude", []string{"https://claude.example.test/cb"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.InstallForUsers(ctx, plain.ID, nil); !errors.Is(err, ErrAppNotEmbeddable) {
		t.Fatalf("a plain client: %v", err)
	}
	if _, err := a.s.InstallForUsers(ctx, vo.NewId(), nil); err == nil {
		t.Fatal("an unknown app")
	}
	notes := a.globalNotes(t)
	if _, err := a.s.InstallForUsers(ctx, notes, notificationsGrant); !errors.Is(err, ErrInstallPermissionNotRequested) {
		t.Fatalf("--notifications for a manifest that does not ask: %v", err)
	}
	if a.install(t, a.user, notes) != nil {
		t.Fatal("a refused app:install wrote an install")
	}
}

func TestInstallForUsers_AddressAppMadeGlobalGetsNothing(t *testing.T) {
	a := newAppsFixture(t)
	calendar := a.installCalendar(t, a.user)
	if err := a.s.MakeAppGlobal(ctx, calendar); err != nil {
		t.Fatal(err)
	}
	other := newUser(t, a.db, fixture.User{})
	if v := a.viewOf(t, other, calendar); v == nil || v.IsInstalled || v.IsApproved {
		t.Fatalf("view = %+v", v)
	}
	if _, err := a.s.IssueAppCode(ctx, other, session, appCodeReq(calendar, calendarOrigin)); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("launch: %v", err)
	}
}

func TestInstallForUsers_UninstallAndInstallAgainNeedConsent(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.installedNotes(t, false, false)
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
	if _, err := approveApp(t, a.s, a.user, session, approveReq(notes, notesApproval())); err != nil {
		t.Fatal(err)
	}
	if in := a.install(t, a.user, notes); in.State != model.AppInstallApproved || in.ApprovedByOperator {
		t.Fatalf("the user's own approval = %+v", in)
	}
}

func TestInstallForUsers_RevokeAndReclaimNeedConsent(t *testing.T) {
	for name, drop := range map[string]func(a appsFixture, user, notes vo.Id){
		"revoke-connected-app": func(a appsFixture, user, notes vo.Id) {
			grants, err := a.s.repo.ListUnrevokedGrants(ctx, user)
			if err != nil || len(grants) != 1 {
				t.Fatalf("grants = %v %v", grants, err)
			}
			if _, err := a.s.RevokeConnectedApp(ctx, user, grants[0].Grant.ID); err != nil {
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
			other := newUser(t, a.db, fixture.User{})
			notes := a.installedNotes(t, false, false)
			code, err := a.s.IssueAppCode(ctx, a.user, session, appCodeReq(notes, notesOrigin))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := exchangeApp(a.s, notes, notesOrigin, code.Code); err != nil {
				t.Fatal(err)
			}

			drop(a, a.user, notes)

			if in := a.install(t, a.user, notes); in == nil || in.State != model.AppInstallConsentRequired {
				t.Fatalf("install = %+v", in)
			}
			if v := a.viewOf(t, a.user, notes); !v.IsInstalled || v.IsApproved || v.ApprovedByOperator {
				t.Fatalf("view = %+v", v)
			}
			if err := a.issueFor(a.user, notes); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
				t.Fatalf("opened without a new approval: %v", err)
			}
			if again, err := a.s.InstallForUsers(ctx, notes, nil); err != nil || again.Installed != 0 {
				t.Fatalf("a re-run must not approve again: %+v %v", again, err)
			}
			if err := a.issueFor(a.user, notes); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
				t.Fatalf("approved again by a re-run: %v", err)
			}
			if err := a.issueFor(other, notes); err != nil {
				t.Fatalf("another user keeps the app: %v", err)
			}
		})
	}
}

func TestInstallForUsers_PermissionChangeKeepsTheAppInstalled(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.installedNotes(t, false, false)
	byUser := newUser(t, a.db, fixture.User{})
	if _, err := approveApp(t, a.s, byUser, session, approveReq(notes, notesApproval())); err != nil {
		t.Fatal(err)
	}

	a.f.serve(notesOrigin, notesManifest("Notes and more", true, false), appLogo)
	if _, err := a.s.RefreshApp(ctx, notes); err != nil {
		t.Fatal(err)
	}
	if in := a.install(t, a.user, notes); in == nil || in.State != model.AppInstallApproved {
		t.Fatalf("a cosmetic refresh must keep the approvals: %+v", in)
	}

	a.f.serve(notesOrigin, notesManifest("Notes and more", true, true), appLogo)
	if _, err := a.s.RefreshApp(ctx, notes); err != nil {
		t.Fatal(err)
	}
	for _, u := range []vo.Id{a.user, byUser} {
		if in := a.install(t, u, notes); in == nil || in.State != model.AppInstallConsentRequired {
			t.Fatalf("a permission change must keep the app, unapproved: %+v", in)
		}
		if v := a.viewOf(t, u, notes); !v.IsInstalled || v.IsApproved {
			t.Fatalf("view after the change = %+v", v)
		}
		if err := a.issueFor(u, notes); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
			t.Fatalf("opened after the change: %v", err)
		}
	}
}

func TestInstallForUsers_FullDisconnectKeepsTheAppInstalled(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.installedNotes(t, false, false)
	if err := a.issueFor(a.user, notes); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.DisconnectApp(ctx, notes, nil); err != nil {
		t.Fatal(err)
	}
	if in := a.install(t, a.user, notes); in == nil || in.State != model.AppInstallConsentRequired {
		t.Fatalf("install = %+v", in)
	}
	if err := a.issueFor(a.user, notes); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("opened after a full disconnect: %v", err)
	}
}

func TestInstallForUsers_AppsOff(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.installedNotes(t, false, false)
	a.s.SetAppsEnabled(false)
	if v := a.viewOf(t, a.user, notes); v != nil {
		t.Fatalf("listed with apps off: %+v", v)
	}
	if err := a.issueFor(a.user, notes); err == nil {
		t.Fatal("opened with apps off")
	}
}

// app:install against a permission change and a user's uninstall: whatever
// the order, no approval survives that the current manifest does not cover,
// and the uninstalling user ends uninstalled.
func TestInstallForUsers_Concurrent(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	users := make([]vo.Id, 6)
	for i := range users {
		users[i] = newUser(t, a.db, fixture.User{})
	}
	// The uninstalling user has the app: one with no row has nothing to uninstall.
	optIn(t, a.s, users[0], notes)
	a.f.serve(notesOrigin, notesManifest("Notes", false, false), appLogo)
	var wg sync.WaitGroup
	wg.Go(func() {
		// Stopping because the manifest changed mid-run is one outcome.
		if _, err := a.s.InstallForUsers(ctx, notes, nil); err != nil && !errors.Is(err, ErrAppChangedDuringInstall) {
			t.Error(err)
		}
	})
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
	}
}

// A standing app:preinstall approval stored before official apps were opt-in.
func (a appsFixture) legacyPreinstall(t *testing.T, id vo.Id, requested, granted string) {
	t.Helper()
	a.db.Exec(t, a.db.Rebind(`UPDATE oauth_apps SET preinstall_origin = ?, preinstall_requested = ?, preinstall_granted = ?,
		preinstalled_at = '2026-12-10 00:00:00' WHERE client_id = ?`), notesOrigin, requested, granted, id.String())
}

func TestMaterializePreinstalls(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	uninstalled := newUser(t, a.db, fixture.User{})
	optIn(t, a.s, uninstalled, notes)
	if _, err := a.s.UninstallApp(ctx, uninstalled, session, model.AppIDRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	a.legacyPreinstall(t, notes, "import read write", "import read write")

	n, err := a.s.MaterializePreinstalls(ctx)
	if err != nil || n != 1 {
		t.Fatalf("MaterializePreinstalls = %d %v", n, err)
	}
	if in := a.install(t, a.user, notes); in == nil || in.State != model.AppInstallApproved || !in.ApprovedByOperator ||
		in.Granted != "import read write" || in.ApprovalID == nil {
		t.Fatalf("the covered user = %+v", in)
	}
	if err := a.issueFor(a.user, notes); err != nil {
		t.Fatalf("the covered user opens it as before: %v", err)
	}
	if in := a.install(t, uninstalled, notes); in.State != model.AppInstallUninstalled {
		t.Fatalf("an uninstalled app came back: %+v", in)
	}
	if c, _ := a.s.repo.GetClient(ctx, notes); c.App.Preinstall != nil {
		t.Fatal("the snapshot must be cleared")
	}
	if n, err := a.s.MaterializePreinstalls(ctx); err != nil || n != 0 {
		t.Fatalf("a second run = %d %v", n, err)
	}
}

func TestMaterializePreinstalls_StaleSnapshotInstallsNothing(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	a.legacyPreinstall(t, notes, "read", "read")
	if n, err := a.s.MaterializePreinstalls(ctx); err != nil || n != 0 {
		t.Fatalf("MaterializePreinstalls = %d %v", n, err)
	}
	if a.install(t, a.user, notes) != nil {
		t.Fatal("a snapshot that no longer covered the manifest installed the app")
	}
	if c, _ := a.s.repo.GetClient(ctx, notes); c.App.Preinstall != nil {
		t.Fatal("the snapshot must be cleared")
	}
}

// listUsersHook runs once when MaterializePreinstalls lists the users, after
// it read the snapshot and before it locks them.
type listUsersHook struct {
	Repository
	once func()
}

func (r *listUsersHook) ListUsersWithoutInstall(ctx context.Context, clientID vo.Id) ([]vo.Id, error) {
	if f := r.once; f != nil {
		r.once = nil
		f()
	}
	return r.Repository.ListUsersWithoutInstall(ctx, clientID)
}

func TestMaterializePreinstalls_ChangedSnapshotIsReadAgain(t *testing.T) {
	a := newAppsFixture(t)
	a.f.serve(notesOrigin, notesManifest("Notes", true, true), appLogo)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	notes := c.ID
	a.legacyPreinstall(t, notes, "import notifications read write", "import read write")
	a.s.repo = &listUsersHook{Repository: a.s.repo, once: func() {
		a.legacyPreinstall(t, notes, "import notifications read write", "import notifications read write")
	}}
	if n, err := a.s.MaterializePreinstalls(ctx); err != nil || n != 1 {
		t.Fatalf("MaterializePreinstalls = %d %v", n, err)
	}
	if in := a.install(t, a.user, notes); in == nil || in.State != model.AppInstallApproved || in.Granted != "import notifications read write" {
		t.Fatalf("the snapshot written meanwhile must be the one materialized: %+v", in)
	}
	if c, _ := a.s.repo.GetClient(ctx, notes); c.App.Preinstall != nil {
		t.Fatal("the snapshot must be cleared")
	}
}

func TestMaterializePreinstalls_UnreadableAppDoesNotStopTheBoot(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	a.legacyPreinstall(t, notes, "import read write", "import read write")
	a.db.Exec(t, a.db.Rebind(`UPDATE oauth_apps SET manifest = '{not json' WHERE client_id = ?`), notes.String())
	if n, err := a.s.MaterializePreinstalls(ctx); err != nil || n != 0 {
		t.Fatalf("MaterializePreinstalls = %d %v", n, err)
	}
	if ids, err := a.s.repo.ListPreinstalledClientIDs(ctx); err != nil || len(ids) != 0 {
		t.Fatalf("the snapshot must be cleared: %v %v", ids, err)
	}
}

func TestMaterializePreinstalls_FullDisconnectBeforeTheBootClearsIt(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	a.legacyPreinstall(t, notes, "import read write", "import read write")
	if _, err := a.s.DisconnectApp(ctx, notes, nil); err != nil {
		t.Fatal(err)
	}
	if n, err := a.s.MaterializePreinstalls(ctx); err != nil || n != 0 {
		t.Fatalf("a disconnected app was installed: %d %v", n, err)
	}
}

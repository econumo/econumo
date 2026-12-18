package authserver

import (
	"slices"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestOfficialApp_IsOptInUntilInstalled(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)

	if v := a.viewOf(t, a.user, notes); v == nil || !v.IsGlobal || v.IsInstalled || v.IsApproved {
		t.Fatalf("an official app the user never installed = %+v", v)
	}
	if _, err := a.s.ApproveApp(ctx, a.user, session, approveReq(notes, notesApproval())); !hasCode(err, errs.CodeAuthServerAppNotInstalled) {
		t.Fatalf("approve before install: %v", err)
	}
	if err := a.issueFor(a.user, notes); !hasCode(err, errs.CodeAuthServerAppNotApproved) {
		t.Fatalf("open before install: %v", err)
	}
	if a.install(t, a.user, notes) != nil {
		t.Fatal("a refused call wrote an install")
	}

	if _, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	if in := a.install(t, a.user, notes); in == nil || in.State != model.AppInstallConsentRequired {
		t.Fatalf("install = %+v", in)
	}
	if v := a.viewOf(t, a.user, notes); !v.IsInstalled || v.IsApproved {
		t.Fatalf("installed, not yet allowed = %+v", v)
	}
	// a second Install changes nothing
	if _, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.ApproveApp(ctx, a.user, session, approveReq(notes, notesApproval())); err != nil {
		t.Fatal(err)
	}
	if err := a.issueFor(a.user, notes); err != nil {
		t.Fatal(err)
	}

	other := newUser(t, a.db, fixture.User{})
	if v := a.viewOf(t, other, notes); v.IsInstalled {
		t.Fatalf("one user's install reached another: %+v", v)
	}
}

func TestOfficialApp_InstallByItsAddressApprovesIt(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	res, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: notesOrigin})
	if err != nil || res.ExistingID != "" || !res.IsGlobal {
		t.Fatalf("an official app the user has not installed is no existing app: %+v %v", res, err)
	}
	v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: notesOrigin, Permissions: []string{"read", "write", "import"}})
	if err != nil || v.ID != notes.String() || !v.IsInstalled || !v.IsApproved || v.ApprovedByOperator {
		t.Fatalf("install of the official app by its address: %+v %v", v, err)
	}
	if err := a.issueFor(a.user, notes); err != nil {
		t.Fatalf("the consent given on the address must approve it: %v", err)
	}
	if res, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: notesOrigin}); err != nil || res.ExistingID != notes.String() {
		t.Fatalf("an installed official app is the existing one: %+v %v", res, err)
	}
}

func TestOfficialApp_InstallByAddressShowsAndApprovesTheStoredCopy(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	// The live manifest asks for more than the stored copy until the next refresh.
	a.f.serve(notesOrigin, notesManifest("Live notes", true, true), appLogo)
	res, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: notesOrigin})
	if err != nil || !res.IsGlobal || res.ExistingID != "" || res.Name != "Notes" ||
		!slices.Equal(res.Permissions, []string{"read", "write", "import"}) {
		t.Fatalf("the preview must show the stored copy install-app approves: %+v %v", res, err)
	}
	_, err = a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: notesOrigin,
		Permissions: []string{"read", "write", "import", "notifications"}})
	if !hasCode(err, errs.CodeAuthServerManifestChanged) {
		t.Fatalf("install of a list the stored copy does not ask: %v", err)
	}
	if a.install(t, a.user, notes) != nil {
		t.Fatal("a refused install put the app on the launcher")
	}
	v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: notesOrigin, Permissions: res.Permissions})
	if err != nil || v.ID != notes.String() || !v.IsInstalled || !v.IsApproved {
		t.Fatalf("install of the previewed list: %+v %v", v, err)
	}
}

func TestOfficialApp_UninstallWithoutInstallWritesNothing(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	if _, err := a.s.UninstallApp(ctx, a.user, session, model.AppIDRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	if in := a.install(t, a.user, notes); in != nil {
		t.Fatalf("an uninstall of an app the user never installed must not opt them out of app:install: %+v", in)
	}
	out, err := a.s.InstallForUsers(ctx, notes, nil)
	if err != nil || out.Installed < 1 {
		t.Fatalf("app:install = %+v %v", out, err)
	}
	if in := a.install(t, a.user, notes); in == nil || in.State != model.AppInstallApproved {
		t.Fatalf("app:install after that = %+v", in)
	}
}

func TestMakeAppGlobal_OwnerWithNoRowKeepsTheApp(t *testing.T) {
	a := newAppsFixture(t)
	calendar := a.installCalendar(t, a.user)
	// Before official apps were opt-in a client-wide invalidation deleted
	// the owner's row; a user app stayed installed without one.
	a.db.Exec(t, a.db.Rebind(`DELETE FROM oauth_app_installs WHERE client_id = ?`), calendar.String())
	if err := a.s.MakeAppGlobal(ctx, calendar); err != nil {
		t.Fatal(err)
	}
	in := a.install(t, a.user, calendar)
	if in == nil || in.State != model.AppInstallConsentRequired {
		t.Fatalf("the owner's app must stay installed, to approve again: %+v", in)
	}
}

func TestOfficialApp_AddressPreviewRefusesAStoredCopyNotForThisServer(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	a.f.serve(notesOrigin, notesFor(otherServer), appLogo)
	if _, err := a.s.RefreshApp(ctx, notes); err != nil {
		t.Fatal(err)
	}
	// The live manifest lists this server again before the next refresh.
	a.f.serve(notesOrigin, notesFor(testURL), appLogo)
	if _, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: notesOrigin}); !hasCode(err, errs.CodeAuthServerAppNotForServer) {
		t.Fatalf("a preview whose Allow install-app would refuse: %v", err)
	}
}

package authserver

import (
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

func TestOfficialApp_PreinstalledIsInstalledWithoutARow(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.preinstalledNotes(t, false, false)
	if v := a.viewOf(t, a.user, notes); !v.IsInstalled {
		t.Fatalf("preinstalled = %+v", v)
	}
	if _, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	// Install must not write consent_required over the operator's approval.
	if a.install(t, a.user, notes) != nil {
		t.Fatal("Install of a preinstalled app wrote a row")
	}
	if err := a.issueFor(a.user, notes); err != nil {
		t.Fatalf("the operator's approval must still apply: %v", err)
	}
}

func TestOfficialApp_PermissionChangeKeepsUserInstalls(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.preinstalledNotes(t, false, false)
	byOperator := a.user
	if err := a.issueFor(byOperator, notes); err != nil {
		t.Fatal(err)
	}
	byUser := newUser(t, a.db, fixture.User{})
	if _, err := a.s.UninstallApp(ctx, byUser, session, model.AppIDRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.InstallApp(ctx, byUser, session, model.InstallAppRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.s.ApproveApp(ctx, byUser, session, approveReq(notes, notesApproval())); err != nil {
		t.Fatal(err)
	}

	a.f.serve(notesOrigin, notesManifest("Notes", true, true), appLogo)
	if _, err := a.s.RefreshApp(ctx, notes); err != nil {
		t.Fatal(err)
	}
	if a.install(t, byOperator, notes) != nil {
		t.Fatal("the operator's approval must go with the preinstall")
	}
	if v := a.viewOf(t, byOperator, notes); v.IsInstalled {
		t.Fatalf("no longer preinstalled, never installed by the user: %+v", v)
	}
	if in := a.install(t, byUser, notes); in == nil || in.State != model.AppInstallConsentRequired {
		t.Fatalf("the user's own install must stay, unapproved: %+v", in)
	}
	if v := a.viewOf(t, byUser, notes); !v.IsInstalled || v.IsApproved {
		t.Fatalf("user install after the change = %+v", v)
	}
}

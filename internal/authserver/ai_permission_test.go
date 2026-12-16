package authserver

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
)

func aiManifest(name string) model.AppManifest {
	return model.AppManifest{Version: 1, Name: name, Permissions: []string{"read", "ai"}, Page: "/"}
}

func (a appsFixture) globalAI(t *testing.T) vo.Id {
	t.Helper()
	a.f.serve(notesOrigin, aiManifest("Notes"), nil)
	c, _, err := a.s.RegisterEmbeddableApp(ctx, "Notes", notesOrigin, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	return c.ID
}

func TestRegisterEmbeddableApp_AIManifestAccepted(t *testing.T) {
	a := newAppsFixture(t)
	id := a.globalAI(t)
	c, err := a.s.repo.GetClient(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !c.IsGlobal || c.App == nil || c.App.Manifest.Asks(notesOrigin).Requested != "ai read" {
		t.Fatalf("stored %+v", c.App)
	}
}

func TestPreviewApp_AIManifest(t *testing.T) {
	a := newAppsFixture(t)
	a.f.serve(calendarOrigin, aiManifest("Calendar"), nil)
	if _, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: calendarOrigin}); !hasCode(err, errs.CodeAuthServerAppAINotAllowed) {
		t.Fatalf("preview: %v", err)
	}
	install := model.InstallAppRequest{URL: calendarOrigin, Permissions: []string{"read", "ai"}, Grant: []string{"ai"}}
	if _, err := a.s.InstallApp(ctx, a.user, session, install); !hasCode(err, errs.CodeAuthServerAppAINotAllowed) {
		t.Fatalf("install: %v", err)
	}
	install.Grant = nil
	if _, err := a.s.InstallApp(ctx, a.user, session, install); !hasCode(err, errs.CodeAuthServerAppAINotAllowed) {
		t.Fatalf("install with ai withheld: %v", err)
	}
	if n := clientCount(t, a.db); n != 0 {
		t.Fatalf("%d clients stored", n)
	}

	// The address of a global app resolves to it, so the rule holds.
	notes := a.globalAI(t)
	res, err := a.s.PreviewApp(ctx, a.user, session, model.PreviewAppRequest{URL: notesOrigin})
	if err != nil || res.ExistingID != notes.String() || !slices.Equal(res.Permissions, []string{"read", "ai"}) {
		t.Fatalf("preview of the global app: %+v %v", res, err)
	}
	v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: notesOrigin, Permissions: []string{"read", "ai"}, Grant: []string{"ai"}})
	if err != nil || v.ID != notes.String() || !v.IsGlobal {
		t.Fatalf("install of the global app: %+v %v", v, err)
	}
	if n := clientCount(t, a.db); n != 1 {
		t.Fatalf("%d clients stored", n)
	}
}

func TestRefreshApp_AIManifestOfAUserAppKeepsTheOldSnapshot(t *testing.T) {
	a := newAppsFixture(t)
	calendar := a.installCalendar(t, a.user)
	approval := *mustInstall(t, a.s, a.user, calendar).ApprovalID
	a.f.serve(calendarOrigin, aiManifest("Calendar"), nil)
	if _, err := a.s.RefreshApp(ctx, calendar); !hasCode(err, errs.CodeAuthServerAppAINotAllowed) {
		t.Fatalf("refresh: %v", err)
	}
	if _, err := a.s.UpdateUserApp(ctx, a.user, session, model.AppIDRequest{ID: calendar.String()}); !hasCode(err, errs.CodeAuthServerAppAINotAllowed) {
		t.Fatalf("update-app: %v", err)
	}
	c, err := a.s.repo.GetClient(ctx, calendar)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.App.Manifest.Permissions, []string{"read"}) {
		t.Fatalf("the stored manifest changed: %+v", c.App.Manifest)
	}
	if in := mustInstall(t, a.s, a.user, calendar); in.ApprovalID == nil || !in.ApprovalID.Equal(approval) ||
		!in.Covers(model.AppPermissions{Origin: calendarOrigin, Requested: "read"}) {
		t.Fatalf("the approval changed: %+v", in)
	}

	if err := a.s.MakeAppGlobal(ctx, calendar); err != nil {
		t.Fatal(err)
	}
	changed, err := a.s.RefreshApp(ctx, calendar)
	if err != nil || !changed {
		t.Fatalf("refresh of the global app = %v %v", changed, err)
	}
	if c, _ = a.s.repo.GetClient(ctx, calendar); !slices.Equal(c.App.Manifest.Permissions, []string{"read", "ai"}) {
		t.Fatalf("the new manifest was not stored: %+v", c.App.Manifest)
	}
	if in := a.install(t, a.user, calendar); in != nil && in.Covers(c.App.Manifest.Asks(calendarOrigin)) {
		t.Fatalf("the old approval covers the new permissions: %+v", in)
	}
}

func TestRefreshDueApps_AIManifestOfAUserAppIsNotAStoreFailure(t *testing.T) {
	a := newAppsFixture(t)
	a.installCalendar(t, a.user)
	a.f.serve(calendarOrigin, aiManifest("Calendar"), nil)
	a.s.clock.(*fixedClock).Advance(ManifestRefreshInterval + ManifestCheckEvery)
	logs := captureWarnings(t)
	if n := a.s.RefreshDueApps(ctx); n != 0 {
		t.Fatalf("refreshed %d", n)
	}
	if got := logs.String(); !strings.Contains(got, "err_type=ai_not_allowed") || strings.Contains(got, "store failed") {
		t.Fatalf("logs %q", got)
	}
}

// seedAIUserApp gives a user app a manifest asking for ai, as no route stores
// one: the approval checks must refuse it anyway.
func (a appsFixture) seedAIUserApp(t *testing.T, granted model.PermissionSet) vo.Id {
	t.Helper()
	calendar := a.installCalendar(t, a.user)
	now := a.s.clock.Now().UTC()
	if _, err := a.s.repo.SetClientApp(ctx, calendar, storedApp(calendarOrigin, model.FetchedApp{Manifest: aiManifest("Calendar")}, now, nil), nil, false); err != nil {
		t.Fatal(err)
	}
	asks := model.AppPermissions{Origin: calendarOrigin, Requested: "ai read"}
	if err := a.s.repo.UpsertApprovedInstall(ctx, newApproval(a.user, calendar, asks, granted, now)); err != nil {
		t.Fatal(err)
	}
	return calendar
}

func TestApproveApp_AIOnlyForGlobal(t *testing.T) {
	for _, stored := range []model.PermissionSet{"read", "ai read"} {
		t.Run(string(stored), func(t *testing.T) {
			a := newAppsFixture(t)
			calendar := a.seedAIUserApp(t, stored)
			before := mustInstall(t, a.s, a.user, calendar)
			unchanged := func(step string) {
				t.Helper()
				in := mustInstall(t, a.s, a.user, calendar)
				if !in.ApprovalID.Equal(*before.ApprovalID) || in.Granted != stored {
					t.Fatalf("%s changed the install: %+v", step, in)
				}
			}
			approve := model.ApproveAppRequest{ID: calendar.String(), Origin: calendarOrigin, Permissions: []string{"read", "ai"}, Grant: []string{"ai"}}
			if _, err := a.s.ApproveApp(ctx, a.user, session, approve); !hasCode(err, errs.CodeAuthServerAppAINotAllowed) {
				t.Fatalf("approve: %v", err)
			}
			unchanged("approve")
			if _, err := a.s.SetAppPermissions(ctx, a.user, session, switchReq(calendar, []string{"read", "ai"}, "ai", true)); !hasCode(err, errs.CodeAuthServerAppAINotAllowed) {
				t.Fatalf("switch on: %v", err)
			}
			unchanged("switch on")
		})
	}
}

func TestAppCode_OperatorGrantedAI(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalAI(t)
	if _, err := a.s.PreinstallApp(ctx, notes, []model.Permission{model.PermissionAI}); err != nil {
		t.Fatal(err)
	}
	if err := a.issueFor(a.user, notes); err != nil {
		t.Fatal(err)
	}
	in := a.install(t, a.user, notes)
	if in == nil || !in.ApprovedByOperator || in.Granted != "ai read" {
		t.Fatalf("materialized %+v", in)
	}
	if _, err := a.s.SetAppPermissions(ctx, a.user, session, switchReq(notes, []string{"read", "ai"}, "ai", false)); err != nil {
		t.Fatal(err)
	}
	if err := a.issueFor(a.user, notes); err != nil {
		t.Fatal(err)
	}
	if v := a.viewOf(t, a.user, notes); !v.IsApproved || slices.Contains(v.Granted, "ai") {
		t.Fatalf("the user's choice did not stick: %+v", v)
	}
	if in := a.install(t, a.user, notes); in.Granted != "read" {
		t.Fatalf("stored %+v", in)
	}
}

func TestPreinstall_NotRequestedNamesThePermission(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	_, err := a.s.PreinstallApp(ctx, notes, []model.Permission{model.PermissionAI})
	var nr PreinstallNotRequestedError
	if !errors.Is(err, ErrPreinstallPermissionNotRequested) || !errors.As(err, &nr) || nr.Permission != model.PermissionAI {
		t.Fatalf("%v", err)
	}
}

package authserver

import (
	"reflect"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

func TestMoveApp(t *testing.T) {
	a := newAppsFixture(t)
	calendar := a.installCalendar(t, a.user)
	folder, after := vo.NewId(), vo.NewId().String()
	folderID := folder.String()

	v, err := a.s.MoveApp(ctx, a.user, session, model.MoveAppRequest{ID: calendar.String(), AfterID: &after, FolderID: &folderID})
	if err != nil {
		t.Fatal(err)
	}
	if want := []moveCall{{user: a.user, app: calendar, after: after, folder: &folder}}; !reflect.DeepEqual(a.place.moved, want) {
		t.Fatalf("moved %+v, want %+v", a.place.moved, want)
	}
	if v.ID != calendar.String() || v.FolderID == nil || *v.FolderID != folder.String() || v.SortKey != "a1" {
		t.Fatalf("view %+v, want the new place", v)
	}

	if _, err := a.s.MoveApp(ctx, a.user, session, model.MoveAppRequest{ID: calendar.String(), FolderID: &folderID}); err != nil {
		t.Fatal(err)
	}
	if got := a.place.moved[1].after; got != "" {
		t.Fatalf("anchor %q for the front", got)
	}

	v, err = a.s.MoveApp(ctx, a.user, session, model.MoveAppRequest{ID: calendar.String(), AfterID: &after})
	if err != nil {
		t.Fatal(err)
	}
	if v.FolderID != nil || v.SortKey != "" || len(a.place.placements[a.user]) != 0 {
		t.Fatalf("view %+v, want no place", v)
	}
}

func TestMoveApp_Refusals(t *testing.T) {
	a := newAppsFixture(t)
	never := a.globalNotes(t)
	gone := a.globalNotesAt(t, "https://gone.example.test")
	if err := a.s.repo.SetInstallUninstalled(ctx, a.user, gone, time.Now()); err != nil {
		t.Fatal(err)
	}
	folder := vo.NewId().String()
	foreign := a.installCalendar(t, newUser(t, a.db, fixture.User{}))
	for name, c := range map[string]struct {
		id   vo.Id
		code string
	}{
		"never installed": {never, errs.CodeAuthServerAppNotInstalled},
		"uninstalled":     {gone, errs.CodeAuthServerAppNotInstalled},
		"another user's":  {foreign, errs.CodeAuthServerAppNotFound},
		"unknown":         {vo.NewId(), errs.CodeAuthServerAppNotFound},
	} {
		for _, to := range []*string{&folder, nil} {
			_, err := a.s.MoveApp(ctx, a.user, session, model.MoveAppRequest{ID: c.id.String(), FolderID: to})
			if !hasCode(err, c.code) {
				t.Errorf("%s: %v, want %s", name, err, c.code)
			}
		}
	}
	if len(a.place.moved) != 0 {
		t.Fatalf("moved %+v", a.place.moved)
	}
}

func TestAppAnswers_CarryThePlacement(t *testing.T) {
	a := newAppsFixture(t)
	alerts := a.globalAlerts(t)
	folder := vo.NewId()
	a.place.stand(a.user, alerts, folder, "a7")
	a.place.stand(newUser(t, a.db, fixture.User{}), alerts, vo.NewId(), "a1")
	check := func(name string, v model.AppView, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if v.FolderID == nil || *v.FolderID != folder.String() || v.SortKey != "a7" {
			t.Errorf("%s: stands at %v %q", name, v.FolderID, v.SortKey)
		}
	}
	v, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: alerts.String()})
	check("install", v, err)
	v, err = a.s.ApproveApp(ctx, a.user, session, alertsApproval(alerts, true))
	check("approve", v, err)
	off := false
	v, err = a.s.SetAppPermissions(ctx, a.user, session, model.SetAppPermissionsRequest{ID: alerts.String(),
		Permissions: []string{"read", "notifications"}, Permission: "notifications", On: &off})
	check("set-app-permissions", v, err)

	calendar := a.installCalendar(t, a.user)
	a.place.stand(a.user, calendar, folder, "a7")
	v, err = a.s.UpdateUserApp(ctx, a.user, session, model.AppIDRequest{ID: calendar.String()})
	check("update", v, err)
}

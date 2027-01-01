package authserver

import (
	"bytes"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

var errPlacing = errors.New("placing failed")

func sameIDs(got []vo.Id, want ...vo.Id) bool {
	return len(got) == len(want) && !slices.ContainsFunc(want, func(id vo.Id) bool { return !slices.Contains(got, id) })
}

// Every path that puts an app on a launcher places it, in the install's own
// transaction: a failing placer leaves nothing installed.
func TestInstallPaths_PlaceTheApp(t *testing.T) {
	type path struct {
		// seed returns the app, when it exists before the install.
		seed func(t *testing.T, a appsFixture) vo.Id
		run  func(a appsFixture, app vo.Id) error
	}
	global := func(t *testing.T, a appsFixture) vo.Id { return a.globalNotes(t) }
	paths := map[string]path{
		"an official app by id": {seed: global, run: func(a appsFixture, app vo.Id) error {
			_, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: app.String()})
			return err
		}},
		"an official app put back": {
			seed: func(t *testing.T, a appsFixture) vo.Id {
				notes := a.globalNotes(t)
				if err := a.s.repo.SetInstallUninstalled(ctx, a.user, notes, time.Now()); err != nil {
					t.Fatal(err)
				}
				return notes
			},
			run: func(a appsFixture, app vo.Id) error {
				_, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: app.String()})
				return err
			},
		},
		"an official app by address": {seed: global, run: func(a appsFixture, _ vo.Id) error {
			_, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: notesOrigin, Permissions: []string{"read", "write", "import"}})
			return err
		}},
		"an app by address": {run: func(a appsFixture, _ vo.Id) error {
			_, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{URL: calendarOrigin, Permissions: []string{"read"}})
			return err
		}},
		"app:install": {seed: global, run: func(a appsFixture, app vo.Id) error {
			_, err := a.s.InstallForUsers(ctx, app, nil)
			return err
		}},
		"app:make-global for an owner with no row": {
			seed: func(t *testing.T, a appsFixture) vo.Id {
				calendar := a.installCalendar(t, a.user)
				a.db.Exec(t, a.db.Rebind(`DELETE FROM oauth_app_installs WHERE client_id = ?`), calendar.String())
				return calendar
			},
			run: func(a appsFixture, app vo.Id) error { return a.s.MakeAppGlobal(ctx, app) },
		},
	}
	setup := func(t *testing.T, p path) (a appsFixture, app, other vo.Id) {
		a = newAppsFixture(t)
		other = a.globalNotesAt(t, "https://other.example.test")
		optIn(t, a.s, a.user, other)
		gone := a.globalNotesAt(t, "https://gone.example.test")
		if err := a.s.repo.SetInstallUninstalled(ctx, a.user, gone, time.Now()); err != nil {
			t.Fatal(err)
		}
		a.globalNotesAt(t, "https://never.example.test")
		if p.seed != nil {
			app = p.seed(t, a)
		}
		a.place.placed = nil
		return a, app, other
	}
	for name, p := range paths {
		t.Run(name, func(t *testing.T) {
			a, app, other := setup(t, p)
			if err := p.run(a, app); err != nil {
				t.Fatal(err)
			}
			if len(a.place.placed) != 1 {
				t.Fatalf("placed %v, want one call", a.place.placed)
			}
			got := a.place.placed[0]
			if p.seed == nil {
				app = got.app
			}
			if !got.user.Equal(a.user) || !got.app.Equal(app) || !sameIDs(got.installed, app, other) {
				t.Fatalf("placed %+v, want app %s of %s among itself and %s", got, app, a.user, other)
			}
			if in := a.install(t, a.user, app); in == nil || in.State == model.AppInstallUninstalled {
				t.Fatalf("install = %+v", in)
			}
		})
		t.Run(name+", placing fails", func(t *testing.T) {
			a, app, _ := setup(t, p)
			installs := func() (n int) {
				if err := a.db.Raw.QueryRowContext(ctx, "SELECT COUNT(*) FROM oauth_app_installs WHERE state <> 'uninstalled'").Scan(&n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			clients, before := clientCount(t, a.db), installs()
			a.place.err = errPlacing
			if err := p.run(a, app); !errors.Is(err, errPlacing) {
				t.Fatalf("err = %v, want the placer's", err)
			}
			if clientCount(t, a.db) != clients || installs() != before {
				t.Fatal("the app was installed without its place")
			}
		})
	}
}

func TestInstallForUsers_PlacesForEachNewUser(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	second, has := newUser(t, a.db, fixture.User{}), newUser(t, a.db, fixture.User{})
	optIn(t, a.s, has, notes)
	own := a.installCalendar(t, second)
	a.place.placed = nil

	if _, err := a.s.InstallForUsers(ctx, notes, nil); err != nil {
		t.Fatal(err)
	}
	want := map[vo.Id][]vo.Id{a.user: {notes}, second: {notes, own}}
	if len(a.place.placed) != len(want) {
		t.Fatalf("placed %+v, want the two users without the app", a.place.placed)
	}
	for _, c := range a.place.placed {
		if !c.app.Equal(notes) || !sameIDs(c.installed, want[c.user]...) {
			t.Errorf("placed %+v, want installed %v", c, want[c.user])
		}
	}
}

// An app behind a switch that is off now is still an installed neighbour.
func TestInstallApp_InertAppCountsAsInstalled(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	calendar := a.installCalendar(t, a.user)
	a.s.SetUserInstall(false)
	a.place.placed = nil
	if _, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	if c := a.place.placed; len(c) != 1 || !sameIDs(c[0].installed, notes, calendar) {
		t.Fatalf("placed %+v, want %s among itself and %s", c, notes, calendar)
	}
}

// The step runs before the table of placements exists.
func TestMaterializePreinstalls_PlacesNothing(t *testing.T) {
	a := newAppsFixture(t)
	a.legacyPreinstall(t, a.globalNotes(t), "import read write", "import read write")
	if n, err := a.s.MaterializePreinstalls(ctx); err != nil || n != 1 {
		t.Fatalf("MaterializePreinstalls = %d %v", n, err)
	}
	if len(a.place.placed) != 0 {
		t.Fatalf("placed %+v", a.place.placed)
	}
}

func TestInstallApp_AlreadyInstalledIsNotPlacedAgain(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	optIn(t, a.s, a.user, notes)
	a.installCalendar(t, a.user)
	a.place.placed = nil

	if _, err := a.s.InstallApp(ctx, a.user, session, model.InstallAppRequest{ID: notes.String()}); err != nil {
		t.Fatal(err)
	}
	a.installCalendar(t, a.user)
	if _, err := a.s.ApproveApp(ctx, a.user, session, approveReq(notes, notesApproval())); err != nil {
		t.Fatal(err)
	}
	if len(a.place.placed) != 0 {
		t.Fatalf("placed %+v", a.place.placed)
	}
}

func TestMoveApp(t *testing.T) {
	a := newAppsFixture(t)
	calendar := a.installCalendar(t, a.user)
	folder, after := vo.NewId(), vo.NewId().String()

	v, err := a.s.MoveApp(ctx, a.user, session, model.MoveAppRequest{ID: calendar.String(), AfterID: &after, FolderID: folder.String()})
	if err != nil {
		t.Fatal(err)
	}
	if want := (moveCall{user: a.user, app: calendar, after: after, folder: folder}); len(a.place.moved) != 1 || a.place.moved[0] != want {
		t.Fatalf("moved %+v, want %+v once", a.place.moved, want)
	}
	if v.ID != calendar.String() || v.FolderID == nil || *v.FolderID != folder.String() || v.SortKey != "a1" {
		t.Fatalf("view %+v, want the new place", v)
	}

	if _, err := a.s.MoveApp(ctx, a.user, session, model.MoveAppRequest{ID: calendar.String(), FolderID: folder.String()}); err != nil {
		t.Fatal(err)
	}
	if got := a.place.moved[1].after; got != "" {
		t.Fatalf("anchor %q for the front", got)
	}
}

func TestMoveApp_Refusals(t *testing.T) {
	a := newAppsFixture(t)
	never := a.globalNotes(t)
	gone := a.globalNotesAt(t, "https://gone.example.test")
	if err := a.s.repo.SetInstallUninstalled(ctx, a.user, gone, time.Now()); err != nil {
		t.Fatal(err)
	}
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
		_, err := a.s.MoveApp(ctx, a.user, session, model.MoveAppRequest{ID: c.id.String(), FolderID: vo.NewId().String()})
		if !hasCode(err, c.code) {
			t.Errorf("%s: %v, want %s", name, err, c.code)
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
	a.place.stand(a.user, alerts, &folder, "a7")
	a.place.stand(newUser(t, a.db, fixture.User{}), alerts, nil, "a1")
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
	a.place.stand(a.user, calendar, &folder, "a7")
	v, err = a.s.UpdateUserApp(ctx, a.user, session, model.AppIDRequest{ID: calendar.String()})
	check("update", v, err)
}

// A malformed stored sort key reaches the install as a validation error. It is
// one user's trouble: they get the app without a place, the others a place.
func TestInstallForUsers_GoesOnAfterAUserWithCorruptData(t *testing.T) {
	a := newAppsFixture(t)
	notes := a.globalNotes(t)
	newUser(t, a.db, fixture.User{})
	a.place.failAt, a.place.failWith = 1, errs.NewValidation("invalid sort key")
	var out bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	got, err := a.s.InstallForUsers(ctx, notes, nil)
	if err != nil || got.Installed != 2 {
		t.Fatalf("InstallForUsers = %+v %v, want 2 installed", got, err)
	}
	calls := a.place.placed
	if len(calls) != 2 || calls[0].user.Equal(calls[1].user) {
		t.Fatalf("placed %+v, want both users tried", calls)
	}
	for _, c := range calls {
		if in := a.install(t, c.user, notes); in == nil || in.State != model.AppInstallApproved {
			t.Errorf("install of %s = %+v", c.user, in)
		}
	}
	for _, want := range []string{"level=WARN", "user_id=" + calls[0].user.String(), "invalid sort key"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("log lacks %q: %s", want, out.String())
		}
	}
}

func TestInstallForUsers_NamesTheUserOfAnotherFailure(t *testing.T) {
	a := newAppsFixture(t)
	a.place.err = errPlacing
	_, err := a.s.InstallForUsers(ctx, a.globalNotes(t), nil)
	if !errors.Is(err, errPlacing) || !strings.Contains(err.Error(), a.user.String()) {
		t.Fatalf("err = %v, want the placer's with the user named", err)
	}
}

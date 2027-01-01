package server

import (
	"context"
	"slices"
	"testing"
	"time"

	accountrepo "github.com/econumo/econumo/internal/account/repo"
	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

// The folder is named in the user's stored language: the operator may install
// an app for a user who sends no request.
func TestAppPlacer_FolderInTheStoredLanguage(t *testing.T) {
	ctx := context.Background()
	for lang, want := range map[string]string{"ru": "Приложения", "en": "Apps", "xx": "Apps"} {
		t.Run(lang, func(t *testing.T) {
			r := newAppRig(t, dbtest.New(t))
			r.register(t, "placed@example.test", "placed-password-1")
			if _, err := r.db.Raw.ExecContext(ctx, r.db.Rebind("UPDATE users SET language = ?"), lang); err != nil {
				t.Fatal(err)
			}
			if _, err := r.auth.InstallForUsers(ctx, r.notes, nil); err != nil {
				t.Fatal(err)
			}
			if got := r.folderNames(t); got[len(got)-1] != want {
				t.Fatalf("folders %q, want %q last", got, want)
			}
		})
	}
}

func (r *appRig) folderNames(t *testing.T) []string {
	t.Helper()
	status, out := r.json(t, "GET", "/api/v1/account/get-folder-list", r.login(t, "placed@example.test", "placed-password-1"), nil)
	if status != 200 {
		t.Fatalf("get-folder-list: %d %v", status, out)
	}
	var names []string
	for _, f := range out["data"].(map[string]any)["items"].([]any) {
		names = append(names, f.(map[string]any)["name"].(string))
	}
	if len(names) == 0 {
		t.Fatal("no folder")
	}
	return names
}

// The whole path over HTTP: an install creates the folder, a move and the old
// order route write the one order, an uninstall keeps the place.
func TestAppPlacement_EndToEnd(t *testing.T) {
	r := newAppRig(t, dbtest.New(t), func(c *config.Config, _ *Seams) { c.AppsUserInstallDisabled = false })
	r.register(t, "placed@example.test", "placed-password-1")
	session := r.login(t, "placed@example.test", "placed-password-1")
	post := func(path string, body any) map[string]any {
		t.Helper()
		status, out := r.json(t, "POST", "/api/v1/"+path, session, body)
		if status != 200 {
			t.Fatalf("%s: %d %v", path, status, out)
		}
		data, _ := out["data"].(map[string]any)
		return data
	}
	list := func() (ids []string, place map[string]any) {
		t.Helper()
		place = map[string]any{}
		status, out := r.json(t, "GET", "/api/v1/apps/get-app-list", session, nil)
		if status != 200 {
			t.Fatalf("get-app-list: %d %v", status, out)
		}
		for _, v := range out["data"].([]any) {
			app := v.(map[string]any)
			ids = append(ids, app["id"].(string))
			place[app["id"].(string)] = app["folderId"]
		}
		return ids, place
	}

	notes := post("apps/install-app", map[string]any{"id": r.notes.String()})
	apps, _ := notes["folderId"].(string)
	if apps == "" || notes["sortKey"] == "" {
		t.Fatalf("the install answer names no place: %v", notes)
	}
	second := post("apps/install-app", map[string]any{"url": "https://second.example.test", "permissions": rigPermissions(true, false), "grant": []string{}})
	a, b := r.notes.String(), second["id"].(string)
	if second["folderId"] != apps {
		t.Fatalf("the second app is in %v, want the folder of the first, %s", second["folderId"], apps)
	}
	if ids, _ := list(); !slices.Equal(ids, []string{a, b}) {
		t.Fatalf("order %v", ids)
	}

	if v := post("apps/move-app", map[string]any{"id": b, "afterId": nil, "folderId": apps}); v["folderId"] != apps {
		t.Fatalf("move answered %v", v)
	}
	if ids, _ := list(); !slices.Equal(ids, []string{b, a}) {
		t.Fatalf("order after the move %v", ids)
	}
	post("apps/set-app-order", map[string]any{"ids": []string{a, b}})
	if ids, _ := list(); !slices.Equal(ids, []string{a, b}) {
		t.Fatalf("order after set-app-order %v", ids)
	}
	if n := r.count(t, "SELECT COUNT(*) FROM users_options WHERE name = 'apps_order'"); n != 0 {
		t.Fatal("set-app-order still writes the option")
	}

	main := post("account/create-folder", map[string]any{"name": "Daily"})["item"].(map[string]any)["id"]
	post("apps/move-app", map[string]any{"id": a, "afterId": nil, "folderId": main})
	post("apps/uninstall-app", map[string]any{"id": a})
	if _, place := list(); place[a] != main {
		t.Fatalf("the uninstalled app stands in %v, want it kept in %v", place[a], main)
	}
	if v := post("apps/install-app", map[string]any{"id": a}); v["folderId"] != main {
		t.Fatalf("put back in %v, want %v", v["folderId"], main)
	}

	r.register(t, "other@example.test", "other-password-1")
	status, _ := r.json(t, "POST", "/api/v1/apps/move-app", r.login(t, "other@example.test", "other-password-1"),
		map[string]any{"id": vo.NewId().String(), "folderId": main})
	if status != 400 {
		t.Fatalf("an app the caller does not see: %d", status)
	}
}

// app:install with one user whose stored account key is malformed: that user has
// the app without a place, and no folder half made for it; the other has both.
func TestAppInstall_OneUserWithAMalformedKey(t *testing.T) {
	ctx := context.Background()
	r := newAppRig(t, dbtest.New(t))
	f := fixture.New(t, r.db)
	broken, fine := f.User(fixture.User{Email: "broken@example.test"}), f.User(fixture.User{Email: "fine@example.test"})
	account := f.Account(fixture.Account{UserID: broken})
	if err := accountrepo.NewRepo(r.db.Engine, r.db.TX).SaveSortKey(ctx, vo.MustParseId(account), vo.MustParseId(broken), "!", time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err := r.auth.InstallForUsers(ctx, r.notes, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Installed < 2 {
		t.Fatalf("installed for %d users, want both", got.Installed)
	}
	for user, want := range map[string]int{broken: 0, fine: 1} {
		count := func(query string) (n int) {
			if err := r.db.Raw.QueryRowContext(ctx, r.db.Rebind(query), user).Scan(&n); err != nil {
				t.Fatal(err)
			}
			return n
		}
		if n := count("SELECT COUNT(*) FROM oauth_app_installs WHERE user_id = ? AND state = 'approved'"); n != 1 {
			t.Errorf("%d installs, want 1", n)
		}
		if n := count("SELECT COUNT(*) FROM app_placements WHERE user_id = ?"); n != want {
			t.Errorf("%d places, want %d", n, want)
		}
		if n := count("SELECT COUNT(*) FROM folders WHERE user_id = ?"); n != 2*want {
			t.Errorf("%d folders, want %d", n, 2*want)
		}
	}
}

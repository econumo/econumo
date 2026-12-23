package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/econumo/econumo/internal/config"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/server"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
	appuser "github.com/econumo/econumo/internal/user"
)

const deletingManifest = `{"version":1,"name":"App","permissions":["read"],"page":"/","dataDeletion":"/econumo/delete"}`

type wipedApps struct {
	owned, official string
}

// seedWipedApps gives user an app of their own and an official app, both
// signed in and asking for deletion, plus two that must not be asked: one
// never signed in and one without dataDeletion.
func seedWipedApps(t *testing.T, db *dbtest.DB, user string) wipedApps {
	t.Helper()
	f := fixture.New(t, db)
	app := func(origin, owner, manifest string) string {
		return f.OAuthClient(fixture.OAuthClient{Name: "App", RedirectURIs: []string{origin}, OwnerUserID: owner,
			IsGlobal: owner == "", AppOrigin: origin, AppManifest: manifest})
	}
	install := func(client, origin, connected string) {
		f.OAuthAppInstall(fixture.OAuthAppInstall{UserID: user, ClientID: client, Origin: origin,
			ApprovalID: vo.NewId().String(), ConnectedOrigin: connected})
	}
	out := wipedApps{
		owned:    app("https://own.wipe.test", user, deletingManifest),
		official: app("https://official.wipe.test", "", deletingManifest),
	}
	install(out.owned, "https://own.wipe.test", "https://own.wipe.test")
	install(out.official, "https://official.wipe.test", "https://official.wipe.test")
	neverOpened := app("https://never.wipe.test", "", deletingManifest)
	install(neverOpened, "https://never.wipe.test", "")
	silent := app("https://silent.wipe.test", "", `{"version":1,"name":"App","permissions":["read"],"page":"/"}`)
	install(silent, "https://silent.wipe.test", "https://silent.wipe.test")
	return out
}

func wantWipeDeletions(t *testing.T, db *dbtest.DB, user string, apps wipedApps) {
	t.Helper()
	if n := countRows(t, db, `SELECT COUNT(*) FROM users WHERE id = ?`, user); n != 0 {
		t.Fatal("the user row survived")
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM oauth_clients WHERE id = ?`, apps.owned); n != 0 {
		t.Fatal("the user's own app survived")
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM oauth_app_data_deletions WHERE user_id = ?`, user); n != 2 {
		t.Fatalf("%d requests, want 2", n)
	}
	for client, url := range map[string]string{
		apps.owned:    "https://own.wipe.test/econumo/delete",
		apps.official: "https://official.wipe.test/econumo/delete",
	} {
		if n := countRows(t, db, `SELECT COUNT(*) FROM oauth_app_data_deletions WHERE user_id = ? AND client_id = ? AND url = ? AND reason = ?`,
			user, client, url, model.AppDataDeletionUserDeleted); n != 1 {
			t.Fatalf("no user_deleted request for %s at %s", client, url)
		}
	}
}

func TestWipe_AdminDeleteAsksConnectedAppsToDeleteData(t *testing.T) {
	db := dbtest.New(t)
	cfg := config.Config{DatabaseDriver: db.Engine, CurrencyBase: "USD", RateLimitWindow: 15 * time.Minute, UserDeletionDays: 30,
		AppURL: "https://econumo.wipe.test"}
	built, err := server.BuildWithServices(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	uid, err := built.Users.AdminCreateUser(ctx, "Name", "apps@wipe.test", "secret-password")
	if err != nil {
		t.Fatal(err)
	}
	apps := seedWipedApps(t, db, uid.String())
	if err := built.Users.AdminMarkDeleted(ctx, "apps@wipe.test"); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM oauth_app_data_deletions`); n != 0 {
		t.Fatalf("the cancelable mark queued %d requests", n)
	}
	if out, err := built.Users.AdminDelete(ctx, "apps@wipe.test"); err != nil || out != appuser.WipeDone {
		t.Fatalf("AdminDelete = %q, %v", out, err)
	}
	wantWipeDeletions(t, db, uid.String(), apps)
}

// The desktop marks and wipes in one transaction, through the same Erase.
// The desktop app serves no OAuth, so no app could be connected there and
// nothing would be queued: the issuer is set by hand to see its wipe queue.
func TestWipe_DesktopDeletionAsksConnectedAppsToDeleteData(t *testing.T) {
	db := dbtest.NewSQLite(t)
	cfg := baseTestConfig(db.Engine)
	if err := config.ApplyDesktopMode(&cfg); err != nil {
		t.Fatal(err)
	}
	cfg.DesktopKey = testDesktopKey
	cfg.AppURL = "http://127.0.0.1:8181"
	ts := httptest.NewServer(server.BuildAPI(cfg, db.Raw, server.Seams{Avatars: appuser.FixedAvatarPicker(appuser.DefaultAvatar)}))
	t.Cleanup(ts.Close)
	token, alice := createDesktopProfile(t, ts, `{"name":"Alice","email":"alice@example.test","password":"alice-secret-1"}`)
	apps := seedWipedApps(t, db, alice)
	code := requestDesktopDeletion(t, ts, token, "alice-secret-1")
	if status, raw := keyedCall(t, ts, http.MethodPost, "/api/v1/user/schedule-user-deletion", token, `{"code":"`+code+`"}`); status != http.StatusOK {
		t.Fatalf("schedule-user-deletion = %d %s", status, raw)
	}
	wantWipeDeletions(t, db, alice, apps)
}

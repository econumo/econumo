package server_test

import (
	"context"
	"testing"
	"time"

	accountrepo "github.com/econumo/econumo/internal/account/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

// appsOnlyFolder seeds the folder new apps go to, holding one app.
func (e *onbEnv) appsOnlyFolder(position int) {
	e.t.Helper()
	ctx, user := context.Background(), vo.MustParseId(e.user)
	folder := vo.MustParseId(e.f.Folder(fixture.Folder{UserID: e.user, Name: "Apps", Position: position}))
	app := vo.MustParseId(e.f.OAuthClient(fixture.OAuthClient{Name: "Checklists", IsGlobal: true, AppOrigin: "https://checklists.example.test"}))
	folders := accountrepo.NewFolderRepo(e.db.Engine, e.db.TX)
	if err := folders.SetAppsFolder(ctx, user, folder); err != nil {
		e.t.Fatal(err)
	}
	if err := folders.SavePlacement(ctx, user, model.AppPlacement{AppID: app, FolderID: &folder, SortKey: "a5"}, time.Now()); err != nil {
		e.t.Fatal(err)
	}
}

func (e *onbEnv) folderOf(account string) string {
	e.t.Helper()
	return e.str(`SELECT f.name FROM folders f JOIN accounts_folders af ON af.folder_id = f.id WHERE af.account_id = ?`, account)
}

// An account whose folder the user did not choose never lands among the apps
// nor in a hidden folder, whichever way it arrives.
func TestDefaultFolder_SkipsAppsOnly(t *testing.T) {
	worlds := []struct {
		name string
		seed func(e *onbEnv)
		want string
	}{
		{"Apps first", func(e *onbEnv) {
			e.appsOnlyFolder(0)
			e.f.Folder(fixture.Folder{UserID: e.user, Name: "Later", Position: 2})
			e.f.Folder(fixture.Folder{UserID: e.user, Name: "Bank", Position: 1})
		}, "Bank"},
		{"only Apps", func(e *onbEnv) { e.appsOnlyFolder(0) }, "General"},
		{"Apps and a hidden folder", func(e *onbEnv) {
			e.f.Folder(fixture.Folder{UserID: e.user, Name: "General", Position: 0, Hidden: true})
			e.appsOnlyFolder(1)
		}, "General"},
	}
	ways := map[string]func(e *onbEnv) []string{
		"save-accounts": func(e *onbEnv) []string {
			status, data := e.post("/api/v1/onboarding/save-accounts", accountsBody(fixture.USD, nil,
				[4]string{"a", "Cash", "", fixture.USD}, [4]string{"b", "Card", "", fixture.USD}))
			if status != 200 {
				e.t.Fatalf("status %d: %v", status, data)
			}
			ids := stringMap(e.t, data["accounts"])
			return []string{ids["a"], ids["b"]}
		},
		"unhide": func(e *onbEnv) []string {
			archive := e.f.Folder(fixture.Folder{UserID: e.user, Name: "Archiv", Position: 9, Hidden: true})
			parked := e.f.Account(fixture.Account{UserID: e.user, Name: "Parked"})
			e.f.AccountInFolder(archive, parked)
			status, data := e.post("/api/v1/onboarding/save-accounts", map[string]any{"mainCurrencyId": fixture.USD, "unhide": []string{parked}})
			if status != 200 {
				e.t.Fatalf("status %d: %v", status, data)
			}
			return []string{parked}
		},
		"import-transaction-list": func(e *onbEnv) []string {
			e.importChunk("Account,Date,Amount,Category,Note,Payee\nCash,2026-01-10,-5,,,\nCard,2026-01-11,-6,,,\n")
			return []string{e.idByName("accounts", "Cash"), e.idByName("accounts", "Card")}
		},
	}
	for way, add := range ways {
		for _, w := range worlds {
			t.Run(way+"/"+w.name, func(t *testing.T) {
				e := newOnbEnv(t, stepNow)
				w.seed(e)
				for _, id := range add(e) {
					if got := e.folderOf(id); got != w.want {
						t.Errorf("landed in %q, want %q", got, w.want)
					}
				}
				if n := e.count(`SELECT COUNT(*) FROM folders WHERE user_id = ? AND name = ? AND is_visible = ?`, e.user, w.want, true); n != 1 {
					t.Errorf("%d visible folders named %q, want 1", n, w.want)
				}
			})
		}
	}
}

// A row whose account is refused (the name is too short) leaves no folder made
// or shown again for it, while the rest of the file is imported.
func TestImport_RefusedAccountLeavesTheFolders(t *testing.T) {
	for name, hidden := range map[string]bool{"no General": false, "a hidden General": true} {
		t.Run(name, func(t *testing.T) {
			e := newOnbEnv(t, stepNow)
			e.appsOnlyFolder(1)
			want := 1
			if hidden {
				e.f.Folder(fixture.Folder{UserID: e.user, Name: "General", Position: 0, Hidden: true})
				want = 2
			}
			// An account that exists, so that one row imports.
			e.f.Account(fixture.Account{UserID: e.user, Name: "Cash"})
			e.importChunk("Account,Date,Amount,Category,Note,Payee\nAb,2026-01-10,-5,,,\nCash,2026-01-11,-6,,,\n")
			if n := e.count(`SELECT COUNT(*) FROM accounts WHERE user_id = ?`, e.user); n != 1 {
				t.Fatalf("%d accounts, want only Cash", n)
			}
			if n := e.count(`SELECT COUNT(*) FROM folders WHERE user_id = ?`, e.user); n != want {
				t.Errorf("%d folders, want %d", n, want)
			}
			if n := e.count(`SELECT COUNT(*) FROM folders WHERE user_id = ? AND is_visible = ?`, e.user, true); n != 1 {
				t.Errorf("%d visible folders, want only Apps", n)
			}
		})
	}
}

// A repeated save-accounts, with the same Idempotency-Key or a new one, makes no
// second folder.
func TestSaveAccounts_ReplayMakesNoSecondFolder(t *testing.T) {
	e := newOnbEnv(t, stepNow)
	e.appsOnlyFolder(0)
	body := accountsBody(fixture.USD, nil, [4]string{"a", "Cash", "", fixture.USD})
	key := fixture.NewID()
	if status, data := e.postKey("/api/v1/onboarding/save-accounts", key, body); status != 200 {
		t.Fatalf("status %d: %v", status, data)
	}
	status, data := e.postKey("/api/v1/onboarding/save-accounts", key, body)
	wantStepReplay(t, status, data)
	if status, data := e.postKey("/api/v1/onboarding/save-accounts", fixture.NewID(), body); status != 200 {
		t.Fatalf("status %d: %v", status, data)
	}
	if n := e.count(`SELECT COUNT(*) FROM folders WHERE user_id = ?`, e.user); n != 2 {
		t.Errorf("%d folders, want Apps and one General", n)
	}
}

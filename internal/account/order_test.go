package account_test

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	appaccount "github.com/econumo/econumo/internal/account"
	accountrepo "github.com/econumo/econumo/internal/account/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	orderUser  = "11111111-1111-1111-1111-111111111111"
	orderOther = "22222222-2222-2222-2222-222222222222"

	// The ids sort in this order, which is what breaks a tie between equal keys.
	rowA   = "aaaa1111-0000-7000-8000-0000000000a1"
	rowApp = "aaaa1111-0000-7000-8000-0000000000a2"
	rowB   = "aaaa1111-0000-7000-8000-0000000000a3"
	rowC   = "aaaa1111-0000-7000-8000-0000000000a4"
)

type orderEnv struct {
	*fixture.Builder
	t       *testing.T
	svc     *appaccount.Service
	repo    *accountrepo.Repo
	folders *accountrepo.FolderRepo
	user    vo.Id
}

func newOrderEnv(t *testing.T) *orderEnv {
	t.Helper()
	db := dbtest.New(t)
	f := fixture.New(t, db)
	f.User(fixture.User{ID: orderUser, Name: "Ann"})
	f.User(fixture.User{ID: orderOther, Name: "Ben"})
	return &orderEnv{
		Builder: f, t: t,
		svc:     newAccessSvc(t, db),
		repo:    accountrepo.NewRepo(db.Engine, db.TX),
		folders: accountrepo.NewFolderRepo(db.Engine, db.TX),
		user:    vo.MustParseId(orderUser),
	}
}

func (e *orderEnv) account(id string, key sortkey.Key) {
	e.t.Helper()
	e.Account(fixture.Account{ID: id, UserID: orderUser})
	if key == "" {
		return
	}
	if err := e.repo.SaveSortKey(context.Background(), vo.MustParseId(id), e.user, key, time.Now()); err != nil {
		e.t.Fatalf("SaveSortKey: %v", err)
	}
}

// client seeds an app without a place.
func (e *orderEnv) client(id string) {
	e.t.Helper()
	e.OAuthClient(fixture.OAuthClient{ID: id, Name: "Checklists", IsGlobal: true, AppOrigin: "https://" + id + ".test"})
}

func (e *orderEnv) app(id, folder string, key sortkey.Key) {
	e.t.Helper()
	e.client(id)
	p := model.AppPlacement{AppID: vo.MustParseId(id), SortKey: key}
	if folder != "" {
		fid := vo.MustParseId(folder)
		p.FolderID = &fid
	}
	if err := e.folders.SavePlacement(context.Background(), e.user, p, time.Now()); err != nil {
		e.t.Fatalf("SavePlacement: %v", err)
	}
}

// appsFolder seeds the marked folder holding one app.
func (e *orderEnv) appsFolder(name string, position int) string {
	e.t.Helper()
	id := e.Folder(fixture.Folder{UserID: orderUser, Name: name, Position: position})
	if err := e.folders.SetAppsFolder(context.Background(), e.user, vo.MustParseId(id)); err != nil {
		e.t.Fatalf("SetAppsFolder: %v", err)
	}
	e.app(rowApp, id, "a5")
	return id
}

// keys reads the keys of the user's rows of both kinds, by row id.
func (e *orderEnv) keys() map[string]sortkey.Key {
	e.t.Helper()
	keys, err := e.repo.SortKeysByUser(context.Background(), e.user)
	if err != nil {
		e.t.Fatalf("SortKeysByUser: %v", err)
	}
	for _, p := range e.placements() {
		keys[p.AppID.String()] = p.SortKey
	}
	return keys
}

func (e *orderEnv) placements() []model.AppPlacement {
	e.t.Helper()
	list, err := e.folders.PlacementsByUser(context.Background(), e.user)
	if err != nil {
		e.t.Fatalf("PlacementsByUser: %v", err)
	}
	return list
}

func (e *orderEnv) wantOrder(want ...string) {
	e.t.Helper()
	keys := e.keys()
	got := make([]string, 0, len(keys))
	for id := range keys {
		got = append(got, id)
	}
	slices.SortFunc(got, func(a, b string) int {
		return cmp.Or(cmp.Compare(keys[a], keys[b]), cmp.Compare(a, b))
	})
	if !slices.Equal(got, want) {
		e.t.Fatalf("order = %v, want %v (keys %v)", got, want, keys)
	}
}

func (e *orderEnv) wantAppIn(folder string) {
	e.t.Helper()
	for _, p := range e.placements() {
		if p.AppID.String() != rowApp {
			continue
		}
		if p.FolderID == nil || p.FolderID.String() != folder {
			e.t.Fatalf("the app's folder = %v, want %s", p.FolderID, folder)
		}
		return
	}
	e.t.Fatal("the app has no placement")
}

// move puts the account after the row ("" = front) and returns the answer.
func (e *orderEnv) move(id, after string, folder *string) []model.AccountResult {
	e.t.Helper()
	req := model.MoveAccountRequest{Id: id, FolderId: folder}
	if after != "" {
		req.AfterId = &after
	}
	res, err := e.svc.MoveAccount(context.Background(), e.user, req)
	if err != nil {
		e.t.Fatalf("MoveAccount: %v", err)
	}
	return res.Items
}

func (e *orderEnv) create(folderID string) (model.AccountResult, error) {
	e.t.Helper()
	res, err := e.svc.CreateAccount(context.Background(), e.user, model.CreateAccountRequest{
		Name: "Cash", CurrencyId: fixture.USD, FolderId: folderID, Balance: vo.NewFlexString("0"), Icon: "wallet",
	})
	if err != nil {
		return model.AccountResult{}, err
	}
	return res.Item, nil
}

// invite shares an account of the other user, for orderUser to accept.
func (e *orderEnv) invite() string {
	e.t.Helper()
	id := e.Account(fixture.Account{UserID: orderOther, Name: "Joint"})
	e.AccountAccessPending(id, orderUser, int(model.RoleUser))
	return id
}

func (e *orderEnv) accept(accountID, folderID string) error {
	_, err := e.svc.AcceptAccess(context.Background(), e.user, model.AcceptAccountAccessRequest{AccountId: accountID, FolderId: folderID})
	return err
}

func (e *orderEnv) list() []model.AccountResult {
	e.t.Helper()
	res, err := e.svc.GetAccountList(context.Background(), e.user)
	if err != nil {
		e.t.Fatalf("GetAccountList: %v", err)
	}
	return res.Items
}

// folderNames maps the user's folder ids to names.
func (e *orderEnv) folderNames() map[string]string {
	e.t.Helper()
	list, err := e.folders.ListByUser(context.Background(), e.user)
	if err != nil {
		e.t.Fatalf("ListByUser: %v", err)
	}
	out := make(map[string]string, len(list))
	for _, f := range list {
		out[f.ID.String()] = f.Name
	}
	return out
}

func wantFieldCode(t *testing.T, err error, field, code string) {
	t.Helper()
	var ve *errs.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("err = %v, want a ValidationError", err)
	}
	if len(ve.Fields) != 1 || ve.Fields[0].Key != field || ve.Fields[0].Code != code {
		t.Fatalf("fields = %+v, want %s on %s", ve.Fields, code, field)
	}
}

func TestMoveAccount_AfterAnApp(t *testing.T) {
	e := newOrderEnv(t)
	folder := e.Folder(fixture.Folder{UserID: orderUser})
	e.account(rowA, "a1")
	e.app(rowApp, folder, "a2")
	e.account(rowB, "a3")

	e.move(rowB, rowA, &folder)
	e.wantOrder(rowA, rowB, rowApp)

	items := e.move(rowB, rowApp, &folder)
	e.wantOrder(rowA, rowApp, rowB)
	for i, id := range []string{rowA, rowB} {
		if items[i].Id != id || items[i].Position != i {
			t.Errorf("item %d = %s at position %d, want %s at %d: apps take no position", i, items[i].Id, items[i].Position, id, i)
		}
	}
}

func TestMoveAccount_RepairsRepeatedKeys(t *testing.T) {
	e := newOrderEnv(t)
	folder := e.Folder(fixture.Folder{UserID: orderUser})
	e.account(rowA, "a1")
	e.app(rowApp, folder, "a1")
	e.account(rowB, "a1")
	e.account(rowC, "a0")

	e.move(rowC, rowApp, nil)
	e.wantOrder(rowA, rowApp, rowC, rowB)
	e.wantAppIn(folder)
}

func TestMoveAccount_RepairsKeylessAccountsAroundAnApp(t *testing.T) {
	e := newOrderEnv(t)
	folder := e.Folder(fixture.Folder{UserID: orderUser})
	e.account(rowA, "")
	e.account(rowB, "")
	e.account(rowC, "a3")
	e.app(rowApp, folder, "a0")

	e.move(rowC, rowA, nil)
	e.wantOrder(rowA, rowC, rowB, rowApp)
	e.wantAppIn(folder)
}

func TestMoveAccount_DeletedFolder(t *testing.T) {
	e := newOrderEnv(t)
	folder := e.Folder(fixture.Folder{UserID: orderUser})
	e.account(rowA, "a1")
	e.AccountInFolder(folder, rowA)

	gone := vo.NewId().String()
	e.move(rowA, "", &gone)
	items := e.list()
	if len(items) != 1 || items[0].Id != rowA || items[0].FolderId != nil {
		t.Fatalf("list = %+v, want the account without a folder", items)
	}
}

func TestCreateAccount_KeyPastApps(t *testing.T) {
	e := newOrderEnv(t)
	folder := e.Folder(fixture.Folder{UserID: orderUser})
	e.account(rowA, "a1")
	e.app(rowApp, folder, "a7")

	created, err := e.create(folder)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	e.wantOrder(rowA, rowApp, created.Id)
}

func TestAcceptAccess_KeyPastApps(t *testing.T) {
	e := newOrderEnv(t)
	folder := e.Folder(fixture.Folder{UserID: orderUser})
	e.account(rowA, "a1")
	e.app(rowApp, folder, "a7")
	shared := e.invite()

	if err := e.accept(shared, folder); err != nil {
		t.Fatalf("AcceptAccess: %v", err)
	}
	e.wantOrder(rowA, rowApp, shared)
}

func TestAccountResults_CarryTheSortKey(t *testing.T) {
	e := newOrderEnv(t)
	ctx := context.Background()
	folder := e.Folder(fixture.Folder{UserID: orderUser})
	e.account(rowA, "a1")
	pending := e.invite()

	created, err := e.create(folder)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if want := string(e.keys()[created.Id]); want == "" || created.SortKey != want {
		t.Errorf("created sortKey = %q, want the stored %q", created.SortKey, want)
	}
	updated, err := e.svc.UpdateAccount(ctx, e.user, model.UpdateAccountRequest{
		Id: rowA, Name: "Renamed", Icon: "wallet", Balance: vo.NewFlexString("0"), UpdatedAt: "2026-01-02 03:04:05",
	})
	if err != nil {
		t.Fatalf("UpdateAccount: %v", err)
	}
	if updated.Item.SortKey != "a1" {
		t.Errorf("updated sortKey = %q, want a1", updated.Item.SortKey)
	}

	want := map[string]string{rowA: "a1", created.Id: created.SortKey, pending: ""}
	items := e.list()
	if len(items) != len(want) {
		t.Fatalf("list holds %d accounts, want %d", len(items), len(want))
	}
	for _, it := range items {
		if it.SortKey != want[it.Id] {
			t.Errorf("listed %s sortKey = %q, want %q", it.Id, it.SortKey, want[it.Id])
		}
	}
}

func TestReplaceFolder_MovesApps(t *testing.T) {
	e := newOrderEnv(t)
	main := e.Folder(fixture.Folder{UserID: orderUser, Name: "Main"})
	apps := e.appsFolder("Apps", 1)
	e.account(rowA, "a1")
	e.AccountInFolder(apps, rowA)

	if _, err := e.svc.ReplaceFolder(context.Background(), e.user, model.ReplaceFolderRequest{Id: apps, ReplaceId: main}); err != nil {
		t.Fatalf("ReplaceFolder: %v", err)
	}
	e.wantAppIn(main)
	e.wantOrder(rowA, rowApp)
	if got := e.list()[0].FolderId; got == nil || *got != main {
		t.Errorf("the account's folder = %v, want %s", got, main)
	}
	if _, ok := e.folderNames()[apps]; ok {
		t.Error("the replaced folder still exists")
	}
}

func TestReplaceFolder_SameFolder(t *testing.T) {
	e := newOrderEnv(t)
	folder := e.Folder(fixture.Folder{UserID: orderUser})
	e.account(rowA, "a1")
	e.AccountInFolder(folder, rowA)

	_, err := e.svc.ReplaceFolder(context.Background(), e.user, model.ReplaceFolderRequest{Id: folder, ReplaceId: folder})
	wantFieldCode(t, err, "replaceId", errs.CodeInvalidChoice)
	if got := e.list()[0].FolderId; got == nil || *got != folder {
		t.Errorf("the account's folder = %v, want %s", got, folder)
	}
}

// A blank folderId is allowed while the user has no account and a folder holds
// an app, for a new account and an accepted one alike.
func TestCreateAccount_BlankFolder_AppsOnly(t *testing.T) {
	ways := map[string]func(e *orderEnv, folderID string) error{
		"create": func(e *orderEnv, folderID string) error {
			_, err := e.create(folderID)
			return err
		},
		"accept": func(e *orderEnv, folderID string) error {
			return e.accept(e.invite(), folderID)
		},
	}
	cases := []struct {
		name string
		seed func(e *orderEnv)
		want string // the name of the folder the account lands in
	}{
		{"only Apps", func(e *orderEnv) { e.appsFolder("Apps", 0) }, "General"},
		{"an empty folder before Apps", func(e *orderEnv) {
			e.Folder(fixture.Folder{UserID: orderUser, Name: "General", Position: 0})
			e.appsFolder("Apps", 1)
		}, "General"},
		{"the first empty folder by position", func(e *orderEnv) {
			e.appsFolder("Apps", 0)
			e.Folder(fixture.Folder{UserID: orderUser, Name: "Later", Position: 2})
			e.Folder(fixture.Folder{UserID: orderUser, Name: "Sooner", Position: 1})
		}, "Sooner"},
		{"a hidden empty folder", func(e *orderEnv) {
			e.Folder(fixture.Folder{UserID: orderUser, Name: "Old", Position: 0, Hidden: true})
			e.appsFolder("Apps", 1)
		}, "General"},
		{"a hidden General", func(e *orderEnv) {
			e.Folder(fixture.Folder{UserID: orderUser, Name: "General", Position: 0, Hidden: true})
			e.appsFolder("Apps", 1)
		}, "General"},
		{"an empty Apps folder, its app moved", func(e *orderEnv) {
			apps := e.appsFolder("Apps", 0)
			tools := e.Folder(fixture.Folder{UserID: orderUser, Name: "Tools", Position: 1})
			if err := e.folders.MovePlacements(context.Background(), vo.MustParseId(apps), vo.MustParseId(tools), time.Now()); err != nil {
				e.t.Fatal(err)
			}
		}, "General"},
		{"an Apps folder whose app is gone for good", func(e *orderEnv) {
			e.Folder(fixture.Folder{UserID: orderUser, Name: "General", Position: 0})
			apps := e.Folder(fixture.Folder{UserID: orderUser, Name: "Apps", Position: 1})
			if err := e.folders.SetAppsFolder(context.Background(), e.user, vo.MustParseId(apps)); err != nil {
				e.t.Fatal(err)
			}
		}, "General"},
		{"Apps renamed General", func(e *orderEnv) { e.appsFolder("General", 0) }, "General 2"},
	}
	for way, add := range ways {
		for _, tc := range cases {
			t.Run(way+"/"+tc.name, func(t *testing.T) {
				e := newOrderEnv(t)
				tc.seed(e)
				if err := add(e, ""); err != nil {
					t.Fatalf("blank folderId: %v", err)
				}
				items := e.list()
				if len(items) != 1 || items[0].FolderId == nil {
					t.Fatalf("list = %+v, want one account in a folder", items)
				}
				if got := e.folderNames()[*items[0].FolderId]; got != tc.want {
					t.Errorf("landed in %q, want %q", got, tc.want)
				}
			})
		}
		t.Run(way+"/with an account already", func(t *testing.T) {
			e := newOrderEnv(t)
			e.appsFolder("Apps", 0)
			e.account(rowA, "a1")
			wantFieldCode(t, add(e, ""), "folderId", errs.CodeIsBlank)
		})
		t.Run(way+"/folders without an app", func(t *testing.T) {
			e := newOrderEnv(t)
			e.Folder(fixture.Folder{UserID: orderUser})
			wantFieldCode(t, add(e, ""), "folderId", errs.CodeIsBlank)
		})
		t.Run(way+"/an unknown folder", func(t *testing.T) {
			e := newOrderEnv(t)
			e.appsFolder("Apps", 0)
			if _, ok := errs.AsNotFound(add(e, vo.NewId().String())); !ok {
				t.Fatal("want a NotFoundError")
			}
			if n := len(e.folderNames()); n != 1 {
				t.Errorf("%d folders, want the one", n)
			}
		})
	}
}

// The folder for an account nobody chose a folder for. Unlike a blank folderId
// it is also picked for a user who has accounts.
func TestDefaultFolder(t *testing.T) {
	cases := []struct {
		name string
		seed func(e *orderEnv)
		want string
		made int
	}{
		{"no folder", func(*orderEnv) {}, "General", 1},
		{"an apps-only folder first", func(e *orderEnv) {
			e.appsFolder("Apps", 0)
			e.Folder(fixture.Folder{UserID: orderUser, Name: "Bank", Position: 1})
		}, "Bank", 0},
		{"an unmarked apps-only folder first", func(e *orderEnv) {
			e.app(rowApp, e.Folder(fixture.Folder{UserID: orderUser, Name: "Tools", Position: 0}), "a5")
			e.Folder(fixture.Folder{UserID: orderUser, Name: "Bank", Position: 1})
		}, "Bank", 0},
		{"Apps holding an account too", func(e *orderEnv) {
			apps := e.appsFolder("Apps", 0)
			e.Folder(fixture.Folder{UserID: orderUser, Name: "Bank", Position: 1})
			e.account(rowA, "a1")
			e.AccountInFolder(apps, rowA)
		}, "Apps", 0},
		{"Apps holding a deleted account", func(e *orderEnv) {
			apps := e.appsFolder("Apps", 0)
			e.Folder(fixture.Folder{UserID: orderUser, Name: "Bank", Position: 1})
			e.account(rowA, "a1")
			e.AccountInFolder(apps, rowA)
			if _, err := e.svc.DeleteAccount(context.Background(), e.user, model.DeleteAccountRequest{Id: rowA}); err != nil {
				e.t.Fatal(err)
			}
		}, "Bank", 0},
		{"a hidden General with an account is shown again", func(e *orderEnv) {
			hidden := e.Folder(fixture.Folder{UserID: orderUser, Name: "General", Position: 0, Hidden: true})
			e.account(rowA, "a1")
			e.AccountInFolder(hidden, rowA)
			e.appsFolder("Apps", 1)
		}, "General", 0},
		{"a hidden General with only an app is not", func(e *orderEnv) {
			hidden := e.Folder(fixture.Folder{UserID: orderUser, Name: "General", Position: 0, Hidden: true})
			e.app(rowApp, hidden, "a5")
		}, "General 2", 1},
		{"a visible folder before a hidden General", func(e *orderEnv) {
			e.Folder(fixture.Folder{UserID: orderUser, Name: "General", Position: 0, Hidden: true})
			e.Folder(fixture.Folder{UserID: orderUser, Name: "Bank", Position: 1})
		}, "Bank", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newOrderEnv(t)
			tc.seed(e)
			before := len(e.folderNames())
			for range 2 {
				id, err := e.svc.DefaultFolder(context.Background(), e.user)
				if err != nil {
					t.Fatalf("DefaultFolder: %v", err)
				}
				if got := e.folderNames()[id.String()]; got != tc.want {
					t.Errorf("default folder %q, want %q", got, tc.want)
				}
				f, err := e.folders.GetByID(context.Background(), id)
				if err != nil {
					t.Fatal(err)
				}
				if !f.IsVisible {
					t.Error("the default folder is hidden")
				}
			}
			if made := len(e.folderNames()) - before; made != tc.made {
				t.Errorf("%d folders made, want %d", made, tc.made)
			}
		})
	}
}

func TestDefaultFolder_TwoHiddenGenerals(t *testing.T) {
	e := newOrderEnv(t)
	first := e.Folder(fixture.Folder{UserID: orderUser, Name: "General", Position: 0, Hidden: true})
	e.Folder(fixture.Folder{UserID: orderUser, Name: "General", Position: 1, Hidden: true})
	got, err := e.svc.DefaultFolder(context.Background(), e.user)
	if err != nil || got.String() != first {
		t.Fatalf("DefaultFolder = %s %v, want the first, %s", got, err, first)
	}
}

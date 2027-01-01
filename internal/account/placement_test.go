package account_test

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	rowApp2 = "aaaa1111-0000-7000-8000-0000000000a5"
	rowApp3 = "aaaa1111-0000-7000-8000-0000000000a6"
	rowNew  = "aaaa1111-0000-7000-8000-0000000000a7"
)

var rowNames = map[string]string{
	rowA: "A", rowB: "B", rowC: "C", rowApp: "app1", rowApp2: "app2", rowApp3: "app3", rowNew: "new",
}

func (e *orderEnv) folder(name string, position int) string {
	e.t.Helper()
	return e.Folder(fixture.Folder{UserID: orderUser, Name: name, Position: position})
}

func (e *orderEnv) hiddenFolder(name string, position int) string {
	e.t.Helper()
	return e.Folder(fixture.Folder{UserID: orderUser, Name: name, Position: position, Hidden: true})
}

func (e *orderEnv) accountIn(folder, id string, key sortkey.Key) {
	e.t.Helper()
	e.account(id, key)
	e.AccountInFolder(folder, id)
}

// wantLayout compares the user's folders in order, each as "Name: rows", with
// the accounts without a folder last.
func (e *orderEnv) wantLayout(want ...string) {
	e.t.Helper()
	ctx := context.Background()
	folders, err := e.folders.ListByUser(ctx, e.user)
	if err != nil {
		e.t.Fatalf("ListByUser: %v", err)
	}
	slices.SortFunc(folders, func(a, b *model.Folder) int { return cmp.Compare(a.SortKey, b.SortKey) })
	members, err := e.folders.MembershipsByUser(ctx, e.user)
	if err != nil {
		e.t.Fatalf("MembershipsByUser: %v", err)
	}
	folderOf := map[string]string{}
	for folder, ids := range members {
		for _, id := range ids {
			folderOf[id] = folder
		}
	}
	for _, p := range e.placements() {
		folderOf[p.AppID.String()] = p.FolderID.String()
	}
	keys := e.keys()
	rows := make([]string, 0, len(keys))
	for id := range keys {
		rows = append(rows, id)
	}
	slices.SortFunc(rows, func(a, b string) int {
		return cmp.Or(cmp.Compare(keys[a], keys[b]), cmp.Compare(a, b))
	})
	line := func(name, folder string) string {
		out := name + ":"
		for _, id := range rows {
			if folderOf[id] == folder {
				out += " " + rowNames[id]
			}
		}
		return out
	}
	var got []string
	for _, f := range folders {
		got = append(got, line(f.Name, f.ID.String()))
	}
	if loose := line("none", ""); loose != "none:" {
		got = append(got, loose)
	}
	if !slices.Equal(got, want) {
		e.t.Fatalf("layout:\n  %s\nwant:\n  %s\nkeys: %v", strings.Join(got, "\n  "), strings.Join(want, "\n  "), keys)
	}
}

func (e *orderEnv) moveApp(after, folder string) {
	e.t.Helper()
	id := vo.MustParseId(folder)
	if err := e.svc.MoveApp(context.Background(), e.user, vo.MustParseId(rowNew), after, &id); err != nil {
		e.t.Fatalf("MoveApp: %v", err)
	}
}

func TestMoveApp_BetweenKeylessAccounts(t *testing.T) {
	e := newOrderEnv(t)
	main := e.folder("Main", 0)
	e.account(rowA, "")
	e.account(rowB, "")
	e.app(rowNew, main, "a5")

	e.moveApp(rowA, main)
	e.wantOrder(rowA, rowNew, rowB)
}

func TestMoveApp_MissingAnchorAppends(t *testing.T) {
	e := newOrderEnv(t)
	main, other := e.folder("Main", 0), e.folder("Other", 1)
	e.app(rowNew, main, "a0")
	e.accountIn(other, rowA, "a1")
	e.accountIn(other, rowB, "a2")

	e.moveApp(vo.NewId().String(), other)
	e.wantLayout("Main:", "Other: A B new")
}

func TestMoveApp_FirstPlacement(t *testing.T) {
	e := newOrderEnv(t)
	e.client(rowNew)
	main := e.folder("Main", 0)
	e.accountIn(main, rowA, "a1")
	e.accountIn(main, rowB, "a2")

	e.moveApp(rowA, main)
	e.wantLayout("Main: A new B")
}

func TestMoveApp_ForeignFolder(t *testing.T) {
	e := newOrderEnv(t)
	main := e.folder("Main", 0)
	e.app(rowNew, main, "a1")
	foreign := vo.MustParseId(e.Folder(fixture.Folder{UserID: orderOther}))

	err := e.svc.MoveApp(context.Background(), e.user, vo.MustParseId(rowNew), "", &foreign)
	if _, ok := errs.AsAccessDenied(err); !ok {
		t.Fatalf("err = %v, want AccessDenied", err)
	}
	e.wantLayout("Main: new")
}

func TestMoveApp_Front(t *testing.T) {
	e := newOrderEnv(t)
	main, other := e.folder("Main", 0), e.folder("Other", 1)
	e.accountIn(main, rowA, "a1")
	e.accountIn(other, rowB, "a2")
	e.app(rowNew, main, "a3")

	e.moveApp("", other)
	e.wantLayout("Main: A", "Other: new B")
	e.wantOrder(rowNew, rowA, rowB)
}

func TestMoveApp_OutOfItsFolderAndBack(t *testing.T) {
	e := newOrderEnv(t)
	main := e.folder("Main", 0)
	e.accountIn(main, rowA, "a1")
	e.app(rowNew, main, "a2")
	e.app(rowApp, main, "a3")

	// The second time the app stands in no folder already.
	for range 2 {
		if err := e.svc.MoveApp(context.Background(), e.user, vo.MustParseId(rowNew), rowA, nil); err != nil {
			t.Fatalf("MoveApp: %v", err)
		}
		e.wantLayout("Main: A app1")
	}
	e.moveApp(rowA, main)
	e.wantLayout("Main: A new app1")
}

func TestAppPlacements_FolderFirst(t *testing.T) {
	e := newOrderEnv(t)
	second, first, gone := e.folder("Second", 1), e.folder("First", 0), e.folder("Gone", 2)
	e.app(rowNew, gone, "a0")
	e.app(rowApp3, second, "a1")
	e.app(rowApp2, first, "a5")
	e.app(rowApp, first, "a5")
	if err := e.folders.Delete(context.Background(), vo.MustParseId(gone)); err != nil {
		t.Fatal(err)
	}

	list, err := e.svc.AppPlacements(context.Background(), e.user)
	if err != nil {
		t.Fatalf("AppPlacements: %v", err)
	}
	var got []string
	for _, p := range list {
		got = append(got, rowNames[p.AppID.String()])
	}
	if want := []string{"app1", "app2", "app3"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
	if list[2].FolderID.String() != second || list[2].SortKey != "a1" {
		t.Errorf("placements = %+v", list)
	}
}

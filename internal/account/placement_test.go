package account_test

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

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

func (e *orderEnv) mark(folder string) {
	e.t.Helper()
	if err := e.folders.SetAppsFolder(context.Background(), e.user, vo.MustParseId(folder)); err != nil {
		e.t.Fatalf("SetAppsFolder: %v", err)
	}
}

func (e *orderEnv) accountIn(folder, id string, key sortkey.Key) {
	e.t.Helper()
	e.account(id, key)
	e.AccountInFolder(folder, id)
}

// wantLayout compares the user's folders in order, each as "Name: rows", with *
// after the name of the marked folder and the rows without a folder last.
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
		if p.FolderID != nil {
			folderOf[p.AppID.String()] = p.FolderID.String()
		}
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
		name := f.Name
		if f.IsApps {
			name += "*"
		}
		got = append(got, line(name, f.ID.String()))
	}
	if loose := line("none", ""); loose != "none:" {
		got = append(got, loose)
	}
	if !slices.Equal(got, want) {
		e.t.Fatalf("layout:\n  %s\nwant:\n  %s\nkeys: %v", strings.Join(got, "\n  "), strings.Join(want, "\n  "), keys)
	}
}

func ids(raw ...string) []vo.Id {
	out := make([]vo.Id, 0, len(raw))
	for _, id := range raw {
		out = append(out, vo.MustParseId(id))
	}
	return out
}

func (e *orderEnv) place(folderName string, installed ...string) {
	e.t.Helper()
	if err := e.svc.PlaceApp(context.Background(), e.user, vo.MustParseId(rowNew), ids(installed...), folderName); err != nil {
		e.t.Fatalf("PlaceApp: %v", err)
	}
}

func (e *orderEnv) moveApp(after, folder string) {
	e.t.Helper()
	if err := e.svc.MoveApp(context.Background(), e.user, vo.MustParseId(rowNew), after, vo.MustParseId(folder)); err != nil {
		e.t.Fatalf("MoveApp: %v", err)
	}
}

func TestPlaceApp(t *testing.T) {
	cases := []struct {
		name      string
		seed      func(e *orderEnv)
		installed []string // besides the app being placed
		want      []string
	}{
		{
			name: "the end of the marked folder, whatever its name",
			seed: func(e *orderEnv) {
				tools := e.folder("Tools", 0)
				e.mark(tools)
				e.app(rowApp, tools, "a1")
				e.accountIn(tools, rowA, "a2")
				e.accountIn(e.folder("Main", 1), rowB, "a8")
				e.folder("Apps", 2)
			},
			installed: []string{rowApp},
			want:      []string{"Tools*: app1 A new", "Main: B", "Apps:"},
		},
		{
			name: "after the last app when the marked folder is hidden",
			seed: func(e *orderEnv) {
				e.mark(e.hiddenFolder("Apps", 0))
				main := e.folder("Main", 1)
				e.accountIn(main, rowA, "a1")
				e.app(rowApp, main, "a2")
				e.accountIn(main, rowB, "a3")
			},
			installed: []string{rowApp},
			want:      []string{"Apps*:", "Main: A app1 new B"},
		},
		{
			name: "after the last app, between rows that share its key",
			seed: func(e *orderEnv) {
				main := e.folder("Main", 0)
				e.app(rowApp, main, "a1")
				e.accountIn(main, rowB, "a1")
				e.accountIn(main, rowC, "a1")
			},
			installed: []string{rowApp},
			want:      []string{"Main: app1 new B C"},
		},
		{
			// app1 has the greatest key, app2 the last place: its folder comes later.
			name: "the last app is the one the user sees last",
			seed: func(e *orderEnv) {
				first, second := e.folder("First", 0), e.folder("Second", 1)
				e.app(rowApp, first, "a9")
				e.app(rowApp2, second, "a2")
				e.app(rowApp3, second, "a1")
				e.accountIn(second, rowA, "a3")
				e.app(rowC, e.hiddenFolder("Old", 2), "aA")
			},
			installed: []string{rowApp2, rowC, rowApp3, rowApp},
			want:      []string{"First: app1", "Second: app3 app2 new A", "Old: C"},
		},
		{
			name: "an uninstalled app is no anchor",
			seed: func(e *orderEnv) {
				first, second := e.folder("First", 0), e.folder("Second", 1)
				e.app(rowApp, first, "a1")
				e.accountIn(first, rowA, "a2")
				e.app(rowApp2, second, "a3")
			},
			installed: []string{rowApp},
			want:      []string{"First: app1 new A", "Second: app2"},
		},
		{
			name: "only an uninstalled app stands in a folder",
			seed: func(e *orderEnv) {
				e.app(rowApp, e.folder("Main", 0), "a1")
			},
			want: []string{"Main: app1", "Apps*: new"},
		},
		{
			name: "after the last app, not in a visible folder with the default name",
			seed: func(e *orderEnv) {
				main := e.folder("Main", 0)
				e.app(rowApp, main, "a1")
				e.accountIn(main, rowA, "a2")
				e.folder("Apps", 1)
			},
			installed: []string{rowApp},
			want:      []string{"Main: app1 new A", "Apps:"},
		},
		{
			name: "a visible folder with the default name, which takes the mark",
			seed: func(e *orderEnv) {
				e.mark(e.hiddenFolder("Old", 0))
				e.accountIn(e.folder("Apps", 1), rowA, "a1")
				e.accountIn(e.folder("Main", 2), rowB, "a2")
			},
			want: []string{"Old:", "Apps*: A new", "Main: B"},
		},
		{
			name: "a new folder beside a hidden one with the default name",
			seed: func(e *orderEnv) {
				apps := e.hiddenFolder("Apps", 0)
				e.mark(apps)
				e.app(rowApp, apps, "a1")
			},
			installed: []string{rowApp},
			want:      []string{"Apps: app1", "Apps 2*: new"},
		},
		{
			name: "no folder at all",
			seed: func(*orderEnv) {},
			want: []string{"General:", "Apps*: new"},
		},
		{
			name: "no fitting folder",
			seed: func(e *orderEnv) { e.accountIn(e.folder("Main", 0), rowA, "a1") },
			want: []string{"Main: A", "Apps*: new"},
		},
		{
			name: "it stands in a folder already, a hidden one",
			seed: func(e *orderEnv) {
				e.mark(e.folder("Apps", 0))
				old := e.hiddenFolder("Old", 1)
				if err := e.folders.SavePlacement(context.Background(), e.user, placement(rowNew, old, "a1"), time.Now()); err != nil {
					e.t.Fatal(err)
				}
				e.accountIn(old, rowA, "a2")
			},
			want: []string{"Apps*:", "Old: new A"},
		},
		{
			name: "its folder was deleted",
			seed: func(e *orderEnv) {
				apps := e.folder("Apps", 0)
				e.mark(apps)
				if err := e.folders.SavePlacement(context.Background(), e.user, placement(rowNew, apps, "a1"), time.Now()); err != nil {
					e.t.Fatal(err)
				}
				if err := e.folders.Delete(context.Background(), vo.MustParseId(apps)); err != nil {
					e.t.Fatal(err)
				}
				main := e.folder("Main", 1)
				e.app(rowApp, main, "a2")
				e.accountIn(main, rowA, "a3")
			},
			installed: []string{rowApp},
			want:      []string{"Main: app1 new A"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newOrderEnv(t)
			e.client(rowNew)
			tc.seed(e)
			e.place("Apps", append([]string{rowNew}, tc.installed...)...)
			e.wantLayout(tc.want...)

			keys := e.keys()
			e.place("Apps", append([]string{rowNew}, tc.installed...)...)
			e.wantLayout(tc.want...)
			if again := e.keys(); again[rowNew] != keys[rowNew] {
				t.Errorf("placing again moved the key from %q to %q", keys[rowNew], again[rowNew])
			}
		})
	}
}

func placement(app, folder string, key sortkey.Key) model.AppPlacement {
	id := vo.MustParseId(folder)
	return model.AppPlacement{AppID: vo.MustParseId(app), FolderID: &id, SortKey: key}
}

func TestPlaceApp_EndIsPastEveryRow(t *testing.T) {
	e := newOrderEnv(t)
	e.client(rowNew)
	e.accountIn(e.folder("Main", 0), rowA, "a9")
	apps := e.folder("Apps", 1)
	e.mark(apps)
	e.app(rowApp, apps, "a1")

	e.place("Apps", rowApp, rowNew)
	e.wantOrder(rowApp, rowA, rowNew)
}

func TestPlaceApp_ChineseName(t *testing.T) {
	e := newOrderEnv(t)
	e.client(rowNew)
	e.place("应用", rowNew)
	e.wantLayout("General:", "应用*: new")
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
	foreign := e.Folder(fixture.Folder{UserID: orderOther})

	err := e.svc.MoveApp(context.Background(), e.user, vo.MustParseId(rowNew), "", vo.MustParseId(foreign))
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

func TestReorderApps(t *testing.T) {
	e := newOrderEnv(t)
	first, second, hidden := e.folder("First", 0), e.folder("Second", 1), e.hiddenFolder("Hidden", 2)
	e.app(rowApp, first, "a9")
	e.accountIn(first, rowA, "a1")
	e.app(rowApp2, second, "a2")
	e.accountIn(second, rowB, "a3")
	e.app(rowApp3, second, "a4")
	e.app(rowC, hidden, "a5")
	e.client(rowNew)
	before := e.keys()

	// Unplaced, hidden, unknown and repeated ids take no place.
	order := ids(rowNew, rowC, rowApp3, rowApp3, vo.NewId().String(), rowApp, rowApp2)
	if err := e.svc.ReorderApps(context.Background(), e.user, order); err != nil {
		t.Fatalf("ReorderApps: %v", err)
	}
	e.wantLayout("First: A app3", "Second: app1 B app2", "Hidden: C")
	after := e.keys()
	want := map[string]sortkey.Key{
		rowApp3: before[rowApp], rowApp: before[rowApp2], rowApp2: before[rowApp3],
		rowA: before[rowA], rowB: before[rowB], rowC: before[rowC],
	}
	for id, key := range want {
		if after[id] != key {
			t.Errorf("%s has key %q, want %q", rowNames[id], after[id], key)
		}
	}
	if _, ok := after[rowNew]; ok {
		t.Error("the unplaced app got a place")
	}
}

// An app left out keeps its place; only the named ones trade theirs.
func TestReorderApps_LeavesUnnamedApps(t *testing.T) {
	e := newOrderEnv(t)
	main := e.folder("Main", 0)
	e.app(rowApp, main, "a1")
	e.app(rowApp2, main, "a2")
	e.app(rowApp3, main, "a3")

	if err := e.svc.ReorderApps(context.Background(), e.user, ids(rowApp3, rowApp)); err != nil {
		t.Fatalf("ReorderApps: %v", err)
	}
	e.wantLayout("Main: app3 app2 app1")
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
	if want := []string{"app1", "app2", "app3", "new"}; !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
	if list[3].FolderID != nil || list[2].FolderID.String() != second || list[2].SortKey != "a1" {
		t.Errorf("placements = %+v", list)
	}
}

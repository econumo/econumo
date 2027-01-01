package repo_test

import (
	"context"
	"slices"
	"testing"
	"time"

	accountrepo "github.com/econumo/econumo/internal/account/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/errs"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	app1 = "cccc1111-0000-0000-0000-0000000000c1"
	app2 = "cccc1111-0000-0000-0000-0000000000c2"
)

// newPlacementRepo seeds users A and B, two apps, and A's two folders.
func newPlacementRepo(t *testing.T) (*accountrepo.FolderRepo, *dbtest.DB, *fixture.Builder) {
	t.Helper()
	repo, db, fx := newFolderRepo(t)
	seedUser(t, fx, userA, "A")
	seedUser(t, fx, userB, "B")
	fx.OAuthClient(fixture.OAuthClient{ID: app1, Name: "Checklists", IsGlobal: true, AppOrigin: "https://one.test"})
	fx.OAuthClient(fixture.OAuthClient{ID: app2, Name: "Notes", IsGlobal: true, AppOrigin: "https://two.test"})
	fx.Folder(fixture.Folder{ID: folder1, UserID: userA, Name: "Main"})
	fx.Folder(fixture.Folder{ID: folder2, UserID: userA, Name: "Apps", Position: 1})
	return repo, db, fx
}

func savePlacement(t *testing.T, repo *accountrepo.FolderRepo, user, app, folder string, key sortkey.Key) {
	t.Helper()
	p := model.AppPlacement{AppID: vo.MustParseId(app), SortKey: key}
	if folder != "" {
		id := vo.MustParseId(folder)
		p.FolderID = &id
	}
	if err := repo.SavePlacement(context.Background(), vo.MustParseId(user), p, fixedTime); err != nil {
		t.Fatalf("SavePlacement: %v", err)
	}
}

// wantPlacements compares a user's placements, as app -> "folder|key".
func wantPlacements(t *testing.T, repo *accountrepo.FolderRepo, user string, want map[string]string) {
	t.Helper()
	list, err := repo.PlacementsByUser(context.Background(), vo.MustParseId(user))
	if err != nil {
		t.Fatalf("PlacementsByUser: %v", err)
	}
	if len(list) != len(want) {
		t.Fatalf("got %d placements, want %d: %+v", len(list), len(want), list)
	}
	for _, p := range list {
		folder := ""
		if p.FolderID != nil {
			folder = p.FolderID.String()
		}
		if got := folder + "|" + string(p.SortKey); got != want[p.AppID.String()] {
			t.Errorf("app %s: got %q, want %q", p.AppID, got, want[p.AppID.String()])
		}
	}
}

func TestPlacement_SaveThenRead(t *testing.T) {
	repo, _, _ := newPlacementRepo(t)
	wantPlacements(t, repo, userA, map[string]string{})

	savePlacement(t, repo, userA, app1, folder1, "a1")
	savePlacement(t, repo, userA, app2, "", "a2")
	savePlacement(t, repo, userB, app1, "", "a3")

	wantPlacements(t, repo, userA, map[string]string{app1: folder1 + "|a1", app2: "|a2"})
	wantPlacements(t, repo, userB, map[string]string{app1: "|a3"})
}

func TestPlacement_SavingAgainMovesTheRow(t *testing.T) {
	repo, db, _ := newPlacementRepo(t)
	savePlacement(t, repo, userA, app1, folder1, "a1")

	later := fixedTime.Add(time.Hour)
	to := vo.MustParseId(folder2)
	p := model.AppPlacement{AppID: vo.MustParseId(app1), FolderID: &to, SortKey: "a5"}
	if err := repo.SavePlacement(context.Background(), vo.MustParseId(userA), p, later); err != nil {
		t.Fatalf("SavePlacement: %v", err)
	}
	wantPlacements(t, repo, userA, map[string]string{app1: folder2 + "|a5"})

	var created, updated time.Time
	if err := db.Raw.QueryRow(`SELECT created_at, updated_at FROM app_placements`).Scan(&created, &updated); err != nil {
		t.Fatal(err)
	}
	if !created.Equal(fixedTime) || !updated.Equal(later) {
		t.Errorf("created %v, updated %v; want %v, %v", created, updated, fixedTime, later)
	}
}

func TestPlacement_SaveKeyLeavesTheFolderAndOtherRows(t *testing.T) {
	repo, _, _ := newPlacementRepo(t)
	savePlacement(t, repo, userA, app1, folder1, "a1")
	savePlacement(t, repo, userA, app2, folder1, "a2")
	savePlacement(t, repo, userB, app1, "", "a1")

	if err := repo.SavePlacementKey(context.Background(), vo.MustParseId(userA), vo.MustParseId(app1), "a7", fixedTime); err != nil {
		t.Fatalf("SavePlacementKey: %v", err)
	}
	wantPlacements(t, repo, userA, map[string]string{app1: folder1 + "|a7", app2: folder1 + "|a2"})
	wantPlacements(t, repo, userB, map[string]string{app1: "|a1"})
}

func TestPlacement_SaveKeyLeavesAnUnplacedAppUnplaced(t *testing.T) {
	repo, _, _ := newPlacementRepo(t)
	savePlacement(t, repo, userA, app2, folder1, "a2")
	if err := repo.SavePlacementKey(context.Background(), vo.MustParseId(userA), vo.MustParseId(app1), "a7", fixedTime); err != nil {
		t.Fatalf("SavePlacementKey: %v", err)
	}
	wantPlacements(t, repo, userA, map[string]string{app2: folder1 + "|a2"})
}

func TestPlacement_DeletingTheFolderKeepsTheRow(t *testing.T) {
	repo, _, _ := newPlacementRepo(t)
	savePlacement(t, repo, userA, app1, folder1, "a1")
	if err := repo.Delete(context.Background(), vo.MustParseId(folder1)); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	wantPlacements(t, repo, userA, map[string]string{app1: "|a1"})
}

func TestPlacement_DeletingTheClientDeletesTheRow(t *testing.T) {
	repo, db, _ := newPlacementRepo(t)
	savePlacement(t, repo, userA, app1, folder1, "a1")
	savePlacement(t, repo, userA, app2, folder1, "a2")
	if _, err := db.Raw.Exec(db.Rebind(`DELETE FROM oauth_clients WHERE id = ?`), app1); err != nil {
		t.Fatal(err)
	}
	wantPlacements(t, repo, userA, map[string]string{app2: folder1 + "|a2"})
}

func TestPlacement_MovePlacements(t *testing.T) {
	repo, _, fx := newPlacementRepo(t)
	other := fx.Folder(fixture.Folder{UserID: userA, Name: "Other", Position: 2})
	savePlacement(t, repo, userA, app1, folder1, "a1")
	savePlacement(t, repo, userA, app2, other, "a2")

	if err := repo.MovePlacements(context.Background(), vo.MustParseId(folder1), vo.MustParseId(folder2), fixedTime); err != nil {
		t.Fatalf("MovePlacements: %v", err)
	}
	wantPlacements(t, repo, userA, map[string]string{app1: folder2 + "|a1", app2: other + "|a2"})
}

// wantAppsFolders checks which of the user's folders carry the mark, through
// both the list and the single read.
func wantAppsFolders(t *testing.T, repo *accountrepo.FolderRepo, user string, want ...string) {
	t.Helper()
	ctx := context.Background()
	list, err := repo.ListByUser(ctx, vo.MustParseId(user))
	if err != nil {
		t.Fatalf("ListByUser: %v", err)
	}
	for _, f := range list {
		if marked := slices.Contains(want, f.ID.String()); f.IsApps != marked {
			t.Errorf("folder %s: IsApps = %v, want %v", f.ID, f.IsApps, marked)
		}
		got, err := repo.GetByID(ctx, f.ID)
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		if got.IsApps != f.IsApps {
			t.Errorf("folder %s: GetByID IsApps = %v, ListByUser %v", f.ID, got.IsApps, f.IsApps)
		}
	}
}

func setAppsFolder(t *testing.T, repo *accountrepo.FolderRepo, user, folder string) {
	t.Helper()
	if err := repo.SetAppsFolder(context.Background(), vo.MustParseId(user), vo.MustParseId(folder)); err != nil {
		t.Fatalf("SetAppsFolder: %v", err)
	}
}

func TestFolderRepo_InsertKeepsTheAppsMark(t *testing.T) {
	repo, _, _ := newPlacementRepo(t)
	f := newTestFolder(vo.NewId(), "Tools", 2)
	f.IsApps = true
	if err := repo.Save(context.Background(), f); err != nil {
		t.Fatalf("Save: %v", err)
	}
	wantAppsFolders(t, repo, userA, f.ID.String())
}

func TestFolderRepo_StaleSaveLeavesTheAppsMark(t *testing.T) {
	repo, _, _ := newPlacementRepo(t)
	ctx := context.Background()
	setAppsFolder(t, repo, userA, folder1)
	wasMarked, err := repo.GetByID(ctx, vo.MustParseId(folder1))
	if err != nil {
		t.Fatal(err)
	}
	wasUnmarked, err := repo.GetByID(ctx, vo.MustParseId(folder2))
	if err != nil {
		t.Fatal(err)
	}
	setAppsFolder(t, repo, userA, folder2)

	wasMarked.UpdateName("Renamed", fixedTime)
	wasUnmarked.MakeInvisible(fixedTime)
	for _, f := range []*model.Folder{wasMarked, wasUnmarked} {
		if err := repo.Save(ctx, f); err != nil {
			t.Fatalf("Save stale %s: %v", f.ID, err)
		}
	}
	wantAppsFolders(t, repo, userA, folder2)
	if f, err := repo.GetByID(ctx, vo.MustParseId(folder1)); err != nil || f.Name != "Renamed" {
		t.Errorf("the rename was not written: %+v, %v", f, err)
	}
}

func TestFolderRepo_SetAppsFolder(t *testing.T) {
	repo, _, fx := newPlacementRepo(t)
	folderB := fx.Folder(fixture.Folder{UserID: userB, Name: "Apps"})
	otherB := fx.Folder(fixture.Folder{UserID: userB, Name: "Main", Position: 1})
	setAppsFolder(t, repo, userB, folderB)

	setAppsFolder(t, repo, userA, folder1)
	wantAppsFolders(t, repo, userA, folder1)
	setAppsFolder(t, repo, userA, folder2)
	wantAppsFolders(t, repo, userA, folder2)
	setAppsFolder(t, repo, userA, folder2)
	wantAppsFolders(t, repo, userA, folder2)
	wantAppsFolders(t, repo, userB, folderB)

	for name, id := range map[string]string{"another user's folder": otherB, "a missing folder": vo.NewId().String()} {
		err := repo.SetAppsFolder(context.Background(), vo.MustParseId(userA), vo.MustParseId(id))
		if _, ok := errs.AsNotFound(err); !ok {
			t.Errorf("%s: err = %v, want NotFound", name, err)
		}
	}
	wantAppsFolders(t, repo, userB, folderB)
}

func TestFolderRepo_OneAppsFolderPerUser(t *testing.T) {
	repo, _, _ := newPlacementRepo(t)
	setAppsFolder(t, repo, userA, folder1)
	f := newTestFolder(vo.NewId(), "Apps", 2)
	f.IsApps = true
	if err := repo.Save(context.Background(), f); err == nil {
		t.Fatal("a second marked folder for one user was accepted")
	}
}

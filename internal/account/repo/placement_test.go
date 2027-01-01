package repo_test

import (
	"context"
	"testing"
	"time"

	accountrepo "github.com/econumo/econumo/internal/account/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/sortkey"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/dbtest"
	"github.com/econumo/econumo/internal/test/fixture"
)

const (
	app1 = "cccc1111-0000-0000-0000-0000000000c1"
	app2 = "cccc1111-0000-0000-0000-0000000000c2"

	folderB = "cccc1111-0000-0000-0000-0000000000f1"
)

// newPlacementRepo seeds users A and B, two apps, A's two folders and one of B's.
func newPlacementRepo(t *testing.T) (*accountrepo.FolderRepo, *dbtest.DB, *fixture.Builder) {
	t.Helper()
	repo, db, fx := newFolderRepo(t)
	seedUser(t, fx, userA, "A")
	seedUser(t, fx, userB, "B")
	fx.OAuthClient(fixture.OAuthClient{ID: app1, Name: "Checklists", IsGlobal: true, AppOrigin: "https://one.test"})
	fx.OAuthClient(fixture.OAuthClient{ID: app2, Name: "Notes", IsGlobal: true, AppOrigin: "https://two.test"})
	fx.Folder(fixture.Folder{ID: folder1, UserID: userA, Name: "Main"})
	fx.Folder(fixture.Folder{ID: folder2, UserID: userA, Name: "Apps", Position: 1})
	fx.Folder(fixture.Folder{ID: folderB, UserID: userB, Name: "Main"})
	return repo, db, fx
}

func savePlacement(t *testing.T, repo *accountrepo.FolderRepo, user, app, folder string, key sortkey.Key) {
	t.Helper()
	p := model.AppPlacement{AppID: vo.MustParseId(app), FolderID: vo.MustParseId(folder), SortKey: key}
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
		if got := p.FolderID.String() + "|" + string(p.SortKey); got != want[p.AppID.String()] {
			t.Errorf("app %s: got %q, want %q", p.AppID, got, want[p.AppID.String()])
		}
	}
}

func TestPlacement_SaveThenRead(t *testing.T) {
	repo, _, _ := newPlacementRepo(t)
	wantPlacements(t, repo, userA, map[string]string{})

	savePlacement(t, repo, userA, app1, folder1, "a1")
	savePlacement(t, repo, userA, app2, folder2, "a2")
	savePlacement(t, repo, userB, app1, folderB, "a3")

	wantPlacements(t, repo, userA, map[string]string{app1: folder1 + "|a1", app2: folder2 + "|a2"})
	wantPlacements(t, repo, userB, map[string]string{app1: folderB + "|a3"})
}

func TestPlacement_SavingAgainMovesTheRow(t *testing.T) {
	repo, db, _ := newPlacementRepo(t)
	savePlacement(t, repo, userA, app1, folder1, "a1")

	later := fixedTime.Add(time.Hour)
	p := model.AppPlacement{AppID: vo.MustParseId(app1), FolderID: vo.MustParseId(folder2), SortKey: "a5"}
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
	savePlacement(t, repo, userB, app1, folderB, "a1")

	if err := repo.SavePlacementKey(context.Background(), vo.MustParseId(userA), vo.MustParseId(app1), "a7", fixedTime); err != nil {
		t.Fatalf("SavePlacementKey: %v", err)
	}
	wantPlacements(t, repo, userA, map[string]string{app1: folder1 + "|a7", app2: folder1 + "|a2"})
	wantPlacements(t, repo, userB, map[string]string{app1: folderB + "|a1"})
}

func TestPlacement_SaveKeyLeavesAnUnplacedAppUnplaced(t *testing.T) {
	repo, _, _ := newPlacementRepo(t)
	savePlacement(t, repo, userA, app2, folder1, "a2")
	if err := repo.SavePlacementKey(context.Background(), vo.MustParseId(userA), vo.MustParseId(app1), "a7", fixedTime); err != nil {
		t.Fatalf("SavePlacementKey: %v", err)
	}
	wantPlacements(t, repo, userA, map[string]string{app2: folder1 + "|a2"})
}

func TestPlacement_Delete(t *testing.T) {
	repo, _, _ := newPlacementRepo(t)
	savePlacement(t, repo, userA, app1, folder1, "a1")
	savePlacement(t, repo, userA, app2, folder1, "a2")
	savePlacement(t, repo, userB, app1, folderB, "a1")
	for range 2 {
		if err := repo.DeletePlacement(context.Background(), vo.MustParseId(userA), vo.MustParseId(app1)); err != nil {
			t.Fatalf("DeletePlacement: %v", err)
		}
	}
	wantPlacements(t, repo, userA, map[string]string{app2: folder1 + "|a2"})
	wantPlacements(t, repo, userB, map[string]string{app1: folderB + "|a1"})
}

func TestPlacement_DeletingTheFolderDeletesTheRow(t *testing.T) {
	repo, _, _ := newPlacementRepo(t)
	savePlacement(t, repo, userA, app1, folder1, "a1")
	savePlacement(t, repo, userA, app2, folder2, "a2")
	if err := repo.Delete(context.Background(), vo.MustParseId(folder1)); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	wantPlacements(t, repo, userA, map[string]string{app2: folder2 + "|a2"})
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

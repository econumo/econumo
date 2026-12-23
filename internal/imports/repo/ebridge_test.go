package repo_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	importsrepo "github.com/econumo/econumo/internal/imports/repo"
	"github.com/econumo/econumo/internal/model"
	"github.com/econumo/econumo/internal/shared/vo"
	"github.com/econumo/econumo/internal/test/fixture"
)

var ebridgeNow = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func listEBridges(t *testing.T, repo *importsrepo.Repo) []model.EBridge {
	t.Helper()
	got, err := repo.ListEBridges(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		if !got[i].UpdatedAt.Equal(ebridgeNow) {
			t.Fatalf("updated at %v", got[i].UpdatedAt)
		}
		got[i].UpdatedAt = time.Time{}
	}
	return got
}

func TestEBridge_AddedAgainKeepsTheRowAndReplacesTheRest(t *testing.T) {
	repo, _ := setup(t)
	ctx := context.Background()
	first := model.EBridge{ID: "example", Name: "Example", Address: "http://a:1", Secret: "one", AnswerKeySeen: true}
	second := model.EBridge{ID: "example", Name: "EXAMPLE", Address: "http://b:2", Secret: "two"}
	for _, b := range []model.EBridge{first, second} {
		if err := repo.UpsertEBridge(ctx, b, ebridgeNow); err != nil {
			t.Fatal(err)
		}
	}
	if got := listEBridges(t, repo); !reflect.DeepEqual(got, []model.EBridge{second}) {
		t.Fatalf("bridges = %+v", got)
	}
	if err := repo.MarkEBridgeAnswerKeySeen(ctx, "example"); err != nil {
		t.Fatal(err)
	}
	if got := listEBridges(t, repo); !got[0].AnswerKeySeen {
		t.Fatal("the seen key was not kept")
	}
}

func TestEBridge_RemovedIsHiddenAndKeepsItsSources(t *testing.T) {
	repo, db, f := setupTwoUsers(t)
	ctx := context.Background()
	src := f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "ebridge:example:citybank", LoginID: "l1"})
	f.ImportSource(fixture.ImportSource{UserID: userB, Provider: "ebridge:example:citybank"})
	b := model.EBridge{ID: "example", Name: "Example", Address: "http://a:1", Secret: "stored-secret"}
	if err := repo.UpsertEBridge(ctx, b, ebridgeNow); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		removed, err := repo.RemoveEBridge(ctx, "example", ebridgeNow)
		if err != nil || removed != want {
			t.Fatalf("RemoveEBridge = %v, %v, want %v", removed, err, want)
		}
	}
	if got := listEBridges(t, repo); len(got) != 0 {
		t.Fatalf("a removed bridge is listed: %+v", got)
	}
	var secret string
	if err := db.Raw.QueryRowContext(ctx, "SELECT secret FROM import_bridges").Scan(&secret); err != nil || secret != "" {
		t.Fatalf("secret left after the removal: %q, %v", secret, err)
	}
	got, err := repo.GetSource(ctx, vo.MustParseId(src))
	if err != nil || got.LoginID != "l1" {
		t.Fatalf("source = %+v, %v", got, err)
	}
	counts, err := repo.ListEBridgeConnections(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := []importsrepo.BridgeConnections{{Provider: "ebridge:example:citybank", Count: 1}}; !reflect.DeepEqual(counts, want) {
		t.Fatalf("connections = %+v, want %+v (an unfinished sign-in does not count)", counts, want)
	}
	if err := repo.UpsertEBridge(ctx, b, ebridgeNow); err != nil {
		t.Fatal(err)
	}
	if got := listEBridges(t, repo); !reflect.DeepEqual(got, []model.EBridge{b}) {
		t.Fatalf("added again = %+v", got)
	}
}

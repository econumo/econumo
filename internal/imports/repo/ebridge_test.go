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
	// a key once seen stays seen, also when a server noticed it meanwhile
	kept := second
	kept.AnswerKeySeen = true
	if got := listEBridges(t, repo); !reflect.DeepEqual(got, []model.EBridge{kept}) {
		t.Fatalf("bridges = %+v", got)
	}
	if _, err := repo.RemoveEBridge(ctx, "example", ebridgeNow); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertEBridge(ctx, second, ebridgeNow); err != nil {
		t.Fatal(err)
	}
	if got := listEBridges(t, repo); !reflect.DeepEqual(got, []model.EBridge{second}) {
		t.Fatalf("added after a removal = %+v", got)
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
	if err := repo.ForgetRemovedEBridges(ctx, ebridgeNow); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"stored-secret", ""} {
		if err := db.Raw.QueryRowContext(ctx, "SELECT secret FROM import_bridges").Scan(&secret); err != nil || secret != want {
			t.Fatalf("secret after the removal: %q, %v", secret, err)
		}
		if err := repo.ForgetRemovedEBridges(ctx, ebridgeNow.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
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

func TestEBridge_LoginAndSignOut(t *testing.T) {
	repo, _, f := setupTwoUsers(t)
	ctx := context.Background()
	id := vo.MustParseId(f.ImportSource(fixture.ImportSource{UserID: userA, Provider: "ebridge:example:citybank", Name: "Old"}))
	get := func() *model.ImportSource {
		t.Helper()
		s, err := repo.GetSource(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	end := func() {
		t.Helper()
		if err := repo.EndSourceConnection(ctx, id, ebridgeNow); err != nil {
			t.Fatal(err)
		}
	}
	end()
	if s := get(); s.Connected || s.ConnectionNumber != 1 {
		t.Fatalf("a source that never connected = %+v", s)
	}
	if ok, err := repo.SetSourceLogin(ctx, id, 0, "l0", "Late", ebridgeNow); err != nil || ok || get().Connected {
		t.Fatalf("a login for an ended connection: %v, %v", ok, err)
	}
	if ok, err := repo.SetSourceLogin(ctx, id, 1, "l1", "City Bank", ebridgeNow); err != nil || !ok {
		t.Fatalf("SetSourceLogin = %v, %v", ok, err)
	}
	if s := get(); !s.Connected || s.LoginID != "l1" || s.Name != "City Bank" || s.EBridgeConnectionID() != id.String()+".1" {
		t.Fatalf("signed in = %+v", s)
	}
	end()
	if s := get(); !s.Connected || s.LoginID != "" || s.ConnectionNumber != 2 {
		t.Fatalf("signed out = %+v", s)
	}
	link := vo.MustParseId(f.ImportAccountLink(fixture.ImportAccountLink{SourceID: id.String(), ExternalAccountID: "A", Mode: model.ImportAccountLinkModeIgnore}))
	if err := repo.SetAccountLinkPendingFetchedAt(ctx, link, ebridgeNow); err != nil {
		t.Fatal(err)
	}
	if l, err := repo.GetAccountLink(ctx, link); err != nil || l.PendingFetchedAt == nil || !l.PendingFetchedAt.Equal(ebridgeNow) {
		t.Fatalf("link = %+v, %v", l, err)
	}
}

func TestEBridge_StoredConnection(t *testing.T) {
	repo, db, f := setupTwoUsers(t)
	ctx := context.Background()
	add := func(user string) vo.Id {
		return vo.MustParseId(f.ImportSource(fixture.ImportSource{UserID: user, Provider: "ebridge:example:citybank", LoginID: "x"}))
	}
	mine, other := add(userA), add(userB)
	get := func(id vo.Id) *model.EBridgeConnection {
		t.Helper()
		c, err := repo.GetBridgeConnection(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if get(mine) != nil {
		t.Fatal("a source without a stored connection has one")
	}
	for i, text := range []string{"v1.one", "v1.two"} {
		for _, id := range []vo.Id{mine, other} {
			rev, err := repo.PutBridgeConnection(ctx, id, id.String()+".0", text, ebridgeNow)
			if err != nil || rev != int64(i+1) {
				t.Fatalf("put = %d, %v", rev, err)
			}
		}
	}
	if want := (model.EBridgeConnection{ConnectionID: mine.String() + ".0", Ciphertext: "v1.two", Revision: 2}); *get(mine) != want {
		t.Fatalf("stored = %+v, want %+v", *get(mine), want)
	}
	if ids, err := repo.ListBridgeConnectionSources(ctx, vo.MustParseId(userA)); err != nil || !reflect.DeepEqual(ids, []vo.Id{mine}) {
		t.Fatalf("sources = %v, %v", ids, err)
	}
	if err := repo.EndSourceConnection(ctx, mine, ebridgeNow); err != nil {
		t.Fatal(err)
	}
	if get(mine) != nil || get(other) == nil {
		t.Fatal("ending a connection deletes its own row and no other")
	}
	if _, err := db.Raw.ExecContext(ctx, "INSERT INTO import_bridge_tickets (connection_id, provider, ticket, next_attempt_at, created_at) VALUES ('c', 'ebridge:example:citybank', 't', '2026-03-01 12:00:00', '2026-03-01 12:00:00')"); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteSource(ctx, other); err != nil {
		t.Fatal(err)
	}
	var connections, tickets int
	if err := db.Raw.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM import_bridge_connections), (SELECT COUNT(*) FROM import_bridge_tickets)").Scan(&connections, &tickets); err != nil {
		t.Fatal(err)
	}
	if connections != 0 || tickets != 1 {
		t.Fatalf("after deleting the source: %d connections, %d tickets", connections, tickets)
	}
}
